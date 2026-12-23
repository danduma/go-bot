// Package discord is a small client for the parts of the Discord API that
// Kami's channels use. https://docs.discord.com/developers
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	MaxText = 2000
	// MaxFile is the upload limit of a server without boosts.
	MaxFile = 10 << 20

	// Servers, their messages, private messages and message text.
	intents = 1<<0 | 1<<9 | 1<<12 | 1<<15
)

// Error is an answer from Discord that rejects a request.
type Error struct {
	Status     int
	Code       int
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string { return fmt.Sprintf("discord %d: %s", e.Status, e.Message) }

// Closed is a refused event connection. Its code says why.
type Closed struct{ Code int }

func (e *Closed) Error() string {
	switch e.Code {
	case 4004:
		return "discord: the bot token is not valid"
	case 4014, 4013:
		return "discord: turn on Message Content Intent for this bot in the Developer Portal"
	}
	return "discord: the event connection was closed (" + strconv.Itoa(e.Code) + ")"
}

type Client struct {
	Token   string
	BaseURL string // Empty uses the public server.
	HTTP    *http.Client
}
type User struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"`
	Bot        bool   `json:"bot"`
}
type Channel struct {
	ID       string `json:"id"`
	Type     int    `json:"type"`
	Name     string `json:"name"`
	Topic    string `json:"topic"`
	ParentID string `json:"parent_id"`
	GuildID  string `json:"guild_id"`
}

// Thread reports whether this is a thread inside another channel.
func (c Channel) Thread() bool { return c.Type >= 10 && c.Type <= 12 }

type Attachment struct {
	Name     string `json:"filename"`
	MIMEType string `json:"content_type"`
	Size     int64  `json:"size"`
	URL      string `json:"url"`
}
type Message struct {
	ID          string       `json:"id"`
	Type        int          `json:"type"`
	ChannelID   string       `json:"channel_id"`
	GuildID     string       `json:"guild_id"`
	Author      User         `json:"author"`
	WebhookID   string       `json:"webhook_id"`
	Content     string       `json:"content"`
	Timestamp   time.Time    `json:"timestamp"`
	Mentions    []User       `json:"mentions"`
	Attachments []Attachment `json:"attachments"`
	Member      *struct {
		Nick string `json:"nick"`
	} `json:"member"`
	Referenced *Message `json:"referenced_message"`
}

// Press is a pressed button.
type Press struct {
	ID        string   `json:"id"`
	Type      int      `json:"type"`
	Token     string   `json:"token"`
	ChannelID string   `json:"channel_id"`
	GuildID   string   `json:"guild_id"`
	User      *User    `json:"user"`
	Message   *Message `json:"message"`
	Member    *struct {
		User User `json:"user"`
	} `json:"member"`
	Data struct {
		CustomID string `json:"custom_id"`
	} `json:"data"`
}

func (c Client) Me(ctx context.Context) (User, error) {
	var out User
	err := c.call(ctx, http.MethodGet, "/users/@me", nil, &out)
	return out, err
}

func (c Client) Channel(ctx context.Context, id string) (Channel, error) {
	var out Channel
	err := c.call(ctx, http.MethodGet, "/channels/"+url.PathEscape(id), nil, &out)
	return out, err
}

// After returns messages newer than an ID, oldest first. After a very long gap
// it returns the newest 2,000.
func (c Client) After(ctx context.Context, channel, id string) ([]Message, error) {
	out := []Message{}
	for {
		var rows []Message
		if err := c.call(ctx, http.MethodGet, "/channels/"+url.PathEscape(channel)+"/messages?limit=100&after="+url.QueryEscape(id), nil, &rows); err != nil {
			return nil, err
		}
		for i := len(rows) - 1; i >= 0; i-- {
			out = append(out, rows[i])
		}
		out = out[max(0, len(out)-2000):]
		if len(rows) < 100 {
			return out, nil
		}
		id = rows[0].ID
	}
}

func (c Client) Typing(ctx context.Context, channel string) error {
	return c.call(ctx, http.MethodPost, "/channels/"+url.PathEscape(channel)+"/typing", nil, nil)
}

// Acknowledge confirms a pressed button without changing the message.
func (c Client) Acknowledge(ctx context.Context, p Press) error {
	return c.call(ctx, http.MethodPost, "/interactions/"+url.PathEscape(p.ID)+"/"+url.PathEscape(p.Token)+"/callback", map[string]int{"type": 6}, nil)
}

type Post struct {
	Channel, ReplyTo, Text string
	Choices                []string
	FileName               string
	File                   []byte
	// Key lets Discord drop a repeated message.
	Key string
}

func (c Client) Send(ctx context.Context, p Post) (string, error) {
	fields := map[string]any{"content": p.Text, "allowed_mentions": map[string]any{"parse": []string{"users"}, "replied_user": true}}
	if p.Key != "" {
		key := strings.ReplaceAll(p.Key, "-", "")
		fields["nonce"], fields["enforce_nonce"] = key[:min(len(key), 25)], true
	}
	if p.ReplyTo != "" {
		fields["message_reference"] = map[string]any{"message_id": p.ReplyTo, "fail_if_not_exists": false}
	}
	if len(p.Choices) > 0 {
		rows := []any{}
		for i, choice := range p.Choices[:min(len(p.Choices), 25)] {
			if runes := []rune(choice); len(runes) > 80 {
				choice = string(runes[:79]) + "…"
			}
			if i%5 == 0 {
				rows = append(rows, map[string]any{"type": 1, "components": []any{}})
			}
			row := rows[len(rows)-1].(map[string]any)
			row["components"] = append(row["components"].([]any), map[string]any{"type": 2, "style": 2, "label": choice, "custom_id": "choice-" + strconv.Itoa(i)})
		}
		fields["components"] = rows
	}
	path := "/channels/" + url.PathEscape(p.Channel) + "/messages"
	var out Message
	if p.FileName == "" {
		err := c.call(ctx, http.MethodPost, path, fields, &out)
		return out.ID, err
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err = form.WriteField("payload_json", string(raw)); err != nil {
		return "", err
	}
	part, err := form.CreateFormFile("files[0]", p.FileName)
	if err != nil {
		return "", err
	}
	if _, err = part.Write(p.File); err != nil {
		return "", err
	}
	if err = form.Close(); err != nil {
		return "", err
	}
	err = c.do(ctx, http.MethodPost, path, 5*time.Minute, form.FormDataContentType(), &body, &out)
	return out.ID, err
}

// Download reads an attachment. Its address is signed and needs no token.
func (c Client) Download(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || c.BaseURL == "" && (u.Scheme != "https" || u.Hostname() != "cdn.discordapp.com" && u.Hostname() != "media.discordapp.net") {
		return nil, &Error{Status: 400, Message: "invalid file address"}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, &Error{Status: 400, Message: "invalid file address"}
	}
	response, err := c.http().Do(request)
	if err != nil {
		return nil, withoutURL(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, &Error{Status: response.StatusCode, Message: "file download failed"}
	}
	return io.ReadAll(io.LimitReader(response.Body, 100<<20))
}

// Handlers receive the events of one connection, in order.
type Handlers struct {
	Ready   func(User) error
	Message func(Message) error
	Press   func(Press) error
	Channel func(Channel)
	// Guild names a server. Its channels follow through Channel.
	Guild func(id, name string)
}

// Listen receives events until the connection ends. It always begins a new
// session; the caller fetches what it missed.
func (c Client) Listen(ctx context.Context, on Handlers) error {
	var info struct {
		URL string `json:"url"`
	}
	if err := c.call(ctx, http.MethodGet, "/gateway/bot", nil, &info); err != nil {
		return err
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 30 * time.Second
	socket, _, err := dialer.DialContext(ctx, info.URL+"/?v=10&encoding=json", nil)
	if err != nil {
		return errors.New("discord: could not open the event connection")
	}
	defer socket.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()

	var writing sync.Mutex
	write := func(op int, data any) error {
		writing.Lock()
		defer writing.Unlock()
		_ = socket.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return socket.WriteJSON(map[string]any{"op": op, "d": data})
	}
	var sequence atomic.Int64
	beat := func() error {
		if n := sequence.Load(); n > 0 {
			return write(1, n)
		}
		return write(1, nil)
	}
	timeout := 90 * time.Second
	for {
		_ = socket.SetReadDeadline(time.Now().Add(timeout))
		var in struct {
			Op   int             `json:"op"`
			Data json.RawMessage `json:"d"`
			Seq  int64           `json:"s"`
			Type string          `json:"t"`
		}
		if err := socket.ReadJSON(&in); err != nil {
			if parent := context.Cause(ctx); parent != nil {
				return parent
			}
			var closed *websocket.CloseError
			if errors.As(err, &closed) {
				return &Closed{Code: closed.Code}
			}
			return errors.New("discord: the event connection was lost")
		}
		switch in.Op {
		case 10:
			var hello struct {
				Interval int64 `json:"heartbeat_interval"`
			}
			if json.Unmarshal(in.Data, &hello) != nil || hello.Interval <= 0 {
				return errors.New("discord: unexpected greeting")
			}
			interval := time.Duration(hello.Interval) * time.Millisecond
			// Every heartbeat is answered, so silence means a dead connection.
			timeout = 2 * interval
			go func() {
				ticker := time.NewTicker(interval)
				defer ticker.Stop()
				for {
					if beat() != nil {
						_ = socket.Close()
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
				}
			}()
			if err := write(2, map[string]any{"token": c.Token, "intents": intents, "properties": map[string]string{"os": "linux", "browser": "kami", "device": "kami"}}); err != nil {
				return errors.New("discord: the event connection was lost")
			}
		case 1:
			if beat() != nil {
				return errors.New("discord: the event connection was lost")
			}
		case 7:
			return nil
		case 9:
			return errors.New("discord: the session was rejected")
		case 0:
			sequence.Store(in.Seq)
			if err := dispatch(in.Type, in.Data, on); err != nil {
				return err
			}
		}
	}
}

func dispatch(kind string, raw json.RawMessage, on Handlers) error {
	switch kind {
	case "READY":
		var v struct {
			User User `json:"user"`
		}
		if json.Unmarshal(raw, &v) == nil {
			return on.Ready(v.User)
		}
	case "MESSAGE_CREATE":
		var v Message
		if json.Unmarshal(raw, &v) == nil {
			return on.Message(v)
		}
	case "INTERACTION_CREATE":
		var v Press
		if json.Unmarshal(raw, &v) == nil && v.Type == 3 {
			return on.Press(v)
		}
	case "GUILD_CREATE":
		var v struct {
			ID       string    `json:"id"`
			Name     string    `json:"name"`
			Channels []Channel `json:"channels"`
			Threads  []Channel `json:"threads"`
		}
		if json.Unmarshal(raw, &v) == nil {
			on.Guild(v.ID, v.Name)
			for _, channel := range append(v.Channels, v.Threads...) {
				channel.GuildID = v.ID
				on.Channel(channel)
			}
		}
	case "CHANNEL_CREATE", "CHANNEL_UPDATE", "THREAD_CREATE", "THREAD_UPDATE":
		var v Channel
		if json.Unmarshal(raw, &v) == nil {
			on.Channel(v)
		}
	}
	return nil
}

func (c Client) http() *http.Client {
	if c.HTTP == nil {
		return http.DefaultClient
	}
	return c.HTTP
}

func (c Client) call(ctx context.Context, method, path string, fields, out any) error {
	var body io.Reader
	if fields != nil {
		raw, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	return c.do(ctx, method, path, 30*time.Second, "application/json", body, out)
}

func (c Client) do(ctx context.Context, method, path string, timeout time.Duration, contentType string, body io.Reader, out any) error {
	base := c.BaseURL
	if base == "" {
		base = "https://discord.com/api/v10"
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return errors.New("discord: invalid request address")
	}
	if body != nil {
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("Authorization", "Bot "+c.Token)
	request.Header.Set("User-Agent", "DiscordBot (https://discord.com, 1.0)")
	response, err := c.http().Do(request)
	if err != nil {
		return withoutURL(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return withoutURL(err)
	}
	if response.StatusCode >= 300 {
		var problem struct {
			Code       int     `json:"code"`
			Message    string  `json:"message"`
			RetryAfter float64 `json:"retry_after"`
		}
		_ = json.Unmarshal(raw, &problem)
		if problem.Message == "" {
			problem.Message = "request failed"
		}
		return &Error{Status: response.StatusCode, Code: problem.Code, Message: problem.Message, RetryAfter: time.Duration(problem.RetryAfter * float64(time.Second))}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func withoutURL(err error) error {
	var failure *url.Error
	if errors.As(err, &failure) {
		err = failure.Err
	}
	return fmt.Errorf("discord request failed: %w", err)
}
