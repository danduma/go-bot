package outside

import (
	"context"
	"io"
	"kami/internal/speech"
	"net/http"
	"strings"
	"testing"
)

// Inspect the real wire contract in memory; no recording or network is used.
func TestOpenAIRequestAndStream(t *testing.T) {
	p := OpenAI{Key: "host-only"}
	r, err := p.Request(context.Background(), speech.Audio{Language: "pt-BR", Hints: []string{"Lisboa", "João"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.URL.String() != "https://api.openai.com/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer host-only" {
		t.Fatal(r.URL, r.Header)
	}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		t.Fatal(err)
	}
	defer r.MultipartForm.RemoveAll()
	for k, v := range map[string]string{"model": "gpt-4o-mini-transcribe", "language": "pt", "prompt": "Lisboa, João", "stream": "true", "response_format": "json"} {
		if r.FormValue(k) != v {
			t.Errorf("%s=%q want %q", k, r.FormValue(k), v)
		}
	}
	var text string
	response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: {\"type\":\"transcript.text.delta\",\"delta\":\"Olá\"}\n\ndata: {\"type\":\"transcript.text.delta\",\"delta\":\" Lisboa\"}\n\ndata: {\"type\":\"transcript.text.done\",\"text\":\"Olá Lisboa\"}\n\n"))}
	if err := Read(response, func(u speech.Update) error { text = u.Text; return nil }); err != nil {
		t.Fatal(err)
	}
	if text != "Olá Lisboa" {
		t.Fatal(text)
	}
}
func TestProviderErrorIsNotSilence(t *testing.T) {
	response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: {\"type\":\"error\",\"message\":\"quota\"}\n\n"))}
	if err := Read(response, func(speech.Update) error { t.Fatal("unexpected text"); return nil }); err == nil {
		t.Fatal("provider failure swallowed")
	}
}
