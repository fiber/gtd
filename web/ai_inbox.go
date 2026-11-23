package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/wizard"
)

// The inbox fast lane: one press asks the model about the captures in the
// inbox, and each Clarify panel then opens with its proposals already there
// (marked, never chosen: invariant 2). The proposals wait as user state, by
// capture: they are not ops, not exported, and belong to the capture as it
// was when the model read it.

const (
	inboxProposalsKey = "inbox-proposals"
	inboxBatch        = 30               // captures asked about per press
	inboxWorkers      = 4                // requests to the backend at a time
	inboxTime         = 3 * time.Minute  // for the whole press
	inboxEach         = 40 * time.Second // for one capture, as in the panel
)

// inboxProposal is what the model proposed for one capture. Rev and Space
// say what it was proposed for: the capture's text at that revision, and
// the projects and places of that space.
type inboxProposal struct {
	Rev      uint64            `json:"rev"`
	Space    string            `json:"space"`
	Proposed map[string]string `json:"proposed"` // empty: asked, nothing usable came back
}

// inboxMu serializes changes to the stored proposals: several answers come
// back at once. inboxReading says whose inbox is being read right now (by
// server and user): one press at a time, and the inbox page can say so on
// every device.
var (
	inboxMu      sync.Mutex
	inboxReading = map[string]bool{}
)

func (s *Server) readingKey(user string) string { return fmt.Sprintf("%p/%s", s, user) }

// reading says whether a press is at work on the user's inbox.
func (s *Server) reading(user string) bool {
	inboxMu.Lock()
	defer inboxMu.Unlock()
	return inboxReading[s.readingKey(user)]
}

// clarifySpace is the space a capture's panel opens with: the one picked at
// capture, if it is still one of the user's, else their own.
func (s *Server) clarifySpace(v *store.View, user, capture string) string {
	if hint := s.spaceHint(user, capture); hint != "" && hint != user {
		if _, err := v.State(hint); err == nil {
			return hint
		}
	}
	return user
}

// inboxProposals returns the stored proposals that still hold for the
// captures in the inbox, and forgets the others: those of captures that
// were clarified or trashed, and those made for another revision.
func (s *Server) inboxProposals(user string, caps []*core.Item) map[string]inboxProposal {
	inboxMu.Lock()
	defer inboxMu.Unlock()
	stored := map[string]inboxProposal{}
	s.st.GetUserState(user, inboxProposalsKey, &stored)
	keep := map[string]inboxProposal{}
	for _, c := range caps {
		if p, ok := stored[c.ID]; ok && p.Rev == c.Rev {
			keep[c.ID] = p
		}
	}
	if len(keep) != len(stored) {
		if len(keep) == 0 {
			s.st.DeleteUserState(user, inboxProposalsKey)
		} else {
			s.st.PutUserState(user, inboxProposalsKey, keep)
		}
	}
	return keep
}

// putInboxProposal stores what the model proposed for one capture.
func (s *Server) putInboxProposal(user, capture string, p inboxProposal) error {
	inboxMu.Lock()
	defer inboxMu.Unlock()
	stored := map[string]inboxProposal{}
	s.st.GetUserState(user, inboxProposalsKey, &stored)
	stored[capture] = p
	return s.st.PutUserState(user, inboxProposalsKey, stored)
}

// storedProposal returns what waits for a capture whose panel opens on
// space, or nil: nothing was proposed, or for another revision or space.
func (s *Server) storedProposal(user string, it *core.Item, space string) map[string]string {
	inboxMu.Lock()
	stored := map[string]inboxProposal{}
	s.st.GetUserState(user, inboxProposalsKey, &stored)
	inboxMu.Unlock()
	p, ok := stored[it.ID]
	if !ok || p.Rev != it.Rev || p.Space != space || len(p.Proposed) == 0 {
		return nil
	}
	return p.Proposed
}

// inboxReady says, for the inbox page, which captures have proposals
// waiting and how many have not been asked about yet.
func (s *Server) inboxReady(v *store.View, user string, caps []*core.Item) (ready []string, unasked int) {
	have := s.inboxProposals(user, caps)
	ready = []string{}
	for _, c := range caps {
		p, ok := have[c.ID]
		switch {
		case !ok || p.Space != s.clarifySpace(v, user, c.ID):
			unasked++
		case len(p.Proposed) > 0:
			ready = append(ready, c.ID)
		}
	}
	return ready, unasked
}

// suggestInbox asks the user's backend about the captures in their inbox
// that have no proposal yet, oldest first as Clarify walks them, at most
// inboxBatch per press. Each answer is stored as it arrives, so what was
// read is kept when the press is cut short. Captures whose spaces do not
// allow the backend are left out and counted. Nothing is clarified here.
//
//	POST /inbox/suggest → {done, skipped, failed, left}
func (s *Server) suggestInbox(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	if p, _, err := s.aiOf(a.user); err != nil {
		return err
	} else if p == nil {
		return &keyError{http.StatusBadRequest, "ai.off", ""}
	}
	// One press at a time: a second one would ask about the same captures.
	inboxMu.Lock()
	key := s.readingKey(a.user)
	if inboxReading[key] {
		inboxMu.Unlock()
		return &keyError{http.StatusConflict, "ai.inbox_running", ""}
	}
	inboxReading[key] = true
	inboxMu.Unlock()
	defer func() {
		inboxMu.Lock()
		delete(inboxReading, key)
		inboxMu.Unlock()
	}()
	caps, err := s.inboxQueue(v, a.user)
	if err != nil {
		return err
	}
	have := s.inboxProposals(a.user, caps)
	today := s.today()
	type job struct {
		it    *core.Item
		space string
		p     ai.Provider
		env   wizard.Env
	}
	var jobs []job
	envs := map[string]wizard.Env{}
	skipped, left := 0, 0
	for _, c := range caps {
		space := s.clarifySpace(v, a.user, c.ID)
		if p, ok := have[c.ID]; ok && p.Space == space {
			continue
		}
		if len(jobs) == inboxBatch {
			left++
			continue
		}
		// The same gate as the panel's own button (clarifyAI): the capture's
		// space and the space whose projects and places are named.
		p, err := s.clarifyAI(v, a.user, space, c.ID)
		if err != nil {
			skipped++
			continue
		}
		env, ok := envs[space]
		if !ok {
			st, err := v.State(space)
			if err != nil {
				return err
			}
			env = wizard.NewEnv(st, a.user, today)
			env.Projects = aiProjects(st, env.Projects, p) // titles of restricted projects stay here
			envs[space] = env
		}
		jobs = append(jobs, job{c, space, p, env})
	}

	ctx, cancel := context.WithTimeout(r.Context(), inboxTime)
	defer cancel()
	var (
		wg           sync.WaitGroup
		mu           sync.Mutex
		done, failed int
		first        error
	)
	sem := make(chan struct{}, inboxWorkers)
	for i, j := range jobs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			mu.Lock()
			left += len(jobs) - i // out of time, or the backend said stop
			mu.Unlock()
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			titles := make([]string, len(j.env.Projects))
			for i, pr := range j.env.Projects {
				titles[i] = pr.Title
			}
			one, stop := context.WithTimeout(ctx, inboxEach)
			defer stop()
			got, err := ai.SuggestClarify(one, j.p, j.it.Original, today, j.env.Contexts, titles)
			if err == nil {
				if i, perr := strconv.Atoi(got["project"]); perr == nil && i < len(j.env.Projects) {
					got["project"] = j.env.Projects[i].ID
				} else {
					delete(got, "project")
				}
				err = s.putInboxProposal(a.user, j.it.ID, inboxProposal{Rev: j.it.Rev, Space: j.space, Proposed: got})
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				done++
			case ctx.Err() != nil:
				left++ // cut short with the rest: it can be asked about again
			default:
				failed++
				if first == nil {
					first = err
				}
				// A key that is not accepted, an unknown model or a used-up
				// quota fails the same way for every capture: stop asking.
				if errors.Is(err, ai.ErrKey) || errors.Is(err, ai.ErrModel) || errors.Is(err, ai.ErrQuota) {
					cancel()
				}
			}
		}()
	}
	wg.Wait()
	if first != nil {
		told := s.aiFailed(a.user, first) // the backend's words go to the log
		if done == 0 {
			return told
		}
	}
	return reply(w, map[string]int{"done": done, "skipped": skipped, "failed": failed, "left": left})
}
