package driver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"kami/internal/executor"
)

// SessionVariable marks every process of a session, as the groups in its Access do.
// A tool can leave its process group, but these still say whose it is.
const SessionVariable = "KAMI_SESSION"

const (
	stopGrace   = 5 * time.Second // for the turn to end, and again after SIGTERM
	drainGrace  = 2 * time.Second // for output that is still on its way
	stderrLimit = 64 << 10
	stderrLines = 40
	// trialOutput is all that a version on trial may write. The Host reads it into
	// memory, and a check needs only a few answers.
	trialOutput = 16 << 20
)

// Process is a running CLI that talks in lines.
type Process struct {
	program *executor.Program
	session string
	groups  []int

	writing sync.Mutex
	input   *os.File
	broken  error

	reader *bufio.Reader
	output *os.File
	stderr tail
	flood  *flood // of a program on trial

	exited chan struct{}
	exit   error
	stop   sync.Once
	left   error
}

// Start runs the CLI in folder, with arguments after those of the environment.
func Start(env Environment, folder string, arguments ...string) (*Process, error) {
	session := env.Variable(SessionVariable)
	if session == "" {
		return nil, errors.New("a CLI needs a session of its own, or it could not be stopped completely")
	}
	program, err := env.Programs.Program(env.Access, env.Variables, env.Binary, append(append([]string{}, env.Arguments...), arguments...)...)
	if err != nil {
		return nil, err
	}
	var pipes []*os.File
	closeAll := func() {
		for _, file := range pipes {
			_ = file.Close()
		}
	}
	for range 3 {
		read, write, err := os.Pipe()
		if err != nil {
			closeAll()
			program.Discard()
			return nil, err
		}
		pipes = append(pipes, read, write)
	}
	program.Dir = folder
	program.Stdin, program.Stdout, program.Stderr = pipes[0], pipes[3], pipes[5]
	program.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := program.Start(); err != nil {
		closeAll()
		return nil, err
	}
	for _, theirs := range []*os.File{pipes[0], pipes[3], pipes[5]} {
		_ = theirs.Close()
	}
	p := &Process{program: program, session: session, groups: env.Access.Groups, input: pipes[1], output: pipes[2], reader: bufio.NewReaderSize(pipes[2], 64<<10), exited: make(chan struct{})}
	if env.Access.Trial != nil {
		p.flood = &flood{source: pipes[2], left: trialOutput, stop: func() { p.signal(syscall.SIGKILL) }}
		p.reader.Reset(p.flood)
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(&p.stderr, pipes[4])
		_ = pipes[4].Close()
	}()
	go func() {
		err := p.program.Wait()
		// A command left behind can hold the pipes open for as long as it lives.
		deadline := time.Now().Add(drainGrace)
		_ = p.output.SetReadDeadline(deadline)
		_ = pipes[4].SetReadDeadline(deadline)
		<-drained
		p.exit = err
		close(p.exited)
	}()
	return p, nil
}

// PID is the CLI's process id.
func (p *Process) PID() int { return p.program.Process.Pid }

// WriteLine sends one line. If it could only be written in part, the CLI can no
// longer be talked to, and every later call says so.
func (p *Process) WriteLine(ctx context.Context, line []byte) error {
	if bytes.IndexByte(line, '\n') >= 0 {
		return errors.New("a line for a CLI contains a line break")
	}
	p.writing.Lock()
	defer p.writing.Unlock()
	if p.broken != nil {
		return p.broken
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_ = p.input.SetWriteDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() { _ = p.input.SetWriteDeadline(time.Unix(1, 0)) })
	written, err := p.input.Write(append(append(make([]byte, 0, len(line)+1), line...), '\n'))
	stop()
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrDeadlineExceeded) && ctx.Err() != nil {
		err = ctx.Err()
	}
	if written > 0 || !errors.Is(err, ctx.Err()) {
		p.broken = fmt.Errorf("write to the CLI: %w", err)
		return p.broken
	}
	return err
}

// CloseInput tells the CLI that nothing more will come.
func (p *Process) CloseInput() error {
	p.writing.Lock()
	defer p.writing.Unlock()
	if p.broken == nil {
		p.broken = errors.New("the CLI's input is closed")
		return p.input.Close()
	}
	return nil
}

// ReadLine returns the next line without its end, however long it is. At the end
// it returns io.EOF, or io.ErrUnexpectedEOF with a last line that was cut short.
// Only one goroutine may read.
func (p *Process) ReadLine() ([]byte, error) {
	line, err := p.reader.ReadBytes('\n')
	if err == nil {
		return bytes.TrimSuffix(line[:len(line)-1], []byte{'\r'}), nil
	}
	if errors.Is(err, io.EOF) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, os.ErrClosed) {
		if len(line) > 0 {
			return line, io.ErrUnexpectedEOF
		}
		return nil, io.EOF
	}
	return line, err
}

// Exited is closed when the CLI is gone and its error output has been read.
func (p *Process) Exited() <-chan struct{} { return p.exited }

// Exit describes how the CLI ended. It is valid after Exited.
type Exit struct {
	Code   int // -1 if a signal ended it
	Signal string
	Stderr string // the last lines
	Limit  string // what Kami ended it for; only for a program on trial
}

func (e Exit) Error() string {
	reason := fmt.Sprintf("the CLI ended with code %d", e.Code)
	if e.Limit != "" {
		reason = "Kami ended the CLI, because " + e.Limit
	} else if e.Signal != "" {
		reason = "the CLI was ended by the signal " + e.Signal
	}
	if e.Stderr != "" {
		reason += ": " + e.Stderr
	}
	return reason
}

// Exit waits for the CLI to end.
func (p *Process) Exit() Exit {
	<-p.exited
	exit := Exit{Stderr: p.Stderr(), Limit: p.program.Exceeded()}
	if p.flood != nil && p.flood.over.Load() {
		exit.Limit = fmt.Sprintf("it wrote more than %d MB", trialOutput>>20)
	}
	var failed *exec.ExitError
	if errors.As(p.exit, &failed) {
		exit.Code = failed.ExitCode()
		if status, ok := failed.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			exit.Signal = status.Signal().String()
		}
	} else if p.exit != nil {
		exit.Code = -1
	}
	return exit
}

// Stderr returns the last lines the CLI wrote there.
func (p *Process) Stderr() string { return p.stderr.lines(stderrLines) }

// Stop ends the CLI and everything it started. interrupt, which may be nil, asks
// it to end the turn and returns when that has happened. An error means that a
// process is still running.
func (p *Process) Stop(interrupt func(context.Context) error) error {
	p.stop.Do(func() {
		if interrupt != nil && !p.gone() {
			ctx, cancel := context.WithTimeout(context.Background(), stopGrace)
			finished := make(chan struct{})
			go func() { defer close(finished); _ = interrupt(ctx) }()
			select {
			case <-finished:
			case <-ctx.Done():
			case <-p.exited:
			}
			cancel()
		}
		// Seen now, because children of a CLI that has ended are nobody's.
		family := descendants(p.PID())
		if !p.gone() {
			p.signal(syscall.SIGTERM)
			select {
			case <-p.exited:
			case <-time.After(stopGrace):
			}
		}
		p.signal(syscall.SIGKILL)
		p.left = stopSession(p.session, p.groups, family)
		<-p.exited
		_ = p.CloseInput()
	})
	return p.left
}

func (p *Process) gone() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

// signal reaches the CLI's process group, which also holds most of its commands.
func (p *Process) signal(signal syscall.Signal) { _ = syscall.Kill(-p.PID(), signal) }

// flood ends a program that writes without end. The Host keeps a line until it is
// whole, and one that never ends would take all its memory.
type flood struct {
	source io.Reader
	left   int
	stop   func()
	over   atomic.Bool
}

func (f *flood) Read(buffer []byte) (int, error) {
	if f.left == 0 {
		if !f.over.Swap(true) {
			f.stop()
		}
		return 0, io.EOF
	}
	n, err := f.source.Read(buffer[:min(len(buffer), f.left)])
	f.left -= n
	return n, err
}

// tail keeps the end of what is written to it.
type tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *tail) Write(data []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, data...)
	if extra := len(t.data) - stderrLimit; extra > 0 {
		t.data = append(t.data[:0], t.data[extra:]...)
	}
	return len(data), nil
}

func (t *tail) lines(count int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.data)), "\n")
	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}
