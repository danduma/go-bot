package speech

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const Path = "/v1/speech"

func (s *Service) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case r.URL.Path == Path+"/settings" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(s.Settings())
		case r.URL.Path == Path+"/settings" && r.Method == http.MethodPut:
			var c Settings
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&c); err != nil {
				http.Error(w, "invalid_speech_settings", 400)
				return
			}
			if err := s.Save(c); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(s.Settings())
		case r.URL.Path == Path+"/transcribe" && r.Method == http.MethodPost:
			if s.Settings().Source == "device" {
				http.Error(w, ErrDevice.Error(), 409)
				return
			}
			// Each bounded recording chunk is independent; an interrupted request leaves no server session.
			wav, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if err != nil {
				http.Error(w, "speech_chunk_too_large", 413)
				return
			}
			if len(wav) < 44 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
				http.Error(w, "invalid_wav", 400)
				return
			}
			a := Audio{WAV: wav, Language: r.URL.Query().Get("language"), Hints: strings.Split(r.URL.Query().Get("hints"), "\n")}
			w.Header().Set("Content-Type", "application/x-ndjson")
			enc := json.NewEncoder(w)
			emit := func(u Update) error {
				if err := enc.Encode(u); err != nil {
					return err
				}
				return http.NewResponseController(w).Flush()
			}
			if err = s.Transcribe(r.Context(), a, emit); err != nil && !errors.Is(err, r.Context().Err()) {
				// Provider errors can contain credentials or echoed prompts. Send a stable client message.
				_ = emit(Update{Error: "speech_unavailable"})
			}
		default:
			http.NotFound(w, r)
		}
	})
}
