// Package slack is a small client for the parts of the Slack Web API and
// Socket Mode that Kami's channels use. https://docs.slack.dev
package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// MaxText is below the 12,000 characters of one markdown block.
	MaxText = 11000
	MaxFile = 50 << 20
)

// Error is an answer from Slack that rejects a request.
type Error struct {
	Status     int
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string { return "slack: " + e.Code }

type Client struct {
	// Token is the bot token and AppToken opens Socket Mode.
	Token, AppToken string
	BaseURL         string // Empty uses the public server.
	HTTP            *http.Client
}

type Identity struct {
	Team   string `json:"team"`
	User   string `json:"user"`
	UserID string `json:"user_id"`
	BotID  string `json:"bot_id"`
}
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RealName string `json:"real_name"`
	IsBot    bool   `json:"is_bot"`
	Profile  struct {
		DisplayName string `json:"display_name"`
	} `json:"profile"`
}
type Conversation struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	IsIM  bool   `json:"is_im"`
	Topic struct {
		Value string `json:"value"`
	} `json:"topic"`
}
type File struct {
	Name     string `json:"name"`
	MIMEType string `json:"mimetype"`
	Size     int64  `json:"size"`
	URL      string `json:"url_private_download"`
}

// Event is a message, or a membership change of a channel.
type Event struct {
	Type        string `json:"type"`
	Subtype     string `json:"subtype"`
	Channel     string `json:"channel"`
	ChannelType string `json:"channel_type"`
	User        string `json:"user"`
	BotID       string `json:"bot_id"`
	Username    string `json:"username"`
	Text        string `json:"text"`
	TS          string `json:"ts"`
	ThreadTS    string `json:"thread_ts"`
	Files       []File `json:"files"`
}

// Action is a pressed button.
type Action struct {
	User    User `json:"user"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
	Container struct {
		MessageTS string `json:"message_ts"`
		ThreadTS  string `json:"thread_ts"`
	} `json:"container"`
	Actions []struct {
		Value string `json:"value"`
	} `json:"actions"`
}

func (c Client) Auth(ctx context.Context) (Identity, error) {
	var out Identity
	err := c.call(ctx, "auth.test", nil, &out)
	return out, err
}

func (c Client) UserInfo(ctx context.Context, id string) (User, error) {
	var out struct {
		User User `json:"user"`
	}
	err := c.call(ctx, "users.info", url.Values{"user": {id}}, &out)
	return out.User, err
}

func (c Client) ConversationInfo(ctx context.Context, id string) (Conversation, error) {
	var out struct {
		Channel Conversation `json:"channel"`
	}
	err := c.call(ctx, "conversations.info", url.Values{"channel": {id}}, &out)
	return out.Channel, err
}

// History returns messages after a timestamp, oldest first. After a very long gap
// it returns the newest 2,000: pages go back in time. Replies in threads
// are not part of a channel's history.
func (c Client) History(ctx context.Context, channel, after string) ([]Event, error) {
	out, cursor := []Event{}, ""
	for page := 0; page < 10; page++ {
		var reply struct {
			Messages []Event `json:"messages"`
			Metadata struct {
				Next string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		query := url.Values{"channel": {channel}, "oldest": {after}, "limit": {"200"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		if err := c.call(ctx, "conversations.history", query, &reply); err != nil {
			return nil, err
		}
		out = append(out, reply.Messages...)
		if cursor = reply.Metadata.Next; cursor == "" {
			break
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// Post sends Markdown. Each choice becomes a button whose value is its index.
func (c Client) Post(ctx context.Context, channel, thread, text string, choices []string) (string, error) {
	blocks := []any{map[string]any{"type": "markdown", "text": text}}
	if len(choices) > 0 {
		buttons := []any{}
		for i, choice := range choices {
			if runes := []rune(choice); len(runes) > 75 {
				choice = string(runes[:74]) + "…"
			}
			buttons = append(buttons, map[string]any{"type": "button", "action_id": "choice-" + strconv.Itoa(i), "value": strconv.Itoa(i), "text": map[string]string{"type": "plain_text", "text": choice}})
		}
		blocks = append(blocks, map[string]any{"type": "actions", "elements": buttons[:min(len(buttons), 25)]})
	}
	raw, err := json.Marshal(blocks)
	if err != nil {
		return "", err
	}
	fields := url.Values{"channel": {channel}, "text": {text}, "blocks": {string(raw)}, "unfurl_links": {"false"}}
	if thread != "" {
		fields.Set("thread_ts", thread)
	}
	var out struct {
		TS string `json:"ts"`
	}
	err = c.call(ctx, "chat.postMessage", fields, &out)
	return out.TS, err
}

func (c Client) Upload(ctx context.Context, channel, thread, name string, data []byte, comment string) error {
	var ticket struct {
		URL string `json:"upload_url"`
		ID  string `json:"file_id"`
	}
	if err := c.call(ctx, "files.getUploadURLExternal", url.Values{"filename": {name}, "length": {strconv.Itoa(len(data))}}, &ticket); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, ticket.URL, bytes.NewReader(data))
	if err != nil {
		return errors.New("slack: invalid upload address")
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	response, err := c.http().Do(request)
	if err != nil {
		return withoutURL(err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	if response.StatusCode != http.StatusOK {
		return &Error{Status: response.StatusCode, Code: "upload_failed"}
	}
	files, err := json.Marshal([]map[string]string{{"id": ticket.ID, "title": name}})
	if err != nil {
		return err
	}
	fields := url.Values{"files": {string(files)}, "channel_id": {channel}}
	if thread != "" {
		fields.Set("thread_ts", thread)
	}
	if comment != "" {
		fields.Set("initial_comment", comment)
	}
	return c.call(ctx, "files.completeUploadExternal", fields, nil)
}

// Download reads a shared file. The token goes only to Slack's own servers.
func (c Client) Download(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || c.BaseURL == "" && (u.Scheme != "https" || u.Hostname() != "slack.com" && !strings.HasSuffix(u.Hostname(), ".slack.com")) {
		return nil, &Error{Status: 400, Code: "invalid_file_address"}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, &Error{Status: 400, Code: "invalid_file_address"}
	}
	request.Header.Set("Authorization", "Bearer "+c.Token)
	response, err := c.http().Do(request)
	if err != nil {
		return nil, withoutURL(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, &Error{Status: response.StatusCode, Code: "file_unavailable"}
	}
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") && !strings.HasSuffix(u.Path, ".html") {
		// Without the files:read scope Slack answers with a sign-in page.
		return nil, &Error{Status: 403, Code: "missing_scope files:read"}
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxFile+1))
	if err == nil && len(data) > MaxFile {
		return nil, &Error{Status: 413, Code: "file_too_large"}
	}
	return data, err
}

type envelope struct {
	ID      string          `json:"envelope_id"`
	Type    string          `json:"type"`
	Reason  string          `json:"reason"`
	Payload json.RawMessage `json:"payload"`
}

// Slack repeats an event that is not acknowledged within three seconds.
const acknowledgeWithin = 2 * time.Second

// Listen opens Socket Mode and calls ready once Slack accepts it. Handlers run
// one after another, away from the connection, so a slow one never holds up its
// pings. An event is acknowledged when its handler returned nil, or shortly
// before Slack would repeat it. If the process ends in between, the message is
// still newer than the last stored one, so History returns it.
func (c Client) Listen(ctx context.Context, ready func() error, message func(Event) error, action func(Action) error) error {
	var ticket struct {
		URL string `json:"url"`
	}
	app := c
	app.Token = c.AppToken
	if err := app.call(ctx, "apps.connections.open", nil, &ticket); err != nil {
		return err
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 30 * time.Second
	socket, _, err := dialer.DialContext(ctx, ticket.URL, nil)
	if err != nil {
		return errors.New("slack: could not open the event connection")
	}
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	alive := func() { _ = socket.SetReadDeadline(time.Now().Add(2 * time.Minute)) }
	alive()
	socket.SetPingHandler(func(data string) error {
		alive()
		return socket.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(10*time.Second))
	})
	var writing sync.Mutex
	acknowledge := func(id string) {
		if id == "" {
			return
		}
		writing.Lock()
		defer writing.Unlock()
		_ = socket.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_ = socket.WriteJSON(map[string]string{"envelope_id": id})
	}
	type job struct {
		id    string
		late  *time.Timer
		apply func() error
	}
	jobs, finished := make(chan job, 256), make(chan error, 1)
	go func() {
		var failed error
		for next := range jobs {
			if failed == nil && ctx.Err() == nil {
				if failed = next.apply(); failed != nil {
					_ = socket.Close()
				}
			}
			if next.late != nil && next.late.Stop() && failed == nil && ctx.Err() == nil {
				acknowledge(next.id)
			}
		}
		finished <- failed
	}()
	err = c.read(ctx, socket, alive, func(in envelope) bool {
		next := job{id: in.ID}
		switch in.Type {
		case "hello":
			next.apply = ready
		case "disconnect":
			return false // Slack renews connections every few hours.
		case "events_api":
			var payload struct {
				Event Event `json:"event"`
			}
			if json.Unmarshal(in.Payload, &payload) == nil {
				next.apply = func() error { return message(payload.Event) }
			}
		case "interactive":
			var payload Action
			if json.Unmarshal(in.Payload, &payload) == nil && len(payload.Actions) > 0 {
				next.apply = func() error { return action(payload) }
			}
		}
		if next.apply == nil {
			acknowledge(in.ID)
			return true
		}
		if in.ID != "" {
			next.late = time.AfterFunc(acknowledgeWithin, func() { acknowledge(in.ID) })
		}
		select {
		case jobs <- next:
			return true
		case <-ctx.Done():
			return false
		}
	})
	// What was received is handled before the next connection asks for the rest.
	close(jobs)
	if failed := <-finished; failed != nil {
		return failed
	}
	return err
}

func (c Client) read(ctx context.Context, socket *websocket.Conn, alive func(), handle func(envelope) bool) error {
	for {
		var in envelope
		if err := socket.ReadJSON(&in); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("slack: the event connection was lost")
		}
		alive()
		if !handle(in) {
			return ctx.Err()
		}
	}
}

func (c Client) http() *http.Client {
	if c.HTTP == nil {
		return http.DefaultClient
	}
	return c.HTTP
}

func (c Client) call(ctx context.Context, method string, fields url.Values, out any) error {
	base := c.BaseURL
	if base == "" {
		base = "https://slack.com/api"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/"+method, strings.NewReader(fields.Encode()))
	if err != nil {
		return errors.New("slack: invalid request address")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "Bearer "+c.Token)
	response, err := c.http().Do(request)
	if err != nil {
		return withoutURL(err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests {
		seconds, _ := strconv.Atoi(response.Header.Get("Retry-After"))
		return &Error{Status: 429, Code: "ratelimited", RetryAfter: time.Duration(max(seconds, 1)) * time.Second}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return withoutURL(err)
	}
	var status struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Needed string `json:"needed"`
	}
	if json.Unmarshal(raw, &status) != nil {
		return &Error{Status: max(response.StatusCode, 500), Code: "unexpected_response"}
	}
	if !status.OK {
		if status.Needed != "" {
			status.Error += " " + status.Needed
		}
		return &Error{Status: response.StatusCode, Code: status.Error}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func withoutURL(err error) error {
	var failure *url.Error
	if errors.As(err, &failure) {
		err = failure.Err
	}
	return fmt.Errorf("slack request failed: %w", err)
}
