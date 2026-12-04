package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// Recent changes: "what did I just click?" (DECISIONS 2026-12-03). The
// user's own last changes, read from the log, newest first, each with a way
// back where there is one (core.Undo). Taking a change back is an op of the
// user's like any other, so it stands in this list too and can itself be
// taken back.
//
// Listed is what the user did in the web pages: not what an assistant, a
// linked server, a sync or a rule did in their name. The text of a note is
// saved every few seconds while it is written; those saves in a row are one
// entry, and taking it back restores the text from before the first.

const (
	recentShown = 50  // entries listed
	recentRead  = 600 // ops read per space to find them
)

type recentField struct {
	Field string `json:"field"`
	Label string `json:"label"`
	Old   string `json:"old"`
	New   string `json:"new"`
}

type recentEntry struct {
	ID      string        `json:"id"` // the op, or the last of the ops, it stands for
	TS      time.Time     `json:"ts"`
	Item    string        `json:"item,omitempty"`
	Title   string        `json:"title"`
	Kind    string        `json:"kind,omitempty"`
	Gone    bool          `json:"gone,omitempty"`   // the item is in the trash or no longer here
	What    string        `json:"what"`             // created, state, changed, comment, comment_deleted, attached, detached
	From    string        `json:"from,omitempty"`   // for state: the states
	To      string        `json:"to,omitempty"`     //
	Fields  []recentField `json:"fields,omitempty"` // for changed
	Text    string        `json:"text,omitempty"`   // a comment's first line, a file's name
	CanUndo bool          `json:"can_undo"`

	op core.Op // what Undo is asked about: the op, or one that stands for several
}

// recent returns the user's last changes with whether each can be taken back.
func (s *Server) recentEntries(v *store.View, user, lang string) ([]recentEntry, error) {
	var ops []core.Op
	for _, sp := range v.Spaces() {
		list, err := v.Ops(sp.ID, recentRead)
		if err != nil {
			return nil, err
		}
		for _, op := range list {
			if op.Actor == user && op.Via == "web" && op.Type != core.OpMove && op.Type != core.OpImport && op.Type != core.OpExpunge {
				ops = append(ops, op)
			}
		}
	}
	sort.SliceStable(ops, func(i, j int) bool {
		if !ops[i].TS.Equal(ops[j].TS) {
			return ops[i].TS.After(ops[j].TS)
		}
		return ops[i].ID > ops[j].ID
	})
	onlyBody := func(op core.Op) bool {
		return op.Type == core.OpPatch && len(op.Changes) == 1 && op.Changes[0].Field == "body"
	}
	states := map[string]*core.State{}
	var out []recentEntry
	for i := 0; i < len(ops) && len(out) < recentShown; i++ {
		op := ops[i]
		// Saves of one text in a row are one change: from before the first
		// to after the last.
		for onlyBody(op) && i+1 < len(ops) && onlyBody(ops[i+1]) && ops[i+1].Item == op.Item && ops[i+1].Space == op.Space {
			i++
			op.Changes = []core.FieldChange{{Field: "body", Old: ops[i].Changes[0].Old, New: op.Changes[0].New}}
		}
		e := recentEntry{ID: op.ID, TS: op.TS, Item: op.Item, op: op}
		st := states[op.Space]
		if st == nil {
			var err error
			if st, err = v.State(op.Space); err != nil {
				continue
			}
			states[op.Space] = st
		}
		it := st.Item(op.Item)
		if it != nil {
			e.Title, e.Kind, e.Gone = it.Title, it.Kind, it.State == core.StTrashed
		} else {
			e.Gone = true
		}
		var cur *core.Comment
		switch op.Type {
		case core.OpCreate:
			e.What = "created"
			var made core.Item
			if json.Unmarshal(op.Payload, &made) == nil {
				if e.Title == "" {
					e.Title = made.Title
				}
				e.Kind = made.Kind
			}
		case core.OpTransition:
			e.What = "state"
			for _, c := range op.Changes {
				if c.Field == "state" {
					json.Unmarshal(c.Old, &e.From)
					json.Unmarshal(c.New, &e.To)
				}
			}
		case core.OpPatch:
			e.What = "changed"
			for _, c := range op.Changes {
				f := recentField{Field: c.Field, Label: s.fieldLabel(lang, c.Field)}
				if c.Field != "body" {
					f.Old, f.New = s.shownValue(v, c.Old), s.shownValue(v, c.New)
				}
				e.Fields = append(e.Fields, f)
			}
		case core.OpComment, core.OpDeleteComment:
			e.What = "comment"
			var c core.Comment
			var p struct{ Comment string }
			if op.Type == core.OpDeleteComment {
				e.What = "comment_deleted"
				json.Unmarshal(op.Payload, &p)
			} else if json.Unmarshal(op.Payload, &c) == nil {
				e.Text, p.Comment = oneLineOf(c.Body, 120), c.ID
			}
			if it != nil && op.Type == core.OpComment {
				list, _ := v.Comments(op.Space, op.Item)
				for _, x := range list {
					if x.ID == p.Comment {
						cur = x
					}
				}
			}
		case core.OpAttach, core.OpDetach:
			e.What = map[string]string{core.OpAttach: "attached", core.OpDetach: "detached"}[op.Type]
			var a core.Attachment
			json.Unmarshal(op.Payload, &a)
			e.Text = a.Name
		default:
			continue
		}
		// Whether it can be taken back is tried, not guessed: the way back
		// is built and put to the rules without being applied.
		if back, err := core.Undo(st, op, cur); err == nil {
			try := *st
			try.Pending, try.Comment = map[string]*core.Item{}, cur
			back.Actor, back.Space, back.TS, back.ID = user, op.Space, s.st.Now(), "try"
			_, err := core.Apply(&try, back, func() string { return "try" })
			e.CanUndo = err == nil
		}
		out = append(out, e)
	}
	return out, nil
}

// fieldLabel is a field's name as the pages call it.
func (s *Server) fieldLabel(lang, field string) string {
	for _, key := range []string{"field." + field, "item." + field, "recent.field." + field} {
		if l := s.t(lang, key); l != key {
			return l
		}
	}
	return strings.ReplaceAll(field, "_", " ")
}

// shownValue is a field's value in a few words: an item by its title.
func (s *Server) shownValue(v *store.View, raw json.RawMessage) string {
	var x any
	if len(raw) == 0 || json.Unmarshal(raw, &x) != nil {
		return ""
	}
	var one func(x any) string
	one = func(x any) string {
		switch t := x.(type) {
		case string:
			if it, err := v.Find(t); err == nil && len(t) >= 20 {
				return it.Title
			}
			return oneLineOf(t, 80)
		case bool:
			if t {
				return "✓"
			}
			return ""
		case []any:
			var parts []string
			for _, e := range t {
				parts = append(parts, one(e))
			}
			return strings.Join(parts, ", ")
		case nil:
			return ""
		case map[string]any:
			return "…"
		}
		return fmt.Sprint(x)
	}
	return one(x)
}

func oneLineOf(s string, most int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}

// recent lists the user's last changes.
//
//	GET /recent → {entries}
func (s *Server) recent(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	entries, err := s.recentEntries(v, a.user, s.lang(r, a.user))
	if err != nil {
		return err
	}
	noKeep(w)
	if entries == nil {
		entries = []recentEntry{}
	}
	return reply(w, map[string]any{"entries": entries})
}

// undoRecent takes one of the listed changes back.
//
//	POST /recent/{id}/undo → {item}
func (s *Server) undoRecent(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	entries, err := s.recentEntries(v, a.user, s.lang(r, a.user))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.ID != r.PathValue("id") {
			continue
		}
		st, err := v.State(e.op.Space)
		if err != nil {
			return err
		}
		var cur *core.Comment
		if e.op.Type == core.OpComment {
			var c core.Comment
			json.Unmarshal(e.op.Payload, &c)
			list, _ := v.Comments(e.op.Space, e.op.Item)
			for _, x := range list {
				if x.ID == c.ID {
					cur = x
				}
			}
		}
		back, err := core.Undo(st, e.op, cur)
		if err != nil {
			return &keyError{http.StatusConflict, "recent.cannot", ""}
		}
		if _, err := v.Apply(e.op.Space, back); err != nil {
			return err
		}
		return reply(w, map[string]string{"item": e.op.Item})
	}
	return &keyError{http.StatusNotFound, "recent.not_listed", ""}
}
