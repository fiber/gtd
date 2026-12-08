package core

// Hand-over to a linked server. An action given to someone on another gtd
// server stays here, waiting; over there it is a capture in that person's
// inbox, theirs to organize. The two copies share nothing but their thread
// and the outcome: what is written on one is added to the other, and when
// the copy is closed or handed back, the origin is told.
//
// What arrives from the other server is a comment (op via ViaLink) that
// names the link it came from. It never changes the item: machines only
// suggest (invariant 2). Its owner is told in "From others".

// ViaLink marks an op that a linked server caused. Only the server sets it.
const ViaLink = "link"

// ViaHandover is the source of a capture that another server handed over:
// Source.Ref is "<link name>:<the item's ID over there>".
const ViaHandover = "handover"

// ViaSent is the source of a capture another user of the same server put
// straight into this one's inbox: Source.Ref is "@<their user id>". Unlike a
// hand-over it is tied to nothing on the sender's side.
const ViaSent = "sent"

// Outcomes of a handed-over item, as told to the server it came from.
const (
	OutcomeDone       = "done"
	OutcomeDropped    = "dropped" // dropped or trashed
	OutcomeHandedBack = "handed_back"
	OutcomeReopened   = "reopened"
)

// Notification types for what arrives from a linked server. A hand-back
// uses NoteHandedBack.
const (
	NoteLinkComment  = "link_comment"
	NoteLinkDone     = "link_done"
	NoteLinkDropped  = "link_dropped"
	NoteLinkReopened = "link_reopened"
)

// HandoverOutcome says what the other server is told when a handed-over
// item is in state and reported was the last thing it was told ("" for
// nothing yet). It returns "" if there is nothing new to tell.
func HandoverOutcome(reported, state string) string {
	now := ""
	switch state {
	case StDone:
		now = OutcomeDone
	case StDropped, StTrashed:
		now = OutcomeDropped
	}
	was := reported
	switch was {
	case OutcomeReopened:
		was = ""
	case OutcomeHandedBack:
		was = OutcomeDropped
	}
	switch {
	case now == was:
		return ""
	case now == "":
		return OutcomeReopened
	}
	return now
}

// linkComment checks and completes a comment for the op it comes with. Only
// an op from a linked server may say where a comment came from and carry an
// outcome; from anyone else both are removed. An outcome needs no text.
func linkComment(c *Comment, via string) bool {
	if via != ViaLink {
		c.Agent = "" // only a linked server says who wrote a line over there
	}
	if via != ViaMCP {
		c.Answers = false // only an agent answers a question put to an agent
	}
	if via == ViaMCP {
		c.Outcome = ""
		return agentComment(c) // From names the agent (agent.go)
	}
	if via != ViaLink {
		// A person's own comment. Under the key of a decision it may be the
		// verdict (agent.go); it carries no other status.
		if c.From, c.Outcome = "", ""; c.Status != Decided || c.Topic == "" {
			c.Status = ""
		}
		return c.Topic == "" || ValidTopic(c.Topic)
	}
	c.Status, c.Topic = "", ""
	if c.Agent != "" && !ValidAgentName(c.Agent) {
		return false
	}
	switch c.Outcome {
	case "", OutcomeDone, OutcomeDropped, OutcomeHandedBack, OutcomeReopened:
		return c.From != ""
	}
	return false
}

// notifyLink tells the user whose link it is that something arrived.
func notifyLink(res *Result, c *Comment, op Op) {
	if op.Via != ViaLink {
		return
	}
	typ := map[string]string{OutcomeDone: NoteLinkDone, OutcomeDropped: NoteLinkDropped,
		OutcomeHandedBack: NoteHandedBack, OutcomeReopened: NoteLinkReopened}[c.Outcome]
	if typ == "" {
		typ = NoteLinkComment
	}
	res.Notifications = append(res.Notifications, Notification{V: Version, User: op.Actor, Type: typ,
		Space: op.Space, Item: c.Item, Comment: c.ID, From: c.From, TS: op.TS})
}
