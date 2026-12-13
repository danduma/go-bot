// Command teamfixture serves the real Team service and NativeHost adapter with
// a deterministic model. It is for client integration tests, never production.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"go-bot/enginebridge"
	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/harness/attachments"
	"go-bot/harness/schedule"
	sessionformat "go-bot/harness/session"
	"go-bot/harness/skills"
	"go-bot/harness/tools"
	"go-bot/internal/agentfs"
	"go-bot/internal/engineadapters/nativehost"
	"go-bot/internal/executor"
	"go-bot/internal/hostruntime"
	"go-bot/internal/httpapi"
	"go-bot/internal/inputattachments"
	"go-bot/internal/modeldata"
	"go-bot/internal/sessionmeta"
	"go-bot/internal/team/definitions"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
	"go-bot/thirdparty/llm"
)

type builder struct{ workspace string }

func (b builder) BuildNative(context.Context, assembly.NativeRuntimeIdentity, string) (assembly.Resources, error) {
	return assembly.Resources{Files: agentfs.ContainerView{DefaultWorkdir: b.workspace}, Shell: shell{}, Skills: &skills.Registry{}, Close: func() error { return nil }}, nil
}

type shell struct{}

func (shell) Run(context.Context, string, string, int) (tools.ShellResult, error) {
	return tools.ShellResult{}, errors.New("fixture does not execute tools")
}

type model struct{ workspace string }

func (model) Complete(context.Context, []agent.Message, []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	return modeldata.AssistantMessage{}, errors.New("fixture expects native streaming")
}
func (m model) StreamChunks(ctx context.Context, messages []agent.Message, _ []agent.ToolSpec, sink agent.ModelStreamSink) (modeldata.AssistantMessage, error) {
	count := 0
	identity := ""
	for _, m := range messages {
		if m.Role != "user" {
			continue
		}
		if strings.HasPrefix(m.Content, "New external conversation messages") {
			count++
		}
		if strings.HasPrefix(m.Content, "Current runtime context.") {
			const prefix = "Assigned identity and instructions (current; supersedes earlier versions):\n"
			if _, after, found := strings.Cut(m.Content, prefix); found {
				identity = strings.SplitN(after, "\n\n", 2)[0]
			}
		}
	}
	latest := ""
	for _, message := range messages {
		if message.Role == "user" && strings.HasPrefix(message.Content, "New external conversation messages") {
			latest = message.Content
		}
	}
	presentID := fmt.Sprintf("present-%d", count)
	alreadyPresented := false
	for _, message := range messages {
		alreadyPresented = alreadyPresented || message.ToolCallID == presentID
	}
	if strings.Contains(latest, "fixture-present") && !alreadyPresented {
		path := filepath.Join(m.workspace, "report.txt")
		if err := os.WriteFile(path, []byte("Verified Team report"), 0600); err != nil {
			return modeldata.AssistantMessage{}, err
		}
		img, err := os.Create(filepath.Join(m.workspace, "preview.png"))
		if err != nil {
			return modeldata.AssistantMessage{}, err
		}
		preview := image.NewRGBA(image.Rect(0, 0, 320, 180))
		for y := 0; y < 180; y++ {
			for x := 0; x < 320; x++ {
				preview.SetRGBA(x, y, color.RGBA{R: uint8(95 + x/4), G: uint8(65 + y/3), B: 180, A: 255})
			}
		}
		err = png.Encode(img, preview)
		_ = img.Close()
		if err != nil {
			return modeldata.AssistantMessage{}, err
		}
		args, _ := json.Marshal(map[string]any{"files": []map[string]string{{"path": path, "description": "Verified Team report"}, {"path": filepath.Join(m.workspace, "preview.png")}}})
		block := agent.ModelStreamChunk{"type": "tool-call", "id": presentID, "name": "present", "arguments": string(args)}
		for _, chunk := range []agent.ModelStreamChunk{{"type": "block-start", "index": 0, "blockType": "tool-call"}, {"type": "tool-call-delta", "index": 0, "id": presentID, "name": "present", "argumentsDelta": string(args)}, {"type": "block-end", "index": 0, "block": block}, {"type": "finish", "reason": agent.ModelStreamChunk{"kind": "tool-calls"}}} {
			if err := sink(chunk); err != nil {
				return modeldata.AssistantMessage{}, err
			}
		}
		return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: presentID, Name: "present", Arguments: string(args)}}, OutputBlocks: []modeldata.AssistantOutputBlock{{Type: "tool-call", ID: presentID, Name: "present", Arguments: string(args)}}}, nil
	}
	text := fmt.Sprintf("Native team reply %d.\n\n%s", count, identity)
	if identity == "fixture-authentication-failure" {
		return modeldata.AssistantMessage{}, &llm.ModelError{Code: llm.ModelErrorAuthenticationFailed, HTTPStatus: 401, Cause: errors.New("private-upstream-diagnostic")}
	}
	if err := sink(agent.ModelStreamChunk{"type": "block-start", "index": 0, "blockType": "text"}); err != nil {
		return modeldata.AssistantMessage{}, err
	}
	for _, word := range strings.SplitAfter(text, " ") {
		select {
		case <-ctx.Done():
			return modeldata.AssistantMessage{}, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
		if err := sink(agent.ModelStreamChunk{"type": "text-delta", "index": 0, "text": word}); err != nil {
			return modeldata.AssistantMessage{}, err
		}
	}
	for _, chunk := range []agent.ModelStreamChunk{{"type": "block-end", "index": 0, "block": agent.ModelStreamChunk{"type": "text", "text": text}}, {"type": "finish", "reason": agent.ModelStreamChunk{"kind": "stop"}}} {
		if err := sink(chunk); err != nil {
			return modeldata.AssistantMessage{}, err
		}
	}
	return modeldata.AssistantMessage{Content: text, OutputBlocks: []modeldata.AssistantOutputBlock{{Type: "text", Text: text}}}, nil
}
func run() error {
	root := flag.String("data-root", "", "temporary test data directory")
	flag.Parse()
	if *root == "" {
		return errors.New("--data-root is required")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	claims := &sessionformat.ProcessClaims{}
	host := &hostruntime.NativeHost{UserID: "team-fixture"}
	metadata := &sessionmeta.Store{Root: sessionmeta.Directory(*root)}
	defer host.Close(context.Background())
	buildRuntime := func(id, workspace string) (*hostruntime.NativeRuntime, error) {
		if err := os.MkdirAll(workspace, 0700); err != nil {
			return nil, err
		}
		store := sessionformat.FileStore{Root: filepath.Join(*root, ".dsh", "sessions"), ProjectCWD: workspace, Claim: claims.Acquire}
		return &hostruntime.NativeRuntime{Identity: assembly.NativeRuntimeIdentity{UserID: host.UserID, SessionID: id, Workspace: workspace}, Factory: assembly.NativeFactory{Storage: executor.NativeFileStorage{Store: store, SessionID: id}, Builder: builder{workspace}, ContextSource: func(ctx context.Context, id string) ([]agent.RuntimeContextSection, error) {
			record, err := metadata.Read(id)
			text := record.Context.Text
			if err != nil || text == "" {
				return nil, err
			}
			return []agent.RuntimeContextSection{{Name: "session-context", Text: text, Source: "builtin:session-context"}}, nil
		}, Model: model{workspace: workspace}, FileAttachments: attachments.FileStore{Root: filepath.Join(*root, ".dsh")}, Provider: "fixture", ModelID: "fixture", SystemPrompt: "Help the user.", Limits: agent.Limits{MaxSteps: 3, MaxToolCalls: 3}}}, nil
	}
	host.WorkspaceForSession = func(id string) string {
		logs := filepath.Join(*root, ".dsh", "sessions")
		projects, _ := os.ReadDir(logs)
		for _, project := range projects {
			if !project.IsDir() {
				continue
			}
			header, err := sessionformat.ReadProjectHeader(ctx, logs, project.Name(), id)
			if err == nil {
				return header.CWD
			}
		}
		return ""
	}
	host.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		workspace := filepath.Join(*root, "workspaces", id)
		if resume {
			workspace = host.WorkspaceForSession(id)
			if workspace == "" {
				return nil, os.ErrNotExist
			}
		}
		return buildRuntime(id, workspace)
	}
	host.BuildInWorkspace = func(id string, create schedule.TargetCreate) (*hostruntime.NativeRuntime, error) {
		return buildRuntime(id, create.CWD)
	}
	home := filepath.Join(*root, ".dsh")
	fileStore := attachments.FileStore{Root: home}
	images := attachments.Store{API: attachments.LocalObjectAPI{Root: home}}
	bridge, err := enginebridge.NewRegistry(&nativehost.Engine{ID: "native-default", JournalRoot: filepath.Join(home, "sessions"), Host: host, Metadata: metadata, Files: fileStore, Images: images})
	if err != nil {
		return err
	}
	store, err := teamfiles.Open(filepath.Join(home, "teams"))
	if err != nil {
		return err
	}
	defer store.Close()
	var coordinatorIDs sync.Map
	engine := func(ref enginebridge.SessionRef) (string, error) {
		var h struct{ ID string }
		data, err := base64.RawURLEncoding.DecodeString(ref.Handle)
		if err != nil {
			return "", err
		}
		err = json.Unmarshal(data, &h)
		return h.ID, err
	}
	service, err := teamservice.New(ctx, store, bridge, teamservice.WithWorkspaceRoot(filepath.Join(*root, "workspaces", "teams")), teamservice.WithCoordinatorCleanup(func(ctx context.Context, id string) error { return bridge.DeleteScope(ctx, "team-coordinator:"+id) }), teamservice.WithCoordinator(func(ctx context.Context, teamID, cid string, ref *enginebridge.SessionRef, options enginebridge.SessionOptions) (enginebridge.Session, error) {
		var session enginebridge.Session
		var err error
		if ref == nil {
			session, err = bridge.Create(ctx, "native-default", options)
		} else {
			session, err = bridge.ResumeConfigured(ctx, *ref, options.Context)
		}
		if err == nil {
			id, e := engine(session.Ref())
			if e != nil {
				return nil, e
			}
			coordinatorIDs.Store(id, teamID)
		}
		return session, err
	}))
	if err != nil {
		return err
	}
	defer service.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	library, err := definitions.New(filepath.Join(home, "team-definitions"))
	if err != nil {
		return err
	}
	teamHTTP := httpapi.NewTeamHTTP(service, httpapi.TeamHTTPOptions{Definitions: library, Attachments: &inputattachments.Store{Files: fileStore, Images: images}})
	sources := func() map[string]httpapi.NativePresentationRuntime {
		result := map[string]httpapi.NativePresentationRuntime{}
		coordinatorIDs.Range(func(key, value any) bool {
			if runtime, ok := host.Session(key.(string)); ok {
				result[key.(string)] = httpapi.NativePresentationRuntime{TeamID: value.(string), Runtime: runtime}
			}
			return true
		})
		live, _ := host.StreamSessions()
		for sid, runtime := range live {
			meta, err := metadata.Read(sid)
			if err == nil && strings.HasPrefix(meta.OwnerScope, "team-direct:") {
				result[sid] = httpapi.NativePresentationRuntime{Runtime: runtime}
			}
		}
		return result
	}
	conversationRead := func(ctx context.Context, tid, cid string) ([]httpapi.PresentationSession, error) {
		st, _, err := service.Read(tid)
		if err != nil {
			return nil, err
		}
		room, ok := st.Conversations[cid]
		if !ok {
			return nil, os.ErrNotExist
		}
		result := []httpapi.PresentationSession{}
		ids := map[string]bool{}
		if room.Kind == "group" {
			for sid, source := range sources() {
				if source.TeamID == tid {
					ids[sid] = true
				}
			}
		} else {
			for _, run := range st.Runs {
				if run.ConversationID == cid && run.Ref != nil {
					sid, err := engine(run.Ref.Session)
					if err != nil {
						return nil, err
					}
					ids[sid] = true
				}
			}
		}
		for sid := range ids {
			artifact, err := host.SessionArtifact(ctx, sid)
			if err != nil {
				return nil, err
			}
			result = append(result, httpapi.PresentationSession{SessionID: sid, Events: artifact.Events})
		}
		return result, nil
	}
	presentationHTTP := httpapi.NewNativePresentationHTTP(httpapi.NativePresentations{Read: conversationRead, Workspace: func(ctx context.Context, tid, cid, sid string) (string, error) {
		sessions, err := conversationRead(ctx, tid, cid)
		if err != nil {
			return "", err
		}
		for _, session := range sessions {
			if session.SessionID == sid {
				return host.WorkspaceForSession(sid), nil
			}
		}
		return "", os.ErrNotExist
	}})

	hostHTTP := httpapi.NewNativeHostHTTP(host, httpapi.NativeWorkerHTTPOptions{Files: fileStore, Images: images, ImageInputEnabled: true, PresentationSessions: sources, TeamEvents: service.SubscribeAll, SessionVisible: func(string) bool { return false }})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/presentations") || strings.Contains(r.URL.Path, "/conversations/") && strings.Contains(r.URL.Path, "/sessions/") {
			presentationHTTP.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/teams") {
			teamHTTP.ServeHTTP(w, r)
		} else {
			hostHTTP.ServeHTTP(w, r)
		}
	}), ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	if err = json.NewEncoder(os.Stdout).Encode(map[string]string{"origin": "http://" + listener.Addr().String()}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
	case err = <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	return server.Shutdown(shutdown)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
