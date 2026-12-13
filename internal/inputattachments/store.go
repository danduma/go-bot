// Package inputattachments reuses the Host native image and file stores for user uploads.
// It owns no Team directory and does not collect Agent outputs.
package inputattachments

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"go-bot/enginebridge"
	"go-bot/harness/attachments"
	"go-bot/harness/content"
	"io"
	"strings"
)

type Store struct {
	Files  attachments.FileStore
	Images attachments.Store
}

func pack(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
func unpack(s string, v any) error {
	b, e := base64.RawURLEncoding.DecodeString(s)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}

type resourceHandle struct {
	Kind  string                   `json:"kind"`
	File  *attachments.FileRef     `json:"file,omitempty"`
	Image *content.ImageAttachment `json:"image,omitempty"`
}

func resourceFromNative(kind string, raw json.RawMessage) (enginebridge.ResourceRef, error) {
	ref := enginebridge.ResourceRef{}
	if kind == "image" {
		var image content.ImageAttachment
		if err := json.Unmarshal(raw, &image); err != nil {
			return ref, err
		}
		ref = enginebridge.ResourceRef{Handle: pack(resourceHandle{Kind: kind, Image: &image}), Name: image.Name, MediaType: image.MIMEType, Size: image.Bytes, SHA256: strings.TrimPrefix(image.ID, "sha256:")}
	} else {
		var file attachments.FileRef
		if err := json.Unmarshal(raw, &file); err != nil {
			return ref, err
		}
		ref = enginebridge.ResourceRef{Handle: pack(resourceHandle{Kind: kind, File: &file}), Name: file.Name, MediaType: "application/octet-stream", Size: file.Bytes, SHA256: strings.TrimPrefix(file.ID, "sha256:")}
	}
	return ref, nil
}
func (s Store) Save(ctx context.Context, upload enginebridge.ResourceUpload) (enginebridge.ResourceRef, error) {
	if upload.Reader == nil {
		return enginebridge.ResourceRef{}, enginebridge.NewError("invalid_input", "resource reader is missing")
	}
	if upload.MediaType == "image/png" || upload.MediaType == "image/jpeg" || upload.MediaType == "image/webp" || upload.MediaType == "image/gif" {
		data, err := io.ReadAll(io.LimitReader(upload.Reader, attachments.MaxImageSourceBytes+1))
		if err != nil {
			return enginebridge.ResourceRef{}, enginebridge.NewError("resource_unavailable", "Attachment could not be read.")
		}
		if len(data) > attachments.MaxImageSourceBytes {
			return enginebridge.ResourceRef{}, enginebridge.NewError("input_too_large", "image exceeds 50 MiB")
		}
		image, err := s.Images.SaveImage(ctx, data, upload.MediaType, attachments.SafeFileName(upload.Name), "")
		if err != nil {
			if errors.Is(err, attachments.ErrInvalidImage) {
				return enginebridge.ResourceRef{}, enginebridge.NewError("invalid_input", "Invalid image attachment.")
			}
			return enginebridge.ResourceRef{}, enginebridge.NewError("storage_error", "Attachment could not be saved.")
		}
		raw, _ := json.Marshal(image)
		return resourceFromNative("image", raw)
	}
	file, err := s.Files.SaveFile(ctx, upload.Reader, upload.Name)
	if err != nil {
		return enginebridge.ResourceRef{}, enginebridge.NewError("storage_error", "Attachment could not be saved.")
	}
	raw, _ := json.Marshal(file)
	ref, err := resourceFromNative("file", raw)
	ref.MediaType = upload.MediaType
	return ref, err
}
func (s Store) NativeBlock(ref enginebridge.ResourceRef) (map[string]any, error) {
	var h resourceHandle
	if unpack(ref.Handle, &h) != nil {
		return nil, enginebridge.NewError("invalid_input", "invalid resource handle")
	}
	if h.Kind == "image" && h.Image != nil {
		return map[string]any{"type": "image", "attachment": h.Image}, nil
	}
	if h.Kind == "file" && h.File != nil {
		return map[string]any{"type": "file", "attachment": h.File}, nil
	}
	return nil, enginebridge.NewError("invalid_input", "unknown native resource")
}
func (s Store) Open(ctx context.Context, ref enginebridge.ResourceRef) (enginebridge.ResourceReader, error) {
	var h resourceHandle
	if unpack(ref.Handle, &h) != nil {
		return enginebridge.ResourceReader{}, enginebridge.NewError("invalid_input", "invalid resource handle")
	}
	var data []byte
	var err error
	if h.Kind == "image" && h.Image != nil {
		data, err = s.Images.LoadImage(ctx, *h.Image)
	} else if h.Kind == "file" && h.File != nil {
		data, err = s.Files.ReadFile(ctx, *h.File)
	} else {
		err = enginebridge.NewError("invalid_input", "unknown native resource")
	}
	if err != nil {
		return enginebridge.ResourceReader{}, enginebridge.NewError("resource_unavailable", "Attachment could not be read.")
	}
	return enginebridge.ResourceReader{Meta: ref, Reader: io.NopCloser(bytes.NewReader(data))}, nil
}
