package agents

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if err := saveClaudeTrust(getenv, "/a", "/a"); err != nil {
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
		if err := saveClaudeTrust(getenv, "/new", "/new"); err != nil || !trusted(t, file, "/new") {
			t.Errorf("%s: %v, trusted %v", text, err, trusted(t, file, "/new"))
		}
		before, _ := os.Stat(file)
		if err := saveClaudeTrust(getenv, "/new", "/new"); err != nil {
			t.Errorf("%s, again: %v", text, err)
		}
		if after, _ := os.Stat(file); !os.SameFile(before, after) {
			t.Errorf("%s: trusted already, and written again", text)
		}
	}
}

// The file is the one of the account the agent starts with. A link of it stays
// a link, and what it leads to is changed.
func TestClaudeTrustFindsTheFile(t *testing.T) {
	home, file, _ := trustHome(t, `{}`)
	account := filepath.Join(home, "work")
	if err := os.Mkdir(account, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(account, ".claude.json")
	kept := filepath.Join(home, "kept.json")
	if err := errors.Join(os.WriteFile(kept, []byte(`{}`), 0o600), os.Symlink(kept, link)); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": home, "CLAUDE_CONFIG_DIR": account}
	if err := saveClaudeTrust(func(k string) string { return env[k] }, "/a", "/a"); err != nil || !trusted(t, kept, "/a") || trusted(t, file, "/a") {
		t.Errorf("%v: the account's %v, the home's %v", err, trusted(t, kept, "/a"), trusted(t, file, "/a"))
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link: %v %v", fi.Mode(), err)
	}
}

// A home that is a repository is not trusted for a folder in it: the folder is.
func TestClaudeTrustInAHomeThatIsARepository(t *testing.T) {
	home, file, getenv := trustHome(t, `{}`)
	notes := filepath.Join(home, "notes")
	if err := saveClaudeTrust(getenv, notes, home); err != nil || !trusted(t, file, notes) || trusted(t, file, home) {
		t.Errorf("%v: the folder %v, the home %v", err, trusted(t, file, notes), trusted(t, file, home))
	}
}

// What it may not change or cannot read it leaves as it is, and the agent asks:
// the home folder, whose trust would reach every plain folder below it, and one
// above it; a file that is not there or not what it should be; and one that
// Claude Code holds at that moment.
func TestClaudeTrustLeavesItToBeAsked(t *testing.T) {
	home, file, getenv := trustHome(t, `{}`)
	for _, root := range []string{home, filepath.Dir(home), "/"} {
		if err := saveClaudeTrust(getenv, root, root); err != nil || trusted(t, file, root) {
			t.Errorf("%s: %v, trusted %v", root, err, trusted(t, file, root))
		}
	}
	for _, text := range []string{``, `[]`, `{"projects":[]}`, `{"projects":{"/a":7}}`, `{"a":1} {`} {
		_, file, getenv := trustHome(t, text)
		err := saveClaudeTrust(getenv, "/a", "/a")
		if b, _ := os.ReadFile(file); err == nil || string(b) != text {
			t.Errorf("%q: %v, and it holds %q", text, err, b)
		}
	}
	t.Chdir(home) // a folder of its own named from the one it starts in
	if err := saveClaudeTrust(func(k string) string { return map[string]string{"HOME": home, "CLAUDE_CONFIG_DIR": "."}[k] }, "/a", "/a"); err != nil || trusted(t, file, "/a") {
		t.Errorf("a relative folder: %v, trusted %v", err, trusted(t, file, "/a"))
	}
	_, none, getenvNone := trustHome(t, `{}`)
	if err := errors.Join(os.Remove(none), saveClaudeTrust(getenvNone, "/a", "/a")); err != nil {
		t.Errorf("no file: %v", err)
	}
	if _, err := os.Stat(none); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no file, and one was made: %v", err)
	}
	if err := os.Mkdir(file+".lock", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveClaudeTrust(getenv, "/a", "/a"); err == nil || trusted(t, file, "/a") {
		t.Errorf("held by Claude Code: %v, trusted %v", err, trusted(t, file, "/a"))
	}
	if _, err := os.Stat(file + ".lock"); err != nil {
		t.Errorf("its lock was taken away: %v", err)
	}
}

// Only an adapter that keeps its trust in its settings saves it there, for the
// main checkout of the folder's repository.
func TestSaveTrustGoesByTheMainCheckout(t *testing.T) {
	_, file, getenv := trustHome(t, `{}`)
	roots := func() []string { return []string{"/repo/wt", "/repo"} }
	for _, id := range []string{"claude", "codex", "nobody"} {
		if err := SaveTrust(id, "/repo/wt", getenv, roots); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	if !trusted(t, file, "/repo") || trusted(t, file, "/repo/wt") {
		b, _ := os.ReadFile(file)
		t.Errorf("trusted: %s", strings.TrimSpace(string(b)))
	}
}
