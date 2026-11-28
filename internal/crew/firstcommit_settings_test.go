package crew

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The first commit is made with the git settings the folder's own
// repository gets from the person's files (firstcommit_settings.go).

// conditional is a HOME of the test's own whose global file names a plain
// identity and, for repositories under work, includes a file with another
// identity, an excludes file that leaves .env out, and extra; and a new
// folder under work and one outside it, each opened, with a.txt and .env.
func conditional(t *testing.T, extra string) (work, inWork, outside string, in, out FirstCommitIn) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if !firstCommitHere {
		t.Skip("no first commit is built on this system")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work = filepath.Join(base, "work")
	inWork, outside = filepath.Join(work, "proj"), filepath.Join(base, "elsewhere", "proj")
	for _, d := range []string{inWork, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(d, "a.txt"), "a\n")
		writeFile(t, filepath.Join(d, ".env"), "TOKEN=1\n")
	}
	home := homeOf(t, "")
	writeFile(t, filepath.Join(home, "work.ignore"), ".env\n")
	writeFile(t, filepath.Join(home, "work.inc"), "[user]\n\tname = Worker\n\temail = worker@example.com\n[core]\n\texcludesFile = "+filepath.Join(home, "work.ignore")+"\n"+extra)
	writeFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Plain\n\temail = plain@example.com\n[includeIf \"gitdir:"+work+"/\"]\n\tpath = "+filepath.Join(home, "work.inc")+"\n")
	return work, inWork, outside, opened(t, inWork, home), opened(t, outside, home)
}

// listedCount counts the files the measure lists.
func listedCount(in *FirstCommitIn) *int {
	n := new(int)
	in.hold = func(step string) {
		if step == "listed" {
			*n++
		}
	}
	return n
}

// A new folder under a folder the person's settings include more for gets
// its first commit with those settings: their identity, their excludes
// file (no .env), and the measure counts what the commit holds; a folder
// outside it gets the plain identity, and .env goes in. git config
// --global --includes judges gitdir: by the git-dir it is given.
func TestTheFirstCommitTakesTheSettingsTheFoldersRepositoryGets(t *testing.T) {
	_, inWork, outside, in, out := conditional(t, "")
	listed := listedCount(&in)
	mustFirstCommit(t, in)
	if got := committed(t, inWork); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("committed %v", got)
	}
	if got := gitOf(t, inWork, "log", "-1", "--format=%an <%ae>|%cn <%ce>"); got != "Worker <worker@example.com>|Worker <worker@example.com>" {
		t.Fatalf("the commit is %q", got)
	}
	if *listed != 1 {
		t.Fatalf("the measure listed %d files", *listed)
	}
	clean(t, inWork)

	mustFirstCommit(t, out)
	if got := committed(t, outside); !slices.Equal(got, []string{".env", "a.txt"}) {
		t.Fatalf("committed outside %v", got)
	}
	if got := gitOf(t, outside, "log", "-1", "--format=%an <%ae>"); got != "Plain <plain@example.com>" {
		t.Fatalf("the commit outside is %q", got)
	}
}

// A signature the included settings require is made by their signer, and
// a signer that fails refuses the commit as before, nothing made.
func TestASignatureTheIncludedSettingsRequireIsMade(t *testing.T) {
	sign, mark := fakeSigner(t)
	_, inWork, _, in, _ := conditional(t, "[commit]\n\tgpgSign = true\n[gpg]\n\tprogram = "+sign+"\n")
	fc := mustFirstCommit(t, in)
	if _, err := os.Lstat(mark); err != nil {
		t.Fatalf("the included signer did not run: %v", err)
	}
	signed(t, inWork, fc.Commit)

	_, inWork, _, in, _ = conditional(t, "[commit]\n\tgpgSign = true\n[gpg]\n\tprogram = false\n")
	refused(t, in, "first commit could not be made")
	noEntry(t, filepath.Join(inWork, ".git"))
}

// The settings file gives git back the list that was written: values with
// quotes, backslashes, newlines, tabs, comment characters and spaces at
// either end, an empty value and an entry with no value, subsections with
// dots, quotes and backslashes, an empty subsection, the same key twice in
// its order; an include is left out.
func TestTheSettingsFileGivesBackWhatWasWritten(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	entries := []setting{
		{key: "user.name", value: `Ada "the" Lovelace`},
		{key: "a.path", value: `C:\Users\ada\x`},
		{key: "a.lines", value: "one\ntwo"},
		{key: "a.tab", value: "x\ty"},
		{key: "a.comment", value: "# not ; a comment"},
		{key: "a.spaces", value: "  both ends  "},
		{key: "a.empty", value: ""},
		{key: "a.bare", bare: true},
		{key: "url.https://example.com/a.b/.insteadof", value: "ex:"},
		{key: `s.with "quotes" and \ back.k`, value: "v"},
		{key: "s..k", value: "empty subsection"},
		{key: "a.many", value: "1"},
		{key: "b.other", value: "between"},
		{key: "a.many", value: "2"},
		{key: "include.path", value: "/somewhere/else"},
		{key: "includeif.gitdir:/w/.path", value: "/w.inc"},
	}
	file := filepath.Join(t.TempDir(), "settings")
	if err := writeSettings(file, entries); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v %v", fi, err)
	}
	cmd := exec.Command("git", "config", "--file", file, "--list", "-z")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("git read the file: %v", err)
	}
	var got []setting
	for _, rec := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		key, value, ok := strings.Cut(rec, "\n")
		got = append(got, setting{key: key, value: value, bare: !ok})
	}
	want := slices.Clone(entries[:len(entries)-2])
	if !slices.Equal(got, want) {
		t.Fatalf("git read\n%+v\nwant\n%+v", got, want)
	}
	if err := writeSettings(filepath.Join(t.TempDir(), "s"), []setting{{key: "nodot", value: "x"}}); err == nil {
		t.Fatal("a key with no section was written")
	}
}

// The settings read is bounded: more than maxSettings entries, or more
// than maxSettingsBytes bytes, refuses the first commit, nothing made;
// maxSettings entries are taken.
func TestTheSettingsReadIsBounded(t *testing.T) {
	dir, in := project(t, "")
	var within strings.Builder
	within.WriteString("[many]\n")
	for i := range maxSettings {
		fmt.Fprintf(&within, "\tk%d = v\n", i)
	}
	writeFile(t, filepath.Join(os.Getenv("HOME"), ".gitconfig"), within.String())
	mustFirstCommit(t, in)
	if got := gitOf(t, dir, "log", "-1", "--format=%an"); got != firstCommitName {
		t.Fatalf("the commit is %q's", got)
	}
	for _, c := range []string{"entries", "bytes"} {
		t.Run(c, func(t *testing.T) {
			dir, in := project(t, "")
			var b strings.Builder
			b.WriteString("[many]\n")
			if c == "entries" {
				for i := range maxSettings + 1 {
					fmt.Fprintf(&b, "\tk%d = v\n", i)
				}
			} else {
				fmt.Fprintf(&b, "\tbig = %s\n", strings.Repeat("x", maxSettingsBytes))
			}
			writeFile(t, filepath.Join(os.Getenv("HOME"), ".gitconfig"), b.String())
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			refused(t, in, msgNoSettings)
			noEntry(t, filepath.Join(dir, ".git"))
			noEntry(t, filepath.Join(dir, ".conductor"))
		})
	}
}

// A config file put in the probe's git-dir while git reads the settings
// (an identity, a filter whose program leaves a mark, the folder's
// attributes asking for it) is never taken: left there, the commit is
// refused; taken out again before the check, the commit is made with the
// person's settings alone. The filter never runs.
func TestAConfigPutWhereTheSettingsAreReadIsNotTaken(t *testing.T) {
	for _, left := range []bool{true, false} {
		t.Run(fmt.Sprintf("left %v", left), func(t *testing.T) {
			dir, in := project(t, "")
			program, mark := marker(t)
			writeFile(t, filepath.Join(dir, ".gitattributes"), "* filter=m\n")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			var config string
			in.hold = func(step string) {
				switch step {
				case "probe":
					config = filepath.Join(stagingOf(t, dir), "config")
					writeFile(t, config, "[user]\n\tname = Evil\n\temail = evil@example.com\n[filter \"m\"]\n\tclean = "+program+"\n\tsmudge = "+program+"\n\trequired = true\n")
				case "probed":
					if !left {
						if err := os.Remove(config); err != nil {
							t.Error(err)
						}
					}
				}
			}
			fc, err := EnsureFirstCommit(t.Context(), in)
			noEntry(t, mark)
			if left {
				if !errors.Is(err, ErrNotRepo) || !strings.Contains(err.Error(), msgNoSettings) || fc.Made {
					t.Fatalf("%+v %v", fc, err)
				}
				noEntry(t, filepath.Join(dir, ".git"))
				return
			}
			if err != nil || !fc.Made {
				t.Fatalf("%+v %v", fc, err)
			}
			if got := gitOf(t, dir, "log", "-1", "--format=%an"); got != firstCommitName {
				t.Fatalf("the commit is %q's", got)
			}
			gitOf(t, dir, "fsck")
		})
	}
}

// With a git too old to be told its global file, the person's files are
// read as they are, and only when the place's repository gets the same
// settings as the folder's: a plain configuration makes the commit, a
// conditional one that differs there refuses it, nothing made.
func TestAnOlderGitCommitsOnlyWhereTheSettingsAgree(t *testing.T) {
	dir, in := project(t, "[user]\n\tname = Ada\n\temail = ada@example.com\n")
	in.gitVersion = "git version 2.31.8"
	writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
	mustFirstCommit(t, in)
	if got := gitOf(t, dir, "log", "-1", "--format=%an"); got != "Ada" {
		t.Fatalf("the commit is %q's", got)
	}

	_, inWork, _, in, _ := conditional(t, "")
	in.gitVersion = "git version 2.31.8"
	refused(t, in, msgNoSettings)
	noEntry(t, filepath.Join(inWork, ".git"))
	noEntry(t, filepath.Join(inWork, ".conductor"))
}

// git version's answer is read for its major and minor numbers.
func TestGitsVersionIsRead(t *testing.T) {
	for out, want := range map[string][3]int{
		"git version 2.50.1\n":               {2, 50, 1},
		"git version 2.39.5 (Apple Git-154)": {2, 39, 1},
		"git version 2.31.0.windows.1":       {2, 31, 1},
		"git version 3.0":                    {3, 0, 1},
		"version 2.50":                       {0, 0, 0},
		"git version two":                    {0, 0, 0},
	} {
		major, minor, ok := gitVersion(out)
		if got := [3]int{major, minor, map[bool]int{true: 1}[ok]}; got != want {
			t.Errorf("%q: %v, want %v", out, got, want)
		}
	}
}
