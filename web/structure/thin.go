package structure

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// Weeding: which notes have little or nothing in them. The rules are plain
// counting, so that the list can be trusted and explained.

// MinWords is how many words a note needs to be more than a stub.
const MinWords = 12

// Why a note is listed.
const (
	ThinEmpty     = "empty"      // no text and no files
	ThinTitleOnly = "title_only" // the text only repeats the title
	ThinLinksOnly = "links_only" // nothing but links or files
	ThinDuplicate = "duplicate"  // the same text as an older note
	ThinShort     = "short"      // fewer than MinWords words
)

// Note is a note as weeding sees it.
type Note struct {
	ID          string
	Title       string
	Body        string
	Created     time.Time
	Attachments int
}

// Thin is a note with little in it, and why.
type Thin struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
	Words  int    `json:"words"`        // meaningful words in its text
	Of     string `json:"of,omitempty"` // duplicate: the older note with the same text
}

var (
	reAnyToken = regexp.MustCompile(`!?\[\[[^\]\n]*\]\]|@\[user:[a-z0-9-]+\]`)
	reMDTarget = regexp.MustCompile(`\]\([^)\s]*(?:\s+"[^"\n]*")?\)`)
	reTaskBox  = regexp.MustCompile(`(?m)^[ \t]*[-*+][ \t]+\[[ xX]\]`)
)

// Words counts the meaningful words of a Markdown text: what is left when
// links, tokens, addresses and markup are taken away.
func Words(body string) int {
	text := reFence.ReplaceAllStringFunc(body, func(s string) string { return strings.Trim(s, "`~") })
	text = reAnyToken.ReplaceAllString(text, " ")
	text = reMDTarget.ReplaceAllString(text, "] ")
	text = reURL.ReplaceAllString(text, " ")
	text = reTaskBox.ReplaceAllString(text, " ")
	return len(words(text))
}

// hasLinks says whether a body holds a link, a token or an address.
func hasLinks(body string) bool {
	return reAnyToken.MatchString(body) || reMDTarget.MatchString(body) || reURL.MatchString(body)
}

// Judge returns the notes that are thin, each with the first reason that
// applies, in the order given. A duplicate is every note whose text is the
// same as an older note's (the oldest stays: it is the original).
func Judge(notes []Note) []Thin {
	// The same text: grouped by its words, the oldest first.
	bySame := map[string][]Note{}
	for _, n := range notes {
		if key := norm(n.Body); key != "" && Words(n.Body) > 0 {
			bySame[key] = append(bySame[key], n)
		}
	}
	original := map[string]string{} // note → the older note it repeats
	for _, group := range bySame {
		if len(group) < 2 {
			continue
		}
		sort.Slice(group, func(i, j int) bool {
			if !group[i].Created.Equal(group[j].Created) {
				return group[i].Created.Before(group[j].Created)
			}
			return group[i].ID < group[j].ID
		})
		for _, n := range group[1:] {
			original[n.ID] = group[0].ID
		}
	}
	var out []Thin
	for _, n := range notes {
		w := Words(n.Body)
		t := Thin{ID: n.ID, Words: w}
		switch {
		case strings.TrimSpace(n.Body) == "" && n.Attachments == 0:
			t.Reason = ThinEmpty
		case w == 0:
			t.Reason = ThinLinksOnly // files, links or tokens, and no word of its own
		case norm(n.Body) == norm(n.Title):
			t.Reason = ThinTitleOnly
		case original[n.ID] != "":
			t.Reason, t.Of = ThinDuplicate, original[n.ID]
		case w < MinWords && hasLinks(n.Body) && w <= 3:
			t.Reason = ThinLinksOnly
		case w < MinWords:
			t.Reason = ThinShort
		default:
			continue
		}
		out = append(out, t)
	}
	return out
}
