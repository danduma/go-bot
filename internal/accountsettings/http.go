package accountsettings

import (
	"encoding/json"
	"errors"
	"go-bot/internal/config"
	"go-bot/internal/modelsettings"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const settingsPath = "/v1/settings/models"

func decodeJSON(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if !errors.Is(d.Decode(new(any)), io.EOF) {
		return errors.New("invalid_json")
	}
	return nil
}
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func httpError(w http.ResponseWriter, code int, reason string) {
	writeJSON(w, code, map[string]string{"error": reason})
}

type publicEndpoint struct {
	AuthType                    string   `json:"authType"`
	Provider                    string   `json:"provider,omitempty"`
	ConnectionStatus            string   `json:"connectionStatus,omitempty"`
	AccountLabel                string   `json:"accountLabel,omitempty"`
	PlanUsageNoticeAcknowledged bool     `json:"planUsageNoticeAcknowledged,omitempty"`
	Protocol                    string   `json:"protocol"`
	Name                        string   `json:"name"`
	BaseURL                     string   `json:"baseUrl"`
	HasAPIKey                   bool     `json:"hasApiKey"`
	Models                      []string `json:"models"`
	ReasoningEffort             string   `json:"reasoningEffort,omitempty"`
}

type modelStatus struct {
	Selection *modelsettings.Selection `json:"selection"`
	Status    string                   `json:"status"`
}

func modelView(c modelsettings.Catalog, selection modelsettings.Selection) modelStatus {
	status := modelStatus{Status: "ready"}
	if selection != (modelsettings.Selection{}) {
		status.Selection = &selection
	}
	switch _, err := c.Resolve(selection); err {
	case modelsettings.ErrUnconfigured:
		status.Status = "unconfigured"
	case modelsettings.ErrUnavailable:
		status.Status = "unavailable"
	}
	return status
}

type endpointPatch struct {
	AuthType                    *string   `json:"authType"`
	Provider                    *string   `json:"provider"`
	PlanUsageNoticeAcknowledged *bool     `json:"planUsageNoticeAcknowledged"`
	Protocol                    *string   `json:"protocol"`
	Name                        *string   `json:"name"`
	BaseURL                     *string   `json:"baseUrl"`
	APIKey                      *string   `json:"apiKey"`
	Models                      *[]string `json:"models"`
	ReasoningEffort             *string   `json:"reasoningEffort"`
}

func (p endpointPatch) apply(endpoint modelsettings.Endpoint) (modelsettings.Endpoint, error) {
	if p.ReasoningEffort != nil {
		if !modelsettings.ValidReasoningEffort(*p.ReasoningEffort) {
			return endpoint, errors.New("invalid_reasoning_effort")
		}
		endpoint.ReasoningEffort = *p.ReasoningEffort
	}
	if p.AuthType != nil {
		if endpoint.BaseURL != "" && endpoint.AuthType != *p.AuthType && !(endpoint.AuthType == "" && *p.AuthType == modelsettings.APIKeyAuth) {
			return endpoint, errors.New("model_auth_type_immutable")
		}
		endpoint.AuthType = *p.AuthType
	}
	if endpoint.AuthType == "" {
		endpoint.AuthType = modelsettings.APIKeyAuth
	}
	if p.Provider != nil {
		endpoint.Provider = *p.Provider
	}
	if endpoint.AuthType != modelsettings.APIKeyAuth && endpoint.AuthType != modelsettings.OAuthAuth {
		return endpoint, errors.New("invalid_model_endpoint")
	}
	if endpoint.AuthType == modelsettings.OAuthAuth {
		if endpoint.Provider != modelsettings.OpenAIProvider || p.APIKey != nil || (p.Protocol != nil && *p.Protocol != modelsettings.Responses) || (p.BaseURL != nil && *p.BaseURL != "https://api.openai.com/v1") {
			return endpoint, errors.New("invalid_model_endpoint")
		}
		if p.Name != nil {
			endpoint.Name = strings.TrimSpace(*p.Name)
		}
		if endpoint.Name == "" {
			endpoint.Name = "ChatGPT"
		}
		if len(endpoint.Name) > 128 {
			return endpoint, errors.New("invalid_model_endpoint")
		}
		endpoint.Protocol = modelsettings.Responses
		endpoint.BaseURL = "https://api.openai.com/v1"
		endpoint.APIKey = ""
		if p.Models != nil {
			endpoint.Models = *p.Models
		}
		if endpoint.Models == nil {
			endpoint.Models = []string{}
		}
		if len(endpoint.Models) > 100 {
			return endpoint, errors.New("invalid_model_endpoint")
		}
		seen := map[string]bool{}
		for _, id := range endpoint.Models {
			if id == "" || len(id) > 256 || strings.TrimSpace(id) != id || strings.ContainsAny(id, "\r\n\x00") || seen[id] {
				return endpoint, errors.New("invalid_model_endpoint")
			}
			seen[id] = true
		}
		if p.PlanUsageNoticeAcknowledged != nil {
			endpoint.PlanUsageNoticeAcknowledged = *p.PlanUsageNoticeAcknowledged
		}
		return endpoint, nil
	}
	if endpoint.Provider != "" || p.PlanUsageNoticeAcknowledged != nil {
		return endpoint, errors.New("invalid_model_endpoint")
	}
	if p.Protocol != nil {
		endpoint.Protocol = *p.Protocol
	}
	endpoint.Protocol = modelsettings.NormalizeProtocol(endpoint.Protocol)
	if !modelsettings.ValidProtocol(endpoint.Protocol) {
		return endpoint, errors.New("invalid_model_protocol")
	}
	if p.Name != nil {
		endpoint.Name = strings.TrimSpace(*p.Name)
	}
	if p.BaseURL != nil {
		candidate := strings.TrimRight(strings.TrimSpace(*p.BaseURL), "/")
		oldURL, _ := url.Parse(endpoint.BaseURL)
		newURL, _ := url.Parse(candidate)
		if endpoint.BaseURL != "" && p.APIKey == nil && newURL != nil && oldURL != nil &&
			(!strings.EqualFold(newURL.Host, oldURL.Host) || newURL.Scheme != oldURL.Scheme) {
			return endpoint, errors.New("api_key_required_for_new_origin")
		}
		endpoint.BaseURL = candidate
	}
	if p.APIKey != nil {
		endpoint.APIKey = strings.TrimSpace(*p.APIKey)
	}
	if p.Models != nil {
		endpoint.Models = *p.Models
	}
	parsed, parseErr := url.Parse(endpoint.BaseURL)
	if parseErr != nil || parsed == nil || strings.HasSuffix(parsed.Path, "/messages") || strings.HasSuffix(parsed.Path, "/responses") || strings.HasSuffix(parsed.Path, "/chat/completions") {
		return endpoint, errors.New("model_base_url_required")
	}
	if endpoint.Name == "" || len(endpoint.Name) > 128 || len(endpoint.BaseURL) > 2048 ||
		len(endpoint.APIKey) > 4096 || strings.ContainsAny(endpoint.APIKey, "\r\n\x00") ||
		len(endpoint.Models) == 0 || len(endpoint.Models) > 100 {
		return endpoint, errors.New("invalid_model_endpoint")
	}
	seen := make(map[string]bool, len(endpoint.Models))
	for _, model := range endpoint.Models {
		if len(model) > 256 || strings.TrimSpace(model) != model || strings.ContainsAny(model, "\r\n\x00") ||
			config.ValidateModel(endpoint.APIKey, endpoint.BaseURL, model) != nil || seen[model] {
			return endpoint, errors.New("invalid_model_endpoint")
		}
		seen[model] = true
	}
	return endpoint, nil
}

func modelInput(w http.ResponseWriter, r *http.Request, input any) bool {
	if err := decodeJSON(http.MaxBytesReader(w, r.Body, 64<<10), input); err != nil {
		httpError(w, http.StatusBadRequest, "invalid_model_settings")
		return false
	}
	return true
}
