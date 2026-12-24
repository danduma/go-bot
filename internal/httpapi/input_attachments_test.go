package httpapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"kami/enginebridge"
	"kami/harness/attachments"
	"kami/internal/inputattachments"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"
)

func TestUserUploadsUseExistingNativeStores(t *testing.T) {
	root := t.TempDir()
	options := NativeWorkerHTTPOptions{Files: attachments.FileStore{Root: root}, Images: attachments.Store{API: attachments.LocalObjectAPI{Root: root}}, ImageInputEnabled: true}
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	imageBytes := encoded.Bytes()
	for _, item := range []struct {
		name, mime, kind string
		data             []byte
	}{{"notes.txt", "text/plain", "file", []byte("uploaded notes")}, {"pixel.png", "image/png", "image", imageBytes}} {
		t.Run(item.kind, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			header := textproto.MIMEHeader{}
			header.Set("Content-Disposition", `form-data; name="file"; filename="`+item.name+`"`)
			header.Set("Content-Type", item.mime)
			part, _ := writer.CreatePart(header)
			_, _ = part.Write(item.data)
			_ = writer.Close()
			req := httptest.NewRequest("POST", "/v1/attachments", &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			response := httptest.NewRecorder()
			inputAttachmentsHTTP(response, req, options)
			if response.Code != 201 {
				t.Fatal(response.Code, response.Body.String())
			}
			var block enginebridge.ContentBlock
			if err := json.Unmarshal(response.Body.Bytes(), &block); err != nil {
				t.Fatal(err)
			}
			if block.Type != item.kind || block.Resource == nil {
				t.Fatal(block)
			}
			native, err := (inputattachments.Store{Files: options.Files, Images: options.Images}).NativeBlock(*block.Resource)
			if err != nil || native["type"] != item.kind {
				t.Fatal(native, err)
			}
			get := httptest.NewRecorder()
			inputAttachmentsHTTP(get, httptest.NewRequest(http.MethodGet, "/v1/attachments/"+block.Resource.Handle+"?name="+item.name, nil), options)
			if get.Code != 200 {
				t.Fatal(get.Code, get.Body.String())
			}
			got, _ := io.ReadAll(get.Result().Body)
			if len(got) == 0 {
				t.Fatal("empty download")
			}
			if item.kind == "file" && !bytes.Equal(got, item.data) {
				t.Fatal("file bytes changed")
			}
		})
	}
}
