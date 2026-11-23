package structure

import (
	"strings"
	"testing"
	"time"
)

func docs() []Doc {
	return []Doc{
		{ID: "A1", Title: "Data store plan", Body: "x"},
		{ID: "A2", Title: "Data store", Body: "x", Names: []string{"data-store"}},
		{ID: "A3", Title: "Insulation", Body: "x"},
		{ID: "A4", Title: "Garden", Body: "x"},                                         // one short word: not looked for in text
		{ID: "A5", Title: "2026-11-20", Body: "x"},                                     // numbers only
		{ID: "A6", Title: "Weekly round", Body: "x"},                                   // twice: ambiguous
		{ID: "A7", Title: "Weekly round", Body: "x"},                                   //
		{ID: "A8", Title: "Call notes", Body: "x", Names: []string{"2025 call notes"}}, //
	}
}

// TestSuggestLinks: what is offered as a link, and what is left alone.
func TestSuggestLinks(t *testing.T) {
	x := NewIndex(docs())
	for _, c := range []struct {
		name string
		body string
		want string // target:kind:text → token, joined by " | "
	}{
		{"a title in the text", "We looked at the data store today.", "A2:mention:data store→[[A2|data store]]"},
		{"the longest title wins", "The Data Store Plan is late.", "A1:mention:Data Store Plan→[[A1|Data Store Plan]]"},
		{"one per target", "Data store here. And the data store there.", "A2:mention:Data store→[[A2|Data store]]"},
		{"a long single word", "The insulation is off.", "A3:mention:insulation→[[A3|insulation]]"},
		{"a short single word is noise", "The garden is fine.", ""},
		{"a date is not a mention", "On 2026-11-20 we met.", ""},
		{"an ambiguous title", "After the weekly round.", ""},
		{"across a sentence end is no mention", "We have data. Store it.", ""},
		{"across a line break is no mention", "data\nstore", ""},
		{"part of a word is no mention", "The metadata storehouse.", ""},
		{"linked already", "See [[A2]] for the data store.", ""},
		{"linked already with a label", "See [[A2|the store]] for the data store.", ""},
		{"not inside code", "Run `data store` now.\n\n```\ndata store\n```", ""},
		{"not inside a link's text", "[the data store](https://example.org/x)", ""},
		{"not inside an address", "https://example.org/data store", ""},
		{"a wiki link by title", "See [[Data Store]].", "A2:unresolved:[[Data Store]]→[[A2]]"},
		{"a wiki link by file name with a label", "See [[data-store|the db]].", "A2:unresolved:[[data-store|the db]]→[[A2|the db]]"},
		{"a wiki link with a section", "See [[Insulation#Boiler]].", "A3:unresolved:[[Insulation#Boiler]]→[[A3]]"},
		{"a wiki link to nothing known", "See [[Nowhere]].", ""},
		{"a wiki link to a short title resolves", "See [[Garden]].", "A4:unresolved:[[Garden]]→[[A4]]"},
		{"a Markdown link to a file", "Read [the notes](notes/2025%20call%20notes.md#top).", "A8:unresolved:[the notes](notes/2025%20call%20notes.md#top)→[[A8|the notes]]"},
		{"a Markdown link to a file name with a space", "Read [Call notes](Call notes.md).", "A8:unresolved:[Call notes](Call notes.md)→[[A8]]"},
		{"a Markdown link in angle brackets with a title", `Read [more](<Data store.md> "the store").`, `A2:unresolved:[more](<Data store.md> "the store")→[[A2|more]]`},
		{"no mention inside a link's target", "Read [more](Unknown file about the data store.md).", ""},
		{"a Markdown link to the web stays", "Read [Insulation](https://example.org/insulation.md).", ""},
		{"an image stays", "![Insulation](insulation.md)", ""},
		{"an attachment token stays", "![[att:" + strings.Repeat("ab", 32) + "]] insulation", "A3:mention:insulation→[[A3|insulation]]"},
		{"empty", "  ", ""},
	} {
		d := Doc{ID: "SELF", Title: "Self", Body: c.body}
		var got []string
		sugg := x.Suggest(d, nil)
		for _, s := range sugg {
			got = append(got, s.Target+":"+s.Kind+":"+c.body[s.Start:s.End]+"→"+s.Token)
		}
		if strings.Join(got, " | ") != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, strings.Join(got, " | "), c.want)
		}
	}
	// A note is not offered a link to itself, and the caller may rule targets out.
	if got := x.Suggest(Doc{ID: "A2", Title: "Data store", Body: "The data store and the insulation."}, func(id string) bool { return id != "A3" }); len(got) != 0 {
		t.Errorf("self and a ruled-out target: %+v", got)
	}
	// Apply makes them, last first, so that places stay right.
	body := "The data store plan and the insulation, see [[Garden]]."
	sugg := x.Suggest(Doc{ID: "SELF", Body: body}, nil)
	if got, want := Apply(body, sugg), "The [[A1|data store plan]] and the [[A3|insulation]], see [[A4]]."; got != want {
		t.Errorf("Apply:\n got  %q\n want %q", got, want)
	}
	if got := Apply(body, []Suggestion{{Target: "X", Start: 90, End: 99, Token: "[[X]]"}}); got != body {
		t.Errorf("Apply out of range changed the text: %q", got)
	}
	before, match, after := Passage("line one\nWe looked at the data store today, all of us.\nline three", Suggestion{Start: 26, End: 36}, 10)
	if before != "…ed at the " || match != "data store" || after != " today, al…" {
		t.Errorf("Passage: %q %q %q", before, match, after)
	}
	// Many mentions: capped.
	var many []Doc
	var text []string
	for i := 0; i < 40; i++ {
		title := "Topic number " + string(rune('a'+i%26)) + string(rune('a'+i/26))
		many = append(many, Doc{ID: "M" + title[13:], Title: title})
		text = append(text, title)
	}
	if got := NewIndex(many).Suggest(Doc{ID: "SELF", Body: strings.Join(text, ", ")}, nil); len(got) != MaxPerNote {
		t.Errorf("%d suggestions, want the cap of %d", len(got), MaxPerNote)
	}
}

func TestSeeAlso(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"an empty note", "", "## See also\n\n- [[B1]]\n"},
		{"the first link", "Some text.\n", "Some text.\n\n## See also\n\n- [[B1]]\n"},
		{"the section is there", "Text.\n\n## See also\n\n- [[B0]]\n", "Text.\n\n## See also\n\n- [[B0]]\n- [[B1]]\n"},
		{"the heading is there but text follows it", "## See also\n\n- [[B0]]\n\nMore text.", "## See also\n\n- [[B0]]\n\nMore text.\n\n## See also\n\n- [[B1]]\n"},
	} {
		if got, ok := SeeAlso(c.body, "B1", "See also"); !ok || got != c.want {
			t.Errorf("%s:\n got  %q (%v)\n want %q", c.name, got, ok, c.want)
		}
	}
	for _, body := range []string{"See [[B1]].", "See [[B1|that]]."} {
		if got, ok := SeeAlso(body, "B1", "See also"); ok || got != body {
			t.Errorf("linked twice: %q", got)
		}
	}
	if _, ok := SeeAlso("x", "not an id!", "See also"); ok {
		t.Error("a bad id was linked")
	}
	if got := strings.Join(LinksTo("[[A1]] and [[A2|x]] and [[A1]] and ![[att:"+strings.Repeat("ab", 32)+"]] and [[Not An Id]]"), ","); got != "A1,A2" {
		t.Errorf("LinksTo: %s", got)
	}
}

// TestJudge: which notes are thin, and the one reason given.
func TestJudge(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC) }
	long := "The van is booked for the twelfth and we pick it up at eight in the morning."
	notes := []Note{
		{ID: "empty", Title: "Nothing"},
		{ID: "spaces", Title: "Nothing either", Body: " \n\t"},
		{ID: "file", Title: "A scan", Attachments: 1},
		{ID: "title", Title: "Moving day", Body: "# Moving day\n"},
		{ID: "links", Title: "Links", Body: "- [[A1]]\n- https://example.org/a\n- [a page](https://example.org/b)"},
		{ID: "few-with-link", Title: "Pointer", Body: "See also [[A1]] here"},
		{ID: "short", Title: "Stub", Body: "Call the plumber about the quote."},
		{ID: "full", Title: "Full", Body: long, Created: day(2)},
		{ID: "copy", Title: "A copy", Body: "  " + strings.ToUpper(long) + "\n", Created: day(5)},
		{ID: "copy2", Title: "Another copy", Body: "**" + long + "**", Created: day(9)},
		{ID: "tasks", Title: "Tasks", Body: "- [ ] one\n- [ ] two"},
		{ID: "other", Title: "Other", Body: long + " And the boxes are in the cellar already."},
	}
	got := map[string]Thin{}
	for _, th := range Judge(notes) {
		got[th.ID] = th
	}
	for id, want := range map[string]string{
		"empty": ThinEmpty, "spaces": ThinEmpty, "file": ThinLinksOnly, "title": ThinTitleOnly, "links": ThinLinksOnly,
		"few-with-link": ThinLinksOnly, "short": ThinShort, "copy": ThinDuplicate, "copy2": ThinDuplicate, "tasks": ThinShort,
	} {
		if got[id].Reason != want {
			t.Errorf("%s: %q, want %q", id, got[id].Reason, want)
		}
	}
	for _, id := range []string{"full", "other"} {
		if _, thin := got[id]; thin {
			t.Errorf("%s is listed: %+v", id, got[id])
		}
	}
	if got["copy"].Of != "full" || got["copy2"].Of != "full" {
		t.Errorf("duplicates of: %q %q", got["copy"].Of, got["copy2"].Of)
	}
	for body, want := range map[string]int{
		"":                                 0,
		"one two three":                    3,
		"# A heading\n\n- **bold** item":   4,
		"[[A1]] ![[att:x]] @[user:kim]":    0,
		"see [the page](https://x.y/z) ok": 4,
		"https://example.org/some/path":    0,
		"- [ ] call Kim\n- [x] done":       3,
	} {
		if n := Words(body); n != want {
			t.Errorf("Words(%q) = %d, want %d", body, n, want)
		}
	}
}

// TestPreserved: a reorganised text may gain headings and lose nothing.
func TestPreserved(t *testing.T) {
	original := "Meeting with the plumber. He said the valve is from 1987 and must go; the quote comes on Friday.\nBoxes are in the cellar, see [[A1]].\nCall Kim: she has the key!"
	for _, c := range []struct {
		name            string
		proposed        string
		missing, added  int
		missingContains string
	}{
		{"headings and lists", "## Plumber\n\n- Meeting with the plumber.\n- He said the valve is from 1987 and must go;\n- the quote comes on Friday.\n\n## Moving\n\nBoxes are in the cellar, see [[A1]].\n\n**Call Kim**: she has the key!", 0, 0, ""},
		{"reordered", "Call Kim: she has the key!\n\nBoxes are in the cellar, see [[A1]].\n\nMeeting with the plumber. He said the valve is from 1987 and must go; the quote comes on Friday.", 0, 0, ""},
		{"the same", original, 0, 0, ""},
		{"a sentence dropped", "Meeting with the plumber. He said the valve is from 1987 and must go; the quote comes on Friday.\nCall Kim: she has the key!", 2, 0, "boxes are in the cellar"},
		{"a sentence added", original + "\n\nThe plumber seems reliable.", 0, 1, ""},
		{"a word changed", strings.Replace(original, "1987", "1978", 1), 1, 1, "1987"},
		{"the link dropped", strings.Replace(original, ", see [[A1]]", "", 1), 2, 0, "links or files"},
		{"a link added", original + "\n\n[[A9]]", 1, 1, "links or files"},
		{"empty", "", 7, 0, ""},
	} {
		missing, added := Preserved(original, c.proposed)
		if len(missing) != c.missing || len(added) != c.added || c.missingContains != "" && !strings.Contains(strings.Join(missing, "|"), c.missingContains) {
			t.Errorf("%s: missing %q, added %q", c.name, missing, added)
		}
	}
	// A heading of the original may stay a heading or become a plain line.
	if missing, added := Preserved("# The plan\n\nBuy boxes.", "## Moving\n\nThe plan\n\n- Buy boxes."); len(missing) != 0 || len(added) != 0 {
		t.Errorf("a heading turned into a line: %q %q", missing, added)
	}
}

// TestLabels: a group is named by the words its titles share and the
// others' do not.
func TestLabels(t *testing.T) {
	groups := [][]string{
		{"Boat engine reset", "The boat engine and its session", "Engine notes for the boat", "Boat trip"},
		{"Apfelkuchen backen", "Der Apfelkuchen von Kim", "Notizen zum Kuchen"},
		{"2026-11-20", "A note", "Und noch eine"},
		{},
	}
	got := Labels(groups, 2)
	if got[0] != "boat · engine" && got[0] != "Boat · engine" {
		t.Errorf("group 0: %q", got[0])
	}
	if got[1] != "Apfelkuchen" && !strings.HasPrefix(got[1], "Apfelkuchen · ") {
		t.Errorf("group 1: %q", got[1])
	}
	if got[2] != "" || got[3] != "" {
		t.Errorf("groups without a telling word: %q %q", got[2], got[3])
	}
	if again := Labels(groups, 2); strings.Join(again, "|") != strings.Join(got, "|") {
		t.Errorf("not deterministic: %q %q", got, again)
	}
}
