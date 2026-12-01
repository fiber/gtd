package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// TestWait: an action that waits for the agent's name is handed out once;
// the agent's own comment does not wake it again; a line of the user's in
// the thread does. A wrong token ends the wait at once.
func TestWait(t *testing.T) {
	s := newAgentSite(t)
	var tok struct{ Token string }
	s.do("POST", "/api/v1/me/tokens", map[string]any{"label": "nis-agent", "scopes": []string{"mcp"}}, &tok)
	if tok.Token == "" {
		t.Fatal("no token")
	}
	server := strings.TrimSuffix(s.url, "/gtd")
	seen := filepath.Join(t.TempDir(), "seen.json")
	t.Setenv("GTD_TOKEN", tok.Token)
	wait := func() (string, error) {
		var out bytes.Buffer
		err := cmdWait([]string{"-on", "NIS-agent", "-server", server, "-once", "-seen", seen}, &out, io.Discard)
		return out.String(), err
	}
	if out, err := wait(); !errors.Is(err, errNothing) || out != "" {
		t.Fatalf("nothing waits: %q %v", out, err)
	}
	a := s.action("Find the flaky test")
	var iv struct{ Rev uint64 }
	s.do("GET", "/api/v1/items/"+a, nil, &iv)
	s.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": a, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "waiting_on", "new": "nis-agent"}}}}}, nil)
	s.action("Something of robin's own")
	out, err := wait()
	if err != nil || !strings.Contains(out, "1 waiting for NIS-agent") || !strings.Contains(out, "Find the flaky test  (id "+a+", new)") || strings.Contains(out, "robin's own") {
		t.Fatalf("a new action: %q %v", out, err)
	}
	if out, err := wait(); !errors.Is(err, errNothing) {
		t.Errorf("handed out twice: %q %v", out, err)
	}
	// The agent comments through its token: that is not news for itself.
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "comment", "arguments": map[string]string{"item_id": a, "text": "It is the one with the clock."}}})
	req, _ := http.NewRequest("POST", s.url+"/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("the agent's comment: %v %v", res, err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if strings.Contains(string(data), `"isError":true`) {
		t.Fatalf("the agent's comment: %s", data)
	}
	if out, err := wait(); !errors.Is(err, errNothing) {
		t.Errorf("woken by its own comment: %q %v", out, err)
	}
	s.say(a, "Which clock?")
	out, err = wait()
	if err != nil || !strings.Contains(out, "Robin wrote in the thread") || !strings.Contains(out, "last in the thread, by Robin: Which clock?") {
		t.Errorf("the user's answer: %q %v", out, err)
	}
	// A task of the agent's own: asking wakes nobody, the user's verdict, a
	// question back and a plain answer do, each once; filing the task does not.
	mcpCall := func(tool string, args map[string]any) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
		req, _ := http.NewRequest("POST", s.url+"/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %v %v", tool, res, err)
		}
		data, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if strings.Contains(string(data), `"isError":true`) {
			t.Fatalf("%s: %s", tool, data)
		}
		return string(data)
	}
	wait() // the thread of the action above is handed out
	ask := map[string]any{"agent": "nis-agent", "session": "s1", "key": "storage", "question": "Files or a database?", "title": "Plan the archive"}
	mcpCall("ask", ask)
	var work struct{ Runs []struct{ ID, Title string } }
	s.do("GET", "/api/v1/agents", nil, &work)
	task := ""
	for _, r := range work.Runs {
		if r.Title == "Plan the archive" {
			task = r.ID
		}
	}
	if task == "" {
		t.Fatalf("the agent's task is not in the list: %+v", work.Runs)
	}
	if out, err := wait(); !errors.Is(err, errNothing) {
		t.Errorf("woken by its own question: %q %v", out, err)
	}
	comment := func(payload map[string]string) {
		t.Helper()
		s.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": task, "payload": payload}}}, nil)
	}
	comment(map[string]string{"body": "How many files?", "topic": "storage"})
	out, err = wait()
	if err != nil || !strings.Contains(out, "your task: Plan the archive  (id "+task+", Robin asked back about \"storage\")") || !strings.Contains(out, "next ask or report") {
		t.Errorf("a question back: %q %v", out, err)
	}
	mcpCall("ask", ask)
	comment(map[string]string{"body": "Files.", "topic": "storage", "status": "decided"})
	out, err = wait()
	if err != nil || !strings.Contains(out, "Robin decided \"storage\"") || !strings.Contains(out, "by Robin: Files.") {
		t.Errorf("a verdict: %q %v", out, err)
	}
	if out, err := wait(); !errors.Is(err, errNothing) {
		t.Errorf("the verdict woke it twice: %q %v", out, err)
	}
	s.do("GET", "/api/v1/items/"+task, nil, &iv)
	s.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": task, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "title", "old": "Plan the archive", "new": "Plan the archive (files)"}}}}}, nil)
	if out, err := wait(); !errors.Is(err, errNothing) {
		t.Errorf("renaming the task woke it: %q %v", out, err)
	}
	if got := mcpCall("report", map[string]any{"agent": "nis-agent", "session": "s1", "status": "working", "message": "On it."}); !strings.Contains(got, "decided") {
		t.Errorf("the report after the verdict: %s", got)
	}
	t.Setenv("GTD_TOKEN", "gtd_wrong_token")
	if err := cmdWait([]string{"-on", "nis-agent", "-server", server, "-seen", seen}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a wrong token, without -once: %v", err)
	}
}

// TestCallAndTools: the assistant's tools from a script. A capture lands in
// the inbox, a search finds it, numbers go as numbers, text may come from
// standard input, and a tool's refusal is an error.
func TestCallAndTools(t *testing.T) {
	s := newAgentSite(t)
	var tok struct{ Token string }
	s.do("POST", "/api/v1/me/tokens", map[string]any{"label": "script", "scopes": []string{"mcp"}}, &tok)
	server := strings.TrimSuffix(s.url, "/gtd")
	t.Setenv("GTD_TOKEN", tok.Token)
	var out bytes.Buffer
	if err := cmdTools([]string{"-server", server}, &out); err != nil || !strings.Contains(out.String(), "capture ") || !strings.Contains(out.String(), "search ") {
		t.Fatalf("tools: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := cmdCall([]string{"-server", server, "capture", "text=-"}, strings.NewReader("Renew the certificate\n"), &out); err != nil {
		t.Fatalf("capture: %v", err)
	}
	var in struct{ Captures []struct{ Title string } }
	s.do("GET", "/api/v1/inbox", nil, &in)
	if len(in.Captures) != 1 || in.Captures[0].Title != "Renew the certificate" {
		t.Errorf("the inbox after a capture: %+v", in.Captures)
	}
	out.Reset()
	if err := cmdCall([]string{"-server", server, "list_inbox", "limit=5"}, nil, &out); err != nil || !strings.Contains(out.String(), "Renew the certificate") || !json.Valid(out.Bytes()) {
		t.Errorf("list_inbox: %v %s", err, out.String())
	}
	// Text stays text, whatever it looks like: quotes, a number, "true".
	for _, text := range []string{`He said "restart it" and left`, "42", "true", `{"not":"json for us"}`} {
		if err := cmdCall([]string{"-server", server, "capture", "text=" + text}, nil, io.Discard); err != nil {
			t.Errorf("capture %q: %v", text, err)
		}
	}
	in.Captures = nil
	s.do("GET", "/api/v1/inbox", nil, &in)
	var titles []string
	for _, c := range in.Captures {
		titles = append(titles, c.Title)
	}
	if got := strings.Join(titles, "|"); !strings.Contains(got, `He said "restart it" and left`) || !strings.Contains(got, "|42|") || !strings.Contains(got, "|true|") {
		t.Errorf("captured as text: %s", got)
	}
	if err := cmdCall([]string{"-server", server, "list_inbox", "limit=many"}, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "wants a") {
		t.Errorf("a number that is none: %v", err)
	}
	if err := cmdCall([]string{"-server", server, "get_item", "id=nope"}, nil, io.Discard); err == nil {
		t.Error("an item that does not exist was no error")
	}
	if err := cmdCall([]string{"-server", server, "no_such_tool"}, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "no_such_tool") {
		t.Errorf("an unknown tool: %v", err)
	}
	if err := cmdCall([]string{"-server", server, "capture", "text"}, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "key=value") {
		t.Errorf("a bare argument: %v", err)
	}
}
