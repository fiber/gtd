package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/fiber/gtd/core"
)

// Documents that live elsewhere (IMPORT.md §8): the reading side of
// `gtd docs sync`. The files of a source are read like a vault (ReadDocs);
// this file works out, against what the server already has, what is new,
// changed, renamed and gone. It writes nothing.

// MaxDoc is the largest Markdown file a sync takes, and MaxDocFile the
// largest file a document may show (an image, a PDF). Larger ones are left
// where they are and counted.
const (
	MaxDoc     = 1 << 20
	MaxDocFile = 5 << 20
)

// DocPlan is what a sync has to send, and what it found.
type DocPlan struct {
	Notes   []core.DocNote // new, changed, or back after having vanished
	Renamed [][2]string    // from, to: the same note under a new path
	Gone    []string       // paths no file is at any more

	New, Changed, Unchanged, Back int
}

// PlanRenames compares the paths the server knows with the files that are
// there (path → hash of the file). A file at a path nothing followed, whose
// content is exactly that of one file that vanished, is that file renamed,
// if no other new file and no other vanished file has the same content.
// Everything else that vanished is gone.
func PlanRenames(entries map[string]core.DocEntry, files map[string]string) (renamed [][2]string, gone []string) {
	vanished, added := map[string][]string{}, map[string][]string{} // file hash → paths
	for p, e := range entries {
		if _, there := files[p]; !there && !e.Gone {
			vanished[e.File] = append(vanished[e.File], p)
		}
	}
	for p, h := range files {
		if _, known := entries[p]; !known {
			added[h] = append(added[h], p)
		}
	}
	for _, h := range slices.Sorted(maps.Keys(vanished)) {
		from := vanished[h]
		if to := added[h]; h != "" && len(from) == 1 && len(to) == 1 {
			renamed = append(renamed, [2]string{from[0], to[0]})
			continue
		}
		gone = append(gone, from...)
	}
	sort.Strings(gone)
	return renamed, gone
}

// docHash is the hash of what gtd shows of a document: the file, and its
// title, text and files as they came out with the links resolved. A link
// that resolves differently (its target appeared, or was renamed) changes
// it although the file did not change.
func docHash(n *Note) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s", n.Hash, n.Title, n.Body)
	for _, a := range n.Attachments {
		fmt.Fprintf(h, "\x00%s", a.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// PrepareDocs plans the sync of the documents read into v against the
// server's entries for the source. key names the source for the IDs of new
// notes ("docs:<user>/<source>"): the same file always gets the same ID.
// Links between the documents become links to their notes; a file a
// document shows is only hashed here: the caller stores the files of the
// notes it sends (DocFiles), and none for a note that did not change.
func (v *Vault) PrepareDocs(key string, entries map[string]core.DocEntry) DocPlan {
	files := map[string]string{}
	for _, n := range v.Notes {
		files[n.Path] = n.Hash
	}
	var plan DocPlan
	plan.Renamed, plan.Gone = PlanRenames(entries, files)
	known := maps.Clone(entries)
	if known == nil {
		known = map[string]core.DocEntry{}
	}
	for _, r := range plan.Renamed {
		known[r[1]] = known[r[0]]
		delete(known, r[0])
	}
	v.AssignIDs(key, func(p string) string { return known[p].ID })
	v.Resolve(func(file string) (string, error) {
		if size := v.Files[file]; size > MaxDocFile {
			return "", fmt.Errorf("%d bytes, more than %d", size, MaxDocFile)
		}
		return v.Hash256(file)
	})
	for _, n := range v.Notes {
		hash := docHash(n)
		e, ok := known[n.Path]
		switch {
		case !ok:
			plan.New++
		case e.Gone:
			plan.Back++
		case e.Hash == hash:
			plan.Unchanged++
			continue
		default:
			plan.Changed++
		}
		plan.Notes = append(plan.Notes, core.DocNote{Path: n.Path, Hash: hash, File: n.Hash, Item: core.Item{
			ID: n.ID, Title: n.Title, Body: n.Body, Original: n.Original, Created: n.Created, Imported: n.Imported, Attachments: n.Attachments}})
	}
	return plan
}

// DocFiles returns the files the notes of a plan show, by path, each once:
// what has to be stored before the notes are sent.
func (v *Vault) DocFiles(notes []core.DocNote) []string {
	want := map[string]bool{}
	for _, n := range notes {
		for _, a := range n.Item.Attachments {
			want[a.SHA256] = true
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, file := range slices.Sorted(maps.Keys(v.used)) {
		sha, err := v.Hash256(file)
		if err == nil && want[sha] && !seen[sha] {
			seen[sha] = true
			out = append(out, file)
		}
	}
	return out
}

// ListFiles turns the output of `git ls-files -z` into the list ReadDocs
// takes: forward slashes, no empty entries, no dot files or files under dot
// directories (as a walk leaves them out).
func ListFiles(nulSeparated []byte) []string {
	out := []string{}
	for _, p := range strings.Split(string(nulSeparated), "\x00") {
		if p == "" || !fs.ValidPath(p) {
			continue
		}
		if slices.ContainsFunc(strings.Split(p, "/"), func(el string) bool { return strings.HasPrefix(el, ".") }) {
			continue
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
