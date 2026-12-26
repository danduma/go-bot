package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"kami/harness/agent"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/apps"
)

// App tools run within the ordinary Agent tool pipeline. Page bridges never expose this tool.
type appTool struct {
	store    *apps.Store
	fileRoot string
	origin   func() approvals.Origin
}

func newAppToolProvider(store *apps.Store, origins ...func() approvals.Origin) assembly.NativePresetToolProvider {
	return func(_ context.Context, identity assembly.NativeRuntimeIdentity, _ *sessionformat.LiveSession, _ assembly.Resources) ([]agent.Tool, error) {
		origin := func() approvals.Origin { return approvals.Origin{Chat: identity.SessionID} }
		if len(origins) > 0 {
			origin = origins[0]
		}
		return []agent.Tool{appTool{store: store, origin: origin}, showAppTool{store: store}}, nil
	}
}

type appArgs struct {
	Query      string                `json:"query"`
	Args       []any                 `json:"args"`
	Changes    []apps.RecordMutation `json:"changes"`
	AssetID    string                `json:"assetId"`
	Offset     int                   `json:"offset"`
	Operation  string                `json:"operation"`
	ID         string                `json:"id"`
	Title      string                `json:"title"`
	Type       string                `json:"type"`
	SourcePath string                `json:"sourcePath"`
	Build      string                `json:"build"`
	Pinned     *bool                 `json:"pinned"`
	Topic      *string               `json:"topic"`
}

func (t appTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "app", Description: "Create, inspect, publish and maintain personal web applications. Build and check projects with ordinary development tools. Publish copies a complete built directory inside the independent App project (projectPath), containing index.html; it does not build code. Before it goes live, Kami opens the build in Chromium at phone size, light and dark. One that throws, stays blank or misses files is not published: you get the reasons and pictures, and the live app stays. Each App has its own chat, which works in its project. Changes to its code go to subagent with projectPath as cwd, from any chat. Load app-builder for SDK and environment details. Use query for one read-only SQL statement over records(collection,id,value,deleted,position,updated_at), with args for bound parameters; 5 seconds, 1000 rows. Use write with changes for atomic put/patch/delete batches; stable changeId per mutation, fields merge and deletion wins. More than 20 deletions waits for the owner through approvals. undo brings back the build before the live one together with its project files, at once; records stay. inspect lists the kept builds. restore_records replaces all current records with the copy kept with a build, and delete removes an App with everything in it; both cannot be undone and wait for the owner to tap a card, so do them only when the owner asks. An App can belong to one of the owner's topics: give its slug as topic with create or update, an empty one for none. An App made in a topic's chat belongs to that topic unless you say otherwise. export_app writes one ZIP with source, records and uploads.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["operation"],"properties":{"operation":{"type":"string","enum":["list","create","inspect","publish","undo","restore_records","delete","update","query","write","import_asset","export_asset","assets","export_app"]},"id":{"type":"string"},"title":{"type":"string"},"type":{"type":"string","enum":["dashboard","travel","shopping","reading","work","finance","health","game","other"]},"assetId":{"type":"string"},"offset":{"type":"integer","minimum":0},"sourcePath":{"type":"string"},"build":{"type":"string"},"query":{"type":"string"},"args":{"type":"array"},"changes":{"type":"array","items":{"type":"object","required":["changeId","operation","collection"],"properties":{"changeId":{"type":"string"},"operation":{"type":"string","enum":["put","patch","delete"]},"collection":{"type":"string"},"id":{"type":"string"},"value":{"type":"object"}}}},"pinned":{"type":"boolean"},"topic":{"type":"string"}}}`)}
}
func (t appTool) Validate(raw json.RawMessage) error {
	var a appArgs
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&a) != nil || decoder.Decode(new(any)) != io.EOF {
		return apps.ErrInvalid
	}
	switch a.Operation {
	case "list":
		return nil
	case "create":
		if strings.TrimSpace(a.Title) == "" {
			return apps.ErrInvalid
		}
		return nil
	case "import_asset", "export_asset", "export_app", "assets", "inspect", "query", "write", "publish", "undo", "restore_records", "delete", "update":
		if uuid.Validate(a.ID) != nil {
			return apps.ErrInvalid
		}
		if (a.Operation == "publish" || a.Operation == "export_app" || a.Operation == "import_asset" || a.Operation == "export_asset") && a.SourcePath == "" {
			return apps.ErrInvalid
		}
		if a.Operation == "export_asset" && uuid.Validate(a.AssetID) != nil {
			return apps.ErrInvalid
		}
		if a.Operation == "restore_records" && a.Build == "" {
			return apps.ErrInvalid
		}
		if a.Operation == "query" && strings.TrimSpace(a.Query) == "" {
			return apps.ErrInvalid
		}
		if a.Operation == "write" && a.Changes == nil {
			return apps.ErrInvalid
		}
		return nil
	}
	return apps.ErrInvalid
}
func (t appTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if e := t.Validate(raw); e != nil {
		return "", e
	}
	var a appArgs
	json.Unmarshal(raw, &a)
	if a.Operation != "list" && a.Operation != "create" {
		metadata, err := t.store.Get(ctx, a.ID)
		if err != nil {
			return "", err
		}
		t.fileRoot = metadata.ProjectPath
	}
	var v any
	var err error
	switch a.Operation {
	case "list":
		v, err = t.store.List(ctx)
	case "create":
		v, err = t.store.CreateIn(ctx, a.Title, a.Type, t.newAppTopic(a.Topic))
	case "inspect":
		metadata, e := t.store.Get(ctx, a.ID)
		err = e
		if err == nil {
			collections, e := t.store.RecordCollections(ctx, a.ID)
			err = e
			if err == nil {
				var problems []apps.PageError
				var builds []apps.KeptBuild
				problems, err = t.store.PageErrors(ctx, a.ID)
				if err == nil {
					builds, err = t.store.Builds(ctx, a.ID)
				}
				v = map[string]any{"app": metadata, "collections": collections, "applicationAvailable": metadata.Published, "errors": problems, "builds": builds}
			}
		}
	case "publish":
		var metadata apps.App
		metadata, err = t.store.Get(ctx, a.ID)
		if err == nil {
			v, err = t.store.PublishFiles(ctx, a.ID, metadata.ProjectPath, a.SourcePath)
		}
	case "undo":
		var undone apps.App
		undone, err = t.store.Undo(ctx, a.ID, a.Build, t.asks())
		v = map[string]any{"app": undone, "next": "The files of the project are those of the build that is live now. Read them again before you change anything."}
	case "restore_records":
		var asked apps.AppRequest
		asked, err = t.store.RequestRecordRestore(ctx, a.ID, a.Build, t.asks())
		v = waitingRequest{asked, approvals.WaitText}
	case "delete":
		var asked apps.AppRequest
		asked, err = t.store.RequestDelete(ctx, a.ID, t.asks(), false)
		v = waitingRequest{asked, approvals.WaitText}
	case "export_app":
		err = t.store.ExportApplication(ctx, a.ID, t.fileRoot, a.SourcePath)
		v = map[string]any{"sourcePath": a.SourcePath}
	case "import_asset":
		v, err = t.store.ImportWorkspaceAsset(ctx, a.ID, t.fileRoot, a.SourcePath)
	case "export_asset":
		err = t.store.ExportAsset(ctx, a.ID, a.AssetID, t.fileRoot, a.SourcePath)
		v = map[string]any{"sourcePath": a.SourcePath}
	case "assets":
		v, err = t.store.Assets(ctx, a.ID, a.Offset)
	case "query":
		v, err = t.store.QueryRecords(ctx, a.ID, a.Query, a.Args...)
	case "write":
		v, err = t.store.SubmitRecordBatch(ctx, a.ID, t.asks(), a.Changes)
	case "update":
		var m apps.App
		m, err = t.store.Get(ctx, a.ID)
		if err == nil {
			if a.Title != "" {
				m.Title = a.Title
			}
			if a.Type != "" {
				m.Type = a.Type
			}
			if a.Pinned != nil {
				m.Pinned = *a.Pinned
			}
			v, err = t.store.Update(ctx, m)
			if err == nil && a.Topic != nil {
				v, err = t.store.SetTopic(ctx, a.ID, *a.Topic)
			}
		}
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(v)

	return string(b), err
}

type waitingRequest struct {
	apps.AppRequest
	Next string `json:"next"`
}

// asks is where the request of this tool call comes from, as the Host knows it.
func (t appTool) asks() approvals.Origin {
	if t.origin == nil {
		return approvals.Origin{}
	}
	return t.origin()
}

func (t appTool) projectFile(name string, limit int64, kind string) (string, error) {
	if name == "" {
		return "", apps.ErrInvalid
	}
	if filepath.IsAbs(name) {
		var e error
		name, e = filepath.Rel(t.fileRoot, name)
		if e != nil {
			return "", e
		}
	}
	root, err := os.OpenRoot(t.fileRoot)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", fmt.Errorf("app %s must be a regular workspace file under %d bytes", kind, limit)
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return "", apps.ErrInvalid
	}
	return string(b), err
}

func (t appTool) exportDataFile(name, source string) error {
	if name == "" {
		return apps.ErrInvalid
	}
	if filepath.IsAbs(name) {
		var err error
		name, err = filepath.Rel(t.fileRoot, name)
		if err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(t.fileRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, write := f.WriteString(source)
	return errors.Join(write, f.Sync(), f.Close())
}
