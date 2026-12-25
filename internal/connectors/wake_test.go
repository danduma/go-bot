package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/thirdparty/accounts"
)

// These exercise real SQLite and the production listing path with synthetic sources.
func wakeService(t *testing.T) *Service {
	t.Helper()
	st, err := openStore(filepath.Join(t.TempDir(), "connectors.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.db.Close() })
	return &Service{store: st, options: Options{Items: 5000, Every: 30 * time.Minute}}
}
func wakeSync(t *testing.T, s *Service, source string, at time.Time, items []accounts.Item, listingError error) {
	t.Helper()
	src := accounts.Source{ID: source, List: func(_ context.Context, _ *accounts.Client, emit func(accounts.Item) error) error {
		for _, item := range items {
			if err := emit(item); err != nil {
				return err
			}
		}
		return listingError
	}}
	complete, err := s.syncListing(t.Context(), &accounts.Client{}, "g", src, at.UnixNano())
	if listingError != nil {
		if !errors.Is(err, listingError) {
			t.Fatalf("listing error: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.complete("g", source, at.UnixNano(), at, complete, ""); err != nil {
		t.Fatal(err)
	}
}
func wakeCount(t *testing.T, s *Service) int {
	t.Helper()
	var n int
	if err := s.store.db.QueryRow("SELECT count(*) FROM pending").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func TestWakeFirstCopyAndTenMailsOneReport(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	items := make([]accounts.Item, 5000)
	for i := range items {
		items[i] = accounts.Item{ID: fmt.Sprint(i), Version: "1", At: start.Add(-time.Hour)}
	}
	wakeSync(t, s, "mail", start, items, nil)
	calls := 0
	s.options.Notify = func(r ChangeReport) (ReportReceipt, error) {
		calls++
		if len(r.Items) != 10 {
			t.Fatalf("items=%d", len(r.Items))
		}
		return ReportReceipt{Accepted: true, MessageID: "report"}, nil
	}
	if err := s.report(Connection{ID: "g", Name: "Synthetic"}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("first copy woke Agent")
	}
	items = items[:4990]
	for i := range 10 {
		items = append(items, accounts.Item{ID: fmt.Sprintf("new-%d", i), Version: "1", At: start.Add(time.Minute)})
	}
	wakeSync(t, s, "mail", start.Add(5*time.Minute), items, nil)
	if err := s.report(Connection{ID: "g", Name: "Synthetic"}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("reports=%d", calls)
	}
	wakeSync(t, s, "mail", start.Add(10*time.Minute), items, nil)
	if err := s.report(Connection{ID: "g"}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("repeated in-flight report")
	}
	if err := s.ReportTaken("report"); err != nil {
		t.Fatal(err)
	}
	if wakeCount(t, s) != 0 {
		t.Fatal("taken report still pending")
	}
}
func TestWakeMovingWindowsAndIncompleteListings(t *testing.T) {
	for _, kind := range []string{"cancelled", "over-limit", "aged-out", "future-window", "edited-series", "incomplete-first"} {
		t.Run(kind, func(t *testing.T) {
			s := wakeService(t)
			start := clock.Now().Add(-time.Hour)
			event := accounts.Item{ID: "meeting", Version: "1", Title: "Review", At: start.Add(time.Hour), Edited: start.Add(-time.Hour)}
			if kind == "aged-out" {
				event.At = start.AddDate(0, -7, 0)
			}
			if kind == "incomplete-first" {
				s.options.Items = 1
				wakeSync(t, s, "calendar", start, []accounts.Item{event, {ID: "overflow"}}, nil)
				s.options.Items = 5000
			} else {
				wakeSync(t, s, "calendar", start, []accounts.Item{event}, nil)
			}
			next := []accounts.Item{}
			switch kind {
			case "over-limit":
				s.options.Items = 1
				next = []accounts.Item{{ID: "new"}, {ID: "overflow"}}
			case "future-window":
				next = []accounts.Item{event, {ID: "weekly", Version: "1", At: start.AddDate(1, 0, 0), Edited: start.Add(-24 * time.Hour)}}
			case "edited-series":
				event.Version = "2"
				event.Edited = start.Add(time.Minute)
				event.Series = "weekly"
				other := event
				other.ID = "meeting-2"
				next = []accounts.Item{event, other}
			case "incomplete-first":
				next = []accounts.Item{event}
			}
			wakeSync(t, s, "calendar", start.Add(5*time.Minute), next, nil)
			want := 0
			if kind == "cancelled" || kind == "edited-series" {
				want = 1
			}
			if n := wakeCount(t, s); n != want {
				t.Fatalf("pending=%d want=%d", n, want)
			}
		})
	}
}
func TestWakeMailUsesPreviousStartAndKeepsFailedListingChanges(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	wakeSync(t, s, "mail", start, nil, nil)
	item := accounts.Item{ID: "during-sync", Version: "1", At: start.Add(time.Minute)}
	// An unsuccessful listing may have already updated the searchable copy.
	wakeSync(t, s, "mail", start.Add(5*time.Minute), []accounts.Item{item}, errors.New("page failed"))
	wakeSync(t, s, "mail", start.Add(10*time.Minute), []accounts.Item{item}, nil)
	if wakeCount(t, s) != 1 {
		t.Fatal("mail arriving after the previous start was missed")
	}
}
func TestWakeRetryRestartAndDisabled(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	wakeSync(t, s, "mail", start, nil, nil)
	wakeSync(t, s, "mail", start.Add(5*time.Minute), []accounts.Item{{ID: "new", Version: "1"}}, nil)
	for _, reason := range []string{"not-ready", "queue-full"} {
		s.options.Notify = func(ChangeReport) (ReportReceipt, error) { return ReportReceipt{Reason: reason}, nil }
		if err := s.report(Connection{ID: "g"}); err != nil {
			t.Fatal(err)
		}
		if wakeCount(t, s) != 1 {
			t.Fatal("refused report lost")
		}
	}
	s.options.Notify = func(ChangeReport) (ReportReceipt, error) {
		return ReportReceipt{Accepted: true, MessageID: "accepted"}, nil
	}
	if err := s.report(Connection{ID: "g"}); err != nil {
		t.Fatal(err)
	}
	// Opening the database again is the restart boundary; marks, not rows, reset.
	var path string
	if err := s.store.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := s.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.store = st
	t.Cleanup(func() { st.db.Close() })
	calls := 0
	s.options.Notify = func(ChangeReport) (ReportReceipt, error) {
		calls++
		return ReportReceipt{Accepted: true, MessageID: "retry"}, nil
	}
	if err := s.report(Connection{ID: "g"}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("accepted but not taken report lost at restart")
	}
	if err := s.ReportTaken("retry"); err != nil {
		t.Fatal(err)
	}
	if wakeCount(t, s) != 0 {
		t.Fatal("restarted report not acknowledged")
	}
	wakeSync(t, s, "mail", start.Add(10*time.Minute), []accounts.Item{{ID: "another", Version: "1"}}, nil)
	s.options.Notify = func(ChangeReport) (ReportReceipt, error) { return ReportReceipt{Reason: "disabled"}, nil }
	if err := s.report(Connection{ID: "g"}); err != nil {
		t.Fatal(err)
	}
	if wakeCount(t, s) != 0 {
		t.Fatal("disabled retained old news")
	}
}
func TestWakeBatchLeavesOverflowAndLaterChangesPending(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	wakeSync(t, s, "mail", start, nil, nil)
	items := make([]accounts.Item, 100)
	for i := range items {
		items[i] = accounts.Item{ID: fmt.Sprint(i), Version: "1", Title: strings.Repeat("界", 500)}
	}
	wakeSync(t, s, "mail", start.Add(5*time.Minute), items, nil)
	size := 0
	reported := 0
	s.options.Notify = func(r ChangeReport) (ReportReceipt, error) {
		b, _ := json.Marshal(r)
		size = len(b)
		reported = len(r.Items)
		return ReportReceipt{Accepted: true, MessageID: "batch"}, nil
	}
	if err := s.report(Connection{ID: "g", Name: "Test"}); err != nil {
		t.Fatal(err)
	}
	if size > 30<<10 || reported == 0 || reported >= 100 {
		t.Fatalf("bytes=%d items=%d", size, reported)
	}
	items[0].Version = "2"
	wakeSync(t, s, "mail", start.Add(10*time.Minute), items, nil)
	before := wakeCount(t, s)
	if err := s.ReportTaken("batch"); err != nil {
		t.Fatal(err)
	}
	if after := wakeCount(t, s); after != before-reported {
		t.Fatalf("ack removed unrelated rows: %d -> %d", before, after)
	}
	if err := s.ClearPending(); err != nil {
		t.Fatal(err)
	}
	if wakeCount(t, s) != 0 {
		t.Fatal("disable did not clear all pending")
	}
}
func TestWakeSourceIntervals(t *testing.T) {
	s := wakeService(t)
	for _, source := range []string{"mail", "calendar", "files"} {
		want := 30 * time.Minute
		if source != "files" {
			want = 5 * time.Minute
		}
		if got := s.sourceEvery(source); got != want {
			t.Fatalf("%s: %v", source, got)
		}
	}
}

func TestWakeSubsecondDatesAreNotLost(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Truncate(time.Second).Add(100 * time.Millisecond)
	wakeSync(t, s, "mail", start, nil, nil)
	wakeSync(t, s, "mail", start.Add(5*time.Minute), []accounts.Item{{ID: "mail", Version: "1", At: start.Add(100 * time.Millisecond)}}, nil)
	wakeSync(t, s, "calendar", start, nil, nil)
	wakeSync(t, s, "calendar", start.Add(5*time.Minute), []accounts.Item{{ID: "event", Version: "1", At: start.Add(time.Hour), Edited: start.Add(100 * time.Millisecond)}}, nil)
	if wakeCount(t, s) != 2 {
		t.Fatal("timestamps were rounded below the sync watermark")
	}
}

func TestWakeErrorsRetainUnmarkedRows(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	wakeSync(t, s, "mail", start, nil, nil)
	wakeSync(t, s, "mail", start.Add(time.Minute), []accounts.Item{{ID: "mail", Version: "1"}}, nil)
	s.options.Notify = func(ChangeReport) (ReportReceipt, error) { return ReportReceipt{}, errors.New("bridge unavailable") }
	if err := s.report(Connection{ID: "g"}); err == nil {
		t.Fatal("missing bridge error")
	}
	var marked int
	if err := s.store.db.QueryRow("SELECT count(*) FROM pending WHERE report<>''").Scan(&marked); err != nil {
		t.Fatal(err)
	}
	if wakeCount(t, s) != 1 || marked != 0 {
		t.Fatal("notification error swallowed pending news")
	}
}

func TestWakeAcknowledgementWaitsForReportMarks(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	wakeSync(t, s, "mail", start, nil, nil)
	wakeSync(t, s, "mail", start.Add(time.Minute), []accounts.Item{{ID: "mail", Version: "1"}}, nil)
	done := make(chan error, 1)
	s.options.Notify = func(ChangeReport) (ReportReceipt, error) {
		go func() { done <- s.ReportTaken("fast-inbox") }()
		return ReportReceipt{Accepted: true, MessageID: "fast-inbox"}, nil
	}
	if err := s.report(Connection{ID: "g"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("acknowledgement blocked")
	}
	if wakeCount(t, s) != 0 {
		t.Fatal("fast inbox acknowledgement lost")
	}
}

func TestWakeMailDatedBetweenPreviousStartAndFinish(t *testing.T) {
	s := wakeService(t)
	// complete() finishes at clock.Now(), an hour after this listing began.
	started := clock.Now().Add(-time.Hour)
	wakeSync(t, s, "mail", started, nil, nil)
	arrived := started.Add(30 * time.Minute)
	wakeSync(t, s, "mail", clock.Now(), []accounts.Item{{ID: "arrived-during-listing", Version: "1", At: arrived}}, nil)
	if wakeCount(t, s) != 1 {
		t.Fatal("finish time swallowed mail that arrived during the previous listing")
	}
	var watermark int64
	if err := s.store.db.QueryRow("SELECT run FROM syncs WHERE connection='g' AND source='mail'").Scan(&watermark); err != nil {
		t.Fatal(err)
	}
	if watermark < started.UnixNano() {
		t.Fatal("sync start not persisted")
	}
}

func TestWakeForgetRemovesOnlyUnselectedSources(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	for _, source := range []string{"mail", "calendar"} {
		wakeSync(t, s, source, start, nil, nil)
		wakeSync(t, s, source, start.Add(time.Minute), []accounts.Item{{ID: source, Version: "1", Edited: start.Add(time.Second)}}, nil)
	}
	if err := s.store.forget("g", []string{"mail"}); err != nil {
		t.Fatal(err)
	}
	if wakeCount(t, s) != 1 {
		t.Fatal("forgot selected source or kept unselected pending news")
	}
	var source string
	if err := s.store.db.QueryRow("SELECT json_extract(data,'$.source') FROM pending").Scan(&source); err != nil {
		t.Fatal(err)
	}
	if source != "mail" {
		t.Fatal(source)
	}
}
