package core

import (
	"sort"
	"strings"
	"testing"
)

func TestAreaScope(t *testing.T) {
	w := personal(t)
	mk := func(it Item) {
		t.Helper()
		it.Title = it.ID
		w.must(w.create("robin", it))
	}
	mk(Item{ID: "nis", Kind: KindArea})
	mk(Item{ID: "nuro", Kind: KindArea})
	// The area's project, a sub-project, and what is in them.
	mk(Item{ID: "p", Kind: KindProject, Area: "nis"})
	mk(Item{ID: "sub", Kind: KindProject, Parent: "p"})
	mk(Item{ID: "p-act", Kind: KindAction, Project: "p"})
	mk(Item{ID: "p-note", Kind: KindNote, Project: "p", State: StFiled})
	mk(Item{ID: "sub-act", Kind: KindAction, Project: "sub"})
	// An action of the area whose project is not in it: the project, its
	// notes and its other actions come with it; the project's parent does not.
	mk(Item{ID: "top", Kind: KindProject})
	mk(Item{ID: "q", Kind: KindProject, Parent: "top"})
	mk(Item{ID: "q-act", Kind: KindAction, Project: "q", Area: "nis"})
	mk(Item{ID: "q-other", Kind: KindAction, Project: "q"})
	mk(Item{ID: "q-note", Kind: KindNote, Project: "q", State: StFiled})
	// Counts for a project of the area besides its own.
	mk(Item{ID: "also", Kind: KindAction, Project: "top", AlsoFor: []string{"p"}})
	// Tied by "waits for", one step, in both directions.
	mk(Item{ID: "before", Kind: KindAction})
	mk(Item{ID: "far", Kind: KindAction})
	mk(Item{ID: "loose", Kind: KindAction, Area: "nis", BlockedBy: []string{"before"}})
	mk(Item{ID: "after", Kind: KindAction, BlockedBy: []string{"loose"}})
	mk(Item{ID: "after2", Kind: KindAction, BlockedBy: []string{"after"}})
	mk(Item{ID: "second", Kind: KindNote, MoreAreas: []string{"nis"}, Area: "nuro", State: StFiled})
	// The other area, the inbox, and the trash.
	mk(Item{ID: "r", Kind: KindProject, Area: "nuro"})
	mk(Item{ID: "r-act", Kind: KindAction, Project: "r"})
	mk(Item{ID: "nuro-note", Kind: KindNote, Area: "nuro", State: StFiled})
	mk(Item{ID: "cap", Kind: KindCapture})
	mk(Item{ID: "binned", Kind: KindAction, Project: "p"})
	w.must(w.move("robin", "binned", StTrashed))

	var got []string
	for id := range AreaScope(w.st, "nis") {
		got = append(got, id)
	}
	sort.Strings(got)
	want := "after also before loose nis p p-act p-note q q-act q-note q-other second sub sub-act"
	if strings.Join(got, " ") != want {
		t.Errorf("scope of nis:\n got  %s\n want %s", strings.Join(got, " "), want)
	}
	if n := len(AreaScope(w.st, "p")); n != 0 {
		t.Errorf("a project as the area: %d items in scope", n)
	}
	if n := len(AreaScope(w.st, "nowhere")); n != 0 {
		t.Errorf("an area that does not exist: %d items in scope", n)
	}
}

// TestAreaOpen: what belongs to an area (itself, through a project, through
// a project above), what is open in it, and Engage narrowed to it.
func TestAreaOpen(t *testing.T) {
	w := personal(t)
	mk := func(it Item) {
		t.Helper()
		it.Title = it.ID
		w.must(w.create("robin", it))
	}
	mk(Item{ID: "read", Kind: KindArea})
	mk(Item{ID: "home", Kind: KindArea})
	mk(Item{ID: "p", Kind: KindProject, Area: "read"})
	mk(Item{ID: "sub", Kind: KindProject, Parent: "p"})
	mk(Item{ID: "idea", Kind: KindProject, Area: "read", State: StSomeday})
	mk(Item{ID: "q", Kind: KindProject, Area: "home"})
	mk(Item{ID: "a-direct", Kind: KindAction, Area: "read"})
	mk(Item{ID: "b-project", Kind: KindAction, Project: "p"})
	mk(Item{ID: "c-sub", Kind: KindAction, Project: "sub", BlockedBy: []string{"b-project"}})
	mk(Item{ID: "d-waiting", Kind: KindAction, Area: "read", State: StWaiting, WaitingOn: "Kim"})
	mk(Item{ID: "e-someday", Kind: KindAction, Area: "read", State: StSomeday})
	mk(Item{ID: "f-done", Kind: KindAction, Area: "read"})
	w.must(w.move("robin", "f-done", StDone))
	mk(Item{ID: "g-also", Kind: KindAction, Project: "q", AlsoFor: []string{"sub"}})
	mk(Item{ID: "h-other", Kind: KindAction, Project: "q"})
	mk(Item{ID: "i-none", Kind: KindAction})
	ids := func(list []*Item) string {
		var out []string
		for _, it := range list {
			out = append(out, it.ID)
		}
		return strings.Join(out, " ")
	}
	projects, actions := AreaOpen(w.st, "read")
	if got, want := ids(projects), "idea p sub"; got != want {
		t.Errorf("projects: %s, want %s", got, want)
	}
	if got, want := ids(actions), "a-direct b-project g-also d-waiting c-sub e-someday"; got != want {
		t.Errorf("actions: %s, want %s", got, want)
	}
	// A project's own page: what is open in it and below it.
	for project, want := range map[string][2]string{
		"p":    {"sub", "b-project g-also c-sub"},
		"sub":  {"", "g-also c-sub"},
		"q":    {"", "g-also h-other"},
		"idea": {"", ""},
	} {
		projects, actions := ProjectOpen(w.st, project)
		if got := [2]string{ids(projects), ids(actions)}; got != want {
			t.Errorf("ProjectOpen(%s): %q, want %q", project, got, want)
		}
	}
	got := ids(Engage(w.st, "robin", "2026-11-30", EngageFilter{Area: "read"}))
	if want := "a-direct b-project g-also"; got != want {
		t.Errorf("Engage in the area: %s, want %s", got, want)
	}
	if n := len(Engage(w.st, "robin", "2026-11-30", EngageFilter{Area: "elsewhere"})); n != 0 {
		t.Errorf("Engage in an area of another space: %d", n)
	}
	if n := len(Engage(w.st, "robin", "2026-11-30", EngageFilter{})); n != 5 {
		t.Errorf("Engage without an area: %d, want 5", n)
	}
	// "No area" finds what is in none, itself or through its projects.
	if got, want := ids(Engage(w.st, "robin", "2026-11-30", EngageFilter{Area: NoArea})), "i-none"; got != want {
		t.Errorf("Engage in no area: %s, want %s", got, want)
	}
	for id, want := range map[string]bool{"i-none": true, "h-other": false, "a-direct": false, "c-sub": false, "q": false, "read": false} {
		if got := UnderArea(w.st, w.st.Items[id], NoArea); got != want {
			t.Errorf("%s in no area: %v", id, got)
		}
	}
}

// TestSubAreas: an area may lie in another; what is in the lower one is in
// the upper one too, for lists and for an agent's scope.
func TestSubAreas(t *testing.T) {
	w := personal(t)
	mk := func(it Item) error {
		it.Title = it.ID
		return w.create("robin", it)
	}
	w.must(mk(Item{ID: "work", Kind: KindArea}))
	w.must(mk(Item{ID: "net", Kind: KindArea, Parent: "work"}))
	w.must(mk(Item{ID: "lab", Kind: KindArea, Parent: "net"}))
	w.must(mk(Item{ID: "home", Kind: KindArea}))
	w.must(mk(Item{ID: "p", Kind: KindProject, Area: "lab"}))
	w.must(mk(Item{ID: "a", Kind: KindAction, Project: "p"}))
	w.must(mk(Item{ID: "b", Kind: KindAction, Area: "net"}))
	w.must(mk(Item{ID: "c", Kind: KindAction, Area: "home"}))
	if err := mk(Item{ID: "bad", Kind: KindArea, Parent: "p"}); err == nil {
		t.Error("an area under a project is accepted")
	}
	if err := mk(Item{ID: "bad2", Kind: KindProject, Parent: "work"}); err == nil {
		t.Error("a project whose parent is an area is accepted")
	}
	if err := w.patch("robin", "work", "parent", "lab"); err == nil {
		t.Error("an area under its own sub-area is accepted")
	}
	if got := AreaPath(w.st, "lab"); got != "work › net › lab" {
		t.Errorf("path: %q", got)
	}
	for _, c := range []struct {
		item, area string
		want       bool
	}{{"a", "work", true}, {"a", "net", true}, {"a", "lab", true}, {"b", "work", true}, {"b", "lab", false}, {"c", "work", false}, {"lab", "work", true}, {"work", "lab", false}} {
		if got := UnderArea(w.st, w.st.Items[c.item], c.area); got != c.want {
			t.Errorf("%s under %s: %v", c.item, c.area, got)
		}
	}
	var got []string
	for id := range AreaScope(w.st, "net") {
		got = append(got, id)
	}
	sort.Strings(got)
	if want := "a b lab net p"; strings.Join(got, " ") != want {
		t.Errorf("scope of net: %s, want %s", strings.Join(got, " "), want)
	}
	_, actions := AreaOpen(w.st, "work")
	if len(actions) != 2 {
		t.Errorf("open actions under work: %d, want 2", len(actions))
	}
}

// TestRestrictFromArea: a mark on an area holds for what is in it, in its
// sub-areas and in their projects; the stricter of area and own mark wins.
func TestRestrictFromArea(t *testing.T) {
	w := personal(t)
	w.st.Space.AI = AIAny
	mk := func(it Item) {
		t.Helper()
		it.Title = it.ID
		w.must(w.create("robin", it))
	}
	mk(Item{ID: "work", Kind: KindArea, Restrict: RestrictLocal})
	mk(Item{ID: "net", Kind: KindArea, Parent: "work"})
	mk(Item{ID: "home", Kind: KindArea})
	mk(Item{ID: "p", Kind: KindProject, Area: "net"})
	mk(Item{ID: "in-project", Kind: KindAction, Project: "p"})
	mk(Item{ID: "in-area", Kind: KindNote, Area: "net", State: StFiled})
	mk(Item{ID: "stricter", Kind: KindAction, Area: "work", Restrict: RestrictNoAI})
	mk(Item{ID: "elsewhere", Kind: KindAction, Area: "home"})
	mk(Item{ID: "nowhere", Kind: KindAction})
	for id, want := range map[string]string{"net": "local/area", "p": "local/area", "in-project": "local/area", "in-area": "local/area",
		"stricter": "no_ai/own", "elsewhere": "/", "nowhere": "/", "work": "local/own"} {
		r := Effective(w.st, w.st.Items[id])
		if got := r.Tier + "/" + r.Why; got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
	if r := Effective(w.st, w.st.Items["in-project"]); r.Title != "work" {
		t.Errorf("the reason names %q, want the area work", r.Title)
	}
	if err := w.create("robin", Item{ID: "locked", Kind: KindArea, Title: "x", Restrict: RestrictPrivate}); err == nil {
		t.Error("an area behind the PIN is accepted")
	}
}

// TestMergeArea: two areas become one. Whatever named the one that goes
// names the one that stays, sub-areas come along, a stricter mark is kept,
// and the emptied area is in the trash. An area that holds something cannot
// be trashed otherwise.
func TestMergeArea(t *testing.T) {
	build := func() *world {
		w := personal(t)
		mk := func(it Item) {
			t.Helper()
			it.Title = it.ID
			w.must(w.create("robin", it))
		}
		mk(Item{ID: "top", Kind: KindArea})
		mk(Item{ID: "outer", Kind: KindArea, Parent: "top", Restrict: RestrictLocal})
		mk(Item{ID: "inner", Kind: KindArea, Parent: "outer"})
		mk(Item{ID: "side", Kind: KindArea, Parent: "outer"})
		mk(Item{ID: "home", Kind: KindArea})
		mk(Item{ID: "p-outer", Kind: KindProject, Area: "outer"})
		mk(Item{ID: "p-inner", Kind: KindProject, Area: "inner"})
		mk(Item{ID: "a-outer", Kind: KindAction, Area: "outer"})
		mk(Item{ID: "a-both", Kind: KindAction, Area: "outer", MoreAreas: []string{"inner", "home"}})
		mk(Item{ID: "n-second", Kind: KindNote, State: StFiled, Area: "home", MoreAreas: []string{"outer"}})
		mk(Item{ID: "a-home", Kind: KindAction, Area: "home"})
		return w
	}
	shape := func(w *world) string {
		var out []string
		for _, id := range []string{"outer", "inner", "side", "p-outer", "p-inner", "a-outer", "a-both", "n-second", "a-home"} {
			it := w.st.Items[id]
			s := id + "=" + it.Area + strings.Join(append([]string{""}, it.MoreAreas...), "+")
			if it.Kind == KindArea {
				s = id + "<" + it.Parent + "/" + it.State + "/" + it.Restrict
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	// The upper one into the lower one: the lower takes its place.
	w := build()
	if err := w.move("robin", "outer", StTrashed); err == nil {
		t.Error("an area that holds things goes to the trash")
	}
	ops, err := MergeArea(w.st, "outer", "inner")
	w.run(t, "robin", ops, err)
	if got, want := shape(w), "outer<top/trashed/local inner<top/active/local side<inner/active/ p-outer=inner p-inner=inner a-outer=inner a-both=inner+home n-second=home+inner a-home=home"; got != want {
		t.Errorf("outer into inner:\n got  %s\n want %s", got, want)
	}
	// The lower one into the upper one.
	w = build()
	ops, err = MergeArea(w.st, "inner", "outer")
	w.run(t, "robin", ops, err)
	if got, want := shape(w), "outer<top/active/local inner<outer/trashed/ side<outer/active/ p-outer=outer p-inner=outer a-outer=outer a-both=outer+home n-second=home+outer a-home=home"; got != want {
		t.Errorf("inner into outer:\n got  %s\n want %s", got, want)
	}
	for _, bad := range [][2]string{{"outer", "outer"}, {"outer", "p-outer"}, {"nowhere", "outer"}, {"inner", "outer"}} {
		if _, err := MergeArea(w.st, bad[0], bad[1]); err == nil {
			t.Errorf("MergeArea(%s, %s) is accepted", bad[0], bad[1])
		}
	}
}
