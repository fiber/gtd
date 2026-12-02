package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// The page for one person (the agenda with them) and what a model can add
// to it on request: a briefing before a conversation, proposals after it,
// and a draft of a follow-up for something waited for. The lists come from
// core.PersonAgenda and need no model.
//
// A person is a name. It compares without regard to case, across all the
// user's spaces: "Kim" on a waiting-for in one space and the people entry
// "kim" of another are one person here.

const talkedKey = "talked" // user state: lower-case name → when they last talked

func (s *Server) talked(user string) map[string]time.Time {
	m := map[string]time.Time{}
	s.st.GetUserState(user, talkedKey, &m)
	return m
}

// agendaEntry is an item of an agenda with the space it is in.
type agendaEntry struct {
	it *core.Item
	st *core.State
}

type personAgenda struct {
	raise, waiting, owed, changed []agendaEntry
}

// personAgenda collects the agenda with a person over all the user's spaces.
func (s *Server) personAgenda(v *store.View, name string, since time.Time) (personAgenda, error) {
	var out personAgenda
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return out, err
		}
		a := core.PersonAgenda(st, v.User(), name, since)
		for _, part := range []struct {
			to   *[]agendaEntry
			from []*core.Item
		}{{&out.raise, a.Raise}, {&out.waiting, a.Waiting}, {&out.owed, a.Owed}, {&out.changed, a.Changed}} {
			for _, it := range part.from {
				*part.to = append(*part.to, agendaEntry{it, st})
			}
		}
	}
	byAge := func(l []agendaEntry, newest bool) {
		sort.SliceStable(l, func(i, j int) bool {
			if !l[i].it.Updated.Equal(l[j].it.Updated) {
				return l[i].it.Updated.Before(l[j].it.Updated) != newest
			}
			return l[i].it.ID < l[j].it.ID
		})
	}
	byAge(out.raise, false)
	byAge(out.waiting, false)
	byAge(out.owed, false)
	byAge(out.changed, true)
	return out, nil
}

// settleable says whether the user may tick the item as settled after a
// talk: their own, or nobody's. What someone else owns is theirs to close.
func settleable(e agendaEntry, user string) bool {
	return e.it.Owner == user || e.it.Owner == ""
}

func (s *Server) briefs(list []agendaEntry, today string) []Brief {
	out := []Brief{}
	for _, e := range list {
		b := brief(e.st, e.it, today, nil)
		b.SpaceName = e.st.Space.Name
		out = append(out, b)
	}
	return out
}

// people lists everyone an agenda could be about, with how much there is.
//
//	GET /people → [{name, raise, waiting, owed, talked}]
func (s *Server) people(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	type row struct {
		Name    string     `json:"name"`
		Raise   int        `json:"raise"`
		Waiting int        `json:"waiting"`
		Owed    int        `json:"owed"`
		Talked  *time.Time `json:"talked,omitempty"`
	}
	out := []row{}
	seen := map[string]bool{}
	talked := s.talked(a.user)
	// A name is shown as a space lists it (a member, its people), and only
	// if no space does, as it was typed into an action.
	var names []string
	for _, listed := range []bool{true, false} {
		for _, sp := range v.Spaces() {
			if listed {
				if sp.Kind == core.SpaceShared {
					names = append(names, sp.Members...)
				}
				names = append(names, sp.People...)
				continue
			}
			st, err := v.State(sp.ID)
			if err != nil {
				return err
			}
			names = append(names, core.People(st, a.user)...)
		}
	}
	for _, name := range names {
		key := strings.ToLower(name)
		if seen[key] || name == a.user {
			continue
		}
		seen[key] = true
		if s.agentCalled(a.user, name) != "" {
			continue // an agent of the user's is on the Agents page, not among people
		}
		ag, err := s.personAgenda(v, name, time.Time{})
		if err != nil {
			return err
		}
		x := row{Name: name, Raise: len(ag.raise), Waiting: len(ag.waiting), Owed: len(ag.owed)}
		if t, ok := talked[key]; ok {
			x.Talked = &t
		}
		out = append(out, x)
	}
	// Who there is something with comes first, then by name.
	sort.SliceStable(out, func(i, j int) bool {
		bi, bj := out[i].Raise+out[i].Waiting+out[i].Owed > 0, out[j].Raise+out[j].Waiting+out[j].Owed > 0
		if bi != bj {
			return bi
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return reply(w, out)
}

// person is the agenda with one person.
//
//	GET /people/{name} → {name, talked, raise, waiting, owed, changed, settle: [ids]}
func (s *Server) person(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(r.PathValue("name"))
	since := s.talked(a.user)[strings.ToLower(name)]
	ag, err := s.personAgenda(v, name, since)
	if err != nil {
		return err
	}
	today := s.today()
	settle := []string{}
	for _, e := range slices.Concat(ag.raise, ag.waiting) {
		if settleable(e, a.user) {
			settle = append(settle, e.it.ID)
		}
	}
	res := map[string]any{"name": name, "raise": s.briefs(ag.raise, today), "waiting": s.briefs(ag.waiting, today),
		"owed": s.briefs(ag.owed, today), "changed": s.briefs(ag.changed, today), "settle": settle}
	if !since.IsZero() {
		res["talked"] = since
	}
	for k, x := range s.personExtra(v, a.user, name) { // card, pinned addresses, calls ahead
		res[k] = x
	}
	return reply(w, res)
}

// setTalked notes that the user talked to the person now, or forgets it.
//
//	PUT /people/{name}/talked {}            → talked now
//	PUT /people/{name}/talked {clear: true} → not known
func (s *Server) setTalked(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Clear bool `json:"clear"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	key := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if key == "" || len(key) > 100 {
		return fmt.Errorf("%w: a person's name has 1 to 100 characters", core.ErrInvalid)
	}
	m := s.talked(a.user)
	if in.Clear {
		delete(m, key)
	} else {
		m[key] = s.st.Now()
	}
	if err := s.st.PutUserState(a.user, talkedKey, m); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

// aiLines turns the entries a model may see into lines for it: those whose
// space allows the backend. It returns the entries kept, in the same order,
// and how many were left out.
func (s *Server) aiLines(user string, list []agendaEntry, today string) (lines []ai.Line, kept []agendaEntry, skipped int) {
	for _, e := range list {
		if p, err := s.aiFor(user, e.st.Space); err != nil || !mayAI(e.st, e.it, p) {
			skipped++
			continue
		}
		var note []string
		if e.it.Due != "" {
			note = append(note, "due "+e.it.Due)
		}
		if e.it.Target != "" {
			note = append(note, "target "+e.it.Target)
		}
		if resolvedState(e.it.State) {
			note = append(note, e.it.State)
		} else if days := int(s.st.Now().Sub(e.it.Updated).Hours() / 24); days >= 2 {
			note = append(note, fmt.Sprintf("unchanged for %d days", days))
		}
		if x := excerpt(openBody(e.st, e.it), 160); x != "" {
			note = append(note, x)
		}
		lines = append(lines, ai.Line{Title: e.it.Title, Note: strings.Join(note, "; ")})
		kept = append(kept, e)
	}
	return lines, kept, skipped
}

func resolvedState(state string) bool { return state == core.StDone || state == core.StDropped }

var languages = map[string]string{"en": "English", "de": "German"}

// briefMe writes a short briefing for a conversation with the person. It
// changes nothing.
//
//	POST /people/{name}/brief → {html, skipped}
func (s *Server) briefMe(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	p, _, err := s.aiOf(a.user)
	if err != nil {
		return err
	}
	if p == nil {
		return &keyError{http.StatusBadRequest, "ai.off", ""}
	}
	name := strings.TrimSpace(r.PathValue("name"))
	ag, err := s.personAgenda(v, name, s.talked(a.user)[strings.ToLower(name)])
	if err != nil {
		return err
	}
	today := s.today()
	var in ai.Agenda
	skipped, n := 0, 0
	for _, part := range []struct {
		to   *[]ai.Line
		from []agendaEntry
	}{{&in.Raise, ag.raise}, {&in.Waiting, ag.waiting}, {&in.Owed, ag.owed}, {&in.Changed, ag.changed}} {
		lines, _, sk := s.aiLines(a.user, part.from, today)
		*part.to = lines
		skipped += sk
		n += len(lines)
	}
	if n == 0 {
		if skipped > 0 {
			return &keyError{http.StatusForbidden, "ai.policy", ""}
		}
		return reply(w, map[string]any{"html": "", "skipped": 0})
	}
	lang := s.lang(r, a.user)
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	text, err := ai.Brief(ctx, p, name, languages[lang], in)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	return reply(w, map[string]any{"html": renderMarkdown(text, s.tokensFor(v, nil, lang)), "skipped": skipped})
}

// afterTalk proposes, from notes of a conversation, which agenda items are
// settled and which new task lines there are. It changes nothing: the user
// ticks and saves (saveTalk).
//
// The notes are the user's own text and will be kept as a note in their own
// space, so that space has to allow the backend. Of the agenda, only items
// of spaces that allow it are shown to the model.
//
//	POST /people/{name}/after {notes} → {settled: [{id, quote}], lines: [...], skipped}
func (s *Server) afterTalk(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Notes string `json:"notes"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Notes) == "" || len(in.Notes) > 200_000 {
		return fmt.Errorf("%w: notes of 1 to 200000 characters", core.ErrInvalid)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	own, err := v.State(a.user)
	if err != nil {
		return err
	}
	p, err := s.aiFor(a.user, own.Space)
	if err != nil {
		return err
	}
	// The notes are text of the user's own space: a protected term in them
	// keeps them from the backend like it would keep the note.
	if r := core.EffectiveText(own, in.Notes); !r.Allows(core.ExitAI(p.Local())) {
		return &core.Restricted{Restriction: r, Exit: core.ExitAI(p.Local())}
	}
	name := strings.TrimSpace(r.PathValue("name"))
	ag, err := s.personAgenda(v, name, time.Time{})
	if err != nil {
		return err
	}
	mine := func(l []agendaEntry) []agendaEntry {
		return slices.DeleteFunc(slices.Clone(l), func(e agendaEntry) bool { return !settleable(e, a.user) })
	}
	today := s.today()
	raise, raiseKept, sk1 := s.aiLines(a.user, mine(ag.raise), today)
	waiting, waitingKept, sk2 := s.aiLines(a.user, mine(ag.waiting), today)
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	raised, answered, err := ai.AfterTalk(ctx, p, name, in.Notes, raise, waiting)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	type settled struct {
		ID    string `json:"id"`
		Quote string `json:"quote"`
	}
	out := []settled{}
	for _, x := range raised {
		out = append(out, settled{raiseKept[x.Index].it.ID, x.Quote})
	}
	for _, x := range answered {
		out = append(out, settled{waitingKept[x.Index].it.ID, x.Quote})
	}
	u := s.st.User(a.user)
	names := append([]string{}, u.Aliases...)
	if u.Name != "" {
		names = append(names, u.Name)
	}
	lines, err := ai.SuggestTaskLines(ctx, p, s.talkTitle(s.lang(r, a.user), name), in.Notes, names)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	if lines == nil {
		lines = []ai.TaskLine{}
	}
	return reply(w, map[string]any{"settled": out, "lines": lines, "skipped": sk1 + sk2})
}

func (s *Server) talkTitle(lang, name string) string {
	t := strings.ReplaceAll(s.t(lang, "note.talk_title"), "{name}", name)
	return strings.ReplaceAll(t, "{date}", s.today())
}

// saveTalk is the user's decision after a conversation: the notes become a
// note in their own space, with the task lines they kept (Process note takes
// them from there); the items they ticked are done; and the person counts as
// talked to now. No model is involved.
//
//	POST /people/{name}/talk {notes, done: [ids], lines: [...]} → {note, done}
func (s *Server) saveTalk(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Notes string        `json:"notes"`
		Done  []string      `json:"done"`
		Lines []ai.TaskLine `json:"lines"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if len(in.Notes) > 200_000 || len(in.Done) > 500 || len(in.Lines) > 100 {
		return fmt.Errorf("%w: too much for one talk", core.ErrInvalid)
	}
	for _, l := range in.Lines {
		if strings.TrimSpace(l.Text) == "" || len(l.Text) > 500 || len(l.Who) > 80 || strings.ContainsAny(l.Who, "\n[]") {
			return fmt.Errorf("%w: task line %q", core.ErrInvalid, l.Text)
		}
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(r.PathValue("name"))
	key := strings.ToLower(name)
	if key == "" || len(key) > 100 {
		return fmt.Errorf("%w: a person's name has 1 to 100 characters", core.ErrInvalid)
	}
	ag, err := s.personAgenda(v, name, time.Time{})
	if err != nil {
		return err
	}
	// Only what is on the agenda with this person, and the user's to close.
	open := map[string]agendaEntry{}
	for _, e := range slices.Concat(ag.raise, ag.waiting) {
		if settleable(e, a.user) {
			open[e.it.ID] = e
		}
	}
	for _, id := range in.Done {
		if _, ok := open[id]; !ok {
			return fmt.Errorf("%w: item %s is not an open item of yours on the agenda with %q", core.ErrInvalid, id, name)
		}
	}
	lang := s.lang(r, a.user)
	res := map[string]any{"done": 0}
	if text := strings.TrimSpace(in.Notes); text != "" || len(in.Lines) > 0 {
		if len(in.Lines) > 0 {
			if text != "" {
				text += "\n\n"
			}
			text += "## " + s.t(lang, "tasklines.heading") + "\n\n" + ai.Format(in.Lines, s.t(lang, "tasklines.me"), s.t(lang, "tasklines.open"))
		}
		note := core.Item{ID: s.st.NewID(), Kind: core.KindNote, State: core.StUnsorted, Title: s.talkTitle(lang, name), Body: text}
		if _, err := v.Apply(a.user, core.Op{Via: "web", Type: core.OpCreate, Item: note.ID, Payload: mustJSON(note)}); err != nil {
			return err
		}
		res["note"] = note.ID
	}
	done := 0
	for _, id := range slices.Compact(slices.Sorted(slices.Values(in.Done))) {
		e := open[id]
		if _, err := v.Apply(e.it.Space, core.Op{Via: "web", Type: core.OpTransition, Item: id, BaseRev: e.it.Rev,
			Changes: []core.FieldChange{{Field: "state", New: jsonOf(core.StDone)}}}); err != nil {
			return err
		}
		done++
	}
	res["done"] = done
	m := s.talked(a.user)
	m[key] = s.st.Now()
	if err := s.st.PutUserState(a.user, talkedKey, m); err != nil {
		return err
	}
	return reply(w, res)
}

// canNudge says whether a follow-up can be drafted for the item: an open
// action of the user that waits for someone, or one they gave to someone.
func canNudge(it *core.Item, user string) bool {
	if it.Kind != core.KindAction || finished(it.State) || it.State == core.StTrashed {
		return false
	}
	return it.Owner == user && (it.State == core.StWaiting || it.WaitingOn != "") || it.DelegatedBy == user && it.Owner != user
}

// nudge drafts a follow-up message for something the user waits for. It is
// text to copy: nothing is sent, and nothing is stored unless the user adds
// it to the thread themselves.
//
//	POST /items/{id}/nudge → {text}
func (s *Server) nudge(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	if !canNudge(it, a.user) {
		return fmt.Errorf("%w: item %s is not something you wait for", core.ErrInvalid, it.ID)
	}
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	p, err := s.aiFor(a.user, st.Space)
	if err != nil {
		return err
	}
	if err := gate(st, it, core.ExitAI(p.Local())); err != nil {
		return err
	}
	n := ai.Nudge{Title: it.Title, Body: excerpt(it.Body, 4000), Who: it.WaitingOn}
	if n.Who == "" && it.Owner != a.user {
		n.Who = it.Owner
		if u := s.st.User(it.Owner); u != nil && u.Name != "" {
			n.Who = u.Name
		}
	}
	comments, err := v.Comments(it.Space, it.ID)
	if err != nil {
		return err
	}
	for _, c := range comments {
		if !c.Deleted && strings.TrimSpace(c.Body) != "" {
			n.Thread = append(n.Thread, excerpt(c.Body, 600))
		}
	}
	if len(n.Thread) > 10 {
		n.Thread = n.Thread[len(n.Thread)-10:]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	text, err := ai.DraftNudge(ctx, p, n)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	return reply(w, map[string]string{"text": text})
}
