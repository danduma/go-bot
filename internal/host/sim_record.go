//go:build sim

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
	sessionformat "kami/harness/session"
	"kami/internal/proactive"
)

// Purposes of a request. Most go to a model.
const (
	forChat       = "chat"
	forTitle      = "title"
	forCompaction = "compaction"
	forRecall     = "recall"
	forBackground = "background"
	forCheck      = "check"
	forApp        = "app"    // kami.ask; the chat is then the ID of the app.
	forWorker     = "worker" // a message to a coding agent; the chat is then the ID of the task.
)

// recordedRequest is one line of requests.jsonl.
type recordedRequest struct {
	Number  int    `json:"n"`
	At      string `json:"at"` // simulated
	Purpose string `json:"purpose"`
	Chat    string `json:"chat"`
	Parent  string `json:"parent,omitempty"` // the chat that a worker works for
	// About is the conversation that the background Agent has summarized.
	About string          `json:"about,omitempty"`
	Body  json.RawMessage `json:"body"` // as sent, without the sign-in
}

// requestRecord writes down everything that a model is given, in the order in
// which it leaves the Host. A repeated attempt is another request.
type requestRecord struct {
	mu     sync.Mutex
	file   *os.File
	number int
}

func openRequestRecord(path string) (*requestRecord, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	written, err := io.ReadAll(file)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	// A request is sent after its line is complete. The Host was killed while
	// it wrote an incomplete one, so no model got that request.
	complete := int64(bytes.LastIndexByte(written, '\n') + 1)
	if err := file.Truncate(complete); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if _, err := file.Seek(complete, io.SeekStart); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &requestRecord{file: file, number: bytes.Count(written, []byte("\n"))}, nil
}

func (r *requestRecord) add(request recordedRequest) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	request.Number, request.At = r.number+1, clock.Now().UTC().Format(time.RFC3339Nano)
	var line bytes.Buffer
	encoder := json.NewEncoder(&line) // It ends the line.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(request); err != nil {
		return err
	}
	if _, err := r.file.Write(line.Bytes()); err != nil {
		return err
	}
	r.number++
	return nil
}

type recordingTransport struct {
	record *requestRecord
	next   http.RoundTripper
}

// RoundTrip does not send what it cannot record, since every later finding
// rests on the record being complete.
func (t recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	request, err := describeRequest(r.Context())
	if err != nil {
		return nil, err
	}
	if r.Body == nil {
		return nil, errors.New("record a model request: it has no body")
	}
	body, err := io.ReadAll(r.Body)
	if err = errors.Join(err, r.Body.Close()); err != nil {
		return nil, err
	}
	request.Body = body
	if err := t.record.add(request); err != nil {
		return nil, fmt.Errorf("record a model request: %w", err)
	}
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(body))
	return t.next.RoundTrip(r)
}

func describeRequest(ctx context.Context) (recordedRequest, error) {
	caller, ok := agent.ModelCallerFromContext(ctx)
	if !ok {
		return recordedRequest{}, errors.New("record a model request: no conversation made it")
	}
	request := recordedRequest{Chat: caller.ID, Parent: caller.ParentSession}
	if about, ok := ctx.Value(summarizedKey{}).(string); ok {
		request.Purpose, request.About = forBackground, about
		return request, nil
	}
	switch purpose := agent.ModelCallOptionsFromContext(ctx).Purpose; purpose {
	case "":
		request.Purpose = forChat
		switch caller.AgentPreset {
		case proactive.PresetID:
			request.Purpose = forBackground
		case checkerPresetID:
			// The checker's own session is not kept, so the chat is the one it reads.
			request.Purpose, request.Chat, request.Parent = forCheck, caller.ParentSession, ""
		}
	case "session-title":
		request.Purpose = forTitle
	case "compaction":
		request.Purpose = forCompaction
	case "recall":
		request.Purpose = forRecall
	case "app-ask":
		request.Purpose = forApp
	default:
		return request, fmt.Errorf("record a model request: %q is a new purpose", purpose)
	}
	return request, nil
}

type summarizedKey struct{}

// summarizing marks the requests with which the background Agent reads another
// conversation before its own turn.
func summarizing(ctx context.Context, b *backgroundService, conversation sessionformat.Header) context.Context {
	if b.service == nil {
		return ctx // Only in a test of the summaries alone; the record would refuse the request.
	}
	ctx = agent.WithModelCaller(ctx, sessionformat.Header{ID: b.service.Snapshot().SessionID, AgentPreset: proactive.PresetID})
	return context.WithValue(ctx, summarizedKey{}, conversation.ID)
}
