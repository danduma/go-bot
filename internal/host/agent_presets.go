package host

import (
	"context"
	"kami/harness/agentpreset"
	"kami/internal/proactive"
)

func standardPresetDefinition() agentpreset.Definition {
	return agentpreset.Definition{
		ID: agentpreset.Standard, Name: "Standard",
		LocalTools: []string{"app"},
		Persona: agentpreset.PersonaSpec{Suffix: `When you give a price, time or other figure that you have not looked up in this conversation, say that it is an estimate.

For App work, load app-builder. Create an App and work with its records yourself, with the app tool. Give its design and code, for a new App and for every change, to subagent with the App's projectPath as cwd: that agent builds, checks and publishes it. Do this work yourself only if no agent is available. Show the published result with show_app; do not substitute an HTML file delivery.`},
	}
}

// One registry serves ordinary and background Agents inside this user Host.
// The background id remains available only through its internal activation path.
func newHostPresetRegistry(extras ...func() agentpreset.Catalog) *agentpreset.Registry {
	r := agentpreset.New(agentpreset.Standard, func(_ context.Context, d agentpreset.Definition) error {
		catalog := agentpreset.Catalog{Sources: []agentpreset.SourceRef{"builtin:tools", "builtin:files", "builtin:skills", "builtin:filesystem-skills", "builtin:memory", "builtin:session-search", "builtin:time", "builtin:persona", "builtin:plan"}, LocalTools: []string{"app"}, Tools: map[string]agentpreset.SourceRef{}}
		for _, name := range []string{"readfile", "writefile", "editfile", "listfiles", "glob", "grep", "shellexecute", "job_output", "job_list", "job_kill", "skill", "present", "app", "topics", "show_app", "show_card", "readimage", "web_search", "web_fetch", "memory", "session_search", "todowrite", "askuserquestion", "ask_user_question", "exitplanmode", "exit_plan_mode", "get_goal", "create_goal", "update_goal", "subagent", "send_message", "interrupt_agent", "list_agents", "read_agent", "agents_status", "agent_account", "agent_cli", "workflow", "schedule_create", "schedule_list", "schedule_view", "schedule_edit"} {
			source := agentpreset.BuiltinToolSource(name)
			catalog.Tools[name] = source
			catalog.Sources = append(catalog.Sources, source)
		}
		for _, extra := range extras {
			c := extra()
			catalog.Sources = append(catalog.Sources, c.Sources...)
			catalog.LocalTools = append(catalog.LocalTools, c.LocalTools...)
			for name, source := range c.Tools {
				catalog.Tools[name] = source
			}
		}
		return catalog.Check(d)
	})
	background := proactive.PresetDefinition()
	// Preserve the background personal Agent's existing App access.
	background.LocalTools = append(background.LocalTools, "app")
	for _, definition := range []agentpreset.Definition{standardPresetDefinition(), background, checkerPresetDefinition()} {
		if _, err := r.Register(definition); err != nil {
			panic(err)
		}
	}
	return r
}
