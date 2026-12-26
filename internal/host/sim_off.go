//go:build !sim

package host

import (
	"context"
	"net/http"

	"kami/harness/agent"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/accountsettings"
	"kami/internal/cliagents/driver"
	"kami/internal/config"
	"kami/internal/connectors"
	"kami/internal/engineadapters/cliagent"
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

func (*simulation) web(fetch tools.WebFetcher, search tools.WebSearcher) (tools.WebFetcher, tools.WebSearcher) {
	return fetch, search
}

func (*simulation) google() http.RoundTripper { return nil }

func (*simulation) openAgents(ctx context.Context, root string, programs driver.Programs, home func(bool) []string, settings *accountsettings.Store, publish func(string, any), chat cliagent.Options, hooks taskHooks, tools agentTools) (*hostCLIAgents, error) {
	return openHostCLIAgents(ctx, root, programs, home, settings, publish, chat, hooks, tools)
}

func (*simulation) openInbox(context.Context, *connectors.Service) error { return nil }

func (*simulation) sections(_ string, sections []agent.RuntimeContextSection) []agent.RuntimeContextSection {
	return sections
}

func (*simulation) serve(handler http.Handler, _ driven) http.Handler { return handler }

func summarizing(ctx context.Context, _ *backgroundService, _ sessionformat.Header) context.Context {
	return ctx
}

// checks says whether answers are checked after they are sent.
func (*simulation) checks() bool { return true }

func (*simulation) recallPolicy() string { return "folder" }

func (*simulation) recallTurn(_ string, turn recall.Turn) recall.Turn { return turn }
