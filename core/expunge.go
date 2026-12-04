package core

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// The trash is emptied (DECISIONS 2026-12-04, the owner's exception to
// "nothing is ever lost"): what has lain in the trash untouched for
// TrashDays is removed for good, with its thread and, by the store, its
// history and its files.
const TrashDays = 30

// ExpungeAt is when a trashed item will be removed: TrashDays after it was
// last changed. Zero for anything not in the trash.
func ExpungeAt(it *Item) time.Time {
	if it == nil || it.State != StTrashed {
		return time.Time{}
	}
	return it.Updated.AddDate(0, 0, TrashDays)
}

// Expunge returns the ops that empty a space's trash at now: one for every
// trashed item whose time has come and that nothing which stays refers to.
// A trashed project that still holds an action which is not going too stays
// until that action is gone or let go: nothing is left pointing at nothing.
func Expunge(st *State, now time.Time) []Op {
	going := map[string]bool{}
	st.Each(func(it *Item) {
		if at := ExpungeAt(it); !at.IsZero() && !at.After(now) {
			going[it.ID] = true
		}
	})
	for changed := true; changed && len(going) > 0; {
		changed = false
		st.Each(func(it *Item) {
			if going[it.ID] {
				return
			}
			for _, ref := range refsOf(it) {
				if going[ref] {
					delete(going, ref)
					changed = true
				}
			}
		})
	}
	ids := make([]string, 0, len(going))
	for id := range going {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	ops := make([]Op, 0, len(ids))
	for _, id := range ids {
		ops = append(ops, Op{V: Version, Via: System, Type: OpExpunge, Item: id, BaseRev: st.Item(id).Rev, TS: now})
	}
	return ops
}

// refsOf lists the items an item needs to be there: its place and what it
// waits for or counts towards. Where it was derived from is history and
// keeps nothing alive.
func refsOf(it *Item) []string {
	refs := []string{it.Area, it.Project, it.Parent}
	refs = append(refs, it.MoreAreas...)
	refs = append(refs, it.AlsoFor...)
	refs = append(refs, it.BuildsOn...)
	refs = append(refs, it.BlockedBy...)
	return slices.DeleteFunc(refs, func(id string) bool { return id == "" })
}

// applyExpunge removes one trashed item. Only the system does this, and
// only to what is in the trash.
func applyExpunge(ws *State, op Op, res *Result) (*Result, error) {
	it := ws.Item(op.Item)
	if it == nil {
		return nil, fmt.Errorf("%w: item %s", ErrNotFound, op.Item)
	}
	if op.Actor != System || len(op.Payload) > 0 || len(op.Changes) > 0 {
		return nil, fmt.Errorf("%w: only the system empties the trash (item %s, actor %q)", ErrInvalid, it.ID, op.Actor)
	}
	if it.State != StTrashed {
		return nil, fmt.Errorf("%w: item %s is %s, not in the trash", ErrInvalid, it.ID, it.State)
	}
	if op.BaseRev != 0 && op.BaseRev != it.Rev {
		return nil, fmt.Errorf("%w: item %s is at rev %d, the removal is based on rev %d", ErrConflict, it.ID, it.Rev, op.BaseRev)
	}
	res.Ops, res.Removed = []Op{op}, []string{it.ID}
	return res, nil
}

// Redacted is what stays in the log of an op about an item that was
// removed: that something happened to it, when and by whom. Replayed, it
// leaves nothing, like the removal itself.
func Redacted(op Op) Op {
	return Op{V: op.V, ID: op.ID, Space: op.Space, Seq: op.Seq, TS: op.TS, Actor: op.Actor, Via: op.Via, Type: OpExpunge, Item: op.Item}
}
