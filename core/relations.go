package core

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Three relations beside the tree of projects and the one project and one
// area an item has. All of them stay inside one space: nothing connects
// items of different spaces, so nothing of a space reaches people who are
// not its members.
//
//   - A project BUILDS ON other projects (Item.BuildsOn): the work on the
//     foundation also serves what is built on it. It is not the parent/child
//     tree: a foundation is a project of its own, and several can build on
//     it. A project with no next action of its own whose foundation moves
//     is not stuck: it rests on the foundation (Rollup.Rests).
//   - An action ALSO COUNTS FOR other projects (Item.AlsoFor) besides its
//     home project: one action, done once, a next action for each of them.
//     A note can also be for other projects in the same way: one note,
//     edited in one place, listed with each of them. Notes do not make a
//     project alive.
//   - An item is in SEVERAL AREAS (Item.MoreAreas) besides its first.
//
// They are lists of IDs and nothing more: no tags, no free links.

// Areas returns every area of the item: its first, then the others.
func (it *Item) Areas() []string {
	if it.Area == "" {
		return slices.Clone(it.MoreAreas)
	}
	return append([]string{it.Area}, it.MoreAreas...)
}

// InArea reports whether the item is in the area.
func (it *Item) InArea(area string) bool {
	return area != "" && (it.Area == area || slices.Contains(it.MoreAreas, area))
}

// Areas form a tree: an area may have a parent area (SPEC §1). What is in
// a sub-area is in the area above it too.

// AreaWithin reports whether the area id is area or lies below it.
func AreaWithin(st *State, id, area string) bool {
	for n := 0; id != "" && n < 50; n++ {
		if id == area {
			return true
		}
		a := st.Item(id)
		if a == nil || a.Kind != KindArea {
			return false
		}
		id = a.Parent
	}
	return false
}

// inAreaTree reports whether the item names area or one of its sub-areas.
func inAreaTree(st *State, it *Item, area string) bool {
	if it.Kind == KindArea {
		return AreaWithin(st, it.ID, area)
	}
	for _, a := range it.Areas() {
		if AreaWithin(st, a, area) {
			return true
		}
	}
	return false
}

// AreaPath is an area's title with those of the areas above it, the top
// first: "Work › Network".
func AreaPath(st *State, id string) string {
	var parts []string
	for n := 0; id != "" && n < 50; n++ {
		a := st.Item(id)
		if a == nil || a.Kind != KindArea {
			break
		}
		parts = append([]string{a.Title}, parts...)
		id = a.Parent
	}
	return strings.Join(parts, " › ")
}

// MergeArea returns the ops that make one area of two: everything that is
// in from (items that name it, and its sub-areas) is put into into, and from,
// empty then, goes to the trash. If into lies below from, it takes from's
// place in the tree first. A mark on from about what may leave is kept on
// into where it is the stricter one, so that nothing gets more exposed.
func MergeArea(st *State, from, into string) ([]Op, error) {
	a, b := st.Item(from), st.Item(into)
	if a == nil || b == nil || a.Kind != KindArea || b.Kind != KindArea || from == into || a.State == StTrashed || b.State == StTrashed {
		return nil, fmt.Errorf("%w: merging takes two different areas of one space (%s into %s)", ErrInvalid, from, into)
	}
	set := func(it *Item, field string, old, new any) Op {
		c := FieldChange{Field: field}
		if raw := zeroless(old); raw != nil {
			c.Old = raw
		}
		if raw := zeroless(new); raw != nil {
			c.New = raw
		}
		return Op{Via: "web", Type: OpPatch, Item: it.ID, Changes: []FieldChange{c}}
	}
	var ops []Op
	if AreaWithin(st, into, from) && b.Parent != a.Parent {
		ops = append(ops, set(b, "parent", b.Parent, a.Parent))
	}
	if Stricter(a.Restrict, b.Restrict) {
		ops = append(ops, set(b, "restrict", b.Restrict, a.Restrict))
	}
	var items []*Item
	st.Each(func(it *Item) { items = append(items, it) })
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	for _, it := range items {
		switch {
		case it.ID == from || it.ID == into:
		case it.Kind == KindArea && it.Parent == from:
			ops = append(ops, set(it, "parent", from, into))
		case it.Kind != KindArea && it.InArea(from):
			// Its areas with from replaced by into, each once.
			areas := dedup(append([]string{}, it.Areas()...), "")
			for i, x := range areas {
				if x == from {
					areas[i] = into
				}
			}
			areas = dedup(areas, "")
			op := Op{Via: "web", Type: OpPatch, Item: it.ID}
			if areas[0] != it.Area {
				op.Changes = append(op.Changes, FieldChange{Field: "area", Old: mustJSON(it.Area), New: mustJSON(areas[0])})
			}
			if rest := areas[1:]; !slices.Equal(rest, it.MoreAreas) {
				c := FieldChange{Field: "more_areas"}
				if len(it.MoreAreas) > 0 {
					c.Old = mustJSON(it.MoreAreas)
				}
				if len(rest) > 0 {
					c.New = mustJSON(rest)
				}
				op.Changes = append(op.Changes, c)
			}
			ops = append(ops, op)
		}
	}
	ops = append(ops, Op{Via: "web", Type: OpTransition, Item: from,
		Changes: []FieldChange{{Field: "state", Old: mustJSON(a.State), New: mustJSON(StTrashed)}}})
	return ops, nil
}

// NoArea, where an area is asked for, stands for "in no area at all": what
// has no area of its own and is in no project that has one. A filter by it
// finds what still needs a place.
const NoArea = "none"

// hasArea reports whether the item is in some area, itself or through a
// project it counts for or a project above one of those.
func hasArea(st *State, it *Item) bool {
	if it.Kind == KindArea || len(it.Areas()) > 0 {
		return true
	}
	up := it.Projects()
	if it.Kind == KindProject {
		up = []string{it.Parent}
	}
	for _, id := range up {
		for n := 0; id != "" && n < 50; n++ {
			p := st.Item(id)
			if p == nil {
				break
			}
			if len(p.Areas()) > 0 {
				return true
			}
			id = p.Parent
		}
	}
	return false
}

// Place says where an action or note sits in the tree, for a list that
// groups by it: the area it belongs to (its own, or that of its project or
// of a project above), and its home project. Either may be "".
func Place(st *State, it *Item) (area, project string) {
	project = it.Project
	if area = it.Area; area != "" {
		return area, project
	}
	for id, n := project, 0; id != "" && n < 50; n++ {
		p := st.Item(id)
		if p == nil {
			break
		}
		if p.Area != "" {
			return p.Area, project
		}
		id = p.Parent
	}
	return "", project
}

// UnderArea reports whether an action or note belongs to an area: it is in
// it itself, or one of the projects it counts for is, or a project above
// one of those. A project belongs to it if it or a project above it is in it.
func UnderArea(st *State, it *Item, area string) bool {
	if area == "" || it == nil {
		return false
	}
	if area == NoArea {
		return !hasArea(st, it)
	}
	if inAreaTree(st, it, area) {
		return true
	}
	if it.Kind == KindArea {
		return false
	}
	up := it.Projects()
	if it.Kind == KindProject {
		up = []string{it.Parent}
	}
	for _, id := range up {
		for n := 0; id != "" && n < 50; n++ {
			p := st.Item(id)
			if p == nil {
				break
			}
			if inAreaTree(st, p, area) {
				return true
			}
			id = p.Parent
		}
	}
	return false
}

// AreaOpen returns what is open in an area: its projects (active or
// someday, sub-projects included) and its actions that are not finished,
// those to do now first, then waiting, planned and someday, each oldest first.
func AreaOpen(st *State, area string) (projects, actions []*Item) {
	rank := map[string]int{StNext: 0, StWaiting: 1, StPlanned: 2, StSomeday: 3}
	st.Each(func(it *Item) {
		if resolved(it.State) || it.State == StTrashed || !UnderArea(st, it, area) {
			return
		}
		switch it.Kind {
		case KindProject:
			projects = append(projects, it)
		case KindAction:
			actions = append(actions, it)
		}
	})
	sort.Slice(projects, func(i, j int) bool { return projects[i].ID < projects[j].ID })
	sort.Slice(actions, func(i, j int) bool {
		a, b := actions[i], actions[j]
		if rank[a.State] != rank[b.State] {
			return rank[a.State] < rank[b.State]
		}
		return a.ID < b.ID
	})
	return projects, actions
}

// ProjectOpen returns what is open in a project: its sub-projects at any
// depth (active or someday) and the unfinished actions of the project and of
// those, in the order of AreaOpen.
func ProjectOpen(st *State, project string) (projects, actions []*Item) {
	under := func(id string) bool { // the project itself or one below it
		for n := 0; id != "" && n < 50; n++ {
			if id == project {
				return true
			}
			x := st.Item(id)
			if x == nil {
				return false
			}
			id = x.Parent
		}
		return false
	}
	rank := map[string]int{StNext: 0, StWaiting: 1, StPlanned: 2, StSomeday: 3}
	st.Each(func(it *Item) {
		if resolved(it.State) || it.State == StTrashed {
			return
		}
		switch {
		case it.Kind == KindProject && it.ID != project && under(it.Parent):
			projects = append(projects, it)
		case it.Kind == KindAction && slices.ContainsFunc(it.Projects(), under):
			actions = append(actions, it)
		}
	})
	sort.Slice(projects, func(i, j int) bool { return projects[i].ID < projects[j].ID })
	sort.Slice(actions, func(i, j int) bool {
		a, b := actions[i], actions[j]
		if rank[a.State] != rank[b.State] {
			return rank[a.State] < rank[b.State]
		}
		return a.ID < b.ID
	})
	return projects, actions
}

// ForProject reports whether an action or note belongs to the project: it
// is its home project, or the action also counts for it.
func (it *Item) ForProject(project string) bool {
	return project != "" && (it.Project == project || slices.Contains(it.AlsoFor, project))
}

// Projects returns the projects an action counts for: its home project,
// then the others.
func (it *Item) Projects() []string {
	if it.Project == "" {
		return slices.Clone(it.AlsoFor)
	}
	return append([]string{it.Project}, it.AlsoFor...)
}

// ProjectRef names a project, for a view that has no state to look it up.
type ProjectRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Foundations returns the projects the project builds on that are there
// and not trashed, in the order they were given.
func Foundations(st *State, project *Item) []*Item {
	var out []*Item
	for _, id := range project.BuildsOn {
		if f := st.Item(id); f != nil && f.Kind == KindProject && f.State != StTrashed {
			out = append(out, f)
		}
	}
	return out
}

// Supports returns the projects that build on the project, by ID.
func Supports(st *State, project string) []*Item {
	var out []*Item
	st.Each(func(it *Item) {
		if it.Kind == KindProject && it.State != StTrashed && slices.Contains(it.BuildsOn, project) {
			out = append(out, it)
		}
	})
	slices.SortFunc(out, func(a, b *Item) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// relate keeps an item's first area and home project filled while there
// are others: when the area is cleared and the item has more areas, the
// first of them becomes its area; an area named twice is named once. The
// same holds for an action's home project and the projects it also counts
// for. The change is added to the op, so the log still explains the whole
// state. after is the item as the op leaves it without this rule; relate
// reports whether it changed the op.
func relate(before *Item, op *Op, after *Item) bool {
	if op.Type != OpPatch || before == nil {
		return false
	}
	changed := false
	set := func(field string, old, nw any) {
		changed = true
		c := FieldChange{Field: field, Old: zeroless(old), New: zeroless(nw)}
		for i := range op.Changes {
			if op.Changes[i].Field == field {
				op.Changes[i].New = c.New
				return
			}
		}
		op.Changes = append(op.Changes, c)
	}
	// Only for what can have them: on anything else the lists are an error,
	// and validation says so.
	if after.Kind == KindAction || after.Kind == KindProject || after.Kind == KindNote {
		first, rest := after.Area, dedup(after.MoreAreas, after.Area)
		if first == "" && len(rest) > 0 {
			first, rest = rest[0], rest[1:]
		}
		if first != after.Area {
			set("area", before.Area, first)
		}
		if !slices.Equal(rest, after.MoreAreas) {
			set("more_areas", before.MoreAreas, rest)
		}
	}
	if after.Kind == KindAction || after.Kind == KindNote {
		home, also := after.Project, dedup(after.AlsoFor, after.Project)
		if home == "" && len(also) > 0 {
			home, also = also[0], also[1:]
		}
		if home != after.Project {
			set("project", before.Project, home)
		}
		if !slices.Equal(also, after.AlsoFor) {
			set("also_for", before.AlsoFor, also)
		}
	}
	return changed
}

// live returns the IDs that name an item of the kind that is there and not
// in the trash: what a new item may point at. nil for none.
func live(st *State, ids []string, kind string) []string {
	var out []string
	for _, id := range ids {
		if x := st.Item(id); x != nil && x.Kind == kind && x.State != StTrashed {
			out = append(out, id)
		}
	}
	return out
}

// dedup returns the list without repeats and without the one named.
func dedup(list []string, not string) []string {
	var out []string
	for _, id := range list {
		if id != not && id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// zeroless is the JSON of a field value, nil for an empty one.
func zeroless(v any) []byte {
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil
		}
	case []string:
		if len(x) == 0 {
			return nil
		}
	}
	return mustJSON(v)
}

// validateRelations checks builds_on, also_for and more_areas of one item.
func validateRelations(ws *State, it *Item) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: item %s: %s", ErrInvalid, it.ID, fmt.Sprintf(format, a...))
	}
	list := func(field string, ids []string, kind string, allowed ...string) error {
		if len(ids) == 0 {
			return nil
		}
		if !slices.Contains(allowed, it.Kind) {
			return bad("a %s has no %s", it.Kind, field)
		}
		for i, id := range ids {
			if x := ws.Item(id); x == nil || x.Kind != kind {
				return bad("%s %s is not a %s in space %q", field, id, kind, it.Space)
			}
			if slices.Contains(ids[:i], id) {
				return bad("%s lists %s twice", field, id)
			}
		}
		return nil
	}
	if err := list("more_areas", it.MoreAreas, KindArea, KindAction, KindProject, KindNote); err != nil {
		return err
	}
	if len(it.MoreAreas) > 0 && (it.Area == "" || slices.Contains(it.MoreAreas, it.Area)) {
		return bad("more_areas are the areas besides the first: area must be set and not repeated in it")
	}
	if err := list("also_for", it.AlsoFor, KindProject, KindAction, KindNote); err != nil {
		return err
	}
	if len(it.AlsoFor) > 0 && (it.Project == "" || slices.Contains(it.AlsoFor, it.Project)) {
		return bad("also_for are the projects besides the home project: project must be set and not repeated in it")
	}
	if err := list("builds_on", it.BuildsOn, KindProject, KindProject); err != nil {
		return err
	}
	if it.Kind != KindProject {
		return nil
	}
	if slices.Contains(it.BuildsOn, it.ID) {
		return bad("a project does not build on itself")
	}
	if reaches(ws, it.BuildsOn, it.ID, func(x *Item) []string { return x.BuildsOn }) {
		return bad("builds_on would create a cycle")
	}
	// A foundation is a project of its own, not a part: no project builds on
	// one of its ancestors or descendants. The tree changes for this project
	// and everything below it, so that is what is looked at.
	parent := func(x *Item) []string { return []string{x.Parent} }
	var below []*Item
	ws.Each(func(x *Item) {
		if x.Kind == KindProject && (x.ID == it.ID || reaches(ws, []string{x.Parent}, it.ID, parent)) {
			below = append(below, x)
		}
	})
	for _, x := range below {
		seen := map[string]bool{x.ID: true}
		for a := ws.Item(x.Parent); a != nil && !seen[a.ID]; a = ws.Item(a.Parent) {
			seen[a.ID] = true
			switch {
			case slices.Contains(x.BuildsOn, a.ID):
				return bad("project %s cannot build on %s, which it is a part of", x.ID, a.ID)
			case slices.Contains(a.BuildsOn, x.ID):
				return bad("project %s cannot build on %s, which is a part of it", a.ID, x.ID)
			}
		}
	}
	return nil
}

// newRefs checks what an op adds to builds_on, also_for and more_areas:
// nothing new may point at something in the trash. What was there before
// stays valid; a reference to something trashed later is ignored where it
// is shown and counted.
func newRefs(ws *State, before, after *Item) error {
	old := map[string]bool{}
	if before != nil {
		for _, l := range [][]string{before.BuildsOn, before.AlsoFor, before.MoreAreas} {
			for _, id := range l {
				old[id] = true
			}
		}
	}
	for _, f := range []struct {
		name string
		ids  []string
	}{{"builds_on", after.BuildsOn}, {"also_for", after.AlsoFor}, {"more_areas", after.MoreAreas}} {
		for _, id := range f.ids {
			if x := ws.Item(id); !old[id] && x != nil && x.State == StTrashed {
				return fmt.Errorf("%w: item %s: %s %s is in the trash", ErrInvalid, after.ID, f.name, id)
			}
		}
	}
	return nil
}
