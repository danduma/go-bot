//go:build sim

package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
)

// The weather and the calendar are synthetic, and follow the simulated clock. Asking a
// model fails the job, so the day also shows that none was needed.
func TestDashboardStaysRightForADay(t *testing.T) {
	start := time.Date(2031, 3, 4, 0, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	f := newJobFixture(t, runNode)
	temperature := func(at time.Time) int { return at.Hour()*10 + at.Minute()/15 }
	meeting := func(at time.Time) string { return fmt.Sprintf("Meeting %d", at.Hour()/6) }
	fetch, weather, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"temperature":%d}`, temperature(clock.Now().UTC()))
	})
	f.options.Fetch = fetch
	f.options.Tools = func(context.Context, JobProcess) ([]agent.Tool, error) {
		return []agent.Tool{jobTool{"calendar", func() string { return fmt.Sprintf("[%q]", meeting(clock.Now().UTC())) }}}, nil
	}
	app := newTestApp(t, f.store)
	f.start()
	f.publish(app.ID, map[string]string{"kami.json": everyQuarter, "jobs/refresh.mjs": `
const { temperature } = await (await kami.fetch('` + weather + `')).json()
const events = JSON.parse(await kami.tools.call('calendar'))
await kami.records.collection('today').put({ temperature, events }, 'now')
`})
	for step := 1; step <= 24*4; step++ {
		at := start.Add(time.Duration(step) * 15 * time.Minute)
		if err := clock.Advance(t.Context(), at, nil); err != nil {
			t.Fatal(err)
		}
		record, err := f.store.GetRecord(t.Context(), app.ID, "today", "now")
		if err != nil {
			t.Fatal(at, err)
		}
		var got struct {
			Temperature int
			Events      []string
		}
		if err := json.Unmarshal(record.Value, &got); err != nil {
			t.Fatal(err)
		}
		if got.Temperature != temperature(at) || len(got.Events) != 1 || got.Events[0] != meeting(at) {
			t.Fatalf("at %s the dashboard shows %s", at, record.Value)
		}
	}
	if runs, reports := f.counts(); runs != 1+24*4 || reports != 0 {
		t.Fatalf("%d runs, %d reports", runs, reports)
	}
	if usage, err := f.store.AskUsage(t.Context(), app.ID); err != nil || usage.Total.Calls != 0 {
		t.Fatalf("%+v %v", usage, err)
	}
}
