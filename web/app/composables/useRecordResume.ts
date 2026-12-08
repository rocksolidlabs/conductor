import { resumeDestination, resumeFailure } from '~/utils/history'

/** How a resume from a record ended for the place that asked: started (its page opened), sent on to the record's page, or refused there. */
export type RecordResumeEnd = 'started' | 'record' | 'refused'

/**
 * A resume from a session's record as the palette, the welcome and the sidebar's Exited ask it, once the person said yes (History's
 * rule: a resume asks first). Started: "<name> resumed" and the new session's page. An outcome not known or still pending, and a refusal
 * only the record's page asks about in full (the launch's variables, a lost record's second yes): said, and the record's page opened,
 * which asks there. Any other refusal: "<name> did not resume" with the route's words, and nothing opened. Never sends withoutEnv or
 * confirmLost.
 *
 * One of a batch (`batch`, Resume all, #1213) opens nothing: started says nothing of its own (the batch says how many in one line), a
 * refusal says the single Resume's words, and an outcome not known or pending says its title alone, its record not opened.
 */
export function useRecordResume(o: { go: (to: string) => void }) {
  const history = useHistory()
  const msg = useLine()

  async function resume(id: string, label: string, batch = false): Promise<RecordResumeEnd> {
    const record = `/history/sessions/${encodeURIComponent(id)}`
    try {
      const r = await history.resumeRecord(id)
      if (batch) return 'started'
      const to = resumeDestination(r)
      // The new session's page shows that it resumed; what the route noted of how (started anew, without its variables) it does not.
      if (r.notice) msg.add({ title: `${label} resumed`, description: r.notice, icon: 'i-lucide-history', color: 'neutral' })
      if (to) o.go(to.to)
      return 'started'
    } catch (e) {
      // An unknown or pending outcome is said as such, never as "did not resume", and its record opens: its receipts say how it ended.
      // A question only the record's page asks in full (the launch's variables, a lost record's second yes): that page, saying why.
      const f = resumeFailure(e, { unknown: 'its record, opened now, keeps the receipt that says whether it did', pending: 'Its record, opened now, keeps the receipt that says how it ends.' })
      const failed = f.outcome === 'refused' || f.outcome === 'failed'
      const title = failed ? `${label} did not resume` : `${label}: ${f.title.charAt(0).toLowerCase()}${f.title.slice(1)}`
      msg.add({ title, description: batch && !failed ? undefined : f.description, icon: f.icon, color: f.color })
      if (!batch && (f.outcome === 'unknown' || f.outcome === 'pending' || f.code === 'env_not_kept' || f.code === 'lost_unconfirmed')) {
        o.go(record)
        return 'record'
      }
      return 'refused'
    }
  }

  return { resume }
}
