package httpapi

import (
	"context"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"
)

// sessionLocks orders changes to one chat without delaying any other chat.
type sessionLocks struct {
	mu   sync.Mutex
	held map[string]*sessionLock
}

type sessionLock struct {
	slot  chan struct{}
	users int
}

// lock reports false when the request ended while it waited.
func (l *sessionLocks) lock(ctx context.Context, id string) (func(), bool) {
	l.mu.Lock()
	if l.held == nil {
		l.held = map[string]*sessionLock{}
	}
	entry := l.held[id]
	if entry == nil {
		entry = &sessionLock{slot: make(chan struct{}, 1)}
		l.held[id] = entry
	}
	entry.users++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if entry.users--; entry.users == 0 {
			delete(l.held, id)
		}
	}
	select {
	case entry.slot <- struct{}{}:
		return func() { <-entry.slot; leave() }, true
	case <-ctx.Done():
		leave()
		return nil, false
	}
}

// runtimeOrders reports requests that a running Agent already orders itself.
// They must reach it while another request for the same chat is unfinished.
func runtimeOrders(method, suffix string) bool {
	return method == http.MethodPost && (suffix == "commands/compact" || strings.HasPrefix(suffix, "turns/") && strings.HasSuffix(suffix, "/cancel")) ||
		strings.HasPrefix(suffix, "queue/")
}

// receiveUpload takes in a whole multipart message before the chat is locked,
// so a slow connection holds up nothing else. The caller closes the new body.
func receiveUpload(w http.ResponseWriter, r *http.Request) (func(), error) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" || r.ContentLength > maxCreatorInputRequestBytes {
		return func() {}, nil // The message handler rejects an oversized request.
	}
	file, err := os.CreateTemp("", "go-bot-upload-")
	if err != nil {
		return nil, err
	}
	_ = os.Remove(file.Name())
	done := func() { _ = file.Close() }
	size, err := io.Copy(file, http.MaxBytesReader(w, r.Body, maxCreatorInputRequestBytes))
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		done()
		return nil, err
	}
	r.Body, r.ContentLength = io.NopCloser(file), size
	return done, nil
}
