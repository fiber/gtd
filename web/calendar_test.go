package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

func TestPublicIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"93.184.216.34": true, "2606:2800:220:1:248:1893:25c8:1946": true, "8.8.8.8": true,
		"127.0.0.1": false, "127.8.9.1": false, "::1": false, "0.0.0.0": false, "::": false,
		"10.1.2.3": false, "172.16.0.1": false, "172.31.255.255": false, "192.168.1.10": false,
		"169.254.169.254": false, "fe80::1": false, "fd00::1": false, "fc00::1": false,
		"100.64.0.1": false, "198.18.0.1": false, "224.0.0.1": false, "ff02::1": false, "240.0.0.1": false,
		"::ffff:127.0.0.1": false, "::ffff:10.0.0.1": false, "::ffff:8.8.8.8": true, "64:ff9b::7f00:1": false,
	} {
		if got := publicIP(netip.MustParseAddr(ip)); got != want {
			t.Errorf("publicIP(%s) = %v", ip, got)
		}
	}
}

func TestCleanFeedURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://calendar.example/feed/abc123/basic.ics":   "https://calendar.example/feed/abc123/basic.ics",
		" webcal://calendar.example/feed.ics?key=s3cret  ": "https://calendar.example/feed.ics?key=s3cret",
		"WEBCAL://calendar.example/x":                      "https://calendar.example/x",
	} {
		if got, ok := cleanFeedURL(in); !ok || got != want {
			t.Errorf("cleanFeedURL(%q) = %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "calendar.example/feed.ics", "http://calendar.example/feed.ics", "ftp://calendar.example/x", "https://",
		"https://user:pw@calendar.example/x", "file:///etc/passwd", "javascript:alert(1)", "https://calendar.example/" + strings.Repeat("x", 2000)} {
		if got, ok := cleanFeedURL(in); ok {
			t.Errorf("cleanFeedURL(%q) accepted as %q", in, got)
		}
	}
}

// feedServer serves one calendar over TLS, counts what it is asked, and
// can be told to fail.
type feedServer struct {
	*httptest.Server
	mu          sync.Mutex
	body        string
	status      int
	requests    int
	conditional int
}

const feedPath = "/calendar/s3cr3t-t0ken/basic.ics"

func newFeedServer(t *testing.T, body string) *feedServer {
	f := &feedServer{body: body}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		if r.URL.Path != feedPath {
			http.NotFound(w, r)
			return
		}
		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		etag := `"v` + string(rune('0'+len(f.body)%10)) + `"`
		if r.Header.Get("If-None-Match") == etag {
			f.conditional++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "text/calendar")
		w.Write([]byte(f.body))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *feedServer) set(body string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body, f.status = body, status
}

func (f *feedServer) count() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests, f.conditional
}

const testFeed = `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:1
SUMMARY:1:1 with Dana
LOCATION:Room 2
DTSTART;TZID=Europe/Berlin:20261124T100000
DTEND;TZID=Europe/Berlin:20261124T103000
END:VEVENT
BEGIN:VEVENT
UID:2
SUMMARY:Bins out
DTSTART;VALUE=DATE:20261124
END:VEVENT
BEGIN:VEVENT
UID:3
SUMMARY:Drum lesson
DTSTART;TZID=W. Europe Standard Time:20261103T180000
DURATION:PT45M
RRULE:FREQ=WEEKLY
END:VEVENT
BEGIN:VEVENT
UID:4
SUMMARY:Late call about the Danaides
DTSTART;TZID=Europe/Berlin:20261124T233000
DURATION:PT1H
TRANSP:TRANSPARENT
END:VEVENT
BEGIN:VEVENT
UID:5
SUMMARY:Dentist
DTSTART;TZID=Europe/Berlin:20261125T083000
DURATION:PT30M
END:VEVENT
BEGIN:VEVENT
UID:6
SUMMARY:Odd one
DTSTART;TZID=Europe/Berlin:20261124T070000
RRULE:FREQ=YEARLY;BYWEEKNO=48
END:VEVENT
END:VCALENDAR
`

type dayRes struct {
	Date   string
	TZ     string
	Feeds  int
	Stale  bool
	Events []struct {
		Start, End time.Time
		AllDay     bool `json:"all_day"`
		Title      string
		Location   string
		Calendar   string
		Free       bool
		Eve        bool
		Person     string
	}
	Tomorrow []struct{ Title string }
}

func (d dayRes) titles() string {
	var out []string
	for _, e := range d.Events {
		out = append(out, e.Title)
	}
	return strings.Join(out, " | ")
}

// TestCalendarFeeds: a user subscribes to a feed; the day shows its
// appointments; the feed's address never comes back; a failing feed keeps
// what it had and says so.
func TestCalendarFeeds(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	feed := newFeedServer(t, testFeed)
	s.srv.calHTTP = feed.Client()
	robin, dana := s.login("robin"), s.login("dana")
	addr := feed.URL + feedPath

	// Nothing subscribed: the day has nothing, and says that there are no feeds.
	var day dayRes
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	if day.Feeds != 0 || len(day.Events) != 0 || day.Stale || day.Date != "2026-11-24" {
		t.Errorf("without a feed: %+v", day)
	}

	for name, in := range map[string]map[string]string{
		"no name":         {"name": " ", "url": addr},
		"not https":       {"name": "Work", "url": strings.Replace(addr, "https://", "http://", 1)},
		"not an address":  {"name": "Work", "url": "my calendar"},
		"a name too long": {"name": strings.Repeat("x", 41), "url": addr},
	} {
		if code, body := robin.do("POST", "/api/v1/me/calendars", in, nil); code != 400 || !strings.Contains(body, "err.calendar_") {
			t.Errorf("adding with %s: %d %s", name, code, body)
		}
	}
	var list struct {
		Feeds []calFeedView
	}
	code, body := robin.do("POST", "/api/v1/me/calendars", map[string]string{"name": "  Work ", "url": "webcal://" + strings.TrimPrefix(addr, "https://")}, &list)
	if code != 200 || len(list.Feeds) != 1 {
		t.Fatalf("adding: %d %s", code, body)
	}
	f := list.Feeds[0]
	if f.Name != "Work" || f.Host != "127.0.0.1" || f.Events != 6 || f.Unknown != 1 || f.Zones != 0 || f.Error != "" || f.Fetched == nil || !f.Fetched.Equal(now) {
		t.Errorf("the feed: %+v", f)
	}
	if strings.Contains(body, "s3cr3t") || strings.Contains(body, "basic.ics") {
		t.Errorf("the answer gives the address away: %s", body)
	}
	// The owner gets the address back against their password, and only so.
	var shown struct{ URL string }
	if code, body := robin.do("POST", "/api/v1/me/calendars/"+f.ID+"/address", map[string]string{"password": "wrong"}, nil); code != 400 || strings.Contains(body, "s3cr3t") {
		t.Errorf("the address with a wrong password: %d %s", code, body)
	}
	robin.ok("POST", "/api/v1/me/calendars/"+f.ID+"/address", map[string]string{"password": password}, &shown)
	if !strings.Contains(shown.URL, "s3cr3t") || !strings.HasPrefix(shown.URL, "https://") {
		t.Errorf("the address shown: %q", shown.URL)
	}
	if code, _ := s.login("dana").do("POST", "/api/v1/me/calendars/"+f.ID+"/address", map[string]string{"password": password}, nil); code != 404 {
		t.Errorf("someone else asks for the address: %d, want 404", code)
	}
	if code, body := robin.do("GET", "/api/v1/me/calendars", nil, nil); code != 200 || strings.Contains(body, "s3cr3t") {
		t.Errorf("the list gives the address away: %d %s", code, body)
	}
	if code, body := robin.do("POST", "/api/v1/me/calendars", map[string]string{"name": "work", "url": addr}, nil); code != 400 || !strings.Contains(body, "err.calendar_twice") {
		t.Errorf("the same name twice: %d %s", code, body)
	}
	// Another user has no part in it.
	if code, body := dana.do("GET", "/api/v1/me/calendars", nil, nil); code != 200 || strings.Contains(body, "Work") {
		t.Errorf("dana's list: %d %s", code, body)
	}
	if code, _ := dana.do("DELETE", "/api/v1/me/calendars/"+f.ID, nil, nil); code != 404 {
		t.Errorf("dana removing robin's feed: %d", code)
	}
	dana.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	if day.Feeds != 0 || len(day.Events) != 0 {
		t.Errorf("dana's day: %+v", day)
	}

	// The day in Berlin: all day first, then by the clock. Dana is a member
	// of a space robin is in: her name in a title links to her.
	day = dayRes{}
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	if got := day.titles(); got != "Bins out | Odd one | 1:1 with Dana | Drum lesson | Late call about the Danaides" || day.Feeds != 1 || day.Stale || day.TZ != "Europe/Berlin" {
		t.Fatalf("the day: %s %+v", got, day)
	}
	e := day.Events
	if !e[0].AllDay || e[0].Calendar != "Work" || e[2].Person != "dana" || e[2].Location != "Room 2" || e[2].Start.UTC().Format("15:04") != "09:00" ||
		e[3].Start.UTC().Format("15:04") != "17:00" || e[3].End.Sub(e[3].Start) != 45*time.Minute || e[4].Person != "" || !e[4].Free || e[0].Person != "" {
		t.Errorf("the day's entries: %+v", e)
	}
	if len(day.Tomorrow) != 1 || day.Tomorrow[0].Title != "Dentist" {
		t.Errorf("tomorrow: %+v", day.Tomorrow)
	}
	// 23:30 in Berlin is the same day in Berlin and in London, and the next morning in Tokyo.
	for _, c := range []struct{ tz, date, want string }{
		{"Europe/London", "2026-11-24", "Bins out | Odd one | 1:1 with Dana | Drum lesson | Late call about the Danaides"},
		{"Asia/Tokyo", "2026-11-24", "Bins out | Odd one | 1:1 with Dana"},
		{"Asia/Tokyo", "2026-11-25", "Drum lesson | Late call about the Danaides | Dentist"},
		{"Europe/Berlin", "2026-11-25", "Late call about the Danaides | Dentist"},
		{"Europe/Berlin", "2026-12-01", "Drum lesson"},
	} {
		day = dayRes{}
		robin.ok("GET", "/api/v1/day?tz="+c.tz+"&date="+c.date, nil, &day)
		if got := day.titles(); got != c.want {
			t.Errorf("%s in %s: %s", c.date, c.tz, got)
		}
	}
	for _, q := range []string{"tz=Mars/Olympus", "tz=Local", "tz=Europe/Berlin&date=tomorrow"} {
		if code, _ := robin.do("GET", "/api/v1/day?"+q, nil, nil); code != 400 {
			t.Errorf("day?%s: %d", q, code)
		}
	}

	// Reading again asks "has it changed?" and keeps what it has.
	now = now.Add(calEvery)
	robin.ok("POST", "/api/v1/me/calendars/"+f.ID+"/refresh", nil, &list)
	if _, cond := feed.count(); cond != 1 || list.Feeds[0].Events != 6 || !list.Feeds[0].Fetched.Equal(now) || list.Feeds[0].Error != "" {
		t.Errorf("after reading again: %d conditional answers, %+v", cond, list.Feeds[0])
	}
	// The feed fails: yesterday's appointments stay, and the day says that it may be stale.
	feed.set(testFeed, 500)
	robin.ok("POST", "/api/v1/me/calendars/"+f.ID+"/refresh", nil, &list)
	if list.Feeds[0].Error != "status" || list.Feeds[0].Events != 6 || !list.Feeds[0].Fetched.Equal(now) {
		t.Errorf("a failing feed: %+v", list.Feeds[0])
	}
	day = dayRes{}
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	if !day.Stale || len(day.Events) != 5 {
		t.Errorf("the day with a failing feed: stale %v, %d events", day.Stale, len(day.Events))
	}
	feed.set("<html>Sign in to continue</html>", 0)
	robin.ok("POST", "/api/v1/me/calendars/"+f.ID+"/refresh", nil, &list)
	if list.Feeds[0].Error != "not_a_calendar" || list.Feeds[0].Events != 6 {
		t.Errorf("a page that is no calendar: %+v", list.Feeds[0])
	}
	feed.set(strings.Repeat("X", calMaxBytes+10), 0)
	robin.ok("POST", "/api/v1/me/calendars/"+f.ID+"/refresh", nil, &list)
	if list.Feeds[0].Error != "too_big" {
		t.Errorf("a feed that is too big: %+v", list.Feeds[0])
	}
	feed.set(testFeed, 0)

	// The daemon's round reads the feeds of active users only.
	before, _ := feed.count()
	s.srv.FetchCalendars(context.Background())
	if after, _ := feed.count(); after != before+1 {
		t.Errorf("a round made %d requests", after-before)
	}
	if err := s.st.UpdateUser("robin", func(u *core.User) error { u.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	s.srv.FetchCalendars(context.Background())
	if after, _ := feed.count(); after != before+1 {
		t.Errorf("a deactivated user's feed was read")
	}
	s.st.UpdateUser("robin", func(u *core.User) error { u.Disabled = false; return nil })

	// A token does not get at the feeds or the day through the web API.
	plain, _, err := s.st.AddToken("robin", "assistant", "", []string{store.ScopeMCP})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/me/calendars", "/api/v1/day"} {
		req, _ := http.NewRequest("GET", s.url+path, nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("a token on %s: %d", path, res.StatusCode)
		}
	}
	// An assistant reads the appointments through its own tool: without a
	// zone, in the one the user's browser named last.
	robin = s.login("robin")
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, nil)
	m := s.mcp("robin", store.ScopeMCP)
	out := m.ok("list_events", map[string]any{})
	evs := out["events"].([]any)
	if out["tz"] != "Europe/Berlin" || out["calendars"] != float64(1) || len(evs) != 5 || out["stale"] != nil {
		t.Fatalf("list_events: %v", out)
	}
	first, third := evs[0].(map[string]any), evs[2].(map[string]any)
	if first["title"] != "Bins out" || first["start"] != "2026-11-24" || first["end"] != "2026-11-24" || first["all_day"] != true ||
		third["title"] != "1:1 with Dana" || third["start"] != "2026-11-24T10:00:00+01:00" || third["calendar"] != "Work" {
		t.Errorf("list_events entries: %v / %v", first, third)
	}
	if got := titles(m.ok("list_events", map[string]any{"from": "2026-11-25", "to": "2026-12-01", "tz": "UTC"}), "events"); got != "Dentist | Drum lesson" {
		t.Errorf("a week: %s", got)
	}
	for name, args := range map[string]map[string]any{
		"too many days":   {"from": "2026-11-01", "to": "2026-11-20"},
		"to before from":  {"from": "2026-11-10", "to": "2026-11-01"},
		"a zone unknown":  {"tz": "Mars/Olympus"},
		"a date unknown":  {"from": "tomorrow"},
		"an unknown part": {"calendar": "Work"},
	} {
		if _, _, _, code := m.call("list_events", args); code != -32602 {
			t.Errorf("list_events with %s: code %v", name, code)
		}
	}

	// Removing the feed takes its appointments with it.
	robin.ok("DELETE", "/api/v1/me/calendars/"+f.ID, nil, &list)
	day = dayRes{}
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	if len(list.Feeds) != 0 || day.Feeds != 0 || len(day.Events) != 0 {
		t.Errorf("after removing: %+v %+v", list, day)
	}
}

// TestCalendarGuard: the daemon does not fetch a feed from this machine or
// its network, whatever name the address has.
func TestCalendarGuard(t *testing.T) {
	s := newSite(t)
	feed := newFeedServer(t, testFeed)
	robin := s.login("robin")
	var list struct {
		Feeds []calFeedView
	}
	// The real client: the feed server is on 127.0.0.1.
	robin.ok("POST", "/api/v1/me/calendars", map[string]string{"name": "Inside", "url": feed.URL + feedPath}, &list)
	if n, _ := feed.count(); n != 0 || len(list.Feeds) != 1 || list.Feeds[0].Error != "refused" || list.Feeds[0].Events != 0 {
		t.Errorf("a feed on this machine: %d requests, %+v", n, list.Feeds)
	}
	// A redirect from outside to inside is followed by the same dialler, and
	// a redirect that leaves https is not followed at all.
	c := calClient(false)
	req, _ := http.NewRequest("GET", "http://calendar.example/x", nil)
	if err := c.CheckRedirect(req, nil); err == nil {
		t.Error("a redirect to http was allowed")
	}
	req, _ = http.NewRequest("GET", "https://calendar.example/x", nil)
	if err := c.CheckRedirect(req, make([]*http.Request, 3)); err == nil {
		t.Error("a fourth redirect was allowed")
	}
	if err := c.CheckRedirect(req, make([]*http.Request, 2)); err != nil {
		t.Errorf("a third request was refused: %v", err)
	}
}

func TestMentions(t *testing.T) {
	for _, c := range []struct {
		title, name string
		want        bool
	}{
		{"1:1 with Kim", "Kim", true}, {"1:1 with kim", "Kim", true}, {"Kim/Lee sync", "kim", true}, {"Kim", "Kim", true},
		{"(Kim) lunch", "Kim", true}, {"Kimono fitting", "Kim", false}, {"Joachim", "Kim", false}, {"Kim2 server", "Kim", false},
		{"Call with Kim Lee", "Kim Lee", true}, {"Übung mit Jörg", "jörg", true}, {"Jörgs Feier", "Jörg", false}, {"", "Kim", false},
	} {
		if got := mentions(c.title, c.name); got != c.want {
			t.Errorf("mentions(%q, %q) = %v", c.title, c.name, got)
		}
	}
}

// TestWeeks: the Calendar page gets the current week and the next, Monday to
// Sunday in the user's zone, with the appointments and the user's own dated
// work on their days.
func TestWeeks(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 26, 6, 0, 0, 0, time.UTC) // a Thursday
	s.st.Now = func() time.Time { return now }
	feed := newFeedServer(t, testFeed)
	s.srv.calHTTP = feed.Client()
	robin, dana := s.login("robin"), s.login("dana")
	robin.ok("POST", "/api/v1/me/calendars", map[string]string{"name": "Work", "url": feed.URL + feedPath}, nil)
	s.srv.FetchCalendars(context.Background())
	due := robin.create("robin", map[string]any{"kind": "action", "title": "Send the report", "due": "2026-11-27"})
	robin.create("robin", map[string]any{"kind": "project", "title": "Move the office", "target": "2026-12-04"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Far away", "due": "2026-12-20"})
	robin.create("net", map[string]any{"kind": "action", "title": "Dana's part", "owner": "dana", "due": "2026-11-27"})
	type weeks struct {
		Today string
		Feeds int
		Days  []struct {
			Date   string
			Events []struct{ Title, Person string }
			Due    []struct{ ID, Title string }
			Target []struct{ Title string }
		}
	}
	var w weeks
	robin.ok("GET", "/api/v1/weeks?tz=Europe/Berlin", nil, &w)
	if w.Today != "2026-11-26" || w.Feeds != 1 || len(w.Days) != 14 || w.Days[0].Date != "2026-11-23" || w.Days[13].Date != "2026-12-06" {
		t.Fatalf("the two weeks: today %s, %d feeds, %d days from %s", w.Today, w.Feeds, len(w.Days), w.Days[0].Date)
	}
	by := map[string]int{}
	for i, d := range w.Days {
		by[d.Date] = i
	}
	tue := w.Days[by["2026-11-24"]]
	if len(tue.Events) != 5 || tue.Events[0].Title != "Bins out" || tue.Events[2].Title != "1:1 with Dana" || tue.Events[2].Person != "dana" {
		t.Errorf("Tuesday's appointments: %+v", tue.Events)
	}
	fri := w.Days[by["2026-11-27"]]
	if len(fri.Due) != 1 || fri.Due[0].ID != due {
		t.Errorf("Friday's due items (someone else's action must not show): %+v", fri.Due)
	}
	if next := w.Days[by["2026-12-04"]]; len(next.Target) != 1 || next.Target[0].Title != "Move the office" {
		t.Errorf("next Friday's targets: %+v", next.Target)
	}
	// On a Sunday evening in Berlin the week is still the one that began six days before.
	now = time.Date(2026, 11, 29, 22, 30, 0, 0, time.UTC) // Sunday 23:30 in Berlin
	robin.ok("GET", "/api/v1/weeks?tz=Europe/Berlin", nil, &w)
	if w.Today != "2026-11-29" || w.Days[0].Date != "2026-11-23" {
		t.Errorf("Sunday night in Berlin: today %s, week from %s", w.Today, w.Days[0].Date)
	}
	// Another user sees their own calendars and dates only.
	dana.ok("GET", "/api/v1/weeks?tz=Europe/Berlin", nil, &w)
	if w.Feeds != 0 || len(w.Days[by["2026-11-24"]].Events) != 0 {
		t.Errorf("another user's weeks: %+v", w)
	}
}

// TestCalendarViaProxy: with calendars.via_proxy a feed is fetched through
// the environment's proxy and never directly: without a proxy for its
// address the fetch is refused, not made.
func TestCalendarViaProxy(t *testing.T) {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if os.Getenv(name) != "" {
			t.Skip("a proxy is set in this environment")
		}
	}
	direct := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { direct = true }))
	defer srv.Close()
	_, err := calClient(true).Get(srv.URL + "/basic.ics")
	if err == nil || !errors.Is(err, errNotPublic) || direct {
		t.Errorf("without a proxy: %v (reached directly: %v)", err, direct)
	}
	tr := calClient(true).Transport.(*http.Transport)
	if tr.Proxy == nil || tr.DialContext != nil {
		t.Error("the proxied client dials by itself")
	}
}
