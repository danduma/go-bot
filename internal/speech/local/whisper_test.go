package local

import (
	"context"
	"kami/internal/speech"
	"testing"
)

func TestWhisperRequest(t *testing.T) {
	p := Whisper{URL: "http://127.0.0.1:8178/inference"}
	r, err := p.Request(context.Background(), speech.Audio{Language: "zh-CN", Hints: []string{"上海"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.URL.String() != p.URL || r.Header.Get("Authorization") != "" {
		t.Fatal(r.URL, r.Header)
	}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		t.Fatal(err)
	}
	defer r.MultipartForm.RemoveAll()
	if r.FormValue("language") != "zh" || r.FormValue("prompt") != "上海" || r.FormValue("response_format") != "json" {
		t.Fatal(r.Form)
	}
	if r.FormValue("stream") != "" || r.FormValue("model") != "" {
		t.Fatal("local model belongs to whisper-server")
	}
}

func TestWhisperOnTheComputerRunningTheHost(t *testing.T) {
	p := Whisper{URL: "http://host.docker.internal:8178/inference"}
	r, err := p.Request(context.Background(), speech.Audio{})
	if err != nil {
		t.Fatal(err)
	}
	if r.URL.String() != p.URL {
		t.Fatal(r.URL)
	}
}
