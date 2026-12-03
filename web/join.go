package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// Joining what was handed over with something the receiver has already
// (owner, 2026-12-02: "a way for him to tuck my delegated task to his, so
// that they share the thread and close at the same time"). The one who got a
// copy says "this is already one of mine" and names an open action or
// project of theirs. From then on that item stands in for the copy: the copy
// leaves their lists without the origin being told anything, what they write
// in their item's thread reaches the origin and what the origin writes
// reaches it, and when it is closed the origin is told, as for a copy.
// Nothing of the item but its thread from then on is shared.
//
// Per user this keeps, as user state:
//
//	joined      []join       the copies that one of the user's items stands in for
//	close-with  item → true  given-away actions that close when the other is done

// join is one copy and the item of the same user that stands in for it.
type join struct {
	Copy   string `json:"copy"`
	Item   string `json:"item"`
	Link   string `json:"link"`   // where the copy came from
	Origin string `json:"origin"` // the item's ID over there
}

const joinShown = 12

func (s *Server) joins(user string) []join {
	var out []join
	s.st.GetUserState(user, "joined", &out)
	return out
}

// joinOf returns the join of one of the user's copies.
func (s *Server) joinOf(user, cp string) (join, bool) {
	all := s.joins(user)
	i := slices.IndexFunc(all, func(j join) bool { return j.Copy == cp })
	if i < 0 {
		return join{}, false
	}
	return all[i], true
}

// standsFor lists the joins in which item stands in for a copy.
func (s *Server) standsFor(user, item string) []join {
	return slices.DeleteFunc(s.joins(user), func(j join) bool { return j.Item != item })
}

func (s *Server) setJoins(user string, change func([]join) []join) error {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	return s.st.PutUserState(user, "joined", change(s.joins(user)))
}

// canStandIn says whether x, one of user's items, could stand in for a copy:
// an open action or project that is theirs and did not come from a link
// itself.
func canStandIn(user string, x *core.Item) bool {
	if x.Source.Via == core.ViaHandover || x.Owner != "" && x.Owner != user {
		return false
	}
	switch x.Kind {
	case core.KindAction:
		return x.State == core.StNext || x.State == core.StWaiting || x.State == core.StPlanned || x.State == core.StSomeday
	case core.KindProject:
		return x.State == core.StActive || x.State == core.StSomeday
	}
	return false
}

// openCopy finds the copy a request is about and checks that it is still
// the user's open copy of something handed to them.
func (s *Server) openCopy(v *store.View, user, id string) (*core.Item, error) {
	it, err := v.Find(id)
	if err != nil {
		return nil, err
	}
	if link, _ := fromLink(it); link == "" || it.Source.By != user {
		return nil, fmt.Errorf("%w: item %s was not handed to you", core.ErrInvalid, it.ID)
	}
	if _, joined := s.joinOf(user, it.ID); joined || s.takenFrom(user)[it.ID] || core.HandoverOutcome(core.OutcomeReopened, it.State) != "" {
		return nil, fmt.Errorf("%w: item %s is closed, joined already or was taken back", core.ErrConflict, it.ID)
	}
	return it, nil
}

// joinable answers GET /items/{id}/joinable?q=: the user's open actions and
// projects that could stand in for this copy, by the words typed or, with
// none, those closest to it in meaning.
//
//	→ {items: [Brief]}
func (s *Server) joinable(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	cp, err := s.openCopy(v, a.user, r.PathValue("id"))
	if err != nil {
		return err
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		return fmt.Errorf("%w: a search has up to 200 characters", core.ErrInvalid)
	}
	keep := func(x *core.Item) bool { return x.ID != cp.ID && canStandIn(a.user, x) }
	var found []*core.Item
	seen := map[string]bool{}
	add := func(x *core.Item) {
		if x != nil && !seen[x.ID] && len(found) < joinShown {
			found, seen[x.ID] = append(found, x), true
		}
	}
	states := map[string]*core.State{}
	for _, sp := range v.Spaces() {
		if states[sp.ID], err = v.State(sp.ID); err != nil {
			return err
		}
	}
	if q != "" {
		words := strings.Fields(strings.ToLower(q))
		has := func(text string) bool {
			text = strings.ToLower(text)
			return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
		}
		var title, text []*core.Item
		for _, st := range states {
			st.Each(func(x *core.Item) {
				switch {
				case !keep(x):
				case has(x.Title):
					title = append(title, x)
				case has(x.Title + " " + x.Body):
					text = append(text, x)
				}
			})
		}
		for _, l := range [][]*core.Item{title, text} {
			sort.Slice(l, func(i, j int) bool {
				if !l[i].Updated.Equal(l[j].Updated) {
					return l[i].Updated.After(l[j].Updated)
				}
				return l[i].ID < l[j].ID
			})
			for _, x := range l {
				add(x)
			}
		}
	}
	hits := s.Embed.SimilarTo(v, cp, joinShown, keep).Hits
	if q != "" {
		hits = s.Embed.Search(r.Context(), v, q, joinShown, keep).Hits
	}
	for _, h := range hits {
		if st := states[h.Space]; st != nil {
			add(st.Item(h.ID))
		}
	}
	out := []Brief{}
	for _, x := range found {
		out = append(out, brief(states[x.Space], x, s.today(), nil))
	}
	return reply(w, map[string]any{"items": out})
}

// joinWith answers POST /items/{id}/join {item}: the user's item stands in
// for this copy from now on.
func (s *Server) joinWith(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Item string `json:"item"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	cp, err := s.openCopy(v, a.user, r.PathValue("id"))
	if err != nil {
		return err
	}
	told := map[string]string{}
	s.st.GetUserState(a.user, "handed-in", &told)
	if out := told[cp.ID]; out != "" && out != core.OutcomeReopened {
		return fmt.Errorf("%w: item %s is closed there already (%s)", core.ErrConflict, cp.ID, out)
	}
	own, err := v.Find(in.Item)
	if err != nil {
		return err
	}
	if own.ID == cp.ID || !canStandIn(a.user, own) {
		return fmt.Errorf("%w: item %s (%s, %s) cannot stand in for %s: it must be an open action or project of yours", core.ErrInvalid, own.ID, own.Kind, own.State, cp.ID)
	}
	link, origin := fromLink(cp)
	j := join{Copy: cp.ID, Item: own.ID, Link: link, Origin: origin}
	if err := s.setJoins(a.user, func(all []join) []join { return append(all, j) }); err != nil {
		return err
	}
	undo := func() {
		s.setJoins(a.user, func(all []join) []join { return slices.DeleteFunc(all, func(x join) bool { return x.Copy == cp.ID }) })
	}
	// The copy leaves the lists. Being joined, it reports nothing (onOps).
	for _, to := range []string{core.StDropped, core.StTrashed} {
		if slices.Contains(core.Transitions(cp), to) {
			if _, err := v.Apply(cp.Space, core.Op{Via: "web", Type: core.OpTransition, Item: cp.ID, BaseRev: cp.Rev,
				Changes: []core.FieldChange{{Field: "state", New: mustJSON(to)}}}); err != nil {
				undo()
				return err
			}
			break
		}
	}
	// What was asked for goes into the thread of the item that carries it
	// now, as a line of the user's own: it is no news to them (no notice
	// under "From others") and nothing to send back (quiet).
	from := link
	if id, ok := localUser(link); ok {
		if u := s.st.User(id); u != nil && u.Name != "" {
			from = u.Name
		}
	}
	text := s.st.NewID()
	s.quiet.Store(text, true)
	if _, err := v.Apply(own.Space, core.Op{ID: text, Via: "web", Type: core.OpComment, Item: own.ID,
		Payload: mustJSON(core.Comment{Body: "↪ joined with what " + from + " gave you:\n\n" + handText(cp)})}); err != nil {
		s.quiet.Delete(text)
		return err
	}
	// Notices about the copy point at something that is gone from the lists.
	if all, err := v.Notifications(); err == nil {
		for _, n := range all {
			if n.Item == cp.ID && !n.Dismissed {
				v.Dismiss(n.Seq)
			}
		}
	}
	s.queueNote(a.user, link, linkNote{ID: "j-" + cp.ID, Origin: origin, To: noteToOrigin, Kind: noteComment,
		Text: "↪ tracked there with a task of their own. What is written in its thread from now on arrives here, and you are told when it is closed."})
	return reply(w, map[string]string{"item": own.ID})
}

// unjoin answers POST /items/{id}/unjoin: the item no longer stands in for
// anything handed to the user. Each origin is told that it came back.
func (s *Server) unjoin(w http.ResponseWriter, r *http.Request, a actor) error {
	_, it, _, err := s.growing(r, a)
	if err != nil {
		return err
	}
	mine := s.standsFor(a.user, it.ID)
	if len(mine) == 0 {
		return fmt.Errorf("%w: item %s stands in for nothing", core.ErrConflict, it.ID)
	}
	if err := s.setJoins(a.user, func(all []join) []join { return slices.DeleteFunc(all, func(x join) bool { return x.Item == it.ID }) }); err != nil {
		return err
	}
	for _, j := range mine {
		if was := s.setTold(a.user, j.Copy, core.OutcomeHandedBack); was == core.OutcomeDone || was == core.OutcomeDropped {
			s.setTold(a.user, j.Copy, was) // closed already: nothing to give back
			continue
		}
		s.queueNote(a.user, j.Link, linkNote{ID: "u-" + j.Copy, Origin: j.Origin, To: noteToOrigin, Kind: noteOutcome,
			Outcome: core.OutcomeHandedBack, Text: "No longer tracked with a task there."})
	}
	return reply(w, map[string]bool{"ok": true})
}

// joinedOps tells the origins an item stands in for what happened to it: a
// line its user wrote in the thread, and what became of it (onOps).
func (s *Server) joinedOps(op core.Op, it *core.Item) {
	for _, user := range slices.Compact([]string{op.Actor, it.Owner}) {
		if user == "" || user == core.System {
			continue
		}
		for _, j := range s.standsFor(user, it.ID) {
			if op.Type == core.OpComment {
				var c core.Comment
				if op.Actor == user && json.Unmarshal(op.Payload, &c) == nil && strings.TrimSpace(c.Body) != "" {
					s.queueNote(user, j.Link, linkNote{ID: "c-" + c.ID + "-" + j.Origin, Origin: j.Origin, To: noteToOrigin, Kind: noteComment, Text: c.Body, By: writtenBy(op, c)})
				}
				continue
			}
			if out := s.report(user, j.Copy, it.State); out != "" {
				s.queueNote(user, j.Link, linkNote{ID: "o-" + op.ID + "-" + j.Origin, Origin: j.Origin, To: noteToOrigin, Kind: noteOutcome, Outcome: out})
			}
		}
	}
}

// closesWith says whether the user's given-away action closes by itself
// when the other reports theirs done.
func (s *Server) closesWith(user, item string) bool {
	m := map[string]bool{}
	s.st.GetUserState(user, "close-with", &m)
	return m[item]
}

// setCloseWith answers POST /items/{id}/close-with {on}: whether this
// given-away action closes when the other is done with theirs. It is a rule
// the user sets per action; without it "done" over there changes nothing
// here (invariant 2).
func (s *Server) setCloseWith(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	_, it, _, err := s.growing(r, a)
	if err != nil {
		return err
	}
	if in.On && s.handedNow(a.user, it) == "" {
		return fmt.Errorf("%w: item %s is not given to anyone", core.ErrConflict, it.ID)
	}
	s.linkMu.Lock()
	m := map[string]bool{}
	s.st.GetUserState(a.user, "close-with", &m)
	if delete(m, it.ID); in.On {
		m[it.ID] = true
	}
	err = s.st.PutUserState(a.user, "close-with", m)
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	// They are done already: the rule holds from the moment it is set.
	if v, err := s.st.View(a.user); err == nil && in.On {
		if thread, err := v.Comments(it.Space, it.ID); err == nil {
			if what, _ := core.CameBack(thread); what == core.AgentDone {
				if err := s.closeWith(v, a.user, it.ID); err != nil {
					return err
				}
			}
		}
	}
	return reply(w, map[string]bool{"close_with": in.On})
}

// closeWith finishes a given-away action whose other side reported done, if
// its owner set that rule.
func (s *Server) closeWith(v *store.View, user, id string) error {
	it, err := v.Find(id)
	if err != nil || !s.closesWith(user, id) || !slices.Contains(core.Transitions(it), core.StDone) {
		return err
	}
	_, err = v.Apply(it.Space, core.Op{Via: core.ViaLink, Type: core.OpTransition, Item: id, BaseRev: it.Rev,
		Changes: []core.FieldChange{{Field: "state", Old: mustJSON(it.State), New: mustJSON(core.StDone)}}})
	return err
}
