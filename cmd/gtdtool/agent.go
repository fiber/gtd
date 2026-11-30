package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/fiber/gtd/web/linkc"
)

// gtdtool agent: a runner that works on actions handed over to it.
//
// It sits at the other end of a link where a second gtd server would be
// (web/handover.go). The user makes a link on their server, gives its code
// to this runner, and hands actions over to that link. For each one the
// runner starts a command, by default Claude Code without a terminal, with
// the action's text and thread as the prompt, in a directory of its own. What
// the command prints goes back as a comment on the user's action, with what
// became of it: done, or handed back with the question or the reason. When
// the user answers in the thread, the command runs again with the thread so
// far.
//
// The runner changes nothing on the server but through the link's token,
// which may deliver comments and collect from that one outbox. The user's
// action stays theirs: it waits, and they decide what the answer means.

// agentCommand is what runs for a task unless another command is given:
// Claude Code, printing its answer and leaving. It may search and read the
// web, and read and write files in the task's directory. It has no shell.
// Whatever else it would ask permission for is refused, as nobody is there
// to answer.
var agentCommand = []string{"claude", "-p",
	"--tools", "WebSearch,WebFetch,Read,Write,Edit,Glob,Grep",
	"--allowedTools", "WebSearch,WebFetch,Read,Glob,Grep",
	"--permission-mode", "acceptEdits",
	"--permission-prompts", "none",
	"--no-session-persistence",
	"--output-format", "text"}

const (
	agentQuestion = "QUESTION" // the first line of an answer that asks the user
	agentMaxText  = 60000      // bytes of an answer that travel; the whole is in the task's directory
	agentMaxOut   = 4 << 20    // bytes of output kept from one run
)

// agentTurn is one entry of a task's thread, as the runner knows it.
type agentTurn struct {
	Who  string    `json:"who"` // "user" or "agent"
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// agentTask is one handed-over action (or a plain capture sent to the link).
type agentTask struct {
	ID      string      `json:"id"` // the item's ID on the user's server
	Plain   bool        `json:"plain,omitempty"`
	Text    string      `json:"text"`
	Thread  []agentTurn `json:"thread,omitempty"`
	Runs    int         `json:"runs"`
	Pending bool        `json:"pending,omitempty"` // it waits for a run
}

// agentNote is a note on its way to the user's server, in the form the
// link's outbox takes (web/handover.go). Kind "capture" is the runner's own:
// the answer to a plain capture, which goes back as a capture.
type agentNote struct {
	ID      string `json:"id"`
	Origin  string `json:"origin"`
	To      string `json:"to"`
	Kind    string `json:"kind"`
	Outcome string `json:"outcome,omitempty"`
	Text    string `json:"text,omitempty"`
}

type agentState struct {
	Tasks map[string]*agentTask `json:"tasks"`
	Out   []agentNote           `json:"out,omitempty"` // not confirmed by the server yet
}

type agentRunner struct {
	link    *linkc.Client
	dir     string // state.json and tasks/<id>/
	command []string
	timeout time.Duration
	log     io.Writer
	now     func() time.Time
	st      agentState
}

func cmdAgent(args []string, stdout, stderr io.Writer) error {
	var (
		url, codeFile, dir string
		timeout, every     time.Duration
		once               bool
	)
	fs := flag.NewFlagSet("gtdtool agent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&url, "url", os.Getenv("GTD_AGENT_URL"), "")
	fs.StringVar(&codeFile, "code-file", "", "")
	fs.StringVar(&dir, "state", os.Getenv("GTD_AGENT_STATE"), "")
	fs.DurationVar(&timeout, "timeout", 30*time.Minute, "")
	fs.DurationVar(&every, "every", time.Minute, "")
	fs.BoolVar(&once, "once", false, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("agent: want -url server -code-file file [-state dir] [-timeout 30m] [-every 1m] [-once] [-- command...] (%v)", err)
	}
	rest := fs.Args()
	code := os.Getenv("GTD_AGENT_CODE")
	if codeFile != "" {
		data, err := os.ReadFile(codeFile)
		if err != nil {
			return fmt.Errorf("gtdtool agent: the link's code: %w", err)
		}
		code = string(data)
	}
	if url == "" || strings.TrimSpace(code) == "" {
		return errors.New("gtdtool agent: want -url <the gtd server's address> and the link's code in -code-file <file> or $GTD_AGENT_CODE")
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("gtdtool agent: no -state directory given and no home directory: %w", err)
		}
		dir = filepath.Join(home, ".gtd-agent")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The key this runner seals with. The server takes the code from the
	// first key that uses it, so it stays with the state.
	key, err := sealKey(dir)
	if err != nil {
		return err
	}
	link, err := linkc.NewClient(url, code, key)
	if err != nil {
		return fmt.Errorf("gtdtool agent: %s", agentWhy(err))
	}
	defer link.Close()
	r := &agentRunner{link: link, dir: dir, command: rest, timeout: timeout, log: stderr, now: time.Now}
	if len(r.command) == 0 {
		r.command = agentCommand
	}
	if err := r.load(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if once {
		if err := r.cycle(ctx); err != nil {
			return fmt.Errorf("gtdtool agent: %s", agentWhy(err))
		}
		return nil
	}
	fmt.Fprintf(stdout, "gtdtool agent: collecting from %s, state in %s, running %q\n", url, dir, r.command[0])
	wake := link.Wake(ctx)
	for {
		if err := r.cycle(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(stderr, "gtdtool agent: %s\n", agentWhy(err))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		case <-time.After(every):
		}
	}
}

// agentWhy puts the server's short answers into an operator's words.
func agentWhy(err error) string {
	hint := map[string]string{
		"link.token":       "the server does not accept the link's code (was the link removed there?)",
		"link.pinned":      "the link's code is in use by another program: it works from the first one that used it only. Remove the link on the server, make it again, and give this runner the new code",
		"link.sealed":      "the sealed message could not be opened: the code is not from the server at this address, or something in between changed it",
		"link.unreachable": "the server cannot be reached at this address",
		"link.no_gtd":      "there is a web server at this address, but no gtd under this path",
		"link.url":         "the address must be https://…, or http:// on this machine",
		"link.code":        "the link's code is damaged: copy it again, whole",
	}[err.Error()]
	if hint == "" {
		return err.Error()
	}
	return hint
}

func (r *agentRunner) load() error {
	r.st = agentState{Tasks: map[string]*agentTask{}}
	data, err := os.ReadFile(filepath.Join(r.dir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &r.st); err != nil {
		return fmt.Errorf("gtdtool agent: %s: %v", filepath.Join(r.dir, "state.json"), err)
	}
	if r.st.Tasks == nil {
		r.st.Tasks = map[string]*agentTask{}
	}
	return nil
}

// save writes the state through a temporary file, so that a crash leaves
// the old state or the new one.
func (r *agentRunner) save() error {
	data, err := json.MarshalIndent(r.st, "", " ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(r.dir, "state.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(r.dir, "state.json"))
}

// cycle delivers what waits here, collects what waits there, and works on
// the tasks that wait for a run, one after the other.
func (r *agentRunner) cycle(ctx context.Context) error {
	if err := r.flush(); err != nil {
		return err
	}
	if err := r.collect(); err != nil {
		return err
	}
	var waiting []string
	for id, t := range r.st.Tasks {
		if t.Pending {
			waiting = append(waiting, id)
		}
	}
	sort.Strings(waiting)
	for _, id := range waiting {
		if ctx.Err() != nil {
			return nil
		}
		if err := r.work(ctx, r.st.Tasks[id]); err != nil {
			return err
		}
		if err := r.flush(); err != nil {
			return err
		}
	}
	return nil
}

// flush delivers the queued notes. What the server confirms is forgotten;
// the rest stays for the next time.
func (r *agentRunner) flush() error {
	var notes []agentNote
	for _, n := range r.st.Out {
		if n.Kind != "capture" {
			notes = append(notes, n)
			continue
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		mw.WriteField("text", n.Text)
		mw.WriteField("via", "agent")
		mw.WriteField("ref", n.Origin)
		mw.WriteField("op", "agent-"+n.ID) // the same on every attempt: captured once
		mw.Close()
		if _, err := r.link.Do("POST", "/api/v1/capture", mw.FormDataContentType(), &buf); err != nil {
			return err
		}
		r.st.Out = slices.DeleteFunc(r.st.Out, func(x agentNote) bool { return x.ID == n.ID })
		if err := r.save(); err != nil {
			return err
		}
	}
	if len(notes) == 0 {
		return nil
	}
	body, _ := json.Marshal(notes)
	data, err := r.link.Do("POST", "/api/v1/outbox/notes", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	var res struct {
		Done []string `json:"done"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return fmt.Errorf("the server's answer to the notes: %v", err)
	}
	r.st.Out = slices.DeleteFunc(r.st.Out, func(n agentNote) bool { return slices.Contains(res.Done, n.ID) })
	return r.save()
}

// collect takes new tasks from the link's outbox and the user's answers
// from its notes. Each is recorded here before the server is told to forget
// it.
func (r *agentRunner) collect() error {
	data, err := r.link.Do("GET", "/api/v1/outbox?agent=1", "", nil)
	if err != nil {
		return err
	}
	var waiting []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
		Hand bool   `json:"hand"`
	}
	if err := json.Unmarshal(data, &waiting); err != nil {
		return fmt.Errorf("the link's outbox: %v", err)
	}
	for _, o := range waiting {
		if r.st.Tasks[o.ID] == nil {
			r.st.Tasks[o.ID] = &agentTask{ID: o.ID, Plain: !o.Hand, Text: o.Text, Pending: true}
			fmt.Fprintf(r.log, "gtdtool agent: new task %s: %s\n", o.ID, firstLineOf(o.Text))
		}
		if err := r.save(); err != nil {
			return err
		}
		if _, err := r.link.Do("POST", "/api/v1/outbox/"+o.ID+"/ack", "", nil); err != nil {
			return err
		}
	}
	data, err = r.link.Do("GET", "/api/v1/outbox/notes", "", nil)
	if err != nil {
		return err
	}
	var notes []agentNote
	if err := json.Unmarshal(data, &notes); err != nil {
		return fmt.Errorf("the link's notes: %v", err)
	}
	var seen []string
	for _, n := range notes {
		if n.Kind != "comment" || n.To != "copy" {
			continue // something this version does not know stays there
		}
		seen = append(seen, n.ID)
		t := r.st.Tasks[n.Origin]
		if t == nil || strings.TrimSpace(n.Text) == "" {
			continue
		}
		t.Thread = append(t.Thread, agentTurn{Who: "user", Text: n.Text, At: r.now()})
		t.Pending = true
		fmt.Fprintf(r.log, "gtdtool agent: the user answered on task %s\n", t.ID)
	}
	if len(seen) == 0 {
		return nil
	}
	if err := r.save(); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string][]string{"ids": seen})
	_, err = r.link.Do("POST", "/api/v1/outbox/notes/ack", "application/json", bytes.NewReader(body))
	return err
}

// work runs the command for a task and queues what it answered.
func (r *agentRunner) work(ctx context.Context, t *agentTask) error {
	dir := filepath.Join(r.dir, "tasks", safeName(t.ID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fmt.Fprintf(r.log, "gtdtool agent: working on task %s (run %d)\n", t.ID, t.Runs+1)
	answer, failure := r.run(ctx, dir, agentPrompt(t))
	if ctx.Err() != nil {
		return nil // stopped: the task waits for the next start
	}
	t.Runs++
	t.Pending = false
	os.WriteFile(filepath.Join(dir, fmt.Sprintf("answer-%d.md", t.Runs)), []byte(answer+failure), 0o600)
	note := agentNote{ID: fmt.Sprintf("%s-%d", t.ID, t.Runs), Origin: t.ID, To: "origin", Kind: "outcome", Outcome: "done", Text: clip(answer)}
	first, rest, _ := strings.Cut(answer, "\n")
	switch {
	case failure != "":
		note.Outcome, note.Text = "handed_back", clip(failure)
	case strings.HasPrefix(strings.TrimSpace(first), agentQuestion):
		question := strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(strings.TrimSpace(first), agentQuestion), ": ") + "\n" + rest)
		note.Outcome, note.Text = "handed_back", clip(question)
	}
	t.Thread = append(t.Thread, agentTurn{Who: "agent", Text: note.Text, At: r.now()})
	if t.Plain {
		// Nothing waits for a plain capture over there: the answer goes back
		// as a capture of its own.
		note = agentNote{ID: note.ID, Origin: t.ID, Kind: "capture", Text: "Re: " + firstLineOf(t.Text) + "\n\n" + note.Text}
	}
	r.st.Out = append(r.st.Out, note)
	fmt.Fprintf(r.log, "gtdtool agent: task %s: %s\n", t.ID, map[bool]string{true: "answered", false: "handed back"}[note.Outcome != "handed_back"])
	return r.save()
}

// run starts the command in dir with the prompt on its standard input and
// returns what it printed, or why there is no answer.
func (r *agentRunner) run(ctx context.Context, dir, prompt string) (answer, failure string) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.command[0], r.command[1:]...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	var out, errOut limited
	out.max, errOut.max = agentMaxOut, 8<<10
	cmd.Stdout, cmd.Stderr = &out, &errOut
	// A group of its own, so that stopping it stops what it started too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	answer = strings.TrimSpace(out.buf.String())
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return answer, fmt.Sprintf("The agent did not finish within %s and was stopped. Say in the thread how to go on, and it tries again.", r.timeout)
	case err != nil:
		why := strings.TrimSpace(errOut.buf.String())
		if why == "" {
			why = err.Error()
		}
		return answer, "The agent's command failed: " + why
	case answer == "":
		return "", "The agent's command printed no answer."
	}
	return answer, ""
}

// limited keeps the first max bytes written to it.
type limited struct {
	buf bytes.Buffer
	max int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// agentPrompt is what the command is told: the task, the thread so far, and
// how to answer.
func agentPrompt(t *agentTask) string {
	var b strings.Builder
	b.WriteString("You are working on a task that a person handed over to you from their to-do system. They are not at the keyboard: nobody can answer you while you work.\n\n")
	b.WriteString("Work in the current directory; files from your earlier runs on this task are there. Your reply is added to the task's thread as a comment, so reply with the result itself, in Markdown, as short as it can be and complete.\n")
	b.WriteString("If you cannot finish without an answer from them, do not guess: reply with a first line that reads exactly " + agentQuestion + " and put what you need to know below it. You are run again when they have answered.\n\n")
	b.WriteString("The task:\n\n" + strings.TrimSpace(t.Text) + "\n")
	if len(t.Thread) > 0 {
		b.WriteString("\nThe thread so far, oldest first:\n")
		for _, turn := range t.Thread {
			who := map[string]string{"user": "They wrote", "agent": "You replied"}[turn.Who]
			b.WriteString("\n" + who + ":\n" + strings.TrimSpace(turn.Text) + "\n")
		}
	}
	return b.String()
}

func clip(s string) string {
	if len(s) <= agentMaxText {
		return s
	}
	// Cut between characters, not inside one.
	return strings.ToValidUTF8(s[:agentMaxText], "") + "\n\n(cut here: the whole answer is in the task's directory on the machine the agent runs on)"
}

func firstLineOf(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// safeName makes an item ID fit for a directory name.
func safeName(id string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			return c
		}
		return '_'
	}, id)
}

// sealKey reads this runner's sealing key from its state directory, or
// makes it on the first run. It is the same file and form as a server's.
func sealKey(dir string) (*[32]byte, error) {
	path := filepath.Join(dir, "link_box.key")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = make([]byte, 32)
		rand.Read(data)
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		return nil, err
	}
	if len(data) != 32 {
		return nil, fmt.Errorf("%s: want 32 bytes, found %d", path, len(data))
	}
	return (*[32]byte)(data), nil
}
