package plugins

import (
	"context"
	"encoding/json"

	"kami/plugin"
)

func validateHostStream(row *hostContribution) error {
	var definition struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(row.Descriptor, &definition) != nil || !bridgeInstanceName.MatchString(definition.Name) {
		return failure("INVALID_ARGUMENT", "A plugin stream needs a short channel name")
	}
	return nil
}

func (r *hostBridge) registerStream(row *hostContribution) error {
	var definition struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(row.Descriptor, &definition)
	r.mu.RLock()
	instance, found := r.instances[row.Owner]
	r.mu.RUnlock()
	if !found {
		return failure("UNAVAILABLE", "Plugin stream owner is not active")
	}
	var request func(context.Context, json.RawMessage) (json.RawMessage, error)
	for _, method := range row.Callbacks {
		if method == "request" {
			request = func(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
				var output json.RawMessage
				err := r.callback(ctx, row, "request", input, nil, &output)
				return output, err
			}
		}
	}
	cleanup := r.config.Streams.Register(row.ID, plugin.StreamEvent{Plugin: instance.Package, InstanceID: row.Owner, Channel: definition.Name}, request)
	row.resourceMu.Lock()
	row.cleanup = func(context.Context) error { cleanup(); return nil }
	closed := row.ctx.Err() != nil
	row.resourceMu.Unlock()
	if closed {
		cleanup()
	}
	return nil
}

func (r *hostBridge) publishStream(raw json.RawMessage) error {
	var input struct {
		Owner          string          `json:"owner"`
		RegistrationID string          `json:"registrationId"`
		Message        json.RawMessage `json:"message"`
	}
	if json.Unmarshal(raw, &input) != nil || !json.Valid(input.Message) {
		return failure("INVALID_ARGUMENT", "Invalid plugin stream message")
	}
	r.mu.RLock()
	row := r.registrations[input.RegistrationID]
	valid := row != nil && row.Kind == "stream" && row.Owner == input.Owner && row.ctx.Err() == nil
	r.mu.RUnlock()
	if !valid {
		return failure("UNAVAILABLE", "Plugin stream has been disposed")
	}
	r.config.Streams.Publish(row.ID, input.Message)
	return nil
}
