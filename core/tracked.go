package core

import (
	"fmt"
	"strings"
)

// Documents that live elsewhere (IMPORT.md §8). A tracked note is gtd's copy
// of a Markdown file that has its home somewhere else, typically in a git
// repository: a set of such files is a source. The machine that has the
// files pushes them (`gtd docs sync`); gtd fetches nothing.
//
// The copy follows the file: its title and body are the file's and cannot be
// changed here. Everything that is gtd's own stays the user's to set: where
// it is filed, its state, its restriction, its thread, the links to it.

// ViaDocs marks the ops of a sync. Only they may set or change what follows
// the source: the tracked marker, and the title and body of a tracked note.
const ViaDocs = "docs"

// Tracked is the marker on a note that follows a file of a source.
type Tracked struct {
	By     string `json:"by" yaml:"by"`         // the user whose source it is
	Source string `json:"source" yaml:"source"` // the source's name
	Path   string `json:"path" yaml:"path"`     // the file's path inside the source, with forward slashes
	// Hash is of what gtd shows (the file, and its links as they resolved);
	// File is of the file alone, by which a renamed file is recognised.
	Hash string `json:"hash" yaml:"hash"`
	File string `json:"file,omitempty" yaml:"file,omitempty"`
	// Commit and Remote say where the file was when it was read, if its
	// directory is a git work tree. They are shown, never fetched.
	Commit string `json:"commit,omitempty" yaml:"commit,omitempty"`
	Remote string `json:"remote,omitempty" yaml:"remote,omitempty"`
	Synced string `json:"synced,omitempty" yaml:"synced,omitempty"` // RFC 3339
	// Gone is the day the file was found missing, or its source was taken
	// away. From then on the note follows nothing: it is an ordinary note
	// that remembers where it came from.
	Gone string `json:"gone,omitempty" yaml:"gone,omitempty"`
}

// Follows says whether the item is a note that still follows its file.
func (it *Item) Follows() bool { return it != nil && it.Tracked != nil && it.Tracked.Gone == "" }

// ValidSource checks the name of a source: 1 to 40 of a-z, 0-9, ".", "_"
// and "-", starting with a letter or digit.
func ValidSource(name string) bool {
	if name == "" || len(name) > 40 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || i > 0 && (c == '.' || c == '_' || c == '-')
		if !ok {
			return false
		}
	}
	return true
}

// ValidDocPath checks a file's path inside a source: relative, with forward
// slashes, no "." or ".." elements.
func ValidDocPath(p string) bool {
	if p == "" || len(p) > 500 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00\n") {
		return false
	}
	for _, el := range strings.Split(p, "/") {
		if el == "" || el == "." || el == ".." {
			return false
		}
	}
	return true
}

// validTracked checks the marker of an item (validate).
func validTracked(it *Item) error {
	t := it.Tracked
	if t == nil {
		return nil
	}
	switch {
	case it.Kind != KindNote:
		return fmt.Errorf("%w: item %s: only a note can follow a source, not a %s", ErrInvalid, it.ID, it.Kind)
	case !ValidSource(t.Source):
		return fmt.Errorf("%w: item %s: source name %q (want a-z, 0-9, \".\", \"_\", \"-\", at most 40)", ErrInvalid, it.ID, t.Source)
	case !ValidDocPath(t.Path):
		return fmt.Errorf("%w: item %s: path %q in source %q", ErrInvalid, it.ID, t.Path, t.Source)
	case t.By == "":
		return fmt.Errorf("%w: item %s: a tracked note names whose source it follows", ErrInvalid, it.ID)
	}
	return nil
}

// followsOnly refuses, for an op that is not a sync's, what only a sync may
// do: touch the marker, or change the title or text of a note that follows
// its file.
func followsOnly(cur *Item, op *Op) error {
	if op.Via == ViaDocs {
		return nil
	}
	for _, c := range op.Changes {
		switch {
		case c.Field == "tracked":
			return fmt.Errorf("%w: item %s: what a note follows is set by `gtd docs sync`, not by hand", ErrInvalid, op.Item)
		case cur.Follows() && (c.Field == "title" || c.Field == "body"):
			return fmt.Errorf("%w: this note follows %s/%s: change it there", ErrInvalid, cur.Tracked.Source, cur.Tracked.Path)
		}
	}
	return nil
}

// What a sync sends and gets (store.SyncDocs, importer.PrepareDocs).

// DocEntry says which note a path of a source is, and from which content.
type DocEntry struct {
	ID   string `json:"id"`
	Hash string `json:"hash"`
	File string `json:"file,omitempty"`
	Gone bool   `json:"gone,omitempty"` // it followed this path once and was detached
}

// DocNote is one file to create or update. Item carries ID, title, body,
// original, created, imported and attachments.
type DocNote struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
	File string `json:"file"`
	Item Item   `json:"item"`
}

// DocSync is one request of a sync: where the source belongs, where its
// files were read, and a part of the work. Renamed and Gone are sent once.
type DocSync struct {
	Space    string `json:"space,omitempty"`
	Project  string `json:"project,omitempty"`
	Area     string `json:"area,omitempty"`
	Restrict string `json:"restrict,omitempty"`
	// Open takes the restriction off again: off the source, and off every
	// note of it, whoever set it. A sync otherwise only ever raises.
	Open   bool   `json:"open,omitempty"`
	Root   string `json:"root,omitempty"` // where the files are: host and directory, for the list
	Commit string `json:"commit,omitempty"`
	Remote string `json:"remote,omitempty"`

	Notes   []DocNote   `json:"notes,omitempty"`
	Renamed [][2]string `json:"renamed,omitempty"` // from, to
	Gone    []string    `json:"gone,omitempty"`
}

// DocResult counts what a sync request did.
type DocResult struct {
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Renamed   int `json:"renamed"`
	Gone      int `json:"gone"`
	Back      int `json:"back"` // files that had vanished and are there again
}
