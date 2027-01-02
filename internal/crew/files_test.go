package crew

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/ext/local"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A file the project needs and git does not keep comes along to every folder of the
// crew, and into no commit of it.

// withFiles is the crew with the files git does not keep that a person named.
func withFiles(c Crew, files ...string) Crew {
	c.Files = files
	return c
}

// secretRepo is a repository that ignores .env, which lies there and in its folder
// conf, which git knows nothing of.
func secretRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)
	writeFile(t, filepath.Join(dir, ".gitignore"), ".env\n")
	commitAll(t, dir, "ignores")
	if err := os.Mkdir(filepath.Join(dir, "conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".env", "conf/.env"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("KEY=one\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// fileHolds says whether the file of the folder is what it says.
func fileHolds(t *testing.T, dir, file, want string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil || string(b) != want {
		t.Fatalf("%s in %s: %q %v, not %q", file, dir, b, err, want)
	}
}

func TestAFileGitDoesNotKeepIsInEveryFolderOfTheCrew(t *testing.T) {
	dir, seen := secretRepo(t), filepath.Join(t.TempDir(), "seen")
	e, _, _ := managedEngine(t)
	// The setup and the test find both files, and say what they hold.
	reads := []string{"sh", "-c", `cat .env conf/.env >> "$1"`, "sh", seen}
	crew := withFiles(besideCrew(dir, Check{ID: "full", Argv: reads}), ".env", "conf/.env")
	crew.Manifest = &Manifest{Setup: []Check{{ID: "deps", Argv: reads}}}
	run := launchManaged(t, e, crew)
	b := attemptRunning(t, e, run.ID, "build", 1)
	fileHolds(t, b.Attempt.Worktree, ".env", "KEY=one\n")
	fileHolds(t, b.Attempt.Worktree, "conf/.env", "KEY=one\n")
	if fi, err := os.Stat(filepath.Join(b.Attempt.Worktree, ".env")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("who may read the copy: %v %v", fi, err)
	}
	if md, f := taskFileOf(t, b); !strings.Contains(md, "`.env`, `conf/.env`") || !strings.Contains(md, "Commit none of them") || len(f.Files) != 2 {
		t.Fatalf("the builder is told of %q:\n%s", f.Files, md)
	}
	// What the person, or an agent in its own folder, does to a file meanwhile
	// changes nothing for the others.
	writeFile(t, filepath.Join(dir, ".env"), "KEY=two\n")
	writeFile(t, filepath.Join(b.Attempt.Worktree, "conf/.env"), "KEY=mine\n")
	commitResult(t, e, b, "built.txt", "1\n", "built")
	fileHolds(t, attemptRunning(t, e, run.ID, "check", 1).Attempt.Worktree, ".env", "KEY=one\n")
	approve(t, e, run.ID, 1)
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	// The builder's folder, the tests' and the checker's were set up, and the tests ran.
	if b, err := os.ReadFile(seen); err != nil || string(b) != strings.Repeat("KEY=one\n", 8) {
		t.Fatalf("what the setup and the test read: %q %v", b, err)
	}
}

func TestAFileThatCannotComeAlongStopsTheStart(t *testing.T) {
	dir := secretRepo(t)
	writeFile(t, filepath.Join(dir, "large.db"), strings.Repeat("x", maxFilesBytes+1))
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _, _ := managedEngine(t)
	for file, want := range map[string]string{
		".env.local": "is not in the project's folder",
		"conf":       "is no file",
		"pipe":       "is no file",
		"README":     "git keeps",
		"large.db":   "a setup command",
		"../.env":    "a path in the project's folder",
		"/etc/hosts": "a path in the project's folder",
		"conf//.env": "a path in the project's folder",
		".GIT/HEAD":  "a path in the project's folder",
		"a\nb":       "a path in the project's folder",
	} {
		crew := withFiles(besideCrew(dir), ".env", file)
		if _, err := e.Launch(t.Context(), crew); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("a crew with %q: %v", file, err)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(dir, worktreesDir)); len(left) != 0 {
		t.Errorf("the refused starts left %v", left)
	}
	if err := withFiles(besideCrew(dir), ".env", ".env").Validate(); err == nil {
		t.Error("a file is named twice")
	}
	// A person names them with a ticket's plan: no crew that is saved, or comes from
	// elsewhere, brings any.
	if err := withFiles(besideCrew(dir), ".env").ValidateSave(); err == nil || !strings.Contains(err.Error(), "plan") {
		t.Errorf("a saved crew with files: %v", err)
	}
}

// A link the person keeps in place of the file is followed, as the project's own
// programs do.
func TestALinkedFileComesAlong(t *testing.T) {
	dir, e := secretRepo(t), (*Engine)(nil)
	real := filepath.Join(t.TempDir(), "secrets")
	writeFile(t, real, "KEY=linked\n")
	if err := errors.Join(os.Remove(filepath.Join(dir, ".env")), os.Symlink(real, filepath.Join(dir, ".env"))); err != nil {
		t.Fatal(err)
	}
	e, _, _ = managedEngine(t)
	run := launchManaged(t, e, withFiles(besideCrew(dir), ".env"))
	fileHolds(t, attemptRunning(t, e, run.ID, "build", 1).Attempt.Worktree, ".env", "KEY=linked\n")
}

func TestAResultWhoseCommitsHoldAGivenFileIsRefused(t *testing.T) {
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, withFiles(besideCrew(secretRepo(t)), ".env"))
	b := attemptRunning(t, e, run.ID, "build", 1)
	wt, start := b.Attempt.Worktree, runGit(t, b.Attempt.Worktree, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(wt, "built.txt"), "1\n")
	runGit(t, wt, "add", "-f", ".env")
	commitAll(t, wt, "built")
	with := runGit(t, wt, "rev-parse", "--short", "HEAD")
	// Taken out again by a later commit, it is in the one before all the same.
	runGit(t, wt, "rm", "-q", "--cached", ".env")
	commitAll(t, wt, "without it")
	// Nor is it a checkpoint, where the next attempt would start.
	if _, err := e.SaveCheckpoint(t.Context(), b.Attempt.SessionID, "half", "the rest", ""); !errors.Is(err, ErrReservedPath) || !strings.Contains(err.Error(), with) {
		t.Fatalf("a checkpoint whose history holds the file: %v", err)
	}
	_, err := e.SubmitResult(t.Context(), b.Attempt.SessionID, Result{Summary: "built"})
	if !errors.Is(err, ErrReservedPath) || !strings.Contains(err.Error(), ".env") || !strings.Contains(err.Error(), with) {
		t.Fatalf("a result whose history holds the file: %v", err)
	}
	runGit(t, wt, "reset", "-q", "--soft", start)
	commitAll(t, wt, "built")
	if _, err := e.SaveCheckpoint(t.Context(), b.Attempt.SessionID, "half", "the rest", ""); err != nil {
		t.Fatal(err)
	}
	submit(t, e, b.Attempt.SessionID, Result{Summary: "built"})
	attemptRunning(t, e, run.ID, "check", 1)
}

// A file that the project's git does not even ignore is no change of the agent's: its
// result is taken, and its folder goes once that is merged.
func TestAGivenFileIsNoChange(t *testing.T) {
	dir := newRepo(t)
	writeFile(t, filepath.Join(dir, "local.ini"), "a=1\n")
	e, _, ld := decisionEngineAt(t, t.TempDir())
	run := launchManaged(t, e, withFiles(besideCrew(dir, Check{ID: "full", Argv: []string{"true"}}), "local.ini"))
	b := attemptRunning(t, e, run.ID, "build", 1)
	writeFile(t, filepath.Join(b.Attempt.Worktree, "built.txt"), "1\n")
	runGit(t, b.Attempt.Worktree, "add", "built.txt")
	runGit(t, b.Attempt.Worktree, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "built")
	submit(t, e, b.Attempt.SessionID, Result{Summary: "built"})
	approve(t, e, run.ID, 1)
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	waitTreesEnded(t, e, run.ID)
	ledgerRun(t, ld, run.ID, "finished", finishedAs(ledger.OutcomeSucceeded))
	waitFake(t, "the run at rest", func() bool { return !e.busyRun(run.ID) })
	merge(t, dir, taskOf(t, e, run.ID, "build").Result.Commit)
	if err := e.tidy(t.Context(), ld, nobody, slog.New(slog.DiscardHandler), map[string]string{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if isThere(filepath.Dir(b.Attempt.Worktree)) {
		t.Fatal("the merged run's folder is still there")
	}
	fileHolds(t, dir, "local.ini", "a=1\n")
}

// A preview has them too: of a run that Conductor holds, as the run read them; of one
// that it knows from its records alone, as they are now.
func TestAPreviewHasTheFilesToo(t *testing.T) {
	dir := secretRepo(t)
	e, fl, l := managedEngine(t)
	run, ts := candidateOf(t, e, l, withFiles(repoManifestCrew(dir, previewManifest(), work("build", "lead")), ".env"))
	checkout := ts.Attempt.Worktree + ".preview"
	shows := func(seq int, want string) {
		t.Helper()
		openPreview(t, e, run.ID)
		l.previewWhen(t, run.ID, "build", 1, seq, "ready", previewReadyRow)
		fileHolds(t, checkout, ".env", want)
		if err := e.ClosePreview(run.ID, "build", 1, seq); err != nil {
			t.Fatal(err)
		}
		l.previewWhen(t, run.ID, "build", 1, seq, "ended", previewEndedRow)
		waitFake(t, "the preview dropped", func() bool { return !previewHeld(e, run.ID, "build", 1) && previewContext(e, run.ID) == nil })
	}
	writeFile(t, filepath.Join(dir, ".env"), "KEY=two\n")
	shows(1, "KEY=one\n")
	runGit(t, dir, "worktree", "remove", "--force", checkout)
	evict(t, e, fl, run, ts)
	shows(2, "KEY=two\n")
	if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.OpenPreview(t.Context(), run.ID, "build", 1, "admin"); !errors.Is(err, ErrPreviewRefused) || !strings.Contains(err.Error(), `".env" is not in the project's folder`) {
		t.Fatalf("a preview without a file that it needs: %v", err)
	}
}

// A run that goes on reads the files as they are then, and takes a test that passed over
// only where they are the same.
func TestARunThatGoesOnReadsItsFilesAgain(t *testing.T) {
	dir, count := secretRepo(t), filepath.Join(t.TempDir(), "count")
	e, _, _ := managedEngine(t)
	full := Check{ID: "full", Argv: []string{"sh", "-c", `cat .env >> "$1"`, "sh", count}}
	again := func(want string) {
		t.Helper()
		run := launchManaged(t, e, withFiles(besideCrew(dir, full), ".env"))
		attemptRunning(t, e, run.ID, "build", 1)
		stopRun(t, e, run.ID)
		next := continueRun(t, e, run.ID)
		b := attemptRunning(t, e, next.ID, "build", 2)
		commitResult(t, e, b, "built.txt", "1\n", "built")
		approve(t, e, next.ID, 1)
		waitOutcome(t, e, next.ID, ledger.OutcomeSucceeded)
		fileHolds(t, filepath.Dir(count), "count", want)
	}
	again("KEY=one\n")
	again("KEY=one\n")
	writeFile(t, filepath.Join(dir, ".env"), "KEY=two\n")
	again("KEY=one\nKEY=two\n")

	run := launchManaged(t, e, withFiles(besideCrew(dir, full), ".env"))
	attemptRunning(t, e, run.ID, "build", 1)
	stopRun(t, e, run.ID)
	if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ContinueRun(t.Context(), run.ID, ""); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), ".env") {
		t.Fatalf("a run that goes on without its file: %v", err)
	}
	writeFile(t, filepath.Join(dir, ".env"), "KEY=back\n")
	fileHolds(t, attemptRunning(t, e, continueRun(t, e, run.ID).ID, "build", 2).Attempt.Worktree, ".env", "KEY=back\n")
}

// A result whose tests had ended is tested again where its files hold something else by
// then, before its check begins: by those it passed with, however often the run stopped
// since.
func TestARunThatGoesOnTestsWithTheFilesOfThen(t *testing.T) {
	dir, count := secretRepo(t), filepath.Join(t.TempDir(), "count")
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, withFiles(besideCrew(dir, Check{ID: "full", Argv: []string{"sh", "-c", `cat .env >> "$1"`, "sh", count}}), ".env"))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
	attemptRunning(t, e, run.ID, "check", 1)
	waitTaskWhere(t, e, run.ID, "build", "tested", func(ts TaskState) bool { return ts.Result != nil && ts.Result.Tests[0].State == TestPassed })
	pauseRun(t, e, run.ID, true)
	stopRun(t, e, run.ID)
	writeFile(t, filepath.Join(dir, ".env"), "KEY=two\n")
	between := continueRun(t, e, run.ID)
	stopRun(t, e, between.ID)
	next := continueRun(t, e, between.ID)
	pauseRun(t, e, next.ID, false)
	approve(t, e, next.ID, 2)
	waitOutcome(t, e, next.ID, ledger.OutcomeSucceeded)
	fileHolds(t, filepath.Dir(count), "count", "KEY=one\nKEY=two\n")
	// So does one that had ended, however often, and its check looks again, at all of it,
	// also where the run stops under it: what the one before said is of the files of then.
	goesOn := func(check int) {
		t.Helper()
		next = continueRun(t, e, next.ID)
		if _, f := taskFileOf(t, attemptRunning(t, e, next.ID, "check", check)); f.Before != nil {
			t.Fatalf("attempt %d of the check goes by the one before: %+v", check, f.Before)
		}
	}
	writeFile(t, filepath.Join(dir, ".env"), "KEY=three\n")
	goesOn(3)
	stopRun(t, e, next.ID)
	goesOn(4)
	approve(t, e, next.ID, 4)
	waitOutcome(t, e, next.ID, ledger.OutcomeSucceeded)
	writeFile(t, filepath.Join(dir, ".env"), "KEY=four\n")
	goesOn(5)
	approve(t, e, next.ID, 5)
	waitOutcome(t, e, next.ID, ledger.OutcomeSucceeded)
	waitOutcome(t, e, continueRun(t, e, next.ID).ID, ledger.OutcomeSucceeded)
	fileHolds(t, filepath.Dir(count), "count", "KEY=one\nKEY=two\nKEY=three\nKEY=four\n")
}

// What says that the work builds runs again too, where that is all there is.
func TestARunThatGoesOnBuildsWithTheFilesOfThen(t *testing.T) {
	dir, count := secretRepo(t), filepath.Join(t.TempDir(), "count")
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, withFiles(besideCrew(dir, Check{ID: "compiles", Argv: []string{"sh", "-c", `cat .env >> "$1"`, "sh", count}, Builds: true}), ".env"))
	commitResult(t, e, attemptRunning(t, e, run.ID, "build", 1), "built.txt", "1\n", "built")
	attemptRunning(t, e, run.ID, "check", 1)
	stopRun(t, e, run.ID)
	writeFile(t, filepath.Join(dir, ".env"), "KEY=two\n")
	attemptRunning(t, e, continueRun(t, e, run.ID).ID, "check", 2)
	fileHolds(t, filepath.Dir(count), "count", "KEY=one\nKEY=two\n")
}

// What git keeps in a folder stays, and nothing is written outside of it.
func TestAGivenFileNeverTakesAnothersPlace(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	r := &run{brought: []aFile{{path: "kept", mode: 0o600, data: []byte("given\n")}, {path: "new/one", mode: 0o600, data: []byte("given\n")}}}
	writeFile(t, filepath.Join(dir, "kept"), "git's\n")
	if err := r.give(dir); err != nil {
		t.Fatal(err)
	}
	fileHolds(t, dir, "kept", "git's\n")
	fileHolds(t, dir, "new/one", "given\n")
	if err := os.Symlink(out, filepath.Join(dir, "away")); err != nil {
		t.Fatal(err)
	}
	r.brought = []aFile{{path: "away/one", mode: 0o600, data: []byte("given\n")}}
	if err := r.give(dir); err == nil {
		t.Error("a file went through a link out of the folder")
	}
	if _, err := os.Lstat(filepath.Join(out, "one")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("outside of it: %v", err)
	}
}

// A project whose tests are in one of its folders: the command goes there as a person
// types it, with no shell, and everything that shows it writes it so.
func TestACommandRunsInAFolderOfTheProject(t *testing.T) {
	dir := newRepo(t)
	if err := os.Mkdir(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "web", "tests.sh"), "echo \"$PWD|$1\"; exit $2\n")
	commitAll(t, dir, "tests")
	e, _, l := managedEngine(t)
	crew := besideCrew(dir, Check{ID: "web", Argv: []string{"cd", "web", "&&", "sh", "tests.sh", "a b", "0"}})
	run := launchManaged(t, e, crew)
	b := attemptRunning(t, e, run.ID, "build", 1)
	if md, _ := taskFileOf(t, b); !strings.Contains(md, "- web: `cd web && sh tests.sh 'a b' 0`") {
		t.Errorf("the builder is told:\n%s", md)
	}
	commitResult(t, e, b, "built.txt", "1\n", "built")
	approve(t, e, run.ID, 1)
	waitOutcome(t, e, run.ID, ledger.OutcomeSucceeded)
	if got := string(receipts(l, run.ID, "build", 1)[0].Log); !strings.HasSuffix(strings.TrimSpace(got), "/web|a b") {
		t.Errorf("where the test ran, and with what: %q", got)
	}
	for name, to := range map[string]string{"site": "web", "out": t.TempDir()} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		argv []string
		err  string
	}{
		{[]string{"cd", "site", "&&", "sh", "tests.sh", "a", "1"}, ""},
		{[]string{"cd", "out", "&&", "true"}, `cd goes into a folder of the project, and "out" is none`},
		{[]string{"cd", "wbe", "&&", "true"}, `cd goes into a folder of the project, and "wbe" is none`},
		{[]string{"cd", "..", "&&", "true"}, `cd goes into a folder of the project, and ".." is none`},
		{[]string{"cd", "/tmp", "&&", "true"}, `cd goes into a folder of the project, and "/tmp" is none`},
		{[]string{"cd", "web", "&&", "true", "&&", "false"}, `one command follows cd "web"`},
	} {
		if res := e.runCommand(t.Context(), runOf(t, e, run.ID), ext.ProcessRef{}, dir, c.argv, time.Minute, cmdEnv{}, io.Discard, nil); (res.Exit == -1) != (c.err != "") || !strings.Contains(res.Err, c.err) {
			t.Errorf("%q: %+v", c.argv, res)
		}
	}
	// On another machine the folder is that machine's to find.
	away := runOf(t, e, run.ID)
	away.rt = &sessiontest.FakeRuntime{Base: local.Native()}
	if res := e.runCommand(t.Context(), away, ext.ProcessRef{}, dir, []string{"cd", "there", "&&", "true"}, time.Minute, cmdEnv{}, io.Discard, nil); strings.Contains(res.Err, "is none") {
		t.Errorf("a folder of another machine is looked for here: %+v", res)
	}
	// A project in a folder of its repository reaches another by a link of the repository's.
	if err := os.Mkdir(filepath.Join(dir, "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "shop", "app.txt"), "x\n")
	for name, to := range map[string]string{"web": "../web", "out": "../out"} {
		if err := os.Symlink(to, filepath.Join(dir, "shop", name)); err != nil {
			t.Fatal(err)
		}
	}
	for at, want := range map[string]bool{"web": true, "out": false, "app.txt": false} {
		if got := isFolderIn(filepath.Join(dir, "shop"), "shop/", at); got != want {
			t.Errorf("shop/%s is a folder of the checkout: %v", at, got)
		}
	}
	if at, confirm, ok := npmInstall([]string{"cd", "web", "&&", "npm", "ci"}); !ok || at != "web" || !slices.Equal(confirm[:5], []string{"cd", "web", "&&", "npm", "install"}) {
		t.Errorf("the packages of a folder: %q %q %v", at, confirm, ok)
	}
	if _, _, ok := npmInstall([]string{"cd", "../x", "&&", "npm", "ci"}); ok {
		t.Error("packages outside of the project are shared")
	}
}

// What is left to the project's CI is said to both agents, and nobody runs it.
func TestTheAgentsAreToldWhatIsLeftToTheCI(t *testing.T) {
	e, _, _ := managedEngine(t)
	crew := besideCrew(newRepo(t))
	crew.CI = []string{"npx playwright test, all browsers", "the load test"}
	run := launchManaged(t, e, crew)
	b := attemptRunning(t, e, run.ID, "build", 1)
	commitResult(t, e, b, "built.txt", "1\n", "built")
	for _, ts := range []TaskState{b, attemptRunning(t, e, run.ID, "check", 1)} {
		if md, f := taskFileOf(t, ts); !strings.Contains(md, "left to the project's own CI: npx playwright test, all browsers; the load test. That they have not run is no fault of the work.") || len(f.CI) != 2 {
			t.Errorf("%s is told %q:\n%s", ts.ID, f.CI, md)
		}
	}
	// A run whose record is gone says it from the ledger.
	if rec := Recovered(Run{}, Loaded{Run: ledger.RunRow{ID: run.ID, CrewID: crew.ID, Crew: crewAsLaunched(crew), State: ledger.RunInterrupted}}); !slices.Equal(rec.CI, crew.CI) {
		t.Errorf("the run as its ledger has it: %q", rec.CI)
	}
	for _, ci := range [][]string{{" "}, {"two\nlines"}, {strings.Repeat("x", maxNamed)}} {
		if crew.CI = ci; crew.Validate() == nil {
			t.Errorf("a crew with %.20q left to the CI is taken", ci)
		}
	}
	if crew.CI = []string{"all"}; crew.ValidateSave() == nil {
		t.Error("a saved crew leaves tests to a CI")
	}
}
