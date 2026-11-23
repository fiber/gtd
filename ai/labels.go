package ai

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

//go:embed prompts/labels.md
var labelsPrompt string

// Unlabelled is an action that wants a place, a time or an energy.
type Unlabelled struct {
	ID      string
	Title   string
	Project string // its project's title, if any
}

// Label is a proposal for one action. Empty fields propose nothing.
type Label struct {
	Context string `json:"context,omitempty"`
	Time    string `json:"time,omitempty"`
	Energy  string `json:"energy,omitempty"`
}

var (
	labelTimes    = []string{"5m", "15m", "30m", "1h", "2h+"}
	labelEnergies = []string{"low", "med", "high"}
)

// maxLabels is how many actions go into one request.
const maxLabels = 60

// SuggestLabels asks the provider for place, time and energy of actions.
// contexts are the places the actions' space offers.
//
// The answer is checked before it is returned: a value that is not one of
// the offered places, times or energies is dropped, and so is an entry for an
// action that was not asked about. The model sees numbers, not item IDs.
func SuggestLabels(ctx context.Context, p Provider, actions []Unlabelled, contexts []string) (map[string]Label, error) {
	out := map[string]Label{}
	for start := 0; start < len(actions); start += maxLabels {
		batch := actions[start:min(start+maxLabels, len(actions))]
		var b strings.Builder
		b.WriteString("Places: " + strings.Join(contexts, ", ") + "\n\nActions:\n")
		for i, a := range batch {
			fmt.Fprintf(&b, "%d. %s", i+1, squash(a.Title))
			if a.Project != "" {
				fmt.Fprintf(&b, " (project: %s)", squash(a.Project))
			}
			b.WriteString("\n")
		}
		answer, err := p.Ask(ctx, labelsPrompt, b.String())
		if err != nil {
			return nil, err
		}
		s := strings.TrimSpace(answer)
		if i, j := strings.Index(s, "["), strings.LastIndex(s, "]"); i >= 0 && j > i {
			s = s[i : j+1]
		}
		var rows []struct {
			N json.RawMessage `json:"n"` // models write 3 as often as "3"
			Label
		}
		if err := json.Unmarshal([]byte(s), &rows); err != nil {
			return nil, fmt.Errorf("ai: %s did not answer in the asked form: %v", p.Name(), err)
		}
		for _, r := range rows {
			n, err := strconv.Atoi(strings.Trim(string(r.N), `" `))
			if err != nil || n < 1 || n > len(batch) {
				continue
			}
			l := Label{}
			if slices.Contains(contexts, r.Context) {
				l.Context = r.Context
			}
			if slices.Contains(labelTimes, r.Time) {
				l.Time = r.Time
			}
			if slices.Contains(labelEnergies, r.Energy) {
				l.Energy = r.Energy
			}
			if l != (Label{}) {
				out[batch[n-1].ID] = l
			}
		}
	}
	return out, nil
}
