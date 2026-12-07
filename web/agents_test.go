package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// linkCall is a request with a link's token, as an agent's runner makes it.
func linkCall(t *testing.T, s *site, token, method, path string, in any) (int, string) {
	t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, s.url+path, body)
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data)
}

// TestAgentReports: a session reports through MCP. Its first report makes a
// capture, later ones follow it wherever the user files it, the user is told
// when they are needed, and the agent reads their answer in its next report.
func TestAgentReports(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin") // the agents here are cloud agents: the space says its text may go there
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { now = now.Add(time.Minute); return now }
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP)
	report := func(session, status, message string) map[string]any {
		t.Helper()
		return m.ok("report", map[string]any{"agent": "builder", "session": session, "status": status, "message": message, "title": "Fix the login page"})
	}
	type run struct {
		ID, Title, Kind, State, Agent, Status, Line string
		Handed                                      bool
	}
	list := func() ([]run, int) {
		t.Helper()
		var out struct {
			Runs    []run
			Waiting int
		}
		robin.ok("GET", "/api/v1/agents", nil, &out)
		return out.Runs, out.Waiting
	}

	first := report("run-7", core.AgentWorking, "Reading the code.")
	id := first["item_id"].(string)
	if first["started"] != true || first["state"] != core.StInbox || len(first["user_wrote"].([]any)) != 0 {
		t.Fatalf("the first report: %v", first)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	if iv.Kind != core.KindCapture || iv.Title != "Fix the login page" || iv.Space != "robin" || !iv.AIGenerated ||
		iv.Source != (core.Source{Via: core.ViaMCP, Ref: "agent:builder:run-7", By: "robin"}) {
		t.Fatalf("the session's capture: %+v", iv.Item)
	}
	// The same session reports again: no second capture.
	if again := report("run-7", core.AgentNeedsYou, "Which branch should this go to?\nmain or release?"); again["item_id"] != id || again["started"] != false {
		t.Errorf("the second report: %v", again)
	}
	var inbox struct {
		Captures      []struct{ ID string }
		Notifications []struct{ Type, From, Item string }
	}
	robin.ok("GET", "/api/v1/inbox", nil, &inbox)
	if len(inbox.Captures) != 1 || len(inbox.Notifications) != 1 || inbox.Notifications[0].Type != core.NoteAgentNeedsYou ||
		inbox.Notifications[0].From != "builder" || inbox.Notifications[0].Item != id {
		t.Errorf("the inbox: %+v", inbox)
	}
	runs, waiting := list()
	if len(runs) != 1 || waiting != 1 || runs[0] != (run{ID: id, Title: "Fix the login page", Kind: "capture", State: "inbox", Agent: "builder", Status: "needs_you", Line: "Which branch should this go to?"}) {
		t.Errorf("the list: %+v, %d waiting", runs, waiting)
	}

	// The user clarifies the capture into an action: the reference stays, so
	// the next report finds it there.
	var w struct {
		Session string
		Done    bool
	}
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{"item": id}, &w)
	robin.ok("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": "apply",
		"values": map[string]string{"kind": "action", "title": "Review the login fix", "context": "computer"}}, &w)
	if !w.Done {
		t.Fatal("clarify did not finish")
	}
	// The user answers in the thread: the work is the agent's again.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": id, "payload": map[string]string{"body": "main"}}}}, nil)
	if runs, waiting := list(); len(runs) != 1 || waiting != 0 || runs[0].Status != "working" || runs[0].Kind != "action" || runs[0].Title != "Review the login fix" {
		t.Errorf("after the answer: %+v, %d waiting", runs, waiting)
	}
	done := report("run-7", core.AgentDone, "Merged into main.")
	wrote := done["user_wrote"].([]any)
	if done["item_id"] != id || done["state"] != core.StNext || len(wrote) != 1 || wrote[0].(map[string]any)["text"] != "main" || wrote[0].(map[string]any)["by"] != "Robin" {
		t.Errorf("the report after the answer: %v", done)
	}
	// The report changed nothing but the thread.
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	if iv.State != core.StNext || iv.Title != "Review the login fix" || iv.Context != "computer" {
		t.Errorf("the item after the reports: %+v", iv.Item)
	}

	// More work: another session that failed, one that runs, and an action
	// handed to an agent's link.
	report("run-8", core.AgentFailed, "The tests do not build.")
	report("run-9", core.AgentWorking, "Halfway.")
	var links struct {
		Links []struct{ Name, Token string }
	}
	robin.ok("POST", "/api/v1/me/links", map[string]string{"name": "helper"}, &links)
	token, _ := splitCode(links.Links[0].Token)
	handed := robin.create("robin", map[string]any{"kind": "action", "title": "Find three hotels"})
	robin.ok("POST", "/api/v1/items/"+handed+"/handover", map[string]string{"link": "helper"}, nil)
	if runs, _ := list(); len(runs) != 3 {
		t.Errorf("a link nobody collects from yet counts as a person's: %+v", runs)
	}
	// The runner comes to collect and says what it is.
	if code, body := linkCall(t, s, token, "GET", "/api/v1/outbox?agent=1", nil); code != 200 || !strings.Contains(body, "Find three hotels") {
		t.Fatalf("the runner's outbox: %d %s", code, body)
	}
	if code, body := linkCall(t, s, token, "POST", "/api/v1/outbox/notes", []linkNote{
		{ID: "q1", Origin: handed, To: noteToOrigin, Kind: noteOutcome, Outcome: core.OutcomeHandedBack, Text: "Which city?"}}); code != 200 || !strings.Contains(body, "q1") {
		t.Fatalf("the runner's question: %d %s", code, body)
	}
	runs, waiting = list()
	var got []string
	for _, r := range runs {
		got = append(got, r.Status+":"+r.Line)
	}
	// Questions first, the older first; then the failure, what is done, what runs.
	want := "needs_you:Which city? | failed:The tests do not build. | done:Merged into main. | working:Halfway."
	if strings.Join(got, " | ") != want || waiting != 2 || !runs[0].Handed || runs[0].Agent != "helper" || runs[0].Line != "Which city?" {
		t.Errorf("the list:\n got %s\nwant %s (%d waiting, %+v)", strings.Join(got, " | "), want, waiting, runs[0])
	}
	// The same through MCP, for an agent that looks after other agents.
	work := m.ok("list_agent_work", map[string]any{"limit": 2})
	if rows := work["work"].([]any); len(rows) != 2 || work["more"] != float64(2) || rows[0].(map[string]any)["status"] != "needs_you" || rows[0].(map[string]any)["agent"] != "helper" {
		t.Errorf("list_agent_work: %v", work)
	}

	// When the user closes an item, its work is off the list, and the agent
	// is told so with its next report.
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": id, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	if runs, _ := list(); len(runs) != 3 {
		t.Errorf("after closing one: %+v", runs)
	}
	if late := report("run-7", core.AgentWorking, "One more thing."); late["closed_by_user"] != true || late["item_id"] != id {
		t.Errorf("a report on closed work: %v", late)
	}

	// Another user sees none of it, and their session with the same names is their own.
	if code, body := s.login("dana").do("GET", "/api/v1/agents", nil, nil); code != 200 || !strings.Contains(body, `"runs":[]`) {
		t.Errorf("dana's list: %d %s", code, body)
	}
	theirs := s.mcp("dana", store.ScopeMCP).ok("report", map[string]any{"agent": "builder", "session": "run-7", "status": "working", "message": "Dana's task."})
	if theirs["started"] != true || theirs["item_id"] == id {
		t.Errorf("another user's session with the same name: %v", theirs)
	}
	for name, args := range map[string]map[string]any{
		"an unknown status": {"agent": "builder", "session": "s", "status": "thinking", "message": "x"},
		"no message":        {"agent": "builder", "session": "s", "status": "working", "message": " "},
		"no session":        {"agent": "builder", "session": "", "status": "working", "message": "x"},
		"a name with colon": {"agent": "a:b", "session": "s", "status": "working", "message": "x"},
		"no agent":          {"session": "s", "status": "working", "message": "x"},
	} {
		if _, _, _, code := m.call("report", args); code != -32602 {
			t.Errorf("report with %s: code %v", name, code)
		}
	}
}

// TestWaitingForAnAgentHandsOver: setting "waiting for" to the name of an
// agent's link gives the action to that agent; the name of a person's link,
// or of nobody's, sends nothing anywhere.
func TestWaitingForAnAgentHandsOver(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	var links struct {
		Links []struct{ Name, Token string }
	}
	code := func(name string) string {
		robin.ok("POST", "/api/v1/me/links", map[string]string{"name": name}, &links)
		for _, l := range links.Links {
			if l.Name == name {
				token, _ := splitCode(l.Token)
				return token
			}
		}
		t.Fatalf("no link %q in %+v", name, links.Links)
		return ""
	}
	work, home, person := code("Claude@Work"), code("Claude@Home"), code("kim-server")
	outbox := func(token, query string) string {
		_, body := linkCall(t, s, token, "GET", "/api/v1/outbox"+query, nil)
		return body
	}
	// The runners have come once: these two links are agents'. The third is a person's server.
	outbox(work, "?agent=1")
	outbox(home, "?agent=1")
	wait := func(title, on string) string {
		id := robin.create("robin", map[string]any{"kind": "action", "title": title})
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": iv.Rev,
			"changes": []map[string]any{{"field": "waiting_on", "new": on}}}}}, nil)
		return id
	}
	atWork := wait("Review the proposal", "claude@work") // lower case: the same agent
	wait("Sort the photos", "Claude@Home")
	wait("Ask about the keys", "kim-server")
	wait("Ask the landlord", "Mr Brown")
	if b := outbox(work, "?agent=1"); !strings.Contains(b, "Review the proposal") || strings.Contains(b, "Sort the photos") {
		t.Errorf("the work agent's outbox: %s", b)
	}
	if b := outbox(home, "?agent=1"); !strings.Contains(b, "Sort the photos") || strings.Contains(b, "Review the proposal") {
		t.Errorf("the home agent's outbox: %s", b)
	}
	if b := outbox(person, ""); strings.Contains(b, "Ask about the keys") {
		t.Errorf("a person's server was sent an action by its name alone: %s", b)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+atWork, nil, &iv)
	if iv.State != core.StWaiting || iv.HandedTo != "Claude@Work" || !slices.Contains(iv.Options.People, "Claude@Home") || slices.Contains(iv.Options.People, "kim-server") {
		t.Errorf("the handed action: state %s, handed to %q, offered %v", iv.State, iv.HandedTo, iv.Options.People)
	}
	// Setting the same name again hands nothing over twice.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": atWork, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "waiting_on", "new": "Claude@Work"}}}}}, nil)
	if n := strings.Count(outbox(work, "?agent=1"), "Review the proposal"); n != 1 {
		t.Errorf("the action is in the outbox %d times", n)
	}
}

// anyAI sets a space's AI setting to "any": its text may go to a cloud AI,
// so nothing in it is restricted by the space.
func anyAI(t *testing.T, s *site, space string) {
	t.Helper()
	if err := s.st.UpdateSpace(space, func(sp *core.Space) error { sp.AI = core.AIAny; return nil }); err != nil {
		t.Fatal(err)
	}
}

// TestAgentNeed: an agent that needs the user says in one line what for.
// That line leads its report, so the lists show it, and the page of the
// action that waits for the agent names it with who said it.
func TestAgentNeed(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP)
	report := func(args map[string]any) map[string]any {
		args["agent"], args["session"], args["title"] = "builder", "run-9", "Ship the exporter"
		return m.ok("report", args)
	}
	id := report(map[string]any{"status": "working", "message": "Started."})["item_id"].(string)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "transition", "item": id, "base_rev": 1, "changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}}}}, nil)
	var nv ItemView
	robin.ok("GET", "/api/v1/items/"+id, nil, &nv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "patch", "item": id, "base_rev": nv.Rev, "changes": []map[string]any{{"field": "waiting_on", "new": "builder"}}}}}, nil)
	report(map[string]any{"status": "needs_you", "need": "  Push the two commits\n to Gerrit ", "message": "All seven changes are merged. Not done yet:\n- the fixes"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	if iv.State != core.StWaiting {
		t.Fatalf("the action does not wait: %s", iv.State)
	}
	if iv.Back != core.AgentNeedsYou || iv.BackFrom != "builder" || iv.BackLine != "Push the two commits to Gerrit" || iv.BackLineAt.IsZero() {
		t.Errorf("what it needs: %q from %q, %q", iv.Back, iv.BackFrom, iv.BackLine)
	}
	var out struct {
		Runs []struct{ Line, Status string }
	}
	robin.ok("GET", "/api/v1/agents", nil, &out)
	if len(out.Runs) != 1 || out.Runs[0].Line != "Push the two commits to Gerrit" {
		t.Errorf("the list: %+v", out.Runs)
	}
	// Said twice, it stands there once; with another status it is not a need.
	report(map[string]any{"status": "needs_you", "need": "Decide on the layout", "message": "Decide on the layout\nTwo ways."})
	report(map[string]any{"status": "working", "need": "Nothing", "message": "On it again."})
	var th []struct{ Body string }
	robin.ok("GET", "/api/v1/items/"+id+"/comments", nil, &th)
	if n := len(th); n < 2 || th[n-2].Body != "Decide on the layout\nTwo ways." || th[n-1].Body != "On it again." {
		t.Errorf("the thread: %+v", th)
	}
	if _, _, _, code := m.call("report", map[string]any{"agent": "builder", "session": "run-9", "status": "needs_you", "need": strings.Repeat("x", 201), "message": "m"}); code != -32602 {
		t.Errorf("a need of 201 characters: %v", code)
	}
}

// "An agent needs you" is not dismissed by hand: it stays under From others
// until the user has answered, and then goes by itself.
func TestNeedHolds(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP)
	id := m.ok("report", map[string]any{"agent": "builder", "session": "run-3", "title": "Ship the exporter", "status": "needs_you", "need": "Pick the format", "message": "Two ways."})["item_id"].(string)
	type inbox struct {
		Notifications []struct {
			Item, Type string
			Holds      bool
		}
	}
	var in inbox
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 1 || in.Notifications[0].Item != id || !in.Notifications[0].Holds {
		t.Fatalf("the notice: %+v", in.Notifications)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	if !iv.NoticeHolds || len(iv.Notices) != 1 {
		t.Errorf("the page: holds %v, %d notices", iv.NoticeHolds, len(iv.Notices))
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": id, "payload": map[string]string{"body": "The second."}}}}, nil)
	in = inbox{}
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 0 {
		t.Errorf("answered, and the notice is still there: %+v", in.Notifications)
	}
	// Done is news, not a thing to do: it can be dismissed.
	m.ok("report", map[string]any{"agent": "builder", "session": "run-3", "title": "Ship the exporter", "status": "done", "message": "Shipped."})
	in = inbox{}
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 1 || in.Notifications[0].Holds {
		t.Errorf("after done: %+v", in.Notifications)
	}
}

// TestTrashIsEmptied: a trashed item's page says when it goes; once it is
// gone, its page is not found, what was said about it under From others
// goes with it, and Recent still answers.
func TestTrashIsEmptied(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP)
	id := m.ok("report", map[string]any{"agent": "builder", "session": "run-5", "title": "Old task", "status": "done", "message": "Shipped."})["item_id"].(string)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	if iv.Expunges != "" {
		t.Errorf("not in the trash, and it goes on %q", iv.Expunges)
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "transition", "item": id, "base_rev": iv.Rev, "changes": []map[string]any{{"field": "state", "new": "trashed"}}}}}, nil)
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	if want := iv.Updated.AddDate(0, 0, core.TrashDays).In(s.st.Now().Location()).Format("2006-01-02"); iv.Expunges != want {
		t.Errorf("it goes on %q, want %q", iv.Expunges, want)
	}
	var in struct{ Notifications []struct{ Item string } }
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 1 {
		t.Fatalf("the notice: %+v", in.Notifications)
	}
	if n, _, err := s.st.Expunge(s.st.Now().AddDate(0, 0, core.TrashDays+1)); err != nil || n != 1 {
		t.Fatalf("emptying the trash: %d, %v", n, err)
	}
	if code, _ := robin.do("GET", "/api/v1/items/"+id, nil, nil); code != 404 {
		t.Errorf("the removed item's page: %d", code)
	}
	in.Notifications = nil
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 0 {
		t.Errorf("a notice about what is gone: %+v", in.Notifications)
	}
	if code, body := robin.do("GET", "/api/v1/recent", nil, nil); code != 200 || strings.Contains(body, id) {
		t.Errorf("recent: %d %s", code, body)
	}
}

// TestAgentNeeds: an agent at work on a task puts tasks it cannot do itself
// into the user's inbox; its own task is blocked until they are done, and
// Clarify offers the task's project for them.
func TestAgentNeeds(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP)
	me := map[string]any{"agent": "builder", "session": "run-7"}
	with := func(kv map[string]any) map[string]any {
		for k, v := range me {
			kv[k] = v
		}
		return kv
	}
	task := m.ok("report", with(map[string]any{"title": "Ship the exporter", "status": "working", "message": "Started."}))["item_id"].(string)
	// The user files the task under a project.
	var proj struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "Exporter shipped"}, &proj)
	ops := func(list ...map[string]any) {
		t.Helper()
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": list}, nil)
	}
	become := func(id, kind, state string) {
		t.Helper()
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		ops(map[string]any{"type": "transition", "item": id, "base_rev": iv.Rev, "changes": []map[string]any{{"field": "kind", "new": kind}, {"field": "state", "new": state}}})
	}
	become(proj.ID, "project", "active")
	become(task, "action", "next")
	var tv ItemView
	robin.ok("GET", "/api/v1/items/"+task, nil, &tv)
	ops(map[string]any{"type": "patch", "item": task, "base_rev": tv.Rev, "changes": []map[string]any{{"field": "project", "new": proj.ID}}})

	type need struct{ ID, Title, State, With, Result string }
	type standing struct {
		ItemID  string `json:"item_id"`
		Needs   []need
		Blocked bool
	}
	call := func(tool string, args map[string]any) standing {
		t.Helper()
		var st standing
		b, _ := json.Marshal(m.ok(tool, args))
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := call("need", with(map[string]any{"task": "Open port 8443 on the staging firewall", "details": "The exporter listens there.\nI check with a connect."}))
	st = call("need", with(map[string]any{"task": "Create the bucket exports-staging"}))
	st = call("need", with(map[string]any{"task": "Open port 8443 on the staging firewall"})) // asked twice
	if st.ItemID != task || len(st.Needs) != 2 || !st.Blocked || st.Needs[0].State != "open" || st.Needs[0].Title != "Open port 8443 on the staging firewall" {
		t.Fatalf("after need: %+v", st)
	}
	port, bucket := st.Needs[0].ID, st.Needs[1].ID

	// They are captures in the inbox, tied to the task; the task says what it waits for.
	var in struct{ Captures []struct{ ID string } }
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	found := 0
	for _, c := range in.Captures {
		if c.ID == port || c.ID == bucket {
			found++
		}
	}
	var pv ItemView
	robin.ok("GET", "/api/v1/items/"+port, nil, &pv)
	robin.ok("GET", "/api/v1/items/"+task, nil, &tv)
	if found != 2 || pv.Kind != core.KindCapture || pv.NeededFor == nil || pv.NeededFor.ID != task || pv.NeededBy != "builder" || !strings.Contains(pv.Body, "connect") {
		t.Errorf("the needed task: in inbox %d, %+v by %q, body %q", found, pv.NeededFor, pv.NeededBy, pv.Body)
	}
	if len(tv.Needs) != 2 || tv.Needs[0].Need != "open" {
		t.Errorf("the task's page: %+v", tv.Needs)
	}
	var runs struct {
		Runs []struct {
			ID, Status string
			Needs      int
			NeedsOpen  int `json:"needs_open"`
		}
	}
	robin.ok("GET", "/api/v1/agents", nil, &runs)
	if len(runs.Runs) != 1 || runs.Runs[0].Status != core.AgentBlocked || runs.Runs[0].Needs != 2 || runs.Runs[0].NeedsOpen != 2 {
		t.Errorf("the agents list: %+v", runs.Runs)
	}

	// Clarify offers the task's project first.
	var wz struct {
		Step struct {
			Fields []struct {
				Key     string
				Suggest []struct{ Value string }
			}
		}
	}
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]any{"item": port}, &wz)
	offered := ""
	for _, f := range wz.Step.Fields {
		if f.Key == "project" && len(f.Suggest) > 0 {
			offered = f.Suggest[0].Value
		}
	}
	if offered != proj.ID {
		t.Errorf("Clarify offers project %q, want %q (%+v)", offered, proj.ID, wz.Step.Fields)
	}

	// One is done (with a word on the outcome), the other dropped: the agent can go on.
	become(port, "action", "next")
	ops(map[string]any{"type": "comment", "item": port, "payload": map[string]string{"body": "Open since 14:00."}})
	if st = call("standing", me); !st.Blocked {
		t.Errorf("one open, and not blocked: %+v", st)
	}
	become(port, "action", "done")
	become(bucket, "capture", "trashed")
	st = call("standing", me)
	if st.Blocked || st.Needs[0].State != "done" || st.Needs[0].Result != "Open since 14:00." || st.Needs[1].State != "dropped" {
		t.Errorf("at the end: %+v", st)
	}
	robin.ok("GET", "/api/v1/agents", nil, &runs)
	if runs.Runs[0].Status != core.AgentWorking {
		t.Errorf("the agents list at the end: %+v", runs.Runs)
	}
	// Nobody adds such a tie by hand; the user can take it off.
	robin.ok("GET", "/api/v1/items/"+proj.ID, nil, &tv)
	if code, _ := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "patch", "item": proj.ID, "base_rev": tv.Rev, "changes": []map[string]any{{"field": "needed_for", "new": task}}}}}, nil); code == 200 {
		t.Error("needed_for was set by a patch")
	}
	// A plain capture of the agent is offered for the project too.
	id := m.ok("capture", with(map[string]any{"text": "Document the exporter's flags"}))["id"].(string)
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]any{"item": id}, &wz)
	offered = ""
	for _, f := range wz.Step.Fields {
		if f.Key == "project" && len(f.Suggest) > 0 {
			offered = f.Suggest[0].Value
		}
	}
	if offered != proj.ID {
		t.Errorf("a capture of the agent: project %q offered", offered)
	}
}

// TestAgentQueue: an action the user set to wait for one of their agents is
// on the Agents list although the agent never reported it as its own work:
// queued until the agent says a word in its thread, then working.
func TestAgentQueue(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP) // its token is labelled "assistant"
	var made [2]string
	for i, text := range []string{"BUG 01: retry on a closed socket", "BUG 02: token in the log"} {
		var c struct{ ID string }
		robin.ok("POST", "/api/v1/capture", map[string]any{"text": text}, &c)
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
			{"type": "transition", "item": c.ID, "base_rev": 1, "changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}},
			{"type": "patch", "item": c.ID, "base_rev": 2, "changes": []map[string]any{{"field": "waiting_on", "new": "Assistant"}}}}}, nil)
		made[i] = c.ID
	}
	// One that is not to be started before a day: the agent is not shown
	// it until then.
	var later struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "BUG 03: only next week"}, &later)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "transition", "item": later.ID, "base_rev": 1, "changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}},
		{"type": "patch", "item": later.ID, "base_rev": 2, "changes": []map[string]any{{"field": "waiting_on", "new": "Assistant"}, {"field": "defer_until", "new": "2099-01-01"}}}}}, nil)
	waits, _ := json.Marshal(m.ok("list_waiting_for", map[string]any{"on": "assistant"}))
	if strings.Contains(string(waits), "BUG 03") || !strings.Contains(string(waits), "BUG 01") {
		t.Errorf("what waits for the agent: %s", waits)
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "transition", "item": later.ID, "base_rev": 3, "changes": []map[string]any{{"field": "state", "new": "trashed"}}}}}, nil)
	type run struct{ ID, Status, Agent, Line string }
	list := func() map[string]run {
		var out struct{ Runs []run }
		robin.ok("GET", "/api/v1/agents", nil, &out)
		by := map[string]run{}
		for _, r := range out.Runs {
			by[r.ID] = r
		}
		return by
	}
	by := list()
	if len(by) != 2 || by[made[0]].Status != core.AgentQueued || by[made[0]].Agent != "assistant" {
		t.Fatalf("given and not started: %+v", by)
	}
	m.ok("comment", map[string]any{"item_id": made[0], "text": "Reproduced. Fix is in review.", "agent": "assistant"})
	by = list()
	if by[made[0]].Status != core.AgentWorking || by[made[0]].Line != "Reproduced. Fix is in review." || by[made[1]].Status != core.AgentQueued {
		t.Errorf("after a word of the agent: %+v", by)
	}
	// The agent says where a given action stands on the action itself, and
	// asks there: a status and a decision, not a comment that looks like any other.
	me := map[string]any{"agent": "assistant", "item_id": made[1]}
	and := func(kv map[string]any) map[string]any {
		for k, v := range me {
			kv[k] = v
		}
		return kv
	}
	st := m.ok("ask", and(map[string]any{"key": "redact", "question": "Redact the token, or drop the line?"}))
	if st["item_id"] != made[1] || st["started"] != false {
		t.Errorf("ask on a given action: %+v", st)
	}
	if by = list(); len(by) != 2 || by[made[1]].Status != core.AgentNeedsYou {
		t.Errorf("after the ask: %+v", by)
	}
	var thread []struct {
		Topic    string
		Decision *struct{ Open bool }
	}
	robin.ok("GET", "/api/v1/items/"+made[1]+"/comments", nil, &thread)
	if len(thread) != 1 || thread[0].Topic != "redact" || thread[0].Decision == nil || !thread[0].Decision.Open {
		t.Errorf("the decision on the action: %+v", thread)
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "comment", "item": made[1], "payload": map[string]string{"body": "Redact it.", "topic": "redact", "status": core.Decided}}}}, nil)
	verdict, _ := json.Marshal(m.ok("standing", me))
	if !strings.Contains(string(verdict), `"verdict":"Redact it."`) {
		t.Errorf("the standing of a given action: %s", verdict)
	}
	m.ok("report", and(map[string]any{"status": "done", "message": "Redacted and merged."}))
	if by = list(); by[made[1]].Status != core.AgentDone {
		t.Errorf("after done: %+v", by)
	}
	// Not on something that was not given to it.
	var own struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "Robin's own"}, &own)
	if _, _, _, code := m.call("report", map[string]any{"agent": "assistant", "item_id": own.ID, "status": "done", "message": "Mine now."}); code != -32602 {
		t.Errorf("a report on an item that does not wait for the agent: %v", code)
	}
	// The agent's own list holds what it began, not what it was given: a
	// program that waits tells new work from its own tasks by that.
	work, _ := json.Marshal(m.ok("list_agent_work", map[string]any{}))
	if strings.Contains(string(work), "BUG 0") {
		t.Errorf("the agent's list: %s", work)
	}
}

// TestFollowUp: what an agent asks, and what takes longer to answer, is
// made an action of the user's own that links to the task; the notice
// leaves From others, and asking twice makes one action.
func TestFollowUp(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP)
	task := m.ok("report", map[string]any{"agent": "builder", "session": "run-4", "title": "BUG 23: retrieve id is not bound", "status": "needs_you", "need": "Say whether UserAuth may be exported", "message": "It is one line."})["item_id"].(string)
	if code, _ := robin.do("POST", "/api/v1/items/"+task+"/followup", nil, nil); code != 200 {
		t.Fatalf("follow up: %d", code)
	}
	var made struct {
		ID   string
		Made bool
	}
	robin.ok("POST", "/api/v1/items/"+task+"/followup", nil, &made)
	if made.ID == "" || made.Made {
		t.Errorf("asked twice: %+v", made)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+made.ID, nil, &iv)
	if iv.Kind != core.KindAction || iv.State != core.StNext || iv.Owner != "robin" || iv.Title != "Answer builder: BUG 23: retrieve id is not bound" ||
		!strings.Contains(iv.Body, "[["+task+"]]") || !strings.Contains(iv.Body, "Say whether UserAuth may be exported") || len(iv.DerivedFrom) != 1 {
		t.Errorf("the follow-up: %+v %q", iv.Item, iv.Body)
	}
	var in struct{ Notifications []struct{ Item string } }
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 0 {
		t.Errorf("From others after the follow-up: %+v", in.Notifications)
	}
	var eng struct{ Items []struct{ ID string } }
	robin.ok("GET", "/api/v1/engage", nil, &eng)
	found := false
	for _, x := range eng.Items {
		found = found || x.ID == made.ID
	}
	if !found {
		t.Errorf("the follow-up is not among the next actions: %+v", eng.Items)
	}
	// The task still needs him on the Agents page; once he has answered,
	// there is nothing to follow up.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": task, "payload": map[string]string{"body": "Export it."}}}}, nil)
	if code, _ := robin.do("POST", "/api/v1/items/"+task+"/followup", nil, nil); code != 400 {
		t.Errorf("a follow-up for something answered: %d", code)
	}
}
