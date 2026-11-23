// Package ical reads calendar feeds (iCalendar, RFC 5545) as Office 365 and
// Google Calendar publish them, and says which appointments fall into a
// span of time. It is pure: no I/O besides the reader it is given.
//
// It reads; it never writes a calendar. What it does not understand it
// counts (Calendar.Unknown, Calendar.ZoneWarnings) rather than guess.
package ical

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // zone names must resolve wherever the daemon runs
)

// Event is one VEVENT: a single appointment, a recurring one, or an
// override of one occurrence of a recurring one (HasRecurID).
type Event struct {
	UID      string
	Summary  string
	Location string
	AllDay   bool
	// Transparent: marked as not blocking time ("free").
	Transparent bool
	// Cancelled: STATUS:CANCELLED. Kept only for overrides, which take an
	// occurrence away.
	Cancelled bool
	// HasRecurID: this event replaces the occurrence of its UID that would
	// have started at recurID.
	HasRecurID bool
	// Join is where to join the meeting online, if the feed says so and it
	// is one of the meeting services this package knows (JoinLink).
	Join string
	// People are who the feed lists for the appointment: its organizer and
	// attendees, each once, by mail address. Empty where a feed does not
	// publish them.
	People []Participant

	wall    time.Time     // DTSTART as a wall-clock time (held in UTC)
	zone    *Zone         // nil: floating or all-day, read in the viewer's zone
	dur     time.Duration // timed: the real length; all-day: whole days
	rule    *rule
	exdates map[int64]bool
	recurID int64
}

// Recurring says whether the event repeats.
func (e *Event) Recurring() bool { return e.rule != nil }

// Calendar is a parsed feed.
type Calendar struct {
	Events []*Event
	// Unknown counts recurrence rules that are not understood: such an
	// event is shown once, at its first date, and never at a wrong one.
	Unknown int
	// ZoneWarnings counts times whose zone could not be resolved, neither
	// by name nor from the feed's own VTIMEZONE: they are read as UTC.
	ZoneWarnings int
}

// Participant is someone a feed lists for an appointment.
type Participant struct {
	Name string // as the calendar writes it (CN), may be empty
	Mail string // lower case; never empty
}

// maxPeople is how many participants of one appointment are kept.
const maxPeople = 500

// participant reads an ATTENDEE or ORGANIZER line: CN and the mailto
// address. A line without a mail address is nobody we could tell apart.
func participant(l line) (Participant, bool) {
	v := strings.TrimSpace(l.value)
	if len(v) < 7 || !strings.EqualFold(v[:7], "mailto:") {
		return Participant{}, false
	}
	mail := strings.ToLower(strings.TrimSpace(v[7:]))
	if at := strings.LastIndex(mail, "@"); at <= 0 || at == len(mail)-1 || len(mail) > 254 || strings.ContainsAny(mail, " <>,;\"") {
		return Participant{}, false
	}
	name := strings.TrimSpace(l.params["CN"])
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	if strings.EqualFold(name, mail) {
		name = ""
	}
	return Participant{Name: name, Mail: mail}, true
}

// Occurrence is one appointment at one time.
type Occurrence struct {
	UID         string
	Summary     string
	Location    string
	Start, End  time.Time
	AllDay      bool
	Transparent bool
	Join        string
	People      []Participant // shared with the event: not to be changed
	// Recurring: one of several, by a rule or as an override of one.
	Recurring bool
}

type line struct {
	name   string
	params map[string]string
	value  string
}

// unfold reads content lines: a line that starts with a space or a tab
// continues the one before.
func unfold(r io.Reader) ([]string, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var out []string
	for first := true; sc.Scan(); first = false {
		s := strings.TrimRight(sc.Text(), "\r")
		if first {
			// Some exporters start the file with a byte-order mark. It is
			// not part of the first line's name.
			s = strings.TrimPrefix(s, "\ufeff")
		}
		if len(s) > 0 && (s[0] == ' ' || s[0] == '\t') && len(out) > 0 {
			out[len(out)-1] += s[1:]
			continue
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out, sc.Err()
}

// parseLine splits NAME;PARAM=value;PARAM="quoted:value":VALUE.
func parseLine(s string) (line, bool) {
	l := line{params: map[string]string{}}
	quoted := false
	colon := -1
	for i := 0; i < len(s) && colon < 0; i++ {
		switch s[i] {
		case '"':
			quoted = !quoted
		case ':':
			if !quoted {
				colon = i
			}
		}
	}
	if colon < 0 {
		return l, false
	}
	l.value = s[colon+1:]
	head := s[:colon]
	var parts []string
	quoted = false
	start := 0
	for i := 0; i < len(head); i++ {
		switch head[i] {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				parts = append(parts, head[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, head[start:])
	l.name = strings.ToUpper(parts[0])
	for _, p := range parts[1:] {
		if k, v, ok := strings.Cut(p, "="); ok {
			l.params[strings.ToUpper(k)] = strings.Trim(v, `"`)
		}
	}
	return l, true
}

// text undoes the escaping of a TEXT value. A line break becomes a space:
// titles and places are shown on one line.
func text(s string) string {
	if !strings.Contains(s, `\`) {
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n', 'N':
				b.WriteByte(' ')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return strings.TrimSpace(b.String())
}

// Parse reads a feed. A feed without a VCALENDAR is an error; a broken
// event inside a good feed is left out.
func Parse(r io.Reader) (*Calendar, error) {
	lines, err := unfold(r)
	if err != nil {
		return nil, err
	}
	cal := &Calendar{}
	zones := map[string]*Zone{} // the feed's own VTIMEZONE blocks, by TZID
	var raw [][]line            // the VEVENTs, parsed once the zones are known
	var cur []line
	var tz *vtimezone
	var obs *observance
	seen, depth := false, ""
	for _, s := range lines {
		l, ok := parseLine(s)
		if !ok {
			continue
		}
		switch {
		case l.name == "BEGIN":
			switch v := strings.ToUpper(l.value); v {
			case "VCALENDAR":
				seen = true
			case "VEVENT":
				depth, cur = v, nil
			case "VTIMEZONE":
				depth, tz = v, &vtimezone{}
			case "STANDARD", "DAYLIGHT":
				if tz != nil {
					obs = &observance{}
				}
			default:
				if depth == "VEVENT" {
					depth = "VEVENT/" + v // VALARM and the like: not ours
				}
			}
		case l.name == "END":
			switch v := strings.ToUpper(l.value); {
			case v == "VEVENT" && depth == "VEVENT":
				raw = append(raw, cur)
				depth = ""
			case v == "VTIMEZONE" && tz != nil:
				if tz.id != "" && len(tz.obs) > 0 {
					zones[tz.id] = &Zone{custom: tz}
				}
				tz, depth = nil, ""
			case (v == "STANDARD" || v == "DAYLIGHT") && tz != nil && obs != nil:
				if obs.hasOffset && obs.hasStart {
					tz.obs = append(tz.obs, *obs)
				}
				obs = nil
			case depth == "VEVENT/"+v:
				depth = "VEVENT"
			}
		case depth == "VEVENT":
			cur = append(cur, l)
		case obs != nil:
			obs.set(l)
		case tz != nil && l.name == "TZID":
			tz.id = l.value
		}
	}
	if !seen {
		return nil, fmt.Errorf("ical: not a calendar (no VCALENDAR)")
	}
	for _, ev := range raw {
		if e := cal.event(ev, zones); e != nil {
			cal.Events = append(cal.Events, e)
		}
	}
	return cal, nil
}

// when reads a DATE or DATE-TIME value with its parameters.
func (c *Calendar) when(l line, zones map[string]*Zone) (wall time.Time, z *Zone, allDay bool, ok bool) {
	v := strings.TrimSpace(l.value)
	if l.params["VALUE"] == "DATE" || len(v) == 8 {
		t, err := time.Parse("20060102", v)
		return t, nil, true, err == nil
	}
	utc := strings.HasSuffix(v, "Z")
	t, err := time.Parse("20060102T150405", strings.TrimSuffix(v, "Z"))
	if err != nil {
		return time.Time{}, nil, false, false
	}
	switch id := l.params["TZID"]; {
	case utc:
		return t, zoneUTC, false, true
	case id == "":
		return t, nil, false, true // floating
	default:
		z := lookupZone(id, zones)
		if z == nil {
			c.ZoneWarnings++
			z = zoneUTC
		}
		return t, z, false, true
	}
}

func (c *Calendar) event(ls []line, zones map[string]*Zone) *Event {
	e := &Event{exdates: map[int64]bool{}}
	var end time.Time
	var endZone *Zone
	var hasStart, hasEnd, hasDur bool
	var dur time.Duration
	var rrule string
	var exdates []line
	recur := -1
	var joinProp, description string
	for i, l := range ls {
		switch l.name {
		case "ORGANIZER", "ATTENDEE":
			if p, ok := participant(l); ok && len(e.People) < maxPeople &&
				!slices.ContainsFunc(e.People, func(x Participant) bool { return x.Mail == p.Mail }) {
				e.People = append(e.People, p)
			}
		case "X-MICROSOFT-SKYPETEAMSMEETINGURL", "X-GOOGLE-CONFERENCE":
			if joinProp == "" {
				joinProp = l.value
			}
		case "DESCRIPTION":
			description = text(l.value)
		case "UID":
			e.UID = l.value
		case "SUMMARY":
			e.Summary = text(l.value)
		case "LOCATION":
			e.Location = text(l.value)
		case "STATUS":
			e.Cancelled = strings.EqualFold(strings.TrimSpace(l.value), "CANCELLED")
		case "TRANSP":
			e.Transparent = strings.EqualFold(strings.TrimSpace(l.value), "TRANSPARENT")
		case "DTSTART":
			e.wall, e.zone, e.AllDay, hasStart = c.when(l, zones)
		case "DTEND":
			end, endZone, _, hasEnd = c.when(l, zones)
		case "DURATION":
			dur, hasDur = duration(l.value)
		case "RRULE":
			rrule = l.value
		case "EXDATE":
			exdates = append(exdates, l)
		case "RECURRENCE-ID":
			recur = i
		}
	}
	if !hasStart {
		return nil
	}
	e.Join = JoinLink(joinProp, e.Location, description)
	switch {
	case hasEnd && e.AllDay:
		e.dur = end.Sub(e.wall)
	case hasEnd:
		e.dur = instant(end, endZone, time.UTC).Sub(instant(e.wall, e.zone, time.UTC))
	case hasDur:
		e.dur = dur
	}
	if e.dur < 0 {
		e.dur = 0
	}
	if e.AllDay && e.dur < 24*time.Hour {
		e.dur = 24 * time.Hour
	}
	for _, l := range exdates {
		for _, v := range strings.Split(l.value, ",") {
			x := l
			x.value = v
			if w, z, _, ok := c.when(x, zones); ok {
				e.exdates[key(w, z)] = true
			}
		}
	}
	if recur >= 0 {
		if w, z, _, ok := c.when(ls[recur], zones); ok {
			e.HasRecurID, e.recurID = true, key(w, z)
		}
	}
	if e.Cancelled && !e.HasRecurID {
		return nil // a cancelled appointment is not one
	}
	if rrule != "" && !e.HasRecurID {
		if r, ok := parseRule(rrule); ok {
			e.rule = r
		} else {
			c.Unknown++ // shown once, at its first date
		}
	}
	return e
}

// duration reads P1D, PT1H30M, P1W, -PT15M.
func duration(s string) (time.Duration, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	if !strings.HasPrefix(s, "P") {
		return 0, false
	}
	var d time.Duration
	inTime := false
	num := ""
	for _, r := range s[1:] {
		switch {
		case r >= '0' && r <= '9':
			num += string(r)
		case r == 'T':
			inTime = true
		default:
			n, err := strconv.Atoi(num)
			if err != nil {
				return 0, false
			}
			num = ""
			switch {
			case r == 'W':
				d += time.Duration(n) * 7 * 24 * time.Hour
			case r == 'D':
				d += time.Duration(n) * 24 * time.Hour
			case r == 'H' && inTime:
				d += time.Duration(n) * time.Hour
			case r == 'M' && inTime:
				d += time.Duration(n) * time.Minute
			case r == 'S' && inTime:
				d += time.Duration(n) * time.Second
			default:
				return 0, false
			}
		}
	}
	if neg {
		d = -d
	}
	return d, true
}

// instant turns a wall-clock time into a moment: in its own zone, or, for
// floating and all-day times, in the viewer's.
func instant(wall time.Time, z *Zone, viewer *time.Location) time.Time {
	if z == nil {
		return time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, viewer)
	}
	return z.instant(wall)
}

// key identifies an occurrence for EXDATE and RECURRENCE-ID: the moment
// where the zone is known, the wall-clock time otherwise.
func key(wall time.Time, z *Zone) int64 {
	if z == nil {
		return wall.Unix()
	}
	return z.instant(wall).Unix()
}

// Occurrences returns the appointments that touch [from, to), ordered by
// start. viewer is the zone in which all-day and floating times are read:
// an all-day appointment is the viewer's whole day.
func (c *Calendar) Occurrences(from, to time.Time, viewer *time.Location) []Occurrence {
	if viewer == nil {
		viewer = time.UTC
	}
	// What replaces or removes single occurrences, by UID.
	overridden := map[string]map[int64]bool{}
	for _, e := range c.Events {
		if e.HasRecurID {
			if overridden[e.UID] == nil {
				overridden[e.UID] = map[int64]bool{}
			}
			overridden[e.UID][e.recurID] = true
		}
	}
	var out []Occurrence
	add := func(e *Event, wall time.Time) {
		start := instant(wall, e.zone, viewer)
		end := start.Add(e.dur)
		if e.AllDay {
			// Whole days of the viewer, also across a change of the clock.
			days := int(e.dur / (24 * time.Hour))
			end = time.Date(wall.Year(), wall.Month(), wall.Day()+days, 0, 0, 0, 0, viewer)
		}
		touches := start.Before(to) && end.After(from)
		if e.dur == 0 { // a moment: it belongs to the span it lies in
			touches = start.Before(to) && !start.Before(from)
		}
		if !touches {
			return
		}
		out = append(out, Occurrence{UID: e.UID, Summary: e.Summary, Location: e.Location, Start: start, End: end,
			AllDay: e.AllDay, Transparent: e.Transparent, Join: e.Join, People: e.People, Recurring: e.rule != nil || e.HasRecurID})
	}
	for _, e := range c.Events {
		switch {
		case e.Cancelled:
			// an override that only takes its occurrence away
		case e.HasRecurID || e.rule == nil:
			add(e, e.wall)
		default:
			skip := overridden[e.UID]
			e.rule.each(e.wall, e.zone, viewer, from.Add(-e.dur-48*time.Hour), func(wall time.Time) bool {
				if !instant(wall, e.zone, viewer).Before(to) {
					return false // everything after this starts later still
				}
				if k := key(wall, e.zone); !e.exdates[k] && !skip[k] {
					add(e, wall)
				}
				return true
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		return out[i].Summary < out[j].Summary
	})
	return out
}

// Span says what stretch of time a calendar covers, in the viewer's zone:
// the start of its first appointment and the end of its last. open is true
// when an appointment repeats without an end: such a calendar never runs
// out, and last is not meaningful. ok is false for a calendar without
// appointments.
//
// It is for calendars that come as a file for a year (a waste-collection
// plan): the user sees when it is used up.
func (c *Calendar) Span(viewer *time.Location) (first, last time.Time, open, ok bool) {
	if viewer == nil {
		viewer = time.UTC
	}
	for _, e := range c.Events {
		if e.Cancelled {
			continue
		}
		start := instant(e.wall, e.zone, viewer)
		if !ok || start.Before(first) {
			first = start
		}
		ok = true
		if e.rule != nil && !e.HasRecurID && e.rule.count == 0 && !e.rule.hasUntil {
			open = true
		}
	}
	if !ok || open {
		return first, time.Time{}, open, ok
	}
	// Every rule ends: follow them all. A hundred years holds any of them.
	for _, o := range c.Occurrences(first, first.AddDate(100, 0, 0), viewer) {
		if o.End.After(last) {
			last = o.End
		}
	}
	if last.IsZero() {
		last = first
	}
	return first, last, false, true
}

// WithPeople counts the appointments for which the feed lists participants.
// A published feed may leave them out altogether.
func (c *Calendar) WithPeople() int {
	n := 0
	for _, e := range c.Events {
		if len(e.People) > 0 {
			n++
		}
	}
	return n
}
