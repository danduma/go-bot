package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go-bot/harness/content"
	"go-bot/providers/image/codex"
)

const thread = "01a29e98-d821-7481-bfe7-59395cd2ef0e"

func fakeCodex(t *testing.T, script string) *server {
	t.Helper()
	home := t.TempDir()
	binary := filepath.Join(home, "codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nHOME_DIR='"+home+"'\nprintf '%s\\n' \"$@\" > \"$HOME_DIR/args\"\ncat > \"$HOME_DIR/stdin\"\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return &server{binary: binary, model: "fixture", home: home, slots: make(chan struct{}, 1)}
}

func call(t *testing.T, s *server, header bool, input codex.Request) (int, codex.Response) {
	t.Helper()
	body, _ := json.Marshal(input)
	request := httptest.NewRequest("POST", codex.Path, bytes.NewReader(body))
	if header {
		request.Header.Set(codex.Header, "1")
	}
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, request)
	var response codex.Response
	_ = json.Unmarshal(recorder.Body.Bytes(), &response)
	return recorder.Code, response
}

func TestGeneratesOnePictureWithoutOtherTools(t *testing.T) {
	s := fakeCodex(t, `echo '{"type":"thread.started","thread_id":"`+thread+`"}'
mkdir -p "$HOME_DIR/generated_images/`+thread+`"; printf picture > "$HOME_DIR/generated_images/`+thread+`/a.png"
echo '{"type":"item.completed","item":{"type":"agent_message","text":"DONE"}}'
`)
	code, response := call(t, s, true, codex.Request{Prompt: "--help a boat", References: []content.ImageInput{{MIMEType: "image/jpeg", Data: []byte("x")}}})
	if code != 200 || string(response.Image) != "picture" || response.Error != "" {
		t.Fatalf("picture: %d %+v", code, response)
	}
	raw, _ := os.ReadFile(filepath.Join(s.home, "args"))
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for _, name := range []string{"shell_tool", "unified_exec", "view_image", "apps", "plugins"} {
		if i := slices.Index(args, name); i < 1 || args[i-1] != "--disable" {
			t.Fatalf("%s stays available: %v", name, args)
		}
	}
	if strings.Contains(string(raw), "boat") || !slices.Contains(args, "read-only") || args[len(args)-1] != "-" {
		t.Fatalf("prompt reached the command line or sandbox is missing: %v", args)
	}
	stdin, _ := os.ReadFile(filepath.Join(s.home, "stdin"))
	if !strings.HasSuffix(string(stdin), "--help a boat") {
		t.Fatalf("prompt: %q", stdin)
	}
	if _, err := os.Stat(filepath.Join(s.home, "generated_images", thread)); !os.IsNotExist(err) {
		t.Fatal("the Codex copy was kept")
	}
}

func TestReportsFailures(t *testing.T) {
	refused := fakeCodex(t, `echo '{"type":"thread.started","thread_id":"`+thread+`"}'
echo '{"type":"turn.failed","error":{"message":"usage limit reached"}}'
exit 1
`)
	if _, response := call(t, refused, true, codex.Request{Prompt: "boat"}); response.Error != "usage limit reached" || response.Image != nil {
		t.Fatalf("refusal: %+v", response)
	}
	if _, response := call(t, fakeCodex(t, "exit 1\n"), true, codex.Request{Prompt: "boat"}); !strings.Contains(response.Error, "signed in") {
		t.Fatalf("missing login: %+v", response)
	}
	if code, _ := call(t, refused, false, codex.Request{Prompt: "boat"}); code != 404 {
		t.Fatalf("call without the header: %d", code)
	}
}

func TestRemovesThePictureOfACancelledRequest(t *testing.T) {
	s := fakeCodex(t, `echo '{"type":"thread.started","thread_id":"`+thread+`"}'
mkdir -p "$HOME_DIR/generated_images/`+thread+`"; printf picture > "$HOME_DIR/generated_images/`+thread+`/a.png"
exec sleep 30
`)
	folder := filepath.Join(s.home, "generated_images", thread)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(folder, "a.png")); err == nil {
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	if _, err := s.generate(ctx, codex.Request{Prompt: "a boat"}); err == nil {
		t.Fatal("a cancelled request returned a picture")
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatal("the picture of a cancelled request was kept")
	}
}
