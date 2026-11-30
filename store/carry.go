package store

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
)

// Carrying an area to another server (COLLAB, "Two servers"). The user
// downloads the area as one file from the server it is on, brings the file
// in on the other server, and then, with the receipt the other server gave,
// removes it where it was. The user's browser carries the file: the two
// servers need not reach each other, and nothing goes through a third.
//
// The file is a zip: bundle.json (the items as they are, and their threads)
// and blobs/<sha256> for every file they show. What happened to the items
// before stays in the log of the space they leave, as with a move between
// spaces.

// Bundle is bundle.json.
type Bundle struct {
	V        int             `json:"v"`
	Server   string          `json:"server"` // the server it leaves, by name
	User     string          `json:"user"`
	Area     string          `json:"area"`
	Title    string          `json:"title"`
	Exported time.Time       `json:"exported"`
	Items    []*core.Item    `json:"items"`
	Comments []*core.Comment `json:"comments,omitempty"`
}

// Carried says what an export, an import or a removal covered.
type Carried struct {
	Area     string         `json:"area"`
	Title    string         `json:"title"`
	Items    map[string]int `json:"items"` // by kind
	Comments int            `json:"comments"`
	Files    int            `json:"files"`
	Held     int            `json:"held,omitempty"` // what stays because it may not leave ("no sharing")
	// Receipt identifies the bundle: both servers compute it from the same
	// bytes, so the one the importing server shows proves it read this file.
	Receipt string   `json:"receipt"`
	IDs     []string `json:"-"`
}

const maxBundle = 256 << 20 // bundle.json

func receipt(bundle []byte) string {
	sum := sha256.Sum256(bundle)
	return hex.EncodeToString(sum[:6])
}

// ExportArea writes the area with everything under it as a bundle file.
func (v *View) ExportArea(area string, w io.Writer) (Carried, error) {
	rep := Carried{Area: area, Items: map[string]int{}}
	root, err := v.Find(area)
	if err != nil {
		return rep, err
	}
	if root.Kind != core.KindArea {
		return rep, fmt.Errorf("%w: item %s is a %s: an area is carried", core.ErrInvalid, area, root.Kind)
	}
	st, err := v.State(root.Space)
	if err != nil {
		return rep, err
	}
	set, held := core.CarrySet(st, area)
	rep.Title, rep.Held = root.Title, len(held)
	b := Bundle{V: core.Version, Server: v.s.server.Name, User: v.user, Area: area, Title: root.Title, Exported: v.s.Now(), Items: set}
	blobs := map[string]bool{}
	for _, it := range set {
		rep.Items[it.Kind]++
		rep.IDs = append(rep.IDs, it.ID)
		for _, a := range it.Attachments {
			blobs[a.SHA256] = true
		}
		cs, err := v.Comments(root.Space, it.ID)
		if err != nil {
			return rep, err
		}
		for _, c := range cs {
			b.Comments = append(b.Comments, c)
			for _, a := range c.Attachments {
				blobs[a.SHA256] = true
			}
		}
	}
	rep.Comments, rep.Files = len(b.Comments), len(blobs)
	data, err := json.Marshal(b)
	if err != nil {
		return rep, err
	}
	rep.Receipt = receipt(data)
	zw := zip.NewWriter(w)
	f, err := zw.Create("bundle.json")
	if err != nil {
		return rep, err
	}
	if _, err := f.Write(data); err != nil {
		return rep, err
	}
	shas := make([]string, 0, len(blobs))
	for sha := range blobs {
		shas = append(shas, sha)
	}
	sort.Strings(shas)
	for _, sha := range shas {
		src, err := os.Open(v.s.BlobPath(sha))
		if err != nil {
			return rep, fmt.Errorf("file %s of the area: %w", sha, err)
		}
		f, err := zw.CreateHeader(&zip.FileHeader{Name: "blobs/" + sha, Method: zip.Store})
		if err == nil {
			_, err = io.Copy(f, src)
		}
		src.Close()
		if err != nil {
			return rep, err
		}
	}
	return rep, zw.Close()
}

// ImportArea brings a bundle file into the user's personal space: the area
// at the top of their areas, everything under it as it was. Every action is
// the user's own; an open one that was someone else's waits for that
// person. Nothing arrives if anything in the file is not as it should be,
// or if one of its items is here already.
func (v *View) ImportArea(zr *zip.Reader) (Carried, error) {
	rep := Carried{Items: map[string]int{}}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	bf := files["bundle.json"]
	if bf == nil || bf.UncompressedSize64 > maxBundle {
		return rep, fmt.Errorf("%w: this is not an area carried from a gtd server (no bundle.json, or too large)", core.ErrInvalid)
	}
	rc, err := bf.Open()
	if err != nil {
		return rep, err
	}
	data, err := io.ReadAll(io.LimitReader(rc, maxBundle+1))
	rc.Close()
	if err != nil {
		return rep, err
	}
	var b Bundle
	if err := json.Unmarshal(data, &b); err != nil || b.V != core.Version || b.Area == "" || len(b.Items) == 0 {
		return rep, fmt.Errorf("%w: the bundle cannot be read by this version (%v)", core.ErrInvalid, err)
	}
	rep.Area, rep.Title, rep.Receipt = b.Area, b.Title, receipt(data)

	// The files first: a blob nobody refers to harms nothing.
	stored := map[string]bool{}
	put := func(atts []core.Attachment) error {
		for _, a := range atts {
			if stored[a.SHA256] {
				continue
			}
			f := files["blobs/"+a.SHA256]
			if f == nil || !core.ValidSHA256(a.SHA256) {
				return fmt.Errorf("%w: the bundle lacks the file %s (%s)", core.ErrInvalid, a.Name, a.SHA256)
			}
			r, err := f.Open()
			if err != nil {
				return err
			}
			_, _, err = putBlob(v.s.dir, r, a.SHA256)
			r.Close()
			if err != nil {
				return fmt.Errorf("file %s of the bundle: %w", a.Name, err)
			}
			stored[a.SHA256] = true
		}
		return nil
	}
	in := map[string]bool{}
	var people, places []string
	for _, it := range b.Items {
		if it == nil || it.ID == "" {
			return rep, fmt.Errorf("%w: the bundle holds an item without an id", core.ErrInvalid)
		}
		in[it.ID] = true
		if err := put(it.Attachments); err != nil {
			return rep, err
		}
		if who, ok := strings.CutPrefix(it.Context, "agenda:"); ok {
			people = append(people, who)
		} else if it.Context != "" {
			places = append(places, it.Context)
		}
	}
	threads := map[string][]*core.Comment{}
	for _, c := range b.Comments {
		if c == nil || !in[c.Item] {
			return rep, fmt.Errorf("%w: the bundle holds a comment on something that is not in it", core.ErrInvalid)
		}
		if err := put(c.Attachments); err != nil {
			return rep, err
		}
		threads[c.Item] = append(threads[c.Item], c)
	}
	rep.Comments, rep.Files = len(b.Comments), len(stored)

	// The agendas and places the actions are filed under have to exist here.
	st0, err := v.State(v.user)
	if err != nil {
		return rep, err
	}
	known := core.Contexts(st0, v.user)
	places = slices.DeleteFunc(places, func(c string) bool { return slices.Contains(known, c) })
	if err := v.s.know(v.user, people, places); err != nil {
		return rep, err
	}

	v.s.mu.RLock()
	dst := v.s.spaces[v.user]
	v.s.mu.RUnlock()
	if dst == nil {
		return rep, fmt.Errorf("%w: user %q has no personal space", core.ErrNotFound, v.user)
	}
	dst.wmu.Lock()
	defer dst.wmu.Unlock()
	batch := v.s.db.NewBatch()
	defer batch.Close()
	g := v.s.stage(dst, v.user)
	same := func(id string) string { return id }
	ts := v.s.Now()
	var ops []core.Op
	for _, it := range b.Items {
		rep.Items[it.Kind]++
		rep.IDs = append(rep.IDs, it.ID)
		there := core.Arrive(it, g.st, in, b.Area, b.User, same)
		ops = append(ops, core.Op{Via: "web", Type: core.OpMove, Item: it.ID, TS: ts,
			Payload: mustJSON(core.Move{From: "server:" + b.Server, Item: there, Comments: threads[it.ID], Whole: true})})
	}
	if err := v.s.stageOps(batch, g, v.user, ops, map[string]bool{}); err != nil {
		return rep, err
	}
	return rep, v.s.commit(batch, g)
}

// RemoveCarried takes away, in a space of the user's, the items with these
// IDs that are still there: what was carried to another server (to names
// it). They leave by move ops, so the space's log says where they went. What
// stays and referred to one of them lets go of it.
func (v *View) RemoveCarried(spaceID string, ids []string, to string) (int, error) {
	v.s.mu.RLock()
	sp, err := v.space(spaceID)
	v.s.mu.RUnlock()
	if err != nil {
		return 0, err
	}
	sp.wmu.Lock()
	defer sp.wmu.Unlock()
	batch := v.s.db.NewBatch()
	defer batch.Close()
	g := v.s.stage(sp, spaceID)
	leaving := map[string]bool{}
	var set []*core.Item
	for _, id := range ids {
		if it := g.st.Item(id); it != nil {
			leaving[id] = true
			set = append(set, it)
		}
	}
	if len(set) == 0 {
		return 0, nil
	}
	leaves := func(id string) bool { return leaving[id] }
	ts := v.s.Now()
	seen := map[string]bool{}
	var staying []*core.Item
	g.st.Each(func(x *core.Item) {
		if !leaving[x.ID] {
			staying = append(staying, x)
		}
	})
	sort.Slice(staying, func(i, j int) bool { return staying[i].ID < staying[j].ID })
	for _, x := range staying {
		var changes []core.FieldChange
		for _, f := range []struct {
			name string
			id   string
		}{{"project", x.Project}, {"parent", x.Parent}, {"area", x.Area}} {
			if leaves(f.id) {
				changes = append(changes, core.FieldChange{Field: f.name, Old: mustJSON(f.id)})
			}
		}
		for _, f := range []struct {
			name string
			ids  []string
		}{{"blocked_by", x.BlockedBy}, {"also_for", x.AlsoFor}, {"builds_on", x.BuildsOn}, {"more_areas", x.MoreAreas}} {
			if !slices.ContainsFunc(f.ids, leaves) {
				continue
			}
			c := core.FieldChange{Field: f.name, Old: mustJSON(f.ids)}
			if left := slices.DeleteFunc(slices.Clone(f.ids), leaves); len(left) > 0 {
				c.New = mustJSON(left)
			}
			changes = append(changes, c)
		}
		if len(changes) == 0 {
			continue
		}
		op := core.Op{Via: "web", Type: core.OpPatch, Item: x.ID, BaseRev: x.Rev, TS: ts, Changes: changes}
		if err := v.s.stageOps(batch, g, v.user, []core.Op{op}, seen); err != nil {
			return 0, err
		}
	}
	var leave []core.Op
	for _, it := range set {
		leave = append(leave, core.Op{Via: "web", Type: core.OpMove, Item: it.ID, TS: ts,
			Payload: mustJSON(core.Move{To: "server:" + to, Whole: true})})
	}
	if err := v.s.stageOps(batch, g, v.user, leave, seen); err != nil {
		return 0, err
	}
	return len(set), v.s.commit(batch, g)
}

// ReadBundle opens a bundle file that was uploaded.
func ReadBundle(data []byte) (*zip.Reader, error) {
	return zip.NewReader(bytes.NewReader(data), int64(len(data)))
}
