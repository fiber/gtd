package ai

import (
	"context"
	"strings"
	"testing"
)

func TestCheckWording(t *testing.T) {
	for _, c := range []struct {
		name, answer string
		want         Wording
		bad          bool
	}{
		{"fits", "FITS: yes\nWHY: It names a finished result.\nTITLE: Kitchen renovated", Wording{Fits: true, Why: "It names a finished result."}, false},
		{"a proposal", "**FITS:** no\nWHY: A topic, not a result.\nTITLE: \"Kitchen is\nrenovated\"", Wording{Why: "A topic, not a result.", Title: "Kitchen is"}, false},
		{"no, but the same title", "FITS: no\nWHY: Unclear what is meant.\nTITLE: kitchen", Wording{Why: "Unclear what is meant."}, false},
		{"something else", "I think it is fine.", Wording{}, true},
	} {
		f := &fake{answers: []string{c.answer}}
		got, err := CheckWording(context.Background(), f, true, "Kitchen", "")
		if (err != nil) != c.bad || got != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, got, err, c.want)
		}
	}
	f := &fake{answers: []string{"FITS: yes\nWHY: ok\nTITLE: x"}}
	CheckWording(context.Background(), f, false, "Call\nKim", "Move the office")
	if msg := f.asked[0]; !strings.Contains(msg, "This is an action.\nIt belongs to the project: Move the office\nTitle: Call Kim") {
		t.Errorf("the message:\n%s", msg[strings.Index(msg, "---"):])
	}
}
