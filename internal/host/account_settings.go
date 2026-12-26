package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"kami/internal/accountsettings"
	"kami/internal/authorization"
	"kami/internal/credentials"
	"kami/internal/hostruntime"
	"kami/internal/modelauth"
	"kami/internal/modelsettings"
	"kami/internal/topics"
	"kami/plugin"
)

func openAccountSettings(ctx context.Context, home, userID string, secrets *credentials.Store) (*accountsettings.Store, bool, error) {
	path := filepath.Join(home, "storages", accountsettings.Filename)
	store, err := accountsettings.Open(path, userID, secrets)
	if !errors.Is(err, os.ErrNotExist) {
		return store, false, err
	}
	// A missing settings file on an existing data volume is not a new user.
	for _, dir := range []string{"sessions", "apps", "storages"} {
		found := false
		err := filepath.WalkDir(filepath.Join(home, dir), func(_ string, e fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !e.IsDir() {
				found = true
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			return nil, false, err
		}
		if found {
			return nil, false, errors.New("account settings missing on existing volume; migrate settings or restore backup")
		}
	}
	store, err = accountsettings.Create(path, accountsettings.New(userID, plugin.Settings{}.Clone()), secrets)
	return store, err == nil, err
}

type hostAccountHTTP struct {
	topics        *topics.Service
	apps          *appChats
	oauth         *modelauth.Manager
	modelSurface  *authorization.Surface
	store         *accountsettings.Store
	native        *hostruntime.NativeHost
	models        *hostModels
	background    *backgroundService
	base          http.Handler
	applyProvider func(bool) error
}

func settingsJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func settingsError(w http.ResponseWriter, code int, reason string) {
	settingsJSON(w, code, map[string]string{"error": reason})
}
func settingsInput(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || !errors.Is(d.Decode(new(any)), io.EOF) {
		settingsError(w, 400, "invalid_settings")
		return false
	}
	return true
}

func (h *hostAccountHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/v1/settings/models" || strings.HasPrefix(path, "/v1/settings/models/"):
		if h.modelOAuthHTTP(w, r) {
			return
		}
		h.store.ModelsHTTP(w, r)
		return
	case path == "/v1/settings/web-search":
		h.store.ProviderHTTP(w, r, false, func() error { return h.applyProvider(false) })
		return
	case path == "/v1/settings/image-generation":
		h.store.ProviderHTTP(w, r, true, func() error { return h.applyProvider(true) })
		return
	case path == "/v1/settings/proactive":
		h.proactiveHTTP(w, r)
		return
	case path == "/internal/host/sessions/main" && r.Method == http.MethodPost:
		var input struct {
			Locale string `json:"locale"`
		}
		if !settingsInput(w, r, &input) {
			return
		}
		id := h.store.Snapshot().MainSessionID
		if err := h.native.EnsureMainSession(r.Context(), id, input.Locale); err != nil {
			settingsError(w, 503, "main_session_unavailable")
			return
		}
		settingsJSON(w, 200, map[string]string{"mainSessionId": id})
		return
	case path == "/v1/sessions" && r.Method == http.MethodPost:
		var input struct {
			WorkspaceSessionID string `json:"workspaceSessionId"`
			Topic              string `json:"topic"`
		}
		if r.Body != nil {
			d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
			d.DisallowUnknownFields()
			err := d.Decode(&input)
			if err != nil && !errors.Is(err, io.EOF) {
				settingsError(w, 400, "invalid_workspace_session")
				return
			}
			if err == nil && !errors.Is(d.Decode(new(any)), io.EOF) {
				settingsError(w, 400, "invalid_workspace_session")
				return
			}
		}
		if input.WorkspaceSessionID != "" && uuid.Validate(input.WorkspaceSessionID) != nil {
			settingsError(w, 400, "invalid_workspace_session")
			return
		}
		id := uuid.NewString()
		if err := h.models.reserve(id); err != nil {
			settingsError(w, 409, "model_default_required")
			return
		}
		body, _ := json.Marshal(map[string]string{"sessionId": id, "workspaceSessionId": input.WorkspaceSessionID, "topic": input.Topic})
		r = r.Clone(r.Context())
		urlCopy := *r.URL
		r.URL = &urlCopy
		r.URL.Path = "/internal/host/sessions"
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		h.base.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(path, "/v1/sessions/") {
		id, action, _ := strings.Cut(strings.TrimPrefix(path, "/v1/sessions/"), "/")
		if action == "model" || (action == "messages" && r.Method == http.MethodPost) {
			if uuid.Validate(id) != nil {
				http.NotFound(w, r)
				return
			}
			if _, err := h.native.ReadSessionHeader(r.Context(), id); errors.Is(err, os.ErrNotExist) {
				http.NotFound(w, r)
				return
			} else if err != nil {
				settingsError(w, 503, "session_unavailable")
				return
			}
			if archived, err := h.native.Archived(id); err != nil {
				settingsError(w, 503, "session_unavailable")
				return
			} else if archived {
				http.NotFound(w, r)
				return
			}
			if action == "model" {
				h.store.SessionModelHTTP(w, r, id)
				return
			}
			state := h.store.ModelSnapshot()
			choice, exists := state.Sessions[id]
			_, isTopicChat := primaryTopic(h.topics, id)
			isAppChat := false
			if h.apps != nil {
				_, isAppChat = h.apps.of(id)
			}
			if !exists && (id == h.store.Snapshot().MainSessionID || isTopicChat || isAppChat) {
				if err := h.models.reserve(id); err != nil {
					settingsError(w, 409, err.Error())
					return
				}
				choice = h.store.ModelSnapshot().Sessions[id]
			}
			if _, err := h.store.ModelSnapshot().Catalog.Resolve(choice); err != nil {
				settingsError(w, 409, err.Error())
				return
			}
		}
	}
	h.base.ServeHTTP(w, r)
}

func (h *hostAccountHTTP) proactiveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if !settingsInput(w, r, &input) {
			return
		}
		if input.Enabled == nil {
			settingsError(w, 400, "invalid_proactive_settings")
			return
		}
		if *input.Enabled {
			if _, err := h.models.backgroundRoute(h.store.Snapshot().MainSessionID); err != nil {
				code := "model_selection_unavailable"
				if errors.Is(err, modelsettings.ErrUnconfigured) {
					code = "model_not_configured"
				}
				settingsError(w, 409, code)
				return
			}
		}
		if err := h.store.Update(r.Context(), func(d *accountsettings.Data) error { d.Proactive.Enabled = *input.Enabled; return nil }); err != nil {
			settingsError(w, 503, "proactive_settings_unavailable")
			return
		}
		if err := h.background.mainReady(r.Context(), h.store.Snapshot().MainSessionID); err != nil {
			settingsError(w, 503, settingsSavedHostApplyFailed)
			return
		}
	default:
		w.WriteHeader(405)
		return
	}
	status := h.background.service.Status()
	status.Enabled = h.store.Snapshot().Proactive.Enabled
	settingsJSON(w, 200, status)
}
