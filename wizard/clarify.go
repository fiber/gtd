package wizard

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
)

// StepClarify is Clarify's one screen: the capture on one side, every
// decision about it on the other (SPEC §5.2).
const StepClarify = "clarify"

// NewProject is the project a capture turns into.
type NewProject struct {
	Title  string `json:"title"`
	Parent string `json:"parent,omitempty"`
	Area   string `json:"area,omitempty"`
	Target string `json:"target,omitempty"`
}

// Followup is a planned action after the next action.
type Followup struct {
	Title  string `json:"title"`
	Target string `json:"target,omitempty"`
}

// Clarify processes one capture. The zero value is not usable: StartClarify.
type Clarify struct {
	// The capture as it was when the wizard started.
	Item        string            `json:"item"`
	Rev         uint64            `json:"rev"`
	Original    string            `json:"original"`
	OldTitle    string            `json:"old_title"`
	OldBody     string            `json:"old_body"`
	Attachments []core.Attachment `json:"attachments,omitempty"`

	// What the panel shows: the answers so far, by field key. Which fields
	// there are follows from them (Step).
	Values      map[string]string `json:"values"`
	DoneActions []string          `json:"done_actions,omitempty"` // done in two minutes, before Action
	Followups   []Followup        `json:"followups,omitempty"`

	// The decision, read from Values when the panel is applied.
	Title      string      `json:"title"`
	Body       string      `json:"body"`
	Outcome    string      `json:"outcome,omitempty"`     // trash | someday | reference | action | duplicate | send | later
	Multi      bool        `json:"multi,omitempty"`       // more than one step: a project
	Space      string      `json:"space,omitempty"`       // the shared space the capture moves to; "" = it stays
	SendTo     string      `json:"send_to,omitempty"`     // the linked server the capture is sent to
	Project    string      `json:"project,omitempty"`     // existing project
	NewProject *NewProject `json:"new_project,omitempty"` // the capture becomes this project
	Area       string      `json:"area,omitempty"`
	Template   string      `json:"template,omitempty"`
	Action     string      `json:"action,omitempty"`
	Complete   bool        `json:"complete,omitempty"`  // the project is finished with DoneActions
	Duplicate  string      `json:"duplicate,omitempty"` // the item this capture is a duplicate of
	WaitingOn  string      `json:"waiting_on,omitempty"`
	GiveTo     string      `json:"give_to,omitempty"`  // the user of this server the action is given to; it is then waited for
	HandTo     string      `json:"hand_to,omitempty"`  // the linked server the action is handed to; it is then waited for
	Delegate   string      `json:"delegate,omitempty"` // the member who gets the action
	Context    string      `json:"context,omitempty"`
	Defer      string      `json:"defer,omitempty"`
	DeferTime  string      `json:"defer_time,omitempty"`
	Target     string      `json:"target,omitempty"`
	Due        string      `json:"due,omitempty"`
	Energy     string      `json:"energy,omitempty"`
	Time       string      `json:"time,omitempty"`
	// Restrict is what may leave (core/restrict.go), chosen in the panel
	// for whatever the capture becomes; OldRestrict is the capture's mark
	// when the wizard started.
	Restrict    string `json:"restrict,omitempty"`
	OldRestrict string `json:"old_restrict,omitempty"`
}

// StartClarify begins with a capture from the inbox.
func StartClarify(capture *core.Item) Clarify {
	c := Clarify{Item: capture.ID, Rev: capture.Rev, Original: capture.Original,
		OldTitle: capture.Title, OldBody: capture.Body, Attachments: capture.Attachments,
		OldRestrict: capture.Restrict,
		Values:      map[string]string{"title": capture.Title, "body": capture.Body, "restrict": tierOpen}}
	if capture.Restrict != "" {
		c.Values["restrict"] = capture.Restrict
	}
	return c
}

// tierOpen stands for the open tier in the panel, where a chip needs a value.
const tierOpen = "open"

var (
	kinds     = labels("clarify.opt.", "action", "project", "reference", "someday")
	energies  = labels("energy.", "low", "med", "high")
	durations = labels("time.", "5m", "15m", "30m", "1h", "2h+")
	// What may leave: asked for every kind, so that a capture is classified
	// when it is processed.
	tiers = labels("item.restrict.", tierOpen, core.RestrictLocal, core.RestrictNoAI, core.RestrictPrivate)
)

// among returns v if it is one of the options, and otherwise fallback: what
// the panel shows is always a real choice, also after the space changed.
func among(v string, opts []Option, fallback string) string {
	if slices.ContainsFunc(opts, func(o Option) bool { return o.Value == v }) {
		return v
	}
	return fallback
}

// home is the space the capture is in: the first of the offered ones.
func (c Clarify) home(env Env) string {
	if len(env.Spaces) > 0 {
		return env.Spaces[0].ID
	}
	return env.Space.ID
}

// placeless is the answer to saving something that would belong nowhere.
func placeless() error { return &InputError{"area", "err.placeless"} }

func (c Clarify) kind() string { return among(c.Values["kind"], kinds, "action") }

// actionKey is the field that holds the next action: the title, unless the
// capture becomes a new project, whose outcome is then the title.
func (c Clarify) actionKey(env Env) string {
	if _, existing := env.project(c.Values["project"]); c.kind() == "project" && !existing {
		return "action"
	}
	return "title"
}

// whoOptions: me, a member of the space (delegation, COLLAB §3), someone on
// a linked server (the action stays here, waiting, and arrives in their
// inbox), or someone who is not a user anywhere (then it is something to
// wait for).
func (c Clarify) whoOptions(env Env) []Option {
	opts := []Option{{Value: "me", Label: "clarify.opt.me"}}
	for _, m := range env.Members {
		opts = append(opts, Option{Value: "member:" + m.ID, Text: m.Title})
	}
	for _, u := range env.Colleagues {
		opts = append(opts, Option{Value: "user:" + u.ID, Text: u.Title})
	}
	for _, name := range env.Links {
		opts = append(opts, Option{Value: "link:" + name, Label: "clarify.opt.hand_over", Text: name})
	}
	for _, name := range env.Agents {
		opts = append(opts, Option{Value: "agent:" + name, Label: "clarify.opt.agent", Text: name})
	}
	return append(opts, Option{Value: "person", Label: "clarify.opt.person"})
}

// proposedFor is what a model proposed for a field of the panel as it is
// now. The model names the next step ("action") and, for a new project, its
// outcome; which field holds which depends on what the capture becomes.
func (c Clarify) proposedFor(env Env, key string) string {
	p := env.Proposed
	if key != "title" && key != "action" {
		return p[key]
	}
	switch kind := c.kind(); {
	case kind != "action" && kind != "project":
		if key == "title" {
			return p["title"] // a reference or a someday item: a name
		}
	case key == c.actionKey(env):
		return p["action"]
	case key == "title":
		return p["outcome"] // a new project: the title is its outcome
	}
	return ""
}

// Take returns the answers with everything the model proposed taken over:
// the user pressed "take all". What the panel does not offer is dropped by
// Step and Next as for any other answer.
func (c Clarify) Take(env Env, values map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range values {
		out[k] = v
	}
	for _, k := range []string{"kind", "project"} {
		if v := env.Proposed[k]; v != "" {
			out[k] = v
		}
	}
	c.Values = out // the fields below depend on kind and project
	for _, k := range []string{"title", "action", "context", "time", "energy"} {
		if v := c.proposedFor(env, k); v != "" {
			out[k] = v
		}
	}
	// The dates of the step, where the kind has a step and the day is still ahead.
	if kind := c.kind(); kind == "action" || kind == "project" {
		for _, k := range []string{"target", "due"} {
			if v := c.proposedFor(env, k); fromToday(v, env.Today) {
				out[k] = v
			}
		}
	}
	return out
}

// fromToday says whether v is a day (YYYY-MM-DD) that is today or later.
func fromToday(v, today string) bool {
	_, err := time.Parse(time.DateOnly, v)
	return err == nil && v >= today
}

// Step describes the panel for the answers so far. A field marked Live
// decides which other fields there are: the client sends the answers again
// (choice "change") when it changes, and shows the step that comes back.
func (c Clarify) Step(env Env) Step {
	v := c.Values
	kind := c.kind()
	s := Step{Type: TypePanel, Key: StepClarify, Question: "clarify.what", Subject: c.OldTitle,
		Data: map[string]any{"original": c.Original, "attachments": c.Attachments}}
	areas := refOptions("option.none", env.Areas)
	if d, ok := env.defaultArea(); ok {
		// Nothing chosen means the user's default area, and says so.
		areas[0] = Option{Value: "", Label: "option.default_area", Text: d.Title}
	}
	add := func(f ...Field) { s.Fields = append(s.Fields, f...) }

	add(Field{Key: "kind", Type: "chips", Label: "field.kind", Value: kind, Options: kinds, Live: true})
	title := Field{Key: "title", Type: "text", Label: "field.title", Value: v["title"], Required: true}
	if kind == "action" {
		// A single action is just "the action". "Next action" is said only
		// where there is a project it is the next step of.
		title.Label, title.Hint = "field.single_action", "hint.action"
	}
	if kind == "project" {
		projects := refOptions("option.new_project", env.Projects)
		add(Field{Key: "project", Type: "select", Label: "field.add_to_project", Value: among(v["project"], projects, ""),
			Options: projects, Suggest: env.suggest(), Live: true})
		if c.actionKey(env) == "title" {
			title.Label, title.Hint = "field.action", "hint.action"
			add(title)
		} else {
			title.Label, title.Hint = "field.outcome", "hint.outcome"
			parents := refOptions("option.none", env.Projects)
			add(title,
				Field{Key: "action", Type: "text", Label: "field.action", Value: v["action"], Required: true, Hint: "hint.action"},
				Field{Key: "parent", Type: "select", Label: "field.parent", Value: among(v["parent"], parents, ""), Options: parents, Suggest: env.suggest()},
				Field{Key: "project_target", Type: "date", Label: "field.project_target", Value: v["project_target"], Options: DatePresets(env.Today)})
		}
	} else {
		add(title)
	}
	// Where it belongs (SPEC §5.2 step 2), only with shared spaces to choose
	// from: the space it is in is set, so nothing has to be touched for what
	// stays private. A suggestion never chooses (invariant 2).
	if len(env.Spaces) > 1 {
		f := Field{Key: "space", Type: "chips", Label: "field.space", Live: true}
		for i, sp := range env.Spaces {
			if sp.Notes && kind != "reference" {
				continue // a collection of documents takes notes only
			}
			o := Option{Value: sp.ID, Text: sp.Title}
			if i == 0 {
				o.Label = "clarify.opt.personal"
			}
			f.Options = append(f.Options, o)
		}
		// Before the user touched it, the space they picked when making the
		// capture is selected: their own choice, not a suggestion.
		f.Value = among(v["space"], f.Options, among(env.SpaceHint, f.Options, env.Spaces[0].ID))
		if len(c.Attachments) > 0 {
			f.Hint = "hint.space_attachments"
		}
		if len(f.Options) > 1 {
			add(f)
		}
	}
	switch kind {
	case "someday":
		add(Field{Key: "defer_until", Type: "date", Label: "field.defer_until", Value: v["defer_until"], Options: DatePresets(env.Today)})
	case "reference":
		projects := refOptions("option.unsorted", env.Projects)
		add(Field{Key: "project", Type: "select", Label: "field.project", Value: among(v["project"], projects, ""), Options: projects, Suggest: env.suggest()},
			Field{Key: "new_project", Type: "text", Label: "field.new_project", Value: v["new_project"]},
			Field{Key: "area", Type: "select", Label: "field.area", Value: among(v["area"], areas, ""), Options: areas})
		if tpls := c.templates(env, core.KindNote); len(tpls) > 1 {
			add(Field{Key: "template", Type: "select", Label: "field.template", Value: among(v["template"], tpls, ""), Options: tpls})
		}
	default: // an action, alone or as the next step of a project
		who := c.whoOptions(env)
		if kind != "project" && len(env.Projects) > 0 {
			// A single action may be a step of a project that exists: said
			// here, without going by way of "Project" above. Its place is
			// then the project, and no area has to be named.
			projects := refOptions("option.no_project", env.Projects)
			add(Field{Key: "project", Type: "select", Label: "field.project", Value: among(v["project"], projects, ""), Options: projects, Suggest: env.suggest()})
		}
		if kind != "project" {
			// Or a project that does not exist yet: named here, it is made
			// with the action as its first step.
			add(Field{Key: "new_project", Type: "text", Label: "field.new_project", Value: v["new_project"]})
		}
		add(Field{Key: "area", Type: "select", Label: "field.area", Value: among(v["area"], areas, ""), Options: areas},
			Field{Key: "who", Type: "chips", Label: "field.who", Value: among(v["who"], who, "me"), Options: who, Live: true})
		if v["who"] == "person" {
			add(Field{Key: "waiting_on", Type: "text", Label: "field.waiting_on", Value: v["waiting_on"], Required: true})
			s.Data["people"] = env.Space.People
		}
		contexts := ContextOptions(env.Contexts)
		add(Field{Key: "context", Type: "chips", Label: "field.context", Value: among(v["context"], contexts, ""), Options: contexts},
			Field{Key: "time", Type: "chips", Label: "field.time", Value: among(v["time"], durations, ""), Options: durations},
			Field{Key: "energy", Type: "chips", Label: "field.energy", Value: among(v["energy"], energies, ""), Options: energies},
			Field{Key: "defer_until", Type: "date", Label: "field.defer_until", Value: v["defer_until"], Options: DatePresets(env.Today)},
			Field{Key: "defer_time", Type: "time", Label: "field.defer_time", Value: v["defer_time"]},
			Field{Key: "target", Type: "date", Label: "field.target", Value: v["target"], Options: DatePresets(env.Today)},
			Field{Key: "due", Type: "date", Label: "field.due", Value: v["due"], Hint: "hint.due"})
	}
	add(Field{Key: "restrict", Type: "chips", Label: "field.restrict", Value: among(v["restrict"], tiers, tierOpen), Options: tiers, Hint: "hint.restrict"})
	// The notes follow what they are the notes of: the title (and, where a
	// project gets its next action in the same panel, that action), not the
	// end of the panel, where they were easy to miss.
	body := Field{Key: "body", Type: "textarea", Label: "field.body", Value: v["body"]}
	at := slices.IndexFunc(s.Fields, func(f Field) bool { return f.Key == "title" }) + 1
	if at < len(s.Fields) && s.Fields[at].Key == "action" {
		at++
	}
	s.Fields = slices.Insert(s.Fields, at, body)
	// The two-minute rule holds for Clarify itself: what it is, what it is
	// called, which project, and who does it are asked. The rest can be
	// said now, under "More", or later on the item's page.
	// Everything has a place in the tree (owner, 2026-11-30): an action or
	// note is in a project or an area, a new project in an area or under a
	// project. So the area is asked too, wherever the space has areas.
	// The context too (owner, 2026-12-02): an action is looked for by it.
	asked := []string{"kind", "title", "action", "project", "new_project", "area", "space", "who", "waiting_on", "context", "duplicate", "send_to"}
	for i := range s.Fields {
		s.Fields[i].More = !slices.Contains(asked, s.Fields[i].Key)
	}
	if kind == "project" {
		// Anything after that? Each planned step waits for the one before.
		// Last in the panel: the steps added so far are listed below it.
		add(Field{Key: "followup", Type: "text", Label: "field.followup", Value: v["followup"]},
			Field{Key: "followup_target", Type: "date", Label: "field.followup_target", Value: v["followup_target"], Options: DatePresets(env.Today)})
		if len(c.Followups) > 0 {
			var after []string
			for _, f := range c.Followups {
				after = append(after, f.Title)
			}
			s.Data["after"] = after
		}
		if len(c.DoneActions) > 0 {
			// SPEC §5.3: "Next action for <project>, or is it complete?"
			s.Question = "clarify.action_next"
			s.Data["done"] = c.DoneActions
		}
	}

	// What a model proposed is offered at its field, where the field has it
	// as a choice (or takes any text) and does not say so already.
	offered := false
	for i := range s.Fields {
		f := &s.Fields[i]
		p := c.proposedFor(env, f.Key)
		if p == "" || p == f.Value || slices.ContainsFunc(f.Suggest, func(o Option) bool { return o.Value == p }) {
			continue
		}
		if f.Type == "date" {
			// A proposed day (a deadline the capture states) is offered while
			// it is still ahead: proposals may be older than today.
			if (f.Key == "due" || f.Key == "target") && fromToday(p, env.Today) {
				f.Suggest = append(f.Suggest, Option{Value: p, Text: p})
				offered = true
			}
		} else if j := slices.IndexFunc(f.Options, func(o Option) bool { return o.Value == p }); j >= 0 {
			f.Suggest = append(f.Suggest, f.Options[j])
			offered = true
		} else if f.Type == "text" {
			f.Suggest = append(f.Suggest, Option{Value: p, Text: p})
			offered = true
		}
	}
	if env.AI {
		s.Data["ai"] = true
	}
	if offered {
		s.Data["proposed"] = true // there is something to take (choice "take")
	}

	// The first option is what Enter does: it applies the panel.
	s.Options = []Option{{Value: "apply", Label: "clarify.opt.apply"}}
	if kind == "action" || kind == "project" {
		// The two-minute rule (SPEC §5.2 step 6): do it now, and say so.
		s.Options = append(s.Options, Option{Value: "done", Label: "clarify.opt.done"})
	}
	if kind == "project" {
		if len(c.DoneActions) > 0 {
			s.Options = append(s.Options, Option{Value: "complete", Label: "clarify.opt.complete"})
		}
		s.Options = append(s.Options, Option{Value: "add", Label: "clarify.opt.add"})
	}
	if env.Later {
		s.Options = append(s.Options, Option{Value: "later", Label: "clarify.opt.later"})
	}
	s.Options = append(s.Options, Option{Value: "trash", Label: "clarify.opt.trash"})
	for _, name := range env.Links {
		s.Options = append(s.Options, Option{Value: "send:" + name, Label: "clarify.opt.send", Text: name})
	}
	if len(env.Similar) > 0 {
		s.Data["similar"] = env.Similar
		// "Duplicate of…" appends the capture to that item. Only for items
		// of the space the capture is in: a batch of ops stays in one space.
		for _, sim := range env.Similar {
			if sim.Space == c.home(env) {
				s.Options = append(s.Options, Option{Value: "dup:" + sim.ID, Label: "clarify.opt.duplicate", Text: sim.Title})
			}
		}
	}
	return s
}

// templates returns the space's templates for a kind as options, led by "none".
func (c Clarify) templates(env Env, kind string) []Option {
	out := []Option{{Value: "", Label: "option.none"}}
	for _, t := range env.Templates {
		if t.Kind == kind {
			out = append(out, Option{Value: t.Key, Text: t.Key})
		}
	}
	return out
}

// ChoiceChange is the answer that decides nothing: the client sends it with
// the current values when a Live field changed, to learn what the panel
// looks like now.
const ChoiceChange = "change"

// Next takes the panel as the user left it. "change" only redraws it; "add"
// and, in a project, "done" note one more step and stay; every other choice
// ends the wizard with the ops that turn the capture into what was decided.
// newID supplies IDs for the items those ops create. env belongs to the
// space chosen in the values. A rejected answer returns c unchanged.
func (c Clarify) Next(env Env, in Input, newID func() string) (next Clarify, ops []core.Op, done bool, err error) {
	old := c
	prev := c.Values["project"]
	c.Values = map[string]string{}
	for k, v := range in.Values {
		c.Values[k] = v
	}
	if in.Choice == ChoiceChange {
		// Adding to an existing project: its area is the action's, until the
		// user says otherwise.
		if p, ok := env.project(c.Values["project"]); ok && c.kind() == "project" && p.ID != prev {
			c.Values["area"] = p.Area
		}
		// Who does it says where: the context that went with them so far
		// is proposed, while the user has not chosen one of their own (none,
		// or the one proposed for whoever was named before).
		if who := c.Values["who"]; who != old.Values["who"] {
			if ctx := c.Values["context"]; ctx == "" || ctx == env.whoContext(old.Values["who"]) {
				c.Values["context"] = env.whoContext(who)
			}
		}
		return c, nil, false, nil
	}
	step := c.Step(env)
	if err := choice(in, step.Options); err != nil {
		return old, nil, false, err
	}
	val := func(k string) string { return strings.TrimSpace(in.Values[k]) }
	finish := func() (Clarify, []core.Op, bool, error) { return c, c.ops(env, newID), true, nil }
	fail := func(err error) (Clarify, []core.Op, bool, error) { return old, nil, false, err }
	has := func(k string) (Field, bool) {
		for _, f := range step.Fields {
			if f.Key == k {
				return f, true
			}
		}
		return Field{}, false
	}
	// pick validates an optional choice among the options of a field the
	// panel shows. A field it does not show has no value.
	pick := func(k string) (string, error) {
		f, ok := has(k)
		if !ok {
			return "", nil
		}
		return oneOf(in, k, f.Options)
	}

	switch {
	case strings.HasPrefix(in.Choice, "dup:"):
		c.Outcome, c.Duplicate = "duplicate", strings.TrimPrefix(in.Choice, "dup:")
		return finish()
	case in.Choice == "later":
		// Not decided now. Nothing changes; the caller puts the capture a
		// few places back in the queue.
		c.Outcome = "later"
		return c, nil, true, nil
	case strings.HasPrefix(in.Choice, "send:"):
		// It belongs on another server: it goes to the inbox there as it
		// was captured, and is decided there.
		c.Outcome, c.SendTo = "send", strings.TrimPrefix(in.Choice, "send:")
		return finish()
	case in.Choice == "trash": // nothing else matters for what is thrown away
		c.Outcome = "trash"
		return finish()
	case in.Choice == "add":
		t := val("followup")
		if t == "" {
			return fail(required("followup"))
		}
		target, err := date(in, "followup_target")
		if err != nil {
			return fail(err)
		}
		c.Followups = append(slices.Clone(c.Followups), Followup{Title: t, Target: target})
		c.Values["followup"], c.Values["followup_target"] = "", ""
		return c, nil, false, nil
	}

	// apply, done or complete: read the decision from the values.
	kind := c.kind()
	c.Body = strings.TrimRight(in.Values["body"], " \t\r\n")
	if c.Restrict, err = oneOf(in, "restrict", tiers); err != nil {
		return fail(err)
	}
	if c.Restrict == tierOpen {
		c.Restrict = core.RestrictOpen
	}
	// The first space is the one the capture is in: it stays. No chip
	// selected means the same.
	if f, ok := has("space"); ok {
		if c.Space, err = oneOf(in, "space", f.Options); err != nil {
			return fail(err)
		}
		if c.Space == f.Options[0].Value {
			c.Space = ""
		}
	}
	switch kind {
	case "someday":
		c.Outcome = kind
		if c.Title = val("title"); c.Title == "" {
			return fail(required("title"))
		}
		if c.Defer, err = date(in, "defer_until"); err != nil {
			return fail(err)
		}
		return finish()
	case "reference":
		c.Outcome = kind
		if c.Title = val("title"); c.Title == "" {
			return fail(required("title"))
		}
		if c.Project, err = pick("project"); err != nil {
			return fail(err)
		}
		if c.Area, err = pick("area"); err != nil {
			return fail(err)
		}
		if c.Template, err = pick("template"); err != nil {
			return fail(err)
		}
		if c.Project == "" && c.Area == "" {
			c.Area = env.DefaultAreaID() // nowhere else: the user's default area
		}
		if t := val("new_project"); t != "" {
			// "New project" for a reference note: the note is filed into it.
			c.Project, c.NewProject = "", &NewProject{Title: t, Area: c.Area}
		}
		if c.Project == "" && c.Area == "" && len(env.Areas) > 0 {
			return fail(placeless())
		}
		return finish()
	}

	c.Outcome, c.Multi = "action", kind == "project"
	if !c.Multi {
		c.DoneActions, c.Followups = nil, nil // noted while it was still a project
	}
	if c.Area, err = pick("area"); err != nil {
		return fail(err)
	}
	actionKey := c.actionKey(env)
	if c.Multi {
		if c.Project, err = pick("project"); err != nil {
			return fail(err)
		}
		if c.Project == "" {
			np := &NewProject{Title: val("title"), Area: c.Area}
			if np.Title == "" {
				return fail(required("title"))
			}
			if np.Parent, err = pick("parent"); err != nil {
				return fail(err)
			}
			if np.Target, err = date(in, "project_target"); err != nil {
				return fail(err)
			}
			if np.Area == "" && np.Parent == "" {
				np.Area = env.DefaultAreaID()
				c.Area = np.Area
			}
			if np.Area == "" && np.Parent == "" && len(env.Areas) > 0 {
				return fail(placeless())
			}
			c.NewProject = np
		}
	} else {
		if c.Project, err = pick("project"); err != nil {
			return fail(err)
		}
		if c.Area == "" && c.Project == "" {
			c.Area = env.DefaultAreaID()
		}
		if c.Area == "" && c.Project == "" && len(env.Areas) > 0 {
			return fail(placeless())
		}
		if t := val("new_project"); t != "" {
			// A project made for this action: the action is its first step.
			// (Not Multi: the capture stays the action.)
			c.Project, c.NewProject = "", &NewProject{Title: t, Area: c.Area}
		}
	}
	if in.Choice == "complete" {
		// The project is finished with what was done in two minutes.
		c.Complete = true
		return finish()
	}
	if c.Action = val(actionKey); c.Action == "" {
		return fail(required(actionKey))
	}
	if in.Choice == "done" {
		// Done in two minutes. A single action is finished with that; a
		// project needs a next action, or it is complete.
		c.DoneActions, c.Action = append(slices.Clone(c.DoneActions), c.Action), ""
		if !c.Multi {
			return finish()
		}
		next := old
		next.Values, next.DoneActions = c.Values, c.DoneActions
		next.Values[actionKey] = ""
		return next, nil, false, nil
	}

	switch who := val("who"); who {
	case "", "me":
	case "person":
		if c.WaitingOn = val("waiting_on"); c.WaitingOn == "" {
			return fail(required("waiting_on"))
		}
	default:
		if who, err = pick("who"); err != nil {
			return fail(err)
		}
		if id, ok := strings.CutPrefix(who, "member:"); ok {
			c.Delegate = id
		} else if name, ok := strings.CutPrefix(who, "link:"); ok {
			c.HandTo, c.WaitingOn = name, name
		} else if name, ok := strings.CutPrefix(who, "agent:"); ok {
			c.WaitingOn = name // it waits for the assistant of that name
		} else if id, ok := strings.CutPrefix(who, "user:"); ok {
			for _, u := range env.Colleagues {
				if u.ID == id {
					c.GiveTo, c.WaitingOn = id, u.Title
				}
			}
		}
	}
	if c.Context, err = pick("context"); err != nil {
		return fail(err)
	}
	if c.Energy, err = oneOf(in, "energy", energies); err != nil {
		return fail(err)
	}
	if c.Time, err = oneOf(in, "time", durations); err != nil {
		return fail(err)
	}
	if c.Defer, err = date(in, "defer_until"); err != nil {
		return fail(err)
	}
	// A time of day: without a date it means today.
	if c.DeferTime = strings.TrimSpace(in.Values["defer_time"]); c.DeferTime != "" {
		if _, err := time.Parse("15:04", c.DeferTime); err != nil || len(c.DeferTime) != 5 {
			return fail(&InputError{"defer_time", "err.time"})
		}
		if c.Defer == "" {
			c.Defer = env.Today
		}
	}
	if c.Target, err = date(in, "target"); err != nil {
		return fail(err)
	}
	if c.Due, err = date(in, "due"); err != nil {
		return fail(err)
	}
	if t := val("followup"); t != "" && c.Multi {
		// A step typed but not added yet is not lost.
		target, err := date(in, "followup_target")
		if err != nil {
			return fail(err)
		}
		c.Followups = append(slices.Clone(c.Followups), Followup{Title: t, Target: target})
	}
	return finish()
}

func quote(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// ops builds the batch for the decided outcome. The capture itself becomes the
// thing it describes, so `original` and its history stay with it: the note,
// the someday action, the new project, or (with no new project) the action.
func (c Clarify) ops(env Env, newID func() string) []core.Op {
	var ops []core.Op
	rev := c.Rev
	if c.Space != "" {
		rev++ // the capture arrives in its new space first, which is one more revision
	}
	// become turns the capture into kind/state and sets its fields.
	become := func(kind, state string, changes []core.FieldChange) {
		ops = append(ops, core.Op{Via: "web", Type: core.OpTransition, Item: c.Item, BaseRev: rev, Changes: []core.FieldChange{
			{Field: "kind", New: quote(kind)}, {Field: "state", New: quote(state)}}})
		rev++
		changes = change(changes, "body", c.OldBody, c.Body)
		changes = change(changes, "restrict", c.OldRestrict, c.Restrict)
		if len(changes) > 0 {
			ops = append(ops, core.Op{Via: "web", Type: core.OpPatch, Item: c.Item, BaseRev: rev, Changes: changes})
			rev++
		}
	}
	create := func(it core.Item) string {
		it.ID = newID()
		it.Source = core.Source{Via: "web"}
		it.DerivedFrom = []string{c.Item}
		it.Restrict = c.Restrict // what comes of the capture is classified like it
		ops = append(ops, core.Op{Via: "web", Type: core.OpCreate, Payload: mustJSON(it)})
		return it.ID
	}
	done := func(id string, baseRev uint64) {
		ops = append(ops, core.Op{Via: "web", Type: core.OpTransition, Item: id, BaseRev: baseRev,
			Changes: []core.FieldChange{{Field: "state", New: quote(core.StDone)}}})
	}
	// title starts the changes of the capture when it becomes an action. In a
	// personal space an action belongs to its user by rule; in a shared space
	// the one who clarified it takes it.
	title := func(t string) []core.FieldChange { return change(nil, "title", c.OldTitle, t) }
	mine := func(ch []core.FieldChange) []core.FieldChange {
		if c.Space != "" {
			ch = change(ch, "owner", "", env.User)
		}
		return ch
	}

	switch c.Outcome {
	case "duplicate":
		// The capture's text and files go into the thread of the item it
		// duplicates. The capture itself is trashed, not lost.
		text := c.Original
		if strings.TrimSpace(text) == "" {
			text = c.OldTitle
		}
		return []core.Op{
			{Via: "web", Type: core.OpComment, Item: c.Duplicate, Payload: mustJSON(core.Comment{Body: text, Attachments: c.Attachments})},
			{Via: "web", Type: core.OpTransition, Item: c.Item, BaseRev: rev,
				Changes: []core.FieldChange{{Field: "state", New: quote(core.StTrashed)}}},
		}
	case "send":
		// Sent by the caller before these ops are applied. Here it is trashed,
		// with a line in its thread that says where it went.
		return []core.Op{
			{Via: "web", Type: core.OpComment, Item: c.Item, Payload: mustJSON(core.Comment{Body: "→ " + c.SendTo})},
			{Via: "web", Type: core.OpTransition, Item: c.Item, BaseRev: rev,
				Changes: []core.FieldChange{{Field: "state", New: quote(core.StTrashed)}}},
		}
	case "trash":
		return []core.Op{{Via: "web", Type: core.OpTransition, Item: c.Item, BaseRev: rev,
			Changes: []core.FieldChange{{Field: "state", New: quote(core.StTrashed)}}}}
	case "someday":
		become(core.KindAction, core.StSomeday, mine(change(title(c.Title), "defer_until", "", c.Defer)))
		return ops
	case "reference":
		project, state := c.Project, core.StUnsorted
		if c.NewProject != nil {
			project = newID()
			ops = append(ops, core.Op{Via: "web", Type: core.OpCreate, Payload: mustJSON(core.Item{
				ID: project, Kind: core.KindProject, Title: c.NewProject.Title, Area: c.NewProject.Area,
				Source: core.Source{Via: "web"}, DerivedFrom: []string{c.Item}, Restrict: c.Restrict})})
		}
		if project != "" || c.Area != "" {
			state = core.StFiled
		}
		ch := change(title(c.Title), "project", "", project)
		ch = change(ch, "area", "", c.Area)
		become(core.KindNote, state, change(ch, "template", "", c.Template))
		return ops
	}

	// Actionable. The action's fields, shared by "the capture becomes the
	// action" and "a new action is created".
	state := core.StNext
	if c.WaitingOn != "" {
		state = core.StWaiting
	}
	project := c.Project
	firstIsCapture := c.NewProject == nil || !c.Multi
	if c.NewProject != nil && !c.Multi {
		// A project of its own for the action, made beside it.
		project = newID()
		ops = append(ops, core.Op{Via: "web", Type: core.OpCreate, Payload: mustJSON(core.Item{
			ID: project, Kind: core.KindProject, Title: c.NewProject.Title, Area: c.NewProject.Area,
			Source: core.Source{Via: "web"}, DerivedFrom: []string{c.Item}, Restrict: c.Restrict})})
	} else if c.NewProject != nil {
		project = c.Item
		ch := change(title(c.NewProject.Title), "parent", "", c.NewProject.Parent)
		ch = change(ch, "area", "", c.NewProject.Area)
		become(core.KindProject, core.StActive, change(ch, "target", "", c.NewProject.Target))
	}
	// Actions done in two minutes, in order. The first may be the capture.
	for _, t := range c.DoneActions {
		if firstIsCapture {
			firstIsCapture = false
			become(core.KindAction, core.StNext, mine(change(change(title(t), "project", "", project), "area", "", c.Area)))
			done(c.Item, rev)
			continue
		}
		done(create(core.Item{Kind: core.KindAction, Title: t, Project: project, Area: c.Area, Owner: env.User}), 1)
	}
	if c.Complete {
		// The project is finished with what was done in two minutes.
		base := rev // the capture, now the new project
		if c.NewProject == nil {
			p, _ := env.project(c.Project)
			base = p.Rev
		}
		return append(ops, core.Op{Via: "web", Type: core.OpTransition, Item: project, BaseRev: base,
			Changes: []core.FieldChange{{Field: "state", New: quote(core.StDone)}}})
	}
	if c.Action == "" {
		return ops // single action, done in two minutes
	}
	owner := env.User
	if c.Delegate != "" {
		owner = c.Delegate
	}
	next := c.Item
	if firstIsCapture {
		ch := change(title(c.Action), "project", "", project)
		ch = change(ch, "area", "", c.Area)
		ch = change(ch, "waiting_on", "", c.WaitingOn)
		ch = change(ch, "context", "", c.Context)
		ch = change(ch, "defer_until", "", c.Defer)
		ch = change(ch, "defer_time", "", c.DeferTime)
		ch = change(ch, "target", "", c.Target)
		ch = change(ch, "due", "", c.Due)
		ch = change(ch, "energy", "", c.Energy)
		ch = change(ch, "time", "", c.Time)
		if c.Space != "" {
			ch = change(ch, "owner", "", owner)
		}
		become(core.KindAction, state, ch)
	} else {
		next = create(core.Item{Kind: core.KindAction, State: state, Title: c.Action, Project: project, Area: c.Area,
			Owner: owner, WaitingOn: c.WaitingOn, Context: c.Context, DeferUntil: c.Defer, DeferTime: c.DeferTime, Target: c.Target,
			Due: c.Due, Energy: c.Energy, Time: c.Time})
	}
	// Follow-ups: planned, each after the previous one (GTD's project planning).
	for _, f := range c.Followups {
		next = create(core.Item{Kind: core.KindAction, State: core.StPlanned, Title: f.Title, Target: f.Target,
			Project: project, Area: c.Area, Owner: env.User, BlockedBy: []string{next}})
	}
	return ops
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
