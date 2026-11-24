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

  watch-gerrit -gerrit url [-gerrit-auth file] [-server url] [-token-file file] [-dry-run]
        Look once at the changes your waiting actions name ("waiting for gerrit:5208")
        and report those that are merged or abandoned: the actions become next.
        Run it from cron every few minutes, on a machine that reaches both.
          -gerrit       the Gerrit server, e.g. https://gerrit.example.org
          -gerrit-auth  a file with "user:http-password" (Gerrit › Settings › HTTP Credentials);
                        without it Gerrit is asked anonymously
          -server       the gtd server (default http://127.0.0.1:8640)
          -token-file   a file with a gtd token of scope "signal" (Settings › Tokens); or $GTD_TOKEN
          -dry-run      say what would be reported, report nothing
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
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
	case "watch-gerrit":
		var w gerritWatch
		fs := flag.NewFlagSet("watch-gerrit", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.StringVar(&w.gerrit, "gerrit", "", "")
		fs.StringVar(&w.authFile, "gerrit-auth", "", "")
		fs.StringVar(&w.server, "server", "http://127.0.0.1:8640", "")
		fs.StringVar(&w.tokenFile, "token-file", "", "")
		fs.BoolVar(&w.dry, "dry-run", false, "")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
			return errors.New("watch-gerrit: -gerrit url [-gerrit-auth file] [-server url] [-token-file file] [-dry-run]")
		}
		w.http = &http.Client{Timeout: 30 * time.Second}
		return w.run(stdout)
	}
	return fmt.Errorf("unknown command %q (gtdtool help)", args[0])
}
