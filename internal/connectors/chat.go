package connectors

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"kami/thirdparty/accounts"
)

// ChatRequest comes only from the Host's saved, owner-scoped Connect card.
type ChatRequest struct {
	Service, Continuation string
	// Permissions are the parts that Kami needs, and Changes says that it wants to
	// change something there. The owner can tick other parts.
	Permissions []string
	Changes     bool
}

type ChatOptions struct {
	Resolve func(context.Context, string, string) (ChatRequest, error)
	Changed func()
	// Authorization uses the same HTTP interaction surface as Settings.
	Authorization func(context.Context, string, any) (json.RawMessage, error)
	// Resume durably accepts a continuation once per delivery ID. Retrying the
	// same ID must succeed without accepting another message. This is the same
	// durable inbox boundary used by Host approval outcomes.
	Resume func(ctx context.Context, session, delivery, text string) error
}

type ChatFlow struct {
	Service      string           `json:"service"`
	Status       string           `json:"status"`
	ConnectionID string           `json:"connectionId,omitempty"`
	Method       string           `json:"method,omitempty"`
	Account      string           `json:"account,omitempty"`
	Step         string           `json:"step,omitempty"`
	Redirect     string           `json:"redirect,omitempty"`
	Fields       []accounts.Field `json:"fields,omitempty"`
	Error        string           `json:"error,omitempty"`
	URL          string           `json:"url,omitempty"`
	// Permissions are the parts of the account, with those of this card chosen.
	Permissions []Permission `json:"permissions,omitempty"`
	Changes     bool         `json:"changes,omitempty"`
	Access      string       `json:"access,omitempty"`
}

type chatPending struct {
	ChatFlow
	session, call, delivery, continuation string
	parts                                 []string
	started                               time.Time
}

// addChatColumns brings a table from before the owner could choose up to date.
func (s *store) addChatColumns() error {
	for _, column := range []string{"parts TEXT NOT NULL DEFAULT ''", "changes INTEGER NOT NULL DEFAULT 0", "started INTEGER NOT NULL DEFAULT 0"} {
		name, _, _ := strings.Cut(column, " ")
		var found int
		if err := s.db.QueryRow("SELECT count(*) FROM pragma_table_info('connector_chat') WHERE name=?", name).Scan(&found); err != nil {
			return err
		}
		if found == 0 {
			if err := s.exec("ALTER TABLE connector_chat ADD COLUMN " + column); err != nil {
				return err
			}
		}
	}
	return nil
}

//go:embed chat_schema.sql
var chatSchema string

func (s *Service) chatRequest(ctx context.Context, session, call string) (ChatRequest, error) {
	if s.options.Chat == nil || s.options.Chat.Resolve == nil {
		return ChatRequest{}, ErrNotFound
	}
	request, err := s.options.Chat.Resolve(ctx, session, call)
	if err != nil {
		return ChatRequest{}, err
	}
	service, ok := accounts.Find(request.Service)
	if !ok || request.Continuation == "" {
		return ChatRequest{}, ErrNotFound
	}
	// A model wrote these. What it got wrong must not break the card.
	wanted := []string{}
	for _, part := range service.Parts() {
		if slices.Contains(request.Permissions, part.ID) {
			wanted = append(wanted, part.ID)
		}
	}
	if len(wanted) == 0 && len(service.Parts()) > 0 {
		wanted = append(wanted, service.Parts()[0].ID)
	}
	request.Permissions, request.Changes = wanted, request.Changes && len(wanted) > 0
	return request, nil
}

func (s *Service) pendingChat(session, call string) (chatPending, error) {
	var p chatPending
	p.session, p.call = session, call
	var parts string
	var started int64
	err := s.store.db.QueryRow(`SELECT delivery,service,continuation,connection,status,error,parts,changes,started FROM connector_chat WHERE session=? AND call=?`, session, call).
		Scan(&p.delivery, &p.Service, &p.continuation, &p.ConnectionID, &p.Status, &p.Error, &parts, &p.Changes, &started)
	if parts != "" {
		p.parts = strings.Split(parts, ",")
	}
	p.started = time.Unix(0, started)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil || p.ConnectionID == "" {
		return p, err
	}
	if _, err = s.store.connection(p.ConnectionID); errors.Is(err, ErrNotFound) {
		// The owner removed it in Settings. The card can connect again.
		p.ConnectionID, err = "", nil
		if p.Status != "completed" {
			p.Status, p.Error = "setup", ""
		}
	}
	return p, err
}

func (s *Service) chatView(p chatPending) (ChatFlow, error) {
	f := p.ChatFlow
	if f.Status == "setup" {
		if err := s.chatSetup(p, &f); err != nil {
			return f, err
		}
	}
	if f.ConnectionID != "" {
		c, err := s.store.connection(f.ConnectionID)
		if err != nil {
			return f, err
		}
		f.Account = c.Account
		f.Method = c.Method
	}
	return f, s.chatPermissions(&f, p.parts)
}

// chatPermissions shows the ticks of a card on top of what is allowed already.
func (s *Service) chatPermissions(f *ChatFlow, parts []string) error {
	service, _ := accounts.Find(f.Service)
	if len(service.Parts()) == 0 {
		return nil
	}
	c := Connection{Service: f.Service, Parts: parts}
	var g accounts.Grant
	id := f.ConnectionID
	if id == "" {
		found, err := s.chatConnection(f.Service)
		if err != nil {
			return err
		}
		id = found.ID
	}
	if id != "" {
		var err error
		if c, err = s.store.connection(id); err != nil {
			return err
		}
		if g, err = s.grant(id); err != nil {
			return err
		}
		c.Changes = nil
		f.Access = c.Access
	}
	f.Permissions = permissions(service, c, g)
	for i := range f.Permissions {
		p := &f.Permissions[i]
		// One that is allowed but switched off in Kami needs the owner's tick again.
		p.Allowed = p.Allowed && p.Chosen
		p.Chosen = id != "" && p.Allowed || slices.Contains(parts, p.ID)
		p.Missing = p.Chosen && !p.Allowed
	}
	return nil
}

// chatConnection finds the account of a service that a card should use.
func (s *Service) chatConnection(service string) (Connection, error) {
	list, err := s.List()
	if err != nil {
		return Connection{}, err
	}
	var best Connection
	for _, c := range list {
		if c.Service != service {
			continue
		}
		if best.ID == "" || c.Status == Connected {
			best = c
		}
		if c.Status == Connected {
			break
		}
	}
	return best, nil
}

// want adds the ticks of a card to the connection, so that the next sign-in asks
// for them. What the owner chose before stays.
func (s *Service) want(ctx context.Context, p chatPending) error {
	service, _ := accounts.Find(p.Service)
	if p.ConnectionID == "" || len(p.parts) == 0 {
		return nil
	}
	c, err := s.store.connection(p.ConnectionID)
	if err != nil || c.Method != App {
		return err
	}
	g, err := s.grant(c.ID)
	if err != nil {
		return err
	}
	next, changes := c.chosen(service), slices.Clone(c.Changes)
	for _, id := range p.parts {
		if !slices.Contains(next, id) {
			next = append(next, id)
		}
		if _, allowed := service.Allows(g, id); p.Changes && !allowed && !slices.Contains(changes, id) {
			changes = append(changes, id)
		}
	}
	if next, err = partIDs(service, next); err != nil {
		return err
	}
	if changes, err = partIDs(service, changes); err != nil {
		return err
	}
	in := Input{Parts: &next, changes: &changes}
	if p.Changes && c.Access == ReadOnly { // The owner's tap on this card allows asking.
		ask := Ask
		in.Access = &ask
	}
	if in.Access == nil && slices.Equal(next, c.chosen(service)) && slices.Equal(changes, c.Changes) {
		return nil
	}
	_, err = s.Update(ctx, c.ID, in)
	return err
}

// answered tells whether the owner has dealt with what a card asked for, and what
// of it the service does not allow. After a sign-in that is final: Kami goes on
// with what it got.
func (s *Service) answered(p chatPending, c Connection) (done bool, refused []string, err error) {
	service, _ := accounts.Find(p.Service)
	if len(p.parts) == 0 || c.Method != App {
		return true, nil, nil
	}
	g, err := s.grant(c.ID)
	if err != nil {
		return false, nil, err
	}
	for _, id := range p.parts {
		if _, changes := service.Allows(g, id); !readable(service, c, g, id) || p.Changes && !changes {
			refused = append(refused, id)
		}
	}
	return len(refused) == 0 || g.SignedAt.After(p.started), refused, nil
}

// ReadChat never creates a connection, stores a flow, or resumes work.
func (s *Service) ReadChat(ctx context.Context, session, call string) (ChatFlow, error) {
	request, err := s.chatRequest(ctx, session, call)
	if err != nil {
		return ChatFlow{}, err
	}
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	p, err := s.pendingChat(session, call)
	if errors.Is(err, ErrNotFound) {
		// The owner's Connect tap must persist the continuation before setup.
		f := ChatFlow{Service: request.Service, Status: "setup", Changes: request.Changes}
		return f, s.chatPermissions(&f, request.Permissions)
	}
	if err != nil {
		return ChatFlow{}, err
	}
	return s.chatView(p)
}

// StartChat saves the original request before observing authorization. A repeated
// tap has the same row and delivery ID, including after a lost HTTP response. The
// ticks can change until the work goes on; none means those that the card asked for.
func (s *Service) StartChat(ctx context.Context, session, call string, ticked ...string) (ChatFlow, error) {
	request, err := s.chatRequest(ctx, session, call)
	if err != nil {
		return ChatFlow{}, err
	}
	service, _ := accounts.Find(request.Service)
	parts := request.Permissions
	if len(ticked) > 0 {
		if parts, err = partIDs(service, ticked); err != nil {
			return ChatFlow{}, err
		}
	}
	s.chatMu.Lock()
	result, err := s.store.db.Exec(`INSERT INTO connector_chat(session,call,delivery,service,continuation,status,parts,changes,started) VALUES(?,?,?,?,?,'setup',?,?,?)
		ON CONFLICT(session,call) DO UPDATE SET parts=excluded.parts,changes=excluded.changes,started=excluded.started WHERE status NOT IN ('completed','resuming')`,
		session, call, uuid.NewString(), request.Service, request.Continuation, strings.Join(parts, ","), request.Changes, time.Now().UnixNano())
	if err == nil {
		if added, _ := result.RowsAffected(); added > 0 {
			s.chatChanged()
		}
	}
	if err == nil {
		var p chatPending
		p, err = s.pendingChat(session, call)
		if err == nil && p.Status != "completed" {
			if err = s.attachChat(&p); err == nil {
				err = s.want(ctx, p)
			}
		}
		if err == nil {
			err = s.advanceChat(&p)
		}
		if err == nil && p.ConnectionID == "" {
			if service.MCP != "" {
				// The service's existing browser flow needs no client credentials.
				// Add keeps the ordinary read-only and shell-sharing defaults.
				var c Connection
				c, err = s.Add(ctx, Input{Service: p.Service, Method: SignIn})
				if err == nil {
					p.ConnectionID, p.Status = c.ID, "connecting"
					err = s.saveChat(p)
				}
				if err == nil {
					err = s.advanceChat(&p)
				}
			}
		}
	}
	s.chatMu.Unlock()
	if err != nil {
		return ChatFlow{}, err
	}
	s.wakeChats()
	flow, err := s.ReadChat(ctx, session, call)
	if err != nil {
		return flow, err
	}
	return s.chatAuthorization(ctx, flow)
}

func (s *Service) saveChat(p chatPending) error {
	_, err := s.store.db.Exec(`UPDATE connector_chat SET connection=?,status=?,error=? WHERE session=? AND call=?`, p.ConnectionID, p.Status, p.Error, p.session, p.call)
	if err == nil {
		s.chatChanged()
	}
	return err
}

func (s *Service) chatChanged() {
	if s.options.Chat != nil && s.options.Chat.Changed != nil {
		s.options.Chat.Changed()
	}
	s.wakeChats()
}

// attachChat uses the connection that the service has already, if any.
func (s *Service) attachChat(p *chatPending) error {
	if p.ConnectionID != "" {
		return nil
	}
	c, err := s.chatConnection(p.Service)
	p.ConnectionID = c.ID
	return err
}

// advanceChat uses the ordinary connection authority, so reconnecting never
// resets access or shell sharing chosen by the owner in Settings.
func (s *Service) advanceChat(p *chatPending) error {
	if p.Status == "completed" {
		return nil
	}
	if err := s.attachChat(p); err != nil || p.ConnectionID == "" {
		return err
	}
	c, err := s.store.connection(p.ConnectionID)
	if err != nil {
		return err
	}
	c, err = s.view(c)
	if err != nil {
		return err
	}
	done, refused, err := s.answered(*p, c)
	if err != nil {
		return err
	}
	if c.Status != Connected || !done {
		status := "connecting"
		if c.Status == NeedsSignIn || c.Status == Connected {
			status = "signin"
		}
		if c.Status == Failed {
			status = "failed"
		}
		if p.Status == status && p.Error == c.Error {
			return nil
		}
		p.Status, p.Error = status, c.Error
		return s.saveChat(*p)
	}
	if p.Status != "resuming" {
		p.Status, p.Error = "resuming", ""
		if err := s.saveChat(*p); err != nil {
			return err
		}
	}
	if s.options.Chat == nil || s.options.Chat.Resume == nil {
		return errors.New("chat continuation delivery is unavailable")
	}
	note := ""
	if len(refused) > 0 {
		service, _ := accounts.Find(p.Service)
		what := "use"
		if p.Changes {
			what = "make changes in"
		}
		note = fmt.Sprintf(" The owner did not let you %s: %s. Do not ask for it again now; do what you can without it.", what, names(service, refused))
	}
	if err := s.options.Chat.Resume(s.ctx, p.session, p.delivery,
		fmt.Sprintf("The %s connection is ready. Continue the original request from Connect card %s. This sign-in does not approve any action.%s\n\n%s", p.Service, p.call, note, p.continuation)); err != nil {
		return err
	}
	p.Status, p.Error = "completed", ""
	return s.saveChat(*p)
}

func (s *Service) wakeChats() {
	select {
	case s.chatWake <- struct{}{}:
	default:
	}
}

// resumeChats runs on startup as well as connection changes. The durable inbox
// deduplicates the crash window between accepting the message and saving completed.
func (s *Service) resumeChats() {
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	rows, err := s.store.db.Query(`SELECT session,call FROM connector_chat WHERE status<>'completed'`)
	if err != nil {
		s.options.Log.Error("read pending connections", "error", err)
		return
	}
	var keys [][2]string
	for rows.Next() {
		var key [2]string
		if err = rows.Scan(&key[0], &key[1]); err != nil {
			break
		}
		keys = append(keys, key)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close() // The connector store has one database connection.
	if err != nil {
		s.options.Log.Error("read pending connections", "error", err)
		return
	}
	for _, key := range keys {
		p, err := s.pendingChat(key[0], key[1])
		if err == nil {
			err = s.advanceChat(&p)
		}
		if err != nil && s.ctx.Err() == nil {
			s.options.Log.Warn("resume connected chat", "error", err)
		}
	}
}

func (s *Service) watchChats() {
	defer s.wait.Done()
	for {
		s.resumeChats()
		// Sign-ins and retries depend on the real world, not on Kami's calendar.
		timer := time.NewTimer(30 * time.Second)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return
		case <-s.chatWake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
