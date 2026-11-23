package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/store"
)

const binsFile = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
	"BEGIN:VEVENT\r\nUID:b1\r\nSUMMARY:Paper bin\r\nDTSTART;VALUE=DATE:20261110\r\nDTEND;VALUE=DATE:20261111\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:b2\r\nSUMMARY:Residual waste\r\nDTSTART;VALUE=DATE:20261124\r\nDTEND;VALUE=DATE:20261125\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:b3\r\nSUMMARY:Glass\r\nDTSTART;VALUE=DATE:20261215\r\nDTEND;VALUE=DATE:20261216\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

const nextBinsFile = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
	"BEGIN:VEVENT\r\nUID:n1\r\nSUMMARY:Paper bin\r\nDTSTART;VALUE=DATE:20270105\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:n2\r\nSUMMARY:Glass\r\nDTSTART;VALUE=DATE:20271214\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// TestJoinLinkOnTheDay: where a calendar says how to join a meeting online,
// the day's appointment carries the link; other addresses in a calendar's
// text do not become links.
func TestJoinLinkOnTheDay(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin := s.login("robin")
	file := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:Sync\r\nDTSTART:20261124T090000Z\r\nDTEND:20261124T093000Z\r\n" +
		"DESCRIPTION:Join: https://meet.google.com/abc-defg-hij\\nAgenda: https://example.org/agenda\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:2\r\nSUMMARY:Lunch\r\nDTSTART:20261124T120000Z\r\nDTEND:20261124T130000Z\r\nLOCATION:https://example.org/menu\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	if code, body := sendFile(t, robin, "/api/v1/me/calendars", "work.ics", file, map[string]string{"name": "Work"}, nil); code != 200 {
		t.Fatalf("upload: %d %s", code, body)
	}
	var day struct {
		Events []struct{ Title, Join string }
	}
	robin.ok("GET", "/api/v1/day?tz=UTC", nil, &day)
	if len(day.Events) != 2 || day.Events[0].Join != "https://meet.google.com/abc-defg-hij" || day.Events[1].Join != "" {
		t.Errorf("join links: %+v", day.Events)
	}
}

type feedsRes struct {
	Feeds []struct {
		ID, Name, Host, First, Last, Error string
		Events                             int
		File, Open                         bool
		UsedUp                             bool `json:"used_up"`
		Fetched                            *time.Time
	}
}

// TestCalendarFile: a calendar that only comes as a file is uploaded, kept
// across a restart, shown like any calendar, and says when it runs out.
func TestCalendarFile(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin, dana := s.login("robin"), s.login("dana")
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, nil) // the browser says where the user is

	// What is not a calendar, too big, or without a name is refused.
	for name, c := range map[string]struct {
		file, content string
		fields        map[string]string
		key           string
	}{
		"not a calendar": {"x.ics", "<html>sign in</html>", map[string]string{"name": "Bins"}, "err.calendar_file"},
		"too big":        {"x.ics", "BEGIN:VCALENDAR\n" + strings.Repeat("X-PAD:"+strings.Repeat("p", 70)+"\n", calMaxFile/70) + "END:VCALENDAR\n", map[string]string{"name": "Bins"}, "err.calendar_file_big"},
		"no name":        {"x.ics", binsFile, nil, "err.calendar_name"},
		"no file":        {"", "", map[string]string{"name": "Bins"}, "err.calendar_file"},
	} {
		if code, body := sendFile(t, robin, "/api/v1/me/calendars", c.file, c.content, c.fields, nil); code != 400 || !strings.Contains(body, c.key) {
			t.Errorf("%s: %d %.120s", name, code, body)
		}
	}
	var f feedsRes
	if code, body := sendFile(t, robin, "/api/v1/me/calendars", "bins-2026.ics", binsFile, map[string]string{"name": " Bins  at home "}, &f); code != 200 {
		t.Fatalf("upload: %d %s", code, body)
	}
	if len(f.Feeds) != 1 || f.Feeds[0].Name != "Bins at home" || !f.Feeds[0].File || f.Feeds[0].Host != "" || f.Feeds[0].Events != 3 ||
		f.Feeds[0].First != "2026-11-10" || f.Feeds[0].Last != "2026-12-15" || f.Feeds[0].Open || f.Feeds[0].UsedUp || f.Feeds[0].Error != "" {
		t.Fatalf("the uploaded calendar: %+v", f.Feeds)
	}
	id := f.Feeds[0].ID
	if code, body := sendFile(t, robin, "/api/v1/me/calendars", "again.ics", binsFile, map[string]string{"name": "bins at HOME"}, nil); code != 400 || !strings.Contains(body, "err.calendar_twice") {
		t.Errorf("the same name twice: %d %s", code, body)
	}
	// Its text never comes back.
	if _, body := robin.do("GET", "/api/v1/me/calendars", nil, nil); strings.Contains(body, "Residual") || strings.Contains(body, "VEVENT") {
		t.Errorf("the list gives the file back: %s", body)
	}

	// It shows like any calendar: on the day, in the two weeks, to an assistant.
	var day dayRes
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	if day.Feeds != 1 || day.Stale || len(day.Events) != 1 || day.Events[0].Title != "Residual waste" || !day.Events[0].AllDay || day.Events[0].Calendar != "Bins at home" {
		t.Errorf("the day: %+v", day)
	}
	if _, body := robin.do("GET", "/api/v1/weeks?tz=Europe/Berlin", nil, nil); !strings.Contains(body, "Residual waste") {
		t.Errorf("the weeks: %.300s", body)
	}
	m := s.mcp("robin", store.ScopeMCP)
	if _, text, failed, _ := m.call("list_events", map[string]any{"from": "2026-11-24", "tz": "Europe/Berlin"}); failed || !strings.Contains(text, "Residual waste") {
		t.Errorf("list_events: %s", text)
	}
	// Another user has nothing of it.
	dana.ok("GET", "/api/v1/me/calendars", nil, &f)
	if len(f.Feeds) != 0 {
		t.Errorf("another user's calendars: %+v", f.Feeds)
	}
	day = dayRes{}
	dana.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	if day.Feeds != 0 || len(day.Events) != 0 {
		t.Errorf("another user's day: %+v", day)
	}
	if code, _ := sendFile(t, dana, "/api/v1/me/calendars/"+id+"/refresh", "x.ics", nextBinsFile, nil, nil); code != 404 {
		t.Errorf("another user replacing the file: %d", code)
	}

	// A restart: a second server over the same store reads the file again.
	// Fetching feeds does not touch it.
	again := New(s.st)
	again.FetchCalendars(t.Context())
	berlin, _ := time.LoadLocation("Europe/Berlin")
	from := time.Date(2026, 11, 24, 0, 0, 0, 0, berlin)
	events, feeds, stale := again.appointments("robin", from, from.AddDate(0, 0, 1), berlin)
	if feeds != 1 || stale || len(events) != 1 || events[0].Title != "Residual waste" {
		t.Errorf("after a restart: %d feeds, stale %v, %+v", feeds, stale, events)
	}
	if v := again.calViews("robin"); len(v) != 1 || v[0].Events != 3 || v[0].Last != "2026-12-15" {
		t.Errorf("the list after a restart: %+v", v)
	}

	// Used up: its last appointment is over. The newer file replaces it.
	now = time.Date(2026, 12, 16, 6, 0, 0, 0, time.UTC)
	robin.ok("GET", "/api/v1/me/calendars", nil, &f)
	if !f.Feeds[0].UsedUp {
		t.Errorf("not used up after its last day: %+v", f.Feeds[0])
	}
	now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	f = feedsRes{}
	robin.ok("GET", "/api/v1/me/calendars", nil, &f)
	if f.Feeds[0].UsedUp {
		t.Errorf("used up on its last day: %+v", f.Feeds[0])
	}
	f = feedsRes{}
	if code, body := sendFile(t, robin, "/api/v1/me/calendars/"+id+"/refresh", "bins-2027.ics", nextBinsFile, nil, &f); code != 200 {
		t.Fatalf("replacing: %d %s", code, body)
	}
	if len(f.Feeds) != 1 || f.Feeds[0].ID != id || f.Feeds[0].Name != "Bins at home" || f.Feeds[0].Events != 2 || f.Feeds[0].First != "2027-01-05" || f.Feeds[0].Last != "2027-12-14" || f.Feeds[0].UsedUp {
		t.Errorf("after replacing: %+v", f.Feeds)
	}
	if code, body := sendFile(t, robin, "/api/v1/me/calendars/"+id+"/refresh", "x.ics", "nonsense", nil, nil); code != 400 || !strings.Contains(body, "err.calendar_file") {
		t.Errorf("replacing with what is no calendar: %d %s", code, body)
	}
	// "Read again" on a file changes nothing; a subscription cannot be given a file.
	robin.ok("POST", "/api/v1/me/calendars/"+id+"/refresh", nil, &f)
	if f.Feeds[0].Events != 2 {
		t.Errorf("reading a file again: %+v", f.Feeds[0])
	}

	// A token is refused; removing takes the text with it.
	plain, _, err := s.st.AddToken("robin", "phone", "", []string{store.ScopeCapture, store.ScopeMCP})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", s.url+"/api/v1/me/calendars", nil)
	req.Header.Set("Authorization", "Bearer "+plain)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("a token on the calendars: %v %v", err, res.StatusCode)
	}
	f = feedsRes{}
	robin.ok("DELETE", "/api/v1/me/calendars/"+id, nil, &f)
	var text string
	if len(f.Feeds) != 0 || s.st.GetUserState("robin", calFileKey(id), &text) {
		t.Errorf("after removing: %+v, text kept: %v", f.Feeds, text != "")
	}
}
