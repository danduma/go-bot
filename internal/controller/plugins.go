package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	mcpconfig "kami/mcp"
	"kami/plugin"
	"net/http"
	"net/url"
	"time"
)

// Package preparation may take minutes. It is synchronous and cancellable,
// independently of the normal ten-second Host control request budget.
func (m *Manager) requestPlugins(ctx context.Context, record Account, method, suffix string, input, output any) error {
	return m.requestExtension(ctx, record, method, plugin.InternalPath+suffix, input, output)
}

type extensionHTTPError struct {
	Status  int
	Message string
}

func (e *extensionHTTPError) Error() string { return e.Message }

func (m *Manager) requestExtension(ctx context.Context, record Account, method, path string, input, output any) error {
	target, err := url.Parse(record.HostEndpoint)
	if err != nil || target.Scheme != "http" || target.Host == "" {
		return errHostUnavailable
	}
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, record.HostEndpoint+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+record.HostToken)
	if redirect := oauthCallbackFromContext(ctx); redirect != "" {
		req.Header.Set(mcpconfig.OAuthCallbackHeader, redirect)
		if callback := pluginCallbackBase(redirect); callback != "" {
			req.Header.Set(plugin.AuthorizationCallbackHeader, callback)
		}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *m.Client
	client.Timeout = 0
	res, err := client.Do(req)
	if err != nil {
		return errors.New("host_plugins_unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var failure struct{ Error, Message string }
		if decodeJSON(io.LimitReader(res.Body, 8<<10), &failure) == nil {
			if failure.Message != "" {
				return &extensionHTTPError{res.StatusCode, failure.Message}
			}
			if failure.Error != "" {
				return &extensionHTTPError{res.StatusCode, failure.Error}
			}
		}
		return &extensionHTTPError{res.StatusCode, "host_plugin_operation_failed"}
	}
	if output != nil {
		return decodeJSON(io.LimitReader(res.Body, 2<<20), output)
	}
	return nil
}
