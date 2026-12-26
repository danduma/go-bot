package host

import (
	"context"
	"strings"
	"unicode/utf8"

	"kami/harness/tools"
	"kami/harness/workflow"
	"kami/internal/cliagents/tasks"
)

var _ tools.WorkflowCoordinator = taskDesk{}

// RunWorkflowChildObserved has a coding agent do one step of a workflow of this chat.
func (d taskDesk) RunWorkflowChildObserved(ctx context.Context, _, prompt string, options workflow.AgentOptions, started func(string)) (workflow.AgentResult, error) {
	host, err := d.agents()
	if err != nil {
		return workflow.AgentResult{}, err
	}
	start, err := d.start(ctx, tools.AgentTask{Description: stepName(options.Label), Prompt: prompt,
		Agent: options.Agent, Account: options.Account, Model: options.Model, Effort: options.Effort, CWD: options.CWD, Worktree: options.Worktree})
	if err != nil {
		return workflow.AgentResult{}, err
	}
	var task tasks.Task
	result, err := host.Tasks.RunStep(ctx, start, options.Schema, func(begun tasks.Task) {
		task = begun
		if started != nil {
			started(task.ID)
		}
	})
	// A value with a schema has no room for this; list_agents shows it.
	if text, ok := result.Value.(string); ok && options.Schema == nil {
		result.Value = text + workOnBranch(task)
	}
	return result, err
}

// stepName fits a label, which a script can make as long as it likes, into a task's name.
func stepName(label string) string {
	const most = 120 // characters, as for every task
	if label = strings.TrimSpace(label); label == "" {
		return "Workflow step"
	}
	if utf8.RuneCountInString(label) > most {
		label = string([]rune(label)[:most-1]) + "…"
	}
	return label
}
