package core

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Repeating actions. An action's `repeat` says when it comes back after it
// was done:
//
//	"3d", "2w"      three days, or two weeks, after the day it was done
//	"1m", "3m"      one month, or three, after the day it was done: the same
//	                day of that month, or its last day if it has no such day
//	"mon,wed,fri"   on the next of these weekdays after the day it was done
//	"monthly:1"     on that day of the next month it has not yet come in: a
//	                fixed day of the calendar, whenever this one was done.
//	                Its due and target dates keep their day of the month too.
//
// When a repeating action is completed, the rule creates its successor as a
// system op in the same batch: a copy, deferred until that date. The tickler
// brings it back on the day. There is only ever one open instance: skipping a
// day does not pile up copies.

var weekdayNames = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// ParseRepeat checks a repeat value and returns it in canonical form (weekdays
// in week order, without duplicates). The empty string means "does not repeat".
func ParseRepeat(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", nil
	}
	if unit := s[len(s)-1]; unit == 'd' || unit == 'w' || unit == 'm' {
		most := 365
		if unit == 'm' {
			most = 24
		}
		if n, err := strconv.Atoi(s[:len(s)-1]); err == nil && n >= 1 && n <= most {
			return strconv.Itoa(n) + string(unit), nil
		}
	}
	if d, ok := strings.CutPrefix(s, "monthly:"); ok {
		if n, err := strconv.Atoi(d); err == nil && n >= 1 && n <= 31 {
			return "monthly:" + strconv.Itoa(n), nil
		}
		return "", fmt.Errorf("%w: repeat %q (the day of the month is 1 to 31)", ErrInvalid, s)
	}
	var days []int
	for _, part := range strings.Split(s, ",") {
		i := slices.Index(weekdayNames, strings.TrimSpace(part))
		if i < 0 {
			return "", fmt.Errorf("%w: repeat %q (want e.g. 2d, 1w, 3m, monthly:1 or mon,wed,fri)", ErrInvalid, s)
		}
		if !slices.Contains(days, i) {
			days = append(days, i)
		}
	}
	slices.Sort(days)
	names := make([]string, len(days))
	for i, d := range days {
		names[i] = weekdayNames[d]
	}
	return strings.Join(names, ","), nil
}

// NextRepeat returns the date a repeating action comes back, given the date
// (YYYY-MM-DD) it was done. repeat must be canonical and not empty.
func NextRepeat(repeat, done string) string {
	t, err := time.Parse(time.DateOnly, done)
	if err != nil {
		return done
	}
	if d, ok := strings.CutPrefix(repeat, "monthly:"); ok {
		n, _ := strconv.Atoi(d)
		return onDay(t, n, true).Format(time.DateOnly)
	}
	if unit := repeat[len(repeat)-1]; unit == 'd' || unit == 'w' || unit == 'm' {
		if n, err := strconv.Atoi(repeat[:len(repeat)-1]); err == nil {
			switch unit {
			case 'm':
				// The same day n months on. A month without that day (the
				// 31st, the 30th of February) gives its last day, not a day
				// of the month after.
				first := time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
				last := first.AddDate(0, 1, -1).Day()
				return first.AddDate(0, 0, min(t.Day(), last)-1).Format(time.DateOnly)
			case 'w':
				n *= 7
			}
			return t.AddDate(0, 0, n).Format(time.DateOnly)
		}
	}
	days := strings.Split(repeat, ",")
	for i := 1; i <= 7; i++ {
		next := t.AddDate(0, 0, i)
		if slices.Contains(days, weekdayNames[(int(next.Weekday())+6)%7]) {
			return next.Format(time.DateOnly)
		}
	}
	return done
}

// onDay is the next date whose day of the month is day: after t, or with
// after false on or after t. A month without that day gives its last day.
func onDay(t time.Time, day int, after bool) time.Time {
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	for m := 0; ; m++ {
		first := time.Date(t.Year(), t.Month()+time.Month(m), 1, 0, 0, 0, 0, time.UTC)
		d := first.AddDate(0, 0, min(day, first.AddDate(0, 1, -1).Day())-1)
		if d.After(t) || !after && d.Equal(t) {
			return d
		}
	}
}

// monthlyDate moves a date of a monthly action (its due or target) to the
// first date on or after start that has the same day of the month.
func monthlyDate(date, start string) string {
	d, err := time.Parse(time.DateOnly, date)
	s, serr := time.Parse(time.DateOnly, start)
	if date == "" || err != nil || serr != nil {
		return ""
	}
	return onDay(s, d.Day(), false).Format(time.DateOnly)
}

// repeatRule creates the successor of a repeating action that was just
// completed. Dropping or trashing ends the repetition. It returns the ID of
// the item it created, or "".
func repeatRule(ws *State, op Op, before, after *Item, newID func() string, res *Result) string {
	if after.Kind != KindAction || after.Repeat == "" || after.State != StDone || before == nil || before.State == StDone {
		return ""
	}
	next := Item{ID: newID(), Kind: KindAction, State: StNext, Title: after.Title, Body: after.Body,
		Project: after.Project, Area: after.Area, Context: after.Context, Owner: after.Owner,
		// The next one is in the same areas and counts for the same projects,
		// as far as those are still there.
		MoreAreas: live(ws, after.MoreAreas, KindArea), AlsoFor: live(ws, after.AlsoFor, KindProject),
		Energy: after.Energy, Time: after.Time, Repeat: after.Repeat, Template: after.Template, Fields: after.Fields,
		Source: Source{Via: System}, DerivedFrom: []string{after.ID},
		DeferUntil: NextRepeat(after.Repeat, op.TS.Format(time.DateOnly))}
	if strings.HasPrefix(after.Repeat, "monthly:") {
		// "Every month by the 5th": the next one is due on the 5th that
		// follows the day it comes back.
		next.Due, next.Target = monthlyDate(after.Due, next.DeferUntil), monthlyDate(after.Target, next.DeferUntil)
	}
	d := Op{V: Version, ID: newID(), Space: op.Space, TS: op.TS, Actor: System, Via: System, Type: OpCreate, Payload: mustJSON(next)}
	if err := prepareCreate(ws, &d); err != nil {
		return "" // cannot happen for a copy of a valid action; never fail the completion over it
	}
	it, err := replayItem(nil, d)
	if err != nil {
		return ""
	}
	ws.Pending[it.ID] = it
	res.Ops = append(res.Ops, d)
	return it.ID
}
