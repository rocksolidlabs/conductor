package crew

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// nobody works in no folder.
func nobody(string) bool { return false }

// mergedRun is a run in dir whose one task is done, its result (built.txt and
// a line of README) committed in its worktree and checked, and its agent
// stopped; look is one look at the ended runs' folders, some hours from now.
func mergedRun(t *testing.T, e *Engine, fl *fakeLauncher, ld *ledger.Ledger, dir string, m Manifest) (runID string, a AttemptState, look func(inUse func(string) bool, hours int)) {
	t.Helper()
	run := launchManaged(t, e, repoManifestCrew(dir, m, work("build", "lead")))
	ts := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	writeFile(t, filepath.Join(ts.Attempt.Worktree, "README"), "ONE\ntwo\nthree\n")
	commitResult(t, e, ts, "built.txt", "yes\n", "built")
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	waitTreesEnded(t, e, run.ID)
	ledgerRun(t, ld, run.ID, "finished", finishedAs(ledger.OutcomeSucceeded))
	waitFake(t, "the agent stopped", func() bool { return sessionByID(t, fl, ts.Attempt.SessionID).Info().Status.Ended() })
	waitFake(t, "the run at rest", func() bool { return !e.busyRun(run.ID) })
	seen := map[string]string{}
	return run.ID, *taskOf(t, e, run.ID, "build").Attempt, func(inUse func(string) bool, hours int) {
		t.Helper()
		if err := e.tidy(t.Context(), ld, inUse, slog.New(slog.DiscardHandler), seen, time.Now().Add(time.Duration(hours)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
}

// back sets the file's time some hours back.
func back(t *testing.T, path string, hours int) {
	t.Helper()
	at := time.Now().Add(-time.Duration(hours) * time.Hour)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// merge brings the commit into the branch the main checkout is on.
func merge(t *testing.T, dir, commit string) {
	t.Helper()
	runGit(t, dir, "-c", "commit.gpgsign=false", "merge", "-q", "--no-ff", "-m", "merged", commit)
}

// Once a finished run's work is merged, its folders go by themselves: the
// attempt's worktree and its result's checkout, with git's own note of them.
// Until then they stay. The branch and its commit stay. A squash into a branch
// that has moved on in the same file is a merge too (gitcli's TestAllIn has
// the other ways).
func TestAMergedRunsFoldersGo(t *testing.T) {
	dir := newRepo(t)
	e, fl, ld := decisionEngineAt(t, t.TempDir())
	_, a, look := mergedRun(t, e, fl, ld, dir, Manifest{Setup: []Check{shStep("deps", "true")}})
	writeFile(t, filepath.Join(dir, "README"), "one\ntwo\nTHREE\n")
	commitAll(t, dir, "main moves on")
	look(nobody, 0)
	if !isThere(a.Worktree) || !isThere(a.Worktree+".check") {
		t.Fatal("a folder went before the work was merged")
	}
	runGit(t, dir, "merge", "-q", "--squash", a.Result)
	commitAll(t, dir, "squashed")
	look(nobody, 0)
	if isThere(filepath.Dir(a.Worktree)) {
		t.Fatal("the run's folder is still there")
	}
	if known := strings.Split(runGit(t, dir, "worktree", "list"), "\n"); len(known) != 1 {
		t.Fatalf("git knows of the worktrees %q", known)
	}
	if at := strings.TrimSpace(runGit(t, dir, "rev-parse", a.Branch)); at != a.Result {
		t.Fatalf("the branch is at %s, not at the result %s", at, a.Result)
	}
}

// A task that goes on with another's work may write the same line again: both
// are merged once the last is, squashed. A result that is not merged keeps
// every folder of its run, and so does an attempt's own commit its folder:
// also when a merged result had the same change on its way, and took it back.
func TestAChainsFoldersGoOnceItsLastResultIsMerged(t *testing.T) {
	dir := newRepo(t)
	e, _, _ := decisionEngineAt(t, t.TempDir())
	root, aside := filepath.Join(dir, worktreesDir, "run"), filepath.Join(t.TempDir(), "aside")
	result := func(wt, from, file, content string) ledger.TaskRow {
		t.Helper()
		runGit(t, dir, "worktree", "add", "-q", "--detach", wt, from)
		writeFile(t, filepath.Join(wt, file), content)
		commitAll(t, wt, filepath.Base(wt)) // each its own commit
		return ledger.TaskRow{ResultCommit: strings.TrimSpace(runGit(t, wt, "rev-parse", "HEAD"))}
	}
	first := result(filepath.Join(root, "build.1"), "HEAD", "README", "ONE\ntwo\nthree\n")
	last := result(filepath.Join(root, "more.1"), first.ResultCommit, "README", "ONE AGAIN\ntwo\nthree\n")
	other := result(aside, "HEAD", "other.txt", "yes\n")
	result(filepath.Join(root, "tried.1"), "HEAD", "other.txt", "yes\n")
	onWay := result(aside+"2", "HEAD", "other.txt", "yes\n")
	runGit(t, aside+"2", "rm", "-q", "other.txt")
	writeFile(t, filepath.Join(aside+"2", "more.txt"), "yes\n")
	commitAll(t, aside+"2", "taken back")
	onWay.ResultCommit = strings.TrimSpace(runGit(t, aside+"2", "rev-parse", "HEAD"))
	for _, commit := range []string{last.ResultCommit, onWay.ResultCommit} {
		runGit(t, dir, "merge", "-q", "--squash", commit)
		commitAll(t, dir, "squashed")
	}
	tidy := func(rows ...ledger.TaskRow) {
		t.Helper()
		e.tidyRun(t.Context(), "run", dir, root, rows, nil, mergeTargets(t.Context(), dir), nobody, slog.New(slog.DiscardHandler))
	}
	tidy(first, other, last, onWay)
	if !isThere(filepath.Join(root, "build.1")) || !isThere(filepath.Join(root, "more.1")) {
		t.Fatal("a folder went while a result is not merged")
	}
	tidy(first, last, onWay)
	if left, _ := os.ReadDir(root); len(left) != 1 || left[0].Name() != "tried.1" {
		t.Fatalf("beside the attempt whose commit is not merged: %v", left)
	}
}

// A terminal's screen may stand still while its agent writes its last words: an
// agent that says it works is not done with its turn. One that says nothing is
// done once its screen has been still a while.
func TestAnAgentThatSaysItWorksIsNotDoneWithItsTurn(t *testing.T) {
	begun := time.Now()
	for _, tc := range []struct {
		says  session.AttentionState
		still time.Duration // its screen
		over  bool
	}{
		{session.AttentionNone, readyQuiet / 2, false},
		{session.AttentionNone, time.Minute, true},
		{session.AttentionWorking, readyQuiet / 2, false},
		{session.AttentionWorking, time.Minute, false},
		{session.AttentionDone, 0, true},
	} {
		now := begun.Add(time.Hour)
		if got := isOver(session.Attention{State: tc.says}, now.Add(-tc.still), begun, now); got != tc.over {
			t.Errorf("an agent that says %q, its screen still for %v: over %v", tc.says, tc.still, got)
		}
	}
}

// The agent of a finished crew that still says it works stays until it says it
// is done, in its terminal as in Chat: what it has said of itself (its own
// conversation's id, from which its tokens are counted) comes with that.
func TestAFinishedCrewsAgentSaysItsLastWords(t *testing.T) {
	e, fl, _ := managedEngine(t)
	run := launchManaged(t, e, repoCrew(newRepo(t), work("build", "lead")))
	build := runningAttempt(t, e, fl, false, run.ID, "lead", "build", 1)
	lead := sessionByID(t, fl, build.Attempt.SessionID)
	lead.SetAttentionFull(session.AttentionWorking, "", session.SourceAPI, "", nil)
	if err := fl.procOf(attemptName("lead", "build", 1)).Print("its work\r\n"); err != nil {
		t.Fatal(err)
	}
	waitFake(t, "its screen drawn", func() bool { return !lead.LastOutputAt().IsZero() })
	commitResult(t, e, build, "built.txt", "yes\n", "built")
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	over := make(chan struct{})
	go func() {
		defer close(over)
		turnOver(t.Context(), lead)
	}()
	select {
	case <-over:
		t.Fatal("the agent's turn was over while it said it works")
	case <-time.After(readyMin + 2*readyPoll): // two looks after a still screen alone would do
	}
	if lead.Info().Status.Ended() {
		t.Fatal("the agent was stopped in its last words")
	}
	lead.SetAttentionFull(session.AttentionDone, "", session.SourceAPI, "", nil)
	waitFake(t, "the agent stopped once it was done", func() bool { return lead.Info().Status.Ended() })
}

// A run that failed waits for somebody to decide, who may ask its agent what
// went wrong: the agent stays until the ledger has the decision, whatever its
// turn does meanwhile, and stops then. Two looks later than it would have
// stopped, it is there still.
func TestAFailedRunsAgentStaysUntilSomebodyDecides(t *testing.T) {
	never := work("build", "lead")
	never.Checks = []Check{{ID: "never", Argv: []string{"sh", "-c", "exit 1"}}}
	stays := func(t *testing.T, lead *session.Local, when string) {
		t.Helper()
		turnOver(t.Context(), lead)
		time.Sleep(2 * readyPoll)
		if lead.Info().Status.Ended() {
			t.Fatalf("the failed run's agent was stopped %s", when)
		}
	}
	t.Run("its result accepted", func(t *testing.T) {
		e, fl, l := managedEngine(t)
		run := launchManaged(t, e, chatCrew(newRepo(t), never))
		for n := 1; n <= maxAttemptsPerTask; n++ {
			commitResult(t, e, runningAttempt(t, e, fl, true, run.ID, "lead", "build", n), "built.txt", strings.Repeat("try\n", n), "try")
		}
		waitOutcome(t, e, run.ID, ledger.OutcomeFailed)
		fp, lead := chatOf(t, fl, attemptName("lead", "build", maxAttemptsPerTask))
		// A first decision, from a link, which the ledger holds while the
		// agent's turn ends, and then refuses.
		l.mu.Lock()
		l.blockOn, l.blocked, l.release = "task.accepted", make(chan struct{}, 1), make(chan struct{})
		l.mu.Unlock()
		refused := make(chan error, 1)
		go func() {
			_, err := e.Accept(context.Background(), run.ID, "link:x", Command{ID: "a1", Stands: func() error { return nil }}, "build")
			refused <- err
		}()
		within(t, "the acceptance at the gate", l.blocked)
		turnEnds(t, fp, "done")
		stays(t, lead, "by an acceptance under way")
		l.mu.Lock()
		l.blockOn, l.failOn, l.failOnce = "", "task.accepted", true
		l.mu.Unlock()
		close(l.release)
		if err := <-refused; err == nil {
			t.Fatal("the acceptance was taken")
		}
		stays(t, lead, "by an acceptance that was refused")
		if _, err := e.Accept(t.Context(), run.ID, "admin", Command{ID: "a2"}, "build"); err != nil {
			t.Fatal(err)
		}
		waitFake(t, "the accepted run's agent stopped", func() bool { return lead.Info().Status.Ended() })
	})
	t.Run("continued", func(t *testing.T) {
		e, fl, _ := managedEngine(t)
		run := launchManaged(t, e, repoCrew(newRepo(t), never))
		lead := sessionByID(t, fl, spend(t, e, run.ID, "build", "built.txt").Attempt.SessionID)
		waitOutcome(t, e, run.ID, ledger.OutcomeFailed)
		stays(t, lead, "with its run")
		if _, err := e.ContinueRun(t.Context(), run.ID, ""); err != nil {
			t.Fatal(err)
		}
		waitFake(t, "the continued run's agent stopped", func() bool { return lead.Info().Status.Ended() })
		waitFake(t, "the continued run at rest", func() bool { return !e.busyRun(run.ID) })
	})
}

// Work is merged into the branch the main checkout is on, the one that
// follows, and the origin's own, once this repository knows of it. The main
// checkout on a crew's own branch, or on none, looks at a result and has
// merged nothing.
func TestWhatWorkIsMergedInto(t *testing.T) {
	dir, origin := newRepo(t), t.TempDir()
	runGit(t, origin, "init", "-q", "--bare")
	runGit(t, dir, "remote", "add", "origin", origin)
	runGit(t, dir, "config", "remote.origin.followRemoteHEAD", "never") // a newer git sets it as it fetches
	runGit(t, dir, "push", "-q", "-u", "origin", "HEAD")
	main := strings.TrimSpace(runGit(t, dir, "symbolic-ref", "HEAD"))
	runGit(t, dir, "checkout", "-q", "-b", "crew/run/build.1")
	writeFile(t, filepath.Join(dir, "built.txt"), "yes\n")
	commitAll(t, dir, "built")
	work := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	in := func() bool { return mergedIn(t.Context(), dir, work, mergeTargets(t.Context(), dir)) }
	if in() {
		t.Fatal("merged on the crew's own branch")
	}
	runGit(t, dir, "checkout", "-q", "--detach")
	if in() {
		t.Fatal("merged on no branch")
	}
	runGit(t, dir, "checkout", "-q", strings.TrimPrefix(main, "refs/heads/"))
	elsewhere := t.TempDir() // merged on the host, or by somebody else
	runGit(t, elsewhere, "clone", "-q", origin, ".")
	runGit(t, elsewhere, "fetch", "-q", dir, work)
	runGit(t, elsewhere, "push", "-q", "origin", work+":"+main)
	if in() {
		t.Fatal("merged before anybody fetched")
	}
	runGit(t, dir, "fetch", "-q")
	if !in() {
		t.Fatal("not merged once it was fetched")
	}
	runGit(t, dir, "checkout", "-q", "--no-track", "-b", "beside")
	if in() {
		t.Fatal("merged on a branch that has it nowhere")
	}
	runGit(t, dir, "remote", "set-head", "origin", strings.TrimPrefix(main, "refs/heads/"))
	if !in() {
		t.Fatal("not merged in the origin's own branch")
	}
}

// What a folder holds that is not merged keeps it, and so does somebody who
// works in it, or git's own lock.
func TestAFolderWithSomethingOfItsOwnStays(t *testing.T) {
	e, _, _ := decisionEngineAt(t, t.TempDir())
	const nothing = "nothing of its own"
	for name, own := range map[string]func(t *testing.T, wt string){
		nothing:    func(*testing.T, string) {},
		"a change": func(t *testing.T, wt string) { writeFile(t, filepath.Join(wt, "README"), "mine\n") },
		"a change git is told to pass over": func(t *testing.T, wt string) {
			runGit(t, wt, "update-index", "--skip-worktree", "README")
			writeFile(t, filepath.Join(wt, "README"), "mine\n")
		},
		"a file git knows not": func(t *testing.T, wt string) { writeFile(t, filepath.Join(wt, "notes.txt"), "mine\n") },
		"a commit": func(t *testing.T, wt string) {
			writeFile(t, filepath.Join(wt, "more.txt"), "mine\n")
			commitAll(t, wt, "more")
		},
		"a repository in it": func(t *testing.T, wt string) { runGit(t, wt, "init", "-q", "other") },
		"another crew's folder in it, which git ignores": func(t *testing.T, wt string) {
			if err := excludeWorktrees(t.Context(), wt); err != nil {
				t.Fatal(err)
			}
			runGit(t, wt, "worktree", "add", "-q", "--detach", filepath.Join(wt, worktreesDir, "inner", "build.1"))
		},
		"a submodule":           func(t *testing.T, wt string) { writeFile(t, filepath.Join(wt, ".gitmodules"), "") },
		"git's lock":            func(t *testing.T, wt string) { runGit(t, wt, "worktree", "lock", wt) },
		"its git link is gone":  func(t *testing.T, wt string) { os.Remove(filepath.Join(wt, ".git")) },
		"its commit is unknown": func(t *testing.T, wt string) { runGit(t, wt, "checkout", "-q", "--orphan", "none") },
		"somebody works in it":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			wt := filepath.Join(dir, worktreesDir, "run", "build.1")
			runGit(t, dir, "worktree", "add", "-q", "-b", "crew/run/build.1", wt)
			writeFile(t, filepath.Join(wt, "built.txt"), "yes\n")
			commitAll(t, wt, "built")
			merge(t, dir, "crew/run/build.1")
			if own != nil {
				own(t, wt)
			}
			back(t, filepath.Dir(wt), 1)
			before, _ := os.Stat(filepath.Dir(wt))
			into := mergeTargets(t.Context(), dir)
			isMerged := func(commit string) bool { return mergedIn(t.Context(), dir, commit, into) }
			err := e.dropFolder(t.Context(), "run", dir, wt, nil, isMerged, func(string) bool { return own == nil })
			if name == nothing {
				if err != nil || isThere(wt) {
					t.Fatalf("the folder stays: %v", err)
				}
				return
			}
			after, _ := os.Stat(filepath.Dir(wt))
			if !errors.Is(err, errRunBusy) || !isThere(filepath.Join(wt, "built.txt")) || !after.ModTime().Equal(before.ModTime()) {
				t.Fatalf("the folder was touched: %v", err)
			}
		})
	}
}

// A folder somebody works in stays, whatever goes beside it, and goes once
// they have left, with nothing else moved.
func TestAFolderSomebodyWorksInGoesOnceTheyLeave(t *testing.T) {
	dir := newRepo(t)
	e, fl, ld := decisionEngineAt(t, t.TempDir())
	_, a, look := mergedRun(t, e, fl, ld, dir, Manifest{})
	merge(t, dir, a.Result)
	look(func(dir string) bool { return dir == a.Worktree }, 0)
	if !isThere(a.Worktree) || isThere(a.Worktree+".check") {
		t.Fatalf("somebody's folder is there: %v; the checkout beside it: %v", isThere(a.Worktree), isThere(a.Worktree+".check"))
	}
	look(nobody, 0)
	if isThere(filepath.Dir(a.Worktree)) {
		t.Fatal("the folder is still there once nobody works in it")
	}
}

// Only a run that has finished with a result is looked at: one that runs or is
// paused, one that was stopped, and one that made nothing keep their folders.
// A stopped run that another continued goes with that one's work.
func TestOnlyAFinishedRunsFoldersGo(t *testing.T) {
	dir := newRepo(t)
	e, _, ld := decisionEngineAt(t, t.TempDir())
	seen := map[string]string{}
	look := func(what, wt string, stays bool) {
		t.Helper()
		if err := e.tidy(t.Context(), ld, nobody, slog.New(slog.DiscardHandler), seen, time.Now()); err != nil {
			t.Fatal(err)
		}
		if isThere(wt) != stays {
			t.Fatalf("%s: its folder is there: %v", what, !stays)
		}
	}
	// Each worktree is at a commit that is merged, and holds no change.
	running := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	wt := waitAttempt(t, e, running.ID, "build", ledger.AttemptRunning).Attempt.Worktree
	look("a run that runs", wt, true)
	pauseRun(t, e, running.ID, true)
	look("a run that is paused", wt, true)
	stopRun(t, e, running.ID)
	look("a run that was stopped", wt, true)

	cancelled := launchManaged(t, e, repoCrew(dir, work("build", "lead")))
	none := waitAttempt(t, e, cancelled.ID, "build", ledger.AttemptRunning).Attempt.Worktree
	if err := e.CancelTask(t.Context(), cancelled.ID, "build"); err != nil {
		t.Fatal(err)
	}
	waitOutcome(t, e, cancelled.ID, ledger.OutcomeCancelled)
	waitFake(t, "the run at rest", func() bool { return !e.busyRun(cancelled.ID) })
	look("a run that made nothing", none, true)

	next, err := e.ContinueRun(t.Context(), running.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	pauseRun(t, e, next.ID, false)
	a := commitResult(t, e, waitTaskWhere(t, e, next.ID, "build", "running", func(ts TaskState) bool {
		return ts.Attempt != nil && ts.Attempt.State == ledger.AttemptRunning
	}), "built.txt", "yes\n", "built")
	waitOutcome(t, e, next.ID, ledger.OutcomeSucceeded)
	waitFake(t, "the run at rest", func() bool { return !e.busyRun(next.ID) })
	look("a run whose continuation is not merged", wt, true)
	merge(t, dir, taskOf(t, e, next.ID, "build").Result.Commit)
	look("a run whose continuation is merged", wt, false)
	look("the continuation", a.Attempt.Worktree, false)
}

// A preview open on a merged run keeps its folders until it closes. A folder
// whose removal the server's end cut short goes at the next look, one with a
// file of its own once it has none, within the hour, and a preview opened
// later as it closes.
func TestAnOpenPreviewKeepsTheRunsFolders(t *testing.T) {
	dir := newRepo(t)
	e, fl, ld := decisionEngineAt(t, t.TempDir())
	runID, a, look := mergedRun(t, e, fl, ld, dir, previewManifest())
	merge(t, dir, a.Result)
	open := func() {
		openPreview(t, e, runID)
		waitFake(t, "the preview ready", func() bool {
			p := taskOf(t, e, runID, "build").Attempt.Previewing
			return p != nil && p.State == ledger.PreviewReady
		})
	}
	closed := func(seq int) {
		if err := e.ClosePreview(runID, "build", 1, seq); err != nil {
			t.Fatal(err)
		}
		waitFake(t, "the run at rest", func() bool { return !e.busyRun(runID) })
	}
	notes := filepath.Join(a.Worktree, "notes.txt")
	writeFile(t, notes, "mine\n")
	open()
	look(nobody, 0)
	for _, d := range []string{a.Worktree, a.Worktree + ".check", a.Worktree + ".preview"} {
		if !isThere(d) {
			t.Fatalf("%s went while the preview is open", d)
		}
	}
	closed(1)
	if err := os.MkdirAll(filepath.Join(filepath.Dir(a.Worktree), goneFolder+"build.0", "part"), 0o755); err != nil {
		t.Fatal(err)
	}
	look(nobody, 0)
	if left, _ := os.ReadDir(filepath.Dir(a.Worktree)); len(left) != 1 || !isThere(notes) {
		t.Fatalf("beside the folder with a file of its own: %v", left)
	}
	os.Remove(notes)
	look(nobody, 1)
	if isThere(filepath.Dir(a.Worktree)) {
		t.Fatal("the run's folder is still there")
	}
	open()
	look(nobody, 0)
	closed(2)
	look(nobody, 0)
	if isThere(filepath.Dir(a.Worktree)) {
		t.Fatal("the folder of the preview opened later is still there")
	}
}

// Of a command's shared packages the set used last stays, for the next run,
// and so does any other used within the day: two runs may need two of them.
func TestPackagesNobodyUsedForADayGo(t *testing.T) {
	dir := t.TempDir()
	set := func(name string, hours int) string {
		p := filepath.Join(dir, packagesDir, "c0", name)
		if err := os.MkdirAll(filepath.Join(p, "dep"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(p, setSum), "")
		back(t, filepath.Join(p, setSum), hours)
		return p
	}
	last, other, old := set("aa", 1), set("bb", 23), set("cc", 25)
	// What an interrupted copy and an interrupted removal left, the first a day ago.
	left, fresh := filepath.Join(filepath.Dir(last), ".new-1"), filepath.Join(filepath.Dir(last), ".gone-2")
	for _, part := range []string{left, fresh} {
		if err := os.Mkdir(part, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	back(t, left, 25)
	prunePackages(dir)
	if !isThere(last) || !isThere(other) || isThere(old) {
		t.Fatalf("the sets left: the last %v, another of the day %v, an old one %v", isThere(last), isThere(other), isThere(old))
	}
	if isThere(left) || !isThere(fresh) {
		t.Fatalf("what a server that ended left: a day old %v, a new one %v", isThere(left), isThere(fresh))
	}
	os.Remove(fresh)
	back(t, filepath.Join(last, setSum), 30)
	back(t, filepath.Join(other, setSum), 31)
	prunePackages(dir)
	if left, _ := os.ReadDir(filepath.Dir(last)); len(left) != 1 || left[0].Name() != "aa" {
		t.Fatalf("a day later: %v", left)
	}
}
