package controller

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go-bot/internal/config"
)

// allowOrigin decides whether a browser page may use this API route and writes
// the CORS headers it needs. Requests without an Origin come from the command
// line, native clients or same-origin reads.
func (m *Manager) allowOrigin(w http.ResponseWriter, r *http.Request) bool {
	allow := ""
	origin := r.Header.Get("Origin")
	switch {
	case isPublishedSpaceFile(r):
		// Spaces run in sandboxed frames, whose origin is "null".
		allow = "*"
	case origin == "":
		return true
	case sameOrigin(r, origin):
		return true // The browser needs no CORS headers.
	default:
		w.Header().Add("Vary", "Origin")
		if !loopbackPage(r, origin) && !slices.Contains(m.AllowedOrigins, strings.ToLower(origin)) {
			return false
		}
		allow = origin
	}
	w.Header().Set("Access-Control-Allow-Origin", allow)
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
	w.Header().Add("Vary", "Access-Control-Request-Headers")
	allowHeaders := r.Header.Get("Access-Control-Request-Headers")
	if allowHeaders == "" {
		allowHeaders = "*"
	}
	w.Header().Set("Access-Control-Allow-Headers", allowHeaders)
	if r.URL.Path == hostFilesPath {
		w.Header().Set("Access-Control-Expose-Headers", hostStorageHeader+", "+hostStorageSourceHeader)
	}
	return true
}

// isPublishedSpaceFile matches the read-only application files and uploads
// that a Space loads, including the preflight for such a read.
func isPublishedSpaceFile(r *http.Request) bool {
	if r.Method == http.MethodOptions {
		read := *r
		read.Method = r.Header.Get("Access-Control-Request-Method")
		r = &read
	}
	return applicationFileAccount(r) != "" || isInlineSpaceFile(r)
}

// sameOrigin compares the page with the address the browser used. A gateway may
// report that address in X-Forwarded-Host, which pages cannot set themselves:
// a custom header needs a preflight, and the preflight is refused. The scheme
// is not compared because not every TLS gateway reports it.
func sameOrigin(r *http.Request, origin string) bool {
	page, err := url.Parse(origin)
	if err != nil || page.Host == "" || (page.Scheme != "http" && page.Scheme != "https") {
		return false
	}
	port := ":80"
	if page.Scheme == "https" {
		port = ":443"
	}
	forwarded, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Host"), ",")
	for _, host := range []string{r.Host, strings.TrimSpace(forwarded)} {
		if host != "" && strings.EqualFold(strings.TrimSuffix(page.Host, port), strings.TrimSuffix(host, port)) {
			return true
		}
	}
	return false
}

// loopbackPage admits a development server on the same computer.
func loopbackPage(r *http.Request, origin string) bool {
	page, err := url.Parse(origin)
	return err == nil && (page.Scheme == "http" || page.Scheme == "https") && config.IsLoopbackHost(page.Hostname()) &&
		config.IsLoopbackHost((&url.URL{Host: r.Host}).Hostname())
}

// ParseOrigins reads a comma-separated list of browser origins.
func ParseOrigins(list string) ([]string, error) {
	var origins []string
	for _, item := range strings.Split(list, ",") {
		if item = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(item), "/")); item == "" {
			continue
		}
		u, err := url.Parse(item)
		if err != nil || u.Host == "" || item != u.Scheme+"://"+u.Host {
			return nil, errors.New("CONTROLLER_ALLOWED_ORIGINS needs comma-separated origins such as https://app.example.com")
		}
		origins = append(origins, item)
	}
	return origins, nil
}
