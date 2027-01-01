package crew

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// waitsOf waits until the task says want, and nothing else, of what it waits for.
func waitsOf(t *testing.T, e *Engine, runID, taskID, want string) {
	t.Helper()
	waitTaskWhere(t, e, runID, taskID, "waits: "+want, func(ts TaskState) bool { return ts.Waits == want })
}

// A task that could start and does not says what it waits for, and says it no
// more once it starts.
func TestATaskSaysWhatItWaitsFor(t *testing.T) {
	t.Run("a place among the sessions", func(t *testing.T) {
		e, fl, _ := managedEngine(t)
		full := func(err error) {
			fl.mu.Lock()
			defer fl.mu.Unlock()
			fl.reserveFails = err
		}
		full(session.FullError{Max: 32})
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
		waitsOf(t, e, run.ID, "build", "waits for a free session place: all 32 are in use")
		full(nil)
		e.retryPlaces(t.Context())
		waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		waitsOf(t, e, run.ID, "build", "")
	})
	t.Run("its own agent, at work on another task", func(t *testing.T) {
		e, _, _ := managedEngine(t)
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead"), work("docs", "lead")))
		waitsOf(t, e, run.ID, "docs", "waits for lead, at work on build")
		if err := e.PauseRun(t.Context(), run.ID, true); err != nil {
			t.Fatal(err)
		}
		waitsOf(t, e, run.ID, "docs", "") // the pause is what holds it
	})
	t.Run("the crew's limit", func(t *testing.T) {
		e, _, _ := managedEngine(t)
		run := launchManaged(t, e, repoCrew(newRepo(t), work("a", "ann"), work("b", "ben"), work("c", "cat"), work("d", "dan"), work("e", "eve")))
		waitsOf(t, e, run.ID, "e", "waits until one of the 4 tasks at work ends")
	})
	t.Run("the project's prerequisites", func(t *testing.T) {
		e, _, _ := managedEngine(t)
		gate := filepath.Join(t.TempDir(), "gate")
		run := launchManaged(t, e, repoManifestCrew(newRepo(t), Manifest{Prerequisites: []Check{shStep("tools", gated(gate))}}, work("build", "lead")))
		waitsOf(t, e, run.ID, "build", "waits for the project's prerequisites")
		open(t, gate)
		waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	})
}

// An agent that ends its turn without a result is reminded once; when it ends it
// again, nobody but a person goes on, and the task says so until it works again.
func TestAnAgentThatRestsWithoutAResultIsNamed(t *testing.T) {
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	sid := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning).Attempt.SessionID
	reportDone(e, sid)
	waitLogged(t, e, run.ID, "reminded once", 1, 10*time.Second)
	waitsOf(t, e, run.ID, "build", "") // the reminder is on its way to it
	reportWorking(e, sid)
	reportDone(e, sid)
	waitsOf(t, e, run.ID, "build", "lead ended its turn without a result")
	reportWorking(e, sid)
	waitsOf(t, e, run.ID, "build", "")
}

// A person's Enter puts an agent that rests to work, as far as anybody can tell,
// when the agent never says that it works; one that does rests until it says so.
func TestAnEnterWakesAnAgentThatNeverSaysItWorks(t *testing.T) {
	for _, says := range []bool{false, true} {
		e, fl, _ := managedEngine(t)
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
		l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
		if says {
			l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
		}
		l.SetAttention(session.AttentionDone, "built", session.SourceAPI)
		waitLogged(t, e, run.ID, "reminded once", 1, 10*time.Second)
		l.SetAttention(session.AttentionDone, "built, as I said", session.SourceAPI)
		rests := "lead ended its turn without a result"
		waitsOf(t, e, run.ID, "build", rests)
		sub, err := l.Attach("", session.RoleControl, "", 80, 24, nopSink{})
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Input(sub, []byte("go on\r")); err != nil {
			t.Fatal(err)
		}
		waitTrue(t, "the Enter taken", func() bool { return l.Info().Attention.State == session.AttentionNone })
		entered := l.Info()
		e.OnChange(entered) // as the session tells it, off the writer's way
		want := ""
		if says {
			want = rests
		}
		if got := taskOf(t, e, run.ID, "build").Waits; got != want {
			t.Fatalf("an agent that says it works %v, after a person's Enter: waits %q, want %q", says, got, want)
		}

		// Told only once the turn it began has ended too, it says nothing any more.
		l.SetAttention(session.AttentionDone, "built, once more", session.SourceAPI)
		waitsOf(t, e, run.ID, "build", rests)
		e.OnChange(entered)
		if got := taskOf(t, e, run.ID, "build").Waits; got != rests {
			t.Fatalf("an agent that says it works %v, its turn ended before the Enter was told: waits %q, want %q", says, got, rests)
		}
	}
}

// An agent that asks and ends its turn waits for the answer, which its question
// says: the task adds no words of its own.
func TestAnAgentThatAsksWaitsForTheAnswer(t *testing.T) {
	e, fl, _ := managedEngine(t)
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
	if err := l.TryAsk("Which database?", session.SourceAPI, "", nil); err != nil {
		t.Fatal(err)
	}
	reportDone(e, l.Info().ID)
	waitLogged(t, e, run.ID, "the reminder waits for its next done", 1, 10*time.Second)
	waitsOf(t, e, run.ID, "build", "")
	l.SetAttention(session.AttentionDone, "", session.SourceAdmin) // the question stands through a done
	waitsOf(t, e, run.ID, "build", "")
	l.SetAttention(session.AttentionNone, "", session.SourceAdmin)
	waitsOf(t, e, run.ID, "build", "lead ended its turn without a result")
}
