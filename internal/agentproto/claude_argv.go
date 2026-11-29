package agentproto

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rocksolidlabs/conductor/internal/catalog"
)

// The files of the hooks directory a chat's child of Claude Code reads.
const (
	// ClaudeProtocolMCP is Conductor's MCP server for a chat's child, with
	// its per-server timeout (internal/agents).
	ClaudeProtocolMCP = "claude-protocol-mcp.json"
	// ClaudeProtocolSettings and ClaudeProtocolYoloSettings are the floor
	// (Conductor's deny rules), the second with the yolo key: the one
	// --settings a chat's child takes once Conductor answers its permission
	// prompts (ClaudeLaunch.PermissionHost).
	ClaudeProtocolSettings     = "claude-protocol.json"
	ClaudeProtocolYoloSettings = "claude-protocol-yolo.json"
	// ClaudePermissionTool is Conductor's MCP tool that answers a chat's
	// permission prompts.
	ClaudePermissionTool = "mcp__conductor__permission"
)

// claudeStreamArgs put Claude Code in print mode with stream-json in and
// out, its partial messages and its replay of each message written: every
// flag as its CLI reference names it.
var claudeStreamArgs = []string{
	"-p",
	"--input-format", "stream-json",
	"--output-format", "stream-json",
	"--verbose",
	"--include-partial-messages",
	"--replay-user-messages",
}

// claudeOwnFlags are the flags a chat's child gets from the driver alone,
// or must never get from anyone else: an argument of the terminal's, of a
// crew member's, of the catalog's command or protocol recipe, or of its
// session recipe's fresh start beyond its one session id, that is one of
// them, alone, with "=value" or (a short flag) within a cluster, is refused,
// so that the session keeps to its terminal. They are, by what they change
// (Claude Code's CLI reference): its tool servers, its settings and
// plugins, its permission mode and who answers its permission prompts, the
// tools it may or may not use, its folder, its input and output, and which
// conversation it holds or whether it is a chat at all.
var claudeOwnFlags = []string{
	// Tool servers: a file or string of servers, the strict choice, the
	// servers a channel listens to, and the browser's and an editor's
	// connections, each a tool server of its own.
	"--mcp-config", "--strict-mcp-config", "--channels", "--dangerously-load-development-channels", "--chrome", "--ide",
	// Settings and plugins: a settings file, the sources read, the minimal
	// and the safe start, and a plugin from a folder or an address.
	"--settings", "--setting-sources", "--bare", "--safe-mode", "--plugin-dir", "--plugin-url",
	// Agents whose definitions carry tools, tool servers and a mode.
	"--agent", "--agents",
	// The permission mode, its bypass in either form, the old auto switch,
	// and who answers the prompts.
	"--permission-mode", "--dangerously-skip-permissions", "--allow-dangerously-skip-permissions", "--enable-auto-mode",
	"--permission-prompt-tool", "--permission-prompts",
	// The tools allowed or denied, in both spellings, the built-in set and
	// the restricted start.
	"--allowedTools", "--allowed-tools", "--disallowedTools", "--disallowed-tools", "--tools", "--restricted",
	// Its folder: a worktree of its own, and the terminal multiplexer that
	// goes with it (an added folder has a refusal of its own, ErrAddedFolder).
	"--worktree", "-w", "--tmux",
	// Its input and output: print mode, the formats, and what the stream
	// carries.
	"-p", "--print", "--input-format", "--output-format", "--verbose",
	"--include-partial-messages", "--replay-user-messages", "--include-hook-events", "--json-schema",
	"--forward-subagent-text", "--prompt-suggestions",
	// Which conversation, and whether it is a chat at all: a resume, a
	// continue, an id, a fork, a pull request's sessions, a conversation
	// not kept, and the starts that make it something else (a background
	// agent, a cloud session, a cloud session taken up here, the desktop
	// app, a shell job, hooks alone, Remote Control).
	"--resume", "-r", "--continue", "-c", "--session-id", "--fork-session", "--from-pr", "--no-session-persistence",
	"--bg", "--background", "--cloud", "--remote", "--environment", "--teleport", "--desktop", "--exec", "--init-only",
	"--remote-control", "--rc",
}

// ErrAddedFolder is ClaudeArgs's refusal of a launch whose arguments name
// an added folder (--add-dir): such a session keeps to its terminal, and a
// chat's child is started in the session's own folder alone.
var ErrAddedFolder = errors.New("agentproto: the launch's arguments name an added folder, which stays with the terminal")

// ErrOptionsEnd is a chat's refusal of a launch whose arguments hold a lone
// "--": the agent's parser reads every word after it as a plain word, and a
// chat's child is started with what the chat adds after the terminal's
// arguments. Such a session keeps to its terminal.
var ErrOptionsEnd = errors.New("agentproto: the launch's arguments hold a lone --, which stays with the terminal")

// OptionsEndWords is what a person reads when a session launched with a lone
// "--" in its arguments is asked to move to Chat, or launched as one.
const OptionsEndWords = "Sessions launched with -- in their arguments stay in their terminal."

// optionsEnd is the lone "--" that ends an agent's options.
const optionsEnd = "--"

// endsOptions reports whether args hold a lone "--".
func endsOptions(args []string) bool {
	for _, a := range args {
		if a == optionsEnd {
			return true
		}
	}
	return false
}

// AddedFolderWords is what a person reads when a session launched with an
// added folder is asked to move to Chat (the plan's words, design 13).
const AddedFolderWords = "Sessions launched with an added folder stay in their terminal."

// OwnFlagError is ClaudeArgs's refusal of an argument of the terminal's
// (or of the catalog's protocol recipe) that a chat sets itself.
type OwnFlagError struct{ Flag string }

func (e *OwnFlagError) Error() string {
	return fmt.Sprintf("agentproto: %s is set by the chat itself, and the terminal's arguments hold it", e.Flag)
}

// OwnFlagWords is what a person reads when a session whose arguments hold
// flag is asked to move to Chat (the plan's words, design 13).
func OwnFlagWords(flag string) string {
	return "This session's arguments hold " + flag + "; it stays in its terminal."
}

// sessionIDFlag is the flag of a session recipe's fresh start that names
// the new conversation's id: the one flag of the chat's own a fresh start
// may hold (freshStart).
const sessionIDFlag = "--session-id"

// ErrFreshStart is a chat's refusal of a session recipe's fresh start that
// does not name the new conversation by one --session-id.
var ErrFreshStart = errors.New("agentproto: the session recipe's start names no new conversation by one --session-id")

// freshStart holds a session recipe's fresh start, as expanded on the new
// conversation id, to what a crew member's chat takes: exactly one
// --session-id naming id ("--session-id id" or "--session-id=id"), the one
// exemption from the chat's own flags; every other word as any argument
// that is not Conductor's (no added folder, no lone --, none of the chat's
// own flags), so a second --session-id is refused too.
func freshStart(fresh []string, id string) error {
	rest := make([]string, 0, len(fresh))
	named := 0
	for i := 0; i < len(fresh); i++ {
		switch a := fresh[i]; {
		case a == sessionIDFlag && i+1 < len(fresh) && fresh[i+1] == id && named == 0:
			named++
			i++
		case a == sessionIDFlag+"="+id && named == 0:
			named++
		default:
			rest = append(rest, a)
		}
	}
	switch {
	case addedFolder(rest):
		return ErrAddedFolder
	case endsOptions(rest):
		return ErrOptionsEnd
	}
	if f := ownFlag(rest); f != "" {
		return &OwnFlagError{Flag: f}
	}
	if named != 1 {
		return ErrFreshStart
	}
	return nil
}

// yoloSkips are the arguments by which Claude Code's catalog entry turns its
// permission questions off (the built-in's Yolo.Args), in each form its CLI
// reference gives them: the one exemption from the chat's own flags in a
// yolo recipe (yoloRecipe).
var yoloSkips = [][]string{
	{"--dangerously-skip-permissions"},
	{"--permission-mode", "bypassPermissions"},
	{"--permission-mode=bypassPermissions"},
}

// yoloRecipe holds a recipe's yolo arguments to what a chat takes: at most
// one of yoloSkips, the one exemption, and every other word as any argument
// that is not Conductor's (no added folder, no lone --, none of the chat's
// own flags), so that a second permission flag, or the exemption twice, is
// refused too.
func yoloRecipe(args []string) error {
	rest := make([]string, 0, len(args))
	skipped := false
	for i := 0; i < len(args); i++ {
		n := 0
		if !skipped {
			for _, form := range yoloSkips {
				if i+len(form) <= len(args) && slices.Equal(args[i:i+len(form)], form) {
					n = len(form)
					break
				}
			}
		}
		if n > 0 {
			skipped = true
			i += n - 1
			continue
		}
		rest = append(rest, args[i])
	}
	switch {
	case addedFolder(rest):
		return ErrAddedFolder
	case endsOptions(rest):
		return ErrOptionsEnd
	}
	if f := ownFlag(rest); f != "" {
		return &OwnFlagError{Flag: f}
	}
	return nil
}

// CheckChatRecipe says whether an agent of the catalog that declares Claude
// Code's protocol can run as a chat by its recipes, as a save of it is
// judged: its protocol's arguments hold none of the chat's own flags, its
// yolo arguments none beside the one that skips its permission questions
// (yoloRecipe), and its session recipe's fresh start, when it has one, is
// what a crew member's chat takes (freshStart). Its command and a launch's arguments
// are a terminal's too, and judged at a chat's start alone. Any other
// protocol: nil.
func CheckChatRecipe(a catalog.Agent) error {
	if a.Protocol.Off() || a.Protocol.Name != ClaudeStreamJSON {
		return nil
	}
	if f := ownFlag(a.Protocol.Args); f != "" {
		return fmt.Errorf("its protocol's args hold %s, which a chat sets itself or does not take", f)
	}
	if a.Yolo != nil {
		var own *OwnFlagError
		switch err := yoloRecipe(a.Yolo.Args); {
		case errors.As(err, &own):
			return fmt.Errorf("its yolo args hold %s beside the one argument that skips its permission questions, which a chat does not take", own.Flag)
		case err != nil:
			return fmt.Errorf("its yolo args: %w", err)
		}
	}
	if a.Session != nil && len(a.Session.StartArgs) > 0 {
		const probe = "00000000-0000-4000-8000-000000000000"
		var own *OwnFlagError
		switch err := freshStart(catalog.Expand(a.Session.StartArgs, probe), probe); {
		case errors.As(err, &own):
			return fmt.Errorf("its session's startArgs hold %s beside its one --session-id, which a chat does not take", own.Flag)
		case errors.Is(err, ErrFreshStart):
			return errors.New("its session's startArgs must name the new conversation by one --session-id to run as a chat")
		case err != nil:
			return fmt.Errorf("its session's startArgs: %w", err)
		}
	}
	return nil
}

// addedFolderFlag is the CLI reference's flag that adds a working
// directory to a session.
const addedFolderFlag = "--add-dir"

// ClaudeLaunch is what a chat's child of Claude Code is started from: the
// session's terminal launch, as the catalog and the launch gave it.
type ClaudeLaunch struct {
	// Command is the catalog's command (its program first).
	Command []string
	// Protocol is the catalog's protocol recipe's arguments.
	Protocol []string
	// Conversation is the agent's conversation id, resumed; with Fresh, the
	// new conversation's id Fresh names.
	Conversation string
	// Fresh, for a crew member's chat moved at its terminal's prompt
	// (design 14), is the session recipe's StartArgs on a new conversation
	// id, in the place of --resume: the terminal's id, which holds no
	// turn, is never resumed.
	Fresh []string
	// Member says the chat is a crew member's: one that is not yolo is
	// started with no --permission-mode of Conductor's choosing, and takes
	// the person's own default mode as its terminal does (design 14).
	Member bool
	// Model is the model flag the terminal was started with ("--model=x"),
	// none for the agent's own default.
	Model []string
	// Yolo says the terminal was a yolo launch: the catalog's yolo
	// arguments (YoloArgs) take the place of --permission-mode default.
	Yolo     bool
	YoloArgs []string
	// LaunchArgs are the terminal's launch arguments (the person's own).
	LaunchArgs []string
	// HooksDir is the absolute hooks directory the assets are in.
	HooksDir string
	// NoMCP leaves Conductor's MCP server out, as a terminal's launch does
	// when the server's MCP is off.
	NoMCP bool
	// PermissionHost says Conductor answers the child's permission
	// prompts: its MCP tool is named (unless NoMCP) and the floor is its
	// one --settings.
	// Until then a call that needs approval is denied by Claude Code
	// itself (a print-mode run with no host denies it).
	PermissionHost bool
}

// ClaudeArgs is the argv of a chat's child of Claude Code, every element
// as design 4 of the plan lists it, never a shell string: the catalog's
// command, print mode with stream-json, the protocol's arguments, the
// resumed conversation (or, for a crew member's chat, the recipe's start
// on a new one), the model, the permission mode (or the yolo arguments;
// none for a crew member that is not yolo), Conductor's MCP server alone
// (--strict-mcp-config, always: the child loads no tool server but the one
// named here, and none when the server's MCP is off; the person's own tool
// servers and a folder's stay with the session's terminal) and, with a
// permission host, its permission tool and exactly one --settings, each in
// one word (--flag=value), then the terminal's arguments. Never
// --bare (which reads no sign-in) or --setting-sources: the child reads
// the setting sources its terminal read. The terminal way's hook settings,
// trust arguments and screen recipe are not passed. A launch whose
// arguments name an added folder is refused (ErrAddedFolder), and one that
// holds a flag of the chat's own (OwnFlagError): the move asks this before
// it stops anything.
func ClaudeArgs(l ClaudeLaunch) ([]string, error) {
	if len(l.Command) == 0 || strings.TrimSpace(l.Command[0]) == "" {
		return nil, errors.New("agentproto: a chat's child needs the agent's command")
	}
	if !conversationShape(l.Conversation) {
		return nil, fmt.Errorf("agentproto: a chat's child resumes a conversation, and %q is none", cutWords(l.Conversation))
	}
	if !filepath.IsAbs(l.HooksDir) {
		return nil, fmt.Errorf("agentproto: the hooks directory %q is not absolute", l.HooksDir)
	}
	for _, set := range [][]string{l.Command[1:], l.Protocol, l.Fresh, l.Model, l.YoloArgs, l.LaunchArgs} {
		if addedFolder(set) {
			return nil, ErrAddedFolder
		}
		if endsOptions(set) {
			return nil, ErrOptionsEnd
		}
	}
	for _, set := range [][]string{l.Command[1:], l.Protocol, l.Model, l.LaunchArgs} {
		if f := ownFlag(set); f != "" {
			return nil, &OwnFlagError{Flag: f}
		}
	}
	if len(l.Fresh) > 0 {
		if err := freshStart(l.Fresh, l.Conversation); err != nil {
			return nil, err
		}
	}
	if err := yoloRecipe(l.YoloArgs); err != nil {
		return nil, err
	}
	var argv []string
	argv = append(argv, l.Command...)
	argv = append(argv, claudeStreamArgs...)
	argv = append(argv, l.Protocol...)
	if len(l.Fresh) > 0 {
		argv = append(argv, l.Fresh...)
	} else {
		argv = append(argv, "--resume", l.Conversation)
	}
	argv = append(argv, l.Model...)
	switch {
	case l.Yolo && len(l.YoloArgs) > 0:
		argv = append(argv, l.YoloArgs...)
	case l.Member:
		// A crew member's chat takes the mode its settings give it.
	default:
		argv = append(argv, "--permission-mode", "default")
	}
	// What the chat adds comes before the terminal's arguments, each flag
	// in ONE word: a flag that takes a value gets it after its "=", which
	// the agent's parser reads as that one value (a list flag too), so no
	// word of the person's can become one of them, and none of them can
	// become the value of a last flag of the person's that wants one (that
	// flag then lacks its value, and the agent refuses to start).
	if !l.NoMCP {
		argv = append(argv, "--mcp-config="+filepath.Join(l.HooksDir, ClaudeProtocolMCP))
	}
	argv = append(argv, "--strict-mcp-config")
	if l.PermissionHost {
		settings := ClaudeProtocolSettings
		if l.Yolo {
			settings = ClaudeProtocolYoloSettings
		}
		if !l.NoMCP {
			// The prompt tool is Conductor's MCP server's: with the server's
			// MCP off, Claude Code itself denies what needs approval.
			argv = append(argv, "--permission-prompt-tool="+ClaudePermissionTool)
		}
		argv = append(argv, "--settings="+filepath.Join(l.HooksDir, settings))
	}
	argv = append(argv, l.LaunchArgs...)
	return argv, nil
}

// StaysInTerminal says whether a launch whose arguments hold arg (a flag,
// alone or with "=value") is one the chat of protocol name refuses, so
// that the session stays in its terminal: for Claude Code, an added folder
// or a flag the chat sets itself, judged by the same lists ClaudeArgs
// refuses by; for Codex, an added folder or any flag its app server takes
// no counterpart of (codexTakes, the list CodexArgs reads by); for an agent
// of the Agent Client Protocol, any word (ACPArgs takes none of the
// terminal's). A lone "--" keeps every chat's session in its terminal. A
// name Conductor does not speak: false.
func StaysInTerminal(name, arg string) bool {
	switch name {
	case ClaudeStreamJSON:
		return arg == optionsEnd || addedFolder([]string{arg}) || ownFlag([]string{arg}) != ""
	case ACPv1:
		return arg != ""
	case CodexAppServer:
		if addedFolder([]string{arg}) {
			return true
		}
		flag, _, _ := strings.Cut(arg, "=")
		if len(flag) > 2 && flag[0] == '-' && flag[1] != '-' {
			flag = flag[:2]
		}
		return strings.HasPrefix(flag, "-") && !slices.Contains(codexTakes, flag)
	}
	return false
}

// addedFolder reports whether args name an added folder: the flag alone
// (its folders follow) or with "=value".
func addedFolder(args []string) bool {
	for _, a := range args {
		if name, _, _ := strings.Cut(a, "="); name == addedFolderFlag {
			return true
		}
	}
	return false
}

// ownFlag is the first of args that is one of the driver's own flags: by
// its name (alone or with "=value"), or as a short flag within a cluster of
// them (shortOwnFlag).
func ownFlag(args []string) string {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		for _, f := range claudeOwnFlags {
			if name == f {
				return f
			}
		}
		if f := shortOwnFlag(a); f != "" {
			return f
		}
	}
	return ""
}

// Claude Code's documented short flags (its CLI reference): -p (--print),
// -r (--resume), -c (--continue), -n (--name), -v (--version), -w
// (--worktree). Of them -p, -r, -c and -w are the chat's own; -r, -n and -w
// take a value, which a cluster may carry attached ("-rID", "-nname").
const (
	claudeShortOwn   = "prcw"
	claudeShortValue = "rnw"
)

// shortOwnFlag is the chat's own short flag a short-flag argument holds:
// "-p" alone, or among others as "-cp" or "-pc", or carrying its value as
// "-rID". The letters after one that takes a value are that value, and a
// digit ends the flags (a negative number is no flag). "" for none, and for
// a long flag ("--…").
func shortOwnFlag(a string) string {
	if len(a) < 2 || a[0] != '-' || a[1] == '-' {
		return ""
	}
	for _, r := range a[1:] {
		switch {
		case strings.ContainsRune(claudeShortOwn, r):
			return "-" + string(r)
		case strings.ContainsRune(claudeShortValue, r), r >= '0' && r <= '9', r == '=':
			return ""
		}
	}
	return ""
}

// conversationShape says id can be resumed by an argument: 1 to 128 bytes
// of letters, digits and dashes, not starting with a dash.
func conversationShape(id string) bool {
	if id == "" || len(id) > 128 || id[0] == '-' {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// cutWords cuts s for an error's words.
func cutWords(s string) string {
	if len(s) > 40 {
		return strings.ToValidUTF8(s[:40], "") + "…"
	}
	return s
}
