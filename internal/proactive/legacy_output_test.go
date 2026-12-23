package proactive

import (
	"context"
	"encoding/json"
	"time"

	"kami/harness/agent"
	"kami/harness/tools"
)

// legacyOutput exists only in tests to create authentic old-format journals and
// verify upgrade recovery. The running background Agent never uses this tool.
type legacyOutput struct {
	inner *tools.NativeStructuredOutput
	Now   func() time.Time
}

func newLegacyOutput() (*legacyOutput, error) {
	inner, err := tools.NewNativeStructuredOutput(legacyResultSchema())
	if err != nil {
		return nil, err
	}
	return &legacyOutput{inner: inner, Now: time.Now}, nil
}

func (t *legacyOutput) Spec() agent.ToolSpec { return t.inner.Spec() }

func (t *legacyOutput) Validate(raw json.RawMessage) error {
	_, err := DecodeLegacyResult(raw, t.Now())
	return err
}

func (t *legacyOutput) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := t.Validate(raw); err != nil {
		return "", err
	}
	return t.inner.Execute(ctx, raw)
}

func (t *legacyOutput) SettleResult(id string, success bool) { t.inner.SettleResult(id, success) }

func (t *legacyOutput) Captured() (LegacyResult, bool) {
	value, ok := t.inner.Captured()
	if !ok {
		return LegacyResult{}, false
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return LegacyResult{}, false
	}
	result, err := DecodeLegacyResult(raw, time.Time{})
	return result, err == nil
}

func legacyResultSchema() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"workSummary", "nextCheck", "notify"},
		"properties": map[string]any{
			"workSummary": map[string]any{"type": "string", "minLength": 1, "maxLength": 4000},
			"nextCheck": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"at", "reason"},
				"properties": map[string]any{
					"at":     map[string]any{"type": "string", "description": "An absolute future RFC 3339 time including timezone. Required by the historical format."},
					"reason": map[string]any{"type": "string", "minLength": 1, "maxLength": 1000},
				},
			},
			"notify": map[string]any{"anyOf": []any{
				map[string]any{"type": "null"},
				map[string]any{
					"type": "object", "additionalProperties": false, "required": []string{"message", "evidence"},
					"properties": map[string]any{
						"message": map[string]any{"type": "string", "minLength": 1, "maxLength": 8000, "description": "Self-contained verified findings for the main Agent to convey directly to the user; not a request to decide again whether to notify."},
						"evidence": map[string]any{"type": "array", "maxItems": 20, "items": map[string]any{
							"type": "object", "additionalProperties": false, "required": []string{"title", "reference"},
							"properties": map[string]any{"title": map[string]any{"type": "string", "minLength": 1, "maxLength": 500}, "reference": map[string]any{"type": "string", "minLength": 1, "maxLength": 2000}},
						}},
					},
				},
			}},
		},
	}
}
