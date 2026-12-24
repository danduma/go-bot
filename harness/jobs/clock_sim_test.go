//go:build sim

package jobs

import (
	"context"
	"testing"
	"time"

	"kami/harness/clock"
)

func TestJobDatesFollowTheSimulatedClock(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	r, err := New(context.Background(), 1, 1024, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(context.Background())
	finish := make(chan struct{})
	job, err := r.Start("bash", "report", func(context.Context, func([]byte)) (int, error) {
		<-finish
		return 0, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	end := start.Add(3 * time.Hour)
	if err := clock.Advance(t.Context(), end, nil); err != nil {
		t.Fatal(err)
	}
	close(finish)
	job, err = r.WaitForModel(t.Context(), job.ID, 10*time.Second)
	if err != nil || !job.StartedAt.Equal(start) || !job.FinishedAt.Equal(end) {
		t.Fatalf("%+v %v", job, err)
	}
}
