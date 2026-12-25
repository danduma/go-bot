package hostruntime

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

// Text admission uses the same metadata path as multipart owner messages.
func (r *NativeRuntime) submitPreparedText(ctx context.Context, text string) (string, error) {
	if text == "" {
		return "", errors.New("empty user turn")
	}
	raw, err := json.Marshal(map[string]any{
		"id": uuid.NewString(), "role": "user", "source": map[string]string{"kind": "user"},
		"content": []map[string]string{{"type": "text", "text": text}},
	})
	if err != nil {
		return "", err
	}
	return r.SubmitMessage(ctx, raw)
}
