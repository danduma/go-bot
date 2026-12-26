package host

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	sessionformat "kami/harness/session"
	"kami/internal/board"
	"kami/internal/channels"
	"kami/internal/clientlocale"
	"kami/internal/connectors"
)

type reminderDesk struct {
	*backgroundFixture
	firstReminder
	root, main string
	calls      atomic.Int32
}

func newReminderDesk(t *testing.T) *reminderDesk {
	t.Helper()
	d := &reminderDesk{root: t.TempDir(), main: uuid.NewString()}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		d.calls.Add(1)
		http.Error(w, "no model here", http.StatusBadRequest)
	}))
	t.Cleanup(model.Close)
	d.backgroundFixture = newBackgroundFixture(t, d.root, d.main, model.URL, false)
	d.b.settings.Store(&backgroundSettings{MainSessionID: d.main}) // Background work is off, as in a new account.
	d.firstReminder = firstReminder{background: d.b,
		connections: func() ([]connectors.Connection, error) { return nil, nil },
		channels:    func() (channels.Overview, error) { return channels.Overview{}, nil }}
	d.reopen(t)
	return d
}

// reopen reads the pages from the disk, as a Host does when it starts.
func (d *reminderDesk) reopen(t *testing.T) {
	t.Helper()
	pages, err := board.Open(filepath.Join(d.root, "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.b.pages = pages
}

func (d *reminderDesk) greet(t *testing.T, language string) {
	t.Helper()
	if err := d.native.EnsureMainSession(t.Context(), d.main, language); err != nil {
		t.Fatal(err)
	}
}

func (d *reminderDesk) look(t *testing.T, after time.Duration) time.Time {
	t.Helper()
	next, err := d.check(t.Context(), time.Now().Add(after))
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func (d *reminderDesk) notices() []board.Notice {
	rows, _ := d.b.pages.NoticesAfter(0)
	return rows
}

func TestAnUnusedAccountIsRemindedOnceInItsLanguage(t *testing.T) {
	for _, language := range []string{"en", "zh-CN", "zh-TW", "es", "ja", "pt-BR", "fr", "de", "ko"} {
		t.Run(language, func(t *testing.T) {
			d := newReminderDesk(t)
			if next := d.look(t, 48*time.Hour); next.IsZero() || len(d.notices()) != 0 {
				t.Fatalf("before the first sign-in: %v %+v", next, d.notices())
			}
			d.greet(t, language)
			if next := d.look(t, 23*time.Hour); time.Until(next).Round(time.Hour) != 24*time.Hour || len(d.notices()) != 0 {
				t.Fatalf("too early: %v %+v", next, d.notices())
			}
			for range 2 {
				if next := d.look(t, 25*time.Hour); !next.IsZero() {
					t.Fatalf("looks again at %v", next)
				}
				rows := d.notices()
				if len(rows) != 1 || rows[0].Text != clientlocale.Reminder(language) || rows[0].SessionID != d.main {
					t.Fatalf("notices: %+v", rows)
				}
				d.reopen(t)
			}
			if d.calls.Load() != 0 {
				t.Fatal("the reminder called a model")
			}
		})
	}
}

func (d *reminderDesk) due(t *testing.T) bool {
	t.Helper()
	due, err := d.firstReminder.due(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return due
}

func TestTheMainChatRemindsUntilTheAccountIsUsed(t *testing.T) {
	for name, use := range map[string]func(*testing.T, *reminderDesk){
		"a message": func(t *testing.T, d *reminderDesk) {
			runtime, err := d.native.Activate(t.Context(), uuid.NewString(), false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runtime.SubmitText(t.Context(), "Hello"); err != nil {
				t.Fatal(err)
			}
			waitBackground(t, func() bool { activity, err := runtime.Activity(); return err == nil && activity.Idle })
		},
		"a connected account": func(_ *testing.T, d *reminderDesk) {
			d.connections = func() ([]connectors.Connection, error) { return make([]connectors.Connection, 1), nil }
		},
		"fewer check-ins": func(t *testing.T, d *reminderDesk) {
			fewer := "fewer"
			if err := d.b.pages.Configure(board.Settings{CheckIns: &fewer}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newReminderDesk(t)
			d.greet(t, "de")
			if err := d.b.pages.AddNotice(d.main, "Sign in to Claude"); err != nil {
				t.Fatal(err)
			}
			if d.due(t) {
				t.Fatal("due on the first day")
			}
			d.look(t, 25*time.Hour)
			d.reopen(t)
			if !d.due(t) || !d.due(t) || len(d.notices()) != 2 {
				t.Fatalf("not due after the reminder, or reminded again: %+v", d.notices())
			}
			use(t, d)
			if d.due(t) {
				t.Fatal("still due")
			}
		})
	}
}

func TestNoReminderForAnAccountInUse(t *testing.T) {
	for name, use := range map[string]func(*testing.T, *reminderDesk){
		"a chat that was archived": func(t *testing.T, d *reminderDesk) {
			chat := uuid.NewString()
			runtime, err := d.native.Activate(t.Context(), chat, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runtime.SubmitText(t.Context(), "Hello"); err != nil {
				t.Fatal(err)
			}
			waitBackground(t, func() bool { activity, err := runtime.Activity(); return err == nil && activity.Idle })
			d.native.SaveArchive = func(ctx context.Context, id string) error {
				return archiveChat(ctx, sessionformat.FileStore{Root: sessionLogRoot(d.root), ProjectCWD: defaultSessionWorkspace(d.root, id)}, id)
			}
			if err := d.native.ArchiveSession(t.Context(), chat); err != nil {
				t.Fatal(err)
			}
			page, err := d.native.List(t.Context(), "", 100)
			if err != nil || len(page.Sessions) != 1 {
				t.Fatalf("the chat is still listed: %+v %v", page, err)
			}
		},
		"a connected account": func(_ *testing.T, d *reminderDesk) {
			d.connections = func() ([]connectors.Connection, error) { return make([]connectors.Connection, 1), nil }
		},
		"a messaging service": func(_ *testing.T, d *reminderDesk) {
			d.channels = func() (channels.Overview, error) {
				return channels.Overview{Connections: make([]channels.Connection, 1)}, nil
			}
		},
		"fewer check-ins": func(t *testing.T, d *reminderDesk) {
			fewer := "fewer"
			if err := d.b.pages.Configure(board.Settings{CheckIns: &fewer}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newReminderDesk(t)
			d.greet(t, "en")
			use(t, d)
			if next := d.look(t, 25*time.Hour); !next.IsZero() || len(d.notices()) != 0 || d.due(t) {
				t.Fatalf("%v %+v", next, d.notices())
			}
		})
	}
}
