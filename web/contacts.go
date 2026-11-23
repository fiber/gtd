package web

import (
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/web/vcard"
)

// Contacts. A user can upload a contact file (vCard) from their address
// book. gtd keeps the name, organisation, birthday, phone numbers, mail
// addresses and websites of each card, to have them at hand where the work
// is: on the page of a person, on an action that names a contact, and as
// birthdays among the day's appointments.
//
// gtd is not an address book: contacts are imported, never edited here, and
// an upload replaces the list. They are the user's own (user state: not an
// op, not exported, in no space, seen by no other user), go to no AI model,
// and are not offered through MCP, birthdays in list_events excepted.

const (
	mutedKey        = "birthdays-muted" // user state: whose birthday is not shown
	contactsKey     = "contacts"        // user state
	maxContactsFile = 10 << 20
	lookupMax       = 20
)

type contactsState struct {
	Imported time.Time       `json:"imported"`
	Cut      bool            `json:"cut,omitempty"` // the file held more than vcard.MaxContacts
	Contacts []vcard.Contact `json:"contacts"`
}

// book is a user's contacts, ready to be asked.
type book struct {
	contactsState
	byName map[string]int   // lower-case full name → index
	byDay  map[string][]int // "MM-DD" → who has their birthday then
}

func newBook(st contactsState) *book {
	b := &book{contactsState: st, byName: map[string]int{}, byDay: map[string][]int{}}
	for i, c := range st.Contacts {
		if key := strings.ToLower(c.Name); key != "" {
			if _, dup := b.byName[key]; !dup {
				b.byName[key] = i
			}
		}
		if len(c.Birthday) == 10 || len(c.Birthday) == 7 {
			day := c.Birthday[len(c.Birthday)-5:]
			b.byDay[day] = append(b.byDay[day], i)
		}
	}
	return b
}

// find returns the contact a name means: the one with exactly that name,
// upper and lower case alike, or, for a single word such as a first name,
// the only contact whose name begins with it. Two Kims are no match for
// "Kim": gtd does not guess whom the user means.
func (b *book) find(name string) *vcard.Contact {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || b == nil {
		return nil
	}
	if i, ok := b.byName[name]; ok {
		return &b.Contacts[i]
	}
	if strings.ContainsFunc(name, unicode.IsSpace) {
		return nil
	}
	at := -1
	for i, c := range b.Contacts {
		if strings.HasPrefix(strings.ToLower(c.Name), name+" ") {
			if at >= 0 {
				return nil
			}
			at = i
		}
	}
	if at < 0 {
		return nil
	}
	return &b.Contacts[at]
}

// books caches the users' contacts: a list of thousands is not read from
// the database for every page.
type books struct {
	mu sync.Mutex
	m  map[string]*book
}

func (s *Server) book(user string) *book {
	s.books.mu.Lock()
	defer s.books.mu.Unlock()
	if b := s.books.m[user]; b != nil {
		return b
	}
	var st contactsState
	s.st.GetUserState(user, contactsKey, &st)
	b := newBook(st)
	if s.books.m == nil {
		s.books.m = map[string]*book{}
	}
	s.books.m[user] = b
	return b
}

func (s *Server) setBook(user string, st *contactsState) error {
	s.books.mu.Lock()
	defer s.books.mu.Unlock()
	delete(s.books.m, user)
	if st == nil {
		return s.st.DeleteUserState(user, contactsKey)
	}
	return s.st.PutUserState(user, contactsKey, st)
}

// ---- what a contact offers: links, built here ----

// contactLink is one way to reach a contact. The client shows it; where it
// leads is decided here, from what the card holds and nothing else.
type contactLink struct {
	// Kind: phone, mail, teams_call, teams_chat or site.
	Kind  string `json:"kind"`
	Label string `json:"label"`          // the number, the address, the site's host
	Note  string `json:"note,omitempty"` // phone: cell, work, home, fax
	Href  string `json:"href"`
}

type contactCard struct {
	Name     string `json:"name"`
	Org      string `json:"org,omitempty"`
	Birthday string `json:"birthday,omitempty"` // "YYYY-MM-DD" or "--MM-DD"
	// Changed: the month the address book last changed this entry
	// ("YYYY-MM"), where the file says so. Shown, not judged.
	Changed string        `json:"changed,omitempty"`
	Links   []contactLink `json:"links"`
}

// Teams deep links, as Microsoft documents them ("Deep link to a workflow in
// Teams": /l/call/0/0?users=… and /l/chat/0/0?users=…). They open the Teams
// app where it is installed, on a phone as on a laptop, and Teams asks
// before it places the call.
const (
	teamsCall = "https://teams.microsoft.com/l/call/0/0?users="
	teamsChat = "https://teams.microsoft.com/l/chat/0/0?users="
)

// telHref is a number for a tel: link: digits, with a leading + kept. What
// is written around them (spaces, dashes, brackets) is for reading.
func telHref(number string) string {
	var b strings.Builder
	for i, r := range strings.TrimSpace(number) {
		switch {
		case r == '+' && i == 0:
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	if len(strings.TrimPrefix(b.String(), "+")) < 3 {
		return ""
	}
	return "tel:" + b.String()
}

// siteHref accepts a website as a card writes it and returns where the
// link goes and what it is called: http and https only, with a host. A
// card can hold anything in URL; anything else gets no link.
func siteHref(raw string) (href, host string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 500 || strings.ContainsAny(raw, " \"'<>\\") {
		return "", ""
	}
	if !strings.Contains(raw, "://") {
		if strings.Contains(strings.SplitN(raw, "/", 2)[0], ":") {
			return "", "" // "javascript:…", "data:…": a scheme, and not ours
		}
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || !strings.Contains(u.Hostname(), ".") {
		return "", ""
	}
	return u.String(), strings.TrimPrefix(u.Hostname(), "www.")
}

func cardOf(c *vcard.Contact) *contactCard {
	if c == nil {
		return nil
	}
	card := &contactCard{Name: c.Name, Org: c.Org, Birthday: c.Birthday, Links: []contactLink{}}
	if len(c.Changed) == 10 {
		card.Changed = c.Changed[:7]
	}
	// Every number of the card, in the card's order: the preferred one,
	// mobile ones, the rest.
	for _, p := range c.Phones {
		if href := telHref(p.Number); href != "" {
			card.Links = append(card.Links, contactLink{Kind: "phone", Label: p.Number, Note: p.Kind, Href: href})
		}
	}
	for _, m := range c.Mails {
		card.Links = append(card.Links,
			contactLink{Kind: "mail", Label: m, Href: (&url.URL{Scheme: "mailto", Opaque: url.PathEscape(m)}).String()},
			contactLink{Kind: "teams_call", Label: m, Href: teamsCall + url.QueryEscape(m)},
			contactLink{Kind: "teams_chat", Label: m, Href: teamsChat + url.QueryEscape(m)})
	}
	for _, site := range c.Sites {
		if href, host := siteHref(site); href != "" {
			card.Links = append(card.Links, contactLink{Kind: "site", Label: host, Href: href})
		}
	}
	return card
}

// cardFor is what the user's contacts know about the first of the names
// that is one of them.
func (s *Server) cardFor(user string, names ...string) *contactCard {
	b := s.book(user)
	for _, n := range names {
		if c := b.find(n); c != nil {
			return cardOf(c)
		}
	}
	return nil
}

// itemContact is the contact an action is about, for the viewer: the one
// it names, else whom it waits for, else whom it is to be raised with.
func (s *Server) itemContact(user string, it *core.Item) *contactCard {
	if it.Kind != core.KindAction {
		return nil
	}
	who, _ := strings.CutPrefix(it.Context, "agenda:")
	if who == it.Context {
		who = ""
	}
	return s.cardFor(user, it.Contact, it.WaitingOn, who)
}

// ---- routes ----

func (s *Server) contactsSummary(user string) map[string]any {
	b := s.book(user)
	birthdays := 0
	for _, c := range b.Contacts {
		if c.Birthday != "" {
			birthdays++
		}
	}
	muted := 0
	if m := s.muted(user); len(m) > 0 {
		for _, c := range b.Contacts { // only those that are still in the list
			if c.Birthday != "" && m[mutedBirthday(c)] {
				muted++
			}
		}
	}
	res := map[string]any{"count": len(b.Contacts), "birthdays": birthdays, "muted": muted, "cut": b.Cut}
	if !b.Imported.IsZero() {
		res["imported"] = b.Imported
	}
	return res
}

// contacts is the user's imported contact list as a whole.
//
//	GET /me/contacts           → {count, birthdays, imported, cut}
//	POST /me/contacts (a .vcf, as the body or as form part "file") → the same; replaces what was there
//	DELETE /me/contacts        → removes them all
func (s *Server) contacts(w http.ResponseWriter, r *http.Request, a actor) error {
	switch r.Method {
	case "DELETE":
		if err := s.setBook(a.user, nil); err != nil {
			return err
		}
	case "POST":
		var src io.Reader = r.Body
		if mr, err := r.MultipartReader(); err == nil {
			src = nil
			for src == nil {
				p, err := mr.NextPart()
				if err != nil {
					return &keyError{http.StatusBadRequest, "err.contacts_file", "file"}
				}
				if p.FormName() == "file" {
					src = p
				}
			}
		}
		limited := &io.LimitedReader{R: src, N: maxContactsFile + 1}
		list, cut, err := vcard.Parse(limited)
		if limited.N <= 0 {
			return &keyError{http.StatusBadRequest, "err.contacts_big", "file"}
		}
		if err != nil || len(list) == 0 {
			return &keyError{http.StatusBadRequest, "err.contacts_file", "file"}
		}
		sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name) })
		if err := s.setBook(a.user, &contactsState{Imported: s.st.Now().UTC(), Cut: cut, Contacts: list}); err != nil {
			return err
		}
	}
	return reply(w, s.contactsSummary(a.user))
}

// lookupContacts finds contacts by a piece of their name or organisation,
// for picking one: names only, those that begin with the words first.
//
//	GET /contacts?q=fire → [{name, org}]
func (s *Server) lookupContacts(w http.ResponseWriter, r *http.Request, a actor) error {
	type hit struct {
		Name string `json:"name"`
		Org  string `json:"org,omitempty"`
	}
	out := []hit{}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if q == "" || len(q) > 100 {
		return reply(w, out)
	}
	var later []hit
	for _, c := range s.book(a.user).Contacts {
		name, org := strings.ToLower(c.Name), strings.ToLower(c.Org)
		switch {
		case strings.HasPrefix(name, q):
			out = append(out, hit{c.Name, c.Org})
		case strings.Contains(name, q) || strings.Contains(org, q):
			later = append(later, hit{c.Name, c.Org})
		}
		if len(out) >= lookupMax {
			break
		}
	}
	out = append(out, later...)
	if len(out) > lookupMax {
		out = out[:lookupMax]
	}
	return reply(w, out)
}

// ---- birthdays ----

// A birthday can be muted: an address book of thirty years holds people
// one no longer congratulates. What is muted is the user's own, by the
// contact's name and day, so that it holds across a new upload.
func mutedBirthday(c vcard.Contact) string {
	if len(c.Birthday) < 5 {
		return ""
	}
	return strings.ToLower(c.Name) + "|" + c.Birthday[len(c.Birthday)-5:]
}

func (s *Server) muted(user string) map[string]bool {
	m := map[string]bool{}
	s.st.GetUserState(user, mutedKey, &m)
	return m
}

// muteBirthday hides one contact's birthday, or shows it again.
//
//	PUT /people/{name}/birthday {show: false|true}
func (s *Server) muteBirthday(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Show bool `json:"show"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	name := strings.TrimSpace(r.PathValue("name"))
	lookup := name
	if f := s.persons(a.user).People[strings.ToLower(name)]; f.Contact != "" {
		lookup = f.Contact
	}
	c := s.book(a.user).find(lookup)
	if c == nil || c.Birthday == "" {
		return &keyError{http.StatusBadRequest, "err.person_contact", "contact"}
	}
	m := s.muted(a.user)
	if in.Show {
		delete(m, mutedBirthday(*c))
	} else {
		m[mutedBirthday(*c)] = true
	}
	if err := s.st.PutUserState(a.user, mutedKey, m); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	return reply(w, s.personExtra(v, a.user, name))
}

// unmuteBirthdays shows every birthday again.
//
//	DELETE /me/contacts/muted
func (s *Server) unmuteBirthdays(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := s.st.DeleteUserState(a.user, mutedKey); err != nil {
		return err
	}
	return reply(w, s.contactsSummary(a.user))
}

// birthdays are the user's contacts who have their birthday in [from, to),
// each as an all-day entry of its day in loc. Someone born on 29 February
// is congratulated on the 28th in a year that has none. Age is what they
// turn, where the card gives the year.
func (s *Server) birthdays(user string, from, to time.Time, loc *time.Location) []dayEvent {
	b := s.book(user)
	if len(b.byDay) == 0 {
		return nil
	}
	var out []dayEvent
	muted := s.muted(user)
	day := time.Date(from.In(loc).Year(), from.In(loc).Month(), from.In(loc).Day(), 0, 0, 0, 0, loc)
	for n := 0; day.Before(to) && n < 400; n++ {
		next := day.AddDate(0, 0, 1)
		keys := []string{day.Format("01-02")}
		if keys[0] == "02-28" && next.Day() == 1 {
			keys = append(keys, "02-29")
		}
		for _, key := range keys {
			for _, i := range b.byDay[key] {
				c := b.Contacts[i]
				if muted[mutedBirthday(c)] {
					continue
				}
				e := dayEvent{Start: day, End: next, AllDay: true, Title: c.Name, Birthday: true, Person: c.Name}
				if y, err := strconv.Atoi(c.Birthday[:4]); err == nil && len(c.Birthday) == 10 && y < day.Year() {
					e.Age = day.Year() - y
				}
				out = append(out, e)
			}
		}
		day = next
	}
	return out
}
