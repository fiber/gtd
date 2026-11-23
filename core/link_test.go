package core

import (
	"slices"
	"testing"
)

// TestHandoverOutcome: what the other server is told, given what it was told
// last and the state the copy is in now.
func TestHandoverOutcome(t *testing.T) {
	for _, c := range []struct{ reported, state, want string }{
		{"", StInbox, ""},
		{"", StNext, ""},
		{"", StWaiting, ""},
		{"", StFiled, ""}, // kept as reference: still open for the one who waits
		{"", StDone, OutcomeDone},
		{"", StDropped, OutcomeDropped},
		{"", StTrashed, OutcomeDropped},
		{OutcomeDone, StDone, ""},
		{OutcomeDone, StNext, OutcomeReopened},
		{OutcomeDone, StDropped, OutcomeDropped},
		{OutcomeDropped, StTrashed, ""},
		{OutcomeDropped, StDone, OutcomeDone},
		{OutcomeHandedBack, StDropped, ""}, // the hand-back already said so
		{OutcomeHandedBack, StTrashed, ""},
		{OutcomeHandedBack, StNext, OutcomeReopened},
		{OutcomeReopened, StNext, ""},
		{OutcomeReopened, StDone, OutcomeDone},
	} {
		if got := HandoverOutcome(c.reported, c.state); got != c.want {
			t.Errorf("told %q, now %s: %q, want %q", c.reported, c.state, got, c.want)
		}
	}
}

// TestLinkComments: only an op from a linked server may say where a comment
// came from and carry an outcome. Such a comment tells its owner and changes
// nothing else.
func TestLinkComments(t *testing.T) {
	for _, c := range []struct {
		name    string
		via     string
		comment Comment
		ok      bool
		from    string
		outcome string
		notes   []string
	}{
		{"a comment of the user", "web", Comment{Body: "any news?"}, true, "", "", nil},
		{"a client cannot claim a link", "web", Comment{Body: "x", From: "work", Outcome: OutcomeDone}, true, "", "", nil},
		{"an outcome without text is empty for a client", "web", Comment{Outcome: OutcomeDone}, false, "", "", nil},
		{"a comment from the link", ViaLink, Comment{Body: "on it", From: "work"}, true, "work", "", []string{"link_comment:a>robin"}},
		{"done over there", ViaLink, Comment{From: "work", Outcome: OutcomeDone}, true, "work", OutcomeDone, []string{"link_done:a>robin"}},
		{"dropped over there", ViaLink, Comment{From: "work", Outcome: OutcomeDropped}, true, "work", OutcomeDropped, []string{"link_dropped:a>robin"}},
		{"reopened over there", ViaLink, Comment{From: "work", Outcome: OutcomeReopened}, true, "work", OutcomeReopened, []string{"link_reopened:a>robin"}},
		{"handed back with a reason", ViaLink, Comment{Body: "no time", From: "work", Outcome: OutcomeHandedBack}, true, "work", OutcomeHandedBack, []string{"handed_back:a>robin"}},
		{"from a link without its name", ViaLink, Comment{Body: "x"}, false, "", "", nil},
		{"an unknown outcome", ViaLink, Comment{Body: "x", From: "work", Outcome: "exploded"}, false, "", "", nil},
		{"from the link, with nothing in it", ViaLink, Comment{From: "work"}, false, "", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := personal(t)
			w.must(w.create("robin", Item{ID: "a", Kind: KindAction, State: StWaiting, WaitingOn: "work"}))
			c.comment.ID = "c1"
			_, err := w.apply(Op{Actor: "robin", Via: c.via, Type: OpComment, Item: "a", Payload: mustJSON(c.comment)})
			if (err == nil) != c.ok {
				t.Fatalf("err %v, want ok=%v", err, c.ok)
			}
			if !c.ok {
				return
			}
			got := w.cms["c1"]
			if got.From != c.from || got.Outcome != c.outcome {
				t.Errorf("from %q outcome %q, want %q %q", got.From, got.Outcome, c.from, c.outcome)
			}
			if notes := w.noteList(); !slices.Equal(notes, c.notes) {
				t.Errorf("notifications %v, want %v", notes, c.notes)
			}
			// The item itself is as it was: an outcome only suggests.
			if it := w.st.Items["a"]; it.State != StWaiting || it.WaitingOn != "work" || it.Rev != 1 {
				t.Errorf("the item changed: %+v", it)
			}
			checkReplay(t, w)
		})
	}
}
