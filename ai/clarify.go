package ai

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

//go:embed prompts/clarify.md
var clarifyPrompt string

var clarifyKinds = []string{"action", "project", "reference", "someday"}

// SuggestClarify asks the provider how an inbox entry could be filed.
// contexts are the offered places, projects the titles of the open projects.
// It returns proposals by name: kind, action (the next step), outcome (of a
// new project), title (of a reference or a someday item), context, time,
// energy, and project as the index into projects (as a decimal string).
//
// The answer is checked before it is returned: a value that is not among
// the offered ones is dropped, and a title is cut to one line.
func SuggestClarify(ctx context.Context, p Provider, text string, contexts, projects []string) (map[string]string, error) {
	var b strings.Builder
	b.WriteString("Places: " + strings.Join(contexts, ", ") + "\n\nProjects:\n")
	for i, title := range projects {
		fmt.Fprintf(&b, "%d. %s\n", i+1, squash(title))
	}
	if len(projects) == 0 {
		b.WriteString("(none)\n")
	}
	if len(text) > maxPart {
		text = text[:maxPart]
	}
	b.WriteString("\nThe entry:\n\n" + text)
	answer, err := p.Ask(ctx, clarifyPrompt, b.String())
	if err != nil {
		return nil, err
	}
	s := strings.TrimSpace(answer)
	if i, j := strings.Index(s, "{"), strings.LastIndex(s, "}"); i >= 0 && j > i {
		s = s[i : j+1]
	}
	var r struct {
		Kind, Action, Outcome, Title, Context, Time, Energy string
		Project                                             json.Number
	}
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return nil, fmt.Errorf("ai: %s did not answer in the asked form: %v", p.Name(), err)
	}
	out := map[string]string{}
	set := func(key, v string, among []string) {
		if slices.Contains(among, v) {
			out[key] = v
		}
	}
	set("kind", r.Kind, clarifyKinds)
	set("context", r.Context, contexts)
	set("time", r.Time, labelTimes)
	set("energy", r.Energy, labelEnergies)
	for key, v := range map[string]string{"action": r.Action, "outcome": r.Outcome, "title": r.Title} {
		if v = squash(v); v != "" && len(v) <= 200 {
			out[key] = v
		}
	}
	if n, err := r.Project.Int64(); err == nil && n >= 1 && int(n) <= len(projects) {
		out["project"] = fmt.Sprint(n - 1)
	}
	return out, nil
}
