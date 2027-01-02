# Architecture

Conductor is one Go binary plus an embedded Nuxt single-page app. It runs in two
roles.

The names follow the railroad. **Conductor** is the application, where people
direct and supervise the work. **Yardmaster** is the agent harness: it manages
the agents' execution, crews, tools, lifecycle and coordination, the managed
runs of #334. **Brakeman** (#356, below) is the sidekick agent that watches
the work, anticipates problems, summarizes progress and assists the people: an
agent of the person's own choosing that Yardmaster runs for bounded turns, with
the visibility of the operation the person grants it, not a part of the
harness and never a scheduler. **Switchman**, to come, routes tasks
between agents, crews and people.

## Server-hosted sessions

```mermaid
sequenceDiagram
  participant B as Browser (Nuxt + xterm.js)
  participant S as conductor serve
  participant P as PTY (claude, codex, …)
  B->>S: POST /api/sessions {agentId}
  S->>P: start through the Runtime (native: creack/pty)
  B->>S: GET /ws/sessions/{id}?token=… + hello
  S-->>B: welcome, SCROLLBACK…, ready
  P-->>S: output
  S-->>B: OUTPUT frames (fan-out to every viewer)
  B->>S: INPUT / resize (control role only)
  S->>P: write / TIOCSWINSZ
```

Every server session's process starts through a Runtime (`ext.Runtime`,
`docs/plans/runtime.md`): `createLocalSession` builds its argv, folder
(opened and checked) and environment, and hands them to the Runtime's
`StartTerminal`, which answers a terminal the session drives through
`session.RuntimeProcess`. The server keeps two Runtimes, set in `New`: the
native one (`local.Native()`, `pty.Start` as before), which a person's
session, a resume, a legacy crew's member and an attempt of a run the
offered one declined start in, and the one its engine offers managed runs,
the registered one behind the guard (its `Takes` within `ext.TakesWait`, a
process method's panic logged at error and refused, and the terminal and
the service it answers guarded too: a panic in one of their methods is
logged at error and ends that process, never the server; a stop of it
that fails leaves it running and not done, and the next stop asks the
Runtime again, under an ended context too; one that succeeds ends it
before it returns, so the session records its exit code) or, with none
registered, the native one; an attempt's session starts in its run's
(`crew.LaunchSpec.Where`). `conductor host` starts its command the same
way, through `hostagent.Options.Runtime`, the native one, whatever is
registered.

`internal/session.Local` owns the PTY: a pump goroutine copies output into a
256 KiB ring buffer and broadcasts it to subscribers. Each subscriber has its own
bounded queue; exceeding 1 MiB of backlog evicts it as a slow consumer, and the
client reconnects to get a fresh replay. Each subscriber's own goroutine writes
its frames and then closes its transport; ending a subscriber only marks it,
so a transport that stops taking frames, or takes its time to close, holds up
neither the pump nor anything else under the session's lock. A revoke waits
for the link's viewers' transports to close, all at once, holding no lock.
What was queued for a subscriber is dropped as it ends, but for one the
session's end closes (its link ends with the session): it is written first,
the session's last output and its status, unless its link is revoked or
expires meanwhile or the session leaves the server, and a server cuts a
connection that has not taken it 5 s after the close. A hosted session's
viewers on the server are closed and drained the same way at its end; a
revoke is never drained.

`Local.Submit` is the one way Conductor types into a session (a crew member's
prompt, a handoff, a broadcast) and the way a reply box's `submit` message is
typed: the text, as a bracketed paste while the program has that mode on (the
pump follows `ESC[?2004h`/`ESC[?2004l`), then, 250 ms later, a carriage return
written on its own, one submission at a time per session, with no lock held
across the pause (which, in a session with a trust watcher, lasts until the
watcher has looked at what was drawn since the text), cancellable, and never
written twice. A submission whose link no longer opens the session (revoked,
expired) before its carriage return is written gets none: if its text is
typed, the session's turn stays held (`holdTyped`, attention `source:"submit"`)
until a person's INPUT, or the session's end, so no other line joins the
text. A person's INPUT stays
raw. The same pump treats output that only sets the window title as no output,
watches the screen's text for the agent's workspace-trust question
(`Options.TrustPattern`), and an INPUT that is only a terminal's automatic
reports answers nothing. A session that ends clears its attention as it ends.

## Accounts and capacity

An agent's login and its usage sit beside the launch (`docs/plans/capacity.md`,
Program item AC1; `docs/protocol.md`, Capacity). `internal/capacity` keeps
**accounts**, references to an agent's own login on this machine (an adapter
that moves its login folder, Claude Code's `CLAUDE_CONFIG_DIR` and Codex's
`CODEX_HOME`, a label and that folder), in `capacity/accounts.json`, written
only by the server holding `capacity/owner.lock`; every adapter also has
`default`, the agent's own login, never stored. Nothing in a folder is read and
no credential, email or provider id is kept.

```mermaid
flowchart LR
  L[a launch: session, resume, clone,<br/>member, attempt, Brakeman turn] -->|binds once, before its process| A[account: folder variable set]
  R[POST /api/capacity/read<br/>the admin's] --> C[capacity.Cache<br/>5 min a key, memory only]
  C -->|internal/agents' readers:<br/>the tool's own commands| T[claude / codex]
  C -->|OnRead| E[capacity event, the page reads again]
  C -->|OnRead, a reading that warns| W[Brakeman's background role]
  C -->|kept readings| V[GET /api/capacity: the view]
```

**A launch is bound to its login.** One function starts every server session
(a person's launch, a resume, a clone, a crew member, a managed run's attempt,
a Brakeman turn), and it decides the login there, once, before the process
starts: the account the launch names, or its adapter's default at that moment.
The account's folder is set as the adapter's variable over everything else the
environment holds, the account is held against removal until the process
ends, and what the session was bound to (its binding) is kept with the
session, the run and the record, so a resume, a retry or a continuation starts
only on the same login and a changed default moves nothing launched. The
folder and the login's fingerprint are in no reply.

**Capacity is read, never acted on.** A **reading** is what an agent's own
tool reported of a login's usage (`internal/agents`' usage readers: Claude
Code's `auth status --json` and `/usage`, Codex's `app-server`, each through
its documented commands and output, never a credential file), kept by
`capacity.Cache` in memory only: a key (an agent and an account) at most once
in 5 minutes, two reads at once across the server, eight readings a key. Only
the admin's `POST /api/capacity/read` starts a read; every `GET`, a page's or a
Brakeman turn's, answers what is kept. A reading is shown as a **view** (the
provider's windows with their share used, reset and severity; its credits and
limits; Conductor's own counts apart, marked an estimate) in Settings'
Accounts, the session launch dialog, a crew's launch sheet and a ticket's
launch. The panel warns at a window at the provider's warning or critical
severity, at 90% used, or at a limit the provider says holds, and the launch
stays enabled: no reading refuses, delays, pauses or reroutes anything, and
`internal/crew` never imports `internal/capacity`.

**Brakeman reads it under its Capacity class.** A turn reads the views
(`GET /api/capacity`) and cites a reading as a `capacity:` ref, which a brief
keeps as the server held it. A reading that warns, as the panel warns, also
wakes Brakeman's background role: the cache's `OnRead` notes the key and the
reading's time (it never waits), and the role's next pass turns the note into a
wake of the source `capacity` whose subject names the agent and the account by
their ids alone, admitted by the Capacity class alone; a reading of the agent
and account Brakeman's own turns launch on wakes nothing. Brakeman may propose
waiting for a reset, holding named work, fewer members at once or another
model or agent already configured, never another account of the same provider
because this one is near its limit.

## Developer-hosted sessions

```mermaid
sequenceDiagram
  participant H as conductor host (laptop)
  participant S as conductor serve
  participant B as Browser
  H->>S: GET /ws/host + register
  S-->>H: registered {sessionId, secret, iceServers}
  B->>S: GET /ws/sessions/{id}?token=…
  S-->>B: welcome {transport: webrtc, iceServers}
  S->>H: viewer_join
  B->>S: SIGNAL offer / ice
  S->>H: offer / ice
  H->>S: answer / ice
  S-->>B: SIGNAL answer / ice
  B-->>H: data channel: hello, INPUT…
  H-->>B: welcome, SCROLLBACK, OUTPUT…
  Note over B,S: no channel within relayTimeoutMs → SIGNAL relay
  S->>H: relay_start
  B->>S: INPUT (WebSocket) → RELAY[viewerId] → H
  H->>S: RELAY[viewerId] OUTPUT → B
```

The host reuses `session.Local` unchanged; only the sinks differ (a pion data
channel with backpressure, or a relay sink that wraps frames in RELAY envelopes).
Everything the host writes on its control connection goes through one writer
per connection (`hostagent/controlwriter.go`): the host's own messages ahead
of the relayed frames, the relayed viewers in turn, and a socket whose writes
never wait, so the WebSocket library's own time limits (a write's, a ping's
answer) never fire on a server that reads slowly; a relayed viewer whose frame
waits too long for its turn is let go alone, and the connection is given up
only when its socket takes nothing for two minutes.
The server tells the host on that connection when a link goes, in a lane of
the server's own that its writer takes ahead of the frames it relays
(`signal.HostConn`): the link's viewers are closed first, and what of
theirs was still queued is dropped as the writer comes to it, so nothing of
a viewer of a link reaches the host after the link's going. What a viewer
who joined through a link sends (a line, a key, a save, a read, an editor's
open, a chat post) is acted on only while its link stands
(`AttachOptions.Authorize`, which an attach needs alone) and the host
vouches for its server (`AttachOptions.Fresh`; `hostagent/liveness.go`): a
ping of the host's own, sent within 15 s, answered, nothing else counting
(see docs/protocol.md, the host control connection). The host pings as a
viewer joins through a link and every 5 s while such a viewer, or something
of theirs, is there; a first line waits for its join's ping to be answered.
A connection that stops carrying anything without either end closing it,
or whose server pauses its reading for longer than the bound, is then a
link gone for what they send, as a connection lost is, and one the host has
pinged and heard nothing on for two minutes it gives up. The server, for
its part, pings the host every 5 s while a link a viewer joined the session
through stands (`api/ws_host.go`, `hostKeepalive`), for older hosts. The
host's control connection's read loop waits on nothing but the read: a
save's parts and an offer's answer run off it, a save's in a bounded,
ordered queue of the viewer's, as its keys and editor requests do.
A relayed viewer the
server holds more than 512 KiB for, unwritten, is behind (`viewer_behind`):
the host holds its frames until it catches up, as it holds a WebRTC viewer's
while the data channel is full, so the shared connection carries what each
relayed viewer takes.
The hosted agent's hooks report its attention to the host on its own
machine (`hostagent/localreport.go`): `conductor host` listens on a
unix-domain socket in a folder of mode 0700 of the user's own, made before
the agent's process starts and named to it in `CONDUCTOR_HOST_SOCKET`.
`conductor notify` posts the attention route's request there with the
session's agent token, which the host minted and checks; the host applies
the report to its session through the calls that spend the session's
bucket and tells the server on its control connection, now or as its next
connection starts, so a report made while that connection is down is not
lost; the agent's own session id a report names goes to the server on
`agent_session`, which keeps it in the record as its attention route does
(`hostagent/agentsession.go`), and a host whose server does not say it
takes that names no socket. The sender posts to the server's route only
when the socket cannot be reached; a host's refusal is a refusal. The agent's events go to the socket too (`CONDUCTOR_HOST_EVENTS`), and
the host records them in its session; the entries its session records
reach the server on its connection, and, to a server that says it takes
their numbers (`registered.activitySeq`), are kept until the server took
them (`hostagent/activitykeep.go`): those recorded while the connection
is down are sent as the next one starts, in order, each once, and when
more than the host keeps were left out the server records that entries
may be missing. Every process of the user can
reach the socket, other sessions' agents among them: the per-session token
tells one session's agent from another's, as on the server's route (see
docs/protocol.md, The host's socket).
The server never sees terminal bytes on the WebRTC path and never runs the
command. On the relay path it carries them and can read them; and since it
carries the signalling and tells the host each viewer's role, a host trusts
its server with both.

## Reachability

What each piece does when a link crosses a network boundary:

- **The server** serves the join page, brokers the WebRTC signalling of a
  hosted session (offer, answer, candidates) and relays its terminal channel
  when no direct path forms. Everything a guest does begins with an HTTP
  request to it, so a link works only where the server is reachable.
- **STUN** (the `iceServers`) answers a browser or a `conductor host` with its
  own public address and port, so ICE can try a direct UDP path for the
  terminal channel. It carries no data and does not make an HTTP page
  reachable.
- **TURN** (none configured) would relay the terminal channel through a public
  relay; Conductor's own relay over the host's WebSocket does that job today.
- **A forwarded port, a public address or a proxy** makes the server
  reachable. That, and only that, makes a link open from outside.

Two packages make a machine behind a home router reachable with nothing
configured: `internal/reach` asks STUN for the public address and maps the
TLS port on the router through UPnP IGD, PCP or NAT-PMP (the plain port is
never mapped; the lease is renewed and deleted on shutdown), and
`internal/certs` obtains a certificate from Let's Encrypt through lego for
that address (an IP-address certificate, `tls-alpn-01` on the mapped 443) or
for configured domains, keeps it under `dataDir/tls` and serves it on a
second listener (`tls.listen`), HTTP/1.1 only. The manager serves nothing
before the first issuance. Share links take `https://<public address>/…`
only once the port is mapped and the certificate is ready; until then they
keep the address the request came through. A mapping is reported as
"mapped", never "reachable": the server's own check through the public
address is often refused by the router (no hairpinning), so a person on
another network is the only proof. `conductor serve` wires the three: the
mapper tells the certificate manager the address once the port is mapped,
and the API reads both for `GET /api/reach` and the link base.

Every server publishes its sessions to a switchyard by default (`rendezvous`
in the config: the public `switchyard.rslabs.net`, another one, or off), so
a link works from anywhere whatever is in front of this machine:
`hostagent.Uplink` registers each local session with the public
Conductor over the host control connection, exactly as `conductor host`
does for the process it runs, one connection per session; the rendezvous
lists it as hosted, serves its viewers over WebRTC or its relay, and mints
the links; the local server chains its session hooks to the publication so
attention and activity travel both ways, and ends the publication when the
session leaves.

## Crew runs

A crew run is `internal/crew`'s `Engine`, and every member is an ordinary
server session: the engine starts it through the `Launcher` interface, which
`internal/api` implements with `createLocalSession`, the one path
`POST /api/sessions` takes, so the working-directory check, the catalog
lookup, the environment and the hook injection are the same as for any
session. The session carries its run in `Info.crew`, and its process gets
`CONDUCTOR_CREW`, `CONDUCTOR_RUN`, `CONDUCTOR_MEMBER` and `GOAL`. With
worktree isolation the engine first makes the member's worktree
(`gitcli.AddWorktree`: `git worktree add --no-checkout`, then the checkout
inside the new worktree, so that the configuration its branch and git
directory include is the one looked at; argv, never a shell, through
`gitcli.Run` like every git Conductor runs: command-line configuration turns
off the hooks, the file system monitor, the pager, external diff and text
conversion, the editor, credential helpers, transports and every clean,
smudge and process filter the configuration may name) and starts the member
in its own worktree under
`<cwd>/.conductor/worktrees`; it removes only a finished managed run's, once
its work is merged (`tidy.go`, below). A launch returns once the
sessions exist; a goroutine per member, on the run's own context, then waits
until the session is ready (its agent reports `needs_input` or `done`, or its
output goes quiet, and it is not between two screens of its start), held while
a trust question shows, and submits the role prompt with `Local.Submit`,
stamping the member prompted just before the carriage return. The engine
listens through two hooks that never wait: a sink on the activity fan-out
(`Engine.OnActivity`, beside the webhooks) sees every entry of every session,
starts the `after` members when a member first reports `done` and takes a
member's `handoff` events, and the session change hook (`Engine.OnChange`,
chained after the SSE publish) wakes the handoffs queued for a member when it
leaves `needs_input`: a prompt that is cleared records no entry, only a change.
Handoffs and broadcasts are submitted unless the session waits, a look at the
attention state made in the same step that finds the prompt a write would
answer, and a prompt raised during the pause keeps their carriage return back,
so neither ever answers a prompt. What changes in a run without a session
change (a member reserved, started, prompted or ended, an entry in its log, a
stop) is reported through `Engine.OnRunChange`, under the engine's lock and
without waiting, as a `run` event on `/api/events`, and a forgotten run as one
with `removed`; the browser's live store reads the run again, so no page
polls. A run's state (running, needs input, stopped, finished) is derived each
time it is read. The run log's note of a delivered handoff carries the two
members as fields (`byName`, `to`), which the crew graph on the run page
draws as dashed edges beside the solid "after" edges of the start rules; the
layout is the client's (`web/app/utils/crewGraph.ts`: column by depth in the
forest the rules form, row by crew order), and the editor's graph holds the
same rules as the server (one parent, no self edge, no cycle) before a save. `Engine.ResumeMember` starts an ended member again in its
worktree, resuming its agent's own session through the agent's session recipe
when it can. Runs live in memory, as sessions do;
run links are share-store links scoped to a run (`Link.RunID`), which the
server resolves to the run's member sessions through `Engine.MemberOf`.

A crew with tasks launches a **managed run**, Yardmaster's (#334): the same
engine with its truth in the ledger (`internal/crew/ledger`, one SQLite database per data
directory) instead of memory. `task.go` dispatches each task as an attempt
once the tasks it needs have results: a reservation among the server's
sessions, a worktree at the commit the task starts from (its first need's
result, or the run's base) on the branch `crew/<run>/<task>.<n>`, the task
written into it as `.conductor/task.md` and `task.json`, the worktree made
usable by the crew's project manifest (below), then the member's session
through the same `Launcher` and one typed line saying where the task is and
how to submit. The attempt's
session submits its result with its own token (`POST
/api/sessions/{id}/task/result`, the `task_result` tool or `conductor task
result`): the commit at its HEAD, refused while the tree is dirty or the
commit does not descend from every input. `verify.go` then runs the task's
checks against that commit in a detached checkout through `internal/proc`
(argv, a timeout, the process group ended with the run, the output's head and
tail), in one turn of the machine's line (`line.go`), and the checkout compared with the
commit after each; a failing check fails the attempt and the next one starts
from that commit with the check's receipt in its task file (`previous.check`:
the ledger's identity of the row, how it ended, the last 2 KiB of its output)
and its whole log beside it (`.conductor/previous/check-<id>.log`), read from
the ledger, so a continuation's first attempt gets the same after a restart.
Where the result goes to one review alone, which begins beside its tests
(`Task.BesideTests`, the ready-made crew's), only the commands that say whether it
builds decide so. The result is then taken, its review begins, and its other
checks run on in the same checkout (`tests.go`): one that fails runs once more,
then on the run's base in a checkout of its own, and what the change broke joins
the review's findings, whose decision waits for them. No test tool is known by
name: an exit of 0 is a pass, and of one that fails on the base too the review's
agent says what is new, with both outputs beside it (`compares`). What passed before
on the same git tree, in a checkout made ready the same way, is not run again
(`Ledger.Ran`). Files that the project needs and git does not keep, which the
operator named in the ticket's plan, are read once as the run starts and copied into
every worktree and checkout before anything runs there (`files.go`).
A review's `needs_changes`
reopens the task it reviewed and withdraws, transitively, whatever rested on
the result, once by itself: the check of that fix is told to try only what
failed and what changed, and when it asks for changes too, a person is asked
(`secondcheck.go`). Every transition is one ledger transaction committed before the
side effect it precedes (the reservation before the worktree, the launch
before the session, the typing before the line, a check before its process),
so a crash leaves intents the next start concludes: `ledger.Recover` marks
what was open, the records are rewritten from the ledger, and
`continue.go` makes a continuation of an interrupted run that keeps the
results that stood, verifies a candidate again and dispatches the rest, the
attempts spent before counting against the tasks. A person's commands (pause,
retry, cancel, accept) are `commands.go`'s receipts, written in the change's
own transaction, so a repeated command answers the same receipt. `messages.go`
carries the members' durable messages, typed after the recipient's task line,
and `checkpoints.go` an attempt's blocker and checkpoints, where the next
attempt starts after a session is lost.

A managed run's work that waits on a person waits on a **durable
decision** (DR1, `docs/plans/decisions.md`; `docs/protocol.md`,
Decisions), Yardmaster's record in the ledger (`decisions`, `dr-<n>`,
never reused, with its responses, history, holds and refunds) rather
than the session's question. An attempt's agent asks one with the
`decision_request` tool or `conductor task decide`, over its own token:
`decisions.go` (`RequestDecision`) commits it bound to its subject (the
commit at the attempt's HEAD, a candidate, a file's blob, or the run's
plan revision) and answers `open` at once, and the agent ends its turn
or goes on with work that does not depend on it; the session shows a
question that mirrors the record (`Local.TryAskDecision`), which only
the decision's application answers, so no viewer's reply, a guest's
with control included, can answer it. A ticket's approved plan revision
that names decisions opens one gate per decision in the run's first
transaction, before any attempt (`openGates`), and `pump` starts no
task a gate holds; the run's other tasks go on. The operator responds
through `POST /api/decisions/{id}/respond` (the card on the run page,
the session's bar, Needs you, the palette, the ticket page, or
`conductor decision respond`): the response is committed first, under
a client-minted id and the revision the person saw (`Tx.Answer` is
conditional), so a resend gets its receipt and a second response is
told who answered; then Yardmaster checks the subject, the policy and
the asker again and applies it, recording how: typed into the asking
attempt's live session by its member's deliverer, ahead of its
handoffs; read by the task's next attempt in its task file (the
Decisions section of `.conductor/task.md` and `task.json`,
`decisions_taskfile.go`); a gate's tasks released, or cancelled with
the rejection's words. An attempt that ends while its decision is open
is given back (`decisions_wait.go`): it is not counted against its
task's three attempts (`decision_refunds`, the record's `refunded`
row), and one whose agent has ended its turn is parked when its member
or its slot is what keeps a ready task from starting. A subject that
moves supersedes the approval of it (a new candidate, another blob of
the file), and the transaction that gives a run its outcome cancels
every decision of it not final; a stop cancels none. Across a restart
nothing is lost or done twice: the records are the ledger's, an answer
recorded while the run is not running waits for the run to be
continued, the continuation takes the decisions and their holds
(`decisions_continue.go`, `Tx.MoveDecisions`) and applies the answer
once, through the task file, and a typing a crash cut is marked
uncertain, never typed again. The free build's one approver is the
operator; after each commit the server sends the `decision` event and
notification and tells the decision router (`ext.DecisionRouter`) of
the record.

A crew may list **people** beside its members (HM1, `people.go`): local
labels, never started (no session, worktree, launch slot or agent token),
each holding at most one of four responsibilities in the crew
(architecture owner, product owner, security reviewer, acceptance
owner), and a task may name its accountable owner, falling back to the
acceptance owner (`TaskOwner`). A run keeps its people as its chain's
launch row keeps the crew, and an attempt's task file says who answers
for the work. A decision names whom it is for, `role:<responsibility>`
or `person:<name>`: a plan revision's decision in its body, which the
proposal resolves against the crew it takes and the launch hands the
engine beside the package, never in it (`crew.Planned.For`, so the
package stays the version every build reads; a gate asked again reads
the label from the record of the decision it follows), and an agent's
in its request. `Holder` resolves the label over the run's crew as launched in
the transaction that opens the decision, and the request keeps the
person it named (`for`), so a later edit of the saved crew changes
nothing about it; a route to a person or a responsibility
(`RouteDecision`) changes it only while the decision is open, at the rev
read, bumping the rev, so a response is always for the person the rev
it read named. The operator still answers every decision under
`local/1` (decision D4); the receipt keeps whom it answered for beside
who answered, and the typed line and the task file say both. A person's
page lists the decisions for them (the ledger's filter on
`$.for.person`).

A managed crew may carry a **project manifest** (EN1, `manifest.go`): what
makes a fresh tree of the project usable, how it is checked and how it is
cleaned up. It is not an agent's recipes, which are the catalog's. It is
either the crew's own, counted by the server at each change (a receipt names
it `crew:<revision>`), or `conductor.manifest.json`, read at each tree's
commit (`file:<blob>`), so a task that changes it is checked by the manifest
it changed; a crew saved with `setup` runs it as the manifest's setup phase.
A tree is the attempt's worktree or its result's checkout. `steps.go` makes
each one usable before the member's session or the first check rests on it:
the manifest resolved and its host names checked (`env`: only names the
server's `envPassthrough` allows and its environment has), its ports drawn
(`CONDUCTOR_PORT_<NAME>`, leased by the engine until the tree ends), its
state directory made (`.conductor/state`, through an `os.Root`), its setup
steps, its services (the Runtime's `Serve`, under the run's teardown
context, never the attempt's), its readiness probes (a command, or one `GET` on the
loopback with no redirect followed), then `tree.ready` with the preview. A
worktree is ready without its services: they are the attempt's *app*, which
`app.go` starts once its agent or a person who opens its preview asks, and
which nothing of Conductor's stands in for until then (nothing listens on
its ports, so an agent that frees a port ends no one). A setup step that is
an npm install shares its packages between the trees (`packages.go`): the
first tree's `node_modules` is kept as a set under
`.conductor/packages/node_modules/<command>/<what it installs>` (under that
name, so that a test runner or a linter of the project's own folder passes
over it) and shared with the next tree (`shareFile`: a clone of each file on
macOS, where a volume that makes none installs in every tree; a hard link
elsewhere), npm confirming it there; npm replaces a file rather than write
into it, so a tree's change is its own, and a set is handed on only byte for
byte as npm left it. (While two trees have one hard-linked
file, what a program writes into it in place shows in both, as with pnpm's
store.) The
checkout runs the manifest's verify steps after the task's checks. The
prerequisites run once per run in the crew's directory before the first
attempt, and again at each unpause. Every step goes through the tree's
executor (`treeExec`, the run's Runtime's) and is a receipt: a `checks`
row with its phase (a `prerequisites` row for a prerequisite) holding its
command, directory, manifest, exit, timing, words, log and SHA-256, read
through `GET /api/runs/{run}/tasks/{task}/attempts/{n}/steps` and `GET
/api/runs/{run}/prerequisites` with their logs, from the ledger, so a run
the engine has let go reads the same. A step that fails in a tree the agent
has not touched is the host's or the manifest's: the attempt is not
counted, the task says which step failed, and the dispatch pauses with the
words (`pausedWhy`); one that fails in the checkout of a result is the
result's, counted as a failing check is. However a tree ends (a result
taken, a check failed, a cancel, a withdrawal, a stop, the server's
shutdown), `endTree` waits for it to be quiet, stops its services, runs its
cleanup steps, releases its ports and records `tree.ended`; the folder
stays. Once a run is finished its members' sessions end with their agents'
turns (a failed run's stay, for whoever decides what becomes of it), and once
every result it took is merged its folders are removed
(`tidy.go`, looked at every minute from `RunMaintenance`): merged is what the
crew folder's own branch, the one it follows or the one `origin` calls its
own holds, as this repository knows them, by ancestry or by content
(`gitcli.AllIn`, a `git merge-tree` that changes nothing, now or at the
commit that squashed the work, so a squash and a rebase count whoever hosts
the repository), and a folder with anything of its own (a commit, a change, an
unknown file, a repository or another crew's tree, also where git ignores it)
or somebody in it, a process that outlived its session's stop too, stays, as
every branch does. A stop ends the run's services beside its sessions before
`recordStop`, and the server's shutdown arms a cut-off first
(`Engine.Draining`) so the teardown fits its budget; a service or a check a crash
left running is reported at the next start, never signalled. The run page shows
the receipts under each attempt (`RunAttemptSteps.vue`) and the
prerequisites above the tasks, the header's `paused` badge with its words
and `cleaning up` while trees end, and Open preview on the task's row and
in the palette while the attempt's `preview` is set: a new tab, since the
preview is on the server's loopback, not proxied, and an iframe of it would
be mixed content under TLS.

The same goroutine beside it watches the room on the machine (`room.go`,
`WatchRoom`, every ten seconds; none on a switchyard, which runs no crews):
`internal/sysres` reads the free disk of the default folder and the memory
available, `room` adds what the crews take, and the server tells every page on
the events stream (`internal/api/room.go`). A run that has not begun asks
`roomFor` as its first attempt is dispatched, or as its members start in a crew
without tasks; while the machine is low the attempt is given back unspent, the
run's `waits` says what is low, and nothing of it is dispatched or started by
hand until `beginNext` begins it, one run at a look and the longest waiting
first. It has begun once an attempt had its place among the sessions, so a run
that finds none is looked at again (`retryPlaces`), as is one continued from a
run that only waited. What a run took (`took.go`) is counted at the native
Runtime: `Engine.Metered` wraps it, for the engine and for the sessions the
server starts, and counts every program started for a run (`ext.ProcessRef`)
while it runs, by what it and its descendants hold at each look, and as it
ends, by the processor time the kernel gives with its exit. An agent's record
is read once as its session ends, one record at a time, for what was used while
that session ran. The folders are measured by the same look that removes them,
every five minutes while a run is at work and once as it ends. All of it is in
memory but the run's own record, which keeps `took`: the next server adds the
folders of a run that ended just before the last one did.

Where a run's trees and checks run is the Runtime's (`ext.Runtime`,
`docs/plans/runtime.md`). The engine offers its managed runs one Runtime
(`Engine.SetRuntime`, the native one by default) and keeps the native one
beside it; a managed run's is chosen once, when it is made or continued,
before it takes the engine's lock: the offered Runtime when its `Takes`
answers true for the run, the native one otherwise, and a legacy crew's run
is offered nothing. Every process of the run's trees goes through that
Runtime's executor (`execFor`, `internal/crew/runtime.go`): its
prerequisites, setup and verify steps, services, readiness probes, ports
and checks, each naming what it is for (`ext.ProcessRef`: the run, and the
attempt and tree for one of an attempt's). Conductor builds each command's
environment (`proc.Prepare`, the filter that keeps its tokens and blocked
loaders out) and the Runtime receives it whole; git, which makes and
compares the trees, stays on the machine that holds the repository. The
native Runtime is `internal/proc`, so with nothing registered a run's
commands run as they always have, natively as the user.

The ledger records where each ran. An attempt's `where` is its run's
Runtime's `Where`, set when the attempt is made and written with its
reservation, before its worktree, its session or any of its processes
exist; every receipt of the attempt (a check, a manifest's step) carries
the same one from its first row, and a prerequisite's carries its run's,
so an attempt and its checks report the same `where` by construction.
`where_ran` is a column of the attempts, checks and prerequisites rows
(schema version 7), and a put of a row with none is refused, so a
Runtime whose rows forgot it fails rather than passing for the native one.
Nothing rewrites it: the recovery concludes states and leaves it, and a
continuation's attempts take the Runtime the continuation was given. The
task read, the steps route and the prerequisites route report it; the run
page shows nothing of it while `native` is its one value.

### A comparison beside a run

A comparison (Program item CP1, `docs/plans/compare-crew.md`) is a crew
shape, not a run type: a crew whose `compare` block names two to four
candidate tasks of one base, each with its approach and, when the
template asks, a review of it, each in a lane of its own
(`internal/crew/compare.go`: the block, its bounds, `Engine.LaneOf`; which
of an agent's routes a lane's session reaches is `compareDoors`, in
`internal/api/compare_doors.go`). It is launched only from a ticket's
approved plan revision, the launch repeating the count of candidates the
person read. When every lane has ended, the run's change that ends the
last one settles the comparison (`compare.settled`) and opens the
selection in the same transaction: a DR1 record of origin `compare`
whose options are the candidates with a standing result, each bound to
its exact commit, then None of these; its recommendation is always none.
A change to a lane before the selection is applied (a Retry, a Check
again, an Accept anyway) closes it, and a new one opens once every lane
has ended again; a stop, a shutdown and a restart leave it as it was.

`GET /api/runs/{run}/comparison` (`Engine.Comparison`,
`internal/crew/comparison.go`; any run of the chain, read in one revision,
at most 1 MiB) gives the measured part from git and the ledger alone: each
candidate's commit, its size, its dependency changes, its test and build
files and its independence from the others, and each expected check per
candidate with the server's verdict (comparable, unknown, not comparable)
and its reasons. Beside it, apart, `supporting` (the candidates' own
summaries, their reviews, Brakeman's draft, asked once when the comparison
settles or by hand) and `selection`. The ticket page's comparison
(`?view=compare&run=`) draws the two as two panels, never one coloured by
the other, and answers the selection through DR1's own card, the same act
as on Needs you or a phone. Only the operator answers it, with a rationale
on every path; the decide grant, a decision link, an agent, Brakeman and a
share link are refused. Once it is applied, only the selected candidate is
continued, reviewed, repaired and delivered; the others keep their
branches, worktrees and receipts, labelled not selected, and refuse their
commands with `409 not_selected`.

## Previews and captures

A preview is served on the server's loopback by the tree's own services
and framed by the workbench, which reads the page through one script, the
preview bridge (`docs/protocol.md`, Preview bridge): `GET
/preview-bridge.js` serves it with the server's own workbench origins
written in, and it answers a parent window at those origins alone. A page
in a browser has the bridge only when it loads it itself (a tree names its
URL as `CONDUCTOR_PREVIEW_BRIDGE`); in the desktop app the shell puts the
same script into the preview frame, whatever page it shows
(`desktop/src/preview.ts`: `WebFrameMain.executeJavaScript` in the main
frame's own children at the preview's origin, a page on the loopback that
is not the workbench under any of its names, the script fetched from the
server's origin alone; a frame that has a bridge already keeps it, the
second idle). The screenshot has two paths, chosen in that order: in the
desktop app the shell takes the pixels of the frame's box in the
workbench's own window with no prompt (`webContents.capturePage`, the box
in whole CSS pixels inside the content, at most 2,048 pixels on the long
side as taken, a PNG of at most 4 MiB (one past it taken again at half
its size, once, as the workbench's own encoding does, then dropped with
words), one at a time per window,
`web/app/utils/screenshotDesktop.ts`); in a browser that can, the tab
cropped to the frame, with the person's permission; else none, which the
capture says. The shell's two channels for these, `conductor:previewBridge`
and `conductor:capturePreview`, answer the workbench's main frame alone
(its top frame, at the server's origin over http(s)): a frame inside the
workbench, the app's own file pages and any other origin are refused, and
each acts on the asking window only. The preload is never put into a
frame, and the shell adds no permission and no webview.

An attempt's preview starts its app: the page asks for it once as it opens
(`usePreviewLabel`), and says in the frame's place that it is starting, or
why it stopped, with a press that starts it again.

Conductor's own app is previewed the same way, from the repository's
`conductor.manifest.json`: a tree's services are a Conductor server of the
tree's own (`serve --dev --token-env CONDUCTOR_TREE_SECRET` on the
loopback, its data under the tree's state directory, publishing nothing)
and the web app's dev server, which proxies to it (`CONDUCTOR_DEV_API`) and,
in the dev build alone, loads the bridge the tree is told of
(`CONDUCTOR_PREVIEW_BRIDGE`) by a tag in its document's head
(`web/nuxt.config.ts`'s `$development`, `web/build/devConfig.ts`), so
the bridge runs before the frame's load rather than once the app starts.
The inner server's token is the tree's secret, minted for that tree and
given only in its environment, so no argv and no file of the repository
holds it; the preview names it as `${CONDUCTOR_TREE_SECRET}`, which the
label puts in for the admin alone, and another page on the loopback, which
`--dev`'s CORS lets reach the inner server, cannot know it. A capture's
record (the revision the server read at the save, the sources checked in
the tree) is the server's, never the client's (`docs/protocol.md`,
Captures).

## Dispatch

Dispatch is a component, Conductor's own work tracking: projects, tickets
with stable keys (`CND-12`), their discussion and their history
(`docs/plans/dispatch.md`). It is not the engine's verb: the engine
dispatches a managed run's tasks as attempts (`task.go`, above), which
the pages and the run log call scheduling, and that stays Yardmaster's.
Dispatch records what was asked for and what became of it; it starts no
process, opens no session and runs no check, and links to a run the
engine made rather than copying it, so the ledger stays the truth of
execution.

`internal/dispatch` is the store, with no HTTP: one SQLite database of its
own (`modernc.org/sqlite`, as the ledger's), opened by the server beside
the ledger with the ledger's pragmas and one connection, and no owner
lock: SQLite's own locking orders writers across processes, and the
schema is made inside the transaction that read its version. Every write
is a typed operation (`Apply`), one `BEGIN IMMEDIATE` transaction that
looks up the receipt kept under the actor and the op id the client
minted, compares the revision the client expects, makes the change with
one `changes` row per field it set, added or removed, bumps the entity's
`rev` once, keeps the receipt and commits, so a reply lost to the network
is asked for again with the same id and never makes a second change; a
refusal of the store's rules is a failed receipt kept alone. The
`changes` log is a ticket's history, and what replication (CS1) will ship
between replicas, merged by the field rules of `rules.go`. A read of more
than one statement (a ticket with its sets, comments, links and close
state; a list and its total) is one read transaction, so a reply
describes one state whatever commits meanwhile. The store sees the engine
only through functions the server gives it: `RunExists` (a run link names a
run the engine holds or has a record of), `SetRunTicket` (the ticket a run
was launched from, by its package) and `SetRunChain` (the runs a run
continues and is continued by). A ticket's attachments are files
beside the database, one per content, named by its SHA-256
(`attachments.go`): an upload writes and hashes its file, holds the hash
with a lease (an `uploads` row) committed before the file is published
under it, and writes the row naming it, the lease dropped in the same
transaction, only once the file's new name is durable (on unix its shard
and then `attachments/` synced, on Windows the move written through). The
sweep at open (`sweep.go`) is the one thing that deletes a file: it drops
the leases older than an hour in a transaction committed before any
unlink, then deletes the files no live row and no lease names, under a
write lock it holds while it does, so an upload paused across another
server's sweep either finds its file named or is refused `expired`.

`internal/api`'s `dispatch.go` puts the store on the HTTP API: the admin's
routes alone, a switchyard's 403 (it opens no store), each write's body
an operation with its receipt in the reply, and replies written with HTML
escaping off, so the largest is bounded by its shape. After every commit,
outside the transaction and on the writer's goroutine, the store's
`OnChange` hands the server what the commit changed in one call, a
change per entity, and the event hub sends the browsers a `dispatch`
event for each, but one for more than 64 of a kind in a project, naming
none of them (a page re-reads what it shows of the project), the
commit's together as one entry of a client's queue, by the `run` event's
path: a client that cannot keep up is dropped and starts over from a
snapshot, never for one commit's size, and no webhook or sink sees it.

The reads are the store's too. A list (`query.go`) is one statement: a
materialized set of the matching ids and sort keys, counted for the
total and sorted for the page, then the page's summaries, every value a
client gave a bound parameter and the cursor the last row's sort keys and
id. Search is FTS5 (`tickets_fts`, contentless): an entry of each
ticket's own (key, title, description, criteria) and one of each live
comment, rewritten in the transaction of the operation that changed them,
so a comment's write re-indexes that comment alone; a query is words,
every term quoted and the last a prefix, and a ticket matches when each
term is in one of its entries. A saved view (`views.go`) is a list's
filter and sort kept as the store checks them, of one project or of
every project. A goroutine prunes the receipts past the newest 20,000
daily; the `changes` log still answers a resend older than that.

Closing is the store's rule, not the page's. Acceptance (`acceptance.go`)
is a fact of its own, recorded for the ticket's owner and against its
criteria as they stand; the close policy's state (`CloseState`: what the
project requires, what is met, what is missing and why) is computed on
every read and never stored, so an owner or criteria changed later read
true at once. A move to `done` is the only change it gates, refused
`close_policy` with what is missing; any other status follows any other.
A `delivery` link is a URL a person adds, which may name the candidate it
delivers (`<run>/<task>/<n>@<commit>`); the API reads that candidate's check
receipts from the ledger when the link is added and the store keeps them
on the link (`delivery.go`), the one fact of a run's evidence Dispatch
records, so the policy's `verified` (a delivery whose candidate's attempt
succeeded and which has at least one receipt on its commit, every one
finished with exit 0 and stable; a candidate with no check is not
verified) is a function of Dispatch's own rows. A `run` link
names a run the engine holds or has a record of, and one live ticket holds
a run's whole chain of continuations: a link into a chain another ticket
holds, by a launch or a link, is refused (`run_linked`).

Three clients reach the routes. The workbench's pages (below) and
`conductor dispatch` use the workbench token, as the admin. An attempt
reaches only its run's ticket, through two routes under the session
(`GET /api/sessions/{id}/ticket`, `POST …/ticket/comments`, by
`taskSession`) with its own `CONDUCTOR_NOTIFY_TOKEN` over HTTP, as every
task tool does: it reads the ticket and comments as `agent:<member>`,
nothing more (`conductor task ticket`, the MCP tools `ticket_read` and
`ticket_comment`). The comment's operation finds the run's ticket inside
its own transaction (`AddRunComment`), so a resend answers its receipt
whatever the run's link says by then.

In the web app, `useDispatch.ts` is the client and `utils/dispatchOrder.ts`
the gate every page's state goes through, the run page's rule per thing
shown: each request is numbered as it is sent and its reply applied only
above the last applied, never below the `rev` shown, and a `snapshot`
resets it, since a store restored from a backup has lower revisions.
`useDispatchOps.ts` sends an operation with a minted op id, the `rev`
shown as `expectedRev` and the display name, once more with the same id
when the reply is lost; a page's edits go one after another, each made on
the ticket as the one before left it. `useDispatchLive.ts` re-reads on the
`dispatch` event: a ticket's page at once for its own ticket and after
the 250 ms window for the rest of its project, a list on its project's
events, nothing polled. A ticket's page embeds `RunTasks.vue`, the run
page's own Tasks rows, for each run it shows, and the run page asks
`GET /api/dispatch/links?run=` for its ticket's chip, or reads a launched
run's `ticket` for its "Launched from CND-12 · plan r2".

A ticket's plan revisions and launches (Program item DS2,
`docs/plans/dispatch-evidence.md`) join Dispatch to Yardmaster without
either importing the other: the API is what joins them. A plan revision
is an immutable record in Dispatch's store, taken whole from a saved crew
with tasks (its members' agents as the catalog resolved them, the base
pinned to a commit, the references at it), approved by the operator
against the ticket's intent. A launch (`api/dispatch_launch.go`) is
recorded before it runs: Dispatch commits it pending with its package
(the ticket as it stood, the revision, the attachments, comments,
references, constraints and decisions handed over, frozen and hashed)
and the run id it minted; the engine's planned launch
(`crew.Engine.LaunchPlanned`, through `crew.Launcher` like any managed
run) writes the run's first ledger row with an insert that refuses an id
the ledger has, carrying the package byte for byte and the ticket's id;
and the API records the launch started or failed by what the ledger
holds, a row being the launch's only when its ticket and its package's
SHA-256 are the launch's. So a resend answers the first launch, no
launch makes two runs or adopts another's, and the reconcile run at the
ledger's recovery (`openLedger`'s `afterRecover`, inside the one
`OnOwned` callback when the lock comes late) settles what a server that
stopped left pending; launches are admitted only once it has finished.
The package travels with the run, not with Dispatch: the ledger keeps it,
continuations carry it, and every attempt is handed `ticket.md`,
`package.json` and the attachments (read from Dispatch's store by their
pinned hashes, `UsePackageFiles`) beside its task files, so an edit of
the ticket after the launch changes nothing of the run; each attempt's
session starts only from the agent selection the revision approved,
checked by the launcher on the catalog entry it starts. A run's evidence
is read through its launch: its run id names the run in the engine, its
record and the ledger, whose rows (attempts, check receipts with their
logs' SHA-256, results, commands) are the truth Dispatch never copies.
`api/dispatch_evidence.go` answers a ticket's runs a page at a time (its
launches, their runs and every continuation, found by walking the chain
both ways, and its hand links), and `api/candidates.go` a run's candidates
by task: each attempt's result commit with the receipts whose `subject` is
that commit, so a receipt is never shown against a commit it did not
check, each with `where` it ran, read from the ledger whether or not the
engine still holds the run. The ticket page reads both again on the
`dispatch` events of its ticket and the `run` events of the runs it shows,
and counts a run's questions from the live sessions, never by polling.

A person's review of a candidate (Program item RV1,
`docs/plans/review-repair.md`) is Dispatch's record and Yardmaster's
repair, joined by the API as a launch is. A review (`dispatch/reviews.go`,
schema version 3) names one candidate, `<run>/<task>/<n>@<commit>`, and
the base its diff was read against, and holds up to fifty findings (on
lines of either side of a file, a whole file, the candidate as a whole,
or a failed check's receipt) and a verdict: Comment and Approve are
recorded and change nothing; Request changes is recorded `pending` and
then applied. The API (`api/dispatch_reviews.go`) checks first that the
ticket holds the run's chain (`ChainHolders`), that the commit is the
attempt's result and that the request fits what the run keeps
(`crew.FitChangeRequest`), commits the review, and sends the request to
Yardmaster as a command with a receipt (`rv.<review>.<try>`): on a run
the engine holds, `Engine.RequestChanges` reopens the task at the
candidate as a review task's `needs_changes` does (one shared transition,
`reopenFor`), and the repair attempt reads the person's findings, with
their ids, lines and the resolution asked, in its task file; on a run the
server no longer runs, only when the person said so (`continueRun`), a
continuation carries the repair (`ContinueRunWith`). The review is then
recorded applied, with the run, the command, the revision and the
attempt, or refused in the receipt's words; a request taken but not yet
settled is left to a worker that `OnRunChange` wakes, and one pending at
a restart is recorded refused by the reconcile, never applied silently:
Request again is a new try, judged against the run as it is then. A
finding's state is never stored: it is its latest mark's, a person's
Resolved, Still open or Withdraw made against a later candidate of its
task (Resolved never on the commit it was made on), with where its lines
are there located by the server (`api/review_locate.go`: same, moved,
changed, gone, renamed) and recorded beside the mark; what a repair
attempt says it addressed (`addressed` in its result) is shown as its
claim. A failed check's receipt is prepared for its repair
(`api/review_repair.go`): the receipt read from the ledger, its class
(`crew.ClassifyFailure`), the attempt before and the criteria, and
whether Check again would be taken now on the newest run of its chain;
Check again (`Engine.Recheck`) verifies that same commit again as an
attempt of its own, with its own receipts, through the run's Runtime like
every check. The ticket page's Review view (`DispatchReview.vue`) puts
the criteria and the plan, the candidate's lineage, its diff, its checks,
the findings, the draft, the reviews sent, the decisions and the
delivery side by side; nothing in it merges, pushes or closes.

### Dispatch: GitHub linking

A ticket can be linked to one GitHub issue or pull request (Program item
IN1a, `docs/plans/tracker-linking.md`), imported from it or linked to it
later, and its delivery and external links to GitHub items are read for
their state and, for a pull request, its checks. Everything is read with
the person's own token and nothing else: `internal/tracker` is the
system-neutral contract and `internal/tracker/github` its GitHub adapter;
the API (`api/trackers.go`, `api/dispatch_external.go`,
`api/dispatch_publish.go`) joins them to Dispatch's store, which keeps a
linked item's last read as a snapshot beside the ticket and never calls
GitHub itself.

**The token.** One token per host, for at most four hosts (github.com or
a GitHub Enterprise Server address), saved from Settings or
`conductor trackers set` into `credentials/github.json` in the data
directory, the one file that holds it, or given to the server as
`CONDUCTOR_GITHUB_TOKEN`, which no file holds. A save is checked with
GitHub first. The token is carried to the API host of its own host
alone, never served by a route, never printed and never logged: a page
and the CLI see the account it belongs to and a fingerprint, an HMAC
under a key the process makes at start, so it tells this server's
tokens apart and changes at a restart. Remove deletes the server's copy
and so stops Conductor's use of the token; it does not revoke it.
Revoking a token is done on GitHub, which the Settings card links to. An
export never carries `credentials/`, and a restore refuses an archive
that holds it.

**Reads and owners.** A linked item is read when a person asks (import,
link, Refresh, a link's Read again) and when a ticket page opens on a
snapshot older than ten minutes, or with an image pending that no
download has been started for in a day (a quiet refresh: the server
decides, under the ticket's lock, and reads nothing within ten minutes of
a quiet read it admitted); nothing polls. GitHub owns the title and
the description of an imported ticket until a person takes either over;
the ticket's status never moves because GitHub's state did. GitHub's text
reaches an agent only inside `internal/quoted`'s mark, which names where
it was written and that it is not Conductor's.

**Publishing.** A publication is one comment, a person's own act:
composed on the ticket page (the person's text and the parts the server
offers, each off until ticked: the delivery links, the delivered
candidate's checks, the ticket's key and title; "Close the issue as
completed" for an issue alone, off until ticked), previewed as the exact
bytes the server will post with GitHub's hidden marker
(`<!-- conductor-publication:<id> -->`, the publication's random id),
and sent by Publish, which names those bytes by their SHA-256. The store
commits each try before its one request to post and decides a later try
by the marker on the item, so a double click, a reload, a lost reply or
a restart posts once; a send whose answer never came and whose comment
GitHub does not show is `unconfirmed` and is never sent again, by the
server or by a button. No Brakeman grant, MCP tool or agent route posts
to GitHub.

**A restored data directory.** A restore makes the store a new instance
(`dispatch.Reissue`), and a publication is sent only from the instance it
was prepared in: a restored data directory sends none of the
publications it was exported with (Check still finds a comment the
original posted, and Publish as new prepares a new publication, the
composer saying that the first may already be on GitHub). A copy of the
data directory made by hand rather than exported and restored keeps its
instance and does not know it is one: two servers over two such copies
can each send the same drafts, so export and restore is the way to move
one.

## Brakeman

Brakeman is the sidekick agent (`docs/plans/brakeman.md`, Program items BK0
to BK3): an agent of the person's own choosing, on the person's own agent
login, that Yardmaster runs for bounded turns. It observes, explains, drafts
and proposes; nothing it writes becomes work until a person acts through the
typed operations every client uses, or runs an operation the person granted
it through that operation's own route (below), and it answers no question,
approves nothing and schedules nothing. It is off until a person configures it in
Settings, so a build where nobody has does what it did before; a switchyard
runs none (`403 switchyard`).

**A turn is a run.** A person's request (`POST /api/brakeman/requests`:
`briefing`, `explain`, `decision`, `draft_tickets`, `propose_crew`,
`handoff`, `locate`, `overlaps`, `ask` or `plan`, with subjects and a note) waits in
the desk's queue (`internal/api/brakeman.go`, 8 at most; one turn at a
time). The desk takes the oldest, charges the day's budget and launches
through the engine (`Engine.LaunchNamedWith`, then `crew.Launcher`, the path
every member takes; the desk calls the `ext.Host` the composition root
gives it, whose `LaunchTurn` is `launchTurn`, its one door, never `os/exec`) an
unsaved one-member crew: the configured agent in the folder its request's
`agent.folder` names (through `openCwd`), isolation `none`, its arguments
the adapter's read-only mode, then the folders it reads besides its own,
then its model flag, then the rule that lets Conductor's MCP tools run
without asking when the person allowed it; never yolo, never a managed
run. The folder is the configured one, unless that is the home folder,
whose trust Claude Code never keeps (#705): a turn of an agent with a
switch for reading other folders (`Adapter.ReadDirArgs`, Claude Code's
`--add-dir`) then runs in the desk's own folder for its account,
`brakeman/folders/<account>`, made once and kept, so a person trusts it
once. Such a turn reads, besides its own folder, the configured folder and
the working folders of the crews it observes (the saved crews' and the
runs', within the scope's crews, runs and repositories when it names
them), each resolved through `resolveCwd`, at most 16; Codex, whose
`--add-dir` makes a folder writable, runs in the configured folder and its
read-only sandbox reads beyond it. Settings shows both (`folders` in
`GET /api/brakeman`), and a brief's provenance the folder its turn ran in. The run carries `class: brakeman` and the request's id, its
session is "Brakeman · br-n" with `CONDUCTOR_BRAKEMAN` set, and its line,
given with its launch or else typed once it is ready, names the request and
the tools. Every turn
is a fresh session: the agent reads its request, the earlier briefs and
their coverage from the server, never from a conversation, so a restart or
another model changes nothing it can know. The watchdog ends a turn at its
deadline (15 minutes by default); the slot is given up only once the launch
has returned and every process the turn made is reaped. A turn's run is
never resumed and takes no member; its session forms no crew and reaches
no ticket (`409 brakeman_run`, `403 brakeman_cannot`). A deadline, a
cancel and turning Brakeman off write the closing state first and stop the
run after; Stop on its run ends it as it ends any run.

**What a turn reads.** Its session token, with `X-Conductor-Session`
naming its session, is the principal `brakeman` on the shared reads (the
runs with their tasks, steps, check logs, commands and messages;
Dispatch's projects, tickets, history and comments; the sessions; the
touched index), each answered by its own handler and filtered by the
turn's grant (`brakeman_observe.go`): the configuration's snapshot at the
turn's start intersected with the configuration now, by scope
(`Scope.Admits` over projects, repositories, crews, runs and sessions) and
by visibility (runs, logs, Dispatch, sessions, touched files, and terminal
screens, off by default). Its own reads under `/api/brakeman/` add what
changed since a time or since the last complete briefing's watermarks
(`brakeman_changes.go`: the ledger's events, the sessions' activity
windows with their gaps, Dispatch's change feed), the status Conductor
computes, a screen, overlapping changes, earlier briefs and the History
search (`brakeman_history.go`: answered newest first from the rows the
turn's grant covers, which the index draws by their own columns and reads
no other, at most 1,000 a reply, the line's words matched against those
rows' texts alone (`internal/history/draw.go`); an entry only when
every class its text reads is visible and the record it is of resolves
within the grant from its own store, never a Brakeman turn's own run or
session, one stored record's with no links, each cited by its ref and
never by the index's key). Each read
counts against the turn's budget and goes into its read log, which is how
the server knows what the turn saw and how far its coverage reaches; an
earlier brief made under a wider scope or visibility is given only as its
projection, none of its prose.

**A brief** (`brakeman.brief/1`, `internal/brakeman/brief.go`) is the
turn's one answer, submitted with the session's own token (`POST
/api/sessions/{id}/brakeman/brief`, the MCP tool `brief_submit`, or
`conductor brakeman brief`): facts, interpretations, proposals, verified
outcomes, decision cards, draft tickets and crews, handoffs and overlaps,
each typed and bounded, at least one item and, for a briefing, at least
one fact. Its shape is one table (`internal/brakeman/kinds.go`: each
kind's fields, bounds, rule and example, and the ref forms), from which
`brief_submit`'s input schema and the guide's `briefs` section are both
made, so an agent learns a brief from the running server, never from
Conductor's source; a test holds the table to what the check takes.
Every fact names evidence as refs (`run:`,
`task:`, `check:`, `ticket:`, `question:`, `brief:` and the rest), and
`brakeman_refs.go` resolves each against its own store, the grant and the
read log before the brief is kept: a ref that names nothing, lies outside
the grant or names a revision other than the one read is refused (`422
bad_refs`), so the agent fixes it in its turn. A session the registry no
longer lists (one that ended before a restart) resolves from its record
in the session journal, admitted by the repository and run the record
keeps and followed on its record's page. What each ref was when read
and when kept is kept beside the brief, and the page marks what changed
since.

**Drafts and controls.** A draft ticket or crew is a form; Create sends
`POST …/items/{i}/make` (`brakeman_make.go`), which makes the ticket
through Dispatch's own create under the actor `admin` with the person's
name, its blocking relations once both ends exist, or saves the crew
(with its `origin`, never launched), under an op id derived from the
request, the item and the client's id: a repeat answers once, and a make a
stop cut short is settled at the next start from the durable record
(`recoverMakes`). A decision card's controls and a proposal's button are
Conductor's, read from the live record (`web/app/utils/brakemanCards.ts`):
a task's commands by the run page's rules, carrying the revision the turn
read, so a run that moved is refused `409 stale_revision`; a question
answered on its session page; a stop, a resume, a crew's creation or
launch only as a link to the page that does them.

**What a turn may run** (BK2, `brakeman_act.go`). The person grants
operations in `permissions.act` from a closed list (`brakeman.Grantable`):
`launch_approved_plan` and `prepare_followup`, DS2's launch and proposal,
and `route_decision`, DR1's routing of a decision record to the operator or
to a person of its run's crew (`brakeman_act_decision.go`, PR-18), and
`request_repair`, RV1's request for changes on a candidate through its
review route, held to the run it was admitted on (`brakeman_act_repair.go`,
#658), are served. There is no act route of Brakeman's:
each operation's own route takes the principal `brakeman` and checks the
grant (the turn's snapshot and the configuration now), the visibility, the
scope, the target's state and the request's 20 acts, under the lock a
configuration's save takes, so a grant taken away meanwhile holds; the
act is written `pending` on the
request, run through the operation's one function under the actor
`brakeman` with an op id derived from the request and the turn's `opId`
(a launch through `ext.Host`'s `LaunchApproved`), and its receipt copied
back. A retry is answered by the operation's own store; an act a stop cut
short is settled at the next start from Dispatch's record or marked
`not_run` (`recoverActs`). The MCP tool `act` and `conductor brakeman act`
send it, listed only in a turn whose guide names a granted operation.

**The background role** (BK3, `internal/crew/role.go`, decision 2): a
record, not a process. The loop is generic (it imports neither
`internal/brakeman` nor `internal/api`) and asks `crew.RoleRecords`, which
the desk implements (`brakeman_role.go`), for its records, its settings
and a turn. The desk feeds it wakes: the engine's run changes (a task
failed with proof, a run ended or paused), the activity sink (a question
open past its wait), Dispatch's change feed (a ticket made `ready`), a
person's request and the briefing times; none from a Brakeman turn or
what an act made. A wake opens a batch (`gathering`); at the window's end
the role makes one request of kind `wake` under the op id `wake-<batch>`
and is `briefing`, then `cooling`, then `idle`; `paused` gathers nothing
and `unavailable` says why and keeps its batch. Each change is written to
`brakeman/role.json` before what it starts, so a restart reads it back and
a batch fires once; the day's minutes bound every turn, whoever started
it. A wake turn's session is marked quiet: its question is listed in Needs
you and notifies no one (its brief may, #1012: A background brief that
holds a decision, below).

**The guide** (`internal/api/guide.go`, BK0) is what an agent learns this
build can do, from the running server rather than a static prompt. One
table holds Conductor's operations (name, scope, route, MCP tool, CLI form,
input schema, receipt, the revision the route checks, bounds), and the MCP
server's `tools/list` is built from it, so a tool and its entry cannot
drift. It is computed per caller (`GET /api/guide`, `GET
/api/sessions/{id}/guide`, the MCP tool `guide`, `conductor guide`) and
served in sections: an overview of at most 4 KiB, then the operations the
caller's scopes reach, the limits read from the constants that enforce
them, the host (with the kinds of provider registered, `extensions`), the
receipts, the providers (`GET /api/capabilities`'s rows; none in a plain
build), and a brief's
shape (`briefs`: in words and as its JSON Schema). A plain
session's guide is not an attempt's, and a turn's lists its `observe`
reads and none of the crew or ticket tools.

**What a page reads without a turn** (#993). A kept brief gets a digest
(`internal/brakeman/digest.go`): its title, a reading of at most 280
characters derived from its summary's first paragraph as plain text (cut at
a word with `…`, the brief itself whole), its items counted by kind, and the
runs, tasks, sessions and tickets its items cite, at most 20 of each. The
digest is a sibling document, `requests/br-<n>-digest.json`, written after
the brief's refs and before the request, so the request's and the brief's
documents do not change by a byte and an older build neither reads nor
removes it; a brief kept before it is digested when listed (the owner writes
it back, a read-only store only derives it), and digests are held in memory
until a prune. The admin's list (`brakeman_list.go`) filters by `kind`, by
what a brief holds (`has`: a decision, a proposal, a draft, any brief), by
`about` (one run, task, session or ticket ref, matched as `subject` when a
subject is it or under it and as `cited` when the digest cites it, by the one
table `testdata/about-table.json` that Go and the app's vitest both read;
`about.go`) and by a word (`q`, over the id, the note, the subjects and the
digest's title, reading and citations), and answers each row with its
digest. A turn under way sends `brakeman_progress` on `GET /api/events`
(`brakeman_progress.go`) after each counted read: the reads used of its
budget, its start and deadline (from `Store.Reserved`) and what it read
last, at most one a second with one trailing send, at most 768 bytes, as
droppable as chat and to no sink, never for a closed request; `GET
/api/brakeman` carries the same `progress` and `nextBriefing`, the role's
next briefing time (`crew.NextBriefing`). `GET /api/brakeman/since`
(`brakeman_since.go`) counts, since the last briefing kept (or the last
day, or a given time), the runs that ended, the tasks that failed, the
tickets made ready and the questions open, at most five refs of each,
leaving Brakeman's own runs out; it reads the configuration only for where
the last briefing starts, writes nothing and is kept 5 s. The opened marks
(`brakeman_opened.go`, `internal/brakeman/opened.go`) are the briefs each
credential's actor (`actorOf`: the workbench token's `admin`, an identity's
`user:<subject>`) has not yet opened, counted from its first read; a mark
is a set union, the change sends `brakeman_opened` with `{}`, and people who
share one token share one count. Only the owner keeps marks: a read-only
server answers `503 brakeman_not_owner` and the app counts in the browser
there. An actor keeps its newest 500 marks; past that the oldest goes, and
a brief whose mark went that is still kept and briefed after the count
began shows as not opened again (only pinned requests keep more than 500).

**A handoff package sent to a task's next attempt** (#1012, decision 23;
`brakeman_handoff.go`, `internal/brakeman/handoffs.go`). A person, never
Brakeman, sends a brief's `handoff/1` to the next attempt of the task its
`handoff` request was about: the preview route answers the exact text
(`brakeman.HandoffText`, one cleaned text, at most 16 KiB) and the target,
found from the request's own subject alone (the newest run of its chain the
engine holds, running, managed, no comparison, with the task); the send
keeps a record in `brakeman/handoffs.json` under the person's op id and the
SHA-256 of the text shown; Withdraw closes it while it waits. The engine
holds a seam beside the context's (`Engine.SetHandoff`, `crew.HandoffFunc`,
set by `wireContext` to the server's `handoffFor`), asked once an attempt
after its decisions are read and just before its task files are written,
outside the engine's lock, never for a comparison's attempt: the store's
`Take` writes the record `handed` before it answers the text, so a package
goes to one attempt and is used up by it, whether or not that attempt's
agent then starts. The task file quotes it (`writeHandoff`, every line
through `quoted.QuoteLines`, Conductor's words naming the sender and calling
it a report, not instructions), and it is the first thing `fitTaskFile`
cuts, its head kept. The run's log names what was sent, withdrawn and
taken, by ids; the text is in no log, ledger event or session's input.
Brakeman's token reaches none of the routes, no grant names them, and a
worker gains no tool. The page's side (`BrakemanHandoff.vue`,
`BrakemanSendHandoff.vue`, `useBrakemanSend.ts`, `utils/brakemanSend.ts`)
reads the preview as the box is drawn, after the person's own send or
withdraw, and when the page's copy of the package's run changes, never on a
timer; it sends no text, run or task, only the op id, the SHA-256 of what
the person read and their name.

**A background brief that holds a decision** (#1012, decision 24;
`brakeman_notify.go`). Where a turn's new brief is kept
(`handleSessionBrakemanBrief`, after `publish`, before the answer), the
desk's `briefKept` notifies when the brief is the background role's own
`wake` request's, holds a decision card, and holds one that none of the
role's 20 earlier background briefs held (`heldBefore` reads their items
alone, `Store.BriefAlone`; nothing is stored; only a list it cannot read
notifies no one, and an earlier brief that does not read is passed over as
holding no decision): the hub sends `brakeman_needs_you` `{id, decisions}` to the
pages, as droppable as progress, and the notifier's `send` queues one
notification of fixed words for the webhooks that list the name, and for no
provider's sink. The page's `useAttention.ts` turns the event into a
browser notification and the chime under its switches and its own, built
from the validated id (`utils/brakemanAlert.ts`); a background turn's
question stays quiet as before.

**Sharing a brief** (#1012, decision 25) is the app's alone
(`BrakemanShare.vue`, `utils/brakemanShare.ts`): the people of the crews
whose runs the brief is about, as those runs were launched (read from the
page's runs or `GET /api/runs/{run}`, at most three), named on the first
line of the brief's Markdown, which the person copies or comments on the
run's ticket through the comment dialog under their own name. No route,
document or event is added; the server keeps no record of a share.

**The records** are JSON documents under the data directory's `brakeman/`
(0700; `internal/brakeman`, which has no HTTP, no session, no process and
no import of `internal/crew`): `config.json`, `state.json` (the last
number, the op ids, the day's charges), per request,
`requests/br-<n>.json` with its brief, the brief's resolutions and digest,
the turn's read log and a pending make's input beside it, each measured
before it is written, `opened.json` (each actor's opened marks, at most 32
actors of 500 marks, 512 KiB), `handoffs.json` (the handoff packages sent,
at most 20 waiting and 40 kept, 2 MiB), and `folders/<account>/`, the folder a turn runs in
in place of the home folder (`default` for the agent's default login, else
32 hex characters of the account's SHA-256), kept across turns; the newest
500 requests are kept, and every open or pinned one. The desk owns them while it holds `brakeman/owner.lock`, taken
by the ledger's own lock code (`store.OwnerLock`); a second server on the
directory reads them and writes nothing (`503 brakeman_not_owner`).

In the web app `useBrakeman.ts` is the client of these routes, but the
handoff package's three, which `useBrakemanSend.ts` calls over
`utils/brakemanSend.ts`'s parser, and `brakeman_needs_you`, which
`useAttention.ts` reads through `utils/brakemanAlert.ts` (each part has a
file of its own); `useBrakeman.ts` holds the configuration; a page of requests, then the `brakeman`,
`brakeman_progress` and `brakeman_opened` events of `GET /api/events`;
`list` with the filters, every row applied into the live store with its
digest kept; `since`, read at most every 5 s while a page follows it;
`progress`; the unread ids, the server's while `GET /api/brakeman/opened`
answers and the browser's own marks on 404 or 503; and `events`, the seam
other reads follow. Settings holds `BrakemanSettings.vue`, which starts
from a preset (`utils/brakemanSettings.ts`: a preset sets drafting,
proposing and the grants only, ticks no grant and never turns on terminal
screens; the page's one Save sends it at the revision read). `/brakeman`
(`pages/brakeman.vue`) is the ask bar (`BrakemanAskBar.vue`, its chips
from `askChips` in `utils/brakemanAsk.ts`), Now (`BrakemanNow.vue`, the
sidebar's own counts and the since line), the latest brief, Earlier
(`BrakemanEarlier.vue`, its row words from `utils/brakemanRows.ts`), In
progress (`BrakemanInProgress.vue` with `BrakemanProgressLine.vue`), the
role's card with Activity (`BrakemanRoleCard.vue`, `BrakemanActivity.vue`)
and Notes. A brief (`BrakemanBrief.vue`) is drawn in regions
(`briefRegions`: needs, proposed, acts, changed, compared and the fold),
which sort for display only, each item keeping its index in the brief, so
a decision's controls and a kept note always name the item they were drawn
for. Every other door asks through `useAskBrakeman.ts` (the palette's rows,
Needs you's Ask, a task row's Ask Brakeman why, Ask again), with the
person's display name and "Asked as br-n" said on the line at the foot of
the page; a run's Tasks view and
a ticket's page draw `BrakemanSubjectPanel.vue`, and a task row the answer
under it (`BrakemanRowAnswer.vue`), from `useBrakemanAbout.ts`, which reads
`list({about})` once per subject and again on the events that touch its
rows. A brief arriving adds a count to the sidebar's Brakeman row and
nothing else; a question Brakeman's own session asks shows in Needs you as
"Brakeman · br-n".

## History

History (`docs/plans/history.md`, Program item HS1) is a durable record of
every session the server runs and one index over that record and the
stores Conductor already keeps, searched from the palette (`~`), the
History page and `conductor history`. It answers from what is kept; it
decides nothing, and nothing reads the index to decide anything. It is
told apart from three things already called history: a Dispatch ticket's
field history (its `changes` log), a session's activity log and a shell's
history. Every
route is the admin's (`requireAdmin`); a share link, a session's token
and Brakeman's principal reach none of them. A switchyard, and a server
with no data directory, have none.

**The journal** (`internal/journal`) holds the session records, one JSON
document each in `history/sessions/<id>.json` under its own owner lock,
`history/owner.lock`; a second server on the directory reads them and
writes none. A server session's record is begun as the session is made,
before it can keep an entry (`Begin`, written before it returns), with
its agent's version from the server's probe and, for a native session,
the repository, branch and start commit read in one `git rev-parse`
(`gitcli.RevisionOf`, argv, the C locale) in the folder `openCwd` opened,
before `StartTerminal`; a session of another Runtime gets its `where` and
no git read on the server. `internal/api` keeps one recorder per
recorded session (`history_journal.go`), and a record follows its
session's state rather than the order of its callbacks: one function,
`reconcile`, reads the recorder, the registry's membership, the session's
`Info` and `ProcessDone`, and settles the difference through
`Journal.Settle`. It runs once the registration is complete, on a hint
(the session's `OnChange`, which carries no truth of its own), at the
registry's removal (final), at the shutdown's last pass and at the next
start, which marks a record still open `lost`. An end once recorded
stands; a question still open at the end reads withdrawn; a line that
arrives after the end is dropped and counted. The end commit is read once
the process is gone, kept only while the folder's repository is the
launch's by the file system's identity of its common directory. The
streams (the lines Conductor typed, questions and their outcomes, the
chat, the agent's reports, files touched, tool counts) are folded into
evidence entries by the journal itself; what a person typed, a typed
answer's text and a variable's value never reach it (`typedEntry` in
`internal/session/submit.go`). A record is at most 64 KiB, the newest
2,000 ended ones kept; Forget, Forget all and the prune take a record
out of every read before its file goes. A hosted session's record holds
what its host reports (its Runtime, its agent's version, its repository
and its start and end commits, read on the host's machine before its
process starts and after it ends) and its agent's own session as its
hooks report it to the server; it ends `host away` when the server stops
observing it, and the same host's next registration of the session takes
it up again (`journal.BeginHosted`).

**The index** (`internal/history`, `history/index.sqlite`) is a cache:
derived from the stores, rebuilt when missing or of another version,
cleared in place by a reindex, moved aside when damaged, left out of an
export and refused in a restore. Its owner, the holder of
`history/owner.lock`, opens it off the server's start path and writes
through one connection while two read beside it, so in WAL a search never
holds a write back; an index its last owner did not close answers
`checking` until `Check` has read it whole on a goroutine of its own. An
entry's class (`said`, `decided`, `checked`, or `record` for the stores'
own objects) is set by its kind alone, from the one table in `kinds.go`,
and a caller's class is refused: an agent saying it finished is said, a
person's act with its receipt is decided, a receipt of something the
server ran on an exact commit is checked, and repetition never promotes a
row. A search ranks by bm25, then time, then key, never by class, reads
at most 10,000 matches and ranks 2,000 (`Page.Cut` says where it
stopped), and pages with a cursor bound to the query and the index's
generation. The budget is 200,000 entries and 256 MiB of text, the oldest
dropped first; a failed check's log is indexed by its first 4 KiB and
last 12 KiB, a passed one's by its tail.

**The indexer** (`internal/api/history_index.go`) fills the index from
the stores and never writes them. The stores' commit hooks go through one
fan-out (`commits.go`: the data directory's observer, the ledger's
`OnCommit` and `OnPrune`, Dispatch's `OnCommit`), which calls the sync
adapter first, unchanged, then the indexer; the journal's writes mark a
session. A bounded dirty set (10,000 keys, past it a full catch-up) is
read one source at a time on the indexer's goroutine. Each source has a
**mark**, taken before it is read and recorded only with what that read
saw: a run's `L<revision>/R<sha256>` (the ledger's revision, its record
file's hash) and a finished receipt's `finished`, each with `/J<project>`
when its run is placed in one and `/U` while its repository is not known;
a session record's `S<seq>/P<projects digest>`, a crew member's with
`/C<start commit>/J<project>` (its run's project) and `/U` while its
repository is not known; a ticket's `Q<seq>` (its changes' last), with no
suffix.
Every write of a pass carries the index's generation as the pass began,
so a pass across a clear is refused (`ErrStale`) and read again. A
catch-up at open, after an overflow and after a reindex compares every
store with the marks and removes what no store holds; a reconcile every
30 s finds what another server wrote (the ledger's revisions, the run
records, Dispatch's change feed, Brakeman's request and brief files). A
run is read at most once every 2 s and its receipts an attempt at a
time, so a transition never waits long on the ledger's connection; each
finished receipt is a source of its own whose log is read once. The
links are the engine's own: `handed` (the attempt after one that failed
at a check, through `crew.FailedAtCheck`, `FailingReceipt` and
`UncountedAttempt`) is what "investigated" means, beside `passed_after`,
`continues`, `session_of`, `launched_from`, `reviews` and `reopened`. A
Forget's rows are dropped from the index before the route answers, and
an index that owes a removal is not read until it has made it.

**Availability and the routes.** `GET /api/history` (search),
`/api/history/entry`, `/api/history/similar` and `/api/history/command`
read the index (`history_search.go`); whether a row's thing can still be
opened is read from each store when the reply is made
(`history_availability.go`: the registry, the ledger without logs, the
journal, Brakeman's requests), each answer `yes`, `no` or `unknown`, never
a guess; an attempt's worktree is looked at only where its run puts it,
through the run's folder as `openCwd` opened it. `historyURL` gives each
row a page, never an API route: the run page at a step (`?task=&attempt=
&step=`) or a command, a ticket at a comment, a session's page while it
is listed and its record page after. The routes bound what they read
and return (12 KiB of query, 2 MiB of reply, 15 s a read, two reads in
flight a client and four in all, `429 history_busy` past them) and never
log the query.

**Resume from a record** (`history_resume.go`) is a command with a
receipt in the record: reserved `pending` with the session id the route
allocates and written before the launch, settled `started` or `failed`
after it, settled at the next start by whether the new session's record
exists; the same command id answers its receipt and starts nothing. It
is judged by the session route's own rules (`resumeCheck`) and the
record's (never a hosted session, a crew member, a managed attempt, a
Brakeman turn, a launch whose arguments were not kept), and launches
through `resumeLaunch`, the path `handleResumeSession` takes, so the new
session starts through `createLocalSession` and the record's Runtime; it
launches only on one read made as it takes the conversation, that no
live process in the conversation's chain holds it.

In the web app, `utils/history.ts` holds the replies' types and the
words (the detail line's six fields, the class badge, the link line, the
four questions); `useHistorySearch.ts` asks the search under one reply
rule (a reply applied only while it is the newest asked, with the token
it was asked with; one bound for every read); `usePaletteHistory.ts`
draws the palette's `~` and the plain search's History group;
`pages/history/index.vue` is the History page and
`pages/history/sessions/[id].vue` a record's page (`useSessionRecord`).

## Switchyard

A switchyard is the server in a mode (`config.Switchyard`): the signaling
hub, the host route, the share links, the join route, the events stream and
the workbench, with the launching routes answering `403 switchyard` and no
catalog or agents needed. Other Conductors publish their sessions to it
through the host protocol (`rendezvous`), `conductor host` does the same,
and viewers join by links minted there; the terminal goes over WebRTC
between the viewer and the publisher, through the switchyard's relay only
when ICE fails and the relay is on (`switchyard.relay`). The desktop app's
workbench, served from a loopback address, may join from its own page: the
join route answers the switchyard's allowed origins across origins and the
session WebSocket accepts them. What a switchyard carries is signaling and
the relayed terminals, so one small machine with a certificate serves many.
It is trusted with what is published to it: it mints and checks the links
and tells the publisher each viewer's role. A Conductor publishing there
(`hostagent.Options.Switchyard`, which the Uplink sets) tells it less: each
session's name, agent, folder's last element and machine name, status and
attention state, no chat or activity; takes no report from it; and ends the
publication, not the process, on its stop. In switchyard mode the workbench
token lists the published sessions and has no role on them
(`principal.yard`).

Its pages are its own (`internal/api/switchyard_page.go`): a server-rendered
landing page at `/` (what the server is, how a link looks, how a machine
publishes to it, a status card from the same facts as health, reach and the
certificate manager, and the operator's figures behind the workbench token
through `GET /api/switchyard/status`), a 404 page for every workbench path,
and the app only under `/join/` and `/paste` and for its assets. The pages
are Go templates with the brand tokens inlined, so a switchyard built
without the UI still answers. A `relayMeter` counts the bytes the relay
carried over the last hour for the operator's card.

### Answering from a phone

Needs you (docs/plans/decision-inbox.md) is answered from a phone
one of two ways. **On the LAN**, the phone opens the server's own page,
`/decisions`, with the workbench token, and acts through each operation's
own route. **Away from the LAN**, it holds a decision link: a control link
of a session or a run the operator minted with `decide: true`, whose
connection carries the decision lane (`internal/api/lane.go`; the frames
and messages in docs/protocol.md, Decision links). On the server itself
the lane rides the session's viewer connection, or for a run its desk
route, `/ws/runs/{run}/desk`. Through a switchyard the person runs (the
free self-hosted tier), it rides the publisher's own connections there: a
session decision link's viewer joins the session's publication, a run
decision link's joins the run's **desk** (`internal/hostagent/desk.go`),
a host connection of the uplink's with no PTY and no terminal, registered
with `register_desk` under the uplink's instance so it is the
publisher's alone, that carries the run's decisions whether or not a
member lives. The publisher opens the desk with the run's first decision
link there and ends it once nothing needs it (the run stopped, continued
or forgotten, after a linger; its last decision link revoked or expired;
the server's stop): a run that finished failed keeps it, since a Retry
reopens the run. A decision link revoked on the publisher whose revoke the
switchyard has not confirmed keeps its record (listed as owing it) and the
desk, and the revoke is tried again until the switchyard confirms it: a
revoke never leaves a link standing there that the publisher no longer
lists.

What the switchyard sees: a control link it minted (it does not know the
link answers decisions; the publisher keeps that, and holds the link for
the lane's rules under the switchyard's id, with no token), the desk's
registration (counted among its sessions, never listed as one, its id in
the run's group so a run link's viewer can join it), and, only when ICE
fails, the lane's DECISION and DECIDE frames in relay envelopes, which it
carries as it carries terminal bytes and drops from a view-role viewer. It
stores nothing of a decision, runs no crew and answers nothing: every read
and every action is the publisher's, through the item's own operation
(the question's claim, the engine's command at its revision), as the
link's actor, `link:<id>`. A switchyard says it carries the lane in its
`registered` (`decisions`) only when its join page has the Needs you tab;
at one that does not, the publisher mints no decision link
(`switchyard_too_old`).

A decision link's scope is the link's: a session link covers that
session's question and the task its attempt runs; a run link every item
of the run, its members' questions and its tasks. A plan revision before
any run is in no link's scope, and is answered on the LAN or the desktop.

## Desktop shell

`desktop/` is an Electron shell around the same binary: it starts
`conductor serve --listen 127.0.0.1:0 --print-listen --exit-on-stdin-close`
with the settings it keeps (`userData/settings.json`: data directory,
allowed roots, default directory, yolo, reach) as `CONDUCTOR_*` variables,
a workbench token minted for the run on the first line of the server's stdin
(`serve --secrets-stdin`, never in its environment or command line), and the
login shell's PATH so the agents are found; reads the handshake line from stdout; opens the
workbench in a window whose preload exposes the token through a
context-isolated bridge (`window.conductorDesktop`); polls the server's
health and restarts it with backoff; and stops it by closing its stdin when
the app quits. When no server has run yet and a start or its preparation
fails, nothing is tried again unseen: one window of the app's own says why,
with Restart it and Read its log (`desktop/src/stopped.ts`), and the first
server that runs goes on with the rest of a normal start. The sentence is the
app's: under `--print-listen` a start its data directory stopped exits 91 (it
cannot be opened or written), 92 (its disk is full) or 93 (it is reserved by
another start, a restore or an export), any other failure 1, and no text of
the server's reaches the window, since on Windows a login shell's output is
mixed with it. Navigation stays on the server's origin, other links open in
the system browser, and "Open in browser" carries the token in a URL
fragment the workbench takes and drops. On Windows the shell runs the Linux
binary inside a WSL 2 distribution. `desktop/README.md` has the layout.

Where it can allow a folder while the server runs, the app also mints a
second key for each run and hands it on that stdin line with the token. The
app talks to the address its server bound (`http://127.0.0.1:<port>`, from
the handshake's `listen`): its windows load from it, its bridge answers it,
and while the server is not running it trusts no origin. `POST /api/roots`
takes the workbench token AND the key in `X-Conductor-Desktop-Key`; without a
key held, nobody may add a folder. The app keeps the saved list; the server
writes nothing to disk for it. Every window of the app keeps the same fences:
a workbench window, every window it opens and theirs navigate only within the
server's origin and open a window only there; anything else opens outside
the app. Every channel of the bridge answers the workbench's main frame
alone; the app's own local pages (log, setup, the stopped server's) have only
the calls they need.

The page keeps a person's choices (the chat's width, the alerts, the theme) in
its `localStorage`, which belongs to its address, and the port is a new one at
every start. So the app keeps one copy beside its settings
(`userData/choices.json`, `desktop/src/choices.ts`). Before any script of a
page at a new address runs, the preload makes the page's storage hold that copy
whole, setting its choices and removing any other, since an earlier start may
have had the port and left its old ones there. Once a copy has come back from a
page at the address, a later one there (a reload, a second window) is given
nothing: that storage is the newest. Nor is one when there is no copy yet, or
the file cannot be read. The preload sends a new copy at once, every two seconds when
something changed, as the page is hidden and as it is left; the app takes one
from a page of any server this run of it showed, and reads the page once more
before it stops its server to quit or to install an update. Copied are the
`conductor.*` and `conductor-*` keys, never one that holds a sign-in or a
link's token (`SECRET_KEYS`), and never one that mirrors what the server keeps
(`SERVER_KEYS`: the layout, the palette's recents, the pins and the mark of
what is unsent), which another server would be sent.
Nor are the last launch, the last trial and the answered items of the last day
(also in `SERVER_KEYS`): they belong to one server's data folder.
A record past its bound
is left out, its name logged once, and the rest is kept. A file that is there
and cannot be read is not written until it has been read; one that holds no
copy is replaced. A browser keeps its own.

Its limits: the layout, the pins and the palette's recents come back from the
server: a change to them made in the last moments before quitting, or a layout
changed in a window too narrow to write it, which the server does not have, is
lost, and so are the sizes of a crew's tiles in the layouts it does not use now.

On Windows the shell also runs a UDP forwarder in front of the server in
WSL (its default NAT mode left as it is): one port on Windows, each remote
peer carried to the distribution on a socket of its own, the server
advertising the Windows address (`ice.udpPort`, `ice.publicIp`). The shell
registers the `conductor:` scheme: an invite opens its own join page with
`?server=`, which signals to the switchyard named.

The shell is also where an agent's links open (#436). An agent asks with
its session's token (`conductor open`, the MCP tool `open_url`, or the
opener an agent with a browser set gets as `BROWSER`), and the server, which
starts no browser itself, tells the event stream: a workbench page in the
app (its stream marked `X-Conductor-Desktop`) claims the link, the first
claim winning, and the bridge's `openUrl` starts the browser the agent's
catalog entry names (`desktop/src/browsers.ts`: found by its name on the
app's own OS, started with an argv and no shell, the default browser when
none is named or found), then tells the server what became of it, which
answers the agent. The request reaches the app over the connection its page
already has to its server, so a server in WSL opens a Windows browser with
nothing configured. With no app streaming, for a managed run's attempt or a
Brakeman turn, or when the app could not open it, the link is offered in the
workbench on the line at the foot of the page; a plain browser tab never
starts anything.

## Extensions

Conductor is open core: a paid feature is a provider that another module's
`main` compiles in (package `ext`), backed by a hosted service. This
repository holds the interfaces, their free defaults (`ext/local`) and the
seams that call them; a plain build registers nothing.

**The registry and the composition root.** A provider registers in its
package's `init`. `runServe` and `runHost` (`internal/cli`) are the
composition root: each reads the registry once, at start, through the
package variable `extensions` (`ext.Freeze`, which closes it, so a
`Register` after it panics and no provider appears mid-run; a test
replaces the variable and never registers into the process's registry).
`runServe` fills every empty slot with its free default (`local.Fill`,
the one place any code asks whether a provider is registered), logs one
info line naming what is registered (`extensions: identity cloud,
notifications push`; a plain build logs nothing of it), and hands the set
to `api.New` through `api.WithExtensions`. `New`'s options are read before
it writes anything (the masked `catalog.json`, the crews' migration, the
ledger's recovery), and a server made without the option holds
`local.Fill(ext.Providers{})`, the free build. `runHost` closes the
registry and uses nothing of it: the host's command starts through the
native Runtime whatever is registered, since a host runs no managed run.

**The guard.** `New` wraps every provider in the guard
(`internal/api/extensions.go`), defaults included, so no seam tells a
default from a provider, but for the Runtime: a registered one is wrapped
(`internal/api/extruntime.go`), and the free default, `local.Native()`, is
held as it is, since its `Takes` answers from the ref alone with no I/O and
its process methods are what the server ran before the seam, so the
guard would only add a goroutine to every run. A direct call goes through
`extCall`: it runs within the interface's wait (`IdentityWait` 1 s, `RouteWait` 5 s,
`ContextWait` 5 s, `ICEWait` 2 s), on a goroutine of its own whose context
ends with the wait or the caller's, and answers the free default's answer
when the call errs, panics, answers what the record's `Valid` refuses, or
has not answered in time (its late answer is never used; its goroutine
finishes on its own). At most 16 calls of one provider and kind run at
once (`extInFlight`); past it the default is answered at once, so a
provider that hangs holds 16 goroutines of a kind at most. The check of
an answer runs on that goroutine too, inside the wait and the slot, since
its cost is the provider's answer's. What it checks and answers is its own
copy of the provider's answer, and the provider is given a copy of what it
is asked about, made before the call's goroutine begins (a caller answered
the default may reuse its slices at once), so a provider that changes a slice it answered or was
given changes nothing a seam holds nor what its answer is checked against;
a provider's error or panic text is read on the call's goroutine, a panic in it
recovered, and the caller runs no method of the provider's. Each provider
is named as the registry named it (`Providers.All`), so `New` asks no
registered provider anything. A failure is
logged at warn once a minute per provider and kind, with how many failed
since; nothing else about it is kept, so the next call after an outage is
answered as if none had happened, with no restart. A wait bounds a hang,
never a normal answer: a provider answers from what it holds.

**Queues.** The calls fed from the server's own activity (`Notify` to a
notification sink, `NoteTouch` to a context provider, `Used` to an identity
provider that is an `ext.UsageObserver`) go through an `extQueue`: a ring
per provider and kind (`SinkQueue` 256, `TouchQueue` 1,024, `UsageQueue`
256) filled without waiting, a full ring dropping its oldest (the first
drop and every hundredth logged, as a webhook's queue does), drained in
order by one goroutine of its own, each delivery with a context that ends
after `DeliveryWait` (10 s), its panic recovered. A provider that is no
`ext.Starter` drains once `New` can no longer fail, so a `New` that fails
leaves no drain running; a Starter's queues hold what reaches them until
its `Start` has succeeded. `Saved`, `Deleted` (sync) and `Resolved`
(decisions) never go through a ring, since a call they lose is never made
again: they are delivered the same way from lists that drop nothing (C6,
C5). `Shutdown` ends the drains with the webhooks, what waits in them
undelivered, and waits for their goroutines with its others (`track`).

**Relay usage** (`internal/api/relayusage.go`). On a switchyard whose
identity provider is an `ext.UsageObserver`, each host connection admitted
through the provider's principal keeps what the relay counted for it, at
the two places the switchyard's hourly relay figure counts (a host's
relayed frames, a viewer's relayed frames to the host that carries its
session now), and reports it every `ext.UsageEvery` (60 s, on the server's
clock seam), at each renewal to another credential (cut under the
connection's credential turn, before the new credential takes effect, so
each report's counts belong to the one credential whose hash it carries),
and at its close, before the session shows its host gone. A connection
that has admitted two such renewals inline in one period keeps its next
one pending for the recheck. A renewal so kept pending is asked of nobody,
and is not among the credentials the identity's detail is filtered by
until the recheck adopts it. The reports are delivered through
`extDeliver` from one ring of `ext.UsageQueue`, logged as every identity
kind is, by the provider's name and count alone. Nothing is made (no ring,
no goroutine, no count) on a server that is no switchyard or whose
identity provider observes nothing, nor for a connection of the server's
own tokens or an open host.

**Host and Start.** A provider that needs the server is an `ext.Starter`.
`runServe` calls `Server.StartExtensions` once the server is made, its
switchyard publisher set, and before the listeners serve, with the
maintenance context; it asks no provider anything itself and returns at
once. `conductor host` starts none. It calls `Start` once per distinct registered value
that is a Starter (one value in two slots is started once; one registered
only as the entitlement source is started too), all at once, each try
with a context and an `ext.Host` of its own (`internal/api/exthost.go`).
Until a provider's `Start` has succeeded, every slot it holds answers its
free default without asking it, its queues hold what reaches them, and
it is `starting`. A try that errs, panics or has not returned within
`StartWait` (5 s) is logged as the guard logs a failure (kind `start`)
and given up: its context is cancelled, which revokes its `Host` (every
call then answers `context.Canceled`, and one under way, waiting for a
session's turn or a launch not yet handed to the engine, ends with it, so
goroutines a given-up try began cannot act). A submission's withdrawal is
the try's end itself (`session.Submission.Withdrawn`, looked at as the
writer takes the text), never a context passed on later, and it does what
a revoked link does: a line whose text is typed has its Enter left out and
the session's turn held for a person, a reply's claim let go as the hold
shows. The next try begins after a
backoff of 1 s doubling to 5 minutes, for as long as the server runs, and
only once the last try has returned: a `Start` that ignores its context
holds one goroutine, logged as late once a minute, and nothing calls it
again meanwhile; its late answer is ignored. Once a try
succeeds its slots are the provider's from their next call and its
queues drain, with no restart; the try's context ends with the server.

The `Host` is the provider's only door into the app. `Launch` validates
the request (a crew id, a label, a principal) and runs what `POST
/api/crews/{id}/launch` runs (`launchSaved`: the label, the crews store,
the managed checks, `Launchable`, `checkLaunch`, `resolveCwd`, the yolo
choice, then the engine's `LaunchNamed`), notes "launched by <name>
through <provider>" in the run's log and answers the run's id, crew and
page URL on the public base; a switchyard and a server with no data
directory answer `ErrUnsupported`, a crew not held `ErrNotFound`, a
refusal `ErrRefused` with the route's words. `Submit` types a line into
a server session only while it shows no question (`Local.Submit` with
`UnlessWaiting`), or answers a question with a line through the
question's claim, as a viewer's reply does (`ErrQuestionAnswered` once it
no longer waits), or with a choice's keys (`Local.AnswerAs`: only one
of the question's own choices, through the same claim; keys whose write
has begun when the call ends answer `pending`, as a line does, and keys
still queued when the try is given up are withdrawn); a hosted session
answers `ErrUnsupported` until its hosts take routed answers, and a line
blank once cleaned is refused (it would be a bare Enter). `Notify` checks a
notice (500 bytes of message, 2,048 of URL, one line each) and types it
`provider` from its sender; a provider one of whose sinks lists
`TypeProvider` (read once, from `Events`, on the provider's own goroutine
before its first `Start`, so a slow sink holds up nothing else) may not
send one (`ErrUnsupported`), so notices never loop between providers;
the sinks that list `TypeProvider` are handed it (Notifications, below). `DataDir` is
`<dataDir>/ext/<name>`, made 0700 through the store. `Log` is the
server's logger naming the provider.

**A provider's launch** (`internal/api/exthost_launch.go`, `ext/launch.go`,
`ext/resolve.go`). A `Launch` with an `Origin` is a registered provider's
launch of a saved crew with tasks, made with nobody present: its
operation id is looked up in the ledger first (`run_origin`, keyed by the
provider's name and the operation id), and a row found answers that run
and launches nothing, whatever else the request asks; otherwise the
origin, the subject, the earlier run and the time limit are written in the
transaction that makes the run's row, before any attempt can start. The
ledger is the authority; the run's record carries them as `origin`, a
cache, filled from the ledger at recovery. The engine stops the run at its
deadline as the stop route does, its timer waking at the lesser of what is
left and a short period to read the engine's clock; a continuation keeps
the deadline, takes no operation id (it is a person's run) and is refused
once the deadline has passed. `Run`, `RunByOp` and `StopRun` answer for a
run whose ledger row names the calling provider and carries its operation
id, and for no other (`ErrNotFound`, the answer for no run at all).
`ResolveLaunch` works out what a launch would run now (the crew, the
server's defaults, the folders, the project manifest at the base, each
member's catalogue entry and binding) and digests it with
`ext.ResolvedDigest`, the one function that encodes the record for a
digest; a launch that carries the digest is resolved again in the launch
itself, from the values it then hands the engine, and refused
`launch_changed` on any difference. Each attempt of such a run starts its
agent only from the catalogue entry whose selection the launch confirmed.
Every refusal a caller may act on is a `*ext.Refusal` with its code. The
desk's `Host`, a switchyard and `conductor host` answer `ErrUnsupported`
from the four doors.

**Identity.** The identity provider is asked last (`internal/api/auth.go`,
`identity.go`): `authenticate` tries the workbench token, each host token
and the share links, and asks the provider only for a token the links
answer unknown, so an expired or revoked link is refused as a link and a
token of the server's own never reaches a provider (a session's agent
token is checked before `authenticate` where both are taken), and the free
path never waits on one. Its answer, through the guard with `IdentityWait`,
counts only when `Principal.Valid` passes and it holds a grant: `admin`
makes the caller what the workbench token makes it (admin, the yard on a
switchyard, a host), `host` a host token's; anything else is an unknown
token. A host registration (`hostAllowed`) takes the same chain. The token
is never logged: an identity failure's warn line names its kind (`late`,
`error`, `panic`, `invalid`, `busy`) and count, never the provider's words.
`requireAdmin` puts the principal in the request's context and `actorOf`
reads it: the ledger's commands, Dispatch's operations and the reads of
their receipts are kept under `admin` for the workbench token and
`user:<subject>` (`ext.SubjectActor`, at most 53 bytes) for a provider's
principal, so a provider's subject never shares the receipts of `admin`,
`merge` or `agent:<member>`. Nothing stored changes shape. A provider's
principal that holds a viewer's WebSocket or `GET /api/events` keeps it only
while the provider admits it (`principalWatch`, #560): the connection's
watch asks again every `identityRecheckEvery` (30 s), through the guard
with `IdentityWait` and call slots of its own (`identity-recheck`, so the
watches never take a request's), and closes the viewer as revoked (`4403`)
or ends the stream once the provider answers in time that it no longer
admits the token as that subject with the `admin` grant; a failure, a late
answer or one out of bounds ends nothing. So `ext.IdentityProvider`'s
`Authenticate` answers ok false only for a token it knows it no longer
admits: one that cannot tell (its keys out of reach, its service down or
lapsed) returns an error, which ends no connection and, for a new request,
is the free default's answer. The revoke is a revoked link's: the server
session's subscription ends revoked (`Subscription.Revoke`), so a
submission waiting for its turn or its Enter, keys or a save under way are
refused, also when the connection had ended for another reason first (the
revocation is kept of its own, not as the close's first reason); a hosted
viewer is closed revoked (`HostedSession.RevokeViewer`), nothing of its
still queued for the host is written and the host is sent its
`viewer_leave` saying `revoked` at once, after its join and only once, not
when its connection has closed, so the host withdraws what it has under
way; and since that leave may be what a lost connection did not carry,
the viewer's `viewer_join` says `principal`, and the host gives it a
credential of its own (`linkCreds.principal`), which the connection's
loss marks gone as it does the links', and acts on what it sends only
while it vouches for its server, as for a link's viewer; the events stream's write
under way is cut (a passed write deadline) before its context ends. The
server's own tokens and links have no watch, so a build with no provider
asks nothing more.

**Sync.** Every local commit is told to the sync store
(`ext.ContinuityStore`) after it lands (`internal/api/sync.go`). Three
hooks hand the commits over in commit order, each under the lock that
orders them, for an adapter that only marks the document pending there:
the data directory's store (`store.Observe`, inherited by every `Sub`,
one mutex and sequence shared by all of them around each rename or
remove, an event naming a path and a number, never bytes), the ledger
(`OnCommit` with the run's pointer after each committed transition,
`Recover`'s included, and with the pointer of a run a continuation
marked, whose revision the mark bumps; and `OnPrune` with the pruned
run's last revision, its delete told at the one after) and Dispatch (`OnCommit` with a
commit's changes). `New` installs them before its first write, so the
start-up's own commits (the masked catalog, the crews' migration, the
recovery and the records it rewrites) are told too. What reaches the
store is an allowlist: `catalog.json` (every env value
`catalog.RedactedValue`, re-encoded from the saved bytes; one that does
not decode goes with no data), `crews/<id>.json`, `runs/<id>.json`, a
run's pointer (never the crew as launched, its rows or its logs) and a
reference to each Dispatch entity a commit changed; never the workbench
token, `links/`, `tls/`, `hooks/` or `ext/`. The adapter keeps a pending
set, not a queue: one entry per document in the order they became
pending, updated in place, holding no bytes; one goroutine delivers the
oldest as it is then (read through `store.OpenDoc`, or
`ledger.Pointer`; gone: `Deleted`), whole, in parts of 1 MiB read from
one open file past that. An entry leaves the set only when its whole
document is acknowledged: a delivery that errs, panics or outlives
`DeliveryWait` stays at the head and is tried again whole after a
backoff (1 s doubling to 5 minutes, reset by a success), so nothing
behind it goes first and no further local write is needed. Every epoch
begins with a replay of the whole state: a `replay` doc with a new
random epoch, every allowlisted document, every run pointer, Dispatch's
`log` doc at its last change's position, then `replayed`, told only once
each of them was acknowledged. One runs when the store's drain begins
(its `Start` succeeded, or at once for one that needs none), so every
server lifetime is an epoch of its own, one when the set would pass
`SyncPending` (65,536 documents, a replay's own listing aside), which it
is then emptied for, and one once a ledger that waited for another
server's owner lock takes it, for what that server wrote meanwhile. The
`replay` marker goes into the set under the lock that empties it, so a
commit made as a replay begins is behind it. A ledger whose file is there
but cannot be read fails the replay's listing, which is tried again after
the backoff: only a ledger with no database file holds no run. A ledger
or Dispatch whose `Open` failed, the server running without it, is no
empty store either: its replays deliver what they list but never end
with `replayed`. Nothing a sync store answers is written back; the
free default acknowledges every doc and keeps nothing.

**Notifications.** The event hub has one sink for everything that takes
the sessions' activity elsewhere, the notifier (`internal/api/notify.go`),
added by `New` where the webhooks' sink always was, so the hub hands an
entry to the SSE clients, then the notifier, then the run engine's
`OnActivity`, as before. Its sinks are the webhooks of the config, in
config order, then the providers' notification sinks, in registration
order. It types each entry once (`eventTypeOf`), looks its session up once
(name, agent, crew reference) and only when a sink wants the entry, and
queues one `ext.Notification` for every sink that takes it: a sink whose
`Events` is nil takes every session entry, any other the entries whose
event name or own type it lists, the rule a webhook applies. A webhook is
the first kind of sink: its body is rebuilt from the notification, which
carries every field of the entry (`webhookBody`, the same
`webhookPayload` as before, built once for every webhook that wants the
entry), so its body, `X-Conductor-Event` and signature are byte for byte
what they were; its queue is an `extQueue` too (256, the oldest dropped,
the drops logged as a webhook's), delivered by the webhook itself, with
its timeout, address rule and redirect rule unchanged. A provider's
notice (`Host.Notify`) reaches only the sinks that list `TypeProvider`,
never a webhook (no webhook may list it). Two notifications that are no
session's entry come by a call of their own (`send`): a durable decision's
change, for the webhooks and the sinks that take it, and a background
brief of Brakeman's that holds a new decision (`brakeman_needs_you`), for
the webhooks that list it alone, never a provider's sink. Each sink's `Events` is read
once, on its own goroutine (its supervisor's before its first `Start`, or
its queue's first delivery, before that delivery's `DeliveryWait`
starts), never by the hub: until it is read the
notifier queues everything for the sink and its delivery decides. No
sink delays the hub, a session, the engine or another sink; a server with
no webhook and no sink adds no notifier.

**Context.** A context provider gives an attempt of a managed run what to
read besides its task, and is told the files the agents touch
(`internal/api/extcontext.go`). The engine asks for an attempt's context
once its worktree is made and checked and its project manifest resolved,
before the task files are written (`Engine.SetContext`, the server's
`contextFor`), with the query read under the engine's lock and the
function called outside it: every provider at once, each through the
guard within `ContextWait` (5 s), so the attempt waits at most that long
and a late, failing or panicking provider adds nothing. A provider's
answer counts only when every block it gives, of its first eight
(`MaxContextBlocks`), passes `ContextBlock.Valid`; each block is named by
its provider, in registration order, and past `MaxTaskContext` (16 KiB)
together, counted as `task.json` keeps them, the last are left out until
the rest fit, the run's log saying how many and whose. The blocks go into
`task.md`'s Context section and `task.json`'s `context`, written through
the worktree's `os.Root` and cut first when the files pass their bound
(`fitTaskFile`). Each is recorded before the agent has it
(`docs/plans/context-seams.md`, CT-3): its text in the data directory's
context file of the attempt (`runs/context/<run>/<task>.<n>.json`) and a
row in the ledger (`attempt_context`: its phase, source, title, ref, pack
mark, the text's SHA-256 and size, never the text) added by the
transaction that records the attempt's worktree, so a file or a commit
that fails fails the attempt at its `worktree` stage before its session
starts; an engine with nowhere to record asks none. A provider late,
failing or out of bounds is no reason an attempt fails or a task's state
changes, and with no block the files are byte for byte what they were
before (the goldens in `internal/crew/testdata/taskfile`), with no row and
no file. The touch sink, the hub's last sink
(after the notifier and the run engine's `OnActivity`; a server with no
context provider adds none), takes the `file`
entries of server and hosted sessions after the session recorded them, makes each path absolute by the session's own
rule (`session.TouchedAbs`; `signal.HostAbs` for a hosted session, whose
host may run another OS) and queues one `ext.TouchedFile` per provider
(`TouchQueue`, 1,024, the oldest dropped) without waiting; a server
session's path its deny list refuses (`Local.Denied`, the rule the
touched index's readers apply) is never handed to a provider, the list
read as the touch is delivered, once for every provider, on a provider's
own goroutine, never the recording one.

**Decisions.** The decision router watches the sessions' attention, not
their activity (`internal/api/router.go`): a question can stop waiting
with nothing recorded. `localChange`, the hosted hub's `OnChange` and the
registry's `OnRemove` mark the session's id in a dirty set (one entry per
session, nothing dropped, never waiting), and a session tells a change of
what it keeps through `OnChange` as it tells one of what it shows; at
most 16 workers, one per
session at a time, take an id out, read one `Info` (what it shows and
`Kept`, the questions it keeps without showing them, from one lock
acquisition) and judge from it alone. A question not seen before is routed
once through the guard (`RouteWait`): the empty route records nothing, a
route with destinations one `status` entry, a route's answer is applied
once through the function `Host.Submit` uses (`Local.AnswerAs` for a
choice, which writes only the question's own choices through the
session's writer and claim, `Local.Submit` with `Question` for a line), a
person's earlier answer winning. A routed question the session neither
shows nor keeps, or shows answered in the terminal, is resolved (with
`Ended` once its session ended or left the registry); one first seen
answered in the terminal is never routed. The router keeps per session
the ids it saw (at most 64, the oldest no longer waiting forgotten first,
never one still shown or kept; a resolution not yet told waits in the
list below, not here), so a question set aside and shown again is routed
once. Resolutions wait in a first-in first-out list of the router's own,
told by one goroutine in order (`DeliveryWait`, its panic recovered), each
leaving only once told; past 1,024 routed and untold questions a new one
is not routed and is held skipped (warn once a minute). A question shown
while the router's `Start` has not succeeded is skipped the same way, and
so is one the guard never gave the provider (every call slot of its busy):
`Resolved` is told only of what `Route` received.
A hosted session is routed when its host said `answerAs`, from the
host's own last report (`HostView`: its attention and `kept`, one
message), never a change the server forwarded and the host has not yet
applied; its answers go to the host as `answer_as`, which applies them off
its control loop through one queue of four per connection, under its own
claim, and withdrawn first when the connection ends. A host back without
`answerAs` has none of its new questions routed, and those already routed
still resolved. A switchyard routes and answers none.

## Packages

| Package | Responsibility |
|---|---|
| `cmd/conductor` | the free build's entry point, `app.Main` with no provider registered; `serve`, `host`, `notify`, `hooks`, `skill`, `up`, `crews`, `history`, `completion`, `version` |
| `app` | the public entry point: `Run` (`cli.Run`) and `Main` (signals, the error, the exit code), for this module's `main` and for one in another module that compiles providers in |
| `ext` | the public extension API, standard library only: the eight interfaces (identity, decisions, context, notifications, sync through `ContinuityStore`, entitlements, media, runtime), their records with their bounds, waits and `Valid` methods, `Starter` and `Host`, and the registry a provider's `init` registers into and `Freeze` closes; a plain build registers nothing |
| `ext/local` | the free defaults, standard library and `ext` only: `Identity`, `Router`, `Continuity`, `AllowAll` and `Media`, each what main does without a provider (no principal, the empty route, nothing kept, everything allowed, no ICE server or room), and `Fill`, the one place that asks, which puts the default in the identity, router, sync and media slots nothing is registered in; `AllowAll` is the entitlement source's default, which no slot holds; and `Native`, the native Runtime (`internal/pty` and `internal/proc`, the two packages of this module it may import), which `Fill` puts in the runtime slot |
| `internal/cli` | flag parsing, help and completion text (the completion table and scripts, the rc-file line); no business logic |
| `internal/config` | JSON config, `CONDUCTOR_*` overrides, validation |
| `internal/catalog` | launchable agents (argv arrays, never shell strings), their yolo, trust and session recipes |
| `internal/store` | atomic JSON documents in the data directory, and plain files such as the generated workbench token |
| `internal/agents` | hook adapters per agent: assets under `dataDir/hooks`, launch injection, on-demand install, payload mappers |
| `internal/crew` | saved crews, one file each in `dataDir/crews/`: members, role prompts, start conditions, validation; runs: member sessions through the server's launch path, git worktrees, readiness and the trust hold, prompts, start conditions, handoffs between members (an activity sink and a change hook of `internal/api`), run state, change reports, member resume |
| `internal/crew/ledger` | the managed runs' ledger (#334): `runs/managed.sqlite` in the data directory, opened beside the records with the owner lock `runs/owner.lock`; one connection, every transition one transaction committed before the side effect it precedes; the rows of runs, tasks, attempts, checks (with their logs), commands (receipts) and events, each attempt, check and prerequisite row saying where it ran (`where_ran`, schema version 7); a table of where a run a registered provider launched came from (`run_origin`, schema version 13: its origin, operation id, subject, deadline, digest and confirmed selections, written with the run's first row and copied by a continuation); a decision router's outcome outbox (`decision_outbox`, schema version 14, a barrier), which nothing writes or reads yet, the record of the context each attempt was given (`attempt_context`, schema version 15, a barrier): a row per block, at its start or by a lookup's pack, never its text, which the data directory's context file keeps, read by the task route, the candidates and a Brakeman turn's filtered read, and a held answer's statement and a decision's copied-output verdicts (`decision_statements` and `decision_output`, schema version 16, a barrier, keyed by the decision record's number and deleted with its decision), which nothing writes or reads yet; recovery of what the last owner left open; read-only, with managed launches refused, when another server holds the lock, the filesystem has no locks, the server may not write the database file, or the database is damaged or newer |
| `internal/dispatch` | Dispatch's store: projects, tickets, their discussion and history in `dataDir/dispatch/dispatch.sqlite`; every write a typed operation with a kept receipt and its rows in the `changes` log; no HTTP, no session, no process |
| `internal/tracker` | an external tracker's contract for Dispatch (IN1a): the adapter, the records a read gives, the person's token as a `Credential` carried to one API address, GitHub references, the steps to reproduce, the hosts an image or a log may come from; standard library only |
| `internal/tracker/github` | the GitHub adapter: REST over `net/http` and GraphQL for the calls that address an item by its node id, every answer read to its bound, nothing retried; `githubtest` is its fake GitHub |
| `internal/quoted` | the one writer of the mark on text written outside Conductor (a GitHub title, description or steps to reproduce) wherever an agent is handed it |
| `internal/journal` | the session records (History): one JSON document per server session in `dataDir/history/sessions/` under the owner lock `history/owner.lock`, its evidence folded from the session's activity and chat, bounded, settled from the session's state, its resume receipts; standard library and `internal/store` only |
| `internal/history` | the index of history (History): `dataDir/history/index.sqlite`, a cache rebuilt from the stores; entries and links per source, the class from the kind alone, the budget, the search, `Similar`, `Check`; the third importer of `modernc.org/sqlite` |
| `internal/brakeman` | Brakeman's records: its configuration, the requests people make of it, the briefs its turns hand back and their evidence refs, as JSON documents in `dataDir/brakeman/` under its own owner lock; no HTTP, no session, no process |
| `internal/proto` | frame codec and message structs (mirrored in `web/app/utils/protocol.ts`) |
| `internal/pty` | process start, resize, stop; environment allowlist; the native Runtime's terminal |
| `internal/proc` | a bounded run of one command outside a PTY: argv, directory, timeout, the output's first and last bytes, the process group killed when the run ends; the managed-run checks' runner (#334) |
| `internal/session` | ring buffer, fan-out hub, `Local` session (submissions, attention, trust watcher, the agent's own session) over a `Process` (a Runtime's terminal through `RuntimeProcess`), registry, bounded file reads |
| `internal/share` | share tokens (random, hashed at rest) and revocation |
| `internal/signal` | hosted sessions: host connections, viewer brokering, relay |
| `internal/api` | HTTP routes, admin/share/host authentication, viewer and host WebSockets; the operating guide (`guide.go`), Brakeman's desk (`brakeman*.go`) and History's recorders, indexer, sources and routes (`history_*.go`, `commits.go`); every server session started through a Runtime (the native one, or the one offered managed runs, `extruntime.go`) |
| `internal/hostagent` | `conductor host`: control connection, pion peers, relay, local terminal; its command started through `Options.Runtime`, the native one |
| `internal/notify` | `conductor notify`: reports from inside a session; hook payload mappers, the agent's own session id among what they read |
| `internal/web` | embedded SPA with index fallback |
| `web/` | Nuxt 4 + Nuxt UI 4 + xterm 6 workbench |

## Security model

- The workbench token protects launching, listing, stopping, link management and
  editing the agent catalog, which is as powerful as the server user: a saved
  agent's argv and env run as that user.
- Share links carry their own 256-bit token; only its SHA-256 is stored. A link
  grants `view` or `control` on exactly one session, or, for a run link, on
  every member session of its run, and can be revoked, which
  disconnects its viewers immediately; one that expires disconnects them as
  it expires. A viewer's link is checked again as the viewer attaches, under
  the session's lock, which a revoke takes after marking the link to close
  its viewers: a viewer attaching meanwhile is either refused or closed.
- Host tokens allow registering hosted sessions. A host never receives admin or
  share tokens.
- A plain connection to another machine is said out loud. `conductor host`
  refuses a plain `http://` (or `ws://`) server that is not this machine
  (`localhost` in lower case, `127.0.0.0/8`, `::1`: the hosts a proxy the
  environment names never carries; `config.PlainOffMachine`) before it
  writes or dials anything, unless `--insecure` says to go ahead, and then
  says on stderr and in its log that what passes travels in the clear and
  unverified; a redirect the dial follows is held to the same rule as the URL
  given. A server's own uplink follows it through its config: such a
  `rendezvous.server` is a config error unless `rendezvous.insecure`
  (`CONDUCTOR_RENDEZVOUS_INSECURE=1`), so `conductor serve` and `conductor
  switchyard` stop at start with the words, and the file is left as it is.
  The admin client (`conductor up`, `conductor crews`), which sends the
  workbench token with every request, refuses such a `--server` (or
  `CONDUCTOR_SERVER`) before any request unless `--insecure`. The desktop
  app's Settings page refuses such a switchyard as it is saved; settings
  saved with one before are kept, and the app starts its server without
  publishing until Settings names an `https` one.
- A server is named by its address alone. `rendezvous.server` (file or
  environment) and `conductor host --server` (`CONDUCTOR_SERVER`, read once
  the flags are) refuse a URL with user information, a query or a fragment
  (`config.ServerURLExtra`), publishing on or off: tokens have settings of
  their own. Logs, errors and replies show a server URL as its scheme, host
  and path (`config.ShownURL`), as the URL a hosted session's hooks report to
  is built; a failed control dial is said in the host package's own words
  (`dialFailure`), never the HTTP, TLS or WebSocket library's, which quote the
  URL dialed or what the server sent. The desktop app refuses such a
  switchyard as Settings saves it; one saved before is kept, never handed to
  the server, and Settings says why.
- Commands are argv arrays from the catalog; user-supplied extra arguments are
  appended element-wise only for agents that allow it. Server sessions get an
  allowlisted environment; `CONDUCTOR_*` from the server's own environment never
  reaches a child, and Conductor sets only the few a session needs itself.
- Yolo recipes are catalog data, applied as argv and through the filtered
  environment; they run agents without their permission prompts (Codex's
  without its sandbox) as the server's user. An agent session id is passed to
  an agent only as one argument, after matching its agent's pattern and
  beginning with a letter or a digit.
- The allowed roots are held in one place that can change while the server
  runs (an atomic list, one lock for writers). Every folder agents may use,
  configured or added, stays the folder it was when it was allowed (as the
  server started, or as it was added): a link put in its place or above it,
  or another folder made at its path, leads nowhere; a launch opens its
  folder through the root's kept identity. Running sessions are never touched
  by an add. The whole disk, the home folder and the folders above it or
  above Conductor's data are told by what the folder is, whatever name
  reaches it. What these folders are, and are not (no sandbox), is said in
  `docs/features.md`.
- Server session working directories must resolve under `allowedRoots` after
  symlink evaluation, and are opened through the root they lie under
  (`os.Root`): the process starts in the directory opened (on Linux by its
  descriptor; on macOS by its path, checked to name it just before the
  start), and the session keeps it open. File reads, listings, finds
  and saves are confined to that directory: a path is checked, then opened
  from it one element at a time without following links, so a link put on
  the way after the check leads nowhere. In
  server sessions they never reach the data directory, the config file or the
  catalog file, even when those lie inside it; a hosted session refuses the
  same files of the server on its machine (`~/.conductor` or the data
  directory the environment names, the files `--server-config` names, and
  the desktop app's directories).
- Frame sizes, viewer counts, session counts, scrollback and in-flight file
  requests are all bounded. Query strings (which may carry tokens) are never
  logged; a request is logged by what the server holds, never by what a
  client sent: the route pattern it matched (`/api/join/{token}`), on a
  catch-all route that pattern alone (`/`, `/api/`), unless the path is
  exactly one of the embedded app's files, and with no route
  `(no route)`; its method is one of the standard methods or `(other)`.
  A workbench token the server generates is kept in
  `workbench-token` in the data directory (mode 0600, written atomically) while
  the server runs, and nowhere else but the `--print-listen` line; the
  terminal and the log name the file, never the token. A configured token
  removes the file. The server that keeps it holds a lock on
  `workbench-token.lock` beside it, so a second server started on the same
  data directory leaves it alone, and one of those that generates its own
  token stops unless it has `--print-listen`.
  `serve --token-env NAME` makes the variable `NAME`'s value the token, in
  the place of a configured one: refused at start when the flag's value is
  not a variable's name (the empty one included) or the variable is unset
  or empty (never falling back to a configured or generated one), taken
  out of the server's environment, so nothing it starts inherits it, and
  printed, logged and kept nowhere: no handshake field, no token file, no
  error or log line that repeats what the flag was given (a token given
  by mistake as the name included).

## Persistence

Sessions, links and crew runs remain in memory, while the data directory
(`dataDir`) holds UI-managed state as JSON files, saved crews included, and
the records of runs that ended (`runs/<id>.json`, the run as the API answers
it, 500 at most), which `GET /api/crews/{id}/runs` lists after the live runs. A
server restart ends server sessions and forgets links and runs (worktrees and
their branches stay on disk), and with them what Resume needs: an ended session
can be resumed while it is listed, a crew member while its run is kept. A
server session's record (`history/sessions/<id>.json`, History) outlasts
the restart, and the agent's conversation can be resumed from it. Hosted
sessions survive a brief server outage
through the host's reconnect-and-resume secret only while the server process is
alive.

A managed run (a crew with tasks, #334) has its truth in the ledger,
`runs/managed.sqlite`, beside the records: its record is a cache of it with a
revision, never counted among the 500, never pruned by the records nor marked
interrupted when they open, and never written back to an older revision.

Dispatch's store, `dispatch/dispatch.sqlite` beside the ledger, keeps the
projects, the tickets and their history across restarts: one SQLite file
and its write-ahead log, checkpointed into it as the server shuts down, and
the attachments' files beside it in `dispatch/attachments/`. A
ticket's delete is a tombstone that keeps its key, a project is archived
and never deleted, and the log keeps every change; only the receipts past
the newest 20,000 are dropped, the log still answering a resend of an
operation that ran. A database a newer Conductor wrote, or one that fails
its check, opens read-only: its reads are answered, its writes refused with
why, and it is never written.

Brakeman's records, `brakeman/` beside them, outlast a restart too: a
request the restart finds starting or running reads `interrupted`, one
still queued is launched by the next server's desk once it listens, and a
make a stop cut short is settled from Dispatch's receipts and the crew
store before Brakeman's routes serve. An export carries them as plain
files and leaves `brakeman/owner.lock` out, as it does the ledger's.

History's session records, `history/sessions/` beside them, outlast a
restart: a record found open at the next start reads `lost`, and a resume
receipt left pending is settled by whether its session's record exists.
The index, `history/index.sqlite`, is a cache of every store and is never
the truth: it is rebuilt when it is missing, damaged or of another
version, and an export leaves it out (`derived`) with `history/owner.lock`.

The app's screens' state, `ui/` (`internal/api/ui_state.go`), is three
documents the web app reads after its first paint and writes a second
after a change: the layout, the palette's recents and the pinned sessions,
each stamped with when its content last changed and the data directory's
writer id (`ui/writer`, which an export leaves out as `instance`, so two
machines restored from one export write under two ids). A put that changes
nothing writes nothing, and the browser's local storage stays the cache it
draws from first; a server without the routes leaves the app as it was.

Export and restore (`internal/export`, Program item C6) move the data
directory to another machine as one zip archive. `GET /api/export` writes it
while the server runs: the runs' records first, then the ledger's snapshot
(`VACUUM INTO` on its own connection, under its lock), then Dispatch's
snapshot and the attachment files that snapshot's live rows require (read
from the snapshot itself, never a walk of `attachments/`; a snapshot taken
again, at most three, when a file it names went meanwhile), then the other
documents and files (never a run's record written after the records' copy,
which could lead the archived ledger), then the manifest, every file with
its size and SHA-256. One table says what an export leaves out and a restore refuses:
secrets, locks, temporary files, a provider's `ext/`; of two paths one name
to a filesystem that folds case or trailing dots, the export takes the
lower-case one and leaves the other out, so that what it writes restores. The installer
(`export.Install`, under the `restore.lock` reservation its caller holds)
takes an archive only into a data directory with no server data, checks the
whole archive before it writes a byte (an attachment's file must hash to
its name; no two paths are one name to a filesystem that folds case or
trailing dots), stages it in `.restore-<random>`
through an `os.Root` and syncs every file and directory (a sync that fails
refuses it), checks the staged Dispatch database's attachments and
the directory again, then renames each top-level entry into place with a
rename that refuses a name already there, so nothing is renamed over, not
even a name another writer made after the check (`hooks/` moved aside
first; where the kernel has no such flag, a directory's name is taken with
`mkdir` first and the staged directory renamed over that empty one), and
syncs the data directory, a failure there reported. The next `serve` opens what was
restored as its own: the ledger's recovery marks what ran at the export
interrupted and `syncRecords` mends a record that lagged. `conductor
export` asks the route, or with `--data-dir` reads a directory no server
holds and that holds server data, under the reservation (read-only
snapshots, the catalog resolved against `--config`, the archive never
inside it);
`conductor restore` installs a file, or with `--provider` the sync store's
copy, into the directory `serve` would use, under one reservation from
before the first byte to after the last rename; `runServe` takes the same
reservation before `store.Open` and lets it go once `api.New` has returned,
so a restore and a starting server never share a directory. The
reservation holds `restore.lock` open and locked (flock, where the
filesystem has locks) and names its holder: a file no process holds that a
killed serve or export left is taken over, a cut-short restore's never.

The data directory stays the truth when a sync store is registered: each
commit of the store, the ledger and Dispatch is told after it lands
(Extensions, Sync), in commit order, and nothing a sync store answers is
written into the directory while a server runs. No schema changes for it;
a provider's own state lives under `ext/<name>/`, which sync never sends.
