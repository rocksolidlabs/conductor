package crew

import (
	"context"
	"errors"
	"maps"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// The app of an attempt: the services its project manifest names, in its
// worktree. They run only once somebody asks for them: the attempt's agent
// (task_app), or a person who opens its preview (StartApp). Until then the
// worktree is ready without them, and nothing listens on its ports.
//
// A start runs them in the manifest's order and waits for the ready probes.
// One that fails, and a service that exits while the app is in use, stops
// the others too, with why, and the next ask starts them all anew, on the
// worktree's code as it is then.
//
// A result's checkout starts them before its checks, asked by nobody
// (prepareTree): that the app starts is part of what a result has to pass.
// So does the preview of a candidate, which a person has just opened.

// The states of an app.
const (
	AppStopped  = "stopped"
	AppStarting = "starting"
	AppRunning  = "running"
)

// ErrNoApp is an attempt whose manifest names no services.
var ErrNoApp = errors.New("the attempt has no app to start: its project manifest names no services")

// App is an attempt's app as it is now: its state, why it stopped or did not
// start, its ports by name and its preview (naming the tree's secret, never
// giving it).
type App struct {
	State   string         `json:"state"`
	Why     string         `json:"why,omitempty"`
	Ports   map[string]int `json:"ports,omitempty"`
	Preview string         `json:"preview,omitempty"`
}

// appStart is one start of an app: done is closed once it answers, or has
// not started.
type appStart struct{ done chan struct{} }

func (s *appStart) over() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// onAsk reports whether t starts its services when asked: a worktree's.
func (t *tree) onAsk() bool {
	return t.kind == ledger.TreeWorktree && len(t.man.m.Services) > 0
}

// name is what t's services make of it, in words.
func (t *tree) name() string {
	if t.onAsk() {
		return "the app"
	}
	return "the tree"
}

// inUse reports whether t's services have answered, so that the exit of one
// is no failure to start. The caller holds e.mu.
func (t *tree) inUse() bool {
	if t.onAsk() {
		return t.app == nil || t.app.over()
	}
	return t.ready
}

// appNow is t's app as it is. The caller holds e.mu.
func (t *tree) appNow() App {
	out := App{State: AppRunning, Ports: maps.Clone(t.ports), Preview: t.preview}
	switch {
	case t.app == nil:
		out.State, out.Why = AppStopped, t.appWhy
	case !t.app.over():
		out.State = AppStarting
	}
	return out
}

// appTree is the worktree of a whose app can be asked for: ready, its end not
// begun; nil for none. The caller holds e.mu.
func (a *attempt) appTree() *tree {
	for _, t := range a.trees {
		if t.onAsk() && t.ready && !t.ending {
			return t
		}
	}
	return nil
}

// StartApp starts the app of attempt n of a run's task unless it runs or is
// starting (again starts one that runs anew), waits for it while ctx lasts,
// and answers with the app as it is then.
func (e *Engine) StartApp(ctx context.Context, runID, taskID string, n int, again bool) (App, error) {
	e.mu.Lock()
	r := e.runs[runID]
	if r == nil {
		e.mu.Unlock()
		return App{}, ErrRunNotFound
	}
	t := r.task(taskID)
	if t == nil {
		e.mu.Unlock()
		return App{}, ErrTaskNotFound
	}
	for _, a := range t.attempts {
		if a.n == n {
			e.mu.Unlock()
			return e.startApp(ctx, r, a, again)
		}
	}
	e.mu.Unlock()
	return App{}, ErrNotRunning
}

// StartOwnApp is StartApp for the attempt of a session, asked by its agent.
func (e *Engine) StartOwnApp(ctx context.Context, sessionID string, again bool) (App, error) {
	r, a, err := e.attemptOf(sessionID)
	if err != nil {
		return App{}, err
	}
	return e.startApp(ctx, r, a, again)
}

func (e *Engine) startApp(ctx context.Context, r *run, a *attempt, again bool) (App, error) {
	e.mu.Lock()
	t := a.appTree()
	if t == nil || r.stopping || !a.closedAt.IsZero() {
		open := a.closedAt.IsZero() && a.state == ledger.AttemptRunning && !r.stopping
		e.mu.Unlock()
		if open {
			return App{}, ErrNoApp
		}
		return App{}, ErrNotRunning
	}
	s := t.app
	if s == nil || (again && s.over()) {
		s = &appStart{done: make(chan struct{})}
		t.app, t.appWhy = s, ""
		t.busy.Add(1)
		go e.runApp(r, a, t, s)
		r.touch()
	}
	e.mu.Unlock()
	select {
	case <-s.done:
	case <-ctx.Done():
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return t.appNow(), nil
}

// runApp makes the start s of t's app: what still runs of it is stopped, its
// services are started, and its ready probes pass, or it is stopped again
// with why. It holds t, so the tree's end waits for it; a start that end
// comes during is left to it, its services stopped for its reason.
func (e *Engine) runApp(r *run, a *attempt, t *tree, s *appStart) {
	defer t.busy.Done()
	t.apps.Lock()
	defer t.apps.Unlock()
	e.endServices(r.teardown, r, t, "the app was started again")
	e.mu.Lock()
	t.dead, t.died = nil, make(chan struct{})
	e.mu.Unlock()
	stage, err := e.serve(a.ctx, r, a, t)
	e.mu.Lock()
	defer e.mu.Unlock()
	if dead := t.exited(); err == nil && dead != nil {
		stage, err = "service "+dead.ch.ID, errors.New(beforeReadyWords(t, dead))
	}
	if err != nil {
		ending := t.ending || a.ctx.Err() != nil
		if !ending {
			e.mu.Unlock()
			e.endServices(r.teardown, r, t, "the app did not start")
			e.mu.Lock()
		}
		t.app, t.appWhy = nil, session.CleanMessage(err.Error())
		if !ending {
			// The whole run reads its log: what the service printed is for who asked.
			r.note(session.ActivityError, "task %s: attempt %d: the app did not start: %s", a.t.def.ID, a.n, stage)
		}
	}
	close(s.done)
	r.touch()
}

// appLost stops t's app, a service of which exited while it was in use: why
// is what the others' end and the next to ask are told. It is called under
// e.mu, by the exit's record, and waits for nothing.
func (e *Engine) appLost(r *run, t *tree, why string) {
	if t.app == nil || t.ending {
		return
	}
	t.app, t.appWhy = nil, session.CleanMessage(why)
	t.busy.Add(1)
	go func() {
		defer t.busy.Done()
		t.apps.Lock()
		defer t.apps.Unlock()
		e.mu.Lock()
		again := t.app != nil // asked for since: its start has ended them
		e.mu.Unlock()
		if !again {
			e.endServices(r.teardown, r, t, "another service of the app had exited")
		}
	}()
}
