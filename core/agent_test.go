package core

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCameBack(t *testing.T) {
	at := func(min int) time.Time { return time.Date(2026, 12, 2, 9, min, 0, 0, time.UTC) }
	agent := func(min int, status string) *Comment {
		return &Comment{TS: at(min), From: "builder", Status: status, Body: "x"}
	}
	link := func(min int, outcome string) *Comment {
		return &Comment{TS: at(min), From: "helper", Outcome: outcome, Body: "x"}
	}
	me := func(min int) *Comment { return &Comment{TS: at(min), Author: "robin", Body: "x"} }
	for _, c := range []struct {
		name   string
		thread []*Comment
		want   string
		min    int
	}{
		{"nothing said", nil, "", -1},
		{"working", []*Comment{agent(1, AgentWorking)}, "", -1},
		{"done", []*Comment{agent(1, AgentWorking), agent(5, AgentDone)}, AgentDone, 5},
		{"done twice: since the first", []*Comment{agent(5, AgentDone), agent(9, AgentDone)}, AgentDone, 5},
		{"a remark after done: not through after all", []*Comment{agent(5, AgentDone), agent(8, "")}, "", -1},
		{"a remark, then done", []*Comment{agent(5, ""), agent(8, AgentDone)}, AgentDone, 8},
		{"a line from over there after its copy is done", []*Comment{link(4, OutcomeDone), link(6, "")}, AgentDone, 4},
		{"the user wrote back: with the agent again", []*Comment{agent(5, AgentDone), me(7)}, "", -1},
		{"at work again", []*Comment{agent(5, AgentDone), agent(8, AgentWorking)}, "", -1},
		{"failed", []*Comment{agent(3, AgentFailed)}, AgentFailed, 3},
		{"a question", []*Comment{agent(3, AgentAsks)}, AgentNeedsYou, 3},
		{"a deleted report", []*Comment{{TS: at(3), From: "builder", Status: AgentDone, Deleted: true}}, "", -1},
		{"done over there", []*Comment{link(2, ""), link(4, OutcomeDone)}, AgentDone, 4},
		{"done over there, and thanked", []*Comment{link(4, OutcomeDone), me(6)}, AgentDone, 4},
		{"dropped over there", []*Comment{link(4, OutcomeDropped)}, AgentFailed, 4},
		{"handed back", []*Comment{link(4, OutcomeHandedBack)}, AgentNeedsYou, 4},
		{"handed back with a question, and answered", []*Comment{link(4, OutcomeHandedBack), me(6)}, "", -1},
		{"dropped over there, and written to", []*Comment{link(4, OutcomeDropped), me(6)}, AgentFailed, 4},
		{"open again over there", []*Comment{link(4, OutcomeDone), link(9, OutcomeReopened)}, "", -1},
	} {
		got, when := CameBack(c.thread)
		want := time.Time{}
		if c.min >= 0 {
			want = at(c.min)
		}
		if got != c.want || !when.Equal(want) {
			t.Errorf("%s: %q at %v, want %q at %v", c.name, got, when, c.want, want)
		}
	}
}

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

// TestDecisions: a decision opens with an agent's question under a key, the
// user asks back or decides, and the agent's work is with the user for as
// long as one decision waits for them.
func TestDecisions(t *testing.T) {
	at := func(min int) time.Time { return time.Date(2026, 11, 30, 9, min, 0, 0, time.UTC) }
	it := &Item{ID: "s", Kind: KindCapture, State: StInbox, Created: at(0), Source: Source{Via: ViaMCP, Ref: AgentRef("builder", "run-7"), By: "robin"}}
	ask := func(min int, key, body string) *Comment {
		return &Comment{TS: at(min), From: "builder", Status: AgentAsks, Topic: key, Body: body}
	}
	me := func(min int, key, status, body string) *Comment {
		return &Comment{TS: at(min), Author: "robin", Topic: key, Status: status, Body: body}
	}
	for _, c := range []struct {
		name   string
		thread []*Comment
		want   string // per decision: key:entries:open|decided:waits, then the run's status and since-minute
	}{
		{"two questions", []*Comment{ask(1, "db", "Which database?"), ask(2, "api", "REST or gRPC?")},
			"db:1:open:waits api:1:open:waits | needs_you 1"},
		{"asked back: the agent's turn, but the other one still waits", []*Comment{ask(1, "db", "?"), ask(2, "api", "?"), me(3, "db", "", "What does each cost?")},
			"db:2:open: api:1:open:waits | needs_you 2"},
		{"asked back on the only one: working", []*Comment{ask(1, "db", "?"), me(3, "db", "", "What does each cost?")},
			"db:2:open: | working 3"},
		{"the agent answers: the user's turn again", []*Comment{ask(1, "db", "?"), me(3, "db", "", "Cost?"), ask(5, "db", "A is free.")},
			"db:3:open:waits | needs_you 5"},
		{"decided", []*Comment{ask(1, "db", "?"), me(3, "db", Decided, "Take A.")},
			"db:2:decided: | working 3"},
		{"decided one of two", []*Comment{ask(1, "db", "?"), ask(2, "api", "?"), me(3, "db", Decided, "Take A.")},
			"db:2:decided: api:1:open:waits | needs_you 2"},
		{"asked again after the verdict: open again", []*Comment{ask(1, "db", "?"), me(3, "db", Decided, "Take A."), ask(6, "db", "A cannot do X. B?")},
			"db:3:open:waits | needs_you 6"},
		{"a verdict nobody asked for is a comment", []*Comment{me(3, "db", Decided, "Take A.")},
			" | working 0"},
		{"a deleted question", []*Comment{{TS: at(1), From: "builder", Status: AgentAsks, Topic: "db", Deleted: true}},
			" | working 0"},
		{"a plain answer does not close a decision", []*Comment{ask(1, "db", "?"), me(3, "", "", "Looking into it.")},
			"db:1:open:waits | needs_you 1"},
	} {
		var got []string
		for _, d := range Decisions(c.thread) {
			s := d.Key + ":" + string(rune('0'+len(d.Entries))) + ":"
			if d.Open() {
				s += "open:"
			} else {
				s += "decided:"
			}
			if d.Waits {
				s += "waits"
			}
			got = append(got, s)
		}
		run, _ := AgentState(it, c.thread, "")
		line := strings.Join(got, " ") + " | " + run.Status + " " + run.Since.Format("4")
		if line != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, line, c.want)
		}
	}
	for key, want := range map[string]bool{"db": true, "api-v2": true, "a_b": true, "": false, "-x": false, "Has Space": false, "DB": false, strings.Repeat("x", 41): false} {
		if ValidTopic(key) != want {
			t.Errorf("ValidTopic(%q) = %v", key, !want)
		}
	}
}

// TestDecisionComments: who may write what under a decision's key.
func TestDecisionComments(t *testing.T) {
	w := personal(t)
	w.must(w.create("robin", Item{ID: "a", Kind: KindAction, Title: "a"}))
	say := func(via string, c Comment) (*Comment, error) {
		res, err := w.apply(Op{Actor: "robin", Via: via, Type: OpComment, Item: "a", Payload: mustJSON(c)})
		if err != nil {
			return nil, err
		}
		return res.Comments[0], nil
	}
	for _, bad := range []struct {
		via string
		c   Comment
	}{
		{ViaMCP, Comment{Body: "?", From: "builder", Status: AgentAsks}},                  // a question needs a key
		{ViaMCP, Comment{Body: "?", Status: AgentAsks, Topic: "db"}},                      // and an agent
		{ViaMCP, Comment{Body: "?", From: "builder", Status: AgentAsks, Topic: "Not OK"}}, // and a key that is one
		{"web", Comment{Body: "A", Topic: "Not OK"}},
	} {
		if _, err := say(bad.via, bad.c); err == nil {
			t.Errorf("accepted via %s: %+v", bad.via, bad.c)
		}
	}
	if c, err := say(ViaMCP, Comment{Body: "Which?", From: "builder", Status: AgentAsks, Topic: "db"}); err != nil || c.Topic != "db" || c.Status != AgentAsks {
		t.Errorf("the question: %+v, %v", c, err)
	}
	if c, err := say("web", Comment{Body: "Take A.", Topic: "db", Status: Decided}); err != nil || c.Status != Decided || c.Topic != "db" {
		t.Errorf("the verdict: %+v, %v", c, err)
	}
	// A person's comment carries no agent's status, and no verdict without a key.
	if c, err := say("web", Comment{Body: "x", Status: AgentDone, From: "builder"}); err != nil || c.Status != "" || c.From != "" {
		t.Errorf("a person posing as an agent: %+v, %v", c, err)
	}
	if c, err := say("web", Comment{Body: "x", Status: Decided}); err != nil || c.Status != "" {
		t.Errorf("a verdict without a key: %+v, %v", c, err)
	}
	// An agent cannot decide.
	if _, err := say(ViaMCP, Comment{Body: "Take A.", From: "builder", Topic: "db", Status: Decided}); err == nil {
		t.Error("an agent's verdict is accepted")
	}
}

// TestAsked: a question to an agent is the user's own thread entry that
// names it, open until that agent writes there.
func TestAsked(t *testing.T) {
	q := func(author, body string) *Comment { return &Comment{Author: author, Body: body} }
	by := func(agent, body string) *Comment { return &Comment{Author: "robin", From: agent, Body: body} }
	tok := AgentToken("Claude Code")
	for _, tc := range []struct {
		name   string
		thread []*Comment
		want   int
	}{
		{"nothing said", nil, 0},
		{"a plain line", []*Comment{q("robin", "Claude Code should look at this")}, 0},
		{"asked", []*Comment{q("robin", tok+" what does this mean?")}, 1},
		{"asked twice", []*Comment{q("robin", tok+" what?"), q("robin", "and "+tok+" why?")}, 2},
		{"answered", []*Comment{q("robin", tok+" what?"), by("claude-code", "This.")}, 0},
		{"asked again after the answer", []*Comment{q("robin", tok+" what?"), by("claude_code", "This."), q("robin", tok+" sure?")}, 1},
		{"another agent wrote", []*Comment{q("robin", tok+" what?"), by("builder", "Not mine.")}, 1},
		{"another agent asked", []*Comment{q("robin", AgentToken("builder")+" what?")}, 0},
		{"someone else's line", []*Comment{q("dana", tok+" what?")}, 0},
		{"a viewer's line", []*Comment{{Author: "robin", Body: tok + " what?", Viewer: true}}, 0},
		{"a deleted line", []*Comment{{Author: "robin", Body: tok + " what?", Deleted: true}}, 0},
		{"a deleted answer", []*Comment{q("robin", tok+" what?"), {Author: "robin", From: "Claude Code", Deleted: true}}, 1},
	} {
		if got := Asked(tc.thread, "robin", "claude code"); len(got) != tc.want {
			t.Errorf("%s: %d open, want %d", tc.name, len(got), tc.want)
		}
	}
	if got := AgentsNamed("x " + tok + " y " + tok + " " + AgentToken("b:c") + " " + AgentToken("nuro")); len(got) != 2 || got[0] != "Claude Code" || got[1] != "nuro" {
		t.Errorf("agents named: %q", got)
	}
}
