// Package board keeps the pages that the assistant maintains for its user:
// goals, ideas, the feed, created pictures, its personality and phone notices.
package board

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/internal/durablefs"
	"kami/internal/localstate"
)

const (
	maxGoals   = 200
	maxIdeas   = 24
	maxPosts   = 150
	maxMedia   = 500
	maxNotices = 100
)

var Categories = []string{"health", "relationships", "finance", "career", "interests", "productivity", "other"}

// CheckIns tells the background Agent how readily to message the user.
var CheckIns = []string{"fewer", "normal", "more"}

var ErrNotFound = errors.New("not_found")

type Goal struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	Topic       string `json:"topic,omitempty"`    // Slug of the topic it belongs to.
	Detail      string `json:"detail,omitempty"`   // What the user wants.
	Progress    string `json:"progress,omitempty"` // Latest state, one or two sentences.
	Due         string `json:"due,omitempty"`      // YYYY-MM-DD
	Done        bool   `json:"done"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	CompletedAt int64  `json:"completedAt,omitempty"`
}

type Idea struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Category  string `json:"category"`
	Emoji     string `json:"emoji,omitempty"`
	Prompt    string `json:"prompt"` // Sent as the user's message when chosen.
	CreatedAt int64  `json:"createdAt"`
}

type Source struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type Post struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Topic     string   `json:"topic,omitempty"`
	Emoji     string   `json:"emoji,omitempty"`
	Sources   []Source `json:"sources,omitempty"`
	Feedback  string   `json:"feedback,omitempty"` // up or down
	CreatedAt int64    `json:"createdAt"`
}

type Media struct {
	ID        string `json:"id"` // Attachment ID.
	Prompt    string `json:"prompt"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	CreatedAt int64  `json:"createdAt"`
}

type Notice struct {
	Seq       int64  `json:"seq"`
	SessionID string `json:"sessionId"`
	// MessageID is the chat message it announces, if it is about one.
	MessageID string `json:"messageId,omitempty"`
	// MessageSeq is where that message is in the chat, so that a client finds it on an older page.
	MessageSeq uint64 `json:"messageSeq,omitempty"`
	Text       string `json:"text"`
	CreatedAt  int64  `json:"createdAt"`
}

type State struct {
	Goals       []Goal  `json:"goals"`
	Ideas       []Idea  `json:"ideas"`
	Feed        []Post  `json:"feed"`
	Media       []Media `json:"media"`
	FeedBrief   string  `json:"feedBrief"`
	Personality string  `json:"personality"`
	CheckIns    string  `json:"checkIns"`
	Persona
	Notices   []Notice `json:"notices,omitempty"`
	NoticeSeq int64    `json:"noticeSeq"`
	// FirstReminderSettled is set once an unused account was reminded, or needs no reminder.
	FirstReminderSettled bool `json:"firstReminderSettled,omitempty"`
}

// Persona is who the user talks to: its name and look. The app stays Kami.
// Empty values are the defaults.
type Persona struct {
	Name       string `json:"name"`
	Look       string `json:"look"`             // Drawn by the clients, such as bit:star.dot.sort.rose.
	Shifts     *bool  `json:"shifts,omitempty"` // Whether it takes other shapes while working.
	Introduced bool   `json:"introduced"`       // The user has seen or skipped the introduction.
}

const defaultName = "Kami"

var lookPattern = regexp.MustCompile(`^bit(:[a-z]{1,20})(\.[a-z]{1,20}){3}$`)

// CalledName is the name the user gave it, or Kami.
func (s *Store) CalledName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cmp.Or(s.state.Name, defaultName)
}

// personaName keeps a name on one line, since it is shown in titles and told
// to the model. The default name is stored as none.
func personaName(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	if value = clean(strings.Join(strings.Fields(value), " "), 40); value == defaultName {
		return ""
	}
	return value
}

type Store struct {
	path  string
	mu    sync.Mutex
	state State
	now   func() time.Time
	// CheckTopic says why a goal cannot be put in a topic. Set it before the first change.
	CheckTopic func(slug string) error
}

// ErrStorage reports a change that could not be written.
var ErrStorage = errors.New("board storage is unavailable")

func Open(path string) (*Store, error) {
	s := &Store{path: path, now: clock.Now}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(data, &s.state); err != nil {
			// Start with empty pages rather than stopping the account.
			kept := path + ".damaged-" + time.Now().UTC().Format("20060102T150405Z")
			slog.Error("board file is damaged; starting with empty pages", "error", err, "kept", kept)
			if err := os.Rename(path, kept); err != nil {
				return nil, fmt.Errorf("set aside damaged board: %w", err)
			}
			// Phones continue from the last number they saw.
			s.state = State{NoticeSeq: time.Now().UnixMilli()}
		}
	}
	if s.state.CheckIns == "" {
		s.state.CheckIns = "normal"
	}
	return s, nil
}

func (s *Store) copyLocked() State {
	state := s.state
	// Empty lists are arrays for clients, never null.
	state.Goals = append([]Goal{}, state.Goals...)
	state.Ideas = append([]Idea{}, state.Ideas...)
	state.Feed = append([]Post{}, state.Feed...)
	state.Media = append([]Media{}, state.Media...)
	state.Notices = append([]Notice{}, state.Notices...)
	return state
}

func (s *Store) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.copyLocked()
}

// change saves before publishing, so a failed write leaves the old state.
func (s *Store) change(edit func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	if err := edit(&next); err != nil {
		return err
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(s.path)); err != nil {
		return fmt.Errorf("%w: %w", ErrStorage, err)
	}
	if err := localstate.WritePrivate(s.path, data); err != nil {
		return fmt.Errorf("%w: %w", ErrStorage, err)
	}
	s.state = next
	return nil
}

func clean(value string, limit int) string {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > limit {
		value = strings.TrimSpace(string([]rune(value)[:limit-1])) + "…"
	}
	return value
}

func category(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if slices.Contains(Categories, value) {
		return value
	}
	return "other"
}

func validDue(value string) error {
	if value == "" {
		return nil
	}
	if _, err := time.Parse(time.DateOnly, value); err != nil {
		return errors.New("due must be YYYY-MM-DD")
	}
	return nil
}

// GoalChange leaves nil fields alone.
type GoalChange struct {
	Title    *string `json:"title,omitempty"`
	Category *string `json:"category,omitempty"`
	Topic    *string `json:"topic,omitempty"` // Empty takes the goal out of its topic.
	Detail   *string `json:"detail,omitempty"`
	Progress *string `json:"progress,omitempty"`
	Due      *string `json:"due,omitempty"`
	Done     *bool   `json:"done,omitempty"`
}

func (c GoalChange) apply(goal *Goal, now int64, checkTopic func(string) error) error {
	if c.Title != nil {
		goal.Title = clean(*c.Title, 120)
	}
	if goal.Title == "" {
		return errors.New("a goal needs a title")
	}
	if c.Category != nil {
		goal.Category = category(*c.Category)
	}
	// A goal can stay in a topic that was archived since.
	if c.Topic != nil && *c.Topic != goal.Topic {
		if *c.Topic != "" {
			if checkTopic == nil {
				return errors.New("topics are not available here")
			}
			if err := checkTopic(*c.Topic); err != nil {
				return err
			}
		}
		goal.Topic = *c.Topic
	}
	if c.Detail != nil {
		goal.Detail = clean(*c.Detail, 2000)
	}
	if c.Progress != nil {
		goal.Progress = clean(*c.Progress, 500)
	}
	if c.Due != nil {
		if err := validDue(*c.Due); err != nil {
			return err
		}
		goal.Due = *c.Due
	}
	if c.Done != nil && *c.Done != goal.Done {
		goal.Done, goal.CompletedAt = *c.Done, 0
		if goal.Done {
			goal.CompletedAt = now
		}
	}
	goal.UpdatedAt = now
	return nil
}

func (s *Store) CreateGoal(change GoalChange) (Goal, error) {
	now := s.now().UnixMilli()
	goal := Goal{ID: uuid.NewString(), Category: "other", CreatedAt: now}
	if err := change.apply(&goal, now, s.CheckTopic); err != nil {
		return Goal{}, err
	}
	return goal, s.change(func(state *State) error {
		if len(state.Goals) >= maxGoals {
			return errors.New("too many goals; remove finished ones first")
		}
		for _, existing := range state.Goals {
			if !existing.Done && strings.EqualFold(existing.Title, goal.Title) {
				return fmt.Errorf("goal %s already has this title; update it instead", existing.ID)
			}
		}
		state.Goals = append([]Goal{goal}, state.Goals...)
		return nil
	})
}

func (s *Store) UpdateGoal(id string, change GoalChange) (Goal, error) {
	var result Goal
	err := s.change(func(state *State) error {
		i := slices.IndexFunc(state.Goals, func(goal Goal) bool { return goal.ID == id })
		if i < 0 {
			return ErrNotFound
		}
		if err := change.apply(&state.Goals[i], s.now().UnixMilli(), s.CheckTopic); err != nil {
			return err
		}
		result = state.Goals[i]
		return nil
	})
	return result, err
}

func (s *Store) RemoveGoal(id string) error {
	return s.change(func(state *State) error {
		before := len(state.Goals)
		state.Goals = slices.DeleteFunc(state.Goals, func(goal Goal) bool { return goal.ID == id })
		if len(state.Goals) == before {
			return ErrNotFound
		}
		return nil
	})
}

// SetIdeas replaces the page: suggestions are a current selection, not a log.
func (s *Store) SetIdeas(ideas []Idea) error {
	if len(ideas) > maxIdeas {
		return fmt.Errorf("at most %d ideas", maxIdeas)
	}
	now := s.now().UnixMilli()
	next := make([]Idea, 0, len(ideas))
	for _, idea := range ideas {
		idea.Title, idea.Detail, idea.Prompt = clean(idea.Title, 140), clean(idea.Detail, 600), clean(idea.Prompt, 2000)
		idea.Category, idea.Emoji = clean(idea.Category, 40), clean(idea.Emoji, 8)
		if idea.Title == "" || idea.Prompt == "" {
			return errors.New("each idea needs a title and a prompt")
		}
		idea.ID, idea.CreatedAt = uuid.NewString(), now
		next = append(next, idea)
	}
	return s.change(func(state *State) error { state.Ideas = next; return nil })
}

func (s *Store) RemoveIdea(id string) error {
	return s.change(func(state *State) error {
		before := len(state.Ideas)
		state.Ideas = slices.DeleteFunc(state.Ideas, func(idea Idea) bool { return idea.ID == id })
		if len(state.Ideas) == before {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) AddPost(post Post) (Post, error) {
	post.Title, post.Body = clean(post.Title, 140), clean(post.Body, 3000)
	post.Topic, post.Emoji = clean(post.Topic, 40), clean(post.Emoji, 8)
	if post.Title == "" || post.Body == "" {
		return Post{}, errors.New("a post needs a title and a body")
	}
	if len(post.Sources) > 8 {
		return Post{}, errors.New("at most 8 sources")
	}
	for i, source := range post.Sources {
		if !strings.HasPrefix(source.URL, "https://") && !strings.HasPrefix(source.URL, "http://") {
			return Post{}, errors.New("source URLs must start with https://")
		}
		post.Sources[i].Title = clean(source.Title, 120)
	}
	post.ID, post.CreatedAt, post.Feedback = uuid.NewString(), s.now().UnixMilli(), ""
	return post, s.change(func(state *State) error {
		state.Feed = append([]Post{post}, state.Feed...)
		state.Feed = state.Feed[:min(len(state.Feed), maxPosts)]
		return nil
	})
}

func (s *Store) RatePost(id, feedback string) error {
	if feedback != "" && feedback != "up" && feedback != "down" {
		return errors.New("feedback must be up, down or empty")
	}
	return s.change(func(state *State) error {
		i := slices.IndexFunc(state.Feed, func(post Post) bool { return post.ID == id })
		if i < 0 {
			return ErrNotFound
		}
		state.Feed[i].Feedback = feedback
		return nil
	})
}

func (s *Store) RemovePost(id string) error {
	return s.change(func(state *State) error {
		before := len(state.Feed)
		state.Feed = slices.DeleteFunc(state.Feed, func(post Post) bool { return post.ID == id })
		if len(state.Feed) == before {
			return ErrNotFound
		}
		return nil
	})
}

type Settings struct {
	FeedBrief   *string `json:"feedBrief,omitempty"`
	Personality *string `json:"personality,omitempty"`
	CheckIns    *string `json:"checkIns,omitempty"`
	Name        *string `json:"name,omitempty"`
	Look        *string `json:"look,omitempty"`
	Shifts      *bool   `json:"shifts,omitempty"`
	Introduced  *bool   `json:"introduced,omitempty"`
}

func (s *Store) Configure(settings Settings) error {
	if settings.CheckIns != nil && !slices.Contains(CheckIns, *settings.CheckIns) {
		return errors.New("checkIns must be fewer, normal or more")
	}
	if settings.Look != nil && *settings.Look != "" && !lookPattern.MatchString(*settings.Look) {
		return errors.New("look is not valid")
	}
	return s.change(func(state *State) error {
		if settings.Name != nil {
			state.Name = personaName(*settings.Name)
		}
		if settings.Look != nil {
			state.Look = *settings.Look
		}
		if settings.Shifts != nil {
			state.Shifts = settings.Shifts
		}
		if settings.Introduced != nil {
			state.Introduced = *settings.Introduced
		}
		if settings.FeedBrief != nil {
			state.FeedBrief = clean(*settings.FeedBrief, 2000)
		}
		if settings.Personality != nil {
			state.Personality = clean(*settings.Personality, 4000)
		}
		if settings.CheckIns != nil {
			state.CheckIns = *settings.CheckIns
		}
		return nil
	})
}

func (s *Store) AddMedia(media Media) error {
	media.Prompt, media.CreatedAt = clean(media.Prompt, 1000), s.now().UnixMilli()
	return s.change(func(state *State) error {
		state.Media = slices.DeleteFunc(state.Media, func(item Media) bool { return item.ID == media.ID })
		state.Media = append([]Media{media}, state.Media...)
		state.Media = state.Media[:min(len(state.Media), maxMedia)]
		return nil
	})
}

func (s *Store) AddNotice(sessionID, text string) error {
	return s.AddMessageNotice(sessionID, "", 0, text)
}

// AddMessageNotice announces a message of the chat, so that the phone can say
// which one the owner has dismissed.
func (s *Store) AddMessageNotice(sessionID, messageID string, messageSeq uint64, text string) error {
	text = clean(text, 500)
	if text == "" {
		return nil
	}
	return s.change(func(state *State) error {
		state.addNotice(Notice{SessionID: sessionID, MessageID: messageID, MessageSeq: messageSeq, Text: text, CreatedAt: s.now().UnixMilli()})
		return nil
	})
}

func (state *State) addNotice(notice Notice) {
	state.NoticeSeq++
	notice.Seq = state.NoticeSeq
	state.Notices = append(state.Notices, notice)
	state.Notices = state.Notices[max(0, len(state.Notices)-maxNotices):]
}

// SettleFirstReminder adds the reminder, unless text is empty, and saves in the same write
// that there will be no other.
func (s *Store) SettleFirstReminder(sessionID, text string) error {
	return s.change(func(state *State) error {
		if !state.FirstReminderSettled && text != "" {
			state.addNotice(Notice{SessionID: sessionID, Text: text, CreatedAt: s.now().UnixMilli()})
		}
		state.FirstReminderSettled = true
		return nil
	})
}

// NoticesAfter also returns the newest sequence, so that a phone can start
// from now instead of announcing old messages.
func (s *Store) NoticesAfter(seq int64) ([]Notice, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := []Notice{}
	for _, notice := range s.state.Notices {
		if notice.Seq > seq {
			rows = append(rows, notice)
		}
	}
	return rows, s.state.NoticeSeq
}
