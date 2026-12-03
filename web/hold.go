package web

import (
	"net/http"
	"time"

	"github.com/fiber/gtd/core"
)

// Editing a note of a shared space: no two people edit it at once. The
// editor takes a hold before it opens, renews it while it is open and gives
// it back when the user is done (store/hold.go has the rule and the times).

// Holder is who edits an item.
type Holder struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Since time.Time `json:"since"`
}

// nameOf is a user's name as people read it.
func (s *Server) nameOf(id string) string {
	if u := s.st.User(id); u != nil && u.Name != "" {
		return u.Name
	}
	return id
}

// hold takes the item for the user to edit, or renews their hold.
//
//	POST /items/{id}/hold → {mine, held_by, renew}
//
// mine says the user may edit; otherwise held_by is who does. renew is the
// number of seconds after which the editor asks again.
func (s *Server) hold(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	if it.State == core.StTrashed {
		return &keyError{http.StatusConflict, "note.held_trashed", ""}
	}
	by, since, err := v.Hold(it.ID)
	if err != nil {
		return err
	}
	out := map[string]any{"mine": by == "" || by == a.user, "renew": 20}
	if by != "" && by != a.user {
		out["held_by"] = Holder{by, s.nameOf(by), since}
	}
	return reply(w, out)
}

// release ends the user's hold.
//
//	DELETE /items/{id}/hold
func (s *Server) release(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	v.Release(r.PathValue("id"))
	return reply(w, map[string]bool{"ok": true})
}
