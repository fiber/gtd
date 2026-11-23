package core

import (
	"errors"
	"strings"
	"testing"
)

// TestContactField: an action can name whom it is done with; it is a name
// on one line, any member may set it, and nothing else has one.
func TestContactField(t *testing.T) {
	for _, c := range []struct {
		name string
		it   Item
		ok   bool
	}{
		{"an action with a contact", Item{ID: "a", Kind: KindAction, State: StNext, Contact: "Firewood Example Ltd."}, true},
		{"a waiting action", Item{ID: "b", Kind: KindAction, State: StWaiting, WaitingOn: "Kim", Contact: "Kim Lee"}, true},
		{"a note", Item{ID: "c", Kind: KindNote, State: StUnsorted, Contact: "Kim Lee"}, false},
		{"a project", Item{ID: "d", Kind: KindProject, State: StActive, Contact: "Kim Lee"}, false},
		{"two lines", Item{ID: "e", Kind: KindAction, State: StNext, Contact: "Kim\nLee"}, false},
		{"spaces around", Item{ID: "f", Kind: KindAction, State: StNext, Contact: " Kim Lee "}, false},
		{"too long", Item{ID: "g", Kind: KindAction, State: StNext, Contact: strings.Repeat("n", 201)}, false},
	} {
		w := shared(t)
		err := w.create("robin", c.it)
		if c.ok != (err == nil) || err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// Another member sets it and takes it off again by a patch.
	w := shared(t)
	w.must(w.create("robin", Item{ID: "a", Kind: KindAction, State: StNext, Owner: "robin"}))
	_, err := w.apply(Op{Actor: "dana", Type: OpPatch, Item: "a", BaseRev: 1, Changes: []FieldChange{{Field: "contact", New: mustJSON("Kim Lee")}}})
	w.must(err)
	if w.st.Items["a"].Contact != "Kim Lee" {
		t.Errorf("after the patch: %+v", w.st.Items["a"])
	}
	_, err = w.apply(Op{Actor: "dana", Type: OpPatch, Item: "a", BaseRev: 2, Changes: []FieldChange{{Field: "contact", Old: mustJSON("Kim Lee")}}})
	w.must(err)
	if w.st.Items["a"].Contact != "" {
		t.Errorf("after clearing: %+v", w.st.Items["a"])
	}
	checkReplay(t, w)
}
