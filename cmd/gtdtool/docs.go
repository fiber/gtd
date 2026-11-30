package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
	"github.com/fiber/gtd/importer"
)

// gtdtool docs sync: a directory of Markdown files becomes notes that follow
// their files (importer.SyncDocs), from any machine that has the files and a
// token of scope "docs". It is `gtd docs sync` without the server's program.

// docsServer reaches gtd with a token: importer.DocsAPI over HTTP.
type docsServer struct {
	base, token string
	http        *http.Client
}

func (d docsServer) send(method, path, contentType string, body io.Reader) ([]byte, error) {
	req, err := http.NewRequest(method, d.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+d.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := d.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gtd: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gtd answered %s: %s", res.Status, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func (d docsServer) Do(method, path string, in, out any) error {
	var body io.Reader
	contentType := ""
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(data), "application/json"
	}
	data, err := d.send(method, path, contentType, body)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (d docsServer) Upload(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filepath.Base(file))
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, f); err != nil {
		return err
	}
	mw.Close()
	_, err = d.send("POST", "/api/v1/attachments", mw.FormDataContentType(), &buf)
	return err
}

func docs(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "sync" {
		return errors.New("docs: want `gtdtool docs sync -source name <directory>` (sources are listed and removed in gtd, Settings › Document sources)")
	}
	var in core.DocSync
	source, server, tokenFile, dry := "", "", "", false
	fs := flag.NewFlagSet("docs sync", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&source, "source", "", "")
	fs.StringVar(&in.Project, "project", "", "")
	fs.StringVar(&in.Area, "area", "", "")
	fs.StringVar(&in.Restrict, "restrict", "", "")
	fs.StringVar(&server, "server", "http://127.0.0.1:8640", "")
	fs.StringVar(&tokenFile, "token-file", "", "")
	fs.BoolVar(&dry, "dry-run", false, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
		return fmt.Errorf("docs sync: want -source name [-area id | -project id] [-restrict tier] [-server url] [-token-file file] [-dry-run] <directory> (%v)", err)
	}
	// "cloud" is no mark at all, said on purpose: it takes off what an
	// earlier sync (or anyone) put on the source's notes.
	if in.Restrict == "cloud" {
		in.Restrict, in.Open = "", true
	}
	token := strings.TrimSpace(os.Getenv("GTD_TOKEN"))
	if tokenFile != "" {
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			return fmt.Errorf("docs sync: %w", err)
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" {
		return errors.New("docs sync: no gtd token: give -token-file or set GTD_TOKEN (Settings › Tokens, the type for documents)")
	}
	api := docsServer{base: strings.TrimRight(server, "/") + "/gtd", token: token, http: &http.Client{Timeout: 5 * time.Minute}}
	return importer.SyncDocs(api, source, fs.Arg(0), in, dry, stdout, stderr)
}
