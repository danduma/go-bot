package apps

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func respond(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		status := 503
		switch {
		case errors.Is(err, ErrNotFound):
			status = 404
		case errors.Is(err, ErrConflict), errors.Is(err, ErrDataConflict):
			status = 409
		case errors.Is(err, ErrInvalid):
			status = 400
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": http.StatusText(status)})
		return
	}
	json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}
func (s *Store) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/apps", func(w http.ResponseWriter, r *http.Request) { v, e := s.List(r.Context()); respond(w, v, e) })
	mux.HandleFunc("POST /v1/apps", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title string `json:"title"`
			Type  string `json:"type"`
		}
		if e := decode(w, r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		v, e := s.Create(r.Context(), in.Title, in.Type)
		respond(w, v, e)
	})
	mux.HandleFunc("GET /v1/apps/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.Get(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
	mux.HandleFunc("DELETE /v1/apps/{id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]bool{"deleted": true}, s.Delete(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("PUT /v1/apps/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in App
		if e := decode(w, r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		in.ID = r.PathValue("id")
		v, e := s.Update(r.Context(), in)
		respond(w, v, e)
	})
	mux.HandleFunc("GET /v1/apps/{id}/data", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.ReadData(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
	mux.HandleFunc("PUT /v1/apps/{id}/data", func(w http.ResponseWriter, r *http.Request) {
		var in Data
		if e := decode(w, r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		v, e := s.WriteDataAtRevision(r.Context(), r.PathValue("id"), in)
		respond(w, v, e)
	})
	mux.HandleFunc("GET /v1/apps/{id}/view", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.View(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
	s.buildRoutes(mux)
	s.mediaRoutes(mux)
	s.applicationRoutes(mux)
	return mux
}
