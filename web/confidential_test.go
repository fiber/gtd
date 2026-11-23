package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// TestConfidentialNotes: a confidential note shows its text only in a web
// session unlocked with the PIN, and never to lists, search, AI, MCP or the
// op listing.
func TestConfidentialNotes(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin, other := s.login("robin"), s.login("robin") // two browsers of the same user
	patch := func(c *client, id string, field string, value any) (int, string) {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return c.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": iv.Rev,
			"changes": []map[string]any{{"field": field, "new": value}}}}}, nil)
	}
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Tax matters", "body": "My tax number is 12/345/67890."})
	sha := upload(t, robin, note, "letter.txt", "the letter")
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": note, "payload": map[string]string{"body": "see the letter of March"}}}}, nil)

	// Without a PIN nothing can be marked: nobody could open it again.
	if code, body := patch(robin, note, "confidential", true); code != 400 || !strings.Contains(body, "note.pin_unset") {
		t.Fatalf("marking without a PIN: %d %s", code, body)
	}
	for _, bad := range []map[string]string{{"password": "wrong", "pin": "1234"}, {"password": password, "pin": "12"}, {"password": password, "pin": "12ab"}} {
		if code, _ := robin.do("PUT", "/api/v1/me/pin", bad, nil); code != 400 {
			t.Errorf("setting the PIN with %v: %d", bad, code)
		}
	}
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	if code, body := patch(robin, note, "confidential", true); code != 200 {
		t.Fatalf("marking: %d %s", code, body)
	}
	if code, body := patch(robin, robin.create("robin", map[string]any{"kind": "action", "title": "An action"}), "confidential", true); code == 200 {
		t.Errorf("an action was marked confidential: %s", body)
	}

	page := func(c *client) ItemView {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+note, nil, &iv)
		return iv
	}
	// Locked: the page has the title and nothing else.
	iv := page(robin)
	if !iv.Locked || iv.Title != "Tax matters" || iv.Body != "" || iv.BodyHTML != "" || iv.BodyEdit != "" || len(iv.Attachments) != 0 {
		t.Errorf("the locked page: %+v", iv)
	}
	if code, body := robin.do("GET", "/api/v1/items/"+note+"/comments", nil, nil); code != 200 || strings.Contains(body, "letter of March") {
		t.Errorf("the locked thread: %d %s", code, body)
	}
	if code, _ := robin.do("GET", "/api/v1/att/"+sha, nil, nil); code != 404 {
		t.Errorf("the locked attachment: %d", code)
	}
	for _, path := range []string{"/api/v1/notes", "/api/v1/notes?q=tax", "/api/v1/search?q=tax", "/api/v1/ops?n=50"} {
		if code, body := robin.do("GET", path, nil, nil); code != 200 || strings.Contains(body, "345") || strings.Contains(body, "tax number") {
			t.Errorf("%s leaks the text: %d %s", path, code, body)
		}
	}
	// Found by its title, not by its text.
	if _, body := robin.do("GET", "/api/v1/search?q=matters", nil, nil); !strings.Contains(body, note) {
		t.Errorf("not found by its title: %s", body)
	}
	if _, body := robin.do("GET", "/api/v1/search?q=number", nil, nil); strings.Contains(body, note) {
		t.Errorf("found by a word of its text: %s", body)
	}
	// Behind the lock nothing can be rewritten, and the mark cannot be taken off.
	for field, value := range map[string]any{"body": "replaced", "confidential": false, "title": "x"} {
		if code, body := patch(robin, note, field, value); code != 403 || !strings.Contains(body, "note.locked") {
			t.Errorf("patching %s behind the lock: %d %s", field, code, body)
		}
	}
	if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "detach", "item": note, "payload": map[string]string{"sha256": sha}}}}, nil); code != 403 {
		t.Errorf("detaching behind the lock: %d %s", code, body)
	}
	// No model, no assistant.
	s.srv.AI = &model{answer: "[]"}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	if code, body := robin.do("POST", "/api/v1/items/"+note+"/tasklines", map[string]any{}, nil); code != 403 || !strings.Contains(body, "note.confidential_ai") {
		t.Errorf("task lines of a confidential note: %d %s", code, body)
	}
	m := s.mcp("robin", store.ScopeMCP)
	out := m.ok("get_item", map[string]any{"id": note})
	if out["title"] != "Tax matters" || strings.Contains(out["text"].(string), "345") || len(out["thread"].([]any)) != 0 {
		t.Errorf("MCP get_item: %v", out)
	}
	if got := m.ok("list_notes", map[string]any{}); strings.Contains(titles(got, "notes"), "345") || !strings.Contains(titles(got, "notes"), "Tax matters") {
		t.Errorf("MCP list_notes: %v", got)
	}

	// The PIN opens it, in that browser only, for a few minutes.
	if code, body := robin.do("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "0000"}, nil); code != 400 || !strings.Contains(body, "note.pin_wrong") {
		t.Errorf("a wrong PIN: %d %s", code, body)
	}
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)
	iv = page(robin)
	if iv.Locked || !strings.Contains(iv.Body, "12/345/67890") || len(iv.Attachments) != 1 || !iv.Confidential {
		t.Errorf("the open page: locked %v, body %q", iv.Locked, iv.Body)
	}
	if code, _ := robin.do("GET", "/api/v1/att/"+sha, nil, nil); code != 200 {
		t.Errorf("the open attachment: %d", code)
	}
	// Unlocked, the search looks into the text too; another browser, and an
	// assistant, still find it by title only. No excerpt is shown either way.
	if _, body := robin.do("GET", "/api/v1/search?q=number", nil, nil); !strings.Contains(body, note) || strings.Contains(body, "345") || strings.Contains(body, `"locked":true`) {
		t.Errorf("searching the text while unlocked: %s", body)
	}
	if _, body := robin.do("GET", "/api/v1/notes?q=number", nil, nil); !strings.Contains(body, note) || strings.Contains(body, "345") {
		t.Errorf("the notes list by a word of the text while unlocked: %s", body)
	}
	if _, body := other.do("GET", "/api/v1/search?q=number", nil, nil); strings.Contains(body, note) || !strings.Contains(body, `"locked":true`) {
		t.Errorf("another browser searching the text: %s", body)
	}
	if _, text, _, _ := m.call("search", map[string]any{"query": "number"}); strings.Contains(text, note) {
		t.Errorf("an assistant found a confidential note by its text: %s", text)
	}
	if _, body := robin.do("GET", "/api/v1/items/"+note+"/comments", nil, nil); !strings.Contains(body, "letter of March") {
		t.Errorf("the open thread: %s", body)
	}
	iv = page(other)
	if !iv.Locked {
		t.Error("another browser of the same user is open too")
	}
	if code, body := patch(robin, note, "body", "My tax number is 12/345/67890. Checked."); code != 200 {
		t.Errorf("editing while open: %d %s", code, body)
	}
	// Lists stay closed even then: the text is read on the note's page.
	if _, body := robin.do("GET", "/api/v1/notes", nil, nil); strings.Contains(body, "345") {
		t.Errorf("the list shows the text of an open note: %s", body)
	}
	now = now.Add(notesOpenFor + time.Second)
	iv = page(robin)
	if !iv.Locked {
		t.Error("still open after the time ran out")
	}
	// Opened again, the mark can be taken off: then it is a note like any other.
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)
	robin.ok("POST", "/api/v1/me/notes/lock", nil, nil)
	iv = page(robin)
	if !iv.Locked {
		t.Error("locking at once did not lock")
	}
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)
	if code, body := patch(robin, note, "confidential", false); code != 200 {
		t.Fatalf("taking the mark off: %d %s", code, body)
	}
	if _, body := other.do("GET", "/api/v1/search?q=number", nil, nil); !strings.Contains(body, note) {
		t.Errorf("after the mark is off, the text is searched again: %s", body)
	}

	// Too many wrong PINs lock the PIN for a minute, not the account.
	for i := 0; i < maxFailures; i++ {
		robin.do("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "0000"}, nil)
	}
	if code, body := robin.do("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil); code != http.StatusTooManyRequests || !strings.Contains(body, "note.pin_locked") {
		t.Errorf("after too many wrong PINs: %d %s", code, body)
	}
	if code, _ := s.anon().do("POST", "/api/v1/login", map[string]string{"user": "robin", "password": password}, nil); code != 200 {
		t.Errorf("the account is locked by wrong PINs: %d", code)
	}
	// A token never opens anything.
	plain, _, err := s.st.AddToken("robin", "phone", "", []string{store.ScopeCapture})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", s.url+"/api/v1/me/notes/unlock", strings.NewReader(`{"pin":"4711"}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	req.Header.Set("Content-Type", "application/json")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("a token unlocking: %v %v", err, res.StatusCode)
	}
	_ = core.KindNote
}
