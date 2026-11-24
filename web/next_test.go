package web

import (
	"testing"
	"time"
)

func TestUpNext(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 11, 24, h, m, 0, 0, time.UTC) }
	ev := func(title string, from, to time.Time) dayEvent { return dayEvent{Title: title, Start: from, End: to} }
	allDay := dayEvent{Title: "Bins", Start: at(0, 0), End: at(0, 0).AddDate(0, 0, 1), AllDay: true}
	free := dayEvent{Title: "Focus", Start: at(10, 0), End: at(11, 0), Free: true}
	birthday := dayEvent{Title: "Kim", Start: at(0, 0), End: at(0, 0), Birthday: true}
	eve := dayEvent{Title: "Glass", Start: at(30, 0), End: at(31, 0), Eve: true}
	point := ev("Reminder", at(10, 30), at(10, 30))
	for name, c := range map[string]struct {
		events     []dayEvent
		now        time.Time
		busy, next string
	}{
		"nothing":                {nil, at(9, 0), "", ""},
		"before the first":       {[]dayEvent{ev("Sync", at(10, 0), at(10, 30)), ev("Lunch", at(12, 0), at(13, 0))}, at(9, 0), "", "Sync"},
		"in one, another later":  {[]dayEvent{ev("Sync", at(10, 0), at(10, 30)), ev("Lunch", at(12, 0), at(13, 0))}, at(10, 10), "Sync", "Lunch"},
		"at the minute it ends":  {[]dayEvent{ev("Sync", at(10, 0), at(10, 30)), ev("Lunch", at(12, 0), at(13, 0))}, at(10, 30), "", "Lunch"},
		"at the minute it opens": {[]dayEvent{ev("Sync", at(10, 0), at(10, 30))}, at(10, 0), "Sync", ""},
		"after the last":         {[]dayEvent{ev("Sync", at(10, 0), at(10, 30))}, at(11, 0), "", ""},
		"two at once":            {[]dayEvent{ev("Short", at(10, 0), at(10, 30)), ev("Long", at(10, 0), at(11, 30))}, at(10, 5), "Long", ""},
		"what takes no time":     {[]dayEvent{allDay, free, birthday, eve, point, ev("Lunch", at(12, 0), at(13, 0))}, at(10, 15), "", "Lunch"},
		"tomorrow's first":       {[]dayEvent{ev("Sync", at(10, 0), at(10, 30)), ev("Early", at(32, 0), at(33, 0))}, at(18, 0), "", "Early"},
	} {
		busy, next := upNext(c.events, c.now)
		got := func(e *dayEvent) string {
			if e == nil {
				return ""
			}
			return e.Title
		}
		if got(busy) != c.busy || got(next) != c.next {
			t.Errorf("%s: busy %q next %q, want %q and %q", name, got(busy), got(next), c.busy, c.next)
		}
	}
}

// A calendar marked "the evening before" shows what it holds also on the day
// before, after that day's own appointments, and the title bar is told what
// comes next.
func TestEveningBeforeAndNext(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin := s.login("robin")
	robin.ok("GET", "/api/v1/day?tz=UTC", nil, nil)
	var f feedsRes
	if code, body := sendFile(t, robin, "/api/v1/me/calendars", "bins.ics", binsFile, map[string]string{"name": "Bins"}, &f); code != 200 {
		t.Fatalf("upload: %d %s", code, body)
	}
	work := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:Sync\r\nDTSTART:20261123T090000Z\r\nDTEND:20261123T093000Z\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:2\r\nSUMMARY:Lunch\r\nDTSTART:20261123T120000Z\r\nDTEND:20261123T130000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	if code, body := sendFile(t, robin, "/api/v1/me/calendars", "work.ics", work, map[string]string{"name": "Work"}, nil); code != 200 {
		t.Fatalf("upload: %d %s", code, body)
	}
	var day dayRes
	robin.ok("GET", "/api/v1/day?tz=UTC", nil, &day)
	if day.titles() != "Sync | Lunch" {
		t.Errorf("without the mark, the day before has nothing of the bins: %s", day.titles())
	}
	var marked struct {
		Feeds []struct {
			ID  string
			Eve bool
		}
	}
	robin.ok("PUT", "/api/v1/me/calendars/"+f.Feeds[0].ID, map[string]any{"eve": true}, &marked)
	if len(marked.Feeds) != 2 || !marked.Feeds[0].Eve || marked.Feeds[1].Eve {
		t.Fatalf("the mark: %+v", marked)
	}
	robin.ok("GET", "/api/v1/day?tz=UTC", nil, &day)
	if n := len(day.Events); n != 3 || day.Events[2].Title != "Residual waste" || !day.Events[2].Eve || !day.Events[2].Free ||
		day.Events[2].Start.Format(time.DateOnly) != "2026-11-24" || day.Events[0].Eve {
		t.Errorf("the day before: %+v", day.Events)
	}
	// On its own day it is there as before, once.
	robin.ok("GET", "/api/v1/day?tz=UTC&date=2026-11-24", nil, &day)
	if len(day.Events) != 1 || day.Events[0].Title != "Residual waste" || day.Events[0].Eve {
		t.Errorf("its own day: %+v", day.Events)
	}
	var weeks struct {
		Days []struct {
			Date   string
			Events []struct {
				Title string
				Eve   bool
			}
		}
	}
	robin.ok("GET", "/api/v1/weeks?tz=UTC", nil, &weeks)
	for _, d := range weeks.Days {
		eves := 0
		for _, e := range d.Events {
			if e.Eve {
				eves++
			}
		}
		if want := map[string]int{"2026-11-23": 1}[d.Date]; eves != want {
			t.Errorf("weeks, %s: %d reminders, want %d", d.Date, eves, want)
		}
	}

	type short struct {
		Title      string
		Start, End time.Time
	}
	var next struct {
		Feeds      int
		Busy, Next *short
	}
	robin.ok("GET", "/api/v1/next?tz=UTC", nil, &next)
	if next.Feeds != 2 || next.Busy != nil || next.Next == nil || next.Next.Title != "Sync" || next.Next.Start.Hour() != 9 {
		t.Errorf("at eight: %+v %+v", next.Busy, next.Next)
	}
	now = time.Date(2026, 11, 23, 9, 10, 0, 0, time.UTC)
	next.Busy, next.Next = nil, nil
	robin.ok("GET", "/api/v1/next?tz=UTC", nil, &next)
	if next.Busy == nil || next.Busy.Title != "Sync" || next.Next == nil || next.Next.Title != "Lunch" {
		t.Errorf("in the first: %+v %+v", next.Busy, next.Next)
	}
	now = time.Date(2026, 11, 23, 14, 0, 0, 0, time.UTC)
	next.Busy, next.Next = nil, nil
	robin.ok("GET", "/api/v1/next?tz=UTC", nil, &next)
	if next.Busy != nil || next.Next != nil {
		t.Errorf("after the last (the bins are no appointment): %+v %+v", next.Busy, next.Next)
	}
	// Another user's bar has nothing of it.
	var other struct {
		Feeds      int
		Busy, Next *short
	}
	s.login("dana").ok("GET", "/api/v1/next?tz=UTC", nil, &other)
	if other.Feeds != 0 || other.Busy != nil || other.Next != nil {
		t.Errorf("another user: %+v", other)
	}
}

// An appointment the user says is for information only stays on the day but
// takes none of their time: the title bar looks past it. Said for a series,
// it holds for every occurrence; said for one, only for that one.
func TestInformationOnly(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin := s.login("robin")
	cal := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:dojo\r\nSUMMARY:Dojo\r\nDTSTART:20261123T090000Z\r\nDTEND:20261123T100000Z\r\nRRULE:FREQ=DAILY;COUNT=3\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:lunch\r\nSUMMARY:Lunch\r\nDTSTART:20261123T120000Z\r\nDTEND:20261123T130000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	var f feedsRes
	if code, body := sendFile(t, robin, "/api/v1/me/calendars", "home.ics", cal, map[string]string{"name": "Home"}, &f); code != 200 {
		t.Fatalf("upload: %d %s", code, body)
	}
	type event struct {
		Title      string
		Cal, UID   string
		At         int64
		Free, Info bool
		Tagged     string
	}
	day := func(date string) []event {
		var d struct{ Events []event }
		robin.ok("GET", "/api/v1/day?tz=UTC&date="+date, nil, &d)
		return d.Events
	}
	nextIs := func(when time.Time, busy, next string) {
		t.Helper()
		now = when
		var res struct{ Busy, Next *struct{ Title string } }
		robin.ok("GET", "/api/v1/next?tz=UTC", nil, &res)
		title := func(e *struct{ Title string }) string {
			if e == nil {
				return ""
			}
			return e.Title
		}
		if title(res.Busy) != busy || title(res.Next) != next {
			t.Errorf("at %s: busy %q next %q, want %q and %q", when.Format("02 15:04"), title(res.Busy), title(res.Next), busy, next)
		}
	}
	at := func(d, h int) time.Time { return time.Date(2026, 11, d, h, 0, 0, 0, time.UTC) }
	nextIs(at(23, 8), "", "Dojo")

	dojo := day("2026-11-23")[0]
	tag := func(e event, scope string, info bool) {
		robin.ok("PUT", "/api/v1/appointments/tag", map[string]any{"cal": e.Cal, "uid": e.UID, "at": e.At, "scope": scope, "info": info}, nil)
	}
	tag(dojo, "series", true)
	for _, date := range []string{"2026-11-23", "2026-11-24"} {
		if e := day(date)[0]; e.Title != "Dojo" || !e.Free || !e.Info || e.Tagged != "series" {
			t.Errorf("%s, said for the series: %+v", date, e)
		}
	}
	if e := day("2026-11-23")[1]; e.Title != "Lunch" || e.Free || e.Info {
		t.Errorf("the other appointment: %+v", e)
	}
	nextIs(at(23, 8), "", "Lunch")
	nextIs(at(23, 9), "", "Lunch") // while it runs, the user is not in it
	nextIs(at(24, 8), "", "")      // tomorrow's and the day after's are looked past too

	// This one time the user goes along.
	second := day("2026-11-24")[0]
	tag(second, "series", false) // nothing said: the tag is gone
	if e := day("2026-11-24")[0]; e.Free || e.Info || e.Tagged != "" {
		t.Errorf("taken back: %+v", e)
	}
	tag(second, "one", true)
	if e := day("2026-11-23")[0]; e.Free || e.Info {
		t.Errorf("said for one, the others stay: %+v", e)
	}
	nextIs(at(23, 8), "", "Dojo")
	nextIs(at(24, 8), "", "Dojo") // the 25th's: the 24th's is for information
}

func TestByWhom(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) }
	list := []Brief{
		{ID: "a", Whom: "Kim", Updated: at(5)},
		{ID: "b", Whom: "", Updated: at(1)},
		{ID: "c", Whom: "the landlord", Updated: at(3)},
		{ID: "d", Whom: "kim", Updated: at(2)},
		{ID: "e", Whom: "The Landlord ", Updated: at(4)},
		{ID: "f", Whom: "Ada", Updated: at(6)},
	}
	got := ""
	for _, b := range byWhom(list) {
		got += b.ID + ":" + b.Whom + " "
	}
	// Kim's oldest is the oldest of all that name someone, so Kim comes
	// first, written as first seen; nobody named comes last.
	if want := "d:kim a:kim c:the landlord e:the landlord f:Ada b: "; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
