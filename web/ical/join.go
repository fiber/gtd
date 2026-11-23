package ical

import (
	"net/url"
	"strings"
)

// maxJoin is the longest address taken as a join link. Teams' links carry
// an encoded meeting ID and tenant and run to several hundred characters.
const maxJoin = 1500

// JoinLink finds where to join a meeting online in what a feed says about
// it: the first address, in the order of the texts given, that is https
// and leads to a meeting of a service this package knows. Anything else in
// a calendar's text is not turned into a link: a feed is somebody else's
// text.
func JoinLink(texts ...string) string {
	for _, t := range texts {
		for rest := t; ; {
			i := strings.Index(strings.ToLower(rest), "https://")
			if i < 0 {
				break
			}
			rest = rest[i:]
			end := strings.IndexAny(rest, " \t\r\n<>\"'\\`|")
			if end < 0 {
				end = len(rest)
			}
			cand := strings.TrimRight(rest[:end], ".,;:!?)]}")
			rest = rest[end:]
			if link := meeting(cand); link != "" {
				return link
			}
		}
	}
	return ""
}

// meeting returns the address if it is a meeting of a known service.
func meeting(raw string) string {
	if len(raw) > maxJoin {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Port() != "" {
		return ""
	}
	host, path := strings.ToLower(u.Hostname()), u.Path
	under := func(domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }
	ok := false
	switch {
	case host == "teams.microsoft.com" || host == "teams.live.com":
		ok = strings.HasPrefix(path, "/l/meetup-join/") || strings.HasPrefix(path, "/meet/")
	case host == "meet.google.com":
		ok = len(path) > 1
	case under("zoom.us"):
		ok = strings.HasPrefix(path, "/j/") || strings.HasPrefix(path, "/my/")
	case under("webex.com"):
		ok = len(path) > 1
	}
	if !ok {
		return ""
	}
	u.Scheme, u.Host = "https", host
	return u.String()
}
