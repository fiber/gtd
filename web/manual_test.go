package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestManualIsCurrent keeps the manual honest about what exists: every tool
// an assistant gets, every option of gtdtool and every page in the
// navigation is named in it. A new one fails here until it is described.
func TestManualIsCurrent(t *testing.T) {
	s := newSite(t)
	for _, tool := range s.srv.mcpToolsFor("robin", true, "", "") {
		if !strings.Contains(manual, "`"+tool.Name+"`") {
			t.Errorf("MANUAL.md does not mention the assistant tool %s", tool.Name)
		}
	}
	var src []byte
	files, _ := filepath.Glob("../cmd/gtdtool/*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, data...)
	}
	flags := regexp.MustCompile(`fs\.\w+Var\(&[\w.]+, "([a-z-]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(flags) < 8 {
		t.Fatalf("found only %d options of gtdtool: has its flag parsing changed?", len(flags))
	}
	for _, f := range flags {
		if !strings.Contains(manual, "`-"+f[1]+"`") {
			t.Errorf("MANUAL.md does not mention gtdtool's option -%s", f[1])
		}
	}
	for _, page := range []string{"Inbox", "Engage", "Notes", "Search", "Calendar", "Projects", "People", "Agents", "Review", "Board", "Areas", "Settings", "Administration", "Capture", "Recent changes", "Trash"} {
		if !strings.Contains(manual, "**"+page) {
			t.Errorf("MANUAL.md does not name the page %s in bold", page)
		}
	}
}

// TestUnwrap: paragraphs and list items lose the editor's line breaks;
// headings, tables, lists and code keep their lines.
func TestUnwrap(t *testing.T) {
	in := "# Title\nA paragraph that\nruns on.\n\n- an item that\n  continues\n- another\n1. first\n   more\n\n| a | b |\n|---|---|\n| c | d |\nAfter the table.\n\n```\nline one\nline two\n```\nlast\nline"
	want := "# Title\nA paragraph that runs on.\n\n- an item that continues\n- another\n1. first more\n\n| a | b |\n|---|---|\n| c | d |\nAfter the table.\n\n```\nline one\nline two\n```\nlast line"
	if got := unwrap(in); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	for name, doc := range map[string]string{"manual": manual, "tutorial": tutorial} {
		html := renderMarkdown(unwrap(doc), tokens{})
		if strings.Contains(html, "<p>|") || strings.Count(html, "<table>") != strings.Count(renderMarkdown(doc, tokens{}), "<table>") {
			t.Errorf("unwrapping the %s breaks its tables", name)
		}
	}
}
