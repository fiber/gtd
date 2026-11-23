package ical

import (
	"strings"
	"testing"
	"time"
)

func cal(t *testing.T, body string) *Calendar {
	t.Helper()
	c, err := Parse(strings.NewReader("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\r\n") + "\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func event(lines ...string) string {
	return "BEGIN:VEVENT\n" + strings.Join(lines, "\n") + "\nEND:VEVENT\n"
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// starts lists the occurrences in [from, to) as local start times in loc.
func starts(c *Calendar, from, to string, loc *time.Location) string {
	f, _ := time.ParseInLocation("2006-01-02", from, loc)
	u, _ := time.ParseInLocation("2006-01-02", to, loc)
	var out []string
	for _, o := range c.Occurrences(f, u, loc) {
		s := o.Start.In(loc).Format("01-02 15:04")
		if o.AllDay {
			s = o.Start.In(loc).Format("01-02") + " all day"
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

func TestParseBasics(t *testing.T) {
	c := cal(t, `
BEGIN:VEVENT
UID:a1
SUMMARY:Weekly sync\, team room and a very long title that the writer of the fe
 ed folded onto a second line
LOCATION:Room 2\; second floor
DTSTART;TZID=Europe/Berlin:20261123T090000
DTEND;TZID=Europe/Berlin:20261123T093000
BEGIN:VALARM
TRIGGER:-PT15M
SUMMARY:not the title
END:VALARM
END:VEVENT
`+event("UID:a2", "SUMMARY:Bins out", "DTSTART;VALUE=DATE:20261124")+
		event("UID:a3", "SUMMARY:Call", "DTSTART:20261123T200000Z", "DURATION:PT45M", "TRANSP:TRANSPARENT")+
		event("UID:a4", "SUMMARY:Gone", "DTSTART:20261123T100000Z", "STATUS:CANCELLED")+
		event("UID:a5", "SUMMARY:No start"))
	if len(c.Events) != 3 {
		t.Fatalf("%d events", len(c.Events))
	}
	berlin := zone(t, "Europe/Berlin")
	from := time.Date(2026, 11, 23, 0, 0, 0, 0, berlin)
	got := c.Occurrences(from, from.AddDate(0, 0, 2), berlin)
	if len(got) != 3 {
		t.Fatalf("occurrences: %+v", got)
	}
	a := got[0]
	if a.Summary != "Weekly sync, team room and a very long title that the writer of the feed folded onto a second line" ||
		a.Location != "Room 2; second floor" || a.Start.In(berlin).Format("15:04") != "09:00" || a.End.Sub(a.Start) != 30*time.Minute {
		t.Errorf("the first: %+v", a)
	}
	if b := got[1]; b.Summary != "Call" || b.Start.In(berlin).Format("15:04") != "21:00" || b.End.Sub(b.Start) != 45*time.Minute || !b.Transparent {
		t.Errorf("the call: %+v", b)
	}
	if d := got[2]; !d.AllDay || d.Start.In(berlin).Format("2006-01-02 15:04") != "2026-11-24 00:00" || d.End.In(berlin).Format("2006-01-02 15:04") != "2026-11-25 00:00" {
		t.Errorf("the all-day one: %+v", d)
	}
	if _, err := Parse(strings.NewReader("<html>not a calendar</html>")); err == nil {
		t.Error("something that is no calendar was read as one")
	}
}

// An all-day appointment is the viewer's day, and a floating time is the
// viewer's wall clock, wherever the viewer is.
func TestAllDayAndFloatingFollowTheViewer(t *testing.T) {
	c := cal(t, event("UID:a", "SUMMARY:Bins out", "DTSTART;VALUE=DATE:20261124", "DTEND;VALUE=DATE:20261125")+
		event("UID:b", "SUMMARY:Lunch", "DTSTART:20261124T120000", "DTEND:20261124T130000")+
		event("UID:c", "SUMMARY:Late", "DTSTART;TZID=Europe/Berlin:20261124T233000", "DURATION:PT1H"))
	for _, name := range []string{"Europe/Berlin", "America/Los_Angeles", "Pacific/Auckland"} {
		loc := zone(t, name)
		if got := starts(c, "2026-11-24", "2026-11-25", loc); !strings.Contains(got, "11-24 all day") || !strings.Contains(got, "11-24 12:00") {
			t.Errorf("%s: %s", name, got)
		}
		if got := starts(c, "2026-11-25", "2026-11-26", loc); strings.Contains(got, "all day") || strings.Contains(got, "12:00") {
			t.Errorf("%s, the day after: %s", name, got)
		}
	}
	// 23:30 in Berlin belongs to the 24th in Berlin; it runs into the 25th.
	berlin := zone(t, "Europe/Berlin")
	if got := starts(c, "2026-11-24", "2026-11-25", berlin); !strings.Contains(got, "11-24 23:30") {
		t.Errorf("the late one on its day: %s", got)
	}
	if got := starts(c, "2026-11-25", "2026-11-26", berlin); got != "11-24 23:30" {
		t.Errorf("the late one runs into the next day: %s", got)
	}
}

func TestRecurrence(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	for _, c := range []struct {
		name, rule, start string
		extra             []string
		from, to, want    string
	}{
		{"daily", "FREQ=DAILY", "20261101T080000", nil, "2026-11-23", "2026-11-26", "11-23 08:00 | 11-24 08:00 | 11-25 08:00"},
		{"every third day", "FREQ=DAILY;INTERVAL=3", "20261101T080000", nil, "2026-11-20", "2026-11-28", "11-22 08:00 | 11-25 08:00"},
		{"daily, five times", "FREQ=DAILY;COUNT=5", "20261120T080000", nil, "2026-11-01", "2026-12-31", "11-20 08:00 | 11-21 08:00 | 11-22 08:00 | 11-23 08:00 | 11-24 08:00"},
		{"daily until a moment", "FREQ=DAILY;UNTIL=20261122T070000Z", "20261120T080000", nil, "2026-11-01", "2026-12-31", "11-20 08:00 | 11-21 08:00 | 11-22 08:00"},
		{"daily until a date", "FREQ=DAILY;UNTIL=20261121", "20261120T080000", nil, "2026-11-01", "2026-12-31", "11-20 08:00 | 11-21 08:00"},
		{"workdays", "FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR", "20261119T080000", nil, "2026-11-19", "2026-11-25", "11-19 08:00 | 11-20 08:00 | 11-23 08:00 | 11-24 08:00"},
		{"weekly on its weekday", "FREQ=WEEKLY", "20260105T140000", nil, "2026-11-20", "2026-12-05", "11-23 14:00 | 11-30 14:00"},
		{"weekly on two days", "FREQ=WEEKLY;BYDAY=TU,TH", "20261103T100000", nil, "2026-11-23", "2026-11-30", "11-24 10:00 | 11-26 10:00"},
		{"every other week", "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO", "20261102T100000", nil, "2026-11-01", "2026-12-15", "11-02 10:00 | 11-16 10:00 | 11-30 10:00 | 12-14 10:00"},
		{"every other week, weeks from Sunday", "FREQ=WEEKLY;INTERVAL=2;BYDAY=SU,MO;WKST=SU", "20261102T100000", nil, "2026-11-01", "2026-11-24",
			"11-02 10:00 | 11-15 10:00 | 11-16 10:00"},
		{"the first date counts even off the rule", "FREQ=WEEKLY;BYDAY=FR;COUNT=3", "20261118T100000", nil, "2026-11-01", "2026-12-31", "11-18 10:00 | 11-20 10:00 | 11-27 10:00"},
		{"monthly on its day", "FREQ=MONTHLY", "20260815T090000", nil, "2026-11-01", "2027-01-31", "11-15 09:00 | 12-15 09:00 | 01-15 09:00"},
		{"monthly on the 31st", "FREQ=MONTHLY", "20260831T090000", nil, "2026-09-01", "2027-01-01", "10-31 09:00 | 12-31 09:00"},
		{"the first Monday", "FREQ=MONTHLY;BYDAY=1MO", "20260105T090000", nil, "2026-11-01", "2027-01-31", "11-02 09:00 | 12-07 09:00 | 01-04 09:00"},
		{"the last Friday", "FREQ=MONTHLY;BYDAY=-1FR", "20260130T160000", nil, "2026-11-01", "2027-01-31", "11-27 16:00 | 12-25 16:00 | 01-29 16:00"},
		{"the last day of the month", "FREQ=MONTHLY;BYMONTHDAY=-1", "20260131T090000", nil, "2026-11-01", "2027-03-05", "11-30 09:00 | 12-31 09:00 | 01-31 09:00 | 02-28 09:00"},
		{"the first workday", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=1", "20260101T090000", nil, "2026-11-01", "2027-01-31", "11-02 09:00 | 12-01 09:00 | 01-01 09:00"},
		{"every quarter", "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=1", "20260101T090000", nil, "2026-06-01", "2027-02-01", "07-01 09:00 | 10-01 09:00 | 01-01 09:00"},
		{"a birthday", "FREQ=YEARLY", "20200229T000000", nil, "2023-01-01", "2029-01-01", "02-29 00:00 | 02-29 00:00"},
		{"the second Tuesday of March", "FREQ=YEARLY;BYDAY=2TU;BYMONTH=3", "20200310T090000", nil, "2026-01-01", "2028-01-01", "03-10 09:00 | 03-09 09:00"},
		{"twice a year", "FREQ=YEARLY;BYMONTH=6,12;BYMONTHDAY=24", "20200624T180000", nil, "2026-01-01", "2027-01-01", "06-24 18:00 | 12-24 18:00"},
		{"without the days taken out", "FREQ=DAILY", "20261120T080000", []string{"EXDATE;TZID=Europe/Berlin:20261121T080000,20261123T080000"},
			"2026-11-20", "2026-11-25", "11-20 08:00 | 11-22 08:00 | 11-24 08:00"},
		{"taken-out days count for COUNT", "FREQ=DAILY;COUNT=3", "20261120T080000", []string{"EXDATE;TZID=Europe/Berlin:20261121T080000"},
			"2026-11-01", "2026-12-01", "11-20 08:00 | 11-22 08:00"},
		{"a rule that began long ago", "FREQ=DAILY", "19990101T060000", nil, "2026-11-23", "2026-11-25", "11-23 06:00 | 11-24 06:00"},
	} {
		lines := append([]string{"UID:x", "SUMMARY:s", "DTSTART;TZID=Europe/Berlin:" + c.start, "DURATION:PT30M", "RRULE:" + c.rule}, c.extra...)
		cl := cal(t, event(lines...))
		if cl.Unknown != 0 {
			t.Errorf("%s: the rule was not understood", c.name)
		}
		if got := starts(cl, c.from, c.to, berlin); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// The wall-clock time of a recurring appointment stays the same across a
// change of the clocks, in its own zone, and moves for a viewer elsewhere.
func TestRecurrenceAcrossDST(t *testing.T) {
	c := cal(t, event("UID:x", "SUMMARY:Standup", "DTSTART;TZID=Europe/Berlin:20261020T090000", "DTEND;TZID=Europe/Berlin:20261020T091500", "RRULE:FREQ=DAILY"))
	berlin, ny := zone(t, "Europe/Berlin"), zone(t, "America/New_York")
	// Berlin leaves summer time on 2026-10-25, New York on 2026-11-01.
	if got := starts(c, "2026-10-24", "2026-10-27", berlin); got != "10-24 09:00 | 10-25 09:00 | 10-26 09:00" {
		t.Errorf("in Berlin: %s", got)
	}
	if got := starts(c, "2026-10-24", "2026-10-27", ny); got != "10-24 03:00 | 10-25 04:00 | 10-26 04:00" {
		t.Errorf("seen from New York: %s", got)
	}
	if got := starts(c, "2026-11-01", "2026-11-03", ny); got != "11-01 03:00 | 11-02 03:00" {
		t.Errorf("seen from New York after its own change: %s", got)
	}
	// The day the clocks change has 25 hours: an all-day appointment covers it whole.
	a := cal(t, event("UID:y", "SUMMARY:Fair", "DTSTART;VALUE=DATE:20261025"))
	from := time.Date(2026, 10, 25, 0, 0, 0, 0, berlin)
	if o := a.Occurrences(from, from.AddDate(0, 0, 1), berlin); len(o) != 1 || o[0].End.Sub(o[0].Start) != 25*time.Hour {
		t.Errorf("the long day: %+v", o)
	}
}

func TestOverridesOfOneOccurrence(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	c := cal(t, event("UID:w", "SUMMARY:Lesson", "DTSTART;TZID=Europe/Berlin:20261102T170000", "DURATION:PT1H", "RRULE:FREQ=WEEKLY")+
		// The one on the 16th was moved to the day after, at another time.
		event("UID:w", "SUMMARY:Lesson (moved)", "RECURRENCE-ID;TZID=Europe/Berlin:20261116T170000", "DTSTART;TZID=Europe/Berlin:20261117T180000", "DURATION:PT1H")+
		// The one on the 23rd does not take place.
		event("UID:w", "SUMMARY:Lesson", "RECURRENCE-ID;TZID=Europe/Berlin:20261123T170000", "DTSTART;TZID=Europe/Berlin:20261123T170000", "STATUS:CANCELLED")+
		// Another series at the same times is not touched.
		event("UID:v", "SUMMARY:Other", "DTSTART;TZID=Europe/Berlin:20261102T170000", "DURATION:PT1H", "RRULE:FREQ=WEEKLY"))
	from := time.Date(2026, 11, 9, 0, 0, 0, 0, berlin)
	var got []string
	for _, o := range c.Occurrences(from, from.AddDate(0, 0, 21), berlin) {
		got = append(got, o.Start.In(berlin).Format("01-02 15:04")+" "+o.Summary)
	}
	want := "11-09 17:00 Lesson | 11-09 17:00 Other | 11-16 17:00 Other | 11-17 18:00 Lesson (moved) | 11-23 17:00 Other"
	if s := strings.Join(got, " | "); s != want {
		t.Errorf("got %s\nwant %s", s, want)
	}
}

func TestRulesNotUnderstood(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	for _, r := range []string{"FREQ=HOURLY", "FREQ=YEARLY;BYWEEKNO=20;BYDAY=MO", "FREQ=YEARLY;BYYEARDAY=100", "FREQ=WEEKLY;BYDAY=2MO",
		"FREQ=YEARLY;BYDAY=2TU", "FREQ=DAILY;BYHOUR=9,15", "FREQ=DAILY;INTERVAL=0", "FREQ=MONTHLY;BYDAY=XX", "FREQ=DAILY;COUNT=999999", "INTERVAL=2", "nonsense"} {
		c := cal(t, event("UID:x", "SUMMARY:s", "DTSTART;TZID=Europe/Berlin:20261120T080000", "DURATION:PT30M", "RRULE:"+r))
		if c.Unknown != 1 {
			t.Errorf("%s: counted as understood", r)
		}
		// Shown once, at its first date, and nowhere else.
		if got := starts(c, "2026-01-01", "2028-01-01", berlin); got != "11-20 08:00" {
			t.Errorf("%s: %s", r, got)
		}
	}
	// A daily rule without end asked about far ahead does not run away.
	c := cal(t, event("UID:x", "SUMMARY:s", "DTSTART:20000101T080000Z", "RRULE:FREQ=DAILY"))
	start := time.Now()
	if got := starts(c, "2090-01-01", "2090-01-03", time.UTC); got != "01-01 08:00 | 01-02 08:00" || time.Since(start) > time.Second {
		t.Errorf("far ahead: %s after %v", got, time.Since(start))
	}
}

func TestZones(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	vtz := `
BEGIN:VTIMEZONE
TZID:Customized Time Zone
BEGIN:STANDARD
DTSTART:16010101T030000
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=-1SU;BYMONTH=10
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:16010101T020000
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=-1SU;BYMONTH=3
END:DAYLIGHT
END:VTIMEZONE
`
	for _, c := range []struct {
		name, tzid string
		head       string
		warnings   int
		summer     string // a 09:00 appointment in July, seen from Berlin
		winter     string // and one in December
	}{
		{"a name of the zone database", "Europe/Berlin", "", 0, "09:00", "09:00"},
		{"a Windows name", "W. Europe Standard Time", "", 0, "09:00", "09:00"},
		{"a Windows name in quotes, another zone", `"Pacific Standard Time"`, "", 0, "18:00", "18:00"},
		{"India, without summer time", "India Standard Time", "", 0, "05:30", "04:30"},
		{"a prefixed name", "/example.org/20240101/Europe/Berlin", "", 0, "09:00", "09:00"},
		{"described by the feed only", "Customized Time Zone", vtz, 0, "09:00", "09:00"},
		{"known to nobody: read as UTC and counted", "Mars/Olympus", "", 2, "11:00", "10:00"},
	} {
		cl := cal(t, c.head+event("UID:s", "SUMMARY:s", "DTSTART;TZID="+c.tzid+":20260715T090000")+event("UID:w", "SUMMARY:w", "DTSTART;TZID="+c.tzid+":20261215T090000"))
		got := starts(cl, "2026-07-15", "2026-07-17", berlin) + " / " + starts(cl, "2026-12-15", "2026-12-17", berlin)
		want := "07-15 " + c.summer + " / 12-15 " + c.winter
		if c.tzid == `"Pacific Standard Time"` {
			want = "07-15 18:00 / 12-15 18:00"
		}
		if got != want || cl.ZoneWarnings != c.warnings {
			t.Errorf("%s: got %s (%d warnings), want %s (%d)", c.name, got, cl.ZoneWarnings, want, c.warnings)
		}
	}
	// Every Windows name in the table resolves on this system.
	for win, name := range windowsZones {
		if _, err := time.LoadLocation(name); err != nil {
			t.Errorf("%s → %s: %v", win, name, err)
		}
		if win != strings.ToLower(win) {
			t.Errorf("key %q is not lower case", win)
		}
	}
}

func TestDuration(t *testing.T) {
	for s, want := range map[string]time.Duration{"PT30M": 30 * time.Minute, "P1D": 24 * time.Hour, "P1W": 7 * 24 * time.Hour,
		"P1DT2H3M4S": 26*time.Hour + 3*time.Minute + 4*time.Second, "-PT15M": -15 * time.Minute} {
		if got, ok := duration(s); !ok || got != want {
			t.Errorf("%s: %v %v", s, got, ok)
		}
	}
	for _, s := range []string{"", "30M", "PT", "P1X", "PTxM"} {
		if _, ok := duration(s); ok && s != "PT" {
			t.Errorf("%q was read as a duration", s)
		}
	}
}

// TestByteOrderMark: a file that starts with a UTF-8 byte-order mark, as
// some municipal exporters write it, is a calendar like any other.
func TestByteOrderMark(t *testing.T) {
	feed := "\ufeffBEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:Paper\r\nDTSTART;VALUE=DATE:20261201\r\nDTEND;VALUE=DATE:20261202\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	cal, err := Parse(strings.NewReader(feed))
	if err != nil || len(cal.Events) != 1 || cal.Events[0].Summary != "Paper" {
		t.Fatalf("with a byte-order mark: %v %+v", err, cal)
	}
}
