package web

import (
	"context"
	"net/http"
	"strings"
)

// The installed app is a share target on phones that support it (Android;
// the manifest says so): "Share" in another app offers gtd, and what is
// shared becomes a capture.
//
// The phone sends an ordinary form POST as a page navigation, with the web
// session's cookie. share hands it to the capture route and answers with a
// redirect, as a navigation wants: to the inbox, or to the capture page with
// a note that it did not work. Without a session it goes to the login; what
// was shared is lost then, and the user shares again.
func (s *Server) share(w http.ResponseWriter, r *http.Request) {
	user, ok := s.sessionUser(r)
	if u := s.st.User(user); !ok || u == nil || u.Disabled {
		http.Redirect(w, r, Prefix+"/", http.StatusSeeOther)
		return
	}
	rec := &recorder{code: http.StatusOK, header: http.Header{}}
	ctx := context.WithValue(r.Context(), actorKey{}, actor{user: user, cookie: true})
	s.user(s.capture)(rec, r.WithContext(ctx))
	to := Prefix + "/inbox?shared=1"
	if rec.code != http.StatusOK {
		to = Prefix + "/?shared=0"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// sharedText makes one capture text of what a share sheet sends: a title, a
// text and a link, any of which may be missing or repeat another (Android
// apps often put the link into the text).
func sharedText(title, text, url string) string {
	var lines []string
	for _, part := range []string{title, strings.TrimSpace(text), url} {
		if part != "" && !strings.Contains(strings.Join(lines, "\n"), part) {
			lines = append(lines, part)
		}
	}
	if title == "" && url == "" {
		return text // not a share: the text as it was sent
	}
	return strings.Join(lines, "\n")
}
