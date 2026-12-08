package core

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Work an agent does for a user. An agent is a program acting with one of
// the user's tokens: a session that reports through MCP, or the runner at
// the other end of a link an action was handed to (link.go). Like every
// machine it only suggests (invariant 2): what it says arrives as a capture
// and as comments, and no state changes by it. The user sees in one list
// which of that work waits for them (AgentState, SortAgentRuns).

// ViaMCP marks an op made through the MCP endpoint with a user's token.
const ViaMCP = "mcp"

// What an agent says about its work in a report (Comment.Status).
const (
	AgentWorking  = "working"
	AgentNeedsYou = "needs_you" // it cannot go on without the user
	// AgentBlocked is never reported: the work is blocked while tasks the
	// agent put into the user's inbox for it are open (Needs), and nothing
	// else is asked of the user on the task itself.
	AgentBlocked = "blocked"
	// AgentQueued is never reported either: an action the user set to wait
	// for an agent, on which that agent has not said a word yet (AgentGiven).
	AgentQueued = "queued"
	AgentDone   = "done" // finished: the user looks at the result
	AgentFailed = "failed"
)

// A decision an agent's work needs from the user (Decisions). The agent
// asks under a key; the user asks back or decides under the same key.
const (
	AgentAsks = "question" // an agent's comment: a decision it needs, or more about one
	Decided   = "decided"  // the user's comment: the verdict
)

// ValidTopic says whether s can be the key of a decision: up to 40 of
// a-z, 0-9, - and _, starting with a letter or digit.
func ValidTopic(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// Decision is one decision of an agent's work, as the item's thread tells it.
type Decision struct {
	Key     string
	Entries []*Comment // the question, what was asked back and answered, the verdict; oldest first
	Verdict *Comment   // the user's verdict, while it holds
	// Waits: the last word is the agent's, so it is the user's turn.
	Waits bool
}

// Open says whether the decision is still to be made.
func (d Decision) Open() bool { return d.Verdict == nil }

// Decisions reads the decisions out of a thread (oldest first), in the
// order they were first asked. A decision begins with an agent's comment
// under a key. The user's comments under that key are questions back,
// until one is the verdict; if the agent asks under the key again after
// that, the decision is open again.
func Decisions(thread []*Comment) []Decision {
	var out []Decision
	at := map[string]int{}
	for _, c := range thread {
		if c.Deleted || c.Topic == "" {
			continue
		}
		i, known := at[c.Topic]
		if c.Viewer {
			// A proposal of someone the item is shared with: listed under
			// the decision, and it neither decides nor asks back. That is
			// for someone of the space to send.
			if known {
				out[i].Entries = append(out[i].Entries, c)
			}
			continue
		}
		agent := c.From != ""
		if !known {
			if !agent {
				continue // nobody asked
			}
			i = len(out)
			at[c.Topic] = i
			out = append(out, Decision{Key: c.Topic})
		}
		d := &out[i]
		d.Entries = append(d.Entries, c)
		switch {
		case agent:
			d.Verdict, d.Waits = nil, true
		case c.Status == Decided:
			d.Verdict, d.Waits = c, false
		default:
			d.Waits = false
		}
	}
	return out
}

// Notification types for an agent's report.
const (
	NoteAgentNeedsYou = "agent_needs_you"
	NoteAgentDone     = "agent_done"
	NoteAgentFailed   = "agent_failed"
	NoteAgentAnswered = "agent_answered" // an agent answered a question put to it by name
)

const maxAgentName = 60

// AgentRef is the Source.Ref of the capture an agent session's reports
// belong to: every later report of that session finds it by this.
func AgentRef(agent, session string) string { return "agent:" + agent + ":" + session }

// AgentOf returns the agent named in a source made by AgentRef, or "".
func AgentOf(src Source) string {
	rest, ok := strings.CutPrefix(src.Ref, "agent:")
	if src.Via != ViaMCP || !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, ":")
	return name
}

// ValidAgentName says whether s can name an agent: short, one line, and
// without the colon that separates it from the session in AgentRef.
func ValidAgentName(s string) bool {
	return s != "" && len(s) <= maxAgentName && s == strings.TrimSpace(s) && !strings.ContainsAny(s, ":\n\r\t\x00")
}

// SameAgent says whether two spellings name the same agent: upper and lower
// case, spaces, hyphens, underscores and dots do not tell agents apart, so
// that "Claude Code" (a token's label), "claude-code" (what the agent calls
// itself) and "claude_code" are one.
func SameAgent(a, b string) bool {
	key := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == ' ' || r == '-' || r == '_' || r == '.' {
				return -1
			}
			return unicode.ToLower(r)
		}, s)
	}
	return a != "" && b != "" && key(a) == key(b)
}

// CameBack says whether what the user waits for has come back to them, as the
// item's thread (oldest first) tells it: AgentDone when the other side is
// through with it, AgentFailed when it dropped it or failed, AgentNeedsYou
// when it handed it back or asks, and "" while it is still with them. The
// other side is a linked server (the outcome of the copy there) or an agent
// (its report). That the copy there is closed holds until it is open again.
// Anything else, a hand-back or an agent's report, holds until the user
// writes back or the agent says more (reports work, or adds a line without
// a status: "in review now"): then it is with them again.
func CameBack(thread []*Comment) (what string, at time.Time) {
	closed := false // the copy on a linked server is closed: no answer reopens it
	set := func(w string, c *Comment, l bool) {
		if what != w {
			at = c.TS
		}
		what, closed = w, l && (w == AgentDone || w == AgentFailed)
	}
	for _, c := range thread {
		switch {
		case c.Deleted, c.Viewer:
		case c.Outcome != "":
			set(map[string]string{OutcomeDone: AgentDone, OutcomeDropped: AgentFailed, OutcomeHandedBack: AgentNeedsYou}[c.Outcome], c, true)
		case c.From == "":
			if !closed {
				set("", c, false) // the user answered
			}
		case c.Status == AgentDone, c.Status == AgentFailed, c.Status == AgentNeedsYou:
			set(c.Status, c, false)
		case c.Status == AgentAsks:
			set(AgentNeedsYou, c, false)
		case c.Status == AgentWorking:
			set("", c, false)
		case c.Status == "" && !closed:
			set("", c, false) // it said more: not through after all
		}
	}
	if what == "" {
		at = time.Time{}
	}
	return what, at
}

// NeedsUser says whether an agent still waits for the user on this item, as
// its thread (oldest first) tells it: its last word was a question or a
// hand-back and the user has not written since, or a decision it waits for
// is open. A closed or trashed item needs nobody.
func NeedsUser(it *Item, thread []*Comment) bool {
	if resolved(it.State) || it.State == StTrashed {
		return false
	}
	if what, _ := CameBack(thread); what == AgentNeedsYou {
		return true
	}
	for _, d := range Decisions(thread) {
		if d.Open() && d.Waits {
			return true
		}
	}
	return false
}

// agentComment checks a comment that came through MCP: it may name the
// agent that wrote it, and with that carry one of the known statuses.
func agentComment(c *Comment) bool {
	if c.From != "" && !ValidAgentName(c.From) {
		return false
	}
	if c.Answers && c.From == "" {
		return false
	}
	if c.Topic != "" && !ValidTopic(c.Topic) {
		return false
	}
	switch c.Status {
	case "":
		return true
	case AgentWorking, AgentNeedsYou, AgentDone, AgentFailed:
		return c.From != ""
	case AgentAsks:
		return c.From != "" && c.Topic != ""
	}
	return false
}

// notifyAgent tells the user whose token it was that their agent needs
// them, is done or failed. That it works is no news.
func notifyAgent(res *Result, c *Comment, op Op) {
	typ := map[string]string{AgentNeedsYou: NoteAgentNeedsYou, AgentAsks: NoteAgentNeedsYou, AgentDone: NoteAgentDone, AgentFailed: NoteAgentFailed}[c.Status]
	if typ == "" && c.Answers {
		typ = NoteAgentAnswered // an answer with a status is told as that status
	}
	if op.Via != ViaMCP || typ == "" {
		return
	}
	res.Notifications = append(res.Notifications, Notification{V: Version, User: op.Actor, Type: typ,
		Space: op.Space, Item: c.Item, Comment: c.ID, From: c.From, TS: op.TS})
}

// AgentRun is one piece of work an agent does for a user, as its thread
// tells it.
type AgentRun struct {
	Item   *Item
	Agent  string
	Status string    // AgentWorking, AgentNeedsYou, AgentDone or AgentFailed
	Line   string    // the first line of the agent's latest report
	At     time.Time // when the agent last reported
	Since  time.Time // since when the work has been in this status
	Open   int       // decisions that are still to be made
}

// AgentState reads what an agent's work on an item is at, from the item's
// thread (oldest first). link names the agent's link if the item was handed
// over to one; an item that came from an MCP session needs none. ok is false
// if the item is no agent's work, or the user has closed it.
//
// A report sets the status. From a link, where the agent's runner speaks the
// words of a hand-over, "handed back" is a question to the user, "done" is
// done and "dropped" a failure. When the user writes after a report, the
// agent has its answer and the work counts as going on.
func AgentState(it *Item, thread []*Comment, link string) (run AgentRun, ok bool) {
	agent := AgentOf(it.Source)
	if link != "" {
		agent = link
	}
	if agent == "" || resolved(it.State) || it.State == StTrashed {
		return run, false
	}
	run = AgentRun{Item: it, Agent: agent, Status: AgentWorking, Since: it.Created}
	set := func(status string, ts time.Time) {
		if run.Status != status {
			run.Status, run.Since = status, ts
		}
	}
	for _, c := range thread {
		if c.Deleted || c.Viewer {
			continue
		}
		status := ""
		switch {
		case c.From == "":
			set(AgentWorking, c.TS) // the user answered
			continue
		case link != "" && c.From == link:
			status = map[string]string{OutcomeHandedBack: AgentNeedsYou, OutcomeDone: AgentDone,
				OutcomeDropped: AgentFailed, OutcomeReopened: AgentWorking}[c.Outcome]
		case link == "" && c.Outcome == "":
			status = c.Status
			run.Agent = c.From
		default:
			continue // from another link: not this agent's
		}
		if line := firstLine(c.Body); line != "" {
			run.Line = line
		}
		run.At = c.TS
		if status == "" {
			status = AgentWorking // it said something, without saying where it stands
		}
		if status == AgentAsks {
			status = AgentNeedsYou
		}
		set(status, c.TS)
	}
	// A decision the agent still waits for keeps the work with the user,
	// whatever was said about another one since.
	waits := false
	for _, d := range Decisions(thread) {
		if !d.Open() {
			continue
		}
		run.Open++
		if d.Waits && !waits && run.Status == AgentWorking {
			waits = true
			set(AgentNeedsYou, d.Entries[len(d.Entries)-1].TS)
		}
	}
	return run, true
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	r := []rune(strings.TrimSpace(line))
	if len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return string(r)
}

var agentRank = []string{AgentNeedsYou, AgentFailed, AgentDone, AgentBlocked, AgentWorking, AgentQueued}

// SortAgentRuns orders agent work by what it asks of the user: questions
// first, then failures, then finished work to look at, each oldest first,
// and last what is still running, the latest report first.
func SortAgentRuns(runs []AgentRun) {
	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runs[i], runs[j]
		ra, rb := slices.Index(agentRank, a.Status), slices.Index(agentRank, b.Status)
		switch {
		case ra != rb:
			return ra < rb
		case a.Status == AgentQueued && !a.Since.Equal(b.Since):
			return a.Since.After(b.Since) // what was given last comes first
		case a.Status == AgentWorking && !a.At.Equal(b.At):
			return a.At.After(b.At)
		case a.Status != AgentWorking && !a.Since.Equal(b.Since):
			return a.Since.Before(b.Since)
		}
		return a.Item.ID < b.Item.ID
	})
}

// Need is one task an agent's work waits for: an item the agent put into
// the user's inbox with NeededFor, wherever the user has filed it since.
type Need struct {
	Item *Item
	// State is how it stands for the agent: NeedOpen while it is still to
	// be done, NeedDone, or NeedDropped when the user dropped or trashed it:
	// then it will not happen, and the agent has to do without.
	State string
}

const (
	NeedOpen    = "open"
	NeedDone    = "done"
	NeedDropped = "dropped"
)

// NeedState says how an item stands for the agent that waits for it. A
// capture, a note or anything else that is not finished is open.
func NeedState(it *Item) string {
	switch it.State {
	case StDone:
		return NeedDone
	case StDropped, StTrashed:
		return NeedDropped
	}
	return NeedOpen
}

// Needs picks from items those that an agent's task waits for, oldest
// first (ids are ordered by time), and says how many are still open.
func Needs(task string, items []*Item) (needs []Need, open int) {
	for _, it := range items {
		if it.NeededFor != task || task == "" {
			continue
		}
		n := Need{Item: it, State: NeedState(it)}
		if n.State == NeedOpen {
			open++
		}
		needs = append(needs, n)
	}
	sort.Slice(needs, func(i, j int) bool { return needs[i].Item.ID < needs[j].Item.ID })
	return needs, open
}

// AgentGiven reads where an action stands that the user set to wait for an
// agent without the agent having started it (no report began it, no link
// carries it): AgentQueued until that agent writes in its thread, then what
// its entries say, as for any agent work. A line of the user after the
// agent's last word means it is with the agent again.
func AgentGiven(it *Item, thread []*Comment, agent string) AgentRun {
	run := AgentRun{Item: it, Agent: agent, Status: AgentQueued, Since: it.Updated}
	for _, c := range thread {
		switch {
		case c.Deleted, c.Viewer:
		case c.From == "":
			if !run.At.IsZero() && run.Status != AgentWorking {
				run.Status, run.Since = AgentWorking, c.TS
			}
		case SameAgent(c.From, agent) && c.Outcome == "":
			status := c.Status
			if status == "" {
				status = AgentWorking
			}
			if status == AgentAsks {
				status = AgentNeedsYou
			}
			if line := firstLine(c.Body); line != "" {
				run.Line = line
			}
			if run.At = c.TS; run.Status != status {
				run.Status, run.Since = status, c.TS
			}
		}
	}
	for _, d := range Decisions(thread) {
		if d.Open() {
			run.Open++
			if d.Waits && run.Status == AgentWorking {
				run.Status, run.Since = AgentNeedsYou, d.Entries[len(d.Entries)-1].TS
			}
		}
	}
	return run
}

// reAsked is the token for an agent in a thread entry: the user typed or
// picked "@" and the agent's name.
var reAsked = regexp.MustCompile(`@\[agent:([^\]\n:]{1,60})\]`)

// AgentToken is the token that addresses an agent in a thread entry.
func AgentToken(name string) string { return "@[agent:" + name + "]" }

// AgentsNamed lists the agents a text addresses by token, in order.
func AgentsNamed(text string) []string {
	var out []string
	for _, m := range reAsked.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// Asked returns the questions the user has put to an agent in a thread
// (oldest first) that it has not answered: the user's own entries that name
// the agent since the agent last wrote there. Such an entry asks for an
// answer in the thread and hands over nothing: the item need not wait for
// the agent, and may be parked, put off or closed. What someone else wrote
// (another member, someone the item is shared with) is no question of the
// user's.
func Asked(thread []*Comment, user, agent string) []*Comment {
	var open []*Comment
	for _, c := range thread {
		switch {
		case c.Deleted:
		case c.From != "":
			if SameAgent(c.From, agent) && c.Outcome == "" {
				open = nil
			}
		case c.Author == user && !c.Viewer && !c.AI:
			if slices.ContainsFunc(AgentsNamed(c.Body), func(n string) bool { return SameAgent(n, agent) }) {
				open = append(open, c)
			}
		}
	}
	return open
}
