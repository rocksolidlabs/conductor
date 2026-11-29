package crew

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// A new project's first commit (issue 1179, firstcommit.go), made by the
// person's own git in the folder as by hand: when it is made and when it
// is refused, and that the person's settings, hooks, filters and signing
// all apply. Each test has a HOME of its own (t.Setenv) and keeps git's
// system configuration out (FirstCommitIn.GitEnv, and gitOf's
// environment), so none runs in parallel.

// ada is a global configuration with an identity and signing off.
const ada = "[user]\n\tname = Ada\n\temail = ada@example.com\n[commit]\n\tgpgSign = false\n"

// project is an empty folder for a first commit under a HOME of the
// test's own whose only git configuration is config, and what
// EnsureFirstCommit is handed for it: the folder opened. It skips without
// git.
func project(t *testing.T, config string) (dir string, in FirstCommitIn) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := homeOf(t, config)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir, opened(t, dir, home)
}

// homeOf is a HOME of the test's own holding config as its .gitconfig.
func homeOf(t *testing.T, config string) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if config != "" {
		writeFile(t, filepath.Join(home, ".gitconfig"), config)
	}
	return home
}

// opened is what EnsureFirstCommit is handed for dir: the folder opened,
// git's system configuration out and its global one home's.
func opened(t *testing.T, dir, home string) FirstCommitIn {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return FirstCommitIn{Folder: root, Path: dir, GitEnv: map[string]string{
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": filepath.Join(home, ".gitconfig"),
	}}
}

// gitOf runs git in dir as a person would, with the test's HOME, no system
// configuration and no maintenance, its output trimmed.
func gitOf(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitTry(dir, args...)
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func gitTry(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "maintenance.auto=false", "-c", "gc.auto=0", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// personCommits commits what is staged in dir as a person with signing off.
func personCommits(t *testing.T, dir, message string) {
	t.Helper()
	gitOf(t, dir, "-c", "user.name=p", "-c", "user.email=p@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", message)
}

// committed is what HEAD holds in dir, path by path.
func committed(t *testing.T, dir string) []string {
	t.Helper()
	out := gitOf(t, dir, "ls-tree", "-r", "--name-only", "HEAD")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func mustFirstCommit(t *testing.T, in FirstCommitIn) FirstCommit {
	t.Helper()
	fc, err := EnsureFirstCommit(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if !fc.Made || fc.Commit == "" || gitOf(t, in.Path, "rev-parse", "HEAD") != fc.Commit {
		t.Fatalf("no first commit made: %+v", fc)
	}
	return fc
}

func refused(t *testing.T, in FirstCommitIn, words string) {
	t.Helper()
	fc, err := EnsureFirstCommit(t.Context(), in)
	if !errors.Is(err, ErrNotRepo) || !strings.Contains(err.Error(), words) || fc.Made {
		t.Fatalf("%+v %v, want a refusal saying %q", fc, err, words)
	}
}

func noEntry(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s is there: %v", path, err)
	}
}

// folderListing is every name under root, links not followed, with its kind, its
// mode and its content (a file's hash, a link's target), so that two
// listings are equal only when nothing under root changed.
func folderListing(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fmt.Fprintf(&b, "%s %v", rel, fi.Mode())
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			to, _ := os.Readlink(p)
			fmt.Fprintf(&b, " -> %s", to)
		case fi.Mode().IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			fmt.Fprintf(&b, " %s", hex.EncodeToString(sum[:]))
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// (A) A folder with anything named .git that git does not read as a
// repository is no new folder: a .git file, a .git link to a folder
// elsewhere (no repository, or one), a .git folder with an empty HEAD, one
// with no refs/. Each is refused, and the folder and the link's target are
// byte for byte as they were.
func TestAGitThatIsNoRepositoryIsRefusedAndLeftAsItWas(t *testing.T) {
	cases := []struct {
		name  string
		make  func(t *testing.T, dir, elsewhere string)
		words string
	}{
		{"a .git file", func(t *testing.T, dir, _ string) {
			writeFile(t, filepath.Join(dir, ".git"), "gitdir: /nowhere/at/all\n")
		}, msgMakeItYourself},
		{"a .git link to a folder that is no repository", func(t *testing.T, dir, elsewhere string) {
			writeFile(t, filepath.Join(elsewhere, "keep.txt"), "k\n")
			if err := os.Symlink(elsewhere, filepath.Join(dir, ".git")); err != nil {
				t.Fatal(err)
			}
		}, msgMakeItYourself},
		{"a .git link to a repository with no commit", func(t *testing.T, dir, elsewhere string) {
			gitOf(t, elsewhere, "init", "-q")
			if err := os.Symlink(filepath.Join(elsewhere, ".git"), filepath.Join(dir, ".git")); err != nil {
				t.Fatal(err)
			}
		}, msgMakeItYourself},
		{"a .git folder with an empty HEAD", func(t *testing.T, dir, _ string) {
			gitOf(t, dir, "init", "-q")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			gitOf(t, dir, "add", "a.txt")
			personCommits(t, dir, "mine")
			writeFile(t, filepath.Join(dir, ".git", "HEAD"), "")
		}, gitsOwn},
		{"a .git folder with no refs/", func(t *testing.T, dir, _ string) {
			gitOf(t, dir, "init", "-q")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			gitOf(t, dir, "add", "a.txt")
			personCommits(t, dir, "mine")
			gitOf(t, dir, "pack-refs", "--all")
			if err := os.RemoveAll(filepath.Join(dir, ".git", "refs")); err != nil {
				t.Fatal(err)
			}
		}, gitsOwn},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, in := project(t, "")
			elsewhere := t.TempDir()
			writeFile(t, filepath.Join(dir, "mine.txt"), "m\n")
			c.make(t, dir, elsewhere)
			judged := dir
			before, target := folderListing(t, dir), folderListing(t, elsewhere)
			st, err := GitState(t.Context(), judged)
			if err != nil || !saysIt(st.Message, c.words) {
				t.Fatalf("the folder's check: %+v %v", st, err)
			}
			fc, err := EnsureFirstCommit(t.Context(), in)
			if !errors.Is(err, ErrNotRepo) || fc.Made || !saysIt(err.Error(), c.words) {
				t.Fatalf("the press: %+v %v", fc, err)
			}
			if after := folderListing(t, dir); after != before {
				t.Fatalf("the folder changed:\n%s\nwas\n%s", after, before)
			}
			if after := folderListing(t, elsewhere); after != target {
				t.Fatalf("the link's target changed:\n%s\nwas\n%s", after, target)
			}
		})
	}
}

// A home folder and a file system's root are never committed by Conductor.
func TestTheHomeFolderAndARootAreNeverCommitted(t *testing.T) {
	_, _ = project(t, "")
	home := os.Getenv("HOME")
	writeFile(t, filepath.Join(home, "notes.txt"), "n\n")
	refused(t, opened(t, home, home), "the home folder")
	noEntry(t, filepath.Join(home, ".git"))
	if why := notCommittedIn(string(filepath.Separator)); why == nil || !strings.Contains(why.Error(), "root") {
		t.Fatalf("root: %v", why)
	}
}

// Two at once in one new folder make one first commit; one made already is
// found and nothing more is made.
func TestTwoAtOnceMakeOneFirstCommit(t *testing.T) {
	dir, in := project(t, ada)
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	var wg sync.WaitGroup
	got := make([]FirstCommit, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() { got[i], errs[i] = EnsureFirstCommit(t.Context(), in) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || got[0].Made == got[1].Made {
		t.Fatalf("%+v %v", got, errs)
	}
	if n := gitOf(t, dir, "rev-list", "--count", "HEAD"); n != "1" {
		t.Fatalf("%s commits", n)
	}
	head := gitOf(t, dir, "rev-parse", "HEAD")
	if again, err := EnsureFirstCommit(t.Context(), in); err != nil || again.Made {
		t.Fatalf("again: %+v %v", again, err)
	}
	if gitOf(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal("a second commit was made")
	}
}

// Only the operator's own launch makes a first commit: the options refuse
// one with a Brakeman turn's class or a provider's origin.
func TestLaunchOptionsRefuseAFirstCommitForAnyoneElse(t *testing.T) {
	first := &FirstCommitIn{Path: "/srv/new"}
	for name, o := range map[string]LaunchOpts{
		"a Brakeman turn": {FirstCommit: first, Class: ClassBrakeman, Request: "br-1"},
		"a provider":      {FirstCommit: first, Origin: &ledger.OriginRow{}},
	} {
		if err := o.check(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (LaunchOpts{FirstCommit: first}).check(); err != nil {
		t.Fatalf("the operator's: %v", err)
	}
}

// gitsOwn stands for git's own refusal, in whatever words the installed
// git uses (saysIt): what a .git folder git does not read is refused with.
const gitsOwn = "git's own refusal"

// saysIt reports whether msg is the refusal words names: the sentence word
// for word, or, for gitsOwn, a refusal of git's in any of its wordings
// (errNotInRepo, or git's own line after classifyRevParse's start).
func saysIt(msg, words string) bool {
	if words != gitsOwn {
		return msg == words
	}
	return msg == errNotInRepo.Error() || strings.HasPrefix(msg, "git cannot use the working directory's repository: ")
}

// The judgement gives the same answer whatever words a git prints for a
// .git it does not read: an older git's, a newer one's (2.56: "gitfile
// does not point to a valid repository"), and words no git has printed
// yet. A .git file or link is refused in the sentence, a .git folder in
// git's own refusal, nothing named .git with words that are not "not a
// git repository" in those words; only those words with nothing named
// .git here make a new folder. Nothing is made either way.
func TestTheJudgementDoesNotDependOnGitsWords(t *testing.T) {
	wordings := map[string]string{
		"an older git's for a .git file": "fatal: not a git repository: /nowhere/at/all",
		"no repository anywhere":         "fatal: not a git repository (or any of the parent directories): .git",
		"a newer git's for a .git file":  "fatal: gitfile does not point to a valid repository: /x/.git",
		"words no git has printed yet":   "fatal: the repository could not be opened",
	}
	kinds := []string{"a .git file", "a .git link", "a .git folder git does not read", "nothing named .git"}
	for wname, words := range wordings {
		for _, kind := range kinds {
			t.Run(wname+", "+kind, func(t *testing.T) {
				top := t.TempDir()
				dir := filepath.Join(top, "app")
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "a .git file":
					writeFile(t, filepath.Join(dir, ".git"), "gitdir: /nowhere\n")
				case "a .git link":
					if err := os.Symlink(t.TempDir(), filepath.Join(dir, ".git")); err != nil {
						t.Fatal(err)
					}
				case "a .git folder git does not read":
					if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				root, err := os.OpenRoot(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				before := folderListing(t, top)
				refusal := classifyRevParse(fmt.Errorf("git rev-parse: %s", words))
				_, isNew, why, err := judged(State{}, refusal, nil, root.Lstat, dir)
				if err != nil {
					t.Fatal(err)
				}
				knownWords := strings.Contains(words, "not a git repository")
				switch {
				case kind == "nothing named .git" && knownWords:
					if !isNew || why != nil {
						t.Fatalf("a new folder is judged %v %v", isNew, why)
					}
				case isNew || why == nil:
					t.Fatalf("judged a new folder")
				case kind == "a .git file" || kind == "a .git link":
					if why.Error() != msgMakeItYourself {
						t.Fatalf("refused in other words: %v", why)
					}
				case !saysIt(why.Error(), gitsOwn):
					t.Fatalf("not git's own refusal: %v", why)
				}
				if after := folderListing(t, top); after != before {
					t.Fatalf("the folder changed:\n%s", after)
				}
			})
		}
	}
}

// fakeSigner is an openpgp signing program that leaves a mark and a
// signature git takes, and the mark's path.
func fakeSigner(t *testing.T) (program, mark string) {
	t.Helper()
	bin := t.TempDir()
	mark = filepath.Join(bin, "signed")
	program = filepath.Join(bin, "sign")
	writeFile(t, program, "#!/bin/sh\ncat >/dev/null\ntouch "+mark+"\nprintf '\\n[GNUPG:] SIG_CREATED D 1 8 00 0 0\\n' >&2\nprintf -- '-----BEGIN PGP SIGNATURE-----\\n\\nfake\\n-----END PGP SIGNATURE-----\\n'\n")
	if err := os.Chmod(program, 0o755); err != nil {
		t.Fatal(err)
	}
	return program, mark
}

func signed(t *testing.T, dir, commit string) {
	t.Helper()
	if raw := gitOf(t, dir, "cat-file", "commit", commit); !strings.Contains(raw, "gpgsig -----BEGIN") {
		t.Fatalf("the commit is not signed:\n%s", raw)
	}
}

// Settings the person keeps where only the server's environment says
// (GIT_CONFIG_GLOBAL, XDG_CONFIG_HOME) are found: their name is on the
// commit and their signing signs it.
func TestSettingsFoundThroughTheServersEnvironmentAreThePersons(t *testing.T) {
	sign, mark := fakeSigner(t)
	settings := "[user]\n\tname = Ada\n\temail = ada@example.com\n[commit]\n\tgpgSign = true\n[gpg]\n\tprogram = " + sign + "\n"
	for _, where := range []string{"GIT_CONFIG_GLOBAL", "XDG_CONFIG_HOME"} {
		t.Run(where, func(t *testing.T) {
			dir, in := project(t, "")
			delete(in.GitEnv, "GIT_CONFIG_GLOBAL")
			// Neither place set by the machine running the test: only the one
			// this case sets says where the settings are.
			for _, v := range []string{"GIT_CONFIG_GLOBAL", "XDG_CONFIG_HOME"} {
				t.Setenv(v, "")
				os.Unsetenv(v)
			}
			kept := t.TempDir()
			switch where {
			case "GIT_CONFIG_GLOBAL":
				writeFile(t, filepath.Join(kept, "gitconfig"), settings)
				t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(kept, "gitconfig"))
			default:
				if err := os.Mkdir(filepath.Join(kept, "git"), 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(kept, "git", "config"), settings)
				t.Setenv("XDG_CONFIG_HOME", kept)
			}
			fc := mustFirstCommit(t, in)
			if got := gitOf(t, dir, "log", "-1", "--format=%an <%ae>"); got != "Ada <ada@example.com>" {
				t.Fatalf("the commit is %q", got)
			}
			signed(t, dir, fc.Commit)
			if _, err := os.Lstat(mark); err != nil {
				t.Fatalf("the person's signer did not run: %v", err)
			}
			os.Remove(mark)
		})
	}
}

// An ssh signer that needs its agent reaches it through the socket the
// server's environment names; without it the commit, which must be signed,
// is refused, never made unsigned, and the repository git init made stays
// with no commit.
func TestAnSSHSignerReachesItsAgent(t *testing.T) {
	sshSigning(t)
	bin := t.TempDir()
	sock := filepath.Join(bin, "agent.sock")
	sign := filepath.Join(bin, "ssh-sign")
	writeFile(t, sign, "#!/bin/sh\n[ \"$SSH_AUTH_SOCK\" = \""+sock+"\" ] || { echo 'no agent' >&2; exit 3; }\nfor last; do :; done\nprintf -- '-----BEGIN SSH SIGNATURE-----\\nZmFrZQ==\\n-----END SSH SIGNATURE-----\\n' > \"$last.sig\"\n")
	if err := os.Chmod(sign, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "[user]\n\tname = Ada\n\temail = ada@example.com\n\tsigningKey = key::ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOmR test\n[commit]\n\tgpgSign = true\n[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tprogram = " + sign + "\n"
	t.Setenv("SSH_AUTH_SOCK", sock)
	dir, in := project(t, cfg)
	fc := mustFirstCommit(t, in)
	signed(t, dir, fc.Commit)

	os.Unsetenv("SSH_AUTH_SOCK")
	without, in := project(t, cfg)
	refused(t, in, "first commit could not be made")
	noCommit(t, without)
}

// sshSigning skips the test on a git that cannot sign with ssh (before
// 2.34).
func sshSigning(t *testing.T) {
	t.Helper()
	out, err := exec.Command("git", "version").Output()
	if err != nil {
		t.Skip("git is not installed")
	}
	var major, minor int
	if _, err := fmt.Sscanf(strings.TrimPrefix(strings.TrimSpace(string(out)), "git version "), "%d.%d", &major, &minor); err != nil || major < 2 || major == 2 && minor < 34 {
		t.Skipf("%s cannot sign with ssh", strings.TrimSpace(string(out)))
	}
}

// The folder's check reads a repository's head without reading an object:
// a repository prepared as a partial clone whose head names a missing
// object, judged by a git left to fetch it (as a git before 2.45 does), is
// byte for byte as it was after the check, after the press (which finds a
// head and makes nothing), and after the launch's own read of the commit
// is refused.
func TestTheCheckReadsTheHeadWithoutReadingAnObject(t *testing.T) {
	dir, in := project(t, "")
	gitOf(t, dir, "init", "-q")
	for _, kv := range [][2]string{{"core.repositoryformatversion", "1"}, {"extensions.partialClone", "origin"},
		{"remote.origin.url", filepath.Join(t.TempDir(), "gone")}, {"remote.origin.promisor", "true"}} {
		gitOf(t, dir, "config", kv[0], kv[1])
	}
	branch := gitOf(t, dir, "symbolic-ref", "HEAD")
	writeFile(t, filepath.Join(dir, ".git", filepath.FromSlash(branch)), "0123456789abcdef0123456789abcdef01234567\n")
	fetching := map[string]string{"GIT_NO_LAZY_FETCH": "0", "GIT_CONFIG_NOSYSTEM": "1"}
	before := folderListing(t, dir)
	same := func(after string) {
		t.Helper()
		if now := folderListing(t, dir); now != before {
			t.Fatalf("%s changed the repository:\n%s\nwas\n%s", after, now, before)
		}
	}
	if st, err := gitStateIn(t.Context(), dir, fetching); err != nil || !st.HasCommit {
		t.Fatalf("the check: %+v %v", st, err)
	}
	same("the folder's check")
	if _, refusal, err := repoStateIn(t.Context(), dir, fetching); err != nil || refusal != nil {
		t.Fatalf("the launch's check: %v %v", refusal, err)
	}
	same("the launch's check")
	in.GitEnv = fetching
	if fc, err := EnsureFirstCommit(t.Context(), in); err != nil || fc.Made {
		t.Fatalf("the press: %+v %v", fc, err)
	}
	same("the press")
	if c, err := headCommit(t.Context(), dir); err == nil {
		t.Fatalf("the launch read a commit %s", c)
	}
	same("the launch's read of its base")
}

// The folder's check and the press read the person's settings from the
// same places: a setting kept only where the server's environment says
// (here one that refuses a bare repository found above the folder) gives
// the two the same answer.
func TestTheCheckAndThePressReadTheSameSettings(t *testing.T) {
	_, in := project(t, "")
	delete(in.GitEnv, "GIT_CONFIG_GLOBAL")
	bare := t.TempDir()
	gitOf(t, bare, "init", "-q", "--bare")
	work := filepath.Join(bare, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, settings, "[safe]\n\tbareRepository = explicit\n")
	t.Setenv("GIT_CONFIG_GLOBAL", settings)
	st, err := GitState(t.Context(), work)
	if err != nil || !strings.Contains(st.Message, "safe.bareRepository") {
		t.Fatalf("the check does not read the person's settings: %+v %v", st, err)
	}
	pressed := opened(t, work, os.Getenv("HOME"))
	delete(pressed.GitEnv, "GIT_CONFIG_GLOBAL")
	_, err = EnsureFirstCommit(t.Context(), pressed)
	if err == nil || err.Error() != st.Message {
		t.Fatalf("the press said %v, the check %q", err, st.Message)
	}
	noEntry(t, filepath.Join(work, ".git"))
}

// noCommit says dir's repository has no commit: HEAD names none.
func noCommit(t *testing.T, dir string) {
	t.Helper()
	if out, err := gitTry(dir, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		t.Fatalf("a commit was made: %s", out)
	}
}

// A folder with files and no repository gets a repository and one commit
// holding its files as its ignore file says, with the message, the
// person's name, and a clean status and fsck after; a second call makes
// nothing.
func TestAFolderWithFilesGetsOneCommitAsByHand(t *testing.T) {
	dir, in := project(t, ada)
	writeFile(t, filepath.Join(dir, ".gitignore"), "secret.txt\n")
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	writeFile(t, filepath.Join(dir, "secret.txt"), "key\n")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "sub", "b.txt"), "b\n")
	fc := mustFirstCommit(t, in)
	if !fc.Init || fc.Top != dir {
		t.Fatalf("made %+v", fc)
	}
	if got, want := committed(t, dir), []string{".gitignore", "a.txt", "sub/b.txt"}; !slices.Equal(got, want) {
		t.Fatalf("committed %v, want %v", got, want)
	}
	if got := gitOf(t, dir, "log", "-1", "--format=%an <%ae>|%B"); got != "Ada <ada@example.com>|"+FirstCommitMessage {
		t.Fatalf("the commit: %q", got)
	}
	if !IsFirstCommit(t.Context(), dir, fc.Commit) {
		t.Fatal("not known as Conductor's first commit")
	}
	if st := gitOf(t, dir, "status", "--porcelain"); st != "" {
		t.Fatalf("the status:\n%s", st)
	}
	gitOf(t, dir, "fsck", "--strict")
	again, err := EnsureFirstCommit(t.Context(), in)
	if err != nil || again.Made || gitOf(t, dir, "rev-parse", "HEAD") != fc.Commit {
		t.Fatalf("the second call: %+v %v", again, err)
	}
}

// An empty folder gets an empty first commit: git commit refuses a commit
// of nothing, so the commit is made with --allow-empty in that case alone.
func TestAnEmptyFolderGetsAnEmptyFirstCommit(t *testing.T) {
	dir, in := project(t, ada)
	plain := t.TempDir()
	gitOf(t, plain, "init", "-q")
	if out, err := gitTry(plain, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "-m", "x"); err == nil {
		t.Fatalf("git committed nothing: %s", out)
	}
	mustFirstCommit(t, in)
	if got := committed(t, dir); got != nil {
		t.Fatalf("an empty folder's commit holds %v", got)
	}
	if n := gitOf(t, dir, "rev-list", "--count", "HEAD"); n != "1" {
		t.Fatalf("%s commits", n)
	}
}

// excludesInc is an included file with an identity and an excludes file
// leaving .env out.
func excludesInc(t *testing.T, home, name string) string {
	t.Helper()
	writeFile(t, filepath.Join(home, name+".ignore"), ".env\n")
	inc := filepath.Join(home, name+".inc")
	writeFile(t, inc, "[user]\n\tname = "+name+"\n\temail = "+name+"@example.com\n[core]\n\texcludesFile = "+filepath.Join(home, name+".ignore")+"\n")
	return inc
}

// The person's conditional settings apply as for their own repository: an
// includeIf naming a folder above, and one naming the folder's .git
// exactly, give the identity and the excludes file that leaves .env out.
func TestThePersonsConditionalSettingsApply(t *testing.T) {
	for _, c := range []string{"a folder above", "the exact .git"} {
		t.Run(c, func(t *testing.T) {
			dir, in := project(t, "")
			home := os.Getenv("HOME")
			cond := filepath.Dir(dir) + "/"
			if c == "the exact .git" {
				cond = dir + "/.git"
			}
			writeFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Plain\n\temail = plain@example.com\n[includeIf \"gitdir:"+cond+"\"]\n\tpath = "+excludesInc(t, home, "Worker")+"\n")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			writeFile(t, filepath.Join(dir, ".env"), "TOKEN=1\n")
			mustFirstCommit(t, in)
			if got := committed(t, dir); !slices.Equal(got, []string{"a.txt"}) {
				t.Fatalf("committed %v", got)
			}
			if got := gitOf(t, dir, "log", "-1", "--format=%an"); got != "Worker" {
				t.Fatalf("the commit is %q's", got)
			}
		})
	}
}

// Settings in the XDG file are read beside ~/.gitconfig, the latter's
// winning where both say.
func TestBothGlobalFilesAreRead(t *testing.T) {
	dir, in := project(t, "[user]\n\tname = Ada\n")
	delete(in.GitEnv, "GIT_CONFIG_GLOBAL")
	xdg := t.TempDir()
	if err := os.Mkdir(filepath.Join(xdg, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(xdg, "git", "config"), "[user]\n\temail = ada@example.com\n\tname = Not Ada\n")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	mustFirstCommit(t, in)
	if got := gitOf(t, dir, "log", "-1", "--format=%an <%ae>"); got != "Ada <ada@example.com>" {
		t.Fatalf("the commit is %q's", got)
	}
}

// A system file git is told to leave out (GIT_CONFIG_NOSYSTEM) is not read.
func TestASystemFileGitIsToldToLeaveOutIsNotRead(t *testing.T) {
	dir, in := project(t, ada)
	system := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, system, "[user]\n\tname = System\n")
	in.GitEnv["GIT_CONFIG_SYSTEM"] = system
	mustFirstCommit(t, in)
	if got := gitOf(t, dir, "log", "-1", "--format=%an"); got != "Ada" {
		t.Fatalf("the commit is %q's", got)
	}
}

// The person's default branch is the first branch, and settings behind
// onbranch: for it apply.
func TestTheDefaultBranchAndItsSettingsApply(t *testing.T) {
	dir, in := project(t, "")
	home := os.Getenv("HOME")
	writeFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Plain\n\temail = plain@example.com\n[init]\n\tdefaultBranch = trunk\n[includeIf \"onbranch:trunk\"]\n\tpath = "+excludesInc(t, home, "Trunk")+"\n")
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	mustFirstCommit(t, in)
	if b := gitOf(t, dir, "symbolic-ref", "--short", "HEAD"); b != "trunk" {
		t.Fatalf("HEAD names %q", b)
	}
	if got := gitOf(t, dir, "log", "-1", "--format=%an"); got != "Trunk" {
		t.Fatalf("the commit is %q's", got)
	}
}

// The person's signing signs the commit; a signer that fails refuses it in
// git's own words, nothing committed.
func TestThePersonsSigningSignsTheCommit(t *testing.T) {
	sign, mark := fakeSigner(t)
	dir, in := project(t, "[user]\n\tname = Ada\n\temail = ada@example.com\n[commit]\n\tgpgSign = true\n[gpg]\n\tprogram = "+sign+"\n")
	fc := mustFirstCommit(t, in)
	if _, err := os.Lstat(mark); err != nil {
		t.Fatalf("the person's signer did not run: %v", err)
	}
	signed(t, dir, fc.Commit)

	failing, in := project(t, "[user]\n\tname = Ada\n\temail = ada@example.com\n[commit]\n\tgpgSign = true\n[gpg]\n\tprogram = false\n")
	refused(t, in, "the folder's first commit could not be made: git commit: ")
	noCommit(t, failing)
}

// A clean filter the person's settings define, named by the folder's
// .gitattributes, makes the blob.
func TestThePersonsCleanFilterRuns(t *testing.T) {
	dir, in := project(t, ada+"[filter \"up\"]\n\tclean = tr a-z A-Z\n")
	writeFile(t, filepath.Join(dir, ".gitattributes"), "*.txt filter=up\n")
	writeFile(t, filepath.Join(dir, "a.txt"), "hello\n")
	mustFirstCommit(t, in)
	if blob := gitOf(t, dir, "cat-file", "-p", "HEAD:a.txt"); blob != "HELLO" {
		t.Fatalf("the blob holds %q", blob)
	}
}

// A pre-commit hook of the person's template runs; one that says no
// refuses the commit with its line, nothing committed and nothing left
// staged, so the next press, the hook saying yes, makes it.
func TestThePersonsHookRuns(t *testing.T) {
	for _, says := range []string{"yes", "no"} {
		t.Run(says, func(t *testing.T) {
			template := t.TempDir()
			mark := filepath.Join(t.TempDir(), "ran")
			script := "#!/bin/sh\ntouch " + mark + "\n"
			if says == "no" {
				script += "echo 'the hook says no to this commit' >&2\nexit 1\n"
			}
			if err := os.Mkdir(filepath.Join(template, "hooks"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(template, "hooks", "pre-commit"), script)
			if err := os.Chmod(filepath.Join(template, "hooks", "pre-commit"), 0o755); err != nil {
				t.Fatal(err)
			}
			dir, in := project(t, ada+"[init]\n\ttemplateDir = "+template+"\n")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			if says == "yes" {
				mustFirstCommit(t, in)
			} else {
				refused(t, in, "the hook says no to this commit")
				noCommit(t, dir)
				if staged := gitOf(t, dir, "ls-files", "--cached"); staged != "" {
					t.Fatalf("left staged: %s", staged)
				}
				// The hook says yes now: the next press makes the commit.
				writeFile(t, filepath.Join(dir, ".git", "hooks", "pre-commit"), "#!/bin/sh\nexit 0\n")
				mustFirstCommit(t, in)
			}
			if _, err := os.Stat(mark); err != nil {
				t.Fatalf("the hook did not run: %v", err)
			}
		})
	}
}

// A repository with no commit yet at the folder's top, nothing staged, is
// committed (Init false), and the check says so; with something staged, or
// a reference to a commit on another branch, it is refused in the
// sentence at the check and the press, the index and the folder byte for
// byte as they were.
func TestARepositoryWithNoCommitYet(t *testing.T) {
	dir, in := project(t, ada)
	gitOf(t, dir, "init", "-q")
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	if st, err := GitState(t.Context(), dir); err != nil || st.Message != msgFirstCommit {
		t.Fatalf("the check: %+v %v", st, err)
	}
	fc := mustFirstCommit(t, in)
	if fc.Init {
		t.Fatalf("made %+v", fc)
	}
	if got := committed(t, dir); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("committed %v", got)
	}

	for _, c := range []string{"something staged", "a commit on another branch"} {
		t.Run(c, func(t *testing.T) {
			dir, in := project(t, ada)
			gitOf(t, dir, "init", "-q")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			writeFile(t, filepath.Join(dir, "b.txt"), "b\n")
			if c == "something staged" {
				gitOf(t, dir, "add", "a.txt")
			} else {
				gitOf(t, dir, "add", "a.txt")
				personCommits(t, dir, "theirs")
				gitOf(t, dir, "checkout", "-q", "--orphan", "fresh")
				gitOf(t, dir, "rm", "-q", "--cached", "a.txt")
			}
			before := folderListing(t, dir)
			if st, err := GitState(t.Context(), dir); err != nil || st.Message != msgMakeItYourself {
				t.Fatalf("the check: %+v %v", st, err)
			}
			refused(t, in, msgMakeItYourself)
			if after := folderListing(t, dir); after != before {
				t.Fatalf("the folder changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// A folder below the top of a repository with no commit is refused in the
// sentence, nothing made.
func TestBelowTheTopOfARepositoryWithNoCommit(t *testing.T) {
	dir, _ := project(t, ada)
	gitOf(t, dir, "init", "-q")
	sub := filepath.Join(dir, "app")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(sub, "app.txt"), "a\n")
	before := folderListing(t, dir)
	refused(t, opened(t, sub, os.Getenv("HOME")), msgMakeItYourself)
	if after := folderListing(t, dir); after != before {
		t.Fatalf("the folder changed:\n%s", after)
	}
}

// The bound: more than MaxFirstCommitFiles files or MaxFirstCommitBytes
// bytes of what git would add is refused in the bound's words before
// anything is added; the measure stops at the bound; the repository git
// init made stays, empty.
func TestTheBoundHoldsOnWhatGitWouldAdd(t *testing.T) {
	if n := MaxFirstCommitFiles; n != 5000 || MaxFirstCommitBytes != 200<<20 {
		t.Fatalf("the bound moved: %d files, %d bytes", n, MaxFirstCommitBytes)
	}
	dir, in := project(t, ada)
	for i := range MaxFirstCommitFiles + 100 {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("f%06d", i)), "")
	}
	listed := 0
	in.hold = func(step string) {
		if step == "listed" {
			listed++
		}
	}
	refused(t, in, "This folder has more than 5,000 files and no commit yet. Make its first commit yourself, then launch")
	if listed != MaxFirstCommitFiles+1 {
		t.Fatalf("the measure read %d of the folder's files, not one past the bound", listed)
	}
	noCommit(t, dir)
	if out := gitOf(t, dir, "ls-files", "--cached"); out != "" {
		t.Fatalf("something was added: %d lines", len(strings.Split(out, "\n")))
	}

	big, in := project(t, ada)
	f, err := os.Create(filepath.Join(big, "data.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxFirstCommitBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	refused(t, in, "This folder has more than 200 MB of files and no commit yet")
	noCommit(t, big)
}

// Where git has no identity for the repository, the commit alone is given
// Conductor's: a HOME with no identity at all (unless git guesses one on
// this machine, as it would by hand: then git's own is used, untouched),
// and user.useConfigOnly with none configured. Nothing is written to any
// settings.
func TestWhereGitHasNoIdentityTheCommitIsConductors(t *testing.T) {
	fallback := firstCommitName + " <" + firstCommitEmail + ">"
	for _, c := range []string{"no identity at all", "useConfigOnly with none"} {
		t.Run(c, func(t *testing.T) {
			config := ""
			if c == "useConfigOnly with none" {
				config = "[user]\n\tuseConfigOnly = true\n"
			}
			dir, in := project(t, config)
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			homeBefore := folderListing(t, os.Getenv("HOME"))
			guess := t.TempDir()
			gitOf(t, guess, "init", "-q")
			guessed, guessErr := gitTry(guess, "var", "GIT_AUTHOR_IDENT")
			mustFirstCommit(t, in)
			got := gitOf(t, dir, "log", "-1", "--format=%an <%ae>|%cn <%ce>")
			switch {
			case guessErr != nil || c == "useConfigOnly with none":
				if got != fallback+"|"+fallback {
					t.Fatalf("the commit is %q", got)
				}
			case got != fallback+"|"+fallback && !strings.HasPrefix(guessed, strings.SplitN(got, "|", 2)[0]):
				t.Fatalf("the commit is %q; git guesses %q", got, guessed)
			}
			if after := folderListing(t, os.Getenv("HOME")); after != homeBefore {
				t.Fatalf("the home folder changed:\n%s", after)
			}
			if cfg := gitOf(t, dir, "config", "--local", "--list"); strings.Contains(cfg, "user.") {
				t.Fatalf("an identity was written into the repository's settings:\n%s", cfg)
			}
		})
	}
}

// A repository inside the folder (its .git a folder, or a file naming one
// elsewhere) is left as it is: the commit holds everything else and no
// entry for it, git status shows it untracked, and the bound does not
// count its files.
func TestARepositoryInsideTheFolderIsLeftAsItIs(t *testing.T) {
	for _, kind := range []string{"a .git folder", "a .git file"} {
		t.Run(kind, func(t *testing.T) {
			dir, in := project(t, ada)
			inner := filepath.Join(dir, "vendor", "lib")
			if err := os.MkdirAll(filepath.Dir(inner), 0o755); err != nil {
				t.Fatal(err)
			}
			if kind == "a .git folder" {
				gitOf(t, dir, "init", "-q", filepath.Join("vendor", "lib"))
			} else {
				gitOf(t, dir, "init", "-q", "--separate-git-dir", filepath.Join(t.TempDir(), "lib.git"), filepath.Join("vendor", "lib"))
			}
			for i := range MaxFirstCommitFiles + 1 {
				writeFile(t, filepath.Join(inner, fmt.Sprintf("f%06d", i)), "")
			}
			writeFile(t, filepath.Join(dir, "main.go"), "package main\n")
			mustFirstCommit(t, in)
			if got := committed(t, dir); !slices.Equal(got, []string{"main.go"}) {
				t.Fatalf("committed %v", got)
			}
			if entries := gitOf(t, dir, "ls-files", "-s"); strings.Contains(entries, "160000") || strings.Contains(entries, "vendor") {
				t.Fatalf("the inner repository is in the commit:\n%s", entries)
			}
			if st := gitOf(t, dir, "status", "--porcelain"); st != "?? vendor/" && st != "?? vendor/lib/" {
				t.Fatalf("the status:\n%s", st)
			}
		})
	}
}

// A git past its bound (a pre-commit hook that never ends) is ended with
// its whole process group: refused in words that say so, nothing left
// running, nothing committed.
func TestAGitPastItsBoundIsEnded(t *testing.T) {
	template := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "pid")
	if err := os.Mkdir(filepath.Join(template, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(template, "hooks", "pre-commit"), "#!/bin/sh\necho $$ > "+pidFile+".new && mv "+pidFile+".new "+pidFile+"\nexec sleep 600\n")
	if err := os.Chmod(filepath.Join(template, "hooks", "pre-commit"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, in := project(t, ada+"[init]\n\ttemplateDir = "+template+"\n")
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	in.CommitWait = 2 * time.Second
	refused(t, in, "did not finish within its bound, and was ended")
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the hook never ran: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	// The group was sent SIGKILL as the call returned: what is left is the
	// kernel's delivery and the reaping by the machine's init, which no
	// bound of the code's covers; hookGone bounds the test's wait for it.
	for gone := time.Now().Add(hookGone); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(gone) {
			t.Fatalf("the hook %d is still running %s after the call returned", pid, hookGone)
		}
	}
	noCommit(t, dir)
}

// hookGone bounds the wait for a process sent SIGKILL to be gone: the
// kernel's and init's work on a loaded machine, not a bound of the code's.
const hookGone = 30 * time.Second

// The folder's check makes nothing: a new folder and a repository with no
// commit and nothing staged are answered as a first commit to make; one
// with something staged in the press's sentence.
func TestTheFolderCheckMakesNothing(t *testing.T) {
	dir, _ := project(t, "")
	for _, step := range []struct {
		do   func()
		want string
	}{
		{func() {}, msgFirstCommit},
		{func() { gitOf(t, dir, "init", "-q") }, msgFirstCommit},
		{func() { writeFile(t, filepath.Join(dir, "a.txt"), "a\n"); gitOf(t, dir, "add", "a.txt") }, msgMakeItYourself},
	} {
		step.do()
		before := folderListing(t, dir)
		if st, err := GitState(t.Context(), dir); err != nil || st.Message != step.want {
			t.Fatalf("%+v %v, want %q", st, err, step.want)
		}
		if after := folderListing(t, dir); after != before {
			t.Fatalf("the check changed the folder:\n%s", after)
		}
	}
}

// withHook is a configuration whose template gives every new repository
// the hook name with script.
func withHook(t *testing.T, name, script string) string {
	t.Helper()
	template := t.TempDir()
	if err := os.Mkdir(filepath.Join(template, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(template, "hooks", name), script)
	if err := os.Chmod(filepath.Join(template, "hooks", name), 0o755); err != nil {
		t.Fatal(err)
	}
	return ada + "[init]\n\ttemplateDir = " + template + "\n"
}

// git makes the commit before its post-commit hook runs: a post-commit
// hook that never ends (ended at the commit's bound) and one that exits 1
// leave the commit made, reported made, with nothing to commit after.
func TestACommitMadeBeforeItsPostCommitHookFailedIsMade(t *testing.T) {
	for _, c := range []string{"never ends", "exits 1"} {
		t.Run(c, func(t *testing.T) {
			script := "#!/bin/sh\nexec sleep 600\n"
			if c == "exits 1" {
				script = "#!/bin/sh\necho 'the post-commit hook fails' >&2\nexit 1\n"
			}
			dir, in := project(t, withHook(t, "post-commit", script))
			in.CommitWait = 2 * time.Second
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			fc := mustFirstCommit(t, in)
			if got := committed(t, dir); !slices.Equal(got, []string{"a.txt"}) {
				t.Fatalf("committed %v (%+v)", got, fc)
			}
			if st := gitOf(t, dir, "status", "--porcelain"); st != "" {
				t.Fatalf("the status:\n%s", st)
			}
		})
	}
}

// A git ended at its bound leaves nothing that holds the next press: a
// clean filter that hangs ends the add at its bound, refused; the filter
// set right, the next press commits.
func TestAGitEndedAtItsBoundLeavesNothingInTheWay(t *testing.T) {
	dir, in := project(t, ada+"[filter \"hang\"]\n\tclean = sleep 600\n")
	in.Wait = 3 * time.Second
	writeFile(t, filepath.Join(dir, ".gitattributes"), "*.txt filter=hang\n")
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	refused(t, in, "did not finish within its bound, and was ended")
	noEntry(t, filepath.Join(dir, ".git", "index.lock"))
	writeFile(t, filepath.Join(os.Getenv("HOME"), ".gitconfig"), ada+"[filter \"hang\"]\n\tclean = cat\n")
	mustFirstCommit(t, in)
	if got := committed(t, dir); !slices.Equal(got, []string{".gitattributes", "a.txt"}) {
		t.Fatalf("committed %v", got)
	}
}

// A file staged under a name that is one space is staged work: refused,
// the index and the folder byte for byte as they were.
func TestAFileNamedBySpacesStagedIsStagedWork(t *testing.T) {
	dir, in := project(t, ada)
	gitOf(t, dir, "init", "-q")
	writeFile(t, filepath.Join(dir, " "), "staged\n")
	gitOf(t, dir, "add", "--", " ")
	writeFile(t, filepath.Join(dir, " "), "changed since\n")
	before := folderListing(t, dir)
	refused(t, in, msgMakeItYourself)
	if after := folderListing(t, dir); after != before {
		t.Fatalf("the folder changed:\n%s\nwas\n%s", after, before)
	}
}

// The author and the committer each keep what git gives them: with one
// configured and the other not (user.useConfigOnly), Conductor's name is
// given to the other alone.
func TestTheAuthorAndTheCommitterEachKeepTheirOwn(t *testing.T) {
	fallback := firstCommitName + " <" + firstCommitEmail + ">"
	for _, who := range []string{"author", "committer"} {
		t.Run(who+" configured", func(t *testing.T) {
			dir, in := project(t, "[user]\n\tuseConfigOnly = true\n["+who+"]\n\tname = Ada\n\temail = ada@example.com\n")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			mustFirstCommit(t, in)
			want := "Ada <ada@example.com>|" + fallback
			if who == "committer" {
				want = fallback + "|Ada <ada@example.com>"
			}
			if got := gitOf(t, dir, "log", "-1", "--format=%an <%ae>|%cn <%ce>"); got != want {
				t.Fatalf("the commit is %q, want %q", got, want)
			}
		})
	}
}

// What the person set for git in the server's environment reaches their
// git: signing required by settings given by environment
// (GIT_CONFIG_COUNT) signs the commit; an identity given by environment,
// the author and the committer apart, is used as given.
func TestThePersonsGitSettingsByEnvironmentApply(t *testing.T) {
	t.Run("settings by environment", func(t *testing.T) {
		sign, mark := fakeSigner(t)
		dir, in := project(t, ada)
		for k, v := range map[string]string{"GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "commit.gpgSign", "GIT_CONFIG_VALUE_0": "true", "GIT_CONFIG_KEY_1": "gpg.program", "GIT_CONFIG_VALUE_1": sign} {
			t.Setenv(k, v)
		}
		fc := mustFirstCommit(t, in)
		if _, err := os.Lstat(mark); err != nil {
			t.Fatalf("the signer did not run: %v", err)
		}
		signed(t, dir, fc.Commit)
	})
	t.Run("an identity by environment", func(t *testing.T) {
		dir, in := project(t, "")
		for k, v := range map[string]string{"GIT_AUTHOR_NAME": "Ann", "GIT_AUTHOR_EMAIL": "ann@example.com", "GIT_COMMITTER_NAME": "Cid", "GIT_COMMITTER_EMAIL": "cid@example.com"} {
			t.Setenv(k, v)
		}
		mustFirstCommit(t, in)
		if got := gitOf(t, dir, "log", "-1", "--format=%an <%ae>|%cn <%ce>"); got != "Ann <ann@example.com>|Cid <cid@example.com>" {
			t.Fatalf("the commit is %q", got)
		}
	})
}

// A variable that says where a repository is, set in the server's
// environment, is not the folder's: the folder's own repository gets the
// commit, and the one GIT_DIR names is byte for byte as it was.
func TestWhereTheRepositoryIsIsTheFoldersAlone(t *testing.T) {
	dir, in := project(t, ada)
	other := t.TempDir()
	gitOf(t, other, "init", "-q")
	writeFile(t, filepath.Join(other, "theirs.txt"), "t\n")
	gitOf(t, other, "add", "theirs.txt")
	personCommits(t, other, "theirs")
	before := folderListing(t, other)
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	fc, err := EnsureFirstCommit(t.Context(), in)
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")
	if err != nil || !fc.Made {
		t.Fatalf("%+v %v", fc, err)
	}
	if got := committed(t, dir); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("committed %v", got)
	}
	if after := folderListing(t, other); after != before {
		t.Fatalf("the other repository changed:\n%s", after)
	}
}

// Every way out between the add and a commit that did not land puts the
// index back: the caller's context ended after the add, and each of the
// two questions after it (what is staged, whose identity) past its bound.
// Nothing is staged afterwards, and the next press commits.
func TestEveryFailureAfterTheAddPutsTheIndexBack(t *testing.T) {
	for _, step := range []string{"the caller's end", "added", "asked"} {
		t.Run(step, func(t *testing.T) {
			dir, in := project(t, ada)
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			settings := filepath.Join(os.Getenv("HOME"), ".gitconfig")
			fifo := filepath.Join(t.TempDir(), "held")
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			in.Wait = 3 * time.Second
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			in.hold = func(at string) {
				switch {
				case at == "added" && step == "the caller's end":
					cancel()
				case at == step:
					// Every git that reads its settings now waits on the
					// pipe, until its bound.
					writeFile(t, settings, ada+"[include]\n\tpath = "+fifo+"\n")
				case at == "undo":
					writeFile(t, settings, ada)
				}
			}
			fc, err := EnsureFirstCommit(ctx, in)
			writeFile(t, settings, ada)
			if err == nil || fc.Made {
				t.Fatalf("%+v %v", fc, err)
			}
			noCommit(t, dir)
			if staged := gitOf(t, dir, "ls-files", "--cached"); staged != "" {
				t.Fatalf("left staged: %q", staged)
			}
			in.hold = nil
			mustFirstCommit(t, in)
		})
	}
}

// A hook's own git behaves as the person's: a pre-commit hook that asks a
// local repository (git ls-remote) runs as it does for them, and the
// commit is made.
func TestAHooksOwnGitBehavesAsThePersons(t *testing.T) {
	mirror := t.TempDir()
	gitOf(t, mirror, "init", "-q", "--bare")
	dir, in := project(t, withHook(t, "pre-commit", "#!/bin/sh\nexec git ls-remote "+mirror+" >/dev/null\n"))
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	mustFirstCommit(t, in)
}
