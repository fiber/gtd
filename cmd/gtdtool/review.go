package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/fiber/gtd/client"
)

// The code review of an agent's work, as part of "gtdtool wait -gerrit".
//
// An agent that puts a change up for review says so in the task's thread:
// a line that names it as "gerrit:5344" (the source, a colon, the change's
// number). From then on wait looks at that change in Gerrit too, and returns
// when a reviewer (a person or a review bot) said something new on it, and
// when it is merged or abandoned. The action stays waiting for the agent
// the whole time: the agent goes to and fro with the reviewers, and reports
// to the user when the changes are in or it needs a decision.
//
// Gerrit is asked as watch-gerrit asks it, by the machine's own ssh. What
// Gerrit answers stays on this machine: it is printed for the agent, and
// nothing of it is sent to gtd by this command.

// reviewState is what was handed out about one change of one task.
type reviewState struct {
	Status string `json:"status"` // NEW, MERGED, ABANDONED
	Last   int64  `json:"last"`   // the time of the latest message handed out
}

// reviewNews is one change of one task with something new on it.
type reviewNews struct {
	item   client.Item
	key    string // "gerrit:5344"
	change gerritChange
	said   []string // the reviewers' new messages: "name: first line"
	over   string   // "merged" or "abandoned", when it just became that
}

// namedChanges returns the change numbers a task names for source, in its
// text or thread, in the order they first appear.
func namedChanges(it client.Item, source string) []string {
	named := regexp.MustCompile(`(^|[^A-Za-z0-9-])` + regexp.QuoteMeta(source) + `:([0-9]{1,12})\b`)
	var out []string
	texts := []string{it.WaitingOn, it.Text}
	for _, c := range it.Thread {
		texts = append(texts, c.Text)
	}
	for _, t := range texts {
		for _, m := range named.FindAllStringSubmatch(t, -1) {
			if !slices.Contains(out, m[2]) {
				out = append(out, m[2])
			}
		}
	}
	return out
}

// reviews looks once at the changes the held tasks name and returns what is
// new on them, marking it as handed out in the file seen.
func (w *gerritWatch) reviews(held []client.Item, seen string) ([]reviewNews, error) {
	if w.source == "" {
		w.source = "gerrit"
	}
	if !sshTarget.MatchString(w.gerrit) || w.port < 0 || w.port > 65535 || !sourceName.MatchString(w.source) {
		return nil, fmt.Errorf("wait: -gerrit %q -gerrit-port %d -gerrit-source %q: want the Gerrit SSH server as [user@]host, its port, and a short lower-case name", w.gerrit, w.port, w.source)
	}
	type task struct {
		item    client.Item
		changes []string
	}
	var tasks []task
	var numbers []string
	for _, it := range held {
		if n := namedChanges(it, w.source); len(n) > 0 {
			tasks = append(tasks, task{it, n})
			for _, x := range n {
				if !slices.Contains(numbers, x) {
					numbers = append(numbers, x)
				}
			}
		}
	}
	was := map[string]reviewState{}
	if data, err := os.ReadFile(seen); err == nil {
		json.Unmarshal(data, &was)
	}
	if len(numbers) == 0 {
		if len(was) > 0 {
			os.WriteFile(seen, []byte("{}"), 0o600)
		}
		return nil, nil
	}
	w.more = "--current-patch-set --comments "
	changes := map[string]gerritChange{}
	for len(numbers) > 0 {
		n := min(len(numbers), queryBatch)
		if err := w.query(numbers[:n], changes); err != nil {
			return nil, err
		}
		numbers = numbers[n:]
	}
	me, _, _ := strings.Cut(w.gerrit, "@")
	if !strings.Contains(w.gerrit, "@") {
		me = ""
	}
	now := map[string]reviewState{}
	var news []reviewNews
	for _, t := range tasks {
		for _, number := range t.changes {
			c, ok := changes[number]
			id := t.item.ID + "/" + number
			if !ok {
				if s, known := was[id]; known {
					now[id] = s // not shown this time: kept as it was
				}
				continue
			}
			old := was[id]
			n := reviewNews{item: t.item, key: w.source + ":" + number, change: c}
			st := reviewState{Status: c.Status, Last: old.Last}
			for _, m := range c.Messages {
				st.Last = max(st.Last, m.At)
				// The agent's own words and the note of an upload are no news.
				if m.At <= old.Last || me != "" && m.By.Username == me || strings.HasPrefix(m.Text, "Uploaded patch set") {
					continue
				}
				by := m.By.Name
				if by == "" {
					by = m.By.Username
				}
				n.said = append(n.said, by+": "+oneLine(m.Text, 300))
			}
			if over := map[string]string{"MERGED": "merged", "ABANDONED": "abandoned"}[c.Status]; over != "" && old.Status != c.Status {
				n.over = over
			}
			now[id] = st
			if len(n.said) > 0 || n.over != "" {
				news = append(news, n)
			}
		}
	}
	data, _ := json.Marshal(now)
	if err := os.WriteFile(seen, data, 0o600); err != nil {
		return nil, err
	}
	sort.SliceStable(news, func(i, j int) bool { return news[i].item.ID < news[j].item.ID })
	return news, nil
}

// oneLine is a text on one line, cut to most characters.
func oneLine(s string, most int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return string(r)
}

// printReviews says what is new on the changes, for the agent.
func printReviews(stdout io.Writer, news []reviewNews) {
	fmt.Fprintf(stdout, "%d of your changes in review have news:\n", len(news))
	for _, n := range news {
		patch := ""
		if p := n.change.Patch.Number.String(); p != "" {
			patch = ", patch set " + p
		}
		state := strings.ToLower(n.change.Status)
		if n.over != "" {
			state = "now " + n.over
		}
		fmt.Fprintf(stdout, "\n- %s of %q  (id %s%s, %s)\n", n.key, n.item.Title, n.item.ID, patch, state)
		for _, s := range n.said {
			fmt.Fprintf(stdout, "  %s\n", s)
		}
	}
	fmt.Fprintln(stdout, "\nRead the whole review in Gerrit before you act. Say in the task's thread what you do about each finding: fixed in this change, moved to a change of its own (name it as source:number), or left, and why.")
	fmt.Fprintln(stdout, "When every change a task names is merged or abandoned and nothing is left, report the task done; if you need a decision, ask.")
}
