// Package vcard reads contact files (vCard 2.1, 3.0 and 4.0) as Google
// Contacts, iCloud and Outlook export them. It is pure: no I/O besides the
// reader it is given.
//
// It takes what gtd shows of a contact (name, organisation, birthday,
// phone numbers, mail addresses, websites) and reads past everything else:
// photos, postal addresses, notes are never kept.
package vcard

import (
	"bufio"
	"errors"
	"io"
	"mime/quotedprintable"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits. A file with more cards than MaxContacts is cut, not refused: what
// was read is kept.
const (
	MaxContacts = 20000
	maxLine     = 1 << 20 // an unfolded line; longer ones (photos) are skipped
	maxField    = 200     // characters of a name, number, address
	maxEach     = 10      // phones, mails, websites per contact
)

// Contact is one card.
type Contact struct {
	Name string `json:"name"`
	Org  string `json:"org,omitempty"`
	// Birthday is "YYYY-MM-DD", or "--MM-DD" when the card gives no year.
	Birthday string   `json:"birthday,omitempty"`
	Phones   []Phone  `json:"phones,omitempty"`
	Mails    []string `json:"mails,omitempty"`
	Sites    []string `json:"sites,omitempty"`
	// Changed is the day the entry was last changed in the address book
	// ("YYYY-MM-DD", from REV), where the file says so: an entry untouched
	// for fifteen years should look its age.
	Changed string `json:"changed,omitempty"`
	// Groups are the labels or categories the address book files it under.
	Groups []string `json:"groups,omitempty"`
}

// Phone is a number as the card writes it, and what it is for. A card's
// numbers are ordered: the one marked as preferred, then mobile ones, then
// the rest as the file has them. None is left out.
type Phone struct {
	Number string `json:"number"`
	Kind   string `json:"kind,omitempty"` // cell, work, home, fax, or ""
	Pref   bool   `json:"pref,omitempty"` // the address book marks it as the one to use
}

// ErrNoCards: the file holds no card at all.
var ErrNoCards = errors.New("vcard: not a contact file (no VCARD)")

type prop struct {
	name   string
	params map[string][]string
	value  string
}

// Parse reads the cards of a file. cut says that the file held more than
// MaxContacts, and the rest was left out.
func Parse(r io.Reader) (contacts []Contact, cut bool, err error) {
	br := bufio.NewReaderSize(r, 64<<10)
	if b, _ := br.Peek(3); len(b) == 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		br.Discard(3) // a byte-order mark, as some exporters write it
	}
	var cur []prop
	in, seen := false, false
	var pending string
	skipping := false // inside an over-long line: its continuations go with it
	flush := func() {
		if pending == "" {
			return
		}
		s := pending
		pending = ""
		p, ok := parseProp(s)
		if !ok {
			return
		}
		switch {
		case p.name == "BEGIN" && strings.EqualFold(strings.TrimSpace(p.value), "VCARD"):
			in, seen, cur = true, true, nil
		case p.name == "END" && strings.EqualFold(strings.TrimSpace(p.value), "VCARD"):
			if in {
				if c, ok := contact(cur); ok {
					if len(contacts) >= MaxContacts {
						cut = true
					} else {
						contacts = append(contacts, c)
					}
				}
			}
			in, cur = false, nil
		case in && wanted[p.name] && len(cur) < 400:
			cur = append(cur, p)
		}
	}
	for !cut {
		s, long, rerr := readLine(br)
		if rerr != nil && s == "" && !long {
			break
		}
		switch {
		case long:
			// A photo on one line, or something hostile: not ours.
			flush()
			skipping = true
		case len(s) > 0 && (s[0] == ' ' || s[0] == '\t'):
			// A line that starts with a space or a tab continues the one before.
			if !skipping && pending != "" {
				if len(pending)+len(s) > maxLine {
					pending, skipping = "", true
				} else {
					pending += s[1:]
				}
			}
		case !skipping && pending != "" && strings.HasSuffix(pending, "=") && isQP(pending):
			// vCard 2.1 quoted-printable: a line ending in "=" goes on.
			pending = strings.TrimSuffix(pending, "=") + s
		default:
			flush()
			skipping = false
			pending = s
		}
		if rerr != nil {
			break
		}
	}
	flush()
	if !seen {
		return nil, false, ErrNoCards
	}
	return contacts, cut, nil
}

// readLine reads one physical line without its line end. A line longer than
// maxLine is read to its end and reported as long, with no content.
func readLine(br *bufio.Reader) (s string, long bool, err error) {
	var b []byte
	for {
		chunk, more, rerr := br.ReadLine()
		if rerr != nil {
			return string(b), long, rerr
		}
		if !long {
			if len(b)+len(chunk) > maxLine {
				b, long = nil, true
			} else {
				b = append(b, chunk...)
			}
		}
		if !more {
			return string(b), long, nil
		}
	}
}

var wanted = map[string]bool{"FN": true, "N": true, "ORG": true, "BDAY": true, "TEL": true, "EMAIL": true, "URL": true, "REV": true, "CATEGORIES": true}

func isQP(line string) bool {
	head, _, ok := strings.Cut(line, ":")
	return ok && strings.Contains(strings.ToUpper(head), "QUOTED-PRINTABLE")
}

// parseProp splits [group.]NAME;PARAM=a,b;TYPE:VALUE. vCard 2.1 writes bare
// parameters ("TEL;CELL;VOICE:"): they are types.
func parseProp(s string) (prop, bool) {
	p := prop{params: map[string][]string{}}
	quoted, colon := false, -1
	for i := 0; i < len(s) && colon < 0; i++ {
		switch s[i] {
		case '"':
			quoted = !quoted
		case ':':
			if !quoted {
				colon = i
			}
		}
	}
	if colon < 0 {
		return p, false
	}
	p.value = s[colon+1:]
	var parts []string
	quoted = false
	start := 0
	head := s[:colon]
	for i := 0; i < len(head); i++ {
		switch head[i] {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				parts = append(parts, head[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, head[start:])
	name := strings.ToUpper(strings.TrimSpace(parts[0]))
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:] // "item1.TEL": the group is not ours
	}
	p.name = name
	for _, part := range parts[1:] {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			k, v = "TYPE", part
		}
		k = strings.ToUpper(strings.TrimSpace(k))
		for _, x := range strings.Split(strings.Trim(v, `"`), ",") {
			p.params[k] = append(p.params[k], strings.ToUpper(strings.TrimSpace(x)))
		}
	}
	return p, true
}

func (p prop) has(param, value string) bool {
	for _, v := range p.params[param] {
		if v == value {
			return true
		}
	}
	return false
}

// decoded is the value as text: quoted-printable undone, and Latin-1 read
// as such where a 2.1 card says so or the bytes are not UTF-8.
func (p prop) decoded() string {
	v := p.value
	if p.has("ENCODING", "QUOTED-PRINTABLE") || p.has("TYPE", "QUOTED-PRINTABLE") {
		if b, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(v))); err == nil {
			v = string(b)
		}
	}
	latin := p.has("CHARSET", "ISO-8859-1") || p.has("CHARSET", "LATIN1") || p.has("CHARSET", "WINDOWS-1252")
	if latin || !utf8.ValidString(v) {
		r := make([]rune, 0, len(v))
		for i := 0; i < len(v); i++ {
			r = append(r, rune(v[i]))
		}
		v = string(r)
	}
	return v
}

// split cuts a structured value at unescaped separators and undoes the
// escaping of each part. With sep 0 it only undoes the escaping.
func split(s string, sep byte) []string {
	var out []string
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 'n', 'N':
				b.WriteByte(' ')
			default:
				b.WriteByte(s[i])
			}
		case sep != 0 && s[i] == sep:
			out = append(out, b.String())
			b.Reset()
		default:
			b.WriteByte(s[i])
		}
	}
	return append(out, b.String())
}

// clean is a value on one line, without control characters, capped.
func clean(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > maxField {
		s = string(r[:maxField])
	}
	return s
}

func text(p prop) string { return clean(split(p.decoded(), 0)[0]) }

func contact(props []prop) (Contact, bool) {
	var c Contact
	var n string
	for _, p := range props {
		switch p.name {
		case "FN":
			if c.Name == "" {
				c.Name = text(p)
			}
		case "N":
			// family;given;additional;prefix;suffix → "given additional family"
			parts := split(p.decoded(), ';')
			for len(parts) < 3 {
				parts = append(parts, "")
			}
			n = clean(strings.Join([]string{parts[1], parts[2], parts[0]}, " "))
		case "ORG":
			if c.Org == "" {
				c.Org = clean(split(p.decoded(), ';')[0])
			}
		case "BDAY":
			if c.Birthday == "" {
				c.Birthday = birthday(strings.TrimSpace(p.value), p)
			}
		case "TEL":
			num := text(p)
			if len(num) > 4 && strings.EqualFold(num[:4], "tel:") {
				num = strings.TrimSpace(num[4:])
			}
			if num != "" && len(c.Phones) < maxEach && !hasPhone(c.Phones, num) {
				_, pref := p.params["PREF"] // vCard 4: PREF=1; older ones: TYPE=PREF
				c.Phones = append(c.Phones, Phone{Number: num, Kind: phoneKind(p), Pref: pref || p.has("TYPE", "PREF")})
			}
		case "REV":
			if c.Changed == "" {
				c.Changed = revDay(strings.TrimSpace(p.value))
			}
		case "CATEGORIES":
			for _, g := range split(p.decoded(), ',') {
				if g = clean(g); g != "" && len(c.Groups) < maxEach && !contains(c.Groups, g) {
					c.Groups = append(c.Groups, g)
				}
			}
		case "EMAIL":
			m := text(p)
			if len(m) > 7 && strings.EqualFold(m[:7], "mailto:") {
				m = strings.TrimSpace(m[7:])
			}
			if validMail(m) && len(c.Mails) < maxEach && !contains(c.Mails, m) {
				c.Mails = append(c.Mails, m)
			}
		case "URL":
			u := text(p)
			if u != "" && len(c.Sites) < maxEach && !contains(c.Sites, u) {
				c.Sites = append(c.Sites, u)
			}
		}
	}
	if c.Name == "" {
		c.Name = n
	}
	if c.Name == "" {
		c.Name = c.Org // a company's card
	}
	if c.Name == c.Org {
		c.Org = ""
	}
	rank := func(p Phone) int {
		switch {
		case p.Pref:
			return 0
		case p.Kind == "cell":
			return 1
		}
		return 2
	}
	sort.SliceStable(c.Phones, func(i, j int) bool { return rank(c.Phones[i]) < rank(c.Phones[j]) })
	return c, c.Name != ""
}

// revDay reads REV, the moment an entry was last changed: 2009-03-01T12:00:00Z,
// 20090301T120000Z, or a date alone. It returns the day, or "" for anything else.
func revDay(v string) string {
	if i := strings.IndexAny(v, "Tt"); i >= 0 {
		v = v[:i]
	}
	digits := strings.ReplaceAll(v, "-", "")
	if len(digits) != 8 || strings.Trim(digits, "0123456789") != "" {
		return ""
	}
	y, _ := strconv.Atoi(digits[:4])
	m, _ := strconv.Atoi(digits[4:6])
	d, _ := strconv.Atoi(digits[6:])
	if y < 1970 || y > 2200 || m < 1 || m > 12 || d < 1 || d > 31 {
		return ""
	}
	return digits[:4] + "-" + digits[4:6] + "-" + digits[6:]
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func hasPhone(list []Phone, num string) bool {
	for _, x := range list {
		if x.Number == num {
			return true
		}
	}
	return false
}

func validMail(m string) bool {
	at := strings.LastIndex(m, "@")
	return at > 0 && at < len(m)-1 && !strings.ContainsAny(m, " <>,;\"'()?&#/\\") && strings.Contains(m[at:], ".")
}

func phoneKind(p prop) string {
	for _, k := range []struct{ typ, kind string }{{"FAX", "fax"}, {"CELL", "cell"}, {"MOBILE", "cell"}, {"IPHONE", "cell"}, {"WORK", "work"}, {"HOME", "home"}} {
		if p.has("TYPE", k.typ) {
			return k.kind
		}
	}
	return ""
}

// birthday reads BDAY: 1985-04-12, 19850412, either with a time after "T",
// --0412 or --04-12 without a year, and the year 1604 that Apple writes
// when none is known. Anything else is no birthday.
func birthday(v string, p prop) string {
	if p.has("VALUE", "TEXT") {
		return ""
	}
	if i := strings.IndexAny(v, "Tt"); i >= 0 {
		v = v[:i]
	}
	noYear := strings.HasPrefix(v, "--")
	digits := strings.ReplaceAll(strings.TrimPrefix(v, "--"), "-", "")
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return ""
	}
	var y, m, d int
	switch {
	case noYear && len(digits) == 4:
		m, _ = strconv.Atoi(digits[:2])
		d, _ = strconv.Atoi(digits[2:])
	case !noYear && len(digits) == 8:
		y, _ = strconv.Atoi(digits[:4])
		m, _ = strconv.Atoi(digits[4:6])
		d, _ = strconv.Atoi(digits[6:])
	default:
		return ""
	}
	days := []int{31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	if m < 1 || m > 12 || d < 1 || d > days[m-1] {
		return ""
	}
	if y < 1800 { // 1604 and other placeholders: the day is known, the year is not
		return "--" + two(m) + "-" + two(d)
	}
	return strconv.Itoa(y) + "-" + two(m) + "-" + two(d)
}

func two(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
