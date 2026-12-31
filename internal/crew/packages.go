package crew

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// The npm packages of a project are installed once and shared by its trees.
//
// A setup step that is an npm install runs as the manifest says in the first
// tree that asks for its packages. They are kept from there as a set, under
// .conductor/packages beside the worktrees. The next tree that asks for the
// same is given the set: each package file is one more name of the set's own
// file (a hard link), so it takes no room, and npm then confirms the tree and
// runs the project's own scripts (npm install --no-save), in seconds. npm
// never writes into a package's file, it puts another in its place, so what
// an agent adds or removes in its tree changes no other.
//
// The same is: the command, the versions of npm and Node.js, and every
// package list under its folder (packageSet). A set is only handed on as npm
// left it: a file in it newer than the list npm writes last was written by
// something else, and the set is dropped (sharePackages). A tree that cannot
// share installs as its manifest says. pnpm and Bun share by themselves.

// packagesDir is where the sets are, under the crew's working directory:
// <the command>/<what it installs>, each the content of a node_modules, and
// under that name, which what reads a whole project passes over.
var packagesDir = filepath.Join(".conductor", "packages", "node_modules")

// npmList is the list npm writes into node_modules once it has installed.
const npmList = ".package-lock.json"

// npmInstall reads argv as an npm install of a package list, in dir under
// the working directory, and gives the command that has npm confirm packages
// that are there already. It is none for any other command, for one that
// names a package, and for a folder outside the working directory.
func npmInstall(argv []string) (dir string, confirm []string, ok bool) {
	if len(argv) < 2 || argv[0] != "npm" {
		return "", nil, false
	}
	dir, confirm = ".", slices.Clone(argv)
	for i := 1; i < len(argv); i++ {
		at, given := strings.CutPrefix(argv[i], "--prefix=")
		switch {
		case given:
			dir = at
		case (argv[i] == "--prefix" || argv[i] == "-C") && i+1 < len(argv):
			i++
			dir = argv[i]
		case strings.HasPrefix(argv[i], "-"):
		case !ok && slices.Contains([]string{"ci", "clean-install", "install", "i"}, argv[i]):
			confirm[i], ok = "install", true
		default:
			return "", nil, false
		}
	}
	return dir, append(confirm, "--no-save", "--prefer-offline", "--no-audit", "--no-fund"), ok && filepath.IsLocal(dir)
}

// packageSet is the packages a setup step installs in a tree: dir the set
// they are shared from, there or to be made, modules their node_modules in
// the tree, and confirm the command that has npm confirm them there.
type packageSet struct {
	dir, modules string
	confirm      []string
}

// packageSet is the set of the setup step ch of t, false for a step that
// installs none: not an npm install, no lock beside its package list,
// packages in the tree already, or a tree on another machine. git lists the
// package lists by their content, those of a workspace's members with them.
func (e *Engine) packageSet(ctx context.Context, r *run, a *attempt, t *tree, ch Check) (packageSet, bool) {
	at, confirm, ok := npmInstall(ch.Argv)
	if !ok || r.rt.Where() != ext.WhereNative || checkMemberDir(t.cwd, at) != nil {
		return packageSet{}, false
	}
	s := packageSet{modules: filepath.Join(t.cwd, at, "node_modules"), confirm: confirm}
	if _, err := os.Lstat(s.modules); !errors.Is(err, fs.ErrNotExist) {
		return packageSet{}, false
	}
	lists, err := git(ctx, filepath.Dir(s.modules), "ls-files", "-s", "--", ":(glob)**/package.json", ":(glob)**/package-lock.json", ":(glob)**/npm-shrinkwrap.json", ":(glob)**/.npmrc")
	if err != nil || (!strings.Contains(lists, "\tpackage-lock.json\n") && !strings.Contains(lists, "\tnpm-shrinkwrap.json\n")) {
		return packageSet{}, false
	}
	var versions bytes.Buffer
	if res := e.runCommand(ctx, r, procRef(r, a, t.kind), t.cwd, []string{"npm", "version", "--json"}, time.Minute, t.env(r.id), &versions, nil); res.Exit != 0 {
		return packageSet{}, false
	}
	sum := func(parts ...string) string {
		h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
		return hex.EncodeToString(h[:16])
	}
	command := strings.Join(ch.Argv, "\x00")
	s.dir = filepath.Join(r.cwd, packagesDir, sum(command), sum(command, runtime.GOOS, runtime.GOARCH, versions.String(), lists))
	return s, true
}

// setUp runs the setup step ch of t's manifest: an npm install shares its
// packages (packageSet), and any other step runs as it is written. The first
// tree to ask for a set installs it, and another that asks meanwhile waits
// for it.
func (e *Engine) setUp(ctx context.Context, r *run, a *attempt, t *tree, ch Check) error {
	s, ok := e.packageSet(ctx, r, a, t, ch)
	if ok {
		done, err := e.installing(ctx, s.dir)
		if err != nil {
			return fmt.Errorf("%s was not run: %w", ch.ID, err)
		}
		if _, err := os.Stat(s.dir); err != nil {
			defer done()
			_, err := e.runStep(ctx, r, a, t, ledger.PhaseSetup, ch, 0)
			if err == nil {
				if err := s.keep(); err != nil {
					e.mu.Lock()
					r.note(session.ActivityStatus, "task %s: attempt %d: the packages of %s are not shared: %v", a.t.def.ID, a.n, ch.ID, err)
					e.mu.Unlock()
				}
			}
			return err
		}
		done()
		if sharePackages(s.dir, s.modules) == nil {
			confirm := ch
			confirm.Argv = s.confirm
			if _, err := e.runStep(ctx, r, a, t, ledger.PhaseSetup, confirm, 0); err == nil || ctx.Err() != nil {
				return err
			}
		}
		// Not as npm left it, or not what npm wants here: nobody is handed
		// it again, and this tree installs its own.
		dropPackages(s.dir)
		if err := os.RemoveAll(s.modules); err != nil {
			return err
		}
	}
	_, err := e.runStep(ctx, r, a, t, ledger.PhaseSetup, ch, 0)
	return err
}

// installing waits until no other tree is installing the set dir, and holds
// it until done is called.
func (e *Engine) installing(ctx context.Context, dir string) (done func(), err error) {
	e.mu.Lock()
	if e.installs == nil {
		e.installs = map[string]chan struct{}{}
	}
	hold := e.installs[dir]
	if hold == nil {
		hold = make(chan struct{}, 1)
		e.installs[dir] = hold
	}
	e.mu.Unlock()
	select {
	case hold <- struct{}{}:
		return func() { <-hold }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// keep makes the set of the packages npm just installed in the tree, whole
// or not at all.
func (s packageSet) keep() error {
	if err := os.MkdirAll(filepath.Dir(s.dir), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(s.dir), ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	whole := filepath.Join(tmp, "set")
	if err := sharePackages(s.modules, whole); err != nil {
		return err
	}
	return os.Rename(whole, s.dir)
}

// dropPackages removes a set, out of its place first: a tree being given it
// finds the rest gone and installs its own, never a part of it.
func dropPackages(dir string) {
	if tmp, err := os.MkdirTemp(filepath.Dir(dir), ".gone-"); err == nil {
		_ = os.Rename(dir, filepath.Join(tmp, "set"))
		_ = os.RemoveAll(tmp)
	}
}

// sharePackages makes to the packages at from: its folders made, its links
// made again, and each package's file one more name of the same file. What a
// tool or npm keeps beside the packages and writes in place, npm's own list
// last, is copied, and a tool's cache is left out. It fails for a package's
// file newer than the list: npm wrote the list once it had installed, so
// something else wrote the file.
func sharePackages(from, to string) error {
	list, err := os.Stat(filepath.Join(from, npmList))
	if err != nil {
		return err
	}
	if err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		switch {
		case top == ".cache" || strings.HasPrefix(top, ".vite"):
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case d.IsDir():
			return os.Mkdir(dst, 0o755)
		case d.Type() == fs.ModeSymlink:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if filepath.IsAbs(target) {
				return fmt.Errorf("%s is a link to %s", rel, target)
			}
			return os.Symlink(target, dst)
		case rel == npmList:
			return nil
		case strings.HasPrefix(top, "."):
			return copyFile(p, dst)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(list.ModTime()) {
			return fmt.Errorf("%s was written after npm installed it", rel)
		}
		return os.Link(p, dst)
	}); err != nil {
		return err
	}
	return copyFile(filepath.Join(from, npmList), filepath.Join(to, npmList))
}

// copyFile makes to a copy of the file at from, with its mode.
func copyFile(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, info.Mode().Perm())
}

// prunePackages removes the sets under the crew's working directory cwd that
// no tree uses any more: of each command's sets the newest stays, for the
// next crew, and so does one with a file some tree still has. What a server
// that ended left half made or half removed goes a day later.
func prunePackages(cwd string) {
	parts, _ := filepath.Glob(filepath.Join(cwd, packagesDir, "*", ".*-*"))
	for _, part := range parts {
		if info, err := os.Lstat(part); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.RemoveAll(part)
		}
	}
	commands, _ := filepath.Glob(filepath.Join(cwd, packagesDir, "*"))
	for _, command := range commands {
		sets, _ := filepath.Glob(filepath.Join(command, "[0-9a-f]*", npmList))
		made := func(list string) time.Time {
			info, err := os.Stat(list)
			if err != nil {
				return time.Time{}
			}
			return info.ModTime()
		}
		slices.SortFunc(sets, func(a, b string) int { return made(b).Compare(made(a)) })
		for _, list := range sets[min(1, len(sets)):] {
			if dir := filepath.Dir(list); !packagesUsed(dir) {
				dropPackages(dir)
			}
		}
	}
}

// packagesUsed reports whether a file of the set dir has another name: some
// tree was given it, and is there still.
func packagesUsed(dir string) bool {
	used := errors.New("used")
	return errors.Is(filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
				return used
			}
		}
		return nil
	}), used)
}
