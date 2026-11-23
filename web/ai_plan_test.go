package web

import (
	"strings"
	"testing"
	"time"
)

// TestProjectSteps: the model proposes steps for a project and nothing is
// stored; what the user sends back becomes a chain of actions behind the
// plan as it stands. The space's AI setting decides whether the model is asked.
func TestProjectSteps(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Move the office", "body": "We move in March."})
	first := robin.create("robin", map[string]any{"kind": "action", "title": "Measure the rooms", "project": p})
	done := robin.create("robin", map[string]any{"kind": "action", "title": "Book the van", "project": p})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+done, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": done, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	path := "/api/v1/projects/" + p + "/steps"

	if code, body := robin.do("POST", path, map[string]any{}, nil); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("without a backend: %d %s", code, body)
	}
	m := &model{answer: `[{"title":"Order the boxes","context":"computer","time":"15m","energy":"low"},
		{"title":"Measure the rooms","context":"","time":"","energy":""},
		{"title":"Pack the kitchen","context":"moon","time":"","energy":""}]`}
	s.srv.AI = m
	if code, body := robin.do("POST", path, map[string]any{}, nil); code != 403 || !strings.Contains(body, "ai.policy") || m.calls() != 0 {
		t.Errorf("against the space's setting: %d %s, %d calls", code, body, m.calls())
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	var res struct {
		Steps []struct{ Title, Context, Time, Energy string }
	}
	robin.ok("POST", path, map[string]any{}, &res)
	if len(res.Steps) != 2 || res.Steps[0].Title != "Order the boxes" || res.Steps[0].Context != "computer" || res.Steps[1].Title != "Pack the kitchen" || res.Steps[1].Context != "" {
		t.Fatalf("proposed: %+v", res.Steps)
	}
	if sent := m.asked[0]; !strings.Contains(sent, "Project: Move the office") || !strings.Contains(sent, "Already done:\n- Book the van") ||
		!strings.Contains(sent, "Already planned:\n- Measure the rooms") || !strings.Contains(sent, "We move in March.") || strings.Contains(sent, p) {
		t.Errorf("sent to the model:\n%s", sent)
	}
	// Nothing was stored by asking.
	var plan struct {
		Actions []struct{ ID, Title, State string }
	}
	robin.ok("GET", "/api/v1/plan/"+p, nil, &plan)
	if len(plan.Actions) != 2 {
		t.Fatalf("asking changed the plan: %+v", plan.Actions)
	}

	// The user adds two, one reworded. They wait in line behind the open action.
	var added struct{ Added int }
	robin.ok("POST", path, map[string]any{"add": []map[string]string{
		{"title": "Order thirty boxes", "context": "computer", "time": "15m", "energy": "low"}, {"title": "Pack the kitchen"}}}, &added)
	if added.Added != 2 || m.calls() != 1 {
		t.Errorf("added %d, %d model calls", added.Added, m.calls())
	}
	robin.ok("GET", "/api/v1/plan/"+p, nil, &plan)
	byTitle := map[string]string{}
	ids := map[string]string{}
	for _, a := range plan.Actions {
		byTitle[a.Title], ids[a.Title] = a.State, a.ID
	}
	if byTitle["Order thirty boxes"] != "planned" || byTitle["Pack the kitchen"] != "planned" || byTitle["Measure the rooms"] != "next" {
		t.Fatalf("states: %v", byTitle)
	}
	robin.ok("GET", "/api/v1/items/"+ids["Order thirty boxes"], nil, &iv)
	if len(iv.BlockedBy) != 1 || iv.BlockedBy[0] != first || iv.Context != "computer" || iv.Time != "15m" || iv.Energy != "low" || iv.Owner != "robin" {
		t.Errorf("the first new step: %+v", iv.Item)
	}
	robin.ok("GET", "/api/v1/items/"+ids["Pack the kitchen"], nil, &iv)
	if len(iv.BlockedBy) != 1 || iv.BlockedBy[0] != ids["Order thirty boxes"] {
		t.Errorf("the second new step waits for %v", iv.BlockedBy)
	}
	// Finishing the open action makes the first new step next, by the usual rule.
	robin.ok("GET", "/api/v1/items/"+first, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": first, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	robin.ok("GET", "/api/v1/items/"+ids["Order thirty boxes"], nil, &iv)
	if iv.State != "next" {
		t.Errorf("after the action before it is done: %s", iv.State)
	}

	for name, bad := range map[string]any{
		"none":            map[string]any{"add": []map[string]string{}},
		"an empty title":  map[string]any{"add": []map[string]string{{"title": " "}}},
		"a foreign place": map[string]any{"add": []map[string]string{{"title": "x", "context": "moon"}}},
	} {
		if code, _ := robin.do("POST", path, bad, nil); code != 400 {
			t.Errorf("adding %s: %d", name, code)
		}
	}
	if code, _ := robin.do("POST", "/api/v1/projects/"+first+"/steps", map[string]any{}, nil); code != 400 {
		t.Errorf("steps for an action: %d", code)
	}
	// Another user neither reads nor extends the plan.
	for _, in := range []any{map[string]any{}, map[string]any{"add": []map[string]string{{"title": "Sneak in"}}}} {
		if code, _ := jo.do("POST", path, in, nil); code != 404 {
			t.Errorf("a non-member on the project's steps: %d", code)
		}
	}
}

// TestReviewPrepOverHTTP: the briefing lists what has not moved without any
// model; with one, decisions are proposed for the spaces that allow it, and
// nothing changes.
func TestReviewPrepOverHTTP(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin, jo := s.login("robin"), s.login("jo")
	waiting := robin.create("robin", map[string]any{"kind": "action", "title": "Quote for the bathroom", "state": "waiting", "waiting_on": "Kim"})
	stale := robin.create("net", map[string]any{"kind": "action", "title": "Sort the shared drive", "owner": "robin"})
	jo.create("jo", map[string]any{"kind": "action", "title": "Jo's own old action"})
	now = now.AddDate(0, 0, 30)
	stuck := robin.create("robin", map[string]any{"kind": "project", "title": "Garden"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Fresh action"})

	type entry struct {
		ID, Title, Reason, Decision, Text string
		Days                              int
	}
	var res struct {
		Entries  []entry
		Totals   map[string]int
		Proposed *int
		Skipped  *int
	}
	robin.ok("GET", "/api/v1/review/prep", nil, &res)
	if len(res.Entries) != 3 || res.Entries[0].ID != waiting || res.Entries[0].Reason != "waiting" || res.Entries[0].Days != 30 ||
		res.Entries[1].ID != stuck || res.Entries[1].Reason != "stuck" || res.Entries[2].ID != stale || res.Entries[2].Reason != "stale" ||
		res.Totals["waiting"] != 1 || res.Totals["stuck"] != 1 || res.Totals["stale"] != 1 || res.Proposed != nil {
		t.Fatalf("the list: %+v %v", res.Entries, res.Totals)
	}
	if code, body := robin.do("POST", "/api/v1/review/prep", nil, nil); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("proposals without a backend: %d %s", code, body)
	}
	m := &model{answer: `[{"n":1,"decision":"nudge","text":"A month is long."},{"n":2,"decision":"next_step","text":"Pick the beds to plant"},{"n":3,"decision":"explode"}]`}
	s.srv.AI = m
	// No space allows the model: the list comes back, nothing is sent.
	robin.ok("POST", "/api/v1/review/prep", nil, &res)
	if m.calls() != 0 || *res.Proposed != 0 || *res.Skipped != 3 || len(res.Entries) != 3 {
		t.Errorf("no space allows it: %d calls, %d proposed, %d skipped", m.calls(), *res.Proposed, *res.Skipped)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	res.Entries = nil
	robin.ok("POST", "/api/v1/review/prep", nil, &res)
	if m.calls() != 1 || *res.Proposed != 2 || *res.Skipped != 1 {
		t.Fatalf("one space allows it: %d calls, %d proposed, %d skipped", m.calls(), *res.Proposed, *res.Skipped)
	}
	if res.Entries[0].Decision != "nudge" || res.Entries[0].Text != "A month is long." || res.Entries[1].Decision != "next_step" ||
		res.Entries[1].Text != "Pick the beds to plant" || res.Entries[2].Decision != "" {
		t.Errorf("proposals: %+v", res.Entries)
	}
	if sent := m.asked[0]; !strings.Contains(sent, "1. [waiting] Quote for the bathroom (waiting for: Kim), 30 days without a change") ||
		!strings.Contains(sent, "2. [stuck] Garden") || strings.Contains(sent, "Sort the shared drive") || strings.Contains(sent, "Jo's own") || strings.Contains(sent, waiting) {
		t.Errorf("sent to the model:\n%s", sent)
	}
	// Nothing was decided by it.
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+waiting, nil, &iv)
	if iv.State != "waiting" || iv.Rev != 1 {
		t.Errorf("the briefing changed an item: %s rev %d", iv.State, iv.Rev)
	}
	// Another user's briefing is their own.
	res.Entries = nil
	jo.ok("GET", "/api/v1/review/prep", nil, &res)
	if len(res.Entries) != 1 || res.Entries[0].Title != "Jo's own old action" {
		t.Errorf("jo's briefing: %+v", res.Entries)
	}
	// It is a short list: the rest is counted.
	for i := 0; i < prepShown+3; i++ {
		jo.create("jo", map[string]any{"kind": "project", "title": "Idle project"})
	}
	res.Entries = nil
	jo.ok("GET", "/api/v1/review/prep", nil, &res)
	if res.Totals["stuck"] != prepShown+3 || len(res.Entries) != 1+prepShown {
		t.Errorf("many: %d entries, totals %v", len(res.Entries), res.Totals)
	}
}
