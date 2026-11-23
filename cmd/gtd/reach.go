package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
	"golang.org/x/crypto/ssh"
)

// A server at home, behind a router, made reachable through a gateway
// (gateway.go). The daemon keeps one SSH connection open to the gateway and
// asks it for what arrives for its host name. The gateway passes the
// encrypted connections through as they are; TLS ends here, with a
// certificate this server holds, so the gateway's owner cannot read along.

// reachConfig is the `reach:` section of config.yaml.
type reachConfig struct {
	Gateway    string `yaml:"gateway"`     // host:port where the gateway takes tunnels
	GatewayKey string `yaml:"gateway_key"` // its SSH host key, as it prints it; nothing else is accepted
	Host       string `yaml:"host"`        // the name this server is reachable under

	// The certificate for host. Either Let's Encrypt issues it (accept_tos
	// says that its subscriber agreement is accepted; email is optional and
	// gets expiry notices), or cert and key name PEM files someone else keeps
	// current. The files are read again when they change.
	AcceptTOS bool   `yaml:"accept_tos"`
	Email     string `yaml:"email"`
	Cert      string `yaml:"cert"`
	Key       string `yaml:"key"`
}

// reacher holds the tunnel to the gateway and is the listener on which the
// connections for this server's name arrive.
type reacher struct {
	cfg     reachConfig
	signer  ssh.Signer
	hostKey ssh.PublicKey
	logf    func(format string, a ...any)
	backoff time.Duration // the first wait after a lost tunnel; tests shorten it

	conns chan net.Conn
	done  chan struct{}
	once  sync.Once

	mu   sync.Mutex
	conn ssh.Conn // the tunnel, while it is up
}

func newReacher(cfg reachConfig, signer ssh.Signer, logf func(string, ...any)) (*reacher, error) {
	host := cleanHost(cfg.Host)
	if host == "" {
		return nil, fmt.Errorf("config.yaml: reach.host %q is not a host name", cfg.Host)
	}
	cfg.Host = host
	if _, _, err := net.SplitHostPort(cfg.Gateway); err != nil {
		return nil, fmt.Errorf("config.yaml: reach.gateway %q: want host:port (the gateway's tunnel address, 8622 by default)", cfg.Gateway)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(cfg.GatewayKey))
	if err != nil {
		return nil, fmt.Errorf("config.yaml: reach.gateway_key: %v (want the host key line the gateway prints at its start)", err)
	}
	if signer == nil {
		return nil, errors.New("reach: this server has no SSH key (link_ed25519 in the data directory)")
	}
	return &reacher{cfg: cfg, signer: signer, hostKey: key, logf: logf, backoff: 2 * time.Second,
		conns: make(chan net.Conn), done: make(chan struct{})}, nil
}

// Accept, Close and Addr make the reacher a net.Listener.
func (r *reacher) Accept() (net.Conn, error) {
	select {
	case c := <-r.conns:
		return c, nil
	case <-r.done:
		return nil, net.ErrClosed
	}
}

func (r *reacher) Close() error {
	r.once.Do(func() { close(r.done) })
	r.drop()
	return nil
}

func (r *reacher) Addr() net.Addr { return reachAddr(r.cfg.Host + ":443") }

// drop closes the tunnel, if there is one. The loop in run opens it again
// unless the reacher was closed.
func (r *reacher) drop() {
	r.mu.Lock()
	c := r.conn
	r.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

type reachAddr string

func (a reachAddr) Network() string { return "gateway" }
func (a reachAddr) String() string  { return string(a) }

// run keeps the tunnel up until ctx ends: it connects, serves what comes
// through, and after a loss waits and connects again, a little longer each
// time up to a minute. The reason for a failure is said once, not at every
// attempt.
func (r *reacher) run(ctx context.Context) {
	stop := context.AfterFunc(ctx, func() { r.Close() })
	defer stop()
	wait, last := r.backoff, ""
	for ctx.Err() == nil {
		began := time.Now()
		err := r.tunnel(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > time.Minute {
			wait, last = r.backoff, "" // it was up for a while: start over
		}
		if msg := fmt.Sprint(err); msg != last {
			r.logf("gtd: gateway %s: %v (trying again)", r.cfg.Gateway, err)
			last = msg
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Minute)
	}
}

// tunnel is one life of the connection to the gateway. It returns why it ended.
func (r *reacher) tunnel(ctx context.Context) error {
	d := net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	c, err := d.DialContext(ctx, "tcp", r.cfg.Gateway)
	if err != nil {
		return err
	}
	defer c.Close()
	conn, chans, reqs, err := ssh.NewClientConn(c, r.cfg.Gateway, &ssh.ClientConfig{
		User:              "gtd",
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(r.signer)},
		HostKeyCallback:   ssh.FixedHostKey(r.hostKey), // the key in config.yaml and no other
		HostKeyAlgorithms: []string{r.hostKey.Type()},
		Timeout:           20 * time.Second,
		ClientVersion:     "SSH-2.0-gtd",
	})
	if err != nil {
		return fmt.Errorf("%w (is this server's key listed there? `gtd key` prints it; is reach.gateway_key the gateway's?)", err)
	}
	defer conn.Close()
	go func() { // the gateway's probes
		for req := range reqs {
			if req.WantReply {
				req.Reply(false, nil)
			}
		}
	}()
	ok, _, err := conn.SendRequest("tcpip-forward", true, ssh.Marshal(forwardRequest{Addr: r.cfg.Host, Port: 443}))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("it does not forward %s to this server: gateway.yaml must list this server's key (`gtd key`) for exactly that host", r.cfg.Host)
	}
	r.mu.Lock()
	r.conn = conn
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.conn = nil
		r.mu.Unlock()
	}()
	select {
	case <-r.done: // closed while connecting
		return net.ErrClosed
	default:
	}
	r.logf("gtd: reachable at https://%s/ through gateway %s", r.cfg.Host, r.cfg.Gateway)
	stop := make(chan struct{})
	defer close(stop)
	go sshAlive(conn, gwAlive, stop)
	for nc := range chans {
		if nc.ChannelType() != "forwarded-tcpip" {
			nc.Reject(ssh.UnknownChannelType, "this is a gtd server: it takes connections for its own name only")
			continue
		}
		var f forwardedChannel
		ssh.Unmarshal(nc.ExtraData(), &f)
		ch, chReqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go ssh.DiscardRequests(chReqs)
		from := &net.TCPAddr{IP: net.ParseIP(f.OriginAddr), Port: int(f.OriginPort)}
		select {
		case r.conns <- channelConn(ch, from, r.Addr()):
		case <-r.done:
			ch.Close()
			return net.ErrClosed
		}
	}
	return errors.New("the tunnel was closed")
}

// channelConn makes a tunnel channel a net.Conn with working deadlines, which
// the HTTP server needs: the channel is pumped through an in-memory pipe.
func channelConn(ch ssh.Channel, remote, local net.Addr) net.Conn {
	near, far := net.Pipe()
	var once sync.Once
	closeBoth := func() { once.Do(func() { far.Close(); ch.Close() }) }
	go func() { io.Copy(far, ch); closeBoth() }()
	go func() { io.Copy(ch, far); closeBoth() }()
	return &tunnelConn{Conn: near, remote: remote, local: local}
}

type tunnelConn struct {
	net.Conn
	remote, local net.Addr
}

func (c *tunnelConn) RemoteAddr() net.Addr { return c.remote }
func (c *tunnelConn) LocalAddr() net.Addr  { return c.local }

// reachTLS is the TLS setup for the connections that come through the
// gateway: this server's own certificate for its name, from the files in the
// config or from Let's Encrypt. Only HTTP/1.1 is offered: the WebSocket of
// linked servers needs it, and a personal server gains nothing from HTTP/2.
func reachTLS(dir string, cfg reachConfig) (*tls.Config, error) {
	host := cleanHost(cfg.Host)
	if cfg.Cert != "" || cfg.Key != "" {
		files := &certFiles{cert: cfg.Cert, key: cfg.Key}
		if _, err := files.get(nil); err != nil {
			return nil, fmt.Errorf("config.yaml: reach.cert/reach.key: %w", err)
		}
		return &tls.Config{GetCertificate: files.get, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12}, nil
	}
	if !cfg.AcceptTOS {
		return nil, errors.New("config.yaml: reach needs a certificate for " + host + ": set reach.accept_tos: true to have Let's Encrypt issue one " +
			"(that accepts its subscriber agreement), or name your own in reach.cert and reach.key")
	}
	cache := filepath.Join(dir, "certs")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return nil, err
	}
	m := &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(cache), HostPolicy: autocert.HostWhitelist(host), Email: cfg.Email}
	return &tls.Config{GetCertificate: m.GetCertificate, NextProtos: []string{"http/1.1", acme.ALPNProto}, MinVersion: tls.VersionTLS12}, nil
}

// certFiles serves a certificate from PEM files and reads them again when
// they change, so a renewal by another tool needs no restart.
type certFiles struct {
	cert, key string

	mu    sync.Mutex
	stamp time.Time
	have  *tls.Certificate
}

func (f *certFiles) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	info, err := os.Stat(f.cert)
	if err != nil {
		if f.have != nil {
			return f.have, nil // keep serving the last one read
		}
		return nil, err
	}
	if f.have == nil || !info.ModTime().Equal(f.stamp) {
		c, err := tls.LoadX509KeyPair(f.cert, f.key)
		if err != nil {
			if f.have != nil {
				return f.have, nil
			}
			return nil, err
		}
		f.have, f.stamp = &c, info.ModTime()
	}
	return f.have, nil
}

// serveReach starts the tunnel and the TLS server behind it. It returns at
// once; both stop when ctx ends.
func serveReach(ctx context.Context, r *reacher, tlsCfg *tls.Config, handler http.Handler) {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// The whole internet can knock here: failed handshakes are not news.
		ErrorLog:     log.New(io.Discard, "", 0),
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}, // no HTTP/2
	}
	go srv.Serve(tls.NewListener(r, tlsCfg))
	go r.run(ctx)
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
}
