package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/assembly"
	"kami/harness/attachments"
	"kami/harness/memory"
	"kami/harness/schedule"
	"kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/channels"
	"kami/internal/connectors"
	"kami/internal/durablefs"
	"kami/internal/engineadapters/nativehost"
	"kami/internal/executor"
	"kami/internal/hostruntime"
	"kami/internal/sessionmeta"
)

// channelScope is what a channel may reach in the owner's connected accounts.
// Other people can only cause Kami to look things up there.
func channelScope(ch channels.Channel, workspace string) connectors.Scope {
	if ch.Owner {
		return connectors.Scope{All: true, Workspace: workspace}
	}
	scope := connectors.Scope{Connections: ch.Grants.Connectors, ReadOnly: true}
	if ch.Grants.Computer {
		scope.Workspace = workspace
	}
	return scope
}

func channelPreset(id string) string { return "channel-" + id }

// channelPresetDefinition is the barrier between a group chat and the owner's
// account. It lists what is allowed, so new tools stay out until granted.
func channelPresetDefinition(ch channels.Channel) agentpreset.Definition {
	sources := []agentpreset.SourceRef{"builtin:persona", "builtin:tools", "builtin:session-context", "builtin:time", "builtin:web_search", "builtin:web_fetch"}
	if ch.Grants.Memory {
		sources = append(sources, "builtin:memory", "builtin:session-search")
	}
	if ch.Grants.Computer {
		sources = append(sources, "builtin:files", "builtin:searchfiles", "builtin:shellexecute", "builtin:job_output", "builtin:job_list", "builtin:job_kill", "builtin:working-directory", "builtin:sandbox", "builtin:approval")
	}
	for _, name := range ch.Grants.Connectors {
		sources = append(sources, agentpreset.SourceRef("mcp:"+name))
	}
	allowed := agentpreset.Selection{AllowSources: &sources}
	return agentpreset.Definition{ID: channelPreset(ch.ID), Name: "Channel", Description: "Internal agent of one channel", Tools: allowed, PromptSections: allowed, RuntimeSources: allowed, Skills: agentpreset.Selection{AllowNames: &[]string{}}, LocalTools: []string{}}
}

// channelHosts gives every channel an engine and a session log of its own, away
// from the personal sessions that clients list.
type channelHosts struct {
	mu             sync.Mutex
	engines        map[string]*nativehost.Engine
	root           string
	workspaceRoot  string
	userID         string
	presets        *agentpreset.Registry
	build          func(string, string, string) (*hostruntime.NativeRuntime, error)
	metadata       *sessionmeta.Store
	files          attachments.FileStore
	images         attachments.Store
	prepare        func(string) error
	removeSettings func(context.Context, []string) error
	claim          sessionformat.OwnerClaim
	service        *channels.Service
	// tools returns the connected accounts' tools that a channel may use.
	tools func(ch channels.Channel, workspace string) []agent.Tool
	// extensions gives a channel the tools of services with the same limits.
	extensions func(ch channels.Channel) assembly.NativeExtensionScope
	// calendar is what a channel may see of the owner's calendar when it saves a date.
	calendar func(ch channels.Channel) memory.Calendar
	// origin is where the owner decides about posts to other channels.
	origin func() approvals.Origin
}

func (h *channelHosts) sessions(id string) string { return filepath.Join(h.root, id, "sessions") }

func (h *channelHosts) Open(ctx context.Context, ch channels.Channel, ref *enginebridge.SessionRef, text enginebridge.SessionContext) (enginebridge.Session, error) {
	if uuid.Validate(ch.ID) != nil {
		return nil, enginebridge.NewError("invalid_input", "invalid channel")
	}
	workspace := filepath.Join(h.workspaceRoot, ch.ID)
	if err := durablefs.EnsureDirectory(workspace); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if !ch.Owner {
		// An existing session resolves the preset by name, so it must exist first.
		definition := channelPresetDefinition(ch)
		if err := h.presets.Replace(definition); errors.Is(err, agentpreset.ErrNotFound) {
			_, err = h.presets.Register(definition)
			if err != nil {
				h.mu.Unlock()
				return nil, err
			}
		} else if err != nil {
			h.mu.Unlock()
			return nil, err
		}
	}
	e := h.engines[ch.ID]
	if e == nil {
		e = h.engine(ch.ID, workspace)
		h.engines[ch.ID] = e
	}
	h.mu.Unlock()
	if ref != nil {
		return e.ResumeConfigured(ctx, *ref, text)
	}
	return e.Create(ctx, enginebridge.SessionOptions{Workspace: workspace, Scope: "channel:" + ch.ID, Context: text})
}

func (h *channelHosts) engine(id, workspace string) *nativehost.Engine {
	host := &hostruntime.NativeHost{UserID: h.userID}
	host.Build = func(sid string, _ bool) (*hostruntime.NativeRuntime, error) {
		ch, err := h.service.Channel(id)
		if err != nil {
			return nil, err
		}
		preset := agentpreset.Standard
		if !ch.Owner {
			preset = channelPreset(id)
		}
		r, err := h.build(sid, workspace, preset)
		if err != nil {
			return nil, err
		}
		r.TitleGenerator = nil
		r.Factory.Storage = executor.NativeFileStorage{Store: sessionformat.FileStore{Root: h.sessions(id), ProjectCWD: workspace, Claim: h.claim}, SessionID: sid}
		// Schedules deliver to sessions of the app, which this one is not.
		r.Factory.Schedule = nil
		if h.extensions != nil {
			r.Factory.ExtensionScope = func() assembly.NativeExtensionScope { return h.extensions(ch) }
		}
		r.Factory.MemoryPlace = func(string) string { return ch.Name }
		if h.calendar != nil {
			r.Factory.MemoryCalendar = h.calendar(ch)
		}
		local := func() []agent.Tool {
			if h.origin == nil {
				return h.service.OwnerTools(false)
			}
			return h.service.HeldOwnerTools(h.origin(), false)
		}
		if !ch.Owner {
			local = func() []agent.Tool { return h.service.ChannelTools(id) }
			// Plugins may add prompts and tools that know the owner.
			r.Factory.PromptSource, r.Factory.ToolSource = nil, nil
			r.Factory.WithoutInstructionFiles = true
			if !ch.Grants.Memory {
				r.Factory.Memory, r.Factory.SessionSearch, r.Factory.MemoryChanged = nil, nil, nil
			}
		}
		r.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
			tools := local()
			if h.tools != nil {
				tools = append(tools, h.tools(ch, workspace)...)
			}
			return tools, nil
		}
		committed := r.TurnCommitted
		r.TurnCommitted = func(events []sessionformat.Event) {
			if committed != nil {
				committed(events)
			}
			h.present(id, sid, workspace, ch.Owner, events)
		}
		return r, nil
	}
	host.BuildInWorkspace = func(sid string, create schedule.TargetCreate) (*hostruntime.NativeRuntime, error) {
		if create.CWD != workspace {
			return nil, errors.New("channel workspace changed")
		}
		return host.Build(sid, false)
	}
	return &nativehost.Engine{ID: "channel:" + id, JournalRoot: h.sessions(id), DeleteSessionSettings: h.removeSettings, Host: host, Metadata: h.metadata, Files: h.files, Images: h.images, PrepareSession: h.prepare}
}

// present sends the files that the agent showed. In a shared channel only files
// from the channel's own directory leave the computer.
func (h *channelHosts) present(id, sid, workspace string, owner bool, events []sessionformat.Event) {
	for _, event := range events {
		if event.Type != "deliverables/presented" {
			continue
		}
		var shown sessionformat.PresentedFiles
		if json.Unmarshal(event.Data, &shown) != nil {
			continue
		}
		paths := []string{}
		for _, file := range shown.Files {
			path := file.Path
			if !filepath.IsAbs(path) {
				path = filepath.Join(workspace, path)
			}
			real, err := filepath.EvalSymlinks(path)
			if err != nil {
				continue
			}
			base, err := filepath.EvalSymlinks(workspace)
			if err != nil {
				continue
			}
			if relative, err := filepath.Rel(base, real); !owner && (err != nil || !filepath.IsLocal(relative)) {
				slog.Warn("a file outside the channel's directory was not sent")
				continue
			}
			paths = append(paths, real)
		}
		if err := h.service.Present(id, sid+"/"+shown.CallID, paths); err != nil {
			slog.Error("queue files for a channel", "error", err)
		}
	}
}

func readChannelFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.Join(err, errors.New("file cannot be sent"))
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("file is too large")
	}
	return data, err
}

func (h *channelHosts) all() []*nativehost.Engine {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*nativehost.Engine, 0, len(h.engines))
	for _, e := range h.engines {
		out = append(out, e)
	}
	return out
}

// Wake lets sessions notice new model settings and tools.
func (h *channelHosts) Wake() {
	for _, e := range h.all() {
		e.Host.WakeSessions()
	}
}

func (h *channelHosts) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, e := range h.all() {
		_ = e.Host.Close(ctx)
	}
}

// Forget deletes a channel's sessions and files.
func (h *channelHosts) Forget(ctx context.Context, id string) error {
	if uuid.Validate(id) != nil {
		return os.ErrNotExist
	}
	h.mu.Lock()
	e := h.engines[id]
	delete(h.engines, id)
	h.mu.Unlock()
	if e == nil {
		e = &nativehost.Engine{Host: &hostruntime.NativeHost{UserID: h.userID}, Metadata: h.metadata, JournalRoot: h.sessions(id), DeleteSessionSettings: h.removeSettings}
	}
	if err := e.DeleteScope(ctx, "channel:"+id); err != nil {
		return err
	}
	if err := e.Host.Close(ctx); err != nil {
		return err
	}
	if err := h.presets.Remove(channelPreset(id)); err != nil && !errors.Is(err, agentpreset.ErrNotFound) {
		return err
	}
	return errors.Join(os.RemoveAll(filepath.Join(h.root, id)), os.RemoveAll(filepath.Join(h.workspaceRoot, id)))
}

func (h *channelHosts) Activity() (sessionformat.ActivitySnapshot, error) {
	out := sessionformat.ActivitySnapshot{Idle: true}
	for _, e := range h.all() {
		a, err := e.Host.Activity()
		if err != nil {
			return out, err
		}
		out.Idle = out.Idle && a.Idle
		if a.Since.After(out.Since) {
			out.Since = a.Since
		}
	}
	return out, nil
}

// notifyMain hands a message to the main chat, where Kami passes it on.
func notifyMain(native *hostruntime.NativeHost, mainSession func() string) func(context.Context, string, string) error {
	sender := uuid.NewSHA1(uuid.NameSpaceOID, []byte("kami-channels")).String()
	return func(ctx context.Context, id, text string) error {
		session := mainSession()
		if strings.TrimSpace(session) == "" {
			return errors.New("the main chat does not exist yet")
		}
		return native.DeliverProactive(ctx, session, sender, id, text, nil)
	}
}
