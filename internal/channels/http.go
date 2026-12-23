package channels

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
)

const Path = "/v1/channels"

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path, func(w http.ResponseWriter, _ *http.Request) {
		view, err := s.Overview()
		respond(w, 200, map[string]any{"services": Services(), "connections": view.Connections, "channels": view.Channels}, err)
	})
	mux.HandleFunc("POST "+Path+"/connections", func(w http.ResponseWriter, r *http.Request) {
		var in ConnectionInput
		if !decode(w, r, &in) {
			return
		}
		c, err := s.AddConnection(r.Context(), in)
		respond(w, 201, c, err)
	})
	mux.HandleFunc("PATCH "+Path+"/connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in ConnectionInput
		if !decode(w, r, &in) {
			return
		}
		c, err := s.UpdateConnection(r.Context(), r.PathValue("id"), in)
		respond(w, 200, c, err)
	})
	mux.HandleFunc("DELETE "+Path+"/connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 204, nil, s.RemoveConnection(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("PATCH "+Path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in ChannelInput
		if !decode(w, r, &in) {
			return
		}
		c, err := s.UpdateChannel(r.PathValue("id"), in)
		respond(w, 200, c, err)
	})
	mux.HandleFunc("DELETE "+Path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 204, nil, s.RemoveChannel(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("GET "+Path+"/{id}/messages", func(w http.ResponseWriter, r *http.Request) {
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		rows, err := s.Messages(r.PathValue("id"), before, 50)
		respond(w, 200, map[string]any{"messages": rows}, err)
	})
	return mux
}

func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		respond(w, 0, nil, ErrInvalid)
		return false
	}
	return true
}

func respond(w http.ResponseWriter, status int, value any, err error) {
	if err != nil {
		status, value = 500, map[string]string{"error": "channel_storage_unavailable"}
		switch {
		case errors.Is(err, ErrNotFound):
			status, value = 404, map[string]string{"error": ErrNotFound.Error()}
		case errors.Is(err, ErrInvalid):
			status, value = 400, map[string]string{"error": ErrInvalid.Error(), "message": err.Error()}
		}
	}
	if status == 204 {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
