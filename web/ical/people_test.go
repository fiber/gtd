package ical

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestParticipants: the organizer and the attendees of an appointment are
// read with name and mail address, each once, and capped.
func TestParticipants(t *testing.T) {
	var many strings.Builder
	for i := 0; i < 700; i++ {
		fmt.Fprintf(&many, "ATTENDEE;CN=Person %d:mailto:p%d@example.org\n", i, i)
	}
	cal, err := Parse(strings.NewReader("BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\nUID:1\nSUMMARY:Sync\nDTSTART:20261124T090000Z\nDTEND:20261124T093000Z\n" +
		"ORGANIZER;CN=Robin Example:mailto:Robin@Example.org\n" +
		"ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=ACCEPTED;CN=\"Lee, Kim\";X-NUM-GUESTS=0:mailto:kim.lee@example.org\n" +
		"ATTENDEE;CN=robin@example.org:MAILTO:robin@example.org\n" +
		"ATTENDEE:mailto:dana@example.org\n" +
		"ATTENDEE;CN=A room:urn:uuid:1234\n" +
		"ATTENDEE;CN=Broken:mailto:not an address\n" +
		"END:VEVENT\n" +
		"BEGIN:VEVENT\nUID:2\nSUMMARY:Alone\nDTSTART:20261124T100000Z\nDTEND:20261124T103000Z\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:3\nSUMMARY:All hands\nDTSTART:20261124T110000Z\nDTEND:20261124T120000Z\nRRULE:FREQ=WEEKLY;COUNT=3\n" + many.String() + "END:VEVENT\n" +
		"END:VCALENDAR\n"))
	if err != nil {
		t.Fatal(err)
	}
	occ := cal.Occurrences(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC), time.UTC)
	if len(occ) != 3 {
		t.Fatalf("occurrences: %+v", occ)
	}
	want := []Participant{{"Robin Example", "robin@example.org"}, {"Lee, Kim", "kim.lee@example.org"}, {"", "dana@example.org"}}
	if got := occ[0].People; len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("participants: %+v, want %+v", got, want)
	}
	if len(occ[1].People) != 0 || occ[0].Recurring || occ[1].Recurring {
		t.Errorf("an appointment without a list, and not repeating: %+v %+v", occ[0], occ[1])
	}
	if len(occ[2].People) != maxPeople || !occ[2].Recurring {
		t.Errorf("a crowd: %d kept, recurring %v", len(occ[2].People), occ[2].Recurring)
	}
	if n := cal.WithPeople(); n != 2 {
		t.Errorf("appointments with a list: %d", n)
	}
}
