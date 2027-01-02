package crew

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// A result's full tests run beside the check of it: what they find is in the one
// list the work goes back with, and only what this change broke.

// besideCrew is the crew a ticket's Start makes: one who builds, and one whose
// check starts beside the full tests.
func besideCrew(dir string, checks ...Check) Crew {
	build, check := work("build", "lead"), review("check", "critic", "build")
	build.Checks, check.BesideTests = checks, true
	return repoCrew(dir, build, check)
}

// whenOpen is a test that passes once the file gate is there.
func whenOpen(id, gate string) Check {
	return Check{ID: id, Argv: []string{"sh", "-c", `while [ ! -e "$1" ]; do sleep 0.02; done`, "sh", gate}}
}

// built is what says that the work builds.
var built = Check{ID: "compiles", Argv: []string{"test", "-f", "built.txt"}, Builds: true}

// suiteRepo is a repository whose tests (sh tests.sh) fail for each file in fails,
// with those given there from the start, and pass for each in works. They print what
// no tool does, and nobody could have been told of.
func suiteRepo(t *testing.T, fails ...string) (dir string, suite Check) {
	t.Helper()
	dir = newRepo(t)
	writeFile(t, filepath.Join(dir, "tests.sh"), `n=0; bad=0
for f in works/*; do [ -e "$f" ] && echo "${f#works/} ist gut" && n=$((n+1)); done
for f in fails/*; do [ -e "$f" ] && echo "${f#fails/} ist kaputt" && n=$((n+1)) && bad=1; done
echo "$n in $(date +%s%N)ns, hier: $PWD"; exit $bad
`)
	for _, f := range append([]string{"works/.keep", "fails/.keep"}, fails...) {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, f), "x\n")
	}
	commitAll(t, dir, "tests")
	return dir, Check{ID: "unit", Argv: []string{"sh", "tests.sh"}}
}

// approve has the n-th check approve the work, with the findings as remarks. Where there
// is something to compare by then, the answer says that.
func approve(t *testing.T, e *Engine, runID string, n int, remarks ...Finding) {
	t.Helper()
	_, err := e.SubmitResult(t.Context(), attemptRunning(t, e, runID, "check", n).Attempt.SessionID, Result{Verdict: VerdictApproved, Summary: "it works", Findings: remarks})
	if err != nil && !strings.Contains(err.Error(), "not taken yet") {
		t.Fatal(err)
	}
}

// receipts are an attempt's, each as last put.
func receipts(l *fakeLedger, runID, taskID string, n int) []ledger.CheckRow {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastChecks(runID, taskID, n)
}

// comparing waits until the run's n-th check has been given what fails without the
// change too.
func comparing(t *testing.T, e *Engine, l *fakeLedger, runID string, n int) TaskState {
	t.Helper()
	return waitTaskWhere(t, e, runID, "check", "asked to compare", func(ts TaskState) bool {
		return l.count(runID, "result.returned") == n && ts.State == ledger.TaskRunning
	})
}

// testsOf are the tests of the work's result.
func testsOf(t *testing.T, e *Engine, runID string) []Test {
	t.Helper()
	b := taskOf(t, e, runID, "build")
	if b.Result == nil {
		t.Fatalf("the work has no result: %+v", b)
	}
	return b.Result.Tests
}

func TestTheFullTestsRunBesideTheCheck(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, besideCrew(newRepo(t), whenOpen("full", gate), built))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
	// It builds, so its check starts while the tests run.
	approve(t, e, run.ID, 1)
	c := waitTaskWhere(t, e, run.ID, "check", "waiting for the tests", func(ts TaskState) bool { return ts.Waits != "" })
	if c.State != ledger.TaskVerifying || c.Waits != "waits for the tests: full" {
		t.Fatalf("the check that has answered: %+v", c)
	}
	if b := taskOf(t, e, run.ID, "build"); b.State != ledger.TaskSucceeded || !slices.Equal(b.Result.Tests, []Test{{Phase: "check", ID: "full", State: TestRuns}}) {
		t.Fatalf("the work while its tests run: %+v, its result %+v", b, b.Result)
	}
	if r, _ := e.Get(run.ID); r.Outcome != "" {
		t.Fatalf("the run ended before its tests did: %q", r.Outcome)
	}
	writeFile(t, gate, "")
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	passed := []Test{{Phase: "check", ID: "full", State: TestPassed, K: 1}}
	if c := taskOf(t, e, run.ID, "check"); c.Result.Verdict != VerdictApproved || len(c.Result.Findings) != 0 || !slices.Equal(testsOf(t, e, run.ID), passed) {
		t.Fatalf("the check's result: %+v, the tests %+v", c.Result, testsOf(t, e, run.ID))
	}
	if kept := decodeResult(l.attemptRow(t, run.ID, "build", 1).Result).Tests; !slices.Equal(kept, passed) {
		t.Fatalf("the tests as the ledger has them: %+v", kept)
	}
}

func TestWorkThatDoesNotBuildGoesBackBeforeItsCheck(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, besideCrew(newRepo(t), Check{ID: "full", Argv: []string{"touch", ran}}, built))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "other.txt", "1\n", "not built")
	md, _ := taskFileOf(t, attemptRunning(t, e, run.ID, "build", 2))
	if !strings.Contains(md, "Attempt 1 failed at check compiles") {
		t.Fatalf("the next attempt is told:\n%s", md)
	}
	if c := taskOf(t, e, run.ID, "check"); c.Attempts != 0 {
		t.Fatalf("the check of work that does not build: %+v", c)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the tests of work that does not build ran")
	}
	if n := len(receipts(l, run.ID, "build", 1)); n != 1 {
		t.Fatalf("what does not build was run %d times", n)
	}
}

// A test that fails twice is in the list of the check, whatever the check says,
// with its log; the fix has it, and the check after the fix leaves it to Conductor.
func TestWhatTheTestsFindIsInTheOneList(t *testing.T) {
	dir, suite := suiteRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, besideCrew(dir, built, suite))
	b := attemptRunning(t, e, run.ID, "build", 1)
	writeFile(t, filepath.Join(b.Attempt.Worktree, "fails", "New"), "x\n")
	commitResult(t, e, b, "built.txt", "1\n", "built")
	approve(t, e, run.ID, 1, Finding{Severity: "nit", Message: "a remark"})

	fix := attemptRunning(t, e, run.ID, "build", 2)
	md, f := taskFileOf(t, fix)
	remark := Finding{Severity: "nit", Message: "a remark"}
	if f.Repair == nil || f.Repair.Attempt != 1 || len(f.Repair.Findings) != 2 || f.Repair.Findings[1] != remark {
		t.Fatalf("what the fix is given: %+v", f.Repair)
	}
	// Named by what it prints with the change and not without.
	if got := f.Repair.Findings[0]; !strings.HasPrefix(got.Message, "The test unit fails: New ist kaputt 1 in ") || got.Severity != "blocker" || got.Blocks != BlocksTest || got.Receipt != run.ID+"/build/1/check/unit/2" {
		t.Fatalf("the test among them: %+v", got)
	}
	if !strings.Contains(md, "New ist kaputt") || !strings.Contains(md, ".conductor/previous/check-unit.log") {
		t.Fatalf("the fix is told:\n%s", md)
	}
	if log, err := os.ReadFile(filepath.Join(fix.Attempt.Worktree, ".conductor", "previous", "check-unit.log")); err != nil || !strings.HasPrefix(string(log), "New ist kaputt\n") {
		t.Fatalf("the test's log beside the task: %q %v", log, err)
	}

	runGit(t, fix.Attempt.Worktree, "rm", "-q", "fails/New")
	commitResult(t, e, fix, "built.txt", "2\n", "mended")
	rv := attemptRunning(t, e, run.ID, "check", 2)
	if md, f := taskFileOf(t, rv); f.Before == nil || !slices.Equal(f.Before.Findings, []Finding{remark}) || !slices.Equal(f.Before.Tests, []string{"unit"}) || !strings.Contains(md, "- the test unit, which Conductor runs again itself\n- nit: a remark\n") {
		t.Fatalf("the check after the fix is told %+v:\n%s", f.Before, md)
	}
	approve(t, e, run.ID, 2)
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	if got := testsOf(t, e, run.ID); len(got) != 1 || got[0].State != TestPassed {
		t.Fatalf("the tests of the fix: %+v", got)
	}
}

func TestATestThatFailedOnlyOnceIsNotHeld(t *testing.T) {
	once := filepath.Join(t.TempDir(), "once")
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, besideCrew(newRepo(t), Check{ID: "flaky", Argv: []string{"sh", "-c", `echo one is fine; [ -e "$1" ] || { touch "$1"; echo two is too slow; exit 1; }; echo two is fine`, "sh", once}}))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
	approve(t, e, run.ID, 1)
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	if got, want := testsOf(t, e, run.ID), (Test{Phase: "check", ID: "flaky", State: TestPassed, K: 2, Words: "passed when run once more; the first time: two is too slow"}); len(got) != 1 || got[0] != want {
		t.Fatalf("the test that failed once: %+v", got)
	}
	if rows := receipts(l, run.ID, "build", 1); len(rows) != 2 || rows[0].Exit != 1 || rows[1].Exit != 0 {
		t.Fatalf("both runs are kept: %+v", rows)
	}
}

// What fails without the change too is not held once the check has compared the two.
func TestWhatFailsWithoutTheChangeIsNotHeld(t *testing.T) {
	dir, suite := suiteRepo(t, "fails/Old")
	// The tests use what the build makes, wherever they run.
	build := Check{ID: "compile", Argv: []string{"sh", "-c", "echo program > made"}, Builds: true}
	suite.Argv = []string{"sh", "-c", "cat made && sh tests.sh"}
	lint := Check{ID: "lint", Argv: []string{"sh", "-c", "echo 3 problems; exit 1"}}
	e, _, l := managedEngine(t)
	ends := func() (runID string) {
		t.Helper()
		run := launchManaged(t, e, besideCrew(dir, build, suite, lint))
		b := attemptRunning(t, e, run.ID, "build", 1)
		commitResult(t, e, b, "built.txt", "1\n", "built")
		approve(t, e, run.ID, 1)
		c := comparing(t, e, l, run.ID, 1)
		if got := testsOf(t, e, run.ID); len(got) != 2 || got[0].State != TestCompare || got[1].State != TestCompare {
			t.Fatalf("the tests before they are compared: %+v", got)
		}
		submit(t, e, c.Attempt.SessionID, Result{Verdict: VerdictApproved, Summary: "it works, and nothing more is broken"})
		waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
		if kept := decodeResult(l.attemptRow(t, run.ID, "build", 1).Result).Tests; !slices.Equal(kept, testsOf(t, e, run.ID)) || l.count(run.ID, "task.test") != 4 {
			t.Fatalf("the tests as the ledger has them, after %d events: %+v", l.count(run.ID, "task.test"), kept)
		}
		if _, err := os.Stat(b.Attempt.Worktree + ".base"); !os.IsNotExist(err) {
			t.Fatalf("the checkout without the change is still there: %v", err)
		}
		return run.ID
	}
	first := ends()
	got := testsOf(t, e, first)
	if want := (Test{Phase: "check", ID: "lint", State: TestBefore, K: 2, Base: first + "/build/1/base/lint/3", Words: "exited 1: 3 problems"}); len(got) != 2 || got[0].State != TestBefore || got[1] != want {
		t.Fatalf("the tests that fail without the change too: %+v", got)
	}
	// What those files did is known by now, and the next one's do not run on them again.
	// They run on its result, the same files as the first's, and the build before them.
	next := ends()
	if got := testsOf(t, e, next); len(got) != 2 || got[0].State != TestBefore || got[1].State != TestBefore || got[1].Base != first+"/build/1/base/lint/3" {
		t.Fatalf("the next one's: %+v", got)
	}
	if n := l.count(next, "step.started"); n != 0 {
		t.Fatalf("the next one ran %d tests without its change", n)
	}
}

// Whether the change broke more of a test that fails without it too is for the check's
// agent to judge, which reads any language: it compares the two before its verdict
// stands. Where the tests are over by then, the answer to its result says so, and else a
// line once they are. What it finds is held, and nothing else of that test.
func TestTheCheckComparesWhatFailsWithoutTheChangeToo(t *testing.T) {
	for _, tc := range []struct {
		name, adds, says string
		finds            []Finding
		waits            bool // it hands in its result while tests run
	}{
		{"nothing is new", "notes/New", " No line printed both times is new with the change, but for times and marks such as dots: look at both.\n", nil, true},
		{"a test that passes is new", "works/New", "\n  New ist gut\n", nil, false},
		{"a test that fails is new", "fails/New", "\n  New ist kaputt\n", []Finding{{Severity: "blocker", Message: "New is broken", Blocks: BlocksBreak}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, suite := suiteRepo(t, "fails/Old")
			gate := filepath.Join(t.TempDir(), "gate")
			// It fails too, and without the change not before the gate is there.
			last := Check{ID: "last", Argv: []string{"sh", "-c", `case "$PWD" in *.base) while [ ! -e "$1" ]; do sleep 0.02; done; esac; exit 1`, "sh", gate}}
			e, fl, l := managedEngine(t)
			run := launchManaged(t, e, besideCrew(dir, suite, last))
			b := attemptRunning(t, e, run.ID, "build", 1)
			if err := os.MkdirAll(filepath.Join(b.Attempt.Worktree, filepath.Dir(tc.adds)), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(b.Attempt.Worktree, tc.adds), "x\n")
			commitResult(t, e, b, "built.txt", "1\n", "built")
			s, _ := fl.attemptSession(t, attemptRunning(t, e, run.ID, "check", 1))
			s.SetAttention(session.AttentionWorking, "", session.SourceAPI)
			over := func() {
				writeFile(t, gate, "")
				waitTaskWhere(t, e, run.ID, "build", "tested", func(ts TaskState) bool { return !slices.ContainsFunc(ts.Result.Tests, Test.Open) })
			}
			if !tc.waits {
				over()
			}
			waitTaskWhere(t, e, run.ID, "build", "to compare", func(ts TaskState) bool { return ts.Result.Tests[0].State == TestCompare })
			_, err := e.SubmitResult(t.Context(), s.Info().ID, Result{Verdict: VerdictApproved, Summary: "it works"})
			if tc.waits != (err == nil) || err != nil && (!errors.Is(err, ErrBadResult) || !strings.Contains(err.Error(), "Read .conductor/compare.md, then hand in")) {
				t.Fatalf("its result while the tests run, %v: %v", tc.waits, err)
			}
			if tc.waits {
				over()
			}
			c := comparing(t, e, l, run.ID, 1)
			beside := filepath.Join(c.Attempt.Worktree, ".conductor")
			md, err := os.ReadFile(filepath.Join(beside, "compare.md"))
			_, unit, _ := strings.Cut(string(md), "\n## unit\n")
			unit, _, both := strings.Cut(unit, "\n## last\n")
			if !both || !strings.Contains(unit, tc.says) || strings.Contains(unit, "Old ist") || !strings.Contains(unit, "`.conductor/compare/unit.without.log`") {
				t.Fatalf("what there is to compare (%v):\n%s", err, md)
			}
			for name, want := range map[string]bool{"unit.log": true, "unit.without.log": false} {
				if log, err := os.ReadFile(filepath.Join(beside, "compare", name)); err != nil || !strings.Contains(string(log), "Old ist kaputt") || strings.Contains(string(log), "New ist") != (want && !strings.HasPrefix(tc.adds, "notes/")) {
					t.Fatalf("%s: %q %v", name, log, err)
				}
			}
			// The turn that handed it in goes on where the answer said so. Where a line
			// does, it ends first, and that is nothing to be reminded of. The next one is.
			check := runOf(t, e, run.ID).task("check")
			reminded := []bool{true}
			if tc.waits {
				waitLogged(t, e, run.ID, "handoff delivered from Conductor to critic", 1, 10*time.Second)
				reminded = []bool{false, true}
			} else if n := l.count(run.ID, "result.submitted"); n != 1 || logCount(t, e, run.ID, "to critic") != 0 {
				t.Fatalf("%d results were taken, or a line was typed", n)
			}
			for _, want := range reminded {
				s.SetAttention(session.AttentionDone, "it works", session.SourceAPI)
				e.mu.Lock()
				got := check.active().reminded
				e.mu.Unlock()
				if got != want {
					t.Fatalf("a done while it compares: reminded %v, want %v", got, want)
				}
				s.SetAttention(session.AttentionWorking, "", session.SourceAPI)
			}
			if logCount(t, e, run.ID, "the test unit fails without the change too") != 1 || logCount(t, e, run.ID, "New ist") != 0 {
				t.Error("the run's log gives what only the change printed as failing without it too")
			}
			// What it said before it compared says nothing of it.
			for _, again := range []Result{{Verdict: VerdictApproved, Summary: "it works"}, {Verdict: VerdictApproved, Summary: "it works", Findings: []Finding{}}} {
				if _, err := e.SubmitResult(t.Context(), c.Attempt.SessionID, again); !errors.Is(err, ErrBadResult) || !strings.Contains(err.Error(), "what you found there") {
					t.Fatalf("the same result again: %v", err)
				}
			}
			verdict, state := VerdictApproved, TestBefore
			if tc.finds != nil {
				verdict, state = VerdictNeedsChanges, TestCompare
			}
			submit(t, e, c.Attempt.SessionID, Result{Verdict: verdict, Summary: "compared", Findings: tc.finds})
			if tc.finds != nil {
				if _, f := taskFileOf(t, attemptRunning(t, e, run.ID, "build", 2)); !slices.Equal(f.Repair.Findings, tc.finds) {
					t.Fatalf("what the fix is given: %+v", f.Repair.Findings)
				}
			} else {
				waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
			}
			if got := decodeResult(l.attemptRow(t, run.ID, "build", 1).Result).Tests; len(got) != 2 || got[0].State != state || got[0].K != 2 || got[0].Base != run.ID+"/build/1/base/unit/3" {
				t.Fatalf("the test: %+v", got)
			}
		})
	}
}

// Without the change a test is the base's own: its manifest's step with that checkout's
// state and ports. One that the change brings is the change's, though what it runs
// failed there under another name.
func TestWithoutTheChangeTheBasesOwnStepRuns(t *testing.T) {
	dir, _ := suiteRepo(t, "fails/Old")
	manifest := func(id string) string {
		return `{"schema":1,"setup":[{"id":"mark","argv":["sh","-c","git rev-parse HEAD > \"$1\"/head","sh","${CONDUCTOR_STATE_DIR}"]}],` +
			`"verify":[{"id":"unit","argv":["sh","-c","cat \"$1\"/head; sh tests.sh","sh","${CONDUCTOR_STATE_DIR}"]},{"id":"` + id + `","argv":["false"]}]}`
	}
	writeFile(t, filepath.Join(dir, manifestFile), manifest("old"))
	commitAll(t, dir, "manifest")
	e, _, l := managedEngine(t)
	compared := func(id string) Run {
		t.Helper()
		crew := besideCrew(dir)
		crew.Manifest = &Manifest{File: true}
		run := launchManaged(t, e, crew)
		b := attemptRunning(t, e, run.ID, "build", 1)
		writeFile(t, filepath.Join(b.Attempt.Worktree, manifestFile), manifest(id))
		commitResult(t, e, b, "built.txt", "1\n", "built")
		approve(t, e, run.ID, 1)
		submit(t, e, comparing(t, e, l, run.ID, 1).Attempt.SessionID, Result{Verdict: VerdictApproved, Summary: "compared"})
		return run
	}
	waitOutcome(t, e, compared("old").ID, ledger.OutcomeSucceeded)
	run := compared("new")
	if _, f := taskFileOf(t, attemptRunning(t, e, run.ID, "build", 2)); len(f.Repair.Findings) != 1 || f.Repair.Findings[0].Message != "The test new fails: exited 1" {
		t.Fatalf("what the fix is given: %+v", f.Repair.Findings)
	}
	var without []string
	for _, row := range receipts(l, run.ID, "build", 1) {
		if row.Phase == ledger.PhaseBase {
			without = append(without, row.ID)
		}
		if row.ID == "unit" && !strings.HasPrefix(string(row.Log), row.Subject+"\n") {
			t.Errorf("the %s of %s read the state of another checkout: %s", row.Phase, row.Subject, row.Log)
		}
	}
	if !slices.Equal(without, []string{"unit"}) {
		t.Errorf("what ran without the change: %v", without)
	}
}

// A test that cannot run at all fails, with nothing to compare; and one that the ledger
// could not record goes back without a receipt, which the fix would look for.
func TestATestThatDidNotRunIsHeld(t *testing.T) {
	for _, tc := range []struct{ name, tool, failOn, says, receipt string }{
		{"no such tool", "no-such-tool-here", "", "The test full fails: could not run: ", "/build/1/check/full/2"},
		{"not recorded", "true", "check.started[check=full]", "The test full fails: the ledger could not record the check: ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, l := managedEngine(t)
			run := launchManaged(t, e, besideCrew(newRepo(t), Check{ID: "full", Argv: []string{tc.tool}}))
			l.mu.Lock()
			l.failOn, l.failTimes = tc.failOn, 2
			l.mu.Unlock()
			commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
			approve(t, e, run.ID, 1)
			if tc.receipt != "" {
				tc.receipt = run.ID + tc.receipt
			}
			_, f := taskFileOf(t, attemptRunning(t, e, run.ID, "build", 2))
			if len(f.Repair.Findings) != 1 || !strings.HasPrefix(f.Repair.Findings[0].Message, tc.says) || f.Repair.Findings[0].Receipt != tc.receipt {
				t.Fatalf("what the fix is given: %+v", f.Repair.Findings)
			}
			if n := l.count(run.ID, "step.started"); n != 0 {
				t.Fatalf("%d runs without the change", n)
			}
		})
	}
}

// Where its agent is gone there is nobody to compare, and the test counts.
func TestWhatNobodyComparesIsHeld(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	dir, suite := suiteRepo(t, "fails/Old")
	e, fl, _ := managedEngine(t)
	run := launchManaged(t, e, besideCrew(dir, whenOpen("first", gate), suite))
	b := attemptRunning(t, e, run.ID, "build", 1)
	writeFile(t, filepath.Join(b.Attempt.Worktree, "works", "New"), "x\n")
	commitResult(t, e, b, "built.txt", "1\n", "built")
	c := attemptRunning(t, e, run.ID, "check", 1)
	approve(t, e, run.ID, 1)
	critic, _ := fl.attemptSession(t, c)
	if err := critic.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitTrue(t, "the check's session ended", func() bool {
		r, _ := e.Get(run.ID)
		return r.Members[1].Status == MemberEnded
	})
	open(t, gate)
	if _, f := taskFileOf(t, attemptRunning(t, e, run.ID, "build", 2)); len(f.Repair.Findings) != 1 || !strings.HasPrefix(f.Repair.Findings[0].Message, "The test unit fails: New ist gut") {
		t.Fatalf("what the fix is given: %+v", f.Repair.Findings)
	}
}

// What both runs of a test print on the result, and the one without the change does
// not, names what the change broke, whatever the language. The outputs are the tools'
// own (testdata/outputs), of a project with one test that fails from the start: as it
// was (old), and run twice each with a change that breaks nothing (same), that breaks
// another test beside the first (worse) and that breaks it in the first's place (swap).
func TestWhatIsNewInAnOutputOfAnyLanguage(t *testing.T) {
	r := &run{cwd: "/p"}
	files, err := filepath.Glob("testdata/outputs/*.txt")
	if err != nil || len(files) < 15 {
		t.Fatalf("%d tools (%v)", len(files), err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		rows := map[string]ledger.CheckRow{}
		for _, part := range strings.Split(string(b), "\n=====[ ")[1:] {
			name, log, _ := strings.Cut(part, " ]=====\n")
			name, folder, _ := strings.Cut(name, " in ")
			rows[name] = ledger.CheckRow{Dir: "/p/.conductor/worktrees/r1/" + folder, Log: []byte(log), Total: int64(len(log)), Exit: 1}
		}
		fresh := func(variant string) []string {
			return r.onlyIn(rows[variant+"1"], rows["old"], rows[variant+"2"])
		}
		tool := strings.TrimSuffix(filepath.Base(f), ".txt")
		if got := fresh("same"); len(got) != 0 {
			t.Errorf("%s: a change that breaks nothing prints %q", tool, got)
		}
		for _, variant := range []string{"worse", "swap"} {
			got := ran{row: rows[variant+"2"], words: "exited 1"}.with(fresh(variant))
			if !strings.Contains(strings.ToLower(got), "div") {
				t.Errorf("%s: a change that breaks division (%s) prints %q", tool, variant, got)
			}
		}
	}
}

// What varies by itself is told by the two runs on the same files.
func TestWhatVariesIsToldByTwoRuns(t *testing.T) {
	r := &run{cwd: "/p"}
	out := func(folder, log string) ledger.CheckRow {
		return ledger.CheckRow{Dir: "/p/.conductor/worktrees/r1/" + folder + "/sub", Log: []byte(log)}
	}
	for _, tc := range []struct{ name, first, second, base, want string }{
		{"a seed", "seed 33316\nA broken", "seed 27455\nA broken", "seed 99001\nA broken", ""},
		{"a time", "A broken (0.01s)\nin 1m 23s", "A broken (0.01s)\nin 1m 23s", "A broken (0.02s)\nin 43s", ""},
		{"a parameter", "port[9090] broken", "port[9090] broken", "port[8080] broken", "port[9090] broken"},
		{"a time in a name", "wait/10s broken", "wait/10s broken", "wait/5s broken", "wait/10s broken"},
		{"marks", ".FF.", ".FF.", "..F.", ""},
		{"marks in colour", "\x1b[32m.\x1b[31mF\x1b[0m", "\x1b[32m.\x1b[31mF\x1b[0m", "\x1b[32m.\x1b[0m", ""},
		{"the order of a list", "1) A broken\n2) B broken", "1) A broken\n2) B broken", "1) B broken\n2) A broken", ""},
		{"the checkout", "at /p/.conductor/worktrees/r1/build.1.check/sub/a.x:7", "at /p/.conductor/worktrees/r1/build.1.check/sub/a.x:7", "at /p/.conductor/worktrees/r1/build.1.base/sub/a.x:7", ""},
		{"a colour", "\x1b[31mA broken\x1b[0m", "\x1b[31mA broken\x1b[0m", "A broken", ""},
		{"once alone", "installing\nA broken\nB broken", "up to date\nA broken", "compiling\nA broken", ""},
		{"twice as often", "broken\nbroken", "broken\nbroken", "broken", "broken"},
		{"how many", "2 broken", "2 broken", "1 broken", "2 broken"},
	} {
		if got := strings.Join(r.onlyIn(out("build.1.check", tc.first), out("build.1.base", tc.base), out("build.1.check", tc.second)), "\n"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The test that still fails after the fix asks a person, as what the check finds does.
func TestATestThatFailsAfterTheFixAsks(t *testing.T) {
	dir, suite := suiteRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, besideCrew(dir, suite))
	b := attemptRunning(t, e, run.ID, "build", 1)
	writeFile(t, filepath.Join(b.Attempt.Worktree, "fails", "New"), "x\n")
	commitResult(t, e, b, "built.txt", "1\n", "built")
	approve(t, e, run.ID, 1)
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 2), "built.txt", "2\n", "not mended")
	if md, _ := taskFileOf(t, attemptRunning(t, e, run.ID, "check", 2)); !strings.Contains(md, "- the test unit, which Conductor runs again itself\n") || !strings.Contains(md, "is what changed. Try what the change touches") {
		t.Fatalf("the check after the fix, with nothing of its own to try again, is told:\n%s", md)
	}
	approve(t, e, run.ID, 2)
	if c := waitTask(t, e, run.ID, "check", ledger.TaskFailed, 2); !c.Asks() || c.Reason != "unit failed after the fix" || len(c.Result.Faults()) != 1 || !strings.HasPrefix(c.Result.Faults()[0], "The test unit fails: New ist kaputt") {
		t.Fatalf("the question: %+v, %q", c, c.Result.Faults())
	}
	if _, err := e.Accept(t.Context(), run.ID, "Nate", Command{ID: "take-1"}, "check"); err != nil {
		t.Fatal(err)
	}
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
}

// A version whose tests passed is not tested again, in whatever run: the result
// there is counts, and stands with this one's receipts. One whose checkout was made
// ready otherwise is, for its tests may have passed by that.
func TestAVersionThatPassedIsNotTestedAgain(t *testing.T) {
	dir, count := newRepo(t), filepath.Join(t.TempDir(), "count")
	e, _, l := managedEngine(t)
	full := Check{ID: "full", Argv: []string{"sh", "-c", `echo x >> "$1"; echo all fine`, "sh", count}}
	runs := func(content string, setup []Check, checks ...Check) (string, int) {
		t.Helper()
		crew := besideCrew(dir, append(checks, full)...)
		crew.Goal, crew.Setup = "the goal of "+content, setup
		run := launchManaged(t, e, crew)
		commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", content, "built")
		approve(t, e, run.ID, 1)
		waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
		b, _ := os.ReadFile(count)
		return run.ID, strings.Count(string(b), "x")
	}
	first, n := runs("1\n", nil)
	if n != 1 {
		t.Fatalf("the first version ran its tests %d times", n)
	}
	again, n := runs("1\n", nil)
	if got, want := testsOf(t, e, again), (Test{Phase: "check", ID: "full", State: TestPassed, K: 1, Words: "passed before, on the same files"}); n != 1 || len(got) != 1 || got[0] != want {
		t.Fatalf("the same version again ran its tests, %d times in all: %+v", n, got)
	}
	was, is := receipts(l, first, "build", 1)[0], receipts(l, again, "build", 1)[0]
	if is.State != ledger.CheckFinished || is.Subject != taskOf(t, e, again, "build").Result.Commit || string(is.Log) != string(was.Log) || !is.FinishedAt.Equal(was.FinishedAt) {
		t.Fatalf("its receipt: %+v, the one it is of: %+v", is, was)
	}
	if _, n = runs("2\n", nil); n != 2 {
		t.Fatalf("another version did not run its tests: %d in all", n)
	}
	if _, n = runs("1\n", []Check{{ID: "prepare", Argv: []string{"true"}}}); n != 3 {
		t.Fatalf("the first version after another setup did not run its tests: %d in all", n)
	}
	if _, n = runs("1\n", nil, built); n != 4 {
		t.Fatalf("the first version after another build did not run its tests: %d in all", n)
	}
}

// The tests end with the result they are of: with the run, and when it is taken back.
func TestTheTestsEndWithTheirResult(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, besideCrew(newRepo(t), whenOpen("full", gate)))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
	attemptRunning(t, e, run.ID, "check", 1)
	waitTrue(t, "the test to run", func() bool { return l.count(run.ID, "check.running") == 1 })
	stopRun(t, e, run.ID)
	if rows := receipts(l, run.ID, "build", 1); len(rows) != 1 || rows[0].State != ledger.CheckInterrupted {
		t.Fatalf("the test of a stopped run: %+v", rows)
	}

	// A continuation runs the tests that had not ended, and then checks the work.
	next := continueRun(t, e, run.ID)
	approve(t, e, next.ID, 2)
	if c := waitTaskWhere(t, e, next.ID, "check", "waiting for the tests", func(ts TaskState) bool { return ts.Waits != "" }); c.Waits != "waits for the tests: full" {
		t.Fatalf("the check in the continuation: %+v", c)
	}
	writeFile(t, gate, "")
	waitOutcome(t, e, next.ID, ledger.OutcomeSucceeded)
}

// Work that is taken back is tested no more: what runs of it ends.
func TestTheTestsOfWorkTakenBackEnd(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, besideCrew(newRepo(t), whenOpen("full", gate)))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
	attemptRunning(t, e, run.ID, "check", 1)
	waitTrue(t, "the test to run", func() bool { return l.count(run.ID, "check.running") == 1 })
	rq := RepairRequest{Task: "build", Attempt: 1, Commit: taskOf(t, e, run.ID, "build").Result.Commit, Request: personsRequest("rv-0001")}
	if _, err := e.RequestChanges(t.Context(), run.ID, "admin", Command{ID: "ask-1"}, rq); err != nil {
		t.Fatal(err)
	}
	attemptRunning(t, e, run.ID, "build", 2)
	waitTrue(t, "the test to end", func() bool {
		rows := receipts(l, run.ID, "build", 1)
		return len(rows) == 1 && rows[0].State == ledger.CheckInterrupted
	})
}

// A continuation whose tests had ended takes them as they are.
func TestAContinuationKeepsTheTestsThatEnded(t *testing.T) {
	dir, suite := suiteRepo(t)
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, besideCrew(dir, suite))
	b := attemptRunning(t, e, run.ID, "build", 1)
	writeFile(t, filepath.Join(b.Attempt.Worktree, "fails", "New"), "x\n")
	commitResult(t, e, b, "built.txt", "1\n", "built")
	attemptRunning(t, e, run.ID, "check", 1)
	waitTaskWhere(t, e, run.ID, "build", "tested", func(ts TaskState) bool { return ts.Result != nil && ts.Result.Tests[0].State == TestFailed })
	stopRun(t, e, run.ID)
	next := continueRun(t, e, run.ID)
	approve(t, e, next.ID, 2)
	if _, f := taskFileOf(t, attemptRunning(t, e, next.ID, "build", 2)); len(f.Repair.Findings) != 1 || f.Repair.Findings[0].Receipt != run.ID+"/build/1/check/unit/2" {
		t.Fatalf("what the fix is given in the continuation: %+v", f.Repair)
	}
	if n := l.count(next.ID, "check.started"); n != 0 {
		t.Fatalf("the continuation ran %d of the tests again", n)
	}
}

// A continuation has the check compare what it had not in the run before, and keeps with
// the result what it says. That waits until the run goes on, however often it stops
// before, and takes nothing from what a person asks for meanwhile or is asked.
func TestAContinuationComparesWhatWasNotCompared(t *testing.T) {
	begin := func(t *testing.T) (*Engine, *fakeLedger, Run) {
		dir, suite := suiteRepo(t, "fails/Old")
		e, _, l := managedEngine(t)
		run := launchManaged(t, e, besideCrew(dir, suite))
		commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
		approve(t, e, run.ID, 1)
		comparing(t, e, l, run.ID, 1)
		return e, l, run
	}
	breaks := Result{Verdict: VerdictNeedsChanges, Summary: "more is broken", Findings: []Finding{{Severity: "blocker", Message: "New is broken", Blocks: BlocksBreak}}}
	t.Run("stopped twice before it goes on", func(t *testing.T) {
		e, l, run := begin(t)
		pauseRun(t, e, run.ID, true)
		stopRun(t, e, run.ID)
		between := continueRun(t, e, run.ID)
		if b, c := taskOf(t, e, between.ID, "build"), taskOf(t, e, between.ID, "check"); b.State != ledger.TaskSucceeded || b.Result == nil || c.State != ledger.TaskBlocked {
			t.Fatalf("the paused continuation: %+v, %+v", b, c)
		}
		stopRun(t, e, between.ID)
		next := continueRun(t, e, between.ID)
		pauseRun(t, e, next.ID, false)
		approve(t, e, next.ID, 2)
		submit(t, e, comparing(t, e, l, next.ID, 1).Attempt.SessionID, Result{Verdict: VerdictApproved, Summary: "nothing more is broken"})
		waitOutcome(t, e, next.ID, ledger.OutcomeSucceeded)
		n := taskOf(t, e, next.ID, "build").Result.Attempt
		if got := decodeResult(l.attemptRow(t, next.ID, "build", n).Result).Tests; len(got) != 1 || got[0].State != TestBefore {
			t.Fatalf("the test as the ledger has it: %+v", got)
		}
		if n := l.count(next.ID, "step.started"); n != 0 {
			t.Fatalf("%d runs without the change, which the first run had", n)
		}
	})
	t.Run("a person asks for changes meanwhile", func(t *testing.T) {
		e, l, run := begin(t)
		stopRun(t, e, run.ID)
		next, err := e.ContinueRunWith(t.Context(), run.ID, "", ContinueOptions{Actor: "admin", Command: Command{ID: "rq1"},
			Repair: &RepairRequest{Task: "build", Attempt: 1, Commit: l.attemptRow(t, run.ID, "build", 1).ResultCommit, Request: personsRequest("rv-0001")}})
		if err != nil {
			t.Fatal(err)
		}
		if _, f := taskFileOf(t, attemptRunning(t, e, next.ID, "build", 2)); f.Repair == nil || f.Repair.Request == nil {
			t.Fatalf("what the builder is given: %+v", f.Repair)
		}
	})
	t.Run("its check had compared, and asks", func(t *testing.T) {
		e, l, run := begin(t)
		submit(t, e, taskOf(t, e, run.ID, "check").Attempt.SessionID, breaks)
		commitResult(t, e, attemptRunning(t, e, run.ID, "build", 2), "built.txt", "2\n", "not mended")
		approve(t, e, run.ID, 2)
		submit(t, e, comparing(t, e, l, run.ID, 2).Attempt.SessionID, breaks)
		waitTask(t, e, run.ID, "check", ledger.TaskFailed, 2)
		stopRun(t, e, run.ID)
		next := continueRun(t, e, run.ID)
		if c := taskOf(t, e, next.ID, "check"); !c.Asks() || taskOf(t, e, next.ID, "build").State != ledger.TaskSucceeded {
			t.Fatalf("the question in the continuation: %+v", c)
		}
		if _, err := e.Retry(t.Context(), next.ID, "admin", Command{ID: "once-more"}, "check"); err != nil {
			t.Fatal(err)
		}
		if _, f := taskFileOf(t, attemptRunning(t, e, next.ID, "build", 3)); !slices.Equal(f.Repair.Findings, breaks.Findings) {
			t.Fatalf("the fix once more: %+v", f.Repair)
		}
	})
}

// A continuation ends no sooner than the tests it took over, though nothing else is left
// to do, and a result whose record the ledger refuses is kept to be verified again.
func TestAContinuationEndsWithItsTests(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, besideCrew(newRepo(t), whenOpen("full", gate)))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
	attemptRunning(t, e, run.ID, "check", 1)
	if err := e.CancelTask(t.Context(), run.ID, "check"); err != nil {
		t.Fatal(err)
	}
	stopRun(t, e, run.ID)
	l.mu.Lock()
	l.failOn, l.failOnce = "result.reverified", true
	l.mu.Unlock()
	next := continueRun(t, e, run.ID)
	waitTrue(t, "the pause of a refused record", func() bool { return l.count(next.ID, "run.paused") == 1 })
	pauseRun(t, e, next.ID, false)
	waitTrue(t, "the test to run", func() bool { return l.count(next.ID, "check.running") == 1 })
	if r, _ := e.Get(next.ID); r.Outcome != "" {
		t.Fatalf("it ended before its tests did: %q", r.Outcome)
	}
	writeFile(t, gate, "")
	waitOutcome(t, e, next.ID, ledger.OutcomeCancelled)
	if b := taskOf(t, e, next.ID, "build"); b.State != ledger.TaskSucceeded || b.Result.Tests[0].State != TestPassed {
		t.Fatalf("the work in the continuation: %+v, its result %+v", b, b.Result)
	}
}

// Work that anything else waits for is tested before it is accepted, as ever, and so
// is that of a check not said to start beside the tests.
func TestWorkThatOthersNeedIsTestedFirst(t *testing.T) {
	for _, tc := range []struct {
		name string
		crew func(dir string) Crew
	}{
		{"another needs it", func(dir string) Crew {
			c := besideCrew(dir, Check{ID: "full", Argv: []string{"false"}})
			docs := repoCrew(dir, work("docs", "writer", "build"))
			c.Members, c.Tasks = append(c.Members, docs.Members...), append(c.Tasks, docs.Tasks...)
			return c
		}},
		{"its check waits", func(dir string) Crew {
			c := besideCrew(dir, Check{ID: "full", Argv: []string{"false"}})
			c.Tasks[1].BesideTests = false
			return c
		}},
		{"another checks it too", func(dir string) Crew {
			c := besideCrew(dir, Check{ID: "full", Argv: []string{"false"}})
			more := repoCrew(dir, review("second", "other", "build"))
			more.Tasks[0].BesideTests = true
			c.Members, c.Tasks = append(c.Members, more.Members...), append(c.Tasks, more.Tasks...)
			return c
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, l := managedEngine(t)
			run := launchManaged(t, e, tc.crew(newRepo(t)))
			commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
			if md, _ := taskFileOf(t, attemptRunning(t, e, run.ID, "build", 2)); !strings.Contains(md, "Attempt 1 failed at check full") || l.count(run.ID, "check.finished") != 1 {
				t.Fatalf("the next attempt is told, after %d runs of the test:\n%s", l.count(run.ID, "check.finished"), md)
			}
			if c := taskOf(t, e, run.ID, "check"); c.Attempts != 0 {
				t.Fatalf("the check before the tests passed: %+v", c)
			}
		})
	}
}

// Who builds runs the tests of what it changes, and who checks runs none: both are
// told so, and a job that is one of the tests is answered, never run.
func TestTheTestsAreLeftToConductor(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("yolo %v", on), func(t *testing.T) {
			gate := filepath.Join(t.TempDir(), "gate")
			e, _, l := managedEngine(t)
			full := whenOpen("full", gate)
			crew := besideCrew(newRepo(t), full, built)
			crew.Yolo = &on
			run, jobs := launchManaged(t, e, crew), "such as compiles"
			if on {
				jobs = "the command as `argv`"
			}
			ask := func(ts TaskState, want string) {
				t.Helper()
				asks := []JobAsk{{Check: "full"}}
				if on {
					asks = append(asks, JobAsk{Argv: full.Argv})
				}
				for _, a := range asks {
					if _, err := e.AskJob(t.Context(), ts.Attempt.SessionID, a); err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("the job %+v is answered: %v", a, err)
					}
				}
			}
			b := attemptRunning(t, e, run.ID, "build", 1)
			if md, _ := taskFileOf(t, b); !strings.Contains(md, "- compiles: `test -f built.txt`, before anyone checks your work") || !strings.Contains(md, "`, while your work is checked: what fails without your change too is not held against it\n") || !strings.Contains(md, "Run only the tests of what you change, such as the test file beside it. Leave all of them (full) to Conductor") || !strings.Contains(md, jobs) || strings.Contains(md, "such as full") {
				t.Errorf("who builds is told:\n%s", md)
			}
			ask(b, "Conductor runs full on your result itself, while it is checked. Run only the tests of what you change")
			commitResult(t, e, b, "built.txt", "1\n", "built")
			c := attemptRunning(t, e, run.ID, "check", 1)
			if md, _ := taskFileOf(t, c); !strings.Contains(md, "Conductor runs the tests (full) on this commit while you check it") || !strings.Contains(md, "do not run them yourself, not even to learn why one fails") || !strings.Contains(md, jobs) {
				t.Errorf("who checks is told:\n%s", md)
			}
			ask(c, "Conductor runs full on this commit itself, and adds to your findings what the change broke: it has not ended")
			writeFile(t, gate, "")
			waitTaskWhere(t, e, run.ID, "build", "tested", func(ts TaskState) bool { return ts.Result != nil && ts.Result.Tests[0].State == TestPassed })
			ask(c, "what the change broke: it passed")
			if n := l.count(run.ID, "step.started"); n != 0 {
				t.Errorf("%d jobs ran", n)
			}
		})
	}
}

// Every result fits what the ledger keeps with its tests' words, however long.
func TestTheWordsOfTheTestsFitTheLedger(t *testing.T) {
	long := strings.Repeat("<", ledger.MaxPayload)
	var res Result
	var of taskResult
	for i := range maxTests {
		of.tests = append(of.tests, Test{Phase: ledger.PhaseVerify, ID: fmt.Sprintf("%s%d", strings.Repeat("x", 38), i%10), State: TestFailed, K: 1 << 20, Base: strings.Repeat("x", 200), Words: testWords(long)})
	}
	of.addFailedTests(strings.Repeat("x", 120), &res, false)
	rp := TaskRepair{Findings: res.repairFindings()}
	for what, v := range map[string]any{"the work's tests": Result{Tests: of.tests}, "the check's list": res, "the repair": rp} {
		if b, err := json.Marshal(v); err != nil || len(b) > ledger.MaxTests {
			t.Errorf("%s: %d bytes, more than the %d kept for them (%v)", what, len(b), ledger.MaxTests, err)
		}
	}
}
