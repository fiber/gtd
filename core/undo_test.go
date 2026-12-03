package core

import (
	"errors"
	"testing"
)

// TestUndo: what an op did is taken back by an op that sets the fields to
// what they were, while they still hold what the op set.
func TestUndo(t *testing.T) {
	w := personal(t)
	last := func() Op { return w.log[len(w.log)-1] }
	back := func(op Op, c *Comment) error {
		t.Helper()
		u, err := Undo(w.st, op, c)
		if err != nil {
			return err
		}
		u.Actor = "robin"
		_, err = w.apply(u)
		return err
	}
	w.must(w.create("robin", Item{ID: "a", Kind: KindAction, Title: "Call Kim", State: StNext}))
	created := last()

	// A change of state, and back; the way back can be taken back too.
	w.must(w.move("robin", "a", StDone))
	done := last()
	w.must(back(done, nil))
	if w.state("a") != StNext {
		t.Fatalf("after taking done back: %s", w.state("a"))
	}
	reopened := last()
	if err := back(done, nil); !errors.Is(err, ErrConflict) {
		t.Errorf("taking the same op back twice: %v", err)
	}
	w.must(back(reopened, nil))
	if w.state("a") != StDone {
		t.Errorf("after taking the way back back: %s", w.state("a"))
	}
	w.must(back(last(), nil))

	// A field: set, set again, and only the last one can be taken back.
	w.must(w.patch("robin", "a", "due", "2026-12-01"))
	first := last()
	w.must(w.patch("robin", "a", "due", "2026-12-05"))
	second := last()
	if err := back(first, nil); !errors.Is(err, ErrConflict) {
		t.Errorf("taking back a change that was changed again: %v", err)
	}
	w.must(back(second, nil))
	if got := w.st.Items["a"].Due; got != "2026-12-01" {
		t.Errorf("due after taking the second back: %q", got)
	}
	w.must(back(first, nil))
	if got := w.st.Items["a"].Due; got != "" {
		t.Errorf("due after taking the first back: %q", got)
	}
	// Another field changed meanwhile is no obstacle.
	w.must(w.patch("robin", "a", "title", "Call Kim about the boat"))
	title := last()
	w.must(w.patch("robin", "a", "energy", "low"))
	w.must(back(title, nil))
	if it := w.st.Items["a"]; it.Title != "Call Kim" || it.Energy != "low" {
		t.Errorf("after taking the title back: %q, energy %q", it.Title, it.Energy)
	}

	// A comment is deleted.
	_, err := w.apply(Op{Actor: "robin", Type: OpComment, Item: "a", Payload: mustJSON(Comment{Body: "wrong thread"})})
	w.must(err)
	said := last()
	var c Comment
	for _, x := range w.cms {
		c = *x
	}
	w.st.Comment = &c
	w.must(back(said, &c))
	if !w.cms[c.ID].Deleted {
		t.Error("the comment is still there")
	}
	if err := back(said, w.cms[c.ID]); !errors.Is(err, ErrConflict) {
		t.Errorf("deleting it twice: %v", err)
	}

	// What was clarified stays clarified.
	w.must(w.create("robin", Item{ID: "c", Kind: KindCapture, Title: "a thought"}))
	_, err = w.apply(Op{Actor: "robin", Type: OpTransition, Item: "c", BaseRev: w.st.Items["c"].Rev,
		Changes: []FieldChange{{Field: "kind", New: mustJSON(KindAction)}, {Field: "state", New: mustJSON(StNext)}}})
	w.must(err)
	if err := back(last(), nil); !errors.Is(err, ErrConflict) {
		t.Errorf("a clarified capture taken back: %v", err)
	}

	// A new item goes to the trash, once.
	w.must(back(created, nil))
	if w.state("a") != StTrashed {
		t.Errorf("after taking the creation back: %s", w.state("a"))
	}
	if err := back(created, nil); !errors.Is(err, ErrConflict) {
		t.Errorf("trashing it twice: %v", err)
	}
}
