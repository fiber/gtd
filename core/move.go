package core

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Moving items to another space (COLLAB §1). A move is two ops per item,
// written in one batch by the store: in the space the item leaves, a move op
// that names the target; in the space it arrives in, a move op that carries
// the item and its comments. Each space's log therefore still explains that
// space's state on its own, and the item's earlier history stays where it
// happened.
//
// What moves together: a project takes its sub-projects and every action and
// note in them along. Anything else moves alone. What cannot come along is
// let go: a moved item's project, parent, area and blockers stay only if
// they move too, and whatever stays behind stops waiting for it.
//
// Move is the payload of a move op. Exactly one of To and From is set.
type Move struct {
	To       string     `json:"to,omitempty"`       // leaving: the space the item goes to
	From     string     `json:"from,omitempty"`     // arriving: the space it comes from
	Item     *Item      `json:"item,omitempty"`     // arriving: the item as it was
	Comments []*Comment `json:"comments,omitempty"` // arriving: its thread
	// Whole: the item moves because its whole space is dissolved into
	// another (WholeSet). Areas move then too, and everything keeps what it
	// refers to, since all of it comes along.
	Whole bool `json:"whole,omitempty"`
}

// WholeSet returns every item of a space in an order in which they can
// arrive elsewhere: areas, upper before lower; projects, parents before
// children; actions, blockers before the blocked; then everything else.
func WholeSet(st *State) []*Item {
	var all []*Item
	st.Each(func(it *Item) { all = append(all, it) })
	return orderSet(all)
}

// orderSet puts items in an order in which they can arrive somewhere:
// what an item refers to comes before it.
func orderSet(all []*Item) []*Item {
	var areas, projects, actions, rest []*Item
	for _, it := range all {
		switch it.Kind {
		case KindArea:
			areas = append(areas, it)
		case KindProject:
			projects = append(projects, it)
		case KindAction:
			actions = append(actions, it)
		default:
			rest = append(rest, it)
		}
	}
	placed := map[string]bool{}
	var out []*Item
	// place adds the items whose needs are all placed, round by round. What
	// is left when a round adds nothing (a reference to something that is
	// gone) follows in ID order.
	place := func(list []*Item, needs func(*Item) []string) {
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		in := map[string]bool{}
		for _, it := range list {
			in[it.ID] = true
		}
		for len(list) > 0 {
			var later []*Item
			for _, it := range list {
				ready := true
				for _, n := range needs(it) {
					if in[n] && !placed[n] {
						ready = false
					}
				}
				if ready {
					placed[it.ID] = true
					out = append(out, it)
				} else {
					later = append(later, it)
				}
			}
			if len(later) == len(list) {
				out = append(out, later...)
				break
			}
			list = later
		}
	}
	parent := func(it *Item) []string { return []string{it.Parent} }
	place(areas, parent)
	place(projects, func(it *Item) []string { return append([]string{it.Parent}, it.BuildsOn...) })
	place(actions, func(it *Item) []string { return it.BlockedBy })
	place(rest, func(*Item) []string { return nil })
	return out
}

// CarrySet returns what is carried when an area goes to another server: the
// area, its sub-areas, and every project, action and note under them
// (UnderArea), in an order in which they can arrive. What is in the trash
// stays, and so does what may not leave the server ("no sharing"): held
// lists those.
func CarrySet(st *State, area string) (set, held []*Item) {
	root := st.Item(area)
	if root == nil || root.Kind != KindArea || root.State == StTrashed {
		return nil, nil
	}
	var all []*Item
	st.Each(func(it *Item) {
		if it.State == StTrashed || it.Kind == KindCapture || !UnderArea(st, it, area) {
			return
		}
		if it.Kind != KindArea && !Effective(st, it).Allows(ExitShare) {
			held = append(held, it)
			return
		}
		all = append(all, it)
	})
	sort.Slice(held, func(i, j int) bool { return held[i].ID < held[j].ID })
	return orderSet(all), held
}

// Arrive returns an item as it lives on in a personal space of another
// server it was carried to. It keeps what it refers to among the things that
// came with it (in) and lets go of the rest; it is its new user's; a document
// it followed stays behind, so it is an ordinary note. root, the area that
// was carried, stands at the top. from is the user who carried it on the
// server it comes from: what was theirs there is theirs here, under their
// name here; only what was someone else's waits for that person.
func Arrive(it *Item, target *State, in map[string]bool, root, from string, name func(user string) string) *Item {
	mine := *it
	if mine.Owner == from {
		mine.Owner = target.Space.Members[0]
	}
	n := *RelocateWhole(&mine, target, name)
	keep := func(id string) string {
		if in[id] {
			return id
		}
		return ""
	}
	list := func(ids []string) []string {
		var out []string
		for _, id := range ids {
			if in[id] {
				out = append(out, id)
			}
		}
		return out
	}
	n.Project, n.Parent, n.Area = keep(it.Project), keep(it.Parent), keep(it.Area)
	n.MoreAreas, n.AlsoFor, n.BuildsOn = list(it.MoreAreas), list(it.AlsoFor), list(it.BuildsOn)
	n.BlockedBy, n.DerivedFrom = list(it.BlockedBy), list(it.DerivedFrom)
	n.NeededFor = keep(it.NeededFor)
	n.Viewers = nil // on another server those people are not the same people
	if n.Area == "" && len(n.MoreAreas) > 0 {
		n.Area, n.MoreAreas = n.MoreAreas[0], n.MoreAreas[1:]
	}
	if n.Project == "" && len(n.AlsoFor) > 0 {
		n.Project, n.AlsoFor = n.AlsoFor[0], n.AlsoFor[1:]
	}
	if len(n.MoreAreas) == 0 {
		n.MoreAreas = nil
	}
	if len(n.AlsoFor) == 0 {
		n.AlsoFor = nil
	}
	if it.ID == root {
		n.Parent = ""
	}
	if n.Kind == KindAction && n.State == StPlanned && len(n.BlockedBy) == 0 {
		n.State = StNext
	}
	n.Tracked = nil
	return &n
}

// RelocateWhole returns an item as it lives on in the personal space its
// whole space is dissolved into. Everything it refers to comes along, so
// its place in the tree and what it waits for stay. What changes is whose it
// is: every action is the target's member's now. An open action that was
// someone else's waits for that person, by name (name gives it), if it
// waited for nobody yet: "you or me" has one answer again.
func RelocateWhole(it *Item, target *State, name func(user string) string) *Item {
	n := *it
	me := target.Space.Members[0]
	n.Owner, n.DelegatedBy = "", ""
	if n.Kind == KindAction {
		n.Owner = me
		if it.Owner != "" && it.Owner != me && n.WaitingOn == "" && !resolved(n.State) {
			if n.WaitingOn = name(it.Owner); n.State == StNext {
				n.State = StWaiting
			}
		}
	}
	n.Context = WholeContext(n.Context, target, name)
	if n.Template != "" && template(target.Space, n.Template, n.Kind) == nil {
		n.Template = ""
	}
	return &n
}

// WholeContext is an action's context as it lives on in the personal space
// its space was dissolved into. An agenda with another member, which named
// them by ID, names them as a person now ("agenda:eric" becomes
// "agenda:Eric"); the caller has put those names among the target's people
// and the space's own places among its user's. Only a context the target
// still does not know is given up.
func WholeContext(context string, target *State, name func(user string) string) string {
	if who, ok := strings.CutPrefix(context, "agenda:"); ok && !slices.Contains(target.Space.People, who) {
		if as := "agenda:" + name(who); validContext(target, as) {
			return as
		}
	}
	if context != "" && !validContext(target, context) {
		return ""
	}
	return context
}

// Movable says why an item cannot move, or nil. An area is a part of one
// space's map of life, not a thing to hand over.
func Movable(it *Item) error {
	if it.Kind == KindArea {
		return fmt.Errorf("%w: an area cannot be moved to another space (item %s)", ErrInvalid, it.ID)
	}
	return nil
}

// MoveSet returns the items that move when the item id does, in an order in
// which they can arrive: projects before what is in them, blockers before
// what they block.
//
// Nothing that is restricted to "no sharing" moves: it stays in its space
// (restrict.go). The error names the item and why it is restricted.
func MoveSet(st *State, id string) ([]*Item, error) {
	set, err := moveSet(st, id)
	for _, it := range set {
		if r := Effective(st, it); !r.Allows(ExitShare) {
			return nil, &Restricted{Item: it.ID, Restriction: r, Exit: ExitShare}
		}
	}
	return set, err
}

func moveSet(st *State, id string) ([]*Item, error) {
	root := st.Item(id)
	if root == nil {
		return nil, fmt.Errorf("%w: item %s", ErrNotFound, id)
	}
	if err := Movable(root); err != nil {
		return nil, err
	}
	if root.Kind != KindProject {
		return []*Item{root}, nil
	}
	in := map[string]bool{id: true}
	projects := []*Item{root}
	for grew := true; grew; { // sub-projects, level by level
		grew = false
		st.Each(func(it *Item) {
			if it.Kind == KindProject && !in[it.ID] && in[it.Parent] {
				in[it.ID], grew = true, true
				projects = append(projects, it)
			}
		})
	}
	var rest []*Item
	st.Each(func(it *Item) {
		if it.Kind != KindProject && in[it.Project] {
			in[it.ID] = true
			rest = append(rest, it)
		}
	})
	sort.SliceStable(projects[1:], func(i, j int) bool { return projects[1+i].ID < projects[1+j].ID })
	// Parents before children.
	ordered := []*Item{root}
	placed := map[string]bool{id: true}
	for len(ordered) < len(projects) {
		for _, p := range projects[1:] {
			if !placed[p.ID] && placed[p.Parent] {
				placed[p.ID] = true
				ordered = append(ordered, p)
			}
		}
	}
	// Blockers before the blocked. Blockers outside the set do not count.
	sort.Slice(rest, func(i, j int) bool { return rest[i].ID < rest[j].ID })
	for len(rest) > 0 {
		var later []*Item
		for _, it := range rest {
			ready := true
			for _, b := range it.BlockedBy {
				if in[b] && !placed[b] {
					ready = false
				}
			}
			if ready {
				placed[it.ID] = true
				ordered = append(ordered, it)
			} else {
				later = append(later, it)
			}
		}
		if len(later) == len(rest) { // cannot happen: blockers have no cycles
			ordered = append(ordered, later...)
			break
		}
		rest = later
	}
	return ordered, nil
}

// Relocate returns the item as it can live in the target space: references
// to things that do not move with it are dropped, and owner, context and
// template are kept only where the target space knows them.
func Relocate(it *Item, target *State, moving func(id string) bool) *Item {
	n := *it
	keep := func(id string) string {
		if id != "" && moving(id) {
			return id
		}
		return ""
	}
	n.Project, n.Parent, n.Area = keep(it.Project), keep(it.Parent), ""
	// The other relations follow the same rule: areas stay behind, and of
	// the projects an action also counts for, or a project builds on, those
	// that come along stay. If the home project stays behind and another
	// one comes, that one is the home now.
	n.MoreAreas, n.AlsoFor, n.BuildsOn = nil, nil, nil
	for _, p := range it.AlsoFor {
		if moving(p) {
			n.AlsoFor = append(n.AlsoFor, p)
		}
	}
	if n.Project == "" && len(n.AlsoFor) > 0 {
		n.Project, n.AlsoFor = n.AlsoFor[0], n.AlsoFor[1:]
	}
	if len(n.AlsoFor) == 0 {
		n.AlsoFor = nil
	}
	for _, p := range it.BuildsOn {
		if moving(p) {
			n.BuildsOn = append(n.BuildsOn, p)
		}
	}
	n.BlockedBy = nil
	for _, b := range it.BlockedBy {
		if moving(b) {
			n.BlockedBy = append(n.BlockedBy, b)
		}
	}
	if n.Kind == KindAction && n.State == StPlanned && len(n.BlockedBy) == 0 {
		n.State = StNext // nothing it waited for comes along
	}
	sp := target.Space
	if sp.Kind != SpaceShared {
		n.InboxAll = false // a mark of the shared space it leaves
	}
	switch {
	case sp.Kind == SpacePersonal && n.Kind == KindAction:
		n.Owner, n.DelegatedBy = sp.Members[0], ""
	case sp.Kind == SpacePersonal:
		n.Owner, n.DelegatedBy = "", ""
		if it.Owner != "" && sp.HasMember(it.Owner) {
			n.Owner = it.Owner
		}
	default:
		if !sp.HasMember(n.Owner) {
			n.Owner, n.DelegatedBy = "", ""
		}
		if !sp.HasMember(n.DelegatedBy) {
			n.DelegatedBy = ""
		}
	}
	if n.Context != "" && !validContext(target, n.Context) {
		n.Context = ""
	}
	if n.Template != "" && template(sp, n.Template, n.Kind) == nil {
		n.Template = "" // its field values stay, as plain fields
	}
	return &n
}

func applyMove(ws *State, op Op, res *Result) (*Result, error) {
	var m Move
	if err := strict(op.Payload, &m); err != nil || (m.To == "") == (m.From == "") || len(op.Changes) > 0 {
		return nil, fmt.Errorf("%w: move needs a target or a source space (%v)", ErrInvalid, err)
	}
	if m.To != "" { // leaving
		it := ws.Item(op.Item)
		if it == nil {
			return nil, fmt.Errorf("%w: item %s", ErrNotFound, op.Item)
		}
		if m.To == ws.Space.ID || m.Item != nil || m.Comments != nil {
			return nil, fmt.Errorf("%w: move of %s to its own space, or with a payload", ErrInvalid, it.ID)
		}
		if err := Movable(it); err != nil && !m.Whole {
			return nil, err
		}
		if op.BaseRev != 0 && op.BaseRev != it.Rev {
			return nil, fmt.Errorf("%w: item %s is at rev %d, the move is based on rev %d", ErrConflict, it.ID, it.Rev, op.BaseRev)
		}
		op.BaseRev = it.Rev
		res.Ops, res.Removed = []Op{op}, []string{it.ID}
		return res, nil
	}
	// arriving
	if m.Item == nil || m.Item.ID != op.Item || m.From == ws.Space.ID {
		return nil, fmt.Errorf("%w: arriving move of %s without its item", ErrInvalid, op.Item)
	}
	if ws.Item(op.Item) != nil {
		return nil, fmt.Errorf("%w: item %s already exists in space %q", ErrConflict, op.Item, ws.Space.ID)
	}
	if err := Movable(m.Item); err != nil && !m.Whole {
		return nil, err
	}
	for _, c := range m.Comments {
		if c.Item != op.Item {
			return nil, fmt.Errorf("%w: comment %s belongs to item %s, not %s", ErrInvalid, c.ID, c.Item, op.Item)
		}
	}
	it := arrive(m.Item, op)
	ws.Pending[it.ID] = it
	if err := validate(ws, it); err != nil {
		return nil, err
	}
	if err := documentsOnly(ws, nil, it); err != nil {
		return nil, err
	}
	res.Ops, res.Items, res.Comments = []Op{op}, []*Item{it}, m.Comments
	return res, nil
}

// arrive returns the item as it is in its new space.
func arrive(from *Item, op Op) *Item {
	it := *from
	it.Space = op.Space
	it.Rev++
	it.Updated, it.UpdatedBy = op.TS, op.Actor
	return &it
}

func replayMove(items map[string]*Item, comments map[string]*Comment, op Op) error {
	var m Move
	if err := strict(op.Payload, &m); err != nil {
		return fmt.Errorf("op %s: %v", op.ID, err)
	}
	if m.To != "" {
		delete(items, op.Item)
		for id, c := range comments {
			if c.Item == op.Item {
				delete(comments, id)
			}
		}
		return nil
	}
	if m.Item == nil {
		return fmt.Errorf("%w: op %s: arriving move without an item", ErrInvalid, op.ID)
	}
	items[op.Item] = arrive(m.Item, op)
	for _, c := range m.Comments {
		comments[c.ID] = c
	}
	return nil
}
