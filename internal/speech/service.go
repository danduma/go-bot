// Package speech keeps provider selection and credentials on the Host.
package speech

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync"
)

var ErrDevice = errors.New("device_recognition")

type Audio struct {
	WAV      []byte
	Language string
	Hints    []string
}

// Text replaces the current chunk's text. Final closes that chunk, not the microphone.
type Update struct {
	Text  string `json:"text"`
	Final bool   `json:"final"`
	Error string `json:"error,omitempty"`
}
type Provider interface {
	Transcribe(context.Context, Audio, func(Update) error) error
}
type Factory func(Settings) Provider

type Settings struct {
	Source    string `json:"source"`
	LocalURL  string `json:"localUrl,omitempty"`
	APIKey    string `json:"apiKey,omitempty"`
	HasAPIKey bool   `json:"hasApiKey"`
}
type Service struct {
	mu       sync.RWMutex
	path     string
	settings Settings
	provider Factory
}

func Open(path string, providers ...Factory) (*Service, error) {
	s := &Service{path: path, settings: Settings{Source: "device", LocalURL: "http://host.docker.internal:8178/inference"}}
	if len(providers) > 0 {
		s.provider = providers[0]
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.settings); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Service) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.settings
	c.HasAPIKey = c.APIKey != ""
	c.APIKey = ""
	return c
}

// LocalURL admits only a service on the computer running the Host. Each Host is a container, so
// that computer is host.docker.internal and loopback is the container itself. Neither can opt into
// outside audio.
func LocalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || host == "host.docker.internal" || net.ParseIP(host).IsLoopback()
}
func (s *Service) Save(c Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.Source != "device" && c.Source != "local" && c.Source != "outside" {
		return errors.New("invalid_speech_source")
	}
	if c.LocalURL == "" {
		c.LocalURL = s.settings.LocalURL
	}
	if c.Source == "local" && !LocalURL(c.LocalURL) {
		return errors.New("invalid_local_speech_url")
	}
	if c.APIKey == "" {
		c.APIKey = s.settings.APIKey
	}
	if c.Source == "outside" && c.APIKey == "" {
		return errors.New("speech_key_required")
	}
	c.HasAPIKey = false
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".speech-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), s.path); err != nil {
		return err
	}
	s.settings = c
	return nil
}
func (s *Service) Transcribe(ctx context.Context, a Audio, emit func(Update) error) error {
	s.mu.RLock()
	c, factory := s.settings, s.provider
	s.mu.RUnlock()
	if c.Source == "device" {
		return ErrDevice
	}
	if factory == nil {
		return errors.New("speech_unavailable")
	}
	p := factory(c)
	if p == nil {
		return errors.New("speech_unavailable")
	}
	return p.Transcribe(ctx, a, emit)
}
