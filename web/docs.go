package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/fiber/gtd/core"
)

// Documents that live elsewhere (IMPORT.md §8): the routes of `gtd docs`.
// The files are read where they are, by the CLI; here its findings become
// ops. A token of scope "docs" may use these routes and store files, and
// nothing else (any). A locked note is updated like any other: it is its
// owner's machine sending its owner's file, and nothing is shown.

// docSources lists the user's sources, each with the command that syncs it.
func (s *Server) docSources(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	type view struct {
		Name      string `json:"name"`
		Space     string `json:"space"`
		SpaceName string `json:"space_name"`
		Notes     int    `json:"notes"`
		Gone      int    `json:"gone"`
		Root      string `json:"root,omitempty"`
		Remote    string `json:"remote,omitempty"`
		Commit    string `json:"commit,omitempty"`
		Restrict  string `json:"restrict,omitempty"`
		Synced    string `json:"synced,omitempty"` // RFC 3339
		Command   string `json:"command"`
	}
	names := map[string]string{}
	for _, sp := range v.Spaces() {
		names[sp.ID] = sp.Name
	}
	out := []view{}
	for _, src := range v.DocSources() {
		x := view{Name: src.Name, Space: src.Space, SpaceName: names[src.Space], Notes: src.Notes, Gone: src.Gone,
			Root: src.Root, Remote: src.Remote, Commit: src.Commit, Restrict: src.Restrict}
		if !src.Synced.IsZero() {
			x.Synced = src.Synced.Format("2006-01-02T15:04:05Z07:00")
		}
		dir := "<dir>"
		if _, d, ok := strings.Cut(src.Root, ":"); ok && d != "" {
			dir = d
		}
		if strings.ContainsAny(dir, " \t'\"$`\\") && dir != "<dir>" {
			dir = "'" + strings.ReplaceAll(dir, "'", `'\''`) + "'"
		}
		x.Command = "gtd docs sync -source " + src.Name + " " + dir
		out = append(out, x)
	}
	return reply(w, map[string]any{"sources": out})
}

// docState says what the server has of a source: its space and, per path,
// the note and the hashes it was made from.
func (s *Server) docState(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	name := r.PathValue("source")
	if !core.ValidSource(name) {
		return fmt.Errorf("%w: source name %q (want a-z, 0-9, \".\", \"_\", \"-\", at most 40)", core.ErrInvalid, name)
	}
	space, entries := v.DocEntries(name)
	return reply(w, map[string]any{"user": a.user, "space": space, "entries": entries})
}

// docSync applies one part of a sync.
func (s *Server) docSync(w http.ResponseWriter, r *http.Request, a actor) error {
	var in core.DocSync
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return fmt.Errorf("%w: request body: %v", core.ErrInvalid, err)
	}
	if len(in.Notes) > 500 {
		return fmt.Errorf("%w: %d notes in one request, want at most 500", core.ErrInvalid, len(in.Notes))
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	res, err := v.SyncDocs(r.PathValue("source"), in)
	if err != nil {
		return err
	}
	return reply(w, res)
}

// docRemove takes a source away; its notes stay as ordinary notes, or go to
// the trash with trash=1.
func (s *Server) docRemove(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	n, err := v.RemoveDocs(r.PathValue("source"), r.URL.Query().Get("trash") != "")
	if err != nil {
		return err
	}
	return reply(w, map[string]int{"notes": n})
}
