package find

import (
	"strings"
	"testing"
)

func TestWordClass(t *testing.T) {
	for _, c := range []struct {
		query, title string
		phrase       bool
		want         int
	}{
		{"harbour guide", "Harbour  Guide", true, TitleIs},
		{"harbour guide", "The harbour guide of 2026", true, TitlePhrase},
		{"guide harbour", "Harbour and tide guide", false, TitleWords},
		{"harbour guide", "Sailing", true, TextPhrase},
		{"harbour guide", "Sailing", false, TextWords},
		{"harbour", "Harbour", true, TitleIs},
	} {
		if got := WordClass(strings.Fields(c.query), c.title, c.phrase); got != c.want {
			t.Errorf("WordClass(%q, %q, %v) = %d, want %d", c.query, c.title, c.phrase, got, c.want)
		}
	}
}

func TestBlend(t *testing.T) {
	ids := func(r []Ranked) string {
		var out []string
		for _, x := range r {
			s := x.ID
			if x.ByMeaning {
				s += "~"
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		name    string
		words   []Word
		meaning []Meaning
		want    string
	}{
		{"nothing", nil, nil, ""},
		{"words only keep their order", []Word{{"a", TextWords}, {"b", TextWords}}, nil, "a b"},
		{"meaning only", nil, []Meaning{{"x", .7}, {"y", .6}}, "x~ y~"},
		{"in both lists beats in one", []Word{{"a", TextWords}, {"b", TextWords}}, []Meaning{{"b", .8}, {"x", .7}}, "b a x~"},
		{"a title that is the query comes first, whatever else ranks",
			[]Word{{"a", TextWords}, {"t", TitleIs}}, []Meaning{{"a", .9}, {"x", .8}}, "t a x~"},
		{"a title containing the phrase comes before plain matches",
			[]Word{{"a", TextWords}, {"p", TitlePhrase}}, []Meaning{{"a", .9}}, "p a"},
		{"a weak echo is left out", nil, []Meaning{{"x", .80}, {"y", .70}, {"z", .60}}, "x~ y~"},
		{"a weak hit that also has the words stays", []Word{{"z", TextWords}}, []Meaning{{"x", .80}, {"z", .40}}, "z x~"},
		{"ties go to the smaller id", []Word{{"b", TextWords}}, []Meaning{{"a", .5}}, "a~ b"},
	} {
		if got := ids(Blend(c.words, c.meaning)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// At most twenty hits that have none of the words.
	var many []Meaning
	for i := range 40 {
		many = append(many, Meaning{ID: string(rune('A' + i)), Score: .9})
	}
	if got := Blend(nil, many); len(got) != meaningOnlyMax {
		t.Errorf("%d hits by meaning only, want %d", len(got), meaningOnlyMax)
	}
}

func TestPlaceAndSnippet(t *testing.T) {
	text := "# Winter\n\nLift the boat out in **October**.\n\n" + strings.Repeat("Nothing here about it. ", 30) +
		"\n\nThe engine needs its service, and the engine cover a repair.\n\n- [ ] Book the crane\n"
	off, ok := Place(text, []string{"engine", "cover"})
	if !ok || !strings.HasPrefix(text[off:], "engine needs") {
		t.Fatalf("Place = %d %v: %q", off, ok, text[off:min(len(text), off+20)])
	}
	if _, ok := Place(text, []string{"zebra"}); ok {
		t.Error("a word that is not there was placed")
	}
	// The stretch with the most different words wins over the first single hit.
	two := "cover story. " + strings.Repeat("x ", 300) + "engine cover"
	if off, _ := Place(two, []string{"engine", "cover"}); !strings.HasPrefix(two[off:], "engine cover") {
		t.Errorf("most words together: %q", two[off:])
	}
	segs := Snippet(text, off, []string{"engine", "cover"}, SnippetLen)
	plain := Text(segs)
	var marked []string
	for _, s := range segs {
		if s.M {
			marked = append(marked, s.T)
		}
	}
	if strings.Join(marked, ",") != "engine,engine,cover" || !strings.HasPrefix(plain, "… ") || strings.ContainsAny(plain, "#*[") ||
		!strings.Contains(plain, "Book the crane") || len([]rune(plain)) > SnippetLen+4 {
		t.Errorf("snippet %q, marked %v", plain, marked)
	}
	// From the start, and cut at a word.
	long := strings.Repeat("alpha beta gamma ", 60)
	plain = Text(Snippet(long, 0, nil, 100))
	if strings.HasPrefix(plain, "…") || !strings.HasSuffix(plain, " …") || len([]rune(plain)) > 104 || strings.HasSuffix(strings.TrimSuffix(plain, " …"), "alph") {
		t.Errorf("cut snippet %q", plain)
	}
	if got := Snippet("", 0, nil, 100); got != nil {
		t.Errorf("snippet of nothing: %v", got)
	}
	// Umlauts and other two-byte letters are not cut in the middle.
	de := strings.Repeat("Überfällige Größe über Äpfel. ", 40)
	off, _ = Place(de, []string{"äpfel"})
	if plain = Text(Snippet(de, off, []string{"äpfel"}, 80)); !strings.Contains(plain, "Äpfel") || strings.ContainsRune(plain, '�') {
		t.Errorf("German snippet %q", plain)
	}
}

func TestMark(t *testing.T) {
	join := func(segs []Seg) string {
		var b strings.Builder
		for _, s := range segs {
			if s.M {
				b.WriteString("[" + s.T + "]")
			} else {
				b.WriteString(s.T)
			}
		}
		return b.String()
	}
	for _, c := range []struct {
		plain string
		words []string
		want  string
	}{
		{"The Engine cover", []string{"engine"}, "The [Engine] cover"},
		{"engine engine", []string{"engine"}, "[engine] [engine]"},
		{"harbourmaster", []string{"harbour", "bourm"}, "[harbourm]aster"},
		{"nothing", []string{"x"}, "nothing"},
		{"as it is", nil, "as it is"},
	} {
		if got := join(Mark(c.plain, c.words)); got != c.want {
			t.Errorf("Mark(%q, %v) = %q, want %q", c.plain, c.words, got, c.want)
		}
	}
}

func TestLocate(t *testing.T) {
	md := "# Winter plan\n\nLift the boat out in **October**, before the first storm.\n\n## Engine\n\nSee [[01ABC|the service list]] and change the *impeller* every second year.\n"
	for _, c := range []struct {
		passage string
		prefix  string // what the text at the offset starts with
		ok      bool
	}{
		{"Winter plan\n\nLift the boat out in October, before the first storm.", "Winter plan", true},
		// A token's id stands in the Markdown where the passage has its label:
		// the beginning is not found, a place further in is, in the same block.
		{"Engine\n\nSee the service list and change the impeller every second year.", "list]] and change", true},
		{"change the impeller every second year.", "change the", true},
		{"Something that is not in the text at all, not a word of it.", "", false},
		{"", "", false},
	} {
		off, ok := Locate(md, c.passage)
		if ok != c.ok || ok && !strings.HasPrefix(md[off:], c.prefix) {
			t.Errorf("Locate(%.30q) = %d %v: %.20q", c.passage, off, ok, md[min(off, len(md)):])
		}
	}
}

func TestPage(t *testing.T) {
	for _, c := range []struct{ n, offset, limit, from, to int }{
		{120, 0, 50, 0, 50}, {120, 100, 50, 100, 120}, {120, 500, 50, 120, 120}, {10, 0, 0, 0, 10},
		{1000, 0, 0, 0, 200}, {1000, 0, 5000, 0, 200}, {5, -3, 2, 0, 2},
	} {
		if from, to := Page(c.n, c.offset, c.limit, 200); from != c.from || to != c.to {
			t.Errorf("Page(%d, %d, %d) = %d..%d, want %d..%d", c.n, c.offset, c.limit, from, to, c.from, c.to)
		}
	}
}
