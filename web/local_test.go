package web

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/wizard"
)

// TestGiveToUser: an action is given to another user of the server without
// any shared space. It waits here; they get a copy; the thread goes both
// ways; done and handed back come back. Neither sees the other's item.
func TestGiveToUser(t *testing.T) {
	s := newSite(t)
	robin, jo, dana := s.login("robin"), s.login("jo"), s.login("dana")
	get := func(c *client, id string) ItemView {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv
	}
	thread := func(c *client, id string) []string {
		var list []struct{ From, Outcome, Body string }
		c.ok("GET", "/api/v1/items/"+id+"/comments", nil, &list)
		var out []string
		for _, x := range list {
			out = append(out, x.From+"|"+x.Outcome+"|"+x.Body)
		}
		return out
	}
	say := func(c *client, space, id, text string) {
		t.Helper()
		c.ok("POST", "/api/v1/ops", map[string]any{"space": space, "ops": []map[string]any{{"type": "comment", "item": id, "payload": map[string]any{"body": text}}}}, nil)
	}
	inbox := func(c *client) []Brief {
		var out struct{ Captures []Brief }
		c.ok("GET", "/api/v1/inbox", nil, &out)
		return out.Captures
	}
	var me struct{ Users []string }
	robin.ok("GET", "/api/v1/me", nil, &me)
	if !slices.Equal(me.Users, []string{"Dana", "Jo"}) {
		t.Errorf("who robin can give things to: %v", me.Users)
	}

	a := robin.create("robin", map[string]any{"kind": "action", "title": "Fix the firewall bug", "body": "It drops fragments.\nSeen on fw3."})
	sha := upload(t, robin, a, "trace.txt", "packet trace")
	var out map[string]string
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "jo"}, &out)
	if iv := get(robin, a); out["given_to"] != "Jo" || iv.State != core.StWaiting || iv.WaitingOn != "Jo" || iv.HandedTo != "@jo" || iv.Owner != "robin" || iv.Space != "robin" {
		t.Fatalf("robin's action: %v, %s waiting_on=%q handed_to=%q", out, iv.State, iv.WaitingOn, iv.HandedTo)
	}
	got := inbox(jo)
	if len(got) != 1 || got[0].Title != "Fix the firewall bug" || got[0].FromLink != "@robin" {
		t.Fatalf("jo's inbox: %+v", got)
	}
	cp := got[0].ID
	if iv := get(jo, cp); !strings.Contains(iv.Body, "It drops fragments.") || iv.Space != "jo" || !iv.HandBack || len(iv.Attachments) != 1 || iv.Attachments[0].SHA256 != sha {
		t.Errorf("jo's copy: body %q space %s hand_back %v attachments %+v", iv.Body, iv.Space, iv.HandBack, iv.Attachments)
	}
	if res, _ := jo.raw("/api/v1/att/" + sha); res.StatusCode != 200 {
		t.Errorf("jo reads the attachment: %d", res.StatusCode)
	}
	// Each sees their own copy only.
	if code, _ := jo.do("GET", "/api/v1/items/"+a, nil, nil); code != 404 {
		t.Errorf("jo reads robin's action: %d", code)
	}
	if code, _ := robin.do("GET", "/api/v1/items/"+cp, nil, nil); code != 404 {
		t.Errorf("robin reads jo's copy: %d", code)
	}
	if code, body := robin.do("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "Dana"}, nil); code != 409 {
		t.Errorf("given twice: %d %s", code, body)
	}

	// Questions and answers in the thread.
	say(jo, "jo", cp, "Which firmware is fw3 on?")
	say(robin, "robin", a, "7.2, since Tuesday.")
	if got := thread(robin, a); !slices.Equal(got, []string{"@jo||Which firmware is fw3 on?", "||7.2, since Tuesday."}) {
		t.Errorf("robin's thread: %q", got)
	}
	if got := thread(jo, cp); !slices.Equal(got, []string{"||Which firmware is fw3 on?", "@robin||7.2, since Tuesday."}) {
		t.Errorf("jo's thread: %q", got)
	}

	// Jo makes it an action of theirs and finishes it: robin is told.
	jo.ok("POST", "/api/v1/ops", map[string]any{"space": "jo", "ops": []map[string]any{{"type": "transition", "item": cp, "base_rev": get(jo, cp).Rev,
		"changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}}}}, nil)
	jo.ok("POST", "/api/v1/ops", map[string]any{"space": "jo", "ops": []map[string]any{{"type": "transition", "item": cp, "base_rev": get(jo, cp).Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	if got := thread(robin, a); len(got) != 3 || got[2] != "@jo|done|" {
		t.Errorf("after jo is done: %q", got)
	}
	if iv := get(robin, a); iv.State != core.StWaiting {
		t.Errorf("robin's action is %s: closing it stays robin's step", iv.State)
	}

	// Handed back with a reason.
	b := robin.create("robin", map[string]any{"kind": "action", "title": "Order the spare fan"})
	robin.ok("POST", "/api/v1/items/"+b+"/delegate", map[string]string{"to": "Dana"}, &out)
	back := inbox(dana)[0].ID
	dana.ok("POST", "/api/v1/items/"+back+"/handback", map[string]string{"why": "Not mine: purchasing does that."}, nil)
	if got := thread(robin, b); len(got) != 1 || got[0] != "@dana|handed_back|Not mine: purchasing does that." {
		t.Errorf("handed back: %q", got)
	}
	if n := len(inbox(dana)); n != 0 {
		t.Errorf("dana's inbox after handing back: %d", n)
	}

	// In a shared space a member still becomes the owner; a name that is no
	// user is still just a name.
	n := robin.create("net", map[string]any{"kind": "action", "title": "Patch the switch", "owner": "robin"})
	robin.ok("POST", "/api/v1/items/"+n+"/delegate", map[string]string{"to": "dana"}, &out)
	if get(robin, n).Owner != "dana" {
		t.Errorf("a member of the shared space: %v", out)
	}
	d := robin.create("robin", map[string]any{"kind": "action", "title": "Quote for the roof"})
	robin.ok("POST", "/api/v1/items/"+d+"/delegate", map[string]string{"to": "the roofer"}, &out)
	if iv := get(robin, d); iv.WaitingOn != "the roofer" || iv.HandedTo != "" {
		t.Errorf("a name: %+v", out)
	}
}

// TestTakenBack: a hand-over holds while the action waits. When its owner
// makes it their own again (clears whom it waits for), the hand-over is
// over: the page no longer says it was given away, the other is told once,
// and it can be given again.
func TestTakenBack(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	get := func(c *client, id string) ItemView {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv
	}
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Something for Jo"})
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "Jo"}, nil)
	if iv := get(robin, a); iv.State != core.StWaiting || iv.WaitingOn != "Jo" || iv.HandedTo != "@jo" {
		t.Fatalf("given: %s waiting_on=%q handed_to=%q", iv.State, iv.WaitingOn, iv.HandedTo)
	}
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	cp := in.Captures[0].ID
	// Robin clears whom it waits for: it is a next action again, and theirs.
	iv := get(robin, a)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": a, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "waiting_on", "old": "Jo"}}}}}, nil)
	if iv := get(robin, a); iv.State != core.StNext || iv.WaitingOn != "" || iv.HandedTo != "" {
		t.Errorf("taken back: %s waiting_on=%q handed_to=%q", iv.State, iv.WaitingOn, iv.HandedTo)
	}
	var thread []struct{ From, Body string }
	jo.ok("GET", "/api/v1/items/"+cp+"/comments", nil, &thread)
	if len(thread) != 1 || thread[0].From != "@robin" || !strings.Contains(thread[0].Body, "taken back") {
		t.Errorf("jo's copy is told: %+v", thread)
	}
	// What robin writes now no longer goes to jo, and it can be given again.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": a, "payload": map[string]any{"body": "a private remark"}}}}, nil)
	jo.ok("GET", "/api/v1/items/"+cp+"/comments", nil, &thread)
	if len(thread) != 1 {
		t.Errorf("a remark after taking it back reached jo: %+v", thread)
	}
	var out map[string]string
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "dana"}, &out)
	if iv := get(robin, a); out["given_to"] != "Dana" || iv.HandedTo != "@dana" || iv.State != core.StWaiting {
		t.Errorf("given again: %v, %s handed_to=%q", out, iv.State, iv.HandedTo)
	}
	// Dana wrote back: robin's page of the action carries the notice, and
	// dismissing it there takes it out of the inbox too. Robin drops the
	// action: dana is told, and the hand-over is over.
	dana := s.login("dana")
	var din struct{ Captures []Brief }
	dana.ok("GET", "/api/v1/inbox", nil, &din)
	dana.ok("POST", "/api/v1/ops", map[string]any{"space": "dana", "ops": []map[string]any{{"type": "comment", "item": din.Captures[0].ID, "payload": map[string]any{"body": "which room?"}}}}, nil)
	iv = get(robin, a)
	if len(iv.Notices) != 1 || iv.Notices[0].Type != core.NoteLinkComment || iv.Notices[0].From != "@dana" {
		t.Fatalf("notices on the page: %+v", iv.Notices)
	}
	robin.ok("POST", fmt.Sprintf("/api/v1/notifications/%d/dismiss", iv.Notices[0].Seq), nil, nil)
	var rin struct{ Notifications []core.Notification }
	robin.ok("GET", "/api/v1/inbox", nil, &rin)
	if iv = get(robin, a); len(iv.Notices) != 0 || len(rin.Notifications) != 0 {
		t.Errorf("after Dismiss: %d on the page, %d in the inbox", len(iv.Notices), len(rin.Notifications))
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": a, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "old": "waiting", "new": "dropped"}}}}}, nil)
	dana.ok("GET", "/api/v1/items/"+din.Captures[0].ID+"/comments", nil, &thread)
	if iv = get(robin, a); iv.HandedTo != "" || len(thread) == 0 || !strings.Contains(thread[len(thread)-1].Body, "dropped there") {
		t.Errorf("dropped: handed_to=%q, dana's thread %+v", iv.HandedTo, thread)
	}
	// /me says what the others are called, for showing "@dana" by name.
	var me struct{ Names map[string]string }
	robin.ok("GET", "/api/v1/me", nil, &me)
	if me.Names["dana"] != "Dana" || me.Names["robin"] != "" {
		t.Errorf("names: %v", me.Names)
	}
}

// TestGiveByWaitingFor: "@jo" in an action's Waiting for gives it to Jo as
// the Delegate button does; "Jo" alone stays a name; "@nobody" is refused.
func TestGiveByWaitingFor(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	wait := func(id, to string) (int, string) {
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		ch := map[string]any{"field": "waiting_on", "new": to}
		if iv.WaitingOn != "" {
			ch["old"] = iv.WaitingOn
		}
		return robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": iv.Rev, "changes": []map[string]any{ch}}}}, nil)
	}
	inbox := func() int {
		var in struct{ Captures []Brief }
		jo.ok("GET", "/api/v1/inbox", nil, &in)
		return len(in.Captures)
	}
	a := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Ask about the rooms"})
	if code, body := wait(a, "Jo"); code != 200 || inbox() != 0 {
		t.Fatalf("a plain name: %d %s, jo's inbox %d", code, body, inbox())
	}
	if code, body := wait(a, "@jo"); code != 200 || inbox() != 1 {
		t.Fatalf("@jo: %d %s, jo's inbox %d", code, body, inbox())
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.State != core.StWaiting || iv.WaitingOn != "Jo" || iv.HandedTo != "@jo" {
		t.Errorf("after @jo: %s waiting_on=%q handed_to=%q", iv.State, iv.WaitingOn, iv.HandedTo)
	}
	b := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Another"})
	if code, body := wait(b, "@nobody"); code != 404 || !strings.Contains(body, "nothing was given") {
		t.Errorf("@nobody: %d %s", code, body)
	}
}

// TestColleagueAgenda: every other user of the server has an agenda place
// in one's own space, by the name they are called, without being listed
// among the people. An action keeps it when that user is renamed.
func TestColleagueAgenda(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	a := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Ask about the rooms", "context": "agenda:Jo"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if !slices.ContainsFunc(iv.Options.Contexts, func(o wizard.Option) bool { return o.Value == "agenda:Jo" }) {
		t.Errorf("no agenda place for Jo among %+v", iv.Options.Contexts)
	}
	if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create",
		"payload": map[string]any{"kind": "action", "state": "next", "title": "x", "context": "agenda:Nobody"}}}}, nil); code == 200 {
		t.Errorf("an agenda for nobody was accepted: %s", body)
	}
	if err := s.st.UpdateUser("jo", func(u *core.User) error { u.Name = "Jo Renamed"; return nil }); err != nil {
		t.Fatal(err)
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": a, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "title", "old": "Ask about the rooms", "new": "Ask Jo about the rooms"}}}}}, nil)
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.Context != "agenda:Jo" || iv.Title != "Ask Jo about the rooms" {
		t.Errorf("after the rename: %q in %q", iv.Title, iv.Context)
	}
}

// TestTakeBackWithNote: an action given away offers Done and nothing else to
// move it; "Take it back" makes it the user's next action again and sends
// the other the line that was written.
func TestTakeBackWithNote(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Look at the gate latch"})
	if code, _ := robin.do("POST", "/api/v1/items/"+a+"/takeback", map[string]string{"note": "x"}, nil); code != 409 {
		t.Errorf("taking back what was not given: %d", code)
	}
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "@jo"}, nil)
	var got struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &got)
	first := got.Captures[0].ID
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if strings.Join(iv.Transitions, ",") != "done" {
		t.Errorf("moves of an action given away: %v", iv.Transitions)
	}
	robin.ok("POST", "/api/v1/items/"+a+"/takeback", map[string]string{"note": "I am at the gate anyway."}, nil)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.State != core.StNext || iv.WaitingOn != "" || iv.HandedTo != "" || len(iv.Transitions) < 3 {
		t.Errorf("taken back: %s waiting_on=%q handed_to=%q moves %v", iv.State, iv.WaitingOn, iv.HandedTo, iv.Transitions)
	}
	// Jo had not touched the copy: it left the inbox for the trash, with
	// the line, and can be neither handed back nor joined.
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Captures) != 0 {
		t.Fatalf("jo's inbox after robin took it back: %+v", in.Captures)
	}
	var cp ItemView
	jo.ok("GET", "/api/v1/items/"+first, nil, &cp)
	if cp.State != core.StTrashed || !cp.TakenBack || cp.HandBack || cp.CanJoin {
		t.Errorf("jo's copy: %s taken_back=%v hand_back=%v can_join=%v", cp.State, cp.TakenBack, cp.HandBack, cp.CanJoin)
	}
	var thread []struct{ From, Body string }
	jo.ok("GET", "/api/v1/items/"+first+"/comments", nil, &thread)
	if len(thread) != 1 || !strings.Contains(thread[0].Body, "taken back") || !strings.Contains(thread[0].Body, "I am at the gate anyway.") {
		t.Errorf("jo's thread: %+v", thread)
	}
	if code, _ := jo.do("POST", "/api/v1/items/"+first+"/handback", map[string]string{"why": "x"}, nil); code != 409 {
		t.Errorf("handing back what was taken back: %d", code)
	}
	// Given again, it arrives as a new copy, and the thread goes to that one.
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "@jo"}, nil)
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Captures) != 1 || in.Captures[0].ID == first {
		t.Fatalf("jo's inbox after robin gave it again: %+v", in.Captures)
	}
	second := in.Captures[0].ID
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": a, "payload": map[string]any{"body": "After all, please."}}}}, nil)
	thread = nil
	jo.ok("GET", "/api/v1/items/"+second+"/comments", nil, &thread)
	if len(thread) != 1 || thread[0].Body != "After all, please." {
		t.Errorf("the new copy's thread: %+v", thread)
	}

	// What jo made of a copy stays jo's when robin takes it back.
	b := robin.create("robin", map[string]any{"kind": "action", "title": "Oil the hinges"})
	robin.ok("POST", "/api/v1/items/"+b+"/delegate", map[string]string{"to": "@jo"}, nil)
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	kept := in.Captures[0].ID
	if kept == second {
		kept = in.Captures[1].ID
	}
	var kv ItemView
	jo.ok("GET", "/api/v1/items/"+kept, nil, &kv)
	jo.ok("POST", "/api/v1/ops", map[string]any{"space": "jo", "ops": []map[string]any{{"type": "transition", "item": kept, "base_rev": kv.Rev,
		"changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}}}}, nil)
	robin.ok("POST", "/api/v1/items/"+b+"/takeback", map[string]string{"note": ""}, nil)
	kv = ItemView{}
	jo.ok("GET", "/api/v1/items/"+kept, nil, &kv)
	if kv.State != core.StNext || !kv.TakenBack || kv.HandBack {
		t.Errorf("jo's action after robin took it back: %s taken_back=%v hand_back=%v", kv.State, kv.TakenBack, kv.HandBack)
	}
}

// TestClarifyGivesToUser: in Clarify, "Who" offers the other users of the
// server. Choosing one makes the action wait for them and puts a copy in
// their inbox, as "Delegate…" on the action's page does.
func TestClarifyGivesToUser(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	area := robin.create("robin", map[string]any{"kind": "area", "title": "Yard"})
	var cap struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "the gate latch is loose"}, &cap)
	var w struct{ Session string }
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	var r struct {
		Done bool
		Step struct {
			Fields []struct {
				Key     string
				Options []struct{ Value, Text string }
			}
		}
	}
	step := func(choice string, values map[string]string) (int, string) {
		return robin.do("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": choice, "values": values}, &r)
	}
	step("change", map[string]string{"title": "Fix the gate latch"})
	offered := false
	for _, f := range r.Step.Fields {
		for _, o := range f.Options {
			offered = offered || f.Key == "who" && o.Value == "user:jo" && o.Text == "Jo"
		}
	}
	if !offered {
		t.Fatalf("Who does not offer Jo: %+v", r.Step.Fields)
	}
	if code, body := step("apply", map[string]string{"title": "Fix the gate latch", "area": area, "who": "user:jo"}); code != 200 || !r.Done {
		t.Fatalf("apply: %d %s", code, body)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+cap.ID, nil, &iv)
	if iv.State != core.StWaiting || iv.WaitingOn != "Jo" || iv.HandedTo != "@jo" {
		t.Errorf("robin's action: %s waiting_on=%q handed_to=%q", iv.State, iv.WaitingOn, iv.HandedTo)
	}
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Captures) != 1 || !strings.Contains(in.Captures[0].Title, "Fix the gate latch") {
		t.Errorf("jo's inbox: %+v", in.Captures)
	}
}

// TestGivePlannedStep: a step that still waits for another can be given to a
// colleague. Their copy says what comes first; when that is done, the step
// waits for them and is still theirs to do.
func TestGivePlannedStep(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Gate"})
	first := robin.create("robin", map[string]any{"kind": "action", "title": "Buy a latch", "project": p})
	step := robin.create("robin", map[string]any{"kind": "action", "title": "Fit the latch", "project": p, "blocked_by": []string{first}})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+step, nil, &iv)
	if iv.State != core.StPlanned {
		t.Fatalf("the step is %s, want planned", iv.State)
	}
	robin.ok("POST", "/api/v1/items/"+step+"/delegate", map[string]string{"to": "Jo"}, nil)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+step, nil, &iv)
	if iv.State != core.StPlanned || iv.WaitingOn != "Jo" || iv.HandedTo != "@jo" {
		t.Errorf("given while planned: %s waiting_on=%q handed_to=%q", iv.State, iv.WaitingOn, iv.HandedTo)
	}
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	var copy ItemView
	jo.ok("GET", "/api/v1/items/"+in.Captures[0].ID, nil, &copy)
	if !strings.Contains(copy.Original+copy.Body+copy.Title, `waits for "Buy a latch" first`) {
		t.Errorf("jo's copy does not say what comes first: %q / %q", copy.Title, copy.Body)
	}
	var f ItemView
	robin.ok("GET", "/api/v1/items/"+first, nil, &f)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": first, "base_rev": f.Rev,
		"changes": []map[string]any{{"field": "state", "old": f.State, "new": "done"}}}}}, nil)
	// Unblocked, it is next for a moment and then waits for jo again.
	for range 100 {
		iv = ItemView{}
		robin.ok("GET", "/api/v1/items/"+step, nil, &iv)
		if iv.State == core.StWaiting {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if iv.State != core.StWaiting || iv.HandedTo != "@jo" {
		t.Errorf("after the first step: %s handed_to=%q, want waiting for @jo", iv.State, iv.HandedTo)
	}
	var thread []struct{ Body string }
	jo.ok("GET", "/api/v1/items/"+in.Captures[0].ID+"/comments", nil, &thread)
	if len(thread) != 0 {
		t.Errorf("jo was told something: %+v", thread)
	}
}

// TestHandedBackIsMine: when the person an action was given to hands it
// back, it is its owner's next action again and no longer says it was given
// away. The two lines about it under "From others" are one entry that counts.
func TestHandedBackIsMine(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Look up the ticket"})
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "@jo"}, nil)
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	cp := in.Captures[0].ID
	jo.ok("POST", "/api/v1/ops", map[string]any{"space": "jo", "ops": []map[string]any{{"type": "comment", "item": cp, "payload": map[string]any{"body": "No access to that system."}}}}, nil)
	jo.ok("POST", "/api/v1/items/"+cp+"/handback", map[string]string{"why": "Someone with access has to do it."}, nil)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.State != core.StNext || iv.WaitingOn != "" || iv.HandedTo != "" || len(iv.Transitions) < 3 {
		t.Errorf("after the hand-back: %s waiting_on=%q handed_to=%q moves %v", iv.State, iv.WaitingOn, iv.HandedTo, iv.Transitions)
	}
	var rin struct {
		Notifications []struct {
			Type string
			N    int
			Seqs []uint64
		}
	}
	robin.ok("GET", "/api/v1/inbox", nil, &rin)
	if len(rin.Notifications) != 1 || rin.Notifications[0].Type != core.NoteHandedBack || rin.Notifications[0].N != 2 || len(rin.Notifications[0].Seqs) != 2 {
		t.Errorf("From others: %+v", rin.Notifications)
	}
	// Changing it now tells jo nothing, and it can be given to someone else.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": a, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "title", "old": "Look up the ticket", "new": "Look up the ticket in the old system"}}}}}, nil)
	var thread []struct{ Body string }
	jo.ok("GET", "/api/v1/items/"+cp+"/comments", nil, &thread)
	for _, c := range thread {
		if strings.Contains(c.Body, "taken back") {
			t.Errorf("jo was told it was taken back: %+v", thread)
		}
	}
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "dana"}, nil)
	iv = ItemView{}
	if robin.ok("GET", "/api/v1/items/"+a, nil, &iv); iv.HandedTo != "@dana" || iv.State != core.StWaiting {
		t.Errorf("given to someone else: %s handed_to=%q", iv.State, iv.HandedTo)
	}
}

// TestTextChangeReachesTheOther: the text of an action is handed over once.
// When either side changes its text afterwards, the other is told what it
// reads now, in the thread, once the changes have stopped.
func TestTextChangeReachesTheOther(t *testing.T) {
	s := newSite(t)
	s.srv.TextRelay = 30 * time.Millisecond
	robin, jo := s.login("robin"), s.login("jo")
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Follow up on the fixes", "body": "Three are open."})
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "@jo"}, nil)
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	cp := in.Captures[0].ID
	body := func(c *client, space, id, text string) {
		t.Helper()
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		ch := map[string]any{"field": "body", "new": text}
		if iv.Body != "" {
			ch["old"] = iv.Body
		}
		c.ok("POST", "/api/v1/ops", map[string]any{"space": space, "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": iv.Rev, "changes": []map[string]any{ch}}}}, nil)
	}
	last := func(c *client, id, want string) {
		t.Helper()
		var thread []struct{ From, Body string }
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			thread = nil
			c.ok("GET", "/api/v1/items/"+id+"/comments", nil, &thread)
			if n := len(thread); n > 0 && strings.Contains(thread[n-1].Body, want) {
				return
			}
		}
		t.Errorf("the thread of %s does not end with %q: %+v", id, want, thread)
	}
	// Two changes in a row are one message, with how it reads at the end.
	body(robin, "robin", a, "Three are open. The first is")
	body(robin, "robin", a, "Three are open. The first is the timeout.")
	last(jo, cp, "It reads now:\n\nFollow up on the fixes\n\nThree are open. The first is the timeout.")
	var thread []struct{ Body string }
	jo.ok("GET", "/api/v1/items/"+cp+"/comments", nil, &thread)
	if len(thread) != 1 {
		t.Errorf("two changes made %d messages: %+v", len(thread), thread)
	}
	body(jo, "jo", cp, "Fixed two; the timeout needs a decision.")
	last(robin, a, "Fixed two; the timeout needs a decision.")
}

// TestAgentsPageListsAssistants: the Agents page names the assistants the
// user has set up, also when none has reported, with what waits for each.
func TestAgentsPageListsAssistants(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "nis-agent", "scopes": []string{"mcp"}}, nil)
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "phone", "scopes": []string{"capture"}}, nil)
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Find the flaky test"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": a, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "waiting_on", "new": "NIS-Agent"}}}}}, nil)
	var out struct {
		Runs       []struct{ ID string }
		Assistants []struct {
			Name    string
			Waiting int
			Runner  bool
		}
	}
	robin.ok("GET", "/api/v1/agents", nil, &out)
	if len(out.Runs) != 1 || len(out.Assistants) != 1 || out.Assistants[0].Name != "nis-agent" || out.Assistants[0].Waiting != 1 || out.Assistants[0].Runner {
		t.Errorf("agents: %+v", out)
	}
}

// TestAttachedNoteGoesAlong: a note attached to an action (a link in its
// text) is listed on the action's page, and when the action is given to
// someone its text goes along, since they cannot open the note. A note that
// may not be shared stays behind.
func TestAttachedNoteGoesAlong(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Shared notes: a proposal", "body": "One note, several readers.\n\nThree open decisions."})
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	secret := robin.create("robin", map[string]any{"kind": "note", "title": "Salaries", "body": "Nobody's business.", "restrict": "private"})
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Review the proposal with Jo", "derived_from": []string{note},
		"body": "[[" + note + "]]\n\n[[" + secret + "|the numbers]]\n"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if len(iv.LinksTo) != 2 || iv.LinksTo[0].ID != note || len(iv.Sources) != 1 {
		t.Errorf("the action's page: links %+v, sources %+v", iv.LinksTo, iv.Sources)
	}
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "@jo"}, nil)
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	var cp ItemView
	jo.ok("GET", "/api/v1/items/"+in.Captures[0].ID, nil, &cp)
	text := cp.Original + "\n" + cp.Body
	for _, want := range []string{"“Shared notes: a proposal” (attached below)", "**Attached note: Shared notes: a proposal**", "Three open decisions.", "(a note that is not shared)"} {
		if !strings.Contains(text, want) {
			t.Errorf("jo's copy lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Nobody's business") || strings.Contains(text, "Salaries") || strings.Contains(text, "[["+note) {
		t.Errorf("jo's copy holds what it should not:\n%s", text)
	}
}

// TestDefaultArea: an area the user made their default takes what Clarify is
// given no place for; without one that is refused; the default is each
// user's own, and only an area can be one.
func TestDefaultArea(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	area := robin.create("robin", map[string]any{"kind": "area", "title": "Yard"})
	other := robin.create("robin", map[string]any{"kind": "area", "title": "House"})
	clarify := func(title string) (int, string) {
		t.Helper()
		var cap struct{ ID string }
		robin.ok("POST", "/api/v1/capture", map[string]any{"text": title}, &cap)
		var w struct{ Session string }
		robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
		code, _ := robin.do("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": "apply", "values": map[string]string{"title": title}}, nil)
		return code, cap.ID
	}
	code, first := clarify("Oil the hinges")
	if code == 200 {
		t.Fatal("saved without a place and without a default area")
	}
	robin.ok("POST", "/api/v1/items/"+area+"/default-area", map[string]bool{"on": true}, nil)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+area, nil, &iv)
	if !iv.DefaultArea {
		t.Error("the area does not say it is the default")
	}
	// The capture refused above is still first in the inbox.
	var w struct{ Session string }
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	if code, body := robin.do("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": "apply", "values": map[string]string{"title": "Oil the hinges"}}, nil); code != 200 {
		t.Fatalf("with a default area: %d %s", code, body)
	}
	robin.ok("GET", "/api/v1/items/"+first, nil, &iv)
	if iv.Area != area || iv.State != core.StNext {
		t.Errorf("the action: area %q state %s", iv.Area, iv.State)
	}
	// Another area becomes the default: one per space.
	robin.ok("POST", "/api/v1/items/"+other+"/default-area", map[string]bool{"on": true}, nil)
	var was ItemView
	robin.ok("GET", "/api/v1/items/"+area, nil, &was)
	if was.DefaultArea {
		t.Error("two default areas in one space")
	}
	robin.ok("POST", "/api/v1/items/"+other+"/default-area", map[string]bool{"on": false}, nil)
	if code, _ := clarify("Sweep the path"); code == 200 {
		t.Error("saved without a place after the default was taken away")
	}
	if code, _ := robin.do("POST", "/api/v1/items/"+first+"/default-area", map[string]bool{"on": true}, nil); code == 200 {
		t.Error("an action became the default area")
	}
}

// TestInboxNote: a note the user puts on their Inbox page is rendered there,
// check boxes included; one note at a time, each user's own; a trashed or
// locked note is not shown, and only a note can be put there.
func TestInboxNote(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Morning routine", "body": "* check today's calendar\n* [ ] clear your inbox\n* engage"})
	other := robin.create("robin", map[string]any{"kind": "note", "title": "Evening", "body": "sleep"})
	inbox := func(c *client) map[string]string {
		t.Helper()
		var in struct {
			Note  map[string]string
			Today string
		}
		c.ok("GET", "/api/v1/inbox", nil, &in)
		if in.Note != nil && in.Today == "" {
			t.Error("a note without the day")
		}
		return in.Note
	}
	if n := inbox(robin); n != nil {
		t.Fatalf("a note nobody chose: %v", n)
	}
	robin.ok("POST", "/api/v1/items/"+note+"/on-inbox", map[string]bool{"on": true}, nil)
	n := inbox(robin)
	if n["id"] != note || n["title"] != "Morning routine" || !strings.Contains(n["body_html"], `type="checkbox"`) || !strings.Contains(n["body_html"], "engage") {
		t.Fatalf("the note on the inbox: %v", n)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	if !iv.OnInbox {
		t.Error("the note does not say it is on the inbox")
	}
	if n := inbox(jo); n != nil {
		t.Errorf("jo sees robin's note: %v", n)
	}
	robin.ok("POST", "/api/v1/items/"+other+"/on-inbox", map[string]bool{"on": true}, nil)
	if n := inbox(robin); n["id"] != other {
		t.Errorf("the second note took its place: %v", n)
	}
	robin.ok("POST", "/api/v1/items/"+note+"/on-inbox", map[string]bool{"on": false}, nil) // not the one shown: nothing changes
	if n := inbox(robin); n["id"] != other {
		t.Errorf("taking another note off: %v", n)
	}
	robin.ok("POST", "/api/v1/items/"+other+"/on-inbox", map[string]bool{"on": false}, nil)
	if n := inbox(robin); n != nil {
		t.Errorf("taken off: %v", n)
	}
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Call Kim"})
	if code, _ := robin.do("POST", "/api/v1/items/"+a+"/on-inbox", map[string]bool{"on": true}, nil); code == 200 {
		t.Error("an action was put on the inbox page")
	}
}

// TestAddExistingToProject: a project's page offers open actions without a
// project and projects that could go under it, found by words; taking one
// in makes it a step or a sub-project; what is in a project already, what
// is done, the project itself and what lies above it are not offered.
func TestAddExistingToProject(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	area := robin.create("robin", map[string]any{"kind": "area", "title": "Yard"})
	top := robin.create("robin", map[string]any{"kind": "project", "title": "Garden ready for spring", "area": area})
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Fix the fence quality", "parent": top})
	free := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Measure the fence posts", "area": area})
	robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Paint the fence gate", "project": top})
	done := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Buy fence nails", "area": area})
	var dv ItemView
	robin.ok("GET", "/api/v1/items/"+done, nil, &dv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": done, "base_rev": dv.Rev,
		"changes": []map[string]any{{"field": "state", "old": "next", "new": "done"}}}}}, nil)
	sub := robin.create("robin", map[string]any{"kind": "project", "title": "Fence posts replaced", "area": area})
	fits := func(q string) []string {
		t.Helper()
		var out struct{ Items []Brief }
		robin.ok("GET", "/api/v1/items/"+p+"/fits?q="+url.QueryEscape(q), nil, &out)
		var titles []string
		for _, b := range out.Items {
			titles = append(titles, b.Title)
		}
		sort.Strings(titles)
		return titles
	}
	if got := strings.Join(fits("fence"), "|"); got != "Fence posts replaced|Measure the fence posts" {
		t.Fatalf("what fits: %s", got)
	}
	if got := fits("fence posts measure"); len(got) != 1 {
		t.Errorf("all words: %v", got)
	}
	robin.ok("POST", "/api/v1/items/"+p+"/take", map[string]string{"item": free}, nil)
	robin.ok("POST", "/api/v1/items/"+p+"/take", map[string]string{"item": sub}, nil)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+free, nil, &iv)
	if iv.Project != p {
		t.Errorf("the action's project: %q", iv.Project)
	}
	var sv ItemView
	robin.ok("GET", "/api/v1/items/"+sub, nil, &sv)
	if sv.Parent != p {
		t.Errorf("the sub-project's parent: %q", sv.Parent)
	}
	if got := fits("fence"); len(got) != 0 {
		t.Errorf("offered again: %v", got)
	}
	for name, id := range map[string]string{"the project above": top, "itself": p, "a done action": done, "an action of a project": free} {
		if code, _ := robin.do("POST", "/api/v1/items/"+p+"/take", map[string]string{"item": id}, nil); code == 200 {
			t.Errorf("%s was taken in", name)
		}
	}
}

// TestGiveToAssistant: the user's assistants are offered by name, in Clarify
// under Who and on an open action's page, so that nobody types the name. One
// limited to an area is offered only for what lies in it; choosing one makes
// the action wait for that name.
// Jo was given something they track already: their own action stands in for
// the copy. The thread is shared from then on, robin is told when jo's
// action is done, and robin's closes with it if robin set that.
func TestJoinWithOwn(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	get := func(c *client, id string) ItemView {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv
	}
	thread := func(c *client, id string) []string {
		var list []struct{ From, Outcome, Body string }
		c.ok("GET", "/api/v1/items/"+id+"/comments", nil, &list)
		var out []string
		for _, x := range list {
			out = append(out, x.From+"|"+x.Outcome+"|"+x.Body)
		}
		return out
	}
	say := func(c *client, space, id, text string) {
		t.Helper()
		c.ok("POST", "/api/v1/ops", map[string]any{"space": space, "ops": []map[string]any{{"type": "comment", "item": id, "payload": map[string]any{"body": text}}}}, nil)
	}
	inbox := func(c *client) []Brief {
		var out struct{ Captures []Brief }
		c.ok("GET", "/api/v1/inbox", nil, &out)
		return out.Captures
	}
	own := jo.create("jo", map[string]any{"kind": "action", "state": "next", "title": "Wait for the pump to be delivered"})
	say(jo, "jo", own, "Ordered on Monday.") // before the join: jo's alone
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Replace the pump"})
	robin.ok("POST", "/api/v1/items/"+a+"/delegate", map[string]string{"to": "jo"}, nil)
	cp := inbox(jo)[0].ID
	say(robin, "robin", a, "It is the one in the cellar.") // a notice about the copy
	if iv := get(jo, cp); !iv.CanJoin {
		t.Fatalf("the copy can be joined: %+v", iv.CanJoin)
	}
	var found struct{ Items []Brief }
	jo.ok("GET", "/api/v1/items/"+cp+"/joinable?q=pump", nil, &found)
	if len(found.Items) != 1 || found.Items[0].ID != own {
		t.Fatalf("what could stand in: %+v", found.Items)
	}
	if code, body := jo.do("POST", "/api/v1/items/"+cp+"/join", map[string]string{"item": cp}, nil); code != 400 {
		t.Errorf("joined with itself: %d %s", code, body)
	}
	jo.ok("POST", "/api/v1/items/"+cp+"/join", map[string]string{"item": own}, nil)
	if n := len(inbox(jo)); n != 0 {
		t.Errorf("jo's inbox after joining: %d", n)
	}
	var news struct{ Notifications []struct{ Item, Type string } }
	jo.ok("GET", "/api/v1/inbox", nil, &news)
	if len(news.Notifications) != 0 {
		t.Errorf("jo's notices after joining: %+v", news.Notifications)
	}
	if iv := get(jo, cp); iv.CanJoin || iv.HandBack || iv.JoinedWith == nil || iv.JoinedWith.ID != own {
		t.Errorf("the copy after joining: %+v", iv.JoinedWith)
	}
	if iv := get(jo, own); !slices.Equal(iv.SharedWith, []string{"@robin"}) {
		t.Errorf("jo's action is shared with %v", iv.SharedWith)
	}
	// Robin is told once, and not that anything was dropped.
	if got := thread(robin, a); len(got) != 2 || !strings.HasPrefix(got[1], "@jo||↪ tracked there") {
		t.Fatalf("robin's thread after the join: %q", got)
	}
	if iv := get(robin, a); iv.State != core.StWaiting || iv.HandedTo != "@jo" {
		t.Errorf("robin's action: %s, handed to %q", iv.State, iv.HandedTo)
	}
	// A line jo's agent writes on jo's item arrives as the agent's, not as jo's.
	s.mcp("jo", store.ScopeMCP).ok("comment", map[string]any{"item_id": own, "text": "Tracking number is 77.", "agent": "jo-bot"})
	var lines []core.Comment
	robin.ok("GET", "/api/v1/items/"+a+"/comments", nil, &lines)
	if last := lines[len(lines)-1]; last.From != "@jo" || last.Agent != "jo-bot" || last.Body != "Tracking number is 77." {
		t.Errorf("the agent's line at robin's: from %q agent %q %q", last.From, last.Agent, last.Body)
	}
	// The thread is shared from now on, both ways; what jo wrote before is not.
	say(jo, "jo", own, "Delivery is set for Friday.")
	say(robin, "robin", a, "Good, thanks.")
	if got := thread(robin, a); len(got) != 5 || got[3] != "@jo||Delivery is set for Friday." {
		t.Errorf("robin's thread: %q", got)
	}
	if got := thread(jo, own); len(got) != 5 || got[0] != "||Ordered on Monday." || !strings.Contains(got[1], "Replace the pump") || got[4] != "@robin||Good, thanks." {
		t.Errorf("jo's thread: %q", got)
	}
	// Robin wants theirs closed when jo is done.
	robin.ok("POST", "/api/v1/items/"+a+"/close-with", map[string]bool{"on": true}, nil)
	if !get(robin, a).CloseWith {
		t.Error("the rule is not shown")
	}
	jo.ok("POST", "/api/v1/ops", map[string]any{"space": "jo", "ops": []map[string]any{{"type": "transition", "item": own, "base_rev": get(jo, own).Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	if got := thread(robin, a); len(got) != 6 || got[5] != "@jo|done|" {
		t.Errorf("after jo is done: %q", got)
	}
	if iv := get(robin, a); iv.State != core.StDone {
		t.Errorf("robin's action is %s, want done", iv.State)
	}

	// Set after the other is done, the rule closes it at once.
	late := robin.create("robin", map[string]any{"kind": "action", "title": "Bleed the radiator"})
	robin.ok("POST", "/api/v1/items/"+late+"/delegate", map[string]string{"to": "jo"}, nil)
	lc := inbox(jo)[0].ID
	jo.ok("POST", "/api/v1/ops", map[string]any{"space": "jo", "ops": []map[string]any{{"type": "transition", "item": lc, "base_rev": get(jo, lc).Rev,
		"changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}}}}, nil)
	jo.ok("POST", "/api/v1/ops", map[string]any{"space": "jo", "ops": []map[string]any{{"type": "transition", "item": lc, "base_rev": get(jo, lc).Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	if iv := get(robin, late); iv.State != core.StWaiting {
		t.Fatalf("without the rule: %s", iv.State)
	}
	robin.ok("POST", "/api/v1/items/"+late+"/close-with", map[string]bool{"on": true}, nil)
	if iv := get(robin, late); iv.State != core.StDone {
		t.Errorf("the rule set after their done: %s", iv.State)
	}

	// Without the rule nothing closes; and jo can stop sharing: it comes back.
	b := robin.create("robin", map[string]any{"kind": "action", "title": "Check the valve"})
	robin.ok("POST", "/api/v1/items/"+b+"/delegate", map[string]string{"to": "jo"}, nil)
	other := jo.create("jo", map[string]any{"kind": "action", "state": "next", "title": "Valve round"})
	jo.ok("POST", "/api/v1/items/"+inbox(jo)[0].ID+"/join", map[string]string{"item": other}, nil)
	jo.ok("POST", "/api/v1/items/"+other+"/unjoin", nil, nil)
	if got := thread(robin, b); len(got) != 2 || !strings.HasPrefix(got[1], "@jo|handed_back|") {
		t.Errorf("after jo stopped sharing: %q", got)
	}
	if iv := get(robin, b); iv.State != core.StNext || iv.HandedTo != "" {
		t.Errorf("robin's action after that: %s, handed to %q", iv.State, iv.HandedTo)
	}
	say(jo, "jo", other, "Mine alone again.")
	if got := thread(robin, b); len(got) != 2 {
		t.Errorf("a line after sharing stopped arrived: %q", got)
	}
}

// What the user waits for and the other side reports done comes first in
// Waiting for, marked, and the page of the action says so; when the user
// writes back it is with the agent again.
func TestWaitingCameBack(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	agent := s.mcp("robin", store.ScopeMCP)
	task := agent.ok("report", map[string]any{"agent": "builder", "session": "run-1", "status": "working", "message": "Started.", "title": "Paint the fence"})["item_id"].(string)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+task, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "transition", "item": task, "base_rev": iv.Rev, "changes": []map[string]any{{"field": "kind", "new": "action"}, {"field": "state", "new": "next"}}}}}, nil)
	var nv ItemView
	robin.ok("GET", "/api/v1/items/"+task, nil, &nv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "patch", "item": task, "base_rev": nv.Rev, "changes": []map[string]any{{"field": "waiting_on", "new": "builder"}}}}}, nil)
	other := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Order paint"})
	var ov ItemView
	robin.ok("GET", "/api/v1/items/"+other, nil, &ov)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "patch", "item": other, "base_rev": ov.Rev, "changes": []map[string]any{{"field": "waiting_on", "new": "Jo"}}}}}, nil)
	type list struct {
		Items []Brief
		Back  int
	}
	waiting := func() (l list) {
		robin.ok("GET", "/api/v1/engage?tab=waiting", nil, &l)
		return l
	}
	if l := waiting(); l.Back != 0 || len(l.Items) != 2 || l.Items[0].Back != "" || l.Items[1].Back != "" {
		t.Fatalf("while it is worked on: %+v", l)
	}
	agent.ok("report", map[string]any{"agent": "builder", "session": "run-1", "status": "done", "message": "Painted."})
	if l := waiting(); l.Items[0].Said != "Painted." || l.Items[1].Said != "" {
		t.Errorf("what the agent said last: %q, %q", l.Items[0].Said, l.Items[1].Said)
	}
	if l := waiting(); l.Back != 1 || l.Items[0].ID != task || l.Items[0].Back != core.AgentDone || l.Items[1].Back != "" {
		t.Errorf("after the report: back %d, %+v", l.Back, l.Items)
	}
	var first list
	robin.ok("GET", "/api/v1/engage?group=1&limit=7", nil, &first)
	if first.Back != 1 {
		t.Errorf("the first tab counts %d back", first.Back)
	}
	var dv ItemView
	robin.ok("GET", "/api/v1/items/"+task, nil, &dv)
	if dv.Back != core.AgentDone || dv.BackAt.IsZero() {
		t.Errorf("the page: %q at %v", dv.Back, dv.BackAt)
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "comment", "item": task, "payload": map[string]string{"body": "One more coat, please."}}}}, nil)
	if l := waiting(); l.Back != 0 {
		t.Errorf("after writing back: %+v", l.Items)
	}
}

func TestGiveToAssistant(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	yard := robin.create("robin", map[string]any{"kind": "area", "title": "Yard"})
	house := robin.create("robin", map[string]any{"kind": "area", "title": "House"})
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "claude-code", "scopes": []string{"mcp"}}, nil)
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "yard-bot", "scopes": []string{"mcp"}, "area": yard}, nil)
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "phone", "scopes": []string{"capture"}}, nil)
	inHouse := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Fix the tap", "area": house})
	inYard := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Mow", "area": yard})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+inHouse, nil, &iv)
	if got := strings.Join(iv.GiveAgents, ","); got != "claude-code" {
		t.Errorf("offered in the house: %q", got)
	}
	var yv ItemView
	robin.ok("GET", "/api/v1/items/"+inYard, nil, &yv)
	if got := strings.Join(yv.GiveAgents, ","); got != "claude-code,yard-bot" {
		t.Errorf("offered in the yard: %q", got)
	}
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": inHouse, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "waiting_on", "new": "claude-code"}}}}}, nil)
	var wv ItemView
	robin.ok("GET", "/api/v1/items/"+inHouse, nil, &wv)
	if wv.State != core.StWaiting || len(wv.GiveAgents) != 0 {
		t.Errorf("given: state %s, still offered %v", wv.State, wv.GiveAgents)
	}
	// However the name is spelt, it is the same agent: the token's label
	// "claude-code" finds what waits for "Claude Code".
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": inYard, "base_rev": yv.Rev,
		"changes": []map[string]any{{"field": "waiting_on", "new": "Claude Code"}}}}}, nil)
	var sv ItemView
	robin.ok("GET", "/api/v1/items/"+inYard, nil, &sv)
	if got := strings.Join(sv.GiveAgents, ","); got != "yard-bot" {
		t.Errorf("offered for what already waits for Claude Code: %q", got)
	}
	var ag struct {
		Assistants []struct {
			Name    string
			Waiting int
		}
	}
	robin.ok("GET", "/api/v1/agents", nil, &ag)
	for _, x := range ag.Assistants {
		if x.Name == "claude-code" && x.Waiting != 2 {
			t.Errorf("claude-code has %d waiting, want 2", x.Waiting)
		}
	}
	// An agent is not a person: both spellings are off the People page, and
	// in Waiting for they stand under one heading, the agent's own name. What
	// waits for signals of one source stands under that source.
	sig := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Merge the fix", "area": yard})
	sig2 := robin.create("robin", map[string]any{"kind": "action", "state": "next", "title": "Merge the other fix", "area": yard})
	for id, key := range map[string]string{sig: "gerrit:5344", sig2: "gerrit:5345"} {
		var x ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &x)
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": x.Rev,
			"changes": []map[string]any{{"field": "waiting_on", "new": key}}}}}, nil)
	}
	var people []struct{ Name string }
	robin.ok("GET", "/api/v1/people", nil, &people)
	for _, p := range people {
		if core.SameAgent(p.Name, "claude-code") || strings.HasPrefix(p.Name, "gerrit") {
			t.Errorf("%q is listed among people", p.Name)
		}
	}
	var eng struct{ Items []Brief }
	robin.ok("GET", "/api/v1/engage?tab=waiting", nil, &eng)
	groups := map[string]int{}
	for _, b := range eng.Items {
		groups[b.Group]++
		if core.SameAgent(b.Whom, "claude-code") && !b.GroupAgent {
			t.Errorf("%q is not marked as an agent's", b.Title)
		}
	}
	if groups["claude-code"] != 2 || groups["gerrit"] != 2 || len(groups) != 2 {
		t.Errorf("groups in Waiting for: %v", groups)
	}
	// Clarify offers them under Who.
	var cap struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "look at the gutter"}, &cap)
	var w struct{ Session string }
	robin.ok("POST", "/api/v1/wizard/clarify/start", map[string]string{}, &w)
	var r struct {
		Done bool
		Step struct {
			Fields []struct {
				Key     string
				Options []struct{ Value, Text string }
			}
		}
	}
	robin.ok("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": "change", "values": map[string]string{"title": "Look at the gutter"}}, &r)
	offered := ""
	for _, f := range r.Step.Fields {
		for _, o := range f.Options {
			if f.Key == "who" && strings.HasPrefix(o.Value, "agent:") {
				offered += o.Text + ","
			}
		}
	}
	if offered != "claude-code,yard-bot," {
		t.Errorf("Who offers: %q", offered)
	}
	if code, body := robin.do("POST", "/api/v1/wizard/clarify/"+w.Session+"/step", map[string]any{"choice": "apply",
		"values": map[string]string{"title": "Look at the gutter", "area": house, "who": "agent:claude-code"}}, &r); code != 200 || !r.Done {
		t.Fatalf("apply: %d %s", code, body)
	}
	var cv ItemView
	robin.ok("GET", "/api/v1/items/"+cap.ID, nil, &cv)
	if cv.State != core.StWaiting || cv.WaitingOn != "claude-code" {
		t.Errorf("clarified: %s waiting for %q", cv.State, cv.WaitingOn)
	}
}

// TestNewAccount: an account with nothing but captures is new, and no
// longer once something was clarified.
func TestNewAccount(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	fresh := func() bool {
		var me struct{ New bool }
		robin.ok("GET", "/api/v1/me", nil, &me)
		return me.New
	}
	if !fresh() {
		t.Fatal("an empty account is not new")
	}
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "the tap drips"}, nil)
	if !fresh() {
		t.Error("the first capture ended it")
	}
	robin.create("robin", map[string]any{"kind": "area", "title": "Home"})
	if fresh() {
		t.Error("still new with an area")
	}
}

// TestCaptureForSomeone: a capture can go straight into the inbox of another
// user of the server. They find it marked as from the sender; the sender
// keeps a trashed record that says where it went; nothing ties the two. It is
// refused for someone who has no account, for oneself, and for text that may
// not be shared.
func TestCaptureForSomeone(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	var sent struct{ ID, Sent string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "the gate latch is loose\n\nSeen this morning.", "user": "jo"}, &sent)
	if sent.Sent == "" || sent.ID == "" {
		t.Fatalf("sent: %+v", sent)
	}
	var in struct{ Captures []Brief }
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Captures) != 1 || in.Captures[0].Title != "the gate latch is loose" || in.Captures[0].FromLink != "@robin" {
		t.Fatalf("jo's inbox: %+v", in.Captures)
	}
	var mine struct{ Captures []Brief }
	robin.ok("GET", "/api/v1/inbox", nil, &mine)
	if len(mine.Captures) != 0 {
		t.Errorf("it stayed in robin's inbox: %+v", mine.Captures)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+sent.ID, nil, &iv)
	if iv.State != core.StTrashed {
		t.Errorf("robin's record: %s", iv.State)
	}
	var me struct{ Recent []string }
	robin.ok("GET", "/api/v1/me", nil, &me)
	if len(me.Recent) != 1 || me.Recent[0] != "jo" {
		t.Errorf("whom robin captured for: %v", me.Recent)
	}
	// Jo clarifies it like any capture: it is theirs.
	var jv ItemView
	jo.ok("GET", "/api/v1/items/"+in.Captures[0].ID, nil, &jv)
	if jv.HandBack || jv.Source.Via != core.ViaSent {
		t.Errorf("jo's capture: hand back %v, source %+v", jv.HandBack, jv.Source)
	}
	for name, body := range map[string]map[string]any{
		"nobody":     {"text": "x", "user": "ghost"},
		"oneself":    {"text": "x", "user": "robin"},
		"two places": {"text": "x", "user": "jo", "space": "robin"},
	} {
		if code, _ := robin.do("POST", "/api/v1/capture", body, nil); code == 200 {
			t.Errorf("%s: accepted", name)
		}
	}
	jo.ok("GET", "/api/v1/inbox", nil, &in)
	if len(in.Captures) != 1 {
		t.Errorf("a refused capture arrived: %d in jo's inbox", len(in.Captures))
	}
}

// TestCaptureHeadline: a capture written as a headline, an empty line and a
// text has the text as its notes, without the headline again; lines that
// follow one another stay whole. The original keeps everything.
func TestCaptureHeadline(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	for _, c := range []struct{ text, title, body string }{
		{"Gate latch is loose\n\nSeen this morning.\n\n- it rattles", "Gate latch is loose", "Seen this morning.\n\n- it rattles"},
		{"tap in kitchen drips\nask the landlord", "tap in kitchen drips", "tap in kitchen drips\nask the landlord"},
		{"one line", "one line", ""},
	} {
		var cap struct{ ID string }
		robin.ok("POST", "/api/v1/capture", map[string]any{"text": c.text}, &cap)
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+cap.ID, nil, &iv)
		if iv.Title != c.title || iv.Body != c.body || iv.Original != c.text {
			t.Errorf("%q: title %q, body %q, original %q", c.text, iv.Title, iv.Body, iv.Original)
		}
	}
}

// TestNotesFilterPrefersTitle: filtering the notes by words lists a note
// with the words in its title before a newer one that has them in its text.
func TestNotesFilterPrefersTitle(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	robin.create("robin", map[string]any{"kind": "note", "title": "Fence repair plan", "body": "Posts first."})
	robin.create("robin", map[string]any{"kind": "note", "title": "Shopping", "body": "Nails for the fence repair."})
	robin.create("robin", map[string]any{"kind": "note", "title": "Repair log", "body": "The fence again."})
	var res struct{ Notes []Brief }
	robin.ok("GET", "/api/v1/notes?q=fence+repair", nil, &res)
	var titles []string
	for _, n := range res.Notes {
		titles = append(titles, n.Title)
	}
	if got := strings.Join(titles, "|"); got != "Fence repair plan|Repair log|Shopping" {
		t.Errorf("order: %s", got)
	}
}
