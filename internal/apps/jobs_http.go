package apps

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"kami/internal/kamitools"
)

func (s *JobService) session(secret string) (JobProcess, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	process, ok := s.sessions[secret]
	return process, ok
}

// SocketHandler serves the running jobs, on a socket that only they can reach. The
// secret of a run says which App it belongs to; a script cannot name another one.
//
//	/app/records…, /app/fetch, /app/ask, /app/tile   as below /v1/apps/{id} for a page
//	/tools, /tools/call                   Kami's tools, also for `kami tools call`
func (s *JobService) SocketHandler() http.Handler {
	own := http.NewServeMux()
	own.Handle("POST /v1/apps/{id}/fetch", s.options.Fetch.Handler())
	own.Handle("POST /v1/apps/{id}/ask", s.options.Ask.Handler())
	own.Handle("/", s.store.Handler())
	tools := kamitools.NewHandler(func(ctx context.Context, secret string) (kamitools.Session, error) {
		process, ok := s.session(secret)
		if !ok {
			return kamitools.Session{}, errors.New("this job is not running")
		}
		available, err := s.options.Tools(ctx, process)
		return kamitools.Session{Tools: available, Whole: true}, err
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, app := strings.CutPrefix(r.URL.EscapedPath(), "/app/")
		if !app {
			tools.ServeHTTP(w, r)
			return
		}
		process, ok := s.session(r.Header.Get(kamitools.SessionHeader))
		if !ok {
			http.Error(w, "this job is not running", http.StatusUnauthorized)
			return
		}
		switch first, _, _ := strings.Cut(path, "/"); first {
		case "records", "fetch", "ask", "tile":
		default:
			http.NotFound(w, r)
			return
		}
		path = "/v1/apps/" + process.App + "/" + path
		plain, err := url.PathUnescape(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		inner := r.Clone(r.Context())
		inner.URL.Path, inner.URL.RawPath = plain, path
		own.ServeHTTP(w, inner)
	})
}

// Handler is for the owner's own clients and must sit behind the Host's authentication.
func (s *JobService) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/apps/{id}/jobs", func(w http.ResponseWriter, r *http.Request) {
		jobs, err := s.store.Jobs(r.Context(), r.PathValue("id"))
		respond(w, map[string]any{"jobs": jobs}, err)
	})
	return mux
}
