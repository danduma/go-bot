// Package connectors links the owner's accounts at other services to Kami. It
// keeps the sign-ins, a searchable copy of what the accounts contain, and the
// tools that agents use to reach them.
package connectors

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kami/harness/clock"
	"kami/internal/approvals"
	"kami/internal/authorization"
	"kami/internal/credentials"
	mcpconfig "kami/mcp"
	"kami/thirdparty/accounts"

	"golang.org/x/net/idna"
)

const (
	// Token connections sign requests with what the user pasted.
	Token = "token"
	// App connections sign in through an application the user registered.
	App = "app"
	// SignIn connections use the service's own tool server.
	SignIn = "signin"

	// ReadOnly refuses changes, Ask puts each one to the user, and Write makes
	// them.
	ReadOnly = "read"
	Ask      = "ask"
	Write    = "write"

	Connected   = "connected"
	Connecting  = "connecting"
	NeedsSignIn = "signin"
	Failed      = "failed"

	custom = "custom"
	owner  = "connectors"
)

var (
	ErrNotFound = errors.New("connection_not_found")
	ErrInvalid  = errors.New("invalid_connection_request")
)

// Connection is one account at one service.
type Connection struct {
	// ID names the connection everywhere, including in channel permissions.
	ID      string `json:"id"`
	Service string `json:"service"`
	Method  string `json:"method"`
	Name    string `json:"name"`
	// Account is who signed in, as the service describes it.
	Account string `json:"account,omitempty"`
	// URL is the tool server of a SignIn connection.
	URL    string            `json:"url,omitempty"`
	Values map[string]string `json:"values,omitempty"`
	Access string            `json:"access,omitempty"`
	// Parts are what the owner lets Kami use of an account that has parts. Empty
	// means all, for connections from before the choice existed.
	Parts []string `json:"parts,omitempty"`
	// Changes are the parts for which the sign-in also asks to make changes.
	Changes []string `json:"changes,omitempty"`
	// Index lists the sources that are kept searchable.
	Index []string `json:"index"`
	// Shell gives command-line tools the token through the environment.
	Shell bool `json:"shell"`
	// Bearer says that the tool server gets a stored token.
	Bearer    bool      `json:"bearer,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`

	// The fields below describe the moment and are not stored.
	Status  string    `json:"status,omitempty"`
	Syncing bool      `json:"syncing,omitempty"`
	Tools   int       `json:"tools,omitempty"`
	Indexed []Indexed `json:"indexed,omitempty"`
	// Permissions compares Parts with what the service allows.
	Permissions []Permission `json:"permissions,omitempty"`
}

// MCP is the part of the tool-server client that connections need.
type MCP interface {
	Register(ctx context.Context, name, owner string, config mcpconfig.Server) error
	Release(ctx context.Context, name, owner string) error
	ListViews() []mcpconfig.ManagedServerView
	DisconnectAuthorization(ctx context.Context, name string) (mcpconfig.Status, error)
}

type Options struct {
	Path          string
	Credentials   *credentials.Store
	Authorization *authorization.Service
	MCP           MCP
	Transport     http.RoundTripper
	// TLS replaces the ordinary checks of mail servers in tests.
	TLS *tls.Config
	Log *slog.Logger
	// Approvals holds changes for the owner. Open registers what it needs there, so
	// call its Start afterwards.
	Approvals *approvals.Service
	// CallTool runs a tool of a registered server for an allowed change, without a
	// Guard. An error wraps approvals.ErrNotMade when the tool was not called.
	CallTool func(ctx context.Context, server, tool string, args json.RawMessage) (string, error)
	// Removing clears references to this connection before its identity is deleted.
	Removing func(context.Context, string) error
	// Changed runs when agents should look at their tools again.
	Changed func()
	// Notify is the Host bridge to trusted connector events. Inbox acceptance
	// later calls ReportTaken with the returned MessageID.
	Notify func(ChangeReport) (ReportReceipt, error)
	// Every is the interval for sources other than mail and calendar.
	Every time.Duration
	// Items bounds each source. The newest are kept.
	Items int
	Chat  *ChatOptions
}

type Service struct {
	options Options
	store   *store
	ctx     context.Context
	cancel  context.CancelFunc
	wait    sync.WaitGroup

	// reportMu serializes offers with acknowledgements and disabling proactive work.
	reportMu sync.Mutex
	// settings serializes changes made by the user.
	settings        sync.Mutex
	mu              sync.Mutex
	live            map[string]*live
	slots           chan struct{}
	chatMu          sync.Mutex
	chatWake        chan struct{}
	chatUnsubscribe func()
}

// live is what runs for one connection.
type live struct {
	ctx    context.Context
	cancel context.CancelFunc
	wait   sync.WaitGroup
	// sync asks follow for a sync. Each request holds the clock, so that it
	// runs at the time it was made. It is nil while nothing follows.
	sync    chan func()
	syncing bool
	release func()
	// problem is why the tool server could not be registered.
	problem string
}

func Open(ctx context.Context, options Options) (*Service, error) {
	if options.Every == 0 {
		options.Every = 30 * time.Minute
	}
	if options.Items == 0 {
		options.Items = 5000
	}
	if options.Log == nil {
		options.Log = slog.Default()
	}
	if options.Changed == nil {
		options.Changed = func() {}
	}
	store, err := openStore(options.Path)
	if err != nil {
		return nil, err
	}
	if _, err := store.db.Exec(chatSchema + `
CREATE TABLE IF NOT EXISTS removed_connections (id TEXT PRIMARY KEY);
`); err != nil {
		store.db.Close()
		return nil, err
	}
	if err := store.addChatColumns(); err != nil {
		store.db.Close()
		return nil, err
	}
	s := &Service{options: options, store: store, live: map[string]*live{}, slots: make(chan struct{}, 2), chatWake: make(chan struct{}, 1)}
	s.options.Changed = func() { options.Changed(); s.wakeChats() }
	s.ctx, s.cancel = context.WithCancel(ctx)
	if options.Chat != nil && options.Authorization != nil {
		s.chatUnsubscribe = options.Authorization.Subscribe(func(string, string) { s.wakeChats() })
	}
	if options.Approvals != nil {
		options.Approvals.Register(requestKind, s.sendHeld)
		options.Approvals.RegisterEdit(requestKind, editHeld)
		if caller, ok := options.MCP.(interface {
			CallRegisteredTool(context.Context, string, string, string, json.RawMessage) (string, error)
		}); ok {
			// An approval belongs to this service's registration, not to any
			// unrelated server that later takes the connection's name.
			s.options.CallTool = func(ctx context.Context, server, tool string, args json.RawMessage) (string, error) {
				return caller.CallRegisteredTool(ctx, server, owner, tool, args)
			}
		}
		options.Approvals.Register(toolKind, s.callHeld)
	}
	return s, nil
}

func (s *Service) Start() error {
	list, err := s.store.connections()
	if err != nil {
		return err
	}
	for _, c := range list {
		if err := s.start(c); err != nil {
			return err
		}
	}
	if s.options.Chat != nil {
		s.wait.Add(1)
		go s.watchChats()
	}
	return nil
}

func (s *Service) Close() error {
	s.cancel()
	if s.chatUnsubscribe != nil {
		s.chatUnsubscribe()
	}
	s.wait.Wait()
	s.mu.Lock()
	for _, l := range s.live {
		if l.release != nil {
			l.release()
		}
	}
	s.mu.Unlock()
	return s.store.db.Close()
}

func (s *Service) start(c Connection) error {
	l := &live{}
	l.ctx, l.cancel = context.WithCancel(s.ctx)
	if c.Method == App {
		var err error
		if l.release, err = s.register(c.ID); err != nil {
			l.cancel()
			return err
		}
	}
	run := func() { s.serve(c, l) }
	if c.Method != SignIn {
		l.sync = make(chan func(), 1)
		release := clock.Hold()
		run = func() { s.follow(c.ID, l, release) }
	}
	s.mu.Lock()
	s.live[c.ID] = l
	s.mu.Unlock()
	s.wait.Add(1)
	l.wait.Add(1)
	go func() { defer s.wait.Done(); defer l.wait.Done(); run() }()
	return nil
}

func (s *Service) stop(id string) {
	s.mu.Lock()
	l := s.live[id]
	delete(s.live, id)
	s.mu.Unlock()
	if l == nil {
		return
	}
	l.cancel()
	l.wait.Wait()
	if l.release != nil {
		l.release()
	}
}

// serve keeps a tool server registered. Registration fails while the network
// is down, and the client retries only servers it has reached once.
func (s *Service) serve(c Connection, l *live) {
	config := mcpconfig.Server{Transport: "streamable-http", URL: c.URL, ToolLoading: "on-demand"}
	if c.Bearer {
		config.Headers = map[string]string{"Authorization": "Bearer ${credential:" + reference(c.ID, "token") + "}"}
	}
	for pause := 5 * time.Second; ; pause = min(pause*2, 10*time.Minute) {
		var err error
		if !c.Bearer {
			// The client asks for a sign-in before it tries a server that has
			// OAuth settings, so a server without accounts must not get them.
			config.OAuth = &mcpconfig.OAuth{}
			if c.Service == custom {
				var open bool
				if open, err = s.open(l.ctx, c.URL); open {
					config.OAuth = nil
				}
			}
		}
		if err == nil {
			err = s.options.MCP.Register(l.ctx, c.ID, owner, config)
		}
		s.mu.Lock()
		l.problem = ""
		if err != nil {
			l.problem = s.options.Credentials.Redact(err.Error())
		}
		s.mu.Unlock()
		if err == nil {
			s.options.Changed()
			<-l.ctx.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.options.MCP.Release(ctx, c.ID, owner); err != nil && s.ctx.Err() == nil {
				s.options.Log.Warn("release a tool server", "connection", c.ID, "error", err)
			}
			return
		}
		select {
		case <-l.ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// open reports whether a tool server works without a sign-in.
func (s *Service) open(ctx context.Context, address string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"kami","version":"1"}}}`))
	if err != nil {
		return false, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	res, err := (&http.Client{Transport: s.options.Transport}).Do(r)
	if err != nil {
		return false, errors.New("the server could not be reached")
	}
	defer res.Body.Close()
	return res.StatusCode != http.StatusUnauthorized && res.StatusCode != http.StatusForbidden, nil
}

func reference(id, field string) string {
	return "KAMI_CONNECTOR_" + strings.ToUpper(strings.ReplaceAll(id, "-", "_")+"_"+field)
}

func record(id string) string { return "connector/" + id }

// client returns a client that acts as the connected account.
func (s *Service) client(c Connection) (*accounts.Client, error) {
	service, found := accounts.Find(c.Service)
	if !found || c.Method == SignIn {
		return nil, fmt.Errorf("%w: this connection offers its own tools", ErrInvalid)
	}
	values, err := s.values(c, service)
	if err != nil {
		return nil, err
	}
	return &accounts.Client{Service: service, Values: values, Transport: s.options.Transport, TLS: s.options.TLS, Token: func(ctx context.Context, refused string) (string, error) {
		return s.token(ctx, c.ID, refused)
	}}, nil
}

func (s *Service) values(c Connection, service accounts.Service) (map[string]string, error) {
	values := map[string]string{}
	for _, f := range service.Fields {
		values[f.ID] = c.Values[f.ID]
		if f.Secret {
			found, err := s.options.Credentials.Lookup(reference(c.ID, f.ID))
			if err != nil {
				return nil, err
			}
			if found != nil {
				values[f.ID] = found.Value
			}
		}
		if values[f.ID] == "" {
			values[f.ID] = f.Default
		}
	}
	return values, nil
}

func decodeGrant(r *credentials.Record) (accounts.Grant, error) {
	var g accounts.Grant
	if r == nil {
		return g, nil
	}
	if r.Kind != "grant" {
		return g, errors.New("the saved sign-in cannot be read")
	}
	return g, json.Unmarshal(r.Payload, &g)
}

func encodeGrant(g accounts.Grant) *credentials.Record {
	raw, _ := json.Marshal(g)
	return &credentials.Record{Kind: "grant", Payload: raw}
}

func (s *Service) grant(id string) (accounts.Grant, error) {
	r, err := s.options.Credentials.ReadRecord(record(id))
	if err != nil {
		return accounts.Grant{}, err
	}
	return decodeGrant(r)
}

func usable(g accounts.Grant, refused string) bool {
	return g.Access != "" && g.Access != refused && (g.Expires.IsZero() || time.Until(g.Expires) > time.Minute)
}

func (s *Service) token(ctx context.Context, id, refused string) (string, error) {
	g, err := s.grant(id)
	if err != nil {
		return "", err
	}
	if usable(g, refused) {
		return g.Access, nil
	}
	c, err := s.store.connection(id)
	if err != nil {
		return "", err
	}
	service, _ := accounts.Find(c.Service)
	if g.Refresh == "" {
		return "", &accounts.Rejected{Service: service.Name}
	}
	values, err := s.values(c, service)
	if err != nil {
		return "", err
	}
	// The service may retire the old refresh token when it answers, so a
	// started renewal is finished and saved even if the caller gives up.
	renewing, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	var rejected *accounts.Rejected
	saved, err := s.options.Credentials.ModifyRecord(renewing, record(id), func(r *credentials.Record) (*credentials.Record, error) {
		now, err := decodeGrant(r)
		if err != nil {
			return nil, err
		}
		if usable(now, refused) { // Another request renewed it first.
			return nil, nil
		}
		if now.Refresh == "" {
			return nil, &accounts.Rejected{Service: service.Name}
		}
		next, err := service.Renew(renewing, s.options.Transport, values, now)
		if errors.As(err, &rejected) {
			return encodeGrant(accounts.Grant{Label: now.Label, Write: now.Write}), nil
		}
		if err != nil {
			return nil, err
		}
		return encodeGrant(next), nil
	})
	if rejected != nil {
		return "", rejected
	}
	if err != nil {
		return "", err
	}
	if g, err = decodeGrant(saved); err != nil || g.Access == "" {
		return "", errors.Join(err, &accounts.Rejected{Service: service.Name})
	}
	return g.Access, nil
}

func randomValue() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// register offers the sign-in of a connection to the clients, which open the
// browser and bring back the address it ends on.
func (s *Service) register(id string) (func(), error) {
	c, err := s.store.connection(id)
	if err != nil {
		return nil, err
	}
	return s.options.Authorization.Register(authorization.Flow{
		Key: record(id), Label: c.Name, Methods: []authorization.Method{{ID: "browser", Label: "Sign in"}},
		Run: func(session *authorization.Session) error { return s.signIn(session, id) },
		Inspect: func(context.Context) (authorization.AccountState, error) {
			g, err := s.grant(id)
			return authorization.AccountState{Configured: g.Refresh != "" || usable(g, ""), AccountLabel: g.Label}, err
		},
		Disconnect: func(ctx context.Context) error {
			if err := s.options.Credentials.DeleteRecord(ctx, record(id)); err != nil {
				return err
			}
			_, err := s.store.update(id, func(c *Connection) error { c.Error = ""; return nil })
			s.options.Changed()
			return err
		},
	})
}

func (s *Service) signIn(session *authorization.Session, id string) error {
	ctx, cancel := context.WithTimeout(session.Context, 15*time.Minute)
	defer cancel()
	c, err := s.store.connection(id)
	if err != nil {
		return err
	}
	service, _ := accounts.Find(c.Service)
	values, err := s.values(c, service)
	if err != nil {
		return err
	}
	state, verifier := randomValue(), randomValue()
	digest := sha256.Sum256([]byte(verifier))
	write, parts := c.Access != ReadOnly, len(service.Parts()) > 0
	scopes := service.Scopes(write, c.chosen(service), c.Changes)
	redirect := service.RedirectURI()
	address := service.SignIn(values, redirect, state, base64.RawURLEncoding.EncodeToString(digest[:]), scopes)
	answer, err := session.Prompt(ctx, authorization.Prompt{Kind: "text", Message: "Sign in with your browser, then enter the complete address it ends on.", Placeholder: redirect + "?code=…&state=…", Loopback: &authorization.Loopback{AuthorizationURL: address, RedirectURI: redirect, State: state}})
	if err != nil {
		return err
	}
	code, err := callback(answer, state, redirect)
	if err != nil {
		return err
	}
	grant, err := service.Exchange(ctx, s.options.Transport, values, code, verifier, redirect)
	if err != nil {
		return err
	}
	if grant.Refresh == "" && !grant.Expires.IsZero() {
		return errors.New("the service gave no lasting access. Check the application's settings and sign in again")
	}
	grant.Write, grant.SignedAt = write && !parts, time.Now().UTC()
	if parts {
		if len(grant.Scopes) == 0 { // It gave exactly what was asked for.
			grant.Scopes = scopes
		}
		// The owner can refuse single permissions on the service's page. The rest works.
		if !slices.ContainsFunc(c.chosen(service), func(id string) bool { return readable(service, c, grant, id) }) {
			return errors.New("nothing that you chose was allowed there. Sign in again and leave it ticked")
		}
	}
	client := &accounts.Client{Service: service, Values: values, Transport: s.options.Transport, Token: func(context.Context, string) (string, error) { return grant.Access, nil }}
	if grant.Label, err = service.Whoami(ctx, client); err != nil {
		return err
	}
	// Another account's items must not stay searchable under this name.
	if c.Account != "" && c.Account != grant.Label {
		if err := s.store.forget(id, nil); err != nil {
			return err
		}
	}
	if err := session.Commit(encodeGrant(grant)); err != nil {
		return err
	}
	_, err = s.store.update(id, func(c *Connection) error { c.Account, c.Error = grant.Label, ""; return nil })
	if err == nil && c.Account != "" && c.Account != grant.Label {
		err = s.withdraw(id, "The connection was signed in to another account.")
	}
	s.options.Changed()
	s.poke(id)
	return err
}

func callback(raw, state, redirect string) (string, error) {
	invalid := errors.New("this is not the address the sign-in ended on. Start again")
	u, err := url.Parse(strings.TrimSpace(raw))
	want, _ := url.Parse(redirect)
	if err != nil || u.Scheme != want.Scheme || u.Host != want.Host || u.Path != want.Path {
		return "", invalid
	}
	q := u.Query()
	if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
		return "", invalid
	}
	if q.Get("error") != "" {
		detail := q.Get("error_description")
		if detail == "" {
			detail = q.Get("error")
		}
		return "", errors.New("the service refused the sign-in: " + clip(detail, 300))
	}
	if len(q["code"]) != 1 || q.Get("code") == "" {
		return "", invalid
	}
	return q.Get("code"), nil
}

// Input changes a connection. Only the given fields apply.
type Input struct {
	Service string            `json:"service"`
	Method  string            `json:"method"`
	Name    *string           `json:"name"`
	URL     string            `json:"url"`
	Values  map[string]string `json:"values"`
	Access  *string           `json:"access"`
	Index   *[]string         `json:"index"`
	Shell   *bool             `json:"shell"`
	Parts   *[]string         `json:"parts"`
	// changes asks the service to let Kami make changes in these parts. Without it,
	// a choice of Access asks for all of them.
	changes *[]string
}

func invalid(text string) error { return fmt.Errorf("%w: %s", ErrInvalid, text) }

var siteName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

// enter splits what the user typed into stored values and secrets.
func enter(service accounts.Service, c *Connection, in map[string]string) (map[string]string, error) {
	secrets := map[string]string{}
	if c.Values == nil {
		c.Values = map[string]string{}
	}
	for id, value := range in {
		i := slices.IndexFunc(service.Fields, func(f accounts.Field) bool { return f.ID == id })
		if i < 0 {
			return nil, invalid("unknown field " + id)
		}
		value = strings.TrimSpace(value)
		if len(value) > 8192 || strings.ContainsAny(value, "\r\n\x00") {
			return nil, invalid(service.Fields[i].Label + " is not valid")
		}
		if id == "site" && value != "" {
			value = strings.ToLower(strings.Trim(strings.TrimPrefix(strings.TrimPrefix(value, "https://"), "http://"), "/"))
			value, _, _ = strings.Cut(value, "/")
			if !siteName.MatchString(value) {
				return nil, invalid("enter the site as a name such as example.com")
			}
		}
		if id == "host" && value != "" && net.ParseIP(value) == nil {
			ascii, err := idna.Lookup.ToASCII(value)
			if err != nil {
				return nil, invalid("enter the mail server as a name such as " + service.Fields[i].Placeholder)
			}
			value = ascii
		}
		if id == "port" && value != "" {
			if n, err := strconv.ParseUint(value, 10, 16); err != nil || n == 0 {
				return nil, invalid("enter the port as a number such as " + service.Fields[i].Default)
			}
		}
		if service.Fields[i].Secret {
			if value != "" { // An empty secret keeps the saved one.
				secrets[id] = value
			}
		} else {
			c.Values[id] = value
		}
	}
	return secrets, nil
}

func (s *Service) unusedID(base string) (string, error) {
	list, err := s.store.connections()
	if err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		id := base
		if n > 1 {
			id += "-" + strconv.Itoa(n)
		}
		if slices.ContainsFunc(list, func(c Connection) bool { return c.ID == id }) {
			continue
		}
		// Old clients can save grants containing a removed ID long after deletion.
		// Never give that identity to a different account, including after restart.
		var removed bool
		if err := s.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM removed_connections WHERE id=?)", id).Scan(&removed); err != nil {
			return "", err
		}
		if !removed {
			return id, nil
		}
	}
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func (s *Service) Add(ctx context.Context, in Input) (Connection, error) {
	s.settings.Lock()
	defer s.settings.Unlock()
	c := Connection{Service: in.Service, Method: in.Method, CreatedAt: clock.Now().UTC(), Access: ReadOnly, Index: []string{}}
	service, found := accounts.Find(in.Service)
	name := ""
	if in.Name != nil {
		name = clip(clean(*in.Name), 60)
	}
	base := in.Service
	switch {
	case in.Service == custom:
		if name == "" {
			return c, invalid("name the connection")
		}
		c.Method, c.URL = SignIn, strings.TrimSpace(in.URL)
		u, err := url.Parse(c.URL)
		if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
			return c, invalid("enter the full address of the MCP server")
		}
		if base = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-"); base == "" || base[0] < 'a' {
			base = "server"
		}
		base = strings.Trim(base[:min(len(base), 24)], "-")
	case !found:
		return c, invalid("unknown service")
	case c.Method == SignIn && service.MCP != "":
		c.URL = service.MCP
	case service.OAuth != nil:
		c.Method = App
	default:
		c.Method = Token
	}
	if name == "" {
		name = service.Name
	}
	c.Name = name
	var err error
	if c.ID, err = s.unusedID(base); err != nil {
		return c, err
	}
	if err := apply(service, &c, in); err != nil {
		return c, err
	}
	secrets := map[string]string{}
	if c.Method == SignIn {
		if token := strings.TrimSpace(in.Values["token"]); in.Service == custom && token != "" {
			if strings.ContainsAny(token, "\r\n\x00") || len(token) > 8192 {
				return c, invalid("the token is not valid")
			}
			secrets["token"], c.Bearer = token, true
		}
	} else {
		if in.Index == nil {
			chosen := c.chosen(service)
			for _, source := range service.Sources {
				if len(chosen) == 0 || slices.Contains(chosen, source.ID) {
					c.Index = append(c.Index, source.ID)
				}
			}
		}
		if secrets, err = enter(service, &c, in.Values); err != nil {
			return c, err
		}
		for _, f := range service.Fields {
			if !f.Optional && f.Default == "" && c.Values[f.ID] == "" && secrets[f.ID] == "" {
				return c, invalid("enter the " + f.Label)
			}
		}
	}
	if c.Method == Token {
		if c.Account, err = s.verify(ctx, service, c, secrets); err != nil {
			return c, err
		}
	}
	for field, value := range secrets {
		if err := s.options.Credentials.Set(ctx, reference(c.ID, field), value); err != nil {
			return c, err
		}
	}
	if err := s.store.add(c); err != nil {
		return c, err
	}
	if err := s.start(c); err != nil {
		return c, err
	}
	s.options.Changed()
	return s.view(c)
}

// verify asks the service whose credentials these are.
func (s *Service) verify(ctx context.Context, service accounts.Service, c Connection, secrets map[string]string) (string, error) {
	values, err := s.values(c, service)
	if err != nil {
		return "", err
	}
	for field, value := range secrets {
		values[field] = value
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	account, err := service.Whoami(ctx, &accounts.Client{Service: service, Values: values, Transport: s.options.Transport, TLS: s.options.TLS})
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	return account, nil
}

func apply(service accounts.Service, c *Connection, in Input) error {
	if in.Name != nil && clean(*in.Name) != "" {
		c.Name = clip(clean(*in.Name), 60)
	}
	if in.Access != nil {
		if !slices.Contains([]string{ReadOnly, Ask, Write}, *in.Access) {
			return invalid("unknown access")
		}
		if service.ReadOnly && *in.Access != ReadOnly {
			return invalid(service.Name + " can only be read")
		}
		c.Access = *in.Access
	}
	if in.Parts != nil {
		if c.Method != App || len(service.Parts()) == 0 {
			return invalid(service.Name + " is allowed only as a whole")
		}
		if err := c.choose(service, *in.Parts); err != nil {
			return err
		}
	}
	switch {
	case in.changes != nil:
		c.Changes = *in.changes
	case in.Access != nil && c.Access == ReadOnly:
		c.Changes = nil
	case in.Access != nil:
		c.Changes = c.chosen(service)
	}
	if in.Index != nil {
		c.Index = []string{}
		for _, id := range *in.Index {
			if !slices.ContainsFunc(service.Sources, func(s accounts.Source) bool { return s.ID == id }) {
				return invalid("unknown source " + id)
			}
			if chosen := c.chosen(service); len(chosen) > 0 && !slices.Contains(chosen, id) {
				return invalid("allow " + service.PartName(id) + " first")
			}
			if !slices.Contains(c.Index, id) {
				c.Index = append(c.Index, id)
			}
		}
	}
	if in.Shell != nil {
		if *in.Shell && c.Method != Token {
			return invalid("only a token can be shared with command-line tools")
		}
		if *in.Shell && service.ReadOnly {
			return invalid("a mail password is not shared with command-line tools")
		}
		c.Shell = *in.Shell
	}
	return nil
}

func (s *Service) Update(ctx context.Context, id string, in Input) (Connection, error) {
	s.settings.Lock()
	defer s.settings.Unlock()
	old, err := s.store.connection(id)
	if err != nil {
		return old, err
	}
	service, _ := accounts.Find(old.Service)
	next := old
	next.Values = map[string]string{}
	for key, value := range old.Values {
		next.Values[key] = value
	}
	if err := apply(service, &next, in); err != nil {
		return old, err
	}
	secrets := map[string]string{}
	if len(in.Values) > 0 {
		if old.Method == SignIn {
			return old, invalid("remove this connection and add it again to change its sign-in")
		}
		if secrets, err = enter(service, &next, in.Values); err != nil {
			return old, err
		}
		if old.Method == Token {
			if next.Account, err = s.verify(ctx, service, next, secrets); err != nil {
				return old, err
			}
		}
		next.Error = ""
	}
	changedAccount := old.Method == Token && old.Account != next.Account
	for field, value := range secrets {
		if err := s.options.Credentials.Set(ctx, reference(id, field), value); err != nil {
			return old, err
		}
	}
	// A sign-in that is open asks for the old permissions.
	if old.Method == App && (!slices.Equal(old.chosen(service), next.chosen(service)) || !slices.Equal(old.Changes, next.Changes)) {
		if _, err := s.options.Authorization.CancelAndWait(ctx, record(id)); err != nil {
			return old, err
		}
	}
	// The sync that is running uses the old settings.
	s.stop(id)
	c, err := s.store.update(id, func(c *Connection) error { *c = next; return nil })
	if err == nil {
		keep := next.Index
		if changedAccount {
			keep = nil
		}
		err = s.store.forget(id, keep)
	}
	if err == nil && changedAccount {
		err = s.withdraw(id, "The connection was signed in to another account.")
	}
	if err == nil && in.Access != nil && next.Access == ReadOnly {
		err = s.withdraw(id, "The connection was set to only read.")
	}
	if e := s.start(c); e != nil {
		err = errors.Join(err, e)
	}
	if err != nil {
		return old, err
	}
	s.options.Changed()
	return s.view(c)
}

func (s *Service) Remove(ctx context.Context, id string) error {
	s.settings.Lock()
	defer s.settings.Unlock()
	c, err := s.store.connection(id)
	if err != nil {
		return err
	}
	if s.options.Removing != nil {
		if err := s.options.Removing(context.WithoutCancel(ctx), id); err != nil {
			return err
		}
	}
	if c.Method == App {
		if _, err := s.options.Authorization.CancelAndWait(ctx, record(id)); err != nil {
			return err
		}
	}
	if c.Method == SignIn && !c.Bearer {
		if _, err := s.options.MCP.DisconnectAuthorization(ctx, id); err != nil {
			s.options.Log.Warn("sign out of a tool server", "connection", id, "error", err)
		}
	}
	s.stop(id)
	service, _ := accounts.Find(c.Service)
	refs := []string{}
	for _, f := range service.Fields {
		if f.Secret {
			refs = append(refs, f.ID)
		}
	}
	if c.Bearer {
		refs = append(refs, "token")
	}
	for _, field := range refs {
		if err := s.options.Credentials.Unset(ctx, reference(id, field)); err != nil {
			return err
		}
	}
	if err := s.options.Credentials.DeleteRecord(ctx, record(id)); err != nil {
		return err
	}
	if err := s.withdraw(id, "The connection was removed."); err != nil {
		return err
	}
	if _, err := s.store.db.ExecContext(context.WithoutCancel(ctx), "INSERT OR IGNORE INTO removed_connections(id) VALUES(?)", id); err != nil {
		return err
	}
	if err := s.store.remove(id); err != nil {
		return err
	}
	s.options.Changed()
	return nil
}

func (s *Service) poke(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.live[id]
	if l == nil {
		return
	}
	release := clock.Hold()
	select {
	case l.sync <- release:
	default: // One is waiting already, or nothing follows.
		release()
	}
}

// Sync looks for changes now.
func (s *Service) Sync(id string) error {
	if _, err := s.store.connection(id); err != nil {
		return err
	}
	s.poke(id)
	return nil
}

// view adds the current state to a stored connection.
func (s *Service) view(c Connection) (Connection, error) {
	s.mu.Lock()
	l := s.live[c.ID]
	problem := ""
	if l != nil {
		c.Syncing, problem = l.syncing, l.problem
	}
	s.mu.Unlock()
	c.Status = Connected
	switch c.Method {
	case App:
		g, err := s.grant(c.ID)
		if err != nil {
			return c, err
		}
		service, _ := accounts.Find(c.Service)
		signedIn := g.Refresh != "" || usable(g, "")
		if !signedIn {
			c.Status, g = NeedsSignIn, accounts.Grant{}
		}
		c.Permissions = permissions(service, c, g)
		if !signedIn {
			break
		}
		if len(c.Permissions) > 0 {
			// One missing part does not stop the others.
			if !slices.ContainsFunc(c.Permissions, func(p Permission) bool { return p.Chosen && p.Allowed }) {
				c.Status, c.Error = NeedsSignIn, "Sign in again to allow what you chose."
			}
		} else if c.Access != ReadOnly && !g.Write {
			c.Status, c.Error = NeedsSignIn, "Sign in again to let Kami make changes."
		}
	case SignIn:
		c.Status, c.Error = Connecting, problem
		if s.options.MCP == nil {
			break
		}
		for _, v := range s.options.MCP.ListViews() {
			if v.Name != c.ID {
				continue
			}
			c.Tools, c.Error = v.Status.ToolCount, s.options.Credentials.Redact(v.Status.LastError)
			switch v.Status.State {
			case "connected":
				c.Status, c.Error = Connected, ""
			case "waiting-authorization":
				c.Status, c.Error = NeedsSignIn, ""
			case "failed":
				c.Status = Failed
			}
		}
	}
	if c.Status == Connected && c.Error != "" {
		c.Status = Failed
	}
	var err error
	c.Indexed, err = s.store.indexed(c.ID)
	return c, err
}

func (s *Service) List() ([]Connection, error) {
	list, err := s.store.connections()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i], err = s.view(list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// Environment lists the tokens the owner shares with command-line tools.
func (s *Service) Environment() []string {
	list, err := s.store.connections()
	if err != nil {
		s.options.Log.Error("read connections", "error", err)
		return nil
	}
	out, taken := []string{}, map[string]bool{}
	for _, c := range list {
		if !c.Shell || c.Method != Token {
			continue
		}
		service, _ := accounts.Find(c.Service)
		values, err := s.values(c, service)
		if err != nil {
			continue
		}
		for _, f := range service.Fields {
			for _, name := range f.Env {
				// The first account of a service wins.
				if values[f.ID] != "" && !taken[name] {
					taken[name] = true
					out = append(out, name+"="+values[f.ID])
				}
			}
		}
	}
	return out
}
