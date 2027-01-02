import type { CandidateReceipt, DispatchChange, LaunchChanges, LaunchSummary, RunCandidate, RunSummary, TaskCandidates, TicketRunEntry, TicketStatus } from '~/composables/useDispatch'
import type { Finding, RunAttempt, RunInfo, RunStep, RunTask, SessionInfo } from '~/composables/useSessions'
import { isEnded, liveAttention } from './attention'
import { closedStatus } from './dispatch'
import { revisionTag } from './dispatchPlans'
import { shortRunId } from './crewWords'
import { runState, type RunState } from './runs'

// A ticket's runs and their evidence in words (Program item DS2, docs/plans/dispatch-evidence.md, "web/app"): the entries of a ticket's
// runs and the run each names, a run's candidates grouped by task and attempt, each receipt's chip (passed, failed with its exit, timed
// out, interrupted, log dropped), the repairs (a failed check, then the attempt that started at the failed result; a review's
// needs_changes, then the reviewed task's attempts at the commit it reviewed), "changed since" a launch in words, and the questions and
// blockers of a run, its questions counted from the live sessions. Pure: the Runs section and its parts read these, vitest proves them
// (dispatchEvidence.test.ts). A receipt is shown by what ran, where, against which commit and how it ended, never by a process.

/** How long a read refused 503 run_changing waits before it is asked again: the second its Retry-After names. */
export const RUN_CHANGING_RETRY_MS = 1000

/** A badge's words and colour. */
export interface Chip {
  label: string
  color: 'success' | 'error' | 'warning' | 'info' | 'neutral'
  icon?: string
  title?: string
}

/**
 * An entry's identity among a ticket's runs, by its kind: a launch's id, a hand link's id, a chain run's own run id. A chain run carries
 * the launch or the link that holds its chain (every continuation of one chain the same), so it is never known by those. '' for a chain
 * run whose summary did not answer (no engine, record or ledger holds it): nothing names it, and it is never taken for another.
 */
export function entryKey(e: TicketRunEntry): string {
  const of = e.kind === 'launch' ? e.launch?.id : e.kind === 'link' ? e.link?.id : e.run?.id
  return of ? `${e.kind}:${of}` : ''
}

/** The run an entry shows: a chain run's own, a started launch's run, a hand link's; '' for a launch with no run, and for a chain run unread. */
export function entryRunId(e: TicketRunEntry): string {
  if (e.run) return e.run.id
  if (e.kind === 'launch') return e.launch?.state === 'started' ? (e.launch.runId ?? '') : ''
  if (e.kind === 'link') return e.link?.ref ?? ''
  return ''
}

/**
 * The entries of the pages read, in their order, each once: a page read again after a change may repeat an entry the page before it
 * ended on only if the order moved under the reads, and the first one stands. An entry with no identity (entryKey's '') is kept.
 */
export function mergeEntries(pages: ReadonlyArray<{ entries: readonly TicketRunEntry[] }>): TicketRunEntry[] {
  const seen = new Set<string>()
  const out: TicketRunEntry[] = []
  for (const p of pages) {
    for (const e of p.entries ?? []) {
      const k = entryKey(e)
      if (k && seen.has(k)) continue
      if (k) seen.add(k)
      out.push(e)
    }
  }
  return out
}

/** A run summary's tasks as the run page's badges say them: done of all, then failed, cancelled, running, checking, paused; neutral but for failed (red) and paused (amber). */
export function summaryBadges(s: Pick<RunSummary, 'tasks' | 'paused' | 'outcome'>): Chip[] {
  const n = (st: RunTask['state']) => s.tasks?.[st] ?? 0
  const total = Object.values(s.tasks ?? {}).reduce((a, b) => a + (b ?? 0), 0)
  const out: Chip[] = [{ label: `${n('succeeded')}/${total} tasks`, color: 'neutral' }]
  if (n('failed')) out.push({ label: `${n('failed')} failed`, color: 'error' })
  if (n('cancelled')) out.push({ label: `${n('cancelled')} cancelled`, color: 'neutral' })
  if (n('running')) out.push({ label: `${n('running')} running`, color: 'neutral' })
  if (n('verifying')) out.push({ label: `${n('verifying')} checking`, color: 'neutral' })
  if (s.paused) out.push({ label: 'paused', color: 'warning' })
  return out
}

/** A task of a run that its attempt in flight says is stopped: the task, why, who said so, when. */
export interface RunBlocker {
  task: string
  reason: string
  by: string
  at: string
}

/**
 * A run's blockers: what each attempt in flight says stops it. From the live store's run when it holds the run (its tasks' `blocker`,
 * whole, as current as its last run event), else the summary's (cut to 200 characters by the server, as the read found them); none
 * when neither is there.
 */
export function runBlockers(s: Pick<RunSummary, 'blockers'> | undefined, live: Pick<RunInfo, 'tasks'> | undefined): RunBlocker[] {
  if (live) return (live.tasks ?? []).flatMap((t) => (t.blocker ? [{ task: t.id, reason: t.blocker.reason, by: t.blocker.by, at: t.blocker.at }] : []))
  return (s?.blockers ?? []).map((b) => ({ task: b.task, reason: b.reason, by: b.by, at: b.at }))
}

/** A member of a run that waits on a person now: its name, its session, the question's words. */
export interface WaitingMember {
  member: string
  sessionId: string
  message: string
}

/**
 * A run's questions: the members whose live session waits on a person, joined by the session id the summary names (or, for a run the
 * live store holds, the run's own members), as runState counts them (utils/runs.ts, memberStatus: an ended member, or an ended session,
 * waits on no one). A question needs no run event: a member's session that comes to wait changes the session, not the run. Only a run
 * whose record answers, with no live session to join, takes the summary's own count, and names no member.
 */
export function runQuestions(s: Pick<RunSummary, 'record' | 'members' | 'questions'>, live: Pick<RunInfo, 'id' | 'members'> | undefined, sessions: readonly SessionInfo[]): { count: number; waiting: WaitingMember[] } {
  if (s.record && !live) return { count: s.questions ?? 0, waiting: [] }
  const members = live ? live.members.map((m) => ({ name: m.name, sessionId: m.sessionId, status: m.status })) : s.members
  const waiting: WaitingMember[] = []
  for (const m of members) {
    if (m.status === 'ended') continue
    const session = (m.sessionId && sessions.find((x) => x.id === m.sessionId)) || (live && sessions.find((x) => x.crew?.runId === live.id && x.crew.member === m.name)) || undefined
    if (!session || isEnded(session.status)) continue
    const a = liveAttention(session.attention)
    if (a?.state !== 'needs_input') continue
    waiting.push({ member: m.name, sessionId: session.id, message: a.message ?? '' })
  }
  return { count: waiting.length, waiting }
}

/**
 * What the Runs section watches to read its summaries again, gathered for the window (gather), by run: for each run it shows, the live
 * store's reading of it (its revision, state, pause, outcome, stop, the run that resumed it, and its members with their sessions and
 * statuses), which the store reads again on the run's events and whenever a member session's status changes, the status of each member
 * session the live run names, and the live runs that continue it (their `resumedFrom`). That last is what tells a continuation of a run
 * the store does not hold live: a record resumed from another page is a new live run naming it, while the record itself, never in the
 * live store, reads the same. A question is not in it: the page counts those from the live sessions without a read.
 */
export function runsSignature(runs: readonly string[], runOf: (id: string) => RunInfo | undefined, sessions: readonly SessionInfo[], liveRuns: readonly Pick<RunInfo, 'id' | 'resumedFrom'>[] = []): Record<string, string> {
  const out: Record<string, string> = {}
  for (const id of runs) {
    const l = runOf(id)
    const by = liveRuns
      .filter((r) => r.resumedFrom === id)
      .map((r) => r.id)
      .sort()
    out[id] = JSON.stringify([
      l ? [l.managed?.revision ?? 0, l.state, !!l.paused, l.outcome ?? '', l.stoppedAt ?? '', l.resumedBy ?? '', l.members.map((m) => [m.sessionId ?? '', m.status, m.sessionId ? (sessions.find((s) => s.id === m.sessionId)?.status ?? '') : ''])] : null,
      by,
    ])
  }
  return out
}

/**
 * Whether a run shown in both readings changed between them: a run that only came or went with a read of the pages is not a change (the
 * read that brought it is its summary), so a read never asks for itself.
 */
export function runsChanged(before: Record<string, string>, now: Record<string, string>): boolean {
  return Object.keys(now).some((id) => id in before && before[id] !== now[id])
}

/**
 * Asks made within `ms` of the first gathered into one call of `read`, as the runs store gathers run events (RUN_EVENT_WINDOW_MS): one
 * read for a burst, and one more for an ask made while a read is on its way. `stop` ends it.
 */
export function gather(read: () => Promise<unknown>, ms: number, timers: { set: (f: () => void, ms: number) => unknown; clear: (t: unknown) => void } = { set: (f, d) => setTimeout(f, d), clear: (t) => clearTimeout(t as ReturnType<typeof setTimeout>) }) {
  let timer: unknown
  let reading = false
  let again = false
  let stopped = false
  const fire = async () => {
    timer = undefined
    if (stopped) return
    if (reading) {
      again = true
      return
    }
    reading = true
    try {
      await read()
    } catch {
      // A failed read waits for the next ask, an event or a snapshot.
    } finally {
      reading = false
    }
    if (again && !stopped) {
      again = false
      ask()
    }
  }
  function ask() {
    if (stopped || timer !== undefined) return
    timer = timers.set(() => void fire(), ms)
  }
  function stop() {
    stopped = true
    if (timer !== undefined) timers.clear(timer)
    timer = undefined
  }
  return { ask, stop }
}

/** Whether a receipt passed: finished with exit 0, its tree unchanged by it. */
export function receiptPassed(r: Pick<CandidateReceipt, 'state' | 'exit' | 'stable' | 'timedOut' | 'killed'>): boolean {
  return r.state === 'finished' && r.exit === 0 && r.stable && !r.timedOut && !r.killed
}

/** Whether a receipt failed: it ended and did not pass (running or started is neither, nor is what fails without the change too). */
export function receiptFailed(r: Pick<CandidateReceipt, 'state' | 'exit' | 'stable' | 'timedOut' | 'killed' | 'before'>): boolean {
  return (r.state === 'finished' || r.state === 'interrupted') && !receiptPassed(r) && !r.before
}

/**
 * A receipt's chips: how it ended (passed; failed with its exit or its signal; timed out; interrupted; changed the tree it checked;
 * running), then "log dropped" when the run's logs were at their bound, its hash kept on the receipt.
 */
export function receiptChips(r: CandidateReceipt): Chip[] {
  const out: Chip[] = []
  if (r.state === 'started' || r.state === 'running') out.push({ label: 'running', color: 'info', icon: 'i-lucide-loader' })
  else if (r.before) out.push({ label: 'fails without the change too', color: 'neutral', icon: 'i-lucide-history' })
  else if (r.timedOut) out.push({ label: 'timed out', color: 'error', icon: 'i-lucide-timer-off' })
  else if (r.state === 'interrupted' || r.killed) out.push({ label: 'interrupted', color: 'warning', icon: 'i-lucide-circle-slash' })
  else if (r.signal) out.push({ label: `failed (${r.signal})`, color: 'error', icon: 'i-lucide-circle-x' })
  else if (r.exit !== undefined && r.exit !== 0) out.push({ label: `failed (exit ${r.exit})`, color: 'error', icon: 'i-lucide-circle-x' })
  else if (!r.stable) out.push({ label: 'changed the tree', color: 'error', icon: 'i-lucide-circle-x', title: 'It exited 0 but changed tracked files: a check must leave the tree as it found it' })
  else out.push({ label: 'passed', color: 'success', icon: 'i-lucide-circle-check' })
  if (r.logDropped) out.push({ label: 'log dropped', color: 'neutral', icon: 'i-lucide-file-x', title: "The log was not kept: the run's logs were at their bound. Its SHA-256 stays on the receipt." })
  return out
}

/** A receipt's state as one word, for a test's hook and a screen reader: passed, failed, running or interrupted. */
export function receiptState(r: CandidateReceipt): 'passed' | 'failed' | 'running' | 'interrupted' {
  if (r.state === 'started' || r.state === 'running') return 'running'
  if (receiptPassed(r)) return 'passed'
  if (!r.timedOut && (r.state === 'interrupted' || r.killed)) return 'interrupted'
  return 'failed'
}

/** A receipt's name: its phase, its id, and its run when there were more than one ("check fixed", "verify lint #2"). */
export function receiptName(r: Pick<CandidateReceipt, 'phase' | 'id' | 'k'>): string {
  return `${r.phase} ${r.id}${r.k > 1 ? ` #${r.k}` : ''}`
}

/** A receipt's key on the page: its phase, id and k. */
export function receiptKey(r: Pick<CandidateReceipt, 'phase' | 'id' | 'k'>): string {
  return `${r.phase}:${r.id}:${r.k}`
}

/**
 * What of a receipt its full view reads its step and its log for: its identity, how far it got, and its log's record. Equal for the same
 * receipt read again unchanged (each candidates reply is new objects), so a re-read reads nothing again; a check that finishes moves it.
 */
export function receiptVersion(r: CandidateReceipt): string {
  return [receiptKey(r), r.state, r.finishedAt ?? '', r.logSha256 ?? '', r.logBytes, r.logDropped].join('|')
}

/** A receipt opened in full, by its identity, and as the last read that held it had it (shown while the candidates read hold it no longer). */
export interface ReceiptPick {
  task: string
  attempt: number
  key: string
  shown: ShownReceipt
}
export interface ShownReceipt {
  task: string
  attempt: number
  /** The commit it ran against: a work attempt's result, the commit a review reviewed. */
  commit: string
  receipt: CandidateReceipt
}

/** A candidate's receipt as its full view shows it. */
export function shownReceipt(c: RunCandidate, r: CandidateReceipt): ShownReceipt {
  return { task: c.task, attempt: c.attempt, commit: (c.kind === 'review' ? c.start : c.commit) ?? '', receipt: r }
}

/** Picks a candidate's receipt to open in full. */
export function pickReceipt(c: RunCandidate, r: CandidateReceipt): ReceiptPick {
  return { task: c.task, attempt: c.attempt, key: receiptKey(r), shown: shownReceipt(c, r) }
}

/**
 * A pick followed into the candidates as read now, kept from read to read: the receipt it names as this read holds it, so a running check
 * opened stays opened as it finishes, its details and its log the finished receipt's; as the last read that held it had it while a read
 * holds it no longer (newer attempts can push an attempt out of the candidates' window), so a finished receipt shown never goes back to
 * how it was when opened; null for no pick.
 */
export function followPick(tasks: readonly TaskCandidates[], p: ReceiptPick | null): ReceiptPick | null {
  if (!p) return null
  const c = tasks.find((t) => t.task === p.task)?.candidates.find((x) => x.attempt === p.attempt)
  const r = c?.receipts.find((x) => receiptKey(x) === p.key)
  return c && r ? { ...p, shown: shownReceipt(c, r) } : p
}

/** How long a receipt ran, in milliseconds; undefined while it runs. */
export function receiptDuration(r: Pick<CandidateReceipt, 'startedAt' | 'finishedAt'>): number | undefined {
  if (!r.finishedAt) return undefined
  const d = Date.parse(r.finishedAt) - Date.parse(r.startedAt)
  return Number.isFinite(d) && d >= 0 ? d : undefined
}

/** A duration in words: "850 ms", "4.2 s", "3 min 5 s". */
export function durationWords(ms: number | undefined): string {
  if (ms === undefined) return ''
  if (ms < 1000) return `${ms} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`
  const m = Math.floor(ms / 60_000)
  const s = Math.round((ms % 60_000) / 1000)
  return s ? `${m} min ${s} s` : `${m} min`
}

/** The step of an attempt's receipts (`runSteps`) a candidate's receipt is, by its phase, id and k: its argv, directory and duration. */
export function stepOf(steps: readonly RunStep[], r: Pick<CandidateReceipt, 'phase' | 'id' | 'k'>): RunStep | undefined {
  return steps.find((s) => s.phase === r.phase && s.id === r.id && s.k === r.k)
}

/** Whether the log shown is the receipt's: the hash the step log route sent beside it against the one the receipt recorded. */
export function logMatches(shown: string, recorded: string | undefined): 'matches' | 'differs' | 'unknown' {
  if (!shown || !recorded) return 'unknown'
  return shown.toLowerCase() === recorded.toLowerCase() ? 'matches' : 'differs'
}

/** A review's findings counted, in words, the most severe first: "1 blocker, 2 major". */
export function findingsWords(counts: RunCandidate['findings']): string {
  const order: Finding['severity'][] = ['blocker', 'major', 'minor', 'nit']
  return order
    .filter((s) => (counts?.[s] ?? 0) > 0)
    .map((s) => `${counts![s]} ${s}`)
    .join(', ')
}

/** How many findings a review counted. */
export function findingsCount(counts: RunCandidate['findings']): number {
  return Object.values(counts ?? {}).reduce((a, b) => a + (b ?? 0), 0)
}

/** A candidate in words: a work attempt's outcome against its checks, or a review's verdict. */
export function candidateWords(c: RunCandidate): { text: string; tone: 'success' | 'error' | 'warning' | 'muted' | 'default' } {
  if (c.kind === 'review') {
    if (c.verdict === 'approved') return { text: 'approved', tone: 'success' }
    if (c.verdict === 'needs_changes') {
      const n = findingsCount(c.findings)
      return { text: `asked for changes${n ? `: ${findingsWords(c.findings)}` : ''}`, tone: 'warning' }
    }
    return { text: c.state, tone: 'muted' }
  }
  const failed = c.receipts.filter((r) => receiptFailed(r))
  if (c.acceptedAnyway) return { text: 'accepted anyway', tone: 'warning' }
  if (failed.length) return { text: `failed ${failed.map((r) => receiptName(r)).join(', ')}`, tone: 'error' }
  if (c.receipts.some((r) => r.state === 'started' || r.state === 'running')) return { text: 'being checked', tone: 'default' }
  if (c.state === 'succeeded') return { text: c.receipts.length ? 'passed its checks' : 'succeeded, no check', tone: 'success' }
  if (c.state === 'failed') return { text: `failed${c.stage ? ` at ${c.stage}` : ''}`, tone: 'error' }
  return { text: c.state, tone: 'muted' }
}

/** A repair: what asked for it (a failed check, or a review's needs_changes), on which commit, and the attempts that took it up. */
export interface Repair {
  key: string
  kind: 'check' | 'review'
  /** The task and attempt that failed the check, or the review and its attempt. */
  task: string
  attempt: number
  /** The commit the check failed, or the review reviewed: where the repair starts. */
  commit: string
  /** The check's name (receiptName), or the review's findings in words. */
  what: string
  /** The attempts that started at the commit: the same task's after a failed check, the reviewed task's after a review. */
  by: Array<{ task: string; attempt: number; state: string; commit?: string }>
  /** The tasks whose attempts are not read yet (taskDetail), so `by` is not known: empty once it is. */
  unread: string[]
}

/** A task as its own route reads it (GET /api/runs/{run}/tasks/{task}): what it needs, and every attempt, submitted or not, with its times. */
export interface TaskDetail {
  task: Pick<RunTask, 'id' | 'kind' | 'needs'>
  attempts: readonly RunAttempt[]
}

/** An instant as a number to compare, -Infinity for none. */
function instant(at: string | undefined): number {
  const t = at ? Date.parse(at) : NaN
  return Number.isFinite(t) ? t : -Infinity
}

/**
 * A run's repairs: each failed check of a work attempt (its candidates) with the same task's later attempts that started at its result,
 * and each review that asked for changes with the attempts of the task it reviewed (its first need) that started at the commit it
 * reviewed after its verdict, up to the next verdict that reopened that task. Oldest first. What asked for each is the candidates'; who
 * took it up is the attempts as the task route reads them (`details`), every one of them, one that never submitted included (a repair
 * stopped before it submitted, of a run the server let go too), with when each started: the engine reopens the reviewed task when a
 * review says needs_changes, whichever review it is and whatever the others did (one cancelled by another's verdict says none), so a
 * review's repairs are known by when they started, never by counting verdicts. A repair whose tasks are not read yet names them (unread).
 */
export function repairs(tasks: readonly TaskCandidates[], details: ReadonlyMap<string, TaskDetail> = new Map()): Repair[] {
  const out: Repair[] = []
  const all = tasks.flatMap((t) => t.candidates.map((c) => ({ ...c, task: t.task, kind: t.kind })))
  const took = (task: string, as: readonly RunAttempt[]) => as.map((a) => ({ task, attempt: a.n, state: a.state, commit: a.result })).sort((x, y) => x.attempt - y.attempt)
  // When each review that reviews `sub` reopened it: its needs_changes verdicts, by when their attempts closed.
  const reopened = (sub: string) =>
    [...details.values()]
      .filter((d) => d.task.kind === 'review' && d.task.needs?.[0] === sub)
      .flatMap((d) => d.attempts.filter((a) => a.state === 'succeeded' && a.submitted?.verdict === 'needs_changes').map((a) => instant(a.endedAt ?? a.startedAt)))
  for (const c of [...all].sort((a, b) => a.attempt - b.attempt)) {
    if (c.kind === 'work' && c.commit) {
      const failed = c.receipts.find((r) => receiptFailed(r))
      if (!failed) continue
      const commit = c.commit
      const as = details.get(c.task)?.attempts
      const by = as ? took(c.task, as.filter((a) => a.n > c.attempt && a.start === commit)) : []
      out.push({ key: `check:${c.task}:${c.attempt}`, kind: 'check', task: c.task, attempt: c.attempt, commit, what: receiptName(failed), by, unread: as ? [] : [c.task] })
    } else if (c.kind === 'review' && c.verdict === 'needs_changes' && c.start) {
      const start = c.start
      const repair: Repair = { key: `review:${c.task}:${c.attempt}`, kind: 'review', task: c.task, attempt: c.attempt, commit: start, what: findingsWords(c.findings) || 'changes', by: [], unread: [] }
      out.push(repair)
      const rd = details.get(c.task)
      const verdict = rd?.attempts.find((a) => a.n === c.attempt)
      if (!rd || !verdict) {
        repair.unread = [c.task]
        continue
      }
      const sub = rd.task.needs?.[0]
      if (!sub) continue
      const sd = details.get(sub)
      if (!sd) {
        repair.unread = [sub]
        continue
      }
      const at = instant(verdict.endedAt ?? verdict.startedAt)
      const next = Math.min(...reopened(sub).filter((t) => t > at))
      // The first of sub's attempts that started at or after an instant (one not launched yet is the newest): attempts of one task are
      // numbered as they start.
      const firstFrom = (t: number) => Math.min(...sd.attempts.filter((a) => !a.startedAt || instant(a.startedAt) >= t).map((a) => a.n))
      const from = firstFrom(at)
      const until = next === Infinity ? Infinity : firstFrom(next)
      repair.by = took(sub, sd.attempts.filter((a) => a.n >= from && a.n < until && a.start === start))
    }
  }
  return out
}

/**
 * The tasks whose attempts a run's repairs read (repairs' `details`): each work task with a candidate that failed a check, each review
 * task with a needs_changes verdict, and the task each such review reviews, as its own read named it (none before it answered: that
 * read names it then).
 */
export function repairReads(tasks: readonly TaskCandidates[], details: ReadonlyMap<string, TaskDetail>): string[] {
  const out = new Set<string>()
  for (const t of tasks) {
    if (linesShown(t)) out.add(t.task)
    for (const c of t.candidates) {
      if (t.kind === 'work' && c.commit && c.receipts.some((r) => receiptFailed(r))) out.add(t.task)
      if (t.kind === 'review' && c.verdict === 'needs_changes' && c.start) {
        out.add(t.task)
        const sub = details.get(t.task)?.task.needs?.[0]
        if (sub) out.add(sub)
      }
    }
  }
  return [...out]
}

/**
 * The review whose answers for the ticket's done lines a task shows open: its newest one that has any (the server counts them), null
 * for none. An older attempt says its count.
 */
export function linesShown(t: TaskCandidates): RunCandidate | null {
  return t.kind === 'review' ? (t.candidates.find((c) => c.doneLines) ?? null) : null
}

const FIELD_WORDS: Record<LaunchChanges['fields'][number], string> = { title: 'the title', description: 'the description', acceptance: 'the acceptance criteria' }

/** A list in words: "a", "a and b", "a, b and c". */
function listWords(parts: readonly string[]): string {
  if (parts.length < 2) return parts[0] ?? ''
  return `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}`
}

/**
 * What changed of the ticket since a launch, in words, '' for nothing: "The ticket changed after this run launched: the description
 * and the acceptance criteria; 2 comments since".
 */
export function changedSinceWords(c: LaunchChanges | undefined): string {
  if (!c) return ''
  const fields = listWords(c.fields.map((f) => FIELD_WORDS[f] ?? f))
  const comments = c.comments ? `${c.comments} ${c.comments === 1 ? 'comment' : 'comments'} since` : ''
  if (!fields && !comments) return ''
  return `The ticket changed after this run launched: ${[fields, comments].filter(Boolean).join('; ')}`
}

/**
 * A launched run's state as its changed-since banner judges it (#590): the run the live store holds, else its record (runState, brought
 * up to date with the sessions), else the ticket's runs read's summary (stopped after a stop, finished once a managed run has its
 * outcome); undefined when none of them knows the run.
 */
export function launchRunState(run: RunInfo | null | undefined, summary: Pick<RunSummary, 'state' | 'stoppedAt' | 'outcome'> | undefined, sessions: readonly SessionInfo[]): RunState | undefined {
  if (run) return runState(run, sessions).state
  if (!summary) return undefined
  if (summary.stoppedAt) return 'stopped'
  if (summary.outcome) return 'finished'
  return summary.state
}

/**
 * What the changed-since banner says of a launched run and the ticket, and what it offers (#590): what the run does with what it was
 * given (the ticket at its revision then, the plan revision) by its state, that it keeps working only while it goes, and what a change
 * that matters takes: a new revision and a follow-up launch, the follow-up once a closed ticket (done or cancelled) is reopened. A launch
 * that failed started no run, so nothing worked from what it was given (launchEntryWords says why it failed). Revise is offered on a
 * ticket not locked (deleted or archived); Launch a follow-up on one not closed either, since a closed ticket launches nothing
 * (launchBlockers) and the button would only say so. An edit of the ticket never rewrites a run, going or ended.
 */
export function changedSinceBanner(
  launch: Pick<LaunchSummary, 'ticketRev' | 'planN' | 'state'>,
  changed: Pick<LaunchChanges, 'rev'>,
  state: RunState | undefined,
  ticket: { status: TicketStatus; locked: boolean },
): { text: string; revise: boolean; followUp: boolean } {
  const closed = closedStatus(ticket.status)
  const lead =
    launch.state === 'failed'
      ? 'The launch failed, so no run worked from what it was given'
      : state === 'running' || state === 'needs_input'
        ? 'The run keeps working from what it was given'
        : state === 'finished'
          ? 'The run finished with what it was given'
          : state === 'stopped'
            ? 'The run was stopped with what it was given'
            : state === 'interrupted'
              ? 'The run was interrupted; continued, it works from what it was given'
              : 'The run was launched with what it was given'
  const next = closed ? 'A change that matters is a new revision, and a follow-up launch once the ticket is reopened.' : 'A change that matters is a new revision and a follow-up launch.'
  const text = `${lead}: the ticket at its revision ${launch.ticketRev} and plan revision ${launch.planN} (${revisionTag(launch.planN)}). The ticket is at its revision ${changed.rev} now. ${next}`
  return { text, revise: !ticket.locked, followUp: !ticket.locked && !closed }
}

/**
 * The ticket's own history rows after a launch's create row (its fields' and its comments' rows), for the history between the launch
 * and now; null when the history read so far does not reach the launch's row (the page has read only its first pages).
 */
export function changesSince(changes: readonly DispatchChange[], launchId: string): DispatchChange[] | null {
  const created = changes.find((c) => c.entity === 'launch' && c.entityId === launchId && c.op === 'create')
  if (!created) return null
  return changes.filter((c) => c.seq > created.seq && (c.entity === 'ticket' || c.entity === 'comment'))
}

/**
 * What the history between a launch and now says of itself, beside its rows: the history is read oldest first, a page at a time, so the
 * rows read (changesSince's) may not reach the launch ('unread'), may stop short of now ('partial': later rows not read yet, whether or
 * not some were read), or be the whole of it with none ('none'); '' when the rows shown are all of it.
 */
export function changesSinceNote(rows: readonly unknown[] | null, more: boolean): 'unread' | 'partial' | 'none' | '' {
  if (rows === null) return 'unread'
  if (more) return 'partial'
  return rows.length ? '' : 'none'
}

/** A launch entry's words: its state, and why a failed one failed. */
export function launchEntryWords(e: Pick<TicketRunEntry, 'launch' | 'run'>): string {
  const l = e.launch
  if (!l) return ''
  if (l.state === 'failed') return l.why ? `The launch failed: ${l.why}` : 'The launch failed'
  if (l.state === 'pending') return 'Recorded; its run is being started, or the server stopped before it could tell'
  return e.run ? '' : 'Its run is known to no engine, record or ledger the server can read now'
}

/**
 * What a run's candidates say while none of its attempts has submitted a result: a continuation's tasks may hold results kept from the
 * run it continues (its task rows say "kept from the run continued"), and those are that run's candidates, listed with it; so it names
 * that run rather than saying that nothing was submitted.
 */
export function noCandidateWords(continues?: string): string {
  return continues
    ? `No attempt of this run has submitted a result yet. A result its tasks keep from the run it continues (${shortRunId(continues)}) is that run's candidate, listed with that run.`
    : 'No attempt has submitted a result yet.'
}
