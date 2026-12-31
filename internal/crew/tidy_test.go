package crew

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// nobody works in no folder.
func nobody(string) bool { return false }

// mergedRun is a run in dir whose one task is done, its result (built.txt and
// a line of README) committed in its worktree and checked, and its agent
// stopped; look is one look at the ended runs' folders.
func mergedRun(t *testing.T, e *Engine, fl *fakeLauncher, ld *ledger.Ledger, dir string, m Manifest) (runID string, a AttemptState, look func(inUse func(string) bool)) {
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
	return run.ID, *taskOf(t, e, run.ID, "build").Attempt, func(inUse func(string) bool) {
		t.Helper()
		if err := e.tidy(t.Context(), ld, inUse, slog.New(slog.DiscardHandler), seen); err != nil {
			t.Fatal(err)
		}
	}
}

// isThere reports whether something is at path.
func isThere(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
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
	look(nobody)
	if !isThere(a.Worktree) || !isThere(a.Worktree+".check") {
		t.Fatal("a folder went before the work was merged")
	}
	runGit(t, dir, "merge", "-q", "--squash", a.Result)
	commitAll(t, dir, "squashed")
	look(nobody)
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
	runGit(t, dir, "push", "-q", origin, work+":"+main)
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
		nothing:                func(*testing.T, string) {},
		"a change":             func(t *testing.T, wt string) { writeFile(t, filepath.Join(wt, "README"), "mine\n") },
		"a file git knows not": func(t *testing.T, wt string) { writeFile(t, filepath.Join(wt, "notes.txt"), "mine\n") },
		"a commit": func(t *testing.T, wt string) {
			writeFile(t, filepath.Join(wt, "more.txt"), "mine\n")
			commitAll(t, wt, "more")
		},
		"a repository in it":    func(t *testing.T, wt string) { runGit(t, wt, "init", "-q", "other") },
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
			err := e.dropFolder(t.Context(), "run", dir, wt, mergeTargets(t.Context(), dir), func(string) bool { return own == nil })
			if name == nothing {
				if err != nil || isThere(wt) {
					t.Fatalf("the folder stays: %v", err)
				}
				return
			}
			if b, _ := os.ReadFile(filepath.Join(wt, "built.txt")); err == nil || string(b) != "yes\n" {
				t.Fatalf("the folder was touched: %q %v", b, err)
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
	look(func(dir string) bool { return dir == a.Worktree })
	if !isThere(a.Worktree) || isThere(a.Worktree+".check") {
		t.Fatalf("somebody's folder is there: %v; the checkout beside it: %v", isThere(a.Worktree), isThere(a.Worktree+".check"))
	}
	look(nobody)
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
		if err := e.tidy(t.Context(), ld, nobody, slog.New(slog.DiscardHandler), seen); err != nil {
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

// A preview open on a merged run keeps its folders until it closes, and a
// folder whose removal the server's end cut short goes at the next look.
func TestAnOpenPreviewKeepsTheRunsFolders(t *testing.T) {
	dir := newRepo(t)
	e, fl, ld := decisionEngineAt(t, t.TempDir())
	runID, a, look := mergedRun(t, e, fl, ld, dir, previewManifest())
	merge(t, dir, a.Result)
	openPreview(t, e, runID)
	waitFake(t, "the preview ready", func() bool {
		p := taskOf(t, e, runID, "build").Attempt.Previewing
		return p != nil && p.State == ledger.PreviewReady
	})
	look(nobody)
	for _, d := range []string{a.Worktree, a.Worktree + ".check", a.Worktree + ".preview"} {
		if !isThere(d) {
			t.Fatalf("%s went while the preview is open", d)
		}
	}
	if err := e.ClosePreview(runID, "build", 1, 1); err != nil {
		t.Fatal(err)
	}
	waitFake(t, "the run at rest", func() bool { return !e.busyRun(runID) })
	if err := os.MkdirAll(filepath.Join(filepath.Dir(a.Worktree), goneFolder+"build.0", "part"), 0o755); err != nil {
		t.Fatal(err)
	}
	look(nobody)
	if isThere(filepath.Dir(a.Worktree)) {
		t.Fatal("the run's folder is still there")
	}
}

// Of the shared packages no folder uses, the newest set stays, for the next
// run; an older one goes, and one a folder uses stays.
func TestPackagesNoFolderUsesGo(t *testing.T) {
	dir := t.TempDir()
	set := func(name string, age int) string {
		p := filepath.Join(dir, packagesDir, "c0", name)
		if err := os.MkdirAll(filepath.Join(p, "dep"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(p, "dep", "index.js"), name)
		writeFile(t, filepath.Join(p, npmList), "{}")
		back(t, filepath.Join(p, npmList), age)
		return p
	}
	newest, used, old := set("aa", 0), set("bb", 1), set("cc", 2)
	// What an interrupted copy and an interrupted removal left, the first a day ago.
	left, fresh := filepath.Join(filepath.Dir(newest), ".new-1"), filepath.Join(filepath.Dir(newest), ".gone-2")
	for _, part := range []string{left, fresh} {
		if err := os.Mkdir(part, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	back(t, left, 25)
	if err := os.Link(filepath.Join(used, "dep", "index.js"), filepath.Join(dir, "a-tree-has-it")); err != nil {
		t.Fatal(err)
	}
	prunePackages(dir)
	if !isThere(newest) || !isThere(used) || isThere(old) {
		t.Fatalf("the sets left: newest %v, used %v, old %v", isThere(newest), isThere(used), isThere(old))
	}
	if isThere(left) || !isThere(fresh) {
		t.Fatalf("what a server that ended left: a day old %v, a new one %v", isThere(left), isThere(fresh))
	}
	os.Remove(fresh)
	os.Remove(filepath.Join(dir, "a-tree-has-it"))
	prunePackages(dir)
	if !isThere(newest) || isThere(used) {
		t.Fatalf("the sets left once no folder uses one: newest %v, the other %v", isThere(newest), isThere(used))
	}
	if left, _ := os.ReadDir(filepath.Dir(newest)); !slices.ContainsFunc(left, func(d os.DirEntry) bool { return d.Name() == "aa" }) || len(left) != 1 {
		t.Fatalf("left behind: %v", left)
	}
}
