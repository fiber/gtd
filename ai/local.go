package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// local speaks the chat-completions API that servers for one's own models
// offer (vLLM, llama.cpp, Ollama, LiteLLM and others): POST
// <url>/chat/completions with a system and a user message. It is the one
// provider that counts as local: text marked "Local AI only" may go to it.
// The operator says so by choosing it; gtd cannot check where the URL leads.
type local struct {
	o    Options
	http *http.Client

	mu      sync.Mutex
	token   string    // from the sign-in service, if there is one
	expires time.Time // when to fetch the next
}

// bearer is what goes into the Authorization header: the key from the
// config, or a token from the sign-in service, fetched when there is none
// or the last one is about to run out. fresh says it was fetched just now.
func (l *local) bearer(ctx context.Context) (token string, fresh bool, err error) {
	if l.o.TokenURL == "" {
		return l.o.APIKey, true, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.token != "" && time.Now().Before(l.expires) {
		return l.token, false, nil
	}
	form := neturl.Values{"grant_type": {"client_credentials"}, "client_id": {l.o.ClientID}, "client_secret": {l.o.ClientSecret}}
	req, err := http.NewRequestWithContext(ctx, "POST", l.o.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := l.http.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("%w: the sign-in for %s at %s: %v", ErrUnavailable, l.Name(), l.o.TokenURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	json.Unmarshal(raw, &out)
	switch {
	case resp.StatusCode >= 500:
		return "", false, fmt.Errorf("%w: the sign-in for %s at %s answered %d", ErrUnavailable, l.Name(), l.o.TokenURL, resp.StatusCode)
	case resp.StatusCode != http.StatusOK || out.AccessToken == "":
		// The client id or secret is not accepted: the secret is not repeated.
		return "", false, fmt.Errorf("%w: the sign-in for %s at %s as client %q answered %d: %s %s", ErrKey, l.Name(), l.o.TokenURL, l.o.ClientID, resp.StatusCode, out.Error, out.Description)
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 60
	}
	// Fetched anew a little before it runs out, so that none expires on the way.
	l.token, l.expires = out.AccessToken, time.Now().Add(time.Duration(out.ExpiresIn)*time.Second*9/10)
	return l.token, true, nil
}

func (l *local) Name() string { return "local " + l.o.Model }
func (l *local) Local() bool  { return true }

// reThink is the scratchpad some models write into their answer.
var reThink = regexp.MustCompile(`(?s)<think>.*?</think>`)

func (l *local) Ask(ctx context.Context, system, message string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"model":      l.o.Model,
		"max_tokens": l.o.MaxTokens,
		"stream":     false,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": message},
		},
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	url := strings.TrimRight(l.o.BaseURL, "/") + "/chat/completions"
	err = retry(ctx, func() (bool, time.Duration, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
		if err != nil {
			return false, 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		token, fresh, err := l.bearer(ctx)
		if err != nil {
			return errors.Is(err, ErrUnavailable), 0, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := l.http.Do(req)
		if err != nil {
			return true, 0, fmt.Errorf("%w: %s at %s: %v", ErrUnavailable, l.Name(), url, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		switch {
		case resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503:
			wait, _ := strconv.Atoi(resp.Header.Get("retry-after"))
			return true, time.Duration(wait) * time.Second, fmt.Errorf("%w: %s at %s answered %d: %s", ErrUnavailable, l.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode == http.StatusUnauthorized && !fresh:
			// A token that was withdrawn before its time: once more with a new one.
			l.mu.Lock()
			l.token = ""
			l.mu.Unlock()
			return true, 0, fmt.Errorf("%w: %s at %s answered %d: %s", ErrKey, l.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return false, 0, fmt.Errorf("%w: %s at %s answered %d: %s", ErrKey, l.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode == http.StatusNotFound:
			return false, 0, fmt.Errorf("%w: %s at %s answered %d: %s", ErrModel, l.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode != http.StatusOK:
			return false, 0, fmt.Errorf("ai: %s at %s answered %d: %s", l.Name(), url, resp.StatusCode, apiMessage(raw))
		}
		return false, 0, json.Unmarshal(raw, &out)
	})
	if err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("ai: %s at %s answered without a choice", l.Name(), url)
	}
	c := out.Choices[0]
	switch c.FinishReason {
	case "content_filter":
		return "", fmt.Errorf("%w (%s)", ErrRefused, l.Name())
	case "length":
		return "", fmt.Errorf("ai: %s stopped at the output limit of %d tokens before finishing", l.Name(), l.o.MaxTokens)
	}
	return strings.TrimSpace(reThink.ReplaceAllString(c.Message.Content, "")), nil
}
