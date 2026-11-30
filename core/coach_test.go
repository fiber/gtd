package core

import (
	"strings"
	"testing"
	"time"
)

func TestTitleHints(t *testing.T) {
	w := personal(t)
	w.must(w.create("robin", Item{ID: "p", Kind: KindProject, Title: "Kitchen renovated"}))
	w.must(w.create("robin", Item{ID: "q", Kind: KindProject, Title: "Call the plumber"}))
	w.must(w.create("robin", Item{ID: "qa", Kind: KindAction, Title: "call the plumber", Project: "q"}))
	for _, c := range []struct {
		it   Item
		want string
	}{
		{Item{Kind: KindAction, Title: "Call the plumber about the quote"}, ""},
		{Item{Kind: KindAction, Title: "Kitchen"}, "one_word"},
		{Item{Kind: KindAction, Title: "Küche"}, "one_word"},
		{Item{Kind: KindAction, Title: "kitchen Renovated", Project: "p"}, "same_as_project"},
		{Item{Kind: KindAction, Title: "Call Kim and book the room"}, "two_steps"},
		{Item{Kind: KindAction, Title: "Kim anrufen und Raum buchen"}, "two_steps"},
		{Item{Kind: KindAction, Title: "Order sand & gravel"}, "two_steps"},
		{Item{Kind: KindAction, Title: "Ask about the brand of the oven"}, ""},
		{Item{Kind: KindAction, Title: "Which provider?"}, "question"},
		{Item{Kind: KindAction, Title: "Why?"}, "one_word question"},
		{Item{Kind: KindProject, Title: "Garden"}, "one_word"},
		{Item{Kind: KindProject, Title: "Tools and machines sold"}, ""},
		{Item{Kind: KindNote, Title: "Kitchen"}, ""},
	} {
		c.it.ID = "x"
		if got := strings.Join(TitleHints(w.st, &c.it), " "); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.it.Kind, c.it.Title, got, c.want)
		}
	}
	if got := strings.Join(TitleHints(w.st, w.st.Items["q"]), " "); got != "like_action" {
		t.Errorf("a project named like its action: %q", got)
	}
	w.must(w.move("robin", "qa", StDone))
	if got := TitleHints(w.st, w.st.Items["q"]); len(got) != 0 {
		t.Errorf("after the action is done: %v", got)
	}
	if got := TitleHints(w.st, w.st.Items["qa"]); len(got) != 0 {
		t.Errorf("a finished action gets hints: %v", got)
	}
}

func TestOldInbox(t *testing.T) {
	w := personal(t)
	w.must(w.create("robin", Item{ID: "c1", Kind: KindCapture, Title: "a"}))
	w.must(w.create("robin", Item{ID: "a1", Kind: KindAction, Title: "b"}))
	for today, want := range map[string]int{"2026-11-19": 0, "2026-11-21": 0, "2026-11-22": 1} {
		if got := OldInbox(w.st, today); got != want {
			t.Errorf("on %s: %d, want %d", today, got, want)
		}
	}
}

func TestFinished(t *testing.T) {
	w := personal(t)
	w.must(w.create("robin", Item{ID: "p", Kind: KindProject, Title: "p"}))
	for _, id := range []string{"a", "b", "c", "d", "n"} {
		kind := KindAction
		if id == "n" {
			kind = KindNote
		}
		w.must(w.create("robin", Item{ID: id, Kind: kind, Title: id}))
	}
	w.must(w.move("robin", "a", StDone))
	w.must(w.move("robin", "b", StDone))
	w.must(w.move("robin", "b", StNext)) // reopened: not finished
	w.must(w.move("robin", "c", StDropped))
	w.must(w.move("robin", "d", StDone))
	w.must(w.move("robin", "d", StNext))
	w.must(w.move("robin", "d", StDone)) // finished twice: listed once, at the last time
	w.must(w.move("robin", "p", StDone))
	w.must(w.move("robin", "n", StArchived))
	w.must(w.patch("robin", "a", "title", "a, touched later")) // does not move the date
	day := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	var got []string
	for _, c := range Finished(w.st, w.log, day, day.Add(24*time.Hour)) {
		got = append(got, c.Item.ID+"/"+c.Item.State+"/"+c.By)
	}
	if want := "p/done/robin d/done/robin c/dropped/robin a/done/robin"; strings.Join(got, " ") != want {
		t.Errorf("got  %v\nwant %s", got, want)
	}
	doneA := Finished(w.st, w.log, day, day.Add(24*time.Hour))[3].At
	if n := len(Finished(w.st, w.log, doneA.Add(time.Second), day.Add(24*time.Hour))); n != 3 {
		t.Errorf("from just after a was done: %d, want 3", n)
	}
	if n := len(Finished(w.st, w.log, day.Add(-48*time.Hour), day)); n != 0 {
		t.Errorf("the days before: %d", n)
	}
}
