package channels

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/internal/approvals"
)

// Overview is everything the settings page and the agent's tool show.
type Overview struct {
	Connections []Connection `json:"connections"`
	Channels    []Channel    `json:"channels"`
}

func (s *Service) Overview() (Overview, error) {
	connections, err := s.store.connections()
	if err != nil {
		return Overview{}, err
	}
	channels, err := s.store.channels("")
	if err != nil {
		return Overview{}, err
	}
	for i := range connections {
		connections[i] = s.describe(connections[i])
	}
	return Overview{Connections: connections, Channels: channels}, nil
}

func (s *Service) describe(c Connection) Connection {
	c.Status = "off"
	if l := s.link(c.ID); l != nil {
		l.mu.Lock()
		c.Status, c.Error, c.Username, c.Warning = l.status, l.problem, l.identity.Username, l.identity.Warning
		l.mu.Unlock()
	}
	return c
}

type ConnectionInput struct {
	Service string            `json:"service"`
	Name    *string           `json:"name"`
	Persona *string           `json:"persona"`
	Enabled *bool             `json:"enabled"`
	Guests  *bool             `json:"guests"`
	Tokens  map[string]string `json:"tokens"`
	// Unpair forgets the owner's account on the service and issues a new code.
	Unpair bool `json:"unpair"`
}

func apply(c *Connection, in ConnectionInput) error {
	if in.Name != nil {
		if c.Name = strings.TrimSpace(*in.Name); c.Name != cleanName(c.Name, "") || c.Name == "" {
			return fmt.Errorf("%w: a name has 1 to 80 characters", ErrInvalid)
		}
	}
	if in.Persona != nil {
		if c.Persona = strings.TrimSpace(*in.Persona); !validText(c.Persona) {
			return fmt.Errorf("%w: the description is too long", ErrInvalid)
		}
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.Guests != nil {
		c.Guests = *in.Guests
	}
	for name, value := range in.Tokens {
		if !slices.Contains(tokenNames(c.Service), name) || value == "" || len(value) > 4096 || strings.TrimSpace(value) != value {
			return fmt.Errorf("%w: enter a valid token", ErrInvalid)
		}
	}
	return nil
}

func validText(text string) bool { return utf8.ValidString(text) && len(text) <= 16<<10 }

func (s *Service) saveTokens(ctx context.Context, c Connection, tokens map[string]string) error {
	for name, value := range tokens {
		if err := s.options.Credentials.Set(ctx, secretRef(c.ID, name), value); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) AddConnection(ctx context.Context, in ConnectionInput) (Connection, error) {
	c := Connection{ID: uuid.NewString(), Service: in.Service, Name: "Kami", Enabled: true, PairCode: newPairCode(), CreatedAt: clock.Now().UTC()}
	names := tokenNames(in.Service)
	if len(names) == 0 {
		return c, fmt.Errorf("%w: unknown service", ErrInvalid)
	}
	if err := apply(&c, in); err != nil {
		return c, err
	}
	for _, name := range names {
		if in.Tokens[name] == "" {
			return c, fmt.Errorf("%w: a token is missing", ErrInvalid)
		}
	}
	s.settings.Lock()
	defer s.settings.Unlock()
	if err := s.saveTokens(ctx, c, in.Tokens); err != nil {
		return c, err
	}
	if err := s.store.saveConnection(c); err != nil {
		return c, err
	}
	if c.Enabled {
		s.connect(c)
	}
	return s.describe(c), nil
}

func (s *Service) UpdateConnection(ctx context.Context, id string, in ConnectionInput) (Connection, error) {
	s.settings.Lock()
	defer s.settings.Unlock()
	c, err := s.store.connection(id)
	if err != nil {
		return c, err
	}
	before := c
	if err := apply(&c, in); err != nil {
		return c, err
	}
	if in.Unpair {
		c.OwnerID, c.OwnerName, c.PairCode = "", "", newPairCode()
	}
	if err := s.saveTokens(ctx, c, in.Tokens); err != nil {
		return c, err
	}
	if in.Unpair {
		// The former account must not keep the owner's access.
		channels, err := s.store.channels(id)
		if err != nil {
			return c, err
		}
		for _, ch := range channels {
			if ch.Owner {
				if err := s.forget(ctx, ch.ID); err != nil {
					return c, err
				}
			}
		}
	}
	if err := s.store.saveConnection(c); err != nil {
		return c, err
	}
	switch {
	case !c.Enabled:
		s.disconnect(id)
	case !before.Enabled || len(in.Tokens) > 0:
		s.connect(c)
	}
	return s.describe(c), nil
}

func (s *Service) RemoveConnection(ctx context.Context, id string) error {
	s.settings.Lock()
	defer s.settings.Unlock()
	c, err := s.store.connection(id)
	if err != nil {
		return err
	}
	s.disconnect(id)
	channels, err := s.store.channels(id)
	if err != nil {
		return err
	}
	for _, ch := range channels {
		if err := s.forget(ctx, ch.ID); err != nil {
			return err
		}
	}
	for _, name := range tokenNames(c.Service) {
		if err := s.options.Credentials.Unset(ctx, secretRef(id, name)); err != nil {
			return err
		}
	}
	return s.store.deleteConnection(id)
}

func (s *Service) forget(ctx context.Context, id string) error {
	if s.options.Forget != nil {
		if err := s.options.Forget(ctx, id); err != nil {
			return err
		}
	}
	if s.options.Approvals != nil {
		if err := s.options.Approvals.Withdraw(approvals.Origin{Connection: id}, "The channel was removed."); err != nil {
			return err
		}
	}
	return s.store.deleteChannel(id)
}

// RemoveChannel forgets one chat. A later message there starts it afresh.
func (s *Service) RemoveChannel(ctx context.Context, id string) error {
	if _, err := s.store.channel(id); err != nil {
		return err
	}
	return s.forget(ctx, id)
}

type ChannelInput struct {
	Instructions *string `json:"instructions"`
	Status       *string `json:"status"`
	Reply        *string `json:"reply"`
	Grants       *Grants `json:"grants"`
	Topic        *string `json:"topic"` // Empty takes it out of its topic.
}

func (s *Service) UpdateChannel(id string, in ChannelInput) (Channel, error) {
	return s.store.updateChannel(id, func(_ *sql.Tx, c *Channel) error {
		if c.Owner && (in.Grants != nil || in.Reply != nil || in.Status != nil) {
			return fmt.Errorf("%w: your own chat always has full access", ErrInvalid)
		}
		if in.Instructions != nil {
			if c.Instructions = strings.TrimSpace(*in.Instructions); !validText(c.Instructions) {
				return fmt.Errorf("%w: the instructions are too long", ErrInvalid)
			}
			if c.Status == Pending && c.Instructions != "" {
				c.Status = Active
			}
		}
		if in.Status != nil {
			if *in.Status != Active && *in.Status != Muted {
				return fmt.Errorf("%w: unknown status", ErrInvalid)
			}
			c.Status, c.Left = *in.Status, false
		}
		if in.Reply != nil {
			if !slices.Contains([]string{Mentions, All, OwnerOnly}, *in.Reply) {
				return fmt.Errorf("%w: unknown reply mode", ErrInvalid)
			}
			c.Reply = *in.Reply
		}
		// A channel can stay in a topic that was archived since.
		if in.Topic != nil && *in.Topic != c.Topic {
			if *in.Topic != "" {
				if s.options.CheckTopic == nil {
					return fmt.Errorf("%w: topics are not available here", ErrInvalid)
				}
				if err := s.options.CheckTopic(*in.Topic); err != nil {
					return fmt.Errorf("%w: %w", ErrInvalid, err)
				}
			}
			c.Topic = *in.Topic
		}
		if in.Grants != nil {
			next := *in.Grants
			next.Connectors = slices.Clone(next.Connectors)
			if next.Connectors == nil {
				next.Connectors = []string{}
			}
			slices.Sort(next.Connectors)
			next.Connectors = slices.Compact(next.Connectors)
			if len(next.Connectors) > 64 || slices.ContainsFunc(next.Connectors, func(name string) bool { return name == "" || len(name) > 64 }) {
				return fmt.Errorf("%w: unknown connected account", ErrInvalid)
			}
			if next.Memory != c.Grants.Memory || next.Computer != c.Grants.Computer || !slices.Equal(next.Connectors, c.Grants.Connectors) {
				// What the agent has read stays in its session, so different
				// access always starts another one.
				c.Grants, c.reset = next, true
			}
		}
		return nil
	})
}

// Channel returns one channel, with its current grants.
func (s *Service) Channel(id string) (Channel, error) { return s.store.channel(id) }

func (s *Service) Messages(id string, before int64, limit int) ([]Message, error) {
	if _, err := s.store.channel(id); err != nil {
		return nil, err
	}
	return s.store.recent(id, before, min(max(limit, 1), 200))
}

// postable checks a message for a channel and trims it.
func (s *Service) postable(id, text string) (Channel, string, error) {
	ch, err := s.store.channel(id)
	if err != nil {
		return ch, "", err
	}
	if text = strings.TrimSpace(text); text == "" || !validText(text) {
		return ch, "", fmt.Errorf("%w: write 1 to 16,000 characters", ErrInvalid)
	}
	if s.link(ch.ConnectionID) == nil {
		return ch, "", errors.New("this connection is turned off")
	}
	return ch, text, nil
}

// Post writes to a chat for the owner.
func (s *Service) Post(id, text string) error {
	ch, text, err := s.postable(id, text)
	if err != nil {
		return err
	}
	limit := s.limits(ch.ConnectionID).Text
	rows := []outgoing{}
	for _, part := range split(text, limit) {
		rows = append(rows, outgoing{id: uuid.NewString(), Text: part, Notice: true})
	}
	if err := s.store.tx(func(tx *sql.Tx) error { return enqueue(tx, ch.ConnectionID, ch.ID, rows...) }); err != nil {
		return err
	}
	s.flush(ch.ConnectionID)
	return nil
}
