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

//go:embed prompts/review.md
var reviewPrompt string

// StaleEntry is one thing that has not moved, as the provider is told.
type StaleEntry struct {
	ID      string
	Reason  string // waiting | stuck | stale | someday
	Title   string
	Project string // its project's title, if any
	Who     string // who is waited for, if anyone
	Days    int    // since it last changed
}

// Decision is what the provider proposes for an entry.
type Decision struct {
	Decision string `json:"decision"`
	Text     string `json:"text,omitempty"`
}

// SuggestDecisions asks the provider for one proposed decision per entry.
// allowed names the decisions that exist, by reason.
//
// The answer is checked before it is returned: a decision that does not
// exist for the entry's reason is dropped, and so is one for an entry that
// was not asked about; a text is cut to one line and dropped when too long.
// The model sees numbers, not item IDs.
func SuggestDecisions(ctx context.Context, p Provider, entries []StaleEntry, allowed map[string][]string) (map[string]Decision, error) {
	out := map[string]Decision{}
	for start := 0; start < len(entries); start += maxLabels {
		batch := entries[start:min(start+maxLabels, len(entries))]
		var b strings.Builder
		b.WriteString("Entries:\n")
		for i, e := range batch {
			fmt.Fprintf(&b, "%d. [%s] %s", i+1, e.Reason, squash(e.Title))
			if e.Project != "" {
				fmt.Fprintf(&b, " (project: %s)", squash(e.Project))
			}
			if e.Who != "" {
				fmt.Fprintf(&b, " (waiting for: %s)", squash(e.Who))
			}
			fmt.Fprintf(&b, ", %d days without a change\n", e.Days)
		}
		answer, err := p.Ask(ctx, reviewPrompt, b.String())
		if err != nil {
			return nil, err
		}
		s := strings.TrimSpace(answer)
		if i, j := strings.Index(s, "["), strings.LastIndex(s, "]"); i >= 0 && j > i {
			s = s[i : j+1]
		}
		var rows []struct {
			N json.RawMessage `json:"n"` // models write 3 as often as "3"
			Decision
		}
		if err := json.Unmarshal([]byte(s), &rows); err != nil {
			return nil, fmt.Errorf("ai: %s did not answer in the asked form: %v", p.Name(), err)
		}
		for _, r := range rows {
			n, err := strconv.Atoi(strings.Trim(string(r.N), `" `))
			if err != nil || n < 1 || n > len(batch) {
				continue
			}
			e := batch[n-1]
			if !slices.Contains(allowed[e.Reason], r.Decision.Decision) {
				continue
			}
			d := Decision{Decision: r.Decision.Decision, Text: squash(r.Text)}
			if len(d.Text) > 160 {
				d.Text = ""
			}
			out[e.ID] = d
		}
	}
	return out, nil
}
