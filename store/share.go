package store

import (
	"fmt"
	"sort"

	"github.com/cockroachdb/pebble/v2"

	"github.com/fiber/gtd/core"
)

// What a user sees of items that were shared with them (core.CanView)
// without being a member of their space. These are the only paths that
// cross the membership check, and each asks core.CanView for the one item:
// nothing else of the space is reachable through them.

// viewable finds an item the user may view, with its space. The caller
// holds s.mu.
func (v *View) viewable(id string) (*space, *core.Item) {
	for _, sp := range v.s.spaces {
		if it := sp.items[id]; it != nil && core.CanView(&core.State{Space: sp.rec, Items: sp.items}, it, v.user) {
			return sp, it
		}
	}
	return nil, nil
}

// Shared returns an item that was shared with the user. It must not be modified.
func (v *View) Shared(id string) (*core.Item, error) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	if _, it := v.viewable(id); it != nil {
		return it, nil
	}
	return nil, fmt.Errorf("%w: item %s", core.ErrNotFound, id)
}

// SharedItems lists what was shared with the user from spaces they are not
// a member of, the last changed first.
func (v *View) SharedItems() []*core.Item {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	var out []*core.Item
	for _, sp := range v.s.spaces {
		if sp.rec.HasMember(v.user) {
			continue
		}
		st := &core.State{Space: sp.rec, Items: sp.items}
		for _, it := range sp.items {
			if core.CanView(st, it, v.user) {
				out = append(out, it)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.After(out[j].Updated)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// SharedComments returns the thread of an item that was shared with the user.
func (v *View) SharedComments(id string) ([]*core.Comment, error) {
	it, err := v.Shared(id)
	if err != nil {
		return nil, err
	}
	return v.s.comments(it.Space, it.ID)
}

// CommentShared writes one entry into the thread of an item that was shared
// with the user: the one thing a viewer can write. The op is applied like
// every op (invariant 3); core.Apply checks again that they may.
func (v *View) CommentShared(op core.Op) ([]core.Op, error) {
	if op.Type != core.OpComment {
		return nil, fmt.Errorf("%w: an item shared with you takes thread entries only, not %q", core.ErrInvalid, op.Type)
	}
	v.s.mu.RLock()
	sp, it := v.viewable(op.Item)
	v.s.mu.RUnlock()
	if it == nil {
		return nil, fmt.Errorf("%w: item %s", core.ErrNotFound, op.Item)
	}
	return v.s.apply(sp, it.Space, v.user, []core.Op{op})
}

// SharedBlob returns the attachment entry for a file that an item shared
// with the user carries.
func (v *View) SharedBlob(sha string) (core.Attachment, bool) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	for _, sp := range v.s.spaces {
		st := &core.State{Space: sp.rec, Items: sp.items}
		for _, it := range sp.items {
			if !core.CanView(st, it, v.user) {
				continue
			}
			for _, a := range it.Attachments {
				if a.SHA256 == sha {
					return a, true
				}
			}
		}
	}
	return core.Attachment{}, false
}

// Holder is whose item it is for the people it is shared with
// (core.Holder). Unscoped: it names a user, nothing of the space.
func (s *Store) Holder(it *core.Item) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sp := s.spaces[it.Space]; sp != nil {
		return core.Holder(sp.rec, it)
	}
	return ""
}

// EachOp calls f for every op of a space with a sequence number above
// after, oldest first, with the op as stored. For readers that follow the
// log and keep what they have read.
func (v *View) EachOp(spaceID string, after uint64, f func(seq uint64, raw []byte) error) error {
	if err := v.check(spaceID); err != nil {
		return err
	}
	it, err := v.s.db.NewIter(&pebble.IterOptions{LowerBound: opKey(spaceID, after+1), UpperBound: prefixEnd(opPrefix(spaceID))})
	if err != nil {
		return err
	}
	defer it.Close()
	seq := after
	for ok := it.First(); ok; ok = it.Next() {
		seq++
		if err := f(seq, it.Value()); err != nil {
			return err
		}
	}
	return it.Error()
}
