package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// peopleFile is a calendar that lists who takes part, as a work calendar
// does: a repeating 1:1, a crowd, a call of four, and one without a list.
func peopleFile() string {
	var crowd strings.Builder
	for i := 0; i < 13; i++ {
		fmt.Fprintf(&crowd, "ATTENDEE;CN=Person %d:mailto:p%d@example.org\r\n", i, i)
	}
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\nUID:weekly\r\nSUMMARY:Weekly 1:1\r\nDTSTART:20261124T090000Z\r\nDTEND:20261124T093000Z\r\nRRULE:FREQ=WEEKLY;COUNT=4\r\n" +
		"ORGANIZER;CN=Robin Example:mailto:robin@example.org\r\nATTENDEE;CN=M. B.:mailto:megan.brown@example.org\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:hands\r\nSUMMARY:All hands\r\nDTSTART:20261124T100000Z\r\nDTEND:20261124T110000Z\r\n" +
		"ORGANIZER:mailto:boss@example.org\r\nATTENDEE:mailto:robin@example.org\r\nATTENDEE:mailto:megan.brown@example.org\r\nATTENDEE:mailto:mark.black@example.org\r\n" + crowd.String() + "END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:budget\r\nSUMMARY:Budget round\r\nDTSTART:20261124T120000Z\r\nDTEND:20261124T130000Z\r\n" +
		"ATTENDEE:mailto:robin@example.org\r\nATTENDEE;CN=Gary:mailto:gary.east@example.org\r\nATTENDEE:mailto:x@example.org\r\nATTENDEE:mailto:y@example.org\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:lunch\r\nSUMMARY:Lunch with Kim\r\nDTSTART:20261124T140000Z\r\nDTEND:20261124T150000Z\r\nEND:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
}

// tokenCall sends a request that carries an API token and returns the status.
func tokenCall(t *testing.T, s *site, token, method, path string) int {
	t.Helper()
	req, _ := http.NewRequest(method, s.url+path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

type apptRes struct {
	Title string
	Cal   string
	UID   string
	At    int64
	Who   []struct {
		Name, Initials string
		Agenda         int
	}
	Others       int
	Small        bool
	Listed       bool
	Repeats      bool
	Project      string
	ProjectTitle string `json:"project_title"`
	Tagged       string
	Named        bool
	Prep, Notes  string
	Start        time.Time
}

func (e apptRes) who() string {
	var out []string
	for _, c := range e.Who {
		s := c.Initials + "=" + c.Name
		if c.Agenda > 0 {
			s += fmt.Sprintf("(%d)", c.Agenda)
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

// TestAppointmentsAndPeople: participants of an appointment become the
// user's people through pinned addresses; small calls say how much there is
// to raise; what the user says by hand wins; a project link is the user's
// own and gives a place to prepare and to take notes.
func TestAppointmentsAndPeople(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin, dana := s.login("robin"), s.login("dana")
	robin.ok("PUT", "/api/v1/spaces/robin/people", map[string]any{"people": []string{"Megan Brown", "Mark Black", "Gary", "Kim"}}, nil)
	robin.create("robin", map[string]any{"kind": "action", "title": "Ask Megan about the budget", "context": "agenda:Megan Brown"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Show Megan the draft", "context": "agenda:Megan Brown"})
	var feeds struct {
		Feeds []struct {
			ID     string
			People int
			Events int
		}
		Mine    []string
		Suggest string
	}
	if code, body := sendFile(t, robin, "/api/v1/me/calendars", "work.ics", peopleFile(), map[string]string{"name": "Work"}, &feeds); code != 200 {
		t.Fatalf("upload: %d %s", code, body)
	}
	cal := feeds.Feeds[0].ID
	// The calendar says on how many appointments it lists people, and whose address is on most of them.
	if feeds.Feeds[0].People != 3 || feeds.Suggest != "robin@example.org" || len(feeds.Mine) != 0 {
		t.Errorf("the feed: %+v", feeds)
	}
	day := func(c *client) map[string]apptRes {
		var d struct{ Events []apptRes }
		c.ok("GET", "/api/v1/day?tz=UTC", nil, &d)
		m := map[string]apptRes{}
		for _, e := range d.Events {
			m[e.UID] = e
		}
		return m
	}
	// Nothing said yet: nobody is known by address; the user is counted like anyone; the title names Kim.
	d := day(robin)
	if e := d["weekly"]; e.who() != "" || e.Others != 2 || !e.Small || !e.Listed || !e.Repeats {
		t.Errorf("before anything is pinned: %+v", e)
	}
	if e := d["lunch"]; e.who() != "Ki=Kim" || e.Others != 0 || !e.Small || e.Listed {
		t.Errorf("by the title: %+v", e)
	}

	// The user's own address, and addresses pinned to people.
	robin.ok("PUT", "/api/v1/me/mails", map[string]any{"mails": []string{" Robin@Example.org "}}, &feeds)
	if len(feeds.Mine) != 1 || feeds.Mine[0] != "robin@example.org" || feeds.Suggest != "" {
		t.Errorf("my addresses: %+v", feeds)
	}
	for _, bad := range [][]string{{"not an address"}, {"a@b"}, {"1@x.org", "2@x.org", "3@x.org", "4@x.org", "5@x.org", "6@x.org", "7@x.org", "8@x.org", "9@x.org", "10@x.org", "11@x.org"}} {
		if code, body := robin.do("PUT", "/api/v1/people/Gary/mails", map[string]any{"mails": bad}, nil); code != 400 || !strings.Contains(body, "err.person_mail") {
			t.Errorf("pinning %v: %d %s", bad, code, body)
		}
	}
	robin.ok("PUT", "/api/v1/people/Megan%20Brown/mails", map[string]any{"mails": []string{"megan.brown@example.org"}}, nil)
	robin.ok("PUT", "/api/v1/people/Mark%20Black/mails", map[string]any{"mails": []string{"mark.black@example.org"}}, nil)
	robin.ok("PUT", "/api/v1/people/Gary/mails", map[string]any{"mails": []string{"Gary.East@example.org"}}, nil)
	d = day(robin)
	if e := d["weekly"]; e.who() != "MB=Megan Brown(2)" || e.Others != 0 || !e.Small {
		t.Errorf("the 1:1: %s, %+v", e.who(), e)
	}
	// A crowd: initials that would clash get a third letter; no agenda counts; not small.
	if e := d["hands"]; e.who() != "MBr=Megan Brown,MBl=Mark Black" || e.Others != 14 || e.Small {
		t.Errorf("the crowd: %s others %d small %v", e.who(), e.Others, e.Small)
	}
	if e := d["budget"]; e.who() != "Ga=Gary" || e.Others != 2 || !e.Small {
		t.Errorf("a call of four: %s others %d small %v", e.who(), e.Others, e.Small)
	}
	// Another user has neither the calendar nor the pins.
	if other := day(dana); len(other) != 0 {
		t.Errorf("another user's day: %+v", other)
	}
	var danaPerson struct{ Mails []string }
	dana.ok("GET", "/api/v1/people/Gary", nil, &danaPerson)
	if len(danaPerson.Mails) != 0 {
		t.Errorf("another user sees the pinned addresses: %+v", danaPerson)
	}

	// The person's page: pinned addresses, and the small calls ahead (not the crowd).
	var person struct {
		Mails, Offer []string
		IsContact    string `json:"is_contact"`
		Card         *cardRes
		Calls        []apptRes
	}
	robin.ok("GET", "/api/v1/people/megan%20brown", nil, &person)
	if len(person.Mails) != 1 || len(person.Calls) != 2 || person.Calls[0].UID != "weekly" || person.Calls[1].UID != "weekly" {
		t.Errorf("Megan's page: mails %v, %d calls", person.Mails, len(person.Calls))
	}
	// Saying which contact a person is brings the card and offers its addresses.
	sendFile(t, robin, "/api/v1/me/contacts", "c.vcf", "BEGIN:VCARD\nFN:Gerald East\nTEL:+49 30 0000 0007\nEMAIL:gary.east@example.org\nEMAIL:g.east@home.example.org\nEND:VCARD\n", nil, nil)
	if code, body := robin.do("PUT", "/api/v1/people/Gary/contact", map[string]any{"contact": "Nobody Known"}, nil); code != 400 || !strings.Contains(body, "err.person_contact") {
		t.Errorf("a contact that is not there: %d %s", code, body)
	}
	person.Card = nil
	robin.ok("PUT", "/api/v1/people/Gary/contact", map[string]any{"contact": "gerald east"}, &person)
	if person.Card == nil || person.Card.Name != "Gerald East" || person.IsContact != "gerald east" || len(person.Offer) != 1 || person.Offer[0] != "g.east@home.example.org" || len(person.Mails) != 1 {
		t.Errorf("Gary is Gerald: %+v", person)
	}

	// By hand: for one occurrence, for the series; it wins over the list.
	ref := func(e apptRes) map[string]any { return map[string]any{"cal": e.Cal, "uid": e.UID, "at": e.At} }
	tag := func(e apptRes, scope string, people any, project string) (int, string, apptRes) {
		in := ref(e)
		in["scope"], in["people"], in["project"] = scope, people, project
		var out apptRes
		code, body := robin.do("PUT", "/api/v1/appointments/tag", in, &out)
		return code, body, out
	}
	if code, body, _ := tag(apptRes{Cal: cal, UID: "nope", At: 1}, "one", nil, ""); code != 404 {
		t.Errorf("tagging what is not there: %d %s", code, body)
	}
	if code, body, _ := tag(d["budget"], "always", nil, ""); code != 400 {
		t.Errorf("an unknown scope: %d %s", code, body)
	}
	_, _, e := tag(d["budget"], "one", []string{" kim ", "Someone New", "KIM"}, "")
	if e.who() != "Ki=Kim,SN=Someone New" || e.Others != 1 || e.Tagged != "one" || !e.Named {
		t.Errorf("named by hand: %s others %d %+v", e.who(), e.Others, e)
	}
	project := robin.create("net", map[string]any{"kind": "project", "title": "Move the office"})
	_, _, e = tag(d["weekly"], "series", nil, project)
	if e.Project != project || e.ProjectTitle != "Move the office" || e.Tagged != "series" || e.Named || e.who() != "MB=Megan Brown(2)" {
		t.Errorf("linked to a project: %+v", e)
	}
	if code, body, _ := tag(d["weekly"], "series", nil, "no-such-project"); code != 404 {
		t.Errorf("a project that is not there: %d %s", code, body)
	}
	foreign := dana.create("dana", map[string]any{"kind": "project", "title": "Dana's own"})
	if code, body, _ := tag(d["weekly"], "series", nil, foreign); code != 404 {
		t.Errorf("another user's project: %d %s", code, body)
	}
	// The series' link holds next week too; one occurrence can differ.
	var w struct {
		Days []struct {
			Date   string
			Events []apptRes
		}
	}
	robin.ok("GET", "/api/v1/weeks?tz=UTC", nil, &w)
	linked := 0
	var next apptRes
	for _, dd := range w.Days {
		for _, x := range dd.Events {
			if x.UID == "weekly" && x.Project == project {
				linked++
				if dd.Date == "2026-12-01" {
					next = x
				}
			}
		}
	}
	if linked != 2 || next.UID == "" {
		t.Fatalf("the series in the two weeks: %d linked", linked)
	}
	if _, _, e := tag(next, "one", []string{}, ""); e.Tagged != "one" || e.Project != "" || !e.Named || e.who() != "" {
		t.Errorf("one occurrence said to be with nobody and no project: %+v", e)
	}
	if e := day(robin)["weekly"]; e.Project != project {
		t.Errorf("the others of the series keep theirs: %+v", e)
	}

	// The plan page lists them, for the one who linked them only.
	var plan struct{ Appointments []apptRes }
	robin.ok("GET", "/api/v1/plan/"+project, nil, &plan)
	if len(plan.Appointments) != 1 || plan.Appointments[0].UID != "weekly" || plan.Appointments[0].Start.Day() != 24 {
		t.Errorf("the plan's appointments: %+v", plan.Appointments)
	}
	plan.Appointments = nil
	dana.ok("GET", "/api/v1/plan/"+project, nil, &plan)
	if len(plan.Appointments) != 0 {
		t.Errorf("another member sees the link: %+v", plan.Appointments)
	}

	// Prepare and Notes: made once, by the user's own ops, and opened after.
	var made struct {
		ID   string
		Made bool
	}
	// Without a project the preparation is the user's own, in their space;
	// and an action or note they have already can be tied to it instead.
	robin.ok("POST", "/api/v1/appointments/prepare", ref(d["budget"]), &made)
	var own ItemView
	robin.ok("GET", "/api/v1/items/"+made.ID, nil, &own)
	if !made.Made || own.Space != "robin" || own.Project != "" || own.Kind != core.KindAction || own.Target == "" {
		t.Errorf("preparing what has no project: %+v", own.Item)
	}
	var brief struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "Budget briefing"}, &brief)
	if code, _ := robin.do("POST", "/api/v1/appointments/attach", map[string]any{"cal": d["budget"].Cal, "uid": d["budget"].UID, "at": d["budget"].At, "item": brief.ID}, nil); code != 400 {
		t.Errorf("a capture was tied to an appointment: %d", code)
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": brief.ID, "base_rev": 1,
		"changes": []map[string]any{{"field": "kind", "new": "note"}, {"field": "state", "new": "unsorted"}}}}}, nil)
	robin.ok("POST", "/api/v1/appointments/attach", map[string]any{"cal": d["budget"].Cal, "uid": d["budget"].UID, "at": d["budget"].At, "item": brief.ID}, nil)
	if e := day(robin)["budget"]; e.Notes != brief.ID || e.Prep != made.ID {
		t.Errorf("the appointment with a tied note: %+v", e)
	}
	robin.ok("POST", "/api/v1/appointments/attach", map[string]any{"cal": d["budget"].Cal, "uid": d["budget"].UID, "at": d["budget"].At, "item": "", "as": "notes"}, nil)
	if e := day(robin)["budget"]; e.Notes != "" || e.Prep != made.ID {
		t.Errorf("after the note was taken off: %+v", e)
	}
	weekly := day(robin)["weekly"]
	robin.ok("POST", "/api/v1/appointments/prepare", ref(weekly), &made)
	prep := made.ID
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+prep, nil, &iv)
	if !made.Made || iv.Kind != core.KindAction || iv.State != core.StNext || iv.Title != "Prepare: Weekly 1:1" || iv.Project != project || iv.Space != "net" ||
		iv.Owner != "robin" || iv.Target != "2026-11-24" || iv.Context != "" || iv.UpdatedBy != "robin" {
		t.Errorf("the preparation: %+v", iv.Item)
	}
	robin.ok("POST", "/api/v1/appointments/prepare", ref(weekly), &made)
	if made.Made || made.ID != prep {
		t.Errorf("preparing twice: %+v", made)
	}
	robin.ok("POST", "/api/v1/appointments/notes", ref(weekly), &made)
	notes := made.ID
	robin.ok("GET", "/api/v1/items/"+notes, nil, &iv)
	if !made.Made || iv.Kind != core.KindNote || iv.State != core.StFiled || iv.Title != "Weekly 1:1, 2026-11-24" || iv.Project != project || len(iv.DerivedFrom) != 0 {
		t.Errorf("the notes: %+v", iv.Item)
	}
	robin.ok("POST", "/api/v1/appointments/notes", ref(weekly), &made)
	if made.Made || made.ID != notes {
		t.Errorf("notes twice: %+v", made)
	}
	if e := day(robin)["weekly"]; e.Prep != prep || e.Notes != notes {
		t.Errorf("the appointment does not remember what was made: %+v", e)
	}
	// Trashed, it is made anew.
	robin.ok("GET", "/api/v1/items/"+prep, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "net", "ops": []map[string]any{{"type": "transition", "item": prep, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "trashed"}}}}}, nil)
	robin.ok("POST", "/api/v1/appointments/prepare", ref(weekly), &made)
	if !made.Made || made.ID == prep {
		t.Errorf("after the preparation was trashed: %+v", made)
	}

	// An assistant gets names, counts and the project, and no address.
	m := s.mcp("robin", store.ScopeMCP)
	_, text, failed, _ := m.call("list_events", map[string]any{"from": "2026-11-24", "tz": "UTC"})
	if failed || !strings.Contains(text, `"people":["Megan Brown"]`) || !strings.Contains(text, `"small_call":true`) || !strings.Contains(text, `"project":"Move the office"`) ||
		!strings.Contains(text, `"others":14`) || strings.Contains(text, "@") {
		t.Errorf("list_events: %s", text)
	}

	// Replacing the file keeps what was said where the UID is still there.
	replaced := strings.Replace(peopleFile(), "SUMMARY:Weekly 1:1", "SUMMARY:Weekly one to one", 1)
	replaced = strings.Replace(replaced, "UID:budget", "UID:budget-new", 1)
	if code, body := sendFile(t, robin, "/api/v1/me/calendars/"+cal+"/refresh", "work2.ics", replaced, nil, nil); code != 200 {
		t.Fatalf("replacing: %d %s", code, body)
	}
	d = day(robin)
	if e := d["weekly"]; e.Title != "Weekly one to one" || e.Project != project || e.Notes != notes {
		t.Errorf("after replacing the file: %+v", e)
	}
	if e := d["budget-new"]; e.Tagged != "" || e.who() != "Ga=Gary" {
		t.Errorf("an appointment with a new UID carries an old tag: %+v", e)
	}
	// Forgetting what was said; and removing the calendar forgets it all.
	if _, _, e := tag(d["weekly"], "series", nil, ""); e.Tagged != "" || e.Project != "" {
		t.Errorf("after forgetting: %+v", e)
	}
	tag(d["weekly"], "series", nil, project)
	robin.ok("DELETE", "/api/v1/me/calendars/"+cal, nil, nil)
	if tags := s.srv.calTags("robin"); len(tags.Tags) != 0 || len(tags.Made) != 0 {
		t.Errorf("tags of a removed calendar are kept: %+v", tags)
	}
	// A token gets none of these routes.
	plain, _, err := s.st.AddToken("robin", "phone", "", []string{store.ScopeCapture, store.ScopeMCP})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"PUT", "/api/v1/appointments/tag"}, {"POST", "/api/v1/appointments/prepare"}, {"POST", "/api/v1/appointments/notes"},
		{"PUT", "/api/v1/people/Gary/mails"}, {"PUT", "/api/v1/people/Gary/contact"}, {"PUT", "/api/v1/me/mails"}} {
		if code := tokenCall(t, s, plain, c[0], c[1]); code != 403 {
			t.Errorf("%s %s with a token: %d", c[0], c[1], code)
		}
	}
}

// TestAppointmentInAnArea: what is no project can belong to an area: the
// link shows it, Prepare and Notes are made in the area, and the area's
// page lists the appointment.
func TestAppointmentInAnArea(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	feed := newFeedServer(t, testFeed)
	s.srv.calHTTP = feed.Client()
	robin := s.login("robin")
	robin.ok("POST", "/api/v1/me/calendars", map[string]string{"name": "Home", "url": feed.URL + feedPath}, nil)
	s.srv.FetchCalendars(context.Background())
	area := robin.create("robin", map[string]any{"kind": "area", "title": "House"})
	var day struct{ Events []apptRes }
	robin.ok("GET", "/api/v1/day?tz=Europe/Berlin", nil, &day)
	var drum apptRes
	for _, e := range day.Events {
		if e.Title == "Drum lesson" {
			drum = e
		}
	}
	if drum.UID == "" {
		t.Fatalf("no drum lesson today: %+v", day.Events)
	}
	ref := map[string]any{"cal": drum.Cal, "uid": drum.UID, "at": drum.At}
	in := map[string]any{"cal": drum.Cal, "uid": drum.UID, "at": drum.At, "scope": "one", "people": nil, "project": area}
	var out struct {
		Project string
		InArea  bool `json:"in_area"`
		Title   string
	}
	var tagged struct {
		Project      string
		ProjectTitle string `json:"project_title"`
		InArea       bool   `json:"in_area"`
	}
	robin.ok("PUT", "/api/v1/appointments/tag", in, &tagged)
	if tagged.Project != area || tagged.ProjectTitle != "House" || !tagged.InArea {
		t.Fatalf("linked to an area: %+v", tagged)
	}
	_ = out
	var made struct {
		ID   string
		Made bool
	}
	robin.ok("POST", "/api/v1/appointments/prepare", ref, &made)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+made.ID, nil, &iv)
	if iv.Kind != core.KindAction || iv.Area != area || iv.Project != "" || iv.Target != "2026-11-24" {
		t.Errorf("the preparation in the area: %+v", iv.Item)
	}
	robin.ok("POST", "/api/v1/appointments/notes", ref, &made)
	robin.ok("GET", "/api/v1/items/"+made.ID, nil, &iv)
	if iv.Kind != core.KindNote || iv.Area != area || iv.Project != "" || iv.State != core.StFiled {
		t.Errorf("the notes in the area: %+v", iv.Item)
	}
	var av struct {
		Appointments []struct{ Title string }
	}
	robin.ok("GET", "/api/v1/items/"+area, nil, &av)
	if len(av.Appointments) != 1 || av.Appointments[0].Title != "Drum lesson" {
		t.Errorf("the area's appointments: %+v", av.Appointments)
	}
	// An action is neither: it cannot be what an appointment belongs to.
	in["project"] = robin.create("robin", map[string]any{"kind": "action", "title": "Not a home for it"})
	if code, _ := robin.do("PUT", "/api/v1/appointments/tag", in, nil); code != 404 {
		t.Errorf("linking to an action: %d", code)
	}
}
