package host

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"kami/internal/accountsettings"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

// keepAgentsCurrent installs the CLIs that accounts need and keeps them up to date for
// as long as the Host runs. stop waits until nothing is being installed. Kami can
// chat without any of them, so a problem here does not keep the Host from starting;
// status is then nil.
func keepAgentsCurrent(ctx context.Context, root string, programs driver.Programs, home func(bool) []string, settings *accountsettings.Store, publish func(string, any)) (status func() ([]cliagents.AccountStatus, error), stop func()) {
	accounts, stop := keepAgentAccounts(ctx, root, programs, home, settings, publish)
	if accounts == nil {
		return nil, stop
	}
	return accounts.Status, stop
}

// keepAgentAccounts shares the same installs, model lists and quota state with the engine.
func keepAgentAccounts(ctx context.Context, root string, programs driver.Programs, home func(bool) []string, settings *accountsettings.Store, publish func(string, any)) (*cliagents.Accounts, func()) {
	folders := cliagents.Folders{Root: root}
	store, err := cliagents.OpenStore(folders.State())
	if err != nil {
		slog.Error("open the agents", "error", err)
		return nil, func() {}
	}
	installs, err := cliagents.OpenInstalls(ctx, cliagents.InstallOptions{Folders: folders, Store: store, Programs: programs})
	if err != nil {
		slog.Error("open the installed agents", "error", err)
		return nil, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	environments := cliagents.Environments{Folders: folders, Home: home, Programs: programs}
	lists := cliagents.NewModelLists(installs, environments)
	updated := agentUpdateEvents(ctx, lists, publish)
	changed := make(chan struct{}, 1)
	change := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	installs.Tell = func(event cliagents.Event) {
		updated(event)
		if event.CLI == cliagents.OpenCode && event.Name == "agent.install.completed" {
			change() // It may be what the settings waited for.
		}
	}
	accounts := cliagents.OpenAccounts(ctx, cliagents.AccountsOptions{Installs: installs, Environments: environments, Models: lists, Tell: publish})
	forget := settings.Subscribe(change)
	change()
	var working sync.WaitGroup
	working.Go(func() { installs.Run(ctx) })
	working.Go(func() { shareModelSettings(ctx, accounts, settings, changed) })
	return accounts, func() {
		forget()
		cancel()
		accounts.Close()
		installs.Close()
		working.Wait()
	}
}

// shareModelSettings keeps the API keys of the model settings in OpenCode as well.
func shareModelSettings(ctx context.Context, accounts *cliagents.Accounts, settings *accountsettings.Store, changed <-chan struct{}) {
	const retry = 15 * time.Minute
	var again <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-again:
		}
		again = nil
		if err := accounts.UseModelSettings(ctx, settings.ModelSnapshot().Catalog); err != nil && ctx.Err() == nil {
			slog.Warn("give the model settings to OpenCode", "error", err)
			if !errors.As(err, new(cliagents.NotInstalled)) {
				again = time.After(retry)
			}
		}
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
