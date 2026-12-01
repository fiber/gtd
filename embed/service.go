package embed

import (
	"context"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fiber/ai/cluster"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// States a similarity answer can be in. Anything but StateOK means "no
// similarity now": callers fall back, and say so.
const (
	StateOK       = "ok"
	StateOff      = "off"      // no embedder configured
	StateOffline  = "offline"  // the embedder does not answer
	StateBuilding = "building" // a space's vectors are being (re)built
)

type key struct{ space, id string }

// Service keeps one vector per item current in the background and answers
// similarity questions. All its methods work on a nil *Service and then
// report StateOff.
//
// Isolation (invariant 4): every question is asked through a store.View. Only
// the spaces that View lists are searched, and every hit is read back through
// the View before it is returned.
type Service struct {
	st  *store.Store
	emb Embedder

	// DupThreshold and SuggestThreshold are the config values of
	// similarity.dup_threshold and similarity.suggest_threshold.
	DupThreshold, SuggestThreshold float32
	// SearchThreshold is the lowest score a search hit by meaning may have.
	// A query and a document score lower against each other than two
	// documents do, so this is its own, lower value.
	SearchThreshold float32
	// Backoff is the first wait after an embedder error. It doubles up to a minute.
	Backoff time.Duration

	mu     sync.RWMutex
	spaces map[string]*index
	// passages holds, per space, one row per passage of every item whose text
	// was split (row id "<item>#<n>"). Search by meaning looks at them too, so
	// that one matching passage of a long document is found. npass is the
	// number of passage rows per item.
	passages map[string]*index
	npass    map[key]int
	hashes   map[key][32]byte
	building map[string]bool // spaces whose first build after start or reset is not finished
	loading  bool            // the stored vectors are being read: "building" for now
	identity string
	state    string
	lastErr  string

	qmu    sync.Mutex
	queue  []key
	queued map[key]bool
	wake   chan struct{}
	done   chan struct{} // closed when run has returned
}

// connector is implemented by adapters that must reach a server before their
// identity is known.
type connector interface {
	Connect(ctx context.Context) error
}

// New returns a service. Start runs it.
func New(st *store.Store, emb Embedder) *Service {
	return &Service{st: st, emb: emb, DupThreshold: 0.92, SuggestThreshold: 0.60, SearchThreshold: 0.30, Backoff: time.Second,
		spaces: map[string]*index{}, hashes: map[key][32]byte{}, building: map[string]bool{},
		state: StateOffline, queued: map[key]bool{}, wake: make(chan struct{}, 1)}
}

// Start loads the stored vectors, queues what is missing or stale, and embeds
// in the background until ctx ends. It returns at once: the UI never waits
// for embeddings (invariant 7).
func (s *Service) Start(ctx context.Context) {
	s.st.OnCommit = func(space string, items []*core.Item) {
		for _, it := range items {
			s.enqueue(key{space, it.ID})
		}
	}
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		s.run(ctx)
	}()
}

// Wait returns when the background work has ended, after the context given
// to Start is done. The store must not be closed before: the work reads it.
func (s *Service) Wait() {
	if s != nil && s.done != nil {
		<-s.done
	}
}

// prepare makes the stored vectors match the embedder's identity and queues
// every item whose vector is missing or stale.
func (s *Service) prepare(ctx context.Context) error {
	if c, ok := s.emb.(connector); ok {
		if err := c.Connect(ctx); err != nil {
			return err
		}
	}
	id := s.emb.Identity()
	stored := id + vectorLayout
	s.mu.RLock()
	same := s.identity == id
	s.mu.RUnlock()
	if same {
		return nil // reconnected to the same model
	}
	s.mu.Lock()
	s.loading = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.loading = false
		s.mu.Unlock()
	}()
	// The stored vectors are read, and every item's text compared with what
	// was embedded, without the lock: with many notes that takes seconds,
	// and nobody who asks for the status or searches may wait for it. Only
	// the worker calls prepare, so nothing else writes meanwhile.
	load := &Service{st: s.st, spaces: map[string]*index{}, passages: map[string]*index{}, npass: map[key]int{}, hashes: map[key][32]byte{}}
	building := map[string]bool{}
	if s.st.VectorIdentity() != stored {
		// Another model, another prompt set, or the first run: the old vectors
		// are not comparable with new ones. Drop them all.
		if err := s.st.ResetVectors(stored); err != nil {
			return err
		}
	} else {
		err := s.st.EachVector(func(space, itemID string, hash [32]byte, vec []float32, passages [][]float32) {
			load.setVectors(key{space, itemID}, hash, vec, passages)
		})
		if err != nil {
			return err
		}
	}
	// Reconcile with the items as they are now.
	var items []*core.Item
	s.st.EachItem(func(it *core.Item) { items = append(items, it) })
	wanted := map[key]bool{}
	var stale []key
	for _, it := range items {
		k := key{it.Space, it.ID}
		if it.State == core.StTrashed {
			continue
		}
		wanted[k] = true
		text := s.text(it)
		if hash, ok := load.hashes[k]; !ok || hash != Hash(text) {
			if !ok {
				building[it.Space] = true
			}
			stale = append(stale, k)
		}
	}
	for k := range load.hashes {
		if !wanted[k] {
			stale = append(stale, k) // trashed or gone: the worker removes the vector
		}
	}
	s.mu.Lock()
	s.spaces, s.passages, s.npass, s.hashes, s.building = load.spaces, load.passages, load.npass, load.hashes, building
	s.identity = id
	s.mu.Unlock()
	for _, k := range stale {
		s.enqueue(k)
	}
	return nil
}

// vectorLayout is part of the stored vectors' identity: it changes when the
// way texts are split or vectors are stored changes, so old ones are rebuilt.
//
// passages-2: a heading begins a new passage, and an item has up to 120
// passages instead of 16.
const vectorLayout = "|passages-2"

// setVectors replaces an item's rows in the indexes. vec == nil removes them.
// The caller holds s.mu.
func (s *Service) setVectors(k key, hash [32]byte, vec []float32, passages [][]float32) {
	px := s.passages[k.space]
	for n := range s.npass[k] {
		px.delete(k.id + "#" + strconv.Itoa(n))
	}
	delete(s.npass, k)
	if vec == nil {
		if x := s.spaces[k.space]; x != nil {
			x.delete(k.id)
		}
		delete(s.hashes, k)
		return
	}
	s.index(k.space).put(k.id, vec)
	s.hashes[k] = hash
	if len(passages) == 0 {
		return
	}
	if px == nil {
		px = newIndex()
		s.passages[k.space] = px
	}
	for n, p := range passages {
		px.put(k.id+"#"+strconv.Itoa(n), p)
	}
	s.npass[k] = len(passages)
}

func (s *Service) index(space string) *index {
	x := s.spaces[space]
	if x == nil {
		x = newIndex()
		s.spaces[space] = x
	}
	return x
}

func (s *Service) enqueue(k key) {
	s.qmu.Lock()
	if !s.queued[k] {
		s.queued[k] = true
		s.queue = append(s.queue, k)
	}
	s.qmu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// text builds an item's input text. Links resolve only inside the item's own
// space, so no text of another space leaks into a vector.
func (s *Service) text(it *core.Item) string {
	return Text(it, Resolver{
		Locked: func(it *core.Item) bool { return s.st.LockedItem(it) },
		Title: func(id string) string {
			if x := s.st.ItemOf(it.Space, id); x != nil {
				return x.Title
			}
			return ""
		},
		UserName: func(id string) string {
			if u := s.st.User(id); u != nil {
				return u.Name
			}
			return ""
		},
		PDFText: func(sha string) string {
			t, _ := s.st.PDFText(sha)
			return t
		},
	})
}

const batchItems = 8

func (s *Service) run(ctx context.Context) {
	wait := s.Backoff
	fail := func(err error) bool { // reports whether to go on
		s.mu.Lock()
		s.state, s.lastErr = StateOffline, err.Error()
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
		return true
	}
	prepared := false
	for {
		if !prepared {
			if err := s.prepare(ctx); err != nil {
				if !fail(err) {
					return
				}
				continue
			}
			prepared = true
		}
		batch := s.take()
		if len(batch) == 0 {
			s.mu.Lock()
			s.state, s.lastErr = StateOK, ""
			s.building = map[string]bool{}
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			}
			continue
		}
		if err := s.embed(ctx, batch); err != nil {
			s.putBack(batch)
			if ctx.Err() != nil {
				return
			}
			// The server may have come back with another model: check again.
			if _, ok := s.emb.(connector); ok {
				prepared = false
			}
			if !fail(err) {
				return
			}
			continue
		}
		wait = s.Backoff
		s.mu.Lock()
		s.state, s.lastErr = StateOK, ""
		s.mu.Unlock()
	}
}

func (s *Service) take() []key {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	n := min(batchItems, len(s.queue))
	batch := append([]key(nil), s.queue[:n]...)
	s.queue = s.queue[n:]
	for _, k := range batch {
		delete(s.queued, k)
	}
	return batch
}

func (s *Service) putBack(batch []key) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	var keep []key
	for _, k := range batch {
		if !s.queued[k] {
			s.queued[k] = true
			keep = append(keep, k)
		}
	}
	s.queue = append(keep, s.queue...)
}

// embed brings the vectors of a batch of items up to date.
func (s *Service) embed(ctx context.Context, batch []key) error {
	type job struct {
		k      key
		hash   [32]byte
		chunks int
	}
	var jobs []job
	var texts []string
	for _, k := range batch {
		it := s.st.ItemOf(k.space, k.id)
		if it == nil || it.State == core.StTrashed {
			s.mu.Lock()
			s.setVectors(k, [32]byte{}, nil, nil)
			s.mu.Unlock()
			s.st.DeleteVector(k.space, k.id)
			continue
		}
		s.extractPDFs(ctx, it)
		text := s.text(it)
		hash := Hash(text)
		s.mu.RLock()
		same := s.hashes[k] == hash
		s.mu.RUnlock()
		if same {
			continue // the same input was embedded before
		}
		chunks := Chunks(text)
		jobs = append(jobs, job{k, hash, len(chunks)})
		texts = append(texts, chunks...)
	}
	if len(texts) == 0 {
		return nil
	}
	ectx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	vecs, err := s.emb.Embed(ectx, texts, Document)
	if err != nil {
		return err
	}
	at := 0
	for _, j := range jobs {
		passages := vecs[at : at+j.chunks]
		at += j.chunks
		vec := Mean(passages)
		if j.chunks == 1 {
			passages = nil // the item's vector is its only passage
		}
		if err := s.st.PutVector(j.k.space, j.k.id, j.hash, vec, passages); err != nil {
			return err
		}
		s.mu.Lock()
		s.setVectors(j.k, j.hash, vec, passages)
		s.mu.Unlock()
	}
	return nil
}

// extractPDFs runs pdftotext, if it is installed, on PDF attachments that have
// no cached text yet. The result (possibly empty) is cached by blob hash.
func (s *Service) extractPDFs(ctx context.Context, it *core.Item) {
	for _, a := range it.Attachments {
		if a.MIME != "application/pdf" && !strings.HasSuffix(strings.ToLower(a.Name), ".pdf") {
			continue
		}
		if _, ok := s.st.PDFText(a.SHA256); ok {
			continue
		}
		text := ""
		if path, err := exec.LookPath("pdftotext"); err == nil {
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			out, err := exec.CommandContext(cctx, path, "-q", "-l", "50", s.st.BlobPath(a.SHA256), "-").Output()
			cancel()
			if err == nil {
				text = strings.TrimSpace(string(out))
				if len(text) > 200_000 {
					text = text[:200_000]
				}
			}
		}
		s.st.PutPDFText(a.SHA256, text)
	}
}

// Status is what the "AI: idle / 12 queued / offline" indicator shows.
type Status struct {
	State    string `json:"state"` // off | ok | offline | building
	Queued   int    `json:"queued"`
	Vectors  int    `json:"vectors"`
	Error    string `json:"error,omitempty"`
	Identity string `json:"identity,omitempty"`
}

func (s *Service) Status() Status {
	if s == nil {
		return Status{State: StateOff}
	}
	s.qmu.Lock()
	queued := len(s.queue)
	s.qmu.Unlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Status{State: s.state, Queued: queued, Error: s.lastErr, Identity: s.identity}
	for _, x := range s.spaces {
		st.Vectors += len(x.ids)
	}
	if st.State == StateOK && len(s.building) > 0 || s.loading {
		st.State = StateBuilding
	}
	return st
}

// Reindex drops every vector and embeds everything again.
func (s *Service) Reindex() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.identity == "" {
		return nil // nothing built yet: prepare will do it
	}
	if err := s.st.ResetVectors(s.identity + vectorLayout); err != nil {
		return err
	}
	s.spaces, s.hashes, s.building = map[string]*index{}, map[key][32]byte{}, map[string]bool{}
	s.passages, s.npass = map[string]*index{}, map[key]int{}
	s.st.EachItem(func(it *core.Item) {
		if it.State != core.StTrashed {
			s.building[it.Space] = true
			s.enqueue(key{it.Space, it.ID})
		}
	})
	return nil
}

// Result is the answer to a similarity question.
type Result struct {
	State string `json:"state"`
	Hits  []Hit  `json:"hits"`
}

// usable says whether the service can answer at all right now.
func (s *Service) usable() string {
	if s == nil {
		return StateOff
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.loading {
		return StateBuilding
	}
	if s.identity == "" {
		return StateOffline
	}
	return StateOK
}

// similar finds the k items nearest to vec in the spaces of the view.
// keep filters by item (it may be nil). A space that is still being built is
// not searched, and the answer then says "building": a partial index is not
// ranked (AI_CONTRACT §2.1).
//
// With passages set, an item scores as its best passage if that is higher
// than the score of the item as a whole.
//
// more are further vectors of the same question (passages of the item asked
// about): an item then scores as the best of all of them.
func (s *Service) similar(v *store.View, vec []float32, k int, exclude key, keep func(*core.Item) bool, passages bool, more ...[]float32) Result {
	res := Result{State: s.usable(), Hits: []Hit{}}
	if res.State != StateOK || vec == nil {
		return res
	}
	var all []Hit
	s.mu.RLock()
	for _, sp := range v.Spaces() {
		if s.building[sp.ID] {
			res.State = StateBuilding
			continue
		}
		x := s.spaces[sp.ID]
		if x == nil {
			continue
		}
		scores := x.scores(vec)
		// nearest[i] is the passage of row i that scored best, and how well:
		// it is what the reader is shown, also where the item as a whole
		// scored higher still.
		nearest, nearScore := make([]int, len(scores)), make([]float32, len(scores))
		for i := range nearScore {
			nearScore[i] = -2
		}
		px := s.passages[sp.ID]
		for qi, q := range append([][]float32{vec}, more...) {
			if q == nil {
				continue
			}
			if qi > 0 {
				for i, score := range x.scores(q) {
					scores[i] = max(scores[i], score)
				}
			}
			if !passages || px == nil {
				continue
			}
			for i, score := range px.scores(q) {
				id, n, _ := strings.Cut(px.ids[i], "#")
				at, ok := x.pos[id]
				if !ok {
					continue
				}
				if score > nearScore[at] {
					nearScore[at] = score
					nearest[at], _ = strconv.Atoi(n)
				}
				scores[at] = max(scores[at], score)
			}
		}
		for i, score := range scores {
			all = append(all, Hit{Space: sp.ID, ID: x.ids[i], Score: score, Passage: nearest[i]})
		}
	}
	s.mu.RUnlock()
	// Read candidates back through the view, best first, until k are kept.
	// Usually the first k+32 are enough; only if the filters reject them all
	// is the whole list ranked.
	for _, n := range []int{k + 32, len(all)} {
		res.Hits = res.Hits[:0]
		for _, h := range best(all, n) {
			if len(res.Hits) == k {
				break
			}
			if (key{h.Space, h.ID}) == exclude {
				continue
			}
			it, err := v.Item(h.Space, h.ID)
			if err != nil || it.State == core.StTrashed || keep != nil && !keep(it) {
				continue
			}
			res.Hits = append(res.Hits, h)
		}
		if len(res.Hits) == k || n >= len(all) {
			break
		}
	}
	return res
}

func better(a, b Hit) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	return a.ID < b.ID
}

// best returns the n best hits in order, without sorting the rest.
func best(all []Hit, n int) []Hit {
	if n >= len(all) {
		out := append([]Hit(nil), all...)
		sort.Slice(out, func(i, j int) bool { return better(out[i], out[j]) })
		return out
	}
	out := make([]Hit, 0, n+1)
	for _, h := range all {
		if len(out) == n && !better(h, out[n-1]) {
			continue
		}
		i := sort.Search(len(out), func(i int) bool { return better(h, out[i]) })
		out = append(out, Hit{})
		copy(out[i+1:], out[i:])
		out[i] = h
		if len(out) > n {
			out = out[:n]
		}
	}
	return out
}

func (s *Service) vector(space, id string) []float32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if x := s.spaces[space]; x != nil {
		if vec := x.vector(id); vec != nil {
			return append([]float32(nil), vec...)
		}
	}
	return nil
}

// SimilarTo returns the items most similar to one item of the view.
func (s *Service) SimilarTo(v *store.View, it *core.Item, k int, keep func(*core.Item) bool) Result {
	if s == nil {
		return Result{State: StateOff, Hits: []Hit{}}
	}
	if _, err := v.Item(it.Space, it.ID); err != nil {
		return Result{State: StateOK, Hits: []Hit{}}
	}
	return s.similar(v, s.vector(it.Space, it.ID), k, key{it.Space, it.ID}, keep, false)
}

// LikeItem returns the items with a passage most like the item or one of
// its passages: the best pair decides, and the hit names the other item's
// passage. The item as a whole and up to likePassages of its passages are
// each compared with every item and every passage of the view.
func (s *Service) LikeItem(v *store.View, it *core.Item, k int, keep func(*core.Item) bool) Result {
	if s == nil {
		return Result{State: StateOff, Hits: []Hit{}}
	}
	if _, err := v.Item(it.Space, it.ID); err != nil {
		return Result{State: StateOK, Hits: []Hit{}}
	}
	return s.similar(v, s.vector(it.Space, it.ID), k, key{it.Space, it.ID}, keep, true, s.somePassages(it.Space, it.ID)...)
}

// InProcess says whether texts are embedded inside this process: nothing
// leaves it then. Any other embedder is a service somewhere else.
func (s *Service) InProcess() bool {
	if s == nil {
		return true
	}
	_, ok := s.emb.(*Internal)
	return ok
}

// likePassages is how many of a long item's own passages are asked about
// when looking for what is like it, spread evenly over the item. Every one
// is a scan of all passages, so the number is small.
const likePassages = 4

func (s *Service) somePassages(space, id string) [][]float32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, px := s.npass[key{space, id}], s.passages[space]
	if n == 0 || px == nil {
		return nil
	}
	var out [][]float32
	take := min(n, likePassages)
	for i := range take {
		if vec := px.vector(id + "#" + strconv.Itoa(i*n/take)); vec != nil {
			out = append(out, append([]float32(nil), vec...))
		}
	}
	return out
}

// Passage returns passage n of an item as it was embedded: plain text,
// markup removed. "" if the item has no such passage (it changed since).
func (s *Service) Passage(it *core.Item, n int) string {
	if s == nil || it == nil {
		return ""
	}
	chunks := Chunks(s.text(it))
	if n < 0 || n >= len(chunks) {
		return ""
	}
	return chunks[n]
}

// Like embeds a text of the user's (a selection in a note) as a document
// and returns the items with the nearest passages. The excluded item is the
// one the text was taken from. The floor is the one of a search, not the
// one of an unasked suggestion: the user asked.
func (s *Service) Like(ctx context.Context, v *store.View, text string, k int, excludeSpace, excludeID string) Result {
	if s == nil {
		return Result{State: StateOff, Hits: []Hit{}}
	}
	if state := s.usable(); state != StateOK {
		return Result{State: state, Hits: []Hit{}}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	vecs, err := s.emb.Embed(ctx, []string{text}, Document)
	if err != nil || len(vecs) != 1 {
		return Result{State: StateOffline, Hits: []Hit{}}
	}
	res := s.similar(v, vecs[0], k, key{excludeSpace, excludeID}, nil, true)
	for i, h := range res.Hits {
		if h.Score < s.SearchThreshold {
			res.Hits = res.Hits[:i]
			break
		}
	}
	return res
}

// Search embeds a query and returns the nearest items. It gives the embedder
// two seconds: search must not wait for a slow model.
//
// keep, if given, says which items are wanted.
func (s *Service) Search(ctx context.Context, v *store.View, query string, k int, keep func(*core.Item) bool) Result {
	if state := s.usable(); state != StateOK {
		return Result{State: state, Hits: []Hit{}}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	vecs, err := s.emb.Embed(ctx, []string{query}, Query)
	if err != nil || len(vecs) != 1 {
		// A model that is busy embedding the notes does not answer in time
		// either: that is "building", not "offline". An embedder known to be
		// down is offline, whatever waits in the queue.
		if st := s.Status(); st.State != StateOffline && (st.State == StateBuilding || st.Queued > 0) {
			return Result{State: StateBuilding, Hits: []Hit{}}
		}
		return Result{State: StateOffline, Hits: []Hit{}}
	}
	// Every kind is searched, captures in the inbox included: search is for
	// finding things, wherever they are.
	res := s.similar(v, vecs[0], k, key{}, keep, true)
	for i, h := range res.Hits { // best first: cut at the floor
		if h.Score < s.SearchThreshold {
			res.Hits = res.Hits[:i]
			break
		}
	}
	return res
}

// projectVectors returns, for every open project of a space, the unit mean of
// its own vector and the vectors of the notes and actions directly in it
// (AI_CONTRACT §2.4).
func (s *Service) projectVectors(v *store.View, space string) map[string][]float32 {
	items, err := v.Items(space, func(it *core.Item) bool { return it.State != core.StTrashed })
	if err != nil {
		return nil
	}
	members := map[string][][]float32{}
	s.mu.RLock()
	x := s.spaces[space]
	if x == nil || s.building[space] {
		s.mu.RUnlock()
		return nil
	}
	for _, it := range items {
		vec := x.vector(it.ID)
		if vec == nil {
			continue
		}
		switch {
		case it.Kind == core.KindProject && (it.State == core.StActive || it.State == core.StSomeday):
			members[it.ID] = append(members[it.ID], vec)
		case it.Project != "" && (it.Kind == core.KindNote || it.Kind == core.KindAction):
			members[it.Project] = append(members[it.Project], vec)
		}
	}
	out := map[string][]float32{}
	for _, it := range items {
		if it.Kind == core.KindProject && (it.State == core.StActive || it.State == core.StSomeday) && len(members[it.ID]) > 0 {
			out[it.ID] = Mean(members[it.ID])
		}
	}
	s.mu.RUnlock()
	return out
}

// Projects suggests up to k open projects of the item's space for an item,
// nearest first.
func (s *Service) Projects(v *store.View, it *core.Item, k int) []Hit {
	if s.usable() != StateOK {
		return nil
	}
	vec := s.vector(it.Space, it.ID)
	if vec == nil {
		return nil
	}
	var hits []Hit
	for id, pv := range s.projectVectors(v, it.Space) {
		if id != it.ID {
			hits = append(hits, Hit{Space: it.Space, ID: id, Score: cluster.Cosine(vec, pv)})
		}
	}
	return topK(hits, k)
}

// BelongHere returns up to k notes of the project's space that are unsorted or
// in no project and are close to the project ("might belong here", SPEC §5.5).
func (s *Service) BelongHere(v *store.View, project *core.Item, k int) []Hit {
	if s.usable() != StateOK {
		return nil
	}
	pv := s.projectVectors(v, project.Space)[project.ID]
	if pv == nil {
		return nil
	}
	notes, err := v.Items(project.Space, func(it *core.Item) bool {
		return it.Kind == core.KindNote && it.State != core.StTrashed && it.State != core.StArchived && (it.State == core.StUnsorted || it.Project == "")
	})
	if err != nil {
		return nil
	}
	var hits []Hit
	for _, n := range notes {
		if vec := s.vector(n.Space, n.ID); vec != nil {
			if score := cluster.Cosine(pv, vec); score >= s.SuggestThreshold {
				hits = append(hits, Hit{Space: n.Space, ID: n.ID, Score: score})
			}
		}
	}
	return topK(hits, k)
}
