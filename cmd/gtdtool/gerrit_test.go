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

// One pass against a made-up Gerrit and a made-up gtd: open changes are left
// alone, merged and abandoned ones are reported with their address, and a
// change Gerrit does not show fails the run without stopping the others.
func TestWatchGerrit(t *testing.T) {
	status := map[string]string{"5208": "MERGED", "77": "NEW", "90": "ABANDONED"}
	var asked []string
	gerrit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if u, p, ok := r.BasicAuth(); !ok || u != "robin" || p != "http-secret" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		st, ok := status[strings.TrimPrefix(r.URL.Path, "/a/changes/")]
		if !ok {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, ")]}'\n{\"id\":\"x\",\"subject\":\"never sent on\",\"status\":%q}\n", st)
	}))
	defer gerrit.Close()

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

	dir := t.TempDir()
	auth, token := filepath.Join(dir, "auth"), filepath.Join(dir, "token")
	os.WriteFile(auth, []byte("robin:http-secret\n"), 0o600)
	os.WriteFile(token, []byte("gtd_test_token\n"), 0o600)
	args := []string{"watch-gerrit", "-gerrit", gerrit.URL + "/", "-gerrit-auth", auth, "-server", gtd.URL, "-token-file", token}

	var out strings.Builder
	if err := run(append(args, "-dry-run"), &out); err == nil || len(reports) != 0 {
		t.Errorf("dry run: err %v, reports %v", err, reports)
	}
	if !strings.Contains(out.String(), "gerrit:5208: merged, would report (2 waiting)") {
		t.Errorf("dry run says:\n%s", out.String())
	}

	out.Reset()
	asked = nil
	err := run(args, &out)
	if err == nil || !strings.Contains(err.Error(), "1 of 5") {
		t.Errorf("the change Gerrit does not show fails the run: %v", err)
	}
	want := []map[string]string{
		{"key": "gerrit:5208", "said": "merged", "url": gerrit.URL + "/c/5208"},
		{"key": "gerrit:90", "said": "abandoned", "url": gerrit.URL + "/c/90"},
	}
	if fmt.Sprint(reports) != fmt.Sprint(want) {
		t.Errorf("reported %v\n    want %v", reports, want)
	}
	if fmt.Sprint(asked) != "[/a/changes/404 /a/changes/5208 /a/changes/77 /a/changes/90]" {
		t.Errorf("asked Gerrit for %v", asked)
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

	// Wrong credentials, no token, no address: said plainly.
	os.WriteFile(auth, []byte("robin:wrong\n"), 0o600)
	out.Reset()
	if err := run(args, &out); err == nil || !strings.Contains(out.String(), "check -gerrit-auth") {
		t.Errorf("wrong password: %v\n%s", err, out.String())
	}
	t.Setenv("GTD_TOKEN", "")
	if err := run([]string{"watch-gerrit", "-gerrit", gerrit.URL}, &out); err == nil || !strings.Contains(err.Error(), "no gtd token") {
		t.Errorf("no token: %v", err)
	}
	if err := run([]string{"watch-gerrit"}, &out); err == nil || !strings.Contains(err.Error(), "-gerrit") {
		t.Errorf("no address: %v", err)
	}
}
