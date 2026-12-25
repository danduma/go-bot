package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// latencyChunks is how many parts the scripted reply has.
const latencyChunks = 10

// latencyPatience only ends a test that hangs. Nothing is judged by its speed.
const latencyPatience = time.Minute

// latencyModel answers as a streaming Responses endpoint and notes when it was
// asked and when it sent each part. It takes no time of its own: after its
// first words it goes on as soon as the client has them. So all the time that
// is measured belongs to the Host, and a Host that holds words back fails.
type latencyModel struct {
	mu       sync.Mutex
	timing   bool   // false while history is being prepared
	tool     string // called once before the reply
	requests []latencyCall
	seen     chan struct{} // closed when the client has the first words
}

type latencyCall struct{ received, firstText, finished time.Time }

func (m *latencyModel) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests, m.seen = nil, make(chan struct{})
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
	timing, seen := m.timing, m.seen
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
	if callTool {
		record(latencyCall{received: received, finished: time.Now()})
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
	for chunk := range latencyChunks {
		text += "A few words. "
		event(map[string]any{"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "item_id": id, "delta": "A few words. "})
		if chunk > 0 {
			continue
		}
		select {
		case <-seen:
		case <-r.Context().Done():
			return
		}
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

// TestChatLatency sends messages over HTTP and follows the replies on the Host
// stream, as a client does. An ordinary run only checks that every part of a
// reply arrives, and that its first words do so while the model is still
// writing. To measure what the Host adds between a tap and each part:
//
//	KAMI_CHAT_LATENCY=1 go test ./internal/host -run '^TestChatLatency$' -v -count=1
//
// Any other value measures only the scenarios that have it in their name.
func TestChatLatency(t *testing.T) {
	scenarios := []latencyScenario{
		{name: "short chat"},
		{name: "chat with 200 earlier turns", history: 200},
		{name: "reply that uses a tool", tool: "get_goal"},
		{name: "reply that asks a question card", tool: "ask_user_question"},
		{name: "first message of a new chat", fresh: true},
		{name: "200-turn chat reopened after idle", history: 200, cold: true},
	}
	samples, only := 20, os.Getenv("KAMI_CHAT_LATENCY")
	switch only {
	case "":
		samples = 2
		for i := range scenarios {
			scenarios[i].history = min(scenarios[i].history, 3)
		}
	case "1":
	default:
		scenarios = slices.DeleteFunc(scenarios, func(s latencyScenario) bool { return !strings.Contains(s.name, only) })
	}
	var reports strings.Builder
	// One after another, so that they do not slow each other down.
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) { reports.WriteString(measureLatency(t, scenario, samples)) })
	}
	if only != "" {
		t.Log("\nMilliseconds added by the Host: median / slowest\n" + reports.String())
	}
}

func measureLatency(t *testing.T, scenario latencyScenario, samples int) string {
	model := &latencyModel{}
	backend := httptest.NewServer(model)
	// Close waits for every answer, and after a failure one can still be running.
	defer func() { backend.CloseClientConnections(); backend.Close() }()
	fixture := newBackgroundFixture(t, t.TempDir(), uuid.NewString(), backend.URL)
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
		t.Helper()
		deadline := time.After(latencyPatience)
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
		wait(session, "turn/end", nil)
	}
	model.mu.Lock()
	model.timing, model.tool = true, scenario.tool
	model.mu.Unlock()

	// The first four are what the clients time on the screen.
	names := []string{"tap to own message", "tap to start of answer", "tap to first text", "tap to finished",
		"message accepted", "model asked", "text from the model", "question card", "tool result", "saved reply", "end after the model"}
	results := map[string][]time.Duration{}
	began := time.Now()
	for range samples {
		if scenario.cold {
			for len(events) > 0 {
				<-events
			}
			if err := fixture.native.StopSession(context.Background(), session); err != nil {
				t.Fatal(err)
			}
			wait("", "sessions.changed", nil) // The stream has let go of the chat.
		}
		model.reset()
		start := time.Now()
		add := func(name string, from, to time.Time) {
			t.Helper()
			if from.IsZero() || to.Before(from) {
				t.Fatalf("%s: from %v to %v", name, from, to)
			}
			results[name] = append(results[name], to.Sub(from))
		}
		if scenario.fresh {
			session = create()
		}
		post("/v1/sessions/"+session+"/messages", `{"content":"latency sample"}`)
		add("message accepted", start, time.Now())
		first := map[string]time.Time{}
		var saved, answered time.Time
		wait(session, "turn/end", func(event latencyEvent) {
			if _, ok := first[event.kind]; !ok {
				first[event.kind] = event.at
				if event.kind == "text-delta" {
					close(model.seen)
				}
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
		if want := map[bool]int{false: 1, true: 2}[scenario.tool != ""]; len(calls) != want {
			t.Fatalf("the model was asked %d times, not %d", len(calls), want)
		}
		last := calls[len(calls)-1]
		add("tap to own message", start, first["user/message"])
		add("tap to start of answer", start, first["turn/start"])
		add("tap to first text", start, first["text-delta"])
		add("tap to finished", start, first["turn/end"])
		add("model asked", start, calls[0].received)
		add("text from the model", last.firstText, first["text-delta"])
		if scenario.tool != "" {
			from := calls[0].finished
			if scenario.tool == "ask_user_question" {
				add("question card", from, first["question card"])
				from = answered
			}
			add("tool result", from, first["tool/result"])
		}
		add("saved reply", last.finished, saved)
		add("end after the model", last.finished, first["turn/end"])
	}
	report := fmt.Sprintf("\n%s (%d samples in %.1f s)\n", scenario.name, samples, time.Since(began).Seconds())
	for _, name := range names {
		values := results[name]
		if len(values) == 0 {
			continue
		}
		slices.Sort(values)
		ms := func(value time.Duration) float64 { return float64(value.Microseconds()) / 1000 }
		report += fmt.Sprintf("  %-22s %7.1f / %7.1f\n", name, ms((values[(len(values)-1)/2]+values[len(values)/2])/2), ms(values[len(values)-1]))
	}
	return report
}
