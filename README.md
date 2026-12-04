# github.com/fiber/gtd — work pack v2

The agent brief for a self-hosted, multi-user GTD tool:
- guided Capture → Clarify → Engage → Weekly Review
- cross-area projects with subproject trees, dependencies and target dates; a project
  can build on others, an action can count for several projects, and items can be in
  several areas
- notes with images and PDFs
- similarity and clustering via embeddinggemma (in-process, or Ollama)
- AI suggestions (local or, at home, a cloud model) and `@ai` in item threads
- shared spaces with mentions and delegation
- service users and MCP
- PWA that opens, reads the working set and captures without a connection
- Pebble v2 storage with lossless export and snapshots

To use the tool, read `web/TUTORIAL.md` (the app shows it under Help). To build it, start with `CLAUDE.md`. Answer the open questions in `DECISIONS.md` (Q-1 to Q-5)
when the milestone that needs them comes up. The agent is instructed to ask.

| File | Purpose |
|------|---------|
| CLAUDE.md | Agent constitution: principles, invariants, package layout, working rules |
| DECISIONS.md | Locked decisions D-01–D-26, open questions, agent decision log |
| SPEC.md | Domain model, item record, text tokens, workflows, rules, templates, UI, API |
| STORAGE.md | Daemon/CLI, Pebble keyspace, ops, index, blobs, SSH-key auth, export, snapshots |
| COLLAB.md | Spaces, threads, notifications, delegation, service users, scopes, MCP |
| AI_CONTRACT.md | Embedding backends, similarity uses, clustering, AI tasks and schemas |
| OFFLINE.md | The app without a connection: what a device keeps, the queue, the service worker |
| IMPORT.md | Obsidian importer |
| MILESTONES.md | M0–M9 with acceptance criteria |
| NON_GOALS.md | Binding exclusions |

Deployment shape: two servers running the same binary.
- **Home:** the family; personal spaces and shared ones such as "Family".
- **Work:** the team; personal spaces and a shared team space with its areas.

## Going live

Build one binary and copy it to the server. It needs nothing else there, except the
embedding model's files if you want similarity.

```sh
GOOS=linux GOARCH=amd64 go build -o gtd ./cmd/gtd     # arm64 works the same way
scp gtd server:/usr/local/bin/gtd
```

On the server, as the user gtd runs as:

```sh
export GTD_DATA=/var/lib/gtd      # keep the path short: the daemon's Unix socket lives in it
gtd user add -init -name Robin -ssh-key ~/.ssh/id_ed25519.pub robin   # -init creates the database
gtd user passwd robin             # the first web password; afterwards everyone changes their own in Settings
gtd user add -name Dana dana && gtd user passwd dana
gtd space create -name Family family robin dana       # a shared space, optional
```

**Dissolving a shared space.** If a shared space turned out to be one person's
work, Settings › Administration can dissolve it: choose the member whose own space
takes everything, read the preview (how many items, and whose open actions become
"waiting for" that person), then confirm. Areas, projects, threads and history move
as they are; an area named after the space is made to hold them. Nobody is in the
shared space afterwards. From the command line: `gtd space dissolve -dry-run <space>
<user>`, then without `-dry-run`.


`$GTD_DATA/config.yaml`:

```yaml
admins: [robin]                   # who may add users and spaces and take backups
server:
  name: home
  base_url: https://example.org/gtd/   # https makes the session cookie Secure
  listen: 127.0.0.1:8640
snapshots: { schedule: daily, keep: { daily: 14, weekly: 8 } }
embed: { provider: internal, model_dir: /srv/models/embeddinggemma-300m }
# or: embed: { provider: ollama, url: "http://127.0.0.1:11434", model: embeddinggemma }
```

**Notices on phones.** A user can turn on notifications per device (Settings).
The server then posts to the push service of that browser's maker, over HTTPS:
`fcm.googleapis.com` (Chrome, Edge, Android), `*.push.apple.com` (Safari,
iPhone), `updates.push.services.mozilla.com` (Firefox), `*.notify.windows.com`.
It posts to no other host a device names. The text is encrypted for the device.
The key the server signs with is made at the first start
(`push_p256.pem` in the data directory, mode 600): back it up with the database,
or every device has to be turned on again. Behind a web proxy the requests go
through `proxy:`; if the proxy does not let them out, no notices arrive and the
log says so (`gtd: push: …`).

A server that reaches the internet only through a web proxy names it in the same
file. The link to another gtd server and a cloud model then go through it, and
calendars too if you say so (they are otherwise fetched directly, and only from
public addresses):

```yaml
proxy: "http://proxy.example:3128"
no_proxy: [internal.example]      # hosts that are reached directly all the same
calendars: { via_proxy: true }
```

**Sign-in by the web server in front.** Where a site already signs its users in
and its web server tells each application who they are in a request header (what
Gerrit calls `auth.type = HTTP`), gtd can take the same header in place of its own
passwords:

```yaml
auth:
  header: User-Name                  # the header that names the signed-in user
  secret: "a long random string"     # the web server must send it as Gtd-Proxy-Secret
  users:                             # the site's sign-in names → gtd user ids
    rsmith: robin
    dana.lee@example.org: dana
  trusted: [10.1.2.3, 10.1.4.0/24]   # where the web server connects from
  logout_url: https://example.org/auth/logout
```

- **`users`** translates the site's names into gtd's. If it has entries, only the
  names listed there are signed in. Left out, a sign-in name must be a gtd user id.
- **Whoever the site names and gtd has no account for has no access:** the page
  says so, and there is no password form behind it either. The page shows the name
  the web server sent, and gtd's log says once in a while which name was refused
  and why (not listed in `users`, or listed for a user that does not exist): look
  there first when a sign-in that should work is refused.
- **`trusted`** lists the addresses or networks the web server connects from. The
  header counts only for requests from there; from anywhere else it is ignored and
  gtd's own sign-in applies. Left out, only this machine is trusted, and gtd must
  listen on `127.0.0.1`. With `trusted`, gtd may listen on another address, for a
  web server on another host; then the secret matters all the more, and the
  connection between the two should be one nobody else is on.

A request with that header (and the secret) is that user's: gtd starts its own
session for the account of that name. Accounts are still made by an admin; a name
without an account is refused. This is only safe because nobody but the web server can reach gtd with that header:
gtd refuses to start with `auth.header` unless it listens on `127.0.0.1` or
`auth.trusted` says where the web server connects from. The web server must set the
header itself on every request. Without
`secret`, any program on the same machine could pose as any user, and gtd says so
at start. Requests with an API token (agents, `gtdtool`) do not use the header.

The web server needs two things for `/gtd/`: the same protection and header as the
other applications, and a way past the site's sign-in for what a program sends,
since a program cannot fill in a login page. Three kinds of request are a
program's:

- anything with a gtd token in its `Authorization` header: assistants (`/gtd/mcp`),
  `gtdtool`, capture shortcuts;
- `POST /gtd/api/v1/link`: what a linked server or an agent's runner sends. It is
  sealed, with the token inside, so there is no header to go by;
- `GET /gtd/api/v1/outbox/wake`: the WebSocket a linked server or runner listens
  on, entered with a one-time ticket.

gtd checks each of them itself, and never looks at the sign-in header for them.
With nginx:

```nginx
location /gtd/ {
    error_page 418 = @gtd_program;
    if ($http_authorization ~ "^Bearer gtd_") { return 418; }   # tokens: no site sign-in

    # … here: what protects the other applications, and sets $user …
    proxy_set_header User-Name $user;
    proxy_set_header Gtd-Proxy-Secret "a long random string";
    proxy_set_header Host $host;
    proxy_pass http://127.0.0.1:8640;
    client_max_body_size 500m;
}
location = /gtd/api/v1/link        { error_page 418 = @gtd_program; return 418; }
location = /gtd/api/v1/outbox/wake { error_page 418 = @gtd_program; return 418; }
location @gtd_program {
    proxy_set_header User-Name "";
    proxy_set_header Gtd-Proxy-Secret "";
    proxy_set_header Host $host;
    proxy_http_version 1.1;                       # for the WebSocket
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $connection_upgrade;
    proxy_read_timeout 300s;
    proxy_pass http://127.0.0.1:8640;
    client_max_body_size 500m;
}
```

(`$connection_upgrade` is the usual `map $http_upgrade $connection_upgrade { default
upgrade; '' close; }`.) These requests reach gtd from the whole network the web
server serves, without the site's sign-in in front: what protects them is the
token, which can be revoked in Settings and, for an assistant, is limited by its
type and area.

Where the site's sign-in is an auth service asked with `auth_request`, three things
have cost time in practice:

- **Ask through the same auth location as the other applications**, and send
  programs around it (the `418` detour above). A copy of that location for gtd must
  set every header the original sets: an auth service may need one of them, such as
  a key, to accept the session cookie at all, and without it refuses everyone who
  is signed in. Never put the exception for gtd tokens into the shared location:
  the other applications do not check gtd tokens.
- **The redirect to the login is for the auth check only.** With
  `error_page 401 403 = /login-redirect;` also set `proxy_intercept_errors off;`,
  or gtd's own 403 (someone without an account in gtd) becomes a redirect too, and
  the login page and gtd send the browser back and forth.
- **Uploads need room in the auth location too.** nginx checks the size of the
  request again for the `auth_request` subrequest, against that location's own
  `client_max_body_size` (1 MB if unset). A larger attachment then fails with 500
  and `auth request unexpected status: 413` in the error log, although the gtd
  location allows it. In the auth location set `client_max_body_size 0;`, and
  `proxy_pass_request_body off;` with `proxy_set_header Content-Length "";` so
  the file is not sent to the auth service.
- **If gtd and the web server are on different hosts**, gtd listens on a network
  address and `auth.trusted` must name the web server's address (an address or a
  network, not a host name).

An account that has no gtd password is not asked for one where gtd otherwise asks
again (Administration, showing a calendar's address); one that has a password is.

An admin is whoever the config lists. In the browser an admin manages users and
shared spaces under Settings › Administration, after giving their password again.
On the command line, admin commands need that user's SSH key (`gtd user key-add`), or
direct access to the data directory while the daemon is stopped.

```sh
gtd user list                     # status, how they log in, last web login, last seen
gtd user deactivate dana          # lock out: sessions end; password, tokens and SSH keys are refused
gtd user activate dana            # let in again; nothing was deleted
gtd user rename dana "Dana D."    # the display name; the id never changes
```

The admin sees when each user last logged in on the web and last used it (to five
minutes). Tell your users. Captures by token and command-line use do not count.
A deactivated user keeps their items and stays a member of their spaces; others
can still see and assign to them. The same is under Settings › Administration.

Run it under systemd (`/etc/systemd/system/gtd.service`):

```ini
[Unit]
Description=gtd
After=network.target

[Service]
User=gtd
Environment=GTD_DATA=/var/lib/gtd
ExecStart=/usr/local/bin/gtd serve
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

Put nginx with TLS in front. gtd lives entirely under `/gtd/`, so it can share a host
with other things; the proxy forwards that one path unchanged:

```nginx
location /gtd/ {
    proxy_pass http://127.0.0.1:8640;
    proxy_set_header Host $host;
    client_max_body_size 30m;    # attachments are up to 25 MB
}
```

`client_max_body_size` is the largest request nginx lets through; without the line
it is 1 MB and every larger attachment fails with 413. 30 MB covers attachments.
Moving an area to another server sends the area with all its files as one upload
(gtd takes up to 2 GB there): if you use that, set the limit to what your largest
area needs, for example `500m`, as the examples below do.

Then, with the daemon running and your SSH key in the agent:

```sh
gtd import obsidian -dry-run ~/vault    # report only; without -dry-run: import as unsorted notes
gtd snapshot create && gtd snapshot verify
gtd export /backup/gtd-$(date +%F)      # a full, lossless export; `gtd import -restore` reads it
```

To upgrade, replace the binary and restart the service. Browsers and installed
apps pick the new version up at their next load with a connection; a device that is
offline keeps running the version it has, whole (OFFLINE.md §5).

### On a phone, and without a connection

**Installing.** Open gtd in the phone's browser and sign in. Android (Chrome): menu ›
"Add to home screen" or "Install app"; gtd then also appears in the share sheet of
other apps. iPhone (Safari): Share › "Add to Home Screen". The app needs `https`
(or `localhost`): browsers allow a service worker nowhere else.

**What works without a connection**, on any device where you opened gtd while
signed in:

- the app opens, and the title bar says "Offline · as of 14:02";
- reading: inbox, Engage with its tabs and places, projects and plans, the notes
  list, calendar and Today as last fetched, people, and the pages and threads of
  your inbox, your open actions (up to 400), your projects, and the notes you
  changed in the last 90 days or that belong to an active project (up to 300).
  Anything else you opened while connected is there too;
- capturing, also with photos and files (up to 20 MB per capture), from the capture
  page, quick capture and the share sheet. The title bar counts what waits
  ("2 waiting to be sent"); it is sent once when the server is reachable again,
  also after the app was closed, and after signing in again if the session ended;
- marking an action done, and adding an action to a project's plan.

**What does not:** editing, comments, Clarify, the review, search, AI, files and
images in notes, and older notes you never opened ("Not kept on this device").
These say that they need a connection, and nothing is changed.

**What is never on a device:** the text, thread and files of anything behind the
PIN (confidential notes, everything "No sharing"). Their titles appear in lists as
they do online.

**Removing it.** Settings › Offline shows how much the device holds and what waits,
with "Refresh now" and "Remove offline data from this device". Signing out removes
it too, and so does the server at the next contact once a session has ended or a
user was deactivated. Until that contact a lost phone shows what it kept: the
phone's own lock is the protection. Nothing of one user is shown to another who
signs in on the same browser.

Not tried on a real phone yet. iOS may clear the stored data of a web app that was
not used for some weeks; the app then fetches it again when opened with a connection.

### Confidential notes

A note can be marked **Confidential** (in its Details). Its text, files and thread
then show only after you enter your PIN (Settings › "PIN for confidential notes";
setting it asks for your password), for five minutes, in that browser. Everything
else sees the title and nothing more: lists and excerpts, search (it is found by
its title only), the similarity index, every AI request, assistants over MCP, and
the listing of ops. Behind the lock it cannot be edited, and the mark cannot be
taken off.

It is discretion, not a vault. The text is stored like any other: whoever can read
the server's database, a snapshot or an export can read it, and versions from
before a note was marked stay in its history. Keep passwords and the like in a
password manager. Each user has their own PIN; in a shared space a confidential
note opens for every member with theirs.

### What comes next

On a wide window the title bar says how much time your calendar leaves: "1 h 12 min
free" and the next appointment, or until when the current one runs, with its Join
link. All-day entries and what the calendar marks as free do not count. Neither does
an appointment you mark **For information only** (the … on its row): a child's
training that someone else takes them to stays on your calendar and takes none of
your time, this once or every time it repeats.

A calendar can be marked **Evening before** (Settings › Calendars). What it holds
tomorrow then also shows today as "this evening": a bin that is collected at six in
the morning goes out the night before, and nobody has to make an action for it.

### Search

Search looks by words and by meaning at once, while you type. What contains the
words is there immediately; what says the same in other words follows a moment later
and is marked "close in meaning". A title that is what you typed comes first. Each
hit shows the passage that matched and opens the note there, also in a long note.
In a note, select a few sentences and choose **Find similar** to see the passages of
other notes that say something close, each with **Link**. The Notes page lists 50
notes at a time (**Show more**).

The first start after an upgrade from before 0.21 builds the index again by itself
(long notes are now indexed up to 180,000 characters, before it was 24,000). Until it
is done, search finds by words and says that the index is being built.
How close "close" is depends on the embedding model: `similarity.search_threshold`
(default 0.30) is the floor for search and Find similar, `suggest_threshold`
(default 0.60) the one for what gtd suggests unasked.

### Structure for notes

Four things on the Notes page and on a note help with a large pile of notes, none of
them needs a language model, and none changes anything until you say so:

- **Related notes** on a note's page: the notes nearest in meaning, with a one-tap
  **Link** that adds them under "See also". Needs the similarity index (`embed:`).
- **Suggest links**: where a note names another note's title, or still carries a
  `[[wiki link]]` or a Markdown link to a file from before an import, gtd offers to
  make it a real link. Accept one by one on the note, or note by note on the page.
- **Map**: your notes placed by what they are about and grouped into clusters. Up to
  2,000 notes; drawn on the server from the index's vectors. It shows the two
  strongest differences among your notes, so read it as a hint, not a measurement.
- **Thin notes**: notes that are empty, only repeat their title, hold only links, are
  copies of an older note or have fewer than 12 words; and, apart, notes that say
  nearly the same as another. Tick, then Archive or Trash, with Undo. **Keep** takes a
  note off the list for good.

### AI (optional)

gtd asks a language model only when someone presses an AI button, and only with the
text of a space that allows it. What comes back is always a proposal that you accept
or ignore. The buttons:

- **Suggest task lines** on a note: proposes `- [ ]` lines for the commitments in the
  text; you tick the ones you want, and Process note takes it from there.
- **Suggest** in Clarify: proposes what the capture is, a cleaner title, a project,
  place, time and energy. Each shows as "Suggested" at its field; a tap takes it.
  For a forwarded mail it proposes what the mail asks for, and a deadline only if
  the mail states one.
- **Suggest for all** on the Inbox page: the model reads the captures that have no
  proposals yet (30 per press, four at a time). Clarify then opens each of them with
  its proposals marked ✦; `Alt+T` takes them all and Enter saves. The proposals wait
  on the server with the capture and go when it is clarified or changed.
- **Suggest** in Engage's "Give them a place": proposes place, time and energy for
  the actions without a place, marked with ✦; accept per action or all.
- **Propose steps** on a project's plan: proposes the next three to six steps in
  order. You tick and reword; "Add" puts them into the plan, each waiting for the one
  before, so only the first shows in Engage.
- **Propose decisions** on the list above the weekly review ("Before you start"):
  the list of what has not moved needs no model; with one, each entry gets a proposed
  decision, which you take or not in the review itself.
- **Brief me** on a person's page (Engage › People): a short briefing from what you
  want to raise, what you wait for and what changed since you last talked. After the
  talk, **Suggest what is settled** marks the items your notes settle and proposes
  task lines; you tick and save.
- **Draft a follow-up** on an action you wait for: a short message to copy into your
  mail or chat. gtd sends nothing.
- **Ask** on the Notes page: a question answered from your own notes, with the notes
  it rests on. It needs the similarity index (`embed:`); only the passages of the
  nearest notes are sent, and only from spaces that allow the model.
- **Propose a structure** on a note: headings and lists for a wall of text, shown
  beside the note as it is. The server checks the proposal before you see it: every
  sentence must still be there in its own words and nothing may be added but
  headings; otherwise it is discarded and you are told. A short summary on top is
  marked as the model's and can be left out.
- **Name the clusters** on the Notes map: short names for the groups, from note
  titles only. Without it the groups are named by the words their titles share.

The config is the same as nuro's: one provider and one key per server.

```yaml
ai:
  provider: anthropic        # or gemini
  api_key: "…"
  # model: claude-opus-5-5   # optional; that is the default for anthropic,
  #                          # gemini-3.8-flash for gemini
```

`config.yaml` then holds a secret: `chmod 600` it (the daemon says so at start if
others can read it). Every user who presses an AI button uses this key, unless they
have set up their own.

**A model on your own machines.** With `provider: local` gtd talks to a model
server of yours over the chat-completions API (`POST <url>/chat/completions`, as
vLLM, llama.cpp, Ollama, LiteLLM and others offer it):

```yaml
ai:
  provider: local
  url: http://ai-farm.internal:8000/v1   # the server's address up to /v1
  model: gemma4-32b                      # the name the server knows the model by
  # api_key: "…"                         # only if the server wants one
  # max_tokens: 4096                     # output cap; that is the default for local
```

This is the provider that counts as local: text marked **Local AI only**, which is
the default for everything, goes to it and to no cloud model. gtd takes your word
for it: it cannot check where the address leads. If `proxy` is set, put the model
server's host into `no_proxy`, or the requests go to the web proxy. A smaller model
follows the prompts less strictly than the large cloud models; what does not fit
the expected shape is rejected, so a button may answer "nothing usable" where a
cloud model would have answered.

**A model server behind a sign-in.** Where the farm asks for a token from a
sign-in service (OAuth2 client credentials, as Keycloak offers it, in front of
NVIDIA NIM or vLLM for example), name the service and the client in place of
`api_key`. gtd fetches a token, uses it until shortly before it runs out, and
fetches the next:

```yaml
ai:
  provider: local
  url: https://gemma.ai-farm.example/v1
  model: google/gemma-4-31B-it
  token_url: https://sso.ai-farm.example/realms/llm/protocol/openid-connect/token
  client_id: my-team
  client_secret: "…"                     # a secret: chmod 600 config.yaml
  # insecure_skip_verify: true           # only if the farm's certificates are not signed by anyone this machine knows
proxy: "http://proxy.example:3128"       # only if the farm is reached through a web proxy
```

`insecure_skip_verify` holds for the model server and the sign-in service and
for nothing else gtd talks to. A server has one model: where the farm offers
several, name the one that follows instructions best.

**Speech to text.** A recording (a capture spoken on a phone) gets a
**Transcribe** button where a speech model is set up. The server's is the
`speech:` section; it is asked with `POST <url>/audio/transcriptions`, the
protocol OpenAI defined and that Whisper servers (faster-whisper, whisper.cpp),
vLLM, LiteLLM and NVIDIA's speech services answer:

```yaml
speech:
  url: http://127.0.0.1:8000/v1
  model: whisper-large-v3
  local: true                 # it runs on our own machines
  # api_key: "…"              # or token_url, client_id, client_secret as under ai:
  # insecure_skip_verify: true
```

With `local: true` recordings of items marked "Local AI only" may go there;
without it the server counts as a service elsewhere. A user can instead enter
their own service (OpenAI or Groq) with their key under Settings › AI; that
one is never local. Recordings are sent only on a user's press.

**Each user's own provider.** Under Settings › AI a user can enter their own provider
(Anthropic or Gemini), API key and, if they want, a model. Their AI buttons then use
their account and not the server's; removing it falls back to the server's. The
`ai:` section is optional: without it, only users with their own setup have AI
buttons. The key is stored in the server's database, is never shown again and is not
part of an export, but whoever runs the server can read it there, like everything
else.

Each space has an AI setting (Settings › What may leave): **Never**, **Only a model
on our own machines** (the default) or **Also a cloud model**. It is the space's
default: the least restriction of everything in it. Anthropic and Gemini are cloud
models, so until a space is set to "Also a cloud model", nothing of it is sent to
them.

### What may leave: restrictions

A policy that allows cloud AI for work but not for certain information (customer
details, say) needs the control on the item, not only on the space. Every capture,
action, project and note has one of four restrictions:

| Restriction | Cloud AI, cloud assistant, cloud agent | AI, assistant or agent on our own machines | A person: their linked server, another space |
|---|---|---|---|
| **Cloud AI allowed** | yes | yes | yes |
| **Local AI only** | no | yes | yes |
| **No AI** | no | no | yes |
| **No sharing** | no | no | no: it stays in its space, and behind your PIN |

What holds for an item is the strictest of:

- its own mark (item page › Details › Restriction, or the Restriction field in
  Clarify);
- the project it is in, and the projects above that one (not the projects an action
  also counts for, and not the projects a project builds on);
- the space's **protected terms** (Settings › What may leave: customer names, domains,
  contract numbers, comma-separated, at most 200). An item that mentions one as a
  whole word, upper or lower case, in its title, text or original capture is raised
  to the tier you choose for the list (Local AI only by default);
- the space's AI setting, as the default for everything in it;
- for a confidential note, at least "No AI".

The item's page says which tier holds and why ("Local AI only, because of the project
Data store").

Every exit asks the same gate, item by item:

- **gtd's own AI buttons**: whether the model is a cloud model or runs on your own
  machines decides. A request about one item is refused with the reason; a request
  over many (the inbox, Engage's labels, a project's steps, the review briefing, a
  person's briefing, Ask) leaves out what is restricted and says how many.
- **Assistants (MCP)**: a token says where its assistant runs (Settings › Tokens, or
  `gtd token add -mcp -local`); without that it counts as cloud. What the assistant
  may not read it gets as an entry titled `Confidential [REDACTED]` with its id,
  kind, state, dates and the tier, and nothing else: no title, text, thread, name or
  file. A search never finds such an item, and the assistant cannot comment on it.
- **Agents**: a link an agent's runner collects from has the same cloud/local setting
  (Settings › Linked servers). Handing over to it, by the button or by "Waiting for:
  <agent>", is refused before anything changes.
- **People**: sending or handing over to a person's server and moving into another
  space are refused only for "No sharing".

"No sharing" also means PIN-locked, exactly like a confidential note: text, files and
thread open only in a browser unlocked with your PIN, and behind the lock the
restriction cannot be lowered. The Confidential tick box on a note remains the way to
get the lock without restricting sharing.

With the **Privacy** switch in the title bar on, everything that is not "Cloud AI
allowed", and every confidential note, shows as "Confidential [REDACTED]" in lists and
on its own page. That is for sharing your screen: display only, no PIN, the data is
still in the browser.

Be clear about what this is. **It is mechanical: it cannot judge content.** An item
nobody marked, in an open project, that mentions no listed term, in a space set to
"Also a cloud model", goes out. Nothing changes for what stays on your server: your
own lists and search, export, snapshots and the similarity index. If `embed:` points
at a remote service, texts are sent there for indexing whatever their restriction
(only "No sharing" and confidential items are indexed by title alone); use a local
embedding model if that matters. Tokens and agent links that existed before count as
cloud until you say otherwise, and since spaces default to "Only a model on our own
machines", such an assistant sees redacted entries until the token is marked as local
or the space is opened.

### Calendars

gtd shows the appointments of your calendars on Engage's **Today** tab, above what is
due: the fixed points of the day, from a 1:1 to taking the bins out. It reads
calendars and manages none. Nothing can be created or changed from gtd, and nothing is
written back.

A calendar hands out a link for this (an "ICS" or "iCal" feed). Add it under
Settings › Calendars with a name of your choice:

- **Outlook / Office 365** (Outlook on the web): Settings › Calendar › Shared
  calendars › Publish a calendar › choose the calendar and how much detail › Publish,
  then copy the **ICS** link. An organisation can switch this off; then there is no
  link to get.
- **Google Calendar**: Settings › the calendar on the left › Integrate calendar ›
  **Secret address in iCal format**.

The link is the only protection of such a feed: whoever has it reads the calendar,
without signing in. gtd treats it like a token: it is stored on the server, never
shown again (only its host is), and it is not part of an export. Publishing a work
calendar may be against your employer's rules: check before you do.

How it behaves:

- The daemon reads each feed every 15 minutes and when it starts, over https only,
  and keeps the appointments in memory. Nothing of a calendar is written to the
  database except the list of feeds. Published feeds themselves lag behind the
  calendar (Outlook and Google refresh theirs on their own schedule).
- It does not fetch from its own machine or network (loopback, private and
  link-local addresses are refused), and goes straight to the host, not through a
  proxy.
- Repeating appointments are followed for daily, weekly, monthly and yearly rules as
  calendars usually write them. A rule gtd does not understand is shown once, at its
  first date, and Settings says how many there are. Times in a zone nobody knows are
  read as UTC and counted the same way.
- An appointment whose title names someone gtd knows (a member of a shared space,
  one of your people) links to what you have with them.
- **Privacy** in the title bar hides titles and places, leaving the times.
- An assistant connected through MCP can read the appointments (`list_events`) and
  nothing more.
- Where the calendar says how to join a meeting online, the appointment has a
  **Join** link: only for https addresses of Teams, Google Meet, Zoom and Webex;
  other addresses in a calendar's text are not turned into links. Outlook's
  published feed carries the Teams link only at the detail level "Can view all
  details".

**A calendar that only comes as a file.** Some providers offer no feed, only a file
to download: a municipal waste-collection plan for the year, say. Download the
`.ics` file and add it under Settings › Calendars, "Add calendar file", with a name
of your choice (up to 2 MB). It shows like any calendar. Its row says which days it
covers, and that it is used up once its last appointment is over; when the provider
publishes the next year's file, use "Replace file". Unlike a feed, the file's text is
stored in the database (for you alone, not exported), because there is nowhere to
read it again after a restart.

**Who a call is with, and what it is for.** Where a calendar lists the participants
of an appointment (Settings › Calendars says on how many appointments a calendar
does; a published Outlook feed needs the detail level "all details" for it), gtd shows
the people it knows as small chips with their initials, `MB` `EL`, and everyone else
as a count, `+13`. A chip opens that person's page.

- **Telling people apart.** A calendar knows people by mail address, gtd by the
  names you gave them. On a person's page, under "How calendars know them", pin one
  or more addresses to the person; if they are one of your contacts, the contact's
  addresses are offered with one tap, and "Which contact this is" says so where the
  names differ ("Gary" is the contact "Gerald East"). An address pinned to a person
  decides, so two Garys are no problem. Without a participant list, or when nobody
  on it is recognised, gtd goes by the names in the title, as before.
- **Your own addresses** (Settings › Calendars, "My mail addresses") are left out of
  the chips and the counts. gtd suggests the address that is on most appointments.
- **Small calls.** A call with up to four people including you is small: there a
  person's chip also says how many things you have to raise with them, and the call
  is listed on their page under "Next calls". Larger meetings show initials and a
  count only: they are not the place to talk something through with one person.
- **By hand.** The "…" at the end of an appointment opens a small box: say whom it
  is with (names, separated by commas) and which of your projects it belongs to, for
  this one time or for every time it repeats. What you say there counts instead of
  what the calendar and the title say.
- **A project's appointments.** An appointment linked to a project shows the project
  as a chip, and the project's plan page lists its appointments of the next two
  weeks. There and in the box, **Prepare** makes an action "Prepare: …" in the project
  with the appointment's day as its target, and **Notes** makes a note in the project
  to write in; each is made once and opened after that. Nothing is made by itself.

All of this is yours alone and stays on this server: pinned addresses, your own
addresses, and what you said about an appointment are not exported, not seen by
other members (a project in a shared space shows its appointments only to the one
who linked them), and go to no AI model. An assistant over MCP gets the names of the
people gtd knows on an appointment, the count of others and the project, never an
address.

### Contacts and birthdays

Upload your address book as a vCard file (`.vcf`) under Settings › Contacts, to have
the way to reach someone where the work is:

- **Google Contacts**: Export › vCard.
- **iCloud Contacts**: select all › Export vCard.
- **Outlook**: People › Manage contacts › Export contacts.

gtd keeps the name, organisation, birthday, phone numbers, mail addresses and
websites of each card, and nothing else (no photos, postal addresses or notes). It is
not an address book: contacts are never edited here, and **a new upload replaces the
whole list**. "Remove all" clears it.

An address book of many years holds a lot that is no longer true. The cleanest way
to keep that out is to export only part of it: give the people you want in gtd a
label or group in the address book (a label "gtd" in Google Contacts, say), and
export that label instead of everything. Since an upload replaces the list, you can
do this again whenever it changes. gtd judges nothing itself, but shows what helps
you judge: a card says when the address book last changed the entry ("last changed
March 2009", where the file has it), and lists the phone numbers in the order
preferred, mobile, the rest, each with its kind, leaving none out.

Where they show:

- **A person's page** (People) has a card: call (`tel:`), mail, website, and for each
  mail address a Teams call and a Teams chat link. These are Teams' own links
  (`teams.microsoft.com/l/call/…` and `/l/chat/…`): they open the Teams app on a
  phone and on a laptop where it is installed, and Teams asks before it calls. They
  only work for people your Teams account can reach. People also has a box to look
  up any contact.
- **An action** can name a contact (Details › Contact, which offers your contacts
  while you type). Its page, and Focus mode, then show that card: "order firewood"
  has the supplier's number and website one tap away. Without a contact of its own,
  an action shows the card of whom it waits for or is to be raised with.
- **Birthdays** are all-day entries on the Today tab and the Calendar page, with the
  age someone turns where the card gives the year, and link to the person's card.
  Someone born on 29 February is shown on the 28th in other years. They show without
  any calendar subscribed. A birthday you do not want to see can be switched off on
  the person's page ("How calendars know them" › Birthday); that holds across a new
  upload, and Settings › Contacts says how many are switched off and brings them all
  back.

A name is matched to a contact as a whole, ignoring upper and lower case; a single
word such as "Kim" also finds the only contact whose name begins with it, and
nobody if there are two.

Mind what this is: **other people's phone numbers and addresses now live on the
server**. They are yours alone (no other user sees them, also not in a shared space,
where a colleague sees only the name an action carries), they are not exported, go to
no AI model, and an assistant over MCP gets birthdays (name and age) and nothing
else. Whoever runs the server can read them.

### Capturing from outside the app

A capture-only token can put things into your inbox and can do nothing else: it
cannot read, search or change anything.

```sh
gtd token add -label phone > ~/.gtd-token     # prints the token once
gtd token list                                # ids, labels, last use
gtd token rm <id>                             # revoke
```

From a script, or an Apple Shortcut ("Get contents of URL": POST, header
`Authorization: Bearer <token>`, JSON body with `text`):

```sh
curl -H "Authorization: Bearer $(cat ~/.gtd-token)" -H 'Content-Type: application/json' \
     -d '{"text":"call the plumber about the quote"}' https://example.org/gtd/api/v1/capture
```

### Documents that live elsewhere

Some documents have a home that is not gtd: the design notes in a repository, the
pages an agent maintains under `docs/`, a handbook a team edits. gtd can follow them.
Each Markdown file becomes a note that is a copy of the file: it is found by search,
shows up as related, can be linked, filed, restricted and discussed, and it changes
when the file does. It is not edited in gtd: its page says where it comes from, and
"change it there".

The machine that has the files sends them. gtd clones nothing, fetches nothing and
holds no access to any repository.

```sh
gtd docs sync -source handbook ~/work/handbook/docs       # a name, and a directory
gtd docs sync -source handbook -dry-run ~/work/handbook/docs   # what would happen
gtd docs list                                             # sources, counts, last sync, where from
gtd docs remove -source handbook                          # its notes stay, as ordinary notes
gtd docs remove -source handbook -trash                   # … or go to the trash
```

`-space`, `-project` and `-area` say where new notes go (default: your personal
space, unsorted), `-restrict local|no_ai|private` marks them (see "What may leave").
They are remembered for the source. Running it again is cheap: only what changed is
sent, and a run that finds nothing writes nothing.

- In a git work tree the files are the ones git tracks or would track, so
  `.gitignore` holds; elsewhere the directory is walked. Only `*.md`; empty files,
  files over 1 MB and files that are not text are skipped and listed.
- Relative links between the documents become links between the notes; a link to
  something that is not a document of the source stays as it is. Images and files up
  to 5 MB that a document shows are attached.
- A renamed file stays the same note if its content did not change in the same step;
  otherwise it is one document gone and one new.
- A file that is gone is not deleted in gtd: its note is archived, says since when it
  follows nothing, and is yours to edit from then on.

From a machine that is not the server (a laptop, a build job), use `gtdtool docs
sync`: the same sync in the small program for other machines, with the same options
(`gtdtool docs sync -source handbook -server https://example.org -token-file
~/.gtd-docs-token ~/work/handbook/docs`). `gtd docs sync -server …` does the same
if the server's program is what you have there. Either way use a token that may
do this and nothing else. It cannot read or change anything of yours but the notes
of your sources:

```sh
gtd token add -docs -label "docs from the laptop" > ~/.gtd-docs-token    # on the server, once
gtd docs sync -source handbook -server https://example.org -token-file ~/.gtd-docs-token ~/work/handbook/docs
```

To keep gtd current without thinking of it, a git hook in the repository
(`.git/hooks/post-commit`, executable; the same lines work as `post-merge` after a pull):

```sh
#!/bin/sh
gtd docs sync -source handbook -server https://example.org \
    -token-file ~/.gtd-docs-token "$(git rev-parse --show-toplevel)/docs" >/dev/null 2>&1 &
```

And for an agent that writes documents, one line in its instructions:

> After you write or change a document under `docs/`, run
> `gtd docs sync -source handbook -server https://example.org -token-file ~/.gtd-docs-token docs`.

Settings › Document sources lists your sources with the command for each, and can
remove one. Notes has a filter by source once there is one.

### Waiting for something outside: signals

An action can wait for something instead of someone: write `gerrit:5208` as what it
waits for (a source, a colon, a name without spaces). When a watcher reports that
signal as over, the action becomes a next action again by itself, shows "back today"
on Engage, and its thread says what happened, with a link. Waiting for groups these
by source. gtd asks nobody: a watcher runs outside, where the source is reachable,
and talks to gtd with a token that can do nothing but this.

For Gerrit the watcher is `gtdtool`, a second small binary that needs no data
directory:

```
go build -o gtdtool ./cmd/gtdtool        # or GOOS=linux GOARCH=amd64 … for another machine
```

On a machine that reaches both Gerrit and gtd:

1. In gtd, Settings › Tokens, make a token "Only report signals" (or `gtd token add
   -signal`) and put it in a file, mode 600.
2. Gerrit is asked over its SSH interface, with that machine's own `ssh`. Check that
   `ssh -p 29418 you@gerrit.example.org gerrit version` answers without asking for
   anything. For cron, make a key for this job alone, without a passphrase
   (`ssh-keygen -t ed25519 -N "" -f ~/.ssh/gtd-watch`), register its public half in
   Gerrit (Settings › SSH Keys) and name it with `-key ~/.ssh/gtd-watch`: then that
   key is used and no other. gtdtool reads no key itself; ssh does.
3. Try it: `gtdtool watch-gerrit -gerrit you@gerrit.example.org -key ~/.ssh/gtd-watch -server
   https://example.org -token-file ~/.gtd-signal-token -dry-run` lists every change
   your actions wait for and what it would report. `-port` if it is not 29418.
4. Run it without `-dry-run` every few minutes, from cron:

```
*/5 * * * * gtdtool watch-gerrit -gerrit you@gerrit.example.org -key ~/.ssh/gtd-watch -server https://example.org -token-file ~/.gtd-signal-token
```

It reports merged and abandoned changes; both bring the action back, and the thread
says which. What it sends to gtd is the change's number, that word, and the change's
address; never its subject or text. What gtd tells it is the names of the signals and
how many actions wait for each.

Another source is another small script: `GET /gtd/api/v1/signals?source=ci` lists
what is waited for, `POST /gtd/api/v1/signals {"key": "ci:main", "said": "green",
"url": "…"}` reports one, both with `Authorization: Bearer <token>`.

### Assistants and agents (MCP)

An assistant such as Claude can work with your gtd through the Model Context
Protocol. gtd serves it at `/gtd/mcp` (Streamable HTTP, one JSON answer per POST, no
session), and an assistant gets in with a token you make for it: Settings › Tokens,
"An assistant or agent (MCP)", or `gtd token add -mcp -label claude`.

What such a token can do: read what you can read (inbox, next actions, waiting for,
projects, notes, an item with its thread, search), **capture** into your inbox,
**comment** on an item, and **add a note** when you ask the assistant for one ("write
up what we just worked out as a note in gtd"). Such a note is unsorted, or filed in
the project you name, and marked "Written by an assistant". It cannot change,
complete, move or delete anything, and it
opens no other route of the server. A capture-only token works here too and gets
the capture tool alone. Revoke a token in Settings and the assistant is out.

Tools: `capture`, `comment`, `report`, `ask`, `add_note`, `update_note`, `list_inbox`, `list_next_actions`,
`list_waiting_for`, `list_projects`, `list_notes`, `list_events`, `get_item`,
`get_project`, `search`, `list_agent_work`.

Connect Claude Code (the form `claude mcp add --help` of version 2.1.330 shows; the
token goes into the header):

```sh
claude mcp add --transport http gtd https://example.org/gtd/mcp \
  --header "Authorization: Bearer gtd_…"
```

Claude Desktop and other clients take the same three things: transport HTTP, the URL
`https://example.org/gtd/mcp`, and the header `Authorization: Bearer gtd_…`. (Not
tried with a client other than `curl` and the tests: see DECISIONS.)

**One agent, one area.** A token can be limited to an area: Settings › Tokens, "An
assistant or agent (MCP)", and choose the area under "Limited to an area". Give it
the agent's name as its label ("nis-agent"). The agent with that token

- sees the area's projects (with their sub-projects), the actions and notes in
  them, and the actions and notes that are in the area themselves, together with
  the project each belongs to, that project's notes and its other actions;
- sees nothing else: not the inbox, not other areas or spaces, not the calendar. An
  item outside answers like one that does not exist;
- writes there only: comments on what it sees, notes into the area or one of its
  projects, reports under the token's label whatever name it passes;
- can still capture. A capture goes to your inbox like any other, with the agent's
  name as its source, and Clarify opens with the area set.

So each agent gets the same address and its own token; in Claude Code, add it per
checkout:

```sh
claude mcp add --scope local --transport http gtd https://example.org/gtd/mcp \
  --header "Authorization: Bearer gtd_…"
```

A token without an area stays what it was: it reads everything you can read.

**Decisions.** A plan usually has open points, and you rarely settle one without
asking back. An agent puts each of them to you with `ask`, under a short key
("storage", "api-shape"), with the options and what it would choose. On the task's
page they appear under **Decisions**, one box each: **Ask back** keeps it open and
the agent answers there; **Decide** makes what you wrote the verdict. The agent
reads where each decision stands with its next `ask` or `report`. The spec itself
can be a note the agent wrote with `add_note` and keeps current with `update_note`;
it can replace only notes an assistant wrote, and never over an edit of yours it
has not read.

**Agents that report.** If you run agents (a Claude Code session on a branch, a
nightly job), let them tell gtd where they stand, so that you see in one place which
of them needs you: the **Agents** page. An agent calls `report` with its name, a
stable id for the piece of work, a status (`working`, `needs_you`, `done`, `failed`)
and a line of text. The first report puts the task into your inbox; you file and
date it like anything else, and later reports follow it there. A question shows up
under "From others" and at the top of the Agents page; your reply in the thread is
handed to the agent with its next report. Put this into the agent's instructions
(for Claude Code: the project's `CLAUDE.md`):

```markdown
**A flag instead of an item per event.** Some things outside are not one thing to
wait for but a pile that comes and goes: changes the review bot has passed and that
you still have to look at and merge. For those the watcher sets one flag with a
number, however many there are, and gtd shows it above your next actions until the
number is zero:

```sh
gtdtool watch-gerrit -gerrit you@gerrit.example.org -key ~/.ssh/gtd-watch \
  -server https://example.org -token-file ~/.gtd-signal-token \
  -pending "status:open label:Code-Review=+1,user=reviewbot -owner:self" \
  -pending-url https://gerrit.example.org/dashboard/self
```

`-pending` is a Gerrit search; what it finds is counted, and nothing about the
changes is sent. No item is created and nothing changes state: the flag is a fact
beside your lists, like an appointment.

## Reporting to gtd
You have the MCP server `gtd`. Use its `report` tool so that I can see where your work stands:
- agent: "claude-code"; session: this repository and branch, the same every time.
- When you start a task that will take more than a few minutes: status "working", title = the task in a few words.
- When you cannot go on without my answer: status "needs_you", message = the question, first line short. Then stop and wait.
- When you are finished: status "done", message = what you did and what I should look at.
- When you give up: status "failed", message = why.
The answer to `report` has `user_wrote`: what I replied in gtd since your last report. Read it before you go on.
Follow-ups I should do later (not part of this task): `capture` each one, one per call.
Do not report every step.
```

**Handing an action to an agent** (`gtdtool agent`). An action can also be given to an
agent the way it is given to a person on another server (see Linked servers): it
stays on your Waiting for list, and the agent's answer comes back into its thread.
The runner is the other end of a link:

You can have several agents, each with its own link and its own runner: name the
links after where they work, for example `Claude@Work` on the office machine and
`Claude@Home` on the one at home. Once a runner has collected from a link, gtd knows
it is an agent's, and from then on **"Waiting for: Claude@Work" is enough**: setting
an action's "Waiting for" to that name (it is offered with your people; upper and
lower case do not matter) hands the action to that agent, exactly like "Hand over".
A link to a person's server is never handed to by its name alone. An assistant
connected through MCP can ask what waits for it by name (`list_waiting_for` with
`on`).

1. In Settings › Linked servers add a link, say `claude`, and leave the address
   empty. Copy the code into a file only you can read (`chmod 600`).
2. Where the agent shall run:

   ```sh
   gtdtool agent -url https://example.org/gtd/ -code-file ~/.gtd-agent/code
   ```

   It collects at once when you hand something over (WebSocket), and looks every
   minute besides. `-once` does one round and leaves, for a timer.
3. Hand an action over to `claude` from its page, or at "Who does it?" in Clarify.

For each action the runner starts a command in a directory of the task's own
(`~/.gtd-agent/tasks/<id>/`), with the action's title, text and thread as its input,
one task at a time, and stops it after `-timeout` (30 minutes). What the command
prints comes back as a comment marked **Done**. If it fails, runs out of time or
answers with a first line `QUESTION`, the action is **handed back** with the reason
or the question; write your answer in the thread and it runs again with the thread
so far. A plain capture sent to the link ("→ claude") is worked on too; its answer
comes back as a new capture.

The default command is Claude Code without a terminal:

```
claude -p --tools WebSearch,WebFetch,Read,Write,Edit,Glob,Grep \
  --allowedTools WebSearch,WebFetch,Read,Glob,Grep \
  --permission-mode acceptEdits --permission-prompts none \
  --no-session-persistence --output-format text
```

That is: it may search and read the web and work with files; it has no shell; and
whatever it would have to ask for is refused. Another command goes after `--`
(`gtdtool agent -url … -- my-agent --flag`): it gets the prompt on standard input and
prints its answer.

What to know before you run it:

- **The text of an action is an instruction to the agent.** That includes text that
  reached the action from elsewhere: a forwarded mail, a pasted page. Keep the
  command's tools narrow, and widen them one at a time, knowingly.
- The runner runs with the rights of the account it runs under, on that machine.
  A machine with nothing of yours on it (the server) limits what a misled agent can
  touch; your own machine gives it your files and logins.
- It needs the command installed and logged in there (for Claude Code: a login or an
  API key), and each task costs what the command costs.
- The link's code works from the first runner that uses it only (its key is in the
  state directory). Moved to another machine without that directory, it needs a new
  link.
- The runner sees the actions you hand to its link, their text and their thread.
  Nothing else of your gtd, unless you also give the command an MCP token.

### A server at home, reachable through a gateway

Everyone can run their own gtd server, on a machine at home behind an ordinary
router. To reach it from outside (your phone, your office, another person's
server) it needs a public address. If you have your own web server on the internet
that can forward to your machine, use that as described under "Going live" and
skip this section. If you do not, someone who has a public machine can run a
**gateway** for you, and it is built so that they cannot read your data.

**Roles.**

- The *gateway* (`gtd gateway`) runs on the public machine. It serves no data.
- Each *member's server* (`gtd serve` with a `reach:` section) keeps one outgoing
  SSH connection open to the gateway. Outgoing connections pass a home router
  without any setting there.
- A browser, or another gtd server, connects to the member's own host name, say
  `robin.gw.example.org`, which points at the gateway. The gateway reads the first
  message of the TLS connection, which names the host in the clear, and pipes the
  connection, unread, down that member's tunnel. TLS ends on the member's server,
  which holds the certificate for its name.

**What the gateway's owner can and cannot see.** They cannot read or change what
passes: they hold no certificate and no key for a member's name. They can see
which host name is connected to, from which address, when, for how long and how
much; and from where each member's server connects. They can cut a member off.
They could get a certificate for a name they control and take the traffic over,
which the member's browser would not notice unless it checks the certificate, so
a gateway is someone you trust not to attack you, without having to trust them
with your data. Servers linked to each other seal their requests end to end in
any case (see "Linked servers").

**Setting up the gateway** (once, on the public machine).

1. DNS: one name per member, each pointing at the gateway's address
   (`robin.gw.example.org`, `dana.gw.example.org`). Exact names; the gateway knows
   no wildcards.
2. A directory with `gateway.yaml`:

   ```yaml
   tunnels: ":8622"            # where the members' servers connect (SSH); open it in the firewall
   listen: "127.0.0.1:8443"    # where TLS for the members' names arrives (see step 4); ":443" if nothing else uses it
   # redirect: ":80"           # optional: plain HTTP that only redirects to https
   members:
     - name: robin
       host: robin.gw.example.org
       keys: ["ssh-ed25519 AAAA…"]   # what `gtd key` prints on Robin's server
   ```

3. Start it, for example as a service (`/etc/systemd/system/gtd-gateway.service`):

   ```ini
   [Service]
   User=gtd
   Environment=GTD_GATEWAY=/var/lib/gtd-gateway
   ExecStart=/usr/local/bin/gtd gateway
   Restart=on-failure
   [Install]
   WantedBy=multi-user.target
   ```

   At its start it prints its host key (made on the first start). Give that line to
   the members. `gateway.yaml` is read again when it changes: adding a member needs
   no restart, and a member taken out is cut off within a minute.
4. Port 443. If the machine runs nothing else on 443, set `listen: ":443"` and you
   are done. If it runs nginx with other sites, nginx has to hand over the members'
   names *before* TLS is opened, with its `stream` module, and its own sites move
   to an internal port:

   ```nginx
   # in the main context of nginx.conf, not inside http { }
   stream {
       map $ssl_preread_server_name $backend {
           robin.gw.example.org  127.0.0.1:8443;   # the gateway
           dana.gw.example.org   127.0.0.1:8443;
           default               127.0.0.1:8444;   # nginx's own https sites
       }
       server {
           listen 443;
           listen [::]:443;
           ssl_preread on;
           proxy_pass $backend;
       }
   }
   ```

   Every `listen 443 ssl` in the `http` part then becomes `listen 127.0.0.1:8444 ssl`.
   This changes how all sites on that machine are reached, so test it in a quiet
   hour; the sites behind it see connections coming from 127.0.0.1 unless you add
   the PROXY protocol on both sides. (Not tried with a real nginx: see DECISIONS.)

**Setting up a server at home.**

1. On the machine: `gtd key` prints the server's key. Send that line to the
   gateway's owner; they tell you your host name and the gateway's host key.
2. In `config.yaml`:

   ```yaml
   reach:
     gateway: gw.example.org:8622
     gateway_key: "ssh-ed25519 AAAA…"   # the gateway's host key; nothing else is accepted
     host: robin.gw.example.org
     accept_tos: true                   # have Let's Encrypt issue the certificate; this accepts its subscriber agreement
     # email: you@example.org           # optional, for Let's Encrypt's expiry notices
     # cert: /path/fullchain.pem        # or, in place of accept_tos: a certificate you keep current yourself
     # key:  /path/privkey.pem
   ```

3. Restart the daemon. It says `reachable at https://robin.gw.example.org/ through
   gateway …` when the tunnel is up, and tries again by itself when it is lost.
   The first visit takes a few seconds: that is when the certificate is issued
   (Let's Encrypt checks the name through the same gateway; its rate limits apply,
   so do not restart in a loop with a wrong name). Certificates are kept in
   `<data>/certs` and renewed by the daemon.
4. At home the server still answers on `server.listen` (`http://127.0.0.1:8640/gtd/`)
   as before.
5. Keep the machine awake (on a Mac: System Settings › Energy, "Prevent automatic
   sleeping", or `sudo pmset -a sleep 0`) and back up the data directory: snapshots
   plus `blobs/`, as for any gtd server.

**Moving an existing server home.** On the old server `gtd export <dir>` writes
everything; copy the directory and, on the new machine with an empty data
directory, `gtd import -restore <dir>`. Users, spaces, items and history are the
same afterwards. Passwords, tokens, sessions, links to other servers and per-user
settings such as calendar feeds are not part of an export: set the passwords with
`gtd user passwd` and the rest in Settings.

A gtd under a path of someone else's site (`https://example.org/gtd/robin/`) is not
possible yet: gtd lives at `/gtd/` of its host name. That form would also mean that
the site's owner opens the TLS connection and can read everything.

### Linked servers

To tell two servers' pages apart at a glance, or to give one a company's colours,
set them in its `config.yaml`. With a bar colour the server's name stands beside the
logo. Each value is optional:

```yaml
server:
  name: work
  color: "#1f4d3a"     # the title bar
  text: "#ffffff"      # the writing and icons on it
  brand: "#74d16c"     # the word "gtd", if it is to differ from the rest
  logo: "#ffffff"      # the logo's sign
  logo_bg: "#e2001a"   # the square the sign stands on
  accent: "#e2001a"    # buttons, chosen chips, links and highlights inside the pages
```

The accent's lighter and darker shades are mixed from the one colour, for the light
and the dark theme, and writing on it turns dark or light as reads better. The icon
in the browser's tab and on the sign-in page is the logo in the `logo` and `logo_bg`
colours, and the tab's title is "gtd – " and the server's name, so two servers in two
tabs are told apart at a glance. The icon on a
phone's home screen stays the standard one.

To move a whole area from one server to the other (your work, when a work server
is set up), use **Move this area to another server** on the area's page: download
it as a file there, bring it in on the other server under Areas, and remove it on
the first with the receipt the second shows. The manual has the steps.

If you have an account on two gtd servers (say home and work), a capture that
belongs on the other one can be sent there from Clarify ("Send to work"). It leaves
your inbox here and arrives in your inbox there.

You do not have to open the other server's app to get a thought into it: the
capture page shows a chip per linked server ("→ work"). Pick it and capture, and the
note goes to your inbox there without stopping in the one here. The choice lasts for
one capture; the next one is for here again. If the other server cannot be reached,
the note waits (Settings › Linked servers shows how many do) and is delivered when
the two next talk.

Only one of the two servers has to be able to reach the other. That one connects,
over SSH or over HTTPS. Captures going the other way wait until the connecting server
next comes by: once a minute over SSH, at once over HTTPS (see below).

**Over SSH.** Say home can reach work:

1. **On work**, in Settings › Linked servers: add a link named `home` and leave the
   SSH address empty. You get a token; copy it.
2. **On home**, Settings shows "This server's key". On the work host, put that line
   into `~/.ssh/authorized_keys` of an account that may open the port gtd listens on,
   and nothing else:

   ```
   restrict,port-forwarding,permitopen="127.0.0.1:8640" ssh-ed25519 AAAA… gtd-link-home
   ```
3. **On home**, add a link named `work` with the SSH address (`account@work-host`),
   where gtd listens on that host (`127.0.0.1:8640`) and the token from step 1.
   Home connects at once: the link then shows the host key's fingerprint, which you
   can compare with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on work.

From then on home accepts only that host key, and the token lets home do two things
on work: capture into your inbox, and collect what you sent to `home` there. A link
is between two servers and two accounts (both yours, or yours and someone else's, see
below); nothing is passed on to a third server.

**Over HTTPS**, for when SSH is not possible, for example from behind a company
proxy. Say home can reach `https://work.example/gtd/`:

1. **On work**, add a link named `home` and leave the address empty. You get a code
   (`gtd_…~…`); copy all of it.
2. **On home**, add a link named `work` with the address `https://work.example/gtd/`
   and the code.

The connection does not rely on TLS for secrecy, because a proxy may open TLS.
Every request and every answer is sealed between the two gtd servers themselves
(public-key encryption, NaCl box), token included, and sent as one binary POST to
`/gtd/api/v1/link`. The code you carry by hand contains work's public key, so
nothing in between can pose as work, read a capture, or change one unnoticed: a
changed message is refused and the capture stays in the outbox. What a proxy still
sees is that the two servers talk, when, and how much. Each server's key is in its
data directory (`link_box.key`); keep it as private as the database.

The code belongs to the first server that uses it. Work remembers home's key and from
then on accepts the code only from home, and only sealed; Settings shows the key's
fingerprint on both sides, so you can compare them. A code that leaks later is of no
use to anyone else. If home is set up anew (new key), remove the link on work and
add it again.

**Handing something to someone on another server.** A link does not have to lead to
your own account. If Dana runs her own gtd, she adds a link on her server (named
after you) and gives you the code; you add a link on yours, named "Dana". Then:

- On an action's page, **Hand over to Dana** (or pick Dana at Clarify's "Who does
  it"). The action stays with you, waiting for Dana, and arrives in her inbox marked
  "from" you. It is hers to clarify, file and prioritize; you see none of that.
- What either of you writes in the item's thread is added to the other's copy.
- When Dana finishes it, drops it, or hands it back with a reason, your copy gets a
  line in its thread and you are told under "From others". Your action does not
  change by itself: you decide what happens next.

Only the text of the action, its files, the thread and the outcome travel, over the
same link as captures and queued the same way. Files in comments, mentions and links
to other items stay where they are. A server on a version before this takes a
hand-over as a plain capture and returns nothing; notes for it wait up to 30 days.

A link that this server connects to can be paused in Settings. While paused it makes
no connection and no check; what you send to it waits until you resume.

A proxy is taken from the environment of the daemon (`HTTPS_PROXY`, `NO_PROXY`).

Over HTTPS the connecting server also holds a WebSocket open to the other one, on
which that one says when something waits; it is then collected at once. No data
travels on it. For this, nginx in front of the reachable server must pass
WebSockets on for one path:

```
location /gtd/api/v1/outbox/wake {
    proxy_pass http://127.0.0.1:8640;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 120s;
}
```

Where a WebSocket cannot be opened, nothing is lost: captures are collected within
a minute, as over SSH.

**Mail in.** `gtd capture-mail` reads one message on stdin and captures it: the
subject becomes the title, then sender, date and text, with the attachments attached.
gtd runs no mail service; your mail server hands the message over. With Postfix, an
address that pipes into it (`/etc/aliases`, then `newaliases`):

```
gtd-robin: "|/usr/local/bin/gtd capture-mail -server http://127.0.0.1:8640 -token-file /etc/gtd/robin.token"
```

Forward a mail to that address and it is in your inbox. The token file must be
readable by the user the mail server runs the pipe as, and by nobody else.

Tests: `go test -race ./...`. `go test ./store -update` rewrites the golden export after an
intended format change.
