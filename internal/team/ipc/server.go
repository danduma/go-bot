// Package ipc exposes Team's Go service to agent shell subprocesses over local
// IPC. It never opens an engine or writes Team files itself.
package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/protocol"
	"go-bot/internal/team/service"
)

type Server struct {
	Service     *service.Service
	path        string
	listener    net.Listener
	mu          sync.RWMutex
	connections map[net.Conn]bool
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

func NewServer(ctx context.Context, path string) (*Server, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("IPC path must be absolute")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("IPC path is not a socket")
		}
		probe, e := net.DialTimeout("unix", path, 100*time.Millisecond)
		if e == nil {
			probe.Close()
			return nil, errors.New("Team IPC is already running")
		}
		if err = os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		ln.Close()
		return nil, err
	}
	run, cancel := context.WithCancel(ctx)
	s := &Server{path: path, listener: ln, connections: map[net.Conn]bool{}, ctx: run, cancel: cancel}
	return s, nil
}
func (s *Server) Start() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := s.listener.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			if s.ctx.Err() != nil {
				s.mu.Unlock()
				conn.Close()
				return
			}
			s.connections[conn] = true
			s.mu.Unlock()
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer conn.Close()
				defer func() { s.mu.Lock(); delete(s.connections, conn); s.mu.Unlock() }()
				s.serve(conn)
			}()
		}
	}()
}
func (s *Server) Close() error {
	s.cancel()
	err := s.listener.Close()
	s.mu.Lock()
	for conn := range s.connections {
		_ = conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return err
}
func (s *Server) serve(conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(40 * time.Second))
	d := json.NewDecoder(io.LimitReader(conn, 2<<20))
	d.DisallowUnknownFields()
	var req protocol.Request
	if err := d.Decode(&req); err != nil {
		_ = json.NewEncoder(conn).Encode(protocol.Response{Error: enginebridge.Failure(enginebridge.NewError("invalid_input", "invalid CLI request"), "invalid_input", "")})
		return
	}
	result, err := s.Handle(s.ctx, req)
	response := protocol.Response{Result: result}
	if err != nil {
		response.Result = nil
		response.Error = enginebridge.Failure(err, "operation_failed", "Team command failed.")
	}
	_ = json.NewEncoder(conn).Encode(response)
}
func (s *Server) Handle(ctx context.Context, req protocol.Request) (any, error) {
	if req.Version != 1 || s.Service == nil {
		return nil, enginebridge.NewError("unsupported", "Team CLI protocol is unavailable")
	}
	caller, err := s.Service.ResolveCaller(req.BotID)
	if err != nil {
		return nil, err
	}

	timeout := time.Duration(req.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 30*time.Second {
		return nil, enginebridge.NewError("invalid_input", "wait timeout must not exceed 30000 ms")
	}
	switch req.Command {
	case "members":
		return s.Service.Members(caller)
	case "send":
		return s.Service.Send(caller, req.To, req.Text)
	case "reply":
		return s.Service.Reply(caller, req.ID, req.Text)
	case "post":
		return s.Service.Publish(caller, req.Text, req.ReplyTo)
	case "inbox":
		return s.Service.Inbox(caller, req.After, req.ID, req.Limit)
	case "ask":
		id := req.ID
		if id == "" {
			q, err := s.Service.Ask(caller, req.To, req.Text, req.Options)
			if err != nil {
				return nil, err
			}
			id = q.ID
			if !req.Wait {
				return q, nil
			}
		}
		if !req.Wait {
			return s.Service.Question(caller, id)
		}
		wait, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		q, reason, err := s.Service.WaitQuestion(wait, caller, id)
		return map[string]any{"question": q, "waitOutcome": reason}, err
	case "check":
		events, stop := s.Service.Subscribe(caller.TeamID)
		defer stop()
		wait, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		for {
			mail, err := s.Service.Check(caller, req.Peek)
			if err != nil || len(mail) > 0 || !req.Wait {
				return mail, err
			}
			select {
			case <-wait.Done():
				return []domain.Mail{}, nil
			case _, ok := <-events:
				if !ok {
					return nil, enginebridge.NewError("engine_unavailable", "message subscription ended")
				}
			}
		}
	default:
		return nil, enginebridge.NewError("invalid_input", fmt.Sprintf("unknown Team command %q", req.Command))
	}
}
