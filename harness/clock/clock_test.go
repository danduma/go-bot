package clock_test

import (
	"go/importer"
	"go/token"
	"go/types"
	"slices"
	"testing"
	"time"

	"kami/harness/clock"
)

// The source importer builds without tags, so this also guards a sim test run.
func TestNormalBuildCannotSetTheClock(t *testing.T) {
	built, err := importer.ForCompiler(token.NewFileSet(), "source", nil).Import("kami/harness/clock")
	if err != nil {
		t.Fatal(err)
	}
	names := built.Scope().Names()
	if !slices.Equal(names, []string{"Hold", "NewTimer", "Now", "Timer"}) {
		t.Fatalf("a normal build has %v", names)
	}
	for _, name := range names {
		if _, variable := built.Scope().Lookup(name).(*types.Var); variable {
			t.Fatalf("%s can be replaced", name)
		}
	}
}

// Without Start, both builds behave like package time.
func TestRealTime(t *testing.T) {
	before := time.Now()
	if now := clock.Now(); now.Before(before) || time.Since(now) > time.Minute {
		t.Fatalf("now is %s", now)
	}
	clock.Hold()()
	for _, delay := range []time.Duration{-time.Second, 0, time.Millisecond} {
		timer := clock.NewTimer(delay)
		<-timer.C
		if timer.Stop() {
			t.Fatal("a received timer was still active")
		}
		timer.Reset(time.Millisecond)
		<-timer.C
	}
	timer := clock.NewTimer(time.Hour)
	if !timer.Reset(2*time.Hour) || !timer.Stop() || timer.Stop() {
		t.Fatal("wrong report of an active timer")
	}
}
