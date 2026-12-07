package web

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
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

// statLite is what the statistics follow of an item: enough to say whether
// it is among the user's next actions.
type statLite struct {
	Kind       string `json:"kind"`
	State      string `json:"state"`
	Owner      string `json:"owner"`
	DeferUntil string `json:"defer_until"`
	DeferTime  string `json:"defer_time"`
}

type statChange struct {
	at time.Time
	d  int
}

type statStay struct {
	end  time.Time
	days float64
}

// statLog is what was read of one space's log for one user, kept so that
// the next look reads only what was added since. The log is long (every
// imported note is in it), and reading it again for every visit made the
// page slow.
type statLog struct {
	seq     uint64
	items   map[string]statLite
	in      map[string]time.Time // since when each action is in Engage
	changes []statChange
	stays   []statStay
}

// follow reads the ops added to a space since the last look.
func (l *statLog) follow(v *store.View, space string, shared bool, user string, loc *time.Location) error {
	return v.EachOp(space, l.seq, func(seq uint64, raw []byte) error {
		l.seq = seq
		var op core.Op
		if json.Unmarshal(raw, &op) != nil || op.Item == "" && op.Type != core.OpCreate {
			return nil
		}
		id := op.Item
		it, known := l.items[id]
		switch op.Type {
		case core.OpCreate:
			var p struct {
				ID string `json:"id"`
				statLite
			}
			if json.Unmarshal(op.Payload, &p) != nil {
				return nil
			}
			id, it, known = p.ID, p.statLite, true
		case core.OpPatch, core.OpTransition:
			if !known {
				return nil
			}
			touched := false
			for _, c := range op.Changes {
				var to string
				json.Unmarshal(c.New, &to) // a cleared field has no new value
				switch c.Field {
				case "kind":
					it.Kind, touched = to, true
				case "state":
					it.State, touched = to, true
				case "owner":
					it.Owner, touched = to, true
				case "defer_until":
					it.DeferUntil, touched = to, true
				case "defer_time":
					it.DeferTime, touched = to, true
				}
			}
			if !touched {
				return nil
			}
		case core.OpMove:
			var m struct {
				To   string    `json:"to"`
				Item *statLite `json:"item"`
			}
			if json.Unmarshal(op.Payload, &m) != nil {
				return nil
			}
			if known = m.To == "" && m.Item != nil; known {
				it = *m.Item
			}
		case core.OpExpunge:
			known = false
		default:
			return nil // thread entries and files do not move an action
		}
		if known {
			l.items[id] = it
		} else {
			delete(l.items, id)
		}
		is := known && it.Kind == core.KindAction && it.State == core.StNext && (it.Owner == user || shared && it.Owner == "") &&
			!(it.DeferUntil > op.TS.In(loc).Format(time.DateOnly) || it.DeferUntil == op.TS.In(loc).Format(time.DateOnly) && it.DeferTime != "")
		from, was := l.in[id]
		switch {
		case is && !was:
			l.in[id] = op.TS
			l.changes = append(l.changes, statChange{op.TS, 1})
		case !is && was:
			delete(l.in, id)
			l.changes = append(l.changes, statChange{op.TS, -1})
			l.stays = append(l.stays, statStay{op.TS, op.TS.Sub(from).Hours() / 24})
		}
		return nil
	})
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
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -(days - 1))
	var changes []statChange
	var stays, open []float64 // days an action stayed (ended in the range), and the ages of those there now
	s.statMu.Lock()
	if s.statLogs == nil {
		s.statLogs = map[string]*statLog{}
	}
	for _, sp := range v.Spaces() {
		key := a.user + "\x00" + sp.ID
		l := s.statLogs[key]
		if l == nil {
			l = &statLog{items: map[string]statLite{}, in: map[string]time.Time{}}
			s.statLogs[key] = l
		}
		if err := l.follow(v, sp.ID, sp.Kind == core.SpaceShared, a.user, loc); err != nil {
			s.statMu.Unlock()
			return err
		}
		changes = append(changes, l.changes...)
		for _, st := range l.stays {
			if !st.end.Before(since) {
				stays = append(stays, st.days)
			}
		}
		for _, from := range l.in {
			open = append(open, now.Sub(from).Hours()/24)
		}
	}
	s.statMu.Unlock()
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].at.Before(changes[j].at) })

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
