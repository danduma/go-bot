// Package modelsettings defines runtime model catalogs and session selections.
package modelsettings

import (
	"errors"
	"slices"
)

var ErrUnconfigured = errors.New("model_unconfigured")
var ErrUnavailable = errors.New("model_unavailable")

type Selection struct {
	EndpointID string `json:"endpointId"`
	ModelID    string `json:"modelId"`
	// ReasoningEffort overrides the endpoint default for one chat.
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

// ValidReasoningEffort accepts an empty value as "use the default".
func ValidReasoningEffort(value string) bool {
	return slices.Contains([]string{"", "low", "medium", "high", "xhigh"}, value)
}

// Protocol belongs to an endpoint, independently of its model IDs.
const (
	Responses         = "responses"
	AnthropicMessages = "anthropic_messages"
)

func NormalizeProtocol(value string) string {
	if value == "" {
		return Responses
	}
	return value
}

func ValidProtocol(value string) bool {
	value = NormalizeProtocol(value)
	return value == Responses || value == AnthropicMessages
}

const APIKeyAuth = "api-key"
const OAuthAuth = "oauth"
const OpenAIProvider = "openai-chatgpt"

type Endpoint struct {
	AuthType                    string   `json:"authType,omitempty"`
	Provider                    string   `json:"provider,omitempty"`
	CredentialKey               string   `json:"-"`
	ConnectionStatus            string   `json:"-"`
	AccountLabel                string   `json:"-"`
	PlanUsageNoticeAcknowledged bool     `json:"-"`
	Protocol                    string   `json:"protocol"`
	Name                        string   `json:"name"`
	BaseURL                     string   `json:"baseUrl"`
	APIKey                      string   `json:"apiKey"`
	Models                      []string `json:"models"`
	ReasoningEffort             string   `json:"reasoningEffort,omitempty"`
}

type Catalog struct {
	DefaultEndpointID string              `json:"defaultEndpointId"`
	Endpoints         map[string]Endpoint `json:"endpoints"`
}

func (c Catalog) Default() Selection {
	endpoint := c.Endpoints[c.DefaultEndpointID]
	if len(endpoint.Models) == 0 {
		return Selection{}
	}
	return Selection{EndpointID: c.DefaultEndpointID, ModelID: endpoint.Models[0]}
}

// Effort returns the chat override, then the endpoint default. An empty result
// leaves the deployment default to the model client.
func (c Catalog) Effort(selection Selection) string {
	if selection.ReasoningEffort != "" {
		return selection.ReasoningEffort
	}
	return c.Endpoints[selection.EndpointID].ReasoningEffort
}

func (c Catalog) Resolve(selection Selection) (Endpoint, error) {
	if selection == (Selection{}) {
		return Endpoint{}, ErrUnconfigured
	}
	endpoint, ok := c.Endpoints[selection.EndpointID]
	if !ok || !ValidProtocol(endpoint.Protocol) || endpoint.BaseURL == "" || !endpoint.Authenticated() || !slices.Contains(endpoint.Models, selection.ModelID) {
		return Endpoint{}, ErrUnavailable
	}
	return endpoint, nil
}

type Snapshot struct {
	Catalog  Catalog              `json:"catalog"`
	Sessions map[string]Selection `json:"sessions"`
}

func (e Endpoint) Authenticated() bool {
	if e.AuthType == OAuthAuth {
		return e.Provider == OpenAIProvider && e.ConnectionStatus == "connected"
	}
	return (e.AuthType == "" || e.AuthType == APIKeyAuth) && e.APIKey != ""
}

func NormalizeAuthType(value string) string {
	if value == "" {
		return APIKeyAuth
	}
	return value
}
