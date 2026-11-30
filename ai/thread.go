package ai

import (
	"context"
	_ "embed"
	"strings"
)

//go:embed prompts/thread.md
var threadPrompt string

// ThreadContext is what a question in an item's thread is answered from. The
// caller has left out everything the provider may not see.
type ThreadContext struct {
	Kind, Title, Body string
	Project           string // the project's title and text, or ""
	Thread            []string
	Related           []Passage
	Question          string
}

// ThreadReply asks the provider to answer a question asked in an item's
// thread. The answer is text for the thread: a reply, never a change.
func ThreadReply(ctx context.Context, p Provider, c ThreadContext) (string, error) {
	var b strings.Builder
	b.WriteString("The item (" + c.Kind + "): " + squash(c.Title) + "\n")
	if c.Body != "" {
		b.WriteString("Its text:\n" + c.Body + "\n")
	}
	if c.Project != "" {
		b.WriteString("\nThe project it belongs to:\n" + c.Project + "\n")
	}
	if len(c.Thread) > 0 {
		b.WriteString("\nThe thread so far:\n")
		for _, line := range c.Thread {
			b.WriteString("- " + line + "\n")
		}
	}
	if len(c.Related) > 0 {
		b.WriteString("\nRelated notes:\n")
		for _, r := range c.Related {
			b.WriteString("From the note \"" + squash(r.Title) + "\"")
			if r.Written != "" {
				b.WriteString(", written " + r.Written)
			}
			b.WriteString(":\n" + r.Text + "\n\n")
		}
	}
	b.WriteString("\nThe question: " + squash(c.Question))
	answer, err := p.Ask(ctx, threadPrompt, b.String())
	return strings.TrimSpace(answer), err
}
