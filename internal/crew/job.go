package crew

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// A job is a heavy command that an attempt's agent hands over: tests, a build.
// It runs in the attempt's worktree once its turn in the line has come (line.go),
// a step with a receipt of its own, and the agent sleeps meanwhile. The agent is
// told once how it ended: by the call that waits for it, or, when none waits as
// it ends (it took longer than a call may, or somebody interrupted the agent), by
// one line typed into its session. So a job is no call's: it goes on until it
// ends, its agent stops it, or the attempt's result or end does.
//
// The agents of a crew in Yolo run anything, so they hand over any command. In
// another crew they hand over only checks that its plan or its project manifest
// names, as those name them, which run on a result anyway.

// The states of a job.
const (
	JobWaits = "waits"
	JobRuns  = "runs"
	JobEnded = "ended"
)

// JobWait bounds how long a call waits for a job: under the ten minutes that
// agents give one.
const JobWait = 9*time.Minute + 30*time.Second

// maxJobCalls bounds the calls that wait for a job at once.
const maxJobCalls = 8

// jobLog is the log of an attempt's last job, beside its task files.
const jobLog = taskDir + "/job.log"

var (
	// ErrJobOpen is another job asked for while one waits or runs.
	ErrJobOpen = errors.New("your last job has not ended: wait for it, or stop it first")
	// ErrNoJob is a question about a job nobody handed over.
	ErrNoJob = errors.New("there is no job: hand over a command, or one of your task's checks")
	// ErrJobCommand is a command handed over in a crew that is not in Yolo.
	ErrJobCommand = errors.New("this crew is not in Yolo: hand over one of these checks, by its id")

	errJobStopped = errors.New("its agent stopped it")
	errJobUnread  = errors.New("the attempt's result was handed in")
)

// JobAsk is what an agent asks: that argv run, or the check by its id; that its
// job stop; or nothing but how the last one goes.
type JobAsk struct {
	Argv           []string `json:"argv,omitempty"`
	Check          string   `json:"check,omitempty"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
	Stop           bool     `json:"stop,omitempty"`
}

// Job is a job as its agent is told of it: its command, its state, and once it
// ended how, its exit when it ran to its end, the last of its output, and the
// file in the agent's folder that has more.
type Job struct {
	What  string `json:"what"`
	State string `json:"state"`
	Ended string `json:"ended,omitempty"`
	Exit  *int   `json:"exit,omitempty"`
	Tail  string `json:"tail,omitempty"`
	Log   string `json:"log,omitempty"`
}

// job is a job as the engine holds it, under e.mu: waits counts the calls that
// wait for it. over is closed once row, its receipt less its log, is its last.
// line is set once a line says how it ended, and known once its agent read that, or
// has no use for it: no line says it from then on.
type job struct {
	ch    Check
	stop  context.CancelCauseFunc
	over  chan struct{}
	row   ledger.CheckRow
	log   string
	waits int
	line  bool
	known atomic.Bool // read without e.mu as the line is typed
}

// AskJob does what the agent of a session asks of its attempt's job, and waits
// for the job's end while ctx lasts, JobWait at most.
func (e *Engine) AskJob(ctx context.Context, sessionID string, ask JobAsk) (Job, error) {
	r, a, err := e.attemptOf(sessionID)
	if err != nil {
		return Job{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	j := a.job
	switch open := j != nil && !isClosed(j.over); {
	case ask.Stop && (len(ask.Argv) > 0 || ask.Check != ""):
		return Job{}, invalidf("stop ends your job: give it alone")
	case len(ask.Argv) > 0 || ask.Check != "":
		if open {
			return Job{}, ErrJobOpen
		}
		if j, err = e.startJob(r, a, ask); err != nil {
			return Job{}, err
		}
	case j == nil:
		return Job{}, ErrNoJob
	case ask.Stop:
		j.stop(errJobStopped)
	}
	if j.waits >= maxJobCalls {
		return Job{}, invalidf("%d calls wait for your job already", maxJobCalls)
	}
	j.waits++
	e.mu.Unlock()
	select {
	case <-j.over:
	case <-ctx.Done():
	case <-time.After(e.jobWait):
	}
	e.mu.Lock()
	j.waits--
	if isClosed(j.over) && ctx.Err() == nil {
		a.jobKnown(j)
	}
	e.tellOfJob(r, a)
	return a.jobNow(j), nil
}

// jobKnown says that a's agent needs no line to tell it how j ended, nil for no
// job. The caller holds e.mu.
func (a *attempt) jobKnown(j *job) {
	if j != nil {
		j.known.Store(true)
		a.m.handoffs = slices.DeleteFunc(a.m.handoffs, handoff.moot)
	}
}

// moot reports whether h is a line nobody needs, none of it in its agent's prompt.
func (h handoff) moot() bool { return h.job != nil && h.job.known.Load() && !h.typed }

// errMoot is why such a line is not typed.
var errMoot = errors.New("its agent knows already")

// unlessMoot refuses the write of h's text once it is moot, asked as it is made
// (session.Submission.Hold): the line may have waited long for its turn. Never its
// Enter's, whose text is there by then.
func (h handoff) unlessMoot() func() (session.Held, error) {
	if h.job == nil {
		return nil
	}
	typed := false
	return func() (session.Held, error) {
		if !typed && h.moot() {
			return nil, errMoot
		}
		typed = true
		return nil, nil
	}
}

// jobChecks are the checks a's agent hands over by their id: its own task's, then
// the manifest's verify steps, which t has, and those of the tasks its own needs,
// whose results it builds on or reviews. None of those that Conductor runs beside
// the review (testsBeside). The caller holds e.mu.
func (a *attempt) jobChecks(r *run, t *tree) []Check {
	checks := slices.Clone(a.t.def.Checks)
	if t != nil {
		checks = append(checks, t.man.m.Verify...)
	}
	for _, def := range r.plan {
		if slices.Contains(a.t.def.Needs, def.ID) {
			checks = append(checks, def.Checks...)
		}
	}
	named := map[string]bool{}
	for _, c := range r.testsBeside(a, t) {
		named[c.ch.ID] = true
	}
	return slices.DeleteFunc(checks, func(ch Check) bool {
		again := named[ch.ID]
		named[ch.ID] = true
		return again
	})
}

// startJob starts the job ask names. The caller holds e.mu.
func (e *Engine) startJob(r *run, a *attempt, ask JobAsk) (*job, error) {
	t := &tree{kind: ledger.TreeWorktree, cwd: filepath.Join(a.worktree, r.prefix), a: a} // a run without a manifest has none
	for _, own := range a.trees {
		if own.kind == ledger.TreeWorktree {
			t = own
		}
	}
	if !a.closedAt.IsZero() || a.state != ledger.AttemptRunning || r.stopping || t.ending {
		return nil, ErrNotRunning
	}
	for _, c := range r.testsBeside(a, t) {
		if ask.Check == c.ch.ID || ask.Check == "" && slices.Equal(ask.Argv, c.ch.Argv) {
			return nil, invalidf("%s", r.testIsConductors(a, c.ch.ID))
		}
	}
	checks := a.jobChecks(r, t)
	ids := "none"
	if len(checks) > 0 {
		ids = strings.Join(checkIDs(checks), ", ")
	}
	ch := Check{ID: "job", Argv: slices.Clone(ask.Argv), TimeoutSeconds: ask.TimeoutSeconds}
	if ask.Check != "" {
		i := slices.IndexFunc(checks, func(ch Check) bool { return ch.ID == ask.Check })
		if i < 0 || len(ask.Argv) > 0 || ask.TimeoutSeconds != 0 {
			return nil, invalidf("a job is a command, or one of these checks by its id alone: %s", ids)
		}
		ch = checks[i]
	} else if !r.yolo {
		return nil, fmt.Errorf("%w: %s. Run another command yourself", ErrJobCommand, ids)
	}
	if err := ch.validate("the job"); err != nil {
		return nil, err
	}
	a.jobKnown(a.job)
	ctx, stop := context.WithCancelCause(a.ctx)
	a.job = &job{ch: ch, stop: stop, over: make(chan struct{})}
	r.checks.Add(1)
	t.busy.Add(1)
	go e.runJob(ctx, r, a, t, a.job)
	return a.job, nil
}

// runJob runs j in t, its attempt's worktree, and sees that its agent is told
// how it ended.
func (e *Engine) runJob(ctx context.Context, r *run, a *attempt, t *tree, j *job) {
	defer r.checks.Done()
	defer t.busy.Done()
	defer j.stop(nil)
	row, err := e.runStep(ctx, r, a, t, ledger.PhaseJob, j.ch, 0)
	if err != nil {
		row.Error = err.Error()
	}
	log := ""
	if l, ok := e.lookup(a.sessionID); ok && writeJobLog(l, t, row.Log) == nil {
		log = jobLog
	}
	row.Log = nil
	e.mu.Lock()
	defer e.mu.Unlock()
	j.row, j.log = row, log
	close(j.over)
	e.tellOfJob(r, a)
}

// writeJobLog writes log, without the secret of t, its tree, as the log of a job
// of l's agent.
func writeJobLog(l *session.Local, t *tree, log []byte) error {
	if t.secret != "" {
		log = bytes.ReplaceAll(log, []byte(t.secret), []byte("${CONDUCTOR_TREE_SECRET}"))
	}
	return writeBeside(l, map[string][]byte{jobLog: log})
}

// writeBeside writes files beside the task files, in the folder that l, an agent's
// session, holds open. What lies at a name by then is taken away, never opened.
func writeBeside(l *session.Local, files map[string][]byte) error {
	folder, err := l.FolderCopy()
	if err != nil {
		return err
	}
	defer folder.Close()
	root, err := folder.Root()
	if err != nil {
		return err
	}
	defer root.Close()
	for name, data := range files {
		if err := root.Mkdir(path.Dir(name), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		_ = root.Remove(name)
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		if _, err = f.Write(data); errors.Join(err, f.Close()) != nil {
			return err
		}
	}
	return nil
}

// tellOfJob has a's agent told by one line how its job ended, once, unless it
// knows or a call waits for it. One that ends while a result is taken waits for
// that: refused, the result asks again. The caller holds e.mu.
func (e *Engine) tellOfJob(r *run, a *attempt) {
	j := a.job
	if j == nil || !isClosed(j.over) || j.line || j.known.Load() || j.waits > 0 || a.state != ledger.AttemptRunning || r.stopping {
		return
	}
	l, ok := e.lookup(a.sessionID)
	if !ok || l.Info().Status.Ended() {
		return
	}
	j.line = true
	what, how := commandWords(j.ch.Argv), " "+j.ended()+"."
	if j.log != "" {
		how += " Log: " + j.log
	}
	e.hand(r, a.m, l, handoff{from: conductorName, text: "Conductor: " + what + how, line: rowText("Conductor: ", what, how), job: j})
}

// jobPending reports whether a's agent waits for its job, or for a line of the
// engine's that is not typed yet: that its job ended, or that there is something to
// compare (tests.go). The caller holds e.mu.
func (a *attempt) jobPending() bool {
	return a.job != nil && !isClosed(a.job.over) || a.m.typing == conductorName || slices.ContainsFunc(a.m.handoffs, func(h handoff) bool { return h.from == conductorName })
}

// jobNow is j as its agent is told of it. The caller holds e.mu.
func (a *attempt) jobNow(j *job) Job {
	out := Job{What: commandWords(j.ch.Argv), State: JobRuns}
	switch t := a.turn.shown(); {
	case isClosed(j.over):
		out.State, out.Ended, out.Tail, out.Log = JobEnded, j.ended(), j.row.Tail, j.log
		if j.row.State == ledger.CheckFinished && j.row.PID != 0 {
			exit := j.row.Exit
			out.Exit = &exit
		} else {
			out.Ended = strings.TrimPrefix(j.row.Error, j.ch.ID+" ")
		}
	case t != nil && t.Waits:
		out.State = JobWaits
	}
	return out
}

// ended says in a few words how j ended.
func (j *job) ended() string {
	took := j.row.FinishedAt.Sub(j.row.ProcessStartedAt).Round(time.Second)
	switch {
	case j.row.State == ledger.CheckInterrupted:
		return "was stopped"
	case j.row.PID == 0:
		return "could not run"
	case j.row.TimedOut:
		return fmt.Sprintf("timed out after %s", took)
	case j.row.Signal != "":
		return fmt.Sprintf("ended by %s after %s", j.row.Signal, took)
	}
	return fmt.Sprintf("exited %d after %s", j.row.Exit, took)
}
