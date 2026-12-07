package wizard

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
)

var title = []string{"title", "Boat engine: clarify reset semantics"}

// panel is the panel applied as it stands: Clarify's one answer.
func panel(kv ...string) Input { return in("apply", kv...) }

// placed is the env for a test that is not about where things belong: unless
// one of its answers names an area, the space has none, and Clarify then does
// not ask for one (TestClarifyNeedsAPlace is about the rule).
func placed(env Env, answers ...Input) Env {
	for _, a := range answers {
		if a.Values["area"] != "" {
			return env
		}
	}
	env.Areas = nil
	return env
}

func keys(s Step) string {
	var out []string
	for _, f := range s.Fields {
		out = append(out, f.Key)
	}
	return strings.Join(out, " ")
}

func values(opts []Option) string {
	var out []string
	for _, o := range opts {
		out = append(out, o.Value)
	}
	return strings.Join(out, " ")
}

func fieldOf(t *testing.T, s Step, key string) Field {
	t.Helper()
	for _, f := range s.Fields {
		if f.Key == key {
			return f
		}
	}
	t.Fatalf("the panel has no field %q: %s", key, keys(s))
	return Field{}
}

// TestClarifyPaths decides a capture every way Clarify knows (SPEC §5.2).
// Each case lists the answers, which is one for most: the panel, applied.
// The items are what the resulting ops produce when applied by core.Apply.
func TestClarifyPaths(t *testing.T) {
	p1 := []string{"kind", "project", "project", "p1"}
	p2 := []string{"kind", "project", "project", "p2"}
	with := func(base []string, kv ...string) []string { return append(slices.Clone(base), kv...) }
	for _, c := range []struct {
		name    string
		answers []Input
		want    []string
	}{
		{"trash", []Input{in("trash", title...)},
			[]string{`c: capture/trashed "boat engine reset thing"`}},

		{"someday", []Input{panel(with(title, "kind", "someday")...)},
			[]string{`c: action/someday "Boat engine: clarify reset semantics" owner=robin`}},
		{"someday, not before next week", []Input{panel(with(title, "kind", "someday", "defer_until", "2026-11-23")...)},
			[]string{`c: action/someday "Boat engine: clarify reset semantics" owner=robin defer=2026-11-23`}},

		{"reference, unsorted", []Input{panel(with(title, "kind", "reference")...)},
			[]string{`c: note/unsorted "Boat engine: clarify reset semantics"`}},
		// What may leave is asked for every kind; "open" is the open tier.
		{"reference, no AI", []Input{panel(with(title, "kind", "reference", "restrict", "no_ai")...)},
			[]string{`c: note/unsorted "Boat engine: clarify reset semantics" restrict=no_ai`}},
		{"someday, local AI only", []Input{panel(with(title, "kind", "someday", "restrict", "local")...)},
			[]string{`c: action/someday "Boat engine: clarify reset semantics" owner=robin restrict=local`}},
		{"reference, cloud AI allowed", []Input{panel(with(title, "kind", "reference", "restrict", "open")...)},
			[]string{`c: note/unsorted "Boat engine: clarify reset semantics"`}},
		{"reference into a project, edited body", []Input{panel("kind", "reference", "title", "Reset semantics", "body", "the manual says…\n", "project", "p1")},
			[]string{`c: note/filed "Reset semantics" project=p1 body=the manual says…`}},
		{"reference into an area with a template", []Input{panel(with(title, "kind", "reference", "area", "area", "template", "meeting")...)},
			[]string{`c: note/filed "Boat engine: clarify reset semantics" area=area template=meeting`}},
		{"reference into a new project", []Input{panel(with(title, "kind", "reference", "new_project", "Engine docs written", "area", "area")...)},
			[]string{`c: note/filed "Boat engine: clarify reset semantics" project=n1 area=area`, `n1: project/active "Engine docs written" area=area from=c`}},

		{"single action, nothing but its title: action is what Enter means", []Input{panel("title", "Ask Dana about session resets")},
			[]string{`c: action/next "Ask Dana about session resets" owner=robin`}},
		{"single action with every detail", []Input{panel("kind", "action", "title", "Call Lee about the Example API", "area", "area", "who", "me",
			"context", "calls", "defer_until", "2026-11-20", "target", "2026-12-03", "due", "2026-12-19", "energy", "low", "time", "15m")},
			[]string{`c: action/next "Call Lee about the Example API" area=area owner=robin context=calls defer=2026-11-20 target=2026-12-03 due=2026-12-19 energy=low time=15m`}},
		{"single action with a personal context", []Input{panel("title", "Check the mooring", "context", "boat")},
			[]string{`c: action/next "Check the mooring" owner=robin context=boat`}},
		{"agenda context for a person", []Input{panel("title", "Discuss API limits", "context", "agenda:Lee")},
			[]string{`c: action/next "Discuss API limits" owner=robin context=agenda:Lee`}},
		{"someone who is not a user: waiting", []Input{panel("title", "Get the API key", "who", "person", "waiting_on", "Lee", "target", "2026-11-26")},
			[]string{`c: action/waiting "Get the API key" owner=robin waiting_on=Lee target=2026-11-26`}},
		{"a name typed and then me after all: not waiting", []Input{panel("title", "Get the API key", "who", "me", "waiting_on", "Lee")},
			[]string{`c: action/next "Get the API key" owner=robin`}},
		{"an action into a project that is made for it", []Input{panel("title", "Measure the galley", "new_project", "Galley refitted", "context", "boat")},
			[]string{`c: action/next "Measure the galley" project=n1 owner=robin context=boat`, `n1: project/active "Galley refitted" from=c`}},
		{"done in two minutes", []Input{in("done", "title", "Reply to Dana", "context", "calls")},
			[]string{`c: action/done "Reply to Dana" owner=robin`}},

		{"existing project: the capture becomes its next action", []Input{panel(with(p1, "title", "Read the manual section 6", "area", "area")...)},
			[]string{`c: action/next "Read the manual section 6" project=p1 area=area owner=robin`}},
		{"existing project with follow-ups", []Input{
			in("add", with(p2, "title", "Call Lee", "followup", "Write the client", "followup_target", "2026-12-10")...),
			in("add", with(p2, "title", "Call Lee", "followup", "Test against sandbox")...),
			panel(with(p2, "title", "Call Lee", "followup", "Go live")...)},
			[]string{`c: action/next "Call Lee" project=p2 owner=robin`,
				`n1: action/planned "Write the client" project=p2 owner=robin target=2026-12-10 blocked_by=c from=c`,
				`n2: action/planned "Test against sandbox" project=p2 owner=robin blocked_by=n1 from=c`,
				`n3: action/planned "Go live" project=p2 owner=robin blocked_by=n2 from=c`}},
		{"new project: the capture becomes the project", []Input{panel("kind", "project", "project", "", "title", "Engine survives session resets",
			"parent", "p1", "area", "area", "project_target", "2027-01-15", "action", "Ask Dana about reset semantics", "context", "agenda:Lee")},
			[]string{`c: project/active "Engine survives session resets" parent=p1 area=area target=2027-01-15`,
				`n1: action/next "Ask Dana about reset semantics" project=c area=area owner=robin context=agenda:Lee from=c`}},
		{"new project, first action waits for a person, one follow-up", []Input{panel("kind", "project", "title", "Example ports ordered",
			"action", "Get a quote", "who", "person", "waiting_on", "Lee", "followup", "Sign the order")},
			[]string{`c: project/active "Example ports ordered"`,
				`n1: action/waiting "Get a quote" project=c owner=robin waiting_on=Lee from=c`,
				`n2: action/planned "Sign the order" project=c owner=robin blocked_by=n1 from=c`}},
		{"project, first action done in two minutes: the panel stays for the next one", []Input{
			in("done", with(p1, "title", "Reply to Dana")...), panel(with(p1, "title", "Read his answer")...)},
			[]string{`c: action/done "Reply to Dana" project=p1 owner=robin`,
				`n1: action/next "Read his answer" project=p1 owner=robin from=c`}},
		{"existing project complete after a two-minute action", []Input{
			in("done", with(p2, "title", "Send the signed form")...), in("complete", with(p2, "title", "")...)},
			[]string{`c: action/done "Send the signed form" project=p2 owner=robin`, `p2: project/done "Example API integrated"`}},
		{"new project complete after two two-minute actions", []Input{
			in("done", "kind", "project", "title", "Form sent", "action", "Fill in the form"),
			in("done", "kind", "project", "title", "Form sent", "action", "Send it"),
			in("complete", "kind", "project", "title", "Form sent", "action", "")},
			[]string{`c: project/done "Form sent"`, `n1: action/done "Fill in the form" project=c owner=robin from=c`, `n2: action/done "Send it" project=c owner=robin from=c`}},
		{"what was done as a project step is forgotten when it is a single action after all", []Input{
			in("done", with(p1, "title", "Reply to Dana")...), panel("kind", "action", "title", "Read his answer")},
			[]string{`c: action/next "Read his answer" owner=robin`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			env := placed(NewEnv(w.st, "robin", today), c.answers...)
			cl := StartClarify(w.st.Items["c"])
			var ops []core.Op
			done := false
			for i, a := range c.answers {
				if done {
					t.Fatalf("finished before answer %d", i)
				}
				// Every answer is to the same screen: there is no second step.
				step := cl.Step(env)
				if step.Key != StepClarify || step.Type != TypePanel || step.Question == "" || len(step.Fields) == 0 || step.Options[0].Value != "apply" {
					t.Fatalf("before answer %d the panel is malformed: %+v", i, step)
				}
				var err error
				if cl, ops, done, err = cl.Next(env, a, w.newID); err != nil {
					t.Fatalf("answer %d (%s): %v", i, a.Choice, err)
				}
			}
			if !done {
				t.Fatalf("not finished: %+v", cl)
			}
			w.n = 0 // the IDs in ops were n1, n2, …: keep derived op IDs apart
			if err := w.apply(ops); err != nil {
				t.Fatalf("the ops are rejected by core.Apply: %v", err)
			}
			if got := w.describe(); !slices.Equal(got, c.want) {
				t.Errorf("result:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
			}
			if w.st.Items["c"].Original != "boat engine reset thing" {
				t.Error("the original capture text changed (invariant 1)")
			}
		})
	}
}

func TestClarifyRejectsBadAnswers(t *testing.T) {
	done1 := []Input{in("done", "kind", "project", "project", "p1", "title", "Reply to Dana")}
	for _, c := range []struct {
		name  string
		path  []Input // accepted answers before the bad one
		bad   Input
		field string
		key   string
	}{
		{"empty title", nil, panel("title", "  "), "title", "err.required"},
		{"a new project without an outcome", nil, panel("kind", "project", "title", "", "action", "Do it"), "title", "err.required"},
		{"a new project without a next action", nil, panel("kind", "project", "title", "X done"), "action", "err.required"},
		{"an existing project without a next action", nil, panel("kind", "project", "project", "p1", "title", ""), "title", "err.required"},
		{"unknown choice", nil, in("maybe", title...), "choice", "err.choice"},
		{"the old steps are gone", nil, in("continue", title...), "choice", "err.choice"},
		{"no choice", nil, in("", title...), "choice", "err.choice"},
		{"bad someday date", nil, panel(append([]string{"kind", "someday", "defer_until", "next week"}, title...)...), "defer_until", "err.date"},
		{"reference: unknown project", nil, panel(append([]string{"kind", "reference", "project", "nope"}, title...)...), "project", "err.choice"},
		{"reference: finished project", nil, panel(append([]string{"kind", "reference", "project", "pdone"}, title...)...), "project", "err.choice"},
		{"reference: unknown template", nil, panel(append([]string{"kind", "reference", "template", "nope"}, title...)...), "template", "err.choice"},
		{"reference: done in two minutes is not offered", nil, in("done", append([]string{"kind", "reference"}, title...)...), "choice", "err.choice"},
		{"project: unknown project", nil, panel("kind", "project", "project", "nope", "title", "Do it"), "project", "err.choice"},
		{"project: unknown parent", nil, panel("kind", "project", "title", "X done", "action", "Do it", "parent", "nope"), "parent", "err.choice"},
		{"project: bad target", nil, panel("kind", "project", "title", "X done", "action", "Do it", "project_target", "2027-13-01"), "project_target", "err.date"},
		{"action: unknown area", nil, panel("title", "Do it", "area", "p1"), "area", "err.choice"},
		{"complete is not offered before something is done", nil, in("complete", "kind", "project", "project", "p1", "title", "Do it"), "choice", "err.choice"},
		{"complete is not offered for a single action", done1, in("complete", "kind", "action", "title", "Do it"), "choice", "err.choice"},
		{"another step is not offered for a single action", nil, in("add", "title", "Do it", "followup", "Then that"), "choice", "err.choice"},
		{"another step without a title", nil, in("add", "kind", "project", "project", "p1", "title", "Do it"), "followup", "err.required"},
		{"another step with a bad target", nil, in("add", "kind", "project", "project", "p1", "title", "Do it", "followup", "Then", "followup_target", "soon"), "followup_target", "err.date"},
		{"done in two minutes without an action", nil, in("done", "title", ""), "title", "err.required"},
		{"someone else without a name", nil, panel("title", "Do it", "who", "person"), "waiting_on", "err.required"},
		{"a member who is not one", nil, panel("title", "Do it", "who", "member:ghost"), "who", "err.choice"},
		{"a link that does not exist", nil, panel("title", "Do it", "who", "link:elsewhere"), "who", "err.choice"},
		{"context not allowed in this space", nil, panel("title", "Do it", "context", "agenda:nobody"), "context", "err.choice"},
		{"a restriction that is none", nil, panel("title", "Do it", "restrict", "secret"), "restrict", "err.choice"},
		{"bad energy", nil, panel("title", "Do it", "energy", "huge"), "energy", "err.choice"},
		{"bad time", nil, panel("title", "Do it", "time", "3h"), "time", "err.choice"},
		{"bad due date", nil, panel("title", "Do it", "due", "soon"), "due", "err.date"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			env := placed(NewEnv(w.st, "robin", today), append(slices.Clone(c.path), c.bad)...)
			cl := StartClarify(w.st.Items["c"])
			for _, a := range c.path {
				var err error
				if cl, _, _, err = cl.Next(env, a, w.newID); err != nil {
					t.Fatal(err)
				}
			}
			next, ops, done, err := cl.Next(env, c.bad, w.newID)
			var ie *InputError
			if !errors.As(err, &ie) || ie.Field != c.field || ie.Key != c.key || !errors.Is(err, core.ErrInvalid) {
				t.Fatalf("err = %v, want %s on %s", err, c.key, c.field)
			}
			if done || ops != nil || !reflect.DeepEqual(next, cl) {
				t.Fatalf("a rejected answer changed the wizard: done %v, %+v", done, next)
			}
		})
	}
}

// TestClarifyPanel: which fields and buttons the one screen has follows from
// the answers so far, and from nothing else.
func TestClarifyPanel(t *testing.T) {
	w := newWorld(t)
	env := NewEnv(w.st, "robin", today)
	start := StartClarify(w.st.Items["c"])
	const action = "area who context time energy defer_until defer_time target due"
	for _, c := range []struct {
		name          string
		values        []string
		fields        string
		options       string
		titleLabel    string
		live          string // the fields other fields depend on
		titleRequired bool
	}{
		{"as it opens: an action", nil, "kind title body project new_project " + action + " restrict", "apply done trash", "field.single_action", "kind who", true},
		{"someday", []string{"kind", "someday"}, "kind title body defer_until restrict", "apply trash", "field.title", "kind", true},
		{"reference", []string{"kind", "reference"}, "kind title body project new_project area template restrict", "apply trash", "field.title", "kind", true},
		{"a new project", []string{"kind", "project"}, "kind project title action body parent project_target " + action + " restrict followup followup_target",
			"apply done add trash", "field.outcome", "kind project who", true},
		{"an existing project", []string{"kind", "project", "project", "p1"}, "kind project title body " + action + " restrict followup followup_target",
			"apply done add trash", "field.action", "kind project who", true},
		{"a project that is not one: a new project", []string{"kind", "project", "project", "pdone"},
			"kind project title action body parent project_target " + action + " restrict followup followup_target", "apply done add trash", "field.outcome", "kind project who", true},
		{"waiting for someone", []string{"who", "person"}, "kind title body project new_project area who waiting_on context time energy defer_until defer_time target due restrict",
			"apply done trash", "field.single_action", "kind who", true},
		{"a kind that is not one: an action", []string{"kind", "wish"}, "kind title body project new_project " + action + " restrict", "apply done trash", "field.single_action", "kind who", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			cl, ops, done, err := start.Next(env, in(ChoiceChange, append([]string{"title", "typed so far"}, c.values...)...), w.newID)
			if err != nil || done || ops != nil {
				t.Fatalf("a change decides nothing: done %v, ops %v, %v", done, ops, err)
			}
			s := cl.Step(env)
			if got := keys(s); got != c.fields {
				t.Errorf("fields:\n  %s\nwant:\n  %s", got, c.fields)
			}
			if got := values(s.Options); got != c.options {
				t.Errorf("options: %s, want %s", got, c.options)
			}
			f := fieldOf(t, s, "title")
			if f.Label != c.titleLabel || f.Value != "typed so far" || f.Required != c.titleRequired {
				t.Errorf("title field: %+v", f)
			}
			var live []string
			for _, f := range s.Fields {
				if f.Live {
					live = append(live, f.Key)
				}
			}
			if got := strings.Join(live, " "); got != c.live {
				t.Errorf("live fields: %s, want %s", got, c.live)
			}
			if s.Type != TypePanel || s.Data["original"] != "boat engine reset thing" || s.Subject != "boat engine reset thing" {
				t.Errorf("the capture is not beside the panel: %+v", s)
			}
		})
	}

	s := start.Step(env)
	if f := fieldOf(t, s, "title"); f.Value != "boat engine reset thing" {
		t.Errorf("the title starts as %q", f.Value)
	}
	if f := fieldOf(t, s, "kind"); f.Value != "action" || values(f.Options) != "action project reference someday" || f.Type != "chips" {
		t.Errorf("kind: %+v", f)
	}
	if f := fieldOf(t, s, "who"); f.Value != "me" || values(f.Options) != "me person" {
		t.Errorf("who: %+v", f)
	}
	if got, want := values(fieldOf(t, s, "context").Options), "errands calls computer home office anywhere boat agenda:Lee"; got != want {
		t.Errorf("contexts = %s", got)
	}
	// Today is Thursday 2026-11-19: next week starts Monday the 23rd.
	var presets []string
	for _, o := range fieldOf(t, s, "defer_until").Options {
		presets = append(presets, o.Label+"="+o.Value)
	}
	if want := []string{"date.tomorrow=2026-11-20", "date.next_week=2026-11-23", "date.two_weeks=2026-12-03", "date.one_month=2026-12-19"}; !slices.Equal(presets, want) {
		t.Errorf("date presets = %v", presets)
	}
	// On a Monday, "next week" is the following Monday.
	if got := DatePresets("2026-11-23")[1].Value; got != "2026-11-30" {
		t.Errorf("next week from a Monday = %s", got)
	}

	change := func(cl Clarify, kv ...string) Clarify {
		t.Helper()
		next, _, _, err := cl.Next(env, in(ChoiceChange, kv...), w.newID)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	// Open projects only, the one last worked on first, led by "new project".
	cl := change(start, "kind", "project")
	var projects []string
	for _, o := range fieldOf(t, cl.Step(env), "project").Options {
		projects = append(projects, o.Value+"="+o.Text+o.Label)
	}
	if want := []string{"=option.new_project", "p2=Example API integrated", "p1=Boat engine handles resets"}; !slices.Equal(projects, want) {
		t.Errorf("project options = %v", projects)
	}
	// Adding to a project preselects its area. The user's own choice stays
	// while the project stays, and a new project brings its own again.
	cl = change(cl, "kind", "project", "project", "p1")
	if f := fieldOf(t, cl.Step(env), "area"); f.Value != "area" {
		t.Errorf("area after choosing p1: %q", f.Value)
	}
	cl = change(cl, "kind", "project", "project", "p1", "area", "", "who", "person")
	if f := fieldOf(t, cl.Step(env), "area"); f.Value != "" {
		t.Errorf("the user's own area did not stay: %q", f.Value)
	}
	if people, _ := cl.Step(env).Data["people"].([]string); !slices.Equal(people, []string{"Lee"}) {
		t.Errorf("people to wait for: %v", cl.Step(env).Data["people"])
	}
	// What is not a choice is not shown as one.
	s = change(start, "kind", "reference", "project", "nope", "area", "p1", "template", "x").Step(env)
	for _, k := range []string{"project", "area", "template"} {
		if f := fieldOf(t, s, k); f.Value != "" {
			t.Errorf("%s shows %q", k, f.Value)
		}
	}
	if f := fieldOf(t, change(start, "context", "agenda:nobody", "energy", "huge", "who", "member:ghost").Step(env), "context"); f.Value != "" {
		t.Errorf("context shows %q", f.Value)
	}

	// Done in two minutes, in a project: the panel stays, lists what is done,
	// asks for the next action and offers "complete".
	cl, ops, done, err := start.Next(env, in("done", "kind", "project", "project", "p1", "title", "Reply to Dana", "context", "calls"), w.newID)
	if err != nil || done || ops != nil {
		t.Fatalf("done in a project: done %v, ops %v, %v", done, ops, err)
	}
	s = cl.Step(env)
	if d, _ := s.Data["done"].([]string); !slices.Equal(d, []string{"Reply to Dana"}) || s.Question != "clarify.action_next" ||
		values(s.Options) != "apply done complete add trash" || fieldOf(t, s, "title").Value != "" || fieldOf(t, s, "context").Value != "calls" {
		t.Errorf("after a two-minute action: %+v", s)
	}
	// Another step: the panel stays, lists it, and the field is free again.
	cl, ops, done, err = start.Next(env, in("add", "kind", "project", "project", "p1", "title", "Call Lee", "followup", "Write the client", "followup_target", "2026-12-10"), w.newID)
	if err != nil || done || ops != nil {
		t.Fatalf("another step: done %v, ops %v, %v", done, ops, err)
	}
	s = cl.Step(env)
	if after, _ := s.Data["after"].([]string); !slices.Equal(after, []string{"Write the client"}) ||
		fieldOf(t, s, "followup").Value != "" || fieldOf(t, s, "followup_target").Value != "" || fieldOf(t, s, "title").Value != "Call Lee" {
		t.Errorf("after another step: %+v", s)
	}
	if len(start.Followups) != 0 || len(start.DoneActions) != 0 || start.Values["kind"] != "" {
		t.Errorf("an answer changed the wizard it was given to: %+v", start)
	}
}

func TestClarifyWithSimilarItems(t *testing.T) {
	w := newWorld(t)
	env := NewEnv(w.st, "robin", today)
	env.Similar = []Similar{
		{ID: "p1", Space: "robin", Title: "Boat engine handles resets", Kind: core.KindProject, State: core.StActive, Score: 0.95, Duplicate: true},
		{ID: "far", Space: "net", Title: "In another space", Kind: core.KindNote, Score: 0.7},
	}
	env.SuggestProjects = []string{"p2", "gone", "p1"}
	cl := StartClarify(w.st.Items["c"])
	s := cl.Step(env)
	// Both similar items are shown; only the one in this space can take the capture.
	if sim, _ := s.Data["similar"].([]Similar); len(sim) != 2 {
		t.Fatalf("similar = %+v", s.Data["similar"])
	}
	if got := values(s.Options); got != "apply done trash dup:p1" {
		t.Fatalf("options = %v", got)
	}
	if _, _, _, err := cl.Next(env, in("dup:far"), w.newID); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("duplicate of an item in another space: %v", err)
	}
	// The capture's own space counts, not the one the panel is looking at.
	other := env
	other.Space = &core.Space{ID: "net", Kind: core.SpaceShared}
	other.Spaces = []Ref{{ID: "robin"}, {ID: "net", Title: "NET"}}
	if got := values(cl.Step(other).Options); got != "apply done trash dup:p1" {
		t.Errorf("options while the panel shows another space = %v", got)
	}
	_, ops, done, err := cl.Next(env, in("dup:p1"), w.newID)
	if err != nil || !done || len(ops) != 2 || ops[0].Type != core.OpComment || ops[0].Item != "p1" {
		t.Fatalf("duplicate: done %v, err %v, ops %+v", done, err, ops)
	}
	var cm core.Comment
	json.Unmarshal(ops[0].Payload, &cm)
	if cm.Body != "boat engine reset thing" {
		t.Errorf("the comment should carry the capture's text: %q", cm.Body)
	}
	if err := w.apply(ops); err != nil {
		t.Fatal(err)
	}
	if got := w.st.Items["c"]; got.State != core.StTrashed || got.Kind != core.KindCapture || got.Original != "boat engine reset thing" {
		t.Errorf("capture after duplicate: %+v", got)
	}

	// Suggested projects are offered on the project fields, in order, and only
	// those that are real choices. Nothing is preselected by a suggestion.
	w2 := newWorld(t)
	env2 := NewEnv(w2.st, "robin", today)
	env2.SuggestProjects = env.SuggestProjects
	for _, kind := range []string{"reference", "project"} {
		cl, _, _, _ = StartClarify(w2.st.Items["c"]).Next(env2, in(ChoiceChange, "kind", kind), w2.newID)
		f := fieldOf(t, cl.Step(env2), "project")
		if len(f.Suggest) != 2 || f.Suggest[0].Value != "p2" || f.Suggest[1].Value != "p1" || f.Value != "" {
			t.Errorf("%s: suggestions = %+v, value %q", kind, f.Suggest, f.Value)
		}
	}
	// Without an index the wizard is unchanged.
	if s := StartClarify(w2.st.Items["c"]).Step(NewEnv(w2.st, "robin", today)); len(s.Options) != 3 || s.Data["similar"] != nil {
		t.Errorf("step without similarity: %+v", s)
	}
}

// TestClarifySpace: with a shared space to choose, the panel also asks where
// the capture belongs, preset to "stays" (SPEC §5.2 step 2).
func TestClarifySpace(t *testing.T) {
	w := newWorld(t)
	env := placed(NewEnv(w.st, "robin", today))
	if s := StartClarify(w.st.Items["c"]).Step(env); strings.Contains(keys(s), "space") {
		t.Fatalf("without shared spaces the panel asks for one: %s", keys(s))
	}
	env.Spaces = []Ref{{ID: "robin"}, {ID: "net", Title: "NET · Robin, Dana"}}
	s := StartClarify(w.st.Items["c"]).Step(env)
	f := fieldOf(t, s, "space")
	if f.Type != "chips" || f.Value != "robin" || len(f.Options) != 2 || !f.Live ||
		f.Options[0].Label != "clarify.opt.personal" || f.Options[1].Text != "NET · Robin, Dana" || f.Hint != "" {
		t.Fatalf("space field: %+v", f)
	}
	// The space picked at capture is selected, until the user picks another.
	hinted := env
	hinted.SpaceHint = "net"
	if f := fieldOf(t, StartClarify(w.st.Items["c"]).Step(hinted), "space"); f.Value != "net" {
		t.Errorf("with a hint the panel opens with %q", f.Value)
	}
	if cl, _, _, _ := StartClarify(w.st.Items["c"]).Next(hinted, in(ChoiceChange, "space", "robin"), w.newID); fieldOf(t, cl.Step(hinted), "space").Value != "robin" {
		t.Error("the user's choice does not win over the hint")
	}
	hinted.SpaceHint = "gone"
	if f := fieldOf(t, StartClarify(w.st.Items["c"]).Step(hinted), "space"); f.Value != "robin" {
		t.Errorf("with a hint that is no choice the panel opens with %q", f.Value)
	}
	// A collection of documents is a place for a note and for nothing else.
	docs := env
	docs.Spaces = []Ref{{ID: "robin"}, {ID: "handbook", Title: "Handbook", Notes: true}}
	if s := StartClarify(w.st.Items["c"]).Step(docs); strings.Contains(keys(s), "space") {
		t.Errorf("an action is offered the collection of documents: %s", keys(s))
	}
	if cl, _, _, _ := StartClarify(w.st.Items["c"]).Next(docs, in(ChoiceChange, "kind", "reference"), w.newID); len(fieldOf(t, cl.Step(docs), "space").Options) != 2 {
		t.Errorf("a note is not offered the collection of documents: %s", keys(cl.Step(docs)))
	}
	withFile := *w.st.Items["c"]
	withFile.Attachments = []core.Attachment{{Name: "plan.pdf"}}
	if f := fieldOf(t, StartClarify(&withFile).Step(env), "space"); f.Hint != "hint.space_attachments" {
		t.Errorf("a capture with a file moves without a word: %+v", f)
	}

	apply := func(kind, space string) (Clarify, []core.Op, error) {
		cl, ops, done, err := StartClarify(w.st.Items["c"]).Next(env, panel(append([]string{"kind", kind, "space", space, "action", "Do it"}, title...)...), w.newID)
		if err == nil && !done {
			t.Fatalf("%s into %q: not finished", kind, space)
		}
		return cl, ops, err
	}
	if _, _, err := apply("action", "elsewhere"); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a space that is not offered: %v", err)
	}
	// Every outcome stays or moves with the same one answer.
	for _, kind := range []string{"action", "project", "reference", "someday"} {
		for space, want := range map[string]string{"robin": "", "": "", "net": "net"} {
			if cl, _, err := apply(kind, space); err != nil || cl.Space != want {
				t.Errorf("%s with space %q: space %q, %v", kind, space, cl.Space, err)
			}
		}
	}
	// Trash does not move anything.
	if cl, ops, done, err := StartClarify(w.st.Items["c"]).Next(env, in("trash", "space", "net"), w.newID); err != nil || !done || len(ops) != 1 || cl.Space != "" {
		t.Errorf("trash with a space chosen: space %q, %v %v", cl.Space, done, err)
	}
	// Moving: the ops are based on the revision after the arrival, and the
	// action gets the one who clarified it as its owner.
	_, stay, _ := apply("action", "robin")
	_, move, _ := apply("action", "net")
	rev := w.st.Items["c"].Rev
	if stay[0].BaseRev != rev || move[0].BaseRev != rev+1 {
		t.Errorf("base revisions: staying %d, moving %d, capture at %d", stay[0].BaseRev, move[0].BaseRev, rev)
	}
	owner := func(ops []core.Op) bool {
		for _, op := range ops {
			for _, c := range op.Changes {
				if c.Field == "owner" && string(c.New) == `"robin"` {
					return true
				}
			}
		}
		return false
	}
	if owner(stay) || !owner(move) {
		t.Errorf("owner set: staying %v (want false), moving %v (want true)", owner(stay), owner(move))
	}
	// In a shared space the action can go to a member.
	env.Members = []Ref{{ID: "dana", Title: "Dana"}}
	if got := values(fieldOf(t, StartClarify(w.st.Items["c"]).Step(env), "who").Options); got != "me member:dana person" {
		t.Errorf("who, with a member: %s", got)
	}
	cl, ops, _, err := StartClarify(w.st.Items["c"]).Next(env, panel("title", "Do it", "space", "net", "who", "member:dana"), w.newID)
	if err != nil || cl.Delegate != "dana" || !strings.Contains(string(mustJSON(ops)), `"field":"owner","new":"dana"`) {
		t.Errorf("delegated: %q, %v, %s", cl.Delegate, err, mustJSON(ops))
	}
}

// TestClarifySend: with a linked server, the panel offers to send the
// capture there. It is then trashed here, with a line that says where it went.
func TestClarifySend(t *testing.T) {
	w := newWorld(t)
	env := NewEnv(w.st, "robin", today)
	if s := StartClarify(w.st.Items["c"]).Step(env); values(s.Options) != "apply done trash" {
		t.Fatalf("without links: %s", values(s.Options))
	}
	env.Links = []string{"work"}
	s := StartClarify(w.st.Items["c"]).Step(env)
	if last := s.Options[len(s.Options)-1]; last.Value != "send:work" || last.Label != "clarify.opt.send" || last.Text != "work" {
		t.Fatalf("options: %+v", s.Options)
	}
	cl, ops, done, err := StartClarify(w.st.Items["c"]).Next(env, in("send:work", "title", ""), w.newID)
	if err != nil || !done || cl.SendTo != "work" || cl.Outcome != "send" {
		t.Fatalf("send: %+v done %v err %v", cl, done, err)
	}
	if len(ops) != 2 || ops[0].Type != core.OpComment || ops[1].Type != core.OpTransition || !strings.Contains(string(ops[1].Changes[0].New), core.StTrashed) {
		t.Errorf("ops: %+v", ops)
	}
	if err := w.apply(ops); err != nil {
		t.Fatal(err)
	}
	if it := w.st.Items["c"]; it.State != core.StTrashed || it.Original != "boat engine reset thing" {
		t.Errorf("the capture here: %s, original %q", it.State, it.Original)
	}
	if _, _, _, err := StartClarify(w.st.Items["c"]).Next(env, in("send:elsewhere", title...), w.newID); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a link that does not exist: %v", err)
	}
}

// TestClarifyLater: with other captures waiting, the panel offers to put
// this one back. That decides nothing and changes nothing. It is the only
// way past a capture.
func TestClarifyLater(t *testing.T) {
	w := newWorld(t)
	env := NewEnv(w.st, "robin", today)
	if _, _, _, err := StartClarify(w.st.Items["c"]).Next(env, in("later"), w.newID); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("later with nothing waiting behind: %v", err)
	}
	if _, _, _, err := StartClarify(w.st.Items["c"]).Next(env, in("skip"), w.newID); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("skip: %v", err)
	}
	env.Later = true
	s := StartClarify(w.st.Items["c"]).Step(env)
	if values(s.Options) != "apply done later trash" || s.Options[2].Label != "clarify.opt.later" {
		t.Fatalf("options: %+v", s.Options)
	}
	cl, ops, done, err := StartClarify(w.st.Items["c"]).Next(env, in("later", "title", ""), w.newID)
	if err != nil || !done || len(ops) != 0 || cl.Outcome != "later" {
		t.Errorf("later: outcome %q, %d ops, done %v, %v", cl.Outcome, len(ops), done, err)
	}
}

// TestClarifyHandOver: with a linked server, "Who" offers the person there.
// The action then waits for that link, and the wizard says which link it is
// handed to; the capture is not sent away.
func TestClarifyHandOver(t *testing.T) {
	w := newWorld(t)
	env := placed(NewEnv(w.st, "robin", today))
	who := func() []string {
		var offered []string
		for _, o := range fieldOf(t, StartClarify(w.st.Items["c"]).Step(env), "who").Options {
			offered = append(offered, o.Value+"/"+o.Label+"/"+o.Text)
		}
		return offered
	}
	if got := who(); len(got) != 2 {
		t.Fatalf("without links: %q", got)
	}
	env.Links = []string{"work", "club"}
	if want := []string{"me/clarify.opt.me/", "link:work/clarify.opt.hand_over/work", "link:club/clarify.opt.hand_over/club", "person/clarify.opt.person/"}; !slices.Equal(who(), want) {
		t.Fatalf("Who offers %q, want %q", who(), want)
	}
	// Choosing a link and then "me" after all forgets the link.
	back, _, _, err := StartClarify(w.st.Items["c"]).Next(env, in(ChoiceChange, "title", "Renew the lease", "who", "link:work"), w.newID)
	if err != nil {
		t.Fatal(err)
	}
	if cl, _, done, err := back.Next(env, panel("title", "Renew the lease", "who", "me"), w.newID); err != nil || !done || cl.HandTo != "" || cl.WaitingOn != "" {
		t.Errorf("after changing to me: hand_to %q waiting_on %q, %v", cl.HandTo, cl.WaitingOn, err)
	}
	cl, ops, done, err := StartClarify(w.st.Items["c"]).Next(env, panel("title", "Renew the lease", "who", "link:club", "target", "2026-12-01"), w.newID)
	if err != nil || !done {
		t.Fatalf("handing over: done %v, %v", done, err)
	}
	if cl.HandTo != "club" || cl.SendTo != "" {
		t.Errorf("hand_to %q send_to %q", cl.HandTo, cl.SendTo)
	}
	if err := w.apply(ops); err != nil {
		t.Fatal(err)
	}
	if got, want := w.describe(), []string{`c: action/waiting "Renew the lease" owner=robin waiting_on=club target=2026-12-01`}; !slices.Equal(got, want) {
		t.Errorf("items:\n got %q\nwant %q", got, want)
	}
}

// TestClarifyProposed: what a model proposed is offered at the field and
// chooses nothing; a value the field does not have is not offered.
func TestClarifyProposed(t *testing.T) {
	env := Env{Space: &core.Space{ID: "robin"}, Contexts: []string{"calls", "home"}, Today: "2026-11-23",
		Proposed: map[string]string{"kind": "reference", "action": "Call the plumber", "outcome": "Bathroom is renovated", "context": "calls", "time": "9h", "energy": "low", "due": "2026-12-01"}}
	c := StartClarify(&core.Item{ID: "01A", Title: "plumber?? call", Original: "plumber?? call"})
	s := c.Step(env)
	got := map[string]string{}
	for _, f := range s.Fields {
		for _, o := range f.Suggest {
			got[f.Key] += o.Value + ";"
		}
		if f.Key == "kind" && f.Value != "action" || f.Key == "title" && f.Value != "plumber?? call" || f.Key == "context" && f.Value != "" {
			t.Errorf("a proposal chose: %s = %q", f.Key, f.Value)
		}
	}
	want := map[string]string{"kind": "reference;", "title": "Call the plumber;", "context": "calls;", "energy": "low;", "due": "2026-12-01;"}
	if !maps.Equal(got, want) {
		t.Errorf("offered %v, want %v", got, want)
	}
	if s.Data["ai"] != nil {
		t.Error("the panel offers AI without a backend")
	}
	// Once chosen, it is no longer offered.
	c.Values["context"] = "calls"
	for _, f := range c.Step(env).Fields {
		if f.Key == "context" && len(f.Suggest) != 0 {
			t.Errorf("still offered: %v", f.Suggest)
		}
	}
	env.AI = true
	if c.Step(env).Data["ai"] != true {
		t.Error("the panel does not offer AI")
	}
}

// TestClarifyTake: "take all" fills the panel from the proposals, and puts
// the next step and the outcome where the chosen kind has them.
func TestClarifyTake(t *testing.T) {
	env := Env{Space: &core.Space{ID: "robin"}, Contexts: []string{"calls", "home"}, Today: "2026-11-23",
		Proposed: map[string]string{"kind": "project", "action": "Ask Kim which dates work", "outcome": "Rooms for the holidays are booked", "context": "calls", "time": "15m"}}
	c := StartClarify(&core.Item{ID: "01A", Title: "organise rooms for the holidays", Original: "organise rooms for the holidays"})
	// As it opens, an action: the proposed step is offered at the title.
	for _, f := range c.Step(env).Fields {
		if f.Key == "title" && (len(f.Suggest) != 1 || f.Suggest[0].Value != "Ask Kim which dates work") {
			t.Errorf("at an action's title: %v", f.Suggest)
		}
	}
	if c.Step(env).Data["proposed"] != true {
		t.Error("the panel does not say that there is something to take")
	}
	c.Values = c.Take(env, map[string]string{"title": "organise rooms for the holidays", "energy": "high"})
	got := map[string]string{}
	s := c.Step(env)
	for _, f := range s.Fields {
		got[f.Key] = f.Value
	}
	for k, want := range map[string]string{"kind": "project", "title": "Rooms for the holidays are booked", "action": "Ask Kim which dates work", "context": "calls", "time": "15m", "energy": "high"} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	if s.Data["proposed"] != nil {
		t.Error("everything is taken, and the panel still offers it")
	}
	// Proposed as a single action, it all lands on the action.
	env.Proposed = map[string]string{"kind": "action", "action": "Call the plumber", "energy": "low"}
	c = StartClarify(&core.Item{ID: "01B", Title: "plumber"})
	v := c.Take(env, map[string]string{"title": "plumber"})
	if v["title"] != "Call the plumber" || v["energy"] != "low" || v["kind"] != "action" || v["action"] != "" {
		t.Errorf("a single action: %v", v)
	}
}

// TestClarifyNeedsAPlace: where the space has areas, nothing is saved that
// belongs nowhere. An action needs an area; a note a project or an area; a
// new project an area or a project above it; a step for an existing project
// has its place already. Someday items and the trash are not asked.
func TestClarifyNeedsAPlace(t *testing.T) {
	for _, c := range []struct {
		name string
		in   Input
		ok   bool
	}{
		{"an action nowhere", panel("title", "Call Kim"), false},
		{"an action in an area", panel("title", "Call Kim", "area", "area"), true},
		{"done in two minutes, nowhere", in("done", "title", "Call Kim"), false},
		{"a note nowhere", panel("kind", "reference", "title", "Reset semantics"), false},
		{"a note in an area", panel("kind", "reference", "title", "Reset semantics", "area", "area"), true},
		{"a note in a project", panel("kind", "reference", "title", "Reset semantics", "project", "p1"), true},
		{"a new project nowhere", panel("kind", "project", "title", "Engine rebuilt", "action", "Order parts"), false},
		{"a new project in an area", panel("kind", "project", "title", "Engine rebuilt", "action", "Order parts", "area", "area"), true},
		{"a new project under a project", panel("kind", "project", "title", "Engine rebuilt", "action", "Order parts", "parent", "p1"), true},
		{"a step for an existing project", panel("kind", "project", "project", "p1", "title", "Order parts"), true},
		{"someday", panel("kind", "someday", "title", "Learn to juggle"), true},
	} {
		w := newWorld(t)
		env := NewEnv(w.st, "robin", today)
		if len(env.Areas) == 0 {
			t.Fatal("the test world has no area")
		}
		_, _, done, err := StartClarify(w.st.Items["c"]).Next(env, c.in, w.newID)
		var ie *InputError
		switch {
		case c.ok && (err != nil || !done):
			t.Errorf("%s: %v", c.name, err)
		case !c.ok && (!errors.As(err, &ie) || ie.Field != "area" || ie.Key != "err.placeless"):
			t.Errorf("%s: saved, or refused for another reason: %v", c.name, err)
		}
	}
	// The area and the context are among what the panel asks, not folded away.
	w := newWorld(t)
	for _, f := range StartClarify(w.st.Items["c"]).Step(NewEnv(w.st, "robin", today)).Fields {
		if (f.Key == "area" || f.Key == "context") && f.More {
			t.Errorf("%s is under More", f.Key)
		}
	}
}

// TestClarifyDefaultArea: with a default area, what is given no place goes
// there, and the panel says so; a project or another area chosen stays as
// chosen; a default that is no area of the space counts for nothing.
func TestClarifyDefaultArea(t *testing.T) {
	for _, c := range []struct {
		name          string
		in            Input
		area, project string // of what was made
	}{
		{"an action nowhere", panel("title", "Call Kim"), "area", ""},
		{"a note nowhere", panel("kind", "reference", "title", "Reset semantics"), "area", ""},
		{"a step of a project", panel("title", "Call Kim", "project", "p1"), "", "p1"},
		{"a note in a project", panel("kind", "reference", "title", "Reset semantics", "project", "p1"), "", "p1"},
	} {
		w := newWorld(t)
		env := NewEnv(w.st, "robin", today)
		env.DefaultArea = "area"
		_, ops, done, err := StartClarify(w.st.Items["c"]).Next(env, c.in, w.newID)
		if err != nil || !done {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		w.apply(ops)
		got := w.st.Items["c"]
		if got.Area != c.area || got.Project != c.project {
			t.Errorf("%s: area %q project %q", c.name, got.Area, got.Project)
		}
	}
	w := newWorld(t)
	env := NewEnv(w.st, "robin", today)
	env.DefaultArea = "area"
	// A new project nowhere is put into the default area.
	_, ops, done, err := StartClarify(w.st.Items["c"]).Next(env, panel("kind", "project", "title", "Engine rebuilt", "action", "Order parts"), w.newID)
	if err != nil || !done {
		t.Fatalf("a new project: %v", err)
	}
	w.apply(ops)
	found := false
	for _, it := range w.st.Items {
		if it.Kind == core.KindProject && it.Title == "Engine rebuilt" {
			found = it.Area == "area"
		}
	}
	if !found {
		t.Error("the new project is not in the default area")
	}
	for _, f := range StartClarify(w.st.Items["c"]).Step(env).Fields {
		if f.Key == "area" && (f.Options[0].Value != "" || f.Options[0].Label != "option.default_area" || f.Options[0].Text == "") {
			t.Errorf("the panel does not name the default: %+v", f.Options[0])
		}
	}
	env.DefaultArea = "gone"
	if _, _, _, err := StartClarify(w.st.Items["c"]).Next(env, panel("title", "Call Kim"), w.newID); err == nil {
		t.Error("a default that is no area was taken")
	}
}

// TestClarifyIntoProject: a single action can be made a step of an existing
// project on the action panel itself. The project is then its place: no
// area is asked for.
func TestClarifyIntoProject(t *testing.T) {
	w := newWorld(t)
	env := NewEnv(w.st, "robin", today)
	cl := StartClarify(w.st.Items["c"])
	offered := false
	for _, f := range cl.Step(env).Fields {
		offered = offered || f.Key == "project" && !f.More
	}
	if !offered {
		t.Fatal("the action panel does not offer the project")
	}
	_, ops, done, err := cl.Next(env, panel("title", "Order parts", "project", "p1"), w.newID)
	if err != nil || !done {
		t.Fatalf("an action into a project, without an area: %v", err)
	}
	if err := w.apply(ops); err != nil {
		t.Fatalf("Apply refuses the ops: %v", err)
	}
	if it := w.st.Items["c"]; it.Kind != core.KindAction || it.Project != "p1" || it.Area != "" || it.State != core.StNext {
		t.Errorf("the action: %s in %q area %q, %s", it.Kind, it.Project, it.Area, it.State)
	}
	if _, _, _, err := StartClarify(w.st.Items["c"]).Next(env, panel("title", "x", "project", "no-such-project"), w.newID); err == nil {
		t.Error("a project that does not exist is accepted")
	}
}

// TestRecentProjectsFirst: the list of projects to choose from begins with
// the ones last worked on, the latest first; the others follow by title.
func TestRecentProjectsFirst(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }
	items := map[string]*core.Item{}
	add := func(it core.Item) { it.Space = "s"; items[it.ID] = &it }
	for i, title := range []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot", "Golf"} {
		add(core.Item{ID: "p" + title[:1], Kind: core.KindProject, State: core.StActive, Title: title, Updated: day(1 + i%2)})
	}
	// Golf was touched through an action in it, Charlie through one that also counts for it.
	add(core.Item{ID: "a1", Kind: core.KindAction, State: core.StNext, Project: "pG", Updated: day(20)})
	add(core.Item{ID: "a2", Kind: core.KindAction, State: core.StNext, Project: "pA", AlsoFor: []string{"pC"}, Updated: day(10)})
	add(core.Item{ID: "pZ", Kind: core.KindProject, State: core.StDone, Title: "Zulu", Updated: day(25)})
	env := NewEnv(&core.State{Space: &core.Space{ID: "s"}, Items: items}, "robin", "2026-12-26")
	var got []string
	for _, p := range env.Projects {
		got = append(got, p.Title)
	}
	// Golf (20th), Alpha and Charlie (10th, by title), then two of the 2nd by title; the rest by title.
	want := []string{"Golf", "Alpha", "Charlie", "Bravo", "Delta", "Echo", "Foxtrot"}
	if !slices.Equal(got, want) {
		t.Errorf("projects: %v, want %v", got, want)
	}
}

// TestWhoProposesContext: naming who does it proposes the context that went
// with them so far, and leaves a context the user chose alone.
func TestWhoProposesContext(t *testing.T) {
	w := newWorld(t)
	w.st.PersonalContexts = []string{"boat", "Claude"}
	past := func(id, waiting, context string, day int) {
		w.st.Items[id] = &core.Item{ID: id, Space: "robin", Kind: core.KindAction, State: core.StWaiting, Owner: "robin",
			WaitingOn: waiting, Context: context, Updated: time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC)}
	}
	past("w1", "Eric Example", "office", 1)
	past("w2", "Eric Example", "office", 2)
	past("w3", "Eric Example", "calls", 3)
	past("w4", "Dana Demo", "calls", 1)
	past("w5", "Dana Demo", "home", 2) // level: the later one
	env := NewEnv(w.st, "robin", today)
	env.Colleagues = []Ref{{ID: "eric", Title: "Eric Example"}, {ID: "dana", Title: "Dana Demo"}, {ID: "kim", Title: "Kim New"}}
	env.Agents = []string{"claude-code", "nis-agent"}
	cl := StartClarify(w.st.Items["c"])
	context := ""
	for _, c := range []struct{ who, chosen, want string }{
		{"user:eric", "", "office"},         // used most with him
		{"user:dana", "", "home"},           // replaces what was proposed for Eric
		{"agent:claude-code", "", "Claude"}, // no history: the context called like it
		{"agent:nis-agent", "", ""},         // nothing goes with it: the proposal is taken back
		{"user:kim", "", ""},                // someone new
		{"user:eric", "", "office"},         //
		{"user:dana", "errands", "errands"}, // the user's own choice stays
		{"me", "", "errands"},               //
	} {
		if c.chosen != "" {
			context = c.chosen
		}
		next, _, _, err := cl.Next(env, in(ChoiceChange, "kind", "action", "who", c.who, "context", context), w.newID)
		if err != nil {
			t.Fatal(err)
		}
		cl, context = next, next.Values["context"]
		if context != c.want {
			t.Errorf("who %s: context %q, want %q", c.who, context, c.want)
		}
	}
}
