package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/agentproto"
	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// chatLaunch is what a server session's terminal launch leaves for the start
// of its chat's child, the protocol way (docs/plans/chat-or-terminal.md,
// designs 2 and 4): the Runtime and the folder the terminal started on, the
// agent's catalog entry as the terminal took it, the launch's own arguments,
// its model flag and its yolo choice, and the terminal's environment made a
// chat's. Kept in memory while the session is listed, gone with it; never
// recorded, logged or put on the wire.
type chatLaunch struct {
	where  ext.Where
	agent  catalog.Agent
	yolo   bool
	model  []string
	args   []string
	env    []string
	folder *session.Folder
	ref    ext.ProcessRef
	// mcp is Conductor's MCP server exactly as the launch appended it
	// (agents.MCPFor), none where it appended none: a Codex chat's child
	// is handed it as it was.
	mcp []string
	// What a move back to the terminal starts it again with
	// (terminalStart): the launch's arguments after the command and the
	// conversation's (the user's, the model's, yolo's, the hooks', the MCP
	// server's), the terminal's own environment, and its size at launch
	// (the session's own size is the one a move starts it at). termBare is
	// the same for Codex less what states asking, the sandbox, yolo or
	// trust (bareTail); termBareErr says the launch's arguments are none a
	// Codex chat takes.
	termTail    []string
	termBare    []string
	termBareErr error
	termEnv     []string
	cols, rows  uint16
	// gate holds that the agent's probed version qualified for a chat once:
	// a later start of this session's child (a restart's, a move's again)
	// reuses it, and the initialize answer's shape check, with its version,
	// still guards every start.
	gate *chatGate
}

// chatGate is a session's version check, made once.
type chatGate struct{ qualified atomic.Bool }

// Where a chat's child's start is told apart.
var (
	// errNoChat refuses a chat for a session whose launch left none: an
	// agent with no protocol, a hosted session, one launched before.
	errNoChat = errors.New("this session's agent has no chat")
	// errNoPipes refuses a chat on a Runtime that cannot start one.
	errNoPipes = errors.New("this session's Runtime cannot start a chat")
	// errNoConversation refuses a chat with no conversation to resume.
	errNoConversation = errors.New("this session has no conversation to resume yet")
)

// restartedInputWords is the notice of a chat's child started again because what
// Conductor wrote into it reached its bound (agentproto.MaxClaudeInput).
const restartedInputWords = "The agent was started again on the same conversation: its input reached its bound."

// chatEnv is a terminal's environment as a chat's child takes it: its
// TERM and COLORTERM taken out (pty.BuildEnv always sets them), NO_COLOR=1
// and CONDUCTOR_PROTOCOL=1 set; nothing else added, no vendor credential
// among it.
func chatEnv(env []string) []string {
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "TERM", "COLORTERM", "NO_COLOR", "CONDUCTOR_PROTOCOL":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "NO_COLOR=1", "CONDUCTOR_PROTOCOL=1")
}

// keepChatLaunch keeps what a session's chat's child starts from, for an
// agent whose catalog entry declares a protocol Conductor speaks;
// qualified, for a crew member launched to run as a chat, says its
// launch's check qualified the agent's version, which is its chat's gate
// from then on: the move never probes again.
func (s *Server) keepChatLaunch(id string, l chatLaunch, qualified bool) {
	if l.agent.Protocol.Off() || agentproto.Check(l.agent.Protocol) != nil {
		return
	}
	if l.yolo && l.agent.Yolo != nil && len(l.agent.Yolo.Env) > 0 {
		// A chat's child takes none of a yolo launch's variables: they
		// stay with the terminal.
		l.env = slices.DeleteFunc(l.env, func(kv string) bool {
			k, _, _ := strings.Cut(kv, "=")
			_, yolo := l.agent.Yolo.Env[k]
			return yolo
		})
	}
	if name := l.agent.Protocol.Name; name != agentproto.ClaudeStreamJSON {
		// Only Claude Code's program calls Conductor's permission tool:
		// another protocol's child is marked by its protocol's name, which
		// silences the terminal way's hooks and lists no permission tool.
		for i, kv := range l.env {
			if kv == "CONDUCTOR_PROTOCOL=1" {
				l.env[i] = "CONDUCTOR_PROTOCOL=" + name
			}
		}
	}
	l.gate = &chatGate{}
	l.gate.qualified.Store(qualified)
	s.chatLaunches.Store(id, &l)
}

// forgetChatLaunch lets a removed session's go.
func (s *Server) forgetChatLaunch(id string) { s.chatLaunches.Delete(id) }

// chatStart is the start of a chat's child for the server session local:
// the piece the move between ways (row 5's SwapWay) calls, and the tests'
// way in until then (sessiontest.EnterProtocol). Its first start checks the
// agent's probed version against its driver's (agentproto.ErrNotQualified,
// the session staying in its terminal), and every later one, a restart's
// too, reuses that answer; each builds
// the child's argv of design 4 (agentproto.ClaudeArgs) on the conversation
// it is given, and starts it through the session's own Runtime's
// StartPipes, in the terminal's folder, with the terminal's environment
// made a chat's (chatEnv), under the start's context alone. The driver's
// restart past its input's bound is the session's RestartProtocol.
func (s *Server) chatStart(local *session.Local) (session.ProtocolStart, error) {
	return s.chatStartWith(local, chatArgv)
}

// chatStartWith is chatStart with the child's argv built by argvFor: a
// person's chat's (chatArgv) or a crew member's (memberChatArgv).
func (s *Server) chatStartWith(local *session.Local, argvFor func(l *chatLaunch, conversation, hooks string, mcp bool) ([]string, agentproto.CodexResume, error)) (session.ProtocolStart, error) {
	v, ok := s.chatLaunches.Load(local.Info().ID)
	if !ok {
		return nil, errNoChat
	}
	l := v.(*chatLaunch)
	rt, ok := s.runtimeAt(l.where)
	if !ok {
		return nil, errNoPipes
	}
	ps, ok := rt.(ext.PipeStarter)
	if !ok {
		return nil, errNoPipes
	}
	name := l.agent.Protocol.Name
	switch name {
	case agentproto.ClaudeStreamJSON, agentproto.CodexAppServer, agentproto.ACPv1:
	default:
		return nil, errNoChat
	}
	hooks := agents.HooksDir(s.cfg.DataDir)
	mcp := s.cfg.MCP()
	initWait, maxInput := s.chatInitWait, s.chatMaxInput
	return func(ctx context.Context, conversation string) (session.Child, session.Protocol, error) {
		if conversation == "" {
			return nil, nil, errNoConversation
		}
		if !l.gate.qualified.Load() {
			// The probe answers within its own short wait, and a slow one
			// answers none: asked once per session, so that a running
			// chat's restart never meets it.
			version := ""
			if id := s.identityNow(ctx)(l.agent); id != nil && id.Identified {
				version = id.Version
			}
			if !agentproto.Qualified(name, version) {
				return nil, nil, fmt.Errorf("%w (version %q)", agentproto.NotQualifiedFor(name), version)
			}
			l.gate.qualified.Store(true)
		}
		argv, resume, err := argvFor(l, conversation, hooks, mcp)
		if err != nil {
			return nil, nil, err
		}
		dirFile, err := l.folder.Dir()
		if err != nil {
			return nil, nil, fmt.Errorf("the session's folder: %w", err)
		}
		pipes, err := ps.StartPipes(ctx, ext.PipeSpec{Argv: argv, Dir: l.folder.Path(), DirFile: dirFile, Env: slices.Clone(l.env), Ref: l.ref})
		dirFile.Close()
		if err != nil {
			s.log.Warn("a chat's child did not start", "session", local.Info().ID, "agent", l.agent.ID, "err", err)
			return nil, nil, fmt.Errorf("%w (its Runtime did not start it)", agentproto.NotStartedFor(name))
		}
		if name == agentproto.CodexAppServer {
			// The resume's answer must name the session's folder, and a
			// conversation that never asks is taken by a yolo launch alone.
			return session.PipesChild(pipes), agentproto.NewCodex(pipes.Stdin(), pipes.Stdout(), agentproto.CodexOptions{Resume: resume, Folder: l.folder.Path(), Yolo: l.yolo, InitWait: initWait}), nil
		}
		if name == agentproto.ACPv1 {
			// The terminal's session taken up through the protocol, in the
			// session's folder.
			return session.PipesChild(pipes), agentproto.NewACP(pipes.Stdin(), pipes.Stdout(), agentproto.ACPOptions{
				Session: conversation, Cwd: l.folder.Path(), InitWait: initWait,
				RawInputKeys: agentproto.ACPRawInputKeys(l.agent.Adapter), YoloLeft: l.yolo,
			}), nil
		}
		driver := agentproto.NewClaude(pipes.Stdin(), pipes.Stdout(), agentproto.ClaudeOptions{
			Restart:  func() { _ = local.RestartProtocol("restarted", restartedInputWords) },
			InitWait: initWait,
			MaxInput: maxInput,
		})
		return session.PipesChild(pipes), driver, nil
	}, nil
}

// chatArgv is the argv of l's chat's child on conversation (design 4),
// with the hooks directory and whether the server's MCP is on, and, for
// Codex, what its thread is resumed with.
func chatArgv(l *chatLaunch, conversation, hooks string, mcp bool) ([]string, agentproto.CodexResume, error) {
	if l.agent.Protocol.Name == agentproto.ACPv1 {
		// The agent's own start of its ACP server, nothing of the
		// terminal's: its session is taken up through the protocol.
		argv, err := agentproto.ACPArgs(agentproto.ACPLaunch{
			Command: l.agent.Command, Protocol: l.agent.Protocol.Args, Conversation: conversation, Model: l.model, LaunchArgs: l.args,
		})
		return argv, agentproto.CodexResume{}, err
	}
	if l.agent.Protocol.Name == agentproto.CodexAppServer {
		// Every source of the terminal's arguments through the one
		// validator, the session recipe's among them; Conductor's MCP
		// server exactly as the terminal's launch appended it, none where
		// it appended none.
		var start, resume []string
		if l.agent.Session != nil {
			start, resume = l.agent.Session.StartArgs, l.agent.Session.ResumeArgs
		}
		return agentproto.CodexArgs(agentproto.CodexLaunch{
			Command: l.agent.Command, Protocol: l.agent.Protocol.Args, Conversation: conversation,
			Model: l.model, Yolo: l.yolo, YoloArgs: recipeYolo(l.agent), LaunchArgs: l.args, StartArgs: start, ResumeArgs: resume,
			MCP: slices.Clone(l.mcp), Dir: l.folder.Path(),
		})
	}
	argv, err := agentproto.ClaudeArgs(agentproto.ClaudeLaunch{
		Command: l.agent.Command, Protocol: l.agent.Protocol.Args, Conversation: conversation,
		// The recipe's yolo arguments are read whatever the launch's yolo
		// (agentproto's yoloRecipe), and passed for a yolo launch alone.
		Model: l.model, Yolo: l.yolo, YoloArgs: recipeYolo(l.agent), LaunchArgs: l.args, HooksDir: hooks, NoMCP: !mcp,
		// Conductor answers its permission prompts, its floor the one
		// --settings (design 7).
		PermissionHost: true,
	})
	return argv, agentproto.CodexResume{}, err
}

// bareTail is what a Codex session's terminal takes the conversation up
// again with, after its chat or after a chat that did not start: the
// launch's own arguments less what states asking, the sandbox or yolo
// (agentproto.CodexTerminalArgs), its model flag, the terminal way's own
// overrides and Conductor's MCP server; never the yolo recipe or the trust
// override. The conversation's own saved settings stand. nil for an agent
// of another protocol, whose move back takes termTail.
func bareTail(a catalog.Agent, args, model, extra, mcp []string) ([]string, error) {
	if a.Protocol.Off() || a.Protocol.Name != agentproto.CodexAppServer {
		return nil, nil
	}
	own, err := agentproto.CodexTerminalArgs(args)
	if err != nil {
		return nil, err
	}
	return slices.Concat(own, model, extra, mcp), nil
}

// recipeYolo is the catalog's yolo arguments of a, nil for none: what
// agentproto.ClaudeArgs reads for every launch of a chat, and adds for a
// yolo one alone.
func recipeYolo(a catalog.Agent) []string {
	if a.Yolo == nil {
		return nil
	}
	return slices.Clone(a.Yolo.Args)
}

// chatArgsCheck is the refusal the chat's child's argv would meet for l's
// arguments, asked before a move stops anything: the argv is built as the
// start builds it, on a conversation that only has the shape of one.
func (s *Server) chatArgsCheck(l *chatLaunch) error {
	_, _, err := chatArgv(l, "00000000-0000-4000-8000-000000000000", agents.HooksDir(s.cfg.DataDir), s.cfg.MCP())
	return err
}
