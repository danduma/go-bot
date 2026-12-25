// Package enginebridge defines the in-process contract between backend features
// and execution engines. Engines own their context, tools and persistence.
package enginebridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const Version = 1

type Error struct {
	Code      string    `json:"code"`
	Message   string    `json:"message"`
	Retryable bool      `json:"retryable,omitempty"`
	Action    string    `json:"action,omitempty"`
	ResetsAt  time.Time `json:"resetsAt,omitzero"`
	// Rejected certifies that Submit did not admit an input. An ordinary
	// operation error never proves that an accepted execution has failed.
	Rejected bool `json:"rejected,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }
func NewError(code, message string) error {
	return &Error{Code: code, Message: message, Rejected: code == "invalid_input" || code == "input_too_large" || code == "unsupported"}
}

// Failure copies adapter-owned, display-safe diagnostics. Unknown errors use
// the caller's safe fallback; raw provider responses, paths and secrets stay out
// of the product protocol. Retryable is advice, never an automatic retry policy.
func Failure(err error, code, message string) *Error {
	var known *Error
	if errors.As(err, &known) && known != nil {
		copy := *known
		return &copy
	}
	return &Error{Code: code, Message: message}
}
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return "internal_error"
}

type Features struct {
	Resume           bool `json:"resume"`
	Inspect          bool `json:"inspect"`
	Live             bool `json:"live"`
	Interactions     bool `json:"interactions"`
	Context          bool `json:"context"`
	Resources        bool `json:"resources"`
	BoundaryDelivery bool `json:"boundaryDelivery,omitempty"`
}

// ConfiguredEngine installs complete context
// before a resumed engine can consume persisted inputs.
type ConfiguredEngine interface {
	ResumeConfigured(context.Context, SessionRef, SessionContext) (Session, error)
}
type ConfiguredGateway interface {
	ResumeConfigured(context.Context, SessionRef, SessionContext) (Session, error)
}

// Delivery is distinct from Run: a boundary input may join an existing turn.
type DeliveryRef struct {
	Session SessionRef `json:"session"`
	Handle  string     `json:"handle"`
}
type DeliveryState struct {
	Admission string  `json:"admission"`
	Context   string  `json:"context"`
	Run       *RunRef `json:"run,omitempty"`
	Execution string  `json:"execution,omitempty"`
}
type BoundarySession interface {
	Deliver(context.Context, Input) (DeliveryRef, error)
	InspectDelivery(context.Context, DeliveryRef) (DeliveryState, error)
	CancelDelivery(context.Context, DeliveryRef) error
}
type EngineDescriptor struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Version  int      `json:"version"`
	Features Features `json:"features"`
}
type SessionRef struct {
	Version   int    `json:"version"`
	EngineRef string `json:"engineRef"`
	Handle    string `json:"handle"`
}

// SessionContext is the complete application-owned standing context. Engines
// receive it as one opaque text, without merging application-specific parts.
type SessionContext struct {
	Text string `json:"text"`
}

// AgentChoice names explicit worker choices. Empty fields leave the choice to
// the common CLI resolver used by tasks, helpers and workflows.
type AgentChoice struct {
	CLI     string `json:"cli,omitempty"`
	Account string `json:"account,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
}

type SessionOptions struct {
	// Parent is the chat that is told about the questions and outcomes of the
	// session. Empty means that the caller reads them itself, as a workflow does.
	Parent string `json:"parent,omitempty"`
	// Task file bounds are enforced by the CLI process environment.
	Channel   string      `json:"channel,omitempty"`
	AlsoWrite []string    `json:"alsoWrite,omitempty"`
	ReadOnly  bool        `json:"readOnly,omitempty"`
	OneOff    bool        `json:"oneOff,omitempty"`
	Agent     AgentChoice `json:"agent"`
	// Workspace is the application-selected working directory. Empty uses the
	// engine's default. Sessions may share files while retaining separate logs.
	Workspace   string            `json:"workspace,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Scope       string            `json:"scope"`
	Context     SessionContext    `json:"context"`
}
type ResourceRef struct {
	Handle    string `json:"handle"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256,omitempty"`
}
type ContentBlock struct {
	Type     string       `json:"type"`
	Text     string       `json:"text,omitempty"`
	Resource *ResourceRef `json:"resource,omitempty"`
}
type Author struct {
	ID    string `json:"id,omitempty"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Source and Role identify a person who wrote through another chat service.
	Source string `json:"source,omitempty"`
	Role   string `json:"role,omitempty"`
}
type Observation struct {
	At        string   `json:"at,omitempty"`
	SourceRef string   `json:"sourceRef"`
	Author    Author   `json:"author"`
	Mentions  []Author `json:"mentions,omitempty"`
	// Empty content references a message already present in the engine history.
	Content []ContentBlock `json:"content"`
}
type Input struct {
	Observations []Observation `json:"observations"`
}
type RunRef struct {
	Session SessionRef `json:"session"`
	Handle  string     `json:"handle"`
}
type RunState struct {
	Admission       string `json:"admission"`
	Context         string `json:"context"`
	Execution       string `json:"execution"`
	ResultAvailable bool   `json:"resultAvailable"`
	// Failure can describe a nonterminal blocked run or a terminal failure.
	Failure *Error `json:"failure,omitempty"`
}

func (s RunState) Terminal() bool {
	return s.Execution == "completed" || s.Execution == "failed" || s.Execution == "cancelled"
}

type FinalOutput struct {
	ID      string         `json:"id"`
	Content []ContentBlock `json:"content"`
}
type LiveEvent struct {
	Type  string `json:"type"`
	Text  string `json:"text,omitempty"`
	Label string `json:"label,omitempty"`
}
type Subscription struct {
	Events <-chan LiveEvent
	Cancel func()
}
type InteractionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}
type InteractionQuestion struct {
	ID       string              `json:"id"`
	Header   string              `json:"header,omitempty"`
	Text     string              `json:"text"`
	Options  []InteractionOption `json:"options,omitempty"`
	Multiple bool                `json:"multiple,omitempty"`
}
type Interaction struct {
	ID        string                `json:"id"`
	Kind      string                `json:"kind"`
	Title     string                `json:"title"`
	Questions []InteractionQuestion `json:"questions,omitempty"`
	Detail    string                `json:"detail,omitempty"`
}
type InteractionAnswer struct {
	ID       string              `json:"id"`
	Answers  map[string][]string `json:"answers,omitempty"`
	Decision string              `json:"decision,omitempty"`
}
type ResourceUpload struct {
	Name, MediaType string
	Reader          io.Reader
}
type ResourceReader struct {
	Meta   ResourceRef
	Reader io.ReadCloser
}

type Session interface {
	Ref() SessionRef
	UpdateContext(context.Context, SessionContext) error
	Submit(context.Context, Input) (RunRef, error)
	Inspect(context.Context, RunRef) (RunState, error)
	Result(context.Context, RunRef) (FinalOutput, error)
	Subscribe(context.Context, RunRef) (Subscription, error)
	Cancel(context.Context, RunRef) error
	PendingInteractions(context.Context, RunRef) ([]Interaction, error)
	Answer(context.Context, RunRef, InteractionAnswer) error
}
type Engine interface {
	Describe() EngineDescriptor
	Create(context.Context, SessionOptions) (Session, error)
	Resume(context.Context, SessionRef) (Session, error)
}
type Gateway interface {
	Engines() []EngineDescriptor
	Create(context.Context, string, SessionOptions) (Session, error)
	Resume(context.Context, SessionRef) (Session, error)
}

// Registry routes Go calls; it neither persists nor retries executions.
type Registry struct {
	mu      sync.RWMutex
	engines map[string]Engine
	order   []string
}

func NewRegistry(engines ...Engine) (*Registry, error) {
	r := &Registry{engines: make(map[string]Engine)}
	for _, e := range engines {
		if err := r.Register(e); err != nil {
			return nil, err
		}
	}
	return r, nil
}
func (r *Registry) Register(e Engine) error {
	if e == nil {
		return errors.New("nil engine")
	}
	d := e.Describe()
	if d.ID == "" || d.Kind == "" || d.Version != Version {
		return errors.New("invalid engine descriptor")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.engines[d.ID]; ok {
		return fmt.Errorf("duplicate engine %q", d.ID)
	}
	r.engines[d.ID] = e
	r.order = append(r.order, d.ID)
	return nil
}
func (r *Registry) Engines() []EngineDescriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]EngineDescriptor, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.engines[id].Describe())
	}
	return out
}
func (r *Registry) engine(id string) (Engine, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e := r.engines[id]
	if e == nil {
		return nil, NewError("engine_unavailable", "execution engine is not registered")
	}
	return e, nil
}
func (r *Registry) Create(ctx context.Context, id string, options SessionOptions) (Session, error) {
	e, err := r.engine(id)
	if err != nil {
		return nil, err
	}
	return e.Create(ctx, options)
}
func (r *Registry) Resume(ctx context.Context, ref SessionRef) (Session, error) {
	if ref.Version != Version || ref.Handle == "" {
		return nil, NewError("invalid_input", "invalid execution session reference")
	}
	e, err := r.engine(ref.EngineRef)
	if err != nil {
		return nil, err
	}
	return e.Resume(ctx, ref)
}

func (r *Registry) ResumeConfigured(ctx context.Context, ref SessionRef, value SessionContext) (Session, error) {
	if ref.Version != Version || ref.Handle == "" {
		return nil, NewError("invalid_input", "invalid execution session reference")
	}
	e, err := r.engine(ref.EngineRef)
	if err != nil {
		return nil, err
	}
	configured, ok := e.(ConfiguredEngine)
	if !ok {
		return nil, NewError("unsupported", "engine cannot install session configuration before activation")
	}
	return configured.ResumeConfigured(ctx, ref, value)
}

// ScopeDeleter releases and removes every execution session owned by an exact
// application scope. Scope is opaque; adapters never parse it.
// It does not delete the shared workspace or application records.
type ScopeDeleter interface {
	DeleteScope(context.Context, string) error
}

func (r *Registry) DeleteScope(ctx context.Context, scope string) error {
	if scope == "" || scope == "personal" {
		return NewError("invalid_input", "an application-owned scope is required")
	}
	r.mu.RLock()
	all := make([]Engine, 0, len(r.order))
	for _, id := range r.order {
		all = append(all, r.engines[id])
	}
	r.mu.RUnlock()
	for _, e := range all {
		d, ok := e.(ScopeDeleter)
		if !ok {
			return NewError("unsupported", "execution engine cannot delete owned sessions")
		}
		if err := d.DeleteScope(ctx, scope); err != nil {
			return err
		}
	}
	return nil
}
