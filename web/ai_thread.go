package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/store"
)

// A question to the model in an item's thread ("@ai", COLLAB §5). The user
// asks by beginning a thread entry with "@ai"; the question is their
// comment, and the answer arrives as a comment marked as the model's, with
// a line under "From others". The answer is text: it changes nothing, and
// the model is given only what the item's restriction and those of the
// related notes allow (the gate, as for every AI button).
//
// An entry that begins with "@notes" asks the notes instead (ai_ask.go):
// the model is given the question and the passages found for it, not the
// item, and the answer names the notes it was taken from. Everyone who reads
// the thread reads the answer, so a note is asked only if all of them could
// read it: the members of the item's space and whoever the item is shared
// with must all be members of the note's space. On an item only the user
// sees, that is every note they have.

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
	q, notes := strings.TrimSpace(in.Question), false
	if rest, ok := cutAt(q, "@notes"); ok {
		q, notes = rest, true
	} else if rest, ok := cutAt(q, "@ai"); ok {
		q = rest
	}
	if limit := map[bool]int{false: 4000, true: 1000}[notes]; q == "" || len(q) > limit {
		return fmt.Errorf("%w: a question of 1 to %d characters", core.ErrInvalid, limit)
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
	if notes {
		// The item is not sent, so its restriction does not stand in the way.
		if _, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpComment, Item: it.ID, Payload: mustJSON(core.Comment{Body: "@notes " + q})}); err != nil {
			return err
		}
		go s.notesInThread(a.user, it.Space, it.ID, q, p)
		return reply(w, map[string]string{"model": p.Name()})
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

// cutAt takes a word like "@ai" off the beginning of a text, whatever its
// case: "@ai what…" yes, "@aino what…" no.
func cutAt(text, word string) (string, bool) {
	if len(text) < len(word) || !strings.EqualFold(text[:len(word)], word) {
		return text, false
	}
	rest := text[len(word):]
	if rest != "" && !strings.ContainsAny(rest[:1], " \t\n,:") {
		return text, false
	}
	return strings.TrimSpace(strings.TrimLeft(rest, ",:")), true
}

// notesInThread asks the notes that every reader of the item's thread can
// read and writes the answer, with the notes it names, into the thread.
func (s *Server) notesInThread(user, space, id, q string, p ai.Provider) {
	v, err := s.st.View(user)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var readers []string
	if st, err := v.State(space); err == nil {
		readers = slices.Clone(st.Space.Members)
		if it := st.Item(id); it != nil {
			readers = append(readers, it.Viewers...)
		}
	}
	open := map[string]bool{}
	for _, sp := range v.Spaces() {
		open[sp.ID] = len(readers) > 0 && !slices.ContainsFunc(readers, func(u string) bool { return !sp.HasMember(u) })
	}
	ans, err := s.askNotes(ctx, v, user, p, q, func(space string) bool { return open[space] })
	text := ans.text
	switch {
	case err != nil:
		fmt.Fprintf(errLog, "gtd: ai: asked by %s about the notes in the thread of %s: %v\n", user, id, err)
		text = "No answer: the model could not be asked (" + err.Error() + ")."
	case ans.state != embed.StateOK:
		text = "No answer: the notes cannot be searched by meaning right now (" + ans.state + ")."
	case text == "":
		text = "No answer: the notes that everyone reading this thread can see say nothing about it."
	default:
		// The numbers in the answer, as links to the notes they stand for.
		var b strings.Builder
		b.WriteString(text + "\n")
		for _, src := range ans.sources {
			fmt.Fprintf(&b, "\n[%d] [[%s]] (%s)", src.N, src.ID, src.Written)
		}
		text = b.String()
	}
	if len(text) > maxNoteText {
		text = text[:maxNoteText]
	}
	if _, err := v.Apply(space, core.Op{Via: core.ViaLink, Type: core.OpComment, Item: id,
		Payload: mustJSON(core.Comment{Body: text, From: "✦ " + p.Name(), AI: true})}); err != nil {
		fmt.Fprintf(errLog, "gtd: ai: the answer for %s in the thread of %s could not be written: %v\n", user, id, err)
	}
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
