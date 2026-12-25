//go:build sim

package apps

import (
	"testing"
	"time"

	"kami/harness/clock"
	"kami/internal/modeldata"
)

func TestAskUseOfTheLast30Days(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	s, _ := testStore(t)
	app := newTestApp(t, s)
	count := func(tokens int64) {
		t.Helper()
		if err := s.countAsk(t.Context(), app.ID, &modeldata.ModelUsage{TotalTokens: tokens}); err != nil {
			t.Fatal(err)
		}
	}
	count(1)
	advance := func(days int, last, total int64) {
		t.Helper()
		if err := clock.Advance(t.Context(), start.AddDate(0, 0, days), nil); err != nil {
			t.Fatal(err)
		}
		if report, err := s.AskUsage(t.Context(), app.ID); err != nil || report.Last30Days.TotalTokens != last || report.Total.TotalTokens != total {
			t.Fatalf("day %d: %+v %v", days, report, err)
		}
	}
	advance(1, 1, 1)
	count(10)
	advance(29, 11, 11)
	advance(30, 10, 11)
	advance(31, 0, 11)
}
