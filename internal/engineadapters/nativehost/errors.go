package nativehost

import (
	"context"
	"errors"
	"net"
	"os"

	"go-bot/enginebridge"
	"go-bot/internal/modelsettings"
	"go-bot/thirdparty/llm"
)

// Diagnostics deliberately exclude raw errors: provider bodies and filesystem
// errors can contain credentials, request content or private paths.
func nativeFailure(code string) *enginebridge.Error {
	f := &enginebridge.Error{Code: code}
	switch code {
	case "configuration_required":
		f.Message, f.Action = "Configure a model in Settings before running this Bot.", "configure_engine"
	case "model_unavailable":
		f.Message, f.Action = "The selected model is unavailable. Check model settings.", "configure_engine"
	case "authentication_required":
		f.Message, f.Action = "Engine authentication failed. Check credentials or sign in again.", "authenticate"
	case "permission_denied":
		f.Message, f.Action = "The engine does not have permission to complete this request.", "review_permissions"
	case "quota_exceeded":
		f.Message, f.Action = "The model quota or billing limit has been reached.", "configure_engine"
	case "rate_limited":
		f.Message, f.Retryable, f.Action = "The engine is rate limited. Try again later.", true, "retry"
	case "timeout":
		f.Message, f.Retryable, f.Action = "The engine request timed out.", true, "retry"
	case "network_error":
		f.Message, f.Retryable, f.Action = "The engine connection was interrupted.", true, "retry"
	case "engine_unavailable":
		f.Message, f.Retryable, f.Action = "The execution engine is unavailable.", true, "retry"
	case "session_unavailable":
		f.Message, f.Action = "The execution session is unavailable. Restore it or create a new execution context.", "reset_context"
	case "context_limit":
		f.Message, f.Action = "The request exceeds the engine context limit.", "revise_request"
	case "input_too_large", "invalid_input":
		f.Message, f.Action = "The engine could not accept this input. Review the request and attachments.", "revise_request"
	case "content_rejected":
		f.Message, f.Action = "The model rejected the request under its content policy.", "revise_request"
	case "execution_limit":
		f.Message, f.Action = "Execution stopped at an engine limit before completing the task.", "revise_request"
	case "storage_error":
		f.Message, f.Action = "Execution data could not be saved or read.", "check_storage"
	case "resource_unavailable":
		f.Message, f.Action = "An execution resource could not be read.", "retry"
	case "cancelled":
		f.Message = "Execution was cancelled."
	default:
		f.Code, f.Message, f.Action = "execution_failed", "The engine failed to complete this request.", "retry"
	}
	return f
}

func modelFailure(code string, status int) *enginebridge.Error {
	switch code {
	case "AI_AUTHENTICATION_FAILED":
		return nativeFailure("authentication_required")
	case "AI_PERMISSION_DENIED":
		return nativeFailure("permission_denied")
	case "AI_MODEL_NOT_FOUND":
		return nativeFailure("model_unavailable")
	case "AI_BILLING_OR_QUOTA_EXHAUSTED":
		return nativeFailure("quota_exceeded")
	case "RATE_LIMIT", "AI_UPSTREAM_RATE_LIMITED":
		return nativeFailure("rate_limited")
	case "TIMEOUT", "AI_UPSTREAM_TIMEOUT":
		return nativeFailure("timeout")
	case "TRANSPORT", "AI_UPSTREAM_NETWORK", "AI_UPSTREAM_STREAM_TRUNCATED":
		return nativeFailure("network_error")
	case "SERVER", "AI_UPSTREAM_OVERLOADED", "AI_UPSTREAM_INTERNAL", "AI_UPSTREAM_TEMPORARY_UNAVAILABLE":
		return nativeFailure("engine_unavailable")
	case "CONTEXT_WINDOW_EXCEEDED", "IMAGE_OFFLOAD_REQUIRED", "AI_CONTEXT_LIMIT_EXCEEDED":
		return nativeFailure("context_limit")
	case "AI_CONTENT_POLICY_REJECTED":
		return nativeFailure("content_rejected")
	case "AI_INVALID_REQUEST":
		return nativeFailure("invalid_input")
	}
	switch status {
	case 401:
		return nativeFailure("authentication_required")
	case 403:
		return nativeFailure("permission_denied")
	case 429:
		return nativeFailure("rate_limited")
	case 408, 504:
		return nativeFailure("timeout")
	}
	if status >= 500 {
		return nativeFailure("engine_unavailable")
	}
	return nativeFailure("execution_failed")
}

func nativeError(err error, fallback string) *enginebridge.Error {
	var known *enginebridge.Error
	if errors.As(err, &known) && known != nil {
		return enginebridge.Failure(err, fallback, "")
	}
	switch {
	case errors.Is(err, modelsettings.ErrUnconfigured):
		return nativeFailure("configuration_required")
	case errors.Is(err, modelsettings.ErrUnavailable):
		return nativeFailure("model_unavailable")
	case errors.Is(err, context.DeadlineExceeded):
		return nativeFailure("timeout")
	case errors.Is(err, context.Canceled):
		return nativeFailure("cancelled")
	case errors.Is(err, os.ErrPermission):
		return nativeFailure("permission_denied")
	}
	var model *llm.ModelError
	if errors.As(err, &model) && model != nil {
		return modelFailure(string(model.Code), model.HTTPStatus)
	}
	var connection net.Error
	if errors.As(err, &connection) {
		if connection.Timeout() {
			return nativeFailure("timeout")
		}
		return nativeFailure("network_error")
	}
	return nativeFailure(fallback)
}

func (e *Engine) prepare(id string) error {
	if e.PrepareSession == nil {
		return nil
	}
	if err := e.PrepareSession(id); err != nil {
		failure := nativeError(err, "engine_unavailable")
		failure.Rejected = true // This check precedes SubmitMessage.
		return failure
	}
	return nil
}
