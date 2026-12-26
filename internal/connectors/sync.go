package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"kami/harness/clock"
	"kami/harness/failure"
	"kami/thirdparty/accounts"
)

// errFull stops a listing that reached the limit of its source.
var errFull = errors.New("source is full")

// follow keeps the searchable copy of one connection current. release ends the
// hold on the clock under which it was started.
func (s *Service) follow(id string, l *live, release func()) {
	due := map[string]time.Time{}
	timer := clock.NewTimer(0)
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
		force := false
		select {
		case <-l.ctx.Done():
			return
		case next := <-l.sync:
			force = true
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
		err := s.syncDue(l.ctx, id, due, force)
		s.mark(l, false)
		<-s.slots
		if err != nil && l.ctx.Err() == nil {
			s.options.Log.Warn("index a connection", "connection", id, "error", err)
			failure.Report(l.ctx, err, "indexing connection %s", id)
		}
		timer.Reset(s.nextSync(due))
		release()
	}
}

// Refresh looks for changes in these connections now, and returns when what it found has
// been reported. Without ids it takes all of them. A connection that nothing follows, such
// as a tool server, has no copy to refresh.
func (s *Service) Refresh(ctx context.Context, ids ...string) error {
	type request struct{ done, gone <-chan struct{} }
	var requests []request
	s.mu.Lock()
	if len(ids) == 0 {
		ids = slices.Collect(maps.Keys(s.live))
	}
	for _, id := range ids {
		l := s.live[id]
		if l == nil || l.sync == nil {
			continue
		}
		hold, done := clock.Hold(), make(chan struct{})
		release := sync.OnceFunc(func() { hold(); close(done) })
		select {
		case waiting := <-l.sync: // One run answers both, and has not begun yet.
			mine := release
			release = func() { waiting(); mine() }
		default:
		}
		l.sync <- release // There is room: whoever else sends holds mu too.
		requests = append(requests, request{done, l.ctx.Done()})
	}
	s.mu.Unlock()
	for _, each := range requests {
		select {
		case <-each.done:
		case <-each.gone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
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

func (s *Service) syncAll(ctx context.Context, id string) error {
	return s.syncDue(ctx, id, map[string]time.Time{}, true)
}

func (s *Service) sourceEvery(source string) time.Duration {
	if source == "mail" || source == "calendar" {
		return 5 * time.Minute
	}
	if s.options.Every > 0 {
		return s.options.Every
	}
	return 30 * time.Minute
}

func (s *Service) nextSync(due map[string]time.Time) time.Duration {
	pause := s.pause()
	if s.syncAtArrival() {
		return pause
	}
	now := clock.Now()
	for source, at := range due {
		delay := at.Sub(now)
		// A missing sign-in may prevent a due source from running. Retry at its
		// normal interval rather than spinning on the expired deadline.
		if delay <= 0 {
			delay = s.sourceEvery(source)
		}
		pause = min(pause, delay)
	}
	return pause
}

func (s *Service) syncDue(ctx context.Context, id string, due map[string]time.Time, force bool) error {
	c, err := s.store.connection(id)
	if err != nil {
		return err
	}
	var g accounts.Grant
	if c.Method == App {
		if g, err = s.grant(id); err != nil || g.Refresh == "" && !usable(g, "") {
			return err // It waits for the user to sign in.
		}
	}
	client, err := s.client(c)
	if err != nil {
		return err
	}
	var all error
	for _, source := range client.Service.Sources {
		if !slices.Contains(c.Index, source.ID) || c.Method == App && !readable(client.Service, c, g, source.ID) {
			continue
		}
		if !force && !s.syncAtArrival() && clock.Now().Before(due[source.ID]) {
			continue
		}
		started := clock.Now()
		// A number for this run, not a date. Simulated time may stand still
		// between two runs, and equal numbers would keep deleted items.
		run := time.Now().UnixNano()
		complete, err := s.syncListing(ctx, client, id, source, run)
		due[source.ID] = clock.Now().Add(s.sourceEvery(source.ID))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		failure := ""
		if err != nil {
			failure = clip(s.options.Credentials.Redact(err.Error()), 400)
		}
		all = errors.Join(all, err, s.store.complete(id, source.ID, run, started, complete, failure))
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
	return errors.Join(all, s.report(c))
}

// syncSource compares a listing with the index and fetches what changed.
func (s *Service) syncSource(ctx context.Context, client *accounts.Client, id string, source accounts.Source, run int64) error {
	_, err := s.syncListing(ctx, client, id, source, run)
	return err
}

// syncListing reports whether it saw everything. A listing that stopped at the
// item limit is not complete, but it is no error either. Neither are a few items
// that could not be fetched: they are stored without a version, so the next run
// fetches them again.
func (s *Service) syncListing(ctx context.Context, client *accounts.Client, id string, source accounts.Source, run int64) (bool, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer client.Close()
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
						// This one item cannot be read. Its name still helps. Mail
						// that is listed by its ID alone has none: try it again.
						if item.Title == "" && item.At.IsZero() {
							item.Version = ""
						}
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
			digest := sha256.Sum256([]byte(item.Title + "\x00" + item.Text + "\x00" + item.At.String() + "\x00" + fmt.Sprint(item.Ends, item.WholeDay, item.Free, item.Edited, item.Series)))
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
		return false, cause
	}
	if errors.Is(err, errFull) {
		return false, nil
	}
	return err == nil, err
}
