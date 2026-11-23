package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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

// gitInfo says what git knows of a directory: the files it tracks or would
// track there (so .gitignore holds), the commit checked out and where the
// repository comes from. ok is false if dir is not in a git work tree, or
// there is no git.
func gitInfo(dir string) (files []string, commit, remote string, ok bool) {
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		return string(out), err
	}
	if out, err := git("rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(out) != "true" {
		return nil, "", "", false
	}
	out, err := git("ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, "", "", false
	}
	files = importer.ListFiles([]byte(out))
	if out, err := git("rev-parse", "HEAD"); err == nil {
		commit = strings.TrimSpace(out)
	}
	if out, err := git("config", "--get", "remote.origin.url"); err == nil {
		remote = cleanRemote(strings.TrimSpace(out))
	}
	return files, commit, remote, true
}

// cleanRemote takes a user name and password out of a repository address:
// it is shown in gtd, and must not carry a secret there.
func cleanRemote(remote string) string {
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" && u.Host != "" {
		u.User = nil
		u.RawQuery, u.Fragment = "", ""
		return u.String()
	}
	return remote // scp style, git@host:path: nothing secret in it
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
	if !core.ValidSource(source) {
		return fmt.Errorf("gtd docs sync: -source %q: want a name of a-z, 0-9, \".\", \"_\", \"-\" (at most 40), for example the repository's name", source)
	}
	if err := core.ValidRestrict(in.Restrict); err != nil {
		return fmt.Errorf("gtd docs sync: -restrict: %w", err)
	}
	root, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return fmt.Errorf("gtd docs sync: %s is not a directory", root)
	}
	start := time.Now()
	files, commit, remote, isGit := gitInfo(root)
	if !isGit {
		files = nil // everything found by walking
	}
	vault, err := importer.ReadDocs(os.DirFS(root), files, importer.MaxDoc)
	if err != nil {
		return fmt.Errorf("gtd docs sync: reading %s: %w", root, err)
	}
	host, _ := os.Hostname()
	in.Root, in.Commit, in.Remote = host+":"+root, commit, remote
	how := "walked"
	if isGit {
		how = "listed by git"
	}
	fmt.Fprintf(stderr, "%d documents read in %s (%s)\n", len(vault.Notes), root, how)

	c, err := docsClient(g, server, tokenFile)
	if err != nil {
		return err
	}
	defer c.close()
	var state struct {
		User    string                   `json:"user"`
		Space   string                   `json:"space"`
		Entries map[string]core.DocEntry `json:"entries"`
	}
	path := "/api/v1/docs/" + url.PathEscape(source)
	if err := c.do("GET", path, nil, &state); err != nil {
		return err
	}
	if state.Space != "" && in.Space != "" && in.Space != state.Space {
		return fmt.Errorf("gtd docs sync: source %q belongs to space %q, not %q (remove it first to start it elsewhere)", source, state.Space, in.Space)
	}
	plan := vault.PrepareDocs("docs:"+state.User+"/"+source, state.Entries)
	space := state.Space
	if space == "" {
		if space = in.Space; space == "" {
			space = state.User
		}
	}
	rep := &vault.Report
	summary := func(res core.DocResult) {
		mode := ""
		if dry {
			mode = " (dry run: nothing was written)"
		}
		fmt.Fprintf(stdout, "source %q in space %q, %s%s\n", source, space, time.Since(start).Round(time.Millisecond), mode)
		fmt.Fprintf(stdout, "documents    %d found: %d added, %d updated, %d unchanged, %d renamed, %d gone, %d back\n",
			rep.Found, res.Created, res.Updated, res.Unchanged, res.Renamed, res.Gone, res.Back)
		fmt.Fprintf(stdout, "skipped      %d: %d empty, %d too large or not text\n", rep.Empty+len(rep.Skipped), rep.Empty, len(rep.Skipped))
		fmt.Fprintf(stdout, "links        %d resolved (to notes of the source and files shown), %d left as text (%d ambiguous, %d without a document)\n",
			rep.LinksResolved, rep.LinksAmbiguous+rep.LinksMissing, rep.LinksAmbiguous, rep.LinksMissing)
		fmt.Fprintf(stdout, "files shown  %d referenced: %d attached, %d left as text (missing or larger than %d bytes)\n",
			rep.AttachmentsReferenced, rep.AttachmentsReferenced-rep.AttachmentsMissing, rep.AttachmentsMissing, importer.MaxDocFile)
		section := func(title string, list []string) {
			if len(list) > 0 {
				fmt.Fprintf(stdout, "\n%s (%d):\n  %s\n", title, len(list), strings.Join(list, "\n  "))
			}
		}
		section("skipped", rep.Skipped)
		section("left as text (first 50)", rep.Unresolved)
		var renamed []string
		for _, r := range plan.Renamed {
			renamed = append(renamed, r[0]+" → "+r[1])
		}
		section("renamed", renamed)
		section("gone: their notes are kept, archived, and yours to change", plan.Gone)
	}
	planned := core.DocResult{Created: plan.New, Updated: plan.Changed, Unchanged: plan.Unchanged, Renamed: len(plan.Renamed), Gone: len(plan.Gone), Back: plan.Back}
	if dry {
		summary(planned)
		return nil
	}

	// The files the notes show first, then the notes. In parts, so that no
	// request grows with the source and a first sync of thousands of files
	// shows where it is; every part is one batch of ops on the server, and a
	// sync that stops half way is picked up by the next one.
	for i, file := range vault.DocFiles(plan.Notes) {
		if _, err := c.upload(filepath.Join(root, filepath.FromSlash(file))); err != nil {
			return fmt.Errorf("gtd docs sync: storing %s: %w", file, err)
		}
		if (i+1)%50 == 0 {
			fmt.Fprintf(stderr, "%d files stored\n", i+1)
		}
	}
	var total core.DocResult
	send := func(part core.DocSync) error {
		var res core.DocResult
		if err := c.do("POST", path+"/sync", part, &res); err != nil {
			return err
		}
		total.Created += res.Created
		total.Updated += res.Updated
		total.Renamed += res.Renamed
		total.Gone += res.Gone
		total.Back += res.Back
		return nil
	}
	part, size, sent := in, 0, 0
	part.Renamed = plan.Renamed // before the notes: a renamed file may have changed too
	for i, n := range plan.Notes {
		part.Notes = append(part.Notes, n)
		size += 2*len(n.Item.Original) + 1024
		if last := i == len(plan.Notes)-1; len(part.Notes) == 200 || size > 4<<20 || last {
			if last {
				part.Gone = plan.Gone
			}
			if err := send(part); err != nil {
				return err
			}
			sent += len(part.Notes)
			if len(plan.Notes) > 200 {
				fmt.Fprintf(stderr, "%d of %d documents sent\n", sent, len(plan.Notes))
			}
			part, size = in, 0
		}
	}
	if len(plan.Notes) == 0 {
		// Nothing to write but what is renamed or gone, and when it was looked at.
		part.Gone = plan.Gone
		if err := send(part); err != nil {
			return err
		}
	}
	total.Unchanged = plan.Unchanged
	summary(total)
	return nil
}
