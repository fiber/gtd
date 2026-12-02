package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// TestDocsOverHTTP: the routes of `gtd docs` (IMPORT.md §8): what a token of
// scope "docs" may do and what not, that a tracked note is read-only in the
// app and still updated by a sync when it is locked, and the Notes filter.
func TestDocsOverHTTP(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	var tok struct{ ID, Token string }
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "docs on the laptop", "scopes": []string{"docs"}}, &tok)
	capture, _, err := s.st.AddToken("robin", "phone", "", []string{store.ScopeCapture})
	if err != nil {
		t.Fatal(err)
	}
	call := func(token, method, path string, in, out any) (int, string) {
		t.Helper()
		var body io.Reader
		if in != nil {
			data, _ := json.Marshal(in)
			body = bytes.NewReader(data)
		}
		req, _ := http.NewRequest(method, s.url+path, body)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if out != nil && res.StatusCode == 200 {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatalf("%s %s: %v in %s", method, path, err, data)
			}
		}
		return res.StatusCode, string(data)
	}
	note := func(path, title, body, hash string) core.DocNote {
		return core.DocNote{Path: path, Hash: hash, File: "f-" + hash, Item: core.Item{ID: "doc-" + strings.TrimSuffix(path, ".md"), Title: title, Body: body, Original: "# " + title + "\n\n" + body}}
	}

	// A new source: nothing is known of it.
	var state struct {
		User, Space string
		Entries     map[string]core.DocEntry
	}
	if code, body := call(tok.Token, "GET", "/api/v1/docs/handbook", nil, &state); code != 200 || state.User != "robin" || state.Space != "" || len(state.Entries) != 0 {
		t.Fatalf("state of a new source: %d %s", code, body)
	}
	var res core.DocResult
	sync := core.DocSync{Root: "laptop:/work/hand book", Commit: "0123456789abcdef", Remote: "git.example.org/docs.git",
		Notes: []core.DocNote{note("setup.md", "Setting up", "First the keys.", "h1"), note("usage.md", "Using it", "See [[doc-setup]].", "h2")}}
	if code, body := call(tok.Token, "POST", "/api/v1/docs/handbook/sync", sync, &res); code != 200 || res != (core.DocResult{Created: 2}) {
		t.Fatalf("first sync with the token: %d %s", code, body)
	}
	// A path of a synced document, written as code, opens its note: for its
	// owner, however much of the path is written, and for nobody else.
	said := func(c *client, user, text string) string {
		t.Helper()
		id := c.create(user, map[string]any{"kind": "action", "state": "next", "title": "Read it"})
		c.ok("POST", "/api/v1/ops", map[string]any{"space": user, "ops": []map[string]any{{"type": "comment", "item": id, "payload": map[string]string{"body": text}}}}, nil)
		var thread []struct {
			BodyHTML string `json:"body_html"`
		}
		c.ok("GET", "/api/v1/items/"+id+"/comments", nil, &thread)
		return thread[0].BodyHTML
	}
	text := "Full text: `docs/setup.md`, also `setup.md`, not `other.md`, not `setup.go`, and [`usage.md`](https://example.org)."
	got := said(robin, "robin", text)
	if strings.Count(got, `<a class="doc-link" href="i/doc-setup" title="Setting up">`) != 2 || strings.Contains(got, `href="i/doc-usage"`) || !strings.Contains(got, "<code>other.md</code>") {
		t.Errorf("robin's comment: %s", got)
	}
	if got := said(jo, "jo", text); strings.Contains(got, "doc-link") {
		t.Errorf("jo's comment links robin's document: %s", got)
	}
	if code, body := call(tok.Token, "POST", "/api/v1/docs/Hand Book/sync", sync, nil); code != 400 {
		t.Errorf("a bad source name: %d %s", code, body)
	}
	if code, body := call(tok.Token, "POST", "/api/v1/docs/other/sync", core.DocSync{Space: "no-such-space", Notes: sync.Notes}, nil); code != 404 {
		t.Errorf("a source for a space the user is not in: %d %s", code, body)
	}

	// The token does this and nothing else; no other token does this.
	if code, _ := call(tok.Token, "POST", "/api/v1/attachments", nil, nil); code != 400 {
		t.Errorf("storing a file with the docs token (no file sent): %d, want 400 for the empty request", code)
	}
	for _, r := range [][2]string{{"GET", "/api/v1/items"}, {"GET", "/api/v1/items/doc-setup"}, {"POST", "/api/v1/ops"}, {"POST", "/api/v1/capture"},
		{"GET", "/api/v1/me"}, {"GET", "/api/v1/notes"}, {"GET", "/api/v1/search?q=keys"}, {"POST", "/api/v1/import"}, {"GET", "/api/v1/att/abc"}, {"GET", "/api/v1/me/tokens"}} {
		if code, body := call(tok.Token, r[0], r[1], map[string]string{"text": "x"}, nil); code != 403 {
			t.Errorf("%s %s with the docs token: %d %s", r[0], r[1], code, body)
		}
	}
	for _, r := range [][2]string{{"GET", "/api/v1/docs"}, {"GET", "/api/v1/docs/handbook"}, {"POST", "/api/v1/docs/handbook/sync"}, {"DELETE", "/api/v1/docs/handbook"}, {"POST", "/api/v1/attachments"}} {
		if code, body := call(capture, r[0], r[1], core.DocSync{}, nil); code != 403 {
			t.Errorf("%s %s with a capture token: %d %s", r[0], r[1], code, body)
		}
	}
	// Somebody else's source of the same name is their own.
	jo.ok("GET", "/api/v1/docs/handbook", nil, &state)
	if state.User != "jo" || len(state.Entries) != 0 {
		t.Errorf("jo sees robin's source: %+v", state)
	}

	// In the app: the note says what it follows; its text is not changed here.
	var iv ItemView
	robin.ok("GET", "/api/v1/items/doc-setup", nil, &iv)
	if tr := iv.Tracked; tr == nil || tr.Source != "handbook" || tr.Path != "setup.md" || tr.Commit != sync.Commit || tr.Synced == "" || iv.State != core.StUnsorted || iv.Source.Via != core.ViaDocs {
		t.Fatalf("the tracked note: %+v %+v", iv.Item, iv.Tracked)
	}
	patch := func(field string, value any, via string) (int, string) {
		robin.ok("GET", "/api/v1/items/doc-setup", nil, &iv)
		return robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": "doc-setup", "base_rev": iv.Rev, "via": via,
			"changes": []map[string]any{{"field": field, "new": value}}}}}, nil)
	}
	for _, via := range []string{"", core.ViaDocs} { // saying "docs" does not make a browser a sync
		for _, field := range []string{"title", "body"} {
			if code, body := patch(field, "mine", via); code != 400 || !strings.Contains(body, "this note follows handbook/setup.md: change it there") {
				t.Errorf("patching %s (via %q): %d %s", field, via, code, body)
			}
		}
		if code, body := patch("tracked", nil, via); code != 400 {
			t.Errorf("taking the marker off (via %q): %d %s", via, code, body)
		}
	}
	if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create", "via": core.ViaDocs,
		"payload": map[string]any{"kind": "note", "title": "forged", "tracked": map[string]string{"by": "robin", "source": "handbook", "path": "x.md"}}}}}, nil); code != 400 {
		t.Errorf("making a tracked note in the browser: %d %s", code, body)
	}

	// Locked behind the PIN, it still follows its file.
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	if code, body := patch("confidential", true, ""); code != 200 {
		t.Fatalf("marking a tracked note confidential: %d %s", code, body)
	}
	robin.ok("GET", "/api/v1/items/doc-setup", nil, &iv)
	if !iv.Locked {
		t.Fatal("the note is not locked")
	}
	sync.Restrict = core.RestrictLocal
	sync.Notes = []core.DocNote{note("setup.md", "Setting up", "First the keys, then the rest.", "h1b")}
	if code, body := call(tok.Token, "POST", "/api/v1/docs/handbook/sync", sync, &res); code != 200 || res != (core.DocResult{Updated: 1}) {
		t.Fatalf("sync of a locked note: %d %s", code, body)
	}
	v, _ := s.st.View("robin")
	if it, _ := v.Item("robin", "doc-setup"); it.Body != "First the keys, then the rest." || !it.Confidential || it.Restrict != core.RestrictLocal || it.Tracked.Hash != "h1b" {
		t.Errorf("the locked note after the sync: %+v", it)
	}
	if it, _ := v.Item("robin", "doc-usage"); it.Restrict != core.RestrictLocal {
		t.Errorf("the restriction said for the source is not on its other note: %q", it.Restrict)
	}

	// Notes: the filter by source, offered when there is one.
	plain := robin.create("robin", map[string]any{"kind": "note", "title": "A note of my own"})
	var notes struct {
		Notes   []Brief
		Sources []string
	}
	robin.ok("GET", "/api/v1/notes", nil, &notes)
	if len(notes.Notes) != 3 || len(notes.Sources) != 1 || notes.Sources[0] != "handbook" {
		t.Errorf("notes: %d, sources %v", len(notes.Notes), notes.Sources)
	}
	robin.ok("GET", "/api/v1/notes?source=handbook", nil, &notes)
	if len(notes.Notes) != 2 || notes.Notes[0].ID == plain || notes.Notes[1].ID == plain {
		t.Errorf("notes of the source: %+v", notes.Notes)
	}
	jo.ok("GET", "/api/v1/notes", nil, &notes)
	if len(notes.Sources) != 0 {
		t.Errorf("jo is offered robin's source: %v", notes.Sources)
	}

	// Settings: the list, with the command that syncs it.
	var list struct {
		Sources []struct {
			Name, Space, Root, Command, Synced, Restrict string
			Notes, Gone                                  int
		}
	}
	robin.ok("GET", "/api/v1/docs", nil, &list)
	if len(list.Sources) != 1 || list.Sources[0].Name != "handbook" || list.Sources[0].Space != "robin" || list.Sources[0].Notes != 2 ||
		list.Sources[0].Command != "gtd docs sync -source handbook '/work/hand book'" || list.Sources[0].Synced == "" || list.Sources[0].Restrict != core.RestrictLocal {
		t.Errorf("sources: %+v", list.Sources)
	}

	// A sync without a restriction leaves the marks; one that says "open"
	// takes them off the source and its notes, and saying it again changes
	// nothing. Then local is put back for what follows.
	if code, body := call(tok.Token, "POST", "/api/v1/docs/handbook/sync", core.DocSync{}, &res); code != 200 || res != (core.DocResult{}) {
		t.Fatalf("a sync without a restriction: %d %s %+v", code, body, res)
	}
	if it, _ := v.Item("robin", "doc-usage"); it.Restrict != core.RestrictLocal {
		t.Errorf("a sync without a restriction lowered it: %q", it.Restrict)
	}
	if code, body := call(tok.Token, "POST", "/api/v1/docs/handbook/sync", core.DocSync{Open: true, Restrict: core.RestrictLocal}, nil); code != 400 {
		t.Errorf("open and local at once: %d %s", code, body)
	}
	if code, body := call(tok.Token, "POST", "/api/v1/docs/handbook/sync", core.DocSync{Open: true}, &res); code != 200 || res != (core.DocResult{Updated: 2}) {
		t.Fatalf("opening: %d %s %+v", code, body, res)
	}
	list.Sources = nil
	robin.ok("GET", "/api/v1/docs", nil, &list)
	a, _ := v.Item("robin", "doc-setup")
	b, _ := v.Item("robin", "doc-usage")
	if a.Restrict != "" || b.Restrict != "" || list.Sources[0].Restrict != "" {
		t.Errorf("after opening: %q %q, source %q", a.Restrict, b.Restrict, list.Sources[0].Restrict)
	}
	if code, body := call(tok.Token, "POST", "/api/v1/docs/handbook/sync", core.DocSync{Open: true}, &res); code != 200 || res != (core.DocResult{}) {
		t.Fatalf("opening again: %d %s %+v", code, body, res)
	}
	call(tok.Token, "POST", "/api/v1/docs/handbook/sync", core.DocSync{Restrict: core.RestrictLocal}, &res)

	// A file that is gone: its note is kept, archived, and the user's to change.
	if code, body := call(tok.Token, "POST", "/api/v1/docs/handbook/sync", core.DocSync{Gone: []string{"usage.md"}}, &res); code != 200 || res != (core.DocResult{Gone: 1}) {
		t.Fatalf("a file gone: %d %s", code, body)
	}
	robin.ok("GET", "/api/v1/items/doc-usage", nil, &iv)
	if iv.State != core.StArchived || iv.Tracked.Gone == "" {
		t.Errorf("the note of the file that is gone: %s %+v", iv.State, iv.Tracked)
	}
	if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": "doc-usage", "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "body", "new": "mine now"}}}}}, nil); code != 200 {
		t.Errorf("editing it: %d %s", code, body)
	}

	// A deactivated user's token is refused.
	if err := s.st.UpdateUser("robin", func(u *core.User) error { u.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, body := call(tok.Token, "GET", "/api/v1/docs/handbook", nil, nil); code != 401 {
		t.Errorf("the token of a deactivated user: %d %s", code, body)
	}
	s.st.UpdateUser("robin", func(u *core.User) error { u.Disabled = false; return nil })

	// Removing the source: with the token too. The note stays.
	var removed map[string]int
	if code, body := call(tok.Token, "DELETE", "/api/v1/docs/handbook", nil, &removed); code != 200 || removed["notes"] != 1 {
		t.Fatalf("removing: %d %s", code, body)
	}
	robin = s.login("robin")
	robin.ok("GET", "/api/v1/docs", nil, &list)
	if len(list.Sources) != 0 {
		t.Errorf("sources after removing: %+v", list.Sources)
	}
	if it, _ := v.Item("robin", "doc-setup"); it.Follows() || it.State != core.StUnsorted {
		t.Errorf("the note after its source was removed: %s %+v", it.State, it.Tracked)
	}
	if code, _ := call(tok.Token, "DELETE", "/api/v1/docs/handbook", nil, nil); code != 404 {
		t.Errorf("removing it twice: %d", code)
	}
}
