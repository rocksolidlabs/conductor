package crew

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
			// Its turn may end in the very moment in which the line is typed.
			e.tried = func(string, bool) { reportDone(e, a.Attempt.SessionID) }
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
			leaveJob(t, e, a, JobAsk{}) // asks again, and is interrupted again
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

// A line held back by a question as its agent asks for the job is not queued
// again, and one of an earlier job is not typed once there is another.
func TestALineHeldBackMeanwhileIsNotTyped(t *testing.T) {
	dir := newRepo(t)
	e, fl, _ := managedEngine(t)
	held, goOn := make(chan struct{}, 1), make(chan struct{})
	e.tried = func(_ string, typed bool) {
		select {
		case held <- struct{}{}:
			<-goOn
		default:
		}
	}
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
	a, l, p := attemptOn(t, e, fl, run.ID, "build")
	v, _ := e.bySession.Load(a.Attempt.SessionID)
	m := v.(sessionMember).m
	l.SetAttention(session.AttentionNeedsInput, "Which one?", session.SourceAPI)
	leaveJob(t, e, a, shell("echo first"))
	select {
	case <-held:
	case <-time.After(10 * time.Second):
		t.Fatal("its line was not tried")
	}
	if j := askJob(t, e, a, JobAsk{}); *j.Exit != 0 {
		t.Fatalf("the job: %+v", j)
	}
	close(goOn)
	waitFake(t, "nothing left to type", func() bool { return !m.delivering.Load() })

	leaveJob(t, e, a, shell("echo second"))
	waitFake(t, "the second one's line queued", m.delivering.Load)
	leaveJob(t, e, a, shell("echo third"))
	waitFake(t, "the third one's line alone", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return len(m.handoffs) == 1 && strings.Contains(m.handoffs[0].text, "echo third")
	})
	l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
	lineWith(t, p, "echo third")
	if got, ok := readSubmission(p, 300*time.Millisecond); ok {
		t.Fatalf("typed more: %q", got)
	}
	stopRun(t, e, run.ID)
}

// A line that waits for its turn in the session, behind a person's, is not typed
// any more once its agent read what it says. One that stands in the prompt by then
// gets its Enter.
func TestALineThatWaitsIsNotTypedOnceItIsKnown(t *testing.T) {
	dir := newRepo(t)
	e, fl, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
	a, l, p := attemptOn(t, e, fl, run.ID, "build")
	v, _ := e.bySession.Load(a.Attempt.SessionID)
	m := v.(sessionMember).m
	began, goOn, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := l.Submit(context.Background(), session.Submission{Text: "a person's line", ByName: "Ada", BeforeEnter: func() { close(began); <-goOn }})
		done <- err
	}()
	<-began
	leaveJob(t, e, a, shell("echo first"))
	waitFake(t, "its line with the session", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return m.delivering.Load() && len(m.handoffs) == 0
	})
	if j := askJob(t, e, a, JobAsk{}); *j.Exit != 0 {
		t.Fatalf("the job: %+v", j)
	}
	close(goOn)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	waitFake(t, "nothing left to type", func() bool { return !m.delivering.Load() })
	if got := strings.Join(typed(p), ""); !strings.Contains(got, "a person's line") || strings.Contains(got, "Conductor") {
		t.Errorf("typed: %q", got)
	}
	if n := logCount(t, e, run.ID, "handoff"); n != 0 {
		t.Errorf("the run's log says %d things of it", n)
	}

	leaveJob(t, e, a, shell("echo second"))
	if got := readWrite(t, p); !strings.Contains(got, "echo second") {
		t.Fatalf("typed: %q", got)
	}
	askJob(t, e, a, JobAsk{})
	if got := readWrite(t, p); got != "\r" {
		t.Errorf("after its text: %q", got)
	}
	stopRun(t, e, run.ID)
}

// In a chat the line is a message, sent between turns, and not sent at all once the
// agent asked in its turn.
func TestAJobWakesItsAgentInAChat(t *testing.T) {
	dir := newRepo(t)
	e, fl, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(chatCrew(dir, work("build", "lead"))))
	fp, _ := chatOf(t, fl, attemptName("lead", "build", 1))
	turn(t, fp, sent(t, fp, 1)[0])
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	waits := "handoff queued from Conductor to lead: lead " + chatBusyWords
	leaveJob(t, e, a, shell("echo first"))
	waitLogged(t, e, run.ID, waits, 1, 10*time.Second)
	turnEnds(t, fp, "interrupted")
	got := sent(t, fp, 2)
	if want := "Conductor: sh -c 'echo first' exited 0"; !strings.HasPrefix(got[1].Text, want) {
		t.Fatalf("after the turn: %q, want %q", got[1].Text, want)
	}
	turn(t, fp, got[1])
	waitLogged(t, e, run.ID, "handoff delivered from Conductor to lead", 1, 10*time.Second)

	leaveJob(t, e, a, shell("echo second"))
	waitLogged(t, e, run.ID, waits, 2, 10*time.Second)
	askJob(t, e, a, JobAsk{})
	turnEnds(t, fp, "done")
	if got := sent(t, fp, 3)[2].Text; !strings.Contains(got, "a done does not finish task") {
		t.Errorf("after the turn in which it asked: %q", got)
	}
	stopRun(t, e, run.ID)
}

// A job that ends while its attempt's result is looked at is told of once that is
// refused.
func TestARefusedResultLeavesItsJobToTell(t *testing.T) {
	dir := newRepo(t)
	e, fl, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
	a, _, p := attemptOn(t, e, fl, run.ID, "build")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// A submission looks at its branch first: that git waits.
	bin, marks := t.TempDir(), t.TempDir()
	looks, goOn, end := filepath.Join(marks, "looks"), filepath.Join(marks, "go-on"), filepath.Join(marks, "end")
	t.Cleanup(func() { open(t, goOn); open(t, end) })
	writeFile(t, filepath.Join(bin, "git"), "#!/bin/sh\ncase \"$*\" in *symbolic-ref*) : > '"+looks+"'; "+gated(goOn)+";; esac\nexec '"+git+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeFile(t, filepath.Join(a.Attempt.Worktree, "left.txt"), "not committed\n")
	leaveJob(t, e, a, shell(gated(end)))
	refused := make(chan error, 1)
	go func() {
		_, err := e.SubmitResult(context.Background(), a.Attempt.SessionID, Result{Summary: "built"})
		refused <- err
	}()
	waitFake(t, "the result looked at", func() bool { _, err := os.Stat(looks); return err == nil })
	open(t, end)
	jobOver(t, e, a)
	if got, ok := readSubmission(p, 200*time.Millisecond); ok {
		t.Fatalf("typed while the result was looked at: %q", got)
	}
	open(t, goOn)
	var dirty *DirtyWorktreeError
	if err := <-refused; !errors.As(err, &dirty) {
		t.Fatalf("the result: %v", err)
	}
	lineWith(t, p, "Conductor: sh -c ")
	stopRun(t, e, run.ID)
}

// Only so many calls wait for a job at once.
func TestTheCallsThatWaitForAJobAreBounded(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"))))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	gate := filepath.Join(t.TempDir(), "gate")
	t.Cleanup(func() { open(t, gate) })
	leaveJob(t, e, a, shell(gated(gate)))
	v, _ := e.bySession.Load(a.Attempt.SessionID)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var calls sync.WaitGroup
	for range maxJobCalls {
		calls.Go(func() {
			if j, err := e.AskJob(ctx, a.Attempt.SessionID, JobAsk{}); err != nil || j.State != JobEnded {
				t.Errorf("a call that waited: %+v %v", j, err)
			}
		})
	}
	waitFake(t, "all of them waiting", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return v.(sessionMember).a.job.waits == maxJobCalls
	})
	for _, ask := range []JobAsk{{}, {Stop: true}} { // it stops all the same
		if _, err := e.AskJob(ctx, a.Attempt.SessionID, ask); !errors.Is(err, ErrInvalid) {
			t.Errorf("one more, %+v: %v", ask, err)
		}
	}
	calls.Wait()
	stopRun(t, e, run.ID)
}

// jobOver waits until the last job of a's attempt is over for the engine.
func jobOver(t *testing.T, e *Engine, a TaskState) {
	t.Helper()
	v, _ := e.bySession.Load(a.Attempt.SessionID)
	e.mu.Lock()
	j := v.(sessionMember).a.job
	e.mu.Unlock()
	waitFake(t, "its job over", func() bool { return isClosed(j.over) })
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
			jobOver(t, e, a) // its receipt is written first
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
			for _, seconds := range []int{-1, maxCheckTimeout + 1} {
				if _, err := e.AskJob(t.Context(), a.Attempt.SessionID, JobAsk{Argv: []string{"true"}, TimeoutSeconds: seconds}); err == nil || (on && !errors.Is(err, ErrInvalid)) {
					t.Errorf("for %d seconds: %v", seconds, err)
				}
			}
			_, err = e.AskJob(t.Context(), a.Attempt.SessionID, shell("true"))
			if on != (err == nil) || (!on && (!errors.Is(err, ErrJobCommand) || !strings.Contains(err.Error(), "unit, smoke, e2e"))) {
				t.Errorf("a command: %v", err)
			}
			for _, ask := range []JobAsk{{Check: "nope"}, {Check: "far"}, {Check: "unit", Argv: []string{"true"}}, {Check: "unit", TimeoutSeconds: 60}, {Check: "unit", Stop: true}} {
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

// What makes a folder ready waits for nobody: a result's checkout and the next
// attempt's worktree are set up while another agent's job has the machine.
func TestSetupWaitsForNobody(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(repoManifestCrew(dir, Manifest{Setup: []Check{shStep("prepare", "true")}},
		work("build", "lead"), work("docs", "writer"), work("index", "writer", "docs"))))
	a, b := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning), waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	gate := filepath.Join(t.TempDir(), "gate")
	t.Cleanup(func() { open(t, gate) })
	leaveJob(t, e, a, shell(gated(gate)))
	waitTaskWhere(t, e, run.ID, "build", "its job at work", func(ts TaskState) bool { return ts.Attempt.Turn != nil && !ts.Attempt.Turn.Waits })
	commitResult(t, e, b, "docs.txt", "yes\n", "written")
	waitAttempt(t, e, run.ID, "index", ledger.AttemptRunning)
	stopRun(t, e, run.ID)
}

// The checks of a result have one turn together: what waits by then waits for the
// last of them.
func TestAResultsChecksHaveOneTurn(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	gate := filepath.Join(t.TempDir(), "gate")
	t.Cleanup(func() { open(t, gate) })
	docs := work("docs", "writer")
	docs.Checks = []Check{shStep("unit", gated(gate)), shStep("e2e", "true")}
	run := launchManaged(t, e, yolo(repoManifestCrew(dir, Manifest{Verify: []Check{shStep("smoke", "true")}}, work("build", "lead"), docs)))
	a, b := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning), waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	commitResult(t, e, b, "docs.txt", "yes\n", "written")
	waitTaskWhere(t, e, run.ID, "docs", "its first check at work", func(ts TaskState) bool { return ts.Attempt.Turn != nil && !ts.Attempt.Turn.Waits })
	leaveJob(t, e, a, shell("true"))
	waitTaskWhere(t, e, run.ID, "build", "its job in the line", func(ts TaskState) bool { return ts.Attempt.Turn != nil && ts.Attempt.Turn.Waits })
	open(t, gate)
	over := func(c ledger.CheckRow) bool { return c.State == ledger.CheckFinished }
	last, next := l.rowWhen(t, run.ID, "docs", 1, "smoke", 1, over), l.rowWhen(t, run.ID, "build", 1, "job", 1, over)
	if next.ProcessStartedAt.Before(last.ProcessStartedAt) {
		t.Errorf("the job began at %s, the last check at %s", next.ProcessStartedAt, last.ProcessStartedAt)
	}
	waitTask(t, e, run.ID, "docs", ledger.TaskSucceeded, 1)
	stopRun(t, e, run.ID)
}

// What waits is measured by the folder it runs in, which is there: a result that is
// checked again has no worktree of its own.
func TestACheckWaitsInTheFolderItRunsIn(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	mark := filepath.Join(t.TempDir(), "mark")
	docs := work("docs", "writer")
	docs.Checks = []Check{markedCheck("unit", mark)}
	run := launchManaged(t, e, yolo(repoCrew(dir, work("build", "lead"), docs)))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	failed := spend(t, e, run.ID, "docs", "docs.txt")
	gate := filepath.Join(t.TempDir(), "gate")
	t.Cleanup(func() { open(t, gate) })
	leaveJob(t, e, a, shell(gated(gate)))
	waitTaskWhere(t, e, run.ID, "build", "its job at work", func(ts TaskState) bool { return ts.Attempt.Turn != nil && !ts.Attempt.Turn.Waits })
	writeFile(t, mark, "")
	if _, err := recheck(e, run.ID, "again", "docs", failed.Attempt.N, failed.Attempt.Result); err != nil {
		t.Fatal(err)
	}
	waitTaskWhere(t, e, run.ID, "docs", "its check in the line", func(ts TaskState) bool { return ts.Attempt.Turn != nil && ts.Attempt.Turn.Waits })
	if fi, err := os.Stat(e.line.nextFolder()); err != nil || !fi.IsDir() {
		t.Errorf("it waits for the disk of %q: %v", e.line.nextFolder(), err)
	}
	open(t, gate)
	waitTask(t, e, run.ID, "docs", ledger.TaskSucceeded, failed.Attempt.N+1)
	stopRun(t, e, run.ID)
}

// The comparison of a checkout after its check has a time limit, as the turn is held
// meanwhile. It is not the check's own.
func TestHowLongAComparisonMayTake(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, script string
		wait         time.Duration
		stable       bool
	}{
		{"one that hangs", "exec sleep 600", time.Second, false},
		{"one longer than its check may take", fmt.Sprintf("sleep 0.3; exec %q \"$@\"", git), defaultCheckTimeout * time.Second, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := newRepo(t)
			e, _, l := managedEngine(t)
			if e.compareWait != defaultCheckTimeout*time.Second {
				t.Fatalf("a comparison may take %s", e.compareWait)
			}
			e.compareWait = tt.wait
			docs := work("docs", "writer")
			docs.Checks = []Check{{ID: "unit", Argv: []string{"true"}, TimeoutSeconds: 1}}
			run := launchManaged(t, e, repoCrew(dir, docs))
			a := waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
			bin := t.TempDir()
			writeFile(t, filepath.Join(bin, "git"), "#!/bin/sh\n"+tt.script+"\n")
			if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
				t.Fatal(err)
			}
			e.beforeCompare = func(context.Context, string) {
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			commitResult(t, e, a, "docs.txt", "yes\n", "written")
			row := l.rowWhen(t, run.ID, "docs", 1, "unit", 1, func(c ledger.CheckRow) bool { return c.State == ledger.CheckFinished })
			if row.Exit != 0 || row.Stable != tt.stable || (row.Error == "") != tt.stable {
				t.Errorf("the check's receipt: %+v", row)
			}
			waitFake(t, "the line empty", func() bool { return len(e.line.list()) == 0 })
			stopRun(t, e, run.ID)
		})
	}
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

// The log is a new file within the agent's folder alone, whatever lies there and
// wherever its .conductor leads by then, and the tree's secret is not in it.
func TestAJobsLogStaysInTheFolder(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, yolo(repoManifestCrew(dir, webAndDB, work("build", "lead"))))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	out := t.TempDir()
	writeFile(t, filepath.Join(out, "kept"), "kept\n")
	for _, c := range []struct{ name, script, log string }{
		{"the secret", `echo "$CONDUCTOR_TREE_SECRET"`, "${CONDUCTOR_TREE_SECRET}\n"},
		{"a pipe", "rm .conductor/job.log && mkfifo .conductor/job.log && echo ok", "ok\n"},
		{"a link", `rm .conductor/job.log && ln -s "` + out + `/kept" .conductor/job.log && echo ok`, "ok\n"},
		{"a name of another file", `rm .conductor/job.log && echo mine > mine && ln mine .conductor/job.log && echo ok`, "ok\n"},
		{"its .conductor elsewhere", `rm -r .conductor && ln -s "` + out + `" .conductor && echo ok`, ""},
		{"a pipe for its .conductor", "rm .conductor && mkfifo .conductor && echo ok", ""},
	} {
		j := askJob(t, e, a, shell(c.script))
		if *j.Exit != 0 || (j.Log != "") != (c.log != "") {
			t.Fatalf("%s: %+v", c.name, j)
		}
		if b, _ := os.ReadFile(filepath.Join(a.Attempt.Worktree, jobLog)); string(b) != c.log {
			t.Errorf("%s: the log is %q", c.name, b)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(a.Attempt.Worktree, "mine")); string(b) != "mine\n" {
		t.Errorf("the other file is %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "kept")); string(b) != "kept\n" {
		t.Errorf("outside the folder: %q", b)
	}
	if left, err := os.ReadDir(out); err != nil || len(left) != 1 {
		t.Errorf("written outside the folder: %v %v", left, err)
	}
	stopRun(t, e, run.ID)
}

// A crew that works below its repository's top: its jobs run there, or nowhere.
func TestAJobStaysInTheWorktree(t *testing.T) {
	dir := newRepo(t)
	if err := os.Mkdir(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "web", "app.txt"), "app\n")
	commitAll(t, dir, "web")
	e, _, _ := managedEngine(t)
	c := yolo(repoCrew(dir, work("build", "lead")))
	c.Cwd = filepath.Join(dir, "web")
	run := launchManaged(t, e, c)
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	out := t.TempDir()
	if j := askJob(t, e, a, shell(`pwd && cd .. && mv web gone && ln -s "`+out+`" web`)); *j.Exit != 0 || j.Tail != filepath.Join(a.Attempt.Worktree, "web")+"\n" {
		t.Fatalf("the first: %+v", j)
	}
	if j := askJob(t, e, a, shell("touch here")); j.Exit != nil || !strings.Contains(j.Ended, "is a symbolic link") {
		t.Errorf("the second: %+v", j)
	}
	if left, err := os.ReadDir(out); err != nil || len(left) != 0 {
		t.Errorf("run outside the worktree: %v %v", left, err)
	}
	stopRun(t, e, run.ID)
}
