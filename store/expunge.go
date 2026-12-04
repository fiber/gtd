package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"sort"
	"time"

	"github.com/cockroachdb/pebble/v2"

	"github.com/fiber/gtd/core"
)

// Expunge empties the trash of every space (core.Expunge): what has lain
// there for core.TrashDays is removed for good. The item and its thread go
// by an op of the system. In the same batch every earlier op about the item
// is replaced in the log by a line that keeps only that it happened, so the
// log still explains the state and an export holds nothing of what was
// removed. Then the item's history in spaces it once left is replaced the
// same way, and its files are deleted where nothing else carries them.
// It returns how many items and how many files went.
//
// Snapshots and exports made before keep what they hold: they are copies
// the operator made, and go with the copies.
func (s *Store) Expunge(now time.Time) (items, files int, err error) {
	s.mu.RLock()
	spaces := maps.Clone(s.spaces)
	s.mu.RUnlock()
	ids := make([]string, 0, len(spaces))
	for id := range spaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	gone := map[string]bool{}  // items removed in this run
	loose := map[string]bool{} // files they or their threads carried
	for _, id := range ids {
		sp := spaces[id]
		s.mu.RLock()
		st := &core.State{Space: sp.rec, Items: maps.Clone(sp.items)}
		s.mu.RUnlock()
		ops := core.Expunge(st, now)
		if len(ops) == 0 {
			continue
		}
		going := map[string]bool{}
		for _, op := range ops {
			going[op.Item] = true
			for _, a := range st.Item(op.Item).Attachments {
				loose[a.SHA256] = true
			}
			err := scan(s.db, commentItemPrefix(id, op.Item), func(key string, v []byte) error {
				var c core.Comment
				if err := json.Unmarshal(v, &c); err != nil {
					return fmt.Errorf("key %q: %v", key, err)
				}
				for _, a := range c.Attachments {
					loose[a.SHA256] = true
				}
				return nil
			})
			if err != nil {
				return items, files, err
			}
		}
		var failed error
		logged, err := s.applyWith(sp, id, core.System, ops, func(b *pebble.Batch) {
			failed = s.redact(b, id, going)
			for item := range going {
				b.Delete(vecKey(id, item), nil)
			}
		})
		if err == nil {
			err = failed
		}
		if err != nil {
			return items, files, fmt.Errorf("emptying the trash of space %q: %w", id, err)
		}
		for _, op := range logged {
			gone[op.Item] = true
		}
		items += len(logged)
	}
	// What a removed item did in a space it later left is still in that
	// space's log: the same lines replace it there.
	for _, id := range ids {
		if len(gone) == 0 {
			break
		}
		sp := spaces[id]
		sp.wmu.Lock()
		b := s.db.NewBatch()
		err := s.redact(b, id, gone)
		if err == nil && !b.Empty() {
			err = b.Commit(pebble.Sync)
		}
		b.Close()
		sp.wmu.Unlock()
		if err != nil {
			return items, files, fmt.Errorf("the history of removed items in space %q: %w", id, err)
		}
	}

	// The files: one goes when no item, no thread and no snapshot that is
	// kept carries it any more. A snapshot would not restore without its
	// files, so what only a snapshot holds waits (keyLoose) until that
	// snapshot is pruned, and is looked at again on every run.
	var waiting []string
	if err := getJSON(s.db, []byte(keyLoose), &waiting); err != nil && !errors.Is(err, pebble.ErrNotFound) {
		return items, files, err
	}
	for _, sha := range waiting {
		loose[sha] = true
	}
	if len(loose) == 0 {
		return items, files, nil
	}
	s.mu.RLock()
	for _, sp := range s.spaces {
		for _, it := range sp.items {
			for _, a := range it.Attachments {
				delete(loose, a.SHA256)
			}
		}
	}
	s.mu.RUnlock()
	for _, id := range ids {
		if len(loose) == 0 {
			break
		}
		err := scan(s.db, commentPrefix(id), func(key string, v []byte) error {
			var c core.Comment
			if err := json.Unmarshal(v, &c); err != nil {
				return fmt.Errorf("key %q: %v", key, err)
			}
			for _, a := range c.Attachments {
				delete(loose, a.SHA256)
			}
			return nil
		})
		if err != nil {
			return items, files, err
		}
	}
	held := map[string]bool{}
	snaps, err := ListSnapshots(s.dir)
	if err != nil {
		return items, files, err
	}
	for _, m := range snaps {
		for _, b := range m.Blobs {
			held[b.SHA256] = true
		}
	}
	waiting = waiting[:0]
	for sha := range loose {
		if !core.ValidSHA256(sha) {
			continue
		}
		if held[sha] {
			waiting = append(waiting, sha)
			continue
		}
		if err := os.Remove(blobPath(s.dir, sha)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return items, files, fmt.Errorf("file %s of a removed item: %w", sha, err)
		} else if err == nil {
			files++
		}
		s.db.Delete(pdfKey(sha), pebble.NoSync)
	}
	sort.Strings(waiting)
	if len(waiting) == 0 {
		return items, files, s.db.Delete([]byte(keyLoose), pebble.Sync)
	}
	return items, files, s.db.Set([]byte(keyLoose), mustJSON(waiting), pebble.Sync)
}

// keyLoose lists the files of removed items that a kept snapshot still
// holds. Derived data: not exported.
const keyLoose = "x/loose"

// ItemAnywhere returns an item whatever space it is in, or nil when no
// space holds it. Unscoped: it tells callers only whether an id still
// exists, never what a user may see.
func (s *Store) ItemAnywhere(id string) *core.Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sp := range s.spaces {
		if it := sp.items[id]; it != nil {
			return it
		}
	}
	return nil
}

// redact puts into b, for every op of a space's log about one of the items,
// the line that replaces it (core.Redacted). The caller holds the space's
// write lock.
func (s *Store) redact(b *pebble.Batch, space string, items map[string]bool) error {
	return scan(s.db, opPrefix(space), func(key string, v []byte) error {
		var op core.Op
		if err := json.Unmarshal(v, &op); err != nil {
			return fmt.Errorf("key %q: %v", key, err)
		}
		if op.Type == core.OpExpunge || !items[op.Item] {
			return nil
		}
		return b.Set([]byte(key), mustJSON(core.Redacted(op)), nil)
	})
}
