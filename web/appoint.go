package web

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// Appointments and the user's work: who a call is with, which project it
// belongs to, and what the user made for it.
//
// A calendar lists participants by mail address, and gtd knows people by
// the names the user gave them. What connects the two is the user's own:
// mail addresses pinned to a person, which contact a person is, the
// addresses that are the user themself (user state "persons"), and what
// they said about single appointments by hand (user state "cal-tags").
// None of it is an op, exported, or seen by another user: calendars are
// per user, and so is what is hung on them. None of it goes to an AI model.
//
// attend.go has the rules; this file reads, stores and dresses.

const (
	personsKey = "persons"
	calTagsKey = "cal-tags"
	maxPins    = 10 // mail addresses per person, and of the user
	maxTagged  = 12 // people named by hand for one appointment
)

// personFacts is what the user said about one of their people.
type personFacts struct {
	Name    string   `json:"name"`              // as it was written when this was said
	Mails   []string `json:"mails,omitempty"`   // lower case
	Contact string   `json:"contact,omitempty"` // "this Gary is <contact>"
}

type personsState struct {
	Mine   []string               `json:"mine,omitempty"` // the user's own addresses
	People map[string]personFacts `json:"people,omitempty"`
}

func (s *Server) persons(user string) personsState {
	var p personsState
	s.st.GetUserState(user, personsKey, &p)
	if p.People == nil {
		p.People = map[string]personFacts{}
	}
	return p
}

// cleanMails takes mail addresses as typed: trimmed, lower case, each once.
func cleanMails(in []string) ([]string, bool) {
	out := []string{}
	for _, m := range in {
		m = strings.ToLower(strings.TrimSpace(m))
		if m == "" {
			continue
		}
		at := strings.LastIndex(m, "@")
		if at <= 0 || at == len(m)-1 || len(m) > 254 || strings.ContainsAny(m, " <>,;\"'()") || !strings.Contains(m[at:], ".") {
			return nil, false
		}
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out, len(out) <= maxPins
}

// calTag is what the user said about an appointment, or about every
// occurrence of a repeating one.
type calTag struct {
	// Named: People was set by hand, also to nobody. Otherwise the calendar
	// and the title say who it is with.
	Named   bool     `json:"named,omitempty"`
	People  []string `json:"people,omitempty"`
	Project string   `json:"project,omitempty"`
	// Info: the appointment is on the calendar for information only (a
	// child's training someone else takes them to). It takes none of the
	// user's time, like one the calendar itself marks as free.
	Info bool `json:"info,omitempty"`
}

// calMade remembers what the user made for one occurrence, so that it is
// opened and not made a second time.
type calMade struct {
	Prep  string `json:"prep,omitempty"`
	Notes string `json:"notes,omitempty"`
}

type calTagState struct {
	Tags map[string]calTag  `json:"tags,omitempty"` // by seriesKey or occKey
	Made map[string]calMade `json:"made,omitempty"` // by occKey
}

// An appointment is known by its calendar and the UID the calendar gave it,
// which survives a re-read and the replacing of an uploaded file; one
// occurrence of a repeating one also by when it starts.
func seriesKey(cal, uid string) string { return cal + "|" + uid }
func occKey(cal, uid string, at int64) string {
	return cal + "|" + uid + "|" + strconv.FormatInt(at, 10)
}

func (s *Server) calTags(user string) calTagState {
	var t calTagState
	s.st.GetUserState(user, calTagsKey, &t)
	if t.Tags == nil {
		t.Tags = map[string]calTag{}
	}
	if t.Made == nil {
		t.Made = map[string]calMade{}
	}
	return t
}

// of returns what the user said about an occurrence, and whether for this
// one ("one") or for all of its series ("series"). The one wins.
func (t calTagState) of(cal, uid string, at int64) (calTag, string) {
	if tag, ok := t.Tags[occKey(cal, uid, at)]; ok {
		return tag, "one"
	}
	if tag, ok := t.Tags[seriesKey(cal, uid)]; ok {
		return tag, "series"
	}
	return calTag{}, ""
}

// whoChip is a known person on an appointment: initials to show, the name
// behind them, and, on a small call, how much there is to raise with them.
type whoChip struct {
	Name     string `json:"name"`
	Initials string `json:"initials"`
	Agenda   int    `json:"agenda,omitempty"`
}

// dresser adds to appointments what the user's work knows about them.
type dresser struct {
	s      *Server
	v      *store.View
	user   string
	who    whoKnows
	tags   calTagState
	agenda map[string]int
}

func (s *Server) dresser(v *store.View, user string) *dresser {
	d := &dresser{s: s, v: v, user: user, tags: s.calTags(user), agenda: map[string]int{}}
	p := s.persons(user)
	names := s.knownPeople(v, user)
	display := map[string]string{}
	for _, n := range names {
		display[strings.ToLower(n)] = n
	}
	d.who = whoKnows{pins: map[string]string{}, mine: map[string]bool{}}
	for _, m := range p.Mine {
		d.who.mine[m] = true
	}
	keys := make([]string, 0, len(p.People))
	for k := range p.People {
		keys = append(keys, k)
	}
	sort.Strings(keys) // an address pinned twice goes to the same person every time
	for _, key := range keys {
		f := p.People[key]
		name := display[key]
		if name == "" && len(f.Mails) > 0 {
			name = f.Name // known by a pinned address only
			display[key] = name
			names = append(names, name)
		}
		for _, m := range f.Mails {
			if d.who.pins[m] == "" {
				d.who.pins[m] = name
			}
		}
	}
	sort.SliceStable(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	d.who.names = names
	return d
}

func (d *dresser) agendaWith(name string) int {
	key := strings.ToLower(name)
	if n, ok := d.agenda[key]; ok {
		return n
	}
	n := 0
	if ag, err := d.s.personAgenda(d.v, name, time.Time{}); err == nil {
		n = len(ag.raise)
	}
	d.agenda[key] = n
	return n
}

// dress fills in, for each appointment: who of the user's people it is
// with and how many others, whether it is a small call, the project it
// belongs to, and what the user made for it. Birthdays are left as they are.
func (d *dresser) dress(events []dayEvent) {
	for i := range events {
		e := &events[i]
		if e.Birthday {
			continue
		}
		e.At = e.Start.Unix()
		tag, scope := d.tags.of(e.Cal, e.UID, e.At)
		e.Tagged, e.Named = scope, tag.Named
		e.Info = tag.Info
		e.Free = e.Free || tag.Info
		a := attend(e.people, e.Title, d.who, tag.People, tag.Named)
		marks := initials(a.Known)
		e.Who = nil
		for _, n := range a.Known {
			c := whoChip{Name: n, Initials: marks[n]}
			if a.Small && !e.AllDay {
				c.Agenda = d.agendaWith(n)
			}
			e.Who = append(e.Who, c)
		}
		e.Others, e.Small = a.Others, a.Small && !e.AllDay
		e.Listed = len(e.people) > 0
		e.Person = ""
		if len(a.Known) > 0 {
			e.Person = a.Known[0]
		}
		e.Project, e.ProjectTitle = "", ""
		if tag.Project != "" {
			// What it belongs to: a project, or an area for what is no
			// project (a delivery to be at home for).
			if p, err := d.v.Find(tag.Project); err == nil && (p.Kind == core.KindProject || p.Kind == core.KindArea) && p.State != core.StTrashed {
				e.Project, e.ProjectTitle, e.InArea = p.ID, p.Title, p.Kind == core.KindArea
			}
		}
		made := d.tags.Made[occKey(e.Cal, e.UID, e.At)]
		e.Prep, e.Notes = d.alive(made.Prep), d.alive(made.Notes)
	}
}

// alive returns the item's ID if the user can still open it.
func (d *dresser) alive(id string) string {
	if id == "" {
		return ""
	}
	if it, err := d.v.Find(id); err != nil || it.State == core.StTrashed {
		return ""
	}
	return id
}

// upcoming are the user's dressed appointments of the next days, from now.
func (s *Server) upcoming(v *store.View, user string, days int) []dayEvent {
	loc, err := s.zoneOf(user, "")
	if err != nil {
		loc = time.UTC
	}
	now := s.st.Now().In(loc)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	events, _, _ := s.appointments(user, from, from.AddDate(0, 0, days), loc)
	events = slices.DeleteFunc(events, func(e dayEvent) bool { return e.Birthday || !e.End.After(now) })
	s.dresser(v, user).dress(events)
	return events
}

// ---- what the user says about their people ----

// personExtra is what a person's page shows besides the agenda: the
// addresses pinned to them, the contact's addresses still on offer, which
// contact they are, and the small calls ahead with them.
func (s *Server) personExtra(v *store.View, user, name string) map[string]any {
	f := s.persons(user).People[strings.ToLower(name)]
	mails := f.Mails
	if mails == nil {
		mails = []string{}
	}
	offer := []string{}
	contact := f.Contact
	lookup := contact
	if lookup == "" {
		lookup = name
	}
	birthday := "" // "shown" or "muted", if the contact has one
	if c := s.book(user).find(lookup); c != nil {
		for _, m := range c.Mails {
			if m = strings.ToLower(m); !slices.Contains(mails, m) {
				offer = append(offer, m)
			}
		}
		if c.Birthday != "" {
			birthday = "shown"
			if s.muted(user)[mutedBirthday(*c)] {
				birthday = "muted"
			}
		}
	}
	calls := []dayEvent{}
	for _, e := range s.upcoming(v, user, calMaxDays) {
		if e.Small && slices.ContainsFunc(e.Who, func(c whoChip) bool { return strings.EqualFold(c.Name, name) }) {
			calls = append(calls, e)
		}
	}
	return map[string]any{"mails": mails, "offer": offer, "is_contact": contact, "calls": calls, "card": s.cardFor(user, lookup), "birthday": birthday}
}

// personFact sets the mail addresses pinned to a person, or which contact
// they are.
//
//	PUT /people/{name}/mails   {mails: [...]}
//	PUT /people/{name}/contact {contact: "<a contact's name>" | ""}
func (s *Server) personFact(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Mails   []string `json:"mails"`
		Contact *string  `json:"contact"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	name := strings.Join(strings.Fields(r.PathValue("name")), " ")
	if name == "" || len([]rune(name)) > 100 {
		return fmt.Errorf("%w: a person's name has 1 to 100 characters", core.ErrInvalid)
	}
	p := s.persons(a.user)
	key := strings.ToLower(name)
	f := p.People[key]
	if f.Name == "" {
		f.Name = name
	}
	if in.Contact != nil {
		c := strings.Join(strings.Fields(*in.Contact), " ")
		if c != "" && s.book(a.user).find(c) == nil {
			return &keyError{http.StatusBadRequest, "err.person_contact", "contact"}
		}
		f.Contact = c
	} else {
		mails, ok := cleanMails(in.Mails)
		if !ok {
			return &keyError{http.StatusBadRequest, "err.person_mail", "mails"}
		}
		f.Mails = mails
	}
	if len(f.Mails) == 0 && f.Contact == "" {
		delete(p.People, key)
	} else {
		p.People[key] = f
	}
	if err := s.st.PutUserState(a.user, personsKey, p); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	return reply(w, s.personExtra(v, a.user, name))
}

// myMails sets the addresses that are the user themself: they are not
// shown or counted among an appointment's people.
//
//	PUT /me/mails {mails: [...]}
func (s *Server) myMails(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Mails []string `json:"mails"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	mails, ok := cleanMails(in.Mails)
	if !ok {
		return &keyError{http.StatusBadRequest, "err.person_mail", "mails"}
	}
	p := s.persons(a.user)
	p.Mine = mails
	if err := s.st.PutUserState(a.user, personsKey, p); err != nil {
		return err
	}
	return s.replyFeeds(w, a.user)
}

// suggestMine is the address that is probably the user's own: the one on
// most of the appointments that list their participants, if it is on at
// least half of them and the user has not said so already.
func (s *Server) suggestMine(user string) string {
	p := s.persons(user)
	count := map[string]int{}
	total := 0
	for _, f := range s.calFeeds(user) {
		d := s.calOf(user, f)
		if d.cal == nil {
			continue
		}
		for _, e := range d.cal.Events {
			if len(e.People) == 0 {
				continue
			}
			total++
			for _, x := range e.People {
				count[x.Mail]++
			}
		}
	}
	best, n := "", 0
	for m, c := range count {
		if c > n || c == n && m < best {
			best, n = m, c
		}
	}
	if best == "" || n*2 < total || slices.Contains(p.Mine, best) {
		return ""
	}
	return best
}

// ---- what the user says about an appointment ----

type apptRef struct {
	Cal string `json:"cal"`
	UID string `json:"uid"`
	At  int64  `json:"at"`
}

// occurrence finds the appointment a client points at, dressed.
func (s *Server) occurrence(v *store.View, user string, ref apptRef) (dayEvent, error) {
	missing := fmt.Errorf("%w: appointment %q of calendar %q", core.ErrNotFound, ref.UID, ref.Cal)
	if !slices.ContainsFunc(s.calFeeds(user), func(f calFeed) bool { return f.ID == ref.Cal }) {
		return dayEvent{}, missing
	}
	loc, err := s.zoneOf(user, "")
	if err != nil {
		loc = time.UTC
	}
	at := time.Unix(ref.At, 0).In(loc)
	events, _, _ := s.appointments(user, at.Add(-time.Minute), at.Add(time.Minute), loc)
	for _, e := range events {
		if e.Cal == ref.Cal && e.UID == ref.UID && e.Start.Unix() == ref.At && !e.Birthday {
			one := []dayEvent{e}
			s.dresser(v, user).dress(one)
			return one[0], nil
		}
	}
	return dayEvent{}, missing
}

// tagAppointment sets whom an appointment is with and which project it
// belongs to: for this one occurrence, or for every occurrence of a
// repeating one. What is said by hand wins over what the calendar and the
// title say. info says that it is on the calendar for information only and
// takes none of the user's time. Saying nothing (people null, no project,
// no info) takes the tag away.
//
//	PUT /appointments/tag {cal, uid, at, scope: "one"|"series", people: [names]|null, project: "<id>"|"", info: bool}
func (s *Server) tagAppointment(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		apptRef
		Scope   string    `json:"scope"`
		People  *[]string `json:"people"`
		Project string    `json:"project"`
		Info    bool      `json:"info"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	e, err := s.occurrence(v, a.user, in.apptRef)
	if err != nil {
		return err
	}
	if in.Scope != "one" && in.Scope != "series" {
		return fmt.Errorf("%w: scope is \"one\" or \"series\"", core.ErrInvalid)
	}
	tag := calTag{Info: in.Info}
	if in.People != nil {
		tag.Named = true
		for _, n := range *in.People {
			n = strings.Join(strings.Fields(n), " ")
			if n == "" || slices.ContainsFunc(tag.People, func(x string) bool { return strings.EqualFold(x, n) }) {
				continue
			}
			if len([]rune(n)) > 100 || len(tag.People) >= maxTagged {
				return &keyError{http.StatusBadRequest, "err.appointment_people", "people"}
			}
			tag.People = append(tag.People, n)
		}
		// A name is written as gtd already knows it, where it does.
		known := s.dresser(v, a.user).who.names
		for i, n := range tag.People {
			if at := slices.IndexFunc(known, func(k string) bool { return strings.EqualFold(k, n) }); at >= 0 {
				tag.People[i] = known[at]
			}
		}
	}
	if in.Project != "" {
		p, err := v.Find(in.Project)
		if err != nil || p.Kind != core.KindProject && p.Kind != core.KindArea {
			return fmt.Errorf("%w: project or area %q", core.ErrNotFound, in.Project)
		}
		tag.Project = p.ID
	}
	key := seriesKey(e.Cal, e.UID)
	if in.Scope == "one" {
		key = occKey(e.Cal, e.UID, e.At)
	}
	s.linkMu.Lock() // one writer of the tags at a time
	tags := s.calTags(a.user)
	if !tag.Named && tag.Project == "" && !tag.Info {
		delete(tags.Tags, key)
	} else {
		tags.Tags[key] = tag
	}
	err = s.st.PutUserState(a.user, calTagsKey, tags)
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	e, err = s.occurrence(v, a.user, in.apptRef)
	if err != nil {
		return err
	}
	return reply(w, e)
}

// makeFor creates, once, what the user wants to have for an appointment
// that belongs to a project: an action to prepare for it, or a note to
// write in. It is an ordinary item made by the user's own op. Asked again,
// it answers with the one that is there.
//
//	POST /appointments/prepare {cal, uid, at} → {id, made}
//	POST /appointments/notes   {cal, uid, at} → {id, made}
func (s *Server) makeFor(w http.ResponseWriter, r *http.Request, a actor) error {
	var in apptRef
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	e, err := s.occurrence(v, a.user, in)
	if err != nil {
		return err
	}
	notes := strings.HasSuffix(r.URL.Path, "/notes")
	if id := map[bool]string{true: e.Notes, false: e.Prep}[notes]; id != "" {
		return reply(w, map[string]any{"id": id, "made": false})
	}
	// With a project or area it belongs there; without, it is the user's
	// own, in their personal space, to be given a place like anything else.
	project := &core.Item{Space: a.user}
	if e.Project != "" {
		if project, err = v.Find(e.Project); err != nil {
			return err
		}
	}
	lang := s.lang(r, a.user)
	name := e.Title
	if name == "" {
		name = s.t(lang, "item.appointment")
	}
	day := e.Start.Format(time.DateOnly)
	it := core.Item{ID: s.st.NewID(), Project: project.ID, Area: project.Area}
	if project.Kind == core.KindArea {
		it.Project, it.Area = "", project.ID // it belongs to the area itself
	}
	if notes {
		it.Kind, it.State, it.Title = core.KindNote, core.StFiled, name+", "+day
		if e.Project == "" {
			it.State = core.StUnsorted // no place yet
		}
	} else {
		// Preparing is the user's own work before the call, not something to
		// raise in it: no agenda context, whoever the call is with.
		it.Kind, it.State, it.Owner, it.Target = core.KindAction, core.StNext, a.user, day
		it.Title = strings.ReplaceAll(s.t(lang, "item.prepare_for"), "{title}", name)
	}
	if _, err := v.Apply(project.Space, core.Op{Via: "web", Type: core.OpCreate, Item: it.ID, Payload: mustJSON(it)}); err != nil {
		return err
	}
	key := occKey(e.Cal, e.UID, e.At)
	s.linkMu.Lock()
	tags := s.calTags(a.user)
	made := tags.Made[key]
	if notes {
		made.Notes = it.ID
	} else {
		made.Prep = it.ID
	}
	tags.Made[key] = made
	err = s.st.PutUserState(a.user, calTagsKey, tags)
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"id": it.ID, "made": true})
}

// attachTo ties an action or note the user has already to an appointment,
// in place of making one: an action as its preparation, a note as its
// notes. An empty item takes the tie away; the item itself is untouched.
//
//	POST /appointments/attach {cal, uid, at, item}          → {prep, notes}
//	POST /appointments/attach {cal, uid, at, item: "", as}  as: prep | notes
func (s *Server) attachTo(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		apptRef
		Item string `json:"item"`
		As   string `json:"as"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	e, err := s.occurrence(v, a.user, in.apptRef)
	if err != nil {
		return err
	}
	if in.Item != "" {
		it, err := v.Find(in.Item)
		if err != nil {
			return err
		}
		switch {
		case it.State == core.StTrashed:
			return fmt.Errorf("%w: item %s is in the trash", core.ErrInvalid, it.ID)
		case it.Kind == core.KindAction:
			in.As = "prep"
		case it.Kind == core.KindNote:
			in.As = "notes"
		default:
			return fmt.Errorf("%w: item %s is a %s: an action is the preparation, a note the notes", core.ErrInvalid, it.ID, it.Kind)
		}
	} else if in.As != "prep" && in.As != "notes" {
		return fmt.Errorf("%w: as is prep or notes", core.ErrInvalid)
	}
	key := occKey(e.Cal, e.UID, e.At)
	s.linkMu.Lock()
	tags := s.calTags(a.user)
	made := tags.Made[key]
	if in.As == "notes" {
		made.Notes = in.Item
	} else {
		made.Prep = in.Item
	}
	tags.Made[key] = made
	err = s.st.PutUserState(a.user, calTagsKey, tags)
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	return reply(w, map[string]string{"prep": made.Prep, "notes": made.Notes})
}

// forProject are the appointments of the next two weeks that the user
// linked to a project.
func (s *Server) forProject(v *store.View, user, project string) []dayEvent {
	out := []dayEvent{}
	for _, e := range s.upcoming(v, user, calMaxDays) {
		if e.Project == project {
			out = append(out, e)
		}
	}
	return out
}

// dropCalTags forgets what was said about the appointments of a calendar
// that is removed.
func (s *Server) dropCalTags(user, cal string) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	tags := s.calTags(user)
	n := len(tags.Tags) + len(tags.Made)
	for k := range tags.Tags {
		if strings.HasPrefix(k, cal+"|") {
			delete(tags.Tags, k)
		}
	}
	for k := range tags.Made {
		if strings.HasPrefix(k, cal+"|") {
			delete(tags.Made, k)
		}
	}
	if n != len(tags.Tags)+len(tags.Made) {
		s.st.PutUserState(user, calTagsKey, tags)
	}
}
