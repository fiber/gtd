package web

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fiber/gtd/store"
)

// An action waits for "gerrit:5208". A watcher with a token of scope
// "signal" sees that signal's name, reports it as over, and the action is
// next again with a line in its thread. The token opens nothing else.
func TestSignals(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	review := robin.create("robin", map[string]any{"kind": "action", "title": "Rebase the driver", "state": "waiting", "waiting_on": "gerrit:5208"})
	second := robin.create("robin", map[string]any{"kind": "action", "title": "Announce the driver", "state": "waiting", "waiting_on": "Gerrit:5208"})
	other := robin.create("robin", map[string]any{"kind": "action", "title": "Review the docs", "state": "waiting", "waiting_on": "gerrit:77"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Hear from Kim", "state": "waiting", "waiting_on": "Kim"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Wait for the build", "state": "waiting", "waiting_on": "ci:main"})

	// Waiting for: the changes in review are one group, named by their source.
	var eng struct {
		Items []struct {
			ID, Whom string
			Signal   bool
		}
	}
	robin.ok("GET", "/api/v1/engage?tab=waiting", nil, &eng)
	groups := ""
	for _, b := range eng.Items {
		groups += b.Whom + " "
		if b.Signal != (b.Whom != "Kim") {
			t.Errorf("%s: signal %v", b.Whom, b.Signal)
		}
	}
	if groups != "gerrit gerrit gerrit Kim ci " {
		t.Errorf("groups: %q", groups)
	}
	var people []struct{ Name string }
	robin.ok("GET", "/api/v1/people", nil, &people)
	for _, p := range people {
		if strings.Contains(p.Name, ":") {
			t.Errorf("a signal is listed as a person: %q", p.Name)
		}
	}

	plain, _, err := s.st.AddToken("robin", "watcher", "", []string{store.ScopeSignal})
	if err != nil {
		t.Fatal(err)
	}
	call := func(token, method, path, body string, out any) (int, string) {
		req, _ := http.NewRequest(method, s.url+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if out != nil && res.StatusCode == 200 {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode, string(data)
	}
	var open struct {
		Signals []struct {
			Key, Source string
			Waiting     int
		}
	}
	if code, text := call(plain, "GET", "/api/v1/signals?source=gerrit", "", &open); code != 200 || len(open.Signals) != 2 ||
		open.Signals[0].Key != "gerrit:5208" || open.Signals[0].Waiting != 2 || open.Signals[1].Key != "gerrit:77" ||
		strings.Contains(text, "driver") {
		t.Fatalf("open signals: %d %s", code, text)
	}
	if code, _ := call(plain, "GET", "/api/v1/signals", "", &open); code != 200 || len(open.Signals) != 3 {
		t.Errorf("all sources: %d %+v", code, open.Signals)
	}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/me", ""}, {"GET", "/api/v1/engage?tab=waiting", ""}, {"GET", "/api/v1/items/" + review, ""}, {"GET", "/api/v1/search?q=driver", ""},
		{"POST", "/api/v1/capture", `{"text":"x"}`}, {"POST", "/api/v1/ops", `{"space":"robin","ops":[{"type":"create","payload":{"kind":"note","title":"x"}}]}`},
	} {
		if code, _ := call(plain, c.method, c.path, c.body, nil); code != 403 {
			t.Errorf("%s %s with a signal token: %d, want 403", c.method, c.path, code)
		}
	}
	capture, _, _ := s.st.AddToken("robin", "phone", "", []string{store.ScopeCapture})
	if code, _ := call(capture, "POST", "/api/v1/signals", `{"key":"gerrit:5208"}`, nil); code != 403 {
		t.Errorf("a capture token reports a signal: %d", code)
	}
	for _, bad := range []string{`{"key":"Kim"}`, `{"key":"gerrit:5208","url":"javascript:alert(1)"}`, `{"key":"gerrit:5208","said":"` + strings.Repeat("x", 201) + `"}`} {
		if code, _ := call(plain, "POST", "/api/v1/signals", bad, nil); code != 400 {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}

	var res struct {
		Key   string
		Moved int
	}
	if code, text := call(plain, "POST", "/api/v1/signals", `{"key":"gerrit:5208","said":"merged","url":"https://gerrit.example.org/c/5208"}`, &res); code != 200 || res.Moved != 2 {
		t.Fatalf("report: %d %s", code, text)
	}
	for id, want := range map[string]string{review: "next", second: "next", other: "waiting"} {
		var it struct {
			State     string
			WaitingOn string `json:"waiting_on"`
			UpdatedBy string `json:"updated_by"`
		}
		robin.ok("GET", "/api/v1/items/"+id, nil, &it)
		if it.State != want || want == "next" && (it.WaitingOn != "" || it.UpdatedBy != "system") {
			t.Errorf("%s: %+v, want %s", id, it, want)
		}
	}
	var thread []struct{ Body, Author string }
	robin.ok("GET", "/api/v1/items/"+review+"/comments", nil, &thread)
	if len(thread) != 1 || !strings.HasPrefix(thread[0].Body, "gerrit:5208: merged") || !strings.Contains(thread[0].Body, "https://gerrit.example.org/c/5208") || thread[0].Author != "system" {
		t.Errorf("thread: %+v", thread)
	}
	// It is on Engage, marked as come back.
	var next struct {
		Items []struct {
			ID         string
			Resurfaced bool
		}
	}
	robin.ok("GET", "/api/v1/engage?all=1", nil, &next)
	back := 0
	for _, b := range next.Items {
		if (b.ID == review || b.ID == second) && b.Resurfaced {
			back++
		}
	}
	if back != 2 {
		t.Errorf("on Engage, come back: %d of 2 in %+v", back, next.Items)
	}
	// Reported again: nothing happens. Its history says who did it.
	if code, _ := call(plain, "POST", "/api/v1/signals", `{"key":"gerrit:5208","said":"merged"}`, &res); code != 200 || res.Moved != 0 {
		t.Errorf("again: %d %+v", code, res)
	}
	// A signed-in user may report one too (to try it out).
	robin.ok("POST", "/api/v1/signals", map[string]any{"key": "ci:main"}, &res)
	if res.Moved != 1 {
		t.Errorf("by hand: %+v", res)
	}
}

// TestFlags: a watcher's token raises one flag with a count, changes it and
// takes it down; the user sees it with their next actions. The token still
// opens nothing else.
func TestFlags(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	plain, _, err := s.st.AddToken("robin", "watcher", "", []string{"signal"})
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string) int {
		req, _ := http.NewRequest("POST", s.url+"/api/v1/signals/flags", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	flags := func(c *client) []Flag {
		var out struct{ Flags []Flag }
		c.ok("GET", "/api/v1/engage", nil, &out)
		return out.Flags
	}
	if got := flags(robin); len(got) != 0 {
		t.Fatalf("flags at the start: %+v", got)
	}
	if code := post(`{"key":"Gerrit:Review","count":52,"text":"changes  to review and merge","url":"https://gerrit.example.org/dashboard/self"}`); code != 200 {
		t.Fatalf("raising the flag: %d", code)
	}
	if got := flags(robin); len(got) != 1 || got[0].Key != "gerrit:review" || got[0].Count != 52 || got[0].Text != "changes to review and merge" || got[0].URL == "" || got[0].At.IsZero() {
		t.Errorf("the flag: %+v", got)
	}
	post(`{"key":"gerrit:review","count":1}`)
	if got := flags(robin); len(got) != 1 || got[0].Count != 1 {
		t.Errorf("after the count changed: %+v", got)
	}
	if got := flags(s.login("jo")); len(got) != 0 {
		t.Errorf("jo sees robin's flag: %+v", got)
	}
	post(`{"key":"gerrit:review","count":0}`)
	if got := flags(robin); len(got) != 0 {
		t.Errorf("after it went down: %+v", got)
	}
	for _, bad := range []string{`{"key":"no colon","count":1}`, `{"key":"gerrit:review","count":-1}`, `{"key":"gerrit:review","count":1,"url":"javascript:alert(1)"}`} {
		if code := post(bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	req, _ := http.NewRequest("GET", s.url+"/api/v1/engage", nil)
	req.Header.Set("Authorization", "Bearer "+plain)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("the watcher's token reads Engage: %v %v", res, err)
	}
}
