// Package definitions owns reusable identities and team compositions. It never
// opens execution sessions or reads a running Team's configuration.
package definitions

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/internal/durablefs"
	"go-bot/internal/localstate"
	"golang.org/x/sys/unix"
)

//go:embed builtin/bots/*.json builtin/teams/*.json
var builtin embed.FS

type Bot struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Identity string `json:"identity"`
	AvatarID string `json:"avatarId,omitempty"`
}
type Team struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Instructions     string   `json:"instructions"`
	BotDefinitionIDs []string `json:"botDefinitionIds"`
}
type Catalog struct {
	Bots  []Bot  `json:"bots"`
	Teams []Team `json:"teams"`
}
type data struct {
	Version int             `json:"version"`
	Bots    map[string]Bot  `json:"bots"`
	Teams   map[string]Team `json:"teams"`
}

// Change commits a Team and any newly defined members together. Existing Bot
// definitions are edited through SaveBot, so nested edits cannot overwrite them.
type TeamChange struct {
	Team    Team  `json:"team"`
	NewBots []Bot `json:"newBots,omitempty"`
}
type Library struct {
	root     string
	mu       sync.Mutex
	builtins Catalog
}

func invalid(message string) error { return enginebridge.NewError("invalid_input", message) }
func New(root string) (*Library, error) {
	l := &Library{root: root, builtins: Catalog{Bots: []Bot{}, Teams: []Team{}}}
	for _, kind := range []string{"bots", "teams"} {
		entries, err := fs.ReadDir(builtin, "builtin/"+kind)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			b, err := builtin.ReadFile("builtin/" + kind + "/" + entry.Name())
			if err != nil {
				return nil, err
			}
			if kind == "bots" {
				var value Bot
				err = json.Unmarshal(b, &value)
				l.builtins.Bots = append(l.builtins.Bots, value)
			} else {
				var value Team
				err = json.Unmarshal(b, &value)
				l.builtins.Teams = append(l.builtins.Teams, value)
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if err := l.validate(data{Version: 1, Bots: map[string]Bot{}, Teams: map[string]Team{}}); err != nil {
		return nil, err
	}
	return l, nil
}
func userID(id string) bool {
	return strings.HasPrefix(id, "user:") && uuid.Validate(strings.TrimPrefix(id, "user:")) == nil
}
func botValid(b Bot) error {
	if strings.TrimSpace(b.Name) == "" || len(b.Name) > 160 || strings.TrimSpace(b.Title) == "" || len(b.Title) > 160 || strings.TrimSpace(b.Identity) == "" || len(b.Identity) > 64<<10 || len(b.AvatarID) > 160 {
		return invalid("Bot name, title and identity are required and must fit their limits")
	}
	return nil
}
func (l *Library) validate(d data) error {
	if d.Version != 1 || d.Bots == nil || d.Teams == nil {
		return errors.New("invalid Team definition library")
	}
	bots := map[string]Bot{}
	for _, b := range l.builtins.Bots {
		if err := botValid(b); err != nil {
			return err
		}
		if !strings.HasPrefix(b.ID, "builtin:") {
			return invalid("invalid built-in Bot definition ID")
		}
		if _, ok := bots[b.ID]; ok {
			return invalid("duplicate Bot definition ID")
		}
		bots[b.ID] = b
	}
	for id, b := range d.Bots {
		if id != b.ID || !userID(id) {
			return invalid("invalid user Bot definition ID")
		}
		if err := botValid(b); err != nil {
			return err
		}
		bots[id] = b
	}
	teams := append([]Team{}, l.builtins.Teams...)
	for id, t := range d.Teams {
		if id != t.ID || !userID(id) {
			return invalid("invalid user Team definition ID")
		}
		teams = append(teams, t)
	}
	for _, t := range teams {
		if strings.TrimSpace(t.Name) == "" || len(t.Name) > 160 || len(t.Instructions) > 64<<10 || len(t.BotDefinitionIDs) > 32 {
			return invalid("invalid Team definition")
		}
		for _, id := range t.BotDefinitionIDs {
			if _, ok := bots[id]; !ok {
				return invalid("Team definition references a missing Bot definition: " + id)
			}
		}
	}
	return nil
}
func (l *Library) access(write bool, fn func(*data) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := durablefs.EnsureDirectory(l.root); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(l.root, "library.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	d := data{Version: 1, Bots: map[string]Bot{}, Teams: map[string]Team{}}
	bytes, err := os.ReadFile(filepath.Join(l.root, "library.json"))
	if err == nil {
		err = json.Unmarshal(bytes, &d)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return err
	}
	if err = l.validate(d); err != nil {
		return err
	}
	if err = fn(&d); err != nil {
		return err
	}
	if !write {
		return nil
	}
	if err = l.validate(d); err != nil {
		return err
	}
	bytes, err = json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return localstate.WritePrivate(filepath.Join(l.root, "library.json"), bytes)
}
func (l *Library) Catalog() (Catalog, error) {
	out := Catalog{Bots: append([]Bot{}, l.builtins.Bots...), Teams: append([]Team{}, l.builtins.Teams...)}
	for i := range out.Teams {
		out.Teams[i].BotDefinitionIDs = append([]string{}, out.Teams[i].BotDefinitionIDs...)
	}
	err := l.access(false, func(d *data) error {
		for _, v := range d.Bots {
			out.Bots = append(out.Bots, v)
		}
		for _, v := range d.Teams {
			out.Teams = append(out.Teams, v)
		}
		return nil
	})
	sort.Slice(out.Bots, func(i, j int) bool { return out.Bots[i].Name < out.Bots[j].Name })
	sort.Slice(out.Teams, func(i, j int) bool { return out.Teams[i].Name < out.Teams[j].Name })
	return out, err
}
func (l *Library) SaveBot(b Bot) (Bot, error) {
	if b.ID == "" {
		b.ID = "user:" + uuid.NewString()
	} else if !userID(b.ID) {
		return Bot{}, enginebridge.NewError("permission_denied", "Built-in definitions are read-only")
	}
	b.Name = strings.TrimSpace(b.Name)
	b.Title = strings.TrimSpace(b.Title)
	err := l.access(true, func(d *data) error { d.Bots[b.ID] = b; return nil })
	return b, err
}
func (l *Library) SaveTeam(change TeamChange) (Team, error) {
	t := change.Team
	if t.ID == "" {
		t.ID = "user:" + uuid.NewString()
	} else if !userID(t.ID) {
		return Team{}, enginebridge.NewError("permission_denied", "Built-in definitions are read-only")
	}
	t.Name = strings.TrimSpace(t.Name)
	if t.BotDefinitionIDs == nil {
		t.BotDefinitionIDs = []string{}
	}
	err := l.access(true, func(d *data) error {
		for _, b := range change.NewBots {
			if !userID(b.ID) {
				return invalid("new member definitions need a user ID")
			}
			if _, ok := d.Bots[b.ID]; ok {
				return invalid("member definition already exists")
			}
			b.Name = strings.TrimSpace(b.Name)
			b.Title = strings.TrimSpace(b.Title)
			d.Bots[b.ID] = b
		}
		d.Teams[t.ID] = t
		return nil
	})
	return t, err
}
func (l *Library) Delete(kind, id string) error {
	if !userID(id) {
		return enginebridge.NewError("permission_denied", "Built-in definitions are read-only")
	}
	return l.access(true, func(d *data) error {
		switch kind {
		case "bots":
			if _, ok := d.Bots[id]; !ok {
				return enginebridge.NewError("not_found", "Bot definition not found")
			}
			names := []string{}
			for _, t := range d.Teams {
				for _, ref := range t.BotDefinitionIDs {
					if ref == id {
						names = append(names, t.Name)
						break
					}
				}
			}
			sort.Strings(names)
			if len(names) > 0 {
				return enginebridge.NewError("definition_in_use", fmt.Sprintf("Replace or remove this Bot in Team definitions first: %s", strings.Join(names, ", ")))
			}
			delete(d.Bots, id)
		case "teams":
			if _, ok := d.Teams[id]; !ok {
				return enginebridge.NewError("not_found", "Team definition not found")
			}
			delete(d.Teams, id)
		default:
			return invalid("invalid definition kind")
		}
		return nil
	})
}
