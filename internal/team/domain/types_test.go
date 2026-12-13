package domain

import "testing"

func TestOwnReplyCannotSkipConcurrentMessage(t *testing.T) {
	b := Binding{HistoryStart: 1}
	b.Cover(1, 2, 3, 4, 5)
	b.Cover(7)
	if b.CoveredThrough != 5 || b.Covers(6) || !b.Covers(7) {
		t.Fatalf("skipped unread message: %+v", b)
	}
	b.Cover(6)
	if b.CoveredThrough != 7 || len(b.CoveredRanges) != 0 {
		t.Fatalf("failed to close gap: %+v", b)
	}
}
