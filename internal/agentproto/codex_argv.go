package agentproto

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rocksolidlabs/conductor/internal/catalog"
)

// codexAppServerArgs start Codex's app server on stdio: JSON-RPC 2.0 with
// the header left out, one message a line (its app-server page).
var codexAppServerArgs = []string{"app-server", "--listen", "stdio://"}

// CodexLaunch is what a chat's child of Codex is started from: the
// session's terminal launch, as the catalog and the launch gave it.
type CodexLaunch struct {
	// Command is the catalog's command (its program first).
	Command []string
	// Protocol is the catalog's protocol recipe's arguments, put after the
	// app server's own.
	Protocol []string
	// Conversation is the thread resumed: the terminal's conversation id.
	Conversation string
	// Model is the model flag the terminal was started with ("--model=x"),
	// none for the agent's own default.
	Model []string
	// Yolo says the terminal was a yolo launch, whose catalog arguments are
	// YoloArgs.
	Yolo     bool
	YoloArgs []string
	// LaunchArgs are the terminal's launch arguments (the person's own).
	LaunchArgs []string
	// StartArgs and ResumeArgs are the session recipe's (catalog.IDArg in
	// them as the recipe writes it): judged, never passed.
	StartArgs, ResumeArgs []string
	// MCP is Conductor's MCP server exactly as the terminal's launch
	// appended it (agents.MCPFor), none where it appended none.
	MCP []string
	// Dir is the session's folder, the thread's working directory.
	Dir string
}

// CodexResume is what the thread is resumed with: its id alone. The resume
// states no model, approval policy, sandbox, reviewer or folder: what a
// resume states is saved in the conversation, so the chat runs under what
// the conversation holds, as its terminal does.
type CodexResume struct {
	Thread string
}

// CodexArgWords is what a person reads when a session whose arguments hold
// flag, which a chat cannot carry, is asked to move to Chat.
func CodexArgWords(flag string) string {
	return "This session's arguments hold " + flag + ", which a chat cannot take; it stays in its terminal."
}

// CodexArgError is CodexArgs's refusal of an argument of the terminal's that
// the app server takes no counterpart of.
type CodexArgError struct{ Flag string }

func (e *CodexArgError) Error() string {
	return fmt.Sprintf("agentproto: %s is not an argument a chat of Codex can take", e.Flag)
}

// The values -a and -s take (the terminal's AskForApproval and SandboxMode,
// as strings).
var (
	codexApprovals = []string{"untrusted", "on-request", "never"}
	codexSandboxes = []string{"read-only", "workspace-write", "danger-full-access"}
)

// CodexArgs is the argv of a chat's child of Codex and what its thread is
// resumed with, never a shell string: the program, the app server on
// stdio, what the one validator (codexParse) passes of every source of the
// terminal's arguments, and Conductor's MCP server as the terminal's launch
// gave it (MCP), none where it gave none. Every source passes the validator:
// the command's own words after the program, the protocol recipe, the
// model flag, the yolo recipe, the launch's arguments, and the session
// recipe's start and resume arguments less the words that name the
// conversation. An argument the validator refuses (CodexArgError), an
// added folder (ErrAddedFolder), refuses the chat: the move asks this
// before it stops anything. The model, the approval policy, the sandbox and
// yolo are read and passed nowhere: the resume states the thread alone. The
// recipe's start and resume arguments are judged and not passed (the chat
// names its conversation by thread/resume), and the terminal way's notify,
// title and trust overrides are not passed.
func CodexArgs(l CodexLaunch) ([]string, CodexResume, error) {
	var res CodexResume
	if len(l.Command) == 0 || strings.TrimSpace(l.Command[0]) == "" {
		return nil, res, errors.New("agentproto: a chat's child needs the agent's command")
	}
	if !conversationShape(l.Conversation) {
		return nil, res, fmt.Errorf("agentproto: a chat's child resumes a thread, and %q is none", cutWords(l.Conversation))
	}
	res.Thread = l.Conversation
	sources := [][]string{l.Command[1:], l.Protocol, l.Model, l.YoloArgs, l.LaunchArgs, codexRecipeWords(l.StartArgs, false), codexRecipeWords(l.ResumeArgs, true)}
	for _, set := range sources {
		if addedFolder(set) {
			return nil, res, ErrAddedFolder
		}
	}
	passed := make([][]string, len(sources))
	for i, set := range sources {
		p, err := codexPassed(set)
		if err != nil {
			return nil, res, err
		}
		passed[i] = p
	}
	argv := []string{l.Command[0]}
	argv = append(argv, passed[0]...)
	argv = append(argv, codexAppServerArgs...)
	argv = append(argv, passed[1]...)
	argv = append(argv, passed[2]...)
	if l.Yolo {
		argv = append(argv, passed[3]...)
	}
	argv = append(argv, passed[4]...)
	argv = append(argv, l.MCP...)
	return argv, res, nil
}

// CodexTerminal is what a Codex terminal takes its conversation up again
// with, after its chat or after a chat that did not start.
type CodexTerminal struct {
	// Command is the catalog's command (its program first).
	Command []string
	// ResumeArgs are the session recipe's resume arguments, catalog.IDArg
	// in them as the recipe writes it.
	ResumeArgs []string
	// Conversation is the conversation taken up.
	Conversation string
	// LaunchArgs are the launch's own arguments (the person's), Model its
	// model flag.
	LaunchArgs, Model []string
	// Own are Conductor's own words as the launch appended them: the
	// terminal way's overrides and Conductor's MCP server.
	Own []string
}

// CodexTerminalArgv is the whole argv of a Codex terminal that takes its
// conversation up again, never a shell string: the program; then every
// source of words through the one validator (codexParse), each with the
// words that state asking, the sandbox or yolo (-a, -s, the bypass flag)
// left out: the command's own words after the program, the resume recipe's
// options, the launch's arguments and its model flag; the recipe's
// structure where the recipe puts it (its resume subcommand and the
// conversation's id); and Conductor's own words. Nothing of the yolo recipe
// and no trust override: the conversation's own saved settings stand. A
// word the validator refuses, in any source, refuses the terminal here too:
// a session launched with it never leaves its terminal (the move asks
// CodexArgs, which refuses the same words, before it stops anything).
func CodexTerminalArgv(t CodexTerminal) ([]string, error) {
	if len(t.Command) == 0 || strings.TrimSpace(t.Command[0]) == "" {
		return nil, errors.New("agentproto: a terminal needs the agent's command")
	}
	if t.Conversation == "" {
		return nil, errors.New("agentproto: a terminal takes up a conversation, and none is named")
	}
	var structure, options []string
	for i, a := range t.ResumeArgs {
		switch {
		case a == catalog.IDArg:
			structure = append(structure, t.Conversation)
		case i == 0 && a == "resume":
			structure = append(structure, a)
		default:
			options = append(options, a)
		}
	}
	sources := [][]string{t.Command[1:], options, t.LaunchArgs, t.Model}
	bare := make([][]string, len(sources))
	for i, set := range sources {
		b, err := codexBare(set)
		if err != nil {
			return nil, err
		}
		bare[i] = b
	}
	return slices.Concat([]string{t.Command[0]}, bare[0], structure, bare[1], bare[2], bare[3], t.Own), nil
}

// codexBare is args as a terminal takes them up again: every word the
// validator reads, as written, but those that state asking, the sandbox or
// yolo. Refused as the validator refuses, an added folder too.
func codexBare(args []string) ([]string, error) {
	if addedFolder(args) {
		return nil, ErrAddedFolder
	}
	parsed, err := codexParse(args)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range parsed {
		if a.kind != codexArgStates {
			out = append(out, a.words...)
		}
	}
	return out, nil
}

// codexRecipeWords are a session recipe's arguments less the words by which
// the terminal names its conversation: the id's placeholder, and, for a
// resume, the subcommand that comes first.
func codexRecipeWords(args []string, resume bool) []string {
	var out []string
	for i, a := range args {
		if a == catalog.IDArg || resume && i == 0 && a == "resume" {
			continue
		}
		out = append(out, a)
	}
	return out
}

// codexTakes are the flags the validator reads (each case of codexParse's
// switch): any other flag keeps a session in its terminal
// (StaysInTerminal). -c and --config are read by their key.
var codexTakes = []string{"-c", "--config", "--strict-config", "-m", "--model", "-s", "--sandbox", "-a", "--ask-for-approval", "--dangerously-bypass-approvals-and-sandbox", "--yolo", "--no-alt-screen", "--no-daemon"}

// codexPassedKeys are the configuration keys a chat's child is handed as
// the terminal's launch gave them, besides every key under tui (how the
// terminal draws): the model's own settings. None of them chooses asking,
// the sandbox, trust, the reviewer, or which tools, apps, plugins, hooks,
// agents or skills load. Any other key keeps the session in its terminal.
var codexPassedKeys = []string{"model", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity", "hide_agent_reasoning", "show_raw_agent_reasoning"}

// codexPassedKey says the override kv (key=value) sets a key of
// codexPassedKeys, or tui or a key under it, read as Codex reads it: the
// key is what comes before the first "=", its spaces at the ends taken
// off, and its path is split at every "." with nothing unquoted.
func codexPassedKey(kv string) bool {
	k, _, ok := strings.Cut(kv, "=")
	if !ok {
		return false
	}
	k = strings.TrimSpace(k)
	return contains(codexPassedKeys, k) || k == "tui" || strings.HasPrefix(k, "tui.")
}

// How the validator reads an argument.
const (
	// codexArgPass is handed to the chat's child as written.
	codexArgPass = iota
	// codexArgRead is read and handed nowhere: how the terminal draws, which
	// server it talks to, the model it starts with.
	codexArgRead
	// codexArgStates states asking, the sandbox or yolo: read and handed
	// nowhere, and left out when the terminal takes the conversation up
	// again (CodexTerminalArgv).
	codexArgStates
)

// codexArg is one argument as the validator read it, with its value.
type codexArg struct {
	words []string
	kind  int
}

// codexPassed is what codexParse hands to a chat's child of args.
func codexPassed(args []string) ([]string, error) {
	parsed, err := codexParse(args)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range parsed {
		if a.kind == codexArgPass {
			out = append(out, a.words...)
		}
	}
	return out, nil
}

// codexParse is the one validator of a Codex launch's arguments, an
// allowlist: -c and --config of a key codexPassedKey takes, and
// --strict-config, are passed; -m and --model, --no-alt-screen and
// --no-daemon are read; -a, -s and the bypass flag (--yolo too) state.
// Refused (CodexArgError): every other flag, a key not on the list, a
// value missing, one that starts with a dash or one -a or -s does not
// take, and a word that is no flag's value (a prompt, a subcommand).
func codexParse(args []string) ([]codexArg, error) {
	var out []codexArg
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, attached := strings.Cut(a, "=")
		// A short flag carries its value attached, with "=" or without:
		// -mo3, -m=o3, -cx=y.
		if len(a) > 2 && a[0] == '-' && a[1] != '-' {
			name, value, attached = a[:2], strings.TrimPrefix(a[2:], "="), true
		}
		next := func() (string, bool) {
			if attached {
				return value, value != "" && !strings.HasPrefix(value, "-")
			}
			if i+1 < len(args) {
				i++
				return args[i], args[i] != "" && !strings.HasPrefix(args[i], "-")
			}
			return "", false
		}
		start := i
		words := func() []string { return slices.Clone(args[start : i+1]) }
		switch name {
		case "-c", "--config":
			v, ok := next()
			if !ok {
				return nil, &CodexArgError{Flag: name}
			}
			if !codexPassedKey(v) {
				k, _, _ := strings.Cut(v, "=")
				return nil, &CodexArgError{Flag: name + " " + cutWords(strings.TrimSpace(k))}
			}
			out = append(out, codexArg{words: words(), kind: codexArgPass})
		case "--strict-config":
			if attached {
				return nil, &CodexArgError{Flag: name}
			}
			out = append(out, codexArg{words: words(), kind: codexArgPass})
		case "-m", "--model":
			if _, ok := next(); !ok {
				return nil, &CodexArgError{Flag: name}
			}
			out = append(out, codexArg{words: words(), kind: codexArgRead})
		case "-s", "--sandbox":
			if v, ok := next(); !ok || !contains(codexSandboxes, v) {
				return nil, &CodexArgError{Flag: name}
			}
			out = append(out, codexArg{words: words(), kind: codexArgStates})
		case "-a", "--ask-for-approval":
			if v, ok := next(); !ok || !contains(codexApprovals, v) {
				return nil, &CodexArgError{Flag: name}
			}
			out = append(out, codexArg{words: words(), kind: codexArgStates})
		case "--dangerously-bypass-approvals-and-sandbox", "--yolo":
			if attached {
				return nil, &CodexArgError{Flag: name}
			}
			out = append(out, codexArg{words: words(), kind: codexArgStates})
		case "--no-alt-screen", "--no-daemon":
			// How the terminal draws, or which server it talks to: nothing
			// of a chat's.
			if attached {
				return nil, &CodexArgError{Flag: name}
			}
			out = append(out, codexArg{words: words(), kind: codexArgRead})
		default:
			if strings.HasPrefix(a, "-") {
				return nil, &CodexArgError{Flag: name}
			}
			return nil, &CodexArgError{Flag: cutWords(a)}
		}
	}
	return out, nil
}

func contains(set []string, v string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}
