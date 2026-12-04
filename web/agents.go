package web

import (
	"net/http"
	"slices"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// Agents: the work programs do for a user, in one list ordered by what it
// asks of the user (core/agent.go). Two kinds of work show up here:
//
//   - a session that reports through MCP (mcp.go): its first report made a
//     capture, later ones are comments on it, wherever it is filed now;
//   - an action handed over to a link that an agent's runner collects from
//     (`gtdtool agent`, handover.go): the runner's answers arrive as comments
//     over the link.
//
// Either way the item is the user's own, to give a context, a date or a
// project like any other. This list only reads the threads.

// agentRun is one row of the list.
type agentRun struct {
	Brief
	Agent  string    `json:"agent"`
	Status string    `json:"status"`
	Line   string    `json:"line,omitempty"`   // the first line of the latest report
	At     time.Time `json:"at,omitzero"`      // when the agent last reported
	Since  time.Time `json:"since"`            // since when it is in this status
	Handed bool      `json:"handed,omitempty"` // handed over to an agent's link
	Open   int       `json:"open_decisions,omitempty"`
	// Needs is how many tasks the agent put into the inbox for this work,
	// NeedsOpen how many of them are still to be done.
	// Given: the user set it to wait for the agent; the agent did not start it.
	Given     bool `json:"given,omitempty"`
	Needs     int  `json:"needs,omitempty"`
	NeedsOpen int  `json:"needs_open,omitempty"`
}

// markAgentLink notes that a link is collected by an agent's runner.
func (s *Server) markAgentLink(user, link string) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	links := s.userLinks(user)
	at := slices.IndexFunc(links, func(l Link) bool { return l.Name == link })
	if at < 0 || links[at].Agent {
		return
	}
	links[at].Agent = true
	s.st.PutUserState(user, "links", links)
}

// agentRuns collects the user's agent work across their spaces, ordered.
func (s *Server) agentRuns(v *store.View, user string) ([]agentRun, error) {
	agentLinks := map[string]bool{}
	for _, l := range s.userLinks(user) {
		agentLinks[l.Name] = l.Agent
	}
	handed := s.handed(user)
	today := s.today()
	var runs []core.AgentRun
	states := map[string]*core.State{}
	isHanded := map[string]bool{}
	needs := map[string][2]int{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return nil, err
		}
		items, err := v.Items(sp.ID, func(it *core.Item) bool {
			return agentLinks[handed[it.ID]] || core.AgentOf(it.Source) != "" && it.Source.By == user
		})
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			thread, err := v.Comments(sp.ID, it.ID)
			if err != nil {
				return nil, err
			}
			link := ""
			if agentLinks[handed[it.ID]] {
				link = handed[it.ID]
			}
			if run, ok := core.AgentState(it, thread, link); ok {
				// Blocked: it waits for tasks it put into the inbox, and
				// asks nothing else of the user on the task itself.
				all, open := needsOf(v, it.ID)
				if needs[it.ID] = [2]int{len(all), open}; open > 0 && run.Status == core.AgentWorking {
					run.Status = core.AgentBlocked
				}
				runs = append(runs, run)
				states[it.ID], isHanded[it.ID] = st, link != ""
			}
		}
	}
	// What the user set to wait for one of their agents, and the agent never
	// reported on as its own work: given to it, with or without a word since.
	names, given := []string{}, map[string]bool{}
	for _, a := range s.assistants(v, user) {
		names = append(names, a.Name)
	}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil || len(names) == 0 {
			continue
		}
		for _, it := range core.WaitingFor(st, user) {
			at := slices.IndexFunc(names, func(n string) bool { return core.SameAgent(it.WaitingOn, n) })
			if _, known := states[it.ID]; known || at < 0 {
				continue
			}
			thread, err := v.Comments(sp.ID, it.ID)
			if err != nil {
				return nil, err
			}
			runs = append(runs, core.AgentGiven(it, thread, names[at]))
			states[it.ID], given[it.ID] = st, true
		}
	}
	core.SortAgentRuns(runs)
	out := []agentRun{}
	for _, r := range runs {
		out = append(out, agentRun{Brief: brief(states[r.Item.ID], r.Item, today, nil), Agent: r.Agent, Status: r.Status,
			Line: r.Line, At: r.At, Since: r.Since, Handed: isHanded[r.Item.ID], Open: r.Open, Given: given[r.Item.ID],
			Needs: needs[r.Item.ID][0], NeedsOpen: needs[r.Item.ID][1]})
	}
	return out, nil
}

// agents lists the acting user's agent work.
//
//	GET /agents → {runs: [...], waiting: n}   waiting: how many need the user
func (s *Server) agents(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	runs, err := s.agentRuns(v, a.user)
	if err != nil {
		return err
	}
	waiting := 0
	for _, run := range runs {
		if run.Status == core.AgentNeedsYou || run.Status == core.AgentFailed {
			waiting++
		}
	}
	return reply(w, map[string]any{"runs": runs, "waiting": waiting, "assistants": s.assistants(v, a.user)})
}

// assistant is one agent the user has set up: a token for an assistant, or a
// link an agent's runner collects from. The page lists them also when none
// has reported anything, so that "nothing here" can be told from "nobody
// connected".
type assistant struct {
	Name     string    `json:"name"`
	Runner   bool      `json:"runner,omitempty"`     // a link with a runner, not a token
	Area     string    `json:"area_title,omitempty"` // a token limited to an area
	LastUsed time.Time `json:"last_used,omitzero"`
	Waiting  int       `json:"waiting"` // open actions that wait for it by its name
}

// agentNames lists the names the user's assistants go by (the labels of
// their tokens): what "Waiting for" is set to in order to give one an
// action. With an item, an assistant limited to an area is named only if the
// item lies in that area: it would not see it otherwise.
func (s *Server) agentNames(user string, st *core.State, it *core.Item) []string {
	var out []string
	tokens, _ := s.st.Tokens(user)
	for _, t := range tokens {
		if t.Link != "" || t.Label == "" || !slices.Contains(t.Scopes, store.ScopeMCP) || !core.ValidAgentName(t.Label) {
			continue
		}
		if it != nil && t.Area != "" && !core.UnderArea(st, it, t.Area) {
			continue
		}
		if !slices.ContainsFunc(out, func(n string) bool { return core.SameAgent(n, t.Label) }) {
			out = append(out, t.Label)
		}
	}
	slices.Sort(out)
	return out
}

// agentCalled returns the name of the user's agent that a name stands for,
// however it is spelt (core.SameAgent): an assistant's token by its label,
// or a link an agent's runner collects from. "" if it is nobody's agent.
func (s *Server) agentCalled(user, name string) string {
	if name == "" {
		return ""
	}
	for _, n := range s.agentNames(user, nil, nil) {
		if core.SameAgent(n, name) {
			return n
		}
	}
	for _, l := range s.userLinks(user) {
		if l.Agent && core.SameAgent(l.Name, name) {
			return l.Name
		}
	}
	return ""
}

func (s *Server) assistants(v *store.View, user string) []assistant {
	out := []assistant{}
	tokens, _ := s.st.Tokens(user)
	for _, t := range tokens {
		if t.Link != "" || !slices.Contains(t.Scopes, store.ScopeMCP) {
			continue
		}
		a := assistant{Name: t.Label, LastUsed: t.LastUsed}
		if a.Name == "" {
			a.Name = t.ID
		}
		if t.Area != "" {
			if it, err := v.Find(t.Area); err == nil {
				a.Area = it.Title
			}
		}
		out = append(out, a)
	}
	for _, l := range s.userLinks(user) {
		if l.Agent {
			out = append(out, assistant{Name: l.Name, Runner: true})
		}
	}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			continue
		}
		for _, it := range core.WaitingFor(st, user) {
			for i := range out {
				if core.SameAgent(it.WaitingOn, out[i].Name) {
					out[i].Waiting++
				}
			}
		}
	}
	return out
}
