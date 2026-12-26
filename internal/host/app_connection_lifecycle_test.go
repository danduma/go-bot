package host

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"kami/internal/apps"
	"kami/internal/authorization"
	"kami/internal/connectors"
	"kami/internal/credentials"
)

// connectionLifecycleTransport sends the synthetic account API to a local server.
type connectionLifecycleTransport struct{ endpoint *url.URL }

func (tr connectionLifecycleTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	copy := r.Clone(r.Context())
	address := *r.URL
	address.Scheme, address.Host = tr.endpoint.Scheme, tr.endpoint.Host
	copy.URL = &address
	return http.DefaultTransport.RoundTrip(copy)
}

func TestAppConnectionRemovalDoesNotGrantReplacement(t *testing.T) {
	f := newAppFetchFixture(t, t.TempDir())
	first, second := f.install(`{}`), f.install(`{}`)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/user" {
			_, _ = io.WriteString(w, `{"email":"synthetic@example.test"}`)
		} else {
			_, _ = io.WriteString(w, `{"results":[]}`)
		}
	}))
	t.Cleanup(api.Close)
	endpoint, err := url.Parse(api.URL)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	keys, err := credentials.Open(filepath.Join(root, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keys.Close() })
	options := connectors.Options{Path: filepath.Join(root, "connectors.sqlite"), Credentials: keys, Authorization: authorization.New(keys), Transport: connectionLifecycleTransport{endpoint}, Removing: f.store.RemoveConnectionGrants}
	open := func() *connectors.Service {
		t.Helper()
		service, err := connectors.Open(context.Background(), options)
		if err != nil {
			t.Fatal(err)
		}
		return service
	}
	service := open()
	t.Cleanup(func() { _ = service.Close() })
	add := func() connectors.Connection {
		t.Helper()
		c, err := service.Add(t.Context(), connectors.Input{Service: "todoist", Values: map[string]string{"token": "synthetic"}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	old := add()
	stale, _ := json.Marshal(apps.Grants{AllowJobs: true, Connections: []string{old.ID}})
	f.grant(first, string(stale))
	f.grant(second, string(stale))
	host := &appJobs{store: f.store, account: f.account, connectors: service}
	tools := func(want bool) {
		t.Helper()
		available, err := host.kamiTools(t.Context(), apps.JobProcess{App: first.ID})
		if err != nil || (len(available) > 0) != want {
			t.Fatalf("tools: %d, %v", len(available), err)
		}
	}
	tools(true)
	if err := service.Remove(t.Context(), old.ID); err != nil {
		t.Fatal(err)
	}
	for _, app := range []apps.App{first, second} {
		grants, err := f.store.Grants(t.Context(), app.ID)
		if err != nil || len(grants.Connections) != 0 || !grants.AllowJobs {
			t.Fatalf("cleanup: %+v %v", grants, err)
		}
	}
	// A client may save before replacement, or after a Host restart and replacement.
	f.grant(first, string(stale))
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	service = open()
	host.connectors = service
	replacement := add()
	if replacement.ID == old.ID {
		t.Fatalf("reused %q", old.ID)
	}
	tools(false)
	f.grant(first, string(stale))
	tools(false)
	if len(service.Tools(connectors.Scope{All: true})) == 0 {
		t.Fatal("the owner's tools lost the replacement")
	}
	fresh, _ := json.Marshal(apps.Grants{Connections: []string{replacement.ID}})
	f.grant(first, string(fresh))
	tools(true)
}
