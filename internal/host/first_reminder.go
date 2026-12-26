package host

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"time"

	"kami/harness/clock"
	"kami/internal/board"
	"kami/internal/channels"
	"kami/internal/clientlocale"
	"kami/internal/connectors"
	"kami/internal/sessionmeta"
)

const (
	firstReminderAfter = 24 * time.Hour
	firstReminderRetry = time.Hour
)

// firstReminder reminds an owner who signed up and then never used Kami, once and without a
// model. It is decided one day after the main chat was made, or when the Host next runs.
type firstReminder struct {
	background  *backgroundService
	connections func() ([]connectors.Connection, error)
	channels    func() (channels.Overview, error)
}

func (f firstReminder) run(ctx context.Context) {
	timer := clock.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		now := clock.Now()
		next, err := f.check(ctx, now)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Warn("look whether the owner needs a first reminder", "error", err)
			next = now.Add(firstReminderRetry)
		}
		if next.IsZero() {
			return
		}
		timer.Reset(next.Sub(now))
	}
}

// check returns when to look again, or zero once the matter is settled for good.
func (f firstReminder) check(ctx context.Context, now time.Time) (time.Time, error) {
	b := f.background
	if b.pages.Snapshot().FirstReminderSettled {
		return time.Time{}, nil
	}
	settings := b.settings.Load()
	if settings == nil {
		return now.Add(firstReminderRetry), nil
	}
	main := settings.MainSessionID
	header, err := findHostSession(ctx, b.root, main)
	if errors.Is(err, os.ErrNotExist) {
		return now.Add(firstReminderRetry), nil // The owner has not opened Kami yet.
	}
	if err != nil {
		return time.Time{}, err
	}
	if due := time.UnixMilli(header.CreatedAt).Add(firstReminderAfter); now.Before(due) {
		return due, nil
	}
	text := ""
	if b.pages.Snapshot().CheckIns != "fewer" {
		used, err := f.used(ctx)
		if err != nil {
			return time.Time{}, err
		}
		if !used {
			language, err := b.welcomeLanguage(ctx, main)
			if err != nil {
				return time.Time{}, err
			}
			text = clientlocale.Reminder(language)
		}
	}
	return time.Time{}, b.pages.SettleFirstReminder(main, text)
}

// due reports whether the owner was reminded and still has not used Kami, so that the main
// chat can say it too. It decides first, in case the owner returns just as the Host starts.
func (f firstReminder) due(ctx context.Context) (bool, error) {
	b := f.background
	if _, err := f.check(ctx, clock.Now()); err != nil {
		return false, err
	}
	state, settings := b.pages.Snapshot(), b.settings.Load()
	if settings == nil || !state.FirstReminderSettled || state.CheckIns == "fewer" {
		return false, nil
	}
	main := settings.MainSessionID
	language, err := b.welcomeLanguage(ctx, main)
	if err != nil {
		return false, err
	}
	text := clientlocale.Reminder(language)
	if !slices.ContainsFunc(state.Notices, func(n board.Notice) bool { return n.SessionID == main && n.Text == text }) {
		return false, nil
	}
	used, err := f.used(ctx)
	return err == nil && !used, err
}

// used reports whether the owner connected anything or wrote in any chat, also in one that
// they archived since.
func (f firstReminder) used(ctx context.Context) (bool, error) {
	connected, err := f.connections()
	if err != nil || len(connected) > 0 {
		return len(connected) > 0, err
	}
	overview, err := f.channels()
	if err != nil || len(overview.Connections) > 0 {
		return len(overview.Connections) > 0, err
	}
	b := f.background
	chats, err := hostSessionCandidates(ctx, sessionLogRoot(b.root))
	if err != nil {
		return false, err
	}
	for _, chat := range chats {
		meta, err := sessionmeta.Read(b.root, chat.id)
		if err != nil {
			return false, err
		}
		if meta.OwnerScope != "personal" {
			continue
		}
		if _, err := findHostSession(ctx, b.root, chat.id); errors.Is(err, os.ErrNotExist) {
			continue // Kami's own work, not a chat.
		} else if err != nil {
			return false, err
		}
		artifact, err := b.native.SessionArtifact(ctx, chat.id)
		if err != nil {
			return false, err // A reminder to somebody who uses Kami is worse than none.
		}
		for _, event := range artifact.Events {
			if _, ok := wordsOfOwner(event); ok {
				return true, nil
			}
		}
	}
	return false, nil
}

// welcomeLanguage is the language in which the main chat greeted the owner.
func (b *backgroundService) welcomeLanguage(ctx context.Context, main string) (string, error) {
	artifact, err := b.native.SessionArtifact(ctx, main)
	if err != nil {
		return "", err
	}
	for _, event := range artifact.Events {
		var data struct {
			Message struct{ Source struct{ Kind, Locale string } }
		}
		if event.Type == "assistant/message" && json.Unmarshal(event.Data, &data) == nil && data.Message.Source.Kind == welcomeKind {
			return data.Message.Source.Locale, nil
		}
	}
	return "", nil
}
