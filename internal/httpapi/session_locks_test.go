package httpapi

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSessionLocksDelayOnlyTheSameChat(t *testing.T) {
	var locks sessionLocks
	unlock, _ := locks.lock(context.Background(), "a")
	other, ok := locks.lock(context.Background(), "b")
	if !ok {
		t.Fatal("another chat was delayed")
	}
	other()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, ok := locks.lock(ctx, "a"); ok {
		t.Fatal("two changes to one chat ran together")
	}
	unlock()
	again, ok := locks.lock(context.Background(), "a")
	if !ok {
		t.Fatal("the lock was not released")
	}
	again()
	if len(locks.held) != 0 {
		t.Fatalf("unused locks were kept: %d", len(locks.held))
	}
}

func TestStopIsNotOrderedBehindOtherRequests(t *testing.T) {
	for path, want := range map[string]bool{"turns/3/cancel": true, "commands/compact": true, "queue/m/steer": true, "queue/m": true, "messages": false, "permissions": false, "title": false} {
		if got := runtimeOrders("POST", path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func TestUploadIsReceivedBeforeTheChatIsLocked(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/sessions/x/messages", strings.NewReader("--b\r\nwhole\r\n--b--"))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	source := r.Body
	done, err := receiveUpload(httptest.NewRecorder(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if rest, _ := io.ReadAll(source); len(rest) != 0 {
		t.Fatal("the upload was still open")
	}
	if body, _ := io.ReadAll(r.Body); string(body) != "--b\r\nwhole\r\n--b--" {
		t.Fatalf("body changed: %q", body)
	}
}
