package importer

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
)

// Syncing a document source (IMPORT.md §8) from the machine that has the
// files: read the directory, ask the server what it has of the source, and
// send what is new, changed, renamed and gone. It is used by `gtd docs sync`
// on the server and by `gtdtool docs sync` anywhere else, which differ only
// in how they reach the server.

// DocsAPI is the server as a sync needs it: JSON calls under the API's
// root ("/api/v1/docs/…") and the upload of a file a document shows.
type DocsAPI interface {
	Do(method, path string, in, out any) error
	Upload(file string) error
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
	files = ListFiles([]byte(out))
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

// SyncDocs syncs the directory dir as the source named source. in says
// where new notes go and how they are marked. With dry it reports what would
// happen and writes nothing. The summary goes to stdout, progress to stderr.
func SyncDocs(api DocsAPI, source, dir string, in core.DocSync, dry bool, stdout, stderr io.Writer) error {
	if !core.ValidSource(source) {
		return fmt.Errorf("docs sync: -source %q: want a name of a-z, 0-9, \".\", \"_\", \"-\" (at most 40), for example the repository's name", source)
	}
	if err := core.ValidRestrict(in.Restrict); err != nil {
		return fmt.Errorf("docs sync: -restrict: %w", err)
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return fmt.Errorf("docs sync: %s is not a directory", root)
	}
	start := time.Now()
	files, commit, remote, isGit := gitInfo(root)
	if !isGit {
		files = nil // everything found by walking
	}
	vault, err := ReadDocs(os.DirFS(root), files, MaxDoc)
	if err != nil {
		return fmt.Errorf("docs sync: reading %s: %w", root, err)
	}
	host, _ := os.Hostname()
	in.Root, in.Commit, in.Remote = host+":"+root, commit, remote
	how := "walked"
	if isGit {
		how = "listed by git"
	}
	fmt.Fprintf(stderr, "%d documents read in %s (%s)\n", len(vault.Notes), root, how)

	var state struct {
		User    string                   `json:"user"`
		Space   string                   `json:"space"`
		Entries map[string]core.DocEntry `json:"entries"`
	}
	path := "/api/v1/docs/" + url.PathEscape(source)
	if err := api.Do("GET", path, nil, &state); err != nil {
		return err
	}
	if state.Space != "" && in.Space != "" && in.Space != state.Space {
		return fmt.Errorf("docs sync: source %q belongs to space %q, not %q (remove it first to start it elsewhere)", source, state.Space, in.Space)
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
			rep.AttachmentsReferenced, rep.AttachmentsReferenced-rep.AttachmentsMissing, rep.AttachmentsMissing, MaxDocFile)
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
		if err := api.Upload(filepath.Join(root, filepath.FromSlash(file))); err != nil {
			return fmt.Errorf("docs sync: storing %s: %w", file, err)
		}
		if (i+1)%50 == 0 {
			fmt.Fprintf(stderr, "%d files stored\n", i+1)
		}
	}
	var total core.DocResult
	send := func(part core.DocSync) error {
		var res core.DocResult
		if err := api.Do("POST", path+"/sync", part, &res); err != nil {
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
