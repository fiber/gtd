package ical

import (
	"strings"
	"testing"
	"time"
)

// TestJoinLink: only https addresses of known meeting services become a
// join link; nothing else in a feed's text does.
func TestJoinLink(t *testing.T) {
	teams := "https://teams.microsoft.com/l/meetup-join/19%3ameeting_AbC%40thread.v2/0?context=%7b%22Tid%22%3a%22x%22%7d"
	for _, c := range []struct {
		name  string
		texts []string
		want  string
	}{
		{"teams in the description", []string{"", "Room 2", "Join here: " + teams + " or dial in."}, teams},
		{"teams short link", []string{"https://teams.microsoft.com/meet/1234567890?p=abc"}, "https://teams.microsoft.com/meet/1234567890?p=abc"},
		{"google meet", []string{"https://meet.google.com/abc-defg-hij"}, "https://meet.google.com/abc-defg-hij"},
		{"zoom on a subdomain, in brackets", []string{"(https://example.zoom.us/j/5550100?pwd=x)."}, "https://example.zoom.us/j/5550100?pwd=x"},
		{"webex", []string{"<https://example.webex.com/meet/kim>"}, "https://example.webex.com/meet/kim"},
		{"the property comes before the text", []string{"https://meet.google.com/aaa-bbbb-ccc", "", "https://example.zoom.us/j/1"}, "https://meet.google.com/aaa-bbbb-ccc"},
		{"the first that is a meeting", []string{"see https://example.org/agenda and https://meet.google.com/abc-defg-hij"}, "https://meet.google.com/abc-defg-hij"},
		{"upper case", []string{"HTTPS://Meet.Google.com/abc-defg-hij"}, "https://meet.google.com/abc-defg-hij"},
		{"http is not taken", []string{"http://meet.google.com/abc-defg-hij"}, ""},
		{"another site", []string{"https://example.org/meetup-join/1"}, ""},
		{"a look-alike host", []string{"https://teams.microsoft.com.example.org/l/meetup-join/1", "https://notzoom.us/j/1", "https://meet.google.com.example.org/x"}, ""},
		{"teams, but not a meeting", []string{"https://teams.microsoft.com/l/chat/0/0?users=kim@example.org"}, ""},
		{"zoom, but not a meeting", []string{"https://zoom.us/pricing"}, ""},
		{"with a user or a port", []string{"https://kim@meet.google.com/abc", "https://meet.google.com:8443/abc"}, ""},
		{"script", []string{"javascript:alert(1)", "https://meet.google.com"}, ""},
		{"too long", []string{"https://meet.google.com/" + strings.Repeat("a", 2000)}, ""},
		{"nothing", []string{"", "Room 2"}, ""},
	} {
		if got := JoinLink(c.texts...); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// A feed's event carries it through to the occurrence.
	cal, err := Parse(strings.NewReader("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:1\nSUMMARY:Sync\nDTSTART:20261124T090000Z\nDTEND:20261124T093000Z\n" +
		"LOCATION:Online\nDESCRIPTION:Agenda\\n\\nJoin: https://meet.google.com/abc-defg-hij\\nBye\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:2\nSUMMARY:Call\nDTSTART:20261124T100000Z\nDTEND:20261124T103000Z\n" +
		"X-MICROSOFT-SKYPETEAMSMEETINGURL:" + teams + "\nDESCRIPTION:https://example.zoom.us/j/1\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:3\nSUMMARY:Lunch\nDTSTART:20261124T120000Z\nDTEND:20261124T130000Z\nDESCRIPTION:https://example.org/menu\nEND:VEVENT\nEND:VCALENDAR\n"))
	if err != nil {
		t.Fatal(err)
	}
	occ := cal.Occurrences(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC), time.UTC)
	if len(occ) != 3 || occ[0].Join != "https://meet.google.com/abc-defg-hij" || occ[1].Join != teams || occ[2].Join != "" {
		t.Errorf("join links of the feed: %+v", occ)
	}
}

// TestSpan: what a calendar covers, for files that run out.
func TestSpan(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	n := 0
	ev := func(body string) string {
		n++
		return "BEGIN:VEVENT\nUID:" + strings.Repeat("u", n) + "\n" + body + "\nEND:VEVENT\n"
	}
	cal := func(events ...string) *Calendar {
		c, err := Parse(strings.NewReader("BEGIN:VCALENDAR\n" + strings.Join(events, "") + "END:VCALENDAR\n"))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, berlin) }
	for _, c := range []struct {
		name        string
		cal         *Calendar
		first, last time.Time
		open, ok    bool
	}{
		{"single all-day entries of a year", cal(ev("DTSTART;VALUE=DATE:20260107\nSUMMARY:Paper"), ev("DTSTART;VALUE=DATE:20261216\nSUMMARY:Bins"), ev("DTSTART;VALUE=DATE:20260610\nSUMMARY:Glass")),
			day(2026, 1, 7), day(2026, 12, 17), false, true},
		{"a rule with an end", cal(ev("DTSTART;VALUE=DATE:20260105\nRRULE:FREQ=WEEKLY;INTERVAL=2;UNTIL=20261231\nSUMMARY:Bins")),
			day(2026, 1, 5), day(2026, 12, 22), false, true},
		{"a rule with a count", cal(ev("DTSTART;VALUE=DATE:20260105\nRRULE:FREQ=WEEKLY;COUNT=3\nSUMMARY:Bins")), day(2026, 1, 5), day(2026, 1, 20), false, true},
		{"a rule without an end", cal(ev("DTSTART;VALUE=DATE:20260105\nRRULE:FREQ=WEEKLY\nSUMMARY:Bins"), ev("DTSTART;VALUE=DATE:20250101\nSUMMARY:Old")),
			day(2025, 1, 1), time.Time{}, true, true},
		{"empty", cal(), time.Time{}, time.Time{}, false, false},
	} {
		first, last, open, ok := c.cal.Span(berlin)
		if !first.Equal(c.first) || !last.Equal(c.last) || open != c.open || ok != c.ok {
			t.Errorf("%s: got %v – %v open %v ok %v, want %v – %v open %v ok %v", c.name, first, last, open, ok, c.first, c.last, c.open, c.ok)
		}
	}
}
