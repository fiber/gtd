package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web"
	"github.com/fiber/gtd/web/linkc"
)

// agentStub stands in for the agent's command. It never is the real one: it
// keeps the prompt it was given and answers by what the prompt says.
const agentStub = `#!/bin/sh
n=$(ls | grep -c '^prompt-')
cat > "prompt-$n.txt"
if grep -q "slow" "prompt-$n.txt"; then sleep 30; fi
if grep -q "broken" "prompt-$n.txt"; then echo "it broke" >&2; exit 3; fi
if grep -q "silent" "prompt-$n.txt"; then exit 0; fi
if grep -q "Lisbon" "prompt-$n.txt"; then echo "Three hotels in Lisbon:"; echo "A, B and C."; exit 0; fi
if grep -q "summary" "prompt-$n.txt"; then echo "The summary."; exit 0; fi
echo "QUESTION"
echo "Which city?"
`

// agentSite is a gtd server with one user, and that user's browser.
type agentSite struct {
	t    *testing.T
	url  string
	http *http.Client
}

func newAgentSite(t *testing.T) *agentSite {
	st, err := store.Create(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.MinCost)
	if err := st.AddUser(core.User{ID: "robin", Name: "Robin", Lang: "en", PasswordHash: string(hash)}); err != nil {
		t.Fatal(err)
	}
	// The agent in these tests is a cloud agent: the space says its text may go there.
	if err := st.UpdateSpace("robin", func(sp *core.Space) error { sp.AI = core.AIAny; return nil }); err != nil {
		t.Fatal(err)
	}
	app := web.New(st)
	var key [32]byte
	rand.Read(key[:])
	app.BoxKey = &key // the link's code carries a sealing key, as a daemon's does
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(func() { srv.Close(); st.Close() })
	jar, _ := cookiejar.New(nil)
	s := &agentSite{t, srv.URL + web.Prefix, &http.Client{Jar: jar}}
	s.do("POST", "/api/v1/login", map[string]string{"user": "robin", "password": "correct horse"}, nil)
	return s
}

func (s *agentSite) do(method, path string, in, out any) {
	s.t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, s.url+path, body)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.http.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		s.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			s.t.Fatalf("%s %s: %v in %s", method, path, err, data)
		}
	}
}

func (s *agentSite) action(title string) string {
	s.t.Helper()
	var res struct{ Ops []core.Op }
	s.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create",
		"payload": map[string]any{"kind": "action", "title": title, "body": title + "\n\nUnder 150 a night."}}}}, &res)
	return res.Ops[0].Item
}

func (s *agentSite) say(item, text string) {
	s.t.Helper()
	s.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": item, "payload": map[string]string{"body": text}}}}, nil)
}

type agentComment struct{ Author, From, Outcome, Body string }

func (s *agentSite) thread(item string) []agentComment {
	s.t.Helper()
	var out []agentComment
	s.do("GET", "/api/v1/items/"+item+"/comments", nil, &out)
	return out
}

func (s *agentSite) status(item string) string {
	s.t.Helper()
	var out struct {
		Runs []struct {
			ID, Status, Agent string
			Handed            bool
		}
	}
	s.do("GET", "/api/v1/agents", nil, &out)
	for _, r := range out.Runs {
		if r.ID == item {
			if !r.Handed || r.Agent != "claude" {
				s.t.Errorf("the run of %s: %+v", item, r)
			}
			return r.Status
		}
	}
	return ""
}

// TestAgentRunner: an action handed to the runner's link is worked on by the
// command, the answer and what became of it come back into the thread, and
// the user's reply starts another run with the thread so far.
func TestAgentRunner(t *testing.T) {
	s := newAgentSite(t)
	var links struct {
		Links []struct{ Name, Token string }
	}
	s.do("POST", "/api/v1/me/links", map[string]string{"name": "claude"}, &links)
	code := links.Links[0].Token
	if !strings.Contains(code, "~") {
		t.Fatalf("the link's code has no sealing key: %q", code)
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "stub.sh")
	if err := os.WriteFile(stub, []byte(agentStub), 0o700); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	start := func(state string) *agentRunner {
		t.Helper()
		key, err := sealKey(state)
		if err != nil {
			t.Fatal(err)
		}
		link, err := linkc.NewClient(s.url, code, key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(link.Close)
		r := &agentRunner{link: link, dir: state, command: []string{"/bin/sh", stub}, timeout: time.Minute, log: &log, now: time.Now}
		if err := r.load(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	state := filepath.Join(dir, "state")
	os.MkdirAll(state, 0o700)
	r := start(state)
	cycle := func(r *agentRunner) {
		t.Helper()
		if err := r.cycle(context.Background()); err != nil {
			t.Fatalf("cycle: %v\n%s", err, log.String())
		}
	}
	cycle(r) // nothing waits: nothing happens
	if len(r.st.Tasks) != 0 {
		t.Fatalf("tasks out of nothing: %+v", r.st.Tasks)
	}

	hotels := s.action("Find three hotels")
	s.do("POST", "/api/v1/items/"+hotels+"/handover", map[string]string{"link": "claude"}, nil)
	cycle(r)
	// The command asked: the action comes back as a question.
	got := s.thread(hotels)
	if len(got) != 1 || got[0] != (agentComment{Author: "robin", From: "claude", Outcome: core.OutcomeHandedBack, Body: "Which city?"}) {
		t.Fatalf("after the first run: %+v\n%s", got, log.String())
	}
	if st := s.status(hotels); st != core.AgentNeedsYou {
		t.Errorf("the run's status: %q", st)
	}
	prompt, err := os.ReadFile(filepath.Join(state, "tasks", hotels, "prompt-0.txt"))
	if err != nil || !strings.Contains(string(prompt), "Find three hotels") || !strings.Contains(string(prompt), "Under 150 a night.") || strings.Contains(string(prompt), "thread so far") {
		t.Errorf("the first prompt: %v\n%s", err, prompt)
	}
	// The action itself is the user's: it waits, nothing else changed.
	var it struct{ State, WaitingOn string }
	s.do("GET", "/api/v1/items/"+hotels, nil, &it)
	if it.State != core.StWaiting {
		t.Errorf("the action after the question: %+v", it)
	}
	cycle(r) // no answer yet: no second run
	if n := len(s.thread(hotels)); n != 1 || r.st.Tasks[hotels].Runs != 1 {
		t.Errorf("a run without anything new: %d comments, %d runs", n, r.st.Tasks[hotels].Runs)
	}

	// The user answers. A runner started anew picks it up from its state.
	s.say(hotels, "Lisbon")
	r = start(state)
	cycle(r)
	got = s.thread(hotels)
	if len(got) != 3 || got[2] != (agentComment{Author: "robin", From: "claude", Outcome: core.OutcomeDone, Body: "Three hotels in Lisbon:\nA, B and C."}) {
		t.Fatalf("after the answer: %+v\n%s", got, log.String())
	}
	if st := s.status(hotels); st != core.AgentDone {
		t.Errorf("the run's status: %q", st)
	}
	prompt, _ = os.ReadFile(filepath.Join(state, "tasks", hotels, "prompt-1.txt"))
	if p := string(prompt); !strings.Contains(p, "You replied:\nWhich city?") || !strings.Contains(p, "They wrote:\nLisbon") ||
		strings.Index(p, "Which city?") > strings.Index(p, "Lisbon") {
		t.Errorf("the second prompt:\n%s", p)
	}
	// Delivered twice (a crash between sending and forgetting), it is there once.
	r.st.Out = append(r.st.Out, agentNote{ID: hotels + "-2", Origin: hotels, To: "origin", Kind: "outcome", Outcome: "done", Text: "again"})
	cycle(r)
	if n := len(s.thread(hotels)); n != 3 || len(r.st.Out) != 0 {
		t.Errorf("a note sent twice: %d comments, %d still queued", n, len(r.st.Out))
	}

	// A command that fails, one that says nothing, one that takes too long:
	// each hands the action back with the reason.
	for title, want := range map[string]string{
		"A broken task": "The agent's command failed: it broke",
		"A silent task": "The agent's command printed no answer.",
		"A slow task":   "The agent did not finish within 300ms and was stopped.",
	} {
		id := s.action(title)
		s.do("POST", "/api/v1/items/"+id+"/handover", map[string]string{"link": "claude"}, nil)
		r.timeout = time.Minute
		if title == "A slow task" {
			r.timeout = 300 * time.Millisecond
		}
		began := time.Now()
		cycle(r)
		got := s.thread(id)
		if len(got) != 1 || got[0].Outcome != core.OutcomeHandedBack || !strings.HasPrefix(got[0].Body, want) {
			t.Errorf("%s: %+v", title, got)
		}
		if time.Since(began) > 20*time.Second {
			t.Errorf("%s: took %v", title, time.Since(began))
		}
	}
	r.timeout = time.Minute

	// A plain capture sent to the link has nothing waiting for it: the
	// answer comes back as a capture.
	s.do("POST", "/api/v1/capture", map[string]string{"text": "Write a summary of the plan", "link": "claude"}, nil)
	cycle(r)
	var inbox struct {
		Captures []struct{ Title string }
	}
	s.do("GET", "/api/v1/inbox", nil, &inbox)
	if len(inbox.Captures) != 1 || inbox.Captures[0].Title != "Re: Write a summary of the plan" {
		t.Errorf("the answer to a plain capture: %+v", inbox.Captures)
	}

	// The code works from the first runner only: another one, with a key of
	// its own, is refused and told why.
	other := filepath.Join(dir, "other")
	os.MkdirAll(other, 0o700)
	if err := start(other).cycle(context.Background()); err == nil || !strings.Contains(agentWhy(err), "in use by another program") {
		t.Errorf("a second runner with the same code: %v", err)
	}
	// The server knows the link as an agent's.
	if !strings.Contains(log.String(), "new task "+hotels+": Find three hotels") {
		t.Errorf("the log:\n%s", log.String())
	}
}

func TestAgentPrompt(t *testing.T) {
	p := agentPrompt(&agentTask{ID: "x", Text: "  Find three hotels\n\nUnder 150.  ", Thread: []agentTurn{{Who: "agent", Text: "Which city?"}, {Who: "user", Text: "Lisbon"}}})
	for _, want := range []string{"The task:\n\nFind three hotels\n\nUnder 150.\n", "You replied:\nWhich city?\n", "They wrote:\nLisbon\n", "exactly QUESTION"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, p)
		}
	}
	long := strings.Repeat("ä", agentMaxText)
	if c := clip(long); len(c) > agentMaxText+200 || !strings.Contains(c, "cut here") || strings.ContainsRune(c, '\uFFFD') {
		t.Errorf("a long answer is cut to %d bytes", len(c))
	}
	if safeName("../x y") != "___x_y" {
		t.Errorf("safeName: %q", safeName("../x y"))
	}
}
