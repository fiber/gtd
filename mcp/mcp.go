// Package mcp is a small Model Context Protocol server: the part of the
// protocol a tool server needs, over the Streamable HTTP transport, with no
// state between requests.
//
// It speaks JSON-RPC 2.0 in single POSTs: initialize, ping, tools/list and
// tools/call. A request is answered with one JSON body. It opens no stream
// (GET is refused) and keeps no session, which the transport allows. Who is
// calling and which tools they get is the caller's business: Serve is handed
// the tools for this request.
//
// Written against revision 2025-06-18 of the specification; the two older
// revisions that have this transport's tool calls in the same shape are
// accepted too.
package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Versions are the protocol revisions this server speaks, newest first.
var Versions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// Tool is one thing a client can call.
// Image is a tool result that is a picture: the model that called the tool
// sees it. Text says what it is.
type Image struct {
	MIME string
	Data []byte
	Text string
}

type Tool struct {
	Name        string
	Description string
	// Schema is the JSON Schema of the arguments: an object.
	Schema json.RawMessage
	// Call runs the tool. A string result is returned as text, anything else
	// as JSON. An error that is ErrArgs is the caller's mistake in the
	// arguments; any other error is reported as the tool's failure.
	Call func(ctx context.Context, args json.RawMessage) (any, error)
}

// ErrArgs marks an error as "these arguments are wrong". Wrap it.
var ErrArgs = errors.New("invalid arguments")

// Args decodes a tool's arguments into v. Unknown fields are refused, so a
// misspelt argument is not silently ignored.
func Args(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", ErrArgs, err)
	}
	return nil
}

// Info is what the server says about itself in initialize.
type Info struct {
	Name         string
	Version      string
	Instructions string // how to use the tools, for the model
}

// JSON-RPC error codes.
const (
	codeParse    = -32700
	codeRequest  = -32600
	codeMethod   = -32601
	codeParams   = -32602
	codeInternal = -32603
)

const maxBody = 1 << 20

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers one MCP request with the given tools.
func Serve(w http.ResponseWriter, r *http.Request, info Info, tools []Tool) {
	if r.Method != http.MethodPost {
		// No stream from the server and no session to end.
		w.Header().Set("Allow", "POST")
		http.Error(w, "this MCP endpoint takes POST only", http.StatusMethodNotAllowed)
		return
	}
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(Versions, v) {
		http.Error(w, fmt.Sprintf("unsupported MCP-Protocol-Version %q (this server speaks %s)", v, strings.Join(Versions, ", ")), http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		write(w, response{ID: json.RawMessage("null"), Error: &rpcError{codeRequest, fmt.Sprintf("request body: %v", err)}})
		return
	}
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		write(w, response{ID: json.RawMessage("null"), Error: &rpcError{codeRequest, "batches are not supported: send one message per request"}})
		return
	}
	var req request
	if err := json.Unmarshal(data, &req); err != nil {
		write(w, response{ID: json.RawMessage("null"), Error: &rpcError{codeParse, "parse error: " + err.Error()}})
		return
	}
	if req.JSONRPC != "2.0" {
		write(w, response{ID: orNull(req.ID), Error: &rpcError{codeRequest, `"jsonrpc" must be "2.0"`}})
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		// A notification (such as notifications/initialized) or a response:
		// accepted, nothing to answer.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	res := response{ID: req.ID}
	res.Result, res.Error = handle(r.Context(), req, info, tools)
	write(w, res)
}

func orNull(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func write(w http.ResponseWriter, res response) {
	res.JSONRPC = "2.0"
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

func handle(ctx context.Context, req request, info Info, tools []Tool) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		version := Versions[0]
		if slices.Contains(Versions, p.ProtocolVersion) {
			version = p.ProtocolVersion // the client's, if this server speaks it
		}
		out := map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": info.Name, "version": info.Version},
		}
		if info.Instructions != "" {
			out["instructions"] = info.Instructions
		}
		return out, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		list := []map[string]any{}
		for _, t := range tools {
			list = append(list, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.Schema})
		}
		return map[string]any{"tools": list}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, &rpcError{codeParams, "tools/call needs a tool name and its arguments"}
		}
		at := slices.IndexFunc(tools, func(t Tool) bool { return t.Name == p.Name })
		if at < 0 {
			return nil, &rpcError{codeParams, fmt.Sprintf("unknown tool %q", p.Name)}
		}
		out, err := tools[at].Call(ctx, p.Arguments)
		switch {
		case errors.Is(err, ErrArgs):
			return nil, &rpcError{codeParams, fmt.Sprintf("tool %q: %v", p.Name, err)}
		case err != nil:
			// The tool ran and failed: that is a result the model should see.
			return map[string]any{"content": []map[string]string{{"type": "text", "text": err.Error()}}, "isError": true}, nil
		}
		if img, ok := out.(Image); ok {
			// A picture for the model to look at, with a line that says what it is.
			return map[string]any{"content": []map[string]string{
				{"type": "text", "text": img.Text},
				{"type": "image", "data": base64.StdEncoding.EncodeToString(img.Data), "mimeType": img.MIME},
			}}, nil
		}
		text, ok := out.(string)
		if !ok {
			data, err := json.Marshal(out)
			if err != nil {
				return nil, &rpcError{codeInternal, fmt.Sprintf("tool %q: result: %v", p.Name, err)}
			}
			text = string(data)
		}
		return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}, nil
	}
	return nil, &rpcError{codeMethod, fmt.Sprintf("method %q is not supported", req.Method)}
}
