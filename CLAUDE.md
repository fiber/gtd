# CLAUDE.md — Agent constitution for `github.com/fiber/gtd`

You are building `gtd`, a self-hosted, multi-user tool that guides people through
Getting Things Done (Capture → Clarify → Organize → Reflect → Engage), organizes
their notes (with similarity search and AI assistance), and lets a small team
or family collaborate on shared spaces. One server process per trust domain (for
example one at work, one at home), with a PWA client for desktop and phone.

Read before writing any code, in this order:
1. `DECISIONS.md` — locked decisions and open questions. Do not relitigate. If one blocks you, stop and ask.
2. `SPEC.md` — domain model, workflows, UI.
3. `STORAGE.md` — Pebble keyspace, op log, daemon/CLI, auth, export, snapshots.
4. `COLLAB.md` — spaces, members, threads, mentions, delegation, service users, MCP.
5. `AI_CONTRACT.md` — embeddings, similarity, clustering, AI tasks and schemas.
6. `OFFLINE.md` — PWA offline snapshot and operation queue.
7. `IMPORT.md` — Obsidian vault importer.
8. `MILESTONES.md` — build order and acceptance criteria.
9. `NON_GOALS.md` — binding exclusions.

## Engineering principles

- **KISS above all.** Few packages, few interfaces, no layers for their own sake. An
  interface exists only where there are two real implementations or a test seam that
  is actually used. No "service", "repository", "manager", "factory" layers, no DI.
- **Go, stdlib first; select dependencies are fine, frameworks are not.** Allowed
  without asking: stdlib, `golang.org/x/...` (incl. `x/crypto/ssh`,
  `x/crypto/ssh/agent`, `x/crypto/bcrypt`, `x/image`, `x/term`),
  `github.com/cockroachdb/pebble/v2`, `github.com/oklog/ulid/v2`,
  `gopkg.in/yaml.v3`, `github.com/yuin/goldmark` (Markdown), and in-house packages
  under `github.com/fiber/*` (notably `github.com/fiber/ai`). A focused library that
  does one job well may be added: propose it with one paragraph of justification and
  wait. What stays out is a framework that takes over the structure of the code, or
  a dependency per button in the UI.
- **No SQL, no ORM.** Pebble is the only database (STORAGE.md).
- **Buildless Lit frontend.** Lit web components as plain JS modules, loaded through
  an import map from a vendored Lit ES module bundle, plus one CSS file with custom
  properties and a hand-written service worker. All of it is embedded via
  `embed.FS`. No npm, no bundler, no TypeScript. No other frontend framework and no
  state-management library. The vendored Lit bundle is the only frontend dependency;
  anything else: propose it and wait.
- **The client is a pure renderer. No GTD logic in JS.** Markdown is rendered and
  sanitized on the server (`body_html`). Wizards are Go step machines that the client
  renders generically by step type. State rules, dependency rules and permission
  checks exist only in Go.
- **Shell out where it is the simple, robust choice:** `pdftotext` (optional) and
  `git merge-file` (text three-way merge; git is a runtime dependency only for this).
- **Pure core, thin edges.** Domain logic (state machine, op application, wizard
  steps, dependency rules, merge rules, permission checks) lives in plain functions
  over plain structs, with no I/O, and is table-tested. Storage and HTTP are thin.
  `core/` and `wizard/` contain no rendering concerns: no HTML, no markup, no
  localized strings. Wizard steps are plain data (step type, question key, options,
  preselection, data).

## Invariants (never violate)

1. **The original capture text is never lost.** `original` is immutable. AI cleanup
   goes to other fields. One exception, by the owner (DECISIONS 2026-12-04): **the
   trash is emptied.** What has lain in the trash untouched for 30 days is removed
   for good by the system: the item, its thread, what the op log says about it
   (each such op is replaced by a line that keeps only that it happened) and the
   files nothing else carries. Invariants 3, 5 and 6 hold for what remains: the
   log still explains the state, and an export restores to the same database.
2. **AI and machines only suggest.** No AI output becomes a state change without a
   human action. Service users (e.g. nuro) may create captures and comments within
   their token scope, and nothing else. With AI unavailable, every workflow still works.
   One exception, by the owner (DECISIONS 2026-11-24): a **signal**. An action the
   user set to wait for `source:name` becomes `next` when a token of scope `signal`
   reports that signal over. It is a rule the user set up per action, not a
   judgement; the token can do nothing else. A second, of the same kind
   (DECISIONS 2026-12-02): an action the user gave away and ticked "close this
   when they are done" becomes `done` when the other side reports its copy done.
3. **Every mutation is an op.** Item/comment state and its op record are written in
   the same Pebble batch. No write path bypasses `Apply`.
4. **Space isolation.** No read or write path exists without a membership check.
   Similarity, search, AI context and MCP results never include items from spaces
   the acting user is not a member of. One exception, by the owner (DECISIONS
   2026-12-04): **one item shared by name.** A member can share a single action,
   project or note with named users (`viewers`). Such a user reads that item, its
   files and its thread and may add thread entries (marked as theirs: they decide
   nothing and answer no agent), through paths that ask
   `core.CanView` for exactly that item (`store/share.go`, `web/sharing.go`). They
   change nothing else and reach nothing else of the space: not what a shared
   project holds, not what the item links to, not search, AI or MCP.
5. **Export is lossless.** `export` → `import --restore` into an empty DB yields
   identical items, comments, attachments and op history.
6. **Attachments are immutable and content-addressed** (sha256).
7. **The UI never blocks on AI or embeddings.** They are asynchronous.
8. **No syntax in text** except `[[…]]` links and `@` mentions, both inserted via
   pickers and stored as tokens (SPEC §3.3). Contexts, dates, states and owners are
   only ever set through UI controls.

## Package layout (do not add top-level packages without asking)

```
cmd/gtd/     main: serve (daemon) and CLI subcommands
cmd/gtdtool/ helpers that run beside gtd on other machines, with a token or a
             link's code only (watch-gerrit, docs sync, agent). No storage: of
             gtd it imports only client and the pure packages core, importer
             and web/linkc (the connecting side of a link); its tests may
             start a server.
client/      the Go library for programs that work with a gtd server through a
             token (capture, report, ask, wait, signals). Its own module
             (client/go.mod), standard library only, no import of anything
             else in this repository; gtdtool is built on it. README.md
             there is its documentation and changes with it.
core/        types, state machine, op application (Apply), dependency rules,
             permission checks, text merge wrapper. Pure.
wizard/      Clarify / Engage / Review / Sweep step machines. Pure.
store/       Pebble keyspace, batches, in-memory index, blobs, export/import, snapshots
auth/        password+sessions, API tokens+scopes, SSH-key challenge auth
embed/       Embedder (fiber/ai or norad), vector cache, similarity, clustering
ai/          generation client, embedded prompt files, schema validation, @ai worker
mcp/         MCP server endpoint
web/         HTTP/JSON handlers, wizard endpoints, server-side Markdown rendering,
             app shell; embeds web/ui
web/ui/      frontend assets (not a Go package): Lit components, one per screen
             (gtd-capture, gtd-clarify, gtd-engage, gtd-plan, gtd-note, gtd-review,
             gtd-board) plus small shared widgets; store.js (the single data layer),
             offline.js (IndexedDB + op queue), sw.js, manifest, one CSS file,
             vendored Lit bundle, i18n/{de,en}.json
importer/    Obsidian vault import
```

## Working rules

- **One milestone at a time** (MILESTONES.md). Done means every acceptance criterion
  passes. Show the evidence: test output, timings, screenshots where it's UI.
- Tests alongside code. Table tests for `core/` and `wizard/` are mandatory. So are
  golden tests for export format and import.
- Run `go vet`, `staticcheck` (if available) and `go test -race ./...` before
  declaring a milestone done.
- Ambiguity: pick the simplest reading, implement it, and record it in
  `DECISIONS.md` › "Agent decisions" (date, decision, one-line rationale). For real
  product questions, stop and ask.
- No speculative generality: no flags, options or extension points that no
  milestone needs.
- Error messages are for an expert operator: precise, with IDs and keys involved.
- **The manual is part of every change.** `web/MANUAL.md` is the user's reference,
  shown under Help. A change a user can see (a page, a button, a rule that shows, an
  option of `gtdtool`, a tool an assistant gets) updates the manual in the same
  commit: the section it belongs to and, if it answers a new question, the "How do
  I…" table. `web/TUTORIAL.md` is the introduction to the method and changes only
  when the daily flow does. `TestManualIsCurrent` fails for a tool, option or page
  the manual does not name.
- Commit messages end with the attribution lines the session requires.
