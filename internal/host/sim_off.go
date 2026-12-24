//go:build !sim

package host

import (
	"context"
	"net/http"

	"kami/harness/agent"
	sessionformat "kami/harness/session"
	"kami/harness/skills"
	"kami/internal/accountsettings"
	"kami/internal/config"
	"kami/internal/executor"
)

// simulation is empty in this build: the Host lives where its image puts it
// and offers nothing more to a program outside. sim.go has the other one.
type simulation struct{}

func openSimulation() (*simulation, error) { return nil, nil }

func (*simulation) place() place {
	return place{data: config.DataRoot, agentsHome: skills.UserAgentsHome, searchIndex: "/var/lib/kami/session-search.sqlite", listen: config.HostListen}
}

func (*simulation) builder(mode string) (executor.Builder, error) {
	return executor.NewVerifiedBuilder(mode)
}

func (*simulation) homes(ctx context.Context, root string) (*persistentHomes, error) {
	return openPersistentHomes(ctx, root, imagePython), nil
}

func (*simulation) useModel(context.Context, *accountsettings.Store) error { return nil }

func (*simulation) record(transport http.RoundTripper) http.RoundTripper { return transport }

func (*simulation) sections(_ string, sections []agent.RuntimeContextSection) []agent.RuntimeContextSection {
	return sections
}

func (*simulation) serve(handler http.Handler, _ driven) http.Handler { return handler }

func summarizing(ctx context.Context, _ *backgroundService, _ sessionformat.Header) context.Context {
	return ctx
}
