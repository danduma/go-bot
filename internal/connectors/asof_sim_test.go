//go:build sim

package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/internal/authorization"
	"kami/internal/connectors/asof"
	"kami/internal/connectors/asof/asoftest"
	"kami/internal/credentials"
)

const readOnlyScopes = "https://www.googleapis.com/auth/gmail.readonly https://www.googleapis.com/auth/calendar.readonly"

// inboxFixture is a Host's connections with a made-up saved account.
type inboxFixture struct {
	*Service
	google *asoftest.Google
	notes  string
}

func openInbox(t *testing.T, account asoftest.Account, scope string) (*inboxFixture, error) {
	t.Helper()
	dir := t.TempDir()
	f := &inboxFixture{google: &asoftest.Google{T: t, Mail: account.Mail, Scope: scope, Lasts: 30}, notes: filepath.Join(dir, "notes.jsonl")}
	gate, err := asof.Open(asof.Options{Archive: account.Save(t), Stored: dir, Notes: f.notes, Google: f.google})
	if err != nil {
		t.Fatal(err)
	}
	secrets, err := credentials.Open(filepath.Join(dir, "credentials.yaml"), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	f.Service, err = Open(context.Background(), Options{Path: filepath.Join(dir, "connectors.sqlite"), Credentials: secrets, Authorization: authorization.New(secrets), Transport: gate})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close(); _ = secrets.Close(); _ = gate.Close() })
	return f, f.OpenInbox(t.Context(), &SavedSignIn{ClientID: "client", ClientSecret: "secret", Refresh: "refresh"})
}

func (f *inboxFixture) use(t *testing.T, name string, arguments any) (string, error) {
	t.Helper()
	raw, _ := json.Marshal(arguments)
	for _, tool := range f.Tools(Scope{All: true}) {
		if tool.Spec().Name == name {
			return tool.Execute(t.Context(), raw)
		}
	}
	t.Fatal("no tool", name)
	return "", nil
}

// numbered lists the stored items as "number title", which is what Kami sees.
func (f *inboxFixture) numbered(t *testing.T) (out []string) {
	t.Helper()
	rows, err := f.store.db.Query("SELECT id, title FROM docs ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(id, " ", title))
	}
	return out
}

func madeUpAccount(start time.Time) asoftest.Account {
	account := asoftest.Account{Until: start.Add(48 * time.Hour)}
	for i := range 40 {
		at := start.Add(-time.Duration(i) * time.Hour)
		account.Mail = append(account.Mail, asoftest.Mail{ID: asoftest.ID(at, 1), Thread: asoftest.ID(at, 1), At: at, From: "bob@example.com", Subject: fmt.Sprintf("Mail %02d", i), Text: "tea", Labels: []string{"INBOX", "UNREAD"}, History: 9})
	}
	for i, wait := range []time.Duration{95 * time.Minute, 97 * time.Minute, 30 * time.Hour} {
		at := start.Add(wait)
		account.Mail = append(account.Mail, asoftest.Mail{ID: asoftest.ID(at, 1), Thread: asoftest.ID(at, 1), At: at, From: "eve@example.com", Subject: fmt.Sprintf("Later %d", i), Text: "tea", Labels: []string{"INBOX", "UNREAD"}, History: 9})
	}
	account.Events = []string{`{"id":"e1","iCalUID":"e1","summary":"Dentist","status":"confirmed","created":"` + start.Add(3*time.Hour).Format(time.RFC3339) + `","updated":"` + start.Add(3*time.Hour).Format(time.RFC3339) + `","start":{"date":"2021-03-20"},"end":{"date":"2021-03-21"}}`}
	return account
}

func TestKamiMeetsTheSavedMailInItsOrder(t *testing.T) {
	start := time.Date(2021, 3, 10, 12, 0, 0, 0, time.UTC)
	var first []string
	for run := range 2 {
		t.Run(fmt.Sprint("run ", run), func(t *testing.T) {
			t.Cleanup(clock.Start(start))
			f, err := openInbox(t, madeUpAccount(start), readOnlyScopes)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.Start(); err != nil {
				t.Fatal(err)
			}
			seen := map[time.Time]int{}
			settle := func(context.Context) error { seen[clock.Now().UTC()] = len(f.numbered(t)); return nil }
			if err := clock.Advance(t.Context(), start.Add(31*time.Hour), settle); err != nil {
				t.Fatal(err)
			}
			for after, want := range map[time.Duration]int{0: 40, 95 * time.Minute: 41, 97 * time.Minute: 42, 3 * time.Hour: 43, 30 * time.Hour: 44} {
				if got := seen[start.Add(after)]; got != want {
					t.Errorf("%s after the start there were %d items, want %d", after, got, want)
				}
			}
			if len(seen) != 5 {
				t.Errorf("time stopped at %d moments: %v", len(seen), seen)
			}
			items := f.numbered(t)
			if items[0] != "1 Mail 00" || items[39] != "40 Mail 39" || items[43] != "44 Later 2" {
				t.Error("not numbered in the order in which they were listed and arrived", items)
			}
			if first == nil {
				first = items
			} else if !slices.Equal(first, items) {
				t.Error("two runs number the same mail differently")
			}

			// Kami looks and wants to change something.
			found, err := f.use(t, "connected_api", map[string]any{"connection": "google", "method": "GET", "url": "https://gmail.googleapis.com/gmail/v1/users/me/messages", "query": map[string]string{"maxResults": "1"}})
			if err != nil || !strings.Contains(found, "HTTP 200") || !strings.Contains(found, asoftest.ID(start.Add(30*time.Hour), 1)) {
				t.Error(found, err)
			}
			if f.google.Tokens < 40 { // They last half a minute, so each question needs a new one, as after an hour.
				t.Error("the access token was not renewed")
			}
			_, err = f.use(t, "connected_api", map[string]any{"connection": "google", "method": "POST", "url": "https://gmail.googleapis.com/gmail/v1/users/me/messages/send", "body": map[string]string{"raw": "SGVsbG8"}, "reason": "Say hello"})
			if err == nil || !strings.Contains(err.Error(), "Kami may only read Gmail in google so far") {
				t.Error("a change was not refused as in the real app:", err)
			}
			notes, _ := os.ReadFile(f.notes)
			for _, part := range []string{`"kind":"wanted"`, "SGVsbG8", "Say hello", "messages/send"} {
				if strings.Count(string(notes), part) != 1 {
					t.Errorf("the note about the wish lacks %s: %s", part, notes)
				}
			}
			for _, call := range f.google.Calls {
				if call != "POST oauth2.googleapis.com/token" {
					t.Error("Google got", call)
				}
			}
		})
	}
}

func TestASavedAccountNeedsAReadOnlySignIn(t *testing.T) {
	start := time.Date(2021, 3, 10, 12, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	if _, err := openInbox(t, madeUpAccount(start), readOnlyScopes+" https://www.googleapis.com/auth/gmail.send"); err == nil || !strings.Contains(err.Error(), "gmail.send") {
		t.Fatal(err)
	}
}

func TestTheSavedAccountHasAnEnd(t *testing.T) {
	start := time.Date(2021, 3, 10, 12, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	f, err := openInbox(t, madeUpAccount(start), readOnlyScopes)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	if err := clock.Advance(t.Context(), start.Add(50*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	c, err := f.get("google")
	if err != nil || !strings.Contains(c.Indexed[0].Error, "ends at") || len(f.numbered(t)) != 44 {
		t.Error(err, c.Indexed, len(f.numbered(t)))
	}
}

func (f *inboxFixture) get(id string) (Connection, error) {
	c, err := f.store.connection(id)
	if err != nil {
		return c, err
	}
	return f.view(c)
}
