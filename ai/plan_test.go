package ai

import (
	"context"
	"strings"
	"testing"
)

// TestSuggestSteps: steps come back in order, one line each, without what
// the project already has, and with only the offered labels.
func TestSuggestSteps(t *testing.T) {
	f := &fake{answers: []string{"```json\n" + `[
		{"title":"Ask Kim which\ndates work","context":"calls","time":"15m","energy":"low"},
		{"title":"measure the rooms.","context":"home","time":"1h","energy":"med"},
		{"title":"Order the boxes","context":"moon","time":"3h","energy":"max"},
		{"title":"ask kim which dates work","context":"","time":"","energy":""},
		{"title":"Book the van!","context":"","time":"","energy":""},
		{"title":"  ","context":"","time":"","energy":""},
		{"title":"Pack the kitchen","context":"home","time":"2h+","energy":"high"}]` + "\n```", "sorry", "[]"}}
	pr := Project{Title: "Move the\noffice", Body: "We move in March.", Open: []string{"Measure the rooms"}, Done: []string{"Book the van"}}
	got, err := SuggestSteps(context.Background(), f, pr, []string{"calls", "home"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Step{{"Ask Kim which dates work", "calls", "15m", "low"}, {"Order the boxes", "", "", ""}, {"Pack the kitchen", "home", "2h+", "high"}}
	if len(got) != len(want) {
		t.Fatalf("steps: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("step %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	msg := f.asked[0]
	for _, part := range []string{"Project: Move the office", "Already done:\n- Book the van", "Already planned:\n- Measure the rooms", "Places: calls, home", "We move in March."} {
		if !strings.Contains(msg, part) {
			t.Errorf("the message lacks %q:\n%s", part, msg)
		}
	}
	if _, err := SuggestSteps(context.Background(), f, pr, nil); err == nil {
		t.Error("an answer that is no list was accepted")
	}
	if got, err := SuggestSteps(context.Background(), f, Project{Title: "x"}, nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("nothing to propose: %v %v", got, err)
	}
	if msg := f.asked[2]; !strings.Contains(msg, "Already done:\n(nothing)") || strings.Contains(msg, "The project's notes:") {
		t.Errorf("the message for an empty project:\n%s", msg)
	}
	// Never more than eight.
	many := "["
	for i := 0; i < 12; i++ {
		many += `{"title":"Step ` + string(rune('a'+i)) + `"},`
	}
	f.answers = []string{strings.TrimRight(many, ",") + "]"}
	if got, _ := SuggestSteps(context.Background(), f, Project{Title: "x"}, nil); len(got) != maxSteps {
		t.Errorf("%d steps passed on", len(got))
	}
}

// TestSuggestDecisions: only decisions that exist for an entry's reason
// come back, for entries that were asked about; the model sees numbers.
func TestSuggestDecisions(t *testing.T) {
	allowed := map[string][]string{"waiting": {"nudge", "drop", "keep"}, "stuck": {"next_step", "someday", "done", "drop"}}
	f := &fake{answers: []string{`[{"n":1,"decision":"nudge","text":"Three weeks\nis long."},
		{"n":"2","decision":"next_step","text":"Ask Kim for the floor plan"},
		{"n":3,"decision":"next_step","text":"does not exist for waiting"},
		{"n":4,"decision":"explode","text":""},
		{"n":9,"decision":"drop"},
		{"n":"x","decision":"drop"}]`, "no"}}
	entries := []StaleEntry{
		{ID: "01A", Reason: "waiting", Title: "Quote for the bathroom", Project: "Bathroom", Who: "Kim", Days: 21},
		{ID: "01B", Reason: "stuck", Title: "Move the office", Days: 3},
		{ID: "01C", Reason: "waiting", Title: "Answer from the landlord", Days: 9},
		{ID: "01D", Reason: "stuck", Title: "Garden", Days: 40},
	}
	got, err := SuggestDecisions(context.Background(), f, entries, allowed)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["01A"] != (Decision{"nudge", "Three weeks is long."}) || got["01B"] != (Decision{"next_step", "Ask Kim for the floor plan"}) {
		t.Errorf("decisions: %+v", got)
	}
	msg := f.asked[0]
	if strings.Contains(msg, "01A") || !strings.Contains(msg, "1. [waiting] Quote for the bathroom (project: Bathroom) (waiting for: Kim), 21 days without a change") ||
		!strings.Contains(msg, "2. [stuck] Move the office, 3 days without a change") {
		t.Errorf("message:\n%s", msg)
	}
	if _, err := SuggestDecisions(context.Background(), f, entries, allowed); err == nil {
		t.Error("an answer that is no list was accepted")
	}
	if got, err := SuggestDecisions(context.Background(), f, nil, allowed); err != nil || len(got) != 0 || len(f.asked) != 2 {
		t.Errorf("nothing to ask: %v %v, %d requests", got, err, len(f.asked))
	}
	// A text that is too long is dropped, the decision stays.
	f.answers = []string{`[{"n":1,"decision":"keep","text":"` + strings.Repeat("long ", 60) + `"}]`}
	if got, _ := SuggestDecisions(context.Background(), f, entries[:1], allowed); got["01A"] != (Decision{Decision: "keep"}) {
		t.Errorf("a long text: %+v", got)
	}
}
