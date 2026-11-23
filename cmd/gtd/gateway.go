package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

// The gateway makes gtd servers that sit behind a home router reachable
// from the internet, without being able to read what passes.
//
// It runs on a machine with a public address. Each member's server keeps one
// SSH connection open to it (reach.go) and asks, over that connection, to be
// forwarded what arrives for its host name. The gateway reads the first
// message of every incoming TLS connection, the ClientHello, which names the
// host in the clear, and pipes the connection, hello included, down the
// tunnel of the member with that name. TLS ends on the member's server,
// which holds the certificate.
//
// The gateway holds no certificate and no key for any member's name, and
// never sees plaintext. What it does see: which host name is asked for, from
// which address, when, for how long and how many bytes; and which member's
// server is connected from where. Whoever runs it can cut a member off, and
// cannot read or change their traffic without breaking TLS.
//
// The tunnel is SSH because the servers already have an SSH key (the one
// for linked servers) and x/crypto/ssh is in the binary. It is not sshd: the
// only thing a member can ask for is the forward of their own name on port
// 443. No shell, no command, no outgoing connections, no other name.

// gatewayConfig is <dir>/gateway.yaml.
type gatewayConfig struct {
	Tunnels  string          `yaml:"tunnels"`  // where members' servers connect; default :8622
	Listen   string          `yaml:"listen"`   // where TLS for the members arrives; default 127.0.0.1:8443
	Redirect string          `yaml:"redirect"` // optional: plain HTTP that only redirects to https
	Members  []gatewayMember `yaml:"members"`
}

type gatewayMember struct {
	Name string   `yaml:"name"`
	Host string   `yaml:"host"` // the exact name the member is served under
	Keys []string `yaml:"keys"` // SSH public keys of the member's server ("ssh-ed25519 AAAA…")

	keys [][]byte // the keys in wire form
}

var reHostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// cleanHost is a host name as the gateway compares it, or "" if it is not
// one: lower case, no wildcard, no address, no port.
func cleanHost(h string) string {
	h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
	if len(h) > 253 || !reHostName.MatchString(h) {
		return ""
	}
	return h
}

func parseGatewayConfig(data []byte) (gatewayConfig, error) {
	c := gatewayConfig{Tunnels: ":8622", Listen: "127.0.0.1:8443"}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return c, err
	}
	names, hosts, keys := map[string]bool{}, map[string]bool{}, map[string]string{}
	for i := range c.Members {
		m := &c.Members[i]
		if m.Name == "" || names[m.Name] {
			return c, fmt.Errorf("member %d: name %q is empty or used twice", i+1, m.Name)
		}
		names[m.Name] = true
		host := cleanHost(m.Host)
		if host == "" || hosts[host] {
			return c, fmt.Errorf("member %q: host %q is not a plain host name (exact names only, no wildcard, address or port), or is used twice", m.Name, m.Host)
		}
		m.Host = host
		hosts[host] = true
		if len(m.Keys) == 0 {
			return c, fmt.Errorf("member %q: no keys: add the line `gtd key` prints on their server", m.Name)
		}
		for _, line := range m.Keys {
			pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
			if err != nil {
				return c, fmt.Errorf("member %q: key %q: %v", m.Name, line, err)
			}
			wire := pub.Marshal()
			if other := keys[string(wire)]; other != "" {
				return c, fmt.Errorf("member %q: its key is also member %q's: a key names one member", m.Name, other)
			}
			keys[string(wire)] = m.Name
			m.keys = append(m.keys, wire)
		}
	}
	return c, nil
}

// Limits. They are constants: a gateway for a handful of people needs no knobs.
const (
	gwMaxHello     = 64 << 10         // bytes read while looking for the host name
	gwMaxConns     = 2048             // open connections through the gateway
	gwMaxPerMember = 512              // … and to one member
	gwHelloTimeout = 10 * time.Second // for the first message of a connection
	gwIdle         = 10 * time.Minute // a connection on which nothing moved either way is closed (a WebSocket of gtd ticks every 25 s)
	gwAlive        = 30 * time.Second // how often a tunnel is probed
)

type gateway struct {
	dir    string
	signer ssh.Signer
	logf   func(format string, a ...any)

	helloTimeout, idle time.Duration // the limits above; tests shorten them

	mu      sync.Mutex
	cfg     gatewayConfig
	stamp   time.Time // gateway.yaml's modification time when it was read
	size    int64
	tunnels map[string]*gwTunnel // host → the member's live connection
	open    int
}

type gwTunnel struct {
	member string
	host   string
	key    string // the key it came with, in wire form
	conn   *ssh.ServerConn
	open   int // connections piped into it now
}

func newGateway(dir string, logf func(string, ...any)) (*gateway, error) {
	g := &gateway{dir: dir, logf: logf, helloTimeout: gwHelloTimeout, idle: gwIdle, tunnels: map[string]*gwTunnel{}}
	var err error
	if g.signer, err = hostKey(filepath.Join(dir, "gateway_ed25519"), "gtd gateway host key"); err != nil {
		return nil, err
	}
	if err := g.reload(true); err != nil {
		return nil, err
	}
	return g, nil
}

// hostKey loads an ed25519 SSH key from path, and makes it on the first call.
func hostKey(path, comment string) (ssh.Signer, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		block, err := ssh.MarshalPrivateKey(priv, comment)
		if err != nil {
			return nil, err
		}
		data = pem.EncodeToMemory(block)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(data)
}

// reload reads gateway.yaml again if it changed. It is called when a
// member's server logs in and once a minute, so a change takes effect
// without a signal or a restart. A file that does not parse is reported and
// the members stay as they were; tunnels of members that are gone, or whose
// key was taken out, are closed.
func (g *gateway) reload(first bool) error {
	path := filepath.Join(g.dir, "gateway.yaml")
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	g.mu.Lock()
	same := info.ModTime().Equal(g.stamp) && info.Size() == g.size
	g.mu.Unlock()
	if same && !first {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	cfg, err := parseGatewayConfig(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	g.mu.Lock()
	if !first && (cfg.Tunnels != g.cfg.Tunnels || cfg.Listen != g.cfg.Listen || cfg.Redirect != g.cfg.Redirect) {
		g.logf("gtd gateway: gateway.yaml: the listen addresses changed; they take effect at the next start")
		cfg.Tunnels, cfg.Listen, cfg.Redirect = g.cfg.Tunnels, g.cfg.Listen, g.cfg.Redirect
	}
	g.cfg, g.stamp, g.size = cfg, info.ModTime(), info.Size()
	var gone []*gwTunnel
	for host, t := range g.tunnels {
		if m := g.memberOf([]byte(t.key)); m == nil || m.Host != host {
			gone = append(gone, t)
			delete(g.tunnels, host)
		}
	}
	g.mu.Unlock()
	for _, t := range gone {
		g.logf("gtd gateway: tunnel of %s (%s) closed: no longer in gateway.yaml", t.member, t.host)
		t.conn.Close()
	}
	if !first {
		g.logf("gtd gateway: gateway.yaml read again: %d members", len(cfg.Members))
	}
	return nil
}

// memberOf returns the member a key belongs to. The caller holds g.mu.
func (g *gateway) memberOf(key []byte) *gatewayMember {
	for i := range g.cfg.Members {
		for _, k := range g.cfg.Members[i].keys {
			if bytes.Equal(k, key) {
				return &g.cfg.Members[i]
			}
		}
	}
	return nil
}

// serveTunnels takes the members' servers. It returns when ln is closed.
func (g *gateway) serveTunnels(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go g.tunnel(c)
	}
}

// forwardRequest is the payload of tcpip-forward and cancel-tcpip-forward
// (RFC 4254 §7.1).
type forwardRequest struct {
	Addr string
	Port uint32
}

// forwardedChannel is the payload of a forwarded-tcpip channel (RFC 4254 §7.2).
type forwardedChannel struct {
	Addr       string
	Port       uint32
	OriginAddr string
	OriginPort uint32
}

func (g *gateway) tunnel(c net.Conn) {
	defer c.Close()
	if err := g.reload(false); err != nil {
		g.logf("gtd gateway: %v (the members stay as they were)", err)
	}
	from := c.RemoteAddr().String()
	cfg := &ssh.ServerConfig{
		MaxAuthTries:  3,
		ServerVersion: "SSH-2.0-gtd-gateway",
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			m := g.memberOf(key.Marshal())
			if m == nil {
				return nil, fmt.Errorf("key %s is no member's", ssh.FingerprintSHA256(key))
			}
			return &ssh.Permissions{Extensions: map[string]string{"member": m.Name, "host": m.Host, "key": string(key.Marshal())}}, nil
		},
	}
	cfg.AddHostKey(g.signer)
	c.SetDeadline(time.Now().Add(20 * time.Second)) // for the handshake
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		g.logf("gtd gateway: refused %s: %v", from, err)
		return
	}
	c.SetDeadline(time.Time{})
	member, host, key := conn.Permissions.Extensions["member"], conn.Permissions.Extensions["host"], conn.Permissions.Extensions["key"]
	// A member's server opens no channels here: no shell, no command, no
	// connection onwards.
	go func() {
		for ch := range chans {
			g.logf("gtd gateway: refused %s (%s): it asked for a %q channel", member, from, ch.ChannelType())
			ch.Reject(ssh.Prohibited, "the gateway forwards a member's own host name and does nothing else")
		}
	}()
	stop := make(chan struct{})
	defer close(stop)
	go sshAlive(conn, gwAlive, stop)
	up := false
	for req := range reqs {
		switch req.Type {
		case "tcpip-forward":
			var f forwardRequest
			if ssh.Unmarshal(req.Payload, &f) != nil || cleanHost(f.Addr) != host || f.Port != 443 {
				g.logf("gtd gateway: refused %s (%s): it asked for the forward of %q port %d, and may have %s port 443", member, from, f.Addr, f.Port, host)
				req.Reply(false, nil)
				continue
			}
			g.attach(&gwTunnel{member: member, host: host, key: key, conn: conn})
			if !up {
				g.logf("gtd gateway: tunnel up: %s (%s) from %s", member, host, from)
			}
			up = true
			req.Reply(true, nil)
		case "cancel-tcpip-forward":
			g.detach(host, conn)
			req.Reply(true, nil)
		default:
			req.Reply(false, nil) // also answers keep-alive probes
		}
	}
	g.detach(host, conn)
	if up {
		g.logf("gtd gateway: tunnel down: %s (%s)", member, host)
	}
}

// attach makes t the tunnel of its host. One connection per member: a new
// one replaces the old, which is closed.
func (g *gateway) attach(t *gwTunnel) {
	g.mu.Lock()
	old := g.tunnels[t.host]
	g.tunnels[t.host] = t
	g.mu.Unlock()
	if old != nil && old.conn != t.conn {
		old.conn.Close()
	}
}

func (g *gateway) detach(host string, conn *ssh.ServerConn) {
	g.mu.Lock()
	if t := g.tunnels[host]; t != nil && t.conn == conn {
		delete(g.tunnels, host)
	}
	g.mu.Unlock()
}

// sshAlive probes an SSH connection and closes it when the other side stops
// answering, so a tunnel through a dead network path does not linger.
func sshAlive(conn ssh.Conn, every time.Duration, stop <-chan struct{}) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		done := make(chan error, 1)
		go func() {
			_, _, err := conn.SendRequest("keepalive@gtd", true, nil)
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				conn.Close()
				return
			}
		case <-time.After(every):
			conn.Close()
			return
		case <-stop:
			return
		}
	}
}

// serveFront takes the connections from the internet. It returns when ln is
// closed.
func (g *gateway) serveFront(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go g.front(c)
	}
}

// front pipes one incoming connection to the member its ClientHello names.
// Anything else is closed without a word: the gateway cannot speak TLS for a
// name, so there is no error page to send.
func (g *gateway) front(c net.Conn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(g.helloTimeout))
	host, hello, err := readHello(c, gwMaxHello)
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	g.mu.Lock()
	t := g.tunnels[host]
	if t == nil || g.open >= gwMaxConns || t.open >= gwMaxPerMember {
		g.mu.Unlock()
		return
	}
	g.open++
	t.open++
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.open--
		t.open--
		g.mu.Unlock()
	}()
	origin := forwardedChannel{Addr: host, Port: 443}
	if a, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		origin.OriginAddr, origin.OriginPort = a.IP.String(), uint32(a.Port)
	}
	ch, reqs, err := t.conn.OpenChannel("forwarded-tcpip", ssh.Marshal(origin))
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	defer ch.Close()
	if _, err := ch.Write(hello); err != nil {
		return
	}
	pipe(c, ch, g.idle)
}

// pipe copies both ways between an incoming connection and a tunnel channel
// until one side ends, or nothing has moved either way for idle.
func pipe(c net.Conn, ch ssh.Channel, idle time.Duration) {
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	done := make(chan struct{})
	go func() { // member → internet
		defer close(done)
		buf := make([]byte, 32<<10)
		for {
			n, err := ch.Read(buf)
			if n > 0 {
				last.Store(time.Now().UnixNano())
				if _, werr := c.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	buf := make([]byte, 32<<10)
	for { // internet → member
		c.SetReadDeadline(time.Now().Add(idle))
		n, err := c.Read(buf)
		if n > 0 {
			last.Store(time.Now().UnixNano())
			if _, werr := ch.Write(buf[:n]); werr != nil {
				break
			}
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() && time.Since(time.Unix(0, last.Load())) < idle {
				continue // quiet this way, but the member is still sending
			}
			break
		}
	}
	// Both ends are closed, which also ends the other direction.
	c.Close()
	ch.Close()
	<-done
}

// readHello reads the TLS ClientHello from c and returns the host name it
// asks for (lower case) and every byte read, to be passed on. It does not
// answer: the standard library's own parser is run against a connection that
// can only be read, and stopped as soon as it has the hello.
func readHello(c io.Reader, max int) (host string, read []byte, err error) {
	var buf bytes.Buffer
	got := false
	stop := errors.New("hello read")
	srv := tls.Server(readOnly{io.TeeReader(io.LimitReader(c, int64(max)), &buf)}, &tls.Config{
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			host, got = h.ServerName, true
			return nil, stop
		},
	})
	err = srv.Handshake()
	if !got {
		return "", nil, fmt.Errorf("no TLS hello: %w", err)
	}
	if host = cleanHost(host); host == "" {
		return "", nil, errors.New("the hello names no host")
	}
	return host, buf.Bytes(), nil
}

// readOnly is a connection for the TLS parser that can be read and nothing
// else: whatever the parser wants to send is lost.
type readOnly struct{ r io.Reader }

func (c readOnly) Read(p []byte) (int, error)       { return c.r.Read(p) }
func (c readOnly) Write(p []byte) (int, error)      { return 0, io.ErrClosedPipe }
func (c readOnly) Close() error                     { return nil }
func (c readOnly) LocalAddr() net.Addr              { return nil }
func (c readOnly) RemoteAddr() net.Addr             { return nil }
func (c readOnly) SetDeadline(time.Time) error      { return nil }
func (c readOnly) SetReadDeadline(time.Time) error  { return nil }
func (c readOnly) SetWriteDeadline(time.Time) error { return nil }

// redirect answers plain HTTP for a member's name with a redirect to https,
// and everything else with 404. It serves nothing of its own.
func (g *gateway) redirect(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = cleanHost(host)
	g.mu.Lock()
	known := false
	for _, m := range g.cfg.Members {
		known = known || m.Host == host && host != ""
	}
	g.mu.Unlock()
	if !known {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
}

const gatewayUsage = `usage: gtd gateway [-dir d]

Runs the gateway for gtd servers behind a home router (README, "A server at
home, reachable through a gateway"). d (default $GTD_GATEWAY) holds
gateway.yaml and the gateway's host key, which is made at the first start:

  tunnels: ":8622"            # where the members' servers connect (SSH)
  listen: "127.0.0.1:8443"    # where TLS for the members' names arrives
  # redirect: ":80"           # optional: plain HTTP that only redirects to https
  members:
    - name: robin
      host: robin.gw.example.org
      keys: ["ssh-ed25519 AAAA… (what 'gtd key' prints on Robin's server)"]

gateway.yaml is read again when it changes.
`

func cmdGateway(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, gatewayUsage) }
	dir := fs.String("dir", os.Getenv("GTD_GATEWAY"), "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || fs.NArg() != 0 {
		return fmt.Errorf("gateway: want -dir or GTD_GATEWAY, the directory with gateway.yaml\n%s", gatewayUsage)
	}
	var mu sync.Mutex
	logf := func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(stderr, format+"\n", a...)
	}
	g, err := newGateway(*dir, logf)
	if err != nil {
		return err
	}
	tunnels, err := net.Listen("tcp", g.cfg.Tunnels)
	if err != nil {
		return fmt.Errorf("gateway: listen for tunnels on %s: %w", g.cfg.Tunnels, err)
	}
	front, err := net.Listen("tcp", g.cfg.Listen)
	if err != nil {
		return fmt.Errorf("gateway: listen for TLS on %s: %w", g.cfg.Listen, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(stdout, "gtd gateway: host key (members put this line into reach.gateway_key):\n  %s", ssh.MarshalAuthorizedKey(g.signer.PublicKey()))
	fmt.Fprintf(stdout, "gtd gateway: %d members; tunnels on %s, TLS on %s\n", len(g.cfg.Members), tunnels.Addr(), front.Addr())
	if g.cfg.Redirect != "" {
		ln, err := net.Listen("tcp", g.cfg.Redirect)
		if err != nil {
			return fmt.Errorf("gateway: listen for HTTP on %s: %w", g.cfg.Redirect, err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(g.redirect), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 20 * time.Second}
		go srv.Serve(ln)
		defer srv.Close()
		fmt.Fprintf(stdout, "gtd gateway: redirecting HTTP on %s\n", ln.Addr())
	}
	g.run(ctx, tunnels, front)
	return nil
}

// run serves until ctx ends, then closes the listeners and every tunnel.
func (g *gateway) run(ctx context.Context, tunnels, front net.Listener) {
	go g.serveTunnels(tunnels)
	go g.serveFront(front)
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-tick.C:
			if err := g.reload(false); err != nil {
				g.logf("gtd gateway: %v (the members stay as they were)", err)
			}
		}
	}
	tunnels.Close()
	front.Close()
	g.mu.Lock()
	for host, t := range g.tunnels {
		t.conn.Close()
		delete(g.tunnels, host)
	}
	g.mu.Unlock()
}
