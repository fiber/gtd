package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web"
)

func TestCleanRemote(t *testing.T) {
	for in, want := range map[string]string{
		"https://git.example.org/team/docs.git":               "https://git.example.org/team/docs.git",
		"https://robin:s3cret@git.example.org/team/docs.git":  "https://git.example.org/team/docs.git",
		"https://token@git.example.org/team/docs.git?key=x#y": "https://git.example.org/team/docs.git",
		"ssh://git@git.example.org:2222/team/docs.git":        "ssh://git.example.org:2222/team/docs.git",
		"git@git.example.org:team/docs.git":                   "git@git.example.org:team/docs.git",
		"/srv/git/docs.git":                                   "/srv/git/docs.git",
		"":                                                    "",
	} {
		if got := cleanRemote(in); got != want {
			t.Errorf("cleanRemote(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDocsSync: `gtd docs` from a machine that has the files and a token,
// against a server over HTTP: a first sync, a dry run, a sync that finds
// nothing to do, then an edit, a rename and a deletion; what git ignores is
// left out; many files go in parts.
func TestDocsSync(t *testing.T) {
	st, err := store.Create(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.AddUser(core.User{ID: "robin"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := st.AddToken("robin", "docs", "", []string{store.ScopeDocs})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(web.New(st).Handler())
	defer srv.Close()
	tokenFile := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tokenFile, []byte(token+"\n"), 0o600)

	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Handbook\n\nSee [setup](guide/setup.md) and [the plan](plan.md).\n")
	write("guide/setup.md", "# Setting up\n\n![parts](../img/parts.png)\n\nBack to the [handbook](../README.md).\n")
	write("plan.md", "# Plan\n\nNothing yet.\n")
	write("img/parts.png", "\x89PNG pretend")
	write("drafts/idea.md", "# An idea not ready to be read\n")
	write(".gitignore", "drafts/\n")
	isGit := false
	if _, err := exec.LookPath("git"); err == nil {
		isGit = exec.Command("git", "-C", dir, "init", "-q").Run() == nil
	}

	docs := func(args ...string) (string, string, error) {
		t.Helper()
		var out, errOut strings.Builder
		all := append([]string{"docs", args[0], "-server", srv.URL, "-token-file", tokenFile}, args[1:]...)
		err := run(all, strings.NewReader(""), &out, &errOut)
		return out.String(), errOut.String(), err
	}
	v, _ := st.View("robin")
	notes := func() map[string]*core.Item {
		list, _ := v.Items("robin", func(it *core.Item) bool { return it.Tracked != nil })
		m := map[string]*core.Item{}
		for _, it := range list {
			m[it.Tracked.Path] = it
		}
		return m
	}
	opCount := func() int { ops, _ := v.Ops("robin", 100000); return len(ops) }
	want := 3
	if !isGit {
		want = 4 // without git nothing says the draft is not to be read
	}

	out, _, err := docs("sync", "-source", "handbook", "-dry-run", dir)
	if err != nil || !strings.Contains(out, fmt.Sprintf("%d added", want)) || !strings.Contains(out, "dry run") || len(notes()) != 0 || opCount() != 0 {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	out, errOut, err := docs("sync", "-source", "handbook", "-restrict", "local", dir)
	if err != nil || !strings.Contains(out, fmt.Sprintf("%d found: %d added, 0 updated, 0 unchanged, 0 renamed, 0 gone", want, want)) ||
		!strings.Contains(out, "links        4 resolved") || !strings.Contains(out, "1 referenced: 1 attached") || !strings.Contains(errOut, "documents read") {
		t.Fatalf("first sync: %v\n%s\n%s", err, out, errOut)
	}
	got := notes()
	if len(got) != want || (got["drafts/idea.md"] != nil) == isGit {
		t.Fatalf("notes: %d, the ignored draft: %v", len(got), got["drafts/idea.md"] != nil)
	}
	setup := got["guide/setup.md"]
	if setup.Title != "Setting up" || len(setup.Attachments) != 1 || !strings.Contains(setup.Body, "[["+got["README.md"].ID+"|handbook]]") ||
		setup.Restrict != core.RestrictLocal {
		t.Errorf("the note with the image: %+v", setup)
	}
	if _, err := os.Stat(st.BlobPath(setup.Attachments[0].SHA256)); err != nil {
		t.Errorf("the image was not stored: %v", err)
	}

	before := opCount()
	out, _, err = docs("sync", "-source", "handbook", dir)
	if err != nil || !strings.Contains(out, fmt.Sprintf("0 added, 0 updated, %d unchanged", want)) || opCount() != before {
		t.Fatalf("a sync with nothing to do wrote %d ops: %v\n%s", opCount()-before, err, out)
	}

	write("plan.md", "# Plan\n\nFirst the [setup](guide/setup.md).\n")
	if err := os.Rename(filepath.Join(dir, "guide", "setup.md"), filepath.Join(dir, "guide", "install.md")); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "README.md"))
	out, _, err = docs("sync", "-source", "handbook", dir)
	if err != nil || !strings.Contains(out, "1 renamed, 1 gone") || !strings.Contains(out, "guide/setup.md → guide/install.md") {
		t.Fatalf("after an edit, a rename and a deletion: %v\n%s", err, out)
	}
	got = notes()
	if got["guide/install.md"] == nil || got["guide/install.md"].ID != setup.ID || got["README.md"].State != core.StArchived || got["README.md"].Follows() ||
		!strings.Contains(got["plan.md"].Body, "[setup](guide/setup.md)") {
		t.Errorf("after the second sync: %+v", got)
	}

	out, _, err = docs("list")
	if err != nil || !strings.Contains(out, "handbook") || !strings.Contains(out, fmt.Sprintf("%d notes (+1 gone)", want-1)) || !strings.Contains(out, dir) {
		t.Errorf("list: %v\n%s", err, out)
	}
	if _, _, err := docs("sync", "-source", "handbook", "-space", "elsewhere", dir); err == nil || !strings.Contains(err.Error(), `belongs to space "robin"`) {
		t.Errorf("syncing it into another space: %v", err)
	}
	if _, _, err := docs("sync", "-source", "Hand Book", dir); err == nil {
		t.Error("a bad source name was accepted")
	}
	out, _, err = docs("remove", "-source", "handbook")
	if err != nil || !strings.Contains(out, fmt.Sprintf("its %d notes stay", want-1)) {
		t.Errorf("remove: %v\n%s", err, out)
	}
	for p, it := range notes() {
		if it.Follows() || it.State == core.StTrashed {
			t.Errorf("%s after remove: follows %v, state %s", p, it.Follows(), it.State)
		}
	}

	// Many files: in parts of 200, into a project's notes… here simply unsorted.
	many := t.TempDir()
	for i := range 450 {
		os.WriteFile(filepath.Join(many, fmt.Sprintf("doc-%03d.md", i)), fmt.Appendf(nil, "# Document %d\n\nNext: [the next](doc-%03d.md).\n", i, (i+1)%450), 0o644)
	}
	out, errOut, err = docs("sync", "-source", "many", many)
	if err != nil || !strings.Contains(out, "450 added") || !strings.Contains(out, "links        450 resolved") ||
		!strings.Contains(errOut, "200 of 450 documents sent") || !strings.Contains(errOut, "450 of 450 documents sent") {
		t.Fatalf("450 files: %v\n%s\n%s", err, out, errOut)
	}
	before = opCount()
	if out, _, err = docs("sync", "-source", "many", many); err != nil || !strings.Contains(out, "450 unchanged") || opCount() != before {
		t.Errorf("450 files again: %v\n%s", err, out)
	}

	// Without a token, and without a data directory, it says what it needs.
	if err := run([]string{"docs", "sync", "-source", "x", "-server", srv.URL, dir}, strings.NewReader(""), &strings.Builder{}, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), "no token") {
		if os.Getenv("GTD_TOKEN") == "" {
			t.Errorf("no token: %v", err)
		}
	}
}
