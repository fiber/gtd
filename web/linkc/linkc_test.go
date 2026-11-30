package linkc

import (
	"crypto/rand"
	"errors"
	"testing"
)

// TestSeal: what one end seals only the other opens, and a changed message
// is refused.
func TestSeal(t *testing.T) {
	var a, b, c [32]byte
	rand.Read(a[:])
	rand.Read(b[:])
	rand.Read(c[:])
	sealed := Seal([]byte("the token and the rest"), BoxPublic(&b), &a)
	if msg, err := Unseal(sealed, BoxPublic(&a), &b); err != nil || string(msg) != "the token and the rest" {
		t.Fatalf("opened by the other end: %q %v", msg, err)
	}
	if _, err := Unseal(sealed, BoxPublic(&a), &c); !errors.Is(err, ErrSealed) {
		t.Errorf("opened by a third key: %v", err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := Unseal(sealed, BoxPublic(&a), &b); !errors.Is(err, ErrSealed) {
		t.Errorf("a changed message was opened: %v", err)
	}
	if _, err := Unseal([]byte("short"), BoxPublic(&a), &b); !errors.Is(err, ErrSealed) {
		t.Errorf("a short message: %v", err)
	}
}

func TestCleanURLAndCode(t *testing.T) {
	for raw, want := range map[string]string{
		"https://example.org":           "https://example.org/gtd",
		"https://example.org/gtd/":      "https://example.org/gtd",
		" https://example.org/tools/x ": "https://example.org/tools/x",
		"http://127.0.0.1:8640":         "http://127.0.0.1:8640/gtd",
		"http://example.org":            "", // a token must not travel in the clear
		"https://me@example.org":        "",
		"https://example.org/?a=1":      "",
		"example.org":                   "",
	} {
		got, err := CleanURL(raw)
		var le *Error
		if got != want || (want == "") != (errors.As(err, &le) && le.Key == "link.url") {
			t.Errorf("CleanURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if tok, key := SplitCode(" gtd_ab_cd~KEY\n"); tok != "gtd_ab_cd" || key != "KEY" {
		t.Errorf("a code with a key: %q %q", tok, key)
	}
	if tok, key := SplitCode("gtd_ab_cd"); tok != "gtd_ab_cd" || key != "" {
		t.Errorf("a bare token: %q %q", tok, key)
	}
	if _, err := NewClient("https://example.org", "not-a-code", nil); err == nil || err.Error() != "link.token" {
		t.Errorf("a client with no token: %v", err)
	}
	if _, err := NewClient("https://example.org", "gtd_ab_cd~short", &[32]byte{}); err == nil || err.Error() != "link.code" {
		t.Errorf("a client with a damaged key: %v", err)
	}
}

// TestCheck: the short answers of a link, by status.
func TestCheck(t *testing.T) {
	for _, c := range []struct {
		byURL  bool
		status int
		body   string
		want   string
	}{
		{true, 200, "{}", ""},
		{true, 403, `{"error":"link.pinned"}`, "link.pinned"},
		{true, 401, "", "link.token"},
		{true, 403, "", "link.token"},
		{true, 400, ErrSealed.Error(), "link.sealed"},
		{true, 404, "", "link.no_gtd"},
		{false, 404, "nothing here", `linked server "x": GET /p: status 404: nothing here`},
		{true, 500, "boom", `linked server "x": GET /p: status 500: boom`},
	} {
		err := Check("x", c.byURL, "GET", "/p", c.status, []byte(c.body))
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("status %d %q: %q, want %q", c.status, c.body, got, c.want)
		}
	}
}
