package host

import (
	"context"

	"errors"

	"reflect"
	"sync"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/internal/accountsettings"

	"kami/internal/modelauth"
	"kami/internal/modelsettings"
	"kami/providers/model/mainmodel"
	"kami/thirdparty/llm"
)

type hostModels struct {
	mu       sync.RWMutex
	snapshot modelsettings.Snapshot
	base     mainmodel.Model
	account  *accountsettings.Store
	oauth    *modelauth.Manager
	scores   modelScores
}

func (m *hostModels) defaultModel() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot.Catalog.Default().ModelID
}

func (m *hostModels) route(sessionID string) (agent.TurnModel, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	choice := m.snapshot.Sessions[sessionID]
	route := agent.ModelRoute{Provider: choice.EndpointID, Model: choice.ModelID, ReasoningEffort: m.snapshot.Catalog.Effort(choice)}
	model, err := m.selectedLocked(route)
	if err != nil {
		return agent.TurnModel{}, err
	}
	return agent.TurnModel{Model: model, Route: route}, nil
}

// The background Agent follows the main conversation's selection.
// Only a genuinely absent selection can use the valid account default; a
// removed endpoint or model must not silently switch to something else.
func (m *hostModels) backgroundRoute(mainID string) (agent.TurnModel, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	choice, exists := m.snapshot.Sessions[mainID]
	if !exists {
		choice = m.frontChoice(m.snapshot.Catalog)
	}
	return m.turnModelLocked(choice)
}

// checkerRoute is the model that checks the answers of a chat.
func (m *hostModels) checkerRoute(chat string) (agent.TurnModel, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.turnModelLocked(m.checkerChoice(chat))
}

func (m *hostModels) turnModelLocked(choice modelsettings.Selection) (agent.TurnModel, error) {
	route := agent.ModelRoute{Provider: choice.EndpointID, Model: choice.ModelID, ReasoningEffort: m.snapshot.Catalog.Effort(choice)}
	model, err := m.selectedLocked(route)
	return agent.TurnModel{Model: model, Route: route}, err
}

func (m *hostModels) selected(_ context.Context, route agent.ModelRoute) (agent.Model, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.selectedLocked(route)
}

func (m *hostModels) selectedLocked(route agent.ModelRoute) (agent.Model, error) {
	endpoint, err := m.snapshot.Catalog.Resolve(modelsettings.Selection{EndpointID: route.Provider, ModelID: route.Model})
	if err != nil {
		return nil, err
	}
	model := m.base
	model.Config = mainmodel.Config{
		Default: route,
		Endpoints: map[string]mainmodel.Endpoint{route.Provider: {
			BaseURL: endpoint.BaseURL, APIKey: endpoint.APIKey, ChatGPTPlan: endpoint.AuthType == modelsettings.OAuthAuth && endpoint.Provider == modelsettings.OpenAIProvider, Protocol: llm.Protocol(modelsettings.NormalizeProtocol(endpoint.Protocol)),
		}},
	}
	if endpoint.AuthType == modelsettings.OAuthAuth {
		if m.oauth == nil {
			return nil, errors.New("ChatGPT authorization is unavailable")
		}
		model.Transport = m.oauth.Transport(model.Transport, endpoint.CredentialKey)
	}
	return model, nil
}

func (m *hostModels) defaultProtocol() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return modelsettings.NormalizeProtocol(m.snapshot.Catalog.Endpoints[m.snapshot.Catalog.DefaultEndpointID].Protocol)
}

// reserve persists ordinary and scheduled sessions in the same account map.
func (m *hostModels) reserve(sessionID string) error {
	if uuid.Validate(sessionID) != nil {
		return errors.New("invalid session ID")
	}
	// Readiness probes must not rewrite settings or wake every session on each
	// poll. Existing selections are validated, never replaced by a new default.
	current := m.account.ModelSnapshot()
	if choice, exists := current.Sessions[sessionID]; exists {
		_, err := current.Catalog.Resolve(choice)
		return err
	}
	return m.account.ChangeModels(context.Background(), func(state *modelsettings.Snapshot) error {
		choice, exists := state.Sessions[sessionID]
		if !exists {
			choice = m.frontChoice(state.Catalog)
		}
		if _, err := state.Catalog.Resolve(choice); err != nil {
			return err
		}
		if state.Sessions == nil {
			state.Sessions = map[string]modelsettings.Selection{}
		}
		state.Sessions[sessionID] = choice
		return nil
	})
}
func (m *hostModels) refresh() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.account.ModelSnapshot()
	changed := !reflect.DeepEqual(next, m.snapshot)
	m.snapshot = next
	return changed
}

func (m *hostModels) resolver(sessionID string) func(context.Context) (agent.TurnModel, error) {
	return func(context.Context) (agent.TurnModel, error) { return m.route(sessionID) }
}

// forget removes selections for deleted native sessions without touching the
// account's model catalog or other live sessions.
func (m *hostModels) forget(ctx context.Context, ids []string) error {
	return m.account.ChangeModels(ctx, func(state *modelsettings.Snapshot) error {
		for _, id := range ids {
			delete(state.Sessions, id)
		}
		return nil
	})
}
