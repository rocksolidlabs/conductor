package crew

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// smallNpm puts a small npm before the real one on PATH, and returns what
// reads the commands it was given. ci installs the package left as the lock
// words it, with a link in .bin, a tool's own folder and a cache, and then
// the list npm writes last; a lock that says patched has the project's own
// script write into the package after that. install confirms, and fails for a
// lock that says so. version answers version, as the file there says.
func smallNpm(t *testing.T) (calls func() []string, version string) {
	t.Helper()
	bin := t.TempDir()
	log, version := filepath.Join(bin, "log"), filepath.Join(bin, "version")
	writeFile(t, version, `{"npm":"11.0.0","node":"25.0.0"}`)
	writeFile(t, filepath.Join(bin, "npm"), `#!/bin/sh
if [ "$1" = version ]; then cat "`+version+`"; exit 0; fi
if [ "$1" = --prefix ]; then cd "$2" || exit 9; shift 2; fi
echo "$*" >> "`+log+`"
case "$1" in
ci)
  sleep 0.2
  rm -rf node_modules
  mkdir -p node_modules/left node_modules/.bin node_modules/.prisma node_modules/.cache
  cat package-lock.json > node_modules/left/index.js
  echo own > node_modules/.prisma/client.js
  echo cache > node_modules/.cache/x
  ln -s ../left/index.js node_modules/.bin/left
  echo '{}' > node_modules/.package-lock.json
  if grep -q patched package-lock.json; then sleep 0.05; echo patched >> node_modules/left/index.js; fi ;;
install)
  if grep -q refused package-lock.json; then echo "npm: refused" >&2; exit 1; fi ;;
esac
`)
	if err := os.Chmod(filepath.Join(bin, "npm"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		b, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}, version
}

// npmRepo is a repository whose web folder has a package list with the lock
// given.
func npmRepo(t *testing.T, lock string) string {
	t.Helper()
	dir := newRepo(t)
	if err := os.Mkdir(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "web", "package.json"), `{"name":"web"}`)
	writeFile(t, filepath.Join(dir, "web", "package-lock.json"), lock)
	writeFile(t, filepath.Join(dir, ".gitignore"), "node_modules/\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "the app")
	return dir
}

// webDeps is the setup step of a project whose packages are in web.
var webDeps = Manifest{Setup: []Check{{ID: "deps", Argv: []string{"npm", "--prefix", "web", "ci"}}}}

const (
	installed = "ci"
	confirmed = "install --no-save --prefer-offline --no-audit --no-fund"
)

func inWeb(tree, name string) string { return filepath.Join(tree, "web", "node_modules", name) }

// shared reports whether a and b are one package's file, shared: two names of
// it, or, on macOS, where shareFile makes a clone, a file that is there.
func shared(t *testing.T, a, b string) bool {
	return oneFile(t, a, b) || runtime.GOOS == "darwin"
}

// oneFile reports whether a and b are two names of one file.
func oneFile(t *testing.T, a, b string) bool {
	t.Helper()
	x, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(x, y)
}

// The packages a tree installed are the next tree's too: npm installs them
// once, in the first, and the second is given the same files, which npm
// confirms. Its receipt is the command that ran. A folder a tool keeps for
// itself beside them is copied, and a cache is not.
func TestTheNextTreeSharesTheInstalledPackages(t *testing.T) {
	calls, _ := smallNpm(t)
	dir := npmRepo(t, "one")
	e, _, l := managedEngine(t)
	run := launchManaged(t, e, repoManifestCrew(dir, webDeps, work("build", "lead")))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	sums, _ := filepath.Glob(filepath.Join(dir, packagesDir, "*", "*", setSum))
	if len(sums) != 1 {
		t.Fatalf("the sets: %v", sums)
	}
	back(t, sums[0], 48)
	commitResult(t, e, a, "built.txt", "yes\n", "built")
	waitTask(t, e, run.ID, "build", ledger.TaskSucceeded, 1)
	if got := calls(); !slices.Equal(got, []string{installed, confirmed}) {
		t.Fatalf("npm was asked: %q", got)
	}
	if unused(sums[0]) > time.Hour {
		t.Fatal("the set is not known to be used")
	}
	wt, check := a.Attempt.Worktree, a.Attempt.Worktree+".check"
	if !shared(t, inWeb(wt, "left/index.js"), inWeb(check, "left/index.js")) {
		t.Fatal("the checkout has a copy of the package of its own")
	}
	if link, err := os.Readlink(inWeb(check, ".bin/left")); err != nil || link != "../left/index.js" {
		t.Fatalf("the package's command: %q, %v", link, err)
	}
	if oneFile(t, inWeb(wt, ".prisma/client.js"), inWeb(check, ".prisma/client.js")) || oneFile(t, inWeb(wt, npmList), inWeb(check, npmList)) {
		t.Fatal("what tools and npm write in place is shared")
	}
	if _, err := os.Stat(inWeb(check, ".cache")); err == nil {
		t.Fatal("the cache came along")
	}
	second, ok := rowOf(l.stepRows(run.ID, "build", 1), "deps", 2)
	if want := append([]string{"npm", "--prefix", "web"}, strings.Fields(confirmed)...); !ok || second.Dir != check || !slices.Equal(second.Argv, want) || second.Error != "" {
		t.Fatalf("the checkout's receipt: %+v", second)
	}
	if out := runGit(t, dir, "status", "--porcelain"); out != "" {
		t.Fatalf("the project's own folder shows it: %s", out)
	}
	// What reads the whole project, a test runner or a linter, passes over
	// each folder called node_modules, and so meets no package.
	if err := filepath.WalkDir(filepath.Join(dir, ".conductor"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if err == nil && d.Name() == "left" {
			t.Errorf("%s is read as the project's own", p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stopRun(t, e, run.ID)
}

// Two trees made at the same time install once: the second waits for the
// first.
func TestTwoTreesAtOnceInstallOnce(t *testing.T) {
	calls, _ := smallNpm(t)
	dir := npmRepo(t, "one")
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoManifestCrew(dir, webDeps, work("a", "one"), work("b", "two")))
	waitAttempt(t, e, run.ID, "a", ledger.AttemptRunning)
	waitAttempt(t, e, run.ID, "b", ledger.AttemptRunning)
	if got := calls(); !slices.Equal(got, []string{installed, confirmed}) {
		t.Fatalf("npm was asked: %q", got)
	}
	stopRun(t, e, run.ID)
}

// A changed package list is another set, installed once, and so is another
// npm or Node.js: the tree of a result that changed the list installs, and
// the next attempt from that result shares what it installed.
func TestAChangedPackageListIsInstalledOnce(t *testing.T) {
	calls, version := smallNpm(t)
	dir := npmRepo(t, "one")
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoManifestCrew(dir, webDeps, work("build", "lead"), work("next", "lead", "build")))
	a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	commitResult(t, e, a, "web/package-lock.json", "two", "another package")
	waitTask(t, e, run.ID, "build", ledger.TaskSucceeded, 1)
	b := waitAttempt(t, e, run.ID, "next", ledger.AttemptRunning)
	if got := calls(); !slices.Equal(got, []string{installed, installed, confirmed}) {
		t.Fatalf("npm was asked: %q", got)
	}
	if got, _ := os.ReadFile(inWeb(b.Attempt.Worktree, "left/index.js")); string(got) != "two" {
		t.Fatalf("the next tree's package: %q", got)
	}
	if got, _ := os.ReadFile(inWeb(a.Attempt.Worktree, "left/index.js")); string(got) != "one" {
		t.Fatalf("the first tree's package changed: %q", got)
	}
	writeFile(t, version, `{"npm":"11.0.0","node":"26.0.0"}`)
	commitResult(t, e, b, "built.txt", "yes\n", "built")
	waitTask(t, e, run.ID, "next", ledger.TaskSucceeded, 1)
	if got := calls(); len(got) != 4 || got[3] != installed {
		t.Fatalf("npm was asked after the change of Node.js: %q", got)
	}
	stopRun(t, e, run.ID)
}

// A set that is not as npm left it, byte for byte, serves nobody: a package's
// file written in place, whatever time it bears, and one gone from the set
// make the next tree install its own.
func TestAPackageChangedInPlaceIsNotHandedOn(t *testing.T) {
	mend := func(t *testing.T, set string) string {
		f := filepath.Join(set, "left/index.js")
		if err := os.WriteFile(f, []byte("our"), 0o644); err != nil {
			t.Fatal(err)
		}
		return f
	}
	for name, change := range map[string]func(t *testing.T, set string){
		"written": func(t *testing.T, set string) { back(t, mend(t, set), -1) },
		"written with the time it had": func(t *testing.T, set string) {
			was, err := os.Stat(filepath.Join(set, "left/index.js"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(mend(t, set), was.ModTime(), was.ModTime()); err != nil {
				t.Fatal(err)
			}
		},
		"gone": func(t *testing.T, set string) { os.Remove(filepath.Join(set, "left/index.js")) },
	} {
		t.Run(name, func(t *testing.T) {
			calls, _ := smallNpm(t)
			dir := npmRepo(t, "one")
			e, _, _ := managedEngine(t)
			run := launchManaged(t, e, repoManifestCrew(dir, webDeps, work("build", "lead")))
			a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
			sets, _ := filepath.Glob(filepath.Join(dir, packagesDir, "*", "*"))
			if len(sets) != 1 {
				t.Fatalf("the sets: %v", sets)
			}
			change(t, sets[0])
			commitResult(t, e, a, "built.txt", "yes\n", "built")
			waitTask(t, e, run.ID, "build", ledger.TaskSucceeded, 1)
			if got := calls(); !slices.Equal(got, []string{installed, installed}) {
				t.Fatalf("npm was asked: %q", got)
			}
			if got, _ := os.ReadFile(inWeb(a.Attempt.Worktree+".check", "left/index.js")); string(got) != "one" {
				t.Fatalf("the checkout's package: %q", got)
			}
			stopRun(t, e, run.ID)
		})
	}
}

// A project whose packages cannot be shared installs in every tree, as its
// manifest says, and nothing fails: one whose own script writes into them,
// and one whose shared packages npm does not confirm.
func TestPackagesThatCannotBeSharedAreInstalled(t *testing.T) {
	for lock, want := range map[string][]string{
		"patched": {installed, installed},
		"refused": {installed, confirmed, installed},
	} {
		t.Run(lock, func(t *testing.T) {
			calls, _ := smallNpm(t)
			dir := npmRepo(t, lock)
			e, _, _ := managedEngine(t)
			run := launchManaged(t, e, repoManifestCrew(dir, webDeps, work("build", "lead")))
			a := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
			commitResult(t, e, a, "built.txt", "yes\n", "built")
			waitTask(t, e, run.ID, "build", ledger.TaskSucceeded, 1)
			if got := calls(); !slices.Equal(got, want) {
				t.Fatalf("npm was asked: %q", got)
			}
			if oneFile(t, inWeb(a.Attempt.Worktree, "left/index.js"), inWeb(a.Attempt.Worktree+".check", "left/index.js")) {
				t.Fatal("the package is shared")
			}
			stopRun(t, e, run.ID)
		})
	}
}

// What is an npm install, where it installs, and the command that confirms
// it: any other command, one that names a package, and one outside the tree
// run as they are written.
func TestWhatIsAnNpmInstall(t *testing.T) {
	more := " --no-save --prefer-offline --no-audit --no-fund"
	for line, want := range map[string][2]string{
		"npm ci":                         {".", "npm install" + more},
		"npm --prefix web ci":            {"web", "npm --prefix web install" + more},
		"npm ci --prefix=web/app":        {"web/app", "npm install --prefix=web/app" + more},
		"npm -C web install --omit=dev":  {"web", "npm -C web install --omit=dev" + more},
		"npm clean-install --no-audit":   {".", "npm install --no-audit" + more},
		"npm i":                          {".", "npm install" + more},
		"npm install left":               {},
		"npm install --workspace web":    {},
		"npm run build":                  {},
		"npm --prefix ../other ci":       {},
		"npm --prefix /srv/app ci":       {},
		"npm --prefix":                   {},
		"npm":                            {},
		"npx playwright install":         {},
		"sh -c npm":                      {},
		"npm --prefix web ci && npm run": {},
	} {
		dir, confirm, ok := npmInstall(strings.Fields(line))
		if ok != (want[1] != "") || (ok && (dir != want[0] || strings.Join(confirm, " ") != want[1])) {
			t.Errorf("%s: %q %q %v", line, dir, confirm, ok)
		}
	}
}

// With the npm of this machine: a second tree is given the packages, npm
// finds nothing to do in it, and what an agent then removes and adds there
// changes no other tree and not the set.
func TestAnAgentsPackagesAreItsTreesAlone(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("no npm on this machine")
	}
	npm := func(dir string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "npm", append(args, "--offline", "--no-audit", "--no-fund")...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("npm %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	dir := newRepo(t)
	web := filepath.Join(dir, "web")
	if err := os.Mkdir(web, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"left", "right", "more"} {
		src := t.TempDir()
		writeFile(t, filepath.Join(src, "package.json"), fmt.Sprintf(`{"name":%q,"version":"1.0.0","bin":"cli.js"}`, name))
		writeFile(t, filepath.Join(src, "cli.js"), "#!/usr/bin/env node\nconsole.log('"+name+"')\n")
		npm(web, "pack", src)
	}
	writeFile(t, filepath.Join(web, "package.json"), `{"name":"web","private":true,"scripts":{"postinstall":"node -e \"require('fs').writeFileSync('prepared','yes')\""}}`)
	npm(web, "install", "./left-1.0.0.tgz", "./right-1.0.0.tgz")
	writeFile(t, filepath.Join(dir, ".gitignore"), "node_modules/\nprepared\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "the app")
	e, _, _ := managedEngine(t)
	run := launchManaged(t, e, repoManifestCrew(dir, webDeps, work("a", "one"), work("b", "two")))
	ready := func(ts TaskState) bool { return ts.Attempt != nil && ts.Attempt.State == ledger.AttemptRunning }
	a, b := TaskState{}, TaskState{}
	waitFor := func(id string) TaskState {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if ts := taskOf(t, e, run.ID, id); ready(ts) {
				return ts
			}
		}
		t.Fatalf("no tree for %s: %+v", id, taskOf(t, e, run.ID, id))
		return TaskState{}
	}
	a, b = waitFor("a"), waitFor("b")
	one, two := a.Attempt.Worktree, b.Attempt.Worktree
	if !shared(t, inWeb(one, "left/cli.js"), inWeb(two, "left/cli.js")) {
		t.Fatal("the second tree has its own copies")
	}
	for _, tree := range []string{one, two} {
		if _, err := os.Stat(filepath.Join(tree, "web", "prepared")); err != nil {
			t.Fatalf("the project's own script did not run in %s: %v", tree, err)
		}
	}
	files := func(root string) string {
		out, err := exec.Command("sh", "-c", `cd "$0" && find . -type f -exec sha256sum {} + | sort -k2`, root).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	sets, err := filepath.Glob(filepath.Join(dir, packagesDir, "*", "*"))
	if err != nil || len(sets) != 1 {
		t.Fatalf("the sets: %v %v", sets, err)
	}
	before, set := files(filepath.Join(one, "web", "node_modules")), files(sets[0])
	npm(filepath.Join(two, "web"), "uninstall", "left")
	npm(filepath.Join(two, "web"), "install", "./more-1.0.0.tgz")
	if _, err := os.Stat(inWeb(two, "left")); err == nil {
		t.Fatal("left is still in the tree it was removed from")
	}
	if _, err := os.Stat(inWeb(two, "more/cli.js")); err != nil {
		t.Fatal(err)
	}
	if got := files(filepath.Join(one, "web", "node_modules")); got != before {
		t.Fatalf("the other tree changed:\n%s\nwas\n%s", got, before)
	}
	if got := files(sets[0]); got != set {
		t.Fatalf("the set changed:\n%s\nwas\n%s", got, set)
	}
	stopRun(t, e, run.ID)
}
