package accountsettings

import (
	"kami/internal/providersettings"
	imageproviders "kami/providers/image"
	webproviders "kami/providers/web"
	"net/http"
	"slices"
	"strings"
)

type providerError string

func (e providerError) Error() string { return string(e) }
func (s *Store) ProviderHTTP(w http.ResponseWriter, r *http.Request, image bool, apply ...func() error) {
	defaultID := webproviders.Default
	catalog := webproviders.Catalog()
	if image {
		defaultID = imageproviders.Default
		catalog = imageproviders.Catalog()
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut, http.MethodDelete:
		var change struct {
			Provider string  `json:"provider"`
			APIKey   *string `json:"apiKey"`
			Model    string  `json:"model"`
			Activate *bool   `json:"activate"`
		}
		change.Provider = r.URL.Query().Get("provider")
		if r.Method == http.MethodPut && decodeJSON(http.MaxBytesReader(w, r.Body, 8<<10), &change) != nil {
			httpError(w, 400, "invalid_provider_settings")
			return
		}
		if change.Provider == "" {
			change.Provider = defaultID
		}
		index := slices.IndexFunc(catalog, func(p providersettings.Descriptor) bool { return p.ID == change.Provider })
		if index < 0 {
			httpError(w, 400, "unsupported_provider")
			return
		}
		err := s.ChangeProvider(r.Context(), image, func(value *providersettings.Settings) error {
			settings := *value
			entry := settings.Entry(change.Provider, defaultID)
			activate := r.Method == http.MethodPut && (change.Activate == nil || *change.Activate)
			if r.Method == http.MethodDelete {
				entry.APIKey = ""
			} else {
				if catalog[index].DefaultModel != "" {
					if change.Model != "" || change.Activate == nil {
						entry.Model = strings.TrimSpace(change.Model)
					}
					if !providersettings.ValidModel(entry.Model) {
						return providerError("invalid_image_model")
					}
				} else if change.Model != "" || (change.APIKey == nil && entry.APIKey == "" && !catalog[index].KeyOptional) {
					return providerError("invalid_web_search_key")
				}
				if change.APIKey != nil {
					entry.APIKey = strings.TrimSpace(*change.APIKey)
					if entry.APIKey == "" || !providersettings.ValidAPIKey(entry.APIKey) {
						return providerError("invalid_provider_key")
					}
				}
			}
			if activate && change.Activate != nil && entry.APIKey == "" && !catalog[index].KeyOptional {
				return providerError("provider_key_required")
			}
			settings = settings.WithEntry(change.Provider, defaultID, entry, activate)

			*value = settings
			return nil
		})
		if err != nil {
			if e, ok := err.(providerError); ok {
				httpError(w, 400, string(e))
			} else {
				httpError(w, 503, "provider_settings_unavailable")
			}
			return
		}
		for _, configure := range apply {
			if configure() != nil {
				httpError(w, 503, "settings_saved_host_apply_failed")
				return
			}
		}
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		w.WriteHeader(405)
		return
	}
	settings := s.ProviderSettings(image)
	entries := map[string]map[string]any{}
	for _, p := range catalog {
		entry := settings.Entry(p.ID, defaultID)
		view := map[string]any{"hasApiKey": entry.APIKey != ""}
		if entry.Model != "" {
			view["model"] = entry.Model
		}
		if _, saved := settings.Entries[p.ID]; saved || entry.APIKey != "" {
			entries[p.ID] = view
		}
	}
	current := settings.Current(defaultID)
	writeJSON(w, 200, map[string]any{"defaultProvider": defaultID, "provider": current.Provider, "providers": catalog, "entries": entries, "hasApiKey": current.APIKey != ""})
}
