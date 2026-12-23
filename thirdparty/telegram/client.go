// Package telegram is a small client for the parts of the Telegram Bot API
// that Kami's channels use. https://core.telegram.org/bots/api
package telegram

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
	"time"
)

const (
	// MaxText is the length of one message in UTF-16 code units.
	MaxText = 4096
	// MaxDownload and MaxUpload are the limits of the public Bot API server.
	MaxDownload = 20 << 20
	MaxUpload   = 50 << 20
	// MaxPhoto is the largest picture that sendPhoto accepts.
	MaxPhoto = 10 << 20

	pollSeconds = 50
)

// ErrTooLarge reports a file above the download limit.
var ErrTooLarge = errors.New("telegram: file is too large to download")

// Error is an answer from Telegram that rejects a request.
type Error struct {
	Code        int
	Description string
	RetryAfter  time.Duration
	MigratedTo  int64
}

func (e *Error) Error() string { return fmt.Sprintf("telegram %d: %s", e.Code, e.Description) }

type Client struct {
	Token   string
	BaseURL string // Empty uses the public server.
	HTTP    *http.Client
}

type User struct {
	ID                      int64  `json:"id"`
	IsBot                   bool   `json:"is_bot"`
	Username                string `json:"username"`
	FirstName               string `json:"first_name"`
	LastName                string `json:"last_name"`
	CanReadAllGroupMessages bool   `json:"can_read_all_group_messages"`
}
type Chat struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Description string `json:"description"`
}
type File struct {
	ID       string `json:"file_id"`
	Name     string `json:"file_name"`
	MIMEType string `json:"mime_type"`
	Size     int64  `json:"file_size"`
	Path     string `json:"file_path"`
}
type Message struct {
	ID             int64    `json:"message_id"`
	Date           int64    `json:"date"`
	ThreadID       int64    `json:"message_thread_id"`
	IsTopicMessage bool     `json:"is_topic_message"`
	From           *User    `json:"from"`
	SenderChat     *Chat    `json:"sender_chat"`
	Chat           Chat     `json:"chat"`
	Text           string   `json:"text"`
	Caption        string   `json:"caption"`
	MediaGroupID   string   `json:"media_group_id"`
	ReplyTo        *Message `json:"reply_to_message"`
	MigratedTo     int64    `json:"migrate_to_chat_id"`
	Photo          []File   `json:"photo"`
	Document       *File    `json:"document"`
	Voice          *File    `json:"voice"`
	Audio          *File    `json:"audio"`
	Video          *File    `json:"video"`
}
type Callback struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// Membership reports that the bot was added to a chat or removed from it.
type Membership struct {
	Chat Chat `json:"chat"`
	From User `json:"from"`
	Old  struct {
		Status string `json:"status"`
	} `json:"old_chat_member"`
	New struct {
		Status string `json:"status"`
	} `json:"new_chat_member"`
}
type Update struct {
	ID         int64       `json:"update_id"`
	Message    *Message    `json:"message"`
	Callback   *Callback   `json:"callback_query"`
	Membership *Membership `json:"my_chat_member"`
}

// Target says where a message goes. ReplyTo is dropped by Telegram when the
// original was deleted, so a reply never fails for that reason.
type Target struct {
	Chat, Thread, ReplyTo int64
}

func (t Target) fields() map[string]any {
	out := map[string]any{"chat_id": t.Chat}
	if t.Thread != 0 {
		out["message_thread_id"] = t.Thread
	}
	if t.ReplyTo != 0 {
		out["reply_parameters"] = map[string]any{"message_id": t.ReplyTo, "allow_sending_without_reply": true}
	}
	return out
}

func (c Client) Me(ctx context.Context) (User, error) {
	var out User
	err := c.call(ctx, "getMe", nil, &out)
	return out, err
}

func (c Client) GetChat(ctx context.Context, id int64) (Chat, error) {
	var out Chat
	err := c.call(ctx, "getChat", map[string]any{"chat_id": id}, &out)
	return out, err
}

func (c Client) Typing(ctx context.Context, to Target) error {
	fields := map[string]any{"chat_id": to.Chat, "action": "typing"}
	if to.Thread != 0 {
		fields["message_thread_id"] = to.Thread
	}
	return c.call(ctx, "sendChatAction", fields, nil)
}

// Updates waits for updates from offset. Asking for an offset confirms every
// earlier update, and Telegram then forgets it.
func (c Client) Updates(ctx context.Context, offset int64, wait bool) ([]Update, error) {
	seconds := 0
	if wait {
		seconds = pollSeconds
	}
	var out []Update
	err := c.call(ctx, "getUpdates", map[string]any{"offset": offset, "limit": 100, "timeout": seconds, "allowed_updates": []string{"message", "callback_query", "my_chat_member"}}, &out)
	return out, err
}

// Send posts plain text. Each choice becomes a button whose data is its index.
func (c Client) Send(ctx context.Context, to Target, text string, choices []string) (int64, error) {
	fields := to.fields()
	fields["text"] = text
	if len(choices) > 0 {
		rows := [][]map[string]string{}
		for i, choice := range choices {
			rows = append(rows, []map[string]string{{"text": choice, "callback_data": strconv.Itoa(i)}})
		}
		fields["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	var out Message
	err := c.call(ctx, "sendMessage", fields, &out)
	return out.ID, err
}

func (c Client) AnswerCallback(ctx context.Context, id, text string) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

// SendFile uploads a document, or a picture that Telegram shows inline.
func (c Client) SendFile(ctx context.Context, to Target, photo bool, name string, data []byte, caption string) (int64, error) {
	method, field := "sendDocument", "document"
	if photo {
		method, field = "sendPhoto", "photo"
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := to.fields()
	if caption != "" {
		fields["caption"] = caption
	}
	for key, value := range fields {
		encoded, isText := value.(string)
		if !isText {
			raw, err := json.Marshal(value)
			if err != nil {
				return 0, err
			}
			encoded = string(raw)
		}
		if err := form.WriteField(key, encoded); err != nil {
			return 0, err
		}
	}
	part, err := form.CreateFormFile(field, name)
	if err != nil {
		return 0, err
	}
	if _, err = part.Write(data); err != nil {
		return 0, err
	}
	if err = form.Close(); err != nil {
		return 0, err
	}
	var out Message
	err = c.do(ctx, method, 5*time.Minute, form.FormDataContentType(), &body, &out)
	return out.ID, err
}

func (c Client) Download(ctx context.Context, id string) ([]byte, error) {
	var file File
	if err := c.call(ctx, "getFile", map[string]any{"file_id": id}, &file); err != nil {
		var rejected *Error
		if errors.As(err, &rejected) && strings.Contains(rejected.Description, "file is too big") {
			return nil, ErrTooLarge
		}
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+"/file/bot"+c.Token+"/"+file.Path, nil)
	if err != nil {
		return nil, errors.New("telegram: invalid file address")
	}
	response, err := c.http().Do(request)
	if err != nil {
		return nil, withoutURL(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, &Error{Code: response.StatusCode, Description: "file download failed"}
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxDownload+1))
	if err != nil {
		return nil, withoutURL(err)
	}
	if len(data) > MaxDownload {
		return nil, ErrTooLarge
	}
	return data, nil
}

func (c Client) base() string {
	if c.BaseURL == "" {
		return "https://api.telegram.org"
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func (c Client) http() *http.Client {
	if c.HTTP == nil {
		return http.DefaultClient
	}
	return c.HTTP
}

func (c Client) call(ctx context.Context, method string, fields map[string]any, out any) error {
	if fields == nil {
		fields = map[string]any{}
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	timeout := 30 * time.Second
	if method == "getUpdates" {
		timeout = (pollSeconds + 20) * time.Second
	}
	return c.do(ctx, method, timeout, "application/json", bytes.NewReader(body), out)
}

func (c Client) do(ctx context.Context, method string, timeout time.Duration, contentType string, body io.Reader, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/bot"+c.Token+"/"+method, body)
	if err != nil {
		return errors.New("telegram: invalid request address")
	}
	request.Header.Set("Content-Type", contentType)
	response, err := c.http().Do(request)
	if err != nil {
		return withoutURL(err)
	}
	defer response.Body.Close()
	var reply struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int   `json:"retry_after"`
			MigratedTo int64 `json:"migrate_to_chat_id"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(&reply); err != nil {
		if response.StatusCode >= 300 {
			return &Error{Code: response.StatusCode, Description: "unexpected response"}
		}
		return withoutURL(err)
	}
	if !reply.OK {
		if reply.Code == 0 {
			reply.Code = response.StatusCode
		}
		return &Error{Code: reply.Code, Description: reply.Description, RetryAfter: time.Duration(reply.Parameters.RetryAfter) * time.Second, MigratedTo: reply.Parameters.MigratedTo}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(reply.Result, out)
}

// Every address contains the bot token, and net/http puts the address into its
// errors. Keep only the cause so a token never reaches a log.
func withoutURL(err error) error {
	var failure *url.Error
	if errors.As(err, &failure) {
		err = failure.Err
	}
	return fmt.Errorf("telegram request failed: %w", err)
}
