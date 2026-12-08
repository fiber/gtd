# COLLAB.md — Spaces, threads, mentions, delegation, service users, MCP

## 1. Spaces and members
- Each user has one personal space (`kind: personal`, sole member). Shared spaces
  (`kind: shared`) have `members[]` (user IDs, incl. service users) and `people[]`
  (non-user names for waiting-for and agenda contexts).
- Membership is the only permission (D-11). Admins manage users and spaces but don't
  see content of spaces they aren't members of.
- **Move to space:** an item and its comments move between the actor's personal space
  and a shared space, or between two shared spaces the actor belongs to. Atomic (one
  batch). It needs confirmation listing what becomes visible to whom (attachments,
  comments). Links from other items stay valid. Readers without access see
  "unavailable item".
  Built (2026-11-19): any item but an area moves, from its page ("Where does it
  belong?") or, for a capture, in Clarify. A project takes its sub-projects and every
  action and note in them along. A move is two `move` ops per item in one batch, one
  in each space's log: the space it leaves records where it went, the space it
  arrives in records the item and its thread. References to things that do not move
  too (project, parent, area, blockers) are dropped, and what stays behind stops
  waiting for what left. Before it happens the page says how many items move and
  who will see them.
- **Operator note:** the server's operator can technically read everything. The admin
  UI's user-creation page states this. On the home server, guests (Grit, the kids)
  are told so.

## 1a. One item shared by name (owner's decision of 2026-12-04)

"add a user to the 'scope' - eric and/or budi can see the task and comment on
threads … i would have to explicitly click a 'share with ...' button on these
tasks or projects. it would still be my task, they can see the task notes but not
change them."

- An action, project or note carries `viewers`: the ids of users it is shared
  with. A member of its space sets it (`POST /items/{id}/share {user, off}`, a
  patch op). Not a capture, not an area; not what is confidential, "no sharing",
  or locked; not with a member of the space, a service user or oneself. At most 20.
- `core.CanView(st, item, user)` is the one rule: named on it, a kind that can be
  shared, not in the trash, not locked, and its tier allows sharing. It is asked on
  every read and write, so marking the item "no sharing" or trashing it ends what
  the viewers see at once, whoever is still named.
- A viewer gets: the item's page reduced to title, state, text, files and whose it
  is (`sharedView`, in place of `ItemView`, from the same `GET /items/{id}`); its
  thread; its files; and **Shared with you** in their inbox. Links in the text to
  other items show as unavailable.
- A viewer writes one thing: a thread entry (a comment op in the item's space, with
  them as actor; `core.Apply` allows exactly that), and `Apply` marks it
  `viewer`. Such an entry is for the people of the space. Under a decision an
  agent asked for it is a proposal (owner, 2026-12-04, taking back "Yes, they can
  decide" on Eric's suggestion: "he should only propose an answer/ask, but it would
  be the task owner who sends that decision to the agent"): `core.Decisions` lists
  it and lets it neither decide nor ask back; `CameBack`, `AgentState` and
  `AgentGiven` pass over it; and nothing an assistant or agent reads through MCP shows it
  (`mcpThread`): not `standing`, not `report`'s answer, not `get_item`, so a
  program that waits for news on the item is not woken by it either. Their number
  is told (`comments_from_others_not_shown`, on `get_item` and in the standing), so
  that the agent knows something was said that it does not see. Someone of the
  space can release single entries (`agent_sees` on the item, `POST
  /items/{id}/comments/{comment}/release {off}`, `core.AgentMaySee`): a released
  entry is shown through MCP as that person's, marked as passed on by the user,
  and stays what it is for everything else: no verdict, no answer. Someone of the space sends it on with a comment of their own. Every
  other op is refused as if the space did not exist.
- Sharing a project shares the project's own page, not what is in it (owner: "Only
  the project page").
- Notices: `shared` to whoever it was just shared with; `shared_comment` to the
  viewers when someone of the space writes, and to whose item it is when a viewer
  writes (`core.Holder`).
- Not included: search, similarity, AI context and MCP see nothing of shared
  items; an area carried to another server arrives without its viewers.

## 2. Threads
- Every item has a comment thread (append-only, `sp/<space>/cm/<item>/<id>`). A
  comment can be deleted by its author (op `delete_comment` leaves a tombstone), but not
  edited, which keeps it simple.
- Comments support Markdown, mention and link tokens, and attachments.
- No global chat, no channels, no DMs (non-goal).

## 3. Delegation, unassigned work, Waiting For
- **Delegate to a member:** `owner = member`, `delegated_by = me`, state unchanged
  (`next` or `planned`). The member gets a `delegated` notification.
- **Accept** (from the notification): a mini-Clarify (context, defer, target).
  **Hand back:** `owner = delegated_by` plus a required comment.
  Built (2026-11-19): `delegated_by` is set and cleared by a rule in `core`, never by
  a client; Clarify's "Who?" offers the members of the space; the notification opens
  the action's page, where the new owner sets context and dates and can hand it back
  with a reason (which goes into the thread).
- **Unassigned** (shared spaces): `owner` empty. Visible in Engage for every member
  whose context selection matches. Whoever completes it is recorded in the op log.
  "Take it" sets `owner = me`.
- **Person** (non-member): `state: waiting`, `waiting_on: <person>`.
- **Waiting For** (per user) = actions with `delegated_by == me`, `owner != me`, not
  terminal, **plus** `state: waiting` items I own, **plus** my `planned` actions whose
  open blockers are owned by others ("blocked on Eric"). Sorted by age. A "Recently
  resolved" section covers the last 7 days.

## 4. Notifications ("From others")
- Types: `mention`, `delegated`, `handed_back`, `unblocked`, `blocker_dropped`,
  `ai_reply`, `service` (a comment by a service user that mentions me).
- They're stored per user (`u/<user>/n/<seq>`) and created by `Apply` in the same
  batch as the op that caused them. No push, no email: they're inbox-only (D-02).
- In the inbox: open → shows the item and thread, with actions **Reply**, **Create
  action from this** (enters Clarify from step 3 with the comment as original),
  **Dismiss**.
- Mentions of a user who isn't a member of the item's space are rejected by the picker
  and by `Apply`.

## 5. Service users
- `service: true` users have no password and no web login. They act only via tokens.
- **`@name` of one of the user's assistants** (the label of an assistant token),
  stored as `@[agent:name]`: a question to that agent. It is open from the
  user's own entry until the agent writes in the thread (`core.Asked`); the agent
  reads it with the MCP tool `list_questions` and answers with `comment`, and the
  user gets the notice `agent_answered`. It hands over nothing: no state, no
  Waiting for, and the agent may not report on the item.
- **`@notes`** at the beginning of an entry: the notes are asked (as on the Notes
  page) and the answer, with its notes as links, is written into the thread. Only
  notes of spaces that every reader of the thread is a member of are asked (the
  members of the item's space and the people the item is shared with).
- **`@ai` (built-in, one per server):** a member of every space by default (it's
  removable per space). When a comment mentions `@ai`:
  1. A job is enqueued with context: the item, its thread, its project subtree
     summary, and the top-5 related items **from the same space only**.
  2. The answer is posted as a comment by `ai` with `ai: true`. Structured proposals
     (`create_action`, `add_followup`, `file_note`, `set_target`) are attached as
     `proposals[]` and rendered as chips. Tapping a chip produces normal ops by the
     tapping user. Nothing is applied by `ai` itself.
  3. The requester gets an `ai_reply` notification.
- **External services** (e.g. `@nuro`): created via `gtd user add --service nuro`,
  given a token with scope `append` restricted to listed spaces (e.g. `trading`),
  and added as a member of those spaces.
  - They may: capture into the inbox of a named member (`POST /capture` with
    `for: <user>`, which lands in that user's personal inbox with
    `source.by = nuro`); comment on and attach to existing items in their spaces,
    mentioning members.
  - They may not: change fields or states, create projects or actions, read anything
    except items they're told the ID of (they get `read` only if explicitly granted).
  - **nuro integration pattern:** a finished backtest posts a comment on the
    linked edge-hypothesis item with metrics plus an equity curve PNG and report
    PDF, mentioning `@sven`. Pipeline failures post a capture for Sven. Daily
    signals are **not** posted (they're noise for GTD).

## 6. Tokens and scopes
| Scope | May |
|---|---|
| `capture` | `POST /capture` into the token owner's own inbox. Nothing else, no reads. |
| `read` | GET items, comments, search, engage in allowed spaces |
| `propose` | `read` + comment (incl. proposals) in allowed spaces |
| `append` | `capture` (also `for:` members of allowed spaces) + comment + attach in allowed spaces |
| `ops` | submit any op as the token owner in allowed spaces (used by the CLI remote mode and future clients) |

Built (2026-11-23): three scopes exist. `capture` as above; `outbox` for a linked
server's token; and `mcp` for the MCP endpoint, which is `read` plus capture and
comment as the token's owner, in all of the owner's spaces. The split into `read`,
`propose`, `append` and `ops`, and tokens restricted to listed spaces, are not built.

Added 2026-11-24: `docs` (IMPORT.md §8) and `signal`. A `signal` token may list the
signals its owner's waiting actions name (`GET /signals`: names and counts, no titles)
and report one as over (`POST /signals`); the owner's actions that wait for it then
become `next` (`core/signal.go`). It is the one case where a machine changes state,
decided by the owner: the user sets the rule per action by writing `gerrit:5208` as
what it waits for, and the token says only that it happened.

Tokens list allowed spaces explicitly. A capture-only token for a cloud AI is the
recommended way for external assistants to drop follow-ups without reading anything.

## 7. MCP server (`mcp/`)

What the user restricts for assistants of a token's kind (SPEC §6.8; a token is
cloud unless marked local) is not left out but redacted: the entry keeps id, kind,
state, space, dates, time, energy and `restricted: <tier>`, its title is
`Confidential [REDACTED]`, and text, thread, excerpt, waiting-for name, agenda
context, another owner's name and a restricted project's title are removed.
`get_item`/`get_project` return the same entry with a note; `comment` on it is
refused; `search` and `list_notes` with a query never return it. `capture`, `report`
and `add_note` are unaffected. A note that is only confidential keeps its earlier
treatment (title shown, text withheld).
- Streamable HTTP transport at `/mcp`, bearer token auth, tools filtered by the token's
  scopes.
- Tools:
  - `capture(text, source_ref?)`
  - `search(query, space?)`
  - `get_item(id)`
  - `get_project(id)` (subtree, plan, roll-ups)
  - `list_next_actions(context?, space?)`
  - `list_waiting_for()`
  - `comment(item_id, text)`
  - `propose_actions(project_id, actions[])` (posts a comment with proposals, never
    creates actions)
- Every MCP-originated write carries `via: mcp`, `ai_generated: true` for captures,
  and appears in the op history.
- Intended use: Sven's own assistant on the work server gets `propose` on `nis`. A
  cloud assistant gets `capture`, and at the end of a session it calls `capture` per
  open follow-up with the conversation link as `source_ref`.


Built (2026-11-30), `web/signal.go`: **linked servers tell each other a count.** In
every round the connecting server posts `POST /outbox/count {next}` with the number
of next actions its user could do now (`core.Engage` without filters, all spaces)
and is answered with the other's number. Each keeps what it heard as a flag
`link:<name>` of the user (count, the link's name, and the address of the other's
Engage page if the link has a page address); zero takes it down. A server that
does not know the route refuses and nothing is shown. Nothing but the number
crosses.

Built (2026-11-30), `store/carry.go`, `web/carry.go`: **an area is carried to another
server** by the user's browser, in three steps. (1) `GET /items/{id}/carry` on the
server it is on answers a zip: `bundle.json` (`store.Bundle`: the items of
`core.CarrySet`, that is the area, its sub-areas and all that is `UnderArea`,
without what is trashed and what may not leave by `ExitShare`; and their comments)
and `blobs/<sha256>`. The server remembers the bundle's receipt (the first six
bytes of the SHA-256 of `bundle.json`, hex) and the item IDs under the user's
state `carried`. (2) `POST /carry` on the other server reads the file, stores the
blobs, and lets every item arrive in the user's personal space by a `move` op
(`whole: true`, `from: "server:<name>"`), relocated by `core.Arrive`: references
are kept among what came along and dropped otherwise, the root area stands at the
top, what was the carrying user's is the importing user's, an open action of
someone else waits for them, `tracked` is cleared. Agendas and places the actions
name are added to the space and user. One batch: all or nothing; an item that
exists already refuses the whole file. The answer carries the receipt. (3) `POST
/items/{id}/carried {receipt, to}` on the first server compares the receipt and
then removes the remembered items that are still there by leaving `move` ops
(`to: "server:<name>"`), after patching what stays and referred to them. Item IDs
are kept, so links in texts stay valid. The op history is not carried.

Built (2026-11-30), `store.Dissolve`: **a shared space is dissolved into one
member's personal space** (`POST /admin/spaces/{id}/dissolve {into, dry_run}`,
`gtd space dissolve`, Settings › Administration). In one batch every item leaves
the shared space and arrives in the personal one (`move` ops with `whole: true`,
`core.WholeSet`, `core.RelocateWhole`): areas too, and each item keeps its project,
parent, areas, blockers and thread. Every action becomes the member's own; an open
one that was another member's waits for that person by name (`next` becomes
`waiting`), unless it waited for someone already. An area with the space's name is
created; the space's top areas go under it, and projects, actions and notes that
had neither area nor project go into it. The target takes the space's templates
and people it lacks. Then the shared space's members are removed: it is empty, and
its op log stays. `dry_run` changes nothing and reports the counts.

Built (2026-11-30), `web/local.go`: **giving an action to another user of the same
server, without a shared space.** `POST /items/{id}/delegate {to}` with the ID or
name of an active, non-service user who is not a member of the item's shared space
(or the item is in a personal space): the action stays, waiting for them
(`waiting_on` their name); they get a capture in their own inbox with its title,
text and attachments, `source = {via: handover, ref: "@<giver>:<item>"}`. It is the
hand-over of link.go without a link: `handed[item] = "@<user>"` on the giver's side,
comments by either on their copy are added to the other's (`via: link`, `from:
"@<user>"`, notification `link_comment`), and so is what became of the copy (done,
dropped, handed back with its reason, reopened). Delivery is immediate and
idempotent (the same op IDs as over a link). Refused: an item that may not be shared
(`core.ExitShare`), one that was itself handed over, one handed over already. Every
user of a server can give something to every other: a server is one trust domain.
`GET /me` lists them (`users`).

Built (2026-11-23), `mcp/` and `web/mcp.go`:
- The endpoint is `/mcp` under the app's prefix (`/gtd/mcp`), one JSON answer per
  POST, no stream and no session; revision 2025-06-18 of the protocol, with
  2025-03-26 and 2024-11-05 accepted.
- A token with scope `mcp` gets every tool; a `capture` token gets `capture` only.
  The other scopes of §6 do not exist, so tools are not filtered further.
- Tools as above, with these differences: `list_next_actions` also takes `time`,
  `energy` and `all` (one action per project otherwise); added are `list_inbox`,
  `list_projects`, `report`, `list_agent_work`, and (by the owner's decision of 2026-11-23) `list_notes` and `add_note`, which creates a note and nothing else, and `list_events`, which reads the appointments of the user's calendar feeds; `capture` takes a `space` to
  propose at Clarify; **`propose_actions` is not built**, because proposals on
  comments (§5) are not built either.
- **Decisions** (owner's decision of 2026-11-30). `ask(agent, session, key, question,
  options?, recommend?, title?)` puts one decision of the session's task under a key:
  a comment with `status: question` and `topic: <key>` (`core.ValidTopic`). The
  user's comments under that key (`topic` on an ordinary comment op) are questions
  back; one with `status: decided` is the verdict. Only a person's comment can be a
  verdict. If the agent asks under the key again after a verdict, the decision is
  open again. `core.Decisions(thread)` reads this; a task whose agent waits for the
  user on an open decision counts as `needs_you`, and the Agents list shows how many
  are open. The answers of `ask` and `report` list each decision with
  `waiting_for_user`, `user_asked_back` (and what was written) or `decided` (and the
  verdict); `user_wrote` holds only what the user wrote outside the decisions.
- **Needed tasks** (owner's decision of 2026-12-04). `need(agent, session, task,
  details?, title?)` puts a task that someone else has to do into the user's inbox:
  a capture with `needed_for` = the session's task (`source.ref = need:<agent>`),
  and a line "Waits for: …" in that task's thread. Only this tool sets
  `needed_for`; a patch can only take it off. `core.Needs` reads the tie: such an
  item is `open` until it is `done`; `dropped` or `trashed` is `dropped`. While one
  is open and the agent's last word was not a request to the user, the task counts
  as `blocked` in the Agents list. `standing(agent, session)` answers what `report`
  answers, without writing; both list `needs` (id, title, state, with, result) and
  `blocked`. `capture` takes `agent` and `session`: the capture, like a needed
  task, is then offered in Clarify for the project of that task.
- **On an action the user gave** (2026-12-04). `report`, `ask` and `standing` take
  `item_id` in place of `session`: an item that waits for the agent (`waiting_on`,
  `core.SameAgent`) or that it began. The comment goes into that item's thread with
  the agent, status and topic as on its own tasks; no capture is made.
  `core.AgentGiven` reads such a thread for the Agents list.
- **`update_note(id, rev, text, title?)`** replaces the text of a note an assistant
  wrote: `generated`, `source.via = mcp` (set by `add_note` from now on), and for a
  token bound to an area `source.ref` equal to its label. `rev` must be the note's
  current rev (`get_item` and `add_note` give it), so a change of the user's that
  the assistant has not read is never overwritten. A person's note, a confidential
  note and a note in the trash cannot be replaced. Notes written by assistants
  before this carry no source and stay as they are.
- **A token bound to an area** (`store.Token.Area`, set when the token is made;
  owner's decision of 2026-11-30). Its tools reach `core.AreaScope` of that area
  and nothing else: the area's projects and their sub-projects, the actions and
  notes of those, the actions and notes that are in the area themselves with the
  projects they belong to (and those projects' actions and notes), and what an
  action in scope waits for or is waited for by, one step. An item outside is
  answered like one that does not exist (`get_item`, `get_project`, `comment`,
  `add_note` with a project) and is left out of every list and of `search`. The
  inbox is outside; the agent's own tasks (captures made by its reports) are
  inside wherever they are. `list_events` is not offered. `add_note` files the
  note in the named project or, without one, in the area. `capture` still goes to
  the user's inbox, with the token's label as `source.ref` if none is given, and
  the area is remembered for Clarify (user state `capture-area`). The token's
  label is the agent's name: `report` and `comment` use it whatever `agent` says,
  and `list_agent_work` lists that agent's work only. The label must be a valid
  agent name and the scope `mcp`.
- Writes carry `via: mcp`; captures are `ai_generated: true`. A comment may name the
  agent that wrote it (`from`) and, from `report`, a `status`.
- **Agent work.** `report(agent, session, status, message, title?)`: the first
  report of a session makes a capture with `source.ref = agent:<agent>:<session>`,
  later ones are comments on that item, wherever it is now. Statuses: `working`,
  `needs_you`, `done`, `failed`; the last three notify the token's owner
  (`agent_needs_you`, `agent_done`, `agent_failed`). `GET /agents` and the Agents
  page list this work, together with actions handed to a link that `gtdtool agent`
  collects from, ordered by what it asks of the user (`core.AgentState`,
  `core.SortAgentRuns`).

## Built (2026-12-03): shared spaces are collections of documents

- A shared space created from now on has `docs: true` on its record
  (`store.CreateDocs`; the admin page and `POST /admin/spaces` make nothing else).
  `core.Apply` lets only notes come into being there: by create, by a change of
  kind, by an arriving move (`documentsOnly`). Members, isolation, threads,
  attachments, moves and AI policy are those of any shared space. A shared space
  without the mark is of the earlier kind and behaves as before until dissolved.
- **No shared editing.** `POST /items/{id}/hold` takes a note of a shared space
  for the user or renews their hold; `DELETE` gives it back
  (`store/hold.go`). While somebody else holds it, `View.Apply` and `View.Move`
  refuse every op on the item except comments (`store.ErrHeld`, HTTP 423). A hold
  is the state of an open editor, not an op: kept in memory, renewed by the editor
  every 20 seconds, given back when the page is closed (`pagehide`, a request
  that outlives the page), and over after a minute without renewal or at a
  restart.
- **On every member's Inbox page:** `inbox_all` on a note of a shared space, a
  patchable field. `POST /items/{id}/on-inbox` sets it there and the user's own
  `inbox_note` elsewhere; `GET /inbox` returns `shared_notes` beside `note`.
- Clarify offers such a space for "Reference" only (`wizard.Ref.Notes`).
