package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web/ical"
)

// Calendars: the day's fixed appointments, read from calendar feeds the
// user subscribes to (the ICS links Office 365 and Google Calendar publish).
//
// gtd reads calendars and never manages one: no creating, no changing, no
// invitations, no reminders, nothing written back (NON_GOALS). In GTD's
// terms this is the hard landscape of the day: what is fixed, shown next to
// what the day's lists ask for. It ranks nothing.
//
// A feed's address is a secret like a token: it is user state, not an op,
// not exported, and never sent back to the client. The appointments
// themselves are kept in memory only and fetched again after a restart.

// calFeed is one subscription (user state "calendars").
type calFeed struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

const (
	calStateKey = "calendars"
	calEvery    = 15 * time.Minute
	calMaxBytes = 5 << 20
	calMaxFeeds = 10
	calMaxDays  = 14 // the longest span one question may cover
)

// calData is what the daemon knows about one feed right now.
type calData struct {
	cal     *ical.Calendar
	fetched time.Time // the last time the feed was read successfully
	err     string    // why the last attempt failed: a member of calendar.err.*
	etag    string
	lastMod string
}

// calendars holds the feeds' appointments, by user and feed ID.
type calendars struct {
	mu   sync.Mutex
	data map[string]*calData
}

func calKey(user, feed string) string { return user + "\x00" + feed }

func (c *calendars) get(user, feed string) calData {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := c.data[calKey(user, feed)]; d != nil {
		return *d
	}
	return calData{}
}

func (c *calendars) set(user, feed string, d calData) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data == nil {
		c.data = map[string]*calData{}
	}
	c.data[calKey(user, feed)] = &d
}

func (c *calendars) drop(user, feed string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.data, calKey(user, feed))
}

func (s *Server) calFeeds(user string) []calFeed {
	var feeds []calFeed
	s.st.GetUserState(user, calStateKey, &feeds)
	return feeds
}

// ---- fetching ----

var errNotPublic = errors.New("the address is not a public one")

// publicIP says whether the daemon may connect to an address for a feed.
// Users type the addresses, so they must not be a way to reach this
// machine, its network, or the services cloud hosts put on link-local
// addresses.
func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, block := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "2001:db8::/32", "2002::/16", "fec0::/10",
	} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return false
		}
	}
	return true
}

// calClient is the client feeds are fetched with: https only, straight to
// the host (no proxy, which would hide where the request really goes), a
// few redirects, and never to an address that is not public. The check is
// made on the address actually dialled, after the name was resolved.
func calClient() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !publicIP(ap.Addr()) {
			return fmt.Errorf("%w: %s", errNotPublic, address)
		}
		return nil
	}}
	return &http.Client{
		Timeout:   20 * time.Second,
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 4, IdleConnTimeout: time.Minute},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" {
				return errors.New("too many redirects, or one that leaves https")
			}
			return nil
		},
	}
}

// cleanFeedURL checks an address a user typed. Calendar programs hand out
// "webcal://" links: that is https by another name.
func cleanFeedURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 9 && strings.EqualFold(raw[:9], "webcal://") {
		raw = "https://" + raw[9:]
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(raw) > 2000 {
		return "", false
	}
	return u.String(), true
}

// fetchFeed reads one feed and keeps what it holds. On failure the
// appointments read before stay, and the feed says why it is stale.
func (s *Server) fetchFeed(ctx context.Context, user string, f calFeed) {
	d := s.cals.get(user, f.ID)
	fail := func(why string) {
		d.err = why
		s.cals.set(user, f.ID, d)
	}
	client := s.calHTTP
	if client == nil {
		client = calClient()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", f.URL, nil)
	if err != nil {
		fail("address")
		return
	}
	req.Header.Set("Accept", "text/calendar, text/plain;q=0.5")
	req.Header.Set("User-Agent", "gtd-calendar")
	if d.cal != nil { // only ask "has it changed?" while the last copy is still here
		if d.etag != "" {
			req.Header.Set("If-None-Match", d.etag)
		}
		if d.lastMod != "" {
			req.Header.Set("If-Modified-Since", d.lastMod)
		}
	}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errNotPublic) {
			fail("refused")
		} else {
			fail("unreachable")
		}
		return
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotModified && d.cal != nil:
		d.fetched, d.err = s.st.Now(), ""
		s.cals.set(user, f.ID, d)
		return
	case res.StatusCode != http.StatusOK:
		fail("status")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, calMaxBytes+1))
	if err != nil {
		fail("unreachable")
		return
	}
	if len(raw) > calMaxBytes {
		fail("too_big")
		return
	}
	cal, err := ical.Parse(strings.NewReader(string(raw)))
	if err != nil {
		fail("not_a_calendar")
		return
	}
	s.cals.set(user, f.ID, calData{cal: cal, fetched: s.st.Now(), etag: res.Header.Get("ETag"), lastMod: res.Header.Get("Last-Modified")})
}

// FetchCalendars reads every feed of every active user once.
func (s *Server) FetchCalendars(ctx context.Context) {
	var users []string
	s.st.EachUser(func(u *core.User) {
		if !u.Disabled {
			users = append(users, u.ID)
		}
	})
	sort.Strings(users)
	for _, user := range users {
		for _, f := range s.calFeeds(user) {
			if ctx.Err() != nil {
				return
			}
			s.fetchFeed(ctx, user, f)
		}
	}
}

// WatchCalendars keeps the feeds current: at start, and every quarter of
// an hour. It returns when ctx ends.
func (s *Server) WatchCalendars(ctx context.Context) {
	tick := time.NewTicker(calEvery)
	defer tick.Stop()
	for {
		s.FetchCalendars(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// ---- the user's feeds (Settings) ----

// calFeedView is a feed as the client sees it: without its address.
type calFeedView struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Host    string     `json:"host"` // where it comes from; the address itself is never shown again
	Fetched *time.Time `json:"fetched,omitempty"`
	Events  int        `json:"events"`
	Unknown int        `json:"unknown"` // recurrence rules not understood: those appointments show once
	Zones   int        `json:"zones"`   // times whose zone is unknown: read as UTC
	Error   string     `json:"error,omitempty"`
}

func (s *Server) calViews(user string) []calFeedView {
	out := []calFeedView{}
	for _, f := range s.calFeeds(user) {
		v := calFeedView{ID: f.ID, Name: f.Name}
		if u, err := url.Parse(f.URL); err == nil {
			v.Host = u.Hostname()
		}
		d := s.cals.get(user, f.ID)
		if !d.fetched.IsZero() {
			v.Fetched = &d.fetched
		}
		if d.cal != nil {
			v.Events, v.Unknown, v.Zones = len(d.cal.Events), d.cal.Unknown, d.cal.ZoneWarnings
		}
		v.Error = d.err
		out = append(out, v)
	}
	return out
}

// calendarFeeds lists, adds, refreshes and removes the user's feeds.
//
//	GET    /me/calendars               → {feeds: [...]}
//	POST   /me/calendars {name, url}   → the same, after reading the new feed once
//	POST   /me/calendars/{id}/refresh  → the same, after reading that feed again
//	DELETE /me/calendars/{id}
func (s *Server) calendarFeeds(w http.ResponseWriter, r *http.Request, a actor) error {
	feeds := s.calFeeds(a.user)
	id := r.PathValue("id")
	at := slices.IndexFunc(feeds, func(f calFeed) bool { return f.ID == id })
	switch {
	case r.Method == "GET":
	case r.Method == "POST" && id == "":
		var in struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		}
		if err := body(r, &in); err != nil {
			return err
		}
		name := strings.Join(strings.Fields(in.Name), " ")
		addr, ok := cleanFeedURL(in.URL)
		switch {
		case name == "" || len([]rune(name)) > 40:
			return &keyError{http.StatusBadRequest, "err.calendar_name", "name"}
		case !ok:
			return &keyError{http.StatusBadRequest, "err.calendar_url", "url"}
		case len(feeds) >= calMaxFeeds:
			return &keyError{http.StatusBadRequest, "err.calendar_many", ""}
		case slices.ContainsFunc(feeds, func(f calFeed) bool { return strings.EqualFold(f.Name, name) }):
			return &keyError{http.StatusBadRequest, "err.calendar_twice", "name"}
		}
		f := calFeed{ID: s.st.NewID(), Name: name, URL: addr}
		if err := s.st.PutUserState(a.user, calStateKey, append(feeds, f)); err != nil {
			return err
		}
		s.fetchFeed(r.Context(), a.user, f) // so that the answer says whether it works
	case at < 0:
		return fmt.Errorf("%w: calendar %q", core.ErrNotFound, id)
	case r.Method == "POST":
		s.fetchFeed(r.Context(), a.user, feeds[at])
	case r.Method == "DELETE":
		if err := s.st.PutUserState(a.user, calStateKey, slices.Delete(feeds, at, at+1)); err != nil {
			return err
		}
		s.cals.drop(a.user, id)
	}
	return reply(w, map[string]any{"feeds": s.calViews(a.user)})
}

// ---- the day ----

// dayEvent is an appointment of one day.
type dayEvent struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	AllDay   bool      `json:"all_day,omitempty"`
	Title    string    `json:"title"`
	Location string    `json:"location,omitempty"`
	Calendar string    `json:"calendar"` // the feed's name
	// Free: the calendar marks it as not blocking time.
	Free bool `json:"free,omitempty"`
	// Person is someone gtd knows whose name is in the title: the client
	// links to what there is to talk about with them.
	Person string `json:"person,omitempty"`
}

// appointments returns what the user's feeds hold in [from, to), in loc:
// all-day ones of a day first, then by start. stale says that a feed could
// not be read at the last attempt, or not yet at all.
func (s *Server) appointments(user string, from, to time.Time, loc *time.Location) (events []dayEvent, feeds int, stale bool) {
	events = []dayEvent{}
	for _, f := range s.calFeeds(user) {
		feeds++
		d := s.cals.get(user, f.ID)
		if d.err != "" || d.cal == nil {
			stale = true
		}
		if d.cal == nil {
			continue
		}
		for _, o := range d.cal.Occurrences(from, to, loc) {
			events = append(events, dayEvent{Start: o.Start.In(loc), End: o.End.In(loc), AllDay: o.AllDay, Title: o.Summary,
				Location: o.Location, Calendar: f.Name, Free: o.Transparent})
		}
	}
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		switch {
		case day(a.Start) != day(b.Start):
			return day(a.Start) < day(b.Start)
		case a.AllDay != b.AllDay:
			return a.AllDay // all day first, among what a day holds
		case !a.Start.Equal(b.Start):
			return a.Start.Before(b.Start)
		}
		return a.Title < b.Title
	})
	return events, feeds, stale
}

// knownPeople are the names gtd knows for a user: members of their spaces,
// the people those spaces list, and whoever an open action waits for or is
// to be raised with. Longest first, so that "Kim Lee" is found before "Kim".
func (s *Server) knownPeople(v *store.View, user string) []string {
	var names []string
	seen := map[string]bool{}
	add := func(list ...string) {
		for _, n := range list {
			if key := strings.ToLower(n); len([]rune(n)) >= 2 && n != user && !seen[key] {
				seen[key] = true
				names = append(names, n)
			}
		}
	}
	for _, sp := range v.Spaces() {
		if sp.Kind == core.SpaceShared {
			add(sp.Members...)
		}
		add(sp.People...)
	}
	for _, sp := range v.Spaces() {
		if st, err := v.State(sp.ID); err == nil {
			add(core.People(st, user)...)
		}
	}
	sort.SliceStable(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	return names
}

// mentions says whether a title names someone: the name as a whole word,
// upper and lower case alike. "Kim" is in "1:1 with Kim", not in "Kimono".
func mentions(title, name string) bool {
	t, n := []rune(strings.ToLower(title)), []rune(strings.ToLower(name))
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i := 0; i+len(n) <= len(t); i++ {
		if string(t[i:i+len(n)]) == string(n) && (i == 0 || !word(t[i-1])) && (i+len(n) == len(t) || !word(t[i+len(n)])) {
			return true
		}
	}
	return false
}

// zoneOf resolves the zone a question is asked in: the one named, else the
// one this user's browser named last, else UTC.
func (s *Server) zoneOf(user, name string) (*time.Location, error) {
	remember := name != ""
	if name == "" {
		s.st.GetUserState(user, "tz", &name)
	}
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil || strings.EqualFold(name, "local") {
		return nil, &keyError{http.StatusBadRequest, "err.calendar_tz", "tz"}
	}
	if remember {
		var old string
		if s.st.GetUserState(user, "tz", &old); old != name {
			s.st.PutUserState(user, "tz", name) // for questions asked without one (an assistant's)
		}
	}
	return loc, nil
}

// day is the fixed part of one day: its appointments, and tomorrow's in
// short. It is what the calendar says, in the order of the clock.
//
//	GET /day?date=YYYY-MM-DD&tz=Europe/Berlin
func (s *Server) day(w http.ResponseWriter, r *http.Request, a actor) error {
	q := r.URL.Query()
	loc, err := s.zoneOf(a.user, q.Get("tz"))
	if err != nil {
		return err
	}
	from := s.st.Now().In(loc)
	if d := q.Get("date"); d != "" {
		if from, err = time.ParseInLocation(time.DateOnly, d, loc); err != nil {
			return fmt.Errorf("%w: date %q (want YYYY-MM-DD)", core.ErrInvalid, d)
		}
	}
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc)
	next := from.AddDate(0, 0, 1)
	today, feeds, stale := s.appointments(a.user, from, next, loc)
	tomorrow, _, _ := s.appointments(a.user, next, next.AddDate(0, 0, 1), loc)
	// What ran over from today into tomorrow is today's.
	tomorrow = slices.DeleteFunc(tomorrow, func(e dayEvent) bool { return e.Start.Before(next) })
	if feeds > 0 {
		v, err := s.st.View(a.user)
		if err != nil {
			return err
		}
		people := s.knownPeople(v, a.user)
		for _, list := range [][]dayEvent{today, tomorrow} {
			for i := range list {
				if at := slices.IndexFunc(people, func(n string) bool { return mentions(list[i].Title, n) }); at >= 0 {
					list[i].Person = people[at]
				}
			}
		}
	}
	return reply(w, map[string]any{"date": from.Format(time.DateOnly), "tz": loc.String(), "from": from, "to": next,
		"feeds": feeds, "stale": stale, "events": today, "tomorrow": tomorrow})
}

// weekDay is one day of the two weeks the Calendar page shows: its
// appointments, and what of the user's own work carries that date.
type weekDay struct {
	Date   string     `json:"date"`
	Events []dayEvent `json:"events"`
	Due    []Brief    `json:"due"`    // open actions and projects due that day
	Target []Brief    `json:"target"` // … and those with their target that day
}

// weeks answers the Calendar page: the current week and the next, Monday to
// Sunday, in the user's time zone. It is a look at what is fixed, read from
// the calendars and from the dates on the user's items; nothing in it can be
// changed here.
//
//	GET /weeks?tz=<zone> → {tz, today, feeds, stale, days: [14 × weekDay]}
func (s *Server) weeks(w http.ResponseWriter, r *http.Request, a actor) error {
	loc, err := s.zoneOf(a.user, r.URL.Query().Get("tz"))
	if err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	now := s.st.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	// The user's dated work, by day.
	due, target := map[string][]Brief{}, map[string][]Brief{}
	first, last := monday.Format(time.DateOnly), monday.AddDate(0, 0, 13).Format(time.DateOnly)
	day := s.today()
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		st.Each(func(it *core.Item) {
			if it.Kind != core.KindAction && it.Kind != core.KindProject || finished(it.State) {
				return
			}
			if it.Kind == core.KindAction && it.Owner != "" && it.Owner != a.user {
				return // someone else's action in a shared space
			}
			if it.Due >= first && it.Due <= last {
				due[it.Due] = append(due[it.Due], brief(st, it, day, nil))
			}
			if it.Target >= first && it.Target <= last {
				target[it.Target] = append(target[it.Target], brief(st, it, day, nil))
			}
		})
	}
	people := s.knownPeople(v, a.user)
	days := make([]weekDay, 14)
	feeds, stale := 0, false
	for i := range days {
		from := monday.AddDate(0, 0, i)
		date := from.Format(time.DateOnly)
		events, n, old := s.appointments(a.user, from, from.AddDate(0, 0, 1), loc)
		feeds, stale = n, stale || old
		for j := range events {
			if at := slices.IndexFunc(people, func(name string) bool { return mentions(events[j].Title, name) }); at >= 0 {
				events[j].Person = people[at]
			}
		}
		if events == nil {
			events = []dayEvent{}
		}
		days[i] = weekDay{Date: date, Events: events, Due: due[date], Target: target[date]}
		for _, l := range []*[]Brief{&days[i].Due, &days[i].Target} {
			if *l == nil {
				*l = []Brief{}
			}
			sort.Slice(*l, func(x, y int) bool { return (*l)[x].Title < (*l)[y].Title })
		}
	}
	return reply(w, map[string]any{"tz": loc.String(), "today": today.Format(time.DateOnly), "feeds": feeds, "stale": stale, "days": days})
}
