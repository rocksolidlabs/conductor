package crew

import (
	"context"
	"io"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Every program of a run counts for it, a command, a server, a terminal and a
// chat's child: seen while it runs, and its processor time, with that of what
// it waited for, once it ended. One of no run counts for none.
func TestARunsProgramsAreCounted(t *testing.T) {
	e, _ := newEngine(t)
	e.meter.add("run")
	rt := e.Metered(e.native.(meteredPipes).Runtime)
	ctx := context.Background()
	// A child of the program takes the processor for a while, then it waits.
	busy := []string{"/bin/sh", "-c", `/bin/sh -c 'i=0; while [ $i -lt 200000 ]; do i=$((i+1)); done'; echo over; read line`}
	ref, env, dir := ext.ProcessRef{Run: "run"}, []string{"PATH=/usr/bin:/bin"}, t.TempDir()
	state := func() (programs int, cpu time.Duration) {
		e.meter.of("run", func(tl *tally) { programs, cpu = len(tl.programs), tl.cpu })
		return programs, cpu
	}
	counted := func(what string, stop func()) {
		t.Helper()
		_, before := state()
		waitFake(t, what+" seen", func() bool { n, _ := state(); return n == 1 })
		stop()
		waitFake(t, what+" counted", func() bool { n, cpu := state(); return n == 0 && cpu >= before+10*time.Millisecond })
	}
	untilOver := func(read func([]byte) (int, error)) {
		t.Helper()
		for said, b := "", make([]byte, 64); len(said) < len("over"); {
			n, err := read(b)
			if said += string(b[:n]); err != nil {
				t.Fatalf("the program said %q: %v", said, err)
			}
		}
	}

	began := make(chan struct{})
	over := make(chan ext.CommandResult)
	go func() {
		over <- rt.Run(ctx, ext.CommandSpec{Argv: []string{"/bin/sh", "-c", busy[2][:len(busy[2])-len("; read line")]}, Dir: dir, Env: env, Timeout: time.Minute, Ref: ref,
			Started: func(ext.ProcessInfo) { close(began) }})
	}()
	<-began
	counted("a command", func() {
		if res := <-over; res.Exit != 0 || res.CPU == 0 {
			t.Errorf("the command: %+v", res)
		}
	})

	term, err := rt.StartTerminal(ctx, ext.TerminalSpec{Argv: busy, Dir: dir, Env: env, Ref: ref})
	if err != nil {
		t.Fatal(err)
	}
	counted("a terminal", func() {
		untilOver(term.Read)
		_, _ = term.Write([]byte("\n"))
		go func() { _, _ = io.Copy(io.Discard, term) }() // macOS ends it once all it said is read
	})

	pipes, err := rt.(ext.PipeStarter).StartPipes(ctx, ext.PipeSpec{Argv: busy, Dir: dir, Env: env, Ref: ref})
	if err != nil {
		t.Fatal(err)
	}
	counted("a child with pipes", func() {
		untilOver(pipes.Stdout().Read)
		_ = pipes.Stdin().Close()
	})

	svc, err := rt.Serve(ctx, ext.CommandSpec{Argv: []string{"/bin/sh", "-c", busy[2][:len(busy[2])-len("read line")] + "touch up; sleep 60"}, Dir: dir, Env: env, Ref: ref})
	if err != nil {
		t.Fatal(err)
	}
	counted("a server", func() {
		waitFake(t, "the server up", func() bool { return isThere(dir + "/up") })
		_ = svc.Stop(ctx)
	})

	_, before := state()
	rt.Run(ctx, ext.CommandSpec{Argv: []string{"/bin/true"}, Dir: dir, Env: env, Timeout: time.Minute})
	if n, cpu := state(); n != 0 || cpu != before {
		t.Errorf("a program of no run was counted: %d running, %v", n, cpu-before)
	}
}

// A run's tokens are what its agents' own records say once each session ended:
// what its conversation used before is another session's. A session without a
// record says that it is not counted. The run's own record keeps them: each
// count is a change that the server saves (Journal).
func TestARunsTokens(t *testing.T) {
	e, fl, _ := managedEngine(t)
	rs, _ := newRecords(t)
	e.RecordEnds(rs, func(runID string, err error) { t.Errorf("%s: %v", runID, err) }, nil)
	var changes atomic.Int64
	e.OnRunChange = func(string) { changes.Add(1) }
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead"), work("side", "other"), work("more", "third"), work("last", "fourth")))
	var sum Took
	var last *session.Local
	for _, c := range []struct {
		task, conversation string
		in, out            int64
		known              bool
		want               Took
	}{
		{"build", "first", 1000, 50, true, Took{TokensIn: 1000, TokensOut: 50}},
		{"side", "second", 500, 10, true, Took{TokensIn: 1500, TokensOut: 60}},
		{"more", "third", 200, 5, true, Took{TokensIn: 1700, TokensOut: 65}},
		{"last", "fourth", 0, 0, false, Took{TokensIn: 1700, TokensOut: 65, Uncounted: 1}},
	} {
		l, p := fl.attemptSession(t, waitAttempt(t, e, run.ID, c.task, ledger.AttemptRunning))
		last = l
		if c.known {
			fl.uses(c.conversation, l.Info().CreatedAt.Add(-time.Hour), 9000, 900)
			fl.uses(c.conversation, time.Now(), c.in, c.out)
		}
		l.SetAgentSession(session.AgentSession{ID: c.conversation, Resumable: true, Source: session.AgentSessionHook})
		p.End(0)
		waitFake(t, c.task+" counted", func() bool {
			if r, _ := e.Get(run.ID); r.Took != nil {
				sum = *r.Took
			}
			return sum == c.want
		})
	}
	// A report that comes after the session ended counts it after all.
	fl.uses("late", last.Info().CreatedAt, 300, 7)
	last.SetAgentSession(session.AgentSession{ID: "late", Resumable: true, Source: session.AgentSessionHook})
	waitFake(t, "the one reported late counted", func() bool {
		sum = *theRun(t, e, run.ID).Took
		return sum == Took{TokensIn: 2000, TokensOut: 72}
	})
	before := changes.Load()
	e.measure(t.Context(), run.ID, filepath.Join(run.Cwd, worktreesDir, run.ID), true, time.Now())
	if changes.Load() == before {
		t.Error("nobody is told of the folders that were measured as the run ended")
	}
	e.Journal(run.ID)
	if !e.WaitRecorded(t.Context()) {
		t.Fatal("the record was not written")
	}
	kept, ok, err := rs.Get(run.ID)
	if err != nil || !ok || kept.Took == nil || kept.Took.DiskBytes == 0 {
		t.Fatalf("the run's record: %+v, %v, %v", kept.Took, ok, err)
	}
	if kept.Took.DiskBytes = 0; *kept.Took != sum {
		t.Errorf("the record keeps %+v, want %+v", *kept.Took, sum)
	}
}

// An agent's record may be large: it is read once for each session that ended,
// whatever else of the session changes, and one record at a time.
func TestAnAgentsRecordIsReadOnce(t *testing.T) {
	e, fl, _ := managedEngine(t)
	var tasks []Task
	for _, name := range []string{"a", "b", "c", "d"} {
		tasks = append(tasks, work(name, "lead-"+name))
	}
	run := launchManaged(t, e, repoCrew(newRepo(t), tasks...))
	var ended []*session.Local
	var ends []func()
	for i, task := range tasks {
		l, p := fl.attemptSession(t, waitAttempt(t, e, run.ID, task.ID, ledger.AttemptRunning))
		id := "talk-" + strconv.Itoa(i)
		fl.uses(id, time.Now(), 100, 1)
		l.SetAgentSession(session.AgentSession{ID: id, Resumable: true, Source: session.AgentSessionHook})
		ended, ends = append(ended, l), append(ends, func() { p.End(0) })
	}
	for _, end := range ends {
		end()
	}
	waitFake(t, "all four counted", func() bool {
		took := theRun(t, e, run.ID).Took
		return took != nil && *took == Took{TokensIn: 400, TokensOut: 4}
	})
	for i := range 5 {
		for _, l := range ended {
			l.Rename("name " + strconv.Itoa(i))
		}
	}
	// One more, asked for after them all, is counted after them all.
	ended[0].SetAgentSession(session.AgentSession{ID: "talk-1", Resumable: true, Source: session.AgentSessionHook})
	waitFake(t, "the one reported late read", func() bool {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		return fl.counted >= 5 && fl.counting == 0
	})
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if fl.counted != 5 || fl.together != 1 {
		t.Errorf("the records were read %d times for four sessions and one report, %d at once", fl.counted, fl.together)
	}
}

// A conversation that goes on in a second run, and then in the first again, is
// counted once: each run has what was used while it was in it.
func TestAConversationOfTwoRunsIsCountedOnce(t *testing.T) {
	e, fl := readyEngine(t)
	talk := func(run string, in, out int64) {
		t.Helper()
		waitStatus(t, e, run, "lead", MemberRunning, 10*time.Second)
		l, p := fl.member("lead")
		l.SetAgentSession(session.AgentSession{ID: "talk", Resumable: true, Source: session.AgentSessionHook})
		fl.uses("talk", time.Now(), in, out)
		p.End(0)
		waitStatus(t, e, run, "lead", MemberEnded, 5*time.Second)
	}
	took := func(run string, in, out int64) {
		t.Helper()
		waitFake(t, run+" counted", func() bool {
			r, _ := e.Get(run)
			return r.Took != nil && *r.Took == Took{TokensIn: in, TokensOut: out}
		})
	}
	first, err := e.Launch(t.Context(), testCrew(immediate("lead", "lead it")))
	if err != nil {
		t.Fatal(err)
	}
	talk(first.ID, 100, 10)
	took(first.ID, 100, 10)
	second, err := e.ResumeRun(t.Context(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	talk(second.ID, 50, 5)
	took(second.ID, 50, 5)
	if _, err := e.ResumeMember(t.Context(), first.ID, "lead", "talk"); err != nil {
		t.Fatal(err)
	}
	talk(first.ID, 20, 2)
	took(first.ID, 120, 12)
	took(second.ID, 50, 5)
}

// A conversation that goes on in a new session before the record of the last one
// was read is counted once: each session has what was used while it ran.
func TestAConversationThatGoesOnBeforeItWasReadIsCountedOnce(t *testing.T) {
	e, fl := readyEngine(t)
	fl.reading = make(chan struct{})
	run, err := e.Launch(t.Context(), testCrew(immediate("lead", "lead it")))
	if err != nil {
		t.Fatal(err)
	}
	for i, used := range []int64{100, 50} {
		if i > 0 {
			if _, err := e.ResumeMember(t.Context(), run.ID, "lead", "talk"); err != nil {
				t.Fatal(err)
			}
		}
		waitStatus(t, e, run.ID, "lead", MemberRunning, 10*time.Second)
		l, p := fl.member("lead")
		l.SetAgentSession(session.AgentSession{ID: "talk", Resumable: true, Source: session.AgentSessionHook})
		fl.uses("talk", time.Now(), used, used/10)
		p.End(0)
		waitStatus(t, e, run.ID, "lead", MemberEnded, 5*time.Second)
	}
	close(fl.reading)
	waitFake(t, "both sessions counted", func() bool { r, _ := e.Get(run.ID); return r.Took != nil && r.Took.Uncounted == 0 })
	if got := *theRun(t, e, run.ID).Took; got != (Took{TokensIn: 150, TokensOut: 15}) {
		t.Errorf("the run took %+v", got)
	}
}

// A run that ends while its agent's record is still to be read says so in its
// own, so that a server that ends then leaves nothing out in silence.
func TestAnEndedRunsRecordNamesWhatIsNotReadYet(t *testing.T) {
	e, fl := readyEngine(t)
	rs, _ := newRecords(t)
	e.RecordEnds(rs, func(runID string, err error) { t.Errorf("%s: %v", runID, err) }, nil)
	fl.reading = make(chan struct{})
	run, err := e.Launch(t.Context(), testCrew(immediate("lead", "lead it")))
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, e, run.ID, "lead", MemberRunning, 10*time.Second)
	l, p := fl.member("lead")
	l.SetAgentSession(session.AgentSession{ID: "talk", Resumable: true, Source: session.AgentSessionHook})
	fl.uses("talk", time.Now(), 100, 10)
	p.End(0)
	var kept Run
	record := func(want Took) bool {
		kept, _, _ = rs.Get(run.ID)
		return kept.Took != nil && *kept.Took == want
	}
	waitFake(t, "the run's end recorded", func() bool { kept, _, _ = rs.Get(run.ID); return kept.State == RunFinished })
	if !record(Took{Uncounted: 1}) {
		t.Errorf("the record of a run whose tokens are not read yet: %+v", kept.Took)
	}
	close(fl.reading)
	waitFake(t, "the tokens counted", func() bool { r, _ := e.Get(run.ID); return r.Took != nil && r.Took.TokensIn == 100 })
	e.Journal(run.ID)
	if !e.WaitRecorded(t.Context()) || !record(Took{TokensIn: 100, TokensOut: 10}) {
		t.Errorf("the record once they are: %+v", kept.Took)
	}
}
