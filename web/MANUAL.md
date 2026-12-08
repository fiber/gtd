# gtd manual

This is the reference: every page and button, by topic. If you are new, read
**Getting started** (the other tab) first: it explains the method for people who
never read the book, and walks through your first half hour. Names of pages
and buttons are the English ones; German is in Settings.

## How do I…

| I want to | Where |
|---|---|
| get a thought out of my head | **Capture**, or `c`, or Ctrl+N from any page. See *Capture*. |
| capture without typing | **Speak**, the microphone on the Capture page. See *Capture*. |
| paste a note or a capture into another program | The **copy** button (two sheets): on the captured text in Clarify, and beside Edit on an item's page. |
| put off an agent's question that needs thought | **Follow up later** on its line under From others, or on the task. It becomes an action of yours under Engage. |
| let a colleague read one task and answer in its thread | **⋯ › Share with…** on the task. See *Sharing one item*. |
| keep collected work (feature requests, ideas) off my lists until I start it | Put it into a project and set the project to **Someday**. See *Parking a project*. |
| give an agent a whole set of features at once | The agent's button on the project's page. See *Parking a project*. |
| see how my pile of work developed | **Statistics**, the button at the top of Engage. See *Statistics*. |
| see what I threw away, or get it back | **Trash**, the bin in the title bar. See *The trash*. |
| get rid of something for good | **Trash** it. After 30 days in the trash it is removed with its thread, history and files. See *Clarify*. |
| get the words of a recording afterwards | **Transcribe** under the recording on its page, where a speech model is set up. See *Capture*. |
| write a document with others | A shared space. See *Shared documents*. |
| be told on my phone when something needs me | **Settings › This device › Notifications on this device**. See *Settings*. |
| be reminded of an action at a time | **Not before** with **Add a time**; with notifications on, the phone says "It is time". See *The model*. |
| show everyone in the family or team a notice | **Show this note on the Inbox page of everyone in this space**. See *Shared documents*. |
| be reminded of my morning routine | A note with **Show this note on my Inbox page**. See *Capture*. |
| put existing actions or projects into a project | **Add existing…** on the project's page. See *Projects and plans*. |
| put something into a colleague's inbox | The chip **→ their name** on the Capture page. See *Capture*. |
| not pick an area every time | **Settings › My default area** on the area's page. See *Areas*. |
| learn the method | **Getting started**, the other tab of Help. See *The method in brief*. |
| decide what a capture is | **Inbox › Process inbox**. See *Clarify*. |
| see what to do now | **Engage**. See *Engage*. |
| see only one area's actions | Open the area, or **Engage › Area**. See *Areas*. |
| add a step that must come first, or a follow-up | **+ Before this** / **+ After this** on the action. See *When an action grows*. |
| turn an action into a project | **⋯** at the top right of the action, then **Make it a project**. |
| connect a program of my own | The Go library in `client`. See *The same from a Go program*. |
| give an action to a Claude session or agent | **✦ name** on the action, or **Who does it** in Clarify (it sets **Waiting for** to its name); it runs `gtdtool wait` or `gtdtool agent`. See *Agents*. |
| connect Claude Code to gtd | Settings › Tokens, then `claude mcp add …`. See *Connecting Claude Code*. |
| make an action out of a note, or attach a note to an action | **New action from this** on the note; **Attach a note…** on the action. |
| give an action to someone | **Delegate…** on the action. See *Delegating*. |
| know what "talk to Megan" was about | Open it: **From the project** shows the project's text and notes. |
| prepare a meeting | Tag the appointment, then **People › the person**. See *Calendar* and *People*. |
| tie a briefing note or a preparation task to an appointment | The "…" on the appointment: **Prepare**, **Notes**, or **Or use one you have**. See *Calendar*. |
| keep what I wrote on an action as reference | **⋯** on the action, then **New note from this**. See *Notes*. |
| say that a task I was given is one I track already | **This is already one of mine…** on the copy. See *Delegating*. |
| have my action close when the other is done | **Close this when they are done** on the action you gave away. See *Delegating*. |
| have an agent answer the code review of its change | `gtdtool wait -gerrit …`; the agent names the change in the thread. See *Code review with an agent*. |
| wait for a code change to merge | Set **Waiting for** to `gerrit:1234`. See *Signals and flags*. |
| see what I finished lately | **Review › What got done**. See *Done*. |
| ask my agent something without giving it the work | Type `@` and its name in the item's thread, then the question. It answers there; you find the answer under **From others**. See *The action page*. |
| ask the AI model or my notes from a thread | Begin the entry with `@ai` or `@notes`. See *The action page*. |
| let an AI agent work for me | A token for it, limited to an area. See *Agents*. |
| open the file an agent names in a thread | Its path is a link once the file is synced. See *Documents that live elsewhere*. |
| have an agent's Markdown files as notes | `gtdtool docs sync`. See *Documents that live elsewhere*. |
| keep work and private life on two servers | Link them. See *Two servers: work and home*. |
| move an area with everything in it to another server | **Settings** on the area's page, then **Move this area to another server**. See *Two servers: work and home*. |
| keep something away from AI | **Restriction** on the item, project or area. See *What may leave*. |
| find something again | **Search**. See *Search*. |
| see what I just clicked, and take it back | **Recent changes** in the title bar, or `u`. See *Recent changes and Undo*. |
| stop the wording hints | **Settings › Learning the method**. |

## The method in brief

gtd follows Getting Things Done, the method David Allen described: get every open
matter out of your head into a place you trust, decide once what each one means,
and choose what to do from complete lists. **Getting started** explains it in
full; this is the map.

| Step | What you do | Page |
|---|---|---|
| Capture | Write down what has your attention, without deciding. | **Capture** |
| Clarify | One at a time: what is it, is there something to do, what is the result, what is the next action? | **Inbox › Process inbox** |
| Organize | The answers put it on the right list: next actions by context, a project, waiting for, someday, a note. | done by Clarify |
| Reflect | Look over everything, so the lists stay true. | **Review** weekly; **Engage › Today** daily |
| Engage | Do, chosen by where you are, your time and your energy. | **Engage** |

In Clarify: nothing to do means trash, a note or Someday. Something to do that
takes under two minutes is done at once (**Done in 2 minutes**); what someone
else should do is given to them and waits; the rest becomes a next action with a
context. More than one step makes it a project, which always needs a next action.

## The model

Everything is one tree, and each thing has one place in it.

- An **area** is a part of your life or work you look after for as long as you have
  it. It has no goal and never finishes. It can hold sub-areas, projects, actions
  and notes.
- A **project** is an outcome: it is done when its title is true. It can hold
  sub-projects, actions and notes.
- An **action** is one thing you can do in one go.
- A **note** is something worth keeping. It belongs to a project or an area.
- A **capture** is a raw thought in the inbox that is none of these yet.

The outcome of a project is its title; there is no separate field. "Kitchen
renovated" is a project. "Home" is an area.

### States

| Of | State | Meaning |
|---|---|---|
| Action | **Next** | You could do it now. Engage shows these. |
| | **Planned** | It waits for another action. It becomes next by itself when that one is done. |
| | **Waiting** | It waits for a person or for a signal from outside. |
| | **Someday** | Maybe, one day. Not a commitment. |
| | **Done**, **Dropped**, **Trashed** | Finished; decided against; a mistake. Nothing is deleted for good. |
| Project | **Active**, **Someday**, finished | An active project without a next action is **stuck** and flagged. |
| Note | **Unsorted**, **Filed**, **Archived** | Unsorted means it belongs nowhere yet. Giving it a project or an area files it; taking both away makes it unsorted again. |
| Area | **Active**, **Retired** | |

### The details of an action

- **Context**: where or with what you can do it: Calls, Computer, Errands, Home,
  Office, Anywhere, or **Agenda** for things to raise with one person.
- **Time needed** and **Energy**: so Engage can offer what fits.
- **Not before**: hidden until that day; it comes back marked "back today".
  **Add a time** beside it (in Clarify and on an action's or project's page)
  hides it until that time of the day: "not before 14:30" comes back at 14:30,
  within a minute. A time without a date means today. The time is the server's
  clock.
- **Target**: when you would like it done. **Due**: a hard deadline. Use it rarely.
- **Waiting for**: a person's name, or a signal such as `gerrit:1234`.
- **Waits for**: what must be done first: other actions, or a whole project
  that has to be finished. Type a few letters of its title and pick it from what
  is found; below the titles that match, the search adds what it finds in the
  text or by meaning, for when you do not remember the words. The × takes it off. While one of them is open the action is planned
  and not among your next actions; when the last is done it comes back. An
  action cannot wait for the project it is a step of.
- **Repeat**: see *Repeating actions*.
- **Restriction**: see *What may leave*.

## Capture

Open gtd, type, press Enter. Nothing else happens, on purpose.

Until you have clarified your first capture, the page has a line under the field
that leads to **Getting started**. After that it is gone; Help (the question mark)
always has it.

- One thought per capture. The first line becomes the title. With an empty line
  after it, what follows becomes the notes; lines that simply follow one another
  are kept whole as the notes.
- Shift+Enter adds a line. Pasting several lines asks whether that is one item or
  one per line.
- **Speak** (the microphone): tap it, say the thought, tap **Stop and capture**.
  On a wide screen there is also a microphone beside **+ Capture** in the title
  bar: it opens Capture and starts recording.
  On a phone it is the large round button under the field, and the same spot stops
  and captures, so it can be hit without looking for it.
  The recording is attached to the capture and can be played on its page, so
  what you said is never lost. Where the browser can, its own speech service
  turns your words into text as you speak, and that text is the capture; it
  listens in the language gtd is set to, and the button with the language's
  name on the recording line switches between German and English (this device
  remembers it). The service understands one language at a time. That service runs on the device or at
  the maker of the browser (Google for Chrome, Apple for Safari), not on the gtd
  server. Where the browser cannot, or understood nothing, the capture is the
  recording, titled "Voice note" with the time. Some phones give the microphone
  to one listener only: while gtd records, the speech service hears nothing.
  When gtd notices that (sound comes in and no word comes back for two
  seconds; four seconds where the browser does not let it measure the sound), it stops recording and only listens; that device then captures the
  words without a recording from then on. **Record too** on the recording line
  goes back. If the speech service refuses,
  the line beside the clock says so, with the browser's word for the reason. The cross throws the recording
  away. The browser asks once for the microphone.
- **Transcribe** stands under a recording on the item's page where a speech
  model is set up: the server's, or your own under Settings › AI and what may
  leave › Speech to text. It sends the recording to that model, and the words
  are added to the item's text; a capture still called "Voice note …" takes
  its first line as the title. The recording stays. It is for a recording
  that came without words, or whose words came out wrong. Without a speech
  model there is no such button. A recording is sent only where the item's
  text might go to a model of that kind (see *What may leave*): your own
  service is never "local".
- **Title + text** (the button with the lines, beside the paperclip) gives you two fields, for something you want to
  spell out: a title, and a text in which Enter is a new line and Markdown works.
  Enter in the title goes to the text; Ctrl+Enter (⌘+Enter) captures. The result is
  an ordinary capture whose first line is the title. The page stays in that mode on
  this device until you switch it off.
- Paste or drop an image or file into the field, or use the camera and paperclip.
- `c` jumps to Capture. Ctrl+N (or Alt+N) opens a quick capture on any page without
  leaving it.
- From a terminal: `gtd add "text"`.
- **Already there?** While you type, up to four existing items that say the same are
  listed. **Add to this instead** puts your text into that item's thread.
- With a linked server, pick **→ name** before capturing to send it there.
- A chip **→ name** above the field (with more than five colleagues: chips for the four you
  last captured for, and **→ someone's inbox…**, which opens all the names) sends the capture straight into the inbox
  of another person with an account here, with its files. They find it marked
  "from" you and decide what it becomes. You keep a line in your trash that says
  where it went, and nothing else: it is not an action of yours that waits for
  them. For that, capture it yourself and delegate. The choice holds for one
  capture, and text you restricted to "No sharing" is refused.
- **Privacy** (the eye in the title bar) hides everything from the past on the
  capture screen, for when you share your screen.
- Without a connection it says "Kept on this device" and is sent later.

### A routine on the Inbox page

A note can be shown at the top of your **Inbox** page, for a morning routine or
any checklist you want to see every day. Write the note, then tick **Show this
note on my Inbox page** in its details. One note at a time; ticking another
replaces it.

```
* check today's calendar
* [ ] clear your inbox
* engage
```

A line with `[ ]` gets a check box. On the Inbox page you can tick it for the
day: that is remembered in this browser only, starts empty the next day, and
changes nothing in the note. The title leads to the note, to edit it. A note
marked confidential is not shown there.

A note of a shared space can be shown on the Inbox page of everyone in the space
instead: see *Shared documents*.

## Clarify

**Inbox › Process inbox** shows one capture at a time, oldest first. The capture is
on the left, your decisions on the right.

It asks six things:

| Field | What you decide |
|---|---|
| **Becomes** | Action, Project, Reference (a note) or Someday. |
| **Title** | For an action, what you will do, starting with a verb. For a project, the finished result. |
| **Project** | For an action: the project it is a step of, if any. When it becomes a project: a new one (which also asks for its next action), or an existing one to add a step to. |
| **Area** | Where it belongs, unless a project already says so. Everything needs a place: an action or a note is in a project or an area, a new project in an area or under another project. Clarify does not save without one (once you have any areas), unless you have a **default area**: then the empty choice reads "Default · Work" and what you give no place goes there. |
| **Who does it** | You; a colleague with an account here (they get it in their inbox and yours waits for them, as with **Delegate…**); a linked server; or **Someone else**: then name them, and it only waits under that name. |
| **Context** | Where or with what it can be done: the list you will find it on in Engage. |

Everything else is under **More**: notes, time, energy, the three dates,
restriction. More stays open or closed as you left it and says how many
fields are set. All of it can be set later on the item's page.

- **Save and next** (Enter) saves and shows the next capture.
- **Done in 2 minutes** is for what you just did instead of filing it.
- The **copy** button on the captured text puts it on the clipboard as it was
  written. On an item's page the same button, beside Edit, copies the item as
  Markdown: its title as a heading over its text. Links to other items, files
  and people become their names, because gtd's own marks mean nothing elsewhere.
  Every entry of a thread has the button too, in its head line.
- **New project** beside the project list, for an action: type the name of a
  project that does not exist yet, and it is made with this action as its first
  step. (Choosing **Project** at the top is the other way round: the capture
  becomes the project, and you name its next action.) Later, on an action's or
  note's page, **New project…** under the project list in Details does the same.
- **Who does it** proposes the context: the one your actions mostly had when
  they waited for that person or assistant, or, for an assistant with no such
  actions yet, a context called like it. It is only a preselection: a context
  you chose yourself stays, and you can change the proposed one.
- Lists of projects to choose from (here, in Sweep and on a note) begin with the
  five projects you last worked on, the latest first; the others follow by title.
- **Trash** throws it away. **Later** puts it three places back.
- What is in the trash can be restored for 30 days. After that it is removed for
  good: the item, its thread, its history and its files, a voice recording
  included. Its page says on which day. Changing or restoring it starts the 30
  days again. A trashed project that still has an action outside the trash
  stays until that action is trashed or moved away.
- Alt+1, Alt+2, … press the buttons from the keyboard.
- With an AI model, **✦ Suggest for all** on the Inbox page reads the whole inbox
  first; each panel opens with proposals marked ✦. Alt+T takes them all. Nothing is
  decided until you save.
- With similarity on, up to three items that resemble the capture are shown.
  **Duplicate of…** appends the capture to one of them.

## Engage

**Engage** shows what you could do now.

- **The questions**: where you are, how much time, how much energy, and optionally
  which **Area** (or **Without an area**, for what still needs a place). The answers are remembered on the device. Picking a place shows
  actions for that place plus those marked Anywhere.
- The list is grouped by where things belong: a heading per area, in the order of
  your areas, and per project within it, so related actions stand together. What
  has no area comes last.
- The seven most pressing actions are shown (overdue and dated ones first, then the
  oldest); the button under the list brings the rest.
- Of each project only its first action is listed; "+2" says two more wait there.
- Actions without a place vanish once you pick where you are. Engage counts them and
  offers **Give them a place**: one tap each for place, time and energy.
- On each action: **Done**, **Defer** (hide until a date), **Not now** (hide until
  you leave the page), **Focus** (one action alone, with a timer and a capture field).
- Finishing a project's last open action asks for the next one.

The tabs:

- **Today**: appointments first, then what is due or has its target today or is
  overdue, and what came back today. It ignores the questions.
- **Waiting for**: grouped by whom you wait for, the longest wait on top. A name
  opens that person's page. One of your agents has one heading, marked ✦, however
  its name was spelt, and it leads to the Agents page. What waits for signals
  stands under their source: every `gerrit:…` under **gerrit**.
  On top, under **Back with you**, stands what the other side is through with:
  an agent reported it done or failed or asks you something, or the person on a
  linked server closed, dropped or handed back their copy. Each is marked
  (**Done on their side**, **Dropped on their side**, **Back with a question**)
  and has a **Done** button; the tab shows how many there are. The action's page
  says the same in a line on top. Nothing closes by itself: look at the result,
  then **Done**, or **Make it next** if something is left for you. When you
  answer a question in the thread, the action is with them again and leaves the
  group; so it does when an agent says more after its "done" ("in review now").
  What is closed on a person's side stays until you close yours. An action that
  waits for a signal such as `gerrit:1234` is never in this group: it waits for
  the merge, whatever was said.
- **Due and targets**: what has a date in the next two weeks.

A line starting with ⚑ above the list is a **flag**: see *Signals and flags*.

Keys: `e` Engage, `j`/`k` move, `x` done, `f` full screen, `/` search, `n` new note,
`u` recent changes.

## The action page

Open any action to see and change everything about it.

- The chips at the top say what it is and its state. The line above the title says
  where it belongs: its area (a link to the area) and its project (a link to the
  plan).
- The buttons move it: Waiting, Done, Drop.
- **⋯** at the top right holds what is needed rarely: **Someday**, **Trash**,
  **New note from this**, **Make it a project** and **Hand over to …** for each
  linked server. Projects have the same menu; a note or a capture keeps its few
  buttons in the row, with only **Hand over to …** behind ⋯.
- **From the project** shows the project's own text and up to eight of its notes.
- **Write** (or **Edit**) opens the action's own text. It is Markdown, like a note.
- **Attach a note…** finds a note by its title and attaches it: a link at the end
  of the action's text, listed under "Attached notes and links". When you give the
  action to someone, the text of its attached notes goes along, because they cannot
  open your notes; a note marked No sharing or confidential stays behind, and their
  copy says that one did. Projects have the same button.
- **Details** on the right holds every field. Changes are stored as you make them.
- **Make this an action** on a thread entry makes an action of it, in the same
  project, and opens it: the entry's first line is its title, the whole entry
  its text, and **Created from** leads back. Reword the title and say who does
  it. The entry and any decision it belongs to stay as they are; the answer
  does not flow back by itself.
- A link in a thread entry: type `[[` and pick the item. A whole title written
  out as `[[Title]]` becomes the link too when you add the entry, if exactly one
  item has that title.
- **Thread**: lines you add over time. A line somebody else or an agent writes
  shows by itself within a few seconds while the page is open. **Tell me when an
  answer comes** below the box is for when you do not want to wait there: at the
  next line from somebody else your browser shows a notification (it asks once
  whether it may) and gtd shows a line with **Open**, on whatever page of gtd
  you are by then. It tells you once and is then off again. It works while gtd is
  open in that browser tab; with the tab closed nothing is sent anywhere.
- **`@` in the thread field** addresses the entry to someone. Type `@` and a
  list offers who there is; go on typing to narrow it, press Tab for the first, or
  click one. A name you write out in full works without picking.
  - **A person** with an account here is told, if they can see the item.
  - **An assistant of yours**, by the label of its token (`@Claude Code`), is
    asked. It finds the question, answers in the thread under its name, and you get
    a line under **From others**. A question gives it no work: the item stays
    yours, need not wait for the agent, and may be parked, put off or closed. Only
    your own entries ask your assistants; what someone else writes in the thread
    does not. An agent that runs `gtdtool wait` is woken by the question; any other
    assistant sees it the next time it looks (`list_questions`).
  - **`@ai`** at the beginning of an entry, with an AI model set up, puts your
    question to the model, as described next.
  - **`@notes`** at the beginning of an entry asks your notes: the model gets the
    question and the passages of the closest notes, not the item, and the answer
    names its notes as links. On an item only you see, all your notes are asked,
    whichever space they are in. Everyone who reads the thread reads the answer, so
    on an item of a shared space, or one you shared with someone, only notes that
    all of those people can read are asked.
- A line that begins with `@ai` puts your question to the model. It is given this
  item, its project's text, the thread and up to five related notes, each only if
  its restriction allows that model; an item that may not go to the model is
  refused before anything is written. The item's own text goes in full up to about
  twenty pages; beyond that the model sees the beginning and says so. The answer arrives in the thread, marked ✦
  with the model's name, and as a line under **From others**; you need not wait on
  the page. It is text: it changes nothing.
- The **thread** at the bottom is the running commentary. Each entry has **Make
  this an action**.
- Short hints may appear under the title: see *Learning the method*.

### When an action grows

Four buttons under the action's text:

- **+ Before this**: something has to happen first. Type it, press Enter. The new
  action is in the same project, and this one waits for it. Untick "This waits for
  it" if it is only an earlier step.
- **+ After this**: the follow-up. It waits until this one is done. It also works on
  an action that is already done.
- **Make it a project** (behind **⋯** at the top right): the action itself
  becomes the project. Its text, thread, files, dates and who it is shared with
  stay on it, as the project's; what only an action has (context, who it waits
  for, time, energy, repeat) is taken off. If it was in a project, it is now a
  sub-project of that. Actions tied to it by "waits for" become its steps, and
  the ones that waited for it are free. You land on its plan: reword the title
  as the finished result and add the steps. A project does not turn back into
  an action.
- **Delegate…**: see *Delegating*.

### Repeating actions

Set **Repeat** in the details.

- **Every day / 2 days / week / …** counts from the day you did it.
- **Every month / 2 months / 3 months (quarterly) / 6 months / year** comes back on
  the same day of the month, counted from the day you did it; in a month without
  that day (the 31st), on its last day.
- **On weekdays…** lets you tick days.
- **On a day of each month…** is for what recurs by the calendar: "every month by
  the 5th". Say the day it should come back, for example 1, and give this one its
  due date, the 5th. However late you finish it, the next one comes back on the
  1st of the following month and is due on the 5th.

Marking it done makes the next one, hidden until its day. There is only ever one
open. To stop, drop it or set Repeat to "Does not repeat".

## Projects and plans

**Projects** lists them as a tree. Opening one shows its **plan**:

- its sub-projects, each with done/total and a stuck or slipping flag;
- its actions, in the order they can be done;
- a field to add an action;
- its appointments of the next two weeks, if any are linked;
- its notes, and a thread.

**Project details** (top right of the plan) is the project's own page: its
outcome and notes, its details, the thread, and below them its **open actions**
(those of its sub-projects included) and its **sub-projects**. **Plan** leads back.

**Add existing…** under those lists puts what is there already into the project.
It offers open actions that are in no project, and open projects that could go
under this one. Type to find them by their words; with the similarity search on,
it also finds what means the same, and before you type it lists what is closest
to the project. **Add as a step** makes an action a step of the project, **Add as
a sub-project** puts a project under it. The list stays open for the next one.

**Dependencies.** Drag action A onto action B and A waits for B. On a phone, use
"Waits for" in A's details, or + Before / + After on the action. Lines beside the
list show who waits for whom; point at an action and its lines light up. The list
sorts itself: what waits for nothing on top. There is no manual order.

- **✦ Propose steps** (with an AI model) drafts the next steps; tick, reword, add.
- A project can **build on** others (Details): while one of those moves, it is not
  stuck.
- **Might belong here** lists loose notes close to the project, with one tap to
  file them.
- A project set to **Someday** is a **theme**: a place to collect ideas without a
  commitment. Themes are on **Notes › Ideas**.

**Board** shows actions as columns (Inbox, Next, Planned, Waiting, Deferred,
Someday, Done), narrowed to an area (or to what has none) or a project. It is for
an overview.

## Areas

**Areas** (the button on the Projects page) lists your areas as a tree, each with its
active projects and open actions, sub-areas included. An area without an active
project is flagged.

- **A sub-area**: pick the upper area when you add one, or set **Part of** in an
  area's details. Example: Work › Network.
- **An area's page** lists its open actions (next first, then waiting, planned,
  someday) and its open projects, with a link to the Board for that area.
- What is in a lower area counts for the upper one everywhere: the area page,
  Engage's Area choice, Board, Done, and an agent's token.
- An area can carry a **Restriction** (Local AI only, No AI): everything below it
  follows.
- **My default area** (under **Settings** on an area's page): what you give
  neither an area nor a project in Clarify is put into this area. One per space
  and per person; the area's page shows a chip. A project you choose still wins.
- **Merge this area into…** (under **Settings** on an area's page) makes one area of two: everything in
  it, sub-areas included, moves into the other, and the emptied one goes to the
  trash. If the other area lies inside this one, it takes this one's place. Use it
  when two areas turn out to be the same thing.
- **Retire** an area you no longer have; retired areas are listed last on their
  level. An area can go to the trash only when nothing is in it.

## Notes

**Notes** lists every note, most recently changed first. Tabs: Unsorted, Filed,
Archived. The box at the top filters by words; Enter also finds notes that say the
same in other words. Notes with your words in their title come first, then those
that have them in the text, each most recently changed first.

The same field also asks your notes. With an AI model there is **✦ Ask**
beside **Search**: it takes what you typed as a question, finds the passages
closest in meaning, sends them with the question to the model, and shows an
answer with its sources numbered. Search is the default: typing and Enter only
ever search, and nothing goes to a model until you press **✦ Ask**. At most six notes are used, one passage of each. Notes whose tier does not allow the
model are left out, and so is a note with the same text as one already used; the
answer says how many of each. It needs the similarity index.

- **New action from this** on a note makes a next action with the note attached, in
  the note's project or area. Give it a title that says what to do, then place or
  delegate it like any action.
- **Create one**: **New note**, the `n` key, from a project's plan (filed there), or
  **Reference** in Clarify.
- **The editor**: text on the left, preview on the right (a Preview button on a
  phone). It saves by itself; Cmd+S saves at once. **Done** closes it.
- **Link** another item: press **[[ Link** below the editor or type `[[`, then pick
  it by its title; or paste its address. The same works in a thread: **[[ Link**
  beside the box, or `[[` while you write. The line shows the title, and readers
  get a link.
- **Images and files**: paste, drop, or use the paperclip. An attached image is
  shown on the item's page, below the text, unless the text already shows it; a
  click opens it full size.
- **New note from this**: on a note, an empty note that links back. On an action or
  project, a note that starts with the text and files written there; the action
  keeps its own.
- **Task lines**: a line `- [ ] call the plumber` is a candidate action. **Process
  open tasks** walks through them and makes each an action in the project you choose;
  the line becomes a link to its action.
- **✦ Suggest task lines** (with an AI model) proposes a line for every commitment
  it finds in the text.
- **Templates**: a space can define templates with extra fields; choose one in the
  details of an empty note.
- **Confidential**: tick it in the details and the text is shown only after your
  PIN, and never to a machine.

### Shared documents

A **shared space** is a collection of documents for a team or a family: notes and
their files, nothing else. Everyone in the space reads and edits all of them.
Actions, projects and areas stay your own; to get something done by someone,
delegate it (see *Delegating*) and link the document.

- **Who is in it**: an admin creates the space and chooses its members
  (**Administration**).
- **Put a document there**: **New note in…** on the Notes page, **Space** in a
  note's details to move one you have, or **Reference** in Clarify, which then asks
  where it belongs. Moving shows who will be able to read it and asks once.
- **One person edits at a time.** **Edit** takes the document for you; the others
  see "… is editing this" and their Edit button waits. **Done** gives it back, and
  so does closing the tab or the browser. If you close the lid or lose the
  connection instead, it is free again a minute later. Meanwhile the others can still read it and write in its thread. Without a
  connection a shared document cannot be edited.
- **New action from this** on a shared document makes an action of your own,
  with the document linked. Task lines in a shared document are not processed
  into actions: a collection has none.
- **Refer to it** from any note or thread with **[[ Link**. A link to a document
  works for those who are in its space; for everyone else it reads "not available".
  A shared document cannot link to something in your own space, because the others
  could not follow.
- **Show this note on the Inbox page of everyone in this space** (in the details)
  puts it at the top of every member's Inbox page: house rules, the on-call plan,
  this week's notice. Any member can set and clear it. It stands beside your own
  routine note; check boxes are ticked per person and per day, as there.

### Order among many notes

From the top of the Notes list:

- **Sweep**: unsorted notes in groups about the same thing; decide once per group.
- **Map**: notes as dots placed by what they are about; clusters are named.
- **Suggest links**: notes in which a link could be made; tick and link.
- **Thin notes**: notes with little in them, and why; archive, trash or keep.

On a note's page: **Related notes** with a **Link** button each, **≈ Find similar**
for a selected passage, and with an AI model **Propose a structure** (headings and
lists; every sentence is checked to still be there).

### Documents that live elsewhere

Markdown files that have their home in a repository, such as what an agent writes
under `docs/`, can be notes that follow their files. Each file becomes a note; it is
found by search, can be linked and discussed, and changes when the file does. It is
not edited in gtd: its page says where it comes from.

**A path opens its note.** Where a thread, a decision or a note names such a file
as code, for example an agent writing "full text: `reviews/2026-12-02-ha-events.md`",
the path is a link to the note once the file has been synced. It need not be
written exactly as the source knows it: `repo/reviews/x.md` and plain `x.md` find
`reviews/x.md` too, as long as only one of your documents fits. Only your own
documents are linked, and a path that fits none stays as it is.

The machine that has the files sends them, with `gtdtool docs sync` and a token of
the type for documents (Settings › Tokens):

```
gtdtool docs sync -source nora-docs -area <area id> -server https://<server> -token-file ~/.gtd-docs-token ~/src/nora/docs
```

| Option | Meaning |
|---|---|
| `-source` | A name for this set of documents, one per repository. |
| `-area`, `-project` | Where new notes are filed (the id from the address of the area or project). Without either they arrive unsorted. |
| `-restrict` | `local` (local AI only), `no_ai` or `private`: mark the source's notes that strictly. Remembered for the source, and a later sync without the option does not lower it. `cloud`: take the mark off the source and all its notes again, so that your default under Settings › AI and what may leave decides. |
| `-server`, `-token-file` | The gtd server, and a file with the token (or `$GTD_TOKEN`). |
| `-dry-run` | Say what would happen; write nothing. |

- In a git work tree only what git tracks or would track is read, so `.gitignore`
  holds. Only `*.md`, up to 1 MB each.
- Links between the files become links between the notes; images they show are
  attached.
- A file that is gone is not deleted: its note is archived and yours to edit.
- Run it again whenever the files change: from a git hook (`post-commit`,
  `post-merge`), or as a line in the agent's instructions.
- **Settings › Document sources** lists your sources and can remove one. Notes has
  a filter by source.

## People

**People** (the button on Engage) lists everyone you have something with. Your
agents are not among them, however their name is spelt: they are under **Engage ›
Agents**. Neither is what you wait for from outside, such as `gerrit:5344`: that
is under **Engage › Waiting for**.

A person's page shows:

- what you want to raise with them (actions with the context Agenda and their name);
- what you wait for from them, and what they wait for from you;
- your next appointments with them;
- what changed since you last talked.

Who has an **Agenda** place: everyone with an account on this server, by the name
of their account, without your doing anything; and whoever you add under
Settings › People (a boss, a customer). An action given to a colleague waits for
that same name, so their page shows both.

**Brief me** (with an AI model) summarises the page. **After the talk**: paste your
notes, tick what is settled, save. The notes become a note, and the ticked items
are done.

To let calendars recognise a person, open **Settings** on their page (top right)
and pin their mail address under "How calendars know them". Their birthday and
which contact they are sit there too.

### Delegating

**Delegate…** on an action, then type who takes it. The suggestions list your
assistants first, then everyone with an account here, then the people you named
before.

- **One of your assistants** (an agent with a token of yours): the action waits
  for its name, which is how the agent finds it. The same as **✦ name** on the
  action's page.

- **Someone with an account on this server** gets a copy in their inbox with your
  notes and files, marked as from you. Your action stays and waits for them. Neither
  of you sees anything else of the other's. What either writes in the thread
  reaches the other, so questions and answers go there. A line one of their agents
  wrote is shown under the agent's name, marked "agent of" them. When they finish it or hand
  it back with a reason, your thread says so. Closing your action is your step.
- **Anyone else** is a name: the action stays yours and goes on Waiting for under
  that name.
- **A step that still waits for another** (planned) can be given to a colleague
  too. Their copy says what comes first. Yours stays planned until that is done
  and then waits for them. A linked server or an agent only takes what can be
  started now.
- **A linked server** (someone who runs their own gtd, or an agent's runner) shows
  as **Hand over to …**; it works like the first case across servers.

**Sharing one item.** When someone should only read along and have a say, not
take the work: **Share with…** behind **⋯** on an action, a project or a note, and
pick the person. They are told in their inbox (when it is shared, when its title or text
changes, and when you write in its thread), find everything shared with them
under **Everything shared with you** there,
and can read the item, its files and its thread and write in the thread.
Under a decision an agent asked you for they can **propose** an answer or a
question back. A proposal is for you: it is marked as theirs, the decision
keeps waiting for you, and the agent hears nothing of it. **Use this** on a
proposal puts its text into the decision's field, and you send it with
**Decide** or **Ask back**, as it is or reworded. Nothing they write anywhere
in the thread reaches an agent or assistant at all: for those, their entries
are not there; the agent is only told how many there are that it does not see.
Each of their entries has a small switch, **agents do not see this**: click it
and that one entry is shown to your agents, as written by that person and
passed on by you (**agents see this**); click again to hide it. It is still
no verdict: a decision is yours to send. They cannot change
the item and see nothing else of yours: sharing a project shows its own page,
not the actions and notes in it, and links to other items stay closed to them.
The item says at the top who it is shared with; the × beside a name ends it.
You are told when they write, and they when you do. Naming someone in a
thread entry (`@` and their name, first name or user ID) tells them, under
**From others** as "You were mentioned", if they can see the item: a member of
its space, or someone it is shared with. If they cannot, gtd says so when you
add the entry and offers to share the item with them. A thread entry you were
told about and have not dismissed yet is marked with a coloured bar, on any
item's page. Something marked "No
sharing" or confidential cannot be shared, and trashing it hides it from them.

The same from the **Waiting for** field: write `@` and their user ID or name
(`@jo`, `@Jo Example`) and the action is given to that account. The field's
suggestions list everyone with an account here that way, beside your assistants
and the people you named before. A name without
`@` stays a name and sends nobody anything; an `@` that names no account is
refused.

**An action you gave away** is still yours; the other has a copy. Its page offers
two things:

- **Take it back…** opens a field for a line to them; nothing happens until you
  confirm there (Esc or Cancel leaves it as it is). It is then your next action again;
  they are told once, with your line, that it no longer waits for them. If they
  have not touched their copy (it is still in their inbox), it goes to their trash;
  what they made of it stays theirs, marked as taken back, and can no longer be
  handed back or joined. Given to them again later, it arrives as a new copy. After that every button is there again: drop it, park it, give it
  to someone else.
- **Done**, for when they are through with it. They are not told: it usually
  follows their own "done".
- **Close this when they are done**, a tick beside Take it back. With it, your
  action is finished the moment they finish theirs, and you are told; if they
  are done already, it is finished as you tick. Without it
  nothing closes by itself: their "done" puts it under **Back with you** in
  Waiting for.

What you write in the thread reaches them as before.

If they **hand it back**, it is yours again at once: a next action, no longer
waiting for them, with their reason in the thread. (An agent's runner hands back to
ask a question; that action goes on waiting for your answer.)

**Something you were given that you track already.** On the copy, **This is
already one of mine…** lists your open actions and projects, by the words you type
and by closeness. Clicking an entry chooses it and asks once; **Use this one**
on the entry takes it at once. Either makes that item stand in for the copy: the copy
leaves your lists (the one who gave it is not told it was dropped), what was asked
for is added to your item's thread, and from then on what you write in that thread
reaches them and what they write reaches you. When you finish or drop your item,
they are told, as they would be for the copy. They see nothing else of your item:
not its title, its text or what was in its thread before. Your item says whom it
is shared with; **Stop sharing** ends it, and they get it back as handed back. One
item of yours can stand in for what several people gave you.

What you give away is a copy of the action's text at that moment; after that the
two texts are each side's own. When either of you changes the text (under
**Write**), the other is told in the thread what it reads now, about two minutes
after the last change, so that a run of edits is one message. Nothing on the
other side is overwritten.

What comes back from them (a comment, done, dropped, handed back, open again) appears under
**From others** in your inbox and as a line at the top of the action's page;
Several lines about the same action are one entry, with their number and the latest
of them. **Dismiss** in either place removes them all from both; on the page it
also takes you back to the list you came from. Dismissing only clears the
notice: the action and the thread are untouched. One line has no **Dismiss**:
*an agent needs you*. It is something for you to do, so it stays until you have
answered in the thread, made the decision it waits for or closed the action, or
until the agent goes on by itself. If the answer takes more than a moment, press
**Follow up later** there (or on the task's page): gtd makes an action of your
own, "Answer <agent>: <task>", in the task's project, with a link to the task
and what was asked. It is a next action like any other, so it gets a context, a
time or a day, and the line leaves From others. The task keeps waiting for you
under Agents; when you have answered there, mark your action done.

Something given to you says so at the top of its page, with **Hand back** and a
field for the reason.

### Two servers: work and home

Work can live on one gtd server and your private life on another. Each has its own
page, its own data and its own backups; a **link** between them (Settings › Linked
servers, on both) is all that connects them.

- **Capture for the other one**: the capture page shows a chip per linked server
  (**→ work**). Pick it and the thought goes to your inbox there. In Clarify, **Send
  to work** does the same for something already captured.
- **Delegate to yourself there**: **Hand over to work** on an action (behind **⋯** at the top right), or in Clarify
  under Who does it. The action stays here, waiting; it arrives there in your inbox
  with its notes, and what you write in either thread shows in both.
- If the two cannot reach each other, what you sent waits and goes later.
- Only one of the two has to be able to reach the other. Over HTTPS everything is
  sealed between the two servers themselves, so a proxy in between that opens
  encrypted connections still cannot read it.
- **Telling them apart**: give each server its own colours in its `config.yaml`,
  under `server:`. `color` is the title bar, `text` the writing and icons on it,
  `brand` the word "gtd", `logo` the logo's sign, `logo_bg` the square it stands
  on, and `accent` the colour of buttons, chosen chips, links and highlights inside
  the pages; each is a value
  like `"#1f4d3a"`, and what you leave out stays as it is. With a bar colour set,
  the server's name stands beside the logo.
- **Switching**: in Settings › Linked servers, give a link the address of that
  server's pages. The title bar then has **⇄ work**, one click to the other server
  (on a wide screen; on a phone, install both and switch apps).
- **What waits on the other one**: whenever the two servers talk, each tells the
  other how many next actions you have there. Engage shows it as a line ("⚑ 12 next
  actions on work"), and the **⇄** jump carries the number. Only the number
  crosses, never a title. Both servers need version 0.47 or later.
- **When one server is out of your reach** (a work server behind a VPN): capture on
  the one you can reach, and choose **Send to work** in Clarify. It is delivered as
  soon as the two servers next talk, which does not depend on your own connection.

**Moving an area to the other server.** To take everything under an area, such as
your whole work area, from one server to the other:

1. On the server it is on, open the area, press **Settings** and **Move this area to another server**,
   then **Download the area as a file**.
2. On the other server, open **Areas** and **Bring in an area from another
   server**; choose the file. The area arrives at the top of your areas, and the
   page shows a **receipt**, twelve characters.
3. Back on the first server, enter the receipt on the area's page and press
   **Remove it here**.

- What goes along: sub-areas, projects, actions in every state, notes, their
  threads and files. Links between them keep working.
- What stays: anything in the trash, anything marked **No sharing**, and the
  history of changes. A note that followed a document becomes an ordinary note;
  when you sync the same source on the other server, with the same source name
  and user ID, those notes follow their files again.
- Things outside the area that waited for something inside it stop waiting for it.
- The receipt proves the other server read exactly the file this one made; without
  it nothing is removed. The removal cannot be taken back on that server, so keep
  the file until you have looked at the result.
- Your browser carries the file. The two servers do not have to reach each other
  for this.

## Calendar

gtd shows your calendars; it never changes them. Subscribe under **Settings ›
Calendars** with the address your provider gives for the calendar. That address
lets anyone read the calendar, so gtd does not show it again; **Show address** on
a calendar gives it back to you against your password, for subscribing to the same
calendar on another server.

- The server fetches each calendar itself, directly and only from public addresses.
  On a server that reaches the internet only through a company proxy, the operator
  names the proxy in `config.yaml` (`proxy: "http://proxy.example:3128"`) and sets
  `calendars: { via_proxy: true }`; calendars are then fetched through it. Without that,
  such a server reports "The calendar's server did not answer".
- **Today** and **Calendar** show the appointments. An online meeting has **Join**.
- The title bar counts down to your next appointment.
- The "…" on an appointment opens what only you see about it:
  - **Who it is with**: tap your people.
  - **Project or area**: link it. The project's plan then lists it.
  - **Prepare** makes a preparation action dated to that day, and **Notes** a
    note to write in: in the linked project or area, or, without one, as your
    own. **Or use one you have**: find an action (it becomes the preparation) or
    a note (the notes, such as a briefing) and tie it to the appointment; the ×
    beside a button takes the tie away and leaves the item. Today and Calendar
    show both on the appointment's line, one click away.
  - **For information only**: for entries you only need to know about. It shows as
    **FYI** and the countdown looks past it. For this once, or every time it repeats.
- An appointment shows your people as initials and everyone else as a count.
- With contacts uploaded (Settings › Contacts), Today shows birthdays, and an action
  can name a contact to have their number and address at hand.

## The weekly review

**Review** walks through everything, one decision per screen. It remembers where
you were and continues on any device. Set your review day in Settings.

**Before you start**, above it, lists what has not moved: waiting-fors, stuck
projects, untouched next actions, old someday items, and how many inbox items are
older than two days. **✦ Propose decisions** adds a proposal to each.

1. **Get clear**: the inbox must be empty first.
2. **Unsorted notes**: file what piled up.
3. **Projects**, one at a time: keep, someday, done or drop. A kept project needs a
   next action.
4. **Stale actions**: next for two weeks without moving.
5. **Waiting for** longer than a week: nudge, keep or resolved.
6. **Dates**: slipped, implausible, coming up.
7. **Someday**: ten each week, the longest unseen.
8. **Areas**: an area without an active project.

### Done

**What got done**, above the review: everything finished in the last 7, 14, 30 or
90 days, or between two dates, grouped by project with a count per week.

- Filters: area (or **Without an area**), project (sub-projects included), who
  finished it, and optionally what was dropped.
- The day shown is the day it was finished, even if it was edited later.
- **Copy as text** gives a status report.

### Parking a project

Work you have collected and will not start yet (feature requests for a product,
ideas for the house) does not belong among your next actions. Put it into a
project and set the project to **Someday** (behind **⋯** on its page): the
project is then **parked**. Everything in it, in its sub-projects too, stays as
it is and is off Engage and off what your assistants are shown as next actions.
New requests go into it in Clarify like into any project.

The **Projects** page lists parked projects in a section of their own, with
**Activate** on each. That is the list to go through at the weekly review:
activate what is next, and leave the rest.

**Not before** on a project does the same for a time: everything in the
project, its sub-projects included, is off Engage and off what agents are given
until that day, and comes back with the project. Nothing in it is changed.

An active project can be given to one of your agents as one piece of work: the
button with the agent's name on the project's page makes an action in the
project that waits for the agent and tells it to work through everything the
project holds. The agent then has the whole set in front of it at once.

### Statistics

**Statistics** at the top of Engage shows your pile of work over the last 30, 90
or 365 days, read from the history. An action counts while it is a next action
of yours that is not put off.

- The tiles: how many there are now, the fewest and the most at a day's end, and
  how long an action stays: half leave within so many days, 95 of 100 within so
  many, and the longest stay.
- **Next actions, day by day**: a line for the number at the end of each day,
  over a band from the day's fewest to its most. Point at a day for its numbers.
- **How long an action stays in Engage**: how many left after under a day, one
  to two days, and so on. Leaving means done, dropped, waiting, put off or
  given away.
- **The numbers as a table** holds every day's figures.

What was removed with the trash is no longer counted.

### The trash

The bin in the title bar opens **Trash**: everything you threw away, the last
first, with how long ago and the day it will be removed for good (30 days after
it was thrown away or last changed). **Restore** on a line brings it back to
where it was; a click on the line opens it.

### Recent changes and Undo

"What did I just click?" The arrow that turns back, in the title bar (or the `u`
key), opens **Recent changes**: your last 50 changes, newest first, with the item,
what changed (from what to what) and how long ago. After the weekly review and
after Clarify a button leads there too.

- **Undo** takes that one change back: a state goes back to what it was, a field
  gets its old value, a line you wrote in a thread is deleted, something you
  created goes to the trash. The text of a note counts as one change for as long
  as you kept writing, and Undo restores the text from before.
- Taking back is itself a change: it stands at the top of the list, and its own
  Undo puts things back as they were.
- **No Undo button** means there is no way back from here: something changed the
  same thing again since (take that later change back first), or the change has
  none. A capture you clarified does not become a capture again, a move to
  another space is moved back by hand, and so are files.
- Listed is what you did in these pages. What an agent, a linked server or a
  rule did in your name is in the item's thread and history, not here.
- What followed from a change by a rule is not taken back with it: an action that
  became next because you finished the one before it, or the next round of a
  repeating action. Look at those after undoing a Done.

## Search

Type a word you remember or what it was about. Items that contain your words come
first; those that say the same differently follow, marked "close in meaning". Each
hit shows the passage that matched, and opening it lands there.

Reading the list:

- **The line under the filters** says how the hits were found: how many contain
  your words, and how many more are only close in meaning. Without an embedding
  model the search is by exact words only, and says so.
- **Everything / Notes / Actions / Projects** carry the number that contain the
  words; tap one to see only that kind.
- With Everything chosen the list is in **groups**: projects, then actions, then
  inbox items and the rest, then notes; within a group the best match is first (a
  title that is, or contains, what you typed; then the text; newer before older).
- **Each hit** says where the words are (**in the title**, **in the text**) or
  **≈ close in meaning** with a percentage: how near it is to what you typed, where
  100% would be the same text. Below about 50% it is a loose echo.
- **How old**: a note says when it was written and, if it changed later, when; an
  action or project says when it last changed. **Newest first** puts the list in
  one run by the date written.
- **≈ Similar** on a hit lists what is close to that item in meaning.

Similarity needs an embedding model on the server; Settings shows whether the index
is ready, building or offline. It only ever compares within what you can see.

## Agents

An assistant such as Claude connects to gtd with a token you make for it. It can
read, capture into your inbox, comment, and write notes. It cannot complete, move
or delete anything.

**Agents** is a page of its own, in the title bar; its entry shows how many
agents need you. Work is grouped by where it stands: **Needs you**, **Failed**,
**Done, to look at**, **Blocked** (it waits for tasks it put into your inbox),
**Working**, and **Given to it, no word yet**: actions you set to wait for an
agent on which it has not written a line. An action with a **Not before** day
is not shown to the agent until that day and time, so it does not start early;
you still see it here. **Nudge** on a line of the last three
groups writes one line into that thread asking where it stands; an agent that
is listening answers there. **Nudge all** does it for a whole group, after
asking once more. Under **Done, to look at** each action has **Done**, and
**All done** closes the whole group after asking once more: the agent cannot
close anything, so what it reports done waits there for you. It has two parts. On top, the work agents have reported, ordered by
what it needs from you. Below, **Your agents**: every assistant you have a token
for and every runner, with when it last connected and how many actions wait for
it. A token alone puts nothing into the upper part: an agent shows there once it
reports what it is working on.

**Make the token**: Settings › Tokens, type **An assistant or agent (MCP)**.

- **Label**: the agent's name. Its reports carry it.
- **It runs on our machines**: tick it only if it does. Otherwise it counts as a
  cloud assistant and sees "Confidential [REDACTED]" for what is restricted.
- **Limited to an area**: choose one for an agent that works on one thing. It then
  sees that area's sub-areas, projects, actions and notes and nothing else: no
  inbox, no other areas, no calendar. What it captures still lands in your inbox,
  with Clarify opening on that area.

### Connecting Claude Code

gtd is an MCP server at `https://<server>/gtd/mcp`. Claude Code needs three things:
that address, the transport `http`, and the token in a header.

1. **Make the token** as above and copy it; it is shown once.
2. **In a terminal, in the project's directory**, run:

   ```
   claude mcp add --transport http gtd https://<server>/gtd/mcp --header "Authorization: Bearer <token>"
   ```

   `gtd` is the name the connection gets in Claude Code; any name will do.
3. **Check it**: `claude mcp list` shows `gtd` as connected. In a session, `/mcp`
   lists it with its tools, which appear to Claude as `mcp__gtd__capture`,
   `mcp__gtd__report` and so on. A session that was already open must be
   restarted to see it.

**Where the connection is stored** (`--scope`):

| Scope | Applies to | Use it for |
|---|---|---|
| `local` (the default) | this project, on this machine, for you | an agent that works on one thing, with a token limited to its area |
| `user` | all your projects on this machine | your own token without an area, so Claude can read and capture wherever you work |
| `project` | everyone who checks the project out (`.mcp.json` in the repository) | do not use it with a token: the token would be in the repository |

**Several agents, several servers.** Every checkout gets its own `claude mcp add`
with its own token, so each agent sees its area only. For a work and a home server,
add both under different names (`gtd-work`, `gtd-home`).

**Telling Claude to use it.** gtd tells a connected assistant what it is and how
to use the tools; nothing has to be written for that. For an agent that should
report without being asked, add a line to the project's `CLAUDE.md`, such as
"Report to gtd when you start a task, when you need a decision and when you are
done."

**Changing or removing**: `claude mcp get gtd` shows what is stored,
`claude mcp remove gtd` removes it. A new token means remove and add again.

**If it does not connect**

- *401*: the answer says which it is: no header arrived (a proxy or web server in
  front removed it), or the token is not known to this server. With two servers the
  usual cause is a token made on the other one: a token only works on the server
  whose Settings page made it. Settings › Tokens shows when each token was last
  used; "never" after a try means the server has not seen it.
- *An old entry wins*: a connection added for one project (scope `local`) takes
  precedence over one added with `-s user` under the same name. `claude mcp get gtd`
  shows which one is in effect; remove the old one with `claude mcp remove gtd -s local`
  in that project.
- *It hangs or times out* on a company network: the request went to the web proxy.
  Export `NO_PROXY` and `no_proxy` with the server's host name in the shell that
  starts Claude Code (`~/.bashrc`, and the script of a cron job). Listing the host
  under `env` in Claude Code's `settings.json` was not enough when we tried it
  (Claude Code 2.1.33x).
- *A login page comes back* where the site signs users in itself: the web server
  must let a program's requests through without the site's sign-in: those with a
  gtd token, and for a linked server or `gtdtool agent` the two addresses they use
  (README, "Sign-in by the web server in front"). gtd checks the token itself and
  ignores the sign-in header for them.
- The token is part of the command: it ends up in the shell's history and in
  Claude Code's settings file on that machine. Revoke it in Settings if either
  is seen by someone else.

Claude Desktop and other MCP clients take the same three things.

**What an agent does there**

- `report`: where its work stands (working, needs you, done, failed). The task
  appears under **Agents**, ordered by what it needs from you. With
  "needs you" the agent names in one line what you are to do or answer. The
  task's page shows that line at the top, with who said it and how many
  decisions wait for your word. It cannot be dismissed: it stays, there and
  under **From others**, until you have answered or decided, or closed the task.
- `report` and `ask` also work on an action you gave to an agent (set to wait
  for it): the agent names the action, and its status and its questions then
  stand on that action. It moves on the Agents page from **Given to it, no
  word yet** to where it stands, and its questions are decisions on its page.
- `ask`: one decision it needs, under a short key, with options and what it would
  choose. On the task's page these are under **Decisions**. **Ask back** keeps one
  open and the agent answers there; **Decide** makes what you wrote the verdict.
  Only you can decide.
- `need`: a task someone else has to do before it can go on (a colleague,
  another agent, you at a machine it cannot reach). It lands in your inbox like
  any capture, and says at the top which agent's task waits for it. You clarify
  it as usual: do it, give it to someone, hand it to another agent, or trash it.
  The agent's task lists these under **Waits for these tasks** and stands under
  **Blocked** on the Agents page while one is open. Done lets the agent go on;
  dropped or trashed tells it that this will not happen. **Not needed for it**
  on such a task takes it off the agent's list and keeps the task.
- `standing`: it looks where its task stands (your answers, the decisions,
  the tasks it waits for) without writing anything.
- `add_note` and `update_note`: it writes a note, such as a spec, and keeps it
  current. It can only replace notes an assistant wrote, and never over an edit of
  yours it has not read.
- `get_attachment`: it looks at a file attached to an item: a photo or
  screenshot as a picture, a text file or a PDF's text as text. Files go to an
  assistant only where the item's text may.
- `capture` and `comment`: a thing for your inbox; a line in an item's thread.
  A capture from an agent that is at work on a task is offered, in Clarify, for
  the project that task belongs to (as the first suggestion; nothing is chosen
  for you). So are the tasks it needs.
- Reading: `list_inbox`, `list_next_actions`, `list_waiting_for`, `list_projects`,
  `list_notes`, `list_events`, `get_item`, `get_project`, `search`,
  `list_agent_work`.
- `list_questions`: what you asked it by name in a thread (`@` and its name) and
  it has not answered. It answers with `comment` on that item; a question is not
  work and changes nothing.

Revoke a token in Settings and that agent is out; what it wrote stays, marked with
its name.

### The same from a shell script

`gtdtool` does what an assistant can do, for scripts and cron jobs:

```
gtdtool tools                                   # what this token may do
gtdtool call capture text="Renew the certificate"
gtdtool call search query=weathermap limit=5
df -h | gtdtool call add_note title="Disk report" text=-
```

Both take `-server` and `-token-file` (or `$GTD_TOKEN`) before the tool's name.
`call` prints the tool's answer as JSON and fails with a message if the tool
refuses. What a script can do is what its token allows: a capture-only token
captures; an assistant's token also reads, comments, reports and adds notes.

Text needs no escaping for gtd, only what your shell needs to pass it on:

- `text="$msg"` passes the variable's content exactly, quotes and all;
- `text=-` takes the text from standard input, `text=@file` from a file. Use these
  for anything with quotes, line breaks or `$` in it;
- a value is sent as text unless the tool wants a number, a yes/no or a list, so
  `text=42` is the text "42".

### The same from a Go program

A program of your own that should put things into your inbox, ask you for
decisions, wait for work you hand it, or report signals and flags can use the
library in the `client` directory of gtd's source: one Go package without
dependencies. It acts with a token like everything else here, so it can do what
that token allows and no more. `client/README.md` there is its guide, written so
that a coding agent can build an integration from it: which call to use for
what, the token types, and how to keep the inbox quiet.

A comment a program or assistant writes without giving its name is signed
"assistant" in the thread, never with your name.

### Handing an action to an agent

The other direction: you give an action to an agent, as you would to a person, and
its answer comes back into the thread. This needs a **runner** on the machine where
the agent shall work: `gtdtool agent`.

1. Settings › Linked servers: add a link, for example `claude`, and leave the
   address empty. Put the code it shows into a file on that machine (`chmod 600`).
2. There: `gtdtool agent -url https://<server>/gtd/ -code-file ~/.gtd-agent/code`
3. Give it work: **Hand over to claude** on an action (behind **⋯**), the `claude` chip under
   **Who** in Clarify, or `claude` as what the action waits for.

For each action the runner starts a command with the action's title, text and
thread. What it prints comes back as a comment marked **Done**. If it fails, runs
out of time or answers with a first line `QUESTION`, the action is handed back to
you with the reason; answer in the thread and it runs again.

| Option | Meaning |
|---|---|
| `-url` | The gtd server, for example `https://example.org/gtd/`. |
| `-code-file` | A file with the link's code; or set `$GTD_AGENT_CODE`. |
| `-state` | Where its key and each task's directory are kept (default `~/.gtd-agent`). |
| `-timeout` | How long one task may run (default 30 minutes). |
| `-every` | How often it looks, besides being told at once (default one minute). |
| `-once` | One round, then leave: for cron. |
| `-- command…` | Another command than the default. It gets the prompt on standard input and prints its answer. |

The default command is Claude Code without a terminal, with web search and file
tools and **no shell**: it cannot run git or push. An agent that shall do that
needs its own command after `--`. The text of an action is an instruction to the
agent, also where it came from a forwarded mail or a pasted page, so widen the
tools deliberately. The runner sees only what you hand to its link. Everything it
exchanges with the server is sealed end to end, on top of HTTPS. On a company
network, export `NO_PROXY` for the server's host in the runner's environment.

### Handing an action to a session you have open

An interactive Claude Code session can take work the same way, by name, through
the assistant token it already has. Nothing wakes a session by itself, so it runs
a command in the background that returns when there is work:

```
gtdtool wait -on nis-agent -server https://<server> -token-file ~/.gtd-mcp-token
```

1. Tell the session, or its `CLAUDE.md`: "Run this in the background. When it
   returns, read each action it names with `get_item`, work on it, comment the
   result on the action, and start the wait again."
2. In gtd, give it an action: press **✦ nis-agent** on the action's page, or
   choose **Agent · nis-agent** under **Who does it** in Clarify. Both set the
   action's **Waiting for** to that name, which you can also type. The buttons
   are there for every assistant token you have, by its label; one limited to an
   area is offered only for what lies in that area.

   **One agent, one name.** The buttons show the token's label ("Claude Code");
   the agent may call itself by another spelling when it waits and reports
   ("claude-code"). gtd treats them as one name: upper and lower case, spaces,
   hyphens, underscores and dots make no difference. A label that is a different
   word altogether ("dev server") is a different name, and the agent would not
   find what waits for it: label the token as the agent is called.
3. Within half a minute the command prints the action and ends, and the session
   starts on it. Your later lines in the action's thread wake it again; its own
   comments do not, and the same state of an action wakes nobody twice.

**Clarifying an agent's own task.** A task an agent reports lands in your inbox
like any capture, and it is yours to file: give it a project or an area, and under
**Who does it** choose the agent, so that it stands under Waiting for and not among
your next actions. The agent finds its task by its session, wherever you put it,
and filing it does not wake it or hand it new work. Do not trash or finish it
while the agent still works on it: that tells the agent you have closed it.

The same command watches the agent's **own tasks**, the ones it reports and asks
under its name (*Agents*). When you decide one of its questions, ask back under
one, or write in the task's thread, it returns and says which task and what you
did, so you need not set Waiting for on such a task. Filing or renaming the task
wakes nobody, and neither does closing it.

It also returns for a **question**: an entry in the thread of any item in which
you address the agent with `@` and its name. The command says that it is a
question and not work; the agent answers with a comment on that item and goes
back to waiting. Each question wakes it once.

| Option | Meaning |
|---|---|
| `-on` | The agent's name, as you write it into Waiting for. |
| `-server`, `-token-file` | The gtd server and a file with the agent's assistant token; or `$GTD_TOKEN`. |
| `-every` | How often it looks (default 30 seconds). |
| `-once` | Look once and leave: exit status 0 with news, 3 with none. For cron: `gtdtool wait -once … && claude -p "…"` starts an agent only when there is work. |
| `-seen` | The file that remembers what was handed out (default `~/.gtd-wait/<name>.json`). |
| `-gerrit` | Also watch the code review of the agent's work: `[user@]host` of the Gerrit SSH server. See *Code review with an agent*. |
| `-gerrit-port` | Its port (default 29418; 0 leaves it to `~/.ssh/config`). |
| `-gerrit-key` | A private key file for Gerrit, and then only that one. |
| `-gerrit-source` | The name this Gerrit goes by in threads (default `gerrit`). |

The action stays yours and stays waiting: an assistant cannot complete it. While
the server cannot be reached the command keeps trying and says so once; a refused
token ends it at once.

### Code review with an agent

An action you gave an agent stays **waiting for the agent** while its change is in
review: the going to and fro with the reviewers is the agent's, not yours. You do
not set the action to wait for `gerrit:1234` yourself (that is for a change you
wait for without an agent, see *Signals and flags*).

```
gtdtool wait -on nis-agent -server https://<server> -token-file ~/.gtd-mcp-token \
  -gerrit nis-agent@gerrit.example.org
```

- **The agent names its change in the thread**, as `gerrit:5344`, when it puts it
  up for review. A task can name several; a follow-up change is named the same way.
- **wait then looks at those changes too.** It returns when a reviewer, a person or
  a review bot, said something new, and when a change is merged or abandoned. The
  agent's own messages and the note of an upload wake nobody. It prints who said
  what, in one line each; the agent reads the whole review in Gerrit.
- **Where it stands** shows in **Engage › Waiting for**: each action carries the
  first line of what the other side said last ("In review as gerrit:5344, second
  round"). The same goes for what you gave to a person.
- **It comes back to you** when the agent reports it done (every change merged,
  nothing left) or asks you something: then it stands under **Back with you**.

Gerrit is asked with the ssh of the machine the agent runs on, as `watch-gerrit`
does. Nothing Gerrit says is sent to gtd by `wait`; only what the agent then
writes in the thread is.

What the agent does with a review is in its own instructions, not in gtd. A text
to start from, for its `CLAUDE.md`:

> When you put a change up for review, say so in the task's thread and name it as
> `gerrit:<number>`. Start `gtdtool wait` again. When it returns with a review:
> read all of it, also when nothing is marked blocking. For each finding say in the
> thread what you do: fix it in this change, move it to a change of its own (name
> it), or leave it, and why. Blocking findings are fixed in this change. Findings
> marked important that are still open when the change is merged get a follow-up
> change; so does a fix you were still working on when someone merged. After three
> rounds on one change without getting it through, stop and ask me. A task is
> done when every change it names is merged or abandoned and nothing is left: only
> then report it done, with the changes that carried it. Built but not pushed, or
> in review, is not done: report it as working with where it stands, or as
> needing me if the next step is mine. A finding you leave that needs my call is a
> question to me (`ask`), not a remark.

Whether the agent pushes for review itself is a matter of the Gerrit account it
has on its machine. With an account of its own, its uploads and replies are told
apart from the reviewers'; `-gerrit` should name that account.

## Signals and flags

Two ways for something outside to show up without filling your inbox. Both need a
watcher, a small program that runs beside gtd with a token of type **Only report
signals**.

- **A signal**: write `gerrit:1234` as what an action waits for (a source, a colon,
  a name or number, no spaces). When the watcher reports it over, the action is a
  next action again, marked "back today", with a line in its thread.
- **From your other server**: a link between two servers also tells each how much
  waits on the other: "⚑ 4 next actions on Personal · 2 in the inbox there, not
  clarified". The jump in the title bar carries both numbers. Only the numbers
  cross. Both servers need version 0.63 for the inbox number.
- **A flag**: one line above your next actions, such as "⚑ 3 changes to review and
  merge". It is one line however many things it counts, and it disappears at zero.
  It is not an item.

### The Gerrit watcher

`gtdtool watch-gerrit` does both in one pass. Run it from cron on a machine that
reaches Gerrit over SSH and gtd over HTTPS.

| Option | Meaning |
|---|---|
| `-gerrit` | The Gerrit SSH server, `user@host` or a Host from `~/.ssh/config`. |
| `-port` | Its SSH port (default 29418). `0` leaves it to `~/.ssh/config`. |
| `-key` | A private key file for this job, without a passphrase; no other key is tried. |
| `-server` | The gtd server, for example `https://example.org`. |
| `-token-file` | A file with the token; or set `$GTD_TOKEN`. |
| `-source` | The name this Gerrit goes by (default `gerrit`). For a second Gerrit run a second watcher with its own name, such as `gerrit-home`, and wait for `gerrit-home:77`. |
| `-pending` | A Gerrit search. What it finds is counted and shown as the flag. |
| `-pending-key`, `-pending-text`, `-pending-url` | The flag's name (default `<source>:review`), what it counts, and the page its **Open** button leads to. Without `-pending-url` that is Gerrit itself: the change when there is one, the same search when there are several. |
| `-dry-run` | Say what would be reported; report nothing. |

It uses the machine's own `ssh`, so `known_hosts` and `~/.ssh/config` apply, and it
must work without a prompt. Only signal names and a count leave the machine.

## What may leave

Every item has a **Restriction** in its details:

| Tier | What it means |
|---|---|
| **Cloud AI allowed** | No restriction of its own. |
| **Local AI only** | Only a model on your own machines may read it. |
| **No AI** | No model reads it. |
| **No sharing** | It also never leaves the server or reaches another person; its text needs your PIN. |

What holds for an item is the strictest of: its own mark, its project and the
projects above, its area and the areas above, a protected term it mentions, and
your default (Settings › AI and what may leave). The page says which one applies
and why. The default starts as **Only a model on our own machines**: with a cloud
model, every ✦ button then leaves everything out and says so, until you set the
default to **Also a cloud model**. An area, project or item can be stricter than
the default, never looser.

A server can also be set up with a model on its own machines (`provider: local` in
`config.yaml`, see the README). Settings then names it as "local …", and
everything marked Local AI only may go to it.

AI is only ever used when you press a ✦ button, and only on what the tier allows.
Assistants connected with a token are held to the same tiers.

## Learning the method

- **Hints** appear on an open action or project whose title has a telling shape: a
  single word, two steps joined by "and", a question, or the same name as its
  project. They look at the shape only.
- **✦ Check wording** (with an AI model) says whether the title reads as a next
  action or an outcome and offers a rewording.
- The review's **Before you start** says in one sentence why each list matters.
- **Settings › Learning the method** turns the hints off.

## Without a connection

Add gtd to your phone's home screen. It then opens offline too and says how old
what you see is.

- **Read**: inbox, Engage, projects and plans, the notes list, calendar, people, and
  the pages of open actions, projects and recent notes.
- **Do**: capture (with photos), Done on an action, Add on a plan. They show as "not
  sent yet" until the server has them.
- Everything else needs a connection.
- Confidential notes and anything marked No sharing are never stored on a device.
- **Settings › Offline** shows what the device holds, with **Refresh now** and
  **Remove offline data**.

## Settings

The page is a list of groups; tap one to open it. Which ones are open is
remembered on the device. For an admin, **Administration** is at the top right.

- **Account and sign-in**: sign out, password, the PIN for confidential notes.
- **How you work**: language, your **review day**, **Learning the method** (the
  hints), your own **contexts**, your names in notes, and **People** who have no
  account here.
- **This device**: theme (Light, Dark, or as the system has it), and **Offline**:
  what this device keeps. The button in the title bar steps through the three: a sun for
  light, a moon for dark, a half-filled circle for "as the system".
- **Notifications on this device** (under This device): gtd tells this phone or
  computer when something needs you, also while gtd is closed. Turn it on once
  per device; the browser asks for permission. You are told when an agent asks,
  is done or failed, when someone hands you something or answers on their side,
  when an action is unblocked, and when the time of a **Not before** has come
  ("It is time"). The notice shows what happened, the item's title and the first
  line of what was said; an item marked "No sharing" is not named. A tap opens
  the item. **Send a test** shows that it arrives. On an iPhone or iPad this
  works only after gtd was added to the Home Screen (Share › Add to Home
  Screen) and opened from there. The text travels encrypted for your device:
  the browser maker's push service passes it on and cannot read it.
- **Which version runs** is the last line under This device, and small at the
  foot of the Capture page ("gtd v0.92.0").
- **AI and what may leave**: your model, and the default for what may go to it (off, local
  only, any). **Speech to text** there says which model writes down recordings, and takes
  your own service (OpenAI or Groq) with your key. Protected terms raise whatever mentions them to a stricter tier.
- **Calendars** and **Contacts**.
- **Tokens**: capture-only (a phone shortcut, a mail rule), assistant, document
  sync, signals. A token is shown once.
- **Document sources**: the folders `gtdtool docs sync` keeps as notes.
- **Linked servers**: another gtd of yours, another person's, or an agent's runner.
- **Templates**: extra fields for notes, projects or actions.

### Administration

For admins: the **Administration** button in Settings. It asks for your password
and stays open for 15 minutes.

- **Users**: add one with an ID, a name and a first password; set a password;
  deactivate or activate. A new user has their own space, which nobody else sees.
- **Sign-in by the site**: a server can be set up (`auth:` in `config.yaml`) to
  take the sign-in of the web server in front of it, as other applications on the
  same site do. You are then signed in to gtd whenever you are signed in to the
  site; **Sign out** goes to the site's own sign-out; and an account without a gtd
  password is not asked for one. Accounts are still created here; the server's
  configuration translates the site's sign-in names into gtd user IDs. Someone the
  site has signed in who has no account here sees "you have no account in gtd" and
  nothing else. The README has the setup.
- **Shared spaces** are collections of documents (see *Shared documents*): give
  one an ID and a name, then click the people who are in it. A space made before
  3 December 2026 is marked **earlier kind**: it still holds actions and projects,
  and is to be dissolved. For that,
  press **Into …'s own…** on it, read the preview, then **Dissolve now**.
  Everything moves into that member's space with its areas, projects, threads and
  history, under an area named after the space. Open actions of other members become
  "waiting for" them. Agendas with other members become agendas with them as
  people, and the space's own places become yours. There is no undo.
  A space dissolved on 30 November 2026 with an earlier version lost those agendas
  and places: **Restore places and agendas…** on the dissolved space shows what it
  would put back, then does it.

## Command line

`gtd` on the server, for the operator. While the service runs, commands log in with
an SSH key registered for your user.

| Command | What it does |
|---|---|
| `gtd add "text"` | Capture into your inbox. |
| `gtd grep words` | Search your spaces. |
| `gtd user add / passwd / list / deactivate / activate / rename` | Manage users. |
| `gtd space dissolve [-dry-run] <space> <user>` | Dissolve a shared space. |
| `gtd token add [-mcp [-local] \| -docs \| -signal] / list / rm` | Your own tokens. |
| `gtd import obsidian [-dry-run] <vault>` | Bring in an Obsidian vault as unsorted notes. |
| `gtd docs sync -source name <dir>` | Follow documents that live elsewhere, from the server itself (elsewhere: `gtdtool docs sync`). |
| `gtd snapshot create / list / prune / verify`, `gtd restore <snapshot>` | Snapshots. |
| `gtd export <dir>`, `gtd import -restore <dir>` | Everything as readable files, and back. |
| `gtd reindex` | Build the similarity index again. |
| `gtd capture-mail` | Capture one mail message from standard input. |

`gtdtool` is the small program for other machines, with a token only:
`gtdtool watch-gerrit` (see *Signals and flags*) and `gtdtool docs sync` (see
*Documents that live elsewhere*).
