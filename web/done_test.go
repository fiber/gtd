package web

import (
	"strings"
	"testing"
	"time"
)

// TestDoneOverHTTP: the retrospective lists what was finished in the period
// by project, on the day it was finished, with filters; other people's
// spaces are not in it.
func TestDoneOverHTTP(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC) // a Monday
	s.st.Now = func() time.Time { return now }
	robin, dana, jo := s.login("robin"), s.login("dana"), s.login("jo")
	finish := func(c *client, space, id, state string) {
		t.Helper()
		var iv ItemView
		c.ok("GET", "/api/v1/items/"+id, nil, &iv)
		c.ok("POST", "/api/v1/ops", map[string]any{"space": space, "ops": []map[string]any{{"type": "transition", "item": id, "base_rev": iv.Rev,
			"changes": []map[string]any{{"field": "state", "new": state}}}}}, nil)
	}
	area := robin.create("robin", map[string]any{"kind": "area", "title": "Home"})
	house := robin.create("robin", map[string]any{"kind": "project", "title": "House painted", "area": area})
	sub := robin.create("robin", map[string]any{"kind": "project", "title": "Paint bought", "parent": house})
	a1 := robin.create("robin", map[string]any{"kind": "action", "title": "Pick the colour", "project": house})
	a2 := robin.create("robin", map[string]any{"kind": "action", "title": "Order the paint", "project": sub})
	a3 := robin.create("robin", map[string]any{"kind": "action", "title": "Renew the passport"})
	a4 := robin.create("robin", map[string]any{"kind": "action", "title": "Learn to juggle"})
	old := robin.create("robin", map[string]any{"kind": "action", "title": "Long ago"})
	n1 := robin.create("net", map[string]any{"kind": "action", "title": "Patch the switch", "owner": "dana"})
	j1 := jo.create("jo", map[string]any{"kind": "action", "title": "Jo's own"})
	finish(robin, "robin", old, "done")
	now = now.AddDate(0, 0, 20) // Sunday three weeks on
	finish(robin, "robin", a1, "done")
	now = now.AddDate(0, 0, 3)
	finish(robin, "robin", a2, "done")
	finish(robin, "robin", sub, "done")
	finish(robin, "robin", a3, "done")
	finish(robin, "robin", a4, "dropped")
	finish(dana, "net", n1, "done")
	finish(jo, "jo", j1, "done")
	now = now.AddDate(0, 0, 1)
	// Touching a finished action later does not move its day.
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a1, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": a1, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "body", "new": "A note added afterwards."}}}}}, nil)

	type res struct {
		From, To      string
		Done, Dropped int
		Weeks         []struct {
			Start string
			N     int
		}
		Groups  []DoneGroup
		Options struct {
			Projects, Areas, Spaces []Named
			Who                     []string
		}
	}
	shape := func(r res) string {
		var out []string
		for _, g := range r.Groups {
			line := g.Title
			if g.Finished != nil {
				line += "!"
			}
			line += ":"
			for _, it := range g.Items {
				line += " " + it.Title + "/" + it.State + "/" + it.By + "@" + it.At.Format("01-02")
			}
			out = append(out, line)
		}
		return strings.Join(out, " | ")
	}
	var r res
	robin.ok("GET", "/api/v1/done", nil, &r)
	if got, want := shape(r), "Paint bought!: Order the paint/done/robin@11-25 | House painted: Pick the colour/done/robin@11-22 | : Renew the passport/done/robin@11-25 Patch the switch/done/dana@11-25"; got != want {
		t.Errorf("14 days:\n got  %s\n want %s", got, want)
	}
	if r.From != "2026-11-13" || r.To != "2026-11-26" || r.Done != 5 || r.Dropped != 0 || len(r.Weeks) != 3 ||
		r.Weeks[1].Start != "2026-11-16" || r.Weeks[1].N != 1 || r.Weeks[2].N != 4 || len(r.Options.Who) != 2 {
		t.Errorf("head: %s to %s, %d done %d dropped, weeks %+v, who %v", r.From, r.To, r.Done, r.Dropped, r.Weeks, r.Options.Who)
	}
	for query, want := range map[string]string{
		"days=2":                        "Paint bought!: Order the paint/done/robin@11-25 | : Renew the passport/done/robin@11-25 Patch the switch/done/dana@11-25",
		"project=" + house:              "Paint bought!: Order the paint/done/robin@11-25 | House painted: Pick the colour/done/robin@11-22",
		"project=" + sub:                "Paint bought!: Order the paint/done/robin@11-25",
		"area=" + area:                  "Paint bought!: Order the paint/done/robin@11-25 | House painted: Pick the colour/done/robin@11-22",
		"space=net":                     ": Patch the switch/done/dana@11-25",
		"who=dana":                      ": Patch the switch/done/dana@11-25",
		"days=2&dropped=1&who=robin":    "Paint bought!: Order the paint/done/robin@11-25 | : Renew the passport/done/robin@11-25 Learn to juggle/dropped/robin@11-25",
		"from=2026-11-01&to=2026-11-03": ": Long ago/done/robin@11-02",
	} {
		var r res
		robin.ok("GET", "/api/v1/done?"+query, nil, &r)
		if got := shape(r); got != want {
			t.Errorf("%s:\n got  %s\n want %s", query, got, want)
		}
	}
	for _, bad := range []string{"days=0", "days=x", "from=2026-11-03&to=2026-11-01", "from=2026-11-03"} {
		if code, _ := robin.do("GET", "/api/v1/done?"+bad, nil, nil); code != 400 {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	var mine res
	jo.ok("GET", "/api/v1/done", nil, &mine)
	if got := shape(mine); got != ": Jo's own/done/jo@11-25" {
		t.Errorf("jo sees: %s", got)
	}
}

// TestCoach: hints about a title come with the item unless the user turned
// them off; the wording check asks the model only where the item may go.
func TestCoach(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Kitchen"})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if len(iv.Hints) != 1 || iv.Hints[0] != "one_word" {
		t.Errorf("hints: %v", iv.Hints)
	}
	var me struct {
		User struct{ Coach bool }
	}
	robin.ok("GET", "/api/v1/me", nil, &me)
	if !me.User.Coach {
		t.Error("hints are off for a new user")
	}
	robin.ok("PUT", "/api/v1/me", map[string]any{"coach": false}, nil)
	iv = ItemView{}
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	robin.ok("GET", "/api/v1/me", nil, &me)
	if len(iv.Hints) != 0 || me.User.Coach {
		t.Errorf("turned off: hints %v, coach %v", iv.Hints, me.User.Coach)
	}

	if code, body := robin.do("POST", "/api/v1/items/"+a+"/wording", map[string]any{}, nil); code != 400 || !strings.Contains(body, "ai.off") {
		t.Errorf("without a backend: %d %s", code, body)
	}
	m := &model{answer: "FITS: no\nWHY: A topic, not a step.\nTITLE: Measure the kitchen"}
	s.srv.AI = m
	if code, _ := robin.do("POST", "/api/v1/items/"+a+"/wording", map[string]any{}, nil); code != 403 || m.calls() != 0 {
		t.Errorf("a space that does not allow the model: %d, %d calls", code, m.calls())
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	var w struct {
		Fits       bool
		Why, Title string
	}
	robin.ok("POST", "/api/v1/items/"+a+"/wording", map[string]any{}, &w)
	if w.Fits || w.Title != "Measure the kitchen" || w.Why == "" || m.calls() != 1 {
		t.Errorf("wording: %+v, %d calls", w, m.calls())
	}
	robin.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.Title != "Kitchen" {
		t.Errorf("the check changed the title to %q", iv.Title)
	}
	note := robin.create("robin", map[string]any{"kind": "note", "title": "N"})
	if code, _ := robin.do("POST", "/api/v1/items/"+note+"/wording", map[string]any{}, nil); code != 400 {
		t.Errorf("a note: %d", code)
	}
	if code, _ := s.login("jo").do("POST", "/api/v1/items/"+a+"/wording", map[string]any{}, nil); code != 404 {
		t.Errorf("someone else: %d", code)
	}
}
