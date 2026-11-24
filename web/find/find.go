// Package find holds the pure parts of search: how hits by words and hits by
// meaning become one list, and how the place of a match in a text becomes a
// snippet to show. No I/O, no rendering beyond plain text.
package find

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ---- ranking ----

// Classes of a hit by words, best first.
const (
	TitleIs     = iota // the title is what was typed
	TitlePhrase        // the title contains it as typed
	TitleWords         // every word is in the title
	TextPhrase         // the text contains it as typed
	TextWords          // every word is somewhere in title or text
)

// WordClass says how well an item that has all the words matches what was
// typed. words are the words typed, in lower case; phrase says whether the
// item's text has them next to each other.
func WordClass(words []string, title string, phrase bool) int {
	t := strings.ToLower(strings.Join(strings.Fields(title), " "))
	q := strings.Join(words, " ")
	switch {
	case t == q:
		return TitleIs
	case strings.Contains(t, q):
		return TitlePhrase
	}
	all := true
	for _, w := range words {
		all = all && strings.Contains(t, w)
	}
	switch {
	case all:
		return TitleWords
	case phrase:
		return TextPhrase
	}
	return TextWords
}

// Word is a hit by words, Meaning a hit by meaning. Both lists come ranked,
// best first.
type Word struct {
	ID    string
	Class int
}

type Meaning struct {
	ID    string
	Score float32
}

// Ranked is one entry of the blended list.
type Ranked struct {
	ID string
	// ByMeaning: found by meaning only, not by the words typed.
	ByMeaning bool
	// Rank in each list, from 1; 0 if it was not in that list.
	WordRank, MeaningRank int
	Score                 float64
}

const (
	rrfK = 60 // the usual constant of reciprocal-rank fusion
	// meaningOnlyMax bounds the hits that have none of the words, and
	// meaningGap is how far below the best hit by meaning one of them may
	// score: weak echoes do not pad the list.
	meaningOnlyMax = 20
	meaningGap     = 0.15
	// A title that is, or contains, what was typed comes before everything
	// that merely ranks well in both lists.
	boostTitleIs     = 1.0
	boostTitlePhrase = 0.5
)

// Blend makes one list of both: reciprocal-rank fusion (each list gives
// 1/(60+rank)), with a title that is or contains what was typed lifted above
// the rest. A hit by meaning that has none of the words is kept only among
// the first twenty of its kind and only within 0.15 of the best score by
// meaning. Ties go to the smaller ID, so the order is always the same.
func Blend(words []Word, meaning []Meaning) []Ranked {
	at := map[string]int{}
	var out []Ranked
	for i, w := range words {
		r := Ranked{ID: w.ID, WordRank: i + 1, Score: 1 / float64(rrfK+i+1)}
		switch w.Class {
		case TitleIs:
			r.Score += boostTitleIs
		case TitlePhrase:
			r.Score += boostTitlePhrase
		}
		at[w.ID] = len(out)
		out = append(out, r)
	}
	only := 0
	for i, m := range meaning {
		if j, ok := at[m.ID]; ok {
			out[j].MeaningRank = i + 1
			out[j].Score += 1 / float64(rrfK+i+1)
			continue
		}
		if only >= meaningOnlyMax || m.Score < meaning[0].Score-meaningGap {
			continue
		}
		only++
		at[m.ID] = len(out)
		out = append(out, Ranked{ID: m.ID, ByMeaning: true, MeaningRank: i + 1, Score: 1 / float64(rrfK+i+1)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ---- snippets ----

// Seg is a piece of a snippet. M marks a piece that matched a word typed.
type Seg struct {
	T string `json:"t"`
	M bool   `json:"m,omitempty"`
}

// SnippetLen is about how long a snippet is, in characters.
const SnippetLen = 240

var (
	reToken = regexp.MustCompile(`!?\[\[[^\]\n]*\]\]|@\[user:[a-z0-9-]+\]`)
	reMark  = regexp.MustCompile("(?m)^[ \\t]*(#{1,6}|>|[-*+]|\\d+[.)])[ \\t]+|[*_~`]+|\\[[ xX]\\][ \\t]")
	reSpace = regexp.MustCompile(`\s+`)
)

// Plain is a piece of Markdown as one line of plain text: tokens and markup
// removed, white space collapsed.
func Plain(md string) string {
	text := reToken.ReplaceAllString(md, "")
	text = reMark.ReplaceAllString(text, "")
	return strings.TrimSpace(reSpace.ReplaceAllString(text, " "))
}

// Place finds where in a text most of the words occur close together: the
// byte offset of the first word of the earliest stretch of about a snippet's
// length that holds the most different words. ok is false if none occurs.
// words are lower case.
func Place(text string, words []string) (offset int, ok bool) {
	lower := strings.ToLower(text)
	if len(lower) != len(text) {
		return 0, false // a case mapping changed the length: offsets would not fit
	}
	type occ struct{ pos, word int }
	var occs []occ
	for wi, w := range words {
		if w == "" {
			continue
		}
		for from := 0; len(occs) < 4000; {
			i := strings.Index(lower[from:], w)
			if i < 0 {
				break
			}
			occs = append(occs, occ{from + i, wi})
			from += i + len(w)
		}
	}
	if len(occs) == 0 {
		return 0, false
	}
	sort.Slice(occs, func(i, j int) bool { return occs[i].pos < occs[j].pos })
	best, bestN := 0, 0
	for i, o := range occs {
		seen := map[int]bool{}
		for j := i; j < len(occs) && occs[j].pos < o.pos+SnippetLen; j++ {
			seen[occs[j].word] = true
		}
		if len(seen) > bestN {
			best, bestN = i, len(seen)
		}
	}
	return occs[best].pos, true
}

// Snippet cuts about max characters out of a Markdown text around a byte
// offset (a little before it, the rest after), at word boundaries, as plain
// text, and marks the words in it. With no words nothing is marked.
func Snippet(md string, offset int, words []string, max int) []Seg {
	if offset < 0 || offset > len(md) {
		offset = 0
	}
	start := offset - max/4
	if start <= 0 {
		start = 0
	} else {
		start = wordStart(md, start)
	}
	// Bytes, not characters: generous, and cut to characters below.
	end := min(len(md), start+max*4)
	for end < len(md) && !utf8.RuneStart(md[end]) {
		end++
	}
	plain := Plain(md[start:end])
	cut := false
	if r := []rune(plain); len(r) > max {
		n := max
		for n > max*3/4 && !unicode.IsSpace(r[n]) {
			n--
		}
		plain, cut = strings.TrimSpace(string(r[:n])), true
	}
	if plain == "" {
		return nil
	}
	if start > 0 {
		plain = "… " + plain
	}
	if cut || end < len(md) {
		plain += " …"
	}
	return Mark(plain, words)
}

// wordStart moves a byte offset back to the start of the word it is in.
func wordStart(s string, i int) int {
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	for i > 0 {
		r, n := utf8.DecodeLastRuneInString(s[:i])
		if unicode.IsSpace(r) {
			break
		}
		i -= n
	}
	return i
}

// Mark splits a plain text into pieces, marking every occurrence of a word.
func Mark(plain string, words []string) []Seg {
	lower := strings.ToLower(plain)
	if len(lower) != len(plain) || len(words) == 0 {
		return []Seg{{T: plain}}
	}
	type span struct{ a, b int }
	var spans []span
	for _, w := range words {
		if w == "" {
			continue
		}
		for from := 0; ; {
			i := strings.Index(lower[from:], w)
			if i < 0 {
				break
			}
			spans = append(spans, span{from + i, from + i + len(w)})
			from += i + len(w)
		}
	}
	if len(spans) == 0 {
		return []Seg{{T: plain}}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].a < spans[j].a })
	var out []Seg
	at := 0
	for _, sp := range spans {
		if sp.a < at { // overlaps the one before
			if sp.b > at {
				out[len(out)-1].T += plain[at:sp.b]
				at = sp.b
			}
			continue
		}
		if sp.a > at {
			out = append(out, Seg{T: plain[at:sp.a]})
		}
		out = append(out, Seg{T: plain[sp.a:sp.b], M: true})
		at = sp.b
	}
	if at < len(plain) {
		out = append(out, Seg{T: plain[at:]})
	}
	return out
}

// Text is the plain text of a snippet.
func Text(segs []Seg) string {
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.T)
	}
	return b.String()
}

// ---- finding a passage again in the text it was made from ----

// norm reduces a text to its letters and digits in lower case and says, for
// each, where it stood (a byte offset).
func norm(s string) (letters []rune, at []int) {
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters = append(letters, unicode.ToLower(r))
			at = append(at, i)
		}
	}
	return letters, at
}

// probeLen is how many letters of a passage are looked for in the text.
const probeLen = 32

// Locate finds a plain-text passage (markup removed, tokens replaced) again
// in the Markdown it was made from, and returns the byte offset where it
// begins. It compares letters and digits only, and tries the beginning of
// the passage, then two places further in. ok is false if none is found.
func Locate(md, passage string) (offset int, ok bool) {
	body, at := norm(md)
	want, _ := norm(passage)
	if len(want) == 0 || len(body) == 0 {
		return 0, false
	}
	hay := string(body)
	for _, from := range []int{0, len(want) / 3, 2 * len(want) / 3} {
		probe := want[from:min(len(want), from+probeLen)]
		if len(probe) < 8 {
			continue
		}
		i := strings.Index(hay, string(probe))
		if i < 0 {
			continue
		}
		return at[utf8.RuneCountInString(hay[:i])], true
	}
	return 0, false
}

// Page cuts one page out of a list of n: the half-open range [from, to).
// limit ≤ 0 or above max means max; an offset beyond the end gives an empty
// page.
func Page(n, offset, limit, max int) (from, to int) {
	if limit <= 0 || limit > max {
		limit = max
	}
	if offset < 0 {
		offset = 0
	}
	from = min(offset, n)
	return from, min(n, from+limit)
}
