//go:build sim

package connectors

import (
	"errors"
	"fmt"
	"time"

	"kami/harness/clock"
	"kami/thirdparty/accounts"
)

// SimulatedAccount is a Google account that exists only in Kami's own copy of
// it. It has no sign-in, so its syncs end before they ask Google anything.
type SimulatedAccount struct {
	Owner string // its address
	Mail  []accounts.Item
	// Calendar entries may start later than now. Everything else has happened.
	Calendar []accounts.Item
}

const simulatedService = "google"

// AddSimulated stores items as a sync does that found them in addition to
// those it had listed before. It returns the connection they belong to.
func (s *Service) AddSimulated(account SimulatedAccount) (string, error) {
	s.settings.Lock()
	defer s.settings.Unlock()
	now := clock.Now()
	for _, item := range account.Mail {
		if item.ID == "" || item.At.IsZero() || item.At.After(now) {
			return "", invalid(fmt.Sprintf("mail %q needs an id and a date that is not after %s", item.ID, now.Format(time.RFC3339)))
		}
	}
	for _, item := range account.Calendar {
		if item.ID == "" || item.At.IsZero() {
			return "", invalid(fmt.Sprintf("calendar entry %q needs an id and a start", item.ID))
		}
	}
	list, err := s.store.connections()
	if err != nil {
		return "", err
	}
	id := ""
	for _, c := range list {
		if c.Service != simulatedService {
			continue
		}
		grant, err := s.grant(c.ID)
		if err != nil {
			return "", err
		}
		if grant.Access != "" || grant.Refresh != "" {
			return "", invalid("the account " + c.ID + " is signed in, so its next sync would delete simulated items")
		}
		if c.Account != account.Owner {
			return "", invalid("the simulated account belongs to " + c.Account)
		}
		id = c.ID
	}
	if id == "" {
		service, _ := accounts.Find(simulatedService)
		c := Connection{ID: simulatedService, Service: simulatedService, Method: App, Name: service.Name, Account: account.Owner, Access: ReadOnly, Index: []string{"mail", "calendar"}, CreatedAt: now.UTC()}
		if err := s.store.add(c); err != nil {
			return "", err
		}
		if err := s.start(c); err != nil {
			return "", err
		}
		s.options.Changed()
		id = c.ID
	}
	run := time.Now().UnixNano() // As in syncAll, a number and not a date.
	for _, listed := range []struct {
		source string
		items  []accounts.Item
	}{{"mail", account.Mail}, {"calendar", account.Calendar}} {
		// What finish does not find in this run, it takes for deleted.
		if err := s.store.exec("UPDATE docs SET seen=? WHERE connection=? AND source=?", run, id, listed.source); err != nil {
			return "", err
		}
		var failed error
		for _, item := range listed.items {
			failed = errors.Join(failed, s.store.put(id, listed.source, item, run))
		}
		if err := errors.Join(failed, s.store.finish(id, listed.source, run, "")); err != nil {
			return "", err
		}
	}
	return id, nil
}
