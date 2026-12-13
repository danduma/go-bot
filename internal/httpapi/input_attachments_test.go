package httpapi

import (
	"bytes"
	"encoding/json"
	"go-bot/enginebridge"
	"go-bot/harness/attachments"
	"go-bot/internal/inputattachments"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"testing"
)

func TestUserUploadsUseExistingNativeStoresWithoutTeamAssets(t *testing.T) {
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
	if _, err := os.Stat(filepath.Join(root, "teams")); !os.IsNotExist(err) {
		t.Fatal("upload created Team storage", err)
	}
}

func TestTeamMessageUploadsMixedAttachmentsWithTheMessage(t *testing.T) {
	_, service := teamAPI(t)
	root := t.TempDir()
	store := inputattachments.Store{Files: attachments.FileStore{Root: root}, Images: attachments.Store{API: attachments.LocalObjectAPI{Root: root}}}
	handler := NewTeamHTTP(service, TeamHTTPOptions{Attachments: &store})
	created := teamCall(t, handler, "POST", "/v1/teams", `{"name":"Uploads","bots":[]}`, 201)
	var view teamView
	if err := json.Unmarshal(created.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	path := "/v1/teams/" + view.Team.ID + "/conversations/" + view.Conversations[0].ID + "/messages"
	var pixel bytes.Buffer
	_ = png.Encode(&pixel, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("content", `{"content":[{"type":"text","text":"Read these files"}],"targets":[]}`)
	for _, part := range []struct {
		field, name, mime string
		data              []byte
	}{{"files", "notes.txt", "text/plain", []byte("notes")}, {"images", "pixel.png", "image/png", pixel.Bytes()}, {"files", "data.csv", "text/csv", []byte("a,b\n1,2")}} {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="`+part.field+`"; filename="`+part.name+`"`)
		header.Set("Content-Type", part.mime)
		dst, _ := writer.CreatePart(header)
		_, _ = dst.Write(part.data)
	}
	_ = writer.Close()
	if _, err := os.Stat(filepath.Join(root, "attachments")); !os.IsNotExist(err) {
		t.Fatal("files saved before sending", err)
	}
	request := httptest.NewRequest("POST", path, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 201 {
		t.Fatal(response.Code, response.Body.String())
	}
	var result struct {
		Message struct {
			Content []enginebridge.ContentBlock `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	blocks := result.Message.Content
	if len(blocks) != 4 || blocks[0].Type != "file" || blocks[1].Type != "image" || blocks[2].Type != "file" || blocks[3].Text != "Read these files" {
		t.Fatalf("mixed attachment order lost: %+v", blocks)
	}
	for _, block := range blocks[:3] {
		if block.Resource == nil {
			t.Fatal("missing native resource")
		}
		reader, err := store.Open(t.Context(), *block.Resource)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(reader.Reader)
		_ = reader.Reader.Close()
		if len(data) == 0 {
			t.Fatal("empty attachment")
		}
	}
	saved := teamCall(t, handler, "GET", path, "", 200)
	if !bytes.Contains(saved.Body.Bytes(), []byte("notes.txt")) || !bytes.Contains(saved.Body.Bytes(), []byte("pixel.png")) {
		t.Fatal("message did not persist uploaded references", saved.Body.String())
	}
}

func TestTeamRejectsInvalidMultipartBeforePublishingAttachments(t *testing.T) {
	for _, kind := range []string{"unknown-part", "invalid-metadata", "too-many-files"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			store := inputattachments.Store{Files: attachments.FileStore{Root: root}, Images: attachments.Store{API: attachments.LocalObjectAPI{Root: root}}}
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			metadata := `{"content":[],"targets":[]}`
			if kind == "invalid-metadata" {
				metadata = `{"unexpected":true}`
			}
			_ = writer.WriteField("content", metadata)
			count := 1
			if kind == "too-many-files" {
				count = 9
			}
			for i := 0; i < count; i++ {
				part, _ := writer.CreateFormFile("files", "note.txt")
				_, _ = part.Write([]byte("notes"))
			}
			if kind == "unknown-part" {
				_ = writer.WriteField("unexpected", "no")
			}
			_ = writer.Close()
			request := httptest.NewRequest("POST", "/", &body)
			request.Header.Set("Content-Type", writer.FormDataContentType())
			response := httptest.NewRecorder()
			var in teamMessageInput
			if decodeTeamMessage(response, request, &store, &in) {
				t.Fatal("invalid upload accepted")
			}
			expected := 400
			if kind == "too-many-files" {
				expected = 413
			}
			if response.Code != expected {
				t.Fatal(response.Code, response.Body.String())
			}
			if _, err := os.Stat(filepath.Join(root, "attachments")); !os.IsNotExist(err) {
				t.Fatal("invalid request published attachments", err)
			}
		})
	}
}
