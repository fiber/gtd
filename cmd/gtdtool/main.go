// gtdtool holds the small helpers that run beside gtd, on machines that
// have neither its data nor an SSH key for it: each talks to a gtd server
// with an API token, and to whatever else it is for with that machine's own
// access. gtd itself asks nobody outside.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const usage = `usage: gtdtool <command>

  watch-gerrit -gerrit [user@]host [-port 29418] [-key file] [-server url] [-token-file file] [-dry-run]
        Look once at the changes your waiting actions name ("waiting for gerrit:5208")
        and report those that are merged or abandoned: the actions become next.
        Run it from cron every few minutes, on a machine that reaches both.
          -gerrit       the Gerrit SSH server, e.g. robin@gerrit.example.org. It is asked with
                        this machine's ssh ("gerrit query"): your key, agent and ~/.ssh/config
                        apply, and it must work without a prompt
          -port         its SSH port (default 29418). 0: leave it to ~/.ssh/config, for a
                        Host entry there that names the port
          -key          a private key file to use for Gerrit, and no other key: one made for
                        this job, without a passphrase, registered in Gerrit
          -server       the gtd server (default http://127.0.0.1:8640)
          -token-file   a file with a gtd token of scope "signal" (Settings › Tokens); or $GTD_TOKEN
          -dry-run      say what would be reported, report nothing
          -pending      a Gerrit search, e.g. "status:open label:Code-Review=+1,user=reviewbot".
                        However many changes it finds, gtd shows one flag with their number
                        above your next actions, and none when there are none
          -pending-key  the flag's name (default <source>:review)
          -source       the name this Gerrit goes by in gtd (default gerrit): actions wait for
                        "<source>:<change number>". For a second Gerrit run a second watcher
                        with its own name, e.g. -source gerrit-home, and wait for gerrit-home:77
          -pending-text what the number counts (default "changes to review and merge")
          -pending-url  a page to open from the flag (default: these changes in Gerrit)

  gtdtool docs sync -source name [options] <directory>
        Make the Markdown files of a directory notes in gtd that follow their files:
        run it again after they change and the notes change with them. For documents
        that live in a repository, such as what an agent writes under docs/.
        In a git work tree only what git tracks or would track is read.
          -source       a name for this set of documents, e.g. the repository's name
          -area         the area new notes are filed in (its id), or
          -project      the project (its id); without either they arrive unsorted
          -restrict     mark them: local (local AI only), no_ai or private
                        cloud: take the mark off the source and its notes again
          -server       the gtd server (default http://127.0.0.1:8640)
          -token-file   a file with a gtd token for documents (Settings › Tokens); or $GTD_TOKEN
          -dry-run      say what would happen, write nothing

  gtdtool agent -url server -code-file file [options] [-- command...]
        Work on the actions handed over to a link of yours (Settings › Linked servers:
        a link without an address; its code goes into the file). For each action the
        command runs with the action's text and thread as its input, and what it prints
        comes back into the action's thread. The default command is Claude Code without
        a terminal (claude -p), with web search and file tools and no shell.
          -url          the gtd server, e.g. https://example.org/gtd/
          -code-file    a file with the link's code (chmod 600); or $GTD_AGENT_CODE
          -state        where its key and its tasks' directories are kept (default ~/.gtd-agent)
          -timeout      how long one task may run (default 30m)
          -every        how often it looks besides being told (default 1m)
          -once         one round, then leave: for a timer

  gtdtool wait -on name [options]
        Wait until you have something in gtd for an agent you call by a name: an action
        whose "Waiting for" is that name, new or with a new line of yours in its thread.
        Then print it and leave. An interactive Claude Code session that runs this in
        the background is woken by it; the same state of an action wakes nobody twice.
          -on           the agent's name, as you write it into "Waiting for"
          -server       the gtd server (default http://127.0.0.1:8640)
          -token-file   a file with the agent's assistant token (Settings › Tokens); or $GTD_TOKEN
          -every        how often it looks (default 30s)
          -once         look once: exit status 0 with news, 3 with none. For a cron line
                        that starts an agent only when there is work
          -seen         the file that remembers what was handed out
                        (default ~/.gtd-wait/<name>.json)
          -gerrit       also watch the code review of the agent's work: [user@]host of the
                        Gerrit SSH server. A change the agent names in a task's thread as
                        gerrit:5344 is looked at too; a reviewer's new message, a merge or
                        an abandon is news. Asked with this machine's ssh, as watch-gerrit
                        does; nothing Gerrit says is sent to gtd
          -gerrit-port  its port (default 29418; 0 leaves it to ~/.ssh/config)
          -gerrit-key   a private key file for Gerrit, and then only that one
          -gerrit-source  the name this Gerrit goes by in threads (default gerrit)

  gtdtool tools [-server url] [-token-file file]
        List what the token may do in gtd: the same tools an assistant gets.

  gtdtool call [-server url] [-token-file file] tool [key=value ...]
        Do one of them from a script, and print its answer (JSON). For example:
          gtdtool call capture text="Renew the certificate"
          gtdtool call search query=weathermap limit=5
          some-command | gtdtool call add_note title="Nightly report" text=-
        A value is sent as it is: text stays text, quotes and all, and only where the
        tool wants a number, a yes/no or a list (a,b,c) is it read as one. "-" is
        standard input and "@file" a file's contents, for text you would otherwise
        have to quote for the shell. What a script can do is what
        its token allows: a capture-only token captures, an assistant's token also
        reads, comments, reports and adds notes. Nothing completes or deletes.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); errors.Is(err, errNothing) {
		os.Exit(3) // wait -once: nothing new, said by the status alone
	} else if err != nil {
		fmt.Fprintln(os.Stderr, "gtdtool:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, usage)
		return nil
	}
	switch args[0] {
	case "docs":
		return docs(args[1:], stdout, os.Stderr)
	case "agent":
		return cmdAgent(args[1:], stdout, os.Stderr)
	case "wait":
		return cmdWait(args[1:], stdout, os.Stderr)
	case "tools":
		return cmdTools(args[1:], stdout)
	case "call":
		return cmdCall(args[1:], os.Stdin, stdout)
	case "watch-gerrit":
		var w gerritWatch
		fs := flag.NewFlagSet("watch-gerrit", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.StringVar(&w.gerrit, "gerrit", "", "")
		fs.IntVar(&w.port, "port", 29418, "")
		fs.StringVar(&w.key, "key", "", "")
		fs.StringVar(&w.server, "server", "http://127.0.0.1:8640", "")
		fs.StringVar(&w.tokenFile, "token-file", "", "")
		fs.BoolVar(&w.dry, "dry-run", false, "")
		fs.StringVar(&w.pending, "pending", "", "")
		fs.StringVar(&w.pendingKey, "pending-key", "", "")
		fs.StringVar(&w.source, "source", "gerrit", "")
		fs.StringVar(&w.pendingText, "pending-text", "changes to review and merge", "")
		fs.StringVar(&w.pendingURL, "pending-url", "", "")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
			return errors.New("watch-gerrit: -gerrit [user@]host [-port 29418] [-key file] [-server url] [-token-file file] [-dry-run]")
		}
		w.http = &http.Client{Timeout: 30 * time.Second}
		return w.run(stdout)
	}
	return fmt.Errorf("unknown command %q (gtdtool help)", args[0])
}
