package embed

import (
	"math"
	"sort"

	"github.com/fiber/ai/cluster"
	"github.com/fiber/ai/tensor"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
)

// A map of the notes: the items of a view that have a vector, grouped by
// what they are about and laid out on a plane, so that what is close in
// meaning lies close together. Everything here is deterministic: the same
// notes give the same map.

const (
	mapMaxClusters = 12
	mapIters       = 50
	mapSeed        = 1
	// powerIters is how often the power iteration runs per axis. The
	// vectors' variance falls off fast enough that this is plenty.
	powerIters = 60
)

// Placed is one item on the map.
type Placed struct {
	Space, ID string
	X, Y      float32 // 0…1 each
	Group     int     // index into Map.Groups
	Near      float32 // cosine similarity to its group's centre
}

// Map is the layout of a set of items.
type Map struct {
	State  string
	Items  []Placed
	Groups []MapGroup
}

// MapGroup is a cluster on the map. The last one may be Loose: the notes
// that fit nowhere.
type MapGroup struct {
	IDs      []string // nearest to the centre first
	Cohesion float32
	Loose    bool
}

// vectorsOf returns the vectors of the given items in one matrix, leaving
// out those that have none yet. It reports "building" if one of their
// spaces is not indexed completely.
func (s *Service) vectorsOf(items []*core.Item) (kept []*core.Item, data []float32, dim int, state string) {
	state = s.usable()
	if state != StateOK {
		return nil, nil, 0, state
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, it := range items {
		if s.building[it.Space] {
			state = StateBuilding
			continue
		}
		x := s.spaces[it.Space]
		if x == nil {
			continue
		}
		if vec := x.vector(it.ID); vec != nil && (dim == 0 || len(vec) == dim) {
			dim = len(vec)
			kept = append(kept, it)
			data = append(data, vec...)
		}
	}
	return kept, data, dim, state
}

// MapOf lays out the given items of a view. Items the view cannot read are
// left out, as are items without a vector.
func (s *Service) MapOf(v *store.View, items []*core.Item) Map {
	if s == nil {
		return Map{State: StateOff}
	}
	var mine []*core.Item
	for _, it := range items {
		if _, err := v.Item(it.Space, it.ID); err == nil {
			mine = append(mine, it)
		}
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].ID < mine[j].ID })
	kept, data, dim, state := s.vectorsOf(mine)
	m := Map{State: state}
	n := len(kept)
	if n == 0 {
		return m
	}
	assign, near, groups := group(data, n, dim)
	pos := Layout(data, n, dim, assign)
	ids := make([]string, n)
	for i, it := range kept {
		ids[i] = it.ID
		m.Items = append(m.Items, Placed{Space: it.Space, ID: it.ID, X: pos[i][0], Y: pos[i][1], Group: assign[i], Near: near[i]})
	}
	for _, g := range groups {
		mg := MapGroup{Cohesion: g.cohesion, Loose: g.loose}
		sort.SliceStable(g.rows, func(a, b int) bool {
			if near[g.rows[a]] != near[g.rows[b]] {
				return near[g.rows[a]] > near[g.rows[b]]
			}
			return ids[g.rows[a]] < ids[g.rows[b]]
		})
		for _, r := range g.rows {
			mg.IDs = append(mg.IDs, ids[r])
		}
		m.Groups = append(m.Groups, mg)
	}
	return m
}

type rowGroup struct {
	rows     []int
	cohesion float32
	loose    bool
}

// group clusters n unit vectors: spherical k-means with k growing with the
// square root of n, at most mapMaxClusters. Clusters of one note, and
// clusters that are not about one thing (cohesion under clusterCohesion),
// are merged into a last, loose group. assign maps each row to its group
// in the returned order: the biggest, tightest groups first.
func group(data []float32, n, dim int) (assign []int, near []float32, groups []rowGroup) {
	assign, near = make([]int, n), make([]float32, n)
	if n < 4 {
		g := rowGroup{cohesion: 1, loose: true}
		for i := 0; i < n; i++ {
			g.rows = append(g.rows, i)
			near[i] = 1
		}
		return assign, near, []rowGroup{g}
	}
	k := int(math.Round(math.Sqrt(float64(n) / 2)))
	k = max(2, min(k, mapMaxClusters))
	res := cluster.KMeans(tensor.FromSlice(data, n, dim), k, mapIters, mapSeed)
	raw := make([]rowGroup, k)
	for i, c := range res.Assignment {
		raw[c].rows = append(raw[c].rows, i)
		near[i] = res.Similarity[i]
	}
	var loose rowGroup
	for _, g := range raw {
		if len(g.rows) == 0 {
			continue
		}
		var sum float32
		for _, r := range g.rows {
			sum += near[r]
		}
		g.cohesion = sum / float32(len(g.rows))
		if len(g.rows) < 2 || g.cohesion < clusterCohesion {
			loose.rows = append(loose.rows, g.rows...)
			continue
		}
		groups = append(groups, g)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i].cohesion*float32(len(groups[i].rows)), groups[j].cohesion*float32(len(groups[j].rows))
		if a != b {
			return a > b
		}
		return groups[i].rows[0] < groups[j].rows[0]
	})
	if len(loose.rows) > 0 {
		sort.Ints(loose.rows)
		var sum float32
		for _, r := range loose.rows {
			sum += near[r]
		}
		loose.cohesion, loose.loose = sum/float32(len(loose.rows)), true
		groups = append(groups, loose)
	}
	for gi, g := range groups {
		for _, r := range g.rows {
			assign[r] = gi
		}
	}
	return assign, near, groups
}

// Layout places n vectors of dim dimensions on the unit square: the two
// directions in which they differ most (principal components, found by
// power iteration), each point then drawn halfway towards the middle of
// its group so that groups read as groups, and points that would lie on
// top of each other nudged apart. assign gives each row's group; it may be
// nil. The result is deterministic.
func Layout(data []float32, n, dim int, assign []int) [][2]float32 {
	pos := make([][2]float32, n)
	if n == 0 || dim == 0 {
		return pos
	}
	if n == 1 {
		pos[0] = [2]float32{0.5, 0.5}
		return pos
	}
	// Centre the data.
	mean := make([]float64, dim)
	for i := 0; i < n; i++ {
		for d := 0; d < dim; d++ {
			mean[d] += float64(data[i*dim+d])
		}
	}
	for d := range mean {
		mean[d] /= float64(n)
	}
	proj := func(axis []float64) []float64 {
		out := make([]float64, n)
		for i := 0; i < n; i++ {
			var s float64
			row := data[i*dim : (i+1)*dim]
			for d, x := range row {
				s += (float64(x) - mean[d]) * axis[d]
			}
			out[i] = s
		}
		return out
	}
	// One principal axis by power iteration on XᵀX, orthogonal to prev.
	axisOf := func(prev []float64) []float64 {
		a := make([]float64, dim)
		for d := range a { // a fixed, spread-out start
			a[d] = math.Sin(float64(d)*0.7 + 1)
		}
		for it := 0; it < powerIters; it++ {
			if prev != nil {
				var dot float64
				for d := range a {
					dot += a[d] * prev[d]
				}
				for d := range a {
					a[d] -= dot * prev[d]
				}
			}
			p := proj(a)
			next := make([]float64, dim)
			for i := 0; i < n; i++ {
				row := data[i*dim : (i+1)*dim]
				for d, x := range row {
					next[d] += (float64(x) - mean[d]) * p[i]
				}
			}
			var norm float64
			for _, x := range next {
				norm += x * x
			}
			norm = math.Sqrt(norm)
			if norm < 1e-12 {
				break // no spread left in this direction
			}
			for d := range next {
				next[d] /= norm
			}
			a = next
		}
		if prev != nil {
			var dot float64
			for d := range a {
				dot += a[d] * prev[d]
			}
			for d := range a {
				a[d] -= dot * prev[d]
			}
		}
		// A fixed sign, so that the map does not flip between runs.
		var big float64
		for _, x := range a {
			if math.Abs(x) > math.Abs(big) {
				big = x
			}
		}
		if big < 0 {
			for d := range a {
				a[d] = -a[d]
			}
		}
		return a
	}
	ax := axisOf(nil)
	ay := axisOf(ax)
	xs, ys := proj(ax), proj(ay)

	// Draw each point halfway to its group's middle.
	if assign != nil {
		type acc struct {
			x, y float64
			n    int
		}
		mid := map[int]*acc{}
		for i, g := range assign {
			m := mid[g]
			if m == nil {
				m = &acc{}
				mid[g] = m
			}
			m.x, m.y, m.n = m.x+xs[i], m.y+ys[i], m.n+1
		}
		for i, g := range assign {
			m := mid[g]
			xs[i] = (xs[i] + m.x/float64(m.n)) / 2
			ys[i] = (ys[i] + m.y/float64(m.n)) / 2
		}
	}
	scale := func(v []float64) {
		lo, hi := v[0], v[0]
		for _, x := range v {
			lo, hi = math.Min(lo, x), math.Max(hi, x)
		}
		for i := range v {
			if hi-lo < 1e-12 {
				v[i] = 0.5
			} else {
				v[i] = (v[i] - lo) / (hi - lo)
			}
		}
	}
	scale(xs)
	scale(ys)

	// Nudge apart what overlaps: a few rounds of pushing pairs that are
	// closer than a dot's width. Pairs are found on a grid, so this stays
	// cheap for thousands of points.
	gap := 0.9 / math.Sqrt(float64(n)) / 2
	if gap > 0.03 {
		gap = 0.03
	}
	for round := 0; round < 12; round++ {
		cells := map[[2]int][]int{}
		for i := 0; i < n; i++ {
			c := [2]int{int(xs[i] / gap), int(ys[i] / gap)}
			cells[c] = append(cells[c], i)
		}
		moved := false
		for i := 0; i < n; i++ {
			cx, cy := int(xs[i]/gap), int(ys[i]/gap)
			for dx := -1; dx <= 1; dx++ {
				for dy := -1; dy <= 1; dy++ {
					for _, j := range cells[[2]int{cx + dx, cy + dy}] {
						if j <= i {
							continue
						}
						ddx, ddy := xs[j]-xs[i], ys[j]-ys[i]
						dist := math.Hypot(ddx, ddy)
						if dist >= gap {
							continue
						}
						if dist < 1e-9 { // on the same spot: apart along a fixed direction
							ang := float64(i*31+j*17) * 0.618
							ddx, ddy, dist = math.Cos(ang), math.Sin(ang), 1
						}
						push := (gap - dist) / 2
						xs[i], ys[i] = xs[i]-ddx/dist*push, ys[i]-ddy/dist*push
						xs[j], ys[j] = xs[j]+ddx/dist*push, ys[j]+ddy/dist*push
						moved = true
					}
				}
			}
		}
		if !moved {
			break
		}
	}
	scale(xs)
	scale(ys)
	for i := range pos {
		pos[i] = [2]float32{float32(xs[i]), float32(ys[i])}
	}
	return pos
}

// Near returns the pairs among the given items whose vectors are at least
// threshold alike, the most alike first, at most max pairs. Each item is
// named with its space. It is one matrix product over all of them.
func (s *Service) Near(v *store.View, items []*core.Item, threshold float32, max int) (pairs [][2]*core.Item, scores []float32, state string) {
	if s == nil {
		return nil, nil, StateOff
	}
	var mine []*core.Item
	for _, it := range items {
		if _, err := v.Item(it.Space, it.ID); err == nil {
			mine = append(mine, it)
		}
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].ID < mine[j].ID })
	kept, data, dim, state := s.vectorsOf(mine)
	n := len(kept)
	if n < 2 {
		return nil, nil, state
	}
	x := tensor.FromSlice(data, n, dim)
	sims := cluster.Similarities(x, x).Float32s()
	type pair struct {
		i, j  int
		score float32
	}
	var found []pair
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if sc := sims[i*n+j]; sc >= threshold {
				found = append(found, pair{i, j, sc})
			}
		}
	}
	sort.Slice(found, func(a, b int) bool {
		if found[a].score != found[b].score {
			return found[a].score > found[b].score
		}
		if found[a].i != found[b].i {
			return found[a].i < found[b].i
		}
		return found[a].j < found[b].j
	})
	if len(found) > max {
		found = found[:max]
	}
	for _, p := range found {
		pairs = append(pairs, [2]*core.Item{kept[p.i], kept[p.j]})
		scores = append(scores, p.score)
	}
	return pairs, scores, state
}
