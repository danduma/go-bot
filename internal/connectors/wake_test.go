package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

func wakeDocs(t *testing.T, s *Service, source string) string {
	t.Helper()
	var ids string
	if err := s.store.db.QueryRow("SELECT coalesce(group_concat(item,' '),'') FROM (SELECT item FROM docs WHERE connection='g' AND source=? ORDER BY item)", source).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	return ids
}

func wakeMarks(t *testing.T, s *Service, source string) (finished, watermark int64) {
	t.Helper()
	if err := s.store.db.QueryRow("SELECT finished,run FROM syncs WHERE connection='g' AND source=?", source).Scan(&finished, &watermark); err != nil {
		t.Fatal(err)
	}
	return finished, watermark
}

func TestWakeMailboxOverTheLimit(t *testing.T) {
	s := wakeService(t)
	s.options.Items = 3
	start := clock.Now().Add(-time.Hour)
	mail := func(id string, at time.Time) accounts.Item {
		return accounts.Item{ID: id, Version: "1", Title: id, At: at}
	}
	// Mail is listed newest first.
	a, b, c, d := mail("a", start.Add(-time.Hour)), mail("b", start.Add(-2*time.Hour)), mail("c", start.Add(-3*time.Hour)), mail("d", start.Add(-4*time.Hour))
	new1, new2 := mail("new1", start.Add(time.Minute)), mail("new2", start.Add(11*time.Minute))
	for i, step := range []struct {
		name    string
		listed  []accounts.Item
		docs    string
		pending int
	}{
		{"first copy", []accounts.Item{a, b, c, d}, "a b c", 0},
		{"new mail", []accounts.Item{new1, a, b, c, d}, "a b new1", 1},
		{"old mail moves up after a deletion", []accounts.Item{new1, b, c, d}, "b c new1", 1},
		{"new mail again", []accounts.Item{new2, new1, b, c, d}, "b new1 new2", 2},
		{"nothing new", []accounts.Item{new2, new1, b, c, d}, "b new1 new2", 2},
	} {
		at := start.Add(time.Duration(i) * 5 * time.Minute)
		wakeSync(t, s, "mail", at, step.listed, nil)
		if docs := wakeDocs(t, s, "mail"); docs != step.docs {
			t.Fatalf("%s: copy=%q want=%q", step.name, docs, step.docs)
		}
		if n := wakeCount(t, s); n != step.pending {
			t.Fatalf("%s: pending=%d want=%d", step.name, n, step.pending)
		}
		if finished, watermark := wakeMarks(t, s, "mail"); finished == 0 || watermark != at.UnixNano() {
			t.Fatalf("%s: finished=%d watermark=%d", step.name, finished, watermark)
		}
	}
}

func TestWakeOtherSourcesOverTheLimitOnlyUpdateTheCopy(t *testing.T) {
	for _, source := range []string{"calendar", "files"} {
		t.Run(source, func(t *testing.T) {
			s := wakeService(t)
			start := clock.Now().Add(-time.Hour)
			event := func(id string, edited time.Time) accounts.Item {
				return accounts.Item{ID: id, Version: "1", At: start.Add(3 * time.Hour), Edited: edited}
			}
			kept, gone := event("kept", start.Add(-time.Hour)), event("gone", start.Add(-time.Hour))
			wakeSync(t, s, source, start, []accounts.Item{kept, gone}, nil)
			if err := s.store.exec("UPDATE syncs SET finished=0"); err != nil {
				t.Fatal(err)
			}
			s.options.Items = 2
			added := event("added", start.Add(time.Minute))
			wakeSync(t, s, source, start.Add(5*time.Minute), []accounts.Item{kept, added, event("overflow", start)}, nil)
			if docs := wakeDocs(t, s, source); docs != "added kept" {
				t.Fatalf("copy=%q", docs)
			}
			if n := wakeCount(t, s); n != 0 {
				t.Fatalf("pending=%d", n)
			}
			if finished, watermark := wakeMarks(t, s, source); finished == 0 || watermark != start.UnixNano() {
				t.Fatalf("finished=%d watermark=%d", finished, watermark)
			}
			if source != "calendar" {
				return
			}
			// The next complete listing still finds both changes.
			wakeSync(t, s, source, start.Add(10*time.Minute), []accounts.Item{kept, added}, nil)
			if n := wakeCount(t, s); n != 2 {
				t.Fatalf("pending after a complete listing=%d", n)
			}
		})
	}
}

// wakeMail is listed like Gmail does: only its ID and version are known until it
// is fetched.
func wakeMail(id string, at time.Time, down *bool) accounts.Item {
	return accounts.Item{ID: id, Version: id, Fetch: func(_ context.Context, item *accounts.Item) error {
		if *down {
			return errors.New("unavailable")
		}
		item.Title, item.At = "Mail "+id, at
		return nil
	}}
}

func wakeNews(t *testing.T, s *Service) string {
	t.Helper()
	var news string
	if err := s.store.db.QueryRow("SELECT coalesce(group_concat(json_extract(data,'$.kind')||' '||json_extract(data,'$.title'),', '),'') FROM (SELECT data FROM pending ORDER BY id)").Scan(&news); err != nil {
		t.Fatal(err)
	}
	return news
}

func TestWakeOneFailedMailDoesNotHoldUpTheRest(t *testing.T) {
	for name, limit := range map[string]int{"complete": 5000, "at the limit": 4} {
		t.Run(name, func(t *testing.T) {
			s := wakeService(t)
			s.options.Items = limit
			start := clock.Now().Add(-time.Hour)
			up, down := false, true
			old, gone := wakeMail("old", start.Add(-time.Hour), &up), wakeMail("gone", start.Add(-2*time.Hour), &up)
			wakeSync(t, s, "mail", start, []accounts.Item{old, gone}, nil)

			failing := wakeMail("failing", start.Add(time.Minute), &down)
			// Old mail that comes into view and fails stays old once it is read.
			moved := wakeMail("moved", start.Add(-3*time.Hour), &down)
			fresh := wakeMail("fresh", start.Add(2*time.Minute), &up)
			later := wakeMail("later", start.Add(6*time.Minute), &up)
			first := []accounts.Item{fresh, failing, old, moved}
			second := []accounts.Item{later, fresh, failing, moved}
			if limit == 4 {
				first, second = append(first, gone), append(second, old)
			}
			for i, step := range []struct {
				listed     []accounts.Item
				down       bool
				docs, news string
			}{
				{first, true, "failing fresh moved old", "added Mail fresh"},
				{second, true, "failing fresh later moved", "added Mail fresh, added Mail later"},
				{second, false, "failing fresh later moved", "added Mail fresh, added Mail later, added Mail failing"},
				{second, false, "failing fresh later moved", "added Mail fresh, added Mail later, added Mail failing"},
			} {
				down = step.down
				at := start.Add(time.Duration(i+1) * 5 * time.Minute)
				wakeSync(t, s, "mail", at, step.listed, nil)
				if docs := wakeDocs(t, s, "mail"); docs != step.docs {
					t.Fatalf("sync %d: copy=%q want=%q", i, docs, step.docs)
				}
				if news := wakeNews(t, s); news != step.news {
					t.Fatalf("sync %d: news=%q want=%q", i, news, step.news)
				}
				if finished, watermark := wakeMarks(t, s, "mail"); finished == 0 || watermark != at.UnixNano() {
					t.Fatalf("sync %d: finished=%d watermark=%d", i, finished, watermark)
				}
			}
		})
	}
}

func TestWakeItemsUnreadInTheFirstCopyAreNoNews(t *testing.T) {
	for _, source := range []string{"mail", "files"} {
		s := wakeService(t)
		start := clock.Now().Add(-time.Hour)
		down := true
		items := []accounts.Item{wakeMail("undated", time.Time{}, &down)}
		wakeSync(t, s, source, start, items, nil)
		wakeSync(t, s, source, start.Add(5*time.Minute), items, nil)
		down = false
		wakeSync(t, s, source, start.Add(10*time.Minute), items, nil)
		if news := wakeNews(t, s); news != "" {
			t.Fatalf("%s: %q", source, news)
		}
	}
}

func TestWakeChangeOfAnUnreadItemIsReportedOnce(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	down := false
	file := wakeMail("file", start, &down)
	wakeSync(t, s, "files", start, []accounts.Item{file}, nil)
	file.Version, down = "2", true
	wakeSync(t, s, "files", start.Add(5*time.Minute), []accounts.Item{file}, nil)
	wakeSync(t, s, "files", start.Add(10*time.Minute), []accounts.Item{file}, nil)
	if news := wakeNews(t, s); news != "" {
		t.Fatalf("reported before it was read: %q", news)
	}
	down = false
	wakeSync(t, s, "files", start.Add(15*time.Minute), []accounts.Item{file}, nil)
	wakeSync(t, s, "files", start.Add(20*time.Minute), []accounts.Item{file}, nil)
	if news := wakeNews(t, s); news != "changed Mail file" {
		t.Fatalf("news=%q", news)
	}
}

func TestWakeListingErrorsKeepTheCopyAndTheWatermark(t *testing.T) {
	pageFailed := errors.New("page failed")
	for name, step := range map[string]struct {
		failing int
		listing error
	}{
		"listing":                       {0, pageFailed},
		"listing and one item":          {1, pageFailed},
		"twenty items, so all may fail": {20, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := wakeService(t)
			start := clock.Now().Add(-time.Hour)
			up, down := false, true
			old := wakeMail("old", start.Add(-time.Hour), &up)
			wakeSync(t, s, "mail", start, []accounts.Item{old}, nil)
			finished, _ := wakeMarks(t, s, "mail")

			items := []accounts.Item{wakeMail("fresh", start.Add(time.Minute), &up)}
			for i := range step.failing {
				items = append(items, wakeMail(fmt.Sprint(i), start.Add(-time.Hour), &down))
			}
			src := accounts.Source{ID: "mail", List: func(_ context.Context, _ *accounts.Client, emit func(accounts.Item) error) error {
				for _, item := range items {
					if err := emit(item); err != nil {
						return err
					}
				}
				return step.listing
			}}
			at := start.Add(5 * time.Minute)
			complete, err := s.syncListing(t.Context(), &accounts.Client{}, "g", src, at.UnixNano())
			if err == nil || complete || step.listing != nil && !errors.Is(err, step.listing) {
				t.Fatalf("complete=%v error=%v", complete, err)
			}
			if err := s.store.complete("g", "mail", at.UnixNano(), at, complete, err.Error()); err != nil {
				t.Fatal(err)
			}
			if docs := wakeDocs(t, s, "mail"); !strings.Contains(docs, "old") {
				t.Fatalf("a failed listing removed items: %q", docs)
			}
			if after, watermark := wakeMarks(t, s, "mail"); after != finished || watermark != start.UnixNano() {
				t.Fatalf("finished=%d watermark=%d", after, watermark)
			}
			if news := wakeNews(t, s); news != "" {
				t.Fatalf("news=%q", news)
			}
			down = false
			wakeSync(t, s, "mail", start.Add(10*time.Minute), append(items, old), nil)
			if news := wakeNews(t, s); news != "added Mail fresh" {
				t.Fatalf("news after the listing recovered=%q", news)
			}
		})
	}
}

// Gmail lists a mail by its ID alone. One that is gone, or refused, when it is
// fetched has no title, sender or date to report until a later sync can read it.
func TestWakeGmailRefusedAfterListing(t *testing.T) {
	for _, status := range []int{403, 404, 410} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s := wakeService(t)
			start := clock.Now().Add(-time.Hour)
			listed, refused := `{"id":"old"}`, true
			transport := &web{serve: func(w http.ResponseWriter, r *http.Request) {
				id, message := strings.CutPrefix(r.URL.Path, "/gmail/v1/users/me/messages/")
				at := start.Add(time.Minute)
				if id == "old" {
					at = start.Add(-time.Hour)
				}
				switch {
				case !message:
					_, _ = fmt.Fprintf(w, `{"messages":[%s]}`, listed)
				case id != "old" && refused:
					w.WriteHeader(status)
				default:
					_, _ = fmt.Fprintf(w, `{"internalDate":"%d","payload":{"headers":[{"name":"Subject","value":"Mail %s"},{"name":"From","value":"ana@example.com"}]}}`, at.UnixMilli(), id)
				}
			}}
			service, _ := accounts.Find("google")
			client := &accounts.Client{Service: service, Transport: transport, Token: func(context.Context, string) (string, error) { return "t", nil }}
			var reports []Change
			s.options.Notify = func(r ChangeReport) (ReportReceipt, error) {
				reports = append(reports, r.Items...)
				return ReportReceipt{Accepted: true, MessageID: "report"}, nil
			}
			runs := 0
			run := func() {
				t.Helper()
				at := start.Add(time.Duration(runs) * 5 * time.Minute)
				runs++
				complete, err := s.syncListing(t.Context(), client, "g", service.Sources[0], at.UnixNano())
				if err != nil || !complete {
					t.Fatalf("complete=%v error=%v", complete, err)
				}
				if err := errors.Join(s.store.complete("g", "mail", at.UnixNano(), at, complete, ""), s.report(Connection{ID: "g"})); err != nil {
					t.Fatal(err)
				}
			}
			run()
			// More than the twenty failures that would stop a sync.
			for i := range 25 {
				listed += fmt.Sprintf(`,{"id":"gone-%d"}`, i)
			}
			listed += `,{"id":"late"}`
			run()
			run()
			if len(reports) != 0 {
				t.Fatalf("reported mail that could not be read: %+v", reports)
			}
			listed, refused = `{"id":"old"},{"id":"late"}`, false
			run()
			run()
			if len(reports) != 1 || reports[0].ID != "late" || reports[0].Title != "Mail late" || reports[0].Sender != "ana@example.com" || reports[0].Kind != "added" || !reports[0].At.Equal(start.Add(time.Minute).Truncate(time.Millisecond)) {
				t.Fatalf("reports after the mail could be read: %+v", reports)
			}
			if docs := wakeDocs(t, s, "mail"); docs != "late old" {
				t.Fatalf("copy=%q", docs)
			}
		})
	}
}

// A refused body does not hold back an item whose listing already describes it.
func TestWakeRefusedBodyKeepsTheNewsOfTheListing(t *testing.T) {
	s := wakeService(t)
	start := clock.Now().Add(-time.Hour)
	wakeSync(t, s, "mail", start, nil, nil)
	fetched := 0
	mail := accounts.Item{ID: "outlook", Version: "1", Title: "Review", Author: "ana@example.com", At: start.Add(time.Minute), Fetch: func(context.Context, *accounts.Item) error {
		fetched++
		return &accounts.Error{Status: 404}
	}}
	wakeSync(t, s, "mail", start.Add(5*time.Minute), []accounts.Item{mail}, nil)
	wakeSync(t, s, "mail", start.Add(10*time.Minute), []accounts.Item{mail}, nil)
	if news := wakeNews(t, s); news != "added Review" || fetched != 1 {
		t.Fatalf("news=%q fetched=%d", news, fetched)
	}
}
