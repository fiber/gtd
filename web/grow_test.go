package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
)

// TestGrow: a step before and after an action, a project around them, and
// giving an action to a member or to a name, over HTTP. Someone who is not
// a member of the space gets 404 for each.
func TestGrow(t *testing.T) {
	s := newSite(t)
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	get := func(c *client, id string) ItemView {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv
	}
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Fix the gate", "body": "Notes so far."})
	var made struct {
		ID    string `json:"id"`
		Moved int    `json:"moved"`
	}
	robin.ok("POST", "/api/v1/items/"+a+"/step", map[string]any{"title": "Buy hinges", "where": "before", "link": true}, &made)
	before := made.ID
	robin.ok("POST", "/api/v1/items/"+a+"/step", map[string]any{"title": "Paint it", "where": "after", "link": true}, &made)
	after := made.ID
	if x, y, z := get(robin, before), get(robin, a), get(robin, after); x.State != core.StNext || y.State != core.StPlanned || z.State != core.StPlanned ||
		!slices.Equal(y.BlockedBy, []string{before}) || !slices.Equal(z.BlockedBy, []string{a}) || x.Owner != "robin" {
		t.Errorf("steps: before %s, the action %s %v, after %s %v", x.State, y.State, y.BlockedBy, z.State, z.BlockedBy)
	}
	robin.ok("POST", "/api/v1/items/"+a+"/project", map[string]any{}, &made)
	if p := get(robin, made.ID); made.Moved != 3 || p.Kind != core.KindProject || p.Title != "Fix the gate" ||
		get(robin, before).Project != made.ID || get(robin, a).Project != made.ID || get(robin, after).Project != made.ID {
		t.Errorf("project: moved %d, %s %q", made.Moved, p.Kind, p.Title)
	}
	// A step added now is in the project too.
	robin.ok("POST", "/api/v1/items/"+a+"/step", map[string]any{"title": "Measure", "where": "before", "link": false}, &made)
	if x := get(robin, made.ID); x.Project != get(robin, a).Project || len(get(robin, a).BlockedBy) != 1 {
		t.Errorf("unlinked step: project %q", x.Project)
	}
	if code, _ := robin.do("POST", "/api/v1/items/"+a+"/step", map[string]any{"title": "x", "where": "beside"}, nil); code != 400 {
		t.Errorf("where=beside: %d", code)
	}

	// Giving it away: a name in a personal space, a member (by name) in a shared one.
	var to map[string]string
	robin.ok("POST", "/api/v1/items/"+before+"/delegate", map[string]string{"to": "Kim"}, &to)
	if x := get(robin, before); to["waiting_on"] != "Kim" || x.State != core.StWaiting || x.WaitingOn != "Kim" {
		t.Errorf("to a name: %v, %s %q", to, x.State, x.WaitingOn)
	}
	n := robin.create("net", map[string]any{"kind": "action", "title": "Fix the firewall", "owner": "robin", "body": "Everything I found."})
	robin.ok("POST", "/api/v1/items/"+n+"/delegate", map[string]string{"to": "Dana"}, &to)
	if x := get(dana, n); to["owner"] != "dana" || x.Owner != "dana" || x.DelegatedBy != "robin" || x.Body != "Everything I found." {
		t.Errorf("to a member: %v, owner %q by %q body %q", to, x.Owner, x.DelegatedBy, x.Body)
	}
	for _, c := range []*client{dana, jo} {
		for path, in := range map[string]any{"/step": map[string]any{"title": "x", "where": "before"}, "/project": map[string]any{}, "/delegate": map[string]string{"to": "Kim"}} {
			if code, _ := c.do("POST", "/api/v1/items/"+a+path, in, nil); code != 404 {
				t.Errorf("a non-member on %s: %d, want 404", path, code)
			}
		}
	}
}

// TestAboutProject: an action's page carries what its project says and the
// notes filed in it; an action without a project, and a project, carry none.
func TestAboutProject(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Fabric automated", "body": "Goal: ports ordered through the **API**."})
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Talk to Megan", "project": p})
	n1 := robin.create("robin", map[string]any{"kind": "note", "state": "filed", "title": "API limits", "project": p})
	old := robin.create("robin", map[string]any{"kind": "note", "state": "filed", "title": "Old idea", "project": p})
	var on ItemView
	robin.ok("GET", "/api/v1/items/"+old, nil, &on)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": old, "base_rev": on.Rev,
		"changes": []map[string]any{{"field": "state", "new": "archived"}}}}}, nil)
	loose := robin.create("robin", map[string]any{"kind": "action", "title": "Call the bank"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.About == nil || iv.About.ID != p || iv.About.Title != "Fabric automated" || !strings.Contains(iv.About.BodyHTML, "<strong>API</strong>") ||
		len(iv.About.Notes) != 1 || iv.About.Notes[0].ID != n1 {
		t.Errorf("the action's project: %+v (archived note %s must be left out)", iv.About, old)
	}
	for _, id := range []string{loose, p, n1} {
		iv = ItemView{}
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		if iv.About != nil {
			t.Errorf("item %s carries a project's text: %+v", id, iv.About)
		}
	}
}
