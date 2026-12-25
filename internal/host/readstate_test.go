package host

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	"kami/internal/topics"
)

// readDevice is a client that follows the Host stream and believes its last count.
type readDevice struct {
	mu     sync.Mutex
	states []httpapi.ChatRead
}

func (d *readDevice) last() (httpapi.ChatRead, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.states) == 0 {
		return httpapi.ChatRead{}, 0
	}
	return d.states[len(d.states)-1], len(d.states)
}

func followReads(t *testing.T, server *httptest.Server, chat string) *readDevice {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/host/stream", nil)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(response.Body)
	lines.Buffer(nil, 4<<20)
	if !lines.Scan() { // The stream listens for Host events before it writes anything.
		t.Fatal(lines.Err())
	}
	device, done := &readDevice{}, make(chan struct{})
	t.Cleanup(func() { stop(); <-done; response.Body.Close() })
	go func() {
		defer close(done)
		for lines.Scan() {
			var event struct {
				SessionID, Type string
				Data            json.RawMessage
			}
			data, ok := strings.CutPrefix(lines.Text(), "data: ")
			if !ok || json.Unmarshal([]byte(data), &event) != nil || event.Type != "chat.read" || event.SessionID != chat {
				continue
			}
			var state httpapi.ChatRead
			if json.Unmarshal(event.Data, &state) == nil {
				device.mu.Lock()
				device.states = append(device.states, state)
				device.mu.Unlock()
			}
		}
	}()
	return device
}

func TestTwoDevicesReportReadingOutOfOrderAndAgree(t *testing.T) {
	root := t.TempDir()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		backgroundResponse(w, backgroundText("Here you are."))
	}))
	t.Cleanup(func() { backend.CloseClientConnections(); backend.Close() })
	f := newBackgroundFixture(t, root, uuid.NewString(), backend.URL)
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, ".dsh", "storages", "topics.json"),
		topicChats{native: f.native, root: root, claim: (&sessionformat.ProcessClaims{}).Acquire})
	if err := service.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	topic, err := service.Get("work")
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(root, ".dsh", "storages", "readstate.json")
	open := func() *readState {
		t.Helper()
		reads, err := openReadState(saved, f.native, func(ctx context.Context, id string) (string, error) {
			header, err := findHostSession(ctx, root, id)
			if err != nil {
				return "", err
			}
			return sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: header.CWD}.Path(id)
		})
		if err != nil {
			t.Fatal(err)
		}
		return reads
	}
	reads := open()
	build := f.native.Build
	f.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			reads.follow(runtime)
		}
		return runtime, err
	}
	options := httpapi.NativeWorkerHTTPOptions{Topics: service, Duties: dutiesFor(t, service), ReadState: reads}
	server := httptest.NewServer(httpapi.NewNativeHostHTTP(f.native, options))
	t.Cleanup(server.Close)
	phone, laptop := followReads(t, server, topic.SessionID), followReads(t, server, topic.SessionID)

	call := func(handler http.Handler, method, path, body string, want int, value any) {
		t.Helper()
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest(method, path, strings.NewReader(body)))
		if out.Code != want {
			t.Errorf("%s %s %s: %d %s", method, path, body, out.Code, out.Body)
		} else if value != nil {
			if err := json.Unmarshal(out.Body.Bytes(), value); err != nil {
				t.Error(err)
			}
		}
	}
	mark := func(seq uint64) (state httpapi.ChatRead) {
		t.Helper()
		call(server.Config.Handler, "PUT", "/v1/sessions/"+topic.SessionID+"/read", fmt.Sprintf(`{"seq":%d}`, seq), 200, &state)
		return state
	}
	// A list of chats, and the topics, as a client reads them after a reconnect.
	listed := func(handler http.Handler) (chat, header httpapi.ChatUnread) {
		t.Helper()
		var page httpapi.UserSessionPage
		call(handler, "GET", "/v1/sessions?limit=100", "", 200, &page)
		for _, row := range page.Sessions {
			if row.SessionID == topic.SessionID {
				chat = row.ChatUnread
			}
		}
		var rows struct {
			Topics []struct {
				Slug string
				httpapi.ChatUnread
			}
		}
		call(handler, "GET", "/v1/topics", "", 200, &rows)
		for _, row := range rows.Topics {
			if row.Slug == topic.Slug {
				header = row.ChatUnread
			}
		}
		return chat, header
	}
	settle := func(unread int) {
		t.Helper()
		waitBackground(t, func() bool {
			a, seenA := phone.last()
			b, seenB := laptop.last()
			return seenA > 0 && seenA == seenB && a.Unread == unread && b.Unread == unread
		})
	}

	chat, err := f.native.Activate(f.ctx, topic.SessionID, true)
	if err != nil {
		t.Fatal(err)
	}
	var replies []uint64
	say := func() {
		t.Helper()
		before := len(replies)
		if _, err := chat.SubmitText(f.ctx, "One more, please."); err != nil {
			t.Fatal(err)
		}
		waitBackground(t, func() bool {
			events, err := chat.DurableSessionEvents()
			if err != nil {
				t.Fatal(err)
			}
			replies = nil
			for _, event := range events {
				if event.Type == "assistant/message" {
					replies = append(replies, event.Seq)
				}
			}
			return len(replies) == before+1 && chat.OpenTurn() == 0
		})
	}
	for range 6 {
		say()
	}
	settle(6)

	// The laptop is further on when the phone's older report comes in.
	if state := mark(replies[2]); state.Unread != 3 || state.ReadSeq == nil || *state.ReadSeq != replies[2] {
		t.Fatalf("%+v", state)
	}
	if state := mark(replies[0]); state.Unread != 3 || *state.ReadSeq != replies[2] {
		t.Fatalf("a slow device took the mark back: %+v", state)
	}
	settle(3)

	// Reports that cross on their way must not leave an older count on a device.
	var both sync.WaitGroup
	for start := range uint64(4) {
		both.Go(func() {
			for seq := replies[2] + start; seq <= replies[5]+start; seq += 4 {
				mark(seq)
			}
		})
	}
	both.Wait()
	settle(0)
	if chat, header := listed(server.Config.Handler); chat.Unread != 0 || header.Unread != 0 || chat.LastMessageAt == nil || header.LastMessageAt == nil {
		t.Fatalf("%+v %+v", chat, header)
	}

	// What is not written yet cannot have been read.
	mark(1 << 40)
	say()
	settle(1)
	for _, device := range []*readDevice{phone, laptop} {
		device.mu.Lock()
		var seqs []uint64
		for _, state := range device.states {
			if state.ReadSeq != nil {
				seqs = append(seqs, *state.ReadSeq)
			}
		}
		if len(seqs) < 5 || !slices.IsSorted(seqs) {
			t.Errorf("a device was told an older position after a newer one: %v", seqs)
		}
		device.mu.Unlock()
	}

	// A restart keeps the position, and counts a chat that is not running.
	if err := f.native.StopSession(f.ctx, topic.SessionID); err != nil {
		t.Fatal(err)
	}
	reads = open()
	options.ReadState = reads
	again := httpapi.NewNativeHostHTTP(f.native, options)
	for range 2 {
		if chat, header := listed(again); chat.Unread != 1 || header.Unread != 1 {
			t.Fatalf("%+v %+v", chat, header)
		}
	}
	path := "/v1/sessions/" + topic.SessionID + "/read"
	call(again, "PUT", path, `{}`, 400, nil)
	call(again, "PUT", path, `{"seq":-1}`, 400, nil)
	call(again, "PUT", "/v1/sessions/"+uuid.NewString()+"/read", `{"seq":1}`, 404, nil)
	if err := reads.deleted(topic.SessionID); err != nil {
		t.Fatal(err)
	}
	if state, err := open().Read(t.Context(), topic.SessionID); err != nil || state.ReadSeq != nil || state.Unread != 7 {
		t.Fatalf("%+v %v", state, err)
	}
}
