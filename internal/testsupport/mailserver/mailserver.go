// Package mailserver runs synthetic IMAP and POP3 servers on this computer, with
// TLS as on real ones, and records what clients send.
package mailserver

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

const (
	User     = "me@example.com"
	Password = "app pass-word"
)

type server struct {
	Host, Port string
	// Trust makes a client accept the server's certificate.
	Trust *tls.Config

	mu    sync.Mutex
	lines bytes.Buffer
	conns []net.Conn
}

func (s *server) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lines.Write(p)
}

// Sent is everything that went over the connections, in both directions for IMAP.
func (s *server) Sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lines.String()
}

// Values are what the owner enters to connect.
func (s *server) Values() map[string]string {
	return map[string]string{"host": s.Host, "port": s.Port, "username": User, "password": Password}
}

func listen(t testing.TB) (*server, net.Listener) {
	t.Helper()
	// The certificate of httptest is made for 127.0.0.1 and example.com.
	web := httptest.NewTLSServer(nil)
	defer web.Close()
	trust := &tls.Config{RootCAs: x509.NewCertPool()}
	trust.RootCAs.AddCert(web.Certificate())
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: web.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	s := &server{Trust: trust}
	s.Host, s.Port, _ = net.SplitHostPort(ln.Addr().String())
	return s, ln
}

// IMAP holds the mailboxes of User.
type IMAP struct {
	*server
	*imapmemserver.User
}

type markedSession struct {
	imapserver.Session
	marks map[string]imap.MailboxAttr
}

func (s markedSession) List(w *imapserver.ListWriter, _ string, _ []string, _ *imap.ListOptions) error {
	for name, mark := range s.marks {
		if err := w.WriteList(&imap.ListData{Mailbox: name, Delim: '/', Attrs: []imap.MailboxAttr{mark}}); err != nil {
			return err
		}
	}
	return nil
}

// StartIMAP starts a server with an empty INBOX. marks replaces its list of folders,
// to give them special uses.
func StartIMAP(t testing.TB, marks map[string]imap.MailboxAttr) *IMAP {
	s, ln := listen(t)
	out := &IMAP{server: s, User: imapmemserver.NewUser(User, Password)}
	memory := imapmemserver.New()
	memory.AddUser(out.User)
	if err := out.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	serve := imapserver.New(&imapserver.Options{InsecureAuth: true, DebugWriter: s, Logger: log.New(io.Discard, "", 0),
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			session := memory.NewSession()
			if marks != nil {
				session = markedSession{session, marks}
			}
			return session, nil, nil
		}})
	go func() { _ = serve.Serve(ln) }()
	t.Cleanup(func() { _ = serve.Close() })
	return out
}

// Deliver adds an unread message to a folder.
func (s *IMAP) Deliver(t testing.TB, folder, raw string, at time.Time) {
	t.Helper()
	body := strings.ReplaceAll(raw, "\n", "\r\n")
	if _, err := s.Append(folder, literal{strings.NewReader(body)}, &imap.AppendOptions{Time: at}); err != nil {
		t.Fatal(err)
	}
}

type literal struct{ *strings.Reader }

func (l literal) Size() int64 { return l.Reader.Size() }

// POP3 holds one mailbox. Change it only through Set.
type POP3 struct {
	*server
	ids, mails []string
	// refuse answers PASS, and hang closes the connection when this message is read.
	refuse, hang string
}

func StartPOP3(t testing.TB) *POP3 {
	s, ln := listen(t)
	out := &POP3{server: s}
	var wait sync.WaitGroup
	wait.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
			wait.Go(func() { defer conn.Close(); out.serve(conn) })
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		s.mu.Lock()
		for _, conn := range s.conns {
			_ = conn.Close()
		}
		s.mu.Unlock()
		wait.Wait()
	})
	return out
}

// Set replaces the mailbox: identifiers and messages in turn.
func (s *POP3) Set(pairs ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids, s.mails = nil, nil
	for i := 0; i < len(pairs); i += 2 {
		s.ids, s.mails = append(s.ids, pairs[i]), append(s.mails, pairs[i+1])
	}
}

// Refuse makes the server turn down sign-ins with this text.
func (s *POP3) Refuse(text string) { s.mu.Lock(); s.refuse = text; s.mu.Unlock() }

// Hang makes the server break the connection when it is asked for this message.
func (s *POP3) Hang(id string) { s.mu.Lock(); s.hang = id; s.mu.Unlock() }

func (s *POP3) serve(conn net.Conn) {
	s.mu.Lock()
	ids, mails := s.ids, s.mails
	s.mu.Unlock()
	fmt.Fprint(conn, "+OK ready\r\n")
	for lines := bufio.NewScanner(conn); lines.Scan(); {
		fmt.Fprintln(s, lines.Text())
		s.mu.Lock()
		refuse, hang := s.refuse, s.hang
		s.mu.Unlock()
		name, argument, _ := strings.Cut(lines.Text(), " ")
		switch name {
		case "USER":
			fmt.Fprint(conn, "+OK\r\n")
		case "PASS":
			if refuse == "" && argument != Password {
				refuse = "wrong password " + argument
			}
			if refuse != "" {
				fmt.Fprintf(conn, "-ERR %s\r\n", refuse)
				continue
			}
			fmt.Fprint(conn, "+OK\r\n")
		case "UIDL":
			fmt.Fprint(conn, "+OK\r\n")
			for i, id := range ids {
				fmt.Fprintf(conn, "%d %s\r\n", i+1, id)
			}
			fmt.Fprint(conn, ".\r\n")
		case "RETR":
			n, _ := strconv.Atoi(argument)
			if n < 1 || n > len(ids) {
				fmt.Fprint(conn, "-ERR no such message\r\n")
				continue
			}
			if ids[n-1] == hang {
				return
			}
			fmt.Fprint(conn, "+OK\r\n")
			for line := range strings.Lines(mails[n-1]) {
				line = strings.TrimRight(line, "\n")
				if strings.HasPrefix(line, ".") {
					line = "." + line
				}
				fmt.Fprint(conn, line+"\r\n")
			}
			fmt.Fprint(conn, ".\r\n")
		case "QUIT":
			fmt.Fprint(conn, "+OK\r\n")
			return
		default:
			fmt.Fprint(conn, "-ERR unknown\r\n")
		}
	}
}
