package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"kami/harness/clock"
	"kami/harness/session"
	"kami/internal/durablefs"
	"kami/internal/hostruntime"
	"kami/internal/sessionmeta"
	"kami/internal/topics"
)

// Topic journals are created cold: starting a Host must not start models.
// The topic note is authoritative for title and membership. Repair appends
// fixed title metadata and preserves every existing message.
type topicChats struct {
	native *hostruntime.NativeHost
	root   string
	claim  sessionformat.OwnerClaim
	preset func(context.Context) (string, error)
}

func (c topicChats) EnsureTopicChat(ctx context.Context, id, title, slug string) error {
	return c.ensure(ctx, id, title, defaultSessionWorkspace(c.root, id))
}

// ensure makes a chat that works in a folder, or gives the one that is there its title.
func (c topicChats) ensure(ctx context.Context, id, title, folder string) error {
	if c.native != nil {
		if runtime, ok := c.native.Session(id); ok {
			events, err := runtime.DurableSessionEvents()
			if err != nil {
				return err
			}
			if fixedTopicTitle(events, title) {
				return nil
			}
			return runtime.PinTitle(ctx, title)
		}
	}
	header, err := findHostSession(ctx, c.root, id)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	workspace := header.CWD
	if !exists {
		workspace = folder
	}
	if err := durablefs.EnsureDirectory(workspace); err != nil {
		return err
	}
	store := sessionformat.FileStore{Root: sessionLogRoot(c.root), ProjectCWD: workspace, Claim: c.claim}
	var journal *sessionformat.FileJournal
	var events []sessionformat.Event
	if exists {
		var artifact sessionformat.PhysicalArtifact
		journal, artifact, err = store.Open(ctx, id)
		events = artifact.Events
	} else {
		preset := ""
		if c.preset != nil {
			preset, err = c.preset(ctx)
			if err != nil {
				return err
			}
		}
		journal, err = store.Create(ctx, sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: id, CreatedAt: clock.Now().UnixMilli(), CWD: workspace, AgentPreset: preset})
	}
	if err != nil {
		return err
	}
	defer journal.Close()
	if fixedTopicTitle(events, title) {
		return journal.Close()
	}
	data, err := json.Marshal(sessionformat.SessionTitle{Title: title, MessageSeqs: []uint64{}, Source: sessionformat.TitleSource{Kind: "user"}})
	if err != nil {
		return err
	}
	if err := journal.Append(ctx, []sessionformat.Event{{Type: "session/title", Seq: uint64(len(events)), Time: clock.Now().UnixMilli(), Data: data}}); err != nil {
		return err
	}
	return journal.Close()
}

func fixedTopicTitle(events []sessionformat.Event, title string) bool {
	var current sessionformat.SessionTitle
	for _, event := range events {
		if event.Type == "session/title" {
			_ = json.Unmarshal(event.Data, &current)
		}
	}
	return current.Title == title && current.Source.Kind == "user"
}

// Only ordinary owner chats can be moved or promoted. Reading the journal
// first also prevents a typo in an ID from creating a new chat on promotion.
func movableTopicChat(ctx context.Context, root string, host *hostruntime.NativeHost, id string) error {
	if host.IsMainSession(id) {
		return errTopicChatFixed
	}
	record, err := sessionmeta.Read(root, id)
	if err != nil {
		return err
	}
	if record.OwnerScope != "personal" {
		return os.ErrNotExist
	}
	header, err := findHostSession(ctx, root, id)
	if err != nil {
		return err
	}
	archived, err := archivedChat(sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: header.CWD}, id)
	if err != nil {
		return err
	}
	if archived {
		return os.ErrNotExist
	}
	return nil
}

var errTopicChatFixed = errors.New("main chat cannot become a topic")

func primaryTopic(service *topics.Service, id string) (topics.Topic, bool) {
	if service == nil {
		return topics.Topic{}, false
	}
	slug, err := service.ChatTopic(id)
	if err != nil || slug == "" {
		return topics.Topic{}, false
	}
	topic, err := service.Get(slug)
	return topic, err == nil && topic.SessionID == id
}
