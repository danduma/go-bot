package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kami/internal/hostruntime"
)

func TestAgentChangesUseTheHostStream(t *testing.T) {
	host := &hostruntime.NativeHost{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { streamHostEvents(w, r, host) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewScanner(response.Body)
	for reader.Scan() {
		if strings.Contains(reader.Text(), "sessions.changed") {
			break
		}
	}
	host.PublishHostEvent("agent.models.changed", map[string]any{"accountId": "one", "added": []string{"new"}, "removed": []string{"old"}})
	for reader.Scan() {
		if strings.Contains(reader.Text(), `"type":"agent.models.changed"`) {
			if !strings.Contains(reader.Text(), `"accountId":"one"`) || !strings.Contains(reader.Text(), `"removed":["old"]`) {
				t.Fatal(reader.Text())
			}
			return
		}
	}
	t.Fatalf("no agent event: %v", reader.Err())
}
