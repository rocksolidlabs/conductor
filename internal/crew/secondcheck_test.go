package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// A check sends the work back once by itself. When the check of that fix
// asks for changes too, a person is asked; and the second check tries only
// what failed and what the fix changed.

// sendBack has the n-th attempt at build commit, and the n-th check of it ask
// for changes.
func sendBack(t *testing.T, e *Engine, runID string, n int) {
	t.Helper()
	commitResult(t, e, attemptRunning(t, e, runID, "build", n), "built.txt", fmt.Sprintf("%d\n", n), fmt.Sprintf("build %d", n))
	rv := attemptRunning(t, e, runID, "check", n)
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictNeedsChanges, Summary: "not yet",
		Findings: []Finding{{Severity: "major", Path: "built.txt", Line: 1, Message: fmt.Sprintf("say why %d", n)}}})
}

// waitAsks waits for the check to ask a person after its n-th attempt, and holds
// what a person is told: why, the work still there, and the two ways on.
func waitAsks(t *testing.T, e *Engine, runID string, n int) TaskState {
	t.Helper()
	ts := waitTask(t, e, runID, "check", ledger.TaskFailed, n)
	if ts.Result == nil || ts.Result.Verdict != VerdictNeedsChanges || len(ts.Result.Findings) != 1 || ts.Reason != "1 finding after the fix" {
		t.Fatalf("the check that asks: %+v, its result %+v", ts, ts.Result)
	}
	set, err := e.TaskCommands(runID, "check")
	if err != nil || !slices.Equal(set.Commands, []string{TaskRetry, TaskAccept}) || set.Recheck != nil {
		t.Fatalf("what the check that asks takes: %+v %v", set, err)
	}
	if b := taskOf(t, e, runID, "build"); b.State != ledger.TaskSucceeded || b.Result == nil || b.Attempts != n {
		t.Fatalf("the work under the question: %+v", b)
	}
	if r, _ := e.Get(runID); r.Outcome != "" || r.State != RunRunning || !logged(r, "task check asks a person: 1 finding after the fix") {
		t.Fatalf("the run while it asks: %s %q, its log %v", r.State, r.Outcome, r.Log)
	}
	return ts
}

func TestTheCheckAfterTheFixAsksAPerson(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), review("check", "critic", "build"), work("docs", "writer", "check")))
	sendBack(t, e, run.ID, 1) // fixed by itself
	sendBack(t, e, run.ID, 2)
	waitAsks(t, e, run.ID, 2)
	if row := l.attemptRow(t, run.ID, "check", 2); row.State != ledger.AttemptSucceeded || l.count(run.ID, "task.asks") != 1 {
		t.Fatalf("the second check's attempt: %+v, and the run's events %v", row, l.kinds(run.ID))
	}
	// What needs the check waits for the answer: nothing has failed yet.
	if d := taskOf(t, e, run.ID, "docs"); d.BlockedForGood || d.Reason != "needs check" {
		t.Fatalf("what waits for the check: %+v", d)
	}

	// Once more: one more fix, of what this check found, and its check, which asks again. However often.
	for n := 3; n <= 5; n++ {
		at := taskOf(t, e, run.ID, "build").Result.Commit
		if err := e.RetryTask(t.Context(), run.ID, "check"); err != nil {
			t.Fatal(err)
		}
		fix := attemptRunning(t, e, run.ID, "build", n)
		if md, f := taskFileOf(t, fix); fix.Attempt.Start != at || f.Repair == nil || f.Repair.Attempt != n-1 || !strings.Contains(md, fmt.Sprintf("say why %d", n-1)) {
			t.Fatalf("the fix once more starts at %s (the work is at %s) with %+v", fix.Attempt.Start, at, f.Repair)
		}
		if c := taskOf(t, e, run.ID, "check"); c.State != ledger.TaskBlocked || c.Result != nil || c.Reason != "needs build" {
			t.Fatalf("the check while the fix is made: %+v", c)
		}
		sendBack(t, e, run.ID, n)
		waitAsks(t, e, run.ID, n)
	}

	// Take it as it is: the work as it stands, and what needed the check goes on from it.
	at := taskOf(t, e, run.ID, "build").Result.Commit
	if _, err := e.Accept(t.Context(), run.ID, "Nate", Command{ID: "take-1"}, "check"); err != nil {
		t.Fatal(err)
	}
	if c := taskOf(t, e, run.ID, "check"); c.State != ledger.TaskSucceeded || c.Result == nil || c.Result.Verdict != VerdictNeedsChanges || c.Reason != "taken as it is by Nate" {
		t.Fatalf("the check taken as it is: %+v", c)
	}
	docs := attemptRunning(t, e, run.ID, "docs", 1)
	if docs.Attempt.Start != at {
		t.Fatalf("what needed the check starts at %s, the work is at %s", docs.Attempt.Start, at)
	}
	commitResult(t, e, docs, "docs.txt", "documented\n", "documented")
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
}

// Other work that ends while a check asks ends no run: the question is open.
func TestARunThatAsksStaysOpen(t *testing.T) {
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead"), review("check", "critic", "build"), work("docs", "writer")))
	sendBack(t, e, run.ID, 1)
	sendBack(t, e, run.ID, 2)
	waitAsks(t, e, run.ID, 2)
	commitResult(t, e, attemptRunning(t, e, run.ID, "docs", 1), "docs.txt", "documented\n", "documented")
	waitTask(t, e, run.ID, "docs", ledger.TaskSucceeded, 1)
	waitAsks(t, e, run.ID, 2)
	if _, err := e.Accept(t.Context(), run.ID, "Nate", Command{ID: "take-1"}, "check"); err != nil {
		t.Fatal(err)
	}
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
}

// The checks of a comparison ask nobody: its work is mended while it has
// attempts left, and the person compares what there is.
func TestAComparisonsCheckAsksNobody(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := compareEngine(t)
	run := launchManaged(t, e, compareCrew(t, dir, 2, true))
	for n := 1; n <= 2; n++ {
		submitEdits(t, e, attemptRunning(t, e, run.ID, "approach-a", n), "a", put("a.txt", fmt.Sprintf("%d\n", n)))
		submit(t, e, attemptRunning(t, e, run.ID, "review-a", n).Attempt.SessionID, Result{Verdict: VerdictNeedsChanges, Findings: []Finding{{Severity: "major", Message: "why"}}})
	}
	attemptRunning(t, e, run.ID, "approach-a", 3)
	if c := taskOf(t, e, run.ID, "review-a"); c.Asks() || c.State != ledger.TaskBlocked {
		t.Fatalf("the check in a comparison: %+v", c)
	}
}

// The question and the count outlast a stop: a run continued asks as it did,
// and a fix made before the stop is the one fix.
func TestTheQuestionOutlastsAContinuation(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), review("check", "critic", "build")))
	sendBack(t, e, run.ID, 1)
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 2), "built.txt", "2\n", "build 2")
	attemptRunning(t, e, run.ID, "check", 2)
	stopRun(t, e, run.ID) // while the fix is checked

	next := continueRun(t, e, run.ID)
	rv := attemptRunning(t, e, next.ID, "check", 3)
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictNeedsChanges, Findings: []Finding{{Severity: "major", Message: "still"}}})
	waitTask(t, e, next.ID, "check", ledger.TaskFailed, 3)
	stopRun(t, e, next.ID) // while it asks
	if set, err := e.TaskCommands(next.ID, "check"); err != nil || len(set.Commands) != 0 {
		t.Fatalf("a stopped run asks nothing: %+v %v", set, err)
	}

	last := continueRun(t, e, next.ID)
	c := waitTask(t, e, last.ID, "check", ledger.TaskFailed, 3)
	set, err := e.TaskCommands(last.ID, "check")
	if err != nil || c.Result == nil || c.Result.Findings[0].Message != "still" || !slices.Equal(set.Commands, []string{TaskRetry, TaskAccept}) {
		t.Fatalf("the question after a continuation: %+v, %+v %v", c, set, err)
	}
	if err := e.RetryTask(t.Context(), last.ID, "check"); err != nil {
		t.Fatal(err)
	}
	if _, f := taskFileOf(t, attemptRunning(t, e, last.ID, "build", 3)); f.Repair == nil || f.Repair.Findings[0].Message != "still" {
		t.Fatalf("the fix once more in a continuation: %+v", f.Repair)
	}
}

// An answer that is put back because the ledger refused it (Command.Stands)
// leaves the question as it was, with the work it is about.
func TestARefusedOnceMoreAsksOn(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), review("check", "critic", "build")))
	sendBack(t, e, run.ID, 1)
	sendBack(t, e, run.ID, 2)
	waitAsks(t, e, run.ID, 2)
	// All that a command changes of a task (cmdMark), shown to a person or not.
	tasks := func() (out []taskMark) {
		r := runOf(t, e, run.ID)
		e.mu.Lock()
		defer e.mu.Unlock()
		return r.markOf().tasks
	}
	before := tasks()
	refuse := func(on string) {
		l.mu.Lock()
		l.failOn = on
		l.mu.Unlock()
	}
	refuse("task.retried")
	if _, err := e.Retry(t.Context(), run.ID, "link:x", Command{ID: "more-1", Stands: func() error { return nil }}, "check"); err == nil {
		t.Fatal("an answer the ledger refused was taken")
	}
	refuse("")
	waitAsks(t, e, run.ID, 2)
	if after := tasks(); !reflect.DeepEqual(after, before) {
		t.Fatalf("the tasks after the refused answer: %+v, before %+v", after, before)
	}
	// The ledger's refusal pauses the run, as any does, and a person lets it go on.
	if err := e.PauseRun(t.Context(), run.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Retry(t.Context(), run.ID, "Nate", Command{ID: "more-2"}, "check"); err != nil {
		t.Fatal(err)
	}
	if fix := attemptRunning(t, e, run.ID, "build", 3); fix.Attempt.N != 3 {
		t.Fatalf("the fix once more: %+v", fix.Attempt)
	}
}

// Two checks may ask at once. One more fix, for either of them, takes the other's
// question back with the work it was about, and both look at the fix.
func TestOneMoreFixTakesTheOtherQuestionBack(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), review("check", "critic", "build"), review("second", "other", "build")))
	no := Result{Verdict: VerdictNeedsChanges, Findings: []Finding{{Severity: "major", Message: "a break"}}}
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "build 1")
	submit(t, e, attemptRunning(t, e, run.ID, "check", 1).Attempt.SessionID, no)
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 2), "built.txt", "2\n", "build 2")
	for id, member := range map[string]string{"check": "critic", "second": "other"} {
		var rv TaskState
		waitTrue(t, member+" looks at the fix", func() bool {
			rv = taskOf(t, e, run.ID, id)
			return rv.Attempt != nil && rv.Attempt.State == ledger.AttemptRunning && rv.Attempt.Start == taskOf(t, e, run.ID, "build").Result.Commit
		})
		submit(t, e, rv.Attempt.SessionID, no)
	}
	for _, id := range []string{"check", "second"} {
		waitTrue(t, id+" asks", func() bool { return taskOf(t, e, run.ID, id).Asks() })
	}
	if err := e.RetryTask(t.Context(), run.ID, "second"); err != nil {
		t.Fatal(err)
	}
	fix := attemptRunning(t, e, run.ID, "build", 3)
	for _, id := range []string{"check", "second"} {
		if c := taskOf(t, e, run.ID, id); c.State != ledger.TaskBlocked || c.Result != nil || c.Asks() {
			t.Fatalf("%s while the fix is made: %+v", id, c)
		}
	}
	commitResult(t, e, fix, "built.txt", "3\n", "build 3")
	for _, id := range []string{"check", "second"} {
		waitTrue(t, id+" looks at the fix", func() bool {
			c := taskOf(t, e, run.ID, id)
			return c.Attempt != nil && c.Attempt.State == ledger.AttemptRunning && c.Attempt.Start == taskOf(t, e, run.ID, "build").Result.Commit
		})
	}
}

// A person's own request for changes is no fix of a check's: the count starts
// again after it.
func TestAPersonsRequestStartsTheCountAgain(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), review("check", "critic", "build")))
	first := attemptRunning(t, e, run.ID, "build", 1)
	commitResult(t, e, first, "built.txt", "1\n", "build 1")
	attemptRunning(t, e, run.ID, "check", 1)
	b := taskOf(t, e, run.ID, "build")
	rq := RepairRequest{Task: "build", Attempt: 1, Commit: b.Result.Commit, Request: ChangeRequest{Review: "4f1c2d3e5a6b7c8d", By: "Nate", Changes: []RequestedChange{{ID: "c1", Kind: "general", Intent: "change", Severity: "major", Message: "say why"}}}}
	if _, err := e.RequestChanges(t.Context(), run.ID, "Nate", Command{ID: "ask-1"}, rq); err != nil {
		t.Fatal(err)
	}
	fix := attemptRunning(t, e, run.ID, "build", 2)
	writeFile(t, filepath.Join(fix.Attempt.Worktree, "built.txt"), "2\n")
	commitAll(t, fix.Attempt.Worktree, "build 2")
	submit(t, e, fix.Attempt.SessionID, Result{Summary: "build 2", Addressed: []Addressed{{ID: "c1", Note: "said"}}})
	rv := attemptRunning(t, e, run.ID, "check", 2)
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictNeedsChanges, Findings: []Finding{{Severity: "major", Message: "a break"}}})
	sendBack(t, e, run.ID, 3) // the one fix, by itself
	waitAsks(t, e, run.ID, 3)

	// Asked for while the check asks, a person's own changes answer it: its question goes with the work it was about.
	rq.Attempt, rq.Commit, rq.Request.Review = 3, taskOf(t, e, run.ID, "build").Result.Commit, "5a2c2d3e5a6b7c8d"
	if _, err := e.RequestChanges(t.Context(), run.ID, "Nate", Command{ID: "ask-2"}, rq); err != nil {
		t.Fatal(err)
	}
	attemptRunning(t, e, run.ID, "build", 4)
	if c := taskOf(t, e, run.ID, "check"); c.Asks() || c.State != ledger.TaskBlocked || c.Result != nil {
		t.Fatalf("the check while a person's changes are made: %+v", c)
	}
	// The count starts again after them too: one fix by itself, though the builder's attempts are spent.
	sendBack(t, e, run.ID, 4)
	sendBack(t, e, run.ID, 5)
	waitAsks(t, e, run.ID, 5)
}

// threeLines launches build and its check for a ticket with three done lines.
func threeLines(t *testing.T, tasks ...Task) (*Engine, string) {
	t.Helper()
	return threeLinesOf(t, repoCrew(newRepo(t), tasks...))
}

// threeLinesOf launches the crew for it.
func threeLinesOf(t *testing.T, c Crew) (*Engine, string) {
	t.Helper()
	base := head(t, c.Cwd)
	e, _ := sqlEngine(t)
	runID := "api-sweep-0000d0d1"
	var p Package
	if err := json.Unmarshal(testPackage(t, runID, base), &p); err != nil {
		t.Fatal(err)
	}
	p.Attachments = nil
	p.Ticket.Acceptance = "1. It logs in.\n2. It stays.\n3. It logs out."
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	launchPlanned(t, e, c, Planned{RunID: runID, Base: base, Digest: packageDigest(raw), Package: raw})
	return e, runID
}

// allMet answers that each of the three lines is met.
func allMet(how string) []LineAnswer {
	return []LineAnswer{{N: 1, Met: true, How: how}, {N: 2, Met: true, How: how}, {N: 3, Met: true, How: how}}
}

func taskMarkdownOf(t *testing.T, ts TaskState) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ts.Attempt.Worktree, taskDir, "task.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTheSecondCheckTriesOnlyWhatFailedAndWhatChanged(t *testing.T) {
	e, runID := threeLines(t, work("build", "lead"), review("check", "critic", "build"))
	commitResult(t, e, attemptRunning(t, e, runID, "build", 1), "built.txt", "1\n", "build 1")
	rv := attemptRunning(t, e, runID, "check", 1)
	checked := rv.Attempt.Start
	if md := taskMarkdownOf(t, rv); strings.Contains(md, "The check before") {
		t.Fatalf("the first check has one before it:\n%s", md)
	}
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictNeedsChanges,
		DoneLines: []LineAnswer{{N: 1, Met: true, How: "logged in"}, {N: 2, How: "logged out after a minute"}, {N: 3, Met: true, How: "logged out"}},
		Findings:  []Finding{{Severity: "major", Path: "built.txt", Line: 1, Message: "the button is gone", Blocks: BlocksBreak}, {Severity: "nit", Message: "a name"}}})
	commitResult(t, e, attemptRunning(t, e, runID, "build", 2), "built.txt", "2\n", "build 2")
	rv = attemptRunning(t, e, runID, "check", 2)
	md := taskMarkdownOf(t, rv)
	for _, want := range []string{"## The check before", "git diff " + checked + " HEAD", "- line 2: It stays. (how it was tried: logged out after a minute)", "- major built.txt:1: the button is gone", "keep their answer (1, 3)", "Answer for each but those met at the check before"} {
		if !strings.Contains(md, want) {
			t.Errorf("the second check's task.md has no %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "a name") {
		t.Errorf("the second check is sent after a remark:\n%s", md)
	}
	ctx := context.Background()
	if _, err := e.SubmitResult(ctx, rv.Attempt.SessionID, Result{Verdict: VerdictApproved}); !errors.Is(err, ErrBadResult) || !strings.Contains(err.Error(), "line 2 has no answer") {
		t.Fatalf("the line that failed needs its answer: %v", err)
	}
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictApproved, DoneLines: []LineAnswer{{N: 2, Met: true, How: "stayed an hour"}}})
	done := waitTask(t, e, runID, "check", ledger.TaskSucceeded, 2)
	then := "at the check before, on " + short(checked) + ": "
	want := []LineAnswer{{N: 1, Met: true, How: then + "logged in", Text: "It logs in."}, {N: 2, Met: true, How: "stayed an hour", Text: "It stays."}, {N: 3, Met: true, How: then + "logged out", Text: "It logs out."}}
	if !slices.Equal(done.Result.DoneLines, want) {
		t.Fatalf("the second check's answers: %+v, want %+v", done.Result.DoneLines, want)
	}
}

// What the check before found outlasts two stops, one while the fix is made and
// one while it is checked.
func TestTheCheckBeforeOutlastsTwoContinuations(t *testing.T) {
	e, runID := threeLines(t, work("build", "lead"), review("check", "critic", "build"))
	commitResult(t, e, attemptRunning(t, e, runID, "build", 1), "built.txt", "1\n", "build 1")
	rv := attemptRunning(t, e, runID, "check", 1)
	checked := rv.Attempt.Start
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictNeedsChanges,
		DoneLines: []LineAnswer{{N: 1, Met: true, How: "logged in"}, {N: 2, How: "logged out after a minute"}, {N: 3, Met: true, How: "logged out"}}})
	attemptRunning(t, e, runID, "build", 2)
	stopRun(t, e, runID)
	next := continueRun(t, e, runID)
	commitResult(t, e, attemptRunning(t, e, next.ID, "build", 3), "built.txt", "2\n", "build 2")
	attemptRunning(t, e, next.ID, "check", 2)
	stopRun(t, e, next.ID)

	last := continueRun(t, e, next.ID)
	rv = attemptRunning(t, e, last.ID, "check", 3)
	md := taskMarkdownOf(t, rv)
	for _, want := range []string{"git diff " + checked + " HEAD", "- line 2: It stays. (how it was tried: logged out after a minute)", "keep their answer (1, 3)"} {
		if !strings.Contains(md, want) {
			t.Errorf("the check after two stops has no %q:\n%s", want, md)
		}
	}
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictApproved, DoneLines: []LineAnswer{{N: 2, Met: true, How: "stayed an hour"}}})
	if got := waitTask(t, e, last.ID, "check", ledger.TaskSucceeded, 3).Result.DoneLines; len(got) != 3 || got[0].How != "at the check before, on "+short(checked)+": logged in" {
		t.Fatalf("the answers after two stops: %+v", got)
	}
}

// Two checks of one piece of work: the one that had approved tries only what
// the fix for the other changed, and an answer carried twice names where it
// was tried, once.
func TestAnApprovedCheckTriesOnlyWhatTheFixChanged(t *testing.T) {
	e, runID := threeLines(t, work("build", "lead"), review("check", "critic", "build"), review("second", "other", "build"))
	commitResult(t, e, attemptRunning(t, e, runID, "build", 1), "built.txt", "1\n", "build 1")
	rv := attemptRunning(t, e, runID, "check", 1)
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictApproved, DoneLines: allMet("tried it")})
	waitTask(t, e, runID, "check", ledger.TaskSucceeded, 1)
	then := "at the check before, on " + short(rv.Attempt.Start) + ": tried it"
	for n := 1; n <= 2; n++ {
		sc := attemptRunning(t, e, runID, "second", n)
		submit(t, e, sc.Attempt.SessionID, Result{Verdict: VerdictNeedsChanges, DoneLines: allMet("fine"), Findings: []Finding{{Severity: "major", Message: "a hole", Blocks: BlocksSecurity}}})
		if n == 2 {
			break // it asks
		}
		commitResult(t, e, attemptRunning(t, e, runID, "build", 2), "built.txt", "2\n", "build 2")
		rv = attemptRunning(t, e, runID, "check", 2)
		if md := taskMarkdownOf(t, rv); !strings.Contains(md, "approved it") || !strings.Contains(md, "keep their answer (1, 2, 3)") {
			t.Errorf("the check that had approved:\n%s", md)
		}
		submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictApproved})
		if got := waitTask(t, e, runID, "check", ledger.TaskSucceeded, 2).Result.DoneLines; len(got) != 3 || got[0].How != then {
			t.Fatalf("the answers carried: %+v", got)
		}
	}
	waitTask(t, e, runID, "second", ledger.TaskFailed, 2)
	// Once more: the fix of what the second check found, and the first check's answers are still where it tried them.
	if err := e.RetryTask(t.Context(), runID, "second"); err != nil {
		t.Fatal(err)
	}
	commitResult(t, e, attemptRunning(t, e, runID, "build", 3), "built.txt", "3\n", "build 3")
	rv = attemptRunning(t, e, runID, "check", 3)
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictApproved})
	if got := waitTask(t, e, runID, "check", ledger.TaskSucceeded, 3).Result.DoneLines; len(got) != 3 || got[0].How != then {
		t.Fatalf("the answers carried twice: %+v", got)
	}
}

// A finished ticket that goes on with another .env: its check answers for each line
// anew, also where a run between had stopped under its own.
func TestACheckWithOtherFilesGoesByNothingOfTheOneBefore(t *testing.T) {
	dir := secretRepo(t)
	e, runID := threeLinesOf(t, withFiles(repoCrew(dir, work("build", "lead"), review("check", "critic", "build")), ".env"))
	commitResult(t, e, attemptRunning(t, e, runID, "build", 1), "built.txt", "1\n", "build 1")
	submit(t, e, attemptRunning(t, e, runID, "check", 1).Attempt.SessionID, Result{Verdict: VerdictApproved, DoneLines: allMet("with the first")})
	waitOutcome(t, e, runID, ledger.OutcomeSucceeded)

	writeFile(t, filepath.Join(dir, ".env"), "KEY=two\n")
	between := continueRun(t, e, runID)
	attemptRunning(t, e, between.ID, "check", 2)
	stopRun(t, e, between.ID)
	next := continueRun(t, e, between.ID)
	rv := attemptRunning(t, e, next.ID, "check", 3)
	if md := taskMarkdownOf(t, rv); strings.Contains(md, "The check before") {
		t.Errorf("the check with another .env goes by the one before:\n%s", md)
	}
	if _, err := e.SubmitResult(t.Context(), rv.Attempt.SessionID, Result{Verdict: VerdictApproved}); !errors.Is(err, ErrBadResult) || !strings.Contains(err.Error(), "lines 1, 2, 3 have no answer") {
		t.Fatalf("a check with another .env that answers no line: %v", err)
	}
	submit(t, e, rv.Attempt.SessionID, Result{Verdict: VerdictApproved, DoneLines: allMet("with the second")})
	if got := waitTask(t, e, next.ID, "check", ledger.TaskSucceeded, 3).Result.DoneLines; len(got) != 3 || got[0].How != "with the second" {
		t.Fatalf("its answers: %+v", got)
	}
}

// What the check before found goes whole into the file task.md names, before the
// done lines do; what the second check tries is still said.
func TestWhatTheCheckBeforeFoundIsCutToFit(t *testing.T) {
	c := checked{n: 1, commit: strings.Repeat("a", 40), res: Result{Verdict: VerdictNeedsChanges,
		DoneLines: []LineAnswer{{N: 1, Met: true, How: "ran it", Text: "It runs."}, {N: 2, How: "it stopped", Text: "It stays."}}}}
	for range maxFindings {
		c.res.Findings = append(c.res.Findings, Finding{Severity: "major", Message: strings.Repeat("<", 2000), Blocks: BlocksBreak})
	}
	f := TaskFile{Task: "check", Attempt: 2, MaxAttempts: 3, Member: "critic", Kind: TaskReview, Goal: strings.Repeat("<", maxGoal), Instructions: strings.Repeat("<", maxInstructions), Start: strings.Repeat("b", 40),
		DoneLines: []DoneLine{{N: 1, Text: "It runs."}, {N: 2, Text: "It stays."}}, Before: c.taskFile()}
	md, js, more, err := fitTaskFile(f)
	if err != nil {
		t.Fatal(err)
	}
	var m TaskMore
	var kept TaskFile
	if err := json.Unmarshal(more, &m); err != nil || m.Before == nil || len(m.Before.Findings) != maxFindings || len(m.Before.NotMet) != 1 {
		t.Fatalf("task-more.json: %v, %+v", err, m.Before)
	}
	if err := json.Unmarshal(js, &kept); err != nil || len(kept.DoneLines) != 2 || kept.Before == nil || len(kept.Before.Findings) != 0 || !slices.Equal(kept.Before.Met, []int{1}) {
		t.Fatalf("task.json: %v, %+v", err, kept.Before)
	}
	for _, want := range []string{"what failed then is `before` in", "git diff " + c.commit + " HEAD", "keep their answer (1)", "what the check before found", "It stays."} {
		if !strings.Contains(string(md), want) {
			t.Errorf("task.md has no %q", want)
		}
	}
}
