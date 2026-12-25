package tasks

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kami/internal/cliagents"
)

func inWorktree(t *testing.T, folder string) (*host, Started) {
	t.Helper()
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {session(t, begin(3), end(3, "Done."))}}})
	in := work(t, "chat")
	in.CWD, in.Worktree = folder, true
	started := h.begin(in)
	eventually(t, "it completes", func() bool { return h.state(started.Task.ID) == "completed" })
	return h, started
}

func TestAWorktreeTaskWorksOnItsOwnBranch(t *testing.T) {
	repo := repository(t)
	write(t, filepath.Join(repo, "web", "page.txt"), "the owner is editing this")
	h, started := inWorktree(t, filepath.Join(repo, "web"))
	task := started.Task
	path := filepath.Join(h.Folders.Root, "workspaces", "worktrees", task.ID)
	if task.Worktree == nil || task.Worktree.Path != path || task.Worktree.Branch != "kami/"+task.ID || task.Workspace != filepath.Join(path, "web") {
		t.Fatalf("the worktree is %+v, in %s", task.Worktree, task.Workspace)
	}
	if data, err := os.ReadFile(filepath.Join(task.Workspace, "page.txt")); err != nil || string(data) != "one" {
		t.Fatalf("it began with %q, %v", data, err)
	}
	opened := h.accounts.openedWith(t, 0)
	if opened.Workspace != task.Workspace || !slices.Contains(opened.AlsoWrite, filepath.Join(repo, ".git")) || !strings.Contains(opened.Context, task.Worktree.Branch) {
		t.Fatalf("the CLI got %+v", opened)
	}

	write(t, filepath.Join(path, "web", "page.txt"), "two")
	git(t, path, "commit", "-q", "-a", "-m", "second")
	write(t, filepath.Join(path, "a new file"), "x")
	detail, err := h.Read(t.Context(), "chat", task.ID)
	if err != nil || detail.ChangedError != "" || !slices.Equal(detail.Changed, []string{"a new file", "web/page.txt"}) {
		t.Fatalf("changed %q, %q, %v", detail.Changed, detail.ChangedError, err)
	}
}

func TestDeletingATaskKeepsWorkThatIsNowhereElse(t *testing.T) {
	for name, test := range map[string]struct {
		work func(t *testing.T, repo, path, branch string)
		kept bool
	}{
		"nothing was done": {func(*testing.T, string, string, string) {}, false},
		"not committed":    {func(t *testing.T, _, path, _ string) { write(t, filepath.Join(path, "new"), "x") }, true},
		"not merged": {func(t *testing.T, _, path, _ string) {
			write(t, filepath.Join(path, "new"), "x")
			git(t, path, "add", ".")
			git(t, path, "commit", "-q", "-m", "work")
		}, true},
		"merged": {func(t *testing.T, repo, path, branch string) {
			write(t, filepath.Join(path, "new"), "x")
			git(t, path, "add", ".")
			git(t, path, "commit", "-q", "-m", "work")
			git(t, repo, "merge", "-q", branch)
		}, false},
		"not on a branch": {func(t *testing.T, _, path, _ string) {
			git(t, path, "checkout", "-q", "--detach")
			write(t, filepath.Join(path, "new"), "x")
			git(t, path, "add", ".")
			git(t, path, "commit", "-q", "-m", "work")
		}, true},
		"the agent points Git elsewhere": {func(t *testing.T, _, path, _ string) {
			write(t, filepath.Join(path, "new"), "x")
			write(t, filepath.Join(path, ".git"), "gitdir: "+filepath.Join(repository(t), ".git")+"\n")
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			repo := repository(t)
			h, started := inWorktree(t, repo)
			worktree := *started.Task.Worktree
			test.work(t, repo, worktree.Path, worktree.Branch)
			kept, err := h.Delete(t.Context(), "chat", started.Task.ID)
			if err != nil {
				t.Fatal(err)
			}
			branch := git(t, repo, "branch", "--list", worktree.Branch)
			if test.kept != (kept != nil) || test.kept == missing(worktree.Path) || test.kept != (branch != "") {
				t.Fatalf("kept %+v, the folder is gone: %v, the branch: %q", kept, missing(worktree.Path), branch)
			}
			if h.state(started.Task.ID) != "" || !missing((cliagents.Folders{Root: h.Folders.Root}).Session(started.Task.ID)) {
				t.Fatal("the task is still there")
			}
		})
	}
}
