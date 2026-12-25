package approvals

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const Path = "/v1/approvals"

// maxAnswer bounds an approval answer.
const maxAnswer = 16 << 20

// Handler serves POST /v1/approvals/{id}, which answers one request.
// Mount it only behind the owner's own sign-in.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Allow *bool  `json:"allow"`
			Hash  string `json:"hash"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAnswer))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || in.Allow == nil || in.Hash == "" {
			respond(w, 400, map[string]any{"error": ErrInvalid.Error()})
			return
		}
		request, err := s.Answer(r.PathValue("id"), in.Hash, *in.Allow)
		switch {
		case err == nil:
			respond(w, 200, request)
		case errors.Is(err, ErrInvalid):
			respond(w, 400, map[string]any{"error": ErrInvalid.Error()})
		case errors.Is(err, ErrNotFound):
			respond(w, 404, map[string]any{"error": ErrNotFound.Error()})
		case errors.Is(err, ErrAnswered), errors.Is(err, ErrChanged):
			// The client replaces its card with the request as it is now.
			respond(w, 409, map[string]any{"error": err.Error(), "request": request})
		default:
			s.options.Log.Error("answer a request", "error", err)
			respond(w, 503, map[string]any{"error": "storage_unavailable"})
		}
	})
	return mux
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
