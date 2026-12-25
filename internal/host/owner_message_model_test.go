package host

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"kami/internal/accountsettings"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
)

// useSettings has each chat take its model from the account, as in the Host. The other
// fixtures give every chat a model.
func (d *messageDesk) useSettings(t *testing.T, account *accountsettings.Store) {
	t.Helper()
	models := d.models
	models.account = account
	models.refresh()
	d.native.ReserveScheduleModel = models.reserve
	build := d.native.Build
	d.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			runtime.Factory.ResolveTurnModel = models.resolver(id)
		}
		return runtime, err
	}
	t.Cleanup(account.Subscribe(func() {
		if models.refresh() {
			d.native.WakeSessions()
			if err := d.b.service.ModelChanged(); err != nil {
				t.Error(err)
			}
		}
	}))
}

// Nobody has written in the topic, so no model is chosen for its chat. The message arrives
// with the account's model, also when the Host stops before the line in the main chat.
func TestAMessageReachesATopicWithoutAModel(t *testing.T) {
	const first, second = "first-model", "second-model"
	var sent, stopped atomic.Bool
	reached := make(chan struct{}, 8)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		switch {
		case strings.Contains(body, `"background_progress"`):
			if !sent.Swap(true) {
				backgroundResponse(w, backgroundCall("message_owner", ownerMessage("KM-41 is cancelled.", map[string]any{"topic": "travel"})))
				return
			}
		case strings.Contains(body, "already written to the user in the topic") && !stopped.Load():
			reached <- struct{}{}
			<-r.Context().Done()
			return
		}
		backgroundResponse(w, backgroundText("Noted."))
	}))
	t.Cleanup(func() { model.CloseClientConnections(); model.Close() })

	account, _ := hostTestAccount(t)
	endpoint, root, main := uuid.NewString(), t.TempDir(), uuid.NewString()
	if err := account.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		state.Catalog.DefaultEndpointID = endpoint
		state.Catalog.Endpoints = map[string]modelsettings.Endpoint{endpoint: {Name: "Test", APIKey: "local-test-key", BaseURL: model.URL, Protocol: modelsettings.Responses, Models: []string{first, second}}}
		state.Sessions = map[string]modelsettings.Selection{main: {EndpointID: endpoint, ModelID: second}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	d, topic := openTopicDesk(t, root, main, model.URL)
	d.useSettings(t, account)
	if _, chosen := account.ModelSnapshot().Sessions[topic.SessionID]; chosen {
		t.Fatal("the topic has a model already")
	}
	d.turn(t, true)
	eventually(t, "the main chat is asked for its line", func() bool { return len(reached) > 0 })
	if got := len(d.replies(t, topic.SessionID)); got != 1 {
		t.Fatalf("%d messages in the topic", got)
	}
	d.close(t)
	stopped.Store(true)

	d, _ = openTopicDesk(t, root, main, model.URL)
	d.useSettings(t, account)
	d.turn(t, true)
	d.arrived(t)
	d.oneInEach(t, topic.SessionID)
	chosen := account.ModelSnapshot().Sessions
	if chosen[topic.SessionID].ModelID != first || chosen[main].ModelID != second {
		t.Fatalf("%+v", chosen)
	}
	if _, err := d.models.resolver(topic.SessionID)(context.Background()); err != nil {
		t.Fatal(err)
	}
}
