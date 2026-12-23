package host

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"kami/internal/authorization"
	"kami/internal/modelsettings"
)

func (h *hostAccountHTTP) modelOAuthHTTP(w http.ResponseWriter, r *http.Request) bool {
	if h.oauth == nil || h.modelSurface == nil {
		return false
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1/settings/models/")
	// Register only configured model flows; plugin lifecycle is independent.
	data := h.store.Snapshot()
	for _, endpoint := range data.Models.Endpoints {
		if endpoint.AuthType == modelsettings.OAuthAuth {
			if err := h.oauth.EnsureFlow(endpoint.CredentialKey, data.Models.OAuthHostID); err != nil {
				settingsError(w, 503, "model_authorization_unavailable")
				return true
			}
		}
	}
	method := ""
	input := map[string]any{}
	if path == "authorization" && r.Method == http.MethodGet {
		method = "list"
	}
	if strings.HasPrefix(path, "authorization/") {
		id, action, _ := strings.Cut(strings.TrimPrefix(path, "authorization/"), "/")
		input["id"] = id
		switch {
		case action == "" && r.Method == http.MethodGet:
			method = "get"
		case action == "answer" && r.Method == http.MethodPost:
			var answer struct {
				PromptID string  `json:"promptId"`
				Answer   *string `json:"answer"`
				Decline  bool    `json:"decline"`
			}
			if !settingsInput(w, r, &answer) {
				return true
			}
			input["promptId"], input["answer"], input["decline"] = answer.PromptID, answer.Answer, answer.Decline
			method = "answer"
		case (action == "cancel" && r.Method == http.MethodPost) || (action == "" && r.Method == http.MethodDelete):
			method = "cancel"
		default:
			settingsError(w, 404, "model_authorization_not_found")
			return true
		}
	}
	if strings.HasPrefix(path, "endpoints/") {
		id, action, _ := strings.Cut(strings.TrimPrefix(path, "endpoints/"), "/")
		endpoint, found := data.Models.Endpoints[id]
		if action == "" && r.Method == http.MethodDelete && found && endpoint.AuthType == modelsettings.OAuthAuth {
			if err := h.oauth.Remove(r.Context(), endpoint.CredentialKey); err != nil {
				settingsError(w, 409, "model_authorization_busy")
				return true
			}
			return false
		}
		if action == "authorization" || action == "disconnect" || action == "available-models" {
			if uuid.Validate(id) != nil || !found || endpoint.AuthType != modelsettings.OAuthAuth {
				settingsError(w, 404, "model_endpoint_not_found")
				return true
			}
			input["key"] = endpoint.CredentialKey
			switch {
			case action == "authorization" && r.Method == http.MethodPost:
				method = "start"
				input["method"] = "chatgpt"
			case action == "authorization" && r.Method == http.MethodDelete:
				method = "cancelKey"
			case action == "disconnect" && r.Method == http.MethodPost:
				method = "disconnect"
			case action == "available-models" && r.Method == http.MethodGet:
				models, err := h.oauth.Models(r.Context(), endpoint.CredentialKey)
				if err != nil {
					settingsError(w, 422, err.Error())
				} else {
					settingsJSON(w, 200, map[string]any{"models": models})
				}
				return true
			default:
				settingsError(w, 405, "method_not_allowed")
				return true
			}
		}
	}
	if method == "" {
		return false
	}
	raw, _ := json.Marshal(input)
	result, err := h.modelSurface.Handle(r.Context(), method, raw)
	if err != nil {
		code := 422
		var detail *authorization.Error
		if errors.As(err, &detail) {
			switch detail.Code {
			case "NO_FLOW", "AUTHORIZATION_NOT_FOUND", "PROMPT_NOT_FOUND":
				code = 404
			case "ALREADY_IN_FLIGHT", "AUTHORIZATION_BUSY":
				code = 409
			}
		}
		settingsError(w, code, err.Error())
		return true
	}
	// Public handles use endpoint IDs, never internal credential references.
	switch value := result.(type) {
	case authorization.View:
		value.Key = strings.TrimPrefix(value.Key, "model/oauth-")
		result = value
	case []authorization.EntryView:
		for i := range value {
			value[i].Key = strings.TrimPrefix(value[i].Key, "model/oauth-")
		}
		result = value
	}
	status := 200
	if method == "start" {
		status = 202
	}
	settingsJSON(w, status, result)
	return true
}
