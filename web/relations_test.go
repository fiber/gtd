package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// TestRelationsOverHTTP: a project that builds on another, an action that
// also counts for other projects, and an item in several areas, as the
// pages and an assistant see them. Everything stays inside one space.
func TestRelationsOverHTTP(t *testing.T) {
	s := newSite(t)
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	mk := func(fields map[string]any) string { return robin.create("net", fields) }
	work := mk(map[string]any{"kind": "area", "title": "Work"})
	home := mk(map[string]any{"kind": "area", "title": "Home"})
	found := mk(map[string]any{"kind": "project", "title": "Data store", "area": work})
	overlay := mk(map[string]any{"kind": "project", "title": "Assistant"})
	third := mk(map[string]any{"kind": "project", "title": "Reports"})
	a1 := mk(map[string]any{"kind": "action", "title": "Check the import", "project": found, "owner": "robin"})
	a2 := mk(map[string]any{"kind": "action", "title": "Index the tables", "project": found, "owner": "robin"})
	mk(map[string]any{"kind": "action", "title": "Write the loader", "project": found, "owner": "robin"})
	mk(map[string]any{"kind": "action", "title": "Tune the cache", "project": found, "owner": "robin"})
	note := mk(map[string]any{"kind": "note", "title": "Design notes", "area": work})
	item := func(c *client, id string) ItemView {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv
	}
	patch := func(c *client, id string, changes map[string]any) (int, string, []Prompt) {
		var list []map[string]any
		for field, value := range changes {
			list = append(list, map[string]any{"field": field, "new": value})
		}
		var res struct{ Prompts []Prompt }
		code, body := c.do("POST", "/api/v1/ops", map[string]any{"space": "net", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": item(c, id).Rev, "changes": list}}}, &res)
		return code, body, res.Prompts
	}
	ok := func(id string, changes map[string]any) {
		t.Helper()
		if code, body, _ := patch(robin, id, changes); code != 200 {
			t.Fatalf("patch %v: %d %s", changes, code, body)
		}
	}
	names := func(list []Named) string {
		var out []string
		for _, n := range list {
			out = append(out, n.Title)
		}
		return strings.Join(out, " | ")
	}
	briefNames := func(list []Brief) string {
		var out []string
		for _, b := range list {
			out = append(out, b.Title)
		}
		return strings.Join(out, " | ")
	}

	// The overlay builds on the foundation: it has nothing of its own and is
	// not stuck. The third project is.
	ok(overlay, map[string]any{"builds_on": []string{found}})
	var projects []Brief
	robin.ok("GET", "/api/v1/projects", nil, &projects)
	by := map[string]Brief{}
	for _, p := range projects {
		by[p.ID] = p
	}
	if r := by[overlay].Rollup; r == nil || r.Alive || len(r.Rests) != 1 || r.Rests[0].Title != "Data store" || r.Stuck() {
		t.Errorf("the overlay's roll-up: %+v", r)
	}
	if r := by[third].Rollup; r == nil || !r.Stuck() {
		t.Errorf("a project with nothing and no foundation: %+v", r)
	}
	if iv := item(robin, overlay); names(iv.Foundations) != "Data store" || len(iv.Supports) != 0 || iv.Rollup == nil || len(iv.Rollup.Rests) != 1 {
		t.Errorf("the overlay's page: foundations %q supports %q", names(iv.Foundations), names(iv.Supports))
	}
	if iv := item(robin, found); names(iv.Supports) != "Assistant" || len(iv.Foundations) != 0 {
		t.Errorf("the foundation's page: supports %q", names(iv.Supports))
	}
	var pl Plan
	robin.ok("GET", "/api/v1/plan/"+overlay, nil, &pl)
	if len(pl.BuiltOn) != 1 || pl.BuiltOn[0].Title != "Data store" || len(pl.BuiltOn[0].Next) != foundationNext || pl.BuiltOn[0].More != 1 || len(pl.Supports) != 0 {
		t.Errorf("the overlay's plan: %+v", pl.BuiltOn)
	}
	pl = Plan{}
	robin.ok("GET", "/api/v1/plan/"+found, nil, &pl)
	if briefNames(pl.Supports) != "Assistant" || len(pl.BuiltOn) != 0 {
		t.Errorf("the foundation's plan: supports %q", briefNames(pl.Supports))
	}
	// What the rules refuse comes back as an error, in plain words.
	if code, body, _ := patch(robin, found, map[string]any{"builds_on": []string{overlay}}); code != 400 || !strings.Contains(body, "cycle") {
		t.Errorf("a cycle: %d %s", code, body)
	}
	private := robin.create("robin", map[string]any{"kind": "project", "title": "Robin's own"})
	if code, body, _ := patch(robin, overlay, map[string]any{"builds_on": []string{found, private}}); code != 400 || !strings.Contains(body, "is not a project in space") {
		t.Errorf("building on a project of another space: %d %s", code, body)
	}
	if code, body, _ := patch(robin, a1, map[string]any{"also_for": []string{private}}); code != 400 || !strings.Contains(body, "is not a project in space") {
		t.Errorf("counting for a project of another space: %d %s", code, body)
	}
	if code, _ := jo.do("POST", "/api/v1/ops", map[string]any{"space": "net", "ops": []map[string]any{{"type": "patch", "item": overlay, "base_rev": item(robin, overlay).Rev,
		"changes": []map[string]any{{"field": "builds_on", "new": []string{}}}}}}, nil); code == 200 {
		t.Error("a non-member changed what a project builds on")
	}

	// One action also counts for the third project: it shows in its plan,
	// marked with its home project, and the project is alive.
	ok(a1, map[string]any{"also_for": []string{third}})
	pl = Plan{}
	dana.ok("GET", "/api/v1/plan/"+third, nil, &pl)
	if len(pl.Shared) != 1 || pl.Shared[0].ID != a1 || pl.Shared[0].In != third || pl.Shared[0].ProjectTitle != "Data store" || len(pl.Actions) != 0 {
		t.Errorf("the shared action in the other plan: %+v", pl.Shared)
	}
	if iv := item(robin, a1); names(iv.AlsoForList) != "Reports" || !slices.Equal(iv.AlsoFor, []string{third}) {
		t.Errorf("the action's page: also for %q", names(iv.AlsoForList))
	}
	projects = nil
	robin.ok("GET", "/api/v1/projects", nil, &projects)
	for _, p := range projects {
		if p.ID == third && (p.Rollup == nil || !p.Rollup.Alive || p.Rollup.Total != 1) {
			t.Errorf("the third project with a shared action: %+v", p.Rollup)
		}
	}
	// Engage lists it once, under its home project.
	var eng struct{ Items []Brief }
	robin.ok("GET", "/api/v1/engage?all=1", nil, &eng)
	if n := strings.Count(briefNames(eng.Items), "Check the import"); n != 1 {
		t.Errorf("the shared action is in Engage %d times", n)
	}
	// An assistant sees the same.
	m := s.mcp("robin", store.ScopeMCP)
	list := m.ok("list_projects", map[string]any{"space": "net"})
	for _, x := range list["items"].([]any) {
		p := x.(map[string]any)
		switch p["title"] {
		case "Assistant":
			if p["stuck"] != nil || len(p["moves_with"].([]any)) != 1 || p["moves_with"].([]any)[0] != "Data store" {
				t.Errorf("MCP: the overlay: %v", p)
			}
		case "Reports":
			if p["next_action"] != "Check the import" || p["stuck"] != nil {
				t.Errorf("MCP: the project with a shared action: %v", p)
			}
		}
	}
	gp := m.ok("get_project", map[string]any{"id": third})
	if titles(gp, "actions_shared_from_other_projects") != "Check the import" {
		t.Errorf("MCP get_project of the third: %v", gp)
	}
	if gp := m.ok("get_project", map[string]any{"id": overlay}); titles(gp, "builds_on") != "Data store" {
		t.Errorf("MCP get_project of the overlay: %v", gp)
	}

	// Done once, it is done for every project. Each project left without a
	// next action is asked about once; the foundation still has others, the
	// overlay rests on it, the third is asked about.
	var done struct{ Prompts []Prompt }
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "net", "ops": []map[string]any{{"type": "transition", "item": a1, "base_rev": item(robin, a1).Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, &done)
	if len(done.Prompts) != 1 || done.Prompts[0].Project != third {
		t.Errorf("prompts after the shared action is done: %+v", done.Prompts)
	}
	// Taken out of the other plan, the action is untouched.
	ok(a2, map[string]any{"also_for": []string{third, overlay}})
	ok(a2, map[string]any{"also_for": []string{overlay}})
	pl = Plan{}
	robin.ok("GET", "/api/v1/plan/"+third, nil, &pl)
	if iv := item(robin, a2); len(pl.Shared) != 1 || pl.Shared[0].ID != a1 || iv.Project != found || iv.State != core.StNext {
		t.Errorf("after taking it out of the plan: shared %+v, the action %s/%s", pl.Shared, iv.Project, iv.State)
	}

	// A note is also for another project: listed in that plan, marked with
	// its home, found by the notes filter under either, and taken out of
	// the other plan without touching the note. It makes no project alive.
	shared := mk(map[string]any{"kind": "note", "state": "filed", "title": "How the import works", "project": found})
	ok(shared, map[string]any{"also_for": []string{third}})
	pl = Plan{}
	robin.ok("GET", "/api/v1/plan/"+third, nil, &pl)
	if len(pl.SharedNotes) != 1 || pl.SharedNotes[0].ID != shared || pl.SharedNotes[0].In != third || pl.SharedNotes[0].ProjectTitle != "Data store" || len(pl.Notes) != 0 {
		t.Errorf("the shared note in the other plan: %+v / %+v", pl.SharedNotes, pl.Notes)
	}
	pl = Plan{}
	robin.ok("GET", "/api/v1/plan/"+found, nil, &pl)
	if briefNames(pl.Notes) != "How the import works" || len(pl.SharedNotes) != 0 {
		t.Errorf("the note in its home plan: %q, shared %+v", briefNames(pl.Notes), pl.SharedNotes)
	}
	for _, p := range []string{found, third} {
		var n struct{ Notes []Brief }
		robin.ok("GET", "/api/v1/notes?project="+p, nil, &n)
		if briefNames(n.Notes) != "How the import works" {
			t.Errorf("the notes of project %s: %q", p, briefNames(n.Notes))
		}
	}
	if iv := item(robin, shared); names(iv.AlsoForList) != "Reports" {
		t.Errorf("the note's page: also for %q", names(iv.AlsoForList))
	}
	if gp := m.ok("get_project", map[string]any{"id": third}); titles(gp, "notes_shared_from_other_projects") != "How the import works" {
		t.Errorf("MCP get_project with a shared note: %v", gp)
	}
	projects = nil
	robin.ok("GET", "/api/v1/projects", nil, &projects)
	for _, p := range projects {
		if p.ID == third && (p.Rollup == nil || p.Rollup.Alive) {
			t.Errorf("a note made the third project alive: %+v", p.Rollup)
		}
	}
	ok(shared, map[string]any{"also_for": []string{}})
	pl = Plan{}
	robin.ok("GET", "/api/v1/plan/"+third, nil, &pl)
	if iv := item(robin, shared); len(pl.SharedNotes) != 0 || iv.Project != found || iv.State != core.StFiled {
		t.Errorf("after taking the note out of the plan: %+v, the note %s/%s", pl.SharedNotes, iv.Project, iv.State)
	}
	if code, body, _ := patch(robin, shared, map[string]any{"also_for": []string{private}}); code != 400 || !strings.Contains(body, "is not a project in space") {
		t.Errorf("a note for a project of another space: %d %s", code, body)
	}

	// Several areas: counted in each, found under each.
	ok(a2, map[string]any{"area": home, "more_areas": []string{work}})
	ok(note, map[string]any{"more_areas": []string{home}})
	if iv := item(robin, a2); names(iv.AreaList) != "Home | Work" || iv.Area != home {
		t.Errorf("the action's areas: %q", names(iv.AreaList))
	}
	var areas []struct {
		Title             string
		Projects, Actions int
	}
	robin.ok("GET", "/api/v1/areas", nil, &areas)
	counts := map[string][2]int{}
	for _, a := range areas {
		counts[a.Title] = [2]int{a.Projects, a.Actions}
	}
	// Retired areas come last among the areas of their level.
	late := robin.create("robin", map[string]any{"kind": "area", "title": "Aardvarks"})
	var lv ItemView
	robin.ok("GET", "/api/v1/items/"+late, nil, &lv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": late, "base_rev": lv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "retired"}}}}}, nil)
	areas = nil
	robin.ok("GET", "/api/v1/areas", nil, &areas)
	var mine []string
	for _, a := range areas {
		if a.Title == "Aardvarks" || a.Title == "Home" || a.Title == "Work" {
			mine = append(mine, a.Title)
		}
	}
	if strings.Join(mine, " ") != "Home Work Aardvarks" {
		t.Errorf("the order of areas: %v", mine)
	}
	// A sub-area follows its area, also when another area's name merely
	// begins with the same word.
	mk(map[string]any{"kind": "area", "title": "Work - team"})
	mk(map[string]any{"kind": "area", "title": "Atlas", "parent": work})
	areas, mine = nil, nil
	robin.ok("GET", "/api/v1/areas", nil, &areas)
	for _, a := range areas {
		if strings.HasPrefix(a.Title, "Work") || a.Title == "Atlas" {
			mine = append(mine, a.Title)
		}
	}
	if strings.Join(mine, " | ") != "Work | Atlas | Work - team" {
		t.Errorf("an area, its sub-area, then its namesake: %v", mine)
	}
	// An area counts what is in its projects too (core.AreaOpen).
	if counts["Work"] != [2]int{1, 3} || counts["Home"] != [2]int{0, 1} {
		t.Errorf("area counts: %v", counts)
	}
	for _, area := range []string{work, home} {
		var b struct{ Columns []Column }
		robin.ok("GET", "/api/v1/board?space=net&area="+area, nil, &b)
		var got []string
		for _, c := range b.Columns {
			for _, it := range c.Items {
				got = append(got, it.Title)
			}
		}
		if !slices.Contains(got, "Index the tables") {
			t.Errorf("the board of area %s: %v", area, got)
		}
		var n struct{ Notes []Brief }
		robin.ok("GET", "/api/v1/notes?area="+area, nil, &n)
		if briefNames(n.Notes) != "Design notes" {
			t.Errorf("the notes of area %s: %q", area, briefNames(n.Notes))
		}
	}
	// The first area cleared: the next one takes its place.
	ok(a2, map[string]any{"area": ""})
	if iv := item(robin, a2); iv.Area != work || len(iv.MoreAreas) != 0 {
		t.Errorf("after clearing the first area: %q %v", iv.Area, iv.MoreAreas)
	}

	// Moved to another space, the foundation takes its actions along; what
	// stays no longer builds on it.
	if code, body := robin.do("POST", "/api/v1/items/"+found+"/move", map[string]any{"space": "robin", "confirm": true}, nil); code != 200 {
		t.Fatalf("moving the foundation: %d %s", code, body)
	}
	if iv := item(robin, overlay); len(iv.Foundations) != 0 || len(iv.BuildsOn) != 0 || iv.Rollup == nil || !iv.Rollup.Stuck() {
		t.Errorf("the overlay after its foundation left: builds on %v, roll-up %+v", iv.BuildsOn, iv.Rollup)
	}
	if iv := item(robin, a2); iv.Space != "robin" || len(iv.AlsoFor) != 0 || iv.Area != "" {
		t.Errorf("the moved action: space %s also for %v area %q", iv.Space, iv.AlsoFor, iv.Area)
	}
}
