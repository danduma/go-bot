package apps

import (
	"encoding/json"
	"errors"
	"net/http"
)

// Handler must sit behind the Host's authentication and app identity binding,
// just like records. It intentionally exposes no approval-answering endpoint.
func (s *FetchService) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/apps/{id}/fetch", func(w http.ResponseWriter, r *http.Request) {
		var in FetchRequest
		if err := decode(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		result, err := s.Fetch(r.Context(), r.PathValue("id"), in)
		if errors.Is(err, ErrFetchAddress) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(map[string]string{"error": ErrFetchAddress.Error()})
			return
		}
		if err == nil && result.Pending {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(result)
			return
		}
		respond(w, result, err)
	})
	return mux
}
