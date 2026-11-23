package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testTools() []Tool {
	return []Tool{
		{Name: "echo", Description: "Says it back.", Schema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
			Call: func(_ context.Context, raw json.RawMessage) (any, error) {
				var in struct {
					Text string `json:"text"`
				}
				if err := Args(raw, &in); err != nil {
					return nil, err
				}
				if in.Text == "" {
					return nil, fmt.Errorf("%w: text is empty", ErrArgs)
				}
				if in.Text == "boom" {
					return nil, errors.New("it broke")
				}
				return in.Text, nil
			}},
		{Name: "count", Description: "Counts.", Schema: json.RawMessage(`{"type":"object"}`),
			Call: func(context.Context, json.RawMessage) (any, error) { return map[string]int{"n": 3}, nil }},
	}
}

func call(t *testing.T, method, body string, header ...string) (int, string, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	Serve(rec, req, Info{Name: "test", Version: "1", Instructions: "Use echo."}, testTools())
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, rec.Body.String(), out
}

func TestProtocol(t *testing.T) {
	// initialize: the client's version if it is known, else this server's newest.
	for _, c := range []struct{ asked, want string }{{"2025-03-26", "2025-03-26"}, {"2025-06-18", "2025-06-18"}, {"2099-01-01", Versions[0]}, {"", Versions[0]}} {
		_, _, out := call(t, "POST", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+c.asked+`","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
		res, _ := out["result"].(map[string]any)
		if res["protocolVersion"] != c.want || res["instructions"] != "Use echo." || res["capabilities"].(map[string]any)["tools"] == nil ||
			res["serverInfo"].(map[string]any)["name"] != "test" || out["id"] != float64(1) || out["jsonrpc"] != "2.0" {
			t.Errorf("initialize %q: %v", c.asked, out)
		}
	}
	// A notification is accepted and not answered.
	if code, body, _ := call(t, "POST", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted || body != "" {
		t.Errorf("notification: %d %q", code, body)
	}
	if _, _, out := call(t, "POST", `{"jsonrpc":"2.0","id":"p","method":"ping"}`); out["id"] != "p" || out["result"] == nil || out["error"] != nil {
		t.Errorf("ping: %v", out)
	}
	_, _, out := call(t, "POST", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := out["result"].(map[string]any)["tools"].([]any)
	first := tools[0].(map[string]any)
	if len(tools) != 2 || first["name"] != "echo" || first["description"] != "Says it back." || first["inputSchema"].(map[string]any)["type"] != "object" {
		t.Errorf("tools/list: %v", out)
	}
}

func TestToolCalls(t *testing.T) {
	text := func(out map[string]any) (string, bool) {
		res, _ := out["result"].(map[string]any)
		if res == nil {
			return "", false
		}
		content := res["content"].([]any)[0].(map[string]any)
		return content["text"].(string), res["isError"] == true
	}
	rpc := func(out map[string]any) float64 {
		e, _ := out["error"].(map[string]any)
		if e == nil {
			return 0
		}
		return e["code"].(float64)
	}
	_, _, out := call(t, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hello"}}}`)
	if got, failed := text(out); got != "hello" || failed {
		t.Errorf("echo: %v", out)
	}
	_, _, out = call(t, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"count"}}`)
	if got, failed := text(out); got != `{"n":3}` || failed {
		t.Errorf("a JSON result: %v", out)
	}
	// The tool ran and failed: a result with isError, not a protocol error.
	_, _, out = call(t, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"boom"}}}`)
	if got, failed := text(out); got != "it broke" || !failed || out["error"] != nil {
		t.Errorf("a failing tool: %v", out)
	}
	for name, body := range map[string]string{
		"unknown tool":     `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope","arguments":{}}}`,
		"unknown argument": `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"txt":"x"}}}`,
		"wrong type":       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":5}}}`,
		"refused value":    `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":""}}}`,
		"no name":          `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`,
	} {
		if _, _, out := call(t, "POST", body); rpc(out) != codeParams {
			t.Errorf("%s: %v", name, out)
		}
	}
	for name, c := range map[string]struct {
		body string
		code float64
	}{
		"unknown method": {`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, codeMethod},
		"not JSON":       {`{"jsonrpc":`, codeParse},
		"a batch":        {`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, codeRequest},
		"wrong jsonrpc":  {`{"jsonrpc":"1.0","id":1,"method":"ping"}`, codeRequest},
	} {
		if _, _, out := call(t, "POST", c.body); rpc(out) != c.code {
			t.Errorf("%s: %v", name, out)
		}
	}
	if code, _, _ := call(t, "GET", ""); code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", code)
	}
	if code, _, _ := call(t, "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "MCP-Protocol-Version", "1999-01-01"); code != http.StatusBadRequest {
		t.Errorf("an unknown protocol version header: %d", code)
	}
	if code, _, out := call(t, "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "MCP-Protocol-Version", "2025-06-18"); code != 200 || out["result"] == nil {
		t.Errorf("a known protocol version header: %d %v", code, out)
	}
	if _, _, out := call(t, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"`+strings.Repeat("x", maxBody)+`"}}}`); rpc(out) != codeRequest {
		t.Errorf("a body over the limit: %v", out["error"])
	}
}
