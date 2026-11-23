package vcard

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func card(lines ...string) string {
	return "BEGIN:VCARD\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n"
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		name string
		in   string
		want []Contact
	}{
		{"version 3, as Google writes it", card("VERSION:3.0", "FN:Kim Lee", "N:Lee;Kim;;;", "ORG:Example Works;Research",
			"BDAY:1985-04-12", "item1.TEL;TYPE=CELL:+49 30 0000 0001", "TEL;TYPE=WORK,VOICE:030 0000-0002", "EMAIL;TYPE=INTERNET;TYPE=WORK:kim@example.org",
			"item2.URL:https\\://example.org/kim", "item2.X-ABLabel:Homepage", "ADR;TYPE=HOME:;;1 Example Street;Town;;00000;Nowhere", "NOTE:likes tea"),
			[]Contact{{Name: "Kim Lee", Org: "Example Works", Birthday: "1985-04-12",
				Phones: []Phone{{Number: "+49 30 0000 0001", Kind: "cell"}, {Number: "030 0000-0002", Kind: "work"}}, Mails: []string{"kim@example.org"}, Sites: []string{"https://example.org/kim"}}}},
		{"version 4", card("VERSION:4.0", "FN:Dana Roe", "BDAY:19900229", "TEL;VALUE=uri;TYPE=\"voice,home\":tel:+1-555-0100", "EMAIL:dana@example.org", "URL:https://example.org"),
			[]Contact{{Name: "Dana Roe", Birthday: "1990-02-29", Phones: []Phone{{Number: "+1-555-0100", Kind: "home"}}, Mails: []string{"dana@example.org"}, Sites: []string{"https://example.org"}}}},
		{"version 2.1 with bare types and quoted-printable", card("VERSION:2.1", "N;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:M=C3=BCller;J=C3=B6rg;;;",
			"FN;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:J=C3=B6rg M=C3=BC=", "ller", "TEL;CELL;VOICE:0170 0000003", "TEL;WORK;FAX:030 0000-0004", "BDAY:19721105"),
			[]Contact{{Name: "Jörg Müller", Birthday: "1972-11-05", Phones: []Phone{{Number: "0170 0000003", Kind: "cell"}, {Number: "030 0000-0004", Kind: "fax"}}}}},
		{"latin-1 in a 2.1 card", card("VERSION:2.1", "FN;CHARSET=ISO-8859-1:J\xf6rg"), []Contact{{Name: "Jörg"}}},
		{"a folded line", card("VERSION:3.0", "FN:A very long", "  name that goes on"), []Contact{{Name: "A very long name that goes on"}}},
		{"only N", card("VERSION:3.0", "N:Roe;Dana;Q.;Dr.;"), []Contact{{Name: "Dana Q. Roe"}}},
		{"a company's card", card("VERSION:3.0", "N:;;;;", "ORG:Firewood Example Ltd.", "TEL:+49 30 0000 0005", "URL:www.example.org"),
			[]Contact{{Name: "Firewood Example Ltd.", Phones: []Phone{{Number: "+49 30 0000 0005", Kind: ""}}, Sites: []string{"www.example.org"}}}},
		{"a birthday without a year", card("FN:A", "BDAY:--0412"), []Contact{{Name: "A", Birthday: "--04-12"}}},
		{"… with dashes", card("FN:A", "BDAY:--04-12"), []Contact{{Name: "A", Birthday: "--04-12"}}},
		{"Apple's placeholder year", card("FN:A", "BDAY;X-APPLE-OMIT-YEAR=1604:1604-04-12"), []Contact{{Name: "A", Birthday: "--04-12"}}},
		{"a birthday with a time", card("FN:A", "BDAY:1985-04-12T00:00:00Z"), []Contact{{Name: "A", Birthday: "1985-04-12"}}},
		{"a birthday that is none", card("FN:A", "BDAY;VALUE=text:in spring", "BDAY:1985-13-40"), []Contact{{Name: "A"}}},
		{"escapes", card(`FN:Roe\, Dana\; the second`, `ORG:A\, B;Dept`), []Contact{{Name: "Roe, Dana; the second", Org: "A, B"}}},
		{"doubles and junk", card("FN:A", "EMAIL:a@example.org", "EMAIL:A@Example.org", "EMAIL:not an address", "EMAIL:x@y", "TEL:1", "TEL:1", "TEL: "),
			[]Contact{{Name: "A", Mails: []string{"a@example.org"}, Phones: []Phone{{Number: "1", Kind: ""}}}}},
		{"no name at all", card("TEL:123"), nil},
		{"two cards and noise between", "junk\r\n" + card("FN:A") + "\r\nmore junk\r\n" + card("FN:B"), []Contact{{Name: "A"}, {Name: "B"}}},
		{"a photo is passed over", card("FN:A", "PHOTO;ENCODING=b;TYPE=JPEG:"+strings.Repeat("QUJD", 100), " "+strings.Repeat("REVG", 100), "TEL:5"),
			[]Contact{{Name: "A", Phones: []Phone{{Number: "5", Kind: ""}}}}},
		{"control characters", card("FN:A\x00\x07B"), []Contact{{Name: "A B"}}},
		{"when it was last changed, and its groups", card("FN:A", "REV:2009-03-01T12:00:00Z", "CATEGORIES:Friends,myContacts,friends", "CATEGORIES:Work\\, old"),
			[]Contact{{Name: "A", Changed: "2009-03-01", Groups: []string{"Friends", "myContacts", "Work, old"}}}},
		{"a compact REV", card("FN:A", "REV:20210704T101500Z"), []Contact{{Name: "A", Changed: "2021-07-04"}}},
		{"a REV that is none", card("FN:A", "REV:yesterday"), []Contact{{Name: "A"}}},
		{"numbers in order: preferred, mobile, the rest; none dropped", card("VERSION:3.0", "FN:A", "TEL;TYPE=HOME:1", "TEL;TYPE=WORK,FAX:2", "TEL;TYPE=CELL:3", "TEL;TYPE=WORK,PREF:4", "TEL;TYPE=CELL:5", "TEL:6"),
			[]Contact{{Name: "A", Phones: []Phone{{Number: "4", Kind: "work", Pref: true}, {Number: "3", Kind: "cell"}, {Number: "5", Kind: "cell"}, {Number: "1", Kind: "home"}, {Number: "2", Kind: "fax"}, {Number: "6"}}}}},
		{"preferred as version 4 and 2.1 write it", card("VERSION:4.0", "FN:A", "TEL;TYPE=home:1", "TEL;PREF=1;TYPE=work:2") + card("VERSION:2.1", "FN:B", "TEL;HOME:1", "TEL;WORK;PREF:2"),
			[]Contact{{Name: "A", Phones: []Phone{{Number: "2", Kind: "work", Pref: true}, {Number: "1", Kind: "home"}}}, {Name: "B", Phones: []Phone{{Number: "2", Kind: "work", Pref: true}, {Number: "1", Kind: "home"}}}}},
	} {
		got, cut, err := Parse(strings.NewReader(c.in))
		if err != nil || cut || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %+v (cut %v, err %v)\n want %+v", c.name, got, cut, err, c.want)
		}
	}
	if _, _, err := Parse(strings.NewReader("hello\nworld\n")); !errors.Is(err, ErrNoCards) {
		t.Errorf("not a contact file: %v", err)
	}
	if _, _, err := Parse(strings.NewReader("")); !errors.Is(err, ErrNoCards) {
		t.Errorf("an empty file: %v", err)
	}
}

// many writes n cards without holding them in memory.
type many struct {
	n, i int
	rest string
}

func (m *many) Read(p []byte) (int, error) {
	if m.rest == "" {
		if m.i >= m.n {
			return 0, io.EOF
		}
		m.i++
		m.rest = "BEGIN:VCARD\nFN:Someone\nTEL:555-0100\nEND:VCARD\n"
	}
	n := copy(p, m.rest)
	m.rest = m.rest[n:]
	return n, nil
}

// TestHostile: a file that is too much does not take the parser down.
func TestHostile(t *testing.T) {
	got, cut, err := Parse(&many{n: 1000000})
	if err != nil || !cut || len(got) != MaxContacts {
		t.Errorf("a million cards: %d kept, cut %v, err %v", len(got), cut, err)
	}
	// One line of five megabytes, then a card that is fine.
	long := card("FN:Before") + "PHOTO:" + strings.Repeat("x", 5<<20) + "\n continued\n" + card("FN:After")
	got, _, err = Parse(strings.NewReader(long))
	if err != nil || len(got) != 2 || got[1].Name != "After" {
		t.Errorf("a huge line: %+v %v", got, err)
	}
	// A folded value that grows without end.
	grow := "BEGIN:VCARD\nFN:A\nNOTE:x\n" + strings.Repeat(" "+strings.Repeat("y", 1000)+"\n", 3000) + "TEL:7\nEND:VCARD\n"
	got, _, err = Parse(strings.NewReader(grow))
	if err != nil || len(got) != 1 || len(got[0].Phones) != 1 {
		t.Errorf("an endless fold: %+v %v", got, err)
	}
	// Caps: a field's length, and how many of a kind.
	var tels []string
	for i := 0; i < 50; i++ {
		tels = append(tels, "TEL:555-01"+two(i))
	}
	got, _, _ = Parse(strings.NewReader(card(append([]string{"FN:" + strings.Repeat("n", 5000)}, tels...)...)))
	if len(got) != 1 || len([]rune(got[0].Name)) != maxField || len(got[0].Phones) != maxEach {
		t.Errorf("caps: name %d, phones %d", len(got[0].Name), len(got[0].Phones))
	}
	// Binary bytes.
	if _, _, err := Parse(strings.NewReader("BEGIN:VCARD\nFN:A\nPHOTO:\xff\xd8\xff\x00\x01\nEND:VCARD\n")); err != nil {
		t.Errorf("binary: %v", err)
	}
}

// TestByteOrderMark: a file that starts with a UTF-8 byte-order mark is read
// like any other.
func TestByteOrderMark(t *testing.T) {
	got, _, err := Parse(strings.NewReader("\ufeffBEGIN:VCARD\r\nVERSION:3.0\r\nFN:Kim Example\r\nEND:VCARD\r\n"))
	if err != nil || len(got) != 1 || got[0].Name != "Kim Example" {
		t.Fatalf("with a byte-order mark: %v %+v", err, got)
	}
}
