package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func init() { backoff = time.Millisecond }

func TestNew(t *testing.T) {
	if _, err := New(Options{Provider: "anthropic"}); err == nil {
		t.Error("a provider without a key was accepted")
	}
	if _, err := New(Options{Provider: "openai", APIKey: "k"}); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Errorf("unknown provider: %v", err)
	}
	for provider, want := range map[string]string{"": "anthropic claude-opus-5-5", "Anthropic": "anthropic claude-opus-5-5", "gemini": "gemini gemini-3.8-flash"} {
		p, err := New(Options{Provider: provider, APIKey: "k"})
		if err != nil || p.Name() != want || p.Local() {
			t.Errorf("provider %q: %v %v", provider, p, err)
		}
	}
	if p, _ := New(Options{Provider: "gemini", APIKey: "k", Model: "other"}); p.Name() != "gemini other" {
		t.Errorf("model override: %s", p.Name())
	}
}

func TestAnthropic(t *testing.T) {
	var calls atomic.Int32
	var seen map[string]any
	var header http.Header
	reply := `{"content":[{"type":"thinking","thinking":""},{"type":"text","text":"Hello "},{"type":"text","text":"there"}],"stop_reason":"end_turn"}`
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		header = r.Header.Clone()
		body, _ := io.ReadAll(r.Body)
		seen = nil
		json.Unmarshal(body, &seen)
		if r.URL.Path != "/v1/messages" || r.Method != "POST" {
			t.Errorf("request to %s %s", r.Method, r.URL.Path)
		}
		if status == 529 && n < 2 { // overloaded once, then fine
			w.Header().Set("retry-after", "0")
			w.WriteHeader(529)
			io.WriteString(w, `{"error":{"message":"overloaded"}}`)
			return
		}
		if status != 200 && status != 529 {
			w.WriteHeader(status)
			io.WriteString(w, `{"error":{"message":"credit balance is too low"}}`)
			return
		}
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	p, _ := New(Options{APIKey: "secret", BaseURL: srv.URL})
	got, err := p.Ask(context.Background(), "be brief", "hi")
	if err != nil || got != "Hello there" {
		t.Fatalf("ask: %q %v", got, err)
	}
	if header.Get("x-api-key") != "secret" || header.Get("anthropic-version") == "" || header.Get("anthropic-beta") != "server-side-fallback-2026-07-01" {
		t.Errorf("headers: %v", header)
	}
	if seen["model"] != "claude-opus-5-5" || seen["system"] != "be brief" || seen["fallbacks"] != "default" || seen["max_tokens"] != float64(16000) {
		t.Errorf("body: %v", seen)
	}
	// Nothing that current models reject: no thinking budget, no sampling settings.
	for _, k := range []string{"thinking", "temperature", "top_p", "top_k"} {
		if _, ok := seen[k]; ok {
			t.Errorf("the request sets %q", k)
		}
	}
	// A model without the refusal fallback gets a plain request.
	old, _ := New(Options{APIKey: "secret", BaseURL: srv.URL, Model: "claude-sonnet-4-6"})
	if _, err := old.Ask(context.Background(), "s", "m"); err != nil || seen["fallbacks"] != nil || header.Get("anthropic-beta") != "" {
		t.Errorf("older model: %v, fallbacks %v, beta %q", err, seen["fallbacks"], header.Get("anthropic-beta"))
	}
	// Overloaded once: retried.
	calls.Store(0)
	status = 529
	if got, err := p.Ask(context.Background(), "s", "m"); err != nil || got != "Hello there" || calls.Load() != 2 {
		t.Errorf("after one 529: %q %v, %d calls", got, err, calls.Load())
	}
	// A request error is not retried and names what the vendor said.
	calls.Store(0)
	status = 400
	if _, err := p.Ask(context.Background(), "s", "m"); err == nil || !strings.Contains(err.Error(), "credit balance") || errors.Is(err, ErrUnavailable) || calls.Load() != 1 {
		t.Errorf("a 400: %v, %d calls", err, calls.Load())
	}
	// A refusal and a cut-off answer are errors, not answers.
	status = 200
	reply = `{"content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber"}}`
	if _, err := p.Ask(context.Background(), "s", "m"); !errors.Is(err, ErrRefused) {
		t.Errorf("refusal: %v", err)
	}
	reply = `{"content":[{"type":"text","text":"half an ans"}],"stop_reason":"max_tokens"}`
	if _, err := p.Ask(context.Background(), "s", "m"); err == nil || !strings.Contains(err.Error(), "output limit") {
		t.Errorf("cut off: %v", err)
	}
	// The key is in no error message.
	srv.Close()
	if _, err := p.Ask(context.Background(), "s", "m"); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "secret") {
		t.Errorf("server gone: %v", err)
	}
}

func TestGemini(t *testing.T) {
	var seen map[string]any
	var header http.Header
	var path string
	reply := `{"candidates":[{"content":{"parts":[{"text":"scratch","thought":true},{"text":"Hallo"}]},"finishReason":"STOP"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header, path = r.Header.Clone(), r.URL.String()
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &seen)
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	p, _ := New(Options{Provider: "gemini", APIKey: "secret", BaseURL: srv.URL})
	got, err := p.Ask(context.Background(), "be brief", "hi")
	if err != nil || got != "Hallo" {
		t.Fatalf("ask: %q %v", got, err)
	}
	if path != "/v1beta/models/gemini-3.8-flash:generateContent" || header.Get("x-goog-api-key") != "secret" || strings.Contains(path, "secret") {
		t.Errorf("request: %s %v", path, header)
	}
	sys, _ := json.Marshal(seen["systemInstruction"])
	msg, _ := json.Marshal(seen["contents"])
	if !strings.Contains(string(sys), "be brief") || !strings.Contains(string(msg), `"role":"user"`) || !strings.Contains(string(msg), "hi") {
		t.Errorf("body: %s %s", sys, msg)
	}
	reply = `{"promptFeedback":{"blockReason":"SAFETY"}}`
	if _, err := p.Ask(context.Background(), "s", "m"); !errors.Is(err, ErrRefused) {
		t.Errorf("blocked prompt: %v", err)
	}
	reply = `{"candidates":[{"content":{"parts":[{"text":"half"}]},"finishReason":"MAX_TOKENS"}]}`
	if _, err := p.Ask(context.Background(), "s", "m"); err == nil || !strings.Contains(err.Error(), "output limit") {
		t.Errorf("cut off: %v", err)
	}
}

// fake answers with a fixed text and remembers what it was asked.
type fake struct {
	answers []string
	asked   []string
	err     error
}

func (f *fake) Name() string { return "fake" }
func (f *fake) Local() bool  { return true }
func (f *fake) Ask(_ context.Context, system, message string) (string, error) {
	f.asked = append(f.asked, system+"\n---\n"+message)
	if f.err != nil {
		return "", f.err
	}
	a := f.answers[min(len(f.asked)-1, len(f.answers)-1)]
	return a, nil
}

func TestSuggestTaskLines(t *testing.T) {
	note := "Call with the plumber and Dana, 19 Nov.\n\nThe pipe has to be replaced, two days of work.\nSven sends the photos of the kitchen\nby Friday. Dana gets a second quote.\n\nSomeone should check the insurance.\n- [ ] order the tiles\n"
	f := &fake{answers: []string{"```json\n" + `[
	 {"who":"Me","text":"Send the photos of the kitchen by Friday","quote":"Sven sends the photos of the kitchen by Friday."},
	 {"who":"Dana","text":"Get a second quote","quote":"Dana gets a second quote."},
	 {"who":"","text":"Check the insurance","quote":"Someone should check the insurance."},
	 {"who":"Lee","text":"Invented task","quote":"Lee will paint the walls."},
	 {"who":"Dana","text":"","quote":"Dana gets a second quote."},
	 {"who":"Dana","text":"Get a second quote","quote":"Dana gets a second quote."}
	]` + "\n```"}}
	lines, err := SuggestTaskLines(context.Background(), f, "Call with the plumber", note, []string{"Sven", "SE"})
	if err != nil {
		t.Fatal(err)
	}
	// The invented one (its quote is not in the note), the empty one and the
	// repeated one are gone. A quote across a line break still counts.
	if len(lines) != 3 || lines[0] != (TaskLine{"me", "Send the photos of the kitchen by Friday", "Sven sends the photos of the kitchen by Friday."}) ||
		lines[1].Who != "Dana" || lines[2].Who != "" {
		t.Fatalf("lines: %+v", lines)
	}
	if !strings.Contains(f.asked[0], "The reader appears in notes as: Sven, SE.") || !strings.Contains(f.asked[0], note) || !strings.Contains(f.asked[0], "JSON array") {
		t.Errorf("what was asked:\n%s", f.asked[0])
	}
	if got, want := Format(lines, "Me", "Open"), "- [ ] Me: Send the photos of the kitchen by Friday\n- [ ] Dana: Get a second quote\n- [ ] Open: Check the insurance\n"; got != want {
		t.Errorf("formatted:\n%s", got)
	}
	// Nothing found, garbage, and a provider error.
	if lines, err := SuggestTaskLines(context.Background(), &fake{answers: []string{"[]"}}, "t", note, nil); err != nil || len(lines) != 0 {
		t.Errorf("nothing found: %v %v", lines, err)
	}
	if _, err := SuggestTaskLines(context.Background(), &fake{answers: []string{"I could not find any."}}, "t", note, nil); err == nil {
		t.Error("an answer that is not JSON was accepted")
	}
	if _, err := SuggestTaskLines(context.Background(), &fake{err: ErrUnavailable}, "t", note, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("provider error: %v", err)
	}
	// A long note is asked about in parts, and each part's finds are kept.
	long := strings.Repeat("Filler paragraph with nothing to do in it.\n\n", 900) + "Dana gets a second quote.\n\n" + strings.Repeat("More filler.\n\n", 900) + "Sven sends the photos."
	lf := &fake{answers: []string{`[]`, `[{"who":"Dana","text":"Get a second quote","quote":"Dana gets a second quote."}]`, `[{"who":"me","text":"Send the photos","quote":"Sven sends the photos."}]`}}
	lines, err = SuggestTaskLines(context.Background(), lf, "long", long, []string{"Sven"})
	if err != nil || len(lf.asked) < 2 || len(lines) != 2 {
		t.Errorf("long note: %d requests, %+v, %v", len(lf.asked), lines, err)
	}
	for _, a := range lf.asked {
		if len(a) > maxPart+len(taskLinesPrompt)+400 {
			t.Errorf("a request of %d characters", len(a))
		}
	}
}

// TestSuggestLabels: only offered values for actions that were asked about
// come back; the model sees numbers and titles, not IDs.
func TestSuggestLabels(t *testing.T) {
	f := &fake{answers: []string{"```json\n" + `[{"n":1,"context":"calls","time":"15m","energy":"low"},
		{"n":"2","context":"moon","time":"3h","energy":"med"},
		{"n":3,"context":"spa","time":"","energy":""},
		{"n":9,"context":"calls"},
		{"n":"x","context":"calls"}]` + "\n```"}}
	actions := []Unlabelled{{ID: "01A", Title: "Call the plumber\nabout the quote", Project: "Bathroom"}, {ID: "01B", Title: "Write the report"}, {ID: "01C", Title: "Think"}}
	got, err := SuggestLabels(context.Background(), f, actions, []string{"calls", "office", "agenda:Kim"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["01A"] != (Label{"calls", "15m", "low"}) || got["01B"] != (Label{Energy: "med"}) {
		t.Errorf("labels: %+v", got)
	}
	msg := f.asked[0]
	if strings.Contains(msg, "01A") || !strings.Contains(msg, "1. Call the plumber about the quote (project: Bathroom)") || !strings.Contains(msg, "Places: calls, office, agenda:Kim") {
		t.Errorf("message:\n%s", msg)
	}
	f.answers = []string{"I cannot do that."}
	if _, err := SuggestLabels(context.Background(), f, actions, nil); err == nil {
		t.Error("an answer that is no list was accepted")
	}
	if got, err := SuggestLabels(context.Background(), f, nil, nil); err != nil || len(got) != 0 || len(f.asked) != 2 {
		t.Errorf("nothing to ask: %v %v, %d requests", got, err, len(f.asked))
	}
}

// TestSuggestClarify: only offered values come back, and the title is one line.
func TestSuggestClarify(t *testing.T) {
	f := &fake{answers: []string{`Here you go: {"kind":"project","action":"Call the plumber\nabout the quote","outcome":"Bathroom is renovated","title":"","project":2,"context":"calls","time":"15m","energy":"extreme"}`,
		`{"kind":"chore","title":"","project":7,"context":"moon","time":"","energy":""}`, "no"}}
	got, err := SuggestClarify(context.Background(), f, "plumber?? quote", "2026-11-23", []string{"calls", "home"}, []string{"Garden", "Bathroom"})
	want := map[string]string{"kind": "project", "action": "Call the plumber about the quote", "outcome": "Bathroom is renovated", "project": "1", "context": "calls", "time": "15m"}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("got %v %v, want %v", got, err, want)
	}
	if msg := f.asked[0]; !strings.Contains(msg, "2. Bathroom") || !strings.Contains(msg, "Places: calls, home") || !strings.Contains(msg, "plumber?? quote") {
		t.Errorf("message:\n%s", msg)
	}
	if got, err := SuggestClarify(context.Background(), f, "x", "2026-11-23", nil, nil); err != nil || len(got) != 0 {
		t.Errorf("nothing usable: %v %v", got, err)
	}
	if _, err := SuggestClarify(context.Background(), f, "x", "2026-11-23", nil, nil); err == nil {
		t.Error("an answer that is no object was accepted")
	}
}

// TestWhyItFailed: a rate limit, a rejected key and an unknown model are
// told apart, for both providers, with the provider's own words kept.
func TestWhyItFailed(t *testing.T) {
	backoff = time.Millisecond
	status := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, `{"error":{"message":"the vendor's reason"}}`)
	}))
	defer srv.Close()
	for _, provider := range []string{"anthropic", "gemini"} {
		p, err := New(Options{Provider: provider, APIKey: "k", BaseURL: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			status int
			is     []error
			not    []error
		}{
			{429, []error{ErrQuota, ErrUnavailable}, []error{ErrKey}},
			{503, []error{ErrUnavailable}, []error{ErrQuota, ErrKey, ErrModel}},
			{401, []error{ErrKey}, []error{ErrUnavailable}},
			{403, []error{ErrKey}, []error{ErrUnavailable}},
			{404, []error{ErrModel}, []error{ErrUnavailable, ErrKey}},
			{400, nil, []error{ErrUnavailable, ErrKey, ErrModel, ErrQuota}},
		} {
			status = c.status
			_, err := p.Ask(context.Background(), "s", "m")
			if err == nil || !strings.Contains(err.Error(), "the vendor's reason") {
				t.Errorf("%s %d: %v", provider, c.status, err)
			}
			for _, want := range c.is {
				if !errors.Is(err, want) {
					t.Errorf("%s %d: %v is not %v", provider, c.status, err, want)
				}
			}
			for _, bad := range c.not {
				if errors.Is(err, bad) {
					t.Errorf("%s %d: %v is %v", provider, c.status, err, bad)
				}
			}
		}
	}
}

// TestNoLongWait: when the provider asks to wait longer than the caller
// has, the caller gets the provider's reason at once, not a timeout later.
func TestNoLongWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("retry-after", "20")
		w.WriteHeader(503)
		io.WriteString(w, `{"error":{"message":"high demand"}}`)
	}))
	defer srv.Close()
	p, _ := New(Options{Provider: "gemini", APIKey: "k", BaseURL: srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	_, err := p.Ask(ctx, "s", "m")
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "high demand") || time.Since(start) > 2*time.Second {
		t.Errorf("after %v: %v", time.Since(start), err)
	}
}

// TestLocal: a model on one's own machines, over the chat-completions API.
// It counts as local, needs no key, and its scratchpad is not the answer.
func TestLocal(t *testing.T) {
	var seen map[string]any
	var header http.Header
	var path string
	reply := `{"choices":[{"message":{"role":"assistant","content":"<think>hm</think>\nHallo"},"finish_reason":"stop"}]}`
	code := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header, path = r.Header.Clone(), r.URL.String()
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &seen)
		w.WriteHeader(code)
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	if _, err := New(Options{Provider: "local", Model: "m"}); err == nil {
		t.Error("local without a url was accepted")
	}
	p, err := New(Options{Provider: "local", BaseURL: srv.URL + "/v1/", Model: "gemma-test"})
	if err != nil || !p.Local() || p.Name() != "local gemma-test" {
		t.Fatalf("new: %v %v", p, err)
	}
	got, err := p.Ask(context.Background(), "be brief", "hi")
	if err != nil || got != "Hallo" {
		t.Fatalf("ask: %q %v", got, err)
	}
	msgs, _ := json.Marshal(seen["messages"])
	if path != "/v1/chat/completions" || header.Get("Authorization") != "" || seen["model"] != "gemma-test" || seen["max_tokens"] != float64(4096) ||
		string(msgs) != `[{"content":"be brief","role":"system"},{"content":"hi","role":"user"}]` {
		t.Errorf("request: %s auth=%q %v", path, header.Get("Authorization"), seen)
	}
	keyed, _ := New(Options{Provider: "local", BaseURL: srv.URL + "/v1", Model: "m", APIKey: "k"})
	if keyed.Ask(context.Background(), "s", "m"); header.Get("Authorization") != "Bearer k" {
		t.Errorf("with a key: %q", header.Get("Authorization"))
	}
	reply = `{"choices":[{"message":{"content":"half"},"finish_reason":"length"}]}`
	if _, err := p.Ask(context.Background(), "s", "m"); err == nil || !strings.Contains(err.Error(), "output limit") {
		t.Errorf("cut off: %v", err)
	}
	code, reply = 404, `{"error":{"message":"model not found"}}`
	if _, err := p.Ask(context.Background(), "s", "m"); !errors.Is(err, ErrModel) || !strings.Contains(err.Error(), "/v1/chat/completions") {
		t.Errorf("unknown model: %v", err)
	}
}

// TestLocalSignIn: a model server behind a sign-in service. The token is
// fetched with the client's id and secret, used until it runs out, and
// fetched anew when the model server stops taking it. Certificates nobody
// signed are accepted only where the operator said so.
func TestLocalSignIn(t *testing.T) {
	var asked, issued atomic.Int32
	var form, bearer atomic.Value
	valid := "t1"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			r.ParseForm()
			form.Store(r.PostForm.Encode())
			if r.PostForm.Get("client_secret") != "s3" {
				w.WriteHeader(401)
				io.WriteString(w, `{"error":"unauthorized_client","error_description":"Invalid client secret"}`)
				return
			}
			n := issued.Add(1)
			io.WriteString(w, `{"access_token":"t`+string(rune('0'+n))+`","expires_in":300}`)
			return
		}
		asked.Add(1)
		bearer.Store(r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer "+valid {
			w.WriteHeader(401)
			io.WriteString(w, `{"error":{"message":"token not active"}}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	defer func(d time.Duration) { backoff = d }(backoff)
	backoff = time.Millisecond
	o := Options{Provider: "local", BaseURL: srv.URL + "/v1", Model: "m", TokenURL: srv.URL + "/token", ClientID: "dev", ClientSecret: "s3"}
	for _, bad := range []Options{{ClientSecret: "s3"}, {ClientID: "dev"}, {ClientID: "dev", ClientSecret: "s3", APIKey: "k"}} {
		bad.Provider, bad.BaseURL, bad.Model, bad.TokenURL = "local", o.BaseURL, "m", o.TokenURL
		if _, err := New(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	ctx := context.Background()
	strict, _ := New(o)
	if _, err := strict.Ask(ctx, "s", "m"); !errors.Is(err, ErrUnavailable) || issued.Load() != 0 {
		t.Fatalf("a certificate nobody signed: %v", err)
	}
	o.Insecure = true
	p, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got, err := p.Ask(ctx, "s", "m"); err != nil || got != "ok" {
			t.Fatalf("ask: %q %v", got, err)
		}
	}
	if issued.Load() != 1 || asked.Load() != 2 || bearer.Load() != "Bearer t1" ||
		form.Load() != "client_id=dev&client_secret=s3&grant_type=client_credentials" {
		t.Errorf("one token for two questions: issued %d, asked %d, %v, %v", issued.Load(), asked.Load(), bearer.Load(), form.Load())
	}
	valid = "t2" // the first token is withdrawn before its time
	if got, err := p.Ask(ctx, "s", "m"); err != nil || got != "ok" || issued.Load() != 2 {
		t.Errorf("after the token was withdrawn: %q %v, issued %d", got, err, issued.Load())
	}
	valid = "none" // a new token that is refused all the same is the end of it
	asked.Store(0)
	if _, err := p.Ask(ctx, "s", "m"); !errors.Is(err, ErrKey) || asked.Load() != 2 {
		t.Errorf("a refused new token: %v after %d", err, asked.Load())
	}
	o.ClientSecret = "wrong"
	w, _ := New(o)
	if _, err := w.Ask(ctx, "s", "m"); !errors.Is(err, ErrKey) || !strings.Contains(err.Error(), "Invalid client secret") || strings.Contains(err.Error(), "wrong") {
		t.Errorf("a wrong secret: %v", err)
	}
}

func TestSpeech(t *testing.T) {
	var got atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer k1" {
			w.WriteHeader(404)
			return
		}
		f, h, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		b, _ := io.ReadAll(f)
		got.Store(r.FormValue("model") + " " + h.Filename + " " + string(b))
		io.WriteString(w, `{"text":" Call the harbour office. "}`)
	}))
	defer srv.Close()
	for _, bad := range []Options{{Model: "m"}, {BaseURL: "http://x/v1"}, {BaseURL: "http://x/v1", Model: "m", TokenURL: "http://x/t"}} {
		if _, err := NewSpeech(bad, true); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	s, err := NewSpeech(Options{BaseURL: srv.URL + "/v1/", Model: "whisper", APIKey: "k1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	text, err := s.Transcribe(context.Background(), "voice.webm", []byte("AUDIO"))
	if err != nil || text != "Call the harbour office." {
		t.Fatalf("%q, %v", text, err)
	}
	if got.Load() != "whisper voice.webm AUDIO" || !s.Local() || s.Name() != "speech whisper" {
		t.Errorf("sent %q", got.Load())
	}
	s, _ = NewSpeech(Options{BaseURL: srv.URL + "/v1", Model: "whisper", APIKey: "wrong"}, false)
	if _, err := s.Transcribe(context.Background(), "voice.webm", nil); !errors.Is(err, ErrModel) {
		t.Errorf("a wrong address or key: %v", err)
	}
}
