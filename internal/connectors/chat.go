package connectors

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"kami/thirdparty/accounts"
)

// ChatRequest comes only from the Host's saved, owner-scoped Connect card.
type ChatRequest struct {
	Service, Continuation string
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
}

type chatPending struct {
	ChatFlow
	session, call, delivery, continuation string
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
	if _, ok := accounts.Find(request.Service); !ok || request.Continuation == "" {
		return ChatRequest{}, ErrNotFound
	}
	return request, nil
}

func (s *Service) pendingChat(session, call string) (chatPending, error) {
	var p chatPending
	p.session, p.call = session, call
	err := s.store.db.QueryRow(`SELECT delivery,service,continuation,connection,status,error FROM connector_chat WHERE session=? AND call=?`, session, call).
		Scan(&p.delivery, &p.Service, &p.continuation, &p.ConnectionID, &p.Status, &p.Error)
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
	return f, nil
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
		return ChatFlow{Service: request.Service, Status: "setup"}, nil
	}
	if err != nil {
		return ChatFlow{}, err
	}
	return s.chatView(p)
}

// StartChat saves the original request before observing authorization. A repeated
// tap has the same row and delivery ID, including after a lost HTTP response.
func (s *Service) StartChat(ctx context.Context, session, call string) (ChatFlow, error) {
	request, err := s.chatRequest(ctx, session, call)
	if err != nil {
		return ChatFlow{}, err
	}
	s.chatMu.Lock()
	result, err := s.store.db.Exec(`INSERT INTO connector_chat(session,call,delivery,service,continuation,status) VALUES(?,?,?,?,?,'setup') ON CONFLICT(session,call) DO NOTHING`,
		session, call, uuid.NewString(), request.Service, request.Continuation)
	if err == nil {
		if added, _ := result.RowsAffected(); added > 0 {
			s.chatChanged()
		}
	}
	if err == nil {
		var p chatPending
		p, err = s.pendingChat(session, call)
		if err == nil {
			err = s.advanceChat(&p)
		}
		if err == nil && p.ConnectionID == "" {
			service, _ := accounts.Find(p.Service)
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

// advanceChat uses the ordinary connection authority, so reconnecting never
// resets access or shell sharing chosen by the owner in Settings.
func (s *Service) advanceChat(p *chatPending) error {
	if p.Status == "completed" {
		return nil
	}
	if p.ConnectionID == "" {
		list, err := s.List()
		if err != nil {
			return err
		}
		for _, c := range list {
			if c.Service != p.Service {
				continue
			}
			if p.ConnectionID == "" || c.Status == Connected {
				p.ConnectionID = c.ID
			}
			if c.Status == Connected {
				break
			}
		}
		if p.ConnectionID == "" {
			return nil
		}
	}
	c, err := s.store.connection(p.ConnectionID)
	if err != nil {
		return err
	}
	c, err = s.view(c)
	if err != nil {
		return err
	}
	if c.Status != Connected {
		status := "connecting"
		if c.Status == NeedsSignIn {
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
	if err := s.options.Chat.Resume(s.ctx, p.session, p.delivery,
		fmt.Sprintf("The %s connection is ready. Continue the original request from Connect card %s. This sign-in does not approve any action.\n\n%s", p.Service, p.call, p.continuation)); err != nil {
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
