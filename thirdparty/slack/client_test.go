package slack

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A slow handler must not make Slack repeat events, neither its own nor those
// that wait behind it. A failure ends the connection.
func TestListenAcknowledgesInTime(t *testing.T) {
	t.Parallel()
	acks := make(chan string, 4)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/socket" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true,"url":"ws`+strings.TrimPrefix(server.URL, "http")+`/socket"}`)
			return
		}
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		_ = c.WriteJSON(map[string]string{"type": "hello"})
		for _, id := range []string{"slow", "bad"} {
			_ = c.WriteMessage(websocket.TextMessage, []byte(`{"envelope_id":"`+id+`","type":"events_api","payload":{"event":{"text":"`+id+`"}}}`))
		}
		for {
			var ack struct {
				ID string `json:"envelope_id"`
			}
			if c.ReadJSON(&ack) != nil {
				close(acks)
				return
			}
			acks <- ack.ID
		}
	}))
	defer server.Close()
	failed := errors.New("disk full")
	started := time.Now()
	err := Client{AppToken: "x", BaseURL: server.URL}.Listen(t.Context(), func() error { return nil }, func(e Event) error {
		if e.Text == "bad" {
			return failed
		}
		select {
		case <-acks:
			if time.Since(started) > 3*time.Second {
				t.Error(time.Since(started))
			}
		case <-time.After(10 * time.Second):
			t.Error("the event was not acknowledged while its handler worked")
		}
		return nil
	}, nil)
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
}
