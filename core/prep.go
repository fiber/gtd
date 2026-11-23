package core

import (
	"slices"
	"sort"
	"time"
)

// What the weekly review calls old (SPEC §5.4).
const (
	StaleDays   = 14 // a next action nobody touched
	WaitingDays = 7  // a waiting-for without movement
	SomedayDays = 90 // a someday item nobody looked at
)

// Why an item is on the review's briefing.
const (
	PrepWaiting = "waiting" // waited for, and no change for WaitingDays
	PrepStuck   = "stuck"   // an active project without a next action
	PrepStale   = "stale"   // a next action untouched for StaleDays
	PrepSomeday = "someday" // someday, untouched for SomedayDays
)

// PrepDecisions are the decisions that can be proposed for an entry, by its
// reason. They are words for the user, who decides in the review: none of
// them is ever applied by the one who proposed it.
var PrepDecisions = map[string][]string{
	PrepWaiting: {"nudge", "drop", "keep"},
	PrepStuck:   {"next_step", "someday", "done", "drop"},
	PrepStale:   {"do", "defer", "someday", "drop"},
	PrepSomeday: {"activate", "drop", "keep"},
}

// ValidPrepDecision says whether decision can be proposed for reason.
func ValidPrepDecision(reason, decision string) bool {
	return slices.Contains(PrepDecisions[reason], decision)
}

// Stale is one entry of the briefing.
type Stale struct {
	Item   *Item
	Reason string
	Days   int // since the item last changed
}

// daysBetween counts the days from the day of t to today (YYYY-MM-DD); 0 if
// today is not a date.
func daysBetween(t time.Time, today string) int {
	d, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return 0
	}
	from, _ := time.Parse(time.DateOnly, t.Format(time.DateOnly))
	return int(d.Sub(from).Hours() / 24)
}

// ReviewPrep lists what looks stale in a space for user, before a weekly
// review: waiting-fors without movement, active projects without a next
// action, next actions nobody touched, and someday items nobody looked at
// for months. Actions are the user's own (or nobody's, in a shared space);
// projects are everyone's, as in the review. Order: by reason as above, the
// oldest first.
func ReviewPrep(st *State, user, today string) []Stale {
	var out []Stale
	mine := func(it *Item) bool { return it.Owner == user || it.Owner == "" && st.Space.Kind == SpaceShared }
	for _, it := range WaitingFor(st, user) {
		if d := daysBetween(it.Updated, today); d > WaitingDays {
			out = append(out, Stale{it, PrepWaiting, d})
		}
	}
	rolls := Rollups(st, today)
	st.Each(func(it *Item) {
		d := daysBetween(it.Updated, today)
		switch {
		case it.Kind == KindProject && it.State == StActive && rolls[it.ID].Stuck():
			out = append(out, Stale{it, PrepStuck, d})
		case it.Kind == KindAction && it.State == StNext && mine(it) && !Deferred(it, today) && d > StaleDays:
			out = append(out, Stale{it, PrepStale, d})
		case it.State == StSomeday && d > SomedayDays && (it.Kind == KindProject || it.Kind == KindAction && mine(it)):
			out = append(out, Stale{it, PrepSomeday, d})
		}
	})
	SortStale(out)
	return out
}

// SortStale orders briefing entries: by reason (waiting, stuck, stale,
// someday), the oldest first. It is exported so that the entries of several
// spaces can be put into one list.
func SortStale(list []Stale) {
	rank := map[string]int{PrepWaiting: 0, PrepStuck: 1, PrepStale: 2, PrepSomeday: 3}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Reason != b.Reason {
			return rank[a.Reason] < rank[b.Reason]
		}
		if a.Days != b.Days {
			return a.Days > b.Days
		}
		return a.Item.ID < b.Item.ID
	})
}
