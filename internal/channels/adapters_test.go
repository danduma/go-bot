package channels

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"kami/thirdparty/discord"
	"kami/thirdparty/slack"
	"kami/thirdparty/telegram"
)

type fakeSink struct {
	mu      sync.Mutex
	got     []Incoming
	chats   map[string]string
	cursors map[string]string
	fail    error
}

func (s *fakeSink) Receive(_ context.Context, in Incoming) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.got = append(s.got, in)
	return nil
}
func (s *fakeSink) Chats() (map[string]string, error) { return s.chats, nil }
func (s *fakeSink) Cursor(k string) (string, error)   { return s.cursors[k], nil }
func (s *fakeSink) SetCursor(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursors[k] = v
	return nil
}
func (s *fakeSink) wait(t *testing.T, n int) []Incoming {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		s.mu.Lock()
		got := append([]Incoming{}, s.got...)
		s.mu.Unlock()
		if len(got) >= n {
			return got
		}
	}
	t.Fatalf("received %d of %d events", len(s.got), n)
	return nil
}

func reply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

func TestSlackSocketAcknowledgesOnlyStoredMessages(t *testing.T) {
	t.Parallel()
	acks := make(chan string, 10)
	var posted []string
	var mu sync.Mutex
	connections := 0
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "auth.test":
			if r.Header.Get("Authorization") != "Bearer xoxb-1" {
				reply(w, `{"ok":false,"error":"invalid_auth"}`)
				return
			}
			reply(w, `{"ok":true,"team":"Acme","user":"kami","user_id":"UK","bot_id":"BK"}`)
		case "apps.connections.open":
			if r.Header.Get("Authorization") != "Bearer xapp-1" {
				t.Error("the app token was not used")
			}
			reply(w, `{"ok":true,"url":"ws`+strings.TrimPrefix(server.URL, "http")+`/socket"}`)
		case "conversations.info":
			if r.Form.Get("channel") == "D1" {
				reply(w, `{"ok":true,"channel":{"id":"D1","is_im":true}}`)
				return
			}
			reply(w, `{"ok":true,"channel":{"id":"C1","name":"support","topic":{"value":"Help &amp; <https://x.test|docs>"}}}`)
		case "users.info":
			reply(w, `{"ok":true,"user":{"id":"`+r.Form.Get("user")+`","name":"bob","profile":{"display_name":"Bob"}}}`)
		case "conversations.history":
			if r.Form.Get("channel") == "CX" {
				reply(w, `{"ok":false,"error":"not_in_channel"}`)
				return
			}
			if r.Form.Get("oldest") != "100.1" {
				t.Error("catch-up starts at", r.Form.Get("oldest"))
			}
			reply(w, `{"ok":true,"messages":[{"user":"U2","text":"second","ts":"100.3"},{"user":"U2","text":"first","ts":"100.2"}]}`)
		case "chat.postMessage":
			mu.Lock()
			posted = append(posted, r.Form.Encode())
			mu.Unlock()
			reply(w, `{"ok":true,"ts":"200.1"}`)
		case "files.getUploadURLExternal":
			reply(w, `{"ok":true,"upload_url":"`+server.URL+`/upload","file_id":"F1"}`)
		case "upload":
			body, _ := io.ReadAll(r.Body)
			if string(body) != "data" {
				t.Errorf("uploaded %q", body)
			}
		case "files.completeUploadExternal":
			if r.Form.Get("channel_id") != "C1" || !strings.Contains(r.Form.Get("files"), "F1") {
				t.Error(r.Form)
			}
			reply(w, `{"ok":true}`)
		case "socket":
			up := websocket.Upgrader{}
			c, err := up.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			connections++
			_ = c.WriteJSON(map[string]string{"type": "hello"})
			for _, event := range []string{
				`{"envelope_id":"e1","type":"events_api","payload":{"event":{"type":"message","channel":"C1","user":"U2","text":"<@UK> see <https://x.test|this> &lt;3","ts":"101.1"}}}`,
				`{"envelope_id":"e2","type":"events_api","payload":{"event":{"type":"message","channel":"C1","user":"UK","text":"mine","ts":"101.2"}}}`,
				`{"envelope_id":"e3","type":"events_api","payload":{"event":{"type":"message","subtype":"message_changed","channel":"C1","ts":"101.3"}}}`,
				`{"envelope_id":"e4","type":"events_api","payload":{"event":{"type":"message","channel":"C1","user":"U2","text":"more","ts":"101.4","thread_ts":"101.1"}}}`,
				`{"envelope_id":"e5","type":"interactive","payload":{"user":{"id":"U2"},"channel":{"id":"D1"},"container":{"message_ts":"99.1"},"actions":[{"value":"1"}]}}`,
			} {
				_ = c.WriteMessage(websocket.TextMessage, []byte(event))
				var ack struct {
					ID string `json:"envelope_id"`
				}
				_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
				if c.ReadJSON(&ack) != nil {
					return
				}
				acks <- ack.ID
			}
			_ = c.WriteJSON(map[string]string{"type": "disconnect"})
			_, _, _ = c.ReadMessage()
		default:
			t.Error("unexpected call", r.URL.Path)
		}
	}))
	defer server.Close()
	a := &slackAdapter{api: slack.Client{Token: "xoxb-1", AppToken: "xapp-1", BaseURL: server.URL}}
	if id, err := a.Connect(t.Context()); err != nil || id.Workspace != "Acme" || id.ID != "UK" {
		t.Fatal(id, err)
	}
	sink := &fakeSink{chats: map[string]string{"C1": "100.1", "C2": "", "CX": "5"}, cursors: map[string]string{}}
	if err := a.Run(t.Context(), sink); err != nil {
		t.Fatal(err)
	}
	got := sink.wait(t, 5)
	if got[0].Text != "first" || got[1].Text != "second" {
		t.Fatalf("missed messages arrived out of order: %+v", got[:2])
	}
	m := got[2]
	if !m.ToMe || m.Text != "@Bob see this (https://x.test) <3" || m.ReplyThread != "101.1" || m.Thread != "" || m.Chat.Name != "#support" || m.Chat.Topic != "Help & docs (https://x.test)" || m.From.Name != "Bob" || m.From.ID != "U2" {
		t.Fatalf("%+v", m)
	}
	if got[3].Thread != "101.1" || got[3].ToMe || got[4].Choice == nil || *got[4].Choice != 1 || !got[4].Chat.Private || got[4].ReplyTo != "99.1" {
		t.Fatalf("%+v", got[3:])
	}
	if len(acks) != 5 {
		t.Fatalf("%d acknowledgements", len(acks))
	}
	for len(acks) > 0 {
		<-acks
	}
	sink.fail = errors.New("disk is full")
	sink.chats = nil
	if err := a.Run(t.Context(), sink); err == nil || len(acks) != 0 {
		t.Fatal("a message that was not stored was acknowledged", err)
	}
	ts, err := a.Send(t.Context(), Outgoing{Chat: "C1", Thread: "101.1", Text: "hi <!channel>", Choices: []string{"Yes", "No"}})
	if err != nil || ts != "200.1" || strings.Contains(posted[0], "%3C%21channel") || !strings.Contains(posted[0], "thread_ts=101.1") || !strings.Contains(posted[0], "choice-1") {
		t.Fatal(ts, err, posted)
	}
	if _, err := a.Send(t.Context(), Outgoing{Chat: "C1", FileName: "a.txt", File: []byte("data")}); err != nil {
		t.Fatal(err)
	}
	if _, err := (slack.Client{Token: "secret"}).Download(t.Context(), "https://evil.test/slack.com/file"); err == nil {
		t.Fatal("the token would have been sent to another server")
	}
	bad := &slackAdapter{api: slack.Client{Token: "wrong", BaseURL: server.URL}}
	var failure *Failure
	if _, err := bad.Connect(t.Context()); !errors.As(err, &failure) || !failure.Account {
		t.Fatal(err)
	}
}

func TestDiscordGatewayThreadsAndMentions(t *testing.T) {
	t.Parallel()
	var server *httptest.Server
	var mu sync.Mutex
	posts := []map[string]any{}
	paths := []string{}
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/socket/" && r.Header.Get("Authorization") != "Bot token" {
			w.WriteHeader(401)
			reply(w, `{"message":"401: Unauthorized","code":0}`)
			return
		}
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/users/@me":
			reply(w, `{"id":"50","username":"kami","bot":true}`)
		case r.URL.Path == "/gateway/bot":
			reply(w, `{"url":"ws`+strings.TrimPrefix(server.URL, "http")+`/socket"}`)
		case r.Method == "GET" && r.URL.Path == "/channels/10/messages":
			if r.URL.Query().Get("after") != "3" {
				t.Error("catch-up starts at", r.URL.Query().Get("after"))
			}
			reply(w, `[{"id":"5","channel_id":"10","type":0,"content":"later","author":{"id":"2","username":"bob"}},{"id":"4","channel_id":"10","type":0,"content":"earlier","author":{"id":"2","username":"bob"}}]`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/messages"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			posts = append(posts, body)
			n := len(posts)
			mu.Unlock()
			if n == 2 {
				w.WriteHeader(429)
				reply(w, `{"message":"slow down","retry_after":1.5}`)
				return
			}
			reply(w, `{"id":"77"}`)
		case strings.HasSuffix(r.URL.Path, "/callback"):
			w.WriteHeader(204)
		case r.URL.Path == "/socket/":
			up := websocket.Upgrader{}
			c, err := up.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_ = c.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":45000}}`))
			for identified := false; !identified; {
				var in struct {
					Op   int
					Data struct {
						Token   string
						Intents int
					} `json:"d"`
				}
				if c.ReadJSON(&in) != nil {
					return
				}
				if identified = in.Op == 2; identified && (in.Data.Token != "token" || in.Data.Intents&(1<<15) == 0) {
					t.Errorf("%+v", in)
				}
			}
			for _, event := range []string{
				`{"op":0,"s":1,"t":"GUILD_CREATE","d":{"id":"g","name":"Acme","channels":[{"id":"10","type":0,"name":"dev","topic":"Builds"}],"threads":[{"id":"20","type":11,"name":"t","parent_id":"10"}]}}`,
				`{"op":0,"s":2,"t":"READY","d":{"user":{"id":"50"}}}`,
				`{"op":0,"s":3,"t":"MESSAGE_CREATE","d":{"id":"6","type":0,"guild_id":"g","channel_id":"20","content":"<@50> hi <@!2>","mentions":[{"id":"50","username":"kami"},{"id":"2","username":"bob","global_name":"Bob B"}],"author":{"id":"2","username":"bob"},"member":{"nick":"Bobby"}}}`,
				`{"op":0,"s":4,"t":"MESSAGE_CREATE","d":{"id":"7","type":0,"channel_id":"30","content":"private","author":{"id":"2","username":"bob"}}}`,
				`{"op":0,"s":5,"t":"MESSAGE_CREATE","d":{"id":"8","type":0,"channel_id":"30","content":"mine","author":{"id":"50","username":"kami"}}}`,
				`{"op":0,"s":6,"t":"INTERACTION_CREATE","d":{"id":"9","type":3,"token":"tk","channel_id":"30","user":{"id":"2","username":"bob"},"message":{"id":"70"},"data":{"custom_id":"choice-0"}}}`,
			} {
				_ = c.WriteMessage(websocket.TextMessage, []byte(event))
			}
			_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4014, ""), time.Now().Add(time.Second))
			time.Sleep(50 * time.Millisecond)
		default:
			t.Error("unexpected call", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	a := &discordAdapter{api: discord.Client{Token: "token", BaseURL: server.URL}}
	if _, err := a.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	sink := &fakeSink{chats: map[string]string{"10": "3"}, cursors: map[string]string{}}
	var failure *Failure
	if err := a.Run(t.Context(), sink); !errors.As(err, &failure) || !failure.Account || !strings.Contains(failure.Message, "Message Content Intent") {
		t.Fatal(err)
	}
	got := sink.wait(t, 5)
	if got[0].Text != "earlier" || got[1].Text != "later" || got[0].Chat.Private || got[0].Chat.Name != "#dev in Acme" {
		t.Fatalf("%+v", got[:2])
	}
	m := got[2]
	if !m.ToMe || m.Text != "@kami hi @Bob B" || m.Chat.ID != "10" || m.Thread != "20" || m.From.Name != "Bobby" || m.Chat.Topic != "Builds" {
		t.Fatalf("%+v", m)
	}
	if !got[3].Chat.Private || got[3].Chat.ID != "30" || got[4].Choice == nil || got[4].ReplyTo != "70" || len(got) != 5 {
		t.Fatalf("%+v", got[3:])
	}
	if id, err := a.Send(t.Context(), Outgoing{Chat: "10", Thread: "20", ReplyTo: "6", Text: "hello", Key: "0b7e2f2e-7a0f-4d8e-9a51-1c0b8f4de001", Choices: []string{"Yes"}}); err != nil || id != "77" {
		t.Fatal(id, err)
	}
	if nonce, _ := posts[0]["nonce"].(string); len(nonce) != 25 || posts[0]["enforce_nonce"] != true || paths[len(paths)-1] != "POST /channels/20/messages" {
		t.Fatalf("%+v %v", posts, paths)
	}
	if _, err := a.Send(t.Context(), Outgoing{Chat: "10", Text: "again"}); !errors.As(err, &failure) || failure.Permanent || failure.RetryAfter != 1500*time.Millisecond {
		t.Fatal(err)
	}
}

func TestTelegramAlbumsOffsetsAndMembership(t *testing.T) {
	t.Parallel()
	updates := []string{
		`{"update_id":1,"my_chat_member":{"chat":{"id":-5,"type":"group","title":"Support"},"from":{"id":2,"first_name":"Bob"},"new_chat_member":{"status":"member"}}}`,
		`{"update_id":2,"message":{"message_id":10,"date":5,"chat":{"id":-5,"type":"group","title":"Support"},"from":{"id":2,"first_name":"Bob","last_name":"B"},"media_group_id":"m","caption":"@Kami_Bot look","photo":[{"file_id":"small"},{"file_id":"big"}]}}`,
		`{"update_id":3,"message":{"message_id":11,"date":5,"chat":{"id":-5,"type":"group","title":"Support"},"from":{"id":2,"first_name":"Bob","last_name":"B"},"media_group_id":"m","photo":[{"file_id":"second"}]}}`,
		`{"update_id":4,"message":{"message_id":12,"date":6,"chat":{"id":-5,"type":"group"},"from":{"id":2,"first_name":"Bob"},"text":"yes","reply_to_message":{"message_id":9,"text":"Shall I?","from":{"id":50,"is_bot":true,"first_name":"Kami"}}}}`,
		`{"update_id":5,"message":{"message_id":13,"chat":{"id":-5,"type":"group"},"from":{"id":2},"migrate_to_chat_id":-1005}}`,
		`{"update_id":6,"callback_query":{"id":"cb","from":{"id":2,"first_name":"Bob"},"data":"1","message":{"message_id":9,"chat":{"id":2,"type":"private"}}}}`,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/bottok/") {
			w.WriteHeader(404)
			reply(w, `{"ok":false,"error_code":404,"description":"Not Found"}`)
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch strings.TrimPrefix(r.URL.Path, "/bottok/") {
		case "getMe":
			reply(w, `{"ok":true,"result":{"id":50,"is_bot":true,"username":"Kami_Bot"}}`)
		case "getUpdates":
			offset := int(in["offset"].(float64))
			if offset >= 7 {
				<-r.Context().Done()
				return
			}
			first := max(offset-1, 0)
			end := len(updates)
			if in["timeout"].(float64) > 0 && offset == 0 {
				end = 2 // The album is still arriving.
			}
			reply(w, `{"ok":true,"result":[`+strings.Join(updates[first:end], ",")+`]}`)
		case "answerCallbackQuery":
			reply(w, `{"ok":true,"result":true}`)
		default:
			t.Error("unexpected call", r.URL.Path)
		}
	}))
	defer server.Close()
	defer cancel()
	a := &telegramAdapter{api: telegram.Client{Token: "tok", BaseURL: server.URL}, album: time.Millisecond}
	id, err := a.Connect(ctx)
	if err != nil || id.Warning != "telegram_privacy_mode" {
		t.Fatal(id, err)
	}
	sink := &fakeSink{cursors: map[string]string{}}
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, sink) }()
	got := sink.wait(t, 5)
	if !got[0].Joined || got[0].Chat.Name != "Support" || got[0].Chat.ID != "-5" {
		t.Fatalf("%+v", got[0])
	}
	if !got[1].ToMe || len(got[1].Files) != 2 || got[1].Text != "@Kami_Bot look" || got[1].From.Name != "Bob B" {
		t.Fatalf("the album was split: %+v", got[1])
	}
	if !got[2].ToMe || got[2].Quote != "Shall I?" || got[2].ReplyTo != "9" || got[3].MovedTo != "-1005" || got[4].Choice == nil || !got[4].Chat.Private {
		t.Fatalf("%+v", got[2:])
	}
	offset := ""
	for deadline := time.Now().Add(5 * time.Second); offset != "7" && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		sink.mu.Lock()
		offset = sink.cursors["offset"]
		sink.mu.Unlock()
	}
	cancel()
	<-done
	if offset != "7" {
		t.Fatal(offset)
	}
	bad := &telegramAdapter{api: telegram.Client{Token: "bad", BaseURL: server.URL}}
	var failure *Failure
	if _, err := bad.Connect(t.Context()); !errors.As(err, &failure) || !failure.Account || strings.Contains(err.Error(), "bad") {
		t.Fatal(err)
	}
}

func TestSplitKeepsEveryCharacterWithinTheLimit(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("word 😀 ", 3000)
	joined := ""
	for _, part := range split(text, 2000) {
		if n := len([]rune(part)) + strings.Count(part, "😀"); n > 2000 {
			t.Fatal(n)
		}
		joined += part + " "
	}
	if strings.Join(strings.Fields(joined), " ") != strings.Join(strings.Fields(text), " ") {
		t.Fatal("text was lost")
	}
}

func TestTelegramRightsChangeIsNotAVisit(t *testing.T) {
	a := &telegramAdapter{}
	for _, c := range []struct {
		old, now     string
		joined, left bool
	}{{"", "member", true, false}, {"left", "administrator", true, false}, {"member", "kicked", false, true}, {"member", "administrator", false, false}} {
		var u telegram.Update
		raw := `{"my_chat_member":{"chat":{"id":-5,"type":"group"},"from":{"id":2},"old_chat_member":{"status":"` + c.old + `"},"new_chat_member":{"status":"` + c.now + `"}}}`
		if err := json.Unmarshal([]byte(raw), &u); err != nil {
			t.Fatal(err)
		}
		got := a.convert([]telegram.Update{u})
		if !c.joined && !c.left {
			if len(got) != 0 {
				t.Errorf("%+v: %+v", c, got)
			}
		} else if len(got) != 1 || got[0].Joined != c.joined || got[0].Left != c.left {
			t.Errorf("%+v: %+v", c, got)
		}
	}
}
