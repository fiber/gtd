package core

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Taking back what an op did (DECISIONS 2026-12-03). The log says for every
// change what the field held before, so the way back is an op like any
// other: the same fields, set to what they were. It is the user's own op, it
// goes through Apply with every rule, and it stands in the log after the op
// it takes back, which stays.
//
// What can be taken back: a patch, a change of state, a new item (it goes
// to the trash) and a comment (it is deleted). A change is only taken back
// while the fields it set still hold what it set: if something changed them
// since, that later change is the one to take back first. A capture that
// became an action or a note does not become a capture again, a move
// between spaces has its own way back, and files are attached and removed
// by hand.

// Undo returns the op that takes back what op did, for the space as it is
// now. cur is the comment a comment op made, as it is now, or nil. The op
// is not applied: Apply decides whether it may be.
func Undo(st *State, op Op, cur *Comment) (Op, error) {
	back := Op{Via: op.Via, Type: op.Type, Item: op.Item}
	not := func(format string, a ...any) (Op, error) {
		return Op{}, fmt.Errorf("%w: op %s cannot be taken back: %s", ErrConflict, op.ID, fmt.Sprintf(format, a...))
	}
	switch op.Type {
	case OpComment:
		var c Comment
		if err := json.Unmarshal(op.Payload, &c); err != nil || c.ID == "" {
			return not("it names no comment")
		}
		if cur == nil || cur.ID != c.ID || cur.Deleted {
			return not("the comment is gone already")
		}
		back.Type, back.Payload = OpDeleteComment, mustJSON(map[string]string{"comment": c.ID})
		return back, nil
	case OpCreate:
		it := st.Item(op.Item)
		if it == nil || it.State == StTrashed {
			return not("the item is gone already")
		}
		back.Type, back.BaseRev = OpTransition, it.Rev
		back.Changes = []FieldChange{{Field: "state", Old: mustJSON(it.State), New: mustJSON(StTrashed)}}
		return back, nil
	case OpPatch, OpTransition:
		it := st.Item(op.Item)
		if it == nil {
			return not("the item is no longer here")
		}
		if len(op.Changes) == 0 {
			return not("it changed nothing")
		}
		now := fieldMap(it)
		for _, c := range op.Changes {
			if c.Field == "kind" {
				return not("what was clarified does not become a capture again")
			}
			has, err := canon(now[c.Field])
			if err != nil {
				return Op{}, err
			}
			set, err := canon(c.New)
			if err != nil {
				return Op{}, err
			}
			if !bytes.Equal(has, set) {
				return not("%s was changed again since", c.Field)
			}
			old, err := canon(c.Old)
			if err != nil {
				return Op{}, err
			}
			back.Changes = append(back.Changes, FieldChange{Field: c.Field, Old: set, New: old})
		}
		back.BaseRev = it.Rev
		return back, nil
	}
	return not("a %s has no way back from here", op.Type)
}
