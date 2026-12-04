package core

import (
	"slices"
	"testing"
)

func TestTickle(t *testing.T) {
	w := shared(t)
	add := func(id, state, deferUntil string, blockedBy ...string) {
		w.must(w.create("robin", Item{ID: id, Kind: KindAction, State: state, DeferUntil: deferUntil, BlockedBy: blockedBy, Owner: "robin"}))
	}
	add("past", "", "2026-11-18")
	add("today", "", "2026-11-19")
	add("tomorrow", "", "2026-11-20")
	add("never", "", "")
	add("someday", StSomeday, "2026-11-01") // comes up in the Someday review instead
	add("waiting", StWaiting, "2026-11-10")
	add("finished", "", "2026-11-10")
	w.must(w.move("robin", "finished", StDone))
	w.must(w.create("robin", Item{ID: "note", Kind: KindNote, DeferUntil: "2026-11-19"}))
	w.must(w.create("robin", Item{ID: "proj", Kind: KindProject, DeferUntil: "2026-11-01"}))

	ops := Tickle(w.st, "2026-11-19", "23:59")
	var got []string
	for _, op := range ops {
		got = append(got, op.Item)
	}
	if want := []string{"note", "past", "proj", "today", "waiting"}; !slices.Equal(got, want) {
		t.Fatalf("tickled %v, want %v", got, want)
	}
	for _, op := range ops {
		op.Actor = System
		if _, err := w.apply(op); err != nil {
			t.Fatalf("tickler op on %s rejected: %v", op.Item, err)
		}
	}
	for _, id := range got {
		it := w.st.Items[id]
		if it.DeferUntil != "" || it.UpdatedBy != System || !Resurfaced(it, "2026-11-16") {
			t.Errorf("%s after the tickler: defer %q, updated by %s, resurfaced %v", id, it.DeferUntil, it.UpdatedBy, Resurfaced(it, "2026-11-16"))
		}
	}
	if w.st.Items["tomorrow"].DeferUntil != "2026-11-20" || w.st.Items["someday"].DeferUntil != "2026-11-01" || w.st.Items["finished"].DeferUntil == "" {
		t.Error("the tickler touched an item that is not due, is someday, or is finished")
	}
	// Nothing left to do today; one more tomorrow.
	if ops := Tickle(w.st, "2026-11-19", "23:59"); len(ops) != 0 {
		t.Errorf("a second run finds %d more", len(ops))
	}
	if ops := Tickle(w.st, "2026-11-20", "23:59"); len(ops) != 1 || ops[0].Item != "tomorrow" {
		t.Errorf("the next day: %+v", ops)
	}
	// "Resurfaced" lasts three days and is not the same as "unblocked".
	if Resurfaced(w.st.Items["past"], "2099-01-01") || Resurfaced(w.st.Items["never"], "2026-11-16") {
		t.Error("resurfaced is reported for an old or untouched item")
	}
	add("blocker", "", "")
	add("dep", "", "", "blocker")
	w.must(w.move("robin", "blocker", StDone))
	if dep := w.st.Items["dep"]; !Unblocked(dep, "2026-11-16") || Resurfaced(dep, "2026-11-16") {
		t.Error("an unblocked action should count as unblocked, not as resurfaced")
	}
	checkReplay(t, w)
}

// TestDeferTime: "not before" with a time of day. The action stays out of
// the working lists on its day until the tickler has seen the clock reach
// the time; a time without a date means today, and goes with its date.
func TestDeferTime(t *testing.T) {
	w := shared(t)
	w.must(w.create("robin", Item{ID: "call", Kind: KindAction, Title: "Call the office", Owner: "robin"}))
	patch := func(changes ...FieldChange) error {
		_, err := w.apply(Op{Actor: "robin", Type: OpPatch, Item: "call", BaseRev: w.st.Items["call"].Rev, Changes: changes})
		return err
	}
	it := func() *Item { return w.st.Items["call"] }
	// The world's clock stands on 2026-11-19.
	if err := patch(FieldChange{Field: "defer_time", New: mustJSON("14:30")}); err != nil || it().DeferUntil != "2026-11-19" || it().DeferTime != "14:30" {
		t.Fatalf("a time alone: %v, %q %q", err, it().DeferUntil, it().DeferTime)
	}
	if !Deferred(it(), "2026-11-19") || Deferred(it(), "2026-11-20") {
		t.Error("hidden on its day until the tickler clears it, and not after")
	}
	if ops := Tickle(w.st, "2026-11-19", "14:29"); len(ops) != 0 {
		t.Errorf("before its time: %v", ops)
	}
	ops := Tickle(w.st, "2026-11-19", "14:30")
	if len(ops) != 1 {
		t.Fatalf("at its time: %v", ops)
	}
	ops[0].Actor = System
	if _, err := w.apply(ops[0]); err != nil || it().DeferUntil != "" || it().DeferTime != "" || Deferred(it(), "2026-11-19") {
		t.Fatalf("the tickler: %v, %q %q", err, it().DeferUntil, it().DeferTime)
	}
	// Its owner is told that the time has come.
	if n := w.notes; len(n) == 0 || n[len(n)-1].Type != NoteTime || n[len(n)-1].User != "robin" || n[len(n)-1].Item != "call" {
		t.Errorf("the notice: %+v", n)
	}
	// The user takes the date away: the time goes with it.
	w.must(patch(FieldChange{Field: "defer_until", New: mustJSON("2026-12-10")}, FieldChange{Field: "defer_time", New: mustJSON("08:00")}))
	if err := patch(FieldChange{Field: "defer_until", Old: mustJSON("2026-12-10")}); err != nil || it().DeferTime != "" {
		t.Errorf("the date cleared: %v, time %q", err, it().DeferTime)
	}
	for _, bad := range []string{"25:00", "9:5", "noon"} {
		if err := patch(FieldChange{Field: "defer_time", New: mustJSON(bad)}); err == nil {
			t.Errorf("accepted the time %q", bad)
		}
	}
}
