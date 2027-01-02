package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// What a finished run leaves. Its agents stop once their last turn is over,
// unless it failed. Once its work is merged, the folders it was made in go:
// the attempts' worktrees, and the checkouts of their results and previews.
// Every branch stays, and with it every commit; a folder that holds a commit
// or a change that is not merged stays, and so does one somebody works in.

// tidyEvery is how often the ended runs' folders are looked at.
const tidyEvery = time.Minute

// letGo stops the agents of r, finished by its outcome or continued, each once
// its turn is over (the last result is submitted within one) and at most
// readyCap later. A run opened again meanwhile keeps them: its next attempts
// let them go. One that failed keeps them until the ledger has what somebody
// decided about it. The caller holds e.mu.
func (e *Engine) letGo(r *run) {
	for _, id := range r.sessionIDs() {
		l, ok := e.lookup(id)
		if !ok || l.Info().Status.Ended() {
			continue
		}
		go func() {
			ctx, cancel := context.WithTimeout(r.teardown, readyCap)
			defer cancel()
			turnOver(ctx, l)
			e.mu.Lock()
			done := r.resumedBy != "" || r.outcome == r.ledgerOutcome && r.outcome != "" && r.outcome != ledger.OutcomeFailed
			e.mu.Unlock()
			if done {
				stopLocal(l)
			}
		}()
	}
}

// turnOver waits for l's agent to be done with its turn.
func turnOver(ctx context.Context, l *session.Local) {
	for start := time.Now(); !isOver(l.AgentAttention(), l.LastOutputAt(), start, time.Now()); {
		select {
		case <-l.Ended():
			return
		case <-ctx.Done():
			return
		case <-time.After(productReady.poll):
		}
	}
}

// isOver says whether an agent is done with its turn at now, in a wait that
// began at start: it says so, or it says nothing and its screen has been still
// a while (readyAt). One that says it works is not, however still its screen.
func isOver(says session.Attention, lastOutput, start, now time.Time) bool {
	ready, _, _ := readyAt(readiness{state: says.State, source: says.Source, lastOutput: lastOutput}, start, now)
	return ready && says.State != session.AttentionWorking
}

// TidyFolders removes the folders of the ended runs in l whose work is merged,
// and the shared packages no new folder asks for any more, now and every
// tidyEvery, until ctx is over. inUse says whether a session works in a folder.
func (e *Engine) TidyFolders(ctx context.Context, l *ledger.Ledger, inUse func(dir string) bool, log *slog.Logger) {
	for seen := map[string]string{}; ; {
		if err := e.tidy(ctx, l, inUse, log, seen, time.Now()); err != nil && ctx.Err() == nil {
			log.Warn("the ended runs' folders could not be looked at", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(tidyEvery):
		}
	}
}

// tidy is one look of TidyFolders, at now. seen has, for each run, what there
// was at the last look at all its folders: until what work is merged into
// moves, or a folder comes or goes, they are looked at again only the next
// hour, since what kept one may have gone from within it.
func (e *Engine) tidy(ctx context.Context, l *ledger.Ledger, inUse func(dir string) bool, log *slog.Logger, seen map[string]string, now time.Time) error {
	runs, err := l.RunFolders(ctx)
	if err != nil {
		return err
	}
	byID, projects, targets := map[string]ledger.RunFolder{}, map[string]bool{}, map[string][]string{}
	there := map[string]bool{} // what was measured
	for _, r := range runs {
		byID[r.ID] = r
	}
	for _, r := range runs {
		root := filepath.Dir(r.Worktree)
		cwd, ok := strings.CutSuffix(root, string(filepath.Separator)+filepath.Join(worktreesDir, r.ID))
		if !ok || checkWorktreesDir(cwd) != nil {
			continue
		}
		projects[cwd] = true
		// The work of a run that another continues is that one's.
		end := r
		for next, ok := byID[end.ContinuedBy]; ok; next, ok = byID[end.ContinuedBy] {
			end = next
		}
		info, err := os.Lstat(root)
		if err == nil {
			there[root] = true
			e.measure(ctx, r.ID, root, r.State != ledger.RunRunning, now)
		}
		if err != nil || end.State != ledger.RunFinished {
			continue
		}
		into, ok := targets[cwd]
		if !ok {
			into = mergeTargets(ctx, cwd)
			targets[cwd] = into
		}
		at := fmt.Sprint(end.ID, into, info.ModTime(), now.Truncate(time.Hour))
		if len(into) == 0 || seen[r.ID] == at {
			continue
		}
		tasks, err := l.Tasks(ctx, end.ID)
		if err != nil {
			return err
		}
		given, err := givenTo(ctx, l, end.ID, cwd)
		if err != nil {
			return err
		}
		if e.tidyRun(ctx, r.ID, cwd, root, tasks, given, into, inUse, log) {
			seen[r.ID] = at
		}
	}
	for cwd := range projects {
		prunePackages(cwd)
		packages := filepath.Join(cwd, packagesDir)
		there[packages] = true
		e.measure(ctx, "", packages, false, now)
	}
	for root, f := range e.untasked() {
		there[root] = true
		e.measure(ctx, f.run, root, f.ended, now)
	}
	e.meter.only(there)
	return ctx.Err()
}

// givenTo are the files that the folders of the run in cwd were given beside what git
// keeps, by their paths from the repository's top (files.go).
func givenTo(ctx context.Context, l *ledger.Ledger, runID, cwd string) ([]string, error) {
	row, _, err := l.Run(ctx, runID)
	if err != nil {
		return nil, err
	}
	var c Crew
	if json.Unmarshal([]byte(row.Crew), &c) != nil || len(c.Files) == 0 {
		return nil, nil
	}
	prefix, err := repoPrefix(ctx, cwd)
	if err != nil {
		return nil, nil // its repository is gone, and nothing there is tidied
	}
	return givenAt(c.Files, prefix), nil
}

// tidyRun removes the run's folders under root, once every result of tasks is
// in one of into and there is one: each folder whose own commit is too, and
// that holds no change, those given to it aside. It reports false when one was in
// use, which is worth another look.
func (e *Engine) tidyRun(ctx context.Context, runID, cwd, root string, tasks []ledger.TaskRow, given, into []string, inUse func(dir string) bool, log *slog.Logger) (settled bool) {
	var merged, left []string
	for _, t := range tasks {
		switch {
		case t.ResultCommit == "":
		case mergedIn(ctx, cwd, t.ResultCommit, into):
			merged = append(merged, t.ResultCommit)
		default:
			left = append(left, t.ResultCommit)
		}
	}
	for _, commit := range left { // one that another went on from is merged with that one
		if !partOf(ctx, cwd, commit, merged) {
			return ctx.Err() == nil
		}
	}
	if len(merged) == 0 {
		return true
	}
	isMerged := func(commit string) bool {
		return partOf(ctx, cwd, commit, merged) || mergedIn(ctx, cwd, commit, into)
	}
	folders, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	settled, removed := true, 0
	for _, f := range folders {
		dir := filepath.Join(root, f.Name())
		switch {
		case strings.HasPrefix(f.Name(), goneFolder):
			_ = os.RemoveAll(dir)
			continue
		case !f.IsDir():
			continue
		case inUse(dir):
			settled = false
			continue
		case !onlyMerged(ctx, cwd, dir, given, isMerged):
			continue
		}
		switch err := e.dropFolder(ctx, runID, cwd, dir, given, isMerged, inUse); {
		case err == nil:
			removed++
		case errors.Is(err, errRunBusy):
			return false
		default:
			log.Warn("a finished run's folder could not be removed", "run", runID, "folder", dir, "error", err)
		}
	}
	_ = os.Remove(root) // once nothing is in it
	if removed > 0 {
		log.Info("a run's work is merged: its folders are removed", "run", runID, "removed", removed)
	}
	return settled && ctx.Err() == nil
}

// onlyMerged reports whether dir is a worktree of repo's repository, not locked
// there, that holds nothing of its own: its commit is merged, no change to a
// file, staged or passed over by git status (checkoutIntact), no file that git
// does not know of but those given to it, and no repository inside it.
func onlyMerged(ctx context.Context, repo, dir string, given []string, isMerged func(commit string) bool) bool {
	top, common, err := gitcli.RepoOf(ctx, dir)
	_, own, oerr := gitcli.RepoOf(ctx, repo)
	if err != nil || oerr != nil || !sameFolder(top, dir) || !sameFolder(common, own) {
		return false
	}
	head, err := headCommit(ctx, dir)
	if err != nil || !isMerged(head) {
		return false
	}
	lock, err := gitcli.Run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "locked")
	if err != nil || isThere(strings.TrimSpace(lock)) || isThere(filepath.Join(dir, ".gitmodules")) {
		return false
	}
	_, changes, _, err := gitcli.Porcelain(ctx, dir)
	if err != nil || slices.ContainsFunc(changes, func(c gitcli.Change) bool { return !slices.Contains(given, c.Path) }) {
		return false
	}
	moved, changed, unknown, err := checkoutIntact(ctx, dir, head)
	return err == nil && !moved && len(changed)+len(notGiven(unknown, given)) == 0 && !holdsRepo(dir)
}

// holdsRepo reports whether another repository's or worktree's files are in
// the worktree dir, or may be, also where git ignores them: those of a crew
// formed there, a clone, a submodule.
func holdsRepo(dir string) bool {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == ".git" && filepath.Dir(p) != dir {
			return fs.ErrExist
		}
		return err
	}) != nil
}

// isThere reports whether something is at path, or may be.
func isThere(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// goneFolder begins the name of a folder being removed, given to one that may
// go (dropFolder) and to nothing else in a run's folder.
const goneFolder = ".gone-"

// errRunBusy is a run with something of it running or a preview open, or a
// folder of it that somebody has just taken up.
var errRunBusy = errors.New("something of the run is running")

// dropFolder removes the worktree dir of repo, its place first and in one
// step, so that no stop of the server leaves a part of it there. It is made
// under the lock every worktree is made under, which may be long in coming:
// what somebody did in dir meanwhile, a run opened again, a preview, and, last,
// somebody at work there are seen first.
func (e *Engine) dropFolder(ctx context.Context, runID, repo, dir string, given []string, isMerged func(commit string) bool, inUse func(dir string) bool) error {
	gone := filepath.Join(filepath.Dir(dir), goneFolder+filepath.Base(dir))
	if err := func() error {
		e.gitMu.Lock()
		defer e.gitMu.Unlock()
		if !onlyMerged(ctx, repo, dir, given, isMerged) || e.busyRun(runID) || inUse(dir) {
			return errRunBusy
		}
		if err := os.Rename(dir, gone); err != nil {
			return err
		}
		if _, err := gitcli.Run(ctx, repo, "worktree", "remove", dir); err != nil {
			return errors.Join(err, os.Rename(gone, dir))
		}
		return nil
	}(); err != nil {
		return err
	}
	return os.RemoveAll(gone)
}

// busyRun reports whether something of the run runs, or a preview of it is
// open.
func (e *Engine) busyRun(runID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.previews {
		if p.r.id == runID {
			return true
		}
	}
	r := e.runs[runID]
	return r != nil && !e.idle(r)
}

// mergeTargets are the commits that work is merged into: the branch repo has
// checked out (but a crew's), the one it follows, and the one its origin calls
// its own, each as this repository knows it: nothing is fetched.
func mergeTargets(ctx context.Context, repo string) []string {
	revs := []string{"refs/remotes/origin/HEAD"}
	if on, err := gitcli.Run(ctx, repo, "symbolic-ref", "--quiet", "HEAD"); err == nil && !strings.HasPrefix(on, "refs/heads/crew/") {
		revs = append(revs, "HEAD", "@{upstream}")
	}
	var out []string
	for _, rev := range revs {
		id, err := gitcli.Run(ctx, repo, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
		if id = strings.TrimSpace(id); err == nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// mergedIn reports whether all of commit is in one of into: it is part of it,
// or its changes are all there, merged as another commit.
func mergedIn(ctx context.Context, repo, commit string, into []string) bool {
	return partOf(ctx, repo, commit, into) || slices.ContainsFunc(into, func(target string) bool {
		ok, err := gitcli.AllIn(ctx, repo, commit, target)
		return err == nil && ok
	})
}

// partOf reports whether commit is one of commits, or one of them went on from
// it.
func partOf(ctx context.Context, repo, commit string, commits []string) bool {
	return slices.ContainsFunc(commits, func(c string) bool {
		ok, err := isAncestor(ctx, repo, commit, c)
		return err == nil && ok
	})
}
