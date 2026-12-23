package plugins

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"time"

	"kami/harness/agent"
	"kami/harness/agentpreset"
)

const (
	// A prompt section is optional context: a plugin that fails or hangs here
	// must not cost the user their turn.
	promptCallbackTimeout  = 10 * time.Second
	maxPromptContributions = 256 << 10
)

type hostPromptDefinition struct {
	ID       string  `json:"id"`
	Location string  `json:"location"`
	Text     *string `json:"text,omitempty"`
	Order    int     `json:"order,omitempty"`
}

// AssemblePrompt appends only declared contributions. It never delegates core
// prompt assembly, tool selection, memory or compaction to the Node process.
func (r *hostBridge) AssemblePrompt(ctx context.Context, input agent.PromptAssemblyInput) (agent.PromptAssembly, error) {
	output := agent.PromptAssembly{SystemPrompt: input.SystemPrompt, Tools: input.Tools}
	rows := r.rows("prompt")
	definition := func(row *hostContribution) hostPromptDefinition {
		var d hostPromptDefinition
		_ = json.Unmarshal(row.Descriptor, &d)
		return d
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := definition(rows[i]), definition(rows[j])
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		if rows[i].Owner != rows[j].Owner {
			return rows[i].Owner < rows[j].Owner
		}
		return a.ID < b.ID
	})
	size := 0
	for _, row := range rows {
		d := definition(row)
		if binding := agentpreset.FromContext(ctx); binding != nil {
			preset := binding.Definition()
			name, source := row.Owner+"/"+d.ID, agentpreset.SourceRef("plugin:"+row.Owner)
			if d.Location == "system" {
				if preset.Persona.Complete || !preset.PromptSections.Allows(name, source) {
					continue
				}
			} else if (preset.Persona.IncludeRuntimeContext != nil && !*preset.Persona.IncludeRuntimeContext) || !preset.RuntimeSources.Allows(name, source) {
				continue
			}
		}
		text := ""
		if d.Text != nil {
			text = *d.Text
		} else {
			view := map[string]any{"sessionId": input.SessionID, "cwd": input.CWD, "workspace": input.CWD, "model": map[string]string{"provider": input.ModelSelection.Provider, "name": input.ModelSelection.Model}}
			callCtx, cancel := context.WithTimeout(ctx, promptCallbackTimeout)
			err := r.callback(callCtx, row, "text", view, nil, &text)
			cancel()
			if ctx.Err() != nil {
				return output, ctx.Err()
			}
			if err != nil {
				slog.Warn("plugin prompt section skipped", "plugin", row.Owner, "section", d.ID, "error", err)
				continue
			}
		}
		if size+len(text) > maxPromptContributions {
			slog.Warn("plugin prompt section skipped", "plugin", row.Owner, "section", d.ID, "error", "plugin prompt contributions exceed 256 KiB")
			continue
		}
		size += len(text)
		if strings.TrimSpace(text) == "" {
			continue
		}
		if d.Location == "system" {
			output.SystemPrompt += "\n\n" + text
		} else {
			output.Contexts = append(output.Contexts, agent.RuntimeContextSection{Name: row.Owner + "/" + d.ID, Text: text, Source: "plugin:" + row.Owner})
		}
	}
	return output, ctx.Err()
}
