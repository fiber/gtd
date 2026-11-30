package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
)

// Ask your notes: a question answered from the user's own notes, with the
// notes it was answered from. The similarity index finds the notes closest to
// the question; the passages of the nearest ones go to the model with the
// question; the answer has to name its passages.
//
// Only notes of spaces the user is a member of are found at all (invariant
// 4), and only those of spaces whose AI setting allows the backend are sent.

const (
	askNotes   = 6    // how many notes are offered to the model
	askPassage = 1500 // characters of a note that are sent
)

// askSource is a note an answer names.
type askSource struct {
	N         int    `json:"n"` // the number it has in the answer
	ID        string `json:"id"`
	Title     string `json:"title"`
	State     string `json:"state"`
	SpaceName string `json:"space_name"`
	Written   string `json:"written"` // the day the note was written
}

// passage picks the part of a note that goes to the model: the paragraph
// group (as the index cuts them) that shares the most words with the
// question, or the beginning.
func passage(body, question string) string {
	chunks := embed.Chunks(body)
	if len(chunks) == 0 {
		return ""
	}
	var words []string
	for _, w := range strings.Fields(strings.ToLower(question)) {
		if w = strings.Trim(w, ".,;:!?\"'()"); len(w) >= 3 {
			words = append(words, w)
		}
	}
	best, most := 0, 0
	for i, c := range chunks {
		lower, n := strings.ToLower(c), 0
		for _, w := range words {
			if strings.Contains(lower, w) {
				n++
			}
		}
		if n > most {
			best, most = i, n
		}
	}
	text := strings.TrimSpace(chunks[best])
	if r := []rune(text); len(r) > askPassage {
		text = string(r[:askPassage]) + "…"
	}
	return text
}

// ask answers a question from the user's notes.
//
//	POST /ask {question} → {state, html, sources: [{n, id, title, …}], skipped}
//
// state is the similarity index's (anything but "ok": no answer is possible
// and nothing was sent). An empty html with state "ok" means that the notes
// do not answer the question.
func (s *Server) ask(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Question string `json:"question"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	q := strings.TrimSpace(in.Question)
	if q == "" || len(q) > 1000 {
		return fmt.Errorf("%w: a question has 1 to 1000 characters", core.ErrInvalid)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	p, _, err := s.aiOf(a.user)
	if err != nil {
		return err
	}
	if p == nil {
		return &keyError{http.StatusBadRequest, "ai.off", ""}
	}
	sem := s.Embed.Search(r.Context(), v, q, 60, nil)
	res := map[string]any{"state": sem.State, "html": "", "sources": []askSource{}, "skipped": 0}
	if sem.State != embed.StateOK {
		return reply(w, res)
	}
	var passages []ai.Passage
	var notes []askSource
	skipped, same := 0, 0
	seen := map[string]bool{} // passages taken, whatever their case and spacing
	for _, h := range sem.Hits {
		st, err := v.State(h.Space)
		if err != nil {
			continue
		}
		it := st.Item(h.ID)
		if it == nil || it.Kind != core.KindNote || it.State == core.StTrashed || it.State == core.StArchived || it.Confidential {
			continue // what was put away is not asked: it is history, not how things stand
		}
		if _, err := s.aiFor(a.user, st.Space); err != nil || !mayAI(st, it, p) {
			skipped++ // this space's text, or this note's, stays where it is
			continue
		}
		text := passage(it.Body, q)
		if text == "" {
			text = it.Title // a note that is only a title
		}
		// The same text in a second note (a copy, the same file synced
		// twice) tells the model nothing new and would take the place of
		// another note: the closest one stands for both.
		if k := strings.ToLower(strings.Join(strings.Fields(text), " ")); seen[k] {
			same++
			continue
		} else {
			seen[k] = true
		}
		// The model is told when each note was written, and so is the reader.
		written := it.Created.Format(time.DateOnly)
		passages = append(passages, ai.Passage{Title: it.Title, Text: text, Written: written})
		notes = append(notes, askSource{ID: it.ID, Title: it.Title, State: it.State, SpaceName: st.Space.Name, Written: written})
		if len(passages) == askNotes {
			break
		}
	}
	res["skipped"], res["same"] = skipped, same
	if len(passages) == 0 {
		return reply(w, res) // nothing found: the model is not asked
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	text, cited, err := ai.Answer(ctx, p, q, passages)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	if text == "" {
		return reply(w, res)
	}
	sources := []askSource{}
	for _, n := range cited {
		src := notes[n-1]
		src.N = n
		sources = append(sources, src)
	}
	res["html"], res["sources"] = renderMarkdown(text, s.tokensFor(v, nil, s.lang(r, a.user))), sources
	return reply(w, res)
}
