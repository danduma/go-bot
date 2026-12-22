package host

import (
	"context"
	"encoding/json"
	"strings"

	"go-bot/harness/content"
	sessionformat "go-bot/harness/session"
	"go-bot/providers/image/codex"
)

type codexImages struct{ client *codex.Client }

func (c codexImages) Generate(ctx context.Context, _ string, prompt string, references ...content.ImageInput) ([]byte, string, error) {
	return c.client.Generate(ctx, prompt, references...)
}

// unpromptedReply returns the last answer of a turn that no user message
// started: a schedule or the background Agent did. The phone announces it.
func unpromptedReply(events []sessionformat.Event) string {
	unprompted, text := false, ""
	for _, event := range events {
		switch event.Type {
		case "user/message":
			var message struct {
				Source struct {
					Kind string `json:"kind"`
				} `json:"source"`
			}
			if json.Unmarshal(event.Data, &message) != nil {
				continue
			}
			switch message.Source.Kind {
			case "user":
				return ""
			case "schedule", "agent-message":
				unprompted = true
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
			if len(parts) > 0 {
				text = strings.Join(parts, "\n")
			}
		}
	}
	if !unprompted {
		return ""
	}
	text, _, _ = strings.Cut(text, "```replies")
	return strings.TrimSpace(text)
}
