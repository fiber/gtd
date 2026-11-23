package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/wizard"
)

// AI on demand (DECISIONS: "ad-hoc AI buttons"). Nothing here runs by
// itself: every call is a user pressing a button on one item, and what
// comes back is a proposal that changes nothing until the user accepts it
// (invariant 2).
//
// aiFor is the one gate between a space's text and a model (Q-11): every
// function that sends text to the backend gets its provider from here.

// aiFor returns the generation backend for text of a space, or why there is
// none: no backend configured, or the space's policy does not allow it.
func (s *Server) aiFor(user string, sp *core.Space) (ai.Provider, error) {
	p, _, err := s.aiOf(user)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, &keyError{http.StatusBadRequest, "ai.off", ""}
	}
	if !sp.AIAllows(p.Local()) {
		return nil, &keyError{http.StatusForbidden, "ai.policy", ""}
	}
	return p, nil
}

// aiFailed turns a backend's failure into what the user is told, and writes
// the backend's own words to the server's log: the user sees which kind of
// failure it is, the operator sees why.
func (s *Server) aiFailed(user string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err // the user left; nobody is there to tell
	}
	log.Printf("gtd: ai: asked by %s: %v", user, err)
	switch {
	case errors.Is(err, ai.ErrQuota):
		return &keyError{http.StatusBadGateway, "ai.quota", ""}
	case errors.Is(err, ai.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return &keyError{http.StatusBadGateway, "ai.unavailable", ""}
	case errors.Is(err, ai.ErrKey):
		return &keyError{http.StatusBadGateway, "ai.key", ""}
	case errors.Is(err, ai.ErrModel):
		return &keyError{http.StatusBadGateway, "ai.model", ""}
	case errors.Is(err, ai.ErrRefused):
		return &keyError{http.StatusBadGateway, "ai.refused", ""}
	}
	return &keyError{http.StatusBadGateway, "ai.failed", ""}
}

// userAI is a user's own generation backend (user state "ai"): their
// provider, their key, their bill. It is a secret like a token: never sent
// back to the client, and not exported.
type userAI struct {
	Provider string `json:"provider"`
	APIKey   string `json:"api_key"`
	Model    string `json:"model,omitempty"`
}

const userAIKey = "ai"

// aiOf returns the backend a user's AI buttons use: their own if they have
// set one up (own is true), otherwise the server's, which may be nil.
func (s *Server) aiOf(user string) (p ai.Provider, own bool, err error) {
	var cfg userAI
	if !s.st.GetUserState(user, userAIKey, &cfg) {
		return s.AI, false, nil
	}
	build := s.NewAI
	if build == nil {
		build = ai.New
	}
	p, err = build(ai.Options{Provider: cfg.Provider, APIKey: cfg.APIKey, Model: cfg.Model})
	if err != nil {
		return nil, true, fmt.Errorf("user %s: own AI setup: %w", user, err)
	}
	return p, true, nil
}

// setUserAI stores or removes the user's own backend.
//
//	PUT /me/ai {provider, api_key, model}   api_key may be empty to keep the stored one
//	DELETE /me/ai
func (s *Server) setUserAI(w http.ResponseWriter, r *http.Request, a actor) error {
	if r.Method == "DELETE" {
		if err := s.st.DeleteUserState(a.user, userAIKey); err != nil {
			return err
		}
		return reply(w, s.aiInfo(a.user))
	}
	var in, old userAI
	if err := body(r, &in); err != nil {
		return err
	}
	in.Provider, in.APIKey, in.Model = strings.ToLower(strings.TrimSpace(in.Provider)), strings.TrimSpace(in.APIKey), strings.TrimSpace(in.Model)
	if in.APIKey == "" && s.st.GetUserState(a.user, userAIKey, &old) && old.Provider == in.Provider {
		in.APIKey = old.APIKey
	}
	if in.Provider != "anthropic" && in.Provider != "gemini" {
		return &keyError{http.StatusBadRequest, "ai.own.provider", "provider"}
	}
	if in.APIKey == "" || len(in.APIKey) > 500 || len(in.Model) > 100 {
		return &keyError{http.StatusBadRequest, "ai.own.key", "api_key"}
	}
	if err := s.st.PutUserState(a.user, userAIKey, in); err != nil {
		return err
	}
	return reply(w, s.aiInfo(a.user))
}

// taskLines proposes task lines for an item's text, or, with accept, appends
// the ones the user ticked to its body.
//
//	POST /items/{id}/tasklines {}                 → {lines: [{who, text, quote}]}
//	POST /items/{id}/tasklines {accept: [...]}    → {added: n}
func (s *Server) taskLines(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Accept []ai.TaskLine `json:"accept"`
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
	if it.Confidential {
		return &keyError{http.StatusForbidden, "note.confidential_ai", ""} // its text goes to no model
	}
	lang := s.lang(r, a.user)
	if in.Accept != nil {
		if s.veiled(r, v, it) {
			return errNoteLocked // "no sharing" is changed only where it is unlocked
		}
		// The user's decision: these lines go into the note. They come from
		// the user's own request, so no model is involved here.
		if len(in.Accept) == 0 || len(in.Accept) > 100 {
			return fmt.Errorf("%w: want 1 to 100 lines to add", core.ErrInvalid)
		}
		for _, l := range in.Accept {
			if strings.TrimSpace(l.Text) == "" || len(l.Text) > 500 || len(l.Who) > 80 || strings.ContainsAny(l.Who, "\n[]") {
				return fmt.Errorf("%w: task line %q", core.ErrInvalid, l.Text)
			}
		}
		lines := ai.Format(in.Accept, s.t(lang, "tasklines.me"), s.t(lang, "tasklines.open"))
		next := strings.TrimRight(it.Body, "\n")
		if next != "" {
			next += "\n\n"
		}
		next += "## " + s.t(lang, "tasklines.heading") + "\n\n" + lines
		op := core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev,
			Changes: []core.FieldChange{{Field: "body", Old: jsonOf(it.Body), New: jsonOf(next)}}}
		if _, err := v.Apply(it.Space, op); err != nil {
			return err
		}
		return reply(w, map[string]int{"added": len(in.Accept)})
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
	if strings.TrimSpace(it.Body) == "" {
		return reply(w, map[string]any{"lines": []ai.TaskLine{}})
	}
	u := s.st.User(a.user)
	names := append([]string{}, u.Aliases...)
	if u.Name != "" {
		names = append(names, u.Name)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	lines, err := ai.SuggestTaskLines(ctx, p, it.Title, it.Body, names)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	if lines == nil {
		lines = []ai.TaskLine{}
	}
	return reply(w, map[string]any{"lines": lines})
}

// suggestLabels proposes place, time and energy for the user's next actions
// that have no place, for Engage's pass. It changes nothing: the user accepts
// per action. Spaces whose AI setting does not allow the user's backend are
// left out and counted.
//
//	POST /engage/suggest → {labels: {<item>: {context?, time?, energy?}}, skipped: n}
func (s *Server) suggestLabels(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	if p, _, err := s.aiOf(a.user); err != nil {
		return err
	} else if p == nil {
		return &keyError{http.StatusBadRequest, "ai.off", ""}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	today := s.today()
	labels, skipped := map[string]ai.Label{}, 0
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		items := core.Unplaced(core.Engage(st, a.user, today, core.EngageFilter{}))
		if len(items) == 0 {
			continue
		}
		p, err := s.aiFor(a.user, st.Space)
		if err != nil {
			skipped += len(items) // this space's text stays where it is
			continue
		}
		// Item by item: what is restricted for this backend stays here.
		all := len(items)
		items = slices.DeleteFunc(items, func(it *core.Item) bool { return !mayAI(st, it, p) })
		if skipped += all - len(items); len(items) == 0 {
			continue
		}
		ask := make([]ai.Unlabelled, len(items))
		for i, it := range items {
			ask[i] = ai.Unlabelled{ID: it.ID, Title: it.Title, Project: aiTitle(st, it.Project, p)}
		}
		got, err := ai.SuggestLabels(ctx, p, ask, core.Contexts(st, a.user))
		if err != nil {
			return s.aiFailed(a.user, err)
		}
		for _, it := range items {
			l, ok := got[it.ID]
			if !ok {
				continue
			}
			// Only what the action lacks: its own time and energy stand.
			if it.Time != "" {
				l.Time = ""
			}
			if it.Energy != "" {
				l.Energy = ""
			}
			if l != (ai.Label{}) {
				labels[it.ID] = l
			}
		}
	}
	return reply(w, map[string]any{"labels": labels, "skipped": skipped})
}

// putAIPolicy sets which generation backends may read a space: any member
// may tighten or loosen it.
func (s *Server) putAIPolicy(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Policy string `json:"policy"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if err := core.ValidAIPolicy(in.Policy); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if _, err := v.State(id); err != nil { // members only
		return err
	}
	if err := s.st.UpdateSpace(id, func(sp *core.Space) error { sp.AI = in.Policy; return nil }); err != nil {
		return err
	}
	return reply(w, map[string]string{"policy": in.Policy})
}

// clarifyAI returns the backend that may read a capture being clarified, or
// why there is none. The capture lives in the user's own space, and the
// projects and places offered to the model are those of the space chosen in
// the panel: both must allow it.
//
// The capture itself is judged like any item: by its own mark, the space's
// protected terms it mentions, and its space's setting.
func (s *Server) clarifyAI(v *store.View, user, space, capture string) (ai.Provider, error) {
	var p ai.Provider
	for _, id := range []string{user, space} {
		st, err := v.State(id)
		if err != nil {
			return nil, err
		}
		if p, err = s.aiFor(user, st.Space); err != nil {
			return nil, err
		}
	}
	if it, err := v.Find(capture); err == nil {
		st, err := v.State(it.Space)
		if err != nil {
			return nil, err
		}
		if err := gate(st, it, core.ExitAI(p.Local())); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// aiProjects are the projects a backend may be told the titles of: the
// ones offered in the panel without those restricted for it.
func aiProjects(st *core.State, offered []wizard.Ref, p ai.Provider) []wizard.Ref {
	return slices.DeleteFunc(slices.Clone(offered), func(r wizard.Ref) bool {
		it := st.Item(r.ID)
		return it == nil || !mayAI(st, it, p)
	})
}

// clarifySuggest asks the model about the session's capture and keeps what
// it proposes with the session. Nothing is chosen or stored.
func (s *Server) clarifySuggest(ctx context.Context, v *store.View, ws *wizardSession) error {
	s.app.mu.Lock()
	capture := ws.clarify.Item
	s.app.mu.Unlock()
	p, err := s.clarifyAI(v, ws.user, ws.space, capture)
	if err != nil {
		return err
	}
	st, err := v.State(ws.space)
	if err != nil {
		return err
	}
	env := wizard.NewEnv(st, ws.user, s.today())
	env.Projects = aiProjects(st, env.Projects, p)
	titles := make([]string, len(env.Projects))
	for i, pr := range env.Projects {
		titles[i] = pr.Title
	}
	s.app.mu.Lock()
	text := ws.clarify.Original
	s.app.mu.Unlock()
	// Someone is looking at a panel and waiting: better no proposal than a long wait.
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	got, err := ai.SuggestClarify(ctx, p, text, s.today(), env.Contexts, titles)
	if err != nil {
		return s.aiFailed(ws.user, err)
	}
	if i, err := strconv.Atoi(got["project"]); err == nil && i < len(env.Projects) {
		got["project"] = env.Projects[i].ID
	} else {
		delete(got, "project")
	}
	s.app.mu.Lock()
	ws.proposed = got
	s.app.mu.Unlock()
	return nil
}
