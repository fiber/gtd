package web

import (
	"context"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/store"
)

// wideEmbedder is the word embedder with vectors as long as the real
// model's (768), so that the index has its real size and scan time.
type wideEmbedder struct{}

func (wideEmbedder) Identity() string { return "wide:1" }
func (wideEmbedder) Close() error     { return nil }
func (wideEmbedder) Embed(_ context.Context, texts []string, _ embed.Task) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, 768)
		for _, w := range strings.Fields(strings.ToLower(t)) {
			h := fnv.New64a()
			h.Write([]byte(w))
			rng := rand.New(rand.NewPCG(h.Sum64(), 1))
			for range 24 { // each word touches a few dimensions
				v[rng.IntN(768)] += float32(rng.NormFloat64())
			}
		}
		var norm float64
		for _, x := range v {
			norm += float64(x) * float64(x)
		}
		for d := range v {
			v[d] /= float32(math.Sqrt(norm) + 1e-9)
		}
		out[i] = v
	}
	return out, nil
}

// TestScale measures search and the Notes list on a synthetic corpus. It
// runs only when asked: GTD_SCALE=20000 go test ./web -run TestScale -v
func TestScale(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("GTD_SCALE"))
	if n == 0 {
		t.Skip("set GTD_SCALE to the number of notes")
	}
	dir := t.TempDir()
	st0, err := store.Create(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err := st0.AddUser(core.User{ID: "robin", Name: "Robin", Lang: "en", PasswordHash: string(hash)}); err != nil {
		t.Fatal(err)
	}
	app0 := New(st0)
	srv0 := httptest.NewServer(app0.Handler())
	defer srv0.Close()
	s := &site{t, st0, app0, srv0.URL + Prefix}
	robin := s.login("robin")
	rng := rand.New(rand.NewPCG(1, 2))
	vocab := make([]string, 6000)
	for i := range vocab {
		b := make([]byte, 3+rng.IntN(8))
		for j := range b {
			b[j] = byte('a' + rng.IntN(26))
		}
		vocab[i] = string(b)
	}
	word := func() string { return vocab[int(math.Abs(rng.NormFloat64())*900)%len(vocab)] } // some words are common
	text := func(size int) string {
		var b strings.Builder
		for b.Len() < size {
			if rng.IntN(60) == 0 {
				b.WriteString("\n\n## " + word() + " " + word() + "\n\n")
			} else if rng.IntN(14) == 0 {
				b.WriteString(".\n\n")
			}
			b.WriteString(word() + " ")
		}
		return b.String()
	}
	start := time.Now()
	bytes := 0
	var ops []map[string]any
	for i := range n {
		size := int(1200 * math.Exp(rng.NormFloat64()*0.9)) // median 1.2 kB
		if i%150 == 0 {
			size = 20_000 + rng.IntN(150_000) // a few very long ones
		}
		body := text(size)
		bytes += len(body)
		ops = append(ops, map[string]any{"type": "create", "payload": map[string]any{"kind": "note", "title": "Note " + word() + " " + word() + " " + strconv.Itoa(i), "body": body}})
		if len(ops) == 50 || i == n-1 {
			robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": ops}, nil)
			ops = nil
		}
	}
	t.Logf("%d notes, %.1f MB of text, created in %v", n, float64(bytes)/1e6, time.Since(start).Round(time.Millisecond))

	timed := func(name, path string) {
		var times []time.Duration
		size := 0
		for range 9 {
			at := time.Now()
			_, body := robin.do("GET", path, nil, nil)
			times = append(times, time.Since(at))
			size = len(body)
		}
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		t.Logf("%-46s median %7.1f ms, worst %7.1f ms, %d kB", name, float64(times[4].Microseconds())/1000, float64(times[8].Microseconds())/1000, size/1000)
	}
	common, rare := vocab[3], vocab[2500]
	timed("word search, a common word", "/api/v1/search?phase=words&q="+common)
	timed("word search, two words", "/api/v1/search?phase=words&q="+common+"+"+vocab[40])
	timed("word search, a rare word", "/api/v1/search?phase=words&q="+rare)
	timed("notes list, first page", "/api/v1/notes")
	timed("notes list, page 100", "/api/v1/notes?offset=5000")
	timed("notes list, word filter", "/api/v1/notes?q="+common)

	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	svc := embed.New(s.st, wideEmbedder{})
	svc.SearchThreshold, svc.SuggestThreshold = 0, 0 // the test embedder's scores are low: let hits by meaning through
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	start = time.Now()
	svc.Start(ctx)
	s.srv.Embed = svc
	for {
		if st := svc.Status(); st.State == embed.StateOK && st.Queued == 0 && st.Vectors == n {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("index built with the test embedder in %v; heap grew by %.0f MB", time.Since(start).Round(time.Millisecond), float64(after.HeapAlloc-before.HeapAlloc)/1e6)

	timed("blended search, a common word", "/api/v1/search?q="+common)
	timed("blended search, two words", "/api/v1/search?q="+common+"+"+vocab[40])
	timed("blended search, a rare word", "/api/v1/search?q="+rare)
	timed("blended search, five words, none exact", "/api/v1/search?q="+strings.Join([]string{vocab[7], vocab[90], vocab[400], vocab[1200], "zzzz"}, "+"))
	var res SearchResult
	robin.ok("GET", "/api/v1/search?q="+rare, nil, &res)
	timed("similar to one note", "/api/v1/search?similar="+res.Hits[0].ID)
	timed("a note's page (related notes)", "/api/v1/items/"+res.Hits[0].ID)

	// Start again with the vectors on disk.
	cancel()
	time.Sleep(200 * time.Millisecond)
	s.st.Close()
	start = time.Now()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	opened := time.Since(start)
	svc = embed.New(st, wideEmbedder{})
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	start = time.Now()
	svc.Start(ctx2)
	for {
		if x := svc.Status(); x.State == embed.StateOK && x.Queued == 0 && x.Vectors == n {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("restart: store opened in %v, index ready from the cache in %v", opened.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
	cancel2()
	time.Sleep(200 * time.Millisecond)
	st.Close()
}
