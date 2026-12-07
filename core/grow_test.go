package core

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// run applies ops as actor and fails the test if Apply refuses one.
func (w *world) run(t *testing.T, actor string, ops []Op, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		op.Actor = actor
		if _, err := w.apply(op); err != nil {
			t.Fatalf("Apply refuses %s %s %s: %v", op.Type, op.Payload, fmt.Sprint(op.Changes), err)
		}
	}
}

// shape lists the actions as title/state@project<blockers, sorted.
func (w *world) shape() string {
	var out []string
	for _, it := range w.st.Items {
		if it.Kind == KindAction {
			out = append(out, it.Title+"/"+it.State+"@"+it.Project+"<"+strings.Join(it.BlockedBy, ","))
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestStepBeside(t *testing.T) {
	for _, c := range []struct {
		name         string
		of           Item
		before, link bool
		want         string
	}{
		{"before: the action waits for the new step", Item{Project: "p"}, true, true, "new/next@p< of/planned@p<n"},
		{"before, not a prerequisite", Item{Project: "p"}, true, false, "new/next@p< of/next@p<"},
		{"after: the new step waits", Item{Project: "p"}, false, true, "new/planned@p<a of/next@p<"},
		{"before keeps what it waited for already", Item{BlockedBy: []string{"old"}}, true, true, "new/next@< of/planned@<old,n old/next@<"},
		{"after a finished action: nothing to wait for", Item{Project: "p", State: StDone}, false, true, "new/next@p< of/done@p<"},
		{"before a waiting action", Item{State: StWaiting, WaitingOn: "Kim"}, true, true, "new/next@< of/planned@<n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := personal(t)
			w.must(w.create("robin", Item{ID: "p", Kind: KindProject}))
			w.must(w.create("robin", Item{ID: "ar", Kind: KindArea, Title: "Home"}))
			w.must(w.create("robin", Item{ID: "old", Kind: KindAction, Title: "old"}))
			of := c.of
			of.ID, of.Kind, of.Title, of.Area = "a", KindAction, "of", "ar"
			done := of.State == StDone
			if done {
				of.State = ""
			}
			w.must(w.create("robin", of))
			if done {
				w.must(w.move("robin", "a", StDone))
			}
			ops, err := StepBeside(w.st, w.st.Items["a"], "n", " new ", "robin", c.before, c.link)
			w.run(t, "robin", ops, err)
			got := w.shape()
			if !strings.Contains(c.want, "old/") {
				got = strings.TrimSuffix(got, " old/next@<")
			}
			if got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
			if n := w.st.Items["n"]; n.Owner != "robin" || n.Area != "ar" {
				t.Errorf("new step: owner %q area %q", n.Owner, n.Area)
			}
		})
	}
	w := personal(t)
	w.must(w.create("robin", Item{ID: "note", Kind: KindNote, Title: "n"}))
	w.action("a", "robin")
	if _, err := StepBeside(w.st, w.st.Items["note"], "n", "x", "robin", true, true); err == nil {
		t.Error("a step before a note is accepted")
	}
	if _, err := StepBeside(w.st, w.st.Items["a"], "n", "two\nlines", "robin", true, true); err == nil {
		t.Error("a title of two lines is accepted")
	}
}

func TestBecomeProject(t *testing.T) {
	w := personal(t)
	w.must(w.create("robin", Item{ID: "home", Kind: KindProject, Title: "Home"}))
	mk := func(id, project string, by ...string) {
		w.must(w.create("robin", Item{ID: id, Kind: KindAction, Title: id, Project: project, BlockedBy: by}))
	}
	// A chain without a project, one member of it finished, and a bystander.
	mk("a", "")
	mk("b", "", "a")
	mk("c", "", "b")
	mk("gone", "")
	w.must(w.move("robin", "gone", StDone))
	mk("alone", "")
	// b carries what an action has and a project has not, and what both have.
	for field, v := range map[string]any{"context": "calls", "energy": "low", "time": "15m", "body": "The plan so far.", "target": "2027-01-15"} {
		w.must(w.patch("robin", "b", field, v))
	}
	ops, err := BecomeProject(w.st, w.st.Items["b"])
	w.run(t, "robin", ops, err)
	// b is the project now; what came before it and what waited for it are
	// its steps, and c no longer waits for anything.
	b := w.st.Items["b"]
	if b.Kind != KindProject || b.State != StActive || b.Body != "The plan so far." || b.Target != "2027-01-15" ||
		b.Context != "" || b.Energy != "" || b.Time != "" || len(b.BlockedBy) != 0 || b.Owner != "" || b.Project != "" {
		t.Errorf("the project: %+v", b)
	}
	if a, c := w.st.Items["a"], w.st.Items["c"]; a.Project != "b" || a.State != StNext || c.Project != "b" || c.State != StNext || len(c.BlockedBy) != 0 {
		t.Errorf("its steps: a %+v, c %+v", a, c)
	}
	if x := w.st.Items["alone"]; x.Project != "" {
		t.Errorf("a bystander moved in: %+v", x)
	}
	// Inside a project it becomes a sub-project and takes its chain along,
	// not what is in another project.
	mk("x", "home")
	mk("y", "home", "x")
	mk("z", "", "x")
	ops, err = BecomeProject(w.st, w.st.Items["x"])
	w.run(t, "robin", ops, err)
	if x := w.st.Items["x"]; x.Kind != KindProject || x.Parent != "home" || x.Project != "" || w.st.Items["y"].Project != "x" || w.st.Items["z"].Project != "" {
		t.Errorf("sub-project: %+v, %s", x, w.shape())
	}
	if _, err := BecomeProject(w.st, w.st.Items["gone"]); err == nil {
		t.Error("a finished action became a project")
	}
	// Nothing else changes its kind, and a project does not go back.
	if _, err := w.apply(Op{Actor: "robin", Type: OpTransition, Item: "b", BaseRev: b.Rev, Changes: []FieldChange{{Field: "kind", New: mustJSON(KindAction)}, {Field: "state", New: mustJSON(StNext)}}}); err == nil {
		t.Error("a project became an action")
	}
}

func TestDelegate(t *testing.T) {
	// In a personal space anyone is a name: the action waits for them.
	w := personal(t)
	w.must(w.create("robin", Item{ID: "a", Kind: KindAction, Title: "a", Body: "what I found"}))
	ops, member, err := Delegate(w.st, w.st.Items["a"], "robin", " Kim ")
	w.run(t, "robin", ops, err)
	if a := w.st.Items["a"]; member || a.State != StWaiting || a.WaitingOn != "Kim" || a.Owner != "robin" || a.Body != "what I found" {
		t.Errorf("personal: member %v, %+v", member, a)
	}
	if _, _, err := Delegate(w.st, w.st.Items["a"], "robin", "Kim"); err == nil {
		t.Error("giving it to Kim twice is accepted")
	}
	w.must(w.create("robin", Item{ID: "s", Kind: KindAction, Title: "s", State: StSomeday}))
	ops, _, err = Delegate(w.st, w.st.Items["s"], "robin", "Kim")
	w.run(t, "robin", ops, err)
	if s := w.st.Items["s"]; s.State != StWaiting || s.WaitingOn != "Kim" {
		t.Errorf("from someday: %s, waiting for %q", s.State, s.WaitingOn)
	}
	for _, bad := range []string{"", "robin", "two\nlines"} {
		if _, _, err := Delegate(w.st, w.st.Items["a"], "robin", bad); err == nil {
			t.Errorf("giving it to %q is accepted", bad)
		}
	}

	// In a shared space a member becomes the owner; someone else is a name.
	w = shared(t)
	w.action("a", "robin")
	ops, member, err = Delegate(w.st, w.st.Items["a"], "robin", "Dana")
	w.run(t, "robin", ops, err)
	if a := w.st.Items["a"]; !member || a.Owner != "dana" || a.DelegatedBy != "robin" || a.State != StNext {
		t.Errorf("shared, a member: member %v, owner %q by %q, %s", member, a.Owner, a.DelegatedBy, a.State)
	}
	w.action("b", "robin")
	ops, member, err = Delegate(w.st, w.st.Items["b"], "robin", "the plumber")
	w.run(t, "robin", ops, err)
	if b := w.st.Items["b"]; member || b.Owner != "robin" || b.WaitingOn != "the plumber" || b.State != StWaiting {
		t.Errorf("shared, a name: member %v, %+v", member, b)
	}
}
