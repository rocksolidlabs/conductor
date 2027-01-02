# Conductor repository contract

Conductor runs coding agents in PTYs and shares their terminals, to watch and drive from anywhere. One Go module, one Nuxt app, one binary.

Read these when the work needs them, not at the start: `docs/repository-map.md` (where things are, how to extend them), `docs/checks.md` (the checks of each surface), `docs/flaky-tests.md` (before a test that waits), `docs/dependencies.md` (before a dependency), `docs/design/system.md` (before a screen).

## What every change keeps true

- Every affected surface is tested. Server and CLI changes get Go tests of the packages they touch; a change to concurrent code (goroutines, locks, channels, state shared between requests) also gets `go test -race` on the tests that cover it, run by its author, and nothing else does: CI runs no race tests; UI behavior gets vitest and Playwright; a change across both gets both. Python tooling runs the scripts suite.
- A protocol change touches `internal/proto`, `web/app/utils/protocol.ts` and `docs/protocol.md` together. Every new frame or message gets a size limit and a test.
- Stdlib first: `net/http` mux with method patterns, `log/slog`, `encoding/json` with `DisallowUnknownFields`. A new Go dependency needs a reason in the pull request.
- A dependency added, removed or upgraded regenerates `THIRD_PARTY_NOTICES` with `make notices` (after `npm ci` in `desktop/` and in `mobile/`), committed with it. A package that ships without its licence text gets the upstream text in `scripts/notices/`.
- Every commit is signed off by its author (`git commit -s`): the line certifies the Developer Certificate of Origin in `DCO`, and CI's `dco` job checks it. `CONTRIBUTING.md` (Sign-off) says how a branch is repaired.
- Commands are argv arrays. Never build a shell string from user input.
- Compare tokens with `share.Equal`; store only hashes; never log query strings.
- Server session working directories go through `resolveCwd` (a launch through `openCwd`, which opens the folder it checks). File reads and saves go through `session.ResolvePath` and then the session's `session.Folder` (an `os.Root`), never a path opened again.
- Per-connection bounds stay: read limits, queues, in-flight file requests.
- **No user's language or tool is a limit.** What Conductor does with a project (finding, building, testing, reading what a command printed) works for every language by a general rule; knowing a tool by its name may make it better, never possible. Before it is done it is tried on languages Conductor is not written in (Java, C#, Ruby, PHP), and "less precise for X" is no known weakness: it is fixed.
- **A new version carries forward what people have stored, by itself** (no command to run, no backup to make, nothing lost), and `scripts/update_check.py` tries it with the newest published release's own server on every pull request: what is new and stored gets its line there. Going back to an older version is not supported: build nothing for it.
- UI components come from Nuxt UI, colours from the brand palette in `web/app/app.config.ts` and `docs/design/brand.md`. The junction mark is artwork, never a status light.
- Names follow the railroad: Conductor is the application, Yardmaster the agent harness (a crew with tasks runs as its managed run), Dispatch the ticketing and project tracking component (its items are tickets), Brakeman the sidekick agent, Switchman the task router to come. What the engine does to a run's tasks is called scheduling where people read it.
- `internal/web/dist` (but `.gitkeep`), `web/.nuxt` and `web/.output` are not committed. `web/package-lock.json` is.
- **On Windows and WSL the person configures no networking, ever:** no `netsh interface portproxy`, no `.wslconfig` edit, no `networkingMode=mirrored`, in docs, screens, tests or checklists. What must cross Hyper-V's NAT, the desktop app forwards itself. A check that would need such a step runs on a machine that is not WSL. The maintainers have said this twice; do not raise it again.

## Working an issue

1. **Write down what done means, before any code.** Three to five lines in the issue that a person could try, and what is left out. A maintainer agrees to them. What the issue leaves open is answered by a maintainer, never guessed.
2. **One builder,** from start to finish, in one worktree. Its own helpers are its business. Begin with a test that fails. Before hardening a mechanism, look for a way that does not need it: a flag, an argument, an interface the other program already has.
3. **Programs run the checks:** those of each affected surface before every push, and CI. A check that did not run is reported as not run, never as passed. A test that fails in the change's own checks is fixed in it.
4. **One review, by another model, against the done lines.** The Codex adversarial review runs once, when the change is complete and before its pull request is opened. Its focus quotes the done lines. A finding blocks for three reasons only, and shows the steps:
   - a done line fails;
   - a person would hit a break the change makes;
   - it is a security hole.

   Everything else is filed or dropped. A finding is a claim: check it in the code, then fix it or say why not.
5. **One look at the fixes,** by the same reviewer, at the fixes alone. Then the pull request is opened, and it merges on green CI.

**Stop and ask a maintainer** when a third round would start, when the code without its tests passes twice its first size, or when a fix needs a second mechanism to hold up the first. Say what is left and what you would cut. (In December 2026 two changes went through six and eight review rounds, grew to three times their size, and for two days gave nobody anything.)

The review comes from the Codex plugin for Claude Code (`openai/codex-plugin-cc`) and reads committed work only. A person types `/codex:adversarial-review --base origin/main <focus>`. An agent runs the plugin's script from the worktree under review, with the plugin's root read from `~/.claude/plugins/installed_plugins.json`:

```bash
node "<root>/scripts/codex-companion.mjs" adversarial-review --wait \
  --base origin/main "<the done lines, the three reasons, the risks this change touches>"
```

When it cannot run, no pull request is opened and a maintainer is told at once: no other review stands in for it. A maintainer runs it for a contributor's pull request, which may be opened as a draft before it and stays a draft, however green its CI, until the review has run and its findings are answered.

### One piece of work, one pull request

- The branch is `issue-N`, cut from `main` in a worktree of its own (`gh issue develop N --name issue-N`). The branch on origin is the claim: one that already exists is someone's work, so ask before touching it. Assign yourself, and never hold two open issues at once; a bundle's issues count as one.
- Related work is one pull request, a bundle: the rows of a plan, the issues of one feature, several small fixes. Its branch is named for the first of its issues, `Fixes #N` stands once for each, each issue's commits are a series that can be reverted alone, and one review reads the whole.
- Alone in a pull request: a change at a boundary (sign-in, tokens, links, who may answer or act, the host link, what `.mcp.json` starts), with a security pass beside its review; a fix people are hitting now; a ledger migration.
- A bug the work itself caused is fixed in it, never filed and left. A defect outside it gets an issue, and a maintainer decides when.
- The body names who made it, with a session link when there is one. Done says how each done line was tried. Verification lists the commands run and their results, the head the review read, and its findings with their answers. A security finding and its answer go to a draft advisory instead, never here.
- Answer every review comment, fixed or why not, and resolve its thread. A maintainer merges, or says who may.
- The Project board follows the work: Backlog or Ready when an issue is filed, In progress when its branch is cut, In review when its pull request opens. Handing off: push, leave one comment saying what is left, unassign yourself.
- Work a maintainer asks for directly gets an issue first (search for an existing one). A contributor without write access follows `CONTRIBUTING.md`.
- **Vulnerabilities go in a GitHub Draft Security Advisory,** never in an issue, pull request, commit message or doc, until a maintainer decides on disclosure (`SECURITY.md`).

### When a crew helps

A small fix needs no crew. Work that mixes vendors, or outlives one session, runs as a managed run from a Dispatch ticket: two or three members, the done lines as the ticket's acceptance criteria, one checker of another vendor. Splitting up a task, research and helpers of the same vendor are left to the agent's own tools.

## UX and UI priorities

- Start from the person's main task and give its next action clear priority. Reuse an existing pattern and component first. `docs/design/system.md` and `PRODUCT.md` win over outside guidance; `docs/design/tools.md` names tools that help.
- People use Conductor all day: simpler means less to watch, never more presses for daily work. How often a thing is used decides whether it stays in view, never how advanced it looks: Yolo stays in view.
- Choose a sensible default where a decision is not needed. Add a control only for a task that was asked for or is clearly necessary, and show an implementation setting only where people need to understand or control it. Keep labels, accessibility and a way back.
- No change makes a session's Chat or Terminal view slower to use: one that touches Chat, Terminal, Your turn (today Needs you) or the Yard runs `make speed-check` before its pull request. A settings page folds nothing and cuts nothing: its settings are the page.
- Look at the changed screen rendered, and walk its main task, at 1440, at 390 and in a wide, short window (about 2000 x 810): `make web-build build-go`, then `CONDUCTOR_E2E_DAY_OPEN=1 npx playwright test day.spec.ts -g open` in `web/`. Then check the other tasks the change touches. The pull request says so when nobody could look.

## Tests that do not flake

Most flakes had one of these causes; `docs/flaky-tests.md` has the rest, with how each was proved.

- Wait on the mechanism, never on the clock: poll for the state, or drive the step through a seam. A bound only stops a hang.
- Wait for a state that holds, never one passed through, and never one the start already meets.
- Read what decides, not what is shown: the ledger for a run, the session's record for a session.
- Count only what the test made, and end what it started before its folders go.
- One Playwright run in a worktree at a time.
- Prove a fix the way it failed: `go test -race -count=30`, or `npx playwright test <spec> --repeat-each 10`, and once more under load. A flake seen once that blocks nothing is one line in issue #281.
