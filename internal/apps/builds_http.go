package apps

import (
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"kami/internal/approvals"
)

func (s *Store) buildRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/apps/{id}/builds", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.Builds(r.Context(), r.PathValue("id"))
		respond(w, map[string]any{"builds": v}, e)
	})
	mux.HandleFunc("POST /v1/apps/{id}/undo", func(w http.ResponseWriter, r *http.Request) {
		build, e := readBuildID(w, r)
		if e != nil {
			respond(w, nil, e)
			return
		}
		v, e := s.Undo(r.Context(), r.PathValue("id"), build, approvals.Origin{})
		respond(w, v, e)
	})
	mux.HandleFunc("GET /v1/apps/{id}/builds/current", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.Build(r.Context(), r.PathValue("id"), "")
		respond(w, v, e)
	})
	mux.HandleFunc("GET /v1/apps/{id}/builds/{build}", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.Build(r.Context(), r.PathValue("id"), r.PathValue("build"))
		respond(w, v, e)
	})
	mux.HandleFunc("GET /v1/apps/{id}/builds/{build}/files/{path...}", s.serveBuildFile)
	// A page in its sandboxed frame has no session. The Controller checks the
	// key in the path, which also survives relative module, model and CSS loads.
	mux.HandleFunc("GET /v1/apps/{id}/app/{access}/builds/{build}/files/{path...}", s.serveBuildFile)
}

func readBuildID(w http.ResponseWriter, r *http.Request) (string, error) {
	var in struct {
		Build string `json:"build"`
	}
	if err := decode(w, r, &in); err != nil {
		return "", err
	}
	if in.Build == "" {
		return "", ErrInvalid
	}
	return in.Build, nil
}

// isolateDocument keeps author files that a browser can open as a page from
// running in the Controller's origin.
func isolateDocument(w http.ResponseWriter, kind string) {
	switch strings.TrimSpace(strings.SplitN(kind, ";", 2)[0]) {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml":
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
}

func (s *Store) serveBuildFile(w http.ResponseWriter, r *http.Request) {
	f, file, err := s.openBuildFile(r.Context(), r.PathValue("id"), r.PathValue("build"), r.PathValue("path"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	defer f.Close()
	sendBuildFile(w, r, f, file)
}

func sendBuildFile(w http.ResponseWriter, r *http.Request, f *os.File, file File) {
	kind := mime.TypeByExtension(path.Ext(file.Path))
	if kind == "" {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("ETag", `"`+file.SHA256+`"`)
	// Keep directly opened documents from gaining the Controller's origin.
	// A document policy on JS responses also becomes a Worker's execution policy
	// and blocks its imports/WASM. Non-document resources use the app's policy.
	isolateDocument(w, kind)
	http.ServeContent(w, r, file.Path, time.Time{}, f)
}
