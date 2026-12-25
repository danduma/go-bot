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
func keepAgentsCurrent(ctx context.Context, root string, programs driver.Programs) (stop func()) {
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
