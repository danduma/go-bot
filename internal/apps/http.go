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
		case errors.Is(err, ErrConflict), errors.Is(err, ErrRecordChangeConflict), errors.Is(err, ErrNothingToUndo), errors.Is(err, ErrBuildChanged):
			status = 409
		case errors.Is(err, ErrRecordApprovalRefused):
			status = 403
		case errors.Is(err, ErrRecordApprovalFailed), errors.Is(err, ErrRecordApprovalUnclear):
			status = 409
		case errors.Is(err, ErrRecordTooLarge):
			status = 413
		case errors.Is(err, ErrRecordStorageFull):
			status = 507
		case errors.Is(err, ErrInvalid):
			status = 400
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(v)
}

// respondRequest tells a change that was made from one that waits for the owner.
func respondRequest(w http.ResponseWriter, v AppRequest, err error) {
	if err != nil || !v.Pending {
		respond(w, v, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	return decodeLimit(w, r, v, 3<<20)
}
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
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
			Topic string `json:"topic"`
		}
		if e := decode(w, r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		v, e := s.CreateIn(r.Context(), in.Title, in.Type, in.Topic)
		respond(w, v, e)
	})
	mux.HandleFunc("GET /v1/apps/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.Get(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
	mux.HandleFunc("DELETE /v1/apps/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.RequestDelete(r.Context(), r.PathValue("id"), s.pageOrigin(), true)
		respondRequest(w, v, e)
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
	s.recordRoutes(mux)
	s.networkRoutes(mux)
	s.grantRoutes(mux)
	mux.HandleFunc("GET /v1/apps/{id}/view", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.View(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
	s.placeRoutes(mux)
	s.errorRoutes(mux)
	s.buildRoutes(mux)
	s.mediaRoutes(mux)
	s.applicationRoutes(mux)
	return mux
}
