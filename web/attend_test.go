package web

import (
	"strings"
	"testing"

	"github.com/fiber/gtd/web/ical"
)

func TestAttend(t *testing.T) {
	p := func(name, mail string) ical.Participant { return ical.Participant{Name: name, Mail: mail} }
	me := p("Robin Example", "robin@example.org")
	w := whoKnows{
		names: []string{"Megan Brown", "Gary West", "Gary", "dana", "Kim"}, // longest first, as knownPeople gives them
		pins: map[string]string{"megan.brown@example.org": "Megan Brown", "g.west@example.org": "Gary West", "gary.east@example.org": "Gary",
			"dana.roe@example.org": "dana", "dana@home.example.org": "dana"},
		mine: map[string]bool{"robin@example.org": true, "robin@home.example.org": true},
	}
	crowd := []ical.Participant{me}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m"} {
		crowd = append(crowd, p("Person "+n, n+"@example.org"))
	}
	for _, c := range []struct {
		name   string
		people []ical.Participant
		title  string
		tagged []string
		hasTag bool
		known  string
		others int
		size   int
		small  bool
	}{
		{"a pinned address decides, whatever the name says", []ical.Participant{me, p("M. B.", "megan.brown@example.org")}, "Weekly", nil, false, "Megan Brown", 0, 2, true},
		{"a pinned address beats the name in the title", []ical.Participant{me, p("", "megan.brown@example.org")}, "Call about Kim's report", nil, false, "Megan Brown", 0, 2, true},
		{"the user's own addresses are dropped, both of them", []ical.Participant{me, p("Robin", "robin@home.example.org"), p("", "megan.brown@example.org")}, "x", nil, false, "Megan Brown", 0, 2, true},
		{"two Garys are told apart by their addresses", []ical.Participant{me, p("Gary", "gary.east@example.org")}, "1:1 with Gary", nil, false, "Gary", 0, 2, true},
		{"… the other one", []ical.Participant{me, p("Gary", "g.west@example.org")}, "1:1 with Gary", nil, false, "Gary West", 0, 2, true},
		{"a member and their contact are one person, by either address", []ical.Participant{me, p("Dana Roe", "dana.roe@example.org"), p("Dana", "dana@home.example.org")}, "x", nil, false, "dana", 1, 3, true},
		{"a listed whole name is the person", []ical.Participant{me, p("megan brown", "mb@other.example.org")}, "x", nil, false, "Megan Brown", 0, 2, true},
		{"a first name on the list is not enough", []ical.Participant{me, p("Gary Unknown", "gu@example.org")}, "Budget", nil, false, "", 1, 2, true},
		{"nobody recognised on the list: the title", []ical.Participant{me, p("", "x@example.org")}, "1:1 with Kim", nil, false, "Kim", 0, 2, true},
		{"no list: the title, longest name first and once", nil, "Call with Gary West and Megan Brown", nil, false, "Megan Brown,Gary West", 0, 3, true},
		{"no list and no name", nil, "Dentist", nil, false, "", 0, 1, true},
		{"the boundary: four people with the user is small", []ical.Participant{me, p("", "megan.brown@example.org"), p("", "a@example.org"), p("", "b@example.org")}, "x", nil, false, "Megan Brown", 2, 4, true},
		{"… five is not", []ical.Participant{me, p("", "megan.brown@example.org"), p("", "a@example.org"), p("", "b@example.org"), p("", "c@example.org")}, "x", nil, false, "Megan Brown", 3, 5, false},
		{"a crowd", append(append([]ical.Participant{}, crowd...), p("", "megan.brown@example.org"), p("", "g.west@example.org")), "All hands", nil, false, "Megan Brown,Gary West", 13, 16, false},
		{"a hand tag wins over the list", []ical.Participant{me, p("", "megan.brown@example.org"), p("", "x@example.org")}, "1:1 with Kim", []string{"Gary"}, true, "Gary", 1, 3, true},
		{"a hand tag wins over the title", nil, "1:1 with Kim", []string{"Gary", "Megan Brown"}, true, "Gary,Megan Brown", 0, 3, true},
		{"a hand tag of nobody", nil, "1:1 with Kim", nil, true, "", 0, 1, true},
		{"three by hand without a list is still small", nil, "x", []string{"Gary", "Kim", "dana"}, true, "Gary,Kim,dana", 0, 4, true},
		{"four by hand is not", nil, "x", []string{"Gary", "Kim", "dana", "Megan Brown"}, true, "Gary,Kim,dana,Megan Brown", 0, 5, false},
		{"the user alone on the list", []ical.Participant{me}, "Focus time", nil, false, "", 0, 1, true},
		{"the user's address unknown: they are counted on top", []ical.Participant{p("", "someone@example.org"), p("", "megan.brown@example.org")}, "x", nil, false, "Megan Brown", 1, 3, true},
	} {
		a := attend(c.people, c.title, w, c.tagged, c.hasTag)
		if got := strings.Join(a.Known, ","); got != c.known || a.Others != c.others || a.Size != c.size || a.Small != c.small {
			t.Errorf("%s: known %q others %d size %d small %v, want %q %d %d %v", c.name, got, a.Others, a.Size, a.Small, c.known, c.others, c.size, c.small)
		}
	}
}

func TestInitials(t *testing.T) {
	for _, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"Megan Brown", "Eric Lee"}, "MB EL"},
		{[]string{"Gary"}, "Ga"},
		{[]string{"dana", "kim"}, "Da Ki"},
		{[]string{"Megan Brown", "Mark Black"}, "MBr MBl"},
		{[]string{"Megan Brown", "Mark Black", "Eric Lee"}, "MBr MBl EL"},
		{[]string{"Gary", "Gabi"}, "Gar Gab"},
		{[]string{"Jean-Luc Picard", "Ana María de Soto"}, "JL AM"},
		{[]string{"Élodie Brun"}, "ÉB"},
		{[]string{"Dr. K"}, "DK"},
		{[]string{"42"}, "42"},
		{[]string{"!!"}, "?"},
	} {
		in := initials(c.names)
		var got []string
		for _, n := range c.names {
			got = append(got, in[n])
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("initials(%v) = %v, want %s", c.names, got, c.want)
		}
	}
}
