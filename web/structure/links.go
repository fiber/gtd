// Package structure holds what gives a pile of notes some order without a
// model: links one could make between notes, notes with nothing in them,
// and the check that a reorganised text still says what the original said.
// It is pure: plain functions over text, no I/O.
package structure

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Doc is a note as link suggestions see it.
type Doc struct {
	ID    string
	Title string
	Body  string
	// Names are other names the note answers to: the file it was imported
	// as, without its extension.
	Names []string
}

// Kinds of suggestion.
const (
	// Mention: the text names another note's title. The suggestion turns
	// that passage into a link.
	Mention = "mention"
	// Unresolved: the text has a wiki or Markdown link whose target is the
	// title or file name of exactly one note (what an import leaves behind).
	Unresolved = "unresolved"
)

// Suggestion is one link that could be made in a note's body.
type Suggestion struct {
	Target string `json:"target"` // the note to link to
	Kind   string `json:"kind"`
	// Start and End are byte offsets into the body: what is replaced.
	Start int `json:"start"`
	End   int `json:"end"`
	// Token is what goes there: [[id]] or [[id|label]].
	Token string `json:"token"`
}

// MaxPerNote is how many suggestions one note gets at most.
const MaxPerNote = 20

type entry struct {
	words []string
	id    string
}

// Index answers which note a phrase names. A title two notes share names
// neither: such a link would be a guess.
type Index struct {
	ids   map[string]bool
	names map[string]string  // normalised title or file name → note id; "" when ambiguous
	first map[string][]entry // titles that may be mentioned, by their first word
}

// words splits text into its words, lower-cased: runs of letters and digits.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func norm(s string) string { return strings.Join(words(s), " ") }

// mentionable says whether a title is distinctive enough to look for in
// running text: at least two words or eight characters, and not made of
// numbers only (a date as a title would match every mention of that day).
func mentionable(ws []string) bool {
	letters := false
	for _, w := range ws {
		n := 0
		for _, r := range w {
			if unicode.IsLetter(r) {
				n++
			}
		}
		letters = letters || n >= 3
	}
	return letters && (len(ws) >= 2 || len([]rune(strings.Join(ws, " "))) >= 8)
}

// NewIndex builds the index of the notes that may be linked to.
func NewIndex(docs []Doc) *Index {
	x := &Index{ids: map[string]bool{}, names: map[string]string{}, first: map[string][]entry{}}
	titles := map[string]string{}
	add := func(m map[string]string, key, id string) {
		if key == "" {
			return
		}
		if old, ok := m[key]; ok && old != id {
			m[key] = "" // two notes: ambiguous
			return
		}
		m[key] = id
	}
	for _, d := range docs {
		x.ids[d.ID] = true
		add(titles, norm(d.Title), d.ID)
		add(x.names, norm(d.Title), d.ID)
		for _, n := range d.Names {
			add(x.names, norm(n), d.ID)
		}
	}
	for key, id := range titles {
		if ws := strings.Fields(key); id != "" && mentionable(ws) {
			x.first[ws[0]] = append(x.first[ws[0]], entry{ws, id})
		}
	}
	for _, list := range x.first { // the longest title first: "Data store plan" before "Data store"
		sort.Slice(list, func(i, j int) bool {
			if len(list[i].words) != len(list[j].words) {
				return len(list[i].words) > len(list[j].words)
			}
			return list[i].id < list[j].id
		})
	}
	return x
}

var (
	// What is a link or a token already.
	reWiki = regexp.MustCompile(`(!?)\[\[([^\]\n|]+)(?:\|([^\]\n]*))?\]\]`)
	// A Markdown link. Its target may hold spaces: notes written elsewhere
	// point at files by their names.
	reMDLink = regexp.MustCompile(`(!?)\[([^\]\n]*)\]\(<?([^)\n"<>]+?)>?(?:\s+"[^"\n]*")?\)`)
	reUser   = regexp.MustCompile(`@\[user:[a-z0-9-]+\]`)
	reURL    = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s)>\]]+`)
	reFence  = regexp.MustCompile("(?ms)^[ \\t]*(```|~~~).*?^[ \\t]*(```|~~~)[ \\t]*$")
	reCode   = regexp.MustCompile("`[^`\n]+`")
	reItemID = regexp.MustCompile(`^[0-9A-Za-z_-]{1,40}$`)
)

type span struct{ a, b int }

// protected returns the parts of a body where no mention is looked for:
// code, links and tokens that are there already, addresses.
func protected(body string) []span {
	var out []span
	for _, re := range []*regexp.Regexp{reFence, reCode, reWiki, reMDLink, reUser, reURL} {
		for _, m := range re.FindAllStringIndex(body, -1) {
			out = append(out, span{m[0], m[1]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].a < out[j].a })
	return out
}

func inside(spans []span, a, b int) bool {
	for _, s := range spans {
		if a < s.b && b > s.a {
			return true
		}
	}
	return false
}

type word struct {
	text string
	a, b int
}

// wordsAt returns the words of a body with their places.
func wordsAt(body string) []word {
	var out []word
	start := -1
	for i, r := range body {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, word{strings.ToLower(body[start:i]), start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, word{strings.ToLower(body[start:]), start, len(body)})
	}
	return out
}

// Suggest returns the links that could be made in d's body, in the order
// they stand in the text: at most one per target, none to a note that is
// linked already or to d itself. allow, if not nil, says which targets may
// be offered (the caller's rule about spaces).
func (x *Index) Suggest(d Doc, allow func(target string) bool) []Suggestion {
	if strings.TrimSpace(d.Body) == "" {
		return nil
	}
	linked := map[string]bool{d.ID: true}
	for _, m := range reWiki.FindAllStringSubmatch(d.Body, -1) {
		if x.ids[m[2]] {
			linked[m[2]] = true
		}
	}
	ok := func(id string) bool { return id != "" && !linked[id] && (allow == nil || allow(id)) }
	var out []Suggestion
	take := func(s Suggestion) {
		linked[s.Target] = true
		out = append(out, s)
	}

	// Links that point at a note by its name.
	fences := protectedBy(d.Body, reFence, reCode)
	for _, m := range reWiki.FindAllStringSubmatchIndex(d.Body, -1) {
		bang, inner, label := d.Body[m[2]:m[3]], d.Body[m[4]:m[5]], ""
		if m[6] >= 0 {
			label = d.Body[m[6]:m[7]]
		}
		if bang != "" || inside(fences, m[0], m[1]) || strings.HasPrefix(inner, "att:") || x.ids[inner] {
			continue
		}
		name, _, _ := strings.Cut(inner, "#") // [[Title#Section]]
		if id := x.names[norm(name)]; ok(id) {
			take(Suggestion{Target: id, Kind: Unresolved, Start: m[0], End: m[1], Token: token(id, label, name)})
		}
	}
	for _, m := range reMDLink.FindAllStringSubmatchIndex(d.Body, -1) {
		bang, text, target := d.Body[m[2]:m[3]], d.Body[m[4]:m[5]], d.Body[m[6]:m[7]]
		if bang != "" || inside(fences, m[0], m[1]) || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "#") {
			continue
		}
		target, _, _ = strings.Cut(strings.TrimSpace(target), "#")
		if dec, err := url.PathUnescape(target); err == nil {
			target = dec
		}
		base := path.Base(strings.ReplaceAll(target, "\\", "/"))
		base = strings.TrimSuffix(strings.TrimSuffix(base, ".markdown"), ".md")
		if id := x.names[norm(base)]; ok(id) {
			take(Suggestion{Target: id, Kind: Unresolved, Start: m[0], End: m[1], Token: token(id, text, base)})
		}
	}

	// Titles named in the running text.
	prot := protected(d.Body)
	ws := wordsAt(d.Body)
	for i := 0; i < len(ws) && len(out) < MaxPerNote; i++ {
		for _, e := range x.first[ws[i].text] {
			if !ok(e.id) || i+len(e.words) > len(ws) {
				continue
			}
			match := true
			for j := 1; j < len(e.words) && match; j++ {
				gap := d.Body[ws[i+j-1].b:ws[i+j].a]
				match = ws[i+j].text == e.words[j] && !strings.ContainsAny(gap, ".!?\n")
			}
			a, b := ws[i].a, ws[i+len(e.words)-1].b
			if !match || inside(prot, a, b) {
				continue
			}
			take(Suggestion{Target: e.id, Kind: Mention, Start: a, End: b, Token: token(e.id, d.Body[a:b], "")})
			i += len(e.words) - 1
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	if len(out) > MaxPerNote {
		out = out[:MaxPerNote]
	}
	return out
}

func protectedBy(body string, res ...*regexp.Regexp) []span {
	var out []span
	for _, re := range res {
		for _, m := range re.FindAllStringIndex(body, -1) {
			out = append(out, span{m[0], m[1]})
		}
	}
	return out
}

// token is the link token for a target. The words that stood there are kept
// as its label, unless they are the target's own name: then the reader gets
// the note's title, which follows it when it is renamed.
func token(id, label, name string) string {
	label = strings.Join(strings.Fields(strings.NewReplacer("]", " ", "[", " ", "|", " ").Replace(label)), " ")
	if label == "" || norm(label) == norm(name) && name != "" {
		return "[[" + id + "]]"
	}
	return "[[" + id + "|" + label + "]]"
}

// Apply makes the given suggestions in a body. They must come from Suggest
// on this very body; overlapping ones are skipped.
func Apply(body string, sugg []Suggestion) string {
	list := append([]Suggestion(nil), sugg...)
	sort.Slice(list, func(i, j int) bool { return list[i].Start > list[j].Start })
	limit := len(body) + 1
	for _, s := range list {
		if s.Start < 0 || s.End > len(body) || s.Start >= s.End || s.End > limit {
			continue
		}
		body = body[:s.Start] + s.Token + body[s.End:]
		limit = s.Start
	}
	return body
}

// Passage returns what stands around a suggestion, for showing it: up to
// around characters before and after on the same line, and the part itself.
func Passage(body string, s Suggestion, around int) (before, match, after string) {
	if s.Start < 0 || s.End > len(body) || s.Start > s.End {
		return "", "", ""
	}
	a := strings.LastIndexByte(body[:s.Start], '\n') + 1
	b := strings.IndexByte(body[s.End:], '\n')
	if b < 0 {
		b = len(body)
	} else {
		b += s.End
	}
	before, match, after = body[a:s.Start], body[s.Start:s.End], body[s.End:b]
	if r := []rune(before); len(r) > around {
		before = "…" + string(r[len(r)-around:])
	}
	if r := []rune(after); len(r) > around {
		after = string(r[:around]) + "…"
	}
	return before, match, after
}

// SeeAlso returns body with a link to id under a "See also" heading at its
// end. The heading is made once; a note that is linked there already (or
// anywhere in the body) is not linked twice: ok is then false.
func SeeAlso(body, id, heading string) (out string, ok bool) {
	if !reItemID.MatchString(id) || strings.Contains(body, "[["+id+"]]") || strings.Contains(body, "[["+id+"|") {
		return body, false
	}
	line := "- [[" + id + "]]"
	trimmed := strings.TrimRight(body, " \t\n")
	head := "## " + heading
	if at := strings.LastIndex(trimmed, head); at >= 0 && (at == 0 || trimmed[at-1] == '\n') {
		// The section is the last one if nothing but list lines follow it.
		rest := strings.TrimSpace(trimmed[at+len(head):])
		last := true
		for _, l := range strings.Split(rest, "\n") {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "- ") {
				last = false
			}
		}
		if last {
			return trimmed + "\n" + line + "\n", true
		}
	}
	if trimmed == "" {
		return head + "\n\n" + line + "\n", true
	}
	return trimmed + "\n\n" + head + "\n\n" + line + "\n", true
}

// LinksTo returns the ids a body links to with [[id]] tokens, in order,
// each once.
func LinksTo(body string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range reWiki.FindAllStringSubmatch(body, -1) {
		if id := m[2]; m[1] == "" && !strings.HasPrefix(id, "att:") && reItemID.MatchString(id) && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
