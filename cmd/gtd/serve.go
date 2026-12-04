package main

import (
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"log"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"

	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/embed"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web"
)

// serve runs the daemon: it holds the database lock and serves the API on the
// Unix socket <data_dir>/gtd.sock (mode 0660) for the CLI, and the API plus
// the web UI over HTTP on server.listen (behind nginx for TLS).
func serve(g globals, stdout, stderr io.Writer) error {
	log.SetFlags(0) // the journal has the time
	log.SetOutput(stderr)
	cfg, err := loadConfig(g.data)
	if err != nil {
		return err
	}
	// What config.yaml says wrong is said before anything is started: an
	// error after the background work has begun would close the database
	// under it.
	if err := checkConfig(cfg); err != nil {
		return err
	}
	// The proxy, before anything connects: Go reads it from the environment
	// once, at the first request.
	if cfg.Proxy != "" {
		u, err := url.Parse(cfg.Proxy)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("config.yaml: proxy %q: want an address like http://proxy.example:3128", cfg.Proxy)
		}
		for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
			os.Setenv(name, cfg.Proxy)
		}
	}
	if len(cfg.NoProxy) > 0 {
		os.Setenv("NO_PROXY", strings.Join(cfg.NoProxy, ","))
		os.Setenv("no_proxy", strings.Join(cfg.NoProxy, ","))
	}
	st, err := store.Open(g.data)
	if errors.Is(err, store.ErrNoDB) {
		return fmt.Errorf("%w: create one with `gtd user add --admin --ssh-key <pubkey> <id>`", err)
	}
	if err != nil {
		return err
	}
	defer st.Close()

	// We hold the database lock, so a socket file left here belongs to a dead daemon.
	sock := socketPath(g.data)
	if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(sock) > 100 {
		return fmt.Errorf("socket path %s is %d bytes long, Unix sockets allow about 100: use a shorter data directory", sock, len(sock))
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", sock, err)
	}
	defer os.Remove(sock)
	if err := os.Chmod(sock, 0o660); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if interval := scheduleInterval(cfg.Snapshots.Schedule); interval > 0 {
		go func() {
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			for {
				if name, pruned, err := scheduledSnapshot(st, interval, cfg.Snapshots.Keep); err != nil {
					fmt.Fprintf(stderr, "gtd: scheduled snapshot: %v\n", err)
				} else if name != "" {
					fmt.Fprintf(stdout, "snapshot %s created, %d pruned\n", name, len(pruned))
				}
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		}()
	}

	// Notes that have a place and still say "unsorted", from before a place
	// filed a note: put right once, at start.
	if n, err := st.FileLoose(); err != nil {
		fmt.Fprintf(stderr, "gtd: filing notes: %v\n", err)
	} else if n > 0 {
		fmt.Fprintf(stdout, "gtd: %d notes that had a project or area are filed now\n", n)
	}

	// The trash is emptied at start and every hour: what has lain there
	// for 30 days goes for good.
	go func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			if n, files, err := st.Expunge(st.Now()); err != nil {
				fmt.Fprintf(stderr, "gtd: trash: %v\n", err)
			} else if n > 0 {
				fmt.Fprintf(stdout, "gtd: trash: %d items that lay there for %d days are removed, with %d files\n", n, 30, files)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()

	// The tickler (SPEC §5.6): at start and every minute, since "not
	// before" may name a time of day.
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			now := st.Now()
			if n, err := st.Tickle(now.Format(time.DateOnly), now.Format("15:04")); err != nil {
				fmt.Fprintf(stderr, "gtd: tickler: %v\n", err)
			} else if n > 0 {
				fmt.Fprintf(stdout, "gtd: tickler: %d items resurfaced\n", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()

	app := web.New(st)
	// Embeddings are optional. A model that does not load is reported and the
	// daemon runs without similarity.
	var emb embed.Embedder
	switch cfg.Embed.Provider {
	case "internal":
		if emb, err = embed.NewInternal(cfg.Embed.ModelDir); err != nil {
			fmt.Fprintf(stderr, "gtd: embeddings are off: %v\n", err)
			emb = nil
		}
	case "ollama":
		url := cfg.Embed.URL
		if url == "" {
			url = "http://127.0.0.1:11434"
		}
		emb = embed.NewOllama(url, cfg.Embed.Model)
	case "":
	default:
		// Only the daemon cares: other commands must keep working with a
		// config written for another version.
		fmt.Fprintf(stderr, "gtd: embeddings are off: embed.provider is %q, want internal or ollama\n", cfg.Embed.Provider)
	}
	if emb != nil {
		defer emb.Close()
		svc := embed.New(st, emb)
		if cfg.Similarity.DupThreshold > 0 {
			svc.DupThreshold = cfg.Similarity.DupThreshold
		}
		if cfg.Similarity.SuggestThreshold > 0 {
			svc.SuggestThreshold = cfg.Similarity.SuggestThreshold
		}
		if cfg.Similarity.SearchThreshold > 0 {
			svc.SearchThreshold = cfg.Similarity.SearchThreshold
		}
		svc.Start(ctx)
		// However this function ends, the indexing stops before the model
		// and the database are closed under it.
		defer func() { stop(); svc.Wait() }()
		app.Embed = svc
		fmt.Fprintf(stdout, "gtd: embeddings: %s\n", cfg.Embed.Provider)
	}
	app.SecureCookies = strings.HasPrefix(cfg.Server.BaseURL, "https://")
	app.Admins = cfg.Admins
	app.CalProxy = cfg.Calendars.ViaProxy
	if cfg.Auth.Header != "" {
		// A header counts as a sign-in only if nobody but the web server in
		// front can send it: gtd must listen on this machine alone.
		var trusted []netip.Prefix
		for _, t := range cfg.Auth.Trusted {
			p, err := netip.ParsePrefix(t)
			if a, aerr := netip.ParseAddr(t); aerr == nil {
				p, err = netip.PrefixFrom(a, a.BitLen()), nil
			}
			if err != nil {
				return fmt.Errorf("config.yaml: auth.trusted %q: want an address such as 10.1.2.3 or a network such as 10.1.2.0/24", t)
			}
			trusted = append(trusted, p.Masked())
		}
		host, _, err := net.SplitHostPort(cmp.Or(cfg.Server.Listen, "127.0.0.1:8640"))
		if ip := net.ParseIP(host); len(trusted) == 0 && (err != nil || (host != "localhost" && (ip == nil || !ip.IsLoopback()))) {
			return fmt.Errorf("config.yaml: auth.header is set, but server.listen is %q and auth.trusted is empty: either gtd listens on 127.0.0.1 behind the web server that sets the header, or auth.trusted lists the addresses that web server connects from", cfg.Server.Listen)
		}
		users := map[string]string{}
		for name, id := range cfg.Auth.Users {
			users[strings.ToLower(name)] = id
		}
		app.ProxyAuth = web.ProxyAuth{Header: cfg.Auth.Header, Secret: cfg.Auth.Secret, Users: users, Logout: cfg.Auth.LogoutURL, Trusted: trusted}
		if cfg.Auth.Secret == "" {
			fmt.Fprintf(stderr, "gtd: sign-in by the header %q is on without auth.secret: any program on this machine that can reach %s can pose as any user\n", cfg.Auth.Header, cmp.Or(cfg.Server.Listen, "127.0.0.1:8640"))
		}
	}
	for name, c := range map[string]string{"color": cfg.Server.Color, "text": cfg.Server.Text, "brand": cfg.Server.Brand, "logo": cfg.Server.Logo, "logo_bg": cfg.Server.LogoBG, "accent": cfg.Server.Accent} {
		if c != "" && !regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString(c) {
			return fmt.Errorf("config.yaml: server.%s %q: want a colour like \"#1f4d3a\"", name, c)
		}
	}
	// Notices on the users' devices: signed with a key of this server.
	if app.PushKey, err = pushKey(g.data); err != nil {
		return fmt.Errorf("the key for notices: %w", err)
	}
	if app.PushContact = cfg.Server.BaseURL; !strings.HasPrefix(app.PushContact, "https://") {
		app.PushContact = ""
	}
	app.Look = web.Look{Bar: cfg.Server.Color, Text: cfg.Server.Text, Brand: cfg.Server.Brand, Logo: cfg.Server.Logo, LogoBG: cfg.Server.LogoBG, Accent: strings.ToLower(cfg.Server.Accent)}
	if cfg.AI.APIKey != "" || strings.EqualFold(cfg.AI.Provider, "local") {
		o := aiOptions(cfg)
		p, err := ai.New(o)
		if err != nil {
			return fmt.Errorf("config.yaml: %w", err)
		}
		app.AI = p
		fmt.Fprintf(stdout, "gtd: ai: %s (asked only on a user's request, for spaces that allow it)\n", p.Name())
		if info, err := os.Stat(filepath.Join(g.data, "config.yaml")); cfg.AI.APIKey+cfg.AI.ClientSecret != "" && err == nil && info.Mode().Perm()&0o077 != 0 {
			fmt.Fprintf(stderr, "gtd: config.yaml holds a secret for the AI and is readable by others (mode %04o): chmod 600 it\n", info.Mode().Perm())
		}
	}
	if cfg.Speech.URL != "" {
		sp, err := ai.NewSpeech(speechOptions(cfg), cfg.Speech.Local)
		if err != nil {
			return fmt.Errorf("config.yaml: %w", err)
		}
		app.Speech = sp
		fmt.Fprintf(stdout, "gtd: %s at %s (recordings go there only on a user's request)\n", sp.Name(), cfg.Speech.URL)
	}
	// Linked servers: this server's own SSH key (made on the first start),
	// and a loop that delivers and collects every minute, or when asked.
	// Links over HTTPS need no key; they also listen on a WebSocket for what
	// the other side has for this one.
	if app.LinkKey, err = linkKey(g.data); err != nil {
		fmt.Fprintf(stderr, "gtd: linked servers over SSH are off: %v\n", err)
	}
	if app.BoxKey, err = boxKey(g.data); err != nil {
		fmt.Fprintf(stderr, "gtd: linked servers over HTTPS are off: %v\n", err)
	}
	{
		app.Kick = make(chan struct{}, 1)
		go app.WatchLinks(ctx)
		go app.WatchCalendars(ctx) // the users' calendar feeds, read every quarter of an hour
		go func() {
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			last := ""
			for {
				if n, err := app.SyncLinks(ctx); err != nil {
					if err.Error() != last { // say it once, not every minute
						fmt.Fprintf(stderr, "gtd: linked servers: %v\n", err)
					}
					last = err.Error()
				} else {
					last = ""
					if n > 0 {
						fmt.Fprintf(stdout, "gtd: linked servers: %d captures delivered or collected\n", n)
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				case <-app.Kick:
				}
			}
		}()
	}
	// A server at home: one connection out to a gateway, through which the
	// connections for this server's name come in, still encrypted (reach.go).
	if cfg.Reach.Gateway != "" {
		tlsCfg, err := reachTLS(g.data, cfg.Reach)
		if err != nil {
			return err
		}
		r, err := newReacher(cfg.Reach, app.LinkKey, func(format string, a ...any) { fmt.Fprintf(stderr, format+"\n", a...) })
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "gtd: this server's key, for the gateway's gateway.yaml:\n  %s", ssh.MarshalAuthorizedKey(app.LinkKey.PublicKey()))
		serveReach(ctx, r, tlsCfg, app.Handler())
	}
	for _, id := range cfg.Admins {
		if st.User(id) == nil {
			fmt.Fprintf(stderr, "gtd: config.yaml names admin %q, but there is no such user\n", id)
		}
	}
	// The CLI talks to the bare API on the socket; browsers get everything
	// under web.Prefix over HTTP.
	sockSrv := &http.Server{Handler: app.API(), ReadHeaderTimeout: 10 * time.Second}
	srv := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sockSrv.Shutdown(shut)
		srv.Shutdown(shut)
	}()
	fmt.Fprintf(stdout, "gtd: server %q (%s) listening on %s\n", st.Server().Name, st.Server().ID, sock)
	errs := make(chan error, 2)
	go func() { errs <- sockSrv.Serve(ln) }()
	if cfg.Server.Listen != "off" {
		tcp, err := net.Listen("tcp", cfg.Server.Listen)
		if err != nil {
			return fmt.Errorf("listen on %s: %w", cfg.Server.Listen, err)
		}
		fmt.Fprintf(stdout, "gtd: web UI on http://%s%s/\n", tcp.Addr(), web.Prefix)
		go func() { errs <- srv.Serve(tcp) }()
	}
	if err := <-errs; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func scheduleInterval(schedule string) time.Duration {
	switch schedule {
	case "hourly":
		return time.Hour
	case "daily":
		return 24 * time.Hour
	}
	return 0
}

// scheduledSnapshot creates a snapshot if the newest one is at least interval
// old (or there is none), then applies the retention. It returns the name of
// the snapshot it created, or "".
func scheduledSnapshot(st *store.Store, interval time.Duration, keep store.Keep) (name string, pruned []string, err error) {
	list, err := store.ListSnapshots(st.Dir())
	if err != nil {
		return "", nil, err
	}
	if n := len(list); n > 0 && st.Now().Sub(list[n-1].Created) < interval {
		return "", nil, nil
	}
	man, err := st.Snapshot("")
	if err != nil {
		return "", nil, err
	}
	pruned, err = store.PruneSnapshots(st.Dir(), keep)
	return man.Name, pruned, err
}

// boxKey loads this server's key for sealing what goes to linked servers over
// HTTPS from the data directory, and makes it on the first call.
func boxKey(dir string) (*[32]byte, error) {
	path := filepath.Join(dir, "link_box.key")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = make([]byte, 32)
		rand.Read(data)
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		return nil, err
	}
	if len(data) != 32 {
		return nil, fmt.Errorf("%s: want 32 bytes, found %d", path, len(data))
	}
	return (*[32]byte)(data), nil
}

// pushKey loads the key this server signs with towards the browsers' push
// services (notices on the users' devices), and makes it on the first call.
// A device that was set up knows the key: with another one it gets nothing.
func pushKey(dir string) (*ecdsa.PrivateKey, error) {
	path := filepath.Join(dir, "push_p256.pem")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, err
		}
		return key, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600)
	} else if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("%s: no PEM block in it", path)
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return key, nil
}

// linkKey loads this server's SSH key for linked servers from the data
// directory, and makes it on the first call.
func linkKey(dir string) (ssh.Signer, error) {
	path := filepath.Join(dir, "link_ed25519")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		block, err := ssh.MarshalPrivateKey(priv, "gtd link key")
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

// checkConfig finds what the settings of config.yaml that serve checks say
// wrong, without starting anything: the sign-in by header, the colours and
// the generation backend.
func checkConfig(cfg config) error {
	if cfg.Auth.Header != "" {
		for _, t := range cfg.Auth.Trusted {
			_, perr := netip.ParsePrefix(t)
			if _, aerr := netip.ParseAddr(t); perr != nil && aerr != nil {
				return fmt.Errorf("config.yaml: auth.trusted %q: want an address such as 10.1.2.3 or a network such as 10.1.2.0/24 (a host name is not taken)", t)
			}
		}
		host, _, err := net.SplitHostPort(cmp.Or(cfg.Server.Listen, "127.0.0.1:8640"))
		if ip := net.ParseIP(host); len(cfg.Auth.Trusted) == 0 && (err != nil || (host != "localhost" && (ip == nil || !ip.IsLoopback()))) {
			return fmt.Errorf("config.yaml: auth.header is set, but server.listen is %q and auth.trusted is empty: either gtd listens on 127.0.0.1 behind the web server that sets the header, or auth.trusted lists the addresses that web server connects from", cfg.Server.Listen)
		}
	}
	for name, c := range map[string]string{"color": cfg.Server.Color, "text": cfg.Server.Text, "brand": cfg.Server.Brand, "logo": cfg.Server.Logo, "logo_bg": cfg.Server.LogoBG, "accent": cfg.Server.Accent} {
		if c != "" && !regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString(c) {
			return fmt.Errorf("config.yaml: server.%s %q: want a colour like \"#1f4d3a\"", name, c)
		}
	}
	if cfg.AI.APIKey != "" || strings.EqualFold(cfg.AI.Provider, "local") {
		o := aiOptions(cfg)
		if _, err := ai.New(o); err != nil {
			return fmt.Errorf("config.yaml: %w", err)
		}
	}
	if cfg.Speech.URL != "" {
		if _, err := ai.NewSpeech(speechOptions(cfg), cfg.Speech.Local); err != nil {
			return fmt.Errorf("config.yaml: %w", err)
		}
	}
	return nil
}

func speechOptions(cfg config) ai.Options {
	return ai.Options{BaseURL: cfg.Speech.URL, Model: cfg.Speech.Model, APIKey: cfg.Speech.APIKey, TokenURL: cfg.Speech.TokenURL,
		ClientID: cfg.Speech.ClientID, ClientSecret: cfg.Speech.ClientSecret, Insecure: cfg.Speech.Insecure}
}

// aiOptions is the server's ai: section as the ai package takes it. What
// belongs to a model server of one's own is passed on for that provider only.
func aiOptions(cfg config) ai.Options {
	o := ai.Options{Provider: cfg.AI.Provider, APIKey: cfg.AI.APIKey, Model: cfg.AI.Model, MaxTokens: cfg.AI.MaxTokens}
	if strings.EqualFold(cfg.AI.Provider, "local") {
		o.BaseURL, o.Insecure = cfg.AI.URL, cfg.AI.Insecure
		o.TokenURL, o.ClientID, o.ClientSecret = cfg.AI.TokenURL, cfg.AI.ClientID, cfg.AI.ClientSecret
	}
	return o
}
