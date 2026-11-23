package importer_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/importer"
	"github.com/fiber/gtd/store"
)

// TestPlanRenames: a vanished file and a new one with the same content are
// one file renamed, when that reading is the only one.
func TestPlanRenames(t *testing.T) {
	e := func(file string) core.DocEntry { return core.DocEntry{ID: "id-" + file, File: file} }
	for _, c := range []struct {
		name    string
		entries map[string]core.DocEntry
		files   map[string]string
		renamed string
		gone    string
	}{
		{"nothing changed", map[string]core.DocEntry{"a.md": e("A")}, map[string]string{"a.md": "A"}, "", ""},
		{"content changed in place", map[string]core.DocEntry{"a.md": e("A")}, map[string]string{"a.md": "A2"}, "", ""},
		{"renamed", map[string]core.DocEntry{"a.md": e("A"), "b.md": e("B")}, map[string]string{"x/a.md": "A", "b.md": "B"}, "a.md>x/a.md", ""},
		{"renamed and edited is gone and new", map[string]core.DocEntry{"a.md": e("A")}, map[string]string{"x.md": "A2"}, "", "a.md"},
		{"two new copies of what vanished", map[string]core.DocEntry{"a.md": e("A")}, map[string]string{"x.md": "A", "y.md": "A"}, "", "a.md"},
		{"two vanished with the same content", map[string]core.DocEntry{"a.md": e("A"), "b.md": e("A")}, map[string]string{"x.md": "A"}, "", "a.md b.md"},
		{"deleted", map[string]core.DocEntry{"a.md": e("A"), "b.md": e("B")}, map[string]string{"b.md": "B"}, "", "a.md"},
		{"a copy beside the original", map[string]core.DocEntry{"a.md": e("A")}, map[string]string{"a.md": "A", "copy.md": "A"}, "", ""},
		{"what was detached before is not gone again", map[string]core.DocEntry{"a.md": {ID: "x", File: "A", Gone: true}}, map[string]string{}, "", ""},
		{"a path that had a note is no rename target", map[string]core.DocEntry{"a.md": e("A"), "old.md": {ID: "x", File: "Z", Gone: true}},
			map[string]string{"old.md": "A"}, "", "a.md"},
		{"no file hash known: never a rename", map[string]core.DocEntry{"a.md": {ID: "x"}}, map[string]string{"b.md": ""}, "", "a.md"},
		{"empty", nil, nil, "", ""},
	} {
		renamed, gone := importer.PlanRenames(c.entries, c.files)
		var r []string
		for _, x := range renamed {
			r = append(r, x[0]+">"+x[1])
		}
		if strings.Join(r, " ") != c.renamed || strings.Join(gone, " ") != c.gone {
			t.Errorf("%s: renamed %v, gone %v; want %q and %q", c.name, r, gone, c.renamed, c.gone)
		}
	}
}

func TestListFiles(t *testing.T) {
	got := importer.ListFiles([]byte("b.md\x00a/c.md\x00.hidden.md\x00.github/x.md\x00a/.b/c.md\x00\x00../up.md\x00img/d.png\x00"))
	if want := []string{"a/c.md", "b.md", "img/d.png"}; !slices.Equal(got, want) {
		t.Errorf("ListFiles = %v, want %v", got, want)
	}
}

func raw(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

func doc(text string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(text), ModTime: time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)}
}

// docsV1 is a small source: documents with relative links, an image, a
// file that is too large and one that is not text.
func docsV1() fstest.MapFS {
	return fstest.MapFS{
		"README.md":         doc("# Data store\n\nStart with the [setup guide](guide/setup.md), then read [the old page](guide/old-name.md).\nThere is no [such page](nope.md), and https://example.org stays as it is.\n"),
		"guide/setup.md":    doc("# Setting up\n\nBack to the [overview](../README.md).\n\n![the parts](../img/parts.png)\n\n```\n[not a link](README.md)\n```\n"),
		"guide/old-name.md": doc("How the import runs, step by step.\n"),
		"notes/todo.md":     doc("---\ncreated: 2025-03-01\nowner: docs\n---\n# Open points\n\n- [ ] describe the export\n"),
		"img/parts.png":     {Data: []byte("\x89PNG not really"), ModTime: time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)},
		"huge.md":           doc(strings.Repeat("x", importer.MaxDoc+1)),
		"binary.md":         doc("a\x00b"),
		"empty.md":          doc("  \n"),
		".github/hidden.md": doc("not a document of the source"),
	}
}

// docsV2 is the source later: one file edited, one renamed, one deleted, one
// added.
func docsV2() fstest.MapFS {
	m := docsV1()
	m["guide/setup.md"] = doc("# Setting up\n\nBack to the [overview](../README.md). Now with a second step.\n\n![the parts](../img/parts.png)\n")
	m["guide/import.md"] = m["guide/old-name.md"]
	delete(m, "guide/old-name.md")
	delete(m, "notes/todo.md")
	m["changes.md"] = doc("# Changes\n\nSee [import](guide/import.md).\n")
	return m
}

// syncDocs does what `gtd docs sync` does, against the store directly.
func syncDocs(t *testing.T, s *store.Store, v *store.View, source string, fsys fs.FS, in core.DocSync) (core.DocResult, importer.DocPlan, importer.Report) {
	t.Helper()
	vault, err := importer.ReadDocs(fsys, nil, importer.MaxDoc)
	if err != nil {
		t.Fatal(err)
	}
	_, entries := v.DocEntries(source)
	plan := vault.PrepareDocs("docs:robin/"+source, entries)
	for _, file := range vault.DocFiles(plan.Notes) {
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.PutBlob(bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	in.Notes, in.Renamed, in.Gone = plan.Notes, plan.Renamed, plan.Gone
	res, err := v.SyncDocs(source, in)
	if err != nil {
		t.Fatal(err)
	}
	return res, plan, vault.Report
}

func tracked(t *testing.T, v *store.View) map[string]*core.Item {
	t.Helper()
	out := map[string]*core.Item{}
	list, err := v.Items("robin", func(it *core.Item) bool { return it.Tracked != nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list {
		out[it.Tracked.Path] = it
	}
	return out
}

// TestDocsGolden syncs a synthetic source, then the same source after an
// edit, a rename, a deletion and an addition, and compares the export of the
// space with testdata/docs_golden (IMPORT.md §8).
func TestDocsGolden(t *testing.T) {
	s, v := newStore(t)
	meta := core.DocSync{Root: "host:/work/docs", Commit: "0123456789abcdef0123456789abcdef01234567", Remote: "git.example.org/team/docs.git"}

	res, _, rep := syncDocs(t, s, v, "handbook", docsV1(), meta)
	if want := (core.DocResult{Created: 4}); res != want {
		t.Fatalf("first sync: %+v, want %+v", res, want)
	}
	if len(rep.Skipped) != 2 || rep.Empty != 1 || rep.LinksResolved != 4 || rep.LinksMissing != 1 || rep.AttachmentsIngested != 1 {
		t.Errorf("report of the first sync: %+v", rep)
	}
	first := tracked(t, v)
	readme, setup, old := first["README.md"], first["guide/setup.md"], first["guide/old-name.md"]
	if readme == nil || setup == nil || old == nil || first["notes/todo.md"] == nil {
		t.Fatalf("notes after the first sync: %v", slices.Sorted(maps.Keys(first)))
	}
	if readme.Title != "Data store" || !strings.Contains(readme.Body, "[["+setup.ID+"|setup guide]]") || !strings.Contains(readme.Body, "[["+old.ID+"|the old page]]") ||
		!strings.Contains(readme.Body, "[such page](nope.md)") || readme.State != core.StUnsorted || readme.Owner != "robin" ||
		readme.Source != (core.Source{Via: core.ViaDocs, Ref: "docs:handbook/README.md"}) || !strings.HasPrefix(readme.Original, "# Data store") {
		t.Errorf("the overview: %+v", readme)
	}
	if old.Title != "old-name" || len(setup.Attachments) != 1 || !strings.Contains(setup.Body, "![[att:"+setup.Attachments[0].SHA256+"]]") || !strings.Contains(setup.Body, "[not a link](README.md)") {
		t.Errorf("title from the file name, the image, the code block: %q / %+v", old.Title, setup)
	}
	if tr := setup.Tracked; tr.By != "robin" || tr.Source != "handbook" || tr.Path != "guide/setup.md" || tr.Commit != meta.Commit || tr.Remote != meta.Remote || tr.Hash == "" || tr.File == "" || tr.Gone != "" {
		t.Errorf("the marker: %+v", tr)
	}

	// The same files again: nothing is written.
	before := len(ops(t, v))
	if res, plan, _ := syncDocs(t, s, v, "handbook", docsV1(), meta); res != (core.DocResult{}) || len(plan.Notes) != 0 || plan.Unchanged != 4 || len(ops(t, v)) != before {
		t.Errorf("a second sync of the same files: %+v, %d notes sent, %d ops more", res, len(plan.Notes), len(ops(t, v))-before)
	}

	// A tracked note follows its file: its text is not changed here, what is gtd's own is.
	patch := func(it *core.Item, field string, value any) error {
		_, err := v.Apply("robin", core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev, Changes: []core.FieldChange{{Field: field, New: raw(value)}}})
		return err
	}
	for _, field := range []string{"title", "body"} {
		if err := patch(readme, field, "mine now"); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "follows handbook/README.md") {
			t.Errorf("patching %s of a tracked note: %v", field, err)
		}
	}
	if err := patch(readme, "tracked", nil); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("taking the marker off by hand: %v", err)
	}
	if err := patch(readme, "restrict", core.RestrictNoAI); err != nil {
		t.Errorf("restricting a tracked note: %v", err)
	}
	if _, err := v.Apply("robin", core.Op{Via: "web", Type: core.OpCreate, Payload: raw(core.Item{ID: "forged", Kind: core.KindNote, Title: "x",
		Tracked: &core.Tracked{By: "robin", Source: "handbook", Path: "x.md"}})}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("making a tracked note by hand: %v", err)
	}

	// Later: edited, renamed, deleted, added. The restriction said now is
	// raised on what is there and never lowers what the user set.
	meta.Commit, meta.Restrict = "fedcba9876543210fedcba9876543210fedcba98", core.RestrictLocal
	res, _, _ = syncDocs(t, s, v, "handbook", docsV2(), meta)
	// Updated: the edited file; the renamed one, whose title is its file
	// name; and the overview, whose link names a path that is gone.
	if want := (core.DocResult{Created: 1, Updated: 3, Renamed: 1, Gone: 1}); res != want {
		t.Fatalf("second sync: %+v, want %+v", res, want)
	}
	now := tracked(t, v)
	moved := now["guide/import.md"]
	if moved == nil || moved.ID != old.ID || moved.Title != "import" || now["guide/old-name.md"] != nil {
		t.Errorf("the renamed file is not the same note: %+v", moved)
	}
	if got := now["README.md"]; !strings.Contains(got.Body, "[the old page](guide/old-name.md)") || got.Restrict != core.RestrictNoAI {
		t.Errorf("the overview after the rename (its link names a path that is gone) and its own restriction: %q %q", got.Body, got.Restrict)
	}
	if got := now["guide/setup.md"]; !strings.Contains(got.Body, "second step") || got.Restrict != core.RestrictLocal || got.Tracked.Commit != meta.Commit || !strings.HasPrefix(got.Original, "# Setting up\n\nBack to the [overview](../README.md).\n\n!") {
		t.Errorf("the edited file (original stays as first imported): %+v", got)
	}
	gone := now["notes/todo.md"]
	if gone == nil || gone.State != core.StArchived || gone.Tracked.Gone == "" || gone.Follows() {
		t.Fatalf("the deleted file's note: %+v", gone)
	}
	if err := patch(gone, "body", "Kept, and mine to change now."); err != nil {
		t.Errorf("editing a note whose file is gone: %v", err)
	}
	if got := now["changes.md"]; got == nil || !strings.Contains(got.Body, "[["+old.ID+"|import]]") || got.Restrict != core.RestrictLocal {
		t.Errorf("the added file links to the renamed note: %+v", got)
	}

	got := export(t, s)
	const golden = "testdata/docs_golden"
	if *update {
		os.RemoveAll(golden)
		for name, data := range got {
			p := filepath.Join(golden, filepath.FromSlash(name))
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := tree(t, golden)
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if got[name] != want[name] {
			t.Errorf("%s differs from the golden file (go test ./importer -update after an intended change):\n%s", name, got[name])
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d files exported, golden has %d", len(got), len(want))
	}

	// The file comes back: the note that was its copy follows it again.
	back := docsV2()
	back["notes/todo.md"] = doc("# Open points\n\nAll described.\n")
	if res, _, _ := syncDocs(t, s, v, "handbook", back, meta); res != (core.DocResult{Back: 1}) {
		t.Errorf("a file that is there again: %+v", res)
	}
	if got := tracked(t, v)["notes/todo.md"]; got.ID != gone.ID || !got.Follows() || got.Body != "All described." || got.State != core.StArchived {
		t.Errorf("the note that came back: %+v", got)
	}

	// The list of sources, and taking one away: its notes stay, as ordinary notes.
	srcs := v.DocSources()
	if len(srcs) != 1 || srcs[0].Name != "handbook" || srcs[0].Space != "robin" || srcs[0].Notes != 5 || srcs[0].Root != meta.Root || srcs[0].Restrict != core.RestrictLocal {
		t.Errorf("sources: %+v", srcs)
	}
	if _, err := v.SyncDocs("handbook", core.DocSync{Space: "elsewhere"}); !errors.Is(err, core.ErrConflict) {
		t.Errorf("syncing a source into another space: %v", err)
	}
	if n, err := v.RemoveDocs("handbook", false); err != nil || n != 5 {
		t.Fatalf("removing the source: %d %v", n, err)
	}
	for p, it := range tracked(t, v) {
		if it.Follows() || it.State == core.StTrashed {
			t.Errorf("%s after its source was removed: follows %v, state %s", p, it.Follows(), it.State)
		}
	}
	if len(v.DocSources()) != 0 {
		t.Errorf("sources after removing: %+v", v.DocSources())
	}
	if _, err := v.RemoveDocs("handbook", false); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("removing it twice: %v", err)
	}
}

// TestDocsAfterRestore: an export carries what a sync needs. Restored into
// an empty database, the next sync finds every note and writes nothing.
func TestDocsAfterRestore(t *testing.T) {
	s, v := newStore(t)
	syncDocs(t, s, v, "handbook", docsV1(), core.DocSync{})
	var buf bytes.Buffer
	if err := s.Export(&buf, nil); err != nil {
		t.Fatal(err)
	}
	exp, dir := t.TempDir(), t.TempDir()
	if err := store.Untar(&buf, exp); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Restore(dir, exp); err != nil {
		t.Fatal(err)
	}
	s2, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	v2, err := s2.View("robin")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tracked(t, v), tracked(t, v2)) {
		t.Error("the tracked notes differ after export and restore")
	}
	if srcs := v2.DocSources(); len(srcs) != 1 || srcs[0].Name != "handbook" || srcs[0].Notes != 4 || srcs[0].Space != "robin" {
		t.Errorf("the source is not found through its notes: %+v", srcs)
	}
	before, err := v2.Ops("robin", 100000)
	if err != nil {
		t.Fatal(err)
	}
	res, plan, _ := syncDocs(t, s2, v2, "handbook", docsV1(), core.DocSync{})
	after, _ := v2.Ops("robin", 100000)
	if res != (core.DocResult{}) || len(plan.Notes) != 0 || len(after) != len(before) {
		t.Errorf("the first sync after a restore: %+v, %d notes sent, %d ops more", res, len(plan.Notes), len(after)-len(before))
	}
}

// TestDocsTrash: a source removed with its notes puts them in the trash.
func TestDocsTrash(t *testing.T) {
	s, v := newStore(t)
	syncDocs(t, s, v, "handbook", docsV1(), core.DocSync{})
	if n, err := v.RemoveDocs("handbook", true); err != nil || n != 4 {
		t.Fatalf("removing with trash: %d %v", n, err)
	}
	list, _ := v.Items("robin", func(it *core.Item) bool { return it.Tracked != nil })
	for _, it := range list {
		if it.State != core.StTrashed || it.Follows() {
			t.Errorf("%s: state %s, follows %v", it.Tracked.Path, it.State, it.Follows())
		}
	}
	// Synced again, the same notes follow their files again, out of the trash.
	if res, _, _ := syncDocs(t, s, v, "handbook", docsV1(), core.DocSync{}); res != (core.DocResult{Back: 4}) {
		t.Errorf("syncing a removed source again: %+v", res)
	}
	for p, it := range tracked(t, v) {
		if it.State != core.StUnsorted || !it.Follows() {
			t.Errorf("%s after the source came back: state %s, follows %v", p, it.State, it.Follows())
		}
	}
}
