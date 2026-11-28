import type { RecipientPick } from '~/utils/crews'

/** How many runs the tab keeps a pick and a line for: past it the one used least lately goes. */
export const RUN_RECIPIENTS_MAX = 30

interface Kept {
  pick: RecipientPick
  text: string
  /** A send from the run's bar is under way: a bar drawn again for the run sends nothing until it is answered. */
  sending?: boolean
  used: number
}

/**
 * Who gets the next line from a run's message bar, and the line begun, kept for each run for the tab's life (in the app's state, not
 * the page's storage): a trip to a member and back loses neither, and a reload forgets both, as before. `pick` is null while `All` is
 * on (broadcastSelection). A send under way is kept with them, so a bar drawn again for the run shows it and cannot send the
 * line a second time. At most RUN_RECIPIENTS_MAX runs are kept.
 */
export function useRunRecipients(runId: Ref<string> | ComputedRef<string>) {
  const kept = useState<Record<string, Kept>>('runRecipients', () => ({}))
  let tick = 0
  function entry(id = runId.value): Kept {
    return kept.value[id] ?? { pick: null, text: '', used: 0 }
  }
  function put(patch: Partial<Omit<Kept, 'used'>>, id = runId.value) {
    const next = { ...kept.value, [id]: { ...entry(id), ...patch, used: Date.now() + tick++ / 1000 } }
    const ids = Object.keys(next)
    if (ids.length > RUN_RECIPIENTS_MAX) {
      ids.sort((a, b) => next[a]!.used - next[b]!.used)
      for (const id of ids.slice(0, ids.length - RUN_RECIPIENTS_MAX)) delete next[id]
    }
    kept.value = next
  }
  const pick = computed<RecipientPick>({
    get: () => entry().pick,
    set: (p) => put({ pick: p }),
  })
  const text = computed<string>({
    get: () => entry().text,
    set: (t) => put({ text: t }),
  })
  /** A line sent from run's bar was taken: its kept line goes only while it is still that line, never one begun since. */
  function sentLine(run: string, line: string) {
    if (kept.value[run]?.text === line) put({ text: '' }, run)
  }
  /** Whether a send from this run's bar is under way. */
  const sending = computed<boolean>(() => !!entry().sending)
  /** A send from run's bar began (on) or was answered or failed (off). */
  function sendUnderWay(run: string, on: boolean) {
    put({ sending: on }, run)
  }
  return { pick, text, sentLine, sending, sendUnderWay }
}
