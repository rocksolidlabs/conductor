package agentproto

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
)

// Every flag that changes a chat's tool servers, settings, plugins,
// permission mode or prompts, allowed or denied tools, folder, input or
// output, or conversation is refused from every source that is not
// Conductor's own: a launch's arguments (a person's or a crew member's),
// the catalog's command and protocol recipe, and a fresh start beyond its
// one session id; alone, with "=value", and followed by its value.
func TestEveryOwnFlagIsRefusedFromEverySource(t *testing.T) {
	id := "99999999-8888-4777-8666-555555555555"
	base := ClaudeLaunch{Command: []string{"claude"}, Conversation: id, HooksDir: "/data/hooks", PermissionHost: true}
	sources := map[string]func(l *ClaudeLaunch, args []string){
		"the launch's arguments": func(l *ClaudeLaunch, args []string) { l.LaunchArgs = args },
		"the agent's command":    func(l *ClaudeLaunch, args []string) { l.Command = append([]string{"claude"}, args...) },
		"the protocol recipe":    func(l *ClaudeLaunch, args []string) { l.Protocol = args },
		"a fresh start":          func(l *ClaudeLaunch, args []string) { l.Fresh = append([]string{"--session-id", id}, args...) },
	}
	named := []string{"--mcp-config", "--plugin-dir", "--permission-mode", "--allowedTools", "--disallowed-tools", "--tools", "--settings", "--input-format", "--resume", "--worktree"}
	for _, f := range named {
		if !slices.Contains(claudeOwnFlags, f) {
			t.Errorf("%s is not among the chat's own flags", f)
		}
	}
	for _, f := range claudeOwnFlags {
		for _, args := range [][]string{{f}, {f + "=x"}, {f, "x"}} {
			for name, set := range sources {
				l := base
				set(&l, args)
				var own *OwnFlagError
				if _, err := ClaudeArgs(l); !errors.As(err, &own) || own.Flag != f {
					t.Errorf("%s in %s: %v", args, name, err)
				}
			}
		}
	}
	// Short flags within a cluster, from a person's launch.
	for arg, want := range map[string]string{"-pw": "-p", "-wtree": "-w", "-cp": "-c", "-rconv": "-r"} {
		l := base
		l.LaunchArgs = []string{arg}
		var own *OwnFlagError
		if _, err := ClaudeArgs(l); !errors.As(err, &own) || own.Flag != want {
			t.Errorf("%s: %v, want %s", arg, err, want)
		}
	}
	// Conductor's own choices are not refused: its yolo arguments and its model flag.
	l := base
	l.Yolo, l.YoloArgs, l.Model = true, []string{"--dangerously-skip-permissions"}, []string{"--model=opus"}
	if _, err := ClaudeArgs(l); err != nil {
		t.Fatalf("Conductor's own yolo and model: %v", err)
	}
}

// A fresh start is exactly one --session-id naming the new conversation,
// as one word or two; a second id, one naming another conversation, and a
// start with none are refused, and so is any other of the chat's own flags
// beside it.
func TestAFreshStartIsOneSessionID(t *testing.T) {
	id := "99999999-8888-4777-8666-555555555555"
	l := ClaudeLaunch{Command: []string{"claude"}, Conversation: id, HooksDir: "/data/hooks", Member: true, PermissionHost: true}
	for _, ok := range [][]string{{"--session-id", id}, {"--session-id=" + id}, {"--session-id", id, "--name", "lead"}} {
		l.Fresh = ok
		if _, err := ClaudeArgs(l); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	var own *OwnFlagError
	for fresh, want := range map[string][]string{
		"--session-id":      {"--session-id", id, "--session-id", id},
		"--permission-mode": {"--session-id", id, "--permission-mode=bypassPermissions"},
		"--mcp-config":      {"--session-id", id, "--mcp-config", "/elsewhere.json"},
	} {
		l.Fresh = want
		if _, err := ClaudeArgs(l); !errors.As(err, &own) || own.Flag != fresh {
			t.Errorf("%q: %v, want %s", want, err, fresh)
		}
	}
	for _, bad := range [][]string{{"--name", "lead"}, {"--session-id", "11111111-2222-4333-8444-555555555555"}} {
		l.Fresh = bad
		if _, err := ClaudeArgs(l); !errors.Is(err, ErrFreshStart) && !errors.As(err, &own) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// A recipe that cannot run as a chat is told when it is saved: an agent of
// Claude Code's protocol whose session start holds a permission mode, a
// tool-server file, two ids or none, or whose protocol holds one of the
// chat's own flags, is refused; the built-in Claude Code, one whose command
// holds such a flag (a terminal's too, judged at a chat's start), and an
// agent of another protocol pass.
func TestCheckChatRecipe(t *testing.T) {
	claude, ok := catalog.Default().Get("claude")
	if !ok {
		t.Fatal("no built-in Claude Code")
	}
	if err := CheckChatRecipe(claude); err != nil {
		t.Fatalf("the built-in Claude Code: %v", err)
	}
	with := func(f func(a *catalog.Agent)) catalog.Agent {
		a := claude.Copy()
		f(&a)
		return a
	}
	for name, a := range map[string]catalog.Agent{
		"a permission mode in its start": with(func(a *catalog.Agent) {
			a.Session.StartArgs = []string{"--session-id", catalog.IDArg, "--permission-mode=bypassPermissions"}
		}),
		"a tool-server file in its start": with(func(a *catalog.Agent) {
			a.Session.StartArgs = []string{"--session-id", catalog.IDArg, "--mcp-config", "/elsewhere.json"}
		}),
		"two ids in its start": with(func(a *catalog.Agent) {
			a.Session.StartArgs = []string{"--session-id", catalog.IDArg, "--session-id", "11111111-2222-4333-8444-555555555555"}
		}),
		"no id in its start": with(func(a *catalog.Agent) { a.Session.StartArgs = []string{"--name", catalog.IDArg} }),
		"a flag in its protocol": with(func(a *catalog.Agent) {
			a.Protocol = &catalog.ProtocolRecipe{Name: ClaudeStreamJSON, Args: []string{"--settings", "/x.json"}}
		}),
	} {
		if err := CheckChatRecipe(a); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	if err := CheckChatRecipe(with(func(a *catalog.Agent) { a.Command = []string{"claude", "--plugin-dir=/x"} })); err != nil {
		t.Errorf("a flag in its command: %v", err)
	}
	codex, ok := catalog.Default().Get("codex")
	if !ok {
		t.Fatal("no built-in Codex")
	}
	if err := CheckChatRecipe(codex); err != nil {
		t.Errorf("Codex: %v", err)
	}
}

// A recipe's yolo arguments are read by the chat's own flags with one
// exemption, the argument that skips its permission questions in each of
// its forms, once; the chat's start and a save's check agree on each.
func TestYoloArgumentsAgreeWithASave(t *testing.T) {
	claude, ok := catalog.Default().Get("claude")
	if !ok {
		t.Fatal("no built-in Claude Code")
	}
	id := "99999999-8888-4777-8666-555555555555"
	for args, refused := range map[string][]string{
		"": {"--dangerously-skip-permissions"}, " ": {"--permission-mode=bypassPermissions"}, "  ": {"--permission-mode", "bypassPermissions"},
		"--mcp-config":                    {"--dangerously-skip-permissions", "--mcp-config=/elsewhere.json"},
		"--permission-mode":               {"--dangerously-skip-permissions", "--permission-mode=plan"},
		"--dangerously-skip-permissions":  {"--dangerously-skip-permissions", "--dangerously-skip-permissions"},
		"--dangerously-skip-permissions ": {"--permission-mode", "bypassPermissions", "--dangerously-skip-permissions"},
	} {
		want := strings.TrimSpace(args)
		_, err := ClaudeArgs(ClaudeLaunch{Command: []string{"claude"}, Conversation: id, HooksDir: "/data/hooks", Yolo: true, YoloArgs: refused})
		var own *OwnFlagError
		switch {
		case want == "" && err != nil:
			t.Errorf("%q refused at the start: %v", refused, err)
		case want != "" && (!errors.As(err, &own) || own.Flag != want):
			t.Errorf("%q at the start: %v, want %s", refused, err, want)
		}
		a := claude.Copy()
		a.Yolo = &catalog.Yolo{Args: refused}
		if saved := CheckChatRecipe(a); (saved != nil) != (want != "") {
			t.Errorf("%q at a save: %v", refused, saved)
		}
		// Read for a launch that is not yolo too, as a save reads it.
		if _, err := ClaudeArgs(ClaudeLaunch{Command: []string{"claude"}, Conversation: id, HooksDir: "/data/hooks", YoloArgs: refused}); (err != nil) != (want != "") {
			t.Errorf("%q at a launch that is not yolo: %v", refused, err)
		}
	}
}
