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
		"params": map[string]any{"name": "comment", "arguments": map[string]string{"id": a, "text": "It is the one with the clock."}}})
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
	t.Setenv("GTD_TOKEN", "gtd_wrong_token")
	if err := cmdWait([]string{"-on", "nis-agent", "-server", server, "-seen", seen}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a wrong token, without -once: %v", err)
	}
}
