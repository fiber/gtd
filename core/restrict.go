package core

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Restrictions: what of an item may leave the user's server, in four ordered
// tiers. An item's own mark is one source of its tier among several
// (Effective); every place where text leaves asks Allows.
const (
	RestrictOpen    = ""        // cloud AI allowed
	RestrictLocal   = "local"   // local AI only
	RestrictNoAI    = "no_ai"   // no AI at all
	RestrictPrivate = "private" // no AI and no sharing: it stays where it is
)

// Why an item has its tier.
const (
	WhyOwn          = "own"          // its own mark
	WhyProject      = "project"      // the project it is in, or one above that
	WhyTerm         = "term"         // it mentions one of the space's protected terms
	WhyArea         = "area"         // the area it is in, or one above that
	WhySpace        = "space"        // the space's AI setting
	WhyConfidential = "confidential" // a confidential note goes to no model
)

// Limits of a space's protected terms.
const (
	MaxTerms   = 200
	minTermLen = 2
	maxTermLen = 80
)

// tierRank orders the tiers; -1 for a value that is none.
func tierRank(tier string) int {
	switch tier {
	case RestrictOpen:
		return 0
	case RestrictLocal:
		return 1
	case RestrictNoAI:
		return 2
	case RestrictPrivate:
		return 3
	}
	return -1
}

// Stricter says whether tier a restricts more than tier b.
func Stricter(a, b string) bool { return tierRank(a) > tierRank(b) }

// ValidRestrict checks an item's mark.
func ValidRestrict(tier string) error {
	if tierRank(tier) < 0 {
		return fmt.Errorf("%w: restriction %q (want \"\" for none of its own, %q, %q or %q; there is no mark that allows more than the default under Settings › AI and what may leave)", ErrInvalid, tier, RestrictLocal, RestrictNoAI, RestrictPrivate)
	}
	return nil
}

// Exit is a way text leaves.
type Exit int

const (
	ExitCloudAI Exit = iota // a model, assistant or agent that does not run on our own machines
	ExitLocalAI             // a model, assistant or agent on our own machines
	ExitShare               // a person: their linked server, another space
)

// ExitAI is the AI exit for a backend that is local or not.
func ExitAI(local bool) Exit {
	if local {
		return ExitLocalAI
	}
	return ExitCloudAI
}

// Allows is the one gate: may text of an item with this tier take this exit?
func Allows(tier string, exit Exit) bool {
	switch exit {
	case ExitCloudAI:
		return tier == RestrictOpen
	case ExitLocalAI:
		return tier == RestrictOpen || tier == RestrictLocal
	case ExitShare:
		return tier != RestrictPrivate
	}
	return false
}

// Restriction is an item's effective tier and where it comes from.
type Restriction struct {
	Tier  string `json:"tier"`
	Why   string `json:"why,omitempty"`   // empty for an open item
	Ref   string `json:"ref,omitempty"`   // WhyProject: that project's ID; WhyTerm: the term
	Title string `json:"title,omitempty"` // WhyProject: that project's title
}

// Restricted is the refusal of an exit for one item. It is a conflict with
// the item's restriction, not a fault of the request.
type Restricted struct {
	Item string
	Restriction
	Exit Exit
}

func (e *Restricted) Error() string {
	why := map[string]string{WhyOwn: "its own mark", WhyProject: "project " + e.Ref, WhyTerm: fmt.Sprintf("the protected term %q", e.Ref),
		WhySpace: "the space's AI setting", WhyConfidential: "it is confidential"}[e.Why]
	exit := map[Exit]string{ExitCloudAI: "go to a cloud AI", ExitLocalAI: "go to an AI", ExitShare: "be shared or moved"}[e.Exit]
	return fmt.Sprintf("restricted: item %s is %q because of %s and may not %s", e.Item, e.Tier, why, exit)
}

func (e *Restricted) Unwrap() error { return ErrConflict }

// Allows asks the gate for this item's tier.
func (r Restriction) Allows(exit Exit) bool { return Allows(r.Tier, exit) }

// Effective is the tier that holds for an item: the strictest of its own
// mark, the project it is in (and the projects above that one), a protected
// term of the space it mentions, the space's AI setting, and, for a
// confidential note, "no AI". Of several sources with the same tier the
// first in that order is the reason given. Projects an action also counts
// for, and projects a project builds on, hand nothing down: only the home
// project and the tree above it do.
func Effective(st *State, it *Item) Restriction {
	r := inherent(st, it, 0)
	if floor := spaceFloor(st.Space); Stricter(floor, r.Tier) {
		r = Restriction{Tier: floor, Why: WhySpace}
	}
	if it.Confidential && Stricter(RestrictNoAI, r.Tier) {
		r = Restriction{Tier: RestrictNoAI, Why: WhyConfidential}
	}
	return r
}

// Locked says whether an item's text, files and thread are kept behind the
// reader's PIN: a note marked confidential, and anything whose tier is
// "no sharing". It is the one test for the lock, so that the two cannot
// drift apart. (A confidential note that is not "no sharing" is locked and
// may still be shared with people.)
func Locked(st *State, it *Item) bool {
	return it.Confidential || Effective(st, it).Tier == RestrictPrivate
}

// EffectiveText is Effective for text that is no item yet: a capture about
// to be made in the space.
func EffectiveText(st *State, text string) Restriction {
	return Effective(st, &Item{Kind: KindCapture, Original: text})
}

// SpaceTier is the tier a space's AI setting gives everything in it.
func SpaceTier(sp *Space) string { return spaceFloor(sp) }

// spaceFloor is the tier a space's AI setting gives everything in it.
func spaceFloor(sp *Space) string {
	if sp == nil {
		return RestrictLocal
	}
	switch sp.AIPolicy() {
	case AIAny:
		return RestrictOpen
	case AIOff:
		return RestrictNoAI
	}
	return RestrictLocal
}

// inherent is what an item's own mark, its text and its place in the tree
// of projects and areas say, without the space's setting.
func inherent(st *State, it *Item, depth int) Restriction {
	var r Restriction
	if it.Restrict != RestrictOpen {
		r = Restriction{Tier: it.Restrict, Why: WhyOwn}
	}
	if sp := st.Space; sp != nil && len(sp.Terms) > 0 && Stricter(sp.TermTier(), r.Tier) {
		if term := MentionsAny(it.Title+"\n"+it.Body+"\n"+it.Original, sp.Terms); term != "" {
			r = Restriction{Tier: sp.TermTier(), Why: WhyTerm, Ref: term}
		}
	}
	up := it.Project
	if it.Kind == KindProject {
		up = it.Parent
	}
	if p := st.Item(up); up != "" && p != nil && p.Kind == KindProject && depth < 64 {
		if pr := inherent(st, p, depth+1); Stricter(pr.Tier, r.Tier) {
			if pr.Why != WhyProject && pr.Why != WhyArea { // it starts at this project
				pr = Restriction{Tier: pr.Tier, Why: WhyProject, Ref: p.ID, Title: p.Title}
			}
			r = pr
		}
	}
	// The areas it is in, and the areas above those: a mark on an area holds
	// for everything below it. (What is in a project gets its project's
	// areas through the project, above.)
	ups := it.Areas()
	if it.Kind == KindArea {
		ups = []string{it.Parent}
	}
	for _, id := range ups {
		for n := 0; id != "" && n < 50; n++ {
			a := st.Item(id)
			if a == nil || a.Kind != KindArea {
				break
			}
			if Stricter(a.Restrict, r.Tier) {
				r = Restriction{Tier: a.Restrict, Why: WhyArea, Ref: a.ID, Title: a.Title}
			}
			id = a.Parent
		}
	}
	return r
}

// TermTier is the tier a protected term of the space raises an item to.
func (sp *Space) TermTier() string {
	if tierRank(sp.TermsTier) > 0 {
		return sp.TermsTier
	}
	return RestrictLocal
}

// CleanTerms checks and tidies a space's protected terms: trimmed, inner
// white space folded, no repeats (upper and lower case alike).
func CleanTerms(terms []string, tier string) ([]string, error) {
	if tierRank(tier) < 1 {
		return nil, fmt.Errorf("%w: protected terms raise to %q, %q or %q, not %q", ErrInvalid, RestrictLocal, RestrictNoAI, RestrictPrivate, tier)
	}
	var out []string
	seen := map[string]bool{}
	for _, t := range terms {
		t = strings.Join(strings.Fields(t), " ")
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		if n := utf8.RuneCountInString(t); n < minTermLen || n > maxTermLen {
			return nil, fmt.Errorf("%w: protected term %q has %d characters (want %d to %d)", ErrInvalid, t, n, minTermLen, maxTermLen)
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	if len(out) > MaxTerms {
		return nil, fmt.Errorf("%w: %d protected terms (at most %d)", ErrInvalid, len(out), MaxTerms)
	}
	return out, nil
}

// Mentions says whether text names a term: as a whole word, upper and lower
// case alike. "Kim" is in "1:1 with Kim", not in "Kimono"; "acme.example"
// is in "mail from bo@acme.example", not in "acme.examples".
func Mentions(text, term string) bool {
	return mentionsLower(strings.ToLower(text), strings.ToLower(term))
}

// MentionsAny returns the first of the terms that text mentions, or "".
func MentionsAny(text string, terms []string) string {
	low := strings.ToLower(text)
	for _, t := range terms {
		if mentionsLower(low, strings.ToLower(t)) {
			return t
		}
	}
	return ""
}

func mentionsLower(text, term string) bool {
	if term == "" {
		return false
	}
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for from := 0; ; {
		i := strings.Index(text[from:], term)
		if i < 0 {
			return false
		}
		i += from
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		after, _ := utf8.DecodeRuneInString(text[i+len(term):])
		if (i == 0 || !word(before)) && (i+len(term) == len(text) || !word(after)) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		from = i + size
	}
}
