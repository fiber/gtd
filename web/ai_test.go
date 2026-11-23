package web

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// model is a stand-in generation backend: it records what it was sent.
type model struct {
	mu     sync.Mutex
	local  bool
	asked  []string
	answer string
}

func (m *model) Name() string { return "test-model" }
func (m *model) Local() bool  { return m.local }
func (m *model) Ask(_ context.Context, system, message string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, message)
	return m.answer, nil
}
func (m *model) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.asked)
}

// TestTaskLinesAndAIPolicy: the AI button proposes task lines and changes
// nothing; the user's acceptance adds them. No text of a space reaches a
// model its policy does not allow (Q-11), and none reaches it unasked.
func TestTaskLinesAndAIPolicy(t *testing.T) {
	s := newSite(t)
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	minutes := "Call with the plumber.\n\nRobin sends the photos by Friday. Dana gets a second quote.\nSomeone should check the insurance."
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Call notes", "body": minutes})
	shared := robin.create("net", map[string]any{"kind": "note", "title": "Team minutes", "body": minutes})
	ask := func(c *client, id string) (int, string) {
		return c.do("POST", "/api/v1/items/"+id+"/tasklines", map[string]any{}, nil)
	}

	// No backend: nothing to ask, and the client is told so.
	var me struct {
		AI     map[string]any
		Spaces []struct{ ID, AI string }
	}
	robin.ok("GET", "/api/v1/me", nil, &me)
	if me.AI["on"] != false {
		t.Errorf("/me without a backend: %v", me.AI)
	}
	if code, body := ask(robin, note); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("without a backend: %d %s", code, body)
	}

	// A cloud model. Spaces say nothing, which means "local": nothing is sent.
	m := &model{answer: `[{"who":"me","text":"Send the photos by Friday","quote":"Robin sends the photos by Friday."},
		{"who":"Dana","text":"Get a second quote","quote":"Dana gets a second quote."},
		{"who":"","text":"Check the insurance","quote":"Someone should check the insurance."},
		{"who":"Lee","text":"Paint the walls","quote":"Lee paints the walls."}]`}
	s.srv.AI = m
	robin.ok("GET", "/api/v1/me", nil, &me)
	if me.AI["on"] != true || me.AI["local"] != false || me.AI["name"] != "test-model" {
		t.Errorf("/me with a backend: %v", me.AI)
	}
	for _, id := range []string{note, shared} {
		if code, body := ask(robin, id); code != 403 || !strings.Contains(body, "ai.policy") {
			t.Errorf("a space that did not allow a cloud model: %d %s", code, body)
		}
	}
	if m.calls() != 0 {
		t.Fatalf("text was sent to the model %d times although no space allows it", m.calls())
	}

	// The policy: members set it; nobody else; only known values.
	set := func(c *client, space, policy string) int {
		code, _ := c.do("PUT", "/api/v1/spaces/"+space+"/ai", map[string]string{"policy": policy}, nil)
		return code
	}
	if set(robin, "robin", "any") != 200 || set(robin, "robin", "sometimes") != 400 || set(jo, "net", "any") != 404 || set(dana, "robin", "any") != 404 {
		t.Error("setting the AI policy: wrong status for one of the cases")
	}
	robin.ok("PUT", "/api/v1/me", map[string]any{"aliases": []string{"Rob", " R. ", "Rob"}}, nil)

	// Now the personal space allows it. The proposal changes nothing.
	var res struct {
		Lines []struct{ Who, Text, Quote string }
	}
	robin.ok("POST", "/api/v1/items/"+note+"/tasklines", map[string]any{}, &res)
	if len(res.Lines) != 3 || res.Lines[0].Who != "me" || res.Lines[1].Who != "Dana" || res.Lines[2].Who != "" {
		t.Fatalf("proposals: %+v", res.Lines) // the one without a source in the note is gone
	}
	if m.calls() != 1 || !strings.Contains(m.asked[0], minutes) || !strings.Contains(m.asked[0], "Rob, R., Robin") {
		t.Errorf("what the model was sent: %q", m.asked)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	if iv.Body != minutes || iv.Rev != 1 {
		t.Errorf("a proposal changed the note: rev %d", iv.Rev)
	}
	// The shared space still does not allow it, whatever the personal one says.
	if code, _ := ask(robin, shared); code != 403 || m.calls() != 1 {
		t.Errorf("the shared space after the personal one was opened: %d, %d calls", code, m.calls())
	}
	// Someone who cannot see the note cannot have it read either.
	if code, _ := ask(jo, note); code != 404 || m.calls() != 1 {
		t.Errorf("another user asking about robin's note: %d, %d calls", code, m.calls())
	}

	// Accepting two of the three: they are appended as task lines.
	var added struct{ Added int }
	robin.ok("POST", "/api/v1/items/"+note+"/tasklines", map[string]any{"accept": []map[string]string{
		{"who": "me", "text": "Send the photos by Friday"}, {"who": "Dana", "text": "Get a second quote"}}}, &added)
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	want := minutes + "\n\n## Action items\n\n- [ ] Me: Send the photos by Friday\n- [ ] Dana: Get a second quote\n"
	if added.Added != 2 || iv.Body != want || iv.Rev != 2 || m.calls() != 1 {
		t.Errorf("after accepting: added %d, rev %d, %d model calls, body:\n%s", added.Added, iv.Rev, m.calls(), iv.Body)
	}
	// Process note takes it from there.
	var w struct{ Step struct{ Key string } }
	if code, body := robin.do("POST", "/api/v1/wizard/note/start", map[string]string{"item": note}, &w); code != 200 {
		t.Errorf("Process note on the result: %d %s", code, body)
	}
	for _, bad := range []map[string]any{{"accept": []map[string]string{}}, {"accept": []map[string]string{{"who": "x\n- [ ] y", "text": "z"}}}, {"accept": []map[string]string{{"who": "me", "text": " "}}}} {
		if code, _ := robin.do("POST", "/api/v1/items/"+note+"/tasklines", bad, nil); code != 400 {
			t.Errorf("accepting %v: %d", bad, code)
		}
	}

	// "off" refuses even a model on our own machines; "local" allows that one.
	local := &model{local: true, answer: "[]"}
	s.srv.AI = local
	if code, _ := ask(robin, shared); code != 200 || local.calls() != 1 {
		t.Errorf("a local model in a space that says nothing: %d", code)
	}
	if set(dana, "net", "off") != 200 {
		t.Fatal("dana could not set the policy of her space")
	}
	if code, body := ask(robin, shared); code != 403 || !strings.Contains(body, "ai.policy") || local.calls() != 1 {
		t.Errorf("a space set to off: %d %s", code, body)
	}
	// The policy is part of the space and survives in an export.
	st, _ := must(s.st.View("dana")).State("net")
	if st.Space.AI != core.AIOff || st.Space.AIPolicy() != core.AIOff {
		t.Errorf("stored policy: %q", st.Space.AI)
	}
}

// TestOwnAI: a user's AI buttons use their own provider and key when they
// have set one up, and the server's otherwise. The key never comes back, and
// the space's policy still decides.
func TestOwnAI(t *testing.T) {
	s := newSite(t)
	robin, dana := s.login("robin"), s.login("dana")
	server := &model{answer: "[]"}
	s.srv.AI = server
	own := map[string]*model{}
	var built []ai.Options
	s.srv.NewAI = func(o ai.Options) (ai.Provider, error) {
		built = append(built, o)
		if own[o.APIKey] == nil {
			own[o.APIKey] = &model{answer: "[]"}
		}
		return own[o.APIKey], nil
	}
	note := robin.create("net", map[string]any{"kind": "note", "title": "Minutes", "body": "Robin sends the photos."})
	robin.ok("PUT", "/api/v1/spaces/net/ai", map[string]string{"policy": "any"}, nil)
	ask := func(c *client) (int, string) {
		return c.do("POST", "/api/v1/items/"+note+"/tasklines", map[string]any{}, nil)
	}

	for _, bad := range []map[string]string{{"provider": "other", "api_key": "k"}, {"provider": "gemini"}, {"provider": "anthropic", "api_key": " "}} {
		if code, body := robin.do("PUT", "/api/v1/me/ai", bad, nil); code != 400 || !strings.Contains(body, "ai.own.") {
			t.Errorf("setup %v: %d %s", bad, code, body)
		}
	}
	code, body := robin.do("PUT", "/api/v1/me/ai", map[string]string{"provider": "Gemini", "api_key": "robins-key", "model": "small"}, nil)
	if code != 200 || strings.Contains(body, "robins-key") {
		t.Fatalf("setting up: %d %s", code, body)
	}
	var me struct{ AI map[string]any }
	code, body = robin.do("GET", "/api/v1/me", nil, &me)
	if code != 200 || strings.Contains(body, "robins-key") || me.AI["own"] != true || me.AI["provider"] != "gemini" || me.AI["model"] != "small" || me.AI["on"] != true {
		t.Errorf("/me with an own setup: %d %v", code, me.AI)
	}
	me.AI = nil
	dana.ok("GET", "/api/v1/me", nil, &me)
	if me.AI["own"] != false || me.AI["provider"] != nil {
		t.Errorf("another user's /me: %v", me.AI)
	}

	// Each user's press goes to their own backend.
	if code, body := ask(robin); code != 200 {
		t.Fatalf("robin asks: %d %s", code, body)
	}
	if code, body := ask(dana); code != 200 {
		t.Fatalf("dana asks: %d %s", code, body)
	}
	if own["robins-key"].calls() != 1 || server.calls() != 1 {
		t.Errorf("calls: own %d, server %d", own["robins-key"].calls(), server.calls())
	}
	if last := built[len(built)-1]; last.Provider != "gemini" || last.APIKey != "robins-key" || last.Model != "small" {
		t.Errorf("built with %+v", last)
	}
	// A new model without retyping the key keeps the key; another provider needs its own.
	robin.ok("PUT", "/api/v1/me/ai", map[string]string{"provider": "gemini", "model": "large"}, nil)
	ask(robin)
	if last := built[len(built)-1]; last.APIKey != "robins-key" || last.Model != "large" {
		t.Errorf("after changing the model: %+v", last)
	}
	if code, _ := robin.do("PUT", "/api/v1/me/ai", map[string]string{"provider": "anthropic"}, nil); code != 400 {
		t.Errorf("another provider with the old key: %d", code)
	}
	// The space still decides.
	robin.ok("PUT", "/api/v1/spaces/net/ai", map[string]string{"policy": "local"}, nil)
	before := own["robins-key"].calls()
	if code, body := ask(robin); code != 403 || !strings.Contains(body, "ai.policy") || own["robins-key"].calls() != before {
		t.Errorf("own key against the space's policy: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/spaces/net/ai", map[string]string{"policy": "any"}, nil)

	// Without a server backend, only users with their own setup have AI.
	s.srv.AI = nil
	if code, _ := ask(robin); code != 200 {
		t.Errorf("own setup without a server backend: %d", code)
	}
	if code, body := ask(dana); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("no setup and no server backend: %d %s", code, body)
	}
	// Removing it falls back to the server's.
	s.srv.AI = server
	me.AI = nil
	robin.ok("DELETE", "/api/v1/me/ai", nil, &me.AI)
	n := server.calls()
	if code, _ := ask(robin); code != 200 || server.calls() != n+1 || me.AI["own"] != false {
		t.Errorf("after removing: %d, server calls %d, %v", code, server.calls(), me.AI)
	}
	// A token cannot read or set it.
	plain, _, err := s.st.AddToken("robin", "mail", "", []string{store.ScopeCapture})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("PUT", s.url+"/api/v1/me/ai", strings.NewReader(`{"provider":"gemini","api_key":"x"}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("a capture token setting the AI key: %d", res.StatusCode)
	}
}

// TestSuggestLabels: the pass's AI button proposes labels for the user's
// actions without a place, only from spaces that allow the model, and stores
// nothing.
func TestSuggestLabels(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	mine := robin.create("robin", map[string]any{"kind": "action", "title": "Call the plumber", "time": "30m"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Has a place", "context": "home"})
	robin.create("net", map[string]any{"kind": "action", "title": "Shared and unplaced", "owner": "robin"})
	ask := func() (int, string, map[string]map[string]string, int) {
		var res struct {
			Labels  map[string]map[string]string
			Skipped int
		}
		code, body := robin.do("POST", "/api/v1/engage/suggest", map[string]any{}, &res)
		return code, body, res.Labels, res.Skipped
	}
	if code, body, _, _ := ask(); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("without a backend: %d %s", code, body)
	}
	m := &model{answer: `[{"n":1,"context":"calls","time":"5m","energy":"low"}]`}
	s.srv.AI = m
	// Nothing allows a cloud model yet: nothing is sent.
	if code, _, labels, skipped := ask(); code != 200 || len(labels) != 0 || skipped != 2 || m.calls() != 0 {
		t.Errorf("no space allows it: %d %v skipped %d, %d calls", code, labels, skipped, m.calls())
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	code, _, labels, skipped := ask()
	if code != 200 || skipped != 1 || m.calls() != 1 || len(labels) != 1 || labels[mine]["context"] != "calls" || labels[mine]["energy"] != "low" || labels[mine]["time"] != "" {
		t.Fatalf("proposals: %d %v skipped %d, %d calls", code, labels, skipped, m.calls())
	}
	if sent := m.asked[0]; !strings.Contains(sent, "Call the plumber") || strings.Contains(sent, "Has a place") || strings.Contains(sent, "Shared and unplaced") || strings.Contains(sent, mine) {
		t.Errorf("sent to the model:\n%s", sent)
	}
	// Nothing was stored.
	var iv struct{ Context, Energy string }
	robin.ok("GET", "/api/v1/items/"+mine, nil, &iv)
	if iv.Context != "" || iv.Energy != "" {
		t.Errorf("the proposal was stored: %+v", iv)
	}
}

// TestClarifySuggest: Clarify's AI button offers the model's proposals at the
// panel's fields and chooses nothing; it is there only where the spaces
// involved allow the model.
func TestClarifySuggest(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	project := robin.create("robin", map[string]any{"kind": "project", "title": "Bathroom"})
	robin.ok("POST", "/api/v1/capture", map[string]string{"text": "plumber?? quote"}, nil)
	type field struct {
		Key, Value string
		Suggest    []struct{ Value string }
	}
	type res struct {
		Session string
		Step    struct {
			Data   map[string]any
			Fields []field
		}
		Done bool
	}
	var w res
	step := func(choice string, values map[string]string) (int, string) {
		w.Step.Data, w.Step.Fields = nil, nil
		return robin.do("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": choice, "values": values}, &w)
	}
	m := &model{answer: `{"kind":"project","action":"Call the plumber about the quote","outcome":"Bathroom has a quote","project":1,"context":"calls","time":"15m","energy":"low"}`}
	s.srv.AI = m
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	if w.Step.Data["ai"] != true {
		t.Errorf("the panel hides the AI button: %v", w.Step.Data)
	}
	if code, body := step("suggest", map[string]string{"title": "plumber?? quote"}); code != 403 || !strings.Contains(body, "ai.policy") || m.calls() != 0 {
		t.Errorf("suggest against the policy: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	if code, body := step("change", map[string]string{"title": "plumber?? quote"}); code != 200 || w.Step.Data["ai"] != true {
		t.Fatalf("the panel with AI allowed: %d %s", code, body)
	}
	if code, body := step("suggest", map[string]string{"title": "plumber?? quote", "kind": "action"}); code != 200 || m.calls() != 1 || !strings.Contains(body, `"proposed":true`) {
		t.Fatalf("suggest: %d %s", code, body)
	}
	step("change", map[string]string{"title": "plumber?? quote", "kind": "action"})
	if sent := m.asked[0]; !strings.Contains(sent, "plumber?? quote") || !strings.Contains(sent, "1. Bathroom") || strings.Contains(sent, project) {
		t.Errorf("sent to the model:\n%s", sent)
	}
	offered := map[string]string{}
	for _, f := range w.Step.Fields {
		for _, o := range f.Suggest {
			offered[f.Key] = o.Value
		}
		if f.Key == "kind" && f.Value != "action" || f.Key == "title" && f.Value != "plumber?? quote" || f.Key == "context" && f.Value != "" {
			t.Errorf("the proposal chose %s = %q", f.Key, f.Value)
		}
	}
	if offered["kind"] != "project" || offered["title"] != "Call the plumber about the quote" || offered["context"] != "calls" || offered["time"] != "15m" || offered["energy"] != "low" {
		t.Errorf("offered: %v", offered)
	}
	// Taking the kind brings the project field, with the proposed project offered there.
	step("change", map[string]string{"title": "plumber?? quote", "kind": "project"})
	offered = map[string]string{}
	for _, f := range w.Step.Fields {
		for _, o := range f.Suggest {
			offered[f.Key] = o.Value
		}
	}
	if offered["project"] != project {
		t.Errorf("the project is not offered: %v", offered)
	}
	// The user's own answers decide.
	if code, body := step("apply", map[string]string{"title": "Call the plumber", "kind": "action", "context": "home"}); code != 200 || !w.Done || m.calls() != 1 {
		t.Errorf("apply: %d %s", code, body)
	}
}

// TestClarifyTakeOverHTTP: "take all" turns the proposals into the panel's
// answers, which the user then saves like any other.
func TestClarifyTakeOverHTTP(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	robin.ok("POST", "/api/v1/capture", map[string]string{"text": "organise rooms for the holidays"}, nil)
	s.srv.AI = &model{answer: `{"kind":"project","action":"Ask Kim which dates work","outcome":"Rooms for the holidays are booked","project":0,"context":"calls","time":"15m","energy":""}`}
	var w struct {
		Session string
		Step    struct {
			Data   map[string]any
			Fields []struct{ Key, Value string }
		}
		Done bool
		Ops  []core.Op
	}
	step := func(choice string, values map[string]string) {
		t.Helper()
		w.Step.Data, w.Step.Fields = nil, nil
		robin.ok("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": choice, "values": values}, &w)
	}
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	typed := map[string]string{"title": "organise rooms for the holidays"}
	step("suggest", typed)
	step("change", typed)
	if w.Step.Data["proposed"] != true {
		t.Fatalf("nothing to take: %v", w.Step.Data)
	}
	step("take", typed)
	values := map[string]string{}
	for _, f := range w.Step.Fields {
		values[f.Key] = f.Value
	}
	if values["kind"] != "project" || values["title"] != "Rooms for the holidays are booked" || values["action"] != "Ask Kim which dates work" || values["context"] != "calls" || values["time"] != "15m" {
		t.Fatalf("after take: %v", values)
	}
	step("apply", values)
	if !w.Done {
		t.Fatal("apply after take did not finish")
	}
	var e struct {
		Items []struct {
			Title        string
			Context      string
			ProjectTitle string `json:"project_title"`
		}
	}
	robin.ok("GET", "/api/v1/engage", nil, &e)
	if len(e.Items) != 1 || e.Items[0].Title != "Ask Kim which dates work" || e.Items[0].Context != "calls" || e.Items[0].ProjectTitle != "Rooms for the holidays are booked" {
		t.Errorf("what was made: %+v", e.Items)
	}
}
