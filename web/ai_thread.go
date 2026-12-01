package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// A question to the model in an item's thread ("@ai", COLLAB §5). The user
// asks by pressing the button or by beginning a comment with "@ai"; the
// question is their comment, and the answer arrives as a comment marked as
// the model's, with a line under "From others". The answer is text: it
// changes nothing, and the model is given only what the item's restriction
// and those of the related notes allow (the gate, as for every AI button).

const (
	threadBody    = 48000 // characters of the item's own text that are sent: the item is what the question is about
	threadProject = 3000  // … of its project's text
	threadPassage = 1200  // … and of each related note
	threadRelated = 5
	threadLast    = 30 // comments of the thread
)

// askInThread answers POST /items/{id}/ai {question}: the question becomes
// the user's comment, and the reply is written when the model has answered.
// The request does not wait for it (invariant 7).
func (s *Server) askInThread(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Question string `json:"question"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	q := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(in.Question), "@ai"))
	if q == "" || len(q) > 4000 {
		return fmt.Errorf("%w: a question of 1 to 4000 characters", core.ErrInvalid)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	p, err := s.aiFor(a.user, st.Space)
	if err != nil {
		return err
	}
	if err := gate(st, it, core.ExitAI(p.Local())); err != nil {
		return err // said before anything is written: the question would get no answer
	}
	if _, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpComment, Item: it.ID, Payload: mustJSON(core.Comment{Body: "@ai " + q})}); err != nil {
		return err
	}
	go s.replyInThread(a.user, it.Space, it.ID, q, p)
	return reply(w, map[string]string{"model": p.Name()})
}

// replyInThread asks the model and writes its answer, or why there is none,
// into the thread.
func (s *Server) replyInThread(user, space, id, q string, p ai.Provider) {
	v, err := s.st.View(user)
	if err != nil {
		return
	}
	text := ""
	if c, err := s.threadContext(v, space, id, q, p); err != nil {
		text = "No answer: " + err.Error()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if text, err = ai.ThreadReply(ctx, p, c); err != nil {
			fmt.Fprintf(errLog, "gtd: ai: asked by %s in the thread of %s: %v\n", user, id, err)
			text = "No answer: the model could not be asked (" + err.Error() + ")."
		} else if text == "" {
			text = "No answer: the model returned nothing."
		}
	}
	if len(text) > maxNoteText {
		text = text[:maxNoteText]
	}
	// Written as a comment that came from elsewhere: it says who answered,
	// and the user finds it under "From others".
	if _, err := v.Apply(space, core.Op{Via: core.ViaLink, Type: core.OpComment, Item: id,
		Payload: mustJSON(core.Comment{Body: text, From: "✦ " + p.Name(), AI: true})}); err != nil {
		fmt.Fprintf(errLog, "gtd: ai: the answer for %s in the thread of %s could not be written: %v\n", user, id, err)
	}
}

// threadContext collects what the model is given: the item, its project,
// the thread, and the related notes of the same space that may go to it.
func (s *Server) threadContext(v *store.View, space, id, q string, p ai.Provider) (ai.ThreadContext, error) {
	st, err := v.State(space)
	if err != nil {
		return ai.ThreadContext{}, err
	}
	it := st.Item(id)
	if it == nil {
		return ai.ThreadContext{}, fmt.Errorf("%w: item %s", core.ErrNotFound, id)
	}
	cut := func(text string, n int) string {
		if r := []rune(text); len(r) > n {
			return string(r[:n]) + "…"
		}
		return text
	}
	c := ai.ThreadContext{Kind: it.Kind, Title: it.Title, Body: cut(strings.TrimSpace(it.Body), threadBody), Question: q}
	if pr := st.Item(it.Project); pr != nil && mayAI(st, pr, p) {
		c.Project = pr.Title + "\n" + cut(strings.TrimSpace(pr.Body), threadProject)
	}
	comments, _ := v.Comments(space, id)
	if len(comments) > threadLast {
		comments = comments[len(comments)-threadLast:]
	}
	for _, x := range comments {
		if x.Deleted || strings.TrimSpace(x.Body) == "" {
			continue
		}
		who := x.Author
		if x.From != "" {
			who = x.From
		} else if u := s.st.User(x.Author); u != nil && u.Name != "" {
			who = u.Name
		}
		c.Thread = append(c.Thread, who+": "+cut(strings.Join(strings.Fields(x.Body), " "), 800))
	}
	rel := s.Embed.SimilarTo(v, it, 3*threadRelated, func(x *core.Item) bool {
		return x.Space == space && x.Kind == core.KindNote && x.State != core.StTrashed && !x.Confidential && mayAI(st, x, p)
	})
	for _, h := range rel.Hits {
		x := st.Item(h.ID)
		if x == nil || len(c.Related) == threadRelated {
			continue
		}
		text := passage(x.Body, q+" "+it.Title)
		if text == "" {
			continue
		}
		c.Related = append(c.Related, ai.Passage{Title: x.Title, Text: cut(text, threadPassage), Written: x.Created.Format(time.DateOnly)})
	}
	return c, nil
}
