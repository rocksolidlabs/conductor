import { effectScope, getCurrentScope, onScopeDispose, watch } from 'vue'
import { WELCOME_RESUME_READ, welcomeResumeRows, type SessionSummary } from '~/utils/history'
import { EndedReads, listedKey, withListedEnds, type EndedReadsOptions } from '~/utils/endedSessions'

let reads: EndedReads | undefined
/** The app's own scope for what the first caller installs once: the watchers live as long as the app, not as the page that started them. */
let appScope: ReturnType<typeof effectScope> | undefined
/** The reads' waits, for the tests: set before the first call. */
let options: EndedReadsOptions = {}

/**
 * The sessions there are to pick up, for the whole app (#1213): one read of the newest records (`WELCOME_RESUME_READ`), shared by the
 * start screen's "Pick up where you left off" and the sidebar's Exited, which both draw `offer` (welcomeResumeRows over the records
 * and the sessions the server lists), so the two never differ. Read once at the first use, and again when what the server lists
 * changes in a way that changes the list (listedKey: a start, an end, a session leaving after its ten minutes), when the app's
 * stream of events connects again (`useAttention().connected` turning true: one return, one read), when the token changes and after
 * a record is forgotten (`changed`). One request in flight and one queued, each aborted at its bound; a read that fails keeps what
 * the last answer showed and is asked again, backing off, while a place that called this in a component (or any effect scope) is
 * still there (EndedReads). The SPA has no server rendering (nuxt.config's `ssr: false`), so this runs in the app alone.
 */
export function useEndedSessions() {
  const records = useState<SessionSummary[]>('endedRecords', () => [])
  /** The ends the server's list told, by session id (withListedEnds). */
  const ends = useState<Map<string, string>>('endedEnds', () => new Map())
  const attention = useAttention()
  const admin = useWorkbenchToken()
  const history = useHistory()

  if (!reads) {
    const r = new EndedReads(
      (signal) => history.sessions(WELCOME_RESUME_READ, signal),
      (got) => (records.value = got),
      { ...options, ready: () => !!admin.token.value },
    )
    reads = r
    appScope ??= effectScope(true)
    appScope.run(() => {
      watch(
        () => listedKey(attention.sessions.value),
        () => void r.changed(),
      )
      // The stream back after a break: what changed meanwhile may not change the list's key (a record forgotten, a read that failed).
      watch(
        () => attention.connected.value,
        (now, before) => {
          if (now && !before) void r.changed()
        },
      )
      watch(
        () => attention.sessions.value.filter((s) => (s.status === 'exited' || s.status === 'stopped') && s.endedAt),
        (ended) => {
          const missing = ended.filter((s) => ends.value.get(s.id) !== s.endedAt)
          if (!missing.length) return
          const next = new Map(ends.value)
          for (const s of missing) next.set(s.id, s.endedAt!)
          // Kept for the sessions the records or the list still name.
          const named = new Set([...records.value.map((x) => x.id), ...attention.sessions.value.map((x) => x.id)])
          for (const id of next.keys()) if (!named.has(id)) next.delete(id)
          ends.value = next
        },
        { immediate: true },
      )
      watch(
        () => admin.token.value,
        () => {
          r.reset()
          void r.changed()
        },
      )
    })
    void r.changed()
  }
  // A place that shows the list: while one is there, a read that failed is asked again.
  if (getCurrentScope()) onScopeDispose(reads.show())

  const offer = computed(() => welcomeResumeRows(withListedEnds(records.value, ends.value), attention.sessions.value))
  return { offer, changed: endedSessionsChanged }
}

/** Reads the ended sessions again, once they are read at all: one read in flight and one queued. */
export function endedSessionsChanged(): Promise<void> {
  return reads?.changed() ?? Promise.resolve()
}

/**
 * A record whose delete succeeded (#1213): its row leaves the start screen's list and the sidebar's Exited at once, no answer of a
 * read sent before the delete brings it back (EndedReads.forget), and the list is read again for the next ended session.
 */
export function endedSessionForgotten(id: string): Promise<void> {
  reads?.forget(id)
  return endedSessionsChanged()
}

/** The tests' own start: the reads made again on the next call, with `o`'s waits. Never called by the app. */
export function endedSessionsForTest(o: EndedReadsOptions = {}): EndedReads | undefined {
  const before = reads
  appScope?.stop()
  appScope = undefined
  reads = undefined
  options = o
  return before
}
