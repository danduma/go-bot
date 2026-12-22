package controller

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"go-bot/internal/clientlocale"
	proactive "go-bot/internal/proactivesettings"
	mcpconfig "go-bot/mcp"
	"go-bot/plugin"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

const UserHeader = "X-User-ID"

const hostFilesPath = "/v1/host/files"
const hostStorageHeader = "X-Harness-Storage"
const hostStorageSourceHeader = "X-Harness-Storage-Source"

func decodeJSON(reader io.Reader, value any) error {
	dec := json.NewDecoder(reader)
	if err := dec.Decode(value); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func httpError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (m *Manager) Handler() http.Handler {
	return m.HandlerWithWeb(WebOptions{})
}

func (m *Manager) HandlerWithWeb(web WebOptions) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The provider redirects without an account header and from another
		// origin. Only this exact GET callback uses its one-time Host state;
		// ordinary APIs use the same routing as other clients.
		if strings.HasPrefix(r.URL.Path, mcpconfig.OAuthCallbackPath) {
			m.mcpOAuthCallbackHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, plugin.AuthorizationCallbackPath) {
			m.pluginAuthorizationCallbackHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Add("Vary", "Access-Control-Request-Headers")
			allowHeaders := r.Header.Get("Access-Control-Request-Headers")
			if allowHeaders == "" {
				allowHeaders = "*"
			}
			w.Header().Set("Access-Control-Allow-Headers", allowHeaders)
			if r.URL.Path == hostFilesPath {
				w.Header().Set("Access-Control-Expose-Headers", hostStorageHeader+", "+hostStorageSourceHeader)
			}
			w.Header().Set("Cache-Control", "no-store")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if m.forwardPluginAsset(w, r) {
			return
		}
		if serveWeb(w, r, web.Files) {
			return
		}
		if r.URL.Path == "/v1/accounts" && r.Method == http.MethodPost {
			m.createAccountHTTP(w, r)
			return
		}
		isHost := r.URL.Path == "/v1/host" || strings.HasPrefix(r.URL.Path, "/v1/host/") || strings.HasPrefix(r.URL.Path, "/v1/hosts/")
		isSession := r.URL.Path == "/v1/attachments" || strings.HasPrefix(r.URL.Path, "/v1/attachments/") || r.URL.Path == "/v1/spaces" || strings.HasPrefix(r.URL.Path, "/v1/spaces/") || r.URL.Path == "/v1/teams" || strings.HasPrefix(r.URL.Path, "/v1/teams/") || r.URL.Path == "/v1/board" || strings.HasPrefix(r.URL.Path, "/v1/board/") || r.URL.Path == "/v1/capabilities" || r.URL.Path == "/v1/sessions" || strings.HasPrefix(r.URL.Path, "/v1/sessions/")
		isPlugins := r.URL.Path == plugin.SettingsPath || strings.HasPrefix(r.URL.Path, plugin.SettingsPath+"/")
		isSettings := isPlugins || r.URL.Path == settingsPath || strings.HasPrefix(r.URL.Path, settingsPath+"/") || r.URL.Path == webSearchSettingsPath || r.URL.Path == imageSettingsPath || r.URL.Path == proactive.SettingsPath
		if !isHost && !isSession && !isSettings && r.URL.Path != "/v1/clients" {
			http.NotFound(w, r)
			return
		}
		id := r.Header.Get(UserHeader)
		if account := applicationFileAccount(r); account != "" {
			if id != "" && id != account {
				httpError(w, http.StatusBadRequest, "conflicting user identifiers")
				return
			}
			id = account
		}

		// Native media elements cannot set X-User-ID. Keep query routing
		// confined to inline session-file reads; it is not an API-wide login.
		if isInlineSessionFile(r) || isInlineSpaceFile(r) || isSpaceMarketAsset(r) || isInlineTeamPresentation(r) || (r.Method == http.MethodGet && (strings.HasPrefix(r.URL.Path, "/v1/attachments/") || strings.HasPrefix(r.URL.Path, "/v1/board/media/"))) {
			queryID := r.URL.Query().Get("userId")
			if id != "" && queryID != "" && id != queryID {
				httpError(w, http.StatusBadRequest, "conflicting user identifiers")
				return
			}
			if id == "" {
				id = queryID
			}
			query := r.URL.Query()
			query.Del("userId")
			r.URL.RawQuery = query.Encode()
		}
		if !userName.MatchString(id) {
			httpError(w, http.StatusBadRequest, "provide a valid X-User-ID")
			return
		}
		// Keep the actual, validated public callback with this request. Invalid
		// or ordinary non-loopback HTTP origins do not enable OAuth, but still
		// support normal Host operations and static credentials.
		redirect, _ := mcpOAuthRedirect(r, r.Header.Get(mcpconfig.ControllerOriginHeader), id)
		r = r.WithContext(withOAuthCallback(r.Context(), redirect))
		switch {
		case r.URL.Path == "/v1/clients":
			m.clientsHTTP(w, r, id)
		case r.URL.Path == plugin.AuthorizationPath || strings.HasPrefix(r.URL.Path, plugin.AuthorizationPath+"/"):
			m.authorizationHTTP(w, r, id)
		case r.URL.Path == mcpconfig.RuntimePath || strings.HasPrefix(r.URL.Path, mcpconfig.RuntimePath+"/"):
			m.mcpHTTP(w, r, id)
		case isPlugins || r.URL.Path == "/v1/host/plugins/runtime/restart":
			m.forward(w, r, id)
		case isHost:
			m.hostHTTP(w, r, id)
		default:
			m.forward(w, r, id)
		}
	})
}

func (m *Manager) createAccountHTTP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		UserID string `json:"userId"`
	}
	if err := decodeJSON(http.MaxBytesReader(w, r.Body, 16<<10), &input); err != nil {
		httpError(w, http.StatusBadRequest, "invalid account request")
		return
	}
	if err := m.CreateAccount(r.Context(), input.UserID); err != nil {
		switch {
		case errors.Is(err, ErrAccountExists):
			httpError(w, http.StatusConflict, "account already exists")
		case errors.Is(err, errInvalidAccount):
			httpError(w, http.StatusBadRequest, err.Error())
		default:
			httpError(w, http.StatusServiceUnavailable, "could not save account")
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"userId": input.UserID})
}

func (m *Manager) hostHTTP(w http.ResponseWriter, r *http.Request, id string) {
	ctx := r.Context()
	var err error
	switch {
	case (r.URL.Path == hostFilesPath && r.Method == http.MethodGet) ||
		(r.URL.Path == "/v1/host/stream" && r.Method == http.MethodGet) ||
		(r.URL.Path == plugin.StreamRequestPath && r.Method == http.MethodPost) ||
		r.URL.Path == "/v1/host/schedules" || strings.HasPrefix(r.URL.Path, "/v1/host/schedules/"):
		m.forward(w, r, id)
		return
	case r.URL.Path == "/v1/host" && r.Method == http.MethodGet:
		var status HostStatus
		status, err = m.Observe(ctx, id)
		if err == nil {
			writeJSON(w, http.StatusOK, status)
			return
		}
	case strings.HasPrefix(r.URL.Path, "/v1/hosts/") && r.Method == http.MethodGet:
		hostID := strings.TrimPrefix(r.URL.Path, "/v1/hosts/")
		var record Account
		record, err = m.Store.Get(ctx, id)
		if err == nil {
			if hostID == "" || record.HostID != hostID {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, http.StatusOK, m.hostStatus(ctx, record))
			return
		}
	case r.URL.Path == "/v1/host/plugins/prepare" && r.Method == http.MethodPost:
		m.preparePluginsHTTP(w, r, id)
		return
	case r.URL.Path == "/v1/host/start" && r.Method == http.MethodPost:
		var input struct {
			WelcomeLocale string `json:"welcomeLocale"`
		}
		if r.Body != nil {
			if decodeErr := decodeJSON(http.MaxBytesReader(w, r.Body, 1024), &input); decodeErr != nil && !errors.Is(decodeErr, io.EOF) {
				httpError(w, 400, "invalid_host_start")
				return
			}
		}
		if input.WelcomeLocale != "" && !clientlocale.Supported(input.WelcomeLocale) {
			httpError(w, 400, "invalid_welcome_locale")
			return
		}
		err = m.Ensure(ctx, id)
		if err == nil {
			record, readErr := m.Store.Get(ctx, id)
			if readErr != nil {
				err = readErr
			} else {
				var main struct {
					MainSessionID string `json:"mainSessionId"`
				}
				code, prepareErr := m.requestHost(ctx, record, http.MethodPost, "/internal/host/sessions/main", map[string]string{"locale": input.WelcomeLocale}, &main)
				if prepareErr != nil || code != http.StatusOK || uuid.Validate(main.MainSessionID) != nil {
					err = errors.New("main_session_unavailable")
				} else {
					writeJSON(w, 200, main)
					return
				}
			}
		}
	case r.URL.Path == "/v1/host/stop" && r.Method == http.MethodPost:
		err = m.Stop(ctx, id)
	case r.URL.Path == "/v1/host/instance" && r.Method == http.MethodDelete:
		err = m.Delete(ctx, id)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrAccountNotFound):
			httpError(w, http.StatusNotFound, "account not found")
		case errors.Is(err, ErrLegacyAccountSettings):
			httpError(w, http.StatusConflict, ErrLegacyAccountSettings.Error())
		case errors.Is(err, context.DeadlineExceeded):
			httpError(w, http.StatusGatewayTimeout, "Host operation could not be confirmed before the deadline")
		default:
			httpError(w, http.StatusServiceUnavailable, "Host operation could not be completed")
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Manager) forward(w http.ResponseWriter, r *http.Request, id string) {
	var identity *ClientIdentity
	if r.Method == http.MethodGet && r.URL.Path == "/v1/host/stream" {
		var err error
		identity, err = clientIdentity(r)
		if err != nil {
			httpError(w, 400, err.Error())
			return
		}
	}
	var stopPresence func()
	defer func() {
		if stopPresence != nil {
			stopPresence()
		}
	}()
	// Wait only for a start or stop of this same account.
	unlock, err := m.accountLocks.lock(r.Context(), id)
	if err != nil {
		return // The client left while waiting.
	}
	record, err := m.Store.Get(r.Context(), id)
	if err == nil {
		err = m.Store.CheckHostStart(r.Context(), id)
	}
	if err == nil && (record.DesiredState != running || record.HostEndpoint == "" || record.HostID == "") {
		err = errHostUnavailable
	}
	unlock()
	if err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			httpError(w, http.StatusNotFound, "account not found")
		} else if errors.Is(err, ErrLegacyAccountSettings) {
			httpError(w, http.StatusConflict, ErrLegacyAccountSettings.Error())
		} else {
			httpError(w, http.StatusServiceUnavailable, "Host is unavailable; reopen the account")
		}
		return
	}
	target, err := url.Parse(record.HostEndpoint)
	if err != nil || target.Scheme != "http" || target.Host == "" {
		httpError(w, http.StatusServiceUnavailable, "invalid Host endpoint")
		return
	}
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.SetURL(target)
			req.Out.Header.Del(UserHeader)
			req.Out.Header.Del(ClientHeader)
			req.Out.Header.Del(mcpconfig.ControllerOriginHeader)
			req.Out.Header.Del(mcpconfig.OAuthCallbackHeader)
			req.Out.Header.Del(plugin.AuthorizationCallbackHeader)
			if redirect := oauthCallbackFromContext(req.In.Context()); redirect != "" {
				req.Out.Header.Set(mcpconfig.OAuthCallbackHeader, redirect)
				if callback := pluginCallbackBase(redirect); callback != "" {
					req.Out.Header.Set(plugin.AuthorizationCallbackHeader, callback)
				}
			}
			req.Out.Header.Set("Authorization", "Bearer "+record.HostToken)
		},
		ModifyResponse: func(response *http.Response) error {
			// Controller supplies CORS once, including for Host static files.
			response.Header.Del("Access-Control-Allow-Origin")
			if identity != nil && response.StatusCode == http.StatusOK && strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
				stopPresence = m.trackClient(r.Context(), id, *identity)
			}
			if r.URL.Path == hostFilesPath && response.StatusCode == http.StatusOK {
				kind, source := m.hostFileStorage(id, record)
				response.Header.Set(hostStorageHeader, kind)
				if source != "" {
					response.Header.Set(hostStorageSourceHeader, source)
				} else {
					response.Header.Del(hostStorageSourceHeader)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, request *http.Request, _ error) {
			ctx := request.Context()
			if unlock, lockErr := m.accountLocks.lock(ctx, id); lockErr == nil {
				current, err := m.Store.Get(ctx, id)
				if err == nil && current.DesiredState == running && current.HostID == record.HostID &&
					current.HostEndpoint == record.HostEndpoint && m.probe(ctx, current.HostEndpoint, current.HostToken) != nil {
					current.HostEndpoint = ""
					_ = m.Store.Save(ctx, id, current)
				}
				unlock()
			}
			httpError(w, http.StatusBadGateway, "Host connection failed; the request was not replayed")
		},
	}
	proxy.ServeHTTP(w, r)
}

// isInlineSessionFile deliberately excludes listings, attachments and mutations.
func isInlineSessionFile(r *http.Request) bool {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.Query().Get("inline") != "1" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	return len(parts) == 5 && parts[0] == "v1" && parts[1] == "sessions" && uuid.Validate(parts[2]) == nil && parts[3] == "files" && parts[4] == "content"
}

func isInlineTeamPresentation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	return len(parts) == 9 && parts[0] == "v1" && parts[1] == "teams" && uuid.Validate(parts[2]) == nil && parts[3] == "conversations" && uuid.Validate(parts[4]) == nil && parts[5] == "sessions" && uuid.Validate(parts[6]) == nil && parts[7] == "files" && parts[8] == "content"
}

// Account routing for media elements and portable backup downloads only.
func isInlineSpaceFile(r *http.Request) bool {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.Query().Get("inline") != "1" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	return len(parts) == 6 && parts[0] == "v1" && parts[1] == "spaces" && uuid.Validate(parts[2]) == nil && uuid.Validate(parts[4]) == nil && (parts[3] == "assets" && parts[5] == "content")
}

// Published applications use an account path segment so ordinary relative URLs
// retain account routing. This is the same read-only account selector as inline
// media, never an API-wide authentication mechanism.
func applicationFileAccount(r *http.Request) string {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) >= 6 && parts[0] == "v1" && parts[1] == "spaces" && uuid.Validate(parts[2]) == nil && parts[3] == "app" && userName.MatchString(parts[4]) {
		return parts[4]
	}
	return ""
}
