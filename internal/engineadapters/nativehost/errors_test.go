package nativehost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/harness/agent"
	sessionformat "go-bot/harness/session"
	"go-bot/internal/hostruntime"
	"go-bot/internal/modeldata"
	"go-bot/internal/modelsettings"
	"go-bot/thirdparty/llm"
)

func TestNativeErrorClassificationDoesNotExposeDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"configuration", modelsettings.ErrUnconfigured, "configuration_required"},
		{"model", modelsettings.ErrUnavailable, "model_unavailable"},
		{"permission", os.ErrPermission, "permission_denied"},
		{"timeout", context.DeadlineExceeded, "timeout"},
		{"authentication", &llm.ModelError{Code: llm.ModelErrorAuthenticationFailed, Cause: errors.New("secret-provider-body")}, "authentication_required"},
		{"quota", &llm.ModelError{Code: llm.ModelErrorBillingOrQuotaExhausted}, "quota_exceeded"},
		{"unknown", errors.New("secret-provider-body"), "execution_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := nativeError(tc.err, "execution_failed")
			if f.Code != tc.code || strings.Contains(f.Message, "secret") || f.Message == "" {
				t.Fatalf("unexpected diagnostic: %+v", f)
			}
		})
	}
}

func TestTurnFailureUsesStructuredCodeAndDeadline(t *testing.T) {
	for _, tc := range []struct{ reason, code string }{
		{`{"kind":"error","error":{"code":"AI_AUTHENTICATION_FAILED","message":"secret-provider-body"}}`, "authentication_required"},
		{`{"kind":"error","error":{"code":"RATE_LIMIT"}}`, "rate_limited"},
		{`{"kind":"error","error":{"code":"AI_BILLING_OR_QUOTA_EXHAUSTED","status":429}}`, "quota_exceeded"},
		{`{"kind":"aborted","reason":{"kind":"hook","reason":"turn deadline exceeded"}}`, "timeout"},
		{`{"kind":"max-tokens"}`, "execution_limit"},
		{`{"kind":"blocked"}`, "permission_denied"},
	} {
		events := []sessionformat.Event{{Type: "turn/end", Data: json.RawMessage(`{"turn":2,"reason":` + tc.reason + `}`)}}
		f := turnFailure(events, 2)
		if f.Code != tc.code || strings.Contains(f.Message, "secret") {
			t.Fatalf("unexpected failure: %+v", f)
		}
	}
}

func TestMissingConfigurationRejectsBeforeCreatingOrSubmitting(t *testing.T) {
	e := testEngine(t, t.TempDir(), &recordingModel{})
	e.PrepareSession = func(string) error { return modelsettings.ErrUnconfigured }
	if _, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "team"}); enginebridge.Code(err) != "configuration_required" {
		t.Fatalf("missing create diagnostic: %v", err)
	}
	e.PrepareSession = nil
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "team"})
	if err != nil {
		t.Fatal(err)
	}
	e.PrepareSession = func(string) error { return modelsettings.ErrUnavailable }
	_, err = s.Submit(t.Context(), enginebridge.Input{})
	var f *enginebridge.Error
	if !errors.As(err, &f) || !f.Rejected || f.Code != "model_unavailable" {
		t.Fatalf("missing rejection: %v", err)
	}
	events, _ := s.(*session).runtime.DurableSessionEvents()
	for _, event := range events {
		if event.Type == "agent/inbox/spliced" {
			t.Fatal("rejected input reached inbox")
		}
	}
}

func TestAcceptedQueuedInputBlocksAndRecoversWithoutResubmission(t *testing.T) {
	model := &recordingModel{}
	e := testEngine(t, t.TempDir(), model)
	var ready atomic.Bool
	build := e.Host.Build
	e.Host.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err != nil {
			return nil, err
		}
		runtime.Factory.ResolveTurnModel = func(context.Context) (agent.TurnModel, error) {
			if !ready.Load() {
				return agent.TurnModel{}, modelsettings.ErrUnconfigured
			}
			return agent.TurnModel{Model: model, Route: agent.ModelRoute{Provider: "test", Model: "test"}}, nil
		}
		return runtime, nil
	}
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "team"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.Submit(t.Context(), textInput("queued before upgrade"))
	if err != nil {
		t.Fatal(err)
	}
	e.PrepareSession = func(string) error {
		if !ready.Load() {
			return modelsettings.ErrUnconfigured
		}
		return nil
	}
	state, err := s.Inspect(t.Context(), ref)
	if err != nil || state.Execution != "blocked" || state.Failure == nil || state.Failure.Code != "configuration_required" || state.Failure.Rejected {
		t.Fatalf("accepted input was lost: %+v %v", state, err)
	}
	ready.Store(true)
	e.Host.WakeSessions()
	awaitNative(t, s, ref)
	model.mu.Lock()
	if len(model.calls) != 1 {
		t.Errorf("recovery duplicated execution: %d", len(model.calls))
	}
	model.mu.Unlock()
	// A different input admitted before configuration was lost remains cancellable.
	e.PrepareSession = nil
	ready.Store(false)
	next, err := s.Submit(t.Context(), textInput("cancel while blocked"))
	if err != nil {
		t.Fatal(err)
	}
	e.PrepareSession = func(string) error { return modelsettings.ErrUnconfigured }
	state, err = s.Inspect(t.Context(), next)
	if err != nil || state.Execution != "blocked" {
		t.Fatalf("not blocked: %+v %v", state, err)
	}
	if err := s.Cancel(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	state, err = s.Inspect(t.Context(), next)
	if err != nil || state.Execution != "cancelled" {
		t.Fatalf("blocked input could not be cancelled: %+v %v", state, err)
	}
}

type failingModel struct{}

func (failingModel) Complete(context.Context, []agent.Message, []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	return modeldata.AssistantMessage{}, &llm.ModelError{Code: llm.ModelErrorAuthenticationFailed, HTTPStatus: 401, Cause: errors.New("secret-provider-body")}
}
func TestExecutionFailureSurvivesHostRestart(t *testing.T) {
	root := t.TempDir()
	e := testEngine(t, root, failingModel{})
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "team"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.Submit(t.Context(), textInput("fail"))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		state, err := s.Inspect(t.Context(), ref)
		if err != nil {
			t.Fatal(err)
		}
		if state.Terminal() {
			if state.Execution != "failed" || state.Failure.Code != "authentication_required" {
				t.Fatalf("failure: %+v", state)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failure not reported")
		}
		time.Sleep(time.Millisecond)
	}
	if err := e.Host.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	restarted := testEngine(t, root, &recordingModel{})
	s, err = restarted.Resume(t.Context(), ref.Session)
	if err != nil {
		t.Fatal(err)
	}
	state, err := s.Inspect(t.Context(), ref)
	if err != nil || state.Failure == nil || state.Failure.Code != "authentication_required" {
		t.Fatalf("failure lost after restart: %+v %v", state, err)
	}
}
