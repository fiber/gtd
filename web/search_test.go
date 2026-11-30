package web

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/web/find"
)

// TestBlendedSearch: one list of hits by words and by meaning, each with the
// place that matched; the filters; the quick first answer; "Similar"; "Find
// similar" for a selection; and what must not be shown.
func TestBlendedSearch(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")

	filler := func(word string, n int) string {
		return strings.TrimSpace(strings.Repeat(word+" ", n))
	}
	// A long note: its last section is about something of its own.
	var long strings.Builder
	long.WriteString("# Logbook\n\n")
	for i := range 12 {
		fmt.Fprintf(&long, "## Leg %d\n\n%s\n\n", i+1, filler("wind tide harbour sail", 80))
	}
	long.WriteString("## Winter\n\nThe diesel heater needs a new glow plug before the frost, and the **chimney** a sweep.\n")
	logbook := robin.create("robin", map[string]any{"kind": "note", "title": "Logbook of the summer", "body": long.String()})
	heater := robin.create("robin", map[string]any{"kind": "note", "title": "Heater", "body": "Order a glow plug for the diesel heater.\n\nAsk the yard about the frost."})
	robin.create("robin", map[string]any{"kind": "note", "title": "Apple cake", "body": "Flour, butter, apples and cinnamon."})
	project := robin.create("robin", map[string]any{"kind": "project", "title": "Winter storage"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Book the crane for the heater inspection", "project": project})
	archived := robin.create("robin", map[string]any{"kind": "note", "title": "Old heater manual", "body": "The heater of 1998."})
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": archived, "base_rev": 1,
		"changes": []map[string]any{{"field": "state", "new": "archived"}}}}}, nil)
	private := robin.create("robin", map[string]any{"kind": "note", "title": "Sealed", "body": "diesel heater glow plug frost, privately", "restrict": "no_ai"})
	shared := robin.create("net", map[string]any{"kind": "note", "title": "Yard heater rules", "body": "No diesel heater may run unattended in the hall."})
	jo.create("jo", map[string]any{"kind": "note", "title": "Jo's heater", "body": "diesel heater glow plug frost"})

	titles := func(hits []Hit) string {
		var out []string
		for _, h := range hits {
			x := h.Title
			if h.Similar {
				x += "~"
			}
			out = append(out, x)
		}
		return strings.Join(out, " | ")
	}
	byID := func(hits []Hit, id string) *Hit {
		for i := range hits {
			if hits[i].ID == id {
				return &hits[i]
			}
		}
		return nil
	}

	// Without an index: words only, with a snippet and the words marked.
	var res SearchResult
	robin.ok("GET", "/api/v1/search?q=glow+plug", nil, &res)
	if res.Semantic != embed.StateOff || byID(res.Hits, heater) == nil || byID(res.Hits, logbook) == nil || byID(res.Hits, private) == nil {
		t.Fatalf("words only: %s (%s)", titles(res.Hits), res.Semantic)
	}
	h := byID(res.Hits, logbook)
	if text := find.Text(h.Snippet); !strings.Contains(text, "diesel heater needs a new glow plug") || strings.Contains(text, "**") || h.At == nil {
		t.Fatalf("the logbook's snippet: %q at %v", text, h.At)
	}
	// Where it is on the page: the block that holds the offset.
	var where struct{ Block int }
	robin.ok("GET", fmt.Sprintf("/api/v1/items/%s/block?at=%d", logbook, *h.At), nil, &where)
	if where.Block != 26 {
		t.Errorf("the logbook's hit is in block %d, want 26", where.Block)
	}
	if code, _ := jo.do("GET", fmt.Sprintf("/api/v1/items/%s/block?at=0", logbook), nil, nil); code == 200 {
		t.Error("jo asked for a block of robin's note")
	}
	if code, _ := robin.do("GET", fmt.Sprintf("/api/v1/items/%s/block?at=999999", logbook), nil, nil); code != 400 {
		t.Errorf("an offset beyond the text: %d", code)
	}
	var marked []string
	for _, seg := range h.Snippet {
		if seg.M {
			marked = append(marked, seg.T)
		}
	}
	if strings.Join(marked, " ") != "glow plug" {
		t.Errorf("marked %v", marked)
	}
	// The block is on the page: the body is rendered with an anchor per block.
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+logbook, nil, &iv)
	if !strings.Contains(iv.BodyHTML, `<p id="b26">The diesel heater`) || !strings.Contains(iv.BodyHTML, `<h1 id="b0">Logbook</h1>`) {
		t.Errorf("anchors in the body: %.200s", iv.BodyHTML)
	}
	// A title that is what was typed comes first; where it lives is said.
	robin.ok("GET", "/api/v1/search?q=heater", nil, &res)
	if res.Hits[0].ID != heater || res.Total != len(res.Hits) || len(res.Open) != 4 {
		t.Errorf("title match first: %s (total %d, open %d)", titles(res.Hits), res.Total, len(res.Open))
	}
	for _, h := range res.Hits {
		if h.Kind == "action" && h.ProjectTitle != "Winter storage" || h.SpaceName == "" {
			t.Errorf("where %q lives: %+v", h.Title, h)
		}
	}
	// How each was found, how many of each kind have the word, and, when the
	// page asks for groups, what one does before what one wrote down.
	if h := byID(res.Hits, heater); h.Match != "title" || byID(res.Hits, logbook).Match != "text" {
		t.Errorf("where the word is: %q in the title, the logbook %q", h.Match, byID(res.Hits, logbook).Match)
	}
	if res.ByWords != len(res.Hits) || res.ByMeaning != 0 || res.Grouped || res.Counts["note"]+res.Counts["action"]+res.Counts["project"] != res.ByWords || res.Counts["action"] != 1 {
		t.Errorf("counts: %d by words, %d by meaning, %v", res.ByWords, res.ByMeaning, res.Counts)
	}
	var grouped, newest, onlyNotes SearchResult
	robin.ok("GET", "/api/v1/search?q=heater&group=1", nil, &grouped)
	rank := map[string]int{"project": 0, "action": 1, "note": 3}
	for i := 1; i < len(grouped.Hits); i++ {
		if rank[grouped.Hits[i-1].Kind] > rank[grouped.Hits[i].Kind] {
			t.Errorf("grouped: %s", titles(grouped.Hits))
		}
	}
	if !grouped.Grouped || grouped.Hits[0].Kind == "note" {
		t.Errorf("grouped: %v, first a %s", grouped.Grouped, grouped.Hits[0].Kind)
	}
	robin.ok("GET", "/api/v1/search?q=heater&group=1&sort=new", nil, &newest)
	for i := 1; i < len(newest.Hits); i++ {
		if newest.Hits[i-1].Created.Before(newest.Hits[i].Created) {
			t.Errorf("newest first: %s", titles(newest.Hits))
		}
	}
	robin.ok("GET", "/api/v1/search?q=heater&group=1&kind=note", nil, &onlyNotes)
	if onlyNotes.Grouped || newest.Grouped || onlyNotes.Counts["action"] != 1 || len(onlyNotes.Hits) != onlyNotes.Counts["note"] {
		t.Errorf("one kind: grouped %v, counts %v, %d hits", onlyNotes.Grouped, onlyNotes.Counts, len(onlyNotes.Hits))
	}
	// Filters.
	for query, want := range map[string]string{
		"q=heater&kind=action":  "Book the crane for the heater inspection",
		"q=heater&space=net":    "Yard heater rules",
		"q=manual&archived=0":   "",
		"q=manual":              "Old heater manual",
		"q=heater&kind=project": "",
	} {
		robin.ok("GET", "/api/v1/search?"+query, nil, &res)
		if got := titles(res.Hits); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}

	s.index(9)
	s.srv.Embed.SearchThreshold = 0.2
	// The quick answer has the words only and says more is coming; the full
	// one adds what is close in meaning, with the passage that is.
	robin.ok("GET", "/api/v1/search?phase=words&q=chimney+sweep+glow", nil, &res)
	if res.Semantic != "pending" || titles(res.Hits) != "Logbook of the summer" {
		t.Errorf("quick answer: %s (%s)", titles(res.Hits), res.Semantic)
	}
	robin.ok("GET", "/api/v1/search?q=chimney+sweep+glow", nil, &res)
	if res.Semantic != embed.StateOK || res.Hits[0].ID != logbook || res.Hits[0].Similar || res.Hits[0].Score <= 0 {
		t.Fatalf("blended: %s (%s)", titles(res.Hits), res.Semantic)
	}
	// By meaning only: the long note is found by its last passage, which is
	// what the snippet shows and where its page opens.
	robin.ok("GET", "/api/v1/search?q=frost+heater+plug+chimney+diesel+sweeping", nil, &res)
	h = byID(res.Hits, logbook)
	if h == nil || !h.Similar || h.At == nil || *h.At < len(long.String())-200 || !strings.Contains(find.Text(h.Snippet), "glow plug") {
		t.Fatalf("by meaning: %s; the logbook: %+v", titles(res.Hits), h)
	}
	if byID(res.Hits, heater) == nil || strings.Contains(titles(res.Hits), "Jo's") {
		t.Errorf("by meaning: %s", titles(res.Hits))
	}
	// A confidential note is never quoted; a private one is the user's own
	// to read, and marked for the Privacy switch.
	if p := byID(res.Hits, private); p == nil || !p.Veil || p.Snippet == nil {
		t.Errorf("the private note: %+v", p)
	}

	// "Similar": what is like one item, nearest first, by passages.
	robin.ok("GET", "/api/v1/search?similar="+heater, nil, &res)
	if res.SimilarTo == nil || res.SimilarTo.ID != heater || len(res.Hits) == 0 || byID(res.Hits, heater) != nil || byID(res.Hits, logbook) == nil {
		t.Fatalf("similar: %s %+v", titles(res.Hits), res.SimilarTo)
	}
	for _, h := range res.Hits {
		if !h.Similar || h.Score <= 0 {
			t.Errorf("similar hit %+v", h)
		}
	}
	if h := byID(res.Hits, logbook); !strings.Contains(find.Text(h.Snippet), "glow plug") {
		t.Errorf("similar: the logbook's passage: %q", find.Text(h.Snippet))
	}
	// A note's page: related notes carry the passage that is close.
	robin.ok("GET", "/api/v1/items/"+heater, nil, &iv)
	found := false
	for _, rn := range iv.RelatedNotes {
		if rn.ID == logbook {
			found = strings.Contains(find.Text(rn.Snippet), "glow plug") && rn.At != nil
		}
	}
	if !found {
		t.Errorf("related notes of the heater note: %+v", iv.RelatedNotes)
	}

	// "Find similar" for a selection. The test embedder is not in this
	// process, so the text counts as leaving: an open note's may, a
	// restricted one's may not.
	var like struct {
		State string
		Hits  []likeHit
	}
	robin.ok("POST", "/api/v1/like", map[string]any{"text": "a glow plug for the diesel heater", "from": heater}, &like)
	if like.State != embed.StateOK || len(like.Hits) == 0 || like.Hits[0].ID != logbook || !strings.Contains(find.Text(like.Hits[0].Snippet), "glow plug") {
		t.Fatalf("like: %+v", like)
	}
	for _, h := range like.Hits {
		if h.ID == heater || h.Title == "Jo's heater" || h.Written == "" {
			t.Errorf("like hit %+v", h.Hit)
		}
	}
	if code, body := robin.do("POST", "/api/v1/like", map[string]any{"text": "diesel heater glow plug", "from": private}, nil); code == 200 {
		t.Errorf("a selection from a private note went to the embedder: %s", body)
	}
	for _, bad := range []map[string]any{{"text": "x", "from": heater}, {"text": strings.Repeat("x", 2001), "from": heater}, {"text": "diesel heater", "from": "nope"}} {
		if code, _ := robin.do("POST", "/api/v1/like", bad, nil); code == 200 {
			t.Errorf("like accepted %v", bad)
		}
	}
	if code, _ := jo.do("POST", "/api/v1/like", map[string]any{"text": "diesel heater", "from": heater}, nil); code == 200 {
		t.Error("jo found passages like a selection from robin's note")
	}
	if code, _ := jo.do("GET", "/api/v1/search?similar="+heater, nil, nil); code == 200 {
		t.Error("jo searched by robin's note")
	}

	// MCP: the same list, with the snippet as text; what is withheld from
	// the assistant is not found.
	m := s.mcp("robin", "mcp")
	text := fmt.Sprint(m.ok("search", map[string]any{"query": "glow plug"}))
	if !strings.Contains(text, "diesel heater needs a new glow plug") || strings.Contains(text, "privately") || strings.Contains(text, "Sealed") {
		t.Errorf("mcp search: %s", text)
	}
	_, _ = shared, archived
}

// TestNotesPages: the Notes list comes in pages; the counts are of the whole
// filter.
func TestNotesPages(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	var ops []map[string]any
	flush := func() {
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": ops}, nil)
		ops = nil
	}
	for i := range 130 {
		if len(ops) == 50 {
			flush()
		}
		state := "filed"
		if i%10 == 0 {
			state = "unsorted"
		}
		body := "plain"
		if i%2 == 0 {
			body = "even numbered"
		}
		ops = append(ops, map[string]any{"type": "create", "payload": map[string]any{"kind": "note", "title": fmt.Sprintf("Note %03d", i), "body": body, "state": state}})
	}
	flush()
	var nl struct {
		Notes  []Brief
		Counts map[string]int
		Total  int
		Offset int
	}
	seen := map[string]bool{}
	for _, c := range []struct {
		query         string
		n, total, off int
	}{
		{"", 50, 130, 0}, {"offset=50", 50, 130, 50}, {"offset=100", 30, 130, 100}, {"offset=500", 0, 130, 130},
		{"q=even", 50, 65, 0}, {"q=even&offset=50", 15, 65, 50}, {"state=unsorted", 13, 13, 0}, {"limit=200", 130, 130, 0}, {"limit=9999", 130, 130, 0},
	} {
		robin.ok("GET", "/api/v1/notes?"+c.query, nil, &nl)
		if len(nl.Notes) != c.n || nl.Total != c.total || nl.Offset != c.off {
			t.Errorf("%q: %d notes, total %d, offset %d; want %d, %d, %d", c.query, len(nl.Notes), nl.Total, nl.Offset, c.n, c.total, c.off)
		}
		if !strings.Contains(c.query, "q=") && !strings.Contains(c.query, "state=") && nl.Counts["filed"] != 117 || !strings.Contains(c.query, "q=") && nl.Counts["unsorted"] != 13 {
			t.Errorf("%q: counts %v", c.query, nl.Counts)
		}
		if c.query == "" || strings.HasPrefix(c.query, "offset=") {
			for _, n := range nl.Notes {
				if seen[n.ID] {
					t.Errorf("%q: %s listed twice", c.query, n.Title)
				}
				seen[n.ID] = true
			}
		}
	}
	if len(seen) != 130 {
		t.Errorf("the pages hold %d notes, want 130", len(seen))
	}
	// An assistant's list says how many more there are.
	m := s.mcp("robin", "mcp")
	if out := m.ok("list_notes", map[string]any{"limit": 10}); fmt.Sprint(out["more"]) != "120" {
		t.Errorf("list_notes: more = %v", out["more"])
	}
}

func TestBlockOf(t *testing.T) {
	src := "# Title\n\nFirst paragraph\nover two lines.\n\n- one\n- two\n\n```\ncode\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nLast."
	for _, c := range []struct {
		at   string
		want int
	}{{"Title", 0}, {"First", 1}, {"two lines", 1}, {"two\n", 2}, {"code", 2}, {"| 1", 4}, {"Last", 5}} {
		if got := blockOf(src, strings.Index(src, c.at)); got != c.want {
			t.Errorf("blockOf(%q) = %d, want %d", c.at, got, c.want)
		}
	}
	html := renderBody(src, tokens{})
	for _, want := range []string{`<h1 id="b0">`, `<p id="b1">`, `<ul id="b2">`, `<pre><code>`, `<table id="b4">`, `<p id="b5">`} {
		if !strings.Contains(html, want) {
			t.Errorf("no %s in %s", want, html)
		}
	}
	if strings.Contains(renderMarkdown(src, tokens{}), ` id="b`) {
		t.Error("anchors outside an item's body")
	}
}
