package web

import (
	"context"
	"github.com/fiber/gtd/core"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/embed"
)

// TestAskNotes: a question is answered from the asking user's notes, with
// the notes named; only notes of the user's spaces are found, only spaces
// that allow the backend are sent, and without the index or without a
// relevant note nothing is sent at all.
func TestAskNotes(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	type answer struct {
		State   string
		HTML    string
		Sources []struct {
			N         int
			ID, Title string
		}
		Skipped int
	}
	ask := func(c *client, q string) (int, string, answer) {
		var a answer
		code, body := c.do("POST", "/api/v1/ask", map[string]string{"question": q}, &a)
		return code, body, a
	}
	if code, body, _ := ask(robin, "When is the van booked?"); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("without a backend: %d %s", code, body)
	}
	m := &script{answers: []string{"The van is booked for the 12th [1][9]. <b>bold</b>"}}
	s.srv.AI = m
	// No similarity index: it says so, and asks nobody.
	if code, _, a := ask(robin, "When is the van booked?"); code != 200 || a.State != embed.StateOff || a.HTML != "" || m.calls() != 0 {
		t.Errorf("without the index: %d %+v, %d calls", code, a, m.calls())
	}

	van := robin.create("robin", map[string]any{"kind": "note", "title": "Moving day", "body": "Boxes are in the cellar.\n\nThe van is booked for the 12th, pick up at eight."})
	robin.create("robin", map[string]any{"kind": "note", "title": "Apple cake recipe", "body": "Flour, butter, apples."})
	robin.create("robin", map[string]any{"kind": "action", "title": "Return the van after the move"})
	robin.create("net", map[string]any{"kind": "note", "title": "Team van rules", "body": "The team van is booked through the office."})
	jo.create("jo", map[string]any{"kind": "note", "title": "Jo's van secret", "body": "The van is booked for Jo's surprise."})
	svc := embed.New(s.st, wordEmbedder{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	svc.Start(ctx)
	s.srv.Embed = svc
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if st := svc.Status(); st.State == embed.StateOK && st.Queued == 0 && st.Vectors == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("index did not build: %+v", svc.Status())
		}
	}

	// Nothing allows a cloud model: the notes are found, none is sent.
	if code, _, a := ask(robin, "When is the van booked?"); code != 200 || a.State != embed.StateOK || a.HTML != "" || a.Skipped == 0 || m.calls() != 0 {
		t.Errorf("no space allows it: %d %+v, %d calls", code, a, m.calls())
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	code, _, a := ask(robin, "When is the van booked?")
	if code != 200 || m.calls() != 1 || len(a.Sources) != 1 || a.Sources[0].N != 1 || a.Sources[0].ID != van || a.Skipped != 1 ||
		!strings.Contains(a.HTML, "booked for the 12th [1].") || strings.Contains(a.HTML, "[9]") || strings.Contains(a.HTML, "<b>") {
		t.Fatalf("answer: %d %+v, %d calls", code, a, m.calls())
	}
	sent := m.asked[0]
	if !strings.Contains(sent, "The question: When is the van booked?") || !strings.Contains(sent, `[1] From the note "Moving day", written 20`) ||
		!strings.Contains(sent, "The van is booked for the 12th") || strings.Contains(sent, "Jo's") || strings.Contains(sent, "Team van") ||
		strings.Contains(sent, "Return the van") || strings.Contains(sent, van) {
		t.Errorf("sent to the model:\n%s", sent)
	}
	// The model finds no answer in the passages: no answer, no sources.
	m.answers = []string{"NONE"}
	if code, _, a := ask(robin, "Which van colour?"); code != 200 || a.HTML != "" || len(a.Sources) != 0 {
		t.Errorf("no answer in the notes: %d %+v", code, a)
	}
	// Nothing close to the question: the model is not asked.
	n := m.calls()
	if code, _, a := ask(robin, "zzz qqq xxx"); code != 200 || a.HTML != "" || m.calls() != n {
		t.Errorf("nothing found: %d %+v, %d calls", code, a, m.calls()-n)
	}
	for _, bad := range []string{"", " ", strings.Repeat("x", 1001)} {
		if code, _, _ := ask(robin, bad); code != 400 {
			t.Errorf("question of %d characters: %d", len(bad), code)
		}
	}
	// A note that was put away is history: it is not asked about.
	var arch ItemView
	robin.ok("GET", "/api/v1/items/"+van, nil, &arch)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": van, "base_rev": arch.Rev,
		"changes": []map[string]any{{"field": "state", "new": "archived"}}}}}, nil)
	before := m.calls()
	if code, _, a := ask(robin, "When is the van booked?"); code != 200 || len(a.Sources) != 0 {
		t.Errorf("an archived note was used: %d %+v", code, a)
	} else if m.calls() != before {
		for _, sent := range m.asked[before:] {
			if strings.Contains(sent, "booked for the 12th") {
				t.Errorf("an archived note was sent to the model:\n%s", sent)
			}
		}
	}
}

func TestPassage(t *testing.T) {
	body := "# Moving day\n\nBoxes are in the cellar.\n\n## Transport\n\nThe van is booked for the 12th, pick up at eight."
	for _, c := range []struct{ question, want string }{
		{"When is the van booked?", "The van is booked"},
		{"where are the boxes", "Boxes are in the cellar"},
		{"something unrelated", "Moving day"},
	} {
		if got := passage(body, c.question); !strings.Contains(got, c.want) {
			t.Errorf("passage for %q = %q, want it to contain %q", c.question, got, c.want)
		}
	}
	if got := passage("", "x"); got != "" {
		t.Errorf("passage of an empty note = %q", got)
	}
	if got := passage(strings.Repeat("word ", 2000), "word"); len([]rune(got)) > askPassage+1 {
		t.Errorf("a long passage is not cut: %d", len([]rune(got)))
	}
}

// TestAskSkipsSameText: two notes with the same text take one place among
// what the model is given, and the answer says that one was left out.
func TestAskSkipsSameText(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	m := &script{answers: []string{"At eight [1]."}}
	s.srv.AI = m
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	robin.create("robin", map[string]any{"kind": "note", "title": "Moving day", "body": "The van is booked for the 12th, pick up at eight."})
	robin.create("robin", map[string]any{"kind": "note", "title": "Moving day (copy)", "body": "The van is  booked for the 12th, pick up at EIGHT."})
	robin.create("robin", map[string]any{"kind": "note", "title": "Van hire", "body": "The van costs sixty a day and is booked by phone."})
	s.index(3)
	var a struct {
		Sources []struct{ Title string }
		Same    int
	}
	robin.ok("POST", "/api/v1/ask", map[string]string{"question": "When is the van booked?"}, &a)
	if a.Same != 1 || len(a.Sources) == 0 || m.calls() != 1 || strings.Count(strings.ToLower(m.asked[0]), "pick up at eight") != 1 || !strings.Contains(m.asked[0], "sixty a day") {
		t.Errorf("same %d, sources %+v, sent: %s", a.Same, a.Sources, m.asked)
	}
}

// TestAskInThread: a question to the model in an item's thread. The question
// is the user's comment; the answer is a comment marked as the model's, with
// a notice. The model gets the item, its project, the thread and related
// notes, but nothing its restriction keeps from it; a restricted item is
// refused before anything is written.
func TestAskInThread(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	m := &script{answers: []string{"Use the long ladder; the note 'Ladders' says it is in the shed."}}
	s.srv.AI = m
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Gutters", "body": "Both sides before winter."})
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Clean the north gutter", "project": p})
	robin.create("robin", map[string]any{"kind": "note", "title": "Ladders", "body": "The long ladder for the gutter is in the shed."})
	robin.create("robin", map[string]any{"kind": "note", "title": "Secret ladder", "body": "The gutter ladder code is 4711.", "restrict": "no_ai"})
	secret := robin.create("robin", map[string]any{"kind": "action", "title": "Private thing", "restrict": "no_ai"})
	s.index(5)
	if code, body := robin.do("POST", "/api/v1/items/"+secret+"/ai", map[string]string{"question": "what now?"}, nil); code != 403 || m.calls() != 0 {
		t.Errorf("a no-AI item: %d %s, %d calls", code, body, m.calls())
	}
	robin.ok("POST", "/api/v1/items/"+a+"/ai", map[string]string{"question": "@ai which ladder do I need?"}, nil)
	var thread []struct {
		Body, From string
		AI         bool `json:"ai"`
	}
	for deadline := time.Now().Add(5 * time.Second); len(thread) < 2 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		thread = nil
		robin.ok("GET", "/api/v1/items/"+a+"/comments", nil, &thread)
	}
	if len(thread) != 2 || thread[0].Body != "@ai which ladder do I need?" || thread[0].AI || !thread[1].AI || thread[1].From != "✦ test-model" || !strings.Contains(thread[1].Body, "long ladder") {
		t.Fatalf("thread: %+v", thread)
	}
	sent := m.asked[0]
	for _, want := range []string{"The item (action): Clean the north gutter", "Both sides before winter.", `From the note "Ladders"`, "The question: which ladder do I need?"} {
		if !strings.Contains(sent, want) {
			t.Errorf("the model was not given %q: %s", want, sent)
		}
	}
	if strings.Contains(sent, "4711") || strings.Contains(sent, "Secret") {
		t.Errorf("the model was given a no-AI note: %s", sent)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if len(iv.Notices) != 1 || iv.Notices[0].From != "✦ test-model" || iv.State != core.StNext {
		t.Errorf("notice %+v, state %s", iv.Notices, iv.State)
	}
}
