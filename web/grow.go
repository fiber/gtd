package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// What grows out of an action on its page (core/grow.go): a step before or
// after it, a project around it, and giving it to someone. Each is a few
// ordinary ops of the user, applied together.

// growing finds the action and the state of its space.
func (s *Server) growing(r *http.Request, a actor) (*core.State, *core.Item, func(...core.Op) error, error) {
	v, err := s.st.View(a.user)
	if err != nil {
		return nil, nil, nil, err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return nil, nil, nil, err
	}
	st, err := v.State(it.Space)
	if err != nil {
		return nil, nil, nil, err
	}
	return st, it, func(ops ...core.Op) error { _, err := v.Apply(it.Space, ops...); return err }, nil
}

// stepBeside adds an action before or after this one, in the same project.
//
//	POST /items/{id}/step {title, where: "before"|"after", link} → {id}
func (s *Server) stepBeside(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Title string `json:"title"`
		Where string `json:"where"`
		Link  bool   `json:"link"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if in.Where != "before" && in.Where != "after" {
		return fmt.Errorf("%w: where %q (want before or after)", core.ErrInvalid, in.Where)
	}
	st, it, apply, err := s.growing(r, a)
	if err != nil {
		return err
	}
	ops, err := core.StepBeside(st, it, s.st.NewID(), in.Title, a.user, in.Where == "before", in.Link)
	if err != nil {
		return err
	}
	if err := apply(ops...); err != nil {
		return err
	}
	return reply(w, map[string]string{"id": ops[0].Item})
}

// projectAround makes a project of this action and what is tied to it.
//
//	POST /items/{id}/project {} → {id, moved}
func (s *Server) projectAround(w http.ResponseWriter, r *http.Request, a actor) error {
	st, it, apply, err := s.growing(r, a)
	if err != nil {
		return err
	}
	ops, err := core.ProjectAround(st, it, s.st.NewID())
	if err != nil {
		return err
	}
	if err := apply(ops...); err != nil {
		return err
	}
	return reply(w, map[string]any{"id": ops[0].Item, "moved": len(ops) - 1})
}

// delegate gives this action to someone. A member of its shared space, by
// ID or by name, becomes its owner. Another user of this server gets a copy
// in their inbox and the action waits for them (local.go). Anyone else is a
// name it waits for.
//
//	POST /items/{id}/delegate {to} → {owner}, {given_to} or {waiting_on}
func (s *Server) delegate(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		To string `json:"to"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	st, it, apply, err := s.growing(r, a)
	if err != nil {
		return err
	}
	to := strings.TrimSpace(in.To)
	for _, m := range st.Space.Members {
		if u := s.st.User(m); u != nil && u.Name != "" && strings.EqualFold(u.Name, to) {
			to = m
		}
	}
	// Another user of this server who is not a member of the item's space
	// (or the space is the user's own): they get a copy, and this one waits.
	if u := s.colleague(a.user, to); u != nil && !(st.Space.Kind == core.SpaceShared && st.Space.HasMember(u.ID)) {
		if err := s.giveTo(a.user, it, st, apply, u); err != nil {
			return err
		}
		return reply(w, map[string]string{"given_to": cmpOr(u.Name, u.ID)})
	}
	ops, member, err := core.Delegate(st, it, a.user, to)
	if err != nil {
		return err
	}
	if err := apply(ops...); err != nil {
		return err
	}
	if member {
		return reply(w, map[string]string{"owner": strings.ToLower(to)})
	}
	return reply(w, map[string]string{"waiting_on": to})
}

// mergeArea makes one area of two (core.MergeArea): this one goes into the
// other and then to the trash. The user's assistant tokens that were bound
// to it are bound to the other, so an agent keeps its scope.
//
//	POST /items/{id}/merge {into} → {into, moved}
//
// inboxNote is the note the user keeps on their Inbox page: a routine, a
// checklist. Its id is the user's own setting ("inbox_note").
//
//	POST /items/{id}/on-inbox {on}
func (s *Server) setInboxNote(w http.ResponseWriter, r *http.Request, a actor) error {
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
	if it.Kind != core.KindNote || it.State == core.StTrashed {
		return fmt.Errorf("%w: item %s (%s, %s) is not a note", core.ErrInvalid, it.ID, it.Kind, it.State)
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	id := ""
	s.st.GetUserState(a.user, "inbox_note", &id)
	if in.On {
		id = it.ID
	} else if id == it.ID {
		id = ""
	}
	if err := s.st.PutUserState(a.user, "inbox_note", id); err != nil {
		return err
	}
	return reply(w, map[string]bool{"on_inbox": in.On})
}

// inboxNote returns the note for the user's Inbox page, rendered, or nil:
// none chosen, in the trash, or its text is behind a lock.
func (s *Server) inboxNote(v *store.View, user, lang string) map[string]string {
	id := ""
	if s.st.GetUserState(user, "inbox_note", &id); id == "" {
		return nil
	}
	it, err := v.Find(id)
	if err != nil || it.Kind != core.KindNote || it.State == core.StTrashed {
		return nil
	}
	st, err := v.State(it.Space)
	if err != nil || core.Locked(st, it) {
		return nil
	}
	return map[string]string{"id": it.ID, "title": it.Title, "body_html": renderMarkdown(it.Body, s.tokensFor(v, it, lang))}
}

// defaultAreas reads which area of each space the user named as theirs for
// what is given no other place (space → area).
func (s *Server) defaultAreas(user string) map[string]string {
	m := map[string]string{}
	s.st.GetUserState(user, "default_area", &m)
	return m
}

// setDefaultArea makes an area the user's default for its space, or ends that.
//
//	POST /items/{id}/default-area {on}
func (s *Server) setDefaultArea(w http.ResponseWriter, r *http.Request, a actor) error {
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
	if it.Kind != core.KindArea || it.State != core.StActive {
		return fmt.Errorf("%w: item %s (%s, %s) is not an active area", core.ErrInvalid, it.ID, it.Kind, it.State)
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	m := s.defaultAreas(a.user)
	if in.On {
		m[it.Space] = it.ID
	} else if m[it.Space] == it.ID {
		delete(m, it.Space)
	}
	if err := s.st.PutUserState(a.user, "default_area", m); err != nil {
		return err
	}
	return reply(w, map[string]bool{"default_area": in.On})
}

func (s *Server) mergeArea(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Into string `json:"into"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	st, it, apply, err := s.growing(r, a)
	if err != nil {
		return err
	}
	ops, err := core.MergeArea(st, it.ID, in.Into)
	if err != nil {
		return err
	}
	if err := apply(ops...); err != nil {
		return err
	}
	if toks, err := s.st.Tokens(a.user); err == nil {
		for _, t := range toks {
			if t.Area == it.ID {
				s.st.SetTokenArea(a.user, t.ID, in.Into)
			}
		}
	}
	return reply(w, map[string]any{"into": in.Into, "moved": len(ops) - 1})
}
