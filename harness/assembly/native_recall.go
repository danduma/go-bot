package assembly

import (
	"context"
	"log/slog"
	"strings"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/failure"
	"kami/harness/recall"
)

func (f NativeFactory) recallEngine(loop *agent.NativeLoop, id string) recall.Engine {
	engine := recall.Engine{Folder: f.Memory, Calendar: f.MemoryCalendar, Scout: loop.ScoutRecall}
	engine.AllowNote = func(path string) bool {
		name := "memory:notes"
		if strings.HasPrefix(path, "me/") {
			name = "memory:user"
		}
		return presetSectionAllowed(f.Preset, name, "builtin:memory", true)
	}
	if f.SessionSearch != nil && (f.Preset == nil || f.Preset.Definition().Tools.Allows("session_search", agentpreset.BuiltinToolSource("session_search"))) {
		engine.History = func(ctx context.Context, turn recall.Turn, budget int) (string, error) {
			return f.SessionSearch.Recall(ctx, id, budget)
		}
	}

	return engine
}
func (f NativeFactory) recallTurn(ctx context.Context, id string, turn recall.Turn) recall.Turn {
	if f.RecallTurn != nil {
		turn = f.RecallTurn(ctx, id, turn)
	}
	// Goals retain their board grants when recall moves them out of runtime context.
	if !presetSectionAllowed(f.Preset, "goals", "builtin:board", true) {
		turn.Goals = nil
	}
	return turn
}
func (f NativeFactory) recallPolicy() string {
	if f.RecallPolicySource != nil {
		return f.RecallPolicySource()
	}
	if f.RecallPolicy != "" {
		return f.RecallPolicy
	}
	return "folder"
}
func (f NativeFactory) bindRecall(loop *agent.NativeLoop, id, cwd string) {
	if f.Memory == nil {
		return
	}
	loop.SetRecall(func(ctx context.Context, turn recall.Turn) (recall.Result, error) {
		turn = f.recallTurn(ctx, id, turn)
		if f.Preset != nil {
			p := f.Preset.Definition().Persona
			if p.IncludeRuntimeContext != nil && !*p.IncludeRuntimeContext {
				return recall.Result{}, nil
			}
		}
		result, err := f.recallEngine(loop, id).Recall(ctx, f.recallPolicy(), turn)
		if err != nil && ctx.Err() == nil { // The turn goes on without the notes.
			slog.Warn("memory.recall.failed", "session", id, "error", err)
			failure.Report(ctx, err, "choosing memory for chat %s", id)
			result.Failure, err = err.Error(), nil
		}
		return result, err
	}, f.Memory.Root(), cwd)
}
func (f NativeFactory) memoryRecallContext(ctx context.Context, loop *agent.NativeLoop, id string) ([]agent.RuntimeContextSection, error) {
	if f.Memory == nil || f.recallPolicy() == "none" {
		return nil, nil
	}
	turn := f.recallTurn(ctx, id, recall.Turn{Background: true})
	// Tags are taken from the incoming owner messages, including those joining a turn.
	turn.History = loop.RecallHistory()
	result, err := f.recallEngine(loop, id).Recall(ctx, f.recallPolicy(), turn)
	var sections []agent.RuntimeContextSection
	for _, row := range []struct{ name, source, text string }{
		{"memory:user", "builtin:memory", result.AlwaysUser},
		{"memory:notes", "builtin:memory", result.AlwaysNotes},
		{"goals", "builtin:board", result.AlwaysGoals},
	} {
		if row.text != "" {
			sections = append(sections, agent.RuntimeContextSection{Name: row.name, Source: row.source, Text: row.text})
		}
	}
	return sections, err
}
