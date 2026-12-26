package tasks

import (
	"context"
	"strings"

	"kami/enginebridge"
	"kami/harness/workflow"
	"kami/internal/cliagents/driver"
	"kami/internal/engineadapters/cliagent"
)

// RunStep has an agent do one step of a workflow, and returns what it ends with. started
// gets the id of the task once there is one. When ctx ends, the agent is stopped. A step
// that fails is not completed; an error is something that the script has to know.
func (s *Service) RunStep(ctx context.Context, in Start, schema map[string]any, started func(Task)) (workflow.AgentResult, error) {
	var answer *workflow.Answer
	if schema != nil {
		var err error
		if answer, err = workflow.NewAnswer(schema); err != nil {
			return workflow.AgentResult{}, err
		}
		in.Prompt = answer.Ask(in.Prompt)
	}
	engine, err := s.running()
	if err != nil {
		return workflow.AgentResult{}, err
	}
	in.OneOff = true
	begun, err := s.Start(ctx, in)
	if err != nil {
		return workflow.AgentResult{}, err
	}
	task := begun.Task
	s.mu.Lock()
	e := s.tasks[task.ID]
	s.mu.Unlock()
	if e == nil {
		return workflow.AgentResult{}, invalid("the task of this step was deleted")
	}
	defer s.leaveStep(ctx, engine, e, task)
	if started != nil {
		started(task)
	}
	for corrections := 0; ; corrections++ {
		result, over, err := s.readStep(ctx, engine, e, task, answer, corrections)
		if over || err != nil {
			return result, err
		}
	}
}

// readStep waits for the answer of a step. Unless the step is over with it, the agent has
// been asked to correct it. A message of the chat comes either before the answer is read, and
// the workflow waits for what it changes, or after the step.
func (s *Service) readStep(ctx context.Context, engine *cliagent.Engine, e *entry, task Task, answer *workflow.Answer, corrections int) (result workflow.AgentResult, over bool, err error) {
	run, err := s.holdSettled(ctx, engine, e, task)
	if err != nil {
		return workflow.AgentResult{}, false, err
	}
	defer e.release()
	defer func() {
		if over { // After an error, leaveStep still has to stop the agent.
			s.endStep(e)
		}
	}()
	if run.Output == nil {
		return workflow.AgentResult{}, true, nil // read_agent shows why it failed.
	}
	if answer == nil {
		var text strings.Builder
		for _, block := range run.Output.Content {
			text.WriteString(block.Text)
		}
		return workflow.AgentResult{Value: text.String(), Completed: true}, true, nil
	}
	value, problem := answer.Read(run.Answer)
	if problem == nil {
		return workflow.AgentResult{Value: value, Completed: true}, true, nil
	}
	if corrections == workflow.Corrections {
		return workflow.AgentResult{}, true, problem
	}
	return workflow.AgentResult{}, false, s.deliver(ctx, engine, task, "", answer.Correct(problem))
}

// holdSettled is settled, and holds the task if there is no error.
func (s *Service) holdSettled(ctx context.Context, engine *cliagent.Engine, e *entry, task Task) (cliagent.RunView, error) {
	for {
		run, err := settled(ctx, engine, task)
		if err != nil {
			return cliagent.RunView{}, err
		}
		if err := e.hold(ctx); err != nil {
			return cliagent.RunView{}, err
		}
		view, err := engine.View(ctx, task.ref(), 0)
		if err == nil && view.Runs[len(view.Runs)-1].Ref == run.Ref {
			return run, nil
		}
		e.release() // The chat sent something in between.
		if err != nil {
			return cliagent.RunView{}, err
		}
	}
}

// leaveStep stops the agent if its workflow was stopped, and lets the chat have the task.
func (s *Service) leaveStep(ctx context.Context, engine *cliagent.Engine, e *entry, task Task) {
	if !s.stepping(task.ID) {
		return // The chat may be at work with it already.
	}
	tidy, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanup)
	defer cancel()
	if e.hold(tidy) == nil {
		defer e.release()
	}
	if ctx.Err() != nil && s.halt(tidy, engine, task) == nil {
		_, _ = settled(tidy, engine, task)
	}
	s.endStep(e)
}

func (s *Service) endStep(e *entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.stepping = false
}

// stepping tells whether a workflow still reads what the task does.
func (s *Service) stepping(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.tasks[id]
	return e != nil && e.stepping
}

// settled waits until nothing goes on in a task, and returns its last run. One that waits
// for a background command goes on.
func settled(ctx context.Context, engine *cliagent.Engine, task Task) (cliagent.RunView, error) {
	for {
		session, err := engine.Resume(ctx, task.ref())
		if err != nil {
			return cliagent.RunView{}, err
		}
		view, err := engine.View(ctx, task.ref(), 0)
		if err != nil {
			return cliagent.RunView{}, err
		}
		run := unfinished(view.Runs)
		if run == nil {
			return view.Runs[len(view.Runs)-1], nil
		}
		live, err := session.Subscribe(ctx, run.Ref)
		if err != nil {
			return cliagent.RunView{}, err
		}
		for range live.Events { // Closed when the run has ended.
		}
		live.Cancel()
		if err := ctx.Err(); err != nil {
			return cliagent.RunView{}, err
		}
		state, err := session.Inspect(ctx, run.Ref)
		if err != nil {
			return cliagent.RunView{}, err
		}
		if !state.Terminal() {
			return cliagent.RunView{}, enginebridge.NewError(driver.Unavailable, "CLI agents are stopping")
		}
	}
}

func unfinished(runs []cliagent.RunView) *cliagent.RunView {
	for i := range runs {
		if !runs[i].State.Terminal() {
			return &runs[i]
		}
	}
	return nil
}

// abandon stops a step whose workflow ended with an earlier Host. Nobody would read it.
func (s *Service) abandon(ctx context.Context, engine *cliagent.Engine, task Task) error {
	view, err := engine.View(ctx, task.ref(), 0)
	if enginebridge.Code(err) == driver.SessionMissing {
		return nil // It was removed a moment ago.
	}
	if err != nil || unfinished(view.Runs) == nil {
		return err
	}
	return s.halt(ctx, engine, task)
}
