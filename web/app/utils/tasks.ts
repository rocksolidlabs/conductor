import type { LineAnswer, ResultTest, RunAttempt, RunInfo, RunStep, RunTask } from '~/composables/useSessions'
import { relativeTime, shortCwd } from './sessions'
import { timeLimitPassed } from './runOrigin'

// A managed run's tasks on the run page (#334, row 7): the counts its
// header says, a task's state in words, which actions apply to it, and the
// commands a person sends with receipts (docs/protocol.md, "Commands with
// receipts"): the browser mints the id, retries a lost reply once with the
// same id, and reads a refusal from the receipt it got. Dispatch's
// operations (useDispatchOps.ts) are sent the same way, with their own body.

/** A command's receipt as the server answers it. */
export interface Receipt {
  commandId: string
  intent: string
  revision: number
  repeat?: boolean
  status: 'done' | 'failed'
  error?: string
  refusal?: string
  /** The task the command changed, as the receipt keeps it; the run has the rest. */
  task?: ReceiptTask
  paused?: boolean
}

/** A task as a receipt keeps it: what the command did to it. */
export interface ReceiptTask {
  id: string
  state: string
  reason?: string
  attempts: number
  result?: { attempt: number, commit?: string }
}

/** The body every command takes. */
export interface CommandBody {
  commandId: string
  expectedRevision?: number
}

/** A command's body with a minted id and, when one is given (above 0), the revision it expects. */
export function commandBody(expectedRevision?: number, commandId = mintCommandId()): CommandBody {
  const body: CommandBody = { commandId }
  if (expectedRevision) body.expectedRevision = expectedRevision
  return body
}

/** What a refusal's receipt carries, whatever it answers (a task command's, a Dispatch operation's): the rule's words. */
export interface RefusalReceipt {
  error?: string
  refusal?: string
}

export type TaskCommand = 'cancel' | 'retry' | 'accept'

export interface TaskCounts {
  total: number
  done: number
  failed: number
  cancelled: number
  running: number
  checking: number
  waiting: number
}

/** How many tasks are in each state: done (succeeded), failed, cancelled, running, checking (verifying), waiting (blocked or ready). */
export function taskCounts(tasks: readonly RunTask[] | undefined): TaskCounts {
  const c: TaskCounts = { total: 0, done: 0, failed: 0, cancelled: 0, running: 0, checking: 0, waiting: 0 }
  for (const t of tasks ?? []) {
    c.total++
    switch (t.state) {
      case 'succeeded':
        c.done++
        break
      case 'failed':
        c.failed++
        break
      case 'cancelled':
        c.cancelled++
        break
      case 'running':
        c.running++
        break
      case 'verifying':
        c.checking++
        break
      default:
        c.waiting++
    }
  }
  return c
}

export type BadgeColor = 'success' | 'warning' | 'error' | 'neutral' | 'info'

/** A header badge: its words, its colour, and the longer words its title carries (a pause's why). */
export interface TaskBadge {
  label: string
  color: BadgeColor
  title?: string
}

/**
 * The header's badges for a managed run: `3/7 tasks`, then what is wrong or moving (`1 failed`, `2 running`, `1 checking`), `paused`
 * (titled with why the run paused itself, when it did) and `cleaning up` while trees are being ended (EN1: their services stopped, their
 * cleanup steps run). `decisions` are the run's open decision records as the app's store read them (useDecisions): counted with the
 * tasks' open holds, so a plan's gate that holds no task (`before: []`) is counted too (Codex's round 3 on #719). The colours are the
 * status language's (utils/status.ts): neutral but for what waits on a person (amber) and what failed (red); green is a live agent's.
 */
export function taskBadges(run: Pick<RunInfo, 'tasks' | 'paused' | 'outcome' | 'pausedWhy' | 'cleaning'>, decisions: readonly string[] = []): TaskBadge[] {
  const c = taskCounts(run.tasks)
  const out: TaskBadge[] = [{ label: `${c.done}/${c.total} tasks`, color: 'neutral' }]
  if (c.failed) out.push({ label: `${c.failed} failed`, color: 'error' })
  if (c.cancelled) out.push({ label: `${c.cancelled} cancelled`, color: 'neutral' })
  if (c.running) out.push({ label: `${c.running} running`, color: 'neutral' })
  if (c.checking) out.push({ label: `${c.checking} checking`, color: 'neutral' })
  const open = openDecisions(run.tasks, decisions)
  if (open) out.push({ label: `${open} ${open === 1 ? 'decision' : 'decisions'} open`, color: 'warning', title: 'Decisions wait for the operator: Answer on a held task, Needs you or the palette opens the card' })
  if (run.paused) out.push(run.pausedWhy ? { label: 'paused', color: 'warning', title: `Paused: ${run.pausedWhy}` } : { label: 'paused', color: 'warning', title: 'Paused by a person' })
  if ((run.cleaning ?? 0) > 0) out.push({ label: 'cleaning up', color: 'neutral', title: `${run.cleaning} ${run.cleaning === 1 ? 'tree is' : 'trees are'} being ended: services stopped, cleanup steps run` })
  return out
}

export type Tone = 'warning' | 'error' | 'muted' | 'default' | 'success'

/**
 * What of its run a task's words read: stopped, paused and why, the run's state (interrupted: what its continuation takes up), and the
 * run that continued it.
 */
export type TaskRun = Pick<RunInfo, 'stoppedAt' | 'paused' | 'resumedBy' | 'waits'> & { state?: string; pausedWhy?: string; outcome?: RunInfo['outcome'] }

/** Why a run that has not begun waits (RunInfo.waits): "waits for room on this machine: 9.9 GB of disk free, less than 10 GB". */
export const roomWaitWords = (low: string) => `waits for room on this machine: ${low}`

/** The status word of a task that will never run (neverRuns), where the Tasks view, the palette and the sidebar say a task's state. */
export const NEVER_RUNS_WORDS = 'will not run'

/**
 * Whether a task will never run: the server says it is blocked for good (`blockedForGood`: a task it needs failed, was cancelled or is
 * itself blocked for good), or its run has ended (`outcome`) with it never started (blocked or ready). It decides the words alone (taskWords,
 * taskStatus): what is offered is still what the server names on the task (taskActions), Cancel among them, which the engine takes.
 */
export function neverRuns(t: Pick<RunTask, 'state'> & Partial<Pick<RunTask, 'blockedForGood'>>, run: { outcome?: RunInfo['outcome'] } | undefined): boolean {
  if (t.state === 'blocked' && t.blockedForGood) return true
  return !!run?.outcome && (t.state === 'blocked' || t.state === 'ready')
}

/** What a task has in the line for heavy work (RunAttempt's turn): "waits in line: npm test", "runs npm test"; '' for nothing. */
function turnWords(t: Partial<Pick<RunTask, 'attempt'>>): string {
  const turn = t.attempt?.turn
  return !turn ? '' : turn.waits ? `waits in line: ${turn.what}` : `runs ${turn.what}`
}

/**
 * Whether the task is a check that waits for a person's answer: it asked for changes again after the fix (crew.TaskState.Asks). Its
 * commands are answers then, in their own words and asked once: once more (retry), or the work as it is (accept).
 */
export function checkAsks(t: Pick<RunTask, 'state'> & Partial<Pick<RunTask, 'kind' | 'result'>>): boolean {
  return t.kind === 'review' && t.state === 'failed' && !!t.result
}

/** What a task's Retry and its Accept say on their buttons: a check's answers (checkAsks), and those of a task out of attempts. */
export const COMMAND_WORDS = { asks: { retry: 'Once more', accept: 'Take it as it is' }, out: { retry: 'Retry', accept: 'Accept anyway…' } } as const

export function commandWords(t: Parameters<typeof checkAsks>[0]): { retry: string; accept: string } {
  return COMMAND_WORDS[checkAsks(t) ? 'asks' : 'out']
}

/**
 * A task's state in words: what it waits for, which attempt runs, how it ended; on an interrupted run, what its continuation takes up;
 * on a run continued, a task it did not end is the continuation's. `attempt: false` leaves the attempt out of a live attempt's words
 * ("running", "waits for decision dr-7", "checking the result"): the task table says the attempt in a column of its own (taskRow).
 * `asks`: its agent's question stands, which is what it waits for (taskStatus's needs).
 */
export function taskWords(t: RunTask, run: TaskRun, o: { attempt?: boolean; asks?: boolean } = {}): { text: string; tone: Tone } {
  const n = t.attempt?.n ?? t.attempts
  const live = (words: string, sep = ' ') => (o.attempt === false ? words : `attempt ${n}${sep}${words}`)
  if (run.resumedBy && t.state !== 'succeeded' && t.state !== 'cancelled') return { text: 'taken up by its continuation', tone: 'muted' }
  // A task that will never run says so, never that it waits: with the engine's reason, or, in a run that ended, that it ended first.
  if (neverRuns(t, run)) return { text: `${NEVER_RUNS_WORDS}: ${t.reason || holdsWords(t) || 'the run ended before it started'}`, tone: 'muted' }
  switch (t.state) {
    case 'blocked':
      return { text: t.reason || holdsWords(t) || (t.needs?.length ? `needs ${t.needs.join(', ')}` : 'waiting'), tone: t.reason?.includes('will not') ? 'error' : 'muted' }
    case 'ready': {
      // Held by a decision (a gate's, Program item DR1): it starts once the operator's answer is applied, never before.
      if (openHolds(t).length) return { text: run.state === 'interrupted' ? `${holdsWords(t)}; taken up when the run is continued` : holdsWords(t), tone: 'warning' }
      const why = t.reason && t.reason !== t.waits ? `${t.reason}; ` : ''
      if (run.waits && !run.stoppedAt && !run.paused) return { text: roomWaitWords(run.waits), tone: 'default' }
      if (run.state === 'interrupted') return { text: `${why}taken up when the run is continued`, tone: 'warning' }
      if (run.stoppedAt) return { text: `${why}ready, the run is stopped`, tone: 'muted' }
      // The run paused itself over this task's own reason (a project manifest's step that failed in a tree the agent had not
      // touched, EN1: failUnusable gives the task and the pause the same words): the pause is the news, the reason why. A reason
      // that is not the pause's (one kept from an attempt the server's end interrupted, or this task's failure while another's
      // paused the run) is not presented as its cause: it reads as before, the pause after it.
      if (run.paused && run.pausedWhy && t.reason && t.reason === run.pausedWhy) return { text: `ready, the dispatch is paused: ${t.reason}`, tone: 'warning' }
      if (run.paused) return { text: `${why}ready, scheduling is paused`, tone: 'warning' }
      return { text: `${why}${t.waits || 'ready to start'}`, tone: 'default' }
    }
    case 'running':
      // Its attempt asked a durable decision and waits for it (Program item DR1): what it waits for, which Answer opens.
      if (openHolds(t).length) return { text: live(holdsWords(t)), tone: 'warning' }
      if (t.blocker) return { text: live(`blocked by ${t.blocker.by}: ${t.blocker.reason}`), tone: 'warning' }
      if (t.waits && !o.asks) return { text: live(t.waits, ': '), tone: 'warning' }
      return { text: live(turnWords(t) || 'running'), tone: 'default' }
    case 'verifying':
      // A check that gave its answer waits for the tests beside it.
      if (t.waits) return { text: live(t.waits), tone: 'default' }
      return { text: live(['checking the result', turnWords(t)].filter((w) => w).join(', '), ': '), tone: 'default' }
    case 'succeeded': {
      const r = t.result
      if (!r) return { text: 'succeeded', tone: 'success' }
      const kept = t.importedFrom ? ' (kept from the run continued)' : ''
      const found = r.findings?.length ?? 0
      const lines = r.doneLines?.length ? `, ${doneLinesWords(countLines(r.doneLines))}` : ''
      // A check a person took as it is keeps its verdict, with who took it before it (`reason`).
      const taken = t.reason ? `${t.reason}: ` : ''
      if (t.kind === 'review') return { text: `${taken}${r.verdict === 'needs_changes' ? `asked for changes (${found} ${found === 1 ? 'finding' : 'findings'})` : `approved${found ? ` with ${found} ${found === 1 ? 'note' : 'notes'}` : ''}`}${lines}${kept}`, tone: 'success' }
      // Its tests go on beside its check.
      const tests = turnWords(t)
      return { text: `succeeded by attempt ${r.attempt}${kept}${tests && `, ${tests}`}${r.summary ? `: ${r.summary}` : ''}`, tone: 'success' }
    }
    case 'failed':
      return { text: t.reason || 'failed', tone: checkAsks(t) ? 'warning' : 'error' }
    case 'cancelled':
      // Why, when the engine says more than the word (a gate's rejection, Program item DR1: "rejected in dr-4 by Nate: …").
      return { text: t.reason && t.reason !== 'cancelled' ? `cancelled: ${t.reason}` : 'cancelled', tone: 'muted' }
  }
  return { text: t.state, tone: 'muted' }
}

/** A test that ran beside the check, in words. */
export function testWords(t: ResultTest): { text: string; tone: Tone } {
  switch (t.state) {
    case 'waits':
      return { text: 'not run yet', tone: 'muted' }
    case 'runs':
      return { text: 'running', tone: 'default' }
    case 'passed':
      return { text: t.words || 'passed', tone: 'success' }
    case 'failed':
      return { text: `fails: ${t.words}`, tone: 'error' }
  }
  return { text: `fails without the change too${t.state === 'differs' ? `, but not the same way: ${t.words}` : ''}`, tone: 'muted' }
}

/** A review's answers for the ticket's done lines, counted. */
export function countLines(lines: readonly LineAnswer[]): { met: number; of: number } {
  return { met: lines.filter((l) => l.met).length, of: lines.length }
}

/** How many of the ticket's done lines a review found met, in words. */
export function doneLinesWords(c: { met: number; of: number }): string {
  return `${c.met} of ${c.of} done ${c.of === 1 ? 'line' : 'lines'} met`
}

/** The decisions that hold a task and wait for an answer (open, or answered and not applied yet). */
export function openHolds(t: Pick<RunTask, 'holds'>): NonNullable<RunTask['holds']> {
  return (t.holds ?? []).filter((h) => h.state === 'open' || h.state === 'answered')
}

/** What a held task waits for, in the engine's words (`waits for decision dr-7`, `waits for decisions dr-3, dr-4`); '' for none. */
export function holdsWords(t: Pick<RunTask, 'holds'>): string {
  const ids = openHolds(t).map((h) => h.id)
  if (!ids.length) return ''
  return ids.length === 1 ? `waits for decision ${ids[0]}` : `waits for decisions ${ids.join(', ')}`
}

/**
 * The decision a held task's Answer opens (the run page's row): the first of its holds still open; undefined for a task nothing open
 * holds (an answered one is the operator's no more: Yardmaster applies it).
 */
export function taskAnswer(t: Pick<RunTask, 'holds'>): string | undefined {
  return (t.holds ?? []).find((h) => h.state === 'open')?.id
}

/**
 * How many distinct decisions of the run are open (the header's `1 decision open`): its open decision records (`records`, the store's,
 * a gate's that holds no task among them) and its tasks' open holds (a record past the store's cut list is still counted by its hold).
 */
export function openDecisions(tasks: readonly Pick<RunTask, 'holds'>[] | undefined, records: readonly string[] = []): number {
  const ids = new Set<string>(records)
  for (const t of tasks ?? []) for (const h of t.holds ?? []) if (h.state === 'open') ids.add(h.id)
  return ids.size
}

export interface TaskActionSet {
  retry: boolean
  accept: boolean
  cancel: boolean
  open: boolean
  copyBranch: boolean
  showResult: boolean
  /** The attempt's preview URL while its worktree is there (EN1), else ''. */
  preview: string
  /** Nothing answers at `preview` yet: Open preview goes to the preview page, which starts the app and shows it once it runs. */
  previewStarts: boolean
  /** Open in Conductor: the preview page frames the attempt's preview while it is offered (docs/plans/browser-evidence.md). */
  inConductor: boolean
  /**
   * Preview this candidate: the attempt submitted a commit, no checkout of it is open, no continuation owns the run, and the run has a
   * project manifest (its read's `manifest`, present exactly when the server serves a candidate's preview: without one the open is
   * refused `409 no_manifest`).
   */
  candidate: boolean
  /** The candidate's checkout while one is open: Open (the preview page at its `seq`) and Close. */
  previewing: { seq: number; state: 'resolved' | 'ready' | 'ending' } | null
  /** Ask Brakeman why (docs/plans/brakeman.md, PR-7): a task that failed, was cancelled or is blocked, or whose attempt reports a blocker. */
  askWhy: boolean
}

/**
 * Which actions apply to a task: Retry, Accept anyway and Cancel as the engine names them on the task (`commands`, which the
 * decision inbox reads too: `crew.TaskCommands`, one fixture for both, internal/crew/testdata/task-commands.json), on a run the
 * server still holds and no continuation owns (`409 run_continued`); Ask Brakeman why on one that failed, was cancelled or is
 * blocked. The engine judges what the page cannot see: an Accept anyway takes any attempt kept since a withdrawal that submitted a
 * commit, of any kind, and a stopped run still takes its commands. Open preview follows the attempt's `preview` alone: the server
 * sets it at its worktree's `tree.ready` and clears it at the attempt's close and while the run stops, so nothing here second-guesses
 * it; whether its app runs is the attempt's `app`. A run a provider launched whose time limit has passed at `now` (its `origin`'s deadline) takes
 * no Retry and no Accept anyway: each would start an attempt, which the server refuses (`time_limit_passed`). A task that will never run
 * (neverRuns) is offered what the server names on it as any other: Cancel, which the engine takes. Preview this candidate
 * is offered only on a run whose read carries its project manifest (`manifest`): the server refuses a candidate's preview of a run
 * without one (`409 no_manifest`).
 */
export function taskActions(t: RunTask, run: Pick<RunInfo, 'record' | 'resumedBy'> & Partial<Pick<RunInfo, 'stoppedAt' | 'origin' | 'manifest'>>, now: number = Date.now()): TaskActionSet {
  const live = !run.record && !run.resumedBy
  const named = (c: TaskCommand) => live && !!t.commands?.includes(c)
  const starts = !timeLimitPassed(run.origin, now)
  return {
    retry: starts && named('retry'),
    accept: starts && named('accept'),
    cancel: named('cancel'),
    open: !!t.attempt?.sessionId,
    copyBranch: !!t.attempt?.branch,
    showResult: !!t.result,
    preview: t.attempt?.preview ?? '',
    previewStarts: !!t.attempt?.preview && !!t.attempt.app && t.attempt.app !== 'running',
    inConductor: !!t.attempt?.preview,
    candidate: !!t.attempt?.result && !t.attempt.previewing && !run.resumedBy && !!run.manifest,
    previewing: t.attempt?.previewing && t.attempt.previewing.state !== 'ending' ? { seq: t.attempt.previewing.seq, state: t.attempt.previewing.state } : null,
    askWhy: t.state === 'failed' || t.state === 'cancelled' || t.state === 'blocked' || !!t.blocker,
  }
}

/** An action a task's row offers: in the row (`shown`) or behind its menu (`menu`). */
export type RowAction = 'answer' | 'retry' | 'accept' | 'open' | 'preview' | 'inConductor' | 'previewCandidate' | 'candidateOpen' | 'candidateClose' | 'cancel' | 'copyBranch' | 'askWhy'

/** A task as the task table draws its row: each part said once. */
export interface TaskRowParts {
  /** What it does, without the attempt (taskWords with `attempt: false`). */
  words: string
  /** "attempt N" when N is above 1 and the words do not already say it; '' else. */
  attempt: string
  /** The owner's words when the task itself names its owner; '' for none, and for the crew's acceptance owner (said in the header). */
  owner: string
  /** The actions in the row, in this order: Answer, Retry, Accept anyway, Open, Open preview. */
  shown: RowAction[]
  /**
   * The actions behind the row's menu, in this order: Open in Conductor, Preview this candidate (or, its checkout open, Open the
   * candidate's preview and Close it), Cancel, Copy branch, Ask Brakeman why.
   */
  menu: RowAction[]
}

/**
 * A task's row in the task table (the UX review's P7): its words without the attempt, the attempt said once, the owner only when the
 * task names one, the actions a waiting state asks for in the row (Answer, Retry, Accept anyway, Open, Open preview) and the rest behind
 * a menu (Open in Conductor, Preview this candidate or its Open and Close, Cancel, Copy branch, Ask Brakeman why), from taskActions and taskAnswer as the row offered them. `brakeman`: the server has
 * Brakeman, so Ask Brakeman why is offered where it applies.
 */
export function taskRow(t: RunTask, run: TaskRun & Pick<RunInfo, 'record' | 'resumedBy'> & Partial<Pick<RunInfo, 'manifest' | 'outcome'>>, o: { brakeman?: boolean; asks?: boolean } = {}): TaskRowParts {
  const words = taskWords(t, run, { attempt: false, asks: o.asks }).text
  const n = t.attempt?.n ?? t.attempts
  const attempt = n > 1 && !words.includes(`attempt ${n}`) ? `attempt ${n}` : ''
  const a = taskActions(t, run)
  const shown: RowAction[] = []
  if (taskAnswer(t)) shown.push('answer')
  if (a.retry) shown.push('retry')
  if (a.accept) shown.push('accept')
  if (a.open) shown.push('open')
  if (a.preview) shown.push('preview')
  const menu: RowAction[] = []
  if (a.inConductor) menu.push('inConductor')
  if (a.previewing) menu.push('candidateOpen', 'candidateClose')
  else if (a.candidate) menu.push('previewCandidate')
  if (a.cancel) menu.push('cancel')
  if (a.copyBranch) menu.push('copyBranch')
  if (a.askWhy && o.brakeman) menu.push('askWhy')
  return { words, attempt, owner: t.owner && t.ownerFrom === 'task' ? `owner ${t.owner}` : '', shown, menu }
}

/** A step's duration in words: `4.2 s` under ten seconds, `60 s` under two minutes, `3 min 5 s` after. */
export function stepDuration(ms: number): string {
  if (ms < 10_000) return `${(Math.max(0, ms) / 1000).toFixed(1)} s`
  const s = Math.round(ms / 1000)
  if (s < 120) return `${s} s`
  return s % 60 ? `${Math.floor(s / 60)} min ${s % 60} s` : `${Math.floor(s / 60)} min`
}

/**
 * A receipt's outcome in words (EN1): `exited 0 in 4.2 s`, `exited 1 in 3.0 s`, `timed out after 60 s`, `ready after 3 tries`,
 * `not ready after 30 tries`, a service's `exited 0 after 12 s` or `ended after 12 s` (a signal: the tree's end stops it), `running
 * since 2m ago`, `waiting to start`, `interrupted`, `failed in 2.0 s (exited 0)` for a step that exited 0 with an error, and `failed after
 * 2.0 s` for one with no exit status and an error (a signal ended it, or it never started). The failure's own words are the step's
 * `error`, shown beside these.
 */
export function stepWords(s: RunStep, now = Date.now()): { text: string; tone: Tone } {
  const tries = (n: number) => `${n} ${n === 1 ? 'try' : 'tries'}`
  switch (s.state) {
    case 'started':
      return { text: 'waiting to start', tone: 'muted' }
    case 'running':
      return { text: `running since ${relativeTime(s.startedAt, now, { suffix: true })}`, tone: 'default' }
    case 'interrupted':
      return { text: 'interrupted', tone: 'warning' }
  }
  const d = stepDuration(s.duration ?? 0)
  if (s.phase === 'ready') {
    // A probe passed only with exit 0 and no error: a command probe whose child kept its output open exits 0 and fails.
    if (s.exit === 0 && !s.timedOut && !s.error) return { text: `ready after ${tries(s.tries)}`, tone: 'success' }
    if (!s.tries) return { text: 'never tried', tone: 'error' }
    return { text: `not ready after ${tries(s.tries)}`, tone: 'error' }
  }
  if (s.phase === 'service') {
    if (s.exit === undefined || s.exit < 0) return { text: `ended after ${d}`, tone: s.error ? 'error' : 'muted' }
    return { text: `exited ${s.exit} after ${d}`, tone: s.error ? 'error' : 'muted' }
  }
  if (s.timedOut) return { text: `timed out after ${d}`, tone: 'error' }
  // No exit status: a signal ended it (it may have run a while and written output) or it never started, which the receipt does not
  // tell apart; its error says which, so the words claim neither.
  if (s.exit === undefined || s.exit < 0) return { text: s.error ? `failed after ${d}` : `ended after ${d}`, tone: 'error' }
  // A step that exited 0 and still failed (a check or verify step, or a setup step in a result's checkout, that changed tracked
  // files): its error says how, and it never reads as a success.
  if (s.exit === 0 && s.error) return { text: `failed in ${d} (exited 0)`, tone: 'error' }
  return { text: `exited ${s.exit} in ${d}`, tone: s.exit === 0 ? 'success' : 'error' }
}

/**
 * Why the run's prerequisites failed with no receipt to show it (EN1): the run's pause words when they are the prerequisites'
 * refusal ("the prerequisites failed: …", docs/protocol.md: a manifest `env` name the server does not allow or the host does not
 * have, checked before any command runs, or a receipt the ledger refused), else ''. A prerequisite command that failed has its
 * receipt, and its words ("the prerequisite <id> failed: …") are not this.
 */
export function prerequisitesRefused(run: Pick<RunInfo, 'paused' | 'pausedWhy'>): string {
  const why = run.pausedWhy ?? ''
  return run.paused && why.startsWith('the prerequisites failed: ') ? why : ''
}

/**
 * Whether a receipt's Log can be asked for: once the step ended, with a log the server kept (its SHA-256 is on the receipt, an empty
 * log's among them: a quiet command's log is kept empty and answers 200) or one it dropped past the run's bound (Log then says so).
 * A receipt with neither has no log (its route answers 404): a check the attempt closed under, a step the recovery concluded.
 */
export function stepHasLog(s: Pick<RunStep, 'state' | 'logSha256' | 'logDropped'>): boolean {
  return (s.state === 'finished' || s.state === 'interrupted') && (!!s.logSha256 || !!s.logDropped)
}

/** A receipt's command as shown: a probe over HTTP is `GET <url>`; an argv is its words, one in quotes when it holds a space or a quote. */
export function stepCommand(s: Pick<RunStep, 'argv' | 'url'>): string {
  if (s.url) return `GET ${s.url}`
  return (s.argv ?? []).map((a) => (a === '' || /[\s"'\\]/.test(a) ? JSON.stringify(a) : a)).join(' ')
}

/** The manifest that produced a receipt: `crew:3` as it is, `file:<blob>` as `file: <its first 12>`; '' for a task's check. */
export function stepManifest(m?: string): string {
  if (!m) return ''
  if (m.startsWith('file:')) return `file: ${m.slice(5, 17)}`
  return m
}

/** Where a receipt ran: the attempt's worktree, its result's checkout (`<worktree>.check`), the one without the change (`<worktree>.base`), or the directory itself (a prerequisite's: the crew's). */
export function stepWhere(s: Pick<RunStep, 'dir'>, attempt?: Pick<RunAttempt, 'worktree'>): string {
  const dir = s.dir ?? ''
  const wt = attempt?.worktree
  if (wt && dir) {
    if (dir === `${wt}.check` || dir.startsWith(`${wt}.check/`)) return 'checkout'
    if (dir === `${wt}.base` || dir.startsWith(`${wt}.base/`)) return 'without the change'
    if (dir === wt || dir.startsWith(`${wt}/`)) return 'worktree'
  }
  return shortCwd(dir)
}

/** A receipt's ports as words: `web 41234, db 40112`. */
export function stepPorts(p?: Record<string, number>): string {
  return Object.entries(p ?? {})
    .map(([name, n]) => `${name} ${n}`)
    .join(', ')
}

/** A command id the browser mints: 16 hex characters, from the platform's random bytes where there are any. */
export function mintCommandId(): string {
  const bytes = new Uint8Array(8)
  const c = (globalThis as { crypto?: { getRandomValues?: (b: Uint8Array) => void } }).crypto
  if (c?.getRandomValues) c.getRandomValues(bytes)
  else for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256)
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

/** A command the run refused, or a Dispatch operation the store refused: the receipt says why (its `error`), and nothing changed. */
export class CommandRefused<R extends RefusalReceipt = Receipt> extends Error {
  constructor(
    message: string,
    public receipt: R,
  ) {
    super(message)
  }
}

/**
 * Sends a command, or a Dispatch operation, with its body, which carries the id the browser minted (a command's `commandId`, from
 * commandBody; an operation's `opId`), and resolves to the whole reply. A reply lost to the network is asked for once more with the same
 * body, so the same id, which the server answers as the first (the receipt); a second loss is the error. A refusal (a 409, or a Dispatch
 * operation's 404, carrying the receipt) is a CommandRefused with the server's words.
 */
export async function sendCommand<B, R extends { receipt: RefusalReceipt } = { receipt: Receipt }>(send: (body: B) => Promise<R>, body: B): Promise<R> {
  for (let attempt = 1; ; attempt++) {
    try {
      return await send(body)
    } catch (e) {
      const err = e as { status?: number; message?: string; body?: { receipt?: R['receipt'] } }
      if (err.status === 0 && attempt === 1) continue
      if (err.body?.receipt) throw new CommandRefused<R['receipt']>(err.body.receipt.error || err.message || 'refused', err.body.receipt)
      throw e
    }
  }
}
