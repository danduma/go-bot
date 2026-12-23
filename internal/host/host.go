// Package host composes a single personal computer with many durable v4 sessions.
package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kami/enginebridge"
	"kami/extensions/catalog"
	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/attachments"
	"kami/harness/content"
	"kami/harness/interaction"
	"kami/harness/memory"
	"kami/harness/schedule"
	"kami/harness/session"
	"kami/harness/sessionsearch"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/authorization"
	"kami/internal/board"
	"kami/internal/channels"
	"kami/internal/config"
	"kami/internal/connectors"
	"kami/internal/credentials"
	"kami/internal/durablefs"
	"kami/internal/engineadapters/nativehost"
	"kami/internal/executor"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	"kami/internal/inputattachments"
	"kami/internal/mcpclient"
	"kami/internal/modelauth"
	"kami/internal/modelsettings"
	"kami/internal/plugins"
	"kami/internal/proactive"
	"kami/internal/sessionmeta"
	"kami/internal/spacemarket"
	"kami/internal/spaces"
	"kami/internal/team/definitions"
	teamipc "kami/internal/team/ipc"
	teamservice "kami/internal/team/service"
	teamfiles "kami/internal/team/store/files"
	mcpconfig "kami/mcp"
	"kami/plugin"
	imageproviders "kami/providers/image"
	"kami/providers/image/codex"
	"kami/providers/model/mainmodel"
	webproviders "kami/providers/web"
	builtin "kami/providers/web/builtin"
	"kami/web"
)

type Ready struct {
	RunID      string `json:"runId"`
	APIVersion string `json:"apiVersion"`
}

// Run starts a Controller-managed Host after validating its startup configuration.
func Run(ctx context.Context, c config.Config) error {
	if err := c.ValidateHost(); err != nil {
		return err
	}
	return run(ctx, c, func(options web.Options) (web.SearchProvider, error) {
		return webproviders.New(webproviders.Default, options)
	}, builtin.Fetcher{})
}

func sessionLogRoot(dataRoot string) string {
	return filepath.Join(dataRoot, skills.UserDSHHomeDir, "sessions")
}

func run(ctx context.Context, c config.Config, newSearchProvider web.Factory, fetch tools.WebFetcher) error {
	root := config.DataRoot
	if err := durablefs.EnsureDirectory(root); err != nil {
		return err
	}
	if err := seedDevelopmentDependencies(filepath.Join(root, "workspaces", "spaces"), os.Getenv("KAMI_DEV_NODE_MODULES")); err != nil {
		return fmt.Errorf("initialize development dependencies: %w", err)
	}
	mode := "container"
	if c.Host.DataMounted {
		mode = "mounted"
	}
	builder, err := executor.NewVerifiedBuilder(mode)
	if err != nil {
		return err
	}
	metadata := &sessionmeta.Store{Root: sessionmeta.Directory(root)}
	var connectorRef atomic.Pointer[connectors.Service]
	builder.SessionEnvironment = func(id string) []string {
		environment := metadata.Environment(id)
		record, err := metadata.Read(id)
		if service := connectorRef.Load(); service != nil && err == nil && record.OwnerScope == "personal" {
			environment = append(environment, service.Environment()...)
		}
		return environment
	}
	var coordinatorRef atomic.Pointer[coordinatorHosts]
	var channelRef atomic.Pointer[channelHosts]
	search := &hostWebSearch{defaultFactory: newSearchProvider}
	imageGeneration := &hostImageGeneration{}
	dshHome := filepath.Join(root, skills.UserDSHHomeDir)
	credentialStore, err := credentials.Open(filepath.Join(dshHome, credentials.Filename), credentials.Options{Watch: true})
	if err != nil {
		return err
	}
	defer credentialStore.Close()
	marketURL := os.Getenv("KAMI_PLUGIN_CATALOG_URL")
	if marketURL == "" {
		marketURL = catalog.DefaultURL
	}
	market := catalog.NewRemote(marketURL)
	account, newAccount, err := openAccountSettings(ctx, dshHome, c.Host.AccountID, credentialStore)
	if err != nil {
		return fmt.Errorf("open account settings: %w", err)
	}

	if err := seedSkillCreator(dshHome, skills.UserAgentsHome); err != nil {
		return fmt.Errorf("initialize skill-creator: %w", err)
	}
	spaceStore, err := spaces.Open(filepath.Join(dshHome, "spaces", "spaces.sqlite"), filepath.Join(root, "workspaces", "spaces"))
	if err != nil {
		return fmt.Errorf("open spaces: %w", err)
	}
	defer spaceStore.Close()
	spaceMarket := spacemarket.New(ctx, spaceStore, account, os.Getenv("KAMI_SPACE_CATALOG_URL"))
	defer spaceMarket.Close()
	go spaceMarket.Run()

	if err := seedSpaceBuilder(dshHome, skills.UserAgentsHome); err != nil {
		return err
	}
	images := attachments.Store{API: attachments.LocalObjectAPI{Root: dshHome}}
	files := attachments.FileStore{Root: dshHome}
	requestImages := &attachments.RequestImages{Store: images, MaxWidth: 2048, MaxHeight: 2048, MaxBytes: 4 << 20}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// The agent deliberately uses the deployment's configured HTTP(S) proxy.
	defer transport.CloseIdleConnections()
	model := mainmodel.Model{Images: requestImages, ImageAccessPath: images.ImageHostPath, Transport: transport}
	models := &hostModels{base: model, account: account}
	models.refresh()
	builder.WebFetcher = fetch
	builder.ImageAttachments = images
	builder.ImageInputEnabled = true
	builder.WebSearcher = search
	// Image generation is currently supplied by CLI plugins. Keep the native
	// implementation and stored settings available for future composition.
	const builtinImageGenerationEnabled = false
	if builtinImageGenerationEnabled {
		builder.ImageGenerator = imageGeneration
	}
	pages, err := board.Open(filepath.Join(dshHome, "storages", "board.json"))
	if err != nil {
		return err
	}
	// cmd/codex-images runs the Codex CLI that is signed in on this computer.
	if url := os.Getenv("KAMI_CODEX_IMAGES_URL"); url != "" {
		builder.ImageGenerator = codexImages{codex.New(url)}
	}
	builder.ImageSaved = func(ref content.ImageAttachment, prompt string) {
		if err := pages.AddMedia(board.Media{ID: ref.ID, Prompt: prompt, Width: ref.Width, Height: ref.Height}); err != nil {
			slog.Warn("record created picture", "error", err)
		}
	}
	pluginStreams := plugin.NewStreamHub()
	native := &hostruntime.NativeHost{PluginStreams: pluginStreams, UserID: c.Host.AccountID, Mode: "host", StartedAt: time.Now().UTC(), ReserveScheduleModel: models.reserve}
	var backgroundRef atomic.Pointer[backgroundService]
	noteBackgroundChange := func() {
		if background := backgroundRef.Load(); background != nil {
			if err := background.changed(); err != nil {
				slog.Warn("record proactive information change", "error", err)
			}
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	commonAuthorization := authorization.New(credentialStore)
	modelOAuth := modelauth.New(credentialStore, commonAuthorization, nil)
	defer modelOAuth.Close()
	models.oauth = modelOAuth
	modelSurface := authorization.NewScopedSurface(runCtx, commonAuthorization, func() { models.refresh() }, func(key string) bool { return strings.HasPrefix(key, "model/oauth-") })
	defer modelSurface.Close()
	capabilitiesChanged := func() { native.WakeSessions(); noteBackgroundChange() }
	mcpManager := mcpclient.NewManager(runCtx, mcpclient.ManagerOptions{Authorization: commonAuthorization, Credentials: credentialStore, Images: images, CWD: root, Changed: capabilitiesChanged})
	defer mcpManager.Close()
	connectorService, err := connectors.Open(runCtx, connectors.Options{
		Path: filepath.Join(dshHome, "connectors", "connectors.sqlite"), Credentials: credentialStore, Authorization: commonAuthorization, MCP: mcpManager, Changed: capabilitiesChanged,
	})
	if err != nil {
		return fmt.Errorf("open connectors: %w", err)
	}
	connectorRef.Store(connectorService)
	defer connectorService.Close()
	extensions, err := plugins.NewManager(runCtx, plugins.ManagerConfig{
		Directory: filepath.Join(dshHome, "plugins"),
		Runtime: plugins.RuntimeConfig{Streams: pluginStreams, UserID: c.Host.AccountID, HostID: c.Host.RunID, Authorization: commonAuthorization, Credentials: credentialStore, Main: "/usr/share/kami/cordis/src/main.mjs", Home: "/root", DSHHome: dshHome, MCP: mcpManager, Skills: builder.Skills, Workspace: root,
			ProactiveChanged: func() error {
				if background := backgroundRef.Load(); background != nil {
					return background.changed()
				}
				return errors.New("proactive service is not ready")
			},
			ProactiveNotify: func(event proactive.PluginEvent) (proactive.EventReceipt, error) {
				if background := backgroundRef.Load(); background != nil {
					return background.service.Notify(event)
				}
				return proactive.EventReceipt{Reason: "not-ready"}, nil
			}},
		PackageMain: "/usr/share/kami/cordis/src/package-main.mjs", Changed: capabilitiesChanged,
	})
	if err != nil {
		return err
	}
	defer extensions.Close()
	presets := newHostPresetRegistry(extensions.PresetCatalog, mcpManager.PresetCatalog)
	builder.Skills.Providers = extensions.Skills
	native.PluginsChanges = extensions.Changes
	native.MCPChanges = mcpManager.Changes
	scheduleStore := schedule.FileStore{Path: filepath.Join(dshHome, "storages", "schedule.json")}
	native.Schedule, err = schedule.NewHostService(scheduleStore, native.PrepareSchedule, native.DeliverSchedule)
	if err != nil {
		return err
	}
	native.Schedule.SetDestinationCreator(native.EnsureScheduleDestination)
	claims := &sessionformat.ProcessClaims{}
	atWorkspace := func(cwd string) sessionformat.FileStore {
		return sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: cwd, Claim: claims.Acquire}
	}
	resolveStore := func(ctx context.Context, sid string) (sessionformat.FileStore, error) {
		header, err := findHostSession(ctx, root, sid)
		return atWorkspace(header.CWD), err
	}
	native.PrepareMain = func(ctx context.Context, sid, locale string) error {
		if _, err := findHostSession(ctx, root, sid); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		preset, err := presets.Resolve(ctx, "")
		if err != nil {
			return err
		}
		return ensureMainJournal(ctx, root, sid, locale, claims.Acquire, preset.ID())
	}
	native.WorkspaceForSession = func(sid string) string {
		header, _ := findHostSession(context.Background(), root, sid)
		return header.CWD
	}
	native.Archived = func(sid string) (bool, error) {
		store, err := resolveStore(context.Background(), sid)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return archivedChat(store, sid)
	}
	native.SaveArchive = func(ctx context.Context, sid string) error {
		store, err := resolveStore(ctx, sid)
		if err != nil {
			return err
		}
		return archiveChat(ctx, store, sid)
	}
	var titles titleCache
	native.ReadTitle = func(sid string) string {
		if native.IsMainSession(sid) {
			return "Kami"
		}
		load := func() (string, error) {
			window, err := native.SessionHistoryWindow(context.Background(), sid, sessionformat.HistoryRequest{Kind: sessionformat.HistoryState})
			var title string
			if err == nil {
				_ = json.Unmarshal(window.Views["title"], &title)
			}
			return title, err
		}
		if _, live := native.Session(sid); !live {
			if store, err := resolveStore(context.Background(), sid); err == nil {
				if path, err := store.Path(sid); err == nil {
					title, _ := titles.read(path, load)
					return title
				}
			}
		}
		title, _ := load()
		return title
	}
	native.SaveTitle = func(sid, title string) error {
		runtime, ok := native.Session(sid)
		if !ok {
			return hostruntime.ErrHostSessionAbsent
		}
		return runtime.SetInitialTitle(context.Background(), title)
	}
	native.Schedule.SetSessionTargetCheck(native.ValidateScheduleDestination)
	native.Schedule.ConfigureDelivery(schedule.Limits{
		HistoryDays: c.Schedule.DeliveryHistoryDays, HistoryRecords: c.Schedule.DeliveryHistoryRecords,
		NewSessionIntervalSeconds: c.Schedule.NewSessionIntervalSeconds,
	}, native.ObserveScheduleExecution, native.NotifyScheduleChange)
	native.ReadSessionHeader = func(ctx context.Context, sid string) (sessionformat.Header, error) {
		return findHostSession(ctx, root, sid)
	}
	native.SessionLogInfo = func(sid string) (os.FileInfo, error) {
		store, err := resolveStore(context.Background(), sid)
		if err != nil {
			return nil, err
		}
		path, err := store.Path(sid)
		if err != nil {
			return nil, err
		}
		return os.Stat(path)
	}
	native.ReadSession = func(ctx context.Context, sid string) (sessionformat.PhysicalArtifact, error) {
		store, err := resolveStore(ctx, sid)
		if err != nil {
			return sessionformat.PhysicalArtifact{}, err
		}
		return store.ReadArtifact(ctx, sid)
	}
	indexedHistory := &sessionformat.FileHistoryReader{Configure: func(s *sessionformat.LiveSession) error {
		_, err := interaction.RegisterQuestionProjection(s)
		return err
	}}
	native.ReadHistory = func(ctx context.Context, sid string, request sessionformat.HistoryRequest) (sessionformat.HistoryWindow, error) {
		store, err := resolveStore(ctx, sid)
		if err != nil {
			return sessionformat.HistoryWindow{}, err
		}
		return indexedHistory.Read(ctx, store, sid, request)
	}

	native.List = func(ctx context.Context, cursor string, limit int) (sessionformat.SessionListPage, error) {
		return listHostSessions(ctx, root, cursor, limit)
	}
	native.LatestSession = func(ctx context.Context) (sessionformat.SessionListPage, error) {
		return latestHostSession(ctx, root)
	}
	accountMemory := memory.NewStore(filepath.Join(dshHome, "memories"))
	history, err := sessionsearch.Open(ctx, "/var/lib/kami/session-search.sqlite", c.Host.AccountID, sessionsearch.Source{
		List: native.List, Snapshot: historySnapshot(native), Title: native.ReadTitle,
	})
	if err != nil {
		return fmt.Errorf("open Host session search index: %w", err)
	}
	defer history.Close()
	// Every search synchronizes again, so this only saves the first one from
	// waiting, and must not hold up a Host with many chats.
	indexed := make(chan struct{})
	go func() {
		defer close(indexed)
		if err := history.Sync(runCtx); err != nil && runCtx.Err() == nil {
			slog.Error("sync Host session search index", "error", err)
		}
	}()
	defer func() { cancel(); <-indexed }()
	assembleRuntime := func(sid, workspace, preset string, unattended bool) (*hostruntime.NativeRuntime, error) {
		ownerRecord, err := sessionmeta.Read(root, sid)
		if err != nil {
			return nil, err
		}
		personal := ownerRecord.OwnerScope == "personal"
		messageAccepted := func() {
			if personal {
				noteBackgroundChange()
			}
		}
		runtime := &hostruntime.NativeRuntime{
			Factory: assembly.NativeFactory{
				Presets: presets,
				Storage: executor.NativeFileStorage{Store: atWorkspace(workspace), SessionID: sid},
				Builder: builder, Model: model, ResolveTurnModel: func(context.Context) (agent.TurnModel, error) {
					if native.IsMainSession(sid) {
						return models.backgroundRoute(sid)
					}
					return models.route(sid)
				}, ResolveSelectedModel: models.selected,
				PresetToolProviders: map[string]assembly.NativePresetToolProvider{
					"space": newSpaceToolProvider(spaceStore),
				},
				ToolSource: extensions.Tools, PromptSource: extensions.AssemblePrompt, ToolInvocationSource: extensions.ToolInvocations,
				ExtensionScope: func() assembly.NativeExtensionScope { return mcpManager.NewScope() },
				ContextSource: func(ctx context.Context, id string) ([]agent.RuntimeContextSection, error) {
					record, err := metadata.Read(id)
					text := record.Context.Text
					if err != nil {
						return nil, err
					}
					var sections []agent.RuntimeContextSection
					if personal {
						sections = pages.Sections()
					}
					if text != "" {
						sections = append(sections, agent.RuntimeContextSection{Name: "session-context", Text: text, Source: "builtin:session-context"})
					}
					return sections, nil
				},
				Provider: "unconfigured", ModelID: "unconfigured", SystemPrompt: assembly.DefaultCoreSystemPrompt,
				Limits: agent.Limits{MaxSteps: 256, MaxToolCalls: 512, MaxModelCalls: 320, MaxParallelToolCalls: 4,
					ContextWindowTokens: config.ModelContextWindow, ReservedOutputTokens: 16 * 1024, ContextHeadroomTokens: 8 * 1024},
				Schedule: native.Schedule, FileAttachments: files, Memory: accountMemory, SessionSearch: history,
				MemoryChanged: func(ctx context.Context) {
					if source, ok := agent.TurnSourceFromContext(ctx); !ok || source.Kind != "agent-message" {
						noteBackgroundChange()
					}
				},
			},
			Identity:            assembly.NativeRuntimeIdentity{UserID: c.Host.AccountID, SessionID: sid, Workspace: workspace, AgentPreset: preset},
			HostOwnsSchedule:    true,
			UserMessageAccepted: messageAccepted,
			TitleGenerator: func(ctx context.Context, route agent.ModelRoute, text string) (string, error) {
				return models.generateTitle(ctx, route, text)
			},
			TurnCommitted: func(events []sessionformat.Event) {
				if background := backgroundRef.Load(); personal && background != nil {
					background.observeTurn(events)
				}
				if personal {
					if text := unpromptedReply(events); text != "" {
						if err := pages.AddNotice(sid, text); err != nil {
							slog.Warn("record phone notice", "error", err)
						}
					}
				}
			},
		}
		if native.IsMainSession(sid) || !personal {
			runtime.TitleGenerator = nil
		}
		if personal {
			runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
				tools := pages.Tools()
				if hosts := channelRef.Load(); hosts != nil {
					tools = append(tools, hosts.service.OwnerTools(unattended)...)
				}
				tools = append(tools, connectorService.Tools(connectors.Scope{All: true, Unattended: unattended, Workspace: workspace})...)
				return tools, nil
			}
		}
		return runtime, nil
	}
	buildRuntime := func(sid, workspace, preset string) (*hostruntime.NativeRuntime, error) {
		return assembleRuntime(sid, workspace, preset, false)
	}
	background, err := newBackgroundService(root, native, models, atWorkspace, func(sid, workspace, preset string) (*hostruntime.NativeRuntime, error) {
		return assembleRuntime(sid, workspace, preset, true)
	})
	if err != nil {
		return fmt.Errorf("prepare proactive service: %w", err)
	}
	backgroundRef.Store(background)
	background.pages = pages
	background.capabilityContext = func() ([]agent.RuntimeContextSection, error) {
		records, err := credentialStore.ListRecords()
		if err != nil {
			return nil, err
		}
		flows := commonAuthorization.List()
		data, _ := json.Marshal(map[string]any{"credentialEntries": records[:min(len(records), 64)], "authorizationMethods": flows[:min(len(flows), 64)], "truncated": len(records) > 64 || len(flows) > 64})
		return []agent.RuntimeContextSection{{Name: "proactive:connections", Text: "Known authorization entry points and credential-presence metadata only. These do not prove that an external service is usable; native CLI grants can live outside this store. Actual available tools/skills and their outcomes remain authoritative. No secret values are included: " + string(data)}}, nil
	}
	unsubscribeCredentials := credentialStore.Subscribe(func(credentials.Update) { noteBackgroundChange() })
	unsubscribeAuthorization := commonAuthorization.Subscribe(func(string, string) { noteBackgroundChange() })
	defer unsubscribeCredentials()
	defer unsubscribeAuthorization()
	native.MainReady = background.mainReady
	var applyAccountMu sync.Mutex
	applyAccount := func() {
		applyAccountMu.Lock()
		defer applyAccountMu.Unlock()
		modelChanged := models.refresh()
		if err := search.configure(account.ProviderSettings(false).Current(webproviders.Default)); err != nil {
			slog.Warn("apply search settings", "error", err)
		}
		if err := imageGeneration.configure(account.ProviderSettings(true).Current(imageproviders.Default)); err != nil {
			slog.Warn("apply image settings", "error", err)
		}
		d := account.Snapshot()
		background.settings.Store(&backgroundSettings{Enabled: d.Proactive.Enabled, MainSessionID: d.MainSessionID})
		if native.IsMainSession(d.MainSessionID) {
			if err := background.mainReady(runCtx, d.MainSessionID); err != nil {
				slog.Warn("apply proactive settings", "error", err)
			}
		}
		if modelChanged {
			native.WakeSessions()
			if coordinator := coordinatorRef.Load(); coordinator != nil {
				coordinator.Wake()
			}
			if hosts := channelRef.Load(); hosts != nil {
				hosts.Wake()
			}
			native.Schedule.NotifyModelChange()
			if err := background.service.ModelChanged(); err != nil {
				slog.Warn("notify model change", "error", err)
			}
		}
	}
	applyAccount()
	unsubscribeAccount := account.Subscribe(applyAccount)
	defer unsubscribeAccount()
	unsubscribeProviderCredentials := credentialStore.Subscribe(func(credentials.Update) {
		applyAccount()
	})
	defer unsubscribeProviderCredentials()
	// Restore an existing main journal before background services start. A new
	// account waits for /host/start so its welcome uses the requested locale.
	if _, e := findHostSession(runCtx, root, account.Snapshot().MainSessionID); e == nil {
		if err := native.EnsureMainSession(runCtx, account.Snapshot().MainSessionID, ""); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}

	backgroundDone := make(chan error, 1)
	go func() { backgroundDone <- background.service.Run(runCtx) }()
	defer func() {
		cancel()
		if err := <-backgroundDone; err != nil {
			slog.Error("proactive service stopped", "error", err)
		}
		if background.live != nil {
			_ = background.live.Close()
		}
	}()
	native.BuildInWorkspace = func(sid string, create schedule.TargetCreate) (*hostruntime.NativeRuntime, error) {
		if create.AgentPreset == proactive.PresetID || create.AgentPreset == teamCoordinatorPreset {
			return nil, errors.New("internal Agent composition cannot be selected by a public Session")
		}
		workspace := create.CWD
		if workspace == "" {
			workspace = root
		}
		workspace = filepath.Clean(workspace)
		relative, err := filepath.Rel(root, workspace)
		if err != nil || !filepath.IsLocal(relative) {
			return nil, schedule.ErrInvalid
		}
		if err := durablefs.EnsureDirectory(workspace); err != nil {
			return nil, err
		}
		return buildRuntime(sid, workspace, create.AgentPreset)
	}
	native.Build = func(sid string, resume bool) (*hostruntime.NativeRuntime, error) {
		if resume {
			header, err := findHostSession(context.Background(), root, sid)
			if err != nil {
				return nil, err
			}
			if header.AgentPreset == proactive.PresetID || header.AgentPreset == teamCoordinatorPreset {
				return nil, errors.New("internal Agent composition cannot be selected by a public Session")
			}
			return buildRuntime(sid, header.CWD, header.AgentPreset)
		}
		return native.BuildInWorkspace(sid, schedule.TargetCreate{CWD: defaultSessionWorkspace(root, sid)})
	}
	teamStore, err := teamfiles.Open(filepath.Join(dshHome, "teams"))
	if err != nil {
		return fmt.Errorf("open Team storage: %w", err)
	}
	defer teamStore.Close()
	cliServer, err := teamipc.NewServer(runCtx, filepath.Join(dshHome, "team.sock"))
	if err != nil {
		return err
	}
	defer cliServer.Close()
	coordinators := &coordinatorHosts{userID: c.Host.AccountID, root: teamStore.Root(), workspaceRoot: filepath.Join(root, "workspaces", "teams"), build: buildRuntime, metadata: metadata, files: files, images: images, prepare: models.reserve, removeSettings: models.forget, claim: claims.Acquire}
	coordinatorRef.Store(coordinators)
	defer coordinators.Close()
	channelAgents := &channelHosts{engines: map[string]*nativehost.Engine{}, userID: c.Host.AccountID, root: filepath.Join(dshHome, "channels"), workspaceRoot: filepath.Join(root, "workspaces", "channels"), presets: presets, build: buildRuntime, metadata: metadata, files: files, images: images, prepare: models.reserve, removeSettings: models.forget, claim: claims.Acquire}
	channelService, err := channels.Open(runCtx, channels.Options{
		Path: filepath.Join(dshHome, "channels", "channels.sqlite"), Credentials: credentialStore, Attachments: inputattachments.Store{Files: files, Images: images},
		Open: channelAgents.Open, Forget: channelAgents.Forget, ReadFile: readChannelFile,
		NotifyMain: notifyMain(native, func() string { return account.Snapshot().MainSessionID }),
	})
	if err != nil {
		return fmt.Errorf("open channels: %w", err)
	}
	channelAgents.service = channelService
	channelAgents.tools = func(ch channels.Channel, workspace string) []agent.Tool {
		return connectorService.Tools(channelScope(ch, workspace))
	}
	channelRef.Store(channelAgents)
	defer func() { _ = channelService.Close(); channelAgents.Close() }()
	bridge, err := enginebridge.NewRegistry(&nativehost.Engine{ID: "native-default", JournalRoot: sessionLogRoot(root), DeleteSessionSettings: models.forget, Host: native, Metadata: metadata, Files: files, Images: images, PrepareSession: models.reserve})
	if err != nil {
		return err
	}
	teams, err := teamservice.New(runCtx, teamStore, bridge, teamservice.WithCoordinator(coordinators.Open), teamservice.WithCoordinatorCleanup(coordinators.Delete), teamservice.WithWorkspaceRoot(filepath.Join(root, "workspaces", "teams")), teamservice.WithCLISocket(filepath.Join(dshHome, "team.sock")))
	if err != nil {
		return fmt.Errorf("start Team service: %w", err)
	}
	defer teams.Close()
	cliServer.Service = teams
	cliServer.Start()
	definitionLibrary, err := definitions.New(filepath.Join(dshHome, "team-definitions"))
	if err != nil {
		return fmt.Errorf("open Team definitions: %w", err)
	}
	teamHTTP := httpapi.NewTeamHTTP(teams, httpapi.TeamHTTPOptions{Definitions: definitionLibrary, Attachments: &inputattachments.Store{Files: files, Images: images}})
	presentationHTTP := httpapi.NewNativePresentationHTTP(httpapi.NativePresentations{
		Read: func(ctx context.Context, tid, cid string) ([]httpapi.PresentationSession, error) {
			return conversationPresentations(ctx, teams, coordinators, native, tid, cid)
		},
		Workspace: func(ctx context.Context, tid, cid, sid string) (string, error) {
			st, _, err := teams.Read(tid)
			if err != nil {
				return "", err
			}
			if st.Conversations[cid].Kind == "group" {
				return coordinators.PresentationWorkspace(ctx, tid, sid)
			}
			return privatePresentationWorkspace(ctx, teams, native, tid, cid, sid)
		},
	})
	if err = native.Schedule.Start(runCtx); err != nil {
		return err
	}
	base := httpapi.NewNativeHostHTTP(native, httpapi.NativeWorkerHTTPOptions{
		ExtraActivity: func() (sessionformat.ActivitySnapshot, error) {
			activity, err := coordinators.Activity()
			other, e := channelAgents.Activity()
			activity.Idle = activity.Idle && other.Idle
			if other.Since.After(activity.Since) {
				activity.Since = other.Since
			}
			return activity, errors.Join(err, e)
		},
		PresentationSessions: func() map[string]httpapi.NativePresentationRuntime {
			return nativePresentationSources(root, native, coordinators)
		},
		TeamEvents:    teams.SubscribeAll,
		HostFilesRoot: root,
		SessionVisible: func(id string) bool {
			meta, err := sessionmeta.Read(root, id)
			return err == nil && meta.OwnerScope == "personal"
		},
		ReadSchedules: scheduleStore.Load,
		Images:        images, Files: files, ImageInputEnabled: true,
	})
	var draining atomic.Bool
	ready := Ready{RunID: c.Host.RunID, APIVersion: "v1"}
	accountHTTP := &hostAccountHTTP{oauth: modelOAuth, modelSurface: modelSurface, store: account, native: native, models: models, background: background, base: base}
	accountHTTP.applyProvider = func(image bool) error {
		if image {
			return imageGeneration.configure(account.ProviderSettings(true).Current(imageproviders.Default))
		}
		return search.configure(account.ProviderSettings(false).Current(webproviders.Default))
	}
	accountPlugins := &hostPluginSettings{store: account, runtime: extensions, market: market}
	marketDone := make(chan struct{})
	go func() {
		defer close(marketDone)
		market.Run(runCtx, func(err error) { slog.Warn("refresh plugin catalog", "error", err) })
	}()
	defer func() { cancel(); <-marketDone }()
	go func() {
		if !newAccount {
			complete, err := accountPlugins.restoreInstalled(runCtx)
			if err != nil {
				slog.Warn("start installed plugins", "error", err)
			}
			if complete {
				return
			}
		}
		if err := market.Wait(runCtx); err != nil {
			return
		}
		if err := accountPlugins.restore(runCtx, newAccount); err != nil {
			slog.Warn("restore saved plugins", "error", err)
		}
	}()
	spaceHTTP := spaceMarket.SpaceHandler()
	spaceMarketHTTP := spaceMarket.Handler()
	boardHTTP := board.NewHandler(board.Handler{Store: pages, Image: func(ctx context.Context, id string) ([]byte, error) {
		image, err := images.LoadReferenceImage(ctx, id)
		return image.Data, err
	}, Memory: accountMemory, Running: func() bool { return background.service.Status().Phase == "running" }, Refresh: func() error {
		if !background.service.RunNow() {
			return board.ErrDisabled
		}
		return nil
	}})
	pluginHTTP := extensions.Handler()
	mcpHTTP := mcpManager.Handler()
	channelHTTP, connectorHTTP := channelService.Handler(), connectorService.Handler()
	if err := connectorService.Start(); err != nil {
		return fmt.Errorf("start connectors: %w", err)
	}
	if err := channelService.Start(); err != nil {
		return fmt.Errorf("start channels: %w", err)
	}
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/host/plugins/prepare":
			if r.Method != http.MethodPost {
				w.WriteHeader(405)
				return
			}
			if err := accountPlugins.restore(r.Context()); err != nil {
				settingsError(w, 422, "plugin_operation_failed")
				return
			}
			settingsJSON(w, 200, accountPlugins.pluginView(r.Context(), account.Snapshot().Plugins))
		case "/v1/host/plugins/runtime/restart":
			accountPlugins.restartPluginsHTTP(w, r)
		case "/readyz":
			if draining.Load() {
				http.Error(w, "draining", 503)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(ready)
		case "/v1/capabilities":
			_ = json.NewEncoder(w).Encode(map[string]any{"model": models.defaultModel(), "protocol": models.defaultProtocol(), "protocols": []string{modelsettings.Responses, modelsettings.AnthropicMessages}, "search": search.configured(), "apiVersion": "v1"})
		case "/internal/host/shutdown":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", 405)
				return
			}
			draining.Store(true)
			w.WriteHeader(202)
			cancel()
		default:
			if strings.HasPrefix(r.URL.Path, "/v1/teams/") && (strings.HasSuffix(r.URL.Path, "/presentations") || strings.Contains(r.URL.Path, "/conversations/") && strings.Contains(r.URL.Path, "/sessions/")) {
				presentationHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/v1/teams" || strings.HasPrefix(r.URL.Path, "/v1/teams/") {
				teamHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == channels.Path || strings.HasPrefix(r.URL.Path, channels.Path+"/") {
				channelHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == connectors.Path || strings.HasPrefix(r.URL.Path, connectors.Path+"/") {
				connectorHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == spacemarket.Path || strings.HasPrefix(r.URL.Path, spacemarket.Path+"/") {
				spaceMarketHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == board.Path || strings.HasPrefix(r.URL.Path, board.Path+"/") {
				boardHTTP.ServeHTTP(w, r)
				return
			}
			if accountPlugins.servePluginAsset(w, r) {
				return
			}
			if r.URL.Path == "/v1/spaces" || strings.HasPrefix(r.URL.Path, "/v1/spaces/") {
				spaceHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == mcpconfig.InternalPath || strings.HasPrefix(r.URL.Path, mcpconfig.InternalPath+"/") {
				mcpHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == plugin.InternalPath || strings.HasPrefix(r.URL.Path, plugin.InternalPath+"/") {
				pluginHTTP.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == plugin.SettingsPath || strings.HasPrefix(r.URL.Path, plugin.SettingsPath+"/") {
				accountPlugins.pluginsHTTP(w, r)
				return
			}
			accountHTTP.ServeHTTP(w, r)
		}
	})
	server := &http.Server{Handler: httpapi.Authenticate(c.Auth.HostToken, mcpManager.ControllerOAuth(mux)), BaseContext: func(net.Listener) context.Context { return runCtx }, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	listener, err := net.Listen("tcp", config.HostListen)
	if err != nil {
		native.Schedule.Close()
		return err
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	fmt.Printf("Host ready: %s (run=%s)\n", listener.Addr(), ready.RunID)
	var runErr error
	select {
	case <-runCtx.Done():
	case runErr = <-serveErr:
	}
	draining.Store(true)
	cancel()
	shutdown, done := context.WithTimeout(context.Background(), 15*time.Second)
	defer done()
	if e := server.Shutdown(shutdown); e != nil {
		_ = server.Close()
		runErr = errors.Join(runErr, e)
	}
	if errors.Is(runErr, http.ErrServerClosed) {
		runErr = nil
	}
	return errors.Join(runErr, teams.Close(), native.Close(shutdown))
}
