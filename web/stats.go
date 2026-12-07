package web

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/fiber/gtd/core"
)

// Statistics of the pile of work: how many next actions the user had to
// choose from, day by day, and how long an action stays among them. It is
// read from the op logs of the user's spaces, replayed: an action is "in
// Engage" while it is a next action of the user's (or nobody's, in a shared
// space) that is not put off. Nothing is stored for this.

type statDay struct {
	Day string `json:"day"` // YYYY-MM-DD, the server's day
	Min int    `json:"min"` // the fewest at any moment of the day
	Max int    `json:"max"` // the most
	End int    `json:"end"` // at the end of the day (now, for today)
	In  int    `json:"in"`  // came in during the day
	Out int    `json:"out"` // left during the day
}

type statSpread struct {
	N    int     `json:"n"`
	P50  float64 `json:"p50"`
	P95  float64 `json:"p95"`
	Max  float64 `json:"max"`
	Mean float64 `json:"mean"`
}

type statBucket struct {
	From float64 `json:"from"` // days, inclusive
	To   float64 `json:"to"`   // days, exclusive; 0 = and more
	N    int     `json:"n"`
}

// stats answers GET /stats?days=90.
func (s *Server) stats(w http.ResponseWriter, r *http.Request, a actor) error {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days != 30 && days != 365 {
		days = 90
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	now := s.st.Now()
	loc := now.Location()
	type change struct {
		at time.Time
		d  int
	}
	var changes []change
	var stays, open []float64 // days an action stayed (ended in the range), and the ages of those there now
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -(days - 1))
	for _, sp := range v.Spaces() {
		ops, err := v.Ops(sp.ID, math.MaxInt32)
		if err != nil {
			return err
		}
		items, comments := map[string]*core.Item{}, map[string]*core.Comment{}
		in := map[string]time.Time{} // since when each action is in Engage
		shared := sp.Kind == core.SpaceShared
		for _, op := range ops {
			if core.Replay(items, comments, op) != nil || op.Item == "" {
				continue
			}
			it := items[op.Item]
			is := it != nil && it.Kind == core.KindAction && it.State == core.StNext &&
				(it.Owner == a.user || shared && it.Owner == "") && !core.Deferred(it, op.TS.In(loc).Format(time.DateOnly))
			from, was := in[op.Item]
			switch {
			case is && !was:
				in[op.Item] = op.TS
				changes = append(changes, change{op.TS, 1})
			case !is && was:
				delete(in, op.Item)
				changes = append(changes, change{op.TS, -1})
				if !op.TS.Before(since) {
					stays = append(stays, op.TS.Sub(from).Hours()/24)
				}
			}
		}
		for _, from := range in {
			open = append(open, now.Sub(from).Hours()/24)
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].at.Before(changes[j].at) })

	// Day by day: what was there when the day began, and what the day did.
	out := make([]statDay, 0, days)
	count, at := 0, 0
	for ; at < len(changes) && changes[at].at.Before(since); at++ {
		count += changes[at].d
	}
	for d := 0; d < days; d++ {
		day := since.AddDate(0, 0, d)
		next := day.AddDate(0, 0, 1)
		row := statDay{Day: day.Format(time.DateOnly), Min: count, Max: count}
		for ; at < len(changes) && changes[at].at.Before(next); at++ {
			if count += changes[at].d; changes[at].d > 0 {
				row.In++
			} else {
				row.Out++
			}
			row.Min, row.Max = min(row.Min, count), max(row.Max, count)
		}
		row.End = count
		out = append(out, row)
	}
	edges := []float64{0, 1, 2, 4, 7, 14, 30, 0}
	buckets := make([]statBucket, len(edges)-1)
	for i := range buckets {
		buckets[i] = statBucket{From: edges[i], To: edges[i+1]}
	}
	for _, d := range stays {
		for i := range buckets {
			if d >= buckets[i].From && (buckets[i].To == 0 || d < buckets[i].To) {
				buckets[i].N++
				break
			}
		}
	}
	lo, hi := statDay{}, statDay{}
	for i, d := range out {
		if i == 0 || d.End < lo.End {
			lo = d
		}
		if i == 0 || d.End > hi.End {
			hi = d
		}
	}
	return reply(w, map[string]any{"days": out, "now": count, "lowest": lo, "highest": hi,
		"stayed": spread(stays), "open": spread(open), "buckets": buckets, "range": days})
}

// spread says how a set of durations is spread: the median, the value 95 of
// 100 stay under, the longest and the mean. Percentiles are taken at the
// nearest rank.
func spread(v []float64) statSpread {
	if len(v) == 0 {
		return statSpread{}
	}
	sort.Float64s(v)
	rank := func(p float64) float64 { return v[max(0, int(math.Ceil(p*float64(len(v))))-1)] }
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	round := func(x float64) float64 { return math.Round(x*10) / 10 }
	return statSpread{N: len(v), P50: round(rank(0.5)), P95: round(rank(0.95)), Max: round(v[len(v)-1]), Mean: round(sum / float64(len(v)))}
}
