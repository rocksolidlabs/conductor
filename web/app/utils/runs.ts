import type { RunInfo, SessionInfo } from '~/composables/useSessions'
import { memberStatus, type MemberStatus } from './crews'

/** How long the store gathers the runs that run events and member sessions name before it reads them. */
export const RUN_EVENT_WINDOW_MS = 250
/** More runs than this named in one window are read with one GET /api/runs rather than one read each. */
export const RUN_EVENT_LIST_AT = 8
/** The longest a scheduled read of one run waits for its answer: past it the read is aborted and has failed. */
export const RUN_READ_MS = 15_000
/** The wait before a run whose scheduled read failed is read again, doubled at each failure up to RUN_RETRY_MAX_MS. */
export const RUN_RETRY_MS = 1_000
export const RUN_RETRY_MAX_MS = 30_000

/** The store's timings, set as it is made (a test's are its own). */
export interface RunStoreTimings {
  windowMs: number
  readMs: number
  retryMs: number
  retryMaxMs: number
}

export type RunState = RunInfo['state']

/**
 * A run's state and how many of its members wait on a prompt, from the run as last read brought up to date by the live sessions
 * (memberStatus): stopped once stopped; finished once every member has ended; needs_input while a starting or running member's session
 * waits on a prompt; running otherwise, pending members included (a member's done keeps it running: a done agent is idle, not gone). The
 * same rule as runState in internal/crew/run.go.
 */
export function runState(run: RunInfo, sessions: readonly SessionInfo[]): { state: RunState; needs: number } {
  // A record's state is as recorded: nothing of it is live, and a run interrupted by the server's end stays so.
  if (run.record) return { state: run.state, needs: run.needsInput }
  let needs = 0
  let ended = 0
  for (const m of run.members) {
    const st = memberStatus(run, m, sessions)
    if (st === 'ended') ended++
    else if (st === 'needs_input') needs++
  }
  if (run.stoppedAt) return { state: 'stopped', needs }
  // A managed run is finished once every task is terminal (its outcome), whatever sessions of it still run; a legacy run once every member ended.
  if (run.managed ? !!run.outcome : ended === run.members.length) return { state: 'finished', needs: 0 }
  if (needs > 0) return { state: 'needs_input', needs }
  return { state: 'running', needs: 0 }
}

/** Whether a run still goes: running or waiting on a person. */
export function runLive(state: RunState): boolean {
  return state === 'running' || state === 'needs_input'
}

/** What runOffer and memberOffer read of a run. */
export type OfferRun = Pick<RunInfo, 'stoppedAt' | 'managed' | 'class' | 'record' | 'waits'>

/**
 * What a run offers by hand: Add agent (POST /api/runs/{id}/members) on a run not stopped; nothing of a hand's (no member added,
 * started or resumed) on a managed run, whose tasks start and continue its members (409 managed_run), nor on a Brakeman turn's (409
 * brakeman_run), nor on a record (a run the engine no longer holds: its routes answer 404); nothing on a run not known yet. The run
 * page's header, its palette's row and the app's palette ask it.
 */
export function runOffer(run: OfferRun | null | undefined): { byHand: boolean; add: boolean } {
  const byHand = !!run && !run.managed && run.class !== 'brakeman' && !run.record
  return { byHand, add: byHand && !run!.stoppedAt }
}

/**
 * What a member's controls offer by hand (the run page's tile, the graph's node and its list, the page's palette row), as the engine
 * takes it, in a run that offers a hand's (runOffer): Start now for a waiting member, whatever its start condition, of a run not
 * stopped and not waiting for room itself (POST /api/runs/{id}/members/{name}/start), Resume or Relaunch for an ended one (…/resume, which reopens a stopped run the
 * engine still holds). Every surface that offers a member's start or resume asks it and adds no condition of its own.
 */
export function memberOffer(status: MemberStatus | undefined, run: OfferRun | null | undefined): 'start' | 'resume' | null {
  if (!runOffer(run).byHand) return null
  if (status === 'pending') return run!.stoppedAt || run!.waits ? null : 'start'
  return status === 'ended' ? 'resume' : null
}

/**
 * Whether an ended session offers Resume or Relaunch: a session of no run always; a crew member's session resumes as its member, so
 * by memberOffer of its run as `runOf` knows it (never a managed run's attempt, a Brakeman turn's session, nor one of a run the
 * engine no longer holds).
 */
export function sessionResumeOffered(s: Pick<SessionInfo, 'crew'>, runOf: (id: string) => OfferRun | null | undefined): boolean {
  return !s.crew || memberOffer('ended', runOf(s.crew.runId)) === 'resume'
}

/** How the store reads runs: one (null when the server does not have it; `signal` aborts the request at the store's bound), or every run. */
export interface RunReader {
  get(id: string, signal?: AbortSignal): Promise<RunInfo | null>
  list(): Promise<RunInfo[]>
}

/**
 * The runs the browser knows, by id, and the reads that keep them current. Every read takes a ticket as it is asked; its answer replaces a
 * run only when no later read or removal of that run has been applied, so a slow, older reply never replaces a newer one. The runs named by
 * run events, and the runs of member sessions that changed, are gathered for RUN_EVENT_WINDOW_MS and read then: one read each, or a single
 * list when more than RUN_EVENT_LIST_AT are named. A scheduled read of one run is bounded (RUN_READ_MS: past it the request is aborted
 * and the read has failed); a list read, and a page's read of one run, take as long as they take. A run whose scheduled read failed is
 * read again, after RUN_RETRY_MS doubled at each failure up to RUN_RETRY_MAX_MS, until a read of it asked after that failure answers
 * (the server's run, or that the server has none; a list read answers for every run), or the store is cleared: one chain a run, which
 * a later read's answer ends. Until then `readFailed` says so, and the sidebar judges the run by its rows alone; a failure older than
 * the one marked changes nothing. A list read that fails is asked again the same way, one chain, which a later list read's answer
 * ends. `changed` is called after every change, for the page state to follow.
 */
export class RunStore {
  readonly runs = new Map<string, RunInfo>()
  private ticket = 0
  /** By run: the ticket of the read or removal last applied. */
  private applied = new Map<string, number>()
  /** Replies to reads asked before this ticket are dropped: they were asked before a clear. */
  private floor = 0
  private pending = new Set<string>()
  private timer: ReturnType<typeof setTimeout> | undefined
  /** By run: the ticket of its scheduled read that failed, while no later read or removal of it has been applied. */
  private failed = new Map<string, number>()
  /** By run: its chain of reads again, the timer of the next and the wait before it. */
  private retries = new Map<string, { timer: ReturnType<typeof setTimeout>; delay: number }>()
  /** The chain of list reads again after a list read failed: the ticket of that read, the timer of the next and the wait before it. */
  private listRetry: { ticket: number; timer: ReturnType<typeof setTimeout>; delay: number } | undefined
  /** The ticket of the last list read applied: no read asked before it, of one run or of the list, changes the store (take). */
  private listApplied = 0
  private readonly timings: RunStoreTimings

  constructor(
    private readonly reader: RunReader,
    private readonly changed: () => void,
    timings: Partial<RunStoreTimings> = {},
  ) {
    this.timings = { windowMs: RUN_EVENT_WINDOW_MS, readMs: RUN_READ_MS, retryMs: RUN_RETRY_MS, retryMaxMs: RUN_RETRY_MAX_MS, ...timings }
  }

  /** Whether the last scheduled read of the run failed, and no read of it has answered since: what is held of it may be stale. */
  readFailed(id: string): boolean {
    return this.failed.has(id)
  }

  /** The runs, newest first. */
  list(): RunInfo[] {
    return [...this.runs.values()].sort((a, b) => b.startedAt.localeCompare(a.startedAt))
  }

  /** Takes a run as a read with `ticket` answered it (by default the newest: the reply of an action such as a stop). False when a later read or removal of it was applied first. */
  apply(run: RunInfo, ticket = ++this.ticket): boolean {
    if (!this.take(run.id, ticket)) return false
    this.runs.set(run.id, run)
    this.changed()
    return true
  }

  /** Drops a run the server forgot, unless a later read of it was applied first. */
  remove(id: string, ticket = ++this.ticket): void {
    if (!this.take(id, ticket)) return
    if (this.runs.delete(id)) this.changed()
  }

  /**
   * Takes every run as a list read with `ticket` gave them: a run missing from it was forgotten, unless a later read of it was applied
   * first. A list read asked before the last one applied changes nothing; this one's ticket is then the floor of every run's reads.
   */
  applyList(list: readonly RunInfo[], ticket: number): void {
    if (ticket < this.floor || ticket < this.listApplied) return
    this.listApplied = ticket
    const seen = new Set<string>()
    for (const r of list) {
      seen.add(r.id)
      if (this.take(r.id, ticket)) this.runs.set(r.id, r)
    }
    for (const id of [...this.runs.keys()]) if (!seen.has(id) && this.take(id, ticket)) this.runs.delete(id)
    // The list answered for every run: a mark of a failure asked before it goes, the run's chain with it, held or not.
    for (const id of [...this.failed.keys()]) if (!seen.has(id) && !this.runs.has(id)) this.take(id, ticket)
    this.changed()
  }

  /** Reads one run now; resolves to it, or null when the server does not have it. A failure is thrown and changes nothing. */
  async read(id: string): Promise<RunInfo | null> {
    return this.readAt(id, ++this.ticket, false)
  }

  private async readAt(id: string, ticket: number, bound: boolean): Promise<RunInfo | null> {
    const run = await (bound ? this.bounded((signal) => this.reader.get(id, signal)) : this.reader.get(id))
    if (run?.record) {
      // A record of a run the server no longer holds: the page that asked
      // gets it, the live runs do not (nothing of it is live), and a run of
      // that id the store held is gone.
      this.remove(id, ticket)
      return run
    }
    if (run) this.apply(run, ticket)
    else this.remove(id, ticket)
    return run && (this.runs.get(id) ?? run)
  }

  /** Reads every run now, however long it takes. A failure is thrown and changes nothing, and the list is read again (listFailedAt). */
  async readAll(): Promise<void> {
    const ticket = ++this.ticket
    let list: RunInfo[]
    try {
      list = await this.reader.list()
    } catch (e) {
      this.listFailedAt(ticket)
      throw e
    }
    this.applyList(list, ticket)
    this.listAnswered(ticket)
  }

  /** Gathers a run to read at the end of the window. */
  schedule(id: string): void {
    this.pending.add(id)
    if (this.timer === undefined) this.timer = setTimeout(() => void this.flush(), this.timings.windowMs)
  }

  /** Reads what the window gathered; a run whose read fails is read again (failedAt). */
  async flush(): Promise<void> {
    this.timer = undefined
    const ids = [...this.pending]
    this.pending.clear()
    if (!ids.length) return
    if (ids.length > RUN_EVENT_LIST_AT) {
      // Each run named is judged by its rows until the list, or a read of it, answers; the list's chain reads them again.
      const ticket = this.ticket + 1
      await this.readAll().catch(() => {
        for (const id of ids) this.markFailed(id, ticket)
      })
      return
    }
    await Promise.all(ids.map((id) => this.readScheduled(id)))
  }

  /** Forgets everything: another token may be another server. Replies still on their way are dropped by their tickets, and no run is read again. */
  clear(): void {
    clearTimeout(this.timer)
    this.timer = undefined
    this.pending.clear()
    for (const r of this.retries.values()) clearTimeout(r.timer)
    this.retries.clear()
    this.failed.clear()
    if (this.listRetry) clearTimeout(this.listRetry.timer)
    this.listRetry = undefined
    this.floor = ++this.ticket
    this.applied.clear()
    this.runs.clear()
    this.changed()
  }

  private async readScheduled(id: string): Promise<void> {
    const ticket = ++this.ticket
    try {
      await this.readAt(id, ticket, true)
    } catch {
      this.failedAt(id, ticket)
    }
  }

  /** Marks `id`'s read with `ticket` as failed, unless a later answer of it, a later failure, or a clear came first; true when marked. */
  private markFailed(id: string, ticket: number): boolean {
    if (ticket < this.floor || ticket < this.listApplied || (this.applied.get(id) ?? 0) > ticket || (this.failed.get(id) ?? 0) > ticket) return false
    const fresh = !this.failed.has(id)
    this.failed.set(id, ticket)
    if (fresh) this.changed()
    return true
  }

  /**
   * A list read with `ticket` failed: unless a later list read answered or the store was cleared, the list is read again after the
   * chain's next wait. One chain: its timer replaced, its wait doubled up to the cap.
   */
  private listFailedAt(ticket: number): void {
    if (ticket < this.floor || this.listApplied > ticket || (this.listRetry && this.listRetry.ticket > ticket)) return
    const prev = this.listRetry
    if (prev) clearTimeout(prev.timer)
    const delay = prev ? Math.min(prev.delay * 2, this.timings.retryMaxMs) : this.timings.retryMs
    this.listRetry = { ticket, delay, timer: setTimeout(() => void this.readAll().catch(() => {}), delay) }
  }

  /** A list read with `ticket` answered: a chain of list reads for a failure asked before it ends. */
  private listAnswered(ticket: number): void {
    if (ticket < this.floor) return
    this.listApplied = Math.max(this.listApplied, ticket)
    if (this.listRetry && this.listRetry.ticket < ticket) {
      clearTimeout(this.listRetry.timer)
      this.listRetry = undefined
    }
  }

  /**
   * A scheduled read of `id` with `ticket` failed: unless a later read or removal of it was applied (or the store cleared), the run is
   * marked so and read again after the chain's next wait. The run's one chain: its timer replaced, its wait doubled up to the cap.
   */
  private failedAt(id: string, ticket: number): void {
    if (!this.markFailed(id, ticket)) return
    const prev = this.retries.get(id)
    if (prev) clearTimeout(prev.timer)
    const delay = prev ? Math.min(prev.delay * 2, this.timings.retryMaxMs) : this.timings.retryMs
    this.retries.set(id, { timer: setTimeout(() => void this.readScheduled(id), delay), delay })
  }

  /** `work` with an abort signal, bounded by the store's read bound: past it the signal aborts and the read is refused. */
  private async bounded<T>(work: (signal: AbortSignal) => Promise<T>): Promise<T> {
    const ctl = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    const bound = new Promise<never>((_, reject) => {
      timer = setTimeout(() => {
        ctl.abort()
        reject(new Error(`no answer within ${this.timings.readMs} ms`))
      }, this.timings.readMs)
    })
    try {
      return await Promise.race([work(ctl.signal), bound])
    } finally {
      clearTimeout(timer)
    }
  }

  /** Marks `id` as answered by `ticket`, unless a later ticket was applied to it; an answer ends its chain of reads again. */
  private take(id: string, ticket: number): boolean {
    if (ticket < this.floor || ticket < this.listApplied || (this.applied.get(id) ?? 0) > ticket) return false
    this.applied.set(id, ticket)
    // An answer asked after the failed read ends the chain; one asked before it says nothing of what came since.
    if ((this.failed.get(id) ?? 0) < ticket) {
      const r = this.retries.get(id)
      if (r) clearTimeout(r.timer)
      this.retries.delete(id)
      this.failed.delete(id)
    }
    return true
  }
}
