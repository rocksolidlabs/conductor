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

// withFoundCheck has the server tell f each folder a listing looks at as
// its look starts, on the look's goroutine.
func withFoundCheck(f func(dir string)) Option {
	return func(o *options) { o.foundCheck = f }
}

// withFoundJoin has the server tell f each folder a listing finds a look
// of under way and waits for.
func withFoundJoin(f func(dir string)) Option {
	return func(o *options) { o.foundJoin = f }
}

// withFoundWait sets the listing's bound on its looks.
func withFoundWait(d time.Duration) Option {
	return func(o *options) { o.foundWait = d }
}

// lookSeam holds the first look at held at the seam until release, and
// counts every look started and every join, by folder.
type lookSeam struct {
	held             string
	reached, release chan struct{}
	joined           chan string
	mu               sync.Mutex
	starts, joins    map[string]int
}

func newLookSeam(held string) *lookSeam {
	return &lookSeam{held: held, reached: make(chan struct{}), release: make(chan struct{}), joined: make(chan string, 64), starts: map[string]int{}, joins: map[string]int{}}
}

func (l *lookSeam) start(dir string) {
	l.mu.Lock()
	l.starts[dir]++
	first := dir == l.held && l.starts[dir] == 1
	l.mu.Unlock()
	if first {
		close(l.reached)
		<-l.release
	}
}

func (l *lookSeam) join(dir string) {
	l.mu.Lock()
	l.joins[dir]++
	l.mu.Unlock()
	l.joined <- dir
}

func (l *lookSeam) count(dir string) (starts, joins int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.starts[dir], l.joins[dir]
}

// awaitJoin waits for a listing to join the look at dir.
func (l *lookSeam) awaitJoin(t *testing.T, dir string) {
	t.Helper()
	for got := range l.joined {
		if got == dir {
			return
		}
	}
}

// accountsAsync reads GET /api/accounts on a goroutine of its own: the
// reply's found folders of Claude Code and Codex, or the failure.
func accountsAsync(e *testEnv) <-chan [2][]string {
	out := make(chan [2][]string, 1)
	go func() {
		var r [2][]string
		req, _ := http.NewRequest("GET", e.http.URL+"/api/accounts", nil)
		req.Header.Set("Authorization", "Bearer "+adminToken)
		resp, err := e.client.Do(req)
		if err == nil {
			var list map[string]any
			if json.NewDecoder(resp.Body).Decode(&list) == nil {
				r[0], r[1] = foundRows(list, "claude"), foundRows(list, "codex")
			}
			resp.Body.Close()
		}
		out <- r
	}()
	return out
}

// foundRows is foundOf without a test: the rows as lines.
func foundRows(list map[string]any, adapter string) []string {
	var out []string
	ads, _ := list["adapters"].([]any)
	for _, raw := range ads {
		ad, _ := raw.(map[string]any)
		if ad["adapter"] != adapter {
			continue
		}
		found, _ := ad["found"].([]any)
		for _, f := range found {
			row, _ := f.(map[string]any)
			var names []string
			es, _ := row["entries"].([]any)
			for _, n := range es {
				s, _ := n.(string)
				names = append(names, s)
			}
			folder, _ := row["folder"].(string)
			out = append(out, folder+" "+strings.Join(names, ", "))
		}
	}
	return out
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

// A look that does not answer (a mount that does not) holds no read of
// the accounts past the listing's one bound: the look held at the seam,
// the reply goes out with the other folders and without it; a second read
// while it is still held joins that same look, starts none, and answers
// without it at its own bound; once it answers, it is listed. The held
// look is let go before the server's end, which waits for it.
func TestAccountsFoundChecksAreBounded(t *testing.T) {
	dirs := folders(t, 3)
	held := dirs[1]
	seam := newLookSeam(held)
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(dirs...), withFoundCheck(seam.start), withFoundJoin(seam.join))
	// Registered after the server, so run before its end: the held look
	// answers, and the end's wait for it is short.
	released := sync.OnceFunc(func() { close(seam.release) })
	t.Cleanup(released)
	without := []string{dirs[0] + " Claude 0", dirs[2] + " Claude 2"}
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, without) {
		t.Fatalf("with %s's look held: %q, want %q", held, got, without)
	}
	<-seam.reached
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, without) {
		t.Fatalf("a second read with the look still held: %q, want %q", got, without)
	}
	if starts, joins := seam.count(held); starts != 1 || joins != 1 {
		t.Errorf("%s: %d looks started and %d joined while its first was held, want 1 and 1", held, starts, joins)
	}
	released()
	with := []string{dirs[0] + " Claude 0", dirs[1] + " Claude 1", dirs[2] + " Claude 2"}
	// Read until the let-go look has answered (its folder is no longer
	// under way), bounded only against a hang.
	for end := time.Now().Add(30 * time.Second); ; {
		got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude")
		if slices.Equal(got, with) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("once its look answered: %q, want %q", got, with)
		}
	}
}

// A look under way is one answer for every listing that needs it: A's
// listing holds the look at the seam, B's joins it, the look is let go
// inside both bounds, and both list the folder from that one look, no
// second started. The bound is long here: it only bounds a hang.
func TestAccountsFoundListingsShareALook(t *testing.T) {
	dirs := folders(t, 2)
	held := dirs[0]
	seam := newLookSeam(held)
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(dirs...), withFoundCheck(seam.start), withFoundJoin(seam.join), withFoundWait(time.Minute))
	released := sync.OnceFunc(func() { close(seam.release) })
	t.Cleanup(released)
	a := accountsAsync(e)
	<-seam.reached
	b := accountsAsync(e)
	seam.awaitJoin(t, held)
	released()
	want := []string{dirs[0] + " Claude 0", dirs[1] + " Claude 1"}
	for name, ch := range map[string]<-chan [2][]string{"A": a, "B": b} {
		if got := (<-ch)[0]; !slices.Equal(got, want) {
			t.Errorf("%s's listing: %q, want %q", name, got, want)
		}
	}
	if starts, _ := seam.count(held); starts != 1 {
		t.Errorf("%s was looked at %d times, want once", held, starts)
	}
}

// Two adapters whose entries set one folder: one look, and each adapter
// has its row.
func TestAccountsFoundOneLookServesTwoAdapters(t *testing.T) {
	dir := folders(t, 1)[0]
	seam := newLookSeam("")
	extra := []catalog.Agent{
		{ID: "claude-one", Name: "Claude one", Adapter: "claude", Command: []string{"/bin/cat"}, Env: map[string]string{"CLAUDE_CONFIG_DIR": dir}},
		{ID: "codex-one", Name: "Codex one", Adapter: "codex", Command: []string{"/bin/cat"}, Env: map[string]string{"CODEX_HOME": dir}},
	}
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), extra, withFoundCheck(seam.start), withFoundJoin(seam.join))
	list := e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, "")
	if got := foundOf(t, list, "claude"); !slices.Equal(got, []string{dir + " Claude one"}) {
		t.Errorf("Claude Code's: %q", got)
	}
	if got := foundOf(t, list, "codex"); !slices.Equal(got, []string{dir + " Codex one"}) {
		t.Errorf("Codex's: %q", got)
	}
	if starts, _ := seam.count(dir); starts != 1 {
		t.Errorf("%s was looked at %d times, want once", dir, starts)
	}
}

// A directory that is already a login is not offered under another name:
// a link to an active account's folder and one to a retired account's
// are not offered; two entries naming one directory by two spellings (the
// folder and a link to it) are one row, the first spelling by the
// entries' order, with both names.
func TestAccountsFoundKnowsADirectoryByItsIdentity(t *testing.T) {
	dirs := folders(t, 3)
	active, retired, shared := dirs[0], dirs[1], dirs[2]
	base := realRoot(t, t.TempDir())
	link := func(name, to string) string {
		l := filepath.Join(base, name)
		if err := os.Symlink(to, l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	toActive, toRetired, toShared := link("to-active", active), link("to-retired", retired), link("to-shared", shared)
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(toActive, toRetired, shared, toShared))
	e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": "claude", "label": "Active", "folder": active, "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
	out := e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": "claude", "label": "Retired", "folder": retired, "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
	e.expect(t, "POST", "/api/accounts/"+out["account"].(map[string]any)["id"].(string)+"/retire", map[string]any{"expectedRev": accountsRev(t, e)}, http.StatusOK, "")
	want := []string{shared + " Claude 2, Claude 3"}
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, want) {
		t.Fatalf("the found folders: %q, want %q", got, want)
	}
}

// The folder listed is the folder added, byte for byte: of two folders
// that differ only by a trailing space, each set by an entry, each is its
// own row, and the add of the one with the space, sent as listed, stores
// it as listed; the other stays offered.
func TestAccountsFoundSendsTheFolderAsListed(t *testing.T) {
	base := realRoot(t, t.TempDir())
	plain, spaced := filepath.Join(base, "login"), filepath.Join(base, "login ")
	for _, d := range []string{plain, spaced} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(spaced, plain))
	want := []string{spaced + " Claude 0", plain + " Claude 1"}
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, want) {
		t.Fatalf("the found folders: %q, want %q", got, want)
	}
	out := e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": "claude", "label": "Claude 0", "folder": spaced, "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
	if got := out["account"].(map[string]any)["folder"]; got != spaced {
		t.Fatalf("the account's folder is %q, want %q", got, spaced)
	}
	doc, err := e.srv.capacity.st.Accounts()
	if err != nil || len(doc.Accounts) != 1 || doc.Accounts[0].Folder != spaced {
		t.Fatalf("the stored accounts: %+v %v", doc.Accounts, err)
	}
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, []string{plain + " Claude 1"}) {
		t.Fatalf("after the add: %q", got)
	}
}

// accountOn adds an account of adapter on folder through the route: its id.
func accountOn(t *testing.T, e *testEnv, adapter, label, folder string) string {
	t.Helper()
	out := e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": adapter, "label": label, "folder": folder, "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
	return out["account"].(map[string]any)["id"].(string)
}

// unreadable takes every permission from dir until the test's end, and
// skips the test when the user it runs as is not bound by them (root).
func unreadable(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the test runs as root, whom a folder's permissions do not bind: an unreadable folder cannot be made")
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// What cannot be told is not offered: an account's folder is a link whose
// parent is then made unreadable, so its identity cannot be had; the
// directory it leads to, set plainly by an entry, is not offered, nor is
// any other found folder of that adapter; another adapter's are.
func TestAccountsFoundOffersNothingOfAnAdapterAnAccountOfWhichCannotBeTold(t *testing.T) {
	base := realRoot(t, t.TempDir())
	login, pointers, other := filepath.Join(base, "logins", "work"), filepath.Join(base, "pointers"), filepath.Join(base, "other")
	for _, d := range []string{login, pointers, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(pointers, "work")
	if err := os.Symlink(login, link); err != nil {
		t.Fatal(err)
	}
	extra := append(claudeEntries(login, other), catalog.Agent{ID: "codex-other", Name: "Codex other", Adapter: "codex", Command: []string{"/bin/cat"}, Env: map[string]string{"CODEX_HOME": other}})
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), extra)
	accountOn(t, e, "claude", "Work", link)
	unreadable(t, pointers)
	list := e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, "")
	if got := foundOf(t, list, "claude"); got != nil {
		t.Errorf("Claude Code's found folders with an account's folder that cannot be told: %q, want none", got)
	}
	if got := foundOf(t, list, "codex"); !slices.Equal(got, []string{other + " Codex other"}) {
		t.Errorf("Codex's found folders: %q", got)
	}
}

// An account's folder whose look does not answer within the bound (held
// at the seam): no found folder of that adapter is offered; let go, they
// are. The held look is let go before the server's end.
func TestAccountsFoundOffersNothingOfAnAdapterAnAccountOfWhichDoesNotAnswer(t *testing.T) {
	dirs := folders(t, 2)
	account, found := dirs[0], dirs[1]
	seam := newLookSeam(account)
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(found), withFoundCheck(seam.start), withFoundJoin(seam.join))
	released := sync.OnceFunc(func() { close(seam.release) })
	t.Cleanup(released)
	accountOn(t, e, "claude", "Work", account)
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); got != nil {
		t.Errorf("with the account's folder's look held: %q, want none", got)
	}
	<-seam.reached
	released()
	want := []string{found + " Claude 0"}
	for end := time.Now().Add(30 * time.Second); ; {
		got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude")
		if slices.Equal(got, want) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("once the look answered: %q, want %q", got, want)
		}
	}
}

// A folder that is plainly not there has no identity and excludes
// nothing: an account whose folder was removed leaves the found folders
// offered.
func TestAccountsFoundAnAccountsFolderNotThereExcludesNothing(t *testing.T) {
	dirs := folders(t, 2)
	gone, found := dirs[0], dirs[1]
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(found))
	accountOn(t, e, "claude", "Gone", gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, []string{found + " Claude 0"}) {
		t.Errorf("with an account's folder gone: %q", got)
	}
}

// symlink makes a link at path to target.
func symlink(t *testing.T, target, path string) string {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// addRefused sends an add of folder and answers the refusal's words, or
// fails when it is not refused invalid_account on the folder.
func addRefused(t *testing.T, e *testEnv, adapter, folder string) string {
	t.Helper()
	status, data, out := e.callAs(t, adminToken, "POST", "/api/accounts", map[string]any{"adapter": adapter, "label": "Again", "folder": folder, "expectedRev": accountsRev(t, e)})
	er, _ := out["error"].(map[string]any)
	if status != http.StatusBadRequest || er["code"] != capacity.CodeInvalidAccount || er["field"] != "folder" {
		t.Fatalf("the add of %s: %d %s, want 400 invalid_account on the folder", folder, status, data)
	}
	return er["message"].(string)
}

// The add knows a directory by its identity, whoever sends it (the found
// row, the form, the command line: one route): a link to an active
// account's folder and one to a retired account's are refused in the
// words of a folder held; a candidate link the listing offered, pointed at
// an account's directory after the listing and before the add, is
// refused; another adapter's account on the same directory refuses
// nothing (the accounts are per adapter).
func TestAccountsAddKnowsADirectoryByItsIdentity(t *testing.T) {
	dirs := folders(t, 3)
	active, retired, elsewhere := dirs[0], dirs[1], dirs[2]
	base := realRoot(t, t.TempDir())
	moving := filepath.Join(base, "moving")
	symlink(t, elsewhere, moving)
	e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), claudeEntries(moving))
	accountOn(t, e, "claude", "Active", active)
	id := accountOn(t, e, "claude", "Retired", retired)
	e.expect(t, "POST", "/api/accounts/"+id+"/retire", map[string]any{"expectedRev": accountsRev(t, e)}, http.StatusOK, "")
	for label, dir := range map[string]string{"Active": active, "Retired": retired} {
		link := symlink(t, dir, filepath.Join(base, "to-"+label))
		if got, want := addRefused(t, e, "claude", link), fmt.Sprintf("the account %q of claude has this folder already", label); got != want {
			t.Errorf("the add of a link to %s's folder: %q, want %q", label, got, want)
		}
	}
	// Offered while it leads elsewhere; pointed at the active account's
	// directory before the add, refused.
	if got := foundOf(t, e.expect(t, "GET", "/api/accounts", nil, http.StatusOK, ""), "claude"); !slices.Equal(got, []string{moving + " Claude 0"}) {
		t.Fatalf("the found folders: %q", got)
	}
	if err := os.Remove(moving); err != nil {
		t.Fatal(err)
	}
	symlink(t, active, moving)
	if got := addRefused(t, e, "claude", moving); got != `the account "Active" of claude has this folder already` {
		t.Errorf("the add of the re-pointed link: %q", got)
	}
	// Codex's account on Claude Code's account's directory: its own.
	e.expect(t, "POST", "/api/accounts", map[string]any{"adapter": "codex", "label": "Codex", "folder": symlink(t, active, filepath.Join(base, "codex")), "expectedRev": accountsRev(t, e)}, http.StatusCreated, "")
}

// What cannot be told is refused: an account's folder is a link whose
// parent is made unreadable, and the add of the directory it leads to,
// sent by hand, is refused in UntoldWords; an account's folder whose look
// does not answer within the bound (held at the seam) refuses an add of
// another directory the same way.
func TestAccountsAddRefusesWhatItCannotTell(t *testing.T) {
	untold := fmt.Sprintf(capacity.UntoldWords, "claude")
	t.Run("an unreadable parent", func(t *testing.T) {
		base := realRoot(t, t.TempDir())
		login, pointers := filepath.Join(base, "logins", "work"), filepath.Join(base, "pointers")
		for _, d := range []string{login, pointers} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), nil)
		accountOn(t, e, "claude", "Work", symlink(t, login, filepath.Join(pointers, "work")))
		unreadable(t, pointers)
		if got := addRefused(t, e, "claude", login); got != untold {
			t.Errorf("the add of the directory the unreadable account's folder leads to: %q, want %q", got, untold)
		}
	})
	t.Run("a look that does not answer", func(t *testing.T) {
		dirs := folders(t, 2)
		account, other := dirs[0], dirs[1]
		seam := newLookSeam(account)
		e := capEnv(t, nil, nil, newFakeUsage("claude"), newFakeUsage("codex"), nil, withFoundCheck(seam.start), withFoundJoin(seam.join))
		released := sync.OnceFunc(func() { close(seam.release) })
		t.Cleanup(released)
		accountOn(t, e, "claude", "Work", account)
		if got := addRefused(t, e, "claude", other); got != untold {
			t.Errorf("the add with the account's folder's look held: %q, want %q", got, untold)
		}
		<-seam.reached
		released()
	})
}
