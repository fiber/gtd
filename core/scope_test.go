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
