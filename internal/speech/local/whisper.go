// Package local talks to a whisper.cpp server on the computer running the Host.
package local

import (
	"context"
	"errors"
	"kami/internal/speech"
	"net/http"
)

type Whisper struct{ URL string }

func (p Whisper) Request(ctx context.Context, a speech.Audio) (*http.Request, error) {
	if !speech.LocalURL(p.URL) {
		return nil, errors.New("invalid_local_speech_url")
	}
	r, err := speech.MultipartRequest(ctx, p.URL, a, map[string]string{"response_format": "json"})
	// localhost is always the Host's own loopback, independent of name-service configuration.
	if err == nil && r.URL.Hostname() == "localhost" {
		if port := r.URL.Port(); port != "" {
			r.URL.Host = "127.0.0.1:" + port
		} else {
			r.URL.Host = "127.0.0.1"
		}
	}
	return r, err
}
func (p Whisper) Transcribe(ctx context.Context, a speech.Audio, emit func(speech.Update) error) error {
	r, err := p.Request(ctx, a)
	if err != nil {
		return err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(r)
	if err != nil {
		return err
	}
	return speech.ReadJSON(response, emit)
}
