package crew

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/version"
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
		waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		waitsOf(t, e, run.ID, "docs", "waits for lead, at work on build")
		if err := e.PauseRun(t.Context(), run.ID, true); err != nil {
			t.Fatal(err)
		}
		if docs := taskOf(t, e, run.ID, "docs"); docs.Waits != "" { // the pause is what holds it
			t.Fatalf("a task in a pause: %+v", docs)
		}
	})
	t.Run("a decision, which its reason names", func(t *testing.T) {
		dir := newRepo(t)
		e, _, ld := decisionEngine(t)
		run := launchGated(t, e, dir, "api-sweep-000000e1", repoCrew(dir, work("build", "lead"), work("docs", "lead")), shipGate("docs"))
		g := gateOf(t, e, ld, run.ID)
		waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		if docs := taskOf(t, e, run.ID, "docs"); docs.Waits != "" || docs.Reason != "waits for decision "+g.ID {
			t.Fatalf("a task held by %s: %+v", g.ID, docs)
		}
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
	e, fl, _ := managedEngine(t)
	var told atomic.Int64 // the times the pages were told to read the run again
	e.OnRunChange = func(string) { told.Add(1) }
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
	l.SetAttention(session.AttentionDone, "built", session.SourceAPI)
	waitLogged(t, e, run.ID, "reminded once", 1, 10*time.Second)
	waitsOf(t, e, run.ID, "build", "") // the reminder is on its way to it
	l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
	before := told.Load()
	l.SetAttention(session.AttentionDone, "built, as I said", session.SourceAPI)
	waitsOf(t, e, run.ID, "build", "lead ended its turn without a result")
	l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
	waitsOf(t, e, run.ID, "build", "")
	if n := told.Load() - before; n != 2 {
		t.Fatalf("the pages were told %d times, want at its rest and at its work", n)
	}
}

// What a run records says since when its agent waited for a person, once it goes on,
// and which Conductor ran it.
func TestAWaitForAPersonIsRecorded(t *testing.T) {
	e, fl, ld := managedEngine(t)
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
	l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
	l.SetAttention(session.AttentionNeedsInput, "Which port?", session.SourceAPI)
	asked := time.Now().UTC()
	l.SetAttention(session.AttentionNeedsInput, "Which port, then?", session.SourceAPI)
	l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
	l.SetAttention(session.AttentionDone, "built", session.SourceAPI)
	waitTrue(t, "its wait recorded", func() bool { return ld.count(run.ID, "agent.waited") > 0 })
	ld.mu.Lock()
	defer ld.mu.Unlock()
	waits := 0
	for _, ev := range ld.events {
		switch p, _ := ev.payload.(map[string]any); ev.kind {
		case "run.created":
			if p["conductor"] != version.String() {
				t.Errorf("which Conductor ran it: %v", p)
			}
		case "agent.waited":
			waits++
			if since, until := p["since"].(time.Time), p["until"].(time.Time); since.After(asked) || !until.After(since) || p["task"] != "build" || p["attempt"] != 1 {
				t.Errorf("the wait: %v", p)
			}
		}
	}
	if waits != 1 {
		t.Errorf("%d waits, want the one", waits)
	}
}

// One that ends its turn to wait for its job, for a decision it asked or for the
// checks of its result is not said to have left it there.
func TestAnAgentThatWaitsForItsOwnIsNotSaidToRest(t *testing.T) {
	ends := func(t *testing.T, e *Engine, l *session.Local, runID string) {
		t.Helper()
		l.SetAttention(session.AttentionDone, "I wait", session.SourceAPI)
		r := runOf(t, e, runID)
		e.mu.Lock()
		rests := r.task("build").active().rests
		e.mu.Unlock()
		if ts := taskOf(t, e, runID, "build"); !rests || ts.Waits != "" {
			t.Fatalf("an agent that waits for its own (its turn over: %v): %+v", rests, ts)
		}
	}
	t.Run("its job", func(t *testing.T) {
		e, fl, _ := managedEngine(t)
		run := launchManaged(t, e, yolo(repoCrew(newRepo(t), work("build", "lead"))))
		a, l, _ := attemptOn(t, e, fl, run.ID, "build")
		gate := filepath.Join(t.TempDir(), "gate")
		t.Cleanup(func() { open(t, gate) })
		leaveJob(t, e, a, shell(gated(gate)))
		ends(t, e, l, run.ID)
	})
	t.Run("a decision", func(t *testing.T) {
		e, fl, _ := decisionEngine(t)
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
		a, l, _ := attemptOn(t, e, fl, run.ID, "build")
		ask(t, e, a.Attempt.SessionID, DecisionRequest{RequestID: "q1", Type: ledger.DecisionClarification, Question: "Which index?"})
		ends(t, e, l, run.ID)
	})
	t.Run("the checks of its result", func(t *testing.T) {
		e, fl, _ := managedEngine(t)
		gate := filepath.Join(t.TempDir(), "gate")
		t.Cleanup(func() { open(t, gate) })
		build := work("build", "lead")
		build.Checks = []Check{shStep("test", gated(gate))}
		run := launchManaged(t, e, repoCrew(newRepo(t), build))
		a, l, _ := attemptOn(t, e, fl, run.ID, "build")
		commitResult(t, e, a, "built.txt", "1\n", "build 1")
		ends(t, e, l, run.ID)
	})
}

// A person's Enter puts an agent that rests to work, as far as anybody can tell,
// when the agent never says that it works; one that does rests until it says so.
// What a session tells comes late at times: then it says what is, not what was.
func TestAnEnterWakesAnAgentThatNeverSaysItWorks(t *testing.T) {
	for _, says := range []bool{false, true} {
		e, fl, _ := managedEngine(t)
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
		l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
		rests := "lead ended its turn without a result"
		holds := func(after, want string) {
			t.Helper()
			if got := taskOf(t, e, run.ID, "build").Waits; got != want {
				t.Fatalf("an agent that says it works %v, %s: waits %q, want %q", says, after, got, want)
			}
		}
		if says {
			l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
		}
		l.SetAttention(session.AttentionDone, "built", session.SourceAPI)
		waitLogged(t, e, run.ID, "reminded once", 1, 10*time.Second)
		l.SetAttention(session.AttentionDone, "built, as I said", session.SourceAPI)
		waitsOf(t, e, run.ID, "build", rests)

		if err := l.Input(control(t, l), []byte("go on\r")); err != nil {
			t.Fatal(err)
		}
		waitTrue(t, "the Enter taken", func() bool { return l.Info().Attention.State == session.AttentionNone })
		entered, want := l.Info(), ""
		if says {
			want = rests
		}
		e.OnChange(entered) // as the session tells it, off the writer's way
		holds("after a person's Enter", want)
		reportDone(e, entered.ID)
		holds("its done told after the Enter", want)

		l.SetAttention(session.AttentionDone, "built, once more", session.SourceAPI)
		holds("its next turn ended", rests)
		e.OnChange(entered)
		holds("the Enter told after the next done", rests)
		if says {
			reportWorking(e, entered.ID)
			holds("its work told after the done that ended it", rests)
		}
	}
}

// The answer to its question puts such an agent to work too, whether the done
// that came with the question is told before the answer or after it.
func TestAnAnsweredAgentIsAtWork(t *testing.T) {
	for _, late := range []bool{false, true} {
		e, fl, _ := managedEngine(t)
		release := fl.holdEntry("asked", late)
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
		l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
		l.SetAttention(session.AttentionDone, "built", session.SourceAPI)
		waitLogged(t, e, run.ID, "reminded once", 1, 10*time.Second)
		if err := l.TryAsk("Which database?", session.SourceAPI, "", nil); err != nil {
			t.Fatal(err)
		}
		release.start(func() { l.SetAttention(session.AttentionDone, "asked", session.SourceAPI) })
		if err := l.AnswerInput(t.Context(), control(t, l), l.Info().Attention.ID, []byte("the small one\r")); err != nil {
			t.Fatal(err)
		}
		release.tell()
		waitTrue(t, fmt.Sprintf("an agent at work on its answer (late: %v)", late), func() bool { return taskOf(t, e, run.ID, "build").Waits == "" })
	}
}

// Its work told only once its turn has ended, with its question, ends no rest:
// it rests on when somebody takes the question away.
func TestWorkToldLateEndsNoRest(t *testing.T) {
	e, fl, _ := managedEngine(t)
	release := fl.holdEntry("on it", true)
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
	l.SetAttention(session.AttentionDone, "built", session.SourceAPI)
	waitLogged(t, e, run.ID, "reminded once", 1, 10*time.Second)
	if err := l.TryAsk("Which database?", session.SourceAPI, "", nil); err != nil {
		t.Fatal(err)
	}
	release.start(func() { l.SetAttention(session.AttentionWorking, "on it", session.SourceAPI) })
	l.SetAttention(session.AttentionDone, "asked", session.SourceAPI)
	release.tell()
	l.SetAttention(session.AttentionNone, "", session.SourceAdmin)
	waitsOf(t, e, run.ID, "build", "lead ended its turn without a result")
}

// heldEntry is an entry of a session's that reaches the engine late.
type heldEntry struct {
	held       bool
	came, goOn chan struct{}
	told       chan struct{}
}

// holdEntry keeps the entry of these words from the engine until tell, when
// held; set before a session starts.
func (f *fakeLauncher) holdEntry(words string, held bool) *heldEntry {
	h := &heldEntry{held: held, came: make(chan struct{}), goOn: make(chan struct{}), told: make(chan struct{})}
	f.beforeActivity = func(_ string, entry session.ActivityEntry) {
		if held && entry.Message == words {
			close(h.came)
			<-h.goOn
		}
	}
	return h
}

// start makes the change whose entry is held, and returns once the session has
// taken it: with the entry at the engine's door, or through it.
func (h *heldEntry) start(change func()) {
	go func() {
		defer close(h.told)
		change()
	}()
	if h.held {
		<-h.came
	} else {
		<-h.told
	}
}

// tell lets the entry go on, and returns once the engine has it.
func (h *heldEntry) tell() {
	close(h.goOn)
	<-h.told
}

// An agent that asks and ends its turn waits for the answer, which a page says
// first. That it rests is said under its question: nothing tells a page to read
// the run again when the question goes unanswered.
func TestAnAgentThatAsksRestsUnderItsQuestion(t *testing.T) {
	e, fl, _ := managedEngine(t)
	var told atomic.Int64
	e.OnRunChange = func(string) { told.Add(1) }
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	l, _ := fl.attemptSession(t, waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning))
	l.SetAttention(session.AttentionDone, "built", session.SourceAPI)
	waitLogged(t, e, run.ID, "reminded once", 1, 10*time.Second)
	waitsOf(t, e, run.ID, "build", "")
	if err := l.TryAsk("Which database?", session.SourceAPI, "", nil); err != nil {
		t.Fatal(err)
	}
	before := told.Load()
	l.SetAttention(session.AttentionDone, "asked", session.SourceAPI) // the question stands through a done
	waitsOf(t, e, run.ID, "build", "lead ended its turn without a result")
	if asks := l.Info().Attention.State; asks != session.AttentionNeedsInput || told.Load() != before+1 {
		t.Fatalf("its question is %q, and the pages were told %d times of its rest", asks, told.Load()-before)
	}
	l.SetAttention(session.AttentionNone, "", session.SourceAdmin)
	waitsOf(t, e, run.ID, "build", "lead ended its turn without a result")
}
