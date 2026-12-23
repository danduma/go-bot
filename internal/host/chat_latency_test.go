package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"kami/internal/httpapi"
)

// The scripted model's own time, so everything left over belongs to the Host.
const (
	latencyFirstText = 100 * time.Millisecond
	latencyChunkGap  = 10 * time.Millisecond
	latencyChunks    = 10
)

// latencyModel answers as a streaming Responses endpoint and notes when it was
// asked and when it sent each part.
type latencyModel struct {
	mu       sync.Mutex
	timing   bool   // false while history is being prepared
	tool     string // called once before the reply
	requests []latencyCall
}

type latencyCall struct{ received, firstText, finished time.Time }

func (m *latencyModel) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = nil
}

func (m *latencyModel) calls() []latencyCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.requests)
}

func (m *latencyModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	received := time.Now()
	body, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	timing := m.timing
	callTool := len(m.requests) == 0 && m.tool != ""
	m.mu.Unlock()
	record := func(call latencyCall) {
		m.mu.Lock()
		m.requests = append(m.requests, call)
		m.mu.Unlock()
	}
	if !timing {
		backgroundResponse(w, backgroundText(strings.Repeat("Prepared history sentence. ", 20)))
		return
	}
	if !bytes.Contains(body, []byte("latency sample")) {
		backgroundResponse(w, backgroundText("ok"))
		return
	}
	time.Sleep(latencyFirstText)
	if callTool {
		finished := time.Now()
		record(latencyCall{received: received, finished: finished})
		backgroundResponse(w, backgroundCall(m.tool, map[string]any{"questions": []any{map[string]any{"id": "q1", "question": "Which one?", "options": []any{map[string]string{"label": "A"}, map[string]string{"label": "B"}}}}}))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(value any) {
		data, _ := json.Marshal(value)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
		w.(http.Flusher).Flush()
	}
	id, text := uuid.NewString(), ""
	event(map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"type": "message", "id": id, "role": "assistant", "content": []any{}}})
	firstText := time.Now()
	for range latencyChunks {
		text += "A few words. "
		event(map[string]any{"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "item_id": id, "delta": "A few words. "})
		time.Sleep(latencyChunkGap)
	}
	record(latencyCall{received: received, firstText: firstText, finished: time.Now()})
	event(map[string]any{"type": "response.completed", "response": map[string]any{"id": uuid.NewString(), "status": "completed", "output": []any{
		map[string]any{"type": "message", "id": id, "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}},
	}}})
}

type latencyEvent struct {
	at      time.Time
	session string
	kind    string // host event type, or the journal event type for "session"
	seq     *uint64
	callID  string // the open question, if any
}

func followLatencyStream(t *testing.T, url string) (<-chan latencyEvent, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/host/stream", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	events := make(chan latencyEvent, 4096)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(nil, 16<<20)
		for scanner.Scan() {
			raw, ok := bytes.CutPrefix(scanner.Bytes(), []byte("data: "))
			if !ok {
				continue
			}
			at := time.Now()
			var row struct {
				SessionID string
				Type      string
				Data      struct {
					Questions []struct{ CallID string }
					Type      string
					Seq       *uint64
					Frame     struct {
						Chunk struct{ Type string }
					}
				}
			}
			if json.Unmarshal(raw, &row) != nil {
				continue
			}
			kind := row.Type
			if row.Type == "session" {
				kind = row.Data.Type
			} else if row.Type == "assistant-stream" {
				kind = row.Data.Frame.Chunk.Type
			}
			event := latencyEvent{at: at, session: row.SessionID, kind: kind, seq: row.Data.Seq}
			if len(row.Data.Questions) > 0 {
				event.kind, event.callID = "question card", row.Data.Questions[0].CallID
			}
			events <- event
		}
	}()
	return events, func() { cancel(); _ = response.Body.Close() }
}

type latencyScenario struct {
	name    string
	history int
	tool    string
	fresh   bool // a new conversation for every sample
	cold    bool // the conversation is unloaded before every sample
}

// TestChatLatency measures what the Host adds between a tap and the client
// seeing each part of the reply. It is a measurement, not a check:
//
//	KAMI_CHAT_LATENCY=1 go test ./internal/host -run '^TestChatLatency$' -v -count=1
func TestChatLatency(t *testing.T) {
	if os.Getenv("KAMI_CHAT_LATENCY") == "" {
		t.Skip("set KAMI_CHAT_LATENCY=1 to measure chat latency")
	}
	scenarios := []latencyScenario{
		{name: "short chat"},
		{name: "chat with 200 earlier turns", history: 200},
		{name: "reply that uses a tool", tool: "get_goal"},
		{name: "reply that asks a question card", tool: "ask_user_question"},
		{name: "first message of a new chat", fresh: true},
		{name: "200-turn chat reopened after idle", history: 200, cold: true},
	}
	if only := os.Getenv("KAMI_CHAT_LATENCY"); only != "1" {
		scenarios = slices.DeleteFunc(scenarios, func(s latencyScenario) bool { return !strings.Contains(s.name, only) })
	}
	reports := make([]string, len(scenarios))
	var ready sync.WaitGroup
	ready.Add(len(scenarios))
	t.Run("measure", func(t *testing.T) {
		for index, scenario := range scenarios {
			t.Run(scenario.name, func(t *testing.T) {
				t.Parallel()
				reports[index] = measureLatency(t, scenario, &ready)
			})
		}
	})
	t.Log("\nMilliseconds added by the Host: median / slowest\n" + strings.Join(reports, ""))
}

func measureLatency(t *testing.T, scenario latencyScenario, ready *sync.WaitGroup) string {
	markReady := sync.OnceFunc(ready.Done)
	defer markReady() // a failed scenario must not hold up the others
	const samples, budget = 20, 45 * time.Second
	model := &latencyModel{}
	backend := httptest.NewServer(model)
	defer backend.Close()
	main := uuid.NewString()
	fixture := newBackgroundFixture(t, t.TempDir(), main, backend.URL)
	gin.SetMode(gin.ReleaseMode)
	server := httptest.NewServer(httpapi.NewNativeHostHTTP(fixture.native, httpapi.NativeWorkerHTTPOptions{}))
	defer server.Close()
	post := func(path, body string) []byte {
		response, err := http.Post(server.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		if response.StatusCode >= 300 {
			t.Fatalf("%s: %d %s", path, response.StatusCode, data)
		}
		return data
	}
	create := func() string {
		var created struct{ SessionID string }
		if err := json.Unmarshal(post("/v1/sessions", ""), &created); err != nil {
			t.Fatal(err)
		}
		return created.SessionID
	}
	events, stopStream := followLatencyStream(t, server.URL)
	defer stopStream() // before the server closes, which waits for its streams
	newest := map[string]uint64{}
	wait := func(session, kind string, seen func(latencyEvent)) {
		deadline := time.After(10 * time.Second)
		for {
			select {
			case event, ok := <-events:
				if !ok {
					t.Fatal("Host stream ended")
				}
				if event.session != session {
					continue
				}
				if event.seq != nil {
					// Reopening a chat replays its recent turns.
					if last, ok := newest[session]; ok && *event.seq <= last {
						continue
					}
					newest[session] = *event.seq
				}
				if seen != nil {
					seen(event)
				}
				if event.kind == kind {
					return
				}
			case <-deadline:
				t.Fatalf("no %s event", kind)
			}
		}
	}
	session := create()
	for turn := range scenario.history {
		post("/v1/sessions/"+session+"/messages", fmt.Sprintf(`{"content":"Earlier question %d. %s"}`, turn, strings.Repeat("Some detail. ", 20)))
		// Do not wait for the stream here: its delay is what is being measured.
		waitBackground(t, func() bool {
			runtime, ok := fixture.native.Session(session)
			if !ok {
				return false
			}
			activity, err := runtime.Activity()
			return err == nil && activity.Idle
		})
	}
	model.mu.Lock()
	if runtime, ok := fixture.native.Session(session); ok {
		if events, err := runtime.DurableSessionEvents(); err == nil && len(events) > 0 {
			newest[session] = events[len(events)-1].Seq
		}
	}
	model.timing, model.tool = true, scenario.tool
	model.mu.Unlock()
	markReady()
	ready.Wait()

	names := []string{"message accepted", "own message in stream", "model asked", "first text", "question card", "tool result", "saved reply", "turn end"}
	results := map[string][]time.Duration{}
	add := func(name string, value time.Duration) { results[name] = append(results[name], value) }
	began := time.Now()
	for sample := range samples {
		if sample >= 5 && time.Since(began) > budget {
			break // a busy machine: report the samples there are
		}
		// Spread the taps over the Host's 500 ms timers.
		time.Sleep(time.Duration(rand.IntN(500)) * time.Millisecond)
		if scenario.cold {
			if err := fixture.native.StopSession(context.Background(), session); err != nil {
				t.Fatal(err)
			}
			time.Sleep(600 * time.Millisecond) // let the stream notice
		}
		for len(events) > 0 {
			<-events
		}
		model.reset()
		start := time.Now()
		if scenario.fresh {
			session = create()
		}
		post("/v1/sessions/"+session+"/messages", `{"content":"latency sample"}`)
		add("message accepted", time.Since(start))
		first := map[string]time.Time{}
		var saved, answered time.Time
		wait(session, "turn/end", func(event latencyEvent) {
			if event.at.Before(start) {
				return
			}
			if _, ok := first[event.kind]; !ok {
				first[event.kind] = event.at
			}
			if event.kind == "assistant/message" {
				saved = event.at
			}
			if event.callID != "" && answered.IsZero() {
				answered = time.Now()
				post("/v1/sessions/"+session+"/questions/"+event.callID+"/answer", `{"answers":[{"id":"q1","selected":["A"]}]}`)
			}
		})
		calls := model.calls()
		if len(calls) == 0 {
			t.Fatal("model was not asked")
		}
		last := calls[len(calls)-1]
		add("own message in stream", first["user/message"].Sub(start))
		add("model asked", calls[0].received.Sub(start))
		if at, ok := first["text-delta"]; ok {
			add("first text", at.Sub(last.firstText))
		}
		if at, ok := first["tool/result"]; ok {
			from := calls[0].finished
			if card, ok := first["question card"]; ok {
				add("question card", card.Sub(from))
				from = answered
			}
			add("tool result", at.Sub(from))
		}
		add("saved reply", saved.Sub(last.finished))
		add("turn end", first["turn/end"].Sub(last.finished))
	}
	report := fmt.Sprintf("\n%s (%d samples in %.0f s)\n", scenario.name, len(results["turn end"]), time.Since(began).Seconds())
	for _, name := range names {
		values := results[name]
		if len(values) == 0 {
			continue
		}
		slices.Sort(values)
		ms := func(value time.Duration) float64 { return float64(value.Microseconds()) / 1000 }
		report += fmt.Sprintf("  %-22s %7.1f / %7.1f\n", name, ms(values[len(values)/2]), ms(values[len(values)-1]))
	}
	return report
}
