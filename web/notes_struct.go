package web

import (
	"context"
	"hash/fnv"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web/find"
	"github.com/fiber/gtd/web/structure"
	"github.com/fiber/gtd/wizard"
)

// Structure for a pile of notes: what is related to the note one reads,
// links that could be made between notes, a map of what the notes are
// about, notes with nothing in them, and a model's proposal for headings.
//
// Everything is the viewing user's own: it looks at the notes of the spaces
// they are in, and nothing is changed except by an op they make. Text of a
// note kept behind the PIN is neither shown nor searched for links unless
// their session has unlocked it; no text goes to a model except through the
// restriction gate. The pure parts are in web/structure and embed/map.go.

const (
	relatedNotesMax = 8
	mapMaxNotes     = 2000 // the most recently changed
	linksPassMax    = 100  // notes listed in the bulk pass
	nearMax         = 50   // pairs of nearly-the-same notes listed
)

// notesCache keeps, per user, what is costly to work out and only changes
// when notes do: the index of titles, the link suggestions, the map.
type notesCache struct {
	mu    sync.Mutex
	users map[string]*userNotes
	// The maps, by user and whether archived notes are on them, and the
	// ones being drawn.
	maps    map[string]*noteMap
	drawing map[string]chan struct{}
}

type userNotes struct {
	sig   uint64
	index *structure.Index
	space map[string]string // note → its space, for the rule about targets

	passSig  uint64
	passOpen bool
	pass     []linkPass
}

// allNotes returns the viewer's notes that are not in the trash, with a
// signature that changes whenever one of them does.
func allNotes(v *store.View) (notes []*core.Item, states map[string]*core.State, sig uint64) {
	states = map[string]*core.State{}
	h := fnv.New64a()
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			continue
		}
		states[sp.ID] = st
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindNote && it.State != core.StTrashed {
				notes = append(notes, it)
			}
		})
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].ID < notes[j].ID })
	for _, it := range notes {
		h.Write([]byte(it.ID))
		h.Write([]byte{byte(it.Rev), byte(it.Rev >> 8), byte(it.Rev >> 16), byte(it.Rev >> 24), 0})
		h.Write([]byte(it.State))
	}
	return notes, states, h.Sum64()
}

// docOf is a note as link suggestions see it. With body unset its text is
// not looked at (a note behind the PIN).
func docOf(it *core.Item, body bool) structure.Doc {
	d := structure.Doc{ID: it.ID, Title: it.Title}
	if body {
		d.Body = it.Body
	}
	if name, _ := it.Imported["filename"].(string); name != "" {
		d.Names = append(d.Names, strings.TrimSuffix(strings.TrimSuffix(name, ".markdown"), ".md"))
	}
	return d
}

// notesOf returns the user's cache entry, current for these notes.
func (s *Server) notesOf(user string, notes []*core.Item, sig uint64) *userNotes {
	c := &s.notesCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.users == nil {
		c.users = map[string]*userNotes{}
	}
	u := c.users[user]
	if u == nil || u.sig != sig {
		docs := make([]structure.Doc, len(notes))
		space := map[string]string{}
		for i, it := range notes {
			docs[i] = docOf(it, false)
			space[it.ID] = it.Space
		}
		u = &userNotes{sig: sig, index: structure.NewIndex(docs), space: space}
		c.users[user] = u
	}
	return u
}

// mayLink is the rule about which note a note may be offered a link to:
// one of the same space, or any the user can read when the linking note is
// in their own space. A shared note pointing into someone's private space
// would be a dead link for everyone else.
func mayLink(user string, from *core.Item, space map[string]string) func(string) bool {
	return func(target string) bool {
		sp, ok := space[target]
		return ok && (sp == from.Space || from.Space == user)
	}
}

// readOnly says whether a note's text cannot be changed in gtd because it
// follows a file of a document source (core.Tracked): the file is the
// original. Such a note gets no link made in it and no new structure; the
// bulk pass lists it as "would need changing at the source".
func readOnly(it *core.Item) bool { return it.Follows() }

var errReadOnly = &keyError{http.StatusConflict, "note.read_only", ""}

// ---- related notes (on a note's page) ----

// relatedNote is a note close in meaning to the one shown.
type relatedNote struct {
	Brief
	Written string `json:"written"` // the day it was written
	// Close: how close, in three steps (3 = says nearly the same).
	Close int `json:"close"`
	// Snippet is the passage of it that is closest, and At where that
	// passage is in its text (search.go).
	Snippet []find.Seg `json:"snippet,omitempty"`
	At      *int       `json:"at,omitempty"`
}

// closeness turns a similarity into three steps: 3 from the threshold at
// which two texts count as saying the same, 2 from the one at which a
// project is suggested for a capture, 1 below.
func closeness(score, suggest, dup float32) int {
	switch {
	case score >= dup:
		return 3
	case score >= suggest:
		return 2
	}
	return 1
}

// relatedNotes fills the note's page: the notes closest in meaning that are
// not linked with it already, and what it links to.
func (s *Server) relatedNotes(v *store.View, it *core.Item, hits []embed.Hit, linked map[string]bool, today string) (related []relatedNote, linksTo []Named) {
	related, linksTo = []relatedNote{}, []Named{}
	for _, id := range structure.LinksTo(it.Body) {
		if x, err := v.Find(id); err == nil && x.State != core.StTrashed {
			linksTo = append(linksTo, Named{x.ID, x.Title, x.State, x.Owner, x.Kind})
			linked[id] = true
		}
	}
	names := map[string]string{}
	for _, sp := range v.Spaces() {
		names[sp.ID] = sp.Name
	}
	state := stateCache(v)
	for _, h := range hits {
		if len(related) == relatedNotesMax {
			break
		}
		x, err := v.Item(h.Space, h.ID)
		if err != nil || x.Kind != core.KindNote || linked[x.ID] {
			continue
		}
		st := state(x.Space)
		if st == nil {
			continue
		}
		b := brief(st, x, today, nil)
		b.SpaceName, b.Excerpt = names[x.Space], excerpt(openBody(st, x), 140)
		rn := relatedNote{Brief: b, Written: x.Created.Format(time.DateOnly), Close: closeness(h.Score, s.Embed.SuggestThreshold, s.Embed.DupThreshold)}
		rn.Snippet, rn.At = s.passageSnippet(st, x, h.Passage, nil)
		related = append(related, rn)
	}
	return related, linksTo
}

// seeAlso links the note to another under a "See also" heading at its end.
// It is the user's own patch of the body.
//
//	POST /items/{id}/seealso {to}
func (s *Server) seeAlso(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		To string `json:"to"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	to, err := v.Find(in.To)
	if err != nil {
		return err
	}
	if s.veiled(r, v, it) {
		return errNoteLocked
	}
	if readOnly(it) {
		return errReadOnly
	}
	if to.ID == it.ID || to.State == core.StTrashed || to.Space != it.Space && it.Space != a.user {
		return &keyError{http.StatusBadRequest, "note.link_not_here", "to"}
	}
	next, ok := structure.SeeAlso(it.Body, to.ID, s.t(s.lang(r, a.user), "note.see_also"))
	if !ok {
		return &keyError{http.StatusConflict, "note.linked_already", "to"}
	}
	ops, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev,
		Changes: []core.FieldChange{{Field: "body", Old: jsonOf(it.Body), New: jsonOf(next)}}})
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"ops": ops})
}

// ---- suggested links ----

// suggestedLink is one suggested link, as the page shows it.
type suggestedLink struct {
	Target string `json:"target"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Before string `json:"before"`
	Match  string `json:"match"`
	After  string `json:"after"`
}

// linkPass is a note with links to make, in the bulk pass.
type linkPass struct {
	Brief
	Count    int  `json:"count"`
	ReadOnly bool `json:"read_only,omitempty"` // would need changing at the source
}

// suggestionsFor returns the links that could be made in one note.
func (s *Server) suggestionsFor(v *store.View, user string, it *core.Item, u *userNotes) []structure.Suggestion {
	return u.index.Suggest(docOf(it, true), mayLink(user, it, u.space))
}

// noteLinks lists the links suggested for a note, or makes the chosen ones.
//
//	GET  /items/{id}/links            → {suggestions: [...], locked}
//	POST /items/{id}/links {targets}  → {linked: n, ops}
func (s *Server) noteLinks(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	locked := s.veiled(r, v, it)
	notes, _, sig := allNotes(v)
	u := s.notesOf(a.user, notes, sig)
	var sugg []structure.Suggestion
	if !locked && it.Kind == core.KindNote && it.State != core.StTrashed {
		sugg = s.suggestionsFor(v, a.user, it, u)
	}
	if r.Method == "GET" {
		out := []suggestedLink{}
		for _, sg := range sugg {
			t, err := v.Find(sg.Target)
			if err != nil {
				continue
			}
			before, match, after := structure.Passage(it.Body, sg, 60)
			out = append(out, suggestedLink{sg.Target, t.Title, sg.Kind, before, match, after})
		}
		return reply(w, map[string]any{"suggestions": out, "locked": locked})
	}
	var in struct {
		Targets []string `json:"targets"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if locked {
		return errNoteLocked
	}
	if readOnly(it) {
		return errReadOnly
	}
	sugg = slices.DeleteFunc(sugg, func(sg structure.Suggestion) bool { return !slices.Contains(in.Targets, sg.Target) })
	if len(sugg) == 0 {
		return &keyError{http.StatusConflict, "note.links_gone", ""} // the note changed meanwhile
	}
	next := structure.Apply(it.Body, sugg)
	ops, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev,
		Changes: []core.FieldChange{{Field: "body", Old: jsonOf(it.Body), New: jsonOf(next)}}})
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"linked": len(sugg), "ops": ops})
}

// linksPass lists the notes in which links could be made, the ones with
// the most first. Notes behind the PIN are looked at only in a session
// that has unlocked them; archived notes are left alone.
//
//	GET /notes/links → {notes: [{…brief, count}], total, more}
func (s *Server) linksPass(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	open := s.notesOpen(r)
	notes, states, sig := allNotes(v)
	u := s.notesOf(a.user, notes, sig)
	s.notesCache.mu.Lock()
	pass, fresh := u.pass, u.pass != nil && u.passSig == sig && u.passOpen == open
	s.notesCache.mu.Unlock()
	if !fresh {
		pass = []linkPass{}
		today := s.today()
		for _, it := range notes {
			if it.State == core.StArchived || !open && core.Locked(states[it.Space], it) {
				continue
			}
			if n := len(s.suggestionsFor(v, a.user, it, u)); n > 0 {
				pass = append(pass, linkPass{brief(states[it.Space], it, today, nil), n, readOnly(it)})
			}
		}
		sort.SliceStable(pass, func(i, j int) bool {
			if pass[i].Count != pass[j].Count {
				return pass[i].Count > pass[j].Count
			}
			return pass[i].ID < pass[j].ID
		})
		s.notesCache.mu.Lock()
		u.pass, u.passSig, u.passOpen = pass, sig, open
		s.notesCache.mu.Unlock()
	}
	total := 0
	for _, p := range pass {
		total += p.Count
	}
	out := pass
	if len(out) > linksPassMax {
		out = out[:linksPassMax]
	}
	return reply(w, map[string]any{"notes": out, "total": total, "more": len(pass) - len(out)})
}

// ---- the map ----

type mapNote struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	State string  `json:"state"`
	X     float32 `json:"x"`
	Y     float32 `json:"y"`
	Group int     `json:"group"`
	// Size: how much text it has, in three steps.
	Size int  `json:"size"`
	Veil bool `json:"veil,omitempty"`
}

type mapGroup struct {
	// Label: the words that mark the group's titles off from the others'.
	Label string `json:"label"`
	Loose bool   `json:"loose,omitempty"` // the notes that fit nowhere
	Count int    `json:"count"`
}

type noteMap struct {
	sig    uint64
	State  string     `json:"state"` // of the similarity index
	Notes  []mapNote  `json:"notes"`
	Groups []mapGroup `json:"groups"`
	Total  int        `json:"total"`  // notes there are
	Cut    int        `json:"cut"`    // left out because there are too many
	Unread int        `json:"unread"` // not placed: the index has no vector for them yet
	// Drawing: a new map is being worked out; what is here is the one
	// before it (or nothing yet).
	Drawing bool `json:"drawing,omitempty"`
}

// mapSig changes whenever the notes or the index do.
func (s *Server) mapSig(sig uint64) uint64 {
	st := s.Embed.Status()
	return sig ^ uint64(st.Vectors)<<20 ^ uint64(len(st.State))<<8
}

// buildMap lays out the user's notes.
func (s *Server) buildMap(v *store.View, archived bool) *noteMap {
	notes, states, sig := allNotes(v)
	var pick []*core.Item
	for _, it := range notes {
		if archived || it.State != core.StArchived {
			pick = append(pick, it)
		}
	}
	m := &noteMap{sig: s.mapSig(sig), Notes: []mapNote{}, Groups: []mapGroup{}, Total: len(pick)}
	if len(pick) > mapMaxNotes {
		sort.SliceStable(pick, func(i, j int) bool { return pick[i].Updated.After(pick[j].Updated) })
		m.Cut = len(pick) - mapMaxNotes
		pick = pick[:mapMaxNotes]
	}
	layout := s.Embed.MapOf(v, pick)
	m.State = layout.State
	byID := map[string]*core.Item{}
	for _, it := range pick {
		byID[it.ID] = it
	}
	today := s.today()
	titles := make([][]string, len(layout.Groups))
	for _, p := range layout.Items {
		it := byID[p.ID]
		veil := brief(states[it.Space], it, today, nil).Veil || it.Confidential
		size := 1
		if n := len(it.Body); n >= 2000 {
			size = 3
		} else if n >= 400 {
			size = 2
		}
		m.Notes = append(m.Notes, mapNote{ID: it.ID, Title: it.Title, State: it.State, X: p.X, Y: p.Y, Group: p.Group, Size: size, Veil: veil})
		if !veil { // a title one hides from onlookers does not name a group on screen
			titles[p.Group] = append(titles[p.Group], it.Title)
		}
	}
	labels := structure.Labels(titles, 3)
	for g, lg := range layout.Groups {
		m.Groups = append(m.Groups, mapGroup{Label: labels[g], Loose: lg.Loose, Count: len(lg.IDs)})
	}
	m.Unread = len(pick) - len(layout.Items)
	return m
}

// mapFor returns the user's map. A map that is not current is worked out
// in the background: the request waits a moment for it (a few hundred
// notes are done by then) and otherwise answers with the map before it,
// marked as being drawn.
func (s *Server) mapFor(v *store.View, user string, archived bool) *noteMap {
	_, _, sig := allNotes(v)
	sig = s.mapSig(sig)
	key := user + map[bool]string{true: "/all", false: "/open"}[archived]
	c := &s.notesCache
	c.mu.Lock()
	if c.maps == nil {
		c.maps, c.drawing = map[string]*noteMap{}, map[string]chan struct{}{}
	}
	if m := c.maps[key]; m != nil && m.sig == sig {
		c.mu.Unlock()
		return m
	}
	done := c.drawing[key]
	if done == nil {
		done = make(chan struct{})
		c.drawing[key] = done
		go func() {
			var m *noteMap
			if bv, err := s.st.View(user); err == nil {
				m = s.buildMap(bv, archived)
			}
			c.mu.Lock()
			if m != nil {
				c.maps[key] = m
			}
			delete(c.drawing, key)
			c.mu.Unlock()
			close(done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.maps[key]
	if m == nil {
		return &noteMap{State: s.Embed.Status().State, Notes: []mapNote{}, Groups: []mapGroup{}, Drawing: true}
	}
	if m.sig != sig {
		// Either the one before, or one drawn from notes that changed while
		// it was drawn: the page asks again.
		old := *m
		old.Drawing = c.drawing[key] != nil
		return &old
	}
	return m
}

// notesMap answers the Map page.
//
//	GET /notes/map?archived=1 → {state, notes: [...], groups: [...], total, cut, unread, drawing}
func (s *Server) notesMap(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	return reply(w, s.mapFor(v, a.user, r.URL.Query().Get("archived") == "1"))
}

// nameGroups asks the user's backend for a short name for each group of
// the map, from titles only. A title that may not go to that backend is not
// sent; such notes are counted.
//
//	POST /notes/map/names?archived=1 → {names: {"<group>": "…"}, skipped}
func (s *Server) nameGroups(w http.ResponseWriter, r *http.Request, a actor) error {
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
	m := s.mapFor(v, a.user, r.URL.Query().Get("archived") == "1")
	titles := make([][]string, len(m.Groups))
	skipped := 0
	for _, n := range m.Notes {
		it, err := v.Find(n.ID)
		if err != nil {
			continue
		}
		st, err := v.State(it.Space)
		if err != nil || m.Groups[n.Group].Loose {
			continue
		}
		if !st.Space.AIAllows(p.Local()) || !mayAI(st, it, p) {
			skipped++ // this space's titles, or this note's, stay where they are
			continue
		}
		titles[n.Group] = append(titles[n.Group], it.Title)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	names, err := ai.NameClusters(ctx, p, titles)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	return reply(w, map[string]any{"names": names, "skipped": skipped})
}

// ---- structure for one note ----

// proposeStructure asks the user's backend to give a note headings and
// lists. The proposal is checked before it is shown: it must say what the
// note says, no less and no more (structure.Preserved). Nothing is stored;
// the user takes it over with an ordinary patch of the body.
//
//	POST /items/{id}/structure → {body, body_summary, html_before, html_after, html_summary}
//	                           | {discarded: "missing"|"added", n} | {unchanged: true}
func (s *Server) proposeStructure(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	lang := s.lang(r, a.user)
	switch {
	case it.Kind != core.KindNote || strings.TrimSpace(it.Body) == "":
		return &keyError{http.StatusBadRequest, "note.structure_none", ""}
	case s.veiled(r, v, it):
		return errNoteLocked
	case len(it.Body) > ai.MaxStructure:
		return &keyError{http.StatusBadRequest, "note.structure_long", ""}
	}
	p, err := s.aiFor(a.user, st.Space)
	if err != nil {
		return err
	}
	if err := gate(st, it, core.ExitAI(p.Local())); err != nil {
		return err // told in the user's words by the handler wrapper
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	text, summary, err := ai.ProposeStructure(ctx, p, it.Title, it.Body)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	missing, added := structure.Preserved(it.Body, text)
	switch {
	case len(missing) > 0:
		return reply(w, map[string]any{"discarded": "missing", "n": len(missing)})
	case len(added) > 0:
		return reply(w, map[string]any{"discarded": "added", "n": len(added)})
	case strings.TrimSpace(text) == strings.TrimSpace(it.Body):
		return reply(w, map[string]any{"unchanged": true})
	}
	tk := s.tokensFor(v, it, lang)
	out := map[string]any{"body": text, "html_before": renderMarkdown(it.Body, tk), "html_after": renderMarkdown(text, tk)}
	if summary != "" {
		// The one thing that is new, marked as such.
		with := "> **" + s.t(lang, "note.summary_by_ai") + "** " + summary + "\n\n" + text
		out["body_summary"], out["html_summary"] = with, renderMarkdown(with, tk)
	}
	return reply(w, out)
}

// ---- thin notes ----

const thinKeepKey = "thin-keep" // user state: ids of notes the user said are fine

// thinView is a note with little in it, as the page shows it.
type thinView struct {
	Brief
	Reason string `json:"reason"`
	Words  int    `json:"words"`
	Of     *Named `json:"of,omitempty"` // duplicate: the older note
	// Flags: why one may want to keep it anyway (tasks, thread, files,
	// linked, filed). A note with any of them is never pre-ticked.
	Flags []string `json:"flags"`
	Pre   bool     `json:"pre,omitempty"` // ticked from the start: nothing in it at all
}

type nearView struct {
	A Brief `json:"a"`
	B Brief `json:"b"`
}

// thinNotes lists the notes with little or nothing in them, and pairs of
// notes that say nearly the same.
//
//	GET /notes/thin → {min_words, thin: [...], near: [...], near_state, kept}
func (s *Server) thinNotes(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	notes, states, _ := allNotes(v)
	var kept []string
	s.st.GetUserState(a.user, thinKeepKey, &kept)
	linkedFrom := map[string]int{}
	for _, sp := range v.Spaces() { // links from anything, not only from notes
		if st := states[sp.ID]; st != nil {
			st.Each(func(it *core.Item) {
				if it.State != core.StTrashed {
					for _, id := range structure.LinksTo(it.Body) {
						linkedFrom[id]++
					}
				}
			})
		}
	}
	byID := map[string]*core.Item{}
	var judged []structure.Note
	var open []*core.Item
	for _, it := range notes {
		if it.State == core.StArchived {
			continue // put away already
		}
		byID[it.ID] = it
		open = append(open, it)
		judged = append(judged, structure.Note{ID: it.ID, Title: it.Title, Body: it.Body, Created: it.Created, Attachments: len(it.Attachments)})
	}
	today := s.today()
	names := map[string]string{}
	for _, sp := range v.Spaces() {
		names[sp.ID] = sp.Name
	}
	view := func(it *core.Item) Brief {
		b := brief(states[it.Space], it, today, nil)
		b.SpaceName, b.Excerpt = names[it.Space], excerpt(openBody(states[it.Space], it), 120)
		return b
	}
	thin := []thinView{}
	isThin := map[string]bool{}
	for _, th := range structure.Judge(judged) {
		it := byID[th.ID]
		isThin[it.ID] = true
		if slices.Contains(kept, it.ID) {
			continue
		}
		tv := thinView{Brief: view(it), Reason: th.Reason, Words: th.Words, Flags: []string{}}
		if o := byID[th.Of]; o != nil {
			tv.Of = &Named{o.ID, o.Title, o.State, o.Owner, o.Kind}
		}
		if len(wizard.TaskLines(it.Body)) > 0 {
			tv.Flags = append(tv.Flags, "tasks")
		}
		if n, _ := v.CommentCount(it.Space, it.ID); n > 0 {
			tv.Flags = append(tv.Flags, "thread")
		}
		if len(it.Attachments) > 0 {
			tv.Flags = append(tv.Flags, "files")
		}
		if linkedFrom[it.ID] > 0 {
			tv.Flags = append(tv.Flags, "linked")
		}
		if it.Project != "" || it.Area != "" {
			tv.Flags = append(tv.Flags, "filed")
		}
		tv.Pre = th.Reason == structure.ThinEmpty && len(tv.Flags) == 0
		thin = append(thin, tv)
	}
	// Nearly the same: among the notes that are not thin themselves.
	var full []*core.Item
	for _, it := range open {
		if !isThin[it.ID] && !slices.Contains(kept, it.ID) {
			full = append(full, it)
		}
	}
	near := []nearView{}
	pairs, _, state := s.Embed.Near(v, full, s.dupThreshold(), nearMax)
	for _, p := range pairs {
		near = append(near, nearView{view(p[0]), view(p[1])})
	}
	return reply(w, map[string]any{"min_words": structure.MinWords, "thin": thin, "near": near, "near_state": state, "kept": len(kept)})
}

func (s *Server) dupThreshold() float32 {
	if s.Embed == nil {
		return 1
	}
	return s.Embed.DupThreshold
}

// keepThin remembers that a note is fine as it is, so that it does not come
// back on the list; with keep false, or for all with DELETE, it forgets.
//
//	PUT /notes/thin/keep {id, keep} · DELETE /notes/thin/keep
func (s *Server) keepThin(w http.ResponseWriter, r *http.Request, a actor) error {
	var kept []string
	if r.Method == "DELETE" {
		if err := s.st.DeleteUserState(a.user, thinKeepKey); err != nil {
			return err
		}
		return reply(w, map[string]int{"kept": 0})
	}
	var in struct {
		ID   string `json:"id"`
		Keep bool   `json:"keep"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	if _, err := v.Find(in.ID); err != nil {
		return err
	}
	s.st.GetUserState(a.user, thinKeepKey, &kept)
	kept = slices.DeleteFunc(kept, func(id string) bool { return id == in.ID })
	if in.Keep {
		kept = append(kept, in.ID)
	}
	if len(kept) > 5000 {
		kept = kept[len(kept)-5000:]
	}
	if err := s.st.PutUserState(a.user, thinKeepKey, kept); err != nil {
		return err
	}
	return reply(w, map[string]int{"kept": len(kept)})
}
