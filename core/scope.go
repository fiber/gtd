package core

import "slices"

// AreaScope is what an agent bound to one area may see in the area's space
// (COLLAB §6): the item IDs, the area itself among them.
//
//   - the area's sub-areas, however deep, and what follows for each of them;
//   - the area's projects and their sub-projects, however deep;
//   - the actions and notes that are in the area themselves;
//   - the projects those belong to or count for, though the project is not
//     in the area: an action is read with its project;
//   - every action and note of all these projects: the project's notes and
//     the related actions come with an action;
//   - what an action in scope waits for and what waits for it, one step.
//
// Nothing else of the space, and nothing of any other space. Captures in the
// inbox belong to no area and are never in scope. An area that does not
// exist has an empty scope.
func AreaScope(st *State, area string) map[string]bool {
	in := map[string]bool{}
	if a := st.Item(area); a == nil || a.Kind != KindArea {
		return in
	}
	in[area] = true
	var all []*Item
	st.Each(func(it *Item) {
		if it.State != StTrashed {
			all = append(all, it)
		}
	})
	projects := map[string]bool{}
	for _, it := range all {
		switch {
		case it.Kind == KindArea && AreaWithin(st, it.ID, area):
			in[it.ID] = true // its sub-areas
		case it.Kind == KindProject && inAreaTree(st, it, area):
			projects[it.ID] = true
		case (it.Kind == KindAction || it.Kind == KindNote) && inAreaTree(st, it, area):
			in[it.ID] = true
			for _, p := range it.Projects() {
				projects[p] = true
			}
		}
	}
	// Sub-projects of the area's projects.
	for grew := true; grew; {
		grew = false
		for _, it := range all {
			if it.Kind == KindProject && projects[it.Parent] && !projects[it.ID] {
				projects[it.ID], grew = true, true
			}
		}
	}
	for _, it := range all {
		switch {
		case it.Kind == KindProject && projects[it.ID]:
			in[it.ID] = true
		case (it.Kind == KindAction || it.Kind == KindNote) && slices.ContainsFunc(it.Projects(), func(p string) bool { return projects[p] }):
			in[it.ID] = true
		}
	}
	var near []string
	for _, it := range all {
		if it.Kind != KindAction {
			continue
		}
		if in[it.ID] {
			near = append(near, it.BlockedBy...)
		} else if slices.ContainsFunc(it.BlockedBy, func(b string) bool { return in[b] }) {
			near = append(near, it.ID)
		}
	}
	for _, id := range near {
		if x := st.Item(id); x != nil && x.Kind == KindAction && x.State != StTrashed {
			in[id] = true
		}
	}
	return in
}
