package ical

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// rule is a recurrence rule (RRULE) of the kinds calendars write for
// ordinary appointments. Anything else is not understood: parseRule says
// so, and the event is shown once.
type rule struct {
	freq     string // DAILY | WEEKLY | MONTHLY | YEARLY
	interval int
	count    int
	// until: the last moment an occurrence may start. untilUTC says that it
	// is a moment (written with Z); otherwise it is a wall-clock time.
	until            time.Time
	hasUntil         bool
	untilUTC         bool
	byDay            []byDay
	byMonthDay       []int
	byMonth          []int
	bySetPos         []int
	wkst             time.Weekday
	positional, bare bool // BYDAY with a number (2TU, -1FR), and without
}

type byDay struct {
	n  int // 0: every such weekday; 2: the second; -1: the last
	wd time.Weekday
}

var weekdays = map[string]time.Weekday{"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
	"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday}

// Limits: a rule is never followed further than this.
const (
	maxPeriods = 5000 // days, weeks, months or years looked at per question
	maxCount   = 5000 // a COUNT above this is not believed
)

func ints(s string, lo, hi int) ([]int, bool) {
	var out []int
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n == 0 || n < lo || n > hi {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}

// parseRule reads an RRULE value. ok is false for a rule this package does
// not follow: a part it does not know, or a combination it does not cover.
func parseRule(s string) (*rule, bool) {
	r := &rule{interval: 1, wkst: time.Monday}
	for _, part := range strings.Split(strings.TrimSpace(s), ";") {
		if part == "" {
			continue
		}
		k, v, found := strings.Cut(part, "=")
		if !found {
			return nil, false
		}
		var ok bool
		switch strings.ToUpper(k) {
		case "FREQ":
			r.freq = strings.ToUpper(v)
			ok = slices.Contains([]string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"}, r.freq)
		case "INTERVAL":
			n, err := strconv.Atoi(v)
			r.interval, ok = n, err == nil && n >= 1 && n <= 1000
		case "COUNT":
			n, err := strconv.Atoi(v)
			r.count, ok = n, err == nil && n >= 1 && n <= maxCount
		case "UNTIL":
			r.hasUntil = true
			switch {
			case len(v) == 8:
				var err error
				r.until, err = time.Parse("20060102", v)
				r.until = r.until.Add(24*time.Hour - time.Second) // through that day
				ok = err == nil
			default:
				var err error
				r.untilUTC = strings.HasSuffix(v, "Z")
				r.until, err = time.Parse("20060102T150405", strings.TrimSuffix(v, "Z"))
				ok = err == nil
			}
		case "WKST":
			r.wkst, ok = weekdays[strings.ToUpper(v)]
		case "BYDAY":
			ok = true
			for _, p := range strings.Split(v, ",") {
				p = strings.ToUpper(strings.TrimSpace(p))
				if len(p) < 2 {
					return nil, false
				}
				wd, known := weekdays[p[len(p)-2:]]
				n := 0
				if num := p[:len(p)-2]; num != "" {
					var err error
					if n, err = strconv.Atoi(num); err != nil || n == 0 || n < -5 || n > 5 {
						return nil, false
					}
					r.positional = true
				} else {
					r.bare = true
				}
				if !known {
					return nil, false
				}
				r.byDay = append(r.byDay, byDay{n, wd})
			}
		case "BYMONTHDAY":
			r.byMonthDay, ok = ints(v, -31, 31)
		case "BYMONTH":
			r.byMonth, ok = ints(v, 1, 12)
		case "BYSETPOS":
			r.bySetPos, ok = ints(v, -366, 366)
		default:
			return nil, false // BYWEEKNO, BYYEARDAY, BYHOUR, …: not followed
		}
		if !ok {
			return nil, false
		}
	}
	switch r.freq {
	case "DAILY", "WEEKLY":
		// A numbered weekday or a position in a set means nothing here.
		if r.positional || len(r.bySetPos) > 0 || r.freq == "WEEKLY" && len(r.byMonthDay) > 0 {
			return nil, false
		}
	case "MONTHLY":
		if r.positional && r.bare {
			return nil, false
		}
	case "YEARLY":
		// "The second Tuesday" of a year needs its month to be named.
		if r.positional && (r.bare || len(r.byMonth) == 0) {
			return nil, false
		}
	default:
		return nil, false
	}
	sort.Ints(r.byMonth)
	return r, true
}

// past says whether an occurrence at wall starts after the rule's end.
func (r *rule) past(wall time.Time, z *Zone, viewer *time.Location) bool {
	switch {
	case !r.hasUntil:
		return false
	case r.untilUTC:
		return instant(wall, z, viewer).After(r.until)
	}
	return wall.After(r.until)
}

// each calls yield for the occurrences of an event that starts at base (a
// wall-clock time), in order, until yield returns false or the rule ends.
// from is a moment before which occurrences are of no interest: a rule
// without COUNT is not followed from its beginning. The first date of an
// event is always an occurrence, also when the rule would not land on it.
func (r *rule) each(base time.Time, z *Zone, viewer *time.Location, from time.Time, yield func(time.Time) bool) {
	first := 0
	if r.count == 0 {
		// Skip ahead. `from` as a wall-clock time may be off by a zone's
		// offset; one period of slack covers that.
		fw := from.UTC()
		days := int(fw.Sub(base).Hours() / 24)
		switch r.freq {
		case "DAILY":
			first = days/r.interval - 2
		case "WEEKLY":
			first = days/(7*r.interval) - 2
		case "MONTHLY":
			first = ((fw.Year()-base.Year())*12+int(fw.Month()-base.Month()))/r.interval - 2
		case "YEARLY":
			first = (fw.Year()-base.Year())/r.interval - 2
		}
		first = max(first, 0)
	}
	n := 0
	emit := func(t time.Time) bool {
		if r.past(t, z, viewer) {
			return false
		}
		n++
		if !yield(t) {
			return false
		}
		return r.count == 0 || n < r.count
	}
	sawBase := first > 0 // skipped ahead: the first date is long past
	for k := first; k < first+maxPeriods; k++ {
		for _, t := range r.period(base, k) {
			switch {
			case t.Before(base):
				continue
			case t.Equal(base):
				sawBase = true
			case !sawBase:
				sawBase = true
				if !emit(base) {
					return
				}
			}
			if !emit(t) {
				return
			}
		}
	}
	if !sawBase {
		emit(base)
	}
}

// period returns the occurrences in the k-th day, week, month or year of
// the rule, counted from the one that holds base, in order.
func (r *rule) period(base time.Time, k int) []time.Time {
	at := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, base.Hour(), base.Minute(), base.Second(), 0, time.UTC)
	}
	monthOK := func(t time.Time) bool { return len(r.byMonth) == 0 || slices.Contains(r.byMonth, int(t.Month())) }
	var out []time.Time
	switch r.freq {
	case "DAILY":
		t := at(base.Year(), base.Month(), base.Day()+k*r.interval)
		ok := monthOK(t)
		if len(r.byDay) > 0 {
			ok = ok && slices.ContainsFunc(r.byDay, func(b byDay) bool { return b.wd == t.Weekday() })
		}
		if len(r.byMonthDay) > 0 {
			dim := daysIn(t.Year(), t.Month())
			ok = ok && slices.ContainsFunc(r.byMonthDay, func(md int) bool { return md == t.Day() || md < 0 && dim+md+1 == t.Day() })
		}
		if ok {
			out = append(out, t)
		}
	case "WEEKLY":
		// The week that holds base, starting on WKST.
		start := base.Day() - (int(base.Weekday())-int(r.wkst)+7)%7 + 7*r.interval*k
		days := []time.Weekday{base.Weekday()}
		if len(r.byDay) > 0 {
			days = days[:0]
			for _, b := range r.byDay {
				days = append(days, b.wd)
			}
		}
		for _, wd := range days {
			if t := at(base.Year(), base.Month(), start+(int(wd)-int(r.wkst)+7)%7); monthOK(t) {
				out = append(out, t)
			}
		}
	case "MONTHLY":
		first := at(base.Year(), base.Month()+time.Month(k*r.interval), 1)
		if monthOK(first) {
			out = r.inMonth(first, base)
		}
	case "YEARLY":
		year := base.Year() + k*r.interval
		months := r.byMonth
		if len(months) == 0 {
			months = []int{int(base.Month())}
		}
		for _, m := range months {
			out = append(out, r.inMonth(at(year, time.Month(m), 1), base)...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	out = slices.CompactFunc(out, func(a, b time.Time) bool { return a.Equal(b) })
	if len(r.bySetPos) > 0 {
		var picked []time.Time
		for _, p := range r.bySetPos {
			if i := p - 1; p > 0 && i < len(out) {
				picked = append(picked, out[i])
			} else if i := len(out) + p; p < 0 && i >= 0 {
				picked = append(picked, out[i])
			}
		}
		sort.Slice(picked, func(i, j int) bool { return picked[i].Before(picked[j]) })
		out = slices.CompactFunc(picked, func(a, b time.Time) bool { return a.Equal(b) })
	}
	return out
}

func daysIn(y int, m time.Month) int { return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// inMonth returns the days of one month the rule names, at base's time of
// day. first is the first of that month.
func (r *rule) inMonth(first, base time.Time) []time.Time {
	dim := daysIn(first.Year(), first.Month())
	var days []int
	switch {
	case len(r.byMonthDay) > 0:
		for _, md := range r.byMonthDay {
			if md < 0 {
				md = dim + md + 1
			}
			if md >= 1 && md <= dim {
				days = append(days, md)
			}
		}
		if len(r.byDay) > 0 { // "the 13th, if it is a Friday"
			days = slices.DeleteFunc(days, func(d int) bool {
				wd := first.AddDate(0, 0, d-1).Weekday()
				return !slices.ContainsFunc(r.byDay, func(b byDay) bool { return b.wd == wd })
			})
		}
	case len(r.byDay) > 0:
		for _, b := range r.byDay {
			// The first day of the month with this weekday.
			d := 1 + (int(b.wd)-int(first.Weekday())+7)%7
			switch {
			case b.n == 0:
				for ; d <= dim; d += 7 {
					days = append(days, d)
				}
			case b.n > 0:
				if d += 7 * (b.n - 1); d <= dim {
					days = append(days, d)
				}
			default:
				last := d + 7*((dim-d)/7)
				if d = last + 7*(b.n+1); d >= 1 {
					days = append(days, d)
				}
			}
		}
	default:
		if base.Day() <= dim { // the 31st only in months that have one
			days = append(days, base.Day())
		}
	}
	out := make([]time.Time, 0, len(days))
	for _, d := range days {
		out = append(out, first.AddDate(0, 0, d-1))
	}
	return out
}
