package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh/agent"
	"gopkg.in/yaml.v3"

	"github.com/fiber/gtd/auth"
	"github.com/fiber/gtd/store"
	"github.com/fiber/gtd/web"
)

// config is <data_dir>/config.yaml (STORAGE §10). So far the
// server and snapshot sections are read. Other sections are ignored until their milestone.
type config struct {
	// Admins are the users who may administer this server.
	Admins []string `yaml:"admins"`
	Server struct {
		Name    string `yaml:"name"`
		BaseURL string `yaml:"base_url"` // https://… makes the session cookie Secure
		Listen  string `yaml:"listen"`   // HTTP address, default 127.0.0.1:8640; "off" disables it
		// How this server's pages look, to tell them from another server's at a
		// glance (work and home) or to wear a company's colours. Each is a
		// colour like "#1f4d3a"; what is left out stays as it is.
		Color  string `yaml:"color"`   // the title bar
		Text   string `yaml:"text"`    // the writing and icons on it
		Brand  string `yaml:"brand"`   // the word "gtd" beside the logo, if it is to differ from the rest
		Logo   string `yaml:"logo"`    // the logo's sign
		LogoBG string `yaml:"logo_bg"` // the square the sign stands on
		Accent string `yaml:"accent"`  // buttons, chosen chips, links and highlights inside the pages
	} `yaml:"server"`
	// Embed selects the embedding adapter (D-24): "internal" runs
	// EmbeddingGemma in-process from model_dir, "ollama" asks the server at url.
	// Empty means no embeddings: everything works, similarity is off.
	Embed struct {
		Provider string `yaml:"provider"`
		ModelDir string `yaml:"model_dir"`
		URL      string `yaml:"url"`
		Model    string `yaml:"model"`
	} `yaml:"embed"`
	// AI is the generation backend, with the same keys as nuro's config: one
	// provider per server. Without api_key there is no AI and nothing misses it.
	AI struct {
		Provider  string `yaml:"provider"` // anthropic (default) | gemini | local
		URL       string `yaml:"url"`      // local: the model server's address up to /v1
		APIKey    string `yaml:"api_key"`
		Model     string `yaml:"model"`      // the provider's default when empty
		MaxTokens int    `yaml:"max_tokens"` // output cap, default 16000
		// local, behind a sign-in service (OAuth2 client credentials):
		// the bearer token is fetched there, in place of api_key.
		TokenURL     string `yaml:"token_url"`
		ClientID     string `yaml:"client_id"`
		ClientSecret string `yaml:"client_secret"`
		Insecure     bool   `yaml:"insecure_skip_verify"` // local: certificates are not checked
	} `yaml:"ai"`
	// Speech is a server that turns recordings into text (POST
	// <url>/audio/transcriptions, as OpenAI defined it). Without it nothing
	// offers to transcribe.
	Speech struct {
		URL          string `yaml:"url"` // the server's address up to /v1
		Model        string `yaml:"model"`
		APIKey       string `yaml:"api_key"`
		TokenURL     string `yaml:"token_url"`
		ClientID     string `yaml:"client_id"`
		ClientSecret string `yaml:"client_secret"`
		Insecure     bool   `yaml:"insecure_skip_verify"`
		Local        bool   `yaml:"local"` // it runs on the operator's own machines
	} `yaml:"speech"`
	Similarity struct {
		DupThreshold     float32 `yaml:"dup_threshold"`
		SuggestThreshold float32 `yaml:"suggest_threshold"`
		SearchThreshold  float32 `yaml:"search_threshold"`
	} `yaml:"similarity"`
	Snapshots struct {
		Schedule string     `yaml:"schedule"` // "", hourly or daily
		Keep     store.Keep `yaml:"keep"`
	} `yaml:"snapshots"`
	// Auth: sign-in by the web server in front of gtd (web.ProxyAuth), as
	// Gerrit's auth.type HTTP does it. header names the request header that
	// carries the signed-in user's name; users maps such names to gtd user
	// ids where they differ; secret must then arrive as Gtd-Proxy-Secret;
	// logout_url is the site's own sign-out.
	Auth struct {
		Header    string            `yaml:"header"`
		Secret    string            `yaml:"secret"`
		Users     map[string]string `yaml:"users"`
		Trusted   []string          `yaml:"trusted"` // addresses or networks the web server connects from
		LogoutURL string            `yaml:"logout_url"`
	} `yaml:"auth"`
	// Proxy is the web proxy this server goes out through, if it has no
	// direct way: for the link to another gtd server, a cloud model, and
	// (with calendars.via_proxy) calendars. NoProxy lists hosts that are
	// reached directly all the same. It stands for HTTPS_PROXY and NO_PROXY
	// in the service's environment, and wins over them.
	Proxy   string   `yaml:"proxy"`
	NoProxy []string `yaml:"no_proxy"`
	// Calendars: via_proxy fetches calendar feeds through that proxy, for a
	// server that reaches the internet no other way. Without it feeds are
	// fetched directly, and only from public addresses.
	Calendars struct {
		ViaProxy bool `yaml:"via_proxy"`
	} `yaml:"calendars"`
	// Reach makes a server behind a home router reachable through a gateway
	// (reach.go). Empty: the server is reached as it always was.
	Reach reachConfig `yaml:"reach"`
}

func loadConfig(dir string) (config, error) {
	var c config
	c.Server.Name, c.Server.Listen = "gtd", "127.0.0.1:8640"
	path := filepath.Join(dir, "config.yaml")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("%s: %v", path, err)
	}
	switch c.Snapshots.Schedule {
	case "", "hourly", "daily":
	default:
		return c, fmt.Errorf("%s: snapshots.schedule is %q, want hourly or daily", path, c.Snapshots.Schedule)
	}
	return c, nil
}

func socketPath(dir string) string { return filepath.Join(dir, "gtd.sock") }

// client sends API requests to the daemon over its Unix socket or, if no
// daemon runs, to the same handlers in this process on a directly opened
// database.
type client struct {
	http  *http.Client
	token string
	base  string // of a server reached over the network with an API token (gtd docs); "" for the daemon
	close func()
}

// connect tries the daemon first and falls back to direct access. With create
// set, direct access may initialize a new database.
func connect(g globals, create bool) (*client, error) {
	sock := socketPath(g.data)
	if conn, err := net.Dial("unix", sock); err == nil {
		conn.Close()
		c := &client{close: func() {}, http: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", sock)
			}}}}
		if err := c.login(g); err != nil {
			return nil, err
		}
		return c, nil
	}
	st, err := store.Open(g.data)
	if errors.Is(err, store.ErrNoDB) && create {
		var cfg config
		if cfg, err = loadConfig(g.data); err == nil {
			st, err = store.Create(g.data, cfg.Server.Name)
		}
	}
	switch {
	case errors.Is(err, store.ErrLocked):
		return nil, fmt.Errorf("%w, but nothing accepts connections on %s", err, sock)
	case errors.Is(err, store.ErrNoDB):
		return nil, fmt.Errorf("%w: create one with `gtd user add --admin --ssh-key <pubkey> <id>`", err)
	case err != nil:
		return nil, err
	}
	return &client{close: func() { st.Close() }, http: &http.Client{Transport: web.New(st).Local(g.user)}}, nil
}

// login runs the SSH-key challenge against the daemon with keys from ssh-agent.
func (c *client) login(g globals) error {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return errors.New("the daemon asks for SSH-key authentication, but SSH_AUTH_SOCK is not set (no ssh-agent)")
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return fmt.Errorf("ssh-agent at %s: %v", sock, err)
	}
	defer conn.Close()
	var ch struct {
		Nonce    string `json:"nonce"`
		ServerID string `json:"server_id"`
	}
	if err := c.do("POST", "/api/v1/auth/ssh/challenge", map[string]string{"user": g.user}, &ch); err != nil {
		return err
	}
	sigs, err := auth.Sign(agent.NewClient(conn), ch.ServerID, ch.Nonce, g.key)
	if err != nil {
		return err
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := c.do("POST", "/api/v1/auth/ssh/verify", map[string]any{"nonce": ch.Nonce, "signatures": sigs}, &out); err != nil {
		return fmt.Errorf("user %q: %w (is one of your ssh-agent keys registered with `gtd user key-add`?)", g.user, err)
	}
	c.token = out.Token
	return nil
}

// send performs a request and returns the response of a 2xx status. Any other
// status becomes the error the server reported.
func (c *client) send(method, path, contentType string, body io.Reader) (*http.Response, error) {
	base := c.base
	if base == "" {
		base = "http://gtd"
	}
	req, err := http.NewRequest(method, base+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		var e struct {
			Error string `json:"error"`
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = fmt.Sprintf("%s %s: status %d: %s", method, path, resp.StatusCode, bytes.TrimSpace(data))
		}
		return nil, errors.New(e.Error)
	}
	return resp, nil
}

// do sends in as JSON and decodes the JSON answer into out. Both may be nil.
func (c *client) do(method, path string, in, out any) error {
	var body io.Reader
	contentType := ""
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(data), "application/json"
	}
	resp, err := c.send(method, path, contentType, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
