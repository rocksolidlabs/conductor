import type { ListedSession, SessionSummary } from './history'

// The one read of the ended sessions (#1213): the start screen's "Pick up where you left off" and the sidebar's Exited draw the same
// rows (welcomeResumeRows) from it. Pure: the composable (useEndedSessions.ts) reads and watches, these decide.

/**
 * How long one read of the records may take before it counts as failed: past it the read is given up on, so a request that never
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

/**
 * The reads of the records: one in flight and one queued behind it, so a burst of changes costs two reads; each given up past
 * `waitMs`; a reset drops what a read sent before it brings back. `apply` gets the records, or [] for a read that failed (a history
 * that is off, no token): the places that draw them then draw nothing more than before.
 */
export class EndedReads {
  private running: Promise<void> | null = null
  private again = false
  private generation = 0
  /** How many reads were sent, for the tests. */
  reads = 0

  constructor(
    private readonly read: () => Promise<SessionSummary[]>,
    private readonly apply: (records: SessionSummary[]) => void,
    private readonly waitMs = ENDED_READ_WAIT_MS,
  ) {}

  /** Reads again: one read in flight, one queued behind it; resolves once the reads asked so far have answered. */
  changed(): Promise<void> {
    if (this.running) {
      this.again = true
      return this.running
    }
    this.running = (async () => {
      do {
        this.again = false
        await this.once()
      } while (this.again)
    })().finally(() => {
      this.running = null
    })
    return this.running
  }

  /** Another workbench token: nothing read through the old one is applied. */
  reset(): void {
    this.generation++
    this.apply([])
  }

  private async once(): Promise<void> {
    const gen = this.generation
    this.reads++
    let got: SessionSummary[] = []
    try {
      got = await this.bounded(this.read())
    } catch {
      got = []
    }
    if (gen === this.generation) this.apply(got)
  }

  private bounded<T>(p: Promise<T>): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      const t = setTimeout(() => reject(new Error('the records did not answer')), this.waitMs)
      p.then(
        (v) => {
          clearTimeout(t)
          resolve(v)
        },
        (e) => {
          clearTimeout(t)
          reject(e)
        },
      )
    })
  }
}
