package spaces

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func assetError(w http.ResponseWriter, err error) {
	code, status := "space_media_upload_failed", 503
	var sqliteError interface{ Code() int }
	sqliteFull := errors.As(err, &sqliteError) && sqliteError.Code()&255 == 13
	switch {
	case errors.Is(err, ErrAssetTooLarge):
		code, status = "space_media_too_large", 413
	case errors.Is(err, ErrNotFound):
		code, status = "space_media_not_found", 404
	case errors.Is(err, ErrInvalid):
		code, status = "space_media_invalid", 400
	case errors.Is(err, syscall.ENOSPC) || sqliteFull:
		code, status = "space_media_storage_full", 507
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":%q}`, code)
}
func (s *Store) mediaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/spaces/media-capabilities", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]any{"maxFileBytes": MaxAssetBytes, "maxImageBytes": MaxImageBytes}, nil)
	})
	mux.HandleFunc("GET /v1/spaces/{id}/assets", func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		v, e := s.Assets(r.Context(), r.PathValue("id"), offset)
		respond(w, v, e)
	})
	mux.HandleFunc("POST /v1/spaces/{id}/assets", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, MaxAssetBytes+(512<<10))
		reader, e := r.MultipartReader()
		if e != nil {
			assetError(w, ErrInvalid)
			return
		}
		part, e := reader.NextPart()
		if e != nil || part.FileName() == "" {
			assetError(w, ErrInvalid)
			return
		}
		defer part.Close()
		name := part.FileName()
		if requested := r.URL.Query().Get("name"); requested != "" {
			name = requested
		}
		a, e := s.ImportAsset(r.Context(), r.PathValue("id"), name, part)
		if e != nil {
			var size *http.MaxBytesError
			if errors.As(e, &size) {
				e = ErrAssetTooLarge
			}
			assetError(w, e)
			return
		}
		respond(w, a, nil)
	})
	mux.HandleFunc("GET /v1/spaces/{id}/assets/{assetId}", func(w http.ResponseWriter, r *http.Request) {
		a, e := s.Asset(r.Context(), r.PathValue("id"), r.PathValue("assetId"))
		respond(w, a, e)
	})
	mux.HandleFunc("POST /v1/spaces/{id}/assets/{assetId}/retry", func(w http.ResponseWriter, r *http.Request) {
		a, e := s.RetryAsset(r.Context(), r.PathValue("id"), r.PathValue("assetId"))
		respond(w, a, e)
	})
	mux.HandleFunc("GET /v1/spaces/{id}/assets/{assetId}/content", s.serveAsset)
}
func (s *Store) serveAsset(w http.ResponseWriter, r *http.Request) {
	a, e := s.Asset(r.Context(), r.PathValue("id"), r.PathValue("assetId"))
	if e != nil {
		assetError(w, e)
		return
	}
	variant := r.URL.Query().Get("variant")
	if variant == "" {
		variant = "original"
	}
	mediaType, name := a.MIME, a.Name
	switch variant {
	case "original":
	case "thumbnail":
		if a.HasThumbnail {
			mediaType, name = "image/jpeg", "thumbnail.jpg"
		} else if a.MIME == "image/svg+xml" {
			variant = "original"
		} else {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
	case "playback":
		if a.HasPlayback {
			mediaType, name = "video/mp4", "playback.mp4"
		} else if strings.HasPrefix(a.MIME, "video/") && a.Status == "ready" {
			variant = "original"
		} else {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
	default:
		assetError(w, ErrInvalid)
		return
	}
	f, e := os.Open(s.assetFile(a.SpaceID, a.ID, variant))
	if e != nil {
		assetError(w, ErrNotFound)
		return
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil {
		assetError(w, e)
		return
	}
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", mediaType)
	isolateDocument(w, mediaType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("ETag", fmt.Sprintf(`"%s-%s"`, a.SHA256, variant))
	http.ServeContent(w, r, name, stat.ModTime(), f)
}
