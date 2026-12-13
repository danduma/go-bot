package httpapi

import (
	"errors"
	"go-bot/enginebridge"
	"go-bot/internal/inputattachments"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

// User uploads use the same immutable native stores as ordinary chat. This
// surface has no Team owner, output collector or asset directory.
func inputAttachmentsHTTP(w http.ResponseWriter, r *http.Request, options NativeWorkerHTTPOptions) {
	store := inputattachments.Store{Files: options.Files, Images: options.Images}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/attachments":
		r.Body = http.MaxBytesReader(w, r.Body, 51<<20)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, "attachment too large", 413)
			} else {
				http.Error(w, "invalid attachment upload", 400)
			}
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "file is required", 400)
			return
		}
		defer file.Close()
		image := header.Header.Get("Content-Type") == "image/png" || header.Header.Get("Content-Type") == "image/jpeg" || header.Header.Get("Content-Type") == "image/webp" || header.Header.Get("Content-Type") == "image/gif"
		if image && !options.ImageInputEnabled {
			http.Error(w, "image input unavailable", 400)
			return
		}
		if image && header.Size > 50<<20 || !image && header.Size > 32<<20 {
			http.Error(w, "attachment too large", 413)
			return
		}
		ref, err := store.Save(r.Context(), enginebridge.ResourceUpload{Name: header.Filename, MediaType: header.Header.Get("Content-Type"), Reader: file})
		if err != nil {
			inputAttachmentFailure(w, err)
			return
		}
		block, err := store.NativeBlock(ref)
		if err != nil {
			inputAttachmentFailure(w, err)
			return
		}
		writeSessionJSON(w, 201, enginebridge.ContentBlock{Type: block["type"].(string), Resource: &ref})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/attachments/"):
		ref := enginebridge.ResourceRef{Handle: strings.TrimPrefix(r.URL.Path, "/v1/attachments/"), Name: r.URL.Query().Get("name")}
		reader, err := store.Open(r.Context(), ref)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer reader.Reader.Close()
		w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(ref.Name)))
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": ref.Name}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox")
		_, _ = io.Copy(w, reader.Reader)
	default:
		http.NotFound(w, r)
	}
}

func inputAttachmentFailure(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if enginebridge.Code(err) == "invalid_input" {
		status = http.StatusBadRequest
	}
	if enginebridge.Code(err) == "input_too_large" {
		status = http.StatusRequestEntityTooLarge
	}
	writeSessionJSON(w, status, map[string]string{"error": enginebridge.Code(err)})
}
