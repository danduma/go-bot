package connectors

import (
	"fmt"
	"slices"
	"strings"

	"kami/thirdparty/accounts"
)

// The owner chooses the parts of an account, such as mail without the calendar, and
// the service then allows them or not. Kami uses only what is both chosen and
// allowed. Either side can change at any time: the rest of the account goes on.

// Permission is one part of an account as the apps show it.
type Permission struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Chosen is the owner's choice in Kami, and Allowed what the service gave.
	Chosen  bool `json:"chosen"`
	Allowed bool `json:"allowed"`
	// Changes says that the service lets Kami make changes too, which Access governs.
	Changes bool `json:"changes"`
	// Missing says that Kami needs another sign-in to do what the owner chose.
	Missing bool `json:"missing,omitempty"`
}

// chosen lists the parts of a connection that the owner wants Kami to use.
func (c Connection) chosen(service accounts.Service) []string {
	ids := []string{}
	for _, part := range service.Parts() {
		// A connection from before the choice existed has all of them.
		if len(c.Parts) == 0 || slices.Contains(c.Parts, part.ID) {
			ids = append(ids, part.ID)
		}
	}
	return ids
}

// partIDs puts a choice in the order of the service and refuses unknown parts.
func partIDs(service accounts.Service, in []string) ([]string, error) {
	ids := []string{}
	for _, part := range service.Parts() {
		if slices.Contains(in, part.ID) {
			ids = append(ids, part.ID)
		}
	}
	for _, id := range in {
		if !slices.Contains(ids, id) {
			return nil, invalid("unknown permission " + id)
		}
	}
	return ids, nil
}

// choose changes the parts of a connection. A new part becomes searchable, and one
// that is taken away stops being so.
func (c *Connection) choose(service accounts.Service, in []string) error {
	next, err := partIDs(service, in)
	if err != nil {
		return err
	}
	if len(next) == 0 {
		return invalid("keep at least one permission, or remove the connection")
	}
	before, index := c.chosen(service), []string{}
	for _, source := range service.Sources {
		if slices.Contains(next, source.ID) && (slices.Contains(c.Index, source.ID) || !slices.Contains(before, source.ID)) {
			index = append(index, source.ID)
		}
	}
	c.Parts, c.Index = next, index
	c.Changes = slices.DeleteFunc(slices.Clone(c.Changes), func(id string) bool { return !slices.Contains(next, id) })
	return nil
}

func permissions(service accounts.Service, c Connection, g accounts.Grant) []Permission {
	out, chosen := []Permission{}, c.chosen(service)
	for _, part := range service.Parts() {
		p := Permission{ID: part.ID, Name: service.PartName(part.ID), Chosen: slices.Contains(chosen, part.ID)}
		p.Allowed, p.Changes = service.Allows(g, part.ID)
		p.Missing = p.Chosen && (!p.Allowed || slices.Contains(c.Changes, part.ID) && !p.Changes)
		out = append(out, p)
	}
	return out
}

// readable tells whether Kami may look at one part now.
func readable(service accounts.Service, c Connection, g accounts.Grant, id string) bool {
	if len(service.Parts()) == 0 {
		return true
	}
	allowed, _ := service.Allows(g, id)
	return allowed && slices.Contains(c.chosen(service), id)
}

// reachable refuses a request for a part that the owner has not allowed. The error
// tells the agent how to ask for it.
func (s *Service) reachable(c Connection, service accounts.Service, address string, change bool) error {
	if len(service.Parts()) == 0 || c.Method != App {
		return nil
	}
	g, err := s.grant(c.ID)
	if err != nil {
		return err
	}
	if g.Access == "" && g.Refresh == "" {
		return nil // The request itself reports that a sign-in is needed.
	}
	id := service.PartOf(address)
	if id == "" {
		for _, p := range permissions(service, c, g) {
			if !p.Chosen || !p.Allowed || change && !p.Changes {
				return fmt.Errorf("the owner has allowed only a part of %s, and this address does not belong to it", c.ID)
			}
		}
		return nil
	}
	name := service.PartName(id)
	if !readable(service, c, g, id) {
		return fmt.Errorf("the owner has not allowed %s in %s. %s", name, c.ID, askWithCard(service, id, false))
	}
	if _, changes := service.Allows(g, id); change && (!changes || c.Access == ReadOnly) {
		return fmt.Errorf("Kami may only read %s in %s so far. %s", name, c.ID, askWithCard(service, id, true))
	}
	return nil
}

func askWithCard(service accounts.Service, id string, changes bool) string {
	more := ""
	if changes {
		more = " and changes true"
	}
	return fmt.Sprintf("If you talk to the user, show a Connect card with service %q, permissions [%q]%s and end your turn; you go on when they have allowed it. Otherwise say in your report that this is needed.", service.ID, id, more)
}

func names(service accounts.Service, ids []string) string {
	out := []string{}
	for _, id := range ids {
		out = append(out, service.PartName(id))
	}
	return strings.Join(out, ", ")
}
