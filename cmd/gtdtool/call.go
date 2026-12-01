package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// gtdtool tools / gtdtool call: what an assistant can do in gtd, from a
// shell script. They speak to the server's MCP endpoint with a token, so a
// script can do exactly what that token lets an assistant do, and nothing
// else: capture, read, comment, report, add a note.

// rpc sends one JSON-RPC request to the MCP endpoint and returns its result.
func (w *waiter) rpc(method string, params any) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, err := http.NewRequest("POST", w.base+"/mcp", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+w.token)
	res, err := w.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gtd: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode != http.StatusOK {
		return nil, &waitStatus{res.StatusCode, strings.TrimSpace(string(data))}
	}
	var out struct {
		Result json.RawMessage           `json:"result"`
		Error  *struct{ Message string } `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("gtd: %s: an answer that is not JSON-RPC: %.200s", method, data)
	}
	if out.Error != nil {
		return nil, fmt.Errorf("gtd: %s", out.Error.Message)
	}
	return out.Result, nil
}

// client reads the options every command of this kind has.
func client(name string, args []string) (*waiter, []string, error) {
	var server, tokenFile string
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&server, "server", "http://127.0.0.1:8640", "")
	fs.StringVar(&tokenFile, "token-file", "", "")
	if err := fs.Parse(args); err != nil {
		return nil, nil, fmt.Errorf("%s: want [-server url] [-token-file file] … (%v)", name, err)
	}
	token := strings.TrimSpace(os.Getenv("GTD_TOKEN"))
	if tokenFile != "" {
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" {
		return nil, nil, fmt.Errorf("%s: no gtd token: give -token-file or set GTD_TOKEN (Settings › Tokens)", name)
	}
	return &waiter{base: strings.TrimRight(server, "/") + "/gtd", token: token, http: &http.Client{Timeout: 2 * time.Minute}}, fs.Args(), nil
}

// cmdTools lists what the token may call.
func cmdTools(args []string, stdout io.Writer) error {
	w, rest, err := client("tools", args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return errors.New("tools: want [-server url] [-token-file file]")
	}
	res, err := w.rpc("tools/list", map[string]any{})
	if err != nil {
		return fmt.Errorf("tools: %w", err)
	}
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			InputSchema struct {
				Properties map[string]struct {
					Type string `json:"type"`
				} `json:"properties"`
				Required []string `json:"required"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return fmt.Errorf("tools: %w", err)
	}
	for _, t := range list.Tools {
		var params []string
		for _, name := range sortedKeys(t.InputSchema.Properties) {
			p := name + "=<" + t.InputSchema.Properties[name].Type + ">"
			if !contains(t.InputSchema.Required, name) {
				p = "[" + p + "]"
			}
			params = append(params, p)
		}
		first, _, _ := strings.Cut(t.Description, ". ")
		fmt.Fprintf(stdout, "%s %s\n    %s.\n", t.Name, strings.Join(params, " "), strings.TrimSuffix(first, "."))
	}
	return nil
}

// cmdCall runs one tool. Arguments are key=value. The value is taken as it
// is: what the tool wants as text is sent as text, whatever it looks like
// ("42", "true", a line with quotes), and only where the tool asks for a
// number, a yes/no or a list is the value read as one. "-" is standard input
// and "@file" the contents of a file, for text that would need quoting.
func cmdCall(args []string, stdin io.Reader, stdout io.Writer) error {
	w, rest, err := client("call", args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return errors.New("call: want [-server url] [-token-file file] tool [key=value …] (gtdtool tools lists them)")
	}
	// What each argument is, from the tool's own description.
	kinds := map[string]string{}
	if res, err := w.rpc("tools/list", map[string]any{}); err == nil {
		var list struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Properties map[string]struct {
						Type string `json:"type"`
					} `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		}
		if json.Unmarshal(res, &list) == nil {
			for _, t := range list.Tools {
				if t.Name == rest[0] {
					for name, p := range t.InputSchema.Properties {
						kinds[name] = p.Type
					}
				}
			}
		}
	}
	in := map[string]any{}
	for _, kv := range rest[1:] {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			return fmt.Errorf("call: argument %q: want key=value", kv)
		}
		switch {
		case value == "-":
			data, err := io.ReadAll(stdin)
			if err != nil {
				return fmt.Errorf("call: %s: %w", key, err)
			}
			in[key] = strings.TrimRight(string(data), "\n")
		case strings.HasPrefix(value, "@"):
			data, err := os.ReadFile(value[1:])
			if err != nil {
				return fmt.Errorf("call: %s: %w", key, err)
			}
			in[key] = strings.TrimRight(string(data), "\n")
		case kinds[key] != "" && kinds[key] != "string":
			var v any
			if err := json.Unmarshal([]byte(value), &v); err != nil {
				if kinds[key] != "array" {
					return fmt.Errorf("call: %s=%s: %s wants a %s", key, value, rest[0], kinds[key])
				}
				v = strings.Split(value, ",") // a list may be written a,b,c
			}
			in[key] = v
		default:
			in[key] = value
		}
	}
	res, err := w.rpc("tools/call", map[string]any{"name": rest[0], "arguments": in})
	if err != nil {
		return fmt.Errorf("call: %w", err)
	}
	var out struct {
		Content []struct{ Text string } `json:"content"`
		IsError bool                    `json:"isError"`
	}
	if err := json.Unmarshal(res, &out); err != nil || len(out.Content) == 0 {
		return fmt.Errorf("call: %s: an answer without content", rest[0])
	}
	if out.IsError {
		return fmt.Errorf("call: %s: %s", rest[0], out.Content[0].Text)
	}
	fmt.Fprintln(stdout, out.Content[0].Text)
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
