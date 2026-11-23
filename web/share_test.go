package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

func TestSharedText(t *testing.T) {
	for _, c := range []struct{ title, text, url, want string }{
		{"", "just text\nsecond line", "", "just text\nsecond line"},
		{"An article", "", "example.org/a", "An article\nexample.org/a"},
		{"An article", "Read this example.org/a", "example.org/a", "An article\nRead this example.org/a"},
		{"", "", "example.org/a", "example.org/a"},
		{"Same", "Same", "", "Same"},
	} {
		if got := sharedText(c.title, c.text, c.url); got != c.want {
			t.Errorf("sharedText(%q, %q, %q) = %q, want %q", c.title, c.text, c.url, got, c.want)
		}
	}
}

// TestShareTarget: what a phone shares into the installed app becomes a
// capture with its file, and the phone is sent on to the inbox. Without a
// session nothing is captured.
func TestShareTarget(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	post := func(c *client) (*http.Response, error) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		mw.WriteField("title", "Opening hours")
		mw.WriteField("text", "The shop closes at six")
		mw.WriteField("url", "example.org/hours")
		part, _ := mw.CreateFormFile("file", "sign.png")
		part.Write([]byte("not really a picture"))
		mw.Close()
		req, _ := http.NewRequest("POST", s.url+"/share", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		noFollow := *c.http
		noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return noFollow.Do(req)
	}
	res, err := post(s.anon())
	if err != nil || res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != Prefix+"/" {
		t.Fatalf("without a session: %v %v %q", err, res.StatusCode, res.Header.Get("Location"))
	}
	res, err = post(robin)
	if err != nil || res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != Prefix+"/inbox?shared=1" {
		t.Fatalf("shared: %v %v %q", err, res.StatusCode, res.Header.Get("Location"))
	}
	var inbox struct {
		Captures []struct{ ID, Title string }
	}
	robin.ok("GET", "/api/v1/inbox", nil, &inbox)
	if len(inbox.Captures) != 1 {
		t.Fatalf("inbox: %+v", inbox)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+inbox.Captures[0].ID, nil, &iv)
	if iv.Original != "Opening hours\nThe shop closes at six\nexample.org/hours" || len(iv.Attachments) != 1 || iv.Attachments[0].Name != "sign.png" {
		t.Errorf("the capture: %q %+v", iv.Original, iv.Attachments)
	}
	if !strings.Contains(string(loadAssets()["/manifest.webmanifest"].raw), `"share_target"`) {
		t.Error("the manifest does not offer the app as a share target")
	}
}
