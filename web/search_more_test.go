package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fiber/gtd/store"
)

// TestSearchFindsPeopleAndAppointments: the words typed also find the
// user's people, their contacts and the appointments of their calendars,
// and nobody else's. An assistant's search stays with the items.
func TestSearchFindsPeopleAndAppointments(t *testing.T) {
	s := newSite(t)
	now := time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC)
	s.st.Now = func() time.Time { return now }
	feed := newFeedServer(t, testFeed)
	s.srv.calHTTP = feed.Client()
	robin, jo := s.login("robin"), s.login("jo")
	robin.ok("POST", "/api/v1/me/calendars", map[string]string{"name": "Work", "url": feed.URL + feedPath}, nil)
	s.srv.FetchCalendars(context.Background())
	type res struct {
		Hits   []struct{ Title string }
		People []struct {
			Name  string
			Known bool
		}
		Events []struct{ Title, Calendar string }
	}
	search := func(c *client, q string) res {
		var r res
		c.ok("GET", "/api/v1/search?q="+q, nil, &r)
		return r
	}
	r := search(robin, "dana")
	if len(r.People) != 1 || r.People[0].Name != "dana" || !r.People[0].Known {
		t.Errorf("people for \"dana\": %+v", r.People)
	}
	if len(r.Events) == 0 || r.Events[0].Title != "1:1 with Dana" || r.Events[0].Calendar != "Work" {
		t.Errorf("appointments for \"dana\": %+v", r.Events)
	}
	if r := search(robin, "drum+lesson"); len(r.Events) != 1 || r.Events[0].Title != "Drum lesson" {
		t.Errorf("two words: %+v", r.Events)
	}
	if r := search(robin, "nothing-like-this"); len(r.People) != 0 || len(r.Events) != 0 {
		t.Errorf("no match: %+v", r)
	}
	// Another user has no calendar: none of robin's appointments.
	if r := search(jo, "drum"); len(r.Events) != 0 {
		t.Errorf("another user's search found robin's appointments: %+v", r.Events)
	}
	// MCP's search tool passes on items only.
	m := s.mcp("robin", store.ScopeMCP)
	_, text, _, _ := m.call("search", map[string]any{"query": "drum"})
	if strings.Contains(text, "Drum lesson") {
		t.Errorf("MCP search returned an appointment: %s", text)
	}
}
