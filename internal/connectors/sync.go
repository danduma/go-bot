package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"kami/harness/clock"
	"kami/harness/failure"
	"kami/thirdparty/accounts"
)

// errFull stops a listing that reached the limit of its source.
var errFull = errors.New("source is full")

// limitPause is how long a connection waits after its service has asked to slow
// down. Many limits are per minute. It then goes on where it stopped.
var limitPause = time.Minute

// patience is the longest pause that a sync takes in its place. For a longer
// one it ends, because only two connections sync at a time.
const patience = 2 * time.Second

func limited(err error) bool {
	var refused *accounts.Error
	return errors.As(err, &refused) && refused.Status == http.StatusTooManyRequests
}

// follow keeps the searchable copy of one connection current. release ends the
// hold on the clock under which it was started.
func (s *Service) follow(id string, l *live, release func()) {
	timer := clock.NewTimer(0)
	rest := limitPause
	defer func() {
		timer.Stop()
		release()
		s.mu.Lock()
		defer s.mu.Unlock()
		select {
		case release := <-l.sync:
			release()
		default:
		}
		l.sync = nil // A later request finds nobody and holds nothing.
	}()
	for {
		select {
		case <-l.ctx.Done():
			return
		case next := <-l.sync:
			release() // Already done, except for the hold of the start.
			release = next
		case <-timer.C:
		}
		// Two connections at a time leave the computer usable.
		select {
		case <-l.ctx.Done():
			return
		case s.slots <- struct{}{}:
		}
		s.mark(l, true)
		before := l.stored.Load()
		err := s.syncAll(l, id)
		s.mark(l, false)
		<-s.slots
		if err != nil && l.ctx.Err() == nil {
			s.options.Log.Warn("index a connection", "connection", id, "error", err)
			failure.Report(l.ctx, err, "indexing connection %s", id)
		}
		if limited(err) && rest < s.options.Every {
			timer.Reset(rest)
			if rest *= 2; l.stored.Load() > before {
				rest = limitPause // It gets on, a little with each run.
			}
		} else {
			timer.Reset(s.pause())
			rest = limitPause
		}
		release()
	}
}

func (s *Service) mark(l *live, syncing bool) {
	s.mu.Lock()
	l.syncing = syncing
	s.mu.Unlock()
}

func refusedSignIn(err error) bool {
	var rejected *accounts.Rejected
	var refused *accounts.Error
	return errors.As(err, &rejected) || errors.As(err, &refused) && refused.Status == 401
}

func (s *Service) syncAll(l *live, id string) error {
	ctx := l.ctx
	c, err := s.store.connection(id)
	if err != nil {
		return err
	}
	if c.Method == App {
		if g, err := s.grant(id); err != nil || g.Refresh == "" && !usable(g, "") {
			return err // It waits for the user to sign in.
		}
	}
	client, err := s.client(c)
	if err != nil {
		return err
	}
	client.Wait = func(ctx context.Context, d time.Duration) error {
		if d > patience {
			return accounts.ErrTooLong
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	var all error
	for _, source := range client.Service.Sources {
		if !slices.Contains(c.Index, source.ID) {
			continue
		}
		// A number for this run, not a date. Simulated time may stand still
		// between two runs, and equal numbers would keep deleted items.
		run := time.Now().UnixNano()
		err := s.syncSource(l, client, id, source, run)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		failure := ""
		if err != nil {
			failure = clip(s.options.Credentials.Redact(err.Error()), 400)
		}
		all = errors.Join(all, err, s.store.finish(id, source.ID, run, failure))
		if refusedSignIn(err) {
			break
		}
	}
	// A refused sign-in is the user's to repair, so it shows on the connection.
	text := ""
	if refusedSignIn(all) {
		text = clip(s.options.Credentials.Redact(all.Error()), 400)
	}
	if text != c.Error {
		_, err := s.store.update(id, func(c *Connection) error { c.Error = text; return nil })
		all = errors.Join(all, err)
	}
	return all
}

// syncSource compares a listing with the index and fetches what changed.
func (s *Service) syncSource(l *live, client *accounts.Client, id string, source accounts.Source, run int64) error {
	ctx, cancel := context.WithCancelCause(l.ctx)
	defer cancel(nil)
	jobs := make(chan accounts.Item)
	var workers sync.WaitGroup
	var mu sync.Mutex
	missed := 0
	for range fetchers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for item := range jobs {
				if err := item.Fetch(ctx, &item); err != nil {
					var refused *accounts.Error
					switch {
					case ctx.Err() != nil:
						continue
					case refusedSignIn(err):
						cancel(err)
						continue
					case errors.As(err, &refused) && refused.Status == 429:
						// The rest would be refused too. The next run continues here.
						cancel(err)
						continue
					case errors.As(err, &refused) && refused.Status < 500:
						// This one item cannot be read. Its name still helps.
					default:
						// Try it again next time, unless everything fails.
						item.Version = ""
						mu.Lock()
						missed++
						enough := missed >= 20
						mu.Unlock()
						if enough {
							cancel(err)
							continue
						}
					}
				}
				if err := s.store.put(id, source.ID, item, run); err != nil {
					cancel(err)
				} else {
					l.stored.Add(1)
				}
			}
		}()
	}
	count := 0
	err := source.List(ctx, client, func(item accounts.Item) error {
		if count++; count > s.options.Items {
			return errFull
		}
		if item.Version == "" && item.Fetch == nil {
			digest := sha256.Sum256([]byte(item.Title + "\x00" + item.Text + "\x00" + item.At.String()))
			item.Version = hex.EncodeToString(digest[:])
		}
		same, err := s.store.unchanged(id, source.ID, item, run)
		if err != nil || same {
			return err
		}
		if item.Fetch == nil {
			return s.store.put(id, source.ID, item, run)
		}
		select {
		case jobs <- item:
			return nil
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	})
	close(jobs)
	workers.Wait()
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if errors.Is(err, errFull) {
		return nil
	}
	return err
}
