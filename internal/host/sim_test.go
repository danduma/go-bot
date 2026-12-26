//go:build sim

package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
	sessionformat "kami/harness/session"
	"kami/internal/proactive"
)

// The Host as a whole is tested from outside, by sim/tests/test_host.py.

func TestRequestRecordIsCompleteAndInOrder(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	received := []string{}
	model := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received = append(received, string(body))
	}))
	defer model.Close()
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	// The Host was killed while it wrote the second line.
	if err := os.WriteFile(path, []byte(`{"n":1}`+"\n"+`{"n":2,"bo`), 0o600); err != nil {
		t.Fatal(err)
	}
	record, err := openRequestRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: recordingTransport{record, http.DefaultTransport}}
	send := func(ctx context.Context, body string) error {
		request, _ := http.NewRequestWithContext(ctx, "POST", model.URL, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer secret")
		response, err := client.Do(request)
		if err == nil {
			response.Body.Close()
		}
		return err
	}
	chat := agent.WithModelCaller(t.Context(), sessionformat.Header{ID: "chat"})
	purpose := func(ctx context.Context, purpose string) context.Context {
		return agent.WithModelCallOptions(ctx, agent.ModelCallOptions{Purpose: purpose})
	}
	child := agent.WithModelCaller(t.Context(), sessionformat.Header{ID: "child", ParentSession: "chat"})
	background := agent.WithModelCaller(t.Context(), sessionformat.Header{ID: "own", AgentPreset: proactive.PresetID})
	checker := agent.WithModelCaller(t.Context(), sessionformat.Header{ID: "own", ParentSession: "chat", AgentPreset: checkerPresetID})
	for i, ctx := range []context.Context{chat, purpose(chat, "session-title"), purpose(chat, "compaction"), child, background, purpose(background, "compaction"), purpose(chat, "app-ask"), checker} {
		if err := send(ctx, `{"text":"<`+string(rune('a'+i))+`>"}`); err != nil {
			t.Fatal(err)
		}
	}
	// What cannot be recorded truly is not sent.
	for name, ctx := range map[string]context.Context{"from nobody": t.Context(), "for a new purpose": purpose(chat, "horoscope")} {
		if err := send(ctx, `{}`); err == nil {
			t.Errorf("a request %s was sent", name)
		}
	}
	if err := send(chat, `not JSON`); err == nil {
		t.Error("a request that the record cannot hold was sent")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") {
		t.Error("the record holds the sign-in")
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")[1:]
	want := []recordedRequest{{Purpose: "chat", Chat: "chat"}, {Purpose: "title", Chat: "chat"}, {Purpose: "compaction", Chat: "chat"},
		{Purpose: "chat", Chat: "child", Parent: "chat"}, {Purpose: "background", Chat: "own"}, {Purpose: "compaction", Chat: "own"}, {Purpose: "app", Chat: "chat"}, {Purpose: "check", Chat: "chat"}}
	if len(lines) != len(want) || len(received) != len(want) {
		t.Fatalf("%d lines and %d requests, want %d", len(lines), len(received), len(want))
	}
	for i, line := range lines {
		var got recordedRequest
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatal(err)
		}
		if got.Number != i+2 || got.At != "2031-03-04T08:00:00Z" || got.Purpose != want[i].Purpose || got.Chat != want[i].Chat || got.Parent != want[i].Parent || string(got.Body) != received[i] {
			t.Errorf("line %d is %s", i, line)
		}
	}
}

func TestAFailureIsToldOnceAndSurvivesAStop(t *testing.T) {
	t.Cleanup(clock.Start(time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)))
	path := filepath.Join(t.TempDir(), "failures.json")
	open := func() *failureList {
		t.Helper()
		l, err := openFailureList(path)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	expect := func(l *failureList, when string, want ...string) {
		t.Helper()
		if got, err := l.tell(); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v", when, got, err)
		}
	}
	first := open()
	host, stop := context.WithCancel(t.Context())
	first.until(host)
	first.add("a turn failed")
	first.add("a title failed")
	stop()
	first.add("broken off by the stop")
	second := open()
	expect(second, "after a stop", "2031-03-04T08:00:00Z: a turn failed", "2031-03-04T08:00:00Z: a title failed")
	expect(second, "told already")
	expect(open(), "after another stop")
}

func TestSimulationBeginsWhereItEnded(t *testing.T) {
	folder := t.TempDir()
	s := &simulation{clockFile: filepath.Join(folder, "clock")}
	begin := func(at string) (string, error) {
		t.Setenv(simTime, at)
		now, err := s.beginning()
		return now.UTC().Format(time.RFC3339), err
	}
	if _, err := begin(""); err == nil {
		t.Error("began without a time")
	}
	if now, err := begin("2031-03-04T08:00:00Z"); err != nil || now != "2031-03-04T08:00:00Z" {
		t.Error(now, err)
	}
	if err := os.WriteFile(s.clockFile, []byte("2031-03-05T08:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if now, err := begin(""); err != nil || now != "2031-03-05T08:00:00Z" {
		t.Error(now, err)
	}
	if now, err := begin("2031-04-01T00:00:00Z"); err != nil || now != "2031-04-01T00:00:00Z" {
		t.Error(now, err)
	}
	if _, err := begin("2031-03-04T08:00:00Z"); err == nil {
		t.Error("went back in time")
	}
}

func TestARunWithoutThePresentRefusesToolsAtTheProvider(t *testing.T) {
	sent := 0
	model := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); strings.Contains(string(body), "model") {
			sent++
		}
	}))
	defer model.Close()
	ask := func(p *present, tools string) error {
		request, _ := http.NewRequest("POST", model.URL, strings.NewReader(`{"model":"m","tools":`+tools+`}`))
		response, err := p.only(http.DefaultTransport).RoundTrip(request)
		if err == nil {
			response.Body.Close()
		}
		return err
	}
	closed, open := &present{closed: true}, &present{}
	allowed := []string{`[]`, `[{"type":"function","name":"read"}]`, `[{"name":"read"}]`, `[{"type":"custom","name":"apply_patch"}]`}
	for i, tools := range allowed {
		if err := ask(closed, tools); err != nil || sent != i+1 {
			t.Errorf("%s: %v, %d requests arrived", tools, err, sent)
		}
	}
	for _, tools := range []string{`[{"type":"web_search"}]`, `[{"type":"function","name":"read"},{"type":"web_search_20250305","name":"web_search"}]`} {
		if err := ask(closed, tools); err == nil || sent != len(allowed) {
			t.Errorf("%s was sent", tools)
		}
	}
	if err := ask(open, `[{"type":"web_search"}]`); err != nil || sent != len(allowed)+1 {
		t.Errorf("a run with the internet lost its provider's search: %v", err)
	}
}

func TestARunThatBeganWithoutThePresentStaysSo(t *testing.T) {
	state := t.TempDir()
	begin := func(present, reachable string) bool {
		t.Helper()
		t.Setenv(simPresent, present)
		t.Setenv("KAMI_SIM_REACHABLE", reachable)
		p, err := openPresent(state)
		if err != nil {
			t.Fatal(err)
		}
		return p.closed
	}
	if !begin("off", `["the model"]`) || !begin("", `["the model"]`) {
		t.Error("the run can reach today's internet")
	}
	raw, err := os.ReadFile(filepath.Join(state, conditionsFile))
	if err != nil || !strings.Contains(string(raw), `"present":"off"`) || !strings.Contains(string(raw), `"reachable":["the model"]`) {
		t.Errorf("%s, %v", raw, err)
	}
	t.Setenv("KAMI_SIM_REACHABLE", "")
	if _, err := openPresent(state); err == nil {
		t.Error("began without knowing what it can reach")
	}
}

func TestASecretEndsTheRun(t *testing.T) {
	const secret = "1//0gVery-long/refresh+token"
	sent := 0
	model := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent++ }))
	defer model.Close()
	ask := func(g *guard, body string) error {
		request, _ := http.NewRequest("POST", model.URL, strings.NewReader(body))
		response, err := guardedTransport{g, http.DefaultTransport}.RoundTrip(request)
		if err == nil {
			response.Body.Close()
		}
		return err
	}
	known := func() []string { return []string{"", "scripted", secret} }
	calm := &guard{known: known}
	if err := ask(calm, `{"text":"a scripted answer"}`); err != nil || sent != 1 {
		t.Error("an ordinary request was refused", err)
	}
	for _, form := range []string{secret, url.QueryEscape(secret), base64.StdEncoding.EncodeToString([]byte("a: " + secret)), base64.URLEncoding.EncodeToString([]byte("ab: " + secret)), base64.StdEncoding.EncodeToString([]byte("abc: " + secret))} {
		g := &guard{known: known}
		if err := ask(g, `{"text":"`+form+`"}`); err == nil {
			t.Errorf("%s was sent", form)
		}
		if err := ask(g, `{}`); err == nil {
			t.Error("the run went on")
		}
	}
	if sent != 1 {
		t.Error(sent, "requests arrived")
	}
}
