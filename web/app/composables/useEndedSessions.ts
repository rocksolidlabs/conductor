import { effectScope, watch } from 'vue'
import { WELCOME_RESUME_READ, welcomeResumeRows, type SessionSummary } from '~/utils/history'
import { EndedReads, listedKey, withListedEnds } from '~/utils/endedSessions'

let reads: EndedReads | undefined
/** The app's own scope for what the first caller installs once: the watchers live as long as the app, not as the page that started them. */
let appScope: ReturnType<typeof effectScope> | undefined

/**
 * The sessions there are to pick up, for the whole app (#1213): one read of the newest records (`WELCOME_RESUME_READ`), shared by the
 * start screen's "Pick up where you left off" and the sidebar's Exited, which both draw `offer` (welcomeResumeRows over the records
 * and the sessions the server lists), so the two never differ. Read once at the first use, and again when what the server lists
 * changes in a way that changes the list (listedKey: a start, an end, a session leaving after its ten minutes), when the token
 * changes and after a record is forgotten (`changed`); one read in flight and one queued (EndedReads). A read that fails offers
 * nothing.
 */
export function useEndedSessions() {
  const records = useState<SessionSummary[]>('endedRecords', () => [])
  /** The ends the server's list told, by session id (withListedEnds). */
  const ends = useState<Map<string, string>>('endedEnds', () => new Map())
  const attention = useAttention()
  const admin = useWorkbenchToken()
  const history = useHistory()

  if (import.meta.client && !reads) {
    const r = new EndedReads(
      () => history.sessions(WELCOME_RESUME_READ),
      (got) => (records.value = got),
    )
    reads = r
    appScope ??= effectScope(true)
    appScope.run(() => {
      watch(
        () => listedKey(attention.sessions.value),
        () => void r.changed(),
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

  const offer = computed(() => welcomeResumeRows(withListedEnds(records.value, ends.value), attention.sessions.value))
  return { offer, changed: endedSessionsChanged }
}

/** Reads the ended sessions again (a record forgotten), once they are read at all: one read in flight and one queued. */
export function endedSessionsChanged(): Promise<void> {
  return reads?.changed() ?? Promise.resolve()
}
