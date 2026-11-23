package ai

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestBriefAndNudge: the model sees titles and notes, in the asked language,
// and what it writes is passed on as text.
func TestBriefAndNudge(t *testing.T) {
	f := &fake{answers: []string{"  You are still waiting for the quote.  ", " Hi Kim, where does the quote stand? "}}
	got, err := Brief(context.Background(), f, "Kim", "German", Agenda{
		Raise:   []Line{{Title: "Ask about\nthe dates"}},
		Waiting: []Line{{Title: "Quote for the bathroom", Note: "waiting since Nov 3"}},
	})
	if err != nil || got != "You are still waiting for the quote." {
		t.Fatalf("brief: %q %v", got, err)
	}
	msg := f.asked[0]
	for _, want := range []string{"Language: German", "The person: Kim", "- Ask about the dates\n", "- Quote for the bathroom (waiting since Nov 3)"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the briefing request lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "They are waiting") || strings.Contains(msg, "Changed since") {
		t.Errorf("empty lists were sent:\n%s", msg)
	}

	got, err = DraftNudge(context.Background(), f, Nudge{Title: "Quote for the bathroom", Who: "Kim", Body: "needed by Friday", Thread: []string{"asked on Monday"}})
	if err != nil || got != "Hi Kim, where does the quote stand?" {
		t.Fatalf("nudge: %q %v", got, err)
	}
	for _, want := range []string{"Waiting for: Kim", "The item: Quote for the bathroom", "needed by Friday", "- asked on Monday"} {
		if !strings.Contains(f.asked[1], want) {
			t.Errorf("the nudge request lacks %q:\n%s", want, f.asked[1])
		}
	}
}

// TestAfterTalk: only listed items with a passage that is in the notes come back.
func TestAfterTalk(t *testing.T) {
	notes := "Kim confirmed the dates: the 12th works.\nThe quote arrived this morning. The colour is still open."
	f := &fake{answers: []string{"```json\n" + `[{"item":"R1","quote":"Kim confirmed the dates: the 12th works."},
		{"item":"r2","quote":"The colour was decided."},
		{"item":"W1","quote":"The quote arrived this morning."},
		{"item":"W1","quote":"The quote arrived this morning."},
		{"item":"W7","quote":"The quote arrived this morning."},
		{"item":"R1x","quote":"Kim confirmed the dates: the 12th works."},
		{"item":"X1","quote":"The colour is still open."}]` + "\n```", "nope"}}
	raise := []Line{{Title: "Ask about the dates"}, {Title: "Decide the colour"}}
	waiting := []Line{{Title: "Quote for the bathroom"}}
	raised, answered, err := AfterTalk(context.Background(), f, "Kim", notes, raise, waiting)
	if err != nil || len(raised) != 1 || raised[0].Index != 0 || len(answered) != 1 || answered[0].Index != 0 || answered[0].Quote != "The quote arrived this morning." {
		t.Fatalf("raised %+v answered %+v err %v", raised, answered, err)
	}
	if msg := f.asked[0]; !strings.Contains(msg, "R2. Decide the colour") || !strings.Contains(msg, "W1. Quote for the bathroom") || !strings.Contains(msg, notes) {
		t.Errorf("message:\n%s", msg)
	}
	if _, _, err := AfterTalk(context.Background(), f, "Kim", notes, raise, waiting); err == nil {
		t.Error("an answer that is no list was accepted")
	}
	// Nothing to compare, nothing to ask.
	if r, a, err := AfterTalk(context.Background(), f, "Kim", notes, nil, nil); err != nil || r != nil || a != nil || len(f.asked) != 2 {
		t.Errorf("no items: %v %v %v, %d requests", r, a, err, len(f.asked))
	}
}

// TestAnswer: an answer names its passages; numbers that name none go, and
// an answer without a source is no answer.
func TestAnswer(t *testing.T) {
	passages := []Passage{{Title: "Site visit", Text: "The van is booked for the 12th."}, {Title: "Call notes", Text: "Kim brings the boxes."}}
	f := &fake{answers: []string{"The van is booked for the 12th [1][5]. Kim brings the boxes [2].", "NONE.", "Vans are useful.", "It is the 12th [9]."}}
	text, cited, err := Answer(context.Background(), f, "When is the van\nbooked?", passages)
	if err != nil || text != "The van is booked for the 12th [1]. Kim brings the boxes [2]." || !slices.Equal(cited, []int{1, 2}) {
		t.Fatalf("answer %q cited %v err %v", text, cited, err)
	}
	if msg := f.asked[0]; !strings.Contains(msg, "The question: When is the van booked?") || !strings.Contains(msg, `[2] From the note "Call notes":`) {
		t.Errorf("message:\n%s", msg)
	}
	for _, why := range []string{"the model found nothing", "no source named", "only a source that does not exist"} {
		if text, cited, err := Answer(context.Background(), f, "q", passages); err != nil || text != "" || cited != nil {
			t.Errorf("%s: %q %v %v", why, text, cited, err)
		}
	}
	if text, _, err := Answer(context.Background(), f, "q", nil); err != nil || text != "" || len(f.asked) != 4 {
		t.Errorf("no passages: %q %v, %d requests", text, err, len(f.asked))
	}
}
