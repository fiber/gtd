package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fiber/gtd/ai"
	"github.com/fiber/gtd/core"
)

// userSpeech is a user's own speech model (user state "speech"): their
// account at one of the services below, their key, their bill. A secret
// like a token: never sent back to the client, and not exported. It is
// never local: what is marked "Local AI only" does not go there.
type userSpeech struct {
	Provider string `json:"provider"`
	APIKey   string `json:"api_key"`
	Model    string `json:"model,omitempty"`
}

const userSpeechKey = "speech"

// speechServices are the services a user can name, each with its address
// and the model that is used when the user names none. The addresses are
// fixed, so that a user's setup cannot point the server at another host.
var speechServices = map[string][2]string{
	"openai": {"https://api.openai.com/v1", "whisper-1"},
	"groq":   {"https://api.groq.com/openai/v1", "whisper-large-v3"},
}

// speechOf returns the speech model a user's Transcribe button uses: their
// own if they have set one up (own is true), otherwise the server's, which
// may be nil.
func (s *Server) speechOf(user string) (sp *ai.Speech, own bool, err error) {
	var cfg userSpeech
	if !s.st.GetUserState(user, userSpeechKey, &cfg) {
		return s.Speech, false, nil
	}
	svc, ok := speechServices[cfg.Provider]
	if !ok {
		return nil, true, fmt.Errorf("user %s: own speech setup: unknown service %q", user, cfg.Provider)
	}
	model := cfg.Model
	if model == "" {
		model = svc[1]
	}
	sp, err = ai.NewSpeech(ai.Options{BaseURL: svc[0], Model: model, APIKey: cfg.APIKey}, false)
	if err != nil {
		return nil, true, fmt.Errorf("user %s: own speech setup: %w", user, err)
	}
	return sp, true, nil
}

// speechInfo is what /me says about it: whether recordings can be
// transcribed, and by what. Never the key.
func (s *Server) speechInfo(user string) map[string]any {
	sp, own, err := s.speechOf(user)
	out := map[string]any{"on": sp != nil && err == nil, "own": own}
	if own {
		var cfg userSpeech
		s.st.GetUserState(user, userSpeechKey, &cfg)
		out["provider"], out["model"] = cfg.Provider, cfg.Model
	}
	if sp != nil && err == nil {
		out["name"], out["local"] = sp.Name(), sp.Local()
	}
	return out
}

// setUserSpeech stores or removes the user's own speech model.
//
//	PUT /me/speech {provider, api_key, model}   api_key may be empty to keep the stored one
//	DELETE /me/speech
func (s *Server) setUserSpeech(w http.ResponseWriter, r *http.Request, a actor) error {
	if r.Method == "DELETE" {
		if err := s.st.DeleteUserState(a.user, userSpeechKey); err != nil {
			return err
		}
		return reply(w, s.speechInfo(a.user))
	}
	var in, old userSpeech
	if err := body(r, &in); err != nil {
		return err
	}
	in.Provider, in.APIKey, in.Model = strings.ToLower(strings.TrimSpace(in.Provider)), strings.TrimSpace(in.APIKey), strings.TrimSpace(in.Model)
	if in.APIKey == "" && s.st.GetUserState(a.user, userSpeechKey, &old) && old.Provider == in.Provider {
		in.APIKey = old.APIKey
	}
	if _, ok := speechServices[in.Provider]; !ok {
		return &keyError{http.StatusBadRequest, "speech.own.provider", "provider"}
	}
	if in.APIKey == "" || len(in.APIKey) > 500 || len(in.Model) > 100 {
		return &keyError{http.StatusBadRequest, "ai.own.key", "api_key"}
	}
	if err := s.st.PutUserState(a.user, userSpeechKey, in); err != nil {
		return err
	}
	return reply(w, s.speechInfo(a.user))
}

// maxSpeech is the largest recording that is sent to the speech model: what
// such servers commonly take.
const maxSpeech = 25 << 20

// transcribe turns one recording attached to an item into text, on the
// user's press (POST /items/{id}/transcribe {sha256}), by the user's own
// speech model or else the server's. The text is added to
// the item's text by the user's own op; a capture that is still called
// "Voice note …" takes its first line as the title. The recording stays.
// It goes to the speech model only where the item's text might go to a
// model of that kind.
func (s *Server) transcribe(w http.ResponseWriter, r *http.Request, a actor) error {
	speech, _, err := s.speechOf(a.user)
	if err != nil {
		return err
	}
	if speech == nil {
		return &keyError{http.StatusBadRequest, "ai.off", ""}
	}
	var in struct {
		SHA256 string `json:"sha256"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return fmt.Errorf("%w: body: %v", core.ErrInvalid, err)
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	var att *core.Attachment
	for i := range it.Attachments {
		if it.Attachments[i].SHA256 == in.SHA256 && strings.HasPrefix(it.Attachments[i].MIME, "audio/") {
			att = &it.Attachments[i]
		}
	}
	if att == nil {
		return fmt.Errorf("%w: item %s has no recording %s", core.ErrNotFound, it.ID, in.SHA256)
	}
	if att.Size > maxSpeech {
		return fmt.Errorf("%w: recording %s is %d bytes: at most %d are transcribed", core.ErrInvalid, att.SHA256, att.Size, maxSpeech)
	}
	if s.veiled(r, v, it) {
		return errNoteLocked
	}
	st, err := v.State(it.Space)
	if err != nil {
		return err
	}
	if !st.Space.AIAllows(speech.Local()) {
		return &keyError{http.StatusForbidden, "ai.policy", ""}
	}
	if err := gate(st, it, core.ExitAI(speech.Local())); err != nil {
		return err
	}
	audio, err := os.ReadFile(s.st.BlobPath(att.SHA256))
	if err != nil {
		return fmt.Errorf("attachment %s: %w", att.SHA256, err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	text, err := speech.Transcribe(ctx, att.Name, audio)
	if err != nil {
		return s.aiFailed(a.user, err)
	}
	if text == "" {
		return reply(w, map[string]any{"text": ""})
	}
	next := strings.TrimRight(it.Body, "\n")
	if next != "" {
		next += "\n\n"
	}
	next += text
	changes := []core.FieldChange{{Field: "body", Old: jsonOf(it.Body), New: jsonOf(next)}}
	// Named by gtd for want of words: now there are words.
	titled := false
	for lang := range s.app.catalogs {
		if it.Kind == core.KindCapture && strings.HasPrefix(it.Title, s.t(lang, "capture.voice")+" ") {
			titled = true
		}
	}
	if titled {
		changes = append(changes, core.FieldChange{Field: "title", Old: jsonOf(it.Title), New: jsonOf(oneLineOf(text, 120))})
	}
	if _, err := v.Apply(it.Space, core.Op{Via: "web", Type: core.OpPatch, Item: it.ID, BaseRev: it.Rev, Changes: changes}); err != nil {
		return err
	}
	return reply(w, map[string]any{"text": text, "titled": titled})
}
