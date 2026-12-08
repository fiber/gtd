package web

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web/structure"
	"github.com/fiber/gtd/wizard"
)

// The JSON shapes the client renders. The client is a pure renderer: titles
// of referenced items, allowed transitions, roll-ups, warnings and rendered
// Markdown are all computed here.

// Named is a reference to an item or user, with what a chip needs.
type Named struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state,omitempty"`
	Owner string `json:"owner,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

// Brief is an item in a list, on the board or in the plan.
type Brief struct {
	ID           string `json:"id"`
	Space        string `json:"space"`
	Kind         string `json:"kind"`
	State        string `json:"state"`
	Rev          uint64 `json:"rev"`
	Title        string `json:"title"`
	Project      string `json:"project,omitempty"`
	ProjectTitle string `json:"project_title,omitempty"`
	Parent       string `json:"parent,omitempty"`
	Area         string `json:"area,omitempty"`
	AreaTitle    string `json:"area_title,omitempty"`
	// MoreAreas are the areas it is in besides the first, and AlsoFor the
	// projects an action also counts for besides its home project, each
	// with its title (core/relations.go). What is trashed is left out.
	MoreAreas   []Named `json:"more_area_list,omitempty"`
	AlsoFor     []Named `json:"also_for_list,omitempty"`
	Context     string  `json:"context,omitempty"`
	Owner       string  `json:"owner,omitempty"`
	DelegatedBy string  `json:"delegated_by,omitempty"`
	WaitingOn   string  `json:"waiting_on,omitempty"`
	Whom        string  `json:"whom,omitempty"` // the Waiting for list: who it waits for, the list's groups
	// Engage's list of next actions is grouped by place: the area's path,
	// and the project's ID and title if it is in one.
	PlaceArea    string `json:"place_area,omitempty"`
	PlaceProject string `json:"place_project,omitempty"`
	Signal       bool   `json:"signal,omitempty"` // … and that is a signal's source, not a person
	// The Waiting for list's heading for this row: the person, the agent by
	// its own name however it was spelt, or a signal's source ("gerrit").
	Group      string `json:"whom_group,omitempty"`
	GroupAgent bool   `json:"whom_agent,omitempty"` // … and that heading is one of the user's agents
	// Back: what the user waits for has come back to them (core.CameBack):
	// "done", "failed" or "needs_you". The Waiting for list puts these first.
	Back         string `json:"back,omitempty"`
	Said         string `json:"said,omitempty"`      // … and the first line of what the other side said last
	FromLink     string `json:"from_link,omitempty"` // the linked server that handed it over
	Confidential bool   `json:"confidential,omitempty"`
	// What may leave (core/restrict.go): the tier that holds for the item
	// and where it comes from; whether lists show it as a chip (not when it
	// is merely the space's default); and Veil: "not for other eyes", which
	// is what the Privacy switch hides (every tier but the open one, and
	// confidential notes).
	Tier       string `json:"tier,omitempty"`
	TierWhy    string `json:"tier_why,omitempty"`
	TierChip   bool   `json:"tier_chip,omitempty"`
	Veil       bool   `json:"veil,omitempty"`
	DeferUntil string `json:"defer_until,omitempty"`
	DeferTime  string `json:"defer_time,omitempty"`
	Target     string `json:"target,omitempty"`
	Due        string `json:"due,omitempty"`
	Energy     string `json:"energy,omitempty"`
	Time       string `json:"time,omitempty"`
	Repeat     string `json:"repeat,omitempty"`
	Deferred   bool   `json:"deferred,omitempty"`
	// Parked: it is set aside, or lies in a project that is (core.Parked):
	// not offered as something to do now.
	Parked      bool         `json:"parked,omitempty"`
	Slipping    bool         `json:"slipping,omitempty"`
	Unblocked   bool         `json:"unblocked,omitempty"`  // the dependency rule made it next, in the last 3 days
	Resurfaced  bool         `json:"resurfaced,omitempty"` // the tickler brought it back, in the last 3 days
	More        int          `json:"more,omitempty"`       // Engage: further next actions of its project, not listed
	WaitsFor    []Named      `json:"waits_for,omitempty"`
	Badges      []string     `json:"badges,omitempty"` // values of the template's enum fields
	Attachments int          `json:"attachments,omitempty"`
	Rollup      *core.Rollup `json:"rollup,omitempty"`     // projects
	Excerpt     string       `json:"excerpt,omitempty"`    // notes: the start of the body as plain text
	SpaceName   string       `json:"space_name,omitempty"` // in lists that span spaces
	Score       float32      `json:"score,omitempty"`      // in a list by similarity
	// This: in a list of what is similar to one note, the note itself.
	This    bool      `json:"this,omitempty"`
	Notes   int       `json:"notes,omitempty"` // projects in the ideas list: notes filed in them
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

func title(st *core.State, id string) string {
	if it := st.Item(id); it != nil {
		return it.Title
	}
	return ""
}

func named(items []*core.Item) []Named {
	out := []Named{}
	for _, it := range items {
		out = append(out, Named{ID: it.ID, Title: it.Title, State: it.State, Owner: it.Owner, Kind: it.Kind})
	}
	return out
}

// refs names the items of the given kind behind a list of IDs, leaving out
// what is not there (any more) or in the trash. nil for none.
func refs(st *core.State, ids []string, kind string) []Named {
	var out []Named
	for _, id := range ids {
		if x := st.Item(id); x != nil && x.Kind == kind && x.State != core.StTrashed {
			out = append(out, Named{ID: x.ID, Title: x.Title, State: x.State})
		}
	}
	return out
}

func finished(state string) bool {
	return state == core.StDone || state == core.StDropped || state == core.StTrashed
}

func brief(st *core.State, it *core.Item, today string, roll map[string]core.Rollup) Brief {
	b := Brief{ID: it.ID, Space: it.Space, Kind: it.Kind, State: it.State, Rev: it.Rev, Title: it.Title,
		Project: it.Project, ProjectTitle: title(st, it.Project), Parent: it.Parent, Area: it.Area, AreaTitle: title(st, it.Area),
		Context: it.Context, Owner: it.Owner, DelegatedBy: it.DelegatedBy, WaitingOn: it.WaitingOn, DeferUntil: it.DeferUntil, DeferTime: it.DeferTime, Target: it.Target, Due: it.Due,
		Energy: it.Energy, Time: it.Time, Repeat: it.Repeat, Attachments: len(it.Attachments), Created: it.Created, Updated: it.Updated,
		Deferred:   core.PutOff(st, it, today), // itself, or with the project it is in
		Parked:     it.Kind == core.KindProject && it.State == core.StSomeday || core.Parked(st, it),
		Slipping:   it.Target != "" && it.Target < today && !finished(it.State),
		Unblocked:  core.Unblocked(it, recent(today)),
		Resurfaced: core.Resurfaced(it, recent(today)),
	}
	if b.FromLink, _ = fromLink(it); it.Source.Via == core.ViaSent {
		b.FromLink = it.Source.Ref // "@user": put into this inbox by them
	}
	b.Confidential = it.Confidential
	if r := core.Effective(st, it); r.Tier != core.RestrictOpen {
		// Veil (Privacy switch): what was restricted for itself, by its own
		// mark, its project or a protected term. A whole space's default does
		// not veil, or a space left at "local" would show nothing but
		// placeholders.
		b.Tier, b.TierWhy, b.Veil = r.Tier, r.Why, r.Why != core.WhySpace
		b.TierChip = r.Why != core.WhySpace && r.Why != core.WhyConfidential
	}
	b.MoreAreas, b.AlsoFor = refs(st, it.MoreAreas, core.KindArea), refs(st, it.AlsoFor, core.KindProject)
	if it.Kind == core.KindAction {
		b.WaitsFor = named(core.OpenBlockers(st, it))
	}
	for _, t := range st.Space.Templates {
		if t.Key == it.Template && t.Kind == it.Kind {
			for _, f := range t.Fields {
				if f.Type == "enum" && it.Fields[f.Key] != "" {
					b.Badges = append(b.Badges, f.Key+":"+it.Fields[f.Key])
				}
			}
		}
	}
	if r, ok := roll[it.ID]; ok && it.Kind == core.KindProject {
		b.Rollup = &r
	}
	return b
}

// recent is the date three days before today: how long "unblocked" and
// "resurfaced" stay highlighted (SPEC §5.6).
func recent(today string) string {
	t, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return today
	}
	return t.AddDate(0, 0, -3).Format(time.DateOnly)
}

func briefs(st *core.State, items []*core.Item, today string, roll map[string]core.Rollup) []Brief {
	out := []Brief{}
	for _, it := range items {
		out = append(out, brief(st, it, today, roll))
	}
	return out
}

var (
	reExcerptToken = regexp.MustCompile(`!?\[\[[^\]\n]*\]\]|@\[user:[a-z0-9-]+\]`)
	reExcerptMark  = regexp.MustCompile("(?m)^[ \\t]*(#{1,6}|>|[-*+]|\\d+[.)])[ \\t]+|[*_~`]+|\\[[ xX]\\][ \\t]")
	reSpaces       = regexp.MustCompile(`\s+`)
)

// excerpt is the start of a Markdown body as one line of plain text.
func excerpt(body string, max int) string {
	// Only the beginning is needed: a long note is not read to its end.
	if cut := max*8 + 400; len(body) > cut {
		for cut < len(body) && !utf8.RuneStart(body[cut]) {
			cut++
		}
		body = body[:cut]
	}
	text := reExcerptToken.ReplaceAllString(body, "")
	text = reExcerptMark.ReplaceAllString(text, "")
	text = strings.TrimSpace(reSpaces.ReplaceAllString(text, " "))
	if r := []rune(text); len(r) > max {
		return strings.TrimSpace(string(r[:max])) + "…"
	}
	return text
}

// Ref maps what the editor shows for a token to the token itself.
type Ref struct {
	Label string `json:"label"`
	Token string `json:"token"`
}

var reToken = regexp.MustCompile(`!?\[\[att:([0-9a-f]{64})\]\]|\[\[([0-9A-Za-z_-]{1,40})(?:\|([^\]\n]*))?\]\]|@\[user:([a-z0-9-]{1,64})\]`)

// editForm returns the body as the editor shows it: tokens replaced by
// readable labels ([[Title]], ![[name.png]], @Name), plus the mapping back.
// Users never see or type IDs (D-07). The client replaces labels by tokens
// when it saves.
func editForm(body string, tk tokens) (string, []Ref) {
	refs := []Ref{}
	byLabel := map[string]string{}
	text := reToken.ReplaceAllStringFunc(body, func(tok string) string {
		m := reToken.FindStringSubmatch(tok)
		label := ""
		switch {
		case m[1] != "":
			name, _, ok := tk.att(m[1])
			if !ok {
				return tok
			}
			label = tok[:strings.Index(tok, "[[")+2] + name + "]]"
		case m[2] != "":
			t, _, ok := tk.link(m[2])
			if !ok {
				return tok
			}
			if m[3] != "" {
				t = m[3]
			}
			label = "[[" + t + "]]"
		default:
			name, ok := tk.user(m[4])
			if !ok {
				return tok
			}
			label = "@" + name
		}
		// Two different tokens must not share a label: number the later ones.
		base := label
		for n := 2; byLabel[label] != "" && byLabel[label] != tok; n++ {
			suffix := " (" + strconv.Itoa(n) + ")"
			if strings.HasSuffix(base, "]]") {
				label = strings.TrimSuffix(base, "]]") + suffix + "]]"
			} else {
				label = base + suffix
			}
		}
		if byLabel[label] == "" {
			byLabel[label] = tok
			refs = append(refs, Ref{label, tok})
		}
		return label
	})
	return text, refs
}

// ProjectAbout is a project as an action's page shows it: its own text and
// the notes filed in it.
type ProjectAbout struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	BodyHTML string  `json:"body_html,omitempty"`
	Notes    []Named `json:"notes,omitempty"` // newest first, without archived ones
	More     int     `json:"more,omitempty"`  // notes not listed
}

const aboutNotes = 8

// ItemView is one item with everything its page shows.
type ItemView struct {
	*core.Item
	BodyHTML     string        `json:"body_html"`
	BodyEdit     string        `json:"body_edit"`
	Refs         []Ref         `json:"refs"`
	Transitions  []string      `json:"transitions"`
	SpaceName    string        `json:"space_name"`
	Signal       bool          `json:"signal,omitempty"` // what it waits for is a signal (core/signal.go), not a person
	ProjectTitle string        `json:"project_title,omitempty"`
	AreaTitle    string        `json:"area_title,omitempty"`
	ParentTitle  string        `json:"parent_title,omitempty"`
	Blockers     []Named       `json:"blockers"`
	Dependents   []Named       `json:"dependents"`
	Backlinks    []Named       `json:"backlinks"`
	Derived      []Named       `json:"derived"` // items created from this one
	Sources      []Named       `json:"sources"` // derived_from
	Comments     int           `json:"comments"`
	Tasks        int           `json:"tasks"` // open task lines, for "Process note"
	Deferred     bool          `json:"deferred"`
	Rollup       *core.Rollup  `json:"rollup,omitempty"`
	Warnings     []ItemWarning `json:"warnings"`
	Hints        []string      `json:"hints,omitempty"` // how the title is put (core/coach.go), unless the user turned hints off
	// For an action in a project: what the project says, so that "talk to
	// Megan" can be read with what it is about.
	About *ProjectAbout `json:"about,omitempty"`
	// For an area the user downloaded to carry to another server and has not
	// removed here yet: when that was.
	CarriedAt *time.Time `json:"carried_at,omitempty"`
	// For an area: it is where the user's new things go when they name no
	// place in Clarify.
	DefaultArea bool `json:"default_area,omitempty"`
	// For a note: it is shown on the user's Inbox page; for a note of a
	// shared space, on every member's.
	OnInbox bool `json:"on_inbox,omitempty"`
	// Shared: others can change this too (it is in a shared space). To edit
	// its text, the editor takes a hold first (hold.go).
	Shared bool `json:"shared,omitempty"`
	// Docs: it is in a collection of documents, which has no projects,
	// areas or actions: what comes out of it goes to the user's own space.
	Docs bool `json:"docs,omitempty"`
	// HeldBy is who edits it right now, when that is somebody else.
	HeldBy *Holder `json:"held_by,omitempty"`
	// Notices are the user's undismissed "From others" lines about this item:
	// its page can dismiss them too.
	Notices []core.Notification `json:"notices,omitempty"`
	// NoticeHolds: one of them says an agent needs the user. It is not to
	// be dismissed; it goes when the item no longer needs them.
	NoticeHolds bool `json:"notice_holds,omitempty"`
	// Needs are the tasks an agent put into the inbox because this work
	// cannot go on before them, each with how it stands for the agent
	// (open, done, dropped). NeededFor is the other side: the agent's task
	// that waits for this item, and NeededBy the agent.
	Needs     []Need `json:"needs,omitempty"`
	NeededFor *Named `json:"needed_for_item,omitempty"`
	NeededBy  string `json:"needed_by,omitempty"`
	// Markdown is the item as text to paste elsewhere (portableItem): the
	// page's copy button. Empty behind a lock.
	Markdown string `json:"markdown,omitempty"`
	// Expunges is the day a trashed item is removed for good (core.ExpungeAt).
	Expunges string `json:"expunges,omitempty"`
	// For an area or a project: what is open in it (core.AreaOpen,
	// core.ProjectOpen).
	AreaProjects []Brief         `json:"area_projects,omitempty"`
	AreaActions  []Brief         `json:"area_actions,omitempty"`
	TemplateDef  *core.Template  `json:"template_def,omitempty"`
	Templates    []core.Template `json:"templates"` // the space's templates for this kind
	// Related are the items most similar in meaning, from all the viewer's
	// spaces. RelatedState says whether they could be computed.
	Related      []Related `json:"related"`
	RelatedState string    `json:"related_state"`
	// Notes: the notes closest in meaning that are not linked with this one
	// yet, and the items its text links to (notes_struct.go).
	RelatedNotes []relatedNote `json:"related_notes"`
	LinksTo      []Named       `json:"links_to"`
	Options      *SpaceOptions `json:"options"`
	// Hand-over between linked servers (handover.go): the link this item
	// came from (and may be handed back to), the link it was handed to, or
	// the links it could be handed to.
	FromLink string `json:"from_link,omitempty"`
	HandBack bool   `json:"hand_back,omitempty"` // it is still open: it can be handed back
	Locked   bool   `json:"locked,omitempty"`    // confidential, and not unlocked in this session: no text here
	// Appointments of the next two weeks that the user said belong to this
	// area (their own link: calendars are per user).
	Appointments []dayEvent `json:"appointments,omitempty"`
	HandedTo     string     `json:"handed_to,omitempty"`
	HandTo       []string   `json:"hand_to,omitempty"`
	// The user's assistants this open action could be given to by setting
	// Waiting for to their name (agentNames).
	GiveAgents []string `json:"give_agents,omitempty"`
	// ProjectAgents: the user's agents an active project can be given to as
	// one piece of work (projectToAgent).
	ProjectAgents []string `json:"project_agents,omitempty"`
	// Joining (join.go). CanJoin: this open copy could be joined with an
	// item of the user's own. JoinedWith: it was, with that item. SharedWith:
	// this item stands in for copies from these links, so its thread and
	// its end are told to them. CloseWith: given away, it closes when the
	// other is done.
	CanJoin    bool     `json:"can_join,omitempty"`
	TakenBack  bool     `json:"taken_back,omitempty"` // a copy whose origin took it back
	JoinedWith *Named   `json:"joined_with,omitempty"`
	SharedWith []string `json:"shared_with,omitempty"`
	CloseWith  bool     `json:"close_with,omitempty"`
	// Back and BackAt: the action waits, and the other side has given it
	// back (core.CameBack), since when.
	Back   string    `json:"back,omitempty"`
	BackAt time.Time `json:"back_at,omitzero"`
	// … who said so last, when, and the first line of it: for an agent
	// that needs the user, what it needs.
	BackFrom   string    `json:"back_from,omitempty"`
	BackLine   string    `json:"back_line,omitempty"`
	BackLineAt time.Time `json:"back_line_at,omitzero"`
	// CanNudge: the user waits for someone on this; a follow-up can be drafted.
	CanNudge bool `json:"can_nudge,omitempty"`
	// ContactCard: what the viewer's own contacts know about whom this
	// action is done with, waits for or is to be raised with (contacts.go).
	ContactCard *contactCard `json:"contact_card,omitempty"`
	// The relations beside the tree (core/relations.go), with titles: every
	// area the item is in, the projects an action also counts for, the
	// projects a project builds on, and the projects that build on it.
	// Restriction: what may leave, with the tier's name and the reason in
	// words. Veil: hidden while the Privacy switch is on. PIN: kept behind
	// the PIN (confidential, or "no sharing").
	Restriction *tierView `json:"restriction"`
	Veil        bool      `json:"veil,omitempty"`
	PIN         bool      `json:"pin,omitempty"`
	AreaList    []Named   `json:"areas"`
	AlsoForList []Named   `json:"also_for_list"`
	Foundations []Named   `json:"foundations"`
	Supports    []Named   `json:"supports"`
}

// Related is an item similar to the one shown.
type Related struct {
	Named
	Space     string  `json:"space"`
	SpaceName string  `json:"space_name"`
	Score     float32 `json:"score"`
}

func (s *Server) related(v *store.View, hits []embed.Hit) []Related {
	out := []Related{}
	names := map[string]string{}
	for _, sp := range v.Spaces() {
		names[sp.ID] = sp.Name
	}
	for _, h := range hits {
		if x, err := v.Item(h.Space, h.ID); err == nil {
			out = append(out, Related{Named{x.ID, x.Title, x.State, x.Owner, x.Kind}, x.Space, names[x.Space], h.Score})
		}
	}
	return out
}

// SpaceOptions are the choices the forms of a space offer.
type SpaceOptions struct {
	Areas    []Named         `json:"areas"`
	Projects []Named         `json:"projects"`
	Actions  []Named         `json:"actions"` // open actions, for "blocked by"
	Contexts []wizard.Option `json:"contexts"`
	People   []string        `json:"people"`
}

func spaceOptions(st *core.State, user string) *SpaceOptions {
	o := &SpaceOptions{Areas: []Named{}, Projects: []Named{}, Actions: []Named{}, People: st.Space.People,
		Contexts: wizard.ContextOptions(core.Contexts(st, user))}
	st.Each(func(it *core.Item) {
		n := Named{ID: it.ID, Title: it.Title, State: it.State}
		switch {
		case it.Kind == core.KindArea && it.State == core.StActive:
			n.Title = core.AreaPath(st, it.ID)
			o.Areas = append(o.Areas, n)
		case it.Kind == core.KindProject && !finished(it.State):
			o.Projects = append(o.Projects, n)
		case it.Kind == core.KindAction && !finished(it.State):
			o.Actions = append(o.Actions, n)
		}
	})
	for _, l := range [][]Named{o.Areas, o.Projects, o.Actions} {
		sort.Slice(l, func(i, j int) bool { return strings.ToLower(l[i].Title)+l[i].ID < strings.ToLower(l[j].Title)+l[j].ID })
	}
	return o
}

// ItemWarning is a date warning on an item's page, with what it takes to
// say it plainly and to settle it: the other item and its target.
type ItemWarning struct {
	core.Warning
	OtherTitle  string `json:"other_title,omitempty"`
	OtherTarget string `json:"other_target,omitempty"`
}

// tokensFor resolves tokens for a viewer looking at one item.
func (s *Server) tokensFor(v *store.View, it *core.Item, lang string) tokens {
	return tokens{
		link: func(id string) (string, string, bool) {
			x, err := v.Find(id)
			if err != nil || x.State == core.StTrashed {
				return "", "", false
			}
			return x.Title, x.State, true
		},
		att: func(sha string) (string, string, bool) {
			if it != nil {
				for _, a := range it.Attachments {
					if a.SHA256 == sha {
						return a.Name, a.MIME, true
					}
				}
			}
			return "", "", false
		},
		user: func(id string) (string, bool) {
			if u := s.st.User(id); u != nil {
				return u.Name, true
			}
			return "", false
		},
		unavailable: s.t(lang, "item.unavailable"),
		doc:         s.docFinder(v),
	}
}

// docFinder returns a lookup from a document's path to the note it is
// synced into, among what the viewer can see. The path may be written
// longer or shorter than the source knows it ("repo/reviews/x.md" for
// "reviews/x.md", or just "x.md"): it matches where one ends with the other
// at a slash. If that fits several notes, a path that is exactly one of them
// wins, and otherwise none is chosen. The index is built at the first lookup.
func (s *Server) docFinder(v *store.View) func(string) (string, string, bool) {
	type doc struct{ path, id, title string }
	var docs []doc
	var once sync.Once
	return func(path string) (string, string, bool) {
		once.Do(func() {
			for _, sp := range v.Spaces() {
				st, err := v.State(sp.ID)
				if err != nil {
					continue
				}
				st.Each(func(it *core.Item) {
					if it.Tracked != nil && it.Kind == core.KindNote && it.State != core.StTrashed {
						docs = append(docs, doc{it.Tracked.Path, it.ID, it.Title})
					}
				})
			}
		})
		path = strings.TrimPrefix(path, "./")
		var found []doc
		for _, d := range docs {
			if d.path == path {
				return d.id, d.title, true
			}
			if strings.HasSuffix(d.path, "/"+path) || strings.HasSuffix(path, "/"+d.path) {
				found = append(found, d)
			}
		}
		if len(found) != 1 {
			return "", "", false
		}
		return found[0].id, found[0].title, true
	}
}

// Need is one task an agent's work waits for, as its page lists it.
type Need struct {
	Named
	Need string `json:"need"` // open, done, dropped
}

func (s *Server) itemView(v *store.View, it *core.Item, lang, today string, open bool) (*ItemView, error) {
	st, err := v.State(it.Space)
	if err != nil {
		return nil, err
	}
	restriction := s.tierView(lang, st, it)
	locked := core.Locked(st, it) && !open
	if locked {
		// The page of a confidential note, or of anything that is "no
		// sharing", behind its lock: title and relations, no text, no files.
		c := *it
		c.Body, c.Original, c.Attachments, c.Fields = "", "", nil, nil
		it = &c
	}
	tk := s.tokensFor(v, it, lang)
	iv := &ItemView{Item: it, BodyHTML: renderBody(it.Body, tk), Transitions: core.Transitions(it),
		SpaceName: st.Space.Name, ProjectTitle: title(st, it.Project), AreaTitle: title(st, it.Area), ParentTitle: title(st, it.Parent),
		Blockers: []Named{}, Dependents: []Named{}, Backlinks: []Named{}, Derived: []Named{}, Sources: []Named{},
		Tasks: len(wizard.TaskLines(it.Body)), Deferred: core.Deferred(it, today), Warnings: []ItemWarning{},
		Templates: []core.Template{}, Options: spaceOptions(st, v.User())}
	_, iv.Signal = core.SignalKey(it.WaitingOn)
	iv.BodyEdit, iv.Refs = editForm(it.Body, tk)
	iv.Locked = locked
	iv.Restriction, iv.Veil, iv.PIN = restriction, restriction.Tier != core.RestrictOpen && restriction.Why != core.WhySpace || it.Confidential, restriction.Tier == core.RestrictPrivate || it.Confidential
	if it.Kind == core.KindArea {
		iv.Appointments = s.forProject(v, v.User(), it.ID)
	}
	if link, _ := fromLink(it); link != "" && it.Source.By == v.User() {
		iv.FromLink = link
		iv.HandBack = core.HandoverOutcome(core.OutcomeReopened, it.State) == ""
		if j, joined := s.joinOf(v.User(), it.ID); joined {
			iv.HandBack = false
			if own, err := v.Find(j.Item); err == nil {
				iv.JoinedWith = &Named{ID: own.ID, Title: own.Title, Kind: own.Kind, State: own.State}
			}
		}
		if iv.TakenBack = s.takenFrom(v.User())[it.ID]; iv.TakenBack {
			iv.HandBack = false
		}
		iv.CanJoin = iv.HandBack
	}
	for _, j := range s.standsFor(v.User(), it.ID) {
		if !slices.Contains(iv.SharedWith, j.Link) {
			iv.SharedWith = append(iv.SharedWith, j.Link)
		}
	}
	iv.AreaList, iv.AlsoForList, iv.Foundations, iv.Supports = []Named{}, []Named{}, []Named{}, []Named{}
	if a := refs(st, it.Areas(), core.KindArea); a != nil {
		iv.AreaList = a
	}
	if p := refs(st, it.AlsoFor, core.KindProject); p != nil {
		iv.AlsoForList = p
	}
	if it.Kind == core.KindProject {
		iv.Foundations, iv.Supports = named(core.Foundations(st, it)), named(core.Supports(st, it.ID))
	}
	iv.CanNudge = canNudge(it, v.User())
	if it.Kind == core.KindAction && it.State == core.StWaiting && !locked && !iv.Signal {
		thread, err := v.Comments(it.Space, it.ID)
		if err != nil {
			return nil, err
		}
		iv.Back, iv.BackAt = core.CameBack(thread)
		for i := len(thread) - 1; i >= 0 && iv.Back != ""; i-- {
			if c := thread[i]; !c.Deleted && c.From != "" && c.Topic == "" {
				iv.BackFrom, iv.BackLine, iv.BackLineAt = c.From, oneLineOf(c.Body, 240), c.TS
				break
			}
		}
	}
	iv.ContactCard = s.itemContact(v.User(), it)
	for _, l := range s.userLinks(v.User()) {
		if l.Agent && !slices.Contains(iv.Options.People, l.Name) {
			// An agent is someone to wait for: its name is offered with the people.
			iv.Options.People = append(slices.Clone(iv.Options.People), l.Name)
		}
	}
	// Given away: the page offers "Take it back" and, for when the other is
	// through with it, Done. Anything else comes after taking it back.
	if s.handedNow(v.User(), it) != "" {
		iv.Transitions = slices.DeleteFunc(slices.Clone(iv.Transitions), func(st string) bool { return st != core.StDone })
	}
	iv.HandedTo = s.handedNow(v.User(), it)
	iv.CloseWith = iv.HandedTo != "" && s.closesWith(v.User(), it.ID)
	if iv.HandedTo == "" && s.canHandOver(v.User(), it) {
		iv.HandTo = linkNames(s.userLinks(v.User()))
		for _, name := range s.agentNames(v.User(), st, it) {
			if !core.SameAgent(name, it.WaitingOn) {
				iv.GiveAgents = append(iv.GiveAgents, name)
			}
		}
	}
	rel := s.Embed.SimilarTo(v, it, 12, func(x *core.Item) bool { return x.Kind != core.KindCapture })
	iv.Related, iv.RelatedState = s.related(v, rel.Hits), rel.State
	if iv.Transitions == nil {
		iv.Transitions = []string{}
	}
	for _, b := range it.BlockedBy {
		if x := st.Item(b); x != nil {
			iv.Blockers = append(iv.Blockers, Named{x.ID, x.Title, x.State, x.Owner, x.Kind})
		}
	}
	for _, d := range it.DerivedFrom {
		if x, err := v.Find(d); err == nil {
			iv.Sources = append(iv.Sources, Named{x.ID, x.Title, x.State, x.Owner, x.Kind})
		}
	}
	link := "[[" + it.ID
	var deps, back, derived []*core.Item
	st.Each(func(x *core.Item) {
		if x.ID == it.ID || x.State == core.StTrashed {
			return
		}
		for _, b := range x.BlockedBy {
			if b == it.ID {
				deps = append(deps, x)
			}
		}
		for _, d := range x.DerivedFrom {
			if d == it.ID {
				derived = append(derived, x)
			}
		}
		if strings.Contains(x.Body, link+"]]") || strings.Contains(x.Body, link+"|") {
			back = append(back, x)
		}
	})
	for _, l := range []*[]*core.Item{&deps, &back, &derived} {
		sort.Slice(*l, func(i, j int) bool { return (*l)[i].ID < (*l)[j].ID })
	}
	iv.Dependents, iv.Backlinks, iv.Derived = named(deps), named(back), named(derived)
	if iv.Comments, err = v.CommentCount(it.Space, it.ID); err != nil {
		return nil, err
	}
	if it.Kind == core.KindProject {
		r := core.Rollups(st, today)[it.ID]
		iv.Rollup = &r
	}
	if u := s.st.User(v.User()); u != nil && !u.NoCoach {
		iv.Hints = core.TitleHints(st, it)
	}
	if p := st.Item(it.Project); it.Kind == core.KindAction && p != nil && p.State != core.StTrashed {
		about := &ProjectAbout{ID: p.ID, Title: p.Title}
		if strings.TrimSpace(p.Body) != "" {
			about.BodyHTML = renderMarkdown(p.Body, s.tokensFor(v, p, lang))
		}
		var notes []*core.Item
		st.Each(func(n *core.Item) {
			if n.Kind == core.KindNote && n.ForProject(p.ID) && (n.State == core.StFiled || n.State == core.StUnsorted) {
				notes = append(notes, n)
			}
		})
		sort.Slice(notes, func(i, j int) bool { return notes[i].ID > notes[j].ID })
		for i, n := range notes {
			if i == aboutNotes {
				about.More = len(notes) - aboutNotes
				break
			}
			about.Notes = append(about.Notes, Named{ID: n.ID, Title: n.Title, State: n.State})
		}
		if about.BodyHTML != "" || len(about.Notes) > 0 {
			iv.About = about
		}
	}
	if it.Kind == core.KindNote {
		id := ""
		s.st.GetUserState(v.User(), "inbox_note", &id)
		iv.OnInbox = id == it.ID || it.InboxAll
	}
	iv.Shared, iv.Docs = st.Space.Kind == core.SpaceShared, st.Space.Docs
	if iv.Docs {
		iv.Tasks = 0 // task lines become actions in the note's space, and there are none here
	}
	if by, since := s.st.HeldBy(it.ID); by != "" && by != v.User() {
		iv.HeldBy = &Holder{by, s.nameOf(by), since}
	}
	if it.Kind == core.KindArea {
		iv.DefaultArea = s.defaultAreas(v.User())[it.Space] == it.ID
		if out, ok := s.carriedState(v.User())[it.ID]; ok {
			iv.CarriedAt = &out.At
		}
		projects, actions := core.AreaOpen(st, it.ID)
		for _, p := range projects {
			iv.AreaProjects = append(iv.AreaProjects, brief(st, p, today, nil))
		}
		for _, x := range actions {
			iv.AreaActions = append(iv.AreaActions, brief(st, x, today, nil))
		}
	}
	if !locked {
		iv.Markdown = portableItem(it, tk)
	}
	if all, _ := needsOf(v, it.ID); len(all) > 0 {
		for _, n := range all {
			with := n.Item.WaitingOn
			if with == "" && n.Item.Owner != v.User() {
				with = n.Item.Owner
			}
			iv.Needs = append(iv.Needs, Need{Named{n.Item.ID, n.Item.Title, n.Item.State, with, n.Item.Kind}, n.State})
		}
	}
	if it.NeededFor != "" {
		if x, err := v.Find(it.NeededFor); err == nil {
			iv.NeededFor = &Named{x.ID, x.Title, x.State, x.Owner, x.Kind}
			iv.NeededBy = core.AgentOf(x.Source)
		}
	}
	if it.Kind == core.KindProject && it.State == core.StActive && !locked {
		iv.ProjectAgents = s.agentNames(v.User(), st, it)
	}
	if at := core.ExpungeAt(it); !at.IsZero() {
		iv.Expunges = at.In(s.st.Now().Location()).Format(time.DateOnly)
	}
	if all, err := s.notices(v); err == nil {
		for _, n := range all {
			if n.Item == it.ID {
				iv.Notices = append(iv.Notices, n)
				iv.NoticeHolds = iv.NoticeHolds || n.Type == core.NoteAgentNeedsYou
			}
		}
	}
	if it.Kind == core.KindProject {
		projects, actions := core.ProjectOpen(st, it.ID)
		for _, p := range projects {
			iv.AreaProjects = append(iv.AreaProjects, brief(st, p, today, nil))
		}
		for _, x := range actions {
			iv.AreaActions = append(iv.AreaActions, brief(st, x, today, nil))
		}
	}
	for _, w := range core.Warnings(st, today) {
		if w.Item == it.ID {
			iw := ItemWarning{Warning: w}
			if x := st.Item(w.Other); x != nil {
				iw.OtherTitle, iw.OtherTarget = x.Title, x.Target
			}
			iv.Warnings = append(iv.Warnings, iw)
		}
	}
	// "Related" is for what is close in meaning and not linked yet: what the
	// page already shows under another heading is left out.
	linked := map[string]bool{it.Project: true, it.Parent: true, it.Area: true}
	for _, l := range [][]string{it.MoreAreas, it.AlsoFor, it.BuildsOn} {
		for _, id := range l {
			linked[id] = true
		}
	}
	for _, l := range [][]Named{iv.Blockers, iv.Dependents, iv.Backlinks, iv.Derived, iv.Sources} {
		for _, n := range l {
			linked[n.ID] = true
		}
	}
	iv.RelatedNotes, iv.LinksTo = []relatedNote{}, []Named{}
	if it.Kind == core.KindNote {
		// A note's page lists the notes near it in full; the chip row is
		// left for what is of another kind.
		near := s.Embed.LikeItem(v, it, 24, func(x *core.Item) bool { return x.Kind == core.KindNote })
		iv.RelatedNotes, iv.LinksTo = s.relatedNotes(v, it, near.Hits, linked, today)
		iv.Related = slices.DeleteFunc(iv.Related, func(r Related) bool { return r.Kind == core.KindNote })
	}
	if it.Kind != core.KindNote {
		// What the text of an action or project links to: its attached notes.
		for _, id := range structure.LinksTo(it.Body) {
			if x, err := v.Find(id); err == nil && x.State != core.StTrashed {
				iv.LinksTo = append(iv.LinksTo, Named{x.ID, x.Title, x.State, x.Owner, x.Kind})
				linked[id] = true
			}
		}
	}
	iv.Related = slices.DeleteFunc(iv.Related, func(r Related) bool { return linked[r.ID] })
	if len(iv.Related) > 5 {
		iv.Related = iv.Related[:5]
	}
	for i, t := range st.Space.Templates {
		if t.Kind == it.Kind {
			iv.Templates = append(iv.Templates, t)
			if t.Key == it.Template {
				iv.TemplateDef = &st.Space.Templates[i]
			}
		}
	}
	return iv, nil
}

// board builds the columns of SPEC §5.8 from the actions and captures of one
// space, optionally narrowed to an area, a project subtree or a field value.
type Column struct {
	Key   string  `json:"key"`
	Items []Brief `json:"items"`
}

func board(st *core.State, today string, now time.Time, area, project, field string) []Column {
	inSubtree := map[string]bool{}
	if project != "" {
		inSubtree[project] = true
		for changed := true; changed; {
			changed = false
			st.Each(func(it *core.Item) {
				if it.Kind == core.KindProject && inSubtree[it.Parent] && !inSubtree[it.ID] {
					inSubtree[it.ID], changed = true, true
				}
			})
		}
	}
	fk, fv, _ := strings.Cut(field, ":")
	cols := map[string][]*core.Item{}
	st.Each(func(it *core.Item) {
		if it.Kind != core.KindAction && it.Kind != core.KindCapture {
			return
		}
		inProject := slices.ContainsFunc(it.Projects(), func(p string) bool { return inSubtree[p] })
		if area != "" && !core.UnderArea(st, it, area) || project != "" && !inProject || field != "" && it.Fields[fk] != fv {
			return
		}
		key := it.State
		switch {
		case it.State == core.StDropped || it.State == core.StTrashed:
			return
		case it.State == core.StDone:
			if now.Sub(it.Updated) > 14*24*time.Hour {
				return
			}
		case core.Deferred(it, today):
			key = "deferred"
		}
		cols[key] = append(cols[key], it)
	})
	var out []Column
	for _, key := range []string{core.StInbox, core.StNext, core.StPlanned, core.StWaiting, "deferred", core.StSomeday, core.StDone} {
		items := cols[key]
		if key == core.StNext {
			core.SortEngage(items, today)
		} else {
			sort.Slice(items, func(i, j int) bool {
				if key == core.StDone {
					return items[i].Updated.After(items[j].Updated)
				}
				return items[i].ID < items[j].ID
			})
		}
		out = append(out, Column{key, briefs(st, items, today, nil)})
	}
	return out
}

// allSpaces is the board's "every space of mine". It is not a valid space ID.
const allSpaces = "*"

// mergeColumns adds the columns of another space's board to cols and keeps
// each column in the order a single board has: next actions by due date,
// target and age, done by when, everything else by age.
func mergeColumns(cols, more []Column, today string) []Column {
	if cols == nil {
		return more
	}
	last := func(s string) string { // no date sorts after any date
		if s == "" {
			return "9999-99-99"
		}
		return s
	}
	forToday := func(b Brief) bool {
		return b.Due != "" && b.Due <= today || b.Target != "" && b.Target <= today || b.Resurfaced || b.DeferUntil == today
	}
	for i := range cols {
		items := append(cols[i].Items, more[i].Items...)
		key := cols[i].Key
		sort.SliceStable(items, func(a, b int) bool {
			x, y := items[a], items[b]
			switch key {
			case core.StDone:
				return x.Updated.After(y.Updated)
			case core.StNext:
				// As in Engage: what the day asks for leads.
				if tx, ty := forToday(x), forToday(y); tx != ty {
					return tx
				}
				if dx, dy := last(x.Due), last(y.Due); dx != dy {
					return dx < dy
				}
				if tx, ty := last(x.Target), last(y.Target); tx != ty {
					return tx < ty
				}
			}
			if !x.Created.Equal(y.Created) {
				return x.Created.Before(y.Created)
			}
			return x.ID < y.ID
		})
		cols[i].Items = items
	}
	return cols
}

// Plan is the plan view of one project: its subtree with roll-ups, the
// actions and notes in it, and the date warnings that concern it (SPEC §6.4).
type Plan struct {
	Root     string         `json:"root"`
	Space    string         `json:"space"`
	Projects []Brief        `json:"projects"` // root first, then descendants
	Actions  []Brief        `json:"actions"`
	Notes    []Brief        `json:"notes"`
	Warnings []core.Warning `json:"warnings"`
	// Suggested are loose notes that might belong to the root project.
	Suggested []Brief `json:"suggested"`
	// Appointments of the next two weeks that the viewer linked to the root
	// project (appoint.go). They are the viewer's own: calendars are per user.
	Appointments []dayEvent `json:"appointments"`
	// Shared are actions of other projects that also count for a project of
	// this plan: each is shown there, marked with its home project.
	Shared []SharedStep `json:"shared"`
	// SharedNotes are notes of other projects that are also for a project
	// of this plan, marked in the same way.
	SharedNotes []SharedStep `json:"shared_notes"`
	// BuiltOn are the projects the root builds on, each with its next
	// actions, so that the plan shows what is moving underneath it; Supports
	// are the projects that build on the root.
	BuiltOn  []Foundation `json:"built_on"`
	Supports []Brief      `json:"supports"`
}

// SharedStep is an action or note in the plan of a project it is also for.
type SharedStep struct {
	Brief
	In string `json:"in"` // the project of this plan it is shown in
}

// Foundation is a project another one builds on, as that one's plan shows it.
type Foundation struct {
	Brief
	Next []Brief `json:"next"` // its next actions, the first few
	More int     `json:"more"` // how many more it has
}

// foundationNext is how many next actions of a foundation a plan shows.
const foundationNext = 3

func plan(st *core.State, root *core.Item, today string) *Plan {
	roll := core.Rollups(st, today)
	in := map[string]bool{root.ID: true}
	order := []*core.Item{root}
	for i := 0; i < len(order); i++ {
		var kids []*core.Item
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindProject && it.Parent == order[i].ID && !in[it.ID] && it.State != core.StTrashed {
				kids = append(kids, it)
			}
		})
		sort.Slice(kids, func(a, b int) bool { return kids[a].ID < kids[b].ID })
		for _, k := range kids {
			in[k.ID] = true
		}
		order = append(order, kids...)
	}
	p := &Plan{Root: root.ID, Space: root.Space, Projects: briefs(st, order, today, roll), Warnings: []core.Warning{}, Suggested: []Brief{},
		Shared: []SharedStep{}, SharedNotes: []SharedStep{}, BuiltOn: []Foundation{}, Supports: briefs(st, core.Supports(st, root.ID), today, roll)}
	var actions, notes, shared []*core.Item
	st.Each(func(it *core.Item) {
		if (it.Kind == core.KindAction || it.Kind == core.KindNote) && it.State != core.StTrashed && slices.ContainsFunc(it.AlsoFor, func(id string) bool { return in[id] }) {
			shared = append(shared, it)
		}
		if !in[it.Project] || it.State == core.StTrashed {
			return
		}
		switch it.Kind {
		case core.KindAction:
			actions = append(actions, it)
		case core.KindNote:
			notes = append(notes, it)
		}
	})
	// Actions in the order they can be done: what waits for nothing in its
	// project first, then what waits for that, and so on; among equals the
	// older first. The plan draws its lines downwards from that.
	steps := core.Steps(st, actions)
	sort.Slice(actions, func(i, j int) bool {
		if a, b := steps[actions[i].ID], steps[actions[j].ID]; a != b {
			return a < b
		}
		return actions[i].ID < actions[j].ID
	})
	sort.Slice(notes, func(i, j int) bool { return notes[i].ID < notes[j].ID })
	p.Actions, p.Notes = briefs(st, actions, today, nil), briefs(st, notes, today, nil)
	sort.Slice(shared, func(i, j int) bool { return shared[i].ID < shared[j].ID })
	for _, it := range shared {
		for _, id := range it.AlsoFor {
			switch {
			case !in[id] || in[it.Project]: // its home is in this plan too: it is listed there
			case it.Kind == core.KindNote:
				p.SharedNotes = append(p.SharedNotes, SharedStep{brief(st, it, today, nil), id})
			default:
				p.Shared = append(p.Shared, SharedStep{brief(st, it, today, nil), id})
			}
		}
	}
	for _, f := range core.Foundations(st, root) {
		fd := Foundation{Brief: brief(st, f, today, roll), Next: []Brief{}}
		var next []*core.Item
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindAction && it.ForProject(f.ID) && (it.State == core.StNext || it.State == core.StWaiting) && !core.PutOff(st, it, today) {
				next = append(next, it)
			}
		})
		core.SortEngage(next, today)
		if len(next) > foundationNext {
			next, fd.More = next[:foundationNext], len(next)-foundationNext
		}
		fd.Next = briefs(st, next, today, nil)
		p.BuiltOn = append(p.BuiltOn, fd)
	}
	mine := map[string]bool{}
	for _, a := range actions {
		mine[a.ID] = true
	}
	for _, w := range core.Warnings(st, today) {
		if in[w.Item] || mine[w.Item] {
			p.Warnings = append(p.Warnings, w)
		}
	}
	return p
}
