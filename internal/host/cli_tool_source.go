package host

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/memory"
	"kami/harness/schedule"
	"kami/harness/sessionsearch"
	"kami/harness/tools"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/channels"
	"kami/internal/connectors"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/mcpclient"
)

// cliToolSource binds the existing implementations to the task's originating
// conversation. Channel grants and enabled tools are read again for every call.
type cliToolSource struct {
	root       string
	channels   *channels.Service
	connectors *connectors.Service
	apps       *apps.Store
	memory     *memory.Folder
	// forget asks the owner before the memory tool forgets something.
	forget   func(ctx context.Context, origin approvals.Origin, path string, phrases []string) (any, error)
	history  *sessionsearch.Index
	schedule *schedule.Service
	presets  *agentpreset.Registry
	plugins  agent.ToolSource
	mcp      *mcpclient.Manager
	search   tools.WebSearcher
	fetch    tools.WebFetcher
	// background tells whether a parent is the background Agent, whose tasks ask the owner
	// in the main chat.
	background func(string) bool
	mainOrigin func() approvals.Origin
	approvals  taskApprovals
	mu         sync.Mutex
	scopes     map[string]*mcpclient.Scope
}

func (s *cliToolSource) scope(ctx context.Context, task cliagent.ToolSession) (connectors.Scope, agentpreset.Selection, error) {
	options := task.Options
	scope := connectors.Scope{All: true, Workspace: options.Workspace, ReadOnly: options.ReadOnly, Unattended: true,
		Origin: approvals.Origin{Chat: options.Parent, Task: task.Session.Handle}}
	var selection agentpreset.Selection
	approval := s.approvals.ofTask(task.Session.Handle)
	if options.Channel != "" {
		ch, err := s.channels.Channel(options.Channel)
		if err != nil {
			return scope, selection, err
		}
		scope = channelScope(ch, options.Workspace)
		scope.Unattended = true
		scope.Origin = approvals.Origin{Chat: options.Parent, Task: task.Session.Handle}
		scope.ReadOnly = scope.ReadOnly || options.ReadOnly
		if ch.Owner {
			binding, err := s.presets.Resolve(ctx, agentpreset.Standard)
			if err != nil {
				return scope, selection, err
			}
			selection = binding.Definition().Tools
		} else {
			selection = channelPresetDefinition(ch).Tools
		}
	} else if s.background != nil && s.background(options.Parent) {
		scope.Origin = s.mainOrigin()
		scope.Origin.Task, scope.Origin.Duty = task.Session.Handle, backgroundDuty
		s.approvals.holdBackground(&scope, approval)
		binding, err := s.presets.Resolve(ctx, agentpreset.Standard)
		if err != nil {
			return scope, selection, err
		}
		selection = binding.Definition().Tools
	} else if options.Parent != "" {
		header, err := findHostSession(ctx, s.root, options.Parent)
		if err != nil {
			return scope, selection, err
		}
		binding, err := s.presets.Resolve(ctx, header.AgentPreset)
		if err != nil {
			return scope, selection, err
		}
		selection = binding.Definition().Tools
	}
	s.approvals.hold(&scope, approval)
	return scope, selection, nil
}

func (s *cliToolSource) tools(ctx context.Context, task cliagent.ToolSession) ([]agent.Tool, agentpreset.Selection, error) {
	scope, selection, err := s.scope(ctx, task)
	if err != nil {
		return nil, selection, err
	}
	workspace := task.Options.Workspace
	var available []agent.Tool
	if s.search != nil {
		available = append(available, tools.WebSearch{Searcher: s.search, SpillWorkdir: task.FilesDir})
	}
	if s.fetch != nil {
		available = append(available, tools.WebFetch{Fetcher: s.fetch, SpillWorkdir: task.FilesDir})
	}
	available = append(available, tools.Present{Workspace: workspace, CWD: func() string { return workspace }})
	if s.connectors != nil {
		for _, tool := range s.connectors.Tools(scope) {
			if task.Options.Channel != "" {
				tool = cliScopedConnectionTool{Tool: tool}
			}
			available = append(available, tool)
		}
	}
	if s.channels != nil {
		if scope.All {
			available = append(available, s.channels.HeldOwnerTools(scope.Origin, true)...)
		} else {
			for _, tool := range s.channels.ChannelTools(task.Options.Channel) {
				available = append(available, cliScopedConnectionTool{Tool: tool})
			}
		}
	}
	// Only non-owner channels exclude personal plugins, as in channelHosts.
	if scope.All && s.plugins != nil {
		info := agent.ToolSourceInfo{SessionID: task.Session.Handle, CWD: workspace}
		contributed, e := s.plugins(agent.WithToolSourceInfo(ctx, info), task.Session.Handle)
		if e != nil {
			return nil, selection, e
		}
		available = append(available, contributed...)
	}
	if s.memory != nil {
		notes := tools.NativeMemory{Folder: s.memory, Source: func(context.Context) memory.Source {
			return memory.Source{By: "cli/" + task.Session.Handle, Resource: "kami-session:" + task.Options.Parent, Calendar: s.calendar(scope)}
		}}
		if s.forget != nil {
			notes.Forget = func(ctx context.Context, path string, phrases []string) (any, error) {
				return s.forget(ctx, scope.Origin, path, phrases)
			}
		}
		available = append(available, notes)
	}
	if s.history != nil {
		available = append(available, tools.NativeSessionSearch{Index: s.history, SessionID: task.Options.Parent})
	}
	if s.schedule != nil {
		// Workers may inspect schedules; creation and editing stay root-only.
		for _, name := range []string{"schedule_list", "schedule_view"} {
			available = append(available, tools.NativeSchedule{Service: s.schedule, SessionID: task.Options.Parent, Name: name, CWD: workspace})
		}
	}
	if s.apps != nil {
		available = append(available, appTool{store: s.apps, fileRoot: workspace, origin: func() approvals.Origin { return scope.Origin }}, showAppTool{store: s.apps})
	}
	if s.mcp != nil {
		s.mu.Lock()
		if s.scopes == nil {
			s.scopes = map[string]*mcpclient.Scope{}
		}
		extension := s.scopes[task.Session.Handle]
		if extension == nil {
			extension = s.mcp.NewGuardedScope(func(ctx context.Context, server string, tool mcpclient.ToolDefinition, args json.RawMessage) error {
				current, _, err := s.scope(ctx, task)
				if err != nil {
					return fmt.Errorf("resolve task scope: %w", err)
				}
				return s.mcp.Guard(current.Origin, s.connectors.Guard(current))(ctx, server, tool, args)
			})
			s.scopes[task.Session.Handle] = extension
		}
		s.mu.Unlock()
		contributed, e := extension.Tools(ctx, task.Session.Handle)
		if e != nil {
			return nil, selection, e
		}
		available = append(available, contributed...)
	}
	return available, selection, nil
}

// selection is what an agent may use of the tools that Kami offers.
func (s *cliToolSource) selection(ctx context.Context, task cliagent.ToolSession) (agentpreset.Selection, error) {
	_, selection, err := s.scope(ctx, task)
	return selection, err
}

func (s *cliToolSource) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, scope := range s.scopes {
		scope.Close()
		delete(s.scopes, id)
	}
}

// Channel and connector tools enforce the channel's own scope. They are local
// capabilities, as in channelHosts, rather than owner tools.
type cliScopedConnectionTool struct{ agent.Tool }

func (cliScopedConnectionTool) ContributionSource() string { return "builtin:tools" }

func (s *cliToolSource) calendar(scope connectors.Scope) memory.Calendar {
	if s.connectors == nil {
		return nil
	}
	return s.connectors.Calendar(scope)
}
