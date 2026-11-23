package ai

import (
	"context"
	"maps"
	"strings"
	"testing"
)

// TestSuggestClarifyDates: a forwarded mail's deadline is proposed only as a
// day from today on that the mail itself states; the model is told the date.
func TestSuggestClarifyDates(t *testing.T) {
	mail := "Signed form needed\n\nFrom: Kim Example <kim@example.org>\nDate: Mon, 16 Nov 2026 09:12:00 +0100\n\n" +
		"Hello Robin,\n\nplease send me the signed form by Friday\nat the latest. A call next week would be nice.\n\nKim"
	today := "2026-11-23"
	for _, c := range []struct {
		name, answer string
		want         map[string]string
	}{
		{"a hard deadline with its passage",
			`{"kind":"action","action":"Send Kim the signed form","due":"2026-11-27","target":"","deadline_quote":"please send me the signed form by Friday at the latest."}`,
			map[string]string{"kind": "action", "action": "Send Kim the signed form", "due": "2026-11-27"}},
		{"a wish is a target",
			`{"kind":"action","action":"Call Kim","target":"2026-12-02","deadline_quote":"A call next week would be nice."}`,
			map[string]string{"kind": "action", "action": "Call Kim", "target": "2026-12-02"}},
		{"the same day twice is the hard one",
			`{"kind":"action","action":"Send Kim the signed form","due":"2026-11-27","target":"2026-11-27","deadline_quote":"by Friday"}`,
			map[string]string{"kind": "action", "action": "Send Kim the signed form", "due": "2026-11-27"}},
		{"no passage, no date",
			`{"kind":"action","action":"Send Kim the signed form","due":"2026-11-27","deadline_quote":""}`,
			map[string]string{"kind": "action", "action": "Send Kim the signed form"}},
		{"a passage the mail does not have",
			`{"kind":"action","action":"Send Kim the signed form","due":"2026-11-27","deadline_quote":"due on 27 November"}`,
			map[string]string{"kind": "action", "action": "Send Kim the signed form"}},
		{"a day that has passed, taken from the mail's date line",
			`{"kind":"action","action":"Send Kim the signed form","due":"2026-11-20","deadline_quote":"by Friday"}`,
			map[string]string{"kind": "action", "action": "Send Kim the signed form"}},
		{"not a date",
			`{"kind":"action","action":"Send Kim the signed form","due":"Friday","target":"27.11.2026","deadline_quote":"by Friday"}`,
			map[string]string{"kind": "action", "action": "Send Kim the signed form"}},
		{"today still counts",
			`{"kind":"action","action":"Send Kim the signed form","due":"2026-11-23","deadline_quote":"by Friday"}`,
			map[string]string{"kind": "action", "action": "Send Kim the signed form", "due": "2026-11-23"}},
	} {
		f := &fake{answers: []string{c.answer}}
		got, err := SuggestClarify(context.Background(), f, mail, today, []string{"calls"}, nil)
		if err != nil || !maps.Equal(got, c.want) {
			t.Errorf("%s: got %v %v, want %v", c.name, got, err, c.want)
		}
		if msg := f.asked[0]; !strings.Contains(msg, "Today: 2026-11-23, a Monday") || !strings.Contains(msg, "deadline_quote") || !strings.Contains(msg, "forwarded mail") {
			t.Errorf("%s: the model is not told the date or the rules:\n%s", c.name, msg)
		}
	}
}
