package web

import (
	"strings"
	"testing"
)

// TestDecisionsOverMCP: an agent asks under keys, the user asks back and
// decides on the item's page, and the agent reads where each decision
// stands. The Agents list counts what is open.
func TestDecisionsOverMCP(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	agent := s.mcp("robin", "mcp")
	base := map[string]any{"agent": "builder", "session": "exporter"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	states := func(out map[string]any) string {
		var got []string
		list, _ := out["decisions"].([]any)
		for _, x := range list {
			d := x.(map[string]any)
			line := d["key"].(string) + "=" + d["state"].(string)
			if v, _ := d["verdict"].(string); v != "" {
				line += "(" + v + ")"
			}
			if said, _ := d["user_wrote"].([]any); len(said) > 0 {
				line += "[" + said[len(said)-1].(map[string]any)["text"].(string) + "]"
			}
			got = append(got, line)
		}
		return strings.Join(got, " ")
	}
	out := agent.ok("ask", with(map[string]any{"key": "storage", "question": "Where do the flow records go?", "options": []string{"Files", "A database"},
		"recommend": "Files: nothing to run.", "title": "Rewrite the exporter"}))
	id := out["item_id"].(string)
	out = agent.ok("ask", with(map[string]any{"key": "api", "question": "REST or gRPC?"}))
	if got := states(out); got != "storage=waiting_for_user api=waiting_for_user" {
		t.Errorf("after two questions: %s", got)
	}
	for _, bad := range []map[string]any{{"key": "Not A Key", "question": "?"}, {"key": "", "question": "?"}} {
		if _, text, failed, code := agent.call("ask", with(bad)); !failed && code == 0 {
			t.Errorf("ask %v: %s", bad, text)
		}
	}

	type cv struct {
		ID, Topic, Status, From string
		BodyHTML                string `json:"body_html"`
		InDecision              bool   `json:"in_decision"`
		Decision                *struct {
			Key         string
			Open, Waits bool
		}
	}
	var thread []cv
	robin.ok("GET", "/api/v1/items/"+id+"/comments", nil, &thread)
	if len(thread) != 2 || thread[0].Decision == nil || thread[0].Decision.Key != "storage" || !thread[0].Decision.Open || !thread[0].Decision.Waits ||
		!strings.Contains(thread[0].BodyHTML, "<li>Files</li>") || !strings.Contains(thread[0].BodyHTML, "Recommended:") {
		t.Fatalf("the thread: %+v", thread)
	}
	var agents struct {
		Runs []struct {
			ID, Status string
			Open       int `json:"open_decisions"`
		}
	}
	robin.ok("GET", "/api/v1/agents", nil, &agents)
	if len(agents.Runs) != 1 || agents.Runs[0].Status != "needs_you" || agents.Runs[0].Open != 2 {
		t.Errorf("the Agents list: %+v", agents.Runs)
	}

	say := func(payload map[string]any) {
		t.Helper()
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": id, "payload": payload}}}, nil)
	}
	say(map[string]any{"body": "What does a database cost us to run?", "topic": "storage"})
	say(map[string]any{"body": "REST.", "topic": "api", "status": "decided"})
	say(map[string]any{"body": "Unrelated: please keep the old flags."})
	out = agent.ok("report", with(map[string]any{"status": "working", "message": "Looking into the cost."}))
	if got := states(out); got != "storage=user_asked_back[What does a database cost us to run?] api=decided(REST.)" {
		t.Errorf("after the user's turn: %s", got)
	}
	if wrote, _ := out["user_wrote"].([]any); len(wrote) != 1 || wrote[0].(map[string]any)["text"] != "Unrelated: please keep the old flags." {
		t.Errorf("what the user wrote besides: %v", out["user_wrote"])
	}
	agents.Runs = nil
	robin.ok("GET", "/api/v1/agents", nil, &agents)
	if agents.Runs[0].Status != "working" || agents.Runs[0].Open != 1 {
		t.Errorf("the agent's turn: %+v", agents.Runs)
	}
	out = agent.ok("ask", with(map[string]any{"key": "storage", "question": "A small instance, and someone has to patch it."}))
	if got := states(out); got != "storage=waiting_for_user api=decided(REST.)" {
		t.Errorf("after the agent's answer: %s", got)
	}
	say(map[string]any{"body": "Files then.", "topic": "storage", "status": "decided"})
	agents.Runs = nil
	robin.ok("GET", "/api/v1/agents", nil, &agents)
	if agents.Runs[0].Status != "working" || agents.Runs[0].Open != 0 {
		t.Errorf("all decided: %+v", agents.Runs)
	}
	// The agent cannot give the verdict itself.
	if _, text, failed, code := agent.call("report", with(map[string]any{"status": "decided", "message": "Files."})); !failed && code == 0 {
		t.Errorf("an agent's verdict: %s", text)
	}
}

// TestUpdateNote: an assistant replaces the text of a note it wrote, with
// the rev it read; not the user's notes, not another agent's, and not over
// a change it has not seen.
func TestUpdateNote(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	area := robin.create("robin", map[string]any{"kind": "area", "title": "NIS"})
	own := robin.create("robin", map[string]any{"kind": "note", "state": "filed", "title": "My own", "area": area, "body": "mine"})
	var a, b struct{ Token string }
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "nis-agent", "scopes": []string{"mcp"}, "local": true, "area": area}, &a)
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "other-agent", "scopes": []string{"mcp"}, "local": true, "area": area}, &b)
	agent, other := &mcpClient{t: t, url: s.url + "/mcp", token: a.Token}, &mcpClient{t: t, url: s.url + "/mcp", token: b.Token}
	all := s.mcp("robin", "mcp")

	made := agent.ok("add_note", map[string]any{"title": "Spec", "text": "v1"})
	id := made["id"].(string)
	if got := agent.ok("get_item", map[string]any{"id": id}); got["rev"] != float64(1) || got["written_by_assistant"] != true {
		t.Fatalf("the note as its writer reads it: %v", got)
	}
	out := agent.ok("update_note", map[string]any{"id": id, "rev": 1, "text": "v2", "title": "Spec, second draft"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	if out["rev"] != float64(2) || iv.Body != "v2" || iv.Title != "Spec, second draft" || !iv.Generated {
		t.Errorf("after the update: %v, %q %q", out, iv.Title, iv.Body)
	}
	// The user edits it; the agent's next write with the old rev is refused.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "body", "old": "v2", "new": "v2, and my remark"}}}}}, nil)
	if _, text, failed, _ := agent.call("update_note", map[string]any{"id": id, "rev": 2, "text": "v3"}); !failed || !strings.Contains(text, "changed since you read it") {
		t.Errorf("over the user's change: %s", text)
	}
	agent.ok("update_note", map[string]any{"id": id, "rev": 3, "text": "v3, with the remark"})
	for name, c := range map[string]struct {
		who *mcpClient
		id  string
	}{"the user's own note": {agent, own}, "another agent's note": {other, id}, "the user's own note, unbound token": {all, own}} {
		if _, text, failed, _ := c.who.call("update_note", map[string]any{"id": c.id, "rev": 1, "text": "x"}); !failed || !strings.Contains(text, "not a note you wrote") {
			t.Errorf("%s: %s", name, text)
		}
	}
	// An unbound assistant may replace an assistant's note.
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	all.ok("update_note", map[string]any{"id": id, "rev": iv.Rev, "text": "v4"})
}
