//go:build sim

package interaction

import (
	"errors"
	"testing"
	"time"

	"kami/harness/clock"
)

func TestTimedQuestionWaitsOnTheSimulatedClock(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	questions := NewNativeQuestions()
	questions.Enable()
	defer questions.Close()
	batch := []Question{{ID: "choice", Question: "Choose?", Options: []Option{{Label: "A"}}}}
	returned := make(chan error, 1)
	ask := func(id string) {
		go func() {
			_, continued, err := questions.AskTimed(t.Context(), 1, 1, id, batch, 2*time.Minute)
			if err == nil && !continued {
				err = errors.New("the question was answered")
			}
			returned <- err
		}()
		for len(questions.Pending()) == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	ask("unanswered")
	if err := clock.Advance(t.Context(), start.Add(119*time.Second), nil); err != nil {
		t.Fatal(err)
	}
	if view := questions.Pending(); len(view) != 1 || view[0].State != "open" {
		t.Fatalf("%+v", view)
	}
	if err := clock.Advance(t.Context(), start.Add(2*time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	if view := questions.Pending(); len(view) != 1 || view[0].State != "continued" {
		t.Fatalf("%+v", view)
	}
	if err := <-returned; err != nil {
		t.Fatal(err)
	}
}
