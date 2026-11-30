# Using gtd

This describes the tool as it is today (milestones M1 and M4, plus the notes screens).
In the app it is under the question mark in the top bar. Where something is planned but
not built yet, it says so. Screen and button names are the English ones; German is in
Settings.

## The idea in one minute

Your head is for having ideas, not for holding them. gtd gives every thought exactly
two moments:

1. **Capture**: get it out of your head in five seconds, without deciding anything.
2. **Clarify**: later, at your desk, decide once what it is and where it belongs.

After that a thought is one of four things: an **action** you can do, a **project**
(an outcome that needs more than one action), a **note** (something worth keeping),
or gone. You never look at a raw thought twice.

## The words

gtd uses a small vocabulary. Each word means one thing.

| Word | What it is | Example |
|---|---|---|
| **Capture** | A raw thought you got out of your head. It sits in the inbox until you decide what it is. | "tap in kitchen drips ask landlord" |
| **Action** | One physical thing you can do in one go. It starts with a verb. | "Call the plumber about the quote" |
| **Project** | An outcome that needs more than one action. It is phrased as the finished result, and it is done when that result is true. Projects can contain sub-projects, and a project can build on others: while one of those moves, it is not stuck ("moves with …"). An action can also count for further projects, and anything can be in several areas; all of this is set under Details on the item's page. | "Kitchen renovated" |
| **Area** | A part of your life or work that you look after for as long as you have it. An area is never finished; it is where projects and actions belong. | "Home", "Health", "Finances" |
| **Note** | Something worth keeping: an idea, call notes, a design, a reference. Written in Markdown, with images and files. | "Call with the plumber, 19 Nov" |
| **Space** | Who can see it. You have one personal space; a shared space has members (for example a team, or you and your partner). | "Team", "Family" |

The difference between a project and an area: "Kitchen renovated" is a project, because
one day it is done. "Home" is an area, because it never is.

**States of an action**

| State | Meaning |
|---|---|
| **Next** | You could do it now. This is what Engage shows. |
| **Planned** | It waits for another action to be done first. gtd makes it "next" by itself when that happens. |
| **Waiting** | Someone else has to do something first. You are waiting for them. |
| **Someday** | Maybe, one day. Not a commitment. |
| **Done**, **Dropped**, **Trashed** | Finished; decided against; a mistake. Nothing is ever deleted for good. |

A project is **Active**, **Someday** or finished. An active project with no next action
is **stuck**, and gtd flags it. A note is **Unsorted** until you file it into a project
or area, then **Filed**, later perhaps **Archived**.

**The details of an action**

- **Context**: where or with what you can do it: Calls, Computer, Errands, Home, Office,
  Anywhere, or "Agenda" for things to raise with one person. Engage filters by it.
- **Not before**: hide it until a date. It comes back by itself.
- **Target**: when you would like it done. The normal kind of date.
- **Due**: a hard deadline with consequences. Use it rarely, so that it means something.
- **Energy** and **Time needed**: so Engage can offer what fits your state and your slot.
- **Waits for**: the actions that must be done first.

**Other words**

- **Thread**: the running commentary on any item, like the back of an index card.
- **Theme**: a project set to Someday that you use to collect ideas on one subject.
- **Inbox**: your captures, plus "From others" (for example an action of yours that just became unblocked).

## The daily loop

### 1. Capture, all day

Open gtd, type, press Enter. The field is empty again and nothing else happens. That
is deliberate: no counts, no suggestions, nothing to pull you in.

- One thought per capture. Half a sentence is enough: "tap in kitchen drips ask landlord".
- Shift+Enter adds a line. Pasting several lines asks whether that is one item or one per line.
- The camera and paperclip buttons attach a photo or file, with or without text.
- `c` jumps to Capture from anywhere on a keyboard.
- From the terminal: `gtd add "text"`.

**Already there?** While you type, gtd quietly lists up to four existing items that say
the same thing, also in other words if similarity is on. If you see last week's
version of this thought, press **Add to this instead**: your text goes into that
item's thread and nothing new is created. If you ignore the list, Enter captures as
always.

If you are sharing your screen, switch on **Privacy** in the title bar first (the eye; under More on a phone). Nothing
from the past appears on the capture screen while it is on, and it stays on for that
device until you untick it.

Do not sort, title or judge while capturing. A bad capture that exists beats a good
one you were going to write later.

**No connection?** Capture anyway. gtd says "Kept on this device", the title bar
counts what waits to be sent, and it goes to your inbox once the server can be
reached again, also if you closed the app in between.

### 2. Clarify, once or twice a day

**Inbox → Process inbox.** You get one capture at a time, oldest first. The capture is
on the left; everything you decide about it is in one panel on the right (below it on
a phone). Nothing has to be touched that is already right: for a plain next action,
fix the title and press Enter.

With an AI model set up, **✦ Suggest for all** on the Inbox page lets it read the
whole inbox first. Each panel then opens with proposals marked ✦: look at them,
press `Alt+T` to take them all (or tap the ones you want), and Enter saves. Nothing
is decided until you do.

| In the panel | What it decides |
|---|---|
| Becomes | **Action** (one step; it is set), **Project** (more than one step; a new one, or added to an existing one), **Reference** or **Someday**. The fields below change with it. |
| Title | Fix it so that it will make sense in a month. For an action, one sentence starting with a verb: "Call the plumber about the quote", not "Plumber". For a new project, the finished result, and the next action in the field below. |
| Where does it belong? | Only if you are in a shared space. Set to **Only me**: change it only for what others should see. |
| Who does it | You, or someone you are waiting for. |
| Context, time, energy, dates | Where you can do it (Calls, Errands, …), how long, how much energy, not before, target, due. All optional. |
| Then | For projects: follow-up steps, each waiting for the one before. **Add another step** for more than one. |

**Save and next** (Enter) saves it and shows the next capture. **Done in 2 minutes**
is for what you just did instead of filing it. **Trash** throws it away. There is no
Skip. If you truly cannot decide this one now, **Later** puts it three places back;
it comes up again after those. Alt+1, Alt+2, … press the buttons from the keyboard.

Leaving in the middle is fine. Nothing is saved until you press a button, and the
capture stays at the head of the inbox.

Clarify asks five things: what it becomes, what it is called, which project it
belongs to, its area (if no project says where it belongs), and who does it. Everything needs a place: it
does not save an action without an area, or a note without a project or area. Notes,
place, time, energy, dates and the restriction are under **More**, which
stays open or closed as you left it and says how many of them are set. Everything
there can also be said later on the item's page.

### 3. Engage, when you have time to work

**Engage** asks where you are, how much time you have and how much energy, and shows
at most seven actions that fit. Selecting a place shows only actions for that place
plus those marked "Anywhere".

Of each project only one action is listed, its first; "+2" next to it says that two
more wait in that project. "Show all" under the list brings them all in. An action
without a place disappears as soon as you pick where you are, so Engage tells you
how many have none and offers **Give them a place**: one tap each for place, time
and energy. With an AI model set up, **✦ Suggest** there marks proposals with a dot
for you to accept.

On a project's plan, **✦ Propose steps** (with an AI model set up) drafts the next
few steps in order. Tick the ones you want, reword them, and add them: each waits for
the one before, so the plan grows without flooding Engage.
**People** (the button on Engage, or the "Waiting for …" chip of an action) lists
everyone you have something to talk about with. A person's page shows what you want to
raise with them, what you are waiting for, what they are waiting for from you, and what
changed since you last talked. After a conversation, type or paste your notes there,
tick what is settled and save: the notes become a note of yours, the ticked items are
done, and the page remembers when you talked. A name counts once, however it is
capitalised and whichever space it is written in.

Opening an action and pressing **Back** returns you to the list as you left it.
Changes on an action's page are stored as you make them.

- **Done** completes an action. If something was waiting for it, that becomes "next"
  and shows up in your inbox under "From others" as unblocked.
- **Defer** hides it until a date. **Not now** hides it until you leave the page.
- **Focus** shows one action alone, with a timer and a single capture field, so a
  stray thought costs you five seconds instead of your concentration.
- When you complete a project's last open action, gtd asks for the next one. A
  project without a next action is stuck, and stuck projects are flagged everywhere.

If you subscribed to a calendar (Settings › Calendars), **Today** starts with the
day's appointments: what is fixed, before what is due. gtd only shows them; you keep
your calendar where it is. A meeting held online has a **Join** link.

With your contacts uploaded (Settings › Contacts), **Today** also says whose birthday
it is, and an action can name a contact: its page then has their number, address and
website one tap away, and for a colleague a Teams call.

An appointment shows who of your people it is with as initials (`MB`), and everyone
else as a count (`+13`). On a small call, up to four people with you, the chip also
says how many things you have to raise with that person. The "…" on an appointment
lets you say whom it is with and which project it belongs to; a project's plan page
then lists it, with **Prepare** and **Notes**. To let a calendar know your people,
open the person and pin their mail address under "How calendars know them".

Some entries are on your calendar only so that you know: a child's training that
someone else takes them to. Tick **For information only** behind the same "…", for
this once or for every time it repeats. It stays where it is, set back a little,
and the time until your next appointment in the title bar looks past it.

**Today** is the short list to look at first in the morning: what is due or has its
target today (or is overdue), and what came back today because you deferred it or
because it repeats. It ignores the three questions above.

The tabs **Waiting for** and **Due and targets** are for a quick look, not for working.
**Waiting for** is grouped by whom you wait for, the longest wait on top; a name opens
that person's page.

**Waiting for something, not someone.** Write `gerrit:5208` as what an action waits
for: a source, a colon, a number or name, no spaces. That is a *signal*. A small
watcher outside gtd reports when it is over (the change is merged or abandoned), and
the action is among your next actions again, marked "back today", with a line in its
thread that says what happened. For Gerrit the watcher is `gtdtool watch-gerrit`;
the README says how to set it up. Without a watcher nothing happens by itself, and you
move the action on by hand as before.

Keys: `Ctrl+N` (or `Alt+N`) quick capture from any page without leaving it, `c` capture, `e` Engage, `n` new note, `/` search, `j`/`k` move, `x` done,
`f` full screen, and number keys to answer a wizard question.

## Minutes and call notes

Paste or write the minutes as a note. The things to do in them become actions through
**task lines**: lines that start with `- [ ]`. **Process note** walks through them
and makes each one an action in the project you choose.

If the server has an AI model and the note's space allows it (Settings › AI), the
note has **✦ Suggest task lines**. It reads the text and proposes a line for every
commitment it finds, yours and other people's, each with the sentence it comes from.
Tick the ones that are right and add them; nothing changes before that. Check them
against the minutes: it can miss things.

## Working with others

A **shared space** is what you share: everyone in it sees everything in it. Clarify's
first screen has **Where does it belong?**, set to **Only me**; pick a shared space
for what the others should see.

**Moving something later.** Anything but an area can change spaces from its own page:
**Where does it belong?** in the details. A project (or a theme on the Ideas tab)
takes everything in it along. gtd says how many items move and who will see them
before it does it.

**Giving something to someone.** At "Who does it?" pick a member of the space. It
becomes their next action and shows up in their inbox under "From others" as
*Delegated to you*. It stays on your **Waiting for** list until they finish it. They
can also **hand it back** from the action's page, with a reason that goes into its
thread; you are told.

Later, from the action's own page, **Delegate…** does the same: type who takes it.

- **Someone with an account here** gets it in their inbox, with your notes and
  files, marked as coming from you. Your action stays where it is and waits for
  them. No shared space is needed, and neither of you sees anything else of the
  other's. What either of you writes in the thread reaches the other, so they can
  ask and you can answer. When they finish it or hand it back with a reason, your
  action's thread says so; closing your action is then your step.
- **Anyone else** is a name: the action stays yours, notes and all, and goes on
  your Waiting for list under that name.

There is no need for a second action "ask Kim to…".

For someone who is not a user here, choose **Someone else** and type the name: that
is simply something you are waiting for.

**Places that only make sense for one group**, such as calls to another time zone:
in Settings, give the shared space its own contexts (for example "Calls US"). They
appear next to the usual ones for actions in that space, and under "Where are you?"
in Engage.

**Two servers.** If you use gtd at home and at work, link the two in Settings. A
thought for work that you captured at home then has one more way out in Clarify,
**Send to work**: it goes to your inbox there. (The README says how to set the link
up.) Quicker still: on the capture page, pick **→ work** before you capture, and the
thought goes straight to your inbox there. If the two servers cannot talk right now,
it waits and is delivered later. The chips beside it are your shared spaces: pick
one, and Clarify will start with that space selected.

**Someone who runs their own gtd.** A link can also lead to another person's server.
Then "Who does it" in Clarify offers **Hand over to** with their name, and so does
an action's page. The action stays on your **Waiting for** list; they get it in their
inbox, marked as from you, and organize it their own way. You share the thread: a
comment on either side shows up on the other. When they finish it, drop it or hand
it back with a reason, your action's thread says so and you find it under "From
others". What you do with your action then is up to you.

**An agent instead of a person.** A link can also lead to a program that works for
you (the README says how to start one). Hand an action over to it, and its answer
comes back into the action's thread: **Done** with the result, or **Handed back**
with a question. Answer in the thread and it goes on. An assistant you connect to
gtd can report its work the same way. The **Agents** page lists all of it in the
order it needs you: questions first, then what failed, what is finished, what still
runs. Each entry is an ordinary item: give it a date or a project if it matters.

**Decisions.** When an agent's plan has open points, it puts each one to you
separately. The task's page shows them under **Decisions**: the question, the
options, what the agent would choose. Write in the field below it and press **Ask
back** if you need to know more first, or **Decide** to make what you wrote the
verdict. The Agents page says how many are still open.

**One agent, one area.** An agent that works on one thing should not read the rest.
In **Settings › Tokens**, make a token for an assistant, label it with the agent's
name and choose an area under **Limited to an area**. That agent sees the area's
projects with their actions and notes, and nothing else: not your inbox, not other
areas, not your calendar. What it captures still lands in your inbox, and Clarify
opens with the area set.

## Things you do again and again

For "take out the trash" or "exercise three times a week", open the action and set
**Repeat** in its details:

- **Every day / 2 days / week / …** counts from the day you did it. Do the bins on
  Wednesday instead of Tuesday and the next one is a week from Wednesday.
- **On weekdays…** lets you tick days, for example Monday, Wednesday and Friday.

When you mark a repeating action done, gtd makes the next one and hides it until its
day. There is only ever one of them open: if you skip a week, you find one reminder
waiting, not seven. To stop, drop the action or set Repeat back to "Does not repeat".

## Bringing in old notes

`gtd import obsidian <vault folder>` brings an Obsidian vault in. Every note arrives
as an **unsorted** note, with its links, images and attachments; nothing goes to the
inbox. Run it with `-dry-run` first to see the report without changing anything. It
is safe to run again: files that did not change are skipped.

Then open **Notes** and press **Sweep**. gtd shows the unsorted notes in groups
that are about the same thing, one group per screen. Untick what does not belong, and
decide once for the rest: into a project, a new project, a new theme (a someday
project), an area, or the archive. Skip a group you cannot decide on now.

## The weekly review

The review is what keeps the rest honest. Without it, lists fill with things that are
no longer true and you stop trusting them. Once a week, **Review** walks you through
everything, one decision per screen:

Above it, **Before you start** lists what has not moved for a while: what you wait
for, projects without a next action, next actions nobody touched and things parked as
someday for months. It is there to read, not to work through: the review asks about
each in turn. With an AI model set up, **✦ Propose decisions** adds a proposal to each
entry.

1. **Get clear.** The review does not start until the inbox is empty. Process it first.
2. **Unsorted notes.** File what has piled up.
3. **Projects**, one at a time: still alive? Keep, someday, done or drop. A project you
   keep must have a next action. If it has none, you add one right there, or you decide
   it is not a project you are doing.
4. **Stale actions**: "next" for two weeks without moving. Keep, defer, someday or drop.
5. **Waiting for** longer than a week: nudge (creates a follow-up action), keep or resolved.
6. **Dates**: what has slipped, what is implausible, what is coming up in two weeks.
7. **Someday / maybe**: ten of them each week, the ones you have not looked at longest.
   Activate, keep or drop.
8. **Areas**: an area with no active project is a part of your life you are not moving.

**What got done**, the button above the review, is the look back: everything
finished in the last 7, 14, 30 or 90 days, or between two dates, grouped by project,
with a count per week. Narrow it to an area, a project (its sub-projects included), a
space or a person, add what was dropped if you want to see that too, and use **Copy
as text** for a status report. The day shown is the day a thing was finished.

Each answer takes effect at once. You can stop anywhere and continue later, on any
device: the review remembers where you were. Set your review day in Settings, and a
banner reminds you on that day.

Items you deferred come back by themselves on their date, marked "back today" for
three days.

## Learning the method

gtd points out a few things while you are still getting used to the method:

- On an action or project whose title has a telling shape: a single word ("Kitchen"),
  two steps joined in one ("Call Kim and book the room"), a question, or an action
  and a project with the same name. The hint says what is missing and gives an
  example. It looks at the shape only, so it works in any language and stays quiet
  about everything else.
- With an AI model set up, **✦ Check wording** on the same page asks the model
  whether the title reads as a next action (or, for a project, as a finished result)
  and offers a rewording. You take it or leave it.
- Before the weekly review, each list of things that have not moved says in one
  sentence why it matters, and inbox items older than two days are counted.

**Settings › Learning the method** turns the hints off once the habits are there.

## Projects

A project is an outcome: "Kitchen renovated", not "Kitchen".
**Projects** lists them as a tree. Opening one shows its **plan**:

- its sub-projects, nested, each with done/total and a stuck or slipping flag;
- its actions, with what each one waits for;
- a field to add an action directly;
- its notes, and a **thread**.

Dependencies: drag action A onto action B and A waits for B. On a phone, open A and
use "Waits for" in its details. A waiting action is "planned" and never appears in
Engage until what it waits for is done.

The plan shows this as lines beside the list: a line leaves an action that others
wait for and ends with an arrow at each of them. Point at an action and its lines
light up. The list is in the order things can be done: what waits for nothing on
top, then what waits for that, and so on. To put a new step before another, drag
that other one onto the new step; the list sorts itself.

An action's page shows **From the project** above its own text: what the project
says and the notes filed in it. "Talk to Megan" is then never without what it is
about.

**When an action grows.** Under an action's text are four buttons:

- **+ Before this**: something has to happen first. Type it, press Enter. The new
  action is in the same project, and this one waits for it. Untick "This waits for
  it" if it is merely an earlier step.
- **+ After this**: the follow-up. It waits until this one is done, then it is a
  next action. Add it just before you press Done, or afterwards.
- **Make it a project**: the action has turned out to be more than one step. A new
  project gets its title, and the action moves in together with the steps tied to
  it. Then reword the title as the finished result. Inside a project this makes a
  sub-project.
- **Delegate…**: see "Working with others".

The **thread** is for the running commentary of a project. Type "The plumber says the pipe has to be replaced, two days of work" and press Add. Each entry has **Make this an action**.
Use the thread instead of a new capture when you already know which project a thought
belongs to.

**Board** shows the same actions as columns (Inbox, Next, Planned, Waiting, Deferred,
Someday, Done) and can be narrowed to an area or a project. It is for an overview and
quick fixes. **Areas** are your areas of focus (Home, Health, Finances); an area
with no active project is flagged. An area has no goal and no end; that is what
tells it from a project. Areas can lie in one another (Work › Network): choose
**Part of** in an area's details, or pick the upper area when you add one. What is
in a lower area counts for the upper one too. An area can
also say what may leave: mark it **Local AI only** or **No AI** in its details and
everything below it, sub-areas, projects, actions and notes, follows. Open an area to see its open actions and
projects in one list; in **Engage**, the **Area** choice narrows your next actions to
one area.

## Notes

A note is a Markdown document: headings, lists, tables, code, links, images, files.

**Notes** in the top bar is their home. It lists every note you can see, most recently
changed first, with the first lines of each. The tabs narrow it to Unsorted, Filed or
Archived; the filter box takes words; the project list narrows to one project.

- **Create one** with **New note** on that screen, with the `n` key from anywhere, from
  a project's plan (then it is filed in that project), or by answering "keep as
  reference" in Clarify.
- **The editor** shows what you write on the left and how it will look on the right
  (on a phone, a Preview button switches). It saves by itself a moment after you stop
  typing, and when you leave the page; Cmd+S saves at once. "Saved" next to the buttons
  tells you where you stand. **Done** closes the editor.
- **Link** another item by typing `[[` and picking it by title. Pasting an item's
  address from the browser does the same. The linked item shows "Linked from".
- **Images and files**: paste a screenshot straight from the clipboard, drop a file
  onto the text, or use the paperclip. Images appear inline.
- **New note from this** starts a note that links back to the one you are reading,
  for an idea that grows out of another. On an action or a project it does more:
  the new note starts with the text you wrote there, files included. That is how
  what you collected while doing something becomes reference material. The action
  keeps its text.
- **Task lines**: any line written as `- [ ] call the plumber` is a candidate action.
- **Templates**: if the space has templates for notes, choosing one in Details on an
  empty note fills in its skeleton (for example "Agenda / Decisions").

The **Ideas** tab on the same screen shows what is parked: your themes (someday
projects) with the number of notes in each, and your someday actions, with Activate
and Drop next to each.

### If note-taking never clicked for you

Most note systems ask you to be a librarian: invent folders, add tags, link every note
to its neighbours, and review it all. Few people keep that up, and a vault of
disconnected notes is the usual result. gtd asks for much less.

**You only ever write three kinds of note:**

1. **A record of something that happened**: a call, a meeting, a test result. Write it
   while it happens, in the project it belongs to. Mark promises as task lines. Process
   the tasks afterwards. Then you are done with it.
2. **An idea that is not an action yet.** One thought per note, a few lines. File it
   into a theme. Do not polish it.
3. **A "where this stands" note** for a project or theme: what you believe, what you do
   not know, what happens next. This is the one note worth rewriting, and there is at
   most one per project.

**And you follow one rule: a note lives in a project or a theme.** That is all the
organizing there is. You do not need folders, tags or a habit of linking:

- *Finding it again* is the job of search, which matches by meaning, not only by words.
- *Seeing what belongs together* is the job of "Related" on each note and "Might
  belong here" on each project.
- *Not writing it twice* is the job of "Already there?" on the capture screen.

Keep notes short. A note that has grown past a couple of screens is usually three
notes, or a project that deserves its own "where this stands".

If you are unsure whether something is worth a note, capture it as one line and decide
in Clarify. Most of the time the answer is a next action or the trash, and that is fine.

### Call and meeting notes

1. Before the call, open the project and press **New note**. Type freely during the call.
2. Whenever someone (including you) commits to something, write it as a task line:
   `- [ ] send the plumber the photos`.
3. After the call, press **Process open tasks** on the note. Each task line comes up
   once: adjust the wording, choose the project (it can be a different one for each
   line), a context and dates, and press Create action, or Skip.
4. A processed line turns into a link to its action. The note now shows what was
   agreed and what became of it, and the actions show which call they came from.

## From a stream of half-formed ideas to a picture

This is the part people get wrong with any tool, so here is a method rather than a
feature list.

**The problem:** an immature idea is not an action and not yet a project. If you force
it into either, your lists fill with things you will never do. If you leave it in the
inbox, the inbox stops being trustworthy. If you drop it into a pile of loose notes,
you never see it again.

**The method: every idea gets a home, and homes are themes you keep coming back to.**

1. **Capture it raw.** One line. Do not develop it while you are busy with something else.

2. **In Clarify, be honest at "What is it?"** An immature idea is neither
   an Action nor a Project. Choose:
   - **Someday** if it is a possible thing to do ("learn to bake sourdough").
   - **Reference** if it is a thought, an observation or a question ("the heating bill keeps
     rising: is the insulation the real problem?").
   - **Trash** more often than feels comfortable. Most ideas are noise, and the good
     ones come back.

3. **File it into a theme, not into a pile.** When Clarify asks where a reference note
   belongs, pick a project. If no project fits and this is the second or third idea
   on the same subject, type a name under "Or a new project": that creates the theme.
   Then open that project and set it to **Someday**, so that it does not count as a
   commitment and is not flagged as stuck. You now have a container that costs nothing.

4. **Let the theme's plan page be the picture.** It lists every note you filed there,
   and its thread holds the small additions. When you have a new thought about an
   existing theme, do not capture it: open the theme and add a line to its thread.

5. **Write one summary note per theme when it has a handful of ideas.** Create a note
   in the project called "Where this stands". Link the idea notes with `[[`, and write
   three things: what you now believe, what you still do not know, and what would have
   to be true for this to be worth doing. This is where separate ideas become one
   picture, and it is work only you can do today. (From M7 the tool drafts it; see below.)

6. **Promote it when it is ready.** When the summary note ends in "so I should…",
   write those as task lines, press **Process open tasks**, and set the project to
   Active. From then on it lives in Engage like everything else.

7. **Do the weekly review.** Its Someday step brings ideas back to you ten at a time, and
   you can also look at Notes → Ideas whenever you like. It shows your themes with their notes and your
   someday actions in one place. Activate, keep or drop. Ideas that survive three
   looks without growing can go. Then open the Unsorted tab and file what is there.

**What is missing today, plainly:**

- Unsorted notes are listed under Notes → Unsorted, but nothing groups them for you
  yet. Filing each one into a project or area is by hand until M5.
- With embeddings switched on (M4, see "Similarity" below) the tool notices that a new
  idea resembles older ones. It does not yet group loose notes (M5) or draft the
  summary (M7).

## Similarity

On the **Notes** list, **≈ Similar** on a note shows the notes most like it, nearest
first. A note's own page lists them under "Related notes".

If the server has an embedding model configured, gtd compares items by meaning, in
German and English alike, and only ever within the spaces you are a member of.

- **Clarify** shows up to three existing items that resemble the capture, with a
  score. If one is the same thought, **Duplicate of…** appends the capture to that
  item instead of creating another one. Where you choose a project, the nearest
  projects are offered as **Suggested** chips. Nothing is chosen for you.
- **Search** lists exact matches first, then "Similar in meaning": items that say the
  same with other words.
- An item's page lists **Related** items. A project's plan lists loose notes that
  **might belong here**, with one tap to file them.
- Settings shows the state: ready, building or offline. While the index is building or
  the model does not answer, search says that it is a text match only.

A new capture is compared a second or two after you made it. If you clarify it
faster than that, you get no suggestions for it.

## Finding things again

Type into **Search**: a word you remember, or what the note was about in your own
words. Notes, actions and projects that contain your words appear at once; those
that say the same differently follow and carry the mark "close in meaning". Under
each hit you see the passage that matched. Open it and you land at that passage, not
at the top of a long note.

When a paragraph in a note reminds you of something you wrote elsewhere, select it
and choose **Find similar**. You get the passages of other notes closest to it, and
**Link** puts a link to that note under "See also".

## Bringing order into many notes

Three pages open from the top of the **Notes** list. None of them changes a note
until you press a button, and all of them work without a language model.

- **Map** shows your notes as dots, placed by what they are about. Dots of one colour
  are a cluster, named by the words its titles share. Point at a dot to see its
  title, click to open it; tap a cluster in the legend to list its notes. On a phone
  you get the clusters as lists. The map needs the similarity index. It shows the
  two strongest differences among your notes: take closeness as a hint.
- **Suggest links** walks the notes in which a link could be made: a note names
  another note's title, or still has a link from before the import. Tick what is
  right and press **Link these**, or **Link all on this note**, or **Skip**.
- **Thin notes** lists what has little in it and says why: empty, only the title,
  only links, a copy of an older note, fewer than 12 words. Only notes with nothing
  at all are ticked from the start. Notes with task lines, a thread, files, a link
  from elsewhere or a place in a project are marked. **Archive** or **Trash** the
  ticked ones (Undo is in the message), or **Keep** a note so it is not listed again.

A note's own page shows **Related notes**: up to eight notes close in meaning, each
with a **Link** button that adds it under "See also" at the end of the text. Three
dots say how close: three means it says nearly the same. Below, **n links
suggested** lists the links that could be made in this note.

With a model set up, **Propose a structure** on a note asks it for headings and
lists. You see the note as it is and the proposal side by side. gtd checks that every
sentence is still there and nothing was added; a proposal that fails is discarded.
**Use this structure** replaces the text; the original capture stays as it was.

## Without a connection

On a phone, add gtd to the home screen (the browser's menu offers it). The app then
opens without a connection too, and the title bar says **Offline** and how old what
you see is ("as of 14:02").

- **Read**: your inbox, Engage, projects and plans, the notes list, the calendar,
  people, and the pages of your open actions, your projects and your recent notes
  (changed in the last 90 days, or belonging to an active project). A note you
  opened while connected is there as well. An older one says "Not kept on this
  device".
- **Capture**, with photos and files. It waits on the device and is sent later.
- **Done** on an action and **Add** on a project's plan. They show as "not sent
  yet" until the server has them. If the server refuses one (someone dropped the
  action meanwhile), gtd tells you once.
- Everything else (editing, comments, Clarify, the review, search, AI) says that it
  needs a connection.

Confidential notes and anything marked "No sharing" are never stored on a device:
without a connection you see their titles, not their text.

**Settings › Offline** shows how much this device holds and what is waiting, and has
**Refresh now** and **Remove offline data from this device**. Signing out removes it
as well; if something is still waiting to be sent, gtd asks you to send or remove it
first.

## Settings

**Capture tokens** (for a shortcut on your phone or a mail rule) and **Linked servers**
are set up here too.

If you are an admin of the server, Settings has an **Administration** button: add
users, set a password for someone, create shared spaces and choose their members. It
asks for your password and stays open for 15 minutes.

Language, theme (Light, Dark, System), your own contexts (usable in your personal
space), and templates. A template adds structured fields to notes, projects or
actions of a space, for example a "stage" on job applications that then shows as a
badge and can filter the board.

## Backups

`gtd snapshot create` takes a consistent snapshot; `gtd export <dir>` writes everything
as readable Markdown files, which you can keep in a git repository. `gtd import -restore`
rebuilds a server from such an export.
