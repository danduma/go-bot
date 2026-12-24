package channels

import (
	"context"
	"errors"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kami/harness/clock"
	"kami/thirdparty/discord"
	"kami/thirdparty/slack"
	"kami/thirdparty/telegram"
)

// ServiceInfo tells the clients what a service needs.
type ServiceInfo struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Tokens []TokenInfo `json:"tokens"`
	Steps  []string    `json:"steps"`
	Help   string      `json:"help"`
}
type TokenInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
}

func Services() []ServiceInfo {
	return []ServiceInfo{
		{Telegram, "Telegram", []TokenInfo{{"bot", "Bot token", "123456:ABC…"}}, []string{
			"Write /newbot to @BotFather in Telegram and copy the token it gives you.",
			"To let Kami see every message in a group, not only those that mention it, write /setprivacy to @BotFather and choose Disable before you add the bot.",
		}, "https://t.me/BotFather"},
		{Slack, "Slack", []TokenInfo{{"bot", "Bot token", "xoxb-…"}, {"app", "App-level token", "xapp-…"}}, []string{
			"Create a Slack app from scratch. Turn on Socket Mode and create an app-level token with the scope connections:write.",
			"Add the bot scopes app_mentions:read, channels:history, channels:read, chat:write, files:read, files:write, groups:history, groups:read, im:history, im:read, im:write, mpim:history, mpim:read and users:read.",
			"Under Event Subscriptions, add the bot events app_mention, message.channels, message.groups, message.im, message.mpim, member_joined_channel, channel_left and group_left. Under App Home, allow messages to the app.",
			"Install the app and copy the Bot User OAuth Token. Then invite the bot to a channel with /invite.",
		}, "https://api.slack.com/apps"},
		{Discord, "Discord", []TokenInfo{{"bot", "Bot token", ""}}, []string{
			"Create an application, open its Bot page and turn on Message Content Intent. Copy the bot token.",
			"Under OAuth2, make an invitation link with the scope bot and the permissions View Channels, Send Messages, Send Messages in Threads, Attach Files and Read Message History. Open it to add the bot to your server.",
		}, "https://discord.com/developers/applications"},
	}
}

func tokenNames(service string) []string {
	out := []string{}
	for _, s := range Services() {
		if s.ID == service {
			for _, t := range s.Tokens {
				out = append(out, t.ID)
			}
		}
	}
	return out
}

func NewAdapter(service string, secrets map[string]string) (Adapter, error) {
	for _, name := range tokenNames(service) {
		if secrets[name] == "" {
			return nil, errors.New("a token is missing; save it again")
		}
	}
	switch service {
	case Telegram:
		return &telegramAdapter{api: telegram.Client{Token: secrets["bot"]}, album: 1500 * time.Millisecond}, nil
	case Slack:
		return &slackAdapter{api: slack.Client{Token: secrets["bot"], AppToken: secrets["app"]}}, nil
	case Discord:
		return &discordAdapter{api: discord.Client{Token: secrets["bot"]}}, nil
	}
	return nil, errors.New("unknown service")
}

// Telegram

type telegramAdapter struct {
	api   telegram.Client
	me    telegram.User
	album time.Duration
}

func (a *telegramAdapter) Limits() Limits {
	return Limits{Text: telegram.MaxText, File: telegram.MaxDownload, Style: "Telegram shows your text as it is, so write plain text without Markdown."}
}

func telegramError(err error) error {
	var rejected *telegram.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, telegram.ErrTooLarge):
		return &Failure{Message: err.Error(), Permanent: true}
	case errors.As(err, &rejected):
		f := &Failure{Message: rejected.Error(), RetryAfter: rejected.RetryAfter}
		switch rejected.Code {
		case 401, 404:
			f.Message, f.Account = "Telegram does not accept this bot token.", true
		case 409:
			f.Message, f.Account = "Another program is reading this bot's messages. Stop it, or create a new bot.", true
		case 429:
		default:
			f.Permanent = rejected.Code < 500 && rejected.MigratedTo == 0
		}
		return f
	}
	return err
}

func (a *telegramAdapter) Connect(ctx context.Context) (Identity, error) {
	me, err := a.api.Me(ctx)
	if err != nil {
		return Identity{}, telegramError(err)
	}
	a.me = me
	id := Identity{ID: strconv.FormatInt(me.ID, 10), Username: "@" + me.Username}
	if !me.CanReadAllGroupMessages {
		id.Warning = "telegram_privacy_mode"
	}
	return id, nil
}

func (a *telegramAdapter) Run(ctx context.Context, sink Sink) error {
	saved, err := sink.Cursor("offset")
	if err != nil {
		return err
	}
	offset, _ := strconv.ParseInt(saved, 10, 64)
	for {
		updates, err := a.api.Updates(ctx, offset, true)
		if err == nil {
			updates, err = a.whole(ctx, offset, updates)
		}
		if err != nil {
			return telegramError(err)
		}
		for i := 0; i < len(updates); {
			next := i + 1
			for next < len(updates) && sameAlbum(updates[i], updates[next]) {
				next++
			}
			for _, in := range a.convert(updates[i:next]) {
				if err := sink.Receive(ctx, in); err != nil {
					return err
				}
			}
			i = next
			offset = updates[next-1].ID + 1
			if err := sink.SetCursor("offset", strconv.FormatInt(offset, 10)); err != nil {
				return err
			}
		}
	}
}

func sameAlbum(a, b telegram.Update) bool {
	return a.Message != nil && b.Message != nil && a.Message.MediaGroupID != "" && a.Message.MediaGroupID == b.Message.MediaGroupID && a.Message.Chat.ID == b.Message.Chat.ID
}

// whole waits for the rest of an album. Telegram sends each picture as its own
// message and only one has the text. Unconfirmed updates are returned again.
func (a *telegramAdapter) whole(ctx context.Context, offset int64, updates []telegram.Update) ([]telegram.Update, error) {
	for len(updates) > 0 && len(updates) < 100 {
		if m := updates[len(updates)-1].Message; m == nil || m.MediaGroupID == "" {
			break
		}
		if !sleep(ctx, a.album) {
			return nil, ctx.Err()
		}
		more, err := a.api.Updates(ctx, offset, false)
		if err != nil {
			return nil, err
		}
		if len(more) <= len(updates) {
			break
		}
		updates = more
	}
	return updates, nil
}

func telegramChat(c telegram.Chat) Chat {
	return Chat{ID: strconv.FormatInt(c.ID, 10), Name: c.Title, Topic: c.Description, Private: c.Type == "private"}
}

func telegramPerson(u telegram.User) Person {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		name = u.Username
	}
	return Person{ID: strconv.FormatInt(u.ID, 10), Name: name, Bot: u.IsBot}
}

func absent(status string) bool { return status == "left" || status == "kicked" }

func (a *telegramAdapter) convert(updates []telegram.Update) []Incoming {
	first := updates[0]
	if m := first.Membership; m != nil {
		if m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
			return nil
		}
		// New rights in the same group arrive here too; they are not a visit.
		in := Incoming{Chat: telegramChat(m.Chat), From: telegramPerson(m.From), Left: absent(m.New.Status)}
		in.Joined = !in.Left && (m.Old.Status == "" || absent(m.Old.Status))
		if !in.Joined && !in.Left {
			return nil
		}
		return []Incoming{in}
	}
	if p := first.Callback; p != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = a.api.AnswerCallback(ctx, p.ID, "")
		}()
		choice, err := strconv.Atoi(p.Data)
		if err != nil || p.Message == nil {
			return nil
		}
		return []Incoming{{ID: "press:" + p.ID, Chat: telegramChat(p.Message.Chat), From: telegramPerson(p.From), ReplyTo: strconv.FormatInt(p.Message.ID, 10), Choice: &choice}}
	}
	m := first.Message
	if m == nil {
		return nil
	}
	if m.MigratedTo != 0 {
		return []Incoming{{Chat: telegramChat(m.Chat), MovedTo: strconv.FormatInt(m.MigratedTo, 10)}}
	}
	// Posts of linked channels and anonymous administrators have no person.
	if m.From == nil || m.SenderChat != nil || m.From.ID == a.me.ID {
		return nil
	}
	in := Incoming{ID: strconv.FormatInt(m.ID, 10), Chat: telegramChat(m.Chat), From: telegramPerson(*m.From), At: time.Unix(m.Date, 0)}
	if m.IsTopicMessage {
		in.Thread = strconv.FormatInt(m.ThreadID, 10)
	}
	for _, update := range updates {
		in.Text = strings.TrimSpace(in.Text + "\n" + update.Message.Text + update.Message.Caption)
		if file, name, ok := telegramFile(*update.Message); ok {
			id := file.ID
			in.Files = append(in.Files, File{Name: name, MediaType: file.MIMEType, Size: file.Size, Fetch: func(ctx context.Context) ([]byte, error) {
				data, err := a.api.Download(ctx, id)
				return data, telegramError(err)
			}})
		}
	}
	mention := regexp.MustCompile(`(?i)@` + regexp.QuoteMeta(a.me.Username) + `\b`)
	in.ToMe = a.me.Username != "" && mention.MatchString(in.Text)
	if r := m.ReplyTo; r != nil && r.From != nil {
		in.ReplyTo = strconv.FormatInt(r.ID, 10)
		in.ToMe = in.ToMe || r.From.ID == a.me.ID
		in.QuoteName, in.Quote = telegramPerson(*r.From).Name, r.Text+r.Caption
	}
	return []Incoming{in}
}

func telegramFile(m telegram.Message) (telegram.File, string, bool) {
	named := func(f *telegram.File, name string) (telegram.File, string, bool) {
		if f.Name != "" {
			name = f.Name
		}
		return *f, name, true
	}
	switch {
	case len(m.Photo) > 0:
		return named(&m.Photo[len(m.Photo)-1], "photo.jpg")
	case m.Document != nil:
		return named(m.Document, "file")
	case m.Voice != nil:
		return named(m.Voice, "voice.ogg")
	case m.Audio != nil:
		return named(m.Audio, "audio.mp3")
	case m.Video != nil:
		return named(m.Video, "video.mp4")
	}
	return telegram.File{}, "", false
}

func telegramTarget(chat, thread, reply string) (telegram.Target, error) {
	var to telegram.Target
	var err error
	if to.Chat, err = strconv.ParseInt(chat, 10, 64); err != nil {
		return to, &Failure{Message: "invalid chat", Permanent: true}
	}
	to.Thread, _ = strconv.ParseInt(thread, 10, 64)
	to.ReplyTo, _ = strconv.ParseInt(reply, 10, 64)
	return to, nil
}

func (a *telegramAdapter) Send(ctx context.Context, out Outgoing) (string, error) {
	to, err := telegramTarget(out.Chat, out.Thread, out.ReplyTo)
	if err != nil {
		return "", err
	}
	var id int64
	if out.FileName == "" {
		id, err = a.api.Send(ctx, to, out.Text, out.Choices)
	} else {
		photo := picture(http.DetectContentType(out.File)) && len(out.File) <= telegram.MaxPhoto
		id, err = a.api.SendFile(ctx, to, photo, out.FileName, out.File, clip(out.Text, 900))
		var rejected *telegram.Error
		if photo && errors.As(err, &rejected) && rejected.Code == http.StatusBadRequest && rejected.MigratedTo == 0 {
			// Some pictures have dimensions that Telegram only takes as files.
			id, err = a.api.SendFile(ctx, to, false, out.FileName, out.File, clip(out.Text, 900))
		}
	}
	return strconv.FormatInt(id, 10), telegramError(err)
}

func (a *telegramAdapter) Typing(ctx context.Context, chat, thread string) {
	if to, err := telegramTarget(chat, thread, ""); err == nil {
		_ = a.api.Typing(ctx, to)
	}
}

// Slack

type slackAdapter struct {
	api   slack.Client
	me    slack.Identity
	mu    sync.Mutex
	users map[string]slack.User
	chats map[string]slack.Conversation
}

func (a *slackAdapter) Limits() Limits {
	return Limits{Text: slack.MaxText, File: slack.MaxFile, Threads: true, Style: "Simple Markdown works. In channels, your answer goes into the thread of the message it answers."}
}

func slackError(err error) error {
	var rejected *slack.Error
	if !errors.As(err, &rejected) {
		return err
	}
	f := &Failure{Message: rejected.Error(), RetryAfter: rejected.RetryAfter}
	code, needed, _ := strings.Cut(rejected.Code, " ")
	switch code {
	case "ratelimited", "internal_error", "fatal_error", "service_unavailable", "request_timeout", "unexpected_response", "upload_failed":
	case "invalid_auth", "not_authed", "account_inactive", "token_revoked", "token_expired", "not_allowed_token_type":
		f.Message, f.Account = "Slack does not accept these tokens ("+code+"). The bot token starts with xoxb- and the app-level token with xapp-.", true
	case "missing_scope":
		f.Message, f.Permanent, f.Account = "The Slack app is missing the permission "+needed+". Add it, reinstall the app and save the new token.", true, true
	default:
		f.Permanent = true
	}
	return f
}

func (a *slackAdapter) Connect(ctx context.Context) (Identity, error) {
	me, err := a.api.Auth(ctx)
	if err != nil {
		return Identity{}, slackError(err)
	}
	a.me, a.users, a.chats = me, map[string]slack.User{}, map[string]slack.Conversation{}
	return Identity{ID: me.UserID, Username: "@" + me.User, Workspace: me.Team}, nil
}

func (a *slackAdapter) Run(ctx context.Context, sink Sink) error {
	err := a.api.Listen(ctx, func() error { return a.missed(ctx, sink) }, func(e slack.Event) error {
		return a.receive(ctx, sink, e)
	}, func(p slack.Action) error {
		choice, err := strconv.Atoi(p.Actions[0].Value)
		if err != nil {
			return nil
		}
		thread := p.Container.ThreadTS
		if thread == p.Container.MessageTS {
			thread = ""
		}
		chat, err := a.chat(ctx, p.Channel.ID, "")
		if err != nil {
			return err
		}
		return sink.Receive(ctx, Incoming{ID: "press:" + p.Container.MessageTS, Chat: chat, Thread: thread, From: a.person(ctx, p.User.ID, ""), ReplyTo: p.Container.MessageTS, Choice: &choice})
	})
	return slackError(err)
}

// patiently waits when a service asks for that. Starting the whole catch-up again
// instead could meet the same limit every time and never reach new messages.
func patiently[T any](ctx context.Context, explain func(error) error, read func() (T, error)) (T, error) {
	for {
		out, err := read()
		var failure *Failure
		if err == nil || !errors.As(explain(err), &failure) || failure.RetryAfter <= 0 || !sleep(ctx, failure.RetryAfter) {
			return out, err
		}
	}
}

// missed reads what was written while Kami was offline. Slack stops repeating
// events after a while, and a stopped Host cannot receive them.
func (a *slackAdapter) missed(ctx context.Context, sink Sink) error {
	chats, err := sink.Chats()
	if err != nil {
		return err
	}
	for id, last := range chats {
		if last == "" {
			continue
		}
		rows, err := patiently(ctx, slackError, func() ([]slack.Event, error) { return a.api.History(ctx, id, last) })
		if err != nil {
			var failure *Failure
			if errors.As(slackError(err), &failure) && failure.Permanent {
				continue // Kami is no longer in this channel.
			}
			return err
		}
		for _, e := range rows {
			e.Type, e.Channel = "message", id
			if err := a.receive(ctx, sink, e); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *slackAdapter) chat(ctx context.Context, id, kind string) (Chat, error) {
	a.mu.Lock()
	c, ok := a.chats[id]
	a.mu.Unlock()
	if !ok {
		var err error
		if c, err = a.api.ConversationInfo(ctx, id); err != nil {
			var failure *Failure
			if !errors.As(slackError(err), &failure) || !failure.Permanent {
				return Chat{}, err
			}
			c = slack.Conversation{ID: id, IsIM: kind == "im" || strings.HasPrefix(id, "D")}
		}
		a.mu.Lock()
		a.chats[id] = c
		a.mu.Unlock()
	}
	out := Chat{ID: id, Name: c.Name, Topic: slackText(c.Topic.Value, nil), Private: c.IsIM}
	if out.Name != "" && !out.Private {
		out.Name = "#" + out.Name
	}
	return out, nil
}

func (a *slackAdapter) user(ctx context.Context, id string) slack.User {
	a.mu.Lock()
	u, ok := a.users[id]
	a.mu.Unlock()
	if ok || id == "" {
		return u
	}
	u, err := a.api.UserInfo(ctx, id)
	if err != nil {
		return slack.User{ID: id, Name: id} // Asked again for the next message.
	}
	a.mu.Lock()
	a.users[id] = u
	a.mu.Unlock()
	return u
}

func (a *slackAdapter) person(ctx context.Context, id, fallback string) Person {
	u := a.user(ctx, id)
	for _, name := range []string{u.Profile.DisplayName, u.RealName, u.Name, fallback} {
		if name != "" {
			return Person{ID: id, Name: name, Bot: u.IsBot}
		}
	}
	return Person{ID: id, Name: id, Bot: u.IsBot}
}

func (a *slackAdapter) receive(ctx context.Context, sink Sink, e slack.Event) error {
	switch e.Type {
	case "member_joined_channel":
		if e.User != a.me.UserID {
			return nil
		}
		chat, err := a.chat(ctx, e.Channel, "")
		if err != nil {
			return err
		}
		return sink.Receive(ctx, Incoming{Chat: chat, Joined: true})
	case "channel_left", "group_left":
		chat, err := a.chat(ctx, e.Channel, "")
		if err != nil {
			return err
		}
		return sink.Receive(ctx, Incoming{Chat: chat, Left: true})
	case "message", "app_mention":
	default:
		return nil
	}
	if e.Subtype != "" && e.Subtype != "file_share" && e.Subtype != "thread_broadcast" && e.Subtype != "bot_message" && e.Subtype != "me_message" {
		return nil // Edits, deletions and notices.
	}
	if e.User == a.me.UserID || e.BotID != "" && e.BotID == a.me.BotID {
		return nil
	}
	chat, err := a.chat(ctx, e.Channel, e.ChannelType)
	if err != nil {
		return err
	}
	in := Incoming{ID: e.TS, Chat: chat, From: a.person(ctx, e.User, e.Username), At: slackTime(e.TS)}
	if e.BotID != "" {
		in.From.Bot = true
		if in.From.ID == "" {
			in.From.ID = e.BotID
		}
	}
	in.ToMe = strings.Contains(e.Text, "<@"+a.me.UserID)
	in.Text = slackText(e.Text, func(id string) string { return a.person(ctx, id, "").Name })
	if e.ThreadTS != "" && e.ThreadTS != e.TS {
		in.Thread, in.ReplyTo = e.ThreadTS, e.ThreadTS
	}
	if in.ReplyThread = in.Thread; in.ReplyThread == "" && !chat.Private {
		in.ReplyThread = e.TS
	}
	for _, f := range e.Files {
		address := f.URL
		in.Files = append(in.Files, File{Name: f.Name, MediaType: f.MIMEType, Size: f.Size, Fetch: func(ctx context.Context) ([]byte, error) {
			data, err := a.api.Download(ctx, address)
			return data, slackError(err)
		}})
	}
	return sink.Receive(ctx, in)
}

func slackTime(ts string) time.Time {
	seconds, err := strconv.ParseFloat(ts, 64)
	if err != nil {
		return clock.Now()
	}
	return time.UnixMilli(int64(seconds * 1000))
}

var slackMarkup = regexp.MustCompile(`<([^<>]+)>`)

// slackText turns Slack's markup into what people see.
func slackText(text string, name func(string) string) string {
	text = slackMarkup.ReplaceAllStringFunc(text, func(match string) string {
		target, label, labelled := strings.Cut(match[1:len(match)-1], "|")
		switch {
		case strings.HasPrefix(target, "@"):
			if name != nil {
				return "@" + name(target[1:])
			}
			return target
		case strings.HasPrefix(target, "#"):
			if labelled && label != "" {
				return "#" + label
			}
			return target
		case strings.HasPrefix(target, "!"):
			if labelled {
				return label
			}
			return "@" + target[1:]
		case labelled && label != target:
			return label + " (" + target + ")"
		}
		return target
	})
	return html.UnescapeString(text)
}

func (a *slackAdapter) Send(ctx context.Context, out Outgoing) (string, error) {
	// Never let an answer notify the whole channel.
	text := strings.ReplaceAll(out.Text, "<!", "< !")
	if out.FileName != "" {
		return "", slackError(a.api.Upload(ctx, out.Chat, out.Thread, out.FileName, out.File, text))
	}
	ts, err := a.api.Post(ctx, out.Chat, out.Thread, text, out.Choices)
	return ts, slackError(err)
}

func (a *slackAdapter) Typing(context.Context, string, string) {}

// Discord

type discordAdapter struct {
	api    discord.Client
	me     discord.User
	mu     sync.Mutex
	chats  map[string]discord.Channel
	guilds map[string]string
}

func (a *discordAdapter) Limits() Limits {
	return Limits{Text: discord.MaxText, File: discord.MaxFile, Threads: true, Everywhere: true, Style: "Simple Markdown works. Keep answers under 2,000 characters where you can."}
}

func discordError(err error) error {
	var rejected *discord.Error
	var closed *discord.Closed
	switch {
	case errors.As(err, &closed):
		return &Failure{Message: closed.Error(), Account: closed.Code == 4004 || closed.Code == 4013 || closed.Code == 4014}
	case errors.As(err, &rejected):
		f := &Failure{Message: rejected.Error(), RetryAfter: rejected.RetryAfter, Permanent: rejected.Status < 500 && rejected.Status != 429 && rejected.Status != 408}
		if rejected.Status == 401 {
			f.Message, f.Permanent, f.Account = "Discord does not accept this bot token.", false, true
		}
		return f
	}
	return err
}

func (a *discordAdapter) Connect(ctx context.Context) (Identity, error) {
	me, err := a.api.Me(ctx)
	if err != nil {
		return Identity{}, discordError(err)
	}
	a.me, a.chats, a.guilds = me, map[string]discord.Channel{}, map[string]string{}
	return Identity{ID: me.ID, Username: "@" + me.Username}, nil
}

func (a *discordAdapter) remember(c discord.Channel) {
	a.mu.Lock()
	a.chats[c.ID] = c
	a.mu.Unlock()
}

func (a *discordAdapter) channel(ctx context.Context, id string) (discord.Channel, error) {
	a.mu.Lock()
	c, ok := a.chats[id]
	a.mu.Unlock()
	if ok {
		return c, nil
	}
	c, err := a.api.Channel(ctx, id)
	if err == nil {
		a.remember(c)
	}
	return c, err
}

// place maps a Discord channel or thread to a chat and a thread in it.
func (a *discordAdapter) place(ctx context.Context, id, guild string) (Chat, string, error) {
	if guild == "" {
		return Chat{ID: id, Private: true}, "", nil
	}
	c, err := a.channel(ctx, id)
	thread := ""
	if err == nil && c.Thread() && c.ParentID != "" {
		thread = id
		c, err = a.channel(ctx, c.ParentID)
	}
	if err != nil {
		var failure *Failure
		if errors.As(discordError(err), &failure) && failure.Permanent {
			return Chat{ID: id}, "", nil
		}
		return Chat{}, "", err
	}
	a.mu.Lock()
	server := a.guilds[guild]
	a.mu.Unlock()
	name := "#" + c.Name
	if server != "" {
		name += " in " + server
	}
	return Chat{ID: c.ID, Name: name, Topic: c.Topic}, thread, nil
}

func (a *discordAdapter) Run(ctx context.Context, sink Sink) error {
	return discordError(a.api.Listen(ctx, discord.Handlers{
		Ready:   func(discord.User) error { return a.missed(ctx, sink) },
		Message: func(m discord.Message) error { return a.receive(ctx, sink, m) },
		Channel: a.remember,
		Guild: func(id, name string) {
			a.mu.Lock()
			a.guilds[id] = name
			a.mu.Unlock()
		},
		Press: func(p discord.Press) error {
			// Discord shows an error unless this arrives within three seconds.
			_ = a.api.Acknowledge(ctx, p)
			choice, err := strconv.Atoi(strings.TrimPrefix(p.Data.CustomID, "choice-"))
			user := p.User
			if p.Member != nil {
				user = &p.Member.User
			}
			if err != nil || user == nil || p.Message == nil {
				return nil
			}
			chat, thread, err := a.place(ctx, p.ChannelID, p.GuildID)
			if err != nil {
				return err
			}
			return sink.Receive(ctx, Incoming{ID: "press:" + p.ID, Chat: chat, Thread: thread, From: discordPerson(*user, ""), ReplyTo: p.Message.ID, Choice: &choice})
		},
	}))
}

// missed reads what was written while Kami was offline.
func (a *discordAdapter) missed(ctx context.Context, sink Sink) error {
	chats, err := sink.Chats()
	if err != nil {
		return err
	}
	for id, last := range chats {
		if last == "" {
			continue
		}
		c, err := a.channel(ctx, id)
		var rows []discord.Message
		if err == nil {
			rows, err = patiently(ctx, discordError, func() ([]discord.Message, error) { return a.api.After(ctx, id, last) })
		}
		if err != nil {
			var failure *Failure
			if errors.As(discordError(err), &failure) && failure.Permanent {
				continue // Kami can no longer read this channel.
			}
			return err
		}
		for _, m := range rows {
			m.GuildID = c.GuildID
			if err := a.receive(ctx, sink, m); err != nil {
				return err
			}
		}
	}
	return nil
}

func discordPerson(u discord.User, nick string) Person {
	name := u.Username
	if u.GlobalName != "" {
		name = u.GlobalName
	}
	if nick != "" {
		name = nick
	}
	return Person{ID: u.ID, Name: name, Bot: u.Bot}
}

func (a *discordAdapter) receive(ctx context.Context, sink Sink, m discord.Message) error {
	// Type 0 is a message and 19 a reply. The others are notices.
	if m.Author.ID == a.me.ID || m.Type != 0 && m.Type != 19 {
		return nil
	}
	chat, thread, err := a.place(ctx, m.ChannelID, m.GuildID)
	if err != nil {
		return err
	}
	nick := ""
	if m.Member != nil {
		nick = m.Member.Nick
	}
	in := Incoming{ID: m.ID, Chat: chat, Thread: thread, From: discordPerson(m.Author, nick), At: m.Timestamp, Text: m.Content}
	in.From.Bot = in.From.Bot || m.WebhookID != ""
	for _, u := range m.Mentions {
		in.ToMe = in.ToMe || u.ID == a.me.ID
		name := "@" + discordPerson(u, "").Name
		in.Text = strings.NewReplacer("<@"+u.ID+">", name, "<@!"+u.ID+">", name).Replace(in.Text)
	}
	if r := m.Referenced; r != nil {
		in.ReplyTo, in.QuoteName, in.Quote = r.ID, discordPerson(r.Author, "").Name, r.Content
		in.ToMe = in.ToMe || r.Author.ID == a.me.ID
	}
	for _, f := range m.Attachments {
		address := f.URL
		in.Files = append(in.Files, File{Name: f.Name, MediaType: f.MIMEType, Size: f.Size, Fetch: func(ctx context.Context) ([]byte, error) {
			data, err := a.api.Download(ctx, address)
			return data, discordError(err)
		}})
	}
	return sink.Receive(ctx, in)
}

func (a *discordAdapter) Send(ctx context.Context, out Outgoing) (string, error) {
	target := out.Chat
	if out.Thread != "" {
		target = out.Thread
	}
	id, err := a.api.Send(ctx, discord.Post{Channel: target, ReplyTo: out.ReplyTo, Text: out.Text, Choices: out.Choices, FileName: out.FileName, File: out.File, Key: out.Key})
	return id, discordError(err)
}

func (a *discordAdapter) Typing(ctx context.Context, chat, thread string) {
	if thread != "" {
		chat = thread
	}
	_ = a.api.Typing(ctx, chat)
}
