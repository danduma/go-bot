package host

import (
	"context"
	"log/slog"

	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

// keepAgentsCurrent installs the CLIs that accounts need and keeps them up to date for
// as long as the Host runs. stop waits until nothing is being installed. Kami can
// chat without any of them, so a problem here does not keep the Host from starting.
func keepAgentsCurrent(ctx context.Context, root string, programs driver.Programs, home func(bool) []string, publish func(string, any)) (stop func()) {
	folders := cliagents.Folders{Root: root}
	store, err := cliagents.OpenStore(folders.State())
	if err != nil {
		slog.Error("open the agents", "error", err)
		return func() {}
	}
	installs, err := cliagents.OpenInstalls(ctx, cliagents.InstallOptions{Folders: folders, Store: store, Programs: programs})
	if err != nil {
		slog.Error("open the installed agents", "error", err)
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	lists := cliagents.NewModelLists(installs, cliagents.Environments{Folders: folders, Home: home, Programs: programs})
	installs.Tell = agentUpdateEvents(ctx, lists, publish)
	done := make(chan struct{})
	go func() {
		defer close(done)
		installs.Run(ctx)
	}()
	return func() {
		cancel()
		installs.Close()
		<-done
	}
}

// The old catalogue is read before an update so the first switch after a Host
// restart can report removals too. Reloading a failed trial would describe a
// version that was never selected, so only actual switches publish a new list.
func agentUpdateEvents(ctx context.Context, lists *cliagents.ModelLists, publish func(string, any)) func(cliagents.Event) {
	return func(event cliagents.Event) {
		publish(event.Name, event)
		before := event.Name == "agent.update.started"
		switched := event.Name == "agent.install.completed" || event.Name == "agent.update.completed" ||
			(event.Name == "agent.update.held" && event.Failure == "" && event.Previous != "")
		if !before && !switched {
			return
		}
		changes, err := lists.Refresh(ctx, event.CLI)
		if err != nil {
			slog.Warn("reload agent models", "cli", event.CLI, "error", err)
		}
		if switched {
			for _, change := range changes {
				publish("agent.models.changed", change)
			}
		}
	}
}
