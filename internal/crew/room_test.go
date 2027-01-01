package crew

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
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
	e.meter.only(map[string]bool{old: true})
	if got := e.room(e.machine(dir)); got.DiskBytes != 64<<10 {
		t.Errorf("the folders that are there: %+v", got)
	}
}
