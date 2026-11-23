package embed

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// blobs makes n unit vectors of dim dimensions around k centres.
func blobs(n, dim, k int, seed uint64) (data []float32, truth []int) {
	rng := rand.New(rand.NewPCG(seed, 7))
	centres := make([][]float64, k)
	for c := range centres {
		centres[c] = make([]float64, dim)
		for d := range centres[c] {
			centres[c][d] = rng.NormFloat64()
		}
	}
	for i := 0; i < n; i++ {
		c := i % k
		v := make([]float64, dim)
		var norm float64
		for d := range v {
			v[d] = centres[c][d] + 0.25*rng.NormFloat64()
			norm += v[d] * v[d]
		}
		for d := range v {
			data = append(data, float32(v[d]/math.Sqrt(norm)))
		}
		truth = append(truth, c)
	}
	return data, truth
}

// TestLayout: the same vectors give the same picture; everything lies on
// the unit square; what belongs together lies together; nothing lies on
// top of something else.
func TestLayout(t *testing.T) {
	const n, dim, k = 150, 32, 3
	data, truth := blobs(n, dim, k, 1)
	assign, near, groups := group(data, n, dim)
	if len(groups) < 2 || len(assign) != n || len(near) != n {
		t.Fatalf("%d groups for three blobs", len(groups))
	}
	// The groups found follow the blobs: most rows of a blob share a group.
	for c := 0; c < k; c++ {
		seen := map[int]int{}
		for i := range truth {
			if truth[i] == c {
				seen[assign[i]]++
			}
		}
		best := 0
		for _, m := range seen {
			best = max(best, m)
		}
		if best < n/k/4 {
			t.Errorf("blob %d is spread over groups: %v", c, seen)
		}
	}
	a := Layout(data, n, dim, assign)
	b := Layout(data, n, dim, assign)
	var within, between float64
	var nw, nb int
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("not deterministic at %d: %v %v", i, a[i], b[i])
		}
		if a[i][0] < 0 || a[i][0] > 1 || a[i][1] < 0 || a[i][1] > 1 {
			t.Fatalf("outside the square: %v", a[i])
		}
		for j := i + 1; j < n; j++ {
			d := math.Hypot(float64(a[i][0]-a[j][0]), float64(a[i][1]-a[j][1]))
			if d < 1e-4 {
				t.Errorf("%d and %d lie on the same spot", i, j)
			}
			if truth[i] == truth[j] {
				within, nw = within+d, nw+1
			} else {
				between, nb = between+d, nb+1
			}
		}
	}
	if within/float64(nw) > 0.6*between/float64(nb) {
		t.Errorf("groups do not read as groups: within %.3f, between %.3f", within/float64(nw), between/float64(nb))
	}
	// Edge cases: nothing, one, identical vectors, no groups given.
	if got := Layout(nil, 0, 0, nil); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
	if got := Layout([]float32{1, 0}, 1, 2, nil); got[0] != [2]float32{0.5, 0.5} {
		t.Errorf("one point: %v", got)
	}
	same := Layout([]float32{1, 0, 1, 0, 1, 0}, 3, 2, nil)
	for i := range same {
		for j := i + 1; j < len(same); j++ {
			if same[i] == same[j] {
				t.Errorf("identical vectors stay on one spot: %v", same)
			}
		}
		if math.IsNaN(float64(same[i][0])) || math.IsNaN(float64(same[i][1])) {
			t.Fatalf("NaN: %v", same)
		}
	}
	if _, _, g := group([]float32{1, 0, 0, 1, 1, 0}, 3, 2); len(g) != 1 || !g[0].loose || len(g[0].rows) != 3 {
		t.Errorf("three notes are one loose group: %+v", g)
	}
}

// TestLayoutTime: two thousand notes of the real model's size are laid out
// fast enough to do it while the page waits.
func TestLayoutTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("timing")
	}
	const n, dim = 2000, 768
	data, _ := blobs(n, dim, 9, 3)
	start := time.Now()
	assign, _, _ := group(data, n, dim)
	Layout(data, n, dim, assign)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("laying out %d notes took %v", n, d)
	} else {
		t.Logf("laying out %d notes of %d dimensions: %v", n, dim, d)
	}
}
