package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"kami/harness/agent"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
	"kami/internal/proactive"
	"kami/providers/model/mainmodel"
)

func proactiveContextArtifact(id string, now time.Time) sessionformat.PhysicalArtifact {
	a := sessionformat.PhysicalArtifact{Header: sessionformat.Header{Type: "session", Version: 4, ID: id, CreatedAt: now.Add(-30 * 24 * time.Hour).UnixMilli()}}
	add := func(kind, data, op, sources string, at time.Time) {
		e := sessionformat.Event{Type: kind, Seq: uint64(len(a.Events)), Time: at.UnixMilli(), Data: json.RawMessage(data)}
		var value map[string]any
		_ = json.Unmarshal(e.Data, &value)
		if message, ok := value["message"].(map[string]any); ok {
			source := map[string]any{"kind": strings.Split(kind, "/")[0]}
			if kind == "tool/result" {
				source["callId"] = message["toolCallId"]
			}
			message["source"] = source
			if kind == "assistant/message" {
				value["stream"] = []any{}
			}
			e.Data, _ = json.Marshal(value)
		}
		if op != "" {
			e.SurfaceOp = json.RawMessage(op)
		}
		if sources != "" {
			e.SourceEventSeqs = json.RawMessage(sources)
		}
		a.Events = append(a.Events, e)
	}
	add("system/message", `{"message":{"id":"s","role":"system","content":[{"type":"text","text":"Original system"}]}}`, `"append"`, "", now.Add(-20*24*time.Hour))
	add("user/message", `{"id":"old","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"SHADOWED RAW HISTORY"}]}`, `"append"`, "", now.Add(-20*24*time.Hour))
	add("assistant/message", `{"message":{"id":"old-answer","role":"assistant","content":[{"type":"text","text":"SHADOWED OLD ANSWER"}]}}`, `"append"`, "", now.Add(-20*24*time.Hour))
	add("user/message", `{"id":"u","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"New request after the checkpoint"},{"type":"file","attachment":{"attachmentId":"sha256:1234567890","name":"notes.txt","bytes":12}},{"type":"image","attachment":{"attachmentId":"image-1","mediaType":"image/png","bytes":10,"width":2,"height":2,"name":"map.png"}}]}`, `"append"`, "", now.Add(-time.Hour))
	add("assistant/message", `{"message":{"id":"a","role":"assistant","content":[{"type":"tool-call","id":"read-1","name":"readfile","arguments":"{\"path\":\"notes.txt\"}"}]}}`, `"append"`, "", now.Add(-30*time.Minute))
	add("tool/result", `{"message":{"id":"r","role":"tool","toolCallId":"read-1","content":[{"type":"text","text":"Verified document contents"}]}}`, `"append"`, "", now.Add(-10*time.Minute))
	add("compaction/start", `{"compactionId":"c"}`, "", "", now.Add(-3*time.Minute))
	add("compaction/summary", `{"compactionId":"c"}`, "", "", now.Add(-3*time.Minute))
	add("user/message", `{"id":"checkpoint","role":"user","source":{"kind":"compact-checkpoint","compactionId":"c"},"content":[{"type":"text","text":"<compacted-summary>Established earlier goals</compacted-summary>"}]}`, `{"op":"replace","startSeq":1,"endSeq":2}`, `[1,2,6,7]`, now.Add(-3*time.Minute))
	add("image/offload", `{"targets":[{"seq":3,"imageIndexes":[0]}]}`, "", "", now)
	add("session/title", `{"title":"metadata is not activity"}`, "", "", now)
	add("request/header", `{"header":{"tools":[{"name":"readfile","parameters":{"type":"object"}}]}}`, "", "", now)
	return a
}

func TestProactiveSummariesReadEveryRecentSurfaceAndKeepPartialFailures(t *testing.T) {
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	const count = 105 // Exercise pagination as well as removal of the old eight-session cap.
	var headers []sessionformat.Header
	artifacts := make(map[string]sessionformat.PhysicalArtifact)
	for i := range count + 3 {
		// The list is ordered by time, so IDs do not have to grow from page to page.
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", 500-i)
		a := proactiveContextArtifact(id, now)
		if i == count {
			a = proactiveContextArtifact(id, now.Add(-8*24*time.Hour))
			a.Events[len(a.Events)-1].Time = now.UnixMilli()
		}
		if i == count+1 {
			a.Header.ParentSession = "parent"
		}
		if i == count+2 {
			a.Header.AgentPreset = proactive.PresetID
		}
		headers = append(headers, a.Header)
		artifacts[id] = a
	}
	before, _ := json.Marshal(artifacts)
	if _, _, err := agent.ProjectHistoryContext(artifacts[headers[0].ID].Events, nil, nil); err != nil {
		t.Fatalf("invalid source fixture: %v", err)
	}
	var calls, inFlight, maximum, pages atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		active := inFlight.Add(1)
		defer inFlight.Add(-1)
		for previous := maximum.Load(); active > previous; previous = maximum.Load() {
			if maximum.CompareAndSwap(previous, active) {
				break
			}
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model           string
			Tools           []json.RawMessage
			MaxOutputTokens *int `json:"max_output_tokens"`
		}
		if err := json.Unmarshal(body, &req); err != nil || req.Model != "summary-selected" || len(req.Tools) != 1 || !strings.Contains(string(req.Tools[0]), "readfile") || req.MaxOutputTokens != nil {
			t.Errorf("summary did not reuse selected route, recorded schemas and ordinary output settings: %s (%v)", body, err)
		}
		for _, want := range []string{"Established earlier goals", "New request after the checkpoint", "Verified document contents", "notes.txt", "map.png", "4096 tokens", " UTC"} {
			if !strings.Contains(string(body), want) {
				t.Errorf("summary input lost %q", want)
			}
		}
		if strings.Contains(string(body), "SHADOWED") {
			t.Error("summary reread history already covered by the effective checkpoint")
		}
		text, status := "Useful summary", "completed"
		if strings.Contains(string(body), headers[1].ID) {
			text = strings.Repeat("界🌏", proactiveSummaryTokens*3)
		}
		if strings.Contains(string(body), headers[2].ID) {
			text, status = "Already generated partial facts", "incomplete"
		}
		if strings.Contains(string(body), headers[4].ID) {
			http.Error(w, "private provider error must not enter context", 503)
			return
		}
		response := map[string]any{"id": "summary", "status": status, "output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}}}}
		if status == "incomplete" {
			response["incomplete_details"] = map[string]string{"reason": "max_output_tokens"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer backend.Close()
	native := &hostruntime.NativeHost{
		List: func(_ context.Context, cursor string, limit int) (sessionformat.SessionListPage, error) {
			pages.Add(1)
			start := slices.IndexFunc(headers, func(h sessionformat.Header) bool { return h.ID == cursor }) + 1
			end := min(start+limit, len(headers))
			page := sessionformat.SessionListPage{Sessions: headers[start:end]}
			if end < len(headers) {
				page.NextCursor = headers[end-1].ID
			}
			return page, nil
		},
		ReadSession: func(_ context.Context, id string) (sessionformat.PhysicalArtifact, error) {
			if id == headers[3].ID {
				return sessionformat.PhysicalArtifact{}, errors.New("private read error")
			}
			return artifacts[id], nil
		},
	}
	models := &hostModels{base: mainmodel.Model{Transport: backend.Client().Transport}, snapshot: modelsettings.Snapshot{
		Catalog:  modelsettings.Catalog{DefaultEndpointID: "endpoint", Endpoints: map[string]modelsettings.Endpoint{"endpoint": {APIKey: "local", BaseURL: backend.URL, Models: []string{"default-model", "summary-selected"}}}},
		Sessions: map[string]modelsettings.Selection{"main": {EndpointID: "endpoint", ModelID: "summary-selected"}},
	}}
	b := &backgroundService{native: native, models: models}
	for range 2 {
		view := b.collectConversationSummaries(t.Context(), "main", now)
		if len(view.Sessions) != count || view.Unavailable != "" || view.Since != "2026-11-27 08:00:00.000 UTC" {
			t.Fatalf("unexpected coverage: %d summaries, %+v", len(view.Sessions), view)
		}
		for i, row := range view.Sessions {
			if row.SessionID != headers[i].ID || i != 3 && row.UpdatedAt != "2026-12-04 07:50:00.000 UTC" {
				t.Fatalf("source identity/activity changed: %+v", row)
			}
			if proactiveTextUnits(row.Summary) > proactiveSummaryTokens*4 || !utf8.ValidString(row.Summary) {
				t.Fatal("summary exceeded budget or split Unicode")
			}
			if i == 1 || i == 2 {
				if !row.Partial || !strings.Contains(row.Summary, proactiveSummaryOmission) {
					t.Fatalf("missing omission marker: %+v", row)
				}
			} else if i == 3 || i == 4 {
				if row.Unavailable == "" || row.Summary != "" || strings.Contains(row.Unavailable, "private") {
					t.Fatalf("failed session was not safely marked: %+v", row)
				}
			} else if row.Summary != "Useful summary" || row.Partial {
				t.Fatalf("valid summary lost: %+v", row)
			}
		}
		wire, _ := json.Marshal(view)
		for _, unwanted := range []string{`"title"`, `"firstMessageSeq"`, `"lastMessageSeq"`, `"messages"`} {
			if strings.Contains(string(wire), unwanted) {
				t.Fatalf("unnecessary per-session metadata %s", unwanted)
			}
		}
	}
	if calls.Load() != 2*(count-1) || pages.Load() != 4 || maximum.Load() > proactiveSummaryParallelism {
		t.Fatalf("calls=%d pages=%d concurrency=%d", calls.Load(), pages.Load(), maximum.Load())
	}
	after, _ := json.Marshal(artifacts)
	if string(before) != string(after) {
		t.Fatal("collection changed a source conversation")
	}
}

func TestProactiveSummaryFromBeforeForgettingIsWrittenAgain(t *testing.T) {
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	artifact := proactiveContextArtifact("00000000-0000-4000-8000-000000000001", now)
	forgotten, err := sessionformat.OpenForgotten(filepath.Join(t.TempDir(), "forgotten.json"))
	if err != nil {
		t.Fatal(err)
	}
	phrases, err := memory.NewPhrases([]string{"Verified document contents"})
	if err != nil {
		t.Fatal(err)
	}
	var requests []string // One chat, so one request at a time.
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, string(body))
		text := "Without it"
		if len(requests) == 1 {
			text = "Verified document contents"
			if _, err := forgotten.Forget(artifact.Header.ID, func() ([]sessionformat.Event, error) { return artifact.Events, nil }, phrases); err != nil {
				t.Error(err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "summary", "status": "completed", "output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}}}})
	}))
	defer backend.Close()
	native := &hostruntime.NativeHost{
		List: func(context.Context, string, int) (sessionformat.SessionListPage, error) {
			return sessionformat.SessionListPage{Sessions: []sessionformat.Header{artifact.Header}}, nil
		},
		ReadSession: func(context.Context, string) (sessionformat.PhysicalArtifact, error) { return artifact, nil },
	}
	models := &hostModels{base: mainmodel.Model{Transport: backend.Client().Transport}, snapshot: modelsettings.Snapshot{
		Catalog:  modelsettings.Catalog{DefaultEndpointID: "endpoint", Endpoints: map[string]modelsettings.Endpoint{"endpoint": {APIKey: "local", BaseURL: backend.URL, Models: []string{"summary-selected"}}}},
		Sessions: map[string]modelsettings.Selection{"main": {EndpointID: "endpoint", ModelID: "summary-selected"}},
	}}
	b := &backgroundService{native: native, models: models, forgotten: forgotten}
	view := b.collectConversationSummaries(t.Context(), "main", now)
	if len(requests) != 2 || strings.Contains(requests[1], "Verified document contents") || !strings.Contains(requests[1], "Removed at the owner") {
		t.Fatalf("%d requests; the last one: %s", len(requests), requests[len(requests)-1])
	}
	if len(view.Sessions) != 1 || view.Sessions[0].Summary != "Without it" {
		t.Fatalf("summaries = %+v", view)
	}
}

func TestProactiveConversationActivityCountsOwnerReactionWithoutFollowUp(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want int64
	}{
		{"answer", `{"messageId":"a1","emoji":"❤️","text":"How about a trip?"}`, 200},
		{"taken back", `{"messageId":"a1","emoji":"","text":"How about a trip?"}`, 100},
		{"invalid event", `{`, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := []sessionformat.Event{
				{Type: "assistant/message", Time: 100, Data: json.RawMessage(`{"message":{"content":[{"type":"text","text":"How about a trip?"}]}}`)},
				{Type: sessionformat.ChatReactionEvent, Time: 200, Data: json.RawMessage(tc.data), Ignorable: true},
				{Type: "session/title", Time: 300, Data: json.RawMessage(`{"title":"Travel"}`)},
			}
			// No later owner text or chat-context note is needed.
			if got := proactiveConversationActivity(events); got != tc.want {
				t.Fatalf("activity = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestProactiveSummaryBudgetAndReadableBoundary(t *testing.T) {
	for _, tc := range []struct {
		text    string
		partial bool
	}{
		{"A complete short summary", false},
		{"Some text before the provider stopped", true},
		{strings.Repeat("段落🌏", 3000) + "\n\n" + strings.Repeat("尾", 5000), false},
	} {
		text, partial := boundProactiveSummary(tc.text, tc.partial)
		wantPartial := tc.partial || proactiveTextUnits(tc.text) > proactiveSummaryTokens*4
		if partial != wantPartial || proactiveTextUnits(text) > proactiveSummaryTokens*4 || !utf8.ValidString(text) {
			t.Fatalf("invalid bounded summary: partial=%t units=%d", partial, proactiveTextUnits(text))
		}
		if wantPartial && !strings.HasSuffix(text, proactiveSummaryOmission) || !wantPartial && text != tc.text {
			t.Fatal("summary content/omission marker lost")
		}
	}
}

func TestProactiveSummaryFailureDoesNotBlockBackgroundWork(t *testing.T) {
	var summaries, backgroundRuns atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "Summarize the conversation ABOVE as historical evidence") {
			summaries.Add(1)
			http.Error(w, "summary unavailable", 503)
			return
		}
		var output any = map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "Main conversation reply"}}}
		if strings.Contains(string(body), `"name":"background_progress"`) {
			backgroundRuns.Add(1)
			if !strings.Contains(string(body), "Conversation summarization failed") {
				t.Error("background work did not see failed-summary coverage")
			}
			output = map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "Continued with available context."}}}
		}
		payload, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{"id": "response", "status": "completed", "output": []any{output}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", payload)
	}))
	defer backend.Close()
	main := "00000000-0000-4000-8000-000000000111"
	f := newBackgroundFixture(t, t.TempDir(), main, backend.URL)
	runtime, err := f.native.Activate(f.ctx, main, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.SubmitText(f.ctx, "Continue my work"); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool {
		events, _ := runtime.DurableSessionEvents()
		for _, e := range events {
			if e.Type == "turn/end" {
				return true
			}
		}
		return false
	})
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { return f.b.service.Snapshot().CompletedTurn == 1 })
	if summaries.Load() != 1 || backgroundRuns.Load() != 1 || f.b.service.Snapshot().LastError != "" {
		t.Fatalf("summary failure blocked background work: summaries=%d backgroundRuns=%d state=%+v", summaries.Load(), backgroundRuns.Load(), f.b.service.Snapshot())
	}
}

func TestProactiveSummaryTimeoutAndListingFailureAreCoverage(t *testing.T) {
	now := time.Now()
	a := proactiveContextArtifact("recent", now)
	b := &backgroundService{native: &hostruntime.NativeHost{ReadSession: func(ctx context.Context, _ string) (sessionformat.PhysicalArtifact, error) {
		<-ctx.Done()
		return a, ctx.Err()
	}}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	row := b.summarizeConversation(ctx, a.Header, agent.TurnModel{}, errors.New("not selected"), now)
	if row.Unavailable == "" {
		t.Fatal("timed out session read was not marked unavailable")
	}
	b.models = &hostModels{}
	b.native.List = func(context.Context, string, int) (sessionformat.SessionListPage, error) {
		return sessionformat.SessionListPage{}, errors.New("private error")
	}
	view := b.collectConversationSummaries(t.Context(), "main", now)
	if view.Unavailable == "" || len(view.Sessions) != 0 || strings.Contains(view.Unavailable, "private") {
		t.Fatalf("listing failure was not safe coverage metadata: %+v", view)
	}
}
