package crew

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// askApp asks for the app of the attempt as its agent does, and waits for
// what comes of it.
func askApp(t *testing.T, e *Engine, a TaskState, again bool) App {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	app, err := e.StartOwnApp(ctx, a.Attempt.SessionID, again)
	if err != nil {
		t.Fatal(err)
	}
	if app.State == AppStarting {
		t.Fatal("the app is still starting after 20 s")
	}
	return app
}

// waitApp waits for the task's attempt to run, asks for its app, and returns
// the attempt once its app runs.
func waitApp(t *testing.T, e *Engine, runID, taskID string) TaskState {
	t.Helper()
	a := waitAttempt(t, e, runID, taskID, ledger.AttemptRunning)
	if app := askApp(t, e, a, false); app.State != AppRunning {
		t.Fatalf("the app: %+v", app)
	}
	return a
}

// beginApp waits for the task's attempt to run and asks for its app, as a
// person does who waits for nothing.
func beginApp(t *testing.T, e *Engine, runID, taskID string) TaskState {
	t.Helper()
	a := waitAttempt(t, e, runID, taskID, ledger.AttemptRunning)
	now, cancel := context.WithCancel(context.Background())
	cancel()
	if app, err := e.StartApp(now, runID, taskID, a.Attempt.N, false); err != nil || app.State != AppStarting {
		t.Fatalf("the app: %+v %v", app, err)
	}
	return a
}

// appStopped waits for the app of the task's attempt to be stopped, its
// preview offered all the same, and returns why.
func appStopped(t *testing.T, e *Engine, runID, taskID string) string {
	t.Helper()
	a := taskOf(t, e, runID, taskID).Attempt
	var app App
	waitFake(t, "the app stopped", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		app = e.runs[runID].task(taskID).attempts[a.N-1].appTree().appNow()
		return app.State == AppStopped
	})
	return app.Why
}

// ended waits for the process pid to be gone.
func ended(t *testing.T, what string, pid int) {
	t.Helper()
	waitFake(t, what+" gone", func() bool { return !alive(pid) })
}

// webAndDB are two services and the probe that waits for the second.
var webAndDB = Manifest{Ports: []string{"web"}, Services: []Check{serviceLoop("web", "web.pid", false), serviceLoop("db", "db.pid", false)},
	Ready: []Probe{byFile("up", "db.pid")}, Preview: "http://127.0.0.1:${CONDUCTOR_PORT_WEB}/"}

// An attempt works in a worktree with no service running: its preview is
// offered, its app stopped, and its task file says how to ask. Asked, by the
// agent or by a person, the app starts once and stays; asked again with
// again, it starts anew; and the attempt's end stops it.
func TestAnAppRunsOnceItIsAskedFor(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, repoManifestCrew(dir, webAndDB, work("build", "lead")))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	wt := a.Attempt.Worktree
	if a.Attempt.App != AppStopped || a.Attempt.Preview == "" {
		t.Fatalf("the attempt as its agent starts: app %q, preview %q", a.Attempt.App, a.Attempt.Preview)
	}
	if rows := l.stepRows(run.ID, "build", 1); len(rows) != 0 {
		t.Fatalf("something of the app ran: %s", rowWords(rows))
	}
	if md, _ := taskFileOf(t, a); !strings.Contains(md, "Its app (web, db) is not running: when you need it, call the `task_app` tool") {
		t.Fatalf("the task file does not say how to ask:\n%s", md)
	}
	if app := askApp(t, e, a, false); app.State != AppRunning || app.Ports["web"] == 0 || app.Preview != a.Attempt.Preview {
		t.Fatalf("the app asked for: %+v", app)
	}
	web, db := pidIn(t, stateFile(wt, "web.pid")), pidIn(t, stateFile(wt, "db.pid"))
	app, err := e.StartApp(t.Context(), run.ID, "build", 1, false)
	if err != nil || app.State != AppRunning || pidIn(t, stateFile(wt, "web.pid")) != web {
		t.Fatalf("asked for while it runs: %+v %v", app, err)
	}
	if ts := taskOf(t, e, run.ID, "build"); ts.Attempt.App != AppRunning {
		t.Fatalf("the attempt while its app runs: %+v", ts.Attempt)
	}
	if app := askApp(t, e, a, true); app.State != AppRunning {
		t.Fatalf("the app started anew: %+v", app)
	}
	ended(t, "the first web", web)
	ended(t, "the first db", db)
	// The probe waits for web alone: the new db writes its number in its own time.
	waitFake(t, "the new db", func() bool { return pidIn(t, stateFile(wt, "db.pid")) != db })
	web2, db2 := pidIn(t, stateFile(wt, "web.pid")), pidIn(t, stateFile(wt, "db.pid"))
	if web2 == web || db2 == db || !alive(web2) || !alive(db2) {
		t.Fatalf("the services started anew: web %d then %d, db %d then %d", web, web2, db, db2)
	}
	if err := e.CancelTask(t.Context(), run.ID, "build"); err != nil {
		t.Fatal(err)
	}
	l.waitTreeRowsEnded(t, run.ID, "build", 1, ledger.TreeWorktree)
	waitTreesEnded(t, e, run.ID)
	if alive(web2) || alive(db2) {
		t.Fatal("a service outlived its attempt")
	}
	if _, err := e.StartApp(t.Context(), run.ID, "build", 1, false); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("the app of an attempt that ended: %v", err)
	}
	stopRun(t, e, run.ID)
}

// An app that does not start says why, to who asked and in the run's log,
// with nothing of it left running, and its attempt works on; asked for once
// its code is mended, it starts.
func TestAnAppThatDoesNotStartSaysWhy(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	m := Manifest{Services: []Check{serviceLoop("db", "db.pid", false), shStep("web", `test -e mended || { echo "main.go:3: undefined: x"; exit 1; }; echo $$ > "$CONDUCTOR_STATE_DIR/web.pid"; while :; do sleep 0.05; done`)},
		Ready: []Probe{byFile("up", "web.pid")}}
	run := launchManaged(t, e, repoManifestCrew(dir, m, work("build", "lead")))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	app := askApp(t, e, a, false)
	if app.State != AppStopped || !strings.Contains(app.Why, "web exited 1") || !strings.Contains(app.Why, "main.go:3: undefined: x") {
		t.Fatalf("the app that did not start: %+v", app)
	}
	ended(t, "db", pidIn(t, stateFile(a.Attempt.Worktree, "db.pid")))
	r, _ := e.Get(run.ID)
	if last := r.Log[len(r.Log)-1].Message; !strings.HasPrefix(last, "task build: attempt 1: the app did not start: service web") {
		t.Fatalf("the run's log: %q", last)
	}
	if ts := taskOf(t, e, run.ID, "build"); ts.Attempt.State != ledger.AttemptRunning || ts.Attempt.App != AppStopped {
		t.Fatalf("the attempt: %+v", ts.Attempt)
	}
	writeFile(t, filepath.Join(a.Attempt.Worktree, "mended"), "")
	if app := askApp(t, e, a, false); app.State != AppRunning || app.Why != "" {
		t.Fatalf("the app once mended: %+v", app)
	}
	stopRun(t, e, run.ID)
}

// A service that exits while the app is in use stops the rest of it, with
// why, also when two go at once; the attempt works on, its preview stays,
// and the next ask starts them all.
func TestAnAppIsWholeOrStopped(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, repoManifestCrew(dir, webAndDB, work("build", "lead")))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	wt := a.Attempt.Worktree
	for _, both := range []bool{false, true} {
		if app := askApp(t, e, a, false); app.State != AppRunning {
			t.Fatalf("the app: %+v", app)
		}
		web, db := pidIn(t, stateFile(wt, "web.pid")), pidIn(t, stateFile(wt, "db.pid"))
		syscall.Kill(web, syscall.SIGKILL)
		if both {
			syscall.Kill(db, syscall.SIGKILL)
		}
		if why := appStopped(t, e, run.ID, "build"); !strings.Contains(why, "was ended by a signal (killed) while the app was in use") {
			t.Fatalf("why it stopped: %q", why)
		}
		if wp, ok := e.WorktreePreview(run.ID, "build", 1); !ok || wp.App.State != AppStopped {
			t.Fatalf("the preview: %+v %v", wp, ok)
		}
		ended(t, "db", db)
		os.Remove(stateFile(wt, "web.pid"))
		os.Remove(stateFile(wt, "db.pid"))
	}
	if app := askApp(t, e, a, false); app.State != AppRunning {
		t.Fatalf("the app: %+v", app)
	}
	web, db := pidIn(t, stateFile(wt, "web.pid")), pidIn(t, stateFile(wt, "db.pid"))
	if !alive(web) || !alive(db) || taskOf(t, e, run.ID, "build").Attempt.State != ledger.AttemptRunning {
		t.Fatal("the app does not run whole after it was asked for again")
	}
	stopRun(t, e, run.ID)
	if alive(web) || alive(db) {
		t.Fatal("a service outlived the stop")
	}
	// Each service that ran has its end recorded once.
	waitTreesEnded(t, e, run.ID)
	if n := len(l.payloads(run.ID, "service.ended")); n != 6 {
		t.Fatalf("%d ends recorded of 6 services", n)
	}
}

// Two who ask at once get one start, and one who does not wait is told that
// it is starting; the attempt that ends meanwhile ends the start, and leaves
// nothing running.
func TestAnAppIsStartedOnceAndEndsWithItsAttempt(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	m := webAndDB
	m.Ready = []Probe{byFile("up", "go")}
	run := launchManaged(t, e, repoManifestCrew(dir, m, work("build", "lead"), work("next", "lead")))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	wt := a.Attempt.Worktree
	now, cancel := context.WithCancel(t.Context())
	cancel()
	first := make(chan App, 1)
	go func() {
		app, _ := e.StartOwnApp(t.Context(), a.Attempt.SessionID, false)
		first <- app
	}()
	web := pidIn(t, stateFile(wt, "web.pid"))
	for _, again := range []bool{false, true} {
		app, err := e.StartApp(now, run.ID, "build", 1, again)
		if err != nil || app.State != AppStarting {
			t.Fatalf("asked for as it starts: %+v %v", app, err)
		}
	}
	if ts := taskOf(t, e, run.ID, "build"); ts.Attempt.App != AppStarting {
		t.Fatalf("the attempt as its app starts: %+v", ts.Attempt)
	}
	writeFile(t, stateFile(wt, "go"), "yes")
	if app := <-first; app.State != AppRunning || pidIn(t, stateFile(wt, "web.pid")) != web {
		t.Fatalf("the app: %+v", app)
	}
	os.Remove(stateFile(wt, "go"))
	os.Remove(stateFile(wt, "db.pid"))
	if app, err := e.StartApp(now, run.ID, "build", 1, true); err != nil || app.State != AppStarting {
		t.Fatalf("started anew: %+v %v", app, err)
	}
	db := pidIn(t, stateFile(wt, "db.pid"))
	if err := e.CancelTask(t.Context(), run.ID, "build"); err != nil {
		t.Fatal(err)
	}
	l.waitTreeRowsEnded(t, run.ID, "build", 1, ledger.TreeWorktree)
	ended(t, "db", db)
	r, _ := e.Get(run.ID)
	for _, en := range r.Log {
		if strings.Contains(en.Message, "did not start") {
			t.Fatalf("the end of the attempt reads as the app's failure: %q", en.Message)
		}
	}
	stopRun(t, e, run.ID)
}

// What has no app says so: an attempt whose manifest names no services, and
// one of no manifest; a run or a task that is not there is not found.
func TestWhatHasNoApp(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoManifestCrew(dir, Manifest{Setup: []Check{shStep("deps", "true")}}, work("build", "lead")))
	bare := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	for _, id := range []string{run.ID, bare.ID} {
		a := waitAttempt(t, e, id, "build", ledger.AttemptRunning)
		if a.Attempt.App != "" {
			t.Fatalf("an app: %+v", a.Attempt)
		}
		if _, err := e.StartOwnApp(t.Context(), a.Attempt.SessionID, false); !errors.Is(err, ErrNoApp) {
			t.Fatalf("asked for: %v", err)
		}
	}
	for want, id := range map[error][2]string{ErrRunNotFound: {"none", "build"}, ErrTaskNotFound: {run.ID, "none"}} {
		if _, err := e.StartApp(t.Context(), id[0], id[1], 1, false); !errors.Is(err, want) {
			t.Fatalf("%v: %v", id, err)
		}
	}
	if _, err := e.StartOwnApp(t.Context(), "none", false); !errors.Is(err, ErrNotAnAttempt) {
		t.Fatalf("a session that is no attempt: %v", err)
	}
	stopRun(t, e, run.ID)
	stopRun(t, e, bare.ID)
}

// The checkout of a result starts the app before its checks, asked by
// nobody: a result whose app does not start is not taken.
func TestAResultWhoseAppDoesNotStartIsNotTaken(t *testing.T) {
	dir := newRepo(t)
	e, _, l := managedEngine(t)
	m := Manifest{Services: []Check{shStep("web", `if test -e broken; then echo no such module; exit 1; fi; while :; do sleep 0.05; done`)}, Ready: []Probe{{ID: "up", Argv: []string{"true"}, IntervalSeconds: 1}}}
	run := launchManaged(t, e, repoManifestCrew(dir, m, work("build", "lead")))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	commitResult(t, e, a, "broken", "", "it does not start")
	b := waitTaskWhere(t, e, run.ID, "build", "its next attempt", func(ts TaskState) bool {
		return ts.Attempt != nil && ts.Attempt.N == 2 && ts.Attempt.State == ledger.AttemptRunning
	})
	rows := l.stepRows(run.ID, "build", 1)
	i := slices.IndexFunc(rows, func(r ledger.CheckRow) bool { return r.ID == "web" })
	if i < 0 || rows[i].Dir != a.Attempt.Worktree+".check" || !strings.Contains(rows[i].Error, "no such module") {
		t.Fatalf("the checkout's receipts: %s", rowWords(rows))
	}
	if md, _ := taskFileOf(t, b); !strings.Contains(md, "no such module") {
		t.Fatalf("the next attempt is not told why:\n%s", md)
	}
	stopRun(t, e, run.ID)
}
