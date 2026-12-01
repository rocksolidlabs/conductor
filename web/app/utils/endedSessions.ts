import type { ListedSession, SessionSummary } from './history'

// The one read of the ended sessions (#1213): the start screen's "Pick up where you left off" and the sidebar's Exited draw the same
// rows (welcomeResumeRows) from it. Pure: the composable (useEndedSessions.ts) reads and watches, these decide.

/**
 * How long one read of the records may take before it counts as failed: past it the request is aborted, so a request that never
 * answers never holds every later read behind it. It only bounds a hang: the route answers in milliseconds.
 */
export const ENDED_READ_WAIT_MS = 20_000

/**
 * What of the sessions the server lists decides the list of ended sessions: each one's id, whether it ended, the conversation it
 * holds and the session it resumed. It changes when a session starts, ends, leaves the list (its ten minutes after its end) or takes
 * up a conversation; a session's other changes (its turns, its viewers) leave it as it is, so they read nothing.
 */
export function listedKey(sessions: readonly ListedSession[]): string {
  return sessions
    .map((s) => [s.id, s.status === 'exited' || s.status === 'stopped' ? 'e' : 'r', s.agentSession?.id ?? '', s.resumedFrom ?? ''].join(' '))
    .sort()
    .join('\n')
}

/**
 * The records with the ends the server's list told before the records did (#1213): a session ends, the list says so at once, and the
 * record may be read before its end is written into it. Such a record takes the end the list told (`ends`, by session id), so that
 * the row stays where it is when the session leaves the list ten minutes later, before the read that follows answers.
 */
export function withListedEnds(records: readonly SessionSummary[], ends: ReadonlyMap<string, string>): SessionSummary[] {
  return records.map((r) => (!r.endedAt && !r.lostAt && ends.has(r.id) ? { ...r, endedAt: ends.get(r.id) } : r))
}

/** The first wait before a failed read is asked again, doubled at each failure up to the most. */
export const ENDED_RETRY_FIRST_MS = 1000
export const ENDED_RETRY_MOST_MS = 30_000

/** Whether a read's error is the server's answer that it keeps no history (404 `history_unavailable`): an answer, not a failure. */
export function historyOff(e: unknown): boolean {
  const a = e as { status?: number; code?: string } | null
  return a?.status === 404 && a.code === 'history_unavailable'
}

export interface EndedReadsOptions {
  /** A read's bound: past it the request is aborted. */
  waitMs?: number
  retryFirstMs?: number
  retryMostMs?: number
  /** Whether a read may go now (a workbench token held); a read asked while not is not sent. */
  ready?: () => boolean
}

/**
 * The reads of the records (#1213). One request in flight, in truth: each read has its own abort signal, aborted at its bound
 * (`waitMs`) and by a reset, and the next starts only once the one before has ended; one more is queued behind it, so a burst of
 * changes costs two reads. `apply` gets the records of a read that answered, and [] for the answer that the server keeps no history
 * (historyOff) and at a reset. A read that FAILED (an error, or its bound) applies nothing, so what the last read that answered
 * showed stays, and is asked again after `retryFirstMs`, doubling up to `retryMostMs`: one chain, ended by a read that answers, a
 * reset, or the last place that shows the list going (`show`). A place that shows the list again while the last read failed reads at once.
 *
 * A record forgotten (`forget`: its delete succeeded) leaves what is shown at once, and no answer of a read sent before the delete
 * brings it back: such an answer is applied without it. The answer of a read sent after it is the server's own word, applied as it
 * is, and the id is kept no longer; a reset forgets the ids too.
 */
export class EndedReads {
  private running: Promise<void> | null = null
  private again = false
  private generation = 0
  private request: AbortController | null = null
  private retry: ReturnType<typeof setTimeout> | undefined
  private delay: number
  private shown = 0
  private failing = false
  /** What was applied last, so that a forgotten record can leave it at once. */
  private shownRecords: SessionSummary[] = []
  /** How many reads were sent when each record was forgotten: an answer of a read sent by then is applied without it. */
  private forgotten = new Map<string, number>()
  private readonly waitMs: number
  private readonly retryFirstMs: number
  private readonly retryMostMs: number
  private readonly ready: () => boolean
  /** How many reads were sent, and how many requests are open now, for the tests. */
  reads = 0
  open = 0

  /** How many forgotten records are remembered, for the tests: those forgotten since the last read sent after them answered. */
  get forgottenKept(): number {
    return this.forgotten.size
  }

  constructor(
    private readonly read: (signal: AbortSignal) => Promise<SessionSummary[]>,
    private readonly apply: (records: SessionSummary[]) => void,
    o: EndedReadsOptions = {},
  ) {
    this.waitMs = o.waitMs ?? ENDED_READ_WAIT_MS
    this.retryFirstMs = o.retryFirstMs ?? ENDED_RETRY_FIRST_MS
    this.retryMostMs = o.retryMostMs ?? ENDED_RETRY_MOST_MS
    this.ready = o.ready ?? (() => true)
    this.delay = this.retryFirstMs
  }

  /** A place shows the list; the function returned says it no longer does. The last one going ends the retries. */
  show(): () => void {
    this.shown++
    if (this.failing && this.retry === undefined) void this.changed()
    let done = false
    return () => {
      if (done) return
      done = true
      if (--this.shown === 0) this.stopRetry()
    }
  }

  /** Reads again: one read in flight, one queued behind it; resolves once the reads asked so far have ended. */
  changed(): Promise<void> {
    this.stopRetry()
    if (!this.ready()) return Promise.resolve()
    if (this.running) {
      this.again = true
      return this.running
    }
    this.running = (async () => {
      do {
        this.again = false
        await this.once()
      } while (this.again && this.ready())
    })().finally(() => {
      this.running = null
    })
    return this.running
  }

  /** Another workbench token: the read under way is aborted, the retries end, nothing read through the old token is applied. */
  reset(): void {
    this.generation++
    this.request?.abort()
    this.stopRetry()
    this.failing = false
    this.delay = this.retryFirstMs
    this.forgotten.clear()
    this.publish([])
  }

  /** A record whose delete succeeded: off what is shown now, and off every answer of a read sent before now. */
  forget(id: string): void {
    this.forgotten.set(id, this.reads)
    if (this.shownRecords.some((r) => r.id === id)) this.publish(this.shownRecords.filter((r) => r.id !== id))
  }

  private publish(records: SessionSummary[]) {
    this.shownRecords = records
    this.apply(records)
  }

  private stopRetry() {
    if (this.retry !== undefined) clearTimeout(this.retry)
    this.retry = undefined
  }

  private async once(): Promise<void> {
    const gen = this.generation
    const request = new AbortController()
    this.request = request
    const sent = ++this.reads
    this.open++
    const bound = setTimeout(() => request.abort(new Error('the records did not answer')), this.waitMs)
    let outcome: { records: SessionSummary[] } | { off: true } | { failed: true }
    try {
      outcome = { records: await untilAborted(this.read(request.signal), request.signal) }
    } catch (e) {
      outcome = !request.signal.aborted && historyOff(e) ? { off: true } : { failed: true }
    } finally {
      clearTimeout(bound)
      this.open--
      if (this.request === request) this.request = null
    }
    if (gen !== this.generation) return
    if ('failed' in outcome) {
      this.failing = true
      if (this.shown > 0 && !this.again) {
        const wait = this.delay
        this.delay = Math.min(this.delay * 2, this.retryMostMs)
        this.retry = setTimeout(() => {
          this.retry = undefined
          void this.changed()
        }, wait)
      }
      return
    }
    this.failing = false
    this.delay = this.retryFirstMs
    const got = 'off' in outcome ? [] : outcome.records
    // Forgotten before this read was sent: off its answer. Forgotten before an earlier one: this answer is the server's word.
    this.publish(got.filter((r) => (this.forgotten.get(r.id) ?? 0) < sent))
    for (const [id, at] of this.forgotten) if (at < sent) this.forgotten.delete(id)
  }
}

/** A read's promise, ended by its signal's abort (a request that heeds the signal ends then too). */
function untilAborted<T>(p: Promise<T>, signal: AbortSignal): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const aborted = () => reject(signal.reason)
    if (signal.aborted) return aborted()
    signal.addEventListener('abort', aborted, { once: true })
    p.then(
      (v) => {
        signal.removeEventListener('abort', aborted)
        resolve(v)
      },
      (e) => {
        signal.removeEventListener('abort', aborted)
        reject(e)
      },
    )
  })
}
