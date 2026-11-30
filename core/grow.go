package core

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// What grows out of an action while working on it: a step that has to come
// first, a step that follows, a project around it, and giving it to someone.
// Each is a handful of ordinary ops of the user.

// StepBeside returns the ops that add an action before or after an existing
// one. The new action is the user's and belongs where the existing one
// does: same projects, same areas. With link, before makes the existing
// action wait for the new one, and after makes the new one wait for the
// existing one (the dependency rule then says which of them is planned).
// An action that is finished cannot wait and is not waited for: the step is
// then added without the dependency.
func StepBeside(st *State, of *Item, id, title, user string, before, link bool) ([]Op, error) {
	if of == nil || of.Kind != KindAction || of.State == StTrashed {
		return nil, fmt.Errorf("%w: a step is added before or after an action", ErrInvalid)
	}
	s, err := CleanStep(st, NewStep{Title: title})
	if err != nil {
		return nil, err
	}
	link = link && !resolved(of.State)
	it := Item{ID: id, Kind: KindAction, State: StNext, Title: s.Title, Owner: user,
		Project: of.Project, AlsoFor: live(st, of.AlsoFor, KindProject), Area: of.Area, MoreAreas: live(st, of.MoreAreas, KindArea)}
	if link && !before {
		it.BlockedBy = []string{of.ID}
	}
	ops := []Op{{Via: "web", Type: OpCreate, Item: it.ID, Payload: mustJSON(it)}}
	if link && before {
		c := FieldChange{Field: "blocked_by", New: mustJSON(append(slices.Clone(of.BlockedBy), it.ID))}
		if len(of.BlockedBy) > 0 {
			c.Old = mustJSON(of.BlockedBy)
		}
		ops = append(ops, Op{Via: "web", Type: OpPatch, Item: of.ID, BaseRev: of.Rev, Changes: []FieldChange{c}})
	}
	return ops, nil
}

// Chain returns the open actions tied to an action by "waits for", in either
// direction and over any number of steps, that have the same home project
// as it (or none, like it). The action itself comes first.
func Chain(st *State, of *Item) []*Item {
	seen := map[string]bool{of.ID: true}
	out := []*Item{of}
	for i := 0; i < len(out); i++ {
		cur := out[i]
		near := slices.Clone(cur.BlockedBy)
		near = append(near, dependents(st, cur.ID)...)
		sort.Strings(near)
		for _, id := range near {
			x := st.Item(id)
			if x == nil || seen[id] || x.Kind != KindAction || resolved(x.State) || x.Project != of.Project {
				continue
			}
			seen[id] = true
			out = append(out, x)
		}
	}
	return out
}

// ProjectAround returns the ops that make a project of an open action: a
// new active project with the action's title and areas, and the action with
// its chain (Chain) moved into it. If the action was in a project, the new
// one is a sub-project of that.
func ProjectAround(st *State, of *Item, id string) ([]Op, error) {
	if of == nil || of.Kind != KindAction || resolved(of.State) {
		return nil, fmt.Errorf("%w: a project is made of an open action", ErrInvalid)
	}
	p := Item{ID: id, Kind: KindProject, State: StActive, Title: of.Title, Parent: of.Project,
		Area: of.Area, MoreAreas: live(st, of.MoreAreas, KindArea)}
	ops := []Op{{Via: "web", Type: OpCreate, Item: p.ID, Payload: mustJSON(p)}}
	for _, x := range Chain(st, of) {
		c := FieldChange{Field: "project", New: mustJSON(p.ID)}
		if x.Project != "" {
			c.Old = mustJSON(x.Project)
		}
		ops = append(ops, Op{Via: "web", Type: OpPatch, Item: x.ID, BaseRev: x.Rev, Changes: []FieldChange{c}})
	}
	return ops, nil
}

// Delegate returns the ops that give an open action to someone, and says
// whether that someone is a member. A member of a shared space becomes its
// owner (the delegation rule records who gave it, and it shows on the
// giver's Waiting for list). Anyone else is a name: the action stays the
// user's and waits for them. The action's text and thread stay where they are.
func Delegate(st *State, of *Item, user, to string) (ops []Op, member bool, err error) {
	to = strings.TrimSpace(to)
	if of == nil || of.Kind != KindAction || resolved(of.State) {
		return nil, false, fmt.Errorf("%w: only an open action can be given to someone", ErrInvalid)
	}
	if to == "" || len(to) > 100 || strings.ContainsAny(to, "\r\n") || strings.EqualFold(to, user) {
		return nil, false, fmt.Errorf("%w: give it to someone else, by a name of 1 to 100 characters (%q)", ErrInvalid, to)
	}
	set := func(field, old, new string) Op {
		c := FieldChange{Field: field, New: mustJSON(new)}
		if old != "" {
			c.Old = mustJSON(old)
		}
		return Op{Via: "web", Type: OpPatch, Item: of.ID, BaseRev: of.Rev, Changes: []FieldChange{c}}
	}
	if st.Space.Kind == SpaceShared {
		for _, m := range st.Space.Members {
			if strings.EqualFold(m, to) {
				if m == of.Owner {
					return nil, true, fmt.Errorf("%w: item %s is %s's already", ErrConflict, of.ID, m)
				}
				return []Op{set("owner", of.Owner, m)}, true, nil
			}
		}
	}
	if to != of.WaitingOn {
		ops = append(ops, set("waiting_on", of.WaitingOn, to))
	}
	if of.State == StSomeday {
		ops = append(ops, Op{Via: "web", Type: OpTransition, Item: of.ID, BaseRev: of.Rev,
			Changes: []FieldChange{{Field: "state", Old: mustJSON(StSomeday), New: mustJSON(StWaiting)}}})
	}
	if len(ops) == 0 {
		return nil, false, fmt.Errorf("%w: item %s waits for %s already", ErrConflict, of.ID, to)
	}
	return ops, false, nil
}
