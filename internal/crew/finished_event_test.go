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
