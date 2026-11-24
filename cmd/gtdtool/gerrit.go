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
	"regexp"
	"strings"
)

// watch-gerrit: one pass over the Gerrit changes the user's actions wait
// for. It asks gtd for the open signals of source "gerrit" (their names,
// nothing else), asks Gerrit for the status of each change, and reports to
// gtd the ones that are over. What it sends to gtd is the change's number,
// "merged" or "abandoned", and the change's address: no subject, no text.

type gerritWatch struct {
	gerrit, authFile  string
	server, tokenFile string
	dry               bool
	http              *http.Client
}

var changeNumber = regexp.MustCompile(`^gerrit:([0-9]{1,12})$`)

func (w *gerritWatch) run(stdout io.Writer) error {
	g, err := url.Parse(strings.TrimRight(w.gerrit, "/"))
	if w.gerrit == "" || err != nil || g.Scheme != "https" && g.Scheme != "http" || g.Host == "" {
		return fmt.Errorf("watch-gerrit: -gerrit %q: want the address of the Gerrit server, like https://gerrit.example.org", w.gerrit)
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
	user, pass := "", ""
	if w.authFile != "" {
		data, err := os.ReadFile(w.authFile)
		if err != nil {
			return fmt.Errorf("watch-gerrit: %w", err)
		}
		var ok bool
		if user, pass, ok = strings.Cut(strings.TrimSpace(string(data)), ":"); !ok || user == "" || pass == "" {
			return fmt.Errorf("watch-gerrit: %s: want one line \"user:http-password\"", w.authFile)
		}
	}
	api := strings.TrimRight(w.server, "/") + "/gtd/api/v1/signals"

	var open struct {
		Signals []struct {
			Key     string `json:"key"`
			Waiting int    `json:"waiting"`
		} `json:"signals"`
	}
	if err := w.gtd("GET", api+"?source=gerrit", token, nil, &open); err != nil {
		return err
	}
	failed := 0
	for _, s := range open.Signals {
		m := changeNumber.FindStringSubmatch(s.Key)
		if m == nil {
			fmt.Fprintf(stdout, "%s: skipped, want gerrit:<change number>\n", s.Key)
			continue
		}
		status, err := w.status(g, m[1], user, pass)
		if err != nil {
			fmt.Fprintf(stdout, "%s: %v\n", s.Key, err)
			failed++
			continue
		}
		said := map[string]string{"MERGED": "merged", "ABANDONED": "abandoned"}[status]
		if said == "" {
			fmt.Fprintf(stdout, "%s: open (%s), %d waiting\n", s.Key, strings.ToLower(status), s.Waiting)
			continue
		}
		if w.dry {
			fmt.Fprintf(stdout, "%s: %s, would report (%d waiting)\n", s.Key, said, s.Waiting)
			continue
		}
		var res struct {
			Moved int `json:"moved"`
		}
		report := map[string]string{"key": s.Key, "said": said, "url": g.String() + "/c/" + m[1]}
		if err := w.gtd("POST", api, token, report, &res); err != nil {
			fmt.Fprintf(stdout, "%s: %s, but reporting failed: %v\n", s.Key, said, err)
			failed++
			continue
		}
		fmt.Fprintf(stdout, "%s: %s, %d actions are next again\n", s.Key, said, res.Moved)
	}
	if failed > 0 {
		return fmt.Errorf("watch-gerrit: %d of %d changes could not be handled", failed, len(open.Signals))
	}
	return nil
}

// status asks Gerrit for a change's status: NEW, MERGED or ABANDONED.
// With credentials it uses the authenticated prefix /a/.
func (w *gerritWatch) status(g *url.URL, number, user, pass string) (string, error) {
	at := g.String() + "/changes/" + number
	if user != "" {
		at = g.String() + "/a/changes/" + number
	}
	req, err := http.NewRequest("GET", at, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	res, err := w.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("gerrit: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch {
	case res.StatusCode == http.StatusNotFound:
		return "", errors.New("gerrit does not know this change, or does not show it to this account")
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return "", fmt.Errorf("gerrit refused (%s): check -gerrit-auth", res.Status)
	case res.StatusCode != http.StatusOK:
		return "", fmt.Errorf("gerrit answered %s", res.Status)
	}
	// Gerrit puts a line )]}' before its JSON, against cross-site inclusion.
	data = bytes.TrimPrefix(bytes.TrimSpace(data), []byte(")]}'"))
	var change struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data, &change); err != nil || change.Status == "" {
		return "", errors.New("gerrit's answer is not a change (is -gerrit the right address?)")
	}
	return change.Status, nil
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
	return json.Unmarshal(data, out)
}
