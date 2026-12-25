package driver

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"kami/enginebridge"
)

// Codes of a Failure. What Kami does next depends on them.
const (
	SignInNeeded     = "authentication_required"
	QuotaUsedUp      = "quota_exceeded"
	RateLimited      = "rate_limited"
	ModelUnavailable = "model_unavailable"
	ContextFull      = "context_limit"
	NetworkDown      = "network_error"
	Unavailable      = "engine_unavailable" // the vendor's service has a problem, or the CLI did not start
	SessionMissing   = "session_unavailable"
	ExecutionFailed  = "execution_failed"
	// ProtocolError means that the CLI said something its driver cannot work with. If
	// its version is new, that is the likely reason.
	ProtocolError = "protocol_error"
	// Crashed means that the CLI ended in the middle of its work.
	Crashed = "agent_crashed"
)

// failed is a Failure that keeps its cause, such as the Exit of the CLI.
type failed struct {
	failure *enginebridge.Error
	cause   error
}

func fail(code, message string, cause error) error {
	if message == "" && cause != nil {
		message = cause.Error()
	}
	return failed{newFailure(code, message), cause}
}

func newFailure(code, message string) *enginebridge.Error {
	if message == "" {
		message = "the CLI gave no reason"
	}
	return &enginebridge.Error{Code: code, Message: message, Retryable: code == NetworkDown || code == RateLimited || code == Unavailable}
}

func (f failed) Error() string { return f.failure.Error() }

func (f failed) Unwrap() []error {
	if f.cause == nil {
		return []error{f.failure}
	}
	return []error{f.failure, f.cause}
}

// secrets are kept out of everything that a driver reports. A CLI can repeat the
// token of Kami's tools, for example when it cannot start them.
type secrets []string

func secretsOf(env Environment) secrets {
	var found secrets
	for _, name := range []string{SessionVariable, "OPENCODE_SERVER_PASSWORD"} {
		if value := env.Variable(name); value != "" {
			found = append(found, value)
		}
	}
	return found
}

func (s secrets) hide(text string) string {
	for _, secret := range s {
		text = strings.ReplaceAll(text, secret, "•••")
	}
	return text
}

// shortened hides first, or a part of a secret could stay at the cut.
func (s secrets) shortened(text string) string { return shortened([]byte(s.hide(text))) }

// ofTool fills in what a tool was asked or what it answered. more has parts of it that
// people are not shown.
func (s secrets) ofTool(event Event, text string, more ...json.RawMessage) Event {
	event.Text = s.shortened(text)
	whole := []string{text}
	for _, part := range more {
		whole = append(whole, jsonTexts(part)...)
	}
	if all := strings.Join(whole, "\n"); s.hide(all) != event.Text {
		event.Whole = all
	}
	return event
}

// jsonTexts returns the names and values in it as they are read, without their escapes.
func jsonTexts(data json.RawMessage) (texts []string) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber() // A telephone number keeps its digits.
	if decoder.Decode(&value) != nil {
		return nil
	}
	var add func(any)
	add = func(value any) {
		switch value := value.(type) {
		case string:
			texts = append(texts, value)
		case json.Number:
			texts = append(texts, value.String())
		case []any:
			for _, item := range value {
				add(item)
			}
		case map[string]any:
			for _, name := range slices.Sorted(maps.Keys(value)) {
				texts = append(texts, name)
				add(value[name])
			}
		}
	}
	add(value)
	return texts
}

func (s secrets) hideInExit(exit Exit) Exit {
	exit.Stderr = s.hide(exit.Stderr)
	return exit
}

func (s secrets) hideIn(event Event) Event {
	event.Text, event.Label, event.Whole = s.hide(event.Text), s.hide(event.Label), s.hide(event.Whole)
	if event.Failure != nil {
		failure := *event.Failure
		failure.Message = s.hide(failure.Message)
		event.Failure = &failure
	}
	return event
}
