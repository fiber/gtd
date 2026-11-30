package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// watch-gerrit: one pass over the Gerrit changes the user's actions wait
// for. It asks gtd for the open signals of source "gerrit" (their names,
// nothing else), asks Gerrit for the status of those changes, and reports
// to gtd the ones that are over. What it sends to gtd is the change's
// number, "merged" or "abandoned", and the change's address: no subject, no
// text.
//
// Gerrit is asked over its SSH interface ("gerrit query"), by running the
// machine's own ssh: the key, the agent, ~/.ssh/config and known_hosts are
// the user's, and gtdtool holds no Gerrit credentials at all.

type gerritWatch struct {
	gerrit            string // [user@]host
	port              int
	key               string // a private key file for Gerrit, and then only that one
	server, tokenFile string
	dry               bool
	http              *http.Client
	// source is the name this Gerrit goes by in gtd: actions wait for
	// "<source>:<change>". With two Gerrits, each watcher has its own.
	source string
	// One flag in gtd for everything a Gerrit query finds: "n changes wait".
	pending, pendingKey, pendingText, pendingURL string
}

// sshCommand is the ssh that is run; a test puts a made-up one here.
var sshCommand = "ssh"

var (
	changeDigits = regexp.MustCompile(`^[0-9]{1,12}$`)
	sourceName   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	sshTarget    = regexp.MustCompile(`^([A-Za-z0-9._-]+@)?[A-Za-z0-9][A-Za-z0-9.-]*$`)
	// A Gerrit query as it is handed to the remote shell: search operators
	// and their values, nothing a shell would act on.
	plainQuery = regexp.MustCompile(`^[A-Za-z0-9 _:=+,.@/-]{1,400}$`)
)

const queryBatch = 40 // changes per "gerrit query"

type gerritChange struct {
	Number json.Number `json:"number"`
	Status string      `json:"status"`
	URL    string      `json:"url"`
	Type   string      `json:"type"` // "stats" on the last line, "error" on a refused query
	Msg    string      `json:"message"`
}

func (w *gerritWatch) run(stdout io.Writer) error {
	if !sshTarget.MatchString(w.gerrit) || w.port < 0 || w.port > 65535 {
		return fmt.Errorf("watch-gerrit: -gerrit %q -port %d: want the Gerrit SSH server as [user@]host, like robin@gerrit.example.org, and its port (29418; 0 leaves the port to ~/.ssh/config)", w.gerrit, w.port)
	}
	if w.source == "" {
		w.source = "gerrit"
	}
	if !sourceName.MatchString(w.source) {
		return fmt.Errorf("watch-gerrit: -source %q: a short name of lower-case letters, digits and -, like gerrit or gerrit-home", w.source)
	}
	if w.pendingKey == "" {
		w.pendingKey = w.source + ":review"
	}
	// change returns the change number a signal of this source names.
	change := func(key string) []string {
		if n, ok := strings.CutPrefix(key, w.source+":"); ok && changeDigits.MatchString(n) {
			return []string{key, n}
		}
		return nil
	}
	if w.key != "" {
		if _, err := os.Stat(w.key); err != nil {
			return fmt.Errorf("watch-gerrit: -key: %w", err)
		}
	}
	token := strings.TrimSpace(os.Getenv("GTD_TOKEN"))
	if w.tokenFile != "" {
		data, err := os.ReadFile(w.tokenFile)
		if err != nil {
			return fmt.Errorf("watch-gerrit: %w", err)
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" {
		return errors.New("watch-gerrit: no gtd token: give -token-file or set GTD_TOKEN (Settings › Tokens, \"Only report signals\")")
	}
	api := strings.TrimRight(w.server, "/") + "/gtd/api/v1/signals"

	var open struct {
		Signals []struct {
			Key     string `json:"key"`
			Waiting int    `json:"waiting"`
		} `json:"signals"`
	}
	if err := w.gtd("GET", api+"?source="+w.source, token, nil, &open); err != nil {
		return err
	}
	var numbers []string
	for _, s := range open.Signals {
		if m := change(s.Key); m != nil {
			numbers = append(numbers, m[1])
		}
	}
	changes := map[string]gerritChange{}
	for len(numbers) > 0 {
		n := min(len(numbers), queryBatch)
		if err := w.query(numbers[:n], changes); err != nil {
			return err
		}
		numbers = numbers[n:]
	}
	failed := 0
	for _, s := range open.Signals {
		m := change(s.Key)
		if m == nil {
			fmt.Fprintf(stdout, "%s: skipped, want %s:<change number>\n", s.Key, w.source)
			continue
		}
		c, ok := changes[m[1]]
		if !ok {
			fmt.Fprintf(stdout, "%s: gerrit does not know this change, or does not show it to this account\n", s.Key)
			failed++
			continue
		}
		said := map[string]string{"MERGED": "merged", "ABANDONED": "abandoned"}[c.Status]
		if said == "" {
			fmt.Fprintf(stdout, "%s: open (%s), %d waiting\n", s.Key, strings.ToLower(c.Status), s.Waiting)
			continue
		}
		if w.dry {
			fmt.Fprintf(stdout, "%s: %s, would report (%d waiting)\n", s.Key, said, s.Waiting)
			continue
		}
		report := map[string]string{"key": s.Key, "said": said}
		if u, err := url.Parse(c.URL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
			report["url"] = c.URL // where Gerrit says the change is to be read
		}
		var res struct {
			Moved int `json:"moved"`
		}
		if err := w.gtd("POST", api, token, report, &res); err != nil {
			fmt.Fprintf(stdout, "%s: %s, but reporting failed: %v\n", s.Key, said, err)
			failed++
			continue
		}
		fmt.Fprintf(stdout, "%s: %s, %d actions are next again\n", s.Key, said, res.Moved)
	}
	if w.pending != "" {
		if err := w.flag(api, token, stdout); err != nil {
			return err
		}
	}
	if failed > 0 {
		return fmt.Errorf("watch-gerrit: %d of %d changes could not be handled", failed, len(open.Signals))
	}
	return nil
}

// flag counts what the -pending query finds and sets one flag in gtd to
// that number: up while there is something, down at zero.
func (w *gerritWatch) flag(api, token string, stdout io.Writer) error {
	if !plainQuery.MatchString(w.pending) {
		return fmt.Errorf("watch-gerrit: -pending %q: a Gerrit search of letters, digits, spaces and _ : = + , . @ / -", w.pending)
	}
	found := map[string]gerritChange{}
	if err := w.ask("-- "+w.pending, found); err != nil {
		return err
	}
	if w.dry {
		fmt.Fprintf(stdout, "%s: %d pending, would set the flag\n", w.pendingKey, len(found))
		return nil
	}
	in := map[string]any{"key": w.pendingKey, "count": len(found), "text": w.pendingText, "url": w.pendingURL}
	if err := w.gtd("POST", api+"/flags", token, in, nil); err != nil {
		return fmt.Errorf("watch-gerrit: %s: %d pending, but setting the flag failed: %w", w.pendingKey, len(found), err)
	}
	fmt.Fprintf(stdout, "%s: %d pending\n", w.pendingKey, len(found))
	return nil
}

// query asks Gerrit for the given changes in one connection and adds what
// it answers to changes, by number. Gerrit answers one JSON object per
// line: a change each, then a line of statistics.
func (w *gerritWatch) query(numbers []string, changes map[string]gerritChange) error {
	terms := make([]string, len(numbers))
	for i, n := range numbers {
		terms[i] = "change:" + n
	}
	return w.ask(strings.Join(terms, " OR "), changes)
}

// ask runs one "gerrit query" and adds the changes it answers, by number.
func (w *gerritWatch) ask(query string, changes map[string]gerritChange) error {
	// BatchMode: never ask for a password or passphrase; a job from cron
	// has nobody to answer. The remote command is one argument for sshd's
	// shell; it holds digits and fixed words only.
	args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=20"}
	if w.port != 0 {
		// A port on the command line wins over ~/.ssh/config; 0 leaves it
		// to the Host entry there.
		args = append([]string{"-p", strconv.Itoa(w.port)}, args...)
	}
	if w.key != "" {
		// This key and no other: not the agent's, not the account's default ones.
		args = append(args, "-i", w.key, "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none")
	}
	cmd := exec.Command(sshCommand, append(args, w.gerrit, "gerrit query --format=JSON "+query)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		said := strings.TrimSpace(stderr.String())
		if len(said) > 300 {
			said = said[:300]
		}
		return fmt.Errorf("watch-gerrit: ssh -p %d %s gerrit query: %v: %s (does `ssh -p %d %s gerrit version` work for this account, without a prompt?)",
			w.port, w.gerrit, err, said, w.port, w.gerrit)
	}
	rows := 0
	for _, line := range bytes.Split(out, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var c gerritChange
		if err := json.Unmarshal(line, &c); err != nil {
			return fmt.Errorf("watch-gerrit: gerrit's answer is not JSON (%v): %.120s", err, line)
		}
		rows++
		switch {
		case c.Type == "error":
			return fmt.Errorf("watch-gerrit: gerrit refused the query: %s", c.Msg)
		case c.Type == "" && c.Number != "" && c.Status != "":
			changes[c.Number.String()] = c
		}
	}
	if rows == 0 {
		return errors.New("watch-gerrit: gerrit answered nothing (is -gerrit the Gerrit SSH server?)")
	}
	return nil
}

func (w *gerritWatch) gtd(method, at, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, at, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := w.http.Do(req)
	if err != nil {
		return fmt.Errorf("gtd: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("gtd answered %s: %s", res.Status, strings.TrimSpace(string(data)))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}
