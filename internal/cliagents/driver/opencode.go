package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
)

// OpenCode runs `opencode serve`, one server on this computer for a session. Its ACP mode
// refuses messages while a turn runs, and the server takes them. The recordings in
// testdata/opencode show what the real program says; opencode_record_test.go makes them.
//
// OpenCode keeps a message in an inbox until its next step, and the inbox outlives the
// server. A message that an earlier server left there is in History as queued. Asking for
// the History, or sending another message, makes OpenCode go on with it, and Applied tells
// when it is in the conversation. It must not be sent again.
type OpenCode struct{}

var _ Driver = OpenCode{}

func (OpenCode) Open(ctx context.Context, o Options) (Conn, error) {
	return openOpenCode(ctx, o, usualRest)
}

func openOpenCode(ctx context.Context, o Options, rest time.Duration) (Conn, error) {
	s, err := openRPC(ctx, "OpenCode", o, rest, func(p *rpcProcess) rpcDialect {
		return &openCode{rpcProcess: p, more: make(chan struct{}, 1), connected: make(chan struct{}),
			accepted: map[string]bool{}, failures: map[string]error{}, seen: map[string]bool{}, names: map[string]string{}}
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (OpenCode) Check(ctx context.Context, env Environment) error { return CheckOpenCode(ctx, env) }

func (OpenCode) Models(ctx context.Context, env Environment) ([]Model, error) {
	return ReadModels(ctx, "opencode", env)
}

// Quota is known only for an account of OpenCode itself. Others pay for what they use.
func (OpenCode) Quota(ctx context.Context, env Environment) (Quota, error) {
	var address string
	var data []byte
	err := converse(ctx, env, "", func(line []byte) (bool, error) {
		_, rest, found := strings.Cut(string(line), "http://")
		address = "http://" + strings.TrimSpace(rest)
		return found, nil
	}, func(ctx context.Context) (err error) {
		data, err = openCodeGet(ctx, env, address+"/api/experimental/usage/limits")
		return err
	}, openCodeServe...)
	if err != nil {
		return Quota{}, err
	}
	return openCodeQuota(data)
}

func openCodeQuota(data []byte) (Quota, error) {
	type meter struct {
		Percent  float64
		Limited  bool
		ResetsAt float64
	}
	var answer struct {
		Data *struct {
			Go      *struct{ Rolling, Weekly, Monthly meter }
			Budgets []struct {
				Limit, Spent, ResetsAt float64
				Coverage               string
			}
		}
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return Quota{}, fail(ProtocolError, "", fmt.Errorf("read the limits of OpenCode: %w", err))
	}
	quota := Quota{CheckedAt: time.Now()}
	add := func(name string, percent, resets float64, blocks bool) {
		quota.Windows = append(quota.Windows, Window{Name: name, UsedPercent: percent, ResetsAt: time.UnixMilli(int64(resets)).UTC()})
		quota.Blocked = quota.Blocked || blocks
	}
	if answer.Data != nil {
		if plan := answer.Data.Go; plan != nil {
			quota.Plan = "OpenCode Go"
			add("5h", plan.Rolling.Percent, plan.Rolling.ResetsAt, plan.Rolling.Limited)
			add("weekly", plan.Weekly.Percent, plan.Weekly.ResetsAt, plan.Weekly.Limited)
			add("monthly", plan.Monthly.Percent, plan.Monthly.ResetsAt, plan.Monthly.Limited)
		}
		for _, budget := range answer.Data.Budgets {
			if budget.Limit > 0 {
				add("budget", 100*budget.Spent/budget.Limit, budget.ResetsAt, budget.Coverage == "all" && budget.Spent >= budget.Limit)
			}
		}
	}
	quota.Known = len(quota.Windows) > 0
	return quota, nil
}

var openCodeServe = []string{"serve", "--hostname", "127.0.0.1", "--port", "0"}

// openCode is the dialect of one server. What it writes in lines is only its address; the
// rest are HTTP requests, made in order by one goroutine, and a stream of events, read by
// another. The session's mutex guards the fields, except those set before the goroutines
// start.
type openCode struct {
	*rpcProcess
	id       string
	unready  error // why command could not prepare the settings
	address  string
	password string
	life     context.Context // ends with the process

	requests  []openCodeRequest
	more      chan struct{} // holds something when there are requests
	connected chan struct{} // closed when the first stream of events has begun
	halting   int           // requests to stop that have not been answered

	accepted map[string]bool   // messages that OpenCode has in its inbox, or had
	failures map[string]error  // of messages that are taken back, because nothing can run
	asleep   []*rpcMessage     // left in the inbox by an earlier server, which nothing goes on with
	seen     map[string]bool   // steps that were told, because a stream that broke is made up for
	names    map[string]string // of tools whose calls are being written
	past     string            // the last entry of the conversation when it was resumed
	notice   string            // to give once the session is open
}

type openCodeRequest struct {
	method, path string
	body         any
	reply        func(error) // called with the mutex held; may be nil
}

// command writes the settings for this process only. They come after those of the account
// and of the project. MCP identity and timeouts apply to this server only.
func (o *openCode) command(env *Environment) []string {
	options := o.session.options
	settings := object{"permissions": []object{
		{"action": "*", "resource": "*", "effect": "allow"}, // Kami's own sandbox is around the whole process.
		{"action": "question", "resource": "*", "effect": "deny"},
	}}
	if options.Context != "" {
		folder := env.Tools
		if folder == "" {
			folder = env.Files
		}
		path := filepath.Join(folder, "opencode-instructions.md")
		o.unready = putFile(path, []byte(options.Context))
		settings["instructions"] = []string{path}
	}
	if tools := options.Tools; tools.Command != "" {
		variables := map[string]string{}
		for _, entry := range tools.Variables {
			name, value, _ := strings.Cut(entry, "=")
			variables[name] = value
		}
		// Without codemode the model sees the tools themselves, and not a tool to look for them.
		settings["mcp"] = object{"servers": object{"kami": object{"type": "local", "codemode": false,
			"command": append([]string{tools.Command}, tools.Arguments...), "environment": variables,
			"timeout": object{"execution": int(ToolTimeout / time.Millisecond)}}}}
	}
	data, err := json.Marshal(settings)
	o.unready = errors.Join(o.unready, err)
	const name = "OPENCODE_CONFIG_CONTENT="
	env.Variables = slices.DeleteFunc(slices.Clone(env.Variables), func(entry string) bool { return strings.HasPrefix(entry, name) })
	env.Variables = append(env.Variables, name+string(data))
	o.password = env.Variable("OPENCODE_SERVER_PASSWORD")
	return openCodeServe
}

func (o *openCode) open(ctx context.Context, resume string) (string, error) {
	if o.unready != nil {
		return "", fail(Unavailable, "", o.unready)
	}
	if err := o.listening(ctx); err != nil {
		return "", err
	}
	life, end := context.WithCancel(context.Background())
	o.life = life
	go func() { <-o.read; end() }()
	go o.work()
	go o.listen()
	go o.leaveQuietly()
	select {
	case <-o.connected:
	case <-o.read:
		return "", errors.New("OpenCode ended")
	case <-ctx.Done():
		return "", ctx.Err()
	}
	id, err := o.enterSession(ctx, resume)
	if err != nil {
		return "", openCodeRefusal(err)
	}
	if o.session.options.Tools.Command != "" {
		err = o.awaitTools(ctx)
	}
	return id, err
}

// listening waits for the line with the address, which pump finds.
func (o *openCode) listening(ctx context.Context) error {
	for {
		o.session.mu.Lock()
		found := o.address != ""
		o.session.mu.Unlock()
		if found {
			return nil
		}
		select {
		case <-o.changed:
		case <-o.read:
			return errors.New("OpenCode ended")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type openCodeModel struct {
	ProviderID string `json:"providerID"`
	ID         string `json:"id"`
	Variant    string `json:"variant,omitempty"`
}

// enterSession begins a conversation, or finds an earlier one and what waits in its inbox.
func (o *openCode) enterSession(ctx context.Context, resume string) (string, error) {
	options := o.session.options
	model, err := o.model(ctx)
	if err != nil {
		return "", err
	}
	if resume == "" {
		// With a title OpenCode does not call a model to find one.
		body := object{"title": "Kami", "location": object{"directory": options.Workspace}}
		if model != nil {
			body["model"] = model
		}
		var created struct{ Data struct{ ID string } }
		if err := o.do(ctx, http.MethodPost, "/api/session", body, &created); err != nil {
			return "", err
		}
		if created.Data.ID == "" {
			return "", fail(ProtocolError, "OpenCode did not name the conversation", nil)
		}
		o.session.mu.Lock()
		o.id = created.Data.ID
		o.session.mu.Unlock()
		return created.Data.ID, nil
	}
	o.session.mu.Lock()
	o.id = resume
	o.session.mu.Unlock()
	if err := o.do(ctx, http.MethodGet, o.path(""), nil, nil); err != nil {
		return "", err
	}
	if model != nil {
		if err := o.do(ctx, http.MethodPost, o.path("/model"), object{"model": model}, nil); err != nil {
			return "", err
		}
	}
	inbox, err := o.inbox(ctx)
	if err != nil {
		return "", err
	}
	last, err := o.page(ctx, "desc", 1, "")
	if err != nil {
		return "", err
	}
	o.session.mu.Lock()
	defer o.session.mu.Unlock()
	for _, message := range last.Data {
		o.past = message.ID
	}
	for _, item := range inbox {
		if item.Type == "user" {
			m := &rpcMessage{Message: Message{ID: kamiID(item.ID), Text: item.Payload.Text}, sent: true}
			o.accepted[m.ID] = true
			o.waiting, o.asleep = append(o.waiting, m), append(o.asleep, m)
		}
	}
	return resume, nil
}

// model returns the one that was asked for, or nil to leave the choice to OpenCode.
func (o *openCode) model(ctx context.Context) (*openCodeModel, error) {
	name, effort := o.session.options.Model, o.session.options.Effort
	if name == "" && effort == "" {
		return nil, nil
	}
	if name == "" {
		var usual struct{ Data *openCodeModel }
		if err := o.do(ctx, http.MethodGet, "/api/model/default?"+o.location(), nil, &usual); err != nil {
			return nil, err
		}
		if usual.Data == nil {
			return nil, fail(ModelUnavailable, "OpenCode has no model to use", nil)
		}
		usual.Data.Variant = effort
		return usual.Data, nil
	}
	provider, id, found := strings.Cut(name, "/") // The rest can have more of them.
	if !found {
		return nil, fail(ModelUnavailable, fmt.Sprintf("OpenCode names a model with its provider, as in provider/model, and not %q", name), nil)
	}
	return &openCodeModel{ProviderID: provider, ID: id, Variant: effort}, nil
}

// awaitTools waits until Kami's tools have started. OpenCode would begin without them.
func (o *openCode) awaitTools(ctx context.Context) error {
	wait, cancel := context.WithTimeout(ctx, rpcStart/2)
	defer cancel()
	for {
		var servers struct {
			Data []struct {
				Name   string
				Status struct{ Status, Error string }
			}
		}
		err := o.do(wait, http.MethodGet, "/api/mcp?"+o.location(), nil, &servers)
		if err != nil && wait.Err() == nil {
			return openCodeRefusal(err)
		}
		for _, server := range servers.Data {
			switch {
			case server.Name != "kami" || server.Status.Status == "pending":
			case server.Status.Status == "connected":
				return nil
			default:
				o.session.mu.Lock()
				o.notice = strings.TrimSpace("OpenCode could not start Kami's tools. " + server.Status.Error)
				o.session.mu.Unlock()
				return nil
			}
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-o.read:
			return errors.New("OpenCode ended")
		case <-wait.Done():
			if ctx.Err() == nil {
				o.session.mu.Lock()
				o.notice = "OpenCode has not started Kami's tools yet"
				o.session.mu.Unlock()
			}
			return ctx.Err()
		}
	}
}

func (o *openCode) location() string {
	return url.Values{"location[directory]": {o.session.options.Workspace}}.Encode()
}

func (o *openCode) path(rest string) string { return "/api/session/" + url.PathEscape(o.id) + rest }

// openCodeID and kamiID translate the id of a message. OpenCode wants its own beginning,
// and keeps the rest as it is.
func openCodeID(id string) string { return "msg_" + id }

func kamiID(id string) string {
	if ours := strings.TrimPrefix(id, "msg_"); uuid.Validate(ours) == nil {
		return ours
	}
	return id // OpenCode's own, such as the result of a command in the background.
}

// openCodeAnswer is an answer that says no.
type openCodeAnswer struct {
	status       int
	Tag          string `json:"_tag"`
	Kind         string
	Message, raw string
}

func (a *openCodeAnswer) Error() string {
	return fmt.Sprintf("%s (%d)", firstOf(a.Message, a.raw, "no reason"), a.status)
}

// openCodeRefusal sorts the answers that say no.
func openCodeRefusal(err error) error {
	var answer *openCodeAnswer
	if !errors.As(err, &answer) {
		return err
	}
	code := ExecutionFailed
	switch {
	case answer.Tag == "SessionNotFoundError":
		code = SessionMissing
	case answer.Kind == "Payload" || answer.Tag == "" && answer.status < 500:
		code = ProtocolError // The operation is not there any more, or wants something else.
	case answer.status >= 500:
		code = Unavailable
	}
	return fail(code, firstOf(answer.Message, answer.Error()), answer)
}

// openCodeClient does not go through a proxy, which the Host may have for everything else.
var openCodeClient = &http.Client{Transport: &http.Transport{DisableCompression: true, MaxIdleConnsPerHost: 4, IdleConnTimeout: time.Minute}}

func (o *openCode) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var content io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		content = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, o.address+path, content)
	if err != nil {
		return nil, err
	}
	request.SetBasicAuth("opencode", o.password)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := openCodeClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 300 {
		return response, nil
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	answer := &openCodeAnswer{status: response.StatusCode, raw: shortened(data)}
	_ = json.Unmarshal(data, answer)
	return nil, answer
}

// do makes a request and reads the answer. The caller does not hold the mutex.
func (o *openCode) do(ctx context.Context, method, path string, body, into any) error {
	response, err := o.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || into == nil {
		return err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fail(ProtocolError, "", fmt.Errorf("read the answer of OpenCode to %s: %w", path, err))
	}
	return nil
}

// later queues a request. The caller holds the mutex.
func (o *openCode) later(method, path string, body any, reply func(error)) {
	o.requests = append(o.requests, openCodeRequest{method, path, body, reply})
	select {
	case o.more <- struct{}{}:
	default:
	}
}

func (o *openCode) work() {
	for {
		o.session.mu.Lock()
		requests := o.requests
		o.requests = nil
		o.session.mu.Unlock()
		for _, request := range requests {
			err := o.insist(request)
			if o.life.Err() != nil {
				return // What became of its work is told with the end of the process.
			}
			o.session.mu.Lock()
			if request.reply != nil && !o.ended {
				request.reply(err)
			}
			o.after()
			o.session.mu.Unlock()
		}
		if len(requests) > 0 {
			continue
		}
		select {
		case <-o.more:
		case <-o.life.Done():
			return
		}
	}
}

// insist makes a request until there is an answer. That is safe, because each has the same
// effect once or twice: OpenCode knows a message by its id. A server that is there and does
// not answer for a minute is stopped.
func (o *openCode) insist(request openCodeRequest) error {
	ctx, cancel := context.WithTimeout(o.life, rpcStart)
	defer cancel()
	for {
		err := o.do(ctx, request.method, request.path, request.body, nil)
		if err == nil || errors.As(err, new(*openCodeAnswer)) {
			return err
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			if o.life.Err() == nil {
				_ = o.Stop(nil)
				<-o.life.Done()
			}
			return err
		}
	}
}

// after is what follows on every change. The caller holds the mutex.
func (o *openCode) after() {
	o.heard = time.Now()
	o.pump()
	o.settle()
	select {
	case o.changed <- struct{}{}:
	default:
	}
}

// leaveQuietly ends a server that has nothing to do when the session is closed. It does not
// mind that its input is closed, and would keep Close waiting.
func (o *openCode) leaveQuietly() {
	select {
	case <-o.session.life.Done():
	case <-o.life.Done():
		return
	}
	for {
		o.session.mu.Lock()
		done := o.turn == nil && len(o.waiting) == 0
		o.session.mu.Unlock()
		if done && !o.gone() {
			o.signal(syscall.SIGTERM)
			return
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-o.life.Done():
			return
		}
	}
}

// pump sends what waits. OpenCode takes messages at any time, but one that comes while a
// turn is being stopped could be left in the inbox.
func (o *openCode) pump() {
	if line := o.unreadable; line != "" {
		// Nothing that it writes in lines is meant to be read, except for its address.
		if _, rest, found := strings.Cut(line, "http://"); found && o.address == "" {
			o.address = "http://" + strings.TrimSpace(rest)
		}
		o.unreadable = ""
	}
	if o.notice != "" && o.session.process == o.rpcProcess {
		o.note(o.notice)
		o.notice = ""
	}
	if o.halting > 0 || o.turn != nil && o.turn.interrupted {
		return
	}
	for _, m := range o.waiting {
		if !m.sent {
			m.sent = true
			o.post(m)
		}
	}
}

// post gives a message to OpenCode. For one that it has already, this only makes it go on
// with its inbox.
func (o *openCode) post(m *rpcMessage) {
	body := object{"id": openCodeID(m.ID), "text": withFiles(m.Text, m.Files), "delivery": "steer"}
	if len(m.Images) > 0 {
		var images []object
		for _, path := range m.Images {
			images = append(images, object{"uri": (&url.URL{Scheme: "file", Path: path}).String(), "name": filepath.Base(path)})
		}
		body["files"] = images
	}
	o.later(http.MethodPost, o.path("/prompt"), body, func(err error) {
		if err == nil {
			o.accepted[m.ID] = true
			return
		}
		if o.find(m.ID) == nil {
			return
		}
		if m.interrupted {
			o.refuse(m, nil)
			return
		}
		o.reject(m, openCodeRefusal(err))
	})
}

// takeBack removes a message from the inbox. If it is in the conversation by then, nothing
// happens. An event says which of the two it was.
func (o *openCode) takeBack(m *rpcMessage) {
	o.later(http.MethodDelete, o.path("/inbox/"+openCodeID(m.ID)), nil, nil)
}

// interrupt first empties the inbox, because OpenCode would keep those messages and go on
// with them after the next one.
func (o *openCode) interrupt() {
	for _, m := range o.waiting {
		o.takeBack(m)
	}
	o.halting++
	o.later(http.MethodPost, o.path("/interrupt"), nil, func(error) { o.halting-- })
}

func (o *openCode) notified(string, json.RawMessage) {}

func (o *openCode) asked(string, json.RawMessage) (any, bool) { return nil, false }
