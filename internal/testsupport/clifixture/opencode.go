package clifixture

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// ServeOpenCode is a stand-in for `opencode serve` as far as services, logins and models
// go. It keeps the logins in one file and reads its settings from another, if there is one.
func ServeOpenCode(logins, config string) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fmt.Println("server listening on http://" + listener.Addr().String())
	server := &openCodeStandIn{path: logins, config: config}
	return http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, password, _ := r.BasicAuth(); name != "opencode" || password != os.Getenv("OPENCODE_SERVER_PASSWORD") || password == "" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		server.ServeHTTP(w, r)
	}))
}

// openCodeStandIn answers as the server of OpenCode 2.6.7 does about services and logins.
type openCodeStandIn struct {
	mu      sync.Mutex
	path    string // where the logins stay when a server ends
	config  string // OpenCode's settings, whose models it offers
	asked   int
	attempt string
}

type openCodeLogin struct {
	ID            string `json:"id"`
	IntegrationID string `json:"integrationID"`
	Label         string `json:"label"`
	Active        bool   `json:"active"`
	Value         any    `json:"value"`
}

func (o *openCodeStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var logins []openCodeLogin
	data, _ := os.ReadFile(o.path)
	_ = json.Unmarshal(data, &logins)
	save := func() {
		data, _ := json.Marshal(logins)
		if err := os.WriteFile(o.path, data, 0o600); err != nil {
			panic(err)
		}
	}
	add := func(service, secret string) {
		for at := range logins {
			logins[at].Active = logins[at].Active && logins[at].IntegrationID != service
		}
		logins = append(logins, openCodeLogin{ID: fmt.Sprint("cred_", time.Now().UnixNano()), IntegrationID: service, Label: service, Active: true, Value: map[string]string{"key": secret}})
		save()
	}
	answer := func(value any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": value}) }
	refuse := func(tag string) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"_tag": tag, "message": tag})
	}
	var body struct{ Key, MethodID, Code string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	credential, one := strings.CutPrefix(r.URL.Path, "/api/credential/")
	const begin = "/api/integration/example/connect/"
	switch {
	case r.URL.Path == "/api/integration":
		if o.asked++; o.asked < 3 {
			early := []any{} // What has a login is listed before the rest has been loaded.
			for _, login := range logins {
				early = append(early, map[string]any{"id": login.IntegrationID, "name": "Early", "methods": []any{}, "connections": []any{}})
			}
			answer(early)
			return
		}
		connections := func(service string) []any {
			all := []any{}
			for _, login := range logins {
				if login.IntegrationID == service {
					all = append(all, map[string]any{"id": login.ID, "experimental": map[string]string{"identity": "person"}})
				}
			}
			return all
		}
		answer([]any{
			map[string]any{"id": "example", "name": "Example", "connections": connections("example"), "methods": []any{map[string]string{"type": "key"}, map[string]string{"id": "device", "type": "oauth"}, map[string]string{"id": "code", "type": "oauth"}}},
			map[string]any{"id": "keys", "name": "Keys", "connections": connections("keys"), "methods": []any{map[string]string{"type": "key"}}},
			map[string]any{"id": "openai", "name": "OpenAI", "connections": connections("openai"), "methods": []any{map[string]string{"type": "key"}}},
		})
	case r.URL.Path == "/api/model":
		answer(o.models())
	case r.URL.Path == "/api/model/default":
		answer(nil)
	case r.URL.Path == "/api/experimental/usage/limits":
		answer(nil)
	case r.URL.Path == "/api/credential":
		answer(append([]openCodeLogin{}, logins...))
	case one && r.Method == http.MethodDelete:
		logins = slices.DeleteFunc(logins, func(l openCodeLogin) bool { return l.ID == credential })
		save()
		w.WriteHeader(http.StatusNoContent)
	case one && strings.HasSuffix(credential, "/activate"):
		id := strings.TrimSuffix(credential, "/activate")
		chosen := slices.IndexFunc(logins, func(l openCodeLogin) bool { return l.ID == id })
		for at := range logins {
			if chosen >= 0 && logins[at].IntegrationID == logins[chosen].IntegrationID {
				logins[at].Active = at == chosen
			}
		}
		save()
		w.WriteHeader(http.StatusNoContent)
	case o.asked < 3:
		refuse("IntegrationNotFoundError")
	case strings.HasSuffix(r.URL.Path, "/connect/key"):
		if body.Key == "refused" {
			refuse("KeyRefusedError")
			return
		}
		add(strings.Split(r.URL.Path, "/")[3], body.Key)
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == begin+"oauth":
		o.attempt = body.MethodID
		if body.MethodID == "device" {
			answer(map[string]any{"attemptID": "A", "url": "https://example.com/device", "instructions": "Enter code: JTLK-MMGK", "mode": "auto"})
			return
		}
		answer(map[string]any{"attemptID": "A", "url": "https://example.com/page", "instructions": "Paste it.", "mode": "code"})
	case r.URL.Path == begin+"oauth/A" && o.attempt == "device":
		add("example", "from the page")
		o.attempt = "done"
		answer(map[string]string{"status": "complete"})
	case r.URL.Path == begin+"oauth/A":
		status := map[string]string{"code": "pending", "right": "complete", "late": "expired", "done": "complete"}[o.attempt]
		if o.attempt == "right" {
			add("example", "from the code")
		}
		answer(map[string]string{"status": status})
	case r.URL.Path == begin+"oauth/A/complete":
		o.attempt = body.Code
		w.WriteHeader(http.StatusNoContent)
	default:
		refuse("no " + r.Method + " " + r.URL.Path)
	}
}

// models are those in the settings.
func (o *openCodeStandIn) models() []any {
	var settings struct {
		Providers map[string]struct{ Models map[string]any }
	}
	data, _ := os.ReadFile(o.config)
	_ = json.Unmarshal(data, &settings)
	all := []any{}
	for _, provider := range slices.Sorted(maps.Keys(settings.Providers)) {
		for _, model := range slices.Sorted(maps.Keys(settings.Providers[provider].Models)) {
			all = append(all, map[string]string{"id": model, "providerID": provider, "name": model})
		}
	}
	return all
}
