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
}
