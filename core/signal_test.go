package core

import (
	"reflect"
	"testing"
)

func TestSignalKey(t *testing.T) {
	for name, want := range map[string]string{
		"gerrit:5208": "gerrit:5208", " Gerrit:5208 ": "gerrit:5208", "ci:main/build-7": "ci:main/build-7", "jira:NET-12": "jira:net-12",
		"Kim": "", "The landlord": "", "re: the quote": "", "https://example.org/x": "", "gerrit:": "", ":5208": "", "gerrit: 5208": "", "5:x": "",
	} {
		key, ok := SignalKey(name)
		if ok != (want != "") || ok && key != want {
			t.Errorf("%q: %q %v, want %q", name, key, ok, want)
		}
	}
	if SignalSource("gerrit:5208") != "gerrit" {
		t.Error("source")
	}
}

func TestSignal(t *testing.T) {
	w := shared(t)
	add := func(it Item) {
		it.Kind = KindAction
		w.must(w.create("robin", it))
	}
	add(Item{ID: "review", Owner: "robin", State: StWaiting, WaitingOn: "gerrit:5208"})
	add(Item{ID: "also", Owner: "robin", State: StWaiting, WaitingOn: "Gerrit:5208"})
	add(Item{ID: "other", Owner: "robin", State: StWaiting, WaitingOn: "gerrit:77"})
	add(Item{ID: "person", Owner: "robin", State: StWaiting, WaitingOn: "Kim"})
	add(Item{ID: "danas", Owner: "dana", State: StWaiting, WaitingOn: "gerrit:5208"})
	add(Item{ID: "after", Owner: "robin", BlockedBy: []string{"review"}})
	add(Item{ID: "finished", Owner: "robin", State: StWaiting, WaitingOn: "gerrit:5208"})
	w.must(w.move("robin", "finished", StDone))

	if got, want := OpenSignals(w.st, "robin"), map[string]int{"gerrit:5208": 2, "gerrit:77": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("open: %v, want %v", got, want)
	}
	if ops := Signal(w.st, "robin", "gerrit:1", "merged"); len(ops) != 0 {
		t.Errorf("nothing waits for it: %v", ops)
	}
	if ops := Signal(w.st, "robin", "Kim", "said yes"); len(ops) != 0 {
		t.Errorf("a person is no signal: %v", ops)
	}
	ops := Signal(w.st, "robin", " GERRIT:5208", "gerrit:5208: merged")
	if len(ops) != 4 {
		t.Fatalf("two actions, a line and a move each: %d ops", len(ops))
	}
	for _, op := range ops {
		op.Actor = System
		if _, err := w.apply(op); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"review": StNext, "also": StNext, "other": StWaiting, "person": StWaiting, "danas": StWaiting, "after": StPlanned, "finished": StDone} {
		if got := w.state(id); got != want {
			t.Errorf("%s is %s, want %s", id, got, want)
		}
	}
	it := w.st.Items["review"]
	if it.WaitingOn != "" || it.UpdatedBy != System || !Resurfaced(it, "2026-11-19") {
		t.Errorf("it came back by the system, waiting for nothing: %+v", it)
	}
	said := 0
	for _, c := range w.cms {
		if c.Body == "gerrit:5208: merged" && c.Author == System && (c.Item == "review" || c.Item == "also") {
			said++
		}
	}
	if said != 2 {
		t.Errorf("the thread says what happened: %d of 2", said)
	}
	if got := OpenSignals(w.st, "robin"); len(got) != 1 {
		t.Errorf("open afterwards: %v", got)
	}
	if ops := Signal(w.st, "robin", "gerrit:5208", "again"); len(ops) != 0 {
		t.Errorf("reported twice: %v", ops)
	}
}
