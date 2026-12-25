// Package modelauth owns built-in model authorization and request-time renewal.
package modelauth

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"kami/internal/credentials"
	"kami/thirdparty/openaioauth"
)

const Provider = "openai-chatgpt"

type Grant struct {
	Provider     string    `json:"provider"`
	Issuer       string    `json:"issuer"`
	ClientID     string    `json:"clientId"`
	Subject      string    `json:"subject"`
	Email        string    `json:"email,omitempty"`
	AccessToken  string    `json:"accessToken,omitempty"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	IDToken      string    `json:"idToken,omitempty"`
	TokenType    string    `json:"tokenType,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitzero"`
	Scopes       []string  `json:"scopes,omitempty"`
	SignedOut    bool      `json:"signedOut,omitempty"` // by the owner, and not by OpenAI
}

func Decode(record *credentials.Record) (Grant, error) {
	var g Grant
	if record == nil {
		return g, nil
	}
	if record.Kind != "grant" || json.Unmarshal(record.Payload, &g) != nil || g.Provider != Provider || g.Issuer == "" || g.ClientID == "" || g.ClientID == "dynamic_agent_client" || g.Subject == "" {
		return Grant{}, errors.New("Stored ChatGPT authorization is unavailable. Sign in again.")
	}
	return g, nil
}
func (g Grant) Record() *credentials.Record {
	b, _ := json.Marshal(g)
	return &credentials.Record{Kind: "grant", Payload: b}
}
func (g Grant) WithoutTokens() Grant {
	g.AccessToken = ""
	g.RefreshToken = ""
	g.IDToken = ""
	g.TokenType = ""
	g.ExpiresAt = time.Time{}
	g.Scopes = nil
	return g
}
func (g Grant) Status() string {
	if g.ClientID == "" {
		return "not_connected"
	}
	if g.AccessToken == "" || (!g.ExpiresAt.After(time.Now()) && g.RefreshToken == "") {
		return "reauthorization_required"
	}
	if !slices.Contains(g.Scopes, openaioauth.PlanScope) || !slices.Contains(g.Scopes, "resource.invoke") {
		return "permission_required"
	}
	return "connected"
}
func (g Grant) Label() string {
	if g.ClientID == "" {
		return ""
	}
	label := g.Email
	if label == "" {
		label = "ChatGPT"
	}
	id := g.ClientID
	if len(id) > 8 {
		id = id[len(id)-8:]
	}
	if id != "" {
		label += " · " + id
	}
	return label
}
func (s *Manager) Grant(key string) (Grant, error) {
	r, e := s.store.ReadRecord(key)
	if e != nil {
		return Grant{}, e
	}
	return Decode(r)
}
func (s *Manager) Disconnect(ctx context.Context, key string) error {
	_, err := s.store.ModifyRecord(ctx, key, func(r *credentials.Record) (*credentials.Record, error) {
		g, e := Decode(r)
		if e != nil {
			return nil, e
		}
		if g.ClientID == "" {
			return nil, nil
		}
		g = g.WithoutTokens()
		g.SignedOut = true
		return g.Record(), nil
	})
	return err
}
