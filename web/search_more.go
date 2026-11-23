package web

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fiber/gtd/store"
)

// Search also finds people and appointments. They are not items: people
// are names (the ones gtd knows for the user, and the user's imported
// contacts), appointments come from the user's calendars and live in
// memory. Both are the user's own, so there is no space to check.

// PersonHit is someone found by name or organisation.
type PersonHit struct {
	Name string `json:"name"`
	Org  string `json:"org,omitempty"`
	// Known: one of the user's people (agenda, a space's list, a member, a
	// name waited for), not only an entry of the address book.
	Known bool `json:"known,omitempty"`
}

const (
	searchPeopleMax = 8
	searchEventsMax = 12
	// Appointments are looked for from a month back to four months ahead.
	searchEventsBack  = 30
	searchEventsAhead = 120
)

// searchMore finds the people and appointments that have every word of q.
func (s *Server) searchMore(v *store.View, user, q string) ([]PersonHit, []dayEvent) {
	people, events := []PersonHit{}, []dayEvent{}
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 || len(words) > 8 {
		return people, events
	}
	has := func(text string) bool {
		text = strings.ToLower(text)
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
	}
	seen := map[string]bool{}
	for _, name := range s.knownPeople(v, user) {
		if has(name) && !seen[strings.ToLower(name)] {
			seen[strings.ToLower(name)] = true
			people = append(people, PersonHit{Name: name, Known: true})
		}
	}
	sort.Slice(people, func(i, j int) bool { return people[i].Name < people[j].Name })
	for _, c := range s.book(user).Contacts {
		if len(people) >= searchPeopleMax {
			break
		}
		if key := strings.ToLower(c.Name); has(c.Name+" "+c.Org) && !seen[key] {
			seen[key] = true
			people = append(people, PersonHit{Name: c.Name, Org: c.Org})
		}
	}
	if len(people) > searchPeopleMax {
		people = people[:searchPeopleMax]
	}

	loc, err := s.zoneOf(user, "")
	if err != nil {
		loc = time.UTC
	}
	now := s.st.Now().In(loc)
	all, feeds, _ := s.appointments(user, now.AddDate(0, 0, -searchEventsBack), now.AddDate(0, 0, searchEventsAhead), loc)
	if feeds == 0 {
		return people, events
	}
	for _, e := range all {
		if !e.Birthday && has(e.Title+" "+e.Location) {
			events = append(events, e)
		}
	}
	// What is coming first, soonest on top; then what has been, latest first.
	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if pa, pb := a.End.Before(now), b.End.Before(now); pa != pb {
			return pb
		} else if pa {
			return a.Start.After(b.Start)
		}
		return a.Start.Before(b.Start)
	})
	// A meeting that repeats is one find: its next time (or, if it is over,
	// its last), not a line for every week.
	series := map[string]bool{}
	events = slices.DeleteFunc(events, func(e dayEvent) bool {
		key := e.Cal + "\x00" + e.UID
		if e.UID == "" {
			return false
		}
		if series[key] {
			return true
		}
		series[key] = true
		return false
	})
	if len(events) > searchEventsMax {
		events = events[:searchEventsMax]
	}
	s.dresser(v, user).dress(events)
	return people, events
}
