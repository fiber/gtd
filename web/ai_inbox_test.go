package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// scripted is a stand-in backend whose answer depends on what it is asked.
type scripted struct {
	mu     sync.Mutex
	asked  []string
	answer func(message string) (string, error)
}

func (m *scripted) Name() string { return "test-model" }
func (m *scripted) Local() bool  { return false }
func (m *scripted) Ask(_ context.Context, _, message string) (string, error) {
	m.mu.Lock()
	m.asked = append(m.asked, message)
	m.mu.Unlock()
	return m.answer(message)
}
func (m *scripted) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.asked)
}

type inboxView struct {
	Captures []struct {
		ID  string
		Rev uint64
	}
	Proposed []string
	Unasked  int
}

type suggestRes struct{ Done, Skipped, Failed, Left int }

// TestInboxFastLane: one press reads the inbox; each panel then opens with
// the model's proposals offered and nothing chosen; taking and saving them
// is the user's. A mail's deadline comes along.
func TestInboxFastLane(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin, jo := s.login("robin"), s.login("jo")
	project := robin.create("robin", map[string]any{"kind": "project", "title": "Bathroom"})
	mail := "Signed form needed\n\nFrom: Kim Example <kim@example.org>\nDate: Mon, 16 Nov 2026 09:12:00 +0100\n\nHello Robin,\n\nplease send me the signed form by Friday at the latest.\n\nKim"
	var first, second, shared struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]string{"text": mail}, &first)
	robin.ok("POST", "/api/v1/capture", map[string]string{"text": "plumber?? quote"}, &second)
	robin.ok("POST", "/api/v1/capture", map[string]string{"text": "agenda for the team call", "space": "net"}, &shared)
	jo.ok("POST", "/api/v1/capture", map[string]string{"text": "jo's own thing"}, nil)
	press := func(c *client) (int, string, suggestRes) {
		var res suggestRes
		code, body := c.do("POST", "/api/v1/inbox/suggest", map[string]any{}, &res)
		return code, body, res
	}
	inbox := func() inboxView {
		var in inboxView
		robin.ok("GET", "/api/v1/inbox", nil, &in)
		return in
	}

	if code, body, _ := press(robin); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("without a backend: %d %s", code, body)
	}
	m := &scripted{answer: func(msg string) (string, error) {
		if strings.Contains(msg, "Signed form needed") {
			return `{"kind":"action","action":"Send Kim the signed form","project":0,"context":"computer","time":"15m","energy":"low","due":"2026-11-27","deadline_quote":"by Friday at the latest"}`, nil
		}
		return `{"kind":"project","action":"Call the plumber about the quote","outcome":"","project":1,"context":"calls","time":"","energy":""}`, nil
	}}
	s.srv.AI = m
	// No space allows a cloud model: nothing is sent.
	if code, _, res := press(robin); code != 200 || res != (suggestRes{Skipped: 3}) || m.calls() != 0 {
		t.Errorf("no space allows it: %d %+v, %d calls", code, res, m.calls())
	}
	if in := inbox(); len(in.Proposed) != 0 || in.Unasked != 3 {
		t.Errorf("inbox before: %+v", in)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	// The capture meant for the shared space names that space's projects
	// and places: it stays out while that space does not allow it.
	code, body, res := press(robin)
	if code != 200 || res != (suggestRes{Done: 2, Skipped: 1}) || m.calls() != 2 {
		t.Fatalf("the press: %d %s, %d calls", code, body, m.calls())
	}
	for _, sent := range m.asked {
		if strings.Contains(sent, first.ID) || strings.Contains(sent, second.ID) || strings.Contains(sent, project) || strings.Contains(sent, "jo's own thing") || strings.Contains(sent, "agenda for the team call") {
			t.Errorf("sent to the model:\n%s", sent)
		}
		if !strings.Contains(sent, "Today: 2026-11-23, a Monday") || !strings.Contains(sent, "1. Bathroom") {
			t.Errorf("the model is not told the date and the projects:\n%s", sent)
		}
	}
	in := inbox()
	if !slices.Equal(in.Proposed, []string{first.ID, second.ID}) || in.Unasked != 1 {
		t.Errorf("inbox after: %+v", in)
	}
	// Nothing was clarified, and nothing of the captures changed.
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+first.ID, nil, &iv)
	if iv.Kind != core.KindCapture || iv.State != core.StInbox || iv.Rev != 1 || iv.Original != mail || iv.Due != "" {
		t.Errorf("the capture after the press: %+v", iv.Item)
	}
	// Pressing again asks about nothing twice.
	if _, _, res := press(robin); res != (suggestRes{Skipped: 1}) || m.calls() != 2 {
		t.Errorf("a second press: %+v, %d calls", res, m.calls())
	}

	// The panel opens with the proposals offered and nothing chosen.
	type field struct {
		Key, Value string
		Suggest    []struct{ Value string }
	}
	var w struct {
		Session, Item string
		Step          struct {
			Data   map[string]any
			Fields []field
		}
		Done bool
	}
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	if w.Item != first.ID || w.Step.Data["proposed"] != true {
		t.Fatalf("the first panel: item %s, %v", w.Item, w.Step.Data)
	}
	offered, typed := map[string]string{}, map[string]string{}
	for _, f := range w.Step.Fields {
		typed[f.Key] = f.Value
		for _, o := range f.Suggest {
			offered[f.Key] = o.Value
		}
	}
	if offered["title"] != "Send Kim the signed form" || offered["context"] != "computer" || offered["time"] != "15m" || offered["energy"] != "low" || offered["due"] != "2026-11-27" {
		t.Errorf("offered: %v", offered)
	}
	if typed["title"] != "Signed form needed" || typed["context"] != "" || typed["due"] != "" || typed["kind"] != "action" {
		t.Errorf("a proposal chose: %v", typed)
	}
	step := func(choice string, values map[string]string) {
		t.Helper()
		w.Step.Data, w.Step.Fields = nil, nil
		robin.ok("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": choice, "values": values}, &w)
	}
	step("take", typed)
	values := map[string]string{}
	for _, f := range w.Step.Fields {
		values[f.Key] = f.Value
	}
	if values["title"] != "Send Kim the signed form" || values["due"] != "2026-11-27" || values["context"] != "computer" {
		t.Fatalf("after take all: %v", values)
	}
	step("apply", values)
	if !w.Done || m.calls() != 2 {
		t.Fatalf("apply: done %v, %d calls", w.Done, m.calls())
	}
	robin.ok("GET", "/api/v1/items/"+first.ID, nil, &iv)
	if iv.Kind != core.KindAction || iv.Title != "Send Kim the signed form" || iv.Due != "2026-11-27" || iv.Original != mail {
		t.Errorf("what was made: %+v", iv.Item)
	}
	// Its proposals are gone with it; the other capture's wait.
	if in := inbox(); !slices.Equal(in.Proposed, []string{second.ID}) {
		t.Errorf("inbox after clarifying one: %+v", in)
	}
	var stored map[string]inboxProposal
	s.st.GetUserState("robin", inboxProposalsKey, &stored)
	if len(stored) != 1 || stored[second.ID].Proposed["project"] != project || stored[second.ID].Space != "robin" {
		t.Errorf("stored: %+v", stored)
	}

	// The second panel: the proposed project is offered once "project" is the kind.
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	typed = map[string]string{}
	for _, f := range w.Step.Fields {
		typed[f.Key] = f.Value
	}
	step("take", typed)
	values = map[string]string{}
	for _, f := range w.Step.Fields {
		values[f.Key] = f.Value
	}
	if w.Item != second.ID || values["kind"] != "project" || values["project"] != project || values["title"] != "Call the plumber about the quote" {
		t.Errorf("the second panel after take all: item %s, %v", w.Item, values)
	}

	// A capture that changed since it was read loses its proposals.
	robin.ok("GET", "/api/v1/items/"+second.ID, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": second.ID, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "body", "new": "something else entirely"}}}}}, nil)
	if in := inbox(); len(in.Proposed) != 0 || in.Unasked != 2 {
		t.Errorf("inbox after the capture changed: %+v", in)
	}
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	if w.Step.Data["proposed"] != nil {
		t.Errorf("stale proposals are offered: %v", w.Step.Data)
	}

	// With the shared space allowing it, its capture is read against that space.
	robin.ok("PUT", "/api/v1/spaces/net/ai", map[string]string{"policy": "any"}, nil)
	if _, _, res := press(robin); res != (suggestRes{Done: 2}) {
		t.Errorf("after allowing the shared space: %+v", res)
	}
	s.st.GetUserState("robin", inboxProposalsKey, &stored)
	if stored[shared.ID].Space != "net" || stored[shared.ID].Proposed["project"] != "" {
		t.Errorf("the shared capture's proposals: %+v", stored[shared.ID])
	}
	// Another user's inbox was never read, and has nothing stored.
	var other map[string]inboxProposal
	if s.st.GetUserState("jo", inboxProposalsKey, &other) {
		t.Errorf("jo has proposals: %v", other)
	}
	// A capture token cannot start it.
	plain, _, err := s.st.AddToken("robin", "mail", "", []string{store.ScopeCapture})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", s.url+"/api/v1/inbox/suggest", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("a capture token pressing: %d", resp.StatusCode)
	}
}

// TestInboxFastLaneOnePressAtATime: while the model reads, the inbox says
// so, a second press is refused without asking anything twice, and what has
// arrived is already there.
func TestInboxFastLaneOnePressAtATime(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	for i := range 2 {
		robin.ok("POST", "/api/v1/capture", map[string]string{"text": fmt.Sprintf("capture number %02d", i)}, nil)
	}
	hold := make(chan struct{})
	m := &scripted{answer: func(msg string) (string, error) {
		if strings.Contains(msg, "capture number 01") {
			<-hold // the second capture's answer is slow
		}
		return `{"kind":"action","action":"Do it"}`, nil
	}}
	s.srv.AI = m
	type result struct {
		code int
		res  suggestRes
	}
	finished := make(chan result)
	go func() {
		var res suggestRes
		code, _ := s.login("robin").do("POST", "/api/v1/inbox/suggest", map[string]any{}, &res)
		finished <- result{code, res}
	}()
	var in inboxView
	var reading struct{ Reading bool }
	deadline := time.Now().Add(5 * time.Second)
	for len(in.Proposed) < 1 && time.Now().Before(deadline) { // the first answer arrives while the press is still at work
		time.Sleep(10 * time.Millisecond)
		robin.ok("GET", "/api/v1/inbox", nil, &in)
	}
	robin.ok("GET", "/api/v1/inbox", nil, &reading)
	if len(in.Proposed) != 1 || !reading.Reading {
		t.Errorf("while reading: %d ready, reading %v", len(in.Proposed), reading.Reading)
	}
	if code, body := robin.do("POST", "/api/v1/inbox/suggest", map[string]any{}, nil); code != 409 || !strings.Contains(body, "ai.inbox_running") || m.calls() != 2 {
		t.Errorf("a second press meanwhile: %d %s, %d calls", code, body, m.calls())
	}
	close(hold)
	if r := <-finished; r.code != 200 || r.res != (suggestRes{Done: 2}) {
		t.Errorf("the press: %+v", r)
	}
	robin.ok("GET", "/api/v1/inbox", nil, &reading)
	if reading.Reading {
		t.Error("the inbox still says it is being read")
	}
}

// TestInboxFastLaneLimitsAndFailures: at most a batch per press, oldest
// first; what was read is kept when the backend fails for some; a failure
// that is the same for every capture stops the press and is told.
func TestInboxFastLaneLimitsAndFailures(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	var ids []string
	for i := range inboxBatch + 2 {
		var c struct{ ID string }
		robin.ok("POST", "/api/v1/capture", map[string]string{"text": fmt.Sprintf("capture number %02d", i)}, &c)
		ids = append(ids, c.ID)
	}
	press := func() (int, string, suggestRes) {
		var res suggestRes
		code, body := robin.do("POST", "/api/v1/inbox/suggest", map[string]any{}, &res)
		return code, body, res
	}
	// A key that is not accepted: asked a few times at most, told, nothing stored.
	bad := &scripted{answer: func(string) (string, error) { return "", fmt.Errorf("%w: answered 401", ai.ErrKey) }}
	s.srv.AI = bad
	if code, body, _ := press(); code != 502 || !strings.Contains(body, "ai.key") || bad.calls() > inboxWorkers {
		t.Errorf("a rejected key: %d %s, %d calls", code, body, bad.calls())
	}
	var stored map[string]inboxProposal
	if s.st.GetUserState("robin", inboxProposalsKey, &stored) {
		t.Errorf("stored after a rejected key: %v", stored)
	}
	// One capture gets no usable answer, one an empty one: the rest is kept.
	m := &scripted{answer: func(msg string) (string, error) {
		switch {
		case strings.Contains(msg, "capture number 03"):
			return "I would rather not.", nil
		case strings.Contains(msg, "capture number 05"):
			return `{"kind":"","action":""}`, nil
		}
		return `{"kind":"action","action":"Do it","context":"home"}`, nil
	}}
	s.srv.AI = m
	code, body, res := press()
	if code != 200 || res != (suggestRes{Done: inboxBatch - 1, Failed: 1, Left: 2}) || m.calls() != inboxBatch {
		t.Fatalf("the first batch: %d %s, %d calls", code, body, m.calls())
	}
	var in inboxView
	robin.ok("GET", "/api/v1/inbox", nil, &in)
	// Ready: the batch without the failed and the empty one. Not asked yet:
	// the failed one and the two beyond the batch.
	if len(in.Proposed) != inboxBatch-2 || in.Unasked != 3 || slices.Contains(in.Proposed, ids[3]) || slices.Contains(in.Proposed, ids[5]) || slices.Contains(in.Proposed, ids[inboxBatch]) {
		t.Errorf("inbox after the first batch: %d ready, %d unasked", len(in.Proposed), in.Unasked)
	}
	// The next press takes the rest, and the failed one again; the empty answer is not asked for twice.
	if _, _, res := press(); res != (suggestRes{Done: 2, Failed: 1}) || m.calls() != inboxBatch+3 {
		t.Errorf("the second batch: %+v, %d calls", res, m.calls())
	}
}
