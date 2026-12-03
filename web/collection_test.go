package web

import (
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// TestDocumentCollection: a shared space made now is a collection of
// documents. It holds notes only; one member edits a note at a time; a
// note marked for the Inbox page is on every member's; and Clarify offers
// the space for a note and for nothing else.
func TestDocumentCollection(t *testing.T) {
	s := newSite(t)
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	robin.ok("POST", "/api/v1/admin/unlock", map[string]string{"password": password}, nil)
	robin.ok("POST", "/api/v1/admin/spaces", map[string]any{"id": "handbook", "name": "Handbook", "members": []string{"robin", "dana"}}, nil)
	var me struct{ Spaces []core.Space }
	robin.ok("GET", "/api/v1/me", nil, &me)
	found := false
	for _, sp := range me.Spaces {
		found = found || sp.ID == "handbook" && sp.Docs
	}
	if !found {
		t.Fatalf("the new space is no collection of documents: %+v", me.Spaces)
	}

	// Notes only: by creating, by a change of kind, by a move.
	doc := robin.create("handbook", map[string]any{"kind": "note", "state": "filed", "title": "On call", "body": "* [ ] check the pager\n\nWho to wake."})
	for _, kind := range []string{"action", "project", "area", "capture"} {
		if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "handbook", "ops": []map[string]any{{"type": "create", "payload": map[string]any{"kind": kind, "title": "x"}}}}, nil); code != 400 || !strings.Contains(body, "notes only") {
			t.Errorf("a %s in the collection: %d %s", kind, code, body)
		}
	}
	act := robin.create("robin", map[string]any{"kind": "action", "title": "Call Kim"})
	if code, body := robin.do("POST", "/api/v1/items/"+act+"/move", map[string]any{"space": "handbook", "confirm": true}, nil); code != 400 || !strings.Contains(body, "notes only") {
		t.Errorf("an action moved into the collection: %d %s", code, body)
	}
	mine := robin.create("robin", map[string]any{"kind": "note", "title": "Runbook", "body": "steps"})
	robin.ok("POST", "/api/v1/items/"+mine+"/move", map[string]any{"space": "handbook", "confirm": true}, nil)
	var iv ItemView
	dana.ok("GET", "/api/v1/items/"+mine, nil, &iv)
	if iv.Space != "handbook" || !iv.Shared || !iv.Docs {
		t.Errorf("the moved note for dana: space %q shared %v", iv.Space, iv.Shared)
	}
	if code, _ := jo.do("GET", "/api/v1/items/"+doc, nil, nil); code == 200 {
		t.Error("jo, no member, reads the document")
	}
	// The space of the earlier kind still takes what it took.
	robin.create("net", map[string]any{"kind": "action", "title": "Old kind"})

	// One editor at a time.
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	var h struct {
		Mine   bool
		HeldBy *Holder `json:"held_by"`
		Renew  int
	}
	robin.ok("POST", "/api/v1/items/"+doc+"/hold", nil, &h)
	if !h.Mine || h.Renew <= 0 || h.Renew >= int(store.HoldFor.Seconds()) {
		t.Fatalf("robin's hold: %+v", h)
	}
	h.Mine = true
	dana.ok("POST", "/api/v1/items/"+doc+"/hold", nil, &h)
	if h.Mine || h.HeldBy == nil || h.HeldBy.Name != "Robin" {
		t.Fatalf("dana got it while robin edits: %+v", h)
	}
	dana.ok("GET", "/api/v1/items/"+doc, nil, &iv)
	if iv.Tasks != 0 {
		t.Errorf("task lines of a shared document are offered for processing: %d", iv.Tasks)
	}
	if iv.HeldBy == nil || iv.HeldBy.ID != "robin" {
		t.Errorf("the page does not say who edits: %+v", iv.HeldBy)
	}
	if code, body := dana.patchBody("handbook", doc, "dana's text"); code != 423 || !strings.Contains(body, "note.held_by_other") {
		t.Errorf("dana changed what robin edits: %d %s", code, body)
	}
	if code, body := dana.do("POST", "/api/v1/items/"+doc+"/move", map[string]any{"space": "dana", "confirm": true}, nil); code != 423 {
		t.Errorf("dana moved what robin edits: %d %s", code, body)
	}
	dana.ok("POST", "/api/v1/ops", map[string]any{"space": "handbook", "ops": []map[string]any{{"type": "comment", "item": doc, "payload": map[string]any{"body": "see [[" + mine + "]]"}}}}, nil)
	if code, body := robin.patchBody("handbook", doc, "* [ ] check the pager\n\nWho to wake, v2."); code != 200 {
		t.Errorf("robin saves: %d %s", code, body)
	}
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+doc, nil, &iv)
	if iv.HeldBy != nil {
		t.Errorf("robin is told that somebody else edits: %+v", iv.HeldBy)
	}
	// Renewed, it lasts; not renewed, it ends by itself.
	now = now.Add(store.HoldFor - time.Second)
	robin.ok("POST", "/api/v1/items/"+doc+"/hold", nil, &h)
	now = now.Add(store.HoldFor - time.Second)
	dana.ok("POST", "/api/v1/items/"+doc+"/hold", nil, &h)
	if h.Mine {
		t.Error("a renewed hold ended")
	}
	now = now.Add(2 * time.Second)
	dana.ok("POST", "/api/v1/items/"+doc+"/hold", nil, &h)
	if !h.Mine {
		t.Errorf("a hold that was not renewed still holds: %+v", h)
	}
	// Done: the next one can.
	dana.ok("DELETE", "/api/v1/items/"+doc+"/hold", nil, nil)
	robin.ok("POST", "/api/v1/items/"+doc+"/hold", nil, &h)
	if !h.Mine {
		t.Errorf("after dana was done: %+v", h)
	}
	robin.ok("DELETE", "/api/v1/items/"+doc+"/hold", nil, nil)
	// What is one's own needs no hold.
	own := robin.create("robin", map[string]any{"kind": "note", "title": "Private"})
	robin.ok("POST", "/api/v1/items/"+own+"/hold", nil, &h)
	if !h.Mine {
		t.Errorf("one's own note: %+v", h)
	}

	// The thread's link is rendered.
	var comments []struct {
		BodyHTML string `json:"body_html"`
	}
	robin.ok("GET", "/api/v1/items/"+doc+"/comments", nil, &comments)
	if len(comments) != 1 || !strings.Contains(comments[0].BodyHTML, "Runbook") || !strings.Contains(comments[0].BodyHTML, "i/"+mine) {
		t.Errorf("the link in the thread: %+v", comments)
	}

	// On the Inbox page of every member.
	inbox := func(c *client) []map[string]string {
		t.Helper()
		var in struct {
			SharedNotes []map[string]string `json:"shared_notes"`
		}
		c.ok("GET", "/api/v1/inbox", nil, &in)
		return in.SharedNotes
	}
	if n := inbox(dana); len(n) != 0 {
		t.Fatalf("a note nobody marked: %v", n)
	}
	robin.ok("POST", "/api/v1/items/"+doc+"/on-inbox", map[string]bool{"on": true}, nil)
	for name, c := range map[string]*client{"robin": robin, "dana": dana} {
		n := inbox(c)
		if len(n) != 1 || n[0]["id"] != doc || n[0]["space_name"] != "Handbook" || !strings.Contains(n[0]["body_html"], `type="checkbox"`) {
			t.Errorf("%s's inbox: %v", name, n)
		}
	}
	if n := inbox(jo); len(n) != 0 {
		t.Errorf("jo, no member, sees it: %v", n)
	}
	dana.ok("GET", "/api/v1/items/"+doc, nil, &iv)
	if !iv.OnInbox {
		t.Error("the page does not say it is on the inbox")
	}
	// It is beside a member's own note, not in its place.
	dana.ok("POST", "/api/v1/items/"+dana.create("dana", map[string]any{"kind": "note", "title": "Mine"})+"/on-inbox", map[string]bool{"on": true}, nil)
	if n := inbox(dana); len(n) != 1 {
		t.Errorf("dana's own note pushed the shared one off: %v", n)
	}
	// Any member takes it off; moved out of the space it loses the mark.
	dana.ok("POST", "/api/v1/items/"+doc+"/on-inbox", map[string]bool{"on": false}, nil)
	if n := inbox(robin); len(n) != 0 {
		t.Errorf("taken off by dana: %v", n)
	}
	robin.ok("POST", "/api/v1/items/"+doc+"/on-inbox", map[string]bool{"on": true}, nil)
	robin.ok("POST", "/api/v1/items/"+doc+"/move", map[string]any{"space": "robin", "confirm": true}, nil)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+doc, nil, &iv)
	if iv.InboxAll || iv.Shared {
		t.Errorf("moved to robin's own: inbox_all %v shared %v", iv.InboxAll, iv.Shared)
	}
	if code, _ := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": doc, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "inbox_all", "new": true}}}}}, nil); code != 400 {
		t.Errorf("inbox_all on a note of one's own space: %d", code)
	}
}
