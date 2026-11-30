package web

import (
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// restrictSite is a site with items of every tier in robin's own space,
// whose AI setting is "any", so that only marks, the project and the
// protected terms restrict anything.
type restrictSite struct {
	*site
	t     *testing.T
	robin *client
	ids   map[string]string // by a short name
}

func newRestrictSite(t *testing.T) *restrictSite {
	s := newSite(t)
	robin := s.login("robin")
	anyAI(t, s, "robin")
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	robin.ok("PUT", "/api/v1/spaces/robin/people", map[string]any{"people": []string{"Kim"}}, nil)
	robin.ok("PUT", "/api/v1/spaces/robin/terms", map[string]any{"terms": []string{"Northwind", "NW-4711"}, "tier": "no_ai"}, nil)
	rs := &restrictSite{s, t, robin, map[string]string{}}
	mk := func(name string, fields map[string]any) {
		rs.ids[name] = robin.create("robin", fields)
	}
	mk("open", map[string]any{"kind": "action", "title": "Water the plants"})
	mk("local", map[string]any{"kind": "action", "title": "Draft the offer", "restrict": "local"})
	mk("noai", map[string]any{"kind": "action", "title": "Salary talk", "restrict": "no_ai", "state": "waiting", "waiting_on": "Lee Example", "context": "agenda:Kim"})
	mk("private", map[string]any{"kind": "action", "title": "Sealed matter", "body": "the hidden plan", "restrict": "private"})
	mk("project", map[string]any{"kind": "project", "title": "Data store", "restrict": "local"})
	mk("inherits", map[string]any{"kind": "action", "title": "Check the import", "project": rs.ids["project"]})
	mk("term", map[string]any{"kind": "action", "title": "Call Northwind back"})
	return rs
}

func (rs *restrictSite) item(id string) ItemView {
	rs.t.Helper()
	var iv ItemView
	rs.robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	return iv
}

func (rs *restrictSite) patch(id string, changes map[string]any) (int, string) {
	rs.t.Helper()
	var list []map[string]any
	for field, value := range changes {
		list = append(list, map[string]any{"field": field, "new": value})
	}
	return rs.robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": id, "base_rev": rs.item(id).Rev, "changes": list}}}, nil)
}

// TestRestrictionOnPages: the tier that holds, its name and its reason in
// words, the chip in lists, and what the Privacy switch hides.
func TestRestrictionOnPages(t *testing.T) {
	rs := newRestrictSite(t)
	for name, want := range map[string]struct {
		tier, label, reason string
		chip                bool
	}{
		"open":     {"", "Cloud AI allowed", "", false},
		"local":    {"local", "Local AI only", "", true},
		"noai":     {"no_ai", "No AI", "", true},
		"private":  {"private", "No sharing", "", true},
		"project":  {"local", "Local AI only", "", true},
		"inherits": {"local", "Local AI only", "Local AI only, because of the project Data store", true},
		"term":     {"no_ai", "No AI", "No AI, because it mentions Northwind", true},
	} {
		iv := rs.item(rs.ids[name])
		r := iv.Restriction
		if r == nil || r.Tier != want.tier || r.Label != want.label || r.Reason != want.reason || len(r.Options) != 4 {
			t.Errorf("%s: restriction %+v", name, r)
		}
		if iv.Veil != (want.tier != "") || iv.PIN != (want.tier == "private") {
			t.Errorf("%s: veil %v, pin %v", name, iv.Veil, iv.PIN)
		}
	}
	// Lists: the tier, the chip and the veil on every entry.
	var all []Brief
	rs.robin.ok("GET", "/api/v1/items?kind=action&space=robin", nil, &all)
	seen := 0
	for _, b := range all {
		for name, id := range rs.ids {
			if id != b.ID {
				continue
			}
			seen++
			want := map[string]string{"open": "", "local": "local", "noai": "no_ai", "private": "private", "inherits": "local", "term": "no_ai"}[name]
			if b.Tier != want || b.TierChip != (want != "") || b.Veil != (want != "") {
				t.Errorf("%s in a list: tier %q chip %v veil %v", name, b.Tier, b.TierChip, b.Veil)
			}
		}
	}
	if seen != 6 {
		t.Fatalf("found %d of the 6 actions in the list", seen)
	}
	// The space's own setting restricts everything in it, quietly: no chip
	// and no veil under the Privacy switch (that is for what was restricted
	// for itself); the reason is said on the page.
	shared := rs.robin.create("net", map[string]any{"kind": "action", "title": "A shared thing", "owner": "robin"})
	if iv := rs.item(shared); iv.Restriction.Tier != "local" || iv.Restriction.Reason != "Local AI only, because of the default under Settings › AI and what may leave" || iv.Veil {
		t.Errorf("an item of a space that says local: %+v", iv.Restriction)
	}
	var sharedList []Brief
	rs.robin.ok("GET", "/api/v1/items?kind=action&space=net", nil, &sharedList)
	for _, b := range sharedList {
		if b.ID == shared && (b.TierChip || b.Veil || b.Tier != "local" || b.TierWhy != core.WhySpace) {
			t.Errorf("the shared item in a list: %+v", b)
		}
	}
	// Marks are checked: values, kinds, members.
	if code, body := rs.patch(rs.ids["open"], map[string]any{"restrict": "secret"}); code != 400 {
		t.Errorf("an unknown tier: %d %s", code, body)
	}
	area := rs.robin.create("robin", map[string]any{"kind": "area", "title": "Work"})
	if code, body := rs.patch(area, map[string]any{"restrict": "private"}); code != 400 {
		t.Errorf("an area behind the PIN: %d %s", code, body)
	}
	// Protected terms: members only, checked.
	jo := rs.login("jo")
	if code, _ := jo.do("PUT", "/api/v1/spaces/net/terms", map[string]any{"terms": []string{"Acme"}}, nil); code != 404 {
		t.Errorf("a non-member set protected terms: %d", code)
	}
	for _, bad := range []map[string]any{{"terms": []string{"x"}}, {"terms": []string{"Acme"}, "tier": "open"}, {"terms": []string{strings.Repeat("y", 81)}}} {
		if code, _ := rs.robin.do("PUT", "/api/v1/spaces/net/terms", bad, nil); code != 400 {
			t.Errorf("protected terms %v: %d", bad, code)
		}
	}
	var me struct {
		Spaces []struct {
			ID        string
			Terms     []string
			TermsTier string `json:"terms_tier"`
		}
	}
	rs.robin.ok("GET", "/api/v1/me", nil, &me)
	for _, sp := range me.Spaces {
		if sp.ID == "robin" && (strings.Join(sp.Terms, ",") != "Northwind,NW-4711" || sp.TermsTier != "no_ai") {
			t.Errorf("/me: the space's terms: %+v", sp)
		}
	}
}

// TestRestrictionAndAI: gtd's own AI requests ask the gate item by item,
// with a cloud model and with one on our own machines.
func TestRestrictionAndAI(t *testing.T) {
	rs := newRestrictSite(t)
	robin := rs.robin
	note := func(title, body string, more map[string]any) string {
		f := map[string]any{"kind": "note", "title": title, "body": body}
		for k, v := range more {
			f[k] = v
		}
		return robin.create("robin", f)
	}
	plain := note("Plain minutes", "Robin sends the photos.", nil)
	local := note("Offer minutes", "Robin drafts the offer.", map[string]any{"restrict": "local"})
	inProject := note("Import minutes", "Robin checks the import.", map[string]any{"state": "filed", "project": rs.ids["project"]})
	named := note("Customer minutes", "Northwind wants a discount.", nil)
	none := note("Salary minutes", "Robin asks for more.", map[string]any{"restrict": "no_ai"})
	lines := func(id string) (int, string) {
		return robin.do("POST", "/api/v1/items/"+id+"/tasklines", map[string]any{}, nil)
	}
	sent := func(m *model, words ...string) string {
		m.mu.Lock()
		defer m.mu.Unlock()
		all := strings.Join(m.asked, "\n")
		for _, w := range words {
			if strings.Contains(all, w) {
				return w
			}
		}
		return ""
	}

	// A cloud model: only what is open goes.
	cloud := &model{answer: "[]"}
	rs.srv.AI = cloud
	if code, body := lines(plain); code != 200 {
		t.Errorf("an open note with a cloud model: %d %s", code, body)
	}
	for id, want := range map[string]string{
		local:     "Local AI only. It does not go to a cloud AI, assistant or agent.",
		inProject: "Local AI only, because of the project Data store. It does not go to a cloud AI",
		named:     "No AI, because it mentions Northwind. It does not go to a cloud AI",
		none:      "No AI. It does not go to a cloud AI",
	} {
		if code, body := lines(id); code != 403 || !strings.Contains(body, want) {
			t.Errorf("a restricted note with a cloud model: %d %s, want %q", code, body, want)
		}
	}
	if w := sent(cloud, "offer", "import", "Northwind", "asks for more"); w != "" || cloud.calls() != 1 {
		t.Fatalf("the cloud model was sent %q (%d calls)", w, cloud.calls())
	}
	// Requests over many items leave out and count.
	var labels struct{ Skipped int }
	robin.ok("POST", "/api/v1/engage/suggest", map[string]any{}, &labels)
	if w := sent(cloud, "Draft the offer", "Salary talk", "Sealed matter", "Check the import", "Northwind", "Data store"); w != "" {
		t.Errorf("Engage's labels sent %q to the cloud model", w)
	}
	if sent(cloud, "Water the plants") == "" || labels.Skipped != 4 { // local, private, the project's action, the term's; the waiting one is no next action
		t.Errorf("Engage's labels: skipped %d, asked %q", labels.Skipped, cloud.asked)
	}
	var steps struct{ Skipped int }
	if code, body := robin.do("POST", "/api/v1/projects/"+rs.ids["project"]+"/steps", map[string]any{}, nil); code != 403 || !strings.Contains(body, "Local AI only") {
		t.Errorf("steps of a restricted project with a cloud model: %d %s", code, body)
	}
	openProject := robin.create("robin", map[string]any{"kind": "project", "title": "Garden"})
	robin.create("robin", map[string]any{"kind": "action", "title": "Buy seeds", "project": openProject})
	robin.create("robin", map[string]any{"kind": "action", "title": "Pay the gardener in cash", "project": openProject, "restrict": "no_ai"})
	robin.ok("POST", "/api/v1/projects/"+openProject+"/steps", map[string]any{}, &steps)
	if steps.Skipped != 1 || sent(cloud, "gardener") != "" || sent(cloud, "Buy seeds") == "" {
		t.Errorf("steps of an open project with one restricted action: skipped %d", steps.Skipped)
	}
	var prep struct{ Skipped, Proposed int }
	robin.ok("POST", "/api/v1/review/prep", map[string]any{}, &prep)
	if w := sent(cloud, "Salary talk", "Lee Example"); w != "" {
		t.Errorf("the review briefing sent %q", w)
	}
	// The inbox fast lane: a capture is judged by its own mark and the terms.
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "Buy milk"}, nil)
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "Ask about contract NW-4711"}, nil)
	var inbox struct{ Done, Skipped, Failed, Left int }
	cloud.answer = `{"kind":"action","action":"Buy milk","context":"errands"}`
	robin.ok("POST", "/api/v1/inbox/suggest", map[string]any{}, &inbox)
	cloud.answer = "[]"
	if inbox.Skipped != 1 || sent(cloud, "NW-4711") != "" || sent(cloud, "Buy milk") == "" {
		t.Errorf("the inbox fast lane: %+v", inbox)
	}
	if w := sent(cloud, "Data store"); w != "" {
		t.Errorf("Clarify's proposal told the cloud model the title of a restricted project")
	}

	// A model on our own machines: local goes, no AI does not.
	own := &model{local: true, answer: "[]"}
	rs.srv.AI = own
	for _, id := range []string{plain, local, inProject} {
		if code, body := lines(id); code != 200 {
			t.Errorf("a note a local model may read: %d %s", code, body)
		}
	}
	for id, want := range map[string]string{named: "No AI, because it mentions Northwind. It does not go to any AI", none: "No AI. It does not go to any AI"} {
		if code, body := lines(id); code != 403 || !strings.Contains(body, want) {
			t.Errorf("a no-AI note with a local model: %d %s", code, body)
		}
	}
	robin.ok("POST", "/api/v1/engage/suggest", map[string]any{}, &labels)
	if w := sent(own, "Sealed matter", "Northwind", "asks for more", "Salary talk"); w != "" {
		t.Errorf("the local model was sent %q", w)
	}
	if sent(own, "Draft the offer") == "" || sent(own, "Check the import") == "" || labels.Skipped != 3 { // no sharing, the term's, the gardener's
		t.Errorf("Engage's labels with a local model: skipped %d", labels.Skipped)
	}
	// German, for a German reader.
	jo := rs.login("jo")
	joNote := jo.create("jo", map[string]any{"kind": "note", "title": "Notiz", "body": "Text", "restrict": "no_ai"})
	if code, body := jo.do("POST", "/api/v1/items/"+joNote+"/tasklines", map[string]any{}, nil); code != 403 || !strings.Contains(body, "Keine KI") {
		t.Errorf("the refusal in German: %d %s", code, body)
	}
}

// TestRestrictionAndAssistants: what an assistant's token may not read shows
// as a redacted entry, in its place, and says nothing of the content.
func TestRestrictionAndAssistants(t *testing.T) {
	rs := newRestrictSite(t)
	robin := rs.robin
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": rs.ids["noai"], "payload": map[string]string{"body": "raise it in March"}}}}, nil)
	robin.create("robin", map[string]any{"kind": "note", "title": "Salary numbers", "body": "ninety thousand", "restrict": "no_ai"})
	robin.create("robin", map[string]any{"kind": "note", "title": "Garden plan", "body": "tulips in the front"})
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "Northwind wants an answer"}, nil)
	cloud, local := rs.cloudMCP("robin"), rs.mcp("robin", store.ScopeMCP)
	// What a cloud assistant must never be told, in any answer.
	secrets := []string{"Draft the offer", "Salary talk", "Sealed matter", "hidden plan", "Check the import", "Data store", "Northwind", "Lee Example",
		"agenda:Kim", "raise it in March", "Salary numbers", "ninety thousand"}
	calls := []struct {
		tool string
		args map[string]any
		list string
	}{
		{"list_inbox", map[string]any{}, "items"},
		{"list_next_actions", map[string]any{"all": true}, "items"},
		{"list_next_actions", map[string]any{}, "items"},
		{"list_waiting_for", map[string]any{}, "items"},
		{"list_projects", map[string]any{}, "items"},
		{"list_notes", map[string]any{}, "notes"},
		{"list_agent_work", map[string]any{}, "work"},
		{"get_item", map[string]any{"id": rs.ids["noai"]}, ""},
		{"get_item", map[string]any{"id": rs.ids["inherits"]}, ""},
		{"get_item", map[string]any{"id": rs.ids["private"]}, ""},
		{"get_project", map[string]any{"id": rs.ids["project"]}, ""},
		{"search", map[string]any{"query": "Salary"}, "hits"},
		{"search", map[string]any{"query": "plan"}, "hits"},
		{"list_notes", map[string]any{"query": "thousand"}, "notes"},
		{"list_notes", map[string]any{"query": "Salary"}, "notes"},
		{"list_next_actions", map[string]any{"context": []string{"agenda:Kim"}, "all": true}, "items"},
		{"list_waiting_for", map[string]any{"on": "Lee Example"}, "items"},
	}
	for _, c := range calls {
		out, text, failed, _ := cloud.call(c.tool, c.args)
		if failed {
			t.Errorf("%s %v failed: %s", c.tool, c.args, text)
			continue
		}
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("%s %v tells a cloud assistant %q: %s", c.tool, c.args, secret, text)
			}
		}
		// Lists that are not searches: the same entries, in the same order,
		// as an assistant that may read them gets.
		if c.list != "" && c.tool != "search" && c.args["query"] == nil && c.args["on"] == nil && c.args["context"] == nil {
			theirs := local.ok(c.tool, c.args)
			a, _ := out[c.list].([]any)
			b, _ := theirs[c.list].([]any)
			if len(a) != len(b) {
				t.Errorf("%s %v: %d entries for the cloud assistant, %d for the local one", c.tool, c.args, len(a), len(b))
				continue
			}
			for i := range a {
				if a[i].(map[string]any)["id"] != b[i].(map[string]any)["id"] {
					t.Errorf("%s %v: entry %d is another item", c.tool, c.args, i)
				}
			}
		}
	}
	// A redacted entry: the placeholder, the tier, state and dates; no name.
	got := cloud.ok("get_item", map[string]any{"id": rs.ids["noai"]})
	if got["title"] != redactedTitle || got["restricted"] != "no_ai" || got["state"] != "waiting" || got["waiting_on"] != nil || got["context"] != nil ||
		got["text"] != nil || len(got["thread"].([]any)) != 0 || !strings.Contains(got["note"].(string), "keeps the content") {
		t.Errorf("a redacted item: %v", got)
	}
	if got := cloud.ok("get_project", map[string]any{"id": rs.ids["project"]}); got["title"] != redactedTitle || got["restricted"] != "local" || got["actions"] != nil {
		t.Errorf("a redacted project: %v", got)
	}
	// The project's title goes with the project: its action is redacted and
	// names no project; an open action of an open project keeps its title.
	if got := cloud.ok("get_item", map[string]any{"id": rs.ids["inherits"]}); got["project"] != nil || got["restricted"] != "local" {
		t.Errorf("the action of a restricted project: %v", got)
	}
	if got := cloud.ok("get_item", map[string]any{"id": rs.ids["open"]}); got["title"] != "Water the plants" || got["restricted"] != nil {
		t.Errorf("an open item: %v", got)
	}
	// Searching never finds what is withheld, by title or by text.
	for _, q := range []string{"Salary", "offer", "hidden", "Northwind"} {
		if hits := cloud.ok("search", map[string]any{"query": q})["hits"].([]any); len(hits) != 0 {
			t.Errorf("a cloud assistant's search for %q: %v", q, hits)
		}
	}
	if hits := cloud.ok("search", map[string]any{"query": "tulips"})["hits"].([]any); len(hits) != 1 {
		t.Errorf("a cloud assistant's search for an open note: %v", hits)
	}
	// It cannot write into what it cannot read; reporting and capturing go on.
	if _, text, failed, _ := cloud.call("comment", map[string]any{"item_id": rs.ids["noai"], "text": "hello"}); !failed || !strings.Contains(text, "cannot comment") {
		t.Errorf("a comment on a redacted item: %s", text)
	}
	cloud.ok("comment", map[string]any{"item_id": rs.ids["open"], "text": "hello"})
	cloud.ok("capture", map[string]any{"text": "A follow-up"})
	cloud.ok("report", map[string]any{"agent": "helper", "session": "s1", "status": "working", "message": "Started."})

	// An assistant on our own machines reads what is local, and no more.
	text := func(c *mcpClient, tool string, args map[string]any) string {
		_, text, _, _ := c.call(tool, args)
		return text
	}
	all := text(local, "list_next_actions", map[string]any{"all": true}) + text(local, "list_waiting_for", map[string]any{}) + text(local, "list_notes", map[string]any{})
	for _, visible := range []string{"Draft the offer", "Check the import", "Data store"} {
		if !strings.Contains(all, visible) {
			t.Errorf("a local assistant does not see %q", visible)
		}
	}
	for _, secret := range []string{"Salary talk", "Sealed matter", "Northwind", "Lee Example", "Salary numbers"} {
		if strings.Contains(all, secret) {
			t.Errorf("a local assistant is told %q", secret)
		}
	}
	if got := local.ok("get_item", map[string]any{"id": rs.ids["private"]}); got["title"] != redactedTitle || got["restricted"] != "private" {
		t.Errorf("no sharing for a local assistant: %v", got)
	}
	// The flag is the token's: set when it is made or afterwards, by its owner.
	var made struct {
		ID    string
		Local bool
	}
	robin.ok("POST", "/api/v1/me/tokens", map[string]any{"label": "ours", "scopes": []string{"mcp"}, "local": true}, &made)
	if !made.Local {
		t.Error("a token made as local is not")
	}
	id := made.ID
	made.Local = false
	robin.ok("PUT", "/api/v1/me/tokens/"+id, map[string]any{"local": false}, &made)
	if made.Local {
		t.Error("the token is still local")
	}
	// A note that is only confidential keeps what it had: its title.
	conf := robin.create("robin", map[string]any{"kind": "note", "title": "Tax matters", "body": "the number"})
	if code, body := rs.patch(conf, map[string]any{"confidential": true}); code != 200 {
		t.Fatalf("marking confidential: %d %s", code, body)
	}
	if got := cloud.ok("get_item", map[string]any{"id": conf}); got["title"] != "Tax matters" || strings.Contains(got["text"].(string), "number") {
		t.Errorf("a confidential note for an assistant: %v", got)
	}
}

// TestRestrictionAndLinks: handing over, sending and moving ask the gate
// before anything changes.
func TestRestrictionAndLinks(t *testing.T) {
	rs := newRestrictSite(t)
	robin := rs.robin
	type linkList struct {
		Links []struct {
			Name, Token  string
			Agent, Local bool
		}
	}
	token := map[string]string{}
	for _, name := range []string{"helper", "our-helper", "kim-server"} {
		var links linkList
		robin.ok("POST", "/api/v1/me/links", map[string]string{"name": name}, &links)
		for _, l := range links.Links {
			if l.Name == name {
				token[name], _ = splitCode(l.Token)
			}
		}
	}
	outbox := func(name, query string) string {
		_, body := linkCall(t, rs.site, token[name], "GET", "/api/v1/outbox"+query, nil)
		return body
	}
	outbox("helper", "?agent=1") // the runners have come: these two are agents' links
	outbox("our-helper", "?agent=1")
	var links linkList
	robin.ok("PUT", "/api/v1/me/links/our-helper", map[string]any{"local": true}, &links)
	for _, l := range links.Links {
		if want := map[string][2]bool{"helper": {true, false}, "our-helper": {true, true}, "kim-server": {false, false}}[l.Name]; [2]bool{l.Agent, l.Local} != want {
			t.Errorf("link %s: agent %v local %v", l.Name, l.Agent, l.Local)
		}
	}
	hand := func(name, link string) (int, string) {
		return robin.do("POST", "/api/v1/items/"+rs.ids[name]+"/handover", map[string]string{"link": link}, nil)
	}
	refused := func(name, link, want string) {
		t.Helper()
		before := rs.item(rs.ids[name])
		if code, body := hand(name, link); code != 403 || !strings.Contains(body, want) {
			t.Errorf("handing %s to %s: %d %s, want %q", name, link, code, body, want)
		}
		if after := rs.item(rs.ids[name]); after.State != before.State || after.WaitingOn != before.WaitingOn || after.Rev != before.Rev {
			t.Errorf("a refused hand-over changed %s: %s, waiting on %q", name, after.State, after.WaitingOn)
		}
	}
	// A cloud agent gets only what is open; a local one also what is local;
	// a person's server everything but "no sharing".
	refused("local", "helper", "Local AI only. It does not go to a cloud AI")
	refused("inherits", "helper", "because of the project Data store")
	refused("term", "helper", "because it mentions Northwind")
	refused("term", "our-helper", "It does not go to any AI")
	refused("private", "our-helper", "No sharing. It stays with you")
	refused("private", "kim-server", "No sharing. It stays with you")
	for _, c := range [][2]string{{"open", "helper"}, {"local", "our-helper"}, {"term", "kim-server"}} {
		if code, body := hand(c[0], c[1]); code != 200 {
			t.Errorf("handing %s to %s: %d %s", c[0], c[1], code, body)
		}
	}
	if body := outbox("helper", ""); !strings.Contains(body, "Water the plants") {
		t.Errorf("the cloud agent's outbox: %s", body)
	}
	// Restricted after it was queued: it waits here.
	if code, body := rs.patch(rs.ids["open"], map[string]any{"restrict": "no_ai"}); code != 200 {
		t.Fatalf("marking the handed item: %d %s", code, body)
	}
	if body := outbox("helper", ""); strings.Contains(body, "Water the plants") {
		t.Errorf("an item restricted after it was queued still goes out: %s", body)
	}
	// "Waiting for: <an agent>" hands over, so it asks the same gate first.
	second := robin.create("robin", map[string]any{"kind": "action", "title": "Draft the second offer", "restrict": "local"})
	if code, body := rs.patch(second, map[string]any{"waiting_on": "helper"}); code != 403 || !strings.Contains(body, "Local AI only") {
		t.Errorf("waiting for a cloud agent with a local item: %d %s", code, body)
	}
	if iv := rs.item(second); iv.WaitingOn != "" || iv.State != core.StNext {
		t.Errorf("the refused item: %s, waiting on %q", iv.State, iv.WaitingOn)
	}
	if code, body := rs.patch(second, map[string]any{"waiting_on": "our-helper"}); code != 200 {
		t.Errorf("waiting for a local agent with a local item: %d %s", code, body)
	}
	if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create",
		"payload": map[string]any{"kind": "action", "title": "Ask Northwind", "state": "waiting", "waiting_on": "helper"}}}}, nil); code != 403 || !strings.Contains(body, "Northwind") {
		t.Errorf("creating an action that waits for a cloud agent and names a term: %d %s", code, body)
	}
	// A person's name that is no agent's is just a name.
	third := robin.create("robin", map[string]any{"kind": "action", "title": "Draft the third offer", "restrict": "no_ai"})
	if code, body := rs.patch(third, map[string]any{"waiting_on": "kim-server"}); code != 200 {
		t.Errorf("waiting for a person: %d %s", code, body)
	}

	// The capture box's "send to": judged by the text.
	if code, body := robin.do("POST", "/api/v1/capture", map[string]any{"text": "Northwind called", "link": "helper"}, nil); code != 403 || !strings.Contains(body, "Northwind") {
		t.Errorf("sending a capture that names a term to a cloud agent: %d %s", code, body)
	}
	if code, body := robin.do("POST", "/api/v1/capture", map[string]any{"text": "Northwind called", "link": "kim-server"}, nil); code != 200 {
		t.Errorf("sending it to a person: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/terms", map[string]any{"terms": []string{"Northwind"}, "tier": "private"}, nil)
	if code, body := robin.do("POST", "/api/v1/capture", map[string]any{"text": "Northwind called again", "link": "kim-server"}, nil); code != 403 || !strings.Contains(body, "It stays with you") {
		t.Errorf("sending a capture that is no sharing by a term: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/terms", map[string]any{"terms": []string{"Northwind"}, "tier": "no_ai"}, nil)

	// Moving to another space is sharing.
	move := func(id string) (int, string) {
		return robin.do("POST", "/api/v1/items/"+id+"/move", map[string]any{"space": "net", "confirm": true}, nil)
	}
	if code, body := move(rs.ids["private"]); code != 403 || !strings.Contains(body, "No sharing. It stays with you") {
		t.Errorf("moving a no-sharing item: %d %s", code, body)
	}
	if iv := rs.item(rs.ids["private"]); iv.Space != "robin" {
		t.Errorf("the no-sharing item is in %s", iv.Space)
	}
	sealed := robin.create("robin", map[string]any{"kind": "project", "title": "Sealed project", "restrict": "private"})
	inside := robin.create("robin", map[string]any{"kind": "action", "title": "Inside it", "project": sealed})
	if code, body := move(inside); code != 403 || !strings.Contains(body, "because of the project Sealed project") {
		t.Errorf("moving an action of a no-sharing project: %d %s", code, body)
	}
	if code, body := move(third); code != 200 {
		t.Errorf("moving a no-AI item: %d %s", code, body)
	}
}

// TestNoSharingIsLocked: whatever is "no sharing" is kept behind the PIN
// like a confidential note: an action, an action of such a project, a capture.
func TestNoSharingIsLocked(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	anyAI(t, s, "robin")
	rs := &restrictSite{s, t, robin, map[string]string{}}
	action := robin.create("robin", map[string]any{"kind": "action", "title": "Sealed matter", "body": "the hidden plan"})
	// Without a PIN nothing can be made "no sharing": nobody could open it again.
	if code, body := rs.patch(action, map[string]any{"restrict": "private"}); code != 400 || !strings.Contains(body, "note.pin_unset") {
		t.Errorf("no sharing without a PIN: %d %s", code, body)
	}
	if code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "create",
		"payload": map[string]any{"kind": "action", "title": "Another", "restrict": "private"}}}}, nil); code != 400 || !strings.Contains(body, "note.pin_unset") {
		t.Errorf("creating a no-sharing item without a PIN: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	sha := upload(t, robin, action, "plan.txt", "the plan itself")
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": action, "payload": map[string]string{"body": "as agreed in March"}}}}, nil)
	project := robin.create("robin", map[string]any{"kind": "project", "title": "Sealed project"})
	inside := robin.create("robin", map[string]any{"kind": "action", "title": "Inside it", "body": "what is inside"})
	if code, body := rs.patch(inside, map[string]any{"project": project}); code != 200 {
		t.Fatalf("filing: %d %s", code, body)
	}
	var cap struct{ ID string }
	robin.ok("POST", "/api/v1/capture", map[string]any{"text": "A sealed thought\nwith a second line of detail"}, &cap)
	for _, id := range []string{action, project, cap.ID} {
		if code, body := rs.patch(id, map[string]any{"restrict": "private"}); code != 200 {
			t.Fatalf("marking %s: %d %s", id, code, body)
		}
	}

	// Locked: the title and nothing else, for each of them.
	for name, id := range map[string]string{"the action": action, "the project": project, "the project's action": inside, "the capture": cap.ID} {
		iv := rs.item(id)
		if !iv.Locked || !iv.PIN || iv.Title == "" || iv.Body != "" || iv.Original != "" || iv.BodyHTML != "" || len(iv.Attachments) != 0 {
			t.Errorf("%s behind the lock: locked %v, body %q, original %q", name, iv.Locked, iv.Body, iv.Original)
		}
		if code, body := rs.patch(id, map[string]any{"title": "renamed"}); code != 403 || !strings.Contains(body, "note.locked") {
			t.Errorf("renaming %s behind the lock: %d %s", name, code, body)
		}
	}
	if code, body := robin.do("GET", "/api/v1/items/"+action+"/comments", nil, nil); code != 200 || strings.Contains(body, "agreed in March") {
		t.Errorf("the locked thread: %d %s", code, body)
	}
	if code, _ := robin.do("GET", "/api/v1/att/"+sha, nil, nil); code != 404 {
		t.Errorf("the locked attachment: %d", code)
	}
	for _, path := range []string{"/api/v1/search?q=hidden", "/api/v1/search?q=inside", "/api/v1/ops?n=50", "/api/v1/items?kind=action&space=robin"} {
		if code, body := robin.do("GET", path, nil, nil); code != 200 || strings.Contains(body, "hidden plan") || strings.Contains(body, "what is inside") {
			t.Errorf("%s leaks the text: %d %s", path, code, body)
		}
	}
	if _, body := robin.do("GET", "/api/v1/search?q=hidden", nil, nil); strings.Contains(body, action) {
		t.Errorf("found by a word of its text behind the lock: %s", body)
	}
	if _, body := robin.do("GET", "/api/v1/search?q=Sealed+matter", nil, nil); !strings.Contains(body, action) {
		t.Errorf("not found by its title: %s", body)
	}
	// The restriction cannot be lowered behind the lock, by its own mark or
	// by leaving the project that makes it so.
	if code, body := rs.patch(action, map[string]any{"restrict": "no_ai"}); code != 403 || !strings.Contains(body, "note.locked") {
		t.Errorf("lowering the restriction behind the lock: %d %s", code, body)
	}
	if code, body := rs.patch(inside, map[string]any{"project": ""}); code != 403 || !strings.Contains(body, "note.locked") {
		t.Errorf("leaving the no-sharing project behind the lock: %d %s", code, body)
	}
	if code, body := rs.patch(project, map[string]any{"restrict": ""}); code != 403 || !strings.Contains(body, "note.locked") {
		t.Errorf("opening the project behind the lock: %d %s", code, body)
	}
	if code, body := robin.do("POST", "/api/v1/wizard/clarify/start", map[string]any{"item": cap.ID}, nil); code != 403 || !strings.Contains(body, "note.locked") {
		t.Errorf("processing a no-sharing capture behind the lock: %d %s", code, body)
	}
	// States still move: done is done.
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": inside, "base_rev": rs.item(inside).Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)

	// Unlocked: everything, and the restriction can be lowered.
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)
	if iv := rs.item(action); iv.Locked || iv.Body != "the hidden plan" || len(iv.Attachments) != 1 {
		t.Errorf("the action unlocked: locked %v, body %q", iv.Locked, iv.Body)
	}
	if _, body := robin.do("GET", "/api/v1/search?q=hidden", nil, nil); !strings.Contains(body, action) {
		t.Errorf("not found by its text while unlocked: %s", body)
	}
	if code, _ := robin.do("GET", "/api/v1/att/"+sha, nil, nil); code != 200 {
		t.Errorf("the attachment unlocked: %d", code)
	}
	if code, body := robin.do("GET", "/api/v1/items/"+action+"/comments", nil, nil); code != 200 || !strings.Contains(body, "agreed in March") {
		t.Errorf("the thread unlocked: %d %s", code, body)
	}
	if code, body := rs.patch(action, map[string]any{"restrict": "no_ai"}); code != 200 {
		t.Errorf("lowering the restriction while unlocked: %d %s", code, body)
	}
	robin.ok("POST", "/api/v1/me/notes/lock", map[string]any{}, nil)
	if iv := rs.item(action); iv.Locked || iv.PIN || iv.Body != "the hidden plan" {
		t.Errorf("no longer no sharing, it is no longer locked: %+v", iv.Restriction)
	}
	// A confidential note that is not "no sharing" is locked and may still
	// be shared with people: it moves.
	note := robin.create("robin", map[string]any{"kind": "note", "title": "Tax matters", "body": "the number"})
	if code, body := rs.patch(note, map[string]any{"confidential": true}); code != 200 {
		t.Fatalf("marking confidential: %d %s", code, body)
	}
	if iv := rs.item(note); !iv.Locked || iv.Restriction.Tier != "no_ai" || iv.Restriction.Reason != "No AI, because the note is confidential" {
		t.Errorf("a confidential note: locked %v, %+v", iv.Locked, iv.Restriction)
	}
	if code, body := robin.do("POST", "/api/v1/items/"+note+"/move", map[string]any{"space": "net", "confirm": true}, nil); code != 200 {
		t.Errorf("moving a confidential note: %d %s", code, body)
	}
}
