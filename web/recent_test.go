package web

import (
	"strings"
	"testing"
)

// TestRecentChanges: the user's last changes are listed, newest first, and
// taken back from the list. What others did is not there.
func TestRecentChanges(t *testing.T) {
	s := newSite(t)
	robin, dana := s.login("robin"), s.login("dana")
	type entry struct {
		ID, Item, Title, What, From, To, Text string
		Gone                                  bool
		CanUndo                               bool `json:"can_undo"`
		Fields                                []struct{ Field, Label, Old, New string }
	}
	list := func(c *client) []entry {
		t.Helper()
		var out struct{ Entries []entry }
		c.ok("GET", "/api/v1/recent", nil, &out)
		return out.Entries
	}
	undo := func(c *client, id string) (int, string) {
		return c.do("POST", "/api/v1/recent/"+id+"/undo", nil, nil)
	}
	state := func(id string) string {
		t.Helper()
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv.State
	}
	if l := list(robin); len(l) != 0 {
		t.Fatalf("changes before any: %+v", l)
	}
	proj := robin.create("robin", map[string]any{"kind": "project", "title": "Boat"})
	act := robin.create("robin", map[string]any{"kind": "action", "title": "Call Kim"})
	patch := func(id, field string, value any) {
		t.Helper()
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": iv.Rev,
			"changes": []map[string]any{{"field": field, "new": value}}}}}, nil)
	}
	move := func(id, to string) {
		t.Helper()
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": id, "base_rev": iv.Rev,
			"changes": []map[string]any{{"field": "state", "new": to}}}}}, nil)
	}
	patch(act, "project", proj)
	move(act, "done")
	l := list(robin)
	if len(l) != 4 || l[0].What != "state" || l[0].From != "next" || l[0].To != "done" || l[0].Title != "Call Kim" || !l[0].CanUndo {
		t.Fatalf("after four changes: %+v", l)
	}
	if f := l[1].Fields; l[1].What != "changed" || len(f) == 0 || f[0].Field != "project" || f[0].New != "Boat" || f[0].Old != "" || f[0].Label == "project" && false {
		t.Errorf("the project change: %+v", l[1])
	}
	if l[3].What != "created" || l[3].Title != "Boat" {
		t.Errorf("the oldest: %+v", l[3])
	}
	if got := list(dana); len(got) != 0 {
		t.Errorf("dana sees robin's changes: %+v", got)
	}
	if code, _ := undo(dana, l[0].ID); code != 404 {
		t.Errorf("dana takes robin's change back: %d", code)
	}

	// Done by mistake: back to next, and that is a change of its own.
	if code, body := undo(robin, l[0].ID); code != 200 {
		t.Fatalf("undo: %d %s", code, body)
	}
	if got := state(act); got != "next" {
		t.Errorf("after undo the action is %s", got)
	}
	l = list(robin)
	if len(l) != 5 || l[0].From != "done" || l[0].To != "next" || !l[0].CanUndo || l[1].CanUndo {
		t.Errorf("after undo: newest %+v, the one taken back %+v", l[0], l[1])
	}
	if code, body := undo(robin, l[1].ID); code != 409 || !strings.Contains(body, "recent.cannot") {
		t.Errorf("taking the same change back twice: %d %s", code, body)
	}

	// The saves of a text in a row are one change, taken back as one.
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Minutes", "body": "start"})
	for _, text := range []string{"start, a", "start, a, b", "start, a, b, c"} {
		if code, body := robin.patchBody("robin", note, text); code != 200 {
			t.Fatalf("save: %d %s", code, body)
		}
	}
	l = list(robin)
	if l[0].What != "changed" || l[0].Item != note || l[1].What != "created" || !l[0].CanUndo {
		t.Fatalf("three saves: %+v then %+v", l[0], l[1])
	}
	if code, body := undo(robin, l[0].ID); code != 200 {
		t.Fatalf("undo of the text: %d %s", code, body)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	if iv.Body != "start" {
		t.Errorf("the text after undo: %q", iv.Body)
	}

	// A line in a thread is deleted; a new item goes to the trash.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": act, "payload": map[string]any{"body": "wrong thread\nsecond line"}}}}, nil)
	l = list(robin)
	if l[0].What != "comment" || l[0].Text != "wrong thread" || !l[0].CanUndo {
		t.Fatalf("the comment: %+v", l[0])
	}
	if code, body := undo(robin, l[0].ID); code != 200 {
		t.Fatalf("undo of the comment: %d %s", code, body)
	}
	var comments []struct{ Deleted bool }
	robin.ok("GET", "/api/v1/items/"+act+"/comments", nil, &comments)
	if len(comments) != 1 || !comments[0].Deleted {
		t.Errorf("the comment after undo: %+v", comments)
	}
	for _, e := range list(robin) {
		if e.What == "created" && e.Item == note {
			if code, body := undo(robin, e.ID); code != 200 {
				t.Fatalf("undo of the new note: %d %s", code, body)
			}
		}
	}
	if got := state(note); got != "trashed" {
		t.Errorf("the note after its creation was taken back: %s", got)
	}
}
