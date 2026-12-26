package accounts

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	netmail "net/mail"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // Mail comes in many charsets.
	"github.com/emersion/go-message/mail"
)

// mailTimeout bounds one exchange with a mail server, like that of an HTTP request.
const mailTimeout = 2 * time.Minute

// mailSession is a signed-in connection to a mail server. A listing shares it with
// the workers that read its messages, one exchange at a time. When the connection
// breaks, the next exchange opens another, so that one bad message costs only itself.
type mailSession struct {
	client *Client
	// signIn starts the protocol on a new connection, and quit ends it.
	signIn func(net.Conn) error
	quit   func()

	mu   sync.Mutex
	conn net.Conn
	// lost is why no connection could be opened. The workers do not try again.
	lost error
}

// do runs one exchange. An *Error is the server's answer. After any other error the
// state of the connection is unknown, so it is closed.
func (m *mailSession) do(ctx context.Context, exchange func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lost != nil {
		return m.lost
	}
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	if m.conn == nil {
		values := m.client.Values
		dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 30 * time.Second}, Config: m.client.TLS}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(values["host"], values["port"]))
		if err != nil {
			m.lost = fmt.Errorf("reach %s: %w", m.client.Service.Name, err)
			return m.lost
		}
		m.conn = conn
		if err := m.exchange(ctx, func() error { return m.signIn(conn) }); err != nil {
			m.drop()
			m.lost = err
			return err
		}
		if m.conn == nil { // The time ran out just then.
			return fmt.Errorf("reach %s: %w", m.client.Service.Name, context.DeadlineExceeded)
		}
	}
	return m.exchange(ctx, exchange)
}

func (m *mailSession) exchange(ctx context.Context, run func() error) error {
	conn := m.conn
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	err := run()
	stopped := stop()
	var answer *Error
	if !stopped || err != nil && !errors.As(err, &answer) {
		m.drop()
	}
	if err == nil || errors.As(err, &answer) {
		return err
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return fmt.Errorf("reach %s: %w", m.client.Service.Name, err)
}

func (m *mailSession) drop() {
	if m.conn != nil {
		_ = m.conn.Close()
		m.conn = nil
	}
}

func (m *mailSession) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn != nil {
		conn := m.conn
		timer := time.AfterFunc(5*time.Second, func() { _ = conn.Close() })
		m.quit()
		timer.Stop()
		m.drop()
	}
	m.lost = net.ErrClosed
}

// refusal is an answer of the mail server that turns something down.
func (m *mailSession) refusal(status int, text string) *Error {
	if password := m.client.Values["password"]; password != "" {
		text = strings.ReplaceAll(text, password, "[redacted]")
	}
	return &Error{Service: m.client.Service.Name, Status: status, Detail: clip(strings.TrimSpace(spaces.ReplaceAllString(strings.ToValidUTF8(text, ""), " ")), 300)}
}

func mailAccount(c *Client) string {
	return clip(c.Values["username"]+" on "+c.Values["host"], 200)
}

// readMail fills in an item from a message as it was sent. It takes what it can from
// a damaged or cut one.
func readMail(raw []byte, item *Item) {
	e, _ := message.Read(bytes.NewReader(raw))
	if e == nil {
		item.Text = tidy(strings.ToValidUTF8(string(raw), ""))
		return
	}
	header := func(name string) string {
		text, err := e.Header.Text(name)
		if err != nil {
			text = e.Header.Get(name)
		}
		return strings.TrimSpace(spaces.ReplaceAllString(strings.ToValidUTF8(text, ""), " "))
	}
	item.Title, item.Author = header("Subject"), header("From")
	if item.At.IsZero() {
		// The last server on the way knows when the message arrived. The sender's
		// date may be wrong.
		received := e.Header.Get("Received")
		at, err := netmail.ParseDate(strings.TrimSpace(received[strings.LastIndexByte(received, ';')+1:]))
		if err != nil {
			at, _ = netmail.ParseDate(e.Header.Get("Date"))
		}
		item.At = at
	}
	text, files := "", ""
	_ = e.Walk(func(_ []int, part *message.Entity, _ error) error {
		kind, _, _ := part.Header.ContentType()
		if strings.HasPrefix(kind, "multipart/") {
			return nil
		}
		disposition, _, _ := part.Header.ContentDisposition()
		name, _ := (&mail.AttachmentHeader{Header: part.Header}).Filename()
		if disposition == "attachment" || name != "" {
			if name == "" {
				name = kind
			}
			files += "\n[attachment: " + strings.ToValidUTF8(name, "") + "]"
			return nil
		}
		if kind != "text/plain" && kind != "text/html" {
			return nil
		}
		body, _ := io.ReadAll(part.Body)
		content := strings.ToValidUTF8(string(body), "")
		if kind == "text/plain" {
			text += content + "\n"
		} else if strings.TrimSpace(text) == "" { // Otherwise it repeats the plain text before it.
			text += htmlText(content) + "\n"
		}
		return nil
	})
	item.Text = "To: " + header("To") + "\n\n" + tidy(text) + files
}
