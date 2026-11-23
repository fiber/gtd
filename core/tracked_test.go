package core

import (
	"errors"
	"strings"
	"testing"
)

func TestValidSourceAndPath(t *testing.T) {
	for name, want := range map[string]bool{
		"handbook": true, "team-docs_2.x": true, "9lives": true,
		"": false, "-x": false, ".x": false, "Upper": false, "a b": false, "a/b": false,
		strings.Repeat("a", 40): true, strings.Repeat("a", 41): false,
	} {
		if ValidSource(name) != want {
			t.Errorf("ValidSource(%q) = %v", name, !want)
		}
	}
	for p, want := range map[string]bool{
		"a.md": true, "guide/set up.md": true, "ä/ö.md": true,
		"": false, "/a.md": false, "a//b.md": false, "../a.md": false, "a/./b.md": false, "a\\b.md": false, "a\nb.md": false,
	} {
		if ValidDocPath(p) != want {
			t.Errorf("ValidDocPath(%q) = %v", p, !want)
		}
	}
}

// TestTracked: a tracked note follows its file. Only a sync makes one, moves
// its marker, or changes its title and text; everything else about it is the
// user's, and once its file is gone it is a note like any other.
func TestTracked(t *testing.T) {
	w := personal(t)
	mark := Tracked{By: "robin", Source: "handbook", Path: "guide/setup.md", Hash: "h1", File: "f1"}
	sync := func(op Op) error {
		op.Actor, op.Via = "robin", ViaDocs
		_, err := w.apply(op)
		return err
	}
	create := func(via string, it Item) error {
		_, err := w.apply(Op{Actor: "robin", Via: via, Type: OpCreate, Payload: mustJSON(it)})
		return err
	}
	w.must(create(ViaDocs, Item{ID: "doc", Kind: KindNote, Title: "Setting up", Body: "as in the file", Original: "# Setting up\n\nas in the file", Tracked: &mark}))
	w.must(w.create("robin", Item{ID: "plain", Kind: KindNote, Title: "mine"}))
	w.must(w.create("robin", Item{ID: "proj", Kind: KindProject, Title: "a project"}))
	rev := func() uint64 { return w.st.Items["doc"].Rev }
	patchDocs := func(field string, value any) error {
		return sync(Op{Type: OpPatch, Item: "doc", BaseRev: rev(), Changes: []FieldChange{{Field: field, New: mustJSON(value)}}})
	}

	for _, c := range []struct {
		name string
		do   func() error
		want string // "" = allowed; else a part of the refusal
	}{
		{"made by hand", func() error {
			return create("web", Item{ID: "forged", Kind: KindNote, Title: "x", Tracked: &mark})
		}, "made by `gtd docs sync`"},
		{"an action that follows a file", func() error {
			return create(ViaDocs, Item{ID: "act", Kind: KindAction, Title: "x", Owner: "robin", Tracked: &mark})
		}, "only a note can follow a source"},
		{"a bad source name", func() error {
			return create(ViaDocs, Item{ID: "bad1", Kind: KindNote, Title: "x", Tracked: &Tracked{By: "robin", Source: "Hand Book", Path: "a.md"}})
		}, "source name"},
		{"a path that climbs out", func() error {
			return create(ViaDocs, Item{ID: "bad2", Kind: KindNote, Title: "x", Tracked: &Tracked{By: "robin", Source: "handbook", Path: "../a.md"}})
		}, "path"},
		{"nobody's source", func() error {
			return create(ViaDocs, Item{ID: "bad3", Kind: KindNote, Title: "x", Tracked: &Tracked{Source: "handbook", Path: "a.md"}})
		}, "whose source"},
		{"title by hand", func() error { return w.patch("robin", "doc", "title", "mine") }, "this note follows handbook/guide/setup.md: change it there"},
		{"body by hand", func() error { return w.patch("robin", "doc", "body", "mine") }, "this note follows handbook/guide/setup.md: change it there"},
		{"marker by hand", func() error { return w.patch("robin", "doc", "tracked", nil) }, "set by `gtd docs sync`"},
		{"marker onto a plain note by hand", func() error { return w.patch("robin", "plain", "tracked", mark) }, "set by `gtd docs sync`"},
		{"filed by hand", func() error { return w.patch("robin", "doc", "project", "proj") }, ""},
		{"restricted by hand", func() error { return w.patch("robin", "doc", "restrict", RestrictPrivate) }, ""},
		{"confidential by hand", func() error { return w.patch("robin", "doc", "confidential", true) }, ""},
		{"archived by hand", func() error { return w.move("robin", "doc", StArchived) }, ""},
		{"title by a sync", func() error { return patchDocs("title", "Setting up, again") }, ""},
		{"body by a sync, of a locked note", func() error { return patchDocs("body", "as in the file now") }, ""},
		{"original stays", func() error { return patchDocs("original", "other") }, "original"},
		{"renamed by a sync", func() error {
			m := mark
			m.Path = "guide/install.md"
			return patchDocs("tracked", m)
		}, ""},
		{"body by hand after the rename", func() error { return w.patch("robin", "doc", "body", "mine") }, "follows handbook/guide/install.md"},
		{"gone", func() error {
			m := mark
			m.Path, m.Gone = "guide/install.md", "2026-11-23"
			return patchDocs("tracked", m)
		}, ""},
		{"body by hand once the file is gone", func() error { return w.patch("robin", "doc", "body", "mine now") }, ""},
		{"marker by hand, even then", func() error { return w.patch("robin", "doc", "tracked", nil) }, "set by `gtd docs sync`"},
	} {
		err := c.do()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want a refusal with %q", c.name, err, c.want)
		case c.want != "" && !errors.Is(err, ErrInvalid):
			t.Errorf("%s: %v is not an invalid op", c.name, err)
		}
	}
	got := w.st.Items["doc"]
	if got.Follows() || got.Tracked.Gone != "2026-11-23" || got.Body != "mine now" || got.Title != "Setting up, again" ||
		got.Original != "# Setting up\n\nas in the file" || got.Project != "proj" || got.Restrict != RestrictPrivate || !got.Confidential {
		t.Errorf("the note in the end: %+v (marker %+v)", got, got.Tracked)
	}
	checkReplay(t, w)
}
