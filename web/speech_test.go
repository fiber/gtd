package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"github.com/fiber/gtd/store"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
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

// TestPortable: what the copy button takes is Markdown that means
// something elsewhere: tokens become what the page shows for them.
func TestPortable(t *testing.T) {
	tk := tokens{
		link: func(id string) (string, string, bool) { return "Refit the galley", "active", id == "p1" },
		att: func(sha string) (string, string, bool) {
			return "plan.pdf", "application/pdf", sha == strings.Repeat("a", 64)
		},
		user:        func(id string) (string, bool) { return "Dana", id == "dana" },
		unavailable: "unavailable item",
	}
	sha := strings.Repeat("a", 64)
	body := "See [[p1]] and [[p1|the refit]], ask @[user:dana] and @[user:nobody].\n\n- [[att:" + sha + "]] ![[att:" + sha + "]]\n- [[gone]]"
	want := "See Refit the galley and the refit, ask @Dana and @[user:nobody].\n\n- plan.pdf plan.pdf\n- unavailable item"
	if got := portable(body, tk); got != want {
		t.Errorf("portable:\n%s\nwant\n%s", got, want)
	}
	for _, c := range []struct {
		it   core.Item
		want string
	}{
		{core.Item{Kind: core.KindNote, Title: "Berth", Body: "Number 12.\n"}, "# Berth\n\nNumber 12.\n"},
		{core.Item{Kind: core.KindAction, Title: "Call the harbour office"}, "Call the harbour office\n"},
		{core.Item{Kind: core.KindCapture, Title: "call harbour", Original: "call harbour\nabout the berth\n"}, "call harbour\nabout the berth\n"},
		{core.Item{Kind: core.KindCapture, Title: "Voice note", Body: "Words."}, "# Voice note\n\nWords.\n"},
	} {
		if got := portableItem(&c.it, tk); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.it.Kind, c.it.Title, got, c.want)
		}
	}
}

// TestAttachmentForAgents: an assistant is told what is attached to an item
// and can look at it: a picture as a picture, a text file as text; not
// where the item's content is kept from it.
func TestAttachmentForAgents(t *testing.T) {
	s := newSite(t)
	robin := s.login("robin")
	local, cloud := s.mcp("robin", store.ScopeMCP), s.cloudMCP("robin")
	upload := func(name, mime, content string) string {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		mw.WriteField("text", "")
		h := make(map[string][]string)
		h["Content-Disposition"] = []string{`form-data; name="file"; filename="` + name + `"`}
		h["Content-Type"] = []string{mime}
		part, _ := mw.CreatePart(h)
		part.Write([]byte(content))
		mw.Close()
		res, err := robin.http.Post(s.url+"/api/v1/capture", mw.FormDataContentType(), &buf)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("capture: %v %v", err, res.Status)
		}
		var out struct{ ID string }
		json.NewDecoder(res.Body).Decode(&out)
		res.Body.Close()
		return out.ID
	}
	photo, notes, other := upload("screen.png", "image/png", "\x89PNG picture bytes"), upload("log.txt", "text/plain", "line one\nline two"), upload("data.bin", "application/octet-stream", "\x00\x01")
	item, _ := json.Marshal(local.ok("get_item", map[string]any{"id": photo}))
	if !strings.Contains(string(item), `"attachments":[{"bytes":18,"name":"screen.png","type":"image/png"}]`) {
		t.Errorf("get_item does not list the attachment: %s", item)
	}
	_, res := local.post("tools/call", map[string]any{"name": "get_attachment", "arguments": map[string]any{"id": photo}})
	content, _ := res["result"].(map[string]any)["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("the picture: %+v", res)
	}
	img := content[1].(map[string]any)
	raw, _ := base64.StdEncoding.DecodeString(img["data"].(string))
	if img["type"] != "image" || img["mimeType"] != "image/png" || string(raw) != "\x89PNG picture bytes" || !strings.Contains(content[0].(map[string]any)["text"].(string), "screen.png") {
		t.Errorf("the picture's blocks: %+v", content)
	}
	if _, text, failed, _ := local.call("get_attachment", map[string]any{"id": notes, "name": "log.txt"}); failed || !strings.Contains(text, "line one\nline two") {
		t.Errorf("a text file: %q", text)
	}
	if _, text, failed, _ := local.call("get_attachment", map[string]any{"id": other}); !failed || !strings.Contains(text, "cannot be shown") {
		t.Errorf("a file that is neither: %q", text)
	}
	if _, _, _, code := local.call("get_attachment", map[string]any{"id": photo, "name": "nope.png"}); code != -32602 {
		t.Errorf("a name the item does not have: %v", code)
	}
	// A cloud assistant gets nothing of a space that is for local models only.
	item, _ = json.Marshal(cloud.ok("get_item", map[string]any{"id": photo}))
	_, text, failed, _ := cloud.call("get_attachment", map[string]any{"id": photo})
	if strings.Contains(string(item), "screen.png") || !failed || strings.Contains(text, "PNG") {
		t.Errorf("a cloud assistant: %s / %q", item, text)
	}
}
