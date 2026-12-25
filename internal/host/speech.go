package host

import (
	"kami/internal/speech"
	"kami/internal/speech/local"
	"kami/internal/speech/outside"
	"log/slog"
	"net/http"
	"path/filepath"
)

func speechHandler(root string) (http.Handler, error) {
	s, err := speech.Open(filepath.Join(root, "speech.json"), func(c speech.Settings) speech.Provider {
		switch c.Source {
		case "outside":
			return outside.OpenAI{Key: c.APIKey}
		case "local":
			return local.Whisper{URL: c.LocalURL}
		default:
			return nil
		}
	})
	if err != nil {
		slog.Warn("speech settings unavailable", "error", err)
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "speech_unavailable", http.StatusServiceUnavailable)
		}), nil
	}
	return s.Handler(), nil
}
