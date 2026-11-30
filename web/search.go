package web

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web/find"
	"github.com/fiber/gtd/web/structure"
)

// Search: one list of what has the words typed and what is close to them in
// meaning (SPEC §5.9). The ranking and the snippets are pure functions in
// web/find; this file reads the items through the user's View and applies
// what must not be shown.

const (
	// searchMax is how many hits one answer lists; Total says how many there are.
	searchMax = 100
	// searchMeaning is how many hits by meaning are asked for before the
	// floor of find.Blend.
	searchMeaning = 60
	// searchArchiveMax bounds "Archive all n notes found".
	searchArchiveMax = 500
	// likeMax is how many passages "Find similar" lists, and likeTextMax how
	// long a selection may be.
	likeMax     = 12
	likeTextMax = 2000
)

type Hit struct {
	ID    string `json:"id"`
	Space string `json:"space"`
	Kind  string `json:"kind"`
	State string `json:"state"`
	Title string `json:"title"`
	Rev   uint64 `json:"rev"` // for acting on a hit from the list
	// Created is when it was written: for an imported note the date it had
	// in the vault, not the day of the import. Old text should look old.
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// Similar marks a hit found by meaning only, not by the words typed.
	Similar bool `json:"similar,omitempty"`
	// Match says where the words typed are: "title" or "text". Empty for a
	// hit by meaning only.
	Match string `json:"match,omitempty"`
	// Veil: not for other eyes; the Privacy switch shows a placeholder.
	Veil  bool    `json:"veil,omitempty"`
	Score float32 `json:"score,omitempty"`
	// Where it lives.
	ProjectTitle string `json:"project_title,omitempty"`
	AreaTitle    string `json:"area_title,omitempty"`
	SpaceName    string `json:"space_name,omitempty"`
	Confidential bool   `json:"confidential,omitempty"`
	// Snippet is the place that matched, as plain text in pieces (the words
	// typed are marked), and At where in the body it is (a byte offset):
	// the item's page asks which block that is (blockAt) and scrolls there.
	// Neither for a confidential note.
	Snippet []find.Seg `json:"snippet,omitempty"`
	At      *int       `json:"at,omitempty"`
}

// noteRef names a note for "Archive all".
type noteRef struct {
	ID    string `json:"id"`
	Rev   uint64 `json:"rev"`
	State string `json:"state"`
}

// SearchResult is the answer of /search. Semantic says whether hits by
// meaning are in the list: when it is not "ok", the list is by words only,
// and the client says so ("pending": this was the quick first answer).
type SearchResult struct {
	Hits     []Hit  `json:"hits"`
	Total    int    `json:"total"` // hits before the list was cut to searchMax
	Semantic string `json:"semantic"`
	// ByWords and ByMeaning say how the hits were found: how many have the
	// words typed, and how many more are only close in meaning. Counts are
	// those that have the words, by kind, whatever kind is being shown: for
	// the numbers on the kind filter.
	ByWords   int            `json:"by_words"`
	ByMeaning int            `json:"by_meaning"`
	Counts    map[string]int `json:"counts"`
	// Grouped: the list is in groups by kind (projects, actions, the rest,
	// notes), each best first. Not with one kind chosen or by date.
	Grouped bool `json:"grouped,omitempty"`
	// Open are the notes that have the words and are not put away yet, for
	// "Archive all" (at most searchArchiveMax).
	Open []noteRef `json:"open"`
	// Sources are the document sources among the user's notes, for the filter.
	Sources []string `json:"sources"`
	// SimilarTo: the list is what is like this item, not what was typed.
	SimilarTo *Named `json:"similar_to,omitempty"`
	// People and Events are found by the words typed, among what is the
	// user's own: the people gtd knows and their contacts, and the
	// appointments of their calendars (search_more.go).
	People []PersonHit `json:"people"`
	Events []dayEvent  `json:"events"`
	// Locked: the user has a PIN and has not unlocked: confidential notes
	// were searched by title only.
	Locked bool `json:"locked,omitempty"`
}

// noSnippet says whether nothing of an item's text may be quoted in a list:
// a confidential note's never is, unlocked or not.
func noSnippet(st *core.State, it *core.Item) bool {
	return it.Confidential || core.Locked(st, it)
}

// wordSnippet is the place in an item's body where most of the words occur,
// or the beginning of the body if they are elsewhere (the title, a field,
// an attached PDF).
func wordSnippet(st *core.State, it *core.Item, words []string) ([]find.Seg, *int) {
	if noSnippet(st, it) {
		return nil, nil
	}
	off, ok := find.Place(it.Body, words)
	segs := find.Snippet(it.Body, off, words, find.SnippetLen)
	if !ok || segs == nil {
		return segs, nil
	}
	return segs, &off
}

// passageSnippet is passage n of an item (as it was embedded) found again in
// its body. A passage that is not in the body (the text of an attached PDF,
// field values) is quoted as it is and has no place.
func (s *Server) passageSnippet(st *core.State, it *core.Item, n int, words []string) ([]find.Seg, *int) {
	if noSnippet(st, it) {
		return nil, nil
	}
	passage := s.Embed.Passage(it, n)
	if off, ok := find.Locate(it.Body, passage); ok {
		return find.Snippet(it.Body, off, words, find.SnippetLen), &off
	}
	if n == 0 { // the first passage begins with the title: the body from its start
		return find.Snippet(it.Body, 0, words, find.SnippetLen), nil
	}
	return find.Snippet(passage, 0, words, find.SnippetLen), nil
}

func (s *Server) hitOf(st *core.State, it *core.Item) Hit {
	h := Hit{ID: it.ID, Space: it.Space, Kind: it.Kind, State: it.State, Title: it.Title, Rev: it.Rev, Created: it.Created, Updated: it.Updated,
		ProjectTitle: title(st, it.Project), AreaTitle: title(st, it.Area), SpaceName: st.Space.Name, Confidential: it.Confidential}
	// "Not for other eyes", which the Privacy switch hides: everything that
	// is not marked for cloud AI, and every confidential note.
	h.Veil = it.Confidential || core.Effective(st, it).Tier != core.RestrictOpen
	return h
}

// search answers GET /search.
//
//	q         what was typed
//	phase     "words": do not wait for the query's vector; the answer has the
//	          hits by words, and the client asks again without it
//	similar   an item: list what is like it, instead of what was typed
//	archived  "0" leaves out archived notes
//	kind      note | action | project
//	space     one space
//	source    notes of one document source
//	sort      "new": newest written first, in one list
//	group     "1": in groups by kind (the page asks for it; an assistant gets one list, best first)
func (s *Server) search(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	p := r.URL.Query()
	q := strings.TrimSpace(p.Get("q"))
	if len(q) > 500 {
		return fmt.Errorf("%w: a search has up to 500 characters", core.ErrInvalid)
	}
	words := strings.Fields(strings.ToLower(q))
	// anyKind: what the filters leave, whatever its kind (for the counts).
	anyKind := func(it *core.Item) bool {
		switch {
		case p.Get("archived") == "0" && it.State == core.StArchived,
			p.Get("space") != "" && it.Space != p.Get("space"),
			p.Get("source") != "" && (it.Tracked == nil || it.Tracked.Source != p.Get("source")):
			return false
		}
		return true
	}
	keep := func(it *core.Item) bool {
		return anyKind(it) && (p.Get("kind") == "" || it.Kind == p.Get("kind"))
	}
	res := SearchResult{Hits: []Hit{}, Open: []noteRef{}, Sources: s.noteSources(v), Semantic: "pending", Counts: map[string]int{}}
	// Someone who has unlocked their confidential notes searches in their
	// text too; everyone and everything else finds them by title only.
	open := s.notesOpen(r)
	res.Locked = !open && a.cookie && s.hasPIN(a.user)

	items := map[string]*core.Item{}
	passage := map[string]int{}
	class := map[string]int{} // how well each hit by words matches (find.WordClass)
	var byWords []find.Word
	var byMeaning []find.Meaning
	if id := p.Get("similar"); id != "" {
		it, err := v.Find(id)
		if err != nil {
			return err
		}
		res.SimilarTo = &Named{it.ID, it.Title, it.State, it.Owner, it.Kind}
		words = nil
		sem := s.Embed.LikeItem(v, it, searchMeaning, keep)
		res.Semantic = sem.State
		for _, h := range sem.Hits {
			if h.Score < s.Embed.SuggestThreshold {
				break // best first: the rest is not like it
			}
			byMeaning = append(byMeaning, find.Meaning{ID: h.ID, Score: h.Score})
			passage[h.ID] = h.Passage
		}
	} else {
		found := v.Grep(q, open)
		var kept []*core.Item
		for _, m := range found {
			if anyKind(m.Item) {
				res.Counts[m.Kind]++
			}
			if !keep(m.Item) {
				continue
			}
			class[m.ID] = find.WordClass(words, m.Title, m.Phrase)
			kept = append(kept, m.Item)
		}
		// By words: the better kind of match first, then what changed last.
		sort.Slice(kept, func(i, j int) bool {
			a, b := kept[i], kept[j]
			if class[a.ID] != class[b.ID] {
				return class[a.ID] < class[b.ID]
			}
			if !a.Updated.Equal(b.Updated) {
				return a.Updated.After(b.Updated)
			}
			return a.ID < b.ID
		})
		for _, it := range kept {
			items[it.ID] = it
			byWords = append(byWords, find.Word{ID: it.ID, Class: class[it.ID]})
			if it.Kind == core.KindNote && (it.State == core.StUnsorted || it.State == core.StFiled) && len(res.Open) < searchArchiveMax {
				res.Open = append(res.Open, noteRef{it.ID, it.Rev, it.State})
			}
		}
		res.People, res.Events = s.searchMore(v, a.user, q)
		switch {
		case p.Get("phase") == "words":
			// The quick answer. If there will be no second one, say why.
			if state := s.Embed.Status().State; state == embed.StateOff || state == embed.StateOffline {
				res.Semantic = state
			}
		case q != "":
			sem := s.Embed.Search(r.Context(), v, q, searchMeaning, keep)
			res.Semantic = sem.State
			for _, h := range sem.Hits {
				byMeaning = append(byMeaning, find.Meaning{ID: h.ID, Score: h.Score})
				passage[h.ID] = h.Passage
			}
		}
	}
	if res.People == nil {
		res.People, res.Events = []PersonHit{}, []dayEvent{}
	}
	ranked := find.Blend(byWords, byMeaning)
	state := stateCache(v)
	// Every hit's item, before the list is ordered and cut: a hit by
	// meaning is read through the view.
	ranked = slices.DeleteFunc(ranked, func(x find.Ranked) bool {
		if items[x.ID] == nil {
			it, err := v.Find(x.ID)
			if err != nil || state(it.Space) == nil {
				return true
			}
			items[x.ID] = it
		}
		if x.ByMeaning {
			res.ByMeaning++
		} else {
			res.ByWords++
		}
		return false
	})
	switch {
	case p.Get("sort") == "new":
		sort.SliceStable(ranked, func(i, j int) bool { return items[ranked[i].ID].Created.After(items[ranked[j].ID].Created) })
	case p.Get("group") == "1" && p.Get("kind") == "" && p.Get("similar") == "":
		// What one does comes before what one has written down: with
		// thousands of notes, the few actions and projects must not drown.
		group := func(x find.Ranked) int {
			switch items[x.ID].Kind {
			case core.KindProject:
				return 0
			case core.KindAction:
				return 1
			case core.KindNote:
				return 3
			}
			return 2
		}
		sort.SliceStable(ranked, func(i, j int) bool { return group(ranked[i]) < group(ranked[j]) })
		res.Grouped = true
	}
	res.Total = len(ranked)
	for _, x := range ranked[:min(len(ranked), searchMax)] {
		it := items[x.ID]
		st := state(it.Space)
		h := s.hitOf(st, it)
		if x.ByMeaning {
			h.Similar = true
			h.Snippet, h.At = s.passageSnippet(st, it, passage[it.ID], words)
		} else {
			h.Snippet, h.At = wordSnippet(st, it, words)
			if h.Match = "text"; class[it.ID] <= find.TitleWords {
				h.Match = "title"
			}
		}
		if x.MeaningRank > 0 {
			h.Score = byMeaning[x.MeaningRank-1].Score
		}
		res.Hits = append(res.Hits, h)
	}
	return reply(w, res)
}

// stateCache returns a space's state, read once per request: a snapshot of
// a large space is not free. nil for a space the user is not in.
func stateCache(v *store.View) func(space string) *core.State {
	states := map[string]*core.State{}
	return func(space string) *core.State {
		st, ok := states[space]
		if !ok {
			st, _ = v.State(space)
			states[space] = st
		}
		return st
	}
}

// blockAt says which block of an item's rendered body holds a byte offset
// of its text: where a hit's page scrolls to.
//
//	GET /items/{id}/block?at=<offset>
func (s *Server) blockAt(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	at, err := strconv.Atoi(r.URL.Query().Get("at"))
	if err != nil || at < 0 || at > len(it.Body) {
		return fmt.Errorf("%w: at must be an offset into the text of item %s (0 to %d)", core.ErrInvalid, it.ID, len(it.Body))
	}
	if s.veiled(r, v, it) {
		return errNoteLocked
	}
	return reply(w, map[string]int{"block": blockOf(it.Body, at)})
}

// noteSources lists the document sources the user's notes follow.
func (s *Server) noteSources(v *store.View) []string {
	sources := []string{}
	for _, sp := range v.Spaces() {
		st, err := v.State(sp.ID)
		if err != nil {
			continue
		}
		st.Each(func(it *core.Item) {
			if it.Kind == core.KindNote && it.State != core.StTrashed && it.Tracked != nil && !slices.Contains(sources, it.Tracked.Source) {
				sources = append(sources, it.Tracked.Source)
			}
		})
	}
	sort.Strings(sources)
	return sources
}

// likeHit is a passage close to a text the user selected.
type likeHit struct {
	Hit
	Written string `json:"written"`
	// Linked: the note the selection is from links to it already.
	Linked bool `json:"linked,omitempty"`
}

// like finds the passages closest to a text selected in an item.
//
//	POST /like {text, from}
//
// The text is embedded as a document. With an embedder outside this process
// that is text leaving. The embedding service has no notion of where its
// provider runs (items are indexed there whatever their tier, a known
// limit), so a configured embedder counts as an AI on our own machines: a
// selection from an item marked "no AI" or "private" is refused, and so is
// one from a locked item, whose text is never embedded.
func (s *Server) like(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Text string `json:"text"`
		From string `json:"from"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	text := strings.TrimSpace(in.Text)
	if n := len([]rune(text)); n < 3 || n > likeTextMax {
		return fmt.Errorf("%w: a selection to find similar passages for has 3 to %d characters, this one has %d", core.ErrInvalid, likeTextMax, n)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	from, err := v.Find(in.From)
	if err != nil {
		return err
	}
	st, err := v.State(from.Space)
	if err != nil {
		return err
	}
	if !s.Embed.InProcess() {
		if core.Locked(st, from) {
			return errNoteLocked
		}
		if err := gate(st, from, core.ExitLocalAI); err != nil {
			return err
		}
	}
	sem := s.Embed.Like(r.Context(), v, text, likeMax, from.Space, from.ID)
	linked := structure.LinksTo(from.Body)
	state := stateCache(v)
	out := []likeHit{}
	for _, h := range sem.Hits {
		it, err := v.Item(h.Space, h.ID)
		if err != nil {
			continue
		}
		xs := state(it.Space)
		if xs == nil {
			continue
		}
		lh := likeHit{Hit: s.hitOf(xs, it), Written: it.Created.Format(time.DateOnly), Linked: slices.Contains(linked, it.ID)}
		lh.Score = h.Score
		lh.Snippet, lh.At = s.passageSnippet(xs, it, h.Passage, nil)
		out = append(out, lh)
	}
	return reply(w, map[string]any{"state": sem.State, "hits": out})
}
