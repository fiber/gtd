# SPEC.md — Domain model, workflows, UI

## 1. Concepts

| Kind | Meaning | States |
|------|---------|--------|
| `capture` | Raw inbox item, always in the capturing user's personal space | `inbox`, `trashed` |
| `action` | One physical next action | `next`, `planned`, `waiting`, `someday`, `done`, `dropped`, `trashed` |
| `project` | An outcome needing more than one action. May have a `parent` project (unlimited depth). | `active`, `someday`, `done`, `dropped`, `trashed` |
| `note` | Reference or project support material, with images and attachments | `unsorted`, `filed`, `archived`, `trashed` |
| `area` | Area of focus (flat per space), e.g. Nora, Atlas, Home, Trading | `active`, `retired` |

- `planned` = action has open blockers (`blocked_by`). It's set and cleared only by
  the dependency rule (§6.2), plus explicitly when the user adds follow-up steps.
- A capture becomes an action, project or note through a `transition` op that also
  changes `kind`. One other kind change exists (owner, 2026-12-07): an open action
  becomes a project (**Make it a project**, `core.BecomeProject`), keeping its text,
  thread and files and losing what only an action has. A project never becomes an
  action again.
- `trashed` is not for ever: 30 days after its last change a trashed item is removed
  for good, with its thread, its history and its files (STORAGE §3, `expunge`). One
  that something outside the trash still refers to (a trashed project with an action
  that is not trashed) stays until that is gone too.
- **Deferral (tickler):** `defer_until` (date) on actions, projects and notes. Items
  are hidden from working views until that date (§5.6).
- **Ownership:** actions have `owner` (user ID). In a personal space it's always the
  space's user. In a shared space it's a member or empty (empty = unassigned, done by
  whoever gets there first).
- A **comment thread** belongs to each item (COLLAB.md §2).

## 2. Item record

Stored as versioned JSON in Pebble (STORAGE.md). The export representation is
Markdown with YAML frontmatter, using the same field names:

```yaml
id: 01JD8X4Q9V3T6M2K7P5R1W0Y8Z     # ULID
space: nis                          # space id
kind: action
title: "NIS/BGP: Collector — clarify session-reset semantics?"   # any characters
state: next
rev: 7                              # monotonically increasing per item (ETag)
created: 2026-11-19T08:12:03+01:00
updated: 2026-11-19T08:15:40+01:00
updated_by: sven
original: "bgp collector reset thing ask eric"   # immutable
source: { via: web|share|cli|mcp|import|email|service, ref: "url or app", by: "user-id" }
ai_generated: false                 # capture created by an AI/service
area: 01JD…                         # item id of an area
project: 01JD…                      # owning project (actions, notes)
parent: 01JD…                       # parent project (projects only)
more_areas: [01JD…]                 # further areas besides `area` (actions, projects, notes; §6.7)
also_for: [01JD…]                   # actions, notes: other projects it is also for, besides `project` (§6.7)
builds_on: [01JD…]                  # projects: the projects it builds on (§6.7)
restrict: ""                        # captures, actions, projects, notes: "" | local | no_ai | private (§6.8)
context: errands                    # actions only; canonical or personal key (D-06)
owner: sven
delegated_by: ""
waiting_on: ""                      # person name for non-member delegation (state waiting)
blocked_by: [01JD…, 01JD…]          # actions in same space
defer_until: 2026-12-03
target: 2027-01-15
due: ""
energy: ""                          # low|med|high
time: ""                            # 5m|15m|30m|1h|2h+
repeat: ""                          # actions: 2d | 1w | 3m | mon,wed,fri (§6.6)
template: ""                        # template key from the space (§7)
fields: {}                          # template field values, string-encoded
attachments: [{sha256, name, mime, size}]
derived_from: []                    # forked notes and AI digests: source ids
generated: false                    # AI-generated note (digest)
tracked: null                       # notes: the file elsewhere this note follows (IMPORT.md §8):
                                    #   {by, source, path, hash, file, commit, remote, synced, gone}
conflict: null                      # pending merge conflict (OFFLINE.md §4)
imported: {}                        # opaque foreign metadata from import
body: |
  Markdown body…
```

Rules:
- `id`, `space` (changed only by the move op), `created` and `original` are
  immutable. `rev`, `updated` and `updated_by` are set by `Apply` on every op.
- Unknown keys under `imported` and `fields` are preserved.
- A note with `tracked` and no `tracked.gone` follows a file that lives elsewhere:
  its `title` and `body` are set by `gtd docs sync` only, and its page shows where it
  comes from in place of Edit. `tracked` itself is set by a sync only (IMPORT.md §8).
- Zero values are omitted in export. Export field order is fixed as above (golden tests).

## 3. Body content

### 3.1 Markdown
CommonMark plus GFM tables, task lists, strikethrough and autolinks. Rendered
server-side with goldmark in its safe mode: no raw HTML passthrough, dangerous URLs
are emptied. The tokens of §3.3 are a goldmark inline extension. An image that points
to another site is rendered as a link. The sanitized result is delivered as `body_html` alongside
`body` in API and sync payloads. `body_html` is derived: it is never stored in the
item record and never exported. The client inserts `body_html` as is and never
renders Markdown itself.

### 3.2 Attachments
- Ingest via upload, paste, drag and drop, the Android share target, camera
  (`<input type=file accept="image/*" capture>`), the capture API, or MCP/service
  `append`. Server computes sha256 and stores the blob (STORAGE.md §6) if absent
  (dedup), then adds an `attachments` entry.
- An image is embedded at the cursor as a token (§3.3). A non-image becomes a
  download chip.
- An attachment can be taken off its item (op `detach`): the entry and its tokens in
  the text go, and it can no longer be fetched through that item. The blob stays on
  disk, because the item's history refers to it (invariant 6).
- Limits: 25 MB per file (config). HEIC is stored but gets no preview (stdlib can't
  decode it). Thumbnails (max 1024 px) are generated for JPEG/PNG/WebP and cached.
- PDFs: if `pdftotext` is on PATH, extracted text feeds search and embeddings. View
  uses the browser's viewer.
- A photo-only capture gets the title "Photo <localized timestamp>". A typical case is
  a whiteboard photo from a design session.

### 3.3 Tokens in text (invariant 8)
| Shown to user | Stored as | Inserted by |
|---|---|---|
| Link chip with current title | `[[id]]` or `[[id\|label]]` | typing `[[` → title search picker (semantic fallback); or pasting an item URL |
| Embedded image | `![[att:<sha256>]]` | upload/paste/camera |
| File chip | `[[att:<sha256>]]` | upload/paste |
| Mention chip | `@[user:<id>]` | typing `@` → picker of the item's space members and service users |

Unresolvable link (no access, trashed) renders as "unavailable item". An unknown
`@foo` typed without picking stays plain text.

## 4. Capture

- **Screen:** one text field, 📷 camera, 📎 file. Enter submits. Returns at once to an
  empty field with a brief "captured" confirmation (D-02).
- **Already there?** After a pause in typing (8 characters or more, one line), the
  search runs on the text and up to four existing items are listed under the field:
  exact matches and, with embeddings on, items that say the same in other words.
  "Add to this instead" posts the typed text to that item's thread and clears the
  field. The list never blocks: Enter captures whatever is shown.
- **Privacy mode:** a switch on the capture screen. While it is on, no lookup runs
  and nothing existing is shown there. It is remembered per device and stays on until
  it is switched off, so that a shared screen never surprises.
- **Paste of multiple lines** asks once: "1 item or N items?".
- **Sources:** web/PWA, Android share target (text/URL/files), bookmarklet (captures
  selection plus page URL plus title, `source.ref` = URL), `POST /api/v1/capture`
  (token, used by an iOS Shortcut), `gtd add`, MCP `capture`, service users, email-in
  (optional, later).
- **Result:** `kind: capture, state: inbox` in the user's personal space, with
  `original` and `source` set. Embedding and AI `clarify` jobs are enqueued.
- **Target:** under 3 s from app open to captured. The capture page must work offline
  (OFFLINE.md).

## 5. Workflows

All wizards live in `wizard/` as pure step machines:
`Step(state, input) → (newState, ops []core.Op)`. Every user-confirmed step produces
ops applied in one batch. They are exposed as:

```
POST /api/v1/wizard/{clarify|note|review|sweep}/start → {session, step}
POST /api/v1/wizard/{kind}/{session}/step             → {step} | {done, ops}
```

The server holds the session and, on the last step, applies the wizard's ops in one
batch and returns them as applied. A rejected answer is a 400 with `{error, field}`,
where `error` is an i18n key. Leaving a wizard midway changes nothing.

Each `step` is plain data: step type, question, options, preselection and the data
to show. The Lit client renders steps generically by step type and posts the chosen
input. It contains no GTD logic and no per-wizard flow.

Step types: `choice` (one tap answers), `form` (fields, then a button) and `panel` (a
form beside what it is about). A field may be `live`: other fields depend on it. When
the user changes a live field, the client posts the values so far with the choice
`change` and draws the step that comes back; that decides nothing. Which fields
exist and how they depend on each other is said by the step machine, never by the
client.

### 5.1 Inbox
Two sections: **Captures** (oldest first) and **From others** (notifications:
mentions, delegations, unblocked actions, AI replies, service posts; COLLAB.md §4).
Plus a "Conflicts (n)" link when any exist.

### 5.2 Clarify (process captures, oldest first, one at a time)
No skip and no "back to inbox". Leaving mid-item is allowed, and the item stays at
the head. One exception (Allen's "multitasking exception", owner 2026-11-20): with
other captures waiting, there is **Later**, which puts the capture three places back
in the queue. It stays in the inbox and comes up again in its turn.

One screen per capture (owner 2026-11-23): the capture on the left (original,
attachment previews, top-3 similar items), one panel with every decision on the
right. On a narrow screen the panel is below the capture. The panel is a single
`panel` step; what it shows follows from the answers so far:

- **Becomes** (live): **Action** (set), **Project**, **Reference**, **Someday**.
- **Title** (required). For an action it is the next physical action, a verb-first
  sentence. For a new project it is the outcome, and the next action is a field of
  its own.
- **Where does it belong?** (live), only if the user has shared spaces. "Only me" is
  set, or the space picked at capture; the others are the shared spaces, each named
  with its members. Untouched, the capture stays private. With a shared space chosen,
  the panel offers that space's projects, areas, contexts and people, and at the end
  the capture moves there and becomes what was decided, in one batch (COLLAB §1).
- **Project** only: add to an existing project (live; top-3 suggestions; its area is
  preselected for the action), or a new one: outcome, next action, an optional parent
  project and a target. A project cannot be saved without a next action.
- **Reference** only (→ note): project (top-3 suggestions), "or a new project", area,
  and a template if the space has any. With none of them it is unsorted.
- **Someday** only: an optional `defer_until`.
- **Action** and **Project**: area; **Who does it** (live): me (set), a member of the
  space (`owner` = member, `delegated_by` = me), someone on a linked server (hand
  over: the action waits here and arrives in their inbox) or someone else (a name:
  `state: waiting`, `waiting_on`); context chips (canonical keys first, personal keys
  only in the personal space), time and energy chips; "not before" with presets
  (Tomorrow / Next week / 2 weeks / 1 month), target and due date. All optional.
- **Project** only: **Then**, a follow-up action with an optional target. **Add
  another step** notes it and frees the field; each step is `planned` and waits for
  the one before (GTD's project planning). A step typed but not added is saved too.
- **Notes**: the body.

Buttons, the first is what Enter does:

- **Save and next** applies the panel in one batch and shows the next capture.
- **Done in 2 minutes** (action, project): the two-minute rule. A single action is
  done with that. In a project the panel stays, lists what is done and asks for the
  next action, and **The project is complete** appears.
- **Later** (see above), **Trash**, **Send to** a linked server, and **Duplicate of**
  one of the similar items in the capture's own space (the capture is appended to
  that item). None of them needs a title.

A suggestion (similar items, nearest projects) never selects anything: it becomes a
choice only by a tap (invariant 2).

### 5.3 Engage
- **Questions** (each skippable, last answers remembered per device): Where are
  you? (multi-select contexts) · How much time? · Energy?
- **List:** actions in `next` where `owner == me` or (`owner` empty and the space is
  shared and I'm a member), not deferred. Order: due → target → recently unblocked
  or resurfaced → age. Show **at most 7**, then "show more".
- **Item actions:** Done, Defer (presets), Not now, Edit, Comment, Focus.
  - Done on a project's last open action prompts: "Next action for <project>, or is it
    complete?"
- **Focus mode:** one action fullscreen, notes and attachments visible, a timer, a
  single capture key (captures go to the inbox silently). Done or Exit.
- **Tabs:** **Today** (the user's next actions and waiting-fors due or targeted today
  or earlier, and next actions that came back today from a deferral or a repeat; not
  filtered by the three questions), **Waiting for** (COLLAB.md §3) and **Due and
  targets** (next 14 days).

- **Appointments (since 2026-11-23):** above the Today tab's actions, the day's
  appointments from the calendar feeds the user subscribed to (`GET /day`), all-day
  ones first, then by the clock, and tomorrow's in one line. Read-only: the hard
  landscape of the day, not a list to work off. Which day an appointment belongs to
  is decided in the viewer's time zone. Managing a calendar is a non-goal. A
  calendar can also be an uploaded `.ics` file where a provider offers no feed. An
  appointment carries a join link where the calendar names a known meeting service.
- **Contacts (since 2026-11-23):** a user's imported address book (vCard upload,
  replaced as a whole, never edited) gives a card with the ways to reach someone on
  a person's page and on an action that names a contact (item field `contact`), and
  puts birthdays among the day's all-day entries. Contacts are per user and private.
- **Appointments and people (since 2026-11-23):** where a calendar lists participants,
  an appointment shows the user's people among them as initials and the rest as a
  count; people are told apart by mail addresses pinned to them. A call of up to
  four people including the user is small: it shows the agenda count per person and
  is an occasion on that person's page. The user can say by hand whom an appointment
  is with and link it to a project (one occurrence or the series); a linked
  appointment appears on the project's plan page and offers "Prepare" (an action) and
  "Notes" (a note), each made once by the user's own op. All of it is per user.

### 5.4 Weekly Review (guided, resumable on any device)
Progress is stored per user. Steps:
1. **Get clear:** captures to zero (embedded Clarify), From others, conflicts.
2. **Unsorted sweep:** N clusters (default 5, §5.7).
3. **Projects** (tree order, one project per screen with its subtree summary):
   still alive? (keep / someday / done / drop). Is the next action right? A kept
   project must be **alive** (§6.3), or the wizard forces a decision.
4. **Stale next actions** (unchanged for more than 14 days): keep / defer / someday / drop.
5. **Waiting for** (older than 7 days): nudge (adds a comment with an `@mention`, or for
   persons creates an `agenda:<person>` or `calls` action) / keep / resolved.
6. **Dates:** slipping targets (target passed, not done), plausibility warnings
   (D-05), and due/target dates in the next 14 days.
7. **Someday/Maybe:** a rotating subset (default 10, least recently reviewed first):
   activate / keep / drop.
8. **Areas:** active project counts. Flag areas with none.

Above the review, a **briefing** ("Before you start") lists what has not moved:
waiting-fors older than 7 days, active projects that are not alive, next actions
unchanged for more than 14 days, someday items unchanged for more than 90 days; at
most ten per reason, the rest counted. It is computed without AI and decides nothing.
On request the user's backend proposes one decision per entry from a fixed set
(per reason), for the spaces that allow it; the user decides in the steps above.

A progress bar, then a summary. A banner on the configured weekday (the user's
`review_weekday`, 1 Monday to 7 Sunday), until a review is finished that day, and
whenever a review is in progress.

Every answer applies its ops at once. The progress (phase, items decided, counts) is
stored per user, so `POST /wizard/review/start` continues a review on any device.
Within one review an item is asked about once: a project parked in step 3 does not
come up again in step 7. Step 2 lists the number of unsorted notes with a link until
the clustered sweep exists (M5).

### 5.5 Collate and organize notes
- **Notes screen** (`/notes`): every note of the user's spaces, most recently changed
  first, with an excerpt. Tabs All / Unsorted / Filed / Archived with counts, a word
  filter and a project filter. **New note** here, or the `n` key anywhere, creates an
  unsorted note in the personal space and opens it in the editor.
- **Ideas tab** on the same screen: someday projects (themes) with the number of notes
  in each, and someday actions, each with Activate and Drop.
- **Note view:** Markdown editor (textarea with a live preview beside it on wide
  screens, a preview toggle on narrow ones; images inline), related items (top 5
  similar in the user's spaces), backlinks, thread. The editor saves by itself 1.5 s
  after the last keystroke and when the page is left; Cmd/Ctrl+S saves at once. Images
  and files can be pasted from the clipboard or dropped onto the text. Choosing a
  template on an item with an empty body fills in the template's skeleton.
- **Help** (`/help`): the tutorial (`web/TUTORIAL.md`), rendered.
- **New note:** from a project's plan view. It is filed into that project and opens in
  the editor. This is the place for call and meeting notes.
- **Process note** (wizard `note`): walks the note's open task lines (`- [ ] …`), one
  per screen: next-action wording, project (the note's project preselected), context,
  not-before, target. Create / Skip / Stop. Each confirmed line becomes an action with
  `derived_from: [note]`, and the line in the note is replaced by a link to the action,
  so it is not offered again. From M7 the AI pass of `todo_detect` adds candidates.
- **Thread quick-add:** the plan view has a one-line box that posts to the project's
  thread ("call Brent about Equinix API"). Every thread entry has "Make this an
  action", which creates an action in that project.
- **Fork:** "New note from this" creates a note with `derived_from: [source]` and a
  link back, for ideas that turn into something else. From an item that is not a
  note (an action, a project) the new note also starts with that item's text and
  carries its attachments, and takes its title; the source is not changed.
- **Project view = plan view** (§6.4). It also has a "might belong here" strip: the
  5 nearest unsorted or unfiled notes, one tap to file.
- **Digest** ("Collate" on a project, subtree or area): an AI-generated note
  (`generated: true`, `derived_from`) with summary, decisions, open questions,
  interfaces and contradictions, each citing sources. Originals are untouched.
  Regenerating archives the previous digest.

### 5.6 Tickler
(Since 2026-12-04 the tickler runs every minute: `defer_time`, HH:MM of the
server's clock, holds an item back on its day until that time.)
At startup and at local midnight, items with `defer_until <= today` get
`defer_until` cleared (op by `system`) and are marked "resurfaced" for 3 days
(highlighted in Engage and Review). Deferred `someday` items resurface in the
Someday review instead.

### 5.7 Unsorted sweep
Clusters of `note`/`unsorted` items (AI_CONTRACT.md §2.5), one per screen: label
(AI, or the top-3 titles), members with checkboxes (all checked), and the
`imported.folder` hint. Actions: **File all into <suggested project>** / **New
project from cluster** / **Into area…** / **Someday** / **Archive** / **Skip**.
Per note: accept the AI-restored title (one tap), and "create action" chips from
todo detection.

### 5.7a Structure for notes
On a note's page: **Related notes** (up to 8, nearest in meaning, with day, place,
one line and closeness in three steps; **Link** adds a link under "See also"),
**Linked from** and **Links to**, **n links suggested** (tick list, "Link these") and,
with a model set up, **Propose a structure** (side-by-side preview, checked by the
server before it is shown). From the Notes list: **Map** (notes placed by meaning,
clusters named from their titles), **Suggest links** (note by note, most first) and
**Thin notes** (empty, title only, links only, duplicates, fewer than 12 words; nearly
the same listed apart). Everything is computed in Go; every change is an op by the
user. Rules and thresholds: DECISIONS.md, 2026-11-23.

### 5.8 Board
A Trello-style overview, filterable by space, area and project (incl. subtree).
Columns: Inbox | Next | Planned | Waiting | Deferred | Someday | Done (14 days).
Drag applies the same validated ops. It's an overview and quick-fix tool; the process
runs in the wizards.

### 5.9 Search
One box, one list, while typing. Hits by words (in-memory scan over title, body,
fields and extracted PDF text) come at once; hits by meaning (embedding) are blended
in when they arrive, and the list never waits for them. Ranking (`web/find`, pure):
reciprocal-rank fusion of the two lists; a title that is, or contains, what was typed
comes first; a hit that has none of the words is kept only among the first twenty of
its kind and within 0.15 of the best score by meaning, and is marked "close in
meaning". A hit shows the passage that matched, with the words marked, and opens the
item at that passage. A series of appointments is one hit. At most 100 hits are
listed, with the total. In a note, selecting text offers "Find similar": the passages
of other notes closest to the selection, each with Link. The Notes list is paged
(50, "Show more"). Restricted to the user's spaces; what is locked or veiled shows
no passage. `gtd grep` searches by words on the CLI.

## 6. Rules (`core/`)

### 6.1 Transitions
A table per kind of allowed `state` transitions. Invalid → error (409 at the API).
`capture` leaves `inbox` only through Clarify ops or a duplicate merge.

### 6.2 Dependencies
- `blocked_by` only references actions in the same space. Adding an edge that
  creates a cycle → error.
- An action with any blocker not in {`done`, `dropped`, `trashed`} must be `planned`.
  A blocker is an action or (owner, 2026-12-08) a project of the same space; not a
  project the action is itself a step of.
  This includes `waiting` and `someday` actions: once unblocked they come back as
  `next`, and the notification prompts a fresh look.
  When the last open blocker completes, the dependent action becomes `next` in the
  same batch, and an `unblocked` notification goes to its owner (or to all members if
  unassigned). Dropping a blocker counts as completing it, plus a warning
  notification ("blocker dropped").
- Reopening a done blocker moves dependents that aren't done back to `planned`.
- One follow-up to "come back as `next`": a step that was given to another user of
  the server while planned (COLLAB, delegation) goes on from `next` to `waiting`
  right after, in a batch of its own. It is theirs to do, not the owner's.

Steps beside an action (`core/grow.go`): `StepBeside` adds an action before or
after an existing one, with the same projects and areas, owned by the user;
"before" makes the existing one wait for it (if asked), "after" makes the new one
wait. `ProjectAround` makes a project with an open action's title and moves the
action and its chain (open actions tied by `blocked_by` in either direction, same
home project) into it; inside a project it is a sub-project. `Delegate` gives an
open action to a member of its shared space (owner) or to a name (`waiting_on`).

Hints for learning the method (`core/coach.go`): `TitleHints` looks at the shape of
an open action's or project's title (one word; an action named like its project or
a project like one of its actions; two steps joined by and/und/&/+; a question) and
returns keys the client words. No language is judged. The item view carries them
unless the user turned hints off (`no_coach`). They never block an op.

Areas are a tree like projects (`parent` of an area is an area; owner's decision
2026-11-30): `core.AreaWithin`, `AreaPath` ("Work › Network"). What is in a lower
area is in the upper one: `UnderArea`, `AreaOpen`, `AreaScope` and every area
filter follow the tree. An area has no goal and never finishes; that is its
difference from a project.

Clarify's panel marks every field but `kind`, `title`, `action`, `project`,
`new_project`, `space`, `who`, `waiting_on` as `more`: the client folds those away
until asked (`Field.More`).

### 6.3 Project liveness
A project is **alive** if it or any descendant project has an action in `next` or
`waiting`, a deferred action, or a `planned` action whose open blockers are owned by
someone else ("stalled on Eric: X"). Otherwise it's **stuck**: a badge everywhere,
and it's forced in Review.

A project that is not alive but builds on a project that is active and alive by its
own work (§6.7) is not stuck: it **rests** ("moves with X"), shown as a quiet chip
wherever stuck would show, not listed as stuck in Review or its briefing, and not
asked for a next action. Only direct foundations count.

### 6.4 Plan view and roll-ups
Project tree, collapsible. Per node: done/total actions (incl. descendants), blocked
count, waiting count, earliest open target, a slipping flag. Actions grouped by area,
each showing owner, state and target. A project's actions are listed in the order
they can be done (`core.Steps`: what waits for nothing in the project first, among
equals the older first), and what waits for what among them is drawn as lines beside
the list, from the blocker down to an arrow at each action that waits; a blocker
outside the list stays a chip "waits for: X (owner)". Drag one action onto
another sets `blocked_by`. Dragging a project onto another sets `parent`.

### 6.7 Relations beside the tree
Three lists on an item, all within its space; none of them reaches into another
space, and moving an item to another space drops what does not move along.

- **`builds_on`** (projects): the projects this one builds on. Many to many, and not
  the parent tree: a project cannot build on itself, on an ancestor or descendant,
  or in a cycle. The overlay's plan shows "Built on" (each foundation with its first
  three next actions and how many more), the foundation's plan "Built on this".
- **`also_for`** (actions): projects the action also counts for, besides its home
  `project`. It needs a home project. It is one action, done once: it is a next
  action in the roll-up of each of its projects, each plan shows it (in the others
  marked "from <home project>", where it can be taken out of that plan), and when it
  is finished each project left without a next action is asked about once. Lists
  that show an action once (Engage, Board, a person's page) file it under the home
  project. A note can be also for other projects in the same way: one note, edited
  in one place, listed with each project's notes (in the others marked "from <home
  project>"), found by the Notes project filter under each. Notes do not make a
  project alive.
- **`more_areas`** (actions, projects, notes): further areas besides `area`, which
  stays the first and the one lists show it under. "In area X" means `area` is X or
  X is among `more_areas`: area counts, the Board and Notes filters, Review.

Completion on a patch: when `area` is emptied and `more_areas` is not, the first of
them becomes `area`; the same for `project` and `also_for` on actions. A reference
to something in the trash cannot be added; one that is trashed later is ignored
where things are shown and counted, and falls away when the list is next set.
A repeating action's successor and the steps made from a plan suggestion take the
areas over (the successor also `also_for`).

### 6.8 What may leave (`core/restrict.go`)
Four ordered tiers: `""` cloud AI allowed, `local` local AI only, `no_ai` no AI,
`private` no sharing. An item's **effective tier** is the strictest of its own
`restrict`; the effective tier of its home project and that project's parents
(`also_for` and `builds_on` hand nothing down); the tier of the space's protected
terms if title, body or original mentions one as a whole word, case-insensitively
(`Space.Terms`, `Space.TermsTier`, default `local`); the space's AI setting as a floor
(any → open, local → `local`, off → `no_ai`); and `no_ai` for a confidential note.
`Effective` returns the tier and the reason (own, project, term, space, confidential);
of equal sources the first in that order is the reason.

`Allows(tier, exit)` is the one gate. Exits: cloud AI (open only), local AI (open,
`local`), share (everything but `private`). Every place where text leaves asks it per
item: gtd's AI requests, MCP, hand-over and send to linked servers and agents, moving
to another space. `core.Locked` (confidential, or effective tier `private`) is the one
test for the PIN lock. Display, the user's own search, export and snapshots are not
exits. Privacy mode in the client hides whatever the server flags as `veil` (effective
tier not open, or confidential).

### 6.5 Date plausibility (warnings only)
Child project target later than its parent's target. Action target earlier than any
blocker's target. Target passed while not done → slipping.

### 6.6 Repeating actions
An action's `repeat` is `<n>d`, `<n>w`, `<n>m` (that long after the day it was done;
months land on the same day of the month, or its last), `monthly:<day>` (the next
calendar day of that number, whenever it was done; the successor's due and target
keep their day of the month) or a list
of weekdays such as `mon,wed,fri` (the next of those days after it was done). When a
repeating action is completed, a system op in the same batch creates its successor: a
copy (title, body, project, area, context, owner, energy, time, template fields,
repeat) in `next`, with `defer_until` set to that date and `derived_from` the
completed one. The tickler brings it back. Blockers, target and due are not copied.
Dropping or trashing the action, or clearing `repeat`, ends the repetition. There is
one open instance at a time: missed days do not pile up.

## 7. Templates
Defined per space (space record):
```yaml
templates:
  - key: edge_hypothesis
    kind: project
    label: { en: "Edge hypothesis", de: "Edge-Hypothese" }
    fields:
      - { key: stage, type: enum, options: [idea, testing, kept, falsified], label: {en: Stage, de: Phase} }
      - { key: nuro_test, type: text, label: {en: "nuro test", de: "nuro-Test"} }
    body: "## Hypothesis\n\n## Why it could work\n\n## How to falsify\n\n## Result\n"
  - key: trade_setup
    kind: note
    fields:
      - { key: ticker, type: text }
      - { key: setup, type: enum, options: [S1, S2, S3, other] }
      - { key: entry, type: number }
      - { key: stop, type: number }
      - { key: target_price, type: number }
      - { key: expires, type: date, tickler: true }   # sets defer_until on the expiry date
    body: "## Thesis\n\n## Invalidation\n"
```
- Field types: `text`, `number`, `date`, `enum`. An `enum` field is shown as a badge
  and is filterable in views and on the board. `tickler: true` on a date field sets
  `defer_until` so the item resurfaces with "still alive?".
- Templates don't change GTD state semantics.
- Editing templates is admin-ish UI: a YAML textarea with validation is fine for v1.

## 8. UI shell
- Lit web components, buildless (D-22), in `web/ui/`: one component per screen
  (`gtd-capture`, `gtd-clarify`, `gtd-engage`, `gtd-plan`, `gtd-note`, `gtd-review`,
  `gtd-board`) plus small shared widgets. One CSS file with custom properties.
- **Everything is served under the path `/gtd/`**: the UI routes, the files in
  `/gtd/ui/` and the API in `/gtd/api/v1/`. A reverse proxy forwards that one path, so
  gtd can share a host name with other applications, and the same build runs on any
  server. `/` redirects to `/gtd/`. The session cookie is scoped to `/gtd/`.
- The server returns the same app shell for every UI route (`/gtd/i/<id>` etc.), with
  `<base href="/gtd/">`. Routing is client-side. All links the client or the server
  writes are relative to that base.
- Components read and write only through `store.js`, the single data layer: from the
  API, and from what it kept of the last answers when the server cannot be reached
  (OFFLINE.md).
- Mobile-first. Bottom nav: **Capture · Inbox (n) · Engage · Projects · More**
  (Review, Board, Search, Areas, Settings). Desktop: the same as a left rail.
- Language per user (D-09): JSON catalogs `web/ui/i18n/{de,en}.json`. All dates are
  formatted via `Intl` in the user's locale.
- A shared space can have its own contexts besides the canonical ones (D-06), set by
  its members; a personal space has its user's own contexts.
- Every item has a stable URL `/gtd/i/<id>`.
- Keyboard on desktop: `c` capture, `/` search, `e` engage, `j/k` lists, `x` done.

## 9. HTTP API (JSON, `/gtd/api/v1` over HTTP, stable)

The paths below are relative to that. On the daemon's Unix socket, where only the CLI
connects, the same routes are served without the `/gtd` prefix. A server at home
that is reached through a gateway serves the same app and API over HTTPS on the
connections the gateway passes to it (STORAGE §1; README, "A server at home,
reachable through a gateway").

- `POST /capture` (JSON `{text, source?}` or multipart with files) → `{id}`
- `GET /items/{id}` (`ETag: rev`) · `GET /items?space=&kind=&state=&project=&owner=&context=`
- `POST /ops` — submit one or more ops (web, offline replay and CLI all use this).
  Returns the applied ops, or the error that rejected them (OFFLINE.md §3).
- `GET /items/{id}/comments` · comments are created via ops (a comment may carry `topic`, the key of a decision of an agent's task, and a person's `status: decided` under it: COLLAB §6)
- `POST /attachments` (multipart) → `{sha256, mime, size}` · `GET /att/{sha}` · `GET /att/{sha}/thumb`
- `GET /search?q=` · `GET /engage?...`
- `GET /done?days=|from=&to=&space=&area=&project=&who=&dropped=` → what was
  finished in the period, by project (`groups`), with a count per week, read from the
  op log (`core.Finished`): the day is the day of the transition, and what was
  reopened since is not listed.
- `POST /items/{id}/step` `{title, where, link}` · `POST /items/{id}/project` ·
  `POST /items/{id}/delegate` `{to}` (§6.2, `core/grow.go`) · `POST /items/{id}/wording`
  (AI_CONTRACT §3.10)
- `GET /notifications` · `POST /notifications/{id}/dismiss`
- `POST /wizard/{clarify|review|sweep}/start` → `{session, step}` ·
  `POST /wizard/{kind}/{session}/step` → `{step}` or `{done, ops}` (§5)
- Item payloads (items, search, engage, sync) carry `body_html` alongside `body`
  (§3.1).
- Outside `/api/v1`: every UI route returns the app shell, and the embedded
  `web/ui/` assets (JS modules, CSS, Lit bundle, i18n catalogs, manifest, `sw.js`)
  are served as static files.
- `POST /login` `{user, password}` · `POST /logout` · `GET /me` · `PUT /me` (language,
  personal contexts)
- `GET /notes?state=&project=&area=&source=&q=` (answers `sources` too: the document
  sources among the notes, for the filter) · `GET /ideas` · `GET /help`
- `GET /docs` (the user's document sources) · `GET /docs/{source}` → `{user, space,
  entries}` · `POST /docs/{source}/sync` · `DELETE /docs/{source}[?trash=1]`
  (IMPORT.md §8; also open to a token of scope `docs`)
- `POST /signals/flags` `{key, count, text?, url?}` (scope `signal`): one standing
  flag per key with a count, kept in user state and shown with `GET /engage`
  (`flags`); count 0 takes it down. No item, no op.
- `GET /signals?source=` → `{signals: [{key, source, waiting}]}` · `POST /signals`
  `{key, said?, url?}` → `{key, moved}` (`core/signal.go`: an action whose "waiting for"
  is `source:name`, like `gerrit:5208`, waits for a signal; reporting it over makes
  the owner's actions that wait for it `next` by the system actor, via `signal`, with
  a line in their thread. Also open to a token of scope `signal`, and to nothing
  else of that token)
- `GET /inbox` · `GET /projects` · `GET /plan/{project}` · `GET /board?space=&area=&project=&field=`
  · `GET /areas` · `GET /pick?q=` (link picker) · `POST /render` (Markdown preview)
- `GET|PUT /spaces/{id}/templates` (YAML) · `GET /spaces/{id}/options`
- `POST /ops` answers `{ops, prompts}`. A prompt of type `next_action` means a project
  just lost its last open action (§5.3). A create op without an item ID gets one
  from the server.
- Item payloads also carry what the client must not compute: `transitions`, titles of
  referenced items, roll-ups, warnings, and `body_edit` + `refs` (the body with tokens
  shown as `[[Title]]`, and the mapping back).
- Auth: session cookie or `Authorization: Bearer <token>` (COLLAB.md §6). Admin routes
  (`/admin/…`) need the SSH-key challenge; a web session is not enough.
