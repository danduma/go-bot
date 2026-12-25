package host

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"

	"kami/harness/tools"
	"kami/internal/cliagents/tasks"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	"kami/internal/sessionmeta"
)

// agentRoutes serves the owner's requests about the agents. h is nil if there are none.
func agentRoutes(root string, h *hostCLIAgents, shells *chatShells, native *hostruntime.NativeHost, main func() string) http.Handler {
	if h == nil {
		return httpapi.NewAgentsHTTP(httpapi.AgentsOptions{})
	}
	if err := h.Manager.Accounts.Environments.Folders.WriteWrappers(); err != nil {
		slog.Error("prepare the programs of the agents for shells", "error", err) // Written again with each task.
	}
	return httpapi.NewAgentsHTTP(httpapi.AgentsOptions{Accounts: h.Manager.Accounts, Tasks: h.Tasks,
		Start: func(ctx context.Context, chat string, task tools.AgentTask) (tasks.Started, error) {
			if chat == "" {
				chat = main()
			}
			if record, err := sessionmeta.Read(root, chat); err != nil || record.OwnerScope != "personal" {
				return tasks.Started{}, httpapi.ErrNoAgentChat
			}
			// Opening the chat tells what it may do. It has to hear the result anyway.
			if _, open := native.Session(chat); !open {
				_, err := native.Activate(ctx, chat, true)
				if errors.Is(err, hostruntime.ErrHostSessionActive) {
					_, err = native.AwaitSession(ctx, chat)
				}
				if errors.Is(err, hostruntime.ErrHostSessionArchived) || errors.Is(err, os.ErrNotExist) {
					err = httpapi.ErrNoAgentChat
				}
				if err != nil {
					return tasks.Started{}, err
				}
			}
			return shells.startTask(ctx, h.Tasks, chat, task)
		}})
}
