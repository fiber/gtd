package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

// TestProxyAuth: with sign-in by the web server in front, a request that
// carries its header is that user's, and gtd's own session starts with it.
// The header counts only over the HTTP listener and only with the secret;
// a name without an account gets nothing.
func TestProxyAuth(t *testing.T) {
	s := newSite(t)
	s.srv.ProxyAuth = ProxyAuth{Header: "User-Name", Secret: "s3cret", Users: map[string]string{"rsmith": "robin", "dsmith": "dana", "ghost": "nobody-here"}, Logout: "https://sso.example/logout"}
	me := func(c *client, header ...string) (int, string) {
		req, _ := http.NewRequest("GET", s.url+"/api/v1/me", nil)
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			User struct{ ID string }
			SSO  struct {
				On       bool
				Logout   string
				Password bool
			} `json:"sso"`
		}
		json.NewDecoder(res.Body).Decode(&out)
		if res.StatusCode == 200 && (!out.SSO.On || out.SSO.Logout != "https://sso.example/logout") {
			t.Errorf("/me does not say how sign-in works here: %+v", out.SSO)
		}
		return res.StatusCode, out.User.ID
	}
	for name, c := range map[string]struct {
		header []string
		code   int
		user   string
	}{
		"no header":              {nil, 401, ""},
		"the header alone":       {[]string{"User-Name", "rsmith"}, 401, ""},
		"a wrong secret":         {[]string{"User-Name", "rsmith", "Gtd-Proxy-Secret", "guess"}, 401, ""},
		"mapped to an account":   {[]string{"User-Name", "RSmith", "Gtd-Proxy-Secret", "s3cret"}, 200, "robin"},
		"another listed name":    {[]string{"User-Name", "dsmith", "Gtd-Proxy-Secret", "s3cret"}, 200, "dana"},
		"an account, not listed": {[]string{"User-Name", "dana", "Gtd-Proxy-Secret", "s3cret"}, 403, ""},
		"listed for no account":  {[]string{"User-Name", "ghost", "Gtd-Proxy-Secret", "s3cret"}, 403, ""},
		"nobody's name":          {[]string{"User-Name", "mallory", "Gtd-Proxy-Secret", "s3cret"}, 403, ""},
	} {
		if code, user := me(s.anon(), c.header...); code != c.code || user != c.user {
			t.Errorf("%s: %d as %q, want %d as %q", name, code, user, c.code, c.user)
		}
	}
	// The session it started carries on without the header's help only as
	// long as the browser keeps the cookie; with another name the header wins.
	c := s.anon()
	me(c, "User-Name", "rsmith", "Gtd-Proxy-Secret", "s3cret")
	if code, user := me(c); code != 200 || user != "robin" {
		t.Errorf("the session after the first request: %d as %q", code, user)
	}
	if code, user := me(c, "User-Name", "dsmith", "Gtd-Proxy-Secret", "s3cret"); code != 200 || user != "dana" {
		t.Errorf("another name in the header: %d as %q, want dana", code, user)
	}
	// On the socket, where the CLI connects, the header is nobody's sign-in.
	req := httptest.NewRequest("GET", "/api/v1/me", nil)
	req.Header.Set("User-Name", "rsmith")
	req.Header.Set("Gtd-Proxy-Secret", "s3cret")
	rec := httptest.NewRecorder()
	s.srv.API().ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("the header on the socket: %d, want 401", rec.Code)
	}
	// Administration opens for an account that has no gtd password; one
	// that has a password is still asked for it.
	admin := s.anon()
	me(admin, "User-Name", "rsmith", "Gtd-Proxy-Secret", "s3cret")
	if code, body := admin.do("POST", "/api/v1/admin/unlock", map[string]string{"password": "wrong"}, nil); code != 400 {
		t.Errorf("robin has a gtd password and a wrong one opens Administration: %d %s", code, body)
	}
	// Whom the site names and gtd does not know has no other way in: not by
	// a password either. Without the header, gtd's own sign-in is as it was.
	stranger := s.anon()
	req, _ = http.NewRequest("POST", s.url+"/api/v1/login", strings.NewReader(`{"user":"robin","password":"`+password+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Name", "mallory")
	req.Header.Set("Gtd-Proxy-Secret", "s3cret")
	if res, err := stranger.http.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("a password behind an unknown name: %v %v", res, err)
	}
	// The header counts only from where the web server connects from.
	s.srv.ProxyAuth.Trusted = []netip.Prefix{netip.MustParsePrefix("10.9.9.0/24")}
	if code, user := me(s.anon(), "User-Name", "rsmith", "Gtd-Proxy-Secret", "s3cret"); code != 401 || user != "" {
		t.Errorf("from an address that is not trusted: %d as %q", code, user)
	}
	s.srv.ProxyAuth.Trusted = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	if code, user := me(s.anon(), "User-Name", "rsmith", "Gtd-Proxy-Secret", "s3cret"); code != 200 || user != "robin" {
		t.Errorf("from a trusted address: %d as %q", code, user)
	}
	// Without a list of names, a sign-in name is the gtd user id.
	s.srv.ProxyAuth.Users = nil
	if code, user := me(s.anon(), "User-Name", "Dana", "Gtd-Proxy-Secret", "s3cret"); code != 200 || user != "dana" {
		t.Errorf("no list: %d as %q", code, user)
	}
	if code, _ := me(s.anon(), "User-Name", "mallory", "Gtd-Proxy-Secret", "s3cret"); code != 403 {
		t.Errorf("no list, nobody's name: %d", code)
	}
}

// TestIconInServerColours: the tab icon is the logo in the colours the server
// was given, and the usual one without.
func TestIconInServerColours(t *testing.T) {
	s := newSite(t)
	get := func() (int, string, string) {
		res, err := http.Get(s.url + "/icon.svg")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b strings.Builder
		io.Copy(&b, res.Body)
		return res.StatusCode, res.Header.Get("Content-Type"), b.String()
	}
	if code, ctype, body := get(); code != 200 || ctype != "image/svg+xml" || !strings.Contains(body, `fill="#7c4dff"`) || !strings.Contains(body, `stroke="#fff"`) {
		t.Errorf("the usual icon: %d %s %s", code, ctype, body)
	}
	s.srv.Look = Look{Logo: "#74d16c", LogoBG: "#101418"}
	if _, _, body := get(); !strings.Contains(body, `fill="#101418"`) || !strings.Contains(body, `stroke="#74d16c"`) || strings.Contains(body, "#7c4dff") {
		t.Errorf("the icon in the server's colours: %s", body)
	}
}
