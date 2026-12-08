package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// Sharing one item with people who are not in its space (core/share.go,
// DECISIONS 2026-12-04). Whoever is in the space shares it, with a button;
// whoever it is shared with reads it and writes in its thread.

// sharedView is an item as someone it was shared with sees it: what it
// says, its files, and whose it is. Nothing of where it belongs.
type sharedView struct {
	ID          string            `json:"id"`
	Space       string            `json:"space"` // where thread entries go; the space itself stays closed
	Kind        string            `json:"kind"`
	Title       string            `json:"title"`
	State       string            `json:"state"`
	Rev         uint64            `json:"rev"`
	Updated     time.Time         `json:"updated"`
	BodyHTML    string            `json:"body_html"`
	Markdown    string            `json:"markdown,omitempty"`
	Attachments []core.Attachment `json:"attachments,omitempty"`
	ReadOnly    bool              `json:"read_only"`
	SharedBy    string            `json:"shared_by"` // whose it is: a user id
}

func (s *Server) sharedView(v *store.View, it *core.Item, lang string) *sharedView {
	tk := s.tokensFor(v, it, lang)
	return &sharedView{ID: it.ID, Space: it.Space, Kind: it.Kind, Title: it.Title, State: it.State, Rev: it.Rev, Updated: it.Updated,
		BodyHTML: renderBody(it.Body, tk), Markdown: portableItem(it, tk), Attachments: it.Attachments,
		ReadOnly: true, SharedBy: s.holder(it)}
}

// holder is whose item it is, for the people it is shared with.
func (s *Server) holder(it *core.Item) string {
	return s.st.Holder(it)
}

// shareItem shares an item of the user's with one more person, or stops.
//
//	POST /items/{id}/share {user, off}
func (s *Server) shareItem(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		User string `json:"user"`
		Off  bool   `json:"off"`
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
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(slices.Clone(it.Viewers), func(u string) bool { return u == in.User })
	if !in.Off {
		if !core.Shareable(it) {
			return fmt.Errorf("%w: item %s is a %s: actions, projects and notes can be shared", core.ErrInvalid, it.ID, it.Kind)
		}
		if s.veiled(r, v, it) || core.Locked(st, it) {
			return errNoteLocked
		}
		if err := gate(st, it, core.ExitShare); err != nil {
			return err
		}
		u := s.st.User(in.User)
		if u == nil || u.Service || u.Disabled || u.ID == a.user {
			return fmt.Errorf("%w: user %q: share with another person who has an account here", core.ErrInvalid, in.User)
		}
		if st.Space.HasMember(u.ID) {
			return fmt.Errorf("%w: user %q is in space %q and sees item %s already", core.ErrInvalid, u.ID, it.Space, it.ID)
		}
		next = append(next, u.ID)
	}
	if slices.Equal(next, it.Viewers) {
		return reply(w, map[string]any{"viewers": it.Viewers})
	}
	c := core.FieldChange{Field: "viewers", Old: jsonOf(it.Viewers)}
	if len(it.Viewers) == 0 {
		c.Old = nil
	}
	if len(next) > 0 {
		c.New = jsonOf(next)
	}
	if _, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev, Changes: []core.FieldChange{c}}); err != nil {
		return err
	}
	return reply(w, map[string]any{"viewers": next})
}

// releaseEntry shows one thread entry of a viewer to assistants and agents, or
// takes that back. Only someone of the item's space does this.
//
//	POST /items/{id}/comments/{comment}/release {off}
func (s *Server) releaseEntry(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Off bool `json:"off"`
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
	thread, err := v.Comments(it.Space, it.ID)
	if err != nil {
		return err
	}
	id := r.PathValue("comment")
	if !slices.ContainsFunc(thread, func(c *core.Comment) bool { return c.ID == id && c.Viewer && !c.Deleted }) {
		return fmt.Errorf("%w: item %s has no entry %s written by someone it is shared with", core.ErrNotFound, it.ID, id)
	}
	next := slices.DeleteFunc(slices.Clone(it.AgentSees), func(x string) bool { return x == id })
	if !in.Off {
		next = append(next, id)
	}
	if slices.Equal(next, it.AgentSees) {
		return reply(w, map[string]any{"agent_sees": it.AgentSees})
	}
	c := core.FieldChange{Field: "agent_sees", Old: jsonOf(it.AgentSees)}
	if len(it.AgentSees) == 0 {
		c.Old = nil
	}
	if len(next) > 0 {
		c.New = jsonOf(next)
	}
	if _, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev, Changes: []core.FieldChange{c}}); err != nil {
		return err
	}
	return reply(w, map[string]any{"agent_sees": next})
}

// unseenMentions lists the people a just-written thread entry names who
// cannot see its item, so that the page can say so and offer to share.
func (s *Server) unseenMentions(user string, logged []core.Op) []map[string]string {
	var out []map[string]string
	for _, op := range logged {
		if op.Type != core.OpComment {
			continue
		}
		var c core.Comment
		if json.Unmarshal(op.Payload, &c) != nil {
			continue
		}
		for _, id := range core.MentionedIn(c.Body) {
			u := s.st.User(id)
			if u == nil || u.Service || u.Disabled || id == user || slices.Contains(c.Mentions, id) ||
				slices.ContainsFunc(out, func(m map[string]string) bool { return m["user"] == id && m["item"] == c.Item }) {
				continue
			}
			out = append(out, map[string]string{"user": id, "item": c.Item})
		}
	}
	return out
}

// sharedOps takes thread entries for items that were shared with the user,
// when the ops name a space they are not in. ok is false when the space is
// theirs: then the ops go the usual way.
func (s *Server) sharedOps(v *store.View, space string, ops []core.Op) (logged []core.Op, ok bool, err error) {
	if _, err := v.State(space); !errors.Is(err, core.ErrNotFound) {
		return nil, false, nil
	}
	for _, op := range ops {
		if op.Type != core.OpComment {
			return nil, true, fmt.Errorf("%w: space %q", core.ErrNotFound, space)
		}
	}
	for _, op := range ops {
		if it, err := v.Shared(op.Item); err != nil || it.Space != space {
			return nil, true, fmt.Errorf("%w: space %q", core.ErrNotFound, space)
		}
		done, err := v.CommentShared(op)
		if err != nil {
			return nil, true, err
		}
		logged = append(logged, done...)
	}
	return logged, true, nil
}

// sharedBrief is one line of "Shared with you".
type sharedBrief struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Kind    string    `json:"kind"`
	State   string    `json:"state"`
	By      string    `json:"by"`
	Updated time.Time `json:"updated"`
}

// sharedList answers GET /shared: everything that is shared with the user,
// the last changed first. The inbox only tells of what is new.
func (s *Server) sharedList(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"items": s.sharedWith(v)})
}

func (s *Server) sharedWith(v *store.View) []sharedBrief {
	out := []sharedBrief{}
	for _, it := range v.SharedItems() {
		out = append(out, sharedBrief{it.ID, it.Title, it.Kind, it.State, s.holder(it), it.Updated})
	}
	return out
}
