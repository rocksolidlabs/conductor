# Conductor repository contract

Conductor runs coding agents in PTYs and shares their terminals, to watch and drive from anywhere. One Go module, one Nuxt app, one binary. Read `docs/repository-map.md` for architecture and extension points; `docs/dependencies.md` before changing dependencies. These are on-demand references, not startup imports.

- Test every affected surface. Server/CLI changes get Go race tests; UI behavior gets vitest and Playwright. Changes spanning both require both. Python tooling runs the scripts suite. See `docs/checks.md`; report unavailable checks accurately.
- Protocol changes touch three places together: `internal/proto`,
  `web/app/utils/protocol.ts` and `docs/protocol.md`. Every new frame or message
  gets a size limit and a test.
- Stdlib first: `net/http` mux with method patterns, `log/slog`, `encoding/json`
  with `DisallowUnknownFields`. New Go dependencies need a reason in the PR.
- A dependency added, removed or upgraded (go.mod, `web/`, `desktop/` or
  `mobile/` packages) regenerates `THIRD_PARTY_NOTICES` with `make notices`
  (after `npm ci` in `desktop/` and in `mobile/`), committed with it; CI
  checks it is current. A package that ships without its licence text gets
  the upstream text in `scripts/notices/`.
- Every commit is signed off (`git commit -s`): the line certifies the
  Developer Certificate of Origin in `DCO`, and its name and address are
  the commit author's. CI's `dco` job fails a pull request with a commit
  that lacks it. `git rebase --signoff origin/main` fixes a branch of your
  own commits; `CONTRIBUTING.md` (Sign-off) says how, and how a merge
  commit or another author's commit is repaired.
- Commands are argv arrays. Never build a shell string from user input.
- Compare tokens with `share.Equal`; store only hashes; never log query strings.
- Server session working directories go through `resolveCwd` (a launch
  through `openCwd`, which opens the folder it checks); file reads and saves
  go through `session.ResolvePath` and then the session's `session.Folder`
  (an `os.Root`), never a path opened again. Do not bypass either.
- Keep per-connection bounds (read limits, queues, in-flight file requests).
- UI components come from Nuxt UI; use the brand palette in `web/app/app.config.ts`
  and `docs/design/brand.md`. Screens follow the design system's rules,
  `docs/design/system.md`. The junction mark is artwork, never a status light.
- Names follow the railroad: Conductor is the application, Yardmaster the
  agent harness (a crew with tasks runs as its managed run), Dispatch the
  ticketing and project tracking component (its items are tickets; what
  the engine does to a run's tasks is "scheduling" where people read it),
  Brakeman the sidekick agent to come, Switchman the task router to come.
  Docs, UI text and issues use these names.
- Do not commit `internal/web/dist` contents (only `.gitkeep`), `web/.nuxt` or
  `web/.output`. Commit `web/package-lock.json`.
- **Windows and WSL: the person configures no networking, ever.** Never ask
  for `netsh interface portproxy`, `networkingMode=mirrored` in
  `.wslconfig`, a `.wslconfig` edit, or any other manual step to expose the
  server inside WSL. Whatever must cross Hyper-V's NAT, the desktop app
  forwards itself (today UDP for ICE, `desktop/src/udp-forwarder.ts`;
  forwarding the TLS listener and mapping the router from Windows are the
  app's job too, not yet done). Docs, setup screens, Settings text, test
  instructions and by-hand checklists follow this; a check that would need
  such a step on WSL is done from a machine that is not WSL, or waits for the
  app. The maintainers have said this twice; do not raise it again.

## UX and UI priorities

Optimize for completing the user's task with fewer unnecessary decisions.

Before adding a screen, adding controls, or restructuring a flow:
- Identify the user's main task and the information needed to complete it.
- Where your agent has uxui-principles (an MCP server a person may add:
  `docs/design/tools.md`), consult it for relevant guidance on cognitive
  load, Hick's Law, progressive disclosure, and the applicable flow
  checklist; without it, work from the design system alone. Name a
  principle by its id; never copy its text.
- Reuse established interaction patterns and existing components.
  Outside guidance gives way to `docs/design/system.md` and `PRODUCT.md`.

When designing:
- Give the main task and its next action clear visual priority.
- Keep frequent actions visible and easy to reach.
- Reveal infrequent and advanced options at the point of need. How often
  a thing is used decides, never how advanced it looks: Yolo stays in view.
- Choose sensible defaults when a meaningful user decision is unnecessary.
- Expose implementation settings only when users need to understand or
  control them.
- Add controls only when they serve a requested or clearly necessary task.
- Preserve clear labels, accessibility, discoverability, and recovery.
- People use Conductor all day: simpler means less to watch, never more
  presses for daily work. No change makes a session's Chat or Terminal
  view slower to use. A settings page folds nothing and cuts nothing: its
  settings are the page.

Before finishing:
- Inspect the rendered interface and walk through the main task, in a
  wide, short window (about 2000 x 810) as well as at 1440 and 390: after
  each change, `make web-build build-go`, then in a terminal of its own
  `CONDUCTOR_E2E_DAY_OPEN=1 npx playwright test day.spec.ts -g open` in
  `web/` (the seeded day, `docs/checks.md`; it runs until Ctrl+C, and no
  other Playwright run starts in that worktree while it does). An agent
  that cannot open a page says so in the pull request.
- Review competing actions, redundant information, unnecessary steps,
  and choices that could be handled by defaults.
- Apply justified simplifications, then verify affected secondary tasks.
- Briefly explain, under What changed and why in the pull request, the
  decisions removed, deferred, or handled by defaults.

## Working an issue

GitHub Issues are the backlog; the Project board is a view of them. One
piece of work, one branch, one pull request, and CI is the only gate: the
piece is an issue, or a bundle of related issues (below). The
maintainers are the owners of the `rocksolidlabs` GitHub organization
(`CONTRIBUTING.md`, Who decides); they merge and decide. The assignment,
branch-on-origin and Project board bullets below are the maintainers' and
the agents they run, who have write access; a contributor without it
follows `CONTRIBUTING.md`'s fork path, and a maintainer assigns the issue
and moves the board for them.

- Take the issue you were given, or else the top unassigned issue labelled
  `ready`. Assign yourself. Never hold two open issues at once; a bundle's
  issues count as one.
- Work on the branch `issue-N`, cut from `main` and linked to the issue
  (`gh issue develop N --name issue-N`), in a worktree of its own. The
  branch on origin is the claim: one that already exists is someone's work,
  so ask before touching it.
- **Related work is one pull request, a bundle.** The rows of a plan, the
  issues of one feature, and several small features or fixes that touch no
  boundary are built at the same time on one branch (named for the first
  of its issues; builders in worktrees of their own feed it) and land as
  one pull request: `Fixes #N` once for each issue, and each issue's
  commits a series of their own, so that one can be reverted alone. No
  pull request, no review round and no by-hand check per row. One review
  of the whole at the end, the Codex adversarial review in it (below): a
  defect a person would hit and any security
  defect are fixed in the pull request (a bug in the stream is fixed in
  the stream, below); a finding that is neither is filed or dropped, not
  chased through more rounds; a second round is for a boundary only.
  (2026-11-16: a stream of 41 rows was cut into 41 pull requests, each
  with review rounds and checks of its own; three had merged after a
  night.)
- **Kept out of a bundle:** a change at a boundary (sign-in, tokens,
  links, who may answer or act, the host link, what `.mcp.json` starts)
  gets a pull request of its own, or a part of a bundle that is its own
  with an adversarial review of its own; a fix people are hitting now
  ships alone and at once; a ledger migration ships alone, so that it can
  be reverted alone.
- Open a draft PR at the first commit, and tick the template's checklist.
  `Fixes #N` finishes the issue; `Part of #N` leaves it open. Say in the PR
  body which agent or person made it, with a session link when there is one.
- **Every pull request gets a Codex adversarial review before it is
  opened, and what is committed afterwards gets one before it is marked
  ready**: a second model questioning the design, not only the lines. The
  draft at the first commit is opened once that commit has had its
  review. For a bundle, the review before ready is the bundle's one
  review of the whole at the end (above), run when its last part has
  landed, in passes with a focus each when the bundle is large. A fix
  made to answer a finding of that review is reviewed again only where
  the bundle rule allows a second round, at a boundary; Verification
  names the head the review read and the commits made after it. The
  review comes from the Codex plugin for Claude Code
  (`openai/codex-plugin-cc`). A person types
  `/codex:adversarial-review --base origin/main <focus>`; an agent cannot
  invoke that command and runs the same review through the plugin's
  script, from the worktree under review, with the plugin's root read from
  `~/.claude/plugins/installed_plugins.json`:

  ```bash
  node "<root>/scripts/codex-companion.mjs" adversarial-review --wait \
    --base origin/main "<focus: the risks this change touches>"
  ```

  It reads committed work only, so commit first. A finding is a claim:
  check it in the code, then fix it or say why not, and list the findings
  and their answers under Verification (a security finding goes to a
  draft advisory instead, below). When the review cannot run (no sign-in,
  or no capacity on a second try), the pull request is not opened, or
  stays a draft, and a maintainer is told at once: no other review stands
  in for it, and no pull request is marked ready with this review listed
  as not run. A maintainer runs it for a contributor's pull request.
  (2026-11-27: a bundle of some eighty parts was marked ready with the
  review listed as not run.)
- Keep the Project board current: an issue goes on it when it is filed
  (Backlog, or Ready), moves to In progress when its branch is cut and to
  In review when its PR is pushed; Done follows the merge by itself. New
  issues do not land on the board on their own.
- Before every push run the checks for each affected surface
  (`docs/checks.md`). Report a check that did not run as not run, never as
  passed. Mark the PR ready when it is complete and green, and its Codex
  review is answered (above).
- Answer every review comment: fix it, or reply why not, then resolve the
  thread. A maintainer merges. Merged is done, and GitHub closes the issue.
- Blocked or handing off: push, leave one PR comment saying what is left,
  and unassign yourself.
- Work a maintainer asks for directly gets an issue first (search for an
  existing one).
- **A bug in the stream you are working is fixed in that stream, never
  filed and left.** The stream is the whole piece of work, not the PR in
  front of you: every PR of a multi-PR stream (the harness's twelve rows),
  and a by-hand or live check of it. A bug the stream's own code caused,
  found by any of its PRs, its reviews or its checks, is fixed before the
  stream is called done: in the PR that found it, or in a fix PR of the
  stream right after it. A check that finds bugs is not finished when it
  files them. (2026-10-24: the harness's live check found five defects in
  the harness and filed them as #351 to #355 instead of fixing them.)
- A product defect outside the stream, one the stream's code did not
  cause and does not need, gets its own issue, and a maintainer decides when.
- A test that fails in the PR's own checks is fixed in that PR and named in
  its body under its own heading; no issue. A flake seen once that blocks
  nothing goes as one line into the single standing flaky-tests issue
  (#281), fixed when someone is in that file anyway; no issue per flake.
- Vulnerabilities go in a GitHub Draft Security Advisory, never in an
  issue, PR, commit message or doc, until a maintainer decides on disclosure
  (`SECURITY.md`).

## Tests that do not flake

Every flake on the 2026-10-24 list had one of these causes. A test that
fails now and then is work, not a note: fix it, and if the cause is new,
add its rule here.

- Wait on the mechanism, never on the clock. A sleep, a wall-time draw
  ("300 ms before the look's budget ends") or a fixed bound that is nobody's
  cap is what a loaded machine misses. Poll for the state the test needs,
  drive the step through a seam the code offers (a fake clock, a hook, a
  gate), and when a bound is unavoidable make it the sum of the caps the
  code itself applies, with the test's timeout above it.
- Two timers set for one deadline fire in no set order. Seeing one fire
  (a viewer's lapse closing it) says nothing of the other (its link's
  lapse telling the host): set the deadline far off and call what the
  timers call, in the order the test needs.
- The product's bound is not the test's. A 3 s probe limit or a 10 s kill
  wait is right for the product and wrong for a test that only needs the
  thing to happen: give the test its own wait where the product's is not
  what is tested, or make the product's bound generous where it only bounds
  a hang, as the history read's 15 s does over work its rows bound, which
  the race detector makes thirty times dearer (2026-11-11, #281;
  2026-11-08: internal/api's race run reached go test's 30 m bound
  on CI; the bound became 60 m; 2026-11-19: the Mac's whole-package run
  reached 54 of its 60 minutes, so the bound is 90 m now; the package's
  length is CPU work under the race detector across its 1,365 tests, not
  waits, and CI's longest job is e2e at 49 minutes, so no row makes it
  faster). Nor is a test's bound the
  product's: a budget shortened to see one step spend it bounds every step
  under it, and a step it was not meant for (a review's claim, before the
  read a test held past 50 ms) loses it on a loaded machine; the test lets
  that pass go and takes the next (#281).
- An answer the product's bound cut off is not a yes, in the product
  either. A crew launch read a PATH lookup that ran past its 2 s wait as
  "installed" and started the lead of a crew whose other member could not
  run, on a loaded WSL box whose PATH reaches into /mnt/c
  (`TestLaunchRefusesAnAgentNotInstalled`, 2026-11-10, #281). The launch
  refuses what it could not show now, saying so; the test that needs the
  lookup's answer waits for it (`stubWait(hangWait)`), and one that holds
  the lookup at the seam proves the refusal every run.
- Order what must be ordered. Keys that must stay unconfirmed go in after
  the process is stopped (SIGSTOP), not raced against a kill. A check made
  at once after an action ("nothing served yet") holds the step the action
  woke at a gate in the fake until it has looked (the fake issuer's `hold`
  in `internal/certs`): a loaded machine lets that step finish first. A
  status that may arrive before or after an answer must give the same
  picture either way, in the product, not in the stub's ordering.
- A pid of 0 is no process; a file not yet written is not evidence. Wait for
  the pid file, the swap file, the record before judging it.
- A page not yet drawn passes every "hidden", and a key it does not yet
  listen for is lost. After a `goto`, wait for something the listener's
  own component draws (the layout's sidebar root for the layout's keys)
  before the first key, press it once, and give its effect the expect's
  bound; a second press on a clock only hides the first one's loss, and a
  toggle pressed again closes what was only slow to open.
  The two keys of a chord reach the page in one task (`pressChord` in
  `web/e2e/fixtures.ts`): two awaited presses are two round trips, and on a
  loaded machine the second lands after the chord's own wait for it has
  lapsed (the product's 800 ms, right for a person's hands), so the page
  stays where it was (`sidebar.spec.ts`, G then H on a run's page: the two
  presses of a failing run were 1.6 s apart in its trace, 2 of 4 runs
  beside other suites, 2026-11-22, #281).
- A page a goto has just loaded is still starting, and its start writes
  back what it read. A goto returns at the load, before the app's plugins
  run; the colour-mode module's start then stores the preference the page
  read as it began, over a theme a test stored before it, and a reload
  that leaves the page after that write reads the old theme (#1019).
  Store what the app keeps only once the app has mounted (`#__nuxt` holds
  its root: the plugins run before it), as `useTheme` does, and prove it
  with the reload's document held until the page it leaves has written
  (`theme.spec.ts`).
- A test's timeout bounds a hang, not its steps. A long walk whose every
  step has its own bound is spent by a loaded box with every step passing,
  whatever fixed timeout it has: each step raises the test's timeout by
  its own waits' caps as it takes them (`testInfo.setTimeout`, the
  `budget` of `palette-rows.spec.ts`), with the config's timeout above
  their sum, never a multiple of the config's.
- A load is a step of its own. A `goto` or a reload returns at the load,
  and the app then starts before its first read: seconds on a loaded
  machine (eleven at a load average above 70), past the 15 s that the
  click or the expect after it took as its own cap. A second tab's
  Approve and a window's decision card ran out before the page had drawn
  anything (`decisions.spec.ts`, `decision-page-durable.spec.ts`, #281).
  After every load, wait for the first thing the page draws that the next
  step needs, with the cap of a first draw, which only bounds a hang
  (`firstDraw` and `DRAW_MS` in `web/e2e/decisions-helpers.ts`), and raise
  the test's timeout by it; the steps after it keep their own caps.
- Import what is tested with the file, never inside a test. A module
  imported in a test's body (`await import('./useTicketPlans')` in its
  helper) counts its cold import against that test's 5 s, and a test that
  times out is not stopped: on a loaded machine the import took seconds,
  the first test timed out, and its body went on when the import came,
  made its composable on the next test's stubs and sent into the next
  test's arrays, which then saw a second request or an error not yet
  said (2026-11-11, #281). These composables read their auto-imports when
  they are called, so their static import before the stubs is safe; a
  module that reads one as it loads is imported after its stubs. A test
  that needs the module fresh (`vi.resetModules`, a new tab's page) takes
  an instance the file loaded as it was collected, one per load, each
  handed out once (`useIdentityPass.test.ts`, 2026-11-16, #281): a load
  in its body is a request to vitest's module server, which a whole run
  on a loaded machine keeps busy for seconds.
- Parallel subtests share what their process has. Go runs GOMAXPROCS of
  them at once by default, and a lock a library takes for the whole
  process makes each step of each as slow as all of theirs together:
  every store goes through one SQLite whose allocator takes one lock per
  process (`modernc.org/libc`'s malloc), so 64 of the address walk's 370
  fresh stores at once had a tenth of a core each, the process about six
  cores, and a store's open ran past the 30 s the store gives it at a load
  average of 40 (`TestNoTextKeepsAnAddressesQuery`, 2026-11-16, #281).
  Run at once what the work can use (a channel of slots taken after
  `t.Parallel` and given back by a cleanup registered first, `walkSlots`
  in `internal/dispatch`), and do once what every check reads (one export
  for all the secrets a case carries).
- What a test waits on is read off a seam the code offers, never off every
  goroutine's stack. `runtime.Stack` over all goroutines stops the world:
  13 to 50 ms alone, and seconds when sixty parallel subtests each poll it
  once a millisecond, so a wait of thirty seconds got a handful of answers
  on a loaded runner and ran out with the loop it waited for long since
  ended (a client's walk of its states on disk, in a provider's
  repository, 2026-11-19, #281: 825 s for the package, 36 s a run once
  fixed). A look over every goroutine also sees the other subtests': one
  subtest's ended loop read as running whenever another's new goroutine
  had not yet run. Count the thing where the code does it (a counter
  raised before the goroutine starts and lowered as its last act) and
  read that; keep a stack read for a test that runs alone.
- A test holds its worker while it runs. A vitest test that never awaits
  keeps its worker's event loop for its whole run, and the worker waits at
  most 60 s for the main process to take its report of the test's start:
  the answer, queued behind the test, is read after that timer has fired,
  and the run exits 1 with every test passed (`Timeout calling
  "onTaskUpdate"`). A selector test looked each of 10,000 siblings up in a
  fake document, a scan of the list each time, and held its worker 50 s
  alone and past 60 s in a whole run; fewer workers did not help, since
  one worker is enough (`select.test.ts`, 2026-11-17, #281). Keep a
  test's synchronous work to seconds: look up a sample that covers every
  case (each length of index, the ends of a budget), and give the fake a
  walk that costs what an engine's does.
- Count only what the test made. A spec that counts sessions, tiles or list
  rows sees what an earlier spec left behind and what the server's sweeps
  removed: end the strays first (`stopStrays` in `web/e2e/fixtures.ts`) and
  look for the thing by its id or name, never by a list's length. A log
  of every program the process starts counts the server's own work too:
  a git first on PATH, meant to hold the reads' git alone, held the
  history indexer's read of the run's repository, woken by the test's own
  run commit and landing after the log was in place (2026-11-24, #281).
  Bring what runs on its own to an end through its seam before the log
  begins (`gitLog` stops the server's indexer first), and prove it with
  the background's read held until the log is in place
  (`TestTheReadsLogHoldsTheReadsAlone`). The same for what a write is
  judged by: a session's copy of its history read as still due after a
  Dispatch write was made by the server's settle, woken by the write's
  commit or on its own two-second round
  (`TestASettleMakesTheDueCopyAndJudges`, 2026-12-02); the test holds the
  check's turn, in which the settle and every waiting check make their
  copies, from before the resize that makes the copy due until its read
  after the write, given back by a defer; where a waiting check must then
  make the copy itself, the test's server ticks its settles an hour apart
  (`termEnv`, `withSettleTick`: Dispatch's loop and the decisions';
  `TestAGrownHistoryIsCopiedByOneWaitingCheck`, 2026-12-04).
- What a child keeps under HOME is shared by every process of the same
  HOME. A test that gives each child its own `XDG_STATE_HOME` hides what
  the product does where it gives none: the e2e's one server HOME then
  holds one file for every spec's children (2026-10-31: Neovim's ShaDa,
  written by several as they left, unreadable, E576 on every later
  `:edit`). The product gives such a child state of its own or none
  (`-i NONE`), and a test proves it with the shared HOME, not around it.
- A listing is a moment, not a promise. A folder other processes write
  holds files they replace by renaming a `.new` over them: listed, such a
  file can be gone by its read, and the ENOENT fails a test that had no
  business opening it. Read the files the test made, by their id, or by
  their kind (a stub's `<id>.txt`, appended in place) when the id is not
  known yet.
- A frame that must be dropped, a dialog that must be drawn inside a
  budget: read the moment off a seam the code exposes (`viewerSeam`,
  `beforeEnter`) rather than guessing it from a stall or a sleep. A stall
  long enough to be sure trips the product's own timeouts (the host writer's
  15 s reset) and fails for a new reason.
- One Playwright run per worktree at a time: concurrent runs clobber
  `web/test-results` and fail each other with false timeouts. Reproduce a
  timing flake by loading the box with something else (a Go race package
  beside the spec), not with a second Playwright run.
- A transaction bound to a context that a stop cancels is refused by the
  stop, not by the store; an engine that reads every refusal as a store
  failure pauses runs that were only stopped. Check the context before
  judging the error.
- Wait for a state that holds, never one passed through. A poll for
  "attempts == 2" misses an attempt that fails in a millisecond; wait for
  the thing itself (attempt 2, running) and assert how it got there. A
  state that only flashes by in a test is often a product bug: here an
  attempt that failed at once because it was handed a commit known to be
  broken. A goroutine that has signalled its end (closed its done
  channel) has not yet returned, so a count of goroutines read once after
  a stop counts it: poll the count
  (`TestTheFixtureEndsWhatItsServersStarted`). What a page draws from
  part of what it reads is passed through too: a run's page drew a
  member's tile from its session alone and ticked the member's chip,
  then unticked it when the run's record said the member was still
  starting, and an Enter sent on the tick met a row that was off
  (`palette-rows.spec.ts`, CI, #1268). Wait for the record to hold what
  the step needs (the member running) before the page loads.
- A starting value is not a result. A threshold the starting state
  already meets (cols above 60 on a session born 80 x 24) passes before
  anything happened, and a settle that compares a read with one made a
  moment before settles at once. Wait for the step that makes the value
  (the window attached: the session counts it as a viewer) and compare
  with what the actor itself computed (the page's drawn grid), on two
  reads an interval apart. A word the frame before already showed is such
  a value: a test printed an empty prompt box, waited for a word both
  frames carry, and let one of the engine's tries go; on a loaded runner
  the session had not yet read the new frame, the try met the old box,
  and nothing started another
  (`TestAWordSentWithinTheQuietPeriodIsNeverAsked`, CI, 2026-11-29,
  #1205). Wait for what only the new frame shows (`redrawn` in
  `internal/crew`), and step the tries until the state the test needs,
  each try seen to end (`typedOnce`), never one step and a wait.
- A run's log is not its ledger, and neither is the rest of the engine's
  view. The engine makes a change (its log line, a task's state, an
  attempt's) inside the change and commits its rows and events after it,
  outside the lock: a test that saw the change in the view (a log line,
  `waitTask`, `attemptFailed`) and reads the ledger at once can read it
  before the commit. Wait on the ledger for what the ledger must hold
  (`attemptWhen`, `taskWhen`), every row and event the test then reads.
  The run's revision is the ledger's too: an outcome seen in the view
  comes with the revision before its commit, and a command sent at it
  is refused stale once the commit lands; wait for the run settled at
  its last commit before reading a revision to send
  (`TestTaskCommandsFollowALiveRun`, `settledAt`, 2026-11-25, #281).
  The session works the same way: it changes the attention
  inside its lock and records the change's entry after it (`recordOwn`),
  so a state seen showing says nothing of its entry. Wait for the entry
  before reading or counting the activity log (`logged`, `lastEntryIs`).
  A message sent from inside a step is not the step done: the session
  sends a viewer its welcome inside `AttachWith`, before the host's peer
  holds the subscription (`awaitSub` in `internal/hostagent` waits for it).
  An event the session recorded is not yet an entry its host has kept: the
  forwarder hands it to the host's sender after, so a link brought back
  "after" five events can come back before the fifth is kept. Wait for the
  host to hold it (`untilKept`) where the test means that order. A send's
  state is not its pin either: a restarted server's settlement commits a
  capture's send to Brakeman `sent` and lets its request's pin go after,
  on a goroutine of its own, and a test that read the pins as it saw
  `sent` found one still held on CI (`TestALostBrakemanSendIsSettledAtStart`,
  2026-11-19, #281). Wait for the pin itself to go.
- End what a test started before its directories go. An engine a test
  abandons (the server that ended, before a continuation) keeps reacting:
  when the fake launcher ended its processes at cleanup, it failed their
  attempts and made the next attempt's worktree in a repository
  `t.TempDir` was removing (`.git: directory not empty`, #391). The fake
  launcher ends its engine's runs, recording nothing, before the first of
  its processes (`endRuns` in `internal/crew`); anything else a test leaves
  running is ended the same way, before the cleanup that removes what it
  writes to, or before a test's own removal of a directory a server
  writes to (2026-11-08: the history's indexer, opening its index on a
  goroutine of its own, made `data/history` again during the catalog
  test's removal of the data directory, `directory not empty`, or just
  after it, so the saves meant to fail succeeded; #281). A server's stop
  ends the agent probes it started (their process groups; a helper that
  left the group is not reached) and waits for them within its bound, and
  a test server's PATH holds no real agent CLI: an identity probe of an
  agent CLI on the caller's PATH outlived its e2e server's stop and wrote
  into the HOME its test had removed (`agent-path.spec.ts`,
  `TestShutdownEndsTheProbesUnderWay`,
  `TestWaitBackgroundEndsTheProbesUnderWay`, #961). A cleanup that stops
  a server's sessions is itself what wakes an engine left running: it
  takes the session's end as a failure and starts the task's next attempt.
  Stop the test's runs in a cleanup registered after the server is made,
  so that it runs before the sessions are stopped and the folders go
  (`endRunAtCleanup` in `internal/api`'s handoff tests: every fixture
  there left its run running, and one lost the race in CI, #1012).
- Servers over one data directory hand its owner lock on: a later one
  waits for it and takes it when the first ends. End the later ones first
  (cleanups run last in, first out, so `serve` registers each one's end
  after the first's), or the later one opens the ledger as its owner while
  `t.TempDir` removes it (`data/runs: directory not empty`, #281). And a
  Close returns only once nothing it started can still write: the ledger's
  wait could try for the lock once more after Close and make `owner.lock`
  again; its tries are made under the ledger's lock now.
- What a test finds left behind has an owner: find it before judging.
  A swap file still there after `:q` named another Vim, still running,
  in the banner of the next open; it was a Neovim the page had asked for
  a tab left before the Neovim opened, which nothing closed (2026-10-31,
  #429's review). The pid in the file, the frames the page sent and the
  processes still alive say whose it is; a longer wait would only hide it.
- Check what must last again after a redraw the test causes. A check made
  only as a view first appears races the page's own redraws (a clock
  tick, a live update): the run page's graph dropped a task's needs edge
  at every redraw after its first (Vue Flow ran the editor's connection
  check on every edge it was handed, #281), and the spec that read the
  edge on arrival failed only when the page's 5 s tick came first. Switch
  a mode or toggle a setting, then check again, so a bug that only a
  redraw shows fails every run.
- Judge by the state at the moment of judging, not by what a wait last
  saw. A wait that ended on its timer, or a slow step after it, leaves a
  variable saying "still open" after the thing closed: a stopped service's
  `/proc` listing outlasted its member's shutdown on a loaded machine, and
  the output, closed during the listing, was reported held (`Killed`,
  #281). Read the channel or the file again where the answer is made, and
  let the test hold the event back past the judgement through a seam
  (`outputRead`, `settled` in `internal/proc`), so the old code fails
  every run. An answer drawn from more than one fact (a kill sent, the
  group found empty, the output open) reads them all at once, under the
  lock the events that change them take, and an event beside the wait is
  noted, under that lock, with what it did when it happened (the kill with
  whether it took a holder, `lifecycle.judge`). Read one by one, an event
  between two reads gives a picture neither order would. A goroutine's
  view of a thing is not the thing: a copier not yet at its end of file
  says nothing of who writes the pipe, so ask the kernel (the pipe's
  hang-up, `writersGone`). A fact read before a slow step (a `/proc`
  listing) is read again after it. A flake a whole
  loaded box will not show comes back when the test and a few busy loops
  share a few cores (`taskset -c 0-3`).
- Mark what you read with what you saw before reading it. A poll that
  records a file's time (a version, a cursor) after its read can record a
  change the read never saw, and no later poll sees a change: the
  certificate files' check read a certificate whose key was not yet
  written, failed, then stat'd the pair and recorded the key's time
  (#281). Take the mark first and record it only for a read that loaded;
  a test changes the thing between the read and the record through a
  seam (`afterRead` in `internal/certs`), and pokes or calls each check
  itself instead of racing a ticker.
- A test's waits fit in its timeout, and a slow step is waited on by
  what ends it. A paste the server hands Neovim frame by frame took the
  read loop 90 s at a load average of 110 though nothing used a tenth of
  that in CPU, and the test, its own waits adding up past the suite's
  120 s, ran out at whichever step was slow that day (`vim.spec.ts`,
  #281). Wait for the server to have answered the frames (a ping behind
  them, `serverCaughtUp`), never for a word to stay the same over a few
  seconds; where nothing in the product caps the step, its bound only
  bounds a hang, and `test.setTimeout` is above that bound and the rest.
- A frame a client has written is not a frame the server has read. A
  send returns once the bytes are in the client's socket; the server's
  read loop may take them much later, after what another connection sent
  meanwhile. A test that needs one connection's frames queued ahead of
  another's waits for the server's read after them (`viewerSeam.read`
  with `wsClient.sent`, `viewerReads.await`), and holds the writer that
  would drain them (`writerGate`) rather than trusting a full socket.
- A frame the session has sent is not a frame the viewer has. The session
  queues it, and the subscription's own goroutine hands it to the sink
  later: a refusal sent before `NvimInput` returned was not yet in a test's
  sink when it looked at once, and the test, finding it only beside the
  next keys' refusal, judged the wrong one (#281). Wait until the viewer has
  been handed all that was sent (`drained`) before judging what it holds,
  the absence of a frame too. And a test's sink is a viewer like any other,
  held to the session's queue bound: read the frames it has not read yet,
  outside its lock. A test that read every frame again each round under
  that lock held it for 11 s on a loaded machine, and the session dropped
  the sink as a slow consumer, its editor with it ("file access denied").
  A real socket hides a viewer that reads nothing, on Linux alone: its
  loopback holds megabytes, a Mac's far less. A test that sent 600 of the
  largest transcript entries to a viewer it was not reading passed on
  Linux every run and was dropped as a slow consumer on the Mac
  (`TestTranscriptGetInFlight`, 2026-11-25): a viewer a test does not
  read leaves before the burst, or reads through it.
- A request heard is not a request answered. The phone shell's live test
  of its request gate noted each document the web view asked for as it
  was asked, then called the gate and noted the answer; its wait ended on
  the requests noted and it read the answers at once. On CI the object's
  was asked 6 ms before the judgement, on another of the web view's
  threads, and its answer was not yet noted (`expected:<403> but
  was:<null>`,
  `theRequestGateRefusesTheDocumentsThePlatformRequestsForAFrameAndAnObject`,
  2026-11-24, #281). Wait for the note the judgement reads, for each
  request the test saw asked, and hold those notes back in the test until
  the judgement waits for them (`recording`), so a judgement that reads
  at once fails every run.
- A call's answer is not the call's work done. A line withdrawn by its
  sender while the program was still taking its text is answered at once,
  and finished on a goroutine of its own as the text lands, which then
  sets the hold (the session's turn kept meanwhile): a test that read
  `TurnHeld` as `Submit` returned found none on a loaded machine
  (`TestAPersonsKeysBeforeTheEnterHoldNothing`, 2026-11-24, #281). Wait
  for what the work shows (the hold's attention), and hold the program's
  write at a seam (`onBytes` in the fake program) so that the early read
  fails every run. A gesture's return is not its paste typed either: a
  paste reads the clipboard first, which answers later, and an Enter
  pressed 10 ms after a right-click reached the shell before the pasted
  line, which then sat at the prompt and never ran
  (`clipboard.spec.ts`, CI, #1270). Wait for the page to have sent the
  pasted text (the frames it sends, `framesent`), then press Enter.
- Keep what decides ahead of what is shown, and wait on what decides.
  The output pump sent each chunk to the viewers before it fed the screen
  a key is routed by (`startupMayShow`): a viewer that answered the
  dialog at once (a routed answer, a crew's client) met a screen without
  it, and its Enter went to the text. A test that saw the dialog in the
  watcher's tail, fed just before that screen, and typed found the same
  gap. Feed the state that routes a viewer's answer before the viewer has
  the output, prove it with a stall after the send (`afterBroadcast`),
  and when one state is kept twice, wait on the copy the code decides by.
  A viewer's `ready` is shown too: it went out before the hub held the
  viewer, and a run's roster built in between left out a person who had
  it (2026-11-08, #281). Keep the entry before `ready` (`Hub.enter`), and
  wait for the roster that names everyone, not the first one sent.
- A control that only hurries what the page does by itself races it.
  Read it again beside a read the page asks again on its own (a failed
  re-read, retried with backoff) can vanish before the click lands, and
  the click then waits for a button that never comes back
  (`dispatch-plan.spec.ts`, #467). Press it until the state it leads to
  is shown (`readAgain`), never once and blind.
- A menu that has closed is not gone. A select menu's content stays
  mounted through its closing animation and keeps the focus in its
  search field: text filled into the next field in that window lands in
  the menu's search and opens it again, and the field stays empty
  (`dispatch-plan.spec.ts`, #467); a select with no search hands the
  focus back to its trigger as it goes, and a key pressed then opens it
  again (`pickOption`, `manifest-editor.spec.ts`), and a row's menu gone
  during a dialog's save hands its trigger the Escape (`holdMenuExit`,
  #281). After picking an
  option, wait for the listbox to be gone (`toHaveCount(0)`) before
  typing, and assert the field holds what was typed (`toHaveValue`)
  before submitting.
- What a process printed is not kept for a reader however late it comes.
  On macOS the last close of a terminal's slave side waits about 0.6 s for
  the master to read what is queued, then discards it: a child that printed
  and exited at once, read by a test that a loaded machine held back that
  long, gave an empty read and an end of file (`PWD []`, #281). The product
  keeps the terminal open itself until the process is reaped (`keepsTTY`
  in `internal/pty`), so the exit waits for its reader. A test of what a
  short-lived child printed proves it by holding its reader back past the
  system's own bound once the child is exiting (`exiting`, `pastDrain`),
  and runs a program directly, not under bash, whose exit on macOS waits
  for its reader whatever the parent holds and so hides the loss.
- A terminal's bytes are the kernel's, not the program's. The tty
  translates a newline to CR LF, and macOS's writes the CR again when its
  output queue fills between the two: a reader slower than the writer
  gets `30000\r\r\n` for seq's `30000\n` (62 in 30,000 lines on the Mac
  with a reader pausing 0.5 ms per 256 bytes, every line there; none on
  Linux, none for a reader that keeps up), and a check for the exact
  `\n30000\r\n` failed whenever one landed on the line it looked for
  (`expectTheEnd`, #281). Compare what the program printed with the
  carriage returns taken out (`printed` and `printedUntil` in
  `internal/api`, `lines` in `ext/local`), and keep exact bytes for tests
  of the bytes themselves.
- A port picked is not a port held, and a number free for one protocol
  is not free for the other. The Pebble tier's fake DNS took a UDP port
  from the kernel and asked for the same number over TCP, which a TCP
  socket already held: a connection an earlier test left in TIME_WAIT, a
  client's outbound port. Linux refuses a listener there, SO_REUSEADDR or
  not (0.8 % of picks on a busy machine, 4 % with a thousand loopback
  clients; "bind: address already in use", #281). Bind what you need and
  hand over the bound socket; where two binds must share a number, bind
  both before using either and pick again when the second is refused
  (`dnsPair` in `internal/certs`); where a program takes only an address,
  hold the port until it starts and start again on a loss
  (`pebblePorts`).
- A read the page keeps one of in flight is bounded, or one request that
  never answers holds every later read behind it. A spec that cut the
  events stream with a route and removed it left one inbox read on the
  page unanswered (the page's last route gone while the request was held
  in it), and the live inbox, its next reads queued behind that one, never
  showed what the stream's return brought (`decision-page.spec.ts`, CI on
  #684). The inbox gives up on a read past `INBOX_READ_WAIT_MS`, and the
  spec keeps a route on the page across the step it judges.
- A test's git repository does no maintenance of its own. Apple Git's
  `git commit` (2.54 on the Mac) starts a detached `git maintenance run
  --auto` that packs the loose objects and deletes them under the test's
  reads (go-git lists a repository's packs once per opening: `object not
  found`) and is still writing when `t.TempDir` removes the directory
  (`directory not empty`); Linux's git did neither, so the test passed
  there 30 of 30 and failed on the Mac 10 of 10 (#711). A test repository
  sets `maintenance.auto=false` and `gc.auto=0` (`scratch` in
  `internal/gitrepo`), as `internal/gitcli` does for every git Conductor
  runs; and a server read that meets a repack opens the repository again
  and reads once more (`read` in `internal/gitrepo`), since a run's
  repository is repacked by the agent's own git.
- A reply is judged by what its request carried, not by the moment it
  lands. A page opened with a wrong token sends every read with it; the
  gate opened on the first refusal and closed on the right token's save,
  and a refusal of the wrong one still on its way opened it again over
  the right one, on a loaded box only (`brakeman-act.spec.ts`, #281). The
  token a request was sent with goes with its refusal
  (`useWorkbenchToken().refused`), and a test holds one such reply with
  `page.route` until after the change, so the old code fails every run.
- A test's knob is a field of the thing it configures, never a package
  variable a running goroutine reads. A test that lowered the journal's
  bound of records kept, a package variable, after its journal had opened
  wrote it while the journal's writer, in a pass of its own, read it; and
  the cleanup that put it back ran before the journal's Close, registered
  ahead of it (`TestARemovalTellsRemoved`, a DATA RACE, #281). Set the
  knob as the thing starts (an option it reads at its start,
  `Options.maxRecords`), and where a test must change it on the way,
  change it under the lock its readers hold (`setMaxRecords`).
- A check's own setup is part of the check. A file it fetches is cached
  and its download retried, so a mirror's bad half hour fails nothing but
  itself: GitHub's release downloads answered 504 for thirty minutes and
  one try of Neovim's tarball and Electron's binary failed four jobs of an
  hour-long run, twice (2026-11-08, #281; `docs/checks.md` says how).
  A runner's package mirror list is fetched from too: when its first name
  stopped resolving, apt waited on it for every package until the install
  failed, so the job takes out a mirror whose name does not resolve and
  retries the install (2026-11-11, #281).
- A port probed free is not a port owned, and a health answer at it is
  not the child's: readiness is the answer the child alone can give, its
  own token accepted. Every worktree's e2e suite on a machine picks from
  the same hundred ports, and a server another run started there between
  the probe and the bind answered `/api/health` for a child that never got
  the port; the spec's first authenticated request met that stranger's
  token, a 401 (`switchyard.spec.ts`, 2026-11-08, #281). `startServer`
  asks `/api/whoami` with the child's token, and a refusal moves it to
  another port (`server-port.spec.ts` hands it a held one).
- A spec's setup owns what it starts and reads only what its own start
  wrote. A `beforeAll` that writes to fixed names under the suite's root
  meets, on a repeat (`--repeat-each`), the last start's log, repository
  and transcripts: `switchyard.spec.ts` took the first share link of a log
  every start appended to and talked to the ended switchyard's port, so the
  spec could not repeat and no flake in it could be proved fixed
  (2026-11-08, #281). Give each start a folder of its own and reset in it
  every module variable a test reads.
- A fault a test injects once goes to whoever comes first. A store seam
  that failed "the first read" of a pending review meant the request's
  read after its commit, but the history's indexer, woken by the same
  commit, read the ticket's reviews too and on a loaded machine took the
  failure first; the request then read the review, sent its command, and
  the try was applied where the test wanted it refused
  (`TestACommittedReviewWhoseReadFailedIsSettled`, 2026-11-10, #281).
  Fail every reader for the window the test means (from the commit until
  the request has answered), and prove the read the test cares about
  failed from what it answered (the receipt alone), never from a one-shot
  flag having been spent.
- A call that moves the page is started, not awaited for its answer,
  and a read made after such a call takes a rejection in the words
  "Execution context was destroyed" as "not yet". Seen: in two CI runs
  (`update.spec.ts`, 2026-11-08 and 2026-11-10, #281) the evaluate that
  awaited the stubbed app's invite for its `true`, across the route to
  the join page the invite makes, was rejected in those words, though
  the traces show no document fetched and the join page drawn after.
  It was not reproduced: 74 runs here, loaded too, never saw it, so its
  cause is not known; Playwright gives those words to more than a page
  load. The rule makes the specs not depend on it. Start
  such a call without awaiting it and let the page keep its answer
  (`startCall` in `web/e2e/fixtures.ts`), wait for what the call does
  (the address, what the next page draws), and make every read of the
  page after it in an `expect.poll` through `notYet`, which reads again
  on those words until the poll's bound and fails at once on any other
  rejection: the poll alone fails at the first rejection its read meets
  (`not-yet.spec.ts` cuts a read with a load to show both).
- A fake answers only what it was told to. A handler that returns
  having written nothing has net/http send a 200 with no body, and a
  request the fake held is answered so once its client leaves: a TLS
  client leaves in two steps, its close_notify and then its socket, and a
  reply written between them is a response the client's transport hands
  back though its own cancel came first. The adapter then read "200: an
  answer Conductor cannot read" for a write its deadline had ended
  (`TestWriteTable`, 2026-11-12, #281). A held request whose client left
  aborts the connection (`panic(http.ErrAbortHandler)` in `githubtest`),
  proved with the client's close_notify sent and its socket left open to
  read (`CloseWrite`).
- Switching a page's interception on or off (its first route added, its
  last removed) while the page has requests on their way can leave one
  unanswered. Seen with Playwright 1.44: the launch sheet's capacity
  GET, asked as `page.unroute` ended, was never answered until the
  store's 30 s deadline aborted it, and the line stayed `never_read`
  (`capacity-crew.spec.ts`, #281). A spec that routes the page while
  it works keeps a route set before the page loads (its `beforeEach`,
  or `dayPage`'s), and puts its own on top of it. Make it one that no
  request matches (`standingRoute` in `web/e2e/fixtures.ts`): it keeps
  interception on all the same, and a route that takes every request
  to let it through hands each one to the test and back, which sends a
  file the page uploads without its bytes (`dispatch.spec.ts`). From
  Playwright 1.65 the removal of a page's last route also lets go every
  request that page's routes hold, and the test's own continue of one
  is then refused ("Route is already handled!", `trial-form.spec.ts`,
  #1268): a spec that holds a request in a page route and lets it go
  after removing the route keeps a standing route on the page too.
- A measure a few pixels from its threshold is a coin another change
  tosses. A session's longest name was 17 px wider than its room in the
  header at 1440: "cut with an ellipsis" passed on one branch and failed
  on the next, which had one control fewer in that header
  (`session-page.spec.ts`, the sweep of 2026-11-17). Assert a cut, a wrap
  or a fit only where the layout gives the margin (a phone, a narrow
  window: some 880 px of text in 150 to 300), and where the thing is
  near its room assert what holds either way (its full text reachable,
  its room kept, nothing over it). Read the two numbers once before
  trusting a comparison of them.
- Measure a thing at rest. A box, a colour or a place read while an
  opening animation or a transition still runs is a state passed through:
  a panel measured 47 ms into its 100 ms opening "moved under the pointer"
  by two pixels, a popover's paragraph ran out of its box, a button's fill
  was a shade between two (`question.spec.ts`, `empty-pages.spec.ts`,
  `session-page.spec.ts`, #956). A loaded machine reads later and passes;
  CI reads sooner and fails. Wait for the element's own animations to have
  ended (`rowAnswer` in `web/e2e/fixtures.ts` hands a panel over only
  then), never for a time. A fix to one measure of a thing covers every
  measure of it: the wait went into the phone's steps of
  `session-page.spec.ts` and not into the same popover's measure at 1440,
  which then failed in CI. Where a step measures a thing that opens, run
  the page's animations slowly while it does (`Animation.setPlaybackRate`
  over a CDP session), so that a measure taken too soon fails every run
  and not only on a quick machine.
- A point measured once is pressed by every try after it. A view that shows
  another window's grid moves more than once as it opens: it tries fonts
  for the grid, drawing each (`TerminalView`'s scale mode), so its screen's
  box changes over several frames after its transport has opened. A spec
  read a guest's screen box once, at the view's first font change, and
  double-clicked that point for the fifteen seconds of its poll: a row low
  in the settled view for every try, and what it copied was the shell's
  prompt (`clipboard.spec.ts`, CI, 2026-12-02, #281). Only a read at the
  first change fails; one at a later change lies outside the settled screen
  and is taken for its first row, which is why a quick machine never showed
  it. A try measures what it presses, at rest, and lets the page say
  whether it drew meanwhile (`cellAtRest` in `web/e2e/terminal-cell.ts`:
  the box the same on two reads, and the page's counts of its font changes
  and its fits the same before and after). Prove it with the old measure's
  one read taken in the page at the first change (a MutationObserver on
  `data-scale-changes`): it fails every run with CI's own message.
- A click on a thing that moves is retried with the thing scrolled to an
  edge. Playwright's click waits for its target to stand still, and its
  first retry scrolls the target to the bottom of its scroller
  (`scrollIntoView({block: 'end'})`), the next ones to the centre and the
  top. A spec scrolled a chat to its end and pressed Deny at once, while
  what its own scroll set off (the input's end seen: Allow once enabled,
  its line gone) still moved the button; the retry took the chat off its
  end, and the follow the spec judged was that of a person who had
  scrolled away (`chat-permission.spec.ts`, CI on main, #1144). Wait for
  what a step sets off to have happened, set the place again, check the
  target is whole in view before pressing it, and read the place again
  after the press.
- Close what a spec opened before its server stops. Pages left open go on
  calling whatever server next takes that port, with a token it refuses,
  and spend its limit of refused requests for their address: a join in
  another spec was answered 429 (`counts.spec.ts` left eight windows open;
  `decision-page.spec.ts` ran out of its time, #956).
- Point at the thing itself, in view. A place assumed to hold a thing holds
  whatever the layout put there: on a builder's machine a page's tile, a
  link too, so the check passed by luck; on CI a spot scrolled out of the
  sidebar that nobody could see (`sidebar.spec.ts`, Shared with you,
  #956). Scroll the thing into view and require the thing, by its own
  mark. The same for "the first row": a list's first row is whatever the
  day put first (`tabs.spec.ts` right-clicked an item that has no menu).
- A spec that needs a size gets it from what the page reports. A terminal
  "narrower than 80 columns" by a window's width held until a layout gave
  the terminal more room (`mcp-allow.spec.ts`, `answered.spec.ts`, #956;
  two fixes of it guessed at a cause from a builder's machine, and CI's
  own trace named the real one: read the trace first). Set the state a person
  can have (a saved width, an open panel), wait for the page's own measure
  (`terminalColumns` in `web/e2e/terminal-width.ts`), and choose by it.
  The measure is the one made after the step: a grid read at once after
  the inspector opened was the grid drawn before it, already the
  session's, so the wait passed at once and judged 109 columns, cells as
  wide on CI as on the builder's (8 px). Wait for the fit pass the step
  brings (`narrowedBy`, data-fit-passes).
- A redraw a test waits out is a redraw a person meets. A row's More menu
  closed when its row moved between the sidebar's sections, an agent's
  turn ending; a wait for the row's last state passed on a builder's
  machine and failed on CI, where the turn ended, began and ended again
  as the menu opened (`clone-session.spec.ts`, #929). What a person holds
  open lives where the redraw does not destroy it (`useRowMenu`), proved
  by a move the test causes while it is open (`sidebar-row-menu.spec.ts`).
- A stub's ids are its own. A fake that names a thing with an id the
  server also mints (`dr-1`) is taken for the server's once an earlier
  spec in the same worker has made that one: a run's header counted one
  item where its stub held two, in the dark theme only, because the light
  case ran in a fresh worker (`run-header.spec.ts`, #956). Give a stub's
  things ids no test server reaches (`LEDGER_HOLD` in
  `web/e2e/run-fixtures.ts`).
- Each builder's own specs passing is not the suite passing. When several
  rows land on one branch, a spec of one meets the change of another, and
  only the whole run shows it (#956: about twenty such failures over six
  CI runs; most were a spec out of date with another row's intended
  change, and at least one was a real defect of a page: a run's header on
  a low window). Push for a whole run early and often, one at a time, and
  let no push cancel the run before it.
- A port a test freed is not a closed port. A listener closed so that a
  dial of its address is refused gives the port back to the kernel, which
  hands it to the next listener on the machine: now and then that was
  another test's server, and it answered the dial ("the switchyard refused
  it (400)" where the connection was to be refused,
  `TestAFailedDialNamesItsHostAlone`, #281). Keep the listener for the
  test's length, accepting nothing, so that the port stays the test's, and
  let the dial fail through the seam the test gives its transport (its
  dial function), with the error the kernel gives a port nobody listens
  on.
- A burst a test makes meets the page's answer to each change. A ticket
  page read the whole ticket again at once for every event naming it:
  fifty comments in a row were some fifty reads on their way together,
  each answer applied and drawn in turn, and the last comment showed
  seconds after the last answer came, past the expect's bound on a loaded
  box (`dispatch.spec.ts`, #281). Count the page's requests before
  doubting the bound; the page bounds its own (`DISPATCH_READS_IN_FLIGHT`).
- Judge a thing by when it was made, never by when a queue hands it on.
  The host told an entry late only when it was already kept as the link
  came back: one recorded while away and still in the forwarder's queue
  went out live and paged a webhook (`latepage_test.go`, #281). Stamp what
  decides where the thing is made (`madeOn`), and hold the queue in the
  test (`holdForwarding`) so the old code fails every run.
- A measure reads the box the browser drew, not the one the layout
  meant. A container queries' root centred at a half pixel, or columns
  of fractional shares, draw their contents half a pixel off, and
  `uncut` then reads words as out of their boxes on one width and not
  the next (Brakeman's page, #993). Put the root at a whole pixel (the
  body's full width, the page centred inside it) and give columns fixed
  bases, so every width draws on whole pixels.
- A call that dispatches after its commit waits for the run's transaction
  lock, which a commit held at a gate keeps. `CancelTask`, like any command,
  commits and then dispatches (`afterTransact`, `pumpLocked`); the commit
  can set a second transaction going on a goroutine of its own (a tree's
  end), and a test that holds THAT commit at a gate and calls the command on
  its own goroutine opens the gate only after a call that waits for the
  gate: on a loaded runner the held commit takes the lock first and both
  wait for good (`TestAPortIsLetGoOnlyOnceItsTreesEndIsCommitted` hung 53
  minutes in CI, #1008). A test that holds a commit the call itself sets
  going makes the call on a goroutine of its own, and opens the gate before
  it waits for the call to return; a seam between the commit and the
  dispatch (`beforeCancelPump`) makes the old order fail every run.
- A device that has just started is still being set up, and the system
  starts an app's activities again under a test. CI's emulator runs the
  phone shell's boot check seconds after its boot, while its services
  still configure it (default roles granted, overlays applied): a change
  to what an app is built from makes Android start every activity of the
  app again, whatever `configChanges` its manifest declares, and the page
  the check was reading is gone with its web view ("the page the probes
  ran in is gone", a new one loading at the bundle's root:
  `ShellBootsUnderItsPolicyTest`, three runs of one pull request in a row
  on 2026-11-25 and once before; the same bundle then passed nine rounds,
  #1110). A diagnostic put into the page, and then into the test, only
  met a device that happened not to do it. The device's whole log, kept
  for each round, names the activity paused, stopped, destroyed and made
  again; a page's console cannot: read the device's log for the
  activity's life before the page's. A check that holds an activity over
  many steps starts its steps over, on a start of the app of its own,
  when the system has made the activity again under them
  (`onAFreshStart`), a bounded number of times, saying so; a step that
  fails on the activity it began on fails; and a test makes the activity
  again itself, where the device did, so that the path runs every time
  (`theBootCheckStartsOverOnAnActivityTheSystemMadeAgain`). What the
  steps counted on the activity they lost stays with it: a request the
  lost page had on its way (a service worker's) is counted by whichever
  gate is in place when it lands.
- A thing retired the moment it ends still owes its viewers the end's
  frames. A session leaves the registry minutes after its end, so its
  retire, which writes nothing more to anyone, finds nothing owed; an
  agent's side shell was retired within milliseconds of its exit, and on a
  loaded runner the status its end had queued was still on the viewer's
  own goroutine and was dropped: the socket got its 4410 with no status
  before it (`TestASideShellsExitIsToldAndItStartsAgain`, CI, #281). Close
  the viewers as at a session's end first (`CloseAllBy` with
  `ErrSessionEnded`: each is written what is still queued for it), bounded,
  then retire (`letShellViewersGo`); prove it with the viewer's writer held
  from before the end until its subscription is closed
  (`TestASideShellsEndHandsItsViewerTheStatusBeforeTheClose`), which drops
  the status every run in the old order.
- A pointer is placed by the terminal's own arithmetic, not by the box the
  browser drew. xterm.js 6.0.0 takes a pointer's cell from its offset in
  the screen's box and the cell's untransformed width, so in a view drawn
  with a CSS transform (a scaled view shrunk to fit) a drag ends a cell
  short of where a spec measured it. A guest's Shift+drag copied
  `select-me-4` for `select-me-42` in two of a pull request's three CI
  runs, with nothing changing between the measure and the drag: the
  scaled view's font search went back and forth between a size that fit
  and the next one up and stopped on the larger, drawn shrunk
  (`mouse.spec.ts`, 2026-12-02, #1228; both traces held the same boxes:
  read the trace's numbers before blaming a wait). The product settles on
  the largest font whose grid fits, drawn unshrunk (`nextScaledFont`), and
  a spec that points at a cell first asserts the view has no transform.
- A paste is not typed when the click that asks for it returns. The page
  awaits the clipboard's text, and a key pressed next can reach the
  program before the paste does: an Enter after a right-click's paste ran
  an empty line and the pasted text joined the next one (`mouse.spec.ts`,
  7 of 20 whole-file runs, 2026-12-02, #1228). Wait until the page has
  typed the paste (a count of the page's clipboard reads, raised after
  the read's own continuation, `pastesSeen`), then press; and hold the
  read back in the test to see the old order fail every run.
- A value a test calls impossible is built, never drawn and changed. A
  refusal test took "an id no editor could have" from a random id put in
  capitals: an id of sixteen hex digits is its own capitals when it drew
  digits alone, about once in 1,850 runs, and the refusal that must name
  no editor named one (`TestARefusedInputNamesItsEditorAndItsKeys`, CI,
  2026-12-02; its line of 2026-11-06 in #281 had guessed load). Write the
  impossible value so that it is impossible whatever was drawn (a
  letter no id holds), and run the case on the unlucky draw too (an id of
  digits alone), so the old code fails every run and not once in a
  thousand.
- A size the test never changes is a size the page changes on its own.
  The page opens a panel under a session's terminal when the agent's
  startup question is asked, and the terminal is shorter from then: on a
  machine where the question is asked only after the page has drawn, that
  resize falls at the answer, and a session judged an answered question
  gone only on a screen at least its own size, so the question asked on
  for good and the session never opened its chat (`chat-open.spec.ts`,
  the tool servers' question answered with Enter, CI, 2026-12-07, #1252).
  A check that compares the screen's size with an earlier one gets a test
  of its own that resizes at that step (`setViewportSize` at the answer,
  `Resize` in the Go test), so that it fails every run, not only where
  the panel lands late.
- Prove a flake fix the way it failed: `go test -race -count=30` (on the
  Mac too when it flaked there), `npx playwright test <spec> --repeat-each
  10`, and once more under load.
