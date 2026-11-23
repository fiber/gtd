package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestProposeStructure(t *testing.T) {
	for _, c := range []struct{ name, answer, text, summary string }{
		{"the asked form", "SUMMARY: About the move.\n===\n## Move\n\nBoxes first.", "## Move\n\nBoxes first.", "About the move."},
		{"no summary", "===\n## Move\n\nBoxes first.\n", "## Move\n\nBoxes first.", ""},
		{"no separator", "## Move\n\nBoxes first.", "## Move\n\nBoxes first.", ""},
		{"a fence around it", "SUMMARY: x\n===\n```markdown\n## Move\n```", "## Move", "x"},
		{"windows line ends", "SUMMARY: x\r\n===\r\nBoxes.", "Boxes.", "x"},
	} {
		f := &fake{answers: []string{c.answer}}
		text, summary, err := ProposeStructure(context.Background(), f, "Moving  day", "Boxes first.")
		if err != nil || text != c.text || summary != c.summary {
			t.Errorf("%s: %q, %q, %v", c.name, text, summary, err)
		}
		if !strings.Contains(f.asked[0], "Title of the note: Moving day\n\nThe note:\n\nBoxes first.") || !strings.Contains(f.asked[0], "never its content") {
			t.Errorf("%s: asked %q", c.name, f.asked[0])
		}
	}
	if _, _, err := ProposeStructure(context.Background(), &fake{answers: []string{"SUMMARY: x\n===\n"}}, "t", "b"); err == nil {
		t.Error("an empty answer was taken")
	}
	if _, _, err := ProposeStructure(context.Background(), &fake{err: ErrUnavailable}, "t", "b"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a failing backend: %v", err)
	}
}

func TestNameClusters(t *testing.T) {
	groups := [][]string{{"Boat engine", "Engine reset"}, {}, {"Apple cake"}}
	f := &fake{answers: []string{"Here you go:\n```json\n[{\"n\":1,\"name\":\"Boat engine.\"},{\"n\":\"3\",\"name\":\"\\\"Baking\\\"\"},{\"n\":2,\"name\":\"Empty\"},{\"n\":7,\"name\":\"Nowhere\"},{\"n\":1}]\n```"}}
	names, err := NameClusters(context.Background(), f, groups)
	if err != nil || len(names) != 2 || names[0] != "Boat engine" || names[2] != "Baking" {
		t.Errorf("names: %v, %v", names, err)
	}
	if !strings.Contains(f.asked[0], "Group 1:\n- Boat engine\n- Engine reset\n\nGroup 3:\n- Apple cake") || strings.Contains(f.asked[0], "Group 2") {
		t.Errorf("asked: %q", f.asked[0])
	}
	if _, err := NameClusters(context.Background(), &fake{answers: []string{"no idea"}}, groups); err == nil {
		t.Error("an answer in no form was taken")
	}
	f = &fake{answers: []string{"[]"}}
	if names, err := NameClusters(context.Background(), f, [][]string{{}, {}}); err != nil || len(names) != 0 || len(f.asked) != 0 {
		t.Errorf("nothing to name: %v %v, asked %d", names, err, len(f.asked))
	}
}
