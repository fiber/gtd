package web

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
)

// DoneItem is one finished action in the retrospective.
type DoneItem struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	State string    `json:"state"` // done or dropped
	At    time.Time `json:"at"`
	By    string    `json:"by"`
	Space string    `json:"space"`
}

// DoneGroup is a project with what was finished in it; the group without an
// ID holds the actions that belong to no project.
type DoneGroup struct {
	ID       string     `json:"id,omitempty"`
	Title    string     `json:"title,omitempty"`
	Finished *DoneItem  `json:"finished,omitempty"` // the project itself was finished in the period
	Items    []DoneItem `json:"items"`
}

// done is the retrospective: what was finished in a period, by project.
// It reads the op log, so the day is the day the thing was finished, not the
// day it was last touched.
//
//	GET /done?days=14 | from=YYYY-MM-DD&to=YYYY-MM-DD (both included)
//	    &space=&area=&project=&who=&dropped=1
func (s *Server) done(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	now := s.st.Now()
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()) }
	to := day(now).AddDate(0, 0, 1)
	days := 14
	if s := q.Get("days"); s != "" {
		if days, err = strconv.Atoi(s); err != nil || days < 1 || days > 366 {
			return fmt.Errorf("%w: days %q (1 to 366)", core.ErrInvalid, s)
		}
	}
	from := to.AddDate(0, 0, -days)
	if q.Get("from") != "" || q.Get("to") != "" {
		f, err1 := time.ParseInLocation(time.DateOnly, q.Get("from"), now.Location())
		t, err2 := time.ParseInLocation(time.DateOnly, q.Get("to"), now.Location())
		if err1 != nil || err2 != nil || t.Before(f) || t.Sub(f) > 366*24*time.Hour {
			return fmt.Errorf("%w: from %q to %q (two dates, at most a year apart)", core.ErrInvalid, q.Get("from"), q.Get("to"))
		}
		from, to = f, t.AddDate(0, 0, 1)
	}
	area, project, who, dropped := q.Get("area"), q.Get("project"), q.Get("who"), q.Get("dropped") != ""

	groups := map[string]*DoneGroup{}
	var order []*DoneGroup
	group := func(st *core.State, id string) *DoneGroup {
		g := groups[id]
		if g == nil {
			g = &DoneGroup{ID: id, Items: []DoneItem{}}
			if p := st.Item(id); p != nil {
				g.Title = p.Title
			}
			groups[id] = g
			order = append(order, g)
		}
		return g
	}
	weeks := map[string]int{}
	people := map[string]bool{}
	var projects, areas, spaces []Named
	nDone, nDropped := 0, 0
	for _, sp := range v.Spaces() {
		spaces = append(spaces, Named{ID: sp.ID, Title: sp.Name})
		if q.Get("space") != "" && q.Get("space") != sp.ID {
			continue
		}
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		st.Each(func(it *core.Item) {
			switch {
			case it.Kind == core.KindProject && it.State != core.StTrashed:
				projects = append(projects, Named{ID: it.ID, Title: it.Title})
			case it.Kind == core.KindArea && it.State != core.StTrashed:
				areas = append(areas, Named{ID: it.ID, Title: it.Title})
			}
		})
		// under says whether a project is the one asked for or inside it.
		under := func(id string) bool {
			for n := 0; id != "" && n < 50; n++ {
				if id == project {
					return true
				}
				p := st.Item(id)
				if p == nil {
					return false
				}
				id = p.Parent
			}
			return false
		}
		ops, err := v.OpsSince(sp.ID, from)
		if err != nil {
			return err
		}
		for _, c := range core.Finished(st, ops, from, to) {
			it := c.Item
			home := it.Project
			if it.Kind == core.KindProject {
				home = it.ID
			}
			people[c.By] = true
			switch {
			case it.State == core.StDropped && !dropped,
				who != "" && c.By != who,
				project != "" && !under(home) && !slices.ContainsFunc(it.AlsoFor, under),
				area != "" && !it.InArea(area) && (st.Item(home) == nil || !st.Item(home).InArea(area)):
				continue
			}
			d := DoneItem{ID: it.ID, Title: it.Title, State: it.State, At: c.At, By: c.By, Space: sp.ID}
			if it.Kind == core.KindProject {
				group(st, it.ID).Finished = &d
			} else {
				g := group(st, home)
				g.Items = append(g.Items, d)
			}
			if it.State == core.StDone {
				nDone++
			} else {
				nDropped++
			}
			local := c.At.In(now.Location())
			monday := day(local).AddDate(0, 0, -(int(local.Weekday())+6)%7)
			weeks[monday.Format(time.DateOnly)]++
		}
	}
	// Projects with the most finished first, those finished themselves on
	// top, what belongs to no project last.
	slices.SortStableFunc(order, func(x, y *DoneGroup) int {
		return cmp.Or(cmp.Compare(b2i(x.ID == ""), b2i(y.ID == "")), cmp.Compare(b2i(y.Finished != nil), b2i(x.Finished != nil)),
			cmp.Compare(len(y.Items), len(x.Items)), strings.Compare(x.Title, y.Title))
	})
	for _, g := range order {
		slices.SortStableFunc(g.Items, func(x, y DoneItem) int { return cmp.Or(y.At.Compare(x.At), strings.Compare(x.ID, y.ID)) })
	}
	type week struct {
		Start string `json:"start"`
		N     int    `json:"n"`
	}
	perWeek := []week{}
	for d := day(from).AddDate(0, 0, -(int(from.Weekday())+6)%7); d.Before(to); d = d.AddDate(0, 0, 7) {
		perWeek = append(perWeek, week{d.Format(time.DateOnly), weeks[d.Format(time.DateOnly)]})
	}
	byTitle := func(x, y Named) int { return strings.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title)) }
	slices.SortFunc(projects, byTitle)
	slices.SortFunc(areas, byTitle)
	names := []string{}
	for p := range people {
		names = append(names, p)
	}
	slices.Sort(names)
	if order == nil {
		order = []*DoneGroup{}
	}
	return reply(w, map[string]any{
		"from": from.Format(time.DateOnly), "to": to.AddDate(0, 0, -1).Format(time.DateOnly),
		"done": nDone, "dropped": nDropped, "weeks": perWeek, "groups": order,
		"options": map[string]any{"spaces": spaces, "projects": projects, "areas": areas, "who": names},
	})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// wording asks the user's model, on their button press, whether an action's
// title reads as a next action or a project's as an outcome, and for a
// rewording if not. It changes nothing: the page offers the proposal.
//
//	POST /items/{id}/wording {} → {fits, why, title?}
func (s *Server) wording(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	if it.Kind != core.KindAction && it.Kind != core.KindProject {
		return fmt.Errorf("%w: item %s is a %s: wording is checked for actions and projects", core.ErrInvalid, it.ID, it.Kind)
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
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	in := ""
	if it.Kind == core.KindAction {
		in = aiTitle(st, it.Project, p)
	}
	res, err := ai.CheckWording(ctx, p, it.Kind == core.KindProject, it.Title, in)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	return reply(w, res)
}
