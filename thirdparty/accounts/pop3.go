package accounts

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
)

// pop3Mail reads a mailbox and leaves everything on the server: it never sends DELE.
type pop3Mail struct {
	mailSession
	reader *textproto.Reader
	writer *bufio.Writer
	// numbers gives the place of each message, by its lasting identifier. Places
	// count only within one connection.
	numbers map[string]int
	order   []string
}

func openPOP3(c *Client) *pop3Mail {
	m := &pop3Mail{}
	m.client, m.signIn = c, m.login
	m.quit = func() { _ = m.command("QUIT", 400) }
	c.mail = &m.mailSession
	return m
}

// command sends a line and reads the first line of the answer. A refusal gets status.
func (m *pop3Mail) command(line string, status int) error {
	if line != "" {
		if _, err := m.writer.WriteString(line + "\r\n"); err != nil {
			return err
		}
		if err := m.writer.Flush(); err != nil {
			return err
		}
	}
	answer, err := m.reader.ReadLine()
	if err != nil {
		return err
	}
	if strings.HasPrefix(answer, "+OK") {
		return nil
	}
	text := strings.TrimSpace(strings.TrimPrefix(answer, "-ERR"))
	// RFC 2449 and RFC 3206 name the passing problems.
	for _, code := range []string{"[IN-USE]", "[LOGIN-DELAY]", "[SYS/TEMP]"} {
		if strings.HasPrefix(strings.ToUpper(text), code) {
			status = 503
		}
	}
	return m.refusal(status, text)
}

func (m *pop3Mail) login(conn net.Conn) error {
	m.reader, m.writer = textproto.NewReader(bufio.NewReader(conn)), bufio.NewWriter(conn)
	if err := m.command("", 503); err != nil {
		return err
	}
	if err := m.command("USER "+m.client.Values["username"], 401); err != nil {
		return err
	}
	if err := m.command("PASS "+m.client.Values["password"], 401); err != nil {
		return err
	}
	if err := m.command("UIDL", 400); err != nil {
		return err
	}
	lines, err := m.reader.ReadDotLines()
	if err != nil {
		return err
	}
	m.numbers, m.order = map[string]int{}, nil
	for _, line := range lines {
		number, id, _ := strings.Cut(strings.TrimSpace(line), " ")
		if n, err := strconv.Atoi(number); err == nil && strings.TrimSpace(id) != "" {
			id = strings.TrimSpace(id)
			m.numbers[id] = n
			m.order = append(m.order, id)
		}
	}
	return nil
}

func (m *pop3Mail) read(ctx context.Context, id string, item *Item) error {
	var raw []byte
	err := m.do(ctx, func() error {
		number, ok := m.numbers[id]
		if !ok {
			return m.refusal(404, "this message was deleted")
		}
		if err := m.command("RETR "+strconv.Itoa(number), 404); err != nil {
			return err
		}
		body := m.reader.DotReader()
		var err error
		if raw, err = io.ReadAll(io.LimitReader(body, maxFile)); err != nil {
			return err
		}
		if len(raw) == maxFile {
			m.drop() // The rest is not worth waiting for.
		}
		return nil
	})
	if err == nil {
		readMail(raw, item)
	}
	return err
}

func listPOP3(ctx context.Context, c *Client, emit func(Item) error) error {
	m := openPOP3(c)
	var ids []string
	if err := m.do(ctx, func() error { ids = m.order; return nil }); err != nil {
		return err
	}
	// The newest message comes last.
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		if err := emit(Item{ID: id, Version: id, Fetch: func(ctx context.Context, item *Item) error { return m.read(ctx, id, item) }}); err != nil {
			return err
		}
	}
	return nil
}

func whoamiPOP3(ctx context.Context, c *Client) (string, error) {
	defer c.Close()
	return mailAccount(c), openPOP3(c).do(ctx, func() error { return nil })
}
