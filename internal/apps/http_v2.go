package apps

import (
	"net/http"
)

func (s *Store) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/apps/{id}/state", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.State(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
}
