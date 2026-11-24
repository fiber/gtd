package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSSH puts a made-up ssh in place: a script that notes how it was
// called and answers as a Gerrit would (or fails).
func fakeSSH(t *testing.T, answer string, exit int) (calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %s\ncat %s\n[ %d -eq 0 ] || echo 'Permission denied (publickey).' >&2\nexit %d\n",
		calls, filepath.Join(dir, "answer"), exit, exit)
	os.WriteFile(filepath.Join(dir, "answer"), []byte(answer), 0o600)
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o700)
	old := sshCommand
	sshCommand = filepath.Join(dir, "ssh")
	t.Cleanup(func() { sshCommand = old })
	return calls
}

// One pass against a made-up Gerrit and a made-up gtd: open changes are left
// alone, merged and abandoned ones are reported with their address, and a
// change Gerrit does not show fails the run without stopping the others.
func TestWatchGerrit(t *testing.T) {
	// As "gerrit query --format=JSON" answers: a change per line, numbers as
	// numbers or (older servers) as text, then the statistics.
	calls := fakeSSH(t, `{"project":"net","number":5208,"subject":"never sent on","url":"https://gerrit.example.org/c/net/+/5208","open":false,"status":"MERGED"}
{"project":"net","number":"77","subject":"never sent on","url":"https://gerrit.example.org/c/net/+/77","open":true,"status":"NEW"}
{"project":"net","number":90,"subject":"never sent on","url":"gopher://odd","open":false,"status":"ABANDONED"}
{"type":"stats","rowCount":3,"runTimeMilliseconds":4,"moreChanges":false}
`, 0)

	var reports []map[string]string
	gtd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gtd/api/v1/signals" || r.Header.Get("Authorization") != "Bearer gtd_test_token" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		if r.Method == "GET" {
			if r.URL.Query().Get("source") != "gerrit" {
				t.Errorf("asked for %q", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"signals":[{"key":"gerrit:404","source":"gerrit","waiting":1},{"key":"gerrit:5208","source":"gerrit","waiting":2},
				{"key":"gerrit:77","source":"gerrit","waiting":1},{"key":"gerrit:90","source":"gerrit","waiting":1},{"key":"gerrit:topic-x","source":"gerrit","waiting":1}]}`)
			return
		}
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		reports = append(reports, in)
		fmt.Fprintf(w, `{"key":%q,"moved":2}`, in["key"])
	}))
	defer gtd.Close()

	token := filepath.Join(t.TempDir(), "token")
	os.WriteFile(token, []byte("gtd_test_token\n"), 0o600)
	args := []string{"watch-gerrit", "-gerrit", "robin@gerrit.example.org", "-server", gtd.URL, "-token-file", token}

	var out strings.Builder
	if err := run(append(args, "-dry-run"), &out); err == nil || len(reports) != 0 {
		t.Errorf("dry run: err %v, reports %v", err, reports)
	}
	if !strings.Contains(out.String(), "gerrit:5208: merged, would report (2 waiting)") {
		t.Errorf("dry run says:\n%s", out.String())
	}

	out.Reset()
	os.Remove(calls)
	err := run(args, &out)
	if err == nil || !strings.Contains(err.Error(), "1 of 5") {
		t.Errorf("the change Gerrit does not show fails the run: %v", err)
	}
	want := []map[string]string{
		{"key": "gerrit:5208", "said": "merged", "url": "https://gerrit.example.org/c/net/+/5208"},
		{"key": "gerrit:90", "said": "abandoned"}, // an address that is no web address is left out
	}
	if fmt.Sprint(reports) != fmt.Sprint(want) {
		t.Errorf("reported %v\n    want %v", reports, want)
	}
	// One connection for all of them, never asking for a password.
	called, _ := os.ReadFile(calls)
	if got, want := strings.TrimSpace(string(called)),
		"-p 29418 -o BatchMode=yes -o ConnectTimeout=20 robin@gerrit.example.org gerrit query --format=JSON change:404 OR change:5208 OR change:77 OR change:90"; got != want {
		t.Errorf("ssh was called with\n %s\nwant\n %s", got, want)
	}
	for _, line := range []string{"gerrit:404: gerrit does not know this change", "gerrit:5208: merged, 2 actions are next again",
		"gerrit:77: open (new), 1 waiting", "gerrit:90: abandoned, 2 actions", "gerrit:topic-x: skipped"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing %q in:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "never sent on") {
		t.Error("the subject is printed")
	}

	// Another port.
	os.Remove(calls)
	run(append(args, "-port", "2222", "-dry-run"), &out)
	if called, _ := os.ReadFile(calls); !strings.HasPrefix(string(called), "-p 2222 ") {
		t.Errorf("port: %s", called)
	}

	// A key of its own: that one and no other.
	key := filepath.Join(t.TempDir(), "watch-key")
	os.WriteFile(key, []byte("not a real key\n"), 0o600)
	os.Remove(calls)
	run(append(args, "-key", key, "-dry-run"), &out)
	if called, _ := os.ReadFile(calls); !strings.Contains(string(called), " -i "+key+" -o IdentitiesOnly=yes -o IdentityAgent=none robin@gerrit.example.org gerrit query") {
		t.Errorf("key: %s", called)
	}
	if err := run(append(args, "-key", key+"-missing"), &out); err == nil || !strings.Contains(err.Error(), "-key") {
		t.Errorf("a key file that is not there: %v", err)
	}

	// ssh fails (no key, host unknown): nothing is reported, and it says how to check.
	fakeSSH(t, "", 255)
	reports = nil
	if err := run(args, &out); err == nil || !strings.Contains(err.Error(), "Permission denied") || !strings.Contains(err.Error(), "gerrit version") || len(reports) != 0 {
		t.Errorf("ssh failed: %v, reports %v", err, reports)
	}
	// Gerrit refuses the query.
	fakeSSH(t, `{"type":"error","message":"line 1:8 no viable alternative"}`+"\n", 0)
	if err := run(args, &out); err == nil || !strings.Contains(err.Error(), "refused the query") {
		t.Errorf("refused: %v", err)
	}
	// What is no host is never handed to ssh, least of all an option.
	for _, bad := range []string{"", "-oProxyCommand=x", "robin@host;rm", "https://gerrit.example.org", "a b"} {
		if err := run([]string{"watch-gerrit", "-gerrit", bad, "-server", gtd.URL, "-token-file", token}, &out); err == nil || !strings.Contains(err.Error(), "[user@]host") {
			t.Errorf("-gerrit %q: %v", bad, err)
		}
	}
	t.Setenv("GTD_TOKEN", "")
	if err := run([]string{"watch-gerrit", "-gerrit", "gerrit.example.org"}, &out); err == nil || !strings.Contains(err.Error(), "no gtd token") {
		t.Errorf("no token: %v", err)
	}
}
