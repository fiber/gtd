package web

import (
	"github.com/fiber/gtd/store"
	"slices"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
)

// TestGrow: a step before and after an action, a project around them, and
// giving an action to a member or to a name, over HTTP. Someone who is not
// a member of the space gets 404 for each.
func TestGrow(t *testing.T) {
	s := newSite(t)
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	get := func(c *client, id string) ItemView {
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv
	}
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Fix the gate", "body": "Notes so far."})
	var made struct {
		ID    string `json:"id"`
		Moved int    `json:"moved"`
	}
	robin.ok("POST", "/api/v1/items/"+a+"/step", map[string]any{"title": "Buy hinges", "where": "before", "link": true}, &made)
	before := made.ID
	robin.ok("POST", "/api/v1/items/"+a+"/step", map[string]any{"title": "Paint it", "where": "after", "link": true}, &made)
	after := made.ID
	if x, y, z := get(robin, before), get(robin, a), get(robin, after); x.State != core.StNext || y.State != core.StPlanned || z.State != core.StPlanned ||
		!slices.Equal(y.BlockedBy, []string{before}) || !slices.Equal(z.BlockedBy, []string{a}) || x.Owner != "robin" {
		t.Errorf("steps: before %s, the action %s %v, after %s %v", x.State, y.State, y.BlockedBy, z.State, z.BlockedBy)
	}
	// The action itself becomes the project: same item, with its notes;
	// what came before it and what waited for it are its steps.
	robin.ok("POST", "/api/v1/items/"+a+"/project", map[string]any{}, &made)
	if p := get(robin, a); made.ID != a || made.Moved != 2 || p.Kind != core.KindProject || p.State != core.StActive || p.Title != "Fix the gate" || p.Body != "Notes so far." ||
		get(robin, before).Project != a || get(robin, after).Project != a || len(get(robin, after).BlockedBy) != 0 {
		t.Errorf("project: moved %d, %s/%s %q body %q", made.Moved, p.Kind, p.State, p.Title, p.Body)
	}
	// A step added beside one of its steps is in the project too.
	robin.ok("POST", "/api/v1/items/"+after+"/step", map[string]any{"title": "Measure", "where": "before", "link": false}, &made)
	if x := get(robin, made.ID); x.Project != a || len(get(robin, after).BlockedBy) != 0 {
		t.Errorf("unlinked step: project %q", x.Project)
	}
	if code, _ := robin.do("POST", "/api/v1/items/"+after+"/step", map[string]any{"title": "x", "where": "beside"}, nil); code != 400 {
		t.Errorf("where=beside: %d", code)
	}

	// Giving it away: a name in a personal space, a member (by name) in a shared one.
	var to map[string]string
	robin.ok("POST", "/api/v1/items/"+before+"/delegate", map[string]string{"to": "Kim"}, &to)
	if x := get(robin, before); to["waiting_on"] != "Kim" || x.State != core.StWaiting || x.WaitingOn != "Kim" {
		t.Errorf("to a name: %v, %s %q", to, x.State, x.WaitingOn)
	}
	n := robin.create("net", map[string]any{"kind": "action", "title": "Fix the firewall", "owner": "robin", "body": "Everything I found."})
	robin.ok("POST", "/api/v1/items/"+n+"/delegate", map[string]string{"to": "Dana"}, &to)
	if x := get(dana, n); to["owner"] != "dana" || x.Owner != "dana" || x.DelegatedBy != "robin" || x.Body != "Everything I found." {
		t.Errorf("to a member: %v, owner %q by %q body %q", to, x.Owner, x.DelegatedBy, x.Body)
	}
	for _, c := range []*client{dana, jo} {
		for path, in := range map[string]any{"/step": map[string]any{"title": "x", "where": "before"}, "/project": map[string]any{}, "/delegate": map[string]string{"to": "Kim"}} {
			if code, _ := c.do("POST", "/api/v1/items/"+a+path, in, nil); code != 404 {
				t.Errorf("a non-member on %s: %d, want 404", path, code)
			}
		}
	}
}

// TestAboutProject: an action's page carries what its project says and the
// notes filed in it; an action without a project, and a project, carry none.
func TestAboutProject(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Fabric automated", "body": "Goal: ports ordered through the **API**."})
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Talk to Megan", "project": p})
	n1 := robin.create("robin", map[string]any{"kind": "note", "state": "filed", "title": "API limits", "project": p})
	old := robin.create("robin", map[string]any{"kind": "note", "state": "filed", "title": "Old idea", "project": p})
	var on ItemView
	robin.ok("GET", "/api/v1/items/"+old, nil, &on)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": old, "base_rev": on.Rev,
		"changes": []map[string]any{{"field": "state", "new": "archived"}}}}}, nil)
	loose := robin.create("robin", map[string]any{"kind": "action", "title": "Call the bank"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.About == nil || iv.About.ID != p || iv.About.Title != "Fabric automated" || !strings.Contains(iv.About.BodyHTML, "<strong>API</strong>") ||
		len(iv.About.Notes) != 1 || iv.About.Notes[0].ID != n1 {
		t.Errorf("the action's project: %+v (archived note %s must be left out)", iv.About, old)
	}
	for _, id := range []string{loose, p, n1} {
		iv = ItemView{}
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		if iv.About != nil {
			t.Errorf("item %s carries a project's text: %+v", id, iv.About)
		}
	}
}

// TestEngageByPlace: the next actions come grouped by area, in the order of
// the tree, and by project within an area; what has no area is last. Only
// the most pressing few are kept when a limit is given, and then grouped.
func TestEngageByPlace(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	mk := func(f map[string]any) string { return robin.create("robin", f) }
	work := mk(map[string]any{"kind": "area", "title": "Work"})
	net := mk(map[string]any{"kind": "area", "title": "Network", "parent": work})
	home := mk(map[string]any{"kind": "area", "title": "Home"})
	p := mk(map[string]any{"kind": "project", "title": "Fabric automated", "area": net})
	q := mk(map[string]any{"kind": "project", "title": "Atlas reports", "area": net})
	mk(map[string]any{"kind": "action", "title": "loose", "context": "anywhere"})
	mk(map[string]any{"kind": "action", "title": "in home", "area": home})
	mk(map[string]any{"kind": "action", "title": "fabric 1", "project": p})
	mk(map[string]any{"kind": "action", "title": "in work", "area": work})
	mk(map[string]any{"kind": "action", "title": "atlas 1", "project": q})
	mk(map[string]any{"kind": "action", "title": "fabric 2", "project": p, "due": "2026-01-01"})
	mk(map[string]any{"kind": "action", "title": "in network", "area": net})
	type res struct {
		Items []Brief
		Rest  int
	}
	shape := func(r res) string {
		var out []string
		for _, b := range r.Items {
			out = append(out, b.PlaceArea+"/"+b.ProjectTitle+": "+b.Title)
		}
		return strings.Join(out, " | ")
	}
	var r res
	robin.ok("GET", "/api/v1/engage?all=1&group=1", nil, &r)
	want := "Home/: in home | Work/: in work | Work › Network/: in network | Work › Network/Atlas reports: atlas 1 | " +
		"Work › Network/Fabric automated: fabric 2 | Work › Network/Fabric automated: fabric 1 | /: loose"
	if got := shape(r); got != want || r.Rest != 0 {
		t.Errorf("all, by place:\n got  %s\n want %s (rest %d)", got, want, r.Rest)
	}
	// The three most pressing (the overdue one first, then the oldest), then
	// put in their places.
	r = res{}
	robin.ok("GET", "/api/v1/engage?all=1&group=1&limit=3", nil, &r)
	if got, want := shape(r), "Home/: in home | Work › Network/Fabric automated: fabric 2 | /: loose"; got != want || r.Rest != 4 {
		t.Errorf("the top three:\n got  %s\n want %s (rest %d)", got, want, r.Rest)
	}
	// Without group it is the pressing order alone, as an assistant reads it.
	r = res{}
	robin.ok("GET", "/api/v1/engage?all=1", nil, &r)
	if len(r.Items) != 7 || r.Items[0].Title != "fabric 2" || r.Items[0].PlaceArea != "" {
		t.Errorf("ungrouped: first %q of %d", r.Items[0].Title, len(r.Items))
	}
}

// TestSwitch: a link can say where the other server's pages are; the title
// bar's jump comes from that. It is the user's own and only an address.
func TestSwitch(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	robin.ok("POST", "/api/v1/me/links", map[string]any{"name": "work"}, nil)
	var me struct {
		Switch []struct{ Name, URL string }
	}
	robin.ok("GET", "/api/v1/me", nil, &me)
	if len(me.Switch) != 0 {
		t.Fatalf("a link without an address is offered: %+v", me.Switch)
	}
	for _, bad := range []string{"javascript:alert(1)", "work.example", "ftp://work.example/"} {
		if code, _ := robin.do("PUT", "/api/v1/me/links/work", map[string]any{"web": bad}, nil); code != 400 {
			t.Errorf("address %q: %d, want 400", bad, code)
		}
	}
	robin.ok("PUT", "/api/v1/me/links/work", map[string]any{"web": " https://gtd.work.example/gtd/ "}, nil)
	robin.ok("GET", "/api/v1/me", nil, &me)
	if len(me.Switch) != 1 || me.Switch[0].Name != "work" || me.Switch[0].URL != "https://gtd.work.example/gtd/" {
		t.Errorf("the jump: %+v", me.Switch)
	}
	var other struct {
		Switch []struct{ Name, URL string }
	}
	s.login("jo").ok("GET", "/api/v1/me", nil, &other)
	if len(other.Switch) != 0 {
		t.Errorf("jo is offered robin's link: %+v", other.Switch)
	}
	robin.ok("PUT", "/api/v1/me/links/work", map[string]any{"web": ""}, nil)
	me.Switch = nil
	robin.ok("GET", "/api/v1/me", nil, &me)
	if len(me.Switch) != 0 {
		t.Errorf("after taking the address away: %+v", me.Switch)
	}
}

// TestLinkCount: two linked servers tell each other how many next actions
// the user has, whenever they talk. Each shows the other's number as a flag
// and on its jump to the other; only the number crosses.
func TestLinkCount(t *testing.T) {
	home, work := newSite(t), newSite(t)
	home.srv.BoxKey, work.srv.BoxKey = newBoxKey(), newBoxKey()
	h, w := home.login("robin"), work.login("robin")
	var wl struct{ Links []struct{ Token string } }
	w.ok("POST", "/api/v1/me/links", map[string]string{"name": "Personal"}, &wl)
	h.ok("POST", "/api/v1/me/links", map[string]string{"name": "work", "ssh": work.url, "token": wl.Links[0].Token}, nil)
	h.ok("PUT", "/api/v1/me/links/work", map[string]any{"web": "https://gtd.work.example/gtd/"}, nil)
	for _, title := range []string{"Sketch the exporter", "Review the change", "Write the spec"} {
		w.create("robin", map[string]any{"kind": "action", "title": title})
	}
	h.create("robin", map[string]any{"kind": "action", "title": "Renew the passport"})
	h.create("robin", map[string]any{"kind": "action", "state": "someday", "title": "Learn to juggle"})
	w.ok("POST", "/api/v1/capture", map[string]any{"text": "an unclarified thought at work"}, nil)
	w.ok("POST", "/api/v1/capture", map[string]any{"text": "and another"}, nil)
	if _, err := home.srv.SyncLinks(t.Context()); err != nil {
		t.Fatal(err)
	}
	flags := func(c *client) []Flag {
		var out struct{ Flags []Flag }
		c.ok("GET", "/api/v1/engage", nil, &out)
		return out.Flags
	}
	if got := flags(h); len(got) != 1 || got[0].Key != "link:work" || got[0].Count != 3 || got[0].Inbox != 2 || got[0].Text != "work" || got[0].URL != "https://gtd.work.example/gtd/engage" {
		t.Errorf("home's flag for work: %+v", got)
	}
	if got := flags(w); len(got) != 1 || got[0].Key != "link:personal" || got[0].Count != 1 || got[0].Inbox != 0 || got[0].Text != "Personal" || got[0].URL != "" {
		t.Errorf("work's flag for home: %+v", got)
	}
	var me struct {
		Switch []struct {
			Name string
			Next int
		}
	}
	h.ok("GET", "/api/v1/me", nil, &me)
	if len(me.Switch) != 1 || me.Switch[0].Next != 3 {
		t.Errorf("the jump on home: %+v", me.Switch)
	}
	// It follows: one action done at work, and the flag is gone at zero.
	var body string
	_, body = w.do("GET", "/api/v1/engage?all=1", nil, nil)
	if strings.Contains(body, "Renew the passport") {
		t.Error("work's list holds something of home's")
	}
	var list struct{ Items []Brief }
	w.ok("GET", "/api/v1/engage?all=1", nil, &list)
	for _, b := range list.Items {
		w.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": b.ID, "base_rev": b.Rev,
			"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	}
	if _, err := home.srv.SyncLinks(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The inbox there still holds two: the flag stays for them alone.
	if got := flags(h); len(got) != 1 || got[0].Count != 0 || got[0].Inbox != 2 {
		t.Errorf("after everything at work is done: %+v", got)
	}
	var in struct{ Captures []Brief }
	w.ok("GET", "/api/v1/inbox", nil, &in)
	for _, c := range in.Captures {
		var iv ItemView
		w.ok("GET", "/api/v1/items/"+c.ID, nil, &iv)
		w.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": c.ID, "base_rev": iv.Rev,
			"changes": []map[string]any{{"field": "state", "old": "inbox", "new": "trashed"}}}}}, nil)
	}
	if _, err := home.srv.SyncLinks(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := flags(h); len(got) != 0 {
		t.Errorf("with nothing left at work: %+v", got)
	}
}

// TestStats: the pile of work is counted from the history: what is among
// the next actions now, the day's fewest and most, and how long what left
// had stayed.
func TestStats(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	var ids []string
	for _, title := range []string{"one", "two", "three"} {
		ids = append(ids, robin.create("robin", map[string]any{"kind": "action", "title": title}))
	}
	note := robin.create("robin", map[string]any{"kind": "note", "title": "no action"})
	_ = note
	rev := func(id string) uint64 {
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		return iv.Rev
	}
	// One is done, one is put off: both leave; the third stays.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "transition", "item": ids[0], "base_rev": rev(ids[0]), "changes": []map[string]any{{"field": "state", "new": "done"}}},
		{"type": "patch", "item": ids[1], "base_rev": rev(ids[1]), "changes": []map[string]any{{"field": "defer_until", "new": "2099-01-01"}}}}}, nil)
	var out struct {
		Now  int
		Days []struct {
			Day                    string
			Min, Max, End, In, Out int
		}
		Stayed  struct{ N int }
		Open    struct{ N int }
		Buckets []struct{ N int }
		Range   int
	}
	robin.ok("GET", "/api/v1/stats?days=30", nil, &out)
	today := out.Days[len(out.Days)-1]
	if out.Now != 1 || out.Range != 30 || len(out.Days) != 30 || today.End != 1 || today.Max != 3 || today.Min != 0 || today.In != 3 || today.Out != 2 ||
		out.Stayed.N != 2 || out.Open.N != 1 || out.Buckets[0].N != 2 || out.Days[0].End != 0 {
		t.Errorf("stats: now %d, today %+v, stayed %d, open %d, buckets %+v", out.Now, today, out.Stayed.N, out.Open.N, out.Buckets)
	}
	// Asked again, only what was added since is read, and the answer is the
	// same picture plus the news: the third is done now.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "transition", "item": ids[2], "base_rev": rev(ids[2]), "changes": []map[string]any{{"field": "state", "new": "done"}}},
		{"type": "comment", "item": ids[2], "payload": map[string]string{"body": "a line changes nothing"}}}}, nil)
	robin.ok("GET", "/api/v1/stats?days=30", nil, &out)
	if today = out.Days[len(out.Days)-1]; out.Now != 0 || today.Out != 3 || today.In != 3 || out.Stayed.N != 3 || out.Open.N != 0 {
		t.Errorf("stats after more ops: now %d, today %+v, stayed %d", out.Now, today, out.Stayed.N)
	}
	// Another user's pile is their own.
	var other struct{ Now int }
	s.login("dana").ok("GET", "/api/v1/stats", nil, &other)
	if other.Now != 0 {
		t.Errorf("dana's pile: %d", other.Now)
	}
}

// TestParkingLot: a project that is set aside takes everything in it off the
// list of what to do now, without changing any of it; activated, it is all
// back. And an active project is given to an agent as one piece of work.
func TestParkingLot(t *testing.T) {
	s := newSite(t)
	anyAI(t, s, "robin")
	robin := s.login("robin")
	s.mcp("robin", store.ScopeMCP) // an assistant, labelled "assistant"
	proj := robin.create("robin", map[string]any{"kind": "project", "title": "Atlas: user admin features"})
	sub := robin.create("robin", map[string]any{"kind": "project", "title": "Groups", "parent": proj})
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Add user starts with read access", "project": proj})
	b := robin.create("robin", map[string]any{"kind": "action", "title": "Groups can be nested", "project": sub})
	free := robin.create("robin", map[string]any{"kind": "action", "title": "Call the harbour office"})
	engage := func() string {
		var out struct{ Items []struct{ ID string } }
		robin.ok("GET", "/api/v1/engage?all=1", nil, &out)
		ids := ""
		for _, x := range out.Items {
			ids += x.ID + " "
		}
		return ids
	}
	move := func(id, state string) {
		t.Helper()
		var iv ItemView
		robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
			{"type": "transition", "item": id, "base_rev": iv.Rev, "changes": []map[string]any{{"field": "state", "new": state}}}}}, nil)
	}
	if got := engage(); !strings.Contains(got, a) || !strings.Contains(got, b) || !strings.Contains(got, free) {
		t.Fatalf("before parking: %s", got)
	}
	move(proj, "someday")
	if got := engage(); strings.Contains(got, a) || strings.Contains(got, b) || !strings.Contains(got, free) {
		t.Errorf("parked, and still on the list (or the free one gone): %s", got)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+b, nil, &iv)
	if iv.State != core.StNext {
		t.Errorf("parking changed the action: %s", iv.State)
	}
	var list []struct {
		ID     string
		Parked bool
	}
	robin.ok("GET", "/api/v1/projects", nil, &list)
	for _, p := range list {
		if !p.Parked {
			t.Errorf("project %s is not marked as parked", p.ID)
		}
	}
	// "Not before" on a project holds for what is in it, sub-projects too,
	// and changes none of it.
	move(proj, "active")
	robin.ok("GET", "/api/v1/items/"+proj, nil, &iv)
	patch := func(field string, value any) {
		t.Helper()
		var pv ItemView
		robin.ok("GET", "/api/v1/items/"+proj, nil, &pv)
		robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
			{"type": "patch", "item": proj, "base_rev": pv.Rev, "changes": []map[string]any{{"field": field, "new": value}}}}}, nil)
	}
	patch("defer_until", "2099-01-01")
	if got := engage(); strings.Contains(got, a) || strings.Contains(got, b) || !strings.Contains(got, free) {
		t.Errorf("the project is put off, and its actions are on the list: %s", got)
	}
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.DeferUntil != "" || iv.State != core.StNext {
		t.Errorf("putting the project off changed its action: %+v", iv.Item)
	}
	patch("defer_until", nil)
	if got := engage(); !strings.Contains(got, a) || !strings.Contains(got, b) {
		t.Errorf("the project's date taken off: %s", got)
	}
	move(proj, "someday")
	// Parked, it is not given to an agent; activated, it is: one action in it
	// that waits for the agent.
	if code, _ := robin.do("POST", "/api/v1/items/"+proj+"/to-agent", map[string]string{"agent": "assistant"}, nil); code != 400 {
		t.Errorf("a parked project was given to an agent: %d", code)
	}
	move(proj, "active")
	if got := engage(); !strings.Contains(got, a) || !strings.Contains(got, b) {
		t.Errorf("activated: %s", got)
	}
	if code, _ := robin.do("POST", "/api/v1/items/"+proj+"/to-agent", map[string]string{"agent": "nobody"}, nil); code != 400 {
		t.Errorf("given to an agent that is none: %d", code)
	}
	var made struct{ ID, Agent string }
	robin.ok("POST", "/api/v1/items/"+proj+"/to-agent", map[string]string{"agent": "Assistant"}, &made)
	robin.ok("GET", "/api/v1/items/"+made.ID, nil, &iv)
	if iv.Kind != core.KindAction || iv.State != core.StWaiting || iv.WaitingOn != "assistant" || iv.Project != proj ||
		iv.Title != "Work through: Atlas: user admin features" || !strings.Contains(iv.Body, "[["+proj+"]]") {
		t.Errorf("the piece of work: %+v %q", iv.Item, iv.Body)
	}
}
