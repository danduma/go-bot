package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/agentpreset"
	"kami/internal/channels"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

func TestTopicToolCreatesListsAndRenamesRealTopics(t *testing.T) {
	root, service := topicFixture(t)
	host := &hostruntime.NativeHost{}
	events, unsubscribe := host.SubscribeHostEvents()
	defer unsubscribe()
	tool := topicTool{service: service, publish: host.PublishHostEvent}
	changed := func(want string) {
		t.Helper()
		select {
		case event := <-events:
			topic, ok := event.Data.(topics.Topic)
			if event.Type != "topics.changed" || !ok || topic.Title != want {
				t.Fatalf("topic event: %+v", event)
			}
		default:
			t.Fatal("missing topic change event")
		}
	}
	call := func(args string) string {
		t.Helper()
		if err := tool.Validate(json.RawMessage(args)); err != nil {
			t.Fatal(err)
		}
		text, err := tool.Execute(t.Context(), json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	var created topics.Topic
	if err := json.Unmarshal([]byte(call(`{"action":"create","name":"Client Work"}`)), &created); err != nil {
		t.Fatal(err)
	}
	changed("Client Work")
	if created.Slug == "" || created.Title != "Client Work" {
		t.Fatalf("created: %+v", created)
	}
	if _, err := findHostSession(t.Context(), root, created.SessionID); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "memory", filepath.FromSlash(created.Path)))
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"action": "rename", "slug": created.Slug, "name": "Launches"})
	var renamed topics.Topic
	if err := json.Unmarshal([]byte(call(string(args))), &renamed); err != nil {
		t.Fatal(err)
	}
	changed("Launches")
	if renamed.Slug != created.Slug || renamed.SessionID != created.SessionID || renamed.Title != "Launches" {
		t.Fatalf("renamed: %+v", renamed)
	}
	after, err := os.ReadFile(filepath.Join(root, "memory", filepath.FromSlash(created.Path)))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) == string(after) {
		t.Fatal("rename did not change the real note")
	}
	if got := call(`{"action":"list"}`); !strings.Contains(got, "Launches") || strings.Contains(got, "Client Work") {
		t.Fatal(got)
	}
	if _, err := service.Archive(t.Context(), created.Slug, true); err != nil {
		t.Fatal(err)
	}
	if got := call(`{"action":"list"}`); strings.Contains(got, "Launches") {
		t.Fatal("archived topic advertised", got)
	}
}

func TestTopicToolValidatesBeforeChangingNotes(t *testing.T) {
	_, service := topicFixture(t)
	tool := topicTool{service: service}
	before, err := service.List(true)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{}`, `{"action":"archive"}`, `{"action":"create","name":" "}`, `{"action":"rename","name":"Work"}`, `{"action":"list","extra":true}`, `{"action":"create","name":"Work"} {}`} {
		if err := tool.Validate(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
		if _, err := tool.Execute(t.Context(), json.RawMessage(raw)); err == nil {
			t.Errorf("executed %s", raw)
		}
	}
	after, err := service.List(true)
	if err != nil || len(after) != len(before) {
		t.Fatalf("invalid call changed topics: %v %v", after, err)
	}
	if _, err := tool.Execute(t.Context(), json.RawMessage(`{"action":"rename","slug":"missing","name":"New"}`)); err == nil {
		t.Fatal("missing topic renamed")
	}
}

func TestTopicToolPreservesToolAndChannelGrants(t *testing.T) {
	_, service := topicFixture(t)
	for _, selection := range []agentpreset.Selection{
		{DenyNames: []string{"topics"}},
		{DenySources: []agentpreset.SourceRef{"builtin:topics"}},
		channelPresetDefinition(channels.Channel{}).Tools,
		channelPresetDefinition(channels.Channel{Grants: channels.Grants{Memory: true}}).Tools,
	} {
		if got := topicTools(service, nil, selection); len(got) != 0 {
			t.Fatal("topics exceeded the selection", got)
		}
	}
	if got := topicTools(service, nil, agentpreset.Selection{}); len(got) != 1 || got[0].Spec().Name != "topics" {
		t.Fatal("owner lacks topics", got)
	}
	registry := newHostPresetRegistry()
	if _, err := registry.Register(agentpreset.Definition{ID: "no-topics", Tools: agentpreset.Selection{DenyNames: []string{"topics"}}}); err != nil {
		t.Fatal(err)
	}
}
