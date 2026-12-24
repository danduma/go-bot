//go:build sim

package host

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/harness/schedule"
	sessionformat "kami/harness/session"
)

// scriptedModel answers like a model and keeps the time that each request told it.
type scriptedModel struct {
	t        *testing.T
	arrange  time.Time // when the background Agent asks to continue
	mu       sync.Mutex
	told     map[string][]time.Time // by "chat" and "background"
	arranged bool
}

var collectedTime = regexp.MustCompile(`collectedAt\\*":\\*"([^"\\]+)`)

var sampledTime = regexp.MustCompile(`Time sampled while preparing turn \d+, step \d+: ([0-9T:-]{19}[+-]\d\d:\d\d)`)

func (m *scriptedModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if strings.Contains(string(body), "Summarize the conversation ABOVE as historical evidence") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "summary", "status": "completed", "output": backgroundText("The owner asked about a trip.")})
		return
	}
	samples := sampledTime.FindAllStringSubmatch(string(body), -1)
	if len(samples) == 0 {
		m.t.Errorf("the model was not told the time: %s", body)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	last, err := time.Parse(time.RFC3339, samples[len(samples)-1][1])
	if err != nil {
		m.t.Error(err)
	}
	who := "chat"
	if strings.Contains(string(body), `"name":"background_progress"`) {
		who = "background"
		// Its summaries of the conversations were collected for this run.
		collected := collectedTime.FindAllStringSubmatch(string(body), -1)
		if len(collected) == 0 || collected[len(collected)-1][1] != proactiveHistoricalTime(last.UnixMilli()) {
			m.t.Errorf("summaries were collected at %q, but it is %s", collected, last)
		}
	}
	m.mu.Lock()
	m.told[who] = append(m.told[who], last)
	first := who == "background" && !m.arranged
	m.arranged = m.arranged || first
	m.mu.Unlock()
	if first {
		backgroundResponse(w, backgroundCall("background_progress", map[string]string{"operation": "create", "at": m.arrange.Format(time.RFC3339), "purpose": "Check the trip again."}))
		return
	}
	backgroundResponse(w, backgroundText("Understood."))
}

func (m *scriptedModel) wasTold(who string, at time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.told[who], at.Equal)
}

func TestEverythingShowsTheSimulatedDate(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	wrote, continues, reminded, end := start.Add(24*time.Hour), start.Add(49*time.Hour+30*time.Minute), start.Add(54*time.Hour), start.Add(72*time.Hour)

	model := &scriptedModel{t: t, arrange: continues, told: map[string][]time.Time{}}
	backend := httptest.NewServer(model)
	defer backend.Close()
	main := uuid.NewString()
	root := t.TempDir()
	f := newBackgroundFixture(t, root, main, backend.URL)
	runtime, err := f.native.Activate(f.ctx, main, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, 60*time.Second)
	defer cancel()
	// A schedule only puts a message in the inbox. The turn runs on its own.
	settle := func(ctx context.Context) error {
		for {
			if activity, err := runtime.Activity(); err != nil || activity.Idle {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Millisecond):
			}
		}
	}
	advance := func(to time.Time) {
		t.Helper()
		if err := clock.Advance(ctx, to, settle); err != nil {
			t.Fatal(err)
		}
	}

	advance(wrote)
	if _, err := runtime.SubmitText(ctx, "When is my trip?"); err != nil {
		t.Fatal(err)
	}
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	if _, err := f.native.Schedule.CreateFor(ctx, main, func(now time.Time) (schedule.Record, error) {
		return schedule.NewAfter("reminder", "Trip", "Remind me to pack", int64(reminded.Sub(wrote)/time.Second), now)
	}); err != nil {
		t.Fatal(err)
	}
	advance(end)

	// The time the model sees.
	if !model.wasTold("chat", wrote) || !model.wasTold("chat", reminded) {
		t.Errorf("the chat was told %v, want %s and %s", model.told["chat"], wrote, reminded)
	}
	if !model.wasTold("background", wrote) || !model.wasTold("background", continues) {
		t.Errorf("the background Agent was told %v, want %s and %s", model.told["background"], wrote, continues)
	}
	// The schedule and the background run.
	task, err := f.native.Schedule.ViewTask("reminder")
	if err != nil || task.LastDelivery == nil {
		t.Fatalf("the reminder was not delivered: %+v %v", task, err)
	}
	if at, _ := time.Parse(time.RFC3339, task.LastDelivery.DeliveredAt); !at.Equal(reminded) {
		t.Errorf("the reminder was delivered at %s, want %s", at, reminded)
	}
	state := f.b.service.Snapshot()
	if state.LastError != "" || state.LastRunStartedAt < continues.UnixMilli() || state.LastRunStartedAt > end.UnixMilli() || len(state.Progress) != 0 {
		t.Errorf("unexpected background state %+v", state)
	}
	// The messages, and every other stamp in the two journals.
	chat, err := runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]time.Time{"When is my trip?": wrote, "Remind me to pack": reminded} {
		index := slices.IndexFunc(chat, func(e sessionformat.Event) bool {
			return e.Type == "user/message" && strings.Contains(string(e.Data), text)
		})
		if index < 0 || chat[index].Time != want.UnixMilli() {
			t.Errorf("message %q is missing or not stamped %s", text, want)
		}
	}
	background, err := f.b.artifact(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	// The creation dates, which the list and the search of chats go by.
	created := uuid.NewString()
	if _, err := f.native.Activate(ctx, created, false); err != nil {
		t.Fatal(err)
	}
	headers := map[string]time.Time{main: start, created: end}
	for id, want := range headers {
		if header, err := findHostSession(ctx, root, id); err != nil || header.CreatedAt != want.UnixMilli() {
			t.Errorf("chat was created at %s, want %s (%v)", time.UnixMilli(header.CreatedAt).UTC(), want, err)
		}
	}
	if background.Header.CreatedAt != wrote.UnixMilli() {
		t.Errorf("the background chat was created at %s", time.UnixMilli(background.Header.CreatedAt).UTC())
	}
	stamp := regexp.MustCompile(`"time":(\d+)`)
	for _, event := range append(slices.Clone(chat), background.Events...) {
		stamps := []int64{event.Time}
		for _, match := range stamp.FindAllStringSubmatch(string(event.Data), -1) {
			at, _ := strconv.ParseInt(match[1], 10, 64)
			stamps = append(stamps, at)
		}
		for _, at := range stamps {
			if at < start.UnixMilli() || at > end.UnixMilli() {
				t.Errorf("%s is stamped %s", event.Type, time.UnixMilli(at).UTC())
			}
		}
	}
}
