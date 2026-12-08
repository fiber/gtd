package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// mcpClient calls the MCP endpoint with a token.
type mcpClient struct {
	t     *testing.T
	url   string
	token string
	id    int
}

func (s *site) mcp(user string, scopes ...string) *mcpClient {
	s.t.Helper()
	plain, tok, err := s.st.AddToken(user, "assistant", "", scopes)
	if err != nil {
		s.t.Fatal(err)
	}
	// An assistant on our own machines: it reads what a space with the
	// default AI setting (local) holds. cloudMCP is the other kind.
	if _, err := s.st.SetTokenLocal(user, tok.ID, true); err != nil {
		s.t.Fatal(err)
	}
	return &mcpClient{t: s.t, url: s.url + "/mcp", token: plain}
}

// cloudMCP is an assistant that does not run on our own machines: what a
// newly made token is.
func (s *site) cloudMCP(user string) *mcpClient {
	s.t.Helper()
	plain, _, err := s.st.AddToken(user, "cloud assistant", "", []string{store.ScopeMCP})
	if err != nil {
		s.t.Fatal(err)
	}
	return &mcpClient{t: s.t, url: s.url + "/mcp", token: plain}
}

// post sends one JSON-RPC message and returns the HTTP status and the answer.
func (c *mcpClient) post(method string, params any, header ...string) (int, map[string]any) {
	c.t.Helper()
	c.id++
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	req, _ := http.NewRequest("POST", c.url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	var out map[string]any
	json.Unmarshal(data, &out)
	return res.StatusCode, out
}

// call runs a tool. It returns the tool's result decoded from its text, the
// text itself, whether the tool failed, and the protocol error code if the
// call was refused.
func (c *mcpClient) call(tool string, args any) (out map[string]any, text string, failed bool, code float64) {
	c.t.Helper()
	status, res := c.post("tools/call", map[string]any{"name": tool, "arguments": args})
	if status != 200 {
		c.t.Fatalf("%s: HTTP %d", tool, status)
	}
	if e, _ := res["error"].(map[string]any); e != nil {
		return nil, e["message"].(string), false, e["code"].(float64)
	}
	result := res["result"].(map[string]any)
	text = result["content"].([]any)[0].(map[string]any)["text"].(string)
	json.Unmarshal([]byte(text), &out)
	return out, text, result["isError"] == true, 0
}

// ok runs a tool that must succeed.
func (c *mcpClient) ok(tool string, args any) map[string]any {
	c.t.Helper()
	out, text, failed, code := c.call(tool, args)
	if failed || code != 0 {
		c.t.Fatalf("%s %v: %s (code %v)", tool, args, text, code)
	}
	return out
}

func titles(out map[string]any, key string) string {
	var got []string
	list, _ := out[key].([]any)
	for _, x := range list {
		got = append(got, x.(map[string]any)["title"].(string))
	}
	return strings.Join(got, " | ")
}

// TestMCPDoor: who gets in, and with what.
func TestMCPDoor(t *testing.T) {
	s := newSite(t)
	full, capture := s.mcp("robin", store.ScopeMCP), s.mcp("robin", store.ScopeCapture)

	status, out := full.post("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "t", "version": "0"}})
	res, _ := out["result"].(map[string]any)
	if status != 200 || res["protocolVersion"] != "2025-06-18" || res["serverInfo"].(map[string]any)["name"] != "gtd" || !strings.Contains(res["instructions"].(string), "report") {
		t.Fatalf("initialize: %d %v", status, out)
	}
	names := func(c *mcpClient) string {
		_, out := c.post("tools/list", nil)
		var got []string
		for _, x := range out["result"].(map[string]any)["tools"].([]any) {
			tool := x.(map[string]any)
			if tool["description"] == "" || tool["inputSchema"].(map[string]any)["type"] != "object" {
				t.Errorf("tool %v has no description or schema", tool["name"])
			}
			got = append(got, tool["name"].(string))
		}
		return strings.Join(got, " ")
	}
	if got, want := names(full), "capture comment report need standing ask list_inbox list_next_actions list_waiting_for list_questions list_projects get_item get_attachment get_project search list_notes add_note update_note list_events list_agent_work"; got != want {
		t.Errorf("tools of an mcp token: %s", got)
	}
	// A capture-only token drops follow-ups and reads nothing.
	if got := names(capture); got != "capture" {
		t.Errorf("tools of a capture token: %s", got)
	}
	if _, _, _, code := capture.call("list_inbox", map[string]any{}); code != -32602 {
		t.Errorf("a capture token reading the inbox: code %v", code)
	}
	capture.ok("capture", map[string]any{"text": "from the capture token"})

	// No token, a wrong one, a link's token, a session cookie: no way in.
	for name, token := range map[string]string{"no token": "", "a wrong token": "gtd_000000000000_" + strings.Repeat("0", 48), "not a token": "hello"} {
		c := &mcpClient{t: t, url: s.url + "/mcp", token: token}
		if status, _ := c.post("ping", nil); status != 401 {
			t.Errorf("%s: %d", name, status)
		}
	}
	linkToken, _, err := s.st.AddToken("robin", "link work", "work", []string{store.ScopeCapture, store.ScopeOutbox})
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := (&mcpClient{t: t, url: s.url + "/mcp", token: linkToken}).post("ping", nil); status != 401 {
		t.Errorf("a link's token: %d", status)
	}
	outbox, _, _ := s.st.AddToken("robin", "odd", "", []string{store.ScopeOutbox})
	if status, _ := (&mcpClient{t: t, url: s.url + "/mcp", token: outbox}).post("ping", nil); status != 403 {
		t.Errorf("a token without the scope: %d", status)
	}
	if code, _ := s.login("robin").do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}, nil); code != 401 {
		t.Errorf("a web session on the MCP endpoint: %d", code)
	}
	// The other way round: an MCP token opens no route of the web API.
	for _, path := range []string{"/api/v1/inbox", "/api/v1/me", "/api/v1/agents"} {
		req, _ := http.NewRequest("GET", s.url+path, nil)
		req.Header.Set("Authorization", "Bearer "+full.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("an MCP token on %s: %d", path, res.StatusCode)
		}
	}
	// A page of another site is refused, whatever token it has.
	if status, _ := full.post("ping", nil, "Origin", "https://elsewhere.example"); status != 403 {
		t.Errorf("another origin: %d", status)
	}
	if status, _ := full.post("ping", nil, "Origin", s.url[:strings.Index(s.url, Prefix)]); status != 200 {
		t.Errorf("our own origin: %d", status)
	}
	if code, _ := s.login("robin").do("GET", "/mcp", nil, nil); code != 401 && code != 405 {
		t.Errorf("GET: %d", code)
	}
	// A deactivated user's token is refused.
	if err := s.st.UpdateUser("robin", func(u *core.User) error { u.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if status, _ := full.post("ping", nil); status != 401 {
		t.Errorf("a deactivated user's token: %d", status)
	}
}

// TestMCPTools: each tool reads what the token's user may read and writes
// only captures and comments.
func TestMCPTools(t *testing.T) {
	s := newSite(t)
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	m := s.mcp("robin", store.ScopeMCP)

	project := robin.create("robin", map[string]any{"kind": "project", "title": "Move the office"})
	first := robin.create("robin", map[string]any{"kind": "action", "title": "Measure the rooms", "project": project, "context": "office", "time": "30m"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Order boxes", "project": project, "context": "home"})
	robin.create("robin", map[string]any{"kind": "project", "title": "Renew the lease"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Ask about the quote", "state": "waiting", "waiting_on": "Kim"})
	shared := robin.create("net", map[string]any{"kind": "action", "title": "Check the router", "owner": "robin", "context": "office"})
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Plumber call", "body": "He said the valve is from 1987."})
	private := jo.create("jo", map[string]any{"kind": "note", "title": "Jo's own", "body": "valve secrets"})
	danas := dana.create("dana", map[string]any{"kind": "action", "title": "Dana's own"})

	// capture: into the inbox, marked as written by a machine.
	out := m.ok("capture", map[string]any{"text": "Call the landlord\nabout the lease", "source_ref": "conversation 12", "space": "net"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+out["id"].(string), nil, &iv)
	if iv.Kind != core.KindCapture || iv.State != core.StInbox || iv.Space != "robin" || iv.Title != "Call the landlord" ||
		iv.Source != (core.Source{Via: core.ViaMCP, Ref: "conversation 12", By: "robin"}) || !iv.AIGenerated {
		t.Errorf("the capture: %+v", iv.Item)
	}
	if hint := s.srv.spaceHint("robin", iv.ID); hint != "net" {
		t.Errorf("the space hint: %q", hint)
	}
	for name, args := range map[string]map[string]any{
		"no text":            {"text": "  "},
		"an unknown field":   {"text": "x", "kind": "action"},
		"an agent's ref":     {"text": "x", "source_ref": "agent:a:b"},
		"too long":           {"text": strings.Repeat("x", mcpMaxText+1)},
		"text of wrong type": {"text": 5},
	} {
		if _, _, _, code := m.call("capture", args); code != -32602 {
			t.Errorf("capture with %s: code %v", name, code)
		}
	}
	if _, text, failed, _ := m.call("capture", map[string]any{"text": "x", "space": "nowhere"}); !failed || !strings.Contains(text, "nowhere") {
		t.Errorf("capture for a space the user is not in: %s", text)
	}

	// list_inbox, list_next_actions (one per project), list_waiting_for.
	if got := titles(m.ok("list_inbox", map[string]any{}), "items"); got != "Call the landlord" {
		t.Errorf("list_inbox: %s", got)
	}
	next := m.ok("list_next_actions", map[string]any{})
	if got := titles(next, "items"); got != "Measure the rooms | Check the router" {
		t.Errorf("list_next_actions: %s", got)
	}
	if lead := next["items"].([]any)[0].(map[string]any); lead["more_in_project"] != float64(1) || lead["project"] != "Move the office" || lead["id"] != first || lead["time"] != "30m" {
		t.Errorf("the project's lead: %v", lead)
	}
	if got := titles(m.ok("list_next_actions", map[string]any{"all": true}), "items"); got != "Measure the rooms | Order boxes | Check the router" {
		t.Errorf("all next actions: %s", got)
	}
	if got := titles(m.ok("list_next_actions", map[string]any{"context": []string{"home"}}), "items"); got != "Order boxes" {
		t.Errorf("next actions at home: %s", got)
	}
	if got := titles(m.ok("list_next_actions", map[string]any{"space": "net"}), "items"); got != "Check the router" {
		t.Errorf("next actions of one space: %s", got)
	}
	if out := m.ok("list_next_actions", map[string]any{"all": true, "limit": 2}); len(out["items"].([]any)) != 2 || out["more"] != float64(1) {
		t.Errorf("a limit: %v", out)
	}
	if got := titles(m.ok("list_waiting_for", map[string]any{}), "items"); got != "Ask about the quote" {
		t.Errorf("list_waiting_for: %s", got)
	}

	// list_projects: each with its next action, or stuck.
	projects := m.ok("list_projects", map[string]any{})["items"].([]any)
	if len(projects) != 2 || projects[0].(map[string]any)["next_action"] != "Measure the rooms" || projects[0].(map[string]any)["stuck"] != nil ||
		projects[1].(map[string]any)["title"] != "Renew the lease" || projects[1].(map[string]any)["stuck"] != true {
		t.Errorf("list_projects: %v", projects)
	}
	plan := m.ok("get_project", map[string]any{"id": project})
	if titles(plan, "projects") != "Move the office" || titles(plan, "actions") != "Measure the rooms | Order boxes" {
		t.Errorf("get_project: %v", plan)
	}
	if _, text, failed, _ := m.call("get_project", map[string]any{"id": note}); !failed || !strings.Contains(text, "not a project") {
		t.Errorf("get_project of a note: %s", text)
	}

	// comment and get_item: the thread says who wrote what.
	m.ok("comment", map[string]any{"item_id": note, "text": "The valve can still be ordered.", "agent": "researcher"})
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": note, "payload": map[string]string{"body": "Good."}}}}, nil)
	item := m.ok("get_item", map[string]any{"id": note})
	thread := item["thread"].([]any)
	if item["title"] != "Plumber call" || item["text"] != "He said the valve is from 1987." || len(thread) != 2 ||
		thread[0].(map[string]any)["by"] != "researcher" || thread[0].(map[string]any)["agent"] != true ||
		thread[1].(map[string]any)["by"] != "Robin" || thread[1].(map[string]any)["text"] != "Good." {
		t.Errorf("get_item: %v", item)
	}
	var comments []struct {
		Author, From, Body string
	}
	robin.ok("GET", "/api/v1/items/"+note+"/comments", nil, &comments)
	if comments[0].Author != "robin" || comments[0].From != "researcher" {
		t.Errorf("the comment as stored: %+v", comments[0])
	}
	// The comment changed nothing about the item.
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	if iv.Rev != 1 || iv.State != core.StUnsorted {
		t.Errorf("the item after a comment: rev %d state %s", iv.Rev, iv.State)
	}
	m.ok("comment", map[string]any{"item_id": shared, "text": "Seen in the shared space."})

	// Nothing of a space the user is not in: not by id, not by search.
	for _, id := range []string{private, danas} {
		if _, text, failed, _ := m.call("get_item", map[string]any{"id": id}); !failed || !strings.Contains(text, "not found") {
			t.Errorf("get_item of another user's item: %s", text)
		}
		if _, text, failed, _ := m.call("comment", map[string]any{"item_id": id, "text": "x"}); !failed || !strings.Contains(text, "not found") {
			t.Errorf("comment on another user's item: %s", text)
		}
	}
	found := m.ok("search", map[string]any{"query": "valve"})
	if titles(found, "hits") != "Plumber call" || found["by_meaning"] != "off" {
		t.Errorf("search: %v", found)
	}
	if got := titles(m.ok("search", map[string]any{"query": "router", "space": "robin"}), "hits"); got != "" {
		t.Errorf("search in one space: %s", got)
	}
	if _, _, _, code := m.call("search", map[string]any{"query": " "}); code != -32602 {
		t.Errorf("an empty search: code %v", code)
	}
	if _, _, _, code := m.call("delete_item", map[string]any{"id": note}); code != -32602 {
		t.Errorf("a tool that does not exist: code %v", code)
	}
}

// TestMCPRateLimit: one token's calls per minute are bounded.
func TestMCPRateLimit(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 9, 0, 30, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	m, other := s.mcp("robin", store.ScopeMCP), s.mcp("robin", store.ScopeMCP)
	for i := 0; i < mcpPerMin; i++ {
		if status, _ := m.post("ping", nil); status != 200 {
			t.Fatalf("call %d: %d", i+1, status)
		}
	}
	if status, _ := m.post("ping", nil); status != 429 {
		t.Errorf("one call too many: %d", status)
	}
	if status, _ := other.post("ping", nil); status != 200 {
		t.Errorf("another token in the same minute: %d", status)
	}
	now = now.Add(time.Minute)
	if status, _ := m.post("ping", nil); status != 200 {
		t.Errorf("the next minute: %d", status)
	}
}

// TestMCPNotes: an assistant can read the user's notes and add one when
// asked: always a note, never anything else, and only where the user may
// write.
func TestMCPNotes(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	m := s.mcp("robin", store.ScopeMCP)
	project := robin.create("robin", map[string]any{"kind": "project", "title": "Move the office"})
	old := robin.create("robin", map[string]any{"kind": "note", "title": "Old plan", "body": "The valve plan of last year."})
	var o ItemView
	robin.ok("GET", "/api/v1/items/"+old, nil, &o)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": old, "base_rev": o.Rev,
		"changes": []map[string]any{{"field": "state", "new": "archived"}}}}}, nil)
	robin.create("robin", map[string]any{"kind": "note", "title": "Plumber call", "body": "He said the valve is from 1987."})
	jo.create("jo", map[string]any{"kind": "note", "title": "Jo's own", "body": "valve secrets"})

	out := m.ok("add_note", map[string]any{"title": "  Summary of\nthe move ", "text": "## Where we stand\n\n- boxes ordered"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+out["id"].(string), nil, &iv)
	if iv.Kind != core.KindNote || iv.State != core.StUnsorted || iv.Space != "robin" || iv.Title != "Summary of the move" ||
		iv.Body != "## Where we stand\n\n- boxes ordered" || !iv.Generated || iv.UpdatedBy != "robin" {
		t.Errorf("the note: %+v", iv.Item)
	}
	filed := m.ok("add_note", map[string]any{"title": "Minutes", "text": "We agreed on Friday.", "project": project})
	robin.ok("GET", "/api/v1/items/"+filed["id"].(string), nil, &iv)
	if iv.State != core.StFiled || iv.Project != project {
		t.Errorf("the filed note: %s %s", iv.State, iv.Project)
	}
	team := m.ok("add_note", map[string]any{"title": "For the team", "text": "x", "space": "net"})
	robin.ok("GET", "/api/v1/items/"+team["id"].(string), nil, &iv)
	if iv.Space != "net" {
		t.Errorf("the team's note is in %q", iv.Space)
	}
	for name, args := range map[string]map[string]any{
		"no title":         {"title": " ", "text": "x"},
		"no text":          {"title": "x", "text": ""},
		"another kind":     {"title": "x", "text": "x", "kind": "action"},
		"a state":          {"title": "x", "text": "x", "state": "archived"},
		"a very long text": {"title": "x", "text": strings.Repeat("x", mcpMaxText+1)},
	} {
		if _, _, _, code := m.call("add_note", args); code != -32602 {
			t.Errorf("add_note with %s: code %v", name, code)
		}
	}
	if _, text, failed, _ := m.call("add_note", map[string]any{"title": "x", "text": "x", "space": "jo"}); !failed {
		t.Errorf("a note into a space the user is not in: %s", text)
	}
	if _, text, failed, _ := m.call("add_note", map[string]any{"title": "x", "text": "x", "project": "nope"}); !failed {
		t.Errorf("a note into a project that is not there: %s", text)
	}

	// list_notes: newest first, with the day written, without what was put away and without others' notes.
	notes := m.ok("list_notes", map[string]any{})
	if got := titles(notes, "notes"); got != "For the team | Minutes | Summary of the move | Plumber call" {
		t.Errorf("list_notes: %s", got)
	}
	if first := notes["notes"].([]any)[0].(map[string]any); len(first["written"].(string)) != 10 {
		t.Errorf("no day on a note: %v", first)
	}
	if got := titles(m.ok("list_notes", map[string]any{"query": "valve"}), "notes"); got != "Plumber call" {
		t.Errorf("list_notes by words: %s", got)
	}
	if got := titles(m.ok("list_notes", map[string]any{"state": "archived"}), "notes"); got != "Old plan" {
		t.Errorf("archived notes when asked for: %s (%s)", got, old)
	}
	if got := titles(m.ok("list_notes", map[string]any{"project": project}), "notes"); got != "Minutes" {
		t.Errorf("a project's notes: %s", got)
	}
	// A capture-only token gets neither.
	c := s.mcp("robin", store.ScopeCapture)
	if _, _, _, code := c.call("add_note", map[string]any{"title": "x", "text": "x"}); code != -32602 {
		t.Errorf("add_note with a capture token: code %v", code)
	}
}
