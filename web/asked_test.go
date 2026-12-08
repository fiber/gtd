package web

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// TestAskAgent: an entry that names one of the user's assistants is a
// question to it. The assistant finds it wherever the item is (here: not
// given to it, and put off), answers with a comment, and the user is told.
// It gets no work by it, and what others write asks nothing.
func TestAskAgent(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	m := s.mcp("robin", store.ScopeMCP)
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Export for the tax office", "defer_until": "2099-01-01"})
	quiet := robin.create("robin", map[string]any{"kind": "action", "title": "Nothing asked here"})
	say := func(item, body string) {
		t.Helper()
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": item, "payload": map[string]string{"body": body}}}}, nil)
	}
	say(quiet, "builder should look at this one day")
	questions := func(agent string) []map[string]any {
		t.Helper()
		var out []map[string]any
		for _, q := range m.ok("list_questions", map[string]any{"agent": agent})["questions"].([]any) {
			out = append(out, q.(map[string]any))
		}
		return out
	}
	if q := questions("builder"); len(q) != 0 {
		t.Fatalf("nothing asked: %v", q)
	}
	say(a, core.AgentToken("Builder")+" which format does the office take?")
	q := questions("builder")
	if len(q) != 1 || q[0]["id"] != a || q[0]["title"] != "Export for the tax office" {
		t.Fatalf("the question: %v", q)
	}
	if asked := q[0]["asked"].([]any); len(asked) != 1 || !strings.Contains(asked[0].(map[string]any)["text"].(string), "which format") {
		t.Errorf("what was asked: %v", asked)
	}
	if q := questions("someone-else"); len(q) != 0 {
		t.Errorf("another agent is shown it: %v", q)
	}
	// It is no work: not among what waits for the agent, and not its task.
	waits, _ := json.Marshal(m.ok("list_waiting_for", map[string]any{"on": "builder"}))
	work, _ := json.Marshal(m.ok("list_agent_work", map[string]any{}))
	if strings.Contains(string(waits), "tax office") || strings.Contains(string(work), "tax office") {
		t.Errorf("a question became work: %s %s", waits, work)
	}
	if _, _, _, code := m.call("report", map[string]any{"agent": "builder", "item_id": a, "status": "done", "message": "Mine now."}); code != -32602 {
		t.Errorf("a report on an item it was only asked about: %v", code)
	}
	// The page shows whom the entry addresses.
	var thread []struct {
		BodyHTML string `json:"body_html"`
		Answers  bool
		From     string
	}
	robin.ok("GET", "/api/v1/items/"+a+"/comments", nil, &thread)
	if len(thread) != 1 || !strings.Contains(thread[0].BodyHTML, `<span class="chip mention agent">Builder</span>`) {
		t.Errorf("the entry: %+v", thread)
	}
	// The answer: a comment under the agent's name. The user is told once.
	if got := m.ok("comment", map[string]any{"item_id": a, "agent": "builder", "text": "ELSTER takes XML only."})["commented"].(string); !strings.Contains(got, "your answer") {
		t.Errorf("the answer: %q", got)
	}
	if q := questions("builder"); len(q) != 0 {
		t.Errorf("answered, and still asked: %v", q)
	}
	told := func() int {
		t.Helper()
		var in struct {
			Notifications []struct{ Type, Item, From string }
		}
		robin.ok("GET", "/api/v1/inbox", nil, &in)
		n := 0
		for _, x := range in.Notifications {
			if x.Type == core.NoteAgentAnswered && x.Item == a && x.From == "builder" {
				n++
			}
		}
		return n
	}
	if told() != 1 {
		t.Errorf("the user is not told of the answer")
	}
	m.ok("comment", map[string]any{"item_id": a, "agent": "builder", "text": "And one more thing."})
	thread = nil
	robin.ok("GET", "/api/v1/items/"+a+"/comments", nil, &thread)
	if len(thread) != 3 || !thread[1].Answers || thread[2].Answers {
		t.Errorf("which entry answers: %+v", thread)
	}
	// A person cannot mark an entry as an agent's answer.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": quiet, "payload": map[string]any{"body": "x", "answers": true}}}}, nil)
	thread = nil // decoding into the old entries would keep their marks
	robin.ok("GET", "/api/v1/items/"+quiet+"/comments", nil, &thread)
	if thread[len(thread)-1].Answers {
		t.Errorf("a person's entry counts as an answer")
	}
	// An assistant limited to an area is asked by its own name only, and
	// only about what lies in its area.
	area := robin.create("robin", map[string]any{"kind": "area", "title": "Work"})
	in := robin.create("robin", map[string]any{"kind": "action", "title": "Inside the area", "area": area})
	say(in, core.AgentToken("scoped")+" and "+core.AgentToken("builder")+" what is this?")
	say(a, core.AgentToken("scoped")+" and you?")
	var tok struct{ Token string }
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "scoped", "scopes": []string{"mcp"}, "local": true, "area": area}, &tok)
	sc := &mcpClient{t: t, url: s.url + "/mcp", token: tok.Token}
	got, _ := json.Marshal(sc.ok("list_questions", map[string]any{"agent": "builder"}))
	if !strings.Contains(string(got), "Inside the area") || strings.Contains(string(got), "tax office") {
		t.Errorf("a limited assistant's questions: %s", got)
	}
}

// TestAskNotesInThread: an entry that begins with "@notes" is answered from
// the notes that everyone who reads the thread can read, with the notes
// named as links: all of the user's on an item only they see, and once the
// item is shared with someone, only those of spaces that person is in.
func TestAskNotesInThread(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	m := &script{answers: []string{"The long ladder is in the shed [1].", "It is in the van [1]."}}
	s.srv.AI = m
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	robin.ok("PUT", "/api/v1/spaces/net/ai", map[string]string{"policy": "any"}, nil)
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Clean the north gutter", "restrict": "no_ai"})
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Ladders", "body": "The long ladder for the gutter is in the shed."})
	robin.create("net", map[string]any{"kind": "note", "title": "Team ladders", "body": "The team's gutter ladder is in the van."})
	s.index(3)
	robin.ok("POST", "/api/v1/items/"+a+"/ai", map[string]string{"question": "@Notes where is the ladder for the gutter?"}, nil)
	var thread []struct {
		Body, From string
		AI         bool `json:"ai"`
	}
	for deadline := time.Now().Add(5 * time.Second); len(thread) < 2 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		thread = nil
		robin.ok("GET", "/api/v1/items/"+a+"/comments", nil, &thread)
	}
	if len(thread) != 2 || thread[0].Body != "@notes where is the ladder for the gutter?" || !thread[1].AI ||
		!strings.Contains(thread[1].Body, "in the shed [1].") || !strings.Contains(thread[1].Body, "[1] [["+note+"]]") {
		t.Fatalf("thread: %+v", thread)
	}
	if sent := m.asked[0]; !strings.Contains(sent, `From the note "Ladders"`) || !strings.Contains(sent, `From the note "Team ladders"`) || strings.Contains(sent, "north gutter") {
		t.Errorf("what the model was given: %s", sent)
	}
	// Shared with Dana, who is in NET and not in Robin's own space.
	robin.ok("POST", "/api/v1/items/"+a+"/share", map[string]any{"user": "dana"}, nil)
	robin.ok("POST", "/api/v1/items/"+a+"/ai", map[string]string{"question": "@notes where is the ladder for the gutter?"}, nil)
	for deadline := time.Now().Add(5 * time.Second); len(thread) < 4 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		thread = nil
		robin.ok("GET", "/api/v1/items/"+a+"/comments", nil, &thread)
	}
	if len(m.asked) != 2 || strings.Contains(m.asked[1], `From the note "Ladders"`) || !strings.Contains(m.asked[1], `From the note "Team ladders"`) {
		t.Errorf("what the model was given for a shared item: %v", m.asked[1:])
	}
	for _, tc := range []struct {
		text, rest string
		ok         bool
	}{{"@notes", "", true}, {"@NOTES: where?", "where?", true}, {"@notesy where?", "@notesy where?", false}, {"@no", "@no", false}} {
		if rest, ok := cutAt(tc.text, "@notes"); rest != tc.rest || ok != tc.ok {
			t.Errorf("cutAt(%q) = %q, %v", tc.text, rest, ok)
		}
	}
}
