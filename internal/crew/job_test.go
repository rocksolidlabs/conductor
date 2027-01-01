package crew

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// yolo is c with its agents in Yolo.
func yolo(c Crew) Crew {
	on := true
	c.Yolo = &on
	return c
}

// shell is a job that runs a shell script.
func shell(script string) JobAsk { return JobAsk{Argv: []string{"sh", "-c", script}} }

// askJob asks as the agent of the attempt does, and waits for the job's end.
func askJob(t *testing.T, e *Engine, a TaskState, ask JobAsk) Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	j, err := e.AskJob(ctx, a.Attempt.SessionID, ask)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != JobEnded {
		t.Fatalf("after 20 s: %+v", j)
	}
	return j
}

// leaveJob asks as an agent does that is interrupted at once.
func leaveJob(t *testing.T, e *Engine, a TaskState, ask JobAsk) Job {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	j, err := e.AskJob(ctx, a.Attempt.SessionID, ask)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// A job runs in the attempt's folder, with a manifest and without one, leaves a
// receipt of its own, and its agent's call answers with how it ended, its last
// words and the file that has them all. Nothing is typed.
func TestAJobAnswersTheCallThatWaitsForIt(t *testing.T) {
	for name, crew := range map[string]func(dir string) Crew{
		"no manifest": func(dir string) Crew { return repoCrew(dir, work("build", "lead")) },
		"a manifest":  func(dir string) Crew { return repoManifestCrew(dir, webAndDB, work("build", "lead")) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			e, fl, l := managedEngine(t)
			run := launchManaged(t, e, yolo(crew(dir)))
			a, _, p := attemptOn(t, e, fl, run.ID, "build")
			j := askJob(t, e, a, shell(`pwd; echo "port ${CONDUCTOR_PORT_WEB:-none} token ${CONDUCTOR_TOKEN:-none}"; echo broken >&2; exit 3`))
			if j.Exit == nil || *j.Exit != 3 || j.Log != ".conductor/job.log" || !strings.HasPrefix(j.Ended, "exited 3 after ") || !strings.HasPrefix(j.What, "sh -c 'pwd;") {
				t.Fatalf("the job: %+v", j)
			}
			said := strings.Split(j.Tail, "\n")
			if said[0] != a.Attempt.Worktree || !strings.HasSuffix(said[1], " token none") || (said[1] == "port none token none") != (name == "no manifest") || said[2] != "broken" {
				t.Fatalf("it said %q", j.Tail)
			}
			if b, err := os.ReadFile(filepath.Join(a.Attempt.Worktree, j.Log)); err != nil || string(b) != j.Tail {
				t.Fatalf("its log: %q %v", b, err)
			}
			row, _ := rowOf(l.stepRows(run.ID, "build", 1), "job", 1)
			if row.Phase != ledger.PhaseJob || row.State != ledger.CheckFinished || row.Exit != 3 || string(row.Log) != j.Tail || row.PID == 0 || row.Manifest != "" || row.Subject != "" {
				t.Fatalf("its receipt: %+v", row)
			}
			if j := askJob(t, e, a, JobAsk{}); j.Exit == nil || *j.Exit != 3 {
				t.Fatalf("asked again: %+v", j)
			}
			if j := askJob(t, e, a, JobAsk{Argv: []string{"conductor-no-such-program"}}); j.Exit != nil || !strings.HasPrefix(j.Ended, "could not run: ") {
				t.Fatalf("a program that is not there: %+v", j)
			}
			if got, ok := readSubmission(p, 200*time.Millisecond); ok {
				t.Fatalf("typed: %q", got)
			}
			stopRun(t, e, run.ID)
		})
	}
}

// An agent that is interrupted while it waits, or whose job takes longer than a
// call may, does not end the job, and is not told to hand in a result meanwhile.
// One line tells it how the job ended.
func TestAnAgentIsWokenOnceByItsJob(t *testing.T) {
	for _, longer := range []bool{false, true} {
		t.Run(map[bool]string{false: "interrupted", true: "longer than a call"}[longer], func(t *testing.T) {
			dir := newRepo(t)
			e, fl, _ := managedEngine(t)
			run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
			a, _, p := attemptOn(t, e, fl, run.ID, "build")
			gate := filepath.Join(t.TempDir(), "gate")
			t.Cleanup(func() { open(t, gate) })
			if longer {
				e.jobWait = time.Millisecond
				j, err := e.AskJob(t.Context(), a.Attempt.SessionID, shell(gated(gate)))
				if err != nil || j.State == JobEnded {
					t.Fatalf("a job that goes on: %+v %v", j, err)
				}
			} else if j := leaveJob(t, e, a, shell(gated(gate))); j.State == JobEnded {
				t.Fatalf("interrupted: %+v", j)
			}
			reportDone(e, a.Attempt.SessionID)
			if _, err := e.AskJob(t.Context(), a.Attempt.SessionID, shell("true")); !errors.Is(err, ErrJobOpen) {
				t.Fatalf("a second one: %v", err)
			}
			open(t, gate)
			got := lineWith(t, p, "Conductor: sh -c ")
			if !strings.Contains(got, " exited 0 after ") || !strings.HasSuffix(got, ". Log: .conductor/job.log\r") {
				t.Fatalf("typed: %q", got)
			}
			if got, ok := readSubmission(p, 300*time.Millisecond); ok {
				t.Fatalf("typed more: %q", got)
			}
			if n := logCount(t, e, run.ID, "reports done without a result"); n != 0 {
				t.Fatal("it was told to hand in a result while its job ran")
			}
			reportDone(e, a.Attempt.SessionID)
			lineWith(t, p, "a done does not finish task")
			stopRun(t, e, run.ID)
		})
	}
}

// A line that says how a job ended and is not typed yet is never typed once its
// agent asked for it, or handed in the attempt's result.
func TestALineNobodyNeedsIsNotTyped(t *testing.T) {
	for name, moot := range map[string]func(t *testing.T, e *Engine, a TaskState){
		"its agent asked": func(t *testing.T, e *Engine, a TaskState) {
			if j := askJob(t, e, a, JobAsk{}); *j.Exit != 0 {
				t.Fatalf("the job: %+v", j)
			}
		},
		"the result": func(t *testing.T, e *Engine, a TaskState) { commitResult(t, e, a, "built.txt", "yes\n", "built") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			e, fl, _ := managedEngine(t)
			run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
			a, l, p := attemptOn(t, e, fl, run.ID, "build")
			v, _ := e.bySession.Load(a.Attempt.SessionID)
			l.SetAttention(session.AttentionNeedsInput, "Which one?", session.SourceAPI)
			leaveJob(t, e, a, shell("true"))
			queued := func() bool {
				e.mu.Lock()
				defer e.mu.Unlock()
				return len(v.(sessionMember).m.handoffs) == 1
			}
			waitFake(t, "its line queued behind the question", queued)
			moot(t, e, a)
			if queued() {
				t.Fatal("its line waits all the same")
			}
			l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
			if got, ok := readSubmission(p, 300*time.Millisecond); ok {
				t.Fatalf("typed: %q", got)
			}
			stopRun(t, e, run.ID)
		})
	}
}

// A job ends as its agent says so, as its attempt's result is handed in, and as
// the attempt ends, with everything it started.
func TestWhatEndsAJob(t *testing.T) {
	for _, c := range []struct {
		name, words string
		end         func(t *testing.T, e *Engine, runID string, a TaskState)
	}{
		{"its agent", "job was stopped: its agent stopped it", func(t *testing.T, e *Engine, _ string, a TaskState) {
			if j := askJob(t, e, a, JobAsk{Stop: true}); j.Exit != nil || j.Ended != "was stopped: its agent stopped it" {
				t.Fatalf("the job: %+v", j)
			}
		}},
		{"the result", "job was stopped: the attempt's result was handed in", func(t *testing.T, e *Engine, _ string, a TaskState) {
			commitResult(t, e, a, "built.txt", "yes\n", "built")
		}},
		{"a cancel", "job was interrupted: the attempt was cancelled", func(t *testing.T, e *Engine, runID string, _ TaskState) {
			if err := e.CancelTask(t.Context(), runID, "build"); err != nil {
				t.Fatal(err)
			}
		}},
		{"a stop", "job was interrupted: the run was stopped", func(t *testing.T, e *Engine, runID string, _ TaskState) { stopRun(t, e, runID) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := newRepo(t)
			e, _, l := managedEngine(t)
			run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
			a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
			pid := filepath.Join(t.TempDir(), "pid")
			leaveJob(t, e, a, shell(`sleep 60 & echo $! > "`+pid+`"; wait`))
			child := pidIn(t, pid)
			c.end(t, e, run.ID, a)
			row := l.rowWhen(t, run.ID, "build", 1, "job", 1, func(c ledger.CheckRow) bool { return c.State == ledger.CheckInterrupted })
			if row.Error != c.words {
				t.Errorf("its receipt says %q", row.Error)
			}
			ended(t, "what it started", child)
			if _, err := e.AskJob(t.Context(), a.Attempt.SessionID, shell("true")); c.name != "its agent" && !errors.Is(err, ErrNotRunning) {
				t.Errorf("another one afterwards: %v", err)
			}
		})
	}
}

// Outside Yolo an agent hands over the checks of its task, of the project and of
// the tasks its own needs, by an id its own before another's, and no command; in
// Yolo both. Its task file says which.
func TestWhatAnAgentMayHandOver(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(map[bool]string{false: "not in Yolo", true: "in Yolo"}[on], func(t *testing.T) {
			dir := newRepo(t)
			e, _, _ := managedEngine(t)
			docs, build, other := work("docs", "writer"), work("build", "lead", "docs"), work("other", "writer")
			docs.Checks = []Check{shStep("unit", "echo docs"), shStep("e2e", "echo e2e")}
			build.Checks = []Check{shStep("unit", "echo unit")}
			other.Checks = []Check{shStep("far", "true")}
			c := repoManifestCrew(dir, Manifest{Verify: []Check{shStep("smoke", "echo smoke")}}, docs, build, other)
			c.Yolo = &on
			run := launchManaged(t, e, c)
			commitResult(t, e, waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning), "docs.txt", "yes\n", "written")
			a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
			if _, err := e.AskJob(t.Context(), a.Attempt.SessionID, JobAsk{}); !errors.Is(err, ErrNoJob) {
				t.Fatalf("before the first one: %v", err)
			}
			md, err := os.ReadFile(filepath.Join(a.Attempt.Worktree, taskDir, "task.md"))
			if want := map[bool]string{false: "such as unit, smoke, e2e, or run `conductor task job --check unit`.", true: "or run `conductor task job -- COMMAND`."}[on]; err != nil || !strings.Contains(string(md), want) {
				t.Errorf("its task file does not say %q: %v\n%s", want, err, md)
			}
			for _, id := range []string{"unit", "e2e", "smoke"} {
				if j := askJob(t, e, a, JobAsk{Check: id}); j.Tail != id+"\n" {
					t.Fatalf("%s: %+v", id, j)
				}
			}
			_, err = e.AskJob(t.Context(), a.Attempt.SessionID, shell("true"))
			if on != (err == nil) || (!on && (!errors.Is(err, ErrJobCommand) || !strings.Contains(err.Error(), "unit, smoke, e2e"))) {
				t.Errorf("a command: %v", err)
			}
			for _, ask := range []JobAsk{{Check: "nope"}, {Check: "far"}, {Check: "unit", Argv: []string{"true"}}, {Check: "unit", TimeoutSeconds: maxCheckTimeout + 1}, {Check: "unit", TimeoutSeconds: -1}, {Check: "unit", Stop: true}} {
				if _, err := e.AskJob(t.Context(), a.Attempt.SessionID, ask); !errors.Is(err, ErrInvalid) {
					t.Errorf("%+v: %v", ask, err)
				}
			}
			stopRun(t, e, run.ID)
		})
	}
}

// Two agents' jobs take their turns, and the one that waits says so, to its
// agent, on its task and in the bar.
func TestJobsWaitInTheLine(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"), work("docs", "writer"))))
	a, b := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning), waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	gate := filepath.Join(t.TempDir(), "gate")
	t.Cleanup(func() { open(t, gate) })
	leaveJob(t, e, a, shell(gated(gate)))
	waitTaskWhere(t, e, run.ID, "build", "its job at work", func(ts TaskState) bool { return ts.Attempt.Turn != nil && !ts.Attempt.Turn.Waits })
	leaveJob(t, e, b, shell("echo second"))
	if got := waitTaskWhere(t, e, run.ID, "docs", "its job in the line", func(ts TaskState) bool { return ts.Attempt.Turn != nil && ts.Attempt.Turn.Waits }); got.Attempt.Turn.What != "sh -c 'echo second'" {
		t.Fatalf("its turn: %+v", got.Attempt.Turn)
	}
	if j := leaveJob(t, e, b, JobAsk{}); j.State != JobWaits {
		t.Fatalf("the agent is told %+v", j)
	}
	if r := e.room(sysres.Numbers{}); r.Waiting != 1 || len(r.Line) != 2 || r.Line[0].Task != "build" || r.Line[0].Waits || r.Line[1].Task != "docs" || !r.Line[1].Waits {
		t.Fatalf("the pages are told %+v", r.Line)
	}
	open(t, gate)
	if j := askJob(t, e, b, JobAsk{}); *j.Exit != 0 || j.Tail != "second\n" {
		t.Fatalf("the second: %+v", j)
	}
	waitTaskWhere(t, e, run.ID, "docs", "out of the line", func(ts TaskState) bool { return ts.Attempt.Turn == nil })
	stopRun(t, e, run.ID)
}

// A result's check waits behind another agent's job, and its task says so, not
// the job that its own agent left behind.
func TestACheckWaitsInTheLine(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	docs := work("docs", "writer")
	docs.Checks = []Check{shStep("unit", "echo ok")}
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"), docs)))
	a, b := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning), waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	gate := filepath.Join(t.TempDir(), "gate")
	t.Cleanup(func() { open(t, gate) })
	leaveJob(t, e, a, shell(gated(gate)))
	waitTaskWhere(t, e, run.ID, "build", "its job at work", func(ts TaskState) bool { return ts.Attempt.Turn != nil && !ts.Attempt.Turn.Waits })
	leaveJob(t, e, b, shell("echo never"))
	commitResult(t, e, b, "docs.txt", "yes\n", "written")
	waitTaskWhere(t, e, run.ID, "docs", "its check in the line", func(ts TaskState) bool {
		return ts.State == ledger.TaskVerifying && ts.Attempt.Turn != nil && ts.Attempt.Turn.Waits && ts.Attempt.Turn.What == "sh -c 'echo ok'"
	})
	if row := l.rowWhen(t, run.ID, "docs", 1, "job", 1, func(c ledger.CheckRow) bool { return c.State == ledger.CheckInterrupted }); row.PID != 0 {
		t.Errorf("its agent's job ran: %+v", row)
	}
	open(t, gate)
	waitTask(t, e, run.ID, "docs", ledger.TaskSucceeded, 1)
	stopRun(t, e, run.ID)
}

// The log is written within the agent's folder alone, wherever its .conductor
// leads by then.
func TestAJobsLogStaysInTheFolder(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	out := t.TempDir()
	j := askJob(t, e, a, shell(`rm -r .conductor && ln -s "`+out+`" .conductor && echo ok`))
	if j.Log != "" || *j.Exit != 0 || j.Tail != "ok\n" {
		t.Errorf("the job: %+v", j)
	}
	if left, err := os.ReadDir(out); err != nil || len(left) != 0 {
		t.Errorf("written outside the folder: %v %v", left, err)
	}
	stopRun(t, e, run.ID)
}
