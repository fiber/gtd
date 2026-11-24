# MILESTONES.md

Build strictly in order. The data model is multi-user and multi-space from M0, even
though collaboration features arrive in M6. Goal: Sven can use the tool daily
(single user, home server) after M2.

## M0 — Core, storage, CLI
- `core/`: types, transition tables, `Apply` with dependency rules (§6.2), project
  liveness (§6.3), date warnings (§6.5), permission checks.
- `store/`: Pebble v2 keyspace, batched op commit, per-space locks, in-memory index,
  blobs, `View(user)` isolation.
- `auth/`: SSH-key challenge over the Unix socket, user and admin bootstrap.
- `cmd/gtd`: `serve` (socket only for now), `user`, `space`, `add`, `grep`,
  `export`, `import --restore`, `snapshot create|list|prune|verify`, `restore`,
  `ops tail`. CLI falls back to direct DB access when no daemon is running.
- **Accept:**
  - Table tests for every transition and dependency case (cycles, unblock, reopen,
    drop).
  - Export → import round-trip golden test (invariant 5).
  - 50k items load in under 3 s.
  - A crash test (kill -9 during a write loop) leaves a consistent DB.
  - Snapshot verify detects a corrupted blob.
  - The same `export` output with and without a running daemon.

## M1 — Web core (single user, GTD loop)
- Login and sessions, the JSON API (SPEC §9) incl. the wizard endpoints and
  server-rendered `body_html`.
- The Lit frontend in `web/ui/` (buildless, D-22): app shell with client-side
  routing and item URLs, `store.js` as the single data layer, one component per
  screen, generic step rendering for wizards, i18n `de`/`en` from JSON catalogs
  with dates via `Intl`, mobile-first.
- Capture (text, camera, file, multi-line split). Clarify wizard (all steps, no AI).
  Engage incl. focus mode. Project plan view (tree, dependencies via drag, roll-ups,
  warnings). Areas. Board. Note view (editor, images inline, attachment chips, link
  picker, URL-paste conversion, fork). Templates (YAML editing, fields, badges,
  tickler fields).
- New note, Process note, and the project thread quick-add (SPEC §5.5; owner requests
  R-1 and R-2 of 2026-11-19).
- `wizard/` pure and table-tested for every Clarify path.
- **Accept:**
  - Process a 20-item inbox on an Android phone with taps only (plus editing the
    next-action text).
  - Build a 3-level project with cross-area actions and dependencies. Completing a
    blocker unblocks the dependent action.
  - The capture page is interactive in under 1 s on a mid-range phone over 4G.
  - All UI strings exist in both catalogs (a test fails on missing keys).
  - The UI loads with no build step: only embedded files, and no request leaves the
    server's origin.

## Notes (between M1 and M2; built after M4 on the owner's priority, 2026-11-19)
- Notes screen with tabs, filters and excerpts; Ideas tab; new note from anywhere;
  editor with live preview, autosave, image paste and drop; template skeletons; the
  tutorial as in-app help (SPEC §5.5).
- **Accept:** a note typed and left without saving is stored; a pasted image appears
  in the note; the notes and ideas lists show nothing from a space the user is not a
  member of.

## M2 — Weekly Review and tickler
- The review wizard (SPEC §5.4), resumable across devices. Tickler resurfacing.
  Weekday banner.
- **Accept:** a scripted review over a fixture walks every step. Finishing a stuck
  kept project is impossible. Deferred items resurface on the right day (injected
  clock).

## M3 — PWA and offline (OFFLINE.md)
Deferred by the owner on 2026-11-19; **built on 2026-11-23** after his direction to
read documents on the go (DECISIONS › "Offline"), wider than first planned.
- Built: manifest and share target; the service worker with one cache per build;
  kept answers of the lists and of the working set's item pages, with age, bounds
  and Settings › Offline; nothing behind the PIN on a device; offline capture queue
  with files; offline done, and add on a plan; `POST /capture` with a token.
- Not built: add on Engage offline (the screen has no add field), the bookmarklet,
  word search over what the device keeps, keeping attachments.
- **Accept:** OFFLINE.md §7 scenarios, automated in `web/offline_test.go` and a
  scripted browser run. Open: on a real phone, share a PDF from the Android Files
  app with and without a connection → it arrives as a capture with the attachment;
  the same checks in iOS Safari.

## M4 — Embeddings and similarity
- Q-2 and Q-3 are answered (DECISIONS): in-process `fiber/ai` on both servers, its
  `cluster` package for similarity. The shared `embedsrv` backend only if wanted.
- Embedder backends, vector storage, job queue, AI status indicator, similarity in
  Clarify steps 1–4, "might belong here", related sidebar, semantic search, PDF text.
- **Accept:**
  - A top-k query over 50k × 768 in under 5 ms.
  - Embedding backend down → UI unaffected, and the queue recovers.
  - Wiping `x/vec` and running `reindex` gives identical results.
  - An isolation test: no similarity result from a non-member space.

## M5 — Obsidian import and unsorted sweep
- The importer (IMPORT.md), clustering, the sweep wizard without AI labels.
- **Accept:** IMPORT.md §7. A run on the real vault, with a report of cluster stats and
  score distributions (incl. de↔en pairs) and proposed thresholds. 5 clusters can be
  swept on a phone in under 5 minutes.

## M6 — Collaboration
- Shared spaces UI (create, members, people), move-to-space, threads, the mention
  picker, notifications ("From others"), delegation accept and hand-back, unassigned
  actions, Waiting For incl. "blocked on X", op history view, undo.
- **Accept:**
  - A two-user test (Sven, Eric) on one server covering delegation, mention, an
    unassigned action completed by the other, an unblock across owners, and a move from
    personal to shared.
  - The isolation suite: every route as a non-member → 404.

## M7 — AI generation
- **First:** ask about Q-1 (generation backend).
- `clarify` preselection, `title`, `cluster_label`, `todo_detect`, `digest`
  (map-reduce), `@ai` thread replies with proposal chips. Optional image
  descriptions.
- **Accept:**
  - 50 fixture captures (de and en): at least 98% schema-valid after retry, and
    injected bad IDs are always rejected.
  - Generation off → all wizards still work.
  - A digest of a 30-note fixture cites only valid sources and finds the planted
    contradictions.
  - `@ai` never sees items from other spaces (test).

## M8 — MCP and service users
- Token scopes, the MCP endpoint and tools, service users, `for:` captures, the
  `append` scope.
- **First:** ask about Q-4 (nuro events). Document a nuro integration example (curl).
- **Accept:**
  - Every tool is gated by scope (test matrix).
  - A capture-only token cannot read anything.
  - A simulated nuro posts a backtest comment with a PNG and a PDF on an
    edge-hypothesis item, and Sven gets the notification.

## M9 — Linked servers (client)
- In the PWA: add a linked server (base URL plus a token with `read` and `ops`
  scopes), account switcher, capture destination by rules (last used per device,
  device default), combined Engage across servers (CORS allow-list on each server).
- **Accept:** with the home PWA and the work server linked, the combined Engage shows
  both. Capture never sends text to a server other than the selected one (a
  network-log test).
