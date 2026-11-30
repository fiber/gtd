// Package linkc is the connecting side of a link: how a program reaches a
// gtd server with a link's code. The server uses it for its links to other
// servers (web/linkhttp.go), and the agent runner (gtdtool agent) to collect
// its work. It knows nothing of storage or of the web UI.
//
// TLS is not trusted to keep a link private: a company proxy may open it. So
// every request and every answer is sealed between the two ends themselves
// (NaCl box: X25519, XSalsa20, Poly1305) and travels as one opaque binary
// POST to /api/v1/link. What is sealed is the ordinary API request, token
// included. The reachable side's public key is part of the code its user
// carries over by hand ("gtd_…~<key>"); the connecting side's key comes with
// each request, and the first one that arrives with a token is pinned to it.
package linkc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/nacl/box"
	"golang.org/x/net/websocket"
)

const (
	// Prefix is the path a gtd server is reached under where a URL names none.
	Prefix = "/gtd"
	// WakePing keeps the WebSocket alive through proxies.
	WakePing = 25 * time.Second
	// MaxSealed bounds a sealed message.
	MaxSealed = 64 << 20
)

// ErrSealed: what arrived was not sealed for this end, or was changed.
var ErrSealed = errors.New("the sealed message cannot be opened")

// Error is one of the short answers of a link ("link.token", "link.pinned",
// "link.sealed", "link.unreachable", "link.no_gtd", "link.url", "link.code"):
// a key the caller puts into its reader's words.
type Error struct{ Key string }

func (e *Error) Error() string { return e.Key }

// Seal seals msg for peer with a fresh nonce, which goes first.
func Seal(msg []byte, peer, priv *[32]byte) []byte {
	var nonce [24]byte
	rand.Read(nonce[:])
	return box.Seal(nonce[:], msg, &nonce, peer, priv)
}

// Unseal opens what Seal made.
func Unseal(data []byte, peer, priv *[32]byte) ([]byte, error) {
	if len(data) < 24+box.Overhead {
		return nil, ErrSealed
	}
	msg, ok := box.Open(nil, data[24:], (*[24]byte)(data[:24]), peer, priv)
	if !ok {
		return nil, ErrSealed
	}
	return msg, nil
}

// BoxPublic is the public half of a sealing key.
func BoxPublic(priv *[32]byte) *[32]byte {
	k, err := ecdh.X25519().NewPrivateKey(priv[:])
	if err != nil {
		panic(err) // 32 bytes are always a key
	}
	return (*[32]byte)(k.PublicKey().Bytes())
}

// SplitCode takes a code apart. The key is empty for a bare token.
func SplitCode(code string) (token, key string) {
	token, key, _ = strings.Cut(strings.TrimSpace(code), "~")
	return token, key
}

// CleanURL checks a link's URL and returns its base, without a trailing
// slash: https, or http to this machine only (a token must not travel in the
// clear).
func CleanURL(raw string) (string, error) {
	bad := &Error{"link.url"}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", bad
	}
	host := u.Hostname()
	local := host == "localhost" || net.ParseIP(host).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", bad
	}
	path := strings.TrimRight(u.Path, "/")
	if path == "" {
		path = Prefix
	}
	return u.Scheme + "://" + u.Host + path, nil
}

// Transport sends each request sealed to the other gtd.
type Transport struct {
	URL  string // the other gtd, with its path
	Peer *[32]byte
	Priv *[32]byte
	Next http.RoundTripper
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("X-Link-Time", strconv.FormatInt(time.Now().Unix(), 10))
	var plain bytes.Buffer
	if err := req.Write(&plain); err != nil {
		return nil, err
	}
	body := append(BoxPublic(t.Priv)[:], Seal(plain.Bytes(), t.Peer, t.Priv)...)
	out, err := http.NewRequestWithContext(req.Context(), "POST", t.URL+"/api/v1/link", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	out.Header.Set("Content-Type", "application/octet-stream")
	resp, err := t.Next.RoundTrip(out)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxSealed))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		// Not from gtd's sealed door: a proxy's page, a wrong path. It is
		// reported by its status and trusted for nothing else.
		return &http.Response{StatusCode: resp.StatusCode, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data)), Request: req}, nil
	}
	answer, err := Unseal(data, t.Peer, t.Priv)
	if err != nil {
		return nil, err
	}
	return http.ReadResponse(bufio.NewReader(bytes.NewReader(answer)), req)
}

// Sealed returns an HTTP client that reaches the gtd at url through the
// seal, and what lets go of its idle connections. Requests are made to the
// base "http://gtd"; proxies are taken from the environment.
func Sealed(url, peerKey string, priv *[32]byte) (*http.Client, func(), error) {
	peer, err := base64.RawURLEncoding.DecodeString(peerKey)
	if err != nil || len(peer) != 32 {
		return nil, nil, &Error{"link.code"}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	st := &Transport{URL: url, Peer: (*[32]byte)(peer), Priv: priv, Next: tr}
	return &http.Client{Transport: st, Timeout: 2 * time.Minute}, tr.CloseIdleConnections, nil
}

// Check turns the answer to a link's request into an error, if it is one.
// byURL says that the link is reached by its URL (and not through SSH).
func Check(name string, byURL bool, method, path string, status int, data []byte) error {
	switch {
	case status == http.StatusForbidden && strings.Contains(string(data), "link.pinned"):
		return &Error{"link.pinned"} // the code is in use by another program
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &Error{"link.token"}
	case byURL && status == http.StatusBadRequest && strings.Contains(string(data), ErrSealed.Error()):
		return &Error{"link.sealed"} // the other gtd could not open what we sent
	case byURL && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed):
		return &Error{"link.no_gtd"} // a web server, but no gtd at this path
	case status != http.StatusOK:
		return fmt.Errorf("linked server %q: %s %s: status %d: %s", name, method, path, status, bytes.TrimSpace(data))
	}
	return nil
}

// OpenWake fetches a ticket with do and opens the link's WebSocket with it,
// through the proxy the environment names for the URL, if any.
func OpenWake(ctx context.Context, do func(method, path, contentType string, body io.Reader) ([]byte, error), linkURL, name string) (*websocket.Conn, error) {
	data, err := do("POST", "/api/v1/outbox/ticket", "", nil)
	if err != nil {
		return nil, err
	}
	var t struct{ Ticket string }
	if err := json.Unmarshal(data, &t); err != nil || t.Ticket == "" {
		return nil, fmt.Errorf("link %q: no ticket for the WebSocket", name)
	}
	u, err := url.Parse(linkURL)
	if err != nil {
		return nil, err
	}
	proxy, err := http.ProxyFromEnvironment(&http.Request{URL: u})
	if err != nil {
		return nil, err
	}
	conn, err := DialThrough(ctx, proxy, u)
	if err != nil {
		return nil, err
	}
	ws := "ws" + strings.TrimPrefix(linkURL, "http") + "/api/v1/outbox/wake?ticket=" + t.Ticket // http → ws, https → wss
	cfg, err := websocket.NewConfig(ws, u.Scheme+"://"+u.Host)
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	sock, err := websocket.NewClient(cfg, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return sock, nil
}

// DialThrough connects to the host of u, directly or through an HTTP proxy
// (CONNECT), and starts TLS for https.
func DialThrough(ctx context.Context, proxy, u *url.URL) (net.Conn, error) {
	target := u.Host
	if u.Port() == "" {
		target = net.JoinHostPort(u.Hostname(), map[string]string{"https": "443", "http": "80"}[u.Scheme])
	}
	// Dialled as the sealed requests are: with the default transport's
	// dialer and TLS settings, where it has its own.
	d := struct {
		DialContext func(context.Context, string, string) (net.Conn, error)
	}{(&net.Dialer{Timeout: 15 * time.Second}).DialContext}
	tlsCfg := &tls.Config{}
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		if tr.DialContext != nil {
			d.DialContext = tr.DialContext
		}
		if tr.TLSClientConfig != nil {
			tlsCfg = tr.TLSClientConfig.Clone()
		}
	}
	var conn net.Conn
	var err error
	if proxy == nil {
		conn, err = d.DialContext(ctx, "tcp", target)
	} else {
		if proxy.Scheme != "http" {
			return nil, fmt.Errorf("proxy %s: only http proxies are supported for the WebSocket", proxy.Redacted())
		}
		addr := proxy.Host
		if proxy.Port() == "" {
			addr = net.JoinHostPort(proxy.Hostname(), "80")
		}
		if conn, err = d.DialContext(ctx, "tcp", addr); err == nil {
			err = connect(conn, proxy, target)
		}
	}
	if err != nil {
		if conn != nil {
			conn.Close()
		}
		return nil, err
	}
	if u.Scheme == "https" {
		tlsCfg.ServerName, tlsCfg.NextProtos = u.Hostname(), nil // HTTP/1.1: a WebSocket follows
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		conn = tc
	}
	return conn, nil
}

// connect asks an HTTP proxy for a tunnel to target.
func connect(conn net.Conn, proxy *url.URL, target string) error {
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	defer conn.SetDeadline(time.Time{})
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if proxy.User != nil {
		pass, _ := proxy.User.Password()
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(proxy.User.Username()+":"+pass)) + "\r\n"
	}
	if _, err := io.WriteString(conn, req+"\r\n"); err != nil {
		return err
	}
	// Nothing follows the proxy's answer until this side speaks, so the
	// reader's buffer holds nothing of the tunnel.
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "CONNECT"})
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("proxy %s: CONNECT %s: %s", proxy.Host, target, resp.Status)
	}
	return nil
}

// Client is the connecting side of a link for a program that is not a gtd
// server itself: the agent runner. It reaches the gtd server the link's code
// came from, by that server's URL, and may do there what the link's token
// may: collect from its outbox, and deliver captures and notes.
//
// A code with a sealing key ("gtd_…~<key>", what a running daemon hands
// out) is used through the seal: the token and everything else stay unread
// on the way, and the first use pins the token to this client's key. A bare
// token is sent as it is, over https or to this machine only.
type Client struct {
	url, token string
	base       string
	http       *http.Client
	close      func()
}

// NewClient makes a client for the gtd at rawURL with a link's code. key is
// this program's own sealing key; it must stay the same between runs,
// because the server accepts the code from the first key only.
func NewClient(rawURL, code string, key *[32]byte) (*Client, error) {
	u, err := CleanURL(rawURL)
	if err != nil {
		return nil, err
	}
	c := &Client{url: u}
	var peer string
	if c.token, peer = SplitCode(code); !strings.HasPrefix(c.token, "gtd_") {
		return nil, &Error{"link.token"}
	}
	if peer != "" {
		c.base = "http://gtd"
		c.http, c.close, err = Sealed(u, peer, key)
		return c, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	c.base, c.http, c.close = u, &http.Client{Transport: tr, Timeout: 2 * time.Minute}, tr.CloseIdleConnections
	return c, nil
}

// Do sends one API request, such as GET /api/v1/outbox, and returns the
// answer's body. Anything but a 200 is an error.
func (c *Client) Do(method, path, contentType string, body io.Reader) ([]byte, error) {
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrSealed) {
			return nil, &Error{"link.sealed"} // not the server the code came from, or changed on the way
		}
		return nil, &Error{"link.unreachable"}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 30<<20))
	if err != nil {
		return nil, err
	}
	if err := Check("gtd", true, method, path, resp.StatusCode, data); err != nil {
		return nil, err
	}
	return data, nil
}

// Close lets go of idle connections.
func (c *Client) Close() { c.close() }

// Wake reports on the returned channel when the server says that something
// was put into the outbox. It keeps the link's WebSocket open, and opens it
// again when it breaks, until ctx ends. Nothing depends on it: where the
// WebSocket cannot be opened, the channel stays silent and the caller's own
// regular look remains.
func (c *Client) Wake(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	tell := func() {
		select {
		case out <- struct{}{}:
		default:
		}
	}
	go func() {
		wait := 5 * time.Second
		for ctx.Err() == nil {
			if ws, err := OpenWake(ctx, c.Do, c.url, "gtd"); err == nil {
				wait = 5 * time.Second
				stop := context.AfterFunc(ctx, func() { ws.Close() })
				tell() // what was put there while nobody listened
				for {
					var msg string
					ws.SetReadDeadline(time.Now().Add(3 * WakePing))
					if websocket.Message.Receive(ws, &msg) != nil {
						break
					}
					if msg == "wake" {
						tell()
					}
				}
				stop()
				ws.Close()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(2*wait, 5*time.Minute)
		}
	}()
	return out
}
