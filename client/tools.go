package client

import (
	"context"
	"time"
)

// Item is one of the user's items as a tool shows it. Which fields are set
// depends on its kind and state.
type Item struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`  // capture, action, project, note, …
	State     string `json:"state"` // inbox, next, waiting, done, …
	Title     string `json:"title"`
	Space     string `json:"space"`
	Project   string `json:"project"` // its project's title
	Context   string `json:"context"`
	WaitingOn string `json:"waiting_on"`
	NotBefore string `json:"not_before"`
	Target    string `json:"target"`
	Due       string `json:"due"`
	// Restricted: the user keeps this item's content from assistants; the
	// title is a placeholder then.
	Restricted string `json:"restricted"`

	// Set by GetItem only.
	Text    string    `json:"text"`
	TextCut bool      `json:"text_cut"` // Text is the beginning only
	Created time.Time `json:"created"`
	Rev     uint64    `json:"rev"`
	Thread  []Comment `json:"thread"`           // oldest first; the latest 50
	Earlier int       `json:"earlier_comments"` // older ones, not in Thread

	// Set by Questions only: the user's entries that ask the agent.
	Asked []Comment `json:"asked"`
}

// Comment is one line of an item's thread.
type Comment struct {
	By     string    `json:"by"`     // the user's name, or the agent that wrote it
	Agent  bool      `json:"agent"`  // written with a token, by an agent
	Status string    `json:"status"` // an agent's report, "question", or the user's "decided"
	Key    string    `json:"key"`    // the decision it belongs to, if any
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
}

// Capture puts one thing into the user's inbox and returns its ID. The
// first line of text becomes the title. ref says where it comes from (a
// link, a path, an order number) and may be empty. The user decides later
// what it becomes.
func (c *Client) Capture(ctx context.Context, text, ref string) (string, error) {
	args := map[string]string{"text": text}
	if ref != "" {
		args["source_ref"] = ref
	}
	var out struct {
		ID string `json:"id"`
	}
	err := c.Call(ctx, "capture", args, &out)
	return out.ID, err
}

// Comment adds a line to the thread of an item. It changes nothing else.
// agent is the name shown as its writer and may be empty.
func (c *Client) Comment(ctx context.Context, item, text, agent string) error {
	args := map[string]string{"item_id": item, "text": text}
	if agent != "" {
		args["agent"] = agent
	}
	return c.Call(ctx, "comment", args, nil)
}

// GetItem returns one item with its text and thread.
func (c *Client) GetItem(ctx context.Context, id string) (*Item, error) {
	var it Item
	if err := c.Call(ctx, "get_item", map[string]string{"id": id}, &it); err != nil {
		return nil, err
	}
	return &it, nil
}

// WaitingFor lists what the user waits for from the given name (upper and
// lower case do not matter): the work they gave an agent of that name. With
// an empty name it lists everything they wait for.
func (c *Client) WaitingFor(ctx context.Context, on string) ([]Item, error) {
	args := map[string]any{"limit": 50}
	if on != "" {
		args["on"] = on
	}
	var out struct {
		Items []Item `json:"items"`
	}
	err := c.Call(ctx, "list_waiting_for", args, &out)
	return out.Items, err
}

// Questions lists the items in whose thread the user put a question to the
// agent by name ("@" and its name) that it has not answered, each with
// those entries in Asked. A question is answered with Comment on that item
// under the agent's name; it hands over no work.
func (c *Client) Questions(ctx context.Context, agent string) ([]Item, error) {
	var out struct {
		Questions []Item `json:"questions"`
	}
	err := c.Call(ctx, "list_questions", map[string]any{"agent": agent, "limit": 50}, &out)
	return out.Questions, err
}

// Hit is one result of a search.
type Hit struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Title   string `json:"title"`
	Space   string `json:"space"`
	Written string `json:"written"` // the day it was written
	Similar bool   `json:"similar"` // found by meaning, not by its words
	Snippet string `json:"snippet"` // the place that matched
}

// Search finds the user's items and notes by words and, where the server
// has it, by meaning. limit 0 is the server's default.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Hit, error) {
	args := map[string]any{"query": query}
	if limit > 0 {
		args["limit"] = limit
	}
	var out struct {
		Hits []Hit `json:"hits"`
	}
	err := c.Call(ctx, "search", args, &out)
	return out.Hits, err
}

// What an agent says about its work in a report.
const (
	Working  = "working"   // progress; sparingly
	NeedsYou = "needs_you" // it cannot go on: the message is the question
	Done     = "done"      // finished; the message sums up the result
	Failed   = "failed"    // the message is the reason
)

// Task names one piece of work of an agent. The first Report or Ask of a
// task puts it into the user's inbox; every later one with the same Agent
// and Session is added to it, wherever the user has filed it since.
type Task struct {
	Agent   string // the agent's name, such as "nuro"
	Session string // a stable id of this piece of work
	Title   string // what it is, in a few words; used when the task begins
	// Item, in place of Session: the id of an action the user gave to the
	// agent (it waits for it). Reports and questions then go into that
	// action's thread, and no task of the agent's own is begun.
	Item string
}

// Standing is the answer to a Report or an Ask: where the task stands.
type Standing struct {
	Item      string     `json:"item_id"`
	Started   bool       `json:"started"`        // this call began the task
	State     string     `json:"state"`          // where the user has filed it
	Closed    bool       `json:"closed_by_user"` // they are done with it: no need to go on
	UserWrote []Comment  `json:"user_wrote"`     // their lines since the agent's last report
	Decisions []Decision `json:"decisions"`      // every decision of the task
	Needs     []Needed   `json:"needs"`          // the tasks it waits for (Need)
	Blocked   bool       `json:"blocked"`        // one of them is still open
}

// Needed is one task the work waits for: something the agent put into the
// user's inbox with Need, wherever the user has filed it since.
type Needed struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	State  string `json:"state"`  // NeedOpen, NeedDone or NeedDropped
	With   string `json:"with"`   // who it is with, if the user gave it to someone
	Result string `json:"result"` // the last word in its thread
}

// How a needed task stands.
const (
	NeedOpen    = "open"
	NeedDone    = "done"    // go on
	NeedDropped = "dropped" // it will not happen: do without, or say so
)

// Where a decision stands.
const (
	WaitingForUser = "waiting_for_user"
	UserAskedBack  = "user_asked_back" // answer with Ask under the same key
	Decided        = "decided"
)

// Decision is one decision of a task.
type Decision struct {
	Key       string    `json:"key"`
	State     string    `json:"state"`
	Verdict   string    `json:"verdict"`    // what the user decided
	UserWrote []Comment `json:"user_wrote"` // what they asked back
}

// Decision returns the decision with the given key, or nil.
func (s *Standing) Decision(key string) *Decision {
	for i := range s.Decisions {
		if s.Decisions[i].Key == key {
			return &s.Decisions[i]
		}
	}
	return nil
}

// Report says where a task stands: status is Working, NeedsYou, Done or
// Failed, and message one short paragraph whose first line the user sees in
// their list.
func (c *Client) Report(ctx context.Context, t Task, status, message string) (*Standing, error) {
	var out Standing
	err := c.Call(ctx, "report", map[string]string{"agent": t.Agent, "session": t.Session, "item_id": t.Item, "title": t.Title,
		"status": status, "message": message}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Question is one decision an agent needs from the user.
type Question struct {
	Key       string   // a short name, the same in every call about it: a-z, 0-9, - and _
	Text      string   // what is to be decided and what depends on it, or the answer to what the user asked back
	Options   []string // the choices, if there are distinct ones
	Recommend string   // what the agent would choose, and why
}

// Ask puts one decision to the user, or answers what they asked back under
// its key. Only the user decides: the verdict arrives in the Standing of a
// later Ask or Report, and Waiter tells when there is one.
func (c *Client) Ask(ctx context.Context, t Task, q Question) (*Standing, error) {
	args := map[string]any{"agent": t.Agent, "session": t.Session, "item_id": t.Item, "title": t.Title, "key": q.Key, "question": q.Text}
	if len(q.Options) > 0 {
		args["options"] = q.Options
	}
	if q.Recommend != "" {
		args["recommend"] = q.Recommend
	}
	var out Standing
	if err := c.Call(ctx, "ask", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Need puts a task that someone else has to do before the work can go on
// into the user's inbox, tied to this task: what is to be done as one line,
// and what whoever does it has to know. The user does it, gives it to a
// colleague or another agent, or drops it; meanwhile the task shows as
// blocked. Asked again with the same line while that task is open, it adds
// nothing. Look with Where until Blocked is false.
func (c *Client) Need(ctx context.Context, t Task, task, details string) (*Standing, error) {
	var out Standing
	err := c.Call(ctx, "need", map[string]string{"agent": t.Agent, "session": t.Session, "title": t.Title,
		"task": task, "details": details}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Where looks where a task stands without writing anything: what Report
// would answer.
func (c *Client) Where(ctx context.Context, t Task) (*Standing, error) {
	var out Standing
	if err := c.Call(ctx, "standing", map[string]string{"agent": t.Agent, "session": t.Session, "item_id": t.Item}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Work is one task of an agent as the user sees it in their list.
type Work struct {
	Item
	Agent  string    `json:"agent"`
	Status string    `json:"status"`
	Latest string    `json:"latest_report"`
	At     time.Time `json:"reported"`
}

// AgentWork lists the open work agents do for the user: what waits for the
// user first. A token bound to one agent sees its own only.
func (c *Client) AgentWork(ctx context.Context) ([]Work, error) {
	var out struct {
		Work []Work `json:"work"`
	}
	err := c.Call(ctx, "list_agent_work", map[string]any{"limit": 50}, &out)
	return out.Work, err
}
