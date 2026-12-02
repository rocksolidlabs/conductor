# Codex app-server fixtures

What `codex app-server --listen stdio://` says to the driver, one JSON-RPC
message a line (the `"jsonrpc":"2.0"` header left out, as the app-server page
says the wire leaves it), for the driver's tests (`codex_test.go`).

## The schema

`surface-0.172.0.json` is an extract of the schema Codex 0.172.0
(`CodexMinVersion`) generates for its app server, once with the stable
surface alone and once with the experimental one:

    codex app-server generate-json-schema --out DIR
    codex app-server generate-json-schema --experimental --out DIR

run with `CODEX_HOME` set to an empty folder of the run's own, so that no
configuration or sign-in of anyone's was read. It keeps, for each side, the
client's request methods with their parameters' names, the client's
notifications, the server's request methods, the fields of `clientInfo`, of
`initialize`'s capabilities and of a text input; and, from the stable side,
the values the server takes in an answer to a command's or a file change's
approval and to an MCP server's form. `TestCodexStableSurfaceOnly` holds
every line the driver writes to the stable side.

## Recorded

Recorded from a real run of Codex 0.172.0's app server, one message the
server wrote a line, every private field rewritten: every path of the run's
folder is `/work`, its home `/codex-home` (a conversation's file
`/codex-home/sessions/rollout.jsonl`), every thread, turn and item id and
every id of the model's messages a made-up one (the session's thread
`019a0000-0000-7000-8000-000000000001`), the shell `/bin/sh`, the
repository's commit zeros, the user agent's system `linux; x86_64` and its
client's version `1.0.0`; the instruction sources are left empty. The
server's notices of its configuration (`configWarning`, `warning`), of
remote control, of the account and of its limits, and the start of every
tool server but Conductor's, are left out. The driver's own calls are
renumbered as the replay writes them (initialize 1, thread/resume 2, the
turn's message 3).

- `recorded-resume-and-tool.jsonl`: the initialize answer, the thread
  resumed (its answer checked: the session's folder, the person as
  reviewer), a turn whose call of Conductor's `guide` asks through an MCP
  server's form (declined), the call failing.
- `recorded-commands.jsonl`: a turn of two commands, each asked about
  (`accept`, an amendment and `cancel` listed): the first allowed, the
  second denied (`cancel`).
- `recorded-file-change.jsonl`: one change of three files (an add, an
  update, a delete), announced whole before it is asked about, allowed.
- `recorded-interrupt-with-a-request-open.jsonl`: a command allowed, a
  second asked about and left open, the turn interrupted: the turn's end
  comes before the request's resolution.
- `recorded-slash-and-at.jsonl`: a message that starts with `/` and holds
  `@path`, taken as written; the model reads the files with a command.
- `recorded-writer-held.jsonl`, `recorded-unknown-profile.jsonl`: a resume
  refused (the thread's writer held elsewhere; a saved permission profile
  not defined).

## Hand-built

For what no recording holds, built by hand from the stable schema's
shapes:

- `hand-built-mcp-and-others.jsonl`: a tool of an MCP server's, an MCP
  server's form (declined), a tool call of the client's (none registered:
  refused), a subagent's thread's items (ignored), a warning and a method no
  driver reads, a web search.
- `hand-built-not-signed-in.jsonl`: a start whose first turn fails
  `unauthorized`.
- `hand-built-limit.jsonl`: a retried error, then a turn that fails
  `usageLimitExceeded`.
- `hand-built-command-reason.jsonl`: a turn of two commands asked about in
  the shape 0.172.0 sends a moved conversation's command approval (`kind`,
  `environmentId`, a `reason`, `commandActions`, the decisions `accept`, an
  amendment and `cancel`), made-up words throughout: the first allowed, put
  to the person with its reason; the second carrying
  `additionalPermissions`, refused at once (`cancel`).
- `initialize-exchange.jsonl`: the `initialize` the driver writes (its
  `clientInfo`, the capabilities `{"experimentalApi": true}` and no other;
  `VERSION` the build's), and the answer of the recorded run.

Their ids are made up, their paths `/work` and `/codex-home`. No fixture
holds an account, a plan, an email or a token
(`TestCodexFixturesHoldNoAccount`).

Each `.events` file is what the driver told the session and, after
`--- written`, what it wrote back (`go test -run TestCodexFixturesReplay
-update` writes them).
