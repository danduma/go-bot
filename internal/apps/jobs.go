package apps

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
	"kami/harness/schedule"
)

// A job is a script of an App that runs at set times, without a model.
// Its next time is saved only when a run has ended. So a time that passed while Kami
// was off, and a run that was cut off, happen once more afterwards.

//go:embed job_runtime.mjs
var jobRuntime []byte

const (
	jobPatience   = 5 * time.Minute
	jobRetry      = time.Minute // After trouble that is Kami's own, not the job's.
	jobLook       = time.Hour   // The longest wait, in case the computer's clock is set.
	jobsAtOnce    = 4
	jobErrorBytes = 2000
)

type JobOptions struct {
	// Allow reports whether the App may have jobs. Call Replan when that changed.
	Allow func(context.Context, string) (bool, error)
	Fetch *FetchService
	Ask   *AskService
	// Tools are Kami's tools for the jobs of this App, bound to what the owner allows.
	Tools func(context.Context, JobProcess) ([]agent.Tool, error)
	// Run runs the script to its end within bounds. When ctx ends, it stops the script
	// and everything that the script started before it returns.
	Run func(context.Context, JobProcess) error
	// Report tells the owner in the App's conversation. It may be called again with the
	// same failure if an earlier call was cut off.
	Report func(context.Context, JobFailure) error
	// Socket is where the Host serves SocketHandler.
	Socket string
}

// JobProcess is one run of a job.
type JobProcess struct {
	App, Name string
	Folder    string // The project as it was published, to read.
	Script    string // A file in Folder.
	Runtime   string // Loaded before the script; gives it `kami`.
	Temporary string // The only place to write. It goes when the run ends.
	Session   string // The secret by which SocketHandler knows the run.
	Socket    string
}

type JobFailure struct {
	App, Name string
	Since     string // The same for all calls about one failure.
	Error     string
}

type JobService struct {
	store   *Store
	options JobOptions
	runtime string
	limit   time.Duration
	stop    context.CancelFunc
	done    chan struct{}

	wake  chan func() // An App changed. The function lets simulated time go on.
	ended chan jobEnd

	mu       sync.Mutex
	planned  map[string]string     // What was live in each App when its jobs were last planned.
	sessions map[string]JobProcess // By secret, while the run lasts.

	// Only the loop uses these.
	running map[string]context.CancelFunc // By App: its jobs run one at a time.
	later   map[jobWork]time.Time         // Not again before this time.
}

// jobWork is something to do for a job: a run, or a report of its failure.
type jobWork struct {
	app, name string
	report    bool
}

type jobEnd struct {
	jobWork
	rule, since string // As they were when the work began.
	started     string
	err         error
	stopped     bool // The App was deleted or lost its jobs meanwhile.
	release     func()
}

func NewJobService(store *Store, options JobOptions) *JobService {
	return &JobService{store: store, options: options, limit: jobPatience,
		runtime: filepath.Join(filepath.Dir(store.appRoot), "job-runtime.mjs"),
		done:    make(chan struct{}), wake: make(chan func(), 1), ended: make(chan jobEnd),
		planned: map[string]string{}, sessions: map[string]JobProcess{},
		running: map[string]context.CancelFunc{}, later: map[jobWork]time.Time{}}
}

// Start begins with what was missed. SocketHandler must be served by now.
func (s *JobService) Start(ctx context.Context) error {
	if err := os.WriteFile(s.runtime, jobRuntime, 0o600); err != nil {
		return err
	}
	ctx, s.stop = context.WithCancel(ctx)
	go s.loop(ctx)
	return nil
}

// Close stops the running jobs and waits for them. They run again after the next Start.
func (s *JobService) Close() {
	if s.stop != nil {
		s.stop()
		<-s.done
	}
}

// Changed hears of every change of an App, and plans again after a publication.
func (s *JobService) Changed(change Change) {
	s.mu.Lock()
	published, known := s.planned[change.App]
	s.mu.Unlock()
	if change.App != "" && !change.Deleted && known && published == change.published {
		return // Only its records or its title.
	}
	s.Replan()
}

// Replan looks again at what every App may run. It does not wait for that.
func (s *JobService) Replan() {
	release := clock.Hold()
	select {
	case s.wake <- release:
	default:
		release() // The one that waits already covers this change too.
	}
}

func (s *JobService) loop(ctx context.Context) {
	defer close(s.done)
	var work sync.WaitGroup
	defer work.Wait()
	timer := clock.NewTimer(0)
	defer timer.Stop()
	planned := false
	for {
		release := func() {}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case release = <-s.wake:
			planned = false
		case end := <-s.ended:
			release = end.release
			s.settle(ctx, end)
		}
		if !planned {
			planned = s.plan(ctx)
		}
		wait := s.begin(ctx, &work)
		if !planned {
			wait = min(wait, jobRetry)
		}
		timer.Reset(wait)
		release()
	}
}

// plan saves the jobs of every live build. It reports whether all could be read.
func (s *JobService) plan(ctx context.Context) bool {
	list, err := s.store.List(ctx)
	if err != nil {
		slog.Error("list Apps for their jobs", "error", err)
		return false
	}
	planned, complete := map[string]string{}, true
	forbidden := map[string]bool{}
	for _, app := range list {
		// Read first: a publication from now on is a change, and comes here again.
		index, err := s.store.index(app.ID)
		allowed := false
		if err == nil {
			allowed, err = s.options.Allow(ctx, app.ID)
		}
		if err == nil {
			forbidden[app.ID] = !allowed
			err = s.store.planJobs(ctx, app.ID, allowed, clock.Now())
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			slog.Error("plan the jobs of an App", "app", app.ID, "error", err)
			complete = false
		}
		planned[app.ID] = index.published()
	}
	s.mu.Lock()
	s.planned = planned
	s.mu.Unlock()
	for id, cancel := range s.running {
		if _, there := planned[id]; !there || forbidden[id] {
			cancel()
		}
	}
	return complete
}

// begin starts what is due and returns how long until there is more. What cannot start
// yet because of other work needs no time: the end of that work comes here again.
func (s *JobService) begin(ctx context.Context, work *sync.WaitGroup) time.Duration {
	rows, err := s.store.jobRows(ctx, "")
	if err != nil {
		slog.Error("read the jobs of Apps", "error", err)
		return jobRetry
	}
	now, wait := clock.Now(), jobLook
	due := func(what jobWork, at time.Time) bool {
		if later := s.later[what]; later.After(at) {
			at = later
		}
		if at.After(now) {
			wait = min(wait, at.Sub(now))
			return false
		}
		return len(s.running) < jobsAtOnce
	}
	for _, row := range rows {
		if _, busy := s.running[row.app]; busy {
			continue
		}
		report, run := jobWork{row.app, row.name, true}, jobWork{row.app, row.name, false}
		if row.failingSince != "" && !row.reported && due(report, time.Time{}) {
			s.launch(ctx, work, row, report, func(ctx context.Context) error {
				return s.options.Report(ctx, JobFailure{App: row.app, Name: row.name, Since: row.failingSince, Error: row.lastError})
			})
			continue
		}
		if at, planned := row.next(); planned && due(run, at) {
			s.launch(ctx, work, row, run, func(ctx context.Context) error { return s.execute(ctx, row) })
		}
	}
	return wait
}

func (s *JobService) launch(ctx context.Context, work *sync.WaitGroup, row jobRow, what jobWork, do func(context.Context) error) {
	delete(s.later, what)
	own, cancel := context.WithCancel(ctx)
	s.running[row.app] = cancel
	end := jobEnd{jobWork: what, rule: row.rule, since: row.failingSince, started: now(), release: clock.Hold()}
	work.Go(func() {
		defer cancel()
		end.err = do(own)
		end.stopped = own.Err() != nil
		select {
		case s.ended <- end:
		case <-ctx.Done(): // Nothing is saved, so it happens again after a restart.
			end.release()
		}
	})
}

// settle saves how the work ended.
func (s *JobService) settle(ctx context.Context, end jobEnd) {
	delete(s.running, end.app)
	// What plan stopped says nothing about the job. If the owner allows it again before the
	// old run has ended, its new plan stays as it is.
	if ctx.Err() != nil || end.stopped {
		return
	}
	row, err := s.store.job(ctx, end.app, end.name)
	if errors.Is(err, ErrNotFound) {
		return // The App or this job is gone.
	}
	switch {
	case err != nil:
	case end.report:
		if err = end.err; err == nil && row.failingSince == end.since {
			row.reported = true
			err = s.store.updateJob(ctx, row)
		}
	default:
		row.lastRun = end.started
		if end.err != nil {
			slog.Info("a job of an App failed", "app", end.app, "job", end.name, "error", end.err)
		}
		switch {
		case row.rule == "": // A new build broke it meanwhile, and lastError says how.
		case end.err != nil:
			row.fail(jobError(end.err))
		default:
			row.works()
		}
		if row.rule == end.rule { // Otherwise a new build has just set the next time.
			var occurrence schedule.Occurrence
			if occurrence, err = schedule.ResolveRecurringOccurrence(row.schedule, clock.Now()); err != nil {
				break
			}
			row.schedule.ScheduledAt = occurrence.NextScheduledAt
		}
		err = s.store.updateJob(ctx, row)
	}
	if err != nil {
		slog.Error("finish a job of an App", "app", end.app, "job", end.name, "report", end.report, "error", err)
		s.later[end.jobWork] = clock.Now().Add(jobRetry)
	}
}

// jobError keeps the end, where Node says what went wrong.
func jobError(err error) string {
	text := err.Error()
	if len(text) > jobErrorBytes {
		text = "…" + text[len(text)-jobErrorBytes:]
	}
	return strings.ToValidUTF8(text, "")
}

func (s *JobService) execute(ctx context.Context, row jobRow) error {
	folder, err := s.store.jobFolder(ctx, row.app)
	if err != nil {
		return err
	}
	temporary, err := os.MkdirTemp("", "kami-job-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(temporary); err != nil {
			slog.Warn("remove the temporary folder of a job", "error", err)
		}
	}()
	process := JobProcess{App: row.app, Name: row.name, Folder: folder, Script: filepath.Join(folder, filepath.FromSlash(row.script)),
		Runtime: s.runtime, Temporary: temporary, Session: rand.Text(), Socket: s.options.Socket}
	s.mu.Lock()
	s.sessions[process.Session] = process
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.sessions, process.Session)
		s.mu.Unlock()
	}()
	// A real limit, independent of the simulated product clock.
	ctx, cancel := context.WithTimeout(ctx, s.limit)
	defer cancel()
	err = s.options.Run(ctx, process)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("it was still running after %s and was stopped: %w", s.limit, err)
	}
	return err
}
