package crew

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// A run's last attempt that fails because its session ended before a
// result was submitted (managedEnded) settles the run in that commit: the
// task failed, no attempt left, the run's outcome failed. That commit
// records run.finished with the outcome (#1207), once, after the attempt's
// failure, as the commit that takes a submitted result does; and the
// ledger holds it after a restart.
func TestARunFailedBySessionsEndingRecordsRunFinished(t *testing.T) {
	dir, ldir := newRepo(t), t.TempDir()
	e, fl, ld := decisionEngineAt(t, ldir)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	for n := 1; n <= maxAttemptsPerTask; n++ {
		ts := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		if ts.Attempt.N != n {
			t.Fatalf("attempt %d: %+v", n, ts.Attempt)
		}
		_, p := fl.attemptSession(t, ts)
		waitTyped(t, p, 10*time.Second)
		p.End(0)
		if n < maxAttemptsPerTask {
			waitTaskWhere(t, e, run.ID, "build", "at its next attempt", func(ts TaskState) bool { return ts.Attempts == n+1 })
		}
	}
	// The ledger's row says the run failed: the commit that settled it is in.
	waitTrue(t, "the run's row failed in the ledger", func() bool {
		row, ok, err := ld.Run(t.Context(), run.ID)
		return err == nil && ok && row.Outcome == ledger.OutcomeFailed
	})
	finished := func(ld *ledger.Ledger, when string) {
		t.Helper()
		evs := eventsOf(t, ld, run.ID)
		i := slices.IndexFunc(evs, func(ev ledger.EventRow) bool { return ev.Kind == "run.finished" })
		if n := countKind(evs, "run.finished"); n != 1 || i < 0 {
			t.Fatalf("%s: %d run.finished in %q", when, n, kindsOf(evs))
		}
		var p struct{ Outcome string }
		if err := json.Unmarshal([]byte(evs[i].Payload), &p); err != nil || p.Outcome != ledger.OutcomeFailed {
			t.Fatalf("%s: run.finished %s (%v)", when, evs[i].Payload, err)
		}
		last := -1
		for j, ev := range evs {
			if ev.Kind == "attempt.failed" {
				last = j
			}
		}
		if last < 0 || i < last {
			t.Fatalf("%s: run.finished at %d, the last attempt.failed at %d", when, i, last)
		}
	}
	finished(ld, "after the end")
	_, _, ld2 := restart(t, e, ld, ldir, run.ID)
	finished(ld2, "after a restart")
}

// kindsOf is the kinds of evs, in order.
func kindsOf(evs []ledger.EventRow) []string {
	out := make([]string, len(evs))
	for i, ev := range evs {
		out[i] = ev.Kind
	}
	return out
}

// finishedEvent records run.finished once per settling: for a change that
// set an outcome its run's committed row lacks, with the outcome; never for
// one whose run's row has it already, one for which a run.finished is made
// already (its own, or one a refused commit carried: endTold), a run with
// no outcome, or a preview-only context. What it makes is noted made.
func TestFinishedEventIsTheSettlingChangesOnce(t *testing.T) {
	for _, c := range []struct {
		name         string
		outcome, row string
		told         bool
		preview      bool
		want         bool
	}{
		{"settled in the change", ledger.OutcomeFailed, "", false, false, true},
		{"the row has it", ledger.OutcomeFailed, ledger.OutcomeFailed, false, false, false},
		{"made already", ledger.OutcomeFailed, "", true, false, false},
		{"no outcome", "", "", false, false, false},
		{"a preview-only context", ledger.OutcomeFailed, "", false, true, false},
	} {
		r := &run{outcome: c.outcome, ledgerOutcome: c.row, endTold: c.told, previewOnly: c.preview}
		got := finishedEvent(r)
		if c.want != (len(got) == 1) || len(got) > 1 || len(got) == 1 && (got[0].kind != "run.finished" || got[0].payload["outcome"] != c.outcome || !r.endTold) {
			t.Errorf("%s: %+v (made %v)", c.name, got, r.endTold)
		}
	}
}

// A run of one task stopped during its last permitted attempt, then
// continued with no prerequisite and no decision (#1207, C3-3): the
// continuation's task is ready with its attempts spent, and the pump fails
// it and settles the run by itself, outside any change. That is committed
// in a transaction of its own: the ledger holds the task failed, the
// outcome failed and one run.finished, and after a restart the run is
// finished, not interrupted. The commit waits at a seam until the pump's
// caller has returned: the continuation's call ends with the commit held,
// so nothing the pump's caller holds waits for it.
func TestARunSettledByThePumpIsCommittedInThatStep(t *testing.T) {
	dir, ldir := newRepo(t), t.TempDir()
	e, fl, ld := decisionEngineAt(t, ldir)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	for n := 1; n <= maxAttemptsPerTask; n++ {
		ts := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		if ts.Attempt.N != n {
			t.Fatalf("attempt %d: %+v", n, ts.Attempt)
		}
		_, p := fl.attemptSession(t, ts)
		waitTyped(t, p, 10*time.Second)
		if n == maxAttemptsPerTask {
			break
		}
		p.End(0)
		waitTaskWhere(t, e, run.ID, "build", "at its next attempt", func(ts TaskState) bool { return ts.Attempts == n+1 })
	}
	stopRun(t, e, run.ID)

	held, release := make(chan string, 1), make(chan struct{})
	e.mu.Lock()
	e.beforeSpentCommit = func(id string) {
		held <- id
		<-release
	}
	e.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	type continued struct {
		run *Run
		err error
	}
	cont := make(chan continued, 1)
	go func() {
		next, err := e.ContinueRun(t.Context(), run.ID, "")
		cont <- continued{next, err}
	}()
	var next *Run
	select {
	case c := <-cont:
		if c.err != nil {
			t.Fatal(c.err)
		}
		next = c.run
	case <-time.After(30 * time.Second):
		t.Fatal("the continuation did not return")
	}
	select {
	case id := <-held:
		if id != next.ID {
			t.Fatalf("the spent task's commit is %s's, want %s's", id, next.ID)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the pump committed no spent task")
	}
	// The continuation's call has returned with the commit held; while it
	// is held the ledger has none of it.
	if row, ok, err := ld.Run(t.Context(), next.ID); err != nil || !ok || row.Outcome != "" {
		t.Fatalf("before the commit: %+v %v %v", row, ok, err)
	}
	close(release)

	settled := func(ld *ledger.Ledger, when string) {
		t.Helper()
		waitTrue(t, "the continuation failed in the ledger "+when, func() bool {
			row, ok, err := ld.Run(t.Context(), next.ID)
			return err == nil && ok && row.Outcome == ledger.OutcomeFailed && row.State == ledger.RunFinished
		})
		tasks, err := ld.Tasks(t.Context(), next.ID)
		if err != nil || len(tasks) != 1 || tasks[0].State != ledger.TaskFailed {
			t.Fatalf("%s: tasks %+v %v", when, tasks, err)
		}
		evs := eventsOf(t, ld, next.ID)
		if n := countKind(evs, "run.finished"); n != 1 {
			t.Fatalf("%s: %d run.finished in %q", when, n, kindsOf(evs))
		}
	}
	settled(ld, "after the continuation")
	_, _, ld2 := restart(t, e, ld, ldir, next.ID)
	settled(ld2, "after a restart")
}
