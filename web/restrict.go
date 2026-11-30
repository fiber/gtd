package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/wizard"
)

// What may leave (core/restrict.go), as the web layer applies it: every
// place where an item's text goes to a model, an assistant, an agent, a
// linked server or another space asks the same gate, item by item. The
// pages get the tier and the reason in words from here.

// tierKeys are the catalog keys of the four tiers.
var tierKeys = map[string]string{
	core.RestrictOpen:    "item.restrict.open",
	core.RestrictLocal:   "item.restrict.local",
	core.RestrictNoAI:    "item.restrict.no_ai",
	core.RestrictPrivate: "item.restrict.private",
}

// tierOrder is the order the tiers are offered in.
var tierOrder = []string{core.RestrictOpen, core.RestrictLocal, core.RestrictNoAI, core.RestrictPrivate}

func (s *Server) tierLabel(lang, tier string) string { return s.t(lang, tierKeys[tier]) }

// tierReason says an effective tier and where it comes from, in words:
// "Local AI only, because of the project Data store".
func (s *Server) tierReason(lang string, r core.Restriction) string {
	label := s.tierLabel(lang, r.Tier)
	key := map[string]string{
		core.WhyProject:      "item.restrict.why.project",
		core.WhyArea:         "item.restrict.why.area",
		core.WhyTerm:         "item.restrict.why.term",
		core.WhySpace:        "item.restrict.why.space",
		core.WhyConfidential: "item.restrict.why.confidential",
	}[r.Why]
	if key == "" {
		return label
	}
	what := r.Ref
	if r.Why == core.WhyProject || r.Why == core.WhyArea {
		what = r.Title
	}
	return strings.NewReplacer("{label}", label, "{what}", what).Replace(s.t(lang, key))
}

// tierOption is one of the four choices, with its name.
type tierOption struct {
	Value string `json:"value"`
	Text  string `json:"text"`
}

// tierView is what an item's page shows of its restriction.
type tierView struct {
	Tier    string       `json:"tier"`             // what holds for the item
	Label   string       `json:"label"`            // its name
	Why     string       `json:"why,omitempty"`    // where it comes from
	Reason  string       `json:"reason,omitempty"` // in words, when it is stricter than the item's own mark
	Options []tierOption `json:"options"`
}

func (s *Server) tierOptions(lang string) []tierOption {
	out := make([]tierOption, len(tierOrder))
	for i, t := range tierOrder {
		out[i] = tierOption{t, s.tierLabel(lang, t)}
	}
	return out
}

func (s *Server) tierView(lang string, st *core.State, it *core.Item) *tierView {
	r := core.Effective(st, it)
	v := &tierView{Tier: r.Tier, Label: s.tierLabel(lang, r.Tier), Why: r.Why, Options: s.tierOptions(lang)}
	if core.Stricter(r.Tier, it.Restrict) {
		v.Reason = s.tierReason(lang, r)
	}
	return v
}

// textError is a refusal already put into the user's words.
type textError struct {
	status int
	text   string
}

func (e *textError) Error() string { return e.text }

// refusal puts a gate's refusal into the user's language: the tier, why,
// and what it keeps from happening.
func (s *Server) refusal(lang string, e *core.Restricted) error {
	key := map[core.Exit]string{
		core.ExitCloudAI: "item.restrict.refused.cloud",
		core.ExitLocalAI: "item.restrict.refused.ai",
		core.ExitShare:   "item.restrict.refused.share",
	}[e.Exit]
	return &textError{http.StatusForbidden, s.tierReason(lang, e.Restriction) + ". " + s.t(lang, key)}
}

// gate asks whether an item may take an exit, and returns the refusal if not.
func gate(st *core.State, it *core.Item, exit core.Exit) error {
	if r := core.Effective(st, it); !r.Allows(exit) {
		return &core.Restricted{Item: it.ID, Restriction: r, Exit: exit}
	}
	return nil
}

// mayAI says whether an item's text may go to this backend.
func mayAI(st *core.State, it *core.Item, p ai.Provider) bool {
	return gate(st, it, core.ExitAI(p.Local())) == nil
}

// aiTitle is the title of an item's project as a backend may see it: empty
// when the project itself is kept from that backend.
func aiTitle(st *core.State, id string, p ai.Provider) string {
	if it := st.Item(id); it != nil && mayAI(st, it, p) {
		return it.Title
	}
	return ""
}

// putTerms sets a space's protected terms and the tier a mention raises an
// item to. Any member may: it is the space's own rule, like its AI setting.
//
//	PUT /spaces/{id}/terms {terms: [...], tier}
func (s *Server) putTerms(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Terms []string `json:"terms"`
		Tier  string   `json:"tier"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if in.Tier == "" {
		in.Tier = core.RestrictLocal
	}
	terms, err := core.CleanTerms(in.Terms, in.Tier)
	if err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if _, err := v.State(id); err != nil { // members only
		return err
	}
	if err := s.st.UpdateSpace(id, func(sp *core.Space) error { sp.Terms, sp.TermsTier = terms, in.Tier; return nil }); err != nil {
		return err
	}
	if terms == nil {
		terms = []string{}
	}
	return reply(w, map[string]any{"terms": terms, "tier": in.Tier})
}

// ---- assistants (MCP) ----

// redactedTitle is what an assistant is shown in place of an item the user
// keeps from assistants of its kind.
const redactedTitle = "Confidential [REDACTED]"

const redactedNote = "The user keeps the content of this item from assistants of this kind. It exists; its title, text and thread are not shared."

// mcpGate decides, for one call of one token, what its assistant may read.
type mcpGate struct {
	s      *Server
	user   string
	exit   core.Exit
	states map[string]*core.State
	hide   map[string]string // item → the tier that withholds it, "" if shown
	// A token bound to an area (store.Token.Area): the area, the name its
	// assistant goes by (the token's label), and what is in scope, read once.
	area, name string
	areaSpace  string
	scope      map[string]bool
}

// scoped says whether the token is bound to an area.
func (g *mcpGate) scoped() bool { return g.area != "" }

// outside says whether an item is beyond what this token's assistant may
// see at all: it is then treated as if it did not exist. A token that is not
// bound to an area has no outside. The assistant's own tasks (the captures
// its reports made) are inside wherever the user has put them.
func (g *mcpGate) outside(space, id string) bool {
	if !g.scoped() {
		return false
	}
	g.load()
	if st := g.state(space); st != nil {
		if it := st.Item(id); it != nil && g.name != "" && core.AgentOf(it.Source) == g.name {
			return false
		}
	}
	return space != g.areaSpace || !g.scope[id]
}

// load reads the area's scope, once.
func (g *mcpGate) load() {
	if g.scope != nil || !g.scoped() {
		return
	}
	g.scope = map[string]bool{}
	if v, err := g.s.st.View(g.user); err == nil {
		if a, err := v.Find(g.area); err == nil && a.Kind == core.KindArea {
			g.areaSpace = a.Space
			if st := g.state(a.Space); st != nil {
				g.scope = core.AreaScope(st, g.area)
			}
		}
	}
}

// gone is the answer for an item outside the token's area: the same as for
// one that does not exist.
func gone(id string) error { return fmt.Errorf("%w: item %s", core.ErrNotFound, id) }

func (s *Server) newMCPGate(user string, local bool) *mcpGate {
	return &mcpGate{s: s, user: user, exit: core.ExitAI(local), states: map[string]*core.State{}, hide: map[string]string{}}
}

func (g *mcpGate) state(space string) *core.State {
	if st, ok := g.states[space]; ok {
		return st
	}
	var st *core.State
	if v, err := g.s.st.View(g.user); err == nil {
		st, _ = v.State(space)
	}
	g.states[space] = st
	return st
}

// withheld returns the tier that keeps an item from this assistant, or "".
// A note that is only confidential (the PIN) is not withheld here: its
// title is shown and its text is not, as before.
func (g *mcpGate) withheld(space, id string) string {
	if id == "" {
		return ""
	}
	if tier, ok := g.hide[id]; ok {
		return tier
	}
	tier := ""
	if st := g.state(space); st != nil {
		if it := st.Item(id); it != nil {
			if r := core.Effective(st, it); !r.Allows(g.exit) && r.Why != core.WhyConfidential {
				tier = r.Tier
			}
		}
	}
	g.hide[id] = tier
	return tier
}

// withheldID is withheld for an item known by its ID alone.
func (g *mcpGate) withheldID(id string) string {
	if id == "" {
		return ""
	}
	v, err := g.s.st.View(g.user)
	if err != nil {
		return ""
	}
	it, err := v.Find(id)
	if err != nil {
		return ""
	}
	return g.withheld(it.Space, id)
}

// item is a list entry as this assistant may see it.
func (g *mcpGate) item(b Brief) mcpItem {
	m := mcpBrief(b)
	if g.withheld(b.Space, b.Project) != "" || b.Project != "" && g.outside(b.Space, b.Project) {
		m.Project = "" // the project itself is kept from this assistant
	}
	tier := g.withheld(b.Space, b.ID)
	if tier == "" {
		return m
	}
	// What says nothing about the content stays, so that the assistant can
	// count and plan around it.
	out := mcpItem{ID: m.ID, Kind: m.Kind, State: m.State, Title: redactedTitle, Space: m.Space, Project: m.Project,
		NotBefore: m.NotBefore, Target: m.Target, Due: m.Due, Time: m.Time, Energy: m.Energy, More: m.More, Restricted: tier}
	if !strings.HasPrefix(m.Context, "agenda:") {
		out.Context = m.Context // a place; an agenda names a person
	}
	if m.Owner == g.user {
		out.Owner = m.Owner
	}
	return out
}

func (g *mcpGate) items(list []Brief) []mcpItem {
	out := make([]mcpItem, 0, len(list))
	for _, b := range list {
		if g.outside(b.Space, b.ID) {
			continue
		}
		out = append(out, g.item(b))
	}
	return out
}

// refuse is the answer to writing into what the assistant cannot read.
func (g *mcpGate) refuse(id string) error {
	return fmt.Errorf("item %s: the user keeps its content from assistants of this kind, so you cannot comment on it either", id)
}

// ---- linked servers and agents ----

// linkTier is the gate for sending something with this restriction to a
// link. A person's server is sharing: refused only for "no sharing". An
// agent's link is that and an AI besides, cloud unless the link says its
// agent runs on our own machines.
func linkTier(l Link, r core.Restriction, item string) error {
	if !r.Allows(core.ExitShare) {
		return &core.Restricted{Item: item, Restriction: r, Exit: core.ExitShare}
	}
	if exit := core.ExitAI(l.Local); l.Agent && !r.Allows(exit) {
		return &core.Restricted{Item: item, Restriction: r, Exit: exit}
	}
	return nil
}

// linkGate asks whether an item may go to the user's link of that name.
func (s *Server) linkGate(v *store.View, user, link string, it *core.Item) error {
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	for _, l := range s.userLinks(user) {
		if strings.EqualFold(l.Name, link) {
			return linkTier(l, core.Effective(st, it), it.ID)
		}
	}
	return nil
}

// agentGuard refuses, before anything is applied, ops that would make an
// action wait for one of the user's agents (which hands it over) when the
// item may not go to that agent: no half-done hand-over.
func (s *Server) agentGuard(v *store.View, user, space string, ops []core.Op) error {
	var agents []Link
	for _, l := range s.userLinks(user) {
		if l.Agent {
			agents = append(agents, l)
		}
	}
	if len(agents) == 0 {
		return nil
	}
	st, err := v.State(space)
	if err != nil {
		return nil // Apply says what is wrong with the space
	}
	for _, op := range ops {
		var after core.Item
		switch op.Type {
		case core.OpCreate:
			if json.Unmarshal(op.Payload, &after) != nil {
				continue
			}
		case core.OpPatch:
			cur := st.Item(op.Item)
			if cur == nil {
				continue
			}
			// The item as the patch leaves it, as far as the gate reads it.
			m := map[string]json.RawMessage{}
			json.Unmarshal(mustJSON(cur), &m)
			for _, c := range op.Changes {
				m[c.Field] = c.New
			}
			if json.Unmarshal(mustJSON(m), &after) != nil {
				continue
			}
			if cur.WaitingOn == after.WaitingOn {
				continue
			}
		default:
			continue
		}
		at := slices.IndexFunc(agents, func(l Link) bool { return after.WaitingOn != "" && strings.EqualFold(l.Name, after.WaitingOn) })
		if at < 0 {
			continue
		}
		if err := linkTier(agents[at], core.Effective(st, &after), after.ID); err != nil {
			return err
		}
	}
	return nil
}

// clarifyGate checks, before a finished Clarify is applied, that what the
// capture is about to become may go where the panel sends it: to a linked
// server, to an agent, into another space.
func (s *Server) clarifyGate(v *store.View, user string, c wizard.Clarify) error {
	if c.Restrict == core.RestrictPrivate && !s.hasPIN(user) {
		return &keyError{http.StatusBadRequest, "note.pin_unset", "pin"} // "no sharing" is PIN-locked
	}
	to := c.SendTo
	if to == "" {
		to = c.HandTo
	}
	if to == "" {
		to = c.WaitingOn // an agent's name is enough to hand over
	}
	if to == "" {
		return nil
	}
	links := s.userLinks(user)
	at := slices.IndexFunc(links, func(l Link) bool { return strings.EqualFold(l.Name, to) })
	if at < 0 || to == c.WaitingOn && c.HandTo == "" && !links[at].Agent {
		return nil // a person's name, not a link
	}
	capture, err := v.Find(c.Item)
	if err != nil {
		return err
	}
	own, err := v.State(capture.Space)
	if err != nil {
		return err
	}
	// As it is now, and as the panel marks it; and the project it goes into.
	r := core.Effective(own, capture)
	if core.Stricter(c.Restrict, r.Tier) {
		r = core.Restriction{Tier: c.Restrict, Why: core.WhyOwn}
	}
	target := own
	if c.Space != "" {
		if target, err = v.State(c.Space); err != nil {
			return err
		}
	}
	if p := target.Item(c.Project); c.Project != "" && p != nil {
		if pr := core.Effective(target, p); core.Stricter(pr.Tier, r.Tier) {
			if r = pr; pr.Why == core.WhyOwn || pr.Why == core.WhyTerm {
				r = core.Restriction{Tier: pr.Tier, Why: core.WhyProject, Ref: p.ID, Title: p.Title}
			}
		}
	}
	return linkTier(links[at], r, capture.ID)
}
