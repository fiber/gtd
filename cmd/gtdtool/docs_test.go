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

// TestDocsSync: `gtdtool docs sync` reads a directory and sends its
// documents with a token; a dry run sends nothing. (What a sync does with
// renames, links and files is tested where the server is: cmd/gtd.)
func TestDocsSync(t *testing.T) {
	var synced []map[string]any
	uploads := 0
	gtd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gtd_docs_token" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/gtd/api/v1/docs/handbook":
			fmt.Fprint(w, `{"user":"robin","space":"","entries":{}}`)
		case r.Method == "POST" && r.URL.Path == "/gtd/api/v1/docs/handbook/sync":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			synced = append(synced, in)
			notes, _ := in["notes"].([]any)
			fmt.Fprintf(w, `{"created":%d}`, len(notes))
		case r.Method == "POST" && r.URL.Path == "/gtd/api/v1/attachments":
			uploads++
			fmt.Fprint(w, `{"sha256":"x"}`)
		default:
			http.Error(w, "no such route: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer gtd.Close()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "guide"), 0o755)
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Handbook\n\nSee [setup](guide/setup.md).\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "guide", "setup.md"), []byte("# Setting up\n\n![parts](../parts.png)\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "parts.png"), []byte("\x89PNG pretend"), 0o644)
	token := filepath.Join(t.TempDir(), "token")
	os.WriteFile(token, []byte("gtd_docs_token\n"), 0o600)
	args := []string{"docs", "sync", "-source", "handbook", "-area", "A1", "-restrict", "local", "-server", gtd.URL, "-token-file", token}

	var out strings.Builder
	if err := run(append(append([]string{}, args...), "-dry-run", dir), &out); err != nil || len(synced) != 0 || uploads != 0 || !strings.Contains(out.String(), "2 added") {
		t.Fatalf("dry run: %v, %d syncs, %d uploads\n%s", err, len(synced), uploads, out.String())
	}
	out.Reset()
	if err := run(append(append([]string{}, args...), dir), &out); err != nil {
		t.Fatalf("sync: %v\n%s", err, out.String())
	}
	if len(synced) != 1 || uploads != 1 || synced[0]["area"] != "A1" || synced[0]["restrict"] != "local" || len(synced[0]["notes"].([]any)) != 2 ||
		!strings.Contains(out.String(), `source "handbook"`) || !strings.Contains(out.String(), "2 added") {
		t.Errorf("sync: %d calls, %d uploads, %v\n%s", len(synced), uploads, synced, out.String())
	}
	for name, bad := range map[string][]string{
		"no directory": args,
		"a bad source": {"docs", "sync", "-source", "Not A Name", "-server", gtd.URL, "-token-file", token, dir},
		"no token":     {"docs", "sync", "-source", "handbook", "-server", gtd.URL, dir},
		"not sync":     {"docs", "list"},
	} {
		t.Setenv("GTD_TOKEN", "")
		if err := run(bad, &out); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
