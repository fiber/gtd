package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/importer"
)

// gtd docs: documents that live elsewhere (IMPORT.md §8). A source is a
// directory of Markdown files, typically in a git work tree. `docs sync`
// reads it here, where the files are, and tells the server what is new,
// changed, renamed and gone; the notes then follow their files. gtd clones
// nothing and holds no credentials of a repository.
//
// It reaches the server like every other command (the daemon's socket and an
// SSH key), or from another machine with an API token of scope "docs"
// (-server, -token-file or GTD_TOKEN).

// docsClient connects for `gtd docs`: with a token if a server or a token
// file is named, else to the local daemon.
func docsClient(g globals, server, tokenFile string) (*client, error) {
	if server == "" && tokenFile == "" {
		if g.data == "" {
			return nil, errors.New("gtd docs: no data directory (set -data or GTD_DATA), and no server: give -server and -token-file to sync from another machine")
		}
		return connect(g, false)
	}
	if server == "" {
		server = "http://127.0.0.1:8640"
	}
	token := strings.TrimSpace(os.Getenv("GTD_TOKEN"))
	if tokenFile != "" {
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			return nil, fmt.Errorf("gtd docs: %w", err)
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" {
		return nil, errors.New("gtd docs: no token: give -token-file or set GTD_TOKEN (create one with `gtd token add -docs`)")
	}
	return &client{base: strings.TrimRight(server, "/") + "/gtd", token: token, close: func() {}, http: &http.Client{Timeout: 5 * time.Minute}}, nil
}

func cmdDocs(g globals, sub string, args []string, stdout, stderr io.Writer) error {
	switch sub {
	case "sync":
		return docsSync(g, args, stdout, stderr)
	case "list":
		server, tokenFile := "", ""
		args, err := flags("docs list", args, func(fs *flag.FlagSet) {
			fs.StringVar(&server, "server", "", "")
			fs.StringVar(&tokenFile, "token-file", "", "")
		})
		if err != nil {
			return err
		}
		if err := want("docs list", args, 0, "[-server url] [-token-file file]"); err != nil {
			return err
		}
		c, err := docsClient(g, server, tokenFile)
		if err != nil {
			return err
		}
		defer c.close()
		var list struct {
			Sources []struct {
				Name, Space, Root, Remote, Commit, Synced, Restrict string
				Notes, Gone                                         int
			} `json:"sources"`
		}
		if err := c.do("GET", "/api/v1/docs", nil, &list); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		for _, s := range list.Sources {
			synced, from := "never synced", s.Root
			if t, err := time.Parse(time.RFC3339, s.Synced); err == nil {
				synced = "synced " + t.Local().Format("2006-01-02 15:04")
			}
			if s.Remote != "" {
				from += "  " + s.Remote
			}
			if len(s.Commit) >= 8 {
				from += " @" + s.Commit[:8]
			}
			gone := ""
			if s.Gone > 0 {
				gone = fmt.Sprintf(" (+%d gone)", s.Gone)
			}
			fmt.Fprintf(tw, "%s\tspace %s\t%d notes%s\t%s\t%s\n", s.Name, s.Space, s.Notes, gone, synced, strings.TrimSpace(from))
		}
		return tw.Flush()
	case "remove":
		source, server, tokenFile, trash := "", "", "", false
		args, err := flags("docs remove", args, func(fs *flag.FlagSet) {
			fs.StringVar(&source, "source", "", "")
			fs.StringVar(&server, "server", "", "")
			fs.StringVar(&tokenFile, "token-file", "", "")
			fs.BoolVar(&trash, "trash", false, "")
		})
		if err != nil {
			return err
		}
		if err := want("docs remove", args, 0, "-source name [-trash] [-server url] [-token-file file]"); err != nil {
			return err
		}
		if !core.ValidSource(source) {
			return fmt.Errorf("gtd docs remove: -source %q: want a name of a-z, 0-9, \".\", \"_\", \"-\"", source)
		}
		c, err := docsClient(g, server, tokenFile)
		if err != nil {
			return err
		}
		defer c.close()
		path := "/api/v1/docs/" + url.PathEscape(source)
		if trash {
			path += "?trash=1"
		}
		var res struct {
			Notes int `json:"notes"`
		}
		if err := c.do("DELETE", path, nil, &res); err != nil {
			return err
		}
		what := "stay as ordinary notes"
		if trash {
			what = "are in the trash"
		}
		fmt.Fprintf(stdout, "source %q removed: its %d notes %s\n", source, res.Notes, what)
		return nil
	}
	return fmt.Errorf("gtd docs: unknown subcommand %q (want sync, list or remove)", sub)
}

func docsSync(g globals, args []string, stdout, stderr io.Writer) error {
	var in core.DocSync
	source, server, tokenFile, dry := "", "", "", false
	args, err := flags("docs sync", args, func(fs *flag.FlagSet) {
		fs.StringVar(&source, "source", "", "")
		fs.StringVar(&in.Space, "space", "", "")
		fs.StringVar(&in.Project, "project", "", "")
		fs.StringVar(&in.Area, "area", "", "")
		fs.StringVar(&in.Restrict, "restrict", "", "")
		fs.StringVar(&server, "server", "", "")
		fs.StringVar(&tokenFile, "token-file", "", "")
		fs.BoolVar(&dry, "dry-run", false, "")
	})
	if err != nil {
		return err
	}
	if err := want("docs sync", args, 1, "-source name [-space id] [-project id] [-area id] [-restrict local|no_ai|private] [-dry-run] [-server url] [-token-file file] <directory>"); err != nil {
		return err
	}
	c, err := docsClient(g, server, tokenFile)
	if err != nil {
		return err
	}
	defer c.close()
	return importer.SyncDocs(docsAPI{c}, source, args[0], in, dry, stdout, stderr)
}

// docsAPI is the CLI's client as importer.SyncDocs uses it.
type docsAPI struct{ c *client }

func (a docsAPI) Do(method, path string, in, out any) error { return a.c.do(method, path, in, out) }
func (a docsAPI) Upload(file string) error                  { _, err := a.c.upload(file); return err }
