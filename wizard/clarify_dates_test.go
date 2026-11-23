package wizard

import (
	"testing"

	"github.com/fiber/gtd/core"
)

// TestClarifyProposedDates: a day the capture states is offered at "due" or
// "target" while it is still ahead, chooses nothing, and is taken with the
// rest by "take all" where the kind has a step to date.
func TestClarifyProposedDates(t *testing.T) {
	today := "2026-11-23"
	for _, c := range []struct {
		name     string
		proposed map[string]string
		values   map[string]string // the panel before
		offered  map[string]string // field → the day offered there
		taken    map[string]string // due and target after "take all" ("" = left as it was)
	}{
		{"a hard deadline", map[string]string{"due": "2026-11-27"}, nil,
			map[string]string{"due": "2026-11-27"}, map[string]string{"due": "2026-11-27", "target": ""}},
		{"a wish", map[string]string{"target": "2026-12-02"}, nil,
			map[string]string{"target": "2026-12-02"}, map[string]string{"due": "", "target": "2026-12-02"}},
		{"both", map[string]string{"due": "2026-12-04", "target": "2026-11-30"}, nil,
			map[string]string{"due": "2026-12-04", "target": "2026-11-30"}, map[string]string{"due": "2026-12-04", "target": "2026-11-30"}},
		{"today still counts", map[string]string{"due": today}, nil,
			map[string]string{"due": today}, map[string]string{"due": today, "target": ""}},
		{"a day that has passed since it was proposed", map[string]string{"due": "2026-11-20", "target": "2026-11-22"}, nil,
			map[string]string{}, map[string]string{"due": "", "target": ""}},
		{"not a day", map[string]string{"due": "Friday", "target": "27.11.2026"}, nil,
			map[string]string{}, map[string]string{"due": "", "target": ""}},
		{"only due and target take a day", map[string]string{"defer_until": "2026-12-01", "project_target": "2026-12-01"}, nil,
			map[string]string{}, map[string]string{"due": "", "target": ""}},
		{"the user's own day is already there", map[string]string{"due": "2026-11-27"}, map[string]string{"due": "2026-11-27"},
			map[string]string{}, map[string]string{"due": "2026-11-27", "target": ""}},
		{"the user's own day gives way only to take all", map[string]string{"due": "2026-11-27"}, map[string]string{"due": "2026-12-24"},
			map[string]string{"due": "2026-11-27"}, map[string]string{"due": "2026-11-27", "target": ""}},
		{"a new project: the day is its first step's", map[string]string{"kind": "project", "action": "Ask Kim", "due": "2026-11-27"}, map[string]string{"kind": "project"},
			map[string]string{"due": "2026-11-27"}, map[string]string{"due": "2026-11-27", "target": ""}},
		{"a reference has no step to date", map[string]string{"kind": "reference", "due": "2026-11-27"}, map[string]string{"kind": "reference"},
			map[string]string{}, map[string]string{"due": "", "target": ""}},
	} {
		env := Env{Space: &core.Space{ID: "robin"}, Today: today, Proposed: c.proposed}
		cl := StartClarify(&core.Item{ID: "01A", Title: "the form", Original: "the form"})
		for k, v := range c.values {
			cl.Values[k] = v
		}
		before := map[string]string{"due": cl.Values["due"], "target": cl.Values["target"]}
		step := cl.Step(env)
		offered := map[string]string{}
		for _, f := range step.Fields {
			if f.Type != "date" {
				continue
			}
			for _, o := range f.Suggest {
				offered[f.Key] = o.Value
			}
			if f.Value != before[f.Key] && (f.Key == "due" || f.Key == "target") {
				t.Errorf("%s: the proposal chose %s = %q", c.name, f.Key, f.Value)
			}
		}
		if len(offered) != len(c.offered) {
			t.Errorf("%s: offered %v, want %v", c.name, offered, c.offered)
		}
		for k, want := range c.offered {
			if offered[k] != want {
				t.Errorf("%s: offered %v, want %v", c.name, offered, c.offered)
			}
		}
		if len(c.offered) > 0 && step.Data["proposed"] != true {
			t.Errorf("%s: a day is offered, and the panel does not say there is something to take", c.name)
		}
		got := cl.Take(env, cl.Values)
		for k, want := range c.taken {
			if want == "" {
				want = before[k]
			}
			if got[k] != want {
				t.Errorf("%s: after take all %s = %q, want %q", c.name, k, got[k], want)
			}
		}
	}
}

// TestClarifyTakenDateIsSaved: a day taken from a proposal is an answer like
// any other: applying the panel makes an action with that deadline.
func TestClarifyTakenDateIsSaved(t *testing.T) {
	env := Env{Space: &core.Space{ID: "robin"}, Spaces: []Ref{{ID: "robin"}}, Today: "2026-11-23",
		Proposed: map[string]string{"action": "Send Kim the signed form", "due": "2026-11-27"}}
	cl := StartClarify(&core.Item{ID: "01A", Rev: 1, Title: "Signed form needed", Original: "Signed form needed"})
	values := cl.Take(env, cl.Values)
	n := 0
	_, ops, done, err := cl.Next(env, Input{Choice: "apply", Values: values}, func() string { n++; return "id" + string(rune('0'+n)) })
	if err != nil || !done {
		t.Fatalf("apply: done %v, %v", done, err)
	}
	found := false
	for _, op := range ops {
		for _, ch := range op.Changes {
			if ch.Field == "due" && string(ch.New) == `"2026-11-27"` {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("no op sets the deadline: %+v", ops)
	}
}
