package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web/structure"
)

// Hand-over to a linked server (core/link.go). An action is given to the
// person at the other end of a link: it stays here, waiting for them, and
// arrives there as a capture marked with where it came from. Each side owns
// its copy. Two things travel afterwards, over the link's outbox like the
// captures do: what either side writes in the thread, and what became of the
// copy (done, dropped, handed back, reopened). Both arrive as comments and
// change nothing by themselves.
//
// Per user this keeps, as user state like the links themselves:
//
//	handed     item → link     what this user handed over (the origin side)
//	handed-in  item → outcome  what the origin was last told about a copy
//	outnotes   []linkNote      notes waiting to reach a linked server

// linkNote is a comment or an outcome on its way to the other copy.
type linkNote struct {
	ID      string `json:"id"`             // the same on every attempt
	Link    string `json:"link,omitempty"` // the link it waits for (not sent)
	Origin  string `json:"origin"`         // the item's ID on the server that handed it over
	To      string `json:"to"`             // which copy it is for: "origin" or "copy"
	Kind    string `json:"kind"`           // "comment" or "outcome"
	Outcome string `json:"outcome,omitempty"`
	Text    string `json:"text,omitempty"`
	// Taken: with this line the origin takes back what it handed over, or
	// no longer wants it. (A version that does not know it reads a line.)
	Taken bool `json:"taken,omitempty"`
	// By: the line was written by this agent of the sender's, not by the
	// person. (A version that does not know it shows the person.)
	By     string    `json:"by,omitempty"`
	Queued time.Time `json:"queued,omitzero"` // when it was queued here (not sent)
}

const (
	noteToOrigin = "origin"
	noteToCopy   = "copy"
	noteComment  = "comment"
	noteOutcome  = "outcome"

	// noteKeep is how long a note waits for a server that does not take it:
	// one that is gone, or runs a version that knows no notes.
	noteKeep    = 30 * 24 * time.Hour
	maxNoteText = 1 << 16
)

// fromLink says which link handed an item over, and its ID over there.
func fromLink(it *core.Item) (link, origin string) {
	if it.Source.Via != core.ViaHandover {
		return "", ""
	}
	i := strings.LastIndex(it.Source.Ref, ":")
	if i <= 0 {
		return "", ""
	}
	return it.Source.Ref[:i], it.Source.Ref[i+1:]
}

// handText is what a handed-over action says on the other side: its title,
// and its text if it has one.
func handText(it *core.Item) string {
	if body := strings.TrimSpace(it.Body); body != "" && body != it.Title {
		return it.Title + "\n\n" + body
	}
	return it.Title
}

// handTextWith is handText with the notes the action's text links to: the
// other has no way to open a note of this user's, so what is attached goes
// along as text, below the action's own. A note that may not be shared
// (the gate) or is confidential stays behind, and the text says that one did.
func handTextWith(st *core.State, it *core.Item) string {
	text := handText(it)
	const most = 30000 // characters of one note
	for _, id := range structure.LinksTo(it.Body) {
		n := st.Item(id)
		if n == nil || n.Kind != core.KindNote || n.State == core.StTrashed {
			continue
		}
		link := regexp.MustCompile(`\[\[` + regexp.QuoteMeta(id) + `(\|[^\]]*)?\]\]`)
		if n.Confidential || gate(st, n, core.ExitShare) != nil {
			text = link.ReplaceAllLiteralString(text, "(a note that is not shared)")
			continue
		}
		body := strings.TrimSpace(n.Body)
		if r := []rune(body); len(r) > most {
			body = string(r[:most]) + "…"
		}
		text = link.ReplaceAllLiteralString(text, "“"+n.Title+"” (attached below)")
		text += "\n\n---\n\n**Attached note: " + n.Title + "**\n\n" + body
	}
	return text
}

func (s *Server) handed(user string) map[string]string {
	m := map[string]string{}
	s.st.GetUserState(user, "handed", &m)
	return m
}

// handedNow says whom an item is handed to as things stand. A hand-over holds
// while the action waits (or is finished): if its owner has made it their
// own next action again, or parked it, they have taken it back, and the
// record no longer counts.
func (s *Server) handedNow(user string, it *core.Item) string {
	to := s.handed(user)[it.ID]
	if to != "" && (it.State == core.StNext || it.State == core.StSomeday || s.returnedBy(user)[it.ID]) {
		return ""
	}
	return to
}

// returnedBy are the user's handed-over items that the other handed back.
func (s *Server) returnedBy(user string) map[string]bool {
	m := map[string]bool{}
	s.st.GetUserState(user, "returned", &m)
	return m
}

func (s *Server) setReturned(user, id string, on bool) error {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	m := s.returnedBy(user)
	if m[id] == on {
		return nil
	}
	if delete(m, id); on {
		m[id] = true
	}
	return s.st.PutUserState(user, "returned", m)
}

// takenBack ends a hand-over the owner has gone back on: the record goes,
// and the other copy is told once, in its thread. That copy stays its
// owner's to do with as they like.
func (s *Server) takenBack(user string, it *core.Item, opID, text string) {
	if s.returnedBy(user)[it.ID] {
		return // the other handed it back: there is nobody to tell
	}
	s.linkMu.Lock()
	m := s.handed(user)
	to := m[it.ID]
	delete(m, it.ID)
	err := s.st.PutUserState(user, "handed", m)
	s.linkMu.Unlock()
	if to == "" || err != nil {
		return
	}
	if why, ok := s.takeNote.LoadAndDelete(it.ID); ok && why.(string) != "" {
		text += "\n\n" + why.(string)
	}
	s.queueNote(user, to, linkNote{ID: "b-" + opID, Origin: it.ID, To: noteToCopy, Kind: noteComment, Text: text, Taken: true})
}

// waitAgain puts a given-away action that was just unblocked back among what
// its owner waits for.
func (s *Server) waitAgain(user, id string) {
	v, err := s.st.View(user)
	if err != nil {
		return
	}
	it, err := v.Find(id)
	if err != nil || it.State != core.StNext || it.WaitingOn == "" || s.handed(user)[id] == "" {
		return
	}
	op := core.Op{Via: "web", Type: core.OpTransition, Item: id, BaseRev: it.Rev,
		Changes: []core.FieldChange{{Field: "state", Old: mustJSON(core.StNext), New: mustJSON(core.StWaiting)}}}
	if _, err := v.Apply(it.Space, op); err != nil {
		fmt.Fprintf(errLog, "gtd: item %s, given to %s and unblocked, could not be made waiting again: %v\n", id, s.handed(user)[id], err)
	}
}

// textChanged notes that the user changed the text of an action that has a
// copy elsewhere, and tells that copy what it reads once no further change
// has followed for a while. A text travels with a hand-over only once;
// without this, "see what I wrote at the top" points at nothing.
func (s *Server) textChanged(user, id string) {
	wait := s.TextRelay
	if wait == 0 {
		wait = 2 * time.Minute
	}
	key := user + "\x00" + id
	s.textMu.Lock()
	defer s.textMu.Unlock()
	if s.textWait == nil {
		s.textWait = map[string]*time.Timer{}
	}
	if t := s.textWait[key]; t != nil {
		t.Stop()
	}
	s.textWait[key] = time.AfterFunc(wait, func() {
		s.textMu.Lock()
		delete(s.textWait, key)
		s.textMu.Unlock()
		v, err := s.st.View(user)
		if err != nil {
			return
		}
		it, err := v.Find(id)
		if err != nil || it.State == core.StTrashed {
			return
		}
		text := "✎ The text was changed there. It reads now:\n\n" + it.Title
		if body := strings.TrimSpace(it.Body); body != "" && body != it.Title {
			text += "\n\n" + body
		}
		if r := []rune(text); len(r) > maxNoteText/4 {
			text = string(r[:maxNoteText/4]) + "…"
		}
		n := linkNote{ID: fmt.Sprintf("x-%s-%d", it.ID, it.Rev), Kind: noteComment, Text: text}
		if link, origin := fromLink(it); link != "" && it.Source.By == user {
			n.Origin, n.To = origin, noteToOrigin
			s.queueNote(user, link, n)
		} else if to := s.handedNow(user, it); to != "" && link == "" {
			n.Origin, n.To = it.ID, noteToCopy
			s.queueNote(user, to, n)
		}
	})
}

// outNotes are the user's notes that still wait, without the ones that waited
// too long.
func (s *Server) outNotes(user string) []linkNote {
	var all []linkNote
	s.st.GetUserState(user, "outnotes", &all)
	cut := s.st.Now().Add(-noteKeep)
	return slices.DeleteFunc(all, func(n linkNote) bool { return n.Queued.Before(cut) })
}

// queueNote puts a note into the outbox for a link. Without that link there
// is nowhere to send it, and it is dropped.
func (s *Server) queueNote(user, link string, n linkNote) {
	if to, ok := localUser(link); ok {
		s.deliver(user, to, n) // another user of this server (local.go)
		return
	}
	if !slices.ContainsFunc(s.userLinks(user), func(l Link) bool { return l.Name == link }) {
		return
	}
	n.Link, n.Queued = link, s.st.Now()
	s.linkMu.Lock()
	all := s.outNotes(user)
	if !slices.ContainsFunc(all, func(x linkNote) bool { return x.Link == link && x.ID == n.ID }) {
		s.st.PutUserState(user, "outnotes", append(all, n))
	}
	s.linkMu.Unlock()
	s.wakes.wake(user, link)
	s.KickLinks()
}

// dropNotes removes delivered notes from the outbox for a link.
func (s *Server) dropNotes(user, link string, ids []string) error {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	left := slices.DeleteFunc(s.outNotes(user), func(n linkNote) bool { return n.Link == link && slices.Contains(ids, n.ID) })
	return s.st.PutUserState(user, "outnotes", left)
}

// wire returns the notes waiting for a link as they are sent.
func (s *Server) wire(user, link string) []linkNote {
	out := []linkNote{}
	for _, n := range s.outNotes(user) {
		if n.Link == link {
			n.Link, n.Queued = "", time.Time{}
			out = append(out, n)
		}
	}
	return out
}

// onOps looks at every logged op (store.OnOps) for what the other copy of a
// handed-over item should hear: a comment by the user whose link it is, and
// a change of what became of a copy. What arrived over a link is not sent
// back.
func (s *Server) onOps(_ string, ops []core.Op, items map[string]*core.Item) {
	for _, op := range ops {
		it := items[op.Item]
		if it == nil || op.Via == core.ViaLink {
			continue
		}
		if _, quiet := s.quiet.LoadAndDelete(op.ID); quiet {
			continue
		}
		link, origin := fromLink(it)
		if link != "" {
			if _, joined := s.joinOf(it.Source.By, it.ID); joined {
				continue // another item stands in for this copy (join.go)
			}
		} else {
			s.joinedOps(op, it)
		}
		// A step that was given away while it still waited for another has
		// been unblocked: it is "next" by the rule for every step (SPEC
		// §6.2), and goes on to wait for the one who has it. That is a
		// batch of its own, after this one: the space is still locked here.
		if op.Actor == core.System && op.Type == core.OpTransition && it.State == core.StNext && it.WaitingOn != "" && it.Owner != "" && s.handed(it.Owner)[it.ID] != "" {
			go s.waitAgain(it.Owner, it.ID)
		}
		// The owner made a handed-over action their own again (cleared whom
		// it waits for, or moved it): the hand-over is over.
		if op.Type != core.OpComment && link == "" && s.handed(op.Actor)[it.ID] != "" {
			switch it.State {
			case core.StNext, core.StSomeday:
				s.takenBack(op.Actor, it, op.ID, "← taken back: it no longer waits for you there.")
			case core.StDropped, core.StTrashed:
				// The one who asked no longer wants it: the other must hear
				// that, or goes on working. (Done is not told: it usually
				// follows the other's own "done".)
				s.takenBack(op.Actor, it, op.ID, "← dropped there: it is no longer wanted.")
			}
		}
		// The text of an action that has a copy elsewhere was changed by its
		// owner: the other copy is told what it reads now, once they stop.
		if op.Type == core.OpPatch && op.Actor != core.System && slices.ContainsFunc(op.Changes, func(c core.FieldChange) bool { return c.Field == "body" }) &&
			(link != "" && op.Actor == it.Source.By || link == "" && s.handedNow(op.Actor, it) != "") {
			s.textChanged(op.Actor, it.ID)
		}
		if op.Type == core.OpComment {
			var c core.Comment
			if json.Unmarshal(op.Payload, &c) != nil || strings.TrimSpace(c.Body) == "" {
				continue
			}
			n := linkNote{ID: "c-" + c.ID, Kind: noteComment, Text: c.Body, By: writtenBy(op, c)}
			if link != "" && op.Actor == it.Source.By {
				n.Origin, n.To = origin, noteToOrigin
				s.queueNote(op.Actor, link, n)
			} else if to := s.handedNow(op.Actor, it); to != "" && link == "" {
				n.Origin, n.To = it.ID, noteToCopy
				s.queueNote(op.Actor, to, n)
			}
			continue
		}
		if link == "" {
			continue
		}
		if out := s.report(it.Source.By, it.ID, it.State); out != "" {
			s.queueNote(it.Source.By, link, linkNote{ID: "o-" + op.ID, Origin: origin, To: noteToOrigin, Kind: noteOutcome, Outcome: out})
		}
	}
}

// writtenBy names the agent that wrote a comment with a token of the
// user's, or "" for the user's own line.
func writtenBy(op core.Op, c core.Comment) string {
	if op.Via == core.ViaMCP {
		return c.From
	}
	return ""
}

// report records what the origin of a copy is told now that the copy is in
// state, and returns it, or "" if there is nothing new to tell.
func (s *Server) report(user, item, state string) string {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	told := map[string]string{}
	s.st.GetUserState(user, "handed-in", &told)
	out := core.HandoverOutcome(told[item], state)
	if out != "" {
		told[item] = out
		s.st.PutUserState(user, "handed-in", told)
	}
	return out
}

// setTold sets what the origin of a copy was told last, and returns what it
// was before.
func (s *Server) setTold(user, item, outcome string) (was string) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	told := map[string]string{}
	s.st.GetUserState(user, "handed-in", &told)
	was = told[item]
	if told[item] = outcome; outcome == "" {
		delete(told, item)
	}
	s.st.PutUserState(user, "handed-in", told)
	return was
}

// canHandOver says whether the user could hand this item to a linked server:
// an open action that is theirs to change, that is not blocked, did not come
// from a linked server itself, and was not handed over already.
func (s *Server) canHandOver(user string, it *core.Item) bool {
	if it.Kind != core.KindAction || it.Source.Via == core.ViaHandover || (it.Owner != "" && it.Owner != user) {
		return false
	}
	return it.State == core.StNext || it.State == core.StWaiting || it.State == core.StSomeday
}

// handOver gives an action to a linked server: it becomes something the user
// waits for from that link, and goes into the outbox.
//
//	POST /items/{id}/handover {link}
func (s *Server) handOver(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Link string `json:"link"`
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
	if !slices.ContainsFunc(s.userLinks(a.user), func(l Link) bool { return l.Name == in.Link }) {
		return fmt.Errorf("%w: linked server %q", core.ErrNotFound, in.Link)
	}
	if to := s.handedNow(a.user, it); to != "" {
		return fmt.Errorf("%w: item %s was handed to %q already", core.ErrConflict, it.ID, to)
	}
	if !s.canHandOver(a.user, it) {
		return fmt.Errorf("%w: item %s (%s, %s) cannot be handed over: it takes an open action of yours that did not come from a linked server", core.ErrInvalid, it.ID, it.Kind, it.State)
	}
	// The gate, before anything changes: an item that may not go there is
	// not set to waiting either.
	if err := s.linkGate(v, a.user, in.Link, it); err != nil {
		return err
	}
	var ops []core.Op
	rev := it.Rev
	if it.WaitingOn != in.Link {
		c := core.FieldChange{Field: "waiting_on", New: mustJSON(in.Link)}
		if it.WaitingOn != "" {
			c.Old = mustJSON(it.WaitingOn)
		}
		ops = append(ops, core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: rev, Changes: []core.FieldChange{c}})
		rev++ // the rule makes a next action waiting in the same op
	}
	if it.State == core.StSomeday {
		ops = append(ops, core.Op{Via: "web", Type: core.OpTransition, Item: it.ID, BaseRev: rev,
			Changes: []core.FieldChange{{Field: "state", New: mustJSON(core.StWaiting)}}})
	}
	if len(ops) > 0 {
		if _, err := v.Apply(it.Space, ops...); err != nil {
			return err
		}
	}
	if err := s.recordHandover(a.user, in.Link, it.ID); err != nil {
		return err
	}
	return reply(w, map[string]string{"id": it.ID, "handed_to": in.Link})
}

// recordHandover notes that the user handed an item to a link and queues it.
func (s *Server) recordHandover(user, link, item string) error {
	if err := s.setReturned(user, item, false); err != nil {
		return err
	}
	s.linkMu.Lock()
	m := s.handed(user)
	m[item] = link
	err := s.st.PutUserState(user, "handed", m)
	if err == nil {
		out := s.outbox(user)
		if !slices.ContainsFunc(out, func(e outEntry) bool { return e.Link == link && e.Item == item }) {
			err = s.st.PutUserState(user, "outbox", append(out, outEntry{Link: link, Item: item, Hand: true}))
		}
	}
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	s.wakes.wake(user, link)
	s.KickLinks()
	return nil
}

// handedItem finds, in the ops Clarify logged, the action that waits for the
// link: the one to hand over.
func handedItem(logged []core.Op, link string) string {
	for _, op := range logged {
		switch op.Type {
		case core.OpCreate:
			var it core.Item
			if json.Unmarshal(op.Payload, &it) == nil && it.Kind == core.KindAction && it.WaitingOn == link {
				return it.ID
			}
		case core.OpPatch, core.OpTransition:
			for _, c := range op.Changes {
				var to string
				if c.Field == "waiting_on" && json.Unmarshal(c.New, &to) == nil && to == link {
					return op.Item
				}
			}
		}
	}
	return ""
}

// handBack gives a handed-over item back to the server it came from, with a
// reason. The reason goes into the thread here, the copy is dropped (a
// capture is trashed), and the origin is told once, with the reason.
//
//	POST /items/{id}/handback {why}
func (s *Server) handBack(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Why string `json:"why"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if in.Why = strings.TrimSpace(in.Why); in.Why == "" || len(in.Why) > maxNoteText {
		return fmt.Errorf("%w: a hand-back needs a reason (up to %d characters)", core.ErrInvalid, maxNoteText)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	link, origin := fromLink(it)
	if link == "" || it.Source.By != a.user {
		return fmt.Errorf("%w: item %s was not handed to you by a linked server", core.ErrInvalid, it.ID)
	}
	if s.takenFrom(a.user)[it.ID] {
		return fmt.Errorf("%w: item %s was taken back by the one who gave it to you", core.ErrConflict, it.ID)
	}
	if j, joined := s.joinOf(a.user, it.ID); joined {
		return fmt.Errorf("%w: item %s is joined with %s: stop sharing there to give it back", core.ErrConflict, it.ID, j.Item)
	}
	// The outcome is recorded first, so that dropping the copy does not
	// report "dropped" as well.
	told := s.setTold(a.user, it.ID, core.OutcomeHandedBack)
	if told == core.OutcomeHandedBack || told == core.OutcomeDropped || told == core.OutcomeDone {
		s.setTold(a.user, it.ID, told)
		return fmt.Errorf("%w: item %s is closed there already (%s)", core.ErrConflict, it.ID, told)
	}
	why := s.st.NewID()
	s.quiet.Store(why, true) // the reason travels with the outcome, not as a comment too
	ops := []core.Op{{ID: why, Via: "web", Type: core.OpComment, Item: it.ID, Payload: mustJSON(core.Comment{Body: in.Why})}}
	for _, to := range []string{core.StDropped, core.StTrashed} {
		if slices.Contains(core.Transitions(it), to) {
			ops = append(ops, core.Op{Via: "web", Type: core.OpTransition, Item: it.ID, BaseRev: it.Rev,
				Changes: []core.FieldChange{{Field: "state", New: mustJSON(to)}}})
			break
		}
	}
	if _, err := v.Apply(it.Space, ops...); err != nil {
		s.quiet.Delete(why)
		s.setTold(a.user, it.ID, told)
		return err
	}
	s.queueNote(a.user, link, linkNote{ID: "o-" + why, Origin: origin, To: noteToOrigin, Kind: noteOutcome,
		Outcome: core.OutcomeHandedBack, Text: in.Why})
	return reply(w, map[string]bool{"ok": true})
}

// copyOf finds the user's copy of an item a link handed over: the latest,
// if it was taken back and given again.
func copyOf(v *store.View, user, link, origin string) *core.Item {
	var latest *core.Item
	for _, sp := range v.Spaces() {
		found, err := v.Items(sp.ID, func(it *core.Item) bool {
			return it.Source.Via == core.ViaHandover && it.Source.Ref == link+":"+origin && it.Source.By == user
		})
		if err != nil {
			continue
		}
		for _, it := range found {
			if latest == nil || it.ID > latest.ID {
				latest = it
			}
		}
	}
	return latest
}

// takenFrom are the user's copies whose origin took them back.
func (s *Server) takenFrom(user string) map[string]bool {
	m := map[string]bool{}
	s.st.GetUserState(user, "taken-from", &m)
	return m
}

// withdrawn records that the origin took back what it gave the user. The
// copy can no longer be handed back or joined. If the user has not touched
// it (a capture still in their inbox), it leaves the inbox for the trash:
// the one who put it there took it away again. Anything they made of it
// stays theirs. A join ends: the item that stood in is the user's alone.
func (s *Server) withdrawn(v *store.View, user string, cp *core.Item) error {
	s.linkMu.Lock()
	m := s.takenFrom(user)
	m[cp.ID] = true
	err := s.st.PutUserState(user, "taken-from", m)
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	if _, joined := s.joinOf(user, cp.ID); joined {
		return s.setJoins(user, func(all []join) []join { return slices.DeleteFunc(all, func(j join) bool { return j.Copy == cp.ID }) })
	}
	if cp.Kind != core.KindCapture || cp.State != core.StInbox {
		return nil
	}
	_, err = v.Apply(cp.Space, core.Op{Via: core.ViaLink, Type: core.OpTransition, Item: cp.ID, BaseRev: cp.Rev,
		Changes: []core.FieldChange{{Field: "state", Old: mustJSON(core.StInbox), New: mustJSON(core.StTrashed)}}})
	return err
}

// applyNote adds a note from a link to the thread of the item it is about.
// handled says that the sender may forget it: it was added, was added
// before, or can never be (no such item here). A note this version does not
// understand is not handled and stays queued over there; it holds up
// nothing else.
func (s *Server) applyNote(v *store.View, user, link string, n linkNote) (handled bool, err error) {
	if n.Kind != noteComment && n.Kind != noteOutcome {
		return false, nil
	}
	if n.ID == "" || len(n.ID) > 80 || len(n.Text) > maxNoteText {
		return true, nil
	}
	var it, cp *core.Item
	switch n.To {
	case noteToOrigin:
		if s.handed(user)[n.Origin] == link {
			it, _ = v.Find(n.Origin)
		}
	case noteToCopy:
		if n.Kind == noteOutcome {
			return false, nil // an origin reports no outcome (yet)
		}
		if it = copyOf(v, user, link, n.Origin); it != nil {
			if cp = it; s.takenFrom(user)[it.ID] {
				return true, nil // taken back: nothing more arrives for it
			}
			if j, joined := s.joinOf(user, it.ID); joined {
				it, _ = v.Find(j.Item) // the item that stands in for it
			}
		}
	default:
		return false, nil
	}
	if it == nil || n.Kind == noteComment && strings.TrimSpace(n.Text) == "" {
		return true, nil
	}
	c := core.Comment{Body: n.Text, From: link}
	if core.ValidAgentName(n.By) {
		c.Agent = n.By
	}
	if n.Kind == noteOutcome {
		c.Outcome = n.Outcome
	}
	_, err = v.Apply(it.Space, core.Op{ID: linkOp(link, user, "note/"+n.ID), Via: core.ViaLink, Type: core.OpComment,
		Item: it.ID, Payload: mustJSON(c)})
	switch {
	case errors.Is(err, core.ErrInvalid):
		return false, nil // an outcome this version does not know
	case err != nil:
		return false, err
	}
	if n.Taken && cp != nil {
		if cp, err = v.Find(cp.ID); err == nil {
			err = s.withdrawn(v, user, cp)
		}
		return true, err
	}
	if n.Kind == noteOutcome && n.Outcome == core.OutcomeDone && n.To == noteToOrigin {
		if err := s.closeWith(v, user, it.ID); err != nil {
			return true, err
		}
	}
	if n.Kind == noteOutcome && n.Outcome == core.OutcomeHandedBack && n.To == noteToOrigin &&
		!slices.ContainsFunc(s.userLinks(user), func(l Link) bool { return l.Name == link && l.Agent }) {
		// A person handed it back: it is the user's own again. (An agent's
		// runner hands back to ask; its action goes on waiting for the answer.)
		if err := s.returned(v, user, it.ID); err != nil {
			return true, err
		}
	}
	return true, nil
}

// returned makes an action its owner's own again after the person it was
// given to handed it back: the hand-over is forgotten, and the action no
// longer waits for them. Nobody is told: the other knows, they did it.
func (s *Server) returned(v *store.View, user, id string) error {
	it, err := v.Find(id)
	if err != nil {
		return err
	}
	if s.handed(user)[id] == "" {
		return nil
	}
	// The record stays, so that a late line from the other still finds the
	// thread; marked as returned, it no longer counts as given away.
	if err := s.setReturned(user, id, true); err != nil || it.State != core.StWaiting {
		return err
	}
	op := core.Op{Via: core.ViaLink, Type: core.OpTransition, Item: id, BaseRev: it.Rev,
		Changes: []core.FieldChange{{Field: "state", Old: mustJSON(core.StWaiting), New: mustJSON(core.StNext)}}}
	if it.WaitingOn != "" { // nobody to wait for: the action is next again
		op = core.Op{Via: core.ViaLink, Type: core.OpPatch, Item: id, BaseRev: it.Rev,
			Changes: []core.FieldChange{{Field: "waiting_on", Old: mustJSON(it.WaitingOn)}}}
	}
	_, err = v.Apply(it.Space, op)
	return err
}

// linkNotes answers a linked server (actor.link): the notes that wait for
// it, the confirmation that some arrived, or notes it delivers.
//
//	GET  /outbox/notes              → [note]
//	POST /outbox/notes/ack {ids}    → {ok}
//	POST /outbox/notes [note]       → {done: [id]}
func (s *Server) linkNotes(w http.ResponseWriter, r *http.Request, a actor) error {
	if a.link == "" {
		return errScope
	}
	switch {
	case r.Method == "GET":
		return reply(w, s.wire(a.user, a.link))
	case strings.HasSuffix(r.URL.Path, "/ack"):
		var in struct {
			IDs []string `json:"ids"`
		}
		if err := body(r, &in); err != nil {
			return err
		}
		if err := s.dropNotes(a.user, a.link, in.IDs); err != nil {
			return err
		}
		return reply(w, map[string]bool{"ok": true})
	}
	// Read leniently: a newer server may send fields this one does not know.
	var in []linkNote
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20)).Decode(&in); err != nil {
		return fmt.Errorf("%w: notes: %v", core.ErrInvalid, err)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	done := []string{}
	for _, n := range in {
		ok, err := s.applyNote(v, a.user, a.link, n)
		if err != nil {
			return err
		}
		if ok {
			done = append(done, n.ID)
		}
	}
	return reply(w, map[string]any{"done": done})
}

// syncNotes exchanges notes with the server a link connects to. A server
// that knows no notes refuses; then they wait here (noteKeep) and nothing
// else is held up. It returns how many notes moved either way.
func (s *Server) syncNotes(c *linkConn, v *store.View, user, link string) (moved int) {
	// Each tells the other how many next actions the user has (signal.go).
	// A server that does not know this yet refuses, and nothing is shown.
	if data, err := c.do("POST", "/api/v1/outbox/count", "application/json", bytes.NewReader(mustJSON(map[string]int{"next": s.nextCount(user), "inbox": s.inboxCount(user)}))); err == nil {
		var res struct {
			Next  *int `json:"next"`
			Inbox int  `json:"inbox"`
		}
		if json.Unmarshal(data, &res) == nil && res.Next != nil {
			s.linkCount(user, link, *res.Next, res.Inbox)
		}
	}
	if mine := s.wire(user, link); len(mine) > 0 {
		if data, err := c.do("POST", "/api/v1/outbox/notes", "application/json", bytes.NewReader(mustJSON(mine))); err == nil {
			var res struct {
				Done []string `json:"done"`
			}
			if json.Unmarshal(data, &res) == nil && s.dropNotes(user, link, res.Done) == nil {
				moved += len(res.Done)
			}
		}
	}
	data, err := c.get("/api/v1/outbox/notes")
	if err != nil {
		return moved
	}
	var theirs []linkNote
	if json.Unmarshal(data, &theirs) != nil {
		return moved
	}
	var done []string
	for _, n := range theirs {
		if ok, err := s.applyNote(v, user, link, n); err == nil && ok {
			done = append(done, n.ID)
		}
	}
	if len(done) > 0 {
		in := mustJSON(map[string][]string{"ids": done})
		if _, err := c.do("POST", "/api/v1/outbox/notes/ack", "application/json", bytes.NewReader(in)); err == nil {
			moved += len(done)
		}
	}
	return moved
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// waitingSet is whom an op makes its item wait for, if it says so.
func waitingSet(op core.Op) (to string) {
	switch op.Type {
	case core.OpCreate:
		var it core.Item
		if json.Unmarshal(op.Payload, &it) == nil {
			to = it.WaitingOn
		}
	case core.OpPatch:
		for _, c := range op.Changes {
			if c.Field == "waiting_on" {
				json.Unmarshal(c.New, &to)
			}
		}
	}
	return to
}

// giveByAt is what makes "Waiting for: @eric" enough to give an action to
// another user of this server: the "@" says that the account is meant, by
// its ID or its name, and the action is given as by "Delegate…". A name
// without "@" stays a name and sends nobody anything. An "@" that names no
// account is refused, so that nobody believes something was sent.
func (s *Server) giveByAt(v *store.View, user string, logged []core.Op) error {
	for _, op := range logged {
		to := strings.TrimSpace(waitingSet(op))
		if !strings.HasPrefix(to, localMark) || op.Actor != user {
			continue
		}
		it, err := v.Find(op.Item)
		if err != nil || strings.TrimSpace(it.WaitingOn) != to {
			continue
		}
		u := s.colleague(user, to)
		if u == nil {
			return fmt.Errorf("%w: item %s waits for %q now, but no user of this server is called that: nothing was given to anyone", core.ErrNotFound, it.ID, to)
		}
		st, err := v.State(it.Space)
		if err != nil {
			return err
		}
		space := it.Space
		apply := func(ops ...core.Op) error { _, err := v.Apply(space, ops...); return err }
		if err := s.giveTo(user, it, st, apply, u); err != nil {
			return err
		}
	}
	return nil
}

// handToAgents is what makes "Waiting for: <an agent>" enough to give an
// action to that agent: when the user sets an action's waiting-for to the
// name of one of their links that an agent's runner collects from, the
// action is handed over to it, as if they had pressed "Hand over". Upper and
// lower case do not matter. A link to a person's server is never handed to
// this way: writing a colleague's name must not send them anything.
func (s *Server) handToAgents(v *store.View, user string, logged []core.Op) error {
	if err := s.giveByAt(v, user, logged); err != nil {
		return err
	}
	var agents []Link
	for _, l := range s.userLinks(user) {
		if l.Agent {
			agents = append(agents, l)
		}
	}
	if len(agents) == 0 {
		return nil
	}
	handed := false
	for _, op := range logged {
		var to string
		switch op.Type {
		case core.OpCreate:
			var it core.Item
			if json.Unmarshal(op.Payload, &it) == nil {
				to = it.WaitingOn
			}
		case core.OpPatch:
			for _, c := range op.Changes {
				if c.Field == "waiting_on" {
					json.Unmarshal(c.New, &to)
				}
			}
		}
		at := slices.IndexFunc(agents, func(l Link) bool { return to != "" && strings.EqualFold(l.Name, to) })
		if at < 0 || op.Actor != user {
			continue
		}
		it, err := v.Find(op.Item)
		if err != nil || s.handed(user)[it.ID] != "" || !s.canHandOver(user, it) || !strings.EqualFold(it.WaitingOn, to) {
			continue
		}
		if s.linkGate(v, user, agents[at].Name, it) != nil {
			continue // refused before the op where a user asked (agentGuard); never handed over here
		}
		if err := s.recordHandover(user, agents[at].Name, it.ID); err != nil {
			return err
		}
		handed = true
	}
	if handed {
		s.KickLinks()
	}
	return nil
}
