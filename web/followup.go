package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/fiber/gtd/core"
)

// followUp makes what an agent asks of the user an action of the user's
// own: a question that takes more than two minutes belongs on the lists
// (with a context, a time, a day), not under From others. The action names
// the task and links to it; the notices about the task are dismissed,
// since the action now stands for them. Asked again while that action is
// open, it answers with the same one.
//
//	POST /items/{id}/followup → {id, made}
func (s *Server) followUp(w http.ResponseWriter, r *http.Request, a actor) error {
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
	thread, err := v.Comments(it.Space, it.ID)
	if err != nil {
		return err
	}
	if !core.NeedsUser(it, thread) {
		return fmt.Errorf("%w: item %s does not wait for you: there is nothing to follow up", core.ErrInvalid, it.ID)
	}
	ref := "followup:" + it.ID
	out := map[string]any{}
	st.Each(func(x *core.Item) {
		if x.Kind == core.KindAction && x.Source.Ref == ref && !finished(x.State) && x.State != core.StTrashed {
			out["id"] = x.ID
		}
	})
	if out["id"] == nil {
		// Who asks, and what: the agent's last word outside the decisions,
		// and the decisions that are open.
		agent, line := "", ""
		for i := len(thread) - 1; i >= 0; i-- {
			if c := thread[i]; !c.Deleted && c.From != "" {
				if agent == "" {
					agent = c.From
				}
				if c.Topic == "" {
					line = oneLineOf(c.Body, 400)
					break
				}
			}
		}
		lang := s.lang(r, a.user)
		title := strings.NewReplacer("{agent}", agent, "{title}", it.Title).Replace(s.t(lang, "item.followup_title"))
		if r := []rune(title); len(r) > 200 {
			title = string(r[:199]) + "…"
		}
		body := "[[" + it.ID + "]]"
		if line != "" {
			body += "\n\n> " + line
		}
		for _, d := range core.Decisions(thread) {
			if d.Open() && d.Waits {
				body += "\n- " + d.Key
			}
		}
		made := core.Item{ID: s.st.NewID(), Kind: core.KindAction, State: core.StNext, Title: title, Body: body,
			Project: it.Project, Area: it.Area, Owner: a.user, DerivedFrom: []string{it.ID}, Source: core.Source{Via: "web", Ref: ref}}
		if it.Kind == core.KindProject {
			made.Project, made.Area = it.ID, ""
		}
		if made.Project != "" {
			made.Area = "" // its place is the project
		}
		if _, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpCreate, Item: made.ID, Payload: mustJSON(made)}); err != nil {
			return err
		}
		out["id"], out["made"] = made.ID, true
	}
	// The action stands for the notices now.
	if all, err := v.Notifications(); err == nil {
		for _, n := range all {
			if n.Item == it.ID && !n.Dismissed && strings.HasPrefix(n.Type, "agent_") {
				if err := v.Dismiss(n.Seq); err != nil {
					return err
				}
			}
		}
	}
	return reply(w, out)
}

// newProjectFor makes a project for an action or note that has none and
// puts the item into it, in one batch: the project is named on the spot,
// where the item is looked at.
//
//	POST /items/{id}/new-project {title} → {id}
func (s *Server) newProjectFor(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Title string `json:"title"`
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
	title := strings.Join(strings.Fields(in.Title), " ")
	if title == "" || len([]rune(title)) > 200 {
		return fmt.Errorf("%w: a project needs a title of up to 200 characters", core.ErrInvalid)
	}
	if it.Kind != core.KindAction && it.Kind != core.KindNote {
		return fmt.Errorf("%w: item %s is a %s: an action or a note goes into a project", core.ErrInvalid, it.ID, it.Kind)
	}
	if s.veiled(r, v, it) {
		return errNoteLocked
	}
	project := core.Item{ID: s.st.NewID(), Kind: core.KindProject, State: core.StActive, Title: title, Area: it.Area,
		Restrict: it.Restrict, Source: core.Source{Via: "web"}}
	c := core.FieldChange{Field: "project", New: jsonOf(project.ID)}
	if it.Project != "" {
		c.Old = jsonOf(it.Project)
	}
	if _, err := v.Apply(it.Space,
		core.Op{Via: "web", Type: core.OpCreate, Item: project.ID, Payload: mustJSON(project)},
		core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev, Changes: []core.FieldChange{c}}); err != nil {
		return err
	}
	return reply(w, map[string]string{"id": project.ID})
}
