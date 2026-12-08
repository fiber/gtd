package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// fake is a server that answers tools from a table. The real server is
// exercised by gtdtool's tests, which run this package against it.
type fake struct {
	t     *testing.T
	tools map[string]func(args map[string]any) (any, string) // answer, or a refusal
	calls []string
}

func (f *fake) start() *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			http.Error(w, "unknown token", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/gtd/mcp" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Method string
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		json.NewDecoder(r.Body).Decode(&req)
		f.calls = append(f.calls, req.Params.Name)
		tool := f.tools[req.Params.Name]
		if tool == nil {
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "unknown tool " + req.Params.Name}})
			return
		}
		out, refusal := tool(req.Params.Arguments)
		text, _ := json.Marshal(out)
		if refusal != "" {
			text = []byte(refusal)
		}
		json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"isError": refusal != "",
			"content": []map[string]string{{"type": "text", "text": string(text)}}}})
	}))
	f.t.Cleanup(srv.Close)
	return New(srv.URL, "good")
}

func TestCall(t *testing.T) {
	f := &fake{t: t, tools: map[string]func(map[string]any) (any, string){
		"capture": func(a map[string]any) (any, string) {
			if a["text"] == "" {
				return nil, "capture needs a text"
			}
			return map[string]any{"id": "01A", "ref": a["source_ref"]}, ""
		},
	}}
	c := f.start()
	ctx := context.Background()
	if id, err := c.Capture(ctx, "Order TSLA was not filled", "order:17"); err != nil || id != "01A" {
		t.Errorf("capture: %q %v", id, err)
	}
	var te *ToolError
	if _, err := c.Capture(ctx, "", ""); !errors.As(err, &te) || te.Tool != "capture" || te.Text != "capture needs a text" || Refused(err) {
		t.Errorf("a tool's refusal: %v", err)
	}
	if err := c.Call(ctx, "no_such", nil, nil); err == nil {
		t.Error("an unknown tool was no error")
	}
	// An address that already ends in /gtd, and a refused token.
	bad := New(c.base, "wrong")
	if bad.base != c.base {
		t.Errorf("base: %q", bad.base)
	}
	if _, err := bad.Capture(ctx, "x", ""); !Refused(err) {
		t.Errorf("a wrong token: %v", err)
	}
}

// TestWaiter: what is news and what is not, with and without a file.
func TestWaiter(t *testing.T) {
	items := map[string]*Item{}
	var waiting []Item
	var work []Work
	var asked []Item
	f := &fake{t: t, tools: map[string]func(map[string]any) (any, string){
		"list_questions": func(a map[string]any) (any, string) {
			if a["agent"] != "Nuro" {
				t.Errorf("questions for %v", a["agent"])
			}
			return map[string]any{"questions": asked}, ""
		},
		"list_waiting_for": func(a map[string]any) (any, string) {
			if a["on"] != "Nuro" {
				t.Errorf("asked for %v", a["on"])
			}
			return map[string]any{"items": waiting}, ""
		},
		"list_agent_work": func(map[string]any) (any, string) { return map[string]any{"work": work}, "" },
		"get_item":        func(a map[string]any) (any, string) { return items[a["id"].(string)], "" },
	}}
	c := f.start()
	ctx := context.Background()
	for _, seen := range []string{"", filepath.Join(t.TempDir(), "sub", "seen.json")} {
		w := &Waiter{Client: c, Name: "Nuro", Seen: seen}
		look := func() []News {
			t.Helper()
			news, err := w.Look(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return news
		}
		waiting, work, asked = nil, nil, nil
		if n := look(); len(n) != 0 {
			t.Fatalf("nothing waits: %v", n)
		}
		// A question on an item that is not the agent's work: handed out
		// once per question, and never held as work.
		at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
		items["q"] = &Item{ID: "q", Title: "Export for the tax office", Thread: []Comment{{By: "Robin", Text: "@[agent:Nuro] which format?", At: at}}}
		asked = []Item{{ID: "q", Asked: items["q"].Thread}}
		if n := look(); len(n) != 1 || n[0].What != Asked || n[0].Own || n[0].String() != "Robin asks you in the thread" || len(w.Held()) != 0 {
			t.Fatalf("a question: %+v, held %v", n, w.Held())
		}
		if n := look(); len(n) != 0 {
			t.Fatalf("a question handed out twice: %v", n)
		}
		items["q"].Thread = append(items["q"].Thread, Comment{By: "Robin", Text: "@[agent:Nuro] and by when?", At: at.Add(time.Minute)})
		asked = []Item{{ID: "q", Asked: items["q"].Thread}}
		if n := look(); len(n) != 1 || n[0].Last().Text != "@[agent:Nuro] and by when?" {
			t.Fatalf("a second question: %+v", n)
		}
		asked = nil
		// An action handed over; somebody else's task is not this agent's.
		items["a"] = &Item{ID: "a", Title: "Check the margin", Rev: 3}
		items["t"] = &Item{ID: "t", Title: "Weekly brief", Rev: 1, Thread: []Comment{{By: "nuro", Agent: true, Status: "question", Key: "day"}}}
		items["x"] = &Item{ID: "x", Title: "Another agent's", Thread: []Comment{{By: "Robin"}}}
		waiting = []Item{{ID: "a"}}
		work = []Work{{Item: Item{ID: "t"}, Agent: "nu-ro"}, {Item: Item{ID: "x"}, Agent: "other"}}
		if n := look(); len(n) != 1 || n[0].What != NewWork || n[0].Own || n[0].Item.Title != "Check the margin" {
			t.Fatalf("a new action, and a task that only asks: %+v", n)
		}
		if n := look(); len(n) != 0 {
			t.Fatalf("handed out twice: %v", n)
		}
		// The agent comments: no news. The user answers: news.
		items["a"].Thread = []Comment{{By: "nuro", Agent: true, Text: "Which account?"}}
		if n := look(); len(n) != 0 {
			t.Fatalf("its own comment: %v", n)
		}
		items["a"].Thread = append(items["a"].Thread, Comment{By: "Robin", Text: "The main one."})
		if n := look(); len(n) != 1 || n[0].What != Wrote || n[0].String() != "Robin wrote in the thread" || n[0].Last().Text != "The main one." {
			t.Fatalf("the user's answer: %+v", n)
		}
		// On its own task: a question back, then the verdict; filing it is none.
		items["t"].Thread = append(items["t"].Thread, Comment{By: "Robin", Key: "day", Text: "Why not Friday?"})
		if n := look(); len(n) != 1 || !n[0].Own || n[0].What != AskedBack || n[0].Key != "day" {
			t.Fatalf("a question back: %+v", n)
		}
		items["t"].Thread = append(items["t"].Thread, Comment{By: "nuro", Agent: true, Key: "day", Status: "question"},
			Comment{By: "Robin", Key: "day", Status: Decided, Text: "Friday."})
		if n := look(); len(n) != 1 || n[0].String() != `Robin decided "day"` {
			t.Fatalf("a verdict: %+v", n)
		}
		items["t"].Rev = 9
		if n := look(); len(n) != 0 {
			t.Fatalf("filing the task: %v", n)
		}
		// A long thread shows its latest 50 only: one more line is still news.
		items["a"].Thread = make([]Comment, 50)
		items["a"].Earlier = 7
		look()
		items["a"].Earlier = 8
		items["a"].Thread[49] = Comment{By: "Robin", Text: "And one more."}
		if n := look(); len(n) != 1 || n[0].What != Wrote {
			t.Fatalf("line 58 of a long thread: %+v", n)
		}
		// The user files the agent's own task as waiting for the agent: it
		// stays its task, and is no new work.
		waiting = []Item{{ID: "a"}, {ID: "t"}}
		items["t"].Rev = 12
		if n := look(); len(n) != 0 {
			t.Fatalf("its own task, filed as waiting for it: %+v", n)
		}
		waiting = []Item{{ID: "a"}}
		// Taken back and handed over again: new again.
		waiting = nil
		look()
		waiting = []Item{{ID: "a"}}
		if n := look(); len(n) != 1 || n[0].What != NewWork {
			t.Fatalf("handed over again: %+v", n)
		}
	}
	// Wait gives up on a refused token and when its context ends.
	w := &Waiter{Client: New(c.base, "wrong"), Name: "Nuro"}
	if _, err := w.Wait(ctx); !Refused(err) {
		t.Errorf("a refused token: %v", err)
	}
	waiting, work = nil, nil
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := (&Waiter{Client: c, Name: "Nuro"}).Wait(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a context that ends: %v", err)
	}
}
