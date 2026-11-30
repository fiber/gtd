package web

import (
	"strings"
	"testing"
)

// TestMCPAreaScope: a token bound to an area reads and writes that area
// only. Everything else, the inbox and other agents' work included, does
// not exist for it; what it captures is proposed for its area.
func TestMCPAreaScope(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	nis := robin.create("robin", map[string]any{"kind": "area", "title": "NIS"})
	nuro := robin.create("robin", map[string]any{"kind": "area", "title": "Nuro"})
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Exporter rewritten", "area": nis})
	a1 := robin.create("robin", map[string]any{"kind": "action", "title": "Sketch the exporter", "project": p})
	n1 := robin.create("robin", map[string]any{"kind": "note", "state": "filed", "title": "Exporter design", "project": p, "body": "flowset layout"})
	q := robin.create("robin", map[string]any{"kind": "project", "title": "Backtest finished", "area": nuro})
	a2 := robin.create("robin", map[string]any{"kind": "action", "title": "Run the backtest", "project": q})
	n2 := robin.create("robin", map[string]any{"kind": "note", "state": "filed", "title": "Backtest notes", "project": q, "body": "flowset results"})
	robin.create("robin", map[string]any{"kind": "capture", "title": "Something in the inbox"})

	// The token is made in Settings: a label that names the agent, an area.
	var made struct {
		ID, Token, Area string
		AreaTitle       string `json:"area_title"`
	}
	for _, bad := range []map[string]any{
		{"label": "nis-agent", "scopes": []string{"capture"}, "area": nis},
		{"label": "nis: agent", "scopes": []string{"mcp"}, "area": nis},
		{"label": "nis-agent", "scopes": []string{"mcp"}, "area": p},
	} {
		if code, body := robin.do("POST", "/api/v1/me/tokens", bad, nil); code != 400 && code != 404 {
			t.Errorf("%v: %d %s", bad, code, body)
		}
	}
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "nis-agent", "scopes": []string{"mcp"}, "local": true, "area": nis}, &made)
	if made.Area != nis || made.AreaTitle != "NIS" {
		t.Fatalf("the token: %+v", made)
	}
	agent := &mcpClient{t: t, url: s.url + "/mcp", token: made.Token}
	all := s.mcp("robin", "mcp")

	// Reading.
	if got := titles(agent.ok("list_next_actions", map[string]any{"all": true}), "items"); got != "Sketch the exporter" {
		t.Errorf("next actions: %s", got)
	}
	if got := titles(all.ok("list_next_actions", map[string]any{"all": true}), "items"); !strings.Contains(got, "Run the backtest") {
		t.Errorf("an unbound token's next actions: %s", got)
	}
	if got := titles(agent.ok("list_projects", nil), "items"); got != "Exporter rewritten" {
		t.Errorf("projects: %s", got)
	}
	if got := titles(agent.ok("list_notes", nil), "notes"); got != "Exporter design" {
		t.Errorf("notes: %s", got)
	}
	if got := titles(agent.ok("search", map[string]any{"query": "flowset"}), "hits"); got != "Exporter design" {
		t.Errorf("search: %s", got)
	}
	if got := titles(agent.ok("list_inbox", nil), "items"); got != "" {
		t.Errorf("inbox: %s", got)
	}
	plan := agent.ok("get_project", map[string]any{"id": p})
	if titles(plan, "actions") != "Sketch the exporter" || titles(plan, "notes") != "Exporter design" {
		t.Errorf("the project: %v", plan)
	}
	if out := agent.ok("get_item", map[string]any{"id": n1}); out["text"] != "flowset layout" {
		t.Errorf("a note of the area: %v", out)
	}
	for _, id := range []string{a2, n2, q, nuro} {
		for _, tool := range []string{"get_item", "get_project"} {
			_, text, failed, _ := agent.call(tool, map[string]any{"id": id})
			if _, missing, _, _ := agent.call(tool, map[string]any{"id": "01NOSUCHITEM"}); !failed || strings.Replace(text, id, "X", 1) != strings.Replace(missing, "01NOSUCHITEM", "X", 1) {
				t.Errorf("%s on %s outside the area: %q, a missing one: %q", tool, id, text, missing)
			}
		}
	}
	_, tools := agent.post("tools/list", nil)
	if list, _ := tools["result"].(map[string]any)["tools"].([]any); len(list) == 0 || strings.Contains(strings.ToLower(strings.Join(func() []string {
		var names []string
		for _, x := range list {
			names = append(names, x.(map[string]any)["name"].(string))
		}
		return names
	}(), " ")), "list_events") {
		t.Errorf("tools of a bound token: %v", list)
	}

	// Writing.
	if _, text, failed, _ := agent.call("comment", map[string]any{"item_id": a2, "text": "hello"}); !failed || !strings.Contains(text, "not found") {
		t.Errorf("a comment outside the area: %s", text)
	}
	agent.ok("comment", map[string]any{"item_id": a1, "text": "Two layouts are possible.", "agent": "somebody-else"})
	thread := all.ok("get_item", map[string]any{"id": a1})["thread"].([]any)
	if by := thread[len(thread)-1].(map[string]any)["by"]; by != "nis-agent" {
		t.Errorf("the comment is signed %v", by)
	}
	if _, text, failed, _ := agent.call("add_note", map[string]any{"title": "Smuggled", "text": "x", "project": q}); !failed {
		t.Errorf("a note into another area's project: %s", text)
	}
	inProject := agent.ok("add_note", map[string]any{"title": "Spec", "text": "v1", "project": p})["id"].(string)
	inArea := agent.ok("add_note", map[string]any{"title": "Ideas", "text": "v1"})["id"].(string)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+inProject, nil, &iv)
	if iv.Project != p || !iv.Generated {
		t.Errorf("the note in the project: %+v", iv.Item)
	}
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+inArea, nil, &iv)
	if iv.Area != nis || iv.State != "filed" || iv.Project != "" {
		t.Errorf("the note without a project: area %q state %q", iv.Area, iv.State)
	}
	if got := titles(agent.ok("list_notes", nil), "notes"); !strings.Contains(got, "Spec") || !strings.Contains(got, "Ideas") {
		t.Errorf("its own notes: %s", got)
	}

	// A capture goes to the inbox; Clarify opens with the area.
	cap := agent.ok("capture", map[string]any{"text": "Reviewer: the retry loop has no upper bound"})["id"].(string)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+cap, nil, &iv)
	if iv.Kind != "capture" || iv.State != "inbox" || iv.Source.Ref != "nis-agent" {
		t.Errorf("the capture: %s %s from %q", iv.Kind, iv.State, iv.Source.Ref)
	}
	var wz struct {
		Step struct {
			Fields []struct{ Key, Value string }
		}
	}
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]any{"item": cap}, &wz)
	area := ""
	for _, f := range wz.Step.Fields {
		if f.Key == "area" {
			area = f.Value
		}
	}
	if area != nis {
		t.Errorf("Clarify opens with area %q, want %q (fields %+v)", area, nis, wz.Step.Fields)
	}

	// Reports: under its own name, and it sees its own work only.
	all.ok("report", map[string]any{"agent": "nuro-agent", "session": "s1", "status": "working", "message": "Backtest running", "title": "Backtest"})
	agent.ok("report", map[string]any{"agent": "nuro-agent", "session": "s1", "status": "needs_you", "message": "Which layout?", "title": "Exporter"})
	work := agent.ok("list_agent_work", nil)["work"].([]any)
	if len(work) != 1 || work[0].(map[string]any)["agent"] != "nis-agent" || work[0].(map[string]any)["title"] != "Exporter" {
		t.Errorf("its work: %v", work)
	}
	if got := len(all.ok("list_agent_work", nil)["work"].([]any)); got != 2 {
		t.Errorf("an unbound token sees %d pieces of work, want 2", got)
	}
	// Its own task is readable though it sits in the inbox.
	agent.ok("get_item", map[string]any{"id": work[0].(map[string]any)["id"]})
}
