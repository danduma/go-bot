// Package tasks keeps the tasks that Kami's chats give to CLI agents: who asked for each,
// who hears the outcome, and which bot stands for it. The engine owns the work itself.
package tasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents/peers"
	"kami/internal/durablefs"
	"kami/internal/localstate"
)

// AppJob is what the bot of every app is called.
const AppJob = "App builder"

// Jobs are the ones with a look of their own, the same as CAST in frontend/src/bots/bits.ts.
// Any other short title works too.
var Jobs = []string{
	"Coding partner", "Backend engineer", "Frontend engineer", "Tech lead", "Quality and release", "Technical SEO",
	"Researcher", "Data analyst", "Keyword researcher", "Competitor research", "Strategy analyst", "Fact and quality check",
	"Writing and ideas", "Editor", "Tone and phrasing", "Follow-ups", "Meeting notes",
	"Motion and brand", "Video editor", "Video producer", "Design review",
	"Growth strategy", "SEO strategy", "Content distribution", "Community", "Sales call coach",
	"General assistant", "Operations", "Email and leads", "Plant care", "Study partner", "Travel planner",
}

// Place is where a task was asked for. Both are empty in the main chat and in side chats.
type Place struct {
	Topic string `json:"topic,omitempty"` // its slug
	App   string `json:"app,omitempty"`   // its id, for work on that app
}

// Approval is what the duties behind some work ask of whoever does it.
type Approval struct {
	Duties []string `json:"duties,omitempty"` // the paths of their notes, the first one first
	// AskFirst tells whether one of them wanted the owner asked before every change when
	// it gave the work.
	AskFirst bool `json:"askFirst,omitempty"`
}

// Add keeps what was there: later work in a session can build on what a duty asked for.
func (a *Approval) Add(more Approval) {
	for _, duty := range more.Duties {
		if !slices.Contains(a.Duties, duty) {
			a.Duties = append(a.Duties, duty)
		}
	}
	a.AskFirst = a.AskFirst || more.AskFirst
}

// Task is one job, led by one CLI agent.
type Task struct {
	// ID is also the engine's handle of the session that leads the task.
	ID          string `json:"id"`
	Job         string `json:"job"` // what its bot is called, and what decides its look
	Description string `json:"description"`
	Parent      string `json:"parent,omitempty"` // the chat that hears of questions and outcomes
	// Askers are other chats that gave it work, as when an app is changed from a topic.
	Askers []string `json:"askers,omitempty"`
	Approval
	Place    Place  `json:"place"`
	Channel  string `json:"channel,omitempty"` // the folder of a channel with other people
	ReadOnly bool   `json:"readOnly,omitempty"`
	OneOff   bool   `json:"oneOff,omitempty"` // for a workflow, which reads the result itself
	// StepRuns are the runs that a OneOff task had before its chat went on with it, after the
	// workflow. They are saved then, and the chat hears what comes of all later ones.
	StepRuns  []string  `json:"stepRuns,omitempty"`
	Workspace string    `json:"workspace"`
	Worktree  *Worktree `json:"worktree,omitempty"`
	CreatedAt time.Time `json:"createdAt"`

	// Lead is set for a helper: the task that it works in, which is also the id of its
	// orchestrator. No chat sees or directs a helper.
	Lead string `json:"lead,omitempty"`
	Name string `json:"name,omitempty"` // of a helper, the only one of its task

	Started  bool `json:"started,omitempty"`  // the engine has its first message
	Deleting bool `json:"deleting,omitempty"` // goes on at the next start of the Host
	Replaced bool `json:"replaced,omitempty"` // while another agent takes over an app
}

// Worktree is a Git worktree made for one task. Everything here was read before the task
// began, because its agent can change what the folder says.
type Worktree struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Base   string `json:"base"`   // the commit that it began with
	GitDir string `json:"gitDir"` // of the repository, shared by its worktrees
}

// Label names a task in what Kami reads.
func (t Task) Label() string {
	if t.Description == "" {
		return "Task " + t.ID
	}
	return fmt.Sprintf("%s task %q (%s)", t.Job, t.Description, t.ID)
}

func (t Task) scope() string { return "task:" + t.ID }

func (t Task) ref() enginebridge.SessionRef {
	return enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: t.ID}
}

// belongs tells whether a chat may see and direct the task.
func (t Task) belongs(chat string) bool {
	return chat != "" && (t.Parent == chat || slices.Contains(t.Askers, chat))
}

// sameApp tells whether both are work on one app that can share a session. A chat that may
// only read, or one with other people, never goes on in a session that can do more.
func (t Task) sameApp(other Task) bool {
	return t.Lead == "" && other.Lead == "" && t.Place.App != "" && t.Place.App == other.Place.App && !t.OneOff && !other.OneOff &&
		t.Parent == other.Parent && t.Channel == other.Channel && t.ReadOnly == other.ReadOnly
}

// team is the id of the task that the agent works in.
func (t Task) team() string {
	if t.Lead != "" {
		return t.Lead
	}
	return t.ID
}

// called is how other agents know the one that works on this.
func (t Task) called() string {
	if t.Lead != "" {
		return t.Name
	}
	return t.Job
}

func (t Task) sender() peers.Sender {
	return peers.Sender{ID: t.ID, Name: t.called(), Task: t.team()}
}

// continued tells whether its chat goes on with a step of a workflow.
func (t Task) continued() bool { return len(t.StepRuns) > 0 }

// tells is whether the chat hears of a run. The notice of one that the workflow has read can
// still be on its way when the chat goes on.
func (t Task) tells(run enginebridge.RunRef) bool {
	return !t.OneOff || t.continued() && !slices.Contains(t.StepRuns, run.Handle)
}

func (t Task) clone() Task {
	t.Askers, t.Duties, t.StepRuns = slices.Clone(t.Askers), slices.Clone(t.Duties), slices.Clone(t.StepRuns)
	if t.Worktree != nil {
		worktree := *t.Worktree
		t.Worktree = &worktree
	}
	return t
}

func invalid(format string, values ...any) error {
	return enginebridge.NewError("invalid_input", fmt.Sprintf(format, values...))
}

// The file holds all tasks and is replaced as a whole.
type file struct {
	Tasks []Task `json:"tasks"`
}

func readTasks(path string) ([]Task, error) {
	if err := durablefs.EnsureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var saved file
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	return saved.Tasks, nil
}

func writeTasks(path string, all []Task) error {
	slices.SortFunc(all, byAge)
	data, err := json.MarshalIndent(file{all}, "", "  ")
	if err != nil {
		return err
	}
	return localstate.WritePrivate(path, append(data, '\n'))
}

func byAge(a, b Task) int {
	if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
		return order
	}
	return strings.Compare(a.ID, b.ID)
}
