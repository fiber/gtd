package core

import (
	"sort"
	"strings"
	"time"
)

// Agenda is what there is between a user and one person: someone to talk
// to, whether a member of the space, a name from the space's people, or just
// a name written into "waiting for". Names compare without regard to case,
// so "Kim" in one space and "kim" in another are one person on this list.
type Agenda struct {
	Raise   []*Item // open actions to raise with them (context agenda:<name>)
	Waiting []*Item // what the user waits for from them
	Owed    []*Item // what they wait for from the user
	Changed []*Item // of all that concerns them, what changed since the last talk
}

// agendaName is the person an agenda context names, or "".
func agendaName(context string) string {
	name, ok := strings.CutPrefix(context, "agenda:")
	if !ok {
		return ""
	}
	return name
}

// PersonAgenda collects one space's part of the agenda with a person.
//
//   - Raise: the user's open actions for the context agenda:<name>, unless
//     they are listed under Waiting.
//   - Waiting: the user's actions that wait for that name (also one handed to
//     a linked server of that name, which is waited for by its name) or for
//     an open action of theirs, and actions the user delegated to them.
//   - Owed: actions they delegated to the user, and the user's open actions
//     that one of theirs waits for.
//   - Changed: any action with one of these ties, finished ones included,
//     changed after since. With a zero since nothing is known to have changed.
//
// Raise, Waiting and Owed are oldest change first, Changed newest first.
func PersonAgenda(st *State, user, name string, since time.Time) Agenda {
	is := func(s string) bool { return s != "" && strings.EqualFold(s, name) }
	var a Agenda
	owed := map[string]bool{}
	st.Each(func(it *Item) {
		if it.Kind != KindAction || it.State == StTrashed {
			return
		}
		mine := it.Owner == user || it.Owner == "" && st.Space.Kind == SpaceShared
		waiting := it.Owner == user && is(it.WaitingOn) || it.DelegatedBy == user && is(it.Owner)
		if it.Owner == user && !waiting {
			for _, b := range it.BlockedBy { // or it waits for an open action of theirs
				if x := st.Item(b); x != nil && is(x.Owner) && !resolved(x.State) {
					waiting = true
				}
			}
		}
		raise := mine && is(agendaName(it.Context))
		theirs := it.Owner == user && is(it.DelegatedBy)
		if is(it.Owner) && !resolved(it.State) {
			for _, b := range it.BlockedBy {
				if x := st.Item(b); x != nil && x.Owner == user && !resolved(x.State) {
					owed[x.ID] = true
				}
			}
		}
		if !waiting && !raise && !theirs {
			return
		}
		if !since.IsZero() && it.Updated.After(since) {
			a.Changed = append(a.Changed, it)
		}
		switch {
		case resolved(it.State):
		case waiting:
			a.Waiting = append(a.Waiting, it)
		case theirs:
			owed[it.ID] = true
		default:
			a.Raise = append(a.Raise, it)
		}
	})
	for id := range owed {
		it := st.Item(id)
		if it == nil {
			continue
		}
		a.Owed = append(a.Owed, it)
		if !since.IsZero() && it.Updated.After(since) && !containsItem(a.Changed, id) {
			a.Changed = append(a.Changed, it)
		}
	}
	for _, l := range [][]*Item{a.Raise, a.Waiting, a.Owed} {
		sortByUpdated(l, false)
	}
	sortByUpdated(a.Changed, true)
	return a
}

func containsItem(list []*Item, id string) bool {
	for _, it := range list {
		if it.ID == id {
			return true
		}
	}
	return false
}

func sortByUpdated(list []*Item, newestFirst bool) {
	sort.Slice(list, func(i, j int) bool {
		if !list[i].Updated.Equal(list[j].Updated) {
			return list[i].Updated.Before(list[j].Updated) != newestFirst
		}
		return list[i].ID < list[j].ID
	})
}

// People returns the names an agenda could be about in one space, as they
// are written there: members other than the user, the space's people, and
// whoever an open action of the user waits for or is to be raised with.
// Names that differ only in case are listed once.
func People(st *State, user string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		if key := strings.ToLower(name); name != "" && name != user && !seen[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	if st.Space.Kind == SpaceShared {
		for _, m := range st.Space.Members {
			add(m)
		}
	}
	for _, p := range st.Space.People {
		add(p)
	}
	st.Each(func(it *Item) {
		if it.Kind != KindAction || resolved(it.State) || it.State == StTrashed {
			return
		}
		if it.Owner == user || it.Owner == "" {
			if _, signal := SignalKey(it.WaitingOn); !signal { // "gerrit:5208" is nobody
				add(it.WaitingOn)
			}
			add(agendaName(it.Context))
		}
	})
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}
