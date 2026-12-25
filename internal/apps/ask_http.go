package apps

import (
	"encoding/json"
	"errors"
	"net/http"
)

// Handler must sit behind the Host's authentication, like the other routes of Apps.
// The page bridge offers only the question; the use is for the owner's own clients.
func (s *AskService) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/apps/{id}/ask", func(w http.ResponseWriter, r *http.Request) {
		var in AskRequest
		if err := decode(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		result, err := s.Ask(r.Context(), r.PathValue("id"), in)
		if errors.Is(err, ErrAskRefused) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		respond(w, result, err)
	})
	mux.HandleFunc("GET /v1/apps/{id}/ask-usage", func(w http.ResponseWriter, r *http.Request) {
		report, err := s.store.AskUsage(r.Context(), r.PathValue("id"))
		respond(w, report, err)
	})
	return mux
}
