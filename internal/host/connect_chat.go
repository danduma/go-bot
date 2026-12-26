package host

import (
	"context"
	"encoding/json"
	"strings"

	sessionformat "kami/harness/session"
	"kami/internal/connectors"
	"kami/internal/hostruntime"
	"kami/internal/sessionmeta"
)

// The HTTP adapter already authenticates the owner. Session metadata additionally
// excludes channel and delegated conversations from this owner-only operation.
func connectChatOptions(native *hostruntime.NativeHost, metadata *sessionmeta.Store) *connectors.ChatOptions {
	personal := func(id string) bool {
		record, err := metadata.Read(id)
		return err == nil && record.OwnerScope == "personal"
	}
	return &connectors.ChatOptions{
		Changed: func() { native.PublishSessionEvent("", "extensions.changed", struct{}{}) },
		Resolve: func(ctx context.Context, id, call string) (connectors.ChatRequest, error) {
			if !personal(id) {
				return connectors.ChatRequest{}, connectors.ErrNotFound
			}
			archived, err := native.Archived(id)
			if err != nil {
				return connectors.ChatRequest{}, err
			}
			if archived {
				return connectors.ChatRequest{}, connectors.ErrNotFound
			}
			artifact, err := native.SessionArtifact(ctx, id)
			if err != nil {
				return connectors.ChatRequest{}, connectors.ErrNotFound
			}
			if artifact.Header.Origin == "subagent" || artifact.Header.DelegationDepth != 0 {
				return connectors.ChatRequest{}, connectors.ErrNotFound
			}
			return savedConnectRequest(artifact.Events, call)
		},
		Resume: func(ctx context.Context, id, delivery, text string) error {
			if !personal(id) {
				return connectors.ErrNotFound
			}
			return native.DeliverOutcome(ctx, id, delivery, text, false)
		},
	}
}

func savedConnectRequest(events []sessionformat.Event, call string) (connectors.ChatRequest, error) {
	var request string
	started := false
	for _, event := range events {
		var data struct {
			CallID  string `json:"callId"`
			Name    string `json:"name"`
			Message struct {
				ToolCallID string                        `json:"toolCallId"`
				IsError    bool                          `json:"isError"`
				Content    []struct{ Type, Text string } `json:"content"`
			} `json:"message"`
			Meta struct {
				Card struct {
					Version                  int
					Component, Service, Text string
					Permissions              []string
					Changes                  bool
				} `json:"card"`
			} `json:"meta"`
		}
		if json.Unmarshal(event.Data, &data) != nil {
			continue
		}
		switch event.Type {
		case "user/message":
			// Freeze the request at the tool/call, rather than taking a message
			// that the owner sent while a parallel tool was finishing.
			if started {
				continue
			}
			var message struct {
				Source struct{ Kind string }
			}
			if json.Unmarshal(event.Data, &message) != nil {
				continue
			}
			// Recalled notes, the time and other context are saved as user messages
			// too. Only these kinds ask for something.
			switch message.Source.Kind {
			case "user", "user-question-reply", "agent-message", "schedule", "goal", "job":
				// Keep attachment references too: the original task can be a
				// photograph or a file with no accompanying text.
				request = string(event.Data)
			}
		case "tool/call":
			if data.CallID == call {
				started = data.Name == "show_card"
			}
		case "tool/result":
			card := data.Meta.Card
			if data.Message.ToolCallID == call && started && !data.Message.IsError && card.Version == 1 && card.Component == "Connect" && request != "" && strings.TrimSpace(card.Text) != "" {
				return connectors.ChatRequest{Service: card.Service, Continuation: request, Permissions: card.Permissions, Changes: card.Changes}, nil
			}
		}
	}
	return connectors.ChatRequest{}, connectors.ErrNotFound
}
