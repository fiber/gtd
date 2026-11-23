package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"golang.org/x/crypto/bcrypt"
)

// Confidential notes. A note marked confidential shows its text, files and
// thread only in a web session that has been unlocked with the user's PIN,
// for a few minutes. Everything that is not such a session sees its title
// and nothing more: lists, search, the similarity index, AI requests, MCP,
// the op listing.
//
// This is discretion, not a vault: the text is stored like any other, so
// whoever can read the server's database, a snapshot or an export can read
// it. The PIN keeps it off the screen and away from a borrowed browser.
// Every user has their own PIN; a confidential note in a shared space opens
// for each member with theirs.

const (
	notesOpenFor = 5 * time.Minute
	pinKey       = "pin" // user state: {hash}
)

type pinState struct {
	Hash string `json:"hash"`
}

func (s *Server) hasPIN(user string) bool {
	var p pinState
	return s.st.GetUserState(user, pinKey, &p) && p.Hash != ""
}

// notesOpen says whether the request's web session has confidential notes
// unlocked. Tokens, the command line and MCP never have.
func (s *Server) notesOpen(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	s.app.mu.Lock()
	defer s.app.mu.Unlock()
	return s.st.Now().Before(s.app.open[c.Value])
}

// veiled says whether the item's text must be withheld from this request.
func (s *Server) veiled(r *http.Request, v *store.View, it *core.Item) bool {
	return it != nil && lockedItem(v, it) && !s.notesOpen(r)
}

// lockedItem says whether an item is kept behind the PIN (core.Locked): a
// confidential note, or anything that is "no sharing" by its own mark, its
// project or a protected term.
func lockedItem(v *store.View, it *core.Item) bool {
	st, err := v.State(it.Space)
	if err != nil {
		return true // not readable for this user anyway
	}
	return core.Locked(st, it)
}

// errNoteLocked: the note has to be unlocked first.
var errNoteLocked = &keyError{http.StatusForbidden, "note.locked", "pin"}

// tooMany counts a wrong secret for the user under a name of its own, and
// says whether they are locked out for now. It is the login's rule.
func (s *Server) tooMany(name string, wrong bool) bool {
	now := s.st.Now()
	ap := s.app
	ap.mu.Lock()
	defer ap.mu.Unlock()
	f := ap.failures[name]
	if f != nil && f.count >= maxFailures && now.Before(f.until) {
		return true
	}
	if wrong {
		if f == nil || now.After(f.until) {
			f = &failure{}
			ap.failures[name] = f
		}
		f.count++
		f.until = now.Add(time.Minute)
	}
	return false
}

// forgive forgets the wrong attempts under a name, after a right one.
func (s *Server) forgive(name string) {
	s.app.mu.Lock()
	delete(s.app.failures, name)
	s.app.mu.Unlock()
}

// setPIN sets or changes the user's PIN for confidential notes. It asks for
// the account's password, so that an open browser is not enough to replace
// the PIN and read the notes.
//
//	PUT /me/pin {password, pin}
func (s *Server) setPIN(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Password string `json:"password"`
		PIN      string `json:"pin"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if !a.cookie {
		return errForbidden
	}
	if s.tooMany(a.user, false) {
		return &keyError{http.StatusTooManyRequests, "login.locked", "password"}
	}
	u := s.st.User(a.user)
	if u == nil || u.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)) != nil {
		s.tooMany(a.user, true)
		return &keyError{http.StatusBadRequest, "password.wrong", "password"}
	}
	s.forgive(a.user)
	if len(in.PIN) < 4 || len(in.PIN) > 8 || strings.Trim(in.PIN, "0123456789") != "" {
		return &keyError{http.StatusBadRequest, "note.pin_form", "pin"}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.PIN), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.st.PutUserState(a.user, pinKey, pinState{Hash: string(hash)}); err != nil {
		return err
	}
	return reply(w, map[string]bool{"pin": true})
}

// unlockNotes opens the user's confidential notes in this web session for a
// few minutes; lockNotes closes them at once.
//
//	POST /me/notes/unlock {pin} → {minutes}
//	POST /me/notes/lock
func (s *Server) unlockNotes(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		PIN string `json:"pin"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	c, err := r.Cookie(cookieName)
	if !a.cookie || err != nil {
		return errForbidden
	}
	var p pinState
	if !s.st.GetUserState(a.user, pinKey, &p) || p.Hash == "" {
		return &keyError{http.StatusBadRequest, "note.pin_unset", "pin"}
	}
	name := a.user + "\x00pin" // counted apart from the password's attempts
	if s.tooMany(name, false) {
		return &keyError{http.StatusTooManyRequests, "note.pin_locked", "pin"}
	}
	if bcrypt.CompareHashAndPassword([]byte(p.Hash), []byte(in.PIN)) != nil {
		s.tooMany(name, true)
		return &keyError{http.StatusBadRequest, "note.pin_wrong", "pin"}
	}
	s.forgive(name)
	now := s.st.Now()
	s.app.mu.Lock()
	for k, until := range s.app.open { // forget what has run out
		if now.After(until) {
			delete(s.app.open, k)
		}
	}
	s.app.open[c.Value] = now.Add(notesOpenFor)
	s.app.mu.Unlock()
	return reply(w, map[string]any{"minutes": int(notesOpenFor / time.Minute)})
}

func (s *Server) lockNotes(w http.ResponseWriter, r *http.Request, a actor) error {
	if c, err := r.Cookie(cookieName); err == nil {
		s.app.mu.Lock()
		delete(s.app.open, c.Value)
		s.app.mu.Unlock()
	}
	return reply(w, map[string]bool{"ok": true})
}

// guardOps refuses what would read or rewrite a confidential note behind a
// lock: changing its text, fields or files, and above all taking the mark
// off. Moving it between states (archive, trash) and commenting stay
// possible. A note may be marked confidential only by someone with a PIN,
// or nobody could open it again.
func (s *Server) guardOps(r *http.Request, v *store.View, user string, ops []core.Op) error {
	open := s.notesOpen(r)
	for _, op := range ops {
		marks := false
		switch op.Type {
		case core.OpCreate:
			var it core.Item
			marks = json.Unmarshal(op.Payload, &it) == nil && (it.Confidential || it.Restrict == core.RestrictPrivate)
		case core.OpPatch:
			for _, c := range op.Changes {
				marks = marks || c.Field == "confidential" && string(c.New) == "true" ||
					c.Field == "restrict" && string(c.New) == `"`+core.RestrictPrivate+`"` // "no sharing" is PIN-locked too
			}
		}
		if marks && !s.hasPIN(user) {
			return &keyError{http.StatusBadRequest, "note.pin_unset", "pin"}
		}
		if open || op.Item == "" || op.Type != core.OpPatch && op.Type != core.OpAttach && op.Type != core.OpDetach {
			continue
		}
		if it, err := v.Find(op.Item); err == nil && lockedItem(v, it) {
			return errNoteLocked // also: lowering "no sharing", or leaving the project that makes it so
		}
	}
	return nil
}

// veilOps blanks the text of confidential notes in a listing of ops.
func veilOps(ops []core.Op, confidential func(id string) bool) {
	for i := range ops {
		op := &ops[i]
		if !confidential(op.Item) {
			continue
		}
		if op.Type == core.OpCreate {
			var it core.Item
			if json.Unmarshal(op.Payload, &it) == nil {
				op.Payload, _ = json.Marshal(map[string]any{"id": it.ID, "kind": it.Kind, "state": it.State, "title": it.Title, "confidential": true})
			}
		}
		for j := range op.Changes {
			if c := &op.Changes[j]; c.Field == "body" || c.Field == "fields" {
				c.Old, c.New = nil, json.RawMessage(`"(confidential)"`)
			}
		}
	}
}

// blobOpen says whether an attachment may be served to this request: not if
// every item of the user's spaces that carries it is a confidential note
// behind a lock.
func (s *Server) blobOpen(r *http.Request, v *store.View, sha string) bool {
	if s.notesOpen(r) {
		return true
	}
	carried, plain := false, false
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			continue
		}
		st.Each(func(it *core.Item) {
			for _, a := range it.Attachments {
				if a.SHA256 == sha {
					carried = true
					plain = plain || !core.Locked(st, it)
				}
			}
		})
	}
	return plain || !carried // comment attachments are not on items: the thread's own check covers them
}

// openBody is an item's text for lists and for matching words: none for a
// confidential note, whoever asks. Its text is read on its own page only.
func openBody(st *core.State, it *core.Item) string {
	if core.Locked(st, it) {
		return ""
	}
	return it.Body
}
