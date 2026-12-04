package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fiber/gtd/ai"
)

// TestTranscribe: a recording is turned into text on the user's press, by
// the speech model of the server if it has one; the words go into the text
// and name a capture that had no words.
func TestTranscribe(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	var asked int
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		f, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		b, _ := io.ReadAll(f)
		if string(b) != "opus bytes" {
			w.WriteHeader(400)
			return
		}
		io.WriteString(w, `{"text":"Call the harbour office about the berth.\nBefore Friday."}`)
	}))
	defer model.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("text", "")
	h := make(map[string][]string)
	h["Content-Disposition"] = []string{`form-data; name="file"; filename="voice-20261204-101500.webm"`}
	h["Content-Type"] = []string{"audio/webm"}
	part, _ := mw.CreatePart(h)
	part.Write([]byte("opus bytes"))
	mw.Close()
	res, err := robin.http.Post(s.url+"/api/v1/capture", mw.FormDataContentType(), &buf)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("capture: %v %v", err, res.Status)
	}
	var out struct{ ID string }
	json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+out.ID, nil, &iv)
	if !strings.HasPrefix(iv.Title, "Voice note ") || len(iv.Attachments) != 1 {
		t.Fatalf("the capture: %q, %d files", iv.Title, len(iv.Attachments))
	}
	sha := iv.Attachments[0].SHA256
	var me struct{ Speech struct{ On, Own bool } }
	robin.ok("GET", "/api/v1/me", nil, &me)
	if code, _ := robin.do("POST", "/api/v1/items/"+out.ID+"/transcribe", map[string]string{"sha256": sha}, nil); me.Speech.On || code != 400 {
		t.Errorf("without a speech model: offered %v, answered %d", me.Speech, code)
	}

	sp, err := ai.NewSpeech(ai.Options{BaseURL: model.URL + "/v1", Model: "whisper"}, true)
	if err != nil {
		t.Fatal(err)
	}
	s.srv.Speech = sp
	robin.ok("GET", "/api/v1/me", nil, &me)
	if !me.Speech.On {
		t.Error("/me does not offer it")
	}
	if code, _ := robin.do("POST", "/api/v1/items/"+out.ID+"/transcribe", map[string]string{"sha256": strings.Repeat("0", 64)}, nil); code != 404 {
		t.Errorf("a file that is not the item's: %d", code)
	}
	if code, _ := s.login("dana").do("POST", "/api/v1/items/"+out.ID+"/transcribe", map[string]string{"sha256": sha}, nil); code != 404 || asked != 0 {
		t.Errorf("someone else's capture: %d, asked %d", code, asked)
	}
	var got struct {
		Text   string
		Titled bool
	}
	robin.ok("POST", "/api/v1/items/"+out.ID+"/transcribe", map[string]string{"sha256": sha}, &got)
	robin.ok("GET", "/api/v1/items/"+out.ID, nil, &iv)
	if !got.Titled || iv.Title != "Call the harbour office about the berth." || iv.Body != got.Text || len(iv.Attachments) != 1 {
		t.Errorf("after: title %q body %q", iv.Title, iv.Body)
	}
	// Asked again, the words are added and the title, now the user's, stays.
	got.Titled = false
	robin.ok("POST", "/api/v1/items/"+out.ID+"/transcribe", map[string]string{"sha256": sha}, &got)
	robin.ok("GET", "/api/v1/items/"+out.ID, nil, &iv)
	if got.Titled || iv.Body != got.Text+"\n\n"+got.Text {
		t.Errorf("a second time: titled %v, body %q", got.Titled, iv.Body)
	}

	// A user's own service: their key, a fixed address, and never local, so
	// the space must allow a model that is not on our machines.
	defer func(old [2]string) { speechServices["openai"] = old }(speechServices["openai"])
	speechServices["openai"] = [2]string{model.URL + "/v1", "whisper-1"}
	for _, bad := range []map[string]string{{"provider": "elsewhere", "api_key": "k"}, {"provider": "openai"}} {
		if code, _ := robin.do("PUT", "/api/v1/me/speech", bad, nil); code != 400 {
			t.Errorf("%v was taken: %d", bad, code)
		}
	}
	code, body := robin.do("PUT", "/api/v1/me/speech", map[string]string{"provider": "OpenAI", "api_key": "robins-key"}, nil)
	if code != 200 || strings.Contains(body, "robins-key") || !strings.Contains(body, `"own":true`) || !strings.Contains(body, `"local":false`) {
		t.Fatalf("own setup: %d %s", code, body)
	}
	before := asked
	if code, body := robin.do("POST", "/api/v1/items/"+out.ID+"/transcribe", map[string]string{"sha256": sha}, nil); code != 403 || !strings.Contains(body, "ai.policy") || asked != before {
		t.Errorf("a space for local models only, and a service elsewhere: %d %s", code, body)
	}
	robin.ok("PUT", "/api/v1/spaces/robin/ai", map[string]string{"policy": "any"}, nil)
	robin.ok("POST", "/api/v1/items/"+out.ID+"/transcribe", map[string]string{"sha256": sha}, &got)
	if asked != before+1 {
		t.Errorf("the own service was not asked")
	}
	s.srv.Speech = nil
	robin.ok("GET", "/api/v1/me", nil, &me)
	if !me.Speech.On || !me.Speech.Own {
		t.Errorf("with an own service and none of the server: %+v", me.Speech)
	}
	robin.ok("DELETE", "/api/v1/me/speech", nil, nil)
	robin.ok("GET", "/api/v1/me", nil, &me)
	if me.Speech.On {
		t.Error("removed, and still offered")
	}
}
