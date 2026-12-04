package web

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
)

// Notices on the user's devices (Web Push: RFC 8030, 8291, 8292). A browser
// that the user allowed gives gtd an address at its maker's push service
// and a key. What "From others" would show on the Inbox page is sent there
// too, encrypted for that browser: the push service passes it on and cannot
// read it. Nothing is sent for a user who has no device set up.

// pushSub is one browser of a user that takes notices.
type pushSub struct {
	Endpoint string    `json:"endpoint"`
	P256dh   string    `json:"p256dh"` // the browser's public key, base64url
	Auth     string    `json:"auth"`   // its shared secret, base64url
	Added    time.Time `json:"added"`
}

// pushMsg is what the service worker shows.
type pushMsg struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	URL   string `json:"url,omitempty"` // below the app's path: "i/<id>"
	Tag   string `json:"tag,omitempty"` // a later notice with the same tag replaces the earlier
}

const (
	pushState = "push"
	pushMost  = 10 // devices per user
)

var b64 = base64.RawURLEncoding

// pushHosts are the push services of the browsers. gtd posts to no other
// address a browser names: the address comes from the user's device, and
// the server must not be made to call hosts of its own network.
var pushHosts = []string{"fcm.googleapis.com", ".push.apple.com", "updates.push.services.mozilla.com", ".notify.windows.com"}

func pushHost(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return false
	}
	return slices.ContainsFunc(pushHosts, func(h string) bool {
		return u.Hostname() == strings.TrimPrefix(h, ".") || strings.HasPrefix(h, ".") && strings.HasSuffix(u.Hostname(), h)
	})
}

// pushStatus says whether this server sends notices and to how many of the
// user's devices.
//
//	GET /push → {key, devices}
func (s *Server) pushStatus(w http.ResponseWriter, r *http.Request, a actor) error {
	var subs []pushSub
	s.st.GetUserState(a.user, pushState, &subs)
	key := ""
	if s.PushKey != nil {
		pub, err := s.PushKey.PublicKey.ECDH()
		if err != nil {
			return err
		}
		key = b64.EncodeToString(pub.Bytes())
	}
	noKeep(w)
	return reply(w, map[string]any{"key": key, "devices": len(subs)})
}

// pushOn adds the browser to the user's devices.
//
//	POST /push {endpoint, keys: {p256dh, auth}} → {devices}
func (s *Server) pushOn(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Endpoint       string `json:"endpoint"`
		ExpirationTime any    `json:"expirationTime"`
		Keys           struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	if s.PushKey == nil {
		return &keyError{http.StatusBadRequest, "push.unavailable", ""}
	}
	if !pushHost(in.Endpoint) {
		return fmt.Errorf("%w: push endpoint %q is not at a browser's push service", core.ErrInvalid, in.Endpoint)
	}
	pub, err1 := b64.DecodeString(strings.TrimRight(in.Keys.P256dh, "="))
	auth, err2 := b64.DecodeString(strings.TrimRight(in.Keys.Auth, "="))
	if _, err := ecdh.P256().NewPublicKey(pub); err1 != nil || err2 != nil || err != nil || len(auth) != 16 {
		return fmt.Errorf("%w: push keys of %q are not a P-256 key and a 16-byte secret", core.ErrInvalid, in.Endpoint)
	}
	var subs []pushSub
	s.st.GetUserState(a.user, pushState, &subs)
	subs = slices.DeleteFunc(subs, func(p pushSub) bool { return p.Endpoint == in.Endpoint })
	subs = append(subs, pushSub{Endpoint: in.Endpoint, P256dh: b64.EncodeToString(pub), Auth: b64.EncodeToString(auth), Added: s.st.Now()})
	if len(subs) > pushMost {
		subs = subs[len(subs)-pushMost:] // the oldest go
	}
	if err := s.st.PutUserState(a.user, pushState, subs); err != nil {
		return err
	}
	return reply(w, map[string]any{"devices": len(subs)})
}

// pushOff takes a browser from the user's devices.
//
//	POST /push/off {endpoint} → {devices}
func (s *Server) pushOff(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	n, err := s.pushDrop(a.user, in.Endpoint)
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"devices": n})
}

func (s *Server) pushDrop(user, endpoint string) (int, error) {
	var subs []pushSub
	s.st.GetUserState(user, pushState, &subs)
	subs = slices.DeleteFunc(subs, func(p pushSub) bool { return p.Endpoint == endpoint })
	return len(subs), s.st.PutUserState(user, pushState, subs)
}

// pushTest sends a notice to the user's devices, so that they see it works.
//
//	POST /push/test → {sent, failed}
func (s *Server) pushTest(w http.ResponseWriter, r *http.Request, a actor) error {
	lang := s.lang(r, a.user)
	sent, failed := s.push(a.user, pushMsg{Title: s.t(lang, "push.test_title"), Body: s.t(lang, "push.test_body"), Tag: "test"})
	return reply(w, map[string]any{"sent": sent, "failed": failed})
}

// onNotes is the store's hook for the notices of a committed batch: each
// goes to its user's devices, in the background.
func (s *Server) onNotes(notes []core.Notification) {
	if s.PushKey == nil {
		return
	}
	for _, n := range notes {
		var subs []pushSub
		if s.st.GetUserState(n.User, pushState, &subs); len(subs) == 0 || n.Dismissed {
			continue
		}
		go func() {
			if msg, ok := s.pushText(n); ok {
				s.push(n.User, msg)
			}
		}()
	}
}

// pushText words a notice for the lock screen: what happened and from whom,
// and the item's title with the first line of what was said. A confidential
// item, or one that is not to be shared at all, is not named: a lock screen
// is read by others.
func (s *Server) pushText(n core.Notification) (pushMsg, bool) {
	lang := "en"
	if u := s.st.User(n.User); u != nil && s.app.catalogs[u.Lang] != nil {
		lang = u.Lang
	}
	msg := pushMsg{Title: s.t(lang, "notification."+n.Type), URL: "inbox", Tag: n.Item}
	if n.From != "" && n.From != core.System {
		msg.Title += " · " + s.nameOf(n.From)
	}
	v, err := s.st.View(n.User)
	if err != nil {
		return msg, false
	}
	st, err := v.State(n.Space)
	if err != nil {
		return msg, true
	}
	it := st.Item(n.Item)
	if it == nil {
		return msg, true
	}
	msg.URL = "i/" + it.ID
	if it.Kind == core.KindProject {
		msg.URL = "p/" + it.ID
	}
	if it.Confidential || core.Effective(st, it).Tier == core.RestrictPrivate {
		return msg, true
	}
	msg.Body = it.Title
	if n.Comment != "" {
		thread, _ := v.Comments(n.Space, n.Item)
		for _, c := range thread {
			if c.ID == n.Comment && !c.Deleted {
				if line := oneLineOf(c.Body, 160); line != "" {
					msg.Body = it.Title + "\n" + line
				}
			}
		}
	}
	return msg, true
}

// push sends msg to every device of the user. A device its push service no
// longer knows is taken from the list.
func (s *Server) push(user string, msg pushMsg) (sent, failed int) {
	var subs []pushSub
	if s.st.GetUserState(user, pushState, &subs); s.PushKey == nil {
		return 0, len(subs)
	}
	payload, _ := json.Marshal(msg)
	for _, sub := range subs {
		gone, err := s.pushSend(sub, payload)
		switch {
		case gone:
			s.pushDrop(user, sub.Endpoint)
			failed++
		case err != nil:
			fmt.Fprintf(errLog, "gtd: push: user %s: %v\n", user, err)
			failed++
		default:
			sent++
		}
	}
	return sent, failed
}

// pushSend posts one encrypted message. gone says the push service has
// forgotten the device (404 or 410): it will never take one again.
func (s *Server) pushSend(sub pushSub, payload []byte) (gone bool, err error) {
	if !pushHost(sub.Endpoint) && !s.pushAnyHost {
		return true, nil
	}
	uaPub, _ := b64.DecodeString(sub.P256dh)
	auth, _ := b64.DecodeString(sub.Auth)
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return false, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	sealed, err := pushSeal(payload, uaPub, auth, own, salt)
	if err != nil {
		return false, fmt.Errorf("device at %s: %w", hostOf(sub.Endpoint), err)
	}
	token, key, err := vapid(s.PushKey, sub.Endpoint, s.PushContact, s.st.Now())
	if err != nil {
		return false, err
	}
	req, err := http.NewRequest("POST", sub.Endpoint, bytes.NewReader(sealed))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400") // kept a day for a phone that is off
	req.Header.Set("Urgency", "normal")
	req.Header.Set("Authorization", "vapid t="+token+", k="+key)
	client := s.pushHTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("push service %s: %v", hostOf(sub.Endpoint), err)
	}
	defer resp.Body.Close()
	said, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return true, nil
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return false, fmt.Errorf("push service %s answered %d: %s", hostOf(sub.Endpoint), resp.StatusCode, strings.TrimSpace(string(said)))
	}
	return false, nil
}

func hostOf(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		return u.Host
	}
	return "?"
}

// pushSeal encrypts a message for one browser (RFC 8291, aes128gcm of RFC
// 8188 with a single record): the sender's one-time key and salt lead, so
// that the browser can derive the same key from its own.
func pushSeal(plain, uaPublic, auth []byte, own *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	secret, err := own.ECDH(ua)
	if err != nil {
		return nil, err
	}
	ownPublic := own.PublicKey().Bytes()
	prk, err := hkdf.Extract(sha256.New, secret, auth)
	if err != nil {
		return nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prk, "WebPush: info\x00"+string(uaPublic)+string(ownPublic), 32)
	if err != nil {
		return nil, err
	}
	if prk, err = hkdf.Extract(sha256.New, ikm, salt); err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	const record = 4096
	if len(plain)+1+gcm.Overhead() > record-16-4-1-len(ownPublic) {
		return nil, errors.New("the message is too long for one push record")
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, record)
	out = append(out, byte(len(ownPublic)))
	out = append(out, ownPublic...)
	return gcm.Seal(out, nonce, append(append([]byte{}, plain...), 2), nil), nil // 2: the last record
}

// vapid signs the short-lived token that tells a push service which server
// sends (RFC 8292), and returns it with the server's public key.
func vapid(key *ecdsa.PrivateKey, endpoint, contact string, now time.Time) (token, public string, err error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", "", err
	}
	if contact == "" {
		contact = "mailto:gtd@localhost"
	}
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": contact})
	signed := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, sg, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sg.FillBytes(sig[32:])
	pub, err := key.PublicKey.ECDH()
	if err != nil {
		return "", "", err
	}
	return signed + "." + b64.EncodeToString(sig), b64.EncodeToString(pub.Bytes()), nil
}
