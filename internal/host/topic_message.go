package host

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"kami/internal/apps"
	"kami/internal/topics"
)

// Resolve the owner's tags of topics and apps before the message enters the durable inbox. The visible
// text and attachment blocks stay intact; recall reads the saved source slugs.
func prepareTopicMessage(service *topics.Service, stores ...*apps.Store) func(context.Context, []byte) ([]byte, error) {
	return func(ctx context.Context, raw []byte) ([]byte, error) {
		var message map[string]json.RawMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return nil, err
		}
		var source map[string]json.RawMessage
		if err := json.Unmarshal(message["source"], &source); err != nil {
			return raw, nil
		}
		var kind string
		if err := json.Unmarshal(source["kind"], &kind); err != nil || (kind != "user" && kind != "user-question-reply") {
			return raw, nil
		}
		var blocks []struct{ Type, Text string }
		if err := json.Unmarshal(message["content"], &blocks); err != nil {
			return nil, err
		}
		var text strings.Builder
		for _, block := range blocks {
			if block.Type == "text" {
				text.WriteString(block.Text)
				text.WriteByte('\n')
			}
		}
		slugs, tagged, err := service.ResolveTagsWith(text.String(), taggableApps(ctx, text.String(), stores...))
		if err != nil {
			// Memory trouble must not block the owner's conversation.
			slog.Warn("resolve incoming topic tags", "error", err)
			return raw, nil
		}
		source["topics"], err = json.Marshal(slugs)
		if err != nil {
			return nil, err
		}
		if len(tagged) > 0 {
			if source["apps"], err = json.Marshal(tagged); err != nil {
				return nil, err
			}
		}
		message["source"], err = json.Marshal(source)
		if err != nil {
			return nil, err
		}
		return json.Marshal(message)
	}
}
