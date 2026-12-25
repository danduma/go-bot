package driver

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"
)

// Streams are those of somebody who runs a CLI by hand.
type Streams struct {
	In       io.Reader
	Out, Err io.Writer
}

// Run starts the CLI once, as a shell does, and returns its exit code. Its output is passed
// on as it comes. When ctx ends, the CLI is stopped. Nothing that it started goes on after
// it, because its environment is taken away then.
func Run(ctx context.Context, env Environment, folder string, streams Streams, arguments ...string) (int, error) {
	session := env.Variable(SessionVariable)
	if session == "" {
		return 0, errors.New("a CLI needs a session of its own, or it could not be stopped completely")
	}
	program, err := env.Programs.Program(env.Access, env.Variables, env.Binary, append(append([]string{}, env.Arguments...), arguments...)...)
	if err != nil {
		return 0, err
	}
	program.Dir, program.Stdout, program.Stderr = folder, streams.Out, streams.Err
	program.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	program.WaitDelay = drainGrace // A command left behind can hold the output open.
	input, err := program.StdinPipe()
	if err != nil {
		program.Discard()
		return 0, err
	}
	if err := program.Start(); err != nil {
		_ = input.Close()
		return 0, err
	}
	// Wait does not wait for this copy: whoever types may never end the input.
	go func() {
		if streams.In != nil {
			_, _ = io.Copy(input, streams.In)
		}
		_ = input.Close()
	}()
	pid := program.Process.Pid
	exited, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-exited:
			return
		case <-ctx.Done():
		}
		// Seen now, because children of a CLI that has ended are nobody's.
		family := descendants(pid)
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(stopGrace):
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = stopSession(session, env.Access.Groups, family)
	}()
	err = program.Wait()
	close(exited)
	<-stopped
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	left := stopSession(session, env.Access.Groups, nil)
	if ctx.Err() != nil {
		return 0, errors.Join(ctx.Err(), left)
	}
	var failed *exec.ExitError
	switch {
	case errors.As(err, &failed):
		if status, ok := failed.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), left
		}
		return failed.ExitCode(), left
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return 0, errors.Join(err, left)
	}
	return 0, left
}
