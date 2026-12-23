package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/internal/spaces"
)

type showSpaceTool struct {
	store *spaces.Store
}

func (showSpaceTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "showspace", Description: "Show a published Space in chat as a read-only Space card that opens the actual Space when clicked. Use after creating or updating a Space, and when the user asks to see it. Do not present an HTML file as a substitute. Only pass the existing Space ID; clients render their shared cached Space.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id"],"properties":{"id":{"type":"string","format":"uuid"}}}`)}
}
func (showSpaceTool) Validate(raw json.RawMessage) error {
	var args struct {
		ID string `json:"id"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&args) != nil || d.Decode(new(any)) != io.EOF || uuid.Validate(args.ID) != nil {
		return spaces.ErrInvalid
	}
	return nil
}
func (t showSpaceTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	text, _, err := t.ExecutePresented(ctx, raw)
	return text, err
}
func (t showSpaceTool) ExecutePresented(ctx context.Context, raw json.RawMessage) (string, json.RawMessage, error) {
	if err := t.Validate(raw); err != nil {
		return "", nil, err
	}
	var args struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &args)
	space, err := t.store.Get(ctx, args.ID)
	if err != nil {
		return "", nil, err
	}
	if !space.Published {
		return "", nil, fmt.Errorf("publish the Space before showing it")
	}
	meta, err := json.Marshal(map[string]any{"space": map[string]string{"id": space.ID}})
	return "Shown Space \"" + space.Title + "\" (" + space.ID + ") as a preview card in this conversation. Clicking it opens the Space.", meta, err
}
