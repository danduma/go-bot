package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/internal/apps"
)

type showAppTool struct {
	store *apps.Store
}

func (showAppTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "show_app", Description: "Show a published App in chat as a read-only App card that opens the actual App when clicked. Use after creating or updating an App, and when the user asks to see it. Do not present an HTML file as a substitute. Only pass the existing App ID; clients render their shared cached App.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id"],"properties":{"id":{"type":"string","format":"uuid"}}}`)}
}
func (showAppTool) Validate(raw json.RawMessage) error {
	var args struct {
		ID string `json:"id"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&args) != nil || d.Decode(new(any)) != io.EOF || uuid.Validate(args.ID) != nil {
		return apps.ErrInvalid
	}
	return nil
}
func (t showAppTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	text, _, err := t.ExecutePresented(ctx, raw)
	return text, err
}
func (t showAppTool) ExecutePresented(ctx context.Context, raw json.RawMessage) (string, json.RawMessage, error) {
	if err := t.Validate(raw); err != nil {
		return "", nil, err
	}
	var args struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &args)
	app, err := t.store.Get(ctx, args.ID)
	if err != nil {
		return "", nil, err
	}
	if !app.Published {
		return "", nil, fmt.Errorf("publish the App before showing it")
	}
	meta, err := json.Marshal(map[string]any{"app": map[string]string{"id": app.ID}})
	return "Shown App \"" + app.Title + "\" (" + app.ID + ") as a preview card in this conversation. Clicking it opens the App.", meta, err
}
