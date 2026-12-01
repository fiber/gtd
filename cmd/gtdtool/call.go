package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fiber/gtd/client"
)

// gtdtool tools / gtdtool call: what an assistant can do in gtd, from a
// shell script. They speak to the server's MCP endpoint with a token, so a
// script can do exactly what that token lets an assistant do, and nothing
// else: capture, read, comment, report, add a note.

// connect reads the options every command of this kind has.
func connect(name string, args []string) (*client.Client, []string, error) {
	var server, tokenFile string
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&server, "server", "http://127.0.0.1:8640", "")
	fs.StringVar(&tokenFile, "token-file", "", "")
	if err := fs.Parse(args); err != nil {
		return nil, nil, fmt.Errorf("%s: want [-server url] [-token-file file] … (%v)", name, err)
	}
	tok, err := token(name, tokenFile, "")
	if err != nil {
		return nil, nil, err
	}
	return client.New(server, tok), fs.Args(), nil
}

// cmdTools lists what the token may call.
func cmdTools(args []string, stdout io.Writer) error {
	c, rest, err := connect("tools", args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return errors.New("tools: want [-server url] [-token-file file]")
	}
	tools, err := c.Tools(context.Background())
	if err != nil {
		return fmt.Errorf("tools: %w", err)
	}
	for _, t := range tools {
		var params []string
		for _, name := range sortedKeys(t.Schema.Properties) {
			p := name + "=<" + t.Schema.Properties[name].Type + ">"
			if !contains(t.Schema.Required, name) {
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
	c, rest, err := connect("call", args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return errors.New("call: want [-server url] [-token-file file] tool [key=value …] (gtdtool tools lists them)")
	}
	// What each argument is, from the tool's own description.
	kinds := map[string]string{}
	if tools, err := c.Tools(context.Background()); err == nil {
		for _, t := range tools {
			if t.Name == rest[0] {
				for name, p := range t.Schema.Properties {
					kinds[name] = p.Type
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
	text, err := c.CallText(context.Background(), rest[0], in)
	if err != nil {
		return fmt.Errorf("call: %w", strip(err))
	}
	fmt.Fprintln(stdout, text)
	return nil
}

// strip takes the library's "gtd: " off an error this command names itself.
func strip(err error) error {
	var te *client.ToolError
	if errors.As(err, &te) {
		return fmt.Errorf("%s: %s", te.Tool, te.Text)
	}
	return err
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
