package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fiber/gtd/client"
)

// gtdtool wait: block until the user has something for an agent.
//
// An agent the user calls by a name ("nis-agent") is given work by an action
// that waits for that name. This command asks gtd, with the agent's own
// assistant token, what waits for the name, and returns when there is news:
// an action it has not handed out yet, or one whose thread the user (or
// anyone but an agent) wrote in since. The same goes for the agent's own
// tasks (what it reports and asks under its name): a verdict on a decision,
// a question back or an answer of the user's is news. So is a question the
// user put to the agent by name ("@name") in the thread of any other item:
// that asks for an answer there and is no work. It prints what is new
// and exits; an
// interactive session that started it in the background is woken by that. With
// -once it looks once: exit status 0 with news, 3 with none, for a cron line
// that starts an agent only when there is work.
//
// What it has handed out is remembered in a small file, so that the same
// state of an action wakes nobody twice. The looking itself is client.Waiter.

// errNothing: -once found no news.
var errNothing = errors.New("nothing new waits")

// token reads the gtd token of a command: from the file, or $GTD_TOKEN.
func token(name, file, kind string) (string, error) {
	tok := strings.TrimSpace(os.Getenv("GTD_TOKEN"))
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		tok = strings.TrimSpace(string(data))
	}
	if tok == "" {
		return "", fmt.Errorf("%s: no gtd token: give -token-file or set GTD_TOKEN (Settings › Tokens%s)", name, kind)
	}
	return tok, nil
}

func cmdWait(args []string, stdout, stderr io.Writer) error {
	var (
		server, tokenFile string
		w                 client.Waiter
		once              bool
		g                 gerritWatch
	)
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&w.Name, "on", "", "")
	fs.StringVar(&server, "server", "http://127.0.0.1:8640", "")
	fs.StringVar(&tokenFile, "token-file", "", "")
	fs.StringVar(&w.Seen, "seen", "", "")
	fs.DurationVar(&w.Every, "every", 30*time.Second, "")
	fs.BoolVar(&once, "once", false, "")
	fs.StringVar(&g.gerrit, "gerrit", "", "")
	fs.IntVar(&g.port, "gerrit-port", 29418, "")
	fs.StringVar(&g.key, "gerrit-key", "", "")
	fs.StringVar(&g.source, "gerrit-source", "gerrit", "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || strings.TrimSpace(w.Name) == "" {
		return errors.New("wait: want -on name [-server url] [-token-file file] [-every 30s] [-once] [-seen file] [-gerrit [user@]host [-gerrit-port 29418] [-gerrit-key file] [-gerrit-source gerrit]]")
	}
	tok, err := token("wait", tokenFile, ", the type for an assistant or agent")
	if err != nil {
		return err
	}
	if w.Seen == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("wait: no -seen file given and no home directory: %w", err)
		}
		w.Seen = filepath.Join(home, ".gtd-wait", safeName(strings.ToLower(w.Name))+".json")
	}
	w.Client = client.New(server, tok)
	w.Client.HTTP.Timeout = time.Minute
	// The server may be restarting, the network away: said once, and tried
	// again. Returning would wake a session for nothing.
	w.Failing = func(err error) {
		fmt.Fprintf(stderr, "gtdtool wait: %v (trying again every %s)\n", err, max(w.Every, 5*time.Second))
	}
	// With -gerrit the changes the agent's tasks name are looked at as well
	// (review.go). That Gerrit cannot be reached is said once and holds up
	// nothing: what waits in gtd is still handed out.
	ctx := context.Background()
	every := max(w.Every, 5*time.Second)
	var news []client.News
	var reviewed []reviewNews
	failing, deaf := false, false
	for {
		news, err = w.Look(ctx)
		if client.Refused(err) || err != nil && once {
			return fmt.Errorf("wait: %w", err)
		}
		if err != nil {
			if !failing {
				w.Failing(err)
			}
			failing = true
		} else if failing = false; g.gerrit != "" {
			var rerr error
			if reviewed, rerr = g.reviews(w.Held(), strings.TrimSuffix(w.Seen, ".json")+".reviews.json"); rerr != nil && !deaf {
				fmt.Fprintf(stderr, "gtdtool wait: the reviews could not be read: %v\n", rerr)
			}
			deaf = rerr != nil
		}
		if len(news) > 0 || len(reviewed) > 0 {
			break
		}
		if once {
			return errNothing
		}
		time.Sleep(every)
	}
	if len(reviewed) > 0 {
		printReviews(stdout, reviewed)
		if len(news) == 0 {
			return nil
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintf(stdout, "%d waiting for %s in gtd:\n", len(news), w.Name)
	own, asked := false, false
	for _, n := range news {
		kind := ""
		if n.Own {
			kind, own = "your task: ", true
		}
		if n.What == client.Asked {
			kind, asked = "a question to you, not your work: ", true
		}
		fmt.Fprintf(stdout, "\n- %s%s  (id %s, %s)\n", kind, n.Item.Title, n.Item.ID, n)
		if c := n.Last(); c != nil {
			fmt.Fprintf(stdout, "  last in the thread, by %s: %s\n", c.By, strings.Join(strings.Fields(c.Text), " "))
		}
	}
	fmt.Fprintln(stdout, "\nRead each with the gtd tool get_item before you start.")
	if asked {
		fmt.Fprintln(stdout, "A question is answered with the gtd tool comment on that item, under your agent name. It hands you no work: change nothing there.")
	}
	if own {
		fmt.Fprintln(stdout, "For a task of yours, the next ask or report with its agent and session says where each decision stands.")
	}
	return nil
}
