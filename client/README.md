# gtd client

A small Go package for programs that work with a [gtd](..) server on behalf of
one of its users: put something into their inbox, ask them for a decision, wait
for work they hand over, report that something outside is over.

- Standard library only, and its own Go module: importing it adds nothing else
  to your `go.mod`.
- It acts with a **token** the user made, and can do exactly what that token
  allows.
- Every method takes a `context.Context` and is safe to use from several
  goroutines.

`go doc github.com/fiber/gtd/client` lists everything; this page says how the
pieces are meant to be used.

## The rule to design around

**A program only suggests. The user decides.** Nothing here can complete, move,
change or delete one of the user's items. What you write arrives as a capture in
their inbox, a line in a thread, a report or a question, and they act on it.
Design the integration so that it still makes sense when the user reads it hours
later, and never assume a state changed because you asked.

The user's inbox is the scarcest thing you touch. Before adding a call, pick the
quietest tool that does the job:

| You want to tell the user… | Use | What they get |
|---|---|---|
| a number that goes up and down ("3 orders wait for approval") | `SetFlag` | one line on their Engage page, no inbox entry |
| that something they wait for is over ("the order filled") | `SignalOver` | their waiting action becomes a next action |
| something to do, decide or remember, once | `Capture` | one inbox entry |
| where a longer piece of work stands | `Report` | one task that updates in place |
| a decision you need before you can go on | `Ask` | one question under that task, with a verdict |
| a remark on an item that exists | `Comment` | a line in its thread |

One capture per thing, in the user's language, with a first line that works as a
title. Do not send a capture for every event, and do not repeat one because
nothing happened: if it is still in their inbox, they have not got to it.

## Setting up

In the program's `go.mod`. While the package is used from a checkout on the same
machine, point at it with a `replace`:

```
require github.com/fiber/gtd/client v0.0.0

replace github.com/fiber/gtd/client => /path/to/gtd/client
```

The user makes the token in gtd under **Settings › Tokens** and gives it to the
program in a file or an environment variable. Never write it into code, a log or
an error message. There are two types, and a program that does both needs both:

| Token type | Allows |
|---|---|
| **An assistant or agent (MCP)** | everything on this page except signals and flags. Limited to one area if the user set it up so: it then sees and writes only there, and speaks under the token's name. |
| **Only report signals** | `Signals`, `SignalOver`, `SetFlag`, and nothing else |

```go
c := client.New("https://example.org", token) // gtd is served under /gtd there
```

`c.HTTP` is the `*http.Client` used for every request (two minutes' timeout by
default); replace it for a proxy or another timeout.

## Errors

- `client.Refused(err)`: the server refused the token (401 or 403). Trying
  again does not help; tell the operator.
- `*client.ToolError`: the server understood and said no: an item that does not
  exist, an argument it does not take, something the token may not do. `Text`
  says which.
- `*client.StatusError`: any other answer that is not 200.
- Anything else is the network or the server being away; trying again later is
  right.

## Telling the user something

```go
id, err := c.Capture(ctx, "TSLA order was rejected by the broker\n\nReason: margin.", "order:4711")
```

The first line becomes the title; the rest is the text. The second argument says
where it comes from and may be empty. The returned ID is the item: keep it if you
want to add to its thread later with `c.Comment(ctx, id, "…", "nuro")`.

## A number that changes: flags

For a count the user should see without it becoming inbox entries. Needs a
signal token: `s := client.New(server, signalToken)` in the examples below. Set it whenever the number changes; setting the same number again
costs nothing. Count 0 takes the flag down.

```go
err := s.SetFlag(ctx, client.Flag{
	Key:   "nuro:approvals",          // "source:name", the same on every call
	Count: 3,
	Text:  "orders wait for approval", // what the number counts
	URL:   "https://nuro.example.org/approvals",
})
```

## Something the user waits for: signals

The user sets an action's **Waiting for** to `source:name`, for example
`nuro:order-4711`. When your program reports that signal over, the action
becomes a next action again. It is a rule the user set up; you only say that the
thing happened.

```go
open, err := s.Signals(ctx, "nuro") // what somebody waits for from source "nuro"
for _, sig := range open {
	// sig.Key is "nuro:order-4711"; look only at what is waited for
	if filled(sig.Key) {
		moved, err := s.SignalOver(ctx, sig.Key, "filled", "") // one word for how it ended
		_ = moved // how many actions became next again
		_ = err
	}
}
```

Reporting a signal nobody waits for does nothing, so it is safe to report every
event you know of, but asking `Signals` first keeps the work proportional.

## Longer work: a task with reports and decisions

A `Task` is one piece of work of your program, named by `Agent` and `Session`.
The first `Report` or `Ask` puts it into the user's inbox as one item; every
later call with the same two names is added to that item, wherever the user has
filed it since. Choose a `Session` that is stable for the piece of work (a run
ID, a date, an order number), not one that changes with every process start.

```go
task := client.Task{Agent: "nuro", Session: "weekly-2026-W49", Title: "Weekly brief, week 49"}

st, err := c.Report(ctx, task, client.Working, "Collecting the week's trades.")
// … later
st, err = c.Report(ctx, task, client.Done, "Brief is ready: 14 trades, 2 rule breaks.")
```

Statuses: `Working` (progress; sparingly, it is not a log), `NeedsYou` (you
cannot go on; the message is the question), `Done` (with a short summary),
`Failed` (with the reason). The first line of the message is what the user sees
in their list and at the top of the task's page: with `NeedsYou`, make it the
one thing they are to do or answer, and put where the work stands below it.

The answer is a `Standing`:

- `st.Closed`: the user is done with the task. Stop reporting.
- `st.UserWrote`: their lines since your last report.
- `st.Decisions`: every decision of the task and where it stands.

### An action the user gave you

An action that waits for your program (`WaitingFor`, or what `Waiter` hands you)
is the user's, not a task you began. Say where it stands on the action itself,
with its id in place of a session:

```go
given := client.Task{Agent: "nuro", Item: n.Item.ID}
st, err := c.Report(ctx, given, client.Done, "Redacted and merged.")
```

`Ask` and `Where` take the same `Task`. A question asked this way is a decision
on that action's page; written as a plain `Comment` it is a line like any other
and the user is not asked anything.

### Asking for a decision

One `Ask` per decision, under a short key. The user sees each by itself, can ask
back, and gives a verdict.

```go
st, err := c.Ask(ctx, task, client.Question{
	Key:       "stop-rule",
	Text:      "Two trades broke the stop rule. Count them in the brief's statistics?",
	Options:   []string{"Count them", "List them separately"},
	Recommend: "List them separately, so the statistics stay comparable.",
})
```

Then read where it stands, from this or any later `Standing`:

```go
switch d := st.Decision("stop-rule"); d.State {
case client.Decided:
	use(d.Verdict) // the user's words; not necessarily one of your options
case client.UserAskedBack:
	// d.UserWrote is what they asked. Answer with Ask under the same key.
case client.WaitingForUser:
	// nothing yet
}
```

Do not act on your own recommendation while a decision is open, and do not ask
the same thing under a new key because the answer takes long.

### Waiting for someone else's work

When the work cannot go on before somebody has done something (opened a port,
approved an order, finished their own part), put that into the user's inbox
with `Need`, one call per task:

```go
st, err := c.Need(ctx, task, "Open port 8443 on the staging firewall",
	"The exporter listens there. I check with a connect from the build host.")
```

The user clarifies it like any capture: does it, gives it to a colleague or to
another agent, or drops it. The task shows as blocked meanwhile. Look without
writing:

```go
st, err = c.Where(ctx, task)
if !st.Blocked {
	for _, n := range st.Needs {
		switch n.State {
		case client.NeedDone:    // n.Result is the last word in its thread
		case client.NeedDropped: // it will not happen: do without, or Report why you cannot
		}
	}
}
```

Do not go on with what depends on an open task, and do not look more often than
every few minutes. A question to the user is `Ask`, not `Need`.

## Waiting for the user

`Waiter` tells you when the user has something for your program, so you need not
poll every list yourself. News is:

- an action whose **Waiting for** is your agent's name (that is how the user
  hands you work),
- a line of the user's in the thread of such an action,
- on a task of your own: a verdict, a question back, or a line of the user's,
- a question the user put to your agent by name (`@name`) in the thread of any
  other item. It is no work: answer with `Comment` on that item.

What your program writes itself is no news, and the same state is handed out
once.

```go
w := &client.Waiter{
	Client: c,
	Name:   "nuro",                        // the label of your token; case, spaces and hyphens do not matter
	Seen:   "/var/lib/nuro/gtd-seen.json", // survives a restart; empty: memory only
	Every:  time.Minute,
}
for {
	news, err := w.Wait(ctx) // returns when there is news, ctx ends, or the token is refused
	if err != nil {
		return err
	}
	for _, n := range news {
		switch n.What {
		case client.NewWork:   // n.Item is an action handed to you: Title, Text, Thread
		case client.Wrote:     // n.Last() is what the user wrote
		case client.DecidedIt: // n.Key was decided; the next Ask or Report has the verdict
		case client.AskedBack: // n.Key: answer with Ask
		case client.Asked:     // a question in the thread of n.Item, which is not your work: answer with Comment
		}
	}
}
```

`c.Questions(ctx, name)` lists the open questions without a `Waiter`: the items,
each with the user's entries in `Asked`. A question is open until your agent
writes in that thread.

`w.Look(ctx)` looks once instead, for a program that has its own schedule.
While the server cannot be reached `Wait` keeps trying and calls `w.Failing`
once, if set.

`w.Held()` returns everything the last look read, news or not: the actions that
wait for you and your own tasks, with text and threads. A program that watches
something else for those items (gtdtool watches the code review of a change a
thread names) reads them there instead of asking again.

An action handed to you stays the user's and stays waiting: you cannot complete
it. Write the result into its thread with `Comment`, signed with your name, and
the user closes it.

## Reading

```go
it, err := c.GetItem(ctx, id)               // one item with text and thread
hits, err := c.Search(ctx, "margin call", 10) // items and notes, by words and meaning
mine, err := c.WaitingFor(ctx, "nuro")      // what the user waits for from a name
work, err := c.AgentWork(ctx)               // open tasks of agents, as the user sees them
```

An item the user keeps from assistants comes back with `Restricted` set and a
placeholder for its title; treat it as not readable and do not ask around it.

## Everything else

The typed methods cover the common cases. The server has more tools (the inbox,
next actions, projects, the calendar, notes), and which ones a token gets depends
on its type. They are all reachable by name:

```go
tools, err := c.Tools(ctx) // names, descriptions and arguments, from the server

var out struct {
	Items []client.Item `json:"items"`
}
err = c.Call(ctx, "list_next_actions", map[string]any{"limit": 20}, &out)
```

A tool's description, as `Tools` returns it, is its documentation.

## Testing your integration

Do not test against the user's real server. Either put an `httptest.Server` in
front of your code that answers `POST /gtd/mcp` (see `client_test.go` for one in
forty lines), or start a throwaway gtd instance. The package itself is tested
against a real server in gtd's own repository (`cmd/gtdtool`).
