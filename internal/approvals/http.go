package approvals

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"kami/internal/cards"
)

const Path = "/v1/approvals"

// maxAnswer leaves room for the text of a long mail. Files are not sent back.
const maxAnswer = 16 << 20

// Handler serves POST /v1/approvals/{id}, which answers one request. With a draft it
// allows the request with that text. Mount it only behind the owner's own sign-in.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Allow *bool            `json:"allow"`
			Hash  string           `json:"hash"`
			Draft *cards.DraftText `json:"draft"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAnswer))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || in.Allow == nil || in.Hash == "" || in.Draft != nil && !*in.Allow {
			respond(w, 400, map[string]any{"error": ErrInvalid.Error()})
			return
		}
		var request Request
		var err error
		if in.Draft != nil {
			request, err = s.AnswerEdited(r.PathValue("id"), in.Hash, *in.Draft)
		} else {
			request, err = s.Answer(r.PathValue("id"), in.Hash, *in.Allow)
		}
		switch {
		case err == nil:
			respond(w, 200, request)
		case errors.Is(err, cards.ErrAddress):
			respond(w, 400, map[string]any{"error": cards.ErrAddress.Error()})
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
