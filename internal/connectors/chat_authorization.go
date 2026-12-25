package connectors

import (
	"context"
	"encoding/json"
	"time"

	"kami/harness/clock"
	"kami/internal/authorization"
	mcpconfig "kami/mcp"
)

// chatAuthorization hands the owner's Connect tap to the existing authorization
// authorities. GET stays observational; a lost POST response reuses the attempt.
func (s *Service) chatAuthorization(ctx context.Context, flow ChatFlow) (ChatFlow, error) {
	if flow.ConnectionID == "" || flow.Status != "signin" && flow.Status != "connecting" {
		return flow, nil
	}
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	// Registration and prompt preparation happen asynchronously. Bound only this
	// HTTP wait; the authority keeps its attempt alive when the client closes.
	deadline := clock.NewTimer(15 * time.Second)
	defer deadline.Stop()
	attemptID := ""
	for {
		ready, err := s.chatAuthorizationURL(ctx, &flow, &attemptID)
		if err != nil || ready {
			return flow, err
		}
		tick := clock.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			tick.Stop()
			return flow, ctx.Err()
		case <-deadline.C:
			tick.Stop()
			return flow, nil
		case <-tick.C:
		}
	}
}

func (s *Service) chatAuthorizationURL(ctx context.Context, flow *ChatFlow, attemptID *string) (bool, error) {
	if flow.Method == SignIn {
		starter, ok := s.options.MCP.(interface {
			StartAuthorization(context.Context, string) (mcpconfig.OAuthAttemptView, error)
		})
		if !ok {
			return true, nil
		}
		for _, server := range s.options.MCP.ListViews() {
			if server.Name != flow.ConnectionID {
				continue
			}
			// A verified connection never needs another browser attempt.
			if server.Status.State == "connected" {
				return true, nil
			}
			attempt := server.Authorization
			if attempt == nil || attempt.Phase == "failed" || attempt.Phase == "cancelled" {
				if server.Status.State != "waiting-authorization" {
					return false, nil
				}
				view, err := starter.StartAuthorization(ctx, flow.ConnectionID)
				if err != nil {
					return true, err
				}
				attempt = &view
			}
			flow.URL = attempt.AuthorizationURL
			if flow.URL != "" {
				flow.Status = "signin"
			}
			return attempt.Phase != "starting", nil
		}
		return false, nil
	}
	if flow.Method != App || s.options.Chat == nil || s.options.Chat.Authorization == nil {
		return true, nil
	}
	call := s.options.Chat.Authorization
	if *attemptID != "" {
		raw, err := call(ctx, "get", map[string]string{"id": *attemptID})
		if err != nil {
			return true, err
		}
		return chatPromptURL(raw, flow, attemptID)
	}
	raw, err := call(ctx, "list", struct{}{})
	if err != nil {
		return true, err
	}
	var entries []authorization.EntryView
	if err := json.Unmarshal(raw, &entries); err != nil {
		return true, err
	}
	key := record(flow.ConnectionID)
	for _, entry := range entries {
		if entry.Key != key {
			continue
		}
		// Configured can mean a read grant, while the owner has since chosen write.
		// StartChat already checked the connection's actual required access.
		if entry.InFlight {
			if entry.AttemptID == "" {
				return true, nil
			}
			raw, err = call(ctx, "get", map[string]string{"id": entry.AttemptID})
		} else {
			raw, err = call(ctx, "start", map[string]string{"key": key, "method": "browser"})
		}
		if err != nil {
			return true, err
		}
		return chatPromptURL(raw, flow, attemptID)
	}
	return false, nil
}

func chatPromptURL(raw json.RawMessage, flow *ChatFlow, attemptID *string) (bool, error) {
	var view authorization.View
	if err := json.Unmarshal(raw, &view); err != nil {
		return true, err
	}
	*attemptID = view.ID
	for _, prompt := range view.Prompts {
		if prompt.Loopback != nil {
			flow.URL = prompt.Loopback.AuthorizationURL
			return true, nil
		}
	}
	for _, notice := range view.Notices {
		if notice.URL != "" {
			flow.URL = notice.URL
			return true, nil
		}
	}
	return view.Status != "running", nil
}
