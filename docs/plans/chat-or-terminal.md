# Chat or terminal: a second way to run an agent's session (issue #1088)

Status: planned 2026-11-24. A maintainer answered the one decision this
plan asks that day (Decision before any builder): Claude Code's
interface, with any sign-in the program already has. Step 1 (rows 1 to
7) is in work; nothing of it is built yet. Its rows (The rows) are units
of work, grouped into pull requests as `AGENTS.md` (Working an issue)
says, with the boundaries kept apart. Codex and each Agent Client
Protocol agent wait for an answer of their own (rows 10 and 11). The
rest of what the plan chooses is a table of defaults a maintainer may
overturn (Defaults this plan is written to). Row 12, planned 2026-11-27
(#1169), lets the operator's own typed line in a chat use the agent's
`@file` and `/command`, and every other message stay as written (I19).

Written against `main` at `0a60d09f` after reading `internal/session`
(`local.go`, `submit.go`, `attention.go`, `answeras.go`, `chat.go`,
`info.go`, `agentsession.go`, `runtime.go`, `activity.go`), `ext/runtime.go`
and `ext/local`, `internal/api` (`sessions.go`, `resume.go`,
`attention.go`, `ws_viewer.go`, `ws_host.go`, `runs.go`, `router.go`,
`output_guard.go`, `output_index.go`, `inbox.go`, `exthost.go`,
`catalog.go`, `dispatch_plans.go`, `extruntime.go`, `extensions.go`,
`compare_doors.go`, `guide.go`, `publish.go`, `server.go`),
`internal/signal` (`hosted.go`, `hub.go`), `internal/hostagent`
(`agent.go`, `peer.go`, `uplink.go`), `internal/proto` (`frame.go`,
`control.go`, `hostmsg.go`), `internal/catalog`, `internal/agents`
(`claude.go`, `codex.go`, `usage*.go`, `registry.go`, `assets.go`),
`internal/cli` (`mcp.go`, `crew.go`, `notify.go`), `internal/notify`,
`internal/crew` (`run.go`, `task.go`, `handoff.go`, `decisions.go`,
`firstmessage.go`, `messages.go`, `runtime.go`), `internal/crew/ledger`,
`internal/journal`, `internal/history/kinds.go`, the app's session page
and its pieces (`web/app/pages/sessions/[id].vue`,
`components/TerminalView.vue`, `ChatThread.vue`, `ChatComposer.vue`,
`QuickReplyBar.vue`, `utils/transport/`, `utils/protocol.ts`,
`utils/attention.ts`, `utils/inspector.ts`, `utils/runOrigin.ts`), the
browser tests' fixtures (`web/e2e/stub-agent.sh`, `server.ts`,
`conductor.e2e.json`), and the plans this one meets:
`docs/plans/agent-harness.md`, `runtime.md`, `decisions.md`,
`decide-grant.md`, `history.md`, `sync-seams.md`, `host-connection.md`,
`capacity.md`. The agents' technical facts were read in their authors'
public documentation on 2026-11-24 and are cited by address.

The names follow the railroad: Conductor is the application; Yardmaster
the agent harness, which runs a crew with tasks as its managed run;
Dispatch the ticketing; Brakeman the sidekick agent; Switchman the task
router. A session's **way** is how Conductor runs its agent: the
**terminal way** is today's (the agent's own terminal program in a PTY);
the **protocol way** is the agent's own documented non-interactive
interface, a child with pipes. In the app the two are **Terminal** and
**Chat**; the people's chat beside a session, which the app calls Chat
today, is called **People** (its labels and its palette row only; the
wire's and the code's names, `chat`, stay). In code, a protocol
session's typed entries are its **transcript**.

**The terminal is the door.** Every session starts in its terminal, as
today: a launch, a resume, a crew's member. There the agent's own
program asks its own trust question and loads what it loads. A chat is
entered only by a move from the terminal (I21). Conductor asks no trust
question and keeps no trust.

## What a person sees when it is done

A person opens a Claude Code session as today. It runs in its terminal.

Every session's header has a switch: **Chat | Terminal**. Pressing Chat
turns the session into a chat when the agent's turn ends; before the
agent's first reply, at once, to a fresh chat, where its terminal shows
the agent's own prompt and nothing was typed into it. A session launched
as Chat opens in Chat: its agent starts in its terminal, under the chat
drawn starting, and once its own program draws its prompt the session
moves to a fresh chat by itself; the task typed at the launch is its
first message. It is the same session: same link, same people, same
history.

The chat is quiet. It shows what the person wrote and what the agent
wrote. Each turn's work is one line, "12 steps", that opens to the
steps. A changed file is one line that opens to its diff. Below is a box
to write in. While the agent works there is a Stop button; it stops the
turn, not the session.

When the agent asks for approval, the chat asks a plain question: "Run a
command?" with the command on one line, and two buttons, **Allow once**
and **Deny**. Only the person who runs the server can answer. It waits
until they answer.

The first time a person presses Chat, a note says the agent's own
terms decide how this mode may be used and counted, and that in Chat the
agent has Conductor's tools only.

Pressing Terminal moves the session back. In a terminal session, the
agent and its terminal work as today; its messages are still typed into
it. Every session's side rail now has one **People** item, where the
people's chat and who is here sit together.

## What exists today that this builds on

- **One session type.** `*session.Local` (`internal/session/local.go:203`,
  `NewLocal` at `:560`) is the session the server and `conductor host`
  run; the registry holds it as `session.Driver` (`info.go:177`), five
  methods. `internal/api` asserts `*session.Local` at 35 sites, the crew
  engine holds it directly (`crew.Launcher`, `internal/crew/run.go:39`;
  the lookup passed to `NewEngine`, `run.go:949`), and `Uplink.Publish`
  takes it (`internal/hostagent/uplink.go:205`). `Local` drives a
  `session.Process` (`local.go:28`: a reader, a writer, `Resize`, `Done`,
  `Exit`, `Stop`), which `session.RuntimeProcess` adapts from a Runtime's
  terminal (`runtime.go:16`). `NewLocal` always builds the screen
  watchers and starts the output pump (`local.go:619-660`, `pump` at
  `:664`).
- **The core a second way reuses.** Attention and its setters
  (`TrySetAttentionTurn` `local.go:1914`, `TryAskID` `:1968`,
  `TryAskDecision` `:1988`, `WithdrawQuestion` `:1955`), the sources
  that report a turn (`ReportsTurn`, `attention.go:65`), the activity
  log (`Record` `local.go:829`; 200 kept, 50 replayed, `activity.go:63,68`),
  the agent's own conversation id (`ReportAgentSession`,
  `agentsession.go:79`), the claim of a question (one question, one
  winner: `docs/protocol.md`, Answering a question), the people's chat
  and its bounded ring (`chatRing`, `chat.go:356`), links, roles
  (`view`, `control`; `ErrReadOnly` `info.go:194`) and the attach
  sequence (`AttachWith`, `local.go:2941`). A session shows one question
  at a time: the shown one, the agent's own kept aside, and the one a
  held turn holds over; another of the agent's questions replaces the
  one shown (`Ask`, `local.go:1939`).
- **The line path.** `Local.Submit` (`submit.go:426`) is the one way
  Conductor types into a session: role, length, one at a time, the
  question and decision rules, then a bracketed paste, a 250 ms pause
  and an Enter, with screen checks between. A viewer's submit runs under
  a 10 s bound (`submitTimeout`, `internal/api/ws_viewer.go:248`) with
  the connection's read loop waiting for it (`heldTyping.typeIn`,
  `:303`).
- **How a session starts.** `createLocalSession` (`internal/api/sessions.go:193`):
  the catalog entry, the folder through `openCwd` (`:669`) and
  `resolveCwd` (`:726`), the argv as an array (the session recipe's
  `StartArgs` or `ResumeArgs`, `:296-326`), the environment (`pty.Inject`
  and the launch's own `CONDUCTOR_AGENT`, `:405-414`), the agent token,
  then `rt.StartTerminal` (`:472`) and `session.NewLocal(info,
  session.RuntimeProcess(term), opts)` (`:555`). One live session per
  agent conversation: `takeConversation` (`internal/api/resume.go:123`).
  Claude Code's own trust question is a startup question on the
  terminal's screen (`defaults.go:121-123`), which a person answers and
  a managed run holds at (`run.go:3097`).
- **The Runtime.** `ext.Runtime` (`ext/runtime.go:46-92`) starts a
  session only as a terminal (`StartTerminal`); `Run` and `Serve` give
  no stdin and no stream to read. A registered Runtime is offered
  managed runs alone (`ext/runtime.go:17-20`), always behind the
  server's guard (`guardRuntime`, `internal/api/extruntime.go:107`, which
  declares `ext.Runtime`'s methods only; its `StartTerminal` recovers a
  panic, quiets the error and wraps the terminal, `:137`, `:340`), and
  the engine chooses a run's Runtime once (`runtimeFor`,
  `internal/crew/runtime.go:54`). `ext/local/boundary_test.go` fails a
  process started outside the runners (`internal/pty`, `internal/proc`)
  or a runner used outside `ext/local`.
- **Structured reads already shipped.** The usage readers run Claude
  Code's `-p ... --output-format stream-json --verbose`
  (`internal/agents/usage_claude.go:40`) and Codex's `app-server
  --listen stdio://` (`usage_codex.go:23`) as bounded one-shot reads,
  each under a version gate (`claudeUsageQualified`, `codexUsageQualified`).
- **Conductor's MCP server.** `conductor mcp` (`internal/cli/mcp.go:25-31`)
  is registered with Claude Code by `--mcp-config` (`internal/agents/claude.go:85,127`,
  server name `conductor`) and with Codex by `-c mcp_servers.conductor.*`
  (`codex.go:148`). It reaches the server with the session's agent token
  through a client whose requests end at 60 s (`crewClientFromEnv`,
  `internal/cli/crew.go:67-68`). It reads one line at a time and answers
  each call before reading the next; a notification is dropped
  (`mcpServer.serve`, `mcp.go:161`, "nothing to answer" at `:175`). Its
  tools are listed from the guide's table (`api.Operations`,
  `internal/api/guide.go:192`), and a comparison lane reaches only the
  routes `compareDoors` lists (`internal/api/compare_doors.go`,
  `laneServes` at `:149`).
- **Conductor's own hooks in the person's settings.** Settings'
  integration merges the terminal way's hook list into the person's
  `~/.claude/settings.json` (`claudeSteps`, `internal/agents/claude.go:88`),
  so those hooks run wherever that file is read, and report through
  `conductor notify` with the session's `CONDUCTOR_*` environment.
- **The catalog.** `catalog.Agent` (`internal/catalog/catalog.go:23`),
  validated by `validate` (`:336`), with its session recipe
  (`SessionRecipe`, `:126`; Claude Code's `--session-id {id}` and
  `--resume {id}`, `defaults.go:132`). A ticket's approved agent is
  digested by `agentSelection` (`internal/api/dispatch_plans.go:330`).
  The app reads the catalog as `AgentInfo` (`composables/useSessions.ts:143`).
- **The wire.** Frame types 0x01 to 0x0A and 0x10 (`internal/proto/frame.go:19-29`);
  `DecodeRelay` takes a fixed list of inner types, and a server that
  meets another closes the host's connection (`frame.go:171`,
  `internal/api/ws_host.go:268-278`). The relay's guard for a viewer
  whose role is not control is a deny list (`internal/signal/hosted.go:1884-1903`).
  A server tells a host what it takes through words in `proto.Registered`
  (`hostmsg.go`: `Decisions`, `SessionInfo`, `AgentSessions`,
  `ActivitySeq`, `Renews`), each absent from an older server. A server's
  own session published to a switchyard is served there by the same
  peer code a host uses (`Uplink.Publish` builds the host's `agent`
  around the server's `Local`; `peer.handle`, `peer.go:334`).
- **The copied-output check.** `outputArrived` feeds a session's output
  to the index as the source `ring:<id>`, keeping `ScrollbackBytes` of
  it (`internal/api/output_guard.go:151`).
- **The app.** The session page's one connection belongs to the
  terminal component (`components/TerminalView.vue:656-659`): there is
  no connection without an xterm. `TerminalView` is also mounted by the
  join page (`pages/join/[token].vue`), a run's join grid
  (`components/JoinCrewGrid.vue`), the yard, the roundhouse and the
  paste page. The rail already has a **People** item, the roster of who
  is here, beside **Chat**, the people's chat (`utils/inspector.ts:45-56`);
  the chat's panel already shows who is here (`ChatPanel.vue`). A
  private set in `utils/runOrigin.ts` (`HIDDEN`, `:45`) marks the
  characters a person cannot see.

## The rules it keeps

- **The terminal way is not degraded.** A terminal session's frames,
  attention, submissions and records, and the terminal's own components
  and DOM marks, are `main`'s. What every session's page gains is named:
  one People item on the rail, and the header's switch on a session of
  an agent that has a protocol; the existing tests that change for them
  are listed in row 7 (CONTRIBUTING.md, The open-core rules, 2).
- **Stop, inspect, revoke, export and required approvals stay free.**
  Stop session, Stop (the turn) and the permission question are in the
  free build; no permission request is ever answered allow by a timer or
  a default of the vendor's (The open-core rules, 4).
- **Commands are argv arrays.** Every child is started from an argv
  array, never a shell string.
- **Folders.** A protocol session's working directory is its terminal's,
  which went through `openCwd` and `resolveCwd` as every launch's does;
  the floor of the permission path reads the server's deny list
  (`session.DenyList`).
- **Stdlib first, with one stated exception.** No new Go dependency. The
  agents' streams are decoded leniently (unknown fields and variants
  ignored), because their authors say so: the Agent Client Protocol's
  v2 migration guide ("Receivers MUST ignore unknown fields",
  https://agentclientprotocol.com/protocol/v2/migration.md), Claude
  Code's TypeScript reference on its capabilities ("It is an open set:
  ignore values you don't recognize",
  https://code.claude.com/docs/en/agent-sdk/typescript.md), and Codex's
  schema "specific to the Codex version you ran"
  (https://learn.chatgpt.com/docs/app-server.md). Conductor's own
  frames and routes keep `DisallowUnknownFields`.
- **Protocol changes touch three places together**, each new frame and
  message with its bound and its test: `internal/proto`,
  `web/app/utils/protocol.ts`, `docs/protocol.md`.
- **Per-connection bounds stay**, and a child's stream gets its own:
  a line bound, a queue bound, a bound of requests in flight.
- **Execution behind one seam.** Every child of a session starts through
  an `ext.Runtime` (`docs/plans/runtime.md`, Why and what happens); the
  pipes start is an optional method of a Runtime (design 2), and a run
  is never moved out of the Runtime it was given.
- **Windows and WSL.** The child runs where the server runs and talks
  over its pipes: nothing crosses a network, and nobody configures one.
- **Few words for people.** Every new string a person reads is one short
  plain sentence; counts of tokens, timings and ids stay off the chat's
  surface.

## The design

### 1. One session, two ways

`*session.Local` stays the one session type: 35 sites in
`internal/api`, the engine and the uplink hold it, and a second type
would need a third arm at each. It gains a second way of being run; the
terminal way's code is not moved behind an interface in this plan.

A protocol session's `Local` holds, instead of a `Process`:

- a **child** (`session.Child`): `Done() <-chan struct{}`, `Exit()
  pty.ExitStatus`, `Stop(ctx, grace) error`. Its `Stop` closes the
  agent's input first (which cancels a waiting permission prompt:
  https://code.claude.com/docs/en/headless.md, Stop a run with SIGTERM),
  waits `grace`, then ends the process group as a terminal's `Stop`
  does. `session.PipesChild(ext.Pipes)` adapts the Runtime's pipes
  (design 2).
- a **protocol driver** (`session.Protocol`), the small interface this
  plan adds. Its methods and their exact meaning:

```go
// Protocol is a protocol way's driver: one agent's documented
// structured interface over the child's pipes. The session calls it;
// it calls the session back only through ProtocolEvents, in the order
// the agent's output gave them.
type Protocol interface {
	// Name is the protocol's name from the catalog's closed set
	// ("claude-stream-json", later "codex-app-server", "acp-v1").
	Name() string
	// Verbatim says whether the protocol has a documented mark that the
	// agent takes a message's text as written (no @path expanded, no
	// /command run). Constant for the driver.
	Verbatim() bool
	// Begin writes the protocol's initialize request and returns nil once
	// the agent has answered it and its answer passed the driver's shape
	// check, or the error that says why not. It returns by ctx's end at
	// the latest. It never waits for anything the agent writes only once
	// a first message has arrived.
	Begin(ctx context.Context) error
	// Send writes one message as a new user turn, with the protocol's
	// as-written mark where Verbatim is true, on every message but the
	// operator's own typed line (m.Expand, I19), and returns once its bytes
	// are written to the agent's input, or the write failed. A written
	// message is not a taken one: the agent's acknowledgement arrives as
	// ProtocolEvents.Accepted with m.Ref.
	Send(ctx context.Context, m Message) error
	// Interrupt asks the agent to end the turn it runs and keep the
	// conversation. It returns once the ask is written; the turn's end
	// arrives as ProtocolEvents.TurnEnded with outcome "interrupted".
	// ErrNoInterrupt says the agent offers none (design 4): the session
	// then ends the child and resumes the same conversation.
	Interrupt(ctx context.Context) error
	// Read reads the agent's output until it ends or ctx ends, and hands
	// each event to e in order. It returns io.EOF at the output's end. A
	// line past MaxProtocolLine is skipped to its end with a Notice; a
	// line that is not the protocol's at all returns an error (the
	// session then ends the child: design 13). Read never waits on a
	// person: a request it meets is handed over and Read reads on.
	Read(ctx context.Context, e ProtocolEvents) error
	// Reply writes the session's verdict on an in-stream request (Codex,
	// the Agent Client Protocol) under the request's own id, or the
	// protocol's own cancel of it for a withdrawal. Called at most once
	// per request, on a goroutine of the session's.
	Reply(ctx context.Context, ref string, v Verdict) error
	// CloseInput ends the agent's input. Nothing is written after it.
	CloseInput() error
}
```

and the session's side, implemented by `Local` (an unexported adapter,
so no caller outside the driver reaches it):

```go
// ProtocolEvents is what a driver tells the session. Each call returns
// once the session has applied it (state first, viewers after: I6), and
// none waits on a person.
type ProtocolEvents interface {
	Conversation(id string)                    // the agent's own conversation id, as its stream names it
	Accepted(ref string)                       // the agent took the message Send wrote under ref
	TurnStarted(agentTurn string)              // a turn began ("" when the agent names none)
	Text(ref string, delta string, final bool) // the agent's words, streamed; final closes ref
	ToolStarted(t ToolStep)                    // a tool call announced, with its name and whole input
	ToolEnded(ref string, r ToolResult)        // its result: status, exit code and output where the agent gives them
	FileChanged(f FileChange)                  // a file a tool changed: path, op, counts, diff where given
	Permission(r PermissionRequest)            // an in-stream request (Codex, ACP); the verdict goes back through Reply
	PermissionWithdrawn(ref string)            // the agent took back an in-stream request it made
	Background(running bool)                   // work the agent started still runs after its turn (or no longer does)
	TurnEnded(outcome string, u Usage)         // "done", "interrupted", "error", "limit"
	Notice(code, words string)                 // something the agent said that is none of the above
	Commands(list []Command)                   // the agent's own commands, the whole list (row 12)
}
```

What each existing call of `Local` does on a protocol session:

| Call | On a protocol session |
|---|---|
| `Submit` (`submit.go:426`) | the guards that are not the terminal's stay (role, length, withdrawn, ended, the question and decision rules). A submission whose `Question` names a permission request is refused `ErrPermissionCard` before any claim, whoever calls it. A controller's message is put in the session's own queue (at most `MaxQueuedMessages`, 16; past it `ErrTooManyQueued`, wire code `too_many_requests`) and `Submit` returns `ErrSubmitPending` at once: outside a turn it is written at once, during a turn at `TurnEnded`, in order, each written once. `Finished` is told `Entered` at its `Accepted`, or `Unconfirmed` once `AcceptWait` (30 s) has passed from the write; an unconfirmed message is never written again (I4). A submission with `UnlessWaiting` (the deliverer's) writes nothing and returns a zero result while a question shows and, on a protocol session, while a turn runs; its caller sends it again when woken at the turn's end, as today. Line breaks are kept; other control characters are dropped. `Typed`, `Reentered` and `NotAtPrompt` stay false. |
| `Input`, `Resize`, `ResizeWith` | refused `ErrNotTerminal`, wire code `not_terminal`, connection kept |
| `AnswerInput`, `AnswerInputReq`, `AnswerAs` | for a question of source `protocol` and kind `permission`: refused `ErrPermissionCard` (design 7). For any other question the session asked (a blocker, a decision's mirror, the agent's own `ask`): as today, the choice's text sent as a message through `Submit`'s path |
| `LastLine`, `ScreenLines`, `ScreenRead` | empty answers; Brakeman's screen words find none (its turns stay terminal: Out of scope) |
| `LastOutputAt` | the time of the last event the driver handed over |
| `BracketedPaste` | `(false, false)` |
| `Info` | gains `Way` (`"protocol"`; absent for a terminal session), `Protocol` (the protocol's name) and `Verbatim`; `Cols` and `Rows` are 0 |
| `Stop` (`local.go:5967`) | answers every open permission request deny (design 7), then `Child.Stop` with the session's grace |
| `AttachWith` | the protocol replay instead of scrollback (design 6) |

New calls of `Local`: `Way() string`; `Ready() <-chan struct{}`
(closed once `Begin` returned nil; nil for a terminal session);
`Interrupt(ctx, by) error` (controllers only; `ErrNotProtocol` on a
terminal session, whose turn a person ends with the agent's own key);
`Transcript(after, limit)` and `TranscriptPart(seq, name, offset)`
(design 5); `RequestPermission` and `AnswerPermission` (design 7);
`SwapWay` (design 9).

A protocol session reports through the calls that exist, as a hook
does today: `TurnStarted` is attention `working` and `TurnEnded`
attention `done` (`TrySetAttentionTurn`) with a new source,
`SourceProtocol` (`"protocol"`), added to `ReportsTurn`'s; an
interrupted turn's `done` carries the new kind `KindInterrupted`, so
nothing takes it for a finished turn (design 8). A tool step is an
activity entry `tool_use` (`tool_denied`, `error` as it ended), a file
change an entry `file`, as the hook mappers make them
(`internal/notify/mappers.go`), so Activity, Touched, the journal, the
webhooks and the crew engine see one session whichever way it runs. The
attention state machine's screen rules (`local.go:2015-2111`) see no
screen and so never fire for a protocol source (I7).

A protocol session's way is entered only by `SwapWay` from a terminal
session at rest (design 9): no constructor starts a session in the
protocol way. Its read goroutine runs the driver's `Read`, and `Begin` is
called before the first message. Every byte the driver captured (the
agent's words, a tool's output, a diff) is handed to
`Options.OnCaptured`, the copied-output check's feed for a transcript
(design 10).

### 2. How the child starts

`ext` gains an optional interface beside `ext.Runtime`, as `ext.Starter`
is optional beside it:

```go
// PipeStarter is a Runtime that can start a long-lived child with its
// input and output as pipes: a session's protocol way. The native
// Runtime implements it.
type PipeStarter interface {
	// StartPipes starts s.Argv in DirFile's directory with exactly s.Env,
	// its stdin and stdout pipes, its stderr counted and dropped, in a
	// process group of its own. The context bounds the start, never the
	// child's life, with StartTerminal's commitment rule.
	StartPipes(ctx context.Context, s PipeSpec) (Pipes, error)
}

type PipeSpec struct {
	Argv    []string
	Dir     string
	DirFile *os.File
	Env     []string
	Ref     ProcessRef
}

// Pipes is a child StartPipes started. Stdin and Stdout are its pipes;
// Done, Exit, Stop and Process are Terminal's, Stop ending the group
// after grace as Terminal.Stop does.
type Pipes interface {
	Stdin() io.WriteCloser
	Stdout() io.Reader
	Done() <-chan struct{}
	Exit() ExitStatus
	Stop(ctx context.Context, grace time.Duration) error
	Process() ProcessInfo
}
```

The native one is `internal/proc`'s new runner `proc.StartPipes`
(`os/exec` with two pipes, its own process group, stderr read to its
end and counted, the group signalled as `proc.Serve`'s is), wrapped in
`ext/local`. The boundary test's `runners` list gains `StartPipes`,
used only in `ext/local` and `sessiontest`'s fake (a reviewed edit of
the list, as its comment asks). `ext/exttest`'s `RuntimeExec` gains the
pipes' checks (argv, directory, environment, input, output, exit, the
two stops, a context ended before and during the start) for a Runtime
that implements it, and `FakeRuntime` scripts it.

**The guard.** A registered Runtime reaches the server and the engine
only behind `guardRuntime` (`internal/api/extruntime.go`), which today
forwards `ext.Runtime`'s methods alone. `installRuntimes` wraps an inner
Runtime that implements `PipeStarter` in a second guard type,
`guardPipes`, whose `StartPipes` is guarded as `StartTerminal` is (a
panic recovered, the error quieted) and never under `extCall`'s wait,
and whose returned `Pipes` is wrapped in a guard as `guardTerminal`
wraps a Terminal; an inner Runtime without it keeps the plain guard, so
a type assertion on what the server holds tells the truth.

**Who starts through it.** `SwapWay`'s start of a protocol child (design
9), through the Runtime the session's terminal was started on: a
person's session runs natively, as today. A managed run's members (step
2) are offered to a registered Runtime exactly as today (`runtimeFor`,
`Takes`): a run is never moved to native for the protocol way, and when
the run's Runtime is not a `PipeStarter`, its members stay in their
terminals. This leaves `docs/plans/runtime.md`'s "every process through
a Runtime" standing, with one change in words: the pipes method is
optional, and a Runtime that lacks it is never handed a pipes child.

**The environment** is the terminal's (`launchEnv`, `pty.Inject`'s
`CONDUCTOR_*`, `CONDUCTOR_AGENT`), with `CONDUCTOR_PROTOCOL=1` added,
and `TERM` and `COLORTERM`, which `pty.BuildEnv` always sets, taken out
of its result; `NO_COLOR=1` is set.

**The stream's bounds.** A stdout line is bounded at `MaxProtocolLine`,
16 MiB: above the largest single tool result Claude Code documents (an
MCP Apps tool's result "has a limit of 8,388,608 characters",
https://code.claude.com/docs/en/agent-sdk/typescript.md). A line past it
is read to its end without being kept, the step's output part is
marked cut, and a `notice` says "A step's output was too large to
show." The driver's queue of events ahead of the session is bounded at
1,024; past it the driver stops reading until the session catches up,
so nothing is dropped. Stderr is counted and dropped, as the usage
readers drop it.

### 3. The catalog's declaration

`catalog.Agent` gains one field:

```go
// Protocol, when set, says this agent may run the protocol way: the
// protocol's name, from a closed set, and arguments added to Command for
// it. nil inherits a replaced agent's; {} turns it off.
Protocol *ProtocolRecipe `json:"protocol,omitempty"`

type ProtocolRecipe struct {
	Name string   `json:"name"`           // "claude-stream-json"; later "codex-app-server", "acp-v1"
	Args []string `json:"args,omitempty"` // at most 16, each 1 to 4096 bytes, no NUL
}
```

- **Validated as adapters are.** `validate` checks the shape (the name
  of `idPattern`'s form, the arguments as `Yolo.Args` are); membership
  in the closed set is checked outside the package, by
  `agentproto.Check` (the drivers' package, below), from
  `config.LoadCatalog` and the Agents page's save, beside
  `agents.CheckAdapter`.
- **Carried.** `inherit`, the deep copy and a clone carry it; the
  catalog route's `AgentInfo` (`composables/useSessions.ts`) shows it,
  read-only, so the page knows where to draw the switch (row 4); the
  Agents page's form sends it from the agent edited
  (`web/app/utils/agentForm.ts`, `AgentInput`) so a save does not drop
  it (row 8); `docs/protocol.md`'s catalog rows say it.
- **The built-in.** Claude Code's entry gets `{"name":
  "claude-stream-json"}` (row 4). Codex's and the Agent Client Protocol
  agents' get theirs in their rows, after the maintainers' decision on
  each agent.
- **The drivers' code** lives in a new package, `internal/agentproto`:
  the closed set (`Names`), `Check`, a driver per name (`claude.go`,
  later `codex.go`, `acp.go`), and each driver's gate: `MinVersion` and
  a start-time shape check (the fields the driver needs, read from the
  agent's `initialize` answer and first events, never cached by
  version). It imports `internal/session` and `internal/catalog`;
  neither imports it.
- **What a version the driver has not qualified does.** The switch's
  Chat side is offered only when the agent's probed version (the
  identity probe, `internal/agents/probe.go`) is at or above
  `MinVersion`; otherwise it says "This version of Claude Code can only
  run in its terminal." A start whose `initialize` answer is missing or
  fails the shape check ends the child before any message is sent and
  starts the terminal way again on the same conversation id, with the
  same sentence (design 9's retry).
- **The digest.** `agentSelection` adds the protocol's name to a
  ticket's approved agent only when a launch runs the protocol way, so
  every approved digest of a terminal launch stands unchanged (row 8,
  for step 2's crews; in step 1 no launch runs the protocol way).
- **Whether an agent moves between ways** is the driver's, not the
  operator's: a constant per driver (`Moves`), true only where resume
  across the two ways is established (design 9).

### 4. Each agent's interface, as its own documents state it

Each fact below is marked **documented** (its authors' public pages say
it), **experimental** (documented, and its authors call it experimental
or preview), or **undocumented** (known from a vendor's open-source code
or a recorded run only). Each undocumented or experimental fact the plan
uses has a gate and a fallback.

#### Claude Code (first)

The interface: `claude -p` with stream-json input and output. Its
authors call it "the Agent SDK via the CLI" and tell programs in other
languages to run the CLI as a subprocess
(https://code.claude.com/docs/en/headless.md; "To drive the same agent
loop from a language other than Python or TypeScript, run the CLI as a
subprocess", https://code.claude.com/docs/en/agent-sdk/overview.md).
There is no Go SDK; the Agent SDK spawns this same program over stdio
(https://code.claude.com/docs/en/agent-sdk/hosting.md). Conductor runs
the person's own installed `claude`, never a bundled copy, and no SDK.

| Fact | Address | Standing | Gate and fallback |
|---|---|---|---|
| `-p`, `--input-format stream-json`, `--output-format stream-json` (with `--verbose`), `--include-partial-messages`, `--replay-user-messages` ("Re-emit user messages from stdin back on stdout for acknowledgment") | https://code.claude.com/docs/en/cli-reference.md | documented | none needed |
| a replayed user message carries the `uuid` the client wrote | not stated on the pages read | undocumented | row 4's fixture records it; where it does not, replays are matched to writes in order (one message in flight per session), never by time |
| `client_composed: true` on a user message: "Claude Code then doesn't expand `@path` mentions, and doesn't run text that starts with `/` as a command"; "Requires ... Claude Code v2.1.248 or later" | https://code.claude.com/docs/en/agent-sdk/typescript.md, SDKUserMessage | documented | **gated**: `MinVersion` is at least 2.1.248; the driver's `Verbatim` is true and `Send` sets it on every message but the operator's own typed line (I19, row 12) |
| a message without `client_composed` is expanded by the agent's own program: a leading `/name` runs as its command, an `@path` attaches the file | the commands: https://code.claude.com/docs/en/slash-commands.md; the `@` over stream-json only by the mark's own sentence (above) | documented for commands; for `@` the inverse of the mark's sentence, observed at 2.1.332 | row 12: only the operator's own typed line goes without the mark (I19); every other message keeps it |
| the `initialize` answer lists the session's commands (`commands`: name, description, argument hint, aliases) before any message; `system/init` names them at each turn (`slash_commands`) | not stated on the pages read | undocumented, observed at 2.1.332 | row 12: read leniently, each field only when of its type, nothing else of the answer (it carries an account, never read); no list is no menu |
| `system/commands_changed` carries the whole new list | not stated | undocumented, observed at 2.1.332 | row 12: read as the `initialize` list is; never read, the list stays as it was |
| a command the session cannot run is answered by the agent's own sentence in an assistant line, with no replay of the message and no model turn | not stated | undocumented, observed at 2.1.332 | row 12: the line is the agent's words, as any; the message is accepted by the result below, else marked unconfirmed after `AcceptWait`, never written again |
| a `result` names the message it answers (`user_message_uuid`) | not stated | undocumented, observed at 2.1.332 | row 12: a result naming a message written and not yet replayed accepts it; without it the replay alone accepts (I4) |
| a command the program runs itself (`/compact`) is replayed as a line of `<local-command-stdout>` under an id of the agent's, before the message's own replay | not stated | undocumented, observed at 2.1.332 | row 12: such a line naming no message written is drawn as the agent's words; any other line naming none accepts nothing |
| an `@` reference "makes no tool call", so `PreToolUse` hooks do not run for it; "Claude Code doesn't include a file that the rule matches" for a `Read` deny rule | https://code.claude.com/docs/en/common-workflows.md | documented | the floor's `Read` and `Edit` deny rules (design 7) |
| a `-p` run uses a folder's settings-file hooks, its `env` block and its `.mcp.json` servers without a trust dialog | https://code.claude.com/docs/en/permissions.md, What runs before you trust a folder | documented | a chat is started only from a session whose terminal ran the agent's own program in that folder to its prompt (design 9), with the same setting sources: it loads nothing the terminal did not; and `--strict-mcp-config` (below) keeps every tool server but Conductor's out of a chat |
| `--session-id <uuid>`, `--resume <id>`; a `-p` session resumes by id in the terminal UI: "You can still resume one by passing its session ID to `claude --resume <session-id>`" | https://code.claude.com/docs/en/sessions.md | documented | the move is observed by hand in row 5 before `Moves` is set |
| `--permission-mode`; "`claude -p` ... with no permission mode set start in Manual mode", and a settings file may change the default | https://code.claude.com/docs/en/permission-modes.md | documented | Conductor passes the mode, but for a crew member that is not yolo (design 14: it takes its terminal's) |
| "Deny rules block in every mode, including `bypassPermissions`." | https://code.claude.com/docs/en/permission-modes.md | documented | the floor's deny rules; a mod the person installed can still approve some calls a deny rule refuses (https://code.claude.com/docs/en/permissions.md, Precedence among rules, hooks, and mods): the floor does not hold against the person's own mods |
| `--permission-prompt-tool mcp__<server>__<tool>`: "an MCP tool to handle permission prompts in non-interactive mode"; its result: "one text block whose text is `{"behavior": "allow"}` or `{"behavior": "deny", "message": "<reason>"}`" | https://code.claude.com/docs/en/cli-reference.md, https://code.claude.com/docs/en/errors.md (Permission prompt tool returned an invalid result) | documented | none needed |
| the arguments Claude Code calls the prompt tool with (the tool's name, its input, the call's id) | not stated on the pages read | undocumented | row 4 records them in a fixture; the gate refuses a version whose call lacks the tool's name and input |
| whether stdout carries the call's `tool_use` before the prompt tool is called | not stated | undocumented | the request waits for the announcement within `AnnounceWait` (design 7); row 4's fixture records the order |
| whether Claude Code cancels the prompt tool's call when a `PermissionRequest` hook decides first ("whichever decides first applies", https://code.claude.com/docs/en/hooks.md) | not stated | undocumented | the call's result in the stream withdraws the request either way (design 7); row 6 records by hand whether a cancellation is also sent |
| a stdio MCP server's tool call: idle timeout 30 minutes by default (`CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT`); a per-server `timeout` "of at least 1000 raises that server's idle window"; overall `MCP_TOOL_TIMEOUT` about 28 hours | https://code.claude.com/docs/en/env-vars.md | documented for `.mcp.json`; for a `--mcp-config` file not stated | Conductor's protocol MCP config sets `timeout` to 8 hours; row 4 checks by hand that `--mcp-config` honours it (design 7) |
| the user settings' hooks run in `-p` (Conductor's own integration's among them) | https://code.claude.com/docs/en/headless.md | documented | `conductor notify` sends nothing for a hook payload when `CONDUCTOR_PROTOCOL` is set, and the routes drop hook-shaped reports for a protocol session (below) |
| the event types on stdout (`system/init`, `assistant`, `user`, `stream_event`, `result` with cost and usage, `system` task events) | https://code.claude.com/docs/en/agent-sdk/typescript.md, Message Types; https://code.claude.com/docs/en/headless.md | documented as the TypeScript SDK's message union, an open set | decoded leniently; unknown events become nothing |
| whether `system/init` is written before a first user message | not stated | undocumented | `Begin` returns at the `initialize` answer alone, never at `system/init` |
| the control envelope (`control_request`, `control_response`, `request_id`), `initialize`, `interrupt`, `pending_permission_requests`, and `system/init.capabilities` ("It is an open set") | https://code.claude.com/docs/en/agent-sdk/typescript.md only ("if you parse the wire protocol yourself"); the request schemas only in the MIT Python SDK's source | documented in one reference only, schemas undocumented | **gated**: no protocol way without it. A version below `MinVersion`, or a start whose `initialize` answer is missing or fails the shape check, stays in its terminal (design 3). When `interrupt_receipt_v1` is missing from the capabilities, `Interrupt` answers `ErrNoInterrupt`, and the session ends the child and resumes the same conversation with a `notice`; that exit is not the session's end |
| `--permission-prompt-tool stdio` (the SDK's own route) | not on any page read | undocumented | **not used** |
| SIGTERM leaves the turn unfinished; closing input cancels a waiting permission prompt | https://code.claude.com/docs/en/headless.md, Stop a run with SIGTERM | documented | `Child.Stop` closes input first |
| "After Claude finishes its turn and stdin has closed, a `claude -p` run can stay open to wait for background work that Claude started." | https://code.claude.com/docs/en/headless.md, Background tasks at exit | documented | a move is not made while the stream reports background work running (design 9); Stop session ends it, as it ends a terminal's |
| "Piped stdin is capped at 10MB" | https://code.claude.com/docs/en/headless.md | documented; whether it holds for a long stream-json input is not stated | the driver counts what it wrote; past 8 MiB it ends the child at the next turn's end and resumes the same conversation |
| `--bare` "never reads OAuth credentials", and "will become the default for `-p` in a future release" | https://code.claude.com/docs/en/headless.md | documented, a future change | Conductor never passes `--bare`. The shape check does not test sign-in: no recorded `system/init` carries an account. A start that reports it is not signed in (an authentication error in the first `result`, or a `system/api_retry` for 401, before the first message has an answer) ends the child, and the session goes back to its terminal on the same id with one sentence, until the driver passes the documented opt-out |
| two writers on one session lose messages; no lock is documented for a foreground session | https://code.claude.com/docs/en/sessions.md | documented | the one-writer rule is Conductor's (design 9) |
| flags not restored on resume (`--mcp-config`, `--settings`, `--tools`, ...) | https://code.claude.com/docs/en/sessions.md | documented | every start passes them again |

**The argv of a chat's child of Claude Code**, every start: the
catalog's `Command`, `-p --input-format stream-json --output-format
stream-json --verbose --include-partial-messages
--replay-user-messages`, the protocol's `Args`, `--resume <id>` (the
conversation read at the move), the model flag the terminal was started
with, `--permission-mode default` (for a session whose terminal was a
yolo launch, the catalog's `Yolo.Args` alone, never the adapter's
`YoloInject` or `InjectFor`; for a crew member that is not yolo, no
mode: design 14),
`--mcp-config=<hooks>/claude-protocol-mcp.json` (Conductor's MCP server,
`timeout` 8 hours), `--strict-mcp-config`,
`--permission-prompt-tool=mcp__conductor__permission`, exactly one
`--settings=<hooks>/claude-protocol.json` (the floor: design 7; for a yolo
session `claude-protocol-yolo.json`, the floor and the yolo key in one
file), each in one word, and then the terminal's launch arguments: no word
of the person's can become one of the chat's flags or their value, nor can
one of them become the value of a last flag of the person's. A session
whose arguments hold a lone `--` keeps to its terminal. `--strict-mcp-config`, always: Conductor's
MCP server is the only tool server a chat's child loads (none with the
server's MCP off); the person's own tool servers and a folder's stay
with the session's terminal (#1118). A session whose arguments, or whose
agent's command, protocol recipe or session recipe's fresh start beyond
its one `--session-id`, hold a flag that changes the chat's tool servers
(`--mcp-config` among them, in either form), settings, plugins,
permission mode or prompts, allowed or denied tools, folder, input or
output, or conversation keeps to its terminal (`claudeOwnFlags`). A
session whose
arguments name an added folder (`--add-dir`) keeps to its terminal: a
chat's child is started in the session's own folder alone. The move
asks `ClaudeArgs` before it stops anything, so this refusal and that of
a flag a chat sets itself are told with the terminal still running
(#1126). Where an
administrator's managed MCP configuration is in force, Claude Code
refuses the flag and exits: the chat does not start and the session
stays in its terminal. No `--setting-sources`: the child reads the
same setting sources the agent's terminal program read in that folder
for this session. The
terminal way's hook settings, trust arguments and screen recipe are not
passed. Conductor sets no environment variable that names another
client.

**Conductor's own hooks are not a second source.** The person's user
settings may hold the terminal way's hooks that Settings' integration
installed (`claudeSteps`). With `CONDUCTOR_PROTOCOL` set, `conductor
notify` given any hook payload (`--claude-hook`, any `--<agent>-hook`,
`--codex`) reads it and exits 0 without sending. As a second line, the
attention route takes no report of kind `permission` and no turn report
from source `api` for a session whose `Way` is `protocol`, and the
events route takes no `file`, `tool_use`, `tool_denied` or `error` event
there: each is answered 200, dropped, and counted once in the activity
log. The agent's own explicit reports (`--ask`, `--event
progress|artifact|handoff`) are still taken.

#### Codex (second, after the maintainers' decision)

The interface: `codex app-server --listen stdio://`, JSON-RPC 2.0 with
the header left out, one message a line. Its authors: "the interface
Codex uses to power rich clients" (https://learn.chatgpt.com/docs/app-server.md);
and also "primarily for development and debugging and may change without
notice" (https://learn.chatgpt.com/docs/developer-commands.md?surface=cli)
and "experimental and isn't supported for production workloads"
(https://learn.chatgpt.com/docs/mcp-server.md). The same app-server
page shows a Go client over stdio with the standard library. `codex
exec --json` rejects every approval request (its source,
`codex-rs/exec/src/approval_warning.rs`) and is no base for this.

| Fact | Address | Standing | Gate and fallback |
|---|---|---|---|
| `initialize` with `clientInfo`, then `initialized`; "Use `clientInfo.name` to identify your client" | app-server.md | experimental (the command) | Conductor names itself `conductor` |
| `thread/start`, `thread/resume`, `turn/start`, `turn/interrupt` ("the turn ends with `status: "interrupted"`") | app-server.md | experimental | stable surface only (`experimentalApi` false: "the server rejects experimental methods/fields") |
| approvals: `item/commandExecution/requestApproval` (with its `cwd`) and `item/fileChange/requestApproval`, answered `accept`, `acceptForSession`, `decline`, `cancel` (and amendments in the schema); `serverRequest/resolved` when one is answered or cleared | app-server.md; the generated schema | experimental | first cut answers `accept` or `decline` only; `serverRequest/resolved` for an open request is `PermissionWithdrawn` |
| types are "specific to the Codex version you ran" (`codex app-server generate-json-schema`) | app-server.md | documented | the row records the schema of `MinVersion` and decodes leniently |
| a TUI resumes an app-server thread by its id (`codex resume <UUID>`); one writer per thread across processes ("already has an active writer") | Codex's source (`codex-rs/tui/src/lib.rs`, `codex-rs/rollout/src/writer_lock.rs`) | undocumented | the move is offered only after its own observation (design 9) |
| several clients of one app server: the first answer to an approval settles it | Codex's source (`outgoing_message.rs`) | undocumented | Conductor never attaches a second client: no `--remote` terminal on a protocol thread |
| whether a message's text is taken as written | not found | not stated; row 10's looks saw it reach the program as written (Codex 0.172.0) | `Verbatim` stays false: no documented mark (row 10, The declaration) |
| whether the app server loads the same folder settings the TUI loaded for the session | row 10's looks (Codex 0.172.0) | seen: the same, the folder's own configuration and tool servers only where Codex trusts it | stated in row 10, The declaration |

#### The Agent Client Protocol (one client, third)

Protocol 1 is stable; "This version is only incremented when breaking
changes are introduced"
(https://agentclientprotocol.com/protocol/v1/initialization.md). One
transport, stdio, newline-delimited JSON-RPC
(https://agentclientprotocol.com/protocol/v1/transports.md). A client
must implement `session/request_permission`: the agent offers options,
each with an `optionId` of the agent's own, a `name`, and a `kind`
(`allow_once`, `allow_always`, `reject_once`, `reject_always`), of which
"`kind` is only a UI hint" and "The Agent owns remembered decisions"
(https://agentclientprotocol.com/protocol/v1/tool-calls.md). The client
sends `session/cancel` to the agent to cancel a turn, and then "MUST
respond with the "cancelled" outcome" to every pending request
(tool-calls.md; https://agentclientprotocol.com/protocol/v1/cancellation.md);
an agent may take back a request it made with `$/cancel_request`
(cancellation.md). An agent's slash commands "are run as part of regular
prompt requests where the Client includes the command text in the
prompt" (https://agentclientprotocol.com/protocol/slash-commands.md), and
the protocol has no as-written mark, so the ACP driver's `Verbatim` is
false. Version 2 is a preview, "not frozen"
(https://agentclientprotocol.com/announcements/acp-v2-preview.md). No
official Go library exists (https://agentclientprotocol.com/libraries/community.md);
Conductor writes the small client it needs on `encoding/json`.

The first cut's client: protocol 1; it advertises no file-system and no
terminal capability (optional in 1, removed in 2); it sends
`initialize`, `session/new`, `session/load` or `session/resume` where
advertised, `session/prompt`, `session/cancel`; it answers
`session/request_permission` through design 7: an Allow selects the
offered option whose `kind` is `allow_once` and answers `{"outcome":
{"outcome": "selected", "optionId": <that option's optionId>}}`; a Deny
selects the one whose `kind` is `reject_once`, or answers `cancelled`
when none is offered; a request with no `allow_once` option is put to
the operator with Deny only; an `allow_always` or `reject_always` option
is never selected. It draws `session/update`'s message chunks,
`tool_call`, `tool_call_update` (with `diff` content), `plan` and
`usage_update`, and ignores the rest. Never the Node adapters for Claude
Code or Codex.

Which agents of the catalog speak it natively, by their own pages:
GitHub Copilot CLI (`copilot --acp`, "in public preview and subject to
change", https://docs.github.com/en/copilot/reference/acp-server),
Cursor CLI (`agent acp`, https://cursor.com/docs/cli/acp.md), OpenCode
(`opencode acp`, protocol 1, https://opencode.ai/docs/acp/), Goose
(`goose acp`, https://goose-docs.ai/docs/oi-kit/acp/index.md),
Antigravity (`agy acp`, https://antigravity.google/docs/cli/acp.md),
oh-my-pi (`omp acp`, its README) and DeepSeek Harness (`dsh --profile
acp`, its `docs/cli-help.md`, "developer preview"). Whether each one's
session id is its native one, the condition for a move, is stated by
none of them; row 11 checks each by hand before its declaration says
`Moves`, and states for each what it does with a message that starts
with `/` or holds `@path`, and whether its ACP start loads the same
folder settings its terminal did.

### 5. The transcript

A protocol session keeps its conversation as typed **entries** in a
bounded ring in memory (`transcriptRing`, the people's chat's pattern).
Conductor writes no transcript to disk and never opens the agent's own
transcript files (`docs/plans/history.md`, Why and what happens: "never
opens an agent's own transcript files").

Every entry:

| Field | Meaning | Bound |
|---|---|---|
| `seq` | its place in the session, from 1, rising by one, never reused in the session's life (a move included) | uint64 |
| `mark` | the session's count of changes: one counter, raised by every entry added or revised, the entry carrying the mark of its last change | uint64 |
| `rev` | 0, raised each time an entry is revised | uint32 |
| `at` | when the session applied it (RFC 3339, milliseconds) | |
| `kind` | `prompt`, `text`, `tool`, `file`, `permission`, `turn`, `notice` | closed set |
| `turn` | Conductor's count of the session's turns, from 1 | uint32 |
| `ref` | the agent's own id for the thing (a message's, a tool call's), opaque | 128 bytes |
| `parent` | the `ref` of the tool step a subagent's entry belongs to | 128 bytes |

By kind:

- **`prompt`**: a message sent into the conversation. `by` (`person`,
  `conductor`), `byName` (40 runes), `text` (the message, 4 KiB inline),
  `state` (`queued`, `written`, `accepted`, `unconfirmed`). A message
  that answers a question carries `answers` (the question's id) and no
  `text`: its text is shown to its sender by their own browser alone,
  the people's chat's rule (`docs/protocol.md`, Chat; #364). A message
  sent without the as-written mark carries `expanded: true` (row 12, I19),
  so every viewer and every test sees how each message went; the app
  draws a leading `/name` and each `@path` of such a message as chips,
  and every other message as plain text.
- **`text`**: the agent's words. `text` at most 4 KiB an entry, cut at a
  character boundary; a longer message continues in the next entry with
  the same `ref`. Streamed: revised at most once per 100 ms per entry,
  closed by `final`.
- **`tool`**: a tool step. `tool` (the tool's name, 100 bytes),
  `summary` (1 KiB: the command line of a command, the path of a file
  tool, else the input's compact JSON cut), `inputBytes`, `inputSha256`
  (design 7's digest), `status` (`running`, `ok`, `error`, `denied`,
  `interrupted`), `exit` (the exit code where the agent gives it, else
  absent), `durationMs` (from the agent where it gives one, else from
  `ToolStarted` to `ToolEnded` on the session's clock, with `measured:
  "conductor"`), `outputBytes`. The whole input and output are **parts**
  (below), fetched when a person opens the row.
- **`file`**: a file a tool changed. `path` (relative to the session's
  folder, 1,024 bytes; absent for a path outside it, with `outside:
  true`), `op` (`create`, `edit`, `delete`), `added`, `removed` (lines,
  as the tool's input gives them), `tool` (the step's `ref`). The diff
  is a part. A change a shell command made is no `file` entry: the
  agent's stream does not say it, and Conductor does not guess.
- **`permission`**: design 7's request. `question` (the session
  question's id), `call` (the agent's id of the call), `tool`, `plain`
  (the closed set of the question's plain words: `command`, `file`,
  `read`, `tool`), `summary`, `cwd` (only where the agent's request
  names its folder: Codex's approval does; Claude Code's prompt tool and
  the Agent Client Protocol do not, and then it is absent), `inputBytes`,
  `inputSha256`, `choices` (Conductor's ids: `allow_once`, `deny`; for
  an ACP agent each beside the agent's own option `name`), `state`
  (`open`, `allowed`, `denied`, `withdrawn`), `byName` (who answered),
  `why` (fixed words for a deny or a withdrawal).
- **`turn`**: `phase` (`start`, `end`); at its end `outcome` (`done`,
  `interrupted`, `error`, `limit`), `durationMs`, `usage`
  (`inputTokens`, `outputTokens`, `costUsd` where the agent reports
  them). These are for later rows and the record; the chat shows none of
  them (design 11).
- **`notice`**: `code` and fixed `words` (500 bytes): a move between
  ways, a fallback to the terminal, a restarted child, a step's output
  too large to show, an error the agent reported.

**Parts.** A tool's whole `input` and `output` and a file's `diff` are
kept beside the ring, each at most 256 KiB (cut with `cut: true` and the
size left out), all of a session's parts at most 8 MiB, the oldest
dropped first. A dropped part is answered `transcript_gone`.

**The ring.** At most 1,000 entries and 2 MiB of entries, the oldest
dropped first; an entry dropped is answered `transcript_gone`. Kept
while the session is listed, gone with it.

**An open request is never dropped.** An open permission request's
entry and its input part are held beside the ring while the request is
open: at most `MaxPendingPermissions` (8) entries and 8 x 256 KiB of
parts, reserved inside the 8 MiB of parts, the ring dropping the next
oldest instead. They become droppable once the request is answered,
withdrawn or denied. The replay after `ready` always sends every open
request's entry, whatever `transcriptAfter` says and outside the replay
budget (design 6).

**Why this is enough for later rows.** A finished piece of work can be
computed from the entries alone, in `seq` order, which is the order the
agent's stream gave them (I5): which commands ran and how they ended
(`tool` entries with `summary`, `status`, `exit`), which files changed
and by how much (`file` entries), what was asked and who allowed it
(`permission` entries with `state` and `byName`), and whether a test
command ran after the last edit (a `tool` entry after the last `file`
entry, within the turn's bounds). What the agent did not report (a
change made by a command, an exit code Claude Code does not structure)
is absent, never invented; a later row reads such a fact from git or
the checks, which already exist.

### 6. The wire

Three places together (`internal/proto`, `web/app/utils/protocol.ts`,
`docs/protocol.md`), each frame and message with its bound and a wire
test (`internal/proto/transcript_test.go`, `testdata/transcript-max.json`).

- **A new frame type, TRANSCRIPT (0x0B), owner to client.** Its payload
  is one JSON object, at most `MaxTranscript` (128 KiB), chunked over a
  data channel by CHUNK as a DECISION frame is:
  - `{"t":"entry","entry":{...}}`: one entry, new or revised, at most
    `MaxTranscriptEntry` (12 KiB) encoded without HTML escaping;
  - `{"t":"page","reqId":"...","entries":[...],"first":n,"last":n,"more":bool}`:
    a reply to `transcript_get`, at most 100 entries;
  - `{"t":"part","reqId":"...","seq":n,"name":"output","offset":o,"total":t,"data":"...","cut":bool}`:
    a piece of a part, at most 96 KiB of data.
  `limitFor` gains it; `DecodeRelay` takes it as relayable.
- **Client to owner, new CONTROL messages:**
  - `transcript_get {reqId, after?, before?, limit?, part?: {seq, name,
    offset}}`: `reqId` 1 to 32 printable ASCII, `limit` at most 100,
    `name` one of `input`, `output`, `diff`; at most 4 in flight per
    connection, past which `error{too_many_requests, requestId}`; every
    role.
  - `interrupt {reqId}`: the chat's Stop; `reqId` 1 to 32 printable
    ASCII; controllers; answered `interrupt_ok{requestId}` or
    `error{not_protocol|no_turn|read_only|moving}`.
  - `permission_answer {reqId, question, call, sha256, choice, message?}`:
    `question` 1 to 32, `call` at most 128, `sha256` 64 lowercase hex,
    `choice` `allow_once` or `deny`, `message` at most 500; answered
    `answer_ok{requestId}` or
    `error{question_answered|stale_request|not_answerer|read_only|moving}`.
- **Owner to client, a new CONTROL message:** `way {way, protocol?,
  noted?}`, within `MaxControl` (`way` `terminal` or `protocol`;
  `protocol` at most 32 bytes; `noted` `terminal` or `protocol` or
  absent), sent when a move has changed the session's way, and when a
  move is noted, replaced or pressed away (design 9); the welcome
  carries the noted move too, so another window or a reload shows it.
- **`submit` keeps its message and bounds** (`MaxSubmit`, 4096 bytes).
  On a protocol session it is answered through `Finished`, as a slow
  line is today: `submit_ok` once the agent acknowledged the message,
  `error{unconfirmed}` past `AcceptWait`, `error{too_many_requests}` at
  once when the session's queue holds `MaxQueuedMessages` (16),
  `error{moving}` during a move; the socket's read loop is not held past
  the enqueue, so an `interrupt` sent next is read at once.
  `ws_viewer.go` and `peer.go` do this alike.
- **Row 12's words (I19).** One test decides all of them, the
  **operator's own chat connection**: the operator's own connection (the
  one that answers a permission request: the workbench token's own
  windows, or an identity provider's principal holding `admin`, with no
  link, as a controller), attached by the server's own viewer socket
  (`internal/api/ws_viewer.go`, the only place that tells the session
  so), on a session that is no crew member's. A peer over the host link
  or a switchyard, a link of any role, a relayed connection and a quiet
  one never pass it.
  - `submit` gains `expand` (bool, optional; absent means the mark; an
    older owner ignores it). Both sockets hand it to the session as it
    came. The session sends the line without the mark only where the
    connection passes the test, the line names no question and no
    decision and relays nobody, and the driver has a mark; anywhere else
    the line is refused `not_sent`, nothing written.
  - `welcome` gains `expand: true` where the connection passes the test
    and the session is a chat whose driver has a mark; the `way` message
    says it again to that connection alone after a move (`expand`), so
    the page never stands in with a word of its own.
  - TRANSCRIPT gains the message `commands`:
    `{"t":"commands","rev":n,"commands":[{"name","words"?,"hint"?,"aliases"?}],"more"?:true}`,
    the agent's own commands as the session keeps them: at most 200
    (`more` when the agent listed more), a name at most 64 bytes of
    `[A-Za-z0-9_][A-Za-z0-9_.:-]*` (any other dropped, a duplicate
    dropped), at most 2 aliases of the same form and 32 bytes each, the
    agent's words cut to 120 bytes with an ellipsis, the hint to 64,
    control and hidden characters dropped; within `MaxTranscript`. Sent
    to connections that pass the test alone, and to no other: after the
    transcript's replay at the attach, on a change (at most one a second),
    and after a move to Chat. A link's viewer, a peer and a quiet
    connection are never sent it: the list names what is installed on
    the operator's machine. It is kept in memory with the chat, gone with
    it, and never in `Info`, a log line, the journal, the activity, sync
    or export.
- **The resume point is a mark.** `hello` gains `transcriptAfter`
  (uint64, optional): the highest `mark` the client holds. The owner
  replays, after `ready` and the activity and chat replays, every open
  permission request's entry, then, in `mark` order, every entry the
  ring holds whose `mark` is above `transcriptAfter`, revisions and
  closed requests included, within a budget of 256 KiB; past the budget,
  or when the ring no longer holds every change after `transcriptAfter`,
  it sends the newest that fit with `more: true`, and the client pages
  back with `transcript_get before`. A request that ended while the
  viewer was away is sent again with its end, so it is never drawn open.
  (The smaller alternative, a welcome list of the requests open now,
  would still leave a tool row drawn running and need a fetch per
  entry; the mark is one counter.)
- **`welcome` gains** `way` (`"protocol"`; absent for a terminal
  session, as from an older owner), `noted` (a noted move), `verbatim`,
  `transcript {first, last, mark}`, `interrupt: true`,
  `permissionAnswer: true` and, with row 12, `expand: true`. A protocol
  session sends no SCROLLBACK and
  `scrollbackBytes` 0.
- **New error codes:** `not_terminal`, `not_protocol`, `no_turn`,
  `transcript_gone`, `stale_request`, `not_answerer`, `permission` (an
  `answer` or a line naming a permission request: "Answer this request
  with its own buttons."), `unconfirmed`, `moving` (a submission, an
  answer or an interrupt while the session moves between ways),
  `move_refused` (a move whose conditions do not hold; its words say
  which). `too_many_requests` gains its meaning on `submit`.
- **The registered word.** `proto.Registered` gains `Transcript bool`
  ("the server takes TRANSCRIPT in relay envelopes, and its join page
  draws a chat"), absent from an older server. A server's protocol
  session is published to a switchyard only when its `registered` says
  `transcript`; otherwise it is not published, and Settings' switchyard
  line says "Chats are not published: the switchyard is older than this
  server." `ProtoVersion` does not move.
- **The switchyard's viewers are served.** `peer.go` serves the
  switchyard's viewers of a published server session as `ws_viewer.go`
  does: it passes the hello's `transcriptAfter` into `AttachOptions`, and
  dispatches `transcript_get` (at most 4 in flight per viewer), `interrupt`
  (controllers only) and a protocol `submit` by the session's way
  (`local.Way()`). On a terminal session, every session of `conductor
  host` among them, `transcript_get` and `interrupt` answer
  `not_protocol`. A host never sends TRANSCRIPT, so no older server
  meets one from a host.
- **The relay's guard becomes an allow list.** For a viewer whose role
  is not control, `RelayToHost` passes CONTROL whose `t` is `hello`,
  `ping`, `chat` (the host refuses one that is for the agent),
  `file_get` or `transcript_get`, and nothing else: INPUT, FILE_WRITE,
  DECIDE and every other CONTROL are refused `read_only`, so a message a
  later row adds fails closed. The host's and the session's own checks
  stay the first line.
- **The session listing.** `SessionInfo` (`composables/useSessions.ts`)
  and `docs/protocol.md`'s sessions listing gain `way`, `protocol` and
  `verbatim` (row 4); `AgentInfo` gains `protocol` (row 4).
- **The new routes.** `POST /api/sessions/{id}/permission` (agent token,
  body at most 256 KiB, design 7) and `POST /api/sessions/{id}/way`
  (admin, body `{"to"}` at most 64 bytes, design 9), each with its body
  bound and its test.

### 7. The permission request (the boundary)

This is a change at "who may answer or act" (AGENTS.md, Working an
issue): its own row (row 6), its own pull request, an adversarial read
of its own. It covers every protocol session in the first cut.

**What reaches Conductor, and what does not.** A call the agent puts to
Conductor's prompt tool is answered by the operator alone. A call the
agent's own configuration allows without asking (the person's settings,
or the folder's own, which its terminal already loaded) never reaches
Conductor, exactly as it never reaches a person in the terminal. That is
the agent's, not Conductor's; the plan says so here and in I10.

**The path, Claude Code.** Claude Code calls Conductor's MCP tool
`permission` (`--permission-prompt-tool mcp__conductor__permission`).
`conductor mcp` posts the call to `POST /api/sessions/{id}/permission`
with the session's agent token (the attention route's authentication,
`agentTokenOK`): `{call, tool, input}`, at most 256 KiB, and holds the
request open until the server answers `{behavior, message?}`, which it
returns as the documented result text. The `permission` tool posts with
an `http.Client` of its own, with no `Timeout` (not `crewClientFromEnv`'s
60 s client) and no context of the session tools' 60 s: its call's
context ends only by the call's `notifications/cancelled`, the end of
stdin, or `PermissionWait` plus one minute. A POST that ends without the
server's answer for any other reason is answered to Claude Code as the
documented deny, `{"behavior":"deny","message":"Conductor lost this
request."}`, never an error result. An input past 256 KiB is answered by
the tool at once, without posting, `{"behavior":"deny","message":"This
call's input is too large for Conductor to show it whole."}`. The tool
is an Operation of the guide's table (so `conductor mcp` lists it, in a
protocol session alone: `CONDUCTOR_PROTOCOL` set), kept out of the
guide's text to the agent, and its route has the `compareDoors` entry
`doorOwn`, so a comparison lane's member asks about its own calls. The
tool's description tells the model it is Conductor's and not to be
called; a call that is not a pending call of the session is denied (the
binding, below).

**`conductor mcp` keeps reading while a call is held.** Each
`tools/call` runs on a goroutine of its own with a context of its own,
at most `MaxPendingPermissions` plus 4 in flight, past which a call is
answered an error at once; replies are written one at a time under one
lock. A `notifications/cancelled` naming a held request id cancels that
call's context, which ends its POST, and no reply is written for it, as
MCP asks; the end of stdin cancels every held call. Its 1 MiB line
bound stays. The server reads the end of a held `/permission` request
before an answer (its request's context done): withdrawn "Answered by
the agent's own rules." when it came with the call's result in the
stream or an MCP cancellation, else withdrawn "The request was lost.";
either is recorded before any later answer can be applied, so a later
answer meets `question_answered`.

**The path, Codex and the Agent Client Protocol.** The driver's `Read`
meets the request in the stream and hands it over with
`ProtocolEvents.Permission`, and reads on; the session's verdict goes
back through `Protocol.Reply` under the request's own id, on a goroutine
of the session's. A withdrawal the agent sends (Codex's
`serverRequest/resolved` for an open request, an ACP `$/cancel_request`)
is `PermissionWithdrawn`.

**What the session does with a request** (`Local.RequestPermission`):

1. **It must name a call the stream announced.** Taken only for a tool
   call of the current turn that the stream showed, with that `call` id
   (or, where the agent's call carries none, exactly one pending call),
   whose name equals `tool` and whose canonical input's digest equals
   the request's, with no result yet, and whose tool is not
   `mcp__conductor__permission` itself. A Claude Code request whose call
   the stream has not yet announced waits, with no question asked, until
   the stream announces it (then it is checked as above), the turn ends,
   the child exits, the session stops, or `AnnounceWait` (10 s) passes;
   only then is it denied "Not a call this session is making." A waiting
   request counts against the bound and is never answered allow. An
   in-stream request (Codex, ACP) is judged at once: the driver hands
   events in order. One request per call: a second for the same call is
   denied "Already asked."
2. **The floor is its deny rules.** Conductor's one settings file
   (`claude-protocol.json`, or `claude-protocol-yolo.json`) carries a
   `Read(...)` and an `Edit(...)` deny rule for every path of the
   server's deny list (`session.DenyList`: the data directory, the
   configuration, the TLS keys, the hooks directory, the machine's
   directory), written at the server's start. "Deny rules block in every
   mode, including `bypassPermissions`" (permission-modes.md), they hold
   beside whatever the folder supplies, and they also keep an `@`
   reference from including such a file. The same file allows, so that
   they never ask, Conductor's own tools through which an agent tells
   Conductor about its own session's work, asks a person, or hands its
   work on within its own run (the guide, `report`, `set_state`, `ask`
   and an attempt's own task tools: `agents.ProtocolUnaskedTools`); a
   handoff reaches only a member of the session's own run, which acts
   on it under its own mode, and in a managed run is kept and delivered
   as a message is. They start only what the run's own definition
   starts on them and reach no record but the session's and its run's.
   A deny or ask rule of the person's or the folder's settings wins over
   these allows (Claude Code judges deny, then ask, then allow); every
   other tool asks as before.
   Conductor also denies, before
   any question, a file tool's call (`Read`, `Edit`, `Write`,
   `MultiEdit`, `NotebookEdit`, `Grep`, `Glob`) whose path is under the
   list, and a shell command whose text names such a path: "Conductor
   keeps agents out of its own files." The text names a path when,
   lowercased, a line continuation, its quotes and backslashes taken out
   and every `//` and `/./` made one `/`, it holds the path as the list
   spells it, with `~`, `$HOME` or `${HOME}` for the home folder, or
   relative to the session's folder where it lies inside it, as a word of
   its own. The copies beside a configuration or catalog file
   (`<folder>/*<name>*`) are named by a word holding the name in a file
   name whose folder is that folder, or, when the session's folder is
   that folder, a word with no folder at all (a word that is only a
   search pattern for the name is taken for the file). A `PreToolUse` hook on
   shell commands (`conductor notify --protocol-floor`, judging the
   command's text against the list by the same rule, the absolute
   spellings alone) is a second look, and denies nothing when it cannot
   read its list. **What the floor does not promise:** a command that
   computes a path (a variable other than `HOME`, a glob, a `cd`, a
   script) is not caught, and is asked like any other call, so a yolo session's commands can reach any
   file the person's account can read; the hook is a second look that a
   folder's own settings can switch off (`disableAllHooks`); a mod the
   person installed can still approve some calls a deny rule refuses
   (permissions.md); and the folder's own hooks and helpers run as the
   person's account, as they do in the terminal (of tool servers a Claude
   Code chat loads Conductor's alone: design 4). For Codex, Conductor's deny
   list judges a command's request and a file change's and nothing else; a
   request a tool server passes on is shown and answered, never judged;
   what Codex runs without asking, in its terminal or its chat, it runs. With row 12, what the operator's
   own typed `/command` changes (the conversation, the model, the agent's
   own settings) is the agent's, as it is in its terminal; row 12's
   by-hand checks state what `/clear`, `/model`, `/mcp` and a settings
   command do in a chat, and a name they find loading another tool
   server or changing the permission mode is sent with the mark. What the agent's
   program does with an operator's `@` of a file under the deny list is
   read and stated by row 12 before it is built (Row 12, Read and stated
   before).
   **A skill the agent runs on its own.** A call of the agent's own
   skill tool (Claude Code's `Skill`, by which the model runs a folder's
   command or a skill; Codex and the Agent Client Protocol have none:
   their skills are files the agent reads, its reads and commands asked
   as any other) is put to the operator only in a turn whose lines are all
   the operator's own or the run's. In every other turn it is refused,
   with no question and no entry: "Folder commands and skills run only
   from the operator's own line."
   A line is the operator's own when it was sent on the operator's own
   connection (the one that answers the chat's questions), relaying
   nobody. A line is the run's when a crew's run delivers it to its
   member as part of the run's own work: the member's prompt (also the
   one sent after its move to a chat), a task's line, a handoff from
   another member and a managed run's message, a decision's answer and
   what goes with it (a notice, a request for more information), the
   reminder that a done is no result, and the operator's line from the
   run's message bar, which only the operator's own credential can send.
   The engine marks those lines where it sends them; nothing in a line's
   text, a name or a request's body makes one the run's. The mark counts
   only on a line with no sender, relaying nobody, written to a session
   that is a member of a run, any run but a Brakeman turn's: a run a
   person launched, a provider's launch of a saved crew, a continuation,
   and a session an agent formed a crew around (from then on) alike. A
   Brakeman turn's lines carry no mark. Such a line can carry words that
   are not the operator's: another member's agent wrote a handoff, a
   person who may answer the run's decisions wrote an answer. That is why
   a skill call in its turn is asked and never run without the
   operator's own Allow once, as every other call of such a turn is.
   Nothing else is the operator's or the run's: a link's line, a relayed
   one, a line over the host link, an answer typed for someone, a
   people's chat message someone else wrote that the operator sends on
   (it goes for its author, as written), the Launch dialog's first
   message, Brakeman's, and every line of a session that is no run's
   member. A turn with no line at all refuses the call too.
   Every line that is not the operator's own is counted in the turn it
   is written into, as the run's or as foreign, and carried from a
   turn's end into the next turn's count with its class, however long
   ago it was written, until the agent says it took it by the message's
   own id while no turn runs (it opens the turn that counts it). Said
   taken while a turn runs (the agent may keep it for the next turn), or
   by no name (it may be another), it is carried once more and then let
   go; so is one that can no longer be said taken (its write failed, or
   the session no longer follows it), and one written to a child that
   ended is carried into the new child's first turn alone. Past the
   bound of lines kept, a line counts as foreign, in its own turn and
   the next. A line never written counts for nothing. So that every
   skill call reaches this check, the floor of a chat that asks holds an
   ask rule for each skill tool (`"ask": ["Skill"]`), which Claude Code
   judges before an allow from any source (the folder's, the person's, a
   launch's, an answer given in the terminal); a yolo chat's floor has
   none. What the model does next is asked as any call. Where the call
   is asked, it is asked as "Run a skill?", its line the skill's name,
   saying once that a skill can run the tools its own file allows
   without asking again; like every question it offers Allow once and
   Deny alone, and the operator alone answers it. Once allowed, the tools
   the skill's own file allows run without another question. The
   operator's own typed `/command` (row 12) and a Yolo chat are as
   before.
3. **The bound.** At most `MaxPendingPermissions` (8) open or waiting
   per session; past it, denied "Too many requests are waiting; this one
   was denied."
4. **The list.** Open permission requests are kept in a list of their
   own on the session, oldest first, apart from the attention's shown
   question, the agent's own question kept aside and the question a held
   turn holds over. Each has its own id, claim and kept result. While
   any is open, the attention shows the oldest one, of kind `permission`
   and source `protocol`, with no quick replies. No other setter
   replaces it or withdraws it: not the agent's ask or clear, a crew
   blocker's `TryAskID`, a decision's mirror (`TryAskDecision`),
   `WithdrawQuestion`, or a report of the turn. A question asked
   meanwhile is kept and shown once the list is empty; one withdrawn
   meanwhile simply goes. Answering or withdrawing the oldest shows the
   next. `waitsLocked` and `claimLocked` take a claim on any question in
   the list, not only the one shown. Each request has a `permission`
   entry carrying the question's id, the call, the tool, its plain
   words, the summary and the digest; the whole input is a part.
5. **The digest.** `inputSha256` is SHA-256 over the tool's name, a
   newline, and the input's canonical JSON (decoded with numbers kept as
   written, objects' keys sorted, no insignificant space), computed by
   the server from the bytes the agent sent. An input that does not
   decode cleanly (not UTF-8, a lone surrogate escape, a key twice) is
   denied "Conductor cannot show this call exactly.", so the digest is
   only ever of one form.

**Who may answer** (a default a maintainer may overturn): the operator
alone, that is the workbench token's own windows and an identity
provider's principal holding `admin`, through `permission_answer` on
the session's socket. Refused `not_answerer`, with the question drawn
without buttons: a share link's viewer of any role, a decision link, a
decide principal (it has no live connection, `docs/plans/decide-grant.md`),
Brakeman, the asking agent and its token. `AnswerAs` and `Submit` with
a question (a registered decision router's held answer, a provider's
`ext.Host.Submit`, a choice or a line), an `answer` message and a
decision link's or a run desk's text answer are refused
`ErrPermissionCard` for a question of source `protocol` and kind
`permission`: a router is told of the question as today
(`ext.Decision.Kind` `permission`) and its answer is recorded refused,
never applied. The terminal's own `permission` dialog (kind
`permission`, a screen's source) is answered as today; a share link with
control keeps answering it.

**The answer is bound where it is written.** `Local.AnswerPermission`
claims the question (the claim of `docs/protocol.md`, Answering a
question), then, under the session's lock and at the moment the verdict
is handed to the waiting request, checks: the question is still open
and this claim holds it; `call` equals the request's; `sha256` equals
the request's digest; the call has no result yet. Any difference answers
`stale_request` and leaves the request open. Who answered is recorded
first (the question's kept result, an activity entry); the `permission`
entry's `state` becomes `allowed` or `denied` only once the held request
has delivered the verdict (the POST's reply written, or `Reply`
returned); a verdict that could not be delivered (the POST already
gone) is recorded withdrawn.

**The choices.** `allow_once` and `deny` (with an optional message to
the agent, 500 bytes). The first cut offers no "always": Claude Code's
documented prompt result has none, and an agent's remembered decision is
a standing grant beyond the call. No mid-session change of the agent's
permission mode is offered (it is a control request documented in one
reference only); the mode is the terminal's. When "always" or a mode
change comes (a later row), it is the operator's alone, and anyone who
may answer may narrow.

**When nobody answers.** It waits. Where the agent would time out by
itself, Conductor answers deny first: `PermissionWait` is the bound in
effect for the agent less one minute (for Claude Code the MCP server's
`timeout` of 8 hours that Conductor writes, or the documented 30-minute
idle default where row 4 finds `--mcp-config` does not honour it); then
denied "Nobody answered in time." No timer ever answers allow.

**When the request ends otherwise.** Every open request is withdrawn or
answered deny, its entry closed with its words, and **its held request
answered at once**: a withdrawal the session makes answers the
`/permission` POST `{"behavior":"deny","message":"Withdrawn: answered
elsewhere."}` (which Claude Code drops for a call already decided), and
for Codex or ACP `Reply` sends the protocol's own cancel, so the held MCP
call returns and frees its slot. It is never answered allow. The ends:

- the agent withdrew it (an MCP cancellation of the held call, a Codex
  `serverRequest/resolved`, an ACP `$/cancel_request`, which protocol 1
  makes optional), or the stream shows the call's result (`ToolEnded`
  for its ref, which covers a `PermissionRequest` hook of the person's or
  the folder's settings deciding first, with or without a cancellation):
  withdrawn "Answered by the agent's own rules.";
- the turn ended (`TurnEnded`) with the request still open: withdrawn
  the same way;
- the turn was interrupted: withdrawn "The turn was stopped.", also where
  the request ends by itself (the ends above, its POST gone) after a Stop
  was given to the agent while it waited; for an
  ACP agent, Conductor sends `session/cancel` and answers every pending
  `session/request_permission` `{"outcome":{"outcome":"cancelled"}}`,
  not a `reject_once` selection, as tool-calls.md requires;
- the session's `Stop`, the server's stop, the child's exit: denied "The
  session ended before anyone answered.", before the child's input is
  closed;
- a move between ways is not made while any request is open (design 9),
  so none is carried;
- a managed attempt's requests are its session's: the next attempt is a
  fresh session, and nothing of an answered or open request carries
  into it.

A restarted server holds no request: the children ended with it, and an
answer that arrives after has no request to reach.

**Later, a boundary row of its own:** a managed run's permission request
as a durable decision record (a ledger migration, alone and first), then
its routing, the decide grant's surface and the phone's push. Not in
this plan (Out of scope).

### 8. Yardmaster on the protocol way (step 2)

Step 2's trust design is design 14, for the maintainers' approval: a
crew's member, like every session, starts in its terminal, where a
person answers its folder's trust as today; once the terminal shows the
agent's prompt with nothing typed, the engine moves it to a chat that
starts a new conversation and sends the member's prompt there. The
engine keeps holding `*session.Local` (`Launcher`, the lookup). What
changes, all through `Local`'s calls above:

- **The way of an attempt.** `LaunchSpec` gains `Way` (`"protocol"` or
  `""`), `"protocol"` when the run's way is Chat (the crew's `way`,
  fixed at launch: design 14). A member runs the protocol way
  only where its agent's installed version is qualified and its run's
  Runtime has pipes, else it stays in its terminal. A managed attempt's
  way is fixed at its launch; it starts in its terminal and moves at its
  prompt (design 14, How a member moves); a launch that resumes a
  conversation (`LaunchSpec.Resume`) moves on that conversation, never
  on a new one. No ledger migration: attempts are fresh
  sessions and the ledger keeps nothing new; the run's log says which
  way each attempt ran ("build, attempt 2: runs as a chat" or "in its
  terminal: this version of Claude Code can only run in its terminal").
- **A run keeps its Runtime.** A run offered to a registered Runtime
  stays there (design 2); its members stay in their terminals when that
  Runtime has no pipes, and the log says so ("in its terminal: the
  run's Runtime has no pipes").
- **Readiness is the session's answer.** `AwaitReady`
  (`internal/crew/run.go:2981`) holds at the trust question in the
  terminal as today, then the move waits for the prompt (design 14), then
  for `Local.Ready()`, bounded by `protocolReadyCap` (60 s); past it, the
  attempt goes on in a terminal started afresh on a new id, its prompt
  typed there (design 14's one fallback).
  Nothing is "typed anyway" into a chat (`readyCap`'s rule stays the
  terminal's).
- **A prompt is taken when the agent acknowledges it.** `promptWith`
  (`run.go:1764`) sends the role prompt or the task line (`taskLine`,
  `task.go:3230`) by `Submit` and waits for its `Finished`; the member is
  marked prompted at `Accepted`, never at a write. `Unconfirmed` is the
  attempt's uncertain boundary, as a typed line with no Enter is today:
  it waits for a person and is never resent.
- **A turn's end arrives with its kind.** `working` and `done` from
  `SourceProtocol` reach `OnActivity` (`run.go:2091`), and the
  attention's kind goes with them: `OnActivity` gains a `kind string`
  argument, through `session.Options.OnActivity` (`local.go:83`), the
  api's publisher interface (`publish.go:29`) and its implementer
  `Published.OnActivity` (`internal/hostagent/uplink.go:290`), the
  hosted hub's `OnActivity` and `OnLateActivity` (`internal/signal/hub.go:38-43`,
  called at `hosted.go:2100-2102`) and the server's wiring of them
  (`internal/api/server.go`). `OnActivity` hands no member to
  `startAfter` for a `done` of kind `KindInterrupted`, and sends no
  reminder for it.
- **Messages, handoffs and answers sent during a turn wait for its
  end.** `deliver` (`handoff.go:164`), a decision's applied answer
  (`typeAnswer`, `decisions.go:2937`), the done-without-result reminder
  and the decision wait's notices go through `Submit` with
  `UnlessWaiting`, which on a protocol session writes nothing and
  returns a zero result while a turn runs; the deliverer is woken at the
  turn's end and sends again, decision answers first, its bound (10)
  kept.
- **A turn interrupt distinct from Stop.** The chat's Stop is
  `Local.Interrupt`; it ends the turn and keeps the attempt, its session
  and its conversation. Stop, cancelling a task and pausing stay what
  they are (`docs/plans/agent-harness.md`, 8: distinct actions).
- **Only a task result and its checks finish a task.** A protocol
  turn's end finishes nothing, as a `done` does not today.
- **Brakeman's turns stay in the terminal way** (Out of scope); a
  session adopted by a crew keeps its way.

### 9. The move between ways

Only for a person's own session in the first cut, only when a turn has
ended or, as a fresh move, from a terminal that shows the agent's own
prompt (below, and design 14), in place: the Conductor session, its id,
its links, its people, its record and its listing stay. Never two
writers. The move is the only way a session becomes a chat.

**The route.** `POST /api/sessions/{id}/way {"to": "terminal" |
"protocol"}`, the operator's alone (`requireAdmin`, as Stop's
`DELETE /api/sessions/{id}`), refused on a switchyard. Pressed during a
turn, the move is noted and made at the turn's end (one move noted at a
time; a second press replaces it); the session says so in one line
("Moves to Chat when this turn ends."), and the `way` message tells
every viewer (design 6).

**Before the first reply, a fresh move.** A move to Chat that continues
the conversation is made only once the session's terminal has reported
a turn that ended (attention `done` from a source that reports turns,
`ReportsTurn`): there is then a conversation to continue, and the
agent's own program has run in that folder to its prompt. Before that a
press of Chat is sent all the same, and the route judges it by the one
admission of a fresh move (`admitFreshLocked`, `internal/session/opening.go`):
Claude Code, launched fresh with no first message, nothing written to
its terminal but the terminal's own replies to the program's queries
and answers to its startup questions, no question showing and no
attention asking, and the agent's prompt read by its shape on a whole
frame. Admitted, the move is made at once, to a fresh chat on a new
conversation. At a startup question it is refused `move_refused` "Its
terminal does not show the agent's prompt."; otherwise the move is
noted, "Moves to Chat after the agent's first reply.", and made after
it.

Every mouse report a viewer sends is something written, a pointer's
move among them: the server does not tell a move from other bytes.
Claude Code asks for every move at its prompt (any-event tracking), so
a pointer hovering over a fresh session's terminal would end its
opening, and turn a press of Chat into a move noted until the first
reply. The server says when that can happen (issue 1282): the session's
fresh fact (`internal/session/fresh.go`), sent as `fresh` on the welcome
and on every `way` message. It holds while the session runs on this
server in its terminal, has not ended, is not moving, has no crew, its
launch carried no first message and could ever start a fresh chat
(`freshCapable` in `internal/api/move.go`: the agent opens in Chat and
nothing of the launch refuses its chat for good, its fresh chat's own
start is built from it, and its version can be known at all: its
identity check on and its program not a relative path; a version not
yet known or qualified does not count), nothing was written to its terminal, and no
turn has begun in it. It reads no screen, prompt, question or
attention; the admission of a fresh move is unchanged. A first write
ends it and has every viewer told, off the writer's goroutine, by a
`fresh` message that says the fact alone, so that nothing else a window
shows (the way's line, a refusal) changes; a turn's beginning (latched
for the terminal), a crew and the end are told the same way, and a
move's commitment by the move's own way message; only a terminal
started anew (a fresh move's way back) brings it back, said by that
move's own way messages. While it holds, a page whose way is the
terminal keeps a pointer's moves with no button held from the program
(`withholdsMove`, `web/app/utils/terminalClipboard.ts`); presses,
releases, the wheel, drags, keys and pastes are sent as ever, and
xterm's own listeners still see the move (link hover). A standalone
Escape is named as that key (the `key` message, to an owner whose
welcome says `escapeKey`) while the session opens in Chat or its
terminal is fresh, so that it is never left the unresolved start of a
longer sequence that holds the fact: on a session launched to open in
Chat, its opening alive or over, the owner judges it as the startup
form's other keys (exempt where the form drawn offers it, answering its
question, a write anywhere else); on a session not launched to open in
Chat, always a write, which ends the fact. A Shell, an
agent with no chat, a crew's member, a resumed conversation and a
launch with an added folder or a first message are never fresh: hover
is reported from the start. An older server sends no `fresh`, and a
page then reports every move as before.

**A launch as Chat opens in Chat** (the opening, issue 1252). A person's
launch as Chat that carries no first message, of an agent whose catalog
listing says `opensChat` (Claude Code), starts in its terminal and moves
to a fresh chat by itself once the agent's own program draws its prompt,
by the same admission; the welcome and every `way` message say `opens`
while it does, and `opensShown` once its terminal is shown meanwhile (the
program asks a startup question Conductor recognises, or shows a screen
that is neither its prompt nor a question for a while). The server
delivers no message to that chat: the Launch dialog keeps the task as the
session's first line, in the launching window, and that window sends it
as an ordinary chat line once its connection has seen the move completed
(the way the chat's, no move under way), for the agent to expand where
its connection may send such a line, else back to the box. Something
written into the terminal meanwhile, an attention that asks a person, or
the chat's failed start ends the opening, and the session is a launch as
Chat of the older shape (below, its move noted for after the first
reply); the first line then goes back to the session's chat draft and is
never typed. A press of Terminal ends it with nothing noted. A launch
with a first message (an API client, the CLI), and an agent the listing
does not mark, are the older shape, unchanged.

While the terminal is shown with the line that says the move to come,
the window that holds the task draws it under that line as the person's
own row, the row the chat draws for a first line (picture, name, text):
two lines of its text at most, the rest cut with an ellipsis, the whole
text in the row for a screen reader and as its title on hover. The row
is text alone and takes no focus and no key; it goes when the task is
sent, goes back to the box, or the opening ends.

A first line leaves a running opening only on a confirmed end (the
session's own ended status, seen by its view) or the server's removal
(the events stream's `removed`), never because a list does not name the
session: a poll answered from before the launch omits it. A session
removed while the window's stream was down keeps its unsent line in the
window's memory until a reload. A change of the window's workbench
token (set, changed or forgotten: another person may hold the window)
clears every first line and every opening's mark at once, before the
sessions' list read with the new token; a launch takes the credentials
at its press, sends nothing when they change before it is sent, and
keeps nothing for a session whose answer came after a change.

**Made only when all hold at the moment of the move**, else it stays
noted and the line says why in one sentence:

- the session is a server session (not hosted), a person's own (no
  crew), not ended;
- its agent's catalog entry has a protocol, its driver's `Moves` is
  true, and the installed version is qualified (for a move to Chat);
- its launch arguments name no added folder and no flag a chat sets
  itself (design 4: told before anything is stopped, in design 13's
  words); a crew member with either stays in its running terminal
  (design 14);
- the agent's conversation id is known and resumable
  (`Info.AgentSession`), read **at the move** from the session (the
  stream's latest `session_id` for a chat, the hook's latest report for
  a terminal), never a remembered one;
- the turn has ended: a chat's last `turn` entry is an `end` and no
  message waits for its acceptance; a terminal session's attention is
  `done` from a source that reports turns, with no question open and
  nothing typed held;
- no work the agent started still runs after the turn, for a chat: its
  stream reports none (`Background(false)`), and a move to the terminal
  waits while it does. A terminal's group always holds the agent's own
  helpers (its MCP servers among them), so nothing there holds a move to
  Chat: what the agent left running in its terminal is ended with its
  process (never doubled), and the move says so, on the switch before it
  and in its notice after;
- no permission request is open and no submission waits.

**The steps**, in the session's own order:

1. The session marks itself moving: every submission, answer and
   interrupt is refused `moving` until the move ends.
2. It stops the current child (a chat's input closed, then `Stop`; a
   terminal's `Stop`) and waits for its exit and its group's end: the
   old process proven gone, never a timer (I1).
3. The conversation stays this session's throughout: `takeConversation`
   finds it held by a live session (the registry's `Holders`), so no
   other resume can take it meanwhile.
4. It starts the other way through the same Runtime, folder, binding
   (`docs/plans/capacity.md`: a resume keeps its login binding) and
   environment, with the session recipe's `ResumeArgs` of the id read in
   the conditions (`SwapWay`, built on the parts `createLocalSession` and
   `NewLocal` already have: the terminal's screen watchers and pump are
   started by a function both call, and a chat's child is started with
   the argv of design 4). A chat's child reads the same setting sources
   the terminal program read; a terminal's start is today's.
5. It broadcasts `status` and the `way` control message; viewers draw
   the other view. The terminal's ring and screens begin empty with the
   new process. The transcript stays, with a `notice` entry at the
   boundary: "Moved to the terminal." or "Moved to Chat. Earlier
   terminal messages are not shown here, and commands left running in the
   terminal were stopped."
6. If the new start fails, the session tries once to resume the way it
   came from; if that fails too, it ends with both failures' words, and
   the conversation stays resumable with Resume.

**Per agent:** Claude Code by its documentation (sessions.md, above) and
a by-hand observation in row 5's acceptance, both directions, before
its `Moves` is set; Codex after its own observation in row 10; an Agent
Client Protocol agent only where its session id is shown to be its
native one. A resume of a Claude Code session running as a background
session attaches to it or exits 1 (sessions.md); Conductor never starts
one with `--bg`, and a resume that meets one is refused "Another Claude
Code session holds this conversation."

**A resume after the session ended** (`POST /api/sessions/{id}/resume`,
or from history) starts the terminal way, as today: every session starts
in its terminal.

No live hand-off of a running turn, and no fork: a fork makes a second
conversation, and a hand-off of a running turn makes two writers.

### 10. Another machine, sync, history and export

- **Hosts.** Server sessions first. `conductor host` offers the terminal
  way only, and a hosted protocol session is a later boundary row (the
  host link). Hosts never send TRANSCRIPT.
- **The switchyard.** A server's protocol session is published only to
  a switchyard whose `registered` says `transcript` (design 6), carried
  opaquely, as output is, and its viewers served by `peer.go` (design 6).
- **Sync** (a default a maintainer may overturn): a chat's transcript
  counts as captured output (`docs/plans/sync-seams.md`, What counts as
  terminal output: the bytes Conductor captured from a session). It is
  never handed to a provider, and the copied-output check sees all of it
  for as long as it is kept: every byte the driver captured is fed to
  the index as a source of its own, `transcript:<id>`
  (`Options.OnCaptured`, `internal/api/output_guard.go`), keeping what
  the transcript keeps (its ring and parts, 10 MiB) and pruned as
  entries and parts drop and when the session is removed, so a paste of
  anything the transcript still shows is withheld or cut as a paste of a
  terminal's would be. Nothing is added to any sync allowlist.
- **History** (a default a maintainer may overturn): the journal keeps
  today's kinds only, and its record gains no field. A chat's tool steps
  and file changes reach it as the activity entries they are
  (`tool_use`, `file`); the agent's words are not kept; what a person
  sent is never kept, as today (`internal/journal/record.go`, its
  package comment).
- **Export.** The transcript is not written to disk, so nothing of it is
  exported or left out.

### 11. The app's screens, first cut

- **The connection is split from the terminal.** A composable,
  `useSessionConnection`, holds what `TerminalView.vue` holds today: the
  transport, the control handling (`TerminalView.vue:573-648`), the
  requests (files, saves, Neovim, chat, answers). `TerminalView` becomes
  a consumer of its output and size; the page, the Files tab, the
  people's chat and the reply bar read the connection. The marks the
  browser tests read (`data-transport-state`, `data-cols`,
  `data-fit-passes`, the xterm DOM) stay where they are.
- **The header's switch: Chat | Terminal**, after the session's name,
  on every session of an agent whose entry has a protocol (`AgentInfo`).
  The side the session runs is selected; the other side moves the
  session (design 9), at once when the turn has ended, else at its end,
  with one line saying which; before the first reply a press is sent and
  the line says what the route answered. While a session opens in Chat
  its chat is drawn starting and Chat is selected; while its terminal is
  shown meanwhile, Terminal is selected and the line above the terminal
  says "Moves to Chat once <agent> is ready." Shown to a link's viewer as a label of
  the way, with no action. Below `sm` it is two items in More (the
  header keeps Back, name, People and More).
- **The chat**, `ChatView.vue`, in the body's main pane where
  `TerminalView` is: quiet by design.
  - What the person wrote, and what the agent wrote, through
    `renderMarkdown` (raw HTML never rendered) and `CodeBlock`.
  - A turn's tool steps folded into one line ("12 steps") that opens to
    the rows (`ToolStepRow.vue`: the tool and its summary in the code
    font, its status as `StatusMark`'s word; opened, its input and output
    read on demand by `transcript_get part`).
  - A file change as one line ("`main.go` changed.") that opens to a
    small diff (`InlineDiff.vue`: at most 40 lines of the part, no
    Monaco, and a link that opens the editor's diff tab).
  - While a turn runs, the steps' line reads "Working." No token counts,
    timings or ids on the surface; they are in the entries for later
    rows.
  - A `notice` as a one-line system message.
- **The permission question**, `PermissionQuestion.vue`, amber: what the
  call is in plain words ("Run a command?", "Change a file?", "Read a
  file?", "Use a tool?"), the exact command or path in one line of the
  code font that opens to the whole input, and **Allow once** and
  **Deny**. Allow once is enabled only once the whole input is drawn: a
  one-line input is drawn whole at once; a longer one once it is opened.
  The input and the summary are drawn as text, never applied:
  `utils/hiddenMarks.ts` holds the set of characters a person cannot see
  (`runOrigin.ts`'s `HIDDEN` classes, which it then imports from there,
  less the line feed, which is drawn as a line break), and every one is
  drawn as a visible mark of its own, its `\u` escape on a marked
  background, a carriage return as `\r`; when any is present, one line
  says "This call holds characters that are not shown as typed." The
  digest and the answer are over the bytes, not over what is drawn.
  Where the agent's request names its folder (Codex), the opened input
  shows it; where it does not, no folder is shown. For anyone but the
  operator: the question, and "Only the person who runs this server can
  answer."
- **The box to write in** is `ChatComposer`'s, bound to 4,096 bytes, its
  Send the work area's one filled button, with **Stop** (an
  `IconButton`, "Stop this turn" in its tooltip) while a turn runs. With
  row 12 it has no standing help line. Where the connection's welcome
  (or, after a move, its `way` message) says `expand`, the box is the
  operator's: its placeholder reads "Write to the agent. / for its
  commands, @ for a file." (on a phone, and for everyone else, "Write to
  the agent"); it sends the line with `expand: true`, and it alone does
  (the palette's line, the sidebar's reply and the terminal view's
  submit never send the word); `/` at the start opens a menu of the
  agent's own commands (at most eight rows: the name in the code font,
  its hint, the agent's words muted; Tab or Enter completes, Enter on a
  whole listed name sends at once, Escape closes and keeps the text;
  "Type a name to see the rest." when more were sent; "No command by
  that name. It is sent as you typed it." for none); `@` at a word's
  start opens a menu of files (the files the agent touched first, then
  the folder's as typed, through the session's file requests; a pick
  writes `@<path> `; "Finding…", "No file matches.", "More files match.
  Keep typing."; a name with a space, a quote or a hidden mark is listed
  and cannot be picked: "Type this path yourself: its name has a space
  or a mark."); and a mention outside the folder says, while it is in
  the box, "<path> is outside <folder>. The agent attaches it without
  asking." Without `expand`, while the line begins with `/` or names a
  file with `@`, one line reads "Sent as plain text from a shared
  link." on a link's page. A driver with no mark keeps "Messages
  starting with `/` may run as the agent's commands." A message sent
  during a turn shows "Sends when the turn ends."; one not acknowledged
  shows "Sent, not yet confirmed.", never sent again.
- **People.** On every session's page, the people's chat and the roster
  are one rail item, **People** (the chat's panel already shows who is
  here), its sheet below xl too; `?tab=chat` and `?tab=people` both open
  it; its palette row reads "Open People". The wire's and the code's
  `chat` stay.
- **What stays.** Activity, Files, Changes, the reply bar for a question
  that is not a permission request (for one, the bar says "Answer it in
  the chat." and scrolls to it), Share, Stop session.
- **The note on the vendor's terms** is shown once, the first time a
  person presses Chat in this browser (kept in the browser's storage, a
  per-viewer convenience): "Chat runs the agent's own non-interactive
  mode with its existing sign-in; the agent's terms decide how that may
  be used and counted." with a link to the agent's site from its catalog
  entry, and under it: "In Chat the agent has Conductor's tools only;
  your own tool servers stay in its terminal." (#1118)
- **Other pages that draw a session.** The join page
  (`pages/join/[token].vue`), a run's join grid (`components/JoinCrewGrid.vue`),
  the yard and the roundhouse draw `ChatView` for a protocol session by
  `welcome.way`; a tile (`SessionTile.vue`) shows "Runs as a chat." and
  its last line of words, never an empty terminal.
- **Design rules.** Nuxt UI components; the brand palette; amber only
  for the question that waits on a person; the code font for tools,
  paths, commands and outputs; every new string one short plain
  sentence; nothing cut that must be read, nothing sideways at 1440 x
  900, 1280 x 720 and 390 x 844 (the phone's own chat design is later).
- **The stub agent that speaks the real wire.** `web/e2e/stub-protocol.mjs`,
  Node with no dependency, resolved by a new `@NODE@` placeholder in
  `renderConfig` (`web/e2e/server.ts:194-195`). It speaks Claude Code's
  stream-json as row 4's fixtures record it, scripted by a turns file
  the spec writes (`STUB_PROTO_TURNS`: prompts matched, words to stream,
  tool steps with their inputs and outputs, a file it really writes, a
  permission it asks for by calling `conductor mcp`'s `permission` tool
  as Claude Code would, how the turn ends) and held at a gate file
  (`STUB_PROTO_GATE`) so a spec holds a turn running through a seam,
  never a clock. It keeps its conversation in a file under its HOME by
  session id and takes `--resume`; the bash stub, in its terminal mode,
  resumes the same file, so a spec opens a terminal session, has one
  turn, presses Chat and back. Catalog entries in
  `web/e2e/conductor.e2e.json`: `claude-proto`, `asker-proto`,
  `proto-long`.

### 12. What a share link sees

A chat's viewer through a link sees what a terminal's viewer sees today,
as a chat: a view link and a control link alike see every entry (what
was written, tool steps and their outputs on open, file changes and
their diffs, permission questions with their state). A message that
answers a question shows no text to anyone but its sender (#364's
rule), and no typed answer is echoed to anyone. A control link may send
messages and press Stop, as it may type and press keys in a terminal
today. A control link's messages are sent as written, and it is not
sent the agent's commands (row 12). No link answers a permission request (design 7) or moves a
session (design 9). A decision link is a control link here. A decide
principal has no live connection and sees nothing of a transcript. The
Share dialog says, for a chat, in one sentence: "People with this link
can read the whole chat, including what its tools read and printed."

### 13. Errors and their words

Every string is one short sentence.

| Where | Words |
|---|---|
| `Input`, `resize` on a chat (`not_terminal`) | "This session is a chat: it has no terminal." |
| `interrupt` on a terminal session (`not_protocol`) | "Stop is for a chat; use the agent's own key in its terminal." |
| `interrupt` with no turn (`no_turn`) | "The agent is not working on anything." |
| the switch for an unqualified version | "This version of Claude Code can only run in its terminal." |
| a press of Chat at a startup question, before the first reply (`move_refused`) | "Its terminal does not show the agent's prompt." |
| the chat of a session that opens in Chat, while its agent starts (the agent's row) | "Starting <agent>…" |
| the line above the terminal of a session that opens in Chat, shown meanwhile | "Moves to Chat once <agent> is ready." |
| a start that never became ready (back to the terminal) | "Claude Code did not start a chat." |
| a signed-out agent (back to the terminal) | "Claude Code is not signed in; sign in from its terminal." |
| a line the driver cannot read | "Claude Code sent something Conductor cannot read; the session ended." |
| a line past the bound (`notice`) | "A step's output was too large to show." |
| a message not acknowledged (`unconfirmed`) | "Sent, not yet confirmed." |
| a message during a turn | "Sends when the turn ends." |
| a full queue (`too_many_requests` on `submit`) | "Too many messages are waiting." |
| the operator's box (row 12), its placeholder | "Write to the agent. / for its commands, @ for a file." |
| the `/` menu (row 12) | "Type a name to see the rest." / "No command by that name. It is sent as you typed it." |
| the `@` menu (row 12) | "Finding…" / "No file matches." / "More files match. Keep typing." / "Type this path yourself: its name has a space or a mark." |
| an operator's mention outside the folder (row 12) | "<path> is outside <folder>. The agent attaches it without asking." |
| a link's line that begins with `/` or names a file (row 12) | "Sent as plain text from a shared link." |
| a move pressed during a turn | "Moves to Chat when this turn ends." / "Moves to the terminal when this turn ends." |
| a move to Chat noted at the launch, before the first reply (#1174) | "Moves to Chat after the agent's first reply." |
| a move to Chat noted, or pressed, on a terminal that shows no turn and no turn's end reported (#1240) | "Moves to Chat after the agent's next reply." |
| a noted move that cannot be made (`move_refused`) | "A request is waiting for an answer." / "Background work is still running." / "A crew member's way is its run's." / "This agent cannot move its conversation yet." / "Sessions on another machine stay in their terminal." / "Sessions launched with an added folder stay in their terminal." / "This session's arguments hold <flag>; it stays in its terminal." |
| a move under way, the switch's line (#1239) | "Moving to Chat…" / "Moving to the terminal…" |
| a move under way, in a window opened during it, told no direction | "Moving…" |
| the session moving (`moving`): a press, a message, keys refused during a move | "The session is moving; try again in a moment." |
| a permission answer from a non-answerer (`not_answerer`) | "Only the person who runs this server can answer." |
| a permission answer that no longer matches (`stale_request`) | "This request changed or was answered." |
| an `answer` or a line naming a permission request (`permission`) | "Answer this request with its own buttons." |
| a request's entry, ended | "Answered by the agent's own rules." / "The request was lost." / "The turn was stopped." |
| what the agent is told when Conductor denies | "Conductor keeps agents out of its own files." / "Too many requests are waiting; this one was denied." / "Nobody answered in time." / "The session ended before anyone answered." / "Not a call this session is making." / "Already asked." / "Conductor cannot show this call exactly." / "This call's input is too large for Conductor to show it whole." / "This chat holds too many large requests to show another; Conductor declined it." / "Conductor lost this request." / "Withdrawn: answered elsewhere." |
| `transcript_gone` | "That part of the chat is no longer kept." |
| an older switchyard | "Chats are not published: the switchyard is older than this server." |
| another Claude Code session holds the conversation | "Another Claude Code session holds this conversation." |

### 14. Step 2's trust design

For the maintainers' approval (Decision before any builder, Step 2's
trust design). Written on 2026-11-25 against `main` at `f9268319`, and
revised the same day on `264d5993`, after
reading `internal/crew` (`run.go`: `promptWith`, `AwaitReady`,
`readyAt`, `heldWords`; `worktree.go`: `RepoRoots`; `commands.go` and
`continue.go`, where an attempt's worktree goes; `crew.go`'s `Yolo`;
`continue.go`'s `Recovered`), `internal/session` (`local.go`:
`TrustPattern`, `TrustAnswers`, `atPrompt`; `submit.go`:
`ErrTrustQuestion`; `move.go`: `SwapWay`, `MoveStarts`,
`CrewStaysWords`), `internal/catalog/defaults.go` (Claude Code's
`trustPrompt`, `trustAnswers`, `promptShape`), `internal/agents`
(`TrustArgs`, Codex's alone), `internal/api` (`sessions.go`'s yolo and
trust arguments, `dispatch_plans.go`'s `agentSelection`),
`internal/gitcli/run.go`, `docs/features.md` (the crews' trust entries
and the adapter matrix) and `docs/protocol.md` (the trust question).

**What a member does today.**

- A member starts as every session does, in its terminal
  (`createLocalSession`); a managed attempt in a fresh worktree of its
  own, `<crew folder>/.conductor/worktrees/<run>/<task>.<n>`
  (`commands.go:1237`, `continue.go:1040`), at its task's start commit.
- Claude Code's trust question is a startup question the screen watch
  knows by the catalog's `trustPrompt`: attention `needs_input`, source
  `trust`, its two answers as choices (`defaults.go:121-123`,
  `local.go:126-139`). While it shows, `AwaitReady` holds the prompt
  (`readyAt`, `run.go:3099`), `Submit` refuses text
  (`ErrTrustQuestion`), and the run log says where to answer it
  (`heldWords`, `run.go:2864`).
- Only a person answers it: a controller of the member's session (its
  page, the run page's chat, a control link, its terminal) picks a
  choice. No rule, router or timer does. "No, exit" ends Claude Code,
  and the member ends before its prompt.
- Claude Code takes no per-launch trust (`docs/features.md`, the adapter
  matrix), and asks even with `--dangerously-skip-permissions` (round
  4); Codex's per-launch override (`TrustArgs`) is applied only with
  yolo (`sessions.go:338-344`).
- Every attempt meets the question only until a person has trusted the
  repository once: Claude Code keys trust on the repository's root, and
  a worktree on its main checkout's root (below), so a Yes given in any
  attempt's worktree covers every later attempt, and every commit.

**What the vendor's pages say** (each read on 2026-11-25):

- Configure permissions, the sections on workspace trust and What runs
  before you trust a folder (https://code.claude.com/docs/en/permissions.md):
  trust is kept per repository root, covering the repository but not a
  repository nested in it; in a worktree, the main checkout's root;
  outside a repository, the starting folder and its subfolders. The
  dialog is shown in an interactive terminal session only, never in a
  `-p` or SDK run. In a `-p` run in a folder never trusted, the settings
  files' hooks, the `env` block, helper commands and a project skill's
  hooks are used, and `.mcp.json` servers connect without asking,
  approved or not; the project's allow rules and added directories are
  not used, nor a project subagent's own hooks. To keep a repository's
  content out of a `-p` run the page names the user source alone,
  `--bare`, `disableAllHooks` passed by `--settings` (a project's
  settings can turn the user's back on), and `disabledMcpjsonServers`.
- Security, Additional safeguards (https://code.claude.com/docs/en/security.md):
  in an interactive session the dialog shows in a folder not yet
  trusted, and `.mcp.json` servers have an approval prompt of their own;
  a `-p` run shows neither.
- Use Claude Code features in the SDK
  (https://code.claude.com/docs/en/agent-sdk/claude-code-features.md):
  the `user` source is the person's own settings, `CLAUDE.md`, rules,
  skills, commands and subagents; `project` is the folder's
  `.claude/settings.json` and its hooks, `CLAUDE.md` and rules up the
  parents, and skills, commands and subagents up to the repository's
  root; `local` is `CLAUDE.local.md` and `.claude/settings.local.json`;
  none named means all three. Managed settings, `~/.claude.json` and
  auto memory (one per repository, shared by its worktrees) are read
  whatever the sources.
- CLI reference (https://code.claude.com/docs/en/cli-reference.md):
  `--setting-sources` takes a list of `user`, `project`, `local`;
  `--strict-mcp-config` skips the servers of `.mcp.json`,
  `~/.claude.json` and plugins and loads only those `--mcp-config`
  names.
- How Claude remembers your project (https://code.claude.com/docs/en/memory.md):
  project rules are skipped without the `project` source; an import from
  outside the folder is asked about once per project in an interactive
  session, and where no dialog shows it loads only if already approved.
- Hooks (https://code.claude.com/docs/en/hooks.md): edits to a settings
  file's hooks are normally picked up during a session by a file
  watcher; the page says nothing of approving a changed hook.
- Permission modes (https://code.claude.com/docs/en/permission-modes.md):
  a session takes its mode from the `--permission-mode` flag, else a
  settings file's `permissions.defaultMode`, else the built-in default,
  which is `auto` for an interactive session (2.1.283 and later) and
  Manual for a `-p` run. `--permission-mode auto` works in `-p` where an
  administrator has not turned it off and the model and provider
  support it; otherwise the session starts in Manual. In `auto` the
  classifier runs what it judges safe and denies what it blocks, Claude
  being told why, until 3 blocks in a row or 20 in all, when it asks
  again; in a `-p` run a critical-path removal is denied, and the first
  read outside the working folders is not asked about.

What follows: trust is the person's, per repository, given once and
not asked again when the repository's hooks, `env` or settings change,
so a terminal in a trusted repository already runs whatever its commit
holds, with no question. A chat's child takes no tool server but
Conductor's own (design 4's `--strict-mcp-config`), so of a trusted
folder it reads what its terminal's next start reads: the hooks, the
`env` block and the instructions, with no question in either. In a
folder never trusted a `-p` start would read all of that with no
person having looked, which is why a member's terminal comes first.

**What the move already gives** (row 5): a person's session moves to
Chat after a turn that ended, and its child reads the setting sources
its terminal read in the same folder, with Conductor's tool server
alone (design 4). A crew member is refused (`CrewStaysWords`,
`internal/session/move.go:30`).

**The rule.** A crew member whose run says Chat starts in its terminal,
and a person answers its folder's trust there, as today. Once the
terminal shows the agent's own prompt with nothing typed into it, the
engine moves the member to a chat that starts a new conversation, and
sends its prompt there. A chat's child loads Conductor's own tool
server and no other (design 4).

**What a member has in a chat.** Conductor's own tools only: no other
tool server, the folder's `.mcp.json` servers and the person's own
alike (design 4, as issue 1118 makes it); the folder's instructions,
rules, skills and hooks as its terminal has them. A session
launched with an added folder keeps to its terminal (design 4). A crew that needs a folder's tool servers runs as Terminal.

**How a member moves** (row 9).

1. **At launch.** The attempt launches as today, in its terminal, its
   `LaunchSpec.Way` `"protocol"`. These keep it in its terminal from
   the launch, each said in the run's log: an unqualified version (the
   launch's answer is kept as the session's version gate, so the move
   never probes again), a Runtime without pipes (design 8), an added
   folder in its arguments, and an argument that is one of the chat's
   own flags (design 4: `chatArgsCheck`, its `ErrAddedFolder` and
   `OwnFlagError`; for a member the recipe's `StartArgs` excepted). A launch that resumes a conversation
   (`LaunchSpec.Resume`: a continued or recovered run's member, a
   member resumed by a person) is never moved fresh: step 3's second
   case.
2. **The wait for the prompt.** `AwaitReady` holds at the trust question
   as today. Then the engine waits, with no bound of its own
   (`readyCap` is not a Chat member's), until `Local.AtPrompt()`
   (today's `atPrompt`, exported: the whole frame uncut, Claude Code's
   `promptShape`, no numbered choice on it) holds and no question shows;
   then step 3. The sign is positive: the move never
   waits on the trust words being absent, and a screen that is not the
   prompt by its shape never moves it, numbered or not. In a folder with
   `.mcp.json` the terminal asks its own question about the folder's
   tool servers after trust, which Conductor offers no choices for: a
   person answers it in the terminal, and the member moves once its
   prompt shows, however long that takes. Today's rule types nothing
   into a screen that is not the prompt either. While the member waits
   at a screen that is not its prompt, the run's log says so once.
3. **The move.** Checked first, with the terminal still running, as
   design 4's move does for a person: the child's arguments
   (`chatArgsCheck` over `ClaudeArgs`) and the kept version gate. A refusal leaves the member in its running terminal, its
   prompt typed there by today's rule, with the refusal's words in the
   log. Then:
   - **A fresh launch:** `Local.MoveFresh(MoveStarts)`, the engine's
     alone (no route reaches it), refused unless the session is a crew
     member's launched `"protocol"` without `Resume`, nothing was typed
     and no question shows. **Nothing typed** means: no line was
     submitted to the session, no turn was reported, and no key of a
     person's reached the agent's text (`Local.PersonTyped` still open).
     A startup question's answer through its own choices, and keys a
     person typed while a screen other than the prompt showed, do not
     count: `PersonTyped` leaves them open. `MoveFresh` stops the
     terminal and proves its group gone (design 9, steps 1 and 2), then
     starts the chat's child with design 4's argv, the session recipe's
     `StartArgs` on a new id in place of `--resume`; `Info.AgentSession`
     becomes that id. The terminal's id is never resumed: it holds no
     turn. A refused `MoveFresh` leaves the member in its terminal, its
     prompt typed there by today's rule, with one log line saying why.
   - **A launch that resumes a conversation:** design 9's move
     (`SwapWay`), made by the engine at the prompt with nothing typed,
     the conversation the launch resumed standing for a first turn that
     ended. Its chat resumes that conversation; no prompt is sent, as
     today for a resumed member.
   - **The mode.** A member that is not yolo is started with no
     `--permission-mode` of Conductor's choosing. Where the person's
     settings set a `permissions.defaultMode`, the chat takes it, as its
     terminal does. Where they set none, the built-in default differs
     by the page: `auto` for the terminal, Manual for a `-p` run, so the
     chat asks the operator for what the terminal's classifier would
     have judged, as observed (below); should a later version's start
     given no mode report a mode other than these, the member's chat is
     started in the stricter of Manual and the mode the terminal's hook
     events last reported, which for a member moved before its first
     turn is Manual (none of Conductor's hooks has fired yet). A yolo
     member takes the catalog's `Yolo.Args`, as design 4.
4. **Ready.** `Begin`, then `Ready()` within `protocolReadyCap`, then
   the prompt through `promptWith` (design 8), marked prompted at
   `Accepted`. The prompt is never typed into the terminal.
5. **The one fallback.** A chat that does not start, or is not ready
   within `protocolReadyCap`: its child is ended and proven gone, and a
   terminal is started afresh (a new id by `StartArgs`, since no
   conversation exists to resume; its startup watch started again), its
   prompt typed there; both failing, the attempt fails with both
   failures' words. For a launch that resumed a conversation, the
   terminal is started again on that conversation (design 9's way
   back), and no prompt is typed.
6. **Later.** A later start of the attempt's chat (the input bound's
   restart, an interrupt without its receipt) resumes as row 4's does.

Why the prompt is enough for a member: I21's first reply exists so that
a person's move has a conversation to resume, and a member's chat
starts its own. What trust needs is the agent's own program to have
run in that folder to its prompt with every startup question answered,
which the prompt shows. Between the two starts nothing is typed, and an
attempt's worktree is its own. The cost is a second start of Claude
Code per attempt (a few seconds): the folder's `SessionStart` hooks run
twice, and the tool servers the person approved there run in the
terminal's start only. With row 9, I21 gains a clause ("or by the
engine's move of a crew member whose terminal shows the agent's prompt
with nothing typed"), and design 13's "Crew members stay in their
terminals." becomes "A crew member's way is its run's."

**The alternatives weighed.**

| Way | Why not |
|---|---|
| The move after the first turn ended, a person's rule | the task's first turn is most of an attempt's work, and it would run in the terminal |
| A chat from the first moment with the user's sources alone (`--setting-sources user --strict-mcp-config`) | it keeps the person's own settings, Conductor's MCP server and the floor; like every chat it has no other tool server, and beyond that it loses the project's `CLAUDE.md` or `AGENTS.md`, rules, skills, subagents, commands and hooks: a crew working without the repository's own rules of work, unlike the same member in its terminal |
| A chat from the first moment in a folder Conductor saw trusted before | Conductor's own copy of the agent's trust, seen only as a question answered or a start that asked nothing: stale once the person withdraws it, wrong for a copy of the agent with its own configuration folder; the agent's own file is never read |
| Trust given once per run by the operator at launch | Conductor's own folder trust, which this plan keeps out; Claude Code takes no per-launch trust, so a `-p` start would run the folder's hooks and `env` whatever Conductor recorded; pinned to a commit it is out of date at the next merge, pinned to the repository it is Claude Code's own trust again |
| The user's sources, with the folder's instructions passed by Conductor as a system prompt | Conductor would redo the agent's loading (imports, parents, rules) and still lose skills, subagents and commands |

**A default of Chat.** For crews, the crew's own choice: the crew editor
says "Members run as: Terminal | Chat", Terminal by default, and the
launch sheet and Dispatch's launch show it. No server-wide default in
this step. A person's own session has no default of Chat: a launch as
Chat opens in Chat (design 9), by the rule above for a member: its
terminal first, the agent's own prompt, then a fresh chat.

**What it asks of a launch.**

- The crew gains `way` beside `yolo` (`internal/crew/crew.go`): `"chat"`
  or absent, fixed at launch. The crew as launched, which the ledger
  keeps with the run (`Recovered` reads it), carries it, as it carries
  `yolo`, so a continued or recovered run keeps its way: no migration.
- A ticket's plan carries the way to the engine as row 9 builds it: the
  engine reads a launch's package strictly (`internal/crew/package.go`),
  so its reading of the way (a new package version read beside the
  old, or the way carried beside the package as `Planned.For` is) lands
  in row 9 before row 8's Dispatch writes it. Dispatch writes nothing
  for Terminal, so every existing package reads and digests as before;
  its launch compares the way as it compares `yolo`.
- `agentSelection` takes the way: for Chat its digest also covers the
  catalog's `protocol` (name and arguments) and the way, so a plan
  approved for Terminal is never launched as Chat, and a change of the
  protocol between attempts is `ErrAgentChanged`; for Terminal it is
  `main`'s.
- The run's log says each attempt's way and every fallback (below).

**What a person sees** (the run log's words, after the member's name
and attempt):

| When | Words |
|---|---|
| it moved | "runs as a chat." |
| a resumed member moved | "runs as a chat, on its conversation." |
| an unqualified version | "in its terminal: this version of Claude Code can only run in its terminal." |
| a Runtime without pipes | "in its terminal: the run's Runtime has no pipes." |
| launched with an added folder | "in its terminal: it was launched with an added folder." |
| an argument the chat sets itself | "in its terminal: its arguments hold `<flag>`." (design 13's words in the log's form) |
| the trust question shows | today's `heldWords`, then "; once answered, it moves to a chat at its prompt" |
| another screen than the prompt, once | "its prompt waits: its terminal shows something other than Claude Code's prompt; answer it there." |
| a person typed first | "in its terminal: a person typed in it first." |
| the chat did not start, or was not ready | "in its terminal: Claude Code did not start a chat." |
| a permission question | "asks to run a command: answer it on its session page." (its plain words, design 11) |

On the member's page the switch is a label, "Runs as a chat for its
run.", and the route refuses a person's move with "A crew member's way
is its run's." The crew editor says under its choice: "In a chat,
members have Conductor's tools only: no other tool servers, the
folder's or yours."

**The adversarial read.** The adversaries: the repository's own content
(its hooks, settings, `.mcp.json`, `CLAUDE.md`, a manifest file), a
ticket's text, another crew member.

- **Before trust.** What runs: git with no program the repository
  names (`internal/gitcli/run.go` sets `core.hooksPath` to the null
  device); a crew whose manifest is the repository's
  `conductor.manifest.json` runs its steps at the tree's commit, as
  today, by the operator's choice; Conductor's own MCP server and hooks;
  the agent's interactive start, which shows its dialog. No `-p` child
  starts in a folder before its terminal has shown the prompt.
- **A worktree of a trusted repository** is trusted at every commit:
  Claude Code's rule. A branch a member just changed can add a hook, and
  the next attempt's terminal runs it, as today. The chat loads the
  same, never more: of tool servers, Conductor's alone.
- **An added folder** never reaches a chat's child: a session launched
  with one keeps to its terminal, a chat's child being started in the
  session's own folder alone (design 4).
- **A move or a restart** re-reads the folder, as every process start
  does; Claude Code does not ask again for changed settings in either
  way, so a hook added during a session runs in the terminal's next turn
  and in a chat's alike. A folder's `.mcp.json` servers never start in a
  chat (design 4).
- **A permission request** is the operator's alone (row 6); the attempt
  waits, its run saying so, and nobody answering is a deny after
  `PermissionWait`. Conductor passes the member no mode: it takes the
  person's `defaultMode`, else Manual (step 3). A yolo member asks no
  one; in `auto`, where the person's settings choose it, the classifier runs
  what it judges safe unasked and denies what it blocks (Claude is told
  why; nobody is asked) until 3 blocks in a row or 20 in all, after
  which it asks through the permission question, a critical-path
  removal is denied, and a first read outside the working folders runs
  without the question a terminal asks; in Manual every call that needs
  approval reaches the operator. The floor's deny rules hold in every
  mode. A ticket's text that steers a member to change
  `.claude/settings.json` meets Claude Code's own question where its
  mode asks, and the operator; where it does not, it may write, and the
  hook runs in that member's next turn, whichever its way.
- **Another member** shares the repository's trust. With isolation
  `none` it writes the shared folder between a terminal's start and the
  move, and the chat reads the folder as it is then, as a terminal
  started then would.

**What it does not promise.** Protection from a trusted repository's own
content: the person's trust covers every commit and worktree of it. That
a hook a member adds is noticed. A folder's tool servers, or the
person's own, in a chat: a member there has Conductor's tools alone, and
a crew that needs them runs as Terminal. That `auto` asks the operator
what a person would have been shown in the terminal: a call it blocks is
denied, not asked. Anything about the main checkout's own local
settings, managed settings, `~/.claude.json` or auto memory, which the
agent reads whatever Conductor passes. Any agent but Claude Code: rows
10 and 11 state their own before they are declared.

**Tests** (Go race unless named):

- Row 8: `TestSelectionDigestNamesProtocolAndWay` beside row 8's two;
  `TestPackageWayOmittedForTerminal` (`internal/dispatch`: a Terminal
  plan's package is byte for byte `main`'s).
- Row 9 (`internal/crew` over `sessiontest.FakeProtocol` unless named):
  - `TestMemberMovesAtItsPrompt`: no move while the trust question
    shows; the trust question answered by its choice on the session
    page, and again by raw keys in the terminal, and the move is made
    once the screen is the prompt.
  - `TestMemberMoveNeedsThePromptShape`: the stub's question about a
    folder's tool servers, after trust, drawn as Claude Code draws it
    (rows with no numbers, a highlight's mark on one, a confirm footer,
    no rule pair under it) and in its several-server form (boxes to
    tick): it holds the move however long it shows, nothing is typed
    into it, the log notes the wait once, and the member moves once it
    is answered. Breaks if the move reads the prompt without the
    agent's prompt shape (a missing numbered choice alone) or takes the
    trust words' absence for trust.
  - `TestMemberChatStartsANewConversation`: the child's argv has the
    recipe's `StartArgs` on a new id, no `--resume`, and
    `--strict-mcp-config`; `Info.AgentSession` is that id; a member that
    is not yolo has no `--permission-mode`, a person's chat still
    `default`.
  - `TestMemberPromptOnlyInTheChat`: nothing is typed into the
    terminal; the prompt is sent once, as the chat's first message.
  - `TestMemberChecksBeforeStopping`: a member whose arguments hold one
    of the chat's own flags (`OwnFlagError`), or one launched with an
    added folder (`ErrAddedFolder`): one terminal start, the terminal
    never stopped, its prompt typed there, the log's line.
  - `TestMemberRefusedMoveStaysInItsTerminal`: a person's keys reach the
    prompt before the move: `MoveFresh` is refused, the same terminal
    process runs on, its prompt is typed once, the log's line.
  - `TestMoveFreshRefusedAfterInput` (`internal/session`): after a
    submission, a person's keys at the prompt or a turn, `MoveFresh` is
    refused; after the trust question answered by its choice or by raw
    keys, it is not; no route reaches it.
  - `TestMemberMoveFallsBackToATerminal`: a chat that never starts, and
    one never ready within `protocolReadyCap`, each give a terminal
    started afresh with its startup watch and the prompt typed there;
    breaks if it resumes the empty conversation.
  - `TestResumedMemberKeepsItsConversation`: a member resumed by a
    person and a continued run's member, each with a conversation: no
    `MoveFresh`; the chat's argv carries `--resume` of that
    conversation; `Info.AgentSession` unchanged; no prompt sent.
  - `TestChatPackageIsReadByTheEngine`: a Chat launch's package is read
    and launched as Chat; every existing package still is.
  - `TestCrewWayFixedAtLaunch`: the launched crew carries the way, and a
    recovered run keeps it. `TestTerminalCrewUnchanged`: a crew without
    `way` launches every attempt with `main`'s argv.
- vitest: `CrewEditor.test.ts`'s `membersRunAs`. Playwright:
  `crew-chat.spec.ts` gains a stub member that draws Claude Code's trust
  question first: held, answered on its session page, then moved, its
  prompt arriving in the chat.

**By hand, with the real agent** (the builder's, recorded in the pull
request):

- in a repository Claude Code has not trusted, a crew of two chat
  members whose first attempt asks and later ones do not;
- whether the terminal asks its question about a folder's tool servers
  again in each fresh attempt's worktree;
- the whole frame while that question shows (is the prompt's box drawn
  under it?), kept as the stub's fixture;
- whether an interactive start in a folder never trusted runs any of the
  folder's hooks before its dialog is answered.

Observed 2026-11-25: a chat's child, started with
`--strict-mcp-config`, started no server named in its folder's
`.mcp.json`. Observed 2026-11-25: a hook written into a trusted
folder's settings while a session ran was run by the terminal's next
turn, by a chat's next turn and by the terminal's next start alike,
with no question. Observed 2026-11-25 (Claude Code 2.1.332): given no
mode, a non-interactive start reported `default` and an interactive one
`auto`; with a default mode set in a settings file each reported that
mode.

**Size.** Row 8 gains about 2 hours (the package's way, the digest's
way), to 12; row 9 about 12 (the member's move with its checks before
the stop, the resumed member's move, the fallbacks, the package's
reading, the crew's way and its editor, and its boundary's review), to
28. A person's move refused for an added folder or a flag a chat sets
itself is built (#1126), outside these hours.

## Sign-in and the vendors' pages

**The rule Conductor keeps, every way, every agent.** Conductor runs
the person's own installed, unmodified program on their own machine,
with whatever sign-in that program already has. It never asks for,
stores or passes a vendor credential or token (it reads no
`setup-token`, no `auth.json`, no keychain, and passes none in the
environment it builds). It offers no vendor sign-in of its own: a
signed-out agent is told to the person in words that send them to the
program itself. It names itself honestly to the program (Codex's
`clientInfo.name` is `conductor`; the Agent Client Protocol's
`clientInfo` is Conductor's), and it sets nothing that names another
client. It runs no hosted agent and routes no agent's traffic through a
service.

**The pages the maintainers read before deciding**, each read on
2026-11-24. This plan quotes none of them, characterises none of them,
and draws no legal conclusion; which interfaces Conductor builds on, and
for which sign-ins, is the maintainers' decision (Decision before any
builder: answered for Claude Code on 2026-11-24).

- Anthropic: Claude Code, Legal and compliance
  (https://code.claude.com/docs/en/legal-and-compliance.md); Agent SDK
  overview (https://code.claude.com/docs/en/agent-sdk/overview.md); Run
  Claude Code programmatically (https://code.claude.com/docs/en/headless.md);
  Consumer Terms of Service (https://www.anthropic.com/legal/consumer-terms);
  Commercial Terms of Service (https://www.anthropic.com/legal/commercial-terms);
  Usage Policy (https://www.anthropic.com/legal/aup).
- OpenAI: Codex app-server (https://learn.chatgpt.com/docs/app-server.md);
  Codex non-interactive mode (https://learn.chatgpt.com/docs/non-interactive-mode.md);
  Sign in with ChatGPT, plan usage for open-source apps
  (https://developers.openai.com/siwc/token-sharing-open-source.md) and
  its quickstart (https://developers.openai.com/siwc/quickstart.md);
  Terms of Use (https://openai.com/policies/terms-of-use/); Using your
  ChatGPT plan in other apps and sites
  (https://help.openai.com/en/articles/20001542-using-your-chatgpt-plan-in-other-apps-and-sites).
- Google: Antigravity FAQ (https://antigravity.google/docs/faq.md).
- GitHub: Copilot CLI licence
  (https://github.com/github/copilot-cli/blob/main/LICENSE.md); Copilot
  CLI ACP server (https://docs.github.com/en/copilot/reference/acp-server).

## Events, orderings and invariants

**A chat's life:**

| From | Event | To |
|---|---|---|
| a terminal session at rest after a turn | the move: the terminal stopped, `StartPipes` returned, `Begin` called | `starting` |
| a crew member's terminal at its prompt, nothing typed | the engine's move (design 14): the terminal stopped, the chat's child started, a fresh launch's on a new id, `Begin` called | `starting` |
| `starting` | `Begin` returned nil | `ready` (`Ready()` closed) |
| `starting` | `Begin` failed, the shape check failed, a not-signed-in report, or `protocolReadyCap` passed | a person's move: the terminal way started again on the same id, with one sentence; a crew member's move: design 14's one fallback (a terminal started afresh on a new id, its prompt typed there; a resumed member's on its conversation) |
| `ready` | a queued message written, then `Accepted` | `in turn` once `TurnStarted` (attention `working`) |
| `in turn` | a permission request taken | `in turn` (attention `needs_input`, kind `permission`, the oldest open request shown) until answered or withdrawn |
| `in turn` | `TurnEnded` | open requests withdrawn, each held request answered; `ready` (attention `done`, or `done` kind `interrupted`); queued messages written in order; a noted move made if its conditions hold |
| `ready` | the move back | `moving`, then the terminal's start |
| any | `Stop`, the child's exit, a line it cannot read | open requests denied, then ended (an exit the session itself caused to restart a child is not an end) |

**Invariants**, each a sentence a test holds:

- **I1. One writer per conversation.** While a session's child runs, or
  while it is moving, no other session can start a process on its agent
  conversation: `takeConversation` refuses, and the move starts the new
  child only after the old one's exit and its group's end.
- **I2. A terminal session is unchanged where it matters.** With no chat,
  a terminal session's frames, attention, submissions and records, and
  the terminal's own components and DOM marks, are `main`'s; the only
  page changes are the People item and the header's switch, and the
  existing tests that change for them are the ones row 7 lists.
- **I3. Terminal-only calls never write to a protocol child.** `Input`,
  `Resize` and `ResizeWith` on a chat return `ErrNotTerminal` and write
  nothing; the connection stays open.
- **I4. A message is sent once.** A message is written to the agent's
  input at most once; it is marked accepted only by the agent's
  acknowledgement naming it (or, where the agent names none, by the
  next replay in write order), and one not acknowledged within
  `AcceptWait` is marked unconfirmed and never written again by anyone.
- **I5. Entries are in the stream's order.** Entries' `seq` rise by one
  in the order the driver handed the events, which is the order the
  agent's output gave them; a revision keeps its `seq` and takes a new
  `mark`.
- **I6. State before viewers.** Each event changes the session's state
  (attention, the questions, the ring) before any viewer is sent its
  frame, so a viewer that acts on a frame meets the state that frame
  shows.
- **I7. No screen rule fires on a chat.** Attention from
  `SourceProtocol` is never overridden or withdrawn by a rule that reads
  a screen.
- **I8. A permission request names a call the stream announced.** A
  request is taken only for a call of the current turn that the stream
  showed, before the request or within `AnnounceWait` after it, with the
  same name and input digest, not yet resulted, one per call; every
  other request is denied, and none waiting is ever answered allow.
- **I9. An answer reaches only the request it was given for.** A verdict
  is handed to a request only when the question, its claim, the call id
  and the digest all match and the call has no result, at the moment of
  the hand-over, after who answered is recorded; the request is recorded
  allowed or denied only once the verdict was delivered.
- **I10. Only the operator answers a request put to Conductor.** No
  share link, decision link, decide principal, router, provider,
  Brakeman or agent token reaches a verdict, by any transport, by a
  choice or by a line. A call the agent's own configuration (the
  person's or the folder's) allows without asking never reaches
  Conductor, exactly as it never reaches a person in the terminal.
- **I11. Nothing silent allows, and no request is left held.** No
  timer, bound, end, restart, move, withdrawal or cancellation ever
  answers a permission request allow; each answers deny, `cancelled`
  (ACP) or withdraws, with its words, and answers the held request at
  once, so no held call keeps a slot.
- **I12. A turn's end finishes no task.** A protocol turn's end, done
  or interrupted, never finishes a task or starts a dependent of a
  managed run; an interrupted turn starts no member of a legacy run.
- **I13. The transcript never leaves the machine, and the check sees all
  it keeps.** No sync document, provider call, export or journal entry
  carries an entry's text or a part; every captured byte reaches the
  copied-output index under `transcript:<id>`, kept as long as the
  transcript keeps it.
- **I14. A frame an older peer would close on is never sent to it.**
  TRANSCRIPT goes to a switchyard only after its `registered` said
  `transcript`; no host sends it.
- **I15. A view role writes nothing through the relay.** A relayed
  viewer whose role is not control passes only `hello`, `ping`, `chat`,
  `file_get` and `transcript_get`.
- **I16. The way a session runs is said.** `Info.Way`, the welcome's
  `way`, the `way` message and the run's log name it; a fallback says
  why in one sentence.
- **I17. Conductor holds no vendor credential.** No route, environment,
  record or log of a chat carries a vendor's credential or token.
- **I18. Open requests hold the attention.** While any permission
  request is open, the attention shows the oldest; no other question
  replaces or withdraws it, and every open one can be answered.
- **I19. Only the operator's own typed line is left for the agent to
  expand.** A driver whose protocol documents an as-written mark (Claude
  Code's `client_composed`) sets it on every message but one kind: a line
  the operator typed into a chat's box and sent from their own
  connection (the workbench's own, or an identity provider's principal
  holding `admin`, attached by the server's own viewer socket; never a
  link's, a relayed one, a host's peer's or a switchyard's), naming no
  question, on a session that is no crew member's. In that line the
  agent's own program attaches the files it names with `@` and runs a
  `/command` it begins with, as it does in its terminal. Every other
  message carries the mark, whoever caused it: a link's viewer's line,
  an answer or a choice, a line of the people's chat sent on to the
  agent, and everything Conductor composes or relays (a crew's prompt
  and task line, a handoff, a message, a broadcast, a decision's answer,
  a launch's first message, an extension's line). The agent's own
  commands are sent to that same connection alone. A driver with no such
  mark is declared only once its row states what its agent does with
  them, and its sessions' `verbatim` is false. Until the page sends the
  word (row 12, part 4), every message carries the mark.
- **I20. An open request's question never disappears, and an ended one
  is never drawn open.** An open request's entry and input part are
  never dropped, every replay carries every open request's entry, and a
  reconnect is sent every entry changed since the mark it holds.
- **I21. Every session starts in its terminal.** No launch, resume or
  constructor starts a session in the protocol way; a chat is entered
  only by a move from a terminal session that has had a turn that ended,
  or by a fresh move (a crew member of a Chat run, a person's launch as
  Chat, a person's press of Chat) from a terminal that shows the agent's
  own prompt, no question showing and nothing written to it but answers
  to its startup questions.

## The rows

Three steps, each usable by itself:

- **Step 1, Chat or Terminal for a person's own Claude Code session**
  (rows 1 to 7). At its end a person presses Chat on a Claude Code
  session after its first reply, works in the chat, answers its
  permission questions, and presses Terminal to go back.
- **Step 2, crews as chats** (rows 8 and 9). It waits for the
  maintainers' approval of its trust design, design 14, which carries
  its adversarial read. A start that is a
  chat from its first moment has no terminal behind it: no agent program
  has asked its own trust question there, and a `-p` start uses a
  folder's hooks, `env` block and `.mcp.json` servers without one
  (https://code.claude.com/docs/en/permissions.md, What runs before you
  trust a folder). Such a start would need the user's setting sources
  alone (`--setting-sources user --strict-mcp-config`, which keep out
  the project's settings files, `.mcp.json`, `CLAUDE.md` and rules,
  skills, and, by the agent SDK's page, its agents and commands:
  https://code.claude.com/docs/en/agent-sdk/claude-code-features.md;
  https://code.claude.com/docs/en/memory.md), or a design of its own.
  Design 14 takes the candidate: a member starts in its terminal to the
  agent's prompt, then moves. At step 2's end a crew whose editor says
  Chat runs its members as chats.
- **Step 3, more agents** (rows 10 and 11), each after the maintainers'
  decision on its agents. At its end Codex, then the first Agent Client
  Protocol agents, run as chats the way step 1 does.
- **Row 12, the operator's own `@file` and `/command` in a chat**
  (#1169). After step 1, beside steps 2 and 3. At its end the operator's
  own typed line in a chat goes for the agent to expand, with a menu of
  the agent's commands on `/` and of the folder's files on `@`, and every
  other message stays as written.

Each row is a unit of work built with the checks of its surfaces
(`docs/checks.md`) and leaves `main` green. Grouping into pull requests
follows `AGENTS.md`: **PR-A** is row 1 alone (a seam of the public
`ext`); **bundle 1** is rows 2, 3, 4 and 5, with row 3's relay allow
list a part of its own with an adversarial review of its own (the
links); **PR-B** is row 6 alone (who may answer); **bundle 2** is row 7,
which ends step 1 (the switch is mounted on the page only by row 7);
**bundle 3** is rows 8 and 9, after step 2's trust design; rows 10 and
11 are later pull requests; row 12's server parts are parts of their own,
each with an adversarial read of its own (what a message may make an
agent do, and who is sent the agent's commands). No row migrates the
ledger, and no row changes the journal's record.

Sizes are hours of one builder's work with its review and CI, from
comparable merged rows: a wire change across `internal/hostagent`,
`internal/notify` and `internal/api` of about 2,000 to 3,500 lines took
3.5 to 4 hours from first commit to merge (#978, #981); a new question
kind across `internal/catalog` and `internal/session` about a day
(#958); an end-to-end walk on existing seams about 8 hours (#1045); a
page's new flow of about 750 lines about 8 hours (#962); a bundle of
screens with its specs, several builders, about 5 hours of wall time
(#994). The times include waiting, so they are estimates.

| Row | Step | Title | Touches | Depends on | Boundary | Size |
|---|---|---|---|---|---|---|
| 1 | 1 | ext, proc, local, exttest, api: a child with pipes beside the Runtime, and its guard | `ext`, `ext/local`, `ext/exttest`, `internal/proc`, `internal/api/extruntime.go`, `internal/session/sessiontest/fakeruntime.go`, `docs/plans/runtime.md` (one sentence), `docs/repository-map.md` | none | yes (an `ext` seam): PR-A alone | 8 h |
| 2 | 1 | session: the protocol way against a fake child, the transcript ring with its marks and pinning, the message queue, the refusals | `internal/session`, `internal/session/sessiontest` (a fake protocol driver) | none (beside row 1) | no | 14 h |
| 3 | 1 | proto, session, api, hostagent, signal, web: TRANSCRIPT, the mark resume point, the registered word, the switchyard's viewers, a protocol submit through `Finished`, the relay's allow list | `internal/proto`, `internal/session` (attach), `internal/api` (`ws_viewer.go`, `ws_host.go`), `internal/hostagent` (`peer.go`, `uplink.go`), `internal/signal/hosted.go`, `web/app/utils/protocol.ts`, `web/app/utils/transport/`, `docs/protocol.md` | row 2 | the allow list: a part with its own adversarial review | 11 h |
| 4 | 1 | agentproto, agents, catalog, api, cli, notify, web: the Claude Code driver, its gate and fixtures, a chat's child, the hook reports dropped, the listing's fields, the stub agent | `internal/agentproto` (new), `internal/agents` (the protocol MCP config asset), `internal/catalog` (the field, Claude Code's entry), `internal/config`, `internal/session` (`PipesChild`), `internal/api` (`sessions.go`'s child start, `catalog.go`, `attention.go`, `output_guard.go`), `internal/cli` (`notify.go`, `mcp.go`'s listing), `web/app/utils/protocol.ts`, `web/app/composables/useSessions.ts` (`SessionInfo`, `AgentInfo`), `docs/protocol.md`, `web/e2e/stub-protocol.mjs`, `web/e2e/server.ts` | rows 1, 2, 3 | no | 14 h |
| 5 | 1 | session, api, proto, web: the move between ways, the connection split | `internal/session` (`SwapWay`, the terminal start extracted), `internal/api` (the move route), `internal/proto`, `web/app/utils/protocol.ts`, `docs/protocol.md`, `web/app` (`useSessionConnection.ts`, `TerminalView.vue`, the switch's component, not yet mounted), `web/e2e`, `docs` | row 4 | no | 14 h |
| 6 | 1 | session, api, cli, proto: the permission request | `internal/session` (the list, the binding, the withdrawals), `internal/api` (the route, `router.go`, `exthost.go`, `inbox.go`, `lane.go`, `compare_doors.go`, `guide.go`), `internal/cli` (`mcp.go`'s concurrent loop and the tool with its own client, `notify.go`'s `--protocol-floor`), `internal/agents` (the floor's settings assets), `internal/proto`, `web/app/utils/protocol.ts`, `docs/protocol.md` | rows 3, 4, 5 | yes: PR-B alone, adversarial read | 18 h |
| 7 | 1 | web: Chat, the switch mounted, the permission question, People, the other pages | `web/app` (`ChatView.vue`, `ToolStepRow.vue`, `InlineDiff.vue`, `PermissionQuestion.vue`, `utils/hiddenMarks.ts`, `utils/runOrigin.ts`, `utils/transcript.ts`, the session page, `pages/join/[token].vue`, `JoinCrewGrid.vue`, `pages/yard.vue`, `pages/roundhouse.vue`, `SessionTile.vue`, `utils/inspector.ts`, the palette's rows), `web/e2e`, `docs/features.md` | rows 5, 6 | no | 18 h |
| 8 | 2 | catalog, api, dispatch, web: the declaration on the Agents page, the digest and the package's way | `internal/catalog`, `internal/api` (`catalog.go`, `dispatch_plans.go`), `internal/dispatch` (the package's `way`), `web/app` (`utils/agentForm.ts`), `web/e2e`, `docs` | row 7; design 14 approved | no: design 14 carries step 2's adversarial read | 12 h |
| 9 | 2 | crew, session, api, signal, hostagent, web: Yardmaster on the protocol way, the member's move at its prompt, with a live crew | `internal/crew` (`crew.go`, `run.go`, `task.go`, `handoff.go`, `decisions.go`, `messages.go`, `runtime.go`), `internal/session` (`AtPrompt`, `MoveFresh`, `Options.OnActivity`), `internal/agentproto` (the fresh start's argv), `internal/api` (`runs.go`, `publish.go`, `server.go`, `chat_start.go`), `internal/signal` (`hub.go`, `hosted.go`), `internal/hostagent/uplink.go`, `web/app` (`CrewEditor.vue`, `CrewLaunchSheet.vue`, `DispatchLaunch.vue`), `web/e2e`, `docs/protocol.md` (run log rows, the crew's `way`) | rows 6, 8; issue #1118 (design 4's `--strict-mcp-config`) | yes: the member's mode and the move's refusals decide who answers a member's calls and who is prompted, a part with its own adversarial review | 28 h |
| 10 | 3 | agentproto, catalog, agents: Codex's app server | `internal/agentproto/codex.go`, `internal/catalog/defaults.go`, `internal/agents/codex.go` (`codexMCPEnv` gains `CONDUCTOR_PROTOCOL`), `web/e2e` (a second stub mode) | row 7; the maintainers' decision on Codex | no | 18 h |
| 11 | 3 | agentproto, catalog: the Agent Client Protocol client and its first native agents | `internal/agentproto/acp.go`, `internal/catalog/defaults.go`, `web/e2e` | row 7; the maintainers' decision per agent | no | 18 h |
| 12 | after 1 | session, agentproto, proto, api, hostagent, web: the operator's own typed line expanded, the agent's commands to the operator alone, the box's two menus | `internal/session` (`submit.go`, `protocol.go`, `transcript.go`, `local.go`, `move.go`, `commands.go`), `internal/session/internal/way`, `internal/session/sessiontest`, `internal/agentproto/claude.go`, `claude_decode.go` and fixtures, `internal/proto` (`control.go`, `way.go`, `transcript.go`), `internal/api/ws_viewer.go`, `internal/hostagent/peer.go`, `web/app/utils/protocol.ts`, `web/e2e/stub-protocol.mjs`, `docs/protocol.md`; the page's box (`ChatComposer.vue`, `ChatView.vue`, a menu of its own, `utils/transcript.ts`, `utils/transport/`, `composables/useSessionConnection.ts`) | row 7; the by-hand checks below | yes: the server's two parts each with an adversarial read; the page's parts after them | 30 h |

Step 1 (rows 1 to 7): about 97 hours. Step 2 (rows 8 and 9): about 40
hours, after its trust design is approved. Step 3 (rows 10 and 11):
about 36 hours. In all about 173 hours of builders' work.

**Built at the same time.** Row 1 beside row 2 (they share only
`sessiontest`, in different files; the second to merge rebases). After
row 2: row 3 beside row 4's driver work (both touch `internal/api`, in
different files; built in worktrees of their own feeding bundle 1's
branch); row 4's launch work lands after row 3. Row 5 after row 4; row 6
after row 5; row 7 after row 6. Rows 10 and 11 beside each other, after
row 7. Rows 8 and 9 after step 2's trust design. Row 12 after row 7: its
server's rule first, then the commands, then the page's three parts (the
`@` menu, the word sent, the `/` menu).

### Row 1: a child with pipes beside the Runtime, and its guard

**Scope.** `ext.PipeStarter`, `ext.PipeSpec`, `ext.Pipes` (design 2);
`proc.StartPipes` (two pipes, its own group, stderr counted and
dropped, `Stop` with grace then the group's kill, reaped before it
returns); the native Runtime's implementation; `guardPipes` in
`internal/api/extruntime.go`, guarded as `StartTerminal` is and its
`Pipes` wrapped as `guardTerminal` wraps a Terminal; `FakeRuntime`'s
script and `FakeTerminal`'s sibling `FakePipes`; `RuntimeExec`'s checks;
the boundary test's `runners` entry; one sentence in `runtime.md`'s Why
and what happens. **Must not touch** `internal/session`'s `Local`, the
existing `Runtime` methods.

**Tests.** Go race:
- `TestStartPipesArgvDirEnv` (`internal/proc`): the child sees exactly
  the argv, directory and environment; breaks if the parent's
  environment leaks in.
- `TestStartPipesReadsAndWrites`: a line written to stdin comes back on
  stdout; breaks if stdout is merged with stderr or buffered to the end.
- `TestStartPipesStopEndsTheGroup`: a grandchild that ignores SIGTERM is
  gone after `Stop`, within grace plus `StopKillWait`; breaks if only
  the leader is signalled.
- `TestStartPipesContextBeforeStart`: an ended context starts nothing;
  breaks if a process is left behind.
- `TestStartPipesStderrNeverBlocks`: a child that writes 64 MiB to
  stderr exits; breaks if stderr is not drained.
- `TestNativeRuntimeIsAPipeStarter` (`ext/local`): `local.Native()`
  implements it.
- `TestRegisteredPipeStarterIsOfferedPipes` (`internal/api`): a
  registered `FakeRuntime` with pipes is a `PipeStarter` through the
  guard, and one without is not; a `StartPipes` that panics is recovered
  and its error quieted; breaks if the check is made on the bare guard,
  if the guard forwards a method its inner Runtime lacks, or if the
  start runs under `extCall`'s wait.
- `TestRuntimeExecPipes` (`ext/exttest`, through `RunAll` with the
  native Runtime): the contract's checks pass.
- `TestOnlyTheRunnersStartOrSignalAProcess` (the boundary test, as it
  stands, with the new runner): breaks if `StartPipes` is used outside
  `ext/local` and the fake.

No UI. **By hand:** none. **Boundary:** a seam of the public `ext`,
PR-A alone. **8 h.**

- **As built** (#1104):
  - `proc.StartPipes` sends SIGKILL to what the child left in its
    process group at the child's own exit, before it is reaped, as `Run`
    and `Serve` do. `Done` closes once the child has exited and been
    reaped, those members having been sent SIGKILL first; it does not wait
    for them to be gone, so a later row that needs the group proven gone
    (I1's move) waits for that itself. `Stop` is a Terminal's (the child given its grace,
    then the group killed), its SIGTERM sent once whoever calls it, as a
    service's is. The standard error's count is `proc.Pipes.StderrBytes`;
    `ext.Pipes` carries none.
  - The child enters its folder as a terminal does, through
    `pty.StartDir`, exported for it. On a unix with no exit watch (other
    than Linux and macOS) the child is ended as soon as it starts and the
    start is an error, as `Serve`'s is. `internal/proc` does not build for
    Windows: it imports `internal/pty`, which does not.
  - The fake is `sessiontest.FakePipeRuntime`, a `FakeRuntime` that is a
    `PipeStarter` (a `FakeRuntime` alone is not), with the `Pipes` script
    and `FakePipes`. `ext/exttest`'s own `FakeRuntime` is unchanged and
    is no `PipeStarter`.
  - The guard also refuses a start that answers no `Pipes` and no error;
    one that answers `Pipes` and an error is refused with its error and
    the `Pipes` are stopped on a goroutine of the guard's. It takes a
    `Read` or `Write` that answers a count outside its buffer for the
    child's failure, as a panic is, for a terminal's too; the quiet walk
    walks `StartPipes` and every method of `Pipes`.
  - `RuntimeExec`'s checks run with the helper's new `pipes` mode, and
    add a stop after the child's exit to the two stops.

### Row 2: the protocol way inside the session, against a fake child

**Scope.** `session.Child`, `session.Protocol`, `session.ProtocolEvents`,
`session.Message`, `ToolStep`, `ToolResult`, `FileChange`, `Usage`,
`PermissionRequest` and `Verdict` types (the last two used in row 6);
the protocol way's state inside `Local` (no constructor starts in it;
row 5's `SwapWay` enters it, and the tests enter it through a
`sessiontest` seam); the read goroutine; `Ready`, `Interrupt` with its
`ErrNoInterrupt` restart, `Way`; the transcript ring with `seq` and
`mark`, parts, their bounds and the pinning of open requests (design
5); `SourceProtocol` in `ReportsTurn`, `KindInterrupted`; `Submit`'s
protocol branch with its queue and its bound, `ErrSubmitPending`,
`Finished` and `AcceptWait`, and its refusal of a permission question;
the refusals `ErrNotTerminal`, `ErrNotProtocol`; `Stop`'s order;
`Options.OnCaptured` fed; activity entries for steps and files;
`Background`. `sessiontest.FakeProtocol` (a driver whose events a test
hands in, and which records what it was sent). **Must not touch** the
terminal path (`pump`, the screen watchers, `submit.go`'s terminal
branch), `internal/api`.

**Tests.** Go race (`internal/session`):
- `TestProtocolSubmitIsAcceptedOnce` (I4): a message written once,
  `Entered` at `Accepted`; a second `Accepted` for it changes nothing;
  breaks if `Submit` writes again on a timeout.
- `TestProtocolUnconfirmedNeverResent` (I4): no `Accepted` within a
  shortened `AcceptWait` given through `Options`: `Unconfirmed`, and the
  fake records one write; breaks on a retry.
- `TestProtocolSubmitDuringTurnIsQueued`: a message sent during a turn
  returns `ErrSubmitPending` at once, is not written until `TurnEnded`,
  then is written once, in order with a second, and is not unconfirmed
  while it waits; breaks if `Submit` blocks or writes during the turn.
- `TestProtocolQueueBound`: the seventeenth queued message answers
  `ErrTooManyQueued`.
- `TestSubmitRefusesAPermissionQuestion` (I10): a submission whose
  `Question` names an open permission question is refused
  `ErrPermissionCard` before any claim, with `UnlessWaiting` and
  without; breaks if the claim is taken first.
- `TestProtocolRefusesTerminalCalls` (I3): `Input`, `Resize`,
  `ResizeWith` answer `ErrNotTerminal` and the fake records nothing.
- `TestProtocolTurnReportsAttention`: `TurnStarted` gives `working`,
  `TurnEnded` `done`, both `SourceProtocol`, `ReportsTurn` true.
- `TestInterruptedTurnIsNotDone` (I12): `TurnEnded("interrupted")` gives
  kind `interrupted`.
- `TestInterruptWithoutReceiptRestarts`: a driver answering
  `ErrNoInterrupt` makes the session end the child and start it again
  on the same conversation with a `notice`, the session still open;
  breaks if that exit ends the session.
- `TestProtocolAttentionIgnoresScreenRules` (I7): with every screen
  rule's trigger fed, a protocol `working` stays.
- `TestTranscriptOrderIsTheStreams` (I5): 1,000 events handed over by
  the fake driver, with a fake clock that runs backwards between some,
  give `seq` 1 to n in hand-over order, and a revision a new `mark` and
  the same `seq`; breaks if entries are ordered by time or a revision
  keeps its mark.
- `TestTranscriptBounds` (I20): past 1,000 entries or 2 MiB the oldest
  go; past a part's 256 KiB it is cut with its size; past 8 MiB of parts
  the oldest part answers `transcript_gone`; an open request's entry
  survives 1,000 later entries and 2 MiB of them, and its input part
  survives 8 MiB of later parts; once the request is answered both go on
  the next overflow.
- `TestTextCoalescedPerEntry`: 500 deltas in 50 ms give at most one
  revision per 100 ms, through a fake clock in `Options`.
- `TestStateBeforeViewers` (I6): a sink that reads the session's
  attention as each frame arrives always sees the frame's state; the
  event is held at a seam (`afterApply`) so the old order fails every
  run.
- `TestPromptThatAnswersCarriesNoText`: a submission naming a question
  makes a `prompt` entry with `answers` and no `text` for every viewer.
- `TestProtocolStopClosesInputFirst`: the fake records `CloseInput`
  before the child's `Stop`.
- `TestProtocolCapturedReachesOnCaptured` (I13): every captured byte
  reaches `Options.OnCaptured`.
- `TestProtocolToolStepsAreActivity`: a tool step and a file change make
  the activity entries `tool_use` and `file` the hook mappers make.
- `TestReadIsNotBlockedByARequest`: after an in-stream `Permission` the
  fake's next event is applied before any answer; breaks if
  `Permission` waits on a person.
- I2: no existing test file of `internal/session` changes.

No UI. **By hand:** none. **14 h.**

**As built, row 2** (#1105; `internal/session/protocol.go`,
`transcript.go`, `internal/session/internal/way`,
`sessiontest/fakeprotocol.go`):

- The protocol way's types live in `internal/session/internal/way`, a
  package that imports nothing of the session, and `session` names each
  of them (`session.Protocol = way.Protocol`, and the rest): the
  session's own tests import `sessiontest`, so its `FakeProtocol` could
  not import `session` to implement them.
- A test enters the way with `sessiontest.EnterProtocol(local, start)`
  (`start` a `session.ProtocolStart`, `FakeProtocol.Start` for the
  fake), which the session registers as it loads; nothing else enters
  it. The terminal's process is left as it was, quiet: row 5's
  `SwapWay` stops it first. A `Begin` that fails, or a child whose
  output ends before it is ready, leaves the session in its terminal.
  `Begin` is bounded by `protocolReadyCap` (60 s).
- `Submit` queues every message, Conductor's own too, and answers
  `ErrSubmitPending` at once. A message is written once nothing is under
  way: no turn running, no message written and not yet acknowledged or
  unconfirmed. `Finished` is told `Entered` at the acknowledgement and
  `Unconfirmed` with `ErrUnconfirmed` ("Sent, not yet confirmed.") past
  `AcceptWait`. A message whose sender no longer stands when its turn
  to be written comes is never written; its entry's state is
  `withdrawn`, a state the plan's list did not have. A reply's claim on
  its question is taken as it is queued and resolves the question as
  its write begins.
- Keys of every kind (`Input`, `AnswerInput`, `AnswerAs`, through
  `input`) and `Resize`, `ResizeWith` answer `ErrNotTerminal`; rows 3 and
  6 turn an answer to a question into a message. `LastLine`,
  `ScreenRead` and `BracketedPaste` answer empty, `LastOutputAt` the
  last event's time, `ProcessDone` the child's.
- `KindInterrupted` is set by the protocol way alone: `ValidKind` does
  not take it, so no report from outside carries it.
- A permission request (`ProtocolEvents.Permission`) is taken into the
  transcript as an open entry with a question id, held with its input,
  at most `MaxPendingPermissions` (8, the ninth denied with the bound's
  words); it is withdrawn by `PermissionWithdrawn`, by the call's
  `ToolEnded` and by the turn's end, and denied by `Stop` (before the
  input closes) and by the session's end. It is not shown in the
  attention yet, and nothing answers it: row 6.
- `Info` does not yet carry `way`, `protocol` and `verbatim` (row 4);
  `Local.Way`, `Ready`, `ProtocolName` and `BackgroundWork` say them.
- The tool steps and texts the session follows at once are bounded at
  1,000, the oldest no longer followed past it.
- A line the driver cannot read ends the child and the session with the
  notice "The agent sent something Conductor cannot read; the session
  ended.": the agent's own name in it is row 4's. A child started again
  says "The agent was started again to stop its turn."

### Row 3: the wire

**Scope.** Design 6 whole but `permission_answer` (row 6) and `way`,
`noted`, `moving` and `move_refused` (row 5): TRANSCRIPT and its bounds;
`transcript_get`, `interrupt`, the resume point by `mark` with the open
requests first, `welcome`'s fields, the error codes; the protocol replay
in `AttachWith`; dispatch in `ws_viewer.go`, with a protocol submit
answered through `Finished`, its queue's refusal, and the read loop free
past the enqueue; `peer.go` serving a published server session's
viewers by the session's way, the same submit rule, and `not_protocol`
on a terminal session; `Registered.Transcript` set by the server;
`Uplink` publishing a protocol session only to a switchyard that says
it; `DecodeRelay` and `limitFor`; the relay's allow list; the browser's
dispatch (`transport/base.ts`: a TRANSCRIPT frame to `onTranscript`, the
new messages on `TerminalTransport`) and types; `docs/protocol.md`'s
rows. **Must not touch** the session's way code beyond `AttachWith`, the
app's pages.

**Tests.** Go race:
- `TestTranscriptFrameBounds` (`internal/proto`, with
  `testdata/transcript-max.json`): the largest entry fits
  `MaxTranscriptEntry`, the largest page and part fit `MaxTranscript`,
  one byte past is refused by `Decode`.
- `TestTranscriptGetBounds`: `reqId` 1 to 32 for `transcript_get` and
  `interrupt`, `limit` at most 100, `name` of the closed set.
- `TestTranscriptRelayable`: `DecodeRelay` takes TRANSCRIPT.
- `TestRegisteredOmitsTranscript`: an older server's `registered` byte
  for byte without the word.
- `TestReplayAfterResumePoint` (`internal/session`): `transcriptAfter`
  naming mark 40 replays every entry whose mark is above 40, a request
  that was withdrawn and a tool that ended during the drop among them
  (drawn ended, not open or running), after `ready` and the activity and
  chat replays, then live; a point the ring no longer covers sends the
  newest within 256 KiB with `more`; an open request's entry is sent
  first whatever the point and the budget (I20).
- `TestTranscriptGetInFlight` (`internal/api`): a fifth request in
  flight answers `too_many_requests`; a page of a dropped range answers
  `transcript_gone`.
- `TestInterruptRoles`: a view role's `interrupt` answers `read_only`,
  a control's reaches the driver.
- `TestQueuedMessageFreesTheSocket` (`internal/api`): with the turn held
  at the fake's gate, an `interrupt` sent after the `submit` is answered
  `interrupt_ok` before any reply to the submit; `submit_ok` arrives
  only after `TurnEnded` and `Accepted`; nothing waits on
  `submitTimeout`; breaks if the read loop is held by the submission.
- `TestQueuedSubmitBound` (`internal/api`): the seventeenth `submit`
  queued during a turn is answered `error{too_many_requests}`.
- `TestNoTranscriptToAnOlderSwitchyard` (I14, `internal/hostagent`): a
  protocol session is not published to a switchyard whose `registered`
  lacks the word, and Settings' line says so; with the word, its frames
  pass.
- `TestUplinkServesProtocolMessages` (`internal/hostagent`): a peer of a
  published protocol session gets the entries after its
  `transcriptAfter` once `ready` arrives, a `transcript_get` with `part`
  returns a `part` page, a control peer's `interrupt` reaches the driver
  and a view peer's answers `read_only`; breaks on an unconditional
  refusal in `peer.go`, or a `peer.attach` that drops `transcriptAfter`.
- `TestHostRefusesProtocolMessagesOnATerminal` (`internal/hostagent`):
  `interrupt` and `transcript_get` to a terminal session answer
  `not_protocol`.
- `TestRelayAllowListForViewRoles` (I15, `internal/signal`): every
  CONTROL `t` of `proto` (listed from its constants, so a new one joins
  the test) is refused for a view role but the five; breaks if the old
  deny list is kept.
vitest: `transport/base.test.ts` gains `transcriptFrameDispatched` (a
TRANSCRIPT frame reaches `onTranscript`; an unknown type is still
dropped) and `transcriptChunked` (a chunked frame reassembled).
Playwright: none yet (row 5). **By hand:** none. **Boundary:** the
relay's allow list is a part with its own adversarial review (links).
**11 h.**

**As built, row 3** (#1106; `internal/proto/transcript.go`,
`internal/session/transcriptwire.go`, `internal/api/ws_viewer.go`,
`internal/hostagent/peer.go` and `uplink.go`, `internal/signal/hosted.go`,
`web/app/utils/transport/base.ts`, `docs/protocol.md`, Chat sessions):

- The TRANSCRIPT frame is 0x0B, as planned, listed last. A part's piece
  carries its bytes in `data` as base64, at most 95 KiB of them (96 KiB
  in base64 would pass the frame's 128 KiB), with `kept`, the bytes the
  owner keeps of the part, which the plan's list did not have: a reader
  reads on until it. A page holds what fits the frame
  (`proto.TranscriptPageRoom`), fewer than asked when they would not.
- An entry's words are sent as valid UTF-8 with their control
  characters but tab and line break dropped, so that each encodes to at
  most two bytes; an entry is cut to fit 12 KiB only past the session's
  bounds, which `TestTheLargestEntryIsTheFixture` shows never happens at
  them. The largest is a prompt (`testdata/transcript-max.json`, which
  that test writes with `CONDUCTOR_WRITE_FIXTURE=1`).
- The live frames go out in `sendApplied` after the attention and the
  activity, read from the ring under the session's lock: an entry
  revised twice is sent as it stands, never older than a viewer's
  replay. The replay's pages carry no `reqId`, and each says `more` when
  it left a change out; a mark the transcript never gave counts as none.
- "In flight" is a reply not yet written to the connection
  (`Subscription.sendThen`): four of them, the fifth `too_many_requests`.
- `interrupt` is taken off the read loop, one at a time per connection
  (`Local.InterruptAsk`), its link checked as it is acted on; on a host
  it waits for the host to vouch for its server first, as a key does.
- `transcript_get` on a terminal session answers `not_protocol` in
  words of its own, "This session runs in its terminal: it has no chat."
  (the plan gives words for `interrupt` alone). Both new messages are
  read strictly.
- The switchyard's word: a chat is not published to a switchyard whose
  `registered` lacks it (`hostagent.ErrOlderSwitchyard`, the plan's
  words, which go into the session's activity line and the publication's
  why); and on such a connection no TRANSCRIPT frame is relayed and a
  chat's viewer is refused, for a session that becomes a chat after it
  was published (row 5's move). Settings' own line for it is a page's
  change, left to the rows that change pages.
- The relay's allow list (`signal.viewAllows`) passes CONTROL whose `t`
  is one of the five, and refuses every other frame, a control that does
  not parse among them; the deny list's `laneRequest` went with it.
- The welcome's `noted` and `permissionAnswer` are rows 5's and 6's; the
  sessions listing's `way` is row 4's.

### Row 4: the Claude Code driver

**Scope.** `internal/agentproto` with `Names`, `Check`, the Claude Code
driver (`claude.go`: the argv of design 4 with exactly one `--settings`,
`--strict-mcp-config` once (#1118) and no `--setting-sources`; the stream's events
mapped to `ProtocolEvents`, the `system` task events to `Background`;
`Begin` with `initialize` alone; `Send` as a stream-json user message
with `client_composed: true` and a ref the replay names, matched in
order where the replay names none; `Verbatim` true; `Interrupt` by the
control request, `ErrNoInterrupt` without the receipt capability; the
line skip past `MaxProtocolLine`; the 8 MiB input count; the version
gate at `MinVersion` (at least 2.1.248) and the shape check; the
not-signed-in detection); the catalog field and its validation, Claude
Code's built-in entry, and `AgentInfo.protocol` (read-only, from the
catalog route); `SessionInfo`'s `way`, `protocol` and `verbatim` in the
three places; the protocol's MCP config (`claude-protocol-mcp.json`,
`timeout` 8 hours) as an asset; `session.PipesChild`; the start of a
chat's child for a session (`internal/api`, the piece `SwapWay` calls in
row 5) through `StartPipes`, with `CONDUCTOR_PROTOCOL=1` and the
environment without `TERM`; `conductor notify` sending nothing for a
hook payload with `CONDUCTOR_PROTOCOL` set, and the attention and events
routes dropping hook-shaped reports for a protocol session; the
copied-output feed `transcript:<id>`; the recorded fixtures under
`internal/agentproto/testdata/claude/` (taken by hand from a real run at
`MinVersion`, with every account, organisation and email field removed);
the stub agent `stub-protocol.mjs`. Until row 6 the permission tool and
the floor are not passed, and a call that needs approval is denied by
Claude Code itself (documented: Manual `-p` with no host "is denied
unless something approves it"). **Must not touch** the terminal way's
launch, the launch route, the app's pages.

**Tests.** Go race:
- `TestClaudeArgvIsTheDocumentedOne` (`internal/agentproto`): the argv
  of a chat's child and of a yolo session's, element for element; breaks
  if `--bare`, `--permission-prompt-tool stdio` or `--setting-sources`
  appear, if `--permission-mode` is missing, if `--strict-mcp-config` is
  missing or twice (#1118), or if `--settings` appears more than once.
- `TestClaudeSendIsVerbatim` (I19): a sent message (`@<data dir>/x` and
  `/help`) reaches stdin with `client_composed: true` and the text
  unchanged; breaks without the field.
- `TestClaudeReplayNamesTheRef` (I4): a replay carrying the written
  `uuid` is that message's `Accepted`; with the fixture's form where it
  carries none, replays match writes in order; breaks on a time match.
- `TestClaudeFixturesReplay`: each recorded fixture fed to `Read` gives
  its expected events (a turn with words, a tool step with its result, a
  file edit with counts, background work, a result with usage).
- `TestClaudeUnknownEventsIgnored`: an event type and a field the
  fixtures lack change nothing.
- `TestClaudeLineBound`: a line of 16 MiB plus one is skipped to its end
  with the `notice` and the session reads on; a line that is not JSON
  ends `Read` with its error.
- `TestClaudeGate`: a probed version below `MinVersion`, or none, keeps
  the session in its terminal with its sentence; a stub that answers no
  `initialize`, or fails the shape check, goes back to the terminal well
  inside `protocolReadyCap`; the account-free fixture's answers pass the
  shape check; a first `result` with the authentication error ends the
  child and goes back.
- `TestClaudeInterruptWithoutReceipt`: a stub whose `system/init` lacks
  `interrupt_receipt_v1` gives `ErrNoInterrupt`; breaks if SIGINT is
  sent.
- `TestClaudeInputCountResumes`: past 8 MiB written, the next turn's end
  ends the child and resumes the same id.
- `TestFixturesHoldNoAccount`: no fixture holds an email-shaped string
  or an `account` object.
- `TestNoVendorCredentialInEnvOrRecord` (I17, `internal/api`): a chat
  child's environment, `Info`, the session's record and the server's log
  hold no `ANTHROPIC_*`, `CLAUDE_CODE_OAUTH_TOKEN` or `OPENAI_*` value
  Conductor put there, and no credential file's path.
- `TestChatChildThroughPipes` (`internal/api`): the child starts through
  `FakeRuntime`'s `StartPipes`, never `StartTerminal`, in the terminal's
  folder, with `CONDUCTOR_PROTOCOL=1` and no `TERM`.
- `TestOldTranscriptTextIsStillOutput` (I13, `internal/api`): text a
  chat captured more than `ScrollbackBytes` back, still in its
  transcript, is judged output by the copied-output check under
  `transcript:<id>`; once the transcript drops it, and when the session
  is removed, it is pruned; breaks if the transcript is fed as `ring:`.
- `TestProtocolSessionIgnoresHookReports` (`internal/cli`): with
  `CONDUCTOR_PROTOCOL` set and a `PermissionRequest`, `Stop` and
  `PostToolUse --files` payload on stdin, the test target receives
  nothing; breaks without the check.
- `TestProtocolSessionDropsHookShapedReports` (`internal/api`): a
  `needs_input` kind `permission` report and a `file` event with the
  agent token on a protocol session leave the attention and Activity
  unchanged, while a `--ask` report is taken.
- `TestCatalogProtocolValidated` (`internal/catalog`, `internal/config`):
  bounds, an unknown name refused by `agentproto.Check`, `{}` turning it
  off, `inherit` and a clone carrying it; `AgentInfo` shows it.
vitest: none. Playwright: none (row 5 carries the first chat spec).
**By hand, with the real agent:** record the fixtures; a chat child of a
real Claude Code started for a session whose terminal reached its
prompt, one turn with a tool; whether the MCP server's `timeout` in a
`--mcp-config` file raises the idle window (design 7's
`PermissionWait`), written in the row's pull request. **14 h.**

**As built, row 4** (#1107; `internal/agentproto`, its fixtures in
`testdata/claude`, `internal/session/pipes.go` and `protocol.go`,
`internal/api/chat_start.go`, `attention.go`, `output_guard.go`,
`web/e2e/stub-protocol.mjs`):

- `ClaudeMinVersion` is 2.1.331, the version the fixtures were recorded
  from (a real run in a throwaway repository, seven messages; the account,
  plan and sign-in fields, every path and every minted id removed). Two
  fixtures are hand-built from the documented shapes and say so:
  background work (a 150-second MCP call was not moved to the background
  in print mode, so no run showed task events) and a signed-out start.
- What the run showed that design 4 does not say: the `initialize`
  answer carries a `capabilities` list of its own without
  `interrupt_receipt_v1`, which only `system/init` carries, and
  `system/init` comes after the first message and again at each turn's
  start: the driver reads the receipt there, and `Interrupt` answers
  `ErrNoInterrupt` before it. The replay carries the `uuid` written (the
  undocumented fact holds) and not `client_composed`. Events the pages do
  not list: `command_lifecycle`, `tool_progress` heartbeats every 30 s of
  an MCP call, `system/thinking_tokens`, `system/commands_changed`; fields:
  `api_message_id`, `wire_*`, `tool_result_meta`, `tool_use_meta`,
  `model_usage_since_last_result`, `pending_user_dialog_requests`. Each
  `assistant` line holds one block. The interrupt's receipt is
  `{still_queued: []}` and its turn ends `error_during_execution`,
  `aborted_streaming`. `total_cost_usd` counts the child's life (a resumed
  child's earlier calls too): a turn's cost is the difference, none for a
  child's first turn.
- The MCP `timeout` (by hand, row 6's question): in one `--mcp-config`
  file, a server without one was aborted by the idle check at 30 s, one
  with `"timeout": 300000` was kept to its answer at 150 s. A
  `--mcp-config` file's `timeout` raises the idle window as `.mcp.json`'s
  does; `claude-protocol-mcp.json` sets 8 hours.
- The argv: the permission tool and the floor's one `--settings` are
  passed only with `ClaudeLaunch.PermissionHost` (row 6 sets it); until
  then a chat's argv has no `--settings`. A terminal argument that is one
  of the chat's own flags (`--settings`, `--setting-sources`, `--bare`,
  `--strict-mcp-config`, `--permission-mode`, `--resume`, the stream
  flags), or one of its documented short forms (`-p`, `-r`, `-c`, alone,
  in a cluster such as `-cp`, or as `-r<id>`), refuses the start. `NoMCP` leaves the MCP config out when the
  server's MCP is off, as a terminal's launch does. With #1118 the argv
  ends its MCP part with `--strict-mcp-config`: a chat's child loads
  Conductor's own tool server and no other, a launch's own
  `--mcp-config` refused with the chat's other own flags (`TestChatChildLoadsConductorsToolServerAlone`
  in `internal/api` holds the start's argv with the server's MCP on and
  off).
- The driver mints a UUID per message (the session's refs are hex) and
  maps the replay back to its ref; where a replay names none, the oldest
  written. Begin waits at most `ClaudeInitWait` (20 s) for the initialize
  answer. A request the child makes of Conductor is answered as not
  supported. Lists it keeps: 64 pending sends, 256 denied calls, 1,000
  calls and 1,000 streamed texts followed, 256 background tasks.
- The start of a chat's child (`Server.chatStart`, which row 5's
  `SwapWay` calls): the terminal's launch leaves what it starts from in
  memory (`chatLaunch`: the Runtime, the folder, the agent as launched,
  the launch's arguments, model and yolo, the terminal's environment
  without TERM and COLORTERM, with NO_COLOR=1 and CONDUCTOR_PROTOCOL=1),
  gone with the session. The first start checks the probed version
  (`agentproto.Qualified`) and the session keeps the answer, so a later
  start (a restart's) never waits on a probe that may come late; the
  initialize answer's shape check, with its version, guards every start.
  Each builds `ClaudeArgs` on the conversation it is
  given and starts through the Runtime's `StartPipes` under the start's
  context. A start refused, a child that answers no initialize or fails
  the shape check: the session stays in its terminal.
- Past 8 MiB written, the driver calls `Restart` as the turn's result
  arrives, before the session hears of it; the session's new
  `Local.RestartProtocol` restarts at that turn's end, so a message queued
  during it goes to the new child alone, with the notice "The agent was
  started again on the same conversation: its input reached its bound."
- A driver's Read error may name its end (`EndNotice`): Claude Code's
  unreadable line is told in its words, a signed-out agent by the
  driver's own notice ("Claude Code is not signed in; sign in from its
  terminal.") and the child ended; going back to the terminal from a chat
  is the move's (row 5).
- The stream is read leniently: each line must be a JSON object, and a
  field the driver reads is taken only when its value is of the type it
  reads it as; a field of another type is as if absent, never the end of
  the read.
- The copied-output feed: each piece the transcript keeps is a live
  source of its own, `transcript:<id>/<seq>/<part>`, fed as the transcript
  keeps it (cut at 256 KiB), pruned when the ring lets the entry or the
  part go (`Options.OnTranscriptPiece`, `OnTranscriptDropped`) and when the
  session is removed: a chat's text is output exactly as long as the
  transcript keeps it. A single live source of the transcript's size would
  have let an old entry's text go while a flood of parts was still within
  it.
- The attention and events routes drop a hook-shaped report from the
  agent token on a chat (kind `permission`, `turn: true`, a `file`,
  `tool_use`, `tool_denied` or `error` event): `200 {dropped: true}`,
  noted once in the activity. `Info` carries `way`, `protocol` and
  `verbatim` (the session's own struct, `internal/session/info.go`; the
  app's types in `composables/useSessions.ts`); the catalog route's agents
  carry `protocol`; a save and a clone check it with `agentproto.Check`,
  and a clone takes the source's.
- `web/e2e/stub-protocol.mjs` speaks the recorded shapes (`--version`
  prints 2.1.331; environment switches for a missing or bad initialize
  answer, a signed-out start, a held turn, no receipt), and
  `TestStubProtocolSpeaksTheDriver` holds it to the driver.

### Row 5: the move between ways, and the connection split

**Scope.** Design 9 whole: `Local.SwapWay`, the terminal's start
extracted from `NewLocal` (called by both), the route and its body
bound, the move noted during a turn and made at its end, the condition
of a first turn that ended, its refusals (a chat's background work
among them; a terminal's is ended with its process, and said), the
boundary notices, the one retry and the end with both
failures' words; `way` (with `noted`), `moving` and `move_refused` in
the three places, and the welcome's `noted`; `useSessionConnection` and
`TerminalView` as its consumer; the switch's component with its states
(mounted on the page by row 7); Claude Code's `Moves` set once the
by-hand observation is recorded. **Must not touch** a crew member's
session, a hosted session, the journal's record, the launch route.

**Tests.** Go race:
- `TestMoveNeedsAFirstTurn` (I21, `internal/api`): a move to Chat on a
  terminal session that has reported no ended turn answers
  `move_refused` with "Chat opens after the agent's first reply."; after
  a `done` from a turn source it is made.
- `TestMoveWaitsForTheTurnsEnd`: pressed in a turn, the move is noted
  (the `way` message with `noted` sent to every viewer, and in a new
  viewer's welcome) and made at `TurnEnded`; with a request open, with a
  submission pending, with background work running: it stays noted with
  each one's sentence; pressed away, `noted` clears.
- `TestMoveProvesTheOldProcessGone` (I1): the new child starts only
  after the old child's exit and its group's end, held at a seam
  (`afterOldExit`) so starting earlier fails every run.
- `TestMoveReadsTheIdAtTheMove`: an id the stream changed after the
  first move is the one resumed on the move back.
- `TestMoveKeepsTheSession`: id, links, viewers, people's chat, record
  and listing unchanged; `Info.Way` changed; the `way` message sent; a
  `notice` at the boundary.
- `TestMovingRefusesActs`: a submission, an answer and an interrupt
  during the move answer `moving`.
- `TestMoveRefusedForACrewMemberAndAHost`.
- `TestMoveFailureTriesBackOnce`: the new start fails, the old way is
  resumed; both fail, the session ends with both failures' words.
- `TestMoveIsTheOperators`: a link's and an agent token's request
  answer `401`; a body past 64 bytes is refused.
- `TestEverySessionStartsInItsTerminal` (I21): a launch, a resume of an
  ended chat and a resume from history all start the terminal way.
- `TestWayMessageBounds` (`internal/proto`).
vitest: `useSessionConnection.test.ts`'s `oneConnectionForBothViews`;
`switchState.test.ts` (which sentence the switch shows: before the first
reply, during a turn, noted, refused).
Playwright: `chat-move.spec.ts`: a stub terminal session's first turn,
then a move through the route to a chat (the page's welcome reads
`protocol` and its transport receives TRANSCRIPT), then back (the bash
stub resumes the same file and shows the earlier turns); pressed during
a turn held at the gate, the `way` message's `noted` arrives and the
move is made at the turn's end.
**By hand, with the real agent (the acceptance):** a Claude Code
session's first two turns in its terminal, moved to Chat through the
route, a turn there, moved back, the terminal shows the chat's turn in
its context; recorded in the pull request, and in `docs/features.md`
with row 7. **14 h.**

**As built, row 5** (#1108; `internal/session/move.go`, the terminal's
start in `local.go`, `internal/api/move.go`, `internal/proto/way.go`,
`web/app/composables/useSessionConnection.ts`, `utils/switchState.ts`,
`components/WaySwitch.vue`, `web/e2e/chat-move.spec.ts`):

- `Local.SwapWay(to, MoveStarts)` moves the session at once when it is at
  rest, else notes it with its sentence; the noted move is tried again
  after every event the protocol way applies and every attention change
  (a turn's end, a done, a request closed, the work ended, the message's
  turn ended). `MoveStarts` carries both ways' starts (the chat's child,
  `Server.chatStart`; the terminal again, `Server.terminalStart`: the
  agent's command, its recipe's `ResumeArgs` on the conversation, and the
  launch's other arguments, environment and folder, kept in `chatLaunch`,
  at the session's size), the group's proof (`Gone`), the driver's words for a
  failed start (`Words`) and the seam `AfterOldExit`. The conversation is
  read after the old process is gone, the latest the session holds.
- The terminal's start is `startTerminal`, NewLocal's and the move's; the
  session's process is held where a move back replaces it (`termProc`),
  the pump reads the process it was started with, and a pump whose
  terminal a move stopped (a later `termGen`) does not end the session.
  The terminal's watchers are stopped for the move and given a blank
  screen on the way back (`PatternWatcher.Renew`; the startup questions'
  watch is not renewed: a first turn has ended), the ring is emptied
  (`Ring.Reset`). `Info.Command` stays the launch's.
- I1: the old way is stopped with no lock held (a chat's input closed,
  then `Stop`), its exit and its output's end waited for, then its process
  group proven gone: `proc.GroupGone` (the runner's, which the session asks
  through `session.GroupGone`: the session signals no process itself)
  sends signal 0 to the group until none is in it, or until every member
  left has exited (a zombie, where nothing reaps orphans: a server that is
  process 1 with no init; read from /proc on Linux, the kernel's list of
  the group on macOS), and SIGKILL once to what the old process left there
  (its number is not reused while a member is in it). The way back from a
  chat's start that failed proves that child's group gone the same way. A process that reports a
  group and a move given nothing to prove it gone ends the session in
  words of the move's own ("The agent's earlier process did not end; the
  session ended."). Only a native session moves: a Runtime other than this
  machine's group is not the server's to look at, so it is refused "This
  agent cannot move its conversation yet."
- Where the plan said nothing in the terminal's process group but the
  agent's own process: not built, and design 9 now says what is. Claude
  Code keeps the MCP servers it starts (Conductor's among them) in its
  group for its life, so that check would refuse every move. The
  terminal's condition is the hook's done, no question, nothing held, no
  submission; stopping the terminal ends its group, so work left there is
  ended, never doubled, and the person is told: the switch's line before
  a move to Chat at rest says "Moving to Chat ends what the agent left
  running in its terminal.", and the boundary's notice and activity line
  after it "Moved to Chat. Earlier terminal messages are not shown here,
  and commands left running in the terminal were stopped." (#1169; it said
  "Turns made in the terminal are not shown here. What the agent left
  running in its terminal was ended." before). A chat's
  background work (its driver's task events) holds a move to the terminal
  ("Background work is still running.").
- The `way` message gains `why` (at most 200 bytes), beside the plan's
  `way`, `protocol` and `noted`: the noted move's sentence, and the
  sentence of a move that went back. A failed start's words where the plan
  has none: "The chat did not start." and "The terminal did not start.".
- The route answers `200` with `{way, noted?, why?, moving?}`, `409
  move_refused` with the words, `409 moving`, `413 too_large` past its 64
  bytes; on a switchyard and for a hosted session `409 move_refused`
  "Sessions on another machine stay in their terminal." A Stop during a
  move cancels what the move waits on (its start among it), nothing is
  started after it, and the session ends stopped.
- A message that reaches a chat as a move begins is refused `moving` under
  the lock the move begins under (and a terminal's submission likewise,
  once it has its turn), and the way that is left finishes what waits on
  it (a message queued or written and not acknowledged) with `moving`, its
  claim let go, before its child stops. A child started again (an
  interrupt without its receipt, the input's bound) starts with no
  background work of the old one's, and clears a restart asked for at the
  turn's end. A question answered through Conductor tries the noted move
  again, so its sentence becomes the turn's.
- A chat whose agent says it is not signed in goes back to its terminal
  on the same conversation with the driver's sentence (the driver's
  error says so, `BackToTerminal`), when it came into the chat by a move;
  the session does not end.
- `agentproto.Moves(name)` is the driver's word; Claude Code's
  (`claudeMoves`) is set on the by-hand observation below.
- A session that becomes a chat while published to a switchyard whose
  `registered` lacks `transcript` is published no longer, its line in
  `proto.OlderSwitchyardWords`.
- The app: `useSessionConnection` holds the transport, the welcome's and
  the `way` message's way, `noted` and `why`, the listeners of output,
  controls, TRANSCRIPT and close, and every request; `TerminalView`
  makes one and is its consumer (its exposed methods go through it, and
  it exposes it as `connection`), its terminal reset when the way
  changes and, back in the terminal, its fit asked again (the session
  refused every resize while it was a chat). Its root says
  `data-session-way`, `data-way-noted`, `data-welcomed` and
  `data-transcript-frames`; no page changed. `switchState` gives the
  switch's side, whether it may be pressed and its line, in the plan's
  words, and `pressFor` what a press sends (the selected side takes a
  noted move back); `WaySwitch.vue` draws it, mounted by row 7.
- The e2e stub, on `chat-move.spec.ts`'s own server alone (the suite's
  shared catalog is unchanged): a copy of the Claude Code stub,
  `claude-proto`, declares `claude-stream-json`; the bash
  stub execs `stub-protocol.mjs` (by `STUB_NODE`, the suite's node) when
  started with `-p ... --input-format stream-json`, says the version
  `STUB_CLAUDE_VERSION`, holds a terminal turn on `stub hold` until its
  `.hold` file says `stop`, and notes each resume in `<id>.resumed`; the
  protocol stub appends each chat turn to the same transcript, and
  `STUB_PROTOCOL_CHILD=1` leaves a process of its own in its group.
- **By hand, with the real agent.** Observed on 2026-11-24 on a development build of this branch, with real Claude Code 2.1.332 on its smallest model in a scratch repository. Before any reply, the move to Chat was refused with "Chat opens after the agent's first reply." After two terminal turns (a made-up word to remember, then a read of a file), the move through the route was made within about two seconds: the listing said the way, the Activity said "Moved to Chat. Turns made in the terminal are not shown here.", the terminal's process was gone, and a new child ran the agent's print mode with the stream-json flags and a resume of the same conversation, on pipes with no terminal, in a process group of its own. In the chat the agent named the word; a read arrived as a tool entry, running and then done, before the answer; a write was denied by Claude Code itself at once, the turn ended and nothing waited. Moved back, Claude Code resumed the conversation with the chat's turns in it, and asked in the terminal it listed what it had been asked in the chat. A move pressed during a terminal turn, while the turn showed a permission question, was noted with "A request is waiting for an answer."; after the question was answered the turn ran on, and the move was made two seconds after its end. A background command the agent had started from the terminal did not hold the move, and was ended with the agent's process: the move's notice now says so. A longer chat turn stopped with the interrupt ended as interrupted, and the next message was answered.

### Row 6: the permission request

**Scope.** Design 7 whole: `POST /api/sessions/{id}/permission` (agent
token, a body bound of 256 KiB, held open, its end read as a withdrawal
with its two words) with its `compareDoors` entry and its Operation in
the guide's table; `conductor mcp`'s concurrent serve loop, its
cancellations, and the `permission` tool with its own client (no
timeout but its context's), its documented result, its deny past
256 KiB and its deny for a lost POST, listed only in a protocol session;
`Local.RequestPermission` (the announcement wait, the binding to an
announced call, the floor, the bound, the list beside the attention, the
entry, the digest, the withdrawals by result, turn end, interrupt, stop
and agent, each answering its held request at once);
`Local.AnswerPermission` (the operator check, the claim on any open
request, the check at the hand-over with "no result yet", the record,
"allowed" only once delivered); `permission_answer` in the three places;
`ErrPermissionCard` for `answer`, `AnswerAs`, `Submit` with a question,
`ext.Host.Submit` and the lane's text answer, keyed on source `protocol`
and kind `permission`; the router told and its answer refused; the
inbox's item for such a question with "Answer it in the chat." and no
action; `PermissionWait` and the deny before it; the floor's settings
assets (`claude-protocol.json`, `claude-protocol-yolo.json`: the `Read`
and `Edit` deny rules for every deny-list path, written at the server's
start, and the `PreToolUse` hook) and `conductor notify --protocol-floor`;
`--permission-prompt-tool` and the floor's `--settings` added to row 4's
argv. The screens are row 7's; this row is proved through the session's
API and sockets. **Must not touch** the terminal way's questions, DR1's
records.

**Tests.** Go race:
- `TestPermissionNamesAnAnnouncedCall` (I8, `internal/session`): a
  request for a call the stream did not show by `AnnounceWait` (a fake
  clock), one already resulted, another turn's, one with another name or
  digest, the permission tool itself, and a second for one call: each
  denied with its words; the matching one taken.
- `TestPermissionBeforeItsAnnouncement` (I8): the fake driver holds
  `ToolStarted` at a seam (`beforeToolStarted`) until the request has
  entered; the gate opened, the request is taken, not denied; breaks on
  a request denied at once.
- `TestPermissionFloor`: a file tool's path under the deny list and a
  command naming one are denied before any question; a command that
  computes the path is not claimed as floored.
- `TestPermissionFloorAssets`: both floor files hold a `Read` and an
  `Edit` deny rule for every `DenyList` entry and one `PreToolUse` hook;
  breaks if a path is missing.
- `TestProtocolFloorHookDenies` (`internal/cli`): `conductor notify
  --protocol-floor` given a command naming a denied path prints the
  documented deny; given another, nothing.
- `TestPermissionBound`: the ninth open or waiting request is denied
  with the bound's words.
- `TestPermissionHoldsTheAttention` (I18): two open requests, then a
  blocker `TryAskID`, an agent `TryAsk` and a `TryAskDecision`: both
  requests stay open and answerable, the oldest is shown, answering it
  shows the second, answering the second shows the most recent other
  question; breaks if each request is asked through `TryAskID`.
- `TestPermissionAnswerBinding` (I9): an answer with another call id, a
  digest of a changed input, or for a call that has a result, answers
  `stale_request` and the request stays open; the matching answer is
  handed over once, after its record; `state` becomes `allowed` only
  after delivery, and a POST gone before delivery records `withdrawn`.
- `TestPermissionFirstAnswerWins`: two operator answers at once: one
  `answer_ok`, one `question_answered`.
- `TestPermissionOnlyTheOperator` (I10, `internal/api`): a view link, a
  control link, a decision link (its lane's choice and its text answer),
  a relayed viewer through a switchyard, `AnswerAs` (a router's held
  answer, through the router's `apply`), an extension's `Host.Submit`,
  the agent's token on the attention route, and a decide principal's
  routes, each sending a choice and a line: none reaches a verdict.
- `TestPermissionNeverSilentlyAllowed` (I11): the session's stop, the
  child's exit, the server's stop, an interrupt, a turn's end with a
  request open, an agent's cancellation and `PermissionWait` (a fake
  clock) each answer deny or withdraw with their words, and each held
  request returns; none answers allow.
- `TestPermissionAnsweredElsewhere`: a `ToolEnded` for the pending call
  with no MCP cancellation withdraws the question with "Answered by the
  agent's own rules.", the held POST returns with the withdrawal's deny,
  the count of open requests goes to 0, and a later `permission_answer`
  answers `question_answered`; a second case with the held POST's client
  closing with no result in the stream records "The request was lost."
- `TestPermissionDigestCanonical`: the same input with keys reordered
  and spaces changed has one digest; one changed byte of a value
  another; an input with a lone surrogate escape or a key twice is
  denied.
- `TestPermissionRouteBodyBound` (`internal/api`): a body past 256 KiB
  is refused `413` and asks no question.
- `TestMCPServesWhilePermissionHeld` (`internal/cli`): while a fake
  server holds a `permission` POST, a `ping` and a `report` call on the
  same stdin are answered; breaks on today's serial loop.
- `TestMCPCancelledEndsTheHeldCall` (`internal/cli`): a
  `notifications/cancelled` for the held id makes the fake server see its
  request's context end, and no reply for that id is written.
- `TestMCPWithdrawnCallsFreeTheirSlots` (`internal/cli`): 13 permission
  calls, each withdrawn by the fake server with no
  `notifications/cancelled`, then a `report` call, which is answered,
  not refused for the bound; breaks if a withdrawal leaves its POST held.
- `TestPermissionHeldPastTheSessionClientsBound` (`internal/cli`): a
  fake server holds the POST past 60 s on a fake clock and the call is
  still waiting; breaks if the tool uses `crewClientFromEnv`.
- `TestPermissionToolResultIsTheDocumentedOne` (`internal/cli`): one text
  block of `{"behavior":"allow"}` or `{"behavior":"deny","message":...}`
  and no structured content; a 300 KiB input gets the too-large deny
  without a POST; a POST that ends without an answer gets "Conductor
  lost this request."
- `TestPermissionToolListedOnlyInProtocol`: outside a protocol session
  the tool is not listed.
- `TestPermissionRouteOpenToALane` (`internal/api`): a protocol lane
  member's permission request reaches the question, not `409 lane`.
- `TestPermissionAnswerFrameBounds` (`internal/proto`): `question` 1 to
  32, `call` at most 128, `sha256` 64 lowercase hex, `choice` of the
  closed set, `message` at most 500.
vitest: `utils/protocol` types typechecked through their first consumer
in row 7.
**By hand, with the real agent:** a Bash call in Manual mode answered
Allow once and Deny from the session's socket; the floor's deny rules in
Manual mode and in a yolo session against a file under the data
directory, and an `@` reference to one; a `PermissionRequest` hook of
the person's user settings deciding first, and whether Claude Code then
sends an MCP cancellation; a question held past an hour, still waiting.
**Boundary:** yes, PR-B alone, with an adversarial read written in the
pull request: every way an answer could reach another request (binding
and replay), every actor and transport that could reach a verdict (who
answers), whether the question shows what will run (what the request
says, the characters a person cannot see), whether any mode or standing
grant widens what runs unasked (modes), whether any end, restart, move
or bound allows or leaves a held request behind (lifetime), and whether
every verdict is recorded before it is handed over, with no secret in a
log (audit). **18 h.**

**As built, row 6** (#1109; `internal/session/permission.go`,
`permission_answer.go`, the protocol way's events in `protocol.go`,
`internal/api/permission.go`, `internal/proto/permission.go`,
`internal/agents/protocol_floor.go`, `internal/cli/notify_floor.go`; the
MCP half, `conductor mcp`'s serve loop and its `permission` tool, is
`internal/cli/mcp.go`'s):

- `Local.RequestPermission(ctx, PermissionAsk{Call, Tool, Input}, reply)`
  is the route's: it calls `reply` once with the verdict and records the
  operator's `allowed` or `denied` only once `reply` returned nil. The
  bound counts the calls under way (waiting, open or being delivered) and
  the in-stream requests open. The announcement wait is a channel the
  session closes at every `ToolStarted`, `ToolEnded`, turn's end and end;
  its timer is `Options.AfterFunc`'s (a test's fake clock), as
  `PermissionWait`'s is. The binding keeps, per open tool step, the name
  and digest the stream gave and its turn; a call that has its result is
  remembered for the turn (`resulted`), so a request for it is denied at
  once, not after `AnnounceWait`.
- The claim is the list's own (`openPermission.claim`), not the terminal
  questions' `waitsLocked`/`claimLocked`: every other path refuses a
  request's question before any claim (`ErrPermissionCard`), so the
  promise is the same (a claim on any request of the list, the first
  answer wins) with no change to the terminal's machinery.
- The attention: the first request shown keeps what showed aside
  (`protocolWay.under`), and every other setter's change meanwhile is kept
  in order (`asideLocked`, at most 16) and applied once the list is empty,
  an ask told now the id it will show under. Its message is the plain
  words alone ("Run a command?", "Change a file?", "Read a file?", "Use a
  tool?"): no word the agent sent reaches the attention, a router or the
  inbox.
- The server cannot tell an MCP cancellation from a lost POST (the
  request's context ends either way): both are "The request was lost."
  unless the stream's result or a Stop came first. At the server's stop the
  request's context ends before the sessions are stopped (the HTTP
  server's base context), so the entry says lost; the route then writes
  the deny "The session ended before anyone answered." to a client still
  there, never an empty answer.
- The operator's deny with no message tells the agent "The operator
  denied this call." (the lead's sentence; the plan gave none); a message
  the operator writes goes as written.
- In-stream requests (no driver hands one yet) take the digest's
  refusal, the bound, the floor, the list, the attention and the timer;
  their binding to an announced call is the Codex and ACP rows'.
- After the live check (#1133): the floor's settings also allow, with no
  question, Conductor's tools through which an agent tells Conductor
  about its own session's work, asks a person, or hands its work on
  within its own run (`guide`, `report`, `set_state`, `ask`,
  `task_context`, `task_checkpoint`, `task_blocked`, `task_result`, as
  `mcp__conductor__<tool>`), so a chat's agent that follows the skill is
  not asked about each step it reports; `report`'s handoff is in, since
  it reaches only a member of the session's own run (held by
  `TestAHandoffReachesOnlyItsOwnRun` and
  `TestAManagedHandoffToANameOutsideTheRunIsNoMessage`), and in a
  managed run it is kept and delivered as a message is; `message_send`
  still asks, as no call an agent reports its own work with, the unasked
  set kept the smallest an agent needs to report its work; a deny or ask
  rule of the person's or the folder's own settings wins over these
  allows.
- The floor's files are written by `conductor serve` at its start
  (`agents.WriteProtocolFloor`, with `cfg.FileDeny()` as it is then): for
  every path a `Read` and an `Edit` rule of the path and of `path/**`,
  absolute from the root (`//`), the hook `conductor notify
  --protocol-floor <hooks>/claude-protocol-floor.json` on `Bash`, and the
  list itself in that file. With the server's MCP off the floor's
  `--settings` is still passed and the prompt tool is not.
- Only the operator's own connection's welcome says `permissionAnswer`;
  `peer.go` (a published session's viewers through a switchyard) answers
  every `permission_answer` `not_answerer`.
- The fix pass after the adversarial review: an attention change kept
  aside is applied as it was made (a plain report, a clear, with no
  options of its own, was taken for a withdrawal of a question not
  showing, and lost); past 16 kept, the oldest that is no question goes,
  a question's id being its asker's already. A lane's item of a request
  (a decision link's, a run desk's) says "Only the person who runs this
  server can answer.", its answerer the person who runs this server; the
  operator's inbox keeps "Answer it in the chat.". The floor's shell
  judgement takes quotes and backslashes out, folds `//` and `/./`, and,
  in the session, also matches a path relative to the session's folder;
  a `pattern` is judged for `Glob` alone. A request's summary folds white
  space before it is cut and ends with `…` when cut. An in-stream
  request's input past 256 KiB is denied with the too-large sentence. An
  answer recorded and not delivered gets a second activity line, "The
  answer was not delivered: the request was lost.". `conductor mcp`
  runs permission calls on goroutines of their own and every other call
  on one worker, in the order read, so their order is what it was before
  this row. The tool's allow is the exact bytes `{"behavior":"allow"}`.
- The second pass: a name entry (`<folder>/*<name>*`) is named only by a
  word holding the name in a file whose folder is that folder (when the
  session's folder is it, a word with no folder at all), never by the
  name anywhere in the text, which denied `cat web/conductor.json` in a
  project folder holding the server's configuration; a relative match
  ends at a word's end; a line continuation is taken out with its
  backslash; a `Glob` pattern relative to the session's folder is judged
  there.
- After the pull request's first whole run: the route answers the
  admin's token `403 agent_only`, as every route the session's own token
  alone takes, and refuses a Brakeman turn's own token (`401`) before it
  reads the body (a Brakeman turn runs in its terminal, never as a
  chat); the guide's walk of the body bounds tries the operation the
  guide does not list itself.
- The MCP half (`internal/cli/mcp.go`, `mcp_permission.go`), built beside
  it and merged into the row's branch: each `tools/call` runs on a
  goroutine of its own (every other call on one worker, since the fix
  pass), at most twelve in flight (`MaxPendingPermissions` and four);
  past them a permission call gets the bound's deny, not an error result,
  and any other tool an error. A cancellation ends any call it names, not
  only a permission call. The end of stdin ends the held permission calls
  and lets the other tools run to their own bounds. A second call under a
  held call's id ends the first unanswered and is refused ("Already
  asked." for a permission call).
- The tool reads Claude Code's arguments leniently (they are not
  documented): `tool_use_id` is posted as `call` (`""` when absent, which
  the server binds to the one matching call); no `tool_name` or no
  `input` is "Conductor cannot show this call exactly.", with no POST. The
  server's answer is read strictly: only exactly `{"behavior":"allow"}` is
  an allow, a deny must carry its message, anything else (another status,
  an unreadable answer, a redirect, which the client refuses) is
  "Conductor lost this request."; a `413` is the too-large deny. Outside a
  session the tool answers the lost deny.
- A request's entry and input stay held until its end is written in the
  entry (an operator's answer's until its delivery is): let go before,
  the revision of a ring at its bound could drop the entry it revised.
- One bound, one count: the tool bounds the body it posts (the call, the
  tool and the input, encoded) by the route's own constant,
  `api.MaxPermissionBody`, so no call it posts meets the route's `413`.
- A held call is bounded by `session.PermissionWait` plus one minute,
  which is the 8 hours `claude-protocol-mcp.json` gives Conductor's
  server.
- The integration tests (`internal/cli/mcp_route_test.go`) run the real
  serve loop on pipes against the real route on a test listener and a
  chat on a fake driver, in one process: the tool listed from the table
  in a chat alone; the operator's allow and deny as the documented text,
  the entry allowed or denied once the reply was written; a cancellation
  and the end of stdin ending the POST ("The request was lost."); the
  session's withdrawals (the call's result, the turn's end, an interrupt,
  the stop) answering the held call at once; the bound through the tool,
  and thirteen withdrawn calls leaving the loop able to take the next;
  the body counted alike by both; no call's input in any log line or
  reply.

### Row 7: Chat, the switch mounted, the permission question

**Scope.** Design 11 and 12 whole: `ChatView` with the folded steps
line, `ToolStepRow`, `InlineDiff`, `PermissionQuestion` with its plain
words, its one-line input that opens, its hidden-character marks
(`utils/hiddenMarks.ts` holding the set, `runOrigin.ts` importing it)
and its rule for Allow once; the box to write in with Stop, its help
line by `verbatim`, and its two message lines; the header's switch
mounted; People (the rail's two items made one, `?tab=chat` and
`?tab=people` both opening it, the palette's row); the reply bar's
"Answer it in the chat."; the join page, a run's join grid, the yard and
the roundhouse drawing `ChatView` by `welcome.way`; the tile; the Share
dialog's sentence; the note on the vendor's terms, once;
`utils/transcript.ts` (the entries' parser and bounds, the merge of
revisions by `seq`, the highest `mark` kept per connection); the
features entry. **Must not touch** the server, the terminal's DOM marks.
**The existing tests that change**, for People and the switch, each
named in the pull request: `utils/inspector.test.ts` (the rail's items
and the tooltip), `e2e/inspector-rail.spec.ts`, `e2e/comments.spec.ts`,
`e2e/palette-reach.spec.ts`, `e2e/palette-rows.spec.ts`,
`e2e/session-page.spec.ts` (the rail and the header's measures) and
`e2e/chat.spec.ts` (the people's chat's rail item and label).

**Tests.** vitest:
- `utils/transcript.test.ts`: `mergesRevisionsBySeq`, `keepsResumePoint`
  (the highest `mark` held is the next hello's `transcriptAfter`),
  `refusesPastBound`, `promptAnsweringShowsNoText`.
- `ChatView.test.ts`: `drawsMarkdownWithoutHtml` (an agent's `<img
  onerror>` is text), `foldsStepsIntoOneLine` (a turn's steps are one
  line until opened, and no count of tokens, timing or id is on the
  surface), `stepOpensItsParts` (opening a row sends one `transcript_get
  part`).
- `PermissionQuestion.test.ts`: `plainWordsByTool` (a shell tool reads
  "Run a command?", an edit "Change a file?"), `allowWaitsForTheWholeInput`
  (a long input's Allow once is disabled until opened), `noButtonsForALink`,
  `drawsHiddenCharactersAsMarks` (a shell input holding U+202E, U+2066 to
  U+2069, U+200B, U+FEFF, CR and U+2028 is drawn with none of those code
  points in the question's text and with the warning line, while its
  line feeds are line breaks; breaks on a question that draws the input
  raw, or marks every line feed), `noFolderWithoutASource` (a Claude
  Code request shows no folder).
- `ChatComposer.test.ts`: `helpLineByVerbatim` (the "Sent as written"
  line only where `verbatim` is true; row 12 rewrites it, the standing
  line gone).
- `inspector.test.ts`: `peopleIsOneItem` (the rail lists People once, and
  both tabs open it).
Playwright (with the stub agent):
- `chat-view.spec.ts`: a stub session's first turn in its terminal, the
  switch pressed, then in the chat a turn's words, its steps line opened
  to a step and its output, a file change's diff and its editor tab, the
  turn's end; Stop on a turn held at the stub's gate ends it as
  interrupted; a message during a turn shows "Sends when the turn
  ends." and is sent at its end; the box's help line is shown; before
  the first turn the switch says "Chat opens after the agent's first
  reply."
- `chat-permission.spec.ts` (with `asker-proto`): the question with the
  exact call; Allow once lets the stub's call run; Deny's message reaches
  the stub; a view link's join page shows the question and no buttons.
- `chat-link.spec.ts`: a view link and a control link open the session
  on the join page and see the chat, not an empty terminal; the control
  link sends a message and presses Stop.
- `chat-reconnect.spec.ts`: a dropped connection resumes with only the
  entries changed since the mark it held (counted at the server's seam,
  never by the page's list length), and a request withdrawn during the
  drop is drawn withdrawn.
- `chat-layout.spec.ts`: at 1440 x 900, 1280 x 720 and 390 x 844,
  nothing sideways, the header's name whole with the switch, the box's
  controls reachable; measured after the page's own animations end.
**By hand, with the real agent:** a person's Claude Code session turned
to Chat after its first reply, a permission question and its answer, on
the desktop app's server inside WSL and on Linux, with nothing
configured. **18 h.**

**As built, row 7** (#1110; `web/app/utils/transcript.ts`,
`permissionInput.ts`, `hiddenMarks.ts`, `components/ChatView.vue`,
`ToolStepRow.vue`, `InlineDiff.vue`, `PermissionQuestion.vue`, the
agent's box in `ChatComposer.vue`, `WaySwitch.vue` on the session page;
the specs `chat-view`, `chat-permission`, `chat-link`, `chat-reconnect`
and `chat-layout`, each on a server of its own with `claude-proto` and
`asker-proto`, through `web/e2e/chat-fixtures.ts`):

- **The chat is drawn by `TerminalView`**, over its pane, from the
  connection it holds: the terminal stays mounted under it, hidden, with
  every DOM mark it had, and sizes nothing while the session is a chat
  (no resize is sent, so the owner's `not_terminal` never comes). So the
  session page, the join page, a run's join grid, the yard and the
  roundhouse draw `ChatView` by the session's way without a change of
  their own, and a tile (`compact`) says "Runs as a chat." with the
  agent's last line of words.
- **The switch reads Terminal | Chat** (the maintainers' order). Its line
  is drawn above the pane, not beside the name, so the name keeps its
  room; the at-rest line before a move to Chat ("Moving to Chat ends
  what the agent left running in its terminal.") is the Chat side's
  tooltip and description, said before it is pressed, not a line that
  stays on every session at rest. `qualified` is taken as true: an
  unqualified version is refused by the route, in its words.
- **A move made on an open connection** brings the `way` message and no
  new welcome, so that connection's welcome is still the terminal's:
  without `verbatim`, `interrupt` or `permissionAnswer`. The transport
  takes Stop and sends `permission_answer` after a `way` message to the
  chat (the owner judges each answer), and the chat stands in for the
  rest with the page's word: `operator` where the page holds the
  workbench token (the session page, the yard, the roundhouse), and
  `verbatim` from the session's listing. A connection made after the
  move reads all three from its welcome, as the plan says.
- **The digest is computed in the page.** `permissionInput.ts` reads the
  request's `input` part whole, decodes it as strictly as the session
  does (a key twice, a lone surrogate, nesting past 256, anything after
  the value: not exact), writes its canonical JSON as Go's encoder does
  (keys by their bytes, numbers as written, U+2028 and U+2029 escaped)
  and hashes it with a SHA-256 of its own (a page on plain http has no
  `crypto.subtle`). Allow once is offered only when that digest is the
  entry's, the part was kept whole, and the whole input is drawn; the
  answer carries that digest and the call. A deny carries the entry's
  digest and is always offered.
- **A one-line input** is one field holding the command or path, on one
  line of at most 160 characters, or an input whose canonical JSON is
  that short with no field to show apart. A Bash call with a
  `description` is opened before Allow once: the description is part of
  what is approved. The opened input is every field's name and its value
  as text; a tab is drawn `\t`, as a carriage return is `\r`. The card is the session's (`internal/session/card.go`, issue 1248): once per
  request it makes the request's head (in the entry, `head`: the question's
  words, the tool or the tool server that asks, the one line; at most
  `MaxCardHead`, 1 KiB, as the entry encodes it) and, for a request it takes,
  its card, an immutable part `card` read on demand (at most `MaxCardBytes`, 2
  MiB): one JSON line, the header (the drawn tree: its boxes and its leaves,
  each leaf's pieces with their styles), then the text, every drawn state's
  text, its leaves one line feed apart. The entry carries the part's SHA-256
  (`cardSha256`). The maker reads the input's own bytes in the order received:
  the root's members in their order; inside a nested object the members drawn
  on one line first, then its boxes, then its text of several lines; an
  array's items in order, each in a bordered box under its place ("1 of 2"); a
  string as text with its line breaks in an inset block of its own; a number,
  true, false, null, `{}` and `[]` as their JSON. A name and a place are never
  inside a block that holds text. A box deeper than three levels, or of more
  than 100 members or items, is its canonical line alone. The one line is the
  first of the input's own top-level members its plain words name (`command`,
  `file_path` and the like) that is a string or an array of strings, else the
  input's canonical line. Every character a person cannot see is a mark the
  session makes (which characters are marks is one table,
  `internal/session/shown_table.go` and `web/app/utils/shownAsTyped.json`,
  written from the Go toolchain's Unicode tables by
  `TestTheShownTableIsTheToolchains` with `CONDUCTOR_WRITE_FIXTURES=1`, which
  fails when the toolchain's tables differ; a character the table does not
  hold is a mark); the page makes none. The page (`web/app/utils/cardTree.ts`,
  `cardNodes.ts`) draws the head until the card is read, then the card, from
  the tree it is given and nothing else inside the card's stretch
  (`data-card-text`). Allow once is offered only for a card read whole under
  this connection's welcome whose SHA-256, computed by the page over the bytes
  it drew, is the entry's and whose header names the entry's input digest and
  head; the answer carries both digests, and a grant that names no card is
  refused. The page's own copy and cut of a selection that meets a card
  (`web/app/utils/cardCopy.ts`) write the card's text from its own markup (the
  leaves the selection meets one to a line, or one leaf's selected text alone)
  and the engine's text of what lies outside it; a selection of several ranges
  that meets a card writes nothing, and a drag of a selection over a card does
  not begin. A permission entry's `input` part is not served: its bytes are
  kept, and an answered card opens after its input part has left. What is kept
  for the copied-output check, each source ending in a line feed: every drawn
  state's text (`<seq>/head`, and `<seq>/card`, the card's text whole to its
  own bound); every name and string of the input as received that no leaf of
  the card holds whole as one plain piece, with the tool as announced and the
  folder as received (`<seq>/strings`, at most `MaxStringsBytes`, 1 MiB); and
  the input's bytes as received (`<seq>/input`). A tool step keeps its summary
  as its row draws it (`stepShown`, `<seq>/shown`; the fixture
  `web/app/utils/hiddenMarks.drawn.json` is read by the page's test and the
  session's). A request whose card or strings would pass their bound is
  refused before its entry is published, with its head (`TooLargeWords`, a
  tool server's `ServerNotShownWords`). A session's requests keep at most
  `MaxShownKept` (32 MiB), held at the door (`shownFitsLocked`, asked under
  the session's lock before every path that keeps a request's texts, its
  refusals among them, in the same hold as the charge), each counted by its
  card part (header and text), its head's text and its strings: by the measure
  at the input's bound a file's code costs 1.02 MB, a long command 0.53 MB and
  a diff 1.26 MB, so 32, 63 and 26 of them fit
  (`TestTheDoorHoldsAnOrdinaryLongSession`). A request whose texts have no
  room keeps nothing and is not drawn, a `not_shown` notice of fixed words in
  its place (`ShownFullWords`, which the agent is told too), costing the
  budget nothing and moving the transcript's own bounds on. The budget adds no
  eviction beyond what the transcript already did: the count, the card and the
  kept texts leave with their entry when the transcript's bounds let it go, or
  with the transcript itself, and at no other moment. A tool step's summary as
  drawn is counted and never refused, under 3 MiB for the transcript's
  thousand entries. A session's cards so cost at most the budget on its ring,
  the index's copies of their texts at most as much again, and one maker's run
  about 10 MB while it works. A copy that holds a run of 64 bytes of a kept
  source, as the index folds them, or two whole lines of 16 bytes of one, is
  judged output.
- **The note shown once** (the first press of Chat in a browser, kept in
  its storage) is a toast: the vendor's-terms sentence as its title, with
  the agent's site as its action where the catalog gives an `https`
  site, and under it "In Chat the agent has Conductor's tools only; your
  own tool servers stay in its terminal." A refused move draws the
  route's `move_refused` words as given; the switch keeps no list of
  them.
- **Deny takes a message** from one field under the question ("Why, for
  the agent (optional)"); without one the agent is told row 6's
  sentence.
- **People.** The rail's item keeps the code's id `people`; `?tab=chat`
  and a view named `chat` open it (`railView`). Its pill counts the
  chat's unread messages while there are any (`data-rail-count="chat"`),
  else who is here, as before. With the people's chat, who is here and
  the share links fold under People's head, which opens them.
- **A turn's order**: its messages, then its steps' line, then what the
  agent wrote, changed and asked in the stream's order. A turn the
  session's count begins again (a move back to the chat) is a new turn.
  An interrupted turn says "The turn was stopped." (the request's words,
  reused).
- **Reads.** A replay with `more` is read back with `transcript_get
  before`, at most ten pages, before its mark is held. A part is read a
  piece at a time up to what the session keeps (256 KiB); the inline
  diff draws 40 lines and its link opens the editor's diff tab of the
  file against the folder.
- **A refusal that names no request** (the relay's) is drawn in its
  words in the box's line while a request of the chat is on its way.
- **The stub** scripts a turn by words in its message ("steps", "edit",
  "hold", "markdown", "ask short|long|hidden|withdraw") rather than a
  turns file; it asks through the session's route with its agent token,
  and keeps its gates and what it was told under `.stub-sessions`.
- **After the review** (row 7's one fix pass):
  - The question draws its tool's name on every question, marked as
    text, under its plain words: two tools with one input are told
    apart, and the digest binds it.
  - The opened input has no scroll of its own: it lies in the chat's.
    Each line's end is a mark (`↵`) before its break, and the spaces
    left at a line's end are marks (`·`), so empty lines and trailing
    spaces cannot carry the input's end out of sight unmarked; a line
    feed is still a line break, never a hidden character's mark, and
    raises no warning. Allow once and Deny sit under the whole input,
    and Allow once waits until an `IntersectionObserver` has seen the
    mark after the input's last row (after the line when the line is
    the whole input), seen again after each open or close.
  - A request that names its folder is never one line: it opens, and
    the folder is drawn with the input.
  - An open question reads its input at once, and again at the
    connection's next welcome after a failed read; an answered one
    reads it when its line is opened. The chat's reads wait their turn
    among the connection's four (`limitReads`) instead of being
    refused.
  - A deny's message is counted in UTF-8 bytes (500, as the wire
    bounds it); past them the field says "The message to the agent is
    too long: it takes at most 500 bytes." and Deny waits.
  - Each block of the agent's words is its own component, rendered
    again only when its text changes; a link's address is its title.
    A step's tool and summary and a changed file's name draw hidden
    characters as marks.
  - "Open in the editor" is drawn only on the session page, which opens
    the editor's diff tab.
  - Every `way` message ends a press's "moving" (a start that fails
    goes back with the way unchanged and its sentence); during a turn
    nothing is said above the pane until a move is pressed.
  - Below xl, `?tab=people` and Open People open the people's sheet;
    the join page's sheet is titled People.
  - The first-Chat note is drawn in the chat, under the move's notice,
    closable, once, both sentences; not a toast over the box.
  - Where the chat shows a permission question, no reply bar repeats
    it; the sidebar's row says "Answer it in the chat." with no field.
  - On a phone, More's Chat item carries the line that a move ends
    what the agent left running in its terminal.
  - Refusals are said in the plan's words, or plain ones where the plan
    has none ("The message was not sent.", "The answer was not sent.",
    "Not sent: the connection is down.").
- **After the second read and the check with the real agent:**
  - The chat follows a change only for a person at its end, measured as
    the change arrives, before it is drawn: an input opened at the end
    grows below and is not scrolled past by the next entry. The tool's
    name, a field's name and a value wrap anywhere.
  - A short input is drawn whole, open, as its question arrives: at most
    eight rows (`cardShortRows`, the session's), a row being 80 characters
    of a value (`cardRowChars`), a field's name a row of its own, a named
    folder counted. Every real Bash call (its description among its
    fields) is so answered with one press. A longer input is one line
    the person opens.
  - Allow once wakes once marks before the input's first row and after
    its end have both been in view, seen again after each open or close.
    While it waits it has a disabled control's neutral look, and one line
    says what it waits for: "Open the call above and read it whole to
    allow it." or "Read the call from its start to its end to allow it."
  - A path in the line is never cut: it wraps whole.
  - Before its input is read (an answered question, a link's view), a
    question's line is read out of the request's summary, the command or
    the path, a cut said with its mark; where none can be read, the plain
    words alone, never the summary's JSON.
- **Not built:** Settings' line for an older switchyard (the server's
  switchyard status says nothing of `transcript`); the Share dialog shows
  the server's own words for it, as the link's rendezvous note.

**As built, the launch as a chat** (#1174; `internal/api/launch_way.go`,
`Local.NoteWay` in `internal/session/move.go`, `components/RunAsChoice.vue`,
`utils/launchWay.ts`, `web/e2e/launch-chat.spec.ts`):

- The Launch agent dialog offers **Run as: Terminal | Chat** for an agent
  whose catalog entry has a protocol, on this server, never for a clone:
  the header switch's two sides in its order, one press, the arrow keys
  moving between them, and nothing else: the dialog shows the choice
  alone, and no line says how a launch as a chat is carried out (a
  maintainer's word: only what is needed is shown; the session's switch
  says it while the move waits). It comes back as that agent was last
  launched in this browser (its storage, a per-viewer convenience: the
  dialog kept nothing per agent before), written at Launch alone; the
  first time it is Terminal.
- `POST /api/sessions` takes `way` (`terminal`, the default and what a
  launch without it means, or `protocol`: the move route's words, not
  "chat"). A launch as a chat is judged before anything starts by the
  move's own conditions on the agent and its arguments (`chatRefusal`,
  shared with the move's `moveStarts`) and refused `409 move_refused` in
  the switch's words. I21 holds: the session starts in its terminal, and
  the launch notes the move before its reply (the first welcome's
  `noted`); the noted move's own path makes it.
- The conditions a noted move is made on are judged at the moment of the
  move (`atRestLocked`): the first reply ended and the launch's first
  message typed ("Moves to Chat after the agent's first reply.", which the
  page also says for a welcome's `noted` with no `why`), not a crew
  member, the conversation known and resumable. A conversation's report
  and a first message's state try the noted move again.
- The note on the vendor's terms is shown when a move to Chat noted
  elsewhere is made by itself, as for a press of Chat: choosing Chat in
  the dialog is that press.

**As built, the opening in Chat** (#1252; `internal/session/opening.go`,
`crew.OpenInChat`, `utils/pendingLine.ts`, `composables/usePendingLine.ts`,
`web/e2e/chat-open.spec.ts`):

- The Launch dialog withholds the task from a launch as Chat of an agent
  whose listing says `opensChat`, and names the session from it as the
  server would; every other launch sends what it sent (`launchTask`). The
  task is the session's first line, in an app-scope store beside the box
  drafts, in the launching window alone; it does not outlive a reload.
- While the session opens and its terminal is not shown, the chat is
  drawn over the attached terminal, which is sized as any terminal and
  inert under it (it answers the program's queries; nothing else is
  written): no transcript is read, the first line is the person's row and
  the agent's row says "Starting <agent>…". In the window that knows the
  session opens (it launched it, or its connection said so) the chat stays
  drawn starting while the move to it runs. Chat is selected; the box
  takes the cursor when there is no first line.
- The first line has four states: never sent (a second line is not taken
  and stays in the box), on its way, refused with nothing delivered (back
  to the box with the server's words), and uncertain: no word in time, or
  any end that may have delivered it, a failed write among them (shown as
  "Sent, not yet confirmed." and never sent again); its row gives way to
  the entry the server names to the sending connection alone
  (`submit_entry`, asked with `wantEntry`; no text or name is compared),
  and the line is kept until its connection's own word: the
  acknowledgement, or a refusal that returns its text, however late it
  comes while the connection lives. A viewer's line written to the agent
  when a move ends the chat is told `unconfirmed`, never `moving`; inside
  the server every caller still hears that the session moved.
- A press of Terminal ends the opening also while the terminal is shown
  (from the switch, and from More on a phone); a session that ends while it
  opens shows its terminal; either way the first line goes back to the
  chat's draft. It goes by itself once only
  where the connection may send a line for the agent to expand and the
  person wrote it; a control link's line goes back to its box. A line that
  goes back never overwrites another draft.
- While the terminal is shown meanwhile, Terminal is selected and "Moves
  to Chat once <agent> is ready." stands above the pane, over every other
  line; the question's own choices are offered as for any startup
  question.
- Which keys keep the session on its way to Chat: the question's own
  choices in the app, or in its terminal one key at a time, Enter, an
  arrow or a digit at the trust question (as before: the rule of the
  output's tail, behind the barrier below); and at a question whose
  catalog entry names its active forms (Claude Code's question about a
  folder's tool servers) the keys of the form drawn now, judged by one
  observation of it alone: the question asked as an instance not answered
  in the terminal, the frame whole (uncut), exactly one heading of a
  startup question on it, of that question, exactly one of its forms' foot
  lines below it, and not the agent's prompt; checked again at the write's
  commit under the session's lock (the same instance, unanswered, and the
  screen watcher's revision unmoved: it is moved before every change of
  that screen, a feed's write or a resize). Space where the form offers it;
  Escape only as a key the page names (the `key` message, sent while the
  welcome says `escapeKey` and the session opens in Chat or its terminal
  is fresh, issue 1282): a named Escape is a whole key; on a session
  launched to open in Chat, its opening alive or over (a press of Terminal
  ends it, the terminal still fresh), it is judged as the form's other
  keys are, exempt where the form drawn offers it and answering the
  question then, and a write anywhere else; on a session not launched to
  open in Chat it is always a write; a byte Escape is unresolved as
  before. An Enter answers every form wherever it lands (the session
  cannot know which row the program stands on as a key lands: its output
  says nothing of which keys it reflects), so Enter and Escape, the only
  keys that close a form, always consume it. After any key that answers a startup question no key is exempt until a
  question is asked anew (the barrier). A key before the question is asked
  is a write at a question with forms. The attention of a question with
  forms follows its form in every session: withdrawn once a whole frame
  shows none of its forms, its heading left above the prompt or not.
  A report's prefix that nothing completes (a lone byte Escape) does not
  hold the opening for good: the same prefix unresolved at eight looks in a
  row ends it, noted as a launch as Chat of the older shape, the written
  fact and the prefix left as they are.

### Row 8: the declaration on the Agents page, the digest and the package's way

**Scope.** Built once design 14 is approved. The Agents page's form
carrying `protocol` (`utils/agentForm.ts`, `AgentInput`);
`agentSelection` taking the way and
digesting the protocol and the way only for a Chat launch; Dispatch's
package carrying the way as row 9's engine reads it (design 14), written
only once that reading has landed, nothing written for Terminal. **Must
not touch** the crew engine.

**Tests.** Go race: `TestSelectionDigestUnchangedForTerminal`
(`internal/api`: every terminal launch's digest equals `main`'s, from a
table of the existing test cases), `TestSelectionDigestNamesProtocol`,
and design 14's row 8 tests (`TestSelectionDigestNamesProtocolAndWay`,
`TestPackageWayOmittedForTerminal`). vitest: `agentForm.test.ts`'s
`carriesProtocol`. **12 h.**

### Row 9: Yardmaster on the protocol way

**Scope.** Design 8 whole, with the member's way set as design 14 says:
the crew's `way` (`"chat"` or absent, fixed at launch in the crew the
ledger keeps, no migration) and "Members run as: Terminal | Chat" in the
crew editor, the launch sheet and Dispatch's launch; `LaunchSpec.Way`;
the member's move at its prompt (`Local.AtPrompt`, `Local.MoveFresh`,
the checks made before the terminal is stopped, the chat's child on a
new id by the recipe's `StartArgs`, a resumed member's move on its
conversation, no mode of Conductor's for a member that is not yolo, the
one fallback to a terminal started afresh; the engine's reading of a
Chat launch's package, before row 8's Dispatch writes it); built after
issue #1118; I21's member clause and
design 13's "A crew member's way is its run's."; `runtimeFor` keeping a run in its
registered Runtime and its members in their terminals when that Runtime
has no pipes; the wait for `Ready()` after the move, bounded by
`protocolReadyCap`;
`promptWith` waiting on `Finished` and marking prompted at `Accepted`;
the deliverer woken at a turn's end; `OnActivity`'s `kind` argument
through `session.Options.OnActivity`, the api's publisher interface and
`Published.OnActivity`, the hosted hub's `OnActivity` and
`OnLateActivity` and the server's wiring, and `KindInterrupted` skipped
by `startAfter` and the reminder; the run log's new lines and their rows
in `docs/protocol.md`; `fakeLauncher`'s protocol members over
`sessiontest.FakeProtocol`. **Must not touch** the ledger, Brakeman's
class.

**Tests.** Go race (`internal/crew` unless named):
- `TestProtocolMemberReadyIsTheSessions`: the prompt is sent only after
  `Ready`; past `protocolReadyCap` nothing is sent into the chat, its
  child is ended and proven gone, and a terminal started afresh on a new
  id takes the prompt (design 14's one fallback); the attempt fails, with
  both failures' words, only when that terminal fails too.
- `TestProtocolPromptedAtAcceptance`: `attempt.prompted` and the member's
  prompted mark follow `Accepted`, never the write; unconfirmed waits for
  a person.
- `TestHandoffWaitsForTheTurnsEnd`: a handoff, a message and a decision
  answer sent during a turn are sent after `TurnEnded`, decision answers
  first.
- `TestInterruptedTurnStartsNoOne` (I12): a legacy run's member after an
  interrupted turn is not started, and no reminder is sent; breaks if
  `OnActivity` carries no kind.
- `TestProtocolTurnFinishesNoTask` (I12): a turn's end with no
  `task_result` leaves the task running.
- `TestRunLogSaysTheWay` (I16): each attempt's line names its way and a
  fallback its reason.
- `TestPipelessRuntimeKeepsTheRunInATerminal` (`internal/api`): a run a
  registered Runtime without pipes takes stays in it, its members in
  their terminals, the log saying so; breaks if the run is moved to
  native.
- design 14's row 9 tests: `TestMemberMovesAtItsPrompt`,
  `TestMemberMoveNeedsThePromptShape`,
  `TestMemberChatStartsANewConversation`, `TestMemberPromptOnlyInTheChat`,
  `TestMemberChecksBeforeStopping`, `TestMemberRefusedMoveStaysInItsTerminal`,
  `TestMoveFreshRefusedAfterInput` (`internal/session`),
  `TestMemberMoveFallsBackToATerminal`,
  `TestResumedMemberKeepsItsConversation`,
  `TestChatPackageIsReadByTheEngine`, `TestCrewWayFixedAtLaunch`,
  `TestTerminalCrewUnchanged`.
- the existing tests of `internal/crew`, `internal/session`,
  `internal/api`, `internal/signal` and `internal/hostagent` change only
  at the `OnActivity` call sites' new argument.
vitest: `CrewEditor.test.ts`'s `membersRunAs`.
Playwright: `crew-chat.spec.ts`: a managed run of two stub protocol
members, each attempt's way in the run's log, a task finished by its
result alone; a member whose stub draws Claude Code's trust question
first, held, answered on its session page, then moved, its prompt
arriving in the chat.
**By hand, with the real agent:** a live crew of the example crew with
Claude Code members as chats, one permission answered, the run to its
end, and design 14's by-hand checks; recorded in the features entry.
**28 h.**

**As built, row 9** (#1125; `internal/crew/way.go`, `run.go`, `task.go`,
`planned.go`, `internal/session/member.go`, `internal/api/member_chat.go`,
`chat_start.go`, `crews.go`; the crew editor's "Members run as"; the spec
`crew-chat.spec.ts`), after the six screens (UX3, #1174):

- **The way is the crew's** `way`, `"chat"` or absent, fixed at each
  launch in the crew the ledger keeps; Setup's "Members run as: Terminal
  | Chat" sets it. The launch sheet says "Members run as: Chat" for a
  Chat crew alone. Dispatch's launch shows nothing of the way: no plan
  carries one yet (row 8), so a run from a ticket's plan, as an agent
  trial, runs its members in their terminals, the run's log saying so
  once. The engine reads a Chat package's way all the same
  (`TestChatPackageIsReadByTheEngine`), for when row 8 writes it.
- **The move** is design 14's, through the six screens' move: the way
  told to each viewer by `sendWayLocked`, so the operator's own chat
  connection keeps its mark and the agent's commands. A member's chat
  puts Conductor's own flags, each in one word, before the launch's own
  arguments, fresh (`--session-id`) and resumed (`--resume`) alike. A
  launch whose arguments hold a lone `--` stays in its terminal ("its
  arguments hold --.").
- **A member's page** draws the six screens' switch (UX3 R13): both
  sides, the side it cannot take dimmed, no line under it, no press
  sent. A person's move of a member is refused "A crew member's way is
  its run's."; the transcript's notice at the move says "Runs as a chat
  for its run."
- **Not built here:** Codex and Agent Client Protocol members (a member's
  move takes Claude Code alone), and a queue for a run-bar line sent to a
  member during its chat's turn.

### Row 10: Codex's app server (after the maintainers' decision)

**Scope.** `agentproto/codex.go`: `codex app-server --listen stdio://`,
`initialize` with `clientInfo {name: "conductor"}` and no
`experimentalApi`, `thread/resume` of the terminal's thread,
`turn/start`, `turn/interrupt`, the approvals through design 7 answered
`accept` or `decline` with the approval's `cwd` shown,
`serverRequest/resolved` as a withdrawal, `item/*` and `turn/*` mapped
to entries; read and stated before Codex is declared: whether the app
server loads the same folder settings its TUI loaded for the session,
and what Codex does with a message that starts with `/` or holds
`@path` (`Verbatim` set from it); `codexMCPEnv` gaining
`CONDUCTOR_PROTOCOL`; its fixtures and schema of `MinVersion`; Codex's
catalog declaration; `Moves` only after its by-hand observation (thread
to `codex resume <UUID>` and back, the writer lock released). Never a
second client on a thread.
**Tests.** As row 4's, for Codex (`TestCodexFixturesReplay`,
`TestCodexStableSurfaceOnly`: no experimental method is ever sent,
`TestCodexApprovalThroughThePermissionPath`: an approval request is the
session's question and its reply carries the verdict for its id alone,
`TestCodexResolvedWithdraws`, `TestCodexVerbatimIsDeclared`: a sent
`/`-leading message is checked against the declaration, and the box's
"Sent as written" line is drawn only if it holds), and a second mode of
the stub with its Playwright run. **18 h.**

**As built, row 10** (#1175; `internal/agentproto/codex.go`,
`codex_argv.go`, its fixtures in `testdata/codex`, `internal/api/chat_start.go`,
`move.go`, `internal/session/permission.go`, `web/e2e/stub-protocol-codex.mjs`).
Codex's catalog declaration is made, on the looks with Codex 0.172.0 (the
facts they settled are under "The declaration" below): the built-in Codex
names `codex-app-server`, `codexMoves` is true, and `codexVerbatim` stays
false.

- `CodexMinVersion` is 0.172.0, the version whose schema
  (`codex app-server generate-json-schema`, with and without
  `--experimental`, under an empty `CODEX_HOME`) the driver was written to;
  `testdata/codex/surface-0.172.0.json` keeps the extract
  `TestCodexStableSurfaceOnly` holds every written line to. There is no
  maximum: a later version that asks less asks less in its terminal too,
  and one that sends what the closed shapes do not know has that request
  declined or its resume refused. The fixtures are recorded from a real run
  of 0.172.0, every private field rewritten (`testdata/codex/README.md`);
  hand-built ones stay for what no recording holds.
- `initialize` sends `clientInfo` (`conductor`) and the capabilities
  `{"experimentalApi": true}`, no other (the Scope above said no
  `experimentalApi`: the capability is named so that the app server takes
  nothing out of a command's approval, and a request that carries added
  permissions arrives with them and is refused, rather than arriving
  without them and being read as an ordinary one); nothing of the experimental surface
  is ever sent (no experimental method, no experimental field of a request):
  the driver's requests are the stable surface's. For a connection without
  that capability the app server's outgoing filter removes the field
  `additionalPermissions` from a command's approval (the only field it
  removes) and holds back the 25 notifications marked experimental; with
  it, a request that carries added permissions arrives with them and is not
  read (below). The driver reads an approval's parameters through its
  closed table, refuses a request method it does not know (`-32601`), and
  ignores a notification method it does not know, those the capability
  lets through among them. What the capability changes was read from the
  source of 0.172.0, `CodexMinVersion`: a later version's source is read
  again for it before the oldest qualified version is moved.
  Its answer's shape check needs a `userAgent`; the version after its first
  slash (`conductor/0.172.0 (...)`, the form the program gives a client named
`conductor`) is
  held to `CodexMinVersion` where it names one, and one that names none
  passes, the probed version having been checked at the start. `Begin` also
  resumes the thread stating nothing but its id (`thread/resume` with
  `threadId` and `excludeTurns` alone: what a resume states is saved in the
  conversation, so the chat runs under what the conversation holds, as its
  terminal does). The resume's answer is checked on the reader before
  anything of it reaches the session (`checkResume`): the thread asked for,
  the session's folder (each path resolved, every symbolic link followed,
  before they are compared), the reviewer `user`, an approval policy of
  `untrusted`, `on-request` or `never` (a granular one is not read), a
  sandbox of its closed shape, a permission profile absent, null or of its
  shape, and, for a session not launched with yolo, a policy other than
  `never`; nothing is ranked. A failed check closes the child's input and
  the session stays in its terminal: "Codex did not start a chat.", or, for
  an automatic reviewer and for a conversation that never asks, words of
  their own (proposed, for the design review). Until the check has passed,
  no message of the thread is read.
- A message is `turn/start` with one text input, the text as written; the
  answer to it is `Accepted`, and its refusal a notice. `turn/interrupt`
  names the turn; asked before the turn's id is known, it is written as the
  id arrives.
- The argv is the program, the app server on stdio, what one validator
  passes of every source of the terminal's arguments (the command's own
  words, the protocol recipe, the model flag, the yolo recipe, the
  launch's arguments, and the session recipe's start and resume arguments
  less the words that name the conversation), and Conductor's MCP server
  exactly as the terminal's launch appended it, none where it appended
  none. The validator is an allowlist: `-c` and `--config` of the model's
  own keys (`model`, `model_reasoning_effort`, `model_reasoning_summary`,
  `model_verbosity`, `hide_agent_reasoning`, `show_raw_agent_reasoning`)
  and of any key under `tui`, and `--strict-config`, are passed; `-m`,
  `--no-alt-screen` and `--no-daemon` are read; `-a`, `-s` and the bypass
  flag are read and state nothing (the looks settled that `-a` and `-s`
  stay: a resumed conversation keeps the approval policy and the sandbox
  it holds, and overrides given to a process do not reach it, a terminal's
  resume as a chat's). Any other flag, key or word refuses the move with the
  terminal still running ("This session's arguments hold …, which a chat
  cannot take; it stays in its terminal."), `--add-dir` in the added
  folder's words. The terminal takes its conversation up again, after its
  chat and after a chat that did not start, stating nothing of asking, the
  sandbox, yolo or trust: its whole command line is built by one function
  (`CodexTerminalArgv`), which takes `-a`, `-s` and the bypass flag out of
  every source (the catalog's command after the program, the resume
  recipe's options, the launch's own words, its model flag), keeps the
  resume subcommand and the conversation's id where the recipe puts them,
  and adds the terminal way's own overrides and Conductor's MCP server,
  never the yolo recipe or the trust override; the conversation's saved
  settings stand.
- A Codex chat takes the lines of the operator's own chat connection
  alone (`From` nil and `operatorChatLocked(By)`, under the session's
  lock): every other line (a link's viewer's, a controller's who is not the
  owner, the owner's through a host or a switchyard, a quiet connection's,
  one on a crew member's chat, one relayed for its author, a run's and
  every line Conductor writes, the API's input route's among them) is
  refused `not_sent` before anything is queued.
- Two requests, and no other, reach the session: a command's approval
  (`kind` `command`) and a file change's. Each is handed over only when its
  params are of their closed shape (every key known, a null one too; each
  required key present; each enum value known; nested objects closed; no
  key twice in the line), it names the chat's thread and the open turn
  (set by `turn/started`, ended only by a `turn/completed` naming it;
  `rootTurnId` is not read), and the item it names was announced in that
  turn, of its kind, of its closed shape, in progress with no result, and
  unfinished; a command's line and folder are its item's exactly; and it
  lists `accept` and a refusal. A command's `reason` is absent, null, or a
  string whose decoded text is at most 4,096 bytes (`MaxCodexReason`,
  whatever its JSON spelling), kept untrimmed, the empty string too; longer
  or of another type, the request is not read. Its `additionalPermissions`
  absent or null is read; any other value, an empty object too, means the
  request is not read. A file change's request with a reason is not read.
  It goes with the item's id as the call, the name the item was announced
  under (`commandExecution`, `fileChange`) and the item's input, so the
  session's own binding (design 7, rule 1) judges it again; a command's
  request that carries a reason goes with an input of the command, the
  folder and the reason (`reason`, a row of the card as `command` and
  `cwd` are, drawn with its marks, inside the digest the answer names and
  what "read to its end" covers, kept as drawn for the copied-output check)
  and the step's own input beside it (`PermissionRequest.StepInput`, the
  command and the folder): the session binds the request to the announced
  step by the step input's digest, at its opening and at the hand-over,
  requires every member of the step input in the input shown with the same
  value, and shows, answers and checks the answer against the whole input's
  digest. The step is never announced again, and no digest leaves the
  reason out. Allow answers `accept`; a deny and every withdrawal the session
  makes answer the refusal the request lists, `decline` before `cancel` (the
  recorded lists hold `accept`, an amendment and `cancel`: there a deny also
  stops the turn, as the program's own terminal does); a file change's
  request carries no list, and its schema's `accept` and `decline` are its
  own. Any other such request is refused at once by the refusal it lists,
  with a notice; where it lists none (no list, an empty one, or none
  without accept), no refusal is invented: the open turn is stopped
  (`turn/interrupt`), with a notice. Request ids are read by their value (a
  string by the string it decodes to, a number by its whole value); a
  request whose id names nothing sends the chat back to its terminal. The
  answer and every clear of its request are one serialized step: `Reply`
  holds the writer, then checks under the driver's lock that the request is
  open, of the open turn, its item unfinished, and only then writes; the
  turn's end, `serverRequest/resolved`, the item's completion and a request
  that takes its id clear it, and a verdict on a cleared request writes
  nothing (`ErrNoRequest`), the session recording it withdrawn.
- A request the program passes on from a tool server (`mcpServer/elicitation/request`
  in the form mode, its schema asking for nothing, its `_meta` marked
  `mcp_tool_call`, every key of it read by the driver's table: the
  program's own keys with their shapes, and Conductor's limits, a server's
  name of 1 to 128 printable bytes, a message of at most 2000, a claimed
  tool of 1 to 256, claimed arguments an object; display rows
  (`tool_params_display`) that add nothing the card lacks, each naming an
  argument once with that argument's value, as canonical JSON, or none; a
  field read and never shown has no limit of its own; an environment named
  is a scoped registration, declined), naming the chat's thread and the
  open turn, is
  handed to the session as a request of its own sort, which names no call
  (`PermissionServer`, made by this driver alone): the server's name as the
  program registered it, and its message, claimed tool and claimed
  arguments in one canonical object, which the session keeps, the page
  draws and both hash. It is bound to no call, the deny list and the skill
  rule judge nothing of it, its words rest on none of its claims ("Allow a
  tool server's request?"; the card "Tool server <server> asks", the name
  in the code font, its claims under "It says:",
  which, once the request is answered, opens what was shown from the kept
  input, after a reload too),
  at most 4 are open at once, and the driver holds at most 64 (those whose
  refusal waits to be written among them), so that a command's or a file
  change's approval always finds a place: one past them is cancelled at
  once by the reader itself, which waits for the writer while it is held
  and reads nothing more meanwhile. A reply that waits for the writer
  holds its request's one place among at most 256 such replies, and gives
  its wait up at once, writing nothing, when its request is cleared or
  replaced; while they are at that bound the reader answers a request
  itself in the same way, and a reply that finds no place ends the chat as
  a request it cannot answer does: the session goes back to its terminal
  (or ends where it cannot), the answer's card and every open request's
  closed with that end's sentence, nothing left waiting for the writer.
  An answer whose request is cleared or replaced while it waits, or whose
  child's input is closed, says "The request was lost." on its card. The
  operator alone answers it: Allow
  writes `accept`; the operator's Deny `cancel` with the reason `user`, the
  terminal's own line; every refusal the session makes `cancel` with none.
  `persist` is read and never offered or written: no answer for the
  session, no "always". One that carries the mark (its `_meta`'s
  `codex_approval_kind` exactly `"mcp_tool_call"`, the line's keys each
  once) and is not shown (it fails the table, names another thread or
  turn, or comes past a bound) is cancelled with no reason
  (`{"action":"cancel","content":null,"_meta":null}`), as the session
  refuses one it was handed; every elicitation without the mark is
  declined (`{"action":"decline","content":null,"_meta":null}`); each with
  a notice: a Codex chat never accepts a tool's own question (a form with a
  field, a link to open, one without the mark). A file change's request offers an
  answer for the rest of the chat's child's session (`offersSession`,
  `allow_session`, the card's Allow for this chat, the program's
  `acceptForSession`): checked against the request as the answer is matched
  and as it is handed, written `acceptForSession`, and recorded
  `allowedSession` only once written; a command's does not offer it. The program's own question to a person
  (`item/tool/requestUserInput`) and its request for more permissions
  (`item/permissions/requestApproval`) take no refusal a chat could give:
  the open turn is stopped and the chat says to continue in the terminal.
  Every other request is refused `-32601`. A line past the protocol's bound
  is never read from its cut start, and an answer that names a key twice is
  no answer: the chat goes back to its terminal and says to continue there,
  or, where it cannot go back, the session ends saying so and how to
  continue in its terminal. A numeric request id is read exactly from its
  digits (never through a float); a request named by the id of one the
  driver holds clears that one and closes its card before it is judged. A
  change that moves a file carries its destination (`kind.move_path`) into
  the step's and the request's input, the floor and the record (an edit at
  the destination, the file it left deleted).
- The floor reads a Codex step's paths: a file change's `changes[].path`,
  each change's `kind.move_path`, a command's `cwd`, and the
  command line's relative words from that folder as well as from the
  session's. An in-stream request that names no call is denied, as is one
  read while a stop is under way, and an answer that arrives during a stop
  reaches no request.
- Conductor's MCP server for Codex is not handed `CONDUCTOR_PROTOCOL`, so
  it lists no permission tool to Codex's model (Codex asks in its own
  stream); Codex's notify and hooks have the variable from Codex's own
  environment, which the live look confirms.
- Items, of the open turn alone: `commandExecution` (its exit, its output;
  `declined` is denied only where the driver refused its own request, else
  an error),
  `fileChange` (each change a `file` entry, counted from its diff),
  `mcpToolCall` (as `mcp__<server>__<tool>`), `dynamicToolCall`, `webSearch`;
  `agentMessage` streamed by its deltas; reasoning, plans and the rest are
  no entry; another thread's events (a subagent's) are dropped. A turn's
  use is the thread's total less the total at its start; a failed turn's
  `usageLimitExceeded`, `contextWindowExceeded` or `sessionBudgetExceeded` is
  `limit`; `unauthorized` before a first answer goes back to the terminal
  ("Codex is not signed in; sign in from its terminal."). The driver tells
  the session nothing of work after a turn: the chat shows what the
  program reports and claims nothing more.
- The words of a failed start are each driver's own (`StartWords`,
  `NotQualifiedFor`, `NotStartedFor`).
- The stub's second mode (`stub-protocol-codex.mjs`, reached from
  `stub-protocol.mjs` by `app-server` or `STUB_PROTOCOL_AGENT=codex`, and
  from the terminal stub by `app-server` with `CONDUCTOR_PROTOCOL=1`);
  `TestStubCodexSpeaksTheDriver` holds it to the driver, and
  `chat-codex.spec.ts` walks a Codex chat (`CODEX_MOVES` true since the
  declaration).

**Read and stated before Codex is declared, beside the look below:**

- What the floor covers for Codex: stated under design 7's "What the floor
  does not promise". Claude Code keeps Conductor's deny rules in every
  mode; for Codex the floor sees only the steps Codex asks about, and a
  command its own policy runs unasked (a read inside its sandbox, a safe
  command, everything under `never`) reaches no floor.
- The fixtures: recorded (above); a file change's announcement carries
  the whole change set before its approval, and an approval whose
  announced item has no changes is declined.
- Whether Codex has a tool by which the model runs a folder's command or a
  skill (a skill tool). As built it has none: its skills are files it
  reads, its reads and commands asked as any other. The look reads its own
  tool list; one that has such a tool adds its name to
  `session.SkillTools` before the declaration.

**The declaration.** Made in one commit on the looks with Codex 0.172.0
(the looks are below; what they settled is stated here and nothing else
of them):

- **The move.** A conversation begun in Codex's terminal is taken up by
  the chat and back, each side seeing the other's turns. The terminal's
  process ends before the chat's child starts, and the chat's before the
  terminal starts again: never a second client on a thread.
- **What the chat runs under.** A resumed conversation keeps the approval
  policy and the sandbox it holds, and overrides given to a process do not
  reach it. So the chat's resume states nothing, and `-a`, `-s` and the
  bypass flag are read and state nothing.
- **Folder settings.** The app server loads what the terminal loads for
  the folder: its `AGENTS.md` either way, and the folder's own Codex
  configuration and tool servers only where Codex trusts the folder. The
  person's own tool servers start in a chat as they do in the terminal.
- **A message that starts with `/` or holds `@path`** reaches the program
  as written: its text unchanged, nothing attached by the app server.
  `Verbatim` stays false all the same, since the app server's pages state
  no as-written mark; the chat's box says nothing that suggests otherwise.
- **A command that asks** carries a reason and lists `accept`, an
  amendment and `cancel`. Its card shows the command, its folder and the
  reason; Allow once runs it; the refusal is `cancel`, which ends the turn,
  so the button says "Deny and stop turn".
- **A file change** lists a refusal that lets the turn go on ("Deny").
  "Allow for this chat" holds for later changes of the same file in that
  chat, and is asked again after a move back to the terminal and into the
  chat again.
- **A tool server's request**, Conductor's own tools among them, comes as
  `mcpServer/elicitation/request` and is put to the operator on a card of
  its own ("Tool server <server> asks"), each time: no answer is kept for
  the session.
- **What a Codex chat does not do.** A command has no lasting answer: each
  one asks. Only the person who runs the server, signed in to it directly,
  can message it. It forms no crew: its agent's form_crew is refused
  (`409 chat_no_crew`, "A Codex chat cannot join a crew. Move it to its
  terminal first.") before anything of the crew is made.
- **The move to Chat follows the terminal's title** (`internal/session/threadgate.go`).
  A Codex launch asks for `tui.terminal_title=["activity","run-state","thread-id"]`
  where the version is known at the launch to be at least `CodexMinVersion`
  (the cached probe, else one probe bounded as the move's own); the decision
  is made once for the terminal, and the terminal a move back starts keeps
  the launch's words. Codex ends each title with " | " and the shown
  thread's id cut to 29 characters and "...". The session reads that part
  from every title before any window has the output, also after the program
  has reported its status; a title without it leaves none, and the working
  state reads each title with it taken off. A move to Chat begins only while
  the last title read names a part that begins the kept id: looked at where
  a press, a noted move and a launch as a chat begin, and again before the
  terminal's process is stopped. A press is refused, and a noted move waits,
  in "Chat is off while this terminal is on another conversation." or
  "Conductor cannot tell which conversation this terminal is on, so it stays
  in its terminal."; before the first reply, and for an older program, the
  words are those of before. A noted move refused at the second look keeps
  its note and is tried again once that move has unwound and whenever the
  title's part changes. The gate's words a window was given (a press's
  refusal, a refused move's way message) are taken down by a way message to
  every viewer once a title read names the kept conversation again, and at
  once where a title read did so between the gate's judgement and the words'
  being given (the gate is looked at once more as they are noted; the press
  or the move stays refused); a title read never puts them up, and other
  words are left. The part goes with the
  terminal's process, and a terminal that starts names none until its title
  is read. The gate writes
  nothing and selects nothing: the kept id, every report's handling and the
  id a move resumes, read after the stop, are as before.
- **The stated limit.** After a new conversation is begun in the terminal
  (`/clear`, `/new`, `/fork`, a `/resume` of a newer one), the session stays
  in its terminal while the terminal is on it: the kept id stays the lowest
  reported, and a move takes up only the conversation the session keeps. A
  title is not an authority: a picker over a thread leaves its title, another
  program may write one, and two ids may share 29 characters; where the gate
  passes wrongly, the move is the one made before it.

**Row 10's live look, before the declaration** (one session of the real
Codex at `CodexMinVersion` or later, in a throwaway repository): the
initialize answer's `userAgent` form; whether `codex app-server --listen
stdio://` is a server of its own or attaches to a running daemon (the TUI's
`--no-daemon` says one exists); the thread of a terminal session resumed by
`thread/resume` after the terminal's exit, and back with `codex resume
<id>`, the writer lock released each way (`Moves`); what a `/`-leading
message and an `@path` in `turn/start`'s text do (`Verbatim`); whether the
app server loads the folder's `.codex/config.toml`, `AGENTS.md` and its MCP
servers as the terminal did (`instructionSources` in the resume's answer);
whether `-c` overrides and `thread/resume`'s approval and sandbox hold on a
resumed thread; the approvals' order against `item/started`, a command's
`command` against its item's; a file change's diff form for an add and a
delete; whether Conductor's own MCP tools ask through
`mcpServer/elicitation/request` in a chat; and whether a turn can leave
work running after `turn/completed`. Then the fixtures are recorded there.
The same look checks the keys a terminal's `-c` overrides may not carry
into a chat (the driver's `codexDriverKeys`, today the approval policy,
the sandbox's, a profile, Conductor's own tool server and any server's
table or asking) against the installed Codex, and adds the ones it finds:
the key behind its approve-for-me flag, a project's trust level (trust
sets the default asking when a resume leaves the policy empty), any
newer permission-profile keys, and a feature that `--enable` or
`--disable` turns on or off and that changes asking.

### Row 11: the Agent Client Protocol client

**Scope.** `agentproto/acp.go`: protocol 1 as design 4 says, `Verbatim`
false; for each agent, read and stated before it is declared: whether
its ACP start loads the same folder settings its terminal did, and what
it does with a message that starts with `/` or holds `@path`; the
declarations of the first native agents the maintainers have decided on,
each with its argv and a by-hand check; `Moves` only where the agent's
session id is shown to be its native one.
**Tests.** `TestACPBaselineOnly` (no `fs/*` or `terminal/*` capability
advertised; such a request answered `-32601`), `TestACPPermissionOptions`
(the stub offers optionIds unlike their kinds, OpenCode's `once`,
`always` and `reject`; an Allow answers the `allow_once` option's own
id; breaks if a kind is sent as an id or `always` is ever selected),
`TestACPCancelAnswersPending` (Stop sends `session/cancel` and answers
every pending request `cancelled`; breaks on a `reject_once` answer),
`TestACPCancelRequestWithdraws` (an agent's `$/cancel_request` withdraws
the question and answers its held reply), `TestACPVerbatimIsDeclared`
(the stub advertises `compact` in `available_commands_update`; a sent
"/compact" is checked against the declaration, and the box draws "Messages
starting with `/` may run as the agent's commands."), fixtures per agent,
and the stub's third mode with its Playwright run. **18 h.**

**As built, row 11, before the live looks** (#1176; `internal/agentproto/acp.go`,
`acp_argv.go`, its fixtures in `testdata/acp`, `internal/api/chat_start.go`,
`move.go`, `web/e2e/stub-protocol-acp.mjs`). No agent's catalog entry
declares `acp-v1`, and `acpMoves` holds no agent, until each agent's look
below.

- One client, protocol 1, the baseline: `initialize` advertises `fs`
  (`readTextFile`, `writeTextFile` false) and `terminal` false and names
  `conductor`; every `fs/*`, `terminal/*` and other request the client did
  not advertise is answered `-32601`. An answer of another protocol version
  starts no chat.
- The chat takes up the terminal's session through the protocol:
  `session/resume` where the agent advertises
  `sessionCapabilities.resume`, else `session/load` where it advertises
  `loadSession` (the history a load replays is not shown), each with the
  session's folder as `cwd` and no MCP server (`mcpServers: []`); an agent
  that offers neither starts no chat. A refusal with `-32000` (the
  protocol's auth required) goes back to the terminal ("This agent is not
  signed in; sign in from its terminal.").
- The argv is the catalog's command and the protocol recipe's arguments
  (the agent's own start of its ACP server); a terminal launched with
  arguments of its own or a model flag refuses the move ("This session's
  arguments hold …, which a chat cannot take; it stays in its terminal."),
  an added folder in its own words; a yolo launch's arguments are not
  carried, so the chat's requests are asked.
- A message is `session/prompt` with one text block, as written; the
  agent's first update of the turn, or the prompt's answer, is the message
  taken; `stopReason` `end_turn` is done, `cancelled` interrupted,
  `max_tokens` and `max_turn_requests` a limit, `refusal` an error. Stop
  sends `session/cancel` and answers every pending permission request
  `cancelled`. `agent_message_chunk` is the agent's words, `tool_call` a
  step (its `name`, else its `kind`; its `rawInput`, else `{}`; its title
  the one line), `tool_call_update` its end with its content's text and its
  diffs as file changes; thoughts, plans, the context's use and the rest
  are no entry, and an update of another session, or between turns, is
  dropped.
- A tool call's input is every field it was shown with (`name`, `title`,
  `kind`, `rawInput`, `content`, `locations`), whole. A permission request
  is handed to the session with its `toolCallId` as the call and the step's
  name and input as announced, the request's own values for those fields
  over them, so that the session's binding (design 7, rule 1) takes only a
  request about a call the stream showed as it showed it. What the client
  does not read is declined, never asked without it: a request about a call
  announced with a field it does not read or changed by an update since,
  and one whose `toolCall` or params hold such a field. A verdict on a
  request it no longer holds is `ErrNoRequest`, recorded withdrawn. The
  floor judges an ACP call by every place it names (its raw input as a
  command's and a file tool's, each location's and each diff's path),
  whatever its kind; `execute` has a command's plain words. An Allow
  selects the `allow_once` option by its own `optionId`, a Deny the
  `reject_once` option's or `cancelled`; an `allow_always` or
  `reject_always` option is never selected. Built differently from design
  4: a request that offers no `allow_once` is declined at once with a
  notice ("The agent offered no way to allow this call once; Conductor
  declined it."), not put to the operator with Deny only: the session's
  question has no Deny-only form yet. An agent's `$/cancel_request` takes
  its request back, answered `-32800` as the protocol asks.
- A call that changes closes its card: an update or a repeated
  announcement that gives a shown field another value or holds a field the
  client does not read, an update that sets the call running, and a line
  too long to read (then every open call) withdraw every open request
  about it, the agent answered `cancelled`; a later request about a
  changed call, or about a call the client no longer follows, is declined.
  An option the client does not read declines the request (a field beyond
  `optionId`, `name` and `kind`, an empty or repeated id, a kind protocol
  1 does not name, more than one `allow_once`). A request named by an open
  one's id closes the open one's card. A call's input is built from the
  agent's own bytes, never through a decode. A raw input whose keys the
  client was not taught for the agent at its own look
  (`ACPRawInputKeys`, by adapter: none yet), or one that is not an object,
  declines the call's requests; the floor also walks every string the call
  holds (its raw input, locations, content and title), judged as a command
  line's words from the session's folder and from each folder the call
  names (`cwd`, `workdir`, `directory`, ...), and as a path where it looks
  like one, links followed before `..`.
- A chat's child takes none of a yolo launch's variables, and none of its
  arguments: an ACP chat of a yolo launch asks, and begins by saying so
  ("Yolo stays with the terminal: this chat asks before each step.").
  Claude Code's and Codex's chats of a yolo launch keep their yolo, which
  their own arguments carry.
- An ACP or Codex chat's child is marked `CONDUCTOR_PROTOCOL=<its
  protocol's name>`, which silences the terminal way's hooks and lists no
  permission tool (listed only for `CONDUCTOR_PROTOCOL=1`, Claude Code's);
  the permission route answers a request for a chat of another protocol as
  no call the session is making.
- `MovesFor(name, adapter)` is the move's word for an agent: for `acp-v1`
  the agent's own (`acpMoves`), for every other protocol its driver's. A
  version is qualified once the identity probe read one; the protocol's
  version is the gate.
- The stub's third mode (`stub-protocol-acp.mjs`, reached by `acp` or
  `--acp`, and from the terminal stub by them with `CONDUCTOR_PROTOCOL=1`);
  `TestStubACPSpeaksTheClient` holds it to the client, and
  `chat-acp.spec.ts` walks an ACP chat (its `fixme` lifted with `ACP_MOVES`
  by the first agent's declaration).

The built-in agents, by their own pages:

| Agent | Its ACP start | Its catalog's session recipe | Chat |
|---|---|---|---|
| GitHub Copilot CLI | `copilot --acp` ("public preview") | yes | after its look |
| Cursor CLI | `agent acp` (the catalog's command is `cursor-agent`) | yes | after its look |
| OpenCode | `opencode acp` | none | needs a session recipe first: no conversation id is known to take up |
| Goose | `goose acp` | yes | after its look |
| Antigravity | `agy acp` | yes | after its look |
| oh-my-pi | `omp acp` | none | needs a session recipe first |
| DeepSeek Harness | `dsh --profile acp` ("developer preview") | none | needs a session recipe first |
| pi, aider, Amp | none of their own | | no Chat: no protocol start the client could speak to |

**Read and stated before each ACP agent is declared, beside its look:**
what the floor covers for that agent. The floor sees only the calls the
agent asks about; a call its own configuration runs unasked (an
auto mode, an allow rule, an allowlist) reaches no floor. Before the
declaration, one of two: a launch whose agent's own mode asks about nothing
is kept out of Chat, or the limit is stated for the agent under design 7's
"What the floor does not promise". The look decides which; and it records
the raw input's keys the client is taught for the agent. And the agent's
skill tool, if it has one: the client names a call by the agent's `name`,
else its `kind`, so an adapter may report a skill tool under a name of its
own; the look records that name, which goes into `session.SkillTools`
before the declaration.

**Row 11's live looks, one per agent before its declaration** (the real
program at its current version, in a throwaway repository, a terminal
session that had a first turn): the start runs its ACP server on stdio with
those arguments; its `initialize` answer (protocol 1, `loadSession`,
`sessionCapabilities.resume`, `authMethods`); that the terminal's own
session id taken up by `session/resume` or `session/load` is that
conversation (its earlier turns known to the agent), and that the terminal
resumed after with the catalog's resume arguments sees the chat's turns
(`acpMoves`); what its start loads from the folder (its settings, its
instructions file, its MCP servers) against what its terminal loaded;
what a message that starts with `/` (one of its `available_commands`) and
one holding `@path` do; whether every permission request names a
`toolCallId` the stream showed with the same input (else every request is
denied); its options' ids and kinds; what a signed-out start answers; and
whether a turn leaves work running after its answer. Then its fixtures are
recorded there.

### Row 12: the operator's own `@file` and `/command` in a chat

**Why.** A chat sends every message as written (I19 before this row), so
`@file` and `/command`, which work in the agent's terminal, do nothing
in Chat. This row makes the operator's own typed line the one exception,
decided in one place on the server with a safe default, and gives the
box a menu of the agent's commands and of the folder's files. Status:
planned; nothing of it is built.

**Scope, part 1: the rule (a part of its own, adversarial read).** One
field with the safe zero value at each layer, each set and read in one
place:
- `proto.Submit` gains `Expand` (`expand`, optional; `Valid` unchanged).
  The submit cases of `internal/api/ws_viewer.go` and
  `internal/hostagent/peer.go` pass it into `session.Submission.Expand`
  as it came; the session refuses it from a peer (never the operator's
  own chat connection), so no layer drops it unread.
- `session.AttachOptions` gains a word that only `internal/api/ws_viewer.go`
  gives: the client came by the server's own viewer socket.
- `session.Submission.Expand` is read only in `submitProtocol`, under the
  session's lock, where the queued message is built: the message goes
  without the mark only when the submission says `Expand`, its `By` is
  the operator's own chat connection (design 6: the operator's own
  connection, by the server's own socket, on a session that is no crew
  member's), it names no question and no decision, it relays nobody
  (`From` nil), and the driver has a mark. A terminal session ignores it.
- `way.Message` gains `Expand`, read only by the Claude Code driver's
  `Send`, the one writer of a user message: `client_composed: true`
  unless `Expand`, and with `Expand` the key left out.
- A source walk (`go/parser`, as `ext/local/boundary_test.go` walks)
  fails when a file but those sets or reads `Expand`.
- The prompt entry's `expanded`, the welcome's `expand` and the `way`
  message's `expand` to that connection alone (design 6).
- The driver: a `result` naming a message written and not replayed
  accepts it; a replay line of `<local-command-stdout>` that names no
  message written is drawn as the agent's words (design 4).
- The stub agent (`web/e2e/stub-protocol.mjs`) treats a message without
  `client_composed` as the real agent does (a leading `/name` of its
  list runs it, `/compact` compacts with no model turn, a `/name` it
  does not list is answered with its own sentence and no replay, an
  `@path` of a file in its folder is attached) and writes each message's
  mark beside its conversation (`<conversation>.marks`).
- The three places: `internal/proto`, `web/app/utils/protocol.ts`,
  `docs/protocol.md`.

**Scope, part 2: the commands (a part of its own, adversarial read).**
`way.Command` and `ProtocolEvents.Commands`; the Claude Code driver reads
the `initialize` answer's `commands` once its shape check passed, and
`system/commands_changed` (at most 1,000 entries scanned; each field only
when of its type; nothing else of the answer), else `system/init`'s
`slash_commands` names with no words; the session cleans and bounds the
list (design 6), keeps it on the chat with a `rev` raised by each change,
replaces it at a child's restart, lets it go with the chat, and sends the
TRANSCRIPT message `commands` to the operator's own chat connections
alone (design 6). The stub lists a made-up set in our own words, and a
file beside its conversation makes it send a change.

**Scope, parts 3 to 5: the page.** The `@` menu (messages still marked:
the path is plain text the model may read as a visible step); then the
word sent (`expand: true` from the Chat box alone, by the server's word
alone, the command and mentions of an `expanded` prompt drawn as chips);
then the `/` menu from the `commands` message (design 11).

**Tests.** Go race:
- `TestOnlyTheOperatorsOwnLineIsExpanded` (`internal/session`): a table
  on a chat over the fake driver: the operator's own chat connection
  with `Expand` sends `Expand` and an entry `expanded`; the same word
  from a control link, a view link, a decision link, an owner with no
  socket word (a host's peer), a quiet connection, a crew member's chat,
  with `Question`, with `Decision`, with `From`, with no `By`, without
  the word, and on a driver with no mark: none expanded.
- `TestExpandIsPerMessage`: a guest's, the operator's and a guest's line
  queued in one turn keep their own word, in order.
- `TestAnExpandedLineOfARevokedSenderIsNeverWritten`: the operator's line
  queued and its connection revoked before the write: never written.
- `TestChatSendIsNeverExpanded`, `TestAChoiceAndAnAnswerAreNeverExpanded`,
  and Conductor's own lines (a crew's, a run chat's send, a broadcast).
- `TestOnlyTheViewersSubmitSetsExpand` (the source walk).
- `TestClaudeExpandLeavesTheMarkOff`, `TestClaudeAcceptsByTheResult`,
  `TestClaudeLocalCommandIsTheAgentsWords` (`internal/agentproto`);
  `TestClaudeSendIsVerbatim` stays as it is.
- `TestExpandOverTheSocket` (`internal/api`): real sockets: the
  operator's submit with `expand` is expanded and its welcome says
  `expand`; a link's is not, and its welcome's bytes hold no such key;
  after a move the `way` message says it to the operator alone.
- `TestAPeersSubmitIsNeverExpanded` (`internal/hostagent`): a viewer
  with no link through a host whose owner is the server's own: no
  `expand`, no commands, never expanded.
- `TestSubmitExpand`, the welcome's and the `way` message's bytes
  without the word, and the commands message's bounds (`internal/proto`,
  `testdata/commands-max.json`).
- `TestCommandsBoundedAndCleaned`, `TestCommandsChangedIsCoalesced`,
  `TestCommandsUnchangedSendNothing`, `TestCommandsGoneWithTheChat`,
  `TestCommandsGoToTheOperatorAlone` (no link, peer or quiet connection
  is sent them; `Info`, the listing and the log hold no command's name).
vitest and Playwright: the page's parts, each with its own (the stub's
`.marks` file says how each message went).

**Read and stated before part 1 is merged** (by hand, with the real
agent, on a server with its real floor, in a Manual and in a Yolo
session; the pull request says each was made and held). Two sentences of
this plan wait on them and are added only once observed:
- What the model does with a marked `/name` and a marked `@path` (a
  folder's command, a built-in such as `/compact`). Once observed, I19
  gains: "The mark says what the agent's program does with the text, not
  what the model does with the words: the model reads a marked `/name`
  and may act on it under the agent's own permission rules."
- What stops an operator's `@` of a file: the floor's own deny rules
  against a file under the deny list by absolute path, by `~`, through a
  link inside the folder, in another letter case where the file system
  folds it, and as a folder; and a file outside the folder. Once
  observed, design 7's What the floor does not promise gains: "The
  operator's own `@` attaches a file with no request to Conductor; only
  a deny rule stops it, the floor's for Conductor's own files."
- And: a control link's same lines (marked: the model's own tools and the
  operator's question, nothing attached); `/compact`, a folder's command
  with an argument, a command the session cannot run, `/clear` (the
  conversation's id after it, then a move to the Terminal and back),
  `/model`, `/context`, `/usage`, `/mcp` and a settings command (the
  child still loads Conductor's tool server alone and keeps its
  permission mode, else those names are sent with the mark and this row
  says so); the agent's interactive commands (`/permissions`, `/add-dir`,
  `/config`, `/login`): what each does when it arrives unmarked in this
  mode; a leading `!` and a leading `#` on an unmarked line; a path with
  a space; a message of several lines that begins
  with `/name`; the `result` naming its message and the local-command
  lines at the recorded version; whether leaving `client_composed` out
  is the same as `false`, and whether `ClaudeMinVersion` behaves as the
  recorded version does (else it is raised to it). The fixtures recorded
  there replace the hand-built ones.

**Boundary:** yes. Parts 1 and 2 are each a part of their own with an
adversarial read; the page's parts come after them. **30 h.**

**As built, row 12, part 1** (#1169; `internal/session/protocol.go`,
`permission_answer.go`, `move.go`, `local.go`, `internal/agentproto/claude.go`,
`internal/api/ws_viewer.go`, `internal/proto/control.go` and `way.go`,
`web/e2e/stub-protocol.mjs`), before the by-hand checks above:

- The operator's own chat connection is one test, `operatorChatLocked`:
  `operatorAnswers` (owner, no link, a controller), the subscription's
  `ViewerSocket` (an `AttachOptions` word only `ws_viewer.go` gives), not
  quiet (a run's chat), and the session's `Crew` nil. The welcome's
  `expand`, the `way` message's `expand` and the unmarked send all read
  it; row 12's part 2 sends the commands by it too.
- `submitProtocol` sets `Message.Expand` at the one line that builds the
  queued message, judged as the submission is queued, under the session's
  lock; the entry's `expanded` is the message's. A submission that asks
  for it where it cannot be honoured (another connection, a question, a
  decision, a relay, a driver with no mark, a terminal) is refused
  `ErrNoExpand` (`not_sent`), nothing written: a line is never sent
  otherwise than it asked, so no layer drops the word it does not honour.
  `peer.go` passes a viewer's `expand` on as it came, and the session
  refuses it there (its connection never has `ViewerSocket`). A sender who no longer
  stands when the message's turn comes withdraws it unwritten, as before.
  The Go fields are `Submit.Expand`, `Welcome.Expands`, `Way.Expands` and
  `TranscriptEntry.Expanded` (JSON `expand`, `expand`, `expand`,
  `expanded`), so that the source walk watches `Expand` and
  `ViewerSocket` alone (`expand_walk_test.go`: their sets and reads, each
  counted in its one file).
- After a move, the session sends each viewer its own `way` frame, the
  operator's own chat connection's with `expand`.
- The Claude Code driver writes an expanded message with no
  `client_composed` key; accepts a message a `result` names
  (`user_message_uuid`, `user_message_uuids`) that no replay accepted, by
  that name only; and draws a replay line of `<local-command-stdout>`
  under an id it did not write as the agent's words (`local:<id>`).
- No real run was recorded through this driver: the fixture
  `hand-built-expand.jsonl` is built from a recorded run's shapes at
  2.1.332 and says so. `ClaudeMinVersion` stays 2.1.331 until the
  by-hand check says whether that version behaves the same.
- The stub takes an unmarked message as the fixture does (`/compact`,
  `/fix-issue`, any other `/name`, `@path` inside its folder) and keeps
  each message's mark in `<conversation>.marks`.

**As built, row 12, part 2** (#1169; `internal/session/commands.go`,
`internal/proto/commands.go`, `internal/agentproto/claude.go`,
`web/app/utils/protocol.ts`, `web/e2e/stub-protocol.mjs`):

- `way.Command` and `ProtocolEvents.Commands(list)`: a driver hands the
  whole list each time. The Claude Code driver reads the `initialize`
  answer's `commands` once the shape check passed (the payload's
  `commands` key alone), each `system/commands_changed` list, and, where
  neither came, `system/init`'s `slash_commands` names; a list that is
  not an array of objects with a string name changes nothing, and past
  1,000 entries the rest is not read.
- The session (`cleanCommands`) keeps a name only of the shape and bound,
  once, its aliases of the same rules, never one that is a kept command's
  name or an alias already given (so a name and an alias never mean two
  commands), its words
  and hint on one line with every control, format and line-separator
  character dropped, cut at a character with `…` for the words; at most
  200, `more` past them. An unchanged list is not sent again; a change
  within `CommandsEvery` (1 s) of the last send is held and sent once,
  the last list, by the session's clock (`Options.Now`, `AfterFunc`).
  The list lives on the chat (`protocolWay.commands`): a move back to
  the terminal lets it go, a held send of a chat that went is dropped, a
  restarted child's list replaces it.
- Sent by `operatorChatLocked` alone: after the transcript's replay in
  `AttachWith`, at a change, and after the `way` message of a move, on
  any chat (a driver with no mark included: who may see the list, not
  what a line does).
- `proto.TranscriptCommandsMsg` with `Valid`, `EncodeCommands` (never a
  frame past its bounds) and `DecodeCommands` (strict); the app's
  `decodeTranscript` takes `commands` only within the same bounds
  (`commandsValid`). The stub's `initialize` answer lists a made-up set
  (`compact`, `clear`, `model`, `fix-issue`) and a change follows each
  change of `<conversation>.commands`.

## Decision before any builder

**Answered by a maintainer on 2026-11-24, for Claude Code: (a), any
sign-in the program already has.** Rows 1 to 7 are built to it, and rows
8 and 9 after step 2's trust design. Codex (row 10) and each Agent
Client Protocol agent (row 11) wait for answers of their own. The
decision as it was put:

One decision must come before any builder starts, and only the
maintainers can make it, after reading the pages listed above (Sign-in
and the vendors' pages):

**Which agents' interfaces Conductor builds on, and for which
sign-ins.** For each agent: (a) with any sign-in the program already
has; (b) only where the program reports an API key; or (c) not at all.
This plan is written to (a) for Claude Code (rows 1 to 7, and 8 and 9
after step 2's trust design), and builds Codex (row 10) and each Agent
Client Protocol agent (row 11) only after its own answer. Answer (b) for
Claude Code adds to row 4: the shape check reads `apiKeySource` from
`system/init`, and a start that reports none goes back to the terminal
with one sentence ("Chat needs this agent to use an API key."), about
one more hour. Answer (c) for Claude Code ends rows 2 to 9 before they
begin.

**Step 2's trust design (design 14): answered by a maintainer on
2026-11-28: (a), (a), (a).** Row 9 is built to them (#1125); row 8, which
carries the way into a ticket plan's approval, is not built yet, so a
run from a ticket's plan and an agent trial run their members in their
terminals. The questions as they were put, three, each answered by
choosing one. Rows 8 and 9 are written to the first answer of each.
In every answer a member's chat has Conductor's tool server alone, and
a session launched with an added folder stays in its terminal.

1. **How a crew's member comes to run as a chat.**
   (a) In its terminal to the agent's prompt, its trust answered there by
   a person as today, then moved by the engine before its prompt is sent
   (design 14): rows 8 and 9 as written. Per attempt it costs a second
   start of Claude Code (a few seconds, the folder's `SessionStart`
   hooks run twice), and a folder's question about its tool servers is
   answered by a person in the terminal before the member moves.
   Recommended: the agent's own program asks its own questions in the
   folder first, and the member then works with the project's own
   instructions. (b) In its terminal through its first turn, then
   moved, a person's rule: about 3 hours less in row 9, and an attempt's
   first turn, most of its work, runs in the terminal. (c) A chat from
   its first moment with the person's own settings alone
   (`--setting-sources user --strict-mcp-config`): about the same hours
   (the move's 4 give way to a launch that starts a chat, which step 1
   does not build, about 5), I21 and Out of scope change, and members
   work without the project's instructions, rules, skills and hooks.
   (d) Not in step 2: row 9 is not built, and row 8 keeps the Agents
   page.
2. **Where Chat is chosen.** (a) Per crew, "Members run as: Terminal |
   Chat", Terminal by default, fixed at each launch and carried into a
   ticket plan's approval; a person's own session keeps Chat after its
   first reply, with no default. Recommended: the choice sits with the
   crew, where its members' arguments and yolo are chosen, and nothing
   changes for a crew that does not ask. (b) As (a), with a server-wide
   default in Settings that a crew without a choice follows: about 2
   hours more, and Out of scope's Settings line changes. (c) As (a), with
   a person's launch "Open as Chat", moved at the prompt by the member's
   rule: about 4 hours more, and I21 gains a person's clause.
3. **The permission mode of a member's chat that is not yolo.** (a) As
   its terminal where the person chose: Conductor passes no mode, so the
   chat takes the person's own `permissions.defaultMode` as the
   terminal does; with none set, Claude Code's built-in default for a
   `-p` run, Manual, where the terminal's is `auto` (observed
   2026-11-25: design 14). Recommended: a crew behaves in Chat as
   the person configured it, and with nothing configured it asks the
   operator more than its terminal would. Where the mode is `auto`, the
   classifier runs what it judges safe with no question, and denies what
   it blocks (Claude is told why; nobody is asked) until
   3 blocks in a row or 20 in all, when it asks the operator; a
   critical-path removal is denied, and a first read outside the working
   folders is not asked about. (b) Manual (`default`), as a person's
   chat: every call that needs approval waits for the operator, and a
   run of several members waits often. (c) The crew chooses, as its
   terminal or Manual, as its terminal by default: about 2 hours more.

## Defaults this plan is written to

Any of these a maintainer may overturn; one line each, the default and
the other answer.

| What | Default | The other answer |
|---|---|---|
| The names | "Chat" and "Terminal" for a session's two views; the people's chat is labelled People | "Conversation" for the agent's thread, and the people's chat keeps "Chat" |
| Who may answer a request | the operator alone; decide holders once a request is a durable record (a later row) | decide holders now, which adds a decide route for a session's permission question to row 6 |
| Sync | a chat's transcript counts as captured output and never leaves the machine | the agent's words sync and its tools' outputs do not |
| History | the journal keeps today's kinds, not the agent's words | a `session.said` kind with its bound, its test and its share of the record (a row of its own) |

## Out of scope

- **The terminal way's own delivery.** A terminal session's messages are
  still typed (paste, pause, Enter, screen checks), and its state is
  still read from its screen beside its hooks. Delivering them at a
  turn's end through the agent's own hooks and reading a turn only from
  its signals is the work that follows, issue #1092 ("session: the
  terminal way delivers through the agent's own hooks and reads a turn
  from its signals").
- **A guest's line expanded, and the operator's line from another
  machine through a switchyard.** Only the operator's own typed line on
  the server's own socket is left for the agent to expand (I19, row 12).
- **Conductor's own folder trust, and, for a person's own session, a
  start that is a chat from its first moment, a Settings choice of where
  agents run, and a way chosen at launch.** Every session starts in its
  terminal, where the agent asks its own trust question; a crew's way is
  design 14's.
- **A conversation drawn over a terminal session from the agent's own
  files.** Two truths of one session, and `docs/plans/history.md` keeps
  Conductor from opening those files.
- **A person's launch message passed as a command-line argument.** It is
  kept out of the session's recorded command
  (`internal/api/sessions.go:47-53`). A crew member's first prompt is
  given at its launch (#1302): its line only names the file it is in.
- **A live hand-off of a running turn, and a fork.** Two writers, or two
  conversations.
- **Hosted services of any kind.** Nothing here runs in or talks to a
  service.
- **A protocol session on another machine.** The host link's boundary
  row, later.
- **A managed run's permission request as a durable decision record**,
  its routing, the decide grant's surface and the phone's push: a
  boundary row of its own after a ledger migration of its own.
- **"Always allow" and a mid-session change of the agent's permission
  mode.** The operator's alone when they come.
- **The phone's chat.** The page works at phone width; its design is
  later.
- **The Overview, receipts, the verify queue and rules over a finished
  piece of work.** Later rows, which the entries are designed to feed
  (design 5).
- **Brakeman's turns on the protocol way.** They stay in the terminal.
- **Messages sent into a running turn** (Codex's `turn/steer`, the Agent
  Client Protocol's extensions): queued for the turn's end in the first
  cut.
- **The Agent Client Protocol's version 2, and its file-system and
  terminal client methods.**
- **The comments and Settings text in `internal/agents/codex.go` saying
  Codex runs hooks only with `features.hooks`** (Codex's hooks page now
  says "Hooks are enabled by default" and skips untrusted ones): a
  defect of the terminal way outside this stream, for an issue of its
  own.

## Amendments to other documents

Made with this plan:

- `docs/plans/agent-harness.md`, 3.2 Non-goals and 14 (Agent integration):
  each sentence that rules out an SDK or app-server transport gains a
  pointer: the terminal way is never removed or replaced, and
  `docs/plans/chat-or-terminal.md` adds a second, optional way of
  running a session through an agent's own documented structured
  interface.
- `docs/repository-map.md` lists no plan by name, so it is not changed
  here; rows 1, 2, 4 and 7 add their packages' rows when they land.
- `docs/plans/runtime.md` gets its one sentence with row 1, not here.

## Acceptance

Each step is done when its observations have been made by hand and
recorded in `docs/features.md`'s entry, not when its rows are merged.

**Step 1.**
1. On a Linux server and on the desktop app's server inside WSL, with
   nothing configured by anyone: a Claude Code session opened in its
   terminal, where Claude Code asks its own trust question in a new
   folder; before its first reply the switch says Chat opens after it;
   after a turn, turned to Chat; a turn with a tool step and a file
   change; a permission question answered Allow once and another Deny by
   the operator; Stop ending a turn.
2. The same session through a view link: the chat whole, the question
   without buttons; through a control link: a message sent, no answer
   possible.
3. The session moved back to the terminal after a turn, the terminal
   showing the earlier turns and taking one, moved to Chat again, the
   chat taking one with the terminal's turn in its context; the
   session's id and link unchanged.
4. An installed version below the gate offering no Chat, with its one
   sentence.
5. A terminal session's frames, attention, submissions and records as
   before: the whole Go race suite, vitest and Playwright passing, with
   only the tests row 7 lists changed.

**Step 2.** After its trust design: a managed run of the example crew
with its Claude Code members running as chats, its log naming each
attempt's way, its tasks finished by their results.

**Step 3.** Per agent, after the maintainers' decision: its row's
by-hand checks recorded.
