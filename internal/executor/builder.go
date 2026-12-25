package executor

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"time"

	"kami/harness/assembly"
	"kami/harness/content"
	"kami/harness/jobs"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/agentfs"
)

// Builder is installed only in the container worker binary. The Host shares one
// filesystem skill provider with its Sessions.
type Builder struct {
	// HomeEnvironment returns the HomeEnvironment of the session's own home.
	HomeEnvironment func(sessionID string) []string
	// Bounds limits the shell of a session, in every permission mode, to what the
	// Access lists. The shell then gets no variables of the Host's. A session
	// without bounds gets nil.
	Bounds func(sessionID string) *Access
	// SessionEnvironment provides ordinary process settings at runtime assembly.
	SessionEnvironment func(string) []string
	RuntimeMode        string
	verifiedMode       string
	Skills             *skills.Registry
	WebFetcher         tools.WebFetcher
	WebSearcher        tools.WebSearcher
	ImageAttachments   interface {
		tools.ImageAttachmentWriter
		tools.ImageReferenceReader
	}
	ImageInputEnabled bool
	ImageGenerator    tools.ImageGenerator
	ImageSaved        func(content.ImageAttachment, string)
	// BrowserRoot holds the browser sockets of every Session. It is empty in the
	// image, where only one Host uses the usual place.
	BrowserRoot string
	// Limit is for every tool that takes a path. With one there is no shell.
	Limit agentfs.Limit
}

// NewVerifiedBuilder performs the Host-wide mount and file-semantics check
// once at startup. Every Session built from this value uses the same already
// verified container environment; a separately constructed Builder still
// checks its runtime before creating a Shell executor.
func NewVerifiedBuilder(mode string) (Builder, error) {
	if err := VerifyHostRuntime(mode); err != nil {
		return Builder{}, err
	}
	registry := &skills.Registry{DSHHome: skills.UserDSHHome, AgentsHome: skills.UserAgentsHome}
	return Builder{RuntimeMode: mode, verifiedMode: mode, Skills: registry}, nil
}

func (b Builder) BuildNative(ctx context.Context, identity assembly.NativeRuntimeIdentity, reason string) (assembly.Resources, error) {
	if identity.UserID == "" || identity.SessionID == "" || !filepath.IsAbs(identity.Workspace) ||
		(reason != "activation" && reason != "resume") {
		return assembly.Resources{}, errors.New("invalid native container Assembly identity")
	}
	cwd := identity.CWD
	if cwd == "" {
		cwd = identity.Workspace
	}
	if !filepath.IsAbs(cwd) || len(cwd) > 4096 {
		return assembly.Resources{}, errors.New("native container Agent cwd must be absolute")
	}
	if b.Limit != nil {
		if _, err := b.Limit(cwd); err != nil {
			return assembly.Resources{}, err
		}
	}
	return b.build(ctx, identity.UserID, identity.SessionID, cwd)
}

func (b Builder) build(ctx context.Context, userID, sessionID, cwd string) (assembly.Resources, error) {
	if err := ctx.Err(); err != nil {
		return assembly.Resources{}, err
	}
	if b.verifiedMode != b.RuntimeMode {
		if err := VerifyHostRuntime(b.RuntimeMode); err != nil {
			return assembly.Resources{}, err
		}
	}
	environment, err := browserEnvironment(cmp.Or(b.BrowserRoot, defaultBrowserRoot), sessionID)
	if err != nil {
		return assembly.Resources{}, err
	}
	jobRegistry, err := jobs.New(context.Background(), jobs.DefaultMaxConcurrent, jobs.DefaultRetainBytes, nil)
	if err != nil {
		return assembly.Resources{}, err
	}
	if b.SessionEnvironment != nil {
		environment = append(environment, b.SessionEnvironment(sessionID)...)
	}
	var home []string
	if b.HomeEnvironment != nil {
		home = b.HomeEnvironment(sessionID)
	}
	var bounds *Access
	if b.Bounds != nil {
		bounds = b.Bounds(sessionID)
	}
	// A simulation has its own limit, and no shell.
	limit, search := b.Limit, tools.SearchCommand(nil)
	var private *privateData
	if limit == nil {
		private = &privateData{folder: skills.UserDSHHome}
		limit, search = private.limit, private.command
	}
	resources := assembly.Resources{
		Files:           agentfs.ContainerView{DefaultWorkdir: cwd, Limit: limit},
		ConfineMutation: confineMutation,
		ProbeSandbox:    probeSandbox,
		Shell:           Executor{verified: true, home: home, environment: environment, bounds: bounds, private: private},
		DefaultWorkdir:  cwd,
		Jobs:            jobRegistry,
		Skills:          b.Skills,
		Close: func() error {
			stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			jobsErr := jobRegistry.Close(stopCtx)
			return jobsErr
		},
	}
	if b.Limit != nil {
		resources.Shell = noShell{}
	}
	if private != nil {
		resources.InstructionLimit = private.limit
	}
	if b.WebFetcher != nil {
		resources.ExtraTools = append(resources.ExtraTools, tools.WebFetch{Fetcher: b.WebFetcher, SpillWorkdir: cwd})
	}
	if b.WebSearcher != nil {
		resources.ExtraTools = append(resources.ExtraTools, tools.WebSearch{Searcher: b.WebSearcher, SpillWorkdir: cwd})
	}
	resources.ExtraTools = append(resources.ExtraTools,
		tools.RipgrepSearch{Name: "glob", Workdir: cwd, Limit: limit, Command: search},
		tools.RipgrepSearch{Name: "grep", Workdir: cwd, Limit: limit, Command: search},
	)
	if b.ImageAttachments != nil {
		resources.ExtraTools = append(resources.ExtraTools, tools.ReadImage{View: resources.Files, Attachments: b.ImageAttachments, ImageInputEnabled: b.ImageInputEnabled})
	}
	if b.ImageGenerator != nil {
		resources.ExtraTools = append(resources.ExtraTools, tools.GenerateImage{
			Generator: b.ImageGenerator, Attachments: b.ImageAttachments, References: b.ImageAttachments, UserID: userID, Saved: b.ImageSaved,
		})
	}
	return resources, nil
}

// noShell stands where a command could reach everything on the computer.
type noShell struct{}

func (noShell) Run(context.Context, string, string, int) (tools.ShellResult, error) {
	return tools.ShellResult{}, errNoShell
}

func (noShell) RunStreaming(context.Context, string, string, int, func(string, []byte)) (tools.ShellResult, error) {
	return tools.ShellResult{}, errNoShell
}

var errNoShell = errors.New("this simulation has no shell")
