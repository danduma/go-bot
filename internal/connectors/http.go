package connectors

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"kami/thirdparty/accounts"
)

const Path = "/v1/connectors"

type serviceView struct {
	accounts.Service
	Methods []string `json:"methods"`
	// Permissions are the parts that the owner can allow by themselves.
	Permissions []Permission `json:"permissions,omitempty"`
}

func services() []serviceView {
	out := []serviceView{}
	for _, s := range accounts.Catalog {
		view := serviceView{Service: s, Methods: []string{Token}}
		for _, part := range s.Parts() {
			view.Permissions = append(view.Permissions, Permission{ID: part.ID, Name: s.PartName(part.ID)})
		}
		if s.OAuth != nil {
			view.Methods = []string{App}
		}
		if s.MCP != "" {
			view.Methods = append([]string{SignIn}, view.Methods...)
		}
		out = append(out, view)
	}
	return out
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path+"/chat/{session}/{call}", func(w http.ResponseWriter, r *http.Request) {
		flow, err := s.ReadChat(r.Context(), r.PathValue("session"), r.PathValue("call"))
		respond(w, 200, flow, err)
	})
	mux.HandleFunc("POST "+Path+"/chat/{session}/{call}/check", func(w http.ResponseWriter, r *http.Request) {
		var in ChatCheck
		if decode(w, r, &in) {
			flow, err := s.CheckChat(r.Context(), r.PathValue("session"), r.PathValue("call"), in)
			respond(w, 200, flow, err)
		}
	})
	mux.HandleFunc("POST "+Path+"/chat/{session}/{call}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Permissions []string `json:"permissions"`
		}
		if decode(w, r, &in) {
			flow, err := s.StartChat(r.Context(), r.PathValue("session"), r.PathValue("call"), in.Permissions...)
			respond(w, 200, flow, err)
		}
	})
	mux.HandleFunc("GET "+Path, func(w http.ResponseWriter, _ *http.Request) {
		list, err := s.List()
		respond(w, 200, map[string]any{"services": services(), "redirect": accounts.Redirect, "connections": list}, err)
	})
	mux.HandleFunc("POST "+Path, func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if decode(w, r, &in) {
			c, err := s.Add(r.Context(), in)
			respond(w, 201, c, err)
		}
	})
	mux.HandleFunc("PATCH "+Path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if decode(w, r, &in) {
			c, err := s.Update(r.Context(), r.PathValue("id"), in)
			respond(w, 200, c, err)
		}
	})
	mux.HandleFunc("DELETE "+Path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 204, nil, s.Remove(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST "+Path+"/{id}/sync", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 202, map[string]bool{"started": true}, s.Sync(r.PathValue("id")))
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
		status, value = 500, map[string]string{"error": "connections_unavailable"}
		switch {
		case errors.Is(err, ErrNotFound):
			status, value = 404, map[string]string{"error": ErrNotFound.Error()}
		case errors.Is(err, ErrInvalid):
			status, value = 400, map[string]string{"error": ErrInvalid.Error(), "message": err.Error()}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	if status == 204 {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
