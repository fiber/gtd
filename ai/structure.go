package ai

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

//go:embed prompts/structure.md
var structurePrompt string

//go:embed prompts/clusters.md
var clustersPrompt string

// MaxStructure is how long a note may be for ProposeStructure, in
// characters: the whole text has to come back, so it must fit the answer.
const MaxStructure = 24000

// ProposeStructure asks the provider to give a note headings and lists
// without changing what it says. It returns the reorganised Markdown and a
// summary of one or two sentences (which may be empty).
//
// Nothing is checked here beyond the form of the answer: whether the text
// still says what the note said is for the caller to verify before anyone
// sees it.
func ProposeStructure(ctx context.Context, p Provider, title, body string) (text, summary string, err error) {
	answer, err := p.Ask(ctx, structurePrompt, "Title of the note: "+squash(title)+"\n\nThe note:\n\n"+body)
	if err != nil {
		return "", "", err
	}
	answer = strings.ReplaceAll(answer, "\r\n", "\n")
	head, rest, cut := strings.Cut("\n"+answer, "\n===\n")
	if !cut {
		head, rest = "", answer
	}
	for _, line := range strings.Split(head, "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(line), "SUMMARY:"); ok {
			summary = clip(squash(s), 400)
		}
	}
	text = strings.TrimSpace(rest)
	// A code fence around the whole answer, which models add unasked.
	if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") && strings.Count(text, "```") == 2 {
		text = strings.TrimSpace(text[strings.Index(text, "\n")+1 : len(text)-3])
	}
	if text == "" {
		return "", "", fmt.Errorf("ai: %s returned no text", p.Name())
	}
	return text, summary, nil
}

// NameClusters asks the provider for a short name for each group of notes,
// given some of each group's titles. It returns the names by group index;
// a group it had nothing to say about, or whose name does not fit the form
// (one to four words, at most 40 characters), is left out.
func NameClusters(ctx context.Context, p Provider, groups [][]string) (map[int]string, error) {
	var b strings.Builder
	asked := 0
	for i, titles := range groups {
		if len(titles) == 0 {
			continue
		}
		asked++
		fmt.Fprintf(&b, "Group %d:\n", i+1)
		for _, t := range titles[:min(len(titles), 25)] {
			fmt.Fprintf(&b, "- %s\n", clip(squash(t), 120))
		}
		b.WriteString("\n")
	}
	out := map[int]string{}
	if asked == 0 {
		return out, nil
	}
	answer, err := p.Ask(ctx, clustersPrompt, b.String())
	if err != nil {
		return nil, err
	}
	s := strings.TrimSpace(answer)
	if i, j := strings.Index(s, "["), strings.LastIndex(s, "]"); i >= 0 && j > i {
		s = s[i : j+1]
	}
	var rows []struct {
		N    json.RawMessage `json:"n"`
		Name string          `json:"name"`
	}
	if err := json.Unmarshal([]byte(s), &rows); err != nil {
		return nil, fmt.Errorf("ai: %s did not answer in the asked form: %v", p.Name(), err)
	}
	for _, r := range rows {
		n, err := strconv.Atoi(strings.Trim(string(r.N), `" `))
		name := strings.Trim(squash(r.Name), `"'.`)
		if err != nil || n < 1 || n > len(groups) || len(groups[n-1]) == 0 || name == "" || len([]rune(name)) > 40 || len(strings.Fields(name)) > 4 {
			continue
		}
		out[n-1] = name
	}
	return out, nil
}
