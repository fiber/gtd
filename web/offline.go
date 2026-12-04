package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"

	"github.com/fiber/gtd/core"
)

// Offline (OFFLINE.md). The phone keeps the app itself (the service worker
// caches the files of one build) and the last answer to the requests of the
// user's lists and items (store.js keeps them in IndexedDB). The server's
// part is small and is here:
//
//   - the build: one name for the set of UI files of this binary. The shell
//     addresses its scripts and styles under ui/<build>/, so that a page of
//     one build never loads a module of another, and the service worker
//     caches exactly that set under that name;
//   - what to fetch ahead (GET /offline): the requests that make up the
//     user's working set, so that the lists and notes are on the device
//     without having been opened. The server decides what belongs to it and
//     how much; the client only fetches;
//   - what must never be kept: an answer marked with the header below.

// noKeepHeader marks an answer the client must not keep on the device: the
// page and the thread of an item behind the PIN (a confidential note,
// anything "no sharing"), whether or not this session has unlocked it.
const noKeepHeader = "X-Gtd-Keep"

func noKeep(w http.ResponseWriter) { w.Header().Set(noKeepHeader, "no") }

// Version is the version of this binary as the Go tool stamped it: the
// tag it was built at, or a pseudo-version between tags ("+dirty" with
// uncommitted changes). "dev" where there is none, as under go test.
func Version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// buildOf names the set of UI files: a hash over their paths and contents.
func buildOf(assets map[string]asset) string {
	paths := make([]string, 0, len(assets))
	for p := range assets {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write([]byte(assets[p].etag))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:6])
}

var (
	// What the shell loads as code and style: these get the build in their path.
	reShellAsset = regexp.MustCompile(`(href|src)="ui/([^"]+\.(?:js|css))"`)
	reShellLit   = regexp.MustCompile(`"\./ui/(vendor/[^"]+)"`)
	reBuildPath  = regexp.MustCompile(`^/([0-9a-f]{12})(/.*)$`)
)

// versionShell puts the build into the paths of the shell's scripts and
// styles (and of the import map). The manifest and the icons keep their
// plain address: the installed app is known by them.
func versionShell(shell []byte, build string) []byte {
	shell = reShellAsset.ReplaceAll(shell, []byte(`$1="ui/`+build+`/$2"`))
	shell = reShellLit.ReplaceAll(shell, []byte(`"./ui/`+build+`/$1"`))
	return bytes.Replace(shell, []byte("<head>"), []byte("<head>\n"+`<meta name="gtd-build" content="`+build+`">`), 1)
}

// serviceWorker is sw.js with the build and the list of files to keep
// written into it, so that the worker's own text changes with every build
// and the browser installs the new one.
func serviceWorker(assets map[string]asset, build string) []byte {
	var files []string
	for p := range assets {
		if p != "/sw.js" && p != "/index.html" {
			files = append(files, p)
		}
	}
	sort.Strings(files)
	list, _ := json.Marshal(files)
	sw := bytes.Replace(assets["/sw.js"].raw, []byte(`"__BUILD__"`), []byte(strconv.Quote(build)), 1)
	return bytes.Replace(sw, []byte(`"__FILES__"`), list, 1)
}

// staticBuild reports the path of a file asked for under ui/<build>/, and
// whether that build is this binary's.
func staticBuild(path, build string) (rest string, versioned, current bool) {
	if m := reBuildPath.FindStringSubmatch(strings.TrimPrefix(path, "/ui")); m != nil {
		return m[2], true, m[1] == build
	}
	return strings.TrimPrefix(path, "/ui"), false, true
}

// How much of the user's work goes onto a device. Variables, so that tests
// can lower them.
var (
	offlineNoteDays   = 90  // notes changed in the last … days,
	offlineMaxNotes   = 300 // … and those filed in an active project, newest first, at most this many
	offlineMaxActions = 400 // open actions, most recently changed first
	offlineMaxPeople  = 30
)

// offlineEntry is one request to fetch ahead. V is a version for answers
// that only change with their item: the client skips what it has at that
// version. Lists have none and are always fetched.
type offlineEntry struct {
	Path string `json:"path"`
	V    string `json:"v,omitempty"`
}

// offlinePlan says what the device should hold: the user's lists, and the
// pages and threads of their inbox, open actions, projects and recent
// notes. Nothing that is behind the PIN is in it (core.Locked): such an
// item is never kept on a device.
//
//	GET /offline → {entries: [{path, v?}], never: [id], notes: {kept, left}, actions: {kept, left}, days, max_notes}
func (s *Server) offlinePlan(w http.ResponseWriter, r *http.Request, a actor) error {
	if !a.cookie {
		return errScope // a device is a browser with a session
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	entries := []offlineEntry{{Path: "/inbox"}, {Path: "/engage"}, {Path: "/engage?tab=today"}, {Path: "/engage?tab=waiting"},
		{Path: "/engage?tab=dates"}, {Path: "/projects"}, {Path: "/notes"}, {Path: "/areas"}, {Path: "/day"}, {Path: "/weeks"},
		{Path: "/people"}, {Path: "/agents"}}
	today := s.today()
	cut := s.st.Now().AddDate(0, 0, -offlineNoteDays)
	var actions, notes, rest []*core.Item
	var contexts []string
	never := []string{} // behind the PIN: a copy from before it was goes
	states := map[string]*core.State{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			return err
		}
		states[sp.ID] = st
		for _, it := range core.Engage(st, a.user, today, core.EngageFilter{}) {
			if it.Context != "" {
				contexts = append(contexts, it.Context)
			}
		}
		st.Each(func(it *core.Item) {
			if core.Locked(st, it) {
				never = append(never, it.ID)
				return
			}
			if it.State == core.StTrashed {
				return
			}
			mine := it.Owner == "" || it.Owner == a.user
			switch {
			case it.Kind == core.KindCapture && it.State == core.StInbox && sp.ID == a.user:
				rest = append(rest, it)
			case it.Kind == core.KindProject && (it.State == core.StActive || it.State == core.StSomeday):
				rest = append(rest, it)
				if it.State == core.StActive {
					entries = append(entries, offlineEntry{Path: "/plan/" + url.PathEscape(it.ID)})
				}
			case it.Kind == core.KindAction && mine && (it.State == core.StNext || it.State == core.StWaiting || it.State == core.StPlanned):
				actions = append(actions, it)
			case it.Kind == core.KindNote && it.State != core.StArchived:
				notes = append(notes, it)
			}
		})
	}
	sort.Strings(contexts)
	for i, c := range contexts {
		if i == 0 || contexts[i-1] != c {
			entries = append(entries, offlineEntry{Path: "/engage?" + url.Values{"context": {c}}.Encode()})
		}
	}
	people := s.knownPeople(v, a.user)
	sort.Strings(people)
	for i, name := range people {
		if i < offlineMaxPeople {
			entries = append(entries, offlineEntry{Path: "/people/" + url.PathEscape(name)})
		}
	}
	newest := func(list []*core.Item) {
		sort.Slice(list, func(i, j int) bool {
			if !list[i].Updated.Equal(list[j].Updated) {
				return list[i].Updated.After(list[j].Updated)
			}
			return list[i].ID < list[j].ID
		})
	}
	newest(rest)
	newest(actions)
	actionsLeft := max(0, len(actions)-offlineMaxActions)
	actions = actions[:len(actions)-actionsLeft]
	// Notes: what was touched lately, and what belongs to a project that is
	// being worked on.
	newest(notes)
	var keep []*core.Item
	for _, n := range notes {
		p := states[n.Space].Item(n.Project)
		if len(keep) < offlineMaxNotes && (n.Updated.After(cut) || p != nil && p.State == core.StActive) {
			keep = append(keep, n)
		}
	}
	for _, list := range [][]*core.Item{rest, actions, keep} {
		for _, it := range list {
			n, err := v.CommentCount(it.Space, it.ID)
			if err != nil {
				return err
			}
			ver := strconv.FormatUint(it.Rev, 10) + "." + strconv.Itoa(n)
			id := url.PathEscape(it.ID)
			entries = append(entries, offlineEntry{"/items/" + id, ver}, offlineEntry{"/items/" + id + "/comments", ver})
		}
	}
	sort.Strings(never)
	return reply(w, map[string]any{"entries": entries, "never": never, "days": offlineNoteDays, "max_notes": offlineMaxNotes,
		"notes":   map[string]int{"kept": len(keep), "left": len(notes) - len(keep)},
		"actions": map[string]int{"kept": len(actions), "left": actionsLeft}})
}
