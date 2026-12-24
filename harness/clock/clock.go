//go:build !sim

// Package clock is where Kami gets the time for dates, stamps and schedules.
// A normal build uses the computer's clock and cannot set it. A build with the
// tag sim can: see clock_sim.go.
//
// Token expiry, network timeouts, heartbeats, save retries and process waits
// depend on the real world, so they keep using package time.
package clock

import "time"

// Timer is a [time.Timer]. The owner calls Stop or Reset when the work that a
// firing started is done, because simulated time stands still until then.
type Timer = time.Timer

// NewTimer returns a timer that sends the time on its channel after d.
func NewTimer(d time.Duration) *Timer { return time.NewTimer(d) }

// Now returns the current time.
func Now() time.Time { return time.Now() }

// Hold keeps simulated time still until release is called. A goroutine that
// hands work to another one uses it, so time cannot move on in between.
func Hold() (release func()) { return func() {} }
