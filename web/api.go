// Package web holds gtd's HTTP/JSON API. In M0 it is served only on the
// daemon's Unix socket and, for a CLI without a daemon, in-process (Local).
// Both run the same handlers, so the CLI behaves the same either way.
package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/auth"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web/linkc"
)

// maxAttachment is the per-file limit (SPEC §3.2). It becomes configurable
// with the web upload in M1.
const maxAttachment = 25 << 20

type Server struct {
	st  *store.Store
	ssh *auth.SSH
	mux *http.ServeMux
	app *app

	// SecureCookies marks the session cookie Secure. The daemon sets it when
	// server.base_url is https.
	SecureCookies bool
	// AI is the generation backend (config.yaml, `ai:`), or nil. It is asked
	// only when a user presses a button, and only for spaces whose policy
	// allows this backend.
	AI ai.Provider
	// What the statistics page has read of the logs so far (stats.go).
	statMu   sync.Mutex
	statLogs map[string]*statLog
	// Speech turns recordings into text, where the operator set one up
	// (config.yaml, speech:). Without it nothing offers to transcribe.
	Speech *ai.Speech
	// NewAI builds a user's own backend from their setup; ai.New when nil.
	// Tests replace it so that no request leaves the machine.
	NewAI func(ai.Options) (ai.Provider, error)
	// LinkKey is this server's SSH key for connecting to linked servers.
	LinkKey ssh.Signer
	// PushKey signs what is sent to the users' devices as notices (push.go);
	// without it there are none. PushContact is who a push service may
	// write to about this server: the site's address, or a mailto.
	PushKey     *ecdsa.PrivateKey
	PushContact string
	pushHTTP    *http.Client // tests: the stand-in push service
	pushAnyHost bool         // tests: that stand-in is not a browser maker's host
	// Kick, if set, asks the daemon to run SyncLinks soon.
	Kick chan struct{}
	// BoxKey is this server's private key for sealing what travels to linked
	// servers over HTTPS.
	BoxKey *[32]byte
	// wakes are the linked servers that listen for what is put into their outbox.
	wakes wakeHub
	// relink says that a link was added or removed, for WatchLinks.
	relink chan struct{}
	// linkMu guards the users' outboxes and hand-over records (user state
	// that is read, changed and written back).
	linkMu sync.Mutex
	// quiet holds IDs of ops that onOps does not pass on to a linked server.
	quiet sync.Map
	// refused: sign-in names lately refused, by when, so that the log says
	// each once in a while and not with every request.
	refused sync.Map
	// TextRelay is how long after the last change to the text of a
	// handed-over action its other copy is told what it reads now (two
	// minutes if zero): the editor stores while one types.
	TextRelay time.Duration
	textMu    sync.Mutex
	textWait  map[string]*time.Timer
	// takeNote holds, by item ID, the line a user wrote when taking a
	// handed-over action back, until takenBack sends it along.
	takeNote sync.Map
	// mcpCalls limits how often one token calls the MCP endpoint (mcp.go).
	mcpCalls mcpLimiter
	// cals holds the appointments of the users' calendar feeds, in memory
	// only (calendar.go). calHTTP replaces the guarded client in tests.
	cals    calendars
	calHTTP *http.Client
	// books are the users' imported contacts, read once (contacts.go).
	books books
	// Admins are the users who may administer the server (config.yaml,
	// `admins`): users, spaces, backups. Being listed is not enough: admin
	// routes also need the SSH-key challenge, not a web session (D-21).
	Admins []string
	// Look is how this server's pages are coloured (config.yaml, server).
	Look Look
	// ProxyAuth: the web server in front of gtd has signed the user in and
	// says who it is (config.yaml, auth). Zero: gtd signs users in itself.
	ProxyAuth ProxyAuth
	// CalProxy: calendars are fetched through the proxy the environment
	// names, for a server that has no other way out (config.yaml,
	// calendars.via_proxy).
	CalProxy bool

	// Embed answers similarity questions. It may be nil: then everything
	// works without similarity and says so.
	Embed *embed.Service
	// notesCache holds per user what the notes' structure pages work out
	// (notes_struct.go): in memory only.
	notesCache notesCache
}

// actor is who a request acts as.
type actor struct {
	user   string // may be empty for an operator running admin commands
	admin  bool
	cookie bool   // authenticated by a web session, not by the SSH-key challenge
	link   string // authenticated by a linked server's token: the link's name
}

type actorKey struct{}

// errLog receives errors that can no longer be sent to the client.
var errLog io.Writer = os.Stderr

var (
	errDenied    = errors.New("authentication required")
	errForbidden = errors.New("this needs an admin")
	errScope     = errors.New("this token may not do that")
)

func New(st *store.Store) *Server {
	s := &Server{st: st, mux: http.NewServeMux(), relink: make(chan struct{}, 1)}
	st.OnOps = s.onOps
	st.OnNotes = s.onNotes
	s.ssh = auth.NewSSH(st.Server().ID, func(user string) []string {
		if u := st.User(user); u != nil {
			return u.SSHKeys
		}
		return nil
	})
	s.mux.HandleFunc("POST /api/v1/auth/ssh/challenge", s.challenge)
	s.mux.HandleFunc("POST /api/v1/auth/ssh/verify", s.verify)
	s.mux.HandleFunc("POST /api/v1/capture", s.user(s.capture))
	s.mux.HandleFunc("GET /api/v1/me/tokens", s.user(s.tokens))
	s.mux.HandleFunc("POST /api/v1/me/tokens", s.user(s.tokens))
	s.mux.HandleFunc("DELETE /api/v1/me/tokens/{id}", s.user(s.tokens))
	s.mux.HandleFunc("PUT /api/v1/me/tokens/{id}", s.user(s.tokens))
	s.mux.HandleFunc("GET /api/v1/search", s.user(s.search))
	s.mux.HandleFunc("POST /api/v1/like", s.user(s.like))
	s.mux.HandleFunc("GET /api/v1/items/{id}/block", s.user(s.blockAt))
	s.mux.HandleFunc("GET /api/v1/ops", s.user(s.ops))
	s.mux.HandleFunc("GET /api/v1/export", s.any(s.export))
	s.mux.HandleFunc("GET /api/v1/ai/status", s.user(s.aiStatus))
	s.mux.HandleFunc("POST /api/v1/admin/reindex", s.admin(s.reindex))
	s.mux.HandleFunc("POST /api/v1/admin/snapshots", s.admin(s.snapshot))
	s.mux.HandleFunc("POST /api/v1/admin/unlock", s.user(s.unlock))
	s.mux.HandleFunc("GET /api/v1/admin/users", s.admin(s.adminUsers))
	s.mux.HandleFunc("GET /api/v1/admin/spaces", s.admin(s.adminSpaces))
	s.mux.HandleFunc("POST /api/v1/admin/users", s.admin(s.addUser))
	s.mux.HandleFunc("PUT /api/v1/admin/users/{id}", s.admin(s.setUser))
	s.mux.HandleFunc("POST /api/v1/admin/users/{id}/keys", s.admin(s.setKey))
	s.mux.HandleFunc("DELETE /api/v1/admin/users/{id}/keys", s.admin(s.setKey))
	s.mux.HandleFunc("POST /api/v1/admin/spaces", s.admin(s.createSpace))
	s.mux.HandleFunc("PUT /api/v1/admin/spaces/{id}/members/{user}", s.admin(s.setMember))
	s.mux.HandleFunc("DELETE /api/v1/admin/spaces/{id}/members/{user}", s.admin(s.setMember))
	s.mux.HandleFunc("POST /api/v1/admin/spaces/{id}/dissolve", s.admin(s.dissolve))
	s.mux.HandleFunc("POST /api/v1/admin/spaces/{id}/repair", s.admin(s.repairDissolved))
	s.initApp()
	return s
}

// Prefix is the path everything is served under over HTTP: the web UI, its
// files and the API (/gtd/api/v1/…). A reverse proxy forwards this one path,
// so gtd can share a host name with other things. The shell's <base href> and
// the session cookie's path carry the same value.
const Prefix = linkc.Prefix

// Handler serves the web UI and the API under Prefix, to browsers (session
// cookies) and API clients (bearer tokens). "/" redirects to the app.
func (s *Server) Handler() http.Handler {
	h := http.NewServeMux()
	// Requests on this listener are marked: only here does a header of the
	// web server in front count as a sign-in (ProxyAuth), never on the socket.
	marked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), viaHTTPKey{}, true)))
	})
	h.Handle(Prefix+"/", http.StripPrefix(Prefix, marked))
	h.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, Prefix+"/", http.StatusFound)
	})
	return h
}

// API serves the same routes without the prefix. It is for the daemon's Unix
// socket, where only the CLI connects.
func (s *Server) API() http.Handler { return s.mux }

// ---- authentication and authorization ----

type handler func(w http.ResponseWriter, r *http.Request, a actor) error

// any resolves the actor: the operator of an in-process request, or the user
// of a session token.
func (s *Server) any(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, ok := r.Context().Value(actorKey{}).(actor)
		if !ok {
			token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			user, valid := s.ssh.Session(token)
			link := ""
			if bearer && strings.HasPrefix(token, "gtd_") {
				// An API token (COLLAB §6). It may do what its scopes say and
				// nothing else. Every route is closed to tokens unless it is
				// named here.
				var tok store.Token
				var err error
				if user, tok, valid = s.st.TokenUser(token); valid {
					p := r.URL.Path
					ok := r.Method == "POST" && p == "/api/v1/capture" && slices.Contains(tok.Scopes, store.ScopeCapture) ||
						// `gtd docs`: the owner's document sources, and the files they show.
						slices.Contains(tok.Scopes, store.ScopeDocs) && tok.Link == "" &&
							(p == "/api/v1/docs" || strings.HasPrefix(p, "/api/v1/docs/") || r.Method == "POST" && p == "/api/v1/attachments") ||
						slices.Contains(tok.Scopes, store.ScopeSignal) && tok.Link == "" && (p == "/api/v1/signals" || p == "/api/v1/signals/flags") ||
						slices.Contains(tok.Scopes, store.ScopeOutbox) && tok.Link != "" &&
							(r.Method == "GET" && (p == "/api/v1/outbox" || strings.HasPrefix(p, "/api/v1/outbox/")) ||
								r.Method == "POST" && strings.HasPrefix(p, "/api/v1/outbox/") && strings.HasSuffix(p, "/ack") ||
								r.Method == "POST" && (p == "/api/v1/outbox/ticket" || p == "/api/v1/outbox/notes" || p == "/api/v1/outbox/count"))
					if !ok {
						fail(w, errScope)
						return
					}
					// A link's token belongs to the first server that used it
					// through the seal, and from then on only there (linkhttp.go).
					if peer, _ := r.Context().Value(sealedBy{}).(string); tok.Link != "" {
						if tok.Peer == "" && peer != "" {
							if tok.Peer, err = s.st.PinToken(user, tok.ID, peer); err != nil {
								fail(w, err)
								return
							}
						}
						if tok.Peer != peer {
							fail(w, &keyError{http.StatusForbidden, "link.pinned", "token"})
							return
						}
					}
					link = tok.Link
				}
			}
			if !bearer {
				user, valid = s.sessionUser(r)
				// Signed in by the web server in front: gtd's own session for
				// that account starts here, and replaces one of someone else.
				name, named := s.proxyUser(r)
				if pu := s.st.User(name); named && (pu == nil || pu.Disabled) {
					// Signed in to the site, but nobody here: no access, and
					// no other way in from there.
					s.noAccess(w, r, name)
					return
				}
				if named && (!valid || user != name) {
					user, valid = name, false
					if pu := s.st.User(name); pu != nil && !pu.Disabled {
						id, now := newToken(), s.st.Now()
						if err := s.st.PutSession(id, store.Session{User: pu.ID, Created: now, Expires: now.Add(sessionTTL), Device: r.UserAgent()}); err == nil {
							s.saw(pu.ID, now, true)
							s.setCookie(w, r, id, int(sessionTTL/time.Second))
							valid = true
						}
					}
				}
				// A browser says where a request comes from. Cookies only count for
				// requests from our own pages.
				if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
					valid = false
				}
			}
			u := s.st.User(user)
			if !valid || u == nil || u.Disabled {
				fail(w, errDenied)
				return
			}
			a = actor{user: u.ID, admin: slices.Contains(s.Admins, u.ID), cookie: !bearer, link: link}
		}
		if err := h(w, r, a); err != nil {
			// A gate's refusal is told in the user's words: the tier, why,
			// and what it keeps from happening (restrict.go).
			var re *core.Restricted
			if errors.As(err, &re) {
				err = s.refusal(s.lang(r, a.user), re)
			}
			if internal(err) {
				// Nothing the user did wrong: the operator has to know.
				fmt.Fprintf(errLog, "gtd: %s %s by %s failed: %v\n", r.Method, r.URL.Path, a.user, err)
			}
			fail(w, err)
		}
	}
}

// user requires an acting user.
func (s *Server) user(h handler) http.HandlerFunc {
	return s.any(func(w http.ResponseWriter, r *http.Request, a actor) error {
		if s.st.User(a.user) == nil {
			return fmt.Errorf("%w: unknown user %q (set --user or GTD_USER)", core.ErrInvalid, a.user)
		}
		return h(w, r, a)
	})
}

// admin requires an admin (config.yaml) who came by the SSH-key challenge or
// direct database access. A web session is not enough by itself (D-21): in
// the browser the admin unlocks administration with their password, for a
// quarter of an hour. Admin manages users, spaces and backups. It does not
// open any space's content through a View.
func (s *Server) admin(h handler) http.HandlerFunc {
	return s.any(func(w http.ResponseWriter, r *http.Request, a actor) error {
		if !a.admin {
			return errForbidden
		}
		if a.cookie && !s.unlocked(r) {
			return &keyError{http.StatusForbidden, "admin.locked", "password"}
		}
		return h(w, r, a)
	})
}

const adminUnlock = 15 * time.Minute

// unlocked says whether the request's web session has administration open.
func (s *Server) unlocked(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	s.app.mu.Lock()
	defer s.app.mu.Unlock()
	return s.st.Now().Before(s.app.unlocked[c.Value])
}

// confirmPassword checks the web user's password again, for something that
// should not happen just because a browser was left open. Wrong attempts
// count like failed logins.
func (s *Server) confirmPassword(a actor, password string) error {
	if !a.cookie {
		return errForbidden
	}
	u := s.st.User(a.user)
	now := s.st.Now()
	ap := s.app
	ap.mu.Lock()
	f := ap.failures[a.user]
	locked := f != nil && f.count >= maxFailures && now.Before(f.until)
	ap.mu.Unlock()
	if locked {
		return &keyError{http.StatusTooManyRequests, "login.locked", "password"}
	}
	if u != nil && u.PasswordHash == "" && s.ProxyAuth.Header != "" {
		// Signed in by the web server in front, and no gtd password was ever
		// set for this account: there is nothing to ask for again. Setting
		// one (Administration, or `gtd user passwd`) brings the question back.
		return nil
	}
	if u == nil || u.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		ap.mu.Lock()
		if f == nil || now.After(f.until) {
			f = &failure{}
			ap.failures[a.user] = f
		}
		f.count++
		f.until = now.Add(time.Minute)
		ap.mu.Unlock()
		return &keyError{http.StatusBadRequest, "password.wrong", "password"}
	}
	return nil
}

// unlock opens administration for the admin's web session, against their
// password. Wrong attempts count like failed logins.
func (s *Server) unlock(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	c, err := r.Cookie(cookieName)
	if !a.admin || !a.cookie || err != nil {
		return errForbidden
	}
	if err := s.confirmPassword(a, in.Password); err != nil {
		return err
	}
	now := s.st.Now()
	ap := s.app
	ap.mu.Lock()
	for k, until := range ap.unlocked { // forget what has run out
		if now.After(until) {
			delete(ap.unlocked, k)
		}
	}
	ap.unlocked[c.Value] = now.Add(adminUnlock)
	ap.mu.Unlock()
	return reply(w, map[string]any{"minutes": int(adminUnlock / time.Minute)})
}

// adminUsers lists the users: who they are, not what they have.
func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, a actor) error {
	type view struct {
		ID       string     `json:"id"`
		Name     string     `json:"name"`
		Admin    bool       `json:"admin"`
		Service  bool       `json:"service,omitempty"`
		Disabled bool       `json:"disabled,omitempty"`
		Password bool       `json:"password"` // has one
		Keys     int        `json:"keys"`
		Login    *time.Time `json:"login,omitempty"` // last web login
		Seen     *time.Time `json:"seen,omitempty"`  // last use of a web session, to five minutes
	}
	out := []view{}
	s.st.EachUser(func(u *core.User) {
		v := view{ID: u.ID, Name: u.Name, Admin: slices.Contains(s.Admins, u.ID), Service: u.Service, Disabled: u.Disabled,
			Password: u.PasswordHash != "", Keys: len(u.SSHKeys)}
		var p presence
		if s.st.GetUserState(u.ID, presenceKey, &p) {
			if !p.Login.IsZero() {
				v.Login = &p.Login
			}
			if !p.Seen.IsZero() {
				v.Seen = &p.Seen
			}
		}
		out = append(out, v)
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return reply(w, out)
}

// setUser renames a user or deactivates and reactivates them. A deactivated
// user keeps everything they own and stays a member of their spaces, but
// nothing of theirs gets in: web sessions end, and passwords, tokens and SSH
// keys are refused until they are activated again.
//
//	PUT /admin/users/{id} {name?, disabled?}
func (s *Server) setUser(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Name     *string `json:"name"`
		Disabled *bool   `json:"disabled"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if in.Disabled != nil && *in.Disabled && id == a.user {
		return fmt.Errorf("%w: user %q cannot deactivate themselves", core.ErrInvalid, id)
	}
	if err := s.st.UpdateUser(id, func(u *core.User) error {
		if in.Name != nil {
			name := strings.TrimSpace(*in.Name)
			if name == "" || len(name) > 100 {
				return fmt.Errorf("%w: a name has 1 to 100 characters", core.ErrInvalid)
			}
			u.Name = name
		}
		if in.Disabled != nil {
			u.Disabled = *in.Disabled
		}
		return nil
	}); err != nil {
		return err
	}
	if in.Disabled != nil && *in.Disabled {
		if err := s.st.DeleteSessions(id, ""); err != nil {
			return err
		}
	}
	return reply(w, map[string]bool{"ok": true})
}

// adminSpaces lists the shared spaces and their members. Not their content.
func (s *Server) adminSpaces(w http.ResponseWriter, r *http.Request, a actor) error {
	type view struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Members []string `json:"members"`
		Docs    bool     `json:"docs"`
	}
	out := []view{}
	s.st.EachSpace(func(sp *core.Space) {
		if sp.Kind == core.SpaceShared {
			out = append(out, view{sp.ID, sp.Name, sp.Members, sp.Docs})
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return reply(w, out)
}

// internal says whether fail answers an error with 500: it is none of the
// kinds a request can be blamed for.
func internal(err error) bool {
	var ke *keyError
	var te *textError
	if errors.As(err, &ke) || errors.As(err, &te) || errors.Is(err, store.ErrHeld) {
		return false
	}
	for _, kind := range []error{core.ErrNotFound, core.ErrConflict, core.ErrInvalid, errDenied, auth.ErrDenied, errForbidden, errScope} {
		if errors.Is(err, kind) {
			return false
		}
	}
	return true
}

func fail(w http.ResponseWriter, err error) {
	var ke *keyError
	if errors.As(err, &ke) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(ke.status)
		json.NewEncoder(w).Encode(map[string]string{"error": ke.key, "field": ke.field})
		return
	}
	var te *textError
	if errors.As(err, &te) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(te.status)
		json.NewEncoder(w).Encode(map[string]string{"error": te.text})
		return
	}
	if errors.Is(err, store.ErrHeld) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusLocked)
		json.NewEncoder(w).Encode(map[string]string{"error": "note.held_by_other", "detail": err.Error()})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, core.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, core.ErrConflict):
		code = http.StatusConflict
	case errors.Is(err, core.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, errDenied), errors.Is(err, auth.ErrDenied):
		code = http.StatusUnauthorized
	case errors.Is(err, errForbidden), errors.Is(err, errScope):
		code = http.StatusForbidden
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func reply(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}

func body(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: request body: %v", core.ErrInvalid, err)
	}
	return nil
}

func (s *Server) challenge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User string `json:"user"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]string{"nonce": s.ssh.Challenge(in.User), "server_id": s.st.Server().ID})
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Nonce      string   `json:"nonce"`
		Signatures [][]byte `json:"signatures"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	token, err := s.ssh.Verify(in.Nonce, in.Signatures)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]string{"token": token})
}

// ---- user routes ----

// capture creates a capture in the acting user's inbox: JSON {text, source},
// or multipart with a "text" field, optional "via" and "ref" fields and any
// number of "file" parts. Two optional fields say where it belongs, so that
// nobody has to open another server's app to get something out of their head:
// "link" sends it on to the inbox of that linked server (it waits in the
// outbox until the two next talk), "space" is remembered as the space
// Clarify proposes for it.
func (s *Server) capture(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	var (
		text string
		src  core.Source
		atts []core.Attachment
		opID string // from a sender that may retry: the same op is not captured twice
		link string // the linked server it is sent on to
		toUs string // the user of this server whose inbox it goes to
		toSp string // the shared space Clarify will propose
	)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "multipart/form-data" {
		mr, err := r.MultipartReader()
		if err != nil {
			return fmt.Errorf("%w: %v", core.ErrInvalid, err)
		}
		shared := map[string]string{}
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("%w: %v", core.ErrInvalid, err)
			}
			if p.FormName() == "file" {
				sha, size, err := s.st.PutBlob(io.LimitReader(p, maxAttachment+1))
				if err != nil {
					return err
				}
				if size > maxAttachment {
					return fmt.Errorf("%w: attachment %q is larger than %d MB", core.ErrInvalid, p.FileName(), maxAttachment>>20)
				}
				atts = append(atts, core.Attachment{SHA256: sha, Name: p.FileName(), MIME: p.Header.Get("Content-Type"), Size: size})
				continue
			}
			val, err := io.ReadAll(io.LimitReader(p, 1<<20))
			if err != nil {
				return err
			}
			switch p.FormName() {
			case "title", "url":
				// What a phone's share sheet sends besides the text (share.go).
				shared[p.FormName()] = strings.TrimSpace(string(val))
			case "text":
				text = string(val)
			case "via":
				src.Via = string(val)
			case "ref":
				src.Ref = string(val)
			case "op":
				opID = string(val)
			case "link":
				link = string(val)
			case "space":
				toSp = string(val)
			case "user":
				toUs = string(val)
			}
		}
		text = sharedText(shared["title"], text, shared["url"])
	} else {
		var in struct {
			Text   string      `json:"text"`
			Source core.Source `json:"source"`
			Link   string      `json:"link"`
			Space  string      `json:"space"`
			User   string      `json:"user"`
		}
		if err := body(r, &in); err != nil {
			return err
		}
		text, src, link, toSp, toUs = in.Text, in.Source, in.Link, in.Space, in.User
	}
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		return fmt.Errorf("%w: nothing to capture", core.ErrInvalid)
	}
	// Checked before anything is created: a capture must not end up in the
	// inbox here because its destination was misspelt.
	var other *core.User
	if toUs != "" {
		s.st.EachUser(func(u *core.User) {
			if u.ID == toUs && u.ID != a.user && !u.Service && !u.Disabled {
				c := *u
				other = &c
			}
		})
	}
	switch {
	case link != "" && toSp != "" || toUs != "" && (link != "" || toSp != ""):
		return fmt.Errorf("%w: a capture goes to a linked server, to a space or to another user, not to two of them", core.ErrInvalid)
	case toUs != "" && a.link != "":
		return fmt.Errorf("%w: a capture from linked server %q is not passed on to user %q", core.ErrInvalid, a.link, toUs)
	case toUs != "" && other == nil:
		return fmt.Errorf("%w: user %q (someone else with an account here)", core.ErrNotFound, toUs)
	case link != "" && a.link != "":
		return fmt.Errorf("%w: a capture from linked server %q is not passed on to %q", core.ErrInvalid, a.link, link)
	case link != "" && !slices.ContainsFunc(s.userLinks(a.user), func(l Link) bool { return l.Name == link }):
		return fmt.Errorf("%w: linked server %q", core.ErrNotFound, link)
	case toSp != "" && !slices.ContainsFunc(v.Spaces(), func(sp *core.Space) bool { return sp.ID == toSp }):
		return fmt.Errorf("%w: space %q", core.ErrNotFound, toSp)
	}
	if link != "" {
		// What may leave: the text is judged before it is captured, by the
		// protected terms and the setting of the user's own space.
		own, err := v.State(a.user)
		if err != nil {
			return err
		}
		for _, l := range s.userLinks(a.user) {
			if l.Name == link {
				if err := linkTier(l, core.EffectiveText(own, text), ""); err != nil {
					return err
				}
			}
		}
	}
	if other != nil {
		// It leaves for another person: the same question as for a link.
		own, err := v.State(a.user)
		if err != nil {
			return err
		}
		if r := core.EffectiveText(own, text); !r.Allows(core.ExitShare) {
			return &core.Restricted{Restriction: r, Exit: core.ExitShare}
		}
	}
	fallback := ""
	if strings.TrimSpace(text) == "" && strings.HasPrefix(atts[0].MIME, "image/") {
		// SPEC §3.2: a photo-only capture is titled "Photo <localized timestamp>".
		lang := s.lang(r, a.user)
		fallback = s.t(lang, "capture.photo") + " " + s.st.Now().Format(s.t(lang, "format.datetime"))
	}
	if strings.TrimSpace(text) == "" && strings.HasPrefix(atts[0].MIME, "audio/") {
		// Spoken, and no words were understood: the recording says what it is.
		lang := s.lang(r, a.user)
		fallback = s.t(lang, "capture.voice") + " " + s.st.Now().Format(s.t(lang, "format.datetime"))
	}
	if src.Via == "" {
		src.Via = "web"
	}
	if src.Via == core.ViaHandover {
		// Only a linked server hands over, and this side says which link it is.
		if a.link == "" || src.Ref == "" || strings.ContainsAny(src.Ref, ":/ ") || len(src.Ref) > 80 {
			return fmt.Errorf("%w: a hand-over comes from a linked server, with the item's id there", core.ErrInvalid)
		}
		src.Ref = a.link + ":" + src.Ref
	}
	if opID != "" && (len(opID) > 80 || strings.ContainsAny(opID, "/ \x00")) {
		return fmt.Errorf("%w: op id %q", core.ErrInvalid, opID)
	}
	it, err := v.CaptureOnce(opID, text, fallback, src, atts)
	if err != nil {
		return err
	}
	if it == nil {
		return reply(w, map[string]any{"id": "", "duplicate": true})
	}
	switch {
	case other != nil:
		// Into their inbox, marked as from this user, and to the trash here
		// with a line that says where it went, as with a linked server.
		theirs, err := s.st.View(other.ID)
		if err != nil {
			return err
		}
		if _, err := theirs.CaptureOnce(linkOp(localMark+a.user, other.ID, "sent/"+it.ID), text, fallback,
			core.Source{Via: core.ViaSent, Ref: localMark + a.user}, slices.Clone(atts)); err != nil {
			return err
		}
		name := cmpOr(other.Name, other.ID)
		s.sentTo(a.user, other.ID)
		if _, err := v.Apply(a.user,
			core.Op{Via: src.Via, Type: core.OpComment, Item: it.ID, Payload: sendNote(name)},
			core.Op{Via: src.Via, Type: core.OpTransition, Item: it.ID, BaseRev: it.Rev,
				Changes: []core.FieldChange{{Field: "state", New: json.RawMessage(`"` + core.StTrashed + `"`)}}}); err != nil {
			return err
		}
		return reply(w, map[string]string{"id": it.ID, "sent": name})
	case link != "":
		// Into the outbox for that server and to the trash here, with a line
		// that says where it went: what Clarify's "send" does.
		if err := s.queueCapture(a.user, link, it.ID); err != nil {
			return err
		}
		defer s.KickLinks()
		if _, err := v.Apply(a.user,
			core.Op{Via: src.Via, Type: core.OpComment, Item: it.ID, Payload: sendNote(link)},
			core.Op{Via: src.Via, Type: core.OpTransition, Item: it.ID, BaseRev: it.Rev,
				Changes: []core.FieldChange{{Field: "state", New: json.RawMessage(`"` + core.StTrashed + `"`)}}}); err != nil {
			return err
		}
		return reply(w, map[string]string{"id": it.ID, "sent": link})
	case toSp != "" && toSp != a.user:
		if err := s.hintSpace(v, a.user, it.ID, toSp); err != nil {
			return err
		}
	}
	return reply(w, map[string]string{"id": it.ID})
}

func sendNote(link string) json.RawMessage {
	b, _ := json.Marshal(core.Comment{Body: "→ " + link})
	return b
}

// Hit is one search result.
func (s *Server) aiStatus(w http.ResponseWriter, r *http.Request, a actor) error {
	return reply(w, s.Embed.Status())
}

// reindex drops all vectors and embeds everything again (gtd reindex).
func (s *Server) reindex(w http.ResponseWriter, r *http.Request, a actor) error {
	if s.Embed == nil {
		return fmt.Errorf("%w: reindex needs the daemon with an embedding provider configured (embed.provider in config.yaml)", core.ErrInvalid)
	}
	if err := s.Embed.Reindex(); err != nil {
		return err
	}
	return reply(w, s.Embed.Status())
}

func (s *Server) ops(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if err != nil || n < 1 {
		return fmt.Errorf("%w: n must be a positive number", core.ErrInvalid)
	}
	space := r.URL.Query().Get("space")
	if space == "" {
		space = a.user // the personal space
	}
	ops, err := v.Ops(space, n)
	if err != nil {
		return err
	}
	if ops == nil {
		ops = []core.Op{}
	}
	if st, err := v.State(space); err == nil && !s.notesOpen(r) {
		veilOps(ops, func(id string) bool { it := st.Item(id); return it != nil && core.Locked(st, it) })
	}
	return reply(w, ops)
}

// export streams an export as tar. A full export needs admin: like a snapshot
// it is a backup of the whole server. An export of named spaces needs
// membership of each (or admin).
func (s *Server) export(w http.ResponseWriter, r *http.Request, a actor) error {
	spaces := r.URL.Query()["space"]
	if !a.admin {
		if len(spaces) == 0 {
			return errForbidden
		}
		v, err := s.st.View(a.user)
		if err != nil {
			return err
		}
		for _, id := range spaces {
			if _, err := v.Items(id, func(*core.Item) bool { return false }); err != nil {
				return err
			}
		}
	}
	w.Header().Set("Content-Type", "application/x-tar")
	if err := s.st.Export(w, spaces); err != nil {
		// The status line is sent. Break the stream so the client sees a failure.
		fmt.Fprintf(errLog, "gtd: export: %v\n", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

// ---- admin routes ----

func (s *Server) snapshot(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Label string `json:"label"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	man, err := s.st.Snapshot(in.Label)
	if err != nil {
		return err
	}
	return reply(w, map[string]string{"name": man.Name})
}

func (s *Server) addUser(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		SSHKeys []string `json:"ssh_keys"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	u := core.User{ID: in.ID, Name: in.Name}
	for _, k := range in.SSHKeys {
		key, err := auth.NormalizeKey(k)
		if err != nil {
			return fmt.Errorf("%w: %v", core.ErrInvalid, err)
		}
		u.SSHKeys = append(u.SSHKeys, key)
	}
	if err := s.st.AddUser(u); err != nil {
		return err
	}
	return reply(w, map[string]string{"id": u.ID, "personal_space": u.ID})
}

// setKey adds (POST) or removes (DELETE) one SSH key of a user.
func (s *Server) setKey(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Key string `json:"key"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	key, err := auth.NormalizeKey(in.Key)
	if err != nil {
		return fmt.Errorf("%w: %v", core.ErrInvalid, err)
	}
	id := r.PathValue("id")
	err = s.st.UpdateUser(id, func(u *core.User) error {
		keys := []string{}
		had := false
		for _, k := range u.SSHKeys {
			if k == key {
				had = true
			} else {
				keys = append(keys, k)
			}
		}
		switch {
		case r.Method == http.MethodPost && had:
			return fmt.Errorf("%w: user %q already has this key", core.ErrConflict, id)
		case r.Method == http.MethodPost:
			keys = append(keys, key)
		case !had:
			return fmt.Errorf("%w: user %q has no such key", core.ErrNotFound, id)
		}
		u.SSHKeys = keys
		return nil
	})
	if err != nil {
		return err
	}
	return reply(w, map[string]int{"keys": len(s.st.User(id).SSHKeys)})
}

func (s *Server) createSpace(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Members []string `json:"members"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if err := s.st.CreateDocs(in.ID, in.Name, in.Members); err != nil {
		return err
	}
	return reply(w, map[string]string{"id": in.ID})
}

func (s *Server) setMember(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := s.st.SetMember(r.PathValue("id"), r.PathValue("user"), r.Method == http.MethodPut); err != nil {
		return err
	}
	return reply(w, map[string]string{"id": r.PathValue("id")})
}

// dissolve moves everything in a shared space into one member's own space
// and empties the shared space of members (store.Dissolve). With dry_run it
// only says what would move.
//
//	POST /admin/spaces/{id}/dissolve {into, dry_run} → store.Dissolved
func (s *Server) dissolve(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Into   string `json:"into"`
		DryRun bool   `json:"dry_run"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	rep, err := s.st.Dissolve(r.PathValue("id"), in.Into, in.DryRun)
	if err != nil {
		return err
	}
	return reply(w, rep)
}

// repairDissolved gives the actions of a dissolved space back the place or
// agenda the dissolve dropped (store.RepairDissolved).
//
//	POST /admin/spaces/{id}/repair {dry_run} → store.Repaired
func (s *Server) repairDissolved(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		DryRun bool `json:"dry_run"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	rep, err := s.st.RepairDissolved(r.PathValue("id"), in.DryRun)
	if err != nil {
		return err
	}
	return reply(w, rep)
}

// ProxyAuth is sign-in by the web server in front of gtd, the way Gerrit's
// auth.type HTTP works: it has signed the user in by whatever the site uses
// and names them in a request header. gtd then starts its own session for
// the account of that name. This is trusted only on the HTTP listener, which
// must be reachable by that web server alone (gtd listens on localhost), and
// the web server must set the header itself on every request, replacing
// whatever a browser sent under that name. Secret, if set, is a second header
// the web server adds ("Gtd-Proxy-Secret"), so that another program on the
// same machine cannot pose as it.
type ProxyAuth struct {
	Header string // the header that names the user, e.g. "User-Name"
	Secret string // must arrive as Gtd-Proxy-Secret, if set
	// Users translates the site's sign-in names (lower case) to gtd user ids.
	// If it has entries, only the names listed sign anyone in; if it is
	// empty, a sign-in name is the gtd user id.
	Users  map[string]string
	Logout string // where signing out goes: the site's own sign-out
	// Trusted are the addresses the web server in front connects from. The
	// header counts from these only; empty means this machine only.
	Trusted []netip.Prefix
}

// proxySecretHeader carries ProxyAuth.Secret.
const proxySecretHeader = "Gtd-Proxy-Secret"

type viaHTTPKey struct{}

// proxyUser is what the web server in front says about this request. named
// reports that it names someone: the request came over the HTTP listener
// from a trusted address, with the secret if one is set, and carries the
// header. user is then the gtd user id that name stands for, or "" if it
// stands for nobody here: such a request gets nothing. Without named, the
// header plays no part and gtd's own sign-in applies.
func (s *Server) proxyUser(r *http.Request) (user string, named bool) {
	p := s.ProxyAuth
	if p.Header == "" || r.Context().Value(viaHTTPKey{}) == nil {
		return "", false
	}
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return "", false
	}
	addr := from.Addr().Unmap()
	trusted := len(p.Trusted) == 0 && addr.IsLoopback()
	for _, t := range p.Trusted {
		trusted = trusted || t.Contains(addr)
	}
	if !trusted {
		return "", false
	}
	if p.Secret != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get(proxySecretHeader)), []byte(p.Secret)) != 1 {
		return "", false
	}
	name := strings.ToLower(strings.TrimSpace(r.Header.Get(p.Header)))
	switch {
	case name == "":
		return "", false
	case len(name) > 128:
		return "", true
	case len(p.Users) > 0:
		return p.Users[name], true // only who is listed
	}
	return name, true
}

// noAccess refuses a request of someone the site has signed in and gtd has
// no account for. The answer names who the web server said it is, and the
// log says so once in a while with what that name was translated to: that
// is what whoever set this up needs to see.
func (s *Server) noAccess(w http.ResponseWriter, r *http.Request, user string) {
	name := strings.TrimSpace(r.Header.Get(s.ProxyAuth.Header))
	if len(name) > 128 {
		name = name[:128]
	}
	now := s.st.Now()
	if last, _ := s.refused.Load(name); last == nil || now.Sub(last.(time.Time)) > 10*time.Minute {
		s.refused.Store(name, now)
		why := "no gtd user has that ID (auth.users is empty, so the name must be a gtd user ID)"
		switch {
		case len(s.ProxyAuth.Users) > 0 && user == "":
			why = "it is not listed in auth.users"
		case len(s.ProxyAuth.Users) > 0:
			why = fmt.Sprintf("auth.users maps it to %q, and there is no such gtd user, or it is deactivated", user)
		}
		fmt.Fprintf(errLog, "gtd: sign-in by header %s: the web server names %q: %s\n", s.ProxyAuth.Header, name, why)
	}
	fail(w, &keyError{http.StatusForbidden, "login.no_access", name})
}

// Look is a server's own colours: the title bar, the writing on it, and the
// logo's sign and ground. An empty one means the usual colour.
type Look struct {
	Bar    string `json:"bar,omitempty"`
	Text   string `json:"text,omitempty"`
	Brand  string `json:"brand,omitempty"`
	Logo   string `json:"logo,omitempty"`
	LogoBG string `json:"logo_bg,omitempty"`
	Accent string `json:"accent,omitempty"`
}

// ---- in-process transport ----

// Local returns a transport that serves requests in this process as the
// operator: the CLI's path when no daemon runs and it has opened the database
// itself. Whoever can open the database files can read them, so there is no
// challenge; user says whom user-level commands act as. It cannot be reached
// over the socket.
func (s *Server) Local(user string) http.RoundTripper { return local{s, user} }

type local struct {
	s    *Server
	user string
}

func (l local) RoundTrip(req *http.Request) (*http.Response, error) {
	pr, pw := io.Pipe()
	rw := &pipeWriter{header: http.Header{}, pw: pw, started: make(chan struct{})}
	ctx := context.WithValue(req.Context(), actorKey{}, actor{user: l.user, admin: true})
	go func() {
		defer func() {
			if p := recover(); p != nil {
				rw.start(http.StatusInternalServerError)
				pw.CloseWithError(fmt.Errorf("request aborted: %v", p))
				return
			}
			rw.start(http.StatusOK)
			pw.Close()
		}()
		l.s.mux.ServeHTTP(rw, req.WithContext(ctx))
	}()
	<-rw.started
	return &http.Response{StatusCode: rw.status, Status: http.StatusText(rw.status), Header: rw.header,
		Body: pr, Request: req, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}, nil
}

// pipeWriter is the http.ResponseWriter of an in-process request. The body is
// streamed through a pipe, so a large export is never held in memory.
type pipeWriter struct {
	header  http.Header
	pw      *io.PipeWriter
	status  int
	started chan struct{}
}

func (w *pipeWriter) Header() http.Header { return w.header }

func (w *pipeWriter) WriteHeader(status int) { w.start(status) }

func (w *pipeWriter) start(status int) {
	if w.status == 0 {
		w.status = status
		close(w.started)
	}
}

func (w *pipeWriter) Write(p []byte) (int, error) {
	w.start(http.StatusOK)
	return w.pw.Write(p)
}

// tokens lists, creates and revokes the acting user's own API tokens. A new
// token is shown once, in the answer to its creation.
func (s *Server) tokens(w http.ResponseWriter, r *http.Request, a actor) error {
	type view struct {
		ID       string    `json:"id"`
		Label    string    `json:"label"`
		Link     string    `json:"link,omitempty"` // made for a linked server
		Scopes   []string  `json:"scopes"`
		Created  time.Time `json:"created"`
		LastUsed time.Time `json:"last_used,omitzero"`
		Token    string    `json:"token,omitempty"`
		// Local: its assistant runs on our own machines (restrict.go).
		Local bool `json:"local,omitempty"`
		// Area: the one area its assistant is limited to, and its title.
		Area      string `json:"area,omitempty"`
		AreaTitle string `json:"area_title,omitempty"`
	}
	show := func(t store.Token, plain string) view {
		out := view{t.ID, t.Label, t.Link, t.Scopes, t.Created, t.LastUsed, plain, t.Local, t.Area, ""}
		if t.Area != "" {
			out.AreaTitle = "?" // the area is gone: the token reaches nothing
			if v, err := s.st.View(a.user); err == nil {
				if it, err := v.Find(t.Area); err == nil && it.Kind == core.KindArea {
					out.AreaTitle = it.Title
				}
			}
		}
		return out
	}
	switch r.Method {
	case "POST":
		var in struct {
			Label  string   `json:"label"`
			Scopes []string `json:"scopes"`
			Local  bool     `json:"local"`
			Area   string   `json:"area"` // limit an assistant's token to this area
		}
		if err := body(r, &in); err != nil {
			return err
		}
		if in.Area != "" {
			// The label is the name the assistant goes by, so it has to be one.
			if !slices.Contains(in.Scopes, store.ScopeMCP) || !core.ValidAgentName(strings.TrimSpace(in.Label)) {
				return fmt.Errorf("%w: a token limited to an area is one for assistants (scope %q) with a label that names its agent", core.ErrInvalid, store.ScopeMCP)
			}
			v, err := s.st.View(a.user)
			if err != nil {
				return err
			}
			if it, err := v.Find(in.Area); err != nil || it.Kind != core.KindArea {
				return fmt.Errorf("%w: area %s", core.ErrNotFound, in.Area)
			}
		}
		plain, t, err := s.st.AddToken(a.user, in.Label, "", in.Scopes)
		if err != nil {
			return err
		}
		if in.Area != "" {
			if t, err = s.st.SetTokenArea(a.user, t.ID, in.Area); err != nil {
				return err
			}
		}
		if in.Local {
			if t, err = s.st.SetTokenLocal(a.user, t.ID, true); err != nil {
				return err
			}
		}
		return reply(w, show(t, plain))
	case "PUT": // {local}: where the assistant that uses it runs
		var in struct {
			Local bool `json:"local"`
		}
		if err := body(r, &in); err != nil {
			return err
		}
		t, err := s.st.SetTokenLocal(a.user, r.PathValue("id"), in.Local)
		if err != nil {
			return err
		}
		return reply(w, show(t, ""))
	case "DELETE":
		if err := s.st.DeleteToken(a.user, r.PathValue("id")); err != nil {
			return err
		}
		return reply(w, map[string]bool{"ok": true})
	}
	list, err := s.st.Tokens(a.user)
	if err != nil {
		return err
	}
	out := []view{}
	for _, t := range list {
		out = append(out, show(t, ""))
	}
	return reply(w, out)
}

// KickLinks asks for a delivery to linked servers soon, without waiting.
func (s *Server) KickLinks() {
	if s.Kick != nil {
		select {
		case s.Kick <- struct{}{}:
		default:
		}
	}
}
