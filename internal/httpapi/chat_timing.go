package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"golang.org/x/time/rate"
)

// chatTimingsPath takes how long one message took on the screen of a client.
const chatTimingsPath = "/v1/host/chat-timings"

// newChatTimingLimit lets through a line a second and a burst of 120. A client
// sends one for each message a person types, so only a broken one gets there.
func newChatTimingLimit() *rate.Limiter { return rate.NewLimiter(rate.Every(time.Second), 120) }

// logChatTiming writes one timing to the Host log. It accepts only fixed words
// and numbers, so the log cannot learn what a message was about, or which one
// it was.
func logChatTiming(w http.ResponseWriter, r *http.Request, limit *rate.Limiter) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var timing struct {
		Client   string `json:"client"`
		Kind     string `json:"kind"`
		End      string `json:"end"`
		Bubble   *int64 `json:"bubble"`
		Sign     *int64 `json:"sign"`
		Emoji    *int64 `json:"emoji"`
		Text     *int64 `json:"text"`
		Finished *int64 `json:"finished"`
	}
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	body.DisallowUnknownFields()
	valid := body.Decode(&timing) == nil && errors.Is(body.Decode(&struct{}{}), io.EOF) &&
		slices.Contains([]string{"web", "desktop", "ios", "android"}, timing.Client) &&
		slices.Contains([]string{"plain", "queued", "files"}, timing.Kind) &&
		slices.Contains([]string{"finished", "cut", "unsent", "joined", "asked", "reconnected", "left"}, timing.End)
	line := []any{"client", timing.Client, "kind", timing.Kind, "end", timing.End}
	seen := 0
	for _, mark := range []struct {
		name string
		ms   *int64
	}{{"bubble", timing.Bubble}, {"sign", timing.Sign}, {"emoji", timing.Emoji}, {"text", timing.Text}, {"finished", timing.Finished}} {
		if mark.ms == nil {
			continue // Not seen, which is not the same as at once.
		}
		valid = valid && *mark.ms >= 0 && *mark.ms <= (24*time.Hour).Milliseconds()
		line = append(line, mark.name, *mark.ms)
		seen++
	}
	if !valid || seen == 0 {
		writeSessionJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_chat_timing"})
		return
	}
	if !limit.Allow() {
		writeSessionJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too_many_chat_timings"})
		return
	}
	slog.Info("chat timing", line...)
	w.WriteHeader(http.StatusNoContent)
}
