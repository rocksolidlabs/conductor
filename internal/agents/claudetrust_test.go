package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// trustHome is a home with a .claude.json that holds text, and what its
// environment answers.
func trustHome(t *testing.T, text string) (home, file string, getenv func(string) string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(home, ".claude.json")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, file, func(k string) string { return map[string]string{"HOME": home}[k] }
}

// stays is a folder that is the launch's all along.
func stays() bool { return true }

func trusted(t *testing.T, file, root string) bool {
	t.Helper()
	var conf struct {
		Projects map[string]struct {
			Trust bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &conf)
	}
	if err != nil {
		t.Fatal(err)
	}
	return conf.Projects[root].Trust
}

// Trusting a folder changes that one key: every other one keeps its place and
// its text, the file its mode, and nothing of ours is left beside it.
func TestClaudeTrustChangesOneKey(t *testing.T) {
	home, file, getenv := trustHome(t, `{"numStartups":1e3,"oauthAccount":{"name":"A \u00e9"},"projects":{"/a":{"hasTrustDialogAccepted":false,"lastCost":0.10},"/b":{"history":[]}},"z":null}`)
	if err := saveClaudeTrust(t.Context(), getenv, "/a", "/a", stays); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"numStartups":1e3,"oauthAccount":{"name":"A \u00e9"},"projects":{"/a":{"hasTrustDialogAccepted":true,"lastCost":0.10},"/b":{"history":[]}},"z":null}`; !sameJSON(b, []byte(want)) {
		t.Errorf("the file is\n%s\nwant\n%s", b, want)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("its mode: %v %v", fi.Mode(), err)
	}
	if list, err := os.ReadDir(home); err != nil || len(list) != 1 {
		t.Errorf("left beside it: %v %v", list, err)
	}
}

// A folder Claude Code has not seen gets its entry, in a file without projects
// too; one that is trusted already is not written again.
func TestClaudeTrustAddsAFolder(t *testing.T) {
	for _, text := range []string{`{}`, `{"projects":null}`, `{"projects":{}}`, `{"projects":{"/new":null}}`} {
		_, file, getenv := trustHome(t, text)
		if err := saveClaudeTrust(t.Context(), getenv, "/new", "/new", stays); err != nil || !trusted(t, file, "/new") {
			t.Errorf("%s: %v, trusted %v", text, err, trusted(t, file, "/new"))
		}
		before, _ := os.Stat(file)
		if err := saveClaudeTrust(t.Context(), getenv, "/new", "/new", stays); err != nil {
			t.Errorf("%s, again: %v", text, err)
		}
		if after, _ := os.Stat(file); !os.SameFile(before, after) {
			t.Errorf("%s: trusted already, and written again", text)
		}
	}
}

// loginAt is the environment of a login of home whose settings are in folder.
func loginAt(home, folder string) func(string) string {
	return func(k string) string { return map[string]string{"HOME": home, "CLAUDE_CONFIG_DIR": folder}[k] }
}

// linkedLogin is that of one in the folder work of home, whose settings file is a
// link to file.
func linkedLogin(t *testing.T, home, file string) func(string) string {
	t.Helper()
	work := filepath.Join(home, "work")
	if err := errors.Join(os.Mkdir(work, 0o700), os.Symlink(file, filepath.Join(work, ".claude.json"))); err != nil {
		t.Fatal(err)
	}
	return loginAt(home, work)
}

// The file is the one of the login the agent starts with, whose folder may be
// named from the one it starts in, or by a link. A link of the file stays a link,
// and what it leads to is changed.
func TestClaudeTrustFindsTheFile(t *testing.T) {
	home, file, _ := trustHome(t, `{}`)
	kept, proj := filepath.Join(home, "kept.json"), filepath.Join(home, "proj")
	own, link := filepath.Join(proj, ".login", ".claude.json"), filepath.Join(home, "link")
	if err := errors.Join(os.WriteFile(kept, []byte(`{}`), 0o600), os.MkdirAll(filepath.Dir(own), 0o700), os.WriteFile(own, []byte(`{}`), 0o600), os.Symlink(filepath.Dir(own), link)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, tc := range []struct {
		root   string
		getenv func(string) string
		want   string
	}{
		{"/a", linkedLogin(t, home, kept), kept},
		{"/b", loginAt(home, ".login"), own},
		{"/c", loginAt(home, link), own},
	} {
		if err := saveClaudeTrust(ctx, tc.getenv, proj, tc.root, stays); err != nil || !trusted(t, tc.want, tc.root) || trusted(t, file, tc.root) {
			t.Errorf("%s in %s: %v, there %v, in the home's %v", tc.root, tc.want, err, trusted(t, tc.want, tc.root), trusted(t, file, tc.root))
		}
	}
	if fi, err := os.Lstat(filepath.Join(home, "work", ".claude.json")); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link: %v %v", fi.Mode(), err)
	}
}

// A file that two logins share, one by a link, keeps what each of them adds, and
// Claude Code's lock counts under either name.
func TestClaudeTrustSharesAFile(t *testing.T) {
	home, file, getenv := trustHome(t, `{}`)
	linked := linkedLogin(t, home, file)
	var all sync.WaitGroup
	for i := range 20 {
		env := getenv
		if i%2 == 1 {
			env = linked
		}
		all.Go(func() {
			if err := saveClaudeTrust(t.Context(), env, fmt.Sprint("/", i), fmt.Sprint("/", i), stays); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	for i := range 20 {
		if !trusted(t, file, fmt.Sprint("/", i)) {
			t.Errorf("/%d is lost", i)
		}
	}
	for _, held := range []string{file, filepath.Join(home, "work", ".claude.json")} {
		if err := os.Mkdir(held+".lock", 0o755); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if err := saveClaudeTrust(ctx, linked, "/a", "/a", stays); err == nil || trusted(t, file, "/a") {
			t.Errorf("held by %s: %v, trusted %v", held, err, trusted(t, file, "/a"))
		}
		if err := os.Remove(held + ".lock"); err != nil {
			t.Errorf("its lock was taken away: %v", err)
		}
	}
	if list, _ := filepath.Glob(filepath.Join(home, "*", ".*.lock")); len(list) > 0 {
		t.Errorf("left: %q", list)
	}
}

// A home that is a repository is not trusted for a folder in it: the folder is.
func TestClaudeTrustInAHomeThatIsARepository(t *testing.T) {
	home, file, getenv := trustHome(t, `{}`)
	notes := filepath.Join(home, "notes")
	if err := saveClaudeTrust(t.Context(), getenv, notes, home, stays); err != nil || !trusted(t, file, notes) || trusted(t, file, home) {
		t.Errorf("%v: the folder %v, the home %v", err, trusted(t, file, notes), trusted(t, file, home))
	}
}

// What it may not change or cannot read it leaves as it is, and the agent asks:
// the home folder, whose trust would reach every plain folder below it, and one
// above it; a file that is not there or not what it should be; and any, once the
// launch is over.
func TestClaudeTrustLeavesItToBeAsked(t *testing.T) {
	home, file, getenv := trustHome(t, `{}`)
	for _, root := range []string{home, filepath.Dir(home), "/"} {
		if err := saveClaudeTrust(t.Context(), getenv, root, root, stays); err != nil || trusted(t, file, root) {
			t.Errorf("%s: %v, trusted %v", root, err, trusted(t, file, root))
		}
	}
	for _, text := range []string{``, `[]`, `{"projects":[]}`, `{"projects":{"/a":7}}`, `{"a":1} {`} {
		_, file, getenv := trustHome(t, text)
		err := saveClaudeTrust(t.Context(), getenv, "/a", "/a", stays)
		if b, _ := os.ReadFile(file); err == nil || string(b) != text {
			t.Errorf("%q: %v, and it holds %q", text, err, b)
		}
	}
	_, none, getenvNone := trustHome(t, `{}`)
	if err := errors.Join(os.Remove(none), saveClaudeTrust(t.Context(), getenvNone, "/a", "/a", stays)); err != nil {
		t.Errorf("no file: %v", err)
	}
	if _, err := os.Stat(none); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no file, and one was made: %v", err)
	}
	ended, end := context.WithCancel(t.Context())
	end()
	if err := saveClaudeTrust(ended, getenv, "/a", "/a", stays); err == nil || trusted(t, file, "/a") {
		t.Errorf("a launch that is over: %v, trusted %v", err, trusted(t, file, "/a"))
	}
	if _, err := os.Stat(file + ".lock"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("its lock: %v", err)
	}
}

// whileHeld is a launch's context that runs fn when it is first asked whether it is
// over, which is while another has the lock that the launch waits for.
type whileHeld struct {
	context.Context
	fn func()
}

func (c whileHeld) Err() error { c.fn(); return c.Context.Err() }

// What changes while it waits for a lock, or while the new file is made ready, is
// seen before that takes the old one's place: a launch that is over and a folder
// that was moved leave nothing trusted, a login that has another file by then leaves
// the one it had as it is. No lock is left, wherever its folder is by then.
func TestClaudeTrustSeesWhatChangesMeanwhile(t *testing.T) {
	move := func(func()) error { return os.Rename("proj", "was") }
	for what, c := range map[string]struct {
		named, login string // the login's folder as the launch names it, and where that is
		change       func(end func()) error
	}{
		"its launch ends":                    {"~/login", "login", func(end func()) error { end(); return nil }},
		"its folder is moved":                {"~/login", "login", move},
		"its folder is moved, the login too": {".login", "proj/.login", move},
		"its login has another file": {"~/login", "login", func(func()) error {
			return errors.Join(os.Remove("login/.claude.json"), os.Symlink("../other.json", "login/.claude.json"))
		}},
		"its login is another": {"~/link", "login", func(func()) error {
			return errors.Join(os.Remove("link"), os.Symlink("other", "link"))
		}},
	} {
		own := c.login + "/.claude.json.lock"
		for when, lock := range map[string]string{"at its login's lock": own, "at the file's lock": ".claude.json.lock", "before the last step": ""} {
			t.Run(what+" "+when, func(t *testing.T) {
				home, file, _ := trustHome(t, `{}`)
				t.Chdir(home)
				if err := errors.Join(os.MkdirAll("proj/.login", 0o700), os.Mkdir("login", 0o700), os.Mkdir("other", 0o700), os.Symlink("login", "link"), os.WriteFile("other.json", []byte(`{}`), 0o600),
					os.Symlink(file, "proj/.login/.claude.json"), os.Symlink(file, "login/.claude.json"), os.Symlink("../other.json", "other/.claude.json")); err != nil {
					t.Fatal(err)
				}
				ctx, end := context.WithCancel(t.Context())
				defer end()
				var once sync.Once
				change := func() {
					once.Do(func() {
						var err error
						if lock != "" {
							err = os.Remove(lock)
						}
						if err = errors.Join(err, c.change(end)); err != nil {
							t.Error(err)
						}
					})
				}
				launch := context.Context(whileHeld{ctx, change})
				if lock == "" {
					launch = ctx
					t.Cleanup(ReplaceChmod(func(p string, m fs.FileMode) error { change(); return os.Chmod(p, m) }))
				} else if err := os.Mkdir(lock, 0o755); err != nil {
					t.Fatal(err)
				}
				still := func() bool { _, err := os.Stat("proj"); return err == nil }
				err := saveClaudeTrust(launch, loginAt(home, strings.Replace(c.named, "~", home, 1)), filepath.Join(home, "proj"), "/a", still)
				// Who waited at its login's lock reads only then which file that has.
				want := what == "its login has another file" && lock == own
				if had, has := trusted(t, file, "/a"), trusted(t, "other.json", "/a"); had || has != want || (err == nil) != want {
					t.Errorf("%v; trusted in the file it had: %v, in the other: %v", err, had, has)
				}
				if err := filepath.WalkDir(".", func(p string, _ fs.DirEntry, err error) error {
					if strings.HasSuffix(p, ".lock") || strings.Contains(p, ".conductor-") {
						t.Errorf("left: %s", p)
					}
					return err
				}); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

// Who does not wait for its locks may put a file of theirs in its file's place, or
// a whole login with a lock of its own in its login's. What is there then stays as
// it is, that lock too, and the agent asks.
func TestClaudeTrustLeavesWhatOthersPutThere(t *testing.T) {
	const theirs = `{"theirs":1}`
	write := func(name, text string) error { return os.WriteFile(name, []byte(text), 0o600) }
	login := func(file func() error) func() error {
		return func() error {
			return errors.Join(os.Rename("login", "gone"), os.Mkdir("login", 0o700), file(), os.Mkdir("login/.claude.json.lock", 0o755))
		}
	}
	for what, c := range map[string]struct {
		linked bool   // its login's file is a link to the home's
		lock   string // held by another until the change; without one the change comes before the last step
		put    func() error
		stays  string // what its login's file holds afterwards
		locked bool   // the lock put there is there
	}{
		"a file, moved there":   {put: func() error { return errors.Join(write("new", theirs), os.Rename("new", "login/.claude.json")) }, stays: theirs},
		"a file, written there": {put: func() error { return write("login/.claude.json", theirs) }, stays: theirs},
		"a lock, where its own was": {put: func() error {
			return errors.Join(os.Remove("login/.claude.json.lock"), os.Mkdir("login/.claude.json.lock", 0o755))
		}, stays: `{}`, locked: true},
		"a login, as it waits for its lock":     {lock: "login/.claude.json.lock", put: login(func() error { return write("login/.claude.json", theirs) }), stays: theirs, locked: true},
		"a login whose file holds the same":     {lock: "login/.claude.json.lock", put: login(func() error { return write("login/.claude.json", `{}`) }), stays: `{}`, locked: true},
		"a login that has the very same file":   {linked: true, lock: ".claude.json.lock", put: login(func() error { return os.Symlink("../.claude.json", "login/.claude.json") }), stays: `{}`, locked: true},
		"a login that has it, at the last step": {linked: true, put: login(func() error { return os.Symlink("../.claude.json", "login/.claude.json") }), stays: `{}`, locked: true},
	} {
		t.Run(what, func(t *testing.T) {
			home, _, _ := trustHome(t, `{}`)
			t.Chdir(home)
			own := func() error { return write("login/.claude.json", `{}`) }
			if c.linked {
				own = func() error { return os.Symlink("../.claude.json", "login/.claude.json") }
			}
			if err := errors.Join(os.Mkdir("login", 0o700), own()); err != nil {
				t.Fatal(err)
			}
			var once sync.Once
			put := func() {
				once.Do(func() {
					var err error
					if c.lock != "" {
						err = os.Remove(c.lock)
					}
					if err = errors.Join(err, c.put()); err != nil {
						t.Error(err)
					}
				})
			}
			launch := context.Context(whileHeld{t.Context(), put})
			if c.lock == "" {
				launch = t.Context()
				t.Cleanup(ReplaceChmod(func(p string, m fs.FileMode) error { put(); return os.Chmod(p, m) }))
			} else if err := os.Mkdir(c.lock, 0o755); err != nil {
				t.Fatal(err)
			}
			err := saveClaudeTrust(launch, loginAt(home, filepath.Join(home, "login")), "/a", "/a", stays)
			if b, rerr := os.ReadFile("login/.claude.json"); err == nil || rerr != nil || string(b) != c.stays {
				t.Errorf("%v; the file there holds %s (%v), want %s", err, b, rerr, c.stays)
			}
			var locks []string
			if err := filepath.WalkDir(".", func(p string, _ fs.DirEntry, err error) error {
				if strings.HasSuffix(p, ".lock") || strings.Contains(p, ".conductor-") {
					locks = append(locks, p)
				}
				return err
			}); err != nil {
				t.Error(err)
			}
			if want := map[bool]int{true: 1}[c.locked]; len(locks) != want || c.locked && locks[0] != "login/.claude.json.lock" {
				t.Errorf("left: %q; another's lock is there: %v", locks, c.locked)
			}
		})
	}
}
