package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web"
)

// lockedLog collects what the gateway and the servers say.
type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) logf(format string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(&l.b, format+"\n", a...)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func testSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func keyLine(s ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}

// selfSigned is a certificate for host as a member's server holds it. The
// gateway never gets it or its key.
func selfSigned(t *testing.T, host string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// gwTest is a gateway on loopback ports with its members' config.
type gwTest struct {
	t       *testing.T
	g       *gateway
	dir     string
	log     *lockedLog
	tunnels string // address for the members' servers
	front   string // address for TLS from "the internet"
	roots   *x509.CertPool
}

type gwEntry struct {
	name, host string
	signer     ssh.Signer
}

func gatewayYAML(entries []gwEntry) string {
	var b strings.Builder
	b.WriteString("tunnels: \"127.0.0.1:0\"\nlisten: \"127.0.0.1:0\"\nmembers:\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "  - name: %s\n    host: %s\n    keys: [%q]\n", e.name, e.host, keyLine(e.signer))
	}
	return b.String()
}

func newTestGateway(t *testing.T, entries ...gwEntry) *gwTest {
	t.Helper()
	gw := &gwTest{t: t, dir: t.TempDir(), log: &lockedLog{}, roots: x509.NewCertPool()}
	if err := os.WriteFile(filepath.Join(gw.dir, "gateway.yaml"), []byte(gatewayYAML(entries)), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := newGateway(gw.dir, gw.log.logf)
	if err != nil {
		t.Fatal(err)
	}
	gw.g = g
	return gw
}

// start runs the gateway. Limits are set on gw.g before it.
func (gw *gwTest) start() {
	gw.t.Helper()
	tunnels, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		gw.t.Fatal(err)
	}
	front, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		gw.t.Fatal(err)
	}
	gw.tunnels, gw.front = tunnels.Addr().String(), front.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { gw.g.run(ctx, tunnels, front); close(done) }()
	gw.t.Cleanup(func() { cancel(); <-done })
}

func (gw *gwTest) up(host string) bool {
	gw.g.mu.Lock()
	defer gw.g.mu.Unlock()
	return gw.g.tunnels[host] != nil
}

func (gw *gwTest) waitUp(host string) {
	gw.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !gw.up(host); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			gw.t.Fatalf("no tunnel for %s:\n%s", host, gw.log)
		}
	}
}

// transport reaches every name at the gateway's front door and trusts the
// members' test certificates, as DNS and a public CA would arrange.
func (gw *gwTest) transport() *http.Transport {
	d := net.Dialer{Timeout: 5 * time.Second}
	return &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return d.DialContext(ctx, "tcp", gw.front) },
		TLSClientConfig: &tls.Config{RootCAs: gw.roots},
	}
}

// browser is a client with its own cookies.
func (gw *gwTest) browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	tr := gw.transport()
	gw.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Jar: jar, Timeout: 10 * time.Second}
}

// gwMember is a gtd server at home: a store with one user, the app, and its
// tunnel to the gateway.
type gwMember struct {
	host string
	cert tls.Certificate
	app  *web.Server
	r    *reacher
}

const gwPassword = "correct horse"

func (gw *gwTest) member(e gwEntry, user string) *gwMember {
	gw.t.Helper()
	st, err := store.Create(gw.t.TempDir(), e.name)
	if err != nil {
		gw.t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte(gwPassword), bcrypt.MinCost)
	if err := st.AddUser(core.User{ID: user, Name: user, Lang: "en", PasswordHash: string(hash)}); err != nil {
		gw.t.Fatal(err)
	}
	app := web.New(st)
	var key [32]byte
	rand.Read(key[:])
	app.BoxKey = &key
	m := &gwMember{host: e.host, cert: selfSigned(gw.t, e.host), app: app}
	gw.roots.AddCert(m.cert.Leaf)
	m.r, err = newReacher(reachConfig{Gateway: gw.tunnels, GatewayKey: keyLine(gw.g.signer), Host: e.host}, e.signer, gw.log.logf)
	if err != nil {
		gw.t.Fatal(err)
	}
	m.r.backoff = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	serveReach(ctx, m.r, &tls.Config{Certificates: []tls.Certificate{m.cert}, NextProtos: []string{"http/1.1"}}, app.Handler())
	gw.t.Cleanup(func() { cancel(); m.r.Close(); st.Close() })
	gw.waitUp(e.host)
	return m
}

// call sends JSON to a member's server by its public name and decodes the answer.
func call(t *testing.T, c *http.Client, method, url string, in, out any) (int, string, *http.Response) {
	t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, url, body)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.Do(req)
	if err != nil {
		return 0, err.Error(), nil
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil && res.StatusCode == 200 {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s %s: %v in %s", method, url, err, data)
		}
	}
	return res.StatusCode, string(data), res
}

func login(t *testing.T, c *http.Client, host, user string) {
	t.Helper()
	if code, body, _ := call(t, c, "POST", "https://"+host+web.Prefix+"/api/v1/login", map[string]string{"user": user, "password": gwPassword}, nil); code != 200 {
		t.Fatalf("login %s at %s: %d %s", user, host, code, body)
	}
}

// TestGatewayPassThrough: each name reaches its own server, which presents
// its own certificate; the gateway passes TLS through and holds nothing of
// it. What is not a member's TLS is closed without a word.
func TestGatewayPassThrough(t *testing.T) {
	robin := gwEntry{"robin", "robin.gw.test", testSigner(t)}
	dana := gwEntry{"dana", "dana.gw.test", testSigner(t)}
	gw := newTestGateway(t, robin, dana)
	gw.g.helloTimeout = 300 * time.Millisecond
	gw.start()
	mr, md := gw.member(robin, "robin"), gw.member(dana, "dana")

	for _, m := range []*gwMember{mr, md} {
		c := gw.browser()
		code, body, res := call(t, c, "GET", "https://"+m.host+web.Prefix+"/api/v1/me", nil, nil)
		if code != 401 {
			t.Fatalf("%s without a session: %d %s", m.host, code, body)
		}
		// The certificate seen is the member's own, whose key only its server has.
		if got := res.TLS.PeerCertificates[0].Raw; !bytes.Equal(got, m.cert.Certificate[0]) {
			t.Errorf("%s presented another certificate", m.host)
		}
		if res.TLS.ServerName != m.host || res.Proto != "HTTP/1.1" {
			t.Errorf("%s: name %q, %s", m.host, res.TLS.ServerName, res.Proto)
		}
	}
	// Each server knows its own user only, and the session cookie is Secure.
	c := gw.browser()
	login(t, c, mr.host, "robin")
	if code, _, _ := call(t, c, "POST", "https://"+md.host+web.Prefix+"/api/v1/login", map[string]string{"user": "robin", "password": gwPassword}, nil); code != 401 {
		t.Errorf("robin logging in at dana's server: %d", code)
	}
	var me struct{ User struct{ ID string } }
	code, body, _ := call(t, c, "GET", "https://"+mr.host+web.Prefix+"/api/v1/me", nil, &me)
	if code != 200 || me.User.ID != "robin" {
		t.Errorf("robin's session through the gateway: %d %s", code, body)
	}
	_, _, res := call(t, gw.browser(), "POST", "https://"+mr.host+web.Prefix+"/api/v1/login", map[string]string{"user": "robin", "password": gwPassword}, nil)
	if cs := res.Cookies(); len(cs) != 1 || !cs[0].Secure {
		t.Errorf("the session cookie over TLS: %+v", cs)
	}
	// The app's pages come through too.
	if code, body, _ := call(t, c, "GET", "https://"+mr.host+web.Prefix+"/", nil, nil); code != 200 || !strings.Contains(body, "<gtd-app") {
		t.Errorf("the app shell: %d %.80s", code, body)
	}

	// closed says how the gateway treats a connection that is not for a member: it ends, and nothing was sent.
	closed := func(name string, hello func(net.Conn)) {
		t.Helper()
		conn, err := net.DialTimeout("tcp", gw.front, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		hello(conn)
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		if n, err := conn.Read(make([]byte, 64)); n != 0 || err == nil || strings.Contains(err.Error(), "timeout") {
			t.Errorf("%s: read %d bytes, %v; want the connection closed with nothing sent", name, n, err)
		}
	}
	closed("an unknown name", func(c net.Conn) {
		go tls.Client(c, &tls.Config{ServerName: "nobody.gw.test", InsecureSkipVerify: true}).Handshake()
	})
	closed("a member that is not connected", func(c net.Conn) {
		go tls.Client(c, &tls.Config{ServerName: "kim.gw.test", InsecureSkipVerify: true}).Handshake()
	})
	closed("TLS without a name", func(c net.Conn) {
		go tls.Client(c, &tls.Config{InsecureSkipVerify: true}).Handshake()
	})
	closed("plain HTTP", func(c net.Conn) { io.WriteString(c, "GET / HTTP/1.1\r\nHost: robin.gw.test\r\n\r\n") })
	closed("silence", func(c net.Conn) {}) // cut off after the hello's timeout
	closed("a hello that never ends", func(c net.Conn) {
		go func() {
			rec := append([]byte{0x16, 0x03, 0x01, 0x40, 0x00, 0x01, 0x00, 0xff, 0xff}, make([]byte, 0x4000-4)...)
			for i := 0; i < 8; i++ {
				if _, err := c.Write(rec); err != nil {
					return
				}
				rec = append([]byte{0x16, 0x03, 0x01, 0x40, 0x00}, make([]byte, 0x4000)...)
			}
		}()
	})
	if l := gw.log.String(); strings.Contains(l, "nobody.gw.test") || strings.Contains(l, "GET /") {
		t.Errorf("the gateway logs what knocks:\n%s", l)
	}
}

// TestGatewayTunnelRules: only a listed key gets in, and it gets the forward
// of its own name on port 443 and nothing else.
func TestGatewayTunnelRules(t *testing.T) {
	robin := gwEntry{"robin", "robin.gw.test", testSigner(t)}
	dana := gwEntry{"dana", "dana.gw.test", testSigner(t)}
	gw := newTestGateway(t, robin, dana)
	gw.start()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dial := func(signer ssh.Signer, host, gatewayKey string) error {
		r, err := newReacher(reachConfig{Gateway: gw.tunnels, GatewayKey: gatewayKey, Host: host}, signer, gw.log.logf)
		if err != nil {
			t.Fatal(err)
		}
		go func() { time.Sleep(300 * time.Millisecond); r.Close() }() // a tunnel that came up is ended
		return r.tunnel(ctx)
	}
	real := keyLine(gw.g.signer)
	if err := dial(testSigner(t), "robin.gw.test", real); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Errorf("a key that is not listed: %v", err)
	}
	if err := dial(robin.signer, "dana.gw.test", real); err == nil || !strings.Contains(err.Error(), "does not forward dana.gw.test") {
		t.Errorf("robin's key asking for dana's name: %v", err)
	}
	if err := dial(robin.signer, "robin.gw.test", keyLine(testSigner(t))); err == nil || !strings.Contains(err.Error(), "host key") {
		t.Errorf("a gateway with another host key than the pinned one: %v", err)
	}
	if gw.up("robin.gw.test") || gw.up("dana.gw.test") {
		t.Error("a refused attempt left a tunnel")
	}
	if err := dial(robin.signer, "Robin.GW.test", real); err == nil || strings.Contains(err.Error(), "does not forward") || strings.Contains(err.Error(), "authenticate") {
		t.Errorf("robin's own name, in other case: %v", err) // it came up, and was closed by the test
	}

	// With a plain SSH client: no shell, no command, no connection onwards, no other port.
	client, err := ssh.Dial("tcp", gw.tunnels, &ssh.ClientConfig{User: "x", Auth: []ssh.AuthMethod{ssh.PublicKeys(robin.signer)},
		HostKeyCallback: ssh.FixedHostKey(gw.g.signer.PublicKey()), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if s, err := client.NewSession(); err == nil {
		s.Close()
		t.Error("the gateway opened a session")
	}
	if c, err := client.Dial("tcp", "127.0.0.1:22"); err == nil {
		c.Close()
		t.Error("the gateway connected onwards")
	}
	for _, f := range []forwardRequest{{"robin.gw.test", 80}, {"robin.gw.test", 0}, {"dana.gw.test", 443}, {"0.0.0.0", 443}, {"", 443}, {"*.gw.test", 443}} {
		if ok, _, err := client.SendRequest("tcpip-forward", true, ssh.Marshal(f)); ok || err != nil {
			t.Errorf("forward of %q port %d: granted %v, %v", f.Addr, f.Port, ok, err)
		}
	}
	if ok, _, _ := client.SendRequest("no-such-request", true, nil); ok {
		t.Error("an unknown request was granted")
	}
	if ok, _, err := client.SendRequest("tcpip-forward", true, ssh.Marshal(forwardRequest{"robin.gw.test", 443})); !ok || err != nil {
		t.Errorf("robin's own forward: %v %v", ok, err)
	}
	if !gw.up("robin.gw.test") {
		t.Error("no tunnel after the forward was granted")
	}
	if ok, _, _ := client.SendRequest("cancel-tcpip-forward", true, ssh.Marshal(forwardRequest{"robin.gw.test", 443})); !ok || gw.up("robin.gw.test") {
		t.Error("the forward was not taken back")
	}
	for _, want := range []string{"refused", "is no member's", `asked for a "session" channel`, `asked for a "direct-tcpip" channel`, `asked for the forward of "dana.gw.test" port 443`} {
		if !strings.Contains(gw.log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, gw.log)
		}
	}
}

// TestGatewayTunnelLife: a member's second connection replaces the first, a
// lost tunnel comes back by itself, and a member taken out of gateway.yaml is
// cut off without a restart.
func TestGatewayTunnelLife(t *testing.T) {
	robin := gwEntry{"robin", "robin.gw.test", testSigner(t)}
	dana := gwEntry{"dana", "dana.gw.test", testSigner(t)}
	gw := newTestGateway(t, robin, dana)
	gw.start()
	mr, md := gw.member(robin, "robin"), gw.member(dana, "dana")
	reach := func(host string) int {
		code, _, _ := call(t, gw.browser(), "GET", "https://"+host+web.Prefix+"/api/v1/me", nil, nil)
		return code
	}
	eventually := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not happen:\n%s", what, gw.log)
			}
		}
	}
	if reach(mr.host) != 401 || reach(md.host) != 401 {
		t.Fatal("the members are not reachable to begin with")
	}

	// The tunnel is lost: nothing gets through, then the server is back by itself.
	mr.r.backoff = time.Second
	mr.r.drop()
	if code := reach(mr.host); code != 0 {
		t.Errorf("right after the tunnel was lost: %d", code)
	}
	if reach(md.host) != 401 {
		t.Error("dana's server suffered from robin's lost tunnel")
	}
	eventually("robin's server coming back", func() bool { return reach(mr.host) == 401 })
	mr.r.backoff = 50 * time.Millisecond

	// A second connection with robin's key takes the name over; the first is closed.
	mr.r.mu.Lock()
	first := mr.r.conn
	mr.r.mu.Unlock()
	client, err := ssh.Dial("tcp", gw.tunnels, &ssh.ClientConfig{User: "x", Auth: []ssh.AuthMethod{ssh.PublicKeys(robin.signer)},
		HostKeyCallback: ssh.FixedHostKey(gw.g.signer.PublicKey()), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _, _ := client.SendRequest("tcpip-forward", true, ssh.Marshal(forwardRequest{"robin.gw.test", 443})); !ok {
		t.Fatal("the second connection was not granted the forward")
	}
	if err := first.Wait(); err == nil {
		t.Error("the first connection ended without a reason")
	}
	client.Close()
	eventually("robin's server taking its name back", func() bool { return reach(mr.host) == 401 })

	// Dana is taken out of gateway.yaml: cut off when the file is read again.
	path := filepath.Join(gw.dir, "gateway.yaml")
	if err := os.WriteFile(path, []byte(gatewayYAML([]gwEntry{robin})), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Second)
	os.Chtimes(path, later, later)
	if err := gw.g.reload(false); err != nil {
		t.Fatal(err)
	}
	eventually("dana being cut off", func() bool { return !gw.up(md.host) && reach(md.host) == 0 })
	if reach(mr.host) != 401 {
		t.Error("robin was cut off with dana")
	}
	// A file that does not parse changes nothing.
	os.WriteFile(path, []byte("members: [{name: x, host: \"*.gw.test\", keys: [nope]}]"), 0o600)
	later = later.Add(3 * time.Second)
	os.Chtimes(path, later, later)
	if err := gw.g.reload(false); err == nil {
		t.Error("a broken gateway.yaml was accepted")
	}
	if reach(mr.host) != 401 {
		t.Error("a broken gateway.yaml cut robin off")
	}
}

// TestLinkThroughGateway: two servers at home, both behind one gateway, are
// linked like any two servers: sealed requests and the WebSocket that wakes
// the other side both go through the gateway.
func TestLinkThroughGateway(t *testing.T) {
	robin := gwEntry{"robin", "robin.gw.test", testSigner(t)}
	dana := gwEntry{"dana", "dana.gw.test", testSigner(t)}
	gw := newTestGateway(t, robin, dana)
	gw.start()
	mr, md := gw.member(robin, "robin"), gw.member(dana, "dana")
	// Server to server, names resolve to the gateway and the test
	// certificates are trusted, as on the internet with DNS and a public CA.
	old := http.DefaultTransport
	http.DefaultTransport = gw.transport()
	t.Cleanup(func() { http.DefaultTransport = old })

	rb, db := gw.browser(), gw.browser()
	login(t, rb, mr.host, "robin")
	login(t, db, md.host, "dana")
	ru, du := "https://"+mr.host+web.Prefix, "https://"+md.host+web.Prefix
	var links struct {
		Links []struct{ Name, Token string }
	}
	// Dana's server waits for robin's; robin's connects with the code.
	if code, body, _ := call(t, db, "POST", du+"/api/v1/me/links", map[string]string{"name": "robin"}, &links); code != 200 || len(links.Links) != 1 {
		t.Fatalf("dana's side of the link: %d %s", code, body)
	}
	if code, body, _ := call(t, rb, "POST", ru+"/api/v1/me/links", map[string]string{"name": "dana", "ssh": du + "/", "token": links.Links[0].Token}, nil); code != 200 {
		t.Fatalf("robin's side of the link: %d %s", code, body)
	}
	// Robin's daemon: the watcher on the WebSocket, and a sync whenever it is kicked. No timer.
	ctx, cancel := context.WithCancel(context.Background())
	mr.app.Kick = make(chan struct{}, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-ctx.Done():
				return
			case <-mr.app.Kick:
				mr.app.SyncLinks(ctx)
			}
		}
	}()
	watched := make(chan struct{})
	go func() { mr.app.WatchLinks(ctx); close(watched) }()
	t.Cleanup(func() { cancel(); <-stopped; <-watched })

	inbox := func(c *http.Client, base string) string {
		var in struct {
			Captures []struct{ Title string }
		}
		call(t, c, "GET", base+"/api/v1/inbox", nil, &in)
		var titles []string
		for _, x := range in.Captures {
			titles = append(titles, x.Title)
		}
		return strings.Join(titles, " | ")
	}
	arrives := func(c *http.Client, base, title string) {
		t.Helper()
		for deadline := time.Now().Add(8 * time.Second); !strings.Contains(inbox(c, base), title); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%q did not arrive at %s (inbox: %s)\n%s", title, base, inbox(c, base), gw.log)
			}
		}
	}
	// Robin → Dana: a sealed request through the gateway.
	if code, body, _ := call(t, rb, "POST", ru+"/api/v1/capture", map[string]any{"text": "for dana, from home", "link": "dana"}, nil); code != 200 {
		t.Fatalf("capture for dana: %d %s", code, body)
	}
	arrives(db, du, "for dana, from home")
	// Dana → Robin: it waits at dana's until robin's server is woken over the WebSocket.
	if code, body, _ := call(t, db, "POST", du+"/api/v1/capture", map[string]any{"text": "the first for robin", "link": "robin"}, nil); code != 200 {
		t.Fatalf("capture for robin: %d %s", code, body)
	}
	arrives(rb, ru, "the first for robin")
	time.Sleep(300 * time.Millisecond) // nothing is pending now: only a wake can bring the next one
	call(t, db, "POST", du+"/api/v1/capture", map[string]any{"text": "the second for robin", "link": "robin"}, nil)
	arrives(rb, ru, "the second for robin")
}

// helloFor is the first flight a TLS client sends for cfg.
func helloFor(t *testing.T, cfg *tls.Config) []byte {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go tls.Client(a, cfg).Handshake()
	b.SetReadDeadline(time.Now().Add(2 * time.Second))
	head := make([]byte, 5)
	if _, err := io.ReadFull(b, head); err != nil {
		t.Fatal(err)
	}
	rest := make([]byte, int(head[3])<<8|int(head[4]))
	if _, err := io.ReadFull(b, rest); err != nil {
		t.Fatal(err)
	}
	return append(head, rest...)
}

func TestReadHello(t *testing.T) {
	plain := helloFor(t, &tls.Config{ServerName: "robin.gw.test"})
	for _, c := range []struct {
		name string
		in   []byte
		host string // "" → refused
	}{
		{"a name", plain, "robin.gw.test"},
		{"a name in capitals", helloFor(t, &tls.Config{ServerName: "Robin.GW.Test"}), "robin.gw.test"},
		{"with ALPN and only TLS 1.2", helloFor(t, &tls.Config{ServerName: "dana.gw.test", NextProtos: []string{"h2", "http/1.1"}, MaxVersion: tls.VersionTLS12}), "dana.gw.test"},
		{"the hello and what follows it", append(bytes.Clone(plain), 0x17, 0x03, 0x03, 0x00, 0x01, 0x00), "robin.gw.test"},
		{"no name", helloFor(t, &tls.Config{InsecureSkipVerify: true}), ""},
		{"an address, which clients do not send as a name", helloFor(t, &tls.Config{ServerName: "192.0.2.7", InsecureSkipVerify: true}), ""},
		{"a name of one label", helloFor(t, &tls.Config{ServerName: "localhost"}), ""},
		{"nothing", nil, ""},
		{"half a hello", plain[:len(plain)/2], ""},
		{"only a record header", plain[:5], ""},
		{"HTTP", []byte("GET / HTTP/1.1\r\nHost: robin.gw.test\r\n\r\n"), ""},
		{"SSH", []byte("SSH-2.0-OpenSSH_9.6\r\n"), ""},
		{"noise", bytes.Repeat([]byte{0xff, 0x00, 0x16}, 500), ""},
		{"an application record first", append([]byte{0x17, 0x03, 0x03, 0x00, 0x02, 0x01, 0x02}, plain...), ""},
	} {
		host, read, err := readHello(bytes.NewReader(c.in), gwMaxHello)
		if host != c.host || (err == nil) != (c.host != "") {
			t.Errorf("%s: host %q, %v; want %q", c.name, host, err, c.host)
		}
		// Every byte taken is handed on: the member's server must see the hello as it was sent.
		if err == nil && !bytes.HasPrefix(c.in, read) || err == nil && len(read) < len(c.in)/2 {
			t.Errorf("%s: %d bytes read are not the start of the %d sent", c.name, len(read), len(c.in))
		}
	}
	// Reading stops at the limit, whatever is sent.
	big := append([]byte{0x16, 0x03, 0x01, 0x40, 0x00, 0x01, 0x00, 0xff, 0xff}, make([]byte, 1<<20)...)
	r := bytes.NewReader(big)
	if _, _, err := readHello(r, gwMaxHello); err == nil || len(big)-r.Len() > gwMaxHello {
		t.Errorf("an endless hello: %v, %d bytes read", err, len(big)-r.Len())
	}
}

func TestGatewayConfig(t *testing.T) {
	k1, k2 := keyLine(testSigner(t)), keyLine(testSigner(t))
	ok := fmt.Sprintf("members:\n  - {name: robin, host: Robin.GW.example.org., keys: [%q]}\n  - {name: dana, host: dana.gw.example.org, keys: [%q]}\n", k1, k2)
	c, err := parseGatewayConfig([]byte(ok))
	if err != nil || len(c.Members) != 2 || c.Members[0].Host != "robin.gw.example.org" || c.Tunnels != ":8622" || c.Listen != "127.0.0.1:8443" {
		t.Fatalf("a good config: %+v %v", c, err)
	}
	for name, bad := range map[string]string{
		"a wildcard":        fmt.Sprintf("members: [{name: a, host: \"*.gw.example.org\", keys: [%q]}]", k1),
		"an address":        fmt.Sprintf("members: [{name: a, host: 192.0.2.1, keys: [%q]}]", k1),
		"a port":            fmt.Sprintf("members: [{name: a, host: \"a.example.org:443\", keys: [%q]}]", k1),
		"one label":         fmt.Sprintf("members: [{name: a, host: localhost, keys: [%q]}]", k1),
		"no host":           fmt.Sprintf("members: [{name: a, keys: [%q]}]", k1),
		"no name":           fmt.Sprintf("members: [{host: a.example.org, keys: [%q]}]", k1),
		"no keys":           "members: [{name: a, host: a.example.org}]",
		"a key that is not": "members: [{name: a, host: a.example.org, keys: [\"ssh-ed25519 nope\"]}]",
		"a host twice":      fmt.Sprintf("members: [{name: a, host: a.example.org, keys: [%q]}, {name: b, host: A.example.org, keys: [%q]}]", k1, k2),
		"a name twice":      fmt.Sprintf("members: [{name: a, host: a.example.org, keys: [%q]}, {name: a, host: b.example.org, keys: [%q]}]", k1, k2),
		"a key twice":       fmt.Sprintf("members: [{name: a, host: a.example.org, keys: [%q]}, {name: b, host: b.example.org, keys: [%q]}]", k1, k1),
		"not YAML":          "members: [",
	} {
		if _, err := parseGatewayConfig([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// The host key is made once and kept.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "gateway.yaml"), []byte(ok), 0o600)
	g1, err := newGateway(dir, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := newGateway(dir, t.Logf)
	if err != nil || keyLine(g1.signer) != keyLine(g2.signer) {
		t.Errorf("the host key changed between starts: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, "gateway_ed25519")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the host key file: %v %v", info, err)
	}
	if _, err := newGateway(t.TempDir(), t.Logf); err == nil {
		t.Error("a gateway without gateway.yaml started")
	}
}

func TestGatewayRedirect(t *testing.T) {
	gw := newTestGateway(t, gwEntry{"robin", "robin.gw.test", testSigner(t)})
	for _, c := range []struct {
		host, path string
		code       int
		to         string
	}{
		{"robin.gw.test", "/gtd/inbox?x=1", http.StatusPermanentRedirect, "https://robin.gw.test/gtd/inbox?x=1"},
		{"ROBIN.gw.test:80", "/", http.StatusPermanentRedirect, "https://robin.gw.test/"},
		{"other.gw.test", "/", http.StatusNotFound, ""},
		{"", "/", http.StatusNotFound, ""},
	} {
		req := httptest.NewRequest("GET", c.path, nil)
		req.Host = c.host
		rec := httptest.NewRecorder()
		gw.g.redirect(rec, req)
		if rec.Code != c.code || rec.Header().Get("Location") != c.to {
			t.Errorf("%s%s: %d to %q", c.host, c.path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// TestReachSetup: what the daemon needs before it dials a gateway, and the
// certificate from files, which is read again when the files change.
func TestReachSetup(t *testing.T) {
	signer := testSigner(t)
	good := reachConfig{Gateway: "gw.example.org:8622", GatewayKey: keyLine(testSigner(t)), Host: "Robin.gw.example.org"}
	r, err := newReacher(good, signer, t.Logf)
	if err != nil || r.cfg.Host != "robin.gw.example.org" || r.Addr().String() != "robin.gw.example.org:443" {
		t.Fatalf("a good reach section: %v", err)
	}
	for name, change := range map[string]func(*reachConfig){
		"no port on the gateway": func(c *reachConfig) { c.Gateway = "gw.example.org" },
		"no gateway key":         func(c *reachConfig) { c.GatewayKey = "" },
		"a host with a path":     func(c *reachConfig) { c.Host = "gw.example.org/gtd/robin" },
		"a wildcard host":        func(c *reachConfig) { c.Host = "*.gw.example.org" },
	} {
		c := good
		change(&c)
		if _, err := newReacher(c, signer, t.Logf); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := newReacher(good, nil, t.Logf); err == nil {
		t.Error("a reacher without this server's key")
	}

	dir := t.TempDir()
	// No certificate without a word about where it comes from.
	if _, err := reachTLS(dir, good); err == nil || !strings.Contains(err.Error(), "accept_tos") {
		t.Errorf("no certificate source: %v", err)
	}
	withLE := good
	withLE.AcceptTOS = true
	cfg, err := reachTLS(dir, withLE)
	if err != nil || cfg.GetCertificate == nil || strings.Join(cfg.NextProtos, " ") != "http/1.1 acme-tls/1" {
		t.Fatalf("Let's Encrypt setup: %v %+v", err, cfg)
	}
	if info, err := os.Stat(filepath.Join(dir, "certs")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the certificate cache: %v %v", info, err)
	}
	// Another name than this server's is refused before anything is asked of Let's Encrypt.
	if _, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "other.example.org"}); err == nil {
		t.Error("a certificate for a foreign name")
	}

	write := func(c tls.Certificate) {
		t.Helper()
		key, _ := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
		os.WriteFile(filepath.Join(dir, "cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]}), 0o600)
		os.WriteFile(filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600)
	}
	files := good
	files.Cert, files.Key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := reachTLS(dir, files); err == nil {
		t.Error("certificate files that do not exist")
	}
	first := selfSigned(t, "robin.gw.example.org")
	write(first)
	cfg, err = reachTLS(dir, files)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.GetCertificate(nil)
	if err != nil || !bytes.Equal(got.Certificate[0], first.Certificate[0]) {
		t.Fatalf("the certificate from the files: %v", err)
	}
	second := selfSigned(t, "robin.gw.example.org")
	write(second)
	later := time.Now().Add(3 * time.Second)
	os.Chtimes(files.Cert, later, later)
	if got, err = cfg.GetCertificate(nil); err != nil || !bytes.Equal(got.Certificate[0], second.Certificate[0]) {
		t.Errorf("the renewed certificate was not picked up: %v", err)
	}
	os.Remove(files.Cert)
	if got, err = cfg.GetCertificate(nil); err != nil || !bytes.Equal(got.Certificate[0], second.Certificate[0]) {
		t.Errorf("with the file gone, the last certificate read is not kept: %v", err)
	}
}

// TestKeyCommand: `gtd key` prints the server's own key, the one a gateway lists.
func TestKeyCommand(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if err := run([]string{"-data", dir, "key"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	signer, err := linkKey(dir)
	if err != nil || out.String() != string(ssh.MarshalAuthorizedKey(signer.PublicKey())) || !strings.HasPrefix(out.String(), "ssh-ed25519 ") {
		t.Errorf("gtd key printed %q (%v)", out.String(), err)
	}
}
