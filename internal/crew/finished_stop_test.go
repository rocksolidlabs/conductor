package crew

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// A managed run finished by its outcome has ended: what becomes of its
// members' sessions afterwards (a person stopping one from its page, the
// run's Stop, the server's stop and its next start) leaves its state and
// its outcome as they were, in the engine and in the ledger, for members
// in their terminals and as chats. A run stopped while it runs is still
// recorded stopped.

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
				if lead.Info().Status.Ended() {
					t.Fatal("the lead's session ended with the run: it stays for a look")
				}

				// A person stops the lead's session from its page.
				if err := lead.Stop(t.Context()); err != nil {
					t.Fatal(err)
				}
				waitFake(t, "the lead marked ended", func() bool {
					r, _ := e.Get(run.ID)
					return slices.ContainsFunc(r.Members, func(m MemberState) bool { return m.Name == "lead" && m.Status == MemberEnded })
				})
				heldFinished(t, e, run.ID, outcome, ended, "the lead's session's stop")

				// A provider's stop finds nothing running.
				if err := e.StopIfRunning(t.Context(), run.ID, "stopped by a provider"); !errors.Is(err, ErrRunNotRunning) {
					t.Fatalf("a provider's stop of the finished run: %v", err)
				}

				// The run's Stop stops the sessions left, and the run keeps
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
