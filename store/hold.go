package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/fiber/gtd/core"
)

// Editing a document others can edit too. There is no shared editing: who
// opens a note of a shared space to edit it holds it until they are done,
// and nobody else can change it meanwhile (DECISIONS 2026-12-03).
//
// A hold is not an op and is not stored: it is the state of an open editor.
// The editor renews it while it is open; one that is not renewed for
// HoldFor (a closed lid, a lost connection, a browser that died) is over,
// and a restart of the server ends them all. A browser that is closed in
// the ordinary way gives its hold back as it goes. Comments are not held back.

// HoldFor is how long a hold lasts without being renewed.
const HoldFor = time.Minute

// ErrHeld is the answer to changing what somebody else edits.
var ErrHeld = errors.New("held")

type hold struct {
	user  string
	since time.Time
	until time.Time
}

// Hold takes the item for the view's user to edit, or renews their hold.
// It returns who holds it now and since when: the user, or somebody else
// who was first. What only one person can change needs no hold and gets
// none ("" is returned).
func (v *View) Hold(id string) (by string, since time.Time, err error) {
	it, err := v.Find(id)
	if err != nil {
		return "", time.Time{}, err
	}
	v.s.mu.RLock()
	sp := v.s.spaces[it.Space]
	alone := sp == nil || len(sp.rec.Members) < 2
	v.s.mu.RUnlock()
	if alone {
		return "", time.Time{}, nil
	}
	now := v.s.Now()
	v.s.holdMu.Lock()
	defer v.s.holdMu.Unlock()
	h, ok := v.s.holds[id]
	if ok && h.until.After(now) && h.user != v.user {
		return h.user, h.since, nil
	}
	if !ok || h.user != v.user || !h.until.After(now) {
		h = hold{user: v.user, since: now}
	}
	h.until = now.Add(HoldFor)
	if v.s.holds == nil {
		v.s.holds = map[string]hold{}
	}
	v.s.holds[id] = h
	return h.user, h.since, nil
}

// Release ends the user's hold of the item, if they have one.
func (v *View) Release(id string) {
	v.s.holdMu.Lock()
	defer v.s.holdMu.Unlock()
	if h, ok := v.s.holds[id]; ok && h.user == v.user {
		delete(v.s.holds, id)
	}
}

// HeldBy returns who edits the item right now and since when, or "".
func (s *Store) HeldBy(id string) (string, time.Time) {
	s.holdMu.Lock()
	defer s.holdMu.Unlock()
	h, ok := s.holds[id]
	if !ok {
		return "", time.Time{}
	}
	if !h.until.After(s.Now()) {
		delete(s.holds, id)
		return "", time.Time{}
	}
	return h.user, h.since
}

// heldByOther refuses ops that change an item somebody else edits.
func (s *Store) heldByOther(user string, ops []core.Op) error {
	for _, op := range ops {
		if op.Type == core.OpComment || op.Type == core.OpDeleteComment || op.Type == core.OpCreate || op.Item == "" {
			continue
		}
		if by, _ := s.HeldBy(op.Item); by != "" && by != user {
			return fmt.Errorf("%w: item %s is being edited by %s", ErrHeld, op.Item, by)
		}
	}
	return nil
}
