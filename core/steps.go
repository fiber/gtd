package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// NewStep is a step to add to a project's plan: an action that does not
// exist yet.
type NewStep struct {
	Title   string `json:"title"`
	Context string `json:"context,omitempty"`
	Time    string `json:"time,omitempty"`
	Energy  string `json:"energy,omitempty"`
}

// MaxSteps is how many steps can be added to a plan at once.
const MaxSteps = 8

// CleanStep checks a step against what the space offers and returns it
// tidied: a one-line title, and a context, time and energy that exist.
func CleanStep(st *State, s NewStep) (NewStep, error) {
	s.Title = strings.TrimSpace(s.Title)
	if s.Title == "" || len(s.Title) > 200 || strings.ContainsAny(s.Title, "\r\n") {
		return s, fmt.Errorf("%w: a step is one line of 1 to 200 characters (%q)", ErrInvalid, s.Title)
	}
	if s.Context != "" && !validContext(st, s.Context) {
		return s, fmt.Errorf("%w: step %q: context %q is not one of space %q", ErrInvalid, s.Title, s.Context, st.Space.ID)
	}
	if _, ok := timeRank[s.Time]; s.Time != "" && !ok {
		return s, fmt.Errorf("%w: step %q: time %q", ErrInvalid, s.Title, s.Time)
	}
	if _, ok := energyRank[s.Energy]; s.Energy != "" && !ok {
		return s, fmt.Errorf("%w: step %q: energy %q", ErrInvalid, s.Title, s.Energy)
	}
	return s, nil
}

// PlanTails returns the open actions of a project that nothing else in the
// project waits for: the ends of its plan as it stands. An action counts
// when it is next, waiting or planned; what is parked as someday is not
// part of the plan's sequence. An action of another project that also
// counts for this one is part of its plan.
func PlanTails(st *State, project string) []*Item {
	var open []*Item
	st.Each(func(it *Item) {
		if it.Kind == KindAction && it.ForProject(project) && (it.State == StNext || it.State == StWaiting || it.State == StPlanned) {
			open = append(open, it)
		}
	})
	var tails []*Item
	for _, it := range open {
		if !slices.ContainsFunc(open, func(x *Item) bool { return slices.Contains(x.BlockedBy, it.ID) }) {
			tails = append(tails, it)
		}
	}
	sort.Slice(tails, func(i, j int) bool { return tails[i].ID < tails[j].ID })
	return tails
}

// PlanSteps returns the ops that append steps to a project's plan, in the
// given order: each new step waits for the one before it, and the first
// waits for the ends of the plan as it stands (PlanTails). So in a project
// with nothing open the first step is next and the rest are planned; in a
// project with open actions all new steps are planned behind them. The steps
// belong to user and take the project's areas.
func PlanSteps(st *State, project *Item, user string, steps []NewStep, newID func() string) ([]Op, error) {
	if project == nil || project.Kind != KindProject || resolved(project.State) {
		return nil, fmt.Errorf("%w: steps are added to an open project", ErrInvalid)
	}
	if len(steps) == 0 || len(steps) > MaxSteps {
		return nil, fmt.Errorf("%w: want 1 to %d steps, got %d", ErrInvalid, MaxSteps, len(steps))
	}
	var after []string
	for _, t := range PlanTails(st, project.ID) {
		after = append(after, t.ID)
	}
	var ops []Op
	for _, s := range steps {
		s, err := CleanStep(st, s)
		if err != nil {
			return nil, err
		}
		it := Item{ID: newID(), Kind: KindAction, State: StNext, Title: s.Title, Project: project.ID, Area: project.Area,
			MoreAreas: live(st, project.MoreAreas, KindArea),
			Owner:     user, Context: s.Context, Time: s.Time, Energy: s.Energy, BlockedBy: after}
		if len(after) > 0 {
			it.State = StPlanned
		}
		payload, err := json.Marshal(it)
		if err != nil {
			return nil, err
		}
		ops = append(ops, Op{Via: "web", Type: OpCreate, Item: it.ID, Payload: payload})
		after = []string{it.ID}
	}
	return ops, nil
}
