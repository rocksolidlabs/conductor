package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/ext/local"
	"github.com/rocksolidlabs/conductor/internal/agentproto"
	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// codexThread is the thread the Codex chat's tests report for the session:
// Codex names its own, by its hooks, and the launch names none.
const codexThread = "019a0000-0000-7000-8000-0000000000c1"

// newCodexChatEnv is newChatEnv for Codex (docs/plans/chat-or-terminal.md,
// row 10): Codex's built-in entry, codex-app-server declared, its command
// the stub agent in its Codex mode (stub-protocol-codex.mjs). The stub's own
// folder is under the server's HOME.
func newCodexChatEnv(t *testing.T, env map[string]string, log *slog.Logger) (*chatEnvT, string) {
	t.Helper()
	return newCodexChatEnvWith(t, nil, env, log)
}

// newCodexChatEnvWith is newCodexChatEnv with the server's configuration
// changed by mutate.
func newCodexChatEnvWith(t *testing.T, mutate func(*config.Config), env map[string]string, log *slog.Logger) (*chatEnvT, string) {
	t.Helper()
	return newCodexChatEnvOf(t, mutate, nil, env, log)
}

// newCodexChatEnvOf is newCodexChatEnvWith with the catalog's entry changed
// by edit once the stub is its command.
func newCodexChatEnvOf(t *testing.T, mutate func(*config.Config), edit func(*catalog.Agent), env map[string]string, log *slog.Logger) (*chatEnvT, string) {
	t.Helper()
	stub := stubProtocol(t)
	codex, _ := catalog.Default().Get("codex")
	codex = codex.Copy()
	all := map[string]string{"STUB_PROTOCOL_AGENT": "codex"}
	for k, v := range env {
		all[k] = v
	}
	codex.Command, codex.Env, codex.Protocol = []string{stub}, all, &catalog.ProtocolRecipe{Name: agentproto.CodexAppServer}
	if edit != nil {
		edit(&codex)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, ".stub-sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A terminal whose launch asked for the shown thread's id in its title
	// writes it as Codex 0.172.0 does, on codexThread: the gate of the move
	// to Chat reads it (session.Options.ThreadGate). titled is told once the
	// session has read it.
	titled := make(chan struct{}, 16)
	rt := &sessiontest.FakeRuntime{Base: local.Native(), Terminal: func(spec ext.TerminalSpec) (*sessiontest.FakeProc, error) {
		p := sessiontest.NewFakeProc()
		if slices.Contains(spec.Argv, codexThreadTitle) {
			go func() {
				if p.Print(codexTitleOf(codexThread)) == nil && p.Print("\x1b[m") == nil {
					select {
					case titled <- struct{}{}:
					default:
					}
				}
			}()
		}
		return p, nil
	}}
	if log == nil {
		log = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	}
	e := newTestEnvAgents(t, mutate, log, []catalog.Agent{codex}, withNativeRuntime(sessiontest.FakePipeRuntime{FakeRuntime: rt}))
	// As newChatEnv: the lookups and probes bound only a hang here.
	e.srv.lookups.stubWait(hangWait)
	e.srv.probes.mu.Lock()
	e.srv.probes.wait, e.srv.probes.timeout = hangWait, hangWait
	e.srv.probes.mu.Unlock()
	return &chatEnvT{testEnv: e, rt: rt, titled: titled}, filepath.Join(home, ".stub-sessions")
}

// codexThreadTitle is the window title a Codex launch asks for where its
// chat may take its conversation up: the shown thread's id last.
const codexThreadTitle = `tui.terminal_title=["activity","run-state","thread-id"]`

// codexTitleOf is Codex 0.172.0's window title at rest on thread: its id
// cut to 29 characters and "...".
func codexTitleOf(thread string) string { return "\x1b]0;Ready | " + thread[:29] + "...\x07" }

// waitTitled waits for a Codex terminal's title to have been read
// (newCodexChatEnvOf); the bound only bounds a hang.
func (c *chatEnvT) waitTitled(t *testing.T) {
	t.Helper()
	select {
	case <-c.titled:
	case <-time.After(hangWait):
		t.Fatal("the terminal's title was never read")
	}
}

// launchCodex starts a terminal session of the stub's Codex and reports its
// thread, as Codex's hooks report it.
func (c *chatEnvT) launchCodex(t *testing.T) *session.Local {
	t.Helper()
	id := c.createSession("codex")
	l, ok := c.srv.lookupLocal(id)
	if !ok {
		t.Fatal("no local session")
	}
	l.ReportAgentSession(codexThread, session.PolicyLatest, true)
	c.waitTitled(t)
	return l
}

// A Codex chat's child starts through the session's Runtime's StartPipes,
// in the terminal's folder, with the terminal's environment but TERM and
// COLORTERM and CONDUCTOR_PROTOCOL set to its protocol's name, as the app server on stdio with
// Conductor's MCP server as the terminal's launch gave it, not handed
// CONDUCTOR_PROTOCOL (it lists no permission tool to Codex); the thread is
// resumed in the
// session's folder; Info says the way, codex-app-server and that its
// messages are not claimed as written; a message is a turn of the agent's.
func TestCodexChatChildThroughPipes(t *testing.T) {
	c, kept := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	info := l.Info()
	if err := c.enter(t, l); err != nil {
		t.Fatal(err)
	}
	specs := c.pipeSpecs()
	if len(specs) != 1 {
		t.Fatalf("%d pipes started", len(specs))
	}
	spec := specs[0]
	if spec.Dir != info.Cwd || spec.Ref.Session != info.ID {
		t.Fatalf("started in %q for %q, want %q for %q", spec.Dir, spec.Ref.Session, info.Cwd, info.ID)
	}
	want := []string{stubProtocol(t), "app-server", "--listen", "stdio://"}
	if c.srv.cfg.MCP() {
		want = append(want, agents.MCPFor("codex", agents.HooksDir(c.srv.cfg.DataDir), true)...)
	}
	if !slices.Equal(spec.Argv, want) {
		t.Fatalf("argv\n%q\nwant\n%q", spec.Argv, want)
	}
	if slices.ContainsFunc(spec.Argv, func(a string) bool {
		return strings.HasPrefix(a, "mcp_servers.conductor.env_vars=") && strings.Contains(a, `"CONDUCTOR_PROTOCOL"`)
	}) {
		t.Fatalf("Conductor's MCP server is handed CONDUCTOR_PROTOCOL: %q", spec.Argv)
	}
	for name, value := range map[string]string{"CONDUCTOR_PROTOCOL": agentproto.CodexAppServer, "NO_COLOR": "1", "CONDUCTOR_SESSION_ID": info.ID, "CONDUCTOR_AGENT": "codex"} {
		if v, ok := envValue(spec.Env, name); !ok || v != value {
			t.Errorf("%s=%q (set %v), want %q", name, v, ok, value)
		}
	}
	for _, name := range []string{"TERM", "COLORTERM"} {
		if _, ok := envValue(spec.Env, name); ok {
			t.Errorf("%s in a chat's environment", name)
		}
	}
	got := l.Info()
	if got.Way != session.WayProtocol || got.Protocol != agentproto.CodexAppServer || got.Verbatim {
		t.Fatalf("Info says %q %q %v", got.Way, got.Protocol, got.Verbatim)
	}
	var resumed map[string]any
	b, err := os.ReadFile(filepath.Join(kept, codexThread+".resume"))
	if err != nil || json.Unmarshal(b, &resumed) != nil {
		t.Fatalf("the stub was not asked to resume the thread: %v %s", err, b)
	}
	// The resume states the thread alone: what it states is saved in the
	// conversation.
	if len(resumed) != 2 || resumed["threadId"] != codexThread || resumed["excludeTurns"] != true {
		t.Fatalf("thread/resume carried %v", resumed)
	}
	if _, err := l.Submit(context.Background(), session.Submission{Text: "hello", By: operatorChat(t, l)}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
		t.Fatal(err)
	}
	entriesWhen(t, l, "the stub's answer", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool {
			return e.Kind == session.EntryText && e.Text == "stub chat: hello" && e.Final
		})
	})
}

// A Codex chat's approval request is the session's permission question,
// with the folder the request names; the operator's Allow reaches the app
// server as accept for that request's own id, and the step runs; the next
// request, denied, reaches it as the refusal it lists for its own: cancel,
// since its list (as the program's) holds accept, an amendment and cancel.
func TestCodexChatAsksThroughThePermissionPath(t *testing.T) {
	c, kept := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	if err := c.enter(t, l); err != nil {
		t.Fatal(err)
	}
	sub, err := l.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true, ViewerSocket: true}, quietSink{})
	if err != nil {
		t.Fatal(err)
	}
	for i, choice := range []string{proto.PermissionAllowOnce, proto.PermissionDeny} {
		if _, err := l.Submit(context.Background(), session.Submission{Text: "ask command", By: sub}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
			t.Fatal(err)
		}
		var r session.TranscriptEntry
		entriesWhen(t, l, "the request", func(es []session.TranscriptEntry) bool {
			for _, e := range es {
				if e.Kind == session.EntryPermission && e.State == session.PermissionOpen {
					r = e
					return true
				}
			}
			return false
		})
		if r.Tool != "commandExecution" || r.Plain != "command" || r.Cwd != l.Info().Cwd || r.Question == "" {
			t.Fatalf("the request's entry %+v", r)
		}
		if att := l.Info().Attention; att.Kind != session.KindPermission || att.ID != r.Question {
			t.Fatalf("the attention %+v", att)
		}
		if err := l.AnswerPermission(context.Background(), sub, proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a" + string(rune('1'+i)), Question: r.Question, Call: r.Call, Sha256: r.InputSha256, CardSha256: r.CardSha256, Choice: choice}); err != nil {
			t.Fatal(err)
		}
		file := "allowed"
		if choice == proto.PermissionDeny {
			file = "denied"
		}
		waitUntil(t, "the stub told "+file, func() bool {
			b, _ := os.ReadFile(filepath.Join(kept, codexThread+"."+file))
			return len(bytes.TrimSpace(b)) > 0
		})
		b, _ := os.ReadFile(filepath.Join(kept, codexThread+"."+file))
		if choice == proto.PermissionDeny && !strings.HasSuffix(strings.TrimSpace(string(b)), " cancel") {
			t.Fatalf("the stub was told %q", b)
		}
		turnEnds := i + 1
		entriesWhen(t, l, "the turn's end", func(es []session.TranscriptEntry) bool {
			n := 0
			for _, e := range es {
				if e.Kind == session.EntryTurn && e.Phase == "end" {
					n++
				}
			}
			return n >= turnEnds
		})
	}
	es := entriesWhen(t, l, "both requests closed", func(es []session.TranscriptEntry) bool {
		var states []string
		for _, e := range es {
			if e.Kind == session.EntryPermission {
				states = append(states, e.State)
			}
		}
		return slices.Equal(states, []string{session.PermissionAllowed, session.PermissionDenied})
	})
	if !hasEntry(es, func(e session.TranscriptEntry) bool {
		return e.Kind == session.EntryTool && e.Status == session.ToolOK && e.Tool == "commandExecution"
	}) ||
		!hasEntry(es, func(e session.TranscriptEntry) bool {
			return e.Kind == session.EntryTool && e.Status == session.ToolDenied
		}) {
		t.Fatal("the steps did not end as answered")
	}
	// Each answer went to its own request's id, once.
	wire, err := os.ReadFile(filepath.Join(kept, codexThread+".wire"))
	if err != nil {
		t.Fatal(err)
	}
	var answers []string
	for _, line := range strings.Split(string(wire), "\n") {
		if strings.Contains(line, `"decision"`) {
			answers = append(answers, line)
		}
	}
	if !slices.Equal(answers, []string{`{"id":1,"result":{"decision":"accept"}}`, `{"id":2,"result":{"decision":"cancel"}}`}) {
		t.Fatalf("the answers written %q", answers)
	}
}

// A Codex chat's child is handed no vendor credential Conductor put there,
// and neither its Info nor the server's log names one (I17): an OPENAI_*
// value the server's environment holds stays out.
func TestCodexChatHoldsNoVendorCredential(t *testing.T) {
	secrets := map[string]string{"OPENAI_API_KEY": "sk-openai-never-0004", "CODEX_API_KEY": "codex-never-0005"}
	for k, v := range secrets {
		t.Setenv(k, v)
	}
	var logs bytes.Buffer
	var mu sync.Mutex
	log := slog.New(slog.NewTextHandler(lockedWriter{b: &logs, mu: &mu}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c, _ := newCodexChatEnv(t, nil, log)
	l := c.launchCodex(t)
	if err := c.enter(t, l); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Submit(context.Background(), session.Submission{Text: "hello", By: operatorChat(t, l)}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
		t.Fatal(err)
	}
	entriesWhen(t, l, "a turn", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool { return e.Kind == session.EntryTurn && e.Phase == "end" })
	})
	for _, spec := range c.pipeSpecs() {
		for _, kv := range spec.Env {
			for k, v := range secrets {
				if strings.Contains(kv, v) {
					t.Errorf("the child's environment has %s's value", k)
				}
			}
		}
		for _, a := range spec.Argv {
			if strings.Contains(a, "auth.json") || strings.Contains(a, "sk-") {
				t.Errorf("the child's argv names a credential: %q", a)
			}
		}
	}
	info, _ := json.Marshal(l.Info())
	mu.Lock()
	logged := logs.String()
	mu.Unlock()
	for where, text := range map[string]string{"Info": string(info), "the log": logged} {
		for k, v := range secrets {
			if strings.Contains(text, v) {
				t.Errorf("%s holds %s's value", where, k)
			}
		}
	}
}

// A Codex session moves to its chat and back through the move's route:
// Codex's driver moves (agentproto.Moves), on the by-hand observation of
// row 10. After its terminal's first turn the move to Chat starts the
// chat's child through the session's Runtime's pipes; the move back starts
// its terminal again on the same conversation.
func TestACodexSessionMovesToItsChatAndBack(t *testing.T) {
	if !agentproto.Moves(agentproto.CodexAppServer) {
		t.Fatal("Codex's driver does not move")
	}
	c, _ := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	id := l.Info().ID
	c.turnEnded(t, id)
	if code, out := c.move(t, id, session.WayProtocol); code != http.StatusOK || out["moving"] != true {
		t.Fatalf("to Chat: %d %v", code, out)
	}
	moved(t, l, session.WayProtocol)
	if n := len(c.pipeSpecs()); n != 1 || l.Info().Protocol != agentproto.CodexAppServer {
		t.Fatalf("%d chats started, protocol %q", n, l.Info().Protocol)
	}
	if code, out := c.move(t, id, session.WayTerminal); code != http.StatusOK {
		t.Fatalf("back to the terminal: %d %v", code, out)
	}
	moved(t, l, session.WayTerminal)
	if n := len(c.rt.Asked("StartTerminal")); n != 2 {
		t.Fatalf("%d terminals started, want the launch's and the move back's", n)
	}
	if as := l.Info().AgentSession; as == nil || as.ID != codexThread {
		t.Fatalf("the terminal moved back to is on %+v, want %s", as, codexThread)
	}
}

// A launch of Codex as a chat is taken: its session starts in its terminal
// with its move to Chat noted, and the move is made at its first turn's
// end.
func TestACodexLaunchAsChatMovesAtItsFirstTurnsEnd(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	resp, out := c.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "codex", "way": "protocol"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("a launch as a chat: %d %v", resp.StatusCode, out)
	}
	id, _ := out["id"].(string)
	t.Cleanup(func() {
		if d, ok := c.srv.registry.Get(id); ok {
			_ = d.Stop(t.Context())
		}
	})
	l := c.local(id)
	if to, _ := l.Noted(); l.Way() != session.WayTerminal || to != session.WayProtocol || len(c.pipeSpecs()) != 0 {
		t.Fatalf("launched as a chat: way %q, noted %q, %d chats", l.Way(), to, len(c.pipeSpecs()))
	}
	l.ReportAgentSession(codexThread, session.PolicyLatest, true)
	c.turnEnded(t, id)
	moved(t, l, session.WayProtocol)
	if n := len(c.pipeSpecs()); n != 1 {
		t.Fatalf("%d chats started", n)
	}
}

// operatorChat attaches the operator's own chat connection to l: the
// owner's, with control, by the server's own viewer socket. A Codex chat
// takes its typed lines alone.
func operatorChat(t *testing.T, l *session.Local) *session.Subscription {
	t.Helper()
	sub, err := l.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true, ViewerSocket: true}, quietSink{})
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

// launchCodexWith starts a terminal session of the stub's Codex with the
// launch's arguments and yolo choice, and reports its thread.
func (c *chatEnvT) launchCodexWith(t *testing.T, args []string, yolo bool) *session.Local {
	t.Helper()
	resp, out := c.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "codex", "args": args, "yolo": yolo})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create session: %d %v", resp.StatusCode, out)
	}
	id, _ := out["id"].(string)
	t.Cleanup(func() {
		if d, ok := c.srv.registry.Get(id); ok {
			_ = d.Stop(t.Context())
		}
	})
	l, ok := c.srv.lookupLocal(id)
	if !ok {
		t.Fatal("no local session")
	}
	l.ReportAgentSession(codexThread, session.PolicyLatest, true)
	c.waitTitled(t)
	return l
}

// chatLaunchOf is the kept launch of a session.
func (c *chatEnvT) chatLaunchOf(t *testing.T, l *session.Local) *chatLaunch {
	t.Helper()
	v, ok := c.srv.chatLaunches.Load(l.Info().ID)
	if !ok {
		t.Fatal("no chat launch kept")
	}
	return v.(*chatLaunch)
}

// A Codex chat adds nothing to its child of its own but Conductor's MCP
// server exactly as the terminal's launch appended it: the chat's argv,
// less the program, the app server's own words and what the validator
// passes, is the launch's slice word for word (the last words of the
// terminal's own command line), and nothing at all where the launch had
// none (the server's MCP off).
func TestCodexChatAddsOnlyTheTerminalsServer(t *testing.T) {
	off := false
	for name, mutate := range map[string]func(*config.Config){"MCP on": nil, "MCP off": func(cf *config.Config) { cf.Agents.MCP = &off }} {
		t.Run(name, func(t *testing.T) {
			c, _ := newCodexChatEnvWith(t, mutate, nil, nil)
			l := c.launchCodexWith(t, []string{"-c", "model_reasoning_effort=high", "--no-alt-screen"}, false)
			if err := c.enter(t, l); err != nil {
				t.Fatal(err)
			}
			argv := c.pipeSpecs()[0].Argv
			head := []string{stubProtocol(t), "app-server", "--listen", "stdio://", "-c", "model_reasoning_effort=high"}
			if !slices.Equal(argv[:len(head)], head) {
				t.Fatalf("argv %q", argv)
			}
			added := argv[len(head):]
			kept := c.chatLaunchOf(t, l).mcp
			term := l.Info().Command
			if !slices.Equal(added, kept) || len(kept) > len(term) || !slices.Equal(term[len(term)-len(kept):], kept) {
				t.Fatalf("the chat added %q; the launch appended %q to %q", added, kept, term)
			}
			if (len(added) > 0) != (mutate == nil) {
				t.Fatalf("with %s the chat added %q", name, added)
			}
		})
	}
}

// A Codex launch whose arguments hold what the validator refuses is told
// so, with the plan's words, by the check the move asks before it stops
// anything; one whose arguments pass is not.
func TestCodexMoveChecksEveryArgumentFirst(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	for args, words := range map[string]string{
		"-c approvals_reviewer=auto_review": agentproto.CodexArgWords("-c approvals_reviewer"),
		"--enable hooks":                    agentproto.CodexArgWords("--enable"),
		"-c tui.theme=x":                    "",
	} {
		l := c.launchCodexWith(t, strings.Fields(args), false)
		got := ""
		if err := c.srv.chatArgsCheck(c.chatLaunchOf(t, l)); err != nil {
			got = chatArgsWords(err)
		}
		if got != words {
			t.Errorf("%s: %q, want %q", args, got, words)
		}
		if l.Way() != session.WayTerminal {
			t.Errorf("%s: the session left its terminal", args)
		}
	}
}

// Both directions are bare: a Codex session's terminal takes its
// conversation up again, after its chat (the move back) and after a chat
// that did not start (the move's fallback), with no flag that states
// asking, the sandbox, yolo or trust, whichever source held it: the
// catalog's command, its resume recipe, the launch's arguments; one at a
// time and all together. The conversation's own saved settings stand. The
// program, the resume subcommand and the conversation's id stand first;
// the launch's other words (its drawing, the terminal way's own overrides,
// Conductor's MCP server) are kept as they were.
func TestCodexTerminalTakesItsConversationUpBare(t *testing.T) {
	type source struct {
		command, recipe, launch bool
	}
	for name, src := range map[string]source{
		"the command": {command: true}, "the resume recipe": {recipe: true}, "the launch": {launch: true}, "every source": {true, true, true},
	} {
		for _, path := range []string{"back", "fallback"} {
			t.Run(name+", "+path, func(t *testing.T) {
				edit := func(a *catalog.Agent) {
					if src.command {
						a.Command = append(a.Command, "--dangerously-bypass-approvals-and-sandbox", "-s", "danger-full-access")
					}
					if src.recipe {
						a.Session.ResumeArgs = []string{"resume", "--yolo", catalog.IDArg, "-a", "never", "-c", `tui.resume_cwd="session"`}
					}
				}
				var env map[string]string
				if path == "fallback" {
					// The chat's start fails at once: its initialize is answered
					// without a user agent.
					env = map[string]string{"STUB_PROTOCOL_INIT": "bad"}
				}
				c, _ := newCodexChatEnvOf(t, nil, edit, env, nil)
				args := []string{"-c", "tui.theme=x", "--no-alt-screen"}
				if src.launch {
					args = append([]string{"-a", "on-request", "--sandbox=workspace-write"}, args...)
				}
				l := c.launchCodexWith(t, args, true)
				launched := l.Info().Command
				if !slices.Contains(launched, "--dangerously-bypass-approvals-and-sandbox") || !slices.ContainsFunc(launched, func(a string) bool { return strings.HasPrefix(a, "projects=") }) {
					t.Fatalf("the yolo launch %q holds no bypass or no trust override", launched)
				}
				id := l.Info().ID
				c.turnEnded(t, id)
				lc := c.chatLaunchOf(t, l)
				starts, err := c.srv.startsOf(l, lc)
				if err != nil {
					t.Fatal(err)
				}
				// The move's own starts, as the route makes them once its
				// checks pass (Codex's driver does not move yet: the route
				// refuses before this).
				if _, err := l.SwapWay(session.WayProtocol, starts); err != nil {
					t.Fatal(err)
				}
				if path == "back" {
					moved(t, l, session.WayProtocol)
					if _, err := l.SwapWay(session.WayTerminal, starts); err != nil {
						t.Fatal(err)
					}
				}
				until(t, "the terminal started again", func() bool { return len(c.rt.Asked("StartTerminal")) == 2 && !l.Moving() })
				if l.Way() != session.WayTerminal || l.Info().Status.Ended() {
					t.Fatalf("the session after the move: %q %q", l.Way(), l.Info().Status)
				}
				asked := c.rt.Asked("StartTerminal")
				argv := asked[1].Spec.(ext.TerminalSpec).Argv
				for _, a := range argv {
					switch {
					case a == "-a", a == "-s", a == "on-request", a == "never", a == "danger-full-access", strings.HasPrefix(a, "--sandbox"),
						a == "--dangerously-bypass-approvals-and-sandbox", a == "--yolo",
						strings.HasPrefix(a, "projects="), strings.Contains(a, "approval_policy"), strings.Contains(a, "sandbox_mode"), strings.Contains(a, "approvals_reviewer"):
						t.Errorf("the terminal takes its conversation up with %q: %q", a, argv)
					}
				}
				want := []string{stubProtocol(t), "resume", codexThread, "-c", `tui.resume_cwd="session"`, "-c", "tui.theme=x", "--no-alt-screen"}
				if len(argv) < len(want) || !slices.Equal(argv[:len(want)], want) {
					t.Fatalf("argv %q, want it to begin %q", argv, want)
				}
				if mcp := lc.mcp; len(mcp) > 0 && !slices.Equal(argv[len(argv)-len(mcp):], mcp) {
					t.Fatalf("argv %q does not end with Conductor's MCP server %q", argv, mcp)
				}
			})
		}
	}
}

// Through the stub program: a request a tool server passes on is the
// session's question of its own sort (no call, the server's name, the
// claimed tool, its one object), and the operator's Allow reaches the
// program as accept; the operator's Deny as cancel with the person's own
// reason. A file change's request offers an answer for the session, and
// the operator's reaches the program as acceptForSession.
func TestCodexChatPassesOnAToolServersRequest(t *testing.T) {
	c, kept := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	srv := c.srv
	if err := c.enter(t, l); err != nil {
		t.Fatal(err)
	}
	sub, err := l.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true, ViewerSocket: true}, quietSink{})
	if err != nil {
		t.Fatal(err)
	}
	openEntry := func(n int) session.TranscriptEntry {
		var r session.TranscriptEntry
		entriesWhen(t, l, "an open request", func(es []session.TranscriptEntry) bool {
			seen := 0
			for _, e := range es {
				if e.Kind == session.EntryPermission {
					seen++
					if seen == n && e.State == session.PermissionOpen {
						r = e
						return true
					}
				}
			}
			return false
		})
		return r
	}
	stub := func(file, want string) {
		waitUntil(t, "the stub told "+file, func() bool {
			b, _ := os.ReadFile(filepath.Join(kept, codexThread+"."+file))
			return strings.HasSuffix(strings.TrimSpace(string(b)), want)
		})
	}
	for i, c := range []struct {
		say, choice, file, want string
	}{
		{"ask server", proto.PermissionAllowOnce, "allowed", " accept"},
		{"ask server", proto.PermissionDeny, "denied", " cancel user"},
		{"ask edit", proto.PermissionAllowSession, "allowed", " acceptForSession"},
	} {
		if _, err := l.Submit(context.Background(), session.Submission{Text: c.say, By: sub}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
			t.Fatal(err)
		}
		r := openEntry(i + 1)
		if c.say == "ask server" {
			if r.PermissionKind != session.PermissionKindServer || r.Call != "" || r.Server != "stub-tools" || r.Tool != "lookup" || r.Plain != "server" || r.OffersSession {
				t.Fatalf("the request's entry %+v", r)
			}
			if att := l.Info().Attention; att.Message != session.ServerAsksWords {
				t.Fatalf("the attention %+v", att)
			}
			// Needs you says what it is: no call.
			if it, ok := srv.newInboxRead(context.Background()).questionItem(l.Info()); !ok || !strings.Contains(it.Brief, "; it passes on a tool server's request: "+PermissionInChatWords) {
				t.Fatalf("the inbox's item %+v (%v)", it, ok)
			}
		} else if !r.OffersSession || r.Tool != "fileChange" {
			t.Fatalf("the change's entry %+v", r)
		}
		if err := l.AnswerPermission(context.Background(), sub, proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a1", Question: r.Question, Call: r.Call, Sha256: r.InputSha256, CardSha256: r.CardSha256, Choice: c.choice}); err != nil {
			t.Fatal(err)
		}
		stub(c.file, c.want)
		entriesWhen(t, l, "the turn's end", func(es []session.TranscriptEntry) bool {
			n := 0
			for _, e := range es {
				if e.Kind == session.EntryTurn && e.Phase == "end" {
					n++
				}
			}
			return n >= i+1
		})
	}
}
