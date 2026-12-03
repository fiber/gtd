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

// TestPendingFlag: with -pending, the changes a Gerrit search finds become
// one number in gtd, whether there is one or many, and zero takes the flag
// down. Nothing about the changes themselves is sent.
func TestPendingFlag(t *testing.T) {
	var flags []map[string]any
	gtd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/gtd/api/v1/signals":
			fmt.Fprint(w, `{"signals":[]}`)
		case r.Method == "POST" && r.URL.Path == "/gtd/api/v1/signals/flags":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			flags = append(flags, in)
			fmt.Fprint(w, `{}`)
		default:
			http.Error(w, "no", http.StatusNotFound)
		}
	}))
	defer gtd.Close()
	token := filepath.Join(t.TempDir(), "token")
	os.WriteFile(token, []byte("gtd_test_token\n"), 0o600)
	base := []string{"watch-gerrit", "-gerrit", "robin@gerrit.example.org", "-server", gtd.URL, "-token-file", token,
		"-pending", "status:open label:Code-Review=+1,user=reviewbot -owner:self", "-pending-url", "https://gerrit.example.org/dashboard/self"}

	calls := fakeSSH(t, `{"number":11,"subject":"secret one","status":"NEW"}
{"number":12,"subject":"secret two","status":"NEW"}
{"number":13,"subject":"secret three","status":"NEW"}
{"type":"stats","rowCount":3}
`, 0)
	var out strings.Builder
	if err := run(append(base, "-dry-run"), &out); err != nil || !strings.Contains(out.String(), "gerrit:review: 3 pending, would set the flag") || len(flags) != 0 {
		t.Errorf("dry run: %v\n%s (%d flags set)", err, out.String(), len(flags))
	}
	out.Reset()
	if err := run(base, &out); err != nil || !strings.Contains(out.String(), "gerrit:review: 3 pending") {
		t.Fatalf("run: %v\n%s", err, out.String())
	}
	if len(flags) != 1 || flags[0]["key"] != "gerrit:review" || flags[0]["count"] != float64(3) || flags[0]["text"] != "changes to review and merge" ||
		flags[0]["url"] != "https://gerrit.example.org/dashboard/self" || strings.Contains(fmt.Sprint(flags[0]), "secret") {
		t.Errorf("the flag: %v", flags)
	}
	if said, _ := os.ReadFile(calls); !strings.Contains(string(said), "gerrit query --format=JSON -- status:open label:Code-Review=+1,user=reviewbot -owner:self") {
		t.Errorf("ssh was called with: %s", said)
	}
	// A second Gerrit under its own name: its flag is named after it, and it
	// asks gtd for its own signals only.
	out.Reset()
	if err := run(append(append([]string{}, base...), "-source", "gerrit-home", "-dry-run"), &out); err != nil || !strings.Contains(out.String(), "gerrit-home:review: 3 pending") {
		t.Errorf("-source gerrit-home: %v\n%s", err, out.String())
	}
	if err := run(append(append([]string{}, base...), "-source", "Not A Name"), &out); err == nil {
		t.Error("-source \"Not A Name\" is accepted")
	}
	// -port 0 leaves the port to ~/.ssh/config: no -p is passed.
	alias := append([]string{}, base...)
	alias[2] = "gerrit.gtd"
	os.Remove(calls)
	if err := run(append(alias, "-port", "0", "-dry-run"), &out); err != nil {
		t.Errorf("a Host alias with -port 0: %v", err)
	}
	if said, _ := os.ReadFile(calls); strings.Contains(string(said), "-p ") || !strings.Contains(string(said), " gerrit.gtd gerrit query") {
		t.Errorf("with -port 0 ssh was called with: %s", said)
	}
	// Without -pending-url the flag leads to Gerrit by itself: to the same
	// search for several changes, to the change when it is one.
	bare := append([]string{}, base[:len(base)-2]...)
	fakeSSH(t, `{"number":11,"status":"NEW","url":"https://gerrit.example.org/r/c/net/+/11"}
{"number":12,"status":"NEW","url":"https://gerrit.example.org/r/c/net/+/12"}
`, 0)
	if err := run(bare, &out); err != nil || flags[len(flags)-1]["url"] != "https://gerrit.example.org/r/q/status%3Aopen%20label%3ACode-Review%3D%2B1%2Cuser%3Dreviewbot%20-owner%3Aself" {
		t.Errorf("several, no -pending-url: %v, %v", err, flags[len(flags)-1])
	}
	fakeSSH(t, `{"number":11,"status":"NEW","url":"https://gerrit.example.org/c/net/+/11"}`+"\n", 0)
	if err := run(bare, &out); err != nil || flags[len(flags)-1]["url"] != "https://gerrit.example.org/c/net/+/11" {
		t.Errorf("one, no -pending-url: %v, %v", err, flags[len(flags)-1])
	}
	// Nothing found: the flag goes down.
	fakeSSH(t, `{"type":"stats","rowCount":0}`+"\n", 0)
	if err := run(base, &out); err != nil || flags[len(flags)-1]["count"] != float64(0) {
		t.Errorf("nothing pending: %v, %v", err, flags[len(flags)-1])
	}
	// A search that a shell would read is not sent.
	for _, bad := range []string{"status:open; rm -rf x", "status:open $(id)", "a|b", "x > y"} {
		args := append([]string{}, base...)
		args[8] = bad
		if err := run(args, &out); err == nil || !strings.Contains(err.Error(), "-pending") {
			t.Errorf("-pending %q: %v", bad, err)
		}
	}
}
