package web

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
)

// TestHandOver: an action handed to a linked server stays here, waiting,
// and is a capture over there. Comments go both ways and what became of the
// copy comes back, each once, and neither changes the item it arrives on.
// Only "home" can reach "work".
func TestHandOver(t *testing.T) {
	home, work := newSite(t), newSite(t)
	home.srv.BoxKey, work.srv.BoxKey = newBoxKey(), newBoxKey()
	h, w := home.login("robin"), work.login("robin")
	var wl struct{ Links []struct{ Token string } }
	w.ok("POST", "/api/v1/me/links", map[string]string{"name": "home"}, &wl)
	h.ok("POST", "/api/v1/me/links", map[string]string{"name": "work", "ssh": work.url, "token": wl.Links[0].Token}, nil)

	sync := func(want int) {
		t.Helper()
		if n, err := home.srv.SyncLinks(t.Context()); err != nil || n != want {
			t.Fatalf("sync moved %d (%v), want %d", n, err, want)
		}
	}
	type inboxRes struct {
		Captures      []Brief
		Notifications []struct {
			Type, Item, From, Title string
			Seq                     uint64
		}
	}
	inbox := func(c *client) inboxRes {
		t.Helper()
		var in inboxRes
		c.ok("GET", "/api/v1/inbox", nil, &in)
		return in
	}
	item := func(c *client, id string) ItemView {
		t.Helper()
		iv := ItemView{Item: &core.Item{}}
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv
	}
	// thread renders an item's comments as "from|outcome|body".
	thread := func(c *client, id string) []string {
		t.Helper()
		var list []struct{ From, Outcome, Body string }
		c.ok("GET", "/api/v1/items/"+id+"/comments", nil, &list)
		out := []string{}
		for _, x := range list {
			out = append(out, x.From+"|"+x.Outcome+"|"+x.Body)
		}
		return out
	}
	notes := func(c *client) []string {
		out := []string{}
		for _, n := range inbox(c).Notifications {
			out = append(out, n.Type+":"+n.From)
		}
		return out
	}
	comment := func(c *client, space, id, text string) {
		t.Helper()
		c.ok("POST", "/api/v1/ops", map[string]any{"space": space, "ops": []map[string]any{{"type": "comment", "item": id, "payload": map[string]any{"body": text}}}}, nil)
	}
	move := func(c *client, id, state string) {
		t.Helper()
		iv := item(c, id)
		c.ok("POST", "/api/v1/ops", map[string]any{"space": iv.Space, "ops": []map[string]any{{"type": "transition", "item": id, "base_rev": iv.Rev,
			"changes": []map[string]any{{"field": "state", "new": state}}}}}, nil)
	}
	type stepRes struct {
		Session string
		Step    struct {
			Key     string
			Options []struct{ Value, Label, Text string }
		}
		Done bool
	}
	// clarify answers Clarify's questions for a capture, one choice (and its
	// values) per step.
	clarify := func(c *client, id string, answers ...map[string]any) stepRes {
		t.Helper()
		var st stepRes
		c.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{"item": id}, &st)
		session := st.Session
		for _, a := range answers {
			st = stepRes{}
			c.ok("POST", "/api/v1/wizard/clarify/"+session+"/step", a, &st)
			st.Session = session
		}
		return st
	}

	// ---- home → work, from Clarify: "Who?" offers the linked server ----
	var cap struct{ ID string }
	h.ok("POST", "/api/v1/capture", map[string]any{"text": "lease for the office"}, &cap)
	lease := cap.ID
	st := clarify(h, lease,
		map[string]any{"choice": "action", "values": map[string]string{"title": "lease for the office"}},
		map[string]any{"choice": "continue", "values": map[string]string{"action": "Renew the lease for the office"}},
		map[string]any{"choice": "no"})
	if st.Step.Key != "who" || !slices.ContainsFunc(st.Step.Options, func(o struct{ Value, Label, Text string }) bool {
		return o.Value == "link:work" && o.Label == "clarify.opt.hand_over" && o.Text == "work"
	}) {
		t.Fatalf("Who? does not offer the linked server: %+v", st.Step)
	}
	var done stepRes
	h.ok("POST", "/api/v1/wizard/clarify/"+st.Session+"/step", map[string]any{"choice": "link:work"}, &done)
	h.ok("POST", "/api/v1/wizard/clarify/"+st.Session+"/step", map[string]any{"choice": "continue"}, &done)
	if !done.Done {
		t.Fatalf("Clarify did not finish: %+v", done)
	}
	if iv := item(h, lease); iv.Kind != core.KindAction || iv.State != core.StWaiting || iv.WaitingOn != "work" || iv.HandedTo != "work" || len(iv.HandTo) != 0 {
		t.Fatalf("the action on home: %s %s waiting_on=%q handed_to=%q hand_to=%v", iv.Kind, iv.State, iv.WaitingOn, iv.HandedTo, iv.HandTo)
	}
	sync(1)
	got := inbox(w).Captures
	if len(got) != 1 || got[0].Title != "Renew the lease for the office" || got[0].FromLink != "home" {
		t.Fatalf("work inbox: %+v", got)
	}
	copyID := got[0].ID
	if iv := item(w, copyID); iv.FromLink != "home" || iv.Source.Via != core.ViaHandover || iv.Source.Ref != "home:"+lease || len(iv.HandTo) != 0 {
		t.Errorf("the copy on work: from %q source %+v hand_to %v", iv.FromLink, iv.Source, iv.HandTo)
	}
	if iv := item(h, lease); iv.State != core.StWaiting {
		t.Errorf("after delivery the action on home is %s", iv.State)
	}
	// A hand-over that is delivered twice (the confirmation was lost) is one capture.
	home.st.PutUserState("robin", "outbox", []outEntry{{Link: "work", Item: lease, Hand: true}})
	sync(1)
	if got := inbox(w).Captures; len(got) != 1 {
		t.Fatalf("delivered twice: %d captures on work", len(got))
	}

	// ---- the thread, both ways, without echo ----
	comment(w, "robin", copyID, "Which lease, the one that ends in March?")
	sync(1)
	comment(h, "robin", lease, "Yes, that one.")
	sync(1)
	sync(0) // nothing comes back
	if got := thread(h, lease); !slices.Equal(got, []string{"work||Which lease, the one that ends in March?", "||Yes, that one."}) {
		t.Errorf("thread on home: %q", got)
	}
	if got := thread(w, copyID); !slices.Equal(got, []string{"||Which lease, the one that ends in March?", "home||Yes, that one."}) {
		t.Errorf("thread on work: %q", got)
	}
	if got := notes(h); !slices.Equal(got, []string{"link_comment:work"}) {
		t.Errorf("From others on home: %v", got)
	}
	if got := notes(w); !slices.Equal(got, []string{"link_comment:home"}) {
		t.Errorf("From others on work: %v", got)
	}
	// A note delivered twice is one comment.
	saved := work.srv.outNotes("robin")
	comment(w, "robin", copyID, "Asking the landlord.")
	saved = append(saved, work.srv.outNotes("robin")...)
	sync(1)
	work.st.PutUserState("robin", "outnotes", saved)
	sync(1)
	if got := thread(h, lease); len(got) != 3 || got[2] != "work||Asking the landlord." {
		t.Errorf("after a repeated note: %q", got)
	}

	// ---- the copy is organized there; only its outcome comes back ----
	clarify(w, copyID,
		map[string]any{"choice": "action", "values": map[string]string{"title": "Call the landlord about the lease"}},
		map[string]any{"choice": "continue", "values": map[string]string{"action": "Call the landlord about the lease"}},
		map[string]any{"choice": "no"}, map[string]any{"choice": "me"}, map[string]any{"choice": "continue"})
	if iv := item(w, copyID); iv.Kind != core.KindAction || iv.State != core.StNext || iv.FromLink != "home" {
		t.Fatalf("the copy after Clarify: %s %s from %q", iv.Kind, iv.State, iv.FromLink)
	}
	sync(0) // clarifying it is nobody else's business
	if iv := item(h, lease); iv.Title != "Renew the lease for the office" {
		t.Errorf("the title on home changed: %q", iv.Title)
	}
	move(w, copyID, core.StDone)
	sync(1)
	if got := thread(h, lease); len(got) != 4 || got[3] != "work|done|" {
		t.Errorf("after done: %q", got)
	}
	if iv := item(h, lease); iv.State != core.StWaiting || iv.WaitingOn != "work" {
		t.Errorf("done there changed the action here: %s %q", iv.State, iv.WaitingOn)
	}
	move(w, copyID, core.StNext)
	sync(1)
	// Handed back with a reason: one note, the reason in both threads, the copy dropped.
	if code, body := w.do("POST", "/api/v1/items/"+copyID+"/handback", map[string]string{"why": " "}, nil); code != 400 {
		t.Errorf("a hand-back without a reason: %d %s", code, body)
	}
	w.ok("POST", "/api/v1/items/"+copyID+"/handback", map[string]string{"why": "The landlord only talks to the tenant."}, nil)
	if n := len(work.srv.outNotes("robin")); n != 1 {
		t.Errorf("a hand-back queued %d notes, want 1", n)
	}
	sync(1)
	if got := thread(h, lease); len(got) != 6 || got[4] != "work|reopened|" || got[5] != "work|handed_back|The landlord only talks to the tenant." {
		t.Errorf("after the hand-back: %q", got)
	}
	if got := thread(w, copyID); got[len(got)-1] != "||The landlord only talks to the tenant." {
		t.Errorf("thread on work after the hand-back: %q", got)
	}
	if iv := item(w, copyID); iv.State != core.StDropped {
		t.Errorf("the copy after the hand-back: %s", iv.State)
	}
	if got := notes(h); !slices.Equal(got, []string{"link_comment:work", "link_comment:work", "link_done:work", "link_reopened:work", "handed_back:work"}) {
		t.Errorf("From others on home: %v", got)
	}
	if code, _ := w.do("POST", "/api/v1/items/"+copyID+"/handback", map[string]string{"why": "again"}, nil); code != 409 {
		t.Errorf("a second hand-back: %d", code)
	}
	sync(0)

	// ---- work → home: from the item's page; home collects it ----
	var res struct {
		Ops []core.Op
	}
	w.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create",
		"payload": map[string]any{"kind": "action", "title": "Sign the form", "body": "Page two needs a date."}}}}, &res)
	form := res.Ops[0].Item
	if iv := item(w, form); !slices.Equal(iv.HandTo, []string{"home"}) || iv.HandedTo != "" {
		t.Fatalf("an open action offers: hand_to %v handed_to %q", iv.HandTo, iv.HandedTo)
	}
	for name, c := range map[string]struct {
		id, link string
		code     int
	}{
		"an unknown link":             {form, "nowhere", 404},
		"a copy from a linked server": {copyID, "home", 400},
		"an unknown item":             {"nope", "home", 404},
	} {
		if code, body := w.do("POST", "/api/v1/items/"+c.id+"/handover", map[string]string{"link": c.link}, nil); code != c.code {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	w.ok("POST", "/api/v1/items/"+form+"/handover", map[string]string{"link": "home"}, nil)
	if code, _ := w.do("POST", "/api/v1/items/"+form+"/handover", map[string]string{"link": "home"}, nil); code != 409 {
		t.Errorf("handed over twice: %d", code)
	}
	if iv := item(w, form); iv.State != core.StWaiting || iv.WaitingOn != "home" || iv.HandedTo != "home" {
		t.Fatalf("the action on work: %s %q %q", iv.State, iv.WaitingOn, iv.HandedTo)
	}
	if got := inbox(h).Captures; len(got) != 0 {
		t.Fatalf("home has it before it connected: %+v", got)
	}
	sync(1)
	hc := inbox(h).Captures
	if len(hc) != 1 || hc[0].Title != "Sign the form" || hc[0].FromLink != "work" {
		t.Fatalf("home inbox: %+v", hc)
	}
	if iv := item(h, hc[0].ID); !strings.Contains(iv.Original, "Page two needs a date.") {
		t.Errorf("the text did not come along: %q", iv.Original)
	}
	move(h, hc[0].ID, core.StTrashed) // declined without a word
	sync(1)
	if got := thread(w, form); len(got) != 1 || got[0] != "home|dropped|" {
		t.Errorf("after home trashed it: %q", got)
	}

	// ---- what this version does not know, and what it may not touch ----
	other := item(h, lease)
	h.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create",
		"payload": map[string]any{"kind": "action", "title": "Private thing"}}}}, &res)
	private := res.Ops[0].Item
	now := work.st.Now()
	work.st.PutUserState("robin", "outnotes", []linkNote{
		{ID: "n1", Link: "home", Origin: lease, To: noteToOrigin, Kind: "reaction", Text: "+1", Queued: now},                 // a kind from the future
		{ID: "n2", Link: "home", Origin: lease, To: noteToOrigin, Kind: noteOutcome, Outcome: "exploded", Queued: now},       // an outcome from the future
		{ID: "n3", Link: "home", Origin: private, To: noteToOrigin, Kind: noteComment, Text: "not handed over", Queued: now}, // not handed to this link
		{ID: "n4", Link: "home", Origin: "nope", To: noteToCopy, Kind: noteComment, Text: "no such copy", Queued: now},
		{ID: "n5", Link: "home", Origin: lease, To: noteToOrigin, Kind: noteComment, Text: "Still there?", Queued: now},
	})
	w.ok("POST", "/api/v1/capture", map[string]any{"text": "an ordinary capture", "link": "home"}, nil)
	sync(4) // the capture, and n3, n4 (forgotten) and n5 (delivered)
	left := []string{}
	for _, n := range work.srv.outNotes("robin") {
		left = append(left, n.ID)
	}
	if !slices.Equal(left, []string{"n1", "n2"}) {
		t.Errorf("still queued on work: %v, want the two it could not read", left)
	}
	if got := thread(h, lease); len(got) != 7 || got[6] != "work||Still there?" {
		t.Errorf("thread on home: %q", got)
	}
	if got := thread(h, private); len(got) != 0 {
		t.Errorf("a note reached an item that was not handed over: %q", got)
	}
	if got := inbox(h).Captures; len(got) != 1 || got[0].Title != "an ordinary capture" {
		t.Errorf("home inbox: %+v", got)
	}
	if iv := item(h, lease); iv.Rev != other.Rev {
		t.Errorf("notes changed the item: rev %d → %d", other.Rev, iv.Rev)
	}
	sync(0) // the two unknown ones wait, and hold up nothing

	// A browser cannot pretend to be a linked server.
	h.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "via": "link", "item": private,
		"payload": map[string]any{"body": "forged", "from": "work", "outcome": "done"}}}}, nil)
	if got := thread(h, private); len(got) != 1 || got[0] != "||forged" {
		t.Errorf("a forged link comment: %q", got)
	}
	if code, body := h.do("POST", "/api/v1/capture", map[string]any{"text": "x", "source": map[string]string{"via": core.ViaHandover, "ref": "abc"}}, nil); code != 400 {
		t.Errorf("a forged hand-over: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/v1/outbox/notes", nil, nil); code != 403 {
		t.Errorf("the notes of a link, without its token: %d", code)
	}

	// A removed link takes its waiting notes along.
	comment(w, "robin", form, "Any news?")
	w.ok("DELETE", "/api/v1/me/links/home", nil, nil)
	if n := len(work.srv.outNotes("robin")); n != 0 {
		t.Errorf("%d notes wait for a link that is gone", n)
	}
	comment(w, "robin", form, "Hello?") // nowhere to send it: not queued
	if n := len(work.srv.outNotes("robin")); n != 0 {
		t.Errorf("%d notes queued for a link that is gone", n)
	}
}

// TestNotesAndAnOlderServer: a server that knows no notes refuses them. They
// stay queued here, and wait no longer than noteKeep.
func TestNotesAndAnOlderServer(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	asked := []string{}
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+strings.TrimPrefix(r.URL.Path, Prefix))
		if r.Method == "POST" {
			http.Error(w, `{"error":"this token may not do that"}`, http.StatusForbidden)
			return
		}
		http.NotFound(w, r)
	}))
	defer old.Close()
	s.st.PutUserState("robin", "links", []Link{{Name: "work"}})
	s.srv.queueNote("robin", "work", linkNote{ID: "c-1", Origin: "x", To: noteToCopy, Kind: noteComment, Text: "any news?"})
	s.srv.queueNote("robin", "work", linkNote{ID: "c-1", Origin: "x", To: noteToCopy, Kind: noteComment, Text: "any news?"}) // once
	s.srv.queueNote("robin", "nowhere", linkNote{ID: "c-2", Origin: "x", To: noteToCopy, Kind: noteComment, Text: "lost"})
	v, _ := s.st.View("robin")
	c := &linkConn{link: &Link{Name: "work", Token: "gtd_x"}, base: old.URL + Prefix, http: old.Client()}
	if n := s.srv.syncNotes(c, v, "robin", "work"); n != 0 {
		t.Errorf("moved %d notes to a server that takes none", n)
	}
	if want := []string{"POST /api/v1/outbox/notes", "GET /api/v1/outbox/notes"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	if got := s.srv.outNotes("robin"); len(got) != 1 || got[0].ID != "c-1" {
		t.Fatalf("queued: %+v", got)
	}
	now = now.Add(noteKeep + time.Minute)
	if got := s.srv.outNotes("robin"); len(got) != 0 {
		t.Errorf("after %v it still waits: %+v", noteKeep, got)
	}
}
