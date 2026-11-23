package ai

import (
	"context"
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed prompts/ask.md
var askPrompt string

// Passage is a piece of a note offered to the model as a source.
type Passage struct {
	Title   string
	Text    string
	Written string // the day the note was written (YYYY-MM-DD), if known
}

var reCite = regexp.MustCompile(`\[(\d{1,3})\]`)

// Answer asks the provider to answer a question from passages of the
// reader's notes. It returns the answer with its sources named as [n], and
// the numbers named (1-based, in order of first use).
//
// The answer is checked before it is returned: a number that names no
// passage is taken out of the text. An answer that names no passage at all,
// or the model's "NONE", is no answer: the text is then empty.
func Answer(ctx context.Context, p Provider, question string, passages []Passage) (text string, cited []int, err error) {
	if len(passages) == 0 {
		return "", nil, nil
	}
	var b strings.Builder
	b.WriteString("The question: " + squash(question) + "\n\nThe passages:\n")
	for i, ps := range passages {
		when := ""
		if ps.Written != "" {
			when = ", written " + ps.Written
		}
		fmt.Fprintf(&b, "\n[%d] From the note \"%s\"%s:\n%s\n", i+1, squash(ps.Title), when, strings.TrimSpace(ps.Text))
	}
	answer, err := p.Ask(ctx, askPrompt, b.String())
	if err != nil {
		return "", nil, err
	}
	answer = clip(answer, 4000)
	if strings.EqualFold(strings.Trim(answer, " .\n"), "NONE") {
		return "", nil, nil
	}
	text = reCite.ReplaceAllStringFunc(answer, func(m string) string {
		n, _ := strconv.Atoi(m[1 : len(m)-1])
		if n < 1 || n > len(passages) {
			return ""
		}
		if !slices.Contains(cited, n) {
			cited = append(cited, n)
		}
		return m
	})
	if len(cited) == 0 {
		return "", nil, nil // nothing it says can be traced to a note
	}
	return strings.TrimSpace(text), cited, nil
}
