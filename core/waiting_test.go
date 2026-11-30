package core

import "testing"

// TestWaitRule: an action's state follows its "waiting for", and the name
// goes when the action is next again.
func TestWaitRule(t *testing.T) {
	for _, c := range []struct {
		name      string
		run       func(w *world) error
		state, on string
	}{
		{"naming someone on a next action", func(w *world) error {
			return w.patch("robin", "a", "waiting_on", "Kim")
		}, StWaiting, "Kim"},
		{"another name while waiting", func(w *world) error {
			w.must(w.patch("robin", "a", "waiting_on", "Kim"))
			return w.patch("robin", "a", "waiting_on", "Lee")
		}, StWaiting, "Lee"},
		{"the name cleared", func(w *world) error {
			w.must(w.patch("robin", "a", "waiting_on", "Kim"))
			return w.patch("robin", "a", "waiting_on", "")
		}, StNext, ""},
		{"back to next", func(w *world) error {
			w.must(w.patch("robin", "a", "waiting_on", "Kim"))
			return w.move("robin", "a", StNext)
		}, StNext, ""},
		{"waiting without a name stays as it is", func(w *world) error {
			return w.move("robin", "a", StWaiting)
		}, StWaiting, ""},
		{"done keeps who it waited for", func(w *world) error {
			w.must(w.patch("robin", "a", "waiting_on", "Kim"))
			return w.move("robin", "a", StDone)
		}, StDone, "Kim"},
		{"someday is not touched", func(w *world) error {
			w.must(w.move("robin", "a", StSomeday))
			return w.patch("robin", "a", "waiting_on", "Kim")
		}, StSomeday, "Kim"},
		{"another field changes nothing", func(w *world) error {
			return w.patch("robin", "a", "title", "renamed")
		}, StNext, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := personal(t)
			w.action("a", "robin")
			if err := c.run(w); err != nil {
				t.Fatal(err)
			}
			if it := w.st.Items["a"]; it.State != c.state || it.WaitingOn != c.on {
				t.Errorf("state %s waiting for %q, want %s %q", it.State, it.WaitingOn, c.state, c.on)
			}
		})
	}
}

// TestFileRule: a note's state follows whether it has a place.
func TestFileRule(t *testing.T) {
	w := personal(t)
	w.must(w.create("robin", Item{ID: "ar", Kind: KindArea, Title: "Knowledge"}))
	w.must(w.create("robin", Item{ID: "p", Kind: KindProject, Title: "p"}))
	w.must(w.create("robin", Item{ID: "n", Kind: KindNote, Title: "n"}))
	step := func(field string, value any, want string) {
		t.Helper()
		w.must(w.patch("robin", "n", field, value))
		if got := w.state("n"); got != want {
			t.Errorf("after %s=%v: %s, want %s", field, value, got, want)
		}
	}
	step("title", "LLM theory", StUnsorted) // another field changes nothing
	step("area", "ar", StFiled)
	step("project", "p", StFiled)
	step("area", "", StFiled) // the project is still its place
	step("project", "", StUnsorted)
	step("project", "p", StFiled)
	w.must(w.move("robin", "n", StArchived))
	step("project", "", StArchived) // an archived note stays archived
	// A note that had a place before the rule: the catch-up files it, once.
	w.st.Items["old"] = &Item{V: Version, ID: "old", Space: "robin", Kind: KindNote, State: StUnsorted, Title: "old", Area: "ar", Rev: 1}
	w.must(w.create("robin", Item{ID: "loose", Kind: KindNote, Title: "loose"}))
	ops := FileLoose(w.st)
	if len(ops) != 1 || ops[0].Item != "old" {
		t.Fatalf("catch-up: %+v", ops)
	}
	w.run(t, "robin", ops, nil)
	if w.state("old") != StFiled || w.state("loose") != StUnsorted || len(FileLoose(w.st)) != 0 {
		t.Errorf("after the catch-up: old %s, loose %s", w.state("old"), w.state("loose"))
	}
}
