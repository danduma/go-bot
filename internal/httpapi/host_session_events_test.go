package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kami/internal/hostruntime"
)

func TestAnEventOfOneChatNamesItAndStaysOutOfHiddenChats(t *testing.T) {
	host := &hostruntime.NativeHost{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamHostEvents(w, r, host, func(id string) bool { return id != "hidden" })
	}))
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
	host.PublishSessionEvent("hidden", "chat.sign", map[string]string{"messageId": "m0", "emoji": "🍝"})
	host.PublishSessionEvent("open", "chat.sign", map[string]string{"messageId": "m1", "emoji": "🚆"})
	for reader.Scan() {
		data, ok := strings.CutPrefix(reader.Text(), "data: ")
		if !ok || !strings.Contains(data, "chat.sign") {
			continue
		}
		var event struct {
			SessionID, Type string
			Data            map[string]string
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			t.Fatal(err)
		}
		if event.SessionID != "open" || event.Type != "chat.sign" || len(event.Data) != 2 || event.Data["messageId"] != "m1" || event.Data["emoji"] != "🚆" {
			t.Fatal(data)
		}
		return
	}
	t.Fatalf("no chat event: %v", reader.Err())
}
