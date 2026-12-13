package inputattachments

import (
	"bytes"
	"context"
	"go-bot/enginebridge"
	"go-bot/harness/attachments"
	"io"
	"testing"
)

func TestInvalidImageIsRejectedLikeOrdinaryChat(t *testing.T) {
	root := t.TempDir()
	s := Store{Files: attachments.FileStore{Root: root}, Images: attachments.Store{API: attachments.LocalObjectAPI{Root: root}}}
	_, err := s.Save(context.Background(), enginebridge.ResourceUpload{Name: "invalid.png", MediaType: "image/png", Reader: bytes.NewReader([]byte("not an image"))})
	if enginebridge.Code(err) != "invalid_input" {
		t.Fatal(err)
	}
	ref, err := s.Save(context.Background(), enginebridge.ResourceUpload{Name: "vector.svg", MediaType: "image/svg+xml", Reader: bytes.NewReader([]byte("<svg/>"))})
	if err != nil {
		t.Fatal(err)
	}
	block, err := s.NativeBlock(ref)
	if err != nil || block["type"] != "file" {
		t.Fatal(block, err)
	}
	reader, err := s.Open(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Reader.Close()
	data, _ := io.ReadAll(reader.Reader)
	if string(data) != "<svg/>" {
		t.Fatal(string(data))
	}
}
