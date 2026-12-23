package httpapi

import (
	"context"
	"encoding/json"
	"kami/internal/hostruntime"
	"net/http"
	"time"
)

func requestPluginStream(w http.ResponseWriter, r *http.Request, host *hostruntime.NativeHost) {
	if host.PluginStreams == nil {
		http.Error(w, "plugin stream unavailable", 503)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var input struct {
		InstanceID string          `json:"instanceId"`
		Channel    string          `json:"channel"`
		Message    json.RawMessage `json:"message"`
	}
	if json.NewDecoder(r.Body).Decode(&input) != nil || input.InstanceID == "" || input.Channel == "" || !json.Valid(input.Message) {
		http.Error(w, "invalid plugin stream request", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	output, err := host.PluginStreams.Request(ctx, input.InstanceID, input.Channel, input.Message)
	if err != nil || !json.Valid(output) {
		http.Error(w, "plugin stream request failed", 502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(output)
}
