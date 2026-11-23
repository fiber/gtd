package ai

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

//go:embed prompts/steps.md
var stepsPrompt string

// Project is what the provider is told about a project to plan.
type Project struct {
	Title string
	Body  string   // its notes
	Open  []string // titles of its open actions
	Done  []string // titles of its finished actions
}

// Step is a proposed next step of a project.
type Step struct {
	Title   string `json:"title"`
	Context string `json:"context,omitempty"`
	Time    string `json:"time,omitempty"`
	Energy  string `json:"energy,omitempty"`
}

// maxSteps is how many proposed steps are passed on.
const maxSteps = 8

// SuggestSteps asks the provider for the next steps of a project, in order.
// contexts are the places the project's space offers.
//
// The answer is checked before it is returned: a step without a one-line
// title, one that repeats an action the project already has or another
// proposed step, and everything after the eighth is dropped; a place, time or
// energy that is not offered is left empty.
func SuggestSteps(ctx context.Context, p Provider, pr Project, contexts []string) ([]Step, error) {
	var b strings.Builder
	b.WriteString("Places: " + strings.Join(contexts, ", ") + "\n\nProject: " + squash(pr.Title) + "\n")
	list := func(head string, titles []string) {
		b.WriteString("\n" + head + ":\n")
		for _, t := range titles {
			b.WriteString("- " + squash(t) + "\n")
		}
		if len(titles) == 0 {
			b.WriteString("(nothing)\n")
		}
	}
	list("Already done", pr.Done)
	list("Already planned", pr.Open)
	body := pr.Body
	if len(body) > maxPart {
		body = body[:maxPart]
	}
	if strings.TrimSpace(body) != "" {
		b.WriteString("\nThe project's notes:\n\n" + body + "\n")
	}
	answer, err := p.Ask(ctx, stepsPrompt, b.String())
	if err != nil {
		return nil, err
	}
	s := strings.TrimSpace(answer)
	if i, j := strings.Index(s, "["), strings.LastIndex(s, "]"); i >= 0 && j > i {
		s = s[i : j+1]
	}
	var rows []Step
	if err := json.Unmarshal([]byte(s), &rows); err != nil {
		return nil, fmt.Errorf("ai: %s did not answer in the asked form: %v", p.Name(), err)
	}
	key := func(t string) string { return strings.ToLower(strings.TrimRight(squash(t), ".!")) }
	seen := map[string]bool{}
	for _, t := range append(slices.Clone(pr.Open), pr.Done...) {
		seen[key(t)] = true
	}
	out := []Step{}
	for _, r := range rows {
		r.Title = squash(r.Title)
		if r.Title == "" || len(r.Title) > 200 || seen[key(r.Title)] || len(out) == maxSteps {
			continue
		}
		seen[key(r.Title)] = true
		if !slices.Contains(contexts, r.Context) {
			r.Context = ""
		}
		if !slices.Contains(labelTimes, r.Time) {
			r.Time = ""
		}
		if !slices.Contains(labelEnergies, r.Energy) {
			r.Energy = ""
		}
		out = append(out, r)
	}
	return out, nil
}
