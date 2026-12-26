package host

import (
	"context"
	"encoding/json"
	"strings"

	"kami/harness/content"
	sessionformat "kami/harness/session"
	"kami/providers/image/codex"
)

type codexImages struct{ client *codex.Client }

func (c codexImages) Generate(ctx context.Context, _ string, prompt string, references ...content.ImageInput) ([]byte, string, error) {
	return c.client.Generate(ctx, prompt, references...)
}

// unpromptedReply returns the last answer of a turn that no user message
// started: a schedule or the background Agent did. The phone announces it, unless it is
// a message in a topic, which the main chat has a line about if it is important.
func unpromptedReply(events []sessionformat.Event) string {
	unprompted, text := false, ""
	for _, event := range events {
		switch event.Type {
		case "user/message":
			var message struct {
				Source struct {
					Kind     string        `json:"kind"`
					Form     string        `json:"form"`
					Delivery relayDelivery `json:"delivery"`
				} `json:"source"`
			}
			if json.Unmarshal(event.Data, &message) != nil {
				continue
			}
			switch message.Source.Kind {
			case "user":
				return ""
			case "schedule", "agent-message":
				// A notice waits for a turn that something else starts.
				unprompted = unprompted || message.Source.Form != "notice" && !message.Source.Delivery.Quiet
			}
		case "assistant/message":
			var data struct {
				Message struct{ Content []struct{ Type, Text string } }
			}
			if json.Unmarshal(event.Data, &data) != nil {
				continue
			}
			var parts []string
			for _, block := range data.Message.Content {
				if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
					parts = append(parts, strings.TrimSpace(block.Text))
				}
			}
			if reply := strings.TrimSpace(sessionformat.SplitReply(strings.Join(parts, "\n")).Text); reply != "" {
				text = reply
			}
		}
	}
	if !unprompted {
		return ""
	}
	return text
}
