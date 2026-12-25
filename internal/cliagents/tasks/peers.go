package tasks

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/peers"
	"kami/internal/engineadapters/cliagent"
)

// Neighbour is another agent as list_peers shows it. All of it comes from the CLI's own
// events and from git, so nobody has to ask the agent.
type Neighbour struct {
	ID      string `json:"id"`
	Task    string `json:"task"`
	About   string `json:"task_description"`
	Role    string `json:"role"` // orchestrator or helper
	Name    string `json:"name"`
	Job     string `json:"job"`
	CLI     string `json:"cli,omitempty"`
	Account string `json:"account,omitempty"` // its name
	Model   string `json:"model,omitempty"`
	State   string `json:"state"`
	Step    string `json:"step,omitempty"`
	Folder  string `json:"folder"`
	Branch  string `json:"branch,omitempty"`
	// Changed are the files that differ in its folder. Agents can share one.
	Changed []string `json:"changed_files,omitempty"`
}

// PeerEvent is the data of agent.peer.message_sent, delivered, refused and delivery_failed.
type PeerEvent struct {
	Task string `json:"task"` // of the sender
	From string `json:"from"`
	To   string `json:"to"`
}

// Relayed is for cliagent.Options.Relayed.
func (s *Service) Relayed(p cliagent.Peer, outcome string) {
	if p.Kind == "message" && s.Publish != nil {
		s.Publish("agent.peer."+outcome, PeerEvent{Task: p.Task, From: p.From, To: p.To})
	}
}

func (t Task) role() string {
	if t.Lead != "" {
		return "helper"
	}
	return "orchestrator"
}

// Peers lists the agents that one can see: those at work in its own task, and in other tasks
// in the same repository or folder. A task from a channel is for other people, so its agents
// see only their own task and nobody else sees them.
func (s *Service) Peers(ctx context.Context, caller string) ([]Neighbour, error) {
	engine, err := s.running()
	if err != nil {
		return nil, err
	}
	me, err := s.find(ctx, "", caller)
	if err != nil {
		return nil, err
	}
	near := s.nearby(me)
	list := []Neighbour{}
	since := map[string]time.Time{} // when the work began that each task is at
	for _, task := range s.all() {  // An orchestrator comes before its helpers.
		if task.Deleting {
			continue
		}
		status, view, err := s.status(ctx, engine, task, 0)
		if err != nil {
			return nil, err
		}
		run := unfinished(view.Runs)
		if task.Lead == "" && run != nil {
			since[task.ID] = run.At
		}
		began, open := since[task.team()]
		// A helper that has ended can still be woken, but one of earlier work is no news.
		if !open || run == nil && (task.team() != me.team() || status.Since.Before(began)) || task.ID == me.ID {
			continue
		}
		if near, err := near(ctx, task); err != nil {
			return nil, err
		} else if !near {
			continue
		}
		neighbour := Neighbour{ID: task.ID, Task: task.team(), About: s.get(task.team()).Description, Role: task.role(), Name: task.called(), Job: task.Job,
			State: status.State, Step: status.Step, Folder: task.Workspace}
		if status.Agent != nil {
			neighbour.CLI, neighbour.Account, neighbour.Model = status.Agent.CLI, status.Agent.Name, status.Agent.Model
		}
		if branch, err := s.git(ctx, task, task.Workspace, nil, "branch", "--show-current"); err == nil {
			neighbour.Branch = strings.TrimSpace(branch)
			if neighbour.Changed, err = s.changed(ctx, task); err != nil {
				slog.Warn("read what an agent changed", "agent", task.ID, "error", err)
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		list = append(list, neighbour)
	}
	return list, nil
}

// nearby returns a function that tells whether me can see another agent.
func (s *Service) nearby(me Task) func(context.Context, Task) (bool, error) {
	var folder, repository string
	return func(ctx context.Context, other Task) (bool, error) {
		if other.team() == me.team() {
			return true, nil
		}
		if me.Channel != "" || other.Channel != "" {
			return false, nil
		}
		if folder == "" {
			folder, repository = s.whereabouts(ctx, me)
		}
		at, in := s.whereabouts(ctx, other)
		return at == folder || in != "" && in == repository, ctx.Err()
	}
}

// whereabouts returns the real folder of a task, and that of its repository if it has one.
func (s *Service) whereabouts(ctx context.Context, task Task) (folder, repository string) {
	real := func(path string) string {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return resolved
		}
		return filepath.Clean(path)
	}
	folder = real(task.Workspace)
	if task.Worktree != nil { // Its agent could have changed what the folder says.
		return folder, real(task.Worktree.GitDir)
	}
	out, err := s.git(ctx, task, task.Workspace, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return folder, "" // It is not in a repository.
	}
	return folder, real(strings.TrimSpace(out))
}

// peer finds the agent that a message is for, by its id or by its name in the same task.
func (s *Service) peer(ctx context.Context, from Task, wanted string) (Task, error) {
	wanted = strings.TrimSpace(wanted)
	near := s.nearby(from)
	for _, task := range s.all() {
		named := task.team() == from.team() && strings.EqualFold(task.called(), wanted)
		if task.Deleting || task.ID != wanted && !named {
			continue
		}
		if task.ID == from.ID {
			return Task{}, invalid("this is your own id or name")
		}
		if near, err := near(ctx, task); near || err != nil {
			return task, err
		}
	}
	return Task{}, invalid("there is no agent %q that you can reach; list_peers shows them", wanted)
}

// Tell sends a message from one agent to another, and returns who gets it once that is in the
// journal. The Host knows the sender from the session that calls. A busy agent gets the
// message as its next turn, and an idle one wakes. One from an orchestrator to its helper
// joins the running turn, because it can be a correction.
func (s *Service) Tell(ctx context.Context, sender, to, text string) (Task, error) {
	engine, err := s.running()
	if err != nil {
		return Task{}, err
	}
	if strings.TrimSpace(text) == "" || len(text) > maxPrompt {
		return Task{}, invalid("message needs 1 to %d characters", maxPrompt)
	}
	from, err := s.find(ctx, "", sender)
	if err != nil {
		return Task{}, err
	}
	found, err := s.peer(ctx, from, to)
	if err != nil {
		return Task{}, err
	}
	target, release, err := s.give(ctx, "", found.ID)
	if err != nil {
		return Task{}, err
	}
	defer release()
	if err := s.relay(ctx, engine, from, target, text); err != nil {
		s.tellOf("refused", from, target)
		if enginebridge.Code(err) == cliagent.TaskOver {
			return Task{}, enginebridge.NewError(cliagent.TaskOver, target.called()+" cannot get messages any more, because its task is over")
		}
		return Task{}, err
	}
	s.tellOf("message_sent", from, target)
	return target, nil
}

func (s *Service) tellOf(what string, from, to Task) {
	s.Relayed(cliagent.Peer{Kind: "message", Task: from.team(), From: from.ID, To: to.ID}, what)
}

func (s *Service) relay(ctx context.Context, engine *cliagent.Engine, from, target Task, text string) error {
	if target.team() != from.team() {
		// What a duty asks of an agent also holds for work that builds on its message, as it
		// does for the chat that hears its result.
		view, err := engine.View(ctx, Task{ID: target.team()}.ref(), 0)
		if err != nil {
			return err
		}
		if unfinished(view.Runs) == nil {
			return enginebridge.NewError(cliagent.TaskOver, "the task is over")
		}
		if err := s.approve(Task{ID: target.team()}, s.get(from.team()).Approval); err != nil {
			return err
		}
	}
	if target.Lead != "" {
		if err := engine.HelperWorks(ctx, Task{ID: target.Lead}.ref(), target.ID); err != nil {
			return err
		}
	}
	sender := from.sender()
	err := engine.Relay(ctx, target.ref(), cliagent.Relay{ID: uuid.NewString(), Input: peers.Input(sender, text), Joins: target.Lead == from.ID, Open: target.Lead == "",
		Peer: cliagent.Peer{Kind: "message", From: sender.ID, Name: sender.Name, Task: sender.Task, Text: text}})
	if err != nil && target.Lead != "" {
		if view, viewErr := engine.View(ctx, target.ref(), 0); viewErr != nil || unfinished(view.Runs) == nil && !view.Untold {
			if err := engine.HelperRests(ctx, Task{ID: target.Lead}.ref(), target.ID); err != nil {
				slog.Warn("give up a message to a helper", "helper", target.ID, "error", err)
			}
		}
	}
	return err
}

// Spoken is one message between agents in the log of a task.
type Spoken struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"` // start, message or result
	From     string    `json:"from"`
	FromName string    `json:"fromName"`
	To       string    `json:"to"`
	ToName   string    `json:"toName"`
	Text     string    `json:"text"`
	State    string    `json:"state"` // sent, delivered or failed
}

const shownTalk = 50

// talk collects what the agents of a task said and were told. The engine has it in the
// journals of those who got it.
func (s *Service) talk(ctx context.Context, engine *cliagent.Engine, team string) ([]Spoken, error) {
	var list []Spoken
	for _, task := range s.all() {
		view, err := engine.View(ctx, task.ref(), 0)
		if enginebridge.Code(err) == driver.SessionMissing {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, run := range view.Runs {
			if run.Peer == nil || run.Peer.Task != team && task.team() != team {
				continue
			}
			state := "sent"
			if run.State.Context == "applied" {
				state = "delivered"
			} else if run.State.Terminal() {
				state = "failed"
			}
			text := run.Peer.Text
			if len(text) > shownMessage {
				text = strings.ToValidUTF8(text[:shownMessage], "") + "…"
			}
			list = append(list, Spoken{At: run.Peer.At, Kind: run.Peer.Kind, From: run.Peer.From, FromName: run.Peer.Name, To: task.ID, ToName: task.called(), Text: text, State: state})
		}
	}
	slices.SortStableFunc(list, func(a, b Spoken) int { return a.At.Compare(b.At) })
	return list[max(0, len(list)-shownTalk):], nil
}
