package crew

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// fakeMachine is a machine whose free disk a test sets, by folder.
type fakeMachine struct {
	mu   sync.Mutex
	free map[string]uint64 // in GB; 100 for any other folder
}

func (m *fakeMachine) set(folder string, gb uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.free[folder] = gb
}

func (m *fakeMachine) read(folder string) sysres.Numbers {
	m.mu.Lock()
	defer m.mu.Unlock()
	gb, ok := m.free[folder]
	if !ok {
		gb = 100
	}
	free := gb << 30
	return sysres.Numbers{DiskFreeBytes: &free}
}

func onMachine(e *Engine) *fakeMachine {
	m := &fakeMachine{free: map[string]uint64{}}
	e.readMachine = m.read
	return m
}

func theRun(t *testing.T, e *Engine, id string) Run {
	t.Helper()
	r, ok := e.Get(id)
	if !ok {
		t.Fatalf("run %s is gone", id)
	}
	return r
}

func timesLogged(r Run, words string) (n int) {
	for _, en := range r.Log {
		if strings.Contains(en.Message, words) {
			n++
		}
	}
	return n
}

// waitWaits waits for the run to wait with words, its task not at work and its
// attempt not spent.
func waitWaits(t *testing.T, e *Engine, id, words string) Run {
	t.Helper()
	waitFake(t, "the run waits with its tasks given back: "+words, func() bool {
		r, _ := e.Get(id)
		return r.Waits == words && !slices.ContainsFunc(r.Tasks, func(ts TaskState) bool {
			return len(ts.Needs) == 0 && (ts.State != ledger.TaskReady || ts.Attempts != 0)
		})
	})
	return theRun(t, e, id)
}

// A crew that has not begun waits while the machine is low, says why, and
// begins by itself once there is room, one crew at a look, the one that has
// waited longest first. One at work goes on.
func TestTheNextCrewWaitsForRoom(t *testing.T) {
	e, fl, _ := managedEngine(t)
	m := onMachine(e)
	at := func() (string, Run) {
		dir := newRepo(t)
		return dir, launchManaged(t, e, repoCrew(dir, work("build", "lead"), work("more", "other", "build")))
	}
	busy, first := at()
	waitAttempt(t, e, first.ID, "build", ledger.AttemptRunning)
	m.set(busy, 9)

	dirs, runs := make([]string, 2), make([]Run, 2)
	for i := range runs {
		dirs[i] = newRepo(t)
		m.set(dirs[i], 9)
		runs[i] = launchManaged(t, e, repoCrew(dirs[i], work("build", "lead"), work("side", "other")))
		waitWaits(t, e, runs[i].ID, "9 GB of disk free, less than 10 GB")
	}
	launched := fl.launches()
	m.set(dirs[0], 8)
	e.beginNext()
	r := waitWaits(t, e, runs[0].ID, "8 GB of disk free, less than 10 GB")
	if timesLogged(r, waitsWords) != 1 {
		t.Errorf("the run's log says it waits more than once: %+v", r.Log)
	}
	if n := fl.launches(); n != launched {
		t.Fatalf("%d sessions started while the crews wait", n-launched)
	}

	// The crew at work goes on, whatever the machine has left.
	a := taskOf(t, e, first.ID, "build")
	writeFile(t, filepath.Join(a.Attempt.Worktree, "built.txt"), "yes\n")
	commitAll(t, a.Attempt.Worktree, "built")
	submit(t, e, a.Attempt.SessionID, Result{Summary: "built"})
	waitAttempt(t, e, first.ID, "more", ledger.AttemptRunning)

	m.set(dirs[0], 50)
	m.set(dirs[1], 50)
	e.beginNext()
	waitAttempt(t, e, runs[0].ID, "build", ledger.AttemptRunning)
	waitAttempt(t, e, runs[0].ID, "side", ledger.AttemptRunning)
	if r := theRun(t, e, runs[0].ID); r.Waits != "" || timesLogged(r, "there is room again") != 1 {
		t.Errorf("the run that began: waits %q, log %+v", r.Waits, r.Log)
	}
	waitWaits(t, e, runs[1].ID, "9 GB of disk free, less than 10 GB")
	e.beginNext()
	waitAttempt(t, e, runs[1].ID, "build", ledger.AttemptRunning)
}

// Two tasks of a crew start at once, one finds the machine low and the other, a
// moment later, room: the crew has begun, and both go on.
func TestACrewThatBeganWaitsNoMore(t *testing.T) {
	e, _, _ := managedEngine(t)
	var reads atomic.Int64
	little, much := uint64(1<<30), uint64(100<<30)
	e.readMachine = func(string) sysres.Numbers {
		if reads.Add(1) == 1 {
			return sysres.Numbers{DiskFreeBytes: &little}
		}
		boxUntil(roomWait/2, func() bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.order[0].waits != ""
		})
		return sysres.Numbers{DiskFreeBytes: &much}
	}
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead"), work("side", "other")))
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	waitAttempt(t, e, run.ID, "side", ledger.AttemptRunning)
	if r := theRun(t, e, run.ID); r.Waits != "" {
		t.Errorf("a crew at work still waits: %s", r.Waits)
	}
}

// A crew that somebody paused while it waits holds up no other: it begins once
// it is resumed.
func TestAPausedCrewThatWaitsHoldsUpNoOther(t *testing.T) {
	e, _, _ := managedEngine(t)
	m := onMachine(e)
	dirs, runs := make([]string, 2), make([]Run, 2)
	for i := range runs {
		dirs[i] = newRepo(t)
		m.set(dirs[i], 9)
		runs[i] = launchManaged(t, e, repoCrew(dirs[i], work("build", "lead")))
		waitWaits(t, e, runs[i].ID, "9 GB of disk free, less than 10 GB")
	}
	pause := func(on bool) {
		t.Helper()
		if err := e.PauseRun(t.Context(), runs[0].ID, on); err != nil {
			t.Fatal(err)
		}
	}
	pause(true)
	m.set(dirs[0], 50)
	m.set(dirs[1], 50)
	e.beginNext()
	waitAttempt(t, e, runs[1].ID, "build", ledger.AttemptRunning)
	waitWaits(t, e, runs[0].ID, "9 GB of disk free, less than 10 GB")
	pause(false)
	e.beginNext()
	waitAttempt(t, e, runs[0].ID, "build", ledger.AttemptRunning)
}

// A crew without tasks waits as well, and its members start once there is
// room. A crew that waits can be stopped.
func TestACrewWithoutTasksWaitsForRoom(t *testing.T) {
	e, fl := readyEngine(t)
	m := onMachine(e)
	c := testCrew(immediate("lead", "lead it"), immediate("second", "help"))
	m.set(c.Cwd, 1)
	r, err := e.Launch(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if r.Waits == "" || r.Members[0].Status != MemberPending || fl.launches() != 0 {
		t.Fatalf("launched on a low machine: %+v", r)
	}
	if got := e.room(e.machine(c.Cwd)); len(got.Crews) != 1 || got.Crews[0].Run != r.ID {
		t.Errorf("a crew that waits is not among the crews, and may be forgotten: %+v", got.Crews)
	}
	m.set(c.Cwd, 50)
	e.beginNext()
	waitFake(t, "both members run", func() bool {
		r, _ := e.Get(r.ID)
		return r.Waits == "" && !slices.ContainsFunc(r.Members, func(m MemberState) bool { return m.Status != MemberRunning })
	})

	m.set(c.Cwd, 1)
	r, err = e.Launch(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Stop(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	m.set(c.Cwd, 50)
	e.beginNext()
	if r := theRun(t, e, r.ID); r.State != RunStopped || r.Waits != "" || r.Members[0].Status != MemberPending {
		t.Errorf("a stopped run began, or still waits: %+v", r)
	}
}

// Nobody starts a member of a crew that waits, and one added to it waits with
// it. Once it began, a member starts by hand whatever the machine has left.
func TestNoMemberOfACrewThatWaitsStartsByHand(t *testing.T) {
	e, fl := readyEngine(t)
	m := onMachine(e)
	c := testCrew(immediate("lead", "lead it"), manual("later", "help"))
	m.set(c.Cwd, 1)
	r, err := e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lead", "later"} {
		if err := e.StartMember(t.Context(), r.ID, name); !errors.Is(err, ErrNoRoom) || !strings.Contains(err.Error(), "1 GB of disk free") {
			t.Errorf("%s started by hand: %v", name, err)
		}
	}
	if err := e.AddMember(t.Context(), r.ID, immediate("third", "join")); err != nil {
		t.Fatal(err)
	}
	if fl.launches() != 0 || theRun(t, e, r.ID).Waits == "" {
		t.Fatalf("something started while the crew waits: %v", fl.launched())
	}
	m.set(c.Cwd, 50)
	e.beginNext()
	waitFake(t, "those that start immediately run", func() bool { return fl.launches() == 2 })
	m.set(c.Cwd, 1)
	if err := e.StartMember(t.Context(), r.ID, "later"); err != nil {
		t.Errorf("a member of a crew that began: %v", err)
	}
}

// Nothing of a crew starts while the machine is looked at for the first time,
// not by hand and not because it joined: what the look finds decides.
func TestNothingStartsDuringTheFirstLook(t *testing.T) {
	e, fl := readyEngine(t)
	for _, free := range []uint64{1 << 30, 50 << 30} {
		before := fl.launches()
		var once sync.Once
		e.readMachine = func(string) sysres.Numbers {
			once.Do(func() {
				e.mu.Lock()
				id := e.order[len(e.order)-1].id
				e.mu.Unlock()
				if err := e.StartMember(t.Context(), id, "later"); !errors.Is(err, ErrNoRoom) {
					t.Errorf("started by hand during the first look: %v", err)
				}
				if err := e.AddMember(t.Context(), id, immediate("third", "join")); err != nil {
					t.Error(err)
				}
				if n := fl.launches() - before; n != 0 {
					t.Errorf("%d sessions started during the first look", n)
				}
			})
			return sysres.Numbers{DiskFreeBytes: &free}
		}
		r, err := e.Launch(t.Context(), testCrew(immediate("lead", "lead it"), manual("later", "help")))
		if err != nil {
			t.Fatal(err)
		}
		want := map[bool]int{true: 2}[free > 10<<30]
		if waits := r.Waits != ""; waits != (want == 0) || fl.launches()-before != want {
			t.Errorf("with %d GB free: waits %q, %d sessions started, want %d", free>>30, r.Waits, fl.launches()-before, want)
		}
	}
}

// A crew with tasks that somebody pauses as its first attempt looks at the
// machine does not begin: it looks again once it goes on.
func TestACrewPausedAsItLooksDoesNotBegin(t *testing.T) {
	e, fl, _ := managedEngine(t)
	m := onMachine(e)
	var once sync.Once
	e.readMachine = func(folder string) sysres.Numbers {
		once.Do(func() {
			e.mu.Lock()
			id := e.order[0].id
			e.mu.Unlock()
			if err := e.PauseRun(t.Context(), id, true); err != nil {
				t.Error(err)
			}
		})
		return m.read(folder)
	}
	dir := newRepo(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	waitTaskWhere(t, e, run.ID, "build", "given back", func(ts TaskState) bool { return ts.State == ledger.TaskReady && ts.Attempts == 0 && ts.Reason != "" })
	if r := theRun(t, e, run.ID); !r.Paused || r.Waits != "" || fl.launches() != 0 {
		t.Fatalf("paused %v, waits %q, %d sessions started", r.Paused, r.Waits, fl.launches())
	}
	m.set(dir, 9)
	if err := e.PauseRun(t.Context(), run.ID, false); err != nil {
		t.Fatal(err)
	}
	waitWaits(t, e, run.ID, "9 GB of disk free, less than 10 GB")
	m.set(dir, 50)
	e.beginNext()
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
}

// An attempt that was cancelled while its run looked at the machine never had a
// place: the run had not begun, and its continuation waits as it did.
func TestACancelledLookIsNoBeginning(t *testing.T) {
	e, fl, _ := managedEngine(t)
	low := uint64(9 << 30)
	both := make(chan struct{})
	var looks atomic.Int64
	e.readMachine = func(string) sysres.Numbers {
		switch looks.Add(1) {
		case 1:
			<-both
		case 2:
			e.mu.Lock()
			id := e.order[0].id
			e.mu.Unlock()
			if err := e.CancelTask(t.Context(), id, "side"); err != nil {
				t.Error(err)
			}
			close(both)
		}
		return sysres.Numbers{DiskFreeBytes: &low}
	}
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead"), work("side", "other")))
	given := func(ts TaskState) bool { return ts.State == ledger.TaskReady && ts.Attempts == 0 && ts.Reason != "" }
	waitTaskWhere(t, e, run.ID, "build", "given back", given)
	if ts := taskOf(t, e, run.ID, "side"); ts.State != ledger.TaskCancelled || ts.Attempts != 1 {
		t.Fatalf("the task that was cancelled during the look: %+v", ts)
	}
	stopRun(t, e, run.ID)
	next, err := e.ContinueRun(t.Context(), run.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	waitTaskWhere(t, e, next.ID, "build", "given back in the continuation", given)
	if r := theRun(t, e, next.ID); r.Waits == "" || fl.launches() != 0 {
		t.Errorf("the continuation waits %q, %d sessions started", r.Waits, fl.launches())
	}
}

// A run begins with the attempt that gets a worktree, and with nothing before it:
// not with one cancelled or stopped while the machine was looked at, and not with
// one the ledger refused. The run looks again at its next attempt.
func TestARunBeginsWithItsAttemptsWorktree(t *testing.T) {
	ask := func(t *testing.T, e *Engine, m *fakeMachine, dir, id string, again func() error) {
		t.Helper()
		m.set(dir, 9)
		if err := again(); err != nil {
			t.Fatal(err)
		}
		waitTaskWhere(t, e, id, "build", "given back", func(ts TaskState) bool { return ts.State == ledger.TaskReady && ts.Reason == waitsWords })
		if r := theRun(t, e, id); r.Waits != "9 GB of disk free, less than 10 GB" {
			t.Errorf("the run waits %q", r.Waits)
		}
	}
	// during has act done while the run first looks at the machine, which has room.
	during := func(e *Engine, act func(r *run)) *fakeMachine {
		m := onMachine(e)
		var once sync.Once
		e.readMachine = func(folder string) sysres.Numbers {
			once.Do(func() {
				e.mu.Lock()
				r := e.order[0]
				e.mu.Unlock()
				act(r)
			})
			return m.read(folder)
		}
		return m
	}
	t.Run("cancelled", func(t *testing.T) {
		e, fl, _ := managedEngine(t)
		m := during(e, func(r *run) {
			if err := e.CancelTask(t.Context(), r.id, "build"); err != nil {
				t.Error(err)
			}
		})
		dir := newRepo(t)
		run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), work("side", "other", "build")))
		waitTaskWhere(t, e, run.ID, "build", "cancelled", func(ts TaskState) bool { return ts.State == ledger.TaskCancelled })
		e.mu.Lock()
		r := e.runs[run.ID]
		e.mu.Unlock()
		r.starts.Wait() // its dispatch is over
		ask(t, e, m, dir, run.ID, func() error { return e.RetryTask(t.Context(), run.ID, "build") })
		if n := fl.launches(); n != 0 {
			t.Errorf("%d sessions started", n)
		}
	})
	// A cancel the ledger could not take yet is still one: the attempt is written
	// as cancelled, and counted, by the next change it takes.
	t.Run("cancelled, and the ledger refused", func(t *testing.T) {
		e, _, l := managedEngine(t)
		during(e, func(r *run) {
			l.mu.Lock()
			l.failOn, l.failTimes = "task.cancelled", 3 // the cancel, its pause and the attempt's own change
			l.mu.Unlock()
			if err := e.CancelTask(t.Context(), r.id, "build"); err == nil {
				t.Error("the ledger took the cancel")
			}
		})
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
		var row ledger.AttemptRow
		var task ledger.TaskRow
		waitFake(t, "the cancel in the ledger", func() bool {
			l.mu.Lock()
			defer l.mu.Unlock()
			row, task = l.attempts[run.ID+"/build/1"], l.tasks[run.ID+"/build"]
			return task.State == ledger.TaskCancelled
		})
		if row.State != ledger.AttemptCancelled || task.Attempts != 1 {
			t.Errorf("the ledger has the attempt %q and counts %d", row.State, task.Attempts)
		}
	})
	stoppedAs := func(t *testing.T, writes bool) {
		e, fl, l := managedEngine(t)
		stopped := make(chan error, 1)
		stop := func(r *run) {
			go func() { stopped <- e.Stop(context.Background(), r.id) }()
			<-r.ctx.Done()
		}
		m := onMachine(e)
		if writes {
			l.blockOn, l.blocked, l.release = "attempt.reserved", make(chan struct{}, 1), make(chan struct{})
		} else {
			m = during(e, stop)
		}
		dir := newRepo(t)
		run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
		if writes {
			<-l.blocked
			e.mu.Lock()
			r := e.runs[run.ID]
			e.mu.Unlock()
			stop(r)
			close(l.release)
		}
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		if ts := taskOf(t, e, run.ID, "build"); ts.State != ledger.TaskReady || ts.Attempts != 0 {
			t.Errorf("the stop spent an attempt: %+v", ts)
		}
		m.set(dir, 9)
		next, err := e.ContinueRun(t.Context(), run.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		waitWaits(t, e, next.ID, "9 GB of disk free, less than 10 GB")
		if n := fl.launches(); n != 0 {
			t.Errorf("%d sessions started", n)
		}
	}
	t.Run("stopped as it looks", func(t *testing.T) { stoppedAs(t, false) })
	t.Run("stopped as it is written", func(t *testing.T) { stoppedAs(t, true) })
	// A beginning is one once it is written: a second task looks for itself while
	// the first one's is under way, and waits when that is refused.
	t.Run("not written yet", func(t *testing.T) {
		e, fl, l := managedEngine(t)
		m := onMachine(e)
		var looks atomic.Int64
		e.readMachine = func(folder string) sysres.Numbers {
			defer looks.Add(1)
			return m.read(folder)
		}
		place := make(chan struct{})
		fl.reserveHold = place
		l.blockOn, l.failOn, l.failOnce = "attempt.reserved", "attempt.reserved", true
		l.blocked, l.release = make(chan struct{}, 1), make(chan struct{})
		dir := newRepo(t)
		run := launchManaged(t, e, repoCrew(dir, work("build", "lead"), work("side", "other")))
		place <- struct{}{}
		<-l.blocked
		m.set(dir, 9)
		place <- struct{}{}
		waitFake(t, "a second look at the machine", func() bool { return looks.Load() == 2 })
		close(l.release)
		close(place)
		waitFake(t, "the run paused", func() bool { r, _ := e.Get(run.ID); return r.Paused })
		if err := e.PauseRun(t.Context(), run.ID, false); err != nil {
			t.Fatal(err)
		}
		waitWaits(t, e, run.ID, "9 GB of disk free, less than 10 GB")
		if n := fl.launches(); n != 0 {
			t.Errorf("%d sessions started", n)
		}
	})
	t.Run("refused", func(t *testing.T) {
		e, fl, l := managedEngine(t)
		m := onMachine(e)
		l.failOn, l.failOnce = "attempt.reserved", true
		dir := newRepo(t)
		run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
		waitFake(t, "the run paused", func() bool { r, _ := e.Get(run.ID); return r.Paused })
		ask(t, e, m, dir, run.ID, func() error { return e.PauseRun(t.Context(), run.ID, false) })
		if n := fl.launches(); n != 0 {
			t.Errorf("%d sessions started", n)
		}
	})
}

// A pause before a run's first attempt has its place holds it, also in a run that
// waits for no room.
func TestAPauseHoldsAFirstAttemptWithoutAWorktree(t *testing.T) {
	e, fl, _ := managedEngine(t)
	e.SetWaitForRoom(false)
	hold := make(chan struct{})
	fl.reserveHold = hold
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	waitAttempt(t, e, run.ID, "build", ledger.AttemptReserved)
	if err := e.PauseRun(t.Context(), run.ID, true); err != nil {
		t.Fatal(err)
	}
	close(hold)
	waitTaskWhere(t, e, run.ID, "build", "given back", func(ts TaskState) bool { return ts.State == ledger.TaskReady && ts.Attempts == 0 && ts.Reason != "" })
	if n := fl.launches(); n != 0 {
		t.Errorf("%d sessions started in a paused run", n)
	}
	if err := e.PauseRun(t.Context(), run.ID, false); err != nil {
		t.Fatal(err)
	}
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
}

// A crew that stopped before it began, and is continued, waits as it did; one
// that had begun goes on.
func TestAContinuedCrewWaitsUnlessItHadBegun(t *testing.T) {
	e, fl, _ := managedEngine(t)
	m := onMachine(e)
	continued := func(free uint64) *Run {
		t.Helper()
		dir := newRepo(t)
		m.set(dir, free)
		run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
		if free < 10 {
			waitWaits(t, e, run.ID, "9 GB of disk free, less than 10 GB")
		} else {
			waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
		}
		stopRun(t, e, run.ID)
		m.set(dir, 9)
		next, err := e.ContinueRun(t.Context(), run.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	next := continued(9)
	waitWaits(t, e, next.ID, "9 GB of disk free, less than 10 GB")
	next = continued(50)
	waitTaskWhere(t, e, next.ID, "build", "at its second attempt", func(ts TaskState) bool {
		return ts.Attempt != nil && ts.Attempt.N == 2 && ts.Attempt.State == ledger.AttemptRunning
	})

	// The same without tasks: no conversation continues where none began.
	c := testCrew(immediate("lead", "lead it"))
	for _, began := range []bool{false, true} {
		m.set(c.Cwd, map[bool]uint64{false: 1, true: 50}[began])
		r, err := e.Launch(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		if began {
			waitFake(t, "the lead runs", func() bool { return theRun(t, e, r.ID).Members[0].Status == MemberRunning })
			l, _ := fl.lookup(theRun(t, e, r.ID).Members[0].SessionID)
			l.SetAgentSession(session.AgentSession{ID: "talk", Resumable: true, Source: session.AgentSessionHook})
		}
		if err := e.Stop(t.Context(), r.ID); err != nil {
			t.Fatal(err)
		}
		m.set(c.Cwd, 1)
		if r, err = e.ResumeRun(t.Context(), r.ID); err != nil {
			t.Fatal(err)
		}
		if waits := r.Waits != ""; waits == began {
			t.Errorf("resumed, having begun %v: waits %q, %s is %s", began, r.Waits, r.Members[0].Name, r.Members[0].Status)
		}
	}
}

// What became of a crew while the machine was looked at counts: one stopped,
// cancelled or paused meanwhile neither begins nor waits for what was seen.
func TestALookAtTheMachineIsHeldToWhatTheCrewIsThen(t *testing.T) {
	e, _, _ := managedEngine(t)
	low, much := uint64(9<<30), uint64(50<<30)
	for _, c := range []struct {
		what  string
		free  *uint64 // what the look finds
		do    func(id string) error
		waits string
	}{
		{"stopped", &low, func(id string) error { return e.Stop(t.Context(), id) }, ""},
		{"cancelled", &low, func(id string) error { return e.CancelTask(t.Context(), id, "build") }, ""},
		{"paused", &much, func(id string) error { return e.PauseRun(t.Context(), id, true) }, "9 GB of disk free, less than 10 GB"},
	} {
		e.readMachine = func(string) sysres.Numbers { return sysres.Numbers{DiskFreeBytes: &low} }
		run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
		waitWaits(t, e, run.ID, "9 GB of disk free, less than 10 GB")
		e.readMachine = func(string) sysres.Numbers {
			if err := c.do(run.ID); err != nil {
				t.Errorf("%s: %v", c.what, err)
			}
			return sysres.Numbers{DiskFreeBytes: c.free}
		}
		e.beginNext()
		if r := theRun(t, e, run.ID); r.Waits != c.waits || timesLogged(r, "there is room again") != 0 {
			t.Errorf("%s during the look: waits %q, log %+v", c.what, r.Waits, r.Log)
		}
		waitFake(t, c.what+" during the look: kept only as long as it may begin", func() bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.idle(e.runs[run.ID]) == (c.waits == "")
		})
	}
}

// A task that found no place among the sessions starts once there is one, by
// itself; the machine is looked at again for a crew that has not begun.
func TestACrewGoesOnOnceASessionsPlaceIsFree(t *testing.T) {
	e, fl, _ := managedEngine(t)
	m := onMachine(e)
	full := func(err error) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.reserveFails = err
	}
	dir := newRepo(t)
	m.set(dir, 9)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	waitWaits(t, e, run.ID, "9 GB of disk free, less than 10 GB")
	full(session.ErrTooManySessions)
	m.set(dir, 50)
	e.beginNext()
	noted := func(n int) {
		t.Helper()
		waitLogged(t, e, run.ID, "no place for attempt 1 yet", n, 5*time.Second)
		waitFake(t, "its task given back", func() bool { return taskOf(t, e, run.ID, "build").State == ledger.TaskReady })
	}
	noted(1)
	e.retryPlaces(t.Context())
	noted(1) // none is free: nothing is tried
	full(nil)
	m.set(dir, 9)
	e.retryPlaces(t.Context())
	waitWaits(t, e, run.ID, "9 GB of disk free, less than 10 GB")
	m.set(dir, 50)
	e.beginNext()
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
}

// Turned off, and for a number that cannot be read, no crew waits.
func TestNoCrewWaitsWithoutANumber(t *testing.T) {
	e, _, _ := managedEngine(t)
	m := onMachine(e)
	dir := newRepo(t)
	m.set(dir, 1)
	if low := e.room(e.machine(dir)).Low; low == "" {
		t.Error("nobody is told that the next crew waits")
	}
	e.SetWaitForRoom(false)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	if low := e.room(e.machine(dir)).Low; low != "" {
		t.Errorf("told that the next crew waits, which it does not: %s", low)
	}
}

// What the crews take: what their programs hold by crew, and what their
// folders do, those of crews that ended apart. Packages the trees share count
// once.
func TestWhatTheCrewsTake(t *testing.T) {
	e, _, _ := managedEngine(t)
	onMachine(e)
	dir := newRepo(t)
	run := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	e.meter.of(run.ID, func(tl *tally) { tl.programs[os.Getpid()] = true })
	e.meter.look()

	old, packages := t.TempDir(), t.TempDir()
	block := strings.Repeat("x", 64<<10)
	if err := os.Mkdir(filepath.Join(old, "build.1"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(old, "build.1", "kept.txt"), block)
	writeFile(t, filepath.Join(packages, "shared.js"), block)
	if err := os.Link(filepath.Join(packages, "shared.js"), filepath.Join(old, "build.1", "shared.js")); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.measure(t.Context(), run.ID, filepath.Join(dir, worktreesDir, run.ID), false, now)
	e.measure(t.Context(), "gone", old, true, now)
	e.measure(t.Context(), "", packages, false, now)
	got := e.room(e.machine(dir))
	if len(got.Crews) != 1 || got.Crews[0].Run != run.ID || got.Crews[0].MemoryBytes == 0 || got.MemoryBytes != got.Crews[0].MemoryBytes || got.Crews[0].DiskBytes == 0 {
		t.Errorf("the crew at work: %+v", got)
	}
	if got.LeftBytes != 64<<10 || got.PackagesBytes != 64<<10 || got.DiskBytes != got.Crews[0].DiskBytes+128<<10 {
		t.Errorf("the folders: %+v", got)
	}
	if took := theRun(t, e, run.ID).Took; took == nil || took.MemoryBytes != got.MemoryBytes || took.DiskBytes != 0 {
		t.Errorf("the run so far: %+v", took)
	}
	e.measure(t.Context(), run.ID, filepath.Join(dir, worktreesDir, run.ID), true, now)
	if took := theRun(t, e, run.ID).Took; took.DiskBytes != got.Crews[0].DiskBytes {
		t.Errorf("the run as it ended: %+v", took)
	}
	// Those of a crew that ended are measured once, the others again.
	later := now.Add(2 * foldersEvery)
	writeFile(t, filepath.Join(old, "build.1", "more.txt"), block)
	writeFile(t, filepath.Join(packages, "more.js"), block)
	e.measure(t.Context(), "gone", old, true, later)
	e.measure(t.Context(), "", packages, false, later)
	if again := e.room(e.machine(dir)); again.PackagesBytes != 128<<10 || again.LeftBytes != got.LeftBytes {
		t.Errorf("the folders, later: %+v", again)
	}
	// Nothing ran since the last look at them: nothing to measure. What ran
	// and ended since is measured once more.
	e.meter.of(run.ID, func(tl *tally) { clear(tl.programs) })
	writeFile(t, filepath.Join(packages, "third.js"), block)
	e.measure(t.Context(), "", packages, false, later.Add(2*foldersEvery))
	if again := e.room(e.machine(dir)); again.PackagesBytes != 128<<10 {
		t.Errorf("the folders were measured while nothing ran: %+v", again)
	}
	e.meter.of(run.ID, func(tl *tally) { tl.last = later.Add(time.Second) })
	e.measure(t.Context(), "", packages, false, later.Add(2*foldersEvery))
	if again := e.room(e.machine(dir)); again.PackagesBytes != 192<<10 {
		t.Errorf("the folders after a program that ended: %+v", again)
	}
	// A crew that was opened again, and ended before the next look, too.
	writeFile(t, filepath.Join(dir, worktreesDir, run.ID, "late.txt"), block)
	e.measure(t.Context(), run.ID, filepath.Join(dir, worktreesDir, run.ID), true, now.Add(time.Minute))
	e.meter.of(run.ID, func(tl *tally) { tl.last = now.Add(2 * time.Minute) })
	for range 2 {
		e.measure(t.Context(), run.ID, filepath.Join(dir, worktreesDir, run.ID), true, later)
	}
	if took := theRun(t, e, run.ID).Took; took.DiskBytes != got.Crews[0].DiskBytes+64<<10 {
		t.Errorf("the run that ended again: %+v", took)
	}
	e.meter.only(map[string]bool{old: true})
	if got := e.room(e.machine(dir)); got.DiskBytes != 64<<10 {
		t.Errorf("the folders that are there: %+v", got)
	}
}

// The folders of a crew that ended just before the server did are measured by
// the next one, for the run's record.
func TestAnEndedRunsFoldersAreMeasuredAfterARestart(t *testing.T) {
	for _, cpu := range []time.Duration{time.Minute, 300 * time.Millisecond} {
		t.Run(cpu.String(), func(t *testing.T) { testMeasuredAfterARestart(t, cpu) })
	}
}

func testMeasuredAfterARestart(t *testing.T, cpu time.Duration) {
	rs, _ := newRecords(t)
	failed := func(runID string, err error) { t.Errorf("%s: %v", runID, err) }
	e, fl, ld := decisionEngineAt(t, t.TempDir())
	e.RecordEnds(rs, failed, nil)
	runID, a, _ := mergedRun(t, e, fl, ld, newRepo(t), Manifest{})
	e.meter.of(runID, func(tl *tally) { tl.cpu = cpu; clear(tl.uncounted) })
	e.Journal(runID)
	if !e.WaitRecorded(t.Context()) {
		t.Fatal("the record was not written")
	}
	took := func() Took {
		t.Helper()
		r, ok, err := rs.Get(runID)
		if err != nil || !ok || r.Took == nil {
			t.Fatalf("the run's record: %+v, %v, %v", r.Took, ok, err)
		}
		return *r.Took
	}
	if before := took(); before.DiskBytes != 0 {
		t.Fatalf("measured before it was looked at: %+v", before)
	}
	e2, _ := readyEngine(t)
	e2.RecordEnds(rs, failed, nil)
	here := func(string) bool { return true }
	look := func() {
		t.Helper()
		if err := e2.tidy(t.Context(), ld, here, slog.New(slog.DiscardHandler), map[string]string{}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	look()
	if after := took(); after.DiskBytes == 0 || after.CPUSeconds != int64(cpu.Seconds()) {
		t.Errorf("the record after a look by the next server: %+v", after)
	}
	// It is what the run left when it ended: no later look changes it.
	was := took()
	writeFile(t, filepath.Join(a.Worktree, "later.txt"), strings.Repeat("x", 64<<10))
	e2.meter.only(nil)
	look()
	if after := took(); after != was {
		t.Errorf("the record after a later look: %+v, was %+v", after, was)
	}
}

// The folders of a crew without tasks count for it, and for the run that goes
// on in them once it is resumed.
func TestACrewWithoutTasksTakesDisk(t *testing.T) {
	e, fl, ld := decisionEngineAt(t, t.TempDir())
	onMachine(e)
	c := testCrew(immediate("lead", "lead it"))
	c.Cwd, c.Isolation = newRepo(t), IsolationWorktree
	run, err := e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	waitFake(t, "the lead runs", func() bool { return theRun(t, e, run.ID).Members[0].Status == MemberRunning })
	lead := theRun(t, e, run.ID).Members[0]
	writeFile(t, filepath.Join(lead.Worktree, "big.txt"), strings.Repeat("x", 64<<10))
	look := func() Room {
		t.Helper()
		if err := e.tidy(t.Context(), ld, nobody, slog.New(slog.DiscardHandler), map[string]string{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		return e.room(e.machine(c.Cwd))
	}
	got := look()
	if len(got.Crews) != 1 || got.Crews[0].DiskBytes < 64<<10 || got.LeftBytes != 0 {
		t.Fatalf("a crew without tasks at work: %+v", got)
	}
	l, _ := fl.lookup(lead.SessionID)
	l.SetAgentSession(session.AgentSession{ID: "talk", Resumable: true, Source: session.AgentSessionHook})
	stopRun(t, e, run.ID)
	if left := look(); len(left.Crews) != 0 || left.LeftBytes != got.DiskBytes {
		t.Errorf("the crew stopped: %+v", left)
	}
	if took := theRun(t, e, run.ID).Took; took == nil || took.DiskBytes != got.DiskBytes {
		t.Errorf("what it took: %+v", took)
	}
	next, err := e.ResumeRun(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if on := look(); len(on.Crews) != 1 || on.Crews[0] != (CrewRoom{Run: next.ID, DiskBytes: got.DiskBytes}) || on.DiskBytes != got.DiskBytes {
		t.Errorf("the run that goes on in its folders: %+v", on)
	}
	// One that joins it has a folder of its own, in another place.
	if err := e.AddMember(t.Context(), next.ID, immediate("second", "help")); err != nil {
		t.Fatal(err)
	}
	waitFake(t, "the second runs", func() bool { return theRun(t, e, next.ID).Members[1].Status == MemberRunning })
	writeFile(t, filepath.Join(theRun(t, e, next.ID).Members[1].Worktree, "big.txt"), strings.Repeat("x", 128<<10))
	stopRun(t, e, next.ID)
	if left, took := look(), theRun(t, e, next.ID).Took; took == nil || took.DiskBytes != left.LeftBytes || left.LeftBytes < got.DiskBytes+128<<10 {
		t.Errorf("the run with folders in two places took %+v, and they hold %d", took, left.LeftBytes)
	}
}
