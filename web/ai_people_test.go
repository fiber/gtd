package web

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
)

// script is a stand-in backend that gives its answers in order and records
// what it was sent.
type script struct {
	mu      sync.Mutex
	local   bool
	answers []string
	asked   []string
}

func (m *script) Name() string { return "test-model" }
func (m *script) Local() bool  { return m.local }
func (m *script) Ask(_ context.Context, system, message string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, message)
	return m.answers[min(len(m.asked)-1, len(m.answers)-1)], nil
}
func (m *script) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.asked)
}

type personView struct {
	Name                          string
	Talked                        *time.Time
	Raise, Waiting, Owed, Changed []struct{ ID, Title, State string }
	Settle                        []string
}

func titlesOf(l []struct{ ID, Title, State string }) string {
	var out []string
	for _, x := range l {
		out = append(out, x.Title)
	}
	return strings.Join(out, " | ")
}

// TestPersonPage: the agenda with one person over all the user's spaces,
// whatever the case of the name; "we talked" and what changed since; and no
// way to another user's items through it.
func TestPersonPage(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	robin.ok("PUT", "/api/v1/spaces/robin/people", map[string]any{"people": []string{"Kim"}}, nil)
	raise := robin.create("robin", map[string]any{"kind": "action", "title": "Ask Kim about the dates", "context": "agenda:Kim"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Quote for the bathroom", "state": "waiting", "waiting_on": "kim"})
	robin.create("net", map[string]any{"kind": "action", "title": "Shared: waiting for KIM", "owner": "robin", "state": "waiting", "waiting_on": "KIM"})
	robin.create("net", map[string]any{"kind": "action", "title": "Dana reviews the plan", "owner": "dana", "delegated_by": "robin"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Something else"})
	jo.create("jo", map[string]any{"kind": "action", "title": "Jo's own Kim thing", "context": "anywhere", "state": "waiting", "waiting_on": "Kim"})

	var people []struct {
		Name                 string
		Raise, Waiting, Owed int
	}
	robin.ok("GET", "/api/v1/people", nil, &people)
	if len(people) < 2 || people[0].Name != "dana" && people[0].Name != "Kim" {
		t.Fatalf("people: %+v", people)
	}
	counts := map[string][3]int{}
	for _, p := range people {
		counts[p.Name] = [3]int{p.Raise, p.Waiting, p.Owed}
	}
	if counts["Kim"] != [3]int{1, 2, 0} || counts["dana"] != [3]int{0, 1, 0} || len(counts) != 2 {
		t.Errorf("counts: %v", counts)
	}

	var p personView
	robin.ok("GET", "/api/v1/people/KIM", nil, &p)
	if titlesOf(p.Raise) != "Ask Kim about the dates" || titlesOf(p.Waiting) != "Quote for the bathroom | Shared: waiting for KIM" ||
		len(p.Changed) != 0 || p.Talked != nil || len(p.Settle) != 3 {
		t.Fatalf("the page before talking: %+v", p)
	}
	// What dana owns is not the user's to tick.
	p = personView{}
	robin.ok("GET", "/api/v1/people/dana", nil, &p)
	if titlesOf(p.Waiting) != "Dana reviews the plan" || len(p.Settle) != 0 {
		t.Errorf("dana's page: %+v", p)
	}
	// Dana sees her side of it, and nothing of robin's own space.
	p = personView{}
	dana.ok("GET", "/api/v1/people/robin", nil, &p)
	if titlesOf(p.Owed) != "Dana reviews the plan" || len(p.Raise)+len(p.Waiting) != 0 {
		t.Errorf("dana's page about robin: %+v", p)
	}
	p = personView{}
	dana.ok("GET", "/api/v1/people/Kim", nil, &p)
	if len(p.Raise)+len(p.Waiting)+len(p.Owed) != 0 {
		t.Errorf("dana sees another user's agenda with Kim: %+v", p)
	}

	// "We talked today": from then on, what changes is listed.
	robin.ok("PUT", "/api/v1/people/kim/talked", map[string]any{}, nil)
	now = now.Add(time.Hour)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+raise, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": raise, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	p = personView{}
	robin.ok("GET", "/api/v1/people/Kim", nil, &p)
	if p.Talked == nil || titlesOf(p.Changed) != "Ask Kim about the dates" || len(p.Raise) != 0 {
		t.Errorf("after talking and settling one: %+v", p)
	}
	robin.ok("PUT", "/api/v1/people/Kim/talked", map[string]any{"clear": true}, nil)
	p = personView{}
	robin.ok("GET", "/api/v1/people/Kim", nil, &p)
	if p.Talked != nil || len(p.Changed) != 0 {
		t.Errorf("after forgetting the talk: %+v", p)
	}
}

// TestBriefAndAfterTalk: the briefing and the proposals after a talk use only
// spaces that allow the backend and change nothing; saving the talk is the
// user's own decision and works without any model.
func TestBriefAndAfterTalk(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	robin.ok("PUT", "/api/v1/spaces/robin/people", map[string]any{"people": []string{"Kim"}}, nil)
	robin.ok("PUT", "/api/v1/spaces/net/people", map[string]any{"people": []string{"kim"}}, nil)
	raise := robin.create("robin", map[string]any{"kind": "action", "title": "Ask Kim about the dates", "context": "agenda:Kim", "body": "the 12th or the 19th"})
	waiting := robin.create("robin", map[string]any{"kind": "action", "title": "Quote for the bathroom", "state": "waiting", "waiting_on": "Kim"})
	shared := robin.create("net", map[string]any{"kind": "action", "title": "Shared secret topic", "owner": "robin", "context": "agenda:kim"})
	theirs := robin.create("net", map[string]any{"kind": "action", "title": "Kim's own step", "owner": "dana", "delegated_by": "robin"})
	notes := "Kim confirmed the dates: the 12th works.\nThe quote arrived this morning. Robin sends the deposit by Friday."

	if code, body := robin.do("POST", "/api/v1/people/Kim/brief", map[string]any{}, nil); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("briefing without a backend: %d %s", code, body)
	}
	m := &script{answers: []string{"You are waiting for the **quote**. <script>x</script>"}}
	s.srv.AI = m
	// No space allows a cloud model: nothing is sent.
	if code, body := robin.do("POST", "/api/v1/people/Kim/brief", map[string]any{}, nil); code != 403 || !strings.Contains(body, "ai.policy") || m.calls() != 0 {
		t.Errorf("briefing against the policy: %d %s, %d calls", code, body, m.calls())
	}
	if code, body := robin.do("POST", "/api/v1/people/Kim/after", map[string]string{"notes": notes}, nil); code != 403 || !strings.Contains(body, "ai.policy") || m.calls() != 0 {
		t.Errorf("after-talk against the policy: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	var br struct {
		HTML    string
		Skipped int
	}
	robin.ok("POST", "/api/v1/people/kim/brief", map[string]any{}, &br)
	if !strings.Contains(br.HTML, "<strong>quote</strong>") || strings.Contains(br.HTML, "<script") || br.Skipped != 1 || m.calls() != 1 {
		t.Errorf("briefing: %+v, %d calls", br, m.calls())
	}
	if sent := m.asked[0]; !strings.Contains(sent, "Ask Kim about the dates") || !strings.Contains(sent, "the 12th or the 19th") || !strings.Contains(sent, "Language: English") ||
		strings.Contains(sent, "Shared secret topic") || strings.Contains(sent, raise) {
		t.Errorf("sent for the briefing:\n%s", sent)
	}
	// Nobody of that name: nothing to brief about, nothing sent.
	br.HTML = "x"
	robin.ok("POST", "/api/v1/people/Nobody/brief", map[string]any{}, &br)
	if br.HTML != "" || m.calls() != 1 {
		t.Errorf("briefing about nobody: %+v, %d calls", br, m.calls())
	}

	// After the talk: proposals only, with the passage each rests on.
	m.answers = []string{`[{"item":"R1","quote":"Kim confirmed the dates: the 12th works."},{"item":"W1","quote":"The quote arrived this morning."},{"item":"R2","quote":"The quote arrived this morning."}]`,
		`[{"who":"me","text":"Send the deposit by Friday","quote":"Robin sends the deposit by Friday."}]`}
	m.asked = nil
	var after struct {
		Settled []struct{ ID, Quote string }
		Lines   []struct{ Who, Text string }
		Skipped int
	}
	robin.ok("POST", "/api/v1/people/Kim/after", map[string]string{"notes": notes}, &after)
	if len(after.Settled) != 2 || after.Settled[0].ID != raise || after.Settled[1].ID != waiting || after.Skipped != 1 ||
		len(after.Lines) != 1 || after.Lines[0].Who != "me" || m.calls() != 2 {
		t.Fatalf("after the talk: %+v, %d calls", after, m.calls())
	}
	if sent := m.asked[0]; !strings.Contains(sent, "R1. Ask Kim about the dates") || !strings.Contains(sent, "W1. Quote for the bathroom") || strings.Contains(sent, "Shared secret topic") || strings.Contains(sent, "R2.") {
		t.Errorf("sent after the talk:\n%s", sent)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+raise, nil, &iv)
	if iv.State != core.StNext {
		t.Fatalf("a proposal changed the item: %s", iv.State)
	}

	// Saving is the user's: only what is theirs on this agenda can be ticked.
	for _, bad := range []string{theirs, "01NOPE"} {
		if code, _ := robin.do("POST", "/api/v1/people/Kim/talk", map[string]any{"notes": notes, "done": []string{bad}}, nil); code != 400 {
			t.Errorf("ticking %s: %d", bad, code)
		}
	}
	s.srv.AI = nil
	var saved struct {
		Note string
		Done int
	}
	robin.ok("POST", "/api/v1/people/Kim/talk", map[string]any{"notes": notes, "done": []string{raise, waiting, raise},
		"lines": []map[string]string{{"who": "me", "text": "Send the deposit by Friday"}}}, &saved)
	if saved.Done != 2 || saved.Note == "" {
		t.Fatalf("saving the talk: %+v", saved)
	}
	for _, id := range []string{raise, waiting} {
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		if iv.State != core.StDone {
			t.Errorf("%s after saving: %s", id, iv.State)
		}
	}
	robin.ok("GET", "/api/v1/items/"+shared, nil, &iv)
	if iv.State != core.StNext {
		t.Errorf("an item that was not ticked: %s", iv.State)
	}
	robin.ok("GET", "/api/v1/items/"+saved.Note, nil, &iv)
	if iv.Kind != core.KindNote || iv.Space != "robin" || !strings.HasPrefix(iv.Title, "Talk with Kim") || !strings.Contains(iv.Body, "the 12th works") ||
		!strings.Contains(iv.Body, "## Action items\n\n- [ ] Me: Send the deposit by Friday") || iv.Tasks != 1 {
		t.Errorf("the note of the talk: %q\n%s", iv.Title, iv.Body)
	}
	var p personView
	robin.ok("GET", "/api/v1/people/Kim", nil, &p)
	if p.Talked == nil || titlesOf(p.Raise) != "Shared secret topic" || len(p.Waiting) != 0 {
		t.Errorf("the page after the talk: %+v", p)
	}
	// Only "we talked", nothing else: no note is made.
	saved.Note = ""
	robin.ok("POST", "/api/v1/people/Lee/talk", map[string]any{}, &saved)
	if saved.Note != "" || saved.Done != 0 {
		t.Errorf("an empty talk: %+v", saved)
	}
}

// TestNudge: a follow-up is drafted for what the user waits for, from the
// item and its thread, where the space allows it. Nothing is stored.
func TestNudge(t *testing.T) {
	s := newSite(t)
	robin, dana := s.login("robin"), s.login("dana")
	waiting := robin.create("robin", map[string]any{"kind": "action", "title": "Quote for the bathroom", "state": "waiting", "waiting_on": "Kim", "body": "needed by Friday"})
	next := robin.create("robin", map[string]any{"kind": "action", "title": "Water the plants"})
	given := robin.create("net", map[string]any{"kind": "action", "title": "Review the plan", "owner": "dana", "delegated_by": "robin"})
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": waiting, "payload": map[string]string{"body": "asked on Monday"}}}}, nil)
	var iv ItemView
	can := func(c *client, id string) bool {
		iv = ItemView{}
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv.CanNudge
	}
	if !can(robin, waiting) || can(robin, next) || !can(robin, given) || can(dana, given) {
		t.Error("which items offer a follow-up is wrong")
	}
	m := &script{answers: []string{"  Hi Kim, where does the quote stand? I need it by Friday.  "}}
	s.srv.AI = m
	if code, body := robin.do("POST", "/api/v1/items/"+waiting+"/nudge", map[string]any{}, nil); code != 403 || !strings.Contains(body, "ai.policy") {
		t.Errorf("against the policy: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	var res struct{ Text string }
	robin.ok("POST", "/api/v1/items/"+waiting+"/nudge", map[string]any{}, &res)
	if res.Text != "Hi Kim, where does the quote stand? I need it by Friday." || m.calls() != 1 {
		t.Fatalf("draft: %q, %d calls", res.Text, m.calls())
	}
	for _, want := range []string{"Waiting for: Kim", "Quote for the bathroom", "needed by Friday", "- asked on Monday"} {
		if !strings.Contains(m.asked[0], want) {
			t.Errorf("the request lacks %q:\n%s", want, m.asked[0])
		}
	}
	if code, _ := robin.do("POST", "/api/v1/items/"+next+"/nudge", map[string]any{}, nil); code != 400 {
		t.Errorf("a follow-up for what is not waited for: %d", code)
	}
	if code, _ := s.login("jo").do("POST", "/api/v1/items/"+waiting+"/nudge", map[string]any{}, nil); code != 404 {
		t.Errorf("another user's item: %d", code)
	}
	var comments []struct{ Body string }
	robin.ok("GET", "/api/v1/items/"+waiting+"/comments", nil, &comments)
	if len(comments) != 1 {
		t.Errorf("the draft was stored: %+v", comments)
	}
}
