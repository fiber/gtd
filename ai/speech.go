package ai

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Speech turns a recording into text. It speaks the transcription API that
// servers for speech models offer (as OpenAI defined it, and as vLLM,
// faster-whisper, whisper.cpp, LiteLLM and NVIDIA's speech services answer
// it): POST <url>/audio/transcriptions with the file and the model's name.
type Speech struct {
	l     *local // for the address, the model's name and the sign-in
	local bool
}

// NewSpeech takes the `speech:` section of config.yaml: BaseURL and Model,
// and a key or a sign-in as for a model server of one's own. isLocal is the
// operator's word that the server runs on their own machines.
func NewSpeech(o Options, isLocal bool) (*Speech, error) {
	if o.BaseURL == "" || o.Model == "" {
		return nil, errors.New("speech: needs url (the server's address up to /v1) and model")
	}
	if o.TokenURL != "" && (o.ClientID == "" || o.ClientSecret == "" || o.APIKey != "") {
		return nil, errors.New("speech: with token_url it needs client_id and client_secret, and no api_key")
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	if o.Insecure {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		client.Transport = tr
	}
	return &Speech{l: &local{o: o, http: client}, local: isLocal}, nil
}

func (s *Speech) Name() string { return "speech " + s.l.o.Model }

// Local reports whether recordings stay on the operator's own machines.
func (s *Speech) Local() bool { return s.local }

// Transcribe returns what is said in a recording. name is the file's name:
// the server tells the format by its ending. No language is named: the
// model hears which it is, also when two are mixed.
func (s *Speech) Transcribe(ctx context.Context, name string, audio []byte) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("model", s.l.o.Model)
	form.WriteField("response_format", "json")
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	part.Write(audio)
	form.Close()
	var out struct {
		Text string `json:"text"`
	}
	url := strings.TrimRight(s.l.o.BaseURL, "/") + "/audio/transcriptions"
	err = retry(ctx, func() (bool, time.Duration, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body.Bytes()))
		if err != nil {
			return false, 0, err
		}
		req.Header.Set("Content-Type", form.FormDataContentType())
		token, fresh, err := s.l.bearer(ctx)
		if err != nil {
			return errors.Is(err, ErrUnavailable), 0, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := s.l.http.Do(req)
		if err != nil {
			return true, 0, fmt.Errorf("%w: %s at %s: %v", ErrUnavailable, s.Name(), url, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		switch {
		case resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503:
			wait, _ := strconv.Atoi(resp.Header.Get("retry-after"))
			return true, time.Duration(wait) * time.Second, fmt.Errorf("%w: %s at %s answered %d: %s", ErrUnavailable, s.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode == http.StatusUnauthorized && !fresh:
			s.l.mu.Lock()
			s.l.token = ""
			s.l.mu.Unlock()
			return true, 0, fmt.Errorf("%w: %s at %s answered %d: %s", ErrKey, s.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return false, 0, fmt.Errorf("%w: %s at %s answered %d: %s", ErrKey, s.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode == http.StatusNotFound:
			return false, 0, fmt.Errorf("%w: %s at %s answered %d: %s", ErrModel, s.Name(), url, resp.StatusCode, apiMessage(raw))
		case resp.StatusCode != http.StatusOK:
			return false, 0, fmt.Errorf("ai: %s at %s answered %d: %s", s.Name(), url, resp.StatusCode, apiMessage(raw))
		}
		return false, 0, json.Unmarshal(raw, &out)
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Text), nil
}
