package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// sendFile posts a form with a file part (and other fields) as the client
// does, and decodes a JSON answer.
func sendFile(t *testing.T, c *client, path, name, content string, fields map[string]string, out any) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if name != "" {
		part, _ := mw.CreateFormFile("file", name)
		io.WriteString(part, content)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", c.s.url+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil && res.StatusCode == 200 {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("POST %s: %v in %s", path, err, data)
		}
	}
	return res.StatusCode, string(data)
}

const testContacts = "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Kim Lee\r\nORG:Example Works\r\nBDAY:1985-11-24\r\nREV:2009-03-01T12:00:00Z\r\n" +
	"TEL;TYPE=CELL:+49 30 0000 0001\r\nTEL;TYPE=WORK:(030) 0000-0002\r\nTEL;TYPE=WORK,FAX:030 0000-0009\r\nEMAIL:kim.lee@example.org\r\n" +
	"URL:https://example.org/kim\r\nNOTE:secret note about Kim\r\nADR:;;1 Example Street;Town;;00000;Nowhere\r\nEND:VCARD\r\n" +
	"BEGIN:VCARD\r\nVERSION:3.0\r\nN:;;;;\r\nORG:Firewood Example Ltd.\r\nTEL:+49 30 0000 0005\r\nURL:www.firewood.example.org/order\r\n" +
	"URL:javascript:alert(1)\r\nURL:ftp://files.example.org\r\nEND:VCARD\r\n" +
	"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Dana Roe\r\nBDAY:--0229\r\nEND:VCARD\r\n" +
	"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Alex One\r\nBDAY:2000-02-29\r\nEND:VCARD\r\n" +
	"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Alex Two\r\nEMAIL:alex.two@example.org\r\nEND:VCARD\r\n"

type cardRes struct {
	Name, Org, Birthday string
	Changed             string
	Links               []struct{ Kind, Label, Note, Href string }
}

// TestContacts: a contact file is imported for one user, replaced by the
// next upload, and shows as a card with links the server built where a
// name means a contact.
func TestContacts(t *testing.T) {
	s := newSite(t)
	robin, dana := s.login("robin"), s.login("dana")
	type info struct {
		Count, Birthdays int
		Cut              bool
		Imported         *time.Time
	}
	var in info
	robin.ok("GET", "/api/v1/me/contacts", nil, &in)
	if in.Count != 0 || in.Imported != nil {
		t.Errorf("before any import: %+v", in)
	}
	// What is not a contact file, or too much of one, is refused in plain words.
	if code, body := sendFile(t, robin, "/api/v1/me/contacts", "x.vcf", "hello there", nil, nil); code != 400 || !strings.Contains(body, "err.contacts_file") {
		t.Errorf("not a contact file: %d %s", code, body)
	}
	if code, body := sendFile(t, robin, "/api/v1/me/contacts", "x.vcf", "BEGIN:VCARD\nFN:A\nNOTE:"+strings.Repeat("x", maxContactsFile)+"\nEND:VCARD\n", nil, nil); code != 400 || !strings.Contains(body, "err.contacts_big") {
		t.Errorf("too big: %d %.100s", code, body)
	}
	if code, body := sendFile(t, robin, "/api/v1/me/contacts", "all.vcf", testContacts, nil, &in); code != 200 || in.Count != 5 || in.Birthdays != 3 || in.Imported == nil {
		t.Fatalf("import: %d %s %+v", code, body, in)
	}
	var me struct{ Contacts int }
	robin.ok("GET", "/api/v1/me", nil, &me)
	if me.Contacts != 5 {
		t.Errorf("/me counts %d contacts", me.Contacts)
	}
	// They are this user's alone.
	dana.ok("GET", "/api/v1/me/contacts", nil, &in)
	if in.Count != 0 {
		t.Errorf("another user's contacts: %+v", in)
	}
	if code, body := dana.do("GET", "/api/v1/contacts?q=kim", nil, nil); code != 200 || strings.Contains(body, "Kim") {
		t.Errorf("another user's lookup: %d %s", code, body)
	}

	// Lookup: by a piece of the name or the organisation, names only.
	var hits []struct{ Name, Org string }
	robin.ok("GET", "/api/v1/contacts?q=fire", nil, &hits)
	if len(hits) != 1 || hits[0].Name != "Firewood Example Ltd." {
		t.Errorf("lookup by name: %+v", hits)
	}
	robin.ok("GET", "/api/v1/contacts?q=works", nil, &hits)
	if len(hits) != 1 || hits[0].Name != "Kim Lee" || hits[0].Org != "Example Works" {
		t.Errorf("lookup by organisation: %+v", hits)
	}
	if code, body := robin.do("GET", "/api/v1/contacts?q=0000", nil, nil); code != 200 || body != "[]\n" {
		t.Errorf("lookup must not search numbers: %d %s", code, body)
	}
	if code, body := robin.do("GET", "/api/v1/contacts?q=", nil, nil); code != 200 || body != "[]\n" {
		t.Errorf("an empty lookup: %d %s", code, body)
	}

	// A person's page carries the card, with the links built here.
	var person struct{ Card *cardRes }
	robin.ok("GET", "/api/v1/people/kim%20lee", nil, &person)
	if person.Card == nil || person.Card.Name != "Kim Lee" || person.Card.Org != "Example Works" || person.Card.Birthday != "1985-11-24" || person.Card.Changed != "2009-03" {
		t.Fatalf("the person's card: %+v", person.Card)
	}
	if l := person.Card.Links; len(l) < 3 || l[0].Note != "cell" || l[1].Note != "work" || l[2].Note != "fax" {
		t.Errorf("the numbers' order: %+v", l)
	}
	got := map[string]string{}
	for _, l := range person.Card.Links {
		got[l.Kind+" "+l.Label+" "+l.Note] = l.Href
	}
	want := map[string]string{
		"phone +49 30 0000 0001 cell":     "tel:+493000000001",
		"phone (030) 0000-0002 work":      "tel:03000000002",
		"phone 030 0000-0009 fax":         "tel:03000000009",
		"mail kim.lee@example.org ":       "mailto:kim.lee@example.org",
		"teams_call kim.lee@example.org ": "https://teams.microsoft.com/l/call/0/0?users=kim.lee%40example.org",
		"teams_chat kim.lee@example.org ": "https://teams.microsoft.com/l/chat/0/0?users=kim.lee%40example.org",
		"site example.org ":               "https://example.org/kim",
	}
	if len(got) != len(want) {
		t.Errorf("links: %v", got)
	}
	for k, href := range want {
		if got[k] != href {
			t.Errorf("link %q: got %q, want %q", k, got[k], href)
		}
	}
	// A first name finds the only contact that has it; two are no match.
	robin.ok("GET", "/api/v1/people/Kim", nil, &person)
	if person.Card == nil || person.Card.Name != "Kim Lee" {
		t.Errorf("by first name: %+v", person.Card)
	}
	person.Card = nil
	robin.ok("GET", "/api/v1/people/Alex", nil, &person)
	if person.Card != nil {
		t.Errorf("an ambiguous first name got a card: %+v", person.Card)
	}
	person.Card = nil
	dana.ok("GET", "/api/v1/people/Kim%20Lee", nil, &person)
	if person.Card != nil {
		t.Errorf("another user got the card: %+v", person.Card)
	}
	// A company's card: only web addresses become links.
	robin.ok("GET", "/api/v1/people/Firewood%20Example%20Ltd.", nil, &person)
	var sites []string
	for _, l := range person.Card.Links {
		if l.Kind == "site" {
			sites = append(sites, l.Label+" "+l.Href)
		}
		if strings.Contains(l.Href, "javascript") || strings.Contains(l.Href, "ftp:") {
			t.Errorf("a link that is not a web address: %+v", l)
		}
	}
	if len(sites) != 1 || sites[0] != "firewood.example.org https://www.firewood.example.org/order" {
		t.Errorf("the company's websites: %v", sites)
	}

	// An action names a contact: its page has the card, for the one who has that contact.
	action := robin.create("net", map[string]any{"kind": "action", "title": "Order firewood", "owner": "robin", "contact": "Firewood Example Ltd."})
	type view struct {
		Contact     string
		ContactCard *cardRes `json:"contact_card"`
	}
	var iv view
	robin.ok("GET", "/api/v1/items/"+action, nil, &iv)
	if iv.Contact != "Firewood Example Ltd." || iv.ContactCard == nil || len(iv.ContactCard.Links) != 2 || iv.ContactCard.Links[0].Href != "tel:+493000000005" {
		t.Errorf("the action's card: %+v", iv)
	}
	iv = view{}
	dana.ok("GET", "/api/v1/items/"+action, nil, &iv)
	if iv.Contact != "Firewood Example Ltd." || iv.ContactCard != nil {
		t.Errorf("another member sees the name, not the card: %+v", iv)
	}
	// Without a contact of its own, whom it waits for or is raised with.
	waiting := robin.create("robin", map[string]any{"kind": "action", "title": "Get the quote", "state": "waiting", "waiting_on": "Kim"})
	iv = view{}
	robin.ok("GET", "/api/v1/items/"+waiting, nil, &iv)
	if iv.ContactCard == nil || iv.ContactCard.Name != "Kim Lee" {
		t.Errorf("the card of whom it waits for: %+v", iv)
	}
	// Only an action has a contact, and it is a name on one line.
	for _, bad := range []map[string]any{{"kind": "note", "title": "x", "contact": "Kim Lee"}, {"kind": "action", "title": "x", "contact": "two\nlines"}, {"kind": "action", "title": "x", "contact": strings.Repeat("n", 201)}} {
		if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create", "payload": bad}}}, nil); code == 200 {
			t.Errorf("accepted %v: %s", bad, body)
		}
	}

	// A new file replaces the list; removing clears it.
	sendFile(t, robin, "/api/v1/me/contacts", "new.vcf", "BEGIN:VCARD\nFN:Only One\nEND:VCARD\n", nil, &in)
	if in.Count != 1 || in.Birthdays != 0 {
		t.Errorf("after the replacing upload: %+v", in)
	}
	iv = view{}
	robin.ok("GET", "/api/v1/items/"+action, nil, &iv)
	if iv.ContactCard != nil {
		t.Errorf("the card of a contact that is gone: %+v", iv.ContactCard)
	}
	// The same file as the plain body works too.
	req, _ := http.NewRequest("POST", s.url+"/api/v1/me/contacts", strings.NewReader(testContacts))
	req.Header.Set("Content-Type", "text/vcard")
	res, err := robin.http.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("a plain body: %v %v", err, res.StatusCode)
	}
	res.Body.Close()
	robin.ok("DELETE", "/api/v1/me/contacts", nil, &in)
	if in.Count != 0 {
		t.Errorf("after removing: %+v", in)
	}
	// A token gets nowhere near them.
	plain, _, err := s.st.AddToken("robin", "phone", "", []string{store.ScopeCapture, store.ScopeMCP})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"GET", "/api/v1/me/contacts"}, {"POST", "/api/v1/me/contacts"}, {"DELETE", "/api/v1/me/contacts"}, {"GET", "/api/v1/contacts?q=k"}} {
		req, _ := http.NewRequest(c[0], s.url+c[1], strings.NewReader(testContacts))
		req.Header.Set("Authorization", "Bearer "+plain)
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 403 {
			t.Errorf("%s %s with a token: %v %v", c[0], c[1], err, res.StatusCode)
		}
		res.Body.Close()
	}
}

// TestBirthdays: contacts' birthdays are all-day entries of their day, in
// the viewer's zone, every year, also without any calendar; an assistant
// gets them and nothing else of a contact.
func TestBirthdays(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 23, 30, 0, 0, time.UTC) // already the 24th in Berlin and Tokyo
	s.st.Now = func() time.Time { return now }
	robin, dana := s.login("robin"), s.login("dana")
	sendFile(t, robin, "/api/v1/me/contacts", "all.vcf", testContacts, nil, nil)
	type event struct {
		Start, End time.Time
		AllDay     bool `json:"all_day"`
		Title      string
		Calendar   string
		Person     string
		Birthday   bool
		Age        int
	}
	var day struct {
		Date     string
		Feeds    int
		Events   []event
		Tomorrow []event
	}
	get := func(c *client, query string) {
		day.Events, day.Tomorrow = nil, nil
		c.ok("GET", "/api/v1/day"+query, nil, &day)
	}
	get(robin, "?tz=Europe/Berlin")
	if day.Date != "2026-11-24" || day.Feeds != 0 || len(day.Events) != 1 {
		t.Fatalf("the 24th in Berlin: %+v", day)
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	if e := day.Events[0]; !e.Birthday || !e.AllDay || e.Title != "Kim Lee" || e.Person != "Kim Lee" || e.Age != 41 ||
		!e.Start.Equal(time.Date(2026, 11, 24, 0, 0, 0, 0, berlin)) || !e.End.Equal(time.Date(2026, 11, 25, 0, 0, 0, 0, berlin)) {
		t.Errorf("the birthday: %+v", e)
	}
	// In London it is still the 23rd: the birthday is tomorrow's.
	get(robin, "?tz=Europe/London")
	if day.Date != "2026-11-23" || len(day.Events) != 0 || len(day.Tomorrow) != 1 || day.Tomorrow[0].Title != "Kim Lee" {
		t.Errorf("the 23rd in London: %+v", day)
	}
	get(dana, "?tz=Europe/Berlin")
	if len(day.Events) != 0 {
		t.Errorf("another user's day has the birthday: %+v", day.Events)
	}
	// 29 February: on the 28th in a year without one, on the 29th in a leap year.
	names := func() string {
		var out []string
		for _, e := range day.Events {
			out = append(out, e.Title)
			if e.Title == "Dana Roe" && e.Age != 0 {
				t.Errorf("an age without a year: %+v", e)
			}
		}
		return strings.Join(out, ",")
	}
	for date, want := range map[string]string{"2027-02-28": "Alex One,Dana Roe", "2027-03-01": "", "2028-02-28": "", "2028-02-29": "Alex One,Dana Roe"} {
		get(robin, "?tz=Europe/Berlin&date="+date)
		if got := names(); got != want {
			t.Errorf("%s: %q, want %q", date, got, want)
		}
	}
	get(robin, "?tz=Europe/Berlin&date=2028-02-29")
	if len(day.Events) != 2 || day.Events[0].Age != 28 {
		t.Errorf("the age on a leap day: %+v", day.Events)
	}

	// A birthday can be muted, by the person's page; it stays muted across a
	// new upload, and Settings can bring them all back.
	var extra struct{ Birthday string }
	robin.ok("GET", "/api/v1/people/Kim%20Lee", nil, &extra)
	if extra.Birthday != "shown" {
		t.Errorf("Kim's birthday on the page: %q", extra.Birthday)
	}
	robin.ok("PUT", "/api/v1/people/Kim%20Lee/birthday", map[string]bool{"show": false}, &extra)
	get(robin, "?tz=Europe/Berlin")
	if extra.Birthday != "muted" || len(day.Events) != 0 {
		t.Errorf("after muting: %q, %+v", extra.Birthday, day.Events)
	}
	var sum struct{ Birthdays, Muted int }
	sendFile(t, robin, "/api/v1/me/contacts", "all.vcf", testContacts, nil, &sum)
	get(robin, "?tz=Europe/Berlin")
	if sum.Muted != 1 || sum.Birthdays != 3 || len(day.Events) != 0 {
		t.Errorf("after a new upload: %+v, %+v", sum, day.Events)
	}
	if code, body := robin.do("PUT", "/api/v1/people/Alex%20Two/birthday", map[string]bool{"show": false}, nil); code != 400 {
		t.Errorf("muting someone without a birthday: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/people/Dana%20Roe/birthday", map[string]bool{"show": false}, nil)
	robin.ok("PUT", "/api/v1/people/Dana%20Roe/birthday", map[string]bool{"show": true}, &extra)
	if extra.Birthday != "shown" {
		t.Errorf("shown again: %q", extra.Birthday)
	}
	robin.ok("DELETE", "/api/v1/me/contacts/muted", nil, &sum)
	get(robin, "?tz=Europe/Berlin")
	if sum.Muted != 0 || len(day.Events) != 1 {
		t.Errorf("after bringing them back: %+v, %+v", sum, day.Events)
	}

	// The Calendar page has it on its day.
	var w struct {
		Days []struct {
			Date   string
			Events []event
		}
	}
	robin.ok("GET", "/api/v1/weeks?tz=Europe/Berlin", nil, &w)
	found := 0
	for _, d := range w.Days {
		for _, e := range d.Events {
			if e.Birthday {
				found++
				if d.Date != "2026-11-24" || e.Title != "Kim Lee" {
					t.Errorf("a birthday on %s: %+v", d.Date, e)
				}
			}
		}
	}
	if found != 1 {
		t.Errorf("%d birthdays in the two weeks", found)
	}

	// An assistant gets the birthday, and nothing else of any contact.
	m := s.mcp("robin", store.ScopeMCP)
	_, text, failed, _ := m.call("list_events", map[string]any{"from": "2026-11-24", "to": "2026-11-25", "tz": "Europe/Berlin"})
	if failed || !strings.Contains(text, `"title":"Kim Lee"`) || !strings.Contains(text, `"birthday":true`) || !strings.Contains(text, `"turns":41`) ||
		!strings.Contains(text, `"calendar":"Birthdays"`) || strings.Contains(text, "not subscribed") {
		t.Errorf("list_events: %s", text)
	}
	robin.create("robin", map[string]any{"kind": "action", "title": "Call Kim", "contact": "Kim Lee", "waiting_on": "Kim Lee", "state": "waiting"})
	for tool, args := range map[string]map[string]any{"list_events": {"from": "2026-11-20", "to": "2026-12-01"}, "list_waiting_for": {}, "list_next_actions": {"all": true},
		"search": {"query": "Kim"}, "list_inbox": {}, "list_projects": {}, "list_notes": {}, "list_agent_work": {}} {
		_, text, _, _ := m.call(tool, args)
		for _, secret := range []string{"0000 0001", "kim.lee@example.org", "example.org/kim", "Example Works", "secret note", "Example Street", "1985"} {
			if strings.Contains(text, secret) {
				t.Errorf("MCP %s gives away %q: %s", tool, secret, text)
			}
		}
	}
	_ = core.KindAction
}
