// Package core holds the domain types and rules of gtd. It is pure: no I/O, no
// clocks, no randomness. Callers pass time and ID generation in.
package core

import (
	"encoding/json"
	"errors"
	"time"
)

// Item kinds.
const (
	KindCapture = "capture"
	KindAction  = "action"
	KindProject = "project"
	KindNote    = "note"
	KindArea    = "area"
)

// Item states.
const (
	StInbox    = "inbox"
	StNext     = "next"
	StPlanned  = "planned"
	StWaiting  = "waiting"
	StSomeday  = "someday"
	StDone     = "done"
	StDropped  = "dropped"
	StTrashed  = "trashed"
	StActive   = "active"
	StUnsorted = "unsorted"
	StFiled    = "filed"
	StArchived = "archived"
	StRetired  = "retired"
)

// Op types.
const (
	OpCreate        = "create"
	OpPatch         = "patch"
	OpTransition    = "transition"
	OpComment       = "comment"
	OpAttach        = "attach"
	OpDetach        = "detach" // takes an attachment off an item; the blob stays (invariant 6)
	OpDeleteComment = "delete_comment"
	OpImport        = "import" // marks the start or the end of an import run; changes nothing
	OpMove          = "move"   // an item leaves this space, or arrives in it (move.go)
	// OpExpunge removes a trashed item for good (expunge.go). It is also
	// what the earlier ops about that item are replaced by in the log.
	OpExpunge = "expunge"
)

// Space kinds.
const (
	SpacePersonal = "personal"
	SpaceShared   = "shared"
)

// Notification types created in M0.
const (
	NoteUnblocked      = "unblocked"
	NoteBlockerDropped = "blocker_dropped"
	NoteTime           = "its_time" // "not before" named a time of day, and it has come
)

// System is the actor of derived ops (dependency rule, tickler).
const System = "system"

// Version is the schema version written into every stored record.
const Version = 1

// Errors returned by Apply. They are wrapped with details; test with errors.Is.
var (
	ErrInvalid  = errors.New("invalid")
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

type Source struct {
	Via string `json:"via,omitempty" yaml:"via,omitempty"`
	Ref string `json:"ref,omitempty" yaml:"ref,omitempty"`
	By  string `json:"by,omitempty" yaml:"by,omitempty"`
}

type Attachment struct {
	SHA256 string `json:"sha256" yaml:"sha256"`
	Name   string `json:"name,omitempty" yaml:"name,omitempty"`
	MIME   string `json:"mime,omitempty" yaml:"mime,omitempty"`
	Size   int64  `json:"size" yaml:"size"`
}

// Item is the stored record of SPEC §2. Its JSON encoding is canonical: zero
// values are omitted, so marshal(unmarshal(x)) == x for every stored item.
type Item struct {
	V           int       `json:"v"`
	ID          string    `json:"id"`
	Space       string    `json:"space"`
	Kind        string    `json:"kind"`
	Title       string    `json:"title,omitempty"`
	State       string    `json:"state"`
	Rev         uint64    `json:"rev,omitempty"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated,omitzero"`
	UpdatedBy   string    `json:"updated_by,omitempty"`
	Original    string    `json:"original,omitempty"`
	Source      Source    `json:"source,omitzero"`
	AIGenerated bool      `json:"ai_generated,omitempty"`
	Area        string    `json:"area,omitempty"`
	Project     string    `json:"project,omitempty"`
	Parent      string    `json:"parent,omitempty"`
	// More relations inside the space (relations.go): the areas an item is
	// in besides its first, the projects an action also counts for besides
	// its home project, and the projects a project builds on.
	MoreAreas   []string `json:"more_areas,omitempty"`
	AlsoFor     []string `json:"also_for,omitempty"`
	BuildsOn    []string `json:"builds_on,omitempty"`
	Context     string   `json:"context,omitempty"`
	Owner       string   `json:"owner,omitempty"`
	DelegatedBy string   `json:"delegated_by,omitempty"`
	WaitingOn   string   `json:"waiting_on,omitempty"`
	// Contact is the name of whoever the action is done with or at: the
	// supplier to call, the office to write to. A name, like WaitingOn; each
	// reader's own imported contacts say what is known about it.
	Contact    string   `json:"contact,omitempty"`
	BlockedBy  []string `json:"blocked_by,omitempty"`
	DeferUntil string   `json:"defer_until,omitempty"`
	// DeferTime: on the day of DeferUntil, not before this time of the
	// server's clock (HH:MM). The tickler clears both when it has come.
	DeferTime   string            `json:"defer_time,omitempty"`
	Target      string            `json:"target,omitempty"`
	Due         string            `json:"due,omitempty"`
	Energy      string            `json:"energy,omitempty"`
	Time        string            `json:"time,omitempty"`
	Repeat      string            `json:"repeat,omitempty"` // actions: 2d, 1w or mon,wed,fri (repeat.go)
	Template    string            `json:"template,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
	Attachments []Attachment      `json:"attachments,omitempty"`
	DerivedFrom []string          `json:"derived_from,omitempty"`
	// NeededFor is the task of an agent that waits for this item: the
	// agent put it into the inbox because it cannot go on before it is
	// done (core.Needs). The user can take the tie off; nobody adds one.
	NeededFor string `json:"needed_for,omitempty"`
	// Viewers are the users this one item is shared with (share.go): they
	// see it and write in its thread, and need not be members of its space.
	Viewers []string `json:"viewers,omitempty"`
	// AgentSees names the thread entries of viewers that someone of the
	// space released for assistants and agents (share.go). Without that, no
	// assistant is shown what a viewer wrote.
	AgentSees []string `json:"agent_sees,omitempty"`
	Generated bool     `json:"generated,omitempty"`
	// Confidential: a note whose text is shown only after the reader has
	// unlocked it, and never to a machine (search, similarity, AI, MCP see
	// its title only). It is discretion, not encryption.
	Confidential bool `json:"confidential,omitempty"`
	// InboxAll: a note of a shared space that is shown on the Inbox page of
	// every member, set by any of them.
	InboxAll bool `json:"inbox_all,omitempty"`
	// Restrict is the item's own mark of what may leave (restrict.go):
	// "" (cloud AI allowed), "local", "no_ai" or "private". What holds for
	// the item is the strictest of this and what it inherits (Effective).
	Restrict string `json:"restrict,omitempty"`
	// Tracked: the note is gtd's copy of a file that lives elsewhere and
	// follows it (tracked.go).
	Tracked  *Tracked        `json:"tracked,omitempty"`
	Conflict json.RawMessage `json:"conflict,omitempty"`
	Imported map[string]any  `json:"imported,omitempty"`
	Body     string          `json:"body,omitempty"`
}

type FieldChange struct {
	Field string          `json:"field"`
	Old   json.RawMessage `json:"old,omitempty"`
	New   json.RawMessage `json:"new,omitempty"`
}

// Op is the only way state changes (STORAGE §3).
type Op struct {
	V       int             `json:"v"`
	ID      string          `json:"id"`
	Space   string          `json:"space"`
	Seq     uint64          `json:"seq"`
	TS      time.Time       `json:"ts"`
	Actor   string          `json:"actor"`
	Via     string          `json:"via"`
	Type    string          `json:"type"`
	Item    string          `json:"item,omitempty"`
	BaseRev uint64          `json:"base_rev,omitempty"`
	Changes []FieldChange   `json:"changes,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type TemplateField struct {
	Key     string            `json:"key" yaml:"key"`
	Type    string            `json:"type" yaml:"type"`
	Options []string          `json:"options,omitempty" yaml:"options,omitempty"`
	Label   map[string]string `json:"label,omitempty" yaml:"label,omitempty"`
	Tickler bool              `json:"tickler,omitempty" yaml:"tickler,omitempty"`
}

type Template struct {
	Key    string            `json:"key" yaml:"key"`
	Kind   string            `json:"kind" yaml:"kind"`
	Label  map[string]string `json:"label,omitempty" yaml:"label,omitempty"`
	Fields []TemplateField   `json:"fields,omitempty" yaml:"fields,omitempty"`
	Body   string            `json:"body,omitempty" yaml:"body,omitempty"`
}

type Space struct {
	V        int      `json:"v" yaml:"-"`
	ID       string   `json:"id" yaml:"id"`
	Name     string   `json:"name" yaml:"name"`
	Kind     string   `json:"kind" yaml:"kind"`
	Members  []string `json:"members" yaml:"members"`
	People   []string `json:"people,omitempty" yaml:"people,omitempty"`
	Contexts []string `json:"contexts,omitempty" yaml:"contexts,omitempty"` // a shared space\'s own contexts, besides the canonical ones
	// Docs: a shared space that is a collection of documents. Only notes
	// come into being there (DECISIONS 2026-12-03). A shared space without
	// it is of the kind from before, which held actions and projects too.
	Docs bool `json:"docs,omitempty" yaml:"docs,omitempty"`
	// AI says which generation backends may read this space's text: "off"
	// (none), "local" (only one that runs on the operator's machines; the
	// default, also when empty) or "any" (also a cloud model).
	AI string `json:"ai,omitempty" yaml:"ai,omitempty"`
	// Terms are the space's protected terms (customer names, domains,
	// contract numbers): an item that mentions one is raised to TermsTier
	// ("local" when empty; restrict.go).
	Terms     []string   `json:"terms,omitempty" yaml:"terms,omitempty"`
	TermsTier string     `json:"terms_tier,omitempty" yaml:"terms_tier,omitempty"`
	Templates []Template `json:"templates,omitempty" yaml:"templates,omitempty"`
	Created   time.Time  `json:"created" yaml:"-"`
}

type User struct {
	V                int      `json:"v"`
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Lang             string   `json:"lang,omitempty"`
	Service          bool     `json:"service,omitempty"`
	Disabled         bool     `json:"disabled,omitempty"` // deactivated: no login, no token, no SSH key gets in
	PasswordHash     string   `json:"password_hash,omitempty"`
	SSHKeys          []string `json:"ssh_keys,omitempty"`
	PersonalContexts []string `json:"personal_contexts,omitempty"`
	Aliases          []string `json:"aliases,omitempty"` // how the user appears in notes ("Sven", "SE")
	ReviewWeekday    int      `json:"review_weekday,omitempty"`
	NoCoach          bool     `json:"no_coach,omitempty"` // hints about how titles are put, and why the review lists what it lists, are off
	PersonalSpace    string   `json:"personal_space"`
}

type Comment struct {
	V           int               `json:"v"`
	ID          string            `json:"id"`
	Item        string            `json:"item"`
	Author      string            `json:"author"`
	TS          time.Time         `json:"ts"`
	Body        string            `json:"body,omitempty"`
	Mentions    []string          `json:"mentions,omitempty"`
	Attachments []Attachment      `json:"attachments,omitempty"`
	AI          bool              `json:"ai,omitempty"`
	From        string            `json:"from,omitempty"`    // the linked server it came from (link.go)
	Agent       string            `json:"agent,omitempty"`   // … and the agent that wrote it there, if it was not the person
	Outcome     string            `json:"outcome,omitempty"` // what became of the handed-over copy there
	Status      string            `json:"status,omitempty"`  // an agent's report: where its work stands (agent.go)
	Topic       string            `json:"topic,omitempty"`   // the decision it belongs to, by its key (agent.go, Decisions)
	Proposals   []json.RawMessage `json:"proposals,omitempty"`
	// Viewer: written by someone the item is shared with, who is not in its
	// space (share.go). Set by Apply, never by the sender. Such an entry is
	// for the people of the space: it answers no agent and decides nothing.
	Viewer bool `json:"viewer,omitempty"`
	// Answers: an agent's entry that answers a question the user put to it
	// by name in this thread (agent.go, Asked). Set by the MCP door, which
	// reads the thread; no other sender can set it.
	Answers bool `json:"answers,omitempty"`
	Deleted bool `json:"deleted,omitempty"`
}

// Notification is one entry of a user's "From others" inbox.
type Notification struct {
	V         int       `json:"v"`
	User      string    `json:"user"`
	Seq       uint64    `json:"seq"`
	Type      string    `json:"type"`
	Space     string    `json:"space"`
	Item      string    `json:"item,omitempty"`
	Comment   string    `json:"comment,omitempty"`
	From      string    `json:"from,omitempty"`
	TS        time.Time `json:"ts"`
	Dismissed bool      `json:"dismissed,omitempty"`
}
