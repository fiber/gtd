package core

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAgentState(t *testing.T) {
	at := func(min int) time.Time { return time.Date(2026, 11, 23, 9, min, 0, 0, time.UTC) }
	mcp := &Item{ID: "s", Kind: KindCapture, State: StInbox, Created: at(0), Source: Source{Via: ViaMCP, Ref: AgentRef("builder", "run-7"), By: "robin"}}
	handed := &Item{ID: "h", Kind: KindAction, State: StWaiting, Created: at(0), WaitingOn: "helper"}
	report := func(min int, status, body string) *Comment {
		return &Comment{ID: "c", TS: at(min), From: "builder", Status: status, Body: body}
	}
	link := func(min int, outcome, body string) *Comment {
		return &Comment{ID: "c", TS: at(min), From: "helper", Outcome: outcome, Body: body}
	}
	me := func(min int, body string) *Comment {
		return &Comment{ID: "c", TS: at(min), Author: "robin", Body: body}
	}
	for _, c := range []struct {
		name   string
		it     *Item
		link   string
		thread []*Comment
		want   string // status, agent, since-minute, line; "" when it is no agent's work
	}{
		{"a session that only started", mcp, "", nil, "working builder 0 "},
		{"working", mcp, "", []*Comment{report(1, AgentWorking, "reading the code\nmore")}, "working builder 0 reading the code"},
		{"a question", mcp, "", []*Comment{report(1, AgentWorking, "started"), report(5, AgentNeedsYou, "Which branch?")}, "needs_you builder 5 Which branch?"},
		{"asked twice: since the first", mcp, "", []*Comment{report(5, AgentNeedsYou, "Which branch?"), report(9, AgentNeedsYou, "Still: which branch?")}, "needs_you builder 5 Still: which branch?"},
		{"answered", mcp, "", []*Comment{report(5, AgentNeedsYou, "Which branch?"), me(7, "main")}, "working builder 7 Which branch?"},
		{"done", mcp, "", []*Comment{report(5, AgentNeedsYou, "Which branch?"), me(7, "main"), report(20, AgentDone, "Merged.")}, "done builder 20 Merged."},
		{"failed", mcp, "", []*Comment{report(3, AgentFailed, "The build is broken.")}, "failed builder 3 The build is broken."},
		{"a deleted report does not count", mcp, "", []*Comment{{TS: at(3), From: "builder", Status: AgentDone, Deleted: true}}, "working builder 0 "},
		{"a remark without a status", mcp, "", []*Comment{report(5, AgentDone, "Merged."), report(8, "", "One more thing")}, "working builder 8 One more thing"},
		{"handed over, nothing yet", handed, "helper", nil, "working helper 0 "},
		{"handed over, a result and done", handed, "helper", []*Comment{link(4, "", "Three options:\n1."), link(4, OutcomeDone, "")}, "done helper 4 Three options:"},
		{"handed back is a question", handed, "helper", []*Comment{link(4, OutcomeHandedBack, "Which city?")}, "needs_you helper 4 Which city?"},
		{"answered, and working again", handed, "helper", []*Comment{link(4, OutcomeHandedBack, "Which city?"), me(6, "Lisbon")}, "working helper 6 Which city?"},
		{"dropped there is a failure", handed, "helper", []*Comment{link(4, OutcomeDropped, "")}, "failed helper 4 "},
		{"a hand-over to a person is no agent's work", handed, "", []*Comment{link(4, OutcomeDone, "")}, ""},
		{"an ordinary capture", &Item{ID: "x", Kind: KindCapture, State: StInbox, Source: Source{Via: "web"}}, "", nil, ""},
		{"closed by the user", &Item{ID: "s", Kind: KindAction, State: StDone, Source: mcp.Source}, "", []*Comment{report(5, AgentNeedsYou, "?")}, ""},
		{"in the trash", &Item{ID: "s", Kind: KindCapture, State: StTrashed, Source: mcp.Source}, "", nil, ""},
	} {
		run, ok := AgentState(c.it, c.thread, c.link)
		got := ""
		if ok {
			got = run.Status + " " + run.Agent + " " + run.Since.Format("4") + " " + run.Line
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSortAgentRuns(t *testing.T) {
	at := func(min int) time.Time { return time.Date(2026, 11, 23, 9, min, 0, 0, time.UTC) }
	run := func(id, status string, since, last int) AgentRun {
		return AgentRun{Item: &Item{ID: id}, Status: status, Since: at(since), At: at(last)}
	}
	runs := []AgentRun{
		run("w-old", AgentWorking, 1, 2), run("done-new", AgentDone, 30, 30), run("ask-new", AgentNeedsYou, 20, 25),
		run("w-new", AgentWorking, 1, 40), run("failed", AgentFailed, 5, 5), run("ask-old", AgentNeedsYou, 10, 50), run("done-old", AgentDone, 3, 3),
	}
	SortAgentRuns(runs)
	var got []string
	for _, r := range runs {
		got = append(got, r.Item.ID)
	}
	if want := "ask-old ask-new failed done-old done-new w-new w-old"; strings.Join(got, " ") != want {
		t.Errorf("order: %v, want %s", got, want)
	}
}

// TestAgentComment: only an op through MCP may say that a comment is an
// agent's and where its work stands; the user is told when they are needed.
func TestAgentComment(t *testing.T) {
	w := shared(t)
	w.must(w.create("robin", Item{ID: "n", Kind: KindNote}))
	say := func(via string, c Comment) (*Result, error) {
		return w.apply(Op{Actor: "robin", Via: via, Type: OpComment, Item: "n", Payload: mustJSON(c)})
	}
	res, err := say(ViaMCP, Comment{Body: "Which branch?", From: "builder", Status: AgentNeedsYou})
	w.must(err)
	if c := res.Comments[0]; c.From != "builder" || c.Status != AgentNeedsYou || c.Author != "robin" {
		t.Errorf("an agent's report: %+v", c)
	}
	if len(res.Notifications) != 1 || res.Notifications[0].Type != NoteAgentNeedsYou || res.Notifications[0].User != "robin" || res.Notifications[0].From != "builder" {
		t.Errorf("notifications: %+v", res.Notifications)
	}
	res, err = say(ViaMCP, Comment{From: "builder", Status: AgentWorking})
	w.must(err)
	if len(res.Notifications) != 0 {
		t.Errorf("working is no news: %+v", res.Notifications)
	}
	// From the web the same fields are dropped: nobody else speaks as an agent.
	res, err = say("web", Comment{Body: "hello", From: "builder", Status: AgentDone})
	w.must(err)
	if c := res.Comments[0]; c.From != "" || c.Status != "" || len(res.Notifications) != 0 {
		t.Errorf("a web comment kept agent fields: %+v", c)
	}
	// A linked server cannot set a status either.
	res, err = say(ViaLink, Comment{Body: "hello", From: "helper", Status: AgentDone})
	w.must(err)
	if c := res.Comments[0]; c.Status != "" {
		t.Errorf("a link comment kept a status: %+v", c)
	}
	// Through MCP an outcome is a link's word and is dropped.
	res, err = say(ViaMCP, Comment{Body: "x", From: "builder", Outcome: OutcomeDone})
	w.must(err)
	if c := res.Comments[0]; c.Outcome != "" {
		t.Errorf("an outcome through MCP: %+v", c)
	}
	for _, bad := range []Comment{
		{Body: "x", From: "builder", Status: "thinking"},
		{Body: "x", Status: AgentDone},
		{Body: "x", From: "a:b", Status: AgentDone},
		{Body: "x", From: strings.Repeat("n", 61)},
		{From: "builder"},
	} {
		if _, err := say(ViaMCP, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	checkReplay(t, w)
}
