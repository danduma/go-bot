package accountsettings

import (
	"context"
	"github.com/google/uuid"
	"go-bot/internal/modelauth"
	"go-bot/internal/modelsettings"
	"go-bot/internal/providersettings"
)

// ModelSnapshot resolves secrets only for runtime/API processing, never for
// persistence or public responses.
func (s *Store) ModelSnapshot() modelsettings.Snapshot { return s.models(s.Snapshot()) }
func (s *Store) models(d Data) modelsettings.Snapshot {
	c := modelsettings.Catalog{DefaultEndpointID: d.Models.DefaultEndpointID, Endpoints: map[string]modelsettings.Endpoint{}}
	for id, e := range d.Models.Endpoints {
		entry := modelsettings.Endpoint{Protocol: e.Protocol, Name: e.Name, BaseURL: e.BaseURL, Models: e.Models, AuthType: modelsettings.NormalizeAuthType(e.AuthType), Provider: e.Provider, CredentialKey: e.CredentialKey, PlanUsageNoticeAcknowledged: e.PlanUsageNoticeAcknowledged, ReasoningEffort: e.ReasoningEffort}
		if e.AuthType == modelsettings.OAuthAuth {
			record, err := s.credentials.ReadRecord(e.CredentialKey)
			grant, parseErr := modelauth.Decode(record)
			entry.ConnectionStatus = "reauthorization_required"
			if err == nil && parseErr == nil {
				entry.ConnectionStatus, entry.AccountLabel = grant.Status(), grant.Label()
			}
		} else {
			entry.APIKey = s.secret(e.CredentialKey)
		}
		c.Endpoints[id] = entry
	}
	defaultSoleChatGPTConnection(&c)
	return modelsettings.Snapshot{Catalog: c, Sessions: d.SessionModels}
}

// Authorization updates credentials independently of the account document.
// Resolve the sole usable ChatGPT connection on reads as well as model edits,
// so setup works in either order and never depends on acknowledging a notice.
func defaultSoleChatGPTConnection(c *modelsettings.Catalog) {
	if c.DefaultEndpointID != "" || len(c.Endpoints) != 1 {
		return
	}
	for id, endpoint := range c.Endpoints {
		if endpoint.AuthType != modelsettings.OAuthAuth || len(endpoint.Models) == 0 {
			return
		}
		if _, err := c.Resolve(modelsettings.Selection{EndpointID: id, ModelID: endpoint.Models[0]}); err == nil {
			c.DefaultEndpointID = id
		}
	}
}

// ChangeModels executes a catalog/selection mutation against the latest data.
func (s *Store) ChangeModels(ctx context.Context, fn func(*modelsettings.Snapshot) error) error {
	return s.mutate(ctx, func(d *Data) ([]string, error) {
		state := s.models(*d)
		if err := fn(&state); err != nil {
			return nil, err
		}
		defaultSoleChatGPTConnection(&state.Catalog)
		next := Models{OAuthHostID: d.Models.OAuthHostID, DefaultEndpointID: state.Catalog.DefaultEndpointID, Endpoints: map[string]Endpoint{}}
		var obsolete []string
		for id, e := range state.Catalog.Endpoints {
			old := d.Models.Endpoints[id]
			key := old.CredentialKey
			if e.AuthType == modelsettings.OAuthAuth {
				if key == "" {
					key = "model/oauth-" + id
				}
				if next.OAuthHostID == "" {
					next.OAuthHostID = "urn:uuid:" + uuid.NewString()
				}
			} else if e.APIKey != s.secret(key) {
				var err error
				key, err = s.newSecret(ctx, "model", e.APIKey)
				if err != nil {
					return nil, err
				}
				obsolete = append(obsolete, old.CredentialKey)
			}
			next.Endpoints[id] = Endpoint{Protocol: e.Protocol, Name: e.Name, BaseURL: e.BaseURL, Models: e.Models, CredentialKey: key, AuthType: e.AuthType, Provider: e.Provider, PlanUsageNoticeAcknowledged: e.PlanUsageNoticeAcknowledged, ReasoningEffort: e.ReasoningEffort}
		}
		for id, old := range d.Models.Endpoints {
			if _, ok := next.Endpoints[id]; !ok {
				obsolete = append(obsolete, old.CredentialKey)
			}
		}
		d.Models, d.SessionModels = next, state.Sessions
		return obsolete, nil
	})
}

func (s *Store) ProviderSettings(image bool) providersettings.Settings {
	return s.provider(s.Snapshot(), image)
}
func (s *Store) provider(d Data, image bool) providersettings.Settings {
	p := d.WebSearch
	if image {
		p = d.ImageGeneration
	}
	out := providersettings.Settings{Provider: p.Provider, Entries: map[string]providersettings.Credential{}}
	for id, e := range p.Entries {
		out.Entries[id] = providersettings.Credential{Model: e.Model, APIKey: s.secret(e.CredentialKey)}
	}
	return out
}
func (s *Store) ChangeProvider(ctx context.Context, image bool, fn func(*providersettings.Settings) error) error {
	return s.mutate(ctx, func(d *Data) ([]string, error) {
		state := s.provider(*d, image)
		if err := fn(&state); err != nil {
			return nil, err
		}
		p := &d.WebSearch
		namespace := "web-search"
		if image {
			p = &d.ImageGeneration
			namespace = "image-generation"
		}
		next := Provider{Provider: state.Provider, Entries: map[string]ProviderEntry{}}
		var obsolete []string
		for id, e := range state.Entries {
			old := p.Entries[id]
			key := old.CredentialKey
			if e.APIKey != s.secret(key) {
				var err error
				key, err = s.newSecret(ctx, namespace, e.APIKey)
				if err != nil {
					return nil, err
				}
				obsolete = append(obsolete, old.CredentialKey)
			}
			next.Entries[id] = ProviderEntry{Model: e.Model, CredentialKey: key}
		}
		for id, old := range p.Entries {
			if _, ok := next.Entries[id]; !ok {
				obsolete = append(obsolete, old.CredentialKey)
			}
		}
		*p = next
		return obsolete, nil
	})
}
