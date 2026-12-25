package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ReadModels reads the CLI's own catalogue without starting a turn. It is shared
// by post-update discovery and the account manager; no model names are built in.
func ReadModels(ctx context.Context, cli string, env Environment) ([]Model, error) {
	var models []Model
	var err error
	switch cli {
	case "claude":
		return (Claude{}).Models(ctx, env)
	case "codex":
		models, err = codexModels(ctx, env)
	case "agy":
		models, err = acpModels(ctx, env)
	case "opencode":
		models, err = openCodeModels(ctx, env)
	default:
		return nil, fmt.Errorf("unknown agent %s", cli)
	}
	if err == nil && len(models) == 0 {
		err = fmt.Errorf("%s named no models", cli)
	}
	return models, err
}

// catalogueRPC owns one short-lived process, including when a request is cancelled.
func catalogueRPC(ctx context.Context, env Environment, arguments []string, read func(func(string, any, any) error) error) (err error) {
	p, err := Start(env, env.Files, arguments...)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = p.Stop(nil) })
	defer func() { stop(); err = errors.Join(err, p.Stop(nil)) }()
	id := 0
	call := func(method string, params, result any) error {
		request := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if result != nil {
			id++
			request["id"] = id
		}
		data, err := json.Marshal(request)
		if err != nil {
			return err
		}
		if err := p.WriteLine(ctx, data); err != nil {
			return err
		}
		if result == nil {
			return nil
		}
		for {
			line, err := p.ReadLine()
			if err != nil {
				return errors.Join(ctx.Err(), err, p.Exit())
			}
			var response struct {
				ID     int
				Result json.RawMessage
				Error  json.RawMessage
			}
			if err := json.Unmarshal(line, &response); err != nil {
				return err
			}
			if response.ID != id {
				continue
			} // startup and session notifications
			if len(response.Error) > 0 && string(response.Error) != "null" {
				return fmt.Errorf("%s: %s", method, shortened(response.Error))
			}
			if err := json.Unmarshal(response.Result, result); err != nil {
				return fmt.Errorf("%s: %w", method, err)
			}
			return nil
		}
	}
	return read(call)
}

func codexModels(ctx context.Context, env Environment) (models []Model, err error) {
	err = catalogueRPC(ctx, env, []string{"app-server"}, func(call func(string, any, any) error) error {
		var initialized json.RawMessage
		if err := call("initialize", map[string]any{"clientInfo": map[string]string{"name": "kami", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}, &initialized); err != nil {
			return err
		}
		if err := call("initialized", nil, nil); err != nil {
			return err
		}
		cursor := ""
		for {
			var page struct {
				Data []struct {
					ID, Model, DisplayName, Description string
					IsDefault                           bool
					SupportedReasoningEfforts           []struct{ ReasoningEffort string }
				}
				NextCursor string
			}
			params := map[string]any{}
			if cursor != "" {
				params["cursor"] = cursor
			}
			if err := call("model/list", params, &page); err != nil {
				return err
			}
			for _, row := range page.Data {
				model := Model{ID: row.ID, Name: row.DisplayName, Description: row.Description, Default: row.IsDefault}
				for _, effort := range row.SupportedReasoningEfforts {
					model.Efforts = append(model.Efforts, effort.ReasoningEffort)
				}
				models = append(models, model)
			}
			if page.NextCursor == "" {
				return nil
			}
			cursor = page.NextCursor
		}
	})
	return models, err
}

func acpModels(ctx context.Context, env Environment) (models []Model, err error) {
	err = catalogueRPC(ctx, env, []string{"acp"}, func(call func(string, any, any) error) error {
		var initialized json.RawMessage
		if err := call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}, &initialized); err != nil {
			return err
		}
		var session struct {
			ConfigOptions []struct {
				ID, Category, CurrentValue string
				Options                    []json.RawMessage
			}
		}
		if err := call("session/new", map[string]any{"cwd": env.Files, "mcpServers": []any{}}, &session); err != nil {
			return err
		}
		for _, option := range session.ConfigOptions {
			if option.Category != "model" && option.ID != "model" {
				continue
			}
			var add func(json.RawMessage) error
			add = func(data json.RawMessage) error {
				var row struct {
					Value, Name, Description string
					Options                  []json.RawMessage
				}
				if err := json.Unmarshal(data, &row); err != nil {
					return err
				}
				if row.Options != nil {
					for _, child := range row.Options {
						if err := add(child); err != nil {
							return err
						}
					}
				} else {
					models = append(models, Model{ID: row.Value, Name: row.Name, Description: row.Description, Default: row.Value == option.CurrentValue})
				}
				return nil
			}
			for _, row := range option.Options {
				if err := add(row); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return models, err
}

func openCodeModels(ctx context.Context, env Environment) (models []Model, err error) {
	var address string
	err = converse(ctx, env, "", func(line []byte) (bool, error) {
		_, rest, found := strings.Cut(string(line), "http://")
		if found {
			address = "http://" + strings.TrimSpace(rest)
		}
		return found, nil
	}, func(ctx context.Context) error {
		data, err := openCodeGet(ctx, env, address+"/api/model")
		if err != nil {
			return err
		}
		var answer struct {
			Data []struct {
				ID, ProviderID, Name string
				Variants             []struct{ ID string }
			}
		}
		if err := json.Unmarshal(data, &answer); err != nil {
			return err
		}
		for _, row := range answer.Data {
			id := row.ID
			if row.ProviderID != "" {
				id = row.ProviderID + "/" + id
			}
			model := Model{ID: id, Name: row.Name}
			for _, variant := range row.Variants {
				model.Efforts = append(model.Efforts, variant.ID)
			}
			models = append(models, model)
		}
		return nil
	}, "serve", "--hostname", "127.0.0.1", "--port", "0")
	return models, err
}
