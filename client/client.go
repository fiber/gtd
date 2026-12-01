// Package client is what a Go program needs to work with a gtd server on
// behalf of a user: put things into their inbox, read what they have, comment,
// report an agent's work, ask for decisions, wait for work and report signals.
//
// It speaks with a token the user made in Settings › Tokens, and can do
// exactly what that token allows: a machine only suggests, and the user
// decides what becomes of it. Most of it runs the tools the server gives an
// assistant (Call); the typed methods are those tools with Go types. A tool
// this package has no method for is still reachable through Call.
//
// The package uses the standard library only and is its own module, so that
// importing it brings none of the server's dependencies along.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client speaks to one gtd server with one token. Its methods may be used
// from several goroutines.
type Client struct {
	base  string
	token string
	// HTTP is used for every request. New sets one with a timeout of two
	// minutes; replace it for a proxy or another timeout.
	HTTP *http.Client
}

// New returns a client for the server at the given address, such as
// "https://example.org" (gtd is served below /gtd there; an address that
// already ends in /gtd is taken as it is).
func New(server, token string) *Client {
	base := strings.TrimRight(strings.TrimSpace(server), "/")
	if !strings.HasSuffix(base, "/gtd") {
		base += "/gtd"
	}
	return &Client{base: base, token: strings.TrimSpace(token), HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// StatusError is an answer of the server that is not 200. With 401 or 403
// the token is refused, and trying again does not help (Refused).
type StatusError struct {
	Code int
	Text string
}

func (e *StatusError) Error() string { return fmt.Sprintf("gtd answered %d: %s", e.Code, e.Text) }

// Refused says whether err is the server refusing the token.
func Refused(err error) bool {
	var s *StatusError
	return errors.As(err, &s) && (s.Code == http.StatusUnauthorized || s.Code == http.StatusForbidden)
}

// ToolError is a tool saying no: an item that does not exist, an argument it
// does not take, something the token may not do.
type ToolError struct {
	Tool string
	Text string
}

func (e *ToolError) Error() string { return "gtd: " + e.Tool + ": " + e.Text }

// do sends one request and decodes a 200 answer into out.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("gtd: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("gtd: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return &StatusError{res.StatusCode, strings.TrimSpace(string(data))}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("gtd: %s %s: an answer that cannot be read: %.200s", method, path, data)
	}
	return nil
}

// rpc sends one JSON-RPC request to the server's MCP endpoint.
func (c *Client) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var out struct {
		Result json.RawMessage           `json:"result"`
		Error  *struct{ Message string } `json:"error"`
	}
	if err := c.do(ctx, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, &out); err != nil {
		return nil, err
	}
	if out.Error != nil {
		return nil, fmt.Errorf("gtd: %s: %s", method, out.Error.Message)
	}
	return out.Result, nil
}

// CallText runs one of the tools the token may use and returns its answer
// as the server wrote it: JSON, as text.
func (c *Client) CallText(ctx context.Context, tool string, args any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	res, err := c.rpc(ctx, "tools/call", map[string]any{"name": tool, "arguments": args})
	if err != nil {
		return "", err
	}
	var out struct {
		Content []struct{ Text string } `json:"content"`
		IsError bool                    `json:"isError"`
	}
	if err := json.Unmarshal(res, &out); err != nil || len(out.Content) == 0 {
		return "", fmt.Errorf("gtd: %s: an answer without content", tool)
	}
	if out.IsError {
		return "", &ToolError{tool, out.Content[0].Text}
	}
	return out.Content[0].Text, nil
}

// Call runs a tool and decodes its answer into out (nil: the answer is not
// wanted). args is a map or a struct with JSON tags, named as the tool names
// its arguments (Tools lists them).
func (c *Client) Call(ctx context.Context, tool string, args, out any) error {
	text, err := c.CallText(ctx, tool, args)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		return fmt.Errorf("gtd: %s: an answer that cannot be read: %w", tool, err)
	}
	return nil
}

// Tool is one tool the token may call.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Schema      struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	} `json:"inputSchema"`
}

// Tools lists what the token may call. It depends on the token's type.
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	res, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var list struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return nil, fmt.Errorf("gtd: tools/list: %w", err)
	}
	return list.Tools, nil
}
