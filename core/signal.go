package core

import (
	"regexp"
	"sort"
	"strings"
)

// Signals: an action can wait for something outside gtd instead of for a
// person: a change in code review, a build, a ticket. Its "waiting for" then
// names a signal, "gerrit:5208": a source, a colon, and what the source
// calls it. A watcher outside gtd (a script with a token of scope "signal")
// reports when it is over, and the action becomes next again by a derived
// op, as with the dependency rule: the user set the rule up by naming the
// signal, the machine only says that it happened. gtd asks nobody: it holds
// no access to the source.

// ViaSignal marks the ops a reported signal causes.
const ViaSignal = "signal"

var signalRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}:[^\s/][^\s]{0,99}$`)

// SignalKey says whether a "waiting for" names a signal, and returns it as
// it is compared: lower case, without spaces around it.
func SignalKey(name string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	return key, signalRE.MatchString(key)
}

// SignalSource is the part before the colon: "gerrit".
func SignalSource(key string) string {
	source, _, _ := strings.Cut(key, ":")
	return source
}

// OpenSignals counts, per signal, the waiting actions of user in the space
// that wait for it.
func OpenSignals(st *State, user string) map[string]int {
	out := map[string]int{}
	st.Each(func(it *Item) {
		if key, ok := waitsForSignal(it, user); ok {
			out[key]++
		}
	})
	return out
}

func waitsForSignal(it *Item, user string) (string, bool) {
	if it.Kind != KindAction || it.State != StWaiting || it.Owner != user {
		return "", false
	}
	return SignalKey(it.WaitingOn)
}

// Signal returns the ops for a signal that is over: every action of user
// that waits for it gets a line in its thread saying what happened (said,
// the watcher's words) and becomes next. The caller applies them as the
// system actor. Nothing waits for it: no ops.
func Signal(st *State, user, key, said string) []Op {
	key, ok := SignalKey(key)
	if !ok {
		return nil
	}
	var hit []*Item
	st.Each(func(it *Item) {
		if k, ok := waitsForSignal(it, user); ok && k == key {
			hit = append(hit, it)
		}
	})
	sort.Slice(hit, func(i, j int) bool { return hit[i].ID < hit[j].ID })
	var ops []Op
	for _, it := range hit {
		ops = append(ops,
			Op{Via: ViaSignal, Type: OpComment, Item: it.ID, Payload: mustJSON(Comment{Body: said})},
			Op{Via: ViaSignal, Type: OpTransition, Item: it.ID, BaseRev: it.Rev,
				Changes: []FieldChange{{Field: "state", Old: mustJSON(StWaiting), New: mustJSON(StNext)}}})
	}
	return ops
}
