package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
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
		if l.o.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+l.o.APIKey)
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
