package ai

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed prompts/brief.md
var briefPrompt string

//go:embed prompts/after.md
var afterPrompt string

//go:embed prompts/nudge.md
var nudgePrompt string

// Line is one item as a model gets to see it: its title and a little of its
// text, never its ID.
type Line struct {
	Title string
	Note  string // an excerpt of its text, a date, a state: whatever helps
}

func writeLines(b *strings.Builder, heading, label string, lines []Line) {
	if len(lines) == 0 {
		return
	}
	b.WriteString("\n" + heading + ":\n")
	for i, l := range lines {
		if label != "" {
			fmt.Fprintf(b, "%s%d. ", label, i+1)
		} else {
			b.WriteString("- ")
		}
		b.WriteString(squash(l.Title))
		if note := squash(l.Note); note != "" {
			b.WriteString(" (" + note + ")")
		}
		b.WriteString("\n")
	}
}

// Agenda is what the briefing for a conversation is written from.
type Agenda struct {
	Raise, Waiting, Owed, Changed []Line
}

// Brief asks the provider for a short briefing before a conversation with a
// person. language is the language to write in ("English", "German").
func Brief(ctx context.Context, p Provider, person, language string, a Agenda) (string, error) {
	var b strings.Builder
	b.WriteString("Language: " + language + "\nThe person: " + squash(person) + "\n")
	writeLines(&b, "To raise with them", "", a.Raise)
	writeLines(&b, "Waiting for from them", "", a.Waiting)
	writeLines(&b, "They are waiting for from the reader", "", a.Owed)
	writeLines(&b, "Changed since the last conversation", "", a.Changed)
	answer, err := p.Ask(ctx, briefPrompt, b.String())
	if err != nil {
		return "", err
	}
	return clip(answer, 2000), nil
}

// Settled is one item of an agenda that notes of a conversation show to be
// settled: its index in the list it was given in, and the passage that shows it.
type Settled struct {
	Index int    `json:"index"`
	Quote string `json:"quote"`
}

// AfterTalk asks the provider which of the items to raise and of the items
// waited for the notes of a conversation settle.
//
// The answer is checked before it is returned: an entry for an item that was
// not listed, a second entry for the same item, or one whose quote is not in
// the notes is dropped.
func AfterTalk(ctx context.Context, p Provider, person, notes string, raise, waiting []Line) (raised, answered []Settled, err error) {
	if len(raise)+len(waiting) == 0 || strings.TrimSpace(notes) == "" {
		return nil, nil, nil
	}
	if len(notes) > maxPart {
		notes = notes[:maxPart]
	}
	var b strings.Builder
	b.WriteString("The person: " + squash(person) + "\n")
	writeLines(&b, "To raise", "R", raise)
	writeLines(&b, "Waiting for", "W", waiting)
	b.WriteString("\nThe notes:\n\n" + notes)
	answer, err := p.Ask(ctx, afterPrompt, b.String())
	if err != nil {
		return nil, nil, err
	}
	s := strings.TrimSpace(answer)
	if i, j := strings.Index(s, "["), strings.LastIndex(s, "]"); i >= 0 && j > i {
		s = s[i : j+1]
	}
	var rows []struct{ Item, Quote string }
	if err := json.Unmarshal([]byte(s), &rows); err != nil {
		return nil, nil, fmt.Errorf("ai: %s did not answer in the asked form: %v", p.Name(), err)
	}
	flat := squash(notes)
	seen := map[string]bool{}
	for _, r := range rows {
		label := strings.ToUpper(strings.TrimSpace(r.Item))
		quote := strings.TrimSpace(r.Quote)
		var n int
		if _, err := fmt.Sscanf(label, "R%d", &n); err == nil && n >= 1 && n <= len(raise) && label == fmt.Sprintf("R%d", n) {
			if !seen[label] && quote != "" && strings.Contains(flat, squash(quote)) {
				seen[label] = true
				raised = append(raised, Settled{n - 1, quote})
			}
			continue
		}
		if _, err := fmt.Sscanf(label, "W%d", &n); err == nil && n >= 1 && n <= len(waiting) && label == fmt.Sprintf("W%d", n) {
			if !seen[label] && quote != "" && strings.Contains(flat, squash(quote)) {
				seen[label] = true
				answered = append(answered, Settled{n - 1, quote})
			}
		}
	}
	return raised, answered, nil
}

// Nudge is what a follow-up message is drafted from.
type Nudge struct {
	Title  string
	Body   string
	Who    string   // whom the action waits for, if it says
	Thread []string // the item's comments, oldest first
}

// DraftNudge asks the provider for a short follow-up message about something
// the reader waits for. Nothing is sent anywhere: it is text to copy.
func DraftNudge(ctx context.Context, p Provider, n Nudge) (string, error) {
	var b strings.Builder
	b.WriteString("Waiting for: " + squash(n.Who) + "\n\nThe item: " + squash(n.Title) + "\n")
	if body := strings.TrimSpace(n.Body); body != "" {
		b.WriteString("\nIts notes:\n" + clip(body, 4000) + "\n")
	}
	if len(n.Thread) > 0 {
		b.WriteString("\nIts thread, oldest first:\n")
		for _, c := range n.Thread {
			b.WriteString("- " + clip(squash(c), 600) + "\n")
		}
	}
	answer, err := p.Ask(ctx, nudgePrompt, b.String())
	if err != nil {
		return "", err
	}
	return clip(answer, 1500), nil
}

// clip trims a text and cuts it at max characters.
func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		return strings.TrimSpace(string(r[:max])) + "…"
	}
	return s
}
