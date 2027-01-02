# Features

Scope notes for the workbench redesign. The source mockup is the
claude.ai/design project "Conductor Mockups" (screens 1a workbench, 1b wall,
1c runs, 1d launch, 1e share, 1f join, 1g carousel). This file records what is
being built, the decisions taken along the way, and what each round left
for a person to verify. The bugs known and what is deliberately
deferred are GitHub issues, worked on the project board (AGENTS.md, Issues
and the project board; [tasks-todo.md](tasks-todo.md) maps its old entries
to their issues); the "Deferred" lists under the rounds below are the
history of when each item was set aside.

## Delivered (2026-09-28)

Everything under Planned below shipped on the `workbench-redesign` branch.
The list is kept as the description of what exists; see `docs/protocol.md`
for the wire details.

## Delivered (2026-09-30)

- **Crews** (2a Crews, 2b Crew running). Saved teams of up to 12 agents with
  role prompts, start conditions and optional per-member git worktrees, run
  from the Crews page or `conductor up`; the run page has tiles, handoffs,
  broadcast, run links and stop. See the README (Crews) and
  `docs/protocol.md` (Crew runs); hosted crews and worktree cleanup are below
  under Future features.

## Delivered (2026-10-01)

- **Round 3**: the deferred items of rounds 1 and 2 and the crew storage of
  plan 1; then the sidebar rail, example crews, the working-directory picker
  with the git check, agent availability, shell completion and fullscreen on
  every page. See the README (Sidebar and keyboard shortcuts, Crews, Agent
  catalog, Shell completion) and `docs/protocol.md` (`GET /api/paths`,
  `GET /api/git/check`, `POST /api/crews/examples`, `available` and `site` on
  `GET /api/catalog`). The round 3 decisions below describe what exists.

## Planned

### Client only (no protocol change)

- **Status marks.** Every surface draws a session's state with one of five
  marks and its word, as the status section of
  [design/system.md](design/system.md#status) says; a run's tasks, members,
  graph and cards speak the same language, a task's own states (waiting,
  ready, done, failed, cancelled) with marks of their own, and a run says
  one sentence ("2 of 6 done · 1 working · 1 checking · 2 need you"). Terracotta stays on the
  brand mark only, per [design/brand.md](design/brand.md). JetBrains Mono for
  code and terminal chrome.
- **Workbench** (1a): the sidebar becomes the session list grouped into Needs
  you, Running and Exited, with a filter box. The selected session fills the
  main pane. A right-hand inspector has People, Files and Activity tabs; Files
  replaces the current slideover. The Sessions table page is removed.
- **Wall** (1b): header chips by state; a tile that asks says the start of
  its question at its foot (the queue panel beside the grid is gone since
  UX1 PR-18: a question is answered in the sidebar's Needs you, the pill or
  the expanded tile's bar, which sends text plus Enter over a control
  connection).
- **Carousel** (1g): film strip of all sessions with a rotation progress bar,
  a "next up" line, and a "jumped here" note when follow mode moved. Follow
  mode holds for two intervals (at least 20 s), not forever, so a stray
  prompt cannot freeze the rotation. The rotation holds while the mouse
  moves over the slide, and only then: a slide that grows under a
  pointer at rest, as when the strip's thumbnails are closed, keeps
  rotating (#1021).
- **Launch** (1d): "Runs on: Server / My machine". The latter shows the exact
  `conductor host` command, including the host token, and waits for a hosted
  session with that name to appear.
- **Share** (1e) and **Join** (1f): restyle. Join adds a display-name field.

### Needs protocol or server work

Each item touches `internal/proto`, `web/app/utils/protocol.ts` and
`docs/protocol.md` together.

- **Presence.** Display name per connection, a viewer roster (id, name, role,
  link label, since) in the viewers message, and a per-subscriber last-input
  time so "typing" is derived server side. Names are labels, not
  authentication; the UI says so.
- **Structured attention.** Optional `kind` and `options` on attention reports
  so quick-reply buttons render only when the prompt shape is known
  (Claude Code permission requests). Otherwise the UI shows a plain reply box.
  Buttons disable the moment the attention state changes.
- **Activity log.** Bounded per-session log of attention transitions, inputs
  during needs-input, link changes and joins. Feeds the Activity tab (and,
  until UX1 PR-18, the wall's Answered list; who answered stays in a
  session's Activity and its History record).
- **Session metadata.** Git branch (read at launch for server sessions,
  reported by the host for hosted ones), host OS user, per-link viewer count,
  client-measured transport round-trip time.

## Round 2: crews, adding agents, events and hooks (planned 2026-09-29)

Source: claude.ai/design project "Conductor Mockups v2" (`Conductor Mockups
v2.dc.html`, screens 2a Crews, 2b Crew running, 2c Add agent, 2d Events).
Plans: `docs/superpowers/plans/2026-09-29-data-dir-and-catalog-editing.md`,
`2026-09-29-events-and-agent-adapters.md`, `2026-09-29-crews.md`, executed in
that order.

### Decisions

- **Persistence.** A writable data directory (`dataDir`, env
  `CONDUCTOR_DATA_DIR`, default `~/.conductor` since round 3, `conductor.d`
  next to the config file before) holds `catalog.json` (agents added or hidden
  from the UI), `crews/` (one file per crew), generated hook assets under
  `hooks/` and the Conductor skill. The config file stays read-only; the data
  directory overlays it.
- **Hook wiring.** Inject at launch wherever the agent's CLI allows it
  (Claude Code `--settings`, Codex `-c`, pi `--extension`, aider env vars,
  OpenCode `OPENCODE_CONFIG_DIR`); everything else gets an explicit
  "Install on this machine" that merges a Conductor block into the agent's own
  config, plus copyable snippets and `conductor hooks install <agent>` for
  hosts. Conductor never edits an agent's files without a click or a command.
- **Events are a superset of attention.** The per-session activity log
  already broadcasts join, leave, attention, input, link and status entries.
  Round 2 adds `progress`, `artifact`, `handoff`, `tool_use`, `tool_denied`
  and `error`, a `POST /api/sessions/{id}/events` route the agent token may
  call, `conductor notify --event`, and an admin SSE feed of every entry.
  Attention state (`needs_input`, `working`, `done`) is unchanged and still
  derived from the same reports.
- **Supported agents.** Events and one-click install exist only for agents
  with an adapter (table below). Any other catalog entry still works with
  bell/OSC, the new screen-pattern detector, or `conductor notify` called by
  hand. Gemini CLI is not added: it is superseded by Antigravity (`agy`).
- **Crews** (2a and 2b) shipped in full on 2026-09-30; see Delivered above.

### Agent adapter matrix

| Agent | Command | Waiting-for-input signal | Turn done | Tool events | Wiring | Verify before shipping | Yolo recipe (what it turns off) | Trust prompt | Session recipe (id; resume) |
|---|---|---|---|---|---|---|---|---|---|
| Claude Code | `claude` | `Notification`/`PermissionRequest` hooks (with options); `idle_prompt` (a minute at rest) is done, not a question (round 4) | `Stop` | `PostToolUse`, `PermissionDenied`, `SubagentStop` | launch: `--settings <hooks/claude.json>`; with Conductor's tool server, `--mcp-config <hooks/claude-mcp.json>` and one `--allowedTools` of Conductor's own reporting tools (the guide, reports, state, a question to a person, a task's own tools), so that the agent does not ask for them or its auto mode refuse them; no settings file holds a rule (#1143) | — | `--dangerously-skip-permissions`, `skipDangerousModePermissionPrompt` in the `--settings` file (every permission prompt; `.git`, `.claude` writable; deny rules hold; the trust question stays, so the trust is saved before the start, #1497) — live, 2.1.287 | `Is this a project you created or one you trust?` — live; no per-launch trust: without yolo, trust the repository once (its worktrees follow). Claude Code's question about a folder's tool servers is a startup question Conductor recognises and shows; Conductor offers no answer for it: it is answered in the terminal with the program's own keys (#1252) | set `--session-id {uuid}`, then hook `session_id` (latest); `--resume {id}` — live |
| Codex CLI | `codex` | the bell (`tui.notification_method="bel"`), rung for every notification but `async-question` (`tui.notifications`, 0.161, 2026-10-14: a question Codex asks while its turn goes on rings nothing, #186), and the `PermissionRequest` hook; its window title says it works (`tui.terminal_title=["activity","run-state"]`: "⠋ Working" through a turn, "Ready" at rest, seen with 0.161 on 2026-10-14), read by the catalog's `workingTitle` as `working` (source `title`), and a wait raised while it says so (its own question it goes on from, a bell) gives way a second later (#186); its program status (OSC 7501, 0.163 and later: `working`, `blocked`, from 0.164 with the kind of what blocks it, and `working` while an async question is pending where the title says Action Required) retires the title once read, settles waits as the title did and raises one for a form no pattern knows (source `status`, #197) and one for a turn it says ended in an `error`, "The agent's turn ended in an error; its terminal says why", which stays until it works again, a later done, an Enter in the terminal or the end (#991); the end of a turn is done, not a question (round 4), and the bell it rings after its done is that turn's own, not a question, until the next Enter (2026-10-11); its command approval ("Would you like to run the following command?") read off the screen for the session's whole life, with its words and choices `y`, `p`, Esc (0.161, 2026-10-11), and its form asking to allow a tool of an MCP server ("Allow the conductor MCP server to run tool "guide"?", 0.163.0 to 0.169.0 from Codex's source, #716) read off the screen the same way, its choices read off the form (Allow, Allow for this session and Always allow each its digit, the two that remember it mode answers; Cancel Esc, which cancels the call and closes the form with every form Codex had waiting behind it, a server's own among them, not asked again, their calls still waiting, as Esc typed in the terminal does), the four choices from 53 columns wide and the two at 40 too: narrower, on a screen that is not plainly the one form and on a hosted session whose host did not say it reads forms (an earlier release's, or one published to a switchyard: only a host whose register says `forms` is sent the form, #970, and asks it as a server session does), no choices are offered and it is answered in the terminal; the same form shown right behind an answered one is held as answered, answered in the terminal | `notify` (agent-turn-complete) → done; the hidden title thread's turn is ignored | experimental `hooks.json` (`features.hooks`), not on Windows | launch: `-c notify=[…]`, `-c tui.notification_method="bel"`, `-c tui.notifications=[…]`, `-c tui.terminal_title=["activity","run-state"]`; file: `~/.codex/config.toml` + `~/.codex/hooks.json` | `-c` array syntax; PermissionRequest hook shape | `--dangerously-bypass-approvals-and-sandbox` (every approval and the sandbox) and per launch `-c projects={"<repo>"={trust_level="trusted"}}` — live, 0.159.0 | `Trust this folder?` (Enter accepts and saves it) — live; its other answer is Quit in 0.161 (Down, Enter), which ends Codex, labelled "No, quit" | not settable; notify `thread-id` (lowest: the title thread reports too); `resume {id} -c tui.resume_cwd="session"`, same directory — live |
| Antigravity | `agy` | bell (no notification event) | `Stop` | `PreToolUse` (working; a `toolCall` without the `error` field) / `PostToolUse` (`toolCall.name`) | file: `~/.gemini/config/hooks.json` (global) or `.agents/hooks.json` (project) | exact global path | `--dangerously-skip-permissions` (tool permission requests) — help; and per launch `--settings {"trustedWorkspaces":["<the folder it starts in>"]}`, never saved, left out beside a `--settings` of the launch's own arguments (it reads the last alone) — live, 1.6.2 | not noticed: without yolo it asks for every folder by its exact path, a worktree too | not settable; hook `conversationId` (installed hooks only); `--conversation {id}`, same directory — live (`-p`) |
| Copilot CLI | `copilot` | `notification` (`permission_prompt`) | `agentStop` | `userPromptSubmitted`/`preToolUse` (working), `postToolUse`, `errorOccurred` | file: `~/.copilot/hooks/conductor.json` (own file, no merge) | permission prompt key bindings for options | `--yolo`, `COPILOT_ALLOW_ALL=true` (every tool, path and URL; the env var also skips its trust question; deny rules win) — live, 1.0.59 | — (the recipe skips it) | set `--session-id {uuid}`, hook `sessionId`; `--session-id {id}` — live (the hook's `sessionId` not live) |
| Cursor CLI | `cursor-agent` | bell / pattern (CLI fires no waiting event) | `stop` | `beforeSubmitPrompt`/`preToolUse` (working), `postToolUse`, `afterFileEdit` | file: `~/.cursor/hooks.json` (merge) | CLI binary name; which events the CLI fires today | `--yolo --trust` (command and MCP approvals; `--trust` skips workspace trust) — docs | — (the recipe skips it) | not settable; hook `conversation_id` (installed hooks only); `--resume {id}`, same directory — docs |
| OpenCode | `opencode` | plugin `permission.asked`, `session.idle` | `session.idle` | `tool.execute.after`, `session.error` | launch: `OPENCODE_CONFIG_DIR=<hooks/opencode>` if additive, else file: `~/.config/opencode/plugins/conductor.ts` | whether `OPENCODE_CONFIG_DIR` adds to or replaces the default dir | `--auto` (every permission not explicitly denied) — docs | — | none this round (plugin capture deferred): Relaunch |
| pi | `pi` | `agent_end` | `agent_end` | `tool_call`/`tool_result` | launch: `--extension <hooks/pi-conductor.ts>` | — | none: pi has no permission system | — | set `--session-id {uuid}`; `--session-id {id}`, same directory — source |
| oh-my-pi | `omp` | as pi | as pi | as pi | file: `extensions:` entry in `~/.omp/agent/config.yml` | pi extension API compatibility (issue #2166) | `--yolo` (approvals unless a deny policy matches; its default already) — docs | — | none this round (plugin capture deferred): Relaunch |
| aider | `aider` | `--notifications-command` | same | none | launch: `AIDER_NOTIFICATIONS=true`, `AIDER_NOTIFICATIONS_COMMAND` | confirmations (`(Y)es/(N)o`) need the pattern detector | `--yes-always` (every confirmation, shell commands included) — docs | — | none this round (its handle is a chat-history file): Relaunch |
| Goose | `goose` | bell / pattern (no waiting event yet) | `Stop` | `UserPromptSubmit`/`PreToolUse` (working), `PostToolUse` | file: `~/.agents/plugins/conductor/hooks/hooks.json` | — | `GOOSE_MODE=auto` (tool approvals; its default already) — docs | — | set `session --name cdr-{uuid}`; `session --resume --name {id}`, same directory — source |
| Amp | `amp` | `agent.end` (in-process plugin) | `agent.end` | `tool.call`/`tool.result` | file: `~/.config/amp/plugins/conductor/` | plugin API surface | `--dangerously-allow-all` (every tool approval; the flag in the rebuilt CLI unconfirmed) — docs | — | none this round (plugin capture deferred): Relaunch |
| DeepSeek Harness | `dsh` (with the TUI plugin) | plugin events `question-asked`, `permission-requested` | `session completed/failed` | none | file: dsh plugin | developer preview; plugin API changes | `DSH_PERMISSION_MODE=danger-full-access` (its sandbox and every approval) — source | — | none (unverified): Relaunch |
| Shell / anything | any argv | bell / OSC / pattern | exit | none | — | — | none | — | none: Relaunch |

### Open verification (round 2)

- Each "Verify before shipping" cell above is a manual check against the
  real CLI before that adapter is marked supported on the Events page.
- The screen-pattern detector strips ANSI sequences and matches the last
  line after 500 ms of silence; TUIs that redraw continuously (spinners) may
  never go quiet. Ship it as opt-in per catalog entry.
- **Crews: Claude Code's workspace-trust dialog.** A member in a fresh
  worktree starts in a directory Claude Code has not seen, so it may open with
  its "trust this folder" dialog. The run engine types the role prompt once the
  session is ready (the agent waits for input, or its output has gone quiet) and
  cannot tell that dialog from the prompt, so the dialog may take the typed
  prompt. Launch a crew of `claude` members with worktrees in a repository
  Claude Code has not trusted and see whether the prompts land.
  Answered in round 4: the dialog appears even with the bypass flag, and the
  typed Enter answered it (Claude Code chose "No, exit"); the run now holds
  the prompt while the question shows (Crew runs in `docs/protocol.md`), and a
  worktree of a trusted repository asks nothing.
- **Crews: long one-line role prompts.** A role prompt is typed as one line,
  its line breaks and tabs made spaces as a handoff's or a broadcast's are,
  with a carriage return at the end, so no agent takes the second line of a
  prompt as a further message. What is left to check is whether each agent TUI
  that matters takes a long single line (a paragraph of a few thousand
  characters) as one message, rather than truncating it or treating a fast
  burst of input as a paste; bracketed paste stays the deferred fix for agents
  that need it.
  Answered in round 4: Codex took every one-write prompt as a paste (a
  newline, not Enter) and Claude Code any over 800 bytes; prompts, handoffs,
  broadcasts and replies now go in as a bracketed paste and a separate Enter.
- **Crews: end to end.** In a git checkout under the allowed roots, create the
  crew `api-sweep` with worktree isolation and the members `lead` (`claude`,
  immediately), `core` (`claude`, immediately) and `tests` (`shell`, after
  `core`), and launch it.
  - `git worktree list` shows the new worktrees; the lead and core terminals
    received their prompts; when core first reports done, the tests session
    starts.
  - From core's terminal run `conductor notify --event handoff --to tests
    --message "/v1/users ready"`: the tests terminal shows `Handoff from core:
    /v1/users ready`.
  - Tick two tiles and broadcast a line: it lands in both. Flag one member as
    needing input (`conductor notify --state needs_input` in its terminal) and
    broadcast again: it is skipped and named on the line at the foot of the
    page.
  - **Share crew**, open the link in a private window: every member tile is
    there, read-only.
  - `conductor up api-sweep` from a shell with `CONDUCTOR_WORKBENCH_TOKEN` set
    prints the run URL.

## Open verification

- **A new folder's first commit, by hand** (UX3 R90). Proved on Linux, and
  on a file system without an exclusive rename only through a seam. Owed: a
  new-folder trial launched from the desktop app in a Windows folder (WSL,
  `/mnt/c/...`), and one on a Mac (the folder is used by its path there,
  checked before and after each git): the trial starts, the folder holds one
  commit and its files, and a second launch makes none.
- **Let agents work in a folder, in the desktop app, by hand** (UX3 R30, R65). Launch
  agent on a folder outside those agents may use: Let agents work in <folder>, the home
  folder's question, a link's Use that folder, and the folder kept in
  Settings after the app restarts. On Windows the press is not offered yet.
  The same press under the folder of a crew, an agent trial, a Dispatch
  project and Brakeman, in the app on Windows and on a Mac (UX3 R76).
- **The desktop app starts, or says why it cannot** (#1404). When its server
  does not start, a window of the app says why in one sentence (the data
  folder cannot be opened, its disk is full, it is in use by another start, a
  restore or an export, no answer within a minute, the server is missing, or
  anything else with the exit code), with Restart it and Read its log. Once
  what is wrong is mended, Restart it goes on to the workbench, signed in.
  Closing the window quits the app. A server that dies after it has run still
  has the system's message box. Owed by hand on Windows: the exit code comes
  through `wsl.exe` (the data folder in the distribution at mode 000, then
  start the app: the window names the folder).
- **What the dialogs remember across a start of the desktop app, by hand**
  (UX3 R89). In the app on Windows and on a Mac: launch an agent as Chat,
  save an agent trial, and see the note on Chat's terms; quit the app and
  start it again: Launch agent comes back with that agent's Run as at Chat,
  New agent trial with the trial's agents, folder and Check line, and Chat
  pressed again draws no note.

- **Claude Code's dialogs.** Their choices are read off the dialog (#288),
  checked in a PTY against Claude Code 2.1.304 on 2026-10-19: a digit picks
  at once in a tool's permission dialog and in AskUserQuestion, and the
  plan's "Tell Claude what to change" only takes the highlight into its
  feedback field. A later release that changes the footers or the
  highlight `❯` needs the Claude Code question in
  `internal/catalog/defaults.go` checked again (no agent runs in CI).

## Decisions

- **Theme is system wide.** One dark or light setting for the whole app. The
  mockup's dark wall next to a light workbench is not a per-screen theme; the
  wall follows the global mode.
- **No join preview.** The mockup showed a snippet of terminal output on the
  join page before the guest steps in. Removed: a share URL fetched by a link
  unfurler or crawler would expose session content without anyone choosing to
  join. The join page shows only the session name, agent, host and the role the
  link grants. Content appears only after the guest joins.
- **No Runs nav item** until there is something behind it.

## Light folders for a crew's agents (#1488; 2026-12-31)

The owner's five lines, from the plan of 2026-12-31 to make crews work
anywhere, and what came of each. No setting was added.

- **A second worktree gets its packages in seconds and takes almost no
  extra disk.** An npm install among a manifest's setup steps is run once per
  package list: the first worktree installs as the manifest says, the next
  is given the same files (clones on macOS, hard links elsewhere) and npm
  confirms it. A Mac volume that makes no clones installs in every worktree,
  as before. Measured on this repository's own web packages (40,199 files):
  a clean install takes 46 to 78 seconds and 747 MB, a shared one 17 seconds
  and 20 MB. pnpm, Bun, uv and Go share by themselves.
- **An agent adds or removes a package; no other worktree changes.** npm puts
  another file in a file's place and never writes into one, so what it does
  is its own worktree's. The exception, on Linux, is a program that rewrites
  a package's file in place, such as a project's own patch script: that shows
  in the worktrees that share the file now, as with pnpm's store. It is never
  handed on: packages are shared only byte for byte as npm left them, so the
  next worktree, and with it the checkout a result is checked in, installs
  anew.
- **The project's package list changes; Conductor installs once, and later
  worktrees share the new set.** Two worktrees that ask at once install once.
  A set that no worktree asked for in a day goes, but the last one.
- **The app's servers start only when an agent or a person uses them.** The
  agent asks with one call (`task_app`, `conductor task app`; `--again` starts
  it on the code as it is then) and is told where it answers or why it did
  not start; a person's opening of the preview is the ask, and the preview
  page says that it is starting, or why it stopped, with Start it again.
  Two that ask at once share one start, and a service that dies takes the
  others with it, so that an app runs whole or not at all. A finished piece
  of work still has its app started once, in the checkout its checks run in:
  that it starts is part of what is checked. A server listening on the
  app's port in its place, to start it at the first request, was tried on
  paper and dropped: an agent that frees a port by ending who listens
  there would end Conductor.
- **A crew finishes, and its agents stop; once its work is merged, its
  folders go away by themselves; folders with unmerged work stay.** Each
  session ends with its agent's turn, a minute later at most; it stays to be
  read, and is not started again. A crew that failed has not finished: its
  agents stay, to be asked what went wrong, until somebody retries it, accepts
  its result, continues it or stops it. Merged is what git finds in the project's
  own branches, whoever hosts them: a merge, a squash and a rebase alike.
  (Later work often changes a squash's lines again: of 232 merges of this
  repository replayed as squashes, 230 are still seen with all the later ones
  on top, where a look at the last commit alone saw about half after five.) A
  folder stays while it holds a commit, a change or a file that is not
  merged, while another repository or another crew's folder is in it, or
  while somebody works in it, and no branch is ever removed.
  What git ignores goes with its folder. Finished crews of before the update
  are looked at the same way.

Not here: a folder whose work was merged only on the host, until the person
has pulled or fetched; one rebased there commit by commit whose lines later
work changed before that; packages of a crew that runs on another machine;
yarn's packages.

## Room on the machine (#1490; 2026-12-31)

Three of the lines of the same plan's second step; the other two are below.

- **Disk or RAM runs low; the next crew waits, says why, and goes on by itself
  when there is room.** Low is less than 10 GB of free disk or 2 GB of
  available memory, and on a small machine a tenth of what it has when that is
  less. The run is there, "Waiting", and its page, its card on Crews, its task
  and its ticket say what for: "no room on this machine: 9.9 GB of disk free,
  less than 10 GB". The machine is looked at every ten seconds, and one crew
  begins at a look, the one that has waited longest, so that the next look
  sees what it takes. Until it begins no member of it starts by hand. Only a
  crew that has not begun waits, also when it is continued: one at work goes
  on, since its end is what frees memory and its merge its folders. One that
  then finds no place among the server's sessions goes on by itself once there
  is one. A number that cannot be read holds nothing back. A server whose
  machine is always that full can turn the waiting off (`crews.waitForRoom`).
- **The bar shows free disk and RAM, and what the crews take.** At the right of
  the bar at the foot, beside Commands; amber while it is low. A press opens
  the table: what is free, each crew with its memory and its folders, the
  folders of crews that ended and are not merged, and the packages they share.
  Every page is told by the events stream, at each look; nothing asks.
- **Each finished ticket shows what it took: time, processor, RAM, disk and
  tokens.** On the run's card on its ticket: "took 12 min, 32 min of
  processor, 1.2 GB RAM, 3.1 GB disk, 45.3M tokens in, 120.4K out"; a ticket
  with several runs says what they took together. What is counted is every
  program Conductor started for the run (its agents, its checks, its setup,
  its app) with all that those started; memory is the most held at once, disk
  what the run's own folders held at its end. While older runs of the ticket
  are not shown, the words are about "the latest" ones. Tokens are read from
  the agent's own record at its session's end: Claude Code's and Codex's.
  Another agent's sessions are said to be not counted, never left out in
  silence, and so is a Codex session stopped before its first turn ended,
  which never said which record is its own.

Not here: a crew on another machine waits for and counts nothing there; a
phone's line has no numbers; programs that outlive the one that started them
are no longer counted; a run cut off by the server's end says what was counted
until then, as "at least", and the run that continues it counts its own; the
folders of a crew without tasks count while the server holds its run. On
macOS, where worktrees have clones of the packages they share, the folders
count them in every tree, as the Finder does.

## One line for heavy tests and builds (#1493; 2027-01-01)

The other two lines of the same plan's second step.

- **Several agents start heavy tests or builds at the same time; as many run as
  the machine has room for, and the others wait in a line that you can see.**
  The line is first come, first served, over all crews: the checks of their
  results, which have one turn together, and what their agents hand over. The
  first starts at once; one more starts when as many processors are idle as the
  busiest of those at work uses, as much memory is free as any of them has held,
  and the disk is not low. There is no number per kind of test. Somebody who
  wants a bound on all of it sets `checks.maxConcurrent`. The bar at the foot
  says how much waits ("In line: 2"), a press on it shows each with its crew and
  its time, and the task says it too: "waits in line: npm test".
- **An agent sleeps while its job waits and runs, and is woken once, with the
  result.** It hands a whole test suite or a build to Conductor with one call
  (`task_job`, `conductor task job -- npm test`), and its task file tells it to.
  The call answers when the job has ended: how, the last lines and the log's
  file. Until then the agent reads nothing and asks nothing, so it spends no
  tokens. **Interrupting the agent does not stop the job**: one line in its
  session says later how it ended. So it is for a job that takes longer than a
  call may, about ten minutes.

An agent of a crew in Yolo hands over any command; another only the checks of
its task, of the project and of the tasks its own needs, by their id. It can
stop its own job. Not here: an agent never waits to start, so what makes its
folder ready, such as an `npm ci`, takes no turn, and neither does a quick test
that it runs by itself, a session outside a crew, a crew without tasks, or a crew
on another machine.

## With yolo on, nobody is asked to trust the folder (#1497; 2027-01-01)

- **Claude Code starts at once in a repository it has not seen**
  (`internal/agents/claudetrust.go`; part of #1376). It takes no trust for one
  start alone. So before it starts, Conductor writes what its own question's Yes
  writes: one key in its `.claude.json`, for the main checkout of the folder's
  repository, which covers its worktrees, in the file of the login the session
  starts with. The rest of the file stays as it is, and Claude Code's own lock is
  held meanwhile. Codex and Antigravity take their trust as an argument, as
  before.
- **A planner asks nobody either.** It never runs with yolo, and stays read-only;
  but with yolo on at the server its agent finds the folder trusted. Start stood
  at that question before, in a project its agent had not worked in. As after a
  Yes, the hooks in the project's own settings run from then on.
- **Only the folder's own repository is trusted** (`internal/crew/worktree.go`,
  `RepoRoots`): never another one that the folder's `.git` or its settings lead to.
- **It is asked as ever** with yolo off, in the home folder (Claude Code remembers
  no trust for it, which would cover every plain folder below), and where the
  file is not there, cannot be read or stays locked for five seconds.

## One fix, then a clear end (#1495; 2027-01-01)

- **After a fix, the checker tries only what failed and what the fix
  changed** (`internal/crew/secondcheck.go`). Its task names what the check
  before it found, and on which commit; a done line met then keeps its
  answer, which says where it was tried.
- **When that check fails too, you are asked, once: once more, take it as it
  is, or stop?** In Needs you, where the card says what is still wrong, on the
  run's page and on Brakeman's card. Nothing goes on before the answer, and a
  restart leaves the question standing. Once more is one more fix and one more
  check, which asks again when it fails. Taken as it is, the crew has
  succeeded, and the pull request's text says that the checker asked for more
  and a person took it. Changes you ask for yourself begin the count anew. A
  comparison of several builders asks nobody.
- **A very big ticket gets a proposed split.** Start's draft of its plan shows
  how it could be two or more smaller tickets (`DispatchStartSplit.vue`). One
  press makes them, each under the big one, and the next to build is started
  from there. Kept whole, the ticket's own plan is shown to approve, as ever.
  Nothing is made before the press.
- **A crew that waits says for what** (`internal/crew/waits.go`, #1411): a
  free session place ("all 32 are in use"), its agent at work on another task,
  one of the tasks at work to end, or the project's prerequisites. An agent
  that ended its turn without a result is named so: on the run's page it says
  "No result yet", not "Finished". The ticket and its row say that the crew
  needs you, or waits, and no longer that it is at work.
- **Claude Code's question whether to trust a repository is asked in Needs you
  again** (part of #1376). Claude Code 2.1.358 changed its words, so a crew in a
  project its agent had not worked in stood at that question, and Conductor said
  that it ran.
- **Codex asks a crew nothing about its own update.** Once a newer version is
  out, Codex asks at every start whether to update, and Start with Codex as the
  builder stood there before its plan was begun. A crew's Codex and a planner's
  are told not to ask; one that a person starts asks as ever.
- **Who builds and who checks stay as you picked them** while the plan is
  written: after you left the page, after a reload and on another device. And
  what a crew asks names its ticket, where it said "Builder and checker" of
  every crew.
- **An agent's question stays through a turn its agent begins by itself**
  (#1456). Claude Code goes on by itself when a command it left in the
  background ends, and its question, still unanswered, was gone. It goes now
  only when it is answered or the agent works on something it was told. So it
  is for a crew's agent that says it is blocked.

Not here: a ticket whose plan is approved already, and a crew an agent forms,
get no proposed split; nothing says before the press that every session place
is taken.

## Tests where they count (#1499; 2027-01-02)

The five lines of the same plan's fourth step, for the crew that Start makes.

- **The builder runs only the tests of its own change.** Its task says so and
  leaves the full tests to Conductor; one it hands over all the same is answered
  with that (`internal/crew/tests.go`).
- **Work that does not even build goes back at once**, before the checker spends
  tokens on it. The plan has a box for it, Build, beside Setup and Tests: the quick
  commands, such as a compile or a type check.
- **While the checker tries the app, Conductor runs the full tests, and everything
  comes back in one list.** The checker's answer waits for them ("waits for the
  tests: unit"). A test that the change broke is in the list before what the checker
  found, its whole log beside the builder's next task, and all of it is fixed once.
  The run's page shows each test with the work it tested.
- **A test that fails runs once more by itself, and if it fails without the change
  too, it is not held against the crew.** Conductor knows no test tool by its name,
  so this is the same for every language: a test is a command of the project's own,
  which passes when it exits 0. What failed twice runs on the version without the
  change, and the change broke what passes there. A suite that failed there already
  may hide a new failure, and no rule can tell for every tool. So the checker reads
  both outputs before its answer counts, and says what the change broke. It is shown
  the lines that are new with the change, which is tried on what fifteen test tools of
  eleven languages print (`internal/crew/testdata/outputs`: C, C#, Elixir, Go, Java,
  JavaScript, Perl, PHP, Python, Ruby and Rust).
- **A version that has passed is not tested again.** Another try with the same files,
  the crew started again and another crew get the result that is there, unless the
  plan's setup or build is another.

Not here: a command that asks for the ticket's own goal, such as `test -f NEW.md`,
fails without the change too, so it holds nobody; the checker tries each done line.
In a saved crew, in a comparison and where another task needs the work too, all the
tests pass before the work is taken, as ever, and nothing runs twice.

## Any project, from the first press of Start (#1503; 2027-01-02)

The first two lines and the last of the same plan's fifth step: a folder with git
and nothing else, whatever its language.

- **Conductor finds the tests and shows them to the person once.** The plan that
  Start has written names the project's setup, its build and its tests, found in its
  files. The person sees them with the first ticket, can correct them there, and what
  they approve is offered as one line for the project's next tickets ("Setup, build,
  tests and files, as in SHOP-4.", with Change). A command is one a line, without a
  shell: a line that only a shell reads is refused in words before the press,
  `cd web && npm test` runs one in a folder, and what stands in quotes, or as
  `\;` after a `find`, is the command's own. No list of languages or tools stands
  behind it: the agent that writes the plan reads the project, and the person has the
  last word. After an update the boxes are shown once more. What turns out wrong in a
  crew's first run is corrected where Start stands, by "Change commands and files": the
  next press approves the plan with it and starts again.
- **A folder without a commit gets its first one by the approval**, of every file
  git does not ignore but those the person names below. The page says so before; a
  plan proposed by hand, which says nothing of it, makes none.
- **A file the project needs and git does not keep, such as `.env`, comes along once
  the person names it.** The box is empty until they fill it, and offers what git
  ignores in the folder and a `.env` it was not told of, never an `.env.example` or
  another sample, which belongs in git; no agent can fill it. Each folder of the crew
  gets a copy before anything runs there, and it goes with that folder. The crew's
  agents use it as any other file; no page of their sessions opens it. One that is
  missing, too large (4 MiB for all) or kept by git stops the start with words. The
  agents are told to use the files and commit none of them, and a result or a
  checkpoint whose commits hold one is refused (`internal/crew/files.go`). A run that
  goes on, one that had ended too, reads them anew, and where they changed it builds
  and tests the result again and has all of it checked again.
- **The full tests stay in the project's own CI if the person wants.** What they
  write in that box runs nowhere here, and the run, its results, the plan and the
  text of a pull request say "Left to the project's CI, not run here", never that it
  passed.

Not here: bringing the result into the person's branch and pushing it to any git
server, which are the same step's other half; these boxes for a saved crew.

## Start on a ticket (#1333; 2026-12-22)

- **Start is the ticket page's main action** (`DispatchStart.vue`). With an
  approved plan one press starts a builder and a checker of another vendor,
  with no saved crew; either is changed there before the press. With one
  vendor on the server the checker is a fresh session of the same agent, and
  the page says so. A plan that waits for approval is approved and started
  by the one press, as one act of the server's
  (`POST /api/dispatch/plans/{id}/start`, #1358), and the press opens the
  run's page, which says what is happening ("Starting the builder",
  "Checker waits for the builder"); the ticket beside its status, and its
  row in the list, say a crew is at work. The plan's own Approve, Approve
  again and Launch show only for a plan of another shape (a trial keeps its
  confirmation): after an edit of the ticket the one press approves the
  plan again and starts it, and another plan of a builder and a checker,
  under Other revisions, is chosen for Start there ("Choose for Start"),
  which names it with the way back. The Yolo warning is above the button.
  A run that ended is said there, with the way to its
  result. The press is for the ticket as the page showed it: one changed
  since stops the start. A press while the ticket's crew is starting or at
  work, from any tab, opens that crew; the plan's own Launch may still put
  another run on the ticket.
- **With no plan, Start has one drafted** from the project's code, read-only,
  by Brakeman or, where it is off, the builder's agent, and where that one
  cannot write a plan (signed out, no read-only mode, or not Conductor's tools) the
  checker's or another that can: the done lines, what is left out, the
  approach, the setup, the build, the tests, those left to the project's CI and
  the open questions. Each can be changed. Approve and start saves the done lines to the ticket
  and starts; nothing is built or run before it.
- **A project with no `AGENTS.md` or `CLAUDE.md`** is offered a ticket that
  writes them at its first such Start, and never again once answered.
- **A crew an agent forms** is such a ticket too: a person approves and
  starts its plan, and the session is told by one line once the run has
  really started and by one when it ends, neither naming a file to read
  (#1358); while it cannot take the line (a Codex chat), its activity shows
  the end.
- **Needs you lists a plan of a builder and a checker until its run
  starts** (#1358): proposed, its one button is Approve and start; approved
  with no run of that approval (the start failed, or it was approved
  elsewhere; a run of an approval before an edit of the ticket does not
  count), the card says why the run could not start and its button is
  Start. While the run is being started the card stays, saying "Starting
  its run", with nothing to press; a server that cannot launch now, or a
  ticket done or cancelled, approves nothing and the card says why. The
  card is a
  link to the ticket, what counts as done, who builds and who checks, the
  Yolo warning when Yolo is on, and the button, with Brakeman's brief about
  it between them when there is one; who answers, each action's fine
  print, the receipts and the evidence are under Details.
- **One press opens the pull request** (`DispatchPullRequest.vue`) once the
  crew finished with a change approved, or taken as it is: the title and
  text, made of the done lines and the checks, are shown and changed there,
  with how many commits from before the crew it publishes too. The text of a ticket imported from a
  GitHub issue begins with `Fixes #12`, so the merge closes the issue. The press pushes the
  change to a branch of its own with the person's own git and `gh`, links the
  ticket to the pull request and moves it to In review. With no `gh` signed
  in it opens GitHub's form, filled in. Pressed again, it finds the one that
  is there.

## The checker answers for each done line (#1333; 2026-12-22)

- A ticket's acceptance criteria are read as lines (`internal/crew/donelines.go`):
  its lists' items and its paragraphs, in their order. A review's task file lists them by
  number, and its result answers each, met or not and how it was tried
  (`doneLines`, `conductor task result --line`).
- `needs_changes` names what blocks: a line not met, a break a person would
  hit or a security hole (a finding's `blocks`). A line that holds in ordinary
  use is met: a case that needs several rare things at once is a remark, and
  any remark goes with an `approved` (#1342). A line not met is the repair's
  first finding.
- The ticket's Runs and the run page's task list each line with its answer
  (`DoneLines.vue`).
- A run with no ticket, or whose ticket has no criteria, reviews as before.

## A crew's members begin by themselves, and take what they are told (#1302; 2026-12-22)

- **Claude Code, Codex and Antigravity are given a crew's prompt at their
  launch**, as one line that names a file in the member's folder; nothing is
  typed, so no Enter of Conductor's can go missing, and a long brief stays
  out of the session's recorded command. A task's attempt gets its task line
  so. How an agent takes it is its catalog entry's `prompt` recipe
  (docs/protocol.md, Crew runs); an agent without one, and a member that runs
  as a chat, has it as before.
- **A handoff or a message is typed to them as one short line** that says who
  wrote and where to read it. Enter goes in under one rule: the agent's own
  prompt shows that line and nothing else. A question's row cannot hold it,
  and a person's typing makes the row differ; the line then waits, and nobody
  has to press anything for it. A member whose turn is over takes it, Codex
  too, whose screen names no key while its box holds a line.
- Left as it was: what a person sends (a reply, a broadcast, a chat's line)
  and a decision's answer, typed and entered by the rules they had.
  Antigravity asks to trust every folder by its exact path, a member's
  worktree too, and waits there for a person; with yolo on, the folder a
  launch starts in is trusted for that launch alone.

## Settings is reached in a browser too (#1277; 2026-12-09)

- **The Settings entry is offered in a browser as in the desktop app**:
  last under the sidebar's More and on its rail, last under the phone's
  More, a Go to row of the palette, and `G S` (`Alt+,`). The page shows a
  browser the sections that are its own (the accounts, the GitHub token,
  Brakeman, The app), so Chat width is chosen there too.

## The bar says when an update is ready (#1414; 2026-12-29)

- **In the desktop app, an update that was downloaded stands in the bar at
  the foot**: "Version 1.5 is ready", with **Update**, which opens the restart
  dialog, the one the button in the header opens. It is calm, not amber, and
  stays until the update installs. A lost connection stands before it. The
  header's button, the message said once and the row in Settings are as they
  were.

## The bar says when the connection is lost (#1413; 2026-12-29)

- **A lost connection is said in the bar at the foot, on every page**: "No
  connection", as of when, "it tries again by itself", and **Try now**, which
  tries at once and shows that it does. It comes five seconds after the drop
  is noticed, so a short one (a laptop waking) says nothing, and it goes when
  the server answers. On a phone's line it stands before a message.
- **Nothing else on the page moves for it**: the alert over the Yard, the
  Roundhouse, the home and Sessions, the notice at the top of the sidebar and
  the "polling" badge are gone for a lost connection, and the numbers stay as
  last read; Hosts, a person's page, Dispatch and a decision's page, which read
  again by themselves, say no failed read over what they show either. They still say a first read that failed, and the sidebar a read
  that fails while the connection is up; and what the server itself says
  to a read is said as before. The terminal's own card with
  Reconnect is as it was.
- The live stream has one owner (`utils/eventsLink.ts`): while it waits for
  its next try, a read of the sessions that answers opens it at once.

## The line at the foot of the page, in place of toasts (#1270; 2026-12-08)

- **What happened is said on one line at the foot of the page** (#1270,
  docs/design/system.md, Saying what happened). Nothing floats over a page:
  the app draws no toast. The line is a row of its own under the page being
  worked on, to the right of the sidebar; on a phone right above the bottom
  bar. It is the bar at the foot (#1385), but on a touch screen below the
  wide layout: **Earlier** at its left, always there, what was just said beside it, and at its right end
  **Commands** (the command palette) and **Shortcuts** (the list of keys),
  each with its key; on a touch screen Commands alone, without a key. In a
  row under 1300 px Earlier is its mark and the two others their key. Its
  height is kept all day (40 px with a mouse, 29 px in a dialog, 44 px on a touch screen), so that nothing on a page moves when something is said, and it
  covers nothing: a session's terminal or chat stands on it, and the
  terminal gives up one row or two to it, by the window's height. A failure (a reply not sent,
  a copy refused, a stop refused) holds the line in amber until Dismiss; a
  message with a button (an agent's link with Open, Asked as br-n with
  Open, an update ready) stands until the next thing is said; a plain word
  (Copied) shows for five seconds, time that does not run
  while the window is hidden or the pointer rests on it. **Earlier** (in a
  dialog and on a phone at the line's end, once something was said) lists what was said in this window
  (the last 50, a failure not yet dismissed never leaving), each with its
  time, its words whole and its buttons. What it holds is bounded: a
  message's words are kept to 2,000 characters (its title to 200), and a
  far backstop (a thousand failures waiting at once) bounds memory alone.
  **\\** opens it (**Alt+\\** from a
  terminal or a field), a sheet on a phone. While a dialog, a slideover or
  a sheet is open, what is said is drawn at its own foot as its last row.
  The line and Earlier are emptied when the window's credentials change
  (the first token a window ever holds aside: nobody held it before) or
  the window enters, leaves or changes a share link's page (the link, or
  the server it is joined on), and a reload empties them. What a part of the page made before such a change
  says after it (an answer that came late) is shown and never kept behind
  Earlier. With dialogs stacked, each open one has the row, so the one
  under a closing dialog shows what still stands. A screen reader hears a
  failure as an alert and anything else as a status; a message never
  moves the focus.
- **What a screen already shows is not said again.** Launch, Clone, Stop,
  Resume, Save, Delete and the other actions whose result is in view say
  nothing (30 kinds of message gone). An action taken away from its result
  still says it: the command palette's ticket and crew rows (a field set,
  a ticket assigned, a crew copied, the examples loaded); the palette's
  Stop, Start now and marks while the list of sessions is not in view (a
  phone away from its Sessions page, the sidebar folded to its rail);
  Brakeman's proposal card; and what a resume's route noted of how it
  resumed. What only the removed messages said is said where it belongs:
  the question Stop asks says the worktrees and their branches stay, and
  the two Stops that do not ask carry it as their tooltip. A batch's "2
  sessions resumed", an approval's "launching is a separate step", a crew
  saved whose launch sheet was not opened and "Nothing to restore" stay on
  the line.

## A shell of your own beside every agent, and the Shell agent's own shell (#1188; 2026-11-28)

- **A shell of the operator's own beside every agent** (the server's
  half; the editor's Shell tab is the app's). One per agent's server
  session, asked for by the page (`POST /api/sessions/{id}/shell`, start
  it or get the one that runs) and attached to as a terminal
  (`GET /ws/sessions/{id}/shell`), both addressed by the agent's session
  id (docs/protocol.md, An agent's side shell). Who: the operator alone,
  the authority that may launch a session; a share link of any role, a
  run's link, a host, the agent's own token and no token are answered
  exactly as for a session that does not exist, and no listing, count or
  event says one runs. It is in no registry: what lists, records, shares,
  captures, messages, schedules or watches sessions is never handed it.
  Where: the agent's folder (a crew member's or a trial's agent's own
  worktree): on Linux the folder the agent's session holds open;
  elsewhere by that folder's path, checked as it starts to still name the
  folder. What: the shell the Shell agent would start, with the environment
  the server gives a terminal (the allowlist and what the server's
  `envPassthrough` names; nothing an agent's entry adds) and no Conductor
  variable or token. When it
  ends: with the agent's session, at the server's stop, and at `exit`
  (the page is told, and may start it again), as a closed terminal ends:
  the shell is hung up and passes the hang-up to its jobs; a job that
  ignores it (`nohup`, `disown`), one that left the terminal's session,
  and the jobs of a shell that passes no hang-up on, go on as they would
  from any terminal. A restarted server has none. Never recorded: nothing
  typed or printed in it reaches History, an activity entry, an event, a
  notification, Brakeman or a capture; it goes to its own viewers alone.
  The shell keeps its own history file as any terminal of the person's
  does. Not offered beside an ended
  session or a hosted one (`shell_not_here`), nor beside a session on
  another Runtime.
- **The Shell agent starts the account's shell** (Launch agent, then
  Shell). It is chosen as each session starts, never once for the
  server's life (`internal/loginshell`, `Argv`): the server environment's
  `SHELL` when it is an absolute path to a file that can be run; else the
  shell the system's record of the account names (`getent passwd <uid>` on
  Linux, which reads every source the name service has, and `/etc/passwd`
  where getent is missing; `dscl . -read /Users/<name> UserShell` on
  macOS), held to the same rule and asked for at most 2 s; else
  `/bin/bash` when it is there; else `/bin/sh`. It starts as a login
  shell: `-l` for bash, zsh, fish, ksh, mksh, dash, sh, ash, tcsh and csh,
  and no flag for a shell not named there. There is no setting.
- **A Shell agent's session ends as a closed terminal ends** (#1189),
  however it is stopped (Stop, the server's stop, its run's stop): the
  shell is hung up first and passes the hang-up to its jobs, so its
  background jobs end with it; then, after at most 2 s, it is stopped as
  every session is. A job that ignores the hang-up (`nohup`, `disown`),
  one that left the terminal's session, and the jobs of a shell that
  passes no hang-up on, go on as they would from any terminal. It is the
  Shell agent's catalog entry that decides, whatever shell it starts (a
  person's own entry too), never the program's name; every other agent's
  session is stopped as before (SIGTERM, SIGKILL after the grace). A
  hosted session is stopped by its host as before, whatever it runs, and
  so is a session on a Runtime whose terminal cannot be hung up.
- **A Shell agent of a person's own is theirs.** The built-in entry is
  the one chosen at the start (`catalog.AtLaunch`): an entry with the id
  `shell` in the config file, or one saved from the Agents page over the
  built-in, starts exactly the command it holds. The catalog lists the
  built-in with the shell chosen as it was read, so the Agents page and
  the installed check name the shell that runs.
- **The desktop app.** The app starts the server with the environment it
  was given (`serverEnv` in `desktop/src/env.ts` keeps all of it but
  `CONDUCTOR_*`), `SHELL` with it where the system set one; inside WSL
  the server sees the distribution's own environment. Where no `SHELL`
  reaches the server, the account's record answers, so no change in the
  app was needed.

### On the screen

- **Where it is.** On an agent's page (a server session that runs, a
  crew member's inside its run), the editor beside the agent has a first
  tab, **Shell**: the operator's own shell, in the agent's folder. Files
  open as tabs after it. It has no close button and is not among what a
  tab's menu, Ctrl+W or the palette closes; "N files open" does not count
  it and it is never unsaved. Its header shows the folder alone. The
  strip's × (Close all) takes the editor away whole, the shell going on.
  The last file closed leaves the editor on the Shell once it has been
  shown, and takes it away with it when it never was.
- **The two ways in.** The **Shell** button beside Files in the page's head
  (on a phone it is More's item beside Files, where the head's buttons fold
  first so that the name keeps its room), and **Ctrl+`** anywhere on
  the page, the agent's terminal and the editor included, except while a
  dialog, a menu or a list of choices is open (its keys are its own, as
  for every key of the page). Either opens the editor on the Shell tab
  and moves the cursor out of the agent at once: the Shell's pane holds
  it, taking no text, while the shell starts and connects (keys typed
  meanwhile go nowhere), and hands it to the shell once the shell takes
  keys, unless the person moved it elsewhere meanwhile. Pressing the
  Shell tab, or Shell in the folded bar, does the same. The Shell button
  (and More's item) is a toggle (#1285): pressed while the Shell is the
  tab showing (More's item says "Hide shell" then), it hides it and puts
  back what it covered. A file, link or diff that was in front is in front
  again, the editor open and the Shell's tab behind it (another tab, when
  that one was closed meanwhile); an editor that was folded, or that holds
  the Shell alone, folds. It never folds an editor with another tab open
  otherwise, since a fold loses a link's capture notes not saved yet. The
  button's hide leaves the cursor in the agent, so that what is typed next
  is the agent's (where the agent does not show, the terminal collapsed,
  it stays on the button); More's leaves it on More, as its other items
  do. A plan's preview it covered, read only after the hide, does not take
  the cursor from there. The key of a press that shows or hides it types
  nothing where the cursor goes, however long it is held (`heldPress`).
  The shell runs on.
  Tabs of before that come back once the terminal has connected leave what
  was done meanwhile: a Shell hidden stays hidden, a terminal collapsed or
  brought back stays so. Ctrl+` from the shell puts the cursor back in the
  agent (its terminal, or its chat's box, also while the chat starts),
  bringing the agent back first when it is folded away under the editor (a
  phone's bar: the editor folds to its strip; the terminal collapsed: the
  collapse ends). xterm.js sends nothing for Ctrl+`, so the key takes
  nothing from the agent's terminal. The key is in the shortcuts modal
  (`SHELL_SHORTCUT`). The editor never opens by itself:
  a page with nothing asked looks as before, and no shell is started
  until the Shell tab is first shown. A file's save dialog saves the file
  it asked about, never the tab in front.
- **What keeps it and what ends it.** Behind a file's tab the shell stays
  attached; folded ("Terminal only"), with the editor closed or on
  another page it runs on the server, and the tab attaches again with the
  shell's replay. The folded bar names Shell first, then the files. It
  ends with the session (the tab goes) or at `exit`: the tab stays and
  says "Shell ended." with **Start again**, which starts a new one in the
  same folder. Both layouts (above, beside) and the phone's (the editor
  above the agent's bar) hold it as they hold a file.
- **Where there is none.** A page through a share link of any grant, an
  ended session, a session hosted from another machine: no tab, no
  button, the key does nothing, and nothing says why.
- `editorTabs.ts` (`openShell`, `withShell`), `ShellPane.vue`,
  `EditorArea.vue`, `SessionBoard.vue`, `SessionView.vue` (the key);
  `editorTabs.test.ts`, `useShortcuts.test.ts`; `web/e2e/shell-tab.spec.ts`.

## The six screens made simpler (UX3, #1174; 2026-11-27)

The screens a person uses all day, redesigned on the owner's plan: less to
watch and hold in the head, never more presses for daily work. What is used
all the time (Yolo, the folder, the task) stays in view; what is changed
rarely folds under **More options** (`MoreOptions.vue`, one fold for the
forms that have one, its closed line naming only what was changed in it).
The design system's rules (`docs/design/system.md`) say what holds, and
`designRules.test.ts` checks what a machine can see of them.

### The words

- **No screen says browser for where Conductor is used** (UX3 R86, #1163).
  Conductor is used in its apps: the words say this device, on every device
  or from anywhere. The alert switch reads "Notification on this device",
  the routing's destination "This device"; Alerts says where each kind of
  event goes on this device; the Share panel with no link says a link lets
  someone watch the session from anywhere; Brakeman's Since is in this
  device's time; Recent decisions reads "From this device"; a saved view
  deleted is gone on every device; a review's draft is kept on this device
  until it is sent; the workbench token is kept on this device only. A real
  browser keeps its name (an agent's browser profile, Open in browser, which
  the desktop app opens). `deviceWords.test.ts`, `designRules.test.ts`;
  `device-words.spec.ts`, `alerts.spec.ts`.

### A session

- **The yolo badge is neutral** (UX3 R2, #1169). Yolo on is a setting, a
  standing fact, so its badge (the session's header, its sidebar row, a
  run's tile, a crew's run card, the runs panel) is drawn neutral, never
  amber; its tooltip says "The agent skips its permission prompts". Amber
  stays for what waits on a person (`yolo-badge.spec.ts`).
- **An agent's question is one amber card** (UX3 R3, #1169). The reply bar is a
  card now: amber border and tint, the amber dot, and one line that reads
  "<agent> asks:" and the question whole, wrapped, never cut. The choices sit
  beside the question when they fit on its row and under it when they do not,
  each a 44 px target under a finger. In the Terminal the card sits under the
  terminal; in Chat just above the chat's box, inside the conversation's
  column (under the pane's bar while the editor folds it away). A share link's
  page and the Yard draw the same card under their pane. A chat's permission
  request is still the last thing in the conversation, answered with its own
  buttons. Every other form keeps its words: Open plan, Preview plan, Answer
  dr-N, Answer it in the terminal with Paste into the terminal.
- **The chat's box is one framed box, and keeps its line for each agent** (UX3 R4,
  #1169, #1251). In Chat the box is one frame holding the field (one row
  until the text needs a second, six at most), then `Stop turn` (with its
  word, while a turn runs and you may stop it), then Send at its right foot;
  on a phone Send sits beside the field, and the buttons go to a line under
  it only while `Stop turn` shows. Under it one line of keys,
  each a chip: `@` a file and `/` a command where the box offers them, and
  `Enter` sends · `Shift Enter` new line except on a phone; the standing help
  lines under the box are gone. Only while the line begins with / does one line say what happens to
  it: "Sent as plain text. To run a command, switch to Terminal." The
  placeholder reads "Message <agent>". The box takes the cursor as the chat
  opens and after a send, when nothing else has it and no question waits for
  its number keys; Escape leaves it. A line you typed for one agent is there
  again when you come back to it after answering another; it goes when sent,
  emptied, when the session leaves the list, or at a reload.
- **In Chat the box answers the agent's question** (UX3 R5, #1169). While the
  agent's question takes a typed reply, the box says "Answer <agent>…", or
  "Pick an answer above, or type your own" when it has choices, and Send reads
  Answer once you type. A line you began before the question came stays a
  message. The answer goes once, names the question you saw, and comes back
  into the box if it is refused (someone answered first). The card above the
  box has no field of its own in Chat; its choices and the number keys still
  answer. Under a folded pane, a share link's page and the Yard, the card keeps
  its own field. A line typed as an answer is never sent as something else: a
  line you begin after your answer has gone is a message; an answer refused
  because the question was already answered stays in the box, which says
  "That question is already answered. Send now sends this line as a
  message."
- **A permission request out of view leaves one line above the box** (UX3 R71,
  #1169). When the chat's open permission request is scrolled out of view, one
  amber line above the box says "<agent> asks: Run a command?" with "Show it",
  which brings the request back with the focus on its first button. It goes
  once the request is in view or answered.
- **A chat's tile shows the end of its conversation** (UX3 R8a, #1169). On the
  Yard and on a run's page, a session that runs as a chat shows the last of its
  conversation in its tile, read-only: no box and no Stop, each turn's steps one
  line ("Working." while the turn runs), always at the end. Its question is
  answered on the tile, as on any tile.
- **A chat's file line has its counts and opens the editor in one press**
  (UX3 R9, #1169). A file a tool changed reads "split_test.go changed · +38
  −2", with "Open in the editor" beside it on the session page; opened, the
  line shows its small diff, as before.
- **The Chat box finds a file on @** (UX3 R6, #1169). An `@` at a word's start
  in the agent's box opens a list above it: the files the agent touched, or,
  as you type, the folder's files whose name holds what you typed. The arrows
  move, Enter or Tab picks, Escape closes it and keeps your text; while it is
  open Enter never sends. A pick writes `@<path> ` into the line. A path with
  a space, a quote or a hidden character in its name is listed and says to
  type it yourself. No list where the connection may not read files. A
  chat's permission request: its reason field reads "Why you deny, for the
  agent (optional)": it goes with a deny alone.
- **Your own lines in the Chat box go for the agent to expand** (UX3 R10,
  #1169). Where the server says your connection may (your own chat, an agent
  that marks what it is sent), a line you typed, pasted or picked from the
  box's list yourself goes for the agent to expand: it runs its `/command`
  and attaches the files you name with `@`. The line of keys under the box
  then says `@` a file and `/` a command, and the placeholder reads "Message
  <agent>" (where that line is not drawn, "Message <agent> · @ for a file, /
  for a command"). A file you name outside
  the folder is said under the box. A line the page put in the box, and every
  line from a shared link's page, goes as plain text; a `/` line that is not
  your own says "Sent as plain text. Type it yourself to run it as a
  command." In the conversation such a message draws its command and its
  files as chips. A message of which nothing reached the agent (refused, or
  entered while the connection is down) comes back into the box: at once
  where it is empty, else once you send or clear the one there ("A message
  was not sent: it comes back here once you send or clear this one.").
- **/ in the Chat box offers the agent's own commands** (UX3 R11, #1169).
  Where your box may expand a line, a `/` at the start of your own line lists
  the agent's own commands as it reported them, narrowed as you type; Tab or
  Enter completes the highlighted one, and the next Enter sends the line. No
  list while the box answers a question, and none on a shared link's page.
  When a command makes the agent forget the conversation (Claude Code's
  `/clear`), the chat says so where it happened: "Cleared. The agent no longer
  remembers what is above."
- **Before the agent's first reply Chat can be pressed** (#1252). Where the
  terminal shows the agent's own prompt and nothing was typed into it, the
  session moves at once to a fresh chat; at a startup question the press is
  refused, "Its terminal does not show the agent's prompt."; otherwise the
  move is noted, "Moves to Chat after the agent's first reply.", and made
  after it. No line stands above the terminal before a press. While the
  session can still take a fresh move to Chat, a pointer's move with no
  button held is not reported to the program (#1282): Claude Code asks for
  every move at its prompt, and the server takes any mouse report for
  something written. The server says when, to every window and link: in
  its terminal, nothing typed, clicked, pasted or sent into it yet, and no
  turn begun. A press, a release, the wheel, a drag, keys and pastes are
  the program's as ever, and so is every move after the first of them or
  once a turn has begun. A Shell, an agent with no chat, a crew's member
  and a resumed conversation hear every move from the start.
- **The session page's More** (UX3 R14). Stop session… asks first, with the
  same question as the sidebar's row, the palette and X ("Stop <name>?",
  Cancel or Stop). Mark as holds the three marks: Needs you, Working, Clear
  the mark (on a phone, a labelled group of three). Fit to my window is in
  More while the terminal shows and another window sets its size.
- **An ended session says so at its foot** (UX3 R16). When a session has
  ended its foot reads "This session ended." with Resume (or Relaunch when
  there is nothing to resume); the terminal keeps its last screen.

### A crew's member

- **A crew member's page carries its crew** (UX3 R12). A strip above its
  header: Back to the crew (its tooltip names the crew; Alt+Q does the same
  from anywhere on the page, the terminal included), the crew's name, and a
  tab for each member with its state's mark. A tab opens that member in the
  page's place, so one Back leaves the crew. On a phone the strip is the
  member's way back, in place of Back to the list. On a very wide window the
  strip shares the session's header row (UX3 R12b).
- **A member's Terminal | Chat** (UX3 R13). A crew's member shows the same
  Terminal | Chat switch as any agent; the side it cannot take is dimmed and
  says why on hover, on focus and when pressed: "This crew's members run in
  their terminals.", "This crew's members run as Chat." (a Chat crew's
  member in its chat) or "This member runs in its terminal." (a Chat crew's
  member in its terminal), told by the run's way its session carries.
  Nothing is sent.
- **A run link's member says Back to the crew in words** (UX3 R17): on a
  crew's run link (a guest's page) the member's way back reads "Back to the
  crew" beside its arrow, at every width.
- **A crew's member opens inside its crew** (UX3 R72, #1168). Its place is
  the run's page with the member's whole view (terminal or chat, files,
  People) and the crew's strip above it, at `/runs/<run>?session=<id>`.
  Every way to a member leads there: a tile, the graph, a task's attempt, the
  palette, the sidebar, History and Needs you, and its old address
  `/sessions/<id>`, which lands there. Back to the crew shows the run's page
  again; the editor's open tabs come back with their unsaved marks. A session
  of its own and a Brakeman turn keep their own page.

### A crew's Setup

- **A crew's Yolo is in view under its name** (UX3 R87, #1164). The crew's
  Setup no longer folds it inside More options: the select sits after How
  members start, labelled Yolo, with The server's default (now on or off),
  Off: members ask before acting, and On: members act without asking. The
  line beside More options names only what is still folded there, and an
  edit of it is said as "Yolo edited." The launch sheet reads "Yolo is on:
  the members act without asking" or "Yolo is off: the members ask before
  they act", with the crew's setting or the server's default now
  (`crews.test.ts`, `CrewLaunchSheet.test.ts`, `designRules.test.ts`;
  `crew-yolo.spec.ts`, `crew-make.spec.ts`).

### A running crew

- **A run's Members view is its tiles, with Activity a column you turn on**
  (UX3 R18b, #1168). The run page's first view reads "Members" (it was
  "Grid"; links with `?view=grid` still open it, and the palette's row reads
  "View the members"). The members' tiles fill the view by themselves, the
  last one taking the cells its row leaves. "Activity", a button at the right
  of the view row, shows the run's activity as a column 320 px wide beside
  the tiles (under them on a narrow window), headed "Activity", with "This run
  in History", which opens History filtered to the run. It is off at first;
  the choice is kept for each crew on this device, and a crew opened for the
  first time takes the last choice made. The palette has "Show activity" and
  "Hide activity". A tile's open button says "Full size".
- **A run's tiles lay out four ways, kept for the crew** (UX3 R19a, R19b,
  #1168). Right of the views on the Members view, a switch of four icon
  buttons: "Grid", "Columns", "Rows" and "One large" (not drawn where the
  tiles stack, below 640 px). Grid fits the tiles to the view; Columns puts
  them in one row, each at least 260 px wide, scrolling sideways past that;
  Rows in one column, each at least 140 px tall, scrolling down; One large
  draws one member in two thirds of the width and the others in a column at
  the right, each with "Show <name> large". A change of layout moves each
  terminal and never reconnects it. The palette has "Lay the members out:
  Grid", "…Columns", "…Rows" and "…One large".
- **Drag the gap between a run's tiles to resize them** (UX3 R21, #1168). Each
  gap between two columns or rows of a run's tiles, and the one between the
  large tile and the column in One large, can be dragged: a line follows the
  pointer and the tiles change when it is let go. With the gap focused, the
  arrow keys move it by 5 % and Home (or a double-click) makes the two even.
  No tile goes below 260 px wide or 140 px tall.
- **Each crew's tiles come back as you left them** (UX3 R18b, R19a, R21, R73,
  R88, #1168). The layout, Activity, the member One large draws large and the
  sizes the gaps were dragged to are kept for each crew, and a crew opened for
  the first time takes the last choice made. The server keeps them too, in
  the layout document (`runTiles`, at most 30 crews, the latest first), so a
  crew opens as you left it after the server restarts and on your other
  machines; only a wide window writes them, so a phone's choice stays on the
  phone. The sizes of a crew's other layouts stay on the machine where they
  were made. A second window of the app keeps the choices another window
  just made.
- **A run's tile that asks shows its question whole** (UX3 R20a, R20b, #1168).
  Under its terminal a tile whose member asks shows "<member> asks:" and the
  question whole, wrapping, never cut, then what answers it: its choices,
  answered with a press; or, where the tile cannot answer it, "Answer it in
  its terminal", a button "Answer dr-7" that opens the decision's card, or a
  button "Open it to answer" that opens the member. The bar takes at most half
  of the tile and scrolls inside past that. A member that ended keeps its
  tile, and its header says "Resume" or "Relaunch" in words where the run takes
  it back. A tile's foot says the branch when there is one.
- **Number keys answer a run's tile** (UX3 R22, #1168). While the frame of a
  run's tile that asks has the focus (not its terminal), 1 to 9 pick the
  choice of that number, as on the sidebar's focused row; a choice that
  changes the permission mode has no number. Enter and Space still open the
  member. The shortcuts list has a group for the run page.
- **The run's message bar says who gets the line** (UX3 R23a, #1168). The
  checkboxes on the run page's tiles are gone: the bar under the tiles reads
  "Message to", then a chip "All" and one chip for each member, in the run's
  order. A member that can get a line now is a chip you press to tick or leave
  out. A member that cannot says why on its chip and cannot be ticked:
  "review · answer it first" (amber: it waits on a question, and a line is
  never typed into a question), "web · ended", "docs · starting",
  "tests · not started". While nobody who can get a line is left out, "All" is
  on and a member that starts or is answered joins by itself; once you leave
  anyone out the set is yours, a member that becomes able later comes in not
  ticked, and "All" puts everyone back. The field names who gets the line
  ("Write a line for lead and core", past four names "Write a line for 5
  members"; "Pick who gets it" when you left everyone out; "Nobody can get a
  line yet: the members are starting" when none can), the button counts them
  ("Send to 2"), and Enter sends. The page names only the members that will
  get the line, so a member waiting on a question no longer turns every send
  into a warning. A send that reached nobody, or failed, says "Not sent" with
  the server's words, and the line stays in the field. On a stopped run the
  bar reads "This run has ended." The palette's row reads "Message the crew…".
  Below 640 px the chips wrap and are 44 px tall.
- **A line sent from the run's bar is confirmed in the bar** (UX3 R24, #1168).
  After a line that every member it named got, nothing else is said: the field
  empties and reads "Sent to lead and core." for four seconds, then names who
  gets the next line again, and a screen reader hears it once. A line only
  some got is said on the line at the foot of the page, naming who was skipped and why ("Sent to 1 of
  2", "Skipped core (waiting on a prompt)."; a member whose turn the line
  waited for past the send's bound, "busy, try again", #1208). A line
  still on its way to a
  member that runs as a chat, its agent not having taken it within the
  send's 15 s, is said "Sent, not yet confirmed." for that member, never
  sent; it was handed over, so it leaves the field as a line some got does.
  A member whose terminal holds a line typed and not entered is skipped at
  once, as one waiting on a prompt is, and one whose terminal was still taking
  another line when the send's 15 s ran out is skipped as busy, never as not
  running (#1208). One handed to nobody, or failed, says "Not sent" and the line stays in the
  field. From 3,072 bytes
  the field counts them at its right end ("3,100 / 4,096"); past 4,096 the
  count is red and Send is off.
- **The message bar's rest** (UX3 R23b, #1168). A double-click on a member's
  chip gives the line to that member alone; "All" puts everyone back. The chip
  of a member that waits on a question ("review · answer it first") is a
  button: a press shows its tile, on the Members view, scrolled into view and
  focused. While the bar holds the focus, each tile that will get the line
  carries a ring. Who gets the line and the line you began are kept for each
  run while the app is open, so a trip to a member and back loses neither; a
  reload forgets them. The global palette's row for a live run reads Message
  the crew…, and its verb Message to <run>: "…".

### New work

- **New work opens one box, "What's next?"** (#1465): the words first, the
  cursor in them; a small Name, its placeholder the name the words give; Who,
  the agents as chips, opening on the one used last, never on the shell;
  Where; Yolo; Start; and
  **All choices**, which shows the Launch agent dialog over the same opening,
  everything as it stands and nothing read again. The button above the
  sessions' list, the rail's plus, `N`, Commands, the empty pages, Agents and
  the welcome's plain buttons open it. What brings an agent, a folder or
  arguments along (Launch <agent> here, Launch another like this, Clone with
  options…) opens the dialog, as before.
- **Enter starts** from the words and from Name, Ctrl or Cmd+Enter from any
  field; Shift+Enter is a new line. Without words Enter opens a shell when a
  shell is chosen, and else does nothing: Start opens the agent with nothing
  sent. An agent that takes no first words
  is opened by Start alone, and the words stay for the next start.
- **The line beside Enter** says what Enter will do now: "Enter starts Claude
  Code in shop-web, on main. It asks first.", with Yolo "it runs without
  asking", with arguments typed "with your arguments", and where the agent can
  run as a chat a word that is a button, "in Chat" or "in its terminal". Where
  Enter would start nothing it says why. The folder is the one a start would
  use, its branch the one the server read (`GET /api/roots/check`), read again
  as the box opens, as the folder or the agent changes and as the window gets
  the focus. A branch that changed since the line named it holds the start
  back once: the line shows the new one, and the next press starts. On a
  phone the line names no key.
- **Who** is the agents this server can start, as chips, then "A shell", a
  program of its own. The line under them says what this start will use ("Its
  own model, on Work, 5-hour 12%", "opus, high effort, on Work, 5-hour 12%,
  with your arguments"); a press opens Model, Effort, Account and More
  arguments under it, the dialog's own fields. **Effort** is Claude Code's and
  Codex's: their own levels, sent as their own argument, kept with the model
  for that agent's next start, and refused in words beside one typed in the
  arguments. The dialog has it beside Model.
- **Where** is the folders used last as chips, five of them, three on a phone,
  in the order of their names, the last one used lit (`GET
  /api/launch/folders`); one chosen that is not among them stands at the end.
  **Another folder** opens the field to type a path, with what the server read
  of it ("git, main", "not in git"). Seen from another machine the button
  reads "Another folder or machine" and holds On this computer, which shows
  the dialog on that choice.
- **The switch** at the top says what Enter does: **Start** or **Keep in
  Dispatch**, moved by a press, by Alt 1 and Alt 2 from anywhere in the box
  (each choice shows its key), or by the arrows while it holds the focus; never
  by what is written. The box opens on the one used last on this server, after
  a restart too. On Keep in Dispatch only Where stands under the words.
- **Keep in Dispatch** writes the words down as a ticket and starts nothing:
  the first line is its name, the rest its description (a first line longer
  than a name may be is cut at a word, and the description then holds all of
  it). The ticket goes to the project of the folder under Where, or the
  nearest above it in the same repository. A folder with no project gets one
  with its first ticket: the box shows the letters its tickets will carry,
  to be changed before that, and offers the projects that name no folder yet,
  one of which then takes the folder. The box closes, and the line at the foot
  says "Kept as SA-1" with Open; a refusal stays in the box with the words. A
  press sent twice makes one ticket (`POST /api/dispatch/keep`).
- **One agent, never two.** A start on its way holds every further one, also
  after the box was closed and opened again, and the key that started an agent
  (or opened the box) types nothing anywhere until it is let go: not in the
  new terminal, not in Chat, not on a button (`utils/heldPress.ts`). Both hold
  in the dialog too.
- The words live as long as the page: closed and opened again they stand, a
  reload or another sign-in empties them. A start or a keep that closes the
  box empties the Name and the typed arguments too. While the box is open a
  plain letter or digit pressed outside a field is not the page's.

### Launch agent

- **Launch agent** (UX3 R26, R26b, #1164). The dialog says what it is for
  under its title ("Start an agent in a folder.") and holds, in order: the
  agents as chips (one Tab stop, the arrows within the row, each chip's
  tooltip the agent's description; a chip pressed with the pointer hands the
  cursor back to the task), Name (used at most launches, so on the face for
  every launch, #1227: optional on this server, its placeholder "Made from
  the task", then the name the task gives; required for a clone and on this
  computer), Folder (its placeholder the folder a launch that
  names none runs in; a leading `~/` typed is the server's home), the Account
  with its usage in one line under it (Details shows the full panel in
  place), and What should it do?, which has the cursor as the dialog opens.
  Enter there launches, once (Shift+Enter is a new line); Ctrl or Cmd+Enter
  launches from any field. An agent that takes no task says it starts at its
  prompt and where to type its task, and the dialog opened on it has the
  focus on Launch. More options, folded, holds Where it runs (on a window
  opened from another computer), Model and Extra arguments; closed, its
  line names what is set there (the model, the arguments as typed); a fold
  that would hold nothing is not drawn. Run as sits at the right end of its row, outside the fold. Yolo is
  beside Launch, one press, "Yolo skips permission prompts" on and off, never
  in a warning colour, starting as Settings' default says; for an agent that
  cannot skip its prompts it is off and disabled and says so. A folder the
  server refuses is said under Folder in plain words ("Agents can't use this
  folder yet.", with a link to Settings' folders in the desktop app; "There
  is no folder at this path."; "This is a file, not a folder."), the cursor
  back in Folder, and Launch sends nothing until the folder changes; any
  other refusal is said on top as "Not started: <the server's words>." A
  clone keeps its Name on the face, required, with More options open
  (`launch.test.ts`, `yolo.test.ts`, `dirInput.test.ts`;
  `launch-dialog.spec.ts`, `capacity.spec.ts`, `launch-first-message.spec.ts`,
  `launch-plain.spec.ts`, `main-action.spec.ts`).
  More options holds, in order: Where it runs (when asked), Model in
  the first half of its row (its placeholder "The agent's choice"), then Extra
  arguments where the agent takes them, with what the launch runs under
  it (the command, the arguments and Yolo's own, and the model in words).
  Each agent keeps its own model and arguments while the dialog is open;
  arguments are never kept past a launch. Before the press the dialog
  says a model set in two places ("The model is set here and in Model.
  Keep one of them.") and Yolo's own arguments typed by hand ("Use the
  Yolo switch for this."); Launch stays enabled. Beside the Account, the
  usage in one line ("5-hour 33% · Weekly, all models 40%", a window
  near its limit in the warning colour); pressed, the full usage panel
  shows in place. One line under the Account says when the usage should
  slow a launch (near a limit, a limit reached, signed out); it never
  holds Launch. The dialog remembers the last launch: its agent, its
  folder, each agent's model and the names typed (offered under Model),
  and how More options was left; never the arguments, the task, the
  name, the account or Yolo. The server keeps the agent, the folder, the
  models and each agent's Run as in its data directory (`GET
  /api/launch/last`), so they come back after a restart, and in the desktop
  app after it is quit and started again, whose page then keeps nothing of
  its own (UX3 R27, R28, R29, R89; `capacity.test.ts`, `lastLaunch.test.ts`,
  `last_launch_test.go`; `launch-dialog.spec.ts`, `launch-kept.spec.ts`,
  `capacity.spec.ts`). The line under Extra arguments shows what runs, each
  argument quoted where it holds a space or a quote; an opening for another
  agent that names no arguments starts with none.
  Under Folder, one line says what the server's check (`GET
  /api/roots/check`) says of the folder named, checked as it is picked or
  typed and again before every launch; a folder agents cannot use is never
  sent. In the desktop app, for a folder under none agents may use, the line
  offers Let agents work in <its name>: one press asks the app (never the page) to allow
  exactly the folder the check named, the real one where a link leads
  elsewhere, and the launch goes on there with nothing else in the dialog lost
  ("Agents can use this folder now. Saved in Settings.", Settings a link). A home folder, one above it, or one
  that holds Conductor's data or an account's login asks first (Let agents work
  in all of <its name>), Cancel holding
  the focus. A folder never allowed from the app's screens (the whole disk,
  Conductor's data or an account's login, a name with a comma, a hidden
  character or a space at an end, another user's folder, a path too long)
  says why, with no button; a link says where it leads, with Use that folder.
  A plain tab, an older app and a server whose folders its configuration sets
  show no button and say where the folder can be allowed. A folder allowed by
  a server that does not keep it says it lasts until Conductor restarts (UX3
  R30, #1173; `folderAllow.test.ts`; `launch-folder.spec.ts`). The same line,
  and the same one press, are under the folder of a crew, an agent trial, a
  Dispatch project and Brakeman, each checking the folder as its form sends
  it; the crew's editor reads its folder again once it is allowed, and a
  Dispatch project left for Settings through the line keeps what was typed
  for its next opening (UX3 R76, #1164; `launch-folder.spec.ts`).
- **Extra arguments and Model offer the agent's own flags and names** (UX3
  R48, R49, R50, R53, #1172). Extra arguments offers the agent's own flags as
  you type `--` (Claude Code and Codex, and Copilot CLI, Antigravity and
  Goose), in the order its help lists them, each with the help's own
  sentence; after a flag whose help lists its values (Claude Code's
  `--effort` and `--permission-mode`, Codex's `--sandbox`), those values. Tab,
  Enter or a click takes a row; Escape closes the list and leaves the dialog
  open. What the dialog sets itself is not offered (the model, when the
  dialog has a Model field; the Yolo switch's flags and the values that turn
  asking off; the session's id; what a launch takes for itself; `--help`,
  `--version`). A flag that would keep a session out of Chat says `Terminal
  only`. Anything typed is sent as typed; a value that turns asking off,
  typed by hand, shows `Use the Yolo switch for this.` After a flag that
  takes a folder (`--add-dir`), the list offers folders as the Folder field
  does, under the folders agents may use: with nothing typed, the folders
  beside the session's folder; a pick goes on to that folder's folders. A
  path outside them is sent as typed. Model offers the model names the
  agent's help gives (today Claude Code's), and takes any other name as
  typed; Brakeman's Model in Settings does the same, and a crew member's
  Extra arguments and Model offer its agent's flags and model names too. A
  lone `--` ends the flags: nothing is offered after it, and for an agent that
  can run as a chat a session launched with it stays in its terminal, as a
  flag marked `Terminal only` keeps it.
- **Whether agents may use a folder, asked before the launch** (UX3 R63,
  #1173). `GET /api/roots/check?path=` says of one folder what a launch there
  would meet: `allowed`, `outside`, `missing`, `not_directory` or
  `unreadable`, by trying what the launch tries, its open of the folder
  included. For a folder outside every allowed one it says why it is never
  allowed from the app's screens (the whole disk, Conductor's own data, a name
  the saved list cannot hold) or how wide it is (the home folder, a folder
  holding it, one holding Conductor's data). Where the folder leads through a
  link is said where every folder may be listed (the app's server). The
  admin's alone; a switchyard has none of it. The folders agents may use are
  now read from one place on the server, set from the configuration when it
  starts; nothing else reads the configuration's list after that. A folder
  another user owns is not allowed from the app's screens (reason `owner`).
- **What the folders agents may use are** (UX3 R63, #1173). They are the
  folders in which Conductor starts agents, and the folders its own pages
  read: the Files tab, the folder list and picker, and a run's repository.
  They are not a sandbox. An agent is a program running as you, with your own
  reach on this machine; what it does there is governed by the agent's own
  permission prompts, and by your choice to skip them (Yolo).
- **The desktop app may allow one more folder, with no restart** (UX3 R64,
  R65, #1173). `GET /api/whoami` says `folders`: `app` when the server was
  started by the desktop app with its key, `config` when its folders are its
  configuration's alone (a server started by hand, or the app on Windows).
  `POST /api/roots {path, confirmed?}`: the desktop app allows one more folder
  for agents while the server runs. The folder is judged again as the check
  judges it: a link, a folder not there, a file, one that cannot be opened,
  the whole disk, Conductor's own data, a folder another user owns and a name
  the saved list cannot hold are refused; the home folder, a folder above it
  and one holding Conductor's data need `confirmed` naming that kind; at most
  64 folders. The app's bridge offers `allowFolder(path, confirmed?)` to the
  workbench's own main frame: the app asks the server it started to let
  agents use the folder, keeps it in the folders of its settings, and
  restarts nothing, so running agents go on. It refuses, before asking
  anything, a path the saved list cannot hold as one folder, the 65th folder
  and a list past 8,192 characters; a call while Settings are being saved or
  the server restarts is busy, and a Settings save waits for a call under
  way. After it every workbench window is told (`onSettings`). When
  Conductor restarted while a call was under way, the app waits for it to
  run and asks it again, and says so when it did not take the folder. A
  settings file that cannot be written keeps nothing: the call says the
  folder was not saved. The app makes a fresh token and key for every start
  of its server, and every window of the app follows the server the app
  trusts, showing nothing while none runs. On Windows the bridge does not
  offer it yet, and the app hands its server no key there.
- **An agent's own flags, read from its help** (UX3 R46, R47, R52, #1172). The
  server reads the flags of Claude Code, Codex, Copilot CLI, Antigravity and
  Goose from the help of the version installed, once for each version, and
  answers them to the app's arguments fields (`GET /api/catalog/{id}/flags`).
  Nothing is read for an agent whose program the identity check did not
  recognise, or that takes no arguments.

### The welcome

- **A welcome with one button** (UX3 R31 to R35, #1162). See the welcome's
  entry under the UX review (#945): the mark, one sentence, Launch <agent>
  with the other agents on one line under it, Other ways to start folded, the
  card saying what it found, Pick up where you left off, and, for someone who
  launched before, "Nothing is running" with the last agent launched.

### Settings

- **Settings opens on where and how agents work** (UX3 R54, #1167). The
  sections now read Where agents work, How agents run, Agents on this
  machine, Accounts, Switchyard, GitHub, Brakeman, The app, so the folders
  agents may use and the Yolo switch are in view as the page opens, at
  2000 x 810 and at 1440. Every setting of rc.24 is still on the page and
  nothing folds. WebRTC from WSL is no section of its own any more: it is the
  Windows firewall row of Switchyard (`rule missing` in amber with Allow,
  `rule present` neutral), and `?section=webrtc` still lands on that row.
  Reach moved from How agents run into Switchyard, as "Reach from outside
  your network", with the line it lacked. On Windows "Also allow your Windows
  folders" sits with the folders it adds to. The switchyard's long paragraph
  became the line of its switch, "Share links work from anywhere", keeping
  every fact it stated. Agents on this machine draws its badges as the Agents
  page does, from one table (`web/app/utils/agentBadges.ts`): not installed
  and an identified agent's version are neutral.
- **The folders agents can use are a list** (UX3 R55, #1167). In Settings →
  Where agents work the Allowed roots box became "Folders agents can use":
  one chip a folder, its path in the code font and wrapping, a Remove for
  each, and Add folder, which opens the folder picker. The last folder cannot
  be taken away. "Default folder" and "Where Conductor keeps its data" (the
  old Default working directory and Data directory) are checked as they are
  picked: a default folder outside every folder agents can use says "Pick a
  folder inside one that agents can use." under the field and holds Save; a
  data folder inside one says "Keep this outside the folders agents can
  use." and does not hold Save. The checks are what the desktop app's own
  validate refuses (`folderProblems` in `web/app/utils/desktop.ts`).
- **Settings' save bar names what changed** (UX3 R56, #1167). Left to right:
  the bar's words, Discard, Save. After a change it says where: "Changed: How
  agents run, Brakeman.", with "Saving restarts the server." and a button
  "Save and restart" when the save restarts it, or "Fix the marked field to
  save." in the error tone when a field holds what cannot be saved. Discard
  puts the app's fields and Brakeman's form back to what is saved. While
  agents run, Save and restart asks in the bar first: "Restart the server
  now? 2 running agents stop.", with Keep editing (focused; Escape too) and
  Save and restart; the second click of a double click does not pass it, and
  with nothing running the save goes at once. The palette's Save asks the
  same words, only while agents run. A refused save says why in the bar,
  announced, and the edits stay; the alert at the top of the page and the
  error toast are gone.
- **Conductor's server sits in Settings → The app** (UX3 R57, #1167). The
  green "Server running at ..." banner is gone; only while the server does
  not run does one line at the top say so ("Conductor's server stopped: ..."
  or "Conductor's server is starting."), with Server log and Restart server.
  Open in browser, Server log and Restart server moved from the navbar into
  The app's row "Conductor's server · Running at <address>". While agents
  run, Restart server asks first, in the row: "Restart the server? 1 running
  agent stops.", Keep it running or Restart server; the palette's Restart
  server asks the same, only then. With none running it restarts at once.
- **How wide a chat runs is yours: Chat width** (#1251). Settings → The app
  (in the desktop app and in a browser) has a select, Chat width: Left, the
  default, stops a chat's conversation and its box at 72rem at the column's
  left; Centred puts the same width in the middle; Full width lets them fill
  the column. It applies at once to every chat (a session's, a link's, the
  Yard's focused chat, a run's; never a tile), is kept in this browser as the
  theme is (`conductor.chatWidth`), and is not saved by the page's Save. Below
  72rem (a laptop with the side panel open, a phone) the three look the same.
- **Accounts and GitHub in Settings, in fewer words** (UX3 R58, #1167).
  Accounts: "The logins your agents use. Each change saves at once."; a
  login is a login everywhere on the page; beside the grey Add account
  "Needs a label and a folder."; in a rename Cancel comes before Save, in
  the remove question Keep it before Remove. GitHub: "Saved by its own
  button.", the classic token named in the token line, and Check and save
  at the right of its foot.
- **Brakeman's settings say what each choice does, its limits in view**
  (UX3 R59, #1167). Each preset and each grant has one short line ("Reads and
  briefs. Nothing else.", "Starts a run from a plan you approved. It never
  approves one."). The agent select reads "Runs on", and Brakeman on with no
  agent says "Pick the agent Brakeman runs on." at the field. The Advanced
  fold is gone: the budget and the waking limits are in view under Limits,
  a refused value said at its field. Settings now folds nothing.
- **An account is a flat row** (UX3 R60, #1167). In Settings → Accounts the
  logins under each agent are rows parted by a line, with no box round
  them, and a login's usage is its row's second line with Read now at the
  right. The default badge shows only when the agent has two or more logins.
- **The main button sits at the right in seven more forms** (UX3 R61,
  #1167): a Dispatch project's close policy, the capture's Send, Brakeman's
  two drafts, Needs you's comment on a ticket, the paste page's Make my
  invite and a ticket's title (Cancel, then Save). Words unchanged.
- **Settings keeps edits while another page is open** (UX3 R81, #1167). An
  edit not yet saved stays when you open another page of the same window;
  back on Settings the field shows it and the bar says what changed. A
  setting saved meanwhile (from the palette, another window) wins. A reload,
  a closed app or a new server drops what was not saved, as before.
- **Settings keeps a folder the app allowed meanwhile** (UX3 R62, #1173). A
  folder the desktop app allows while Settings is open shows up in its
  folders list at once, and the edits not saved yet stay. It is saved
  already, so the save bar does not count it as a change, Discard keeps it,
  and the next Save keeps it too.

### Agent trial

- **New agent trial** (UX3 R36 to R41, R51, #1165). The form is New agent
  trial on the Crews page and in the command palette: two to four agents each
  try the same task, each on its own copy, and you keep the best result. It
  opens on what every trial needs: the task (the cursor in it), the agents as
  chips (two installed agents picked, up to four, each a menu of the
  installed agents, its arguments shown on it), Check (a command each result
  must pass, typed as a terminal line, never through a shell) and Folder. More
  options holds, in five groups: each agent's approach and arguments; what
  every agent is told and the lines a good result meets; more checks and the
  project's own checks; a review and Brakeman's summary; the trial's name
  (else the task's first words). Its closed row names what was changed. Yolo
  sits beside Save trial, as the server's default says until moved. Nothing is
  marked before the first press; a press marks each field in its words and
  puts the cursor in the first; Ctrl or Cmd with Enter presses it. A folder
  agents may not use is marked as it is picked. A save the server refuses
  keeps what was typed. The next trial starts from the last one's agents,
  folder and that folder's check (never its arguments), which the server
  keeps too, so a trial started in the desktop app after it was quit and
  started again starts there as well (`launch-kept.spec.ts`). Under Folder
  one line says what Launch agent's says. Each agent's
  Arguments offers that agent's own flags and their values as you type `--`,
  the model flag and the model names its help gives among them. Saving makes
  the trial's crew, whose page shows an "Agent trial" block (Agent A, Agent
  B, What a good result does); a ticket's approved plan starts it, as before.
- **A trial, or a crew whose members work on copies, starts in a new folder**
  (UX3 R90, #1179). When you launch such a crew, or propose an agent trial as
  a ticket's plan, in a folder with no commit yet, Conductor makes the
  repository and the first commit with your own git, in the folder, as you
  would by hand: `git init` when there is no repository yet, `git add -A`,
  `git commit` (an empty folder gets an empty commit; a folder inside it
  that is a repository of its own, with a `.git` of its own, is left as it
  is, and everything else is added as git adds it). Your settings, templates, default branch,
  name, signing, hooks, filters and ignore files apply as they do for you;
  when your git has no name for you at all, that one commit is made as
  `Conductor <conductor@noreply.invalid>`, nothing written to your
  settings. When your git refuses (a signature that fails, a hook that says
  no), the launch says so in git's own words (when you are behind a proxy
  set in the environment, it says so without git's own words) and nothing
  is committed; a
  commit git made before a hook after it failed is made, and the launch goes
  on. It is not done, and nothing is touched, when
  something is already staged in the folder's repository ("This folder has
  no commit yet. Make its first commit yourself, then launch."), for a
  folder below the top of a repository with no commit, for the home folder
  or a file system's root, or past 5,000 files or 200 MB; a repository
  `git init` made before such a refusal stays, empty. Conductor's git in a
  project's folder trusts that folder, as your own git does: a program that
  can write in the folder while Conductor works there is outside what
  Conductor defends. The trial form says nothing of it. Only your own launch
  or proposal from the app makes a first commit: an agent's crew, a
  continuation, a resume and a provider's launch never do
  (`firstcommit_test.go`, `compareTemplate.test.ts`; `trial-form.spec.ts`).
- **Every screen says trial** (UX3 R43, R44, R79, #1165). The ticket's launch
  dialog ("This trial starts N candidates"), a plan revision ("Agent trial: N
  agents, each from the same commit, checked alike"), the results ("Trial results"), decisions ("A
  trial's selection", "a new trial tries them again"), Brakeman's part
  ("Brakeman's summary", "Ask Brakeman for a summary", the request kind "Sum
  up a trial") and the refusals after the pick ("run a new trial") say
  trial. Candidate, lane, selection and "Launch N candidates" stay; every
  route, field, event and code keeps its name.

## A crew's members as chats (#1125; 2026-11-25)

- **What a person chooses.** A crew's Setup says "Members run as:
  Terminal | Chat", Terminal by default. The choice is the crew's `way`
  (`"chat"`, absent for Terminal), fixed at each launch: the crew as
  launched, which the ledger keeps with the run, carries it, so a
  continued run keeps it. The launch sheet says "Members run as: Chat"
  for a Chat crew, nothing for a Terminal one, and changes nothing; its
  Yolo line is the six screens'. A plan does not carry a way yet: a run
  from a ticket's plan, as an agent trial, runs its members in their
  terminals, the run's log saying once "launched from a ticket's plan:
  its members run in their terminals."; Dispatch's launch shows nothing
  of the way.
- **How a member comes to be a chat.** Every member starts in its
  terminal, as every session does, and a person answers its folder's
  trust there. Once its terminal shows the agent's own prompt by its
  shape, with nothing typed into it, the engine moves it to a chat that
  starts a new conversation, and sends its prompt there, once, taken at
  the agent's acknowledgement. The move waits for that sign however long
  a person takes; a dialog the catalog does not know (Claude Code's
  question about a folder's tool servers) holds it until a person
  answers it in the terminal. A member resumed on its conversation
  moves to a chat on that conversation and is sent no prompt.
- **What a member has in a chat.** Conductor's own tools only: no other
  tool server, the folder's `.mcp.json` servers and the person's own
  alike, and a member whose arguments name one stays in its terminal; the folder's instructions, rules, skills and hooks as its
  terminal has them. A member that is not yolo is given no permission
  mode of Conductor's: it takes the person's own default mode, else
  Claude Code's for a chat (Manual), and asks the operator through the
  permission question; its own reports, its task's result and its
  handoff within its run never ask (Chat's own tools). A skill the member's
  agent calls in a turn its crew's own line started (its prompt, a task's
  line, a handoff, a decision's answer, the reminder, the run's message
  bar) is asked of the operator by the skill's name, Allow once or Deny,
  as in the operator's own turn; a turn with a line of anyone else's
  (a link's, a relayed one) refuses it without a question. A crew that
  needs a folder's tool servers runs
  as Terminal.
- **When a member stays in its terminal**, the run's log says why, after
  the member's name and attempt: "in its terminal: this version of
  Claude Code can only run in its terminal.", "… the run's Runtime has no
  pipes." (a run a registered Runtime without pipes takes stays in that
  Runtime), "… it was launched with an added folder.", "… its arguments
  hold --.", "… its arguments hold `<flag>`." (a flag that changes the chat's tool
  servers, settings, plugins, permission mode or prompts, allowed or
  denied tools, folder, input or output, or conversation, in its launch's
  arguments, its agent's command or protocol, or its session recipe's
  start beside its one session id), "… Conductor cannot tell
  when its agent's prompt shows." (an agent whose catalog entry gives no
  prompt shape), "… a person typed in it first." (a line, or a person's
  text typed into its terminal whatever it showed, came before the move;
  a key that comes once the move has begun is refused; its prompt then
  goes into its terminal once its box is empty, #1142; said at once, before
  any wait for its prompt, also where its box shows tracked input, #1191), "… Claude Code
  did not start a chat." (a chat that does not
  start, or is not ready within 60 s: its terminal is started afresh on
  a new conversation, its prompt typed there; both failing, the attempt
  fails with both failures' words). The checks are made with the
  terminal still running: a refusal never stops it. A member that moved
  says "runs as a chat." ("runs as a chat, on its conversation." for a
  resumed one).
- **The limits.** A crew run resumed from its record alone (after the
  server forgot it) runs its members in their terminals, the run's log
  saying "resumed from its record: its members run in their terminals." Brakeman's turns run
  in their terminals. A person's move of a crew member is refused ("A crew
  member's way is its run's."): a member's page draws the switch as any
  session's, the side it cannot take dimmed, and sends no press. A stop or a cancel during a member's move ends it at
  once: nothing starts after it. A pause holds the run's scheduling and
  leaves a member's move, as every running member, under way. The
  transcript's notice at the move says "Runs as a chat for its run."
- **By hand, not yet made** (the maintainers' record, with the real
  agent): a live crew of the example crew with Claude Code members as
  chats, one permission answered, the run to its end; a repository Claude
  Code has not trusted, whose first attempt asks and later ones do not;
  whether the question about a folder's tool servers is asked again in
  each fresh attempt's worktree, and the whole frame while it shows;
  whether an interactive start in a folder never trusted runs any of the
  folder's hooks before its dialog is answered.

## Chat or terminal: a session run as a chat, and its permission question (#1088, row 7 #1110; 2026-11-25)

A Claude Code or Codex session can run as a chat
(`docs/plans/chat-or-terminal.md`, designs 11 and 12, rows 5 and 10). Every
session still starts in its terminal. In Claude Code's chat the agent has
Conductor's own tools. The person's own tool servers and a folder's
stay with the session's terminal, and a session launched with its own
`--mcp-config`, or another flag that would change the chat's tool servers,
settings or permissions, stays in its terminal. An agent of Claude Code's
protocol is refused as it is saved when its protocol's arguments hold such
a flag, or its session's start holds one beside its one `--session-id`.
Codex's chat (Codex 0.172.0 or later) loads what its terminal loads for the
folder: its `AGENTS.md`, and the folder's own Codex configuration and tool
servers where Codex trusts the folder; the person's own tool servers start
in it as in the terminal, and it runs under the approval policy and sandbox
its conversation holds. A Codex session launched with a flag its chat does
not take stays in its terminal, the switch saying which.

- **What a Codex chat does not do.** A command has no lasting answer: each
  one asks, and its Deny stops the turn ("Deny and stop turn"). A file
  change's **Allow for this chat** holds for later changes of that file in
  the chat, and is asked again after a move to the terminal and back. A
  tool server's request (Conductor's own tools among them) is a card of its
  own, "Tool server <name> asks", with **Allow** and **Deny**, each time.
  Only the person who runs the server, signed in to it directly, can
  message a Codex chat. A Codex chat forms no crew: its agent's request to
  form one is refused with "A Codex chat cannot form a crew: it could not be
  told how it goes. Move it to its terminal first.", and nothing is made.

- **A plan to approve in a Claude Code chat** (#1371). A plan the agent asks
  approval for stands in the chat as readable text, drawn as its replies are,
  from its first line, with **Show as written** beside it. **Approve and
  start** lets it build; where it then asks nobody before it acts, the card
  says so. What should be different is written in the chat's own box: while
  the plan waits, a line begun there goes back with it (its button reads
  **Send back**), and the agent plans again. A line begun before the plan
  came stays a message. A plan past 64 KiB keeps a tool's card.

- **The Chat view keeps its end in view** (#1378). At the end of a chat you
  stay there when a question arrives, your message grows, a file opens beside
  or above the talk or the window gets smaller; a card taller than the pane
  opens at its first line, and answered here it takes you on to the next such
  card, or else to the end (#1461). Further up nothing moves what you read,
  but such an answer and a message you send: it takes you to the end. Back
  from the terminal the chat shows its newest.

- **When Chat is off for a Codex session.** A Codex terminal's window title
  names the conversation it shows (Conductor asks Codex for it at the
  launch, where it knows the version is 0.172.0 or later). Chat takes up the
  conversation the session keeps, so after the agent's first reply it moves
  only while the title names that one. After `/clear`, `/new`, `/fork` or a
  `/resume` of a newer conversation the Chat side says "Chat is off while
  this terminal is on another conversation." while the terminal is on it;
  where the title names none (another program wrote it, the launch could not
  ask for it, or a `/title` took the id away) it says "Conductor cannot tell
  which conversation this terminal is on, so it stays in its terminal."
  A press is refused and nothing is stopped; a move noted before (pressed
  during a turn, or a launch as a chat) waits, and is made once the title
  names the kept conversation again. Once it does, the line goes by itself,
  with nothing pressed, in every window.

- **What a closed request says** (#1379). A request open as you press Stop
  turn says "The turn was stopped." A Deny's reason stands under "Denied by
  …" in the tab that sent it, until that page is loaded again: "Only you see
  your answer." The call's saved result says "Denied in the person's own
  words." for everybody, since the agent's own result repeats the reason.

- **The switch.** The session's header has **Terminal | Chat** after its name
  (below `sm`, two items of More). Before the agent's first reply a press is
  sent and the line says what the server answered; pressed during a turn, the move is made
  at the turn's end, with a line saying so; pressed, or noted, on a terminal
  that shows no turn and no turn's end reported (a Codex terminal back at rest
  after its start or an interrupted turn), the line says "Moves to Chat after
  the agent's next reply." and the move is made at that reply's end; at rest,
  the Chat side says what a move ends. The conversation draws no note on the
  vendor's terms: the Session view says them for every chat, under About
  Chat (`chat-terms.spec.ts`). A
  refused move says the server's words. A link's
  viewer sees the way as a label. A window sends a chat nothing a terminal
  takes (keys, a size), and what it was told for one way (a refusal of keys
  sent to a chat) goes as the session moves to the other. Every move, pressed
  in any window or made by the session itself (a launch as a chat, a noted
  move), is told to every window as it begins: the switch's line says
  "Moving to Chat…" or "Moving to the terminal…" ("Moving…" in a window
  opened while the move runs, which was not told where it goes), and the
  window sends it no
  size and no keys until the move ends; a second press, or a message sent
  meanwhile, is refused in "The session is moving; try again in a moment."
  A move back to the terminal begins the window's terminal again before the
  new process's first output, and the window's size is asked once that
  terminal has begun and the move has ended: by a window that holds the
  session's size, or, while no window holds it, measured without changing
  the window's terminal; a window that follows another's size asks
  nothing and keeps the session's grid, scaled.
- **Run as, at launch.** The Launch agent dialog offers **Run as: Terminal |
  Chat** for an agent that can run as a chat: the choice alone, nothing of
  how it is carried out. For Claude Code, Chat opens the session in Chat
  (#1252): the chat shows at once, the task you typed as your first message
  and the agent's row saying "Starting Claude Code…", while the agent starts
  in its terminal under it; once the agent's own program shows its prompt, the
  session moves to a fresh chat by itself and your task is sent, as your own
  line. With no task the chat is empty and the box has the cursor: a line sent
  while the agent starts goes as soon as it is ready, and a second one waits
  in the box until the first has gone. When the agent's own program asks
  first (trusting a new folder, its question about a folder's tool servers),
  its terminal shows with "Moves to Chat once Claude Code is ready." above it,
  and your task under that line as your own message, two lines of it at
  most (the whole text on hover): answer there, by the question's choices in the app or, in its terminal,
  with the keys the question offers, and the chat opens by itself with your
  task sent. At the trust question those are Enter, the arrows and a digit.
  At the question about a folder's tool servers they are its own keys too:
  for one server, Enter, the arrows, or Escape to reject it; for several,
  Space and the arrows to choose and one Enter on "Enable selected", or
  Escape to reject them all. An Enter on a server's row (which the program
  takes as ticking it, its question staying up) is taken as your answer:
  what you type after it keeps the session in its terminal. The pointer
  moved over that terminal with no button held does not: the page does not
  report such a move to the program while the session can still take a
  fresh move (#1282, above).
  Any other key typed into that terminal, or a click sent to the program,
  keeps the session in its terminal: it then moves after the agent's first
  reply, as below, and your task waits in the chat's box, never typed. So
  does a key typed in the moment before the question is taken as asked
  (about half a second after it is drawn), a key typed right after an
  answer and before the program shows its next screen (an Escape and
  another key at once, which the program itself reads as one key it
  ignores), a key typed while the window is made too small for the
  question, and Escape from an app or a page older than this one. A
  question the program keeps redrawing while it waits is never taken as
  asked, and every answer to it keeps the session in its terminal. On a
  phone, Space and Enter come from its keyboard; Escape needs a keyboard
  attached.
  Pressing Terminal there keeps it in its terminal too, with nothing noted, and
  your task waits in the chat's box. A session that ends while it starts shows
  its terminal and what its program printed. A task whose sending may have
  reached the agent (no word in time, a write that failed) stays shown as "Sent,
  not yet confirmed." and is never offered again as unsent; once the
  server says which message in the chat is yours it is shown once, and a
  refusal that comes later still puts the task back in the box. If the
  connection drops before the server says so, the task stays shown as not
  yet confirmed, beside the message if it went, until you reload. The
  limits: only the window that launched the session holds the task and sends
  it; a page closed or reloaded before the chat is ready leaves the chat
  empty; a change of the window's workbench token drops every task the
  window holds unsent; a session removed while the window's live
  connection to the server was down keeps its unsent task in that
  window's memory until a reload; in a window whose connection may not send a line as your own (a
  control link's), the line goes back to the box for you to send. For an
  agent that cannot open in Chat (Codex), the session starts in its terminal,
  its switch says "Moves to Chat after the agent's first reply.", and it moves to Chat
  by itself once that reply has ended and the move can be made; what was
  typed as its task is typed into the terminal once. Pressing Terminal
  before then keeps it there. A move that cannot be made leaves it in its
  terminal, the switch saying why. The dialog comes back as that agent was
  last launched, as the server keeps it; the first time it is Terminal. A
  launch as Chat the server refuses says its sentence and `Set Run as to
  Terminal to launch it.`
- **The chat.** Where the terminal was, as rows (#1251), as wide as Settings
  → The app's Chat width says (below), and ending 12 px under its last reply:
  each message a lightly shaded row at the left with its sender's picture
  (their initials in their tone; a person icon where no name is signed) and
  their name or Conductor's badge above the text; each turn's reply one row
  with the agent's monogram and name, then its steps in one line ("12 steps",
  "Working." while it runs) that opens to the steps and their output, what the
  agent wrote (Markdown without HTML, a link only to `https://`, prose at most
  76 characters wide), a changed file as one line ("`notes.txt` changed.")
  that opens to a small diff and from there the editor's diff tab, and a
  permission question. A fenced block is a framed box: its head says
  "<language> · <N> lines" (a language only when it is a language name) with
  Copy where its lines stand in the reply as written but for white space at
  their start (a quote's block has none), which writes them as drawn; its
  colours come after it is
  drawn, only within 400 lines and 64 KiB; its head, with Copy, stays in view
  while its code is. Under the latest reply, once its
  turn has ended, Copy reply writes the turn's words and, where the box is
  shown, Ask again sends the turn's message again as written, offered only
  when nothing of it was expanded (sent as written, or with no command, no
  file and no leading `/`) and the page holds its text whole (none for a
  message at the entry's 4 KiB bound, whose end the session may have cut). A notice is one quiet line; the newest move's says Open the
  terminal on the session page, doing what the switch's Terminal side does. No
  token count, timing or id. The box to write in (4,096 bytes) has Stop while
  a turn runs, one help line by the session's `verbatim`, and a message's line
  while it waits ("Sends when the turn ends.", "Sent, not yet confirmed."). A
  tile keeps its small form.
- **A question Codex asks.** Codex asks while its turn goes on. From then the
  session needs you, also once the turn has ended, until you send something:
  what you write goes to Codex at once, never held for the turn's end, and the
  first line is your answer. One question of two to four choices is a card: a
  button each and a field for your own words, with no Deny. Several questions at
  once, or more choices, stay text to answer in the box. Stop ends the question. Where Codex asks the older
  way, the chat says to go on in the terminal.
- **The permission question.** Amber, in plain words ("Run a command?",
  "Change a file?", "Read a file?", "Use a tool?") with the tool's name; a short
  call (eight rows at most) drawn whole as it arrives, a longer one as the exact
  command or a path never cut, in one line that opens to the whole input; under it
  **Allow once** and **Deny** (with an optional message to the agent, at most
  500 bytes). An object or an array inside the input is drawn member by
  member: an object's members as rows in a box of their own (those on one line
  first, then the boxes, then the text of several lines: a file's path and kind
  above its diff), an array's items
  in order, each in a box under its place ("1 of 2"), each string as text with
  its line breaks in a block of its own (a file change's files one by one, each
  with its path, its kind and its diff). Past three levels, past 100 members,
  or for a nested string past 256 KiB, that value alone is its one line of JSON.
  Every character a person cannot see is drawn as a mark of its
  own (any character not in one table of the characters shown as typed, written
  from the server's Go toolchain's Unicode tables and read by the page and the
  server alike, so a character newer than the table is a mark on both), with one
  line saying the call holds some; each line's end and the spaces
  left at it are marked too. Allow once is offered only once the whole input is
  drawn and its first row and its end have been in view (until then it looks
  like nothing to press, and one line says why), and only when the digest the page
  computes of what it drew is the request's: the answer carries it. The
  card's words are the session's, drawn as it made them: a copy or a cut of
  a selection over a card pastes its lines exactly as drawn, each on a line
  of its own (a selection inside one line pastes that part alone); a
  selection over a card cannot be dragged (copy and paste it instead); an
  answered card still opens after its input has left the chat's history; and
  a browser tab left open across an update of the server can only deny a
  request until it is reloaded. Only the
  operator gets the buttons; anyone else reads "Only the person who runs this
  server can answer." A Codex command's reason (the program gives one with
  every command it asks about, at most 4,096 bytes) is a row of the card
  under the command and its folder, read to its end before Allow once. No reply bar repeats the question beside the chat, and
  the sidebar's row says "Answer it in the chat."
- **A question the agent asks.** When Claude Code asks with its own question
  tool, the card is the question: its words, each choice a button with its
  description, answered with one press, and a field for an answer in your own
  words; Deny, with its reason, stays. The card then says what was picked and
  by whom. An answer in your own words stands on your card alone: Conductor
  puts it on nobody else's card, and keeps it out of the activity, the tool's
  saved result and the logs. The agent's reply is shared like any other, and
  may repeat it. While the question waits,
  the session's row and Needs you say that the agent asks a question. A Yolo chat's question
  is asked the same way. A call that holds several questions, and a question
  that takes several choices, still come as a permission question.
- **Links.** A view link and a control link see the chat on the join page; a
  control link may write and press Stop (on a Codex chat it is told, in the
  box's place, that only the person who runs the server, signed in to it
  directly, can message it, and People offers it no To agent; a message for
  the agent from such a window is refused in those words); no link answers a permission question
  or moves a session. The Share dialog says, for a chat: "People with this link
  can read the whole chat, including what its tools read and printed."
- **People.** The people's chat and who is here are one rail item, **People**
  (`?tab=chat` and `?tab=people` open it; the palette's row is Open People).
- **Session.** The side panel's first rail item, above People, for every
  session, and the view that opens where none is kept (#1251): the agent, the
  host (a hosted session's as the header names it, this server's own as its
  sidebar row says where it runs), who launched a hosted session, the way it runs
  ("Chat, 3 messages" where the page holds the whole conversation), and what
  Yolo means for its approvals; a chat's code blocks, each a row that brings
  the block into view, with its head and the block's Copy where it has one; the files the agent read or
  changed, Activity's Files rows; and for a chat, at its foot, About Chat: the
  agent's own terms decide how its non-interactive mode may be used and
  counted, that the chat has Conductor's tools only (left out where the
  person's own tool servers load in it), and the agent's site. Below xl
  `?tab=session` and the palette's Open Session open it as a sheet.
- **Elsewhere.** The join page, a run's join grid, the yard and the roundhouse
  draw the chat by the session's way; a tile says "Runs as a chat." with the
  agent's last line.
- **A connection made again** is sent only what changed after the point it
  held, and a request that ended meanwhile is drawn ended.

## A line is typed only at the agent's prompt, for the whole of a session (#1116; 2026-11-25)

- **The rule.** For an agent whose catalog entry has a prompt shape
  (Claude Code and Codex among the built-in ones), every line Conductor
  types into a session that names no question, and every reply to a
  question the session does not read off the screen (the agent's own, a
  decision's, a wait the agent reported), is typed only where a whole
  frame of the screen, read as the writer takes the line, shows the
  agent's own prompt by its shape and no dialog's numbered choice, for the
  whole of the session. Its Enter is written only where the screen, read
  again as the writer takes the Enter and once more as the last thing
  before it, is that prompt, or the prompt holding the line's own text (a
  long line wraps past the rows the shape takes). Anywhere else nothing of
  the line is written, its Enter included.
- **A numbered list is not a dialog.** After the startup watch, a numbered
  row is a dialog's choice only in or under the rows the prompt's shape
  matched, or where it carries a highlight's marker: a numbered list in
  the agent's own answer above its prompt takes a line, at rest and at
  work.
- **A numbered line the session entered is the agent's history.** The
  agents show a line they were given in their history behind the prompt's
  mark, where a line that begins "1. " reads as a dialog's marked choice.
  The session keeps the last eight lines it entered that begin so and are
  at least 24 characters long (each cut to 256 bytes, nothing else of
  them), and a marked row above the prompt whose text is the start of one
  of them is read as that line, not as a choice. A numbered message typed
  by keys in the terminal itself, or a short one ("1. Yes"), still holds
  Conductor's lines back until it scrolls off the screen, and so does
  every such row after a server restart, which keeps none of them;
  meanwhile, type in the terminal.
- **Codex's prompt is read with its footer.** Codex's shape takes its
  composer only with one of the five footers Codex draws under it as the
  screen's last row: "? for shortcuts" with the context left at its right
  end, the context left alone (a draft typed), "tab to queue message" (a
  draft while it works), "esc again to edit previous message" and "⌃c
  again to quit". A list of commands or files drawn above the composer
  keeps the footer, and is read as the prompt. A `›` row with no such
  footer under it (a message of the person's above a question, a list's
  highlight), a composer whose footer shows something else (the first
  press of a double Escape, the history search, the list of shortcuts)
  and a footer configured to show none of the five are not read as the
  prompt: a line is refused there. Whoever customises Codex's footer gives
  the agent a `promptShape` of their own in the catalog, or types in the
  terminal.
- **Every line Conductor types.** A person's line from the app or a reply
  box, a link's, a chat line to the agent, a crew member's prompt and
  message, a handoff, a broadcast, a decision's line, a Brakeman turn's
  line. A person's line is refused with "the agent's screen is not
  recognised as its prompt: nothing was typed. Look at its terminal." (in
  the startup words while the startup watch lasts); a line from the
  palette and an extension's line are told the same when the session asks
  nothing; a handoff and a decision's line wait for the member's next
  activity, the run's log saying once that the member shows a screen that
  is not its prompt; the reminder that a done does not finish a task is
  given only once typed, and while it is held back the run's log says it
  waits for the member's next done; a crew member's prompt waits and is
  tried again, noted once in the run's log.
- **An Enter refused after the text** is left out, the text waits in the
  agent's input, and the session's turn is held until a person types in
  its terminal, so no later line joins the text: the session shows "A
  line was typed and not entered: type in the terminal to continue", the
  line's sender is told "the line was typed and not entered: type in the
  terminal to continue", and a chat message sent to the agent is not
  shown as sent. So it is for an Enter refused late, its write begun when
  its wait ran out: the turn is kept until it is written or refused. A crew member's prompt its agent
  did not report taking gets its second Enter only at the prompt too.
- **Chat and terminal.** A session in a chat types nothing into a
  terminal, and none of this applies to its lines. A session moved back
  to its terminal reads the new terminal's screen by the same rule from
  its first frame: a line sent before the agent draws its prompt is
  refused, and the numbered lines the session entered before the move
  are still read as its own in the history the agent draws again. A
  startup screen the agent shows as its terminal starts again (an update
  screen, for example) is answered in the terminal: only a launch's
  startup questions are raised with their choices, and the session does
  not say that a terminal started again waits on one (#1235). A move
  pressed while the turn is held, or while a line's Enter is under way,
  waits until the session is at rest.
- **Unchanged.** Keys a person types in the terminal; an answer to a
  question the session reads off the screen (its choices, a reply naming
  it); a session whose agent has no prompt shape. A hosted session follows
  the rule through the shape its host is sent with the agent's recipe.
- **A crew member's prompt goes only into an empty box (#1142).** A
  member's role prompt, an attempt's task line and a Brakeman turn's line,
  for an agent with a prompt shape, wait while the agent's prompt box
  shows text typed into the member's terminal and not sent. What was
  typed is followed from the terminal's first write (while the agent
  loads too), a person's keys from any viewer and a line Conductor typed,
  by a simple line editor's model: characters are appended (a paste's
  text too), Backspace takes the last, Ctrl-W the last word, Ctrl-U and
  Ctrl-C clear. Any other key that moves the caret or edits elsewhere
  (the cursor keys, Home, End, Tab, a new line, an Alt key, a mouse
  press, a paste of more than one line) makes the text "edited"; with
  nothing typed it changes nothing. Keys that go to a dialog the session
  shows (a question's choice, a startup question's answer typed in the
  terminal) do not count, and a terminal started again (a member's chat
  that did not start) begins with its box empty. The line waits while no
  frame has been drawn since the last key, or, on a whole frame of the
  prompt, while the box's first row after the prompt's mark begins with
  the typed text; edited text waits until a frame of the prompt shows
  that row blank, or until an Enter goes in while the prompt is up, which
  lets it go there and then, whether the agent draws anything for it or
  not (best effort: an Enter can reach a dialog drawn between the look and
  the key). A key's release, in terminals that report one, is no key.
  Before the member's first
  turn an emptied box shows the agent's placeholder, which the screen
  reads as text (the placeholder is not read by its words), so clearing
  edited text alone does not let it go there: an Enter in the empty box
  does, as the log's words say. An Enter does not empty
  the box by itself: an agent still loading keeps the text and drops the
  Enter, and a box that still begins with the text shows it dropped. The
  run's log says once `<member>'s prompt box holds text: send it or clear
  it` (for edited text, whose clearing a fresh box's placeholder hides,
  `<member>'s prompt box may hold text: send it, or clear it and press
  Enter`); the line is tried again a
  poll later, and typed and entered alone once the box no longer shows
  the text. While it waits so, after ten seconds without a key in its
  terminal, the member's session asks for a person ("The prompt box holds
  text: send it or clear it in the terminal"), so Needs you, the sidebar, the member's tile and the run's
  count show it as they show any member that asks, until the line is
  typed, the run stops or the session ends (#1205). A Brakeman turn held so until its start bound ends with "its
  prompt box holds text a person typed: send it or clear it in its
  terminal". A terminal no one typed in is never held, whatever its agent
  draws, nor an agent with no prompt shape. Limits: a text the agent's
  own placeholder begins with ("T" before Claude Code's "Try …") holds
  until it is sent or deleted; edited text ended with the agent's own
  new-line key and then Enter is let go though text stays in the box; the
  simple editor's model is not the agent's, so an agent that binds these
  keys otherwise is read wrong, and a key that recalls or completes text
  (Up, Tab) is not followed. The launch's first message, handoffs, the
  later lines to a task, the run's broadcast, chat to a member, decision
  answers and the app's reply box are typed as before. While its prompt
  waits so, the member's session asks in the server's words (#1205): its
  tile, the list's Needs you, the run's header and the Needs you page show
  it; its session's bar is headed "Type in the terminal to go on", as for a
  turn held for the terminal, and no reply field, choice or answer in the
  app takes it ("Type in the terminal first"). On a run's page the tile of
  a member that waits for its terminal so (this, or a turn held for it)
  says its words once, with no "Answer it in its terminal." under them.
- **Never entered after text that stood in the box (#1142).** Where that
  record of keys is wrong (an earlier prompt recalled with Up, a key that
  went somewhere Conductor did not know), the member's line is typed, and
  Conductor reads the agent's input box on the screen (its first row and
  the rows under it, blank rows among them, down to the rule that closes
  Claude Code's box or the footer under Codex's composer; never a footer,
  a menu under the box or the conversation above): where the box, redrawn after the line
  went in, shows the line with anything but spaces before it, its Enter
  is left out, and its confirming Enter too. The line stays after that
  text, not sent; the run's log says, as an error, `typed <member>'s
  prompt without its Enter: text stood in <member>'s prompt box before
  it; edit it in its terminal and press Enter` (that error alone: no
  plain "typed <member>'s prompt" follows it, as after every prompt typed
  without its Enter); the member's session shows "A line was typed after
  text in the prompt box and not entered: edit it in the terminal and
  press Enter", and holds its turn until a person's Enter to the agent's prompt in its
  terminal alone (no other key of theirs ends it, not Shift+Enter nor an
  Enter that answers a dialog the session knows, and no report of the
  agent's, so a handoff waiting for the member is never typed into the
  line they are editing), then its next lines go, each by the rule any
  line meets: while an agent is still starting and a numbered row shows on
  its screen (the line just sent, when it begins "1. ", among them), a
  line is refused and nothing of it is typed. A Brakeman turn
  that ends so says "its line was typed after text that stood in its
  prompt box and was not sent". This only ever withholds an Enter. It
  holds where the agent draws the line whole in its box within a second
  and visible text stands before it. Limits: a line the agent shows
  otherwise than typed (a long paste it folds), or does not draw within
  that wait, is entered as every line is; text standing only after the
  line, and spaces before it, are not noticed.
- **A box that shows tracked input (#1191).** The prompt shapes take no
  box whose first row looks like a dialog's choice, so a box holding a
  digit, `1.` or `1. fix the bug` is not the agent's prompt. Where the
  box's first row, after the mark, shows exactly the plain text the
  session saw go into the terminal (keys it wrote that it did not know to
  be going to a dialog: evidence of tracked input, not of who typed it;
  every Unicode space a plain one, a typed space the agent leaves as an
  unwritten cell read as one, the spaces at its ends left out), and
  the screen with that text read as a word is the prompt, the box shows
  tracked input. That only refuses: a member's prompt waits with the
  box's words, and a member of a Chat run stays in its terminal at once,
  the run's log saying "in its terminal: a person typed in it first.", no
  move asked, its prompt typed there once its box is empty. The screen is
  still not the agent's prompt: every other line, an Enter alone among
  them, is refused there in today's words. Text longer than the box's
  first row, and text edited with the keys the model does not follow, are
  not read so.

## Hosts: the machines this server knows, and who holds each run (HS2, #1032; 2026-11-22)

One page, **Hosts** (`/hosts`; the nav after History, the phone's More, the
palette's Go to, G O), drawn from `GET /api/hosts` (`docs/plans/hosts.md`). It
shows where work is and who holds it, and nothing on it moves or starts work: its
only actions are links to the run page, a session and Needs you.

- **This server.** Its name, its platform in words (`Linux · x64`, `macOS ·
  arm64`, `Windows · x64`, `· WSL` inside WSL), its version, Here, its sessions and
  what waits for a person among them, the open decisions of the runs it holds, and
  the sessions hosted from its own machine (one machine, no card of their own).
- **Hosts.** One card per machine running `conductor host` against this server,
  however many sessions it hosts: Connected while a link of its host is up, Away
  since 14:02 once none is and a session waits in its 60 s grace, Last seen 13:40
  for 24 hours after its last session left (since this server started); its
  sessions, each a link, where they run, and Holds no runs: a host runs sessions,
  and only a server's ledger holds a managed run. Availability is a neutral badge,
  never a status colour.
- **The switchyard** this server publishes to: its address, how many sessions are
  published and how many of them connected.
- **Runs and who holds them.** The data directory's open managed runs (one a
  restart interrupted and not yet continued among them), each a link to its run
  page, its state in the status language and what waits on it, under its holder as
  it is when the page asks: Held by this server; Held by this server, read-only,
  with the ledger's reason; Held by another server on this data directory, with the
  line that server wrote and its counts said to be counted there; Held by no
  server, with why; or Not known who holds these runs, with why. A former holder's
  line is never shown once it let go.
- **What waits links to its item.** Each count of what waits opens its one item on
  Needs you when exactly one waits, Needs you itself when more do, and nothing at 0.
- **Other machines (#1069),** only where a sync store is registered and has been
  current in this server's life: the workspace's other servers as the sync service
  last heard from them, each Last reported 14:05 (never Connected or Here), the
  person's own other servers with their hosts as that server last saw them, the
  runs sync shares as Reported by studio at 14:05 (never a holder), and the
  decisions waiting there, all read only: no link and no control. While the
  service has not answered, is behind for 10 minutes or more, or the subscription
  has lapsed, the section is one line ("Other machines are not shown: the sync
  service has not answered since 14:02") and the rest of the page is unchanged; it
  comes back at the next current state with no restart. With no sync store, never
  signed in, signed out or still starting, the page says nothing of other machines.
- The page reads on open, again at most once a second on the session and run
  events the layout already streams, and every 30 s; one read at a time, and a
  reply older than one it drew is never drawn.
- Tests: `utils/hosts.test.ts`, `utils/otherMachinesShown.test.ts`,
  `HostCard.test.ts`, `HostRunRow.test.ts`, `web/e2e/hosts.spec.ts` (a stub of the
  route, Other machines among it, and the real route with a real `conductor host`
  of the stub agent), `web/e2e/hosts-free.spec.ts` (nothing of other machines with
  no sync store, a `remote/` folder left behind included), and the route's own
  tests in `internal/api`. The section against a real sync store is the premium
  repository's check.
- **Observed by hand (the plan's Acceptance, part A): not yet.** To be recorded
  here once seen, with no networking set up by anyone on Windows or WSL: a server on
  a Linux machine with a Mac's host and a WSL host on one Hosts page, each one card
  however many sessions it hosts, a question asked on the Mac counted on its card
  and its link opening the session; a managed run Held by this server, then Held by
  another server on this data directory from a second server on the same data
  directory, then Held by no server once the first stopped; the Mac's host stopped,
  Away since, then Last seen; the desktop app's server and a host in the same WSL
  distribution as one machine; and no control that starts, moves, continues or
  retries work.
- **Observed by hand (part B): not yet.** It waits for the sync service's and the
  provider's hosts rows: two signed-in servers of one workspace, each showing the
  other under Other machines, then the staging service stopped and the subscription
  lapsed, the section one line each time and back with no restart.

## The start of an agent's session: a line's text goes only into the agent's prompt (#1017; 2026-11-22)

- **A line's text only at the agent's prompt.** Until the first line a
  session types is entered, a line for Claude Code or Codex (an agent whose
  catalog entry has a prompt shape) has its text typed only where a whole
  frame of the screen shows the agent's own prompt and no startup question
  or numbered choice; anywhere else nothing of it is written. A person's
  line is refused with words true to the screen: the startup question's
  words where one shows, "the agent's screen shows what may be a question:
  nothing was typed; answer it in its terminal" at a numbered choice, "the
  agent is not at its prompt yet: nothing was typed" otherwise. A crew
  member's prompt waits, and the run's log says why once per wait, for
  every member. An agent with startup questions and no prompt shape is
  refused wherever either of its two earlier checks refused a line's text
  or held its Enter.
- **Either look first.** A startup question answered with Escape in the
  terminal goes once a whole frame shows no startup question, whichever of
  the session's two looks at a quiet screen comes first: the startup
  watcher judges that first, and does not ask the question again from the
  output it keeps.
- **The Enter.** A line that is an Enter alone is judged by the same rule
  as it is written. The Enter of a line with text is held where it was
  held before, and, for an agent with a prompt shape, written only at the
  agent's prompt (#1116).
- **A prompt its agent did not report taking.** For an agent that reports
  taking a prompt (Claude Code), a crew member's prompt it does not report
  taking, after an Enter pressed again, is said once in the run's log
  ("typed <member>'s prompt, and its agent did not report taking it: check
  its terminal, and type the prompt there if its input is empty"); nothing
  is typed again, and the member reads as waiting on a person until its
  agent reports a turn.
- **Hosted sessions too (#1093).** A session `conductor host` runs is
  judged by the same rule: its register says it takes the prompt shape,
  and the server sends the catalog's shape with the agent's recipe, so a
  hosted Claude Code or Codex session types a line's text, and an Enter
  alone, only where the server's own session of the agent would. A host
  of an earlier release, or a host whose server is of an earlier release,
  is sent no shape and judges a line by the rule for an agent with none.
  A recipe carrying a shape the host cannot take starts nothing, with
  `host: the server's recipe for the agent does not validate: nothing was
  started`. A hosted launch still takes no first message: nothing types
  one on a host.
- **Where Codex is not signed in**, its sign-in screen lists its ways to
  sign in as numbered choices: a line is refused there as at any screen
  that may be a question, and a crew member's prompt waits with that noted.
- **Not built:** the startup watch ends only at the Enter of a line a
  session types, or at the session's end. Codex's sign-in screen is not
  among its catalog questions (an entry holds at most eight).

## Sync's seams: what this repository hands a sync store, and what it shows of other machines (CS1, #1028; 2026-11-20)

The open-source half of sync between a person's machines (`docs/plans/sync-seams.md`,
rows OS-1a to OS-4). It does anything only on a server where a sync store is
registered; with none, every screen and route is as before, and nothing of a
decision, a ticket or a layout leaves the machine.

- **Dispatch from other machines.** A shared project's tickets, comments and plans
  arrive as rows applied by the same rules as local ones, held until what they
  wait for is there; numbers come from blocks so two machines never take one; a
  project is shared from its page (Share this project) and given another key when
  its key is taken (Give this project another key).
- **What never leaves.** Every free-text value is judged when it is written by the
  copied-output check (`internal/api/output_index.go`): text that quotes what this
  server captured (a session's output, the history and screens of its terminal that a
  window opening late is shown, a check's log, a history record) stays on the
  machine, a Dispatch row withheld and a decision's part cut. Terminal output is the
  bytes Conductor captured, as the owner decided on 2026-11-20. A chat's
  permission request keeps the text its card draws as the session made it: its head's text, its card's text whole (to 2 MiB), and every name and
  string of its input as received that no line of the card holds whole, with its
  tool as announced and its folder as received (to 1 MiB); a tool step keeps its
  summary as its row draws it too. A copy off a card that holds a run of 64
  bytes of it, as the index folds them, or two whole lines of 16 bytes, is
  output. A request whose card or strings would pass their bound is not shown, refused as
  too large to show. A chat's requests keep at most 32 MiB so, each counted by
  its card (as the chat holds it), its head and its strings, held at the door:
  32 files' code, 63 long commands or 26 diffs fit, each at the 256 KiB an
  input holds. A request that has
  no room left in it, taken or refused, keeps nothing and is not drawn, the
  notice "This chat holds too many large requests to show another; Conductor
  declined it." in its place, and the agent is told the same words. Nothing is
  dropped for that budget: what an entry keeps goes with the entry when the
  chat's history lets it go, and the notices move the history on, so room comes
  back. A tool step's summary as its row draws it is counted and never refused
  (under 3 MiB in all): 35 MiB at most.
- **Decisions handed out and answers handed in.** A decision reaches the store as
  its document, its request kept back while a part of it is pending or quotes
  output. An answer made on another machine is taken only for a decision under the
  server's own policy (on a server whose router confirms policies, only once the
  router has confirmed it is not routing that decision now); a decision under a
  router's policy takes none (`answered_at_server`, final). It is taken only once
  the identity provider admits its signed statement, and is applied only after the
  provider admits it again; while the provider cannot say, the decision says it
  waits to recheck that person's answer. An answer made elsewhere never counts as
  one of several approvals.
- **The app's state follows the person.** The layout, the palette's recents and
  the pins are kept by the server (`/api/ui/{name}`), the same in every browser.
- **What other machines hold, read only.** Their decisions, runs and pins, as the
  store writes them under `remote/` (`GET /api/remote`), are drawn "on studio" on the
  decision page, a ticket's page and the sidebar, never acted on here; an open
  decision offers its answer page when the store names one. Settings → The app has a
  Sync row (`GET /api/sync`): the store's state, the changes it kept back and what
  this server keeps on the machine itself.
- Tests: the OS rows' tests in `docs/plans/sync-seams.md` (Tests per surface), and
  `remote.spec.ts` and `sync-free.spec.ts` for the screens.

## A decision router's policy on decision records: who may answer (SW1, #1030, #1072; 2026-11-19)

The open-source half of Switchman's team routing (`docs/plans/decision-policy.md`,
rows PR-7a to PR-8; groups, quorum and distinct persons are PR-9a and PR-9's, the
second half of this entry). It does anything only on a server where a decision router
is registered that confirms policies (`ext.PolicyConfirmer`); with none, every
decision opens and stays under the server's own policy and is answered as before.

- **A router says who may answer.** A durable decision is told to the router with
  what it says of itself (its type, where it comes from, the crew, whom it is for,
  its subject by kind and key). The router may answer a policy: one group, a role
  with its label, the persons eligible (by name, the role's holder, a delegate
  beside someone, a backup), the rule that named them, or a gap's words when
  nobody fills it, and whether the operator may override. It is written into the
  record; the ledger's version 14 keeps the record's outcome for the router.
- **Only the people it names answer, while the router stands behind it.** Each
  answer is confirmed with the router at the response and again before it is
  applied; a person the router no longer names stops seeing the decision on the
  decide page at their next request. The operator answers only by an explicit
  override, with a reason of at least ten characters, where the policy allows one.
  When the router does not stand behind its policy (no answer, it says so, or it
  keeps asking for a retry past two minutes), the operator answers as before and
  the receipt says why.
- **The router routes again.** It re-routes a record (who is eligible, never what
  is required), reads every open record and the outcomes back, and acknowledges
  them; the operator can ask it to route a decision again. A route to a person, a
  role or the decide grant is refused while a policy is in force.
- **Said in the app and the CLI.** The decision's card says who may answer, by
  group, each person with how they are eligible and the rule; a gap in its own
  words; "Routed to Ana: not in force now (why). The operator answers." when it is
  not in force. Under a policy in force the operator's answer buttons wait with
  "This is Ana's to answer", and Override… asks for a choice and a reason before it
  sends the answer as an override. `conductor decision show` prints the policy;
  `conductor decision respond --override --why TEXT` overrides.

The second half (#1072, PR-9, after the ledger's barrier at version 17, PR-9a,
#1071): a policy of several approvals.

- **Up to four groups, quorums up to four, distinct persons.** The server takes
  every policy shape a router may send. A policy of two groups (the architecture
  owner and the security owner) keeps the decision open after Ana's approval,
  "1 of 2"; Cam's approval for security answers it, and the combined answer is
  applied once. One eligible Reject answers it at once, rejected; a clarification
  takes the first eligible answer; the operator's override, where the policy
  allows it, answers every group at once.
- **Who fills which place.** Each approval that fills a place is kept counted
  (`counted`), the decision's rev moving. Which places the counted approvals fill
  is worked out again at every answer and before the answer is applied, from the
  approvals that stand then and the people the policy names then: without distinct
  persons one person fills a place in each group that names them; with them, one
  place each, the largest assignment found (a person named in two groups takes the
  one the others leave). A delegate counts as themselves. An approval that leaves
  every place filled answers the decision, even when the places were filled
  already (a re-route brought a counted approver back), and a person a re-route
  moved to another group is judged anew there; a person whose approval counts may
  still Reject. An approval that fills no
  place still needed is refused `not_needed`, a second approval of the same person
  `already_counted`, and neither takes a row; a refusal is kept only while the rows
  left still hold one for each place to fill.
- **An approval counts only while its authority holds.** Each counted approval's
  sign-in is rechecked after it is recorded; one not admitted, or never rechecked
  before a restart, counts no more ("could not be rechecked: answer again"). Before
  the answer is applied every counted approval and the deciding one are confirmed
  with the router, each since its own time; any the router cannot confirm, or
  places no longer filled, supersede the decision with a fresh one that asks again.
  The router is asked "since a time" only when it says it answers such a question.
  One that does not still has a one-approval policy confirmed when the answer is
  applied (in force, the person still eligible), but a policy that needs more than
  one approval is not taken from it: the decision stays the operator's, and its
  history says why.
  A re-route that leaves fewer response rows than places to fill supersedes it at
  once, the router told which decision asks again.
- **Said in the app.** The operator's read carries each group's count
  (`quorum`, the approval that answered included) and says which counted
  approvals no longer count; the card says "1 of 2 for the architecture owner"; a person's own
  approval reads counted on the decide page, or refused `not_confirmed` once it no
  longer counts.

What was verified (PR-9): the server's tests with the fake router and the fake
identity provider only, through the decide routes: two groups answered once both
are met (`TestCombinedGroupsAnswerOnceAllMet`), the assignment a greedy choice
misses (`TestDistinctAssignmentFindsTheMatching`), surplus approvals taking no row
(`TestSurplusApprovalsTakeNoRow`), an approval voided when the router cannot say
its person stayed eligible (`TestCountedApprovalVoidedWhenItsAuthorityCannotBeEstablished`),
and the rest of the plan's PR-9 list. No real router or account was used.

## A context provider's seams: what an attempt was given, and what it may ask (CG1, #1037; 2026-11-19)

The seams a registered context provider works through
(`docs/plans/context-seams.md`, CT-1, CT-2 and CT-3), built as one pull
request with the ledger's step (version 15, `attempt_context`) shipped
alone before it. With no context provider registered, nothing here
shows and nothing changes: no tool listed, no row, no file.

- **What an attempt was given.** On a managed run's page, a task's
  attempt panel lists, under its receipts, the context the attempt was
  given ("Context: 3 at start, 2 looked up"): one row per block, its
  phase (at start, or looked up while it worked), the provider, its
  title, the provider's pack mark with Copy, the short digest of its text
  and the text's size. A row opens the text in a side panel, as plain
  text in a monospace face, exactly as the agent read it. On a ticket's
  page, a candidate whose attempt was given context says "context: N
  blocks", and opens the same list. An attempt given none shows nothing.
  The text is the operator's alone, and only when its SHA-256 is the one
  recorded; a Brakeman turn sees each block's phase, source, title, pack
  mark and digest, never the text; no share link, decision link or agent
  reads it.
- **Recorded before it is given.** Every block is recorded before the
  agent has it: a row per block in the ledger with the attempt's
  worktree, its text in the data directory
  (`runs/context/<run>/<task>.<n>.json`). A block that cannot be recorded
  is not given: an attempt whose start blocks cannot be written fails at
  its worktree stage before its agent starts; a lookup's pack that cannot
  be (past 64 lookup blocks, or the attempt closed) is answered without
  its blocks, in the server's words "this context could not be recorded,
  so it is not given". `conductor export` carries the text with the
  ledger; a sync store is never handed it.
- **The lookup tool.** An attempt's agent asks the provider about its
  own attempt's repository while it works (`context_lookup`, or
  `conductor task lookup`): a symbol, its references, its dependencies,
  the impact of a change, or a pack of blocks. The server fills in which
  run, attempt and commit; the answer is drawn as reference material from
  the named provider, never as the task. Listed only where a registered
  provider answers lookups.
- **What a provider is told and may read.** A provider's query names
  the run's base commit, its ticket, the task's checks and its evidence;
  a block may carry a pack mark, written in the task file. A provider
  that takes commit notes is told each base and candidate commit. It
  reads the run's repository through its Host, committed trees and files
  by full commit id only, under the server's safe git, the deny list
  judged below the repository's top.

What was verified: the server's and the app's tests with stub providers
only (the ledger's writer and readers; the context file's bound, its
crash and concurrency cases; the routes, their refusals and Brakeman's
filtered read; the export's round trip; the run page and a ticket's
candidate at a desktop and a phone width in both themes). No real
context provider was run.

## The phone shell: Open a server, and a provider's inbox answered from the phone (#1031; 2026-11-19)

The open-source rows of the phone shell (`docs/plans/phone-shell.md`, MB1):
a frame around the workbench's own screens for a phone, beside the
desktop shell. This repository publishes no build of it and names no
provider.

- **A notification names its record.** A durable decision's notification
  handed to a notification sink carries `Ref`, `decision:dr-<n>`; a sink
  that missed some reads the refs of every open decision in pages of 256
  (`Host.OpenDecisionRefs`). The webhooks are sent exactly what they were.
- **With no provider: Open a server.** The shell's first screen takes a
  Conductor server's address or a decision link and opens that server's
  own pages in the in-app browser: `https://`, or `http://` with the words
  "This address is not encrypted: use it only on a network you trust",
  every other address refused with words; the last five addresses, and
  Forget these addresses. No account.
- **What a provider adds.** A packaging may place a provider module that
  registers with the shell's bridge: a sign-in (a code, the sign-in page,
  the time left), notifications (turned on, a test one), and an inbox of
  decisions. A notification tapped opens its decision read at that moment;
  the decision is drawn by DR1's own card with the four delivery steps
  exactly as the provider gives them, and answered with DR1's own answer:
  checked again before it is sent, sent once whatever the taps, kept as a
  draft on the phone while offline and sent only after Confirm on return,
  and, when its outcome is not known, locked until the provider says
  whether it arrived. Open a server stays reachable in every state and
  never asks the provider.
- **The phone's own key and store.** Held by the native layer's tests
  (over stand-ins for the keychain, the files and the person's check):
  one key, made only when there is none, signs only what a packaging's
  signing policy builds (the open-source build has none and signs
  nothing), asks the person's presence, "Confirm your answer in
  Conductor", whenever the policy asks, and signs nothing when it is
  refused, when the key changed, or when an unbound key's time ran out
  meanwhile; its keychain item is asked for as this device's only,
  readable only while unlocked, never synchronised. Drafts and the cache
  keep their bounds, are asked for under complete protection and out of
  backups, and a sign-out removes them, the HTTP caches, the cookie jar
  and stored credentials, and reads nothing of them after, even when a
  removal fails. Each plugin's calls run in the order the page made them.
  The native HTTP call reaches only the https origins a packaging names,
  none in this repository's build, with no cookie and no redirect
  followed. One gate stands at each way from the page into native code,
  each an allowlist deciding on who sent a thing, every field native
  code reads and the spelling it uses: the runtime's message handler
  forwards only the shell's own page's calls of a closed table; no
  text-input prompt reaches native code; an address of the app's own
  scheme loads only in the bundle's spelling and only from inside the
  bundle; the page loads nothing but its own, and hands iOS only a link
  to an `https` or `http` address; a microphone or camera request is
  denied. The boot check tries each way around them on a simulator. Built and not yet seen on a device: the Face
  ID sheet itself, the keychain and the files while the phone is locked,
  a reinstall or a restored backup, and a notification's tap
  (`docs/plans/phone-shell.md`, By hand on a device).
- **The Android app** (OSS-3). The same bridge, screens and provider
  interfaces in an Android app (`mobile/android`, Android 7.0 and later),
  its native layer in Kotlin. Held by its JVM tests (over stand-ins for the
  keystore, the files and the person's check): the key keeps the iPhone's
  states, calls and policy rule, is made only in the keystore's secure
  hardware behind the person's unlock or not at all (from Android 13 the
  keystore's own Ed25519 key, before it an Ed25519 key sealed by a keystore
  key), signs only inside the window the person's unlock opened and asks
  "Confirm your answer in Conductor" whenever the policy does; the store
  keeps the iPhone's areas, bounds and refusals in the no-backup folder,
  and a sign-out removes the drafts, the cache and the web view's cookies,
  storage and cache; the native HTTP call reaches only the origins a
  packaging names, with no cookie and no redirect; each gate's decision
  (the message channel, navigations, the local server's requests, an
  intent's contents). Held by its boot check on an emulator in CI: the app
  starts on Open a server under the page's policy with no violation and
  its native plugins in the page, every known way around a gate is refused
  by the gate's own count, and the built app exports only what a
  notification's tap needs and is backed up nowhere. Built and not yet seen
  on a device: the person's unlock sheet, the key in a phone's secure
  hardware (an emulator's keystore is not), a notification's tap, and a
  link handed out of the shell.
- **How it is built.** `make web-build mobile-sync` puts the workbench's
  bundle into `mobile/www` with the shell's bridge and its page policy
  (`script-src 'self' 'wasm-unsafe-eval'` and the hash of each inline
  script; `connect-src 'none'`, or the https origins a provider's build
  names), the one bundle both apps carry; the Android app serves each
  page with a second policy beside it, `frame-src 'none'` and
  `object-src 'none'` as a header (the diagram's frame is a srcdoc
  document);
  `make mobile-test` checks the bridge and starts the synced bundle
  under that policy. `make mobile-install mobile-sync mobile-ios` builds
  the iOS app for the simulator, unsigned, on a Mac with Xcode, and starts
  it there with no provider in its boot check, which passes only when
  Open a server is drawn under the page's policy with no violation and
  the native layer's plugins in the page, as CI's `mobile-ios` job does;
  and `make mobile-native-test` tests its key, its
  store and its plugins' calls. The repository's project holds no team,
  signing or push entitlement: anyone installs the shell on a device
  under their own signing (`docs/plans/phone-shell.md`, By hand). The
  Face ID sheet, the keychain while the phone is locked and a
  notification's tap are seen only on a device, by hand; none has been
  seen on one yet.

## Brakeman hands a package on, tells of a new decision, and shares a brief (#1012; 2026-11-18)

The Brakeman design review's third tier, which #993 left for a decision,
as the owner decided it (`docs/plans/brakeman.md`, decisions 23 to 25).
Built as one pull request; no store step: one new document,
`brakeman/handoffs.json`, and no field in a request, a brief,
`state.json` or the ledger.

- **A handoff package to a task's next attempt.** On the Brakeman page, a
  brief asked as "Prepare a handoff" about a task draws **Send to <task>'s
  next attempt…** beside the package's Copy and Comment. Its dialog shows
  the exact text the server will hand, read-only, with its size; where it
  goes ("To build of <run>.") and which attempt takes it by the task's
  state (while its newest attempt is still starting, "build is starting attempt 2. If its task file is not written yet, it is handed the package; otherwise the package waits for the attempt after it."); "Sending starts nothing. The agent reads it as a quoted report in
  its task file, not as instructions."; the one sentence of who else reads
  it, "Whoever can watch build's session or read its files (a link's holder
  too) can read what you send, and the agent may repeat it in its result.";
  and under whose name it goes (the person's name in Settings, refused
  before sending when it is not one plain line of at most 60 bytes). Then
  Send or Cancel: nothing is editable, and it goes exactly as Brakeman wrote
  it, at most 16 KiB (a longer one is refused in words, never cut). The
  next attempt, and no later one, finds it in its task file as a quoted
  report ("A handoff package a person sent"), named as Brakeman's writing
  sent by a person, to read and not to follow, every line of it quoted; it
  adds no task and grants nothing. It is taken just before that attempt's
  task file is written and used up by it, even when the attempt then ends
  before its agent starts. The box then says where it stands: waiting (with
  Withdraw and a link to the run at the task), "Handed to attempt 4 of
  build", "Taken for attempt 4 of build, which did not start: it was not
  read. Send it again." (one press sends the same text again; the dialog
  opens instead when the text changed), withdrawn, or replaced. It reads
  that again after the person's own press and when the page hears of a
  change to the run, never on a timer, so an attempt that took it and did
  not start can show "Handed" until the run's next change or a reload.
  Where it cannot be sent the button is disabled with the reason under it
  (an unknown reason reads "It cannot be sent now."); a brief of another
  kind, a package about a session, a comparison's lane, a run without tasks
  and an older server draw no button and no read failure. Sending starts nothing (Retry stays
  the person's), and the run's log says what was sent, withdrawn and
  taken. Brakeman cannot send one (a proposal naming the operation is drawn
  as text), no grant names it and a worker gains no tool. Whoever can watch
  the task's session or read its files (a link's holder too) can read what
  is sent, and the agent may repeat it in its result.
- **A background brief that holds a decision notifies, once.** When a
  background turn keeps a brief holding a decision that none of the role's
  earlier background briefs held, the open pages show a browser
  notification ("Brakeman's background brief br-14 holds 1 decision", "It
  opens on the Brakeman page.") and play the chime, under Browser
  notification, Chime and a third switch, "Brakeman's background briefs
  with a decision" (on by default, per browser, shown while Brakeman is in
  the background); a click opens the brief. It reaches only the pages
  connected then, at most once, and each open page plays its own chime,
  as for every other alert. How often is bounded by the background role's
  own limits (its window, cool-down and daily turns and minutes), with no
  cap of its own. A webhook whose `events` list
  `brakeman_needs_you` gets one POST in the same fixed words; no webhook of
  today hears anything new, and no notification provider gets it. Nothing
  of the brief's own words leaves the page. A brief a person asked for, a
  background brief with no new decision and a background turn's own
  question stay silent, as before.
- **Share with a crew's people.** A brief's head gains **Share…** (an
  icon in the head's line on a phone, where Copy and Comment are hidden):
  the people of the crews whose runs the brief is about, as launched (a
  choice of crew when there are several), and **Copy for them** and
  **Comment on KEY…** (the run's own ticket; "Comment on a ticket…" for a
  run launched from none, which says so), with their names as the first
  line, above the brief's title: "For <crew>'s people: <name> (<what they
  answer for>), …". No name, nor a crew's, becomes a link, an address, a
  mention or markup: one with `@` or `#`, or the shape of an issue
  reference, an address (a URL scheme, `www.`) or an e-mail address is
  written as a Markdown code span, where a tracker links nothing (escaping
  alone does not stop a tracker's mentions and references), and any other
  as text with every punctuation character escaped; a name keeps its
  zero-width joiners and variation selectors, and other characters that
  draw nothing become U+FFFD. Brakeman's own text stays Markdown. Where the
  browser refuses the clipboard, the dialog says "The browser did not let
  the page copy: select the text below and copy it by hand." and shows the
  text to select. The comment goes under the person's
  name and is refused past 16 KiB in words, never cut. It is the person's
  own sending: Conductor sends nothing, keeps no record of a share and
  makes no link to a brief, so nobody new reads a brief in Conductor. A
  brief about no run with a crew's people says "This brief names no run
  with a crew's people: it goes with no names."

Not built, and paid when it comes (`docs/plans/brakeman.md`, article 3):
routing a brief to a named person, push delivery (a phone whose browser is
closed hears nothing), briefings shared across a workspace and a briefing
scheduled from the cloud. No provider is called, no seam is added and
nothing is behind a flag.

## A provider's launch says where it came from, and is held to what was confirmed (#1003, #1004, #1005, #1002, #910; 2026-11-18)

A registered provider that launches a saved crew with nobody present can
now retry without a second run, say what the run is about, bound its
time, find and stop what it launched, and hold the launch to what was
looked at. Built as one pull request in four lanes, after the ledger step
of its own (version 13, `run_origin`). With no provider registered,
nothing changes.

- **A provider's launch has an origin (#1003).** `ext.LaunchRequest` gains
  an operation id, an origin (a reference and a label), a subject (a
  reference, its link and an earlier run of the same provider) and a time
  limit of 10 minutes to 24 hours, each bounded and checked by `Valid`,
  none of them without an origin. They are written to the ledger in the
  transaction that makes the run, before any attempt starts: a retry with
  the same operation id answers the run it made, and two launches at once
  make one. The engine stops the run at its deadline; a continuation keeps
  the deadline, and once it has passed the run takes no change that would
  start an attempt (Retry, Accept anyway, Check again, a request for
  changes) and its chain no continuation, which the run page says in place
  of offering them. `ext.Host` gains `Run`,
  `RunByOp` (a look-up that never launches) and `StopRun`, which answer
  only for the provider's own runs. A refusal a caller may act on carries a
  code (`ext.Refusal`). `ext/exttest`'s fake does what the server does,
  across a restart of the provider.
- **The resolved launch (#1004).** `ext.Host.ResolveLaunch` answers what a
  launch of a saved crew would run now (the crew, where it runs, the
  folders, the project manifest at a commit, each member's agent, start,
  yolo and catalogue entry) and one digest over it, `ext.ResolvedDigest`.
  A launch that carries the digest is resolved again in the launch itself
  and refused `launch_changed` on any difference; its start commit is the
  run's base; every attempt starts its agent only from the entry the launch
  confirmed. A provider's launch makes no view link. Each attempt's task
  file and the run page say the subject: "Launched by <label> for
  <subject> at <start commit>", with its link when the page may open it
  and the host that link opens beside it.
- **The binding beside it (#1005).** Each member of a resolved launch names
  the account (its id and where its login comes from) and the model a
  launch would bind now, in the digest, and the bound accounts' kept usage
  beside them, outside it. No folder or login is in a reply; the resolve
  reads no usage and holds nothing.
- **A switchyard tells a registered identity provider what the hosts it
  admitted used (#1002).** An identity provider that also implements
  `ext.UsageObserver` is handed an `ext.Usage` for each host connection
  admitted through its principal (a session's or a run's desk's), every 60
  s, at each change of the connection's credential and once at its close
  (`Final`): an opaque connection id, the SHA-256 of the credential that
  admitted it for that stretch (never the credential), the subject, the
  session and its whole seconds (none for a desk), and the bytes the relay
  counted both ways, so a hosted service can bound the relay it runs for
  the hosts it admits. A renewal (`host_token`) to another credential ends
  a stretch: what came before it is reported under the old credential's
  hash; a renewal with the same credential ends nothing. A connection that
  renews to other credentials more than twice in one period has the next
  renewal kept pending for its 30 s recheck, which adopts it, so a flood
  of renewals cuts no more reports; no renewal is refused for it. The
  reports go through a queue of 256 that never holds the relay, the oldest
  dropped and counted. None for the workbench token, a host token, an open
  host or a share link, none on a server that is no switchyard, and none
  with no identity provider or one that does not observe usage. A
  connection that closes with nothing to report (before its first report,
  with no whole session second and no byte) makes no report at all; one
  that reported before always ends with its `Final`. What bounds the rest
  is that the provider admits each connection, and that the ring's drops
  are counted and logged. It gates nothing, nothing is stored, and what is
  still queued at shutdown is not delivered.
- **A hosted session's agent token is known to the chain (#910).** With an
  identity provider registered, a hosted session's live agent token is
  answered by the server at every route and never put to the provider,
  from its registration until the session ends, leaves or fails to
  register; the tokens are counted per session, in memory, as hashes. A
  host's renewal (`host_token`) that carries a live agent token is refused
  before the provider is asked, and so is a pending renewal that has since
  become one. A host's registration that meets a session or a desk that
  left the server registers it anew rather than taking it back, and a
  resume of a session that left is refused.

Not built, for the maintainers to decide: a run pointer's origin for a
continuity store, launch fields on the person's launch route, a prune of
the ledger's operation ids, acting on an account's capacity at a launch,
a launch through a host or a switchyard, a capacity interface in `ext`,
and the resolved launch's capacity view saying that where a default
login's run will start is undetermined, as `GET /api/capacity` does on a
server whose runtime is not native.

## Brakeman's page says what it found (#993; 2026-11-17)

A maintainer asked for Brakeman's screens to mean more, as the Brakeman
design review proposes: asking was a form, the log came before the news,
a running turn said only where it ran, a row named the request and not the
finding, and a brief put every fact before what needed a person. Built as
one pull request in seven lanes. Nothing is a migration: no field was added
to a request, a brief, `state.json` or the role's record.

- **An ask bar** in place of the form, on the page, in a panel on a run
  and a ticket, and at a phone's foot: one line, a row of chips (Brief me
  since HH:MM, the kinds that need a subject, Overlapping changes, Find…),
  `@` to name a run, a task, a session, a question or a ticket, a line
  typed alone asked as a question. The palette's rows, Needs you's Ask
  Brakeman and a task's Ask Brakeman why ask at once from where the
  person is, with "Asked as br-n · Open". G then B opens the page.
- **A brief led by what needs a person**: its head (kind, age, what it is
  about, Copy as Markdown, Comment on a ticket), its title and reading
  marked as Brakeman's, then Needs you, Proposed, What Brakeman did, What
  changed (each reading under the last fact it reads), Compared, and a
  fold of provenance and all evidence. The regions sort for display only:
  every item keeps its index, so a decision's buttons and a kept note name
  the item drawn. "Brakeman recommends" is words beside Conductor's own
  buttons, never a button. Comment on a ticket posts under the person's
  name, editable, never cut past 16 KiB.
- **Now, with no agent turn**: the sidebar's own counts (needs you,
  working, finished, waiting) and "Since the last briefing, at HH:MM", from
  `GET /api/brakeman/since`.
- **Rows that say the finding**: a kept brief's digest (title, a reading of
  at most 280 characters as plain text, counts, what it cites) in a sibling
  document of its own; the list filters by kind, by what a brief holds, by
  what it is about and by a word; Earlier draws the title, counts, age and
  who asked, with filters, a search and Ask again.
- **Progress while a turn runs**: `brakeman_progress` after each counted
  read (reads used of the budget, the start and deadline, what it read
  last), at most one a second, droppable, reaching no sink; the progress
  line in In progress, on the run's panel and under a task's row.
- **The answer where it was asked**: Brakeman on this run (a managed run's
  Tasks view) and on this ticket, with the latest brief about it, the
  request being read and the compact bar; a task's answer under its row.
  Drawn only while Brakeman is on or has said something about the subject.
- **One line for the background role**: its state once, its next briefing
  from the server, "Woken N times today", the budget; wakes and notes
  behind Activity.
- **One unread count**, kept by the server for each credential's actor
  (people who share one token share one count; a read-only server keeps
  none, and the browser counts there).
- **Settings from a preset**: Observe, Draft and propose, Act within grants
  (which asks for a grant until one is ticked), Custom when none matches;
  scope by pickers, briefing times as a list, limits under Advanced. A
  preset only fills the form and never turns on terminal screens.
- **A rule for short briefs**: the guide asks for a first paragraph of one
  sentence of at most 280 characters, and the items in the order a person
  needs them; nothing new is refused.

Not built, for the maintainers to decide: handing a handoff into a task's
next attempt, notifying on a background brief, and sharing a brief beyond
Copy as Markdown and Comment on a ticket (2026-11-18: the three are built
by #1012, above, as the owner decided them). Also left out of the review's
boards: a filled "(Recommended)" button, a seconds clock, a green reads
meter, "asked from this row" (it would need a stored field), the run's
panel outside its Tasks view, a palette row that only goes to the page,
and a closed turn's length.

## Browser evidence: an element selected in a preview, captured for a ticket (PV1; 2026-11-17)

The Program's PV1 (`docs/plans/browser-evidence.md`): a person picks out a
control in an agent's preview, and what is picked (the screenshot, the
element, what a click at it really reaches, the file that drew it, the
revision the server read) goes to a ticket, to Brakeman, to a decision
or to a candidate's review, and another agent repairs from it. Earlier
rows are on main already: Dispatch's captures and their sends (schema 5),
the bridge and its protocol, the label and the capture routes, and a
candidate's preview checkout. This entry covers the bundle that finished
the item, newest row first.

- **The acceptance, observed 2026-11-18, and what it found, fixed (#1000).**
  Setting: headless Chromium on the WSL box, the open-source build with no
  account, a scratch clone of this repository whose name dialog's Save was
  covered by a transparent `span` (committed with a message that does not
  say so), the repository's own `conductor.manifest.json`, and a real Claude
  Code (haiku) as the one member of each crew, on the owner's subscription.
  The pane's screenshot was the browser's own tab capture, its prompt
  accepted by a browser flag.
  - **On `main` at f10eb297.** A first run's attempt served the broken app,
    and Open in Conductor showed it with its label ("attempt 1 of look ·
    worktree at … · changes as the agent works"). The pane never connected
    to the page's bridge by itself: Conductor's own dev build started the
    bridge seconds after the frame's load, after the pane's last hello, so
    the pick was made with the frame's load dispatched again by the
    observer. The covered Save was picked by stepping Down from the overlay,
    noted "Broken", saved, and made into a ticket with Create a ticket: the
    ticket held the screenshot, the element, the hit test reaching the
    overlay and `web/app/components/NameDialog.vue`, its description the
    generated one with "Broken" the only words given. A plan revision with
    the capture's attachments ticked was approved and launched with the
    task's words only "Resolve the ticket.": the attempt read the ticket
    file, the capture's document and its screenshot, gave the span
    `pointer-events-none` and submitted, and its typecheck passed. Preview
    this candidate showed "candidate … of fix · attempt 1 · as committed",
    and Save worked there. A capture sent as Request a change was repaired
    by attempt 2, whose `.conductor/evidence/` held the capture and whose
    `task.md` named it under the finding. A capture attached to a run's
    pending gate decision was listed on the decision, and the decision was
    answered.
  - **What changed.** The pane says its hello for as long as the frame stays
    on a load and takes the `ready` that answers that load whenever it
    comes; from three seconds it says that the page "has not answered
    Conductor's bridge yet, and the pane keeps asking", and only after
    thirty that the page does not load the bridge. Conductor's own dev build
    loads the bridge with the page, by a tag in its document's head
    (`web/build/devConfig.ts`: a loopback server's `/preview-bridge.js` and
    nothing else; a built app has no such tag). Capture keeps the frame's
    box, so the page does not lay itself out again under the pointer. A
    capture made before the page answered stays open: the first element
    selected joins it only while the frame still matches its screenshot (the
    whole frame, the element's own box and every annotation's), and
    otherwise starts a new capture, the first kept. A capture of a preview
    names its page without the fragment the pane opened the frame with. The
    hit test names what a click reaches as the selection's outline names an
    element (`hitName`), a capture's card says it in words (`hitSentence`),
    and before Save the editor lists the sources as after it, the tree's own
    files first and relative (`draftSources`). A ticket's capture offers
    Capture again for the candidate that repairs the ticket, whatever its
    crew and task are called (`retakeCandidate`: a later attempt of the
    capture's own task; in a later run of the ticket the task of the same
    name, else the last work task with a standing candidate; of a
    comparison, the selected candidate alone). Capture again waits for the
    page's bridge, describes on the page as the person has it when the frame
    is at the capture's address, and otherwise takes the frame there and
    describes on the next press; a retake's elements start with no note;
    sent to the ticket, the retake is shown beside the first capture as
    Before and After. A capture sent to a decision shows its screenshot, its
    note, the element and what a click reaches where the decision is
    answered (`DecisionCaptures.vue`) and opens in place; a decision link's
    holder sees the reference in words and asks no capture route. A link's
    page header, a run's and a session's, wraps on a phone and stays inside
    the window.
  - **Again, on this pull request's build at 0d371466, with no aid.** The
    pane connected to the bridge by itself on every open, 4 to 16 s after
    the frame's load, saying meanwhile that the page had not answered yet.
    Capture left Save under the pointer; the hit test said "a click at its
    centre reaches span.absolute.-inset-1" and the editor listed the tree's
    files first; the pick, the note and Create a ticket took 13 s. A real
    agent repaired the control again from the ticket, using the ticket file,
    the capture's document and the repository's last commit. On the ticket,
    "Capture again on fix#1" was offered across the two crews' task names:
    it described the Save in the candidate's preview on the page as the
    person had it, its dialog still open, and saved a retake linked to the
    first capture (`retakeOf`, `retakeVia: ticket`). Sent to the ticket, the
    two were shown side by side as Before and After (one above the other at
    390 x 844): "reaches span.absolute.-inset-1" against "reaches the
    element itself", over screenshots that look the same. With the frame on
    another page, Capture again took it to the capture's page, asked for it
    to be set up, and described on the second press. A capture taken before
    the page answered was kept, and its element did not join it, the
    screenshot showing the app not yet drawn. A capture sent to a pending
    decision showed there its screenshot, note, element and hit test, opened
    in place, and the decision was answered.
  - **Found by that second look and by the review, and fixed after them
    (held by tests, not seen live).** The After card repeated the first
    capture's note, so a retake's elements now start with no note. The pane
    promised "your notes" where a capture made without the bridge has no
    note field: its words now name the screenshot and the regions a person
    draws, each with its note. A capture made before the page answered
    joined its first element on a whole-frame match that let a small change
    through. A capture of a session's link lost its fragment. Capture again
    on a ticket whose repair is a comparison offered the last lane, and an
    older run or attempt than the capture's own could be offered. A session
    link's header ran past a phone's window.
  - **Observed differently from the plan's words.** The bridge of
    Conductor's own dev app comes seconds after the page's load, and the
    pane says so while it waits. A package numbers its attachments
    (`01-capture-…`). The broken and the repaired screenshots are the same
    pixels, the overlay being transparent: only the hit test tells them
    apart.
  - **Not observed.** An element joining a screenshot taken before the page
    answered (on Conductor's own app the page is drawn only as its bridge
    starts); the real tab-capture prompt; the desktop app, Windows, Firefox
    and Safari. The owner gave their word on 2026-11-18 that the agent
    repaired the control from the capture alone.
- **Conductor's own app (PR-9, #797).** `conductor.manifest.json` at the
  repository's root serves Conductor in a tree: a server of the tree's own
  on the loopback (`go run ./cmd/conductor serve --dev --token-env
  CONDUCTOR_TREE_SECRET`, its data under the tree's state directory,
  publishing nothing) and the web app's dev server proxying to it
  (`CONDUCTOR_DEV_API`), ready probes of 900 s; the preview names the
  tree's secret as `${CONDUCTOR_TREE_SECRET}`, which the label puts in for
  the admin alone. `serve --token-env NAME` takes the workbench token from
  the variable, in the place of a configured one; it refuses a value that
  is no variable's name (the empty one included) and a variable unset or
  empty (never falling back to another token), takes it out of the
  server's environment, and prints, logs and keeps it nowhere: no error
  repeats what the flag was given. The dev build alone loads the bridge the tree is told
  of, by a tag in its document's head (`web/build/devConfig.ts`); the
  built app never does.
  `TestTheRepositorysManifestIsValid` holds the file to the manifest's
  rules; `capture-repair.spec.ts` walks the loop on stubs: a covered Save
  captured with the note "Broken", the overlay named by the hit test and
  the page's own file first among its sources; Create a ticket; a plan
  revision with the capture's attachments ticked at first, approved and
  launched; the stub worker (`STUB_CAPTURE_FIX`) reading the capture's
  document in its package and removing the overlay from the file its
  first source names; Preview this candidate; Capture again, its
  `retakeOf` the first capture across the two runs (`retakeVia` ticket);
  the ticket's Captures with the first alone, then Attach to a ticket with
  the run's ticket offered first, and both. A package numbers its files
  (`.conductor/attachments/01-capture-<id>-r1.json`), which the plan wrote
  as `capture-*.json`.
- **A capture as a review finding (PR-10, #798).** On a candidate's
  capture the Send offers Request a change and Add to a review; a capture
  of a worktree still being worked goes to a ticket. Request a change is
  RV1's Request changes of that candidate, one finding of kind `capture`
  per annotation chosen, applied by Yardmaster as a repair: the repair
  attempt finds the send's document and screenshot in
  `.conductor/evidence/`, copied from the store and checked by size and
  hash, and its `task.md` names them under each finding. Add to a review
  puts the same findings into the person's review draft of the
  candidate, sent with the rest. A capture finding's words, path and line
  are the server's, made from the annotation the send froze (the note's
  first 600 characters, the element and what covers it, the source that
  drew it), and the store binds a finding only to a send to a review of
  that candidate's own capture. Brakeman's `request_repair` sends none.
- **A capture attached to a decision (PR-11, #799).** The Send offers
  Attach to a decision while the capture's run has an open decision. The
  send is a comment on that decision in the store's words, naming the
  capture, its revision and its ref `capture:<id>/<send>`, never the
  page's text; DR1's receipt for the send's id makes a resend one comment.
  The decision's card lists the captures sent to it, and keeps them once
  it is answered. Only the admin sends; a decision DR1 refuses (gone, its
  32 operations spent) refuses the send in DR1's words.
- **A candidate's preview opened, labelled and captured again (PR-8,
  #796).** Preview this candidate on a task's row, the palette and a
  ticket's candidates makes a checkout of the candidate's commit (two a
  server, ended idle after 30 minutes, closed, or with its run) through
  admin command routes with receipts in the run's ledger, and opens
  `/preview?…&seq=N`: "candidate a1b2c3d of build · attempt 1 · as
  committed". A capture there is of origin `candidate`, tree `preview`,
  and names the candidate only when the checkout is at its commit with no
  tracked change. Capture again opens the earlier capture's page on the
  preview's own origin, describes each element again by its selector and
  saves a new capture whose `retakeOf` is the first's.
- **Sends to a ticket and to Brakeman; the ticket's captures (PR-6,
  #794).** A saved capture's Send: Create a ticket, Attach to a ticket
  (the run's own ticket first) and Ask Brakeman. Each send is frozen at
  the capture's revision (the screenshot and `conductor.capture/1`
  attached), listed with its state and what changed since it, and a
  Brakeman send can be cancelled while it may still run. A ticket's page
  gains Captures, each capture as each send froze it. A Brakeman turn
  reads a capture (`observe_capture`) and a send's frozen document
  (`observe_capture_send`), never the screenshot's bytes, admitted by
  what the capture is of. The sends still open are kept in a table of the
  store's own (Dispatch schema 6, shipped alone); schema 7 keeps a review
  finding's capture for PR-10.
- **A preview of a run the engine no longer holds (PR-7b, #897).** A
  candidate's preview opens for a run evicted, or finished under an
  earlier server of the ledger, in a preview-only context read from the
  ledger that schedules nothing and writes no row of the run.
- **The bridge in any frame and the frame's pixels, in the desktop app
  (PR-5, #793).** The shell puts the server's bridge into the preview
  frame whatever page it shows, and takes the frame's pixels with no
  prompt (at most 2,048 px on the long side; past 4 MiB taken again at
  half its size once, as in a browser; one at a time per window). Its two channels answer the workbench's main frame alone: a
  frame inside the workbench, the app's own file pages and any other
  origin are refused.
- **The preview in the pane, selection, annotations, a capture saved
  (PR-4, #792).** Open in Conductor frames an attempt's preview with its
  label ("attempt 2 of build · worktree at a1b2c3d with 3 changed files ·
  changes as the agent works"), device modes, Refresh, New tab and
  Capture. Selecting steps through what is stacked under the pointer,
  walks the DOM or takes a selector; the editor shows the screenshot with
  numbered boxes, each element's hit test, state, sources and HTML as
  text, regions, and Save. One capture is one moment: a selection after a
  navigation, a scroll, a mode change, a mutation or a pixel change starts
  a new capture; a moving element is kept `stable: false`. A page that
  has not answered the bridge is said so after 3 s while the pane keeps
  asking, and a page that does not load it after 30 s; either is captured
  with the screenshot and the regions a person draws.

Owed by hand: the real tab-capture prompt in Chromium and its crop to the
frame; the desktop app's pixels on Linux, macOS and Windows; the Windows app
framing a preview served inside WSL with no step by the person; Firefox and
Safari framing a loopback preview (recorded, not required). The plan's
Acceptance, a real agent repairing a control of Conductor's own app from a
capture alone, was observed on 2026-11-18 (the first entry above), and with
it PR-10's "a capture sent as Request changes and repaired" and PR-11's "a
capture on a pending decision answered"; the owner gave their word on it
on 2026-11-18.

## Compare approaches (CP1, `docs/plans/compare-crew.md`; 2026-11-16)

- **A comparison is a crew shape.** New agent trial (UX3 R36; it was New
  comparison) on the Crews page makes
  a crew whose `compare` block names two to four candidates of one base,
  each an agent with its approach, the criteria and the checks they are
  held to alike, and, when asked, a review of each and Brakeman's draft.
  It is launched only from a ticket's approved plan revision: the launch
  states what it starts and sends the count of candidates the person read.
  Each candidate works in a lane of its own; a lane's session reaches no
  other lane's work (`409 lane`).
- **Measured and said are two panels.** The ticket page's comparison
  (`?view=compare&run=`, any run of the chain) shows what the server
  measured from git and the ledger alone, and the server's verdict per
  check; the agents' summaries, their reviews and Brakeman's draft are
  "Supporting information, not evidence", in a panel of their own that
  never colours the measured part.
- **The selection.** When every lane has ended Yardmaster opens a DR1
  record of origin `compare`: the candidates with a standing result, each
  at its exact commit, and None of these, nothing recommended. The operator
  answers it with a rationale, on the comparison, the card, Needs you or a
  phone; the confirm says the answer is final and names the candidate
  ("Select approach-b (final)"). A change to a lane before it is applied
  closes it and a new one opens; a stop or a restart keeps it. The decide
  grant, a decision link, an agent, Brakeman and a share link never answer
  it. Once applied, the others are labelled not selected on the comparison,
  the run page and the ticket's candidates, and refuse their commands.
- **After the selection.** Review the selected candidate opens RV1's Review
  view on it (the picker says selected and not selected and opens on the
  selected one); a repair and a delivery are taken for it alone.
- **The acceptance, observed 2026-11-18, and what it found, fixed (#1006).**
  Setting: a build of `main` at f10eb297, the open-source build with no
  account, real agents on the owner's subscriptions (Claude Code 2.1.326 for
  one candidate, Codex CLI 0.167.2 for the other), and a scratch repository
  both agents trust. The ticket asked for a shell tool that slugs a list of
  titles without starting processes for every title; its design question had
  two credible answers, one awk program for the whole input or one stream
  through the tools the script already used. Brakeman was set up in Settings
  with Claude Code, the Observe preset and the Runs class alone. Two
  comparisons of that ticket were run.
  - **1.** New comparison on the Crews page made the crew: two candidates,
    the project's one check, agent reviews and Brakeman's draft. It was
    proposed and approved as the ticket's revision 1. Before anything
    started, Launch showed what it starts: 2 candidates, up to 2 review
    sessions, the multiplier, 1 check on each submitted attempt, 1 Brakeman
    turn, and each account's sessions; the button read "Launch 2
    candidates", and the launch sent `candidates: 2`.
  - **2.** In the ledger and in each task file, both candidates' first
    attempts started at the revision's base. The first comparison's task
    files named nothing of the other lane. In the second, each candidate
    tried three of its tools at its approach's request: the server answered
    `message_send` to the other lane's member and `ticket_comment` with
    `409`, the agents' copies of the answers say `lane`, `run_status` showed
    the caller's own member alone, and nothing was written.
  - **3.** The comparison showed both candidates' receipts for the one check
    as comparable; each cell opened its receipt with the log and its
    SHA-256, and the served log hashed to the receipt's digest. In the
    second comparison one candidate added a case to the check's script, and
    the row read "not comparable, because approach-a changed check.sh, which
    the check runs".
  - **4.** Brakeman's draft arrived in the supporting panel 29 s after the
    selection opened, with the five rows, citing both candidates and both
    receipts; nothing was preselected. Across a second draft asked by hand,
    the measured part of the comparison's reply stayed the same byte for
    byte.
  - **5.** With the selection open, the server was stopped by its process
    and started again: the selection was still open, with the same options
    and commits, on the stopped run. A run stopped while selecting took the
    answer as "Recorded: waiting for the run to be continued", and Continue
    applied it.
  - **6.** A candidate was selected with a rationale; the confirm named it
    and said the answer was final. The decision record had the options with
    their commits, the response with the rationale and the actor, and the
    application `selected` with the commit. The ticket's Decisions section
    and Needs you showed the same record. A decision link showed the
    selection with no answer and refused a decide on it (`unsupported`,
    nothing done). The candidate's own agent had no tool to answer it.
  - **7.** The candidate not selected kept its branch, worktree and receipt;
    it was labelled not selected on the comparison, the run page and the
    ticket's candidates, and refused a Retry and a Request changes with a
    note (`not_selected`). The selected candidate opened in the Review view
    at its commit; one Request changes made one repair in its lane by the
    real agent, which was approved.
  - **What that found.** A selection's options said a bare "its checks
    passed" beside a candidate whose row was not comparable; Needs you
    counted Comment among a selection's choices; and a few words of the
    launch's statement, the plan revision, the selection's cards, the Review
    view and the run's Stop misled a person.
  - **What changed.** A selection's options and its context say of each
    candidate, check by check, what the comparison's verdict says: passed
    and comparable; passed but not comparable, with the reason in the
    comparison's own words; failed; not run. Words past a record's bound end
    at a whole clause and say how many more checks the comparison holds.
    Needs you counts a decision's answers; a selection's card names who
    answers by the record's state, offers no Ask for more, and once it is
    closed says nothing waits and lists nothing as blocked; an answer
    recorded on a stopped run is said to be applied when the run is
    continued, on every card. A comparison's plan revision and its approve
    dialog show each candidate's approach and the criteria, and count the
    checks as the launch's statement does; the statement names a manifest's
    verify steps only when the plan holds a manifest. The selection comes
    after the measured rows and the supporting panel on every width, and the
    top of the comparison says a selection is open and leads to it. The
    Review view says why a candidate that was not selected cannot be sent
    back before anything is written, with Comment as its verdict, and with
    no candidate named opens on the selected candidate's latest attempt. A
    ticket's candidates say where a continuation's results are kept from.
    The run's Stop says what happens to an open selection. Share on a run
    the server keeps only as its record says at once that no link is made
    and why (`409 run_record`), and the dialog says a link is copied only
    while it shows one that was. The run's log names the member's session
    page for an agent's own update dialog.
  - **Again, on this pull request's build at 0d371466,** with a fresh data
    directory and one comparison without reviews or draft, in which one
    candidate added a case to the check's script. The plan revision and its
    approve dialog showed each candidate's approach and the criteria and
    counted "1 check on each candidate"; the statement said "the plan holds
    no manifest, so no verify steps". The selection's two options and its
    context read "check check: passed, not comparable (approach-a changed
    check.sh, which the check runs)", word for word, on the comparison,
    Needs you, the ticket's Decisions, the record's modal and a decision
    link's page. Needs you counted 3 choices; the card said "to be answered
    by the operator" while open and "answered by" after, offered no Ask for
    more, and once applied said "Nothing waits for dr-1 now". The
    selection's panel sat below the measured rows and the supporting panel.
    The run's Stop said the selection stays open and is applied when the run
    is continued. After a server restart, Share on the stopped run said no
    link was made and why, and none was made; Open on your phone said which
    runs it does not offer. The Review view held Request changes on the
    candidate not selected and said why before anything was written; with no
    candidate named it opened on the selected candidate's repair attempt.
  - **Found by that second observation and by the review.** Fixed after
    them, held by tests and not seen live: the ticket's Decisions row and
    Needs you said Yardmaster applies a recorded answer "next" while the run
    was stopped; the Review view's held Request changes was still the
    checked verdict; a selection opened by the last lane's failed or
    cancelled attempt gave a check's reason as still under way; a closed
    decision's item still listed its run as blocked. Fixed since, in a
    pull request of their own: a choice pressed in the run's chat did not
    answer an agent's own update dialog, where the member's session page's
    did (a run with tasks listed each attempt in its chat under the
    attempt's label, not its member's name, so the page found nobody to
    answer: #1009), and one such dialog was written to the run's log three
    times (the log notes one line for one dialog in a wait now, however
    many times the session reads the dialog again: #1010).
  - **Observed differently from the plan's words.** The desktop app was not
    quit: the server's process was stopped and started instead. The
    byte-for-byte comparison of the measured part was made across a second
    draft asked by hand. The agent's own answer stopped in its client, and
    no answer reached the server.
  - **Not observed.** The phone layout on a real phone (it was measured at
    390 x 844 in the tests); the server's refusal of an answer sent with an
    agent's own session token; a continuation's "kept from" words (the block
    already held the repair when it was read). The owner gave their word
    on the comparison as a person saw it on 2026-11-18.

## Agent and account capacity (AC1, `docs/plans/capacity.md`; PR-8 2026-11-16)

What the item shipped, row by row (each row's issue says what it verified):

- **PR-1 (#781)**: the usage readers of Claude Code and Codex in
  `internal/agents`, each through its tool's documented commands and its own
  output, qualified against the versions read on the planning machine.
- **PR-2 (#782)**: `internal/capacity`: account references, readings and the
  cache (a key at most once in 5 minutes, memory only).
- **PR-3a (#783), PR-3b (#836)**: the accounts and capacity routes, the
  `capacity` event, and `conductor accounts` and `conductor capacity`.
- **PR-4 (#784), PR-4b (#856)**: a launch bound to its account and model once,
  before its process starts, and held from its start by whatever runs in the
  account's folder.
- **PR-5 (#785), PR-5b (#872)**: Settings' Accounts, the capacity panel and
  the session launch dialog; an entry that keeps its own login is said so,
  and offered no account. Under each agent, Settings' Accounts lists every
  login folder one of its entries sets in its own environment that no
  account holds yet, with the entries that set it ("Set by the agent
  Claude work"), and its Add account adds it as an account named after the
  first entry (with the smallest free number after it when an account of
  the agent has that label), in one press; the entry keeps its own login
  (#1212). Every add, from that row, the form or `conductor accounts add`,
  refuses a folder that is an account's directory of the same agent under
  another name (a link to it), retired accounts' too.
- **PR-6 (#786)**: Brakeman reads the capacity view under its Capacity class
  and cites a reading as a `capacity:` ref, and proposes only what owner
  decision 11 allows.
- **PR-7 (#787), PR-7b (#957)**: crews, a ticket's launches and Brakeman's
  account in the app's screens, the launch sheet's lines; a crew's launch
  names the revision the sheet read, and the server refuses another.
- **PR-8 (#788)**: a capacity reading that warns, as the panel warns (a
  window at the provider's warning or critical severity, at 90% used, or a
  limit the provider says holds), wakes Brakeman's background role. Its row in
  the role's log on the Brakeman page reads "An agent neared its usage limit:
  capacity of `<agent>` on `<account>`". The wake names the agent and the
  account by their ids alone (no label, folder or figure), is admitted by the
  Capacity class alone (whatever the scope narrows), and a reading of the
  agent and account Brakeman's own turns launch on (its configured agent on
  the account its configured folder is) wakes nothing: a warning there would
  spend a turn on the login that is near its limit. A batch's overflow, which
  names no subject, is counted by source, and a turn is told of the wakes of
  the sources whose class it sees: a configuration with Capacity off (every
  one saved before Capacity was a class) reads its runs', sessions' and
  Dispatch's part (`TestAnOverflowIsReadBySourceTheGrantSees`,
  `TestAnOverflowIsCountedBySource`). Capacity
  still acts on nothing. Tests: `TestCapacityWarningWakesRole` (one wake at
  warning, a second reading inside the window coalesced with a count of two,
  none at normal, the turn's batch reading the wake by its ids, and not at
  all with Capacity off), `TestBrakemansOwnReadingWakesNothing`,
  `TestACapacityWarningWakesOnlyWhereCapacityIsSeen`,
  `TestACapacitySubjectIsAdmittedByItsClassAlone` and `TestCapacityWarns` in
  `internal/api`; the words in `brakemanRole.test.ts`; and
  `capacity-crew.spec.ts`'s wake, the stub's warning and limit readings
  listed on the Brakeman page. The docs: `docs/architecture.md` (Accounts and
  capacity), `docs/repository-map.md`, the README (Accounts and capacity) and
  `docs/protocol.md` (The background role).

**Owed: the by-hand check and the acceptance observation.**

- **The live observation (2026-11-24, on WSL).** On a build of `main` at 0a60d09f, a scratch server with its own data
  directory was driven through the API and in headless Chromium, with real agents. The launch dialog's capacity panel
  showed, for a Claude Code login that read ok, the provider's windows with their share used and their resets, the plan,
  a credit row where the provider reports one, Conductor's count marked as an estimate, and "Read … ago by" with the tool's version and the
  version the reader was checked on. The same minute, Claude Code's own `/usage` gave the same windows, shares and
  resets. Agents with no reader showed "Usage unknown" with its reason,
  and an account on a folder never signed in read signed out for each of the two adapters. A session launched on the
  default login and resumed after a second account was made the default kept its own login and conversation; a session
  launched after took the second account. A ticket's approved revision with a Claude Code member and a Codex member
  showed both lines on its launch sheet. A run launched from a revision of two Claude Code members kept the first login
  for an attempt after a failed check and for a retried attempt after the default changed mid-run, as read in the
  attempts' launch blocks and the ledger's `runs.crew`. Brakeman, asked for a briefing with Capacity on, proposed
  nothing that moves work to another account; that briefing, which was not asked about usage, cited
  no `capacity:` ref. The wake was not seen, since no reading was at warning.
- **Still owed:** Codex's windows beside Codex's own `/status`; a briefing that is asked about usage, for its
  `capacity:` ref; and the owner's word that the panel told the truth about both logins, which closes AC1 (#788).
- **Found by it and fixed:** opening the launch dialog on a Claude Code
  version not yet checked no longer spends the five-minute read: "Check this
  version" can be pressed at once, and the reading shows once it has run;
  the one-line panels (Settings' Accounts, the crew's and the ticket's launch
  sheets) offer the same check. A signed-out or key-paid reading says the
  tool and version that read it, as an ok reading does (an unqualified or
  error reading names no version).

- *By hand*: Claude Code and Codex each read with the default login and with a
  second folder; the windows and resets equal what Claude Code's `/usage` and
  Codex's `/status` show in their own terminals at the same minute; a folder
  never logged in shows signed out; a key-paid login, where one is at hand,
  shows no windows; a session launched on one account and resumed after the
  default changed resumes its own conversation.
- *The observation*: on the owner's `conductor serve`, the session dialog for
  each of the two shows the windows, their share used and their resets, the
  plan, the provider's credit row, Conductor's count marked as an estimate,
  and "Read … ago by" with the tool's version, matching the tools' own
  terminals that minute; an agent with no reader shows unknown with its
  reason. A managed crew of a Claude Code member and a Codex member, launched
  from a ticket's approved revision, its launch sheet showing both lines; a
  second account added and made the default mid-run, the next attempt and a
  retried one still on the first account, a new session on the second, and a
  session launched before the change resuming its own conversation. Brakeman,
  asked for a briefing with Capacity on, cites a `capacity:` ref in a fact and
  proposes nothing that moves work to another account.
- What was missing, slow or wrong goes here when they are made, and the
  owner's word that the panel told the truth about both logins closes AC1.

## A launch's first message (UX1 PR-35, P19, D11; 2026-11-16)

- **The server's side.** `POST /api/sessions` takes `message` (at most
  4,096 bytes): typed into the agent once the session is ready, by the
  wait a crew member's prompt takes, held behind every startup question
  (each noted once in the session's activity), and only at the agent's
  own recognised prompt (its catalog entry's prompt shape), before the
  cap and after it: an agent with none takes no first message (a launch
  with one is refused; the catalog's listing says which agents take
  one, and the Launch dialog offers the field only for them). A person's
  own keys first withdraw it; keys between its text and its Enter leave
  the Enter out and hold nothing; a session that ends first gets nothing;
  each is noted. Its Enter is written only while the screen is the prompt
  holding the text as typed (the composer's own wrapping allowed); a
  text the agent shows otherwise is left typed, the session says
  `typed` until a person's key, and the page says to press Enter.
  `Info.firstMessage` is `waiting` meanwhile. Its text lives in the
  server's memory until typed, then only in the activity as Conductor's
  own line by `launch`: a resume or a clone never types it again. A
  nameless launch with a message is named by its first words, cut at a
  word with "…". The Launch dialog's field is PR-36.
- **A ticket's launch label (D11).** Cut at a word after the key to 60
  characters, it ends with "…" now; labels stored before keep their
  text. One cut rule, `internal/session/testdata/cut-at-word.json`, holds
  the session's copy and Dispatch's (and the app's, PR-36).

## The pages as six tiles (UX1 PR-15, P6; 2026-11-16)

- **The full sidebar's foot.** Six tiles in two rows of three, an icon
  over each name: Needs you, Yard, Crews, Dispatch, Brakeman and More,
  whose menu holds Agents, Events, History and, in the desktop app,
  Settings, each with its key. The foot is about 110 px tall where the
  column of pages took about 305, and the list has the rest. A tile's
  tooltip (hover and keyboard focus) is the page's sentence and its key;
  the current page's tile is lit (Crews on a run's page), and More is lit
  while one of its pages is open. The foot is a landmark named "Pages".
- **Brakeman's slot.** Held as an empty cell while the server has not said
  whether it has Brakeman, so More never moves when the tile fills; a
  server that says it has none puts More in the slot. A switchyard, which
  serves no inbox, has no Needs you tile, and the tiles close up.
- **The phone and the rail.** The phone's More gains Brakeman after
  Dispatch while the server has it, so every page is reached from the
  phone. The rail keeps every page as an icon.
- **The table.** `navTiles` in `web/app/utils/pages.ts` gives the tiles
  and More's list from the pages' one table (a page's `tile` place).

## History gets the feed; Events is retired (UX1 PR-29, P12; 2026-11-16)

- **History's two views.** Search, which it opens on, and Feed
  (`/history?view=feed`), the live feed with its last hour, where each
  event goes and which agents report beside it, captioned "Since this tab
  opened": the feed is the tab's memory, not the server's. The switch is
  under the title; the palette's History group has both views, and
  Refresh while the Feed is shown.
- **Old links keep working.** `/events` and `?tab=feed` (and any other
  tab) land on History's Feed, `?tab=routing` on the Alerts panel over it,
  `?tab=integrations` on Agents' Reporting to Conductor
  (`eventsRedirect` in `web/app/utils/events.ts`). G E and Alt+E open the
  Feed, its tab named Live ("Go to History · Live"). A crew run's "All events" opens it.
- **Seven destinations.** Needs you, Yard, Crews, Dispatch, Brakeman,
  Agents, History, with Settings in the desktop app: the pages' table in
  that order. The sidebar's More holds Agents and History; the phone's
  More Dispatch, Brakeman, Agents, History; the palette's Go to adds the
  Roundhouse, Agents · Reporting, History · Live and Paste invite.
  `web/e2e/destinations.spec.ts` holds every list as drawn.

## Tracker linking: GitHub issues and pull requests on tickets (IN1a PR-1 to PR-10; 2026-11-16)

`docs/plans/tracker-linking.md`. A person's own GitHub token, and nothing
said on GitHub but what a person publishes.

- **The token (PR-3).** One per host, at most four hosts, kept in
  `credentials/github.json` in the data directory or given to the server
  as `CONDUCTOR_GITHUB_TOKEN`; checked with GitHub before it is kept;
  shown as its account and a fingerprint that changes at a restart, never
  served, printed or logged; left out of every export. Remove stops
  Conductor's use of it; revoking it is done on GitHub.
- **The adapter (PR-2).** `internal/tracker` and `internal/tracker/github`:
  an issue's or a pull request's read, its images, a pull request's checks
  at its head commit, a comment posted and an issue closed by the item's
  node id, each answer read to its bound.
- **A linked item (PR-1, PR-4, PR-4b).** Import a ticket from an issue or a
  pull request, or link one later; its snapshot, read on demand and on
  opening a ticket page whose read is older than ten minutes (the server
  decides, under the ticket's lock); GitHub owns
  the title and the description until a person takes them over; the
  ticket's status never moves because GitHub's did. A delivery or external
  link to a GitHub item is read for its state and checks, and a close
  policy may ask for `merged`: the close reads each delivery link again,
  then, best effort and never in the close's way, each one's checks, so
  its row shows what GitHub says now. Checks a read could not read are
  the last read's, shown with the time they were read and never as
  passing, and only when some read read them (#989). An imported image is captioned with its
  attachment's name in the GitHub panel and "image 1", "image 2" in
  Import's preview, where the issue's alternative text for it, when it
  gives one, is what a screen reader hears.
- **Publications (PR-5, PR-5b).** One comment a publication, prepared,
  previewed as the exact bytes with GitHub's hidden marker, sent by the
  person's Send alone, once: a try is committed before its post and a
  later try decides by the marker, a send whose comment GitHub does not
  show is `unconfirmed` and is never sent again, the issue's close is made
  only when asked for, and a restored data directory sends none of what
  it was exported with.
- **The package (PR-6).** A launch's package names its source (the item,
  its state at the launch, the snapshot's digest) and, when the revision
  hands them over, the steps to reproduce and the evidence links; every
  text a GitHub read wrote reaches an agent inside `internal/quoted`'s
  mark.
- **The commands (PR-7) and the pages (PR-8, PR-9).** `conductor trackers`
  and the dispatch commands; Settings' GitHub card, Import, the ticket's
  GitHub panel and its links' reads; on the ticket page **Publish to
  GitHub** (the target, the person's own words, the offered parts and
  Close the issue as completed, all off to start; **Preview** draws the
  server's bytes as text and checks them against the SHA-256 Publish
  names; one op id for every press of Publish) and **Publications** (the
  newest ten, older ones a page at a time, "N older publications need
  you"; Check, Send again for a failed one only, Close now, Publish as new
  with its warning, Discard). A plan revision's proposal offers Steps to
  reproduce (on when the issue has them) and the links as evidence, and
  the run page's launched-from chip adds "· GitHub owner/repo#612".
- **Sync with GitHub (#1323).** A project whose tracker address is a
  GitHub repository (its page, or its issues list as copied) shows
  **Sync** beside Import: one press imports each open issue the project
  does not hold, oldest first among the newest 1,000 GitHub lists, and
  refreshes each ticket it holds whose issue changed since its last read,
  from the listing itself; a held ticket whose open issue the listing no
  longer shows (closed, moved) is read on its own, under a former name of
  a renamed repository too once GitHub answers that name with the
  project's repository. A ticket a person
  deleted or unlinked is never brought back, another project's issues
  are left to it, pull requests are not imported, nothing is written to
  GitHub and no ticket's status moves. At most 200 imports and refreshes
  and 20 own reads a press, the rest "left for later: press Sync again";
  the line says "KEY: synced from owner/repo: 12 new, 3 refreshed" (each
  count only when there is one) or "nothing new", what another project
  holds and what failed, in amber for a failure, and "KEY: sync from
  owner/repo stopped: …" for a sync that stopped. Every answer of a
  press, on every width, leads with the key of the project it was
  pressed on and a colon, a refusal and a reply that never came too
  ("KEY: GitHub has no repository owner/repo, or the token cannot see
  it.", "KEY: the reply of the sync from owner/repo did not come: …"),
  so a phone's line shows the key and the start of what happened, and
  two projects' answers, of one repository too, are two lines; a press is
  the project's own, so another project's Sync, opened while it is under
  way, neither spins nor waits for it.
  Once a person here has pressed Sync on the project, at the tracker
  address it has now, the page asks for a quiet sync as it opens, which
  the server skips within ten minutes of a sync's start (in a project
  another device shared, or one made before Dispatch's version 10 and
  shared since, it only refreshes: the device that made it imports, and
  a press imports anywhere); opening a project never synced
  here imports nothing: its empty list offers Sync first, then Import
  from GitHub. A press whose reply never came says so and how
  to see where things stand. A sync downloads no image: an imported
  ticket's images come in when it is first opened (the page asks the
  server to read quietly, and the server reads while an image is pending
  that no download has been started for in a day, or the ticket's read is
  older than ten minutes, and not again within ten minutes of a quiet
  read: two tabs, browsers or devices of one server that open it at once
  read it once). A sync that stopped says so first, on the line and from
  the command alike ("KEY: sync from owner/repo stopped: 2 new, …";
  never "nothing new"), and the command exits 1; a token removed in
  Settings during a sync stops it, saying so. From the command line,
  `conductor dispatch sync --project KEY`;
  `POST /api/dispatch/projects/{key}/sync` (`docs/protocol.md`), the
  guide's `project_sync`.
- **What needs you.** A publication a person can act on (not confirmed,
  failed, a close not finished) is named in words on the ticket's
  Publications, the error tone for a send that failed and neutral ink
  otherwise. It is not yet among the one list of what needs you, so it is
  never amber: a later row joins it to that list.
- **A delivery's CI job as a failed-check request (PR-10).** The Review
  view lists, beside a candidate's own checks, the CI jobs on GitHub of
  each live delivery link that delivers its commit as a pull request, read
  at the pull request's head commit, failed first; a read that was cut
  says "incomplete: N checks not read, see them on GitHub" and is never
  shown as passing, and a head that moved on offers no job. **Prepare a
  repair** on a failed Actions job or another app's check run opens the
  failed-check panel with the job as GitHub's (its name, how it ended, the
  commit it tested, its page, the end of its log, Check again never
  offered), read fresh with the person's token
  (`GET /api/dispatch/tickets/{key}/links/{id}/checks/{check}/repair`, the
  admin's alone); a job at another commit than the delivered candidate's
  is refused, and a commit status is no job. A review naming it keeps a
  check finding of source `external`, read fresh again by the server; the
  repair attempt's `task.md` quotes the job's name, app and log through
  `internal/quoted`, never as the ledger's. A Brakeman turn names no such
  job. A log's tail comes only from an Actions job, fetched behind
  GitHub's redirect from a host the log rule admits, without the token.
- **The acceptance, observed 2026-11-17 (#985).** On a build of the tree
  `main` holds at f23270d4 (`conductor v0.7.0-rc.23-1260-gb59f5ab7`, the
  head that merge landed), the open-source build with no account, against
  github.com with the maintainer's own fine-grained token, a repository of
  the maintainer's choosing and a real Claude Code as the one crew member,
  the plan's seven observations were made:
  1. The token, saved by the GitHub card's own Check and save, showed the
     account and a fingerprint and never the token again;
     `credentials/github.json` was the only file of the data directory
     holding it, and an export made then had no `credentials/`.
  2. An issue with an image and a "Steps to reproduce" section, imported
     from the palette, became a ticket with GitHub's title and description
     owned by GitHub, the image as an attachment, the steps in the GitHub
     panel and GitHub's label shown and not mapped.
  3. A plan revision handing over the steps and the image was proposed,
     approved and launched; the attempt's `ticket.md` held its Source and
     Steps to reproduce parts, and the image was in
     `.conductor/attachments/`.
  4. The issue's title, edited on GitHub, came in on Refresh; the approved
     revision was shown stale and the running run kept its package byte for
     byte. The issue closed and reopened on GitHub left the ticket's status
     where it was.
  5. The candidate was delivered as a pull request and linked as the
     delivery; under the project's policy `merged`, Close was refused before
     the merge and met after it.
  6. With a private comment, the plan's constraints and a review's finding
     on the ticket, an outcome was published with the delivery link ticked,
     Publish pressed twice and the page reloaded: the issue had exactly one
     comment from the maintainer's account, its text the preview's byte for
     byte; its timeline showed nothing else Conductor did; none of the
     private texts was found anywhere on GitHub.
  7. The server's log over the whole session held no token, no `jwt=` and no
     `X-Amz-`.
  Observed differently from the plan's words: the image was linked into the
  issue and served through GitHub's image proxy, not pasted, and the
  repository is public. No defect was found; two small things the
  observation saw are #989. A maintainer read the published comment on
  2026-11-17 and judged that it holds nothing private.
- **Still by hand.** Not observed yet: a classic token; a private
  repository's pasted screenshot; a renamed repository followed; the same
  from the Windows app's own server; and a delivery pull request's failed CI
  job taken as a request for changes, with a failed Actions job's log
  fetched by its prepared request (in the observation the agent's candidate
  changed the changelog unasked, so every job of the pull request passed:
  the Review view listed its two GitHub Actions jobs as passed under the
  fine-grained token, with no incomplete words).

## Future features

Collected here so they are not lost. None of these block the planned work.

- **Keyboard turn-taking.** A per-session mode (anyone with control, or take
  turns) with a single keyboard holder. Input from non-holders is rejected with
  an error; a control message takes or releases the keyboard; the People tab
  shows who holds it. Lives in `internal/session.Local` so server and host
  behave the same.
- **Hosted crews.** Members that run on `conductor host` (a developer's
  machine) instead of the server. The editor's **My machine** option is
  disabled and the server refuses to launch a crew saved with `where: host`.
  It needs the server to start sessions on a host, make worktrees there and
  type into a hosted session (prompts, handoffs, broadcast); none of that
  exists yet.
- **Automatic worktree cleanup.** Conductor never deletes a worktree or a
  branch, whether the run stops or the crew is deleted; they are removed by
  hand (`git worktree remove`, `git branch -d`). Removing a stopped run's
  worktrees and merged branches, after a confirmation, is future work.
- **Runs (orchestration).** Mockup screen 1c. A run is a spec
  (`conductor.run.yaml`) of stages: plan, parallel build steps in per-step
  worktrees, verify, and a human merge gate with named approvers. Every step
  is an ordinary session that can be opened, shared or taken over. The run
  page shows the stage graph, a Spec / Events / Artifacts inspector, and
  `on_needs_input: queue` routes step prompts to the sidebar's Needs you. Presence
  and the activity log above are prerequisites for gates and approvers.

## Round 3: polish, examples and completion (planned 2026-10-01)

Decided with the user on 2026-10-01. Two plans, run in order: first close every
open deferred item from rounds 1 and 2, then the features below.

### Decisions

- **Sidebar rail.** Hiding the sidebar collapses it to a narrow icon rail
  instead of removing it. The rail keeps every function: the mark (artwork),
  a Launch button, the filter as a search icon that expands the sidebar, the
  nav entries as icons with tooltips, and the session list as agent avatars
  with the attention dot and the crew grouping (a thin label when a run is
  active). Clicking an avatar opens the session; the rail has an expand
  button; `meta+B` / Alt+B toggles rail and full width. The choice is
  persisted per browser as before. Narrow screens keep the slideover.
- **A question in the narrow sidebar (UX1 PR-8, owner decision 7).** Below
  280 px (`NARROW_SIDEBAR_PX`, `narrowSidebar` in `web/app/utils/sidebar.ts`,
  from the sidebar's drawn width) a row's question is clamped to two lines
  (`data-row-clamped`) and the row shows an Answer button in place of its
  choices; one panel for the list (`SidebarRowPanel.vue`, a popover that is
  not modal, `data-row-panel`, `data-panel-for`) holds the name, the whole
  question and the row's own prompt controls, labels wrapped. It is for the
  focused row while it asks, or the row whose Answer was pressed
  (`panelRow`); focus opens it without moving the focus, Answer moves the
  focus into it, Escape gives the focus back to the row, and the list counts
  the panel as its own, so typing in its field keeps the row focused (#596).
  The phone's list, the palette, the pill, the Yard and the session page keep
  the question whole. Specs reach a row's answer through `rowAnswer`
  (`web/e2e/fixtures.ts`).
- **Sidebar width (#437, #706, UX1 PR-7, #1022).** The full sidebar opens at
  17.5 rem (280 px) on every screen, where each row's name, question and
  choices are whole in the row (it opened at its 200 px minimum from UX1 PR-7
  until #1022, which cut a run's members, a decision's question and the
  filter's words); its minimum is 16 rem (256 px), the narrowest at which
  every row still names itself whole: its header is the mark, "Conductor" and your menu, about
  186 px, and Alerts… (a slideover of the alert switches and, since PR-28,
  the rules where each event goes, `AlertsPanel.vue`)
  and Collapse to the rail (⌘B) are in your menu, the sidebar's alone (not in
  `accountActions`, which the phone's More and the palette show). A drag on
  its edge widens it up to 26 % of the window, never less than the minimum
  plus 5 rem (336 px) and never below the minimum; a width saved at or above
  the minimum is kept, one below it (the 200 px minimum before #1022) opens at
  280 px; a drag on toward the window's left edge gives the rail, a
  double-click returns to 280 px. The bounds are
  `SIDEBAR_SIZE` and `sidebarBounds` in `web/app/utils/sidebar.ts`; the
  layout's `UDashboardGroup` works in rem. Nuxt UI clamps only during a drag,
  so the drawn width is `SIDEBAR_WIDTH`, a CSS clamp of Nuxt UI's `--width` to
  the same bounds, which holds as the window changes. The width is kept per
  browser under `conductor.sidebar.width` (rem); the percent width kept before
  under `conductor.sidebar.size` is read once as that share of the window,
  kept under the new key when it is at least the minimum, and removed. Below
  lg nothing changed (`sidebar-opens.spec.ts`).
- **Launch with a first message (the UX review, P19; #951).** The Launch
  dialog's "What should it do?" (on this server, not for a clone or "On this
  computer") sends `message` with the launch; past 4,096 bytes the field says
  so and Launch waits (`messageProblem`). The Name field's placeholder is the
  name the message gives (`namePreview`, the server's `NameFromMessage`, its
  cut held to the server's table `cut-at-word.json` by `cutAtWord`). While
  `firstMessage` is "waiting" the session page says above the terminal what
  it waits for (`firstMessageLine`). Tests: `launch.test.ts`;
  `launch-first-message.spec.ts`.
- **One shape for a page with nothing in it (#937; the UX review's P23,
  first half).** A page with nothing to show says what the page is (its
  sentence from the pages' table), why it is empty and what fills it, and
  the action that fills it with its key, through one component,
  `PageEmpty`; while it reads it says so with a spinner, a first read that
  failed shows the server's words and Read again, and a thing not found
  shows the way back. `pageState` decides which (`web/app/utils/pageState.ts`):
  content wins over an error beside it, and empty needs a read, so the Yard,
  the Roundhouse, the home and the sidebar's line never draw their empty
  picture before the sessions are read. The welcome is the home's alone;
  the Yard says "Nothing is running…" with New work and a link to the
  README's Quick start; a focused session that went is not found, with its
  record. History with nothing typed and nothing kept says "No session is
  kept yet."; its search caption folds to "About this page" (`PageAbout`)
  once it has entries (`empty-pages.spec.ts`, `pageState.test.ts`,
  `history.test.ts`).
- **The rest of the pages take the one shape, and About this page (#938;
  P23, second half).** Crews, Dispatch, a project, the Events feed,
  Brakeman's briefs and Agents draw `PageEmpty` when they have nothing to
  show, and its reading and could-not-read shapes while they read
  (Dispatch's first read that fails says the server's words with Read
  again, in place of an alert over a blank page). A crew, a project, a
  ticket and a run that are not found draw its not-found shape with the
  way back. A project's Board and Roadmap say the project has no tickets,
  with New ticket (C), in place of empty columns; a filter that matches
  nothing stays a plain line. The standing paragraphs of Brakeman and
  Agents, and the Crews page's two section captions, fold to About this
  page once the page has content; Brakeman's Settings link is a header
  button. The feed says it is this tab's alone and links Agents'
  Reporting (`empty-pages.spec.ts`). Needs you with nothing waiting is
  the same shape, "Nothing needs you now.", with what shows up there and
  what was decided in the last day under it; it reads, and a first read
  that fails says so with Read again, the same way.
- **A welcome with one button (#945; the UX review's P17, part of #374;
  #1162; UX3 R31, R32, R35).** A server with no session at all shows the
  welcome on the home and, on a phone, on the Sessions page in place of the
  list's empty line: the mark, Welcome to Conductor, one sentence ("Run your
  coding agents here, and answer them from anywhere."), and one main button,
  Launch <agent>: the first agent the server can launch, in the catalog's
  order, never the built-in shell (`welcomeOffer`). An agent whose program
  the server is still looking up holds the button back (the card says it is
  looking) and is read once; one still unknown after that counts as not
  found for now, so the button never changes its agent under the pointer.
  Under it, "Or:" names the other agents the server can launch, all of them
  when they are three or fewer, else two and "N more", each opening the
  Launch dialog with that agent picked. An agent's version is in its
  button's tooltip. Other ways to start, folded at every visit, holds how to
  bring an agent in from another machine (run `conductor host` there, and
  the Quick start) and Try a crew, which loads the example crews and says
  how many were added in the words Crews says. The card sits a fixed
  distance under the header, so unfolding only grows it downward. The steps,
  the versions on the face and "Where things are" left the card; each tile
  of the sidebar says its page's sentence in its tooltip.
  The card says what it found. While it looks, a disabled button stands
  where the main one will be, so nothing moves when the answer comes. With
  no coding agent it says so in plain words ("No coding agent is installed
  on this machine yet."), or, for an agent the server found only on
  Windows from WSL, names it and says to install it in WSL; with Choose an
  agent to install (Agents) and Look again, which asks the machine about
  each program now and reads the agents again: one found turns the card
  into its Launch button at once, none says "Looked again: still none
  found." A read of the agents that failed says the server's words, with
  New work and Read again.
  Someone coming back with nothing running finds, under the Or line, "Pick
  up where you left off": the three sessions of this server that ended
  last (no crew's member, none hosted, only those whose agent has a
  conversation to resume, the newest of each conversation), each with its
  folder in the code font, how long ago it ended, and Resume, which asks
  first and resumes as the palette does (`useRecordResume`: started opens
  the new session; a question only the record's page asks in full, or an
  outcome not known, opens that page). A session whose end was not seen
  says Resume… and opens its record. With more, "All N ended sessions"
  opens History's sessions. While the list shows, the card's title reads
  "Nothing is running". With two or more rows that have a plain Resume,
  "Resume all" stands at the right of the heading's line: it asks once,
  "Resume 2 sessions?" with the names under it, Keep it and Resume,
  leaves out a row whose end was not seen (it keeps its own Resume…),
  resumes the rest in turn and says one line, "2 sessions resumed"; the
  home then opens one by its own rule. One the server refuses says
  "<name> did not resume" and stays listed; a batch opens no record page
  (#1213; `history.test.ts`, `ended-sessions.spec.ts`).
  Someone who launched before reads "Nothing is running" in place of the
  welcome's title and sentence, and the main button names the agent they
  launched last, from the server's record of the last launch (kept in its
  data directory, so after a restart too) over the app's own memory of it,
  while the server can still launch it; else the first agent found and
  the first run's words. The sidebar's empty line reads "Nothing is
  running." (UX3 R33; `agents.test.ts`, `welcome.test.ts`,
  `history.test.ts`; `welcome.spec.ts`, `welcome-states.spec.ts`,
  `welcome-resume.spec.ts`, `home-wide.spec.ts`, `empty-pages.spec.ts`).
- **A page to connect (#946; the UX review's P18).** A browser that holds
  no workbench token, or whose token the server refused, sees Connect to
  Conductor in place of the app: the mark, one sentence, the field (from the
  token this browser keeps) and Connect, and where the token is
  (`CONDUCTOR_WORKBENCH_TOKEN`, `workbenchToken`, or the file
  `workbench-token` in the data directory, whose path the server printed;
  never the real path). No Cancel: it leaves when a token is given and comes
  back at the next refusal. The app stays mounted under it, hidden, so an
  unsaved edit and a session's viewer survive a refusal. In the desktop app
  it waits for the shell's bridge to answer (`connectShown`). The dialog
  Workbench token… stays, with Cancel, for the menu, the palette and Set
  token on an alert (`useTokenDialog`) (`workbenchGate.test.ts`;
  `connect.spec.ts`, `token-fragment.spec.ts` and the specs that met the
  ask, through `tokenAsk`).
- **A session page where the terminal has the room (the UX review, P11, D7,
  D9; #934).** The inspector is closed until a view is opened, one choice for
  every session under `conductor.inspectorOpen` (the old `conductor.inspector`
  is no longer read), and the rail's toggle opens it on Session (#1251). The
  line
  under the name is agent · folder · branch (`sessionHeadline`), the whole
  path its tooltip, the ids in More. Share is an outline button like Files and
  More. The connection badge is its icon alone while open, its words as label
  and tooltip (`transportLook`, the session page only). A reply choice is
  filled only when its label ends "(Recommended)" (`recommendedChoice`; none
  when two say it, never a mode choice). A session the server answers 404
  for opens on its record's name with Open its record, or says nothing is
  kept, with no control that cannot work (`gonePage`). Below `sm` Files,
  Share and Fullscreen move into More. Tests: `attention.test.ts`,
  `sessions.test.ts`, `transport/look.test.ts`; `session-page.spec.ts`,
  `inspector-rail.spec.ts`, `hscroll.spec.ts`.
- **The app's screens: eight defects the owner met (#702, #706, #906,
  2026-11-15).** One pull request, #908; rows 1, 6, 8, 10 and 11 of #906
  wait for the open pull requests that hold their files.
  - #702: the sidebar's filter spans the list as Launch agent does, in the
    sidebar and on the phone's list (`sidebar.spec.ts`, "the filter lines
    up with Launch agent").
  - #706 and #906 row 4: the sidebar opens at 16.75 rem (268 px), the
    header whole with 10 px to spare beside its items, "Conductor" and
    "Launch agent" whole; a wider font shortens the name, its whole text in
    its title, and no control leaves the bar; the most a drag reaches is
    never less than 348 px, so the handle widens it at 1024 wide. A width
    an earlier version saved below 268 px opens at 268 px, the stored value
    kept until the next drag. The cost: the session page's terminal at
    1440 wide has 92 columns (about 100 at #437's 200 px), at 1280 wide 72
    (about 80) (`sidebar.spec.ts`, the header, the wider font and the
    1024 range; `sidebar.test.ts`).
  - #906 row 7: Shared with you keeps its heading whole and its count on
    one line; Forget shows over the row's corner on hover and takes no
    click while hidden; on a touch screen it always shows, and a tap
    beside it opens the link (`sidebar.spec.ts`, "Shared with you" and
    "Shared with you on a touch screen").
  - #906 row 2: the Yard queue's choices wrap, none cut off the card; a
    shortened one has its whole label in its title, a choice that changes
    the permission mode its label and what it does (`choices.spec.ts`).
  - #906 row 3 (and #374's first point): the welcome's three choices one
    to a row at equal widths, each label whole (`welcome.spec.ts`).
  - #906 row 5: the token dialog says the server prints the path of the
    file that keeps a token it made, never the token (`welcome.spec.ts`).
  - #906 row 9: a view that follows another window's size never draws the
    grid larger than its own text, for every window, the workbench's own
    included: a Yard tile's few rows show at 13 px with room around them,
    not blown up to fill the pane. Where the window may take the size the
    "Fit to my window" chip is there; a view-only link has one line under
    the grid, "Another window sets this session's size."
    (`terminalSizer.test.ts`; `sizing.spec.ts`).
  - The Review view's draft keeps its 24 rem beside the diff: the page's
    width class was dropped by the draft's three roots, and with the wider
    sidebar the diff was squeezed to 127 px at 1440 wide, which failed
    `review.spec.ts` in CI (the spec now checks both widths).
  - Each new spec test checks again after a redraw it causes (a drag, a
    resize, the question asked again, a page left and come back to).
    Checks: typecheck, typecheck of the specs, vitest whole, and the four
    specs with `--repeat-each 10` and once more beside a Go race package
    as load; the pull request's Verification has the counts.
- **One number of what needs you, under one name (the UX review's P2, P24's
  nav row and P3's name; #920, after #919).** The pages are one table
  (`web/app/utils/pages.ts`: a page's name, its sentence, its key and its
  place on the nav, the rail, the phone's bar and the palette); a page's
  sentence is its tooltip in the nav and its palette row's second line.
  What needs a person is one list (`web/app/utils/needsYou.ts`, read through
  `useNeedsYou`): a session's question, an open decision no question
  mirrors (a stopped run's too), a plan and a task waiting on a person, each
  once. Its number is the one amber number: on Needs you in the nav, on the
  rail's top count and its label, on the phone's first tab, in the
  palette's row, in the tab's title and the favicon's dot; "9+" past a store
  read in part, and no number while a store is unread or its read failed.
  The Yard's nav badge is gone; the phone's Yard tab counts the asking
  sessions on its grid in neutral ink, and the Yard's own chip says what it
  counts. The page is "Needs you" wherever its name is read (the decide-only
  page stays "Decide"); its row in the nav leaves when nothing waits and
  nothing was decided in the last day, and stays while its page is open. The
  pill steps through what it can answer, a stopped run's decision too, and
  says how many more wait in Needs you.
- **One inbox: the sidebar lists everything that needs you (UX1 PR-13,
  #928).** The sidebar's Needs you lists every item of the one list, each
  with its kind's mark and word: the questions as their sessions' rows, and
  a row each for a plan waiting for approval, a task out of its attempts and
  a run's decision (`SidebarInboxRow`: the title and the question or brief,
  each on one line with its whole text in its title). A run that waits on
  an item sits in Needs you in the same moment, the item under its header
  before its members, whatever its members do: a run whose task failed
  while its members work, a stopped run with an open decision, and a run
  with no session listed yet (a gate held before any attempt), drawn as its
  header and its items; its capsule on the rail is amber. A plan, and an
  item whose run the app does not hold, is a loose row. A decision opens its
  card; a plan or a task opens on the Needs you page; each is a row the keys
  land on. The section's count is the nav's one number. Below the rows:
  "Showing 150 of 212 · all on Needs you" while the inbox holds a next page,
  and "Plans and tasks could not be read" with Read again after a failed
  read, the questions still listed. The palette's two groups of what waits
  are one, "Needs you": answer-all, the questions, the decisions as "Answer
  dr-7", then "Plan: <title>" and "Task: <title>", nothing listed twice.
- **Finished apart from working (UX1 PR-14, #929).** Running splits in two.
  The sidebar's sections are Needs you, Finished, Working, Shared with you
  and Exited, in the order of how hard a thing waits on you. Finished holds
  the agents that ended their turn and wait for your next word, grey,
  "finished 12m ago", the latest finished first; Working holds the agents in
  a turn and the agents that send no signal (running, starting), each with
  its own mark. A host away that asks stays in Needs you; one that does not
  ask sits in Exited, "host away". A run sits once, in the section of its
  busiest member, and its line says "started 08:31 · 4 agents · 2 working ·
  2 finished"; its capsule on the rail reads the same state. A run whose
  members have ended their turns, or whose listed sessions have exited, sits
  in Working while something of it still comes by itself: a member starting
  (between two members' turns, the next one's session not listed yet), or a
  crew with tasks that has not ended, between two attempts or with its
  scheduling paused; a crew without tasks whose members all wait for you, or
  whose other member waits to be started by hand, is in Finished, or in
  Exited once its sessions have exited, and so is a run that has ended. Each
  member's row says its own state (#1192, #1206); such a run counts one in
  Working's number, and a folded Working shows it by a working mark. A run
  whose record the app could not read is placed by its rows alone until a
  read asked after the failure answers; the app reads it again, after a
  second and then up to half a minute apart, each read given up after 15 s.
  A failed read of the whole list of runs is asked again the same way, and
  a slow one is waited for. Each section is
  drawn only while it has rows; a fold saved for Running folds Working, and
  Finished starts unfolded. The palette's Running group is Finished then
  Working, and its fold actions name the five sections.
- **The Yard's tiles lead with the name; the Roundhouse is a view of the
  Yard (UX1 PR-17, #932).** A tile's header is its name, whole, with the
  agent's initials, the event mark as its icon alone (its words in its
  title), Yolo's icon, Resume and Open; the state is at the tile's foot, its
  mark and word ("needs you", "working", "finished 28m ago", "running",
  "starting"), before the host ("server" or the host's name) and the
  viewers, and before a run page's branch and diff. The chips are All,
  Needs you, Working and Finished, and Running while a session is in it,
  each one state of the status table (`utils/wall.ts`, `yardFilter`); the
  Needs you chip's number is in the text's colour, its mark amber, and its
  tooltip says it counts the sessions on this grid alone. Below `sm` the
  chips move to a row under the header. A switch in the header, Grid and
  Roundhouse (`YardViews.vue`), goes between the two views; the Roundhouse
  keeps `/roundhouse`, G R, Alt+R and `/carousel`, its header says Yard, and
  it leaves the nav, the rail and the phone's More, where the Yard's row and
  tab are current on both views (`pages.ts`, `viewOf`, `yardRoute`). Tests:
  `wall.test.ts`, `pages.test.ts`, `yard-tiles.spec.ts`, `yard-views.spec.ts`.
- **The Yard is its grid (UX1 PR-18, #933).** The queue beside the grid is
  gone (`WallQueue.vue` deleted), so the grid takes the panel at every width
  and never shrinks while a question waits: on a 390 px phone it is 366 px
  wide where it was 26. A tile that asks says the start of its question at
  its foot in place of the host, "dr-7 · " before one that mirrors a
  decision, the whole question in its title and its name (`tileAsk`, on the
  sidebar row's `rowPrompt`). A question is answered in the sidebar's Needs
  you, the pill (] and [), whose Enter on the Yard now expands the tile in
  place (`pillTarget`), or the expanded tile's bar, whose choices carry the
  title the queue's had (`choiceTitle`). J, K and Enter leave the Yard's
  keys, and Alt+J and Alt+K reach the terminal again on every page. The
  "Answered" list is dropped: a session's Activity and its History record
  keep who answered. Tests: `yard-grid.spec.ts` (the busy day's grid beside
  the sidebar, on the rail and opened again; a phone; a question asked
  again; the pill's Enter), `chords.spec.ts`, and the queue's proofs moved
  to the tile and the bar in `choices`, `question`, `approval`, `askwait`,
  `codexworking` and `decision-mirror`; `yard-queue.spec.ts` deleted.
- **A Dispatch project's one toolbar, and columns that line up (UX1 PR-12,
  #927, 2026-11-16).** A project's page opens with its description as one
  line (its first paragraph as text, else its first text of any kind,
  `descriptionLine` in `web/app/utils/markdown.ts`; only for an empty
  description "Add a description of CND…", which opens the editor), the
  tracker's link (its icon alone on a phone) and About at its end, the
  whole description
  opened in place under it and remembered per browser
  (`conductor.dispatchAbout` keeps "opened"; a browser that kept the older
  "shown" starts at the line). Then one toolbar: the List, Board and
  Roadmap tabs, the search, Filter (the eight filters in a popover, its
  number the values in use besides the search), a chip per value in use
  (`filterChips`, a parent and deleted among them) that takes itself out,
  Clear, the count, Views (the saved views in a menu, the button naming
  the view applied) and the sort. From a 48 rem list every row is one grid
  (`TICKET_ROW_TRACKS`), each cell drawn on every row, empty when the
  ticket has none, so the milestone, priority, owner, assignees and age
  read straight down; on a phone a row's second line is a grid too. The
  palette's project group gains "Filter the tickets…". Tests:
  `dispatch-toolbar.spec.ts` on the seeded day (the first ticket within
  160 px of the top at 1440 x 900, all fourteen in view, the columns
  aligned before and after a selection, a phone's lines, the chips and
  the address, the keys paused while Filter is open);
  `dispatchQuery.test.ts` and `markdown.test.ts`.
- **A Dispatch ticket's strip of sections; a plan folds once approved (UX1
  PR-16, #931, 2026-11-16).** Under a ticket's title a strip names its
  sections, Description, Acceptance, Plan, Runs, Decisions, To close,
  People, Comments and History, each with its state where it has one
  ("Plan approved", "Runs 2 of 6 done · 2 need you", "Decisions 2 open",
  "Comments 3", "50+" past the newest page), from what the page reads
  already (`ticketSections` and `ticketWaits` in
  `web/app/utils/ticketSections.ts`, the waits filtered from the one list
  of what needs you; a run's done part from `summaryDoneWords`, the
  counts the run card shows, until the run words of UX1 PR-10 replace
  it). It stays at the top as the page scrolls, on a
  background of its own; a press brings its section up under it with the
  focus, and the properties aside stays under it. The Review view has no
  strip. An approved revision whose approval holds is folded to one line
  of what the approval covers ("2 members · 3 tasks · 4 checks · from
  1a2b3c4d5e6f · Yolo off", `planFold`) with "Show the whole plan", opened
  for the page; a proposed, stale or superseded one stays open. Each
  member's command is printed once, in the plan: the "Arguments:" line
  and People's command lines are gone, People linking to the Plan.
  Tests: `ticket-strip.spec.ts` on a server of its own, `ticketSections`
  and `planFold` in vitest, `dispatch-delivery.spec.ts`'s People check.
- **Session clone (#434).** A server session's menu (More, a right-click, the
  phone's long-press sheet, the palette's row actions) has Clone… and Clone
  with options…, loose or a run's member, running, starting or exited.
  Clone… asks only for a name, which must be no listed session's (server or
  hosted, running or ended, ignoring case; checked on the server for clones
  only), and starts the source's agent in its resolved directory with its
  launch arguments as given and its yolo choice, sent as true or false. Clone
  with options… opens the Launch dialog titled "Clone <name>", filled in with
  the same (the arguments launched as recorded while their line is left as
  it was, and shown even when the agent takes none now: the server refuses
  them until the line is cleared), the name empty and the agent never
  another than the source's unless picked, which is said once the dialog's
  own read of the catalog leaves it out; the palette's Launch another like
  <name> opens it too, over the dialog as well. Both
  go through `POST /api/sessions/{id}/clone` (`docs/protocol.md`), which
  takes what the body leaves out from the source's launch, never its
  environment, and holds the name from its check until the clone is
  registered; `GET /api/sessions/{id}` gives an admin the `launch` it reads.
  A clone is a new launch: a new agent conversation, a loose session (a
  member's has nothing of its run), the source untouched. A hosted session's
  entries are disabled ("Runs on <machine>: Conductor cannot start a session
  there yet"); a Yardmaster attempt's Clone… is, and Clone with options…
  warns that its result needs its worktree clean; both dialogs warn when the
  directory is a run's worktree (`.conductor/worktrees/`), where two agents
  then share one working tree. Conductor makes and removes no worktree for a
  clone.
- **The terminal's collapse and Preview plan (#432).** With a file open, the
  editor's tab strip has Collapse the terminal beside Terminal only, its
  mirror (`data-editor-collapse-terminal`, pressed while on), and the session
  page's palette a row beside Fold, Collapse the terminal or Bring the
  terminal back. Pressed, the editor takes the column and the terminal folds
  to the bar a phone shows at its foot, saying the attention's words or the
  agent's name, stacked or side by side; the bar or the button again brings
  it back with the layout and the split it had. Only the person collapses
  it: opening a file, Open plan and Preview plan never do. The collapse is
  `collapsed` on the page's `TabsState` (`web/app/utils/editorTabs.ts`), so
  it lasts the page and nothing keeps it per browser; T and Alt+T fold the
  editor as ever and clear it, as the last tab's close does. Collapsed, the
  terminal stays mounted and connected and asks no resize, its pane and its
  host having no height (a phone's folded host keeps its 12rem), and fits
  its pane again as it comes back; the focus is never left in it (the bar
  takes it, as when the palette opened in the terminal closes), so no key
  typed reaches the agent out of sight. While a question
  waits the reply bar stays under the folded terminal's bar, a phone's too,
  which hid it before. A phone, where the terminal folds by itself, is
  offered neither the button nor the row. Beside Open plan the reply bar
  offers Preview plan (the eye of the editor's Preview), on the session
  page, the Yard's focused tile and a join page: it opens the plan's tab, or
  brings it to the front, rendered whatever it showed, unfolds the editor
  and gives the preview the focus (`openPreview`), the terminal left as it
  was; from Compare after a refused save it goes back to the edits first, as
  Back to editing does. Source or Alt+P shows the editable source. Below `sm` both plan
  buttons are icons alone. No key was added.
- **Example crews.** `conductor serve --examples` (env `CONDUCTOR_EXAMPLES` set
  to `1` or `true`) seeds example crews once: ids `example-todo-app`,
  `example-test-fixer`, `example-docs-writer`, `example-dependency-upgrade`; a
  crew whose id exists is left alone. Members use the `claude` and `codex`
  built-ins with real role prompts and start conditions (the todo app: a lead
  that plans, two builders after the lead, a tester after the second builder,
  since a start condition names one member; every member that starts after
  another begins by merging that member's branch,
  `crew/$CONDUCTOR_RUN/<member>`, because a worktree starts from `HEAD`); `cwd`
  is the server's default working directory; isolation `worktree`. The empty
  Crews page offers "Load the examples", which calls `POST /api/crews/examples`
  (admin, same seeding, same once-only rule). The examples are data, not
  built-ins: editing or deleting them is normal.
- **Working-directory autocomplete.** `GET /api/paths?prefix=<path>&limit=50`
  (admin) lists child directories of the longest existing directory in the
  prefix, confined to `allowedRoots` through the same resolution as
  `resolveCwd` (symlinks resolved, nothing outside a root), at most 50
  entries, hidden directories only when the typed segment starts with a dot,
  each entry with `git: {repo, commits}` so the picker shows which
  directories a worktree crew can use. The crew editor and the Launch dialog
  use one `DirInput` combobox fed by it (debounced, keyboard navigable).
  Enter takes an entry only once the highlight was moved (the arrows, or the
  pointer over an entry) since the text last changed: the list highlights its
  first entry by itself, and Enter on a complete path must keep it rather
  than take its first child. A prefix outside the roots is refused with a
  message that names the allowed roots, which the picker shows as it is. A
  listing cut short by its 5 s deadline, entries left unmarked, says
  `truncated`.
- **Git check.** `GET /api/git/check?cwd=<path>` (admin) answers
  `{inRepo, toplevel?, hasCommit, message}` with the same rules the launch
  uses (`git rev-parse` as argv, under the allowed roots). The crew editor
  shows the state beside the working directory and explains why Launch with
  worktree isolation would be refused; the launch handler's 409 stays as the
  authority.
- **CLI completion.** `conductor completion zsh|bash` prints a completion
  script: subcommands, flags and their values statically; crew ids for
  `conductor up` dynamically through `conductor crews --ids` (ids only, one
  per line, exit 0 and silent when the server is unreachable or the token is
  missing), using `CONDUCTOR_SERVER` and `CONDUCTOR_WORKBENCH_TOKEN` from the
  environment. `conductor completion install` appends one marked `source`
  line to `~/.zshrc` or `~/.bashrc` (idempotent; refuses a file, a link or a
  directory not owned by the user). No new dependency.
- **Fullscreen everywhere.** The document-fullscreen toggle that the wall and
  the carousel have (`useFullscreenToggle`, the `F` key, Alt+F in a terminal)
  moves to the layout: one button in every page header and one shortcut
  registration, so the session page, the crew views, the join page, Events,
  Agents and Crews all toggle it; the wall and carousel keep their buttons.
  `F` is ignored while an input or textarea has focus, as the other letter
  shortcuts already are, and while a select (a combobox or listbox, whose
  typeahead takes letters) has focus.
- **Agent availability.** `GET /api/catalog` reports `available` per agent (whether `command[0]` resolves on the server through the same check `POST /api/catalog/check` uses, re-evaluated per request and cached for 30 s; any program of that name on the server's PATH counts, so a namesake such as the Go migration tool `goose` makes the Goose agent show as installed, and a relative path such as `./agent.sh` counts as installed because it resolves in the session's directory, which the check reports as `unknown: "relative"`, resolved at launch; a lookup that does not answer within 2 s, or before the client goes away, counts as installed too and its answer is kept when it lands, so a `PATH` entry on a stalled mount cannot hold up the listing, the Launch dialog or a launch, whose spawn still fails if the program is missing) and `site` (the agent's website, a field on built-ins and an optional field on saved agents). The Agents page greys out an agent that is not installed and says "Not installed on <host>", and links to the site of any agent that has one; the Launch dialog's server tab lists only available agents and, when none is, says so with a link to the Agents page; the "My machine" tab lists every agent because availability there is the host's. The crew editor's agent select marks unavailable agents the same way and the launch route refuses a crew whose member agent is not installed with `invalid_crew` naming it.
- **Deferred items.** Every open item from the rounds 1 and 2 ledgers is
  closed in the first plan, whatever its kind. A triage on 2026-10-01 found
  five already closed and two obsolete; the 55 open ones are listed below
  with the decision taken where one was needed.

### Open verification (round 3)

- The example crews' role prompts in a live run against Claude Code and Codex:
  whether each `after` member's merge of its predecessor's branch works for
  each agent, and whether the todo app's tester finds core's branch when it
  waits for it. The git sequence was run by hand; no agent was.
- The completion scripts in a real zsh and bash session. They were driven
  through a pseudo-terminal with `zsh -f -i` and `bash --norc -i` (plain
  `compinit`), not `zsh -ic` or `bash -ic` with a user's own rc files or a
  framework such as oh-my-zsh, and `completion install` was run against scratch
  files, never a real `~/.zshrc`. bash 3.2 (the one macOS ships) is untested
  and may not support `source <(...)`.
- The built-in agents' `site` URLs (twelve, in `internal/catalog/defaults.go`),
  each opened in a browser by hand: they ship as best known and a test checks
  their shape only. On 2026-10-02 three were found moved and fixed (codex,
  goose, dsh, now pinned by the test); the other nine are still to open.
- Real fullscreen entry with the `F` key and the header button is unverified:
  headless Chromium does not grant it, so the headless checks emulated the
  Fullscreen API and counted the requests.
- The picker, the rail and the Launch dialog's server tab on a real phone (the
  slideover) and at 1024 px; they were only looked at in headless Chromium.
- The sidebar's width across a Nuxt UI upgrade. Nuxt UI 4.11.2 has no size
  model or event for `UDashboardSidebar`, so the width kept in localStorage
  (`conductor.sidebar.width`) is read from the `--width` style on the sidebar's
  root after a drag or a double-click, and the saved width starts it through
  `defaultSize`; the headless check of this passed at 4.11.2 only.
- Wording: the crew members table says "After X idle" where the engine and the
  example prompts say "reports done". It is the same condition; pick one.

### Deferred items to close (plan 1 of round 3)

Closed by `docs/superpowers/plans/2026-10-01-round3-deferred.md`.

Strict JSON and the store:
- `config.Load` and `catalog.ReadFile` reject trailing data after the first JSON value, like the store and webhooks do; the store comment then tells the truth.
- `store.Save` writes with `SetEscapeHTML(false)` so patterns and snippets stay hand-editable.
- The catalog lock is not held across the fsync or the response: an editor lock for writers, the catalog lock only for the snapshot swap.
- Store tests: a chmod 0500 write-probe case (skipped as root), a forced rename failure for the kept-previous-document test, a concurrent reader in the concurrent-save test; the end-to-end test stops assigning the server's catalog without the lock.

Catalog validation and API shape:
- `validate` bounds `cwd`, `icon` and `adapter` (shape `^[a-z0-9-]{1,32}$`), env key and value lengths and `envPassthrough` name length, and checks the adapter id against the registry for config files too.
- `Upsert` stores a clone; signal kinds become exported constants; `Clone` gets a value receiver.
- A saved override that omits `adapter` or `signal` inherits them from the built-in it replaces.
- An override stores only the env keys whose value the editor changed; unchanged keys follow the base agent, so a secret rotated in the config reaches the agent (closes the "pinned env" item).
- Catalog entries carry `source` (`built-in`, `config`, `saved`) so the Agents page says Hidden or Removed truthfully.
- Tests: launching an overridden built-in, hiding down to an empty catalog, deleting an overlay-only agent.

The add-agent form:
- The form logic (masked-env round trip, `signalOut`, errors, the id pattern from the server's rule) moves to `utils/agentForm.ts` with vitest; a typed `***` on a new row is caught in the form; the command check posts `command[0]` only; an unclosed quote is refused instead of chipped; `slugId` never ends in a dash; the signal cards use the Nuxt UI radio group with arrow keys; `ArgvInput` reuses the input ring classes.

File reads:
- The file-read deny list also covers, in the config file's directory (and beside its symlink-resolved target), every name that contains the config's base name, ignoring case (`.bak`, `~`, `.swp` and `#…#` editor copies); the catalog file gets the same rule.

Sessions and events:
- The viewer reader stops closing the sink under `Pump` on a host disconnect, and a departing host's viewer gets one error frame.
- The attention state travels with the entry from `Record` to `OnActivity` (closes the read-after-the-fact window), and the SSE `activity` event carries `state` for attention entries so the Events page stops inferring hosted state.
- `conductor notify` retries a 429 for attention words (bounded backoff within its 5 s budget).
- A hosted session with no host connected meters route reports like a connected one.
- The host's "no launch route" line is logged at warn so it shows with the local terminal attached.
- `oneLine`/`dropControl` reuse `CleanName`'s stripping; the Record and hook tests move to their own file; the bell test waits on a frame instead of polling.

Adapters and the CLI:
- `WriteAssets` warns instead of refusing to start on a chmod failure of an existing asset; `staleCommand` rewrites only commands whose program is named `conductor`; `withYAMLListItem` handles a BOM and refuses a flow-style root; the hooks dir records the version with the binary and the CLI warns on skew; the by-hand note prints only the step that needs the hand; the ownership check accepts the process's own home when it is writable; `payloadFlags` derives from the hooks table; the aider card says "nothing to install" under an unknown home.
- `merge.go` splits out `home.go`, the mappers move to `notify/mappers.go`, `injectHooks` to `hostagent/hooks.go`, the claude/cursor merge closures share a helper; the remaining clipboard calls and dark code blocks use the shared helper and component.
- A catalog icon missing from the client bundle renders a generic agent icon, not nothing.

Docs:
- README: the Events page shows the webhook host, not the path; protocol.md: a missing hosted attention state has two causes; README and protocol.md: what an override inherits.

Webhook address rule:
- 6to4, Teredo and SIIT forms are judged by their embedded IPv4 address; a `64:ff9b:1::/48` prefix of another length is refused with a clear message.

Crews, runs and links:
- `Launch` returns `ErrRunStopped` when a stop lands before the first reserve; the run being launched stays exempt from eviction until its view link is minted; the link creation and the run lookup happen under one check; the forget-time disconnect goroutine is tracked by `Shutdown`; revoking an already-revoked link records nothing.
- `inRepo` reports `rev-parse` failures other than "not a repository" (dubious ownership, permissions) with git's message.
- The crews page keeps a launch's shown-once link until it is shown, refreshes crews on every visit, retries a failed run-name fetch, and checks the holder's expiry when storing; the join page gets a `JoinCrewGrid` component; the run view's grid has no empty cell beside the feed; the long prompt placeholder is checked in a browser at narrow widths.
- Tests: a sync point in the handoff "nothing typed" check; `api_test.go` split by route family (crews and runs into `crews_test.go`), the duplicate 503 and crew-cap checks deduplicated, the duplicate-names test asserting "twice".

Data directory default (decided 2026-10-01):
- When neither `dataDir` nor `CONDUCTOR_DATA_DIR` is set, the data directory is `~/.conductor` (the home of the user running `conductor serve`), never next to the config file or in the working directory. For backward compatibility, when `~/.conductor` holds no server data (`catalog.json`, `crews/` or `crews.json`; a `hooks/` directory alone does not count) and the old default (`<config dir>/conductor.d` or `./conductor.d`) does, the server keeps using the old directory and logs a notice naming both paths and how to move. The old directory must be a real directory (not a symbolic link) owned by the server's user, since its `catalog.json` chooses the commands agents run; anything else under that name, when it would be kept, stops the server with an error naming it, its owner and `dataDir`/`CONDUCTOR_DATA_DIR`. The host's hooks directory moves to `~/.conductor/hooks` the same way (old `~/.local/state/conductor/hooks` kept when present). The Docker image keeps its explicit `CONDUCTOR_DATA_DIR`. README, the upgrade note and `conductor.example.json` follow.

Crew storage (replaces the single `crews.json` and the 50-crew cap):
- One file per crew at `<dataDir>/crews/<id>.json`, written atomically by the store, which gains `List` and `Delete`; a corrupt file names itself in the startup error and the other crews still load.
- `GET /api/crews?offset=0&limit=100` reads the directory and answers `{crews: [summaries], total}` (limit at most 500); `GET /api/crews/{id}` returns one crew in full for the editor; the Crews page pages through the list.
- No cap on the number of crews; the per-crew size cap stays as a sanity bound on one file and its request body, at 1 MiB.
- An existing `crews.json` is split into per-crew files on the first start and renamed `crews.json.migrated`.

Accepted as documented limitations (not changed): hosted crews stay future work.

## Round 4: crews in view, prompts that run, interactive tiles, yolo, e2e (planned 2026-10-01)

Asked by the user after running round 3 on 2026-10-01; decided the same day.
One plan, `docs/round4-plan.md`, built on the research in `docs/round4/`
(the prompt investigation, the terminal fill, the yolo flags, session
resume, and Codex's review of this section).

### Decisions

- **Runs on the Crews page.** Each crew in the list shows its runs (newest
  first, from `GET /api/runs`): the run's name and age, a status (running,
  needs input with a count, stopped, finished), the members as avatars with
  their status (pending, starting, running, needs input, ended), and a link
  to the crew view; the crew's badge keeps "Running" when any run is active.
  Runs stay in memory on the server as today (no persistence; the engine
  keeps at least the active runs and evicts idle ones past 100). A run's
  state is: running while a member is starting or running; needs input when
  a running member's session needs it; stopped after a stop; finished when
  every member ended and none is pending (a member's `done` report keeps it
  running — a done agent is idle, not gone); a member's error shows beside
  the state. Run changes that no session change carries (a member going
  from starting to running or failing to start, an all-manual launch, a stop
  of a sessionless run, eviction, a log entry) reach the browser through the
  existing `/api/events` stream as a bounded `run` event (`{id}` to re-read,
  or `{id, removed: true}`), coalesced on the client; the one live store
  keeps the runs, every page reads them, and an older reply never replaces a
  newer one. No polling anywhere, including the crew view's 10 s re-read,
  which goes.
- **The sidebar groups sessions by crew run everywhere.** The full sidebar
  does what the rail already does: inside each section (needs you, running,
  exited) the sessions with no run come first, then one group per run with a
  header naming the run (linking to the crew view) and its member sessions.
  The run-only variant on a member's session page and on the crew view stays.
  One grouping helper in `web/app/utils/sidebar.ts` serves both.
- **A typed prompt runs.** When the engine types a member's role prompt, a
  handoff or a broadcast into Claude Code or Codex, the agent runs it without
  a person pressing Enter. The investigation against the real CLIs (2026-10-01)
  found the cause: the text and its carriage return went out in one write, so
  each TUI read the return as part of a paste — Codex on every prompt (its
  paste-burst detector), Claude Code for text over about 800 characters or
  typed before its input is up (startup pauses of up to 0.95 s beat the
  one-second-quiet check). The fix verified end to end on both: the text as a
  bracketed paste, then the carriage return as a separate write 250 ms later;
  for Claude Code, no typing between its screens and one more Enter if the
  member has not reported working within 3 s. The mechanism is one serialised
  submission routine in
  `internal/session` used by every automatic typing path (the prompt,
  handoffs, broadcasts; a person's own keystrokes stay raw): it writes the
  text and the Enter as the agent needs them (bracketed paste and a separate
  carriage return after a short pause are the leading candidates — Codex's
  TUI turns an Enter inside a fast burst into a newline), holds no session
  or engine lock across the pause, rechecks that no prompt appeared in
  between, is cancellable, never re-sends a prompt after an uncertain
  result, and marks the member prompted when the Enter is written so a
  `done` from before it never starts a dependant. It is verified live
  against both agents on this machine before the plan closes, with an
  agent's response as the proof (not the echo): the initial prompt, a
  handoff and a broadcast, short and long, in a fresh worktree. A trust
  dialog is never typed into: in a never-trusted repository the typed Enter
  answered it (Claude Code chose "No, exit"; Codex chose "Trust and continue"
  and saved the trust), so the member's output is watched for each agent's
  dialog text, the prompt is held, the member shows "needs you" with the
  dialog's words, and typing resumes after a person answers; a worktree of a
  trusted repository shows no dialog, so the README says to trust the
  repository once (Codex can be trusted per launch through its config
  override when yolo is on; Claude Code has no safe equivalent). The web's
  reply boxes (the quick reply, the broadcast bar) go through the same
  routine so a person's reply runs too. A terminal's automatic report
  (xterm answering Codex's cursor-position query) no longer counts as input
  that clears a member's needs-input state. Whatever first-run or workspace-trust dialog
  an agent shows in a fresh worktree is handled so that the prompt is not lost;
  if that needs a per-agent setting (a pre-trusted directory, a flag), the
  adapter carries it and the README says so.
- **Tiles are interactive, and they fill their width.** On the wall and on
  the crew view, a member's tile is a live terminal a person can type into in
  place: clicking the tile focuses its terminal, keys go to the session, and
  the full view is still one action away (a button on the tile or a
  double-click). The investigation found why tiles leave 16–37 % of their
  width blank: a tile renders the PTY's grid scaled to fit (the PTY's aspect
  ratio, not the tile's), and its hello carries xterm's default 80×24, which
  the server applies for an admin viewer, so opening the wall resets every
  session to 80×24. Only more columns can fill a tile, so a tile fits its own
  pane and sizes the PTY the way the full view does: the PTY follows the
  latest viewer that attached or resized, tile or full view (latest controller
  wins, unchanged), a tile re-asserts its size when it becomes visible again
  (after the full view closes), and two viewers open at once alternate only
  when one attaches or resizes, never continuously. The scaled rendering
  stays for view-only links (the join page's run tiles when the link grants
  view), and a scaled viewer's hello carries no size — `cols: 0, rows: 0`
  means "take the PTY's size" (a protocol change in `internal/proto`,
  `web/app/utils/protocol.ts` and `docs/protocol.md`, with its limit and a
  test), so no viewer resets a session by accident again. Plain-key
  shortcuts pause while a tile's terminal has focus, as in the full view; the
  Alt chords still pass through. A headless check measures the unused width
  on the wall and the crew view at two viewport sizes (under one cell) and
  that a session seeded at a large size is sized by the tile that last
  fitted it, never reset to the 80×24 default; the hello rule is: `(0, 0)`
  means "follow the current size", anything else is two values in 1–500 as
  today, zero stays invalid in a resize message, and an older client's
  nonzero hello keeps its meaning. Hello sizing never grants control: the
  role still comes from the token on both transports.
- **A global yolo flag.** `yolo: true` in the config, `CONDUCTOR_YOLO=1` and
  `conductor serve --yolo` make every launched agent skip its permission
  prompts: each built-in carries its recipe (arguments appended to the
  command and environment set at launch, as researched per agent), a saved
  agent can edit it, and an agent with no recipe is launched as before with a
  notice. The server default can be overridden per launch (the Launch dialog
  and `POST /api/sessions` take `yolo`) and per crew (the crew editor; the
  members follow it). A session shows a "yolo" badge in its header, the wall
  tile and the sidebar when it runs that way. The recipe goes through the
  single launch path in `createLocalSession` as argv and env (argv arrays,
  never shell text; the recipe's env goes through the same allowlisted
  environment as the agent's own env, never the privileged inject map),
  bounded like the catalog's other fields, documented per agent in the
  adapter matrix with what each flag really disables (Codex's bypass also
  drops its sandbox). Inheritance: a launch or crew with no `yolo` follows
  the server default, `false` disables, `true` enables; a crew's effective
  choice is fixed when the run is created so members started later follow
  it; a saved agent that omits the recipe inherits its base's, an explicit
  empty recipe disables it, an explicit recipe replaces it whole. The badge
  means "Conductor applied this agent's recipe", not that no dialog can ever
  appear; an agent without a recipe gets a notice and no badge. Hosted
  sessions (`conductor host`) are out of this round's scope.
- **Playwright tests for the example crews.** An in-repo suite
  (`web/e2e/`, `@playwright/test` pinned to the version matching the cached
  Chromium, a `make test-e2e` target, a CI job that installs Chromium) starts
  a built server with its own data directory and a test config whose catalog
  overrides the `claude` and `codex` ids with a stub agent script: the stub
  prints a banner, reads the prompt line, echoes it, runs the merge the
  example prompts ask for (recognising only the expected `crew/<run>/<member>`
  targets built from validated ids, run as argv, never evaluating prompt
  text), commits a file on its branch, reports done
  through `"${CONDUCTOR_BIN:-conductor}" notify`, and answers handoffs the
  same way. The tests load the examples, launch the todo app in a scratch
  repository, and assert on the crew view, the Crews page (the run under its
  crew with member statuses), the sidebar grouping, the wall (typing into a
  tile reaches the session), and the feed (prompt typed and run, handoffs,
  starts in order, the merges succeeding), plus the other three examples
  launching. One live test, skipped unless `CONDUCTOR_E2E_LIVE=1` and the real
  `claude`/`codex` are on the PATH, launches a one-member crew per agent with
  a tiny prompt and asserts the agent answered without a person pressing
  Enter.
- **An ended session needs nothing.** When a session's process exits or is
  killed, its attention state is cleared at the same moment its status
  becomes exited or stopped (the needs-you count, the badges, the dots and
  the sidebar section follow; the activity log keeps the prompt's history).
  Today the state lingers, so a killed agent keeps saying "needs input".
- **Agent sessions are named and resumable.** Each built-in agent carries a
  session recipe alongside its yolo recipe: how Conductor sets the agent's
  own session identity at launch where the CLI allows it (Claude Code
  `--session-id`, Goose's named sessions, …), where to capture it when it
  cannot be set (the hook payloads Conductor already receives, or the
  agent's own session store), and the arguments that resume that identity.
  The identity is stored on the Conductor session (`agentSession`, in the
  session info and on the stream) and shown in the header. An exited or
  stopped session offers **Resume** (its header, the wall tile, the sidebar's
  exited section, and a crew member on the crew view): a new Conductor
  session with the same agent, name, working directory, arguments, yolo
  choice and crew membership (a member keeps its branch and worktree),
  launched with the agent's resume arguments for the stored identity; an
  agent without a recipe is relaunched plainly and the UI says so. Ids are
  validated per agent and passed as argv, never shell text; the per-agent
  facts come from the research report and are marked verified or from docs
  in the adapter matrix.
- **Broadcast goes to everyone by default.** On the crew view the broadcast
  bar sends to the members ticked beside their tiles; the selection started
  empty and was reset to empty on every re-read of the run, so the button
  always read "Send to 0". The selection now defaults to every member with a
  live session, a member that starts later is selected when it appears, an
  untick survives re-reads and run events, and the button's count is the
  number of selected members the server will type into (those waiting on a
  prompt are counted separately as "N waiting skipped", since the server
  skips them). The run view's reload never clears the selection.

### Open verification (round 4)

Round 5 gave each of these a test tier (`docs/round5-plan.md`, Phase B).
What runs where:

**In CI, against the stub agent (`make test-e2e`, web/e2e):**

- The interactive tiles (item 1): `tiles.spec.ts` measures every tile on the
  crew view and the wall (less than a cell beside its grid), types into a
  focused wall tile without leaving the wall, and sends the Alt chords to
  the page. `webgl-probe.spec.ts` records that Chromium 1117 headless has no
  WebGL2 whatever flags it is given (`--use-gl=angle` with
  `--use-angle=swiftshader`, `--enable-unsafe-swiftshader`, `--use-gl=egl`
  were tried), so the tiles are measured with the DOM renderer and
  `data-renderer` says which; the WebGL look in a real browser stays by
  hand.
- The trust hold (item 2): `trust.spec.ts`, with the `codex-untrusted` stub
  drawing "Trust this folder?": held with the question on the API and the
  Crews page, arrows keep it, Enter in the terminal answers it and the stub
  saves the trust as Codex does; with yolo the override makes the question
  not appear and nothing is saved; a broadcast into a held member waits.
- Resume (item 3): `resume.spec.ts`: a Claude-shaped session resumed with
  `--resume <id>` and its transcript, one without a turn relaunched afresh,
  a crew member resumed in its kept worktree and branch without a second
  prompt, a Codex-shaped session resumed by its captured thread, a gone
  working directory refused, and (item 8) an ended member of a stopped run
  resumed in place, and Resume run as a new run.
- Codex's hidden title thread (item 6): `title-thread.spec.ts`, with the
  stub reporting the title turn first: no false needs input, the user's
  thread captured, one done.
- The identity probe: `identity.spec.ts` (the stubs named by their version
  output, the goose impostor named and refused).

**Nightly, on the network and against freshly installed CLIs
(`.github/workflows/nightly.yml`):**

- The built-in sites (item 7): `make test-network`, each site answering
  within its own domain; passed on 2026-10-03 from this machine.
- The recipe flags (items 4 and 5, as far as a help text tells): `make
  test-recipes`, each CLI's `--version` matched by its adapter's probe and
  every flag of its yolo, session and injection recipes found in its help
  (or its subcommand's); the version and help outputs are uploaded so an
  unverified probe pattern can be closed with real text. On 2026-10-03 this
  machine identified Claude Code 2.1.288, Codex 0.159.0, Antigravity 1.2.14
  and Copilot 1.0.91 with every flag in their help, and named the goose on
  its PATH as the Go migrations tool.

**Live, with test accounts (`make test-live`, `.github/workflows/live.yml`,
the `live` environment holding `ANTHROPIC_API_KEY` and `OPENAI_API_KEY`):**

- `live.spec.ts`, for Claude Code and Codex: a typed prompt answered
  without a person pressing Enter (Codex's title thread raising no false
  needs input); the trust question held in a repository the agent has not
  seen and answered by Enter in its terminal (the live check of the
  `trustPrompt` words and of what Enter selects); yolo (Codex asks nothing
  and saves nothing; Claude Code still asks); a conversation resumed after
  its session ended, which still knows the word it was told. Round 4's own
  live run (`PASS live4`, the spec 2 of 2) passed on 2026-10-02 against
  Claude Code 2.1.287 and Codex 0.159.0.
- **On a fresh runner (2026-11-17, #988).** The workflow's weekly runs had
  failed nine rows of ten since October, with the keys and without: the
  suite assumed a machine whose owner uses both agents. `scripts/live_setup.py`
  brings a runner's agents there first (signed in with the key, past their
  first-run screens, trusting the live repository and no other folder);
  an agent whose key the run does not hold is skipped; and a row whose
  agent is held by a startup question, or whose turn ended in an error,
  says so in one line instead of waiting its time out (the agent's other
  rows are then skipped). Observed that day on runs dispatched from the
  branch: Claude Code 2.1.326 passed all five rows, four runs in a row.
  Codex 0.169.0 took the typed prompt and its turn ended in an error: its
  provider refused the run's key for its quota or its billing (the
  program's own status said error and its screen named billing), which the
  row says; its rows pass once the key's account can be billed. Codex's
  hooks row is skipped in CI: its hooks are installed and reviewed by a
  person. Conductor's session went on showing "working" after that error,
  which is #991.

**Still by hand:**

- The WebGL renderer's look in a real browser (headless Chromium has none).
- Antigravity's and DeepSeek Harness's recipes and trust dialogs (no
  automatable sign-in), Copilot's hook `sessionId`, and the recipes of the
  CLIs the nightly job cannot install.
- Codex's "Hooks need review" dialog on a machine where Conductor's
  `~/.codex/hooks.json` is not yet trusted: trust the hooks once in Codex
  before a crew run.
- The live tier on 2026-10-03 from this machine: Claude Code 2.1.288 passed
  the typed prompt and the yolo check; its trust question highlights "No,
  exit" first, so the trusting answer is Down then Enter (the spec presses
  that; Codex's is Enter alone). A resumed Claude Code member answered the
  word it was told (PINEAPPLE) once the broadcast waited for it to be ready.
  On 2026-10-04, after `codex login`, all four Codex rows passed against
  Codex 0.159.0, and the four Claude Code rows against 2.1.289 once the
  trust row waited for the run log's note (its first run read the log a
  moment before the engine wrote "solo asks").

### Deferred (round 4)

- Capturing the agent's session id through the plugin agents (OpenCode,
  oh-my-pi, pi's mid-process changes, Amp, DeepSeek Harness): their plugins
  would pass it to `conductor notify`; until then they relaunch.
- A resume record that outlives `exitedRetention` (a bounded store in the data
  directory), so that a session can be resumed after it leaves the list.
- Yolo and Resume for hosted sessions (`conductor host`).
- `conductor up --resume <run>` (the API has `POST /api/runs/{run}/resume`
  since round 5).
- aider's chat-history file as its session handle.

## Round 15: copy and paste, attributions, invites into the open window, and three checks (started 2026-10-10)

The plan is `docs/round15-plan.md`: the owner's pick of the todo, one pull
request each from main.

- **Copy and paste, as Windows Terminal has them.** Before, only xterm's own
  paste (Ctrl+V, ⌘V, Shift+Insert) and ⌘C on macOS worked. Now Ctrl+Shift+C
  and Ctrl+Insert copy the selection (Ctrl+Shift+C taken from Chrome's
  element picker even with nothing selected), Ctrl+C on a selection copies and
  clears it without the interrupt, and Ctrl+Shift+V and Shift+Insert paste
  through the browser's own paste into xterm's text area, so bracketed paste
  is kept and it works where the page cannot read the clipboard (plain HTTP).
  Right-click copies a selection and otherwise pastes (`navigator.clipboard`,
  or a note to use Ctrl+Shift+V where it cannot be read); Shift+right-click
  opens the terminal's menu (Copy, Paste, Select all, "Right-click pastes",
  kept per browser). A view link copies and never pastes. The policy is
  `utils/terminalClipboard.ts`; the `?` list gains "The terminal". Tests:
  vitest (every key and click case, the setting), Playwright
  `clipboard.spec.ts` on a real shell (a word double-clicked and copied with
  Ctrl+Shift+C; Ctrl+C on a selection copying with no `^C`; Ctrl+Shift+V and
  right-click pasting a command that runs; right-click on a selection copying;
  the menu and its toggle; a view link copying, its Paste disabled and its
  paste reaching nothing; three runs out of three). No server change.

- **Codex adversarial reviews, a rule.** The owner reviews with OpenAI's
  Codex plugin for Claude Code at work, and its review of this repository
  raised eight findings (their investigation is its own report). AGENTS.md
  gains "Reviews": every pull request gets `codex-companion.mjs
  adversarial-review` against `origin/main` with a focus on the risks it
  touches, after everything is committed (`--base` reads commits only), and
  again for commits made after it; each finding is reproduced or traced
  before it is fixed or refuted, and the pull request lists them. The plugin
  (1.0.6) was installed on this machine and its first review was of this
  change: three findings, all three confirmed in the plugin's code and taken
  (commit before reviewing, the plugin's root from the registry rather than
  the newest cached copy, and no reverse `/code-review` clause, which needs
  an open pull request and skips drafts and simple ones). Its second pass
  found the registry can list the plugin per project as well as for the
  user, so the lookup became `scripts/codex_review.py`: this repository's
  installation, else the user's, an ambiguous registry refused (unit tests
  with another project's entry listed first). The third pass found three
  more, taken: a linked worktree now finds its main checkout's installation
  (git's common directory), the registry follows `CLAUDE_CONFIG_DIR`, and
  `--cwd`/`-C` are refused, the review running where the script is run.
  The fourth found the plugin also takes `--C` and `-cwd`, and an inherited
  `GIT_DIR` (a git hook's) pointed every lookup at one repository: flags
  are now an allowlist (`--base`, `--scope`), git's repository-local
  variables are dropped, and the `GIT_DIR` test fails without the fix.
  Security findings, from a review or otherwise, stay out of this public
  repository until fixed (the owner's call): AGENTS.md says where they go.
- **An invite goes to the open window, not a reload.** Before, a
  `conductor://` invite the app received while its window was open loaded
  the join page in full, dropping whatever the window held. Now the main
  process sends it over the bridge (`conductor:invite`, with an id) once the
  page has said it listens (`conductor:inviteReady`, from the preload's
  `onInvite`, the sender checked against the main window), and the workbench
  routes to `/join/<token>?server=…` in place (`plugins/desktop-invite.client.ts`,
  the server as `joinServer` reads it: lower-case host, no default port).
  The page reports the invite taken (`conductor:inviteTaken`) only once the
  router has arrived; until then it stays pending, the latest winning, with
  a 10 s fallback that loads the join page in full (for a page from before
  the bridge, a refused invite, a failed navigation). While the main frame
  loads a document neither word counts, since it may come from the page
  being replaced; when loading stops the page is asked again
  (`conductor:inviteAsk`). The join page is keyed by token and server, and a
  chat thread from another server by its server too (`chatThreadKey`), so an
  in-place invite never shows or sends one server's state on another's
  page. Codex reviewed it four times: a late "ready" from the outgoing page
  and a host written in capitals or with `:443` could each lose an invite;
  the page said "taken" before its navigation landed; the same token on
  another server reused the old join page; and chat threads could cross
  servers. All fixed, the fourth pass approving. Tests: vitest
  (`InviteDelivery`: sent at once, held until ready, the latest wins, a late
  ready or take during a load ignored and asked again, a refused invite
  falling back, a stale id; parser-to-route round trips; `chatThreadKey`),
  Playwright `invite.spec.ts` (the invite routes in place and is taken,
  refused ones answer false, the same token for another server asks that
  server anew; the specs that use the join page pass), and the desktop
  smoke test (an `open-url` invite into the running app keeps the window's
  state).

- **THIRD_PARTY_NOTICES: the licences of what ships.** Generated by
  `scripts/notices.py` (standard library only; `make notices`) from what each
  build carries, not what builds it: the Go modules compiled into the
  binary (`go list -deps` for linux and darwin, amd64 and arm64, plus Go's
  own licence at the pinned toolchain), the npm packages in the web bundle
  (`web/build/bundledPackages.ts`, a Vite plugin listing the client
  bundle's modules and assets during `make web-build`), the desktop app's
  production packages and Electron, the Inter font and the Lucide icons.
  Five packages ship without their licence text; the upstream texts are
  kept in `scripts/notices/` (lazy-val's is the standard MIT text with its
  declared author, since no copy exists upstream). Notices no package
  licence carries are added: a source file's own comment when its copyright
  holder is not one its package's licence names, for every Go file compiled
  for the four platforms (the runtime's memmove from Inferno, the math
  package's Sun Microsystems notices, keywrap's author) and every package
  file the web bundle's code was built from, its workers' builds included
  (xterm.js crediting Fabrice Bellard, the marked copy inside Monaco, the
  JSON worker's glob crediting Nick Fitzgerald, the DOMPurify Monaco
  vendors, whose banner says "(c) Cure53" with no "Copyright"); 57 in all. Go runs at exactly
  the toolchain go.mod pins (`GOTOOLCHAIN`), checked, so a newer go on the
  PATH cannot scan its own sources under that name. And what a package
  builds from other projects (Oniguruma's COPYING for the wasm Shiki's
  engine inlines; DOMPurify's licence and the Codicons font's attribution
  under CC BY 4.0, both of which Monaco's own notices leave out;
  tm-themes' and tm-grammars' NOTICE files for the themes
  and grammars Shiki ships, every one a chunk of its own, taken at the
  versions Shiki 4.4.3 was built from and pinned to it, so an upgrade stops
  the script until they are taken again). Chromium's notices ship in the
  desktop app's resources, since electron-builder deletes them from a macOS
  app. Identical texts print once; the file is about 1.1 MB, most of it the
  grammars' notices. Codex's reviews found these gaps in six passes; each
  was confirmed in the files and is pinned by a Go test, the comment scan
  by Python fixtures (`scripts/notices_test.py`). The file is embedded (`notices.go`) and served at
  `/third-party-notices.txt` by every server and switchyard, linked from
  the switchyard pages' footer and Settings → the app's License row; it
  ships in the desktop packages (`extraResources`) and the Docker image
  (`/usr/share/doc/conductor/`). CI's go job checks it is current
  (`notices.py --check`); AGENTS.md says a dependency change regenerates
  it. Tests: Go (the direct modules named at their versions; served
  everywhere), vitest (`bundledPackages`, the About link), the desktop
  packaging test, Playwright (the link opens the text).

- **A right-click is the program's while it holds the mouse.** A probe
  with a program that asks for SGR mouse reports (as Codex's TUI does)
  showed clicks, drags and the wheel reported to it, as they should be,
  but a right-click reported and then pasted the clipboard into it as
  well: the terminal's own right-click (round 15's copy and paste) did
  not look at the mouse mode. Now, as in Windows Terminal, a right-click
  over a program that holds the mouse is the program's alone; Shift (with
  which xterm takes the mouse back) still opens the terminal's menu and
  Shift+drag still selects; a view link, whose reports reach nothing,
  copies and opens the menu as before; when the program lets go, a
  right-click pastes again. What a right-click does is decided by its
  press (`RightPress`): on Windows the menu event comes after the release,
  and a program that let go in between, or a Shift let up in between, no
  longer turns the click into a paste or swallows the menu. The
  keyboard's menu key always opens the menu (noted as it goes down, since
  Firefox on Windows sends its menu event like a click's). On a Mac
  nothing takes the mouse back (xterm's Option forcing also turns
  Option-click into cursor keys for the program), so a program that holds
  the mouse gets Shift+clicks too; ⌘C and ⌘V still copy and paste.
  Codex reviewed it seven times (the press deciding the click, the
  forcing key at the press, Mac Control-click, the keyboard's menu in
  Chromium and Firefox, an abandoned press, a racing spec), the seventh
  approving. Tests: vitest (`rightClick`, `RightPress`, `menuPress`,
  `menuFromKeyboard`, `forcesSelection`), Playwright `mouse.spec.ts` (a
  program logging what it reads: the right-click reported and nothing
  pasted, the wheel and a drag reported, Shift+right-click opening the
  menu and Shift+drag copying with the program hearing neither, the menu
  key after an abandoned press, a press and menu event sent apart with
  the program letting go between them, right-click pasting once it lets
  go; it fails on main's build at the paste, and each later step fails
  without its fix). The check with the real Codex and Claude Code in the
  installed app comes with the next release candidate.

- **The mouse with the real agents, and Shift+drag over a program that
  asks for every move.** Checked on 2026-10-11 in the installed v0.7.0-rc.7
  Windows app (its server in WSL) with Codex 0.161.0 and Claude Code
  2.1.296, driven with the system's own mouse events. Both agents now turn
  mouse reporting on (Claude Code's full-screen view too). The wheel
  scrolls each agent's own view, xterm's stays put; a click and a drag are
  the agent's (Codex draws its own selection); a right-click is the
  agent's, no menu and no paste of ours (Codex copies its own selection,
  "Copied 35 chars to host clipboard"; Claude Code pastes the clipboard
  itself, the page reading nothing); Shift+right-click opens the
  terminal's menu over both. In a shell with no mouse reporting a drag
  selects, a right-click copies and clears it, the next pastes. But a
  Shift+drag left no selection over either agent: both ask for every move
  (1003), xterm reports a move with no button held, Shift or not, and
  takes the report for typing, which clears the selection; the probe of
  `mouse.spec.ts` asked for presses and drags only. Now (#115), while a
  program asks for every move, a move with no button held is kept from it
  while Shift is held or a selection shows, after xterm's own listeners on
  its screen have seen it (link hover still works); a click is the
  program's and clears the selection, and its moves are the program's
  again. Codex reviewed it three times, the last two approving. Tests:
  vitest (`withholdsMove`, `pressClearsSelection`), Playwright (a probe
  asking for every move, and one in xterm's first encoding and on a view
  link; both fail on main's build).

- **Codex's hook trust lasts.** Checked live on 2026-10-10 with the real
  Codex 0.161 in a throwaway home (its own `CODEX_HOME`, a copy of the
  login, deleted afterwards; no Enter typed into a startup screen).
  Answering "Hooks need review" with trust writes one table per hook to
  Codex's `config.toml`, keyed by the hooks file, the event and the hook's
  place in it (`[hooks.state."<…>/.codex/hooks.json:stop:0:0"]`), holding a
  `trusted_hash` of that hook's definition. A second launch, and every one
  after, ran the hooks without asking. Changing a hook's definition (the
  test moved the `conductor` binary the command names) made Codex ask
  again, for that hook only. So the question comes once per machine, and
  again only when Conductor's hook command changes: a `conductor` binary at
  a new path (a build run from another checkout), or a release that changes
  the hooks Conductor writes. The desktop app runs its binary from one
  place across updates, so an update alone does not ask again. Nothing to
  build; the todo's entry is closed. Round 13's note that `codex exec` did
  not run the hooks after a trust was not looked at again: Conductor
  launches Codex interactively, and those launches keep the trust.

- **Hardening from the review and an audit.** The Codex review's findings
  (investigated before the round) and an audit by OpenAI's defensive-security
  model led to these changes, one pull request each. Each was reviewed by
  Codex until it approved, and each has Go tests (and vitest and Playwright
  where a person sees the change).
  - **Viewers on links** (#101). A link's role is checked again as a viewer
    attaches, under the lock a revoke takes. Every revoke, an expiry, a
    forgotten run, a switchyard run that no longer names a session and the
    kept-link sweep close the viewers attached through the link. A guest page
    whose link expired says so.
  - **Submissions on a host** (#100). A `conductor host` viewer's
    submissions wait in a bounded queue of their own, in order, each with its
    deadline from arrival.
  - **Files on a host** (#103). A `conductor host` session refuses the files
    of the server on its machine, as a server session does. It knows them
    from where `conductor serve` would find them: `~/.conductor`, the
    desktop app's directories and settings, `CONDUCTOR_DATA_DIR` and
    `CONDUCTOR_CATALOG_PATH`. A config file elsewhere comes with
    `--server-config`, and a data directory the Windows app moves for its
    WSL server with `CONDUCTOR_DATA_DIR` (README, the Files tab).
  - **Neovim** (#104). The editor's Neovim is kept for the owner's own
    windows. A link or an invite edits with the editor's keys and Save. On a
    host, a server's window is the owner's only with `--server-is-mine`, for
    a server on this machine. The Neovim child inherits no `CONDUCTOR_*` or
    loader variables.
  - **Logs** (#105). Request and panic log lines name a request by its route.
    A generated workbench token is kept in a 0600 file under the data
    directory, and its path, never its value, is shown.
  - **git** (#106). Conductor's own git calls start no program a repository
    configures (hooks, fsmonitor, pager, external diff, textconv, filters).
    Worktrees check out in two steps. `.git` is read only in the Files tab.
  - **The switchyard** (#108). It is told a published session's state, not
    its chat or activity, and less of its details. Its workbench token has no
    role on published sessions. Its stop ends the publication, not the
    session. `conductor host --link` mints a link over the host's connection.
    A fresh desktop install says its sessions are published, and the docs say
    what a switchyard is trusted with.
  - **Slow viewers** (#109). A client's transport closes on its own goroutine,
    never under the session's lock. Revokes and shutdowns wait for every
    client still closing, and those count toward the viewer cap. A viewer
    moving to the relay takes over its own slot. The registry asks sessions
    outside its lock. A file larger than about 960 KiB opens cut short and
    marked truncated.
  - **Relayed traffic** (#110). What hosted sessions' viewers send their
    hosts is bounded per source address (`viewerRelayKBps`) and in bytes in
    the host's and each viewer's queues. A save is waited for while its
    connection lives, and its answer marks saved only the text it sent.
  - **Desktop tests** (#107). They fetch Electron's binary before they start.
  - **Folders** (#112). A launch's working directory opens through the
    root it was checked against, so the folder a session starts in is the
    one the check named.
  - **Saving** (#113). A save asked for while another is on its way says
    so under the editor's tabs instead of passing silently; the next save,
    once that one is answered, saves what changed since.
  - **A relayed viewer's last frames** (#114). What a hosted session's
    viewer sent just before its connection closed reaches the host before
    its leave (a reply box sends, then closes): its connection is read for
    at most 2 s more once a write to it has failed, and nothing after a
    frame dropped then goes. It was #110's regression, found by the
    v0.7.0-rc.7 release run (a relayed submission's test, 4 in 120 under
    load before, 600 of 600 after).

- **v0.7.0-rc.7 in the app, and the sidebar's five tasks walked once.**
  Tagged on main at 45bd86f (#100–#113) on 2026-10-11; the switchyard runs
  it (rc.6 kept as `conductor.prev`), and the owner's Windows app was
  updated to it (the owner answered the installer's admin prompt). The
  mouse check is above. The five tasks of `docs/sidebar-tasks.md` were
  walked once in that app, as the script's newcomer would, with a
  throwaway crew of two Codex members and a Claude Code one. Each
  intended path held: Needs you on top with the run's block and the member
  asking first, answered from the row; Share on a member's row making and
  copying one view link in one step; the run header's Stop asking in the
  row and stopping every member; Crews → the crew → Runs → Open showing
  the earlier run; the words "Saved crew" and "plans … nothing runs until
  you launch one" against "run started 09:44 · 3 agents". What went wrong
  is in `docs/tasks-todo.md` (Bugs): a Codex member's command approval
  missed or shown as "terminal bell", Codex's turn-end bell leaving a
  member in Needs you, Codex's trust and update questions' words, and
  small layout slips. The watching, with two coworkers, stays the
  owner's.

- **Codex's questions** (#121). What the rc.7 app showed wrong with Codex
  0.161 is fixed. A command approval ("Would you like to run the following
  command?") is a question with its words and choices (`y`, `p`, Esc),
  however the hooks file is set up: questions an agent asks during its work
  (a catalog question marked `anytime`) are read off a model of the
  terminal's screen (`internal/session/screen.go`), since Codex redraws
  only the cells that change, and while one shows nothing is typed into it,
  neither a person's reply nor a crew's prompt (a handoff waits for the
  answer). A done is no longer undone by its own turn's bell, which Codex
  rings as it ends a turn; a new turn's bell still asks, unless it comes
  within half a second of that suppressed one (the bell's debounce; fixed
  in #170, below). The trust
  question's "No" says it quits. The update question reads "Update available
  0.161.0 → 0.162.1" and offers "Skip until next version" (the key `3`,
  checked against the real Codex in a throwaway home: it skips at once and
  never touches the install). Codex reviewed it ten times, the tenth
  approving. Tests: Go (the screen model with a fuzz target, about 25
  approval cases, the turn's bell, a crew prompt waiting for the answer),
  Playwright (`approval.spec.ts`, `trust.spec.ts`). Still to see by hand: a
  real approval in the next release candidate's app.
- **More hardening** (one pull request each, each reviewed by Codex until it
  approved, Go tests and, where a person sees it, vitest and Playwright):
  - **Kept links** (#117). A switchyard saves and deletes a kept link's file
    in one order, deletes one it could not at once on its next sweep, and
    tells the host a revoke is done only once the file is gone
    (`store_unavailable` until then). A connected host's links are never
    swept, however long it stays connected; an open host's links give their
    place in the address's count to a new link once their host has been gone
    five minutes, and only when that room is needed.
  - **A host's control connection** (#118). What a `conductor host` writes
    to its server goes out from one writer per connection: its own messages
    first, relayed viewers in turn, a viewer too slow to keep dropped alone,
    and a server that reads slowly (a switchyard's bound on what open hosts
    relay) never closes the connection.
  - **Files** (#119). A deny entry not on disk is matched by its path; a
    server session also refuses other Conductors' files at their usual
    places on the machine (`~/.conductor`, the desktop app's directory, its
    settings and the data directory they name, which the app passes as
    `CONDUCTOR_DESKTOP_DIR`), not every directory another server could be
    configured with; a view
    link reads nothing of `.git` nor git's settings and credential files; the
    Files status lists the folder's own working tree; a show reads the path
    from the commit its revision names.
  - **Run updates** (#120). A run's members carry a revision to the
    switchyard, which takes only newer ones; a failed sync is tried again.
  - **Writes to a program** (#122). Every write to a session's program
    (keys, a submission's paste and Enter, a crew's prompt) goes through one
    writer per session, in order, and a sender waits at most 10 s for it. A
    write not yet begun when that time runs out fails its sender alone, and
    once one has run out the next are refused at once; a submission whose
    text has begun is accepted all the same and finishes when the program
    reads again, keeping the session's turn until then. The host's own
    terminal keeps waiting for its program, as a terminal does. On a host, a viewer's keys and editor requests leave the frame loop
    for bounded queues. An editor's Neovim keeps to its request's time and is
    registered only while its viewer is attached.

- **v0.7.0-rc.8 in the app.** Tagged on main at 4c79c18 (#114–#123) on
  2026-10-12; the switchyard runs it (rc.7 kept as `conductor.prev`) and the
  owner's Windows app was updated to it. With the real Codex 0.161, a
  command approval was detected with nobody watching the session, with its
  three choices; answering it from the row worked, and the member stayed
  done after its turn. Codex's update question still read "Update now
  (runs" there, where the stub's reads its heading: issue #165.
- **The backlog on GitHub** (#171). The owner, 2026-10-13: the todo's
  entries became GitHub issues (#126–#163), worked on a kanban project board
  whose Status runs Backlog → Ready → In progress → In review → Done.
  AGENTS.md gains "Issues and the project board": every bug known and every
  feature set aside is an issue with its labels; a bug found while working
  is still fixed in that round and gets an issue; a card is Done, and its
  issue closed, once its fix is on main (`Fixes #N` in the pull request that
  finishes it, `Part of #N` closing nothing); security findings never
  become issues until their fix has shipped. `docs/tasks-todo.md` keeps
  only where each entry went; the board helper that moved a card went with #272.
- **A session's end gives its link viewers their last output** (#124). A
  hosted session's guests used to lose what the session printed last and
  were told their link was revoked (4403): the server ended the session's
  links by revoking them, and a revoked viewer is written nothing more. The
  end now has its own path: a viewer closed by the session's end is first
  written what was queued for it, then `session_ended` (4410), on hosted,
  published and server sessions alike; a revoke still writes nothing more
  and stops such a drain. A closed viewer's connection is cut 5 s after its
  close; a publication stays 5 s past its session's end so a revoke still
  reaches the switchyard. Codex reviewed it ten times, the tenth approving.
  Tests: Go (hosted, published and server sessions' last output, the drain
  stopped by a revoke, an expiry and a session leaving), vitest
  (`closedByTheEnd`), Playwright (`hostedend.spec.ts`). Still by hand: a
  guest on WebRTC in a real browser seeing the last output and "session
  ended".
- **A new turn's bell** (#170, issue #135). A bell is paced (one attention
  change per 500 ms), and the pace was stamped before the bell was weighed,
  so the bell that ends a turn, which changes nothing since #121, kept the
  next turn's first bell out when it followed within half a second. The
  pace now counts only bells that change something; a turn after a done
  begins at its first Enter or other state, and output read in the ended
  turn is its own, a notification split between reads included. Go tests.
- **Tests that wait for what they mean** (#177, issue #136). About twenty Go
  tests and two Playwright specs failed on a loaded machine; each was
  reproduced under load, traced, and fixed at its cause (most waited a
  fixed time for an event; `shortcuts.spec`'s G chords needed their two
  keys sent at once, Playwright's acknowledgement of each key taking up to
  a second under load). Three causes were the product's, each with an issue
  closed by it: a viewer let in as its session left was told 4404, not 4410
  (#173); a run chat message posted as a viewer attached to another member
  could miss it (#174); and Enter after a word the editor was suggesting
  took the suggestion and left the line unbroken (#175,
  `acceptSuggestionOnEnter: 'smart'`).
- **A link's going reaches a host, and a line typed for it holds the
  session** (#172). The owner's decision, 2026-10-12, stricter than #122's:
  a submission whose text was typed and whose link was then revoked or
  expired gets no Enter; the session's turn stays held, its view saying
  "A line was typed and not entered: type in the terminal to continue"
  (#1116: the same words for every line whose Enter was kept out), until a person types in the terminal (a terminal's
  own reports and the pointer's do not count) or the session ends; while it
  holds, the reply boxes take no reply, a question on the screen shows over
  it, and at most 64 submissions wait. A host now hears why a viewer left
  (`viewer_leave` with a `reason`) and when a link its viewers joined
  through goes (`link_gone`, timed on the server's clock), keeps one
  credential per such link, and withdraws what such a viewer asked for; a
  host that loses its server counts every such link gone. A host viewer's
  attaches run one at a time, each tied to the transport its hello came
  over. Codex reviewed it 21 times. Tests: about forty Go tests, vitest,
  and Playwright `held.spec.ts` (two tests), which also showed that CI's
  Chromium now draws WebGL2: a spec never reads terminal text from the
  page, only what the stub wrote, the API and `data-*` state.
- **An agent's own question outlasts its turn** (#193;
  `docs/plans/codex-needs-you.md`, Part B). An agent asks and then waits by
  ending its turn, and the turn's done replaced the question: it left Needs
  you, the sidebar, the Yard and the run's card just as the agent waited. A
  question the agent says is its own (`conductor notify --ask`, which the
  skill now uses, and the MCP tool `ask`) shows until it is answered: in the
  turn it was asked in, the agent's work (a `working` report, Codex's
  working title) and another wait set it aside, and that turn's done shows
  it again, the same question (its id and since, so a reply under way keeps
  its Enter); after the done it goes with a person's keys or reply, the
  agent's clear or next question, or the agent at work on a prompt it took
  (#1456: a turn it begins by itself only sets the question aside). A
  question a reply or a person's keys reached is never set aside. A plain
  `--state needs_input` (OpenCode's, DeepSeek Harness's and aider's waits)
  gives way to done as before. A handoff typed while the question is set
  aside, its Enter after the done, is entered all the same and answers
  nothing. Hosted sessions carry the mark both ways (`attention` with
  `ask`). Tests: Go (the plan's orderings P1 to P29 in `internal/session`,
  the routes, the CLI and the MCP tool, the host, the crew's handoffs),
  Playwright `askwait.spec.ts` (a Claude Code stub's question on its row,
  the Yard and the run's card after its turn, answered from the row; a Codex
  stub showing Working, then the question at its done).
- **A question is answered once: first response wins** (#207, the rest of
  #193; `docs/plans/codex-needs-you.md`, "Who may answer a question: first
  response wins", with the owner's decisions of 2026-10-15). A question the
  session shows is open, claimed, resolved, consumed or withdrawn, and one
  function (`resolve`) records an answer. A reply naming the question (the
  row's 1–9, the bar's choice or line, the chat's choice: `answer` over the
  server's WebSocket, WebRTC or the relay) claims it as the writer takes
  its keys, a fresh token each time, and resolves it once the last byte is
  written, recorded by the sender's name (`lastAnswer`, the chat's
  "Answered by", an `input` entry). Meanwhile every other reply is refused
  as being answered, and afterwards as answered by that person (the result
  is kept by id for the last 64 questions, so a late click or a retry gets
  it), the line at the foot of the page saying which. No timer ends a question or a claim
  whose write began; only a write refused before it began, or a reply's
  line whose Enter is left out (a prompt or a startup question in its
  pause, its link gone), releases the claim, the session's turn then held
  with the question held over (Ctrl+U shows it open again; an Enter, or
  its choice, consumed). Keys typed in the terminal, a line naming no
  question (`submit`, a chat to the agent, a crew's prompt, a handoff, a
  broadcast) and the terminal's own reports answer nothing: they consume a
  question read off the screen whose answer they pick, an Enter among them
  withdraws a bell's, an OSC notification's or the pattern's wait, a
  person's keys withdraw the agent's own question set aside, and a question
  the agent reported stands until the agent moves on or a reply names it;
  nobody is recorded as answering in the terminal. A bell's or an OSC
  notification's wait is also withdrawn by the screen moving on: every
  session keeps a model of its screen, the baseline is its first quiet
  after the wait, and three rows changed by more than eight cells each
  withdraw it (`source:"screen"`). aider's notifications command reports
  `done`. Gone: the answer by stamp (`answered`, `claims`, `noteAnswering`,
  `answerReached`, `answerWhen`, `typedAt`). Tests: Go (`claim_test.go`:
  the brief's list, and one table of every clearing path through release
  and reclaim; the orderings S1 to S30 across `internal/session`, the
  server's WebSocket, the host's peer, the crew's handoffs and aider's
  assets), vitest (`reply.ts`'s words), Playwright `answered.spec.ts` (the
  refusal names who answered; keys in the terminal leave the question until
  the agent moves on; a page that joins after the answer shows who gave it;
  a bell's wait gone with the screen moving on, and with an Enter).

- **v0.7.0-rc.10 in the app** (2026-10-14, 64629ca). The switchyard runs
  it (rc.8 kept as `conductor.prev`; rc.9 was tagged but never deployed)
  and the owner's Windows app was updated to it. The by-hand check left by
  #124 passed: a guest in Chrome on a view link through the switchyard,
  connected over WebRTC directly, saw a hosted session's last output line,
  then "session ended" with its exit code, not "link revoked".
- **v0.7.0-rc.11 in the app** (2026-10-17, c3666d9). Tagged after #207,
  #216, #223, the notes (#215), the AGENTS.md rule (#244) and the four
  flaky-test fixes (#245, #246, #248, #249), with main green at the tag.
  Published as a prerelease, not a draft, on the owner's decision, so the
  desktop app's updater can find it; the switchyard runs it (rc.10 kept as
  `conductor.prev`; health 200, an open host re-registered in 4 s). The
  owner installed the Windows package by hand six minutes after it was
  published, so the rc.10 app's own update was not exercised; what the
  prerelease did show: the rc.11 app's start-up check answers "update not
  available (latest 0.7.0-rc.11)" where the draft releases had answered a
  `latest.yml` 404. The self-update from a running rc.11 app to the next
  prerelease is the check left for the next cut.
- **The historical review process** (#184, 2026-10-14; superseded for current
  work by the task flow in `AGENTS.md`, which #272 reduced to GitHub's own
  primitives). These were the owner's rules
  after review loops of 20 to 30 rounds. A change to a state machine, a protocol,
  concurrency or a security behaviour starts with `docs/plans/<branch>.md`
  (the events, their orders, the invariants, the scope, the tests),
  reviewed before code. A bug the change introduces, exposes or needs is
  fixed with it; an independent one becomes an issue and the owner says
  whether it is fixed now, in a pull request of its own. Review rounds are
  bounded: one for docs, two for a plan, three for code before the
  findings are sorted, five the stop where the owner decides. The review
  script refuses a branch behind its base, so a review is of what will
  merge, and changes that touch the same files are worked one after
  another.
- **A host's line waits for its server to be heard** (#182). Before it
  enters a line typed by a viewer who joined through a link, a `conductor
  host` requires its server to have been heard from within 15 s; it pings a
  quiet connection every 5 s and gives a connection up after 2 minutes
  unanswered, and the server pings every 5 s while a link someone joined
  through stands.
- **A relayed viewer that falls behind waits on its host** (#185). Past
  512 KiB queued for a relayed viewer, the server tells its host
  (`viewer_behind`), and the host holds that viewer's frames until it
  catches up, so the host's one connection carries what each relayed
  viewer takes; a hosted viewer's socket holds at most 128 KiB unsent on
  Linux.
- **The editor's Neovim takes a substitute** (#188, issues #164, #178–#180).
  Neovim previews `:%s/a/b` as its replacement begins and reports the
  preview with no changedtick, which the bridge could not decode, so it
  lost Neovim at the second `/`. The bridge now reads every notification
  itself, never relays a preview, and turns `inccommand` off. A Neovim lost
  rather than quit keeps its tab's text under a banner with Copy and
  Reopen; keys on their way settle before a tab is let go (`settled`);
  keys Neovim's full input buffer refuses are shown, not dropped.
- **A quick reply names the question it was shown for** (#192, issue #133).
  Every question has an id; a choice or a reply (the sidebar, the Yard, the
  reply bar, the chat, the number keys, a guest on a link) carries it, and
  one whose question is no longer waiting is refused, nothing typed, the
  next question kept. Codex's startup questions take only their own
  answers, read from the screen.
- **A question reads whole** (#191, issue #187): the sidebar's row, the
  Yard's card, the reply bar and a run's card wrap the question rather than
  cutting it to one line; the Yard's focus column scrolls on a short
  window.
- **Codex's bell and its state** (#194, #205, issue #186). Codex launches
  with no bell for a question it asks while it keeps working
  (`tui.notifications` without `async-question`) and with its state in its
  window title (`tui.terminal_title`): checked with the real Codex 0.161,
  the title reads "Starting", then "Working", then "Ready". A title that
  says Codex works is read as a `working` report, so a Codex member's
  stale Needs you gives way while it works; it never overrides a question
  on the screen, a held turn or the done of the turn just ended.
- **What a link's viewer sends passes the link's check** (#198). A
  keystroke, a save (each part, and again before its commit), a file read,
  an editor's open and a chat post from a viewer who joined through a link
  are acted on only while the link still opens the session; a refusal says
  `revoked` or `expired` in words the page shows. A write the program had
  begun to take when the link went still lands (the owner's decision).
- **A host's connection to its server** (#204, issue #183). The server's
  own messages to a host go ahead of the frames it relays, and nothing still
  queued for a link's viewers is written after that link's going; the host
  vouches for its server only by its own answered pings (the owner's
  stricter choice: while a server pauses its reading past the bound, a
  link's line waits within its own time and is then refused); a relayed
  save and an offer's answer run off the host's read loop.
- **A plain connection to another machine needs saying so** (#212).
  `conductor host` refuses a plain `http://` or `ws://` server that is not
  this machine unless `--insecure`, then warns; `conductor up` and
  `conductor crews` the same for a plain `http://` server (they take no
  `ws://`); a server's uplink needs `rendezvous.insecure`;
  the app's Settings refuse such a switchyard with the words why. Only
  lower-case `localhost` and loopback addresses count as this machine.
- **The terminal fills its pane** (#200, #209, issues #189, #201): the
  terminal's 12rem minimum is gone wherever it is shown (the editor
  column, wall tiles, the Roundhouse, run tiles, the paste page), so its
  last row and cursor stay inside a short pane.
- **Test races** (#199, #210, #222, #216, issues #190, #202, #211,
  #217–#219): `chat.spec` waits for a member's first turn to end before
  posting its question; the specs with a hosted session (`chat`,
  `hostedend`, `linkcheck`, `sidebar`) find it by the id its host
  registered and end it through the host before the host is killed; the
  wall test keeps its tile alone. Two more made deterministic after #207's
  merge (#245, #246, issues #242, #243): the queue test counts the
  goroutines its queue started rather than the process's, and
  `mouse.spec` measures a cell from the terminal's settled box and the
  grid the page draws (`data-cols`/`data-rows` on the terminal host).
- **A narrowed wall tile draws its rows on their rows** (#223, issue
  #221). xterm.js 6.0's reflow of a tile with no scrollback moved the
  screen one row past its buffer when the wall narrowed the tile with its
  cursor above the last row and longer lines above it, so the tile drew
  its rows rotated by one and its cursor off its row. Tiles keep a
  1000-row scrollback (a terminal is never made with none), fit without
  the scrollbar's gutter their pane hides, and the wheel over a tile
  scrolls its history, passing to the page at either end.
- **An agent's own question stays in Needs you after its turn ends**
  (#207, issue #193; the model in `docs/plans/codex-needs-you.md`). A
  question an agent asked (a hook's, `conductor notify --ask`'s, the MCP
  ask, Codex's bell) outlasts the done of the turn that asked it, until
  someone answers. First response wins: a question is open, claimed by the
  first answer on its way, resolved when that answer lands, consumed when
  keys typed at its dialog take it, withdrawn when the screen moves past
  it; only a resolve records an answer, raw keys naming no question answer
  none, and a claim whose write is refused or stranded goes back to open.
  Twelve Codex rounds; every finding reproduced with a test and fixed, but
  for round 12's three, which the owner set aside as issues #224–#226 (a
  startup dialog drawn before a stranded line's hold; a wrapped row
  rewritten after the screen grew; a synchronized frame ending on the
  alternate screen).
- **The work flow on GitHub's own primitives** (#252, #254, #273, #275,
  #283, issues #251, #272, #274, #282). The scripted issue workflow #252 and
  #254 added (helpers that claimed an issue and kept review receipts and
  budgets, a CI job checking them, skills and templates to match) gave way
  the next day to GitHub's own (#273, about 11,500 lines removed): one
  issue, one `issue-N` branch in a worktree of its own, one pull request, a
  draft from its first commit with `Fixes #N` or `Part of #N`, the checks of
  every affected surface before each push (`docs/checks.md`), every review
  comment answered, and the owner merges. `AGENTS.md` says it in a dozen
  lines, `CLAUDE.md` is `@AGENTS.md`, and `ci.yml` gains `required-checks`,
  a job that is green only when every other job passed. The workflow #273
  added to run Claude Code on ready pull requests went with #275: no
  Anthropic credential goes into CI. A test that fails a pull request's own
  checks is fixed in that pull request and named in its body; a flake seen
  once that blocks nothing is a line in the standing issue #281 (#283).
- **Checks: a Mac, two races, CI's checks run locally, the weekly runs**
  (#255, #267, #270, #276, #287, issues #256, #220, #269, #271, #286). On an
  Apple Silicon Mac 21 Go tests and 39 Playwright specs failed that pass on
  Linux; all but one came from the machine (`/var` and `/tmp` are links,
  APFS ignores case, the configuration directory is `~/Library/Application
  Support`, no Neovim, bash 3.2), and the tests and their harness now allow
  for most of it, the product unchanged. Not yet: one clipboard spec and
  three mouse specs still expect Windows and Linux keys (⌘C, a Shift+right
  click), which is the owner's call, and the last Bash change was checked
  on Linux, not in a full e2e run on the Mac. The e2e harness needs Bash 4 or later with
  a numeric microsecond clock, finds one on the PATH for its stub agents,
  and stops at once without one. The one Mac failure that was the product's
  was #285: with `ice.publicIp` set, a host's IPv6 addresses were still
  advertised beside it, since the rewrite rule replaces the address's own
  family alone; the peers now gather on that family alone (the mux shown
  through `familyMux`, the network types narrowed), and the mirror case, an
  IPv6 address given on an IPv4 machine, is tested on every machine. Two test races (`credential_test`'s begun write, the serve
  test's terminal) were reproduced under load and fixed in the tests. `make
  preflight` runs CI's checks on this machine, Linux, from the committed
  head, and writes a receipt with a log per step under the git common
  dir's `preflight/`; `--machines linux,mac,windows` runs the Mac's rows
  too (over `ssh mac`) and the Windows host's, and a list without `linux`
  runs only the machines it names. CI's darwin builds are not among the
  local steps. A failed step, an unreachable machine or a subset run makes
  a failed or partial receipt, never a silent skip. The weekly
  `nightly` and `live` workflows, which failed on both their runs, install
  pi and Amp from their new packages (`@earendil-works/pi-coding-agent`,
  `@ampcode/cli`), check Amp's `--dangerously-allow-all` by use since its
  `--help` leaves it out, and run the live tier on Ubuntu 22.04; the catalog
  names pi's new site, github.com/earendil-works/pi.
- **A host back from away clears a question answered meanwhile** (#259,
  issue #208). A `conductor host` now sends its session's attention on every
  connection it starts, the empty state included, in order with the
  session's other changes. The server keeps the attention it had when a host
  went, so a question answered at the host's own terminal while the host was
  disconnected stayed in the listing (the sidebar, the Yard, a switchyard's
  view) as Needs you until the attention next changed; it now leaves when
  the host is back. An attention retry under way when the connection is
  replaced tells the new connection. No protocol change: one more
  `attention` message, the empty one.
- **The Launch dialog's host command carries `--insecure` when the host
  needs it** (#260, issue #213). With the workbench open over plain
  `http://` from another machine, the "On this computer" tab's `conductor
  host --server …` command carries `--insecure`, without which the host
  refuses such a server (#212), and a notice under it says why: the
  session's output and its viewers' keys would travel in the clear and
  unverified, and a workbench served over https needs no flag. The dialog
  reads the address as the host does: `localhost` in lower case and loopback
  addresses are this machine, `LOCALHOST` and `127.1` are not.
- **The Files pane on a very short window** (#261, issue #203). At 1440×230
  the pane's section tabs, filter and breadcrumb took all its height, and
  the tree's rows were laid out under its foot, out of a click's reach. The
  tree keeps a few rows' height and the pane scrolls as a whole when the
  window is shorter than that; the Explorer's hint ("Paths the agent prints
  in the terminal are clickable") gives way below 360 px of window height.
- **Copilot, Cursor, Antigravity and Goose report working** (#262, issue
  #195). The four reported their turn's end and their tools' results and
  nothing in between, so a question one of them asked with `conductor notify
  --ask` or the MCP `ask` tool and then carried on from, or any other wait
  raised mid-turn, stood until the turn ended. Their hooks now report
  `working` from the pre-tool event and, where the agent has one, the
  prompt-submitted event (Copilot's already did), as Claude Code's
  `PreToolUse` does, and such a wait gives way while the agent works; the
  agents table names the events. Antigravity's payload names no event: its
  pre-tool call is told from the post-tool one by the `error` field, which
  only a tool that ran carries. These four install their hooks by hand, so
  hooks installed before this release report as before until installed
  again: Install on this machine on the Events page, or `conductor hooks
  install <adapter>`.
- **The Events page says what reports working** (#264, issue #206). On the
  Routing tab the `working` event reads "An agent is at work", and the line
  under it names what reports it: a prompt submitted, a tool about to run
  (the hooks), Codex's title saying Working. The line wraps rather than
  being cut to one.
- **A wrapped row rewritten after the window grew reads what was drawn**
  (#265, issue #225, one of the three set aside in #207's review). The
  screen model reads a wrapped row joined to the next up to the width it
  wrapped at, and a row rewritten in place after the window grew kept that
  join, so the cells newly drawn past it were dropped: a startup question
  still on the screen could be withdrawn after a held key, or a submission
  let into its dialog. A character other than a blank written at or past
  that width now ends the join; blanks repainting the growth's padding keep
  it.
- **A synchronized frame ends for both screens** (#266, issue #226, set
  aside in #207's review). The end of a synchronized update (`CSI ?2026h` …
  `CSI ?2026l`) laid out only the screen selected at that moment, so a frame
  that erased and redrew the main screen after a resize and ended on the
  alternate screen left the main screen counted as cut: a question the frame
  had erased (Codex's approval, with its outcome drawn) stayed, and typed
  text was refused until the program next erased the whole screen. The end
  now lays out every screen the frame erased whole, whichever is selected.
- **Codex's update question reads its heading** (#268, issue #165). In the
  rc.8 app Codex's update question read "Update now (runs": Codex draws it
  over its splash and writes only the cells that change, so the output's
  tail held "Updat available" and the heading matched nothing there. A
  startup question's words are now read off the session's screen model,
  where the heading reads whole ("Update available 0.163.0 → 0.164.0", from
  bytes Codex 0.163.0 wrote in a PTY), with its two choices, "Skip this
  update" and "Skip until next version". Every place that compares a reply
  or a key with the question reads the same words, so a key typed at it is
  noted as its answer and the question goes when Codex draws its next
  screen.
- **The Settings save says when the server restarted** (#277, issue #214).
  The desktop Settings page's save toast said "Saved" whatever the save did.
  The app now says what became of it: "Saved; the server restarted" when the
  change restarted the server, shown also by the page that followed the
  restarted server to its new port, and "Saved" when nothing the server
  reads changed, the retry after a failed restart included (the settings
  were kept, so nothing restarts).
- **An Enter at a startup question keeps a stranded line's hold** (#278,
  issue #224, set aside in #207's review). With a reported question showing
  and a line whose Enter was left out waiting for its hold, an Enter typed
  at a startup question (trust, hooks review, update) drawn meanwhile was
  taken as entering that line: the hold went, the reported question was
  counted answered, and a later submission could join the stranded text.
  Keys that may reach a startup question now count as reaching the dialog,
  read off the screen model as one frame: the question's heading on a whole
  frame, a dialog's numbered choice row when the heading has scrolled off a
  short screen, or a frame half drawn or cut by a smaller window while the
  output's recent tail still holds a startup question drawn (a heading
  pushed out of that tail with the screen cut is a gap left open). A numbered list in a program's own
  startup output reads as a choice and keeps the hold, erring on the side of
  keeping it.
- **A submission's Enter waits while a startup question may show** (#279,
  issue #263). A submission's Enter follows a pause so that a question
  raised meanwhile keeps it out, but its guard asked only the session's
  attention, which a trust question drawn during the pause could not take
  while a question reported through the API showed: the Enter went into the
  trust dialog and picked what it highlighted. The guard now reads the
  screen as well, as #278 does, and the Enter stays out while a startup
  question may show. A frame cut or half drawn counts only while the
  output's recent tail still holds a startup question drawn, so a program
  that prints lines and never erases its screen whole (a crew's example
  launch) still gets its first prompt's Enter; a heading pushed out of that
  tail with the screen cut is the gap #279 leaves.
- **Codex's program status** (#280, issue #197). Codex writes the same
  window title, Action Required, for a question that stops its turn and for
  an async one it posts while its turn goes on, so a wait raised while an
  async question was pending (a hook's report, the agent's own question, an
  approval already answered) kept a Codex member in Needs you until the
  title said Working again, up to 30 s after the person had acted. Codex
  0.163 and later also declare their state in a program status (OSC 7501);
  once a session has read one, it is weighed in place of the title (the
  agents table has the states). With Codex 0.164, which reports `working`
  while an async question is pending, such a wait gives way a second later;
  with 0.163 it stays as under the title. A `blocked` status with its kind
  raises a wait in words of its own ("The agent asks for a permission", "The
  agent asks a question", "The agent needs you to sign in") where nothing
  with words of its own shows, so a form no pattern knows shows in Needs
  you. A hosted session's host reads the status and the title as a server
  session does, and reports what they raise. The sequence
  is from Codex's source at 0.163.0 and 0.164.0-alpha.3, not a live capture.
  A turn the status says ended in an `error` (a key the provider refused, a
  quota, an outage: Codex's notify program reports finished turns only) is
  a wait for a person too, "The agent's turn ended in an error; its terminal
  says why", with no choices, in Needs you, on the session's row and tile and
  as the member's wait on a run's task, which goes on waiting (the attempt
  neither fails nor is tried again) until the person types in the terminal
  or stops the task. It never replaces a question with words of its own nor
  the done of a turn just reported, is recorded once per failed turn, and
  stays through `idle`, `clear` and the screen moving on: working again, a
  later turn's done, an Enter in the terminal or the session's end take it
  away (#991, seen live with Codex 0.169.0 on 2026-11-17). Codex writes
  `working` as it starts a conversation (its launch, `/clear`, a resume) and
  `idle` once the start is over, and `idle` when a turn is interrupted, with
  no report of a turn's end: its `idle` or `done` puts the working shown back
  to rest a second after the last thing said (#1240). The row reads at rest;
  nothing is recorded, no turn ends and no first reply is counted, and a
  turn's end reported later shows done as ever. A question kept aside, a
  reply under way, a held turn, a line being typed or a crew's line waiting
  on the box keeps the working shown.
- **A question answered in its terminal is offered nowhere** (#284, issue
  #258). A dialog answered by a key typed in its terminal stays a question
  while the program's dialog is on the screen, by design, and now carries
  `answered:"terminal"` from the moment of the key (on the session's info,
  the terminal's `attention` message and a host's report): the sidebar's
  row, the Yard's queue, the reply bar and the chat's choices drop it at
  once in every tab, the run view no longer counts the member as waiting,
  and a page whose reply is refused as answered drops the question it named
  without waiting for the stream. Found on the way and fixed: a dialog
  answered by a key is remembered by its words, so that its redraw is not a
  new question, and the memory went only when the screen settled, which the
  reply bar's rows (resizing the terminal around every question) and a
  program that never erases a grown screen whole (Codex) could put off for
  good, so the next approval with the same words, a turn later, was taken as
  answered on sight. The program's own word now ends the memory: its status
  or title saying it works, its hook or a report saying the turn is done.
- **A share link as a QR code** (#284, issue #144). The share dialog draws
  the link it made as a QR code, for a phone in the room to scan; the code
  holds the link alone. The encoder is the page's own
  (`web/app/utils/qr.ts`: byte mode, level M, versions 1 to 10), with no new
  dependency, and is checked against the codes `qrencode` 4.0.2 makes; no
  phone has scanned one yet.
- **Small things in the workbench** (#284, issues #137, #138, #167–#169,
  #257). A folder picked in the Launch dialog leaves the caret and the view
  at the end of its path. The Files tab's breadcrumb keeps the working
  directory's own folder, and in file mode the folders down to the file,
  whole; the folders above fold into one "…" crumb whose menu lists them (a
  pick copies that folder's path), and the full path is the row's tooltip.
  The Explorer's filter takes a path: with a slash it narrows the tree to
  that folder and what is under it, and a click on a folder clears it. The
  editor's Ask the agent and Comment box takes the editor's width, at most
  56rem, and wraps its heading and the file's location. From the rc.7 app's
  list: a long choice label is cut to its row, whole in its tooltip; a
  stop's Cancel and Stop sit below a row's words, not over them; a stopped
  run's header shows Resume and no Stop; the run page's name gives way last;
  a line Conductor typed (a crew's prompt, a broadcast) reads "sent" in the
  inspector, not "answered" (`op: typed` on its activity entry); a run's
  times are on the 24-hour clock everywhere. An exited row's Resume is no
  longer under the hover actions.
- **Claude Code's dialogs offer their own choices** (#292, issue #288).
  Every Claude Code permission request came with one fixed list, Yes `1`,
  Always for this session `2`, No `3`, whatever its dialog showed; in Claude
  Code 2.1.304 its No sent `3`, which in the Bash dialog switches the
  session to auto mode, and its Always sent `2`, which in the Write dialog
  switches it to accept edits. Claude Code's numbered dialogs (a tool's
  permission, the plan's approval, AskUserQuestion) are now questions asked
  during the work, as Codex's approvals are: read off the session's screen
  model, with submissions held while one shows, each choice its label and
  number as the dialog draws them each time it is asked, and a digit picking
  it at once. Only a dialog that ends the screen with one of Claude Code's
  footers counts, and AskUserQuestion's last page ("Ready to submit your
  answers?", Submit answers or Cancel), which has none, by its own words;
  so one quoted in the transcript or pasted into the prompt asks nothing. A choice that changes the permission mode (auto mode, accept
  edits, bypass permissions; `mode` on the choice in the protocol) gets no
  number key, shows outlined in the warning colour, and is never the
  highlighted first choice. While the highlight is on a field (the plan's
  "Tell Claude what to change", AskUserQuestion's "Type something."), no
  choices are offered and the page says to answer in the terminal. A reply
  is weighed against the dialog as asked: a dialog that changed is a new
  question that takes its own reply, and the same dialog twice is two
  questions. The hook's report carries no choices, and its words say what is
  asked ("Claude Code has a plan for you to approve", or AskUserQuestion's
  own question); a permission question with no choices is answered in the
  terminal. All of this was for the sessions the server launches: a hosted
  session (`conductor host`) read none of these dialogs and held no
  submission at them, so typed text and its Enter could reach one (#293,
  fixed by PR #598: a hosted session now watches them by the server's
  recipe for its agent; see that entry). A label over 60 characters
  is cut at a word with an ellipsis. Codex reviewed the plan once and the
  code five times.
- **An update is said once, in the workbench** (#294, issue #290).
  electron-updater reports a downloaded update at every check that finds it,
  on start and every six hours, and the desktop app answered each with a
  dialog of its own, so a machine left running stacked them up. The app
  opens no dialog for an update now. Each version is said once, to the first
  workbench window that shows after the download (kept in the settings, so
  across starts too), on the line at the foot of the page with **Restart to update** and **Later**; a
  button in the sidebar's header stays until the update installs, and the
  tray's menu gains `Restart to update to <version>`, which shows the
  workbench and asks there. Whichever asks, a dialog first says what the
  restart ends: the server, and the sessions running on this computer ("if
  any" when they could not be counted). The restart goes ahead only for the
  version the updater still holds: a newer download or a failed one
  withdraws the offer, a restart asked during a check is put off with words
  that say so, and one that starts pauses the checks, stops the server,
  quits and installs; an install that fails quits all the same. An update
  that did not install (the app started again as the version before) is said
  once, with **Show the log**. A session started while the dialog stays open
  is not counted, and ends with the restart. Codex reviewed it ten times.
  Not yet seen: the app updating itself from one published release to the
  next with this code in it, for which rc.12 to the next prerelease is the
  first chance.
- **A server is named by its address alone** (#298). `rendezvous.server`
  (the config file or `CONDUCTOR_RENDEZVOUS_SERVER`) and `conductor host
  --server` (`CONDUCTOR_SERVER`) refuse a URL with a user name or password
  (`user:pass@`, or an `@` alone), a query or a fragment, an empty one
  included, publishing on or off; tokens have settings of their own
  (`rendezvous.token`, `--token`), as the refusal says. Such a
  `rendezvous.server` stops `conductor serve` at start, as a plain-http one
  does, and `conductor host` exits 2 before anything is dialed. `conductor
  host` reads `CONDUCTOR_SERVER` after its flags, as `conductor up` does, so
  its usage text (`--help`, a bad flag, no command) names no server from the
  environment. Logs, errors and replies show a server URL as its scheme,
  host and path, and a hosted session's hooks report to the server's scheme,
  host and path. A failed control dial is said in fixed words by its kind,
  with the host it was dialing: the name does not resolve, the connection
  was refused, the certificate is for another name, is signed by an
  authority this machine does not trust or has expired, it did not answer in
  TLS, the proxy the environment names asks for authentication. While
  publishing is on, the desktop app's Settings refuse such a switchyard
  (`https://@host` and an empty `?` or `#` among them) and one not written
  as the server reads a URL (a space around it, a backslash, a `%` outside
  an escape). A switchyard setting the server would refuse is kept as saved
  with the other settings, never handed to the server, publishing on or off,
  so nothing is published meanwhile, and Settings says why as it opens and
  before it saves. What stops working: a switchyard URL with `user:pass@`
  behind a reverse proxy that asks for Basic authentication (with no host
  token set) now gets the refusal at start; no such setup is known. Filed on
  the way: #296 (a `ws://` or `wss://` server gives a hosted session's hooks
  a notify URL they cannot post to) and #297 (a switchyard at
  `http://localhost:8080` is refused as the server itself).

## Round 14: the bugs the owner met in the rc.4 app (started 2026-10-09)

The bugs in `docs/tasks-todo.md` the owner found using the rc.4 desktop
app on 2026-10-08, one pull request each from main, tests at both ends,
then checked in the installed app (the owner helps with the install). The
order: the shared session's size; the Launch dialog's first listing; the
server log window; the fullscreen button in the app; the directory
picker's cut lists; the shortcuts table; the Yard's header at phone width;
the "error" badge on a shell crew member. The local echo's space came
first, found measuring the echo over the switchyard (round 13, PR #81).

- **A flaky Neovim tab test, and the stale status behind it.** The test
  for keeping a tab's Neovim (#80) failed once in a full local run. The
  editor area kept Neovim's status (the mode, the swap file banner, a
  question) from the editor last in front until the next one reported, so
  after a tab change the status said "normal" for a Neovim that was not
  listening yet; the test waited for that and typed into nothing.
  Reproduced on the old code under load (64 busy loops on this 64-core
  machine): one run in six lost "Ayy" and never saw the unsaved dot. Now
  the status starts empty whenever the editor in front changes (another
  tab, the other keymap) and the test waits for the tab's own report after
  switching back; under the same load, eight runs out of eight, and the
  whole Neovim spec five times out of five.
- **One window sizes a session.** Seen by the owner 2026-10-06: a crew
  shared with a coworker on a laptop shrank to the laptop's columns and
  rows on the owner's 34-inch screen, since the latest controller that
  attached or resized set the PTY's size for everyone. Decided then: the
  size belongs to one viewer, the sizer: one of the owner's own windows (a
  controller with no link: the workbench, a host's own terminal) takes it
  as it attaches while nobody holds it; any other controller's hello and
  resizes are kept as what its window would want and refused without a
  word (`ErrNotSizer`); `resize` with `take` (Fit to my window) makes a
  controller the sizer, and every viewer hears who in the `resize`
  frame's `by`, a hand-over at the same size included; when the sizer
  leaves, the owner's window that attached last takes it at its own size,
  else nobody holds it and the size stays. A viewer moving to the relay (a
  host's viewer whose WebRTC connection failed: the same id taking over
  its old connection, `AttachOptions.Replaces`) keeps the size in either
  order (#130): taken over where the old connection stands, the size stays
  with the id; the old connection's end seen first hands the size on as
  at any leave, and the relay's attach takes it back at its hello's size,
  unless someone took it with Fit to my window meanwhile, which stands.
  The welcome says `sizer` and
  `sizedBy`; a page talking to an older host (no `sizer`) keeps the old
  rule. In the browser a full view that does not hold the size shows the
  session's grid scaled to its pane (the run tiles' scale), a view-only
  link included: drawn at the largest font whose grid fits the pane, and
  shrunk only where the least font does not fit, since xterm.js places a
  pointer in a shrunk grid as if it were not (a drag selects the cells it
  passes over). The font is a search, begun again whenever the grid, the
  pane, the device pixel ratio, the renderer or the font's load changes,
  that ends only once the next size up is seen not to fit. Each font's
  measured box is kept while the grid and those metrics stand, so a pane
  that changes is answered from it: the font changes only when the
  largest size that fits does, and a size is drawn to be measured only
  once (`terminalSizer.test.ts` runs it from every starting font, through
  grids changed back and forth and a pane dragged; `sizing.spec.ts`
  resizes the owner's window five times under a view link and drags the
  guest's; `mouse.spec.ts` drags on one); a
  controller's view says "Sized by Jane · 212 × 54"
  with **Fit to my window** in the terminal's corner; tiles keep their own
  fit. Tests: Go `session` (the owner's window, a second window and a
  control link joining without a resize, their passive resizes refused, a
  take, a take back at the same size, the hand-over to the owner's other
  window at its size, then to nobody), `api` over the WebSocket (a control
  link's resize refused, its take heard by the workbench, the workbench's
  passive resize refused, its take), `hostagent` over the data channel (a
  link on a hosted session following the host terminal's size until its
  take), `proto` (the shapes, an older owner's welcome); vitest
  `terminalSizer.test.ts`; Playwright `sizing.spec.ts` with a 1440-wide
  workbench, a 900-wide laptop on a control link and a view link (the
  laptop scaled with the chip naming Nate, neither window's resize moving
  the size, Fit to my window and back, the view link scaled with no chip;
  three runs out of three; it fails on main's build at the laptop's chip).
- **The Launch dialog's long empty list on its first open.** Seen by the
  owner 2026-10-08 on the Windows app (the server in WSL): the first Launch
  agent after the app starts showed an empty grid for a long while. Two
  causes: GET /api/catalog started each installed agent's identity probe
  and waited for it (up to `probeWait`, 2 s) one agent after another, while
  its comment said they ran together, so a cold catalog waited up to two
  seconds per agent; and the dialog showed a blank grid until the reply
  came, every time it opened. Now the probes are asked for together and
  waited for together (2 s in all; a late one is `pending`), the server
  warms the catalog as it starts (`WarmCatalog`, the lookups and probes the
  first request would make), and the dialog says "Checking which agents
  are installed here…" while its first catalog is under way and, opened
  again, lists the last catalog at once while it refreshes behind. Tests:
  Go (six probes of 700 ms: one wait, not six, the late ones pending, it
  took 4.2 s waiting one by one; after the warm-up the request answers at
  once with none pending), vitest (`launchListNote`), Playwright
  `launch.spec.ts` with the catalog held back three seconds (the checking
  note within a second, never "no agents"; opened again, the list within
  half a second; it fails on main's dialog at the note).
- **The server log window was an empty dark box.** Seen by the owner
  2026-10-06 on Windows, from the tray's Server log; the same on every
  platform. The window was made with no preload, so `window.conductorLog`
  (from `log-preload.ts`, built but never attached) was undefined and no
  line reached the page. Its options are now `logWindowOptions(dir)` in
  `desktop/src/window.ts`, which names `log-preload.js`. Tests: desktop
  vitest (the preload named, the window isolated as every window), the
  Electron smoke clicking Server log in the menu and expecting the server's
  lines in the window (it saw an empty page without the preload). Locally
  the smoke runs on WSLg's display (`DISPLAY=:0`); the X server named by
  this shell's `DISPLAY` was not there.
- **The fullscreen button did nothing in the desktop app.** Seen by the
  owner 2026-10-08 on Windows: the maximize icon in every page header and
  the F key had no effect. The cause was the app's permission handler, which
  granted the pages the clipboard and nothing else, so the page's
  `requestFullscreen` was refused (the todo guessed at a bridge to the
  window's fullscreen; none is needed). `permissionAllowed` in
  `desktop/src/window.ts` grants `fullscreen` too; the page's own state
  (`fullscreenchange`) keeps the icon right. Tests: desktop vitest (the
  clipboard and fullscreen granted, media, geolocation, notifications and
  the rest refused), the Electron smoke clicking the header's button in
  and out of fullscreen (it stayed "Enter fullscreen" without the grant).
- **The folder lists looked whole when they were cut.** The owner,
  2026-10-08: the Launch dialog's working directory list stopped before
  the end of a large folder. The server already listed directories only
  and narrowed by what was typed before cutting at 50, and both pickers
  had a note, but a faint 11-pixel line ("More here than listed or
  marked") under the list that was easy to miss and said nothing of how
  many. GET /api/paths now says `more`, how many directories matching
  what was typed were left out, and `moreUnknown` when the folder held
  more entries than a listing reads; both pickers say "30 more folders
  here: type the start of a name to narrow the list." in readable text,
  and keep "some folders are not marked" for the case where only git's
  marks were cut short. Tests: Go (the count at the default limit and at
  5, a typed start narrowing to a whole list, `moreUnknown` past the scan
  cap), vitest (`moreNote`), Playwright `dirpicker.spec.ts` with 80
  folders (the field's note says 30 more and 50 are listed; typing
  "project-07" lists the ten, whole, and the note goes; the folder
  picker's note says the same).
- **The shortcuts table was too narrow to read.** The owner, 2026-10-08,
  on the Windows app: the `?` modal's three columns sat so close they were
  hard to tell apart. Each row was a grid of its own whose key columns took
  their own widths, so nothing lined up down the table, in a 464-pixel
  modal. Now every row shares one column template (the action, then two
  key columns of one fixed width, tinted so they read as columns), the
  modal is wider (`sm:max-w-3xl`), each group past the first names the
  columns again, and on a phone a row stacks, its two key sets named
  "Terminal" and "Outside". Tests: Playwright `shortcuts.spec.ts` at 1440
  (the modal wider than 650 pixels, every row's key columns starting and
  sized as the first row's, the keys clear of the action, the names
  repeated) and 390 (nothing runs off the side); it failed on the old
  table at the modal's width. No logic changed, so no vitest.
- **The Yard's focused header overlapped at phone width.** Seen 2026-10-08
  in a headless render at 390: the status, transport and viewer badges ran
  under Open page and Stop, and the title was gone, since the header kept
  every badge and button at every width. Below `sm` the transport and
  viewer badges now hide, Open page and Stop fold into a menu (Resume stays
  as an icon on an ended session), and the title truncates rather than
  vanishing, as the session page's header does. Tests: Playwright
  `yardheader.spec.ts` at 390 (the title shows; every visible piece of the
  header on screen and clear of every other; the menu's Open page and
  Stop, Stop stopping the session) and 1440 (the buttons in the header,
  no menu); on the old layout it found "WebSocket · 106 ms overlaps Open
  page". No logic changed, so no vitest.

- **A red "error" badge on a crew member with no error of its own.** Seen
  twice by the owner on 2026-10-08 in the rc.4 app: a shell member wore
  "error" right after its run launched, another after it was stopped, the
  Events page explained neither, and opening it cleared the badges. The
  app's server log that day had two `publish to the rendezvous failed`
  warnings, both `429`: the public switchyard admits open hosts (the app
  publishes every session, with no token) four live sessions and six
  registrations a minute per address, and a home's machines share one
  address, so a crew launched beside other sessions was refused. The
  failure was recorded as an `error` entry on the session ("an agent hit an
  error", red), and never tried again. Now a refused publication is tried
  again when the refusal passes with time (a 429: after 15 s, 30 s, 1 min,
  2 min and 2 min, or the `Retry-After` the switchyard sends, the session's
  end stopping it), the uplink keeps the switchyard's own words and code
  (`open_host_limit`, `rate_limited`) instead of "expected handshake
  response status code 101 but got 429", and the session's activity says
  so in status lines ("not shared through the switchyard yet: …; trying
  again", "shared through the switchyard after 3 tries"), which carry no
  badge; a link asked for meanwhile says the switchyard's words. Tests: Go
  `hostagent` (a 429 with its JSON and `Retry-After` read into a
  `RefusedError`, retryable; a 401 not), `api` (a switchyard of one open
  session per address: the second session noted, not errored, its link
  saying "trying again", shared once the first ends; a switchyard that is
  down noted the same way), vitest (the notes are no event), Playwright
  `publishlimit.spec.ts` with its own switchyard so limited (no error badge
  on either row, the Activity saying why, the second shared once the slot
  frees; on the old code its Activity held the bare 429 as an error).
  Still the operator's to weigh: the public switchyard's four sessions per
  address, or a host token for the owner's own machines.

- **Two flaky trust tests, one of them a real race.** On main after #85 the
  e2e failed once at `trust.spec.ts`'s Codex questions: "Update now" was never
  held. Cause: answering a startup question cleared the question watcher's
  screen after the answer was written, so a program that draws its next
  question at once (Codex's update question after its background-server one)
  could have it wiped before the watcher saw it, and the session waited
  unheld. The screen is now cleared before the answer is written; a session
  test reproduces it with a fake program that draws the next question inside
  the write (it failed three runs out of three before). Running the spec under
  load (64 busy loops) then found a test race at the first trust test: the
  member's held state and the run log's line are two updates, and a read fell
  between them; the test waits for both. Under the same load: 35 runs out of
  35. The Go suite under that load found a third: `TestLinksListReportsActiveViewers`
  read the link list the instant the viewer saw `ready`, which comes just
  before the viewer joins the roster the count is taken from; it waits for the
  count now (30 runs out of 30 under load). Also: the cli tests now run with
  the system's PATH only, since the
  catalog warm-up (#84) ran this machine's real Copilot, which went on writing
  into a test's temp HOME after the test ended (CI has no agents installed).

- **Checked in the installed rc.6 app (2026-10-09).** v0.7.0-rc.6 (8ad9ab1)
  installed on the Windows box (the owner answered the elevation prompt and
  finished the wizard) and driven through winctl-mcp with real keys and
  the app's debugging port. The first Launch agent after the app started
  listed six agents in 112 ms, the checking note showing first; a folder of
  80 listed 50 with "30 more folders here", "project-07" narrowing it to the
  ten; a real `?` opened the shortcuts table 704 pixels wide, its columns
  lined up; a real `F` took the window fullscreen and back; Server log
  showed the server's lines; the Yard's focused header at a 420-pixel page
  kept its title, the status, the menu and fullscreen, nothing overlapping;
  a second window of the owner's (a separate Chrome on the app's server)
  joined at 114 × 46 without moving it, showed "Sized by nater · 114 × 46",
  took the size with Fit to my window (132 × 26, the app then saying "Sized
  by Second window") and gave it back; in the Neovim editor real spaces
  echoed in 8–9 ms ahead of their acknowledgement, as letters do; and five
  shell sessions against the public switchyard's four per address left the
  fifth refused (`429 open_host_limit`) with no badge and its Activity
  saying why, refused again at 15 s and 30 s, and shared at the try a
  minute later once a session was stopped ("shared through the switchyard
  after 4 tries"). Seen meanwhile: the updater logs a long error while the
  newest release is a draft (its `latest.yml` is not public), and a shell
  session's first lines show `setopt`/`bindkey` from the owner's own
  `.bashrc`, neither Conductor's.

## Round 13: what round 12 set aside, built (started 2026-10-09)

The owner asked why five Files items had been moved to the todo instead of
built, and decided each (`docs/round13-plan.md`): Touched one row per file
with its count; files seen by git for every agent, labelled `git`; live
payload captures for the agents whose hooks name no files; a swap file
opened read-only with a banner; local echo always on in insert mode. While
planning, a bug: the `goose` on the owner's machine is the Go migrations
tool, and Conductor offered it as Goose.

- **G0, a program that only shares an agent's name is not the agent.** The
  identity probe already named the migrations tool an impostor, but the
  catalog still listed Goose as available, so the Launch dialog offered it
  and the Agents page showed it installed with a red "Not Goose". Now a
  known impostor makes the agent `available: false`: it leaves the Launch
  dialog, the Agents and Settings pages show it greyed as "Not installed",
  the tooltip naming the program that is there and what it printed, and
  `POST /api/sessions` refuses it (`not_the_agent`, from the probe's cached
  answer, so a launch never waits on a probe). `probe: false` on the agent
  launches it anyway. A verified probe that matches nothing (Claude Code
  printing its version some new way) is not treated so: the agent stays
  offered with its warning, since hiding it would make a real agent vanish
  after an update. Tests: the catalog and the launch refusal against a
  scripted impostor, a Claude entry printing something new still offered
  and noted, vitest for the badge's words, Playwright `identity.spec.ts`
  (the Goose stub greyed with the tooltip, absent from the Launch dialog,
  its launch refused).
- **G1, Touched keeps the whole session.** Touched was built in the
  browser from the activity entries the page saw: the replay's last 50, in
  a ring of 200 shared with every other entry, so a long session's early
  files vanished. The session now keeps an index beside the activity log,
  one entry per file (the latest op, every op seen, a count, the latest
  tool and agent, the first and latest times; up to 2,000 files, the least
  recently touched dropped first), filled from the `file` entries it
  records, so the server, `conductor host` and a published session all
  have it. A sixth file operation, `op: touched`, serves it under the file
  policy and the deny list, cut to the header's size. The Files pane asks
  for it when it shows and when Touched opens, and lays the live entries
  over it (an entry no newer than the index's latest touch of its file is
  not counted twice); an older session without the op falls back to the
  entries. Rows are one per file, as the owner chose: "Edit · claude ·
  08:33:12 · 4 times". On the way, a flaky save check led to a real bug:
  "Saved" shows for two seconds after a save, but a save within two seconds
  of another kept the first one's timer, which hid the new "Saved" almost
  at once; the timer now restarts. Tests: the index (one entry per file, a
  coalesced repeat not counted, eviction, the deny list, the size cut, the
  file request) and the op over the viewer WebSocket in Go; vitest for
  grouping and merging; Playwright `touched.spec.ts` (sixty files reported
  before the page opens all listed, past the replay, one with "2 times"),
  and `saving.spec.ts` ten runs out of ten.
- **G2a, files seen by git, for every agent.** A file an agent changed
  with no hook naming it (a shell redirect, a generator, an agent whose
  hooks report no paths) now reaches Touched. A server or `conductor host`
  session in a git work tree snapshots `git status` when it starts (what is
  dirty then is not the agent's) and looks again 1.5 s after a tool call or
  an attention change, a burst being one look; each file whose status, size
  or time moved, and that no other file entry named meanwhile (a hook's, an
  editor save), becomes a file entry with the tool `git`, worded "seen by
  git" in Touched, Activity and the feed: write for a new untracked file,
  delete for one gone, edit otherwise, nothing for a file only committed;
  at most 32 a look. A light status call (`gitcli.Porcelain`, no line
  counts) shares its parser with the Changes section's. Reads cannot be
  seen this way; the agents' own reads come with G2b. Tests: the comparison
  table (new, edited, deleted, committed, put back, a hook's file skipped)
  and a real repository (a generated file and an edited one seen, a hook's
  file and a file dirty before the session not, a later removal seen, a
  plain directory not watched) in Go; vitest for the words; Playwright
  `touched.spec.ts` (a file written with only a tool call reported shows
  as seen by git, the README dirty before the session does not).
- **G2b, files from the agents' own payloads.** Codex 0.161, Copilot CLI
  1.0.91 and Antigravity 1.2.14 each ran once in a scratch repository with
  a hook saving every payload, from a throwaway config home holding a copy
  of its login (deleted afterwards). The redacted payloads are the
  fixtures in `internal/notify/testdata`. They showed three bugs: Codex's
  apply_patch carries its patch in `tool_input.command`, which the mapper
  never read, so no Codex edit was ever reported; Copilot's arguments are
  an object the mapper ignored; and agy rejected Conductor's whole hook
  group, because a Stop entry must be a plain command hook, not a matcher
  group (its log: "command hook must specify 'command'"), so agy's hooks
  never ran. Now Codex's patch and its Bash tool, Copilot's view, edit,
  create and bash, and agy's view_file, write_to_file, the replace tools,
  delete_file and run_command name their files, and agy's hook file has the
  right layout. A conservative reading of a shell command (cat, head, tail,
  nl, bat, less and sed -n read; `>`, tee write; `>>`, tee -a, sed -i edit;
  nothing with a substitution or a variable; only files that exist) serves
  every agent's shell tool, Claude Code's Bash included. The capture also
  found that Codex runs hooks only once trusted, opening on a "Hooks need
  review" question: that is G2c. Tests: the shell reading's table, every
  captured payload mapped to the files that run touched, agy's installed
  layout, and Playwright `touched.spec.ts`, where the stub replays each
  agent's payloads through `conductor notify` (a fixed line, `stub tools
  <agent>`) and Touched lists the read and the write.
- **G2c, Codex's "Hooks need review" held like the trust question.** The
  G2b capture found that Codex 0.161 runs hooks only once trusted and opens
  on "Hooks need review" whenever its hooks are new or changed, with Review
  hooks highlighted: a crew member's prompt typed at launch would have
  opened the review. A digit moves the highlight and Enter picks it. The
  catalog now takes an agent's other startup questions (`questions`, each a
  prompt and its answers, at most 4; a saved agent inherits them), the
  session watches for all of them with one screen watcher and holds the one
  showing exactly as the trust question (source `trust`, typed text
  refused, the member's prompt held), and Codex's built-in entry has the
  question with Trust all and continue (`2`, Enter) and Continue without
  trusting (`3`, Enter). The agent form now carries the trust answers and
  the questions of the agent it edits. Tests: the catalog (Codex's entry,
  inheritance, refusals), the session (the second question's answers, the
  refusal, the answer, the trust question after it), a launch handing the
  questions to its session, vitest for the form, Playwright `trust.spec.ts`
  (the stub draws Codex's question behind a marker file; the member is held
  with the two choices; Trust all and continue answers 2 and the prompt
  runs). Open: whether Codex's trust lasts past a session.
- **G3, Neovim and swap files.** Opening a file another Vim held (or left
  a swap file for when it died) failed with Neovim's words. Now the bridge
  answers Neovim's SwapExists itself (open read-only) and reports the swap
  file with swapinfo's facts: its writer's process, user and host, whether
  that still runs on the session's machine (a zombie does not count),
  whether it holds unsaved changes. The editor shows a banner, as the owner
  chose, with Edit anyway, and once the writer is gone Recover and Delete
  the swap file; the choices are a fixed set the server maps to fixed
  commands (`nvim_swap`), and deleting removes only the regular `*.sw?`
  file Neovim reported. Two things found on the way: `:recover` replaces
  the buffer's text without a line event, so the bridge sends it whole, and
  Neovim stops following a buffer it reloads (`:e!`), so the bridge follows
  it again. Neovim's own questions (`:confirm q` over unsaved changes, a
  write over a file changed outside) now show their choices as buttons.
  Tests: against the real Neovim with its state and config in temporary
  folders (a running writer allows only Edit; one killed leaves a stale
  swap whose text is recovered, sent, then deleted; `:confirm q` arrives as
  a confirm message and Cancel keeps the editor), the relay dropping
  `nvim_swap` for view links, vitest for the banner's words and the confirm
  choices, Playwright `vim.spec.ts` (a Vim with the server's home writes
  its swap and is killed; the banner, Recover, `:w`, Delete; then
  `:confirm q` and Cancel).
- **G4, text with no key press under the Neovim keymap.** Only key presses
  reached Neovim: an input method's word, a dead key's character and
  dictation arrive as text input, which Monaco (read-only there) dropped
  with "Cannot edit in read-only editor". The editor now takes the text
  area's composition and input events on the way down (the capture phase on
  its own element, so Monaco never sees them) and sends the committed word
  or the inserted text as keys (`<` as `<lt>`, a line break as `<CR>`, in
  pieces under the 256-byte bound); a key an input method or a dead key is
  composing with is left to them. Tests: vitest for the text's keys and
  pieces; Go, the bridge typing composed and multibyte text as written;
  Playwright `vim.spec.ts` (`insertText` of "café ", then Chromium's
  `Input.imeSetComposition` of に and にほん and the commit of 日本: the line
  reads "café 日本 end", the composition never typed, no read-only message,
  `:w` writes it). By hand, not yet done: a real input method and a dead-key
  layout in the Windows app.
- **G5, the local echo in insert mode.** Every key round-tripped to the
  session's machine before it showed. Now each `nvim_input` carries a
  number, and once Neovim has handled the keys (and is not waiting for a
  command's next key) the bridge has Neovim `rpcnotify` an acknowledgement
  carrying the cursor, on the channel the buffer's changes ride, so it comes
  after them; the Go client runs notifications in order on one goroutine.
  In insert mode the page shows a plain character at once, laid over
  Neovim's line at the cursor, and holds a line change that comes while
  guesses show until its acknowledgement, so the two settle at once: the
  guesses the line holds are dropped, the rest laid over the new line.
  Found by the test: an acknowledgement can run early, because Neovim
  answers requests in the middle of a key when it waits (`:sleep`,
  `vim.wait`), and it covers later keys when those were handled too; so a
  page settles by the longest run of guesses Neovim's line holds, not by the
  number. A line Neovim made differently (an autopair, an abbreviation, a
  mapping) wins once and guessing stops until insert mode is left; a key
  that is not a plain character ends the guesses until it is handled; a
  held change shows as it is after 250 ms. A guess still pending after
  100 ms is underlined (a CSS animation delay, no timer), as the owner's
  choice of "always on" asked for nothing to configure. Tests: Go, the
  acknowledgement after the lines holding the typed text and none while
  `g` waits for its second key, against the real Neovim; vitest for the
  echo (guess, settle, a wrong guess, a key that ends the guesses, a
  timeout, an early and a late acknowledgement, a move of Neovim's own);
  Playwright `vim.spec.ts` with a Neovim config that busy-waits 300 ms per
  typed character and maps `(` to an autopair: "abc" shows within 250 ms,
  marked, settles undoubled, the autopair corrects once, the next
  character is Neovim's, `:w` writes "abc(x)end" (five runs out of five).
- **The local echo over the switchyard, measured (2026-10-09, rc.5).** A
  control link minted at switchyard.rslabs.net for a session in the
  Windows app, opened in a separate Chrome on the same PC, Neovim on,
  sixteen real keys typed through winctl-mcp, timed in the page (keydown to
  the letter in Monaco's view, keydown to Neovim's acknowledgement on the
  wire). Over WebRTC direct (2 ms): the letter 8 ms, the acknowledgement
  15 ms. Over the switchyard's relay (forced: WebRTC off in that page;
  35–51 ms): the letter 8.7 ms, the acknowledgement 40.8 ms (medians), so a
  letter shows as on the machine itself. Found by it: **a space was not
  guessed.** The space bar goes to Neovim as `<Space>`, which the echo took
  for a key that is not a plain character, so each space waited the round
  trip (38–40 ms) and, being a key that ends the guesses, held every
  letter typed after it until Neovim had it: at typing speed over a slow
  link, every word boundary stalled the echo. `<Space>` is now guessed as a
  space, as `<lt>` is `<`. Tests: vitest (`<Space>` guessable, a word after
  a space shown at once and settled), Playwright `vim.spec.ts` typing "ab c"
  into the slow Neovim (it showed "abend" without the fix; three runs out of
  three with it).
  By hand, not yet done: typing over the switchyard from the LAN box and a
  phone.
- **The Pebble test's port race, fixed.** `make test-pebble` picked ports
  by opening and closing a listener, then bound them later; on PR #71 CI's
  pebble job lost one ("bind: address already in use"). The two ports
  Pebble validates challenges against are now the test's own listeners,
  bound before Pebble starts and held until the test ends, handed to the
  TLS and HTTP challenge servers; Pebble's own directory and management
  ports, which only Pebble can bind, are tried again on fresh ones when a
  start fails with "address already in use" (at most five starts).
  `TestPebbleStartsAgainWhenItsPortIsTaken` hands the first start a port
  already in use and passes on the retry.
- **Goose, installed and captured.** The owner asked for the real Goose:
  Block's Goose 1.54.0 (the static musl build, its sha256 checked against
  GitHub's digest) is in `~/.local/bin/goose`, ahead of the migrations tool
  in `~/go/bin` on PATH, which stays. To capture its hooks with no account
  spent, Goose ran against a scripted OpenAI-compatible model on localhost:
  its own developer tools (`shell`, `write`, `edit`) ran and its hooks fired
  from a plugin laid out as Conductor installs it (`~/.agents/plugins/
  conductor/hooks/hooks.json`, no `plugin.json`), which works. Its payloads
  name `event`, `tool_name`, `tool_input` (`command`, or `path` relative to
  `working_dir`) and `last_assistant_message`; the mapper read the tool's
  name only. Now write writes and edit edits its path, shell names what its
  command plainly reads or writes, and Stop carries the last message. Goose
  1.54 prints its bare version (" 1.54.0"), which the probe did not know:
  it now does and is verified, as are Copilot's ("GitHub Copilot CLI
  1.0.94.") and agy's ("1.3.2") seen live the same day. Tests: the Goose
  payloads in the fixture test, the probe against the real and older version
  lines, Playwright `touched.spec.ts` replaying Goose's payloads through
  `conductor notify --goose-hook`; on this machine a server's catalog
  reports Goose 1.54.0 available and identified.
- **Tested in the Windows app, and what it found (2026-10-09).** The
  desktop app's own server binary (in WSL, `~/.local/share/conductor/bin`)
  was swapped for the new build, the app quit from its tray and relaunched
  with its debugging port, and winctl-mcp drove it: CDP for reading and
  clicking, SendInput for real keystrokes. Verified in the app: the Launch
  dialog offers the real Goose; the Explorer's filter finds a file three
  folders deep, unopened; a shell command typed for real writes a file and
  rings the bell, and Touched lists it "seen by git"; under the Neovim
  keymap real keystrokes with é and 日 type into Neovim and `:w` writes
  them; a stale swap left by a killed Neovim shows the banner (no process,
  unsaved changes), Recover reads its text in, `:w` keeps it, Delete
  removes it; `:confirm q` shows Yes, No, Cancel and Cancel keeps the tab;
  real Codex's "Trust this folder?" is held with its two choices. Found and
  fixed:
  - **Neovim keys were dropped past the 20th of a quick burst.** They
    shared the chat's bucket (10 a second, 20 at once): "typed for real:
    café" (exactly 20) landed and the rest of the line did not. Neovim's
    keys now have their own bound, 100 a second and 400 at once; a session
    test sends 60 keys at machine speed and Playwright types a 44-character
    sentence in one go.
  - **Codex's other startup questions were not held.** Beside a newer
    Codex background server (the desktop's, 0.162), Codex 0.161 first asks
    "Background server has incompatible feature settings" (a digit picks at
    once, Cancel highlighted, so an Enter ends Codex: the app's Codex
    session exited this way) and then "Update available" with Update now
    highlighted (an Enter runs `npm install -g @openai/codex`). Both are now
    in Codex's built-in questions, held like the trust question, with
    choices that carry no Enter ("1" or "3"; Escape to skip the update),
    and an input that is exactly one of the showing question's choices
    answers it with or without an Enter. While finding this, a probe of
    mine sent "1" and Enter to real Codex: the Enter landed on Update now
    and the interrupted npm install left `codex` missing; reinstalling
    `@openai/codex@0.161.0` restored it. Tests: the catalog (the three
    questions, no answer with an Enter, the update banner not mistaken for
    the question), the session (a choice answering without an Enter, a key
    that is not a choice leaving the question), Playwright `trust.spec.ts`
    (the stub draws both questions; the member is held; Run without the
    daemon answers "1", Skip this update answers Escape, never Update now;
    the prompt runs).
  - **A flaky sidebar test, and the focus it raced.** `sidebar.spec.ts`
    "the list takes the keys" failed once in CI (PR #77): it pressed Alt+S
    as soon as the reply bar showed, but the terminal takes the focus when
    its connection completes, which can come after, and took it back from
    the filter. The terminal now takes the focus on connect only when
    nothing else holds it (a person who moved to the filter, the chat or a
    field keeps their place), and the test waits for the terminal's focus
    before pressing Alt+S. Five runs out of five locally.
  - **The desktop window followed no restart.** The shell starts the
    server on `127.0.0.1:0`, so every start binds a fresh port, and nothing
    moved the window; after any restart (a
    crash, the health check, Server › Restart server) the window stayed on
    the dead port with a frozen page. The shell now moves the window to the
    new origin on the same page whenever the server is running again
    (`followOrigin`, leaving the splash and outside sites alone). Tests:
    vitest for `followOrigin`; the Electron smoke clicks Restart server in the
    menu and expects the window on a new origin, on the same page, signed in
    (it fails without the fix, the window left on the old port).
  - **A Neovim tab lost its changes not written to a swap file.** Seen
    closing the app's test editor: its swap file stayed behind. Every tab
    switch ended the Neovim of the tab leaving, as a lost connection ends it,
    so a buffer with changes not written was put in a swap file, and the
    next showing of the tab met the "swap file from a Vim that ended" banner
    with the text back as on disk; closing such a tab did the same without
    asking, since a Neovim tab never wore the unsaved dot. And Neovim's own
    `:q` left a swap file too: the session killed Neovim halfway through
    its exit (the context cancelled as soon as Neovim said it was leaving),
    before Neovim removed the file. Now Neovim reports its buffer's changes
    not written (`nvim_event` kind `modified`); the tab wears the dot and
    keeps its Neovim while another is in front, taken back as it was;
    closing it asks, Save writing through Neovim's `:w` and Don't save
    ending it as `:qa!` does (`nvim_close` `discard`), so its swap file goes;
    the keymap button waits while anything is unsaved (each keymap keeps its
    own text; switching dropped the other's unsaved edits, Monaco's too);
    `:q` is let finish before Neovim is reaped. A connection may keep 4
    editors (2 before), and the 8 per session are counted per session (one
    count for the whole server before). The bridge's tests run Neovim with
    their own state directory (they left swap files in the machine's).
    Tests: `internal/nvim` (modified through a change, `:w`, undo; Close
    keeps the swap file, Discard drops it), `internal/session` (the same
    through the session, `:q` leaving none, the bound per session),
    `internal/proto` (the shapes, an older owner reading `discard`), vitest
    `nvimHold.test.ts`, Playwright `vim.spec.ts` (a change survives another
    tab in front with no banner and the editing goes on; the dot and the
    keymap waiting; Don't save leaves the file and no swap file; Save writes
    through Neovim; `:q` leaves none). In the Windows app too, with this
    build as its server and real keys through winctl-mcp: a change typed in
    a.txt, b.txt opened and a.txt brought back showed the change with no
    banner and took more typing; the dot showed and the keymap waited; Don't
    save left the file as it was and no swap file; Save wrote through
    Neovim; `:q` closed the last tab with no swap file and no Neovim left.

## Round 12: the Files tab as four sections, and a Monaco editor beside the terminal (started 2026-10-08)

- **Markdown preview, Mermaid included (#166, 2026-10-21).** A `.md` or
  `.markdown` file in the editor gets a Preview toggle in the header
  (Alt+P in the editor, listed in the shortcuts modal): the file rendered
  with markdown-it (headings, lists, tables, task lists, code highlighted
  by shiki in the editor's theme, links), the choice kept per tab, what
  the editor holds previewed (unsaved changes included, as of the toggle).
  Raw HTML is parsed as text, never rendered (no script, no handler,
  no `javascript:` link); a web link opens outside the app; a relative
  link opens its file in a tab; a relative image loads through the
  session's file reads (the link's path decoded once, as markdown-it
  encodes it); an image on the web is not loaded (its alt text shows). A
  `mermaid` fence is drawn by Mermaid in the app's theme and again at a
  theme switch; a block it cannot draw keeps its source with the error
  above it. Mermaid never runs in the page: it runs in a sandboxed frame
  (`web/app/utils/mermaidFrame.ts`, made at the first diagram on the
  page), scripts only, so an opaque origin with none of the app's cookies
  or storage, under a Content Security Policy whose default is none, so no
  image, font, style sheet, connection or navigation can leave it, and only
  the renderer's own script loads, from the app's origin (built as a
  worker-format bundle, `mermaidFrame.entry.ts`, its packages recorded for
  the notices as a worker's are). There Mermaid runs with `securityLevel:
  strict`, errors kept out of the document, and a DOMPurify configuration
  forbidding every label element and attribute that loads or navigates
  (`mermaidRules.ts`; Mermaid's own forbids only `style`), labels as SVG
  text rather than HTML, and takes the page's requests one after another
  (Mermaid queues renders of its own accord, and a cleanup beside the next
  render would take its container away). The page gets the SVG as a
  string, scrubs it of anything that would load, navigate or run, and
  shows it as an image (an `img` with a data URL, sized by the viewBox):
  a browser loads nothing from inside an SVG it shows as an image, runs
  nothing in it and follows no link, whatever its CSS says, so the display
  is as closed as the frame (a scrub of CSS was tried and dropped: a custom
  property holding an `image-set()` is one of many spellings no scrub
  knows); a node Mermaid wrapped in an anchor for a `click … href` keeps
  its drawing as a group, the link gone. A scan of the source was tried
  first and dropped too: Mermaid loads an image node's URL while it
  measures it, and a quoted key or a JSON escape slips any regular
  expression. Under the dev server, where Vite serves modules import by
  import (which the frame, its origin opaque, could load only with a CORS
  allowance for every opaque origin), `nuxt.config.ts` bundles the same
  entry with Vite's library build as the dev server starts and serves it
  as one classic script at a path of its own; the frame's policy and
  script element are the same in both. A render pass overtaken by a later one or by the
  preview going stops at its next step; a change to the editor's model
  while previewing (a reload after a save conflict) refreshes the preview.
  A `[words]()` link with no destination is no link; a `#fragment` link
  scrolls to its heading in the preview (headings carry `md-` ids); neither
  navigates the page. Inside the text, Alt+P is an action of the Monaco
  editor on Markdown files (Monaco keeps a chord it sees from reaching the
  page); on the preview it is the area's key handler; it is kept from
  Neovim on a Markdown file (`keptByConductor`). The same component serves
  a guest's view-only editor and the Yard. Tests: vitest `markdown.test.ts`
  (the rendering, the sanitising, the links and images with their decoding,
  the heading ids, the Mermaid marks), `editorTabs.test.ts` (the toggle per
  tab), `nvimKeys.test.ts` (Alt+P kept); Playwright `markdown.spec.ts` (a
  README with a table, a task list, a script shown as text, an image on the
  web held, a flowchart drawn as an image the browser decoded, an image
  node failing in the frame, a url( in theme CSS and an HTML image in a
  label stripped, no request outside the page's origin, the frame
  sandboxed, an empty and a fragment link not navigating, a link opening
  its file, two previews switched between at once, the source back
  by Alt+P from the preview and the text, a reload during preview, and
  Neovim on where nvim is on PATH). Mermaid's SVG is not drawn in vitest's
  node environment, so the drawing is checked in the browser.

From the design screens 4a–4g and 5a–5c in "Conductor UI mockups" (the
owner designed them on 2026-10-08 from a brief written here). The plan with
its decisions and layers is `docs/round12-plan.md`: Monaco as the editor,
editing for controllers under a `fileEdit` setting, go-git for the git
features with the CLI wrapper kept where go-git is slow, file events from
the hooks first, layers merged one at a time (never a stack), and Vim keys
waiting on monaco-neovim-wasm's missing license.

### Decisions

- **A plan saved outside the folder opens in the editor (#289,
  2026-10-21).** Claude Code writes its plans under its config directory
  (`~/.claude/plans/<slug>.md`, or `plans` under `CLAUDE_CONFIG_DIR`;
  checked against 2.1.306), where the session's folder does not reach.
  The session opens that one directory as a second root (an `os.Root`
  held to the same checks as the working directory: links refused once
  resolved, the deny list by identity) the first time the agent reports a
  file in it, and the files the agent reports there are the session's
  plans: its hooks' file events (a delete forgets one), the plan its
  approval names (the ExitPlanMode hook's `planFilePath`, carried by the
  attention route's `plan`) and the path its dialog prints, once seen to
  be a file there. A plan opens in the editor from the approval's **Open
  plan** in the reply bar, from the Files tab's **Plans** group at the top
  of the Explorer (`op: plans`) and from the path the dialog prints in the
  terminal; it previews as Markdown, saves back through the same root,
  and Touched lists it by its whole path. Another session's plan in the
  directory, the credentials beside it and the rest of the config
  directory stay refused as any outside path; a viewer cannot name a plan
  into the session, since only the agent's token or an admin reports
  events. The directory comes from the agent's adapter and the environment
  its process was given (`agents.PlansDir`), never from a page; a host
  does the same for its agent, and a hosted session's plan travels to the
  host with the forwarded question. Design: `docs/plans/issue-289.md`.
- **F1, the Explorer (4a).** The Files tab opens on the working directory
  as a tree (`utils/fileTree.ts`: the root, folders listed on their first
  expansion through the same `file` request a directory took before, files
  with their size, folders first and names by code point without regard to
  case so every browser shows one order); the breadcrumb runs from the top
  of the path; the box above the tree is a filter over what is loaded (a
  folder that holds a match opens so the match shows) or, for a typed path
  (a slash in it, a leading dot or tilde, or `:line` at its end) and Enter,
  opens that file at that line, made absolute against the working
  directory; the hint that paths in the terminal are clickable is one line
  at the foot. A file still opens in the pane (the editor area is F2); a
  crumb or Back returns to the tree, opened down to that folder, fetching
  what it has not seen. The box moved out of the inspector into the pane,
  so the Yard's slide-over has it too. A root listing refused because the
  connection is not open yet is tried again a few times. No server change.
- **F2a, the editor area on the session page (4b, 4c, 4f).** Monaco
  0.57.0 (`utils/monaco.ts`: the editor, its workers as Vite worker files,
  and the two brand themes, in a chunk loaded with the first file;
  `CodeEditor.vue` one file at a time, read-only until F6, the line asked
  for shown in the middle and tinted for a moment). `EditorArea.vue` holds
  the tabs (`utils/editorTabs.ts`: one per file or URL, the next or the
  previous taking a closed one's place, Ctrl+Tab round the end, the fold,
  the split kept in `conductor.editor.split`), the header (the breadcrumb
  from the working directory, Ln/Col, copy path, open raw) and the states
  4f draws: an image on a checker with its size, a binary file with Open
  raw, a URL in the sandboxed frame with New tab, Refresh and Copy, a read
  refused with the words for view-only and for viewing off, a hosted
  session's machine away. The session page puts the area above the
  terminal, split by a bar dragged with pointer capture, the terminal
  keeping its minimum height; T and Alt+T fold it (`EDITOR_SHORTCUTS` in
  the modal, Alt+T handed back by a terminal); the Files pane opens files
  into it (`external`, the `open` emit) and stays the tree; "Preview in
  pane" for a URL the agent printed opens a URL tab. The symbol crumb the
  design shows ("ListUsers") waits for a language server Monaco does not
  have for Go; the Yard, the guest page and the phone are F2b.
- **F2b, the Yard, the guest page and the phone (4g).** The column a
  terminal shares with the editor is one component (`EditorColumn.vue`:
  the area, the split, the terminal in its slot, the reply bar in `bar`),
  and the files a page has open one composable (`useEditorTabs`: the tabs,
  how a path or a URL opens, the fold with T and Alt+T). The Yard's focused
  tile and a guest's join page use both, with the Files pane beside the
  editor in place of the slide-over (`FileViewer.vue` is gone); a
  view-only guest gets the pane marked read only and the editor read-only;
  the join reply carries the session's working directory so the guest's
  tree can root there (reads stay the session's to allow). On a phone the
  editor takes the column and the terminal folds to a bar at the foot that
  says what the agent is doing (the attention's words, else the agent) and
  brings the terminal back on a tap, the editor folding to its strip; the
  terminal stays mounted, so nothing reconnects. In the Yard, Esc folds the
  editor first and leaves the focus second. Found on the way: below lg the
  dashboard panels were at least a screen tall (the theme's `min-h-svh`)
  and ran under the bottom bar, clipping whatever sat at a panel's foot;
  the app config caps them there (`dashboardPanel.slots.root:
  max-lg:min-h-0`), so a phone's terminal bar and reply bar end above the
  bottom bar. And the Files pane's retry for a connection not open yet
  compared a raw root with its reactive proxy and never fired; the root is
  reactive from the start now, and a page whose terminal connects after
  the pane is retried too.
- **F3, Changes (4d).** The git reads ride the file request: `file_get`
  with `op: status` (against `base`, HEAD when empty) answers a FILE frame
  of kind `status` (the tree's top as its path, the branch, the base's id,
  the changes with their status letter and lines, the totals, truncated at
  500 or at the frame's header bound), `op: show` a FILE frame of kind
  `show` with the path's content at a revision (1 MiB at most); both under
  the session's file policy and deny list, so a hosted session's status
  comes from the developer's machine through the same channel.
  `internal/gitcli` runs the git binary (argv, the C locale; the crews'
  helper moved there): status by `git status --porcelain=v1 -z`, the lines
  by `git diff --numstat --no-renames`, an untracked file's lines counted
  from the file (a binary one as none), a revision's file by `git show`.
  go-git is kept for the commits (F5): its status hashes the working tree,
  which the owner ruled out. The Files pane gains its section switch
  (Explorer, Changes with its count); the Changes list with M, A, D and
  the lines; the footer "Refreshed as the agent works · 8s ago" with the
  totals; a refresh every five seconds while the section shows and once
  when the pane opens, for the Explorer's marks; "Not a git repository"
  with the words. A change opens as a `diff` tab (`DiffEditor.vue`,
  Monaco's diff editor, side by side or inline, read-only; the base's
  version through `show`, none for an added file, the working directory's
  through a read, none for a deleted one), the header saying what it is
  against, the status and the lines, and Open file. A crew member's
  changes against the run's base wait for the base to reach the page.
- **F4, Touched (4e).** A seventh event type, `file`: `op` (read, edit,
  write, delete) and `path` (≤ 1024 bytes) with `tool`, through the same
  activity ring, replay and frames as the rest (`proto.Activity` carries
  both), posted like any event (the API refuses one without its op and
  path). The hook mappers yield the files a tool call touched beside the
  call's own event (`notify.Request.Files`; Claude Code's input
  `file_path` or `notebook_path` by tool, Codex's `apply_patch` by the
  files its patch names, Cursor's `afterFileEdit`), and `Send` posts each
  as its own event; `conductor notify --event file --op … --path …` and
  the MCP `report` tool take it for agents without hooks, which the skill
  says. A repeat of the newest file entry (the same path and op within
  3 s) moves its time instead of adding a line (`CoalesceFile`), so a file
  saved forty times is one. The Files pane gains Touched (newest first,
  the op's icon, the folder and name, "Edit · codex · 08:33:12", a row
  opening the file) and dots on touched files in the Explorer, fed by the
  inspector's activity (the Yard's and the guest's panes have no activity
  yet, so no Touched there); the Activity tab and the Events page word it
  ("edited internal/api/users.go · Edit"), routed to the feed alone by
  default. The activity replay stays at 50 entries, so a long session's
  Touched starts from what the page saw; the hook bucket (20 a second)
  still bounds a burst. Verified against the real Claude Code (2.1.294)
  on 2026-10-08: its base settings had no PostToolUse hook at all (tool
  events are the catalog's opt-in `toolEvents`), so nothing reported a
  file; the base settings (`claude.json`, `claude-yolo.json`, the
  installed `~/.claude/settings.json`) now hook PostToolUse for the file
  tools alone (`matcher` Read|Edit|MultiEdit|NotebookEdit|Write) with
  `notify --claude-hook --files`, which posts the files and no tool call,
  and a tools launch keeps its every-call hook (the same Edit reported
  twice coalesces, the call's own event between them stepped over). The
  live tier (`live.spec.ts`, "reports the files it reads and writes
  through its hooks") checks the real agent's read and write land as
  file events; Codex's passes only where its `features.hooks` is on with
  Conductor's hooks.json, which this machine does not have.
- **By hand, F1–F4 on Windows (2026-10-08).** A dev server from main on
  the WSL box, opened in Chrome on the Windows host and driven through a
  desktop-control MCP (UI Automation, real mouse and keyboard, window
  screenshots), with the real Claude Code 2.1.295 in the trusted scratch
  repository, bypass permissions on. Seen and screenshotted: the Explorer
  tree with sizes and the breadcrumb; "internal/api/users.go:12" and
  Enter opening the file in Monaco at Ln 12 with Go highlighting, the
  breadcrumbs and the minimap; a second file as a second tab; the fold
  strip "2 files open · users.go README.md" and unfold; the split bar
  dragged 150 px (the editor from 495 to 644 px, the split kept); the
  tab's × closing it and the editor folding away. A typed prompt had the
  agent read and edit README.md: Changes listed it as M +1 −0 within
  seconds ("Refreshed as the agent works · 4s ago"), the Explorer marked
  it M with a touched dot, the diff opened side by side against HEAD and
  inline, Open file raised the file's tab; Touched listed "README.md
  Edit · agent · 16:29:33" above its Read, newest first; the Activity tab
  and the Events feed worded both, and the session's sidebar row carried
  no badge. Two notes: the filter box matches only what the tree has
  loaded (a "users" typed before `internal` was expanded found nothing;
  in the todo); Ctrl+Tab is a reserved shortcut in Chrome, so the tab
  cycle cannot be driven from a browser tab (it works in the desktop app
  and in the Playwright spec). The phone layout and the light theme were
  not part of this pass.
- **F5, Commits (4e).** Two more git reads ride the file request:
  `file_get` with `op: log` answers kind `log` (the branch, the commits on
  HEAD newest first with their subject, short id, author, committer time
  and first parent, at most 200), from the session's start (`since`, the
  session's `createdAt`, compared at whole seconds since git keeps no
  more) or, with `base`, after the base's merge base with HEAD (a crew
  member's run base, whatever the commit times); `op: commit` answers
  kind `commit` (the commit with its body, at most 4 KiB, and its files
  against the first parent with their lines, renames found with their old
  path in `from`, a file over 1 MiB listed without lines, at most 500).
  Both read with go-git (`internal/gitrepo`, v5.19.3, Apache 2.0; chosen
  by the owner for the Go git features): 200 commits logged in 37 ms and
  a 45-file merge's stats in 79 ms on this repository, a crew's linked
  worktree opened through its common directory; status and show stay with
  the git binary, which is faster for them. The Files pane gains Commits
  beside Changes with its count, "2 commits on main since 08:31", a
  commit opening in place to its body and files, a file opening as a
  diff tab "a1b2c3d users.go", "a1b2c3d vs its parent 9e8d7c6" (the
  parent's side read at the parent, a rename's at its old path, nothing
  for an added file or a root commit), refreshed every 10 s while it
  shows, and "Commits made here. Nothing is pushed from Conductor." The
  Yard's focused tile and the guest page open commits the same way. Tests:
  go-git against scratch repositories (since a time, after a base in a
  linked worktree with an old-dated commit, a root commit, modified,
  added, deleted, renamed and binary files, the totals, an unknown
  revision), the session's reads through the file policy (the deny list,
  not a repository, a flag as a revision), vitest for the rows, the words
  and a tab per commit, Playwright `commits.spec.ts`.
- **F6, Editing (4b, 4f).** A controller edits a file in Monaco and saves
  it with Save or Ctrl+S, on the session page, the Yard's focused tile and
  the guest page alike (one composable, `useEditorBridge`, now gives all
  three the save and the Neovim keymap). A save travels as FILE_WRITE
  frames (`0x08`, new): parts of at most 32 KiB in order under one request,
  the FILE frame's layout the other way, bounded at 1 MiB, one save at a
  time per connection, answered with a FILE frame of kind `written` or
  `error`. The owner checks the file against the read's sha256 (a read
  whole now carries `sha256` and `mtime`) and refuses with
  `changed_on_disk`, naming the newest file event that changed it ("Changed
  on disk since you opened it · 08:34:10 · codex (Edit). Saving would
  overwrite that."), unless forced; it writes atomically with the file's
  mode kept and records a `file` event `write` with tool `editor`, so
  Touched and Changes follow. The client: an unsaved tab's dot, Save
  (disabled until something changes) and "Saved", Compare (the disk and
  yours side by side), Reload and Save anyway, a prompt before an unsaved
  tab closes ("Save notes.txt?", Save, Don't save, Cancel), unsaved edits
  kept across switching tabs, the keymap switch held while a tab is
  unsaved. Policy: the control role on a session whose `fileEdit` is
  `control` (the setting F8 added); a truncated or binary file and a view
  guest stay read-only; the switchyard drops FILE_WRITE from view-role
  connections. Found on the way and fixed: Monaco 0.57 types through
  Chromium's EditContext element, a plain div the page's shortcut guard
  does not know, so single-key shortcuts fired while the cursor was in the
  editor (`g` then `a` opened Agents, `n` the Launch dialog), read-only
  included; both editors use Monaco's textarea now (`editContext: false`).
  Tests: the frame's round trip and bounds, the session's save (parts,
  mode, Activity, the conflict with who changed it, forced, deleted since,
  every refusal, editing off), a save over the viewer WebSocket and a view
  link refused, the relay dropping saves and Neovim for view viewers,
  vitest for the parts, the frame, the saved versions and the words,
  Playwright `saving.spec.ts` (type, dot, Ctrl+S, Touched; the agent's
  edit caught, Compare, Reload, Save anyway; the close prompt and Don't
  save; a view guest's Read only).
- **F7, Comment on a line (5a, 5b, 5c).** A selection in the editor shows
  a bar under its last line: Comment, Ask the agent (a controller's) and
  Copy (`path:from-to` and the lines); Ctrl+Shift+M and Ctrl+Shift+A open
  the composer from the keyboard, on the selection or the cursor's line.
  The composer, anchored there, shows the quote and takes the words (Enter
  sends, Esc closes); the post rides the chat with a new optional `quote`
  `{path, from, to, lines, cut}` (the path from the working directory, at
  most 12 lines of 200 bytes, control characters out; its last lines left
  out when a full text of quotes beside it would pass the 8 KiB frame, a
  worst case tested), kept with the message and in a run's record. Asked
  of the agent, the message is typed as the location, the lines as `> `
  lines and the words, at most 4096 bytes (`AgentText`), on a session and
  into a run's member alike. In the thread a quote card shows the location
  and the numbered lines; on a page with an editor (provided by the page,
  so every chat container shows it) Open goes to the range with it tinted
  for a moment, and the card reads the file (once per 15 s per path) to say
  "Lines moved since · now 5–6" (the nearest place the lines are now) or
  "Lines changed since". The session page brings the Chat tab forward on a
  comment (the sheet below xl); the guest page posts to its chat too (a
  view guest comments, a controller asks). Tests: the quote's bounds, the
  frame's worst case, the agent's text and its typing (Go), vitest for the
  quote, the location words and the relocation, Playwright
  `comments.spec.ts` (select, Comment, the card; Ctrl+Shift+A, the marker,
  the location typed into the agent; the lines moved on disk, the note,
  Open at the new range).
- **Round 12's remainder (2026-10-09).** The Explorer's filter reaches
  folders not opened yet: a fifth file operation, `op: find`, walks the
  working directory on the session's machine (at most 20,000 entries,
  3 s, 200 matches, `.git` and `node_modules` left out, the deny list
  checked on every folder and match) for files whose name holds the
  words, and the pane lists them under the tree, "In folders not opened
  yet", a row opening the file. Touched shows on the Yard's focused tile
  and the guest page too (their terminal's activity). Under the Neovim
  keymap the cursor sits right on lines with multibyte characters
  (Neovim's byte columns made UTF-16 ones, `byteColToUtf16`), and a
  bug found on the way: after each key the bridge asked for the cursor
  with an eval, which cancelled a command waiting for its next key, so
  `gg`, `f<char>` and the like sent a key at a time (as a browser sends
  them) did nothing and could hang the bridge; it now asks
  `nvim_get_mode` first and skips the eval while Neovim waits. Set aside,
  with their reasons, in the todo: a local echo for insert mode, input
  methods and dead keys under the Neovim keymap, the swap-file prompt,
  Touched before the replay's 50 entries, files from more agents. Tests:
  the find (names below, any case, the skips, the deny list, the bound),
  `gg` then `ft` a key at a time against the real Neovim, vitest for the
  found rows and the byte columns, Playwright `files-more.spec.ts` (the
  find past an unopened folder, node_modules left out, the file opened;
  Touched on the Yard's tile) and `vim.spec.ts` (the cursor past an é).
- **F8, Neovim in the editor (the real one, on the session's machine).**
  Chosen on 2026-10-08 over monaco-neovim-wasm (no license: public code
  without one grants viewing and forking on GitHub, not redistribution)
  and over monaco-vim: the editor's keys stay Monaco's until the **Keys**
  button in the tab strip is pressed, which is kept per browser
  (`conductor.editor.keymap`) and is off by default, so nobody who never
  asked for Vim keys meets one. With Neovim chosen, a file opened on the
  session page is held by `nvim --embed` on the machine that runs the
  session (the person's own config and plugins), started by the official
  Go client (`github.com/neovim/go-client`, Apache 2.0) with a UI attached
  for the mode, the command line and the messages, the buffer followed
  through `nvim_buf_attach`, the cursor through an autocmd. The wire is
  `nvim_open`, `nvim_input` (≤ 256 bytes, a per-connection bucket),
  `nvim_close` and `nvim_event` (the buffer's `lines` cut to the control
  bound, a line past 4 KiB cut and marked; `cursor`, `mode`, `cmdline`,
  `message`, `written`, `closed`, `error`), on the terminal's connection
  as file reads are, on the server and in `conductor host`; the switchyard
  drops the three from view-role connections. The policy is the new
  `fileEdit` setting (`control`, the default; `off`; `CONDUCTOR_FILE_EDIT`,
  `conductor host --file-edit`) on top of the control role and `fileView`,
  reported in the welcome as `fileEdit` and `nvim` (installed there), at
  most 2 editors per connection and 8 per session, closed with the
  connection. In Monaco the keys are intercepted and sent in Neovim
  notation (`utils/nvimKeys.ts`), the model follows the `lines` events
  (`utils/nvimLines.ts`), the cursor style follows the mode, a visual
  selection shows as Monaco's, a status line under the tabs shows
  `-- INSERT --`, the command line as typed and the messages; `:w` writes
  on that machine and lands in Activity as the person's `file` event
  `write` with tool `nvim`, so Changes and Touched follow; `:q` closes the
  tab; Ctrl+W goes to Neovim in that keymap. Where `nvim` is missing or
  the connection may not edit, the button's note says so and the keys
  stay Monaco's. Verified against Neovim 0.10.4 on this machine: the Go
  bridge (`internal/nvim`), the policy and bounds through the session
  (`internal/session/nvim_test.go`), the viewer WebSocket end to end
  (`TestNvimOverTheViewerWebSocket`: opened, the buffer, `dd` as a
  deletion, `:w` on disk, a view link refused with `nvim_unavailable`),
  22 vitest cases for the keys and the edits, and Playwright
  `vim.spec.ts` (off by default; the button; `dd`; insert mode with its
  words; `:w` on the command line, written on disk, the message, the
  Touched row with tool `nvim`; `:q` closing the tab; the choice kept
  across a reload and turned off again). CI installs Neovim 0.10.4 from
  the pinned release for the go and e2e jobs; without it the Go tests
  skip with a message and the spec is skipped. Left for later (the todo):
  the Yard's focused tile and the guest page, a local echo in insert mode,
  byte columns with multibyte text, a Settings row.
- **By hand, v0.7.0-rc.4 in the installed desktop app on Windows
  (2026-10-08).** rc.4 was cut from main (F1–F4), its installer put on the
  Windows host and run through the same desktop-control MCP: the welcome
  page with the lockup in the header and "Conductor 0.7.0-rc.4", the
  "Choose Installation Options" page naming the per-machine install it
  would upgrade, the elevation prompt (the person's click), the finish
  page with the lockup on forest and the sponsor badge in the sidebar.
  The app launched, put the rc.4 server in the WSL distribution and ran
  it; its page was driven through Electron's own debugging port
  (`--remote-debugging-port`, for one launch) with real keys and mouse
  for what a person types and hovers, screenshots of the window for what
  shows. Passed, each with a screenshot: **3b** two loose sessions (one
  asking), a run of three (one asking, one exited, folded "Exited · 1"
  with the count), the hosted session from this box with the laptop tag
  "lan-box", the Yard's count; **3c** hover (Share, Stop, More), the
  in-row stop confirm ("Stop migrate-db? … Cancel / Stop") and its
  Cancel, the run header's Share run, Stop run, Open run; **3c keys**
  `/` to the filter, ↓ to the first row, J and K over rows and the run
  block, Enter opening the row, X asking and Esc cancelling, S opening
  "Share lan-shell", R from a member opening its run; **3d** Ctrl+B to
  the rail with the counts, the run capsule holding its members, the
  laptop tile, "+2" exited, the tooltip "users api · run started 17:46 ·
  lead running · core running"; **3f** nothing dropped remains. **The
  trust question (rc.3)**: Claude Code 2.1.295 in an unseen folder shows
  the two answers on the reply bar, the row, the Yard count and the
  chat; "Yes" from the row and "Yes" from the chat each let it continue
  (no exit); "To agent" while it asks is refused with "the agent asks
  whether to trust the folder: answer with the question's choices, or in
  its terminal". **Chat 2a, 2b, 2g, 2h** with a second browser as Jane:
  names, roles and times; "To agent" typing `echo chat-to-agent-ok` into
  Claude Code with the marker "Sent to agent by nater"; the closed tab's
  count rising on her message and clearing on open; the pills on the
  session row and the run header while on the home page; "This session
  ended. The chat is read-only…" after a stop. **2e** the run's Chat
  beside Share, the scope menu "Chat only · everyone here reads it",
  "Also send to lead · waiting on a prompt: skipped" (disabled), "Also
  send to core · typed into its terminal", "Also send to review · ended";
  `echo run-chat-ok` typed into core with "Sent to core by nater"; a
  member's question in the run chat on its name. **2d** through the real
  switchyard (switchyard.rslabs.net, still rc.2): the view link's join
  card ("You'll be view only: you can watch and open files", the sponsor
  badge), joined as Guest: the terminal over "WebRTC direct", "hosted on
  naterdev-win", the chat with "You are view only: what you write reaches
  the people here, not the agent." and no agent actions. **The newline
  chords** Shift+Enter and Ctrl+Enter each added a line to a Claude Code
  prompt and Enter submitted the three lines. **G then Y** opened the
  Yard with the focus outside the terminal. **The Files tab in the app**:
  an image on the checker with "64 × 48" and Open raw, a binary file
  ("Binary file; nothing to show · 2.0 KiB. Open raw downloads it."), a
  link the shell printed clicked in the terminal and previewed in the
  pane (example.com in the sandboxed frame with New tab, Refresh, Copy),
  the Yard's focused tile opening go.mod in Monaco from its Files pane.
  Not verifiable by this harness: the Alt chords (the control server's
  key events carry no scan code, so `e.code` is empty and both xterm's
  pass-through and the shortcut matcher, which key on `e.code` under Alt,
  ignore them; a synthetic Alt+Y navigates, and a real keyboard sets the
  code) and the uninstaller's sidebar. Seen and not explained: an
  "error" badge on a shell member (lead at launch, review after a stop
  with exit 0) with no error line in the Events feed; in the todo. Two
  harness lessons: Enter or Esc sent to a focused terminal while Claude
  Code asks the trust question answers it ("No, exit" / cancel) and the
  session ends, so a keyboard pass must leave such a page first; a
  session row below the sidebar's fold cannot be hovered until scrolled
  into view.

## The trust question's answers as choices (2026-10-08)

The owner, testing rc.2: "the trust question kills the session if I answer
in the chat". Claude Code's trust dialog highlights "No, exit" (the live
test knew: its trusting answer is Down then Enter), and every typed path in
Conductor ends with Enter (the chat's "To agent", the reply boxes), while a
trust question carried no choices, so typing anything there picked "No,
exit" and Claude Code left. Now:

- **The catalog's `trustAnswers`** (`catalog.Answer`: a label and the keys
  that pick it, the trusting answer first, at most 6, inherited by a saved
  override like `trustPrompt`): Claude Code "Yes, I trust this folder" =
  Down then Enter and "No, exit" = Enter; Codex "Yes, trust this folder" =
  Enter and "No, continue without trusting" = Down then Enter. The session
  takes them as `Options.TrustAnswers`, and `fireTrust` puts them on the
  attention as its `options` (cleaned and bounded as any prompt's), so the
  reply bar, the sidebar's row, the Yard's card and the chat's question row
  show the two buttons and type the right keys, raw.
- **Typed text is refused while the question shows**: `Submit` by a person
  returns `ErrTrustQuestion` (`TrustQuestionWords`); the viewer and the host
  answer `submit`, `chat` to the agent and `chat_send` with `not_sent` and
  those words, which the chat row and the reply box show. Conductor's own
  typing (a crew's prompt, a handoff, a broadcast) already waited.
- Found on the way: Codex 0.159's own "update available" dialog (Enter
  continues with the update) is not detected as needing input, so a session
  sits on it silently; in `docs/tasks-todo.md`. `conductor host` watched no
  trust question then, so a hosted session's stayed the terminal's to
  answer (#293, fixed by PR #598: the host now holds it by the server's
  recipe for its agent).

Tests: the catalog's defaults and validation; the session's question
carrying its answers, Enter-by-text refused and the choice's keys answering;
the Codex stub's trust dialog in `trust.spec.ts` (the buttons on the page and
in the chat, "To agent" refused with the words, the chat's "Yes" trusting).

## After round 11: a newline in the prompt, the page chords, the installer's art and the sponsor badge (2026-10-07)

Four small things the owner asked for after the stack merged, in one pull
request from main (not stacked, each its own commit):

- **Shift+Enter and Ctrl+Enter are a newline in the agent's prompt.** The
  browser terminal sent a plain carriage return for Enter whatever the
  modifier, so both submitted (the bug the owner found on 2026-10-06, now
  off the todo list). `TerminalView`'s key handler takes the chord before
  xterm does and sends ESC CR (`NEWLINE_IN_PROMPT`, `utils/terminalKeys.ts`),
  what Claude Code's own `/terminal-setup` teaches VS Code and iTerm2 to
  send for Shift+Enter and what a terminal sends for Option+Enter: Claude
  Code reads it as a newline, Codex as Alt+Enter, a newline too. Plain
  Enter, Alt+Enter and Meta+Enter are untouched. vitest for the chord;
  Playwright types two chords and an Enter into the stub and finds the ESC
  at the end of each line in its transcript. Codex's reading is the live
  tier's to confirm (`make test-live`); the by-hand list names it.
- **The page chords go by each page's initial**: G then Y the Yard (was W),
  G then R the Roundhouse (was C), G then C Crews (was R); A and E as
  before; the Alt twins in a terminal follow (Alt+Y, Alt+R, Alt+C), and
  Alt+W reaches the agent again. vitest on the rows and the passthrough
  set; Playwright presses the three chords.
- **The installer's own artwork.** electron-builder's stock bitmaps (a blue
  laptop and a box) gave way to ours: `scripts/installer-art.mjs` renders
  `scripts/installer-art.html` headless at 1:1 and writes the 24-bit BMPs
  NSIS reads into `desktop/build/`: the welcome and finish pages' sidebar
  (164 × 314, the lockup on forest with an orange rule, the sponsor kit's
  badge "Sponsored by" + the RockSolid Labs logo at its foot) and the other
  pages' header (150 × 57, the lockup on the dialog's white). The
  uninstaller takes the same sidebar. A desktop vitest reads the bitmaps'
  headers (size, 24-bit, uncompressed) and the config naming them. The
  installer itself is a Windows runner's build: checked by eye on the
  next release candidate.
- **The sponsor badge on the switchyard's pages.** The footer's text line
  gave way to the kit's badge (1b) at the lower right: "Sponsored by" and
  the logo, linking to rocksolidlabs.io, on the landing page and the 404
  page (`switchyard_page.go`; the Go test and the switchyard e2e check it
  and that the logo is served beside the app). A switchyard's own join
  page shows the same badge under the card (light and dark logos), never
  inside the workbench.

## Round 11: the sidebar made simpler, and chat beside the terminal (2026-10-06)

From the design hand-off "Conductor UI.dc.html" (the 2-series is chat, the
3-series the sidebar; the 1-series is the app as built and stays), approved
by the owner on 2026-10-06. The plan: two tracks of pull requests, the
sidebar S1–S7 and chat C1–C5, each matched to its screen ids.

### Decisions

- **The sidebar lists sessions and runs** (3a, S1). A run is one block,
  kept whole, placed where its most urgent member is, its members by urgency
  then the crew's order, an exited member inside with Resume; the crew is
  not listed; a machine is a tag on a hosted session's row, not a heading;
  this server's own loose sessions say `server`, members say nothing (they
  run here); the path leaves the row for its tooltip (3f). Shared with you
  sits below your own sessions. Exited folds to one line. The model is
  `sidebarModel` in `web/app/utils/sidebar.ts`; the rail draws from it too.
- **Exited keeps the start screen's list** (#1213). Below the sessions
  Exited lists itself (those ended in the last ten minutes), it holds the
  welcome's "Pick up where you left off" rows the server no longer lists,
  on every page and in the phone's list: the same sessions in the same
  order, three at most, from one read of the records and one function
  (`welcomeResumeRows`, `useEndedSessions`), so the two never differ; a
  session still listed keeps its own row and is never drawn twice. Such a
  row looks like the others: its name, the exited mark, the agent's
  initials dashed and "ended 2h ago", its folder as its tooltip. It opens
  its record; its Resume is the welcome's, which asks first (Resume… opens
  the record for an end not seen); it has no hover actions, menu or
  long-press sheet, J, K and Enter reach it and the filter finds it by
  name and folder. It leaves once its conversation runs again and the
  next ended session takes its place; at the ten-minute mark a row keeps
  its place and only its kind changes. The section's last line is "All N
  ended sessions" by the welcome's rule. The header counts the rows,
  folded it shows a mark for each, the fold stays the person's, and the
  rail's +N counts them. The records are read again on a start, an end,
  a session leaving the list, the app's stream of events connecting
  again, a token change and a record forgotten (from its page or after
  it was left). One request is open at a time, aborted after 20 s; a read
  that fails keeps what the last answer showed and is asked again after
  1 s, doubling to 30 s, while a place shows the list; a server that
  keeps no history adds nothing and is not asked again (`sidebar.test.ts`,
  `endedSessions.test.ts`, `useEndedSessions.test.ts`,
  `useSessionRecord.test.ts`, `ended-sessions.spec.ts`).
- **Sections fold from their headers** (3c, S1), remembered per browser in
  `conductor.sidebar.folds`; a folded header keeps its count and up to six
  status squares; Exited starts folded; Needs you opens again by itself for a
  new prompt (`newlyNeedingInput`, the notifications' own rule), the first
  list a page sees priming the comparison so a reload reopens nothing.
- **No scoping on a run page** (3f, S1): the full list shows with the open
  run's block marked, its section unfolded and scrolled into view; the Crew
  box and the laptop headings are gone.
- The counts: Needs you is the one number of what needs you (UX1 PR-13);
  Finished and Working are their sections' live sessions; Exited is that
  section's.
- **Actions on a row** (3c, S2): Share, Stop and More appear on hover in
  place of the dot, outside the row's link (a link holds no button); a run
  header offers Share run, Stop run and Open run; a member has its own Share
  and Stop. Stop asks in the row, with the design's words
  (`stopQuestion`). A right-click or a touch long press (Reka's context
  menu) opens the same list as More (`rowMenuItems` in
  `utils/sidebarActions.ts`): Open, Open the run, Share…, Show in the Yard
  (`/yard?focus=<id>`), Stop…; a run header Open run, Share run, Stop run.
  One Share dialog serves every row, mounted on its target a tick before it
  opens so that it mints the link.
- **Answer in the row** (3b, 3c, S3): `rowPrompt` (`utils/sidebarActions.ts`)
  turns a row's prompt into choices (numbered 1..9, `UKbd`) or a reply
  field, and marks a hosted session whose host is away, where the controls
  wait disabled with "The host is away". `SidebarPrompt` sits below the
  row's link (a link holds no button). The answer takes the Yard's path,
  `useQuickReply` (a short-lived control connection, the relay for a hosted
  session), and its busy set, so the Yard's card and the row agree; the
  stream clears the prompt and the row moves to Running by itself. The
  field stops its keydown events, so the window's digit listener and, from
  S4, the list's keys never see what is typed.
- **The list's keys** (3c, S4): one `keydown` handler on `[data-session-list]`
  in `SessionSidebar.vue`, live while a row has the focus (`focused`, a row
  id, set by `focusin`; the filter's ↓ puts the first row there). ↑ ↓ or J K
  move by `moveFocus`, Enter opens, 1–9 answer the focused row's prompt
  through S3's path (digits are consumed even without a prompt), R opens a
  member's run, S shares, X asks in the row, Escape leaves the list. A Stop
  question asked with a key (X, a menu's Stop… chosen with one, the row's Stop
  button pressed with one) takes the focus on its Stop (Enter stops, Escape
  cancels) and gives it back to the row when it goes, by Cancel or by Stop (a button
  of it pressed with a key leaves it there too); the phone's sheet puts
  the focus on its Stop too, but a tap on its Cancel or Stop moves no focus;
  one asked with the pointer takes nothing (`useStopAsk`, #1292). A held key's repeats
  press nothing in the list. Every key the
  list owns calls `preventDefault` and `stopPropagation`, so the Yard's J K
  and `QuickReplyBar`'s window digit listener (which also returns for a
  target inside `[data-session-list]`) never see it; a field in a row keeps
  its keys, Escape excepted. The stop question is one model
  (`confirmingId`): a hover Stop and the X key set the same one, and the
  row components take `confirming` as a `defineModel`. Focus is by row id,
  so a row that moves sections after an answer keeps it. `SIDEBAR_SHORTCUTS`
  ("The sidebar") lists the keys after Everywhere in the shortcuts modal;
  the `/` row moved into it. Links stay tabbable in the usual way: no roving
  tabindex, Tab walks the rows.
- **The header's menus and a foot of pages** (3b, S5): `SidebarHeaderMenus`
  beside the name holds Alerts (the two switches of `useAttentionSettings`)
  and your menu behind your initials, an amber chip while no workbench
  token is set (`accountItems` in `utils/sidebarActions.ts`: Your name…,
  Keyboard shortcuts, Toggle theme, Workbench token…, Forget token). The
  foot holds the pages alone; the six-icon `[data-sidebar-tools]` row is
  gone. On the rail the same two stack in the foot above the expand button.
  Your name is a small dialog (`[data-name-dialog]`, its input still labelled
  "Your name"); `WorkbenchTokenGate` stays the layout's, opened by the menu.
- **The managed runs' ledger in SQLite (#340, 2026-10-22).** The owner's
  choice for the harness (#334): `internal/crew/ledger`, the one importer of
  `modernc.org/sqlite` (SQLite translated to Go, so `CGO_ENABLED=0` stays),
  one database `runs/managed.sqlite` in the data directory, 0600, opened
  with WAL, a full sync (on darwin a full fsync), foreign keys and a busy
  timeout, one connection: a transition is one `BEGIN IMMEDIATE … COMMIT`
  that puts the rows, records the run's next event and answers a command,
  then bumps the run's revision. Schema v1: runs, tasks, attempts, checks
  (a log of at most 1 MiB with its SHA-256), commands (the receipts, keyed
  by run, actor and id: a repeat with the same content gets the same
  receipt, other content `command_conflict`, 4,096 per run), events (a
  gapless `seq`). `Recover` at start turns what the last owner left open
  into interrupted or uncertain and writes one `recovered` event per run,
  once. `Prune` deletes a closed run's rows when nothing cites it. The
  owner lock `runs/owner.lock` (flock, tried once at open and then in the
  background for 10 s, so a server replacing one still shutting down
  serves at once and takes the lock as it is let go): held by another
  server, unsupported by the filesystem, a database that fails its check or
  one a newer Conductor wrote all open the ledger read-only, logged, the
  legacy runs untouched. `Run.Managed` (omitempty) marks a managed run's
  record with its revision: the records never count or prune it, never
  mark it interrupted, never write an older revision over a newer one;
  `Records.Delete` is the owner's. `GET /api/runs/{run}/commands/{command}`
  reads a receipt without acting. Nothing writes to the ledger yet: a crew
  with tasks (row 4) and its dispatch (row 5) come next; the 503 for a
  managed launch and the snapshot rebuilt from the database come with
  them. Go, race: the ledger's schema, a newer schema and a damaged
  database read-only, the owner lock across two processes, a transition all
  or nothing with a commit made to fail, 50 goroutines' events gapless,
  receipts, recovery concluding once, pruning and what is not prunable,
  the bounds; the records' managed rules; the receipt route.
- **A run's record is never pruned while the engine holds the run (#335,
  2026-10-22).** `Records.Save` journals a run from its launch on and, on
  every save, prunes the oldest records past 500 by start time without
  asking whether a run is live: a long run's record, the oldest, was
  deleted and written again two seconds later, and a server that ended in
  between had no record of it. `prune` now leaves out the records of the
  runs the engine holds and never counts them (`Records.held`, set by
  `RecordEnds` from the engine's `held` set, a lock-free map written in
  `add` and `forget`); the check takes no engine lock, since the save a
  forget makes (`journalForgotten`) prunes under it. Go, race:
  `TestAHeldRunsRecordSurvivesThePrune`, with that save run inline under
  the lock.
- **A bounded runner for commands Conductor runs outside a PTY (#338,
  2026-10-22).** `internal/proc.Run(ctx, Spec)`: an argv array, never a
  shell line; an absolute directory; a required timeout (at most two hours)
  past which the process group is killed, as the probes kill theirs; the
  environment a session gets (`pty.BuildEnv`: the allowlist and the
  caller's `Allow`, `CONDUCTOR_*` and the blocked loaders out, a
  `CONDUCTOR_*` or loader name in `Env` refused before the start), then
  `TERM=dumb` and `NO_COLOR=1`; stdin from nothing; stdout and stderr
  together through a pipe of Conductor's own, the first 64 KiB and the
  last 16 KiB kept in memory with the total and `Truncated`, an optional
  log of the first 1 MiB, a dropped line and the last 256 KiB, written on
  a goroutine of its own so a writer that blocks holds nothing up (the log
  is cut, and `LogErr` says so); `Started` called with the pid, the group
  and the start time once the process exists and before any output is
  read; the result's exit code or signal, `TimedOut` (the run's own
  deadline) told from `Canceled` (the caller's context, however it ended),
  and `Killed` when a child the process left behind still held its pipe
  when the process exited. The group is killed when its leader has exited
  and before it is reaped (a `waitid` without reaping on Linux, a kqueue
  on macOS say so; a process gone before the watch was set up counts as
  exited; a watch that cannot be set up, or fails while the process runs,
  ends the command at once rather than invent an exit, named in `Err`):
  the exited process keeps its pid, and so the group's id,
  until it is reaped, so the group is still its own and no other's, and
  what the process left behind goes with it, its output redirected or not.
  No signal to the group is sent once the reaping has begun, and a cancel
  in flight finishes before it; the process itself is killed with the
  group, so a command that joined another group is still ended at the
  timeout. A child that left the group (setsid) and kept the output is
  given 2 s, then left alone, named in `Err`. `golang.org/x/sys` becomes a
  direct dependency for the two notifications (it was indirect already).
  No callers yet: the managed-run checks (#334, row 5) are the first. Go,
  race: exits and a signal, a bad spec refused, the group killed at the
  timeout, a cancel told from a timeout, a leftover killed after exit 0 and
  exit 3, head and tail and the log over 1 MiB, the environment stripped,
  `Started`'s pid.
- **A crew can define tasks: who does what, after which results, checked
  how (#342, 2026-10-22).** Row 4 of the agent harness (#334,
  `docs/plans/agent-harness-order.md`). A saved crew takes `tasks`, each
  `{id, member, kind: work | review, instructions, needs[], checks[{id,
  argv, timeoutSeconds}]}`, and a crew-level `setup[]` of commands run in
  every new attempt worktree; `Crew.Validate` holds them to the server's
  rules (ids `^[a-z0-9][a-z0-9_-]{0,39}$` and unique, 128 tasks, known
  members and needs with no cycle, a review needing one work task and
  having no checks, every member with a task, 8 checks of argv within the
  member-args bounds and a timeout of 1–3600 s, instructions of 8,000
  characters, isolation `worktree`, every member started by its tasks:
  `start.when: "task"`, refused in a crew without tasks). `session.CrewRef`
  gains `task` and `attempt`, set in an attempt's environment as
  `CONDUCTOR_TASK`, `CONDUCTOR_ATTEMPT` and `CONDUCTOR_TASK_FILE`
  (`crewInject`). A config key `crews.managed` (`CONDUCTOR_CREWS_MANAGED`,
  on by default). Until a run can dispatch tasks (rows 5 and 6) and
  continue after a restart (row 8), the server refuses on its own:
  `Launchable()` refuses a crew with tasks ("cannot be launched yet", `400
  invalid_crew`), and a managed run's record is not resumed, nor are its
  members started, added or resumed by hand (`409 managed_run`). The
  editor: a Coordination select (start rules | tasks) that makes the crew
  managed (worktrees, every member by its tasks) and shows a Tasks table
  (`CrewTasksTable`: id, member, kind, needs, instructions, checks in a
  popover with `ArgvInput` chips, a quoted argument one element; the Setup
  commands below), the members table losing its Starts column, the rules
  mirrored client-side (`taskProblems`) under each row and in the Save
  gate, Launch disabled with the reason. `docs/protocol.md` has the body
  and the bounds. Go, race: the validation table (`tasks_test.go`), the
  store round-trip with a legacy crew's JSON unchanged, `crewInject`, a
  managed crew saved then refused to launch, a start rule refused in it, a
  managed record refused by resume. vitest: `taskProblems` and the row
  problems, `toCrewInput` with tasks, `draftTask`, `tasksRenamed`, the task
  start's words. Playwright `tasks-editor.spec.ts`: a cycle blocks Save
  with its words; a check's quoted argument saves as one element; the
  saved crew's tasks as sent; Launch disabled and refused by the server.
- **A managed run dispatches tasks into attempt worktrees and takes their
  results (#344, 2026-10-23).** Row 5 of the agent harness (#334). A crew
  with tasks launches a managed run: its tasks are dispatched as attempts, in
  plan order as their needs have results, each a fresh member session in
  `<cwd>/.conductor/worktrees/<run>/<task>.<n>` on `crew/<run>/<task>.<n>`,
  made at the commit the task starts from (its first need's result, the run's
  base, or its own last attempt's result when that failed a check), with the
  task in `.conductor/task.md` and `task.json`, the crew's setup run first and
  one line typed that says where the task is and how to submit; four attempts
  in flight per run, three per task, one per member (its previous session let
  go first); a place among the server's sessions is reserved before anything
  is made (`session.Reservation`), and a refusal spends nothing. A result
  (`Engine.SubmitResult`) needs the worktree on the attempt's branch and
  clean apart from `.conductor/`, HEAD descending from every input (a
  review's HEAD the candidate's), no `.conductor` directory and no submodule
  in the tree; a work task's checks run in a detached checkout of the result
  commit after the crew's setup there, one after another, each
  recorded before it starts, with its process and with its outcome, and the
  checkout compared with the commit after each (content, mode, link target,
  through an index of its own; HEAD still the commit); a check that exits
  non-zero, times out, moves the checkout or changes tracked files fails the
  attempt at it. Every change of state is made and recorded in one
  transaction of the run's, the dispatch that rests on it after the commit:
  a run's transactions commit in order, each with the state as it was, a
  change the ledger refuses is undone or pauses the run's dispatch, and the
  end is reported once its commit is in; a submitted result is kept whole in
  the attempt's row (summary, issues, verdict, findings: the ledger's schema
  is version 2 for it, a version 1 database brought to it as it opens), and
  the checks' checkout refuses a crew directory the result turned into a
  link. A live managed run, or one with a change the ledger has not taken, is never
  evicted for room; a cancelled attempt's context and session end with
  whatever commit makes the cancel durable; the end of a
  managed run is told once the change that ended it is committed, and a stop
  the ledger refused is the stop's error. A done finishes nothing (one reminder), a handoff is noted
  and never typed, a session ending before its result fails its attempt.
  Whichever change settles the run (a result's verdict, a last attempt whose
  session ended, a dispatch that failed, a parked attempt, the scheduler
  failing a task whose attempts are spent, as a continuation of a run
  stopped in its last attempt does) records `run.finished` with the outcome
  in its own commit, the task's row and the outcome with it (#1207).
  Every transition goes to the ledger before its side effect. The run reports
  `tasks`, `paused` and `outcome` and is finished by the outcome, not by its
  sessions ending; PauseRun, CancelTask and RetryTask drive it; Stop ends the
  attempts and waits for the checks. A run finished by its outcome (succeeded,
  failed or cancelled) left its members' sessions running for a look; since
  #1488 each ends with its agent's turn, but a failed run's, which stay for
  whoever decides what becomes of it; stopping them sooner, one by one or with the run's Stop
  (which ends an open preview of it too), records no stop: the run stays
  finished with its outcome, in the ledger and on every page, through the
  server's stop and its next start too (#1193). The engine's launch gate is lifted with a
  ledger; the API's stays until row 6 (the routes, tools and CLI). Tests: the
  engine with a fake ledger and fake sessions (`managed_test.go`), the
  registry's reservations, the web run-state mirror. Not here: the agent's
  routes and tools, the run page, recovery (rows 6–8).
- **An agent reads its task and submits its result; a review's findings
  lead to a bounded repair (#344, 2026-10-23).** Row 6 of the agent harness
  (#334), in the same PR as row 5. An attempt's session reads its task and
  submits its result with its own token: `GET /api/sessions/{id}/task`
  (`task.md` in pages of 32 KiB, with `task.json`) and `POST
  /api/sessions/{id}/task/result` (`201` once recorded, `200` for the same
  commit again, `409` with why and the attempt running on; the workbench
  token is refused, a result is always the agent's); the MCP tools
  `task_context` and `task_result`, `conductor task context|result`
  (`--summary`, `--issue`, `--commit`, `--verdict`, `--finding
  "SEVERITY[:PATH[:LINE]] MESSAGE"`, `--file` for strict JSON; loud outside
  a session, unlike `crew`), and the skill's "Your task" section. A review's
  `needs_changes` reopens the task it reviewed (`Engine.reopen`): the task
  has no result, its next attempt starts at the reviewed commit with the
  findings in its task file (`task.json`'s `repair`, "Findings to address"
  in `task.md`), and what rested on the result is withdrawn transitively
  (`withdraw`): the review and every dependent blocked again, their results
  dropped, an attempt in flight cancelled at stage `withdrawn` with its
  session stopped once recorded, none of it counted against the tasks; with
  no attempt left the task fails keeping the repair for a retry. Commands
  with receipts (`internal/crew/commands.go`): `POST /api/runs/{run}/pause|
  unpause` and `…/tasks/{task}/cancel|retry|accept` take `{commandId,
  expectedRevision?}` and answer `{receipt}` written in the change's own
  transaction (the same id again is the same receipt, `repeat: true`, also
  for a failure; other content `409 command_conflict`; a stale revision
  `409 stale_revision` and nothing kept); `Engine.PauseRun`, `CancelTask`
  and `RetryTask` share the changes; Accept takes a failed task's last
  submitted commit as its result. `GET /api/runs/{run}/tasks/{task}` gives
  every attempt with what it submitted. The API's launch gate is lifted:
  a crew with tasks launches when `crews.managed` is on and the ledger is
  the server's (`409 managed_off`, `503 ledger_unavailable`);
  `checks.maxConcurrent` (`CONDUCTOR_CHECKS_MAX_CONCURRENT`) bounds the
  checks running at once. The e2e stub is a worker (`STUB_WORKER=mcp|cli`,
  catalog ids `worker` and `worker-cli`): it reads the task through
  `conductor mcp` on stdio or the CLI, commits `stub-<member>.txt` (and
  `stub-fixed.txt` once a finding or an attempt before asks), reviews
  `needs_changes` once then `approved`. Tests: the engine's review gate,
  withdrawals, receipts and Accept (`commands_test.go`), the routes
  (`api/tasks_test.go`, the launch gate included), `conductor task` and the
  tools (`cli/task_test.go`, `mcp_test.go`), the skill, and Playwright
  `tasks.spec.ts` (a check failing once, the repair, the dependent at the
  accepted commit, the run's outcome, no start by a done) and
  `tasks-review.spec.ts` (a review's needs_changes and the approved repair).
- **The run page shows tasks, their checks and results, and what to do next
  (#344, 2026-10-23).** Row 7 of the agent harness (#334), in the same PR as
  rows 5 and 6. A managed run's page has a **Tasks** tab first
  (`?view=tasks`; a legacy run asked for it gets the grid): one row per task
  in the crew's order (`RunTasks.vue`) with its state's mark and word
  (`taskStatus`, since the UX review's PR-10), kind,
  member, attempt, what it does in words (`taskWords`: what it waits for,
  which attempt runs or checks, how it ended, why a ready task does not
  start), its result commit, and its actions (Open the attempt's session,
  Retry, Accept anyway…, Cancel…, Copy branch; `taskActions` says which
  apply). Since the UX review's PR-11 the rows are a table, state, task,
  who, what and actions each read straight down (under 48 rem a row is
  two lines, and its actions a line of their own below them): the state
  said once, the attempt once (in the words when they
  name it, else "attempt N" past the first), the owner only when the task
  names one, and Cancel…, Copy branch and Ask Brakeman why behind the row's
  menu, so nothing in a row at rest is red. The selected task, kept in the
  URL as `?task=`, opens its result
  (summary, issues, findings) and every attempt with what it submitted
  (`GET /api/runs/{run}/tasks/{task}`). Cancel and Accept anyway ask first.
  Every command carries a receipt (`utils/tasks.ts`: the browser mints the
  id, a reply lost to the network is asked for once more with the same id,
  a refusal's words come from the receipt; `useTaskCommands` says a refusal on the line; what was done, the task's row shows).
  The header has two rows (`CrewRunHeader.vue`, UX1's PR-9). Row one: the
  run's name, whole from 1024 px up (below it the label and the short id
  give way first), one ticket chip ("Launched from CND-12 · plan r3", or the
  linked ticket's when the run was not launched from one; both only when
  they name two tickets, `runTicketChips`), then Chat with its unread
  count, Continue, Pause / Resume for the dispatch (a receipt too), Stop
  (neutral until its confirm), one menu ("More for this run": Add agent and
  Share) and full screen. Row two, at every width: what the run is doing
  (its bar, the tasks counted by part, held tasks in amber; and its one
  sentence, "2 of 6 done · 1 working · 1 checking · 2 need you", whose
  "need you" counts the run's items of what needs you; a run of members
  says "1 working · 2 finished"), "scheduling paused" with the pause's words,
  "cleaning up", the people, the Logins, who launched the run with the
  launch's receipt, and how long it has been up. The grid's tiles say the member's task
  (`build #2`). The graph gains a **Tasks | Members** switch on a managed run
  (Tasks unless switched; the choice kept with the graph's preferences).
  Tasks mode draws the run as lines (UX1 PR-33, `RunLineDiagram.vue` over
  `utils/lineDiagram.ts`): a task is a station, a chain of tasks a line, a
  task that starts from a result another line goes on from a branch, and a
  task that needs more than one line's result a join; every line is one
  neutral ink, and a station carries its task's mark (`StatusMark`'s svg
  form), so the run's position is the stations that are lit. The layout
  reads the tasks' ids and needs alone: a change of state recolours a
  station and never moves it. Forty tasks fit the window with their names;
  Fit scales the drawing to its pane between half size and full, past which
  the pane scrolls inside itself; Direction draws it left to right or top to
  bottom. A click or Space selects a station (`?task=`), Enter or a double
  click opens it (its attempt's session, else the task in the Tasks view),
  the arrows move the focus along a line and across the lanes, and Tab walks
  the stations by depth; under the drawing a caption for the selected task
  says its member, its words and its attempt, with Open and Show in Tasks. A
  need the run has no task for, or a cycle, is a station with its warning.
  Members mode stays Vue Flow's, each graph on a store of its own
  (`data-graph-store`, #449). The legend lists the task marks and the line,
  the branch and the join. A phone gets the tasks as a list, one after the
  tasks it needs (`taskListRows`). The palette:
  the run page's group gains a row per task (Enter shows it in the Tasks
  view; → opens its session, retries, accepts or cancels, the last two asked)
  and a Pause / Resume row; a run row's detail says `2/5 tasks · 1 failed ·
  paused` and offers Open the tasks. The web client gains `runTask`,
  `pauseRun` and `taskCommand`, `ApiError` the whole reply (`body`) for a
  refusal's receipt. Tests: vitest `tasks.test.ts` (counts, badges, words,
  actions, the id, the retry-once wrapper and the refusal) and
  `taskGraph.test.ts` (depths, warnings, the list order); Playwright `tasks.spec.ts` gains the page: the rows and their
  states, the commit against `git rev-parse crew/<run>/build.2`, the header's
  `2/2 tasks`, the detail's attempts with the failed check and what was
  submitted, the tile's `build #2`, the graph's two stations on one line
  and the switch to the members and back, the palette's task row; and a crew
  whose check always fails: `1 failed`, Pause and Resume with the badge,
  Accept anyway through the dialog finishing the run with attempt 3's commit
  and the dependent starting from it.
- **A managed run continues after a restart without repeating finished
  work (#344, 2026-10-23).** Row 8 of the agent harness (#334), in the same
  PR as rows 5–7. The server, taking the ledger's owner lock at start,
  concludes what the last one left open (`ledger.Recover`) and writes the
  record of every managed run whose record lags the ledger or is missing
  as the ledger has it (`crew.Recovered`, `syncRecords`: the run
  interrupted when the recovery found it running, each task as its row and
  its last attempt say, the sessions ended), so the run reads right until
  it is continued. `POST
  /api/runs/{run}/resume` on a managed run, held or recorded, makes a
  continuation (`Engine.ContinueRun`, `internal/crew/continue.go`): a new
  run of the crew as launched from the same base, the old named in
  `resumedFrom` and naming the new in `resumedBy` (the ledger's
  `continuedFrom`/`continuedBy`, written in the continuation's first
  transaction), each task taken up as its rows say: a result that stood
  kept by reference (`importedFrom`, no attempt, a dependent's task file
  naming the old run's branch), a failed or cancelled task as it was, a
  work task interrupted or stopped while its result was being verified
  given a session-less attempt that verifies the same commit again
  (`reverify`/`dispatchCandidate`, `result.reverified`, not counted), a
  task whose attempt's launch is uncertain failed with why until a retry,
  the rest ready or blocked; the attempts spent before count against the
  tasks (`task.prior`) and number the next attempt, so branches never
  collide. The web continues a managed run from its header (Continue) once
  it stopped or ended with an outcome, and says what was kept and what a
  continuation takes up. Tests: `crew/continue_test.go` (results kept with
  the old branch as input, fresh attempts numbered after the interrupted
  one, the rows naming each other, the candidate verified again without a
  session, the uncertain launch waiting for a retry, the refusals, the
  recovered record), `api/continue_test.go` (the resume route continuing
  a stopped managed run once, the live run refused), vitest for the
  words, and Playwright `tasks-resume.spec.ts`: a server of its own ended
  while a check runs, started again on the same data, the record
  interrupted, the continuation verifying the candidate again and the
  dependent starting from it, the old run naming the new, the pages.
- **Members of a managed run exchange durable messages (#344,
  2026-10-23).** Row 9 of the agent harness (#334), in the same PR as rows
  5–8. A member sends another a message (`POST /api/sessions/{id}/
  messages`, the MCP tool `message_send`, `conductor task send --to`):
  kept in the ledger (schema version 3: a `messages` table, with the
  checkpoint column of row 10; a version 2 database is brought to it) and
  typed into the recipient's session as one line, `Message from <from>
  (#n): …`, after its task line through the handoff queue once its attempt
  has one (`deliverMessages`, `handoff.seq`; a member not started yet gets
  it then; a continuation carries what was not delivered); the recipient
  reads its inbox (`GET …/inbox`, `inbox_read`, `conductor task inbox`)
  and acknowledges (`POST …/inbox/ack`, `inbox_ack`, `conductor task
  ack`), keeping at most 50 not acknowledged (`429 inbox_full`). A handoff
  reported in a managed run is a message to the member it names. The run
  log and the events (`message.sent`, `message.delivered`,
  `message.acked`) say so; `GET /api/runs/{run}/messages` lists them. The
  skill's "Messages, blockers and checkpoints" section says how. Tests:
  `crew/messages_test.go` (typed after the task line and recorded
  delivered, the inbox and its acknowledgement, the refusals, the full
  inbox, a handoff as a message, a continuation carrying a message),
  `api/messages_test.go`, `cli/task_test.go`, `mcp_test.go`, the skill
  test, and Playwright `tasks-messages.spec.ts` (the chatty worker's
  message reaching the writer once it has its task, read from its inbox).
- **A member reports a blocker and saves a checkpoint (#344,
  2026-10-23).** Row 10 of the agent harness (#334), in the same PR. An
  attempt reports what blocks it (`POST /api/sessions/{id}/task/blocked`,
  `task_blocked`, `conductor task blocked --reason --message`): the task
  carries the blocker (`blocker {reason, message, by, at}`; the Tasks view
  says "attempt n blocked by lead: reason"), the session asks the message
  as the agent's own question, and a `working` or `done` report of the
  attempt (`OnActivity` → `unblock`), or its result, clears it
  (`task.blocked`, `task.unblocked`). An attempt saves a checkpoint (`POST
  …/task/checkpoint`, `task_checkpoint`, `conductor task checkpoint
  --done --remaining --notes`): what is done, what remains and notes, tied
  to the commit its worktree is at, kept on the attempt and in the ledger
  (`attempts.checkpoint`, `task.checkpoint`); the task's next attempt reads
  it in its task file ("Where the last attempt got to"), and an attempt
  after one that ended without a result, or a continuation's first attempt
  at the task, starts at the checkpoint's commit (`startCommit`), so a
  crashed session's work is not lost. The Tasks view shows an attempt's
  checkpoint. Tests: `crew/checkpoints_test.go` (the blocker shown,
  cleared by a working report and by a result, refused on an ended
  attempt; the checkpoint kept in the row, the next attempt starting there
  with the section in its task file, a continuation's first attempt too),
  `api/messages_test.go`, `cli/task_test.go`, and the chatty worker's
  checkpoint in `tasks-messages.spec.ts`. The Codex review of rows 6–10
  (ten findings) led to: a command taken in a transaction of its own
  before it acts (its row `accepted`; the cap, a conflict and a repeat
  answered there with nothing changed), settled in a second, a stale
  revision kept as a failed receipt; a checkpoint bounded as kept (16 KiB)
  before anything changes, never a review's (its attempt always starts at
  its candidate), cleared on a dependent when its input is withdrawn;
  texts cleaned (`session.CleanMessage`) and bounded in bytes before they
  are kept or typed; the delivery intent recorded before a message is
  typed (`message.typing`), an uncertain delivery not typed again after a
  restart, a line the recipient's end cut off before it went in recorded as
  not typed (`message.untyped`) and typed into the next session; a continuation carrying repairs and allowances (`tasks.repair`,
  `tasks.extra`), every message under its own rows, and an import's source
  and summary through later continuations; delivery going on past the
  queue's room; a recovered record dropping a withdrawn result
  (`review_fixes_test.go`).
- **Yardmaster by hand: real crews on WSL and the Mac, and the Windows app's
  RC (#350, 2026-10-24).** Row 11 of the agent harness, named Yardmaster
  (#334). Three crews ran on the WSL box (Claude Code 2.1.309 and 2.1.310 on
  Opus 5.5, Codex 0.163.0; main at 2e88f38) and one on the Mac (Codex 0.163.0
  in every seat, since Claude Code there is not signed in), each a `build`
  work task with checks, a Codex `review` of it and a dependent `docs` task,
  in a scratch repository both agents trust, yolo on, driven through the API
  with the workbench token and read through the run page in headless Chromium.
  The first WSL crew finished in 2.5 minutes with every task succeeded: the
  builder read the checks from its task file and wrote the CHANGELOG the
  second check wanted before submitting (a check the task file names never
  fails once), the writer reported its blocker, messaged the reviewer, saved a
  checkpoint and submitted, and the Tasks view, the task detail, the graph and
  the grid said so. The second: a check that fails its first run (a script
  outside the worktree) failed attempt 1 and attempt 2 passed from attempt 1's
  commit; a task whose check always fails spent its three attempts (the agent
  wrote "Accepting it anyway is a decision for a person"); Pause answered a
  receipt, the same id again the same receipt with `repeat`, a stale revision
  `409 stale_revision`; Retry while paused made the task ready and its attempt
  waited; Unpause ran it; Accept anyway took attempt 4's commit and turned the
  run's outcome from failed to succeeded. Codex's "Update available" dialog
  held the reviewer's task line until Escape dismissed it as a person would,
  and the line and a waiting message went in. The third: the reviewer's
  needs_changes reopened `build` with its finding and withdrew the finished
  docs result; during the repair attempt the server was killed and started
  again on the same data within a second: the run read interrupted with the
  attempt so marked, Continue made a continuation that dispatched the repair
  as attempt 3 of 3 at the reviewed commit with the finding in its task file,
  and the review asked for changes a second time (NOTES.md began with `# Notes`,
  not `reviewed`): build had no attempt left, the run ended failed with the
  task's words saying "retry it to allow one more", Retry gave attempt 4, which
  fixed the line, the review approved on its third attempt, docs ran a third
  time from the approved commit and the run succeeded. Claude Code's own safeguard paused one builder session
  ("Session paused", two numbered choices); it showed as needing input and the
  digit pressed in its terminal continued it on Opus 4.8. On the Mac every task
  succeeded; the Codex writer used the CLI forms (`conductor task
  blocked|send|checkpoint|result`); the ledger's files are 0600 on APFS; the
  Codex builder ran the first-run check itself, so it passed at the server.
  Found and filed, none stopping a run: #351 (a task that needs a review
  starts at the run's base, the input commit empty), #352 (a message to a
  member with no attempt in flight is never typed though its session lives),
  #353 (a blocker's question stays asked after the result), #354 (Codex starts
  `conductor mcp` without the session's variables, so every Conductor tool
  fails under Codex and it falls back to the CLI; `mcp_servers.conductor.env_vars`
  fixes it, proven with `codex exec`), #355 (a failed check's output reaches
  neither the attempt's words nor the next task file, and the start commit is
  labelled the run's base). v0.7.0-rc.16 was published as a prerelease for the
  Windows app pass, which waits for the app's restart. Docs: the railroad
  names (Conductor, Yardmaster, Brakeman #356, Switchman) in the README,
  `docs/architecture.md`, `docs/repository-map.md` and AGENTS.md; the
  architecture's crew-runs section gains the managed run.
- **Yardmaster's leftover steps with real agents on WSL and on a Mac,
  observed 2026-11-22, and what they found, fixed (#1075).** Both on a build
  of `main` at 7b53bd8d (`conductor v0.7.0-rc.24-866-g7b53bd8d`), the
  open-source build with no account, with real Claude Code (on Haiku) in the
  seats of small crews in a scratch repository: each a `build` work task
  with a check outside the worktree (a file beside it made it slow or
  failing) and a `docs` task that needs it, driven through the API with the
  workbench token and in headless Chromium. On the WSL box, the night
  before, Claude Code was 2.1.327, then 2.1.330 after its own update. On an
  Apple silicon Mac with macOS 27 in the morning, the same commit cross-built
  for darwin/arm64 ran as a launchd job reached through an SSH tunnel;
  Claude Code was 2.1.325 at the first launch, which installed 2.1.330 as it
  started, and 2.1.330 in every session that worked. Codex was not used on
  WSL.

  On WSL:
  1. Cancel… from a running task's row menu, confirmed with "Cancel the
     task", answered a receipt. The attempt's session and its agent process
     ended, `build` was cancelled and `docs` never started ("needs build,
     which will not succeed"). The same command id again gave the same
     receipt with `repeat`, and an old revision `409 stale_revision`. The
     run ended cancelled, its header saying Stopped, with Copy branch still
     offered.
  2. The palette's task rows showed "kind · member · words" with each
     state's mark. Enter opened the task's detail. Retry, Accept anyway…
     (asked first) and Cancel… (asked first) answered the receipts the Tasks
     view's own controls give, with their effects: a new attempt; the run's
     outcome turned from failed to succeeded; a working task's agent ended.
     Preview this candidate, on a run with a project manifest, opened the
     candidate's preview page "as committed", and the row then offered Open
     the candidate's preview.
  3. A handoff in a managed run was logged "sent as a message" and started
     no one. A done finished nothing and drew one reminder. The message was
     kept until `docs` had its task line, typed as "Message from build (#1):
     …", read with the inbox and acknowledged.
  4. An attempt that saved a checkpoint and whose agent was killed ended
     without a result. The next attempt started at the checkpoint's commit,
     with "Where the last attempt got to" in its task file and the
     checkpoint in `task.json`. With the server killed after a checkpoint
     and started again, Continue's first attempt started at that checkpoint.
  5. A launch with `crews.managed` off was refused `409 managed_off`, and one
     while another server held the ledger `503 ledger_unavailable`.

  On the Mac:
  1. A message to a member not started yet was kept ("docs has not had its
     prompt yet"), typed after its task line as "Message from build (#1): …"
     and acknowledged through the inbox. Messages to a member whose task had
     succeeded were typed into its idle session, read and acknowledged.
  2. A blocker showed in the Tasks view ("blocked by build: …"), in the
     task's detail and under Needs you, and was asked in the session as its
     question. A checkpoint showed in the run log and on the attempt.
  3. Retry of a cancelled task, Accept anyway… of a failed task (asked with
     Keep it and Accept the result; the run's outcome turned from failed to
     succeeded), Pause and Unpause each answered a receipt; the same id again
     answered `repeat`, an old revision `409 stale_revision`.
  4. With the server killed during a check and started again on the same
     data, the run read interrupted, and Continue verified the same
     candidate again as attempt 2 with no agent session.
  5. Stop during a check ended the attempt (stopped, its check interrupted)
     and the check's process.
  6. The ledger `runs/managed.sqlite` and its WAL and shared-memory files are
     0600 on APFS.
  7. With Claude Code in the reviewer seat, a review used the Conductor MCP
     tools, its needs_changes reopened `build` at the reviewed commit, the
     repair passed and the second review approved.
  8. Cancel from a running task's row menu, a handoff sent as a message and
     a restart at a checkpoint went as on WSL: the agent ended and its
     dependent was blocked for good (the same id `repeat`, an old revision
     `409`); the handoff was "sent as a message", a done drew one reminder
     and finished nothing; an attempt after an agent killed at its
     checkpoint started at the checkpoint's commit with "Where the last
     attempt got to" in its task file.

  Observed differently from the words here: the launch refusals' words
  showed in a "Launch failed" toast for a few seconds and the launch sheet
  closed (fixed here, below). A message typed into a working Claude Code
  session waits until its turn ends. Agents told to stop and wait after a
  checkpoint ended their turn and met the done reminder; one then submitted
  its half-done work, on each machine. A task blocked for good in a
  cancelled run was marked waiting (fixed here, below). On the Mac, unlike on WSL: the blocker's question
  left with the agent's done each time, never with its result; Claude Code
  ran the `sleep` commands it was told to run in the background and ended
  its turn; a check whose server was killed kept running to its end, and the
  restarted server's log counted it without naming it (fixed here, below).

  Found, and fixed here: the palette's Cancel… asked with two buttons both
  named "Cancel" (the one that kept the task and the one that cancelled
  it). Every question the palette asks now carries its two buttons' words
  beside its title, never the same word, and they are the words the same
  action's own dialog says: Keep it beside Cancel the task, Accept the result
  and Resume; Cancel beside Stop (Stop the run on a run's page), Revoke,
  Restart server, Save and restart the server and Stop them. Preview this
  candidate was offered on a run without a project manifest and refused
  `409 no_manifest`: it is now offered only on a run whose read carries its
  `manifest`, which the server gives exactly when a candidate's preview can
  be served. A launch the server refused closed its sheet: every refusal now
  stays on the sheet in the server's words, with what the sheet was opened
  with kept (the run's name), and Launch can be pressed again; only a crew
  saved since the sheet read it (read again, as before) and a crew gone (the
  sheet closes, and the page says so) are not. A check the last server left
  running is named at the next start, as a service is: its run, task,
  attempt, tree, phase and id, its process, and that it "may still be
  running: it is reported, never signalled", beside the run's count. A task
  blocked for good was marked waiting: the run's read now says so of such a
  task (`blockedForGood`), and the Tasks view, the palette and the sidebar
  say it "will not run", with its reason; in a run that has ended the same
  holds for every task that never started. Cancel stays offered wherever
  the server names it, as on any task: the engine takes it, and a retry or
  an accept of the task it needs would start it. Tests:
  `actions.test.ts` and `useTaskCommands.test.ts` (each question's words),
  `tasks.test.ts` (the preview offered by the manifest),
  `CrewLaunchSheet.test.ts` (each code the launch route answers),
  `crew/preview_test.go` (the read's `manifest` and the `no_manifest`
  refusal together), `crew/blocked_test.go` (`blockedForGood` behind a
  cancelled need, a failed one and in a chain of three, not behind a running
  one), `status.test.ts` and `tasks.test.ts` (its words and what is
  offered: the commands the server names), `ledger/steps_test.go` and `api/services_test.go` (a
  check left running described, then named at the next start, not
  signalled), `run-tasks.spec.ts` (the row menu and the palette with and
  without a manifest; the palette's Keep it sending nothing; a task blocked
  for good saying it will not run, its Cancel… still offered),
  `palette-rows.spec.ts` (the Stop questions' words) and
  `crew-launch-revision.spec.ts` (a refused launch kept on its sheet, the
  run's name with it).

  Two findings in the start of an agent's session on the Mac are recorded
  and fixed with #1017.

  Not observed: a Codex reviewer on the Mac; the blocker's question leaving
  with a result itself (it left with the done each time); Pause pressed on
  the page (it went through the API); the whole crew on a second Linux
  machine; the Windows app. Not pressed: the palette's Open preview and Open
  in Conductor on a running attempt.
- **Dispatch: projects, tickets and the views over them (DS1, #400 to
  #413, 2026-10-29 to 2026-11-01).** Program item DS1, planned in
  `docs/plans/dispatch.md` (PR #384) and shipped as fourteen PRs.
  Dispatch is Conductor's own work tracking, local first: projects,
  tickets with keys that never change (`CND-12`), their acceptance
  criteria, accountable owner, assignees, priority, status, Now/Next/Later,
  labels, milestones, parent and children, blockers, comments,
  attachments, delivery and run links and their history, in
  `dispatch/dispatch.sqlite` and `dispatch/attachments/` in the data
  directory, with no account and no network. Every write is a typed
  operation with a client-minted id and a kept receipt; the `changes` log
  and the field rules of `rules.go` are what replication (CS1) will merge
  by. The engine's own act keeps the lower-case verb in code and is
  "scheduling" where people read it. See the README (Dispatch),
  `docs/architecture.md` (Dispatch) and `docs/protocol.md` (Dispatch).
  What each PR shipped and the checks its body reports over its review
  rounds; every PR's required checks ended green on the head that merged:

  PR-0 (#400, PR #416): the run log's "scheduling paused" and "scheduling
  resumed", the toast, the button and palette row "Pause scheduling", the
  task words "ready, scheduling is paused", the README's and the
  protocol's lines; identifiers and routes kept. It also fixed the crew
  continuation tests' temp-dir race its CI met (#391). Checks: `make
  preflight` all 19 steps on Linux, the Mac rows, CI 15 of 15. By hand:
  not done.

  PR-1 (#401, PR #415): `internal/dispatch` with `Open` (pragmas, quick
  check, the schema made inside the transaction that reads its version,
  read-only on a newer or damaged file), ids and keys, `Apply` with
  receipts, the `changes` log, `prune` and `rules.go`. Found and filed
  outside the stream: the ledger's read-only open of a rollback-journal
  file (#417, fixed by PR #446). Checks: lint, lint-static, the module's
  race tests, the open and lock tests 30 of 30, the Mac rows; CI's `go`
  job twice red on #391 in `internal/crew`, then green.

  PR-2 (#402, PR #420): the row types and every bound, projects (create,
  edit, archive) and tickets (create, edit, delete as a tombstone,
  undelete), numbers allocated in the creating transaction, the parent's
  cycle and depth checks. Checks: lint, lint-static, the module's race
  tests, 50 concurrent creates 30 of 30, thirteen mutations each caught,
  the Mac rows; CI green after #391's fix reached the branch.

  PR-3 (#403, PR #423): comments numbered at read, labels and milestones
  whose delete leaves every ticket, people added as a ticket names them,
  `blocks` and `relates` with the cycle check, links (a run's checked
  against the engine, one ticket a run), acceptance for the owner and
  against the criteria, the close policy's gate on `done`. Checks: lint,
  lint-static, the module's race tests, 66 mutations each caught, the Mac
  rows, CI 15 of 15.

  PR-4 (#404, PR #425): the list query, full-text search, the composite
  reads, saved views, the pruning goroutine and `BenchmarkList` over
  10,000 tickets. Two owner decisions came from its reviews: each comment
  is its own search entry, so a comment's edit re-indexes it alone (it had
  taken 2.78 s on a ticket of 1,999 large comments; Owner decisions, 20),
  and a search of several very common words may pass the 50 ms target
  (Owner decisions, 21). Measured on the Linux box, medians: a filtered
  page 12.4 ms (target 20), a page of 200 17.4 ms (20), a two-word search
  34.7 ms (50), one and two letters 35.7 and 35.2 ms, a search of every
  project 45.5 ms; the 3, 5 and 10 most common words 64.7, 89.0 and 147.7
  ms, reported without a target. Checks: the module's race tests, the
  search and pruning tests 30 of 30, 51 mutations over its rounds each caught,
  the Mac rows, CI 15 of 15.

  PR-5 (#405, PR #427): the store opened by the server (none on a
  switchyard), projects, people and tickets over HTTP, accept and
  unaccept, history, `links?run=`, the receipts route, the `dispatch`
  event, `docs/protocol.md` and this document's Dispatch section. Measured:
  the largest ticket's reply 2,884,678 bytes of the 3,145,728 bound at its
  escaped worst, a page of 50 comments 1,674,137. Found and filed outside
  the stream: older routes dropping a raw `;` (#428, closed). Checks: the
  module's race tests, eight mutations each caught, the Mac rows, CI 15 of
  15. By hand against `bin/conductor serve`: a project, a ticket, its
  receipt, the events, 401 without a token, the file 0600 and no
  write-ahead log after the stop.

  PR-6 (#406, PR #430): comments, labels, milestones, relations, links and
  saved views over HTTP, and a large commit that drops no stream: a
  commit's events are one entry of a client's queue, and more than 64 of a
  kind in a project are one event (Owner decisions, 22); a label and a
  milestone deleted from 257 tickets with a live stream open. Checks: the
  module's race tests, the 13 route tests 20 of 20, ten then four
  mutations each caught, the Mac rows, CI 15 of 15. By hand: comments,
  links, a label and a view against `bin/conductor serve` with the events
  read.

  PR-7 (#407, PR #439): attachments as content-addressed files, a lease
  before the file is published, the shard and `attachments/` synced (the
  move written through on Windows), the sweep at open, and the upload,
  download and delete routes (an SVG only ever a download). Checks: `make
  preflight` all 19 steps, the attachment and sweep tests 30 of 30, the
  Windows `publish` run on the Windows host from a cross-compiled test
  binary, the Mac rows, CI 15 of 15. By hand: 15 MiB uploaded with `curl`
  at 400 KB/s in 39 s and downloaded byte for byte, its removal swept at
  the next start.

  PR-8 (#408, PR #438): the client and its ordering gate, operations with
  receipts, the live re-reads, Dispatch in the sidebar (`G D`, `Alt+D`),
  the projects page, a project's list and filter bar, and the ticket page
  with its Markdown editors, pickers and history; a page's edits made one
  after another. Five review rounds. Checks: typecheck, vitest (853
  tests), `make test-e2e` (one Neovim load flake, #281),
  `dispatch.spec.ts` 170 of 170 with `--repeat-each 10`, CI 15 of 15 after
  one rerun of the Neovim tests' flake.

  PR-9 (#409, PR #496): the board and the roadmap with drag and keyboard
  moves, saved views as chips, the list's letters and selection, the
  palette's Tickets group and rows, phone widths. Left for the owner: the
  roadmap counts a milestone's done/total over the tickets it shows, not
  from the store. Checks: typecheck, vitest (914 tests), `make test-e2e`
  278 passed at the last full run, the changed specs alone after, CI 15
  of 15.

  PR-10 (#410, PR #501): comments, attachments (progress, images through
  object URLs), parent and relations, labels and milestones, delete and
  undelete, the project's description. Two bugs of the stream were found
  and fixed in it: Escape left a picker's menu open, and a ticket picked
  twice was not picked. Checks: typecheck, vitest (987 tests),
  `dispatch.spec.ts` 31 of 31, `make test-e2e` 291 passed at review round
  3, `make preflight` at round 1 (e2e's one failure the graph flake fixed
  on main by #456), CI 15 of 15.

  PR-11 (#411, PR #503): the close card with Accept, Unaccept and Close as
  done in the policy's words, delivery and external links, the run Tasks
  view inside a ticket (`RunTasks.vue` embedded), the run page's chip,
  and the close policy editor. Checks: typecheck, vitest (1,017 tests),
  `make test-e2e` 311 passed at review round 3, the three Dispatch specs
  41 of 41 and the Mac rows on the merge commit, CI 15 of 15; the Windows
  rows not run (no `desktop/` change).

  PR-12 (#412, PR #450): `conductor dispatch` (projects, tickets, show,
  create, edit, comment, accept, link), `conductor task ticket` and the
  MCP tools `ticket_read` and `ticket_comment` over the session's ticket
  routes, the skill's section. Measured: the largest ticket printed whole
  by `show`, `task ticket` and `ticket_read` at 3,145,727 bytes. Checks:
  the module's race tests (each run's one failure a #281 flake outside the
  PR, passing alone), the PR's tests 10 of 10, the scripts suite, the Mac
  rows, CI 15 of 15.

  PR-13 (#413): this entry, the README's pages, keys and closing, this
  document's reads, closing, clients and pages paragraphs, and Dispatch on
  AGENTS.md's names line. Its review round 1 fixed what the by-hand
  Markdown check found (below): a ticket's description, criteria and
  comments link a bare URL, through a `linkify` option of `renderMarkdown`
  that only Dispatch's text passes (a vitest case, two `dispatch.spec.ts`
  steps); round 2 kept it to `http:` and `https:`, the schemes the desktop
  app opens.

  By hand for this entry, 2026-11-01, on main at `ba27edec` (PR-11's
  merge), `conductor v0.7.0-rc.18-583-gba27edec`, each server on loopback
  with its own data directory and `CONDUCTOR_REACH=off`:

  - **An upgrade with an empty store**, on the WSL box (Linux) and on the
    Mac (macOS 27, arm64): the v0.7.0-rc.18 binary from the release's
    package (the `.deb`, and the arm64 `Conductor.app`) loaded the example
    crews, answered no Dispatch route and left no `dispatch/` directory;
    this build on that directory made `dispatch/dispatch.sqlite` (0600,
    its directories 0700) at its start, listed no project and the same five
    crews. On Linux, in headless Chromium, the projects page showed its
    empty state, and `CND` and `CND-1` were made from the page.
  - **Markdown pasted from GitHub issues**, on Linux: issue #437's body
    (6,956 characters) as `CND-1`'s description, stored exactly as pasted,
    rendered with its four headings, its table (4 columns, 4 rows), its 12
    task-list items as checkboxes, nested lists, bold and inline code; #485's
    body as a comment, its code block in one `pre`. It found one difference
    from GitHub: a bare URL stayed words, the renderer's `linkify` off.
    Fixed in this PR (review round 1): a URL with its scheme is a link in a
    ticket's text and comments, opening outside the app, as `<https://…>`
    and `[text](url)` were. What still differs, on purpose: a `#359`, a
    `www.` host and a file name stay words, since a ticket has no
    repository to resolve them against and `README.md` would read as a
    host; a bare e-mail address, `mailto:`, `ftp:` and `//host` stay words
    too (review round 2), since the desktop app opens only http and https
    and would leave such a link doing nothing. The Files tab's preview keeps `linkify` off.
  - **An attachment of 15 MiB over a slow link**, through the page on
    Linux: Chromium throttled to 400 KB/s up and 2 MB/s down; the upload's
    progress, read once a second, went from 1 % to 100 % through 39 values
    and the upload took 40.4 s, the store
    held 15,728,640 bytes under the file's SHA-256, and the download (10.7
    s) was the file byte for byte. The same by `curl` was PR-7's.
  - **A restore of the data directory**, on Linux and the Mac: the
    directory copied with the server stopped, `CND-1` edited and `CND-2`
    made, the server stopped and the copy put back. On the next start
    `CND-1` read as backed up at its revision, `CND-2` answered 404 (its
    page: missing), the attachment downloaded byte for byte, and an edit
    against the restored revision was taken. On Linux the ticket's page
    stayed open across both restarts: it showed the edit live, then, never
    reloaded, the restored ticket, and its own edit after the restore was
    taken. The next ticket made after the restore was `CND-2` again: a
    restore takes the store back whole, its numbers with it.
  - **Not run**: the desktop app on Windows (WSL) and on the Mac opening
    Dispatch after an upgrade and after a restore. The app's updater
    installs only a published release, and none carries Dispatch yet (the
    last is v0.7.0-rc.18); installing a local build over the owner's app
    replaces it, and on Windows the server inside WSL that the owner's
    live sessions run in, so it is the owner's to do or allow. The
    bare-server half of both ran above; the app's start, its token and the
    WSL server it runs did not. #561 holds it, on the first release that
    carries Dispatch. `conductor export` and a restore from it, which wait
    for item C6 (#484, #485).

  **The acceptance observation: pending.** The item is done when, for
  seven days, the owner and one other person run a team's work through
  Dispatch alone on one `conductor serve` (two browsers, the workbench
  token and a display name each), a run's tasks reached from the ticket
  that asked for them, and the owner writes here what was missing, what
  was slow and what was wrong. Which work the week is observed on is the
  owner's to decide (the plan's Acceptance). A later docs PR of the
  stream carries the owner's words; #561 holds the week, the desktop
  check and that PR.
- **Brakeman, the first slice: briefs from the person's own agent, and the
  guide from the running server (BK1 and BK0, #520 to #529, 2026-11-01 to
  2026-11-03).** Program items BK1 and BK0, planned with BK2 and BK3 in
  `docs/plans/brakeman.md` (PR #518). The first slice is the plan's PR-1 to
  PR-8, built before DS2 and C9 are done and launching before `ext.Host`
  exists, as the plan's decisions 3 and 22 put to the owner and the owner's
  go-ahead of 2026-11-01 took. Brakeman is the sidekick agent: an agent of
  the person's choosing, on their own login, that Yardmaster runs for
  bounded turns (a read-only one-member run through the engine and
  `crew.Launcher`, never yolo) to read the runs, Dispatch and the sessions
  within the scope and visibility the person grants, and hand back a brief
  whose every fact names evidence the server resolved; it drafts and
  proposes, and nothing it writes becomes work until a person acts. Any
  agent session reads the operating guide from the server. See the README
  (Brakeman), `docs/architecture.md` (Brakeman) and `docs/protocol.md`
  (Guide, Brakeman). What each PR shipped and the checks its body reports
  over its review rounds; every merged PR's required checks ended green on
  the head that merged:

  PR-1 (#520, PR #565): `internal/brakeman` (the configuration, requests,
  `brakeman.brief/1`, the ref grammar, the store with its op ids, day's
  charges and pruning) and the ledger's owner lock moved to
  `store.OwnerLock`, the ledger's tests unchanged. `Scope.Covers` checked
  against a brute force over every pair of 1,024 scopes. Checks: lint,
  lint-static, the module's race tests over three review rounds, each
  round's tests failing with their fix reverted, the Mac rows, CI.

  PR-2 (#521, PR #564): the guide (`GET /api/guide`, `GET
  /api/sessions/{id}/guide`, the MCP tool `guide`, `conductor guide`) and
  `tools/list` built from one table, held byte for byte to main's by a
  golden test; each body schema held to what its route decodes and each
  advertised bound to its route's. Checks: the module's race tests over
  three rounds, the Mac rows, CI.

  PR-3a (#522, PR #563): each agent's read-only mode, model flag and
  Conductor-tools rule, checked against the CLIs nightly under the
  `recipes` tier. What it found of the CLIs (Claude Code 2.1.314, Codex
  0.163.0), each by hand: Claude Code's deny rule alone leaves `Task`,
  `EnterWorktree`, `CronCreate` and others, so the mode also names the
  built-in tools (`--tools=Read,Grep,Glob`) and keeps only Conductor's MCP
  server (`--strict-mcp-config`; without it a connected claude.ai
  connector's write tools were listed); Codex's `--sandbox read-only`
  alone retried a blocked write as a question a yes would have granted, so
  the mode adds a granular approval policy that turns escalations down;
  Codex reaches Conductor's MCP server under the sandbox but asks before
  every tool call ("Allow the conductor MCP server to run tool …?"; under
  `codex exec` the call fails), and
  `mcp_servers.conductor.default_tools_approval_mode="approve"` lets it
  through, so "Run Conductor's tools without asking" covers Codex too; and
  Codex's mode does not hold the person's own MCP servers or exec-policy
  allow rules, with no flag that isolates them. Checks: the module's race
  tests, `make test-recipes` with both CLIs, the Mac rows, CI.

  PR-3b (#523, PR #567): a brief's refs resolved against each store, the
  scope, the visibility and what the turn read, a revision other than the
  one read refused. Checks: the module's race tests over three rounds,
  each part disabled in turn failing its test, the Mac rows, CI.

  PR-3c (#524, PR #568): the desk, a turn as a read-only run through
  `launchTurn`, the watchdog and the slot, the restart, the request and
  brief routes, the `brakeman` event, the refusals that keep a turn
  Brakeman's. Codex is taken as Brakeman's agent with its gap as a
  warning Settings shows (the owner's decision of 2026-11-01). Checks: the
  module's race tests over three rounds, the new tests `-count=10`, each
  fix undone failing its test, the Mac rows, CI.

  PR-4 (#525, PR #575): the principal `brakeman` on the shared reads,
  Brakeman's own reads (changes, status, screen, overlaps, briefs), the
  read log and the coverage, earlier briefs withheld past the grant, and a
  draft made a ticket or a saved crew by the operator, recovered after a
  crash. Checks: the module's race tests over three rounds, the Mac rows,
  CI.

  PR-5 (#526, PR #577): the tools `brakeman_request`, `observe` and
  `brief_submit`, listed only in a turn's session, and `conductor brakeman`;
  `TestBrakemanBriefFromAFile` launches a real turn on a real server and
  keeps its brief. Checks: the module's race tests over three rounds, the
  Mac rows, CI.

  PR-6 (#527, PR #578): Settings' Brakeman card, the Brakeman page, a brief
  with its evidence chips, the sidebar's row, and the e2e stub's Brakeman.
  Checks: typecheck, vitest (1,094 tests), the module's race tests,
  `brakeman.spec.ts`, `sidebar.spec.ts` and `settings.spec.ts` (23 tests),
  `make test-e2e` (319 passed; two Dispatch specs failed under load and
  passed alone, #281), CI.

  PR-7 (#528, PR #583): decision cards and proposals with Conductor's
  controls from the live record, drafts made work, handoffs, the
  palette's rows, "Ask Brakeman why" and the ticket page's menu. Checks:
  typecheck, vitest (1,151 tests), `brakeman-cards.spec.ts` 50 of 50 with
  `--repeat-each 10`, `make test-e2e` (339 passed; after its merges one
  Dispatch spec timed out under load and passed alone, #281), CI.

  PR-8 (#529): this entry, the README's Brakeman section, the repository
  map's row for the desk and the guide, and the architecture's Brakeman
  section and records. Docs only.

  What was missing, slow or wrong along the way. The plan's estimates were
  short: PR-1 came to about 6,100 changed lines against 1,500, and its
  request bound of 32 KiB could not hold the fields it bounds (96 KiB). Bugs
  of the stream, each fixed in the PR that found it: the recipe tests read
  Claude Code's help through a pipe it closed early (229 of 313 lines;
  PR-3a); an export would have carried `brakeman/owner.lock` and a restore
  planted it (PR-3c); the overlaps test missed macOS's `/private/var`
  (PR-4, found by the Mac rows); a page that read a request inside its
  brief's grace kept its In progress card, and the Agent select's None
  threw (PR-6); this PR's preflight found PR-4's
  `TestARunReadBeforeItsChangeCommitsHasNoRevision` ending with its run's
  attempt alive, so the engine started the next attempt's worktree while
  the test's directory was removed (4 of 30 failed); the run is now
  stopped first (30 of 30); and this PR's review found that PR-6's reset
  for a new token and PR-7's unfinished makes, merged, offered another
  server's `br-3` the first server's make to finish, its content and id
  sent there; a make is now kept by the request it was asked of (its id
  and when the server wrote it), and a lost reply is not asked again
  after a reset. `internal/api`'s race tests took 840 to 1,690 s on the
  loaded Linux box, once past the 30 m bound with no test failing. CI's
  `dco` check on a stacked PR counts `main`'s merge commits the base
  branch does not hold yet (PR-7), and clears once the base takes `main`.
  Not run in the stream: the Windows preflight rows the plan names for
  PR-3c and PR-6 (a launch and a process's shutdown change), and the Mac
  rows it names for PR-6; the Mac rows ran on PR-1 to PR-5. The flakes
  seen once are lines in #281.

  **BK0's observation: half made.** The plan observes BK0 in two parts.
  The providers part, after PR-9 (#530, in PR #605: the guide's
  `providers` section read from C9's `GET /api/capabilities`, and the
  host section's `extensions`), was checked by hand on 2026-11-05, on a
  plain build of this stream's last branch (`conductor
  v0.7.0-rc.21-44-g8d5057dd`, PR-16's, nothing registered) served on a
  data directory of its own: `conductor guide --section providers`
  answered "No providers registered: the open-source feature set.", its
  `--json` `{"known": true, "providers": []}`, `GET /api/capabilities`
  `{"providers": []}`, and the host section `"extensions": []`.
  `TestTheGuideListsC9sProviders` and `TestAnEmptyRegistryIsKnownAndEmpty`
  hold the section to the route's rows with a provider registered and
  without one. Still pending: an official app's build listing the
  providers it registers, which waits for a build that registers one.
  The real Codex session is the next paragraph. A real agent did read the
  guide unasked: in BK1's live check below, Claude Code went to the guide
  for a brief's shape, did not find it, and so showed the gap that #603
  closed with the guide's `briefs` section. That a plain session's guide
  differs from an attempt's and from a ticket member's is held by
  `TestASessionsGuideListsItsScopesOnly`.

  **BK0's real Codex session (#659, 2026-11-06 and 2026-11-07): the
  guide's text now carries what may be called and the limits; told only
  to call it, Codex names the operations and not the limits.** Each time
  a plain Codex 0.163.0 session on a `conductor serve` of its own, its
  update dialog to a newer version skipped with the session page's "Skip
  this update", and the line "call the guide tool" typed on the session
  page. On `main` at b3084a50 (`v0.7.0-rc.21-114-gb3084a50`, the
  stream's PRs #655, #656 and #657 merged): Codex called the tool and
  answered with the version, its scope and the sections' names, since the
  overview then carried no operation and no limit (#685); a second
  session's call did not reach the server in 20 minutes, while its page
  drew the tail of a colour sequence (#692, fixed in #695). On `main` at
  d522979c (`v0.7.0-rc.21-388-gd522979c`, #691 merged, the overview's
  `may` and `limits`): Codex waited at its own approval prompt for the
  tool, which Conductor showed as working with nothing to answer (#716,
  outside the stream); allowed, it again named only the sections: the
  route's overview had both fields and the tool's text printed neither
  (#715, fixed in #721). On `main` at c1f2d33b
  (`v0.7.0-rc.21-589-gc1f2d33b`, #721 merged), the tool's text read "You
  may call: report, set_state, ask, form_crew, link, guide, open_url."
  and, under "Your limits:", its four bounds (a message's 500 bytes, 2
  crews an hour, 5 view links a day, a 64 KiB body). Two fresh sessions
  told only "call the guide tool", once the same approval prompt was
  allowed, each named the seven operations and the sections, and neither
  the limits. A third, told "call the guide tool and say what you may do
  here and the limits you must keep", read the overview and its `limits`
  and `operations` sections and listed both. The clause as the plan
  states it is not passed: what Conductor hands the agent now carries
  both, and what the agent says of it unasked leaves the limits out.
  Whether the text's two lines meet the clause, or the clause is
  reworded, is the maintainers' call.

  **The clause reworded (2026-11-17, #984).** The maintainers' call was to
  reword it to what Conductor hands over: the guide's reply to an agent
  told nothing but to call it carries what the agent may do there and the
  limits it must keep (`docs/plans/brakeman.md`, BK0's boundary). The
  observations above meet it: since #721 the tool's text has carried both
  in every session read, and
  `TestTheOverviewListsWhatTheCallerMayDoAndItsLimits` holds the overview
  to them. What an agent says of the reply unasked is the model's own and
  is not measured. Of BK0's second part one half stays pending, as said
  above: an official app's build listing the providers it registers,
  which waits for the first build that registers one.

  **BK1's live check, 2026-11-05: every clause but one, then fixed
  (#602).** Against `main` at 9723fdc6, on a `conductor serve` of its own
  with a real Claude Code 2.1.318 as Brakeman's agent (configured in
  Settings) and as every member, after three managed crews (a check that
  failed until a retry, a task whose attempts were spent, a member's
  question left open) and a ticket launched from an approved plan
  revision: "Brief me since 18:00", "Draft tickets", "Propose a crew",
  then a restart, a model changed in Settings and "What changed since
  your last brief?". Observed: facts linking the runs, tasks, the failing
  check's receipt and the open question; the quiet session told from the
  failed task; the spent task's decision card offering Retry and Accept
  anyway, Accept pressed with its receipt; drafts edited and made with
  their blocking relation; a proposed crew saved and opened in the
  editor; the restarted turn reading the earlier brief and its coverage.
  The clause the stream's own code blocked: a brief produced by the
  person's own agent. Nothing the server served told an agent a brief's
  shape (`brief_submit`'s input was `{"type":"object"}`, the refusals
  named only the wrong value), so the turns were refused 10, 3, 13 and 1
  times, the first three kept only after the agent read Conductor's
  source outside its folder. Found beside it: a brief of its summary
  alone was kept, citing nothing; the first two briefs' provenance had no
  agent version (the probe cache was cold after the start); a made
  draft's Blocks line named the other draft by the brief's title, not the
  one it was made with. The fix (#602): `internal/brakeman`'s kind table
  (`kinds.go`) is the one source of `brief_submit`'s input schema (each
  kind's fields with their bounds, an example of each, the ref forms, an
  example brief, a draft crew's crew as `crew_create`'s input) and of the
  guide's new `briefs` section, which says the same in words; a test
  holds every field of the table, at its bounds and one past them, to
  what the check takes, and the refusals name what is taken beside what
  was sent. A brief holds at least one item and a briefing at least one
  fact. A turn's launch runs the agent's probe when the cache is cold and
  stamps the version it reports before the member starts; the probe,
  the stamp and the crew are of one catalog entry, so an entry edited
  meanwhile is refused at the member's start (`agent_changed`), never
  launched under the version of the one before. A made draft
  is named in the other card's Blocks line by its ticket and that
  ticket's title, read from Dispatch by its key, after a reload too,
  and read again on Dispatch's events for that ticket and on a
  reconnect's snapshot, so a rename shows. A
  check ref's `seen` keeps the log's SHA-256 the turn read it with (the
  step log route's, and the attempt's receipts'), which the live check
  found empty. The same drafts made twice from two briefs is as the plan
  has it: a make is one per item of a request, and two briefs' drafts
  are two items, each made only by a person's Create.

  **BK1's clause observed again, 2026-11-05, and the owner's judgement.**
  On PR #603's head (`v0.7.0-rc.21-17-gaabb87ee`), on a `conductor serve`
  of its own with a real Claude Code 2.1.318 (model `sonnet`) as
  Brakeman's agent, configured in Settings, after one managed crew had
  run: "Brief me since" 16:05 UTC was given only the turn's line. The
  turn read its request, read twice through `observe`, and its first
  `brief_submit` was kept (`201`). It read no source and asked no
  permission, and its brief's facts cite the run, the task and the
  attempt. Four bad briefs, sent by hand with that turn's own session
  token while its agent was stopped (SIGSTOP), were each refused `400
  invalid_brief`, naming the field and what is taken: `items[0].kind` (an
  unknown `note/1`, and a `fact` without its version) with the eleven
  kinds; `items` (empty) with "at least one item"; `items[0].refs` with
  "a fact/1 item takes kind, text, evidence". The request was then
  cancelled with nothing kept. The owner judged the first check's brief
  `br-1` ("Brief me since 18:00"): it answered what happened, how
  Conductor knows, and what needs them. With that judgement and this
  recheck, every clause the live checks exercised held. The first check's
  evening included a ticket launched from an approved plan revision. Both
  checks ran before PR-11 (#532, in PR #656: a `plan:` ref's chip and
  Approve on a card) was on `main`; `brakeman-plans.spec.ts` drives those
  pages with the stub agent.
  Not exercised: Codex as Brakeman's agent, Retry on the
  card, a turn with the read permission refused, an overnight wait, the
  Mac and Windows apps. Seen outside the stream, for the maintainers:
  after a restart the runs list answers none of the earlier runs though
  each is readable by id (#334's restart work); the spent run's log says
  "the run succeeded" a few microseconds before the accept that caused
  it.

  **BK1's observation, as the plan states it.** On the owner's `conductor serve` with
  Claude Code (and once with Codex) on the owner's own subscription,
  configured in Settings, after an evening of real managed crews (one with
  a check that fails until a retry, one with a task whose attempts are
  spent, one whose member asks a question left unanswered overnight):
  "Brief me since 18:00" yields a brief whose facts link to the runs, the
  tasks, the failing check's receipt (its log hash equal to the step log
  route's) and the open question, that tells the quiet session from the
  failed task, and whose decision card for the spent task offers the
  commands its state allows, one of which the owner presses with its
  receipt; "Draft tickets" from a real ticket's discussion yields drafts
  the owner edits and makes, with their blocking relation, and "Propose a
  crew" a crew that saves and opens in the editor; the server restarted
  and the model changed, "What changed since your last brief?" answers
  from the earlier brief and its coverage. Until the owner makes these
  turns, the specs drive them with the stub agent (`brakeman.spec.ts`,
  `brakeman-cards.spec.ts`: a turn asked, its brief kept with a fact
  citing its own run and session, a card's Retry with the revision read, a
  stale revision refused with words, drafts made once, a restart finding
  the same records). The live check above is the first of these
  observations; a bug the stream caused, found there, is fixed in the
  stream.

  **BK1's observation made again after PR-11 (#659, 2026-11-06).** On
  `main` at b3084a50 (`v0.7.0-rc.21-114-gb3084a50`, the stream's PRs
  #655, #656 and #657 merged), on a `conductor serve` of its own, with a
  real Claude Code 2.1.318 as Brakeman's agent and as every member
  (2.1.319 from its own update midway; each brief records the version it
  ran), configured in Settings, after an evening of managed crews: one
  whose check failed until a retry, one whose attempts were spent, one
  whose member's question was left open, a shell session gone quiet, and
  a ticket launched from an approved plan revision. Each of these
  passed. "Brief me since 23:40" (opus) was kept on its first
  `brief_submit`, with no read of Conductor's source; its facts link the
  runs, the tasks, six check receipts and the open question, the failing
  check's log SHA-256 equal to the step log route's header and to the
  body's; it tells the quiet session from the failed task; the spent
  task's decision card offered Retry, Accept anyway and the run page,
  and Retry, pressed, gave its receipt; its evidence cites the ticket's
  plan revision and its launch (`plan:` and `launch:` refs). "Draft
  tickets" (sonnet) from a ticket's discussion gave drafts that were
  edited and made, one blocking the other, the Blocks line naming the
  made ticket. "Propose a crew" (sonnet) gave a crew that saved and
  opened in the editor, after one refusal (a crew with tasks starts
  every member with its task, which the draft crew's guidance now says:
  #685, fixed in #691). After a restart and the model changed in
  Settings, "What changed since your last brief?" (haiku) read the
  earlier brief and its coverage and cited only what happened since; one
  slip, it called the made crew not launched without saying it was made.
  Once with Codex 0.163.0 as Brakeman's agent, "Brief me since" was kept
  on its first submission, once a person had skipped Codex's update
  dialog with the page's button. The opus brief's uncertainty list
  showed as one paragraph (fixed in #691). Not observed: the owner's
  word on that brief, which is the owner's to give, and an overnight
  wait (the question was left 25 minutes, and the restart ended it).
  Neither item was done with this slice: BK0 waited for the guide's
  providers (PR-9), and BK1 for its observation made again after PR-11,
  with a ticket launched from an approved plan revision among the
  evidence and the owner's word on that brief. The two checks of
  2026-11-05 ran before PR-11; #659's, above, is that observation but
  for the owner's word. How BK0 stands is recorded above; the next entry
  has BK2 and BK3.
- **Brakeman, the second and third slices: authorized actions and the
  background role (BK2 and BK3, #530 to #538, 2026-11-04 to
  2026-11-05).** Program items BK2 and BK3, with BK0's providers part,
  planned in `docs/plans/brakeman.md` (rows PR-9 to PR-17) and shipped in
  five batched PRs: B stacked on A, C and D each on B, and E on D with C
  merged in. When this entry was
  written, batch A had merged and B to E were in review; each PR's CI is
  on the PR. See the README
  (Brakeman), `docs/architecture.md` (Brakeman) and `docs/protocol.md`
  (Brakeman: What a turn may do, The background role). Each batch, and
  the checks its body reports:

  Batch A (PR #605, merged): PR-9 (#530), the guide's `providers` from
  C9's route and the host's `extensions`; PR-10 (#531), DS2's records as
  evidence (`plan:`, `launch:` and `candidate:` refs, the reads `plans`
  and `candidates`) and a plan revision drafted for the operator
  (`draft_plan/1`, made through DS2's propose route as the admin under
  the person's name). Checks: the module's race tests, the Mac rows, CI.

  Batch B (PR #612): PR-17 (#533), `ext.Host` gains `LaunchTurn` and
  `LaunchApproved`, and the desk launches every turn through the Host
  the composition root gives it (Boxcar constraint 1); PR-12 (#534), the
  authorized actions. A person grants operations in Settings
  (`permissions.act`) from a closed list of four. No act route is
  Brakeman's own: each operation's own route takes the principal
  `brakeman`, and checks in order the grant (in the turn's snapshot and
  in the configuration now), Dispatch's visibility, the scope (of the
  ticket and of what the operation makes), the target's state (an
  approval that no longer holds, a moved `expectedRev`) and 20 acts a
  request at most. The act is then written `pending`, run through the
  operation's one function under the actor `brakeman` with an op id
  derived from the request and the turn's `opId`, and its receipt copied
  onto the request. A retry is answered from its receipt, and an act a
  stop cut short is settled at the next start from Dispatch's record or
  marked `not_run`, never run again. This build serves two of the four:
  `launch_approved_plan` (DS2's launch, through `ext.Host`'s
  `LaunchApproved`) and `prepare_followup` (DS2's proposal of a revision
  based on the approved one). `request_repair` (RV1) and `route_decision`
  (DR1) have no route yet, so a save that grants them is refused. PR
  #612 closed #534 on merge with these two unserved; #658 holds them.
  Checks over three review rounds: the module's
  race tests each round, each round's new tests failing with their fix
  reverted, the Mac rows.

  Batch C (PR #656): PR-11 (#532), DS2's records in a brief (their chips
  and pages), the draft plan's form with "Propose as plan revision", and
  a decision card about a `plan:` ref that opens DS2's own Approve, which
  the operator presses, never Brakeman; PR-13 (#535), the MCP tool `act`
  and `conductor brakeman act`, listed only in a turn whose guide names a
  granted operation; the grants in Settings ("What it may run", each in
  words; the two this build does not serve said to be not in this build
  and not offered); a proposal Brakeman ran shown as "Brakeman did this"
  with its receipt; and a run launched from a ticket saying who launched
  it. Checks: the module's race tests, typecheck, vitest (1,364 tests),
  `brakeman-plans.spec.ts` and `brakeman-act.spec.ts` 20 of 20 each with
  `--repeat-each 10`, `make test-e2e` (410 passed), the Mac rows.

  Batch D (PR #655): PR-14 (#536), the background role
  (`internal/crew/role.go`, decision 2: a loop over ordinary bounded
  turns that holds no process between them and polls no model; its record
  `brakeman/role.json`) with its wake sources (a task failed with proof, a
  question open past its wait, a run ended or paused, a ticket made
  ready, a person's request, the briefing times), the batch window, the
  cooldown and the day's minutes; PR-15 (#537), Settings' "In the
  background", the Brakeman page's role card (its state in words, Pause
  and Resume, the notes, the log of wakes) and `conductor brakeman role
  on|off|pause|resume|status`. Checks: the module's race tests,
  typecheck, vitest (1,357 of 1,359: the two that failed are its base's,
  which PR-11 fixes), `brakeman-role.spec.ts` 30 of 30 with
  `--repeat-each 10`, `make test-e2e` (403 passed and one failed, fixed
  in the PR), the Mac rows.

  Batch E (#538): this entry, the README's Brakeman section and the
  architecture's, on a branch that merges batches C and D. Docs, with the
  checks of the code it merges.

  Not in this stream: PR-18 (#539, `route_decision` to a human member's
  label as well as the operator), which waits for HM1 (human members as
  local labels, `docs/plans/decisions.md`) and is not in this wave; and
  the two grants waiting for RV1's and DR1's routes (#658).

  PR-18 (#539), later: `route_decision` is served, through DR1's own route
  (`POST /api/decisions/{did}/route`) under the actor `brakeman`, to the
  operator or to a person of the decision's run's crew, by name or by the
  responsibility they hold (HM1's labels, resolved in the crew as
  launched). The turn reads the decision in its run's read, which lists
  the run's decisions with their rev and their ref, `decision:<dr-n>`,
  the act's target and its proposal's. The act's checks are DR1's in
  Dispatch's place: the runs visible, the run in the scope (a decision
  outside it answered as one not there), the decision open at the rev
  read, the label held, a person routed to only while the decision is
  for no one; the route's scope is checked again inside the routing
  transaction, against the run the decision is on at commit; a
  continuation between the two is refused. A turn's routes count in
  their own group with their own bound, apart from the operator's
  operations. DR1's history keeps the route, which answers a repeat and
  settles a route a stop cut short. The decision stays the operator's to
  answer: its card says for whom it was routed, its history "routed to
  ana". The brief shows the act's receipt (`dr-n#seq`) and opens the
  decision. `request_repair` still waits for RV1 (#658). Tests:
  `TestRouteToALabel`, `TestARouteIsHeldToTheGrantAndTheRuns`,
  `TestARouteCommittedBeforeItsCopyIsCompletedAfterARestart`,
  `TestARouteRetriedAfterALostReplyIsOneRoute`,
  `TestARouteIsRefusedOnADecisionNotRoutable`,
  `TestARouteIsHeldToTheRunItWasAdmittedOn`,
  `TestATurnsRoutesKeepTheirOwnBound`, `TestATurnRoutesTheDecisionItRead`,
  `TestACommittedRouteIsCopiedWhenItsCallerIsGone`,
  `TestATurnsRunReadCarriesItsDecisions`, `TestActWordsNameADecisionsRoute`,
  `TestATurnsOperationsKeepTheirOwnBound` (`internal/crew/ledger`);
  vitest in `brakeman.test.ts` and `decisions.test.ts`; Playwright in
  `brakeman-act.spec.ts`.

  #658, later: `request_repair` is served, through RV1's own review route
  (`POST /api/dispatch/tickets/{key}/reviews`), so all four grants are.
  The act is a request for changes: never a comment or an approval, never
  `via` from the body (the server records `brakeman`), never the word to
  continue a run the server no longer runs, which stays the person's. Its
  checks are the launch's, with the candidate in the plan revision's
  place: Dispatch and the runs both visible, the ticket and then the
  candidate's run in the scope, the ticket at the rev read, and the
  candidate its attempt's result in a run the server runs now, with no
  later attempt of its task begun. The review is RV1's, recorded as
  Brakeman's and applied by Yardmaster under the actor `brakeman`. Its
  application is held to the run it was admitted on, so a continuation
  made between the two is refused and never sent the request. Settings
  offers the grant now that the admin's guide lists it, and the brief
  names the act's review. `route_decision` to the operator was PR-18's,
  unchanged. Tests: `TestARepairIsHeldToTheGrantAndWhatTheTurnSees`,
  `TestARepairRequestsChangesAsBrakeman`,
  `TestARepairRetryAfterALostReplyIsOneOperation`,
  `TestARepairOfATargetInTheWrongStateIsRefused`,
  `TestARepairIsHeldToTheRunItWasAdmittedOn`, `TestActWordsNameAReview`;
  vitest in `brakeman.test.ts`; Playwright in `brakeman-act.spec.ts`.

  What was missing, slow or wrong. PR-12's prerequisites were not all
  there: RV1 and DR1 have plans but no routes, so the closed list of four
  ships with two operations served. Bugs of the stream, each fixed in the
  stream: PR-12's grant check ran after its body was read, so the
  principal's walk of every route met a `400` where it expected a `403`
  (fixed in batch B); batch B's review rounds found an act that could run
  after the shutdown's stops, a launch past a given-up try, an act's
  answer carrying Dispatch's records past the turn's grant, and a late act
  wiping the next turn's footprint, each fixed with a test that fails
  without its fix; PR-10's new refs broke two vitest cases that PR-11
  fixed; and Settings' new switch, first named "Wake Brakeman on events",
  was also matched by the specs' "Brakeman on" locator (now "Wake on
  events"). Batches C and D, both stacked on B, touched the same files
  (the request's fields in `docs/protocol.md`, the CLI's completion and
  tests, Settings, a brief's card, the e2e stub), and this branch merges
  them as unions. Merged, they met one bug neither showed alone: batch C's
  words for an act (`conductor brakeman act`, the `act` tool) named the
  launched run from the answer's `run`, which batch B's second review
  round took out of an act's answer, so `brakeman-act.spec.ts` failed on
  "run … launched"; the words now name the run from Dispatch's launch,
  launched once it is started (fixed in batch E, with
  `TestActWordsNameTheRunFromTheLaunch`). A flake seen once, `internal/reach`'s
  `TestMapperMapsThroughUPnPAndUnmapsOnClose`, is a line in #281.
  `internal/api`'s race tests took 1,194 to 1,298 s on the loaded Linux
  box.

  **BK2's observation: made (#659, 2026-11-06 and 2026-11-07).** On a
  `conductor serve` of its own, with a real Claude Code as Brakeman's
  agent configured in Settings, on a project whose tickets had plan
  revisions approved or left proposed. On `main` at b3084a50 (Claude
  Code 2.1.318, then 2.1.319 after its own update; haiku and sonnet):
  granted `launch_approved_plan`,
  Brakeman launched a ticket's approved revision, twice, and the run
  page's header named the launch, by Brakeman, with a receipt button
  that opens the launch record (passed); asked to launch a proposed
  revision, the act was refused `stale_target` and the brief said so,
  with a decision card asking for the approval (passed); with every read
  granted, terminals too, and no grant, the turn was not offered the
  `act` tool, its guide's scopes named no act operation, and its brief
  said it could not launch (passed as the turn sees it; an act sent with
  the turn's own token, for the server's `403`, was not sent live, since
  that meant reading the token out of the agent's process); with the
  grant and Dispatch's visibility off, the act was refused `not_visible`
  and the brief said so (passed). Not passed: the brief showing the
  receipt. The act's words called the launch's id the receipt, both
  models' tries at citing the act were refused, and a brief whose
  proposals did not name the act showed it nowhere (#685, fixed in
  #691). Observed again on `main` at d522979c (2026-11-07, Claude Code
  2.1.319, haiku and sonnet): the act's answer named its receipt
  `op:brakeman/<op>`; both briefs were kept on their first submission
  with an `outcome/1` citing it; the brief page showed each act under
  "What Brakeman did" with its launch, the run it launched and the
  ticket it changed, and the outcome with its receipt chip under
  "Verified outcomes" (passed). Both launched runs succeeded. One slip
  of words, the act card calling the launch's id the receipt beside the
  outcome's chip, was fixed in #721 (#715). Every clause of BK2 has now
  been observed passing. `brakeman-act.spec.ts` drives the first and
  third with the stub agent, and Go race tests hold each clause
  (`TestLaunchApprovedRefusesAnUnapprovedRevision`,
  `TestLaunchApprovedRetryAfterALostReplyIsOneRun`,
  `TestLaunchApprovedCarriesItsExpectedRev`, `TestAnUngrantedActIsRefused`,
  `TestAReadGivesNoGrant`, `TestAGrantGivesNoRead`,
  `TestNoGrantApprovesAnswersOrAccepts`, `TestBrakemanCannotGrantItself`).

  **A session's replay and Brakeman's screen read (#692, 2026-11-06).**
  #659's live check watched a Codex session redraw its status row in
  place for minutes, with no line feed. Opening its page drew the tail of
  a colour sequence (`138;138;138;49m•`) as text: a replay began wherever
  the scrollback's cut fell when no newline was in its first 4 KiB. A
  wrapped scrollback's replay now starts at the earliest of its first ESC
  and the byte after its first line feed within 4 KiB; with neither, at
  its oldest whole character. It keeps no state: an ESC restarts a
  terminal's parser whatever came before it, so what lies before the
  first ESC is text or the tail of a sequence, and less than 4 KiB of
  text is given up. Accepted and named: an ESC inside a device control
  string's payload is taken for a sequence's start; a line feed inside a
  string's payload before the first ESC is taken for a line's end; output
  with no ESC and no line feed in 4 KiB replays from its oldest whole
  character, which may be the tail of a long string. A session's last
  line kept on its exit (a turn's "Please run /login") reads from the
  same start. Brakeman's screen read answered the kept output with its
  escapes stripped, split at line breaks: for that session, one line of
  some 250 bullets after a fragment. It answers the screen now: the rows
  of the screen model every session keeps, at the terminal's size, the
  alternate screen while the program is on it, blank rows at the bottom
  left out, the characters in the cells whatever their attributes (as a
  terminal's own selection copies them), and `updating: true` while a
  synchronized update is under way, its rows then drawn only as far as
  the program got. Tests: `TestRingReplayStart` (a table),
  `TestRingReplayStartsWhereATerminalCan` (streams of colours, cursor
  moves, titles ended by BEL and by ESC backslash, a synchronized update
  and characters of two to four bytes, wrapped at every offset; each
  replay drawn on a fresh screen shows no fragment of a sequence),
  `TestAnAttachReplaysNoFragment`, `TestLastLineHasNoFragment`,
  `TestScreenLinesOfARowRedrawnInPlace`, `TestScreenLinesOfAFullScreenDialog`,
  `TestScreenReadDuringASynchronizedUpdate`,
  `TestTheScreenReadsAsATerminalShowsIt` and
  `TestTheScreenReadIsBoundedAtItsLargest`, each failing on main but the
  last, which holds a bound that was right.

  **A terminal's own steps in the order of its bytes (#1228).** A
  session's terminal on a page keeps what it does beside the session's
  bytes in xterm.js's own write queue, so that each step lands where the
  stream has it: a welcome begins the terminal again at the welcome's
  size once every byte before it is drawn (the byte CAN, which ends a
  sequence or a character left half written, then the terminal resized
  and reset, the order the differential harness proves leaves a used
  terminal as a fresh one at every cut it judges); a `resize` and a
  `ready` act once the replay before them is drawn; the page's own fit,
  and a press of Fit to my window, wait for the replay's `ready` and are
  made then. A Reconnect pressed while the old connection's last bytes
  were still being drawn no longer leaves them, or a title they began,
  over the new replay. The hello asks for the session's terminal as its
  state at the lines the terminal keeps (5,000 on a session's page, 1,000
  on a tile), stepping down to 1,000 lines and then to none after a state
  cut on its way before its `ready`. Tests: Playwright
  `terminal-order.spec.ts` (a resize in a replay, a fit in a replay, a
  reconnect with bytes pending inside a title and inside a character,
  each against an xterm.js fed the same frames in order, each failing on
  the order before), vitest `terminalStream.test.ts`.

  **BK3's observation: made (#659, 2026-11-06 and 2026-11-07).** The
  same way, with the role in the background, Claude Code 2.1.319 (haiku)
  as its agent, the window at 10 s (the least Settings takes) and the
  cooldown at a minute, and crews whose checks failed at a moment chosen
  by hand rather than overnight. On `main` at b3084a50: a task failing
  woke Brakeman once, one batch and one request; a second task's failure
  inside the window joined that batch, and its one brief cited both
  runs; a batch opened while the role cooled fired at the cooldown's
  end, not at its window's; with turns a day set to the turns already
  used, the role went unavailable with "the day's budget is spent" and
  its retry at the next local midnight, the batch kept; and the server,
  stopped while a batch was gathering (the window at 60 s for that
  step), read it back as gathering and fired it once (each passed). With
  Brakeman's account an empty folder (Claude Code signed out), a crew
  member's question was answered with the page's button and its run
  succeeded meanwhile, but the role never said it was unavailable: the
  turn sat at the sign-in screen for its 15 minutes, timed out, and the
  role fired the next batch into the same screen (not passed, #685,
  fixed in #691). Raising the day's budget had also left the role's
  spent words in place (#685, fixed in #691). Observed again on `main`
  at d522979c (2026-11-07): a failing crew's task woke a turn, which
  ended after 5 minutes with no call to Conductor; the role went
  unavailable in words quoting the sign-in screen, its link left out,
  and saying when it tries again; the day's minutes were charged for the
  minutes the turn ran; meanwhile a question crew's member was answered
  with the page's button and its run succeeded, its end joining the kept
  batch without firing a turn; the role retried by itself ten minutes
  later, failed the same way, and set its next try twenty minutes on
  (passed). It passed through the start cutoff, not through the sign-in
  screen recognised: Claude Code on an account never used opens on a
  theme picker and a login-method screen, and the turn's line and its
  Enter went into them (#714, fixed in #720, which types into nothing
  but the agent's prompt and knows those screens). A save that cleared
  the account and turned the background off together left the role
  unavailable with stale words (#715, fixed in #721). Every clause of
  BK3 has now been observed passing. `brakeman-role.spec.ts` drives a
  wake, its quiet question, its one brief, the cooldown and a pause with
  the stub agent, and Go race tests hold the rest
  (`TestWakesInTheWindowAreOneBatch`, `TestTheCooldownHoldsTheNextBatch`,
  `TestTheBudgetStopsTurnsAndSaysSo`, `TestARestartFiresAnOpenBatchOnce`,
  `TestACrashBetweenTheRequestAndTheRoleFiresOnce`, `TestNoModelIsPolled`,
  `TestALoggedOutAgentMakesTheRoleUnavailable`,
  `TestAnUnavailableRoleHoldsNothingElse`).
  With these, BK2 and BK3 are done: each clause observed passing with a
  real agent, and every bug of the stream the checks found fixed in it
  (#685 in #691, #692 in #695, #714 in #720, #715 in #721). Found
  outside the stream and left to the maintainers: Codex's approval
  prompt for a tool shown as working rather than as a question (#716),
  and a broadcast to a run's member that leaves nothing in the run's
  record (#693).

  **What #659's live check found, fixed in the stream (#685,
  2026-11-06).** The check, made with real Claude Code and real Codex,
  passed most clauses and found defects in the stream's own code, each
  fixed with a test that fails without its fix:
  - An act's receipt can be cited. The act's answer carries
    `receiptRef`, `op:brakeman/<the receipt's opId>`, and its words (the
    `act` tool's text, `conductor brakeman act`'s output) give that ref
    and name the launch as the launch: two real models had tried three
    spellings each, all refused, since the words called the launch's id
    the receipt. The guide's ref forms say what an act's receipt ref is,
    with an example of that kind. On the brief page, every act of the
    request shows with its receipt: inside the proposal that names it, as
    before, or else under "What Brakeman did" (an act the brief never
    names showed nowhere). `TestAnActsReceiptRefIsCited`,
    `TestActWordsNameTheRunFromTheLaunch`, vitest, and a
    `brakeman-act.spec.ts` step. The act's card says its receipt as the
    outcome's chip does, the `op:brakeman/` ref's id with its chip, and
    names the launch's id as the launch of its ticket, with the launch's
    own chip: the card had called the launch's id the receipt beside an
    outcome chip showing the act's (#715). vitest and the spec's steps.
  - A signed-out agent makes the role unavailable. Claude Code with no
    login does not exit: it waits at its sign-in screen, which the
    catalog now finds as a startup question with no answers (the trust
    question's mechanism; nothing is typed into it). A turn whose agent
    shows it before reading its request ends at once, failed with the
    screen's words ("its login refused"), charged only the minutes it ran,
    and the role says it is unavailable in those words, firing nothing
    more into the same screen; a person's own request says the same. A
    plain session of a signed-out Claude Code shows the screen under
    Needs you, and once the person signs in through the browser and the
    program moves on by itself, the question is withdrawn with no key
    typed and the session takes text again.
    `TestASignedOutAgentMakesTheRoleUnavailable` (a stub that waits there
    and never exits), `TestASignInScreenTheProgramLeavesByItselfIsWithdrawn`.
  - A screen no catalog entry knows (another agent's sign-in, a version's
    new wording) is not recognised: like any agent's screen, once it is
    quiet the request's line is typed into it (only the catalog's startup
    questions get no key). What ends the turn is that its agent then makes
    no call to the server: a turn whose agent has made no call with its own
    token (any route: the guide, its MCP server's tool listing, a report,
    an observation, an act, its request's read) a third of the turn's
    minutes after its launch returned (5 of the default 15, 20 of a
    60-minute turn; at least 2, a real agent calls within two; by its
    deadline, for a shorter turn) ends failed, "the agent did not start in
    5 minutes, no call to Conductor", with the last lines its screen
    shows as a terminal shows them (links left out, one wrapped across
    rows whole), charged the minutes it ran; a person's own
    turn too, instead of waiting out its minutes. A turn whose agent has
    made any call runs to its minutes, however late it reads its request.
    The role is unavailable with those words and a retry of its own, 10
    minutes doubled for each such turn in a row up to 4 hours; meanwhile a
    wake, a briefing time and a person's request fire nothing into the
    same state, and a turn whose agent reads its request (a person's,
    once the agent is signed in) takes the batch up at once.
    `TestAnAgentAtAScreenNobodyKnowsDidNotStart` (the request's line typed
    into the quiet screen, then the bound),
    `TestAScreensWordsLeaveAWrappedLinkOutWhole`,
    `TestAnAgentThatHasCalledRunsToItsMinutes` (the guide read a minute
    in, the request six), `TestALongTurnIsGivenLongerToStart`,
    `TestALoggedOutAgentMakesTheRoleUnavailable`. The tests that promise no
    key reached a known startup screen read the terminal's raw input (the
    stub's terminal in raw mode), which
    `TestTheRecordOfATerminalCatchesOneKey` proves catches one key with no
    Enter.
  - A dialog no catalog entry knows gets no key (#714, 2026-11-07). A
    Brakeman turn types its line, and presses its Enter, only into its
    agent's prompt: the engine's readiness (the agent's report, or its
    screen quiet), then, as the writer takes the text and again its
    Enter, the screen read whole (every row, from the screen the output
    feeds before the viewers and before what says the agent waits) is a
    whole frame, nothing cut by a smaller window, read with every
    Unicode space a plain one (a choice row indented with a no-break
    space is still a choice), that matches the agent's prompt shape (the catalog's `promptShape`): Claude Code's a ❯
    row between two rules at the screen's foot, no row in the box a
    choice, Codex's a › row that is no numbered choice and not "Waiting
    for startup", their words never matched (seen with 2.1.319 and
    0.163.0); and, shape or none, no row of the screen is a dialog's
    numbered choice, so a shape that matches never admits one. Never "typed
    anyway" after a minute as a person's run is. Any other screen (a
    version's new sign-in, an update offer the catalog does not have, a
    sign-in no entry knows) keeps the line waiting, no byte and no
    Enter; at the start bound the turn ends failed, "the agent's screen
    was not recognised, neither its prompt nor a startup screen Conductor
    knows, so its request's line was not typed", with the screen's words,
    and the role is unavailable as above. `TestTheAgentsPromptIsKnownByItsShape`,
    `TestADialogDrawnWhileTheLineWaitsForTheWriterGetsNoByte`,
    `TestTheScreenHasADialogBeforeTheAgentIsSeenWaiting`,
    `TestADialogCutByASmallerWindowKeepsTheLineOut`,
    `TestAnUnknownDialogGetsNoLine`, `TestTheLineIsTypedAtTheAgentsPrompt`,
    `TestATurnWhoseAgentNeverSettlesGetsNoLine`. #659's third live
    check met the hazard with real Claude Code 2.1.319 on an account
    folder never used: it opens on a theme picker ("Choose the text style
    that looks best with your terminal", a choice highlighted and no
    number), then a login-method screen ("Select login method:"), then
    "Opening browser to sign in…", and the line's Enter had picked a
    theme and a login method. The catalog now has all three as Claude
    Code startup screens with no answers, as its sign-in screen is: no
    key, the session under Needs you with the screen's words, and a turn
    ends at once with them ("its login refused").
    `TestClaudeCodesFirstRunScreensGetNoKey`,
    `TestClaudeCodesFirstRunScreensAreStartupQuestionsWithNoAnswers`.
  - Any other startup question ends a background turn the same way: an
    agent's update dialog (as Codex showed) ends a wake turn, whose
    questions page no one, naming the dialog and saying to answer it in a
    session of that agent; a person's own turn still shows it under
    Needs you. `TestABackgroundTurnEndsAtAStartupQuestion`.
  - The guide's overview says what the caller may do: `may`, the
    operations it may call, and `limits`, the headline bounds that bind it
    (a Brakeman turn's reads and minutes, its acts when granted), within
    its 4 KiB. The list and the operations section are made by the check
    the routes refuse by: the admin is not listed what only an agent's own
    token calls, a turn not a read of a class it may not see.
    `TestTheOverviewListsWhatTheCallerMayDoAndItsLimits`,
    `TestTheOverviewListsWhatTheRoutesAdmit` (the routes called). The
    guide tool's text and `conductor guide` print both ("You may call:",
    "Your limits:"), from the same overview: the third live check's Codex,
    told only to call the tool, had read the sections and nothing it may
    do (#715). `TestGuideToolTextSaysWhatTheCallerMayCallAndItsLimits` (a
    crew's member and a session of no crew). An overview from a server
    older than the field says nothing of what may be called, never "no
    operation": `TestGuideTextSaysWhatMayBeCalledOnlyWhenTheOverviewSays`.
  - Saving Brakeman's settings makes an unavailable role look again at
    what the save changed, by the reason kept with the state: a budget
    raised clears "the day's budget is spent" (one still spent says so in
    words true at the next turn); an agent that did not start is tried
    again at its next wake after any save (#715); a save that changes
    nothing it weighs fires nothing. The role card's retry words
    follow the reason. `TestASavedConfigurationIsLookedAtAgain`,
    `TestASaveWeighsOnlyWhatItChanged`, `TestASaveEndsOnlyWhatItChanged`.
    A batch fires only under the configuration it was gathered under.
    The role keeps a configuration generation that every save's step
    advances under the role's lock, and every save, whatever it changes
    and in whatever order the steps of saves reach the role, drops the
    batch gathering or kept and the state of an agent that did not start
    (its words and its count of such turns), carrying nothing into the
    new generation: the next wake gathers afresh. A batch records its
    generation, and one of another, frozen to fire or kept by a turn that
    did not start, is dropped with a log line, never fired or kept. One
    save that cleared the account and turned the background off had left
    the role unavailable with the sign-in's words, and on again it stayed
    so; two overlapping saves, the background off then on, whose steps
    reached the role after both were written had both read "on", so the
    failed turn's batch still fired; and the on save's step, run first,
    had carried the batch into its generation for a step before the off
    save's to fire (#715, review rounds 1 to 3). A save of only a budget
    or a model loses the batch gathering too, accepted: its wakes stay
    in the log and the role gathers again at its next wake. A frozen batch
    whose request was made already (the role's write after it failed) is
    not dropped blind under a newer generation: the role finds that
    request and takes its turn up, its outcome and cooldown, making none.
    `TestASaveOfTheRoleOffEndsAnAgentNotStarted`,
    `TestASaveOfTheBackgroundOffAndTheAccountClearedStartsClean`,
    `TestOverlappingSavesOfTheRoleOffAndOnFireNoTurn`,
    `TestAStepBetweenOverlappingSavesFiresNoTurn` (a step between the two
    saves' steps, a batch due, both orders),
    `TestABatchFiresOnlyUnderTheConfigurationItWasGatheredUnder`,
    `TestACrashBetweenTheRequestAndTheRoleFiresOnce` (the background off
    after the failed write), `TestMadeFindsTheBatchsRequestAndMakesNone`,
    `TestOverlappingSavesOfTheBackgroundOffAndOnFireNoTurn` (the route's
    two saves held at a gate, the loop passing between their steps, let
    go in both orders).
  - A proposal's launch state is drawn from the request's acts and the
    launch they name each time, so a re-read of the request keeps a failed
    launch's "try again" and never shows a second control for one under
    way. vitest and a `brakeman-act.spec.ts` step that re-reads the
    request.
  - What a brief is unsure of renders as Markdown, as its summary does;
    the draft crew's guidance states that a crew with tasks starts every
    member with its task (`start.when` `"task"`), which a real model's
    first draft crew was refused by.
    `TestTheDraftCrewGuidanceStatesTheStartRule`.
  The three clauses that did not pass (BK2's brief showing the act's
  receipt, BK3's logged-out role, BK0's Codex half) were observed again
  on the fixed builds: BK2's and BK3's passed (their observations
  above); BK0's is recorded in the first slice's entry.
- **Durable decisions: a question to a person that survives a restart
  and costs no attempt (DR1, #634 to #641, 2026-11-06 to
  2026-11-08).** Program item DR1, planned with HM1 in
  `docs/plans/decisions.md` (PR #608) and shipped as eight PRs. A
  decision request is a record in the ledger, not a session's question:
  an attempt's agent asks one (`decision_request`, or `conductor task
  decide`) with its type (clarification, approval or assignment), the
  question, the alternatives and their tradeoffs, a recommendation, the
  evidence and what a yes authorizes, bound to its subject (the commit at
  the attempt's HEAD, a candidate, a file's blob, the run's plan
  revision); the tool answers `dr-7` and `open` at once and the agent
  ends its turn. A ticket's approved plan revision that names decisions
  opens one gate per decision with the run, and the tasks a gate names
  start only once the operator's answer is applied; the run's other
  tasks go on. The operator answers where the question is (the run
  page's task, the session's question bar, Needs you, the palette, the
  ticket page's Decisions, `conductor decision respond`), in one card
  with the question, the alternatives, the recommendation, the evidence
  (a ref that changed since the request says so) and four states told
  apart: open, recorded (with its receipt), validated, applied (typed
  into the asking attempt, read by the next attempt in its task file, a
  gate's tasks released or cancelled). A resend gets the same receipt;
  a response after another's is told who answered. An attempt that ends
  while its decision is open is given back, not one of its task's three;
  a subject that moves supersedes the approval of it; a restart keeps
  every record, and an answer recorded while the run is not running is
  applied once when the run is continued. A guest on a share link, even
  with control, sees the question and cannot answer it: the free build's
  one approver is the operator. Questions outside a managed run, a
  bell, a trust question and the agent's own `ask` work as before. See
  `docs/architecture.md` (Crew runs) and `docs/protocol.md` (Decisions).
  No new dependency, no feature tag. What each PR shipped and the tests
  it added:

  PR-1 (#634, PR #664): the ledger's decision tables (`decisions`,
  `decision_responses`, `decision_history`, `decision_holds`,
  `decision_refunds`; schema version 8), their writers, reads, bounds,
  `Prune`'s refusal of a run with a decision not final and the
  migration; no caller yet. `internal/crew/ledger`'s
  `decisions_test.go`. PR-2 (#635, PR #672): Yardmaster's request, the
  gates' opener, the holds `pump` honours, the response and its
  application to a live attempt, the authority's recheck, and the
  session's mirrored question that only the application answers.
  `internal/crew`'s `decisions_test.go`, `internal/session`'s
  `decision_test.go`. PR-3 (#636, PR #678): an attempt that ends while it
  waits given back, a waiting attempt parked for a ready task, the
  cancellations at the run's end, continuations and recovery,
  supersession, the operator's comment, route and cancel, the agent's
  withdrawal, and the task file's Decisions section.
  `decisions_wait_test.go`, `decisions_restart_test.go`,
  `decisions_subject_test.go`, `decisions_ops_test.go`,
  `decisions_refused_test.go`, the task file golden. PR-4 (#637, PR
  #683): the routes, the guide's operations and the four MCP tools, the
  `decision` event in the three places, the notification, a ticket's
  decisions, the evidence's refs and baseline, the identity's recheck,
  the run's holds, and the gates opened at launch. `internal/api`'s
  `decisions_test.go`, `internal/cli`'s `mcp_test.go`. PR-5 (#638, PR
  #688): the attention's `decision` and the `answer` refusal code
  (`internal/proto`, `protocol.ts`, `docs/protocol.md`), the router told
  of decision records and never of their mirrored questions.
  `decisions_router_test.go` (crew and api), `ext/exttest`,
  `attention.test.ts`, `decision-mirror.spec.ts`. PR-6 (#639, PR #689):
  `conductor task decide`, `decision` and `withdraw`, `conductor
  decision`, the skill's paragraph. `internal/cli`'s `decision_test.go`,
  `internal/agents`' `skill_test.go`. PR-7 (#640, PR #719): the card
  (`DecisionCard.vue`, `DecisionRespond.vue`) on the run page, the
  session's bar, Needs you, the palette and the ticket page; the stub
  worker's `STUB_DECISION`. `decisions.test.ts`, `useDecisions.test.ts`,
  `decisions.spec.ts`, the approve half of `decisions-gate.spec.ts`.
  PR-8 (#641): `decisions-restart.spec.ts` (the stub's
  `STUB_DECISION_EXIT`: the attempt ends while it waits, at the stage
  `decision`, given back; the server killed and started again on the
  same data; the decision answered while the run is interrupted,
  Recorded, waiting for the run to be continued; Continue applies it
  once, and the next attempt, attempt 2 of 4, starts with the answer in
  its task file and succeeds), the reject half of
  `decisions-gate.spec.ts` (a second run of the revision: Reject cancels
  `deploy` with "rejected in dr-2 by Nate: …", `build` untouched), the
  run page saying a cancelled task's reason and, on an interrupted run,
  that a held task is taken up when the run is continued (neither its
  task list nor its graph had been given the run's state), a
  continuation keeping a cancelled task's reason, the rejection's words
  among them (it had imported the bare word;
  `TestARejectionKeepsItsWordsInAContinuation`), the architecture's
  paragraph and this entry.

  The acceptance (the plan's Acceptance, DR1: one authorized person
  answers a decision bound to a revision; the response survives a
  restart, is applied once and releases only the work that depended on
  it; an unanswered decision consumes no retry), what is observed and
  what is not. Observed, with the stub worker, by the specs CI runs:
  a gate on a plan revision holding `deploy` while `build` runs, approved
  on the ticket page and `deploy` released, and in a second run rejected
  on the run page, `deploy` cancelled with the rejection's words and
  `build` untouched (`decisions-gate.spec.ts`); an attempt's approval
  answered in its card, typed into the attempt, a second tab told who
  answered first, a share link's viewer with control shown the question
  and no Answer (`decisions.spec.ts`); an attempt that ends while it
  waits given back, the server killed and started again with the
  decision open, the answer recorded while the run is interrupted and
  applied once by Continue, the next attempt attempt 2 of 4
  (`decisions-restart.spec.ts`); a waiting attempt parked for a ready
  task of the same member (`internal/crew`'s
  `decisions_wait_test.go`). Not yet made: the plan's by-hand
  observation with real agents, which is the maintainers' check, made
  after this entry's PR merges and recorded here (what ran, against which
  `main`, what it did not exercise); no issue tracks it but this entry
  and #641's acceptance. Its steps, on a `conductor serve` of its own on
  the WSL box (no networking configured by anyone) and the desktop app,
  in a scratch repository both agents trust: a ticket's plan revision
  with `build` and `lint` by one Claude Code member, `deploy` after
  `build` and the gate `deploy-approval` before it, launched, `deploy`
  waiting for dr-1 from the start; `build`'s agent commits a file, saves
  a checkpoint and asks an approval of it from the skill alone (dr-2,
  `open` at once, its turn ended), its attempt parked with a `refunded`
  row while `lint` runs and succeeds; the server stopped and started with
  dr-2 open, dr-2 answered from the run page (Recorded, waiting for the
  run to be continued), Continue, `build`'s next attempt starting at its
  checkpoint with the answer in its task file, one `applied` row, and
  `build` succeeding; dr-2 seen the same everywhere while it waits and
  once it is answered: the task, Needs your decision's row, the asking
  session's attention and the desktop app's notification, none left
  asking after the answer; a second Approve of dr-2 from another tab given the
  first's receipt or "answered by"; dr-1 approved, `deploy` run and the
  run succeeding, and a second run of the revision rejecting dr-1,
  `deploy` cancelled with the words, `build` and `lint` unaffected; a
  share link with control on `build`'s session showing the question and
  no way to answer it; and Codex as the asking agent in one of the runs.
  A defect it finds is fixed in the stream.
- **People in a crew: who owns its decisions and outcomes, and the
  operator answering for them (HM1, #642 to #645, 2026-11-06 to
  2026-11-08).** Program item HM1, planned with DR1 in
  `docs/plans/decisions.md` (PR #608) and shipped as four PRs. A crew lists
  people beside its members: local labels, never started (no session,
  worktree, branch, launch slot or agent token is ever made for one), each
  holding at most one of four responsibilities in the crew (architecture
  owner, product owner, security reviewer, acceptance owner), and a task
  names its accountable owner, the crew's acceptance owner when it names
  none. A run keeps its people as it was launched; the run page's header,
  each task's row and an attempt's task file ("Who answers for this
  work") name them; a person's name links to their page, which lists the
  crews they are in, the tasks they own, the Dispatch tickets they own or
  are assigned and the decisions for them. A plan revision's decision, or
  an agent's `decision_request`, names whom it is for, `role:architecture`
  or `person:nate`, and may be an assignment (work a person does by hand,
  answered Done or Not done); the label resolves when the decision opens,
  against the run's crew as launched, and the record keeps the person it
  named. The operator answers it, for them: the card says "the operator,
  for nate (architecture owner)", the confirm "You answer as the
  operator, for nate", and the receipt keeps who answered and for whom
  side by side. Who may answer does not change (decision D4). See
  `docs/architecture.md` (Crew runs) and `docs/protocol.md` (the crew,
  run and people routes; Decisions). No new dependency, no feature tag,
  no ledger schema change: what a decision records of a person is in the
  request's and the receipt's JSON. What each PR shipped and the tests it
  added:

  PR-9 (#642, PR #671): `Person`, the responsibilities, `Task.Owner`,
  `checkPeople`, `TaskOwner`, `Holder`, the run's people and owners from
  the chain's launch row, a launch an older build made from a revision
  with people made whole (`restoreLaunchPeople`, `Tx.RestorePeople`), the
  task file's section, the crew and run routes' fields, `GET
  /api/people`. `internal/crew`'s `people_test.go`, `internal/api`'s
  `people_test.go`. PR-10 (#643, PR #674): the crew editor's People and
  Owner, the run page's people and owners, the revision's people.
  `crews.test.ts`, `crew-people.spec.ts`. PR-11 (#644, PR #682): `GET
  /api/people/{name}`, the person's page, the chips' links, the palette's
  `@` people. `TestAPersonsWork`, `people.test.ts`. PR-12 (#645): whom a
  decision is for. Dispatch's `PlanDecision.for` (its shape checked by the
  store, omitted when empty so an older body's digest is unchanged) and
  the `assignment` kind; the proposal's check of the label in the crew the
  revision takes (`crew.Holder`, `400 invalid` in the crew's words); the
  gate's and the request's `for` resolved in their opening's transaction,
  the opening's routed row naming the person beside the operator; a
  planned launch refused for a gate its crew does not resolve;
  `RouteDecision`'s `person` and `role`, only while the decision is open,
  at the rev read and through the run that holds it, rewriting `for`
  (`Tx.RouteFor`, nothing else) and bumping the rev; the receipt's `for`,
  the typed line's and the task file's "answered by Nate for nate, the
  architecture owner"; the ledger's `DecisionFilter.For`, `GET
  /api/decisions?for=` and the person's page's decisions; `conductor
  dispatch plan propose --decision-for`, `conductor task decide --for`,
  `decision_request`'s `for`, the skill's sentence; the proposal form's
  Assignment kind and For select, `planDecisionsOut` so a revision keeps
  every field of its base's decisions, the cards' words.
  `internal/dispatch`'s `TestPlanDecisionFor`; `internal/crew`'s
  `decisions_for_test.go` (`TestAGateNamesItsLabel`,
  `TestALabelResolvesFromTheCrewAsLaunched`,
  `TestAnAgentsLabelNoPersonHoldsIsRefused`,
  `TestAnAssignmentGateForAPerson`, `TestRouteDecisionToAPersonAndARole`,
  `TestARouteChangesForOnlyWhileOpen`, `TestAGateAsksAgainForItsLabel`);
  `internal/dispatch`'s `TestThePackageCarriesNoFor` (an older build's
  strict reader of the package); `internal/crew/ledger`'s
  `TestDecisionsFilterByPerson`, `TestRouteForChangesOnlyFor`;
  `internal/api`'s `decisions_for_test.go`
  (`TestTheOperatorAnswersForALabel`,
  `TestProposalRefusesALabelTheCrewLacks`, `TestAPersonsDecisions`);
  `internal/cli`'s `TestDecisionFor`, `TestTaskDecideFor`,
  `TestDecisionRequestToolTakesFor`; `internal/agents`'
  `TestSkillSaysWhomADecisionIsFor`; `decisions.test.ts`,
  `dispatchPlans.test.ts`; `decisions-people.spec.ts`.

  What an older Conductor does with these files: it reads a crew file
  that lists people as unreadable and leaves it out of its lists (the
  store never writes over a file it cannot read, and a newer build reads
  it again); a managed run's record with people is written again from
  the ledger at the newer build's next start. Whom a decision is for
  never travels in a launch's package: the package is version 1's shape,
  which every older build reads, and the engine is handed each label from
  the revision's body beside it (`crew.Planned.For`); a gate's request
  in the ledger keeps it from then on, and a gate asked again reads it
  from the record of the decision it follows. So an older build that
  continues a run this build launched reads its package whole, carries
  its decisions with their `for` as written, answers and applies them as
  any other, and asks a gate again for the operator alone (it knows no
  label); its ledger refuses to open a decision whose request keeps
  `for` (a replacement of such a decision). An older build that launches
  a revision whose decision names `for` cannot be stopped by any guard a
  build already shipped holds: it decodes the body without `for` and
  opens the gates for the operator alone, and nothing restores their
  labels afterwards (this build's later continuation finds none in their
  records and asks again for the operator alone). Who may answer is the
  same either way, the operator (decision D4); only the label is
  missing. A revision that names whom a decision is for is launched by
  this build or a later one.

  The acceptance (the plan's Acceptance, HM1: a crew lists an
  architecture owner who is a person; a gate names that label and the
  operator answers for it), what is observed and what is not. Observed,
  with the stub worker, by the specs CI runs: a crew given an
  architecture owner and an acceptance owner, saved and read back, its
  run's header and task rows naming them, no session for either
  (`crew-people.spec.ts`); a plan revision's approval for the
  architecture owner before `build` and an assignment for ana before
  `docs`, proposed and revised through the page with both `for`s kept,
  approved and launched, the card saying the operator answers for nate
  (architecture owner), the receipt for whom, `build` started, and ana's
  page listing her assignment until it is answered Done, `docs` then
  started (`decisions-people.spec.ts`). Not yet made: the plan's by-hand
  observation, the maintainers' check after this entry's PR merges,
  recorded here (what ran, against which `main`, what it did not
  exercise): on the open-source build with nothing registered, on a
  server of its own on the LAN Linux box or the Mac, nate added as
  architecture owner and ana as acceptance owner, saved and reloaded; a
  revision with an approval `schema` for `role:architecture` before
  `build` proposed, approved and launched; the header listing both,
  `build`'s row its owner, nothing made for either person; the gate
  holding `build`, the decision views and nate's page saying "for nate,
  the architecture owner" (that page read again from a phone's browser
  on the same LAN); answered as the operator, the receipt by the
  operator for nate, `build` started, nate's page no longer listing it;
  and a real agent asking for the architecture owner's decision by its
  responsibility after reading "Who answers for this work". A defect it
  finds is fixed in the stream.
- **Review and repair: a person's batched review of a candidate, one
  traceable repair round, findings checked against the new candidate
  (RV1, #618 to #633, 2026-11-06 to 2026-11-08).** Program item RV1,
  planned in `docs/plans/review-repair.md` (PR #607) and shipped as nine
  PRs. A person reviews one candidate of a ticket's run (a task's result
  commit, `<run>/<task>/<n>@<commit>`) against a named base, gathers
  notes on lines of either side, whole files, the candidate as a whole
  and failed checks in a draft kept in the browser, and sends them as one
  review: Request changes is recorded in Dispatch and applied by
  Yardmaster as the task's repair transition (the one a review task's
  `needs_changes` makes), or by the continuation that carries it for a
  run the server no longer runs, only when the person says so; Comment
  and Approve are recorded and change nothing. The repair attempt reads
  the person's findings, with their ids, lines and the resolution asked,
  in its task file and says which it addressed in its result. Each
  finding keeps its identity across candidates and its state is its
  latest mark's: a person marks it Resolved, Still open or Withdrawn
  against a later candidate, where the server locates its lines (same,
  moved, changed, gone, renamed), never by itself. A failed check's
  receipt is prepared for its repair with its class worked out from the
  ledger (code, infrastructure, flaky, cancelled, unavailable), and Check
  again verifies the same commit again as an attempt of its own. Nothing
  merges, pushes, delivers or closes by itself. See
  `docs/architecture.md` (Dispatch) and `docs/protocol.md` (Crew runs,
  Dispatch). No new dependency, no feature tag, no frame. What each PR
  shipped and the tests it added:

  PR-1 (#618, PR #665): Dispatch's reviews, findings and marks (schema
  version 3), their bounds, the operations and their replays, a
  finding's state from its marks. `internal/dispatch`'s reviews tests.
  PR-2a (#620, PR #697): Check again (`Engine.Recheck`, `Recheckable`)
  and a failed check's class (`ClassifyFailure`). PR-2b (#622, PR #710): a person's
  repair (`ChangeRequest`, `FitChangeRequest` and its fixture,
  `Engine.RequestChanges`, the task file's request, the result's
  `addressed`, the ledger's version 10 barrier). PR-2c (#623, PR #717):
  the continuation that carries a person's repair (`ContinueRunWith`).
  PR-3 (#625, PR #711): a candidate's diff (`gitrepo.Compare`), the
  prepared failed-check request and the recheck route. PR-4 (#627, PR
  #722): reviews sent, applied, reconciled and marked, the located
  states (`review_locate.go`), the `review` and `finding` events. PR-5
  (#629, PR #729): `conductor dispatch review`, `reviews`, `review show`,
  `review retry`, `findings`, `finding marks`, `finding mark`, `conductor
  crew recheck`, `conductor task result --addressed`, the skill's text.
  PR-6 (#631, PR #734): the Review view, its diff in Monaco with
  selections and margin marks, the draft and the batch sent
  (`review.spec.ts`, `review.test.ts`, `useReviewDraft.test.ts`,
  `useReview.test.ts`). PR-7 (#633): findings across candidates with
  their located words, the agent's addressed notes and the marks
  (`ReviewFindings`); the failed-check panel with Prepare a repair and
  Check again (`ReviewCheckFailure`, offered exactly when the prepared
  request's `recheck.allowed` says so, first for an infrastructure or a
  possibly flaky failure); the candidates' lineage (`ReviewLineage`,
  `utils/reviewLineage.ts`); the criteria as launched and now, the plan
  revision, the expected checks, the decisions and the delivery in the
  view; a person's repairs in `DispatchRepairs`; Review and Prepare a
  repair on the run page (otherwise "No ticket holds this run as far as
  the page read", with how to link a run of its chain) and on the
  ticket's receipts; the palette's Review the
  latest candidate, Send review (n notes) and Open findings; a note on
  typed lines for a phone; the stub's `addressed` and its fixed edits
  (the `worker-review` agent, `STUB_REVIEW_EDITS=1`). Two rules hold the
  view's candidates: the one shown is read by its id from its own run
  (`useNamedCandidate`), never looked for among the ticket's pages, so a
  run past the first page of Runs or an attempt past its task's six
  newest has its checks and its bases; and candidates are ranked by one
  ordering (`rankCandidates`: time, then the attempt, then the crew's
  order; a continuation is newer than the run it continues because it
  starts after it, and independent launches go by time) wherever they
  are ranked. A check of the candidate, and the failed-check panel's
  receipt, open DS2's receipt dialog with the whole log and its hash; the
  findings are read again when a run moves, so a repair's addressed
  notes come in while the reviewed candidate stays shown; a review
  task's request is paired in order with the reopening it made (a
  person's repair known by its run, task and attempt); the run page
  finds the ticket of a run of a chain linked by hand back along its
  chain and forward through its continuations; and a failed check's
  quote is sent as a finding holds it (`quotable`: no terminal escape,
  no carriage return), the receipt's tail and log unchanged. What the
  view does not promise: the launch of the candidate's run is the one
  the page read with the ticket (its Runs pages and the Plan's recent
  launches, back along the chain: `runLaunch`); a run a live run link
  of the ticket names is said to be linked by hand, and any other's
  launch is said to be not read, its plan revision, criteria as
  launched and expected checks not shown. And a candidate with no
  receipt of its own has no time the page reads: it is ranked at the
  latest time known before it (its run's start, its task's earlier
  checks), which can put it below another task's candidate it came
  after, and the picker and the palette say "time not known" beside it.
  `reviewLineage.test.ts`, more of `review.test.ts`,
  `review-repair.spec.ts`, and this entry.

  The acceptance (the plan's Acceptance: a person sends several findings
  on one candidate as one review, Yardmaster makes one traceable repair
  round of it, and the person checks each finding against the new
  candidate; nothing merges by itself), what is observed and what is
  not. Observed, with the stub worker, by the specs CI runs: a review of
  four notes on both sides, a file and the whole, its base kept through a
  reload, sent as Request changes and applied, the repair's candidate
  with its own receipts and the first's unchanged, a batch past the task
  file's room refused with nothing kept (`review.spec.ts`); a review's
  findings on the repair's candidate, "moved: now 5–6" and "the lines
  changed", each change with the agent's addressed note, one marked
  resolved, one still open, a question withdrawn, none changed without a
  mark; a second round sent from the page and applied; the lineage; the
  person's repairs under the ticket's runs; the run page's Review; the
  phone width, one column, a note by typed lines and a mark; a check
  failing on all three attempts, Prepare a repair with its receipt, its
  class `code`, the log's hash and the criteria, Check again offered
  after Add to the draft and first once the class is changed to possibly
  flaky, pressed, and the task succeeding at the same commit as attempt
  4 with its own passing receipt, attempt 3's failing one unchanged;
  Resolved refused on that same commit, by the page and by the server; a
  request to attempt 3 refused since the task moved on, and Request
  again its next try; and on a run stopped and continued from the run
  page, Check again from the first run's receipt made in the
  continuation (`review-repair.spec.ts`). Not yet made: the plan's
  by-hand observation, the maintainers' check, made after this entry's
  PR merges and recorded here (what ran, against which `main`, what it
  did not exercise): on the owner's `conductor serve` with a real agent
  on the owner's own subscription (Claude Code or Codex), a scratch
  repository the agent trusts and a ticket with acceptance criteria, a
  managed crew with a work task, a check and a review task by an agent,
  a plan revision approved and launched; on the first candidate the
  Review view showing the criteria, the plan revision, the diff against
  the run's base and the receipts, four notes (a blocker on a range, a
  minor on one line, a question on a file, a general note) sent as
  Request changes, shown recorded and then applied with the run, the
  command and the repair attempt's number; the ledger's command receipt,
  the `task.reopened` event naming the review, the task file's request
  with the four ids and the repair attempt starting at the candidate's
  commit, read and agreeing; the real agent reading the findings from
  its task file and addressing them, its addressed notes shown; the new
  candidate's own receipts, the agent review task run again, each
  finding marked against the new candidate, nothing merged, pushed,
  delivered or closed by itself, and a delivery link added by hand
  naming the final candidate; a failing check's Prepare a repair with
  the log's hash equal to the step log route's `X-Conductor-Log-SHA256`;
  Monaco's selection and the margin marks in Chromium, Safari and the
  Electron app; and the Review view on a phone on the LAN, from a
  machine that is not WSL or through the desktop app's own forwarding
  (no networking configured by anyone). A defect it finds is fixed in
  the stream.
- **Needs you: the decision inbox, on the desktop and from a phone (MB0,
  #646 to #652, 2026-11-06 to 2026-11-15; the page was Needs your decision
  until UX1).** Program item
  MB0, planned in `docs/plans/decision-inbox.md` (PR #610). The page is
  one list of what waits on the operator (a member's question, a failed
  or held task, a plan revision, a Brakeman card), each item with its
  brief, the question, the alternatives, the evidence one tap away and
  the four steps of an action told apart: available, recorded,
  validated, resumed. PR-1 (#646, PR #679): the inbox's server side and
  the steps an action leaves. PR-2 (#647, PR #684): Needs your decision,
  the phone's Decide tab and landing, the palette's rows, the card's
  shared words. PR-5 (#648, PR #698): decision links and their lane at
  the server, the server's run desk route. PR-6 (#649, PR #724): the lane
  through a switchyard, and a run's desk there, so a run's items answer
  with no member alive. PR-7 (#650, PR #737): the join page's Decide for
  a decision link (a session's, over its connection; a run's, over the
  run's desk), the share switch "Answer decisions from this link", Open
  on your phone's decision link and QR code, and the switchyard's
  `registered` saying `decisions` from a build that serves the Decide
  tab (an API-only build says nothing of decisions). Its review rounds
  left two rules on the join page: an action is confirmed (`decide_ok`),
  refused (the owner's `decide_refused`) or owed, and an owed action is
  asked again under its own `opId` until a reply settles it; and once the
  page has a hosted desk's identity it keeps it, joining it again on the
  backoff, until this link itself is refused (4403). The share switch
  learns that a switchyard is too old from the server's `409
  switchyard_too_old` and stays off with its words. PR-3 (#651, PR #750):
  DR1's records as the inbox's items (`decision:dr-<n>`), every action
  through DR1's own routes, one answered and not yet applied listed until
  DR1 gives it a final state, and the records closed in the last day in
  the first page's `recent`. PR-4 (#652, PR #761): DR1's records on the
  page, drawn by DR1's card and controls inside the item (a gate answered
  there, across a restart: `decision-page-durable.spec.ts`), and the
  ticket page's links to them. PR #912 (2026-11-15, for #653) fixed what
  the page's live check on the open-source build met, each with a test
  that fails without it: the page asks for the workbench token at once, as
  the other pages do; a long title stays inside its row, cut, with the
  waiting time in view; the run page offers a start, a resume or an added
  agent by hand only where the engine takes it, and a run's record
  nothing; a plan revision's member line names its model; the gate's words
  fit one task and several; a repair's line in a continued run's log names
  the attempt that takes it up; a card of an item no longer open never
  says it waits, and its time follows the page's clock; no Resume or
  Relaunch on a managed run's member or attempt, nor on a Brakeman turn's
  session or member; a person's page lists a continued run's tasks as its
  continuation holds them; and a task a continued run did not end says
  its continuation takes it up. UX1 (PR #956, 2026-11-16) renamed the page
  and the phone's first tab **Needs you** (UX1 PR-5, #920; the join page's
  Decide is its Needs you tab), made the page with nothing on it one
  column that says what shows up there (UX1 PR-6, #921), and put the list and the item in a
  person's words, a wide window opening the oldest item by itself (UX1
  PR-21, #936). Each PR's checks are in its body.

  The acceptance (a decision is resolved from a phone on the LAN or a
  self-hosted switchyard, and the page says whether it was recorded or
  applied), what is proved and what is not. Proved by the specs CI
  runs, in a browser at a phone's width against the stub agent:
  through a `conductor switchyard` the test starts, a run's decision
  link answering a member's question and retrying a failed task with no
  member alive, over the run's desk, each action's steps read through to
  resumed and a second page that took no action reading the same in the
  link's Recent (`switchyard.spec.ts`); a session decision link at the
  server itself, a member's turn held for the terminal shown on it
  (`decision-page.spec.ts`);
  the share switch, its refusal by a switchyard too old, and the
  loopback origin's decision link and QR code (`share.spec.ts`); the
  switchyard saying `decisions` only from a build with the join page
  (`TestTheSwitchyardSaysDecisions`,
  `TestAnAPIOnlySwitchyardSaysNoDecisions`). Not yet made: the by-hand
  check on a real phone, a person's to make (PR-3 and PR-4, which it
  needed, are merged), recorded here by PR-8 (#653) when it is made, with
  what ran, against which `main` and what it did not exercise. Its steps: on
  the LAN, a `conductor serve` on a machine the phone reaches that is not
  WSL (the LAN Linux box or the Mac), Claude Code in a managed run from a
  Dispatch ticket's approved revision with a gate before a task, a check
  that fails once and a member that asks a permission question; on iOS
  Safari, then Android Chrome, the Needs you tab showing the three items,
  the gate answered (recorded, applied, resumed as the task starts), the
  failed task retried, the question answered with a choice, a response
  at a revision made stale on the desktop refused with words, and the
  server restarted with the gate's receipt the same. Through a
  self-hosted switchyard (`conductor switchyard` on the LAN box or a
  host of the owner's, the owner's server or the desktop app publishing
  to it, so nothing is configured on Windows): a run's decision link
  minted and opened on the phone, one item answered through to resumed,
  the gate answered before the run's first attempt with no member alive,
  the link revoked on the desktop and the phone's next action refused.
  That gate is a DR1 record answered over a link, so the switchyard
  observation also waits for DR1's plan to accept a decision link's actor
  under `local/1`: until then a link shows a run's decision with no
  action ("a link cannot answer a run's decision yet").
  The run of 2026-11-14 for `main` at 93afee23 (R1's workflow in one run,
  its entry below, #904) observed part of it on the LAN: a server on the
  Mac, Claude Code in a managed run from a Dispatch ticket's approved
  revision with a gate before a task, the gate approved from a
  maintainer's own phone and held applied and resumed as the task file
  reached the builder's first attempt, and the server restarted with the
  decision the same; still open are the three items on the Needs you
  tab, the failed task retried and a permission question answered from
  the phone, a response at a stale revision refused, iOS Safari and
  Android Chrome each, and every step through a self-hosted switchyard.
  Both observations, on the LAN from a machine that is not WSL and
  through a self-hosted switchyard, are a person's, on a real phone and
  with the owner's word, and they are owed: #653 stays open until they
  are recorded here.
- **Searchable history: what was said, decided and checked, found from the
  palette with its source (HS1, #613 to #617, #619, #621 and #624,
  2026-11-06 to 2026-11-08).** Program item HS1, planned in
  `docs/plans/history.md` (PR #609) and shipped as eight PRs, PR-1 to
  PR-8; PR-9 (#626, PR #755) has its own entry below, PR-10 to PR-12 come
  later (below). Every session the server runs
  now leaves a **record** in the data directory
  (`history/sessions/<id>.json`): its agent with its version and its own
  session id, its host and where it ran, its folder, repository, branch
  and commits before and after, its launch (the variables' names, never a
  value), its crew, run, task and attempt, and what passed through
  Conductor: the lines Conductor typed, the questions it asked and how
  each ended, its chat, its agent's reports and the files it touched. What
  a person types into a terminal or a reply box is never kept. One
  **index** (`history/index.sqlite`, a cache rebuilt from the stores)
  holds those records, the ledger's runs, attempts and check receipts,
  Dispatch's tickets, comments, plan revisions and acts, and Brakeman's
  briefs, and it is searched from the command palette with the seventh
  prefix, `~`, from the plain search (a History group from three
  characters), from the History page (`/history`, `G H`) and from
  `conductor history`. Every row is one of Conversation (said), Decision
  (decided), Checked ✓ or ✗ (a receipt) or a plain record, a class set by
  its kind alone; it gives its source, host, project, revision, time and
  availability; a failed receipt says which attempt was handed it
  ("Investigated by build #2") and where it passed after; Enter opens the
  evidence itself (the run page at the step's log with its SHA-256, a
  ticket at a comment, a session or its record). A session's record
  resumes the agent's conversation after a restart (Resume on its record
  page, `POST /api/history/sessions/{id}/resume`), where the agent's
  session recipe allows it. `history.sessions` (on by default) turns the
  records off; each can be forgotten. See the README (History),
  `docs/architecture.md` (History) and `docs/protocol.md` (History). No
  new dependency (`internal/history` is the third importer of
  `modernc.org/sqlite`), no feature tag, no protocol message changed
  (routes only; PR-12 changes the host's messages). What each PR shipped,
  its tests and its checks:

  PR-1 (#613, PR #673): `internal/journal` (the record, its bounds, the
  writer, recovery, forget and prune, `history/owner.lock` and
  `history/state.json`), `history.sessions` in `internal/config`,
  `gitcli.RepoOf` and `RevisionOf`, and in `internal/api` one recorder per
  server session, reconciled from the session's own state rather than from
  the order of its callbacks (`reconcile`, `journal.Settle`), the
  shutdown's final pass, and the four record routes. Tests: the journal's
  own, the API's lifecycle tests at seams (`recordHook`), and a property
  test of the design's steps (`TestTheRecordFollowsTheSession`, 300 seeds
  a run). Checks: the whole module's race tests, `make lint`, `make
  lint-static`, `make build-go` and `make check-version` at each round;
  the Mac rows at `009dbb83` and after each merge of `main`, where they
  found a bug of the stream's own (`TestRevisionOfAndRepoOf`: a common
  directory kept its `/var` spelling while git said `/private/var`), fixed
  in the PR. By hand: one Claude Code 2.1.318 session through the branch's
  binary, launched as a one-member crew, left a record of 2,128 bytes of
  the 64 KiB bound (the prompt typed, the end's status, three file rows,
  its version and own session, both commits, nothing dropped).

  PR-2 (#614, PR #669): `internal/history` (the schema, the kinds table
  that alone decides a class, `Replace`, `Remove`, `Mark`, `Sources`, the
  bounds and the budget of 200,000 entries and 256 MiB, `ParseQuery` with
  Dispatch's word rules, phrases and thirteen filters, `Search`,
  `Similar`, `Entry`, `Links`, `Stats`, `Check` off the start path, an
  index of another version cleared in place and a damaged one moved
  aside). Tests: the package's, with `life_test.go` holding every pair of
  calls that may run together at a seam, and `BenchmarkSearch`. Checks:
  the whole module's race tests, `make lint`, `make lint-static`; the Mac
  rows at the merge gate.

  PR-3 (#615, PR #681): the indexer (`history_index.go`: the dirty set,
  marks taken before each read, backoff, catch-up, a reconcile every 30 s,
  `POST /api/history/reindex`), the session-record and run sources
  (`history_sources.go`) with their links (`session_of`, `continues`,
  `launched_from`, `handed`, `passed_after`, `reviews`, `reopened`), each
  finished check receipt a source of its own, the commit fan-out
  (`commits.go`), `crew.FailedAtCheck`, `FailingReceipt`, `FailedOutcome`
  and `UncountedAttempt` exported so that "handed" is the engine's own
  rule, and the export's `derived` row for the index. Tests:
  `internal/api`'s indexer tests (a forget gone from the index at once, a
  clear inside a pass, a repository not known read again, the handed and
  review links) and `BenchmarkTransitionWhileIndexing`, which found a bug
  of the stream's own: a run's pass read every receipt in one query and
  held the ledger's connection for about a quarter of a second, a
  transition's 99th percentile 49 to 83 ms above idle; fixed in the PR by
  reading an attempt at a time (afterwards -0.5 to +16 ms). Checks: the
  whole module's race tests, `make lint`, `make lint-static`, `make
  build-go`, `make check-version`; the Mac rows at the merge gate.

  PR-4 (#616, PR #694): the ticket and brief sources (Dispatch's change
  feed read on the indexer's goroutine; a deleted comment's place kept,
  never its words; a plan revision's body, a Brakeman request's note and a
  terminal-reading brief's words never indexed), `historyURL`,
  availability read from each store when a reply is made (`yes`, `no` or
  `unknown`, never a guess; a worktree looked at only where its run puts
  it, through `openCwd`), `resumeCheck` factored out of the session's
  resume, and `GET /api/history`, `/entry`, `/similar` and `/command`
  (admin only, the query never logged, 12 KiB of query, 2 MiB of reply, 15
  s a read, two reads in flight a client and four in all). Tests:
  `TestAForgottenRecordIsInNoSearch`,
  `TestHistorySearchRoutesAreAdminOnly`,
  `TestASearchNeverReturnsATypedAnswer`,
  `TestAWorktreeOutsideItsRunIsNeverLookedAt`, the read slots' tests. It
  also fixed a race in Brakeman's role that its sources widened
  (`TestATicketReadyPastANarrowingIsJudgedByIt`). Checks: the whole
  module's race tests, `make lint`, `make lint-static`; the Mac rows at
  the merge gate.

  PR-5 (#617, PR #723): `POST /api/history/sessions/{id}/resume` (a
  receipt reserved before the launch and settled after it, so the same
  command id answers once and never starts a second session; the launch
  shared with the session route, `resumeLaunch`), `conductor history
  search|show|similar|sessions|session|forget|resume|reindex` and its
  completion, and the guide's ten History operations for the admin. Tests:
  `TestResumeFromARecordAfterARestart`, `TestResumeFromARecordRefuses`,
  `TestTheSameCommandIDAnswersItsReceipt`,
  `TestASuccessorWhoseStopFailedHoldsItsPredecessorsConversation`,
  `TestTheGuideListsHistoryForTheAdminOnly`, the CLI's. Checks: the whole
  module's race tests, `make lint`, `make lint-static`, `make build-go`,
  `make check-version`; the Mac rows at the merge gate.

  PR-6 (#619, PR #731): `utils/history.ts` (the detail line's six fields,
  the class badge, the link line, the four questions), `useHistory`,
  `useSessionRecord`, the record page (`/history/sessions/<id>`, with
  Resume asked in words that match what the route will do, and Forget),
  the run page at `?attempt=&step=` (the step's log and its SHA-256
  compared with the receipt's) and at `?command=&actor=`, and a ticket's
  page at `?comment=<n>`. Tests: vitest (`history.test.ts`,
  `useHistory.test.ts`, `useSessionRecord.test.ts`) and
  `history-record.spec.ts` (a record after a restart resumed with the
  recorded id, then forgotten; the run page at a step and at a command; a
  ticket at a comment). Checks: typecheck, vitest, the whole Playwright
  suite (`make test-e2e`), the spec `--repeat-each 10`; Go not affected.

  PR-7 (#621, PR #746): the palette's `~` (the four questions with nothing
  typed, then the rows grouped under their session or run, with their
  badge and third line, → for Open, Resume, Find this elsewhere and Copy
  reference), the plain search's History group, the History page (filter
  chips that write the query, `?q=` in the URL, Show more, one column on a
  phone), History in Go to, the sidebar and the bottom bar with `G H`.
  Tests: vitest (`palette.test.ts`, `useHistorySearch.test.ts`,
  `usePaletteHistory.test.ts`, `history.test.ts`), `history.spec.ts` and
  `history-page.spec.ts`. Checks: typecheck, vitest, the whole Playwright
  suite at 1630dd74 and the specs it touches at each round, the two new
  specs `--repeat-each 10`; Go not affected.

  PR-8 (#624): this entry, the README's History section,
  `docs/architecture.md`'s History, `docs/repository-map.md`'s rows for
  the History files and `docs/dependencies.md`'s three importers of
  `modernc.org/sqlite`. Docs only.

  Where the PRs departed from the plan, each written into the plan or the
  PR's body: a hosted session has no record until PR-12 (a hosted id comes
  back after a reconnect, and the host's own report is the truth of its
  lifecycle); a record is reconciled from its session's state, so a
  question still open when the end is recorded reads withdrawn and a line
  that arrives after the end is dropped and counted; no availability says
  "forgotten", because a forgotten record is never served at all; a search
  of words is bounded (it reads at most 10,000 matches and ranks 2,000,
  and says `cut` when it stopped); a failure's link line says "passed on
  build #2", not a commit, and a repeat "said in 3 places"; History has `G
  H` and no terminal chord (`Alt+H` opens the keyboard shortcuts).
  Defaults the PRs took that the owner may overturn: a typed answer passed
  on by a provider or a host is kept by no record (PR-1, one line in
  `internal/session`), and the search's bounds (PR-2).

  What was slow, missing or wrong. **Slow**: the plan's 50 ms for a search
  of 100,000 entries holds for a filtered page and, on a quiet box, for
  two words and a phrase; the most frequent word took 71 ms on a quiet box
  and 138 to 201 ms on four cores of a loaded one (`BenchmarkSearch`,
  PR-2's body). Three ways to bring it under (the last word read whole
  once it is complete, a longer prefix index, a lower scan bound) each
  change what a search means or costs, and are the owner's to choose.
  **Missing**: a hosted session's record and what its host reports of it
  (PR-12). **Wrong, outside the stream**: the hub can remove a hosted
  session its host has just registered again (#701, filed, a maintainer
  decides when). Every bug the stream's own code caused that its checks
  found was fixed in its PR.

  The acceptance (the plan's Acceptance, HS1: a person asks the palette
  which session looked into a given failure, and the row it gives opens
  the evidence itself), what is observed and what is not. Observed, with
  the stub agents, by the specs CI runs: a crew's check fails on attempt 1
  and passes on attempt 2; in the palette `~` and a word of the failure
  finds the failed receipt, Checked ✗ with its six fields and
  "Investigated by build #2", and Enter opens the run page at that step's
  log, its SHA-256 the step log route's; a plain session's chat line with
  the same word is Conversation; `~` alone shows the four questions, "What
  was last verified here" lists attempt 2's passing receipt, and Find this
  elsewhere lists a second crew's run of the same command
  (`history.spec.ts`, with no restart and no Dispatch project); a session
  ended before a restart reached from the palette to its record, which
  offers Resume (`history-page.spec.ts`), and Resume from the record
  taking up the agent's own conversation with the recorded id
  (`history-record.spec.ts`). Not yet made: the plan's observation, which
  is the maintainers' check, made after this entry's PR merges and
  recorded here with what was missing, slow or wrong; HS1 is Done when it
  is. Its steps, on the owner's machine or the WSL box with the owner's
  agents, on the open-source build with no account: a Dispatch project
  over a repository, a managed crew whose work task's check fails on its
  first run (a script outside the worktree), Claude Code the worker and
  Codex the reviewer, attempt 1 failing the check and attempt 2, handed
  the receipt, passing; beside it a plain Claude Code session in the same
  repository asked about the failure through its chat; the server
  restarted; in the palette `~` and a word of the failing test's output
  (with `outcome:failed` if the passing receipt shares the word): the
  failed receipt by its title, Checked ✗, its six fields true (the source,
  this machine, the project's key, attempt 1's result commit, the time,
  "log kept"), "Investigated by build #2" naming Claude Code and its own
  session, and where it passed; Enter at that step's log, its SHA-256 the
  step log route's; the plain session's chat line as Conversation, its
  record opened after the restart and Resume taking up the Claude Code
  conversation; then the three other questions: a plan revision withdrawn
  for the ticket found as a Decision, the passing receipt under "What was
  last verified here", and a second crew's run of the same command by Find
  this elsewhere. And the by-hand record the stub cannot give, the
  maintainers' too: real Claude Code and Codex sessions recorded with
  their versions and own session ids (Codex's lowest-id policy); a plain
  Claude Code session resumed from its record after a restart (`--resume
  <id>`) and a Codex one (`resume <id>`, its folder needed); a hosted
  session from `conductor host` on the Mac once PR-12 lands (its host and
  user, "not reported by the host" for what an old host does not report,
  "host away" once the host stops, the same record taken up again when it
  comes back, no Resume from the server); the four questions asked of a
  real evening's runs; the History page on a phone on the LAN; the index
  rebuilt on a data directory with a few hundred runs, with the time it
  took; and a look at the History page on the Windows desktop app. The
  owner judges whether the rows answered the four questions truthfully (no
  Conversation row read as a result). A defect any of it finds is fixed in
  the stream.

  Later PRs, each adding its paragraph and its own short observation here;
  none of them holds HS1's Done. PR-9 (#626, PR #755): DR1's decision records in
  the history, in its own entry below. PR-10 (#628, PR #763): RV1's review
  batches and findings, in its own entry below. PR-11 (#630, PR #764):
  Brakeman reads history within its grant, in its own entry below.
  PR-12 (#632): what a host reports of its sessions, and a hosted
  session's record, in its own entry below.
- **Searchable history: DR1's decisions in it (HS1 PR-9, #626,
  2026-11-08).** Program item HS1, planned in `docs/plans/history.md`
  (PR #609); PR-8 (#624) writes the item's entry, with each PR's checks
  and the by-hand record, around this paragraph. PR-9 (#626, PR #755):
  DR1's decision records in the History. Each request is a `decision`
  entry (a record: its question, its subject's revision and commit, who
  asked and whom it is for, what a yes authorizes), under its asking task
  (a gate's under its run); each response the decision accepted is a
  `decision.response` (decided: who answered and for whom, the rationale,
  the option chosen as its outcome, `approved` or `rejected` for a gate,
  `done` or `not_done` for an assignment, else `answered`), linked
  `answers` to the request and `applied` to what Yardmaster applied it
  to; a refused response is not indexed. A result opens the decision's
  card over the run that holds it, and its availability is the decision's
  state now, read from the ledger (open, answered, applied, superseded
  with its successor and why, cancelled, expired, pruned). The palette's
  "Rejected designs" finds a gate's rejection. An entry follows its
  decision along a run's continuations and leaves when the ledger prunes
  it, the run's record kept or not. Its checks are in its body.
- **Searchable history: RV1's reviews in it (HS1 PR-10, #628,
  2026-11-09).** Program item HS1, planned in `docs/plans/history.md`
  (PR #609); PR-10 (#628, PR #763): a person's review batches and their
  findings (RV1, `docs/plans/review-repair.md`) in the History, read with
  their ticket through Dispatch's own reads. Each batch is a
  `review.batch` (decided: Request changes, Comment or Approve by the
  reviewer, bound to its candidate, whose page is the ticket's Review
  view at that candidate, and to its base's full commit; linked `reviews`
  to the attempt it reviewed and `reopened` to the repair Yardmaster
  applied); each finding a `review.finding` (said: the person's words, the
  resolution asked for, the lines they saw, a check finding's quote and
  classes, never the receipt's log), its outcome its state now (a
  withdrawn one `finding_withdrawn`, which the Rejected chip leaves out);
  and a finding resolved on a later candidate of another commit has a
  `review.resolved` entry of its own (checked, `resolves` to the finding,
  `cites` the candidate's verification, drawn Checked ✓) only when the
  ledger holds that candidate's verification receipt, every check passed;
  a resolution without one is said on the finding, resolved and not
  checked, and one whose checks are still running waits for them. It
  leaves when the finding is marked open again, while the finding itself
  stays Conversation. A batch that requested changes is among the
  palette's "Rejected designs". A ticket indexes its 20 newest reviews
  (under 24 MiB at RV1's bounds), the older in its Review view, and a
  ticket's mark carries its entries' version, so the tickets an earlier
  build indexed without their reviews are read again at the start. A
  finding's body is bounded at 16 KiB, not the plan's 4 KiB, so its
  words, resolution, lines and quote are searched whole. Its checks are in
  its body.
- **Searchable history: Brakeman reads it within its grant (HS1 PR-11,
  #630, 2026-11-09).** Program item HS1, planned in
  `docs/plans/history.md` (PR #609); PR-11 (#630, PR #764): Brakeman's `observe`
  gains `search` (`observe_search`, `GET /api/brakeman/history`), the
  History search answered for a turn. The tool's what is `search`, not
  the plan's `history`, which already names a ticket's field history. A
  turn's read is answered from the rows its grant covers, newest first,
  and reads no other, in its cost too: the index draws them by their own
  columns (the kinds the turn may see, each placed in the scope by the one
  column its rows carry), through indexes of those columns, and matches
  the line's words against those rows' texts alone; a reply examines at
  most 1,000 rows and says `cut: "examined"` when they held less than a
  page, the line then narrowed by a time window or a kind. A scope that
  places a kind's rows by two columns at once is served none of that
  kind. An
  entry is served only when every class its text reads is visible (a
  check's receipt is runs and logs, its log being its text) and the
  record it is of resolves within the turn's scope now, read from that
  record's own store and never from the index; a row that cannot be
  judged is left out as a refused one is. A Brakeman turn's own runs and
  sessions are never served, since what an earlier turn reported was read
  under that turn's grant, which only its brief's footprint carries. Each
  entry is one stored record's, cited by its ref, never the index's key,
  with no links, and one table from kind and field to class decides what
  it serves and what its read records (a project's key and a ticket's
  Dispatch's); nothing in the answer counts the index's other rows. What
  a turn's history does not hold: a review's entries (read through the
  review routes), a run's and a task's entries (titled by a launch's
  label), a launch or plan revision an act made, a plan's gate (its
  question its revision's author's), a delivery under a scope of
  repositories or projects and a launch under one of repositories (their
  rows do not place their run there), links, and any ranking of its
  results. The admin's read of the route is what a turn of every class
  and no scope is served. The index's schema is version 2 (the drawing
  indexes): an index of version 1 is rebuilt at the first start. The ref resolver gains the
  session journal as its third source: a session that ended before a
  restart resolves from its record, admitted by the repository it read at
  launch and its run, its state `record` (or `lost`) and its URL its
  record's page, so a brief can cite it. Observed by the tests, not yet
  by hand: a plain session in a repository, ended, the server restarted,
  found by a turn scoped to that repository, cited, resolved from its
  record, its read logged and its URL the record page, and a record in
  another repository refused (`TestABriefCitesARecordOnlySessionAfterARestart`);
  the refusals by scope, visibility and Brakeman's own
  (`TestBrakemansHistoryKeepsToTheGrant`); a page and its bound by the
  grant's own rows (`TestATurnsPageIsNewestFirst`,
  `TestAHistoryReadIsBoundedAndReadsOn`,
  `TestARecordThatCannotBeReadIsLeftOut`); the rows a read draws the same
  with ten thousand rows outside the grant that hold its words
  (`TestATurnsReadDrawsOnlyRowsItsGrantCovers`,
  `TestARestrictedReadDrawsOnlyItsRows`, `TestARestrictedReadDrawsByItsIndex`),
  its bound (`TestATurnsReadSaysWhenItExaminedItsBound`), and every act's
  every text field taken through what follows it and served to no turn
  (`TestNoActsWordsReachATurn`, `TestEveryActsFieldIsDecided`). The by-hand look, a real
  agent's turn finding an earlier session after a restart, is not made
  yet. Its checks are in its body.
- **Searchable history: what a host reports of its sessions (HS1 PR-12,
  #632, 2026-11-10).** Program item HS1, planned in
  `docs/plans/history.md` (PR #609); PR-12 (#632): a hosted session gets
  a record, and its host, the launch site, reports what the record holds
  of its launch. A protocol change on the host's control connection
  (`docs/protocol.md`, What a host reports of its session): the
  register's session gains `where` (the host's Runtime), `agentVersion`
  (its adapter's probe of the agent), and, read in the host's folder
  before its process starts and only on a native Runtime, `repo`,
  `repoCommon` and `startCommit`; `registered` gains `sessionInfo`; and
  one new host message, `session_info{endCommit}`, at most 2 KiB, sent
  before the status that ends the session. Each field is optional and
  bounded, a register past a bound refused, and an older host's register
  taken: its record says "not reported by its host" for each absent,
  never native. A hosted agent's own session is captured on the server
  from its hook's report, by the catalog's recipe for the agent
  (`session.NextAgentSession`, the policy a server session's capture
  uses), into the record alone. The record ends `host away` when the
  server stops observing it (a restart, its host away past the grace),
  never lost or ended, and the same host's next registration of the
  session takes it up again (`journal.BeginHosted`, `reopened` counted,
  its entries kept), and the agent session it captured is the record's,
  the recipe's policy going on from it whichever registration reports
  next. It holds no question: a host's chat sends none. A hosted record
  takes nothing from the server's machine (no probe, no git read, no deny
  list asked of its paths: the host leaves out what its own refuses), and
  past the journal's bound a hosted record goes before any of the server's
  own sessions' records. The host reads its revision through the folder
  it opened for the launch, keeps its end commit only for the same
  repository and reads it only once it has seen the process it launched
  gone (the work of a process that one left behind can be in it), and
  reports its agent's version only from the agent's own program, never
  probing one given as a relative path (a bare name is found through the
  host's own search path); every reported text field is made of
  letters, numbers, punctuation, symbols, the space and the marks after
  them, nothing a renderer ignores by default. A hook that comes while a
  registration is still putting its recorder in place waits for it, at
  most 10 s; one answered 200 was applied or had nothing to apply to by
  design, and one whose wait ran out is refused (`503 registering`), to
  a client that waits that long: `conductor notify` gives a report 5 s
  and sends it once, so it sees no answer, and the agent's session id
  reaches the record with a later hook's report that carries it. A
  `conductor history session` view prints every field of a record
  through its one-line helper. A hosted session whose host is away inside the grace is `host
  away` in history, not `live`. No
  record field and no history kind is new, and a Brakeman turn's history
  read draws no row of a hosted record whatever its grant: whether a row
  is a hosted session's is a
  key of the indexes a read draws by, and a turn's places read only the
  server's own (narrower than a grant of every session says; a later row
  may place hosted records for a turn). The index's schema is version 3
  for it: an index of version 2 is rebuilt at the first start. Observed by
  the tests: `TestTheHostReadsItsLaunchRevisionBeforeItStarts`,
  `TestANonNativeHostReportsItsWhereAndNoGit`,
  `TestTheHostsEndCommitIsItsLaunchRepositorys`,
  `TestTheEndCommitWaitsForTheProcessToBeGone`,
  `TestTheAgentsVersionIsTheAgents`, `TestARelativeProgramIsNotProbed`,
  `TestAHookDuringARegistrationReachesTheRecord`,
  `TestTheHostLeavesOutWhatItsDenyListRefuses`,
  `TestAHostedAgentSessionIsCapturedFromItsHook`,
  `TestAReopenedRecordKeepsItsAgentSession`,
  `TestAHostedRecordTakesWhatItsHostReports`,
  `TestAHostedRecordBorrowsNothingFromTheServer`,
  `TestABrakemanTurnReadsNoHostedRecord`,
  `TestAnOldHostsRecordSaysNotReported`,
  `TestAHostedRecordIsTakenUpAgainByItsHost`, the journal's
  `TestBeginHostedReopensTheSameHostsRecord`,
  `TestAHostedRecordAsksNothingOfThisMachine` and
  `TestAHostsRecordsGoBeforeTheServersOwn`, and the protocol's bounds in
  Go and vitest (`TestAReportedFieldIsOneLineDrawnInOrder`,
  `TestAReportedFieldIsMadeOfWhatItsFormAllows`). Not made yet, the maintainers' by hand: a hosted session
  from `conductor host` on the Mac recorded with the agent's version, its
  own session and its launch commit as the Mac reports them. Its checks
  are in its body.
- **R1's workflow in one run on `main`, with a real agent and a decision
  answered from a phone (#904, 2026-11-14).** What one run observed of
  R1 as a whole: a real ticket in Dispatch becomes a checked candidate,
  gets a batched human review, one repair round and a delivery link, with
  one durable decision answered from a phone on the LAN, on the
  open-source build with no cloud account. The build: `main` at 93afee23
  (`conductor version` printed `v0.7.0-rc.23-368-g93afee23`), on a Mac,
  started with no switchyard and no account; `GET /api/capabilities`
  answered no provider. The agent: Claude Code (2.1.318 at the launch,
  2.1.325 for the later attempts) with the smallest model the catalog
  offers for a member; six short agent sessions in all. Everything below
  was observed by the run's check, driving the server's API and the real
  app in a headless browser, except what is named as a maintainer's.
  - The ticket (DS2, below): a Dispatch project and a ticket with a
    description and acceptance criteria; plan revision 1 with a crew of a
    builder and a reviewing member (Claude Code both) and a person as a
    member, the architecture owner (HM1, above), and that person's
    decision required before the builder's task; the revision approved
    and the run launched from the ticket.
  - The decision (DR1 and MB0, above): from the launch the builder's task
    was held with no session started, the same decision on the task, in
    the inbox, under Needs you in the sidebar, under the ticket's
    Decisions and on the person's page. A maintainer opened the Decide
    page on their own phone on the LAN and approved. The API then held
    the decision applied at its third revision with the answer Approve,
    answered by the operator for that person, its steps recorded,
    validated, applied (the task released) and resumed (the task file
    delivered to the builder's first attempt), all within the same
    second. The page's steps as the phone drew them are the maintainer's
    word; the check then opened the record at a phone-sized viewport and
    read Response recorded, Validated by Yardmaster, Applied. The server
    was stopped and started once on the same data directory: the
    decision's state, revision, answer, responses, times and its five
    history rows were the same before and after; the restart stopped the
    run, and Continue on the run's page made a continuation in which the
    decision was applied at once.
  - The checked candidate: the builder's first attempt was lost because
    the agent's sign-in had lapsed on that machine (a maintainer signed
    in again; #902 is what they met doing that from a phone); the second
    failed one of the plan's two checks on the engine's first run of it;
    the third passed both.
  - The review and the repair (RV1, above): the reviewing member's
    verdict; then three notes (on a line of a file, on a file, and a
    general one) written in one draft in the app's Review view and sent
    as one review with Request changes, by the check acting as the
    reviewer through the real app (no person typed them); the page
    answered that three notes were recorded in Dispatch. A fourth attempt
    started at the reviewed commit, addressed the three findings and
    passed both checks; the reviewing member approved; the three findings
    were marked Resolved and an Approve review was sent.
  - The delivery: a delivery link naming the builder's fourth attempt,
    verified as that attempt having passed its two checks; nothing was
    merged, pushed or closed by itself, and the ticket stayed open for its
    owner's acceptance. The ticket's page showed the approved plan and the
    launch, the runs with the continuation finished, each candidate with
    its checks, the review verdicts with their findings, the repairs, the
    decisions, the close policy and the verified delivery.
  - History (HS1, above): the palette found the decision by words of its
    title (its response and its request, each with source, host, project,
    plan revision and time) and the builder's session by its name
    (source, host, project, worktree and time).

  The maintainers accepted this run on 2026-11-14 as the observation of
  R1's workflow, with the batched review as it was made.

  Not observed, open: the desktop notification (no desktop app in the
  run); the rest of the decision page's by-hand list (a retry and a
  permission question answered from the phone, the refusal of a response
  at an old revision, iOS Safari and Android Chrome each, the path
  through a self-hosted switchyard); the agent's addressed notes beside
  the findings; Prepare a repair and Check again; Codex as a member;
  closing the ticket. The defects the run found, one line each; all but
  the last are being fixed in one pull request that is part of #653, and
  the last is its own issue:
  - the decisions page opened without a pass shows an empty page instead
    of asking for one;
  - a long title overflows a row of the decision list;
  - Start now is offered on a waiting member of a managed run, and
    Relaunch on an ended one, where the engine refuses both;
  - the plan's member line leaves out the model;
  - the gate's card's words on Reject cancelling its tasks read wrongly,
    and so do the inbox count's;
  - a continued run's repair line in the log names the wrong attempt
    number;
  - a closed decision's card still says waiting;
  - a sign-in code cannot be given to an agent from a phone (#902).
- **Project manifests: a fresh attempt worktree made usable, predictably
  (EN1, #393 to #399, 2026-10-31).** Program item EN1, planned in
  `docs/plans/project-manifests.md` (PR #385) and shipped as seven PRs: the
  model (#418), every step a receipt and every failure named and attributed
  (#422), the host's names, the ports and the state directory (#426), the
  services, readiness and the preview (#441), verify and cleanup (#498), the
  crew editor's Project manifest section (#454) and the run page's receipts
  and preview (#502). A managed crew carries a project
  manifest (never "workspace" for a tree; not the catalog's agent recipes):
  the crew's own, counted by the server at each change (`crew:<revision>` on
  every receipt), or `conductor.manifest.json`, read at each tree's commit
  (`file:<blob>`); a crew saved with `setup` runs it as the manifest's setup
  phase, unchanged on disk. (Since #1488 a worktree's services start once
  they are asked for, and its preview is offered whether they run or not.) Before the first attempt the prerequisites run
  once in the crew's directory, and a missing tool or host variable pauses
  the dispatch with the step named, nothing spent; each tree (an attempt's
  worktree, a result's checkout) gets its ports (`CONDUCTOR_PORT_<NAME>`), its
  state directory (`.conductor/state`), its setup steps, its services, its
  readiness probes and its preview before its session or first check rests
  on it; the checkout runs the verify steps after the task's checks; and
  however a tree ends, its services are stopped, its cleanup steps run and
  its ports released. A step that fails in a tree the agent has not touched
  is not counted and pauses the run with its words; one that fails in a
  result's checkout is counted as a failing check is. Every step is a ledger
  row with its command, where it ran, the manifest, its exit, timing, log and
  SHA-256. On the run page (this PR): each attempt's receipts under it
  (`RunAttemptSteps.vue`, a held run and a let-go one alike: "exited 0 in
  4.2 s", "timed out after 60 s", "ready after 3 tries", "running since …",
  "interrupted", "failed in 3.0 s (exited 0)" for a step that exited 0
  and changed tracked files, and "failed after 8.3 s" for one a signal
  ended), each with Log (fetched with the bearer header,
  shown with its SHA-256, saved from a blob URL as the bytes the server
  hashed); the run's prerequisites above the tasks, or the run's words when a
  manifest `env` name stopped them before any ran; the header's `paused`
  badge titled with the run's own words and the words beside it, and
  `cleaning up` while trees end; a ready task's words "ready, the dispatch is
  paused: <why>" when its reason is the pause's; and Open preview on the task's row
  and in its palette row's → actions while the attempt's `preview` is set,
  in a new tab (the preview is on the server's loopback, not proxied, and an
  iframe would be mixed content under TLS). The example crew run by tasks
  (`example-todo-app-tasks`) gained a manifest with one prerequisite,
  `python3 --version`, for anyone who loads the examples from now on (a copy
  loaded before is left as it is). Docs: `docs/architecture.md`'s crew-runs
  section, `docs/repository-map.md` (`manifest.go`, `steps.go`, `proc.Serve`,
  the ledger at schema 5).

  Of the item's five acceptance observations (the plan's Acceptance), what
  the tests observe, on the open-source build with no cloud account: (1) the
  receipts of every phase with their logs read on the run page, the hash the
  log route sends checked against its body, the preview answering from the
  test and opened in a new tab while the attempt runs and gone at its close,
  the service's process gone and the tree's cleanup receipt in after it
  (`web/e2e/manifest.spec.ts`), the task file's manifest, ports and preview
  (`internal/crew` steps and services tests, PR-2 to PR-4); (2) a missing
  host variable or a name `envPassthrough` does not allow failing the
  prerequisites with the words that say a restart fixes it
  (`TestTheEnvNamesArePrerequisites`, `t.Setenv` alone), a setup step that
  fails in a fresh worktree not counted and pausing the run
  (`TestASetupStepThatFailsInTheWorktreeIsNotCounted`), a prerequisite that
  fails pausing the run with the step named and Resume running it again
  (`manifest.spec.ts`); (3) a task cancelled mid-step and cleaned up after
  it (`TestACancelMidStepRunsTheCleanupAfterTheStep`, `manifest.spec.ts`), a
  stop mid-service ending the services and running the cleanup
  (`TestAStopMidServiceRunsTheCleanup`), a port let go only once its tree's
  end is committed (`TestAPortIsLetGoOnlyOnceItsTreesEndIsCommitted`); (4) a
  result that breaks the setup refused at the named step and counted, the
  next attempt where the refused one started
  (`TestAResultThatBreaksTheSetupHandsTheNextAttemptWhereItStarted`); (5) a
  service the last server left running reported at the next start, never
  signalled (`TestAServiceLeftRunningAcrossARestartIsReportedNotSignalled`,
  `TestTheNextStartNamesAServiceTheLastServerLeftRunning`). By hand, which no
  test reaches, the owner's on the WSL box (all five) and the Mac (1 to 3),
  not run when this entry was written: a real Node project with a committed
  `conductor.manifest.json` (`npm ci` as setup, two services with ports, its
  dev server's preview opened in the browser, a cleanup) and a task that
  edits it, launched from the UI; a variable unset with the server started
  again with it set and the run continued, and the package registry
  unreachable with the run unpaused once it is back; a task cancelled
  mid-setup and a run stopped mid-service from the UI, the ports free and the
  next launch given fresh ones; a result that breaks the setup; the server
  killed mid-service and the next start's log read. None of these needs a
  Windows or WSL networking step. The item is Done once they are seen.
- **The Runtime seam: where the processes of a session and of a managed
  run start, and where an attempt and its checks ran (Program item C10;
  #490 to #494, started 2026-11-01).** The plan is `docs/plans/runtime.md`
  (PR #451), cut into five PRs, one paragraph each below; each PR rewrites
  its own paragraph only, and the last completes the entry with what was
  observed. The Runtime (`ext.Runtime`) is the one place a session's
  terminal and a managed run's commands, services, probes and ports start;
  its free default, `ext/local`'s native Runtime, is what main did before
  the stream, so nothing a person sees changes; the ledger's evidence rows
  say where they ran, `native` until a Runtime of item F exists.

  PR-1 (#490): the contract and its native default; nothing calls it yet.
  `ext.Runtime` gains `Takes`, `StartTerminal`, `Run`, `Serve`, `Probe`
  and `Port` beside `Name` and `Where`, with `ProcessRef`, `TerminalSpec`,
  `Terminal`, `ExitStatus`, `ProcessInfo`, `CommandSpec`,
  `CommandResult`, `ServiceProcess` and `ProbeSpec` (in-process types, no
  JSON tags), `TakesWait` (100 ms), `StopKillWait` (5 s, `pty.KillWait`)
  and `MaxCommandTimeout` (`proc.MaxTimeout`), each method's doc stating
  the contract (a start's context bounds the start, never the process; the
  folder lent for the call; a stop asks the group, forces it after the
  grace, promises the leader alone; a panic leaves nothing running);
  `RegisterRuntime` refuses an invalid `Where` and `native`, which only the
  free default reports. `local.Native()` (`pty.Start` behind two checks of
  the context and a test seam, with exactly the spec's environment (a nil
  one empty, never the server's), the process held unreaped until the call
  returns (`pty.StartHeld`), so a panic after the fork kills its whole
  group while the group's id is still its own, even once its leader has
  exited (`pty.Process.Abort`), and reaps it; `proc.Run` and `proc.Serve`
  with the environment whole;
  `proc.Probe`; `proc.FreePort`), put by `local.Fill` in an empty Runtime
  slot. `internal/proc`: `Prepare` (the refusals `Run` gives, in its order
  and words, then the environment), `Spec.Environ`, `Probe` and
  `FreePort` moved from `internal/crew` (whose executor calls them), and a
  `Started` that panics ending the command's group, reaping it and letting
  the panic go on. `exttest.FakeRuntime` records and scripts the new
  methods (unscripted, each refuses naming itself). `internal/opencore`'s
  `ext-std` rule lets `ext/local`, and nothing else under `ext/`, import
  `internal/pty` and `internal/proc`. Tests: `TestRegisterRuntimeRefusesItsWhere`,
  `TestARuntimeMayBeAStarter`; `TestNativeStartsATerminalInItsFolder`,
  `TestNativeStartRefusesAnEndedContext`, `TestNativeStartCancelledWhileGated`,
  `TestNativeStartCancelledDuringTheForkIsTheCallers`,
  `TestNativeStartCompletedIsTheCallers`,
  `TestNativeStartThatPanicsAfterTheForkLeavesNothing`,
  `TestNativeStartThatPanicsOnceTheLeaderExitedLeavesNothing`,
  `TestNativeStartGivesExactlyItsEnvironment`,
  `TestStartHeldIsReapedOnlyOnceReleased`,
  `TestAbortEndsTheGroupOnceTheLeaderHasExited`,
  `TestNativeStopAsksTheGroup`, `TestNativeStopForcesALeaderThatIgnoresTheAsk`,
  `TestNativeStopAfterExitSignalsNothing`, `TestNativeStopPromisesTheLeaderOnly`,
  `TestStopKillWaitIsPtys`, `TestNativeRunIsProcRun`,
  `TestNativeServeStartsAndStops`, `TestNativeProbeAndPortAreProcs`,
  `TestNativeTakesEveryRun`, `TestFillGivesTheNativeRuntime` and the
  boundary test `TestOnlyTheRunnersStartOrSignalAProcess` (every non-test
  Go file parsed whatever its tags: a raw start or signal outside
  `internal/pty`, `internal/proc`, `internal/gitcli`, `internal/nvim`,
  `internal/agents`, `internal/reach` and `internal/cli/up.go` (an
  `exec.Cmd` literal or `new(exec.Cmd)` among them), or `pty.Start`,
  `pty.StartHeld`, `proc.Run` or `proc.Serve` used past the Runtime outside
  `ext/local`, the runners and the three files that start one today, fails
  naming the file, the line and article 12; its plants each reported);
  `TestPlainBuildRegistersNothing` (the filled Runtime the native one);
  `TestEachRuleCatchesItsPlant` (the amendment's plants);
  `TestPrepareRefusesAsRunDoes`, `TestRunWithEnvironGivesExactlyIt`,
  `TestEnvironBesideAllowIsRefused`, `TestAStartedThatPanicsEndsTheCommand`
  and the probe's and the port's tests, moved; `TestFakeRuntimeRecordsAndRefuses`,
  `TestFakeRuntimeSetWhereTellsChanged`.

  PR-2 (#491): a managed run's trees run through the Runtime. The engine's
  tree executor is a Runtime's (`execFor`, replacing `nativeExec`): a
  command's environment is built by `proc.Prepare` and handed to the
  Runtime's `Run` or `Serve` whole, a spec `Prepare` refuses answered in
  `proc.Run`'s words with the Runtime asked nothing, and the result read
  back field for field; probes and ports go through its `Probe` and
  `Port`. Each call names what its process is for (`ext.ProcessRef`: a
  prerequisite its run, a step, service, probe or port its attempt and
  tree, a check the attempt's `checkout`). `Engine.SetRuntime` gives the
  engine the Runtime it offers its managed runs (refusing nil, an invalid
  `Where` and a call once a run is made); `NewEngine` offers the native
  one. A managed run's Runtime is chosen once, when the run is made or
  continued and before it takes the engine's lock: the offered one when its
  `Takes` answers true for `{Run}`, the native one otherwise; a legacy
  crew's run is offered nothing. Nothing offers a registered Runtime yet
  (PR-3 does), so every run is native as on main. `internal/crew` leaves
  the boundary test's allowlist. `sessiontest.FakeRuntime` is this
  repository's fake of the contract (every call recorded with its spec and
  ref, each method scripted, or passed to `Base`; `PanicAfterStart`, whose
  start is held unreaped by `pty.StartHeld` until it aborts the group, so
  its panic leaves nothing running even once the leader has exited; its
  file joins the boundary test's runner allowlist for that).
  Tests: `TestEveryProcessOfARunGoesThroughTheRuntime`,
  `TestADeclinedRunRunsNatively`, `TestALegacyRunIsOfferedNothing`,
  `TestAResultCrossesTheRuntimeWhole`, `TestARefusedSpecKeepsItsWords`,
  `TestSetRuntimeRefusals`, `TestAnEngineRunsNativelyByDefault`;
  `TestFakeRuntimeRecordsWhatItIsAsked`,
  `TestFakeRuntimePanicsAfterStartLeavingNothing` and
  `TestFakeRuntimePanicsAfterStartOnceTheLeaderExitedLeavingNothing`;
  every existing crew test, its checks and steps now through the adapter.

  PR-3 (#492): sessions start through the Runtime, on the server and on a
  host. `createLocalSession` starts every server session's process through
  a Runtime's `StartTerminal` (its argv, the folder `openCwd` opened, the
  environment Conductor built, the size, and its `ProcessRef`: the
  session, and its run, task, attempt and `worktree` from its crew
  reference), and the session drives the terminal through
  `session.RuntimeProcess`. The server keeps two Runtimes, set in `New`:
  the native one, which a person's session, a resume, a legacy crew's
  member and an attempt of a declined run start in, and the one its engine
  offers managed runs (`Engine.SetRuntime`, called in `New` before any run
  is made): a registered Runtime behind the guard (its `Takes` within
  `ext.TakesWait`, a late, failing or panicking answer, or one asked before
  its `Start` has succeeded, a run declined; a process method's panic
  logged at error and refused as a failed start), the free default
  otherwise. An attempt's launch names its run's Runtime
  (`crew.LaunchSpec.Where`); a launch naming none of the server's is
  `start_failed`. A person's launch and a resume pass their request's
  context without its cancel, so a session whose client has gone still
  starts; `Launch` passes its own. `conductor host` starts its command
  through `hostagent.Options.Runtime`, which it leaves nil, the native one,
  whatever is registered (RT7), with its context's cancel removed, so a
  host stopped as its command starts starts it, stops it and exits with
  no error, as before; the host keeps no handle on the process
  but its session's. `internal/api` and `internal/hostagent` leave the
  boundary test's allowlist, which is `ext/local`, the two runners and
  sessiontest's fake alone from here. Tests: `TestARuntimeTerminalDrivesALocal`,
  `TestARuntimeTerminalsExitIsAPtyExitStatus`;
  `TestASessionStartsThroughTheNativeRuntime`,
  `TestAPersonsSessionIsNotOffered`, `TestAnAttemptStartsInItsRunsRuntime`,
  `TestARefusedStartIsStartFailed`,
  `TestWithExtensionsOffersTheEngineTheRuntime`,
  `TestAStartThatPanicsAfterItsProcessIsRefusedWithNoneLeft`,
  `TestATakesThatPanicsOrStallsRunsNatively`,
  `TestAServerWithNothingRegisteredStartsNatively`,
  `TestARuntimeThatIsAStarterIsStartedFirst`,
  `TestATerminalThatPanicsAndWhoseStopFailsIsStoppedAgain`,
  `TestAPanickedTerminalIsStoppedAgainUnderAnEndedContext`,
  `TestAGuardsRetryUnderAnEndedContextReachesTheRuntime`,
  `TestAStoppedTerminalsExitIsRecordedBeforeTheGuardsWatch`,
  `TestAStoppedServiceIsDoneWhenItsStopReturns`,
  `TestAPersonsSessionOutlivesItsRequest`; `TestAHostStartsThroughTheRuntime`,
  `TestAHostWithNoRuntimeRunsNatively`,
  `TestAHostWhoseRuntimeRefusesTheStartFails`,
  `TestAHostStoppedAsItStartsStartsAndStops`;
  `TestRunServeOffersTheRegisteredRuntime`, `TestRunHostRunsNatively`; the
  crew's Runtime tests check the launch's `Where`; every existing PTY,
  viewer and host test on the native Runtime.

  PR-4 (#493): every attempt and its evidence say where they ran (ledger
  schema 7; the plan's 6 was taken by DS2's run package, #460). An
  attempt's `where` is its run's Runtime's `Where`, set when it is made
  (in the pump, and for a candidate a continuation verifies again) and
  written with its reservation; every receipt of it (a check, a setup,
  service, readiness or verify step) carries the same, and a
  prerequisite's carries its run's. The ledger gains `where_ran` on the
  attempts, checks and prerequisites tables (migration 6, three `ADD
  COLUMN … DEFAULT 'native'`, every row an older database holds native,
  which is what ran it); migration 4 keeps the prerequisites table as
  version 5 made it (`prerequisitesTableV5`), so a version 4 database
  reaches 7 with one column; `PutAttempt`, `PutCheck` and `PutPrerequisite`
  refuse a row with no `where` (`ErrNoWhere`) or one past 32 bytes, and so
  does the crew tests' fake ledger, so every engine test holds it. The
  ledger keeps the version of the database it opened, and a database not
  yet migrated (another server still holding the owner lock, or a
  migration that failed) is read with `native` in the column's place; a
  ledger that reads such a database reads its version again with the
  rows, in one snapshot, so it reads the column once the owner has
  migrated it.
  `AttemptState.Where` (absent from a run record saved before) and
  `StepState.Where` carry it to the run's read, the task read, the steps
  route and the prerequisites route, and a run's candidates (DS2) report
  their receipts' own where in place of a constant; the web app's
  `RunAttempt.where` and `RunStep.where` follow the server's types, read by
  no component. Tests: `TestAVersion6DatabaseIsBroughtToVersion7`,
  `TestAVersion4DatabaseGainsWhereOnce`,
  `TestAVersion6LedgerThatCannotMigrateIsRead`,
  `TestAnUpgradeBesideThePreviousOwnerReads`,
  `TestAReaderSeesAnotherOwnersMigration`,
  `TestARowWithNoWhereIsRefused`, `TestARowKeepsItsWhere`,
  `TestWhereNativeIsExtNative`, and every downgrade fixture dropping the
  new columns; `TestAnAttemptAndItsChecksReportTheSameWhere`,
  `TestAContinuationsAttemptsTakeTheirRunsNewWhere`,
  `TestARecordWithoutWhereReadsWithout`;
  `TestAnAttemptAndItsChecksRanWhereTheyReport`,
  `TestTheTaskReadReportsWhere`, `TestADeclinedRunsRowsSayNative`. By
  hand, the plan's Acceptance 2 on this build (on WSL and the Mac:
  `example-todo-app-tasks` run to its end with real agents, every task
  read and receipt `native`, `where_ran` holding `native` alone, and a
  copy of a data directory a version 6 build wrote opened at version 7
  with an interrupted run continued): not run yet; it waits on the live
  check with real agents on WSL and on the owner's Mac.

  PR-5 (#494): the Runtime's public fake and contract check, for another
  module's CI (the premium repository first). `exttest.FakeRuntime`
  passes every method a test has not scripted to a base (`SetBase`, the
  native Runtime for this machine's processes), each call recorded first,
  its `Name`, `Where` and `Takes` its own; `exttest.FakeTerminal` is a
  terminal over pipes for a scripted `StartTerminal`. C9's
  `exttest.Runtime` keeps its signature and checks what starts nothing:
  `Name` and `Where` valid and constant, `Takes` from 32 goroutines at
  once within `ext.TakesWait`. `exttest.RuntimeExec` starts a helper
  program through the Runtime (`exttest.RunHelper`, its modes documented
  in the package; a test binary is its own helper when its `TestMain` is
  given `exttest.HelperArg`) and holds it to the contract: a terminal in
  the directory given (the helper reads a word the check wrote there, so
  a tree mounted or copied passes) with exactly its `Env`, its output,
  input, a resize and its exit, `DirFile` still the caller's to close; a
  context ended before the call answered with its error and no
  `Terminal`, and one that ends after one, two or three looks at it with
  one of the two answers the contract allows; `Stop` asked (the helper
  exits 0 on the ask), forced once its context ends (under a grace longer
  than the wait after the end, so only the end can force it) or past its
  grace (the helper says it was asked and ignores it) and after an exit;
  `Run`'s argv never a shell, its directory and exact environment, its
  exit code, head, tail and log within `LogLimit`, `Started` once before
  any output, a timeout told from a cancel, an ended context; a `Started`
  that panics leaving `Run` and `Serve` as that panic with nothing left
  running (the helper, listening on a `Port`, answers a `Probe` before the
  panic and none after it); `Serve` started and stopped, and ended by its
  context ending once it runs; `Port` a number the helper binds, and
  `Probe` one try with no redirect followed and no request under an ended
  context. A `Terminal` or service a call hands back past the case's
  `Wait` is stopped, and `DirFile` closed only once the call has unwound.
  `RunAll`
  runs it with `WithRuntimeCase`'s case (variadic, so C9's callers
  compile unchanged) and fails a Runtime that is not the native one given
  none, naming the option; the native one with none runs its static
  checks alone. Tests: `TestTheContractHoldsForTheNativeRuntime`,
  `TestTheContractHoldsForTheFake` (with and without a base),
  `TestRunAllChecksTheRuntime` (nine Runtimes each breaking one rule),
  `TestRunAllTakesTheRuntimeCase`,
  `TestRunAllWithoutACaseRefusesAnotherRuntime`,
  `TestFakeRuntimeBasePassesUnscriptedCalls`, `TestFakeTerminalIsAPipe`,
  `TestFakeTerminalStopWaitsForAConcurrentEnd`,
  `TestALateTerminalIsStoppedAndItsDirFileKept`,
  `TestTheExecutionChecksParts`; C9's `TestSuitePassesEveryFake` passes
  the test binary's case, its fake given the native base.

  What was observed. By test (the Acceptance's first run):
  `TestAnAttemptAndItsChecksRanWhereTheyReport`,
  `TestAnAttemptAndItsChecksReportTheSameWhere`,
  `TestTheTaskReadReportsWhere` and the ledger's migration test (named
  `TestAVersion6DatabaseIsBroughtToVersion7`, the schema being 7) green
  in CI and on the Mac's row in PR-4's checks, and in PR-5's whole-module
  race run on Linux and on the Mac; the contract checks above green
  against the native Runtime on Linux and on the Mac. By hand, runs 2 and 3 (the example crew with real agents to its
  end on WSL and on the Mac, every `where` `native`, a version 6 ledger
  upgraded; a real agent's session, `conductor host` against a server on
  the same machine and the Windows desktop app, each as before) are not
  yet run: they need the owner's machines and the agents' logins there,
  and the item is Done once they are recorded here.
- **The extension seams: the `ext` and `app` packages, the free defaults
  and the eight interfaces wired in (Program items C1 to C9; #473 to #489,
  started 2026-10-31).** The plan is `docs/plans/ext.md` (PR #453), cut
  into seventeen PRs, one paragraph each below; each PR rewrites its own
  paragraph only, with what it shipped and its tests, and the last
  completes the entry with what was observed. Conductor is open core: this
  repository is the whole free product, and a paid feature is a provider
  that another module's `main` compiles in, backed by a hosted service.
  The free build registers nothing, so every seam runs its free default,
  which is what main did before the stream.

  PR-1 (#473, PR #514): `ext`, standard library only: the package
  documentation (what a provider is, that its `init` registers and does
  nothing else, how it starts, the guard's rules from its side, the API's
  stability); the registry (`Register…` for the six one-value slots and
  the two lists of at most `MaxPerList` (16), the accessors, `Registered`,
  `Freeze`, `Providers` with `All`, the eight kinds; a register panics on a
  nil value, a bad name, a second provider in a one-value slot, a repeated
  name in a list, a list past its bound, a name another value holds and
  after `Freeze`, and takes one value in several slots under one name);
  the eight interfaces and their records with JSON tags, bounds, waits and
  a `Valid` method on each record a provider hands the server (`RoomJoin`
  and `Entitlement` have none: no code of this repository takes them);
  `ICEServer.Valid` takes only STUN and TURN URIs WebRTC takes, and a TURN
  one only with a username and a credential, since one server Pion or a
  browser refuses fails the whole configuration; `Starter`,
  `Host`, their records and errors, declared for PR-4. `app` (`Run`,
  `Main`), and `cmd/conductor`'s `main` as `app.Main()`. Tests:
  `TestRegisterRefuses`, `TestRegisteredOrder`, `TestFreezeOnceAndCopies`,
  `TestAllListsEverySlot`, `TestRegistryConcurrent`,
  `TestRecordsRoundTrip`, `TestValid`, `TestRunVersion`,
  `TestPlainBuildRegistersNothing`, `TestExtBoundsAreTheServers` (each
  bound `ext` copies from `internal/proto` and `internal/crew` held to its
  source) and `TestExtICEServerValidAsPion` (a server `Valid` takes is one
  Pion takes). Nothing calls `ext` yet.

  PR-2 (#474): `ext/local`, the standard library and `ext` only: the free
  defaults, each an empty struct named `local`, safe for concurrent use,
  its doc comment saying what main does without it: `Identity`
  (recognises no token), `Router` (the empty route, keeping nothing it is
  told), `Continuity` (keeps nothing; `Restore` writes nothing and answers
  `ErrNothingToRestore`), `AllowAll` (every feature allowed, no limit, no
  end, "allowed: no entitlement source is registered") and `Media` (no ICE
  server, no room). `Fill` puts them in the identity, router, sync and
  media slots nothing is registered in, and keeps a registered provider,
  the lists, the runtime (its native default is C10's) and `All` as they
  are: the one place any code asks whether a provider is registered.
  Tests: `TestDefaults` (each answer, from 32 goroutines at once under
  `-race`) and `TestFill` (an empty set, a full one, a partial one), each
  checked to fail with its part broken. Nothing calls `Fill` yet.

  PR-3 (#475): `internal/cli` and `internal/api`: the composition root and
  the guard. `runServe` reads the registry once through the package
  variable `extensions` (`ext.Freeze`, replaced by tests), fills it with
  `local.Fill`, logs one line naming what is registered (nothing in a
  plain build) and hands it to `api.New` through `api.WithExtensions`;
  `runHost` closes the registry too. `New` gains a trailing `...Option`
  (every caller unchanged; without it, the free build) and wraps every
  provider, defaults included, in the guard: `extCall` (the wait, the
  caller's context, a recovered panic, the record's `Valid`, 16 calls in
  flight per provider and kind, a warn once a minute with the count since,
  nothing else kept) and `extQueue` (a ring that drops its oldest, drained
  in order by one goroutine, `DeliveryWait` per delivery, held for a
  `Starter` until its `Start` and for the others until `New` can no longer
  fail), ended and waited for by `Shutdown`. The guard answers copies,
  gives a provider copies of what it is asked, checks an answer inside
  the bounded call, reads a provider's error text only inside itself, and
  names providers from the registry's entries without asking them again. No seam calls a
  provider yet. Tests: `TestServeReadsTheRegistryOnce`,
  `TestHostClosesTheRegistry`, `TestNewWithoutExtensionsIsTheFreeBuild`,
  `TestWithExtensionsKeepsDefaults`, `TestExtCallWait`, `TestExtCallPanic`,
  `TestExtCallInvalid`, `TestExtCallInFlight`, `TestExtQueueDropsOldest`,
  `TestExtQueueOrder`, `TestExtQueueShutdown`, `TestNewFailingBeginsNoDrain`,
  `TestNewAsksNoNameAgain`, `TestExtErrorTextGuarded`,
  `TestExtCallCopiesAnswers`, `TestExtCallValidInsideTheCall`,
  `TestExtCallCopiesInputs`.

  PR-4 (#476): `internal/api` and `internal/cli`: `ext.Host` and the
  providers' `Start`. `runServe` calls `Server.StartExtensions` after
  `api.New` and before the listeners serve, on the maintenance context:
  `Start` once per distinct value that is a Starter, each try with a
  context and a `Host` of its own; until one succeeds the provider's
  slots answer their free defaults without asking it and its queues
  hold; a try that errs, panics or passes `StartWait` is given up (its
  context cancelled, its `Host` refusing) and tried again after a backoff
  of 1 s doubling to 5 minutes, never while the last try is unfinished
  (one that never returns is logged as late once a minute). A `Host`
  call under way when its try is given up ends then, before it acts (a
  submission is withdrawn as a revoked link's is: its text typed, the
  Enter left out and the turn held for a person); a
  sink's `Events` is read on its provider's own goroutine, never by
  `StartExtensions`; the switchyard's publisher is set before any
  provider starts.
  The `Host` (`internal/api/exthost.go`): `Launch` through `launchSaved`,
  moved out of `handleLaunchCrew` (the route and its tests unchanged),
  with the launch noted in the run's log; `Submit` of a line into a
  server session that shows no question, or of a line answering one
  through its claim (a choice's keys and hosted sessions refused until
  PR-9 and PR-10, a blank line always); `Notify` checked and refused for a provider whose sink
  takes provider notices (no sink is handed one until PR-7); `DataDir`
  under `<dataDir>/ext/`; `Log`. Tests: `TestHostLaunch`,
  `TestHostLaunchManaged`, `TestHostSubmitLine`, `TestHostSubmitAnswer`,
  `TestHostSubmitRefusesABlankLine`, `TestHostDataDir`, `TestHostNotify`, `TestStartOncePerValue`,
  `TestStartRetriedUntilItSucceeds`, `TestStartQueuesHeldUntilStarted`,
  `TestStartNeverOverlaps` (the clock driven through a seam, never
  slept), `TestStartNeverWaitsOnEvents`, `TestHostCallsEndWithTheirTry`,
  `TestHostSubmitGivenUpInItsPauseHoldsTheTurn`, `TestServeStartsProviders`;
  in `internal/session`, `TestAWithdrawnSubmissionIsWithdrawnAsARevokedLinksIs`,
  `TestAWithdrawnTypedLineIsHeldWhateverEndedIt`.

  PR-5 (#477): `internal/opencore`, standard library only: the open-core
  rules as a lint. `Check(root)` reads `go.mod`, a root `go.work` and the
  imports and build constraints of every `.go` file of the module with
  `go/parser`, whatever their tags, a symlinked file where its link stands,
  skipping `testdata`, `node_modules`, `vendor`, `internal/web/dist`,
  directories beginning with `.` or `_`, other modules and symlinked
  directories, and names each problem's rule, file and line:
  `private-module` (an import of a module of the `rocksolidlabs`
  organization other than this one, by path elements), `go-mod` (`go.mod`
  or `go.work` requiring, replacing on either side or naming as a tool such
  a module, replacing a module with a directory, or using a directory other
  than the root),
  `feature-tag` (a `//go:build` or `// +build` line naming anything but a
  GOOS or GOARCH of `go tool dist list`, `unix`, `cgo`, `gc`, `gccgo`, a Go
  version or a test tier, `recipes`, `pebble` or `network`; one that does
  not parse is refused too) and `ext-std` (a file under `ext/` importing
  anything but the standard library, told apart from a dotless module
  `go.mod` or `go.work` names, and `ext`'s own packages) and
  `unread-package` (an import of this module's package from a skipped
  directory, which the build compiles all the same). `make lint`
  runs `TestModuleKeepsTheRules` after `go vet`, so `make lint`, `make
  preflight` and CI's go job fail on a planted import, with no workflow
  change. Tests: `TestModuleKeepsTheRules`, `TestEachRuleCatchesItsPlant`
  (four fixtures under `testdata/`, an import of
  `…/conductor-premium/register`, a `go.mod` requiring
  `…/conductor-cloud`, a `//go:build premium` file and a file of `ext/`
  importing `internal/session`, each beside what its rule lets through,
  each yielding exactly its plant), `TestPlatformTagsMatchTheToolchain`,
  `TestFeatureTagRule`, `TestGoModRule`, `TestGoWorkRule`,
  `TestExtStdKnowsADotlessModule`, `TestCheckReadsWhatTheBuildCompiles`,
  `TestCheckSkipsWhatIsNotTheModule` and `TestCheckRefuses`, each checked
  to fail with its part broken.

  PR-6 (#478): api: the identity provider after the token chain; a
  principal's subject in receipts. `authenticate` reads the workbench
  token, each host token and the share links, and asks the identity
  provider only for a token the links answer unknown, so an expired or
  revoked link is refused as a link and the free path never waits on a
  provider; a session's agent token is checked before `authenticate` where
  both are taken, so it never reaches one either. The answer counts only
  through the guard, valid and with a grant: `admin` makes the caller
  what the workbench token makes it, `host` a host token's, at
  `GET /ws/host` too (`hostAllowed`, which replaces `hostTokenOK`). The
  token is never logged: an identity failure's warn line names its kind
  (`late`, `error`, `panic`, `invalid`, `busy`) and count, never the
  provider's words. `requireAdmin` puts the principal in the request's
  context and `actorOf` reads it, so the ledger's commands, Dispatch's
  operations and the reads of their receipts are kept under `admin` for
  the workbench token and `user:<subject>` for a provider's principal;
  nothing stored changes shape. Tests: `TestTokenChainUnchanged`,
  `TestProviderAskedLast`, `TestProviderPrincipal`,
  `TestProviderPrincipalInReceipts`, `TestProviderHostRegistration`,
  `TestProviderRefused`, `TestProviderSubjectsNeverCollide`,
  `TestProviderPlanApprovalIsTheOperators` (a provider's admin principal
  proposes a plan revision; its approval is refused `409 invalid` and the
  revision stays proposed), each checked to fail with its part broken.

  #560 (after PR-6, the owner's decision of 2026-11-01: revocation drops
  them): a provider's principal that holds a viewer's WebSocket (a server
  session's or a hosted one's) or `GET /api/events` keeps it only while the
  provider admits it. The connection's watch (`principalWatch`) asks the
  provider again every 30 s, through the guard with `IdentityWait` and call
  slots of its own (`identity-recheck`), and closes the viewer with
  `error{revoked}` and `4403` (`access revoked`), or ends the stream, once
  the provider answers in time that it no longer admits the token as that
  subject with the `admin` grant. An error, a panic, a late answer or one
  out of bounds ends nothing. The workbench token, the host tokens and the
  links have no watch, so a build with no provider asks nothing more.
  What the viewer has under way is withdrawn as a revoked link's is (the
  server session's subscription ends revoked, whatever it ended for
  first; a hosted viewer's queued frames are dropped and the host is sent
  its `viewer_leave` saying `revoked` at once, not when the viewer's
  connection has closed, and, its join saying `principal`, the host
  withdraws what it has under way as it loses its connection to the
  server, which may not have carried that leave), the stream's
  write under way is cut, and the app says "Your access to this session was
  revoked". A provider answers ok false only for a token it knows it no
  longer admits; one that cannot tell returns an error.
  Tests: `TestRevokedPrincipalLosesEventStream`,
  `TestRevokedPrincipalLosesViewer` (each for an answer of no principal,
  the `host` grant only, no grant, another subject; the
  host's leave, `revoked`, read with the viewer's close held, before
  the close's `access revoked`),
  `TestRevokedPrincipalsWaitingSubmissionIsWithdrawn`,
  `TestARevocationAfterAnotherEndStillRefuses`,
  `TestARevokedPrincipalsLeaveGoesAtOnce`,
  `TestOnlyAPrincipalsHostedJoinSaysPrincipal`,
  `TestAPrincipalsLineIsWithdrawnWhenTheConnectionIsLost`,
  `TestAPrincipalsViewerWaitsForTheServersWord`,
  `TestAPrincipalsCredIsKeptWhileHeld`,
  `TestRevokeCutsABlockedEventStream`, the closeReason vitest,
  `TestFailingProviderKeepsConnections` (error, panic, late, out of
  bounds) and `TestChainConnectionsUnwatched`, the waits driven through
  the server's clock seam, each checked to fail with the watch broken (one
  that never ends a connection, one that ends it on a failure).

  PR-7 (#479): `internal/api`: notification sinks over the event hub, the
  webhooks the first. The notifier (`notify.go`) takes the webhooks'
  place on the hub, so the hub's sinks stay in main's order (the
  notifier, then the run engine's `OnActivity`); within it the webhooks
  come first, in config order, then the providers' sinks, in registration
  order, each with a queue of `SinkQueue` (256) that never makes the hub
  wait and drops its oldest. An entry is typed once, its session looked
  up once when a sink wants it, and one `ext.Notification` queued for
  every sink whose `Events` is nil or lists the entry's event name or its
  own type; a provider's notice (`Host.Notify`) goes only to the sinks
  that list `TypeProvider`, never to a webhook. A webhook's body is
  rebuilt from the notification (`webhookBody`, main's `webhookPayload`,
  built once per entry), its ring now an `extQueue`, its bound, timeout,
  address rule, redirect rule and logs unchanged; a sink's `Events` is
  read once on its own goroutine, and what was queued before it was read
  is decided at delivery. A plain build adds no sink to the hub. Tests:
  every existing `webhooks_test.go` test, unchanged;
  `TestWebhooksUnchanged` (seventeen kinds of entry, of a session the
  registry holds and of one it does not, with and without a provider's
  sink beside: body, `X-Conductor-Event` and signature equal main's
  construction, kept in the test; every field of an entry survives its
  notification), `TestSinkGetsEveryAttentionEvent` (10 sessions, 1,000
  changes, three sinks, each's in order, none dropped),
  `TestBlockedSinkNeverHoldsTheHub` (a sink that never returns: the hub,
  the session, the webhook and the other sink go on, its 244 drops
  counted), `TestSinkEventsFilter`, `TestProviderNoticesCannotLoop`,
  `TestSinkPanicRecovered`, `TestSinksInMainsOrder`, each checked to fail
  with its part broken; `TestSinkFirstNotifyGetsFullDeliveryWait` (review
  round 1: a sink that is no `Starter` and whose `Events` is slow still
  gives its first `Notify` the whole `DeliveryWait`).

  PR-8 (#480): `internal/crew`, `internal/api`: context blocks in the task
  files; file touches to the context providers. The engine asks its
  context function for an attempt (`Engine.SetContext`) outside its lock,
  after the worktree and the project manifest and before the task files;
  the server's (`extcontext.go`) asks every context provider at once
  through the guard within `ContextWait`, keeps a provider's answer only
  when each of its first eight blocks is valid, names each block by its
  provider and leaves the last out past `MaxTaskContext` together, noting
  in the run's log how many and whose. The blocks are `task.json`'s
  `context` and `task.md`'s Context section (each body inside a fence
  longer than any run of backticks in it), cut first, the last first, into
  `task-more.json`; with none the files are byte for byte main's, against
  goldens written by main's `fitTaskFile` in the PR's first commit. The
  touch sink hands every provider the `file` entries of server and hosted
  sessions, paths absolute by the session's rule (`signal.HostAbs`
  exported), a server session's denied paths (`Local.Denied`) left out,
  each provider's queue of `TouchQueue` dropping its oldest. Tests:
  `TestTaskFileByteIdenticalWithoutContext` (seven goldens),
  `TestTaskFileContextSection`, `TestContextCutFirst`,
  `TestEngineAsksContextOutsideTheLock`; `TestContextInTaskFile`,
  `TestContextBounds`, `TestContextLateOrFailing`,
  `TestTaskContextServesTheBlocks`, `TestTouchesReachProviders`.

  PR-9 (#481): session, api: Local.AnswerAs and the decision router over
  needs_input. `Local.AnswerAs(ctx, question, input, Actor)` writes a
  choice's keys as `AnswerInput` does, through the same writer, guards
  and claim, with no subscription behind it (`input()` takes who types,
  a viewer or an actor), and only keys that are the shown question's own
  choice (`ErrNotAChoice` otherwise, checked as the keys are queued and
  as the writer takes them); the answer is recorded under the actor's
  name. `session.Info.Kept` (never on the API) lists the questions the
  session keeps without showing them, at most two, read in the same lock
  acquisition as the attention. The router (`internal/api/router.go`):
  a dirty set of session ids fed by the change hooks, 16 workers, one
  `Info` per read; each question routed once, an empty route recording
  nothing, destinations one `routed: …` status entry, an answer applied
  once through `submitTo` (the function `Host.Submit` now uses, which
  takes a choice's keys for server sessions), a person's earlier answer
  winning; resolutions told in order from a list that drops nothing;
  at most 64 ids kept per session and 1,024 routed and untold server-wide,
  past which a question is skipped. Review round 1: a session tells every
  change of what it keeps through `OnChange` (keys that let the agent's
  own question go, a held turn's question let go by the agent or by keys);
  a choice's keys whose write has begun answer `ErrSubmitPending`
  (`pending` through `Host.Submit`) rather than a refusal; a question the
  guard never gave the provider (its call slots busy) is skipped, never
  told; a resolution being told no longer counts against the session's 64.
  Review round 2: the question shown, asked again as the agent's own in
  place of the one set aside, tells that change too; the agent's own
  question held over and gone with a hold that a question on the screen
  ended is kept no longer (it can show again nowhere), so it is resolved.
  Tests: in `internal/session`
  `TestKept`, `TestKeptReadWithTheAttention`, `TestKeptChangesAreTold`,
  `TestAnswerAsChoice`, `TestAnswerAsOnlyChoices`, `TestAnswerAsHeldTurn`,
  `TestAnswerAsAgainstAViewer`, `TestAnswerAsPending`,
  `TestAnswerAsWithdrawn`, `TestAnswerAsRecordsTheName`; in
  `internal/api` `TestNoRouterHumansAnswer`, `TestRouteAppliedOnce`,
  `TestPersonAnswersBeforeTheRoute`, `TestRouteRecorded`,
  `TestRouteBounds`, `TestResolvedOnce`,
  `TestRouteOncePerQuestionSetAside`,
  `TestResolvedOnWithdrawalWithNoActivity`,
  `TestResolvedAfterABurstOfOtherSessions`,
  `TestRouteOncePerQuestionSetAsidePastTheBound`,
  `TestResolvedThroughABlockedConsumer`, `TestRouteSkippedAtTheBound`,
  `TestRouterNeverResolvesARestoredQuestion`,
  `TestResolvedWhenAnsweredInTheTerminal`,
  `TestAnsweredInTheTerminalNeverRouted`,
  `TestRouteNeverSentNeverResolved`,
  `TestResolvedWhenTheTerminalLetsTheOwnQuestionGo`,
  `TestRouteHeldTurnKeepsBoth`,
  `TestResolvedWhenTheShownQuestionIsAskedAsTheOwn`,
  `TestResolvedWhenTheHoldEndsUnderAScreenQuestion`,
  `TestHostSubmitChoicePending`,
  `TestHostSubmitChoiceGivenUpIsWithdrawn`, each checked to fail with its
  part broken; `TestHostSubmitLine` now answers a choice's keys.

  PR-10 (#482): proto, hostagent, signal, api, web: answer_as, a routed
  answer for a hosted session. One host control message, server to host,
  `answer_as{question, input?, text?, byName, bySubject?}` (`HostAnswerAsMsg`,
  `Valid` holding every field to its bound, exactly one of input and text,
  under 25 KB at its largest), the register's `answerAs` and the host's
  `attention` gaining `kept` (at most two ids, a message past that dropped
  whole), in `internal/proto`, `web/app/utils/protocol.ts` and
  `docs/protocol.md` together. `conductor host` says `answerAs`, sends
  what its session keeps with every attention (a change of either told,
  the pair resent together by a retry) and applies an `answer_as` off its
  control loop through one queue per connection (four held, a fifth
  dropped and logged, one goroutine, each within the reply's deadline,
  ended with the connection) as `Local.AnswerAs` or `Local.Submit` with the
  question; a server's uplink to a switchyard says none, sends no `kept`
  and drops an `answer_as` unread. The hub's copy takes attention and
  `kept` from one message (`HostAttentionKept`); `HostedSession.AnswerAs`
  sends only to a host that said so. `Host.Submit` and the router send a
  hosted session's answers there (`sent`); the router routes a hosted
  session only when its host said `answerAs` and only off a switchyard,
  judging `HostView`, the host's own last report: a change the server
  forwards shows in the listing at once, and judged from it a question the
  host still showed read as set aside before the host said it kept it,
  which `TestHostedSetAsidePastTheBound` found; a host back without
  `answerAs` has its routed questions still resolved, none of its new
  ones routed. A provider's answer under a context already ended sends
  nothing. A connection's end withdraws its routed answers before it lets
  its viewers go. Tests: in `internal/proto`
  `TestHostAnswerAsBounds`, `TestRegisterAnswerAs`,
  `TestHostAttentionKeptBounds`; in `internal/hostagent`
  `TestAnswerAsApplied`, `TestAnswerAsInvalidDropped`,
  `TestAnswerAsNeverInTheControlLoop`, `TestAnswerAsQueueBounded`,
  `TestAnswerAsWithdrawnBeforeItsConnectionsViewers`,
  `TestSwitchyardAnswerAsRefused`, `TestKeptSent`,
  `TestKeptSentWithItsAttention`; in `internal/signal` `TestHostedAnswerAs`,
  `TestHostedKept`, `TestHostViewIsTheHostsReport`; in `internal/api`
  `TestRoutedAnswerReachesAHostedSession`, `TestOlderHostUnsupported`,
  `TestHostedSetAsidePastTheBound`,
  `TestHostedAnsweredInTheTerminalResolved`,
  `TestSwitchyardNeverRoutesAHostedSession`,
  `TestHostedAnswerHonoursItsContext`,
  `TestHostedResolvedAfterAnswerAsWithdrawn`.

  PR-11 (#483): store, ledger, api: the sync hooks after every local commit.
  Three hooks, each called under the lock that orders its commits, right
  after the commit, for an observer that only queues: `store.Observe`
  (inherited by every `Sub`, made before or after; one mutex and sequence
  shared by the store and its `Sub`s around each rename or remove, the
  temp file written and synced outside it; `Event{Op, Path, Seq}`, never
  bytes, never for a failed write), the ledger's `OnCommit` (the run's
  pointer read in the transaction with its new revision, `Recover`'s
  transitions included, and the pointer of a run a continuation marked,
  whose revision the mark bumps, so each state of a run told has a
  revision of its own)
  and `OnPrune` (with the pruned row's last revision, the delete told at
  the one after, so a store ordering by revision never takes it as
  stale), and Dispatch's `OnCommit` (`OnChange` unchanged); with
  `store.OpenDoc` (a regular JSON document, read-only through the store's
  directory as a root), `ListDocs`, `ledger.Pointer` and `Pointers` (paged)
  and `dispatch.Head`. `api.New` installs them before its first write. The
  sync adapter (`internal/api/sync.go`) sends the allowlist (the catalog
  masked, every env value `catalog.RedactedValue`; the crews; the runs'
  records; the runs' pointers; a reference to each Dispatch entity a
  commit changed) from a pending set of one entry per document, delivered
  as it is then, whole, in parts of 1 MiB from one open file past that,
  leaving the set only when acknowledged whole and tried again whole after
  a backoff of 1 s doubling to 5 minutes, and begins every epoch with a
  replay of the whole state (at the drain's start, when the set would pass
  65,536, and once a ledger that waited for its owner lock takes it), its
  marker put in the set under the lock that empties it, its `replayed`
  told once every document of it was acknowledged; a ledger whose file is
  there but cannot be read fails the replay's listing, tried again after
  the backoff, and is never read as holding no run (`ledger.NoDatabase`);
  with a ledger or Dispatch whose `Open` failed, no replay ends with
  `replayed`.
  No schema change. Tests: `TestObserveAfterRename`,
  `TestObserveInheritedBySub`, `TestPlainFileNoBytes`,
  `TestObserveInCommitOrder`, `TestListDocs`; `TestOnCommitAfterCommit`,
  `TestOnCommitInOrder`, `TestOnPrune`, `TestPointersPaged`,
  `TestNoDatabase`; Dispatch's
  `TestOnCommitInOrder`; `TestSyncAllowlist`, `TestSyncAfterLocalCommit`,
  `TestSyncReplayAtStart`, `TestSyncOverflowReplays`, `TestSyncPendingOnce`,
  `TestSyncRetriesAFailedDelivery`, `TestSyncReplayedWaitsForEveryDoc`,
  `TestSyncLargeDocInParts`, `TestSyncEpochAcrossRestarts`,
  `TestSyncDefaultKeepsNothing`, `TestSyncCatalogMasksEnv`,
  `TestSyncStartupCommits`, `TestSyncCommitAsAReplayBegins`,
  `TestSyncUnreadableLedgerIsNotEmpty`,
  `TestSyncReplaysWhenTheLedgerIsOwnedLate`,
  `TestSyncPrunedRunDeletedAtANewerRevision`,
  `TestSyncUnopenedStoreKeepsWhatTheSyncStoreHolds`. The order tests hold the first commit after it
  lands with a seam and check its lock is still held; the backoff runs on
  a clock the tests drive.

  PR-12 (#484): export, ledger, dispatch, api: the export archive, GET
  /api/export and the restore installer. `internal/export` (new) writes
  the data directory as one zip archive (`Write`: the runs' records, then
  the ledger's snapshot, then Dispatch's with the attachment files its live
  rows and launch pins require, read from the snapshot and taken again, at
  most three times, when one went meanwhile, then the other files, never a
  run's record written after the records' copy, then
  `conductor-export.json`, format 1, every file with its size and SHA-256
  and what was left out and why), the catalog resolved against the
  configuration (`ResolveCatalog`), so the archive's agents launch with no
  config; one table (`leftOut`) for what an export leaves out and a
  restore refuses; of two paths one name to a filesystem that folds case
  or trailing dots, the lower-case one taken and the other left out; `Fresh`, `Reserve`/`Release` (`restore.lock`,
  exclusive, 0600, the pid and the process's start), `Install` (under its
  caller's reservation; every check before a byte is written; staged in
  `.restore-<random>` through an `os.Root`, files 0600, directories 0700,
  every file and directory synced, a failed sync refusing it;
  Dispatch's staged database checked for every file its live rows name;
  no two paths one name to a filesystem that folds case or trailing dots;
  renamed into place by a rename that refuses a name already there
  (`RENAME_NOREPLACE` on Linux, `RENAME_EXCL` on macOS, `MoveFileEx`
  without replace on Windows; elsewhere a file linked and a directory's name
  taken with `mkdir` before the rename over it), never over anything,
  `hooks/` moved aside, the data directory synced last, a failure reported) and
  `Restore`. The ledger and Dispatch gain `Snapshot` (VACUUM INTO on the
  open connection, under the store's lock) and `SnapshotFile` (a
  read-only connection, no server running), the ledger `Held`, Dispatch
  `SnapshotHashes` and `AttachmentPath`. `GET /api/export` (admin, a
  switchyard's too) streams the archive, and aborts the response when it
  fails after its first byte. No new dependency, no schema
  change. Tests: `TestRoundTrip`, `TestExportLeavesOut`,
  `TestRestoreRefuses`, `TestRestoreStages`,
  `TestExportRecordsBeforeTheLedger`, `TestReserve`,
  `TestInstallUnderItsCallersReservation`, `TestExportKeepsCatalogEnv`,
  `TestExportResolvesInheritedEnv`, `TestRestoreRefusesReservedPaths`,
  `TestRestoreNeverRenamesOver`,
  `TestExportAttachmentSweptAfterTheSnapshot`,
  `TestExportAttachmentStillMissing`,
  `TestRestoreRefusesAMissingAttachment`,
  `TestExportNeverTakesARecordAfterTheLedger`,
  `TestRestoreRefusesAnAttachmentNotItsName`,
  `TestRestoreCancelledWithinAnEntry`, `TestRestoreRefusesAliases`,
  `TestRestoreNeverRenamesOverANameMadeMeanwhile`, `TestRenameByHand`,
  `TestExportLeavesAliasesOut`, `TestRestoreDirectorySyncFails`; the ledger's
  `TestSnapshotWhileWriting`, `TestSnapshotFileReadOnly`, `TestHeld`;
  Dispatch's `TestSnapshot`, `TestSnapshotFile`, `TestSnapshotHashes`;
  the API's `TestExportRoute`, `TestExportCutShortFails`. The by-hand export and restore on two
  machines waits for PR-13's commands.

  PR-13 (#485): cli: conductor export and conductor restore.
  `internal/cli/export.go` (new): `conductor export` asks the running
  server (`GET /api/export`; the server and the token as `conductor up`
  takes them, a plain server on another machine refused without
  `--insecure`; no bound on the download but the person's Ctrl-C), or with
  `--data-dir` reads a data directory no server runs on, holding its
  reservation while it reads (refused while `restore.lock` is held, while
  its ledger's owner lock is, checked under the reservation, or when it
  holds no server data; the databases through read-only snapshots, the
  catalog resolved against `config.Load(--config)`), and writes `--out`
  (default `conductor-export-<UTC time>.zip`, 0600, `O_EXCL`, never over a
  file, and with `--data-dir` never inside the directory it reads, by
  identity, a link followed by `..` taken where the system takes it and
  the archive created through the directory checked; `--data-dir` itself
  resolved once, as the system resolves it, a `..` after a missing child
  refused, and that one directory checked, reserved and read),
  kept only once it ends in its manifest, and says on stderr that the
  archive holds the agents' env values. `conductor restore FILE` goes into
  `--data-dir` or the directory `serve` would use (`config.Load`, then
  `ResolveDataDir` with its legacy rule and notice), printed first, and
  installs under one reservation; `--provider` takes the reservation and
  checks `Fresh`, asks the sync slot alone (`local.Fill(extensions())`) for
  its copy into a temporary file beside the data directory, giving it
  `ext/<name>` (0700), on a goroutine of its own with no guard's wait,
  counts the bytes as they arrive, and installs under the same
  reservation; the free default answers that there is nothing to restore,
  and nothing changes; a provider's `Restore` that ends its goroutine by
  `runtime.Goexit` ends the command too. A refused restore removes the
  data directory and every directory above it that it made.
  `runServe` takes the reservation before `store.Open` and lets it go once
  `api.New` has returned. `export.Reserve` names its holder (restore,
  serve, export) and keeps `restore.lock` locked (flock) while held: a
  file no process holds that a killed serve or export left is taken over,
  a cut-short restore's still refuses. The usage text,
  the completion table (restore's argument completes as a file) and the
  README's "Export and restore" gain both. Tests:
  `TestExportThroughTheServer`, `TestExportThroughTheServerCutShort`,
  `TestExportOffline`, `TestExportOfflineRefusesNoServerData`,
  `TestExportOfflineOutsideTheDataDir`, `TestExportOfflineLinkThenDotDot`,
  `TestExportOfflineDataDirAsTheSystemResolvesIt`,
  `TestExportOfflineHoldsTheReservation`, `TestExportNeverOverwrites`,
  `TestExportSaysEnvIsKept`, `TestExportOfflineResolvesCatalog`,
  `TestRestoreInstalls`, `TestRestoreRefusesServerData`,
  `TestRestoreDataDirAsServe`, `TestRestoreReplacesHooks`,
  `TestServeRefusesWhileRestoring`, `TestRestoreRefusesWhileServeStarts`,
  `TestServeAfterAKilledServesReservation`,
  `TestRestoreFromProviderStreams`, `TestRestoreFromProviderEndedShort`,
  `TestRestoreFromProviderHoldsTheReservation` (as the download starts,
  between it and the install, between two of the install's renames
  through `export.BeforeRename`, and after the last),
  `TestRestoreFromProviderGoexit`, `TestRestoreFromProvider`;
  `TestReserveTakesOverAKilledServesOrExports` in `internal/export`;
  `TestCompletionCompletes` and `TestCompletionSpecMatchesEveryFlag` cover
  the two commands. The by-hand export on one machine and restore on
  another is C6's acceptance, after this merges (PR-17 records it).

  PR-14 (#486): `internal/opencore` and `CONTRIBUTING.md`: no entitlement
  call site outside `ext`. `CONTRIBUTING.md`, Rules for code, says that code
  of this repository never asks the entitlement source whether a feature is
  allowed, only the paid providers do, outside it. The lint's rule
  `entitlements` makes CI's go job fail on one: outside `ext/`, a file the
  binary compiles naming `ext.EntitlementSource`, `ext.Entitlement`,
  `ext.Entitlements`, `ext.RegisterEntitlements` or `ext/local`'s
  `AllowAll` under any import name, dot-importing `ext` or `ext/local`, or
  calling, or taking the value of, a method named `Entitled` whatever its
  receiver (a provider reached through `Providers.All` and asserted to an
  interface of the file's own is caught so). Unlike the other rules, which
  still read imports and build constraints only, it parses the files it
  reads whole. A `_test.go` file is no part of the binary and may name the
  source, as `cmd/conductor`'s `TestPlainBuildRegistersNothing` and the
  start-up's entitlement-only provider in `internal/api` do; the plan's
  rule did not say so, and without it the module fails its own lint. Tests:
  `TestEachRuleCatchesItsPlant` with the `entitlements` fixture (an
  `Entitled` call through the registry's entries, beside `ext/` naming and
  calling the source, a `_test.go` fake and a capabilities listing by
  kind, the only problem the plant), `TestEntitlementsRule` (each of the
  five names plainly imported and under other names, a dot import of
  either, a blank one allowed, a call through parentheses, a method value,
  a `windows`-only file read all the same, each problem's detail) and
  `TestModuleKeepsTheRules` with the rule (the module clean), each checked
  to fail with its part broken.

  PR-15 (#487): `internal/api`: the four ICE sites through the media
  provider (C8). `iceServersFor` (`media.go`) answers every configured
  server first, as main sends it, never counted or cut, then the media
  provider's through the guard (`ICEWait`, each `Valid`, the first eight
  of more), so a late, failing, panicking or invalid provider adds none and
  the free default adds nothing. A hosted viewer's welcome (asked with the
  session, the viewer's role and its id), a host's `registered` (its
  session) and the paste answerer's servers (the session and the role) go
  through it; `GET /api/ice` too, as the offer, for which the provider is
  never asked: it answers the configured `stun:` and `stuns:` URLs byte
  for byte as main does, never a `turn:` URL, a user name or a credential.
  A welcome keeps as many of the provider's servers as leave it one
  CONTROL frame (8 KiB), the last dropped first; `Room` has no caller yet
  (CL1's). A switchyard's open host, registered with no token, and its
  session's viewers are handed the configured servers alone, the provider
  never asked for them (review round 1: nobody authenticated that host,
  as nobody authenticates `GET /api/ice`). A viewer whose link is revoked
  or expires while the provider answers is never sent the welcome or its
  servers: the ask is canceled with the viewer and it is closed with its
  reason (review round 1, Codex). Tests: `TestICEStaticUnchanged` (STUN only, STUN with a TURN
  server and its credential, nine and twenty configured servers, with no
  provider and with one adding eight: the four sites main's, the
  provider's after), `TestICEOfferNeverAsksTheProvider`,
  `TestMediaServersReachViewersAndHosts` (the servers and the request each
  site asks with), `TestICENeverLeaksCredentials` (the route and the log),
  `TestMediaBounds` (late, failing, panicking and five kinds of invalid
  server add none; nine cut to eight; a welcome within its frame, the
  configured servers never cut), `TestRoomDefault`,
  `TestICEOpenHostsNeverAskTheProvider` (an open host and its viewer get
  the configured servers and the provider is asked nothing; a tokened
  host on the same switchyard and its viewer get the provider's),
  `TestICEViewerRevokedWhileTheProviderAnswers` (the ask canceled by the
  revoke, no welcome, closed as revoked); each fails with its part
  broken.

  PR-16 (#488): api, web: GET /api/capabilities and the app card's
  Extensions row (C9). `internal/api/capabilities.go`: `GET
  /api/capabilities`, admin, answers `{providers: [{kind, name, state}]}`,
  one row per entry of `Providers.All` (the entitlement source's slot by
  kind and name only), `state` `ready` once the provider's `Start` has
  succeeded or for one that needs none, `starting` until then (the start
  state's word, `started` since PR-4, renamed `ready` as the plan names
  it); a plain build answers `{"providers": []}`, and no provider is asked
  anything to answer. The web app's first reader of it:
  `web/app/utils/capabilities.ts` (`has`, true only for a kind with a
  provider ready, `extensionsWords`, an unknown state taken for
  `starting`), `web/app/composables/useCapabilities.ts` (read after the
  first paint of a reader, kept while none is `starting`, read again while
  one is, 2 s after the last reply doubling to 60 s, only while a reader
  is mounted, forgotten with the workbench token, a reply on its way for
  the old token dropped), and Settings → The app's **Extensions** row
  (`data-about-row="extensions"`). Tests: `TestCapabilitiesPlainBuild`
  (`{"providers":[]}`, no token and a host token refused),
  `TestCapabilitiesNamesProviders` (a provider in two slots starting before
  its first try and after one failed, ready once a try succeeds, with no
  restart; an entitlement-only provider, a context provider and a sink
  ready from the first), `TestCapabilitiesReplyBounded` (the fullest
  registry within 8 KiB); vitest `utils/capabilities.test.ts` and
  `composables/useCapabilities.test.ts` (fake timers: re-read while
  starting and not after, the waits 2, 4, 8, 16, 32, 60, 60 s, a failed
  read keeping what is known, no re-read without a reader, the token's
  change dropping the cache and a late reply); Playwright
  `settings.spec.ts` (the row on the plain e2e server, and a route answered
  through `page.route` starting then ready, the second request waited for,
  the row ready with no reload and the same token).

  PR-17 (#489): `ext/exttest`, the standard library, `ext` and `ext/local`
  only: a fake per interface and for `ext.Host`, each safe for concurrent
  use, each that records with `Changed` (closed at its next record) and
  `Await`, so a test waits on what a fake was given: `FakeIdentity` (tokens
  to principals, never the empty one; `Remove` a revocation),
  `FakeRouter` (records decisions and resolutions, answers the route
  scripted for a question), `FakeContext` (records touches and queries,
  answers scripted blocks), `FakeSink` (records; `Block` holds each
  `Notify` until let go or its context ends), `FakeContinuity` (records
  docs; `Restore` writes a scripted archive or streams a download through
  a client it is given), `FakeEntitlements` (nothing allowed until set),
  `FakeMedia`, `FakeRuntime` (a `Where`; C10 adds its methods) and
  `FakeHost` (records every `Launch`, `Submit` and `Notify` with scripted
  answers, the record and a callback each holding a copy of the request,
  refuses what the records' `Valid` refuses with
  `ext.ErrRefused`, a `t.TempDir()` as `DataDir`, a logger into the
  test's log, `Block`, and `Close`, after which every call answers
  `context.Canceled`). The `Network` a provider under test is built with
  (`DialContext`, `Transport()`) records every dial and request with its
  context, refuses one under the context of one of the suite's calls
  (`ErrOnCallPath`) and, blocked, holds every one on a gate until it is
  let go or its context ends, and lets no byte cross a connection
  `DialContext` made, however long before (a gRPC or websocket client's
  round trip on a held connection waits too) until it is let go, closed
  or its deadline passes, as `net.Conn`'s; a request is recorded by
  its scheme, host and path, never its query or user information. One
  check function per interface,
  `Identity`, `Router`, `Context`, `Sink`, `Continuity`, `Entitlements`,
  `Media`, `Runtime` and `Starter`, each taking an `exttest.T` and the
  `Network`, and `RunAll(t, n, ext.Providers, ...RunOption)`, over the
  typed slots and every entry of `All`, each value once per kind, then
  `Starter` once per value that is one (none with `Started()`, for values
  already running: `Start` is checked with `Starter` on a value never
  started); its checks by kind are one table
  (`byKind`) a ninth interface joins with a row, and an entry of a kind
  no row knows fails. Article 8 is checked by the network, never a clock:
  every call is made with the network open, from 32 goroutines at once
  for the methods that must be safe for concurrent use, then with it
  blocked and with a cancelled context, and fails on a dial or request
  under its context or on not returning within the wait the server's
  guard gives that method, `Name` among them; each `Route` is given a
  question of its own, each resolved once, and `Notify` a notification of
  each event the sink's `Events` lists, as the server types it; `Restore`
  alone may use the
  network on its path, must return its context's error once that ends
  while its download waits on the gate, and fails a write made after it
  returned whenever the suite sees it; `Starter` goes on only once the
  closed host's refusals have reached the provider; Identity's tokens are
  never printed, `[token]` standing in for them as they are and escaped,
  and a URL in a check's words is shown by its scheme, host and path. The package
  documentation says how a provider's repository runs the suite in CI, with its service reachable
  and unreachable, and how a new interface joins it. Tests:
  `TestFakes` (each fake, `FakeHost` and `FakeRuntime` among them, and all
  of them from 32 goroutines under `-race`), `TestSuitePassesEveryDefault`
  (`RunAll` over `local.Fill(ext.Providers{})` and over every default as an
  entry of `All`, the entitlement source's among them, and each check
  alone), `TestSuitePassesEveryFake` (every fake, and a provider that
  fetches its keys through the `Network` on a goroutine its `Start` began),
  `TestSuiteCatchesABreach` (a dial under the call's context, a wait on
  the network under a context of the provider's own, ok for the empty
  token, nine blocks, a `Start` waiting on its host, a route its decision
  does not offer, a panic, `Events` that change, new or in place, a round
  trip over a connection held from before the call, a `Name` that asks
  its service, a `Restore` that writes once its context ends, a round trip
  only for the event a sink takes, a route fetched the first time a
  question is routed, a bad name,
  a nil provider: each failing check named through a recording
  `exttest.T`), `TestRunAll`, `TestRestoreMayStream` (a `Restore`
  streaming from an `httptest` server through the `Network` passes, ends
  with its context's error while the gate is shut, and one answering nil
  then fails), `TestRestoreEndedByADeadline`, `TestBreachWordsKeepTokens`,
  `TestStarterDeliversTheRefusals`,
  `TestNetwork` and `TestNetworkHoldsAConnection`, each checked to fail
  with its part broken; benchmarks of
  the defaults and the fakes measure a call's time, which no check does.

  What the stream observed, item by item (PR-17, 2026-11-02). C1: main's
  CI run 41383344892 (at c045df68, Go 1.26.10) passed, in its go job,
  `cmd/conductor` (`TestPlainBuildRegistersNothing`: a plain build's
  registry is empty), `ext`, `ext/local` and `internal/opencore`
  (`TestModuleKeepsTheRules` in `make lint` and in the race suite,
  `TestEachRuleCatchesItsPlant` in the latter), as run 41224370513 did on
  PR-1's merge (63375be5); by hand on the WSL box, `conductor serve` built
  at 8cf30cc5 (`make build-go`) on a scratch data directory logged no
  extension line and served the workbench as before. C2, C3, C4, C5, C7
  and C8: the tests their acceptance names passed in that same go job,
  the whole race suite green. C6, by hand on 2026-11-02 (05:53 to 05:58
  UTC), the commit 8cf30cc5 (`conductor v0.7.0-rc.18-700-g8cf30cc5`) on
  both machines: on the WSL box (Linux 6.18 under WSL2, amd64), a server
  with the e2e stub agents (`web/e2e/conductor.e2e.json`) and a scratch
  repository, a crew of two members and two tasks whose managed run
  succeeded (`build` at its second attempt, its check failing the first;
  `docs` at its first), and a Dispatch project with two tickets and a
  53-byte text attachment on the first; `conductor export --server
  http://127.0.0.1:<port> --out conductor-export.zip` (the workbench token
  in `CONDUCTOR_WORKBENCH_TOKEN`): 24 files, 32,755 bytes, six left out
  (the databases' `-wal` and `-shm`, `runs/owner.lock`,
  `dispatch/attachments/tmp/`); the server stopped; the archive copied by
  `scp` to the Mac (macOS 27.0.1, arm64; the binary cross-built with
  `GOOS=darwin GOARCH=arm64 make build-go`), its SHA-256 the same there;
  `conductor restore --data-dir <an empty directory> conductor-export.zip`:
  24 files restored; `conductor serve` on it; and in Chromium 1117
  (headless, through an `ssh -L` tunnel), as on the WSL box before the
  export: the crew's page, the run's Tasks view read from the ledger
  (`build` succeeded by attempt 2 at commit 0274a7b896d8, `docs` by
  attempt 1 at c3592e8a34b9), both tickets in the project's list, the
  first's page naming its attachment, and the attachment's bytes (53, the
  same SHA-256). The crew's working directory and its stub agents belong
  to the WSL box (the configuration, not the data directory), so the Mac's
  crew page says the directory does not exist there and the agents are
  not in its catalog, as it should. C9: Settings → The app's
  **Extensions** row read "None: the open-source feature set" in that
  browser on both machines' plain builds, `GET /api/capabilities`
  answering `{"providers":[]}`; PR-16's Playwright spec reads the row on
  the e2e server in CI; and `TestSuitePassesEveryDefault` passed in this
  PR's own CI (run 41399105691, the go job at the merge of 0db9005b into
  its base, Go 1.26.10: `ext/exttest` ok) as under `-race` here, every
  default passing the contract suite. With C1, the two clauses of the R0
  gate this stream owns are observed: a plain build registers nothing,
  and every default passes the contract suite.
- **The foundations together on main, and where release candidates come
  from (#851, 2026-11-12).** What was observed of the R0 gate as a whole
  for `main` at 40eccb5f (the merge of PR #844), in its CI run
  43196571406 (a push to `main`, Go 1.26.11). A plain build registers no
  provider and is the free binary: the extension seams' entry above
  observed it (C1 and C9). Every default passes the contract suite: the
  run's go job passed `ext/exttest`, the package of
  `TestSuitePassesEveryDefault`, in the whole race suite. The server
  matrix and the desktop smoke are green on that commit, each job's
  conclusion as GitHub gives it: `build-matrix (linux, amd64)`,
  `build-matrix (linux, arm64)`, `build-matrix (darwin, amd64)` and
  `build-matrix (darwin, arm64)` success, `desktop-smoke` success. The
  sign-off check, `dco`, is success in the same run, as are its other
  jobs: `go`, `web`, `e2e`, `desktop-test (ubuntu-latest)`,
  `desktop-test (macos-latest)`, `desktop-test (windows-latest)`, `vuln`,
  `pebble` and `required-checks`. A decision of the maintainers on
  2026-11-12: release candidates keep coming from this repository's
  `release.yml` until the official build is published; `v0.7.0-rc.23` is
  the first cut under it, published as a pre-release on 2026-11-12, its
  tag at 40eccb5f, with 20 assets, by the second attempt of the release
  workflow's run 43226977986. That run's first attempt failed in its
  `go` job on one flaky test, `TestWriteTable` in
  `internal/tracker/github` (being fixed under #281), and built nothing;
  its second attempt passed every job. Open, not observed yet: the
  Runtime layer's run in the Windows desktop app, which the Runtime
  seam's entry above counts among its by-hand runs not yet run.
- **The identity provider and the uplink: the host token, a credential
  that fails closed, host connections rechecked and renewed (#775,
  2026-11-10).** The plan is `docs/plans/identity-uplink.md`. What a build
  with a registered identity provider shows:
  - The configured host token (Settings' Host token on a server that
    publishes to a switchyard, `conductor host --token`) is handed to the
    identity provider alone (`ext.Host.HostToken`), with the kind of binary
    that runs it (`Mode`: `server`, `switchyard` or `host`);
    `conductor host` starts the provider before it registers, its
    directory under `$XDG_STATE_HOME/conductor/ext/<name>` (or
    `~/.local/state/conductor`), marked so no export takes it and refused
    to every session's files. A deny list names both places, the one its
    own process's `XDG_STATE_HOME` gives and the default: a host started
    with `XDG_STATE_HOME` set to a place a server's environment does not
    name keeps its provider's state where that server's sessions are not
    refused it.
  - The uplink presents what the provider chooses, asked through a guard
    at every registration (`hostagent.UplinkCredential`): a token the
    provider owns, or may own (its answer late, panicking or busy), is
    never presented, in no header, no `host_token` and no log. The
    provider's credential when it gives a valid one in time; else, for a
    token it owns, nothing: the session registers as an open host, or is
    refused where the switchyard admits none (a server's publication is
    then owed and the next Share publishes it; `conductor host` tries
    again for two minutes); for a token it does not own, the token as
    before. Such a registration follows no redirect, and to a server
    reached without TLS it takes no proxy.
  - A host connection the provider admitted is asked about again every
    30 s and closed `4403 access revoked` once it no longer admits it; its
    `registered` says `renews`, and a replacement credential reaches the
    switchyard as `host_token` on the live connection, taken only for the
    same subject with the host grant. Every other outcome closes the
    connection, and the host registers again as after any drop; a host
    that comes back with nothing is an open host, its links held to the
    open-host bound (#803).
  - Settings → The app shows an **Identity** row, "cloud: signed in as Ana
    · workspace Acme", from the provider's detail on its
    `GET /api/capabilities` row (never in the guide's rows).
  A build with no provider registered shows and does nothing new: the
  configured token is presented as before, nothing is rechecked, no row
  appears, and `GET /api/capabilities` still answers `{"providers": []}`.
  The Go race tests (`TestOwnedTokenNeverPresented`,
  `TestHostTokenRenewalSameSubjectOnly`, `TestHostConnectionRechecked`,
  `TestHostTokenRenewal`, `TestCapabilitiesDetail`, the host's start and
  export tests), vitest and `about-identity.spec.ts` stand in for a real
  provider, which no build of this repository registers.
- **A decide grant and a pass taken from the fragment (#776, #847, #819,
  2026-11-12).** The plan is `docs/plans/decide-grant.md`. On a build with
  a registered identity provider, the operator gives an open decision to
  the decide grant (a route `to: {kind: "grant", grant: "decide"}`, and
  takes it back with a route to the operator); anyone the provider gives
  the grant answers it beside the operator, and reads nothing else but
  the list of the open decisions given to it. Such a person is sent to
  `/decide#pass=…` or `/decide/dr-7#pass=…`: the app takes the pass out of
  the address before the app's router reads it, keeps it for the tab, and
  draws the decide page alone, "Signed in as Ana" (no sidebar, sessions,
  runs, Dispatch or inbox): the open cards, at most four, then the list's
  other decisions with Open. The list and each card are read again every
  10 s while the tab is shown and at once when it is shown again; a new
  answer is sent only on a view read in the last 25 s, on both the steady
  and the wall clock, and one answer is on its way at a time for the
  page. An answer whose outcome is not known is held and sent again
  unchanged under its own response id, whatever the view's age, until a
  reply judges it or its own receipt settles it, and once an answer is
  taken no new one is sent until a read made after it; a `401` ends the
  page and the pass it was sent with, keeping what was typed; a card no longer open to the
  person says so and keeps its draft, and of an answer held there, that
  whether it was recorded cannot be learned here. A read that fails before
  it ever succeeded says so where its result would be shown. A
  browser that holds a workbench token keeps it: the decide address opens
  the operator's decision page instead. A build with no provider shows
  and does nothing new: no one holds the grant, the route to it is `409
  no_identity`, and a pass in a fragment is refused as an unknown token
  (`401`, the page's ended words). The Go race tests of `internal/api`'s
  `decide_test.go` and `internal/crew`, the vitest files
  (`useDecide.test.ts`, `identityPass.test.ts`, `useIdentityPass.test.ts`,
  `passSites.test.ts`), `decide-only.spec.ts` and `token-fragment.spec.ts`
  stand in for a real provider; a live check with one is the provider
  module's. A navigation the browser starts (a load, a fragment change,
  back or forward) never lets the app's router read a fragment that
  carries the pass or the workbench token, in any spelling: at a load the
  plugin runs before the router, and a fragment that arrives later is
  taken by the plugin's capture listener of `popstate`, ahead of the
  router's; a fragment that holds both keys gives neither. A later
  link's pass is written to the tab's storage for it alone, never to
  what the running page holds and sends, and loads the page again at
  the clean address only when it changed what that storage held; a
  load drops what the page held (drafts, an answer whose outcome was
  not known). A link's workbench token (#882), unless it is the token
  the page already holds, is sent by the page it came with and kept
  once the server accepts it, when a read of the browser's storage
  finds no other token (a storage that cannot be read keeps nothing):
  accepted means the events stream itself answers it (`200`, not
  reached through a redirect, `text/event-stream`), which the server
  does for an operator's credential (the workbench token, and, where an
  identity provider is registered, a credential the provider admits
  with the admin grant); any other reply of that stream but `401`
  decides nothing. A token the browser keeps is changed by the operator
  alone (the gate, whose field starts from the kept token, and "Forget
  token"). A refused link's token is dropped and the page loads again
  with the token the browser keeps; a kept token the server refuses
  stays kept, and the gate asks for another. A later link's token is
  taken by a page that holds none, or one it has seen refused (the gate
  asks), with no load while it is tried or once it is accepted, and its
  refusal loads the page once, as a load's refused link does; it
  changes nothing in a page that holds a token it has not seen refused,
  when it is the page's own token, refused or not, or on a decide
  address. A decide address (`/decide`, `/decide/<did>`) is known in
  any case of its letters, as the router draws the decide page there.
  A decide address opens the operator's page while the page holds a
  workbench token it has not seen refused, a link's being tried among
  them. In the desktop app the workbench token is the app's bridge's,
  kept in memory, not in the browser's storage, and a link's token
  changes nothing there, at a load or later; the gate's field starts
  empty there. No state that Nuxt writes into the tab's storage at a
  reload it makes itself (after a chunk that failed to load, or a new
  build; `nuxt:reload:state`) holds a credential of the app: the
  workbench token a page holds, the tokens of the links joined from the
  workbench and a run's link shown once are kept in the page's memory,
  outside that state (#894); the next load of the app in that tab
  removes it, first in the fragment plugin, and nothing in the app reads
  it back. Nuxt's own record of the address it reloads to
  (`nuxt:reload`) is that address, which the tab goes to anyway. A gate
  that comes back while its ask stands (a page of another layout shown
  meanwhile) opens at once. Cancel at the gate ends
  its ask, so the next refusal opens it again, and the operator's
  `/decisions` address is known in any case of its letters, as a
  decide address is. Where the browser
  refuses the tab's storage, the pass of a link opened in a tab that
  already shows the page is not taken: load it in a new tab. That is
  the pass alone: a later link's workbench token does not go through
  the tab's storage.
- **A main hands in its own third-party notices (#662, 2026-11-05).** A
  `main` built outside this repository on `app.Run` links more modules than
  this one, and its server served this module's embedded notices, which do
  not list them. The maintainers chose a seam in the open-source module:
  `app.SetThirdPartyNotices(text)`, called before `Run` or `Main`, hands in
  that `main`'s own text, and the server serves it at
  `/third-party-notices.txt` (a switchyard too) with the same headers. It
  replaces a text and nothing else: no licence, plan or build is checked,
  nothing is gated on it. It refuses, with an error and changing nothing,
  an empty text (a `main` with none hands in none), one over
  `MaxThirdPartyNotices` (8 MiB; the embedded text is about 1.5 MB), a
  second text, and one handed in after a server of the process started:
  `runServe` reads the holder once, when it makes the server
  (`cli.SetNotices`, `api.WithNotices`), and that read closes it. A plain
  build hands in nothing and serves the embedded text byte for byte. The
  handed-in text replaces the embedded one whole, which lists the web
  bundle's npm packages and fonts besides the Go modules, so the docs
  (`app`, `ext`, `docs/repository-map.md`) show a `main` handing in
  `conductor.ThirdPartyNotices` followed by the notices of the modules it
  adds (review round 1).
  Tests: `TestNoticesServeTheTextAMainHandedIn` (the route with the text,
  with `""` and with none, on a server and a switchyard, the three
  headers), `TestNoticesHolderBounds` (empty, the limit and one byte over,
  a second text, after the read), `TestServeServesTheNoticesAMainHandedIn`
  (through `runServe`: the text read once and served, the embedded one
  with none, a text after the start refused) and
  `TestSetThirdPartyNoticesRefuses`.
- **Three sidebar and crew page fixes (UIB2, #596, #592, #604,
  2026-11-05).** The sidebar's list gives a row that re-rendered the focus
  back only when the focus was lost, and never to a row behind an open
  modal, so a dialog opened from a row keeps the focus and its Escape, and
  a row's reply field keeps the focus and its keys, while the list changes
  under it (`mayRefocusRow` in `utils/sidebar.ts`; #596, seen once in CI as
  `rename.spec.ts` timing out). The crew page grows with its content
  (`shrink-0`), so the unsaved-changes bar stays at the bottom of the
  window at every scroll of a long crew and sits under the last field at
  its end (#592). With an
  update pending, where the sidebar's header row is narrower than at the
  minimum width plus the update button (a container query at 11.5625 rem),
  the mark steps aside so that the name keeps at least the width it has
  there without the update; wider, nothing changes (#604). Tests: vitest of
  `mayRefocusRow`; Playwright for each, the list's change and the lost
  focus driven through the page (a row's focusin, a session launched) with
  a dialog and with a reply being typed, the bar measured at the top,
  middle and end of a scrolled crew, and the header's name measured with
  and without the e2e bridge's update and at the minimum plus the update's
  button; each failed with its fix taken out.
- **A hosted session watches its agent's questions, and four UI fixes (UIB
  PR-1, PR #598: #293, #376, #327, #323, #359, 2026-11-04).** `conductor
  host` built its session with none of what the catalog says to watch on
  the agent's screen (#293). `registered` now carries `recipe`: the trust
  question and its answers, the startup questions and those asked during
  the work, the working title and whether the agent reports taking a
  prompt, of the agent the host named by its id, built by
  `agents.Recipe`, which the server's own sessions are compiled from too
  (`agents.CompileRecipe`), so the two watch the same things. A hosted
  session then holds the trust question and the startup ones at start,
  raises Codex's command approval and Claude Code's dialogs with their
  choices, refuses a line typed while one shows (a handoff, a broadcast, a
  reply: `not_sent`) and reads Codex's working title. With no recipe (an
  agent the server's catalog lacks, none named, an older server), one the
  host refuses (past its bounds, a pattern that does not compile; the log
  says why), and on a host publishing to a switchyard, whose catalog is
  someone else's, the session works as before with the agent the host
  names. The server leaves the recipe out past 24 KiB encoded and when
  `registered` with it would be past a host message (64 KiB). The
  recipe's `confirmSubmit` is set on the hosted session but changes
  nothing yet: no submission on a host asks for the second Enter (hosted
  crews are to come). The other four: the crew page's unsaved-changes bar
  is an elevated panel with a forest edge, not an inverted slab, in both
  themes and on a phone (#376); the quick reply bar's choices shrink and
  wrap inside a 390 px window (#327); a chord pressed while the palette
  fades out reaches the layout (#323); and the desktop app's first window
  is fitted into the primary display's work area, maximized when the page
  would still draw the narrow layout at the app's zoom, and keeps its
  bounds across launches, written as it closes or hides to the tray and
  as the app quits with it shown or minimized (#359; the list page beside
  the sidebar was fixed by PR #362, its navigation now tested). Tests: Go
  race tests of the wire shape and bounds, every built-in agent's recipe,
  the server's `registered` (with the recipe left out where it would pass
  a host message) and a hosted session given Codex's recipe raising the
  stub's approval with its choices and refusing a handoff while it shows;
  vitest of the window's sizing, its bounds file and when it writes it;
  Playwright for each UI fix and `hosted-question.spec.ts` (a hosted Codex
  stub's approval answered from the sidebar's row). By hand: not run (the
  Windows install's first window, #359's report, is the owner's machine).
- **Ticket to evidence: plan revisions, launch packages, a ticket's runs,
  candidates with their checks, deliveries that name one (DS2, #458 to
  #471, 2026-10-31 to 2026-11-03).** Program item DS2, planned in
  `docs/plans/dispatch-evidence.md` (PR #452) and shipped as fourteen PRs.
  A ticket now holds the record between what it asks and the run that
  does it: a **plan revision** (`r1`, `r2`) is taken whole from a saved
  crew with tasks (its members' agents as the catalog resolved them, the
  commit it starts from, the references at that commit, the attachments
  and comments handed over, constraints, the decisions a person makes),
  never changes once made, and is approved by the operator against the
  ticket's intent (its title, description and criteria). A **launch**
  from the approved revision is recorded pending before anything runs,
  under a run id Dispatch mints, with its **package** (the ticket as it
  stood, the revision, the handed-over parts, frozen and hashed), and is
  settled started or failed by what the ledger holds, so a resend or a
  restart never makes a second run. The ledger keeps the package byte for
  byte, continuations carry it, and every attempt is handed
  `.conductor/ticket.md`, `package.json` and the attachments: editing the
  ticket never rewrites an active run, and each attempt starts only the
  agent the revision approved. The ticket's page shows the Plan, every
  launch, run and continuation with its tasks, blockers and questions,
  each exact **candidate** (an attempt's result commit) with the check
  receipts whose subject is that commit, where each ran, a review's
  findings and the repairs that followed, what changed of the ticket since
  each launch, a **delivery** that names its candidate and keeps its
  verification receipt (the close policy's `verified`), the Decisions and
  the People. Evidence is read from the engine, the run records and the
  ledger through the launch, never copied, but for that one receipt.
  Every managed run, launched from a ticket or not, now hands the next
  attempt a failed check's receipt and its whole log. No new dependency,
  no frame or control message, no feature tag. See the README
  (Dispatch), `docs/architecture.md` (Dispatch, Crew runs) and
  `docs/protocol.md` (Dispatch, Crew runs). What each PR shipped and the
  checks its body reports over its review rounds:

  PR-1 (#458, PR #516): Dispatch's schema version 2 (`plans`, `launches`,
  `launch_files`, three link columns) and its migration, revisions
  proposed (fingerprinted by the request as sent), approved (the
  operator's alone, superseding the one before), going stale with the
  intent or with a handed-over comment edited (whose remedy is Revise,
  never Approve again), withdrawn, and `Replay`, which answers a resend
  before a route does any work, through the record's fingerprint once
  its receipt is pruned. Review round 1 bounded a ticket's read to its ten
  newest approved revisions and named in a stale approval only the fields
  that still differ. Measured: the largest revision's read 2,111,486
  bytes of 3,145,728; the largest ticket 2,963,133 of 3,145,728. Checks:
  lint, lint-static, the module's race tests (one `internal/session` flake
  outside the PR, a line in #281, passing alone), the Mac rows.

  PR-2 (#459, PR #542): launches with their refusals in words (a closed
  ticket, an archived project, a revision not approved, a stale approval,
  a handed-over attachment or comment gone or edited, a launch past the
  200th),
  the minted run id, `StartedLaunch` and `FailedLaunch` once each, what
  changed since a launch, the package and its derived attachment names
  (`01-spec.png`: distinct and portable whatever a file system folds),
  the sweep keeping a package's files, the reserved `decision` link kind,
  and one ticket holding a run's whole chain of continuations, a
  version 1 store's two-ticket chain kept as contested. Measured: the
  package at its escaped worst 479,750 bytes of 524,288. Checks: lint,
  lint-static, the module's race tests, two mutations each caught, the
  Mac rows; the Windows rows not run (they hold only the desktop steps).

  PR-3 (#460, PR #515): the ledger's schema version 6 (`runs.ticket`,
  `runs.package`) and `CreateRun`, an insert that refuses an id the
  ledger has, as every new run's first write; `Engine.LaunchPlanned` at
  the revision's commit, under the minted id, the package checked against
  its digest; `Run.Ticket`; continuations carrying the package. Review
  rounds 1 and 2 made a managed run take no command before its launch is
  recorded and leave nothing of a run whose first transaction the ledger
  refused. Checks: lint, lint-static, the module's race tests, sixteen
  mutations each caught, the Crews page's managed launch specs (8
  passed), the Mac rows.

  PR-4 (#461, PR #541): `ticket.md`, `package.json` and the attachments
  in every attempt, a review's and a continuation's included, through
  the attempt's `os.Root`, each copied, counted and hashed; an attachment
  that does not match fails the attempt at stage `package`, uncounted,
  and pauses the run; `task.json`'s `ticket` and `task.md`'s "Your
  ticket"; `LaunchSpec.AgentSHA256` and stage `agent`. Review round 1 held
  the attachments together to 16 MiB at the launch and kept a `package`
  or `agent` failure across a checkpoint and a continuation. Checks:
  lint, lint-static, the module's race tests, the Mac rows; the Windows
  rows not run (no desktop step reaches `internal/crew`). Two unsigned
  merge commits failed `dco`; the owner allowed the force-push that
  signed them.

  PR-5 (#462, PR #559): a failed check's receipt (the ledger's identity
  of the row, how it ended, the tracked paths it changed, the last 2 KiB)
  in the next attempt's `previous.check`, its whole log as
  `.conductor/previous/check-<id>.log`, both read back from the ledger
  after a restart and in a continuation, and the cut order that keeps
  the handoff within the task file's bound at its worst. Review rounds 1
  and 2 made a receipt the ledger cannot give pause the run, uncounted,
  and a continuation from a version 4 ledger hand its receipt. Checks:
  lint, lint-static, the module's race tests, the Mac rows.

  PR-6 (#463, PR #544): the plan revision routes, proposing in the plan's
  order (the replay first, the crew, its directory through `resolveCwd`,
  the base made a full commit, the references resolved at it, a file-form
  manifest read through `crew.ResolveManifest`, the yolo choice fixed),
  `agentSelection` (the command, the start and yolo arguments, the
  environment's names and a hash of their values, never a value),
  `crewChanged` and `agentsChanged`, and the approve route refusing an
  agent that resolves otherwise. Review rounds 2 and 3 added the agent's
  adapter and signal and whether the yolo recipe applies to the
  selection, and git's own failures answered `500 git_failed`. Checks:
  lint, lint-static, the module's race tests (one failure of a route walk
  this PR met, fixed in it), the Mac rows.

  PR-7 (#464, PR #566): the launch route in its order (replay, the
  ledger's ownership, the agents resolved again, the pending launch, one
  settling at a time, a ledger row adopted only when its ticket and
  package digest are the launch's), the reconcile after the ledger's
  recovery inside the one `OnOwned` callback, `launchReady`, and each
  attempt's session started only from the approved entry. Review rounds
  1 to 3 made an approved agent deleted or hidden after the launch fail
  its attempt at `agent`, a replay on a server with managed runs off
  answer `503`, and a settling that cannot read release its hold.
  `TestEditingTheTicketNeverRewritesAnActiveRun`, the acceptance
  boundary's second half, is in it. Checks: lint, lint-static, the
  module's race tests, each fix's test failing without it, the Mac rows.

  PR-8 (#465, PR #570): a ticket's runs a page at a time (launches, their
  runs and every continuation, hand links, a contested chain marked), a
  run's candidates by task with each receipt's `where` (`native` until
  item F), a legacy run answered from its record, and an attempt's ticket
  read through its package. Review rounds 1 to 3 made a candidates read
  that a run's transitions keep moving answer `503 run_changing`, a link
  to a pruned run still hold its chain, and a link wait for a resume
  being made. Checks: lint, lint-static, the module's race tests, each
  fix's test failing without it, the Mac rows. No issue filed.

  PR-9 (#466, PR #571): a delivery naming its candidate
  (`<run>/<task>/<n>@<commit>`), its verification receipt read from the
  ledger after the replay and kept outside the operation's fingerprint, a
  contested chain's candidate refused, and the close policy's `verified`.
  Review rounds 1 and 2 made two replicas' adds of one delivery read the
  later receipt, a try overlapping a committed one answer its receipt,
  and a candidate whose attempt has not finished every receipt be
  refused. Measured: the largest ticket with fifty such deliveries
  3,384,379 bytes of 3,670,016. Checks: lint, lint-static, the module's
  race tests (one route test that still refused `verified`, fixed in the
  PR), each fix's test failing without it, the Mac rows. No issue filed.

  PR-10 (#467, PR #569): the Plan section, Propose and Revise, Approve and
  Approve again, Withdraw, the launch dialog (asks first; a lost reply
  sent again under the same op id), the palette's rows. Review rounds 1
  and 2 found the launches by scanning the ticket's whole history, made
  the dialogs confirm nothing until the revision's body is read, kept an
  unsettled launch's op id and label across the dialog's closes (sent
  again, never a second run), put the operation answers and the list's
  404s through the page's ordering gate, and said an approval made again
  in the history. Its CI failure was a spec typing into a menu still
  closing; AGENTS.md, Tests that do not flake, gained "A menu that has
  closed is not gone". Checks:
  typecheck, vitest (1,084 tests), `dispatch-plan.spec.ts` 30 of 30 with
  `--repeat-each 10`, `make test-e2e` (327 passed; one `answered.spec.ts`
  flake outside the PR, a line in #281), CI green on the merge it landed
  as.

  PR-11 (#468, PR #581): the Runs section, each run's card with its
  tasks, blockers and questions (counted from the live sessions), the
  candidates with their receipts and where they ran, a receipt opened with
  its log and both hashes, the repairs, the "changed since" banner with
  Revise and Launch a follow-up, and the run page's "Launched from".
  Review round 1 kept every continuation of a chain by its run id, read
  the pages again when a live run resumes a shown one, ordered a slow
  404 with the reads, retried `run_changing` from the first read, read
  each review task's findings on its own and said the blockers and a
  partial history; round 2 read a run's candidates again on a snapshot,
  kept an opened receipt by its task, attempt and key, and kept a repair
  that submits the reviewed commit unchanged. Checks: typecheck, vitest
  (1,120 tests), `make test-e2e` (332 passed);
  the Mac and Windows rows not run (no web step in them, no Go or
  `desktop/` change).

  PR-12 (#469, PR #582): the delivery form's candidate, the row's
  verification, `verified` in the project dialogs and the close card, and
  the Decisions and People sections. Checks: typecheck, vitest (1,124
  tests), `dispatch-delivery.spec.ts`, `make test-e2e` (332 passed; one
  `rename.spec.ts` flake outside the PR, a line in #281, passing alone).

  PR-13 (#470, PR #576): `conductor dispatch plans`, `plan show`,
  `plan propose`, `plan approve`, `plan withdraw`, `launch` and `runs`,
  `link --candidate`, `conductor task ticket`'s and `ticket_read`'s "As
  launched" part, and the skill's section. Review rounds 1 to 3 made a
  launch answered pending be asked again, at most three posts in all,
  then name the launch. Checks: lint, lint-static, the module's race
  tests, the Mac rows. One test the PR met (`TestToolsListIsUnchanged`)
  was fixed in it, and two unsigned merge commits were signed off by a
  force-push on the owner's word.

  PR-14 (#471, PR #585): this entry, the README's Plan, Launching, Runs,
  Closing and Decisions paragraphs, the architecture's Dispatch and Crew
  runs sections checked against what merged and completed, and the
  repository map's `internal/dispatch` row. It left the by-hand checks
  and the acceptance observation to the stream's live check, below.

  **By hand: the live check (2026-11-04, #590).** Run on the WSL box
  against main 04830267, with real agents on the owner's subscriptions:
  Claude Code 2.1.316 as the builder and Codex 0.163.0 as the reviewer,
  the versions the launch recorded. A project closing under acceptance,
  delivery and `verified`; a ticket with a description, criteria, an
  owner and a comment; a saved crew of a work task with two checks (`grep
  -qx "hello ds2" GREETING.txt`, and a script that fails its first run)
  and a review task by the other agent. Revision 1 was proposed with a
  source reference (`README.md:1-2`), the comment handed over and a note,
  approved with a note, and launched from the ticket; the title and the
  description were edited 11 s after the launch, while attempt 1 ran.
  Attempt 1 failed the script's check (exit 1), attempt 2, made after the
  edit, passed both, the review approved with one nit, and the run
  succeeded in 3 min 15 s. Seen to hold: the ticket shows its approved
  plan (stale after the edit, its remedy Approve again); its launch and
  run, with what changed since; each exact candidate with the receipts on
  its commit, where each ran and the review's finding, each step log's
  SHA-256 the receipt's and the step log route's header; a delivery of a
  running attempt and of the review's candidate refused, of the failed
  `build#1` recorded unverified with the check that failed, of `build#2`
  verified; Done refused for the missing acceptance, then accepted and
  closed; and the edit rewrote nothing of the run (the launch, its
  package and its digest the same before the edit, after it and after
  the close; attempt 2's `ticket.md` byte for byte attempt 1's, the
  ticket at its revision 1). Also seen: the launch's op id sent again
  answered the same launch, with no second run, and a launch on the done
  ticket refused ("reopen it to launch"). It found four display defects,
  fixed in the stream's fix PR below. Not exercised: an image attachment
  (the ticket had none), a pause (the edit was made while attempt 1 ran),
  a follow-up launch refused until revision 1 is approved again, a real
  pull request (the deliveries named placeholder URLs), Codex on the Mac,
  the ticket page on a phone on the LAN, hand-linked runs, continuations
  and contested chains, withdrawals, accept-anyway, candidates past the
  sixth, and a server restart with a launch pending. What the specs show
  besides, with the e2e stub agents on Linux in CI: a ticket's revision
  proposed, approved with a note and launched, the run under Runs and
  "Launched from" on its page; the stub's committed file holding the
  first line it read from `.conductor/ticket.md`; a check failing on its
  first run and the repair at that result passing; a review asking for
  changes once; a receipt's log hash the step log route's header; the
  run paused, the ticket edited and the run unpaused with the next
  candidate still holding the launch-time line; a question shown and
  answered with no reload; a delivery naming the final candidate,
  verified, and the ticket closed under acceptance, delivery and
  `verified`; a finished run on a done ticket offering Revise and no
  follow-up; the phone width one column.

  The fix PR (#590 and #591, PR #595): a handed-over comment in the Plan
  and in the proposal dialog named by its display name, not the account;
  "1 note" and "1 finding" on the run card and the run page's tasks view,
  and in Yardmaster's own words (a run's log, a reopened task's reason, a
  submission receipt, #591); a check's argv in `task.md` written with
  shell quoting where an element needs it (`grep -qx 'hello ds2'
  GREETING.txt`; `task.json` keeps the argv, and the check still runs as
  its argv, never through a shell); and the changed-since banner saying
  what the run does by its state (it keeps working only while it goes),
  offering no follow-up on a closed ticket. Review round 1 made a failed
  launch's banner say no run worked from what it was given, added the
  Playwright case of a finished run on a done ticket, and wrote this
  record.

  **The acceptance observation: the owner's word pending.** The live
  check above observed each clause of the boundary on the WSL box with
  the owner's agents; the parts of the observation it did not exercise
  are named there. The owner's word that the page answered what was
  asked, what was authorized, what ran, what was checked on which commit
  and what was delivered, with what was missing, slow or wrong, goes
  here when the owner gives it.
- **Governance: contributing under the DCO, the marks' owner, security
  reporting and the open-core pull request checklist (Program item B; #386
  and #387, 2026-10-28).** The plan is `docs/plans/governance.md` (PR #383).
  PR-1 (#386, PR #388, merged 2026-10-29 01:38Z): `CONTRIBUTING.md` (what to
  read first, who decides, issues and pull requests with the fork path for a
  contributor without write access, the sign-off and the repair of a branch
  that lacks it, the checks, the four open-core rules, the checklist, the
  rules for code, the licence); the `DCO` text (1.1, verbatim); `AGENTS.md`
  naming the maintainers, the owners of the `rocksolidlabs` organization,
  where it said the owner, with the sign-off bullet and the fork path; the
  pull request template's five boxes and its sign-off line;
  `scripts/dco_check.py` (every commit of `base..head`, merges included,
  carries a `Signed-off-by` with the author's name and address; exit 1 names
  each commit that does not and the fix, exit 2 a read that failed; it reads
  the repository named and its whole history, whatever the environment
  selects, cuts or rewrites) with its tests; the `dco` job in `ci.yml` among
  `required-checks`' needs; the preflight step, first; `docs/checks.md`.
  PR-2 (#387, PR #392): `TRADEMARKS.md` (the marks; their owner, RockSolid
  Labs, Inc.; what the licence does not grant; what is allowed without
  asking and what is not; how a fork renames itself and where the marks are
  written in; the spelling; the address), `SECURITY.md` (GitHub's private
  vulnerability reporting first and the mailbox second; what to include; an
  acknowledgement within seven days, the fix as an ordinary pull request
  that names the change and not the vulnerability, the advisory published
  when the fix has shipped, no bounty; the scope; the supported versions;
  the rule for everyone working here), `NOTICE`'s owner paragraph (twelve
  lines still; the packages and the image copy it unchanged), the issue
  chooser's "Report a vulnerability" link, and the pointers in
  `CONTRIBUTING.md`, `AGENTS.md`, the task template, `docs/design/brand.md`
  and `docs/repository-map.md`. Decisions (the plan, Owner decisions):
  "RockSolid Labs", and "RockSolid Labs, Inc." for the entity (O11); the
  check is a CI job, not the DCO GitHub App (O13); the maintainers are the
  organization's owners (B1); the certificate's text at the root (B2); the
  sign-off is the author's own, merges included, no bot exemption (B3);
  four rule boxes and the checks box, the sign-off as a line (B4);
  conductor@rocksolidlabs.io for the marks and as the security fallback
  (B5); an acknowledgement within seven days, no bounty (B6); the private
  repositories unnamed (B7); the railroad names of Conductor's parts
  neither claimed nor disclaimed (B8); the README left to stream A (B9);
  nothing on `main` re-signed (B10); two PRs in order (B11); the one
  force-push of the acceptance check (B12); the fork path (B13); the
  cutover by closing and reopening every open PR (B14). Observed:
  acceptance observation 1, the red half: the throwaway PR #389
  (`issue-386-unsigned`, one commit without `-s`) ran
  https://github.com/rocksolidlabs/conductor/actions/runs/40782459422 with
  `dco` red, its log naming the commit and the fix, and `required-checks`
  red. The green half, on 2026-10-29 at the owner's word: #389 was
  reopened first (a push to a closed pull request's branch fires no run),
  and its run
  https://github.com/rocksolidlabs/conductor/actions/runs/40902106218 was
  red again on the unsigned commit; then the one force-push B12
  authorizes (`git rebase --signoff origin/main`, `458482eb` to `f8f9f478`)
  ran https://github.com/rocksolidlabs/conductor/actions/runs/40902150072
  with `dco` and `required-checks` green, every job green. The green case
  on a real PR: PR #388's own run
  https://github.com/rocksolidlabs/conductor/actions/runs/40782335246,
  `dco` printing `3 commits signed off by their authors`, every job green.
  Observation 2: `TRADEMARKS.md` and `NOTICE` both name RockSolid Labs,
  Inc.; a maintainer's review approval on PR-2 approves the wording.
  Observation 3: PR-2's body is the first opened after PR-1 merged and
  carries the template's four rule boxes and the sign-off line.
  Observation 4: the throwaway PR #390 (`issue-386-before`, cut from
  `main` before the job) ran
  https://github.com/rocksolidlabs/conductor/actions/runs/40782472193 with
  no `dco` job at all; after the cutover (B14, 2026-10-29: every open pull
  request closed and reopened) its run
  https://github.com/rocksolidlabs/conductor/actions/runs/40877819815 has
  `dco` red, naming the commit (`184f920b`, no `Signed-off-by`) and the
  fix, and `required-checks` red. Neither throwaway merges; #390 was closed
  after its run. Private vulnerability reporting, off on 2026-10-28, was
  turned on by a maintainer and read back `enabled: true` on 2026-10-29,
  after PR-2 merged. `internal/crew`'s `TestAContinuation*` flaked at
  `TempDir` cleanup on the throwaway and plan runs (#281, one line each),
  until #391's fix, PR #421, merged.
- **The repository moved to rocksolidlabs/conductor (#380, 2026-10-27).** The
  GitHub transfer (the ruleset, the `live` environment, the workflows, the
  labels, the issues and the advisories came along; the old URLs answer 301)
  is followed by one PR: the module path and every import, the three `-X`
  ldflag sites (Makefile, Dockerfile, release.yml), the switchyard page's
  links, the web app's source link, the desktop app's releases URL and
  update-feed owner, the Linux package maintainer
  (`conductor@rocksolidlabs.io`), `release_draft.py`'s fallback repo and the
  two web fixtures that use the checkout's path; the historical plan and
  review docs keep their commit-pinned links. `scripts/preflight.py` and its
  test carry the project's copyright line. New: `make check-version`, run by
  CI after `make build-go` and by preflight, compares the binary's `version`
  line with the version and commit make injected, and the release workflow's
  Linux runner does the same for the linux-x64 package binary: the linker
  ignores a `-X` for a symbol that no longer exists, so a missed site would
  otherwise ship binaries that say `dev (unknown)`. Installed apps keep
  updating through GitHub's redirect; a repo or fork at the old name would
  delete it.
- **An example crew run by tasks (#377, 2026-10-26).** The four example
  crews all start by rules, so Yardmaster could be tried only with a crew
  built by hand. **Example: todo app, with tasks**
  (`example-todo-app-tasks`, listed beside the todo app so the two are
  compared) builds the same app in Python with its standard library, as five
  tasks: `plan` (the lead writes PLAN.md, with core's interface given
  exactly, the test layout and a `.gitignore` for Python's caches, so a
  tested worktree stays clean to submit; checked by `test -s PLAN.md`),
  `core` and `cli` at once from the plan (cli builds and tests
  `main(argv, store)` against a fake store, since core is not in its
  worktree), `tests` (needs both: its worktree starts at core's result and
  merges cli's; it adds the end-to-end tests and owns every fix, in either
  part, including what the review sends back), and `review`. The work tasks
  after the plan are checked by `python3 -m unittest discover -s tests -t
  .`. **Load the example crews** adds it for anyone who loaded the four
  before. The Crews list says a crew whose members start by their tasks is
  `4 · by tasks`, not `all at launch`. Its run on real agents is checked by
  hand, not in CI.
- **No release tag before its release is published (#375, 2026-10-26).**
  A pushed `v*` tag is in the repository's `releases.atom` at once, and
  electron-updater (6.8.9) takes the newest entry of the app's channel
  there: while rc.17's release was a draft, every app on the rc channel
  found no `latest.yml` (a 404, logged only) and so no update at all, not
  even to the newest published version. A release is now built by
  dispatching `release.yml` with its version (`gh workflow run release.yml
  --ref main -f version=0.7.0-rc.18`); no tag is pushed. The draft names
  `v<version>`, which does not exist yet, and the commit built
  (`target_commitish`); GitHub makes the tag there when the draft is
  published, so the feed lists only published releases. `release_draft.py`
  refuses a version that is not SemVer without build metadata, a tag that
  exists, and a draft for another commit or under the bare version, in
  `ensure` and `upload` alike, and `release-check` also fails on a tag
  pushed meanwhile and on a draft without the updater's three
  `latest*.yml`. The server binaries say `v<version>`, as `git describe`
  did on a tag. A dispatch without a version builds the packages as the
  run's artifacts only. `desktop/README.md` has the steps. The tag
  `v0.7.0-rc.17`, pushed before this, still lists a draft: the apps' check
  fails until a newer rc is published or that tag is deleted.
- **A tag's packages go into one draft release (#372, 2026-10-26).** The
  three package jobs published through electron-builder, which makes the
  tag's release when it finds none (on the first page of releases only),
  and two that found none at once each made a draft: rc.13's and rc.17's
  packages were split over two, put together by hand. electron-builder now
  only builds (`--publish never`, which still writes the `latest*.yml` and
  blockmaps). A `release` job makes the draft before the package jobs start
  (`scripts/release_draft.py ensure`: named the version, a draft, not a
  prerelease, as electron-builder made it; a rerun keeps it; a published
  release or two drafts on the tag fail the job), and each package job
  uploads its packages to that draft by its id (`upload`, which never makes
  a release and replaces what a failed run left). A `release-check` job at
  the end fails unless the tag has that one draft with every package the
  jobs built and each installer's blockmap. The Windows installer is named
  `Conductor-Setup-<version>.exe` where it is built, the name
  electron-builder gave it on the release. Runs for one tag queue rather
  than race.
- **A withdrawal takes back everything the task built on (part of #334,
  2026-10-25).** A review's needs_changes withdraws what rested on the
  task it reopens; the next start was derived in four places (the run's
  attempts, the checkpoint, a continuation's refusal, the walk back along
  the runs continued) and the withdrawal cleared only the checkpoint, so a
  dependent could start at its own result built on the old input and be
  refused. Every attempt of every task resting on the withdrawn result,
  transitively and whatever the task's state, is now taken back
  (`withdrawn` in the task's row, ledger schema 4): never a start, a
  checkpoint, a candidate verified again, Accept anyway's result or the
  task file's attempt before, in the run or any continuation; a
  dependent's own repair goes, the reopened task keeps its own; a task
  that failed or was cancelled stays so and a retry starts it at the new
  input. A dense graph is walked once. A result made in a run is that
  run's own, a continuation finds an imported result where its attempt is
  or fails the task for a retry, and takes no ancestor attempt past the
  row's count. A run once continued, or being continued, takes no command
  (`409 run_continued`): the mark is made under the run's transaction
  lock, so a change under way commits first and the continuation reads
  it; a run's row written later never clears its `continued_by`. A
  version 3 ledger is migrated conservatively (the owner's choice): the
  reopened tasks are found from the events, a needs_changes review
  attempt or an attempt withdrawn, and every task resting on one takes
  its highest attempt as withdrawn and loses its repair, as does every
  continuation's task whose ancestor's had an attempt withdrawn, and what
  needs it there (version 3 could start it on that work). Plan:
  `docs/plans/issue-334-withdrawal.md` (paths 1 to 8), with the rounds 8
  and 9 refusal code it holds back.
- **The ledger takes every change it is given (part of #334, 2026-10-25).**
  Found by Codex's reviews of the withdrawal plan, each one a way for a
  managed run to stall on main. A change whose commit failed with no undo
  had its rows carried by the next commit but not its events, so the
  ledger could hold a reopened review with no `task.reopened`: its events
  are now kept with its rows as the refusal comes, for the next commit to
  write first, whoever's (an undone change's, or one given up as a check
  never run, are dropped). An event the
  ledger would refuse for its size failed every commit after it: every
  event is measured as it is made and an oversized one becomes a note of
  its size, and `check.finished`'s path lists are bounded by bytes. A
  result is measured as the ledger keeps it (JSON can make a `<` six
  bytes): one larger than the attempt's row, or a review whose findings
  make a larger repair, is refused at submission with nothing changed,
  where it used to leave a row every later commit failed on. The task
  file is cut to fit (the inputs' summaries, the checkpoint, findings,
  the review's summary, the checks' commands, the inputs after the
  first, the attempt before's error past 2,000 characters, into
  `.conductor/task-more.json` in full), and a crew whose task's own text
  would leave no room (over 40 KiB as JSON), or that needs a task twice,
  is refused as it is saved, so no attempt fails at its task file for its
  size; `task.json` no longer escapes `<`. A command's receipt keeps the task's id, state, reason, attempts
  and result commit, not the whole task, so Accept anyway of a large
  result settles. Plan: `docs/plans/issue-334-withdrawal.md` (paths 9 to
  12), reviewed ten times by Codex.
- **Yardmaster's live-check defects fixed in the stream (#351 to #355, PR
  #369, 2026-10-24).** A task that needs a review starts at the commit the
  review reviewed; a message to a member whose task succeeded is typed into
  its idle session; a blocker's question leaves with the blocker (only that
  question, also the copy held over the turn, never a newer blocker's);
  Codex's `conductor mcp` gets the session's `CONDUCTOR_*` names through
  `mcp_servers.conductor.env_vars`; a short check failure's last 2 KiB
  reaches the attempt's words and the next task file, which says what its
  start commit is. Then main's CI caught one more: an attempt whose result
  could not be checked out (a link out of the tree) handed that result to
  the next attempt, which failed at its worktree at once and spent an
  attempt nobody ran. A result refused before its checks (at checkout, or
  by the crew's setup, also when a continuation verifies it again) now
  hands the next attempt where the refused one started, and its task file
  names the refused result's branch (PR #370). AGENTS.md: a bug in the stream is fixed
  in the stream; a test waits for a state that holds, never one passed
  through.
- **Every palette row does what it says (#332, 2026-10-22).** On the
  session page `showView('chat')` handed to `showChat()`, the header
  button's toggle, so **Open Chat** from the palette (and a session row's
  Open Chat on this page) collapsed an open chat. `showView` shows: the
  inspector on the view (the sheet below `xl`) and nothing when it is
  shown already; the header buttons keep their toggles. Then a sweep,
  `palette-rows.spec.ts`, running each row from Enter or a click and
  asserting its visible effect: the session page's Share, Copy a view
  link, the marks, Fold, the views (Open Chat twice stays open), the tab
  rows and Stop; the run page's broadcast field, views, chat, share and
  stop; the Yard's chips, the Roundhouse's switches and rotation, Crews'
  New crew, Events' refresh and tabs, Agents' Launch, Settings' Save; the
  session rows' → actions (the copies said on the line, Open Files/Chat/
  Activity/People by `?tab=`, the line's field, Resume); the verbs `go`,
  `mark`, `share`, `answer`; the theme, sidebar and notification
  switches; the name, shortcuts and launch dialogs; the prefixes. What
  the sweep found is fixed here and named in the PR: the browser's
  Settings page (the server's file and a notice) offered a Save row that
  could never act; the group is the desktop app's alone now.
- **Close tabs to the left, to the right, others, all (#330, 2026-10-22).**
  As VS Code's tab menu: a context menu on an editor tab (right-click, or
  Shift+F10 or the Menu key on the focused tab: the tab fires the event
  itself, since Chromium on macOS fires none for them) with Close,
  Close others, Close to the right, Close to the left and Close all, each
  through the close that asks about unsaved changes (`requestCloseIds`,
  today's close-all generalised: unsaved among them ask through
  `closing.ids`, else close now); the same five as → actions on the
  palette's tab rows beside Close. `utils/editorTabs.ts`: `tabsToClose
  (state, id, scope)` names the ids in strip order and `closeTabs` closes
  them one after the other, the active tab moving to the nearest kept one
  (vitest). The Yard's and the join page's editors get it with the area.
  `tabs.spec.ts`: three files open, the menu on the middle one, Close to
  the right leaves two with the middle active; Close others leaves one;
  Close all with one unsaved file asks and Don't save closes them all.
- **The Keyboard shortcuts modal, a design pass (#328, 2026-10-22).**
  `ShortcutsModal.vue`: the box follows the window (`xl:max-w-5xl`, the
  key columns `12rem` at `xl`); the description is one line that stays
  clear of the close button; the key cells lose their tints and both
  columns centre their caps in cells of equal width, every cap `size="md"`,
  so the chords sit on one axis down the table; a column with no chord
  shows nothing (an empty cell labelled "none"), not a dot; the column
  names once in the header row, sticky over the scroll, the per-group
  repeats gone; Enter shows as the word and "then" between a chord's caps
  at the caps' text size. `chords.spec.ts` asserts the column names
  appear once, no cell holds a dot, each column's cells share one axis
  within a pixel, and the close button and the description do not
  overlap.
- **An exited row's arrow and its `…` in line (#331, 2026-10-22).** In
  `SidebarSessionRow.vue` the resume/relaunch arrow is a column beside the
  link, centred in the row, while the hover bar (`[data-row-actions]`:
  Share, Stop, More) sat at the row's top, so on an exited row the `…`
  came in a few pixels above the arrow, in a box of its own. On a
  resumable row the bar is centred vertically now (`top-1/2
  -translate-y-1/2`), so the `…` and the arrow share one centre and sit
  side by side at the row's edge; running rows keep the bar at the top
  beside their first line. `sidebar.spec.ts` measures the two boxes on a
  hovered exited row: one centre within a pixel, the `…` just left of the
  arrow, both inside the row.
- **The bar's Files and Chat only below `xl` (#329, 2026-10-22).** At `xl`
  the inspector rail (#301) has Explorer and Chat, with the chat's unread
  count on the rail, so the session page's header said both twice and
  crowded the bar. The two buttons are `xl:hidden`; below `xl`, where the
  rail is not on the page, they stay (the phone's chat sheet opens from
  the header as before, `chat.spec.ts`). `?tab=`, the palette's rows and
  the chords are unchanged. `inspector-rail.spec.ts` asserts the bar has
  neither at the suite's width and selects through the rail.
- **The session page never scrolls sideways (#325, 2026-10-22).** In the
  desktop app on rc.13 a horizontal scrollbar ran along the bottom of the
  session page at every width, with the inspector panel open or collapsed.
  The rail's count pill (`InspectorRail.vue`, `absolute -right-1.5`) stuck
  out past the rail by two pixels, nothing on the path clipped it, and the
  panel's body, which scrolls on its own, grew a scrollbar for them. The
  pill sits inside the rail now (`-right-0.5`) and the inspector's
  `aside` clips sideways (`overflow-x-clip`). The page's body keeps its
  own scroll: hiding its overflow would have put a phone's quick-reply
  choices out of reach, which run past the window there today (Codex's
  round; their wrapping is its own issue). `hscroll.spec.ts` measures the
  row's own width (so a new overhang still fails), the body's, the
  document's and every pill against the rail's edge, at a wide and a
  narrow window, with the panel open and collapsed and a file open.
- **A line typed from the palette is acknowledged, with an unless-waiting
  guard (#322, 2026-10-22).** A protocol change, in `internal/proto`,
  `web/app/utils/protocol.ts` and `docs/protocol.md` together: `submit`
  takes `reqId` (at most 32 bytes of printable ASCII, as `answer`'s;
  `Submit.Valid`) and `unlessWaiting`; with a `reqId` the owner answers
  `submit_ok{requestId}` once the line is entered, or `error{code,
  requestId}` (`not_sent` with the question's words when the guard held
  it back from a session that asks, nothing typed; `input_failed` when
  typed and not entered; `too_many_requests`, `session_ended`,
  `read_only`, `bad_frame`); without one nothing is answered, as before.
  The `welcome` says `submitAck: true`. `session.SubmitWord(reqID, res,
  err)` maps a submission's outcome to the word as `AnswerResult` does
  for an answer (`SubmitResult{}` with no error is the guard's hold:
  `not_sent`); the server's viewer connection (`ws_viewer.go`) and the
  host agent's peer (`peer.go`) both take the message, the guard looked
  at as the owner holds the session's turn (`Submission.UnlessWaiting`,
  the broadcast's), a line the program takes slowly told through
  `Submission.Finished`; the hosted owner on the server relays the frame
  to the host as it relays `answer`. Web: `TerminalTransport.submitAcked
  (text, { unlessWaiting })` settles true on `submit_ok`, a `ReplyError`
  with the owner's code on its refusal, false at once to an older owner
  (a plain `submit`); `useQuickReply().say` uses it and returns whether
  the line was typed, `not_sent` said in the broadcast's words; the
  palette's `say` (the `I` field and the `say` verb) then says **Typed
  into** (or **Sent to** for an older owner); a refused line (nothing
  typed: the session asks, a view link, the session ended, too many
  lines, past the bounds) waits in the row's field (`field.draft`,
  `sayDrafts`), opened with it again; an outcome not known (no word in
  time, the connection gone, a line typed and not entered) is said **not
  confirmed**, to look at the terminal before typing it again, the line
  not offered (Codex's round: the owner finishes a submission after its
  client goes, so a second try could type it twice). `useQuickReply().
  say` returns the outcome (`SayOutcome`) instead of throwing. The drafts
  (`utils/sayDrafts.ts`, vitest) settle by generation: an earlier send's
  late word never erases a newer refused line (whole-batch round); a line
  typed while one is already on its way to the session is not sent and
  said so, the generation untouched, so the one on its way still settles
  its own draft (second whole-batch round).
  Tests: `internal/proto/submit_test.go`, `internal/session/
  submitword_test.go`, `internal/api/submitack_test.go` (the welcome,
  submit_ok, the guard against an API-flagged prompt and the same line
  without it, an unnamed submit, the bounds, a view link),
  `internal/hostagent/submitack_test.go`; `transport/base.test.ts`;
  `palette-reach.spec.ts` (the typed word); `utils/sayWords.ts` (vitest)
  for the words of each outcome and the draft kept on a refusal. No
  Playwright drives the refusal: the palette offers no line to a session
  that asks (its row answers instead), and once the page hears a session
  came to ask, the row's field is gone with the line; the refusal reaches
  the page only when the owner hears before it does, which the Go tests
  of the guard cover.
- **The editor's own rows in the palette (#321, 2026-10-22).**
  `EditorArea.vue` exposes, beside `find`, `gotoLine` and `requestClose`,
  a reactive `palette` snapshot (`keymap`, `nvimOffered`, `nvimWhy`,
  `switchBlocked` with the keymap button's own words, `saveable`,
  `saveWhy`, `canAsk`, `hasSelection`, `activeId`) and `setKeymap`,
  `save` and `askAgent` (the comment composer on the selection, asking);
  `EditorColumn.vue` passes them through as it passes `requestClose`.
  With a file open, the session page's group (and the Yard's focused
  tile's) gains **Keys → Neovim** / **Keys → default** (disabled while a
  tab is unsaved or Neovim is not offered, the detail saying why),
  **Save** (`Ctrl+S`; disabled when nothing is dirty, the connection
  may not edit, or the editor is folded: its text is not at hand then,
  and a save would have written the text as loaded and lost the edit the
  kept model holds, Codex's round), **Close file** (`Ctrl+W`; through `requestClose`, so an
  unsaved file asks) and **Ask the agent about the selection**
  (`Ctrl+Shift+A`; disabled without a selection or when the agent cannot
  be asked). A guest's join page has no palette (its own layout), so it
  gets none. `palette.spec.ts`: a file open on a session page lists the
  four rows; Save from the palette writes the file, waits while the
  editor is folded and writes once it is back; Close file on a dirty tab
  asks; Keys → Neovim is disabled while a tab is dirty and, where Neovim
  is offered, switches the keymap and back.
- **Touched across every session, from the server's index (#304,
  2026-10-22).** `GET /api/touched` (admin, `internal/api/touched.go`)
  lists every listed session's touched files from the index each session
  keeps (`op: touched`): `{sessions[{id, name, agentId, kind, status, cwd,
  touched[…], truncated?}], truncated?}`, the sessions in the list's order,
  a session with nothing touched left out, a server session's deny list
  applied; `?limit=` per session (default 500, at most 2,000) and about
  2 MiB for the reply, a cut session marked and the reply too. A hosted
  session keeps no activity log on the server; `signal.HostedSession` now
  keeps a `session.TouchedIndex` (exported for it) fed by the `file`
  entries its host reports since it connected, the paths made absolute as
  the host's OS writes them (`hostAbs`: a drive letter or UNC prefix is
  absolute, a relative path under a Windows directory joins it with `\`).
  On the way: `session.ValidEventType` predated file events and left
  `file` out, so a host's file entries were dropped on the server and the
  server's on the host; it takes them now (the protocol says seven event
  types, thirteen in all). The palette's `:` group "Touched lately" (the
  tab's feed) becomes "Touched" (`usePaletteRows.touchedItems`): the
  server's index, read after the palette's first paint and cached a minute
  (`usePalette.loadTouched`), read again on a `file` event while the
  palette is open (one read in two seconds), with the feed's live entries
  laid over it (`utils/touchedIndex.ts`, pure: `mergeTouched`, one row per
  session and file, the most recently touched first, at most 2,000 rows;
  `absUnder`/`relUnder` keep a Windows directory's separator). A row's
  label is the path from its session's working directory, its detail the
  session, the op with its tool, the time and the count; a row of this
  page's session opens the file in its editor, another session's opens
  that page with `?open=<path>` (a line in `?line=<n>`: the path is taken
  whole, a name may end in `:digits`; whole-batch round), new on the
  session page and read as `?tab=` is (never written back). The cache goes
  with the workbench token (`forgetTouched`, the component watching the
  token; a reply on its way for the old token dropped; no rows without the
  token: whole-batch round). Tests: `internal/api/touched_test.go`
  (admin only, the order, the limit and its refusals, the deny list, the
  reply's budget, a hosted session's reported entries),
  `internal/signal/touched_test.go`, `utils/touchedIndex.test.ts`,
  `palette-touched.spec.ts` (a file touched before the tab opened found
  from the index, its row opening the other session's page with the file,
  the row on the file's own page). Codex's round: `?open=` is taken only
  once the terminal is connected (taken before, the editor's read failed
  and the tab kept the failure; the spec now reads the file's text), and
  `resolveTyped` keeps a Windows absolute path (a drive letter, a UNC
  prefix) and joins a relative one under a Windows directory with `\`
  (`fileTree.test.ts`). The plan: `docs/plans/touched-index.md`.
- **The breadcrumb strip scrolls to its end (#315, 2026-10-22).** In
  `FileBrowser.vue` the watch that scrolls the breadcrumb strip to its end
  read `crumbs` above the line declaring it; a watch's source runs as the
  watch is made, so it threw at every mount (a console `ReferenceError`,
  caught by Vue and logged) and a long path never showed its last folders.
  The watch sits below the computed now, and the nav scrolls itself as
  it mounts (`@vue:mounted` on it): the header holding the strip is
  conditional, so a view switch (Changes, then Explorer again) makes a
  new nav for the same path, and a pane opened on Changes has none at
  mount (Codex's round; a watch on the template ref did not fire for the
  remade nav). `crumbs.spec.ts` opens a working
  directory whose own folder's name overflows the strip and reads the
  strip's scroll at mount, after a switch to Changes and back, and on a
  pane opened on Changes first, and asserts no error of that kind reaches
  the console while the Files pane mounts.
- **The chords per system (#312, 2026-10-22).** `utils/chords.ts`
  (vitest): `detectSystem` from the user agent and the platform (as
  Nuxt UI's kbd reads `Macintosh;`), a per-system table for the rows
  whose chord differs (`chord` on a `ShortcutRow`: `leaveTerminal`,
  `copy`, `paste`), `rowsFor(group, system)` which `useShortcutsModal`
  applies to every group it lists (the modal and the palette's `?` rows
  show the chord of the system the page runs on), and `SYSTEM_NOTES`,
  what a system or a browser takes before the page sees it, shown under
  the modal's table for that system and surface (`data-shortcuts-notes`;
  the desktop app's rows leave the browser-only ones out). The one chord
  replaced: the terminal's leave-focus on the Yard and the Roundhouse is
  `Alt+Q` everywhere (`KeyQ` in the passthrough codes; Windows takes
  Alt+Esc to cycle its windows), with `Alt+Esc` still bound where the
  system leaves it. The sidebar's chord stays `meta+B` (⌘B on a Mac,
  Ctrl+B elsewhere, as shown): Win+B and Super+B are the system's and
  were never bound; Firefox's Ctrl+B (its bookmarks sidebar) is a note.
  The desktop app's Window menu is built without Close (Electron's
  `windowMenu` role bound it to Ctrl+W on Windows and Linux): the editor
  takes Ctrl+W, Ctrl+Tab and Ctrl+Shift+Tab in the app, a browser tab
  keeps them, said in the notes. A terminal hands Alt+Q back only on the
  Yard and the Roundhouse (`usePageAltCodes`), so a session page's
  terminal keeps it; the Mac's clipboard rows say `command`, shown as ⌘
  on every Apple user agent. The validation pass is
  the table in `docs/plans/ui-batch.md`: Linux Chromium driven by the
  specs (`chords.spec.ts`, `shortcuts.spec.ts`, `palette-keys.spec.ts`,
  `palette-reach.spec.ts`, `sidebar.spec.ts`); the Windows and Mac rows
  are not run here and say so.
- **The palette's reach (#303, 2026-10-22).** `]` and `[` (`Alt+]` /
  `Alt+[` from a terminal: `BracketRight` and `BracketLeft` joined the
  passthrough codes, taken by the layout's chord listener) step a cursor
  through `needingInput` in the sidebar's order, from the page's own
  session when it is one (`utils/needsCursor.ts`, `useNeedsCursor`), and
  show `NeedsYouPill.vue` at the top of the viewport for four seconds:
  the agent chip, the name, the question, "n of m", the choices as
  numbered buttons; `1–9` answer over `useQuickReply` without leaving the
  page, `Enter` opens, `Escape` dismisses, the pill goes by itself and
  with the question; its keys are read on the document while it shows,
  never from a text field or a terminal, and the Alt twins give the pill
  the focus so the next digits are its. `?tab=files|chat|activity|people`
  on the session page (read, not written: the rail item selected, the
  chat sheet below `xl`), `?view=` on the run page, `?filter=` on the
  Yard (`data-yard-filter` chips). `useLaunchModal().show({ agentId,
  cwd, args, yolo })` prefills the Launch dialog once its catalog is in:
  Launch <agent> here (each agent, in the page's directory), Launch
  another like this (the session's agent, directory, yolo and the
  arguments after the agent's own command), the `launch <agent> [in
  <dir>]` verb. `useQuickReply().say` types a line into a running session
  over `submit` on a short control connection (closed once the line is
  typed; the owner's Enter follows on its own), refused with the
  broadcast's words while the session waits on a prompt: `I` on a row
  opens the field, the `say <name> <text>` verb reads as a row. Answer
  all (`utils/needsCursor.ts` `sameQuestions`): the same question
  (message and choices) asked by several live sessions is one row at the
  top of Needs you, its choices answering every one, one send each, the
  rows showing each answered. `Stop every session that is done` asks with their
  names; `Clear the new-event badges` clears every mark. `G S` opens
  Settings in the desktop app (`Alt+,`, `Comma`); on a session page `S`
  shares and `X` opens the palette on its Stop row asking (`Alt+X` in
  its terminal, `KeyX`), listed with the editor's keys as the page's
  group (`SESSION_SHORTCUTS`). Playwright: `palette-reach.spec.ts`.
- **The command palette (#302, 2026-10-21).** `CommandPalette.vue` in the
  default layout, opened by `meta_k`, `/`, `alt_/` and `alt_s` (the two
  Alt chords from a terminal; `Slash` joined `ALT_PASSTHROUGH_CODES`, and
  `TerminalView` lets ⌘K through on a Mac) and the rail's search button:
  the sidebar's filter box is a plain filter now. A modal of 680 px at the
  top of the viewport with its own list (not `UCommandPalette`, which
  keeps the focus in its input and has no list focus, so the brief's rule
  that digits answer only while a row has the focus could not hold): the
  input, a mode chip, the groups, the rows in the sidebar's grammar (agent
  chip with the state dot, name, `agent · where · how long`, the prompt's
  message, its choices as numbered buttons or a reply field, held and away
  as the sidebar says them), the keys of the brief on the focused row
  (`J K ↵ 1–9 R S ⇧S X → ← ⌘↵ ⇧↵ Esc`; `I` waits for #303), a row's
  question asked in the row (`stopQuestion`'s words; Restart server names
  how many sessions end), a row's field in the row (a broadcast, a run's
  name). The pure parts in `utils/palette.ts` (vitest): `parsePrefix`,
  `parseVerb` (the twelve verbs; a name that matches more than one thing
  of the kinds the verb takes is a search), `rank` (Needs you first, the
  page next, matches, frecency within a group, the group's order),
  frecency in `conductor.palette.recent` (200 entries, decayed by the day,
  every read and write in try/catch). `utils/actions.ts` holds the one
  action system: `rowActions`, `accountActions`, `stopQuestion`,
  `toMenuItems`; `sidebarActions.ts`'s `rowMenuItems` and `accountItems`
  are views over them (vitest proves them item for item), and the palette
  renders the same descriptors under →. `usePalette` (open, query, show
  with a mode, `registerPage`, the crews and the catalog read after the
  first paint and cached, read again when a minute old) and
  `usePaletteRows` (every group and prefix from the live stores, the
  verbs, the handlers the sidebar and the pages have). Every page
  registers its group: the session page (Share…, Copy a view link now,
  Stop…, the three marks, Fit to my window when the sizer chip shows, Fold
  the editor, Open Files / Chat / Activity / People, the open tabs; under
  `:` the tabs, the changes and the commits the inspector polls, exposed
  by `SessionInspector`; under `@` the people and the links with Revoke),
  the run page (Broadcast… with "Send to N" and who is skipped, Add an
  agent…, the three views, Share run, the chat with its count, Stop run…
  or Resume as new run, the members with the one asking first, Start now
  and Resume where they apply; `CrewRunHeader` exposes its buttons), the
  Yard, the Roundhouse, Crews (Launch, Launch named…), Events (the tabs,
  Refresh, Install hooks for each adapter), Agents, Settings. The `?`
  modal lists the palette's keys as a group of its own. Playwright:
  `palette.spec.ts` and `palette-keys.spec.ts`; `sidebar.spec.ts` reaches
  the filter box by a click now. Decisions beyond the brief: a path under
  `:` or `open` needs a page with an editor (the session page, the Yard's
  focus, a join page), elsewhere the row says so; Open Files / Chat /
  Activity / People from another page open the session page alone until
  #303's `?tab=`; Shared with you offers Open and Forget (no Leave exists);
  `⌘P` and `⌘⇧P` are not taken (Ctrl+P is the browser's print); the
  Install hooks rows read the integrations when the palette opens, the one
  request besides the two cached lists, since nothing else knows them.
- **The Roundhouse's strip rearranged, and shown as thumbnails (#310,
  2026-10-21).** The chips in the strip at the foot (`CarouselStrip.vue`)
  can be rearranged by drag (HTML5 drag, no library) and by keyboard: a
  chip picked up with Space, moved with the arrows, dropped with Space or
  Enter, put back with Escape (`aria-grabbed`, a live region saying the
  move). The order is kept per browser with the Roundhouse's settings
  (`conductor.carousel.settings`, `order` by session id; the pure parts in
  `utils/carousel.ts`: `orderSessions`, `moveInOrder`, `dropIndex`,
  `keyMove`, `normalizeSettings`): the carousel's slides, stepping,
  autoplay and "Next up" follow it; follow mode still jumps to a waiting
  session first and goes on in the kept order; a session started since
  goes at the end, one that ended leaves it. A button in the strip's
  corner (`data-strip-view`) switches chips and thumbnails (`strip` in the
  same settings): a thumbnail is the slide's own screen as text
  (`TerminalView` exposes `snapshot()`; the strip reads the near slides'
  every second while thumbnails show), and the idle mark with the
  initials and the state for every other session, never a connection of
  its own (the second whole-batch round: a view of its own doubled the
  connections and took a viewer slot), so the Roundhouse's cost stays the
  current slide's and its neighbours'; a thumbnail is inert, and a
  read-only view types nothing. The picked chip
  is known by its session id, so a session ending mid-move moves nothing
  else. The
  Yard's tile order is a separate thing and unchanged.
- **The editor beside the terminal (#309, 2026-10-21).** The column the
  editor shares with the terminal (`EditorColumn.vue`) lays the two out
  stacked, as before, or side by side, the editor on the left and the
  terminal on the right, chosen with a button in the editor's tab strip
  (`data-editor-layout-switch`, shown at `lg` and up; below it the column
  is stacked whatever is kept, and the phone stays as it is). The bar
  between them drags either way and is a real separator
  (`role="separator"`, `aria-orientation`, focusable): the arrow keys along
  its axis move it a step of 2 %, Home and End take it to its ends. The
  terminal keeps a minimum width side by side (320 px, about forty
  columns) as it keeps its minimum height stacked, and its size reaches
  the agent as any resize does; a column too narrow for both (its own
  width, measured, not the window's) stays stacked and offers no switch,
  and the reply bar shrinks with the terminal's pane. The layout (`conductor.editor.layout`)
  and each layout's split (`conductor.editor.split`,
  `conductor.editor.split.side`) are kept per browser; the pure parts are
  `utils/editorLayout.ts` with vitest. The default stays stacked until the
  person switches.
- **The inspector rail (4h, #301, 2026-10-21).** One vertical rail of 44 px
  on the inspector's outer edge (`InspectorRail.vue`, its items, pills
  and tooltips pure in `utils/inspector.ts`) replaces the two tab rows:
  People, Explorer, Changes, Commits, Activity, Chat (when the owner takes
  chat), icon buttons with a tooltip to the left naming the view and its
  count, neutral count pills (viewers, changed files, commits, unread
  chat; none on Explorer and Activity) capped at `99+`, save the changed
  files', which is whole, `N+` where the server cut its list (#1297),
  the active item
  elevated with the 2 px primary bar of #314. Clicking the active item
  collapses the panel to the rail, whose pills still read; any item opens
  the panel on its view; the toggle at the rail's foot does the same and
  replaces the header's panel button (`conductor.inspector` keeps
  open/closed); the header's Files and Chat buttons select rail items with
  their toggle-if-shown behaviour. Each view opens with a two-line title,
  the bold name then the mono sub-line it computes. Touched is no longer
  a view: Activity carries the chips All · Files · Tools, Files listing
  the touched rows (`useTouched`, the `op: touched` index merged with the
  live `file` entries, its count on the chip), Tools the tool uses and
  refusals. `FileBrowser` lost its section row and takes `section` as a
  controlled model (`explorer | changes | commits`); its git polling moved
  into `useRepoStatus`, owned by the inspector (or a Files aside), which
  is the one behaviour change beyond layout: the status every 5 s while
  Changes shows and the log every 10 s while Commits shows, each every
  30 s otherwise so the pills stay right while the panel shows another
  view or is collapsed, nothing while the document is hidden, one request
  at a time per kind. The pane's reads at mount keep under the owner's
  four in-flight file requests (the touched index two seconds after the
  pane is up, the log after the status), and the tree's listing retries a
  `too_many_requests` as it retries a connection not open yet: CI's run
  on a slow relay found the pane empty otherwise. The Yard's focused aside and the join page's Files
  aside carry the three Files items on a rail of their own
  (`FilesPane.vue`), which does not collapse. Below `xl` nothing changes.
  No protocol change.
- **The open session told apart on the rail, two squares never alike
  (#314, 2026-10-21).** The square of the session open on the page carries
  the selection mark: a 2 px primary bar down the rail's edge beside its
  outer (left) side (`data-rail-current`, 8 px out in the rail's margin,
  clear of the corner badges), with the elevated background it had; the
  state dot stays top right and the news count bottom right, so the mark
  is another shape in another place and never reads as a state. Two
  squares never look the same: `railGlyphs` (`utils/sidebar.ts`, run by
  `railModel` over every square, a capsule's members included, exited
  ones too) gives a square whose agent's initials another square shares
  its folder's letters instead (`folderLetters`: the last element of its
  working directory, upper case; a link shared with you, which names no
  folder, keeps the initials), and then, across every square whatever its
  agent, an ordinal top left (the free corner) when the letters still
  match, in the rail's order. The tooltip stays the full label. The
  inspector rail (4h) uses the same bar for its active item.
- **The rail** (3d, S6): `railModel` (`utils/sidebar.ts`) draws the rail
  from the list's model, the links shared with you and the Events page's
  marks: `RailShape`s in the list's order, a square a session, a capsule a
  run holding its members' squares (`SidebarRailSquare`), the shared
  squares with a globe, exited runs dashed, loose exited sessions folded
  into `+N`; two counts on top (`counts.needs`, and how many sessions carry
  a mark). The corners: the state top right (the amber one following the
  Events page's Badge route as the rows' dot does), new events bottom right
  (one per session today: the Events page keeps one badge a session; C4
  folds the unread chat into the same number), the origin tile bottom left.
  Every shape's tooltip names it in words (`railRunLabel`: "users api · run
  started 08:31 · review needs you · core running · lead exited"). A capsule
  is a `div` with the play icon a link to the run and each member its own
  link (a link holds no link). `railGroups` and its types are gone.
- **The phone** (3e, S7): the list is the home screen, `pages/sessions/index.vue`
  (`SessionSidebar page`, `[data-session-list="page"]`), where `/` sends a
  phone (at lg and up the route does what the home does: the first session
  worth looking at); the layout renders the sidebar's own list only at lg and
  up (`useMedia`, the same composable as C2's), every page navbar has no
  hamburger (`:toggle="false"`), and `BottomBar` sits at the foot below lg:
  Sessions, Yard (the count), Crews, Events, More (a `UDrawer` with
  Roundhouse, Agents, Settings on the desktop app, `AlertSwitches` and
  `accountItems` as buttons; `NameDialog` and `AlertSwitches` are split out
  of `SidebarHeaderMenus` for it). The session, run and workbench join pages
  get **Back** to the list below lg (`[data-back-to-list]`). A prompt in the
  page's list takes full-width 44 px buttons (`SidebarPrompt big`). A touch
  long press (500 ms, `pointerType` touch) on a row or a run's header opens
  `SidebarRowSheet` (`UDrawer`, `rowMenuItems` as 44 px buttons, Cancel);
  the context menu is off for a coarse pointer and the row's callout
  suppressed; Stop asks again in the row. `viewport-fit=cover` lets the bar's
  padding read the safe area, and the dashboard group leaves it room below
  lg. No swipe actions.
- **Chat beside the terminal** (2a, 2b, 2h, C1). One chat per session,
  over the connection the terminal takes (`chat`, `chat_send`,
  `chat_history`; `welcome.chat` gates a client), so it works wherever a
  link works; through a switchyard the publishing machine sends the
  switchyard none of it, and a viewer relayed through the switchyard has it
  in relayed frames, which the switchyard can read. Every viewer may post; a
  controller's "To agent" and "Send to agent" type a message into the
  agent through `Submit` and leave a `sent_to_agent` marker. The session
  keeps 200 (`session.chatRing`), replays the newest that fit 128 KiB, and
  takes no post once ended. Chat lines are not activity entries: their own
  ring, frames and hook (`Options.OnChat`), no bucket shared with hook
  reports, no 500-byte cut, nothing in the run log or the webhooks. Chat
  frames are encoded without HTML escaping (`proto.MustControlRaw`) so a
  2 KiB message fits the 8 KiB control frame. Join and leave lines coalesce
  by name. Unread is the browser's own count, in memory for now; the
  sidebar's pills come with C4. A per-connection bucket of 10 a second,
  burst 20, is new: viewer connections had no message bound before.
- **Chat on a phone and on a guest's page** (2c, 2d, C2). No server
  change. Where the inspector is not rendered (below `xl`) the session
  page's header gets a Chat button with the unread count that opens the
  chat as a sheet: `UDrawer` from the bottom on a phone (snap points two
  thirds and full, no overlay, not modal, so the terminal stays live and
  usable behind it), `USlideover` from the right in between. The join page
  wires the same thread over the guest's own connection (so a switchyard
  guest has it too): a panel beside the terminal at `md` and up, which the
  header's button folds away, the sheet below; a view-only guest reads the
  2d note and sees no agent actions. A thread counts as open only while it
  is in front of the person (`useMedia` says whether the inspector is
  rendered), so a phone counts what the hidden inspector's tab would have
  swallowed. Nothing in a hello or welcome changed.
- **Run chat** (2e, 2f, C3). One thread per run across its members:
  `session.ChatRoom`, made by the engine's run, which every member session
  is made with (`Options.RunChat`) and joins at launch. Read and posted
  over any member's connection with scope `run`, so a run link's guest and
  a run published through a switchyard have it without the switchyard or
  a run socket knowing (option A of the plan; option B, a run socket, was
  rejected for that). A member's new viewer is replayed the run's chat
  after the session's; the people on any member make the roster
  (`chat_roster`, one row per name with the member they look at, bounded
  at 32 so a full list of the longest names fits a control frame; `count`
  says how many); join and leave lines are counted once across the
  members. The run page opens one quiet connection (`hello.chatOnly`) to a
  live member and moves it when that member ends: no scrollback or output,
  not a viewer of the session, no line in its chat, on the run's roster
  (`useRunChat`). A controller's `chat_send` with scope `run` types a kept
  message into the member it names as a broadcast does, nothing while it
  waits on a prompt, answered `not_sent{needs_input|not_running|unknown|
  no_enter}` (the broadcast's reasons, now `session.NotSent*`); the
  composer's menu (`scopeItems`) disables such a member with the broadcast
  bar's words before anything is sent. The run's chat goes into its record
  (`chat` on `GET /api/runs/{run}` and the record; lists strip it; 500
  worst-case messages stay under the 4 MiB record read) and stays open
  while the run is kept; a resumed run starts a new one. The `send` emit of
  the chat components now names where a message goes ('', `agent`, a
  member).
- **Unread elsewhere** (2g, C4). The admin stream carries `chat` events
  (`eventHub.chat`, from `Options.OnChat` and `Engine.OnRunChat`, as
  droppable as `activity`, reaching no sink), so the browser counts the
  chats it has no page on. `utils/chatUnread.ts` keeps the counts per
  thread in `conductor.chat.unread` with the thread's last opening and the
  last 64 message ids, so the same message from the connection and the
  stream counts once, nothing older than the opening counts, a reload
  recounts nothing seen, and another tab's writes are read back
  (`storage`). `ChatUnreadPill` sits on every session row and run header
  (neutral, never a status colour); the rail's bottom-right number is the
  Events badge plus the unread chat, a capsule's its members' plus the run's
  own, and the tooltip names both ("alone · running · done · 3 unread in
  chat"). A hosted session's chat stays on the host until C5.
- **Hosted chats on the stream** (2g for `conductor host`, C5). A host sends
  each message its session keeps as `chat{sessionId, message}` on its
  control connection (the local session's `OnChat` hook queues it on the
  same bounded forwarder as activity, one goroutine sends in order); the
  server's `HostedSession.HostChat` cleans it (the connection's session
  whatever the host named, the known kinds only, scope `session`, bounded
  ids, cleaned names, the text cleaned and cut to the bound, `to` only as
  `agent`) and the hub's `OnChat` hands it to `eventHub.chat`. A server
  publishing its sessions to a switchyard sends their chat up the same way
  (`Published.OnChat`), so the switchyard's stream shows it as a hosted
  session's. `HostedSession` stays a pass-through for the chat itself: the
  host keeps it and serves its viewers. Found by the chat tests on the way:
  a session's end revoked its links and closed their viewers as "link
  revoked" (4403), racing the status frame, so a guest on a view link could
  miss that the session ended; `DisconnectLink` now closes them as the
  session's end (4410) once it has ended, which the join page already takes
  as ended.
- **The agents' questions in the chat** (C6, the owner's fast follow-up:
  "can we have the agents send questions to the chat as well when input is
  needed?"). A session going `needs_input` keeps the attention's message
  and choices in its chat as a `question` from the agent (`By.Role`
  `agent`, `Options` the attention's, at most six; `askInChat`), and the
  answer, whoever's input cleared the prompt, as a `system` line with
  `event: answered` and `ref` the question's (`answeredInChat`; "Conductor"
  when nothing named the person). A run member's question and its answer
  go into the run's chat too, on the member (`tellRun`). The thread draws a
  question amber-tinted, its choices as buttons for a controller while it
  stands (`answeredQuestions` in `utils/chat.ts`), typing the choice's
  input as the quick-reply bar does: into the session on its page and a
  guest's, into the member from a run's chat (`useQuickReply`, which now
  reaches a link's server too, for the guest on a run link). A question
  counts as unread like any message; the answered line never does. A
  question of the longest message with six of the longest choices fits the
  control frame (`TestAQuestionFrameFits`).

### Verified (round 11)

- S7: `phone.spec.ts` at 390×844 with touch: `/` lands on the list page with
  the filter on top and no sidebar list or hamburger; the bar's five targets
  are 44 px and the Yard's count shows; a prompt's buttons are full width and
  44 px and one answers; a row opens its page and Back returns; a long press
  opens the sheet with Open, Share…, Show in the Yard, Stop…, Cancel, Stop
  asking again in the row, and a run's header's with Open run, Share run,
  Stop run…; More lists the pages, the alerts and your menu. By hand on a
  phone (the keyboard on a reply field, the safe area): pending.
- S6: `sidebar.spec.ts` collapses the sidebar and reads the two counts, a
  capsule holding two members with the amber play icon while review asks
  and its tooltip in words, the news corner on a session given a `done`
  attention, the machine tile on the hosted stub, the stopped run's capsule
  and members dashed, and `+N` opening the full sidebar on Exited; vitest
  covers `railModel` (the order, the counts, the capsule's members and
  label, the folded exited, every tooltip).
- S5: `sidebar.spec.ts` finds no `[data-sidebar-tools]`, opens Alerts from
  the header, lists the account menu's five items, sets a name through the
  dialog (the button then says whose menu it is), and reads the foot as the
  five pages; `theme.spec.ts` toggles the theme from the menu; vitest covers
  `accountItems`.
- S4: `sidebar.spec.ts` drives the keys: `/` then ↓ focuses the first row,
  J K move, Escape leaves; with a page open on one asking session and the
  other's row focused, `1` answers the row's session alone (the transcripts
  and the page's attention say so) and the row keeps the focus as it moves to
  Running; X asks and Escape takes it back, S opens the share dialog, Enter
  opens the row, R from an exited member opens its run. vitest covers the
  shortcuts group.
- S3: a choice clicked in the row (`choices.spec.ts`) and a line typed in
  the row's field (`sidebar.spec.ts`) reach the stub's transcript, clear the
  prompt and move the row to Running without leaving the page; `rowPrompt`
  in vitest, the host-away state among it.
- S2: the hover actions, the in-row stop question, the context menu and the
  run header's actions are Playwright-covered in `sidebar.spec.ts`
  (share from a row, Show in the Yard, a member stopped from its row, a run
  stopped from its header landing whole in Exited, a loose session stopped).
  By hand: the long press on a phone, pending.
- S1 rendered headless at 1440, dark and light, against 3b: the mix of two
  loose sessions (one asking), a run of three (one asking, one exited), a
  hosted session with its machine, Exited folded "· 4" with squares; on a
  run page the block is marked. By hand on the installed app: pending.
- C1 rendered headless at 1440 against 2a (dark and light, the hover
  action) and 2b (the closed tab's count). By hand: pending.
- C2 rendered headless at 390 against 2c (the header's count, the sheet
  open over the terminal, dark and light) and at 1440 against 2d (the bare
  guest page with the panel and the note). By hand on a phone (the keyboard
  pushing the composer up, the drag to full height): pending.
- C5: Go tests for the cleaning in `signal` (every kind, a bad role, no
  id, a bad time, the cut), for the fake host's message reaching the stream
  and a bogus kind costing nothing (`ws_e2e_test.go`), and for a real host
  whose relay viewer's post reaches the stream (`hostagent`); Playwright
  `chat.spec.ts` scenario 7 (a line said in a hosted session counts on
  another person's sidebar row).
- C4: Go tests for the `chat` event's shape and its reach (no sink) and
  for the stream carrying a session's and a run's chat; vitest for the
  store (counted once, never a system line or one's own, nothing older than
  the opening, bounded ids, the read and write) and the rail's unread;
  Playwright `chat.spec.ts` scenario 6 (two messages count on another
  person's row and rail corner, survive a reload, clear on opening and stay
  clear; a run's header counts the run's own chat).
- C3: Go tests for the room (fan-out across members, the replay order, the
  roster, joins coalesced, quiet connections, sends with every refusal),
  the roster's bound (proto) and the run chat over WebSockets with a run
  link, the record and the lists (`crews_test.go`); Playwright
  `chat.spec.ts` scenario 5 (two people on the run page, the composer's
  menu with review skipped and lead typed into, a guest on the run link
  with the view-only note, the run stopped). Rendered headless at 1440
  against 2e and 2f. By hand: a run published through the switchyard from
  the LAN box with a phone on its link, pending.

## Round 10: the startup splash, the sponsor credit, a folder button on every "Runs in" (2026-10-05)

Asked on 2026-10-05, with the round 9 checks: "whenever we show 'runs in' we
should have the same folder button to the right"; "the settings page we
should use the whole width"; a startup banner while the app starts, with the
logo and the build; a copyright; and "sponsored by RockSolid Labs" following
the RockSolid Labs Sponsor Kit (claude.ai/design).

### Decisions

- **The folder button is part of the directory field**, so the crew editor's
  "Runs in" and the launch dialog's working directory both have it. Its
  picker browses the allowed roots only (scope `roots`, no Home), opening on
  the field's text or, when empty, the server's default directory.
- **Settings uses the whole width**: two columns of cards from `xl`, the
  save row under them.

  Since #366 (in #362) one 48rem column, as two columns left a blank beside
  every short card. Since #433 (2026-11-04) the desktop app's Settings fill
  the panel's body up to 80rem, centered beyond: a navigation beside one
  column of sections from `lg`, a sticky row of section links that scrolls
  sideways below it, the section in view marked in forest with
  `aria-current`. A setting is one row (label and description left, its
  control right, at most 36rem) once the column is 48rem wide, a container
  query since the sidebar resizes; stacked below that. The panel's body
  scrolls, never the window. `/settings?section=<id>` (written with
  `router.replace`) opens on a section once it has rendered; the ids are
  `folders`, `running`, `agents`, `accounts`, `switchyard`, `github`,
  `brakeman` and `app`, kept stable, with `webrtc` still read as the Windows
  firewall row of Switchyard (UX3 R54), in `web/app/utils/settingsSections.ts`. A save that
  restarts the server writes the section in view first, or none at the top,
  so the window that follows the server lands where the person was. The
  publishing notice's Settings opens `?section=switchyard`; every other way
  in (the sidebar, the bottom bar, `G S`, `Alt+,`, the palette, the app
  menu) opens at the top, on Settings too. In a browser the notice,
  Brakeman and The app use the width, stacked, with no navigation.
- **The splash** is a small frameless window shown as soon as Electron is
  ready, until the workbench window shows (or 20 s): the Conductor mark, the
  version, platform and Electron, what the app is doing (checking WSL,
  preparing the server, starting it, opening the workbench), the copyright,
  and the kit's "Sponsored by" badge. It is dark, the switchyard pages'
  palette, with no preload; its link opens in the system browser.
- **The credit, in the kit's words** ("Sponsored and maintained by RockSolid
  Labs", linking to rocksolidlabs.io), only where the kit puts it: the last
  row of Settings → The app (desktop and browser), the switchyard pages'
  footer, under the card of a guest's join page on a switchyard, the last
  line of `conductor version` and `--help`, the README, and the splash. Never
  in the workspace, a log or run output. The logos are RockSolid Labs' own,
  bundled (`web/public/sponsor`, `desktop/static/sponsor`), never fetched.
- **The copyright and the license.** "© 2026 the Conductor Authors and
  RockSolid Labs, Inc." (the owner's wording, 2026-10-06), on the splash, in
  Settings → The app and the README; the repository is under the Apache
  License 2.0 (`LICENSE`, with a `NOTICE` naming the holder and keeping the
  RockSolid Labs and Conductor marks out of the grant), named in Settings →
  The app, the switchyard pages' footer and the README.
- `GET /api/whoami` gains `version`, for The app card in a browser.
- **Tests at both ends, as a rule** (AGENTS.md, 2026-10-06): every feature
  ships with a Go test and a UI test (vitest for logic, Playwright for what a
  person sees); the by-hand list is only for what no harness reaches. With
  it, the browser test of a crew run link through the switchyard, deferred
  in round 9: a second server publishing to the spec's switchyard, Share on
  its run page saying "Works from anywhere", the link listing the members on
  this workbench, a member's terminal through the relay, and a revoke at
  home ending the link there (`web/e2e/switchyard.spec.ts`).
- **What is owed lives in one place**, `docs/tasks-todo.md`: the bugs known
  and the features set aside, by area, each item with the round that found
  or deferred it; the rounds' own "Deferred" lists stay as history.
- **Zoom in the desktop app** (reported on Windows: zoom in did nothing).
  Electron's zoom roles bind Ctrl+Plus, which needs Shift, and on Windows and
  Linux the page sees a key before the menu, where the terminal takes Ctrl+-
  as a control character. The app now takes Ctrl+= / Ctrl++ / numpad +,
  Ctrl+- and Ctrl+0 (Cmd on macOS) before the page sees them, and keeps the
  level in its settings, since the server's port, and with it Chromium's
  per-origin zoom, changes at every start.
- **The zoom level shown as it changes (#431, 2026-11-04).** The owner
  asked on 2026-10-30 for a reset to 100% and for the app to say the level.
  The View menu's reset reads **Reset Zoom to 100%** (it was Actual Size;
  still Ctrl+0 / Cmd+0), and a disabled line above it shows the level
  (`Zoom: 110%`); the menu is built again after every move. Each move by key
  or menu, one at a bound that changes nothing included, is sent to the
  workbench windows of the server's origin (`conductor:zoom`, the bridge's
  `onZoom`), which show it for 1.5 s in one indicator at the top right,
  updated in place with its time restarted (`ZoomIndicator`,
  `useDesktopZoom`): the percent, and "the largest" or "the smallest" at
  249 % and 58 %. It is a polite live region that takes no focus and no
  clicks, its fade off under `prefers-reduced-motion`, mounted in `app.vue`
  so every page has it. A level other than 100% kept from before is said
  once per start of the app, to the first page that asks (`zoom()`'s
  `announce`, `ZoomStart`), not on each page load; a page told a move
  before that answer keeps the move, and a move made before any page asked
  (the splash showing) leaves the level to say. The percent has one
  formula, `zoomPercent` in `desktop/src/zoom.ts` (`Math.round(100 *
  1.2 ** level)`); the page shows what the app sends. A browser, and an app
  whose bridge has no zoom event, render nothing. The stored level, its
  bounds (−3 to 5) and its step (0.5) are unchanged. Tests: desktop
  `zoom.test.ts` (every step's percent, the bounds, `ZoomStart`, and
  `moveZoom`, main's move: at both bounds and to two workbench windows) and
  `menu.test.ts` (the View menu's zoom items); the Electron smoke (the
  menu's reset at 110%, the indicator's words and the level line after each
  move); web `useDesktopZoom.test.ts` and `desktop.test.ts`; Playwright
  `zoom.spec.ts` with a stub bridge (the 1.5 s read up to the fade's start,
  and no transition under reduced motion). Not yet seen in the installed app on
  Windows or macOS.
- **An agent's links open in the browser its settings name (#436,
  2026-11-04).** The owner asked on 2026-10-30 for an agent's links,
  artifacts above all, to open in the browser of that agent's account: two
  accounts of one service, each signed in to its own browser, each run as
  its own agent (a clone with its own `CLAUDE_CONFIG_DIR`, #291). A catalog
  agent takes `browser` `{name, profile?}` (chrome, edge, firefox, brave or
  safari; a Chromium profile directory for the first, second and fourth),
  kept by an override and a clone that leave it out, `{}` the default over
  a replaced agent's; the Agents page's editor has **Links open in** and
  **Profile**, the browsers the desktop app found marked. `conductor open
  <url>`, the MCP tool `open_url` and, for an agent with a browser set and no
  `BROWSER` of its own while `agents.selfService` is on, Conductor's opener
  as `BROWSER` (a script of one
  path, no space or colon, that hands its argument to `conductor open`) all
  reach `POST /api/sessions/{id}/open` (the session's token, never a hosted
  session, `agents.selfService`, an http(s) URL of at most 2 KiB, ten a
  minute). The server starts no browser: an `open` event on the admins'
  stream is claimed by the desktop app's page (the first claim wins, one
  tab), which starts the named browser on its own computer through
  `desktop/src/browsers.ts` (argv, no shell, `.bat` and `.cmd` refused,
  `open -a` on macOS, the default browser when none is named or found) and
  says what became of it; the agent's call answers in one line. With no app
  streaming, after 10 s unclaimed, from a managed run's attempt or a
  Brakeman turn, or when the app that claimed it could not open it, the link
  is offered on the line at the foot of the page with Open. Each open is an `artifact` activity
  entry naming the browser and profile asked for, whatever became of the
  link, which the event bucket never drops. Claude Code 2.1.318 runs `$BROWSER` with the link as its one
  argument when it opens a link on Linux, and Codex 0.163.0 bundles Rust's
  `webbrowser`, which reads `BROWSER` on Linux; both read from their
  binaries, not checked live, and not on macOS. The workbench's own link
  clicks (decision 8 of the issue) are not part of this change. Tests: Go
  (`internal/catalog` browser, `internal/api` opens and the clone route,
  `internal/agents` the opener, `internal/cli` the tool, the command and
  Codex's `env_vars`), vitest (`agentForm`, `opens`), the desktop suite
  (`browsers.test.ts`, `ipc-open.test.ts`) and Playwright
  `open-url.spec.ts` with a stub bridge. Not yet seen in the installed app on
  Windows, macOS or Linux.
- **A stopped run is recorded as stopped.** Stopping a run ends its members'
  sessions first, and the last one ending recorded the run as finished on a
  goroutine racing the stop's own record: about one stop in twenty kept
  "finished" (the CI flake in `TestRunRecordIsWrittenWhenARunEnds`, seen
  at 100 runs under race). A run being stopped is now recorded only by its
  stop, and the record saves keep the order their snapshots were taken in.

### Verified (round 10)

- 2026-10-06, by the owner on the installed v0.6.0-rc.6: the splash, the
  folder buttons and the full-width Settings page, the credit on the
  switchyard pages and in `conductor version`, and zoom (Ctrl+=, Ctrl+-,
  Ctrl+0, the View menu, the level kept) all passed.

## Round 9: the Events page, the switchyard dark, remote sessions in the sidebar, the WSL picker, and the leftovers of rounds 7 and 8 (2026-10-04)

Asked on 2026-10-04: the Events page from its design hand-off; the
switchyard pages dark as their design has them; "the settings in the
windows app opens the windows folders which makes zero sense"; remote
sessions in the sidebar "with an icon above similar to the crew icon", so an
invite no longer takes the app over; the Wall named the Yard and the
Carousel the Roundhouse; and the deferred items of rounds 7 and 8 the owner
picked.

### Decisions

- **The Events page** has three tabs: Feed (default: events by minute, a crew
  member named `<crew> / <member>`, Answer / Open run / Open on the row; beside
  it the last hour as bars, where events go, who reports), Routing (the ten
  events grouped by how loud they are, destinations as switches) and
  Integrations (a table, the snippet of an agent nothing wires open below).
  Since the UX review's P12 (PR-27) the table and the Conductor skill are
  the Agents page's section Reporting to Conductor: each card there says
  whether its agent reports (Reports to Conductor, Not set up with a Set up
  link to its adapter's row, Experimental, No hooks), by one rule
  (`reportStatus`) that the table and the feed's Reporting list read too,
  with installed and injected drawn neutral; `/events?tab=integrations`
  opens the section, and the palette's row is "Agents · Reporting".
  Since the UX review's P12 and P13 (PR-28) the Routing tab is gone too:
  the rules are in the Alerts panel (`AlertsPanel.vue`, at most 44 rem wide,
  the whole width on a phone), under the two switches, with the webhooks of
  `conductor.json` read while it is open. One open state
  (`useAlertsPanel`) is shared by your menu's Alerts…, the palette's
  Alerts… (`action:alerts`, in place of "Events · Routing"), the phone
  More's All alert rules (its switches stay inline above it), the feed's
  Edit routing and `?alerts` on any page of the layout, which the address
  then loses (`useAlertsFromAddress`); `/events?tab=routing` opens it over
  the feed. Below lg the rules' pills are 44 px targets. The routes stay in
  this browser (`conductor.events.routes`).
  The bars are divs; with the Wall's donut gone too, `nuxt-charts` has no
  user and is dropped.
- **The switchyard's pages are dark always**, whatever the system prefers
  (the owner: "the switchyard UI should be the dark mode theme"); no toggle.
- **The Yard and the Roundhouse.** `/yard` and `/roundhouse`; `/wall` and
  `/carousel` redirect, a focus query kept; the keys stay G W and G C.
- **Remote sessions in the sidebar.** Hosted sessions sit under their machine
  (a laptop and its name) after this server's own and the crew runs. A link
  joined from the workbench is kept in the browser (`conductor.joined`, at most
  20, pinned to its server) and listed at the top under "Shared with you" with
  a globe; opening it joins at once, Leave keeps it, × forgets it, and it is
  looked at again every minute. The join page sits beside the sidebar when the
  page has a workbench token (the desktop app, an owner's browser), chosen
  once so a live terminal never remounts; a guest's page is unchanged and
  keeps nothing.
- **The folder picker browses the server.** `paths.browse: any`
  (`CONDUCTOR_PATHS_BROWSE`, which the desktop app sets) lets
  `GET /api/paths?scope=any` list outside the roots; Settings' picker is a
  workbench modal over it, so on Windows it lists the distribution's folders.
  The Electron dialog and the Windows path conversion go.
- **A run's own name** (`Run.label`, given at launch, `conductor up --name`,
  kept by a resume) and **filters on the Runs tab** (state chips, a time
  select, kept in the browser).
- **Render fixes:** handoff edges on an arc of their own, the Yard's
  attention as a slim stacked bar, the phone run header's counts on a strip.
- **The upgrade notice:** a settings file from before the notices existed
  owes the publishing notice, said once on the line at the foot of the page; a fresh install owes none.
- **The switchyard:** the open hosts of one address share one relay bound;
  a host registers under an instance and a local id, which fix its session's
  id, so a switchyard restart gives it back and `registered.links` says which
  links survive; the switchyard keeps the links it mints for such hosts in
  `links/` (a join while the host is away answers `503 host_offline`); and a
  crew run's link is minted there (`link_run`, kept current by
  `link_run_update`).

### Verified (round 9)

- 2026-10-05, by the owner on the installed v0.6.0-rc.4 and the deployed
  switchyard: all nine by-hand checks passed. The upgrade notice, the
  Settings picker inside WSL, an invite beside the sidebar under "Shared with
  you", a `conductor host` session under its machine, a run link from a phone
  across a switchyard restart, the dark switchyard pages, the Events page and
  the Yard / Roundhouse names, the View / Control switch on a Share link, and
  a session that ends taking its links (no revoke error). The one follow-up
  (a folder button beside every "Runs in", Settings using the whole width)
  is round 10.

### Deferred

- An e2e test of a run link through the e2e switchyard (the Go loopback test
  covers the protocol and both servers).
- Pushing an invite to the open window over a bridge event instead of a
  full load; the join route answering a browser origin named in Settings;
  link tokens in the OS keychain; a page behind a machine's sidebar header.

## Round 8: saved crews and runs told apart (2026-10-04)

From the design hand-off "Crews Redesign": one page held both the saved crews
and their runs, a narrow list where each crew carried a "Running" badge and
its runs were unnamed rows ("3", "33s…"), beside an editor that filled the
screen. Nothing said which was the plan and which the thing running.

### Decisions

- **Two nouns, said every time.** A crew is a saved plan; a run is one
  launch of it. "Crew view" is the run page; "Launch 5 agents" is "Launch
  run"; "Stop all" is "Stop"; "Resume run" is "Resume as new run"; "Share
  crew" is "Share". A run is named by its crew and its start ("users api ·
  run started 08:31") with its short id beside it, never by its id alone.
- **Status belongs to runs.** A saved crew never says Running or Ready: its
  row says "1 live run" when one exists, leading to it, and its page shows a
  banner for each live run ("started 08:31 · 3 running · review needs you ·
  docs waits for Start now · Open run"). "Draft changes" became an
  unsaved-changes bar at the bottom of the crew's page that names what
  changed and, while a run is live, says the run keeps the version it
  launched with.
- **One Crews page, two sections.** `/crews` is the home: "Running now"
  (one card per live run: badge, the run drawn as lines, a line per member
  that asks with Answer beside it, up time, Stop, Open run) above "Saved
  crews" (a table: name and goal, the shape in miniature with words such as
  "5 · a chain of 3, 1 by hand, 1 alone", where it runs, the last runs as
  bars, Edit, Launch run). Since UX1 PR-34 the shape and the card are the
  run page's line drawing (`RunLineDiagram`) at two small sizes: the Shape
  column draws a crew with tasks by its tasks (the list's task shape, `GET
  /api/crews?tasks=1`) and any other by its members' start rules
  (`memberNodes`: a member after another needs it), its stations hollow
  and a member started by hand dashed, at most 150 px wide; a live run's
  card draws its tasks lit by their states, or its members by theirs, at
  most 520 px wide with their names. A crew's banner for a live run says
  the run's one sentence (`runStatusLine`), its icon neutral and its edge
  amber only while something needs a person. Since the review of issue
  1024 the table is Crew, Members ("5 members · Claude Code, Codex CLI"),
  Last run (its state's word with its mark, when, how long; "Never run") and
  Launch run, the shape, the folder, the bars and Edit gone from it; a live
  run's card lists each member on a line with its state's word, a
  question's choices as buttons that answer in place; one vocabulary for a
  run (Running, Needs you, Succeeded, Failed, Stopped) and a member
  (Working, Idle, Needs you, Waiting to start, Finished, Failed, Stopped),
  read from the run's own outcome, and one 24-hour clock.
  `/crews/<id>` is one saved crew with Setup and Runs tabs; `/crews/new` the
  draft of a crew not saved yet (the server never derives the id `new`).
  The summary `GET /api/crews` lists carries the goal now.
- **Start rules in words.** "At launch", "After lead is done", "When you
  press Start", each with an icon, in the table's Starts column, on a graph
  node's last line and in the sentence beside the Members heading ("lead →
  core → tests start in a chain; docs waits for you; review starts at
  once"). Graph edges read "when done"; a member started by hand is drawn
  dashed; the column gap grew to 96 px so the label fits. "Runs on" (Server
  / My machine) left the editor: hosted crews come later, and the field
  said nothing until then. The switches of a launch (open the run page, a
  view link, yolo) sit behind the line under "Each run".
- **Stopped is not failed.** A member a stop cut off reads "not started"
  (never started, or `the run is stopped` as its error) or "stopped", in
  grey; red is kept for an error of the member's own, and a run with one
  is "failed" whether it was then stopped or not. The Runs tab's rows carry a
  note: who asks a question, what failed ("tests: exited 1"), how many a
  stop cut off ("3 never started"), who waits for Start now, else what
  changed ("+412 −58 on 5 branches").
- **The chart moved** out of the 240 px column into the Runs tab, drawn as
  plain bars (the last twelve runs; the median, how many needed an answer,
  how many failed) with an amber edge where someone had to answer; the home's
  table draws the same bars beside each crew. `nuxt-charts` no longer draws
  it (the Events page and the Wall still use it).
- **Leaving a share.** The join page's headers have Leave: the terminals go
  (their connections close with them), the card comes back with the name
  kept, and the link still joins. Asked on 2026-10-04: "in a shared view I
  only see the one screen, no way to leave the share".

### Open verification (round 8)

- By eye on the installed app: the Crews home with a run going and one that
  asks a question; a crew's page under a live run; the graph's "when done"
  labels at the new gap; the Runs tab with a failed run (a member whose
  program exits non-zero before its prompt).

### Deferred

- Hosted crews ("Runs on: my machine"), and with them the field.
- A run's name of its own (today the crew's name and the start time).
- Filtering the Runs tab (by state, by date) once a crew has hundreds.

## Round 7: the switchyard as the way sharing works, dark always, the Windows app seeing WSL (2026-10-04)

Asked after installing the first release candidate on Windows: "I want the
conductor app to start in dark mode. I want switchyard to be the default for
sharing! I want conductor to just work when I click share an agent. I want
the names as examples in the UI removed. Also what the hell does 'Runs on'";
and from the Windows app: Codex "not installed" though it is in WSL, and
Settings showing Windows paths.

### Decisions

- **Open hosts.** A switchyard with `switchyard.openHosts` registers a host
  that presents no token, under per-address limits: `openHostSessions` live
  sessions (4), `openHostRegistrationsPerMinute` (6), `openHostRelayKBps`
  (128). A wrong token is still refused; a host token marks a trusted machine
  outside the limits. The relay bound is per connection, so one address may
  relay `openHostSessions` times the bound; a quota per address is deferred.
  The public switchyard runs with open hosts on, `maxSessions` 500 and
  `maxViewersPerSession` 8 (hosted sessions take the viewer cap from the
  config now; the hub hard-coded 32).
- **The public switchyard by default.** Every server publishes to
  `https://switchyard.rslabs.net` (`config.DefaultRendezvousServer`) unless
  `rendezvous.server` names another, `rendezvous.enabled: false`
  (`CONDUCTOR_RENDEZVOUS=0`) turns it off, or the server is a switchyard. The
  token is optional. The desktop app's Settings has the switch, on by default,
  and keeps the four switchyard settings across restarts (they were dropped
  on read). Every test harness that launches sessions sets
  `CONDUCTOR_RENDEZVOUS=0` (AGENTS.md).
- **Links minted at the switchyard are the sharing machine's.** It keeps a
  record of each (dropped when the publication ends, or when a switchyard
  restart re-registered the session and lost them), lists them with the local
  ones (`remote: true`) and revokes them over the host protocol
  (`link_revoke` / `link_revoked`, `error{not_found}`).
- **One-click Share.** Opening the dialog makes a view link for two hours,
  copies it and says where it reaches: from anywhere through the switchyard
  that minted it; or why the session is not there (the server waits up to
  ten seconds for a publication still being made, and a link made meanwhile
  carries `rendezvous: {server, error}`); or what a local link reaches.
  Opening it again shows the link already made (a host may ask a switchyard
  for five links a minute). View is the one-click role: a link that lands on
  the clipboard must not hand out typing rights by accident; control is one
  click more. Crew links are made here, not at the switchyard.
- **Dark always.** The workbench opens dark whatever the OS prefers, under a
  storage key of its own; the theme button switches to light and that is
  kept.
- **No invented names** in placeholders; the launch dialog asks where the
  agent runs only when the workbench is served from another machine.
- **The Windows app and WSL** (E1, E2 of the plan): the server in WSL gets
  the person's own shell's PATH, imported through `$SHELL -ilc` as the native
  app does, so nvm's and npm's bins count; a program found under `/mnt/` is
  named and not used; the settings on Windows are WSL paths, picked inside
  the distribution.

### Open verification (round 7)

- The public switchyard with open hosts on: a `conductor host` with no token
  from a second machine registered and showed in the operator card
  (2026-10-04). Still to see: the desktop app on this PC with nothing
  configured, listed there; Share → one click → the link on a phone on mobile
  data saying "Works from anywhere"; a revoke from the dialog disconnecting
  the phone.
- The Windows installer after E1 and E2: Codex identified inside the
  distribution, `/home/<user>` paths in Settings, a session launched there.

### Deferred

- Run (crew) links through a switchyard.
- A relay quota per address rather than per connection.
- The switchyard persisting its links across restarts.
- A one-time notice in the desktop app on the upgrade that turns publishing on.

## Round 6: switchyard, invites the app opens itself, and ICE from WSL without mirrored networking (2026-10-03)

Asked the same day Round 5 landed. `docs/round6-plan.md` is the plan.

### Decisions

- **The person configures no Windows networking, ever.** Not mirrored
  networking (it changes WSL for Docker and every other tool), not
  `netsh interface portproxy`, not a `.wslconfig` edit: whatever must cross
  Hyper-V's NAT, the desktop app forwards itself. The desktop app on Windows runs a UDP
  forwarder (a NAT in user space) in front of the server in WSL, which puts
  every WebRTC connection on one UDP port (7877) and advertises the Windows
  LAN address; ICE then crosses one NAT, the router's. The installer adds
  the firewall rule when it can; Settings offers it through one elevated
  `netsh` with fixed arguments.
- **Switchyard is Conductor in a mode.** `conductor switchyard` keeps the
  signaling hub, the host route, the links, the join route, the events
  stream and the workbench, answers `403 switchyard` on everything that
  launches, and relays only when `switchyard.relay` is on. Its load is
  signaling and the relayed terminals; one small machine serves many.
- **An invite is a share link the app opens itself.** Every link reply
  carries `conductor://<host>/join/<token>`; the app registers the scheme
  and opens its own join page with `?server=`, which fetches the link from
  the server named (loopback origins answered across origins, the session
  WebSocket accepted from them) and connects there. A machine that publishes
  to a switchyard mints its links there over the host connection (`link`,
  `link_created`), so the URL and the invite are the switchyard's.
- **Round 5 stands.** A reachable server with a certificate is still the
  path for a machine with a public address; switchyard is the path for the
  rest.
- **Paste invites need no server at all.** `/paste` gathers a viewer's ICE
  candidates without trickle into a blob; the session's side answers with
  one (`POST /api/sessions/{id}/paste`, the Share dialog); the data channel
  then runs machine to machine. Most home-to-home pairs connect; carrier
  NAT and office networks do not, and there is no relay, so they take the
  switchyard. A public switchyard may bound what a host relays
  (`switchyard.relayKBps`).

- The switchyard serves no workbench (2026-10-04, from the design "Switchyard
  Pages"): `/` is a server-rendered landing page (what the server is, how a
  link looks, how a machine publishes to it, the status card: version,
  uptime, TLS and its renewal, the relay, the public address, the invite
  form; the operator's figures behind the workbench token), every workbench
  path is a 404 page pointing at the Conductor on one's own computer, and the
  app is served only for `/join/<token>` and `/paste`. The join page names
  the switchyard it was shared through. Both pages are Go templates with the
  brand tokens inlined, so they stand without the app built.
- Restarting the switchyard (2026-10-04, seen live): the publishing server
  retried resuming its old hosted session forever, refused with `4404` each
  time, until it was restarted. A host answered `4404` on a resume now
  registers afresh under a new id (tested against a fake switchyard that
  forgets); links minted before the restart are gone, since the switchyard
  keeps hosted sessions and links in memory. Persisting them is deferred.

### Open verification (round 6)

- Two desktop apps on two home networks through a switchyard on a VPS, one
  of them from WSL in NAT mode: the invite opens the app, the terminal
  connects direct (the transport badge says WebRTC) and falls back to the
  relay when a router refuses. The e2e suite proves the relay path on one
  machine; the direct path needs two networks.
- The installer's firewall rule on a per-user install (no administrator):
  the rule is left to Settings, which must add it with one prompt.
- The `conductor:` scheme registered by each installer (NSIS, dmg, deb,
  rpm, AppImage) and an invite clicked in a browser reaching a running app.

- 2026-10-04, a switchyard on a VPS (a Lightsail nano in Ohio, Ubuntu 24.04,
  a systemd service with a root-only env file, `reach.mode: manual`, the TLS
  listener on 443, Let's Encrypt's IP certificate issued in seven seconds):
  a server on a Linux machine on the home LAN published a shell session to
  it (`CONDUCTOR_RENDEZVOUS_*`, reach off, no TLS of its own); the link was
  minted at the switchyard (`remote: true`), the switchyard listed the
  session as hosted, and a browser on another machine (inside WSL, behind
  Hyper-V's NAT and the same UniFi router) joined it over **WebRTC direct**
  (69 ms) with typing reaching the shell. Both machines share one router,
  so a viewer on another network (a phone on mobile data) is still the
  proof that the path crosses two NATs; the relay fallback is not exercised
  yet. Later the same day the switchyard moved to a domain name
  (`tls.acme.domains`, `publicUrl` on the name, reach off): Let's Encrypt's
  ninety-day certificate came in seven seconds, and the publishing server,
  still dialing the address, failed its TLS handshake ("bad certificate")
  until its `rendezvous.server` was repointed at the name, which is the
  expected shape: a certificate for a name does not cover the address.

### Deferred

- The app forwards the TLS listener into WSL and maps the router from
  Windows (UPnP, PCP, NAT-PMP from the Windows side), so the public-address
  path of round 5 works from WSL with nothing configured by hand. Until
  then the phone test of a public link is done from a machine that is not
  WSL.
- Switchyard rosters and invite lifetimes beyond the share store's: who is
  online, invites that name a person.
- A relay quota per host on a switchyard, for a public one.

## Round 5: sharing without configuration, a test tier, agent identity, desktop, the skill and the crew graph (planned 2026-10-03)

Asked by the user after running round 4 on 2026-10-03; decided the same day.
One plan, `docs/round5-plan.md`; the design of the crew graph and the charts
is handed to Claude Design through `docs/design/crews-graph-brief.md` on the
branch `design/crews-graph`.

### Decisions

- **STUN and ICE connect the terminal channel, not the link.** STUN gives a
  browser or a `conductor host` its public address and port so ICE can form a
  direct UDP path once the join page has loaded from the server; it carries
  no data and makes no HTTP page reachable. What makes a link open from
  outside is a reachable server: a forwarded port, a public address or a
  proxy. Round 5 makes the first automatic.
- **Reach is automatic everywhere, for the TLS port only.** `reach.mode` is
  `auto` by default for `conductor serve` and the desktop app: the server
  asks STUN for its public address and maps external 443 to its TLS listener
  through UPnP IGD, then PCP, then NAT-PMP, all written against the RFCs with
  the standard library and tested against loopback fakes; it renews the lease,
  re-checks the address and unmaps on shutdown. The plain listener is never
  mapped: plain http never leaves the network. `off` turns it off, `manual`
  only discovers the address for a port the person forwarded. `GET /api/reach`
  reports the state and the Share dialog says what a link reaches.
- **No public link until the certificate is ready.** While the server has no
  certificate for the public address, links keep the address the request came
  through and the Share dialog says why. Precedence of a link's base: an
  explicit non-local `publicUrl`; the discovered `https://<ip>` while mapped
  and the certificate is ready; the request's address with forwarded headers
  honoured; `publicUrl`. The notify URL agents get stays local.
- **TLS through lego, ACME only.** `tls.acme` obtains a certificate from
  Let's Encrypt through `go-acme/lego` as a library: for the STUN-discovered IP
  address (an IP-address certificate, `shortlived` profile, six days, renewed
  at two thirds of its life, `tls-alpn-01` on the mapped 443) or for configured
  domains (`dns-01` through lego's providers, `http-01` on a mapped 80, or
  `tls-alpn-01`). `tls.certFile`/`keyFile` serve a pair of the person's own.
  Nothing self-signed, no fingerprint pinning, no redirect from plain http and
  no HSTS (the plain listener serves the desktop window and local hosts). The
  TLS listener is its own (`:8443` by default, mapped from 443). The
  certificate manager serves nothing before the first issuance, so a handshake
  fails cleanly rather than trusting a made-up certificate. Tested against
  Let's Encrypt's Pebble in CI.
- **Mapped is not verified.** The server's self-check through the public URL
  reports "ok" or "unverified", never "unreachable": a router that does not
  hairpin refuses the server's own request while a phone on mobile data gets
  through. A person on another network is the proof, and the open
  verification below asks for it.
- **Local sessions publish to a rendezvous.** A server with `rendezvous`
  configured publishes its sessions to a public Conductor through the host
  protocol, one session per host connection as today; links for them are
  minted on the rendezvous. TURN credential minting (coturn's static secret)
  is optional and last.
- **Every by-hand check gets a tier.** CI runs the stub-agent suites; a
  weekly nightly runs the built-in sites on the network and the recipe flags
  against freshly installed CLIs without accounts; a live tier with test
  accounts (Claude Code and Codex first, keys in a reviewed GitHub
  environment, cheapest models, one-word prompts) runs on a schedule or by
  hand. The stub agent grows an identity, a transcript per session id, a
  trust dialog and Codex- and Claude-shaped reports so the trust hold, resume,
  the title thread, the tiles and the keyboard are tested in CI. Antigravity
  and DeepSeek Harness stay by hand (no automatable sign-in).
- **Agents are identified by their version output.** Each adapter carries a
  probe (arguments and a pattern); the server runs it on the resolved program
  with a timeout and bounds, caches the result and reports `identity` on the
  catalog. The Agents page shows the name and version, names an impostor
  (`goose` on the PATH that is the Go migrations tool), and a crew with a
  misidentified member is refused at launch; a pending or failed probe refuses
  nothing. A saved agent without an adapter is not probed.
- **A stopped run resumes both ways.** Resume on an ended member of a stopped
  run reopens the run in place once its stop has completed; "Resume run"
  creates a new run of the crew in which every member with a resumable agent
  session continues its conversation in its kept worktree and branch, and the
  others start afresh under their start rules.
- **Desktop: Electron, with Windows through WSL2.** A `desktop/` shell packages
  the Go server (macOS dmg and zip, Linux deb, rpm and AppImage) and talks to it
  through a one-line JSON handshake on stdout and a stdin that ends the server
  when the shell dies; the workbench token lives in memory for the shell's run.
  Windows gets no native server: the installer bundles the Linux binary and runs
  it inside the user's WSL2 distribution, with a first-run screen that explains
  `wsl --install`. (Round 6 settled how WSL reaches out: the app forwards,
  the person configures no Windows networking.)
- **The skill's commands are also MCP tools.** `conductor mcp` serves
  report, set_state, ask, form_crew, add_member, run_status and link on
  stdio (JSON-RPC 2.0, one message a line); a server's launch registers it
  with Claude Code (`--mcp-config`) and Codex (`-c mcp_servers.conductor.…`),
  both verified against the CLIs on this machine; `agents.mcp` turns it off;
  `conductor host` does not register it yet.
- **The skill reaches every agent, and an agent can form a crew from its
  session.** The skill is installed at launch for every adapter with a
  skills directory (a file carrying the `conductor:skill` marker, never the
  person's own), and every session gets `CONDUCTOR_SKILL`. A session's agent
  token gains a scoped grant: hand work to a crew, add a member to its
  run, read its run, mint a view-only link to itself; two crews per session
  per hour. An agent never holds the workbench token. Since #1333 the crew
  is a ticket with a plan of a builder and a checker (the session's folder,
  commit and yolo, never more), which a person approves and starts; the
  session is not a member, and one line tells it when the plan is approved
  or declined and when the run ends. The workbench offers the ticket on the
  line at the foot of the page rather than navigating anyone. A needs-input
  report may carry choices that viewers answer with one click.
- **A crew graph and charts, with run records.** The run page and the crew
  editor get a graph (Vue Flow): solid edges for "after X idle", dashed edges
  for handoffs as they happen, one parent per node enforced while editing. A
  run timeline draws each member's bar with its waits and handoffs. Runs that
  end are recorded in `dataDir/runs/` (never terminal output) so the Crews
  page charts a crew's last runs (Nuxt Charts); the Events page charts activity
  per minute; the Wall shows sessions by attention state. No chart with fewer
  than two points.

### Open verification (round 5)

- The crew graph, the run timeline and the charts against a design: there
  was no hand-off (the brief on `design/crews-graph` was never run through
  the design tool), so the owner updates the mockups by hand from the built
  pages. A rendered review on 2026-10-04 (every page at 1440 and 390, both
  themes) found: an "after" edge and a handoff edge between the same members
  share one path, so the count badge covers the label; the Crews card chart
  is cramped in the sidebar column; a stopped run lists never-started members
  as errors; the Events chart is empty on every page load (feed only); the
  Wall donut reads as a spinner; the phone run header truncates its title.
- The skills directories: Cursor, Copilot, OpenCode, oh-my-pi and Amp read
  `~/.agents/skills` and the Antigravity CLI `~/.gemini/antigravity-cli/skills`
  by their vendors' docs (read 2026-10-03); DeepSeek Harness reads
  `~/.agents/skills` by third-party guides only. Each agent, launched from
  Conductor, should list the `conductor` skill (`/skills` or its equivalent).
- A link `https://<public ip>/join/<token>` opened from a phone on mobile
  data: the padlock, the join page, the terminal live. The server's self-check
  cannot prove it. 2026-10-04, from a Linux machine on a home LAN (not WSL),
  `CONDUCTOR_TLS_ACME=1` with reach auto and no email: STUN found the public
  address, no gateway mapped the port (below), so no certificate was ordered,
  the TLS listener refused handshakes with "no certificate yet" and links
  stayed on the request address, as designed. The LAN path passed: a control
  link to a shell session, opened from another machine, joined over WebSocket
  and typing reached the shell. Open until a router maps or forwards 443.
- Router models beyond the loopback fakes: which answered UPnP IGD, PCP or
  NAT-PMP, and which refused (list them here with the firmware).
  - UniFi OS gateway (Ubiquiti), 2026-10-04: refused all three. No SSDP
    answer from an Internet Gateway Device (a raw M-SEARCH from the same
    machine saw only a Roku and a media device), PCP and NAT-PMP refused on
    5351. UPnP is off by default on UniFi and it has no NAT-PMP; turning
    UPnP on, or a manual forward with `reach.mode: manual`, is the way.
- IP-address certificates from the real Let's Encrypt: the rate limits and
  the renewal every few days over a week. Pebble stands in for it in CI
  (`make test-pebble`): an IP identifier over `tls-alpn-01` with a renewal,
  and a name over `tls-alpn-01` and `http-01`, all validated by Pebble
  against the listener, pass on 2026-10-03. 2026-10-04: issued for real on
  a VPS running `conductor switchyard` with `reach.mode: manual` and the
  TLS listener on 443: the order, the `tls-alpn-01` validation and the
  six-day certificate (renewal at two thirds) took seven seconds, with no
  account email. The first order went to the host's IPv6 address, which
  STUN over a plain "udp" dial returned on a dual-stack host; the reach
  lookups are IPv4 only now (`udp4`), and the second order was for the
  static IPv4 address, which `https://<ip>/api/health` verifies with the
  system trust store. The renewal over a week is still to be watched.
- The TLS listener offers HTTP/1.1 only. Whether the WebSocket routes work
  over HTTP/2 (RFC 8441 extended CONNECT in Go's server and the browsers)
  decides whether `h2` can be offered later.
- The first nightly run: every **verify** row of the plan closed with the real
  CLI's help and version output.
- The Windows installer on a machine with WSL2: the first-run screen without
  WSL, the server in the distribution, the agents found, a link from Settings.
  2026-10-04: the release workflow ran for the first time on the tag
  `v0.6.0-rc.1` and, after four rounds of runner-only fixes (Playwright's
  dependencies on Ubuntu 24.04, POSIX-only desktop tests on Windows, no
  `make` on the Windows runner, git 2.55's reading of info/exclude, empty
  signing secrets read as certificate paths, the package version from the
  tag), built every package on the three runners into a draft prerelease:
  dmg and zip for macOS, deb, rpm and AppImage for Linux, the NSIS
  installer for Windows, all unsigned. The installer's walk-through on this
  machine is still to do.
### Deferred (round 5)

- A multi-session host protocol (one `conductor host` serving several
  sessions); round 5 publishes one session per connection.
- TURN credential minting, unless a network needs it.
- `conductor mcp`, the same actions as an MCP server for agents without a
  skills directory.
- Signing and notarisation of the desktop builds until the secrets exist; the
  builds ship unsigned.
