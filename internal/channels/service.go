package channels

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/clock"
	"kami/internal/approvals"
	"kami/internal/credentials"
)

// Attachments keeps files that people send.
type Attachments interface {
	Save(context.Context, enginebridge.ResourceUpload) (enginebridge.ResourceRef, error)
}

type Options struct {
	Path        string
	Credentials *credentials.Store
	Attachments Attachments
	// Open creates the channel's agent session, or resumes ref.
	Open func(ctx context.Context, channel Channel, ref *enginebridge.SessionRef, text enginebridge.SessionContext) (enginebridge.Session, error)
	// Forget removes everything the agent kept for a channel.
	Forget func(ctx context.Context, channelID string) error
	// NotifyMain passes a message to the owner's main chat. Repeating an ID is safe.
	NotifyMain func(ctx context.Context, id, text string) error
	// Approvals holds posts for the owner. Open registers what it needs there, so
	// call its Start afterwards.
	Approvals *approvals.Service
	// CheckTopic says why a channel cannot be put in one of the owner's topics.
	CheckTopic func(slug string) error
	// ReadFile returns a file that the agent presented.
	ReadFile func(path string, limit int64) ([]byte, error)
	// Adapter builds a service connection. Tests replace it.
	Adapter func(service string, secrets map[string]string) (Adapter, error)
	Log     *slog.Logger
	// Poll and Retry set the pace. Tests shorten them.
	Poll, Retry time.Duration
	// Settle waits for the rest of a thought that someone sends in pieces.
	Settle time.Duration
}

type Service struct {
	options Options
	store   *store
	ctx     context.Context
	cancel  context.CancelFunc
	wait    sync.WaitGroup

	mu      sync.Mutex
	links   map[string]*link
	workers map[string]*worker
	stops   map[string]bool
	// settings serializes changes to connections, and asking the questions to
	// the owner, so that no group is asked about twice.
	settings, asking sync.Mutex
}

type worker struct{ again bool }

// link is one running connection.
type link struct {
	service *Service
	id      string
	// adapter belongs to the link's own goroutines, which start after it is set.
	adapter Adapter
	cancel  context.CancelFunc
	done    chan struct{}
	outbox  chan struct{}

	mu       sync.Mutex
	limits   Limits
	status   string
	problem  string
	identity Identity
}

func Open(ctx context.Context, options Options) (*Service, error) {
	store, err := openStore(options.Path)
	if err != nil {
		return nil, err
	}
	if options.Log == nil {
		options.Log = slog.Default()
	}
	if options.Adapter == nil {
		options.Adapter = NewAdapter
	}
	if options.Poll == 0 {
		options.Poll = 300 * time.Millisecond
	}
	if options.Retry == 0 {
		options.Retry = 2 * time.Second
	}
	if options.Settle == 0 {
		options.Settle = 1500 * time.Millisecond
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{options: options, store: store, ctx: ctx, cancel: cancel, links: map[string]*link{}, workers: map[string]*worker{}, stops: map[string]bool{}}
	if options.Approvals != nil {
		options.Approvals.Register(postKind, s.postHeld)
	}
	return s, nil
}

// Start connects every enabled bot and continues interrupted work.
func (s *Service) Start() error {
	connections, err := s.store.connections()
	if err != nil {
		return err
	}
	channels, err := s.store.channels("")
	if err != nil {
		return err
	}
	for _, c := range connections {
		if c.Enabled {
			s.connect(c)
		}
	}
	for _, c := range channels {
		s.wake(c.ID)
	}
	return nil
}

func (s *Service) Close() error {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wait.Wait()
	return s.store.db.Close()
}

func secretRef(connection, name string) string {
	return "KAMI_CHANNEL_" + strings.ToUpper(strings.ReplaceAll(connection, "-", "")) + "_" + strings.ToUpper(name)
}

func (s *Service) secrets(c Connection) (map[string]string, error) {
	out := map[string]string{}
	for _, name := range tokenNames(c.Service) {
		value, err := s.options.Credentials.Resolve(secretRef(c.ID, name))
		if err != nil {
			return nil, err
		}
		if value != nil {
			out[name] = value.Value
		}
	}
	return out, nil
}

// connect replaces the running link of a connection.
func (s *Service) connect(c Connection) {
	s.disconnect(c.ID)
	l := &link{service: s, id: c.ID, done: make(chan struct{}), outbox: make(chan struct{}, 1), status: "connecting"}
	ctx, cancel := context.WithCancel(s.ctx)
	l.cancel = cancel
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		cancel()
		return
	}
	s.links[c.ID] = l
	s.wait.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wait.Done()
		defer close(l.done)
		defer cancel()
		l.run(ctx, c)
	}()
}

func (s *Service) disconnect(id string) {
	s.mu.Lock()
	l := s.links[id]
	delete(s.links, id)
	s.mu.Unlock()
	if l != nil {
		l.cancel()
		<-l.done
	}
}

func (s *Service) link(id string) *link {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.links[id]
}

// about returns who the bot is and what its service accepts.
func (l *link) about() (Identity, Limits) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.identity, l.limits
}

func (s *Service) limits(connection string) Limits {
	limits := Limits{}
	if l := s.link(connection); l != nil {
		_, limits = l.about()
	}
	if limits.Text == 0 {
		limits.Text = 2000
	}
	return limits
}

func (l *link) set(status string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.status, l.problem = status, ""
	if err != nil {
		l.problem = l.service.options.Credentials.Redact(err.Error())
	}
}

func (l *link) run(ctx context.Context, c Connection) {
	log := l.service.options.Log.With("service", c.Service, "connection", c.Name)
	secrets, err := l.service.secrets(c)
	if err == nil {
		l.adapter, err = l.service.options.Adapter(c.Service, secrets)
	}
	if err != nil {
		l.set("error", err)
		return
	}
	l.mu.Lock()
	l.limits = l.adapter.Limits()
	l.mu.Unlock()
	for attempt := 0; ctx.Err() == nil; attempt++ {
		started := time.Now()
		identity, err := l.adapter.Connect(ctx)
		if err == nil {
			l.mu.Lock()
			l.identity = identity
			l.mu.Unlock()
			l.set("connected", nil)
			log.Info("Channel connection is ready", "bot", identity.Username)
			l.service.askPending(c.ID)
			session, stop := context.WithCancel(ctx)
			var sending sync.WaitGroup
			sending.Go(func() { l.send(session, ctx) })
			err = l.adapter.Run(session, l)
			stop()
			sending.Wait()
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("the connection was closed")
		}
		if time.Since(started) > time.Minute {
			attempt = 0
		}
		delay := l.service.backoff(err, attempt)
		status := "reconnecting"
		var failure *Failure
		if errors.As(err, &failure) && failure.Account {
			// Nothing but a changed token or setup helps, so ask rarely.
			status, delay = "error", max(delay, 5*time.Minute)
		}
		l.set(status, err)
		log.Warn("Channel connection failed; trying again", "error", l.service.options.Credentials.Redact(err.Error()), "wait", delay)
		if !sleep(ctx, delay) {
			return
		}
	}
}

func (s *Service) backoff(err error, attempt int) time.Duration {
	var failure *Failure
	if errors.As(err, &failure) && failure.RetryAfter > 0 {
		return failure.RetryAfter
	}
	return min(s.options.Retry<<min(attempt, 6), 2*time.Minute)
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (l *link) Chats() (map[string]string, error) { return l.service.store.lastExternal(l.id) }
func (l *link) Cursor(key string) (string, error) {
	return l.service.store.cursor(l.id, "adapter:"+key)
}
func (l *link) SetCursor(key, value string) error {
	return l.service.store.setCursor(l.id, "adapter:"+key, value)
}
func (l *link) Receive(ctx context.Context, in Incoming) error { return l.service.receive(ctx, l, in) }

func newPairCode() string {
	var raw [10]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return base32.StdEncoding.EncodeToString(raw[:])
}

// pairs reports whether a private message carries the owner's code.
func pairs(c Connection, text string) bool {
	fields := strings.Fields(text)
	return c.PairCode != "" && len(fields) == 2 && (strings.EqualFold(fields[0], "/start") || strings.EqualFold(strings.TrimPrefix(fields[0], "/"), "pair")) &&
		subtle.ConstantTimeCompare([]byte(strings.ToUpper(fields[1])), []byte(c.PairCode)) == 1
}

func cleanName(name, fallback string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name, "")))
	if name == "" {
		return fallback
	}
	return clip(name, 80)
}

func clip(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}

func (s *Service) receive(ctx context.Context, l *link, in Incoming) error {
	c, err := s.store.connection(l.id)
	if err != nil {
		return err
	}
	in.From.Name = cleanName(in.From.Name, "Someone")
	if in.MovedTo != "" {
		return s.move(c, in.Chat.ID, in.MovedTo)
	}
	owner := c.OwnerID != "" && in.From.ID == c.OwnerID && !in.From.Bot
	if in.Chat.Private {
		if in.From.Bot {
			return nil
		}
		if !owner && pairs(c, in.Text) {
			return s.pair(c, in)
		}
		if !owner && !c.Guests {
			return s.turnAway(ctx, l, c, in)
		}
	}
	if s.limits(l.id).Everywhere && !in.Chat.Private && !in.ToMe && !in.Joined {
		if _, err := s.store.channelFor(c.ID, in.Chat.ID); errors.Is(err, ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
	}
	ch, err := s.ensure(c, in, owner)
	if err != nil {
		return err
	}
	if in.Left {
		_, err = s.store.updateChannel(ch.ID, func(_ *sql.Tx, c *Channel) error {
			if c.Status != Muted {
				c.Status, c.Left = Muted, true
			}
			return nil
		})
		return err
	}
	if ch.Kind == group && ch.Status == Pending && ch.AskedAt.IsZero() {
		s.ask(c, ch)
	}
	// Before anything else: a waiting question would take it for an answer.
	if owner && in.Choice == nil && strings.EqualFold(strings.TrimSpace(in.Text), "/stop") {
		return s.stop(ch)
	}
	if in.Choice != nil || in.ReplyTo != "" && owner || owner && ch.Kind == private {
		if handled, err := s.answer(ctx, ch, in, owner); handled || err != nil {
			return err
		}
	}
	if in.Choice != nil || in.ID == "" {
		return nil
	}
	if len(in.Files) > 0 {
		// Services repeat events; the files of a known message are already here.
		if known, err := s.store.has(ch.ID, in.ID); known || err != nil {
			return err
		}
	}
	addressed, err := s.addressed(l, &ch, in, owner)
	if err != nil {
		return err
	}
	m := Message{ID: uuid.NewString(), External: in.ID, Thread: in.Thread, SenderID: in.From.ID, SenderName: in.From.Name, Role: roleMember,
		Text: clip(strings.TrimSpace(strings.ToValidUTF8(in.Text, "")), 16000), At: in.At, replyThread: in.ReplyThread, addressed: addressed}
	if m.replyThread == "" {
		m.replyThread = in.Thread
	}
	if m.At.IsZero() {
		m.At = clock.Now()
	}
	switch {
	case in.From.Bot:
		m.Role = roleBot
	case owner:
		m.Role = roleOwner
	}
	if in.Quote != "" {
		m.Text = "(replying to " + cleanName(in.QuoteName, "someone") + ": \"" + clip(strings.Join(strings.Fields(in.Quote), " "), 300) + "\")\n" + m.Text
	}
	for _, file := range in.Files {
		note, ref, err := s.keep(ctx, l, file, addressed)
		if err != nil {
			return err
		}
		if ref != nil {
			m.Files = append(m.Files, *ref)
		} else {
			m.Text = strings.TrimSpace(m.Text + "\n" + note)
		}
	}
	if m.Text == "" && len(m.Files) == 0 {
		return nil
	}
	added := false
	err = s.store.tx(func(tx *sql.Tx) (err error) { added, err = addMessage(tx, ch.ID, m, false, nil); return err })
	if err == nil && added && addressed {
		s.wake(ch.ID)
	}
	return err
}

// stop ends the work on what was written so far. Without any, there is nothing
// to stop, and the next message must still get its answer.
func (s *Service) stop(ch Channel) error {
	if ch.run == nil {
		rows, err := s.store.unknown(ch.ID)
		if err != nil || !slices.ContainsFunc(rows, func(m Message) bool { return m.addressed }) {
			return err
		}
	}
	s.mu.Lock()
	s.stops[ch.ID] = true
	s.mu.Unlock()
	return nil
}

// addressed decides whether the agent gets a turn. Bots never start one, so two
// of them cannot keep each other talking.
func (s *Service) addressed(l *link, ch *Channel, in Incoming, owner bool) (bool, error) {
	if in.From.Bot || ch.Status == Muted {
		return false, nil
	}
	if ch.Kind == private {
		return true, nil
	}
	wants := in.ToMe
	if !wants && s.limits(l.id).Threads && in.Thread != "" {
		var err error
		if wants, err = s.store.spokeIn(ch.ID, in.Thread); err != nil {
			return false, err
		}
	}
	if ch.Status == Pending {
		if wants && !owner && !ch.greeted {
			c, err := s.store.connection(ch.ConnectionID)
			if err != nil {
				return false, err
			}
			thread := in.ReplyThread
			if thread == "" {
				thread = in.Thread
			}
			_, err = s.store.updateChannel(ch.ID, func(tx *sql.Tx, current *Channel) error {
				current.greeted = true
				return enqueue(tx, ch.ConnectionID, ch.ID, outgoing{id: uuid.NewString(), Thread: thread, ReplyTo: in.ID, Notice: true,
					Text: "Hi, I'm " + c.Name + ", " + possessive(c) + " assistant. I'm waiting to hear what I should help with here, so I can't answer yet."})
			})
			if err != nil {
				return false, err
			}
			s.flush(ch.ConnectionID)
		}
		return wants && owner, nil
	}
	switch ch.Reply {
	case All:
		return true, nil
	case OwnerOnly:
		return wants && owner, nil
	}
	return wants, nil
}

func possessive(c Connection) string {
	if c.OwnerName == "" {
		return "the account owner's"
	}
	return c.OwnerName + "'s"
}

func (s *Service) keep(ctx context.Context, l *link, file File, addressed bool) (string, *enginebridge.ResourceRef, error) {
	name := cleanName(file.Name, "file")
	if !addressed {
		return "[Shared a file: " + name + "]", nil, nil
	}
	if file.Size > s.limits(l.id).File {
		return "[Shared a file that is too large to read: " + name + "]", nil, nil
	}
	var data []byte
	for attempt := 0; ; attempt++ {
		var err error
		data, err = file.Fetch(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		var failure *Failure
		if attempt == 3 || errors.As(err, &failure) && failure.Permanent {
			s.options.Log.Warn("Could not read a shared file", "error", s.options.Credentials.Redact(err.Error()))
			return "[Shared a file that could not be read: " + name + "]", nil, nil
		}
		if !sleep(ctx, s.backoff(err, attempt)) {
			return "", nil, ctx.Err()
		}
	}
	mediaType := http.DetectContentType(data)
	if !picture(mediaType) {
		if mediaType = file.MediaType; mediaType == "" || picture(mediaType) {
			mediaType = "application/octet-stream"
		}
	}
	ref, err := s.options.Attachments.Save(ctx, enginebridge.ResourceUpload{Name: name, MediaType: mediaType, Reader: bytes.NewReader(data)})
	if err != nil {
		if enginebridge.Code(err) == "invalid_input" || enginebridge.Code(err) == "input_too_large" {
			return "[Shared a file that could not be read: " + name + "]", nil, nil
		}
		return "", nil, err
	}
	return "", &ref, nil
}

func picture(mediaType string) bool {
	return slices.Contains([]string{"image/png", "image/jpeg", "image/webp", "image/gif"}, mediaType)
}

// ensure returns the channel for a chat. An unknown group starts as pending.
func (s *Service) ensure(c Connection, in Incoming, owner bool) (Channel, error) {
	ch, err := s.store.channelFor(c.ID, in.Chat.ID)
	name := clip(strings.TrimSpace(in.Chat.Name), 200)
	if in.Chat.Private {
		name = in.From.Name
	}
	about := clip(strings.TrimSpace(in.Chat.Topic), 1000)
	if errors.Is(err, ErrNotFound) {
		ch = Channel{ID: uuid.NewString(), ConnectionID: c.ID, Chat: in.Chat.ID, Kind: group, Name: name, About: about, Status: Pending, Reply: Mentions, Grants: Grants{Connectors: []string{}}, CreatedAt: clock.Now().UTC()}
		if ch.Name == "" {
			ch.Name = "Unnamed chat"
		}
		if in.Chat.Private {
			ch.Kind, ch.Status, ch.Reply, ch.Owner = private, Active, All, owner
		}
		return ch, saveChannel(s.store.db, ch)
	}
	if err != nil {
		return ch, err
	}
	rejoined := in.Joined && ch.Status == Muted && ch.Left // The owner's own mute stays.
	if name != "" && name != ch.Name || about != "" && about != ch.About || rejoined {
		return s.store.updateChannel(ch.ID, func(_ *sql.Tx, c *Channel) error {
			if name != "" {
				c.Name = name
			}
			if about != "" {
				c.About = about
			}
			if rejoined {
				// The owner's earlier instructions still stand.
				if c.Status, c.Left = Active, false; c.Instructions == "" {
					c.Status, c.AskedAt = Pending, time.Time{}
				}
			}
			return nil
		})
	}
	return ch, nil
}

func (s *Service) move(c Connection, from, to string) error {
	ch, err := s.store.channelFor(c.ID, from)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.store.channelFor(c.ID, to); err == nil {
		return nil // A message from the new chat arrived first.
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	_, err = s.store.updateChannel(ch.ID, func(_ *sql.Tx, c *Channel) error { c.Chat = to; return nil })
	return err
}

func (s *Service) turnAway(ctx context.Context, l *link, c Connection, in Incoming) error {
	key := "turned-away:" + in.Chat.ID
	if seen, err := s.store.cursor(c.ID, key); err != nil || seen != "" && c.OwnerID != "" {
		return err
	}
	text := "Hi, I'm " + c.Name + ". I only talk privately with my owner."
	if c.OwnerID == "" {
		text = "Hi, I'm " + c.Name + ". If I'm yours, send me the pairing code from Channels in Kami, like this: pair CODE"
	}
	if _, err := l.adapter.Send(ctx, Outgoing{Chat: in.Chat.ID, Text: text, Key: uuid.NewString()}); err != nil && ctx.Err() == nil {
		s.options.Log.Warn("Could not send a notice", "error", s.options.Credentials.Redact(err.Error()))
	}
	return s.store.setCursor(c.ID, key, "1")
}

// pair records the owner's account on this service and opens their chat.
func (s *Service) pair(c Connection, in Incoming) error {
	s.settings.Lock()
	defer s.settings.Unlock()
	c, err := s.store.connection(c.ID)
	if err != nil {
		return err
	}
	if !pairs(c, in.Text) {
		return nil
	}
	c.OwnerID, c.OwnerName, c.PairCode = in.From.ID, in.From.Name, ""
	if err := s.store.saveConnection(c); err != nil {
		return err
	}
	ch, err := s.ensure(c, in, true)
	if err != nil {
		return err
	}
	_, err = s.store.updateChannel(ch.ID, func(tx *sql.Tx, ch *Channel) error {
		// This chat now has the owner's access, so it begins a new session.
		ch.Owner, ch.Status, ch.reset = true, Active, true
		return enqueue(tx, c.ID, ch.ID, outgoing{id: uuid.NewString(), Notice: true, Text: "You're connected, " + c.OwnerName + ". You can talk to me here as you do in Kami. When someone adds me to a group, I'll ask you here what you want me to do in it."})
	})
	if err != nil {
		return err
	}
	s.flush(c.ID)
	s.askPending("")
	return nil
}

// ownerChat finds where the owner can be reached, preferring one connection.
func (s *Service) ownerChat(connection string) (*Channel, error) {
	channels, err := s.store.channels("")
	if err != nil {
		return nil, err
	}
	var other *Channel
	for i, ch := range channels {
		if ch.Owner && ch.Kind == private {
			if ch.ConnectionID == connection {
				return &channels[i], nil
			}
			if l := s.link(ch.ConnectionID); l != nil && other == nil {
				other = &channels[i]
			}
		}
	}
	return other, nil
}

// askPending repeats the question for groups whose owner has not been reached.
func (s *Service) askPending(connection string) {
	channels, err := s.store.channels(connection)
	if err != nil {
		return
	}
	for _, ch := range channels {
		if ch.Kind == group && ch.Status == Pending && ch.AskedAt.IsZero() {
			if c, err := s.store.connection(ch.ConnectionID); err == nil {
				s.ask(c, ch)
			}
		}
	}
}

// ask asks the owner privately what Kami should do in a group.
func (s *Service) ask(c Connection, ch Channel) {
	s.asking.Lock()
	defer s.asking.Unlock()
	if current, err := s.store.channel(ch.ID); err != nil || !current.AskedAt.IsZero() {
		return
	}
	where := fmt.Sprintf("%q on %s", ch.Name, serviceName(c.Service))
	question := "I was added to " + where + ". What do you want me to do there? For example: answer questions about a project, take notes, or just follow along. Until you tell me, I'll stay quiet there and only answer you."
	target, err := s.ownerChat(c.ID)
	if err == nil && target != nil {
		_, err = s.store.updateChannel(ch.ID, func(tx *sql.Tx, ch *Channel) error {
			ch.AskedAt = clock.Now().UTC()
			return enqueue(tx, target.ConnectionID, target.ID, outgoing{id: uuid.NewString(), Notice: true, Text: question})
		})
		s.flush(target.ConnectionID)
	} else if err == nil {
		if s.options.NotifyMain == nil {
			return
		}
		if err = s.options.NotifyMain(s.ctx, uuid.NewString(), "[Channels] "+c.Name+" was added to the group "+where+" (channel "+ch.ID+"), where other people take part, and has no instructions for it yet. Ask the user what they want you to do there. When they answer, save it with the channels tool."); err == nil {
			_, err = s.store.updateChannel(ch.ID, func(_ *sql.Tx, ch *Channel) error { ch.AskedAt = clock.Now().UTC(); return nil })
		}
	}
	if err != nil && s.ctx.Err() == nil {
		s.options.Log.Warn("Could not ask the owner about a new channel; it stays pending", "error", err)
	}
}

func serviceName(service string) string { return strings.ToUpper(service[:1]) + service[1:] }

func (s *Service) flush(connection string) {
	if l := s.link(connection); l != nil {
		select {
		case l.outbox <- struct{}{}:
		default:
		}
	}
}

// send delivers the outbox in order. One failing chat does not hold up others.
// A message on its way when the connection renews is finished, not sent again;
// when the whole link closes it has a few seconds left.
func (l *link) send(ctx, link context.Context) {
	s := l.service
	failures := map[string]int{}
	held := map[string]time.Time{}
	for ctx.Err() == nil {
		rows, err := s.store.outbox(l.id)
		if err != nil {
			s.options.Log.Error("Could not read waiting messages", "error", err)
		}
		next := time.Minute
		blocked := map[string]bool{}
		for _, row := range rows {
			if until := time.Until(held[row.channel]); until > 0 {
				blocked[row.channel] = true
				next = min(next, until)
			}
			if blocked[row.channel] {
				continue
			}
			sending, cancel := context.WithTimeout(context.WithoutCancel(link), 5*time.Minute)
			release := context.AfterFunc(link, func() { time.AfterFunc(5*time.Second, cancel) })
			err := l.deliver(sending, row)
			release()
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				delete(failures, row.channel)
				continue
			}
			wait := s.backoff(err, failures[row.channel])
			failures[row.channel]++
			held[row.channel], blocked[row.channel] = time.Now().Add(wait), true
			next = min(next, wait)
			s.options.Log.Warn("Could not send a message; trying again", "error", s.options.Credentials.Redact(err.Error()), "wait", wait)
		}
		if len(rows) == 100 && len(blocked) == 0 {
			continue
		}
		timer := time.NewTimer(next)
		select {
		case <-ctx.Done():
		case <-l.outbox:
		case <-timer.C:
		}
		timer.Stop()
	}
}

func (l *link) deliver(ctx context.Context, row outgoing) error {
	s := l.service
	ch, err := s.store.channel(row.channel)
	if err != nil {
		return err
	}
	out := Outgoing{Chat: ch.Chat, Thread: row.Thread, ReplyTo: row.ReplyTo, Text: row.Text, Choices: row.Choices, Key: row.id}
	if ch.Kind == private {
		out.ReplyTo = "" // With one person, quoting every message is noise.
	}
	if row.Path != "" {
		data, err := s.options.ReadFile(row.Path, s.limits(l.id).File)
		if err != nil {
			out.Text = "I couldn't send the file " + row.FileName + " here. You can open it in Kami."
		} else {
			out.File, out.FileName = data, row.FileName
		}
	}
	external, err := l.adapter.Send(ctx, out)
	var failure *Failure
	if err != nil && !(errors.As(err, &failure) && failure.Permanent) {
		return err
	}
	if err != nil && row.Asks != nil {
		// Nobody will see the question, so the run must not wait for an answer.
		s.decline(ctx, *row.Asks)
	}
	return s.store.tx(func(tx *sql.Tx) error {
		if _, e := tx.Exec("DELETE FROM outbox WHERE seq=?", row.seq); e != nil {
			return e
		}
		if err != nil {
			s.options.Log.Error("A message was refused and will not be sent", "channel", ch.Name, "error", s.options.Credentials.Redact(err.Error()))
			return nil
		}
		if external == "" {
			external = "local:" + row.id
		}
		text := out.Text
		if out.FileName != "" {
			text = strings.TrimSpace("[Sent the file " + out.FileName + "]\n" + text)
		}
		_, e := addMessage(tx, ch.ID, Message{ID: uuid.NewString(), External: external, Thread: row.Thread, SenderName: "Kami", Role: roleSelf, Text: text, At: clock.Now()}, !row.Notice, row.Asks)
		return e
	})
}
