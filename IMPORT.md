# IMPORT.md — Obsidian vault importer

Sven's vault has **thousands of notes**, organized messily. The import must be
safe, idempotent, and leave everything in the `unsorted` pool for the sweep
(SPEC §5.7). Nothing goes to the inbox (processing thousands of items one by one would
defeat it).

## 1. Command
`gtd import obsidian <vault-path> --space <space> --as <user> [--dry-run]`

Like every write, it runs as ops (`via: import`). It's batched (e.g. 500 items per
Pebble batch) and logged with a single `import` marker op at the start and the end.
`--dry-run` writes nothing and prints the report. The path→ID map is stored in
Pebble (`x/import/<space>/<sha1(path)>` → `{id, content_hash}`). Re-running skips
unchanged files. A changed file updates the body (op) and sets
`imported.reimported_at`.

## 2. Walk
All `*.md` except under `.obsidian/`, `.trash/` and dot directories. Non-Markdown
files are imported only when referenced. Unreferenced ones are listed in the report.

## 3. Per note
- `id`: a ULID whose time comes from frontmatter `created`/`date` if parseable, else
  the file mtime. `created` is the same time.
- `kind: note`, `state: unsorted`, `owner` and `updated_by` = the `--as` user.
- `title`: the first-line H1 if present (removed from the body), else the filename
  without `.md`. `imported.filename` and `imported.folder` (vault-relative directory)
  are kept.
- `original`: the raw file content (invariant 1).
- Foreign frontmatter → `imported` verbatim (incl. `tags`; there's no tag UI).
- `- [ ]` lines become `todo_detect` candidates (not converted).
- `source: {via: import, ref: "obsidian:<vault-relative path>"}`.

## 4. Links and embeds
| Obsidian | Becomes |
|---|---|
| `[[Name]]`, `[[Name\|alias]]` | `[[id]]`, `[[id\|alias]]` |
| `[[Name#Heading]]`, `[[Name#^block]]` | `[[id]]` (anchor dropped, counted) |
| `![[image.png]]`, `![](rel/path.png)` | blob ingest → `![[att:<sha>]]` plus `attachments` entry |
| `![[file.pdf]]`, `[x](rel/file.pdf)` | blob ingest → `[[att:<sha>]]` |
| `![[Other note]]` (transclusion) | `[[id]]` |
| external URLs | unchanged |

Resolution: exact relative path, then a case-insensitive unique basename. Ambiguous or
missing targets keep the original text and are listed in `imported.unresolved_links`.
Links are resolved in a second pass after all IDs are assigned.

## 5. After import
- Enqueue embeddings for all imported notes (background, progress, resumable via the
  content-hash cache, batched).
- AI title restoration is lazy (during the sweep), not bulk.
- Report the cluster stats and score distributions for threshold calibration (M5).

## 6. Report (stdout and `x/import/<space>/report`)
Notes found / imported / unchanged / empty · exact duplicate groups (imported, flagged
for the sweep) · attachments referenced / ingested / missing / bytes deduplicated · links
resolved / ambiguous / missing (top 50 with source) · unreferenced binaries ·
largest notes.

## 7. Acceptance
- A synthetic vault in `importer/testdata/` covering every link and embed form,
  ambiguous names, unicode titles, frontmatter variants and nested folders produces
  golden output (via `export`).
- Importing twice: no new items or ops beyond the marker ops.
- A dry run over 5,000 notes takes under 30 s (excluding embedding).
- A run on Sven's real vault plus a report.

## 8. Documents that live elsewhere (`gtd docs`)

An import brings notes home. A **source** does the opposite: its documents keep their
home (typically a directory in a git repository, written by people or by an agent),
and gtd holds a copy of each as a note that follows its file. One home per document:
the copy is read-only where the file speaks (title, text) and the user's own where
gtd speaks (where it is filed, state, restriction, thread, links to it).

### 8.1 Commands
```
gtd docs sync -source <name> [-space s] [-project id] [-area id] [-restrict tier] [-dry-run] <dir>
gtd docs list
gtd docs remove -source <name> [-trash]
      each also with: -server <url> -token-file <file>     (or GTD_TOKEN)
```
- The machine that has the files runs it. gtd clones nothing, fetches nothing and
  holds no credentials of a repository.
- Without `-server` it talks to the daemon like every other command (socket, SSH
  key; direct access if no daemon runs). With `-server` it needs no data directory:
  it sends an API token of scope `docs` (`gtd token add -docs`, or Settings ›
  Tokens). Such a token may use the `/docs` routes and store files
  (`POST /attachments`) and nothing else; every other route answers 403, and no
  other token may use the `/docs` routes. A deactivated user's token is refused.
- A source has a name (`a-z 0-9 . _ -`, at most 40), belongs to the user who syncs
  it and to one space (default: personal). `-space`, `-project`, `-area` and
  `-restrict` are remembered; a later sync without them keeps them. Syncing a known
  source into another space is refused (remove it first).

### 8.2 Walk
- In a git work tree: what `git ls-files --cached --others --exclude-standard` lists
  under the directory, so `.gitignore` holds. Elsewhere: a plain walk. Either way dot
  files and dot directories are left out, and a symbolic link is not followed.
- Only `*.md` become notes. Left out and listed in the summary: empty files, files
  over 1 MB, files that are not UTF-8 text.
- From git, shown and never used to fetch: the commit checked out and
  `remote.origin.url`, with a user name, password and query taken out of the address.

### 8.3 Per document
- Title: the first H1, else the file name. Front matter as in §3 (`imported`).
  `original` is the file as first seen and stays; later versions are ordinary patch
  ops by the syncing user with `via: docs`. `source: {via: docs, ref: docs:<source>/<path>}`.
- New notes: state `unsorted`, or `filed` if the source names a project or area.
  ID: deterministic from the user, the source and the path.
- The marker `tracked` on the note: `by` (user), `source`, `path`, `hash` (of what
  gtd shows: the file and its links as resolved), `file` (of the file alone),
  `commit`, `remote`, `synced`, and `gone` once it follows nothing.
- Links as in §4, inside the source only: a relative Markdown link (or wiki link) to
  another document becomes `[[id]]`; one that finds no document stays text and is
  counted. A relative image or file of at most 5 MB is attached and shown
  (`![[att:…]]`); a larger or missing one stays text and is counted.
- `Apply` refuses, for every op that is not a sync's: a patch of `title` or `body`
  of a note that follows ("this note follows <source>/<path>: change it there"), any
  patch of `tracked`, creating an item with `tracked`, and taking off an attachment
  the text shows. A client that says `via: docs` on `POST /ops` is not believed.
- A sync updates a note behind the PIN lock (confidential or "no sharing") like any
  other: it is the owner's machine sending the owner's file, and nothing is shown.

### 8.4 Identity, renames, files that vanish
- A document is (user, source, path). The server finds a source's notes by their
  markers, in every space the user is a member of; there is no map beside the items.
  So a tracked note that was moved to another space is still followed, and an export
  carries all a later sync needs.
- Rename: a file at a path nothing followed, whose content is byte for byte that of
  exactly one file that vanished in the same sync, with no other new or vanished file
  of that content, is the same note under a new path. Everything else is one document
  gone and one added (a file renamed and edited in one step, for example).
- Gone: the note is not deleted. Its marker gets `gone: <date>`, it is archived, and
  from then on it is an ordinary note the user may change. If a file appears again at
  that path, the same note follows it again (and leaves the trash if it was there).
- `docs remove` marks every note of the source `gone` and leaves its state alone;
  with `-trash` the notes go to the trash.
- `-restrict` sets the notes' own mark when they are made and raises it on existing
  ones when it is stricter; it never lowers a mark. The space's default and protected
  terms apply by themselves (SPEC §6.8). Tracked notes take part in search,
  similarity, Related, Ask and MCP like every note, subject to their tier. They are
  embedded like every changed item, after the sync has answered.

### 8.5 Bulk and reruns
- The CLI reads and hashes everything, asks the server what it has
  (`GET /docs/{source}`), and sends only what differs: a sync that finds nothing
  writes no op. Files shown are stored first, and only for notes that are sent.
- Notes go in parts of at most 200 or 4 MB (`POST /docs/{source}/sync`, at most 500
  and 16 MB accepted), chunked by the client as the Obsidian import does: no request
  grows with the source, each part is one batch of ops, progress shows on stderr, and
  a sync that stops half way is completed by the next. Renames go with the first
  part, vanished files with the last.
- Summary on stdout: found, added, updated, unchanged, renamed, gone, back; skipped
  with reasons; links resolved and left as text; files attached and left. `-dry-run`
  prints it and writes nothing.

### 8.6 Acceptance
- `importer/testdata/docs_golden`: a synthetic source synced, then synced again after
  an edit, a rename, a deletion and an addition (golden via `export`).
- The same files twice: no ops. Export, restore into an empty database, sync: no ops.
- Table tests for the rename rule and for what `Apply` refuses on a tracked note.
