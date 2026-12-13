package httpapi

import (
	"context"
	"encoding/json"
	"go-bot/harness/session"
	"go-bot/internal/hostruntime"
	"net/http"
	"sort"
)

// PresentationEvent uses the ordinary chat projection, retaining native identity.
type PresentationEvent struct {
	SessionID string          `json:"sessionId"`
	Event     json.RawMessage `json:"event"`
}

type NativePresentationRuntime struct {
	TeamID  string
	Runtime *hostruntime.NativeRuntime
}
type PresentationSession struct {
	SessionID string
	Events    []sessionformat.Event
}
type NativePresentations struct {
	Read      func(context.Context, string, string) ([]PresentationSession, error)
	Workspace func(context.Context, string, string, string) (string, error)
}

func NewNativePresentationHTTP(source NativePresentations) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/teams/{team}/conversations/{conversation}/presentations", func(w http.ResponseWriter, r *http.Request) {
		sessions, err := source.Read(r.Context(), r.PathValue("team"), r.PathValue("conversation"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		writeSessionJSON(w, 200, map[string]any{"presentations": presentationEvents(sessions)})
	})
	mux.HandleFunc("GET /v1/teams/{team}/conversations/{conversation}/sessions/{session}/files/content", func(w http.ResponseWriter, r *http.Request) {
		workspace, err := source.Workspace(r.Context(), r.PathValue("team"), r.PathValue("conversation"), r.PathValue("session"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		serveWorkspaceFile(w, r, workspace)
	})
	return mux
}

func presentationEvents(sessions []PresentationSession) []PresentationEvent {
	rows := []PresentationEvent{}
	for _, s := range sessions {
		for _, event := range s.Events {
			if event.Type != "deliverables/presented" {
				continue
			}
			if projected, ok := publicChatEvent(event); ok {
				data, _ := json.Marshal(projected)
				rows = append(rows, PresentationEvent{SessionID: s.SessionID, Event: data})
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		var a, b sessionformat.Event
		_ = json.Unmarshal(rows[i].Event, &a)
		_ = json.Unmarshal(rows[j].Event, &b)
		if a.Time == b.Time {
			return rows[i].SessionID+string(rows[i].Event) < rows[j].SessionID+string(rows[j].Event)
		}
		return a.Time < b.Time
	})
	return rows
}

// Only native present invalidations enter the shared Host SSE. No Team state,
// group-member tool events, reasoning or private final text is projected here.
func pollNativePresentations(ctx context.Context, sessions func() map[string]NativePresentationRuntime, cursors map[string]*uint64, send func(hostStreamEvent) error) error {
	if sessions == nil {
		return nil
	}
	for id, s := range sessions() {
		for {
			events, err := s.Runtime.DurableEventsAfter(cursors[id], 100)
			if err != nil {
				return err
			}
			changed := false
			for _, event := range events {
				seq := event.Seq
				cursors[id] = &seq
				changed = changed || event.Type == "deliverables/presented"
			}
			if changed {
				if err := send(hostStreamEvent{Type: "team.presentation", Data: map[string]string{"teamId": s.TeamID, "sessionId": id, "type": "presentation"}}); err != nil {
					return err
				}
			}
			if len(events) < 100 {
				break
			}
			if err := ctx.Err(); err != nil {
				return err
			}
		}
	}
	return nil
}
