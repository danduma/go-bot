//go:build sim

package hostruntime

import (
	"fmt"
	"slices"

	"kami/harness/interaction"
	sessionformat "kami/harness/session"
)

// Work is what the Sessions of a Host are doing. The simulator lets time pass
// only when nothing is done, or when everything that is waits for the owner.
type Work struct {
	Busy    []string
	Waiting []WaitingQuestion
	// Wakes grows with every wake of a driver. Two looks with an equal number
	// had no turn in between that started and ended unseen.
	Wakes uint64
}

// WaitingQuestion holds up a turn until the owner answers it or its time is up.
type WaitingQuestion struct {
	SessionID string `json:"chat"`
	interaction.Pending
}

// Work fails if a Session has broken down, since it will then never be done.
func (h *NativeHost) Work() (Work, error) {
	h.mu.Lock()
	out := Work{}
	for id := range h.operations {
		out.Busy = append(out.Busy, "chat "+id+" is being opened or closed")
	}
	sessions := make(map[string]*NativeRuntime, len(h.sessions))
	for id, runtime := range h.sessions {
		sessions[id] = runtime
	}
	h.mu.Unlock()
	for id, runtime := range sessions {
		wakes := runtime.kicked.Load()
		out.Wakes += wakes
		activity, err := runtime.Activity()
		if err != nil {
			return out, fmt.Errorf("chat %s: %w", id, err)
		}
		if failure := runtime.TerminationError(); failure != nil {
			return out, fmt.Errorf("chat %s has failed: %w", id, failure)
		}
		if activity.Idle && runtime.rests() {
			continue
		}
		questions := runtime.holdingQuestions()
		if len(questions) == 0 {
			out.Busy = append(out.Busy, "chat "+id+" is working")
		}
		for _, question := range questions {
			out.Waiting = append(out.Waiting, WaitingQuestion{SessionID: id, Pending: question})
		}
	}
	slices.Sort(out.Busy)
	slices.SortFunc(out.Waiting, func(a, b WaitingQuestion) int {
		if a.SessionID+a.CallID < b.SessionID+b.CallID {
			return -1
		}
		return 1
	})
	return out, nil
}

// rests reports that the driver has nothing left to look at. Activity says
// idle as soon as a turn has ended, and before the driver has seen a wake, but
// it can still start another turn then.
func (r *NativeRuntime) rests() bool { return r.served.Load() == r.kicked.Load() }

// holdingQuestions returns the questions that the running turn waits for, if
// the Session does nothing else. A tool that asks runs alone in its turn.
func (r *NativeRuntime) holdingQuestions() []interaction.Pending {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeCancel == nil || r.compactDone != nil || r.stopping || r.live.Questions == nil {
		return nil
	}
	if r.live.Resource.Jobs != nil {
		if active, _ := r.live.Resource.Jobs.Activity(); active {
			return nil
		}
	}
	if r.children != nil {
		if active, _ := r.children.Activity(); active {
			return nil
		}
	}
	return slices.DeleteFunc(r.live.Questions.Pending(), func(p interaction.Pending) bool { return p.State != "open" })
}

// OpenTurnStart identifies the turn that is running by where it starts in the
// journal. It is called from within that turn, so it takes no lock.
func (r *NativeRuntime) OpenTurnStart() (start uint64, open bool) {
	session := r.written.Load()
	if session == nil {
		return 0, false
	}
	boundary := session.TurnBoundary(sessionformat.LiveCut)
	return boundary.OpenTurnStartSeq, boundary.Open
}
