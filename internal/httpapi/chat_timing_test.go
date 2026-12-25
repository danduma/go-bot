package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kami/internal/hostruntime"
)

func TestChatTimingIsOneLineInTheHostLog(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	handler := NewNativeHostHTTP(&hostruntime.NativeHost{}, NativeWorkerHTTPOptions{})
	send := func(method, body string) int {
		log.Reset()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, chatTimingsPath, strings.NewReader(body)))
		return response.Code
	}

	if code := send(http.MethodPost, `{"client":"ios","kind":"plain","end":"finished","bubble":12,"sign":0,"emoji":610,"text":840,"finished":2100}`); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if line := log.String(); strings.Count(line, "\n") != 1 || !strings.Contains(line, `msg="chat timing" client=ios kind=plain end=finished bubble=12 sign=0 emoji=610 text=840 finished=2100`) {
		t.Fatalf("log: %q", line)
	}
	// A mark that was not seen is absent, not zero.
	if code := send(http.MethodPost, `{"client":"web","kind":"queued","end":"left","bubble":12}`); code != http.StatusNoContent || !strings.HasSuffix(log.String(), "end=left bubble=12\n") {
		t.Fatalf("%d %q", code, log.String())
	}

	// The log takes nothing that could say what a message was about.
	for _, body := range []string{
		``, `{}`, `[]`, `{"client":"web","kind":"plain","end":"left"}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":1,"text2":"secret"}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":"secret"}`,
		`{"client":"secret","kind":"plain","end":"finished","bubble":1}`,
		`{"client":"web","kind":"secret","end":"finished","bubble":1}`,
		`{"client":"web","kind":"plain","end":"secret","bubble":1}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":1,"emoji":"🚆"}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":-1}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":1.5}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":86400001}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":1}{"secret":1}`,
		`{"client":"web","kind":"plain","end":"finished","bubble":1` + strings.Repeat(" ", 2000) + `}`,
	} {
		if code := send(http.MethodPost, body); code != http.StatusBadRequest || log.Len() != 0 {
			t.Errorf("%s: %d %q", body, code, log.String())
		}
	}
	if code := send(http.MethodGet, ""); code != http.StatusMethodNotAllowed {
		t.Fatal(code)
	}
}

func TestChatTimingsCannotFloodTheHostLog(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	handler := NewNativeHostHTTP(&hostruntime.NativeHost{}, NativeWorkerHTTPOptions{})
	written, refused := 0, 0
	for range 1000 {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, chatTimingsPath, strings.NewReader(`{"client":"web","kind":"plain","end":"left","bubble":1}`)))
		switch response.Code {
		case http.StatusNoContent:
			written++
		case http.StatusTooManyRequests:
			refused++
		default:
			t.Fatal(response.Code)
		}
	}
	// A person who sends quickly from a few devices stays far below this.
	if written < 60 || refused < 500 || strings.Count(log.String(), "\n") != written {
		t.Fatalf("written %d, refused %d, lines %d", written, refused, strings.Count(log.String(), "\n"))
	}
}
