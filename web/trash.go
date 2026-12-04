package web

import (
	"net/http"
	"sort"
	"time"

	"github.com/fiber/gtd/core"
)

// trashed is one line of the Trash page.
type trashed struct {
	Brief
	Trashed  time.Time `json:"trashed"`  // when it was last changed: for the trash, when it went there
	Expunges string    `json:"expunges"` // the day it is removed for good
	Restore  string    `json:"restore"`  // the state Restore puts it back into
	Rev      uint64    `json:"rev"`
}

const trashShown = 500

// trash lists what is in the trash of the user's spaces, the last trashed
// first: to look over what will go, and to take something back.
//
//	GET /trash → {items, more, days}
func (s *Server) trash(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	today := s.today()
	out := []trashed{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		st.Each(func(it *core.Item) {
			if it.State != core.StTrashed {
				return
			}
			x := trashed{Brief: brief(st, it, today, nil), Trashed: it.Updated, Rev: it.Rev,
				Expunges: core.ExpungeAt(it).In(s.st.Now().Location()).Format(time.DateOnly)}
			if to := core.Transitions(it); len(to) > 0 {
				x.Restore = to[0]
			}
			out = append(out, x)
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Trashed.Equal(out[j].Trashed) {
			return out[i].Trashed.After(out[j].Trashed)
		}
		return out[i].ID > out[j].ID
	})
	more := len(out) > trashShown
	if more {
		out = out[:trashShown]
	}
	return reply(w, map[string]any{"items": out, "more": more, "days": core.TrashDays})
}
