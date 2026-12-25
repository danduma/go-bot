package tasks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"kami/internal/cliagents"
	"kami/internal/durablefs"
	"kami/internal/executor"
)

// worktreesOf is where a task's worktree goes. A channel can only use its own folder.
func (s *Service) worktreesOf(task Task) string {
	if task.Channel != "" {
		return filepath.Join(task.Channel, "worktrees")
	}
	return filepath.Join(s.Folders.Root, "workspaces", "worktrees")
}

// addWorktree gives a task a worktree of the repository that folder is in, from its current
// commit. The task then works in the same folder of the worktree.
func (s *Service) addWorktree(ctx context.Context, id, folder string) (Worktree, error) {
	none := Worktree{}
	task := s.get(id)
	out, err := s.git(ctx, task, folder, nil, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--show-prefix")
	if err != nil {
		return none, invalid("%s cannot have a worktree: %v", folder, err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 3 {
		return none, fmt.Errorf("unexpected answer of git: %q", out)
	}
	top, common, prefix := lines[0], lines[1], lines[2]
	base, err := s.git(ctx, task, folder, nil, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return none, invalid("%s has no commit to begin a worktree from: %v", top, err)
	}
	parent := s.worktreesOf(task)
	if err := durablefs.EnsureDirectory(parent); err != nil {
		return none, err
	}
	worktree := Worktree{Path: filepath.Join(parent, id), Branch: "kami/" + id, Base: strings.TrimSpace(base), GitDir: common}
	// Saved first, so that a worktree is never left behind that nobody knows of.
	if err := s.change(id, func(t *Task) { t.Worktree = &worktree }); err != nil {
		return none, err
	}
	if _, err := s.git(ctx, task, top, []string{common, parent}, "worktree", "add", "-b", worktree.Branch, worktree.Path, worktree.Base); err != nil {
		return none, fmt.Errorf("make a worktree: %w", err)
	}
	workspace := filepath.Join(worktree.Path, prefix)
	if info, err := os.Stat(workspace); err != nil || !info.IsDir() {
		workspace = worktree.Path // The folder is not in the commit.
	}
	return worktree, s.change(id, func(t *Task) { t.Workspace = workspace })
}

// dropWorktree removes the worktree and branch of a task whose processes have ended, unless
// they have work that is nowhere else. When it cannot tell, they stay.
func (s *Service) dropWorktree(ctx context.Context, task Task) (stays bool, err error) {
	w := *task.Worktree
	write := []string{w.GitDir, filepath.Dir(w.Path)}
	common := "--git-dir=" + w.GitDir
	var commits []string
	_, statErr := os.Stat(w.Path)
	exists := !errors.Is(statErr, os.ErrNotExist)
	if exists {
		// The agent could have changed the .git file in the folder, so name the real one.
		own := []string{"--git-dir=" + filepath.Join(w.GitDir, "worktrees", filepath.Base(w.Path)), "--work-tree=" + w.Path}
		status, err := s.git(ctx, task, w.Path, nil, append(own, "status", "--porcelain")...)
		if err != nil || status != "" {
			return true, err
		}
		head, err := s.git(ctx, task, w.Path, nil, append(own, "rev-parse", "--verify", "HEAD^{commit}")...)
		if err != nil {
			return true, err
		}
		commits = append(commits, strings.TrimSpace(head))
	}
	if _, err := os.Stat(w.GitDir); errors.Is(err, os.ErrNotExist) {
		return exists, nil // The repository is gone, and its branch with it.
	}
	branch := "refs/heads/" + w.Branch
	tip, err := s.git(ctx, task, w.GitDir, nil, common, "for-each-ref", "--format=%(objectname)", branch)
	if err != nil {
		return true, err
	}
	if tip = strings.TrimSpace(tip); tip != "" {
		commits = append(commits, tip)
	}
	for _, commit := range commits {
		if commit == w.Base {
			continue
		}
		holders, err := s.git(ctx, task, w.GitDir, nil, common, "for-each-ref", "--contains="+commit, "--format=%(refname)", "refs/heads", "refs/remotes", "refs/tags")
		if err != nil {
			return true, err
		}
		if !slices.ContainsFunc(strings.Fields(holders), func(ref string) bool { return ref != branch }) {
			return true, nil
		}
	}
	if exists {
		if _, err := s.git(ctx, task, w.GitDir, write, common, "worktree", "remove", w.Path); err != nil {
			return true, err
		}
	} else if _, err := s.git(ctx, task, w.GitDir, write, common, "worktree", "prune"); err != nil {
		return false, err
	}
	if tip != "" {
		_, err = s.git(ctx, task, w.GitDir, write, common, "branch", "-D", w.Branch)
	}
	return false, err
}

const maxChanged = 200

// changed lists the files that differ in the task's folder, relative to the repository.
// Outside a repository nobody knows.
func (s *Service) changed(ctx context.Context, task Task) ([]string, error) {
	out, err := s.git(ctx, task, task.Workspace, nil, "status", "--porcelain", "-z")
	if err != nil {
		if strings.Contains(err.Error(), "not a git repository") {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	add := func(name string) {
		if name != "" && !slices.Contains(files, name) {
			files = append(files, name)
		}
	}
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		if len(entries[i]) < 4 {
			continue
		}
		add(entries[i][3:])
		if strings.ContainsAny(entries[i][:2], "RC") {
			i++ // The name before follows.
		}
	}
	if task.Worktree != nil { // Its commits are the task's too.
		out, err := s.git(ctx, task, task.Workspace, nil, "diff", "--name-only", "-z", task.Worktree.Base, "HEAD")
		if err != nil {
			return files, err
		}
		for _, name := range strings.Split(out, "\x00") {
			add(name)
		}
	}
	slices.Sort(files)
	if extra := len(files) - maxChanged; extra > 0 {
		files = append(files[:maxChanged], fmt.Sprintf("… and %d more", extra))
	}
	return files, nil
}

// git runs within the bounds of a CLI, because a repository names programs that git starts:
// hooks, filters and monitors. An agent can have written them.
func (s *Service) git(ctx context.Context, task Task, folder string, write []string, arguments ...string) (string, error) {
	path, err := exec.LookPath("git")
	if err != nil {
		return "", err
	}
	if path, err = filepath.Abs(path); err != nil {
		return "", err
	}
	owner := task.Channel == ""
	home := filepath.Join(s.Folders.Root, "home")
	if !owner {
		home = filepath.Join(s.Folders.Root, "home-restricted")
	}
	if err := durablefs.EnsureDirectory(home); err != nil {
		return "", err
	}
	temporary, err := os.MkdirTemp("", "kami-git-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temporary)
	access := executor.Access{Own: []string{temporary}, Write: write, Look: []string{home}, Owner: owner,
		Hidden: []string{filepath.Join(s.Folders.Root, ".dsh")}, Groups: cliagents.Groups("git " + uuid.NewString())}
	if !slices.Contains(write, folder) {
		access.Look = append(access.Look, folder)
	}
	if !owner { // The repository can begin above the task's folder.
		access.Look = append(access.Look, task.Channel)
	}
	if task.Worktree != nil {
		for _, needed := range []string{task.Worktree.GitDir, task.Worktree.Path} {
			if _, err := os.Stat(needed); err == nil && !slices.Contains(write, needed) && needed != folder {
				access.Look = append(access.Look, needed)
			}
		}
	}
	environment := []string{"PATH=" + os.Getenv("PATH")}
	if s.Home != nil {
		environment = append(environment, s.Home(owner)...)
	}
	environment = append(environment, "HOME="+home, "TMPDIR="+temporary, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	program, err := s.Programs.Program(access, environment, path, arguments...)
	if err != nil {
		return "", err
	}
	var out, problem bytes.Buffer
	program.Dir, program.Stdout, program.Stderr = folder, &out, &problem
	program.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // so that stopping reaches a hook too
	program.WaitDelay = 5 * time.Second                       // for one that leaves something running
	if err := program.Start(); err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, func() { _ = syscall.Kill(-program.Process.Pid, syscall.SIGKILL) })
	err = program.Wait()
	stop()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return "", fmt.Errorf("git: %w: %s", err, strings.TrimSpace(problem.String()))
	}
	return out.String(), nil
}
