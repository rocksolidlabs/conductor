package crew

import (
	"context"
	"io"
	"path/filepath"
	"slices"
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
// one conversation that went on in another session counts once, and a session
// without a record says that it is not counted. The run's own record keeps
// them: each count is a change that the server saves (Journal).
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
		{"side", "first", 1500, 60, true, Took{TokensIn: 1500, TokensOut: 60}}, // the same conversation, longer
		{"more", "second", 200, 5, true, Took{TokensIn: 1700, TokensOut: 65}},
		{"last", "third", 0, 0, false, Took{TokensIn: 1700, TokensOut: 65, Uncounted: 1}},
	} {
		l, p := fl.attemptSession(t, waitAttempt(t, e, run.ID, c.task, ledger.AttemptRunning))
		last = l
		fl.mu.Lock()
		fl.counts[c.conversation] = [2]int64{c.in, c.out}
		if !c.known {
			delete(fl.counts, c.conversation)
		}
		fl.mu.Unlock()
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
	fl.mu.Lock()
	fl.counts["late"] = [2]int64{300, 7}
	fl.mu.Unlock()
	last.SetAgentSession(session.AgentSession{ID: "late", Resumable: true, Source: session.AgentSessionHook})
	waitFake(t, "the one reported late counted", func() bool {
		sum = *theRun(t, e, run.ID).Took
		return sum == Took{TokensIn: 2000, TokensOut: 72}
	})
	// Each record was read since the run began: what a conversation used
	// before, in another run, is that one's.
	fl.mu.Lock()
	if slices.ContainsFunc(fl.counted, func(since time.Time) bool { return !since.Equal(run.StartedAt) }) {
		t.Errorf("read since %v, and the run began at %v", fl.counted, run.StartedAt)
	}
	fl.mu.Unlock()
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
		fl.mu.Lock()
		fl.counts[id] = [2]int64{100, 1}
		fl.mu.Unlock()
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
		return len(fl.counted) >= 5 && fl.counting == 0
	})
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if len(fl.counted) != 5 || fl.together != 1 {
		t.Errorf("the records were read %d times for four sessions and one report, %d at once", len(fl.counted), fl.together)
	}
}
