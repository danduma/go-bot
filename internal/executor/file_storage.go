package executor

import (
	"context"
	"errors"

	"kami/harness/assembly"
	"kami/harness/session"
)

// NativeFileStorage binds one Agent Session to the standalone cloud
// computer's local v4 JSONL backend.
type NativeFileStorage struct {
	Store     sessionformat.FileStore
	SessionID string
}

var _ assembly.NativeStorage = NativeFileStorage{}
var _ assembly.NativePreparedStorage = NativeFileStorage{}

func (s NativeFileStorage) CreatePreparedNative(ctx context.Context, header sessionformat.Header, events []sessionformat.Event) (sessionformat.EventJournal, error) {
	if header.ID != s.SessionID {
		return nil, errors.New("local Session storage ID mismatch")
	}
	return s.Store.CreatePrepared(ctx, header, events)
}

func (s NativeFileStorage) CreateNative(ctx context.Context, header sessionformat.Header) (sessionformat.EventJournal, error) {
	if header.ID != s.SessionID {
		return nil, errors.New("local Session storage ID mismatch")
	}
	return s.Store.Create(ctx, header)
}

func (s NativeFileStorage) OpenNative(ctx context.Context) (sessionformat.EventJournal, sessionformat.PhysicalArtifact, error) {
	return s.Store.Open(ctx, s.SessionID)
}
