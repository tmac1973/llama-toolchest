package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// noteSpeechLoaded reads, in the background, the predefined voices of a
// speech model the router has loaded, unless they were already read on
// the active build. The Configure form offers them for Default voice.
func (s *Server) noteSpeechLoaded(m *models.Model) {
	b := s.resolveActiveBuild()
	if b == nil || m.TTSVoicesBuild == b.ID {
		return
	}
	if !s.voices.start(m.ID) {
		return
	}
	go func() {
		defer s.voices.done(m.ID)
		ctx, cancel := context.WithTimeout(context.Background(), reasoningLevelsTimeout)
		defer cancel()
		voices, err := s.readTTSVoices(ctx, s.registry.RouterName(m.ID))
		if err != nil {
			slog.Log(ctx, s.voices.failLevel(m.ID), "failed to read the speech voices", "model", m.PublicName(), "error", err)
			return // read again on the next load
		}
		if err := s.registry.SetTTSVoices(m.ID, voices, b.ID); err != nil {
			slog.Warn("failed to save the speech voices", "model", m.PublicName(), "error", err)
			return
		}
		if len(voices) > 0 {
			slog.Info("read the speech voices", "model", m.PublicName(), "voices", len(voices), "build", b.ID)
		}
	}()
}

// readTTSVoices asks llama-server for the predefined voices of a loaded
// speech model: "voices" in its /props, which llama.cpp lists for models
// that ship voices (ZONOS3, Pocket TTS, ...). autoload=false, so a model
// unloaded in the meantime is not loaded again. No list means the model
// has no predefined voices, or the build does not list them; an error
// means no answer, to be tried again.
func (s *Server) readTTSVoices(ctx context.Context, routerName string) ([]string, error) {
	u := s.routerBaseURL() + "/props?model=" + url.QueryEscape(routerName) + "&autoload=false"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("/props answered %s", resp.Status)
	}
	var props struct {
		Voices []string `json:"voices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&props); err != nil {
		return nil, err
	}
	return props.Voices, nil
}
