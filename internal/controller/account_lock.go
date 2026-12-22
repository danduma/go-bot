package controller

import (
	"context"
	"sync"
)

// accountLocks serializes starts, stops and endpoint changes of one account.
// Accounts never wait for each other, and a caller that leaves stops waiting.
type accountLocks struct {
	mu   sync.Mutex
	held map[string]*accountLock
}

type accountLock struct {
	slot  chan struct{}
	users int
}

func (l *accountLocks) lock(ctx context.Context, id string) (unlock func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	lock := l.held[id]
	if lock == nil {
		if l.held == nil {
			l.held = map[string]*accountLock{}
		}
		lock = &accountLock{slot: make(chan struct{}, 1)}
		l.held[id] = lock
	}
	lock.users++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		if lock.users--; lock.users == 0 {
			delete(l.held, id)
		}
		l.mu.Unlock()
	}
	select {
	case lock.slot <- struct{}{}:
		return func() { <-lock.slot; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}
