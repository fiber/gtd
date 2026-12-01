package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// gtdtool wait: block until the user has something for an agent.
//
// An agent the user calls by a name ("nis-agent") is given work by an action
// that waits for that name. This command asks gtd, with the agent's own
// assistant token, what waits for the name, and returns when there is news:
// an action it has not handed out yet, or one whose thread the user (or
// anyone but an agent) wrote in since. The same goes for the agent's own
// tasks (what it reports and asks under its name): a verdict on a decision,
// a question back or an answer of the user's is news. It prints what is new
// and exits; an
// interactive session that started it in the background is woken by that. With
// -once it looks once: exit status 0 with news, 3 with none, for a cron line
// that starts an agent only when there is work.
//
// What it has handed out is remembered in a small file, so that the same
// state of an action wakes nobody twice.

// errNothing: -once found no news.
var errNothing = errors.New("nothing new waits")

type waitItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Rev    uint64 `json:"rev"`
	Text   string `json:"text"`
	Thread []struct {
		By     string    `json:"by"`
		Agent  bool      `json:"agent"`
		Status string    `json:"status"`
		Key    string    `json:"key"`
		At     time.Time `json:"at"`
		Text   string    `json:"text"`
	} `json:"thread"`
	own bool // the agent's own task, not an action that waits for it
}

type waiter struct {
	base, token, on string
	http            *http.Client
	state           string // file: item id → what of it was handed out
}

// call runs one tool of the server's MCP endpoint and decodes its answer.
func (w *waiter) call(tool string, args, out any) error {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	req, err := http.NewRequest("POST", w.base+"/mcp", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+w.token)
	res, err := w.http.Do(req)
	if err != nil {
		return fmt.Errorf("gtd: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode != http.StatusOK {
		return &waitStatus{res.StatusCode, strings.TrimSpace(string(data))}
	}
	var rpc struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
		Error *struct{ Message string } `json:"error"`
	}
	if err := json.Unmarshal(data, &rpc); err != nil {
		return fmt.Errorf("gtd: %s: an answer that is not JSON-RPC: %.200s", tool, data)
	}
	switch {
	case rpc.Error != nil:
		return fmt.Errorf("gtd: %s: %s", tool, rpc.Error.Message)
	case len(rpc.Result.Content) == 0:
		return fmt.Errorf("gtd: %s: an empty answer", tool)
	case rpc.Result.IsError:
		return fmt.Errorf("gtd: %s: %s", tool, rpc.Result.Content[0].Text)
	}
	return json.Unmarshal([]byte(rpc.Result.Content[0].Text), out)
}

// waitStatus is an answer of the server that is not 200: with 401 or 403
// waiting on makes no sense.
type waitStatus struct {
	code int
	text string
}

func (e *waitStatus) Error() string { return fmt.Sprintf("gtd answered %d: %s", e.code, e.text) }

// news returns the actions that wait for the name and have something the
// agent has not been handed yet, with why, and marks them as handed out.
func (w *waiter) news() ([]waitItem, []string, error) {
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := w.call("list_waiting_for", map[string]any{"on": w.on, "limit": 50}, &list); err != nil {
		return nil, nil, err
	}
	seen := map[string]string{}
	if data, err := os.ReadFile(w.state); err == nil {
		json.Unmarshal(data, &seen)
	}
	// The agent's own tasks: what the user decided or wrote there.
	var work struct {
		Work []struct {
			ID    string `json:"id"`
			Agent string `json:"agent"`
		} `json:"work"`
	}
	if err := w.call("list_agent_work", map[string]any{"limit": 50}, &work); err != nil {
		return nil, nil, err
	}
	type entry struct {
		id  string
		own bool
	}
	var all []entry
	listed := map[string]bool{}
	for _, b := range list.Items {
		all, listed[b.ID] = append(all, entry{b.ID, false}), true
	}
	for _, b := range work.Work {
		if strings.EqualFold(b.Agent, w.on) && !listed[b.ID] {
			all, listed[b.ID] = append(all, entry{b.ID, true}), true
		}
	}
	now := map[string]string{}
	var items []waitItem
	var why []string
	for _, b := range all {
		var it waitItem
		if err := w.call("get_item", map[string]string{"id": b.id}, &it); err != nil {
			return nil, nil, err
		}
		it.own = b.own
		mark := fmt.Sprintf("rev %d, %d in the thread", it.Rev, len(it.Thread))
		if it.own {
			// The user files and changes the task as they like: only what is
			// said in it is news.
			mark = fmt.Sprintf("%d in the thread", len(it.Thread))
		}
		now[it.ID] = mark
		switch last := len(it.Thread) - 1; {
		case seen[it.ID] == mark:
		case seen[it.ID] == "" && !it.own:
			items, why = append(items, it), append(why, "new")
		case last >= 0 && it.Thread[last].Agent:
			// The agent's own comment or report: nothing to wake it for.
		case last >= 0 && it.Thread[last].Key != "" && it.Thread[last].Status == "decided":
			items, why = append(items, it), append(why, fmt.Sprintf("%s decided %q", it.Thread[last].By, it.Thread[last].Key))
		case last >= 0 && it.Thread[last].Key != "":
			items, why = append(items, it), append(why, fmt.Sprintf("%s asked back about %q", it.Thread[last].By, it.Thread[last].Key))
		case last >= 0:
			items, why = append(items, it), append(why, it.Thread[last].By+" wrote in the thread")
		case it.own:
			// A task of its own without a word of anyone's: nothing to do.
		default:
			items, why = append(items, it), append(why, "changed")
		}
	}
	// What no longer waits is forgotten: handed over again, it is new again.
	data, _ := json.Marshal(now)
	if err := os.MkdirAll(filepath.Dir(w.state), 0o700); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(w.state, data, 0o600); err != nil {
		return nil, nil, err
	}
	return items, why, nil
}

func cmdWait(args []string, stdout, stderr io.Writer) error {
	var (
		server, tokenFile, state string
		w                        waiter
		every                    time.Duration
		once                     bool
	)
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&w.on, "on", "", "")
	fs.StringVar(&server, "server", "http://127.0.0.1:8640", "")
	fs.StringVar(&tokenFile, "token-file", "", "")
	fs.StringVar(&state, "seen", "", "")
	fs.DurationVar(&every, "every", 30*time.Second, "")
	fs.BoolVar(&once, "once", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || strings.TrimSpace(w.on) == "" {
		return errors.New("wait: want -on name [-server url] [-token-file file] [-every 30s] [-once] [-seen file]")
	}
	w.token = strings.TrimSpace(os.Getenv("GTD_TOKEN"))
	if tokenFile != "" {
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			return fmt.Errorf("wait: %w", err)
		}
		w.token = strings.TrimSpace(string(data))
	}
	if w.token == "" {
		return errors.New("wait: no gtd token: give -token-file or set GTD_TOKEN (Settings › Tokens, the type for an assistant or agent)")
	}
	if every < 5*time.Second {
		every = 5 * time.Second
	}
	if w.state = state; w.state == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("wait: no -seen file given and no home directory: %w", err)
		}
		w.state = filepath.Join(home, ".gtd-wait", safeName(strings.ToLower(w.on))+".json")
	}
	w.base, w.http = strings.TrimRight(server, "/")+"/gtd", &http.Client{Timeout: time.Minute}
	failing := false
	for {
		items, why, err := w.news()
		var refused *waitStatus
		switch {
		case errors.As(err, &refused) && (refused.code == http.StatusUnauthorized || refused.code == http.StatusForbidden):
			return fmt.Errorf("wait: %w", err) // the token: waiting on would not help
		case err != nil && once:
			return fmt.Errorf("wait: %w", err)
		case err != nil:
			// The server may be restarting, the network away: said once, and
			// tried again. Returning would wake a session for nothing.
			if !failing {
				fmt.Fprintf(stderr, "gtdtool wait: %v (trying again every %s)\n", err, every)
			}
			failing = true
		case len(items) > 0:
			fmt.Fprintf(stdout, "%d waiting for %s in gtd:\n", len(items), w.on)
			own := false
			for i, it := range items {
				kind := ""
				if it.own {
					kind, own = "your task: ", true
				}
				fmt.Fprintf(stdout, "\n- %s%s  (id %s, %s)\n", kind, it.Title, it.ID, why[i])
				if n := len(it.Thread); n > 0 && !it.Thread[n-1].Agent {
					fmt.Fprintf(stdout, "  last in the thread, by %s: %s\n", it.Thread[n-1].By, strings.Join(strings.Fields(it.Thread[n-1].Text), " "))
				}
			}
			fmt.Fprintln(stdout, "\nRead each with the gtd tool get_item before you start.")
			if own {
				fmt.Fprintln(stdout, "For a task of yours, the next ask or report with its agent and session says where each decision stands.")
			}
			return nil
		case once:
			return errNothing
		default:
			failing = false
		}
		time.Sleep(every)
	}
}
