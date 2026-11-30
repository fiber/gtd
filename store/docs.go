package store

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"time"

	"github.com/fiber/gtd/core"
)

// Documents that live elsewhere (IMPORT.md §8, core/tracked.go). This is the
// write side of `gtd docs sync`: the machine that has the files reads them
// and says what is new, changed, renamed and gone; here that becomes ops,
// `via: docs`, by the syncing user.
//
// Which note a file is, is written on the note itself (its tracked marker:
// whose source, which source, which path). There is no map beside the items,
// so an export carries everything a later sync needs. What a source is
// besides its notes (its space, where it is filed, when it was last synced)
// is user state: it is rebuilt by the next sync if it is lost.

// DocSource is what gtd remembers about a source of a user.
type DocSource struct {
	Name     string    `json:"name"`
	Space    string    `json:"space"`
	Project  string    `json:"project,omitempty"`
	Area     string    `json:"area,omitempty"`
	Restrict string    `json:"restrict,omitempty"`
	Root     string    `json:"root,omitempty"` // where its files were read: host and directory
	Remote   string    `json:"remote,omitempty"`
	Commit   string    `json:"commit,omitempty"`
	Synced   time.Time `json:"synced,omitzero"`
	// Notes that follow it now, and those that did: counted when listed.
	Notes int `json:"notes"`
	Gone  int `json:"gone,omitempty"`
}

const docsKey = "docs" // user state: name → DocSource

func (v *View) docSources() map[string]DocSource {
	m := map[string]DocSource{}
	v.s.GetUserState(v.user, docsKey, &m)
	return m
}

// docNotes returns the user's notes of a source, in every space they are a
// member of: a tracked note may have been moved since it was made.
func (v *View) docNotes(source string) []*core.Item {
	v.s.mu.RLock()
	defer v.s.mu.RUnlock()
	var out []*core.Item
	for _, sp := range v.s.spaces {
		if !sp.rec.HasMember(v.user) {
			continue
		}
		for _, it := range sp.items {
			if t := it.Tracked; t != nil && t.By == v.user && t.Source == source {
				out = append(out, it)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// DocSources lists the user's sources with the number of their notes.
func (v *View) DocSources() []DocSource {
	m := v.docSources()
	// A source whose record was lost (a restored export) is still there
	// through its notes.
	v.s.mu.RLock()
	counts, gone, spaces := map[string]int{}, map[string]int{}, map[string]string{}
	for id, sp := range v.s.spaces {
		if !sp.rec.HasMember(v.user) {
			continue
		}
		for _, it := range sp.items {
			if t := it.Tracked; t != nil && t.By == v.user && it.State != core.StTrashed {
				if t.Gone == "" {
					counts[t.Source]++
					spaces[t.Source] = id
				} else {
					gone[t.Source]++
				}
			}
		}
	}
	v.s.mu.RUnlock()
	for name := range counts {
		if _, ok := m[name]; !ok {
			m[name] = DocSource{Name: name, Space: spaces[name]}
		}
	}
	out := make([]DocSource, 0, len(m))
	for _, name := range slices.Sorted(maps.Keys(m)) {
		src := m[name]
		src.Name, src.Notes, src.Gone = name, counts[name], gone[name]
		out = append(out, src)
	}
	return out
}

// DocEntries says, for a source, which note each path is and from which
// content, and the space the source belongs to ("" if it is new).
func (v *View) DocEntries(source string) (space string, entries map[string]core.DocEntry) {
	entries = map[string]core.DocEntry{}
	for _, it := range v.docNotes(source) {
		t := it.Tracked
		if e, ok := entries[t.Path]; ok && !e.Gone {
			continue // a note that follows the path wins over one that did
		}
		entries[t.Path] = core.DocEntry{ID: it.ID, Hash: t.Hash, File: t.File, Gone: t.Gone != ""}
		if t.Gone == "" {
			space = it.Space
		}
	}
	if src, ok := v.docSources()[source]; ok {
		space = src.Space
	}
	return space, entries
}

// SyncDocs applies one request of a sync: renames first, then the notes to
// create or update, then the files that are gone. New notes are made in the
// source's space; a note that was moved since is updated where it is.
func (v *View) SyncDocs(source string, in core.DocSync) (core.DocResult, error) {
	var res core.DocResult
	if !core.ValidSource(source) {
		return res, fmt.Errorf("%w: source name %q (want a-z, 0-9, \".\", \"_\", \"-\", at most 40)", core.ErrInvalid, source)
	}
	sources := v.docSources()
	src, known := sources[source]
	space, _ := v.DocEntries(source)
	switch {
	case space == "" && in.Space == "":
		space = v.user // the personal space
	case space == "":
		space = in.Space
	case in.Space != "" && in.Space != space:
		return res, fmt.Errorf("%w: source %q belongs to space %q, not %q (remove it there first to start it elsewhere)", core.ErrConflict, source, space, in.Space)
	}
	if err := v.check(space); err != nil {
		return res, err
	}
	if err := core.ValidRestrict(in.Restrict); err != nil {
		return res, err
	}
	// What was said for the source before holds until it is said anew.
	src.Name, src.Space = source, space
	if in.Project != "" || in.Area != "" || !known {
		src.Project, src.Area = in.Project, in.Area
	}
	if in.Open && in.Restrict != core.RestrictOpen {
		return res, fmt.Errorf("%w: source %q: a sync either sets a restriction (%q) or takes it off, not both", core.ErrInvalid, source, in.Restrict)
	}
	if core.Stricter(in.Restrict, src.Restrict) {
		src.Restrict = in.Restrict
	}
	if in.Open {
		src.Restrict = core.RestrictOpen
	}
	now := v.s.Now().UTC()
	stamp, day := now.Format(time.RFC3339), now.Format(time.DateOnly)

	byPath := map[string]*core.Item{} // the notes that follow a path now
	was := map[string]*core.Item{}    // … and those that did
	for _, it := range v.docNotes(source) {
		if it.Tracked.Gone == "" {
			byPath[it.Tracked.Path] = it
		} else if was[it.Tracked.Path] == nil {
			was[it.Tracked.Path] = it
		}
	}
	ops := map[string][]core.Op{} // by space
	revs := map[string]uint64{}   // the revision the next op on an item is based on
	patch := func(it *core.Item, changes ...core.FieldChange) {
		if _, ok := revs[it.ID]; !ok {
			revs[it.ID] = it.Rev
		}
		ops[it.Space] = append(ops[it.Space], core.Op{Via: core.ViaDocs, Type: core.OpPatch, Item: it.ID, BaseRev: revs[it.ID], Changes: changes})
		revs[it.ID]++
	}
	change := func(list *[]core.FieldChange, field string, old, new any) {
		if !reflect.DeepEqual(old, new) {
			*list = append(*list, core.FieldChange{Field: field, Old: mustJSON(old), New: mustJSON(new)})
		}
	}
	marked := map[string]*core.Tracked{} // the marker as it stands in this request
	marker := func(it *core.Item) core.Tracked {
		if m := marked[it.ID]; m != nil {
			return *m
		}
		return *it.Tracked
	}
	setMarker := func(it *core.Item, t core.Tracked) core.FieldChange {
		old := marker(it)
		marked[it.ID] = &t
		return core.FieldChange{Field: "tracked", Old: mustJSON(old), New: mustJSON(t)}
	}

	for _, r := range in.Renamed {
		from, to := r[0], r[1]
		it := byPath[from]
		if it == nil || byPath[to] != nil || !core.ValidDocPath(to) {
			return res, fmt.Errorf("%w: source %q: rename of %q to %q (no note follows the first, or one follows the second)", core.ErrInvalid, source, from, to)
		}
		t := marker(it)
		t.Path, t.Synced = to, stamp
		patch(it, setMarker(it, t))
		delete(byPath, from)
		byPath[to] = it
		res.Renamed++
	}

	for _, n := range in.Notes {
		if !core.ValidDocPath(n.Path) {
			return res, fmt.Errorf("%w: source %q: path %q", core.ErrInvalid, source, n.Path)
		}
		t := core.Tracked{By: v.user, Source: source, Path: n.Path, Hash: n.Hash, File: n.File, Commit: in.Commit, Remote: in.Remote, Synced: stamp}
		cur, back := byPath[n.Path], false
		if cur == nil {
			if cur = was[n.Path]; cur != nil {
				back = true // the file is there again: the note that was its copy follows it again
				delete(was, n.Path)
				byPath[n.Path] = cur
			}
		}
		if cur == nil {
			it := n.Item
			if it.ID == "" {
				return res, fmt.Errorf("%w: source %q: %q has no item id", core.ErrInvalid, source, n.Path)
			}
			// The note may be here already without following anything: it
			// came with an area carried from another server, where it was
			// this document's note (the id is made from user, source and
			// path, so it is the same one). It is taken over: it follows the
			// file again, and stays where the user has put it.
			if have, err := v.Item(space, it.ID); err == nil && have != nil {
				if have.Kind != core.KindNote || have.Tracked != nil {
					return res, fmt.Errorf("%w: source %q: %q would become item %s, which exists and is not a note free to follow it", core.ErrConflict, source, n.Path, it.ID)
				}
				var changes []core.FieldChange
				change(&changes, "title", have.Title, it.Title)
				change(&changes, "body", have.Body, it.Body)
				if len(it.Imported) > 0 || len(have.Imported) > 0 {
					change(&changes, "imported", have.Imported, it.Imported)
				}
				changes = append(changes, core.FieldChange{Field: "tracked", New: mustJSON(t)})
				marked[have.ID] = &t
				patch(have, changes...)
				seen := map[string]bool{}
				for _, a := range have.Attachments {
					seen[a.SHA256] = true
				}
				for _, a := range it.Attachments {
					if !seen[a.SHA256] {
						seen[a.SHA256] = true
						ops[have.Space] = append(ops[have.Space], core.Op{Via: core.ViaDocs, Type: core.OpAttach, Item: have.ID, Payload: mustJSON(a)})
						revs[have.ID]++
					}
				}
				byPath[n.Path] = have
				res.Back++
				continue
			}
			it.Kind, it.Owner, it.State = core.KindNote, v.user, core.StUnsorted
			it.Project, it.Area, it.Restrict = src.Project, src.Area, src.Restrict
			if it.Project != "" || it.Area != "" {
				it.State = core.StFiled
			}
			it.Tracked = &t
			it.Source = core.Source{Via: core.ViaDocs, Ref: "docs:" + source + "/" + n.Path}
			ops[space] = append(ops[space], core.Op{Via: core.ViaDocs, Type: core.OpCreate, Payload: mustJSON(it)})
			placeholder := it
			placeholder.Space = space
			byPath[n.Path] = &placeholder
			marked[it.ID] = &t
			revs[it.ID] = 1
			res.Created++
			continue
		}
		old := marker(cur)
		if old.Hash == n.Hash && !back {
			res.Unchanged++
			continue
		}
		var changes []core.FieldChange
		change(&changes, "title", cur.Title, n.Item.Title)
		change(&changes, "body", cur.Body, n.Item.Body)
		if len(n.Item.Imported) > 0 || len(cur.Imported) > 0 {
			change(&changes, "imported", cur.Imported, n.Item.Imported)
		}
		changes = append(changes, setMarker(cur, t))
		patch(cur, changes...)
		have := map[string]bool{}
		for _, a := range cur.Attachments {
			have[a.SHA256] = true
		}
		for _, a := range n.Item.Attachments {
			if !have[a.SHA256] {
				have[a.SHA256] = true
				ops[cur.Space] = append(ops[cur.Space], core.Op{Via: core.ViaDocs, Type: core.OpAttach, Item: cur.ID, Payload: mustJSON(a)})
				revs[cur.ID]++
			}
		}
		if back {
			if cur.State == core.StTrashed {
				// Out of the trash, to where notes of the source go.
				to := core.StUnsorted
				if cur.Project != "" || cur.Area != "" {
					to = core.StFiled
				}
				ops[cur.Space] = append(ops[cur.Space], core.Op{Via: core.ViaDocs, Type: core.OpTransition, Item: cur.ID, BaseRev: revs[cur.ID],
					Changes: []core.FieldChange{{Field: "state", New: mustJSON(to)}}})
				revs[cur.ID]++
			}
			res.Back++
		} else {
			res.Updated++
		}
	}

	// A restriction said for the source is raised on its notes, never
	// lowered, unless the owner says so in as many words (Open): then the
	// notes have no mark of their own again, and what is above them decides.
	if in.Open {
		for _, p := range slices.Sorted(maps.Keys(byPath)) {
			if it := byPath[p]; it.Rev > 0 && it.Restrict != core.RestrictOpen {
				patch(it, core.FieldChange{Field: "restrict", Old: mustJSON(it.Restrict)})
				res.Updated++
			}
		}
	}
	if src.Restrict != core.RestrictOpen {
		for _, p := range slices.Sorted(maps.Keys(byPath)) {
			if it := byPath[p]; it.Rev > 0 && core.Stricter(src.Restrict, it.Restrict) {
				patch(it, core.FieldChange{Field: "restrict", Old: mustJSON(it.Restrict), New: mustJSON(src.Restrict)})
			}
		}
	}

	for _, p := range in.Gone {
		it := byPath[p]
		if it == nil {
			continue // gone before, or never here
		}
		v.detach(it, day, false, patch, marker, setMarker, ops, revs)
		delete(byPath, p)
		res.Gone++
	}

	for _, id := range slices.Sorted(maps.Keys(ops)) {
		if _, err := v.Apply(id, ops[id]...); err != nil {
			return core.DocResult{}, fmt.Errorf("sync of source %q into space %q: %w", source, id, err)
		}
	}
	src.Root, src.Synced = in.Root, now
	if in.Commit != "" || in.Remote != "" {
		src.Commit, src.Remote = in.Commit, in.Remote
	}
	src.Notes, src.Gone = 0, 0
	sources[source] = src
	return res, v.s.PutUserState(v.user, docsKey, sources)
}

// detach makes a tracked note an ordinary one: its marker says since when it
// follows nothing. A note whose file vanished is put away (archived); with
// trash it goes to the trash.
func (v *View) detach(it *core.Item, day string, trash bool, patch func(*core.Item, ...core.FieldChange),
	marker func(*core.Item) core.Tracked, setMarker func(*core.Item, core.Tracked) core.FieldChange,
	ops map[string][]core.Op, revs map[string]uint64) {
	t := marker(it)
	t.Gone = day
	patch(it, setMarker(it, t))
	to := core.StArchived
	if trash {
		to = core.StTrashed
	}
	if it.State != to && it.State != core.StTrashed && (trash || it.State != core.StArchived) {
		ops[it.Space] = append(ops[it.Space], core.Op{Via: core.ViaDocs, Type: core.OpTransition, Item: it.ID, BaseRev: revs[it.ID],
			Changes: []core.FieldChange{{Field: "state", New: mustJSON(to)}}})
		revs[it.ID]++
	}
}

// RemoveDocs takes a source away. Its notes stay as ordinary notes in the
// state they have, remembering where they came from; with trash they go to
// the trash. It returns how many notes followed the source.
func (v *View) RemoveDocs(source string, trash bool) (int, error) {
	sources := v.docSources()
	notes := v.docNotes(source)
	following := slices.ContainsFunc(notes, func(it *core.Item) bool { return it.Follows() })
	if _, ok := sources[source]; !ok && !following {
		return 0, fmt.Errorf("%w: source %q", core.ErrNotFound, source)
	}
	day := v.s.Now().UTC().Format(time.DateOnly)
	ops := map[string][]core.Op{}
	revs := map[string]uint64{}
	patch := func(it *core.Item, changes ...core.FieldChange) {
		if _, ok := revs[it.ID]; !ok {
			revs[it.ID] = it.Rev
		}
		ops[it.Space] = append(ops[it.Space], core.Op{Via: core.ViaDocs, Type: core.OpPatch, Item: it.ID, BaseRev: revs[it.ID], Changes: changes})
		revs[it.ID]++
	}
	marker := func(it *core.Item) core.Tracked { return *it.Tracked }
	setMarker := func(it *core.Item, t core.Tracked) core.FieldChange {
		return core.FieldChange{Field: "tracked", Old: mustJSON(*it.Tracked), New: mustJSON(t)}
	}
	n := 0
	for _, it := range notes {
		if it.Tracked.Gone != "" || it.State == core.StTrashed {
			continue
		}
		n++
		if trash {
			v.detach(it, day, true, patch, marker, setMarker, ops, revs)
			continue
		}
		// Kept as it is filed: only the marker changes.
		t := *it.Tracked
		t.Gone = day
		patch(it, setMarker(it, t))
	}
	for _, id := range slices.Sorted(maps.Keys(ops)) {
		if _, err := v.Apply(id, ops[id]...); err != nil {
			return 0, fmt.Errorf("removing source %q from space %q: %w", source, id, err)
		}
	}
	delete(sources, source)
	return n, v.s.PutUserState(v.user, docsKey, sources)
}
