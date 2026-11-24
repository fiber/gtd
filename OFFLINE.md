# OFFLINE.md — the app without a connection

Rewritten 2026-11-19 (D-23, Q-7): capture first, lists as last seen, done and add.
Built and widened 2026-11-23, after the owner's direction to replace Obsidian for
his documents ("YES, gogogo" to: search first, then offline reading): the phone also
holds the pages of the user's working set, so that notes can be **read** on the go.
This file describes what exists. Where it differs from the text of 2026-11-19, the
difference is recorded in DECISIONS.md › "Offline".

Without a connection, on any device the app was opened on while signed in:

1. **The app opens.** Every screen's code, style and texts are on the device.
2. **Read** the working set as it was when the device last reached the server: the
   inbox, Engage with its tabs and places, the projects and their plans, the notes
   list, the calendar and Today, people, and the pages and threads of the items in
   the working set. The title bar says "Offline · as of 14:02".
3. **Capture** anything into the inbox: a line, a long note, photos, files.
4. **Tick off** an action, and **add** an action to a project's plan.

Everything else needs a connection and says so: Clarify, planning, editing titles,
texts and fields, comments, the weekly review, search, AI, calendars' refresh,
hand-over, settings.

No local server, no install beyond the PWA, and no GTD rules in the client: the
server decides what the working set is, the client fetches and shows it.

## 1. What the device keeps

- **The app**: the service worker's cache (§5).
- **Kept answers** (IndexedDB `gtd-offline`, store `kept`): the last answer to a
  read request, by user and request, with the time it was fetched. Only these
  requests are kept: `/me`, `/inbox`, `/engage` (any tab and filter), `/projects`,
  `/plan/{id}`, `/items/{id}`, `/items/{id}/comments`, `/notes` (not when narrowed by
  words or by similarity), `/areas`, `/day`, `/weeks`, `/people`, `/people/{name}`,
  `/agents`. Item pages carry the server-rendered `body_html`, so a note reads
  offline as it does online. Anything else (search, settings, tokens, the map, AI)
  is asked anew each time and is not there offline.
- **Fetched ahead.** After the app starts, after signing in, when the connection
  returns (at most every 15 minutes by itself) and on "Refresh now", the client asks
  `GET /api/v1/offline` and fetches what it names, four requests at a time:
  - the lists: inbox, Engage unfiltered, its tabs Today, Waiting for and Due and
    targets, Engage once per place that has a next action, projects, the plan of
    every active project, notes, areas, Today, the calendar weeks, people (the pages
    of the first 30 by name), agents;
  - the page and thread of: every capture in the inbox; every active or someday
    project; the user's open actions (next, waiting, planned), the 400 changed most
    recently; and the notes that are not archived and were changed in the last 90
    days or belong to an active project, the 300 changed most recently.
  Each item entry has a version (revision and number of comments): what the device
  already has at that version is not fetched again. Lists have none and are always
  fetched.
- **Opened by hand.** Any kept kind of request the user makes online is kept too:
  an old note opened once can be read offline until it leaves the device.
- **Bounds.** 300 notes, 400 actions, 30 people (server side, `web/offline.go`). One
  answer over 2 MB is not kept. Fetching ahead stops when the kept answers reach
  40 MB. What is no longer in the working set and was not fetched for 14 days is
  removed at the next fetch. A request that is not on the device says "Not kept on
  this device".
- **Never kept: what is behind the PIN.** The page and the thread of a confidential
  note and of anything "No sharing" (`core.Locked`) are answered with the header
  `X-Gtd-Keep: no`, whether or not the session has unlocked them; the client does
  not keep such an answer and removes a copy from before. The plan leaves these
  items out and names them (`never`), so that a copy kept before an item was locked
  goes at the next fetch. Their titles appear in lists, as they do online.
  Attachments are not kept either: no file is ever fetched ahead.
  Restricted items that are not locked (cloud AI only, local AI only, no AI) are
  kept: those tiers are about what may go to a model or another server, not about
  the owner's own device.
- **Privacy.** The Privacy switch works offline as online: it is the device's own
  setting, and the kept rows carry the server's `veil` flag.
- **The queue** (store `queue`, §2 and §3), and who is signed in (store `meta`).
- **Whose it is.** Kept answers are stored per user and are removed when the user
  signs out, when the server answers that the session is gone (expired, or the user
  deactivated: the next contact), when another user signs in on the same browser,
  and on "Remove offline data from this device". Signing out with something still
  in the queue is refused with a message; Settings › Offline can send or remove it.
- **Settings › Offline** shows the number and size of the kept answers, the time of
  the last fetch, how many notes and actions the bound left out, what the browser
  counts for the app in all, and the queue; with "Send now", "Refresh now" and
  "Remove offline data from this device".

## 2. Offline capture

The capture page, quick capture (Ctrl+N) and the share target work without a
connection. A capture goes into the queue with its text, its destination (here, a
space, a linked server) and its files as Blobs; the files of one capture may be
20 MB together, more is refused with that reason and nothing is queued. The title bar counts
("2 waiting to be sent"), Settings › Offline lists them.

Sending: as ordinary `POST /capture` multipart, in order, each with a client-made
`op` id, so that a capture sent twice arrives once (`CaptureOnce`). Tried at app
start, when the server answers again, on the browser's `online` event, when the app
comes to the front, and every 60 s while something waits.

- No answer, or the session is gone: it stays. After signing in again the app says
  that things from before are still there, and sends them.
- Refused by the server for another reason (a file too large for it, a destination
  that no longer exists): it stays in the queue marked "refused", with the reason,
  and is not retried by itself. A capture is never dropped except by the user
  ("Remove" in Settings › Offline).

## 3. Offline done and add

- **Done** on a list queues a transition op (`state: done`, with `base_rev`).
- **Add** on a project's plan queues a create op for an action in that project.

Each has a client-made op id and `via: offline`. The kept list is not rewritten: a
queued tick is drawn struck through with "done, not sent yet", an addition as a
pending row at the end of its project. Sent one op per request to `POST /ops`; the
server knows ops by id (`opid/`), so sending twice applies once.

- Applied: removed from the queue, the lists are fetched again.
- Refused: removed, and told once: "Your offline change to <title> was not
  applied: <reason>". Completing what is done already is not told.
- No answer: it stays.

There is no "Add" on Engage (the screen has no add field), so adding to a place's
list offline is not built.

## 4. What is not offline

Editing titles, bodies or fields; comments; Clarify; defer; moving; the review;
search; everything AI. Offline these controls answer "This needs a connection.
Nothing was changed". No merge view exists and none is needed: nothing edits text
offline.

## 5. Service worker and versions

`web/ui/sw.js`, hand-written, scope `/gtd/`.

- **The build.** The server names the set of embedded UI files by a hash of their
  paths and contents. The shell it serves asks for its scripts, styles and the Lit
  bundle under `ui/<build>/…`; the modules load each other and the text catalogs
  relative to themselves, so everything a page runs is of one build. Under that path
  a file is served as immutable; a path of another build is 404.
- **The worker** is served with the build and the list of files written into it,
  so its text changes with every build. On install it fetches the shell (and checks
  that it is of its own build) and every file into the cache `gtd-<build>`, all or
  nothing; on activate it deletes the other `gtd-` caches and takes over.
- **Requests.** A file of the worker's own build: from the cache. The shell (every
  UI route): from the network, and from the cache when there is no answer (or a
  gateway answers 502 to 504). Other `ui/` paths (manifest, icons, a file of another
  build): network, then this build's copy. `/api/` is never touched or cached.
- **Updating.** A new server is picked up at the next load with a connection: the
  shell comes from the network and names the new build, so every module of that
  page is the new one, also while the old worker still controls it. The new worker
  installs in the background. Without a connection the old shell and the old files
  are served together. A page that stays open keeps the modules it loaded. At no
  point does a page get files of two builds.
- The worker does not keep API answers. Those are in IndexedDB, written and read
  by `store.js` only.

## 6. Getting things in from other apps

- **Share target** (Android): the manifest declares it; the worker takes
  `POST /gtd/share`. With a connection the server captures as always; without one
  the worker puts the shared title, text, address and files into the queue and
  opens the inbox.
- **Bookmarklet**, **token capture** (`POST /capture` with a capture token): online.

## 7. Acceptance

Automated: `web/offline_test.go` (the plan, its bounds and versions, what is never
in it, tokens, another user, a deactivated user; the build and the worker; ops and
captures sent twice), and a scripted headless Chrome run against a throwaway
server (recorded in DECISIONS.md › "Offline"):

1. Offline, capture three things, one with a photo → each in the inbox exactly once.
2. Engage, a plan, the notes list and a note show offline what they showed, with age.
3. Offline, complete an action and add one to a plan → both applied exactly once.
4. The queue sent twice creates nothing twice.
5. Completing offline what was dropped meanwhile → told as not applied, queue empty.
6. Reload offline shows the app; so does a reload after the server was upgraded.
7. A locked item is in no kept answer and no cache, also after it was opened unlocked.
8. Sign-out, a lost session and another user leave nothing of the first user's lists.
9. Share target: simulated in the browser (the form the manifest declares).

Not verified: a real phone, iOS Safari (which limits service workers and may evict
storage of an app not used for some weeks), storage eviction under pressure, the
Android share sheet itself.
