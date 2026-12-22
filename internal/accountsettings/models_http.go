package accountsettings

import (
	"errors"
	"github.com/google/uuid"
	"go-bot/internal/modelsettings"
	"go-bot/thirdparty/llm"
	"net/http"
	"strings"
)

func (s *Store) ModelsHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, settingsPath)
	if path == "" && r.Method == http.MethodGet {
		c := s.ModelSnapshot().Catalog
		endpoints := map[string]publicEndpoint{}
		for id, e := range c.Endpoints {
			endpoints[id] = publicEndpoint{Protocol: modelsettings.NormalizeProtocol(e.Protocol), Name: e.Name, BaseURL: e.BaseURL, HasAPIKey: e.APIKey != "", Models: e.Models, AuthType: e.AuthType, Provider: e.Provider, ConnectionStatus: e.ConnectionStatus, AccountLabel: e.AccountLabel, PlanUsageNoticeAcknowledged: e.PlanUsageNoticeAcknowledged, ReasoningEffort: e.ReasoningEffort}
		}
		writeJSON(w, 200, map[string]any{"defaultEndpointId": c.DefaultEndpointID, "endpoints": endpoints, "defaultReasoningEffort": llm.DefaultReasoningEffort()})
		return
	}
	var patch endpointPatch
	var defaultID string
	var endpointID string
	code := 200
	switch {
	case path == "/endpoints" && r.Method == http.MethodPost:
		if !modelInput(w, r, &patch) {
			return
		}
		endpointID = uuid.NewString()
		code = 201
	case path == "/default" && r.Method == http.MethodPut:
		var input struct {
			EndpointID string `json:"endpointId"`
		}
		if !modelInput(w, r, &input) {
			return
		}
		defaultID = input.EndpointID
	case strings.HasPrefix(path, "/endpoints/") && (r.Method == http.MethodPatch || r.Method == http.MethodDelete):
		endpointID = strings.TrimPrefix(path, "/endpoints/")
		if r.Method == http.MethodPatch && !modelInput(w, r, &patch) {
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	status := 503
	reason := "model_settings_write_failed"
	err := s.ChangeModels(r.Context(), func(state *modelsettings.Snapshot) error {
		c := &state.Catalog
		if c.Endpoints == nil {
			c.Endpoints = map[string]modelsettings.Endpoint{}
		}
		if path == "/default" {
			if _, ok := c.Endpoints[defaultID]; defaultID != "" && !ok {
				status = 400
				reason = "model_unavailable"
				return errors.New(reason)
			}
			c.DefaultEndpointID = defaultID
			return nil
		}
		e, exists := c.Endpoints[endpointID]
		if code != 201 && !exists {
			status = 404
			reason = "model_unavailable"
			return errors.New(reason)
		}
		if r.Method == http.MethodDelete {
			delete(c.Endpoints, endpointID)
			if c.DefaultEndpointID == endpointID {
				c.DefaultEndpointID = ""
			}
			return nil
		}
		next, err := patch.apply(e)
		if err != nil {
			status = 400
			reason = err.Error()
			return err
		}
		if code == 201 && len(c.Endpoints) == 0 && next.AuthType != modelsettings.OAuthAuth {
			c.DefaultEndpointID = endpointID
		}
		c.Endpoints[endpointID] = next
		return nil
	})
	if err != nil {
		httpError(w, status, reason)
		return
	}
	if code != 201 {
		endpointID = ""
	}
	writeJSON(w, code, map[string]string{"status": "ready", "endpointId": endpointID})
}

// Session ownership/existence is checked by the Host before this handler.
func (s *Store) SessionModelHTTP(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		state := s.ModelSnapshot()
		writeJSON(w, 200, modelView(state.Catalog, state.Sessions[id]))
	case http.MethodPut:
		var choice modelsettings.Selection
		if !modelInput(w, r, &choice) {
			return
		}
		if !modelsettings.ValidReasoningEffort(choice.ReasoningEffort) {
			httpError(w, 400, "invalid_reasoning_effort")
			return
		}
		status := 503
		reason := "model_settings_write_failed"
		err := s.ChangeModels(r.Context(), func(state *modelsettings.Snapshot) error {
			if _, err := state.Catalog.Resolve(choice); err != nil {
				status = 409
				reason = err.Error()
				return err
			}
			if state.Sessions == nil {
				state.Sessions = map[string]modelsettings.Selection{}
			}
			state.Sessions[id] = choice
			return nil
		})
		if err != nil {
			httpError(w, status, reason)
			return
		}
		writeJSON(w, 200, modelView(s.ModelSnapshot().Catalog, choice))
	default:
		w.WriteHeader(405)
	}
}
