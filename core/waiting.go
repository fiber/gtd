package core

import "sort"

// waitRule keeps an action's state and its "waiting for" in step, so that
// naming who you wait for is enough (it used to leave the action among the
// next actions):
//
//   - a patch that names someone on a next action makes it waiting;
//   - a patch that clears the name on a waiting action makes it next again;
//   - a transition from waiting back to next clears the name.
//
// The change is added to the op, so the log still explains the whole state.
// An op that sets both itself is left alone.
func waitRule(cur *Item, op *Op) {
	if cur == nil || cur.Kind != KindAction {
		return
	}
	has := func(field string) *FieldChange {
		for i := range op.Changes {
			if op.Changes[i].Field == field {
				return &op.Changes[i]
			}
		}
		return nil
	}
	switch op.Type {
	case OpPatch:
		c := has("waiting_on")
		if c == nil || has("state") != nil {
			return
		}
		switch name := str(c.New); {
		case name != "" && cur.State == StNext:
			op.Changes = append(op.Changes, FieldChange{Field: "state", Old: mustJSON(StNext), New: mustJSON(StWaiting)})
		case name == "" && cur.WaitingOn != "" && cur.State == StWaiting:
			op.Changes = append(op.Changes, FieldChange{Field: "state", Old: mustJSON(StWaiting), New: mustJSON(StNext)})
		}
	case OpTransition:
		c := has("state")
		if c != nil && cur.State == StWaiting && str(c.New) == StNext && cur.WaitingOn != "" && has("waiting_on") == nil {
			op.Changes = append(op.Changes, FieldChange{Field: "waiting_on", Old: mustJSON(cur.WaitingOn)})
		}
	}
}

// fileRule keeps a note's state and its place in step, as waitRule does for
// waiting: a note that is given a project or an area is filed with that, and
// a filed note that loses both is unsorted again. "Unsorted" then means what
// it says: the note belongs nowhere yet. An op that sets the state itself is
// left alone, and so is an archived note.
func fileRule(cur *Item, op *Op) {
	if cur == nil || cur.Kind != KindNote || op.Type != OpPatch {
		return
	}
	project, area, touched := cur.Project, cur.Area, false
	for _, c := range op.Changes {
		switch c.Field {
		case "state":
			return
		case "project":
			project, touched = str(c.New), true
		case "area":
			area, touched = str(c.New), true
		}
	}
	if !touched {
		return
	}
	placed := project != "" || area != ""
	switch {
	case placed && cur.State == StUnsorted:
		op.Changes = append(op.Changes, FieldChange{Field: "state", Old: mustJSON(StUnsorted), New: mustJSON(StFiled)})
	case !placed && cur.State == StFiled && len(cur.MoreAreas) == 0 && len(cur.AlsoFor) == 0:
		op.Changes = append(op.Changes, FieldChange{Field: "state", Old: mustJSON(StFiled), New: mustJSON(StUnsorted)})
	}
}

// FileLoose returns the ops that file the notes that have a place and are
// still marked unsorted, from before fileRule existed.
func FileLoose(st *State) []Op {
	var loose []*Item
	st.Each(func(it *Item) {
		if it.Kind == KindNote && it.State == StUnsorted && (it.Project != "" || it.Area != "") {
			loose = append(loose, it)
		}
	})
	sort.Slice(loose, func(i, j int) bool { return loose[i].ID < loose[j].ID })
	ops := make([]Op, 0, len(loose))
	for _, it := range loose {
		ops = append(ops, Op{Via: "rule", Type: OpTransition, Item: it.ID, BaseRev: it.Rev,
			Changes: []FieldChange{{Field: "state", Old: mustJSON(StUnsorted), New: mustJSON(StFiled)}}})
	}
	return ops
}
