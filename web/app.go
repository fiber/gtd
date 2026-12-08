package web

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	pathpkg "path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web/find"
	"github.com/fiber/gtd/wizard"
)

// The web application: password login with a session cookie, the JSON API of
// SPEC §9, the wizard endpoints, and the app shell with the embedded Lit
// frontend. Everything in web/ui is served as is: there is no build step.

//go:embed ui
var uiFS embed.FS

//go:embed MANUAL.md
var manual string

//go:embed TUTORIAL.md
var tutorial string

const (
	cookieName  = "gtd_session"
	sessionTTL  = 90 * 24 * time.Hour
	maxFailures = 5 // failed logins before a user is locked for a minute
)

// app is the state of the web application inside Server.
type app struct {
	catalogs map[string]map[string]string // lang → key → text
	shell    []byte
	build    string // names the set of UI files of this binary (offline.go)
	csp      string

	mu       sync.Mutex
	failures map[string]*failure
	wizards  map[string]*wizardSession
	unlocked map[string]time.Time // web session → until when administration is open
	open     map[string]time.Time // web session → until when confidential notes are open
	seen     map[string]time.Time // user → when their presence was last written
}

type failure struct {
	count int
	until time.Time
}

type wizardSession struct {
	user    string
	kind    string
	space   string
	clarify wizard.Clarify
	note    wizard.Note
	sweep   wizard.Sweep
	later   bool // clarify: other captures wait behind this one
	started time.Time
	// What the embedding index said about the item when the wizard started.
	similar  []wizard.Similar
	projects []string
	// What a model proposed for the capture, by field, when the user asked.
	proposed map[string]string
}

var reImportMap = regexp.MustCompile(`(?s)<script type="importmap">(.*?)</script>`)

func (s *Server) initApp() {
	a := &app{catalogs: map[string]map[string]string{}, failures: map[string]*failure{}, wizards: map[string]*wizardSession{}, unlocked: map[string]time.Time{}, open: map[string]time.Time{}, seen: map[string]time.Time{}}
	for _, lang := range []string{"en", "de"} {
		data, err := uiFS.ReadFile("ui/i18n/" + lang + ".json")
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(data, &m); err != nil {
			panic(fmt.Sprintf("ui/i18n/%s.json: %v", lang, err))
		}
		a.catalogs[lang] = m
	}
	var err error
	if a.shell, err = uiFS.ReadFile("ui/index.html"); err != nil {
		panic(err)
	}
	if !bytes.Contains(a.shell, []byte(`<base href="`+Prefix+`/">`)) {
		panic("ui/index.html: <base href> does not match web.Prefix " + Prefix)
	}
	// The files of this binary have one name, the build; the shell asks for
	// its scripts and styles under it (offline.go).
	assets := loadAssets()
	a.build = buildOf(assets)
	a.shell = versionShell(a.shell, a.build)
	sw := serviceWorker(assets, a.build)
	// The import map is the one inline script. The CSP allows exactly it.
	script := "'self'"
	if m := reImportMap.FindSubmatch(a.shell); m != nil {
		sum := sha256.Sum256(m[1])
		script += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	a.csp = "default-src 'self'; script-src " + script + "; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; " +
		"object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"
	s.app = a

	m := s.mux
	m.HandleFunc("POST /api/v1/login", s.login)
	m.HandleFunc("POST /api/v1/logout", s.logout)
	m.HandleFunc("GET /api/v1/me", s.user(s.me))
	m.HandleFunc("PUT /api/v1/me", s.user(s.setMe))
	m.HandleFunc("GET /api/v1/items/{id}", s.user(s.item))
	m.HandleFunc("GET /api/v1/items", s.user(s.items))
	m.HandleFunc("POST /api/v1/ops", s.user(s.postOps))
	m.HandleFunc("GET /api/v1/items/{id}/comments", s.user(s.comments))
	m.HandleFunc("POST /api/v1/attachments", s.user(s.upload))
	m.HandleFunc("GET /api/v1/ai/calibration", s.user(s.calibration))
	m.HandleFunc("GET /api/v1/import", s.user(s.importState))
	m.HandleFunc("POST /api/v1/import", s.user(s.importNotes))
	m.HandleFunc("GET /api/v1/docs", s.user(s.docSources))
	m.HandleFunc("GET /api/v1/docs/{source}", s.user(s.docState))
	m.HandleFunc("POST /api/v1/docs/{source}/sync", s.user(s.docSync))
	m.HandleFunc("DELETE /api/v1/docs/{source}", s.user(s.docRemove))
	m.HandleFunc("GET /api/v1/att/{sha}", s.user(s.attachment))
	m.HandleFunc("POST /api/v1/render", s.user(s.render))
	m.HandleFunc("GET /api/v1/pick", s.user(s.pick))
	m.HandleFunc("GET /api/v1/inbox", s.user(s.inbox))
	m.HandleFunc("POST /api/v1/inbox/suggest", s.user(s.suggestInbox))
	m.HandleFunc("POST /api/v1/notifications/{seq}/dismiss", s.user(s.dismiss))
	m.HandleFunc("GET /api/v1/engage", s.user(s.engage))
	m.HandleFunc("GET /api/v1/people", s.user(s.people))
	m.HandleFunc("GET /api/v1/people/{name}", s.user(s.person))
	m.HandleFunc("PUT /api/v1/people/{name}/talked", s.user(s.setTalked))
	m.HandleFunc("POST /api/v1/people/{name}/brief", s.user(s.briefMe))
	m.HandleFunc("POST /api/v1/people/{name}/after", s.user(s.afterTalk))
	m.HandleFunc("POST /api/v1/people/{name}/talk", s.user(s.saveTalk))
	m.HandleFunc("POST /api/v1/items/{id}/nudge", s.user(s.nudge))
	m.HandleFunc("POST /api/v1/ask", s.user(s.ask))
	m.HandleFunc("POST /api/v1/engage/suggest", s.user(s.suggestLabels))
	m.HandleFunc("POST /api/v1/projects/{id}/steps", s.user(s.projectSteps))
	m.HandleFunc("GET /api/v1/review/prep", s.user(s.reviewPrep))
	m.HandleFunc("POST /api/v1/review/prep", s.user(s.reviewPrep))
	m.HandleFunc("GET /api/v1/projects", s.user(s.projects))
	m.HandleFunc("GET /api/v1/plan/{id}", s.user(s.plan))
	m.HandleFunc("GET /api/v1/board", s.user(s.board))
	m.HandleFunc("GET /api/v1/areas", s.user(s.areas))
	m.HandleFunc("GET /api/v1/notes", s.user(s.notes))
	m.HandleFunc("GET /api/v1/notes/map", s.user(s.notesMap))
	m.HandleFunc("POST /api/v1/notes/map/names", s.user(s.nameGroups))
	m.HandleFunc("GET /api/v1/notes/links", s.user(s.linksPass))
	m.HandleFunc("GET /api/v1/notes/thin", s.user(s.thinNotes))
	m.HandleFunc("PUT /api/v1/notes/thin/keep", s.user(s.keepThin))
	m.HandleFunc("DELETE /api/v1/notes/thin/keep", s.user(s.keepThin))
	m.HandleFunc("POST /api/v1/items/{id}/seealso", s.user(s.seeAlso))
	m.HandleFunc("GET /api/v1/items/{id}/links", s.user(s.noteLinks))
	m.HandleFunc("POST /api/v1/items/{id}/links", s.user(s.noteLinks))
	m.HandleFunc("POST /api/v1/items/{id}/structure", s.user(s.proposeStructure))
	m.HandleFunc("GET /api/v1/ideas", s.user(s.ideas))
	m.HandleFunc("GET /api/v1/help", s.user(s.help))
	m.HandleFunc("GET /api/v1/spaces/{id}/options", s.user(s.options))
	m.HandleFunc("GET /api/v1/spaces/{id}/templates", s.user(s.getTemplates))
	m.HandleFunc("PUT /api/v1/spaces/{id}/templates", s.user(s.putTemplates))
	m.HandleFunc("PUT /api/v1/spaces/{id}/contexts", s.user(s.putContexts))
	m.HandleFunc("PUT /api/v1/spaces/{id}/ai", s.user(s.putAIPolicy))
	m.HandleFunc("PUT /api/v1/spaces/{id}/people", s.user(s.putPeople))
	m.HandleFunc("PUT /api/v1/spaces/{id}/terms", s.user(s.putTerms))
	m.HandleFunc("POST /api/v1/items/{id}/tasklines", s.user(s.taskLines))
	m.HandleFunc("POST /api/v1/items/{id}/move", s.user(s.moveItem))
	m.HandleFunc("DELETE /api/v1/wizard/review", s.user(s.reviewStop))
	m.HandleFunc("POST /api/v1/wizard/{kind}/start", s.user(s.wizardStart))
	m.HandleFunc("POST /api/v1/wizard/{kind}/{session}/step", s.user(s.wizardStep))
	m.HandleFunc("PUT /api/v1/admin/users/{id}/password", s.admin(s.setPassword))
	m.HandleFunc("PUT /api/v1/me/password", s.user(s.changePassword))
	m.HandleFunc("PUT /api/v1/me/pin", s.user(s.setPIN))
	m.HandleFunc("POST /api/v1/me/notes/unlock", s.user(s.unlockNotes))
	m.HandleFunc("POST /api/v1/me/notes/lock", s.user(s.lockNotes))
	m.HandleFunc("PUT /api/v1/me/ai", s.user(s.setUserAI))
	m.HandleFunc("DELETE /api/v1/me/ai", s.user(s.setUserAI))
	m.HandleFunc("PUT /api/v1/me/speech", s.user(s.setUserSpeech))
	m.HandleFunc("DELETE /api/v1/me/speech", s.user(s.setUserSpeech))
	m.HandleFunc("GET /api/v1/me/links", s.user(s.links))
	m.HandleFunc("POST /api/v1/me/links", s.user(s.links))
	m.HandleFunc("PUT /api/v1/me/links/{name}", s.user(s.links))
	m.HandleFunc("DELETE /api/v1/me/links/{name}", s.user(s.links))
	m.HandleFunc("GET /api/v1/outbox", s.user(s.outboxFor))
	m.HandleFunc("POST /api/v1/outbox/ticket", s.user(s.ticketFor))
	m.HandleFunc("POST /api/v1/outbox/count", s.user(s.countFor))
	m.HandleFunc("GET /api/v1/outbox/wake", s.wakeFor) // entered with a ticket
	m.HandleFunc("POST /api/v1/link", s.sealed)        // sealed requests of linked servers
	m.HandleFunc("GET /api/v1/outbox/{id}/att/{sha}", s.user(s.outboxFor))
	m.HandleFunc("POST /api/v1/outbox/{id}/ack", s.user(s.outboxFor))
	m.HandleFunc("GET /api/v1/outbox/notes", s.user(s.linkNotes))
	m.HandleFunc("POST /api/v1/outbox/notes", s.user(s.linkNotes))
	m.HandleFunc("POST /api/v1/outbox/notes/ack", s.user(s.linkNotes))
	m.HandleFunc("POST /api/v1/items/{id}/handover", s.user(s.handOver))
	m.HandleFunc("POST /api/v1/items/{id}/step", s.user(s.stepBeside))
	m.HandleFunc("POST /api/v1/items/{id}/wording", s.user(s.wording))
	m.HandleFunc("POST /api/v1/items/{id}/transcribe", s.user(s.transcribe))
	m.HandleFunc("POST /api/v1/items/{id}/share", s.user(s.shareItem))
	m.HandleFunc("POST /api/v1/items/{id}/followup", s.user(s.followUp))
	m.HandleFunc("POST /api/v1/items/{id}/new-project", s.user(s.newProjectFor))
	m.HandleFunc("POST /api/v1/items/{id}/to-agent", s.user(s.projectToAgent))
	m.HandleFunc("POST /api/v1/items/{id}/comments/{comment}/release", s.user(s.releaseEntry))
	m.HandleFunc("POST /api/v1/items/{id}/merge", s.user(s.mergeArea))
	m.HandleFunc("POST /api/v1/items/{id}/default-area", s.user(s.setDefaultArea))
	m.HandleFunc("POST /api/v1/items/{id}/on-inbox", s.user(s.setInboxNote))
	m.HandleFunc("GET /api/v1/push", s.user(s.pushStatus))
	m.HandleFunc("POST /api/v1/push", s.user(s.pushOn))
	m.HandleFunc("POST /api/v1/push/off", s.user(s.pushOff))
	m.HandleFunc("POST /api/v1/push/test", s.user(s.pushTest))
	m.HandleFunc("GET /api/v1/recent", s.user(s.recent))
	m.HandleFunc("GET /api/v1/trash", s.user(s.trash))
	m.HandleFunc("GET /api/v1/stats", s.user(s.stats))
	m.HandleFunc("GET /api/v1/shared", s.user(s.sharedList))
	m.HandleFunc("POST /api/v1/recent/{id}/undo", s.user(s.undoRecent))
	m.HandleFunc("POST /api/v1/items/{id}/hold", s.user(s.hold))
	m.HandleFunc("DELETE /api/v1/items/{id}/hold", s.user(s.release))
	m.HandleFunc("GET /api/v1/items/{id}/fits", s.user(s.fits))
	m.HandleFunc("POST /api/v1/items/{id}/take", s.user(s.take))
	m.HandleFunc("GET /api/v1/items/{id}/carry", s.user(s.carryOut))
	m.HandleFunc("POST /api/v1/items/{id}/carried", s.user(s.carriedAway))
	m.HandleFunc("POST /api/v1/carry", s.user(s.carryIn))
	m.HandleFunc("GET /api/v1/done", s.user(s.done))
	m.HandleFunc("POST /api/v1/signals/flags", s.user(s.setFlag))
	m.HandleFunc("POST /api/v1/items/{id}/project", s.user(s.projectAround))
	m.HandleFunc("POST /api/v1/items/{id}/delegate", s.user(s.delegate))
	m.HandleFunc("POST /api/v1/items/{id}/takeback", s.user(s.takeBack))
	m.HandleFunc("POST /api/v1/items/{id}/ai", s.user(s.askInThread))
	m.HandleFunc("POST /api/v1/items/{id}/handback", s.user(s.handBack))
	m.HandleFunc("GET /api/v1/items/{id}/joinable", s.user(s.joinable))
	m.HandleFunc("POST /api/v1/items/{id}/join", s.user(s.joinWith))
	m.HandleFunc("POST /api/v1/items/{id}/unjoin", s.user(s.unjoin))
	m.HandleFunc("POST /api/v1/items/{id}/close-with", s.user(s.setCloseWith))
	m.HandleFunc("GET /api/v1/agents", s.user(s.agents))
	m.HandleFunc("GET /api/v1/day", s.user(s.day))
	m.HandleFunc("GET /api/v1/weeks", s.user(s.weeks))
	m.HandleFunc("PUT /api/v1/people/{name}/mails", s.user(s.personFact))
	m.HandleFunc("PUT /api/v1/people/{name}/contact", s.user(s.personFact))
	m.HandleFunc("PUT /api/v1/me/mails", s.user(s.myMails))
	m.HandleFunc("PUT /api/v1/people/{name}/birthday", s.user(s.muteBirthday))
	m.HandleFunc("DELETE /api/v1/me/contacts/muted", s.user(s.unmuteBirthdays))
	m.HandleFunc("PUT /api/v1/appointments/tag", s.user(s.tagAppointment))
	m.HandleFunc("POST /api/v1/appointments/prepare", s.user(s.makeFor))
	m.HandleFunc("POST /api/v1/appointments/notes", s.user(s.makeFor))
	m.HandleFunc("POST /api/v1/appointments/attach", s.user(s.attachTo))
	m.HandleFunc("GET /api/v1/me/contacts", s.user(s.contacts))
	m.HandleFunc("POST /api/v1/me/contacts", s.user(s.contacts))
	m.HandleFunc("DELETE /api/v1/me/contacts", s.user(s.contacts))
	m.HandleFunc("GET /api/v1/contacts", s.user(s.lookupContacts))
	m.HandleFunc("GET /api/v1/me/calendars", s.user(s.calendarFeeds))
	m.HandleFunc("POST /api/v1/me/calendars", s.user(s.calendarFeeds))
	m.HandleFunc("POST /api/v1/me/calendars/{id}/refresh", s.user(s.calendarFeeds))
	m.HandleFunc("POST /api/v1/me/calendars/{id}/address", s.user(s.calendarAddress))
	m.HandleFunc("PUT /api/v1/me/calendars/{id}", s.user(s.calendarFeeds))
	m.HandleFunc("DELETE /api/v1/me/calendars/{id}", s.user(s.calendarFeeds))
	m.HandleFunc("GET /api/v1/next", s.user(s.nextUp))
	m.HandleFunc("GET /api/v1/signals", s.user(s.signals))
	m.HandleFunc("POST /api/v1/signals", s.user(s.signalOver))
	for _, method := range []string{"POST", "GET", "DELETE"} {
		m.HandleFunc(method+" /mcp", s.mcpServe) // its own door for tokens (mcp.go)
	}

	m.HandleFunc("POST /share", s.share) // the phone's share sheet (share.go)

	m.HandleFunc("GET /api/v1/offline", s.user(s.offlinePlan))
	m.HandleFunc("GET /ui/", s.static(assets))
	m.HandleFunc("GET /icon.svg", s.icon)
	// The service worker is served from the app's root, so that its scope is
	// the whole app and not just /ui/.
	m.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(sw)
	})
	// Every other GET is a UI route: the same shell, routing is client-side.
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			fail(w, fmt.Errorf("%w: no such API route %s", core.ErrNotFound, r.URL.Path))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", a.csp)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(a.shell)
	})
}

// asset is one embedded UI file, ready to serve: gzipped once at startup, with
// a content hash as ETag so that browsers revalidate cheaply.
type asset struct {
	ctype string
	raw   []byte
	gz    []byte
	etag  string
}

func loadAssets() map[string]asset {
	types := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
		".json": "application/json", ".html": "text/html; charset=utf-8", ".svg": "image/svg+xml",
		".png": "image/png", ".webmanifest": "application/manifest+json"}
	assets := map[string]asset{}
	err := fs.WalkDir(uiFS, "ui", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := uiFS.ReadFile(path)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Write(raw)
		zw.Close()
		sum := sha256.Sum256(raw)
		assets[strings.TrimPrefix(path, "ui")] = asset{types[pathpkg.Ext(path)], raw, buf.Bytes(), `"` + hex.EncodeToString(sum[:8]) + `"`}
		return nil
	})
	if err != nil {
		panic(err)
	}
	return assets
}

func (s *Server) static(assets map[string]asset) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Under ui/<build>/ a file never changes: it may be kept for good.
		// A build that is not this binary's is gone.
		path, versioned, current := staticBuild(r.URL.Path, s.app.build)
		a, ok := assets[path]
		if !ok || !current {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", a.ctype)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache") // revalidate: the files change with the binary
		if versioned {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		h.Set("ETag", a.etag)
		h.Set("Vary", "Accept-Encoding")
		if r.Header.Get("If-None-Match") == a.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		body := a.raw
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.Set("Content-Encoding", "gzip")
			body = a.gz
		}
		h.Set("Content-Length", strconv.Itoa(len(body)))
		w.Write(body)
	}
}

// icon is the logo in this server's own colours (config.yaml, server.logo
// and server.logo_bg), for the browser's tab and the sign-in page: two
// servers in two tabs are told apart at a glance. Without colours of its own
// it is the usual one.
func (s *Server) icon(w http.ResponseWriter, r *http.Request) {
	fg, bg := cmpOr(s.Look.Logo, "#fff"), cmpOr(s.Look.LogoBG, "#7c4dff")
	etag := `"` + strings.TrimPrefix(fg, "#") + "-" + strings.TrimPrefix(bg, "#") + `"`
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache") // it changes with config.yaml
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// The colours are checked at start to be "#rrggbb" (serve.go).
	fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" width="32" height="32"><title>gtd</title>`+
		`<rect width="32" height="32" rx="9" fill="%s"/><circle cx="11.2" cy="9.4" r="1.7" fill="%s"/><circle cx="20.8" cy="9.4" r="1.7" fill="%s"/>`+
		`<path d="M9 18.8l4.6 4.6 9.2-8.8" fill="none" stroke="%s" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/></svg>`, bg, fg, fg, fg)
}

// t returns a catalog text. The server uses the same catalogs as the client (D-09).
func (s *Server) t(lang, key string) string {
	if v, ok := s.app.catalogs[lang][key]; ok {
		return v
	}
	if v, ok := s.app.catalogs["en"][key]; ok {
		return v
	}
	return key
}

func (s *Server) today() string { return s.st.Now().Format(time.DateOnly) }

// lang returns the user's UI language: their setting, else Accept-Language.
func (s *Server) lang(r *http.Request, user string) string {
	if u := s.st.User(user); u != nil && s.app.catalogs[u.Lang] != nil {
		return u.Lang
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if l := strings.SplitN(tag, "-", 2)[0]; s.app.catalogs[l] != nil {
			return l
		}
	}
	return "en"
}

// ---- login and sessions ----

func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// sessionUser returns the user of the request's session cookie and slides
// the session's expiry (at most one write per day).
func (s *Server) sessionUser(r *http.Request) (string, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return "", false
	}
	sess := s.st.GetSession(c.Value)
	now := s.st.Now()
	if sess == nil || now.After(sess.Expires) {
		return "", false
	}
	if sess.Expires.Sub(now) < sessionTTL-24*time.Hour {
		sess.Expires = now.Add(sessionTTL)
		s.st.PutSession(c.Value, *sess)
	}
	s.saw(sess.User, now, false)
	return sess.User, true
}

// presence is when a user last logged in on the web and last used a web
// session. It is user state: shown to the admin, not exported.
type presence struct {
	Login time.Time `json:"login"`
	Seen  time.Time `json:"seen"`
}

const (
	presenceKey  = "presence"
	presenceStep = 5 * time.Minute
)

// saw notes that the user is here: at a login, and otherwise at most once in
// presenceStep, so that reading pages does not write on every request.
func (s *Server) saw(user string, now time.Time, login bool) {
	a := s.app
	a.mu.Lock()
	fresh := !login && now.Sub(a.seen[user]) < presenceStep
	if !fresh {
		a.seen[user] = now
	}
	a.mu.Unlock()
	if fresh {
		return
	}
	var p presence
	s.st.GetUserState(user, presenceKey, &p)
	if p.Seen = now; login {
		p.Login = now
	}
	s.st.PutUserState(user, presenceKey, p)
}

// setCookie sets the session cookie. It is Secure when the server is set up
// for https, and for any request that arrived over TLS itself (a server
// reached through a gateway ends TLS in this process).
func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: Prefix + "/", MaxAge: maxAge,
		HttpOnly: true, Secure: s.SecureCookies || r.TLS != nil, SameSite: http.SameSiteLaxMode})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if user, named := s.proxyUser(r); named {
		// The site signs its users in: whoever it names and gtd knows is in
		// already, and whoever gtd does not know gets no second way.
		s.noAccess(w, r, user)
		return
	}
	var in struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	in.User = strings.ToLower(strings.TrimSpace(in.User))
	now := s.st.Now()
	a := s.app
	a.mu.Lock()
	f := a.failures[in.User]
	locked := f != nil && f.count >= maxFailures && now.Before(f.until)
	a.mu.Unlock()
	if locked {
		w.Header().Set("Retry-After", "60")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]string{"error": "login.locked"})
		return
	}
	u := s.st.User(in.User)
	// Compare against a dummy hash for unknown users, so timing does not tell them apart.
	hash := "$2a$10$7EqJtq98hPqEX7fNZaFWoOe5.rjZ1sM5cG9JjY0bZ1mT1uQe1mQeS"
	if u != nil && !u.Service && u.PasswordHash != "" {
		hash = u.PasswordHash
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil || u == nil || u.PasswordHash == "" {
		a.mu.Lock()
		if f == nil || now.After(f.until) {
			f = &failure{}
			a.failures[in.User] = f
		}
		f.count++
		f.until = now.Add(time.Minute)
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "login.failed"})
		return
	}
	a.mu.Lock()
	delete(a.failures, in.User)
	a.mu.Unlock()
	if u.Disabled {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]string{"error": "login.disabled"})
		return
	}
	id := newToken()
	if err := s.st.PutSession(id, store.Session{User: u.ID, Created: now, Expires: now.Add(sessionTTL), Device: r.UserAgent()}); err != nil {
		fail(w, err)
		return
	}
	s.saw(u.ID, now, true)
	s.setCookie(w, r, id, int(sessionTTL/time.Second))
	reply(w, map[string]string{"user": u.ID})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.st.DeleteSession(c.Value)
	}
	s.setCookie(w, r, "", -1)
	reply(w, map[string]bool{"ok": true})
}

func (s *Server) setPassword(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if len(in.Password) < 8 || len(in.Password) > 72 {
		return fmt.Errorf("%w: a password has 8 to 72 characters", core.ErrInvalid)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.st.UpdateUser(r.PathValue("id"), func(u *core.User) error {
		if u.Service {
			return fmt.Errorf("%w: service user %q has no web login", core.ErrInvalid, u.ID)
		}
		u.PasswordHash = string(hash)
		return nil
	}); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

// changePassword lets a signed-in user set a new password. It asks for the
// current one, counts wrong attempts like the login does, and ends the user's
// other sessions.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Current  string `json:"current"`
		Password string `json:"password"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	u := s.st.User(a.user)
	now := s.st.Now()
	ap := s.app
	ap.mu.Lock()
	f := ap.failures[a.user]
	locked := f != nil && f.count >= maxFailures && now.Before(f.until)
	ap.mu.Unlock()
	if locked {
		return &keyError{http.StatusTooManyRequests, "login.locked", "current"}
	}
	if u == nil || u.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Current)) != nil {
		ap.mu.Lock()
		if f == nil || now.After(f.until) {
			f = &failure{}
			ap.failures[a.user] = f
		}
		f.count++
		f.until = now.Add(time.Minute)
		ap.mu.Unlock()
		return &keyError{http.StatusBadRequest, "password.wrong", "current"}
	}
	if len(in.Password) < 8 || len(in.Password) > 72 {
		return &keyError{http.StatusBadRequest, "password.length", "password"}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.st.UpdateUser(a.user, func(u *core.User) error { u.PasswordHash = string(hash); return nil }); err != nil {
		return err
	}
	keep := ""
	if c, err := r.Cookie(cookieName); err == nil {
		keep = c.Value
	}
	if err := s.st.DeleteSessions(a.user, keep); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

// keyError is an error the client shows from its catalog: an i18n key and the
// field it belongs to.
type keyError struct {
	status     int
	key, field string
}

func (e *keyError) Error() string { return e.key }

// ---- me ----

func (s *Server) me(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	if tz := r.URL.Query().Get("tz"); tz != "" {
		s.zoneOf(a.user, tz) // remembered for pages that do not name it; a zone nobody knows is ignored
	}
	u := s.st.User(a.user)
	contexts := u.PersonalContexts
	if contexts == nil {
		contexts = []string{}
	}
	// Someone who has clarified nothing yet (there is nothing of theirs but
	// captures) is new: the capture page then points to Getting started.
	fresh := true
	for _, sp := range v.Spaces() {
		if st, err := v.State(sp.ID); err == nil {
			st.Each(func(it *core.Item) { fresh = fresh && it.Kind == core.KindCapture })
		}
	}
	return reply(w, map[string]any{
		"new": fresh,
		"user": map[string]any{"id": u.ID, "name": u.Name, "admin": slices.Contains(s.Admins, u.ID), "personal_contexts": contexts, "coach": !u.NoCoach,
			"aliases": append([]string{}, u.Aliases...)},
		"ai":       s.aiInfo(a.user),
		"lang":     s.lang(r, a.user),
		"pin":      s.hasPIN(a.user), // has a PIN for confidential notes
		"contacts": len(s.book(a.user).Contacts),
		"spaces":   v.Spaces(),
		"today":    s.today(),
		"review":   s.reviewInfo(a.user),
		"presets":  wizard.DatePresets(s.today()),
		"server":   s.st.Server().Name,
		"version":  Version(),
		"speech":   s.speechInfo(a.user), // whether recordings can be transcribed, and by what
		"look":     s.Look,               // this server's own colours, if it has any
		"sso":      map[string]any{"on": s.ProxyAuth.Header != "", "logout": s.ProxyAuth.Logout, "password": u.PasswordHash != ""},
		"links":    linkNames(s.userLinks(a.user)),
		"switch":   switches(s.userLinks(a.user), s.flags(a.user)), // linked servers whose pages the title bar can jump to
		"recent":   s.recentTo(a.user),                             // whom they last captured for: chips on the capture page
		"users":    s.colleagues(a.user),                           // who else is on this server: an action can be given to them
		"names":    s.names(a.user),                                // … and what each is called, by ID
		"agents":   s.agentNames(a.user, nil, nil),                 // the user's assistants by name: "@" in a thread asks one
	})
}

func (s *Server) setMe(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Lang             *string   `json:"lang"`
		PersonalContexts *[]string `json:"personal_contexts"`
		Aliases          *[]string `json:"aliases"`
		ReviewWeekday    *int      `json:"review_weekday"` // 1 Monday … 7 Sunday, 0 none
		Coach            *bool     `json:"coach"`          // hints for learning the method
	}
	if err := body(r, &in); err != nil {
		return err
	}
	err := s.st.UpdateUser(a.user, func(u *core.User) error {
		if in.Lang != nil {
			if s.app.catalogs[*in.Lang] == nil {
				return fmt.Errorf("%w: language %q", core.ErrInvalid, *in.Lang)
			}
			u.Lang = *in.Lang
		}
		if in.Coach != nil {
			u.NoCoach = !*in.Coach
		}
		if in.ReviewWeekday != nil {
			if *in.ReviewWeekday < 0 || *in.ReviewWeekday > 7 {
				return fmt.Errorf("%w: review_weekday %d (1 Monday to 7 Sunday, 0 none)", core.ErrInvalid, *in.ReviewWeekday)
			}
			u.ReviewWeekday = *in.ReviewWeekday
		}
		if in.Aliases != nil {
			u.Aliases = nil
			for _, n := range *in.Aliases {
				if n = strings.Join(strings.Fields(n), " "); n != "" && len([]rune(n)) <= 40 && !slices.Contains(u.Aliases, n) {
					u.Aliases = append(u.Aliases, n)
				}
			}
		}
		if in.PersonalContexts != nil {
			list, err := core.CleanContexts(*in.PersonalContexts)
			if err != nil {
				return err
			}
			u.PersonalContexts = nil
			if len(list) > 0 {
				u.PersonalContexts = list
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.me(w, r, a)
}

// ---- items ----

func (s *Server) item(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		// Not theirs, but shared with them: the item alone, to read.
		if sh, e := v.Shared(r.PathValue("id")); e == nil {
			return reply(w, s.sharedView(v, sh, s.lang(r, a.user)))
		}
		return err
	}
	iv, err := s.itemView(v, it, s.lang(r, a.user), s.today(), s.notesOpen(r))
	if err != nil {
		return err
	}
	if lockedItem(v, it) {
		noKeep(w) // never onto a device, also while it is unlocked here
	}
	w.Header().Set("ETag", strconv.FormatUint(it.Rev, 10))
	return reply(w, iv)
}

func (s *Server) items(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	st, err := v.State(q.Get("space"))
	if err != nil {
		return err
	}
	match := func(want, have string) bool { return want == "" || want == have }
	var list []*core.Item
	st.Each(func(it *core.Item) {
		if match(q.Get("kind"), it.Kind) && match(q.Get("state"), it.State) && (q.Get("project") == "" || it.ForProject(q.Get("project"))) &&
			match(q.Get("owner"), it.Owner) && match(q.Get("context"), it.Context) && (q.Get("area") == "" || core.UnderArea(st, it, q.Get("area"))) {
			list = append(list, it)
		}
	})
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return reply(w, briefs(st, list, s.today(), nil))
}

// Prompt asks the user for a follow-up decision after an op.
type Prompt struct {
	Type    string `json:"type"` // next_action: the project has no next action left
	Space   string `json:"space"`
	Project string `json:"project"`
	Title   string `json:"title"`
	Rev     uint64 `json:"rev"`
}

// postOps applies ops to one space in one batch (SPEC §9). A create op
// without an item ID gets one here: clients do not generate IDs.
func (s *Server) postOps(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Space string    `json:"space"`
		Ops   []core.Op `json:"ops"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if len(in.Ops) == 0 || len(in.Ops) > 50 {
		return fmt.Errorf("%w: want 1 to 50 ops", core.ErrInvalid)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	for i := range in.Ops {
		op := &in.Ops[i]
		if op.Via == "" || op.Via == core.ViaLink || op.Via == core.ViaDocs {
			op.Via = "web" // what a linked server sent, or a sync, is marked by the server only
		}
		if op.Type == core.OpCreate {
			var m map[string]json.RawMessage
			if err := json.Unmarshal(op.Payload, &m); err != nil {
				return fmt.Errorf("%w: create payload: %v", core.ErrInvalid, err)
			}
			if _, ok := m["id"]; !ok {
				m["id"], _ = json.Marshal(s.st.NewID())
				op.Payload, _ = json.Marshal(m)
			}
		}
	}
	// Thread entries for an item that was shared with them, in a space that
	// is not theirs.
	if logged, ok, err := s.sharedOps(v, in.Space, in.Ops); ok {
		if err != nil {
			return err
		}
		return reply(w, map[string]any{"ops": logged, "prompts": []Prompt{}})
	}
	if err := s.guardOps(r, v, a.user, in.Ops); err != nil {
		return err
	}
	if err := s.agentGuard(v, a.user, in.Space, in.Ops); err != nil {
		return err
	}
	logged, err := v.Apply(in.Space, in.Ops...)
	if err == nil {
		err = s.handToAgents(v, a.user, logged)
	}
	if err != nil {
		return err
	}
	if logged == nil {
		logged = []core.Op{}
	}
	out := map[string]any{"ops": logged, "prompts": s.prompts(v, in.Space, logged)}
	if unseen := s.unseenMentions(a.user, logged); len(unseen) > 0 {
		out["unseen_mentions"] = unseen // named in a thread entry, and cannot see the item: not told
	}
	return reply(w, out)
}

// prompts: when an action was completed and its project has no next action
// left, ask for one (SPEC §5.3).
func (s *Server) prompts(v *store.View, space string, logged []core.Op) []Prompt {
	out := []Prompt{}
	st, err := v.State(space)
	if err != nil {
		return out
	}
	seen := map[string]bool{}
	var rolls map[string]core.Rollup
	for _, op := range logged {
		it := st.Item(op.Item)
		if op.Type != core.OpTransition || it == nil || it.Kind != core.KindAction || it.State != core.StDone {
			continue
		}
		// Every project the action counted for is asked about once: its
		// home project and the ones it also counted for. A project that
		// rests on a live foundation is not stuck and is not asked about.
		for _, id := range it.Projects() {
			if seen[id] {
				continue
			}
			seen[id] = true
			if rolls == nil {
				rolls = core.Rollups(st, s.today())
			}
			if p := st.Item(id); p != nil && p.Kind == core.KindProject && p.State == core.StActive && rolls[id].Stuck() {
				out = append(out, Prompt{"next_action", space, p.ID, p.Title, p.Rev})
			}
		}
	}
	return out
}

type commentView struct {
	*core.Comment
	AuthorName string `json:"author_name"`
	BodyHTML   string `json:"body_html"`
	// Markdown is the entry as text to paste elsewhere (portable).
	Markdown string `json:"markdown,omitempty"`
	// New: one of the reader's undismissed notices is about this entry.
	// The page marks it until the notice is dismissed.
	New bool `json:"new,omitempty"`
	// A comment that belongs to a decision of an agent's work (core.Decisions).
	// The first one of each decision says where the decision stands.
	InDecision bool          `json:"in_decision,omitempty"`
	Decision   *decisionView `json:"decision,omitempty"`
}

type decisionView struct {
	Key   string `json:"key"`
	Open  bool   `json:"open"`
	Waits bool   `json:"waits"` // the agent's word was the last: it is the reader's turn
}

func (s *Server) comments(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	var list []*core.Comment
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		// The thread of an item that was shared with them.
		sh, e := v.Shared(r.PathValue("id"))
		if e != nil {
			return err
		}
		if it, list, err = sh, nil, nil; true {
			if list, err = v.SharedComments(sh.ID); err != nil {
				return err
			}
		}
	} else {
		if list, err = v.Comments(it.Space, it.ID); err != nil {
			return err
		}
		if lockedItem(v, it) {
			noKeep(w)
		}
		if s.veiled(r, v, it) {
			list = nil // the thread opens with the note
		}
	}
	tk := s.tokensFor(v, it, s.lang(r, a.user))
	out := []commentView{}
	first, part := map[*core.Comment]*decisionView{}, map[*core.Comment]bool{}
	for _, d := range core.Decisions(list) {
		first[d.Entries[0]] = &decisionView{Key: d.Key, Open: d.Open(), Waits: d.Waits}
		for _, c := range d.Entries {
			part[c] = true
		}
	}
	fresh := map[string]bool{}
	if notes, err := s.notices(v); err == nil {
		for _, n := range notes {
			if n.Item == it.ID && n.Comment != "" {
				fresh[n.Comment] = true
			}
		}
	}
	for _, c := range list {
		cv := commentView{Comment: c, AuthorName: c.Author, BodyHTML: renderMarkdown(c.Body, tk), Markdown: portable(c.Body, tk), InDecision: part[c], Decision: first[c], New: fresh[c.ID]}
		if u := s.st.User(c.Author); u != nil {
			cv.AuthorName = u.Name
		}
		out = append(out, cv)
	}
	return reply(w, out)
}

// upload stores one file as a blob. The client then attaches it with an op.
func (s *Server) upload(w http.ResponseWriter, r *http.Request, a actor) error {
	mr, err := r.MultipartReader()
	if err != nil {
		return fmt.Errorf("%w: %v", core.ErrInvalid, err)
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			return fmt.Errorf("%w: no file part", core.ErrInvalid)
		}
		if p.FormName() != "file" {
			continue
		}
		sha, size, err := s.st.PutBlob(io.LimitReader(p, maxAttachment+1))
		if err != nil {
			return err
		}
		if size > maxAttachment {
			return fmt.Errorf("%w: attachment %q is larger than %d MB", core.ErrInvalid, p.FileName(), maxAttachment>>20)
		}
		return reply(w, core.Attachment{SHA256: sha, Name: p.FileName(), MIME: p.Header.Get("Content-Type"), Size: size})
	}
}

// attachment serves a blob the user can reach through one of their items.
func (s *Server) attachment(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	sha := r.PathValue("sha")
	att, ok := v.Blob(sha)
	if !ok {
		att, ok = v.SharedBlob(sha) // a file of an item that was shared with them
	}
	if !ok || !core.ValidSHA256(sha) || !s.blobOpen(r, v, sha) {
		return fmt.Errorf("%w: attachment %s", core.ErrNotFound, sha)
	}
	disposition := "attachment"
	if strings.HasPrefix(att.MIME, "image/") || att.MIME == "application/pdf" {
		disposition = "inline"
	}
	if att.MIME != "" {
		w.Header().Set("Content-Type", att.MIME)
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disposition, att.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'") // an uploaded file never runs script
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, s.st.BlobPath(sha))
	return nil
}

// render previews Markdown the user is editing (the client never renders it).
func (s *Server) render(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Item string `json:"item"`
		Text string `json:"text"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, _ := v.Find(in.Item)
	return reply(w, map[string]string{"html": renderMarkdown(in.Text, s.tokensFor(v, it, s.lang(r, a.user)))})
}

// pick is the link picker's title search (SPEC §3.3).
func (s *Server) pick(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	out := []Named{}
	for _, sp := range v.Spaces() {
		items, _ := v.Items(sp.ID, func(it *core.Item) bool {
			return it.State != core.StTrashed && it.Kind != core.KindCapture && strings.Contains(strings.ToLower(it.Title), q)
		})
		for _, it := range items {
			out = append(out, Named{it.ID, it.Title, it.State, it.Owner, it.Kind})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { // titles that start with the query first
		pi, pj := strings.HasPrefix(strings.ToLower(out[i].Title), q), strings.HasPrefix(strings.ToLower(out[j].Title), q)
		return pi && !pj
	})
	if len(out) > 8 {
		out = out[:8]
	}
	return reply(w, out)
}

// ---- lists ----

// notice is what "From others" says about one item: the latest of the
// lines about it, how many there are, and their numbers, to dismiss them
// together.
type notice struct {
	core.Notification
	Title string   `json:"title"`
	N     int      `json:"n"`
	Seqs  []uint64 `json:"seqs"`
	Holds bool     `json:"holds,omitempty"` // an agent still needs the user: not to be dismissed
}

// notices returns the user's undismissed notifications. "An agent needs
// you" is not for the user to dismiss: it is a thing to do. It is settled
// here instead, once the item no longer needs them (they answered, decided
// or closed it, or the agent said more).
func (s *Server) notices(v *store.View) ([]core.Notification, error) {
	all, err := v.Notifications()
	if err != nil {
		return nil, err
	}
	var out []core.Notification
	for _, n := range all {
		if n.Dismissed {
			continue
		}
		// What it was about was removed with the trash: nothing to open.
		if _, err := v.Find(n.Item); n.Item != "" && errors.Is(err, core.ErrNotFound) && s.st.ItemAnywhere(n.Item) == nil {
			if err := v.Dismiss(n.Seq); err != nil {
				return nil, err
			}
			continue
		}
		if n.Type == core.NoteAgentNeedsYou && !s.needsUser(v, n.Item) {
			if err := v.Dismiss(n.Seq); err != nil {
				return nil, err
			}
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

func (s *Server) needsUser(v *store.View, id string) bool {
	it, err := v.Find(id)
	if err != nil {
		return false
	}
	thread, err := v.Comments(it.Space, it.ID)
	return err == nil && core.NeedsUser(it, thread)
}

func (s *Server) inbox(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	st, err := v.State(a.user)
	if err != nil {
		return err
	}
	caps, err := s.inboxQueue(v, a.user) // the order they will be processed in
	if err != nil {
		return err
	}
	all, err := s.notices(v)
	if err != nil {
		return err
	}
	notes := []notice{}
	for _, n := range all {
		// One line per item: a later notice about the same item replaces
		// the earlier one where that stood, and counts.
		if at := slices.IndexFunc(notes, func(x notice) bool { return n.Item != "" && x.Item == n.Item }); at >= 0 {
			notes[at].Notification, notes[at].N, notes[at].Seqs = n, notes[at].N+1, append(notes[at].Seqs, n.Seq)
			notes[at].Holds = notes[at].Holds || n.Type == core.NoteAgentNeedsYou
			continue
		}
		nt := notice{Notification: n, N: 1, Seqs: []uint64{n.Seq}, Holds: n.Type == core.NoteAgentNeedsYou}
		if it, err := v.Find(n.Item); err == nil {
			nt.Title = it.Title
		} else if it, err := v.Shared(n.Item); err == nil {
			nt.Title = it.Title // shared with them, from a space that is not theirs
		}
		notes = append(notes, nt)
	}
	// Which captures have the model's proposals waiting (the fast lane, ai_inbox.go).
	ready, unasked := s.inboxReady(v, a.user, caps)
	out := map[string]any{"captures": briefs(st, caps, s.today(), nil), "notifications": notes, "shared": len(v.SharedItems()), "proposed": ready, "unasked": unasked, "reading": s.reading(a.user)}
	if n := s.inboxNote(v, a.user, s.lang(r, a.user)); n != nil {
		out["note"] = n
	}
	out["shared_notes"], out["today"] = s.sharedInboxNotes(v, s.lang(r, a.user)), s.today()
	return reply(w, out)
}

func (s *Server) dismiss(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: notification number", core.ErrInvalid)
	}
	if err := v.Dismiss(seq); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

// engage answers Engage and its tabs across all the user's spaces (SPEC §5.3).
func (s *Server) engage(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	today := s.today()
	until := s.st.Now().AddDate(0, 0, 14).Format(time.DateOnly)
	f := core.EngageFilter{Contexts: q["context"], Time: q.Get("time"), Energy: q.Get("energy"), Area: q.Get("area")}
	areas := []Named{}
	type entry struct {
		it *core.Item
		st *core.State
	}
	var all []entry
	contexts := []wizard.Option{}
	seen := map[string]bool{}
	active := core.Active{Contexts: []string{}, Time: []string{}, Energy: []string{}}
	unplaced, places := 0, map[string][]wizard.Option{}
	back := 0 // of what the user waits for: how much has come back to them
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindArea && it.State == core.StActive {
				areas = append(areas, Named{ID: it.ID, Title: core.AreaPath(st, it.ID)})
			}
		})
		mine := core.Engage(st, a.user, today, core.EngageFilter{})
		core.EngageActive(mine, f, &active)
		unplaced += len(core.Unplaced(mine))
		var list []*core.Item
		switch q.Get("tab") {
		case "place":
			// The pass that gives actions a place: those without one, and the
			// ones just given one in this pass (keep), so that their time and
			// energy can still be set. Each comes with its space's places.
			keep := strings.Split(q.Get("keep"), ",")
			for _, it := range mine {
				if it.Context == "" || slices.Contains(keep, it.ID) {
					list = append(list, it)
				}
			}
			places[sp.ID] = wizard.ContextOptions(core.Contexts(st, a.user))
		case "today":
			list = core.Today(st, a.user, today)
		case "waiting":
			list = core.WaitingFor(st, a.user)
		case "dates":
			list = core.Dated(st, until)
		default:
			list = core.Engage(st, a.user, today, f)
		}
		if q.Get("tab") == "" {
			// The page's first tab says how much of Waiting for is back.
			for _, it := range core.WaitingFor(st, a.user) {
				if _, signal := core.SignalKey(it.WaitingOn); signal && it.State == core.StWaiting {
					continue
				}
				what, err := cameBack(v, it)
				if err != nil {
					return err
				}
				if what != "" {
					back++
				}
			}
		}
		for _, it := range list {
			all = append(all, entry{it, st})
		}
		for _, o := range wizard.ContextOptions(core.Contexts(st, a.user)) {
			if !seen[o.Value] {
				seen[o.Value] = true
				contexts = append(contexts, o)
			}
		}
	}
	if tab := q.Get("tab"); tab == "" || tab == "today" || tab == "place" {
		// One order across spaces.
		items := make([]*core.Item, len(all))
		by := map[string]*core.State{}
		for i, e := range all {
			items[i], by[e.it.ID] = e.it, e.st
		}
		core.SortEngage(items, today)
		for i, it := range items {
			all[i] = entry{it, by[it.ID]}
		}
	}
	// Next actions: one per project, unless everything is asked for.
	more := map[string]int{}
	if q.Get("tab") == "" && q.Get("all") == "" {
		items := make([]*core.Item, len(all))
		by := map[string]*core.State{}
		for i, e := range all {
			items[i], by[e.it.ID] = e.it, e.st
		}
		items, more = core.Leads(items, today)
		all = all[:0]
		for _, it := range items {
			all = append(all, entry{it, by[it.ID]})
		}
	}
	// For the Engage page (group=1) the next actions are cut to the most
	// pressing first (limit), and then put where they belong: by area, in the
	// order of the tree, and within an area by project, so that what belongs
	// together is together. Within a group the pressing order stays. What
	// has no area comes last. Without group the list is by urgency alone,
	// which is what an assistant asks for.
	rest := 0
	placeKey := map[string]string{}
	grouped := q.Get("tab") == "" && q.Get("group") != ""
	if grouped {
		if n, _ := strconv.Atoi(q.Get("limit")); n > 0 && len(all) > n {
			rest = len(all) - n
			all = all[:n]
		}
		for _, e := range all {
			area, project := core.Place(e.st, e.it)
			key := "1"
			if area != "" {
				key = "0" + strings.ToLower(core.AreaPath(e.st, area))
			}
			key += "\x00"
			if p := e.st.Item(project); p != nil {
				key += strings.ToLower(p.Title) + "\x00" + p.ID
			}
			placeKey[e.it.ID] = key
		}
		sort.SliceStable(all, func(i, j int) bool { return placeKey[all[i].it.ID] < placeKey[all[j].it.ID] })
	}
	out := []Brief{}
	for _, e := range all {
		b := brief(e.st, e.it, today, nil)
		b.More = more[e.it.ID]
		if grouped {
			area, _ := core.Place(e.st, e.it)
			b.PlaceArea = core.AreaPath(e.st, area)
			if b.Project != "" {
				b.PlaceProject = b.Project
			}
		}
		if q.Get("tab") == "waiting" {
			b.Whom = core.Whom(e.st, e.it, a.user)
			key, signal := core.SignalKey(e.it.WaitingOn)
			b.Signal = signal && e.it.State == core.StWaiting
			switch b.Group = b.Whom; {
			case b.Signal:
				b.Group = core.SignalSource(key) // every change of one Gerrit under one heading
			default:
				if name := s.agentCalled(a.user, b.Whom); name != "" {
					b.Group, b.GroupAgent = name, true
				}
			}
			var err error
			// What waits for a signal waits for that, whatever anyone said.
			if !b.Signal {
				if b.Back, err = cameBack(v, e.it); err != nil {
					return err
				}
			}
			if b.Said, err = lastSaid(v, e.it); err != nil {
				return err
			}
			if b.Back != "" {
				back++
			}
		}
		out = append(out, b)
	}
	if q.Get("tab") == "waiting" {
		out = byWhom(out)
		// What has come back is the user's turn: first, whoever it was with.
		sort.SliceStable(out, func(i, j int) bool { return out[i].Back != "" && out[j].Back == "" })
	}
	slices.Sort(active.Contexts)
	slices.Sort(active.Time)
	slices.Sort(active.Energy)
	slices.SortFunc(areas, func(x, y Named) int { return strings.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title)) })
	return reply(w, map[string]any{"items": out, "contexts": contexts, "active": active, "unplaced": unplaced, "places": places, "areas": areas, "flags": s.flags(a.user), "rest": rest, "back": back})
}

// cameBack reads from an action's thread whether what the user waits for
// has come back to them (core.CameBack).
func cameBack(v *store.View, it *core.Item) (string, error) {
	thread, err := v.Comments(it.Space, it.ID)
	if err != nil {
		return "", err
	}
	what, _ := core.CameBack(thread)
	return what, nil
}

// lastSaid is the first line of the latest thing the other side said in an
// action's thread, an agent or whoever it was given to: where the work
// stands, in their words.
func lastSaid(v *store.View, it *core.Item) (string, error) {
	thread, err := v.Comments(it.Space, it.ID)
	if err != nil {
		return "", err
	}
	for i := len(thread) - 1; i >= 0; i-- {
		c := thread[i]
		if c.Deleted || c.From == "" || c.Outcome != "" || strings.TrimSpace(c.Body) == "" {
			continue
		}
		line, _, _ := strings.Cut(strings.TrimSpace(c.Body), "\n")
		if r := []rune(strings.TrimSpace(line)); len(r) > 160 {
			return string(r[:159]) + "…", nil
		} else {
			return string(r), nil
		}
	}
	return "", nil
}

// byWhom orders the Waiting for list by who is waited for: one group per
// name (however it is capitalised, written as it was first), the group with
// the longest wait first, in each group the longest wait first. What names
// nobody comes last.
func byWhom(list []Brief) []Brief {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Updated.Before(list[j].Updated) })
	var order []string
	groups := map[string][]Brief{}
	for _, b := range list {
		if b.Group == "" {
			b.Group = b.Whom
		}
		key := strings.ToLower(strings.TrimSpace(b.Group))
		if g := groups[key]; len(g) > 0 {
			if b.Group = g[0].Group; !b.Signal {
				b.Whom = g[0].Whom
			}
		} else if key != "" {
			order = append(order, key)
		}
		groups[key] = append(groups[key], b)
	}
	out := make([]Brief, 0, len(list))
	for _, key := range append(order, "") {
		out = append(out, groups[key]...)
	}
	return out
}

func (s *Server) projects(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	today := s.today()
	out := []Brief{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		var list []*core.Item
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindProject && it.State != core.StTrashed {
				list = append(list, it)
			}
		})
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		out = append(out, briefs(st, list, today, core.Rollups(st, today))...)
	}
	return reply(w, out)
}

func (s *Server) plan(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	if it.Kind != core.KindProject {
		return fmt.Errorf("%w: item %s is a %s, not a project", core.ErrInvalid, it.ID, it.Kind)
	}
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	p := plan(st, it, s.today())
	for _, h := range s.Embed.BelongHere(v, it, 5) {
		if n := st.Item(h.ID); n != nil {
			p.Suggested = append(p.Suggested, brief(st, n, s.today(), nil))
		}
	}
	p.Appointments = s.forProject(v, a.user, it.ID)
	return reply(w, p)
}

func (s *Server) board(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	space := q.Get("space")
	if space == "" {
		space = a.user
	}
	// space names one space, several ("a,b") or all of the user's ("*").
	if picked := strings.Split(space, ","); space == allSpaces || len(picked) > 1 {
		// One board over several spaces of the user. Areas and projects
		// belong to one space each, so those two filters do not apply here.
		var cols []Column
		for _, sp := range v.Spaces() {
			if space != allSpaces && !slices.Contains(picked, sp.ID) {
				continue
			}
			picked = slices.DeleteFunc(picked, func(id string) bool { return id == sp.ID })
			st, err := v.State(sp.ID)
			if err != nil {
				return err
			}
			part := board(st, s.today(), s.st.Now(), "", "", q.Get("field"))
			for i := range part {
				for j := range part[i].Items {
					part[i].Items[j].SpaceName = sp.Name
				}
			}
			cols = mergeColumns(cols, part, s.today())
		}
		if space != allSpaces && len(picked) > 0 {
			// Not one of the user's spaces: the same answer as for a single one.
			return fmt.Errorf("%w: space %q", core.ErrNotFound, picked[0])
		}
		return reply(w, map[string]any{"space": space, "options": &SpaceOptions{Areas: []Named{}, Projects: []Named{}, Actions: []Named{}}, "columns": cols})
	}
	st, err := v.State(space)
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"space": space, "options": spaceOptions(st, a.user),
		"columns": board(st, s.today(), s.st.Now(), q.Get("area"), q.Get("project"), q.Get("field"))})
}

// areas lists the areas of the user's spaces with their open project counts
// (SPEC §5.4 step 8 flags areas with none).
func (s *Server) areas(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	type area struct {
		Brief
		Projects int    `json:"projects"` // active, sub-areas included
		Actions  int    `json:"actions"`  // open, sub-areas included
		Depth    int    `json:"depth"`    // 0 for an area at the top
		Parent   string `json:"parent,omitempty"`
	}
	out := []area{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		var list []*core.Item
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindArea && it.State != core.StTrashed {
				list = append(list, it)
			}
		})
		// As a tree: each area followed by its sub-areas, by title, and
		// among the areas of one level the retired ones last.
		path := map[string]string{}
		var key func(it *core.Item, depth int) string
		key = func(it *core.Item, depth int) string {
			own := "0"
			if it.State != core.StActive {
				own = "1"
			}
			own += strings.ToLower(it.Title) + "\x00" + it.ID
			if p := st.Item(it.Parent); p != nil && p.Kind == core.KindArea && depth < 50 {
				return key(p, depth+1) + "\x01" + own
			}
			return own
		}
		for _, it := range list {
			path[it.ID] = key(it, 0)
		}
		sort.Slice(list, func(i, j int) bool { return path[list[i].ID] < path[list[j].ID] })
		for _, it := range list {
			projects, actions := core.AreaOpen(st, it.ID)
			active := 0
			for _, p := range projects {
				if p.State == core.StActive {
					active++
				}
			}
			out = append(out, area{brief(st, it, s.today(), nil), active, len(actions), strings.Count(core.AreaPath(st, it.ID), " › "), it.Parent})
		}
	}
	return reply(w, out)
}

func (s *Server) options(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	st, err := v.State(r.PathValue("id"))
	if err != nil {
		return err
	}
	return reply(w, spaceOptions(st, a.user))
}

// notes lists the notes of all the user's spaces, most recently changed
// first: the home of note-taking. Filters: state, project, area and q (every
// word must occur in title or body). With meaning=1 the notes that are close
// to q in meaning follow the ones that contain its words, nearest first.
// notesPage is how many notes the list sends at a time, and notesPageMax
// the most one request may ask for.
const (
	notesPage    = 50
	notesPageMax = 200
)

func (s *Server) notes(w http.ResponseWriter, r *http.Request, a actor) error {
	// What the words typed are matched against: a confidential note's text
	// only for someone who has unlocked it. No excerpt of it is shown either way.
	open := s.notesOpen(r)
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	words := strings.Fields(strings.ToLower(q.Get("q")))
	today := s.today()
	// The notes of the filter, and for those found by meaning their score.
	// Only the page asked for is turned into what the list shows.
	type found struct {
		st    *core.State
		it    *core.Item
		score float32
	}
	out := []found{}
	counts := map[string]int{}
	projects := []Named{}
	sources := []string{}                // the document sources notes follow or followed (IMPORT.md §8)
	wanted := func(it *core.Item) bool { // the filters besides words and state
		switch {
		case q.Get("project") != "" && !it.ForProject(q.Get("project")),
			q.Get("area") != "" && !it.InArea(q.Get("area")),
			q.Get("source") != "" && (it.Tracked == nil || it.Tracked.Source != q.Get("source")),
			q.Get("archived") == "0" && it.State == core.StArchived:
			return false
		}
		return true
	}
	// The words are looked for as Search does: in the text the store keeps
	// in lower case (title, body, fields, attached PDFs), a locked note's
	// title only.
	var matched map[string]bool
	if len(words) > 0 {
		matched = map[string]bool{}
		for _, m := range v.Grep(q.Get("q"), open) {
			matched[m.ID] = true
		}
	}
	hasWords := func(it *core.Item) bool { return matched == nil || matched[it.ID] }
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindProject && !finished(it.State) {
				projects = append(projects, Named{ID: it.ID, Title: it.Title, State: it.State})
			}
			if it.Kind != core.KindNote || it.State == core.StTrashed {
				return
			}
			if it.Tracked != nil && !slices.Contains(sources, it.Tracked.Source) {
				sources = append(sources, it.Tracked.Source)
			}
			if q.Get("space") != "" && sp.ID != q.Get("space") || !wanted(it) || !hasWords(it) {
				return
			}
			counts[it.State]++ // per state, within the other filters
			if state := q.Get("state"); state != "" && it.State != state {
				return
			}
			out = append(out, found{st, it, 0})
		})
	}
	// With words to filter by, a note that has them all in its title comes
	// before one that has them only in its text; within each, the most
	// recently changed first, as without a filter.
	inTitle := func(it *core.Item) bool {
		title := strings.ToLower(it.Title)
		for _, w := range words {
			if !strings.Contains(title, w) {
				return false
			}
		}
		return len(words) > 0
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := inTitle(out[i].it), inTitle(out[j].it); a != b {
			return a
		}
		if !out[i].it.Updated.Equal(out[j].it.Updated) {
			return out[i].it.Updated.After(out[j].it.Updated)
		}
		return out[i].it.ID < out[j].it.ID
	})
	sort.Slice(projects, func(i, j int) bool {
		return strings.ToLower(projects[i].Title)+projects[i].ID < strings.ToLower(projects[j].Title)+projects[j].ID
	})
	sort.Strings(sources)
	res := map[string]any{"counts": counts, "projects": projects, "sources": sources}
	if text := strings.TrimSpace(q.Get("q")); q.Get("meaning") != "" && text != "" && q.Get("similar") == "" {
		listed := map[string]bool{}
		for _, f := range out {
			listed[f.it.ID] = true
		}
		sem := s.Embed.Search(r.Context(), v, text, 60, nil)
		for _, h := range sem.Hits {
			st, err := v.State(h.Space)
			if err != nil {
				continue
			}
			it := st.Item(h.ID)
			if it == nil || listed[it.ID] || it.Kind != core.KindNote || it.State == core.StTrashed ||
				q.Get("space") != "" && it.Space != q.Get("space") || !wanted(it) {
				continue
			}
			// A note that has the words but another state is counted already.
			if hasWords(it) {
				continue
			}
			counts[it.State]++
			if state := q.Get("state"); state != "" && it.State != state {
				continue
			}
			out = append(out, found{st, it, h.Score})
		}
		res["meaning"] = map[string]string{"state": sem.State}
	}
	// The list comes in pages: offset says where one starts, limit how long
	// it is (notesPage if not given). The counts are of the whole filter.
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = notesPage
	}
	from, to := find.Page(len(out), offset, limit, notesPageMax)
	notes := []Brief{}
	for _, f := range out[from:to] {
		b := brief(f.st, f.it, today, nil)
		b.Excerpt, b.SpaceName, b.Score = excerpt(openBody(f.st, f.it), 180), f.st.Space.Name, f.score
		notes = append(notes, b)
	}
	res["notes"], res["total"], res["offset"] = notes, len(out), from
	if id := q.Get("similar"); id != "" {
		// The notes most like one note, nearest first, instead of the filtered
		// list. Only notes the user can see are compared (invariant 4).
		it, err := v.Find(id)
		if err != nil {
			return err
		}
		sim := s.Embed.SimilarTo(v, it, 12, func(x *core.Item) bool { return x.Kind == core.KindNote })
		similar := []Brief{}
		// The note itself comes first: what the others are compared with.
		if st, err := v.State(it.Space); err == nil {
			b := brief(st, it, today, nil)
			b.Excerpt, b.SpaceName, b.This = excerpt(openBody(st, it), 180), st.Space.Name, true
			similar = append(similar, b)
		}
		for _, h := range sim.Hits {
			if h.Score < s.Embed.SuggestThreshold {
				break // best first: the rest is not similar
			}
			st, err := v.State(h.Space)
			if err != nil {
				continue
			}
			if x := st.Item(h.ID); x != nil {
				b := brief(st, x, today, nil)
				b.Excerpt, b.SpaceName, b.Score = excerpt(openBody(st, x), 180), st.Space.Name, h.Score
				similar = append(similar, b)
			}
		}
		res["notes"], res["total"], res["offset"] = similar, len(similar), 0
		res["similar"] = map[string]string{"id": it.ID, "title": it.Title, "state": sim.State}
	}
	return reply(w, res)
}

// ideas lists what is parked: someday projects (themes that collect ideas)
// with the number of notes in each, and someday actions.
func (s *Server) ideas(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	today := s.today()
	themes, actions := []Brief{}, []Brief{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		notes := map[string]int{}
		var list []*core.Item
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindNote && it.Project != "" && it.State != core.StTrashed {
				notes[it.Project]++
			}
			if it.State == core.StSomeday && (it.Kind == core.KindProject || it.Kind == core.KindAction) {
				list = append(list, it)
			}
		})
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		for _, it := range list {
			b := brief(st, it, today, nil)
			b.SpaceName = sp.Name
			if it.Kind == core.KindProject {
				b.Notes = notes[it.ID]
				themes = append(themes, b)
			} else {
				actions = append(actions, b)
			}
		}
	}
	return reply(w, map[string]any{"themes": themes, "actions": actions})
}

// help returns the tutorial as HTML.
// unwrap joins the lines of a paragraph or list item that were broken for
// the editor: in notes a line break is meant, in these files it is not, and
// on a narrow screen it would cut sentences in two. Headings, table rows,
// list items and code blocks keep their lines.
func unwrap(doc string) string {
	starts := regexp.MustCompile("^\\s*([-*|#>]|[0-9]+\\.|```)")
	var out []string
	code := false
	for _, line := range strings.Split(doc, "\n") {
		fence := strings.HasPrefix(strings.TrimSpace(line), "```")
		prev := ""
		if len(out) > 0 {
			prev = out[len(out)-1]
		}
		join := !code && !fence && strings.TrimSpace(line) != "" && strings.TrimSpace(prev) != "" && !starts.MatchString(line) &&
			!strings.HasPrefix(strings.TrimSpace(prev), "|") && !strings.HasPrefix(strings.TrimSpace(prev), "#") && !strings.HasPrefix(strings.TrimSpace(prev), "```")
		if join {
			out[len(out)-1] = prev + " " + strings.TrimSpace(line)
		} else {
			out = append(out, line)
		}
		if fence {
			code = !code
		}
	}
	return strings.Join(out, "\n")
}

func (s *Server) help(w http.ResponseWriter, r *http.Request, a actor) error {
	// The manual is the reference, by topic; the tutorial is the
	// introduction to the method (GET /help?doc=intro).
	doc := manual
	if r.URL.Query().Get("doc") == "intro" {
		doc = tutorial
	}
	return reply(w, map[string]string{"html": renderMarkdown(unwrap(doc), tokens{})})
}

// putContexts sets a shared space's own contexts (besides the canonical
// ones): any member may. A personal space uses its user's own contexts.
func (s *Server) putContexts(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Contexts []string `json:"contexts"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	st, err := v.State(id) // members only
	if err != nil {
		return err
	}
	if st.Space.Kind != core.SpaceShared {
		return fmt.Errorf("%w: space %q is personal: its contexts are the user's own (settings)", core.ErrInvalid, id)
	}
	contexts, err := core.CleanContexts(in.Contexts)
	if err != nil {
		return err
	}
	if err := s.st.UpdateSpace(id, func(sp *core.Space) error { sp.Contexts = contexts; return nil }); err != nil {
		return err
	}
	return reply(w, map[string]any{"contexts": contexts})
}

// putPeople sets the people a space keeps an agenda for who have no account
// here: a boss, a customer. Each gets an "Agenda · name" context. A name
// that actions still use as their context cannot be removed.
func (s *Server) putPeople(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		People []string `json:"people"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	st, err := v.State(id) // members only
	if err != nil {
		return err
	}
	people, err := core.CleanPeople(st.Space, in.People)
	if err != nil {
		return err
	}
	for _, old := range st.Space.People {
		if slices.Contains(people, old) {
			continue
		}
		used, err := v.Items(id, func(it *core.Item) bool { return it.Context == "agenda:"+old })
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return fmt.Errorf("%w: %d actions in space %s still have the context of %q (for example %s)", core.ErrConflict, len(used), id, old, used[0].ID)
		}
	}
	if err := s.st.UpdateSpace(id, func(sp *core.Space) error { sp.People = people; return nil }); err != nil {
		return err
	}
	return reply(w, map[string]any{"people": people})
}

// ---- templates (SPEC §7): a YAML textarea with validation ----

func (s *Server) getTemplates(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	st, err := v.State(r.PathValue("id"))
	if err != nil {
		return err
	}
	text := ""
	if len(st.Space.Templates) > 0 {
		y, err := yaml.Marshal(map[string]any{"templates": st.Space.Templates})
		if err != nil {
			return err
		}
		text = string(y)
	}
	return reply(w, map[string]string{"yaml": text})
}

func (s *Server) putTemplates(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		YAML string `json:"yaml"`
	}
	if err := body(r, &in); err != nil {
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
	var doc struct {
		Templates []core.Template `yaml:"templates"`
	}
	dec := yaml.NewDecoder(strings.NewReader(in.YAML))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: %v", core.ErrInvalid, err)
	}
	if err := core.ValidateTemplates(doc.Templates); err != nil {
		return err
	}
	if err := s.st.UpdateSpace(id, func(sp *core.Space) error { sp.Templates = doc.Templates; return nil }); err != nil {
		return err
	}
	return s.getTemplates(w, r, a)
}

// ---- wizards (SPEC §5) ----

// wizardStart begins a wizard: clarify on the oldest capture of the inbox (or
// the given one), note on a note with open task lines.
func (s *Server) wizardStart(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Item  string `json:"item"`
		Space string `json:"space"` // sweep: the space to sweep (default: the personal space)
		Skip  int    `json:"skip"`  // sweep: clusters to pass over
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	if r.PathValue("kind") == "review" {
		return s.reviewStart(w, r, v)
	}
	ws := &wizardSession{user: a.user, kind: r.PathValue("kind"), started: s.st.Now()}
	var it *core.Item
	switch ws.kind {
	case "clarify":
		ws.space = a.user
		caps, err := s.inboxQueue(v, a.user)
		if err != nil {
			return err
		}
		ws.later = len(caps) > 1
		for _, c := range caps {
			if in.Item == c.ID || in.Item == "" && it == nil {
				it = c
			}
		}
		if it == nil {
			if in.Item != "" {
				return fmt.Errorf("%w: capture %s in your inbox", core.ErrNotFound, in.Item)
			}
			return reply(w, map[string]any{"done": true, "empty": true})
		}
		if s.veiled(r, v, it) {
			return errNoteLocked // "no sharing": processed where it is unlocked
		}
		ws.clarify = wizard.StartClarify(it)
		// A capture that mentions a protected term opens with the tier the
		// term raises it to: what it becomes is then marked so, whatever
		// happens to its wording. The user can choose otherwise.
		if own, err := v.State(it.Space); err == nil {
			if eff := core.Effective(own, it); eff.Why == core.WhyTerm {
				ws.clarify.Values["restrict"] = eff.Tier
			}
		}
		// The space picked at capture is the one the panel opens with, so its
		// projects, contexts and people are the ones offered from the start.
		if hint := s.spaceHint(a.user, it.ID); hint != "" && hint != a.user {
			if _, err := v.State(hint); err == nil {
				ws.space, ws.clarify.Values["space"] = hint, hint
			}
		}
		// A capture from a token bound to an area opens with that area.
		if hint := s.areaHint(a.user, it.ID); hint != "" {
			if st, err := v.State(ws.space); err == nil {
				if ar := st.Item(hint); ar != nil && ar.Kind == core.KindArea && ar.State != core.StTrashed {
					ws.clarify.Values["area"] = hint
				}
			}
		}
		// What the model proposed when the whole inbox was read (the fast
		// lane): offered at the fields from the start, chosen by no one yet.
		ws.proposed = s.storedProposal(a.user, it, ws.space)
		// Top-3 similar items (a duplicate above the threshold) and the three
		// nearest projects, if the capture has been embedded by now.
		sim := s.Embed.SimilarTo(v, it, 3, func(x *core.Item) bool { return x.Kind != core.KindCapture })
		for _, h := range sim.Hits {
			if x, err := v.Item(h.Space, h.ID); err == nil && h.Score >= s.Embed.SuggestThreshold {
				ws.similar = append(ws.similar, wizard.Similar{ID: x.ID, Space: x.Space, Title: x.Title, Kind: x.Kind, State: x.State,
					Score: h.Score, Duplicate: h.Score >= s.Embed.DupThreshold})
			}
		}
		for _, h := range s.Embed.Projects(v, it, 3) {
			ws.projects = append(ws.projects, h.ID)
		}
		// From an agent at work on a task: that task's project comes first
		// among the suggestions, and the panel opens with the project's space.
		if hint := s.projectHint(a.user, it.ID); hint != "" {
			if p, err := v.Find(hint); err == nil && p.Kind == core.KindProject && (p.State == core.StActive || p.State == core.StSomeday) {
				ws.projects = append([]string{p.ID}, slices.DeleteFunc(ws.projects, func(id string) bool { return id == p.ID })...)
				if p.Space != ws.space {
					ws.space, ws.clarify.Values["space"] = p.Space, p.Space
				}
			}
		}
	case "note":
		if it, err = v.Find(in.Item); err != nil {
			return err
		}
		if s.veiled(r, v, it) {
			return errNoteLocked
		}
		ok := false
		if ws.note, ok = wizard.StartNote(it); !ok {
			return fmt.Errorf("%w: item %s has no open task lines", core.ErrInvalid, it.ID)
		}
		ws.space = it.Space
		for _, h := range s.Embed.Projects(v, it, 3) {
			ws.projects = append(ws.projects, h.ID)
		}
	case "sweep":
		// One cluster of unsorted notes per session (SPEC §5.7). The clusters
		// are computed again each time: filing notes changes them.
		if ws.space = in.Space; ws.space == "" {
			ws.space = a.user
		}
		if _, err := v.State(ws.space); err != nil {
			return err
		}
		clusters, state := s.Embed.Clusters(v, ws.space)
		if in.Skip < 0 || in.Skip >= len(clusters) {
			return reply(w, map[string]any{"done": true, "empty": true, "state": state, "total": len(clusters)})
		}
		c := clusters[in.Skip]
		var notes []*core.Item
		for _, id := range c.IDs {
			if n, err := v.Item(ws.space, id); err == nil {
				notes = append(notes, n)
			}
		}
		ws.sweep = wizard.StartSweep(notes, c.Cohesion, c.Loose, in.Skip+1, len(clusters))
		if len(notes) > 0 {
			it = notes[0] // the note nearest to the centre stands for the cluster
			for _, h := range s.Embed.Projects(v, it, 3) {
				ws.projects = append(ws.projects, h.ID)
			}
		}
	default:
		return fmt.Errorf("%w: wizard %q", core.ErrNotFound, ws.kind)
	}
	if it == nil {
		return reply(w, map[string]any{"done": true, "empty": true})
	}
	env, err := s.wizardEnv(v, ws)
	if err != nil {
		return err
	}
	id := newToken()
	ap := s.app
	ap.mu.Lock()
	for k, old := range ap.wizards { // a user's abandoned sessions go after a day
		if old.user == a.user && s.st.Now().Sub(old.started) > 24*time.Hour {
			delete(ap.wizards, k)
		}
	}
	ap.wizards[id] = ws
	ap.mu.Unlock()
	return reply(w, map[string]any{"session": id, "item": it.ID, "step": ws.step(env)})
}

func (s *Server) wizardEnv(v *store.View, ws *wizardSession) (wizard.Env, error) {
	st, err := v.State(ws.space)
	if err != nil {
		return wizard.Env{}, err
	}
	env := wizard.NewEnv(st, ws.user, s.today())
	env.DefaultArea = s.defaultAreas(ws.user)[ws.space]
	env.Similar, env.SuggestProjects = ws.similar, ws.projects
	if st.Space.Kind == core.SpaceShared {
		for _, m := range st.Space.Members {
			if u := s.st.User(m); m != ws.user && u != nil && !u.Service {
				name := u.Name
				if name == "" {
					name = m
				}
				env.Members = append(env.Members, wizard.Ref{ID: m, Title: name})
			}
		}
	}
	if ws.kind == "clarify" {
		env.Proposed = ws.proposed
		// The button is there whenever the user has a backend. Whether these
		// spaces allow it is said when it is pressed: a button that is
		// missing explains nothing.
		p, _, err := s.aiOf(ws.user)
		env.AI = err == nil && p != nil
		env.Later = ws.later
		for _, l := range s.userLinks(ws.user) {
			env.Links = append(env.Links, l.Name)
		}
		env.Agents = s.agentNames(ws.user, nil, nil)
		// Whoever else has an account here can be given the action.
		for id, name := range s.names(ws.user) {
			if u := s.st.User(id); u != nil && !u.Disabled && !slices.ContainsFunc(env.Members, func(m wizard.Ref) bool { return m.ID == id }) {
				env.Colleagues = append(env.Colleagues, wizard.Ref{ID: id, Title: name})
			}
		}
		slices.SortFunc(env.Colleagues, func(a, b wizard.Ref) int { return strings.Compare(a.Title, b.Title) })
		// Where a capture may go: it can stay, or move to a shared space of
		// the user. Each choice says who will see it there.
		for _, sp := range v.Spaces() {
			var names []string
			for _, m := range sp.Members {
				if u := s.st.User(m); u != nil && u.Name != "" {
					names = append(names, u.Name)
				} else {
					names = append(names, m)
				}
			}
			ref := wizard.Ref{ID: sp.ID, Title: sp.Name + " · " + strings.Join(names, ", "), Notes: sp.Docs}
			if sp.ID == ws.user {
				env.Spaces = append([]wizard.Ref{{ID: sp.ID}}, env.Spaces...) // the personal space first
			} else {
				env.Spaces = append(env.Spaces, ref)
			}
		}
		env.SpaceHint = s.spaceHint(ws.user, ws.clarify.Item)
	}
	return env, nil
}

func (ws *wizardSession) step(env wizard.Env) wizard.Step {
	switch ws.kind {
	case "note":
		return ws.note.Step(env)
	case "sweep":
		return ws.sweep.Step(env)
	}
	return ws.clarify.Step(env)
}

// wizardStep takes one answer. At the end the server applies the wizard's ops
// in one batch and returns them.
func (s *Server) wizardStep(w http.ResponseWriter, r *http.Request, a actor) error {
	var in wizard.Input
	if err := body(r, &in); err != nil {
		return err
	}
	if r.PathValue("kind") == "review" {
		v, err := s.st.View(a.user)
		if err != nil {
			return err
		}
		return s.reviewStep(w, r, v, in)
	}
	ap := s.app
	id := r.PathValue("session")
	ap.mu.Lock()
	ws := ap.wizards[id]
	ap.mu.Unlock()
	if ws == nil || ws.user != a.user || ws.kind != r.PathValue("kind") {
		// Sessions live in the daemon's memory: a restart ends them. The
		// client starts a new one for the same item.
		return &keyError{http.StatusNotFound, "wizard.expired", ""}
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	if sp := in.Values["space"]; ws.kind == "clarify" && sp != "" && sp != ws.space {
		// Clarify's questions are about the space chosen in the panel: its
		// projects, areas, contexts and people. Only a space of the user.
		if _, err := v.State(sp); err != nil {
			return err
		}
		ap.mu.Lock()
		ws.space = sp
		ap.mu.Unlock()
	}
	if ws.kind == "clarify" && in.Choice == "suggest" {
		// AI, on request: proposals for this capture, kept with the session
		// and offered at the fields from the next redraw on.
		// It does not touch the answers: the client asks for the panel again
		// when it wants to show them, with whatever was chosen meanwhile.
		if err := s.clarifySuggest(r.Context(), v, ws); err != nil {
			return err
		}
		return reply(w, map[string]any{"proposed": true})
	}
	env, err := s.wizardEnv(v, ws)
	if err != nil {
		return err
	}
	if ws.kind == "clarify" && in.Choice == "take" {
		// The user takes everything the model proposed: their answers now.
		ap.mu.Lock()
		in.Values = ws.clarify.Take(env, in.Values)
		ap.mu.Unlock()
		in.Choice = "change"
	}
	var (
		ops  []core.Op
		done bool
	)
	// One answer at a time per session.
	ap.mu.Lock()
	before := ws.clarify
	switch ws.kind {
	case "note":
		ws.note, ops, done, err = ws.note.Next(env, in, s.st.NewID)
	case "sweep":
		ws.sweep, ops, done, err = ws.sweep.Next(env, in, s.st.NewID)
	default:
		ws.clarify, ops, done, err = ws.clarify.Next(env, in, s.st.NewID)
	}
	if done {
		delete(ap.wizards, id)
	}
	ap.mu.Unlock()
	var ie *wizard.InputError
	if errors.As(err, &ie) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		return json.NewEncoder(w).Encode(map[string]string{"error": ie.Key, "field": ie.Field})
	}
	if err != nil {
		return err
	}
	if !done {
		if env, err = s.wizardEnv(v, ws); err != nil { // the space may have changed
			return err
		}
		return reply(w, map[string]any{"step": ws.step(env)})
	}
	if ws.kind == "clarify" {
		// What may leave is asked before anything is applied. Refused, the
		// panel stays as it was, so that the user can choose differently.
		err := s.clarifyGate(v, a.user, ws.clarify)
		if err == nil && ws.clarify.Space != "" {
			if own, serr := v.State(a.user); serr == nil {
				_, err = core.MoveSet(own, ws.clarify.Item)
			}
		}
		var re *core.Restricted
		var ke *keyError
		if errors.As(err, &re) || errors.As(err, &ke) {
			ap.mu.Lock()
			ws.clarify = before
			ap.wizards[id] = ws
			ap.mu.Unlock()
			return err
		}
	}
	if ws.kind == "clarify" && ws.clarify.Outcome == "later" {
		// Allen's multitasking exception: not skipped, put back a few places.
		if err := s.putBack(v, a.user, ws.clarify.Item); err != nil {
			return err
		}
	}
	if ws.kind == "clarify" && ws.clarify.SendTo != "" {
		// It goes into the outbox for that server, and to the trash here. It
		// is delivered by the next connection between the two.
		if err := s.queueCapture(a.user, ws.clarify.SendTo, ws.clarify.Item); err != nil {
			return err
		}
		defer s.KickLinks()
	}
	logged := []core.Op{}
	switch {
	case ws.kind == "clarify" && ws.clarify.Space != "":
		// The capture moves, and becomes what was decided, in one batch.
		if logged, err = v.Move(a.user, ws.clarify.Space, ws.clarify.Item, ops...); err != nil {
			return err
		}
	case len(ops) > 0:
		space := ws.space
		if ws.kind == "clarify" {
			space = a.user // a capture that does not move is decided where it is: in the inbox
		}
		if logged, err = v.Apply(space, ops...); err != nil {
			return err
		}
	}
	if ws.kind == "clarify" && ws.clarify.GiveTo != "" {
		// The action that waits for a colleague is given to them: they get
		// their copy, as by "Delegate…" on the action's page.
		if id := handedItem(logged, ws.clarify.WaitingOn); id != "" {
			it, err := v.Find(id)
			if err != nil {
				return err
			}
			st, err := v.State(it.Space)
			to := s.colleague(a.user, ws.clarify.GiveTo)
			if err != nil || to == nil {
				return fmt.Errorf("%w: user %q, to give item %s to", core.ErrNotFound, ws.clarify.GiveTo, id)
			}
			space := it.Space
			if err := s.giveTo(a.user, it, st, func(ops ...core.Op) error { _, err := v.Apply(space, ops...); return err }, to); err != nil {
				return err
			}
		}
	} else if ws.kind == "clarify" && ws.clarify.HandTo == "" {
		// "Someone else: <an agent's name>" hands over like the chip does.
		if err := s.handToAgents(v, a.user, logged); err != nil {
			return err
		}
	}
	if ws.kind == "clarify" && ws.clarify.HandTo != "" {
		// The action that waits for the linked server is handed to it.
		if id := handedItem(logged, ws.clarify.HandTo); id != "" {
			if err := s.recordHandover(a.user, ws.clarify.HandTo, id); err != nil {
				return err
			}
		}
	}
	return reply(w, map[string]any{"done": true, "ops": logged})
}

// ---- weekly review (SPEC §5.4) ----
//
// The review's progress is stored per user (u/<user>/st/review), not in the
// daemon's memory: it can be continued on another device or after a restart.

// reviewMeta is what the server remembers between reviews.
type reviewMeta struct {
	LastDone string            `json:"last_done,omitempty"` // date of the last finished review
	Someday  map[string]string `json:"someday,omitempty"`   // someday item → date it was last looked at
}

func (s *Server) reviewMeta(user string) reviewMeta {
	var m reviewMeta
	s.st.GetUserState(user, "review-meta", &m)
	if m.Someday == nil {
		m.Someday = map[string]string{}
	}
	return m
}

// reviewInfo is what the client needs for the banner: is a review due today
// (the user's weekday, and none finished today), or in progress?
func (s *Server) reviewInfo(user string) map[string]any {
	u := s.st.User(user)
	meta := s.reviewMeta(user)
	var r wizard.Review
	started := s.st.GetUserState(user, "review", &r)
	weekday := int(s.st.Now().Weekday())
	if weekday == 0 {
		weekday = 7
	}
	return map[string]any{"weekday": u.ReviewWeekday, "last_done": meta.LastDone, "started": started,
		"due": u.ReviewWeekday == weekday && meta.LastDone != s.today()}
}

func (s *Server) reviewEnv(r *http.Request, v *store.View) (wizard.ReviewEnv, error) {
	lang := s.lang(r, v.User())
	env := wizard.ReviewEnv{User: v.User(), Today: s.today(), SomedayReviewed: s.reviewMeta(v.User()).Someday,
		FollowUp: s.t(lang, "review.follow_up"), Nudge: s.t(lang, "review.nudge")}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return env, err
		}
		env.Spaces = append(env.Spaces, st)
		if sp.ID == v.User() {
			st.Each(func(it *core.Item) {
				if it.Kind == core.KindCapture && it.State == core.StInbox {
					env.Inbox++
				}
			})
		}
	}
	notes, err := s.notices(v)
	if err != nil {
		return env, err
	}
	env.FromOthers += len(notes)
	return env, nil
}

// reviewAnswer sends the current step, or closes the review when no step is
// left. With save the progress is stored: that is what makes a review "in
// progress", so looking at the first step does not.
func (s *Server) reviewAnswer(w http.ResponseWriter, v *store.View, rev wizard.Review, env wizard.ReviewEnv, ops []core.Op, save bool) error {
	if ops == nil {
		ops = []core.Op{}
	}
	at, done := rev.At(env)
	if done {
		meta := s.reviewMeta(v.User())
		meta.LastDone = s.today()
		if err := s.st.PutUserState(v.User(), "review-meta", meta); err != nil {
			return err
		}
		if err := s.st.DeleteUserState(v.User(), "review"); err != nil {
			return err
		}
		return reply(w, map[string]any{"done": true, "ops": ops, "summary": rev.Stats})
	}
	if save {
		if err := s.st.PutUserState(v.User(), "review", at); err != nil {
			return err
		}
	}
	return reply(w, map[string]any{"session": "review", "step": at.Step(env), "ops": ops})
}

// reviewStart continues the user's review, or begins one.
func (s *Server) reviewStart(w http.ResponseWriter, r *http.Request, v *store.View) error {
	env, err := s.reviewEnv(r, v)
	if err != nil {
		return err
	}
	var rev wizard.Review
	started := s.st.GetUserState(v.User(), "review", &rev)
	if !started {
		rev = wizard.StartReview(s.today())
	}
	return s.reviewAnswer(w, v, rev, env, nil, started)
}

// reviewStop abandons the review in progress. What was decided in it stays
// decided; only the place in it is forgotten.
func (s *Server) reviewStop(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := s.st.DeleteUserState(a.user, "review"); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

// reviewStep takes one answer. Its ops are applied at once, and the progress
// is stored before the next step is sent.
func (s *Server) reviewStep(w http.ResponseWriter, r *http.Request, v *store.View, in wizard.Input) error {
	env, err := s.reviewEnv(r, v)
	if err != nil {
		return err
	}
	var rev wizard.Review
	if !s.st.GetUserState(v.User(), "review", &rev) {
		rev = wizard.StartReview(s.today()) // the first answer starts it
	}
	at, done := rev.At(env)
	if done {
		return s.reviewAnswer(w, v, rev, env, nil, true)
	}
	next, space, ops, _, err := at.Next(env, in, s.st.NewID)
	var ie *wizard.InputError
	if errors.As(err, &ie) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		return json.NewEncoder(w).Encode(map[string]string{"error": ie.Key, "field": ie.Field})
	}
	if err != nil {
		return err
	}
	var logged []core.Op
	if len(ops) > 0 {
		if logged, err = v.Apply(space, ops...); err != nil {
			return err
		}
	}
	if at.Phase == wizard.PhaseSomeday && len(next.Seen) > len(at.Seen) {
		// Remember when this someday item was looked at: next week others come first.
		meta := s.reviewMeta(v.User())
		meta.Someday[next.Seen[len(next.Seen)-1]] = s.today()
		if err := s.st.PutUserState(v.User(), "review-meta", meta); err != nil {
			return err
		}
	}
	if env, err = s.reviewEnv(r, v); err != nil { // the world after the ops
		return err
	}
	return s.reviewAnswer(w, v, next, env, logged, true)
}

// moveItem moves an item, and for a project everything in it, to another
// space of the user (COLLAB §1). Without confirm it only says what would
// move and who would see it: the client shows that before the user decides.
func (s *Server) moveItem(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Space   string `json:"space"`
		Confirm bool   `json:"confirm"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	target, err := v.State(in.Space)
	if err != nil {
		return err
	}
	if in.Space == it.Space {
		return fmt.Errorf("%w: item %s is already in space %q", core.ErrInvalid, it.ID, in.Space)
	}
	from, err := v.State(it.Space)
	if err != nil {
		return err
	}
	set, err := core.MoveSet(from, it.ID)
	if err != nil {
		return err
	}
	if !in.Confirm {
		names := []string{}
		for _, m := range target.Space.Members {
			if u := s.st.User(m); u != nil && u.Name != "" {
				names = append(names, u.Name)
			} else {
				names = append(names, m)
			}
		}
		files := 0
		for _, x := range set {
			files += len(x.Attachments)
		}
		return reply(w, map[string]any{"count": len(set), "attachments": files, "space": target.Space.Name, "members": names})
	}
	if _, err := v.Move(it.Space, in.Space, it.ID); err != nil {
		return err
	}
	return reply(w, map[string]any{"moved": len(set), "space": in.Space})
}

// aiInfo tells the client whether there is a generation backend and of
// which kind, so that it shows AI buttons only where they can work.
// own says that it is the user's own setup, and which provider and model
// they chose (never the key); server says whether the server has one to fall
// back on.
func (s *Server) aiInfo(user string) map[string]any {
	p, own, err := s.aiOf(user)
	out := map[string]any{"on": p != nil && err == nil, "own": own, "server": s.AI != nil}
	if own {
		var cfg userAI
		s.st.GetUserState(user, userAIKey, &cfg)
		out["provider"], out["model"] = cfg.Provider, cfg.Model
	}
	if p != nil && err == nil {
		out["name"], out["local"] = p.Name(), p.Local()
	}
	return out
}

func jsonOf(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
