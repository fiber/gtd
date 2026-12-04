package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cockroachdb/pebble/v2"

	"github.com/fiber/gtd/core"
)

// View is the only way to content. It acts as one user and checks that user's
// membership on every call (invariant 4). A space the user is not a member of
// is reported as not found, the same as a space that does not exist.
type View struct {
	s    *Store
	user string
}

// View returns the view of an existing user.
func (s *Store) View(user string) (*View, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.users[user] == nil {
		return nil, fmt.Errorf("%w: user %q", core.ErrNotFound, user)
	}
	return &View{s: s, user: user}, nil
}

// User returns the acting user's ID.
func (v *View) User() string { return v.user }

// space returns a space the user is a member of. Callers hold s.mu.
func (v *View) space(id string) (*space, error) {
	sp := v.s.spaces[id]
	if sp == nil || !sp.rec.HasMember(v.user) {
		return nil, fmt.Errorf("%w: space %q", core.ErrNotFound, id)
	}
	return sp, nil
}

// Spaces returns the spaces the user is a member of, sorted by ID.
func (v *View) Spaces() []*core.Space {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	var out []*core.Space
	for _, sp := range v.s.spaces {
		if sp.rec.HasMember(v.user) {
			out = append(out, sp.rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Item returns one item. The result must not be modified.
func (v *View) Item(spaceID, id string) (*core.Item, error) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	sp, err := v.space(spaceID)
	if err != nil {
		return nil, err
	}
	it := sp.items[id]
	if it == nil {
		return nil, fmt.Errorf("%w: item %s in space %q", core.ErrNotFound, id, spaceID)
	}
	return it, nil
}

// Find returns an item by ID from whichever of the user's spaces holds it.
func (v *View) Find(id string) (*core.Item, error) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	for _, sp := range v.s.spaces {
		if it := sp.items[id]; it != nil && sp.rec.HasMember(v.user) {
			return it, nil
		}
	}
	return nil, fmt.Errorf("%w: item %s", core.ErrNotFound, id)
}

// Blob returns the attachment entry for a blob that an item in one of the
// user's spaces carries. A blob nobody attached, or one attached only in
// spaces the user is not a member of, is not found.
func (v *View) Blob(sha string) (core.Attachment, bool) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	for _, sp := range v.s.spaces {
		if !sp.rec.HasMember(v.user) {
			continue
		}
		for _, it := range sp.items {
			for _, a := range it.Attachments {
				if a.SHA256 == sha {
					return a, true
				}
			}
		}
	}
	return core.Attachment{}, false
}

// State returns a snapshot of a space for the pure functions in core and
// wizard (roll-ups, liveness, warnings, step machines). It must not be modified.
func (v *View) State(spaceID string) (*core.State, error) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	sp, err := v.space(spaceID)
	if err != nil {
		return nil, err
	}
	st := &core.State{Space: sp.rec, Items: maps.Clone(sp.items)}
	if sp.rec.Kind == core.SpacePersonal {
		if u := v.s.users[sp.rec.Members[0]]; u != nil {
			st.PersonalContexts = u.PersonalContexts
		}
		st.Colleagues = colleagues(v.s.users, sp.rec.Members[0])
	}
	return st, nil
}

// Dismiss marks one of the user's notifications as dismissed. Notifications
// are per-user state, not ops.
func (v *View) Dismiss(seq uint64) error {
	var n core.Notification
	if err := getJSON(v.s.db, notifKey(v.user, seq), &n); err != nil {
		return fmt.Errorf("%w: notification %d", core.ErrNotFound, seq)
	}
	n.Dismissed = true
	return v.s.db.Set(notifKey(v.user, seq), mustJSON(n), pebble.Sync)
}

// Items returns the items of a space that match, sorted by ID. A nil match
// returns all. The results must not be modified.
func (v *View) Items(spaceID string, match func(*core.Item) bool) ([]*core.Item, error) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	sp, err := v.space(spaceID)
	if err != nil {
		return nil, err
	}
	var out []*core.Item
	for _, it := range sp.items {
		if match == nil || match(it) {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Match is an item found by Grep. Phrase says that its text has the words
// next to each other, as they were typed.
type Match struct {
	*core.Item
	Phrase bool
}

// Grep returns the items in the user's spaces whose title, body or field values
// contain every word of the query, ignoring case. Sorted by space, then ID.
//
// open says whether the text of confidential notes may be matched: only
// for a reader who has unlocked them. Otherwise such a note is found by its
// title alone, so that searching cannot be used to guess what it says.
func (v *View) Grep(query string, open bool) []Match {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil
	}
	phrase := strings.Join(words, " ")
	has := func(text string) bool {
		for _, w := range words {
			if !strings.Contains(text, w) {
				return false
			}
		}
		return true
	}
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	var out []Match
	for _, sp := range v.s.spaces {
		if !sp.rec.HasMember(v.user) {
			continue
		}
		st := &core.State{Space: sp.rec, Items: sp.items}
		for id, text := range sp.text {
			if !has(text) {
				continue // the title is part of the text: no match there either
			}
			it := sp.items[id]
			if it == nil {
				continue
			}
			if !open && core.Locked(st, it) {
				if text = strings.ToLower(it.Title); !has(text) {
					continue
				}
			}
			out = append(out, Match{it, strings.Contains(text, phrase)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Space != out[j].Space {
			return out[i].Space < out[j].Space
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// CommentCount returns the number of comments on an item, tombstones included.
func (v *View) CommentCount(spaceID, item string) (int, error) {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	sp, err := v.space(spaceID)
	if err != nil {
		return 0, err
	}
	return sp.comments[item], nil
}

// Comments returns the thread of an item, oldest first.
func (v *View) Comments(spaceID, item string) ([]*core.Comment, error) {
	if err := v.check(spaceID); err != nil {
		return nil, err
	}
	return v.s.comments(spaceID, item)
}

// comments reads an item's thread. Unscoped: the callers have checked that
// the reader may see it.
func (s *Store) comments(spaceID, item string) ([]*core.Comment, error) {
	var out []*core.Comment
	err := scan(s.db, commentPrefix(spaceID)+item+"/", func(key string, val []byte) error {
		c := &core.Comment{}
		if err := json.Unmarshal(val, c); err != nil {
			return fmt.Errorf("key %q: %v", key, err)
		}
		out = append(out, c)
		return nil
	})
	return out, err
}

// Ops returns the last n ops of a space, oldest first.
func (v *View) Ops(spaceID string, n int) ([]core.Op, error) {
	if err := v.check(spaceID); err != nil {
		return nil, err
	}
	p := opPrefix(spaceID)
	it, err := v.s.db.NewIter(&pebble.IterOptions{LowerBound: []byte(p), UpperBound: prefixEnd(p)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []core.Op
	for ok := it.Last(); ok && len(out) < n; ok = it.Prev() {
		var op core.Op
		if err := json.Unmarshal(it.Value(), &op); err != nil {
			return nil, fmt.Errorf("key %q: %v", it.Key(), err)
		}
		out = append(out, op)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, it.Error()
}

// OpsSince returns the ops of a space from since on, oldest first. The log
// is read backwards until an op is a day older than since: ops are logged
// in the order they arrive, and one that was made offline carries the time
// it was made.
func (v *View) OpsSince(spaceID string, since time.Time) ([]core.Op, error) {
	if err := v.check(spaceID); err != nil {
		return nil, err
	}
	p := opPrefix(spaceID)
	it, err := v.s.db.NewIter(&pebble.IterOptions{LowerBound: []byte(p), UpperBound: prefixEnd(p)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []core.Op
	for ok := it.Last(); ok; ok = it.Prev() {
		var op core.Op
		if err := json.Unmarshal(it.Value(), &op); err != nil {
			return nil, fmt.Errorf("key %q: %v", it.Key(), err)
		}
		if op.TS.Before(since.Add(-24 * time.Hour)) {
			break
		}
		if !op.TS.Before(since) {
			out = append(out, op)
		}
	}
	slices.Reverse(out)
	return out, it.Error()
}

// Notifications returns the user's "From others" inbox, oldest first.
func (v *View) Notifications() ([]core.Notification, error) {
	var out []core.Notification
	err := scan(v.s.db, notifPrefix(v.user), func(key string, val []byte) error {
		var n core.Notification
		if err := json.Unmarshal(val, &n); err != nil {
			return fmt.Errorf("key %q: %v", key, err)
		}
		out = append(out, n)
		return nil
	})
	return out, err
}

func (v *View) check(spaceID string) error {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	_, err := v.space(spaceID)
	return err
}

// opRef is the value of the opid/ idempotency index.
type opRef struct {
	Space string `json:"space"`
	Seq   uint64 `json:"seq"`
}

// Apply applies ops to one space, in order, as the view's user. All of them,
// their derived ops, the changed items and comments, the notifications, the
// opid index entries and the sequence counter are written in one synced batch:
// either everything is stored or nothing is. An op whose ID was applied before
// is skipped, which makes replay idempotent. It returns the ops as logged.
func (v *View) Apply(spaceID string, ops ...core.Op) ([]core.Op, error) {
	v.s.mu.RLock()
	sp, err := v.space(spaceID)
	v.s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	for _, op := range ops {
		if op.Type == core.OpMove {
			return nil, fmt.Errorf("%w: a move is not an op to submit: it changes two spaces (use the move endpoint)", core.ErrInvalid)
		}
	}
	if err := v.s.heldByOther(v.user, ops); err != nil {
		return nil, err
	}
	return v.s.apply(sp, spaceID, v.user, ops)
}

// apply is the one write path (invariant 3). actor is a member, or the system
// for rule-driven ops such as the tickler.
func (s *Store) apply(sp *space, spaceID, actor string, ops []core.Op) ([]core.Op, error) {
	return s.applyWith(sp, spaceID, actor, ops, nil)
}

// applyWith is apply with derived keys (x/…) that belong to the ops and are
// written in the same batch. extra runs under the space's write lock, after
// the ops were applied, so it sees the staged state.
func (s *Store) applyWith(sp *space, spaceID, actor string, ops []core.Op, extra func(b *pebble.Batch)) ([]core.Op, error) {
	sp.wmu.Lock()
	defer sp.wmu.Unlock()
	b := s.db.NewBatch()
	defer b.Close()
	g := s.stage(sp, spaceID)
	if err := s.stageOps(b, g, actor, ops, map[string]bool{}); err != nil {
		return nil, err
	}
	if extra != nil {
		extra(b)
	}
	if len(g.logged) == 0 && b.Empty() {
		return nil, nil
	}
	if err := s.commit(b, g); err != nil {
		return nil, err
	}
	return g.logged, nil
}

// staged is what a batch will change in one space. Its space's wmu is held.
type staged struct {
	sp       *space
	id       string
	st       *core.State
	seq      uint64
	logged   []core.Op
	comments []*core.Comment
	removed  []*core.Item // items that leave the space (move)
	notes    []core.Notification
}

// stage begins a batch for a space. Under wmu nobody else changes the space,
// so its record and item map can be read without s.mu. Membership is checked
// again by core.Apply.
func (s *Store) stage(sp *space, spaceID string) *staged {
	st := &core.State{Space: sp.rec, Items: sp.items, Pending: map[string]*core.Item{}}
	if sp.rec.Kind == core.SpacePersonal {
		if u := s.User(sp.rec.Members[0]); u != nil {
			st.PersonalContexts = u.PersonalContexts
		}
		s.mu.RLock()
		st.Colleagues = colleagues(s.users, sp.rec.Members[0])
		s.mu.RUnlock()
	}
	return &staged{sp: sp, id: spaceID, st: st, seq: sp.seq}
}

// stageOps applies ops to the staged state and writes their log entries into
// the batch. An op whose ID is in seen or was applied before is skipped.
func (s *Store) stageOps(b *pebble.Batch, g *staged, actor string, ops []core.Op, seen map[string]bool) error {
	for _, op := range ops {
		if op.ID == "" {
			op.ID = s.NewID()
		}
		if seen[op.ID] {
			continue
		}
		seen[op.ID] = true
		if _, closer, err := s.db.Get(opidKey(op.ID)); err == nil {
			closer.Close()
			continue
		} else if !errors.Is(err, pebble.ErrNotFound) {
			return err
		}
		op.Space, op.Actor = g.id, actor
		if op.TS.IsZero() {
			op.TS = s.Now()
		}
		g.st.Comment = nil
		if op.Type == core.OpDeleteComment {
			g.st.Comment = s.targetComment(g.id, op)
		}
		res, err := core.Apply(g.st, op, s.NewID)
		if err != nil {
			return fmt.Errorf("op %s (%s): %w", op.ID, op.Type, err)
		}
		for _, id := range res.Removed {
			g.removed = append(g.removed, g.st.Item(id))
			g.st.Pending[id] = nil // gone for the ops that follow
		}
		for _, it := range res.Items {
			g.st.Pending[it.ID] = it
		}
		for _, o := range res.Ops {
			g.seq++
			o.Seq = g.seq
			b.Set(opKey(g.id, g.seq), mustJSON(o), nil)
			b.Set(opidKey(o.ID), mustJSON(opRef{g.id, g.seq}), nil)
			g.logged = append(g.logged, o)
		}
		g.comments = append(g.comments, res.Comments...)
		g.notes = append(g.notes, res.Notifications...)
	}
	return nil
}

// commit writes the staged state of one or more spaces in one synced batch
// and then updates the in-memory index.
func (s *Store) commit(b *pebble.Batch, groups ...*staged) error {
	n := 0
	for _, g := range groups {
		n += len(g.logged)
		for id, it := range g.st.Pending {
			if it == nil {
				b.Delete(itemKey(g.id, id), nil)
				b.DeleteRange([]byte(commentItemPrefix(g.id, id)), prefixEnd(commentItemPrefix(g.id, id)), nil)
				continue
			}
			b.Set(itemKey(g.id, it.ID), mustJSON(it), nil)
		}
		for _, c := range g.comments {
			b.Set(commentKey(g.id, c.Item, c.ID), mustJSON(c), nil)
		}
		b.Set(seqKey(g.id), []byte(be64(g.seq)), nil)
		s.nmu.Lock()
		for i := range g.notes {
			s.nseq[g.notes[i].User]++
			g.notes[i].Seq = s.nseq[g.notes[i].User]
			b.Set(notifKey(g.notes[i].User, g.notes[i].Seq), mustJSON(g.notes[i]), nil)
		}
		s.nmu.Unlock()
	}
	if err := b.Commit(pebble.Sync); err != nil {
		return fmt.Errorf("commit %d ops to space %q: %w", n, groups[0].id, err)
	}

	s.mu.Lock()
	for _, g := range groups {
		for id, it := range g.st.Pending {
			if it == nil {
				delete(g.sp.items, id)
				delete(g.sp.text, id)
				delete(g.sp.comments, id)
				continue
			}
			g.sp.items[it.ID] = it
			g.sp.text[it.ID] = s.searchText(it)
		}
		for _, c := range g.comments {
			if !c.Deleted {
				g.sp.comments[c.Item]++
			}
		}
		g.sp.seq = g.seq
	}
	var named []map[string]*core.Item
	if s.OnOps != nil {
		for _, g := range groups {
			m := map[string]*core.Item{}
			for _, op := range g.logged {
				if it := g.sp.items[op.Item]; it != nil {
					m[op.Item] = it
				}
			}
			named = append(named, m)
		}
	}
	s.mu.Unlock()
	for i, m := range named {
		if len(groups[i].logged) > 0 {
			s.OnOps(groups[i].id, groups[i].logged, m)
		}
	}
	if s.OnNotes != nil {
		for _, g := range groups {
			if len(g.notes) > 0 {
				s.OnNotes(g.notes)
			}
		}
	}
	if s.OnCommit != nil {
		for _, g := range groups {
			changed := append([]*core.Item(nil), g.removed...)
			for _, it := range g.st.Pending {
				if it != nil {
					changed = append(changed, it)
				}
			}
			if len(changed) > 0 {
				s.OnCommit(g.id, changed)
			}
		}
	}
	return nil
}

// Move takes an item of space from to space to, as the view's user, who must
// be a member of both (COLLAB §1). A project takes everything in it along;
// every moved item takes its comments. What stays behind stops waiting for
// what leaves. The ops then are applied to the target space right after, in
// the same batch: either everything arrives and they all apply, or nothing
// happens. It returns the ops logged in the target space.
func (v *View) Move(from, to, item string, then ...core.Op) ([]core.Op, error) {
	v.s.mu.RLock()
	src, err := v.space(from)
	var dst *space
	if err == nil {
		dst, err = v.space(to)
	}
	v.s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if from == to {
		return nil, fmt.Errorf("%w: item %s is already in space %q", core.ErrInvalid, item, to)
	}
	if err := v.s.heldByOther(v.user, []core.Op{{Type: core.OpMove, Item: item}}); err != nil {
		return nil, err
	}
	// Two spaces are locked in the order of their IDs.
	first, second := src, dst
	if to < from {
		first, second = dst, src
	}
	first.wmu.Lock()
	defer first.wmu.Unlock()
	second.wmu.Lock()
	defer second.wmu.Unlock()

	b := v.s.db.NewBatch()
	defer b.Close()
	out, in := v.s.stage(src, from), v.s.stage(dst, to)
	set, err := core.MoveSet(out.st, item)
	if err != nil {
		return nil, err
	}
	moving := map[string]bool{}
	for _, it := range set {
		moving[it.ID] = true
	}
	seen := map[string]bool{}
	ts := v.s.Now()

	// What stays behind and was blocked by something that leaves is no longer
	// blocked by it. The dependency rule then does what it always does. The
	// same goes for an action that also counted for a project that leaves,
	// and for a project that built on one.
	leaves := func(id string) bool { return moving[id] }
	var staying []*core.Item
	out.st.Each(func(x *core.Item) {
		if !moving[x.ID] && (slices.ContainsFunc(x.BlockedBy, leaves) || slices.ContainsFunc(x.AlsoFor, leaves) || slices.ContainsFunc(x.BuildsOn, leaves)) {
			staying = append(staying, x)
		}
	})
	sort.Slice(staying, func(i, j int) bool { return staying[i].ID < staying[j].ID })
	for _, x := range staying {
		var changes []core.FieldChange
		for _, f := range []struct {
			name string
			ids  []string
		}{{"blocked_by", x.BlockedBy}, {"also_for", x.AlsoFor}, {"builds_on", x.BuildsOn}} {
			if !slices.ContainsFunc(f.ids, leaves) {
				continue
			}
			c := core.FieldChange{Field: f.name, Old: mustJSON(f.ids)}
			if left := slices.DeleteFunc(slices.Clone(f.ids), leaves); len(left) > 0 {
				c.New = mustJSON(left)
			}
			changes = append(changes, c)
		}
		op := core.Op{Via: "web", Type: core.OpPatch, Item: x.ID, BaseRev: x.Rev, TS: ts, Changes: changes}
		if err := v.s.stageOps(b, out, v.user, []core.Op{op}, seen); err != nil {
			return nil, err
		}
	}
	var arrive []core.Op
	for _, it := range set {
		var comments []*core.Comment
		if err := scan(v.s.db, commentItemPrefix(from, it.ID), func(_ string, val []byte) error {
			c := &core.Comment{}
			if err := json.Unmarshal(val, c); err != nil {
				return err
			}
			comments = append(comments, c)
			return nil
		}); err != nil {
			return nil, err
		}
		there := core.Relocate(it, in.st, func(id string) bool { return moving[id] })
		arrive = append(arrive, core.Op{Via: "web", Type: core.OpMove, Item: it.ID, TS: ts,
			Payload: mustJSON(core.Move{From: from, Item: there, Comments: comments})})
		leave := core.Op{Via: "web", Type: core.OpMove, Item: it.ID, TS: ts, Payload: mustJSON(core.Move{To: to})}
		if err := v.s.stageOps(b, out, v.user, []core.Op{leave}, seen); err != nil {
			return nil, err
		}
	}
	if err := v.s.stageOps(b, in, v.user, append(arrive, then...), seen); err != nil {
		return nil, err
	}
	if err := v.s.commit(b, out, in); err != nil {
		return nil, err
	}
	return in.logged, nil
}

// Dissolved says what dissolving a shared space moves, or would move.
type Dissolved struct {
	Space   string         `json:"space"`
	Into    string         `json:"into"`
	Items   map[string]int `json:"items"`             // by kind
	Others  map[string]int `json:"others,omitempty"`  // open actions that were someone else's, by owner: they wait for that person now
	Area    string         `json:"area,omitempty"`    // the area made for what the space held
	Members []string       `json:"members,omitempty"` // who was a member
	DryRun  bool           `json:"dry_run,omitempty"`
}

// Dissolve moves everything in a shared space into the personal space of
// one of its members, in one batch, and then takes the members out of the
// shared space: nobody is in it any more, and its log stays as the record
// of what happened there. Unlike Move, areas come along and every item keeps
// its place: project, parent, area, what it waits for. An area named after
// the space is made in the target; the space's top areas go under it, and
// what had no area and no project goes into it. Actions become the
// member's own; an open one that was someone else's waits for that person.
// With dry, nothing is changed and the report says what would move.
func (s *Store) Dissolve(from, user string, dry bool) (Dissolved, error) {
	rep := Dissolved{Space: from, Into: user, Items: map[string]int{}, Others: map[string]int{}, DryRun: dry}
	s.mu.RLock()
	src, dst := s.spaces[from], s.spaces[user]
	s.mu.RUnlock()
	switch {
	case src == nil:
		return rep, fmt.Errorf("%w: space %q", core.ErrNotFound, from)
	case src.rec.Kind != core.SpaceShared:
		return rep, fmt.Errorf("%w: space %q is a personal space: only a shared space is dissolved", core.ErrInvalid, from)
	case dst == nil || dst.rec.Kind != core.SpacePersonal:
		return rep, fmt.Errorf("%w: user %q has no personal space", core.ErrNotFound, user)
	case !src.rec.HasMember(user):
		return rep, fmt.Errorf("%w: user %q is not a member of space %q", core.ErrInvalid, user, from)
	}
	rep.Members = slices.Clone(src.rec.Members)
	name := func(id string) string {
		if u := s.User(id); u != nil && u.Name != "" {
			return u.Name
		}
		return id
	}
	if !dry {
		// What the target must know for the items to stay as they are: the
		// space's templates, the people it names and its other members
		// (their agendas), and its own places.
		var others []string
		for _, m := range src.rec.Members {
			if m != user {
				others = append(others, name(m))
			}
		}
		if err := s.know(user, others, src.rec.Contexts); err != nil {
			return rep, err
		}
		if err := s.UpdateSpace(user, func(r *core.Space) error {
			for _, t := range src.rec.Templates {
				if !slices.ContainsFunc(r.Templates, func(x core.Template) bool { return x.Key == t.Key }) {
					r.Templates = append(slices.Clone(r.Templates), t)
				}
			}
			for _, p := range src.rec.People {
				if !slices.Contains(r.People, p) {
					r.People = append(slices.Clone(r.People), p)
				}
			}
			// Protected terms keep protecting: they hold in the whole
			// personal space from now on, at the stricter of the two tiers.
			for _, term := range src.rec.Terms {
				if !slices.Contains(r.Terms, term) {
					r.Terms = append(slices.Clone(r.Terms), term)
				}
			}
			if len(src.rec.Terms) > 0 && (len(r.Terms) == len(src.rec.Terms) || core.Stricter(src.rec.TermTier(), r.TermTier())) {
				r.TermsTier = src.rec.TermTier()
			}
			return nil
		}); err != nil {
			return rep, err
		}
	}
	if err := s.dissolve(src, dst, from, user, dry, name, &rep); err != nil || dry {
		return rep, err
	}
	return rep, s.UpdateSpace(from, func(r *core.Space) error {
		r.Members = []string{}
		return nil
	})
}

// know makes a personal space accept agendas with these people and these
// places of its user's: what a dissolved space's actions were filed under.
func (s *Store) know(user string, people, places []string) error {
	if err := s.UpdateSpace(user, func(r *core.Space) error {
		for _, p := range people {
			if p != "" && !slices.Contains(r.People, p) {
				r.People = append(slices.Clone(r.People), p)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return s.UpdateUser(user, func(u *core.User) error {
		for _, c := range places {
			if c != "" && !slices.Contains(u.PersonalContexts, c) {
				u.PersonalContexts = append(slices.Clone(u.PersonalContexts), c)
			}
		}
		return nil
	})
}

// Repaired says what RepairDissolved put back, or would.
type Repaired struct {
	Space  string   `json:"space"`
	Into   string   `json:"into,omitempty"`
	Items  int      `json:"items"`            // actions that get their place or agenda back
	People []string `json:"people,omitempty"` // names added so that their agendas exist
	Places []string `json:"places,omitempty"` // places added to the user's own
	DryRun bool     `json:"dry_run,omitempty"`
}

// RepairDissolved gives the actions of a dissolved space the context they
// had there, where the dissolve dropped it: until 2026-11-30 it kept only
// contexts the personal space already knew, so an agenda with another member
// ("agenda:eric") and the space's own places were lost. The space's log
// still says what each action had when it left. An action that has a
// context again is left alone.
func (s *Store) RepairDissolved(from string, dry bool) (Repaired, error) {
	rep := Repaired{Space: from, DryRun: dry}
	s.mu.RLock()
	src := s.spaces[from]
	s.mu.RUnlock()
	if src == nil {
		return rep, fmt.Errorf("%w: space %q", core.ErrNotFound, from)
	}
	// Replay the space's log; just before an item leaves in a dissolve,
	// note the context it had.
	items, comments := map[string]*core.Item{}, map[string]*core.Comment{}
	had := map[string]string{}
	err := scan(s.db, opPrefix(from), func(_ string, val []byte) error {
		var op core.Op
		if err := json.Unmarshal(val, &op); err != nil {
			return err
		}
		if op.Type == core.OpMove {
			var m core.Move
			if json.Unmarshal(op.Payload, &m) == nil && m.Whole && m.To != "" {
				rep.Into = m.To
				if it := items[op.Item]; it != nil && it.Kind == core.KindAction && it.Context != "" {
					had[op.Item] = it.Context
				}
			}
		}
		return core.Replay(items, comments, op)
	})
	if err != nil {
		return rep, err
	}
	if rep.Into == "" {
		return rep, fmt.Errorf("%w: space %q was not dissolved", core.ErrInvalid, from)
	}
	v, err := s.View(rep.Into)
	if err != nil {
		return rep, err
	}
	st, err := v.State(rep.Into)
	if err != nil {
		return rep, err
	}
	name := func(id string) string {
		if u := s.User(id); u != nil && u.Name != "" {
			return u.Name
		}
		return id
	}
	var ops []core.Op
	ids := slices.Sorted(maps.Keys(had))
	for _, id := range ids {
		cur := st.Item(id)
		if cur == nil || cur.Kind != core.KindAction || cur.Context != "" {
			continue
		}
		context := had[id]
		if who, ok := strings.CutPrefix(context, "agenda:"); ok {
			if u := s.User(who); u != nil && u.ID != rep.Into {
				who = name(who)
			}
			context = "agenda:" + who
			if !slices.Contains(st.Space.People, who) && !slices.Contains(rep.People, who) {
				rep.People = append(rep.People, who)
			}
		} else if !slices.Contains(core.Contexts(st, rep.Into), context) && !slices.Contains(rep.Places, context) {
			rep.Places = append(rep.Places, context)
		}
		rep.Items++
		ops = append(ops, core.Op{Via: "cli", Type: core.OpPatch, Item: id, BaseRev: cur.Rev,
			Changes: []core.FieldChange{{Field: "context", New: mustJSON(context)}}})
	}
	if dry || len(ops) == 0 {
		return rep, nil
	}
	if err := s.know(rep.Into, rep.People, rep.Places); err != nil {
		return rep, err
	}
	_, err = v.Apply(rep.Into, ops...)
	return rep, err
}

// dissolve is the batch of Dissolve, under the write locks of both spaces.
func (s *Store) dissolve(src, dst *space, from, user string, dry bool, name func(string) string, rep *Dissolved) error {
	first, second := src, dst
	if user < from {
		first, second = dst, src
	}
	first.wmu.Lock()
	defer first.wmu.Unlock()
	second.wmu.Lock()
	defer second.wmu.Unlock()

	b := s.db.NewBatch()
	defer b.Close()
	out, in := s.stage(src, from), s.stage(dst, user)
	set := core.WholeSet(out.st)
	seen := map[string]bool{}
	ts := s.Now()
	var arrive, leave, then []core.Op
	area := s.NewID()
	rep.Area = area
	// The area carries the space's AI setting where that was the stricter
	// one, so that what was kept from a model stays kept (core.Effective).
	holder := core.Item{ID: area, Kind: core.KindArea, State: core.StActive, Title: src.rec.Name}
	if was, now := core.SpaceTier(src.rec), core.SpaceTier(dst.rec); core.Stricter(was, now) {
		holder.Restrict = was
	}
	then = append(then, core.Op{Via: "cli", Type: core.OpCreate, Item: area, TS: ts, Payload: mustJSON(holder)})
	for _, it := range set {
		rep.Items[it.Kind]++
		if it.Kind == core.KindAction && it.Owner != "" && it.Owner != user && it.State != core.StDone && it.State != core.StDropped && it.State != core.StTrashed {
			rep.Others[it.Owner]++
		}
		if dry {
			continue
		}
		var comments []*core.Comment
		if err := scan(s.db, commentItemPrefix(from, it.ID), func(_ string, val []byte) error {
			c := &core.Comment{}
			if err := json.Unmarshal(val, c); err != nil {
				return err
			}
			comments = append(comments, c)
			return nil
		}); err != nil {
			return err
		}
		there := core.RelocateWhole(it, in.st, name)
		arrive = append(arrive, core.Op{Via: "cli", Type: core.OpMove, Item: it.ID, TS: ts,
			Payload: mustJSON(core.Move{From: from, Item: there, Comments: comments, Whole: true})})
		leave = append(leave, core.Op{Via: "cli", Type: core.OpMove, Item: it.ID, TS: ts, Payload: mustJSON(core.Move{To: user, Whole: true})})
		// Under the area that stands for the space: its top areas, and what
		// belonged to the space as such.
		field := ""
		switch {
		case it.State == core.StTrashed || it.Kind == core.KindCapture:
		case it.Kind == core.KindArea && it.Parent == "":
			field = "parent"
		case it.Kind == core.KindProject && it.Parent == "" && it.Area == "",
			(it.Kind == core.KindAction || it.Kind == core.KindNote) && it.Project == "" && it.Area == "":
			field = "area"
		}
		if field != "" {
			then = append(then, core.Op{Via: "cli", Type: core.OpPatch, Item: it.ID, TS: ts,
				Changes: []core.FieldChange{{Field: field, New: mustJSON(area)}}})
		}
	}
	if len(rep.Others) == 0 {
		rep.Others = nil
	}
	if dry {
		rep.Area = ""
		return nil
	}
	if err := s.stageOps(b, out, user, leave, seen); err != nil {
		return err
	}
	if err := s.stageOps(b, in, user, append(arrive, then...), seen); err != nil {
		return err
	}
	return s.commit(b, out, in)
}

// targetComment loads the comment a delete_comment op refers to, or nil.
func (s *Store) targetComment(spaceID string, op core.Op) *core.Comment {
	var p struct{ Comment string }
	if json.Unmarshal(op.Payload, &p) != nil || p.Comment == "" {
		return nil
	}
	c := &core.Comment{}
	if getJSON(s.db, commentKey(spaceID, op.Item, p.Comment), c) != nil {
		return nil
	}
	return c
}

// Capture creates a capture in the user's personal inbox (SPEC §4). The first
// line becomes the title. The full text is kept in `original`, and in `body`
// when there is more than one line.
//
// A capture without text (a photo) gets fallbackTitle, or the name of its
// first attachment.
func (v *View) Capture(text, fallbackTitle string, src core.Source, atts []core.Attachment) (*core.Item, error) {
	return v.CaptureOnce("", text, fallbackTitle, src, atts)
}

// CaptureOnce is Capture with an op ID chosen by the sender. A capture sent
// again with the same op ID is not created again: the answer is then nil.
func (v *View) CaptureOnce(opID, text, fallbackTitle string, src core.Source, atts []core.Attachment) (*core.Item, error) {
	return v.captureFor(opID, text, fallbackTitle, src, atts, "")
}

// CaptureNeed is Capture for a task an agent's work waits for: the capture
// names that work's item (core.Item.NeededFor).
func (v *View) CaptureNeed(text string, src core.Source, neededFor string) (*core.Item, error) {
	return v.captureFor("", text, "", src, nil, neededFor)
}

func (v *View) captureFor(opID, text, fallbackTitle string, src core.Source, atts []core.Attachment, neededFor string) (*core.Item, error) {
	text = strings.TrimSpace(text)
	title, _, multi := strings.Cut(text, "\n")
	if title = strings.TrimSpace(title); title == "" {
		title = fallbackTitle
	}
	if title == "" && len(atts) > 0 {
		title = atts[0].Name
	}
	it := core.Item{ID: v.s.NewID(), Kind: core.KindCapture, State: core.StInbox, Title: title,
		Original: text, Source: src, Attachments: atts, NeededFor: neededFor}
	if multi {
		// A headline, an empty line and a text (what "Title + text" on the
		// capture page, a mail or a hand-over sends): the text is the notes,
		// without the headline again. Lines that simply follow one another
		// stay whole, since their first line is not a title of its own.
		// Original keeps everything either way.
		it.Body = text
		if head, rest, ok := strings.Cut(text, "\n\n"); ok && !strings.Contains(head, "\n") && strings.TrimSpace(rest) != "" {
			it.Body = strings.TrimSpace(rest)
		}
	}
	it.Source.By = v.user
	it.AIGenerated = src.Via == core.ViaMCP // written by an assistant or agent (COLLAB §7)
	via := src.Via
	if via == "" {
		via = "web"
	}
	logged, err := v.Apply(v.user, core.Op{ID: opID, Via: via, Type: core.OpCreate, Payload: mustJSON(it)})
	if err != nil {
		return nil, err
	}
	if len(logged) == 0 {
		return nil, nil // this op ID was applied before
	}
	return v.Item(v.user, it.ID)
}

// colleagues are the other people with an account, as they are called: each
// has an agenda in a user's own space (core.State.Colleagues). Service users
// and deactivated ones are left out, and so is a name that could not be a
// person's (core.CleanPeople). The caller holds s.mu.
func colleagues(users map[string]*core.User, me string) []string {
	var out []string
	for id, u := range users {
		if id == me || u.Service || u.Disabled {
			continue
		}
		name := u.Name
		if name == "" {
			name = id
		}
		if clean, err := core.CleanPeople(&core.Space{}, []string{name}); err == nil && len(clean) == 1 && clean[0] == name {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
