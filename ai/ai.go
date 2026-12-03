// Package ai is gtd's generation client: one provider per server, chosen in
// config.yaml (`ai:`), asked only when a user presses a button. It follows
// the shape of nuro's client: plain HTTP, no SDK, the same config keys.
//
// Nothing here decides what may be sent where. The caller checks the space's
// AI policy before it asks (DECISIONS, Q-11).
package ai

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Provider is a generation backend.
type Provider interface {
	// Ask sends one message under a system prompt and returns the text of
	// the answer.
	Ask(ctx context.Context, system, message string) (string, error)
	// Name is the provider and model, for messages and logs.
	Name() string
	// Local reports whether the model runs on the operator's own machines.
	// Text of a space whose policy is "local" goes only to such a provider.
	Local() bool
}

var (
	// ErrUnavailable: the model could not be reached, or said "not now"
	// (rate limit, overload) after the retries. Trying again later may work.
	ErrUnavailable = errors.New("ai: model unavailable")
	// ErrQuota: the provider says the key's rate limit or quota is used up
	// (429). It is also ErrUnavailable: waiting may help, or the plan does not
	// cover the model.
	ErrQuota = errors.New("ai: rate limit or quota reached")
	// ErrKey: the provider did not accept the API key (401, 403).
	ErrKey = errors.New("ai: the API key was not accepted")
	// ErrModel: the provider does not know the model (404).
	ErrModel = errors.New("ai: unknown model")
	// ErrRefused: the model declined to answer this request.
	ErrRefused = errors.New("ai: the model declined")
)

// Options is the `ai:` section of config.yaml.
type Options struct {
	Provider  string // anthropic (default) | gemini | local
	APIKey    string // not needed for local
	Model     string // the provider's default when empty; required for local
	MaxTokens int    // output cap; 16000 when 0 (local: 4096)
	BaseURL   string // local: the server's address up to /v1; else for tests
	// local, behind a sign-in service (OAuth2 client credentials, as
	// Keycloak offers it): the token is fetched from TokenURL with ClientID
	// and ClientSecret and sent as the bearer, in place of APIKey.
	TokenURL     string
	ClientID     string
	ClientSecret string
	Insecure     bool // local: do not check the servers' certificates
}

// New builds the configured provider. An unknown name is an error: a typo
// must not quietly use another vendor's key.
func New(o Options) (Provider, error) {
	client := &http.Client{Timeout: 5 * time.Minute}
	if strings.EqualFold(strings.TrimSpace(o.Provider), "local") {
		// A model on the operator's own machines: an address and a model
		// name; a key only if the server wants one.
		if o.BaseURL == "" || o.Model == "" {
			return nil, errors.New("ai: provider local needs url (the server's address up to /v1) and model")
		}
		if o.MaxTokens <= 0 {
			o.MaxTokens = 4096
		}
		if o.TokenURL != "" && (o.ClientID == "" || o.ClientSecret == "" || o.APIKey != "") {
			return nil, errors.New("ai: provider local with token_url needs client_id and client_secret, and no api_key")
		}
		if o.Insecure {
			tr := http.DefaultTransport.(*http.Transport).Clone()
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
			client.Transport = tr
		}
		return &local{o: o, http: client}, nil
	}
	if strings.TrimSpace(o.APIKey) == "" {
		return nil, errors.New("ai: no api_key")
	}
	if o.MaxTokens <= 0 {
		o.MaxTokens = 16000
	}
	switch strings.ToLower(strings.TrimSpace(o.Provider)) {
	case "", "anthropic":
		if o.Model == "" {
			o.Model = "claude-opus-5-5"
		}
		if o.BaseURL == "" {
			o.BaseURL = "https://api.anthropic.com"
		}
		return &anthropic{o, client}, nil
	case "gemini":
		if o.Model == "" {
			o.Model = "gemini-3.8-flash"
		}
		if o.BaseURL == "" {
			o.BaseURL = "https://generativelanguage.googleapis.com"
		}
		return &gemini{o, client}, nil
	}
	return nil, fmt.Errorf("ai: unknown provider %q (want anthropic, gemini or local)", o.Provider)
}

// backoff is the first wait between attempts; tests shorten it.
var backoff = 2 * time.Second

// retry runs do up to four times, waiting between attempts while it says
// the failure is one to wait out. When the caller's time runs out first, the
// last failure is returned, not the timeout: it says why there is no answer.
func retry(ctx context.Context, do func() (retryable bool, wait time.Duration, err error)) error {
	for attempt := 0; ; attempt++ {
		again, wait, err := do()
		if err == nil || !again || attempt == 3 {
			return err
		}
		if wait <= 0 || wait > 30*time.Second {
			wait = time.Duration(attempt+1) * backoff
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < wait {
			return err // the wait would outlast the caller
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}
