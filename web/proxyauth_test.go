package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestProxyAuth: with sign-in by the web server in front, a request that
// carries its header is that user's, and gtd's own session starts with it.
// The header counts only over the HTTP listener and only with the secret;
// a name without an account gets nothing.
func TestProxyAuth(t *testing.T) {
	s := newSite(t)
	s.srv.ProxyAuth = ProxyAuth{Header: "User-Name", Secret: "s3cret", Users: map[string]string{"rsmith": "robin"}, Logout: "https://sso.example/logout"}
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
		"no header":             {nil, 401, ""},
		"the header alone":      {[]string{"User-Name", "rsmith"}, 401, ""},
		"a wrong secret":        {[]string{"User-Name", "rsmith", "Gtd-Proxy-Secret", "guess"}, 401, ""},
		"mapped to an account":  {[]string{"User-Name", "RSmith", "Gtd-Proxy-Secret", "s3cret"}, 200, "robin"},
		"an account's own name": {[]string{"User-Name", "dana", "Gtd-Proxy-Secret", "s3cret"}, 200, "dana"},
		"nobody's name":         {[]string{"User-Name", "mallory", "Gtd-Proxy-Secret", "s3cret"}, 401, ""},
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
	if code, user := me(c, "User-Name", "dana", "Gtd-Proxy-Secret", "s3cret"); code != 200 || user != "dana" {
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
}
