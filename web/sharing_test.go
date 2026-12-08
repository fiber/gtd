package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// TestSharing: one item is shared with someone outside its space. They
// read it and write in its thread, and propose an answer to an agent's
// question, which its owner sends; they change nothing and
// see nothing else; and it ends when the sharing ends.
func TestSharing(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	m := s.mcp("robin", store.ScopeMCP)
	agent := map[string]any{"agent": "builder", "session": "run-2"}
	with := func(kv map[string]any) map[string]any {
		for k, v := range agent {
			kv[k] = v
		}
		return kv
	}
	// An agent's task with a decision, and a private action beside it.
	task := m.ok("ask", with(map[string]any{"title": "Fix the exporter bugs", "key": "retry", "question": "Retry failed uploads, or report them?", "options": []string{"Retry", "Report"}}))["item_id"].(string)
	var other struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "Private: salary talk"}, &other)
	ops := func(c *client, list ...map[string]any) (int, string) {
		return c.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": list}, nil)
	}
	rev := func(id string) uint64 {
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv.Rev
	}
	for _, id := range []string{task, other.ID} {
		if code, body := ops(robin, map[string]any{"type": "transition", "item": id, "base_rev": rev(id), "changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}}); code != 200 {
			t.Fatal(body)
		}
	}
	if code, body := ops(robin, map[string]any{"type": "patch", "item": task, "base_rev": rev(task), "changes": []map[string]any{{"field": "body", "new": "Twenty-three bugs, see [[" + other.ID + "]]."}}}); code != 200 {
		t.Fatal(body)
	}
	comment := func(item, body string, extra map[string]string) map[string]any {
		p := map[string]string{"body": body}
		for k, v := range extra {
			p[k] = v
		}
		return map[string]any{"type": "comment", "item": item, "payload": p}
	}

	// Before: nothing of it exists for Dana.
	if code, _ := dana.do("GET", "/api/v1/items/"+task, nil, nil); code != 404 {
		t.Errorf("before sharing, the item: %d", code)
	}
	if code, _ := ops(dana, comment(task, "hello", nil)); code != 404 {
		t.Errorf("before sharing, a thread entry: %d", code)
	}
	// Sharing: with a person, not with oneself, a service or nobody.
	for _, bad := range []string{"robin", "nobody", ""} {
		if code, _ := robin.do("POST", "/api/v1/items/"+task+"/share", map[string]any{"user": bad}, nil); code != 400 {
			t.Errorf("shared with %q: %d", bad, code)
		}
	}
	if code, _ := dana.do("POST", "/api/v1/items/"+task+"/share", map[string]any{"user": "jo"}, nil); code != 404 {
		t.Errorf("someone else shares it: %d", code)
	}
	robin.ok("POST", "/api/v1/items/"+task+"/share", map[string]any{"user": "dana"}, nil)

	// Dana is told, finds it in her list, and reads it: the item alone.
	var in struct {
		Notifications []struct{ Item, Type, From string }
		Shared        int
	}
	dana.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 1 || in.Notifications[0].Type != core.NoteShared || in.Notifications[0].From != "@robin" || in.Shared != 1 {
		t.Errorf("Dana's inbox: %+v", in)
	}
	// The inbox only tells of it; the list is a page of its own.
	var all struct {
		Items []struct{ ID, Title, By string }
	}
	dana.ok("GET", "/api/v1/shared", nil, &all)
	if len(all.Items) != 1 || all.Items[0].ID != task || all.Items[0].By != "robin" {
		t.Errorf("what is shared with Dana: %+v", all.Items)
	}
	// When Robin changes its text, she is told; not when he changes something else.
	if code, body := ops(robin, map[string]any{"type": "patch", "item": task, "base_rev": rev(task), "changes": []map[string]any{{"field": "body", "new": "Twenty-three bugs, see [[" + other.ID + "]]. Three are urgent."}}}); code != 200 {
		t.Fatal(body)
	}
	if code, body := ops(robin, map[string]any{"type": "patch", "item": task, "base_rev": rev(task), "changes": []map[string]any{{"field": "target", "new": "2027-01-15"}}}); code != 200 {
		t.Fatal(body)
	}
	in.Notifications = nil
	dana.ok("GET", "/api/v1/inbox", nil, &in)
	updates := 0
	var note struct{ N int }
	for _, n := range in.Notifications {
		if n.Type == core.NoteSharedUpdate {
			updates++
		}
	}
	_ = note
	if updates != 1 {
		t.Errorf("Dana's notices after the text changed: %+v", in.Notifications)
	}
	code, page := dana.do("GET", "/api/v1/items/"+task, nil, nil)
	var sv map[string]any
	json.Unmarshal([]byte(page), &sv)
	if code != 200 || sv["read_only"] != true || sv["title"] != "Fix the exporter bugs" || sv["shared_by"] != "robin" || !strings.Contains(page, "Twenty-three bugs") {
		t.Fatalf("the shared page: %d %s", code, page)
	}
	if strings.Contains(page, "salary") || sv["project"] != nil || sv["transitions"] != nil || sv["viewers"] != nil {
		t.Errorf("the shared page says too much: %s", page)
	}
	// Nothing else of Robin's is hers.
	for _, path := range []string{"/api/v1/items/" + other.ID, "/api/v1/items/" + other.ID + "/comments", "/api/v1/items?space=robin", "/api/v1/spaces/robin/ops"} {
		if code, body := dana.do("GET", path, nil, nil); code == 200 {
			t.Errorf("GET %s: %d %s", path, code, body)
		}
	}
	if code, _ := jo.do("GET", "/api/v1/items/"+task, nil, nil); code != 404 {
		t.Errorf("a third person: %d", code)
	}
	// She writes in the thread, and proposes an answer; she changes nothing.
	if code, body := ops(dana, comment(task, "I would report them.", nil), comment(task, "Report", map[string]string{"topic": "retry", "status": core.Decided})); code != 200 {
		t.Fatalf("Dana's thread entries: %d %s", code, body)
	}
	for _, op := range []map[string]any{
		{"type": "patch", "item": task, "base_rev": rev(task), "changes": []map[string]any{{"field": "title", "new": "Mine now"}}},
		{"type": "transition", "item": task, "base_rev": rev(task), "changes": []map[string]any{{"field": "state", "new": "done"}}},
		comment(other.ID, "and here?", nil),
		{"type": "create", "payload": map[string]any{"kind": "action", "title": "planted"}},
	} {
		if code, body := ops(dana, op); code == 200 {
			t.Errorf("Dana's %v was taken: %s", op["type"], body)
		}
	}
	var thread []struct {
		Body, Author string
		New          bool
	}
	// Robin's page marks what he was told about and has not dismissed.
	robin.ok("GET", "/api/v1/items/"+task+"/comments", nil, &thread)
	marked := 0
	for _, c := range thread {
		if c.New && c.Author == "dana" {
			marked++
		}
	}
	if marked != 2 {
		t.Errorf("Robin's thread marks %d of Dana's two entries as new: %+v", marked, thread)
	}
	thread = nil
	dana.ok("GET", "/api/v1/items/"+task+"/comments", nil, &thread)
	if n := len(thread); n < 3 || thread[n-2].Body != "I would report them." || thread[n-2].Author != "dana" {
		t.Errorf("the thread as Dana reads it: %+v", thread)
	}
	// Robin is told, and the agent has its verdict.
	in.Notifications = nil
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	told := false
	for _, n := range in.Notifications {
		told = told || n.Type == core.NoteSharedComment && n.From == "@dana" && n.Item == task
	}
	if !told {
		t.Errorf("Robin is not told of Dana's entry: %+v", in.Notifications)
	}
	// What Dana wrote is a proposal to Robin: the agent hears nothing of it,
	// and the decision still waits for Robin. He sends it, in his own name.
	st, _ := json.Marshal(m.ok("standing", agent))
	if strings.Contains(string(st), `"state":"decided"`) || strings.Contains(string(st), "would report") || !strings.Contains(string(st), `"state":"waiting_for_user"`) {
		t.Errorf("the agent's standing after Dana's proposal: %s", st)
	}
	var run struct{ Runs []struct{ Status string } }
	robin.ok("GET", "/api/v1/agents", nil, &run)
	if len(run.Runs) != 1 || run.Runs[0].Status != core.AgentNeedsYou {
		t.Errorf("the task after Dana's proposal: %+v", run.Runs)
	}
	var theirs []struct {
		Author string
		Viewer bool
	}
	robin.ok("GET", "/api/v1/items/"+task+"/comments", nil, &theirs)
	for _, c := range theirs {
		if c.Viewer != (c.Author == "dana") {
			t.Errorf("an entry of %s is marked as a viewer's: %v", c.Author, c.Viewer)
		}
	}
	// Nor does the agent find it by reading the item: through the assistants'
	// door Dana's entries do not exist, so a waiting program sees no news.
	read, _ := json.Marshal(m.ok("get_item", map[string]any{"id": task}))
	if strings.Contains(string(read), "would report") || strings.Contains(string(read), "Dana") {
		t.Errorf("get_item shows the agent what Dana wrote: %s", read)
	}
	// It is told that there is something it does not see, and how much.
	if !strings.Contains(string(read), `"comments_from_others_not_shown":2`) || !strings.Contains(string(st), `"comments_from_others_not_shown":2`) {
		t.Errorf("the agent is not told of the two entries it is not shown: %s / %s", read, st)
	}
	// Robin marks one of her entries as fit for agents: that one is shown,
	// as hers and passed on by him; it is still no verdict. Dana cannot do that.
	var danas []struct {
		ID, Body string
		Viewer   bool
	}
	robin.ok("GET", "/api/v1/items/"+task+"/comments", nil, &danas)
	plain := ""
	for _, c := range danas {
		if c.Viewer && c.Body == "I would report them." {
			plain = c.ID
		}
	}
	if code, _ := dana.do("POST", "/api/v1/items/"+task+"/comments/"+plain+"/release", map[string]any{}, nil); code != 404 {
		t.Errorf("Dana releases her own entry: %d", code)
	}
	if code, _ := robin.do("POST", "/api/v1/items/"+task+"/comments/"+danas[0].ID+"/release", map[string]any{}, nil); code != 404 {
		t.Errorf("an entry that is no viewer's was released: %d", code)
	}
	robin.ok("POST", "/api/v1/items/"+task+"/comments/"+plain+"/release", map[string]any{}, nil)
	read, _ = json.Marshal(m.ok("get_item", map[string]any{"id": task}))
	st, _ = json.Marshal(m.ok("standing", agent))
	for _, got := range []string{string(read), string(st)} {
		if !strings.Contains(got, "I would report them.") || !strings.Contains(got, `"from_someone_else_passed_on_by_user":true`) ||
			!strings.Contains(got, `"comments_from_others_not_shown":1`) || strings.Contains(got, `"state":"decided"`) {
			t.Errorf("after Robin released one entry: %s", got)
		}
	}
	robin.ok("POST", "/api/v1/items/"+task+"/comments/"+plain+"/release", map[string]any{"off": true}, nil)
	if read, _ = json.Marshal(m.ok("get_item", map[string]any{"id": task})); strings.Contains(string(read), "would report") {
		t.Errorf("taken back, and still shown: %s", read)
	}
	if code, body := ops(robin, comment(task, "Report", map[string]string{"topic": "retry", "status": core.Decided})); code != 200 {
		t.Fatal(body)
	}
	st, _ = json.Marshal(m.ok("standing", agent))
	if !strings.Contains(string(st), `"state":"decided"`) || !strings.Contains(string(st), `"verdict":"Report"`) {
		t.Errorf("the agent's standing after Robin sent it: %s", st)
	}
	// Naming someone in a thread entry tells them, if they can see the item:
	// Dana once (as mentioned, not also as "new in a shared thread"); Jo, who
	// cannot see it, is told nothing, and Robin is told that.
	var said struct {
		Unseen []struct{ User, Item string } `json:"unseen_mentions"`
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		comment(task, "@[user:dana] and @[user:jo], I need your thoughts on this.", nil)}}, &said)
	if len(said.Unseen) != 1 || said.Unseen[0].User != "jo" || said.Unseen[0].Item != task {
		t.Errorf("who could not be told: %+v", said.Unseen)
	}
	in.Notifications = nil
	dana.ok("GET", "/api/v1/inbox", nil, &in)
	mentions, others := 0, 0
	for _, n := range in.Notifications {
		if n.Type == core.NoteMention && n.From == "@robin" {
			mentions++
		} else if n.Type == core.NoteSharedComment {
			others++
		}
	}
	if mentions != 1 {
		t.Errorf("Dana's notices after being named: %+v", in.Notifications)
	}
	in.Notifications = nil
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Notifications) != 0 {
		t.Errorf("Jo, who cannot see it, was told: %+v", in.Notifications)
	}
	// What cannot be shared: a capture, and with someone twice it is once.
	var cap struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "not yet anything"}, &cap)
	if code, _ := robin.do("POST", "/api/v1/items/"+cap.ID+"/share", map[string]any{"user": "dana"}, nil); code != 400 {
		t.Errorf("a capture was shared: %d", code)
	}
	var out struct{ Viewers []string }
	robin.ok("POST", "/api/v1/items/"+task+"/share", map[string]any{"user": "dana"}, &out)
	if len(out.Viewers) != 1 {
		t.Errorf("shared twice: %v", out.Viewers)
	}
	// In the trash it is nobody's from outside; restored and unshared, it is over.
	ops(robin, map[string]any{"type": "transition", "item": task, "base_rev": rev(task), "changes": []map[string]any{{"field": "state", "new": "trashed"}}})
	if code, _ := dana.do("GET", "/api/v1/items/"+task, nil, nil); code != 404 {
		t.Errorf("in the trash: %d", code)
	}
	ops(robin, map[string]any{"type": "transition", "item": task, "base_rev": rev(task), "changes": []map[string]any{{"field": "state", "new": "next"}}})
	if code, _ := dana.do("GET", "/api/v1/items/"+task, nil, nil); code != 200 {
		t.Errorf("restored: %d", code)
	}
	robin.ok("POST", "/api/v1/items/"+task+"/share", map[string]any{"user": "dana", "off": true}, &out)
	if code, _ := dana.do("GET", "/api/v1/items/"+task+"/comments", nil, nil); code != 404 || len(out.Viewers) != 0 {
		t.Errorf("after it ended: %d, %v", code, out.Viewers)
	}
	if code, _ := ops(dana, comment(task, "still here?", nil)); code != 404 {
		t.Errorf("a thread entry after it ended: %d", code)
	}
}
