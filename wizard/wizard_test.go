package wizard

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
)

const today = "2026-11-19" // a Thursday

// world is a personal space with one area, two projects and a capture "c".
type world struct {
	t  *testing.T
	st *core.State
	n  int
	ts time.Time // when set, the time of the ops applied (to make old items)
}

func (w *world) newID() string { w.n++; return fmt.Sprintf("n%d", w.n) }

// apply commits ops in one batch, the way the store does.
func (w *world) apply(ops []core.Op) error {
	pending := map[string]*core.Item{}
	st := &core.State{Space: w.st.Space, Items: w.st.Items, Pending: pending, PersonalContexts: w.st.PersonalContexts}
	for i, op := range ops {
		op.ID = fmt.Sprintf("op%d-%d", w.n, i)
		op.Space, op.Actor = w.st.Space.ID, "robin"
		op.TS = time.Date(2026, 11, 19, 9, 0, i, 0, time.UTC)
		if !w.ts.IsZero() {
			op.TS = w.ts.Add(time.Duration(i) * time.Second)
		}
		res, err := core.Apply(st, op, w.newID)
		if err != nil {
			return fmt.Errorf("op %d (%s on %s): %w", i, op.Type, op.Item, err)
		}
		for _, it := range res.Items {
			pending[it.ID] = it
		}
	}
	for id, it := range pending {
		w.st.Items[id] = it
	}
	return nil
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, st: &core.State{
		Space: &core.Space{ID: "robin", Kind: core.SpacePersonal, Members: []string{"robin"}, People: []string{"Lee"},
			Templates: []core.Template{{Key: "trade_setup", Kind: core.KindNote}, {Key: "meeting", Kind: core.KindNote}}},
		Items:            map[string]*core.Item{},
		PersonalContexts: []string{"boat"},
	}}
	create := func(it core.Item) core.Op { return core.Op{Via: "cli", Type: core.OpCreate, Payload: mustJSON(it)} }
	err := w.apply([]core.Op{
		create(core.Item{ID: "area", Kind: core.KindArea, Title: "Engines"}),
		create(core.Item{ID: "p1", Kind: core.KindProject, Title: "Boat engine handles resets", Area: "area"}),
		create(core.Item{ID: "p2", Kind: core.KindProject, Title: "Example API integrated"}),
		create(core.Item{ID: "pdone", Kind: core.KindProject, Title: "Old project"}),
		create(core.Item{ID: "c", Kind: core.KindCapture, Title: "boat engine reset thing", Original: "boat engine reset thing"}),
		{Via: "cli", Type: core.OpTransition, Item: "pdone", BaseRev: 1, Changes: []core.FieldChange{{Field: "state", New: quote(core.StDone)}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// describe renders the items the wizard touched or created, one per line.
func (w *world) describe() []string {
	var out []string
	for id, it := range w.st.Items {
		if slices.Contains([]string{"area", "pdone"}, id) || (strings.HasPrefix(id, "p") && it.Rev == 1) {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %s/%s %q", id, it.Kind, it.State, it.Title)
		for _, f := range []struct{ k, v string }{
			{"project", it.Project}, {"parent", it.Parent}, {"area", it.Area}, {"owner", it.Owner}, {"waiting_on", it.WaitingOn},
			{"context", it.Context}, {"defer", it.DeferUntil}, {"target", it.Target}, {"due", it.Due},
			{"energy", it.Energy}, {"time", it.Time}, {"template", it.Template}, {"restrict", it.Restrict},
			{"blocked_by", strings.Join(it.BlockedBy, ",")}, {"from", strings.Join(it.DerivedFrom, ",")}, {"body", it.Body},
		} {
			if f.v != "" {
				fmt.Fprintf(&b, " %s=%s", f.k, f.v)
			}
		}
		if it.Original != "" && it.Original != "boat engine reset thing" {
			b.WriteString(" ORIGINAL-CHANGED")
		}
		out = append(out, b.String())
	}
	sort.Strings(out)
	return out
}

func in(choice string, kv ...string) Input {
	v := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		v[kv[i]] = kv[i+1]
	}
	return Input{Choice: choice, Values: v}
}

func TestProcessNote(t *testing.T) {
	const body = "# Call with Lee\r\n\r\n- [ ] call Lee about Example API\r\n- [x] already done\n" +
		"  * [ ] order the cross-connect\n- [ ]   \n- [ ] write up the notes\n```\n- [ ] not a task, code\n```\nplain line\n- [[n9]]\n"
	setup := func(t *testing.T) (*world, Env, Note) {
		w := newWorld(t)
		err := w.apply([]core.Op{{Via: "cli", Type: core.OpCreate, Payload: mustJSON(core.Item{
			ID: "note", Kind: core.KindNote, Title: "Call with Lee", Body: body, Project: "p2"})}})
		if err != nil {
			t.Fatal(err)
		}
		n, ok := StartNote(w.st.Items["note"])
		if !ok {
			t.Fatal("no task lines found")
		}
		return w, NewEnv(w.st, "robin", today), n
	}

	t.Run("task lines", func(t *testing.T) {
		_, _, n := setup(t)
		var got []string
		for _, l := range n.Lines {
			got = append(got, fmt.Sprintf("%d|%s|%s", l.Line, l.Prefix, l.Text))
		}
		want := []string{"2|- |call Lee about Example API", "4|  * |order the cross-connect", "6|- |write up the notes"}
		if !slices.Equal(got, want) {
			t.Fatalf("lines = %q", got)
		}
		if _, ok := StartNote(&core.Item{Body: "no tasks\n- [x] done"}); ok {
			t.Fatal("a note without open tasks should not start the wizard")
		}
	})

	t.Run("create, skip, create", func(t *testing.T) {
		w, env, n := setup(t)
		s := n.Step(env)
		if s.Fields[0].Value != "call Lee about Example API" || s.Fields[1].Value != "p2" || s.Data["total"] != 3 {
			t.Fatalf("first step: %+v", s)
		}
		n, _, _, err := n.Next(env, in("create", "action", "Call Lee about the Example API", "project", "p2", "context", "calls", "target", "2026-11-26"), w.newID)
		if err != nil {
			t.Fatal(err)
		}
		n, _, done, _ := n.Next(env, in("skip"), w.newID)
		if done {
			t.Fatal("done too early")
		}
		_, ops, done, err := n.Next(env, in("create", "action", "Write up the call notes", "project", "p1", "defer_until", "2026-11-20"), w.newID)
		if err != nil || !done {
			t.Fatalf("done = %v, err = %v", done, err)
		}
		w.n = 100
		if err := w.apply(ops); err != nil {
			t.Fatalf("ops rejected: %v", err)
		}
		a, b := w.st.Items["n1"], w.st.Items["n2"]
		if a.Title != "Call Lee about the Example API" || a.Project != "p2" || a.Context != "calls" || a.Target != "2026-11-26" ||
			a.State != core.StNext || a.Owner != "robin" || !slices.Equal(a.DerivedFrom, []string{"note"}) {
			t.Errorf("first action: %+v", a)
		}
		// p1 has an area: the action inherits it.
		if b.Project != "p1" || b.Area != "area" || b.DeferUntil != "2026-11-20" {
			t.Errorf("second action: %+v", b)
		}
		want := strings.NewReplacer("- [ ] call Lee about Example API", "- [[n1]]", "- [ ] write up the notes", "- [[n2]]").Replace(body)
		if got := w.st.Items["note"].Body; got != want {
			t.Errorf("note body:\n%q\nwant:\n%q", got, want)
		}
		// The processed lines are gone: only the skipped one is left.
		if left := TaskLines(w.st.Items["note"].Body); len(left) != 1 || left[0].Text != "order the cross-connect" {
			t.Errorf("left = %+v", left)
		}
	})

	t.Run("stop keeps what was confirmed", func(t *testing.T) {
		w, env, n := setup(t)
		n, _, _, _ = n.Next(env, in("create", "action", "Call Lee", "project", ""), w.newID)
		_, ops, done, _ := n.Next(env, in("stop"), w.newID)
		if !done || len(ops) != 2 {
			t.Fatalf("done = %v, %d ops", done, len(ops))
		}
		if err := w.apply(ops); err != nil {
			t.Fatal(err)
		}
		if it := w.st.Items["n1"]; it.Project != "" || it.Title != "Call Lee" {
			t.Errorf("action: %+v", it)
		}
	})

	t.Run("skip everything: no ops", func(t *testing.T) {
		w, env, n := setup(t)
		for i := 0; i < 3; i++ {
			var ops []core.Op
			var done bool
			n, ops, done, _ = n.Next(env, in("skip"), w.newID)
			if done != (i == 2) || ops != nil {
				t.Fatalf("step %d: done %v, ops %v", i, done, ops)
			}
		}
	})

	t.Run("bad answers", func(t *testing.T) {
		w, env, n := setup(t)
		for _, bad := range []Input{in("create", "action", " "), in("create", "action", "x", "project", "nope"),
			in("create", "action", "x", "context", "moon"), in("create", "action", "x", "target", "soon"), in("later")} {
			if _, _, _, err := n.Next(env, bad, w.newID); !errors.Is(err, core.ErrInvalid) {
				t.Errorf("%+v: %v", bad, err)
			}
		}
	})
}

// TestSweep walks every decision for a cluster (SPEC §5.7).
func TestSweep(t *testing.T) {
	setup := func(t *testing.T) (*world, Env, Sweep) {
		w := newWorld(t)
		var notes []*core.Item
		for i, title := range []string{"Tile samples", "Plumber quote", "Paint colours", "Old receipt"} {
			id := fmt.Sprintf("s%d", i)
			it := core.Item{ID: id, Kind: core.KindNote, State: core.StUnsorted, Title: title, Imported: map[string]any{"folder": "Home/Kitchen"}}
			if i == 1 {
				it.Body = "- [ ] call back\n- [x] done\n- [ ] compare"
				it.Imported = map[string]any{"folder": "Inbox"}
			}
			if err := w.apply([]core.Op{{Via: "cli", Type: core.OpCreate, Payload: mustJSON(it)}}); err != nil {
				t.Fatal(err)
			}
			notes = append(notes, w.st.Items[id])
		}
		return w, NewEnv(w.st, "robin", today), StartSweep(notes, 0.71, false, 2, 5)
	}
	_, env, sw := setup(t)
	s := sw.Step(env)
	if s.Subject != "Tile samples · Plumber quote · Paint colours" || s.Fields[0].Type != "checks" || s.Fields[0].Value != "s0,s1,s2,s3" ||
		len(s.Fields[0].Options) != 4 || s.Data["index"] != 2 || s.Data["total"] != 5 || s.Question != "sweep.cluster" {
		t.Errorf("step: %+v", s)
	}
	if f := s.Data["folders"].([]string); !slices.Equal(f, []string{"Home/Kitchen", "Inbox"}) {
		t.Errorf("folder hint: %v", f)
	}
	if n := s.Data["notes"].([]SweepNote); n[1].Todos != 2 || n[1].Folder != "Inbox" {
		t.Errorf("notes: %+v", n)
	}
	sw.Loose = true
	if sw.Step(env).Question != "sweep.loose" {
		t.Error("the loose cluster is not announced as such")
	}

	for _, c := range []struct {
		name string
		in   Input
		want []string
	}{
		{"skip changes nothing", in("skip"),
			[]string{`s0: note/unsorted "Tile samples"`, `s1: note/unsorted "Plumber quote"`, `s2: note/unsorted "Paint colours"`, `s3: note/unsorted "Old receipt"`}},
		{"file the checked ones into a project", in("file", "members", "s0,s2", "project", "p1"),
			[]string{`s0: note/filed "Tile samples" project=p1`, `s1: note/unsorted "Plumber quote"`, `s2: note/filed "Paint colours" project=p1`, `s3: note/unsorted "Old receipt"`}},
		{"new project from the cluster", in("project", "members", "s0,s1,s2", "new_project", "Kitchen renovated", "area", "area"),
			[]string{`n1: project/active "Kitchen renovated" area=area`, `s0: note/filed "Tile samples" project=n1`, `s1: note/filed "Plumber quote" project=n1`, `s2: note/filed "Paint colours" project=n1`, `s3: note/unsorted "Old receipt"`}},
		{"new theme", in("theme", "members", "s3", "new_project", "Paperwork"),
			[]string{`n1: project/someday "Paperwork"`, `s0: note/unsorted "Tile samples"`, `s1: note/unsorted "Plumber quote"`, `s2: note/unsorted "Paint colours"`, `s3: note/filed "Old receipt" project=n1`}},
		{"into an area", in("area", "members", "s0,s1,s2,s3", "area", "area"),
			[]string{`s0: note/filed "Tile samples" area=area`, `s1: note/filed "Plumber quote" area=area`, `s2: note/filed "Paint colours" area=area`, `s3: note/filed "Old receipt" area=area`}},
		{"archive", in("archive", "members", "s3"),
			[]string{`s0: note/unsorted "Tile samples"`, `s1: note/unsorted "Plumber quote"`, `s2: note/unsorted "Paint colours"`, `s3: note/archived "Old receipt"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, env, sw := setup(t)
			_, ops, done, err := sw.Next(env, c.in, w.newID)
			if err != nil || !done {
				t.Fatalf("done %v, err %v", done, err)
			}
			if err := w.apply(ops); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, line := range w.describe() {
				if strings.HasPrefix(line, "s") || strings.HasPrefix(line, "n") {
					line, _, _ = strings.Cut(line, " body=")
					got = append(got, line)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
			}
		})
	}
	for _, c := range []struct {
		name       string
		in         Input
		field, key string
	}{
		{"nothing checked", in("archive", "members", ""), "members", "err.required"},
		{"a note that is not in the cluster", in("archive", "members", "s0,p1"), "members", "err.choice"},
		{"a note twice", in("archive", "members", "s0,s0"), "members", "err.choice"},
		{"file without a project", in("file", "members", "s0"), "project", "err.required"},
		{"file into an unknown project", in("file", "members", "s0", "project", "nope"), "project", "err.choice"},
		{"new project without a title", in("project", "members", "s0"), "new_project", "err.required"},
		{"area without an area", in("area", "members", "s0"), "area", "err.required"},
		{"unknown choice", in("delete", "members", "s0"), "choice", "err.choice"},
	} {
		w, env, sw := setup(t)
		_, ops, done, err := sw.Next(env, c.in, w.newID)
		var ie *InputError
		if !errors.As(err, &ie) || ie.Field != c.field || ie.Key != c.key || done || ops != nil {
			t.Errorf("%s: err %v, done %v", c.name, err, done)
		}
	}
}
