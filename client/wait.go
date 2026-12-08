package client

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Waiter tells an agent when the user has something for it. The user gives
// an agent work by setting an action's "Waiting for" to the agent's name,
// and answers it in threads and decisions. News is:
//
//   - an action that waits for the name and was not handed out yet,
//   - a line of the user's in the thread of such an action,
//   - on a task of the agent's own (Report, Ask): a verdict on a decision, a
//     question back, or a line of the user's,
//   - a question the user put to the agent by name in the thread of any
//     other item: to be answered there with Comment, and no work.
//
// What the agent itself writes is no news, and the same state of an item is
// handed out once. The token must be one for an assistant or agent.
type Waiter struct {
	Client *Client
	Name   string // the agent's name, as the user writes it into Waiting for
	// Seen is a file that remembers what was handed out, so that a restart
	// hands nothing out twice. Empty: remembered in memory only, and after a
	// restart every action that still waits is news once more.
	Seen string
	// Every is how often Wait looks (default 30 seconds, at least 5).
	Every time.Duration
	// Failing, if set, is called once when the server cannot be reached,
	// while Wait keeps trying.
	Failing func(error)

	mu   sync.Mutex
	seen map[string]string // without a file
	held []Item
}

// What a News is about.
const (
	NewWork   = "new"        // an action newly waiting for the agent
	Wrote     = "wrote"      // the user wrote in the thread
	DecidedIt = "decided"    // the user gave a verdict (Key)
	AskedBack = "asked_back" // the user asked back about a decision (Key)
	Changed   = "changed"    // the action itself changed
	Asked     = "asked"      // the user asked the agent by name in the thread of an item that is not its work
)

// News is one item with something the agent has not been handed yet.
type News struct {
	Item Item   // with its text and thread
	Own  bool   // a task of the agent's own, not an action that waits for it
	What string // NewWork, Wrote, DecidedIt, AskedBack or Changed
	Key  string // the decision, for DecidedIt and AskedBack
}

// Last returns the user's line that made the news, or nil.
func (n News) Last() *Comment {
	if i := len(n.Item.Thread) - 1; i >= 0 && !n.Item.Thread[i].Agent {
		return &n.Item.Thread[i]
	}
	return nil
}

// String says in a few words why it is news: `Robin decided "storage"`.
func (n News) String() string {
	by := ""
	if c := n.Last(); c != nil {
		by = c.By
	}
	switch n.What {
	case DecidedIt:
		return fmt.Sprintf("%s decided %q", by, n.Key)
	case AskedBack:
		return fmt.Sprintf("%s asked back about %q", by, n.Key)
	case Wrote:
		return by + " wrote in the thread"
	case Asked:
		return by + " asks you in the thread"
	}
	return n.What
}

// sameName says whether two spellings name the same agent, as the server
// sees it: case, spaces, hyphens, underscores and dots do not matter.
func sameName(a, b string) bool {
	key := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == ' ' || r == '-' || r == '_' || r == '.' {
				return -1
			}
			return unicode.ToLower(r)
		}, s)
	}
	return a != "" && b != "" && key(a) == key(b)
}

// Held returns everything the agent has, as the last Look read it, with
// text and threads: the actions that wait for it and its own tasks, news or
// not. A caller that watches something else for those items (a code review
// they name) reads them here instead of asking again.
func (w *Waiter) Held() []Item {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Item(nil), w.held...)
}

// Look looks once and returns what is news, marking it as handed out.
func (w *Waiter) Look(ctx context.Context) ([]News, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	waiting, err := w.Client.WaitingFor(ctx, w.Name)
	if err != nil {
		return nil, err
	}
	work, err := w.Client.AgentWork(ctx)
	if err != nil {
		return nil, err
	}
	type entry struct {
		id    string
		own   bool
		asked string // a question on an item that is not the agent's work: when it was put
	}
	// A task of the agent's own stays its own when the user files it as
	// waiting for the agent: that is where it belongs on their lists, and no
	// new work.
	own := map[string]bool{}
	for _, t := range work {
		own[t.ID] = sameName(t.Agent, w.Name)
	}
	var all []entry
	listed := map[string]bool{}
	for _, it := range waiting {
		all, listed[it.ID] = append(all, entry{id: it.ID, own: own[it.ID]}), true
	}
	for _, t := range work {
		if own[t.ID] && !listed[t.ID] {
			all, listed[t.ID] = append(all, entry{id: t.ID, own: true}), true
		}
	}
	// What the user asks the agent by name elsewhere. On its own work such
	// a line is news already. A server that does not know the tool yet has
	// no questions.
	asked, err := w.Client.Questions(ctx, w.Name)
	if Refused(err) {
		return nil, err
	}
	for _, it := range asked {
		if n := len(it.Asked); n > 0 && !listed[it.ID] {
			all, listed[it.ID] = append(all, entry{id: it.ID, asked: it.Asked[n-1].At.UTC().Format(time.RFC3339Nano)}), true
		}
	}
	seen := w.seen
	if w.Seen != "" {
		seen = map[string]string{}
		if data, err := os.ReadFile(w.Seen); err == nil {
			json.Unmarshal(data, &seen)
		}
	}
	now := map[string]string{}
	var news []News
	var held []Item
	defer func() { w.held = held }()
	for _, e := range all {
		it, err := w.Client.GetItem(ctx, e.id)
		if err != nil {
			return nil, err
		}
		if e.asked != "" {
			// Not the agent's to hold: handed out once per question.
			if now[it.ID] = "asked " + e.asked; seen[it.ID] != now[it.ID] {
				news = append(news, News{Item: *it, What: Asked})
			}
			continue
		}
		held = append(held, *it)
		said := it.Earlier + len(it.Thread)
		mark := fmt.Sprintf("rev %d, %d in the thread", it.Rev, said)
		if e.own {
			// The user files and changes the task as they like: only what
			// is said in it is news.
			mark = fmt.Sprintf("%d in the thread", said)
		}
		now[it.ID] = mark
		n := News{Item: *it, Own: e.own}
		var last *Comment
		if i := len(it.Thread) - 1; i >= 0 {
			last = &it.Thread[i]
		}
		switch {
		case seen[it.ID] == mark:
			continue
		case seen[it.ID] == "" && !e.own:
			n.What = NewWork
		case last != nil && last.Agent:
			continue // the agent's own comment or report
		case last != nil && last.Key != "" && last.Status == Decided:
			n.What, n.Key = DecidedIt, last.Key
		case last != nil && last.Key != "":
			n.What, n.Key = AskedBack, last.Key
		case last != nil:
			n.What = Wrote
		case e.own:
			continue // a task of its own without a word of anyone's
		default:
			n.What = Changed
		}
		news = append(news, n)
	}
	// What no longer waits is forgotten: handed over again, it is new again.
	if w.Seen == "" {
		w.seen = now
		return news, nil
	}
	data, _ := json.Marshal(now)
	if err := os.MkdirAll(filepath.Dir(w.Seen), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(w.Seen, data, 0o600); err != nil {
		return nil, err
	}
	return news, nil
}

// Wait returns when there is news. While the server cannot be reached it
// keeps trying (Failing is told once); it gives up when ctx ends or the
// token is refused (Refused).
func (w *Waiter) Wait(ctx context.Context) ([]News, error) {
	every := w.Every
	if every == 0 {
		every = 30 * time.Second
	}
	every = max(every, 5*time.Second)
	failing := false
	for {
		news, err := w.Look(ctx)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case Refused(err):
			return nil, err
		case err != nil:
			if !failing && w.Failing != nil {
				w.Failing(err)
			}
			failing = true
		case len(news) > 0:
			return news, nil
		default:
			failing = false
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(every):
		}
	}
}
