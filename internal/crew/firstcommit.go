package crew

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rocksolidlabs/conductor/internal/gitcli"
)

// A crew whose members work on copies of their own (isolation "worktree",
// an agent trial among them) needs a commit of its folder to copy, and a
// new project has none. EnsureFirstCommit makes that first commit exactly
// as the person would by hand, with their own git, in the project's
// folder: git init where there is no repository yet, git add -A, git
// commit (issue 1179). Their settings, templates, default branch,
// identity, signing, hooks, filters, attributes and excludes all apply as
// git applies them there, because it is that folder's repository. Where
// their git has no identity at all, the commit alone is given Conductor's
// (gitIdentity); a folder inside it that is a repository of its own, with
// a .git of its own, is left as it is.
//
// What Conductor trusts: its git in a project's folder trusts that folder,
// as the person's own git does. A program that can write in the folder
// while Conductor works there is outside what Conductor defends.
//
// When it does and does not (judgeFolder): a folder whose HEAD is a commit
// is left as it is, nothing made; a folder with no repository at or above
// it, or a repository with no commit yet at its top and nothing staged in
// it, gets its first commit. Refused, in one sentence each and with
// nothing touched: something already staged (the person has begun their
// own first commit), a folder below the top of a repository with no
// commit, a .git that is a file or a link, the home folder, a file
// system's root, more than MaxFirstCommitFiles files or MaxFirstCommitBytes
// bytes (measured on what git would add, before anything is added; a
// repository git init made stays, empty, and the next attempt goes on from
// it), and a commit git itself refuses (a signature that failed, a hook
// that said no), in git's own words.
//
// Every git runs in the folder its caller opened (gitcli.Alone, as the
// person's own: their hooks and filters on), with --git-dir=.git and
// --work-tree=. outright, so that no repository above the folder is taken
// for it; no terminal prompt, editor or pager; no automatic maintenance;
// each within its bound (Wait, CommitWait for the commit, which runs the
// person's hooks and signing program), its process group ended there.
// Its callers call it for the operator's own launch and proposal alone,
// with the folder they resolved and opened (openCwd): a folder agents may
// not use never reaches it.

// The bound of what Conductor commits by itself.
const (
	MaxFirstCommitFiles = 5_000
	MaxFirstCommitBytes = 200 << 20
)

// firstCommitName and firstCommitEmail name a first commit for a person
// whose git has no identity for the folder's repository (gitIdentity). The
// address is in the reserved .invalid domain (RFC 2606): plainly no
// mailbox.
const (
	firstCommitName  = "Conductor"
	firstCommitEmail = "conductor@noreply.invalid"
)

// FirstCommitMessage is the message of a first commit Conductor makes: who
// made it and why, in one line, for whoever reads git log later.
const FirstCommitMessage = "First commit, made by Conductor so that agents could each work on a copy of this folder"

// FirstCommitWait bounds each git of a first commit where its caller sets
// no bound of its own.
const FirstCommitWait = 30 * time.Second

// msgMakeItYourself is the refusal of a folder with no commit that is no
// new folder: Conductor makes nothing there.
const msgMakeItYourself = "This folder has no commit yet. Make its first commit yourself, then launch"

var errMakeItYourself = &repoError{msgMakeItYourself}

// personSettings are the variables of the server's own environment that
// say where the person's git keeps its settings, handed to every git of a
// first commit: GIT_CONFIG_GLOBAL and GIT_CONFIG_SYSTEM (the files git
// reads in place of the global and system ones), GIT_CONFIG_NOSYSTEM (no
// system file) and XDG_CONFIG_HOME (where the global $XDG_CONFIG_HOME/git/
// config is). Each is a place, none a secret, and none a setting itself
// (GIT_CONFIG_COUNT and its pairs, which are, are not handed on); HOME
// comes through for every child already. With them the person's name and
// signing are found wherever they keep them.
var personSettings = []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "XDG_CONFIG_HOME"}

// checkSettings is what a look at a folder for a launch reads of the
// person's git settings from the server's environment: where the settings
// files are (personSettings) and the settings given by environment
// (settingsByEnvironment), as the person's own git reads them, so that the
// folder's check, the judgement before a first commit and the launch's
// own check (repoState) judge by the settings the commit is made with.
// Their own -c settings win over these.
func checkSettings() map[string]string {
	return withEnv(fromServer(personSettings), settingsByEnvironment())
}

// fromServer is the server's own values of names, those it has.
func fromServer(names []string) map[string]string {
	out := map[string]string{}
	for _, n := range names {
		if v, ok := os.LookupEnv(n); ok {
			out[n] = v
		}
	}
	return out
}

// signerReach are the variables a signing program needs to reach the
// person's agent, handed to the commit alone, as the person's shell has
// them: SSH_AUTH_SOCK, the ssh agent's socket, and GNUPGHOME, gpg's home,
// where it finds its keys and its agent's socket. Each is a place, none a
// secret. GPG_TTY is not: the commit has no terminal to ask on.
var signerReach = []string{"SSH_AUTH_SOCK", "GNUPGHOME"}

// FirstCommitIn is what EnsureFirstCommit is handed: the crew's folder as
// its caller opened it (Folder, through its allowed root) and resolved it
// (Path), and the bounds of its gits.
type FirstCommitIn struct {
	Folder *os.Root
	Path   string
	// Without are files in the folder, by their paths there, that the commit
	// leaves out: what its person said git is not to keep.
	Without []string
	// Wait bounds each git but the commit's, CommitWait the commit's (git
	// commit, which runs the person's hooks and signing program); zero for
	// FirstCommitWait.
	Wait, CommitWait time.Duration
	// GitEnv is set in every git's environment over what the server's
	// gives (personSettings): the tests' way to keep git's system and
	// global configuration out (GIT_CONFIG_NOSYSTEM).
	GitEnv map[string]string
	// hold, when set, is called at each step it names: the tests' way to
	// change the folder between two of them.
	hold func(step string)
}

// firstCommitMu keeps two first commits from being made at once.
var firstCommitMu sync.Mutex

// FirstCommit is what EnsureFirstCommit made: nothing (Made false) in a
// folder whose HEAD is a commit; else the folder, its repository made with
// it (Init), and the commit.
type FirstCommit struct {
	Made   bool
	Init   bool
	Top    string
	Commit string
}

// firstCommitError is a folder EnsureFirstCommit makes no commit in, in
// the words a launch's refusal says: it matches ErrNotRepo, as the refusal
// it stands for does.
type firstCommitError struct{ msg string }

func (e *firstCommitError) Error() string { return e.msg }
func (e *firstCommitError) Unwrap() error { return ErrNotRepo }

// gitAt is where a git of a judgement or a first commit runs (a), within
// wait (none for zero).
type gitAt struct {
	a    gitcli.Alone
	wait time.Duration
}

// in is g with git's repository named outright (gitDir, relative to the
// folder, the folder its work tree), and env beside its own.
func (g gitAt) in(gitDir string, env map[string]string) gitAt {
	g.a.GitDir, g.a.WorkTree = gitDir, "."
	g.a.Env = withEnv(g.a.Env, env)
	return g
}

// withEnv is base with env over it, base left as it is.
func withEnv(base, env map[string]string) map[string]string {
	if len(env) == 0 {
		return base
	}
	all := maps.Clone(base)
	if all == nil {
		all = map[string]string{}
	}
	maps.Copy(all, env)
	return all
}

func (g gitAt) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if g.wait <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, g.wait)
}

func (g gitAt) run(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := g.bound(ctx)
	defer cancel()
	return g.a.Run(ctx, args...)
}

func (g gitAt) each(ctx context.Context, each func([]byte) bool, args ...string) (bool, error) {
	ctx, cancel := g.bound(ctx)
	defer cancel()
	return g.a.Each(ctx, each, args...)
}

// readFolderState is repoState read where g runs: whether the folder is in
// a git working tree and its top, and whether HEAD names a commit (refusal
// nil), its name resolved without reading an object (no peel), so that git
// fetches nothing to answer.
func readFolderState(ctx context.Context, g gitAt) (st State, refusal, err error) {
	out, err := g.run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return State{}, nil, ctx.Err()
		case errors.Is(err, exec.ErrNotFound):
			return State{}, nil, ErrNoGit
		}
		return State{}, classifyRevParse(err), nil
	}
	st = State{InRepo: true, Toplevel: strings.TrimSpace(out)}
	if _, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		// No commit only when git says so by its exit status alone: a
		// git that says why (a name it cannot read) failed.
		var exit *exec.ExitError
		switch {
		case ctx.Err() != nil:
			return State{}, nil, ctx.Err()
		case !errors.As(err, &exit) || exit.ExitCode() != 1 && exit.ExitCode() != 128:
			return st, nil, &headError{err}
		}
		return st, errNoCommit, nil
	}
	st.HasCommit = true
	return st, nil, nil
}

// judgeFolder answers whether the folder g runs in gets a first commit,
// path its path and lstat a look at a name in it that follows no link: st
// as repoState reads it, and newFolder, or the refusal a launch makes (nil
// for a folder with a commit). A repository with no commit yet at the
// folder's top (judged) gets one only while nothing is staged in it and
// no reference names a commit (onlyUnborn). It makes nothing, and runs no
// git but reads under gitcli's safe configuration. err is ErrNoGit,
// ctx's, or a *headError.
func judgeFolder(ctx context.Context, g gitAt, lstat func(name string) (fs.FileInfo, error), path string) (st State, newFolder bool, refusal, err error) {
	st, refusal, err = readFolderState(ctx, g)
	st, newFolder, refusal, err = judged(st, refusal, err, lstat, path)
	if !newFolder || !st.InRepo {
		return st, newFolder, refusal, err
	}
	if ok, err := onlyUnborn(ctx, g); err != nil {
		if ctx.Err() != nil {
			return st, false, nil, ctx.Err()
		}
		return st, false, &repoError{"the folder's repository cannot be read: " + err.Error()}, nil
	} else if !ok {
		return st, false, errMakeItYourself, nil
	}
	return st, true, nil, nil
}

// onlyUnborn says the repository where g runs has nothing staged (git
// ls-files --cached lists nothing) and no reference at all: no first
// commit begun by the person, and no commit on another branch.
func onlyUnborn(ctx context.Context, g gitAt) (bool, error) {
	for _, args := range [][]string{{"ls-files", "--cached", "-z"}, {"for-each-ref", "--count=1", "--format=%(refname)"}} {
		any := false
		if _, err := g.each(ctx, func(rec []byte) bool {
			// A record as git gives it, never trimmed: a file named by
			// spaces alone is a file.
			if len(rec) > 0 {
				any = true
				return false
			}
			return true
		}, args...); err != nil {
			return false, err
		}
		if any {
			return false, nil
		}
	}
	return true, nil
}

// judged is judgeFolder on git's answer (readFolderState's st, refusal and
// err), so that the answer is the same whatever words a git prints:
//
//   - A commit to branch from, or git's own failure: as git answered.
//   - Anything named .git in the folder, looked at by lstat whatever git
//     said: a file or a link is refused in the sentence; a folder git read
//     as a repository with no commit (by git's exit status alone) is one
//     to commit when the folder is its top, else refused in the sentence;
//     a folder git does not read keeps git's own refusal.
//   - Nothing named .git: a repository above with no commit (by exit
//     status) is refused in the sentence; any other refusal of git's is
//     kept. The one place git's words count is classifyRevParse's "not a
//     git repository", the only answer that lets a folder be a new one: a
//     git that says so in other words is refused in its own words, never
//     taken for a new folder.
//   - Never the home folder or a file system's root (notCommittedIn).
func judged(st State, refusal, err error, lstat func(name string) (fs.FileInfo, error), path string) (State, bool, error, error) {
	if err != nil || refusal == nil {
		return st, false, refusal, err
	}
	fi, lerr := lstat(".git")
	switch {
	case lerr == nil && fi.IsDir() && refusal == errNoCommit:
		if !sameFolder(st.Toplevel, path) {
			// Its work tree is elsewhere.
			return st, false, errMakeItYourself, nil
		}
	case lerr == nil && fi.IsDir():
		// A .git folder git does not read as a repository: git's own
		// refusal, and Conductor makes nothing over it.
		return st, false, refusal, nil
	case lerr == nil:
		return st, false, errMakeItYourself, nil
	case !errors.Is(lerr, fs.ErrNotExist):
		return st, false, &repoError{"the folder's .git cannot be looked at: " + lerr.Error()}, nil
	case refusal == errNoCommit:
		// Below the top of a repository with no commit.
		return st, false, errMakeItYourself, nil
	case refusal != errNotInRepo:
		return st, false, refusal, nil
	}
	if why := notCommittedIn(path); why != nil {
		return st, false, why, nil
	}
	return st, true, nil, nil
}

// notCommittedIn is why Conductor makes no first commit in dir by itself:
// it is a file system's root or the server user's home folder; nil else.
func notCommittedIn(dir string) error {
	clean := filepath.Clean(dir)
	if filepath.Dir(clean) == clean {
		return &repoError{"This folder is a file system's root and has no commit yet. Make its first commit yourself, or pick a project's folder"}
	}
	if home, err := os.UserHomeDir(); err == nil && sameFolder(home, clean) {
		return &repoError{"This folder is the home folder and has no commit yet. Make its first commit yourself, or pick a project's folder"}
	}
	return nil
}

// EnsureFirstCommit makes the first commit of the folder in names when it
// gets one (judgeFolder), and reports what it made; a folder whose HEAD is
// a commit is left as it is, and every other is refused with nothing made
// (see above). The error matches ErrNotRepo for a folder it makes no
// commit in (refused, past the bound, a commit git refused or did not
// finish in time), is ErrNoGit when git is not on PATH, or ctx's.
func EnsureFirstCommit(ctx context.Context, in FirstCommitIn) (FirstCommit, error) {
	if err := checkGit(); err != nil {
		return FirstCommit{}, err
	}
	if in.Folder == nil || !filepath.IsAbs(in.Path) {
		return FirstCommit{}, errors.New("a first commit is made in a folder its caller opened")
	}
	dir, err := in.Folder.Open(".")
	if err != nil {
		return FirstCommit{}, err
	}
	defer dir.Close()
	f := &firstCommitter{in: in, wait: cmp.Or(in.Wait, FirstCommitWait)}
	f.commitWait = cmp.Or(in.CommitWait, f.wait)
	env := withEnv(checkSettings(), in.GitEnv)
	look := gitAt{a: gitcli.Alone{Dir: dir, Path: in.Path, Env: env}, wait: f.wait}
	// The person's own git: what the server's environment gives it, as
	// gitEnvironment decides each variable git documents.
	person := withEnv(withEnv(fromServer(personSettings), personEnvironment()), in.GitEnv)
	f.g = gitAt{a: gitcli.Alone{Dir: dir, Path: in.Path, Env: person, Person: true}, wait: f.wait}
	firstCommitMu.Lock()
	defer firstCommitMu.Unlock()
	_, isNew, refusal, err := judgeFolder(ctx, look, in.Folder.Lstat, in.Path)
	switch {
	case err != nil:
		return FirstCommit{}, err
	case refusal != nil:
		return FirstCommit{}, refusal
	case isNew:
		return f.firstCommit(ctx)
	}
	return FirstCommit{}, nil
}

// firstCommitter is one first commit under way: g is the person's own git
// in the folder.
type firstCommitter struct {
	in               FirstCommitIn
	wait, commitWait time.Duration
	g                gitAt
}

func (f *firstCommitter) hold(step string) {
	if f.in.hold != nil {
		f.in.hold(step)
	}
}

// firstCommit makes the folder's first commit as the person would by
// hand: git init when it has no repository yet, the bound measured on
// what git would add, git add -A, git commit with FirstCommitMessage
// (--allow-empty only when nothing was added: git refuses a commit of
// nothing, and a new, empty project needs one). A commit git refuses
// leaves the index empty again, as it was.
func (f *firstCommitter) firstCommit(ctx context.Context) (FirstCommit, error) {
	init := false
	if _, err := f.in.Folder.Lstat(".git"); errors.Is(err, fs.ErrNotExist) {
		// git init alone, in the folder: it makes <folder>/.git, as a
		// person's does, with their templates and default branch.
		if _, err := f.g.run(ctx, "init", "-q"); err != nil {
			return FirstCommit{}, f.failed(ctx, "the folder's repository could not be made", err)
		}
		init = true
	}
	repo := f.g.in(".git", nil)
	f.hold("init")
	out, err := f.measure(ctx, repo)
	if err != nil {
		return FirstCommit{}, err
	}
	f.hold("measured")
	// From the add to a commit made, every way out puts the index back
	// (undoAdd), under a bound of its own the caller's end does not cut
	// short: nothing was staged before the add.
	committed := false
	defer func() {
		if !committed {
			f.undoAdd(ctx, repo)
		}
	}()
	if _, err := repo.run(ctx, append([]string{"add", "-A", "--"}, pathspecs(out)...)...); err != nil {
		return FirstCommit{}, f.failed(ctx, "the folder's files could not be added to its first commit", err)
	}
	f.hold("added")
	empty, err := onlyUnborn(ctx, repo)
	if err != nil {
		return FirstCommit{}, f.failed(ctx, "the folder's first commit could not be made", err)
	}
	args := []string{"commit", "-q", "-m", FirstCommitMessage}
	if empty {
		// Nothing was added: an empty folder.
		args = append(args, "--allow-empty")
	}
	f.hold("asked")
	ident, err := gitIdentity(ctx, repo)
	if err != nil {
		return FirstCommit{}, f.failed(ctx, "the folder's first commit could not be made", err)
	}
	c := repo
	c.a.Env = withEnv(withEnv(fromServer(signerReach), c.a.Env), ident)
	c.wait = f.commitWait
	if _, err := c.run(ctx, args...); err != nil {
		// git makes the commit before its post-commit hook runs: a hook
		// that failed or outlasted the bound comes back as an error with
		// the commit made. Made, it is the first commit, and the index is
		// the commit's.
		if commit, ok := madeCommit(context.WithoutCancel(ctx), repo); ok {
			committed = true
			return FirstCommit{Made: true, Init: init, Top: f.in.Path, Commit: commit}, nil
		}
		return FirstCommit{}, f.failed(ctx, "the folder's first commit could not be made", err)
	}
	committed = true
	commit, ok := madeCommit(ctx, repo)
	if !ok {
		return FirstCommit{}, f.failed(ctx, "the folder's first commit could not be read", errors.New("git rev-parse found no commit"))
	}
	return FirstCommit{Made: true, Init: init, Top: f.in.Path, Commit: commit}, nil
}

// madeCommit is the commit HEAD names where g runs, within g's bound; ok
// false for none.
func madeCommit(ctx context.Context, g gitAt) (string, bool) {
	out, err := g.run(ctx, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	commit := strings.TrimSpace(out)
	return commit, err == nil && fullCommit(commit)
}

// undoAdd puts the repository back as it was before the add when no
// commit was made: nothing was staged before it, so the index is made
// empty again, and an index.lock left by the add or the commit this call
// started and ended (a git ended at its bound cannot always take its own
// lock away) is removed, through the folder's handle, so that the next
// attempt, or the person, starts from where this one did.
func (f *firstCommitter) undoAdd(ctx context.Context, repo gitAt) {
	f.hold("undo")
	lock := filepath.Join(".git", "index.lock")
	if fi, err := f.in.Folder.Lstat(lock); err == nil && fi.Mode().IsRegular() {
		_ = f.in.Folder.Remove(lock)
	}
	_, _ = repo.run(context.WithoutCancel(ctx), "read-tree", "--empty")
}

// gitIdentity is what the commit is given of an identity, the author and
// the committer each asked of git apart (git var GIT_AUTHOR_IDENT,
// GIT_COMMITTER_IDENT): nothing for one git has, configured or guessed as
// it would by hand; Conductor's name and address (firstCommitName,
// firstCommitEmail) for one it has none for, given to this one commit
// alone and written into no settings.
func gitIdentity(ctx context.Context, g gitAt) (map[string]string, error) {
	out := map[string]string{}
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		if _, err := g.run(ctx, "var", "GIT_"+who+"_IDENT"); err != nil {
			if gitcli.ExitStatus(err) < 0 {
				return nil, err
			}
			out["GIT_"+who+"_NAME"], out["GIT_"+who+"_EMAIL"] = firstCommitName, firstCommitEmail
		}
	}
	return out, nil
}

// pathspecs are what a first commit takes of the folder: all of it but
// Conductor's own .conductor/ at any depth and what without names, as measure
// lists it: each folder inside it that is a repository of its own, with a .git
// of its own (left as it is, untracked), and the files its person keeps out
// (Without). Everything else is added as git adds it: a bare repository
// inside the folder (HEAD, objects, refs, no .git) is no repository git
// sees there, and its files go in, as by hand.
func pathspecs(without []string) []string {
	out := []string{".", ":(exclude,glob)**/.conductor", ":(exclude,glob)**/.conductor/**"}
	for _, n := range without {
		out = append(out, ":(exclude,literal)"+n)
	}
	return out
}

// measure checks what git add would take where g runs (git ls-files
// --others --exclude-standard: every file the ignore files and excludes
// keep, sizes by a look that follows no link) against the bound, stopping
// as soon as it passes it, which it then refuses; and gives what is left
// out of it, not counted: the repositories nested in the folder, which git
// lists as their folder, and the files of Without, whatever their case, as a
// Mac's disk knows them. One that git ignores is not among them: git add
// refuses a path that is ignored and left out by name.
func (f *firstCommitter) measure(ctx context.Context, g gitAt) (out []string, err error) {
	var files int
	var bytes int64
	_, err = g.each(ctx, func(rec []byte) bool {
		f.hold("listed")
		p := string(rec)
		switch {
		case p == "":
			return true
		case strings.HasSuffix(p, "/"):
			out = append(out, strings.TrimSuffix(p, "/"))
			return true
		case slices.ContainsFunc(f.in.Without, func(w string) bool { return strings.EqualFold(w, p) }):
			out = append(out, p)
			return true
		}
		files++
		if fi, err := f.in.Folder.Lstat(filepath.FromSlash(p)); err == nil && fi.Mode().IsRegular() {
			bytes += fi.Size()
		}
		return !pastBounds(files, bytes)
	}, append([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, pathspecs(nil)...)...)
	if err != nil {
		return nil, f.failed(ctx, "the folder's files could not be listed", err)
	}
	return out, pastBound(files, bytes)
}

// maxGitWords bounds what of git's own line a refusal carries.
const maxGitWords = 300

// msgBehindProxy is what a refusal says in place of git's line while a
// proxy is set in the environment (behindProxy).
const msgBehindProxy = "git did not succeed. Make the folder's first commit yourself to see why, then launch"

// failed is the refusal of a step of the first commit that err failed:
// ctx's when it ended, else in words: a git past its bound said so, else
// git's own line, cut to maxGitWords. While a proxy is set in the
// environment (behindProxy) it carries no line of git's or of a hook's,
// none of which can then be told from one that shows the proxy's address
// or what it holds: the step's own words and msgBehindProxy alone.
func (f *firstCommitter) failed(ctx context.Context, what string, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, context.DeadlineExceeded):
		return &firstCommitError{what + ": git did not finish within its bound, and was ended"}
	}
	var fc *firstCommitError
	var re *repoError
	if errors.As(err, &fc) || errors.As(err, &re) {
		return err
	}
	if behindProxy() {
		return &firstCommitError{what + ": " + msgBehindProxy}
	}
	words := err.Error()
	if len(words) > maxGitWords {
		words = strings.ToValidUTF8(words[:maxGitWords], "") + "…"
	}
	return &firstCommitError{what + ": " + words}
}

func pastBounds(files int, bytes int64) bool {
	return files > MaxFirstCommitFiles || bytes > MaxFirstCommitBytes
}

// pastBound is the refusal of a first commit past the bound, said in the
// bound's own terms (the count stops there), nil within it.
func pastBound(files int, bytes int64) error {
	switch {
	case files > MaxFirstCommitFiles:
		return &firstCommitError{fmt.Sprintf("This folder has more than %s files and no commit yet. Make its first commit yourself, then launch", grouped(MaxFirstCommitFiles))}
	case bytes > MaxFirstCommitBytes:
		return &firstCommitError{fmt.Sprintf("This folder has more than %s MB of files and no commit yet. Make its first commit yourself, then launch", grouped(MaxFirstCommitBytes>>20))}
	}
	return nil
}

// grouped writes n with a comma between each three digits: 48,210.
func grouped(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// IsFirstCommit reports whether rev is a first commit Conductor made in
// dir's repository: a root commit with FirstCommitMessage.
func IsFirstCommit(ctx context.Context, dir, rev string) bool {
	raw, err := git(ctx, dir, "cat-file", "commit", rev)
	if err != nil {
		return false
	}
	head, msg, _ := strings.Cut(raw, "\n\n")
	for line := range strings.SplitSeq(head, "\n") {
		if strings.HasPrefix(line, "parent ") {
			return false
		}
	}
	return strings.TrimRight(msg, "\n") == FirstCommitMessage
}
