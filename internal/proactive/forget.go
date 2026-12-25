package proactive

import "kami/harness/memory"

// The background Agent reads what its planned work is for, so what has to be forgotten
// goes from there too.

// PreviewForget tells what ForgetApproved would remove, and changes nothing.
func (s *Service) PreviewForget(phrases memory.Phrases) []memory.NoteCut {
	state := s.Snapshot()
	return state.forget(phrases)
}

// ForgetApproved removes the phrases from the arrangements. If there is more to remove
// than these cuts, nothing is changed and the error is memory.ErrChanged.
func (s *Service) ForgetApproved(phrases memory.Phrases, cuts []memory.NoteCut) ([]memory.NoteCut, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.snapshotLocked()
	gone := next.forget(phrases)
	if len(gone) == 0 {
		return nil, nil
	}
	if !memory.Approved(gone, cuts) {
		return nil, memory.ErrChanged
	}
	return gone, s.saveLocked(next)
}

// forget edits a copy of the state. An arrangement goes if nothing is left of its purpose.
func (s *State) forget(phrases memory.Phrases) (gone []memory.NoteCut) {
	edit := func(item *Progress) memory.NoteCut {
		cut, purpose := memory.NoteCut{Path: "progress:" + item.ID, Title: "Planned for " + item.At}, item.Purpose
		if cut.Take(phrases, &item.Purpose); len(cut.Texts) > 0 && item.Purpose == "" {
			cut.TakeAll(purpose)
		}
		return cut
	}
	s.Progress, gone = memory.ForgetRows(s.Progress, edit)
	// The work going on now retires the arrangements that are equal to these.
	s.ActiveProgress, _ = memory.ForgetRows(s.ActiveProgress, edit)
	return gone
}
