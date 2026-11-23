package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPlanSteps: new steps form a chain behind the ends of the plan as it
// stands, and every op they become is accepted by Apply.
func TestPlanSteps(t *testing.T) {
	steps := func(titles ...string) []NewStep {
		var out []NewStep
		for _, s := range titles {
			out = append(out, NewStep{Title: s})
		}
		return out
	}
	for _, c := range []struct {
		name  string
		setup []Item // besides project "p"
		steps []NewStep
		want  string // per new step: title/state<blockers
	}{
		{"an empty project: the first is next", nil, steps("a", "b", "c"),
			"a/next< b/planned<a c/planned<b"},
		{"behind the one open action", []Item{{ID: "n1", Kind: KindAction, Project: "p"}}, steps("a", "b"),
			"a/planned<n1 b/planned<a"},
		{"behind the end of an existing chain, not its start",
			[]Item{{ID: "n1", Kind: KindAction, Project: "p"}, {ID: "n2", Kind: KindAction, Project: "p", State: StPlanned, BlockedBy: []string{"n1"}}},
			steps("a"), "a/planned<n2"},
		{"behind every end when the plan has several",
			[]Item{{ID: "n1", Kind: KindAction, Project: "p"}, {ID: "n2", Kind: KindAction, Project: "p", State: StWaiting, WaitingOn: "Kim"}},
			steps("a", "b"), "a/planned<n1,n2 b/planned<a"},
		{"someday and other projects' actions are not waited for",
			[]Item{{ID: "s1", Kind: KindAction, Project: "p", State: StSomeday}, {ID: "o1", Kind: KindAction}, {ID: "q", Kind: KindProject}, {ID: "q1", Kind: KindAction, Project: "q"}},
			steps("a"), "a/next<"},
		{"labels are kept", nil, []NewStep{{Title: " Call Kim ", Context: "calls", Time: "15m", Energy: "low"}},
			"Call Kim/next< calls 15m low"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := personal(t)
			w.must(w.create("robin", Item{ID: "p", Kind: KindProject, Area: ""}))
			for _, it := range c.setup {
				w.must(w.create("robin", it))
			}
			n := 0
			ops, err := PlanSteps(w.st, w.st.Items["p"], "robin", c.steps, func() string { n++; return fmt.Sprintf("new%d", n) })
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			title := map[string]string{}
			for _, op := range ops {
				op.Actor = "robin"
				res, err := w.apply(op)
				if err != nil {
					t.Fatalf("Apply refuses %s: %v", op.Payload, err)
				}
				it := res.Items[0]
				title[it.ID] = it.Title
				var by []string
				for _, b := range it.BlockedBy {
					if x, ok := title[b]; ok {
						b = x
					}
					by = append(by, b)
				}
				s := it.Title + "/" + it.State + "<" + strings.Join(by, ",")
				if it.Context != "" {
					s += " " + it.Context + " " + it.Time + " " + it.Energy
				}
				if it.Project != "p" || it.Owner != "robin" {
					t.Errorf("step %s: project %q owner %q", it.Title, it.Project, it.Owner)
				}
				got = append(got, s)
			}
			if strings.Join(got, " ") != c.want {
				t.Errorf("got  %s\nwant %s", strings.Join(got, " "), c.want)
			}
			checkReplay(t, w)
		})
	}

	w := personal(t)
	w.must(w.create("robin", Item{ID: "p", Kind: KindProject}))
	w.must(w.create("robin", Item{ID: "a", Kind: KindAction}))
	p := w.st.Items["p"]
	id := func() string { return "x" }
	nine := make([]NewStep, MaxSteps+1)
	for i := range nine {
		nine[i].Title = "step"
	}
	for name, bad := range map[string]struct {
		project *Item
		steps   []NewStep
	}{
		"no steps":           {p, nil},
		"too many":           {p, nine},
		"an empty title":     {p, steps("ok", "  ")},
		"two lines":          {p, steps("one\ntwo")},
		"an unknown context": {p, []NewStep{{Title: "x", Context: "moon"}}},
		"an unknown time":    {p, []NewStep{{Title: "x", Time: "3h"}}},
		"an unknown energy":  {p, []NewStep{{Title: "x", Energy: "max"}}},
		"not a project":      {w.st.Items["a"], steps("x")},
		"no project":         {nil, steps("x")},
	} {
		if _, err := PlanSteps(w.st, bad.project, "robin", bad.steps, id); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A space's own context is accepted.
	if _, err := PlanSteps(w.st, p, "robin", []NewStep{{Title: "x", Context: "boat"}}, id); err != nil {
		t.Errorf("the user's own context: %v", err)
	}
}

// TestReviewPrep: what the briefing lists, why, and in which order.
func TestReviewPrep(t *testing.T) {
	today := "2026-11-23"
	ago := func(days int) time.Time { return time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC).AddDate(0, 0, -days) }
	st := &State{Space: &Space{ID: "net", Kind: SpaceShared, Members: []string{"robin", "dana"}}, Items: map[string]*Item{}}
	add := func(it Item, days int) {
		it.Updated = ago(days)
		st.Items[it.ID] = &it
	}
	// waiting
	add(Item{ID: "w-old", Kind: KindAction, State: StWaiting, Owner: "robin", WaitingOn: "Kim"}, 20)
	add(Item{ID: "w-older", Kind: KindAction, State: StWaiting, Owner: "robin", WaitingOn: "Kim"}, 30)
	add(Item{ID: "w-fresh", Kind: KindAction, State: StWaiting, Owner: "robin", WaitingOn: "Kim"}, WaitingDays)
	add(Item{ID: "w-danas", Kind: KindAction, State: StWaiting, Owner: "dana", WaitingOn: "Kim"}, 40)
	add(Item{ID: "w-given", Kind: KindAction, State: StNext, Owner: "dana", DelegatedBy: "robin"}, 9)
	// projects
	add(Item{ID: "p-stuck", Kind: KindProject, State: StActive}, 3)
	add(Item{ID: "p-alive", Kind: KindProject, State: StActive}, 50)
	add(Item{ID: "a-alive", Kind: KindAction, State: StNext, Owner: "robin", Project: "p-alive"}, 1)
	add(Item{ID: "p-done", Kind: KindProject, State: StDone}, 50)
	add(Item{ID: "p-someday", Kind: KindProject, State: StSomeday}, 200)
	// next actions
	add(Item{ID: "n-stale", Kind: KindAction, State: StNext, Owner: "robin"}, 15)
	add(Item{ID: "n-edge", Kind: KindAction, State: StNext, Owner: "robin"}, StaleDays)
	add(Item{ID: "n-nobody", Kind: KindAction, State: StNext}, 60)
	add(Item{ID: "n-danas", Kind: KindAction, State: StNext, Owner: "dana"}, 60)
	add(Item{ID: "n-deferred", Kind: KindAction, State: StNext, Owner: "robin", DeferUntil: "2026-12-01"}, 60)
	// someday
	add(Item{ID: "s-old", Kind: KindAction, State: StSomeday, Owner: "robin"}, 91)
	add(Item{ID: "s-young", Kind: KindAction, State: StSomeday, Owner: "robin"}, SomedayDays)
	add(Item{ID: "s-danas", Kind: KindAction, State: StSomeday, Owner: "dana"}, 400)
	// never on it
	add(Item{ID: "note", Kind: KindNote, State: StFiled}, 400)
	add(Item{ID: "done", Kind: KindAction, State: StDone, Owner: "robin"}, 400)

	var got []string
	for _, s := range ReviewPrep(st, "robin", today) {
		got = append(got, fmt.Sprintf("%s:%s:%d", s.Reason, s.Item.ID, s.Days))
	}
	want := "waiting:w-older:30 waiting:w-old:20 waiting:w-given:9 " +
		"stuck:p-stuck:3 " +
		"stale:n-nobody:60 stale:n-stale:15 " +
		"someday:p-someday:200 someday:s-old:91"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
	if got := ReviewPrep(st, "robin", ""); len(got) != 1 || got[0].Reason != PrepStuck {
		t.Errorf("without a date only what needs none: %v", got)
	}
	for reason, list := range PrepDecisions {
		if len(list) == 0 || !ValidPrepDecision(reason, list[0]) || ValidPrepDecision(reason, "explode") {
			t.Errorf("decisions for %s: %v", reason, list)
		}
	}
	if ValidPrepDecision("other", "drop") {
		t.Error("a decision for an unknown reason")
	}
}
