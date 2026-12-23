package mcpclient

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	mcpconfig "kami/mcp"
)

type failingTransport struct{ calls atomic.Int32 }

func (f *failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return nil, errors.New("network is unreachable")
}

func TestRemoteServerIsTriedAgainAfterALongOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &failingTransport{}
		manager := NewManager(t.Context(), ManagerOptions{Connection: ConnectionOptions{HTTPClient: &http.Client{Transport: transport}}})
		defer manager.Close()
		_, _ = manager.Apply(t.Context(), mcpconfig.Settings{Servers: map[string]mcpconfig.Server{"fixture": {Transport: "streamable-http", URL: "https://mcp.example.com"}}})
		time.Sleep(10 * time.Minute)
		status := manager.ListViews()[0].Status
		if status.State != "failed" || status.Attempt != maxAttempts || status.NextRetryAtMS <= time.Now().UnixMilli() {
			t.Fatalf("%+v", status)
		}
		before := transport.calls.Load()
		time.Sleep(time.Hour)
		if tried := transport.calls.Load() - before; tried < 11 || tried > 30 {
			t.Fatalf("%d requests in an hour", tried)
		}
	})
}
