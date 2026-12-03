package core

import (
	"errors"
	"testing"
)

// TestDocumentsOnly: a collection of documents takes notes and nothing
// else; a shared space of the earlier kind takes what it took; the mark
// for every member's Inbox page is for a note of a shared space.
func TestDocumentsOnly(t *testing.T) {
	w := shared(t)
	w.st.Space.Docs = true
	for _, c := range []struct {
		it   Item
		want error
	}{
		{Item{ID: "n", Kind: KindNote, Title: "Handbook"}, nil},
		{Item{ID: "a", Kind: KindAction, Title: "Call", Owner: "robin"}, ErrInvalid},
		{Item{ID: "p", Kind: KindProject, Title: "Plan"}, ErrInvalid},
		{Item{ID: "ar", Kind: KindArea, Title: "Area"}, ErrInvalid},
		{Item{ID: "c", Kind: KindCapture, Title: "Thought"}, ErrInvalid},
	} {
		if err := w.create("robin", c.it); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Errorf("a %s in a collection of documents: %v, want %v", c.it.Kind, err, c.want)
		}
	}
	w.must(w.patch("dana", "n", "inbox_all", true))
	if !w.st.Items["n"].InboxAll {
		t.Error("inbox_all was not set")
	}
	w.must(w.patch("robin", "n", "title", "Handbook 2")) // what is there can be worked on

	old := shared(t)
	old.must(old.create("robin", Item{ID: "a", Kind: KindAction, Title: "Call", Owner: "robin"}))
	if err := old.patch("robin", "a", "inbox_all", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("inbox_all on an action: %v", err)
	}
}
