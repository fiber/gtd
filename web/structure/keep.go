package structure

import (
	"regexp"
	"sort"
	"strings"
)

// A model may be asked to give a note headings and lists. What it returns
// is checked here before anyone sees it: the text must say what the
// original said, no less and no more. Only headings may be new.

var (
	reSentence = regexp.MustCompile(`[.!?;:]+(\s+|$)|\n+`)
	reHeading  = regexp.MustCompile(`(?m)^[ \t]{0,3}#{1,6}[ \t]+.*$`)
	reRule     = regexp.MustCompile(`(?m)^[ \t]*([-*_][ \t]*){3,}$`)
)

// chunks cuts a Markdown text into sentence-sized pieces, each reduced to
// its words. Headings are left out when skipHeadings is set.
func chunks(md string, skipHeadings bool) []string {
	if skipHeadings {
		md = reHeading.ReplaceAllString(md, "\n")
	}
	md = reRule.ReplaceAllString(md, "\n")
	var out []string
	for _, piece := range reSentence.Split(md, -1) {
		if c := norm(piece); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// Tokens returns the link, file and mention tokens of a text, sorted: a
// reorganised text must carry exactly the same ones.
func Tokens(md string) []string {
	out := reAnyToken.FindAllString(md, -1)
	sort.Strings(out)
	return out
}

// Preserved compares a reorganised text with its original. missing are
// pieces of the original that the new text no longer has; added are pieces
// of the new text (headings aside) that the original did not have. Both
// empty means: the same content in another shape. Pieces are compared by
// their words, so that markup, list signs and line breaks may differ.
func Preserved(original, proposed string) (missing, added []string) {
	// The words of each whole text, with heading words kept on the original's
	// side (a heading of the original may have become a sentence or stay a
	// heading) and dropped on the new side only where they are new.
	all := func(md string) string { return " " + strings.Join(chunks(md, false), " ") + " " }
	have, had := all(proposed), all(original)
	for _, c := range chunks(original, false) {
		if !strings.Contains(have, " "+c+" ") {
			missing = append(missing, c)
		}
	}
	for _, c := range chunks(proposed, true) {
		if !strings.Contains(had, " "+c+" ") {
			added = append(added, c)
		}
	}
	a, b := Tokens(original), Tokens(proposed)
	if strings.Join(a, "\x00") != strings.Join(b, "\x00") {
		missing = append(missing, "links or files")
	}
	return missing, added
}
