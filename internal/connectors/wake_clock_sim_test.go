//go:build sim

package connectors

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/internal/credentials"
	"kami/thirdparty/accounts"
)

func TestWakeMailAndCalendarHaveIndependentDueTimes(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	f := newFixture(t)
	f.options.Every = 30 * time.Minute
	listed := map[string][]time.Time{}
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		var source string
		switch r.URL.Path {
		case "/gmail/v1/users/me/messages":
			source = "mail"
		case "/calendar/v3/users/me/calendarList":
			source = "calendar"
		case "/drive/v3/files":
			source = "files"
		default:
			t.Errorf("unexpected synthetic request: %s", r.URL.Path)
		}
		listed[source] = append(listed[source], clock.Now())
		_, _ = io.WriteString(w, `{}`)
	})
	_, err := f.credentials.ModifyRecord(t.Context(), record("g"), func(*credentials.Record) (*credentials.Record, error) {
		return encodeGrant(accounts.Grant{Access: "fake-access"}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c := Connection{ID: "g", Service: "google", Method: App, Name: "Synthetic", Index: []string{"mail", "calendar", "files"}}
	if err := f.store.add(c); err != nil {
		t.Fatal(err)
	}
	if err := f.start(c); err != nil {
		t.Fatal(err)
	}
	advance(t, start.Add(31*time.Minute))
	check := func(source string, minutes ...int) {
		t.Helper()
		want := []time.Time{}
		for _, minute := range minutes {
			want = append(want, start.Add(time.Duration(minute)*time.Minute))
		}
		f.web.mu.Lock()
		got := append([]time.Time{}, listed[source]...)
		f.web.mu.Unlock()
		if !slices.EqualFunc(got, want, time.Time.Equal) {
			t.Fatalf("%s listed at %v; want %v", source, got, want)
		}
	}
	check("mail", 0, 5, 10, 15, 20, 25, 30)
	check("calendar", 0, 5, 10, 15, 20, 25, 30)
	check("files", 0, 30)
	// An explicit refresh also refreshes sources whose timer has not elapsed.
	if err := f.Sync("g"); err != nil {
		t.Fatal(err)
	}
	advance(t, start.Add(32*time.Minute))
	check("files", 0, 30, 31)
	// Losing sign-in while deadlines expire must not leave a zero-delay loop.
	if err := f.credentials.DeleteRecord(context.Background(), record("g")); err != nil {
		t.Fatal(err)
	}
	advance(t, start.Add(50*time.Minute))
}
