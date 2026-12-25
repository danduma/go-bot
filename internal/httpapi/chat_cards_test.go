package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/session"
	"kami/internal/cards"
	"kami/internal/hostruntime"
)

func toolResult(t *testing.T, failed bool, meta any) sessionformat.Event {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"turn": 1, "message": map[string]any{"id": "result", "toolCallId": "show", "isError": failed, "content": []any{}}, "meta": meta})
	if err != nil {
		t.Fatal(err)
	}
	return sessionformat.Event{Seq: 3, Type: "tool/result", Data: raw}
}

func TestACardIsTheSameLiveAndInHistory(t *testing.T) {
	card, err := cards.New(json.RawMessage(`{"component":"Choice","text":"Window or aisle?","options":[{"label":"Window"},{"label":"Aisle"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(card)
	stored := toolResult(t, false, map[string]any{"card": card, "private": "not public"})
	event, ok := publicChatEvent(stored)
	var data struct{ Card json.RawMessage }
	if !ok || json.Unmarshal(event.Data, &data) != nil || !bytes.Equal(data.Card, want) || bytes.Contains(event.Data, []byte("private")) {
		t.Fatalf("live: %s", event.Data)
	}
	page, err := makeChatTranscript([]sessionformat.Event{stored}, nil, 20)
	if err != nil || len(page.Events) != 1 || !bytes.Equal(page.Events[0].Data, event.Data) {
		t.Fatalf("history: %+v, %v", page.Events, err)
	}
	for name, other := range map[string]sessionformat.Event{
		"failed":      toolResult(t, true, map[string]any{"card": card}),
		"not a card":  toolResult(t, false, map[string]any{"card": "text"}),
		"no metadata": toolResult(t, false, nil),
	} {
		if event, ok := publicChatEvent(other); !ok || bytes.Contains(event.Data, []byte(`"card"`)) {
			t.Errorf("%s: %s", name, event.Data)
		}
	}
}

var friday = cards.Draft{ID: "r1", Hash: "h1", Account: "me@example.com", DraftText: cards.DraftText{To: "ana@example.com", Subject: "Friday", Body: "See you at 9."}, Attachments: []string{"map.pdf"}}

const fridayJSON = `[{"id":"r1","hash":"h1","account":"me@example.com","to":"ana@example.com","subject":"Friday","body":"See you at 9.","attachments":["map.pdf"]}]`

func TestDraftsComeWithTheNewestPageOnly(t *testing.T) {
	host, live := indexedHTTPFixture(t)
	id := live.Header().ID
	host.Drafts = func(chat string) ([]cards.Draft, error) {
		if chat != id {
			t.Errorf("asked about chat %s", chat)
		}
		return []cards.Draft{friday}, nil
	}
	handler := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{})
	get := func(query string) map[string]json.RawMessage {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/transcript?limit=1"+query, nil))
		var page map[string]json.RawMessage
		if err := json.Unmarshal(response.Body.Bytes(), &page); response.Code != 200 || err != nil {
			t.Fatalf("transcript: %d %s", response.Code, response.Body)
		}
		return page
	}
	newest := get("")
	if string(newest["drafts"]) != fridayJSON {
		t.Fatalf("drafts: %s", newest["drafts"])
	}
	if older := get("&before=" + string(newest["before"])); older["drafts"] != nil {
		t.Fatalf("an older page has drafts: %s", older["drafts"])
	}
	host.Drafts = func(string) ([]cards.Draft, error) { return nil, errors.New("storage") }
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/transcript", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("a failure looks like no drafts: %d", response.Code)
	}
}

func TestDraftsReachAConnectedClientAndOneThatComesBack(t *testing.T) {
	id := uuid.NewString()
	var sent atomic.Bool
	host := &hostruntime.NativeHost{Drafts: func(string) ([]cards.Draft, error) {
		if sent.Load() {
			return nil, nil
		}
		return []cards.Draft{friday}, nil
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { streamHostEvents(w, r, host) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"?cursors="+url.QueryEscape(`{"`+id+`":4}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewScanner(response.Body)
	next := func() string {
		for reader.Scan() {
			var event struct {
				SessionID, Type string
				Data            struct{ Drafts json.RawMessage }
			}
			line, ok := strings.CutPrefix(reader.Text(), "data: ")
			if ok && json.Unmarshal([]byte(line), &event) == nil && event.Type == "drafts.state" && event.SessionID == id {
				return string(event.Data.Drafts)
			}
		}
		t.Fatalf("no drafts: %v", reader.Err())
		return ""
	}
	if got := next(); got != fridayJSON {
		t.Fatalf("after coming back: %s", got)
	}
	sent.Store(true)
	if err := host.DraftsChanged(id); err != nil {
		t.Fatal(err)
	}
	if got := next(); got != "[]" {
		t.Fatalf("after it was sent: %s", got)
	}
}
