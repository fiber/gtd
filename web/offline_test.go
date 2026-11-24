package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/core"
)

type offlinePlanView struct {
	Entries []offlineEntry
	Never   []string
	Days    int
	Notes   struct{ Kept, Left int }
	Actions struct{ Kept, Left int }
}

func (p offlinePlanView) version(path string) (string, bool) {
	for _, e := range p.Entries {
		if e.Path == path {
			return e.V, true
		}
	}
	return "", false
}

// raw fetches a path with the client's session and returns status, headers
// and body.
func (c *client) raw(path string) (*http.Response, string) {
	c.s.t.Helper()
	res, err := c.http.Get(c.s.url + path)
	if err != nil {
		c.s.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

// TestOfflinePlan: what a device is told to fetch ahead: the user's lists,
// their inbox, open actions, projects with plans and recent notes, each
// item with a version that changes when it does; within bounds; nothing of
// another user's; and nothing that is behind the PIN, whose page and thread
// are marked as never to be kept, also while they are unlocked.
func TestOfflinePlan(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now.AddDate(0, 0, -200) }
	early := s.login("robin")
	oldNote := early.create("robin", map[string]any{"kind": "note", "title": "An old note", "body": "from long ago"})
	project := early.create("robin", map[string]any{"kind": "project", "title": "Rebuild the shed"})
	oldInProject := early.create("robin", map[string]any{"kind": "note", "title": "Shed measurements", "body": "2 by 3", "project": project})
	s.st.Now = func() time.Time { return now }

	robin, dana := s.login("robin"), s.login("dana")
	const secret, sealed, whisper = "ZEBRA-TAX-NUMBER", "ZEBRA-SEALED-PLAN", "ZEBRA-WHISPER"
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	robin.ok("POST", "/api/v1/capture", map[string]string{"text": "call the plumber"}, nil)
	var inbox struct{ Captures []Brief }
	robin.ok("GET", "/api/v1/inbox", nil, &inbox)
	capture := inbox.Captures[0].ID
	action := robin.create("robin", map[string]any{"kind": "action", "title": "Order the timber", "project": project, "context": "calls"})
	note := robin.create("robin", map[string]any{"kind": "note", "title": "A fresh note", "body": "written today"})
	shared := dana.create("net", map[string]any{"kind": "note", "title": "Network plan", "body": "for both of us"})
	danas := dana.create("dana", map[string]any{"kind": "note", "title": "Dana's own", "body": "not Robin's"})
	trashed := robin.create("robin", map[string]any{"kind": "note", "title": "Thrown away"})
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": trashed, "base_rev": 1, "changes": []map[string]any{{"field": "state", "new": "trashed"}}}}}, nil)
	// Behind the PIN: a confidential note with a thread, and a "no sharing" action.
	locked := robin.create("robin", map[string]any{"kind": "note", "title": "Tax matters", "body": "My number is " + secret})
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": locked, "payload": map[string]string{"body": whisper}}}}, nil)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+locked, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "patch", "item": locked, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "confidential", "new": true}}}}}, nil)
	private := robin.create("robin", map[string]any{"kind": "action", "title": "Sealed matter", "body": sealed, "restrict": "private", "context": "calls"})
	// The session that asks has its notes unlocked: the strongest case.
	robin.ok("POST", "/api/v1/me/notes/unlock", map[string]string{"pin": "4711"}, nil)

	var plan offlinePlanView
	robin.ok("GET", "/api/v1/offline", nil, &plan)
	for _, want := range []string{"/inbox", "/engage", "/engage?tab=today", "/engage?tab=waiting", "/engage?tab=dates", "/engage?context=calls",
		"/projects", "/notes", "/areas", "/day", "/weeks", "/people", "/agents", "/plan/" + project,
		"/items/" + capture, "/items/" + capture + "/comments", "/items/" + project, "/items/" + action, "/items/" + action + "/comments",
		"/items/" + note, "/items/" + note + "/comments", "/items/" + shared, "/items/" + oldInProject} {
		if _, ok := plan.version(want); !ok {
			t.Errorf("the plan lacks %s", want)
		}
	}
	for what, id := range map[string]string{"a note older than the bound": oldNote, "another user's note": danas, "a trashed note": trashed,
		"a confidential note": locked, "a no-sharing action": private} {
		for _, e := range plan.Entries {
			if strings.Contains(e.Path, id) {
				t.Errorf("the plan has %s: %s", what, e.Path)
			}
		}
	}
	if strings.Join(plan.Never, ",") != strings.Join(sorted(locked, private), ",") {
		t.Errorf("never: %v, want the two locked items", plan.Never)
	}
	if plan.Notes.Kept != 3 || plan.Notes.Left != 1 || plan.Days != 90 || plan.Actions.Kept != 1 {
		t.Errorf("counts: notes %+v, actions %+v, days %d", plan.Notes, plan.Actions, plan.Days)
	}

	// Everything the plan names can be fetched, may be kept, and carries
	// nothing of what is behind the PIN, though this session has it open.
	for _, e := range plan.Entries {
		res, body := robin.raw("/api/v1" + e.Path)
		if res.StatusCode != 200 {
			t.Errorf("%s: %d %s", e.Path, res.StatusCode, body)
		}
		if res.Header.Get(noKeepHeader) != "" {
			t.Errorf("%s is in the plan and marked as not to be kept", e.Path)
		}
		for _, marker := range []string{secret, sealed, whisper} {
			if strings.Contains(body, marker) {
				t.Errorf("%s carries %s", e.Path, marker)
			}
		}
	}
	// The locked items themselves: marked, unlocked or not.
	other := s.login("robin") // a second browser, locked
	for _, c := range []*client{robin, other} {
		for _, path := range []string{"/items/" + locked, "/items/" + locked + "/comments", "/items/" + private, "/items/" + private + "/comments"} {
			if res, _ := c.raw("/api/v1" + path); res.StatusCode != 200 || res.Header.Get(noKeepHeader) != "no" {
				t.Errorf("%s: %d, %s %q", path, res.StatusCode, noKeepHeader, res.Header.Get(noKeepHeader))
			}
		}
	}
	if _, body := robin.raw("/api/v1/items/" + locked); !strings.Contains(body, secret) {
		t.Error("the unlocked session does not see its own note: the test proves nothing")
	}
	if res, _ := robin.raw("/api/v1/items/" + note); res.Header.Get(noKeepHeader) != "" {
		t.Error("an ordinary note is marked as not to be kept")
	}

	// The version of an item's entries changes with the item and with its
	// thread; the others stay, so a device fetches only what changed.
	before, _ := plan.version("/items/" + note)
	beforeAction, _ := plan.version("/items/" + action)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": note, "payload": map[string]string{"body": "a remark"}}}}, nil)
	robin.ok("GET", "/api/v1/offline", nil, &plan)
	if v, _ := plan.version("/items/" + note); v == before || before == "" {
		t.Errorf("a comment did not change the version: %q → %q", before, v)
	}
	if v, _ := plan.version("/items/" + action); v != beforeAction {
		t.Errorf("an untouched action changed its version: %q → %q", beforeAction, v)
	}
	if v, _ := plan.version("/inbox"); v != "" {
		t.Errorf("a list has a version %q: lists are always fetched", v)
	}

	// Bounds: the newest notes first, the rest counted as left out.
	defer func(n, a int) { offlineMaxNotes, offlineMaxActions = n, a }(offlineMaxNotes, offlineMaxActions)
	offlineMaxNotes, offlineMaxActions = 1, 0
	robin.ok("GET", "/api/v1/offline", nil, &plan)
	if plan.Notes.Kept != 1 || plan.Notes.Left != 3 || plan.Actions.Kept != 0 || plan.Actions.Left != 1 {
		t.Errorf("bounded: notes %+v, actions %+v", plan.Notes, plan.Actions)
	}
	if _, ok := plan.version("/items/" + note); !ok {
		t.Error("the bound did not keep the note changed last")
	}
	if _, ok := plan.version("/items/" + action); ok {
		t.Error("an action beyond the bound is in the plan")
	}
	offlineMaxNotes, offlineMaxActions = 300, 400

	// Another user: their own, and the shared space, nothing of Robin's.
	dana.ok("GET", "/api/v1/offline", nil, &plan)
	if _, ok := plan.version("/items/" + danas); !ok {
		t.Error("Dana's plan lacks her own note")
	}
	if _, ok := plan.version("/items/" + shared); !ok {
		t.Error("Dana's plan lacks the note of the shared space")
	}
	for _, e := range plan.Entries {
		for _, id := range []string{note, capture, action, project, locked, private} {
			if strings.Contains(e.Path, id) {
				t.Errorf("Dana's plan has Robin's %s", e.Path)
			}
		}
	}
	if len(plan.Never) != 0 {
		t.Errorf("Dana's plan names locked items of Robin: %v", plan.Never)
	}

	// Not for tokens, not without a session, not for a deactivated user.
	for _, scope := range []string{"capture", "mcp"} {
		plain, _, err := s.st.AddToken("robin", "t", "", []string{scope})
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest("GET", s.url+"/api/v1/offline", nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("a %s token asked for the plan: %d, want 403", scope, res.StatusCode)
		}
	}
	if code, _ := s.anon().do("GET", "/api/v1/offline", nil, nil); code != 401 {
		t.Errorf("without a session: %d, want 401", code)
	}
	if err := s.st.UpdateUser("robin", func(u *core.User) error { u.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/offline", "/api/v1/me", "/api/v1/items/" + note} {
		if code, _ := robin.do("GET", path, nil, nil); code != 401 {
			t.Errorf("%s for a deactivated user: %d, want 401 (the device then removes what it kept)", path, code)
		}
	}
}

func sorted(ids ...string) []string {
	if len(ids) == 2 && ids[0] > ids[1] {
		ids[0], ids[1] = ids[1], ids[0]
	}
	return ids
}

// TestBuild: the shell asks for its scripts and styles under the build of
// this binary, such a file may be kept for good, another build's is gone,
// and the service worker carries the build and the list of files. This is
// what keeps a page from ever running modules of two builds.
func TestBuild(t *testing.T) {
	s := newSite(t)
	c := s.anon()
	res, shell := c.raw("/")
	m := regexp.MustCompile(`<meta name="gtd-build" content="([0-9a-f]{12})">`).FindStringSubmatch(shell)
	if m == nil {
		t.Fatalf("the shell names no build:\n%s", shell)
	}
	build := m[1]
	if build != s.srv.app.build {
		t.Errorf("build %s, server %s", build, s.srv.app.build)
	}
	// Every script, style and preload of the shell, and Lit in the import map.
	refs := regexp.MustCompile(`(?:href|src)="(ui/[^"]+\.(?:js|css))"|"\./(ui/[^"]+\.js)"`).FindAllStringSubmatch(shell, -1)
	if len(refs) < 12 {
		t.Fatalf("found only %d scripts and styles in the shell", len(refs))
	}
	for _, r := range refs {
		path := r[1] + r[2]
		if !strings.HasPrefix(path, "ui/"+build+"/") {
			t.Errorf("%s is not under the build", path)
			continue
		}
		res, _ := c.raw("/" + path)
		if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
			t.Errorf("%s: %d, Cache-Control %q", path, res.StatusCode, res.Header.Get("Cache-Control"))
		}
	}
	// The import map was changed: the CSP must allow the one that is served.
	im := reImportMap.FindStringSubmatch(shell)
	sum := sha256.Sum256([]byte(im[1]))
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
		t.Errorf("the CSP does not allow the import map that is served: %s", csp)
	}
	if res, _ := c.raw("/ui/0123456789ab/app.js"); res.StatusCode != 404 {
		t.Errorf("a file of another build: %d, want 404", res.StatusCode)
	}
	if res, _ := c.raw("/ui/app.js"); res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-cache" {
		t.Errorf("a file without a build: %d %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	res, sw := c.raw("/sw.js")
	if res.Header.Get("Cache-Control") != "no-cache" {
		t.Errorf("the service worker may be cached: %q", res.Header.Get("Cache-Control"))
	}
	for _, want := range []string{`const BUILD = "` + build + `";`, `"/app.js"`, `"/offline.js"`, `"/style.css"`, `"/vendor/lit-core.min.js"`, `"/i18n/de.json"`, `"/logo.svg"`} {
		if !strings.Contains(sw, want) {
			t.Errorf("the service worker lacks %s", want)
		}
	}
	for _, not := range []string{"__BUILD__", "__FILES__", `"/sw.js"`, `"/index.html"`} {
		if strings.Contains(sw, not) {
			t.Errorf("the service worker has %s", not)
		}
	}
	// The name follows the content.
	a := map[string]asset{"/a.js": {etag: `"1"`}, "/b.js": {etag: `"2"`}}
	b := map[string]asset{"/a.js": {etag: `"1"`}, "/b.js": {etag: `"3"`}}
	if buildOf(a) == buildOf(b) || buildOf(a) != buildOf(map[string]asset{"/b.js": {etag: `"2"`}, "/a.js": {etag: `"1"`}}) {
		t.Error("the build does not follow the files' contents")
	}
}

// TestOfflineOps: what a device did without a connection is sent with an op
// id of its own and marked "offline"; sent twice, it is applied once (the
// same for a capture); and a change the server refuses is refused, not
// half applied.
func TestOfflineOps(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	project := robin.create("robin", map[string]any{"kind": "project", "title": "Rebuild the shed"})
	first := robin.create("robin", map[string]any{"kind": "action", "title": "Order the timber", "project": project})
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+first, nil, &iv)
	done := map[string]any{"space": "robin", "ops": []map[string]any{{"id": "01OFFLINEDONE0000000000001", "via": "offline", "type": "transition", "item": first, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "done"}}}}}
	add := map[string]any{"space": "robin", "ops": []map[string]any{{"id": "01OFFLINEADD00000000000001", "via": "offline", "type": "create",
		"payload": map[string]any{"kind": "action", "title": "Paint it", "project": project, "area": ""}}}}
	for range 2 { // the queue, sent twice
		robin.ok("POST", "/api/v1/ops", done, nil)
		robin.ok("POST", "/api/v1/ops", add, nil)
	}
	var plan Plan
	robin.ok("GET", "/api/v1/plan/"+project, nil, &plan)
	var titles []string
	for _, a := range plan.Actions {
		titles = append(titles, a.Title+":"+a.State)
	}
	sort.Strings(titles)
	if got := strings.Join(titles, ","); got != "Order the timber:done,Paint it:next" {
		t.Errorf("after sending the queue twice: %s", got)
	}
	var log []core.Op
	robin.ok("GET", "/api/v1/ops?n=10", nil, &log)
	offline := 0
	for _, op := range log {
		if op.Via == "offline" {
			offline++
		}
	}
	if offline != 2 {
		t.Errorf("%d ops are marked offline, want 2", offline)
	}
	// A capture with an op id, sent twice as the device sends it (a form,
	// here with a file), arrives once.
	for range 2 {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		mw.WriteField("text", "thought on the train")
		mw.WriteField("op", "off-01CAPTURE")
		fw, _ := mw.CreateFormFile("file", "ticket.txt")
		fw.Write([]byte("the ticket"))
		mw.Close()
		res, err := robin.http.Post(s.url+"/api/v1/capture", mw.FormDataContentType(), &buf)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("capture: %v %v", err, res)
		}
		res.Body.Close()
	}
	var inbox struct{ Captures []Brief }
	robin.ok("GET", "/api/v1/inbox", nil, &inbox)
	if len(inbox.Captures) != 1 || inbox.Captures[0].Attachments != 1 {
		t.Errorf("the capture arrived %d times: %+v", len(inbox.Captures), inbox.Captures)
	}
	// Completing what was dropped meanwhile is refused.
	gone := robin.create("robin", map[string]any{"kind": "action", "title": "Dig the trench", "project": project})
	robin.ok("GET", "/api/v1/items/"+gone, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "transition", "item": gone, "base_rev": iv.Rev,
		"changes": []map[string]any{{"field": "state", "new": "dropped"}}}}}, nil)
	code, body := robin.do("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"id": "01OFFLINEDONE0000000000002", "via": "offline", "type": "transition",
		"item": gone, "base_rev": iv.Rev, "changes": []map[string]any{{"field": "state", "new": "done"}}}}}, nil)
	if code == 200 {
		t.Errorf("completing a dropped action was accepted: %s", body)
	}
	robin.ok("GET", "/api/v1/items/"+gone, nil, &iv)
	if iv.State != "dropped" {
		t.Errorf("the dropped action is now %s", iv.State)
	}
}
