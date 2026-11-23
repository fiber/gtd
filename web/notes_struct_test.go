package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
)

// index starts the similarity index with the word embedder and waits until
// it holds n vectors.
func (s *site) index(n int) *embed.Service {
	s.t.Helper()
	svc := embed.New(s.st, wordEmbedder{})
	svc.SuggestThreshold = 0.3
	ctx, cancel := context.WithCancel(context.Background())
	s.t.Cleanup(cancel)
	svc.Start(ctx)
	s.srv.Embed = svc
	s.settled(n)
	return svc
}

func (s *site) settled(n int) {
	s.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if st := s.srv.Embed.Status(); st.State == embed.StateOK && st.Queued == 0 && st.Vectors == n {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("index did not settle at %d: %+v", n, s.srv.Embed.Status())
		}
	}
}

// archive puts an item away.
func (c *client) archive(space, id string) {
	c.s.t.Helper()
	var iv ItemView
	c.ok("GET", "/api/v1/items/"+id, nil, &iv)
	c.ok("POST", "/api/v1/ops", map[string]any{"space": space, "ops": []map[string]any{{"type": "transition", "item": id, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "archived"}}}}}, nil)
}

func (c *client) patchBody(space, id, text string) (int, string) {
	var iv ItemView
	c.ok("GET", "/api/v1/items/"+id, nil, &iv)
	return c.do("POST", "/api/v1/ops", map[string]any{"space": space, "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "body", "new": text}}}}}, nil)
}

// TestRelatedNotesAndSeeAlso: a note's page lists the notes near it, what
// links here and what it links to; "Link" adds a link under "See also" as
// the user's own op.
func TestRelatedNotesAndSeeAlso(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Boat engine loses session state", "body": "The boat engine forgets its session on every reset."})
	near := robin.create("robin", map[string]any{"kind": "note", "title": "Boat engine reset design", "body": "How the boat engine session should survive a reset."})
	far := robin.create("robin", map[string]any{"kind": "note", "title": "Apple cake", "body": "Flour, butter, apples and a little cinnamon."})
	shared := robin.create("net", map[string]any{"kind": "note", "title": "Boat engine session notes of the team", "body": "x"})
	action := robin.create("robin", map[string]any{"kind": "action", "title": "Ask about the boat engine session reset"})
	back := robin.create("robin", map[string]any{"kind": "note", "title": "Index", "body": "See [[" + note + "]]."})
	jo.create("jo", map[string]any{"kind": "note", "title": "Boat engine session reset, Jo's own"})

	// Without an index the page says so and lists nothing.
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	if iv.RelatedState != embed.StateOff || len(iv.RelatedNotes) != 0 || len(iv.Backlinks) != 1 || iv.Backlinks[0].ID != back {
		t.Fatalf("without an index: %s %+v %+v", iv.RelatedState, iv.RelatedNotes, iv.Backlinks)
	}
	s.index(7)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	var ids []string
	for _, r := range iv.RelatedNotes {
		ids = append(ids, r.ID)
		if r.Kind != core.KindNote || r.Close < 1 || r.Close > 3 || r.Written == "" || strings.Contains(r.Title, "Jo") || r.ID == back || r.ID == note {
			t.Errorf("related note: %+v", r)
		}
	}
	if len(ids) < 2 || len(ids) > relatedNotesMax || ids[0] != near && ids[0] != shared || iv.RelatedNotes[0].Excerpt == "" && ids[0] == near {
		t.Fatalf("related notes: %v (near %s, shared %s, far %s)", ids, near, shared, far)
	}
	// The chip row keeps what is of another kind.
	for _, r := range iv.Related {
		if r.Kind == core.KindNote {
			t.Errorf("a note in the chip row: %+v", r)
		}
	}
	if len(iv.Related) != 1 || iv.Related[0].ID != action {
		t.Errorf("chip row: %+v", iv.Related)
	}

	// Link: once, under a heading made once.
	robin.ok("POST", "/api/v1/items/"+note+"/seealso", map[string]string{"to": near}, nil)
	robin.ok("POST", "/api/v1/items/"+note+"/seealso", map[string]string{"to": far}, nil)
	if code, body := robin.do("POST", "/api/v1/items/"+note+"/seealso", map[string]string{"to": near}, nil); code != 409 || !strings.Contains(body, "note.linked_already") {
		t.Errorf("linking twice: %d %s", code, body)
	}
	s.settled(7)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	want := "The boat engine forgets its session on every reset.\n\n## See also\n\n- [[" + near + "]]\n- [[" + far + "]]\n"
	if iv.Body != want || len(iv.LinksTo) != 2 || iv.LinksTo[0].ID != near || iv.Original != "" && strings.Contains(iv.Original, "See also") {
		t.Errorf("after linking:\n%q\nlinks to %+v", iv.Body, iv.LinksTo)
	}
	for _, r := range iv.RelatedNotes {
		if r.ID == near || r.ID == far {
			t.Errorf("a linked note is still listed as related: %s", r.Title)
		}
	}
	// A shared note does not get a link into a private space; the other way is fine.
	if code, body := robin.do("POST", "/api/v1/items/"+shared+"/seealso", map[string]string{"to": near}, nil); code != 400 || !strings.Contains(body, "note.link_not_here") {
		t.Errorf("a link out of a shared space: %d %s", code, body)
	}
	robin.ok("POST", "/api/v1/items/"+near+"/seealso", map[string]string{"to": shared}, nil)
	// Nobody else's notes: neither as the note nor as the target.
	if code, _ := jo.do("POST", "/api/v1/items/"+note+"/seealso", map[string]string{"to": near}, nil); code != 404 {
		t.Errorf("another user linked: %d", code)
	}
	// Behind the PIN nothing is written, and a locked neighbour shows no text.
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)
	secret := robin.create("robin", map[string]any{"kind": "note", "title": "Boat engine session secrets", "body": "the boat engine session password is hunter"})
	var siv ItemView
	robin.ok("GET", "/api/v1/items/"+secret, nil, &siv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": secret, "base_rev": siv.Rev,
		"changes": []map[string]any{{"field": "confidential", "new": true}}}}}, nil)
	robin.ok("POST", "/api/v1/me/notes/lock", nil, nil)
	if code, body := robin.do("POST", "/api/v1/items/"+secret+"/seealso", map[string]string{"to": far}, nil); code != 403 || !strings.Contains(body, "note.locked") {
		t.Errorf("linking a locked note: %d %s", code, body)
	}
	s.settled(8)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	seen := false
	for _, r := range iv.RelatedNotes {
		if r.ID == secret {
			seen = true
			if r.Excerpt != "" || !r.Confidential {
				t.Errorf("a locked neighbour shows text: %+v", r)
			}
		}
	}
	if !seen {
		t.Errorf("the confidential note is not listed by its title: %+v", iv.RelatedNotes)
	}
}

// TestSuggestedLinks: mentions of titles and links left by an import are
// offered, never made unasked; accepting is the user's patch.
func TestSuggestedLinks(t *testing.T) {
	s := newSite(t)
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	store := robin.create("robin", map[string]any{"kind": "note", "title": "Data store", "body": "x"})
	plan := robin.create("robin", map[string]any{"kind": "note", "title": "Moving plan", "body": "x"})
	team := robin.create("net", map[string]any{"kind": "note", "title": "Release checklist", "body": "x"})
	jo.create("jo", map[string]any{"kind": "note", "title": "Jo's hidden topic", "body": "x"})
	text := "We keep it in the data store. The moving plan is late, see [[Release Checklist]] and Jo's hidden topic."
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Weekly", "body": text})
	sharedNote := robin.create("net", map[string]any{"kind": "note", "title": "Team weekly", "body": "The data store and the release checklist."})

	var got struct {
		Suggestions []suggestedLink
		Locked      bool
	}
	robin.ok("GET", "/api/v1/items/"+note+"/links", nil, &got)
	if len(got.Suggestions) != 3 || got.Suggestions[0].Target != store || got.Suggestions[0].Match != "data store" || got.Suggestions[0].Before != "We keep it in the " ||
		got.Suggestions[1].Target != plan || got.Suggestions[2].Target != team || got.Suggestions[2].Kind != "unresolved" || got.Suggestions[2].Title != "Release checklist" {
		t.Fatalf("suggestions: %+v", got.Suggestions)
	}
	// A shared note is offered links within its space only.
	robin.ok("GET", "/api/v1/items/"+sharedNote+"/links", nil, &got)
	if len(got.Suggestions) != 1 || got.Suggestions[0].Target != team {
		t.Errorf("suggestions for a shared note: %+v", got.Suggestions)
	}
	// The bulk pass: the notes with most to link first; another user sees their own.
	var pass struct {
		Notes []linkPass
		Total int
	}
	robin.ok("GET", "/api/v1/notes/links", nil, &pass)
	if len(pass.Notes) != 2 || pass.Notes[0].ID != note || pass.Notes[0].Count != 3 || pass.Total != 4 {
		t.Errorf("bulk pass: %+v", pass)
	}
	dana.ok("GET", "/api/v1/notes/links", nil, &pass)
	if len(pass.Notes) != 1 || pass.Notes[0].ID != sharedNote || pass.Notes[0].Count != 1 {
		t.Errorf("dana's bulk pass: %+v", pass)
	}
	jo.ok("GET", "/api/v1/notes/links", nil, &pass)
	if len(pass.Notes) != 0 {
		t.Errorf("jo's bulk pass: %+v", pass)
	}
	// Accepting two of three.
	var res struct {
		Linked int
		Ops    []core.Op
	}
	robin.ok("POST", "/api/v1/items/"+note+"/links", map[string]any{"targets": []string{store, team}}, &res)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	want := "We keep it in the [[" + store + "|data store]]. The moving plan is late, see [[" + team + "]] and Jo's hidden topic."
	if res.Linked != 2 || len(res.Ops) != 1 || res.Ops[0].Type != core.OpPatch || res.Ops[0].Actor != "robin" || iv.Body != want {
		t.Errorf("accepted %d: %q, ops %+v", res.Linked, iv.Body, res.Ops)
	}
	if code, body := robin.do("POST", "/api/v1/items/"+note+"/links", map[string]any{"targets": []string{store}}, nil); code != 409 || !strings.Contains(body, "note.links_gone") {
		t.Errorf("accepting what is gone: %d %s", code, body)
	}
	robin.ok("GET", "/api/v1/notes/links", nil, &pass)
	if len(pass.Notes) != 2 || pass.Notes[0].Count != 1 || pass.Total != 2 {
		t.Errorf("bulk pass after accepting: %+v", pass)
	}
	if code, _ := jo.do("GET", "/api/v1/items/"+note+"/links", nil, nil); code != 404 {
		t.Errorf("another user's suggestions: %d", code)
	}
	// A note behind the PIN is not read for links, and cannot be rewritten.
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)
	secret := robin.create("robin", map[string]any{"kind": "note", "title": "Sealed", "body": "About the moving plan."})
	robin.ok("GET", "/api/v1/items/"+secret, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": secret, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "confidential", "new": true}}}}}, nil)
	robin.ok("GET", "/api/v1/items/"+secret+"/links", nil, &got)
	if len(got.Suggestions) != 1 || got.Locked {
		t.Errorf("unlocked: %+v", got)
	}
	robin.ok("POST", "/api/v1/me/notes/lock", nil, nil)
	robin.ok("GET", "/api/v1/items/"+secret+"/links", nil, &got)
	if len(got.Suggestions) != 0 || !got.Locked {
		t.Errorf("locked: %+v", got)
	}
	if code, body := robin.do("POST", "/api/v1/items/"+secret+"/links", map[string]any{"targets": []string{plan}}, nil); code != 403 || !strings.Contains(body, "note.locked") {
		t.Errorf("accepting behind the lock: %d %s", code, body)
	}
	robin.ok("GET", "/api/v1/notes/links", nil, &pass)
	for _, n := range pass.Notes {
		if n.ID == secret {
			t.Errorf("the locked note is in the bulk pass")
		}
	}
}

// TestThinNotes: what is listed, why, what is pre-ticked, and Keep.
func TestThinNotes(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	long := "The van is booked for the twelfth and we pick it up at eight in the morning near the station."
	empty := robin.create("robin", map[string]any{"kind": "note", "title": "Nothing"})
	project := robin.create("robin", map[string]any{"kind": "project", "title": "Moving"})
	filed := robin.create("robin", map[string]any{"kind": "note", "title": "Filed and empty", "project": project})
	linked := robin.create("robin", map[string]any{"kind": "note", "title": "Linked and empty"})
	short := robin.create("robin", map[string]any{"kind": "note", "title": "Stub", "body": "Call the plumber. See [[" + linked + "]]."})
	tasks := robin.create("robin", map[string]any{"kind": "note", "title": "Tasks", "body": "- [ ] call the plumber"})
	full := robin.create("robin", map[string]any{"kind": "note", "title": "Van", "body": long})
	dup := robin.create("robin", map[string]any{"kind": "note", "title": "Van again", "body": long + "\n"})
	almost := robin.create("robin", map[string]any{"kind": "note", "title": "Van once more", "body": long + " Bring the papers."})
	archived := robin.create("robin", map[string]any{"kind": "note", "title": "Old and empty"})
	robin.archive("robin", archived)
	jo.create("jo", map[string]any{"kind": "note", "title": "Jo's empty note"})

	var got struct {
		MinWords  int `json:"min_words"`
		Thin      []thinView
		Near      []nearView
		NearState string `json:"near_state"`
		Kept      int
	}
	got.Thin, got.Near = nil, nil // a reused slice would keep what a later answer leaves out
	robin.ok("GET", "/api/v1/notes/thin", nil, &got)
	by := map[string]thinView{}
	for _, th := range got.Thin {
		by[th.ID] = th
	}
	if got.MinWords != 12 || len(got.Thin) != 6 || got.NearState != embed.StateOff || len(got.Near) != 0 {
		t.Fatalf("thin notes: %d, near %s: %+v", len(got.Thin), got.NearState, got.Thin)
	}
	for id, want := range map[string]struct {
		reason, flags string
		pre           bool
	}{
		empty: {"empty", "", true}, filed: {"empty", "filed", false}, linked: {"empty", "linked", false},
		short: {"short", "", false}, tasks: {"short", "tasks", false}, dup: {"duplicate", "", false},
	} {
		th := by[id]
		if th.Reason != want.reason || strings.Join(th.Flags, ",") != want.flags || th.Pre != want.pre {
			t.Errorf("%s: %s [%s] pre %v, want %+v", th.Title, th.Reason, strings.Join(th.Flags, ","), th.Pre, want)
		}
	}
	if by[dup].Of == nil || by[dup].Of.ID != full {
		t.Errorf("duplicate of: %+v", by[dup].Of)
	}
	if _, listed := by[archived]; listed {
		t.Error("an archived note is listed")
	}
	// Keep is remembered; forgetting brings it back.
	robin.ok("PUT", "/api/v1/notes/thin/keep", map[string]any{"id": short, "keep": true}, nil)
	got.Thin, got.Near = nil, nil // a reused slice would keep what a later answer leaves out
	robin.ok("GET", "/api/v1/notes/thin", nil, &got)
	if len(got.Thin) != 5 || got.Kept != 1 {
		t.Errorf("after Keep: %d listed, %d kept", len(got.Thin), got.Kept)
	}
	if code, _ := jo.do("PUT", "/api/v1/notes/thin/keep", map[string]any{"id": short, "keep": true}, nil); code != 404 {
		t.Errorf("keeping another user's note: %d", code)
	}
	robin.ok("DELETE", "/api/v1/notes/thin/keep", nil, nil)
	got.Thin, got.Near = nil, nil // a reused slice would keep what a later answer leaves out
	robin.ok("GET", "/api/v1/notes/thin", nil, &got)
	if len(got.Thin) != 6 || got.Kept != 0 {
		t.Errorf("after forgetting: %d listed, %d kept", len(got.Thin), got.Kept)
	}
	// With the index: nearly the same, listed apart.
	svc := s.index(11)
	svc.DupThreshold = 0.8
	got.Thin, got.Near = nil, nil // a reused slice would keep what a later answer leaves out
	robin.ok("GET", "/api/v1/notes/thin", nil, &got)
	if got.NearState != embed.StateOK || len(got.Near) != 1 || got.Near[0].A.ID != full && got.Near[0].B.ID != full || got.Near[0].A.ID != almost && got.Near[0].B.ID != almost {
		t.Errorf("nearly the same: %s %+v", got.NearState, got.Near)
	}
	// A locked note is judged by its words but shows none.
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+short, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": short, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "confidential", "new": true}}}}}, nil)
	got.Thin, got.Near = nil, nil // a reused slice would keep what a later answer leaves out
	robin.ok("GET", "/api/v1/notes/thin", nil, &got)
	for _, th := range got.Thin {
		if th.ID == short && (th.Excerpt != "" || th.Reason != "short" || th.Words == 0) {
			t.Errorf("a locked thin note: %+v", th)
		}
	}
}

// TestNotesMap: the map holds the user's notes and nobody else's, in
// groups with labels made from titles; names from a model are asked from
// titles that may go there.
func TestNotesMap(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	var m noteMap
	robin.ok("GET", "/api/v1/notes/map", nil, &m)
	if m.State != embed.StateOff || len(m.Notes) != 0 {
		t.Fatalf("without an index: %+v", m)
	}
	n := 0
	for _, theme := range []string{"boat engine session reset", "apple cake baking recipe", "garden hedge spring planting"} {
		for i, extra := range []string{"notes", "plan", "ideas", "questions", "summary", "draft"} {
			robin.create("robin", map[string]any{"kind": "note", "title": theme + " " + extra, "body": strings.Repeat(theme+" ", 3+i*40)})
			n++
		}
	}
	restricted := robin.create("robin", map[string]any{"kind": "note", "title": "boat engine session reset salaries", "body": "x", "restrict": "no_ai"})
	archived := robin.create("robin", map[string]any{"kind": "note", "title": "boat engine session reset archive"})
	robin.archive("robin", archived)
	robin.create("robin", map[string]any{"kind": "action", "title": "boat engine session reset action"})
	jo.create("jo", map[string]any{"kind": "note", "title": "boat engine session reset of Jo"})
	s.index(n + 4)
	wait := func(c *client, path string) noteMap {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var m noteMap
			c.ok("GET", path, nil, &m)
			if !m.Drawing {
				return m
			}
			if time.Now().After(deadline) {
				t.Fatalf("the map is still being drawn")
			}
		}
	}
	m = wait(robin, "/api/v1/notes/map")
	if m.State != embed.StateOK || len(m.Notes) != n+1 || m.Total != n+1 || m.Cut != 0 || m.Unread != 0 || len(m.Groups) < 2 {
		t.Fatalf("map: %s, %d notes, %d groups, total %d", m.State, len(m.Notes), len(m.Groups), m.Total)
	}
	labels := ""
	count := 0
	for _, g := range m.Groups {
		labels += g.Label + "|"
		count += g.Count
	}
	sizes := map[int]int{}
	for _, p := range m.Notes {
		sizes[p.Size]++
		if p.X < 0 || p.X > 1 || p.Y < 0 || p.Y > 1 || p.Group < 0 || p.Group >= len(m.Groups) || strings.Contains(p.Title, "Jo") || p.ID == archived {
			t.Errorf("placed: %+v", p)
		}
		if (p.ID == restricted) != p.Veil {
			t.Errorf("veil of %q: %v", p.Title, p.Veil)
		}
	}
	if count != n+1 || len(sizes) != 3 || !strings.Contains(labels, "apple") && !strings.Contains(labels, "cake") || strings.Contains(labels, "salaries") {
		t.Errorf("groups: %q, sizes %v", labels, sizes)
	}
	if all := wait(robin, "/api/v1/notes/map?archived=1"); len(all.Notes) != n+2 {
		t.Errorf("with archived: %d notes", len(all.Notes))
	}
	if other := wait(jo, "/api/v1/notes/map"); len(other.Notes) != 1 {
		t.Errorf("jo's map: %d notes", len(other.Notes))
	}
	// Names from a model: it does not get the title of a note that goes to no model.
	if code, _ := robin.do("POST", "/api/v1/notes/map/names", nil, nil); code == 200 {
		t.Error("names without a model")
	}
	mod := &model{local: true, answer: `[{"n":1,"name":"First group"},{"n":2,"name":"this name is far too long to be a label for anything"},{"n":99,"name":"Nowhere"}]`}
	s.srv.AI = mod
	var names struct {
		Names   map[string]string
		Skipped int
	}
	robin.ok("POST", "/api/v1/notes/map/names", nil, &names)
	if mod.calls() != 1 || strings.Contains(mod.asked[0], "salaries") || !strings.Contains(mod.asked[0], "apple cake") || names.Skipped != 1 || len(names.Names) != 1 || names.Names["0"] != "First group" {
		t.Errorf("names: %+v, asked %q", names, mod.asked)
	}
}

// TestProposeStructure: the proposal is checked before it is shown, goes
// only where the note may go, and changes nothing by itself.
func TestProposeStructure(t *testing.T) {
	s := newSite(t)
	robin, jo := s.login("robin"), s.login("jo")
	text := "Meeting with the plumber. The valve is from 1987 and must go. Boxes are in the cellar, see [[X1]]. Call Kim about the key."
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Notes of the week", "body": text})
	closed := robin.create("robin", map[string]any{"kind": "note", "title": "Salaries", "body": text, "restrict": "no_ai"})
	blank := robin.create("robin", map[string]any{"kind": "note", "title": "Blank"})
	if code, _ := robin.do("POST", "/api/v1/items/"+note+"/structure", nil, nil); code == 200 {
		t.Fatal("a proposal without a model")
	}
	good := "SUMMARY: The plumber, the boxes and the key.\n===\n## Plumber\n\n- Meeting with the plumber.\n- The valve is from 1987 and must go.\n\n## Moving\n\nBoxes are in the cellar, see [[X1]].\n\nCall Kim about the key."
	mod := &model{local: true, answer: good}
	s.srv.AI = mod
	var res struct {
		Body, BodySummary, HTMLBefore, HTMLAfter, HTMLSummary string
		Discarded                                             string
		N                                                     int
		Unchanged                                             bool
	}
	ask := func(id string) {
		t.Helper()
		res.Body, res.BodySummary, res.HTMLBefore, res.HTMLAfter, res.HTMLSummary, res.Discarded, res.N, res.Unchanged = "", "", "", "", "", "", 0, false
		var raw map[string]any
		robin.ok("POST", "/api/v1/items/"+id+"/structure", nil, &raw)
		str := func(k string) string { s, _ := raw[k].(string); return s }
		res.Body, res.BodySummary, res.HTMLBefore, res.HTMLAfter, res.HTMLSummary, res.Discarded = str("body"), str("body_summary"), str("html_before"), str("html_after"), str("html_summary"), str("discarded")
		if n, ok := raw["n"].(float64); ok {
			res.N = int(n)
		}
		res.Unchanged, _ = raw["unchanged"].(bool)
	}
	ask(note)
	if !strings.HasPrefix(res.Body, "## Plumber") || !strings.Contains(res.HTMLAfter, "<h2") || strings.Contains(res.HTMLBefore, "<h2") ||
		!strings.HasPrefix(res.BodySummary, "> **Summary (AI):** The plumber, the boxes and the key.\n\n## Plumber") || !strings.Contains(res.HTMLSummary, "<blockquote>") {
		t.Errorf("proposal: %+v", res)
	}
	if !strings.Contains(mod.asked[0], "Meeting with the plumber") {
		t.Errorf("asked: %q", mod.asked)
	}
	// Nothing changed by asking.
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+note, nil, &iv)
	if iv.Body != text || iv.Rev != 1 {
		t.Errorf("asking changed the note: rev %d %q", iv.Rev, iv.Body)
	}
	// Taking it over is an ordinary patch.
	if code, body := robin.patchBody("robin", note, res.BodySummary); code != 200 {
		t.Fatalf("taking it over: %d %s", code, body)
	}
	// What drops, adds or rewrites is discarded.
	for name, c := range map[string]struct{ answer, why string }{
		"dropped":   {strings.Replace(good, "- The valve is from 1987 and must go.\n", "", 1), "missing"},
		"added":     {good + "\n\nThe plumber seems reliable.", "added"},
		"rewritten": {strings.Replace(good, "1987", "1978", 1), "missing"},
		"link lost": {strings.Replace(good, ", see [[X1]]", "", 1), "missing"},
	} {
		fresh := robin.create("robin", map[string]any{"kind": "note", "title": "Again", "body": text})
		mod.answer = c.answer
		ask(fresh)
		if res.Discarded != c.why || res.N == 0 || res.Body != "" || res.HTMLAfter != "" {
			t.Errorf("%s: %+v", name, res)
		}
	}
	fresh := robin.create("robin", map[string]any{"kind": "note", "title": "Same", "body": text})
	mod.answer = "===\n" + text
	if ask(fresh); !res.Unchanged {
		t.Errorf("unchanged: %+v", res)
	}
	// Where the note may not go, nothing is sent.
	before := mod.calls()
	if code, body := robin.do("POST", "/api/v1/items/"+closed+"/structure", nil, nil); code != 403 {
		t.Errorf("a no-AI note: %d %s", code, body)
	}
	if code, body := robin.do("POST", "/api/v1/items/"+blank+"/structure", nil, nil); code != 400 || !strings.Contains(body, "note.structure_none") {
		t.Errorf("an empty note: %d %s", code, body)
	}
	if code, _ := jo.do("POST", "/api/v1/items/"+note+"/structure", nil, nil); code != 404 {
		t.Errorf("another user's note: %d", code)
	}
	if mod.calls() != before {
		t.Errorf("the model was asked %d more times", mod.calls()-before)
	}
}
