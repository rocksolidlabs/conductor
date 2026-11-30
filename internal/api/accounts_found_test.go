package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/capacity"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/config"
)

// The login folders the catalog's entries set (issue 1212): GET
// /api/accounts lists, under each adapter that moves its login folder, the
// folders its entries' own environments give its ConfigDirEnv, that no
// account holds and that an add would take; the add itself is the add
// route's, unchanged.

// foundOf is the found folders GET /api/accounts gives adapter: each
// folder with its entries' names and how many more, as one line.
func foundOf(t *testing.T, list map[string]any, adapter string) []string {
	t.Helper()
	var out []string
	for _, raw := range list["adapters"].([]any) {
		ad := raw.(map[string]any)
		if ad["adapter"] != adapter {
			continue
		}
		found, has := ad["found"]
		if !has {
			return nil
		}
		for _, f := range found.([]any) {
			row := f.(map[string]any)
			var names []string
			for _, n := range row["entries"].([]any) {
				names = append(names, n.(string))
			}
			line := row["folder"].(string) + " " + strings.Join(names, ", ")
			if more, ok := row["more"]; ok {
				line += fmt.Sprintf(" +%v", more)
			}
			out = append(out, line)
		}
	}
	return out
}

// folders makes n folders of the test's own, each as the system spells it.
func folders(t *testing.T, n int) []string {
	t.Helper()
	base := realRoot(t, t.TempDir())
	var out []string
	for i := range n {
		dir := filepath.Join(base, fmt.Sprintf("login-%02d", i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		out = append(out, dir)
	}
	return out
}

// An entry that sets its adapter's ConfigDirEnv in its own environment is
// found with its name, and two that set one folder are one row with both
// names. Not found: a
// relative value, a folder that is not there, the server's data
// directory (the account folder's check refuses each), a folder an
// account holds, a retired one's too (the add refuses both), the variable
// set only in the server's environment, through a passthrough, or by the
// entry's yolo recipe. Another variable of an entry, a secret-looking
// value planted in it, is in no reply and no log line. The add is the add
// route's: the folder added, the row is gone on the next read.
func TestAccountsFindTheLoginFoldersEntriesSet(t *testing.T) {
	const secret = "sk-planted-secret-7731"
	dirs := folders(t, 7)
	work, codexHome, held, retired, onServer, viaYolo, unset := dirs[0], dirs[1], dirs[2], dirs[3], dirs[4], dirs[5], dirs[6]
	t.Setenv("CLAUDE_CONFIG_DIR", onServer)
	entry := func(id, name, adapter string, env map[string]string) catalog.Agent {
		return catalog.Agent{ID: id, Name: name, Adapter: adapter, Command: []string{"/bin/cat"}, Env: env}
	}
	yolo := entry("claude-yolo", "Claude yolo", "claude", map[string]string{"ANTHROPIC_API_KEY": secret})
	yolo.Yolo = &catalog.Yolo{Env: map[string]string{"CLAUDE_CONFIG_DIR": viaYolo}}
	pass := entry("claude-pass", "Claude pass", "claude", nil)
	pass.EnvPassthrough = []string{"CLAUDE_CONFIG_DIR"}
	extra := []catalog.Agent{
		entry("claude-work", "Claude work", "claude", map[string]string{"CLAUDE_CONFIG_DIR": work, "ANTHROPIC_API_KEY": secret}),
		entry("claude-work-two", "Claude work two", "claude", map[string]string{"CLAUDE_CONFIG_DIR": work}),
		entry("codex-home", "Codex home", "codex", map[string]string{"CODEX_HOME": codexHome, "OPENAI_API_KEY": secret}),
		entry("claude-relative", "Claude relative", "claude", map[string]string{"CLAUDE_CONFIG_DIR": "logins/work"}),
		entry("claude-missing", "Claude missing", "claude", map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(unset, "not-there")}),
		entry("claude-held", "Claude held", "claude", map[string]string{"CLAUDE_CONFIG_DIR": held}),
		entry("claude-retired", "Claude retired", "claude", map[string]string{"CLAUDE_CONFIG_DIR": retired}),
		entry("claude-other-adapter", "Codex on Claude's", "codex", map[string]string{"CLAUDE_CONFIG_DIR": unset}),
		pass, yolo,
	}
	var logged bytes.Buffer
	var logMu sync.Mutex
	log := slog.New(slog.NewTextHandler(lockedWriter{&logged, &logMu}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e := capEnv(t, func(c *config.Config) { c.EnvPassthrough = append(c.EnvPassthrough, "CLAUDE_CONFIG_DIR") }, log, newFakeUsage("claude"), newFakeUsage("codex"), extra)
	data := realRoot(t, e.srv.store.Dir())
	withData := append(e.srv.Catalog().List(), entry("claude-data", "Claude data", "claude", map[string]string{"CLAUDE_CONFIG_DIR": data}))
	cat, err := catalog.Load(catalog.File{DisableDefaults: true, Agents: withData})
	if err != nil {
		t.Fatal(err)
	}
	e.setCatalog(cat)
	e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": "claude", "label": "Held", "folder": held, "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
	out := e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": "claude", "label": "Retired", "folder": retired, "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
	e.expect(t, "POST", "/api/accounts/"+out["account"].(map[string]any)["id"].(string)+"/retire", map[string]any{"expectedRev": accountsRev(t, e)}, http.StatusOK, "")

	status, raw, list := e.callAs(t, adminToken, "GET", "/api/accounts", nil)
	if status != http.StatusOK {
		t.Fatalf("the accounts: %d %s", status, raw)
	}
	if got, want := foundOf(t, list, "claude"), []string{work + " Claude work, Claude work two"}; !slices.Equal(got, want) {
		t.Errorf("Claude Code's found folders: %q, want %q", got, want)
	}
	if got, want := foundOf(t, list, "codex"), []string{codexHome + " Codex home"}; !slices.Equal(got, want) {
		t.Errorf("Codex's found folders: %q, want %q", got, want)
	}
	for _, s := range []string{secret, "logins/work", "not-there", data, onServer, viaYolo, unset} {
		if bytes.Contains(raw, []byte(s)) {
			t.Errorf("the reply carries %q: %s", s, raw)
		}
	}
	// The add through the route the page sends it to: the row is gone, the
	// account stands among the logins.
	e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": "claude", "label": "Claude work", "folder": work, "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
	list = e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, "")
	if got := foundOf(t, list, "claude"); got != nil {
		t.Errorf("Claude Code's found folders after the add: %q", got)
	}
	if !slices.ContainsFunc(list["accounts"].([]any), func(a any) bool { return a.(map[string]any)["folder"] == work }) {
		t.Errorf("the added folder is no account: %v", list["accounts"])
	}
	logMu.Lock()
	defer logMu.Unlock()
	if bytes.Contains(logged.Bytes(), []byte(secret)) {
		t.Errorf("a log line carries the planted value: %s", logged.String())
	}
}

// A server that does not own the accounts, which refuses every add, lists
// no found folder; the one that owns them lists it.
func TestAccountsFoundOnlyWhereTheAccountsAreOwned(t *testing.T) {
	work := folders(t, 1)[0]
	claude, codex := newFakeUsage("claude"), newFakeUsage("codex")
	e := capEnv(t, nil, nil, claude, codex, []catalog.Agent{{ID: "claude-work", Name: "Claude work", Adapter: "claude", Command: []string{"/bin/cat"}, Env: map[string]string{"CLAUDE_CONFIG_DIR": work}}})
	second := serveSecond(t, e, claude, codex)
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); len(got) != 1 {
		t.Fatalf("the owner's found folders: %q", got)
	}
	_, raw, list := second.callAs(t, adminToken, "GET", "/api/accounts", nil)
	if list["owner"] != false || bytes.Contains(raw, []byte(`"found"`)) || bytes.Contains(raw, []byte(work)) {
		t.Fatalf("the second server's accounts: %s", raw)
	}
}

// The bounds: 33 folders, each set by an entry, are 32 rows; a folder set
// by 9 entries names 8 and counts 1 more.
func TestAccountsFoundBounded(t *testing.T) {
	dirs := folders(t, maxFoundFolders+1)
	var extra []catalog.Agent
	for i, d := range dirs {
		extra = append(extra, catalog.Agent{ID: fmt.Sprintf("claude-%02d", i), Name: fmt.Sprintf("Claude %02d", i), Adapter: "claude", Command: []string{"/bin/cat"}, Env: map[string]string{"CLAUDE_CONFIG_DIR": d}})
	}
	for i := range maxFoundNames {
		extra = append(extra, catalog.Agent{ID: fmt.Sprintf("claude-first-%d", i), Name: fmt.Sprintf("First %d", i), Adapter: "claude", Command: []string{"/bin/cat"}, Env: map[string]string{"CLAUDE_CONFIG_DIR": dirs[0]}})
	}
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), extra)
	got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude")
	if len(got) != maxFoundFolders {
		t.Fatalf("%d found folders, want %d: %q", len(got), maxFoundFolders, got)
	}
	want := dirs[0] + " Claude 00, First 0, First 1, First 2, First 3, First 4, First 5, First 6 +1"
	if got[0] != want || slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, dirs[maxFoundFolders]+" ") }) {
		t.Fatalf("the found folders: %q, want first %q and no %s", got, want, dirs[maxFoundFolders])
	}
}

// The found folders never take the reply past its bound, and stop only
// where the next would pass it: for every bound from the reply without
// them to past the reply with all of them, byte by byte, what fitFound
// gives encodes within the bound, is the first folders in order (Claude
// Code's, then Codex's), and the next one would pass it. The folders and
// names hold '<' and '"', which the reply's encoding keeps as one byte and
// two, as writeCapacityJSON writes them.
func TestAccountsFoundFitTheReplysBound(t *testing.T) {
	var rows []foundLogin
	for i := range 6 {
		rows = append(rows, foundLogin{Folder: fmt.Sprintf("/home/ada/logins/%d/%s", i, strings.Repeat("<", i*7)), Entries: []string{"Claude \"" + strings.Repeat("w", i) + "\""}, More: i % 2})
	}
	found := map[string][]foundLogin{"claude": rows[:3], "codex": rows[3:]}
	base := func() accountsReply {
		return accountsReply{Owner: true, Rev: 3, Accounts: []listedAccount{{Account: capacity.Account{ID: "a-aaaaaaaaaaaa", Adapter: "claude", Label: "Work", Folder: "/home/ada/logins/work"}}},
			Adapters: []accountsAdapter{{Adapter: "claude", Name: "Claude Code", Default: "default"}, {Adapter: "codex", Name: "Codex", Default: "default"}}}
	}
	encoded := func(v accountsReply) int {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		return buf.Len()
	}
	with := func(n int) accountsReply {
		v := base()
		for i := range n {
			if i < 3 {
				v.Adapters[0].Found = append(v.Adapters[0].Found, rows[i])
			} else {
				v.Adapters[1].Found = append(v.Adapters[1].Found, rows[i])
			}
		}
		return v
	}
	from, to := encoded(base()), encoded(with(len(rows)))
	for bound := from; bound <= to+5; bound++ {
		out := base()
		fitFound(&out, found, bound)
		given := len(out.Adapters[0].Found) + len(out.Adapters[1].Found)
		if got := encoded(out); got > bound {
			t.Fatalf("bound %d: %d folders given, %d bytes", bound, given, got)
		}
		if encoded(with(given)) != encoded(out) {
			t.Fatalf("bound %d: the %d folders given are not the first in order", bound, given)
		}
		if given < len(rows) && encoded(with(given+1)) <= bound {
			t.Fatalf("bound %d: %d folders given, and %d fit (%d bytes)", bound, given, given+1, encoded(with(given+1)))
		}
	}
}

// withFoundCheck has the server tell f each found login folder as its
// check starts, on the check's goroutine.
func withFoundCheck(f func(dir string)) Option {
	return func(o *options) { o.foundCheck = f }
}

// A folder whose check does not answer (a mount that does not) holds no
// read of the accounts past the listing's one bound: its check held at
// the seam, the reply goes out with the other folders and without it; a
// second read while it is still held does not check it again, and does
// not wait for it; once it answers, it is listed. The held check is let
// go before the server's end, which waits for it.
func TestAccountsFoundChecksAreBounded(t *testing.T) {
	dirs := folders(t, 3)
	held := dirs[1]
	reached, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	checks := map[string]int{}
	seam := func(dir string) {
		mu.Lock()
		checks[dir]++
		first := dir == held && checks[dir] == 1
		mu.Unlock()
		if first {
			close(reached)
			<-release
		}
	}
	var extra []catalog.Agent
	for i, d := range dirs {
		extra = append(extra, catalog.Agent{ID: fmt.Sprintf("claude-%d", i), Name: fmt.Sprintf("Claude %d", i), Adapter: "claude", Command: []string{"/bin/cat"}, Env: map[string]string{"CLAUDE_CONFIG_DIR": d}})
	}
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), extra, withFoundCheck(seam))
	// Registered after the server, so run before its end: the held check
	// answers, and the end's wait for it is short.
	released := sync.OnceFunc(func() { close(release) })
	t.Cleanup(released)
	without := []string{dirs[0] + " Claude 0", dirs[2] + " Claude 2"}
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, without) {
		t.Fatalf("with %s's check held: %q, want %q", held, got, without)
	}
	<-reached
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, without) {
		t.Fatalf("a second read with the check still held: %q, want %q", got, without)
	}
	mu.Lock()
	if checks[held] != 1 {
		t.Errorf("%s was checked %d times while its first check was held", held, checks[held])
	}
	mu.Unlock()
	released()
	with := []string{dirs[0] + " Claude 0", dirs[1] + " Claude 1", dirs[2] + " Claude 2"}
	// Read until the let-go check has answered (its folder is no longer
	// under way), bounded only against a hang.
	for end := time.Now().Add(30 * time.Second); ; {
		got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude")
		if slices.Equal(got, with) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("once its check answered: %q, want %q", got, with)
		}
	}
}

// claudeEntries are entries of Claude Code named Claude <i>, each setting
// its login folder to dirs[i].
func claudeEntries(dirs ...string) []catalog.Agent {
	var out []catalog.Agent
	for i, d := range dirs {
		out = append(out, catalog.Agent{ID: fmt.Sprintf("claude-%d", i), Name: fmt.Sprintf("Claude %d", i), Adapter: "claude", Command: []string{"/bin/cat"}, Env: map[string]string{"CLAUDE_CONFIG_DIR": d}})
	}
	return out
}

// Only a plain absolute path is offered, and as the entry spells it: a
// link with a .. after it names one directory to the system and another
// once cleaned, both there, and is not offered, nor is a folder spelt
// with a . segment, a doubled or a trailing separator; the plain spelling
// of the directory the link reaches, in another entry, is offered. Nothing
// of a value not offered is in the reply.
func TestAccountsFoundOffersOnlyAPlainPath(t *testing.T) {
	root := realRoot(t, t.TempDir())
	inner, reached, cleaned := filepath.Join(root, "x", "inner"), filepath.Join(root, "x", "login"), filepath.Join(root, "login")
	for _, d := range []string{inner, reached, cleaned} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(inner, link); err != nil {
		t.Fatal(err)
	}
	notPlain := []string{link + "/../login", root + "/./login", root + "//login", cleaned + "/"}
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(append(slices.Clone(notPlain), reached)...))
	_, raw, list := e.callAs(t, adminToken, "GET", "/api/accounts", nil)
	if got, want := foundOf(t, list, "claude"), []string{fmt.Sprintf("%s Claude %d", reached, len(notPlain))}; !slices.Equal(got, want) {
		t.Fatalf("the found folders: %q, want %q", got, want)
	}
	for _, v := range append(notPlain, cleaned) {
		if bytes.Contains(raw, []byte(`"`+v+`"`)) {
			t.Errorf("the reply carries %q: %s", v, raw)
		}
	}
}
