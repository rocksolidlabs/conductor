package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	if err := saveClaudeTrust(t.Context(), getenv, "/a", "/a"); err != nil {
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
		if err := saveClaudeTrust(t.Context(), getenv, "/new", "/new"); err != nil || !trusted(t, file, "/new") {
			t.Errorf("%s: %v, trusted %v", text, err, trusted(t, file, "/new"))
		}
		before, _ := os.Stat(file)
		if err := saveClaudeTrust(t.Context(), getenv, "/new", "/new"); err != nil {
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
		if err := saveClaudeTrust(ctx, tc.getenv, proj, tc.root); err != nil || !trusted(t, tc.want, tc.root) || trusted(t, file, tc.root) {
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
			if err := saveClaudeTrust(t.Context(), env, fmt.Sprint("/", i), fmt.Sprint("/", i)); err != nil {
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
		if err := saveClaudeTrust(ctx, linked, "/a", "/a"); err == nil || trusted(t, file, "/a") {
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
	if err := saveClaudeTrust(t.Context(), getenv, notes, home); err != nil || !trusted(t, file, notes) || trusted(t, file, home) {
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
		if err := saveClaudeTrust(t.Context(), getenv, root, root); err != nil || trusted(t, file, root) {
			t.Errorf("%s: %v, trusted %v", root, err, trusted(t, file, root))
		}
	}
	for _, text := range []string{``, `[]`, `{"projects":[]}`, `{"projects":{"/a":7}}`, `{"a":1} {`} {
		_, file, getenv := trustHome(t, text)
		err := saveClaudeTrust(t.Context(), getenv, "/a", "/a")
		if b, _ := os.ReadFile(file); err == nil || string(b) != text {
			t.Errorf("%q: %v, and it holds %q", text, err, b)
		}
	}
	_, none, getenvNone := trustHome(t, `{}`)
	if err := errors.Join(os.Remove(none), saveClaudeTrust(t.Context(), getenvNone, "/a", "/a")); err != nil {
		t.Errorf("no file: %v", err)
	}
	if _, err := os.Stat(none); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no file, and one was made: %v", err)
	}
	ended, end := context.WithCancel(t.Context())
	end()
	if err := saveClaudeTrust(ended, getenv, "/a", "/a"); err == nil || trusted(t, file, "/a") {
		t.Errorf("a launch that is over: %v, trusted %v", err, trusted(t, file, "/a"))
	}
	if _, err := os.Stat(file + ".lock"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("its lock: %v", err)
	}
}
