package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A message that comes while another agent takes over an app goes to the one that has the
// app afterwards. The session of before is removed, and the message would be with it.
func TestAMessageDuringATakeoverIsNotLost(t *testing.T) {
	for _, works := range []bool{true, false} {
		h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{
			"first":  {session(t, begin(3), end(3, "Built."), begin(4), end(4, "Made blue by the first."))},
			"second": {session(t, begin(3), steered(4, 3), end(3, "Made blue by the second."))}}})
		in := work(t, "app-chat")
		in.Place.App, in.Asker, in.Parent = "budget", "travel", "app-chat"
		before := h.begin(in).Task
		eventually(t, "it is built", func() bool { return h.state(before.ID) == "completed" })

		entered, release := make(chan struct{}), make(chan struct{})
		h.Context = func(_ context.Context, task Task) (string, error) {
			if task.ID == before.ID {
				return "", nil
			}
			select {
			case entered <- struct{}{}:
				<-release
			default: // Only the start waits.
			}
			if !works {
				return "", errors.New("the notes cannot be read")
			}
			return "", nil
		}
		in.Asker, in.Agent.Account = "app-chat", "second"
		began := make(chan error, 1)
		go func() { _, err := h.Start(t.Context(), in); began <- err }()
		<-entered
		sent := make(chan error, 1)
		go func() { sent <- h.Send(t.Context(), Message{Caller: "travel", ID: before.ID, Text: "Make it blue."}) }()
		select {
		case err := <-sent:
			t.Fatalf("works=%v: the message went to the agent that is being replaced: %v", works, err)
		case <-time.After(50 * time.Millisecond):
		}
		close(release)
		if err := <-began; (err == nil) != works {
			t.Fatalf("works=%v: %v", works, err)
		}
		if err := <-sent; err != nil {
			t.Fatalf("works=%v: %v", works, err)
		}
		wanted := map[bool]string{true: "Made blue by the second.", false: "Made blue by the first."}[works]
		eventually(t, wanted, func() bool { return slices.Contains(h.answers(), wanted) })
		list, err := h.List(t.Context(), "travel")
		if err != nil || len(list) != 1 || (list[0].Task.ID == before.ID) == works {
			t.Fatalf("works=%v: %+v %v", works, list, err)
		}
		detail, err := h.Read(t.Context(), "travel", list[0].Task.ID)
		if err != nil || strings.Count(strings.Join(detail.Messages, "\n"), "Make it blue.") != 1 {
			t.Fatalf("works=%v: %q %v", works, detail.Messages, err)
		}
	}
}

func TestAnotherNameOfTheModelInUseChangesNothing(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{names: map[string]string{"big": "model-5"}, recordings: map[string][]string{
		"first": {session(t, begin(3), end(3, "Built."), begin(4), end(4, "Changed."))}}})
	in := work(t, "chat")
	in.Place.App, in.Agent.Model = "budget", "model-5"
	task := h.begin(in).Task
	eventually(t, "it is built", func() bool { return h.state(task.ID) == "completed" })
	in.Agent.Model = "big"
	if again := h.begin(in); !again.Continued || again.Task.ID != task.ID || again.Note != "" {
		t.Fatalf("%+v", again)
	}
	eventually(t, "it is changed", func() bool { return slices.Contains(h.answers(), "Changed.") })
}

// What a duty asks for stays with the work: through more messages, a restart and another agent.
func TestADutysApprovalStaysWithItsTask(t *testing.T) {
	root := t.TempDir()
	a := &accounts{recordings: map[string][]string{
		"first":  {session(t, begin(3), end(3, "One.")), resumed(t, begin(3), end(3, "Two."), begin(4), end(4, "Three."))},
		"second": {session(t, begin(3), end(3, "Four."))}}}
	h := start(t, root, a)
	posts, mails := "topics/work/duties/posts.md", "topics/work/duties/mails.md"
	in := work(t, "chat")
	in.Place.App, in.Approval = "budget", Approval{Duties: []string{posts}, AskFirst: true}
	id := h.begin(in).Task.ID
	holds := func(id string, duties ...string) {
		t.Helper()
		if task, ok := h.Task(id); !ok || !task.AskFirst || !slices.Equal(task.Duties, duties) {
			t.Fatalf("%+v", task)
		}
	}
	holds(id, posts)
	eventually(t, "the first result", func() bool { return h.state(id) == "completed" })
	h.stop()

	h = start(t, root, a)
	holds(id, posts)
	if err := h.Send(t.Context(), Message{Caller: "chat", ID: id, Text: "Go on."}); err != nil {
		t.Fatal(err)
	}
	holds(id, posts)
	eventually(t, "the second result", func() bool { return slices.Contains(h.answers(), "Two.") })
	in.Approval = Approval{Duties: []string{mails}}
	h.begin(in)
	holds(id, posts, mails)
	eventually(t, "the third result", func() bool { return slices.Contains(h.answers(), "Three.") })
	in.Approval, in.Agent.Account = Approval{}, "second"
	after := h.begin(in).Task
	if after.ID == id {
		t.Fatal("nobody took over")
	}
	holds(after.ID, posts, mails)
}

func TestADeletedTaskLeavesNoTemporaryFiles(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {session(t, begin(3), end(3, "Done."))}}})
	task := h.begin(work(t, "chat")).Task
	eventually(t, "it completes", func() bool { return h.state(task.ID) == "completed" })
	digest := sha256.Sum256([]byte(h.Folders.Root + "\x00" + task.ID)) // as in cliagents.Environments
	temporary := filepath.Join(os.TempDir(), "kami-agent-"+hex.EncodeToString(digest[:6]))
	other := filepath.Join(os.TempDir(), "kami-agent-other")
	write(t, filepath.Join(temporary, "build", "output"), "large")
	write(t, filepath.Join(other, "output"), "of another task")
	if _, err := h.Delete(t.Context(), "chat", task.ID); err != nil {
		t.Fatal(err)
	}
	if !missing(temporary) || missing(other) {
		t.Fatal("deleting a task has to remove its own temporary files, and only those")
	}
}
