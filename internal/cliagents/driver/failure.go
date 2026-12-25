package driver

import (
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

func (s secrets) hideInExit(exit Exit) Exit {
	exit.Stderr = s.hide(exit.Stderr)
	return exit
}

func (s secrets) hideIn(event Event) Event {
	event.Text, event.Label = s.hide(event.Text), s.hide(event.Label)
	if event.Failure != nil {
		failure := *event.Failure
		failure.Message = s.hide(failure.Message)
		event.Failure = &failure
	}
	return event
}
