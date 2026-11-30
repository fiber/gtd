package core

import (
	"errors"
	"strings"
	"testing"
)

// TestAllows: the gate, every tier against every exit.
func TestAllows(t *testing.T) {
	for _, c := range []struct {
		tier                string
		cloud, local, share bool
	}{
		{RestrictOpen, true, true, true},
		{RestrictLocal, false, true, true},
		{RestrictNoAI, false, false, true},
		{RestrictPrivate, false, false, false},
		{"nonsense", false, false, true},
	} {
		if got := [3]bool{Allows(c.tier, ExitCloudAI), Allows(c.tier, ExitLocalAI), Allows(c.tier, ExitShare)}; got != [3]bool{c.cloud, c.local, c.share} {
			t.Errorf("tier %q: cloud, local, share = %v", c.tier, got)
		}
	}
	if ExitAI(true) != ExitLocalAI || ExitAI(false) != ExitCloudAI {
		t.Error("ExitAI")
	}
	if !Stricter(RestrictPrivate, RestrictNoAI) || !Stricter(RestrictLocal, RestrictOpen) || Stricter(RestrictLocal, RestrictLocal) {
		t.Error("Stricter")
	}
}

// TestEffective: each source of an item's tier, the strictest wins, and the
// reason says where it comes from.
func TestEffective(t *testing.T) {
	type world struct {
		ai, termsTier string
		terms         []string
	}
	open := world{ai: AIAny}
	items := func() map[string]*Item {
		return map[string]*Item{
			"top":   {ID: "top", Kind: KindProject, Title: "Data store", Restrict: RestrictNoAI},
			"sub":   {ID: "sub", Kind: KindProject, Title: "A part", Parent: "top"},
			"plain": {ID: "plain", Kind: KindProject, Title: "Assistant", BuildsOn: []string{"top"}},
			"priv":  {ID: "priv", Kind: KindProject, Title: "Sealed", Restrict: RestrictPrivate},
			"named": {ID: "named", Kind: KindProject, Title: "Offer for Northwind"},
		}
	}
	for _, c := range []struct {
		name string
		w    world
		it   Item
		want Restriction
	}{
		{"nothing says anything", open, Item{Kind: KindAction}, Restriction{}},
		{"its own mark", open, Item{Kind: KindAction, Restrict: RestrictLocal}, Restriction{Tier: RestrictLocal, Why: WhyOwn}},
		{"its project", open, Item{Kind: KindAction, Project: "top"}, Restriction{Tier: RestrictNoAI, Why: WhyProject, Ref: "top", Title: "Data store"}},
		{"a project above its project", open, Item{Kind: KindNote, Project: "sub"}, Restriction{Tier: RestrictNoAI, Why: WhyProject, Ref: "top", Title: "Data store"}},
		{"a sub-project itself", open, Item{Kind: KindProject, Parent: "top"}, Restriction{Tier: RestrictNoAI, Why: WhyProject, Ref: "top", Title: "Data store"}},
		{"its own mark is stricter than the project", open, Item{Kind: KindAction, Project: "top", Restrict: RestrictPrivate}, Restriction{Tier: RestrictPrivate, Why: WhyOwn}},
		{"the project is stricter than its own mark", open, Item{Kind: KindAction, Project: "priv", Restrict: RestrictLocal}, Restriction{Tier: RestrictPrivate, Why: WhyProject, Ref: "priv", Title: "Sealed"}},
		{"the same tier from itself and the project: its own", open, Item{Kind: KindAction, Project: "top", Restrict: RestrictNoAI}, Restriction{Tier: RestrictNoAI, Why: WhyOwn}},
		{"also_for hands nothing down", open, Item{Kind: KindAction, Project: "plain", AlsoFor: []string{"top"}}, Restriction{}},
		{"builds_on hands nothing down", open, Item{Kind: KindAction, Project: "plain"}, Restriction{}},
		{"a term in the title", world{ai: AIAny, terms: []string{"Northwind"}}, Item{Kind: KindCapture, Title: "Call northwind back"},
			Restriction{Tier: RestrictLocal, Why: WhyTerm, Ref: "Northwind"}},
		{"a term in the body, raised to no AI", world{ai: AIAny, terms: []string{"x", "NW-4711"}, termsTier: RestrictNoAI}, Item{Kind: KindNote, Body: "see contract NW-4711."},
			Restriction{Tier: RestrictNoAI, Why: WhyTerm, Ref: "NW-4711"}},
		{"a term in the original", world{ai: AIAny, terms: []string{"northwind.example"}, termsTier: RestrictPrivate}, Item{Kind: KindCapture, Original: "mail bo@northwind.example"},
			Restriction{Tier: RestrictPrivate, Why: WhyTerm, Ref: "northwind.example"}},
		{"a term inside a longer word is none", world{ai: AIAny, terms: []string{"North"}}, Item{Kind: KindAction, Title: "Northwind"}, Restriction{}},
		{"a term in the project's title", world{ai: AIAny, terms: []string{"Northwind"}}, Item{Kind: KindAction, Project: "named"},
			Restriction{Tier: RestrictLocal, Why: WhyProject, Ref: "named", Title: "Offer for Northwind"}},
		{"its own mark is as strict as the term: its own", world{ai: AIAny, terms: []string{"Northwind"}}, Item{Kind: KindAction, Title: "Northwind", Restrict: RestrictLocal},
			Restriction{Tier: RestrictLocal, Why: WhyOwn}},
		{"the space says local", world{ai: AILocal}, Item{Kind: KindAction}, Restriction{Tier: RestrictLocal, Why: WhySpace}},
		{"a space that says nothing says local", world{}, Item{Kind: KindAction}, Restriction{Tier: RestrictLocal, Why: WhySpace}},
		{"the space says off", world{ai: AIOff}, Item{Kind: KindAction, Restrict: RestrictLocal}, Restriction{Tier: RestrictNoAI, Why: WhySpace}},
		{"the space is a floor, not a ceiling", world{ai: AILocal}, Item{Kind: KindAction, Restrict: RestrictPrivate}, Restriction{Tier: RestrictPrivate, Why: WhyOwn}},
		{"the space and its own mark agree: its own", world{ai: AILocal}, Item{Kind: KindAction, Restrict: RestrictLocal}, Restriction{Tier: RestrictLocal, Why: WhyOwn}},
		{"a confidential note", open, Item{Kind: KindNote, Confidential: true}, Restriction{Tier: RestrictNoAI, Why: WhyConfidential}},
		{"a confidential note marked no sharing", open, Item{Kind: KindNote, Confidential: true, Restrict: RestrictPrivate}, Restriction{Tier: RestrictPrivate, Why: WhyOwn}},
		{"a confidential note in a space that is off: the space", world{ai: AIOff}, Item{Kind: KindNote, Confidential: true}, Restriction{Tier: RestrictNoAI, Why: WhySpace}},
	} {
		st := &State{Space: &Space{ID: "net", AI: c.w.ai, Terms: c.w.terms, TermsTier: c.w.termsTier}, Items: items()}
		it := c.it
		it.ID = "it"
		st.Items["it"] = &it
		if got := Effective(st, &it); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	// A loop in the tree (which validation refuses) does not hang it.
	st := &State{Space: &Space{AI: AIAny}, Items: map[string]*Item{
		"a": {ID: "a", Kind: KindProject, Parent: "b"}, "b": {ID: "b", Kind: KindProject, Parent: "a"}}}
	if got := Effective(st, st.Items["a"]); got != (Restriction{}) {
		t.Errorf("a loop: %+v", got)
	}
	st.Space.Terms = []string{"Northwind"}
	if got := EffectiveText(st, "Ask Northwind"); got.Tier != RestrictLocal || got.Ref != "Northwind" {
		t.Errorf("text that is no item yet: %+v", got)
	}
}

func TestMentionsTerms(t *testing.T) {
	for _, c := range []struct {
		text, term string
		want       bool
	}{
		{"1:1 with Kim", "Kim", true}, {"1:1 with kim", "KIM", true}, {"Kimono fitting", "Kim", false}, {"Joachim", "Kim", false},
		{"Kim2 server", "Kim", false}, {"(Kim)", "Kim", true}, {"Jörgs Feier", "Jörg", false}, {"Übung mit JÖRG", "jörg", true},
		{"mail from bo@acme.example", "acme.example", true}, {"see acme.examples", "acme.example", false},
		{"Contract NW-4711, signed", "nw-4711", true}, {"NW-47110", "NW-4711", false}, {"ANW-4711", "NW-4711", false},
		{"first Kimono then Kim", "Kim", true}, {"Acme Corp", "Acme  Corp", false}, {"", "Kim", false}, {"Kim", "", false},
		{"İstanbul office", "office", true}, {"line one\nNorthwind\nline three", "Northwind", true},
	} {
		if got := Mentions(c.text, c.term); got != c.want {
			t.Errorf("Mentions(%q, %q) = %v", c.text, c.term, got)
		}
	}
	if got := MentionsAny("Call Northwind about NW-4711", []string{"Acme", "NW-4711", "Northwind"}); got != "NW-4711" {
		t.Errorf("the first term in the list's order: %q", got)
	}
}

func TestCleanTerms(t *testing.T) {
	got, err := CleanTerms([]string{" Northwind ", "northwind", "", "Acme   Corp", "NW-4711"}, RestrictLocal)
	if err != nil || strings.Join(got, "|") != "Northwind|Acme Corp|NW-4711" {
		t.Errorf("tidied: %q, %v", got, err)
	}
	many := make([]string, MaxTerms+1)
	for i := range many {
		many[i] = "term" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	for name, c := range map[string]struct {
		terms []string
		tier  string
	}{
		"one character":  {[]string{"x"}, RestrictLocal},
		"too long":       {[]string{strings.Repeat("x", 81)}, RestrictLocal},
		"too many":       {many, RestrictLocal},
		"raises to open": {[]string{"Northwind"}, RestrictOpen},
		"unknown tier":   {[]string{"Northwind"}, "secret"},
	} {
		if _, err := CleanTerms(c.terms, c.tier); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if (&Space{}).TermTier() != RestrictLocal || (&Space{TermsTier: RestrictPrivate}).TermTier() != RestrictPrivate {
		t.Error("TermTier")
	}
}

// TestRestrictField: the mark is a patchable field of four kinds, and
// "no sharing" keeps an item, and what is in it, in its space.
func TestRestrictField(t *testing.T) {
	w := relWorld(t)
	w.must(w.patch("robin", "act", "restrict", RestrictLocal))
	if w.st.Items["act"].Restrict != RestrictLocal {
		t.Fatal("the mark was not stored")
	}
	if err := w.patch("robin", "act", "restrict", "secret"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown tier: %v", err)
	}
	if err := w.patch("robin", "work", "restrict", RestrictPrivate); !errors.Is(err, ErrInvalid) {
		t.Errorf("an area behind the PIN: %v", err)
	}
	w.must(w.patch("robin", "act", "restrict", RestrictOpen))
	if w.st.Items["act"].Restrict != "" {
		t.Error("the mark was not cleared")
	}
	w.st.Space.AI = AIAny
	if _, err := MoveSet(w.st, "store"); err != nil {
		t.Fatalf("an open project moves: %v", err)
	}
	w.must(w.patch("robin", "act", "restrict", RestrictPrivate))
	var r *Restricted
	if _, err := MoveSet(w.st, "store"); !errors.As(err, &r) || r.Item != "act" || r.Tier != RestrictPrivate || r.Why != WhyOwn || !errors.Is(err, ErrConflict) {
		t.Errorf("a project with a private action: %v", err)
	}
	w.must(w.patch("robin", "act", "restrict", RestrictOpen))
	w.must(w.patch("robin", "store", "restrict", RestrictPrivate))
	if _, err := MoveSet(w.st, "act"); !errors.As(err, &r) || r.Why != WhyProject || r.Ref != "store" {
		t.Errorf("an action of a private project: %v", err)
	}
	w.must(w.patch("robin", "store", "restrict", RestrictNoAI))
	if _, err := MoveSet(w.st, "act"); err != nil {
		t.Errorf("no AI does not keep it from moving: %v", err)
	}
}
