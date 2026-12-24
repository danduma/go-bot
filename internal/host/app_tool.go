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
	"sync"
	"syscall"

	"kami/harness/agent"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/apps"
)

// App tools run within the ordinary Agent tool pipeline. Page bridges never expose this tool.
type appTool struct {
	store    *apps.Store
	fileRoot string
	observed *sync.Map
}

func newAppToolProvider(store *apps.Store) assembly.NativePresetToolProvider {
	return func(_ context.Context, _ assembly.NativeRuntimeIdentity, _ *sessionformat.LiveSession, _ assembly.Resources) ([]agent.Tool, error) {
		return []agent.Tool{appTool{store: store, observed: &sync.Map{}}, showAppTool{store: store}}, nil
	}
}

type appArgs struct {
	DataPath   string          `json:"dataPath"`
	AssetID    string          `json:"assetId"`
	Offset     int             `json:"offset"`
	Operation  string          `json:"operation"`
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Type       string          `json:"type"`
	SourcePath string          `json:"sourcePath"`
	Value      json.RawMessage `json:"value"`
	Pinned     *bool           `json:"pinned"`
}

func (t appTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "app", Description: "Create, inspect, publish and maintain personal web applications. Build and check projects with ordinary development tools. Publish copies a complete built directory inside the independent App project (projectPath), containing index.html; it does not build code. Load app-builder for SDK and environment details. Business data is one JSON object: read_data reads it; write_data replaces it, with optional dataPath for workspace JSON files. Read current data before writing. Writes protect the last observed revision; if data changed, read again and merge your changes before retrying.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["operation"],"properties":{"operation":{"type":"string","enum":["list","create","inspect","publish","update","read_data","write_data","import_asset","export_asset","assets","export_app"]},"id":{"type":"string"},"title":{"type":"string"},"type":{"type":"string","enum":["dashboard","travel","shopping","reading","work","finance","health","game","other"]},"assetId":{"type":"string"},"offset":{"type":"integer","minimum":0},"sourcePath":{"type":"string"},"dataPath":{"type":"string"},"value":{"type":"object"},"pinned":{"type":"boolean"}}}`)}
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
	case "import_asset", "export_asset", "export_app", "assets", "inspect", "read_data", "write_data", "publish", "update":
		if uuid.Validate(a.ID) != nil {
			return apps.ErrInvalid
		}
		if (a.Operation == "publish" || a.Operation == "export_app" || a.Operation == "import_asset" || a.Operation == "export_asset") && a.SourcePath == "" {
			return apps.ErrInvalid
		}
		if a.Operation == "export_asset" && uuid.Validate(a.AssetID) != nil {
			return apps.ErrInvalid
		}
		if a.Operation == "write_data" && ((len(a.Value) == 0) == (a.DataPath == "")) {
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
		v, err = t.store.Create(ctx, a.Title, a.Type)
	case "inspect":
		var metadata apps.App
		metadata, err = t.store.Get(ctx, a.ID)
		if err == nil {
			var data apps.Data
			data, err = t.store.ReadData(ctx, a.ID)
			if err == nil && t.observed != nil {
				t.observed.Store(a.ID, data.Revision)
			}
			v = map[string]any{"app": metadata, "data": data, "applicationAvailable": metadata.Published}
		}
	case "publish":
		var metadata apps.App
		metadata, err = t.store.Get(ctx, a.ID)
		if err == nil {
			v, err = t.store.PublishFiles(ctx, a.ID, metadata.ProjectPath, a.SourcePath)
		}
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
	case "read_data":
		var data apps.Data
		data, err = t.store.ReadData(ctx, a.ID)
		if err == nil && a.DataPath != "" {
			err = t.exportDataFile(a.DataPath, string(data.Value))
			v = map[string]any{"dataPath": a.DataPath, "bytes": len(data.Value), "updatedAt": data.UpdatedAt}
		} else {
			v = data
		}
		if err == nil && t.observed != nil {
			t.observed.Store(a.ID, data.Revision)
		}
	case "write_data":
		value := a.Value
		if a.DataPath != "" {
			var raw string
			raw, err = t.projectFile(a.DataPath, apps.MaxData, "JSON data")
			value = json.RawMessage(raw)
		}
		if err == nil {
			var saved apps.Data
			var revision int64
			if t.observed != nil {
				if prior, ok := t.observed.Load(a.ID); ok {
					revision = prior.(int64)
				}
			}
			saved, err = t.store.WriteDataAtRevision(ctx, a.ID, apps.Data{Value: value, Revision: revision})
			if err == nil && t.observed != nil {
				t.observed.Store(a.ID, saved.Revision)
			}
			v = map[string]any{"saved": err == nil, "bytes": len(saved.Value), "updatedAt": saved.UpdatedAt}
		}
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
		}
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(v)

	return string(b), err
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
