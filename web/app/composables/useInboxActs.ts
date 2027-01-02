import { isStale } from '~/utils/brakemanCards'
import { DispatchOrder } from '~/utils/dispatchOrder'
import { choiceReply, replyFailure, ReplyError, replyOutcomeOf, type ReplyTaken } from '~/utils/reply'
import { CommandRefused, commandBody, mintCommandId, sendCommand, type Receipt, type TaskCommand } from '~/utils/tasks'
import { ApiError } from './useApi'
import type { DispatchReceipt, LaunchReply } from './useDispatch'
import {
  answerFailure,
  mintRequestId,
  movedOnWords,
  planIdOf,
  receiptFailure,
  recheckStands,
  refParts,
  UNCONFIRMED,
  whereToAnswer,
  type DeliveryStep,
  type InboxAction,
  type InboxItem,
  type RecentEntry,
} from '~/utils/inbox'
import { dispatchFailureWords } from './useDispatchOps'
import type { InboxLive } from './useInbox'
import type { AnswerOutcome } from './useQuickReply'
import type { RunInfo, SessionInfo } from './useSessions'

/**
 * What the decision page shows of the action under way or last taken on one item, kept by the item's ref and naming the action it
 * belongs to (its receipt and request id): a write that comes back for an action the item no longer holds (another taken on it
 * since) changes nothing, and nothing of one item's action is ever drawn on another's controls.
 */
export interface ActFeedback {
  receipt: string
  attempt?: string
  /** The action's label while its request is out; '' once what became of it is known. */
  busy: string
  /** Its refusal by a receipt, or why nothing was sent, in words; '' for none. */
  words: string
  /** A send kept in no recent entry (a comment, a run's stop) whose outcome is unknown, in words; '' otherwise. */
  unknown: string
}

/** Each item's feedback, by the item's ref. */
export type ActsFeedback = Record<string, ActFeedback>

/** A session as an answer needs it: its kind picks the transport (a hosted session's goes through the hosted relay). */
export type SessionKnown = Pick<SessionInfo, 'id' | 'kind' | 'name' | 'way'>

/** How the page's sends go out; each rejects with what the operation's owner said (a ReplyError, a CommandRefused) or the failure. */
export interface ActSends {
  /** The session an answer goes to, its kind known; null when it cannot be known now (nothing is sent then). */
  session: (id: string) => Promise<SessionKnown | null>
  answer: (s: SessionKnown, what: { input: string } | { text: string }, o: { question: string; reqId: string; sent?: () => void }) => Promise<AnswerOutcome>
  command: (run: string, task: string, name: TaskCommand, o: { expectedRevision?: number; commandId: string }) => Promise<unknown>
  /**
   * Check again of the candidate (its attempt and commit) through the recheck route of `run`, the candidate's own; a refusal is a
   * RecheckRefused, naming the run of the chain the route took it to (sendRecheck).
   */
  recheck: (run: string, task: string, o: { expectedRevision?: number; commandId: string; attempt: number; commit: string }) => Promise<unknown>
  plan: (a: InboxAction, id: string, o: { what: string; expectedRev?: number; opId: string }) => Promise<unknown>
  /** Stops the run (a check's third answer). */
  stop: (run: string) => Promise<unknown>
  comment: (ticket: string, body: string, opId: string) => Promise<unknown>
  /**
   * The words of a stale refusal (the run, the revision moved on), read from what the item is now; `at`, for a Check again, is the run
   * the route refused it in, as its refusal names it.
   */
  movedOn: (it: InboxItem, a: InboxAction, at?: string) => Promise<string>
}

/** What a send came to: the four outcomes (sent is the time before one of the other three), or nothing sent at all. */
export type ActCame = { how: 'confirmed' } | { how: 'refused'; words: string } | { how: 'unconfirmed'; words?: string } | { how: 'not_sent'; words: string }

/**
 * The session an answer to a question of session `id` goes to, its kind known before anything is sent: the stream's listing when it
 * holds the session, else the session read by its id (the item can be read before the stream's first snapshot comes); null when
 * neither knows it.
 */
export async function sessionFor(listed: readonly SessionKnown[], id: string, read: (id: string) => Promise<SessionKnown>): Promise<SessionKnown | null> {
  const s = listed.find((x) => x.id === id)
  if (s) return s
  try {
    return await read(id)
  } catch {
    return null
  }
}

const NOT_SENT_BUSY = 'Not sent: a reply from this tab is already on its way to this session, or this tab answered this question already.'
const NOT_SENT_SESSION = "Not sent: the session could not be read, so this page cannot tell how to reach it. Read again, or answer in the session's terminal."

/**
 * Every send of the decision page (docs/plans/decision-inbox.md, PR-2, "Acting"): a question's answer, a task's command, a plan's
 * approval, its start (approved and started in one act, #1358) or withdrawal, a comment on a ticket. One outcome for each, decided here and nowhere else, of four (useInbox, "What the
 * page knows of an answer"): sent (the request out), confirmed by a receipt, refused by a receipt (the owner's own refusal, with its
 * words, whatever the track says of the item), or unknown (a transport failure, a reply lost or with no receipt): never a refusal
 * for an unknown. A request that never left the browser is no send: its recent entry goes, and the item says why. What the steps
 * say past that (recorded, validated, resumed, whether they are final) is the server's track's (useInbox), never the send's.
 */
export class InboxActs {
  private fb: ActsFeedback = {}

  constructor(
    private live: Pick<InboxLive, 'remember' | 'forget' | 'outcome' | 'trackNow'>,
    private sends: ActSends,
    private apply: (f: ActsFeedback) => void = () => {},
    private ids: { request: () => string; command: () => string } = { request: mintRequestId, command: mintCommandId },
    private now: () => number = Date.now,
  ) {}

  get feedback(): ActsFeedback {
    return this.fb
  }

  /** Whether an action on the item is out: one at a time per item. */
  pending(ref: string): boolean {
    return !!this.fb[ref]?.busy
  }

  /**
   * Does action `a` on item `it` (a typed line in `text`, whose field is told what became of it through `taken`); null when nothing
   * is done (one is out on the item, or no route fits).
   */
  act(it: InboxItem, a: InboxAction, text?: string, taken?: ReplyTaken): Promise<ActCame | null> {
    // A DR1 record is answered through DR1's own card (DecisionRespond), never here.
    if (this.pending(it.ref) || it.kind === 'decision') return Promise.resolve(null)
    if (a.name === 'answer') return this.answer(it, a, text, taken)
    if (a.name === 'retry' || a.name === 'accept' || a.name === 'cancel' || a.name === 'recheck') return this.command(it, a)
    if (a.name === 'approve' || a.name === 'start' || a.name === 'withdraw') return this.plan(it, a)
    if (a.name === 'stop') return this.stop(it, a)
    return Promise.resolve(null)
  }

  /** Comments on the ticket a run of the item was launched from: kept in no recent entry (it has no track), its outcome said in place. */
  async comment(it: InboxItem, ticket: string, body: string): Promise<ActCame | null> {
    if (this.pending(it.ref)) return null
    const opId = this.ids.command()
    return this.send(null, it.ref, { receipt: `comment:${opId}` }, 'Comment', async (sent) => {
      sent()
      try {
        await this.sends.comment(ticket, body, opId)
        return { how: 'confirmed' }
      } catch (e) {
        if (receiptFailure(e) === 'refused') return { how: 'refused', words: `Not commented: ${dispatchFailureWords(e)}` }
        return { how: 'unconfirmed', words: 'Your comment went, and no receipt came back to say whether Dispatch took it: its ticket shows whether it is there; comment again only if it is not.' }
      }
    })
  }

  /** Stops the item's run: kept in no recent entry either, for a stop has no receipt; the run's own state says what became of it. */
  private stop(it: InboxItem, a: InboxAction): Promise<ActCame | null> {
    const run = /\/api\/runs\/([^/]+)\/stop$/.exec(a.route)?.[1]
    if (!run) return Promise.resolve(null)
    return this.send(null, it.ref, { receipt: `stop:${this.ids.command()}` }, a.label, async (sent) => {
      sent()
      try {
        await this.sends.stop(run)
        return { how: 'confirmed' }
      } catch (e) {
        if (e instanceof ApiError && e.status < 500) return { how: 'refused', words: `Not stopped: ${e.message}` }
        return { how: 'unconfirmed', words: 'The stop went, and no answer came back to say whether the run stopped. Read again to see what the server knows now.' }
      }
    })
  }

  private answer(it: InboxItem, a: InboxAction, text?: string, taken?: ReplyTaken): Promise<ActCame> {
    const reqId = this.ids.request()
    const entry: RecentEntry = { ref: it.ref, receipt: a.expect, attempt: reqId, at: this.now(), title: it.title, label: text === undefined ? a.label : 'A line' }
    return this.send(
      entry,
      it.ref,
      entry,
      a.label,
      async (sent) => {
        // The session's kind first: nothing goes while it is not known (a hosted session's answer goes through its relay).
        const s = await this.sends.session(refParts(it.ref).a)
        if (!s) {
          taken?.('refused')
          return { how: 'not_sent', words: NOT_SENT_SESSION }
        }
        sent()
        try {
          // A choice in a chat is the person's answer in its words, as a typed one is; in a terminal its keys (choiceReply).
          const what = text === undefined ? choiceReply({ label: a.label, input: a.input ?? '' }, s.way) : { text }
          const out = await this.sends.answer(s, what, { question: a.expect, reqId, sent: () => taken?.('left') })
          // The field's word (#654): a reply under way from here never left; one taken, or whose word did not come, is sent.
          taken?.(out === 'not_sent' ? 'held' : 'sent')
          if (out === 'not_sent') return { how: 'not_sent', words: NOT_SENT_BUSY }
          return out === 'taken' ? { how: 'confirmed' } : { how: 'unconfirmed' }
        } catch (e) {
          taken?.(replyOutcomeOf(e))
          const how = answerFailure(e)
          if (how === 'unconfirmed') return { how }
          // A refusal in the owner's own words (a question set aside refuses with the same words as one answered): the step says
          // what the owner said, never a guess at why.
          const said = how === 'refused' && e instanceof ReplyError ? e.message : ''
          if (said) return { how, words: said }
          const f = replyFailure(e, s.name || undefined, text !== undefined, s.way)
          return { how, words: [f.title, f.description].filter(Boolean).join(': ') }
        }
      },
      (came, steps) => (came.how === 'refused' ? whereToAnswer(steps) : ''),
    )
  }

  private command(it: InboxItem, a: InboxAction): Promise<ActCame | null> {
    const m = /\/api\/runs\/([^/]+)\/tasks\/([^/]+)\/(retry|accept|cancel|recheck)$/.exec(a.route)
    if (!m || (m[3] === 'recheck' && (!a.attempt || !a.commit))) return Promise.resolve(null)
    const [, run, task, name] = m as unknown as [string, string, string, TaskCommand | 'recheck']
    const commandId = this.ids.command()
    const entry: RecentEntry = { ref: it.ref, receipt: commandId, at: this.now(), title: it.title, label: a.label, ...(a.track && a.track !== it.ref ? { track: a.track } : {}) }
    return this.send(entry, it.ref, entry, a.label, async (sent) => {
      sent()
      try {
        const o = { expectedRevision: Number(a.expect) || undefined, commandId }
        await (name === 'recheck' ? this.sends.recheck(run, task, { ...o, attempt: a.attempt!, commit: a.commit! }) : this.sends.command(run, task, name, o))
        return { how: 'confirmed' }
      } catch (e) {
        if (receiptFailure(e) !== 'refused') return { how: 'unconfirmed' }
        return { how: 'refused', words: isStale(e) ? await this.sends.movedOn(it, a, e instanceof RecheckRefused ? e.run : undefined) : (e as Error).message }
      }
    })
  }

  private plan(it: InboxItem, a: InboxAction): Promise<ActCame | null> {
    const id = planIdOf(a.route)
    if (!id) return Promise.resolve(null)
    const opId = this.ids.command()
    const entry: RecentEntry = { ref: it.ref, receipt: opId, at: this.now(), title: it.title, label: a.label }
    return this.send(entry, it.ref, entry, a.label, async (sent) => {
      sent()
      try {
        await this.sends.plan(a, id, { what: it.title, expectedRev: Number(a.expect) || undefined, opId })
        return { how: 'confirmed' }
      } catch (e) {
        if (receiptFailure(e) !== 'refused') return { how: 'unconfirmed' }
        return { how: 'refused', words: isStale(e) ? await this.sends.movedOn(it, a) : (e as Error).message }
      }
    })
  }

  /**
   * One send: the item's feedback says it is out; `go` calls `sent` just before its request leaves the browser, which keeps the
   * action in the recent list before its reply can come back; then the outcome is written into the entry (or the entry dropped, for
   * a request that never left), the action's track read, and the item's feedback set, only while it still names this action.
   */
  private async send(
    entry: RecentEntry | null,
    ref: string,
    key: { receipt: string; attempt?: string },
    label: string,
    go: (sent: () => void) => Promise<ActCame>,
    where?: (came: ActCame, steps: DeliveryStep[] | undefined) => string,
  ): Promise<ActCame> {
    const own = (f: ActFeedback | undefined) => !!f && f.receipt === key.receipt && f.attempt === key.attempt
    this.set(ref, { receipt: key.receipt, ...(key.attempt ? { attempt: key.attempt } : {}), busy: label, words: '', unknown: '' })
    let left = false
    let came: ActCame
    try {
      came = await go(() => {
        left = true
        if (entry) this.live.remember(entry)
      })
    } catch {
      // A failure no path above read as a refusal: unknown if anything left, else nothing sent.
      came = left ? { how: 'unconfirmed' } : { how: 'not_sent', words: 'Not sent.' }
    }
    let steps: DeliveryStep[] | undefined
    if (entry) {
      if (came.how === 'not_sent') {
        if (left) this.live.forget(entry)
      } else {
        this.live.outcome(entry.receipt, entry.attempt, came.how === 'confirmed' ? 'accepted' : came.how === 'refused' ? `refused: ${came.words}` : UNCONFIRMED)
        steps = await this.live.trackNow(entry)
      }
    }
    const f = this.fb[ref]
    if (own(f)) {
      const said = came.how === 'refused' || came.how === 'not_sent' ? came.words.charAt(0).toUpperCase() + came.words.slice(1) : ''
      const there = where?.(came, steps) ?? ''
      const words = said && there ? `${/[.!?]$/.test(said) ? said : `${said}.`} ${there}` : said
      const unknown = came.how === 'unconfirmed' ? (came.words ?? '') : ''
      this.set(ref, { ...f!, busy: '', words, unknown })
    }
    return came
  }

  private set(ref: string, f: ActFeedback) {
    this.fb = { ...this.fb, [ref]: f }
    this.apply(this.fb)
  }
}

/**
 * A start the server refused, as a refusal in its own words (never "not confirmed": the answer came): a run that could not start,
 * which leaves the plan approved and in the list with its Start, and a refusal that kept no receipt (the crew's agent changed, runs off).
 * A failure of the server's (a 5xx) may have started the run: it stays as it is, and its track says; but a 503 ledger_unavailable that
 * carries no launch is the server saying it launches nothing now (no ledger, or one being taken over), before anything was approved or
 * kept: a refusal with its reason. With a launch it is a launch still pending, which stays not confirmed.
 */
export function startRefused(e: unknown): never {
  if (e instanceof ApiError && e.status === 503 && e.code === 'ledger_unavailable' && !(e.body as { launch?: unknown } | undefined)?.launch)
    throw new CommandRefused(`the run cannot start now: ${e.message}`, { refusal: e.code, error: e.message } as unknown as Receipt)
  if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
    const kept = (e.body as { receipt?: DispatchReceipt } | undefined)?.receipt
    if (e.code === 'launch_failed') throw new CommandRefused(`the run could not start: ${e.message}. The plan is approved and stays here: Start tries again`, (kept ?? {}) as Receipt)
    if (!kept) throw new CommandRefused(e.message, { refusal: e.code, error: e.message } as unknown as Receipt)
  }
  throw e
}

/** What taskMovedOn reads: a run by its id and an item by its ref, each null (or a rejection) when it cannot be read. */
export interface MovedOnReads {
  run: (id: string) => Promise<Pick<RunInfo, 'resumedBy' | 'managed' | 'tasks'> | null>
  item: (ref: string) => Promise<Pick<InboxItem, 'actions'> | null>
}

/** A Check again refused by a receipt: the run of the chain the recheck route took it to, which refused it (the refusal's `run`). */
export class RecheckRefused extends CommandRefused<Receipt> {
  constructor(
    e: CommandRefused<Receipt>,
    public run: string,
  ) {
    super(e.message, e.receipt)
  }
}

/**
 * Sends a Check again as sendCommand sends a command, through `post` (the recheck route); a refusal by a receipt that names the run
 * the route took it to (the newest of the chain when the route read it, the server's walk) is a RecheckRefused with that run.
 */
export async function sendRecheck<B>(post: (body: B) => Promise<{ receipt: Receipt }>, body: B): Promise<{ receipt: Receipt }> {
  let at = ''
  try {
    return await sendCommand((b: B) =>
      post(b).catch((e: unknown) => {
        const run = (e as { body?: { run?: unknown } } | null)?.body?.run
        at = typeof run === 'string' ? run : ''
        throw e
      }), body)
  } catch (e) {
    if (e instanceof CommandRefused && at) throw new RecheckRefused(e, at)
    throw e
  }
}

/**
 * The words of a task command's stale refusal (the run, the revision moved on), read from what the task is now. The run is the item's
 * (or its track's), which a Check again's route, its candidate's run, may not be. A Check again goes to the newest run of the chain,
 * which the recheck route finds (the server's walk, along the whole chain): its refusal names that run (`at`), and the words read it
 * and its item, saying what stands there: the candidate the run's item offers to Check again, or that none stands. The page follows
 * no continuations itself: when the run it reads was continued (the refusal named no run, or a continuation came since), the words
 * say so and send the person to the newest run of the chain, never that no candidate stands.
 */
export async function taskMovedOn(it: InboxItem, a: InboxAction, read: MovedOnReads, at?: string): Promise<string> {
  const m = /^task:([^/]+)\/(.+)$/.exec(a.track || it.ref) ?? /\/api\/runs\/([^/]+)\/tasks\/([^/]+)\//.exec(a.route)
  const recheck = a.name === 'recheck'
  const run = (m && recheck && at) || m?.[1] || ''
  const r = m ? await read.run(run).catch(() => null) : null
  const continued = m && run !== m[1]
  const t = r?.tasks?.find((x) => x.id === m?.[2])
  const now = r?.managed ? `revision ${r.managed.revision} now` : ''
  const state = t ? `: ${t.id} is ${t.state} now` : ''
  if (m && recheck && r?.resumedBy) {
    // Continued past the run read (the refusal named none, or the run was continued again since): what stands is the newest run's.
    return `The run moved on (run ${run} was continued as run ${r.resumedBy}; the choice was read at revision ${a.expect})${state}; this page does not follow the run's continuations: open the newest run of its chain for the candidate that stands. Nothing was done.`
  }
  // A Check again says what stands now: the candidate its item, read again in the run that refused it, names.
  const stands = recheck ? recheckStands(await read.item(continued ? `task:${run}/${m[2]}` : a.track || it.ref).catch(() => null)) : ''
  const how = continued
    ? ` (continued as run ${run}${now ? `, at ${now}` : ''}; the choice was read in run ${m[1]} at revision ${a.expect})`
    : now
      ? ` (${now}, the choice was read at ${a.expect})`
      : ''
  return `The run moved on${how}${state}${stands}. Nothing was done.`
}

/**
 * The decision page's sends, wired: the session from the stream's listing or read by its id, an answer through useQuickReply (the
 * transport the session's kind needs), a command through useTaskCommands, a plan's operation and a comment through
 * useDispatchOps. `feedback` is each item's (ActFeedback), for the item shown.
 */
export function useInboxActs() {
  const inbox = useInbox()
  const live = useAttention()
  const api = useSessions()
  const dispatch = useDispatchApi()
  const quick = useQuickReply()
  const ops = useDispatchOps(new DispatchOrder())
  const commands = useTaskCommands(() => '')
  const msg = useLine()
  const feedback = ref<ActsFeedback>({})

  const acts = new InboxActs(
    inbox.live,
    {
      session: (id) => sessionFor(live.sessions.value, id, async (x) => (await api.get(x)).session),
      answer: (s, what, o) => quick.answer(s, what, o),
      command: async (run, task, name, o) => {
        let failed: unknown = null
        const ok = await commands.send({ id: task }, name, { ...o, run, refused: (e) => (failed = e) })
        if (!ok) throw failed
      },
      recheck: (run, task, o) => sendRecheck((body) => api.recheckTask(run, task, body), { ...commandBody(o.expectedRevision, o.commandId), attempt: o.attempt, commit: o.commit }),
      plan: async (a, id, o) => {
        if (a.name === 'start') {
          const started = await ops.run<LaunchReply>((body) => dispatch.startPlan(id, { ...body, ticketRev: a.ticketRev }).catch(startRefused), { thing: `plan:${id}`, what: o.what, expectedRev: o.expectedRev, opId: o.opId, raise: true })
          const run = started?.launch?.runId
          if (run) msg.add({ title: `Started: ${started.launch!.label || o.what}`, icon: 'i-lucide-play', color: 'success', actions: [{ label: 'Open the run', icon: 'i-lucide-arrow-right', to: `/runs/${encodeURIComponent(run)}` }] })
          return started
        }
        const reply = await ops.run((body) => (a.name === 'approve' ? dispatch.approvePlan(id, { ...body, ticketRev: a.ticketRev }) : dispatch.withdrawPlan(id, body)), {
          thing: `plan:${id}`,
          what: o.what,
          expectedRev: o.expectedRev,
          opId: o.opId,
          raise: true,
        })
        // The one thing the item's leaving does not say: launching is a step of its own (the line's rule 12.2, kept in Earlier).
        if (reply && a.name === 'approve') msg.add({ title: 'Approved: launching is a separate step on the ticket page', description: reply.receipt.repeat ? 'It was done already.' : undefined, icon: 'i-lucide-check', color: 'success' })
        return reply
      },
      stop: async (run) => live.applyRun(await api.stopRun(run)),
      comment: (ticket, body, opId) => ops.run((b) => dispatch.addComment(ticket, { ...b, body }), { thing: `ticket:${ticket}`, what: ticket, opId, raise: true }),
      movedOn: async (it, a, at) => {
        if (it.kind === 'plan') return movedOnWords('plan', await api.inboxItem(it.ref).catch(() => null))
        return taskMovedOn(it, a, { run: (id) => live.refreshRun(id), item: (ref) => api.inboxItem(ref) }, at)
      },
    },
    (f) => (feedback.value = f),
  )

  return {
    feedback,
    pending: (ref: string) => !!feedback.value[ref]?.busy,
    act: (it: InboxItem, a: InboxAction, text?: string, taken?: ReplyTaken) => acts.act(it, a, text, taken),
    comment: (it: InboxItem, ticket: string, body: string) => acts.comment(it, ticket, body),
  }
}
