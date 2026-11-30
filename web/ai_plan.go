package web

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
)

// Planning help, on request: steps for a project, and what looks stale
// before a weekly review. As everywhere, the model proposes and the user
// decides; what the user takes becomes ordinary ops of theirs.

// projectSteps proposes the next steps of a project, or, with add, appends
// the steps the user ticked (and perhaps reworded) to its plan.
//
//	POST /projects/{id}/steps {}                         → {steps: [{title, context?, time?, energy?}]}
//	POST /projects/{id}/steps {add: [{title, …}, …]}     → {added: n, ops: […]}
func (s *Server) projectSteps(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Add []core.NewStep `json:"add"`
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
	if it.Kind != core.KindProject {
		return fmt.Errorf("%w: item %s is a %s, not a project", core.ErrInvalid, it.ID, it.Kind)
	}
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	if in.Add != nil {
		// The user's decision: these steps go into the plan, each waiting
		// for the one before. No model is involved here.
		ops, err := core.PlanSteps(st, it, a.user, in.Add, s.st.NewID)
		if err != nil {
			return err
		}
		logged, err := v.Apply(it.Space, ops...)
		if err != nil {
			return err
		}
		return reply(w, map[string]any{"added": len(ops), "ops": logged})
	}
	p, err := s.aiFor(a.user, st.Space)
	if err != nil {
		return err
	}
	if err := gate(st, it, core.ExitAI(p.Local())); err != nil {
		return err
	}
	pr := ai.Project{Title: it.Title, Body: it.Body}
	skipped := 0
	st.Each(func(x *core.Item) {
		if x.Kind != core.KindAction || !x.ForProject(it.ID) {
			return
		}
		if !mayAI(st, x, p) {
			skipped++ // an action with a stricter mark of its own: its title stays here
			return
		}
		switch x.State {
		case core.StDone:
			pr.Done = append(pr.Done, x.Title)
		case core.StNext, core.StWaiting, core.StPlanned, core.StSomeday:
			pr.Open = append(pr.Open, x.Title)
		}
	})
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	steps, err := ai.SuggestSteps(ctx, p, pr, core.Contexts(st, a.user))
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	return reply(w, map[string]any{"steps": steps, "skipped": skipped})
}

// PrepEntry is one line of the briefing before a weekly review: an item that
// has not moved, why it is listed, and perhaps a proposed decision.
type PrepEntry struct {
	Brief
	Reason   string `json:"reason"` // waiting | stuck | stale | someday
	Days     int    `json:"days"`   // since it last changed
	Decision string `json:"decision,omitempty"`
	Text     string `json:"text,omitempty"`
}

// prepShown is how many entries of one reason the briefing shows; the rest
// is only counted. It is a briefing, not the review.
const prepShown = 10

// reviewPrep lists what looks stale across the user's spaces. The list
// needs no model. Asked with POST, the user's backend adds one proposed
// decision per entry, for the spaces that allow it; nothing is applied.
//
//	GET  /review/prep → {entries: […], totals: {waiting: n, …}}
//	POST /review/prep → the same, with decision and text on entries, and {proposed: n, skipped: n}
func (s *Server) reviewPrep(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	today := s.today()
	var all []core.Stale
	states := map[string]*core.State{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		states[sp.ID] = st
		all = append(all, core.ReviewPrep(st, a.user, today)...)
	}
	core.SortStale(all)
	totals := map[string]int{}
	var shown []core.Stale
	for _, e := range all {
		if totals[e.Reason]++; totals[e.Reason] <= prepShown {
			shown = append(shown, e)
		}
	}
	inboxOld := 0
	for _, st := range states {
		if st.Space.Kind == core.SpacePersonal {
			inboxOld += core.OldInbox(st, today)
		}
	}
	out := map[string]any{"totals": totals, "inbox_old": inboxOld}
	proposed := map[string]ai.Decision{}
	if r.Method == http.MethodPost {
		if p, _, err := s.aiOf(a.user); err != nil {
			return err
		} else if p == nil {
			return &keyError{http.StatusBadRequest, "ai.off", ""}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		// Each space's entries go to the model only if that space allows it.
		ask, skipped := map[string][]ai.StaleEntry{}, 0
		for _, e := range shown {
			st := states[e.Item.Space]
			p, err := s.aiFor(a.user, st.Space)
			if err != nil || !mayAI(st, e.Item, p) {
				skipped++
				continue
			}
			ask[st.Space.ID] = append(ask[st.Space.ID], ai.StaleEntry{ID: e.Item.ID, Reason: e.Reason, Title: e.Item.Title,
				Project: aiTitle(st, e.Item.Project, p), Who: e.Item.WaitingOn, Days: e.Days})
		}
		for _, sp := range v.Spaces() {
			if len(ask[sp.ID]) == 0 {
				continue
			}
			p, err := s.aiFor(a.user, states[sp.ID].Space)
			if err != nil {
				return err
			}
			got, err := ai.SuggestDecisions(ctx, p, ask[sp.ID], core.PrepDecisions)
			if err != nil {
				return s.aiFailed(a.user, err)
			}
			for id, d := range got {
				proposed[id] = d
			}
		}
		out["proposed"], out["skipped"] = len(proposed), skipped
	}
	entries := []PrepEntry{}
	for _, e := range shown {
		d := proposed[e.Item.ID]
		entries = append(entries, PrepEntry{Brief: brief(states[e.Item.Space], e.Item, today, nil), Reason: e.Reason, Days: e.Days,
			Decision: d.Decision, Text: d.Text})
	}
	out["entries"] = entries
	return reply(w, out)
}
