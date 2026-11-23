package core

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPersonAgenda(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) }
	items := []*Item{
		{ID: "raise", Kind: KindAction, State: StNext, Owner: "robin", Context: "agenda:Kim", Updated: day(3)},
		{ID: "raise-lower", Kind: KindAction, State: StNext, Owner: "robin", Context: "agenda:kim", Updated: day(2)},
		{ID: "raise-unowned", Kind: KindAction, State: StNext, Context: "agenda:Kim", Updated: day(4)},
		{ID: "other-person", Kind: KindAction, State: StNext, Owner: "robin", Context: "agenda:Lee", Updated: day(4)},
		{ID: "danas-raise", Kind: KindAction, State: StNext, Owner: "dana", Context: "agenda:Kim", Updated: day(4)},
		{ID: "waiting", Kind: KindAction, State: StWaiting, Owner: "robin", WaitingOn: "KIM", Updated: day(5)},
		{ID: "waiting-and-raise", Kind: KindAction, State: StWaiting, Owner: "robin", WaitingOn: "Kim", Context: "agenda:Kim", Updated: day(6)},
		{ID: "delegated", Kind: KindAction, State: StNext, Owner: "kim", DelegatedBy: "robin", Updated: day(1)},
		{ID: "their-step", Kind: KindAction, State: StNext, Owner: "kim", Updated: day(1)},
		{ID: "blocked-on-theirs", Kind: KindAction, State: StPlanned, Owner: "robin", BlockedBy: []string{"their-step"}, Updated: day(7)},
		{ID: "from-them", Kind: KindAction, State: StNext, Owner: "robin", DelegatedBy: "kim", Updated: day(8)},
		{ID: "my-step", Kind: KindAction, State: StNext, Owner: "robin", Updated: day(9)},
		{ID: "theirs-blocked-on-me", Kind: KindAction, State: StPlanned, Owner: "kim", BlockedBy: []string{"my-step"}, Updated: day(1)},
		{ID: "settled", Kind: KindAction, State: StDone, Owner: "robin", Context: "agenda:Kim", Updated: day(10)},
		{ID: "old-done", Kind: KindAction, State: StDone, Owner: "robin", WaitingOn: "Kim", Updated: day(1)},
		{ID: "trashed", Kind: KindAction, State: StTrashed, Owner: "robin", Context: "agenda:Kim", Updated: day(11)},
		{ID: "a-note", Kind: KindNote, State: StFiled, Owner: "robin", Context: "agenda:Kim", Updated: day(11)},
	}
	st := &State{Space: &Space{ID: "net", Kind: SpaceShared, Members: []string{"robin", "dana", "kim"}}, Items: map[string]*Item{}}
	for _, it := range items {
		st.Items[it.ID] = it
	}
	list := func(l []*Item) string {
		var ids []string
		for _, it := range l {
			ids = append(ids, it.ID)
		}
		return strings.Join(ids, " ")
	}
	for _, c := range []struct {
		name, person                  string
		since                         time.Time
		raise, waiting, owed, changed string
	}{
		{"everything with Kim, nothing known to have changed", "Kim", time.Time{},
			"raise-lower raise raise-unowned", "delegated waiting waiting-and-raise blocked-on-theirs", "from-them my-step", ""},
		{"the name in another case, since the 6th", "kIM", day(6),
			"raise-lower raise raise-unowned", "delegated waiting waiting-and-raise blocked-on-theirs", "from-them my-step",
			"settled my-step from-them blocked-on-theirs"},
		{"someone else", "Lee", day(1), "other-person", "", "", "other-person"},
		{"nobody of that name", "Pat", day(1), "", "", "", ""},
	} {
		a := PersonAgenda(st, "robin", c.person, c.since)
		if list(a.Raise) != c.raise || list(a.Waiting) != c.waiting || list(a.Owed) != c.owed || list(a.Changed) != c.changed {
			t.Errorf("%s:\n raise   %q\n waiting %q\n owed    %q\n changed %q", c.name, list(a.Raise), list(a.Waiting), list(a.Owed), list(a.Changed))
		}
	}

	st.Space.People = []string{"Lee", "kim"}
	if got, want := People(st, "robin"), []string{"dana", "kim", "Lee"}; !slices.Equal(got, want) {
		t.Errorf("people = %v, want %v", got, want)
	}
	// In one's own space: the listed people and whoever is waited for.
	own := &State{Space: &Space{ID: "robin", Kind: SpacePersonal, Members: []string{"robin"}, People: []string{"Boss"}}, Items: map[string]*Item{
		"w": {ID: "w", Kind: KindAction, State: StWaiting, Owner: "robin", WaitingOn: "Plumber"},
		"d": {ID: "d", Kind: KindAction, State: StDone, Owner: "robin", WaitingOn: "Gone"},
	}}
	if got, want := People(own, "robin"), []string{"Boss", "Plumber"}; !slices.Equal(got, want) {
		t.Errorf("people of a personal space = %v, want %v", got, want)
	}
}
