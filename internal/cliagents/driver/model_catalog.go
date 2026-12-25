package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"time"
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
		models, err = ACP{}.Models(ctx, env)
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

// Of returns the driver of a CLI.
func Of(cli string) (Driver, error) {
	switch cli {
	case "codex":
		return Codex{}, nil
	case "claude":
		return Claude{}, nil
	case "agy":
		return ACP{}, nil
	case "opencode":
		return OpenCode{}, nil
	}
	return nil, fmt.Errorf("unknown agent %s", cli)
}

// catalogue is a short-lived process that answers a few requests.
type catalogue struct {
	ctx context.Context
	p   *Process
	id  int
}

// catalogueLines owns the process, including when a request is cancelled.
func catalogueLines(ctx context.Context, env Environment, arguments []string, talk func(*catalogue) error) (err error) {
	p, err := Start(env, env.Files, arguments...)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = p.Stop(nil) })
	defer func() { stop(); err = errors.Join(err, p.Stop(nil)) }()
	return talk(&catalogue{ctx: ctx, p: p})
}

func catalogueRPC(ctx context.Context, env Environment, arguments []string, read func(func(string, any, any) error) error) error {
	return catalogueLines(ctx, env, arguments, func(c *catalogue) error { return read(c.call) })
}

func (c *catalogue) read() ([]byte, error) {
	line, err := c.p.ReadLine()
	if err != nil {
		return nil, errors.Join(c.ctx.Err(), err, c.p.Exit())
	}
	return line, nil
}

func (c *catalogue) greetCodex() error {
	if err := c.call("initialize", codexHello, &json.RawMessage{}); err != nil {
		return err
	}
	return c.call("initialized", nil, nil)
}

// call waits for the answer if there is a place for it.
func (c *catalogue) call(method string, params, result any) error {
	request := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if result != nil {
		c.id++
		request["id"] = c.id
	}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if err := c.p.WriteLine(c.ctx, data); err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	for {
		line, err := c.read()
		if err != nil {
			return err
		}
		var response struct {
			ID     int
			Result json.RawMessage
			Error  json.RawMessage
		}
		if err := json.Unmarshal(line, &response); err != nil {
			return err
		}
		if response.ID != c.id {
			continue // startup and session notifications
		}
		if len(response.Error) > 0 && string(response.Error) != "null" {
			return fmt.Errorf("%s: %s", method, shortened(response.Error))
		}
		if err := json.Unmarshal(response.Result, result); err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
		return nil
	}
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

type openCodeCatalogue struct {
	Data []struct {
		ID, ProviderID, Name string
		Variants             []struct{ ID string }
	}
	usual openCodeModel
}

func openCodeModels(ctx context.Context, env Environment) (models []Model, err error) {
	err = withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error {
		// A new server puts its list together in steps, first without the providers of the
		// settings, so the list counts when it has been the same for a while.
		var answer openCodeCatalogue
		since := time.Now()
		if err := untilLoaded(ctx, func() (bool, error) {
			var next openCodeCatalogue
			var usual struct{ Data *openCodeModel }
			if err := errors.Join(server.do(ctx, http.MethodGet, "/api/model", nil, &next), server.do(ctx, http.MethodGet, "/api/model/default", nil, &usual)); err != nil {
				return false, err
			}
			if usual.Data != nil {
				next.usual = *usual.Data
			}
			if !reflect.DeepEqual(next, answer) {
				answer, since = next, time.Now()
			}
			return len(answer.Data) > 0 && time.Since(since) >= time.Second, nil
		}); err != nil {
			return err
		}
		for _, row := range answer.Data {
			id := row.ID
			if row.ProviderID != "" {
				id = row.ProviderID + "/" + id
			}
			model := Model{ID: id, Name: row.Name, Default: answer.usual.ProviderID == row.ProviderID && answer.usual.ID == row.ID}
			for _, variant := range row.Variants {
				model.Efforts = append(model.Efforts, variant.ID)
			}
			models = append(models, model)
		}
		return nil
	})
	return models, err
}
