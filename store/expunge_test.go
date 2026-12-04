package store

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
)

// TestExpunge: what has lain in the trash for 30 days is gone for good: the
// item, its thread, what the log said about it (also in a space it once
// left) and its files, unless something else carries them. The log still
// explains the state, and an export restores to the same database.
func TestExpunge(t *testing.T) {
	dir := t.TempDir()
	s := fixture(t, dir)
	defer s.Close()
	robin := must(s.View("robin"))
	later := s.Now().AddDate(0, 0, core.TrashDays+1)

	secret := must2(s.PutBlob(strings.NewReader("a recording nobody else has")))
	shared := must2(s.PutBlob(strings.NewReader("a file two items carry")))
	att := func(b blobInfo, name string) []core.Attachment {
		return []core.Attachment{{SHA256: b.sha, Name: name, MIME: "audio/webm", Size: b.size}}
	}
	voice := must(robin.Capture("the berth number is a secret", "", core.Source{Via: "web"}, att(secret, "voice.webm")))
	keep := must(robin.Capture("this one stays", "", core.Source{Via: "web"}, att(shared, "plan.pdf")))
	twin := must(robin.Capture("carries the same file, and goes", "", core.Source{Via: "web"}, att(shared, "plan.pdf")))
	must(robin.Apply("robin", core.Op{Via: "web", Type: core.OpComment, Item: voice.ID, Payload: raw(core.Comment{Body: "a word about the secret berth"})}))
	// One that travels: written in robin's space, moved to the shared one, trashed there.
	moved := must(robin.Capture("history in two spaces, harbour code QX93", "", core.Source{Via: "web"}, nil))
	must(robin.Apply("robin", core.Op{Via: "web", Type: core.OpTransition, Item: moved.ID, BaseRev: moved.Rev, Changes: []core.FieldChange{
		{Field: "kind", New: raw(core.KindNote)}, {Field: "state", New: raw(core.StUnsorted)}}}))
	must(robin.Move("robin", "net", moved.ID))
	// A project in the trash with an action that is not: it stays for now.
	proj, act := "01JD8X4Q9V3T6M2K7P5RYY0001", "01JD8X4Q9V3T6M2K7P5RYY0002"
	must(robin.Apply("robin",
		createOp(core.Item{ID: proj, Kind: core.KindProject, Title: "Refit the galley"}),
		createOp(core.Item{ID: act, Kind: core.KindAction, Title: "Measure the galley", Project: proj})))
	trash := func(space, id string) {
		t.Helper()
		it := must(must(s.View("robin")).Find(id))
		must(robin.Apply(space, moveOp(it, core.StTrashed)))
	}
	trash("robin", voice.ID)
	trash("robin", twin.ID)
	trash("net", moved.ID)
	trash("robin", proj)

	// Too early: nothing goes.
	if n, f, err := s.Expunge(s.Now().AddDate(0, 0, core.TrashDays-1)); err != nil || n != 0 || f != 0 {
		t.Fatalf("after 29 days: %d items, %d files, %v", n, f, err)
	}
	n, files, err := s.Expunge(later)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range check(s) {
		t.Errorf("after emptying the trash: %s", p)
	}
	robin = must(s.View("robin"))
	for _, id := range []string{voice.ID, twin.ID, moved.ID} {
		if _, err := robin.Find(id); err == nil {
			t.Errorf("item %s is still there", id)
		}
	}
	for _, id := range []string{keep.ID, proj, act} {
		if _, err := robin.Find(id); err != nil {
			t.Errorf("item %s: %v", id, err)
		}
	}
	if n < 3 || files < 1 {
		t.Errorf("%d items and %d files went", n, files)
	}
	if _, err := os.Stat(s.BlobPath(secret.sha)); !os.IsNotExist(err) {
		t.Errorf("the recording is still on disk: %v", err)
	}
	if _, err := os.Stat(s.BlobPath(shared.sha)); err != nil {
		t.Errorf("the file another item carries: %v", err)
	}
	// Nothing in the database says what the removed items said.
	for key, val := range dump(t, s) {
		for _, word := range []string{"secret", "QX93", "goes"} {
			if strings.Contains(val, word) {
				t.Errorf("%q is still in %s", word, key)
			}
		}
	}
	// The log of the space the moved note left names it, and no more.
	left := 0
	check0(scan(s.db, opPrefix("robin"), func(_ string, v []byte) error {
		var op core.Op
		check0(json.Unmarshal(v, &op))
		if op.Item == moved.ID {
			left++
			if op.Type != core.OpExpunge || len(op.Payload) > 0 || len(op.Changes) > 0 {
				t.Errorf("op %s about the moved note: %s", op.ID, v)
			}
		}
		return nil
	}))
	if left < 3 {
		t.Errorf("%d lines about the moved note in the space it left", left)
	}

	// An export of this restores to the same database, and holds none of it.
	exp, dir2 := t.TempDir(), t.TempDir()
	exportTo(t, s, exp)
	for name, data := range tree(t, exp) {
		if strings.Contains(data, "secret") || strings.Contains(data, "QX93") {
			t.Errorf("the export's %s holds what was removed", name)
		}
	}
	if _, err := Restore(dir2, exp); err != nil {
		t.Fatal(err)
	}
	s2 := must(Open(dir2))
	defer s2.Close()
	diffMaps(t, "restored after emptying the trash", dump(t, s2), dump(t, s))

	// Once the action is in the trash as well, both go; a second run finds nothing.
	trash("robin", act)
	if n, _, err := s.Expunge(s.Now().AddDate(0, 0, core.TrashDays+1)); err != nil || n != 2 {
		t.Errorf("project and action: %d, %v", n, err)
	}
	if n, _, err := s.Expunge(s.Now().AddDate(0, 0, core.TrashDays+1)); err != nil || n != 0 {
		t.Errorf("a second run: %d, %v", n, err)
	}
	for _, p := range check(s) {
		t.Errorf("at the end: %s", p)
	}
	// A file a kept snapshot still needs waits until that snapshot is gone.
	snapped := must2(s.PutBlob(strings.NewReader("a file a snapshot holds")))
	held := must(robin.Capture("in a snapshot", "", core.Source{Via: "web"}, att(snapped, "held.webm")))
	man := must(s.Snapshot("before"))
	trash("robin", held.ID)
	if n, f, err := s.Expunge(s.Now().AddDate(0, 0, core.TrashDays+1)); err != nil || n != 1 || f != 0 {
		t.Errorf("with a snapshot holding the file: %d items, %d files, %v", n, f, err)
	}
	if _, err := os.Stat(s.BlobPath(snapped.sha)); err != nil {
		t.Errorf("the snapshot's file: %v", err)
	}
	check0(os.RemoveAll(snapshotDir(dir, man.Name)))
	if n, f, err := s.Expunge(s.Now()); err != nil || n != 0 || f != 1 {
		t.Errorf("after the snapshot went: %d items, %d files, %v", n, f, err)
	}
	if _, err := os.Stat(s.BlobPath(snapped.sha)); !os.IsNotExist(err) {
		t.Errorf("the file is still there: %v", err)
	}
	// Nobody but the system empties the trash.
	if _, err := robin.Apply("robin", core.Op{Via: "web", Type: core.OpExpunge, Item: keep.ID}); err == nil {
		t.Error("a user's expunge op was taken")
	}
}
