package crew

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// A managed run finished by its outcome has ended: what becomes of its
// members' sessions afterwards (their end by themselves (letGo), a person
// stopping one from its page, the run's Stop, the server's stop and its next
// start) leaves its state and its outcome as they were, in the engine and in
// the ledger, for members in their terminals and as chats. A run stopped
// while it runs is still recorded stopped.

// memberWays are the two ways a member runs.
var memberWays = []struct {
	name string
	crew func(dir string, tasks ...Task) Crew
	chat bool
}{
	{"terminal", repoCrew, false},
	{"chat", chatCrew, true},
}

// runningAttempt is attempt n of the task, running: a chat's agent first
// takes its task line.
func runningAttempt(t *testing.T, e *Engine, fl *fakeLauncher, chat bool, runID, member, taskID string, n int) TaskState {
	t.Helper()
	if chat {
		fp, _ := chatOf(t, fl, attemptName(member, taskID, n))
		turn(t, fp, sent(t, fp, 1)[0])
	}
	return waitTaskWhere(t, e, runID, taskID, fmt.Sprintf("attempt %d running", n), func(ts TaskState) bool {
		return ts.Attempt != nil && ts.Attempt.N == n && ts.Attempt.State == ledger.AttemptRunning
	})
}

// sessionByID is the fake launcher's session of id.
func sessionByID(t *testing.T, fl *fakeLauncher, id string) *session.Local {
	t.Helper()
	fl.mu.Lock()
	defer fl.mu.Unlock()
	l := fl.byID[id]
	if l == nil {
		t.Fatalf("no session %s", id)
	}
	return l
}

// ledgerRun waits for the ledger's row of the run to satisfy ok, and for
// the events kinds, and returns the row.
func ledgerRun(t *testing.T, ld *ledger.Ledger, runID, what string, ok func(ledger.RunRow) bool, kinds ...string) ledger.RunRow {
	t.Helper()
	var row ledger.RunRow
	waitFake(t, "the ledger's run "+what, func() bool {
		got, found, err := ld.Run(context.Background(), runID)
		if err != nil || !found || !ok(got) {
			return false
		}
		row = got
		have := sqlKinds(t, ld, runID)
		for _, k := range kinds {
			if !slices.Contains(have, k) {
				return false
			}
		}
		return true
	})
	return row
}

// finishedAs reports whether a row is the run finished with outcome.
func finishedAs(outcome string) func(ledger.RunRow) bool {
	return func(r ledger.RunRow) bool { return r.State == ledger.RunFinished && r.Outcome == outcome }
}

// heldFinished fails unless the engine holds the run finished with
// outcome, never stopped, its end at ended (any when zero).
func heldFinished(t *testing.T, e *Engine, runID, outcome string, ended time.Time, after string) Run {
	t.Helper()
	r, ok := e.Get(runID)
	if !ok {
		t.Fatalf("after %s the engine holds no run %s", after, runID)
	}
	if r.State != RunFinished || r.Outcome != outcome || r.StoppedAt != nil {
		t.Fatalf("after %s the run is %s/%q, stopped at %v", after, r.State, r.Outcome, r.StoppedAt)
	}
	if r.FinishedAt == nil || !ended.IsZero() && !r.FinishedAt.Equal(ended) {
		t.Fatalf("after %s the run's end is %v, not %v", after, r.FinishedAt, ended)
	}
	return r
}

func TestAFinishedRunKeepsItsOutcomeWhateverBecomesOfItsMembersSessions(t *testing.T) {
	for _, way := range memberWays {
		for _, outcome := range []string{ledger.OutcomeSucceeded, ledger.OutcomeFailed, ledger.OutcomeCancelled} {
			t.Run(way.name+"/"+outcome, func(t *testing.T) {
				dir, ldir := newRepo(t), t.TempDir()
				e, fl, ld := decisionEngineAt(t, ldir)
				// The run's log says the lead's session ended on a goroutine
				// of its own, after the session's end the member's state is
				// read from: held back until the test has seen the lead
				// marked ended, so that the log is waited for every run.
				leadNote := make(chan struct{})
				var leadOnce sync.Once
				letLeadNote := func() { leadOnce.Do(func() { close(leadNote) }) }
				t.Cleanup(letLeadNote)
				e.beforeEndedNote = func(task string, n int) {
					if task == "build" && n == 1 {
						<-leadNote
					}
				}
				run := launchManaged(t, e, way.crew(dir, work("build", "lead"), work("docs", "writer")))
				build := runningAttempt(t, e, fl, way.chat, run.ID, "lead", "build", 1)
				docs := runningAttempt(t, e, fl, way.chat, run.ID, "writer", "docs", 1)
				commitResult(t, e, build, "built.txt", "yes\n", "built")
				waitTask(t, e, run.ID, "build", ledger.TaskSucceeded, 1)
				switch outcome {
				case ledger.OutcomeSucceeded:
					commitResult(t, e, docs, "docs.txt", "yes\n", "documented")
				case ledger.OutcomeFailed:
					// Each attempt's session ends before a result: the
					// third spends the task.
					for n := 1; ; n++ {
						if err := sessionByID(t, fl, docs.Attempt.SessionID).Stop(t.Context()); err != nil {
							t.Fatal(err)
						}
						if n == maxAttemptsPerTask {
							break
						}
						docs = runningAttempt(t, e, fl, way.chat, run.ID, "writer", "docs", n+1)
					}
				case ledger.OutcomeCancelled:
					if err := e.CancelTask(t.Context(), run.ID, "docs"); err != nil {
						t.Fatal(err)
					}
				}
				waitOutcome(t, e, run.ID, outcome)
				ledgerRun(t, ld, run.ID, "finished "+outcome, finishedAs(outcome))
				// Its end: the moment its outcome was set, which the ledger's
				// row keeps as its close.
				ended := *heldFinished(t, e, run.ID, outcome, time.Time{}, "its outcome").FinishedAt
				if row := ledgerRun(t, ld, run.ID, "closed at its end", finishedAs(outcome)); !row.ClosedAt.Equal(ended) {
					t.Fatalf("the row closed at %v, the run ended at %v", row.ClosedAt, ended)
				}
				lines := len(heldFinished(t, e, run.ID, outcome, ended, "its outcome").Log)
				lead := sessionByID(t, fl, build.Attempt.SessionID)
				// The run is done: its agents stop, the lead among them, once
				// its turn is over, which a chat's agent says. A failed run's
				// stay, and a person stops the lead's from its page.
				if way.chat {
					if lead.Info().Status.Ended() {
						t.Fatal("the lead's chat ended in its last turn")
					}
					fp, _ := chatOf(t, fl, attemptName("lead", "build", 1))
					turnEnds(t, fp, "done")
				}
				if outcome == ledger.OutcomeFailed {
					if err := lead.Stop(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				waitFake(t, "the lead's session ended", func() bool { return lead.Info().Status.Ended() })
				waitFake(t, "the lead marked ended", func() bool {
					r, _ := e.Get(run.ID)
					return slices.ContainsFunc(r.Members, func(m MemberState) bool { return m.Name == "lead" && m.Status == MemberEnded })
				})
				heldFinished(t, e, run.ID, outcome, ended, "the lead's session's end")
				// Its line in the run's log: the stop's, waited for where the
				// log holds it.
				letLeadNote()
				waitLogged(t, e, run.ID, "task build: attempt 1's session ended", 1, 10*time.Second)

				// A provider's stop finds nothing running.
				if err := e.StopIfRunning(t.Context(), run.ID, "stopped by a provider"); !errors.Is(err, ErrRunNotRunning) {
					t.Fatalf("a provider's stop of the finished run: %v", err)
				}

				// The run's Stop stops what is left, and the run keeps
				// its outcome: nothing of a stop is written, before or after
				// the Stop returns.
				if err := e.Stop(t.Context(), run.ID); err != nil {
					t.Fatal(err)
				}
				r := heldFinished(t, e, run.ID, outcome, ended, "the run's Stop")
				if len(r.Log) <= lines {
					t.Fatalf("the stops added no line to the run's log (%d lines, %d before)", len(r.Log), lines)
				}
				for _, m := range r.Members {
					if m.SessionID != "" && !sessionByID(t, fl, m.SessionID).Info().Status.Ended() {
						t.Fatalf("member %s's session %s is still up after the run's Stop", m.Name, m.SessionID)
					}
				}
				if row := ledgerRun(t, ld, run.ID, "finished "+outcome+" after the Stop", finishedAs(outcome)); !row.ClosedAt.Equal(ended) {
					t.Fatalf("after the Stop the row closed at %v, the run ended at %v", row.ClosedAt, ended)
				}
				if kinds := sqlKinds(t, ld, run.ID); slices.Contains(kinds, "run.stopped") {
					t.Fatalf("the Stop of a finished run wrote a stop: %v", kinds)
				}

				// The server's stop (Server.Shutdown stops every run not
				// stopped) and its next start over the same ledger.
				if err := e.Stop(t.Context(), run.ID); err != nil {
					t.Fatal(err)
				}
				heldFinished(t, e, run.ID, outcome, ended, "the server's stop")
				_, _, ld2 := restart(t, e, ld, ldir, run.ID)
				ledgerRun(t, ld2, run.ID, "finished "+outcome+" after the restart", finishedAs(outcome))
				loaded, ok, err := SQLLedger(ld2).Load(t.Context(), run.ID)
				if err != nil || !ok {
					t.Fatalf("the restarted ledger's run: %v %v", ok, err)
				}
				if rec := Recovered(Run{}, loaded); rec.State != RunFinished || rec.Outcome != outcome || rec.StoppedAt != nil || rec.FinishedAt == nil || !rec.FinishedAt.Equal(ended) {
					t.Fatalf("after the restart the run reads %s/%q, stopped at %v, ended at %v (not %v)", rec.State, rec.Outcome, rec.StoppedAt, rec.FinishedAt, ended)
				}
				// A record written before (its journal's) says the ledger's end.
				late := ended.Add(time.Hour)
				if rec := Recovered(Run{ID: run.ID, State: RunFinished, FinishedAt: &late}, loaded); rec.FinishedAt == nil || !rec.FinishedAt.Equal(ended) {
					t.Fatalf("a record's end over the ledger's: %v", rec.FinishedAt)
				}
				if kinds := sqlKinds(t, ld2, run.ID); slices.Contains(kinds, "run.stopped") {
					t.Fatalf("the restart wrote a stop: %v", kinds)
				}
			})
		}
	}
}

// A run stopped while it runs is stopped, its members' sessions with it,
// in the engine and in the ledger.
func TestARunningRunWhoseMembersAreStoppedIsStopped(t *testing.T) {
	for _, way := range memberWays {
		t.Run(way.name, func(t *testing.T) {
			dir, ldir := newRepo(t), t.TempDir()
			e, fl, ld := decisionEngineAt(t, ldir)
			run := launchManaged(t, e, way.crew(dir, work("build", "lead"), work("docs", "writer")))
			build := runningAttempt(t, e, fl, way.chat, run.ID, "lead", "build", 1)
			runningAttempt(t, e, fl, way.chat, run.ID, "writer", "docs", 1)
			commitResult(t, e, build, "built.txt", "yes\n", "built")
			waitTask(t, e, run.ID, "build", ledger.TaskSucceeded, 1)
			stopRun(t, e, run.ID)
			if r, _ := e.Get(run.ID); r.Outcome != "" {
				t.Fatalf("a stopped run has the outcome %q", r.Outcome)
			}
			ledgerRun(t, ld, run.ID, "stopped", func(r ledger.RunRow) bool { return r.State == ledger.RunStopped && r.Outcome == "" }, "run.stopped")
			if l := sessionByID(t, fl, build.Attempt.SessionID); !l.Info().Status.Ended() {
				t.Fatal("the lead's session is up after the run's stop")
			}
		})
	}
}

// A run reopened by a command has no end until it finishes again, then the
// moment of that finish.
func TestAReopenedRunsEndIsItsNextFinish(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	if err := e.CancelTask(t.Context(), run.ID, "build"); err != nil {
		t.Fatal(err)
	}
	first := *waitOutcome(t, e, run.ID, ledger.OutcomeCancelled).FinishedAt
	if err := e.RetryTask(t.Context(), run.ID, "build"); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.Get(run.ID); r.Outcome != "" || r.FinishedAt != nil {
		t.Fatalf("the reopened run: %q, ended at %v", r.Outcome, r.FinishedAt)
	}
	a := waitTaskWhere(t, e, run.ID, "build", "attempt 2 running", func(ts TaskState) bool {
		return ts.Attempt != nil && ts.Attempt.N == 2 && ts.Attempt.State == ledger.AttemptRunning
	})
	commitResult(t, e, a, "built.txt", "yes\n", "built")
	again := *waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded).FinishedAt
	if !again.After(first) {
		t.Fatalf("finished again at %v, first at %v", again, first)
	}
	l.runRowWhen(t, run.ID, "closed at its second finish", func(r ledger.RunRow) bool { return r.State == ledger.RunFinished && r.ClosedAt.Equal(again) })
	stopRun(t, e, run.ID)
}

// A Stop that comes while the change setting the run's outcome is being
// committed stops what runs at once, and the commit decides the rest: let
// through, the run is finished with its outcome and no stop is recorded;
// failed (a credential-bound cancel's change put back), the run is
// stopped as a running run is,
// the stop recorded, nothing running.
func TestAStopDuringTheOutcomesCommitEndsFinishedOrStopped(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(map[bool]string{false: "the commit lands", true: "the commit fails"}[fails], func(t *testing.T) {
			dir := newRepo(t)
			e, fl, l := managedEngine(t)
			run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
			build := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
			_, p := fl.attemptSession(t, build)
			// The cancel of the last task sets the outcome; its commit is
			// held at the gate.
			l.mu.Lock()
			l.blockOn, l.blocked, l.release = "run.finished", make(chan struct{}, 1), make(chan struct{})
			l.mu.Unlock()
			cancelled := make(chan error, 1)
			go func() {
				// Credential-bound: a change its ledger refuses is put back.
				_, err := e.Cancel(context.Background(), run.ID, "link:x", Command{ID: "c1", Stands: func() error { return nil }}, "build")
				cancelled <- err
			}()
			within(t, "the outcome's commit at the gate", l.blocked)
			if r, _ := e.Get(run.ID); r.Outcome != ledger.OutcomeCancelled {
				t.Fatalf("the change under commit: %q", r.Outcome)
			}
			stopped := make(chan error, 1)
			go func() { stopped <- e.Stop(context.Background(), run.ID) }()
			// The member's session ends at once, the commit still held.
			within(t, "the session stopped while the commit is held", p.Done())
			if fails {
				l.mu.Lock()
				l.failOn, l.failOnce = "run.finished", true
				l.mu.Unlock()
			}
			close(l.release)
			cerr := <-cancelled
			if err := <-stopped; err != nil {
				t.Fatalf("the stop: %v", err)
			}
			r, _ := e.Get(run.ID)
			if !fails {
				if cerr != nil {
					t.Fatalf("the cancel: %v", cerr)
				}
				if r.State != RunFinished || r.Outcome != ledger.OutcomeCancelled || r.StoppedAt != nil {
					t.Fatalf("the run: %s/%q, stopped at %v", r.State, r.Outcome, r.StoppedAt)
				}
				l.runRowWhen(t, run.ID, "finished cancelled", func(r ledger.RunRow) bool {
					return r.State == ledger.RunFinished && r.Outcome == ledger.OutcomeCancelled
				})
				if slices.Contains(l.kinds(run.ID), "run.stopped") {
					t.Fatalf("a stop was recorded: %v", l.kinds(run.ID))
				}
				return
			}
			if cerr == nil {
				t.Fatal("the cancel's commit failed, and the cancel said nothing")
			}
			if r.State != RunStopped || r.StoppedAt == nil || r.Outcome != "" {
				t.Fatalf("the run: %s/%q, stopped at %v", r.State, r.Outcome, r.StoppedAt)
			}
			l.runRowWhen(t, run.ID, "stopped", func(r ledger.RunRow) bool { return r.State == ledger.RunStopped })
			if !slices.Contains(l.kinds(run.ID), "run.stopped") {
				t.Fatalf("no stop recorded: %v", l.kinds(run.ID))
			}
			for _, m := range r.Members {
				if m.SessionID != "" {
					if l, ok := e.lookup(m.SessionID); ok && !l.Info().Status.Ended() {
						t.Fatalf("member %s's session %s runs on", m.Name, m.SessionID)
					}
				}
			}
			if ts := taskOf(t, e, run.ID, "build"); ts.State == ledger.TaskRunning {
				t.Fatalf("build runs on: %+v", ts)
			}
		})
	}
}

// endingOf reports whether a Stop is ending what runs of the finished run
// (its mark, which holds every start).
func endingOf(e *Engine, runID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.runs[runID]
	return r != nil && r.ending != nil
}

// credentialCancel cancels taskID as a credential-bound command, whose
// change the ledger refuses is put back.
func credentialCancel(e *Engine, runID, id, taskID string) error {
	_, err := e.Cancel(context.Background(), runID, "link:x", Command{ID: id, Stands: func() error { return nil }}, taskID)
	return err
}

// A Stop that meets the outcome of a cancel whose commit then fails, while
// the run's prerequisites still run: the commit puts the prerequisites back
// as they were, and the Stop, deciding on the commit before it waits for
// anything, stops the run as a running run's stop does: its context
// cancelled, so the prerequisite ends with it (its gate never opened), the
// stop recorded, nothing running, and a continuation taken.
func TestARolledBackOutcomesStopEndsTheRunsPrerequisites(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	gate := filepath.Join(t.TempDir(), "gate")
	t.Cleanup(func() { open(t, gate) })
	run := launchManaged(t, e, repoManifestCrew(dir, Manifest{Prerequisites: []Check{shStep("tools", gated(gate))}}, work("build", "lead")))
	waitFake(t, "the prerequisite running", func() bool {
		rows := l.prereqRows(run.ID)
		return len(rows) == 1 && rows[0].State == ledger.CheckRunning
	})
	l.mu.Lock()
	l.blockOn, l.blocked, l.release = "run.finished", make(chan struct{}, 1), make(chan struct{})
	l.mu.Unlock()
	cancelled := make(chan error, 1)
	go func() { cancelled <- credentialCancel(e, run.ID, "c1", "build") }()
	within(t, "the outcome's commit at the gate", l.blocked)
	stopped := make(chan error, 1)
	go func() { stopped <- e.Stop(context.Background(), run.ID) }()
	waitFake(t, "the Stop ending the run", func() bool { return endingOf(e, run.ID) })
	l.mu.Lock()
	l.failOn, l.failOnce = "run.finished", true
	l.mu.Unlock()
	close(l.release)
	if err := <-cancelled; err == nil {
		t.Fatal("the cancel's commit failed, and the cancel said nothing")
	}
	// The Stop returns with the prerequisite's gate shut: the stop ended it.
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("the stop: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the Stop waited for the prerequisite its rolled-back outcome put back")
	}
	r, _ := e.Get(run.ID)
	if r.State != RunStopped || r.StoppedAt == nil {
		t.Fatalf("the run: %s/%q, stopped at %v", r.State, r.Outcome, r.StoppedAt)
	}
	l.runRowWhen(t, run.ID, "stopped", func(r ledger.RunRow) bool { return r.State == ledger.RunStopped })
	waitFake(t, "the prerequisite interrupted", func() bool {
		rows := l.prereqRows(run.ID)
		return len(rows) == 1 && rows[0].State == ledger.CheckInterrupted
	})
	e.mu.Lock()
	rr := e.runs[run.ID]
	left, done, ctxErr := rr.prereqs, rr.stopDone, rr.ctx.Err()
	e.mu.Unlock()
	if left != 0 || !done || ctxErr == nil {
		t.Fatalf("after the stop: %d prerequisites' generations, stop done %v, context %v", left, done, ctxErr)
	}
	next, err := e.ContinueRun(t.Context(), run.ID, "")
	if err != nil {
		t.Fatalf("the continuation: %v", err)
	}
	stopRun(t, e, next.ID)
}

// holdRecheckEnds holds each Check again's start, its verification ended
// and its outcome committed, until release (afterRecheck): held is
// signalled as it is.
func holdRecheckEnds(t *testing.T, e *Engine) (held chan struct{}, release func()) {
	t.Helper()
	held, gate := make(chan struct{}, 1), make(chan struct{})
	e.afterRecheck = func(string) {
		select {
		case held <- struct{}{}:
		default:
		}
		<-gate
	}
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return held, release
}

// signal is a seam's channel: each call sends without waiting.
func signal(ch chan struct{}) func(string) {
	return func(string) {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// finishedWithAStartHeld is a run whose task's attempts are spent, checked
// again and failed again, the run finished failed and committed, the
// Check again's start held after its verification (its last Done not yet
// run).
func finishedWithAStartHeld(t *testing.T) (*Engine, *fakeLedger, Run, string, func()) {
	t.Helper()
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	build := work("build", "lead")
	build.Checks = []Check{markedCheck("test", filepath.Join(t.TempDir(), "passes"))}
	run := launchManaged(t, e, repoCrew(dir, build))
	c3 := spend(t, e, run.ID, "build", "built.txt").Attempt.Result
	waitOutcome(t, e, run.ID, ledger.OutcomeFailed)
	held, release := holdRecheckEnds(t, e)
	if _, err := recheck(e, run.ID, "r1", "build", 3, c3); err != nil {
		t.Fatal(err)
	}
	within(t, "the Check again's start held after its verification", held)
	waitTask(t, e, run.ID, "build", ledger.TaskFailed, 4)
	l.runRowWhen(t, run.ID, "finished failed again", func(r ledger.RunRow) bool {
		return r.State == ledger.RunFinished && r.Outcome == ledger.OutcomeFailed
	})
	waitFake(t, "the outcome committed", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		r := e.runs[run.ID]
		return r.outcome == ledger.OutcomeFailed && r.outcomeCommitted()
	})
	return e, l, run, c3, release
}

// While a finished run's Stop waits for a start in flight (a Check again's,
// its last Done held), a command that would start an attempt (Retry, Check
// again) is refused as a run being stopped refuses it and starts nothing;
// once the start ends the Stop returns, and the same command is taken.
func TestAFinishedRunsStopStartsNothingWhileItWaits(t *testing.T) {
	e, _, run, c3, release := finishedWithAStartHeld(t)
	waiting := make(chan struct{}, 1)
	e.finishedWaiting = signal(waiting)
	stopped := make(chan error, 1)
	go func() { stopped <- e.Stop(context.Background(), run.ID) }()
	within(t, "the Stop waiting for the run's starts", waiting)
	if err := e.RetryTask(t.Context(), run.ID, "build"); !errors.Is(err, ErrRunStopped) {
		t.Fatalf("a retry while the Stop waits: %v", err)
	}
	if _, err := recheck(e, run.ID, "r2", "build", 4, c3); err == nil || !strings.Contains(err.Error(), "the run is stopped") {
		t.Fatalf("a Check again while the Stop waits: %v", err)
	}
	if ts := taskOf(t, e, run.ID, "build"); ts.State != ledger.TaskFailed || ts.Attempts != 4 {
		t.Fatalf("a command started work while the Stop waits: %+v", ts)
	}
	release()
	if err := <-stopped; err != nil {
		t.Fatalf("the stop: %v", err)
	}
	if r, _ := e.Get(run.ID); r.State != RunFinished || r.Outcome != ledger.OutcomeFailed || r.StoppedAt != nil {
		t.Fatalf("the run after its stop: %s/%q, stopped at %v", r.State, r.Outcome, r.StoppedAt)
	}
	if err := e.RetryTask(t.Context(), run.ID, "build"); err != nil {
		t.Fatalf("a retry once the Stop returned: %v", err)
	}
	waitTaskWhere(t, e, run.ID, "build", "attempt 5 under way", func(ts TaskState) bool { return ts.Attempt != nil && ts.Attempt.N == 5 })
	stopRun(t, e, run.ID)
}

// Two Stops of one finished run at once: the second waits for the first's
// mark to go, then ends the run itself (its own pass, its own wait), and
// both return; the run is finished, no stop recorded, and the second pass
// meets only sessions the first had ended, stopping none again.
func TestTwoStopsOfAFinishedRunEndItOnce(t *testing.T) {
	e, l, run, _, release := finishedWithAStartHeld(t)
	waiting, joined := make(chan struct{}, 2), make(chan struct{}, 1)
	e.finishedWaiting, e.stopJoined = signal(waiting), signal(joined)
	var firstDone atomic.Bool
	var liveAgain atomic.Int32
	e.stopSession = func(ctx context.Context, s *session.Local) error {
		if firstDone.Load() && !s.Info().Status.Ended() {
			liveAgain.Add(1)
		}
		return s.Stop(ctx)
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		err := e.Stop(context.Background(), run.ID)
		firstDone.Store(true)
		first <- err
	}()
	within(t, "the first Stop waiting", waiting)
	go func() { second <- e.Stop(context.Background(), run.ID) }()
	within(t, "the second Stop waiting for the first", joined)
	release()
	for i, ch := range []chan error{first, second} {
		if err := <-ch; err != nil {
			t.Fatalf("stop %d: %v", i+1, err)
		}
	}
	if n := liveAgain.Load(); n != 0 {
		t.Fatalf("%d sessions the first Stop had ended were stopped again as live", n)
	}
	if r, _ := e.Get(run.ID); r.State != RunFinished || r.Outcome != ledger.OutcomeFailed || r.StoppedAt != nil {
		t.Fatalf("the run: %s/%q, stopped at %v", r.State, r.Outcome, r.StoppedAt)
	}
	if slices.Contains(l.kinds(run.ID), "run.stopped") {
		t.Fatalf("a stop was recorded: %v", l.kinds(run.ID))
	}
}

// A Stop that joins another of the same finished run says what it saw
// done: the first Stop's stop of a member's session fails, the process
// alive, and returns that error; the joined Stop tries the session again
// on its own context once the first's mark is gone, and returns what its
// own try got: nil with the session ended, or its own failure.
func TestAJoinedStopTriesTheSessionsItself(t *testing.T) {
	for _, ok := range []bool{true, false} {
		t.Run(map[bool]string{true: "its try stops it", false: "its try fails"}[ok], func(t *testing.T) {
			dir := newRepo(t)
			e, fl, l := managedEngine(t)
			run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
			build := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
			commitResult(t, e, build, "built.txt", "yes\n", "built")
			waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
			l.runRowWhen(t, run.ID, "finished", finishedRowOf(ledger.OutcomeSucceeded))
			lead := sessionByID(t, fl, build.Attempt.SessionID)
			atFirst, gate, joined := make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 1)
			e.stopJoined = signal(joined)
			var calls atomic.Int32
			refused := errors.New("the session did not stop: its process is still alive")
			e.stopSession = func(ctx context.Context, s *session.Local) error {
				switch calls.Add(1) {
				case 1:
					// The first Stop's try: held until the second has joined,
					// then refused, the process left alive.
					atFirst <- struct{}{}
					<-gate
					return refused
				default:
					if !ok {
						return refused
					}
					return s.Stop(ctx)
				}
			}
			first, second := make(chan error, 1), make(chan error, 1)
			go func() { first <- e.Stop(context.Background(), run.ID) }()
			within(t, "the first Stop at the session's stop", atFirst)
			go func() { second <- e.Stop(context.Background(), run.ID) }()
			within(t, "the second Stop waiting for the first", joined)
			close(gate)
			if err := <-first; !errors.Is(err, refused) {
				t.Fatalf("the first Stop: %v", err)
			}
			err := <-second
			if n := calls.Load(); n != 2 {
				t.Fatalf("the session's stop was tried %d times, not once by each Stop", n)
			}
			if ok {
				if err != nil {
					t.Fatalf("the joined Stop whose try stopped the session: %v", err)
				}
				if !lead.Info().Status.Ended() {
					t.Fatal("the session is up after the joined Stop's try")
				}
			} else if !errors.Is(err, refused) {
				t.Fatalf("the joined Stop whose try failed: %v", err)
			}
			if r, _ := e.Get(run.ID); r.State != RunFinished || r.Outcome != ledger.OutcomeSucceeded || r.StoppedAt != nil {
				t.Fatalf("the run: %s/%q, stopped at %v", r.State, r.Outcome, r.StoppedAt)
			}
			e.stopSession = nil
		})
	}
}

// finishedRowOf reports whether a run row is finished with outcome.
func finishedRowOf(outcome string) func(ledger.RunRow) bool {
	return func(r ledger.RunRow) bool { return r.State == ledger.RunFinished && r.Outcome == outcome }
}

// An outcome whose commit is put back leaves the run's end as it was before
// that outcome was set: none for a run that ran, the earlier finish's for a
// finished run a command reopened.
func TestARolledBackOutcomeLeavesTheRunsEndAsItWas(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), work("docs", "writer")))
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	if err := e.CancelTask(t.Context(), run.ID, "docs"); err != nil {
		t.Fatal(err)
	}
	// The last task's cancel sets an outcome; its commit fails and is put back.
	l.mu.Lock()
	l.failOn, l.failOnce = "run.finished", true
	l.mu.Unlock()
	if err := credentialCancel(e, run.ID, "c1", "build"); err == nil {
		t.Fatal("the cancel's commit failed, and the cancel said nothing")
	}
	if r, _ := e.Get(run.ID); r.Outcome != "" || r.FinishedAt != nil {
		t.Fatalf("a running run after the put-back: %q, ended at %v", r.Outcome, r.FinishedAt)
	}
	// Finished, then reopened by a retry whose commit is put back: its end
	// is the first finish's.
	if err := credentialCancel(e, run.ID, "c2", "build"); err != nil {
		t.Fatal(err)
	}
	ended := *waitOutcome(t, e, run.ID, ledger.OutcomeCancelled).FinishedAt
	l.mu.Lock()
	l.failOn, l.failOnce = "task.retried", true
	l.mu.Unlock()
	if _, err := e.Retry(context.Background(), run.ID, "link:x", Command{ID: "r1", Stands: func() error { return nil }}, "build"); err == nil {
		t.Fatal("the retry's commit failed, and the retry said nothing")
	}
	if r, _ := e.Get(run.ID); r.Outcome != ledger.OutcomeCancelled || r.FinishedAt == nil || !r.FinishedAt.Equal(ended) {
		t.Fatalf("the finished run after the put-back: %q, ended at %v, not %v", r.Outcome, r.FinishedAt, ended)
	}
}
