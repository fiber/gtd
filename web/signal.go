package web

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
)

// Signals (core/signal.go): what the user's waiting actions wait for outside
// gtd, and the report that one of them is over. A watcher (`gtdtool
// watch-gerrit`, or any script) uses both with a token of scope "signal",
// which opens nothing else. It learns the names of the signals and how many
// actions wait for each, no titles and no texts.

const signalSaidMax = 200

// signals lists the open signals of the user, by name.
//
//	GET /signals?source=gerrit → {signals: [{key, source, waiting}]}
func (s *Server) signals(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	open := map[string]int{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		for key, n := range core.OpenSignals(st, a.user) {
			open[key] += n
		}
	}
	type signal struct {
		Key     string `json:"key"`
		Source  string `json:"source"`
		Waiting int    `json:"waiting"`
	}
	out := []signal{}
	want := strings.ToLower(r.URL.Query().Get("source"))
	for key, n := range open {
		if src := core.SignalSource(key); want == "" || src == want {
			out = append(out, signal{key, src, n})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return reply(w, map[string]any{"signals": out})
}

// signalOver reports a signal as over: the user's actions that wait for it
// become next, each with a line in its thread: the signal, what the watcher
// says happened ("merged", "abandoned"; "done" if it says nothing) and a
// link to look at, if it gives one. Reporting it again, or one nothing
// waits for, changes nothing.
//
//	POST /signals {key, said?, url?} → {key, moved}
func (s *Server) signalOver(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Key  string `json:"key"`
		Said string `json:"said"`
		URL  string `json:"url"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	key, ok := core.SignalKey(in.Key)
	if !ok {
		return fmt.Errorf("%w: signal %q: want a source, a colon and a name without spaces, like \"gerrit:5208\"", core.ErrInvalid, in.Key)
	}
	said := strings.Join(strings.Fields(in.Said), " ")
	if said == "" {
		said = "done"
	}
	if len([]rune(said)) > signalSaidMax {
		return fmt.Errorf("%w: signal %q: said is longer than %d characters", core.ErrInvalid, key, signalSaidMax)
	}
	line := key + ": " + said
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || len(in.URL) > 500 {
			return fmt.Errorf("%w: signal %q: url %q is not an http(s) address", core.ErrInvalid, key, in.URL)
		}
		line += "\n\n<" + u.String() + ">"
	}
	moved, err := s.st.Signal(a.user, key, line)
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"key": key, "moved": moved})
}

// A flag is a standing fact from outside that a watcher keeps current: "3
// changes wait to be reviewed and merged". It is not an item and changes
// none: it is shown above the user's next actions for as long as its count
// is not zero, like an appointment is shown beside them. One flag per key,
// however many things it counts.
type Flag struct {
	Key   string    `json:"key"` // source:name, like a signal ("gerrit:review")
	Count int       `json:"count"`
	Text  string    `json:"text,omitempty"` // what is counted
	URL   string    `json:"url,omitempty"`  // where to look at it
	At    time.Time `json:"at"`             // when the watcher last said so
}

const maxFlags = 20

// flags are the user's flags that are up, by key.
func (s *Server) flags(user string) []Flag {
	m := map[string]Flag{}
	s.st.GetUserState(user, "flags", &m)
	out := []Flag{}
	for _, f := range m {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// setFlag raises a flag, updates its count, or takes it down with count 0.
// A token of scope "signal" may call it, like the signals above.
//
//	POST /signals/flags {key, count, text?, url?} → {key, count}
func (s *Server) setFlag(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Key   string `json:"key"`
		Count int    `json:"count"`
		Text  string `json:"text"`
		URL   string `json:"url"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	key, ok := core.SignalKey(in.Key)
	text := strings.Join(strings.Fields(in.Text), " ")
	if !ok || in.Count < 0 || in.Count > 1_000_000 || len(text) > signalSaidMax {
		return fmt.Errorf("%w: a flag has a key like \"gerrit:review\", a count of 0 or more and a text of up to %d characters", core.ErrInvalid, signalSaidMax)
	}
	if in.URL != "" {
		if u, err := url.Parse(in.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(in.URL) > 500 {
			return fmt.Errorf("%w: url %q (http or https)", core.ErrInvalid, in.URL)
		}
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	m := map[string]Flag{}
	s.st.GetUserState(a.user, "flags", &m)
	if in.Count == 0 {
		delete(m, key)
	} else {
		if _, known := m[key]; !known && len(m) >= maxFlags {
			return fmt.Errorf("%w: %d flags are up already", core.ErrConflict, maxFlags)
		}
		m[key] = Flag{Key: key, Count: in.Count, Text: text, URL: in.URL, At: s.st.Now()}
	}
	if err := s.st.PutUserState(a.user, "flags", m); err != nil {
		return err
	}
	return reply(w, map[string]any{"key": key, "count": in.Count})
}
