package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	sessionformat "kami/harness/session"
	"kami/thirdparty/llm"
)

func TestNativeModelBillingFailureReachesTurnEndWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"payment required", `{"error":{"message":"unfamiliar diagnostic"}}`, 402},
		{"quota", `{"error":{"code":"insufficient_quota","message":"unfamiliar diagnostic"}}`, 429},
		{"free tier", `{"error":{"code":"AllocationQuota.FreeTierOnly","message":"unfamiliar diagnostic"}}`, 403},
		{"stream failure", "data: {\"type\":\"error\",\"code\":\"insufficient_quota\",\"message\":\"unfamiliar diagnostic\"}\n\n", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.status == 200 {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer provider.Close()
			client, err := llm.NewClient(llm.Endpoint{BaseURL: provider.URL, APIKey: "test"}, "model", provider.Client())
			if err != nil {
				t.Fatal(err)
			}
			s, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "billing", CreatedAt: 1}, &nativeTestJournal{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			loop, err := NewNativeLoop(s, LLMAdapter{Transport: client, Protocol: llm.Responses}, "provider", "model", "prompt", nil, 2, 2)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := loop.RunTextTurn(ctx, "hello"); err == nil {
				t.Fatal("billing error was hidden")
			}
			if calls.Load() != 1 {
				t.Fatalf("billing failure retried: calls=%d", calls.Load())
			}
			var found bool
			for _, event := range s.DurableEvents() {
				if event.Type != "turn/end" {
					continue
				}
				var row struct {
					Reason struct {
						Kind  string
						Error nativeLlmFailure
					}
				}
				if err := json.Unmarshal(event.Data, &row); err != nil || row.Reason.Kind != "error" || row.Reason.Error.Code != string(llm.ModelErrorBillingOrQuotaExhausted) {
					t.Fatalf("billing category lost from turn/end: %s (%v)", event.Data, err)
				}
				found = true
			}
			if !found {
				t.Fatal("missing turn/end")
			}
		})
	}
}
