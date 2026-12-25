// Package outside provides the optional, explicitly selected outside transcriber.
package outside

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kami/internal/speech"
	"net/http"
	"strings"
)

type OpenAI struct{ Key string }

func (p OpenAI) Request(ctx context.Context, a speech.Audio) (*http.Request, error) {
	r, err := speech.MultipartRequest(ctx, "https://api.openai.com/v1/audio/transcriptions", a, map[string]string{"model": "gpt-4o-mini-transcribe", "stream": "true", "response_format": "json"})
	if err == nil {
		r.Header.Set("Authorization", "Bearer "+p.Key)
	}
	return r, err
}
func (p OpenAI) Transcribe(ctx context.Context, a speech.Audio, emit func(speech.Update) error) error {
	r, err := p.Request(ctx, a)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	return Read(response, emit)
}
func Read(r *http.Response, emit func(speech.Update) error) error {
	if !strings.Contains(r.Header.Get("Content-Type"), "text/event-stream") {
		return speech.ReadJSON(r, emit)
	}
	defer r.Body.Close()
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		return fmt.Errorf("speech provider status %d", r.StatusCode)
	}
	scan := bufio.NewScanner(r.Body)
	scan.Buffer(make([]byte, 4096), 1<<20)
	text := ""
	final := false
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			continue
		}
		var e struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
			Text  string `json:"text"`
		}
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			return err
		}
		switch e.Type {
		case "transcript.text.delta":
			text += e.Delta
			if err := emit(speech.Update{Text: text}); err != nil {
				return err
			}
		case "transcript.text.done":
			final = true
			if err := emit(speech.Update{Text: e.Text, Final: true}); err != nil {
				return err
			}
		case "error":
			return errors.New("speech provider error")
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	if !final {
		return errors.New("speech stream interrupted")
	}
	return nil
}
