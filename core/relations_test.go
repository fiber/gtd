package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// relWorld is a shared space with a few projects, areas and actions.
func relWorld(t *testing.T) *world {
	w := shared(t)
	for _, it := range []Item{
		{ID: "store", Kind: KindProject, Title: "Data store"},
		{ID: "assist", Kind: KindProject, Title: "Assistant"},
		{ID: "reports", Kind: KindProject, Title: "Reports"},
		{ID: "part", Kind: KindProject, Title: "A part of the store", Parent: "store"},
		{ID: "work", Kind: KindArea, Title: "Work"},
		{ID: "home", Kind: KindArea, Title: "Home"},
		{ID: "garden", Kind: KindArea, Title: "Garden"},
		{ID: "act", Kind: KindAction, Title: "Check the import", Project: "store", Owner: "robin"},
		{ID: "loose", Kind: KindAction, Title: "Loose", Owner: "robin"},
		{ID: "note", Kind: KindNote, Title: "A note"},
	} {
		w.must(w.create("robin", it))
	}
	return w
}

// TestRelationRules: what builds_on, also_for and more_areas accept.
func TestRelationRules(t *testing.T) {
	for _, c := range []struct {
		name  string
		item  string
		field string
		value any
		setup func(w *world)
		want  string // "" for accepted, else a part of the error
	}{
		{"a project builds on another", "assist", "builds_on", []string{"store"}, nil, ""},
		{"on two", "assist", "builds_on", []string{"store", "reports"}, nil, ""},
		{"on itself", "assist", "builds_on", []string{"assist"}, nil, "does not build on itself"},
		{"twice", "assist", "builds_on", []string{"store", "store"}, nil, "lists store twice"},
		{"on something that is no project", "assist", "builds_on", []string{"act"}, nil, "is not a project in space"},
		{"on something that is not there", "assist", "builds_on", []string{"elsewhere"}, nil, "is not a project in space"},
		{"an action builds on nothing", "act", "builds_on", []string{"store"}, nil, "a action has no builds_on"},
		{"a cycle of two", "store", "builds_on", []string{"assist"},
			func(w *world) { w.must(w.patch("robin", "assist", "builds_on", []string{"store"})) }, "would create a cycle"},
		{"a cycle of three", "store", "builds_on", []string{"reports"}, func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
			w.must(w.patch("robin", "reports", "builds_on", []string{"assist"}))
		}, "would create a cycle"},
		{"on the project it is a part of", "part", "builds_on", []string{"store"}, nil, "which it is a part of"},
		{"on a part of itself", "store", "builds_on", []string{"part"}, nil, "which is a part of it"},
		{"becoming a part of what builds on it", "store", "parent", "assist",
			func(w *world) { w.must(w.patch("robin", "assist", "builds_on", []string{"store"})) }, "which is a part of it"},
		{"becoming a part of its foundation", "assist", "parent", "store",
			func(w *world) { w.must(w.patch("robin", "assist", "builds_on", []string{"store"})) }, "which it is a part of"},
		{"a parent moving under what builds on its part", "store", "parent", "assist",
			func(w *world) { w.must(w.patch("robin", "assist", "builds_on", []string{"part"})) }, "which is a part of it"},
		{"on a project in the trash", "assist", "builds_on", []string{"reports"},
			func(w *world) { w.must(w.move("robin", "reports", StTrashed)) }, "is in the trash"},

		{"an action also counts for a project", "act", "also_for", []string{"assist"}, nil, ""},
		{"for two", "act", "also_for", []string{"assist", "reports"}, nil, ""},
		{"twice", "act", "also_for", []string{"assist", "assist", "reports"}, nil, ""}, // named once (relate)
		{"for something that is no project", "act", "also_for", []string{"work"}, nil, "is not a project in space"},
		{"a note is also for a project", "note", "also_for", []string{"assist"},
			func(w *world) { w.must(w.patch("robin", "note", "project", "store")) }, ""},
		{"a note without a project: the first becomes its project", "note", "also_for", []string{"assist", "reports"}, nil, ""},
		{"a note for its own project again", "note", "also_for", []string{"store", "assist"},
			func(w *world) { w.must(w.patch("robin", "note", "project", "store")) }, ""}, // named once (relate)
		{"a note for something that is no project", "note", "also_for", []string{"work"},
			func(w *world) { w.must(w.patch("robin", "note", "project", "store")) }, "is not a project in space"},
		{"a note for a project in the trash", "note", "also_for", []string{"reports"},
			func(w *world) {
				w.must(w.patch("robin", "note", "project", "store"))
				w.must(w.move("robin", "reports", StTrashed))
			}, "is in the trash"},
		{"a project counts for no other project", "assist", "also_for", []string{"store"}, nil, "a project has no also_for"},
		{"for a project in the trash", "act", "also_for", []string{"reports"},
			func(w *world) { w.must(w.move("robin", "reports", StTrashed)) }, "is in the trash"},

		{"more areas without a first", "note", "more_areas", []string{"work"}, nil, ""}, // the first of them becomes the area
		{"an area that is none", "act", "more_areas", []string{"store"},
			func(w *world) { w.must(w.patch("robin", "act", "area", "work")) }, "is not a area in space"},
		{"an area has no areas", "work", "more_areas", []string{"home"}, nil, "a area has no more_areas"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := relWorld(t)
			if c.setup != nil {
				c.setup(w)
			}
			err := w.patch("robin", c.item, c.field, c.value)
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.want != "" && (err == nil || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("got %v, want an error with %q", err, c.want)
			}
			checkReplay(t, w)
		})
	}
	// A create must be in order by itself: nothing is filled in for it.
	w := relWorld(t)
	for name, it := range map[string]Item{
		"also for without a home project": {ID: "n1", Kind: KindAction, Owner: "robin", AlsoFor: []string{"assist"}},
		"more areas without an area":      {ID: "n2", Kind: KindNote, MoreAreas: []string{"work"}},
		"the home project named again":    {ID: "n3", Kind: KindAction, Owner: "robin", Project: "store", AlsoFor: []string{"store"}},
		"a note also for without a home":  {ID: "n4", Kind: KindNote, AlsoFor: []string{"assist"}},
	} {
		if err := w.create("robin", it); !errors.Is(err, ErrInvalid) {
			t.Errorf("create with %s: %v", name, err)
		}
	}
	w.must(w.create("robin", Item{ID: "ok", Kind: KindAction, Owner: "robin", Project: "store", AlsoFor: []string{"assist"}, Area: "work", MoreAreas: []string{"home"}}))
}

// TestRelate: the first area and the home project stay filled while there
// are others, and nothing is named twice.
func TestRelate(t *testing.T) {
	w := relWorld(t)
	it := func() *Item { return w.st.Items["act"] }
	// More areas on an item without one: the first becomes its area.
	w.must(w.patch("robin", "act", "more_areas", []string{"work", "home"}))
	if it().Area != "work" || !slices.Equal(it().MoreAreas, []string{"home"}) {
		t.Fatalf("after naming two areas: %q %v", it().Area, it().MoreAreas)
	}
	if !it().InArea("work") || !it().InArea("home") || it().InArea("garden") || it().InArea("") || !slices.Equal(it().Areas(), []string{"work", "home"}) {
		t.Errorf("InArea/Areas: %v", it().Areas())
	}
	// The area cleared: the next one takes its place.
	w.must(w.patch("robin", "act", "area", ""))
	if it().Area != "home" || len(it().MoreAreas) != 0 {
		t.Errorf("after clearing the area: %q %v", it().Area, it().MoreAreas)
	}
	// The area set to one of the others: it is named once.
	w.must(w.patch("robin", "act", "more_areas", []string{"work", "garden"}))
	w.must(w.patch("robin", "act", "area", "garden"))
	if it().Area != "garden" || !slices.Equal(it().MoreAreas, []string{"work"}) {
		t.Errorf("after making another area the first: %q %v", it().Area, it().MoreAreas)
	}
	// The same for the home project.
	w.must(w.patch("robin", "act", "also_for", []string{"assist", "reports"}))
	w.must(w.patch("robin", "act", "project", ""))
	if it().Project != "assist" || !slices.Equal(it().AlsoFor, []string{"reports"}) || !it().ForProject("reports") || it().ForProject("store") {
		t.Errorf("after clearing the home project: %q %v", it().Project, it().AlsoFor)
	}
	w.must(w.patch("robin", "act", "project", "reports"))
	if it().Project != "reports" || len(it().AlsoFor) != 0 {
		t.Errorf("after making the other one home: %q %v", it().Project, it().AlsoFor)
	}
	// An action without a project: the first it also counts for is its home.
	w.must(w.patch("robin", "loose", "also_for", []string{"store", "assist"}))
	if l := w.st.Items["loose"]; l.Project != "store" || !slices.Equal(l.AlsoFor, []string{"assist"}) || !slices.Equal(l.Projects(), []string{"store", "assist"}) {
		t.Errorf("also for on an action without a project: %q %v", l.Project, l.AlsoFor)
	}
	// The log explains it all: replaying gives the same items.
	checkReplay(t, w)
	// A reference that went to the trash later does not block other changes.
	w.must(w.move("robin", "assist", StTrashed))
	if err := w.patch("robin", "loose", "title", "Still editable"); err != nil {
		t.Errorf("an item that points at something trashed later cannot be changed: %v", err)
	}
}

// TestRollupRelations: a shared action is a next action for every project
// it counts for, and a project without its own rests on a live foundation.
func TestRollupRelations(t *testing.T) {
	type want struct {
		alive bool
		rests string
		stuck bool
		total int
	}
	for _, c := range []struct {
		name  string
		setup func(w *world)
		want  map[string]want
	}{
		{"own action", nil, map[string]want{
			"store": {alive: true, total: 1}, "assist": {stuck: true}, "reports": {stuck: true}}},
		{"shared action", func(w *world) { w.must(w.patch("robin", "act", "also_for", []string{"reports"})) }, map[string]want{
			"store": {alive: true, total: 1}, "reports": {alive: true, total: 1}, "assist": {stuck: true}}},
		{"resting on a live foundation", func(w *world) { w.must(w.patch("robin", "assist", "builds_on", []string{"store"})) }, map[string]want{
			"store": {alive: true, total: 1}, "assist": {rests: "Data store"}}},
		{"alive by itself, although it builds on something", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
			w.must(w.create("robin", Item{ID: "own", Kind: KindAction, Project: "assist", Owner: "robin"}))
		}, map[string]want{"assist": {alive: true, total: 1}}},
		{"the foundation is stuck", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
			w.must(w.move("robin", "act", StDone))
		}, map[string]want{"store": {stuck: true, total: 1}, "assist": {stuck: true}}},
		{"the foundation is done", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
			w.must(w.move("robin", "store", StDone))
		}, map[string]want{"assist": {stuck: true}}},
		{"the foundation is parked", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
			w.must(w.move("robin", "store", StSomeday))
		}, map[string]want{"assist": {stuck: true}}},
		{"the foundation is trashed", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
			w.must(w.move("robin", "store", StTrashed))
		}, map[string]want{"assist": {stuck: true}}},
		{"a foundation that only rests itself does not carry", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
			w.must(w.patch("robin", "reports", "builds_on", []string{"assist"}))
		}, map[string]want{"assist": {rests: "Data store"}, "reports": {stuck: true}}},
		{"two foundations, one alive", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"reports", "store"}))
		}, map[string]want{"assist": {rests: "Data store"}}},
		{"alive through a shared action of its foundation", func(w *world) {
			w.must(w.patch("robin", "assist", "builds_on", []string{"reports"}))
			w.must(w.patch("robin", "act", "also_for", []string{"reports"}))
		}, map[string]want{"reports": {alive: true, total: 1}, "assist": {rests: "Reports"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := relWorld(t)
			if c.setup != nil {
				c.setup(w)
			}
			rolls := Rollups(w.st, "2026-11-23")
			for id, want := range c.want {
				r := rolls[id]
				var rests []string
				for _, f := range r.Rests {
					rests = append(rests, f.Title)
				}
				if r.Alive != want.alive || strings.Join(rests, ",") != want.rests || r.Stuck() != want.stuck || r.Total != want.total {
					t.Errorf("%s: alive %v rests %v stuck %v total %d, want %+v", id, r.Alive, rests, r.Stuck(), r.Total, want)
				}
			}
		})
	}
}

// TestSharedActionMovesEveryProject: a shared action is done once, and with
// it every project it counted for is without a next action; what waited for
// it, in whichever project, goes on.
func TestSharedActionMovesEveryProject(t *testing.T) {
	w := relWorld(t)
	w.must(w.patch("robin", "act", "also_for", []string{"assist", "reports"}))
	w.must(w.create("robin", Item{ID: "after", Kind: KindAction, Project: "assist", Owner: "robin", BlockedBy: []string{"act"}}))
	if w.state("after") != StPlanned {
		t.Fatalf("the step behind the shared action is %s", w.state("after"))
	}
	if tails := PlanTails(w.st, "reports"); len(tails) != 1 || tails[0].ID != "act" {
		t.Errorf("the plan of a project it also counts for ends in %v", tails)
	}
	if tails := PlanTails(w.st, "assist"); len(tails) != 1 || tails[0].ID != "after" {
		t.Errorf("the plan it is a middle step of ends in %v", tails)
	}
	// New steps for a project it also counts for wait for it.
	ops, err := PlanSteps(w.st, w.st.Items["reports"], "robin", []NewStep{{Title: "Write it up"}}, w.id)
	if err != nil {
		t.Fatal(err)
	}
	var step Item
	if err := strict(ops[0].Payload, &step); err != nil || step.State != StPlanned || !slices.Equal(step.BlockedBy, []string{"act"}) {
		t.Errorf("the new step: %+v %v", step, err)
	}
	w.must(w.move("robin", "act", StDone))
	rolls := Rollups(w.st, "2026-11-23")
	if rolls["store"].Alive || rolls["reports"].Alive || !rolls["assist"].Alive || w.state("after") != StNext {
		t.Errorf("after it is done: store %v reports %v assist %v, the step behind it %s",
			rolls["store"].Alive, rolls["reports"].Alive, rolls["assist"].Alive, w.state("after"))
	}
	if rolls["store"].Done != 1 || rolls["reports"].Done != 1 || rolls["assist"].Done != 1 {
		t.Errorf("done counts: %d %d %d", rolls["store"].Done, rolls["reports"].Done, rolls["assist"].Done)
	}
	checkReplay(t, w)
}

// TestLeadsWithSharedActions: in Engage a shared action belongs to its home
// project; the projects it also counts for do not hide their own.
func TestLeadsWithSharedActions(t *testing.T) {
	items := []*Item{
		{ID: "a", Project: "store", AlsoFor: []string{"assist"}},
		{ID: "b", Project: "assist"},
		{ID: "c", Project: "store"},
	}
	leads, more := Leads(items, "2026-11-23")
	var got []string
	for _, it := range leads {
		got = append(got, it.ID)
	}
	if strings.Join(got, " ") != "a b" || more["a"] != 1 {
		t.Errorf("leads %v more %v", got, more)
	}
}

// TestRelocateRelations: what cannot come along to another space is let go.
func TestRelocateRelations(t *testing.T) {
	target := &State{Space: &Space{ID: "team", Kind: SpaceShared, Members: []string{"robin"}}, Items: map[string]*Item{}}
	moving := func(ids ...string) func(string) bool {
		return func(id string) bool { return slices.Contains(ids, id) }
	}
	a := &Item{ID: "a", Kind: KindAction, State: StNext, Owner: "robin", Project: "store", AlsoFor: []string{"assist", "reports"}, Area: "work", MoreAreas: []string{"home"}}
	if n := Relocate(a, target, moving("a", "store", "reports")); n.Project != "store" || !slices.Equal(n.AlsoFor, []string{"reports"}) || n.Area != "" || n.MoreAreas != nil {
		t.Errorf("with its home project: %+v", n)
	}
	if n := Relocate(a, target, moving("a", "reports")); n.Project != "reports" || n.AlsoFor != nil {
		t.Errorf("the home stays behind, another comes: project %q also %v", n.Project, n.AlsoFor)
	}
	if n := Relocate(a, target, moving("a")); n.Project != "" || n.AlsoFor != nil {
		t.Errorf("alone: project %q also %v", n.Project, n.AlsoFor)
	}
	p := &Item{ID: "assist", Kind: KindProject, State: StActive, BuildsOn: []string{"store", "reports"}}
	if n := Relocate(p, target, moving("assist", "reports")); !slices.Equal(n.BuildsOn, []string{"reports"}) {
		t.Errorf("a project and one of its foundations: %v", n.BuildsOn)
	}
	if n := Relocate(p, target, moving("assist")); n.BuildsOn != nil {
		t.Errorf("a project alone: %v", n.BuildsOn)
	}
}

// TestReviewPrepRests: a project that rests on a live foundation is not
// listed as stuck before the review; one with a stuck foundation is.
func TestReviewPrepRests(t *testing.T) {
	w := relWorld(t)
	w.must(w.patch("robin", "assist", "builds_on", []string{"store"}))
	stuck := func() string {
		var out []string
		for _, s := range ReviewPrep(w.st, "robin", "2026-11-23") {
			if s.Reason == PrepStuck {
				out = append(out, s.Item.ID)
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if got := stuck(); got != "part reports" {
		t.Errorf("stuck with a live foundation: %q", got)
	}
	w.must(w.move("robin", "act", StDone))
	if got := stuck(); got != "assist part reports store" {
		t.Errorf("stuck once the foundation has nothing left: %q", got)
	}
}

// TestFoundationsAndSupports: who builds on whom, without what is trashed.
func TestFoundationsAndSupports(t *testing.T) {
	w := relWorld(t)
	w.must(w.patch("robin", "assist", "builds_on", []string{"store", "reports"}))
	w.must(w.patch("robin", "reports", "builds_on", []string{"store"}))
	names := func(list []*Item) string {
		var out []string
		for _, it := range list {
			out = append(out, it.ID)
		}
		return strings.Join(out, " ")
	}
	if got := names(Foundations(w.st, w.st.Items["assist"])); got != "store reports" {
		t.Errorf("foundations: %s", got)
	}
	if got := names(Supports(w.st, "store")); got != "assist reports" {
		t.Errorf("supports: %s", got)
	}
	w.must(w.move("robin", "reports", StTrashed))
	if got := names(Foundations(w.st, w.st.Items["assist"])); got != "store" {
		t.Errorf("foundations without the trashed one: %s", got)
	}
	if got := names(Supports(w.st, "store")); got != "assist" {
		t.Errorf("supports without the trashed one: %s", got)
	}
}

// TestRepeatKeepsRelations: the next instance of a repeating action is in
// the same areas and counts for the same projects, as far as they are
// still there.
func TestRepeatKeepsRelations(t *testing.T) {
	w := relWorld(t)
	w.must(w.create("robin", Item{ID: "rep", Kind: KindAction, Title: "Check the backup", Owner: "robin", Repeat: "1w",
		Project: "store", AlsoFor: []string{"assist", "reports"}, Area: "work", MoreAreas: []string{"home"}}))
	w.must(w.move("robin", "reports", StTrashed))
	w.must(w.move("robin", "rep", StDone))
	var next *Item
	for _, it := range w.st.Items {
		if it.Title == "Check the backup" && it.ID != "rep" {
			next = it
		}
	}
	if next == nil || next.Project != "store" || !slices.Equal(next.AlsoFor, []string{"assist"}) || next.Area != "work" || !slices.Equal(next.MoreAreas, []string{"home"}) {
		t.Errorf("the next instance: %+v", next)
	}
}

// TestNoteAlsoFor: a note is also for other projects like an action is, the
// next one becomes its home when the home is cleared, and it makes no
// project alive.
func TestNoteAlsoFor(t *testing.T) {
	w := relWorld(t)
	note := func() *Item { return w.st.Items["note"] }
	w.must(w.patch("robin", "note", "project", "store"))
	w.must(w.patch("robin", "note", "also_for", []string{"assist", "reports"}))
	if !note().ForProject("store") || !note().ForProject("assist") || !note().ForProject("reports") || note().ForProject("part") {
		t.Errorf("ForProject: %q %v", note().Project, note().AlsoFor)
	}
	rolls := Rollups(w.st, "2026-11-23")
	if r := rolls["assist"]; r.Alive || r.Total != 0 {
		t.Errorf("a note made a project alive or was counted: %+v", r)
	}
	w.must(w.patch("robin", "note", "project", ""))
	if note().Project != "assist" || !slices.Equal(note().AlsoFor, []string{"reports"}) {
		t.Errorf("after clearing the home: %q %v", note().Project, note().AlsoFor)
	}
	// Moved along with one of its projects, it keeps only what moves too.
	other := &State{Space: &Space{ID: "robin", Kind: SpacePersonal, Members: []string{"robin"}}, Items: map[string]*Item{}}
	moved := Relocate(note(), other, func(id string) bool { return id == "reports" })
	if moved.Project != "reports" || len(moved.AlsoFor) != 0 {
		t.Errorf("relocated: %q %v", moved.Project, moved.AlsoFor)
	}
}
