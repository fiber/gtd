package web

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/fiber/gtd/core"
)

// What could be added to a project from what is there already: open actions
// of its space that are in no project, and open projects that could go
// under it. The project's page offers them (owner, 2026-12-02), found by
// words and by meaning, and without a search those closest in meaning to
// the project itself.

const fitsShown = 12

// fitsInto says whether x could be put into project p: an open action
// without a project, or an open project that is neither p, nor under p
// already, nor above it.
func fitsInto(st *core.State, p, x *core.Item) bool {
	under := func(id, top string) bool { // id is top or below it
		for n := 0; id != "" && n < 50; n++ {
			if id == top {
				return true
			}
			y := st.Item(id)
			if y == nil {
				return false
			}
			id = y.Parent
		}
		return false
	}
	switch {
	case x.Space != p.Space || x.ID == p.ID:
		return false
	case x.Kind == core.KindAction:
		return x.Project == "" && (x.State == core.StNext || x.State == core.StWaiting || x.State == core.StPlanned || x.State == core.StSomeday)
	case x.Kind == core.KindProject:
		return (x.State == core.StActive || x.State == core.StSomeday) && !under(x.Parent, p.ID) && !under(p.ID, x.ID)
	}
	return false
}

// fits answers GET /items/{id}/fits?q=: what could be added to the project.
//
//	→ {items: [Brief], by_meaning: bool}   by_meaning: the similarity index took part
func (s *Server) fits(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	p, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	if p.Kind != core.KindProject {
		return fmt.Errorf("%w: item %s is a %s, not a project", core.ErrInvalid, p.ID, p.Kind)
	}
	st, err := v.State(p.Space)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		return fmt.Errorf("%w: a search has up to 200 characters", core.ErrInvalid)
	}
	keep := func(x *core.Item) bool { return fitsInto(st, p, x) }
	var found []*core.Item
	seen := map[string]bool{}
	add := func(x *core.Item) {
		if x != nil && !seen[x.ID] && len(found) < fitsShown {
			found, seen[x.ID] = append(found, x), true
		}
	}
	meaning := false
	if q == "" {
		rel := s.Embed.SimilarTo(v, p, fitsShown, keep)
		for _, h := range rel.Hits {
			add(st.Item(h.ID))
		}
		meaning = len(rel.Hits) > 0
	} else {
		// By words first: every word in the title, then in the text.
		words := strings.Fields(strings.ToLower(q))
		has := func(text string) bool {
			text = strings.ToLower(text)
			for _, w := range words {
				if !strings.Contains(text, w) {
					return false
				}
			}
			return true
		}
		var title, text []*core.Item
		st.Each(func(x *core.Item) {
			switch {
			case !keep(x):
			case has(x.Title):
				title = append(title, x)
			case has(x.Title + " " + x.Body):
				text = append(text, x)
			}
		})
		for _, l := range [][]*core.Item{title, text} {
			sort.Slice(l, func(i, j int) bool { return l[i].Updated.After(l[j].Updated) })
			for _, x := range l {
				add(x)
			}
		}
		sem := s.Embed.Search(r.Context(), v, q, fitsShown, keep)
		for _, h := range sem.Hits {
			meaning = true
			add(st.Item(h.ID))
		}
	}
	return reply(w, map[string]any{"items": briefs(st, found, s.today(), nil), "by_meaning": meaning})
}

// take answers POST /items/{id}/take {item}: an action becomes a step of
// the project, a project a sub-project of it.
func (s *Server) take(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Item string `json:"item"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	st, p, apply, err := s.growing(r, a)
	if err != nil {
		return err
	}
	x := st.Item(in.Item)
	if p.Kind != core.KindProject || x == nil || !fitsInto(st, p, x) {
		return fmt.Errorf("%w: item %s cannot be added to %s: it takes an open action without a project, or an open project that is not above or below it, of the same space", core.ErrInvalid, in.Item, p.ID)
	}
	c := core.FieldChange{Field: "project", New: mustJSON(p.ID)}
	if x.Kind == core.KindProject {
		c.Field = "parent"
		if x.Parent != "" {
			c.Old = mustJSON(x.Parent)
		}
	}
	if err := apply(core.Op{Via: "web", Type: core.OpPatch, Item: x.ID, BaseRev: x.Rev, Changes: []core.FieldChange{c}}); err != nil {
		return err
	}
	return reply(w, map[string]string{"id": x.ID})
}
