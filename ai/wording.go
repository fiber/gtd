package ai

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
)

//go:embed prompts/wording.md
var wordingPrompt string

// Wording is what a provider says about how a title is put.
type Wording struct {
	Fits  bool   `json:"fits"`
	Why   string `json:"why"`
	Title string `json:"title,omitempty"` // a proposal, if it does not fit
}

// CheckWording asks the provider whether the title of a project reads as an
// outcome, or that of an action as a next action, and for a rewording if
// not. project is the title of the project an action belongs to, or "".
// The answer is a proposal for the user: nothing is changed by it.
func CheckWording(ctx context.Context, p Provider, project bool, title, inProject string) (Wording, error) {
	msg := "This is an action.\n"
	if project {
		msg = "This is a project.\n"
	}
	if inProject != "" {
		msg += "It belongs to the project: " + squash(inProject) + "\n"
	}
	// Said once more at the end: a small model otherwise answers in the
	// language of the project, or of whatever it read last.
	msg += "Title: " + squash(title) + "\nAnswer in the language this title is written in."
	answer, err := p.Ask(ctx, wordingPrompt, msg)
	if err != nil {
		return Wording{}, err
	}
	var w Wording
	seen := false
	for _, line := range strings.Split(strings.ReplaceAll(answer, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "*`"))
		if s, ok := strings.CutPrefix(line, "FITS:"); ok {
			seen = true
			w.Fits = strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "yes")
		} else if s, ok := strings.CutPrefix(line, "WHY:"); ok {
			w.Why = clip(squash(s), 300)
		} else if s, ok := strings.CutPrefix(line, "TITLE:"); ok {
			w.Title = clip(strings.Trim(squash(s), `"“”„`), 200)
		}
	}
	if !seen {
		return Wording{}, fmt.Errorf("ai: %s did not answer in the form asked for", p.Name())
	}
	if w.Fits || strings.EqualFold(w.Title, squash(title)) {
		w.Title = "" // nothing to propose
	}
	return w, nil
}
