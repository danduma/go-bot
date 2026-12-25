package host

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"kami/internal/apps"
	"kami/internal/hostruntime"
)

func TestAppChangesByTheAgentReachTheHostStream(t *testing.T) {
	root := t.TempDir()
	store, err := apps.Open(filepath.Join(root, "apps.sqlite"), filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	host := &hostruntime.NativeHost{}
	announceApps(store, host)
	events, stop := host.SubscribeHostEvents()
	defer stop()
	next := func() string {
		t.Helper()
		select {
		case event := <-events:
			raw, _ := json.Marshal(event)
			return string(raw)
		default:
			t.Fatal("nothing was announced")
			return ""
		}
	}
	raw, err := appTool{store: store}.Execute(t.Context(), json.RawMessage(`{"operation":"create","title":"Trip"}`))
	var app apps.App
	if err != nil || json.Unmarshal([]byte(raw), &app) != nil {
		t.Fatal(raw, err)
	}
	if got, want := next(), `{"type":"apps.changed","data":{"app":"`+app.ID+`","position":0}}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if _, err := (appTool{store: store}).Execute(t.Context(), json.RawMessage(`{"operation":"write","id":"`+app.ID+`","changes":[{"changeId":"one","operation":"put","collection":"notes","id":"1","value":{"n":1}}]}`)); err != nil {
		t.Fatal(err)
	}
	if got, want := next(), `{"type":"apps.changed","data":{"app":"`+app.ID+`","position":1}}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
