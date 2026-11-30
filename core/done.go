package core

import (
	"sort"
	"time"
)

// Closed is an action or project that was finished: when, by whom, and
// whether it was done or dropped (the item's state).
type Closed struct {
	Item *Item
	At   time.Time
	By   string
}

// Finished returns the actions and projects of a space that were done or
// dropped in [from, to) and still are, newest first. ops are the space's
// ops, oldest first, reaching back at least to from: the moment something
// was finished is the last op that took it there, not the last time it was
// touched. What was reopened since is not listed; what was finished, reopened
// and finished again is listed once, at the last time.
func Finished(st *State, ops []Op, from, to time.Time) []Closed {
	last := map[string]Closed{}
	for _, op := range ops {
		if op.Type != OpTransition {
			continue
		}
		for _, c := range op.Changes {
			if c.Field != "state" {
				continue
			}
			if resolved(str(c.New)) && str(c.New) != StTrashed {
				last[op.Item] = Closed{At: op.TS, By: op.Actor}
			} else {
				delete(last, op.Item)
			}
		}
	}
	var out []Closed
	for id, c := range last {
		it := st.Item(id)
		if it == nil || (it.Kind != KindAction && it.Kind != KindProject) || (it.State != StDone && it.State != StDropped) ||
			c.At.Before(from) || !c.At.Before(to) {
			continue
		}
		c.Item = it
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].Item.ID < out[j].Item.ID
	})
	return out
}
