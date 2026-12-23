package host

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"kami/harness/content"
	"kami/internal/providersettings"
	imageproviders "kami/providers/image"
)

type hostImageGeneration struct {
	mu        sync.RWMutex
	provider  imageproviders.Generator
	selection providersettings.Selection
}

func (s *hostImageGeneration) Generate(ctx context.Context, _ string, prompt string, references ...content.ImageInput) ([]byte, string, error) {
	s.mu.RLock()
	provider := s.provider
	s.mu.RUnlock()
	if provider == nil {
		return nil, "", imageproviders.UnconfiguredError{}
	}
	return provider.Generate(ctx, prompt, references...)
}

func (s *hostImageGeneration) handle(w http.ResponseWriter, r *http.Request) {
	settings, ok := decodeProviderSelection(w, r)
	if !ok {
		return
	}
	if err := s.configure(settings); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *hostImageGeneration) configure(settings providersettings.Selection) error {
	if settings.Provider == "" {
		settings.Provider = imageproviders.Default
	}
	if !imageproviders.Supports(settings.Provider) || (settings.Model != "" && !providersettings.ValidModel(settings.Model)) {
		return errors.New("invalid image generation settings")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selection == settings {
		return nil
	}
	var provider imageproviders.Generator
	if settings.APIKey != "" {
		var err error
		provider, err = imageproviders.New(settings.Provider, settings.Credential)
		if err != nil {
			return errors.New("invalid image generation settings")
		}
	}
	s.provider, s.selection = provider, settings
	return nil
}
