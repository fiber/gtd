package core

import (
	"fmt"
	"regexp"
	"slices"
)

// Sharing one item with people outside its space (DECISIONS 2026-12-04, the
// owner's exception to the isolation of spaces): the item names its viewers.
// A viewer sees that item, its text, its files and its thread, and may write
// in the thread, also the verdict of a decision an agent asked for. They
// change nothing else, and see nothing else of the space: not what is in a
// shared project, not what the item links to.

// MaxViewers is how many people one item can be shared with.
const MaxViewers = 20

// Notices of sharing.
const (
	NoteShared        = "shared"         // an item was shared with the user
	NoteSharedComment = "shared_comment" // someone wrote in the thread of a shared item
	NoteMention       = "mention"        // someone named the user in a thread entry they can see
	NoteSharedUpdate  = "shared_update"  // the title or text of an item shared with the user was changed
)

// Shareable says whether an item is of a kind that can be shared: something
// to do, or a note. Captures are not yet anything; areas are places.
func Shareable(it *Item) bool {
	return it.Kind == KindAction || it.Kind == KindProject || it.Kind == KindNote
}

// CanView says whether user, who need not be a member of the item's space,
// may see the item and write in its thread: they are named on it, and it
// may be shared at all. What is marked "no sharing", is confidential or
// lies in the trash is seen by nobody from outside, whoever was named.
func CanView(st *State, it *Item, user string) bool {
	return it != nil && user != "" && slices.Contains(it.Viewers, user) && Shareable(it) &&
		it.State != StTrashed && !Locked(st, it) && Effective(st, it).Allows(ExitShare)
}

// MaxReleased is how many thread entries of viewers one item can release
// for assistants.
const MaxReleased = 200

// AgentMaySee says whether an assistant or agent is shown a thread entry:
// everything but what a viewer wrote, unless someone of the space released
// that entry (Item.AgentSees).
func AgentMaySee(it *Item, c *Comment) bool {
	return !c.Viewer || slices.Contains(it.AgentSees, c.ID)
}

// validViewers checks the list an item carries.
func validViewers(it *Item) error {
	if len(it.AgentSees) > MaxReleased {
		return fmt.Errorf("%d thread entries released for assistants, at most %d", len(it.AgentSees), MaxReleased)
	}
	for i, id := range it.AgentSees {
		if id == "" || len(id) > 64 || slices.Contains(it.AgentSees[:i], id) {
			return fmt.Errorf("agent_sees: %q is no comment id, or is named twice", id)
		}
	}
	if len(it.Viewers) == 0 {
		return nil
	}
	if !Shareable(it) {
		return fmt.Errorf("a %s cannot be shared", it.Kind)
	}
	if len(it.Viewers) > MaxViewers {
		return fmt.Errorf("shared with %d people, at most %d", len(it.Viewers), MaxViewers)
	}
	for i, u := range it.Viewers {
		if !ValidID(u) || slices.Contains(it.Viewers[:i], u) {
			return fmt.Errorf("viewers: %q is no user id, or is named twice", u)
		}
	}
	return nil
}

// notifyShared tells the people an item was just shared with.
func notifyShared(res *Result, before, after *Item, op Op) {
	if before == nil {
		return
	}
	for _, u := range after.Viewers {
		if !slices.Contains(before.Viewers, u) && u != op.Actor {
			res.Notifications = append(res.Notifications, Notification{V: Version, User: u, Type: NoteShared,
				Space: op.Space, Item: after.ID, From: "@" + op.Actor, TS: op.TS})
		}
	}
}

// notifySharedUpdate tells the people an item is shared with that its title
// or its text was changed. Not those it was only just shared with: they are
// told that.
func notifySharedUpdate(res *Result, before, after *Item, op Op) {
	if before == nil || len(after.Viewers) == 0 || before.Title == after.Title && before.Body == after.Body {
		return
	}
	for _, u := range after.Viewers {
		if u != op.Actor && slices.Contains(before.Viewers, u) {
			res.Notifications = append(res.Notifications, Notification{V: Version, User: u, Type: NoteSharedUpdate,
				Space: op.Space, Item: after.ID, From: "@" + op.Actor, TS: op.TS})
		}
	}
}

// notifySharedComment tells the others on a shared item that someone wrote
// in its thread: the viewers when it was someone of the space, and whose
// item it is when it was a viewer. Whose it is: the member of a personal
// space, in a shared one the owner, or who made it.
func notifySharedComment(ws *State, res *Result, c *Comment, op Op) {
	it := ws.Item(c.Item)
	if it == nil || len(it.Viewers) == 0 {
		return
	}
	to := slices.Clone(it.Viewers)
	if h := Holder(ws.Space, it); h != "" && !ws.Space.HasMember(op.Actor) {
		to = append(to, h)
	}
	for i, u := range to {
		if slices.Contains(c.Mentions, u) {
			continue // told already, as mentioned
		}
		if u == op.Actor || slices.Contains(to[:i], u) || !(ws.Space.HasMember(u) || CanView(ws, it, u)) {
			continue
		}
		res.Notifications = append(res.Notifications, Notification{V: Version, User: u, Type: NoteSharedComment,
			Space: op.Space, Item: it.ID, Comment: c.ID, From: "@" + op.Actor, TS: op.TS})
	}
}

// Holder is whose item it is for the people it is shared with: the member
// of a personal space; in a shared one its owner, or who made it.
func Holder(sp *Space, it *Item) string {
	switch {
	case sp.Kind == SpacePersonal && len(sp.Members) > 0:
		return sp.Members[0]
	case it.Owner != "":
		return it.Owner
	}
	return it.Source.By
}

// reMention is the token a picker puts into a text for a person (SPEC §3.3).
var reMention = regexp.MustCompile(`@\[user:([a-z0-9-]{1,64})\]`)

// MentionedIn lists the users a text names by token, in order.
func MentionedIn(text string) []string {
	var out []string
	for _, m := range reMention.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// notifyMentions tells everyone a thread entry names (Comment.Mentions:
// only people who can see the item).
func notifyMentions(res *Result, c *Comment, op Op) {
	for _, u := range c.Mentions {
		res.Notifications = append(res.Notifications, Notification{V: Version, User: u, Type: NoteMention,
			Space: op.Space, Item: c.Item, Comment: c.ID, From: "@" + op.Actor, TS: op.TS})
	}
}
