// Package nativehost adapts existing NativeHost Go methods without an HTTP hop
// or changes to its execution loop and context management.
package nativehost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/harness/attachments"
	"go-bot/harness/schedule"
	"go-bot/internal/hostruntime"
	"go-bot/internal/inputattachments"
	"go-bot/internal/sessionmeta"
)

type Engine struct {
	JournalRoot           string
	DeleteSessionSettings func(context.Context, []string) error
	ID                    string
	Host                  *hostruntime.NativeHost
	Metadata              *sessionmeta.Store
	Files                 attachments.FileStore
	Images                attachments.Store
	// PrepareSession validates engine configuration and binds an initial model
	// when absent. It must preserve an existing selection, including invalid ones.
	// Static engines may omit it. Team never knows how Host selects models.
	PrepareSession func(string) error
}
type handle struct {
	ID    string `json:"id"`
	Scope string `json:"scope"`
}

// NativeSessionID is for Host-owned read-only native presentation surfaces.
// Upper services keep the reference opaque.
func NativeSessionID(ref enginebridge.SessionRef) (string, error) {
	var h handle
	if ref.Version != enginebridge.Version || unpack(ref.Handle, &h) != nil || uuid.Validate(h.ID) != nil {
		return "", enginebridge.NewError("invalid_input", "invalid native session reference")
	}
	return h.ID, nil
}

func (e *Engine) Describe() enginebridge.EngineDescriptor {
	return enginebridge.EngineDescriptor{ID: e.ID, Kind: "native", Name: "Host", Version: enginebridge.Version, Features: enginebridge.Features{Resume: true, Inspect: true, Live: true, Interactions: true, Context: true, Resources: true, BoundaryDelivery: true}}
}
func pack(v any) string {
	data, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(data)
}
func unpack(value string, out any) error {
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
func (e *Engine) Create(ctx context.Context, options enginebridge.SessionOptions) (enginebridge.Session, error) {
	if e.Host == nil || e.Metadata == nil || options.Scope == "" || options.Scope == "personal" {
		return nil, enginebridge.NewError("invalid_input", "execution owner scope is required")
	}
	if options.Workspace != "" && !filepath.IsAbs(options.Workspace) {
		return nil, enginebridge.NewError("invalid_input", "workspace must be absolute")
	}
	if options.Workspace != "" && e.Host.BuildInWorkspace == nil {
		return nil, enginebridge.NewError("unsupported", "engine does not support a specified workspace")
	}
	id := uuid.NewString()
	if err := e.prepare(id); err != nil {
		return nil, err
	}
	// Publish ownership before activation so no personal listing can race it.
	if err := e.Metadata.Write(sessionmeta.Record{SessionID: id, OwnerScope: options.Scope, Context: options.Context, Environment: options.Environment}); err != nil {
		return nil, nativeError(err, "storage_error")
	}
	var runtime *hostruntime.NativeRuntime
	var err error
	if options.Workspace != "" {
		runtime, err = e.Host.ActivateInWorkspace(ctx, id, schedule.TargetCreate{CWD: options.Workspace})
	} else {
		runtime, err = e.Host.Activate(ctx, id, false)
	}
	if err != nil {
		return nil, nativeError(err, "engine_unavailable")
	}
	return &session{engine: e, runtime: runtime, ref: enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: e.ID, Handle: pack(handle{id, options.Scope})}}, nil
}
func (e *Engine) Resume(ctx context.Context, ref enginebridge.SessionRef) (enginebridge.Session, error) {
	return e.resume(ctx, ref, nil)
}
func (e *Engine) ResumeConfigured(ctx context.Context, ref enginebridge.SessionRef, value enginebridge.SessionContext) (enginebridge.Session, error) {
	return e.resume(ctx, ref, &value)
}
func (e *Engine) resume(ctx context.Context, ref enginebridge.SessionRef, value *enginebridge.SessionContext) (enginebridge.Session, error) {
	var h handle
	if ref.Version != enginebridge.Version || ref.EngineRef != e.ID || unpack(ref.Handle, &h) != nil || uuid.Validate(h.ID) != nil || h.Scope == "" {
		return nil, enginebridge.NewError("invalid_input", "invalid Host session reference")
	}
	meta, err := e.Metadata.Read(h.ID)
	if err != nil {
		return nil, nativeError(err, "session_unavailable")
	}
	if meta.OwnerScope != h.Scope || meta.OwnerScope == "personal" {
		return nil, enginebridge.NewError("session_unavailable", "execution session ownership does not match")
	}
	if value != nil && meta.Context != *value {
		meta.Context = *value
		if err := e.Metadata.Write(meta); err != nil {
			return nil, nativeError(err, "storage_error")
		}
	}

	runtime, ok := e.Host.Session(h.ID)
	if !ok {
		runtime, err = e.Host.Activate(ctx, h.ID, true)
		if errors.Is(err, hostruntime.ErrHostSessionActive) {
			runtime, err = e.Host.AwaitSession(ctx, h.ID)
		}
		if err != nil {
			return nil, enginebridge.NewError("session_unavailable", "original Host session could not be resumed")
		}
	}
	return &session{engine: e, runtime: runtime, ref: ref}, nil
}

type session struct {
	engine  *Engine
	runtime *hostruntime.NativeRuntime
	ref     enginebridge.SessionRef

	mu       sync.Mutex
	progress inputProgress // The input Inspect reads, usually the same one again.
}

func (s *session) Ref() enginebridge.SessionRef { return s.ref }
func (s *session) nativeID() string             { var h handle; _ = unpack(s.ref.Handle, &h); return h.ID }
func (s *session) check(ref enginebridge.RunRef) error {
	if ref.Session != s.ref || uuid.Validate(ref.Handle) != nil {
		return enginebridge.NewError("invalid_input", "foreign execution reference")
	}
	return nil
}
func (s *session) UpdateContext(ctx context.Context, in enginebridge.SessionContext) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := s.engine.Metadata.Read(s.nativeID())
	if err != nil {
		return nativeError(err, "storage_error")
	}
	if r.Context == in {
		return nil
	}
	r.Context = in
	if err := s.engine.Metadata.Write(r); err != nil {
		return nativeError(err, "storage_error")
	}
	return nil
}
func (s *session) Submit(ctx context.Context, input enginebridge.Input) (enginebridge.RunRef, error) {
	message, err := s.encodeInput(ctx, input)
	if err != nil {
		return enginebridge.RunRef{}, err
	}
	accepted, err := s.runtime.SubmitMessage(ctx, message)
	if err != nil {
		return enginebridge.RunRef{}, nativeError(err, "engine_unavailable")
	}
	return enginebridge.RunRef{Session: s.ref, Handle: accepted}, nil
}

func (s *session) encodeInput(ctx context.Context, input enginebridge.Input) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		failure := nativeError(err, "engine_unavailable")
		failure.Rejected = true
		return nil, failure
	}
	if err := s.engine.prepare(s.nativeID()); err != nil {
		return nil, err
	}
	var text strings.Builder
	text.WriteString("New external conversation messages:\n")
	attachments := []any{}
	for _, o := range input.Observations {
		label := o.SourceRef
		if o.At != "" {
			label += " at " + o.At
		}
		author, _ := json.Marshal(o.Author)
		fmt.Fprintf(&text, "\n[%s] Author: %s\n", label, author)
		if len(o.Mentions) > 0 {
			mentions, _ := json.Marshal(o.Mentions)
			fmt.Fprintf(&text, "Mentions: %s\n", mentions)
		}
		if len(o.Content) == 0 {
			text.WriteString("[Message content already present in this session.]\n")
		}
		for _, b := range o.Content {
			switch b.Type {
			case "text":
				text.WriteString(b.Text)
				text.WriteByte('\n')
			case "image", "file":
				if b.Resource == nil {
					return nil, enginebridge.NewError("invalid_input", "resource reference is missing")
				}
				block, decodeErr := (inputattachments.Store{Files: s.engine.Files, Images: s.engine.Images}).NativeBlock(*b.Resource)
				if decodeErr != nil {
					return nil, decodeErr
				}
				attachments = append(attachments, block)
				fmt.Fprintf(&text, "[Attached: %s]\n", b.Resource.Name)
			default:
				return nil, enginebridge.NewError("unsupported", "unsupported observation content")
			}
		}
	}
	if text.Len() > 2<<20 {
		return nil, enginebridge.NewError("input_too_large", "new observations exceed 2 MiB")
	}
	blocks := append([]any{map[string]any{"type": "text", "text": text.String()}}, attachments...)
	// A new random ID for every call is intentional: Submit is not idempotent.
	id := uuid.NewString()
	message, err := json.Marshal(map[string]any{"id": id, "role": "user", "source": map[string]any{"kind": "user"}, "content": blocks})
	if err != nil {
		return nil, err
	}
	return message, nil
}
