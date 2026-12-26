// Package topics organises ordinary personal chats over the memory folder.
package topics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
	"kami/harness/memory"
	"kami/internal/durablefs"
	"kami/internal/localstate"
)

// Topic keeps its slug and session even when its title changes.
type Topic struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Archived  bool   `json:"archived"`
}

// ChatStore is implemented by the Host, which owns personal-session creation.
// EnsureTopicChat must preserve existing messages and be safe to repeat after
// restart. It also sets the fixed title, so title generation cannot replace it.
type ChatStore interface {
	EnsureTopicChat(ctx context.Context, sessionID, title, slug string) error
}

type Service struct {
	// Placed is for chats whose topic follows from something else, as an App's chat is in
	// the topic of its App. It says so with true. May be nil; set it before the first use.
	Placed func(sessionID string) (slug string, placed bool)

	folder    *memory.Folder
	statePath string
	chats     ChatStore
	mu        sync.Mutex
}

func New(folder *memory.Folder, statePath string, chats ChatStore) *Service {
	return &Service{folder: folder, statePath: statePath, chats: chats}
}

type state struct {
	Seeded bool              `json:"seeded"`
	Chats  map[string]string `json:"chats,omitempty"`
}

func (s *Service) readState() (state, error) {
	data, err := os.ReadFile(s.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return state{Chats: map[string]string{}}, nil
	}
	if err != nil {
		return state{}, err
	}
	var saved state
	if err := json.Unmarshal(data, &saved); err != nil {
		return state{}, fmt.Errorf("read topic chat bindings: %w", err)
	}
	if saved.Chats == nil {
		saved.Chats = map[string]string{}
	}
	return saved, nil
}
func (s *Service) writeState(saved state) error {
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(s.statePath)); err != nil {
		return err
	}
	return localstate.WritePrivate(s.statePath, append(data, '\n'))
}

// Prepare repairs interrupted writes and creates the four defaults only once.
// Seed slugs are fixed so an interruption before the marker cannot duplicate a
// topic, even if its title was changed before the next startup.
func (s *Service) Prepare(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.folder.Prepare(); err != nil {
		return err
	}
	if err := s.recover(ctx); err != nil {
		return err
	}
	saved, err := s.readState()
	if err != nil {
		return err
	}
	if saved.Seeded {
		return nil
	}
	for _, title := range []string{"Personal", "Work", "Travel", "Development"} {
		slug := slugOf(title)
		if _, err := s.get(slug); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := s.create(ctx, title, "", slug); err != nil {
			return err
		}
	}
	saved.Seeded = true
	return s.writeState(saved)
}

// Recover finishes note-before-chat publication, including interrupted renames.
// It reports a topic that cannot be repaired after it has repaired the others.
func (s *Service) Recover(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recover(ctx)
}
func (s *Service) recover(ctx context.Context) error {
	topics, unreadable, err := s.scan()
	if err != nil {
		return err
	}
	for _, problem := range unreadable {
		slog.Warn("topic left out", "error", problem)
	}
	var failed []error
	for _, topic := range topics {
		if topic.SessionID == "" {
			note, err := s.folder.Read(topic.Path)
			if err != nil {
				return err
			}
			topic.SessionID = uuid.NewString()
			if err := note.Set("x-session", topic.SessionID); err != nil {
				return err
			}
			if _, _, err := s.folder.Save(ctx, note, memory.Source{By: "kami/topics"}); err != nil {
				return err
			}
		}
		if err := s.ensureChat(ctx, topic); err != nil {
			failed = append(failed, fmt.Errorf("chat of topic %s: %w", topic.Slug, err))
		}
	}
	return errors.Join(failed...)
}
func (s *Service) ensureChat(ctx context.Context, topic Topic) error {
	if s.chats == nil {
		return errors.New("topic chat store is not configured")
	}
	return s.chats.EnsureTopicChat(ctx, topic.SessionID, topic.Title, topic.Slug)
}

func topicOf(note memory.Note) (Topic, error) {
	parts := strings.Split(note.Path, "/")
	if len(parts) != 3 || parts[0] != "topics" || parts[2] != "topic.md" {
		return Topic{}, os.ErrNotExist
	}
	if note.Broken {
		return Topic{}, fmt.Errorf("cannot read topic %s", note.Path)
	}
	// Memory retains unknown front-matter keys. Read the session from those keys
	// without adding product fields to the upstream Session codec.
	text := strings.ReplaceAll(string(note.Bytes()), "\r\n", "\n")
	var fields struct {
		Chat string `yaml:"x-session"`
	}
	if strings.HasPrefix(text, "---\n") {
		front, _, ok := strings.Cut(text[4:], "\n---")
		if !ok {
			return Topic{}, fmt.Errorf("cannot read topic %s", note.Path)
		}
		if err := yaml.Unmarshal([]byte(front), &fields); err != nil {
			return Topic{}, err
		}
	}
	if fields.Chat != "" && uuid.Validate(fields.Chat) != nil {
		return Topic{}, fmt.Errorf("invalid x-session in %s", note.Path)
	}
	return Topic{Slug: parts[1], Title: note.Title, SessionID: fields.Chat, Path: note.Path, Archived: note.State == "archived"}, nil
}

// list leaves out a topic whose note cannot be read, because one bad edit must
// not take the others away. Its chats show as side chats until it is repaired.
func (s *Service) list(includeArchived bool) ([]Topic, error) {
	topics, _, err := s.scan()
	if !includeArchived {
		topics = slices.DeleteFunc(topics, func(topic Topic) bool { return topic.Archived })
	}
	return topics, err
}

// scan returns the topics by slug, and what is wrong with the notes it left out.
func (s *Service) scan() (topics []Topic, unreadable []error, err error) {
	notes, err := s.folder.Notes()
	if err != nil {
		return nil, nil, err
	}
	topics = []Topic{}
	for _, note := range notes {
		topic, err := topicOf(note)
		if err == nil {
			topics = append(topics, topic)
		} else if !errors.Is(err, os.ErrNotExist) {
			unreadable = append(unreadable, err)
		}
	}
	slices.SortFunc(topics, func(a, b Topic) int { return strings.Compare(a.Slug, b.Slug) })
	// A copied folder names the same chat as the original, which has the shorter slug.
	seen := map[string]string{}
	topics = slices.DeleteFunc(topics, func(topic Topic) bool {
		other, copied := seen[topic.SessionID]
		if copied {
			unreadable = append(unreadable, fmt.Errorf("topics %s and %s use the same chat", other, topic.Slug))
		} else if topic.SessionID != "" {
			seen[topic.SessionID] = topic.Slug
		}
		return copied
	})
	return topics, unreadable, nil
}
func (s *Service) List(includeArchived bool) ([]Topic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(includeArchived)
}
func (s *Service) get(slug string) (Topic, error) {
	topics, err := s.list(true)
	if err != nil {
		return Topic{}, err
	}
	for _, topic := range topics {
		if topic.Slug == slug {
			return topic, nil
		}
	}
	return Topic{}, fmt.Errorf("topic %q: %w", slug, os.ErrNotExist)
}
func (s *Service) Get(slug string) (Topic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(slug)
}

// Active is the topic that something can be put in now.
func (s *Service) Active(slug string) (Topic, error) {
	topic, err := s.Get(slug)
	if err == nil && topic.Archived {
		err = fmt.Errorf("the topic %q is archived", topic.Title)
	}
	return topic, err
}

// Find takes the slug or the title of a topic that is not archived.
func (s *Service) Find(name string) (Topic, error) {
	topics, err := s.List(false)
	var titles []string
	for _, same := range []func(Topic) bool{
		func(t Topic) bool { return t.Slug == name },
		func(t Topic) bool { return strings.EqualFold(t.Title, name) },
	} {
		if i := slices.IndexFunc(topics, same); i >= 0 {
			return topics[i], nil
		}
	}
	for _, topic := range topics {
		titles = append(titles, topic.Slug)
	}
	return Topic{}, errors.Join(fmt.Errorf("there is no topic %q; the topics are: %s", name, strings.Join(titles, ", ")), err)
}

func (s *Service) Create(ctx context.Context, title string) (Topic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.create(ctx, title, "", "")
}

// FromChat turns the existing personal session into the topic's primary chat.
// The Host checks ownership and excludes main, channel and app sessions first.
func (s *Service) FromChat(ctx context.Context, title, sessionID string) (Topic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if uuid.Validate(sessionID) != nil {
		return Topic{}, errors.New("invalid chat ID")
	}
	topics, err := s.list(true)
	if err != nil {
		return Topic{}, err
	}
	for _, topic := range topics {
		if topic.SessionID == sessionID {
			return Topic{}, errors.New("chat is already a topic")
		}
	}
	return s.create(ctx, title, sessionID, "")
}
func (s *Service) create(ctx context.Context, title, sessionID, slug string) (Topic, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Topic{}, errors.New("a topic needs a name")
	}
	if err := ctx.Err(); err != nil {
		return Topic{}, err
	}
	if slug == "" {
		base := slugOf(title)
		slug = base
		for n := 2; ; n++ {
			// Check every note in the folder, not just topic.md: a new topic must not
			// silently take over an existing subject's loose notes or preferences.
			notes, err := s.folder.Notes()
			if err != nil {
				return Topic{}, err
			}
			occupied := slices.ContainsFunc(notes, func(note memory.Note) bool { return strings.HasPrefix(note.Path, "topics/"+slug+"/") })
			if !occupied && slug != MainChat {
				break
			}
			slug = fmt.Sprintf("%s-%d", base, n)
		}
	}
	if sessionID == "" {
		sessionID = uuid.NewString()
	}
	topic := Topic{Slug: slug, Title: title, SessionID: sessionID, Path: "topics/" + slug + "/topic.md"}
	note := memory.Note{Path: topic.Path, Type: "Topic", Title: title, State: "active"}
	if err := note.Set("x-session", sessionID); err != nil {
		return Topic{}, err
	}
	if _, _, err := s.folder.Save(ctx, note, memory.Source{By: "kami/topics"}); err != nil {
		return Topic{}, err
	}
	// Return the saved identity on failure, so callers can report it and startup
	// can complete the same operation without creating another conversation.
	if err := s.ensureChat(ctx, topic); err != nil {
		return topic, err
	}
	slog.Info("topic.created", "topic", topic.Slug, "session", topic.SessionID)
	return topic, nil
}
func (s *Service) Rename(ctx context.Context, slug, title string) (Topic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	title = strings.TrimSpace(title)
	if title == "" {
		return Topic{}, errors.New("a topic needs a name")
	}
	topic, err := s.get(slug)
	if err != nil {
		return Topic{}, err
	}
	note, err := s.folder.Read(topic.Path)
	if err != nil {
		return Topic{}, err
	}
	note.Title = title
	if _, _, err := s.folder.Save(ctx, note, memory.Source{By: "owner"}); err != nil {
		return Topic{}, err
	}
	topic.Title = title
	if err := s.ensureChat(ctx, topic); err != nil {
		return topic, err
	}
	slog.Info("topic.renamed", "topic", topic.Slug, "session", topic.SessionID)
	return topic, nil
}
func (s *Service) Archive(ctx context.Context, slug string, archived bool) (Topic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	topic, err := s.get(slug)
	if err != nil {
		return Topic{}, err
	}
	note, err := s.folder.Read(topic.Path)
	if err != nil {
		return Topic{}, err
	}
	note.State = "active"
	if archived {
		note.State = "archived"
	}
	if _, _, err := s.folder.Save(ctx, note, memory.Source{By: "owner"}); err != nil {
		return Topic{}, err
	}
	if archived && !topic.Archived {
		slog.Info("topic.archived", "topic", topic.Slug, "session", topic.SessionID)
	}
	topic.Archived = archived
	return topic, nil
}

// MoveChat changes only its place. The Host checks that it is an owner session.
func (s *Service) MoveChat(ctx context.Context, sessionID, slug string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if uuid.Validate(sessionID) != nil {
		return errors.New("invalid chat ID")
	}
	topics, err := s.list(true)
	if err != nil {
		return err
	}
	for _, topic := range topics {
		if topic.SessionID == sessionID {
			if topic.Slug == slug {
				return nil
			}
			return errors.New("a topic's primary chat stays in that topic")
		}
	}
	if slug != "" {
		if _, err := s.get(slug); err != nil {
			return err
		}
	}
	saved, err := s.readState()
	if err != nil {
		return err
	}
	if slug == "" {
		delete(saved.Chats, sessionID)
	} else {
		saved.Chats[sessionID] = slug
	}
	return s.writeState(saved)
}
func (s *Service) chatTopic(sessionID string) (string, error) {
	topics, err := s.list(true)
	if err != nil {
		return "", err
	}
	for _, topic := range topics {
		if topic.SessionID == sessionID {
			return topic.Slug, nil
		}
	}
	var slug string
	placed := false
	if s.Placed != nil {
		slug, placed = s.Placed(sessionID)
	}
	if !placed {
		saved, err := s.readState()
		if err != nil {
			return "", err
		}
		slug = saved.Chats[sessionID]
	}
	if !slices.ContainsFunc(topics, func(topic Topic) bool { return topic.Slug == slug }) {
		return "", nil // Its topic's note is gone or cannot be read.
	}
	return slug, nil
}
func (s *Service) ChatTopic(sessionID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chatTopic(sessionID)
}
func (s *Service) ChatVisible(sessionID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slug, err := s.chatTopic(sessionID)
	if err != nil {
		return false, err
	}
	if slug == "" {
		return true, nil
	}
	topic, err := s.get(slug)
	if err != nil {
		return false, err
	}
	return !topic.Archived, nil
}

func slugOf(title string) string {
	var out strings.Builder
	gap := false
	for _, r := range norm.NFC.String(strings.ToLower(title)) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
			gap = out.Len() > 0
			continue
		}
		if out.Len() >= 80 {
			break
		}
		if gap {
			out.WriteByte('-')
			gap = false
		}
		out.WriteRune(r)
	}
	if out.Len() == 0 {
		return "topic"
	}
	return out.String()
}
