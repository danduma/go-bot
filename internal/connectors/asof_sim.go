//go:build sim

package connectors

import (
	"context"
	"errors"
	"fmt"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
	"kami/internal/connectors/asof"
	"kami/internal/credentials"
	"kami/thirdparty/accounts"
)

// fetchers is one here: items get their numbers in the order in which they are
// stored, and with several at work chance would decide on it.
const fetchers = 1

// SavedSignIn is a sign-in that the owner made outside this Host.
type SavedSignIn struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Refresh      string `json:"refresh"`
}

// inbox is the owner's saved account, if this simulation has it.
func (s *Service) inbox() *asof.Gate {
	gate, _ := s.options.Transport.(*asof.Gate)
	return gate
}

// pause lets Kami see each mail when it arrives. In between nothing changes,
// so the regular syncs would find nothing.
func (s *Service) pause() time.Duration {
	if gate := s.inbox(); gate != nil {
		now := clock.Now()
		if next := gate.Next(now); next.After(now) {
			return next.Sub(now)
		}
	}
	return s.options.Every
}

// refused records a change that Kami wanted to make, in full.
func (s *Service) refused(ctx context.Context, c Connection, a apiArgs, in accounts.Request) {
	gate := s.inbox()
	if gate == nil {
		return
	}
	call, _ := agent.ToolCallIDFromContext(ctx)
	gate.Wanted(map[string]any{"connection": c.ID, "call": call, "method": in.Method, "url": in.URL, "query": in.Query, "headers": in.Header, "body": string(in.Body), "bodyFile": a.BodyFile, "reason": a.Reason})
}

// OpenInbox connects the saved account, read-only, and makes sure that the
// sign-in can do nothing else. Call it before Start. A Host that has the
// connection already needs no sign-in.
func (s *Service) OpenInbox(ctx context.Context, in *SavedSignIn) error {
	gate := s.inbox()
	if gate == nil {
		return nil
	}
	service, _ := accounts.Find(simulatedService)
	c, err := s.store.connection(simulatedService)
	if errors.Is(err, ErrNotFound) {
		if in == nil {
			return errors.New("the saved account needs a sign-in")
		}
		c = Connection{ID: simulatedService, Service: simulatedService, Method: App, Name: service.Name, Account: gate.Owner(), Access: ReadOnly,
			Values: map[string]string{"clientId": in.ClientID}, Index: []string{"mail", "calendar"}, CreatedAt: clock.Now().UTC()}
		err = s.store.add(c)
	}
	if err != nil {
		return err
	}
	if c.Account != gate.Owner() || c.Access != ReadOnly {
		return errors.New("this Host is connected to another account, or not only for reading")
	}
	if in != nil {
		if err := s.options.Credentials.Set(ctx, reference(c.ID, "clientSecret"), in.ClientSecret); err != nil {
			return err
		}
		if _, err := s.options.Credentials.ModifyRecord(ctx, record(c.ID), func(*credentials.Record) (*credentials.Record, error) {
			return encodeGrant(accounts.Grant{Refresh: in.Refresh, Label: gate.Owner()}), nil
		}); err != nil {
			return err
		}
	}
	// Google says what a sign-in permits only when it renews it.
	grant, err := s.grant(c.ID)
	if err != nil {
		return err
	}
	if _, err := s.token(ctx, c.ID, grant.Access); err != nil {
		return fmt.Errorf("renew the saved sign-in: %w", err)
	}
	return gate.Checked()
}

// Saved inboxes sync at each recorded arrival, even between regular intervals.
func (s *Service) syncAtArrival() bool { return s.inbox() != nil }
