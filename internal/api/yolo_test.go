package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rocksolidlabs/conductor/ext/local"
	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// yoloScript prints the arguments it was given and two variables, then waits.
var yoloScript = []string{"/bin/sh", "-c", `printf 'ARGS[%s] MODE[%s] AGENT[%s]\n' "$*" "$YOLO_MODE" "$AGENT_VAR"; exec /bin/cat`, "sh"}

// saveYoloAgent saves an agent running yoloScript with the given yolo recipe
// (none when nil) and adapter.
func (e *testEnv) saveYoloAgent(id, adapter string, yolo map[string]any) {
	e.t.Helper()
	body := agentBody(id)
	body["command"] = yoloScript
	body["allowArgs"] = true
	body["env"] = map[string]string{"AGENT_VAR": "mine", "YOLO_MODE": "careful"}
	if adapter != "" {
		body["adapter"] = adapter
		body["signal"] = map[string]any{"kind": "bell"}
	}
	if yolo != nil {
		body["yolo"] = yolo
	}
	e.save(body)
}

func commandOf(info map[string]any) []string {
	var out []string
	for _, a := range info["command"].([]any) {
		out = append(out, a.(string))
	}
	return out
}

// A launch with yolo on applies the agent's recipe: its arguments after the
// command and the user's, its environment over the agent's own, and the
// session says so; yolo false, or the server's default when the launch says
// nothing, leaves it out.
func TestCreateSessionAppliesTheYoloRecipe(t *testing.T) {
	for _, def := range []bool{false, true} {
		e := newTestEnv(t, func(c *config.Config) { c.Yolo = def })
		e.saveYoloAgent("bold", "", map[string]any{"args": []string{"--yes", "--all"}, "env": map[string]string{"YOLO_MODE": "auto"}})
		for _, tc := range []struct {
			yolo   any
			on     bool
			output string
		}{
			{nil, def, ""},
			{true, true, ""},
			{false, false, ""},
		} {
			req := map[string]any{"agentId": "bold", "args": []string{"--resume"}}
			if tc.yolo != nil {
				req["yolo"] = tc.yolo
			}
			resp, info := e.do("POST", "/api/sessions", adminToken, req)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("launch: %d %v", resp.StatusCode, info)
			}
			id := info["id"].(string)
			t.Cleanup(func() { _ = e.local(id).Stop(t.Context()) })
			want := append(slices.Clone(yoloScript), "--resume")
			out := "ARGS[--resume] MODE[careful] AGENT[mine]"
			if tc.on {
				want = append(want, "--yes", "--all")
				out = "ARGS[--resume --yes --all] MODE[auto] AGENT[mine]"
			}
			if got := commandOf(info); !slices.Equal(got, want) || (info["yolo"] == true) != tc.on {
				t.Fatalf("default %v, yolo %v: command %q, yolo %v", def, tc.yolo, got, info["yolo"])
			}
			c := dialViewer(t, e, id, adminToken)
			c.hello(80, 24)
			c.expectOutput(out)
		}
	}
}

// Yolo on for an agent with no recipe, or with an empty one, launches it as
// it would be without, with no badge and a notice in its activity.
func TestYoloWithoutARecipeLaunchesPlainlyWithANotice(t *testing.T) {
	e := newTestEnv(t, func(c *config.Config) { c.Yolo = true })
	e.saveYoloAgent("plain", "", nil)
	e.saveYoloAgent("emptied", "", map[string]any{})
	for _, id := range []string{"plain", "emptied"} {
		info := e.launch(id, nil)
		if info["yolo"] == true || len(commandOf(info)) != len(yoloScript) {
			t.Fatalf("%s: %v", id, info)
		}
		found := false
		for _, entry := range e.local(info["id"].(string)).Activity() {
			found = found || strings.Contains(entry.Message, "has no yolo recipe")
		}
		if !found {
			t.Fatalf("%s: no notice", id)
		}
	}
}

// A recipe cannot set Conductor's own variables, and is bounded.
func TestYoloRecipeIsValidated(t *testing.T) {
	e := newTestEnv(t, nil)
	for _, yolo := range []map[string]any{
		{"env": map[string]string{"CONDUCTOR_NOTIFY_TOKEN": "x"}},
		{"env": map[string]string{"BAD NAME": "x"}},
		{"args": []string{""}},
		{"args": slices.Repeat([]string{"-y"}, 17)},
	} {
		body := agentBody("bad")
		body["yolo"] = yolo
		resp, out := e.do("POST", "/api/catalog", adminToken, body)
		if resp.StatusCode != http.StatusBadRequest || errorCode(out) != "invalid_agent" {
			t.Fatalf("%v: %d %v", yolo, resp.StatusCode, out)
		}
	}
}

// Codex's trust override goes with its yolo recipe, naming the launch's
// directory, and never without it.
func TestCodexTrustGoesWithYolo(t *testing.T) {
	e := newTestEnv(t, nil)
	e.saveYoloAgent("cx", "codex", map[string]any{"args": []string{"--bypass"}})
	on := e.do2(map[string]any{"agentId": "cx", "yolo": true})
	// Codex's launches also register Conductor's MCP server, last.
	mcp := agents.MCPFor("codex", filepath.Join(e.srv.cfg.DataDir, "hooks"), true)
	want := append(append(slices.Clone(yoloScript), "--bypass", "-c", `projects={"`+realRoot(t, e.root)+`"={trust_level="trusted"}}`), mcp...)
	if got := commandOf(on); !slices.Equal(got, want) {
		t.Fatalf("command %q, want %q", got, want)
	}
	off := e.do2(map[string]any{"agentId": "cx"})
	if got := commandOf(off); !slices.Equal(got, append(slices.Clone(yoloScript), mcp...)) {
		t.Fatalf("without yolo: %q", got)
	}
}

// A Codex that Conductor starts for a crew asks nobody whether to update
// itself: nobody sits at its terminal, and it would do nothing until somebody
// answered. One a person starts asks as ever.
func TestACrewsCodexDoesNotAskToUpdate(t *testing.T) {
	e := newTestEnv(t, nil)
	body := agentBody("cx")
	body["command"], body["adapter"] = []string{"/bin/sh", "-c", `[ "$1" = --version ] && echo codex-cli 0.179.0 || exec cat`, "sh"}, "codex"
	e.save(body)
	const asksNot = "check_for_update_on_startup=false"
	member := e.local(e.waitRunning(t, e.launchCrew(t, "Codex", map[string]any{"name": "a", "agentId": "cx", "prompt": "", "start": map[string]any{"when": "immediately"}}), "a"))
	t.Cleanup(func() { _ = member.Stop(t.Context()) })
	if got := member.Info().Command; !slices.Contains(got, asksNot) {
		t.Errorf("a crew's asks: %q", got)
	}
	if got := commandOf(e.do2(map[string]any{"agentId": "cx"})); slices.Contains(got, asksNot) {
		t.Errorf("a person's does not ask: %q", got)
	}
}

// Antigravity's trust goes with its yolo recipe, naming the very folder the
// launch starts in, a folder in a repository too, and never without it. A
// --settings of the person's own is left as it is, alone: agy reads the last.
func TestAntigravityTrustGoesWithYolo(t *testing.T) {
	e := newTestEnv(t, nil)
	e.saveYoloAgent("ag", "agy", map[string]any{"args": []string{"--bypass"}})
	sub := filepath.Join(realRoot(t, e.root), "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.root, "init", "-q")
	for _, tc := range []struct {
		yolo       bool
		args, want []string
	}{
		{true, nil, []string{"--bypass", "--settings", `{"trustedWorkspaces":["` + sub + `"]}`}},
		{false, nil, nil},
		{true, []string{"--settings", "own.json"}, []string{"--settings", "own.json", "--bypass"}},
	} {
		info := e.do2(map[string]any{"agentId": "ag", "cwd": sub, "yolo": tc.yolo, "args": tc.args})
		if got := commandOf(info); !slices.Equal(got, append(slices.Clone(yoloScript), tc.want...)) {
			t.Errorf("yolo %v, its own %q: command %q", tc.yolo, tc.args, got)
		}
	}
}

// claudeHome makes the home of this test's agents one in which Claude Code ran
// before, and answers whether its settings there trust a folder.
func claudeHome(t *testing.T) (trusts func(dir string) bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	claudeSettings(t, home)
	return func(dir string) bool { return claudeTrusts(t, home, dir) }
}

func claudeSettings(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"numStartups":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func claudeTrusts(t *testing.T, at, dir string) bool {
	t.Helper()
	var conf struct {
		Projects map[string]map[string]any `json:"projects"`
	}
	b, err := os.ReadFile(filepath.Join(at, ".claude.json"))
	if err == nil {
		err = json.Unmarshal(b, &conf)
	}
	if err != nil {
		t.Fatal(err)
	}
	return conf.Projects[dir]["hasTrustDialogAccepted"] == true
}

// Claude Code takes no trust for one launch alone. With yolo on, the main
// checkout of the folder's repository is marked trusted in the settings of the
// login the launch starts with, which covers its worktrees; a folder of no
// repository is so itself. Without yolo nothing is, and the agent asks.
func TestClaudeCodesTrustGoesWithYolo(t *testing.T) {
	trusts := claudeHome(t)
	e := newTestEnv(t, nil)
	e.saveYoloAgent("cl", "claude", map[string]any{"args": []string{"--bypass"}})
	root := realRoot(t, e.root)
	main, wt, plain := filepath.Join(root, "main"), filepath.Join(root, "wt"), filepath.Join(root, "plain")
	mkdirs(t, root, "main", "plain", "work")
	gitIn(t, main, "init", "-q")
	commitFile(t, main, "README", "hello\n")
	gitIn(t, main, "worktree", "add", "-q", wt)
	e.do2(map[string]any{"agentId": "cl", "cwd": wt})
	if trusts(main) || trusts(wt) {
		t.Error("trusted without yolo")
	}
	e.do2(map[string]any{"agentId": "cl", "cwd": wt, "yolo": true})
	e.do2(map[string]any{"agentId": "cl", "cwd": plain, "yolo": true})
	if !trusts(main) || trusts(wt) || !trusts(plain) {
		t.Errorf("with yolo the main checkout %v, the worktree %v, a plain folder %v", trusts(main), trusts(wt), trusts(plain))
	}
	// A login in a folder of its own has its settings there.
	work := filepath.Join(root, "work")
	claudeSettings(t, work)
	e.save(map[string]any{"id": "cl2", "name": "cl2", "command": yoloScript, "adapter": "claude", "env": map[string]string{"CLAUDE_CONFIG_DIR": work}, "yolo": map[string]any{"args": []string{"--bypass"}}})
	e.do2(map[string]any{"agentId": "cl2", "cwd": work, "yolo": true})
	if !claudeTrusts(t, work, work) || trusts(work) {
		t.Errorf("the login's own settings %v, the home's %v", claudeTrusts(t, work, work), trusts(work))
	}
}

// The folder trusted is the one the launch opened, where its agent starts, by the
// name it has by then, and never what its path leads to since.
func TestTheFolderOpenedIsTheOneTrusted(t *testing.T) {
	trusts := claudeHome(t)
	e := newTestEnv(t, nil)
	e.saveYoloAgent("cl", "claude", map[string]any{"args": []string{"--bypass"}})
	proj, outside, _ := launchTree(t, e)
	gitIn(t, proj, "init", "-q")
	gitIn(t, outside, "init", "-q")
	onLaunch(t, "checked", func() {
		os.Rename(proj, proj+".was")
		os.Symlink(outside, proj)
	})
	resp, info := e.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "cl", "cwd": proj, "yolo": true})
	if id, _ := info["id"].(string); id != "" {
		t.Cleanup(func() { _ = e.local(id).Stop(t.Context()) })
	}
	if trusts(outside) || trusts(proj) {
		t.Error("what its path leads to since is trusted")
	}
	// Elsewhere a process cannot start in an open folder: the launch is refused.
	if runtime.GOOS == "linux" && (resp.StatusCode != http.StatusCreated || !trusts(proj+".was")) {
		t.Errorf("the folder opened: %d, trusted %v", resp.StatusCode, trusts(proj+".was"))
	}
}

// A folder moved while the launch waits for the settings' lock is not trusted, and
// neither is another that is at its path by then.
func TestAFolderMovedWhileItsTrustWaits(t *testing.T) {
	trusts := claudeHome(t)
	shared, login := filepath.Join(os.Getenv("HOME"), ".claude.json"), t.TempDir()
	if err := errors.Join(os.Symlink(shared, filepath.Join(login, ".claude.json")), os.Mkdir(shared+".lock", 0o755)); err != nil {
		t.Fatal(err)
	}
	e := newTestEnv(t, nil)
	e.saveYoloAgent("cl", "claude", map[string]any{"args": []string{"--bypass"}, "env": map[string]string{"CLAUDE_CONFIG_DIR": login}})
	proj, _, _ := launchTree(t, e)
	gitIn(t, proj, "init", "-q")
	launched := make(chan map[string]any, 1)
	go func() {
		_, info := e.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "cl", "cwd": proj, "yolo": true})
		launched <- info
	}()
	waitUntil(t, "the launch has its login's lock and waits for the file's", func() bool {
		_, err := os.Stat(filepath.Join(login, ".claude.json.lock"))
		return err == nil
	})
	if err := errors.Join(os.Rename(proj, proj+".was"), os.Mkdir(proj, 0o755)); err != nil {
		t.Fatal(err)
	}
	gitIn(t, proj, "init", "-q")
	if err := os.Remove(shared + ".lock"); err != nil {
		t.Fatal(err)
	}
	if id, _ := (<-launched)["id"].(string); id != "" {
		t.Cleanup(func() { _ = e.local(id).Stop(t.Context()) })
	}
	if trusts(proj) || trusts(proj+".was") {
		t.Errorf("trusted: what is at its path now %v, the folder %v", trusts(proj), trusts(proj+".was"))
	}
}

// One that is another while its repository is looked up is not trusted either,
// though it is the launch's again once its settings are locked.
func TestAFolderThatIsAnotherForAMoment(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("elsewhere the open folder has no path of its own to compare with")
	}
	trusts := claudeHome(t)
	e := newTestEnv(t, nil)
	e.saveYoloAgent("cl", "claude", map[string]any{"args": []string{"--bypass"}})
	proj, outside, _ := launchTree(t, e)
	var checked atomic.Bool
	onLaunch(t, "checked", func() { checked.Store(true) })
	e.srv.roots.stat = func(p string) (os.FileInfo, error) {
		if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".claude.json.lock")); err != nil && p == proj && checked.Load() {
			p = outside
		}
		return os.Stat(p)
	}
	e.do2(map[string]any{"agentId": "cl", "cwd": proj, "yolo": true})
	if trusts(proj) {
		t.Error("it is trusted")
	}
}

// A launch that is over before its agent starts leaves nothing trusted.
func TestALaunchThatIsOverTrustsNothing(t *testing.T) {
	trusts := claudeHome(t)
	e := newTestEnv(t, func(c *config.Config) { c.Yolo = true })
	e.saveYoloAgent("cl", "claude", map[string]any{"args": []string{"--bypass"}})
	ctx, end := context.WithCancel(t.Context())
	end()
	if l, aerr := e.srv.createLocalSession(createSessionRequest{AgentID: "cl", ctx: ctx}, nil); aerr == nil {
		_ = l.Stop(t.Context())
		t.Error("it started")
	}
	if trusts(realRoot(t, e.root)) {
		t.Error("its folder is trusted")
	}
}

// What an agent on another Runtime trusts is there, not in this machine's home.
func TestAnotherRuntimesTrustIsNotSavedHere(t *testing.T) {
	trusts := claudeHome(t)
	e := newTestEnvAgents(t, func(c *config.Config) { c.Yolo = true }, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, withRuntime(&sessiontest.FakeRuntime{Place: "boxcar", Base: local.Native()}))
	e.saveYoloAgent("cl", "claude", map[string]any{"args": []string{"--bypass"}})
	l, aerr := e.srv.createLocalSession(createSessionRequest{AgentID: "cl", where: "boxcar"}, nil)
	if aerr != nil {
		t.Fatal(aerr)
	}
	t.Cleanup(func() { _ = l.Stop(t.Context()) })
	if dir := l.Info().Cwd; trusts(dir) {
		t.Errorf("%s is trusted here", dir)
	}
}

func (e *testEnv) do2(req map[string]any) map[string]any {
	e.t.Helper()
	resp, info := e.do("POST", "/api/sessions", adminToken, req)
	if resp.StatusCode != http.StatusCreated {
		e.t.Fatalf("launch: %d %v", resp.StatusCode, info)
	}
	id := info["id"].(string)
	e.t.Cleanup(func() { _ = e.local(id).Stop(e.t.Context()) })
	return info
}

// A crew's yolo choice is the run's, and every member follows it.
func TestACrewsYoloIsTheRuns(t *testing.T) {
	e := newTestEnv(t, nil)
	e.saveYoloAgent("bold", "", map[string]any{"args": []string{"--yes"}})
	id := e.sendCrew("POST", "/api/crews", map[string]any{
		"name": "Bold", "goal": "ship", "cwd": e.root, "where": "server", "isolation": "none", "yolo": true,
		"members": []any{map[string]any{"name": "a", "agentId": "bold", "prompt": "", "start": map[string]any{"when": "immediately"}}},
	}, http.StatusCreated)["id"].(string)
	resp, out := e.do("POST", "/api/crews/"+id+"/launch", adminToken, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch: %d %v", resp.StatusCode, out)
	}
	run := out["run"].(map[string]any)
	sid := e.waitRunning(t, run["id"].(string), "a")
	if run["yolo"] != true || !e.local(sid).Info().Yolo {
		t.Fatalf("run %v, member yolo %v", run["yolo"], e.local(sid).Info().Yolo)
	}
	t.Cleanup(func() { _ = e.local(sid).Stop(t.Context()) })
}
