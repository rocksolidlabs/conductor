package crew

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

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
// outcome, never stopped.
func heldFinished(t *testing.T, e *Engine, runID, outcome, after string) Run {
	t.Helper()
	r, ok := e.Get(runID)
	if !ok {
		t.Fatalf("after %s the engine holds no run %s", after, runID)
	}
	if r.State != RunFinished || r.Outcome != outcome || r.StoppedAt != nil {
		t.Fatalf("after %s the run is %s/%q, stopped at %v", after, r.State, r.Outcome, r.StoppedAt)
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
				heldFinished(t, e, run.ID, outcome, "the lead's session's stop")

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
				r := heldFinished(t, e, run.ID, outcome, "the run's Stop")
				for _, m := range r.Members {
					if m.SessionID != "" && !sessionByID(t, fl, m.SessionID).Info().Status.Ended() {
						t.Fatalf("member %s's session %s is still up after the run's Stop", m.Name, m.SessionID)
					}
				}
				ledgerRun(t, ld, run.ID, "finished "+outcome+" after the Stop", finishedAs(outcome))
				if kinds := sqlKinds(t, ld, run.ID); slices.Contains(kinds, "run.stopped") {
					t.Fatalf("the Stop of a finished run wrote a stop: %v", kinds)
				}

				// The server's stop (Server.Shutdown stops every run not
				// stopped) and its next start over the same ledger.
				if err := e.Stop(t.Context(), run.ID); err != nil {
					t.Fatal(err)
				}
				heldFinished(t, e, run.ID, outcome, "the server's stop")
				_, _, ld2 := restart(t, e, ld, ldir, run.ID)
				ledgerRun(t, ld2, run.ID, "finished "+outcome+" after the restart", finishedAs(outcome))
				loaded, ok, err := SQLLedger(ld2).Load(t.Context(), run.ID)
				if err != nil || !ok {
					t.Fatalf("the restarted ledger's run: %v %v", ok, err)
				}
				if rec := Recovered(Run{}, loaded); rec.State != RunFinished || rec.Outcome != outcome || rec.StoppedAt != nil {
					t.Fatalf("after the restart the run reads %s/%q, stopped at %v", rec.State, rec.Outcome, rec.StoppedAt)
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
