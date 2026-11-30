package web

import (
	"os"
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
	src, err := os.ReadFile("../cmd/gtdtool/main.go")
	if err != nil {
		t.Fatal(err)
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
	for _, page := range []string{"Inbox", "Engage", "Notes", "Search", "Calendar", "Projects", "People", "Agents", "Review", "Board", "Areas", "Settings", "Administration", "Capture"} {
		if !strings.Contains(manual, "**"+page) {
			t.Errorf("MANUAL.md does not name the page %s in bold", page)
		}
	}
}
