import { KIND_SUBJECTS } from '~/utils/brakeman'
import type { ActCame } from './useInboxActs'
import { onceTaken, type ReplyTaken } from '~/utils/reply'
import { decisionIdOf, recentFor, trackKey, unknownWords, type InboxAction, type InboxItem, type RecentEntry } from '~/utils/inbox'

/** What the page says of a ref the server holds nothing by. */
const NOT_HELD = 'Nothing the server holds goes by this name now.'

/**
 * One waiting item, read whole and answered over the workbench's own routes (#1405): the item with its one-at-a-time reads, its DR1
 * record when it names one, the clock its times are read by, this browser's latest action on it with its steps, its feedback, the
 * question an action asks first, and Ask Brakeman. `openRef` gives the ref shown ('' for none) and `openAction` the action a Recent
 * row named (its receipt and attempt, each '' for none); `clear` drops that action from wherever the page keeps it, called when
 * another is taken on the item. It knows no address: the page that shows the item keeps that, and the list. Each answer goes by its
 * operation's own route (useInboxActs; a record's by DecisionRespond, through `record`). The join page reads and sends over its
 * link's lane instead (useJoinDecide).
 */
export function useWaitingItem(openRef: () => string, openAction: () => { receipt: string; attempt: string }, clear: () => void) {
  const inbox = useInbox()
  const live = useAttention()
  const api = useSessions()
  const bk = useBrakeman()
  /** Every send, its outcome and each item's feedback (useInboxActs). */
  const acts = useInboxActs()
  /** The run page's question for Accept anyway and Cancel. */
  const commands = useTaskCommands(() => '')

  /**
   * The open item's DR1 record, when it names one: read whole from DR1's route (useDecisionRecord: one read at a time, ordered by the
   * record's rev, again on its own event and after each of its card's writes), drawn by DR1's card. Its rev moving (an answer recorded,
   * applied) reads the item and the list again, so what waits and where it stands follow.
   */
  const record = useDecisionRecord(() => decisionIdOf(openRef()))
  watch(
    () => [record.decision.value?.id, record.decision.value?.rev, record.decision.value?.state],
    (now, was) => {
      if (!was?.[0] || now[0] !== was[0]) return
      void readItem()
      void inbox.changed()
    },
  )
  /** The clock DR1's card reads its times by. */
  const now = ref(Date.now())
  let tick: number | undefined
  onMounted(() => (tick = window.setInterval(() => (now.value = Date.now()), 5000)))
  onBeforeUnmount(() => window.clearInterval(tick))

  /** The open item as last read whole; null before it is read, or when it names nothing the server holds (`missing`). */
  const item = ref<InboxItem | null>(null)
  const missing = ref('')
  /** The server holds nothing by the ref now, which no failed read says. */
  const gone = computed(() => missing.value === NOT_HELD)
  /** The feedback of the item shown, and only of it: an action under way, or its refusal, on another item is that item's. */
  const shownFeedback = computed(() => (item.value ? acts.feedback.value[item.value.ref] : undefined))
  const busy = computed(() => shownFeedback.value?.busy ?? '')
  const refusal = computed(() => shownFeedback.value?.words ?? '')
  /**
   * The open item's reads: one in flight, at most one queued behind it however often the list is read again, so a read that answers is
   * drawn even while the list keeps changing faster than an item is read. Only another item (`openRef` changed, `opened`) drops what
   * an earlier item's read brings back, and its own read starts at once. Resolves once a read started after the call has answered.
   */
  let opened = 0
  let reader: { opened: number; again: boolean; done: Promise<void> } | null = null
  function readItem(): Promise<void> {
    if (reader && reader.opened === opened) {
      reader.again = true
      return reader.done
    }
    const l = { opened, again: false, done: Promise.resolve() }
    l.done = (async () => {
      try {
        do {
          l.again = false
          await readOnce(l.opened)
        } while (l.again && l.opened === opened)
      } finally {
        if (reader === l) reader = null
      }
    })()
    reader = l
    return l.done
  }
  async function readOnce(n: number) {
    const r = openRef()
    if (!r) {
      item.value = null
      missing.value = ''
      return
    }
    try {
      const it = await api.inboxItem(r)
      if (n !== opened) return
      item.value = it
      missing.value = ''
    } catch (e) {
      if (n !== opened) return
      item.value = null
      missing.value = (e as { status?: number }).status === 404 ? NOT_HELD : (e as Error).message
    }
  }
  watch(openRef, (r) => {
    // Another item: the one shown goes until the new one is read, so nothing drawn for one is pressed for the other.
    opened++
    if (item.value && item.value.ref !== r) item.value = null
    missing.value = ''
    void readItem()
  }, { immediate: true })
  // The list read again (an event, the stream's return): the open item is read again too (coalesced), so a choice already made
  // elsewhere is gone.
  watch(() => [inbox.state.value.items, inbox.state.value.total], () => {
    if (openRef() && !acts.pending(openRef())) void readItem()
  })

  /** This browser's action on the open item (the one a Recent row named, else the latest), and its steps as last read. */
  const latest = computed<RecentEntry | undefined>(() => recentFor(inbox.state.value.recent, openRef(), openAction()))
  const delivery = computed(() => (latest.value ? inbox.state.value.tracks[trackKey(latest.value)] : undefined))
  /**
   * An action this browser sent whose outcome nobody confirmed (no receipt came: a transport failure, a reply lost, an owner that
   * never confirms, a page reloaded while it was out), and the server's track has not recorded it either: the card says so and offers
   * to read again, never to send again by itself. A comment's (kept in no recent entry) is said by its feedback.
   */
  const unknown = computed(() => shownFeedback.value?.unknown || unknownWords(latest.value, delivery.value, !!latest.value && out(latest.value)))
  /** Whether this action's request is still out from this page (its item's feedback names it, busy). */
  function out(e: RecentEntry): boolean {
    const f = acts.feedback.value[e.ref]
    return !!f?.busy && f.receipt === e.receipt && (f.attempt ?? '') === (e.attempt ?? '')
  }
  async function reread() {
    const e = latest.value
    if (e) await inbox.live.trackNow(e)
    await readItem()
  }

  /**
   * Ask Brakeman to explain the item's subject, at once, where the server has Brakeman and explains that kind (issue 993, F3): the
   * request's id is said in a toast with a link to it on Brakeman's page; a refusal in the server's words. The page stays where it is.
   */
  const askBrakeman = computed(() => {
    const it = item.value
    if (bk.available.value !== true || !it) return undefined
    const kind = it.subject.slice(0, it.subject.indexOf(':'))
    if (!(KIND_SUBJECTS.explain?.kinds ?? []).includes(kind)) return undefined
    return it.subject
  })
  const askingBrakeman = ref(false)
  const asker = useAskBrakeman()
  async function askAbout(subject: string) {
    if (askingBrakeman.value) return
    askingBrakeman.value = true
    try {
      await asker.tell({ kind: 'explain', subjects: [subject] })
    } finally {
      askingBrakeman.value = false
    }
  }

  /** The run page's question for Accept anyway and Cancel (useTaskCommands.question); Withdraw's own. */
  function confirmQuestion(a: InboxAction): { title: string; detail: string } {
    const m = /\/api\/runs\/([^/]+)\/tasks\/([^/]+)\//.exec(a.route)
    if (m && (a.name === 'accept' || a.name === 'cancel')) {
      const t = live.runOf(m[1]!)?.tasks?.find((x) => x.id === m[2]) ?? { id: m[2]!, state: 'failed' as const, attempts: 0 }
      return commands.question(t, a.name)
    }
    return { title: `${a.label}?`, detail: a.scope }
  }

  /**
   * Does one action through its own operation's route (useInboxActs: its receipt kept in this browser's recent list before the reply
   * comes back, its one outcome decided there). The action names the item it was drawn for: one pressed for an item no longer shown
   * does nothing. Whatever item is shown when it comes back is read once more before this answers what the send came to (nothing when
   * nothing was sent for it): one read begun then, however long others go on asking for more; the list follows by itself.
   */
  async function act(ref: string, a: InboxAction, text?: string, taken?: ReplyTaken): Promise<ActCame['how'] | undefined> {
    const it = item.value
    if (!it || it.ref !== ref || acts.pending(ref)) {
      taken?.('held')
      return
    }
    // Opened from Recent on an earlier action: the card shows this one's steps from now on.
    if (openAction().receipt) clear()
    // The typed line's field hears what became of it from the action (#654); one that never went changes nothing, and a word the
    // action could not give (a failure before its answer was made) is read off what came.
    const told = onceTaken(taken)
    const came = await acts.act(it, a, text, told)
    told(!came ? 'held' : came.how === 'confirmed' || came.how === 'unconfirmed' ? 'sent' : 'refused')
    // A read begun before the answer came back may land after this one: another follows it.
    if (reader) reader.again = true
    await readOnce(opened)
    void inbox.changed()
    return came?.how
  }

  /**
   * Comment on the ticket a run of the item was launched from: Dispatch's comment operation; for the item shown, or not at all. `taken`
   * says at once whether it goes: an action under way on the item sends nothing, and the card keeps the draft.
   */
  async function comment(ref: string, ticket: string, body: string, taken?: (sent: boolean) => void) {
    const it = item.value
    if (it?.ref !== ref || acts.pending(ref)) {
      taken?.(false)
      return
    }
    taken?.(true)
    await acts.comment(it, ticket, body)
  }

  return { item, missing, gone, record, now, latest, delivery, busy, refusal, unknown, out, act, comment, reread, confirmQuestion, askBrakeman, askingBrakeman, askAbout }
}
