package web

import (
	"strings"
	"unicode"

	"github.com/fiber/gtd/web/ical"
)

// Who an appointment is with. The rules here are pure: they take what a
// calendar lists and what the user has said about their people, and say
// whom gtd knows among them. Nothing here reads or stores anything.

// smallCall: a call with up to this many people, the user included, is
// small enough to talk something through with one of them (the owner's
// default: "up to four people including you"). Larger ones are meetings,
// not occasions.
const smallCall = 4

// attendance is who an appointment is with, as far as gtd can tell.
type attendance struct {
	Known  []string // the user's people who take part, as gtd calls them
	Others int      // everyone else, the user not counted
	Size   int      // people in all, the user included
	Small  bool     // Size <= smallCall
}

// whoKnows is what the user has said about their people.
type whoKnows struct {
	names []string          // every name gtd knows for the user, longest first
	pins  map[string]string // mail address (lower case) → the person it is pinned to
	mine  map[string]bool   // the user's own addresses
}

// attend resolves an appointment's participants. In this order:
//
//  1. Whom the user named for it by hand (tagged, when hasTag) are its
//     people, whatever the calendar says.
//  2. With a participant list: the user's own addresses are dropped; an
//     address pinned to a person is that person; a listed name that is
//     exactly the whole name of someone gtd knows is that person.
//  3. Only when there is no list, or nobody on it was recognised: the names
//     in the title, longest first ("Kim Lee" before "Kim").
//
// Others is the rest of the list. Without a list, the people found are all
// there is: the call counts as theirs and the user's.
func attend(people []ical.Participant, title string, w whoKnows, tagged []string, hasTag bool) attendance {
	listed := 0
	var known []string
	add := func(name string) {
		for _, k := range known {
			if strings.EqualFold(k, name) {
				return
			}
		}
		known = append(known, name)
	}
	byName := map[string]string{}
	for _, n := range w.names {
		if key := strings.ToLower(n); byName[key] == "" {
			byName[key] = n
		}
	}
	for _, p := range people {
		if w.mine[p.Mail] {
			continue
		}
		listed++
		if hasTag {
			continue
		}
		if name := w.pins[p.Mail]; name != "" {
			add(name)
		} else if name := byName[strings.ToLower(strings.TrimSpace(p.Name))]; name != "" && p.Name != "" {
			add(name)
		}
	}
	switch {
	case hasTag:
		for _, n := range tagged {
			add(n)
		}
	case len(known) == 0:
		for _, n := range w.names {
			// A shorter name inside a longer one that was found is the same person.
			if mentions(title, n) && !coveredBy(n, known) {
				add(n)
			}
		}
	}
	a := attendance{Known: known}
	if len(people) > 0 {
		a.Others = listed - len(known) // whoever was found is among the listed
		if a.Others < 0 {
			a.Others = 0
		}
		a.Size = 1 + listed
		if 1+len(known) > a.Size {
			a.Size = 1 + len(known)
		}
	} else {
		a.Size = 1 + len(known)
	}
	a.Small = a.Size <= smallCall
	return a
}

// coveredBy says whether a name is a whole word inside one already found.
func coveredBy(name string, found []string) bool {
	for _, f := range found {
		if !strings.EqualFold(f, name) && mentions(f, name) {
			return true
		}
	}
	return false
}

// initials gives each of the names a short mark for a chip: the first
// letters of its first two words, or the first two letters of a single
// word. Where two of the names would get the same mark, a third letter is
// added so that they differ ("MBr", "MBl").
func initials(names []string) map[string]string {
	letters := func(s string, n int) string {
		var out []rune
		for _, r := range s {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, r)
				if len(out) == n {
					break
				}
			}
		}
		return string(out)
	}
	mark := func(name string, long bool) string {
		words := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		switch {
		case len(words) == 0:
			return "?"
		case len(words) == 1 && long:
			return capital(letters(words[0], 3))
		case len(words) == 1:
			return capital(letters(words[0], 2))
		case long:
			return strings.ToUpper(letters(words[0], 1)) + capital(letters(words[1], 2))
		}
		return strings.ToUpper(letters(words[0], 1) + letters(words[1], 1))
	}
	out := map[string]string{}
	count := map[string]int{}
	for _, n := range names {
		out[n] = mark(n, false)
		count[out[n]]++
	}
	for _, n := range names {
		if count[out[n]] > 1 {
			out[n] = mark(n, true)
		}
	}
	return out
}

// capital is a word with its first letter in upper case and the rest lower.
func capital(s string) string {
	r := []rune(strings.ToLower(s))
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}
