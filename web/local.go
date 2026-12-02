package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/fiber/gtd/core"
)

// Hand-over to another user of this server. It works like the hand-over to
// a linked server (handover.go), without a link and without a queue: the
// action stays with the one who gave it, waiting; the other gets a copy in
// their inbox, marked with who it is from; what either writes in the thread
// reaches the other copy, and so does what became of the copy (done,
// dropped, handed back). Neither sees anything else of the other's. No
// shared space is involved.
//
// Where the link code names a link, this names the user as "@<id>": in the
// giver's "handed" state and in the copy's source ("@<giver>:<item>").

const localMark = "@"

// localUser returns the user a link name stands for, if it is one.
func localUser(link string) (string, bool) { return strings.CutPrefix(link, localMark) }

// colleague finds another user of this server by ID or name, however it is
// capitalised: someone an action can be given to. Service users and
// deactivated ones are not among them.
func (s *Server) colleague(me, name string) *core.User {
	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), localMark))
	var found *core.User
	s.st.EachUser(func(u *core.User) {
		if u.ID != me && !u.Service && !u.Disabled && (strings.EqualFold(u.ID, name) || u.Name != "" && strings.EqualFold(u.Name, name)) {
			if found == nil || u.ID == strings.ToLower(name) {
				c := *u
				found = &c
			}
		}
	})
	return found
}

// names are the other users of this server by ID, as they are called: for
// showing "@eric" as "Eric".
func (s *Server) names(me string) map[string]string {
	out := map[string]string{}
	s.st.EachUser(func(u *core.User) {
		if u.ID != me && !u.Service {
			out[u.ID] = cmpOr(u.Name, u.ID)
		}
	})
	return out
}

// sentTo remembers whom the user captured for, the latest first: the capture
// page keeps a chip for the four they write to most recently.
func (s *Server) sentTo(user, to string) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	var recent []string
	s.st.GetUserState(user, "capture_to", &recent)
	recent = append([]string{to}, slices.DeleteFunc(recent, func(id string) bool { return id == to })...)
	if len(recent) > 4 {
		recent = recent[:4]
	}
	s.st.PutUserState(user, "capture_to", recent)
}

// recentTo lists them, without anyone who is gone or deactivated since.
func (s *Server) recentTo(user string) []string {
	var recent []string
	s.st.GetUserState(user, "capture_to", &recent)
	out := []string{}
	for _, id := range recent {
		if u := s.st.User(id); u != nil && !u.Disabled && !u.Service {
			out = append(out, id)
		}
	}
	return out
}

// colleagues are the names offered when giving something away.
func (s *Server) colleagues(me string) []string {
	out := []string{}
	s.st.EachUser(func(u *core.User) {
		if u.ID != me && !u.Service && !u.Disabled {
			out = append(out, cmpOr(u.Name, u.ID))
		}
	})
	slices.Sort(out)
	return out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// giveTo hands an open action of the user's to another user: the action
// waits for them, and a copy lands in their inbox.
func (s *Server) giveTo(user string, it *core.Item, st *core.State, apply func(...core.Op) error, to *core.User) error {
	// A colleague can also be given a step that still waits for another
	// (planned): they see it coming. A linked server or an agent is not.
	if planned := *it; !s.canHandOver(user, it) {
		if planned.State = core.StNext; it.State != core.StPlanned || !s.canHandOver(user, &planned) {
			return fmt.Errorf("%w: item %s (%s, %s) cannot be given to %s: it takes an open action of yours that was not itself given to you", core.ErrInvalid, it.ID, it.Kind, it.State, to.ID)
		}
	}
	if was := s.handedNow(user, it); was != "" {
		return fmt.Errorf("%w: item %s was handed to %q already", core.ErrConflict, it.ID, was)
	}
	// The gate, before anything changes: what may not be shared stays.
	if err := gate(st, it, core.ExitShare); err != nil {
		return err
	}
	theirs, err := s.st.View(to.ID)
	if err != nil {
		return err
	}
	name := cmpOr(to.Name, to.ID)
	var ops []core.Op
	if it.WaitingOn != name {
		c := core.FieldChange{Field: "waiting_on", New: mustJSON(name)}
		if it.WaitingOn != "" {
			c.Old = mustJSON(it.WaitingOn)
		}
		ops = append(ops, core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev, Changes: []core.FieldChange{c}})
	}
	if it.State == core.StSomeday {
		ops = append(ops, core.Op{Via: "web", Type: core.OpTransition, Item: it.ID, BaseRev: it.Rev,
			Changes: []core.FieldChange{{Field: "state", Old: mustJSON(core.StSomeday), New: mustJSON(core.StWaiting)}}})
	}
	if len(ops) > 0 {
		if err := apply(ops...); err != nil {
			return err
		}
	}
	from := localMark + user
	text := handTextWith(st, it)
	if it.State == core.StPlanned {
		var first []string
		for _, b := range it.BlockedBy {
			if x := st.Item(b); x != nil && x.State != core.StDone && x.State != core.StDropped && x.State != core.StTrashed {
				first = append(first, x.Title)
			}
		}
		if len(first) > 0 {
			text += "\n\n(Not yet: it waits for \"" + strings.Join(first, "\", \"") + "\" first.)"
		}
	}
	if _, err := theirs.CaptureOnce(linkOp(from, to.ID, fmt.Sprintf("hand/%s/%d", it.ID, it.Rev)), text, "", // given again after taking it back: a new copy
		core.Source{Via: core.ViaHandover, Ref: from + ":" + it.ID}, slices.Clone(it.Attachments)); err != nil {
		return err
	}
	if err := s.setReturned(user, it.ID, false); err != nil {
		return err
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	m := s.handed(user)
	m[it.ID] = localMark + to.ID
	return s.st.PutUserState(user, "handed", m)
}

// takeBack is the one thing to do with an action that was given away, other
// than finishing it: it is the user's own next action again, and the other
// is told, with a line from the user if they wrote one.
//
//	POST /items/{id}/takeback {note}
func (s *Server) takeBack(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Note string `json:"note"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 2000 {
		return fmt.Errorf("%w: the note has up to 2000 characters", core.ErrInvalid)
	}
	_, it, apply, err := s.growing(r, a)
	if err != nil {
		return err
	}
	if s.handedNow(a.user, it) == "" {
		return fmt.Errorf("%w: item %s is not given to anyone", core.ErrConflict, it.ID)
	}
	var op core.Op
	if it.WaitingOn != "" { // nobody to wait for: the action is next again
		op = core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev,
			Changes: []core.FieldChange{{Field: "waiting_on", Old: mustJSON(it.WaitingOn)}}}
	} else {
		op = core.Op{Via: "web", Type: core.OpTransition, Item: it.ID, BaseRev: it.Rev,
			Changes: []core.FieldChange{{Field: "state", Old: mustJSON(it.State), New: mustJSON(core.StNext)}}}
	}
	s.takeNote.Store(it.ID, in.Note)
	defer s.takeNote.Delete(it.ID)
	if err := apply(op); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

// deliver puts a note about a handed-over action straight into the other
// user's copy: there is no server in between to queue it for.
func (s *Server) deliver(from, to string, n linkNote) {
	if u := s.st.User(to); u == nil || u.Disabled {
		return
	}
	v, err := s.st.View(to)
	if err != nil {
		return
	}
	s.applyNote(v, to, localMark+from, n)
}
