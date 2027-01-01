<script setup lang="ts">
import type { DispatchChange, DispatchReceipt, DispatchTicket, Horizon, LaunchSummary, NewLink, OpBody, PlanSummary, ProjectRead, TicketAttachment, TicketEdit, TicketLink, TicketRelation, TicketStatus, TicketSummary } from '~/composables/useDispatch'
import type { AgentInfo } from '~/composables/useSessions'
import { ApiError } from '~/composables/useApi'
import { DISPATCH_RETRY_MAX_MS, ticketWatch } from '~/composables/useDispatchLive'
import { dispatchFailureWords, refusalWords } from '~/composables/useDispatchOps'
import { AssigneePicks, HORIZONS, PRIORITIES, TICKET_STATUSES, acceptChangedWords, candidateOptions, closeCard, candidateWithdrawn, parseCandidate, ticketDecisions, ticketPeople, historyEntries, horizonWord, parseTicketKey, priorityWord, projectPath, relationAdd, statusWord, ticketPath, ticketWords, validProjectKey, type AcceptSeen, type ChangeNames, type RelationChoice, type UploadOutcome } from '~/utils/dispatch'
import { RUN_EVENT_WINDOW_MS } from '~/utils/runs'
import { relativeTime } from '~/utils/sessions'
import { catchUp, serially } from '~/utils/dispatchOrder'
import type { PaletteItem } from '~/composables/usePalette'
import { TICKET_PLAN_ROWS } from '~/composables/useTicketPlans'
import { alsoLinkedWords } from '~/utils/ticketAlsoLinked'
import { approvable, launchBlockers, revisionTag } from '~/utils/dispatchPlans'
import { heldRuns } from '~/composables/useTicketCandidates'
import { crewWait } from '~/utils/crewWords'
import { REVIEW_ENTRY, openFindingsOf, openFindingsOfTask, useReview, type ReviewSummary } from '~/composables/useReview'
import { firstReviewCandidate, latestReviewable } from '~/utils/review'
import { entryRunId } from '~/utils/dispatchEvidence'
import { ticketSections, ticketWaits } from '~/utils/ticketSections'
import { runItems, summaryStatusLine } from '~/utils/status'
import { GITHUB_OWNED_WORDS, parseGitHubRef, snapshotOf, trackerRefusalWords } from '~/utils/tracker'
import type { RefreshReply } from '~/composables/useDispatch'
import { publicationsStripWords } from '~/utils/publication'
import { askChips } from '~/utils/brakemanAsk'

/**
 * A ticket's page (docs/plans/dispatch.md, PR-8): its key and title, its description and acceptance criteria as Markdown with a
 * preview, its status, priority, horizon, owner and assignees, and its history as the store recorded it. Every edit is one operation on
 * the revision shown (useDispatchOps), and every read and every operation's reply goes through the page's ordering gate, the ticket's by
 * its key, a 404 among them. The live events read it again: at once when one names the ticket, after the window on any other of its
 * project, and on a snapshot, which forgets what the gate knew (a store restored from a backup); a read that fails, its first among
 * them, is asked again. An edit waits for the one before it to be shown, read again until a read answers. An editor's save is made
 * against the text it opened on, so another person's edit made meanwhile is never replaced unseen, and what is typed while it goes
 * stays. Around it (PR-10): its parent, set with a ticket picked by key or title, and its children; its relations, what it blocks and
 * what blocks it, Blocked said from the live blockers; its labels and its milestone, picked from the project's; its attachments,
 * uploaded with their progress and shown and downloaded through object URLs of their content fetched with the token; its comments; and
 * Delete and Undelete, a reference to a deleted ticket kept, inactive, and said so. And (PR-11) its close card (DispatchClosePolicy.vue):
 * what its project's policy requires and what it meets, the owner's acceptance recorded and taken back by buttons of their own, and a
 * Close the store refuses, in the policy's words, until the policy is met; its delivery and external links; and the managed runs linked
 * to it, each with the run page's task rows (DispatchRuns.vue). Every operation on the ticket goes through the one queue of its edits, an
 * attachment's, a relation's, an acceptance's and a link's among them, since each bumps the ticket's revision. One column on a phone.
 * Its Plan (DS2, DispatchPlan) follows the acceptance criteria: its plan revisions and launches are read with the ticket, on every event
 * naming it (a `plan` or a `launch` event among them) and on a snapshot, and the palette's page group gains the Plan's rows. Its Runs
 * (DS2, DispatchRuns) follow the Plan: every launch, hand-linked run and run of a chain the ticket holds, a page at a time, each with its
 * tasks, questions, candidates, receipts and repairs, and what changed of the ticket since a launch; read with the ticket, and again when
 * a run it shows changes in the live store. Then (DS2, PR-12) its Decisions (DispatchDecisions: approvals with their notes, the
 * acceptance, Accept anyway receipts, decision records), its Delivery (the close card, with `verified`, and the links, a delivery naming
 * the candidate it delivers with its verification), and its People (DispatchPeople: owner, assignees, approvers, launchers, commenters,
 * the plan's agents and each launch's with their versions). The runs' candidates they read are read once for all three (useTicketCandidates).
 * Under the title (UX1 PR-16) a strip names the sections (DispatchTicketStrip, ticketSections), each with its state where it has one,
 * staying at the top as the page scrolls; a press brings its section up under it. The properties aside stays under the strip.
 * Its GitHub panel (Program item IN1a, DispatchExternal) is the strip's first section for a ticket with a linked item: GitHub's state,
 * its reads, the field owners, the import's images, Link and Unlink; a field GitHub owns has no editor here, and says so. A page that
 * opens on a linked item read more than ten minutes ago reads it again, once; a `dispatch_read` event reads the page again.
 * Its Review view (Program item RV1, DispatchReview), `?view=review&candidate=…`, shows in place of the sections and the strip: the criteria and the
 * plan, a candidate's lineage, diff, checks and findings, the notes of a draft and the review sent, and the ticket's decisions and
 * delivery; `&repair=<id>/<k>` prepares a repair from a failed receipt of the candidate, `&focus=findings` shows the findings. Each
 * standing candidate under Runs offers Review, with the open findings of its task, counted from the ticket's reviews (every page), read
 * with the ticket, and each failed receipt Prepare a repair; the palette's page group gains Review the latest candidate, Send review (n
 * notes) and Open findings. Its compare view (Program item CP1, DispatchComparison), `?view=compare&run=…`, shows a comparison of the
 * ticket's in place of the sections and the strip, as the Review view does.
 */
const props = defineProps<{ project: string; ticketKey: string }>()

const { api, gate, read, readOrAbsent } = useDispatch()
const ops = useDispatchOps(gate)
const sessions = useSessions()
const admin = useWorkbenchToken()

const ticket = ref<DispatchTicket | null>(null)
const projectRead = ref<ProjectRead | null>(null)
const changes = ref<DispatchChange[]>([])
/** The seq after which the history's next page starts; 0 when it was read whole. */
const historyNext = ref(0)
/** How many pages of the history are shown: a re-read reads them all again. */
const historyPages = ref(1)
const historyLoading = ref(false)
const agents = ref<AgentInfo[]>([])
const { error, failed: readFailed } = useReadError(() => !!ticket.value)
/** No ticket has the key. */
const missing = ref(false)
const now = ref(Date.now())
/** The person's picks of the assignees, until the edits carrying them have answered (utils/dispatch.ts, AssigneePicks). */
const picks = reactive(new AssigneePicks())
/** The person's picks of the labels, the same way. */
const labelPicks = reactive(new AssigneePicks('labels'))
/** Counts the reads of the ticket the page took: the comments' earlier pages are read again with each. */
const reads = ref(0)
/** Counts the stream's starts the page saw (a snapshot): the comments forget the answers they kept with each. */
const resets = ref(0)
const deleteOpen = ref(false)
/** The ticket's plan revisions and launches (DS2), read with it. */
const plan = useTicketPlans({ gate, key: () => (parseTicketKey(props.ticketKey) ? props.ticketKey : ''), ticket: () => ticket.value })
/** The ticket's runs (DS2): its launches, hand-linked runs and their chains' runs, read with it. */
const runs = useTicketRuns({ gate, key: () => (parseTicketKey(props.ticketKey) ? props.ticketKey : '') })
/** The durable decisions of the ticket's runs (Program item DR1): its gates and its agents' requests, live. */
const decisionRecords = useTicketDecisions(() => (parseTicketKey(props.ticketKey) ? props.ticketKey : ''))
const attention = useAttention()
/** The GitHub tokens kept (IN1a): Link a GitHub issue is offered when one is. */
const tracker = useTracker()
/**
 * The candidates of the ticket's runs (DS2, PR-12): what a delivery may name, a delivered one withdrawn since, the Accept anyway receipts.
 * A delivery's run is read whether or not Runs has read the page it is on.
 */
const candidates = useTicketCandidates({
  gate,
  key: () => (parseTicketKey(props.ticketKey) ? props.ticketKey : ''),
  runs: () => heldRuns(runs.entries.value, (id) => attention.runOf(id)?.managed?.revision, ticket.value?.key === props.ticketKey ? (ticket.value.links ?? []) : []),
})

useHead({ title: computed(() => (ticket.value ? `${ticket.value.key} ${ticket.value.title}` : props.ticketKey)) })

/**
 * Reads the ticket in full; a key no ticket has says so, and is no failure to ask again. That answer goes through the gate as any reply,
 * so a slow 404 never hides the ticket a later read found (one made since the page opened). Resolves to whether the gate took the answer;
 * what is no key needs no read, and is taken.
 */
async function readTicket(): Promise<boolean> {
  const key = props.ticketKey
  if (!parseTicketKey(key)) {
    missing.value = true
    return true
  }
  return readOrAbsent(`ticket:${key}`, () => api.ticket(key), {
    apply: (t) => {
      if (key !== props.ticketKey) return
      ticket.value = t
      missing.value = false
      reads.value++
    },
    rev: (t) => t.rev,
    absent: notFound,
    gone: () => {
      if (key === props.ticketKey) missing.value = true
    },
  })
}

/** A 404, or a 400 for what is no key: the ticket or the project has no row, which reading again does not change. */
function notFound(e: unknown): boolean {
  return e instanceof ApiError && ((e.status === 404 && e.code === 'not_found') || (e.status === 400 && e.code === 'invalid_request'))
}

/** Reads the pages of the history shown, from the start, as one reply. */
async function readHistory(): Promise<void> {
  const key = props.ticketKey
  if (!parseTicketKey(key)) return
  const pages = historyPages.value
  historyLoading.value = true
  try {
    await read(
      `history:${key}`,
      async () => {
        const all: DispatchChange[] = []
        let after = 0
        let next = 0
        for (let i = 0; i < pages; i++) {
          const page = await api.history(key, after)
          all.push(...(page.changes ?? []))
          next = page.next ?? 0
          if (!next) break
          after = next
        }
        return { all, next }
      },
      (r) => {
        if (key !== props.ticketKey) return
        changes.value = r.all
        historyNext.value = r.next
      },
    )
  } catch (e) {
    if (!notFound(e)) throw e
  } finally {
    historyLoading.value = false
  }
}

/** Reads the ticket's project: its labels and milestones by name, and whether it is archived. */
async function readProject(): Promise<void> {
  const key = props.project
  if (!validProjectKey(key)) return
  try {
    await read(
      `project:${key}`,
      () => api.project(key),
      (p) => {
        if (key === props.project) projectRead.value = p
      },
      (p) => p.project.rev,
    )
  } catch (e) {
    if (!notFound(e)) throw e
  }
}

/**
 * Everything the page shows, read again: the ticket, its history, its project. Rejects when a read failed (the live store asks again);
 * else resolves to whether the gate took the ticket's answer.
 */
async function reload(): Promise<boolean> {
  const results = await Promise.allSettled([readTicket(), readHistory(), readProject(), plan.read(), runs.read()])
  const failed = results.find((r): r is PromiseRejectedResult => r.status === 'rejected')
  if (failed) {
    readFailed(failed.reason)
    throw failed.reason
  }
  error.value = ''
  const [read] = results
  return read.status === 'fulfilled' && read.value
}

/**
 * The page read through the live store (DispatchLive.ask), so that a read that fails is asked again after the window, doubled, as a
 * re-read is, until one answers, with no event: as the page opens too, when the stream is connected already and no snapshot comes. None
 * without the workbench token, which is asked for; the page is read once it is given.
 */
function load(): void {
  if (!admin.hasToken.value) {
    admin.needsToken.value = true
    return
  }
  live.ask(reload)
}

let tick: number | undefined
onMounted(() => {
  void tracker.load()
  sessions
    .catalog()
    .then((a) => (agents.value = a))
    .catch(() => {})
  // The clock of "updated 5m ago": no read of the server.
  tick = window.setInterval(() => (now.value = Date.now()), 30_000)
})
onBeforeUnmount(() => window.clearInterval(tick))
watch(() => admin.token.value, load)

// Another ticket on the same page (a link from this one): what was shown goes, and its late replies with it.
watch(
  () => [props.project, props.ticketKey] as const,
  ([projectKey, key], [oldProject, oldKey]) => {
    gate.drop(`ticket:${oldKey}`)
    gate.drop(`history:${oldKey}`)
    if (projectKey !== oldProject) {
      gate.drop(`project:${oldProject}`)
      projectRead.value = null
    }
    ticket.value = null
    changes.value = []
    historyPages.value = 1
    historyNext.value = 0
    missing.value = false
    // The title being edited and the assignees being picked were the other ticket's, and so was the read of its GitHub item: the next
    // open reads afresh, and a late answer to the last one's is let go (openRead).
    githubReading.value = false
    githubReadFailure.value = ''
    staleAsked = ''
    openRead++
    leaveTitle()
    picks.clear()
    labelPicks.clear()
    if (key) load()
  },
)

// The live events read the page again; its first read is made once it is subscribed to them (useDispatchLive's `first`).
const live = useDispatchLive(
  {
    ...ticketWatch(() => ticket.value?.id ?? '', () => props.project, reload),
    reset: () => {
      gate.reset()
      plan.reset()
      candidates.reset()
      resets.value++
    },
  },
  load,
)

const projectRow = computed(() => projectRead.value?.project ?? null)
const archived = computed(() => !!projectRow.value?.archivedAt)
const deleted = computed(() => !!ticket.value?.deletedAt)
/** Another ticket of a shared project linked to the same item (alsoLinked, docs/plans/sync-seams.md, OS-4): both kept, never folded. */
const alsoLinked = computed(() => alsoLinkedWords(ticket.value?.alsoLinked))
/** Nothing is edited on a deleted ticket or in an archived project: the store would refuse it. */
const locked = computed(() => !ticket.value || deleted.value || archived.value)

// Its publications to GitHub (IN1a, PR-9): the newest ten and the older ones that need a person, from the ticket's read; Publish to GitHub
// opens the composer, from the Publications, from a GitHub link's row, or from a publication (sent again, or published as new).
const publications = computed(() => ticket.value?.publications ?? [])
const publicationsNeedYou = computed(() => ticket.value?.publicationsNeedYou ?? 0)
/** Somewhere on GitHub to publish to: a linked item, or a live delivery or external link to a GitHub item. */
const canPublish = computed(() => !!ticket.value?.externalId || (ticket.value?.links ?? []).some((l) => !l.deletedAt && (l.kind === 'delivery' || l.kind === 'external') && readableLink(l.url)))
const publishOpen = ref(false)
const publishTarget = ref<string | undefined>(undefined)
const publishFrom = ref<{ id: string; mode: 'resend' | 'new' } | null>(null)
function openPublish(from: { id: string; mode: 'resend' | 'new' } | null, target?: string) {
  publishFrom.value = from
  publishTarget.value = target
  publishOpen.value = true
}

const words = computed(() => (ticket.value ? ticketWords(ticket.value) : null))
const labelsById = computed(() => new Map((projectRead.value?.labels ?? []).map((l) => [l.id, l])))
const milestonesById = computed(() => new Map((projectRead.value?.milestones ?? []).map((m) => [m.id, m])))
/** The names the history's words take: labels, milestones, agents, tickets and plan revisions by id. */
const historyNames = computed<ChangeNames>(() => ({
  labels: new Map([...labelsById.value].map(([id, l]) => [id, l.name])),
  milestones: new Map([...milestonesById.value].map(([id, m]) => [id, m.name])),
  agents: new Map(agents.value.map((a) => [a.id, a.name])),
  tickets: ticketNames.value,
  plans: new Map(plan.plans.value.map((p) => [p.id, p.n])),
}))
const entries = computed(() => historyEntries(changes.value, historyNames.value))

/** The tickets the page knows the keys of, by id, for the history's words: the parent, the children, the relations' other ends. */
const ticketNames = computed(() => {
  const t = ticket.value
  const out = new Map<string, string>()
  if (!t) return out
  if (t.parent) out.set(t.parent.id, t.parent.key)
  for (const c of t.children?.tickets ?? []) out.set(c.id, c.key)
  for (const r of t.relations ?? []) out.set(r.other.id, r.other.key)
  return out
})

/** What a delivery may name: the standing results of the ticket's runs. */
const deliveryChoices = computed(() => candidateOptions(candidates.runs.value))
const withdrawn = (candidate: string) => candidateWithdrawn(candidate, candidates.byRun)
/** The launches the page knows, each once, newest first: the Plan's and the Runs'. */
const knownLaunches = computed<LaunchSummary[]>(() => {
  const out = new Map<string, LaunchSummary>()
  for (const e of runs.entries.value) if (e.launch) out.set(e.launch.id, e.launch)
  for (const [id, l] of plan.launches) if (!out.has(id) || (out.get(id)!.rev ?? 0) < l.rev) out.set(id, l)
  return [...out.values()].sort((a, b) => b.createdAt.localeCompare(a.createdAt) || b.id.localeCompare(a.id))
})
const decisions = computed(() => (ticket.value ? ticketDecisions({ plans: plan.plans.value, ticket: ticket.value, runs: candidates.runs.value }) : []))
/** The approved revision with its body, once read: its required decisions, its agents. */
const approvedPlan = computed(() => {
  const a = plan.approved.value
  const body = a ? plan.bodies.get(a.id) : undefined
  return a && body ? { id: a.id, n: a.n, body } : null
})
/** The one list of what needs a person: the strip reads the ticket's items of it (ticketWaits), never a count of its own. */
const needs = useNeedsYou()
/** The ticket's runs, newest first, as its Runs section lists them. */
const runIds = computed(() => [...new Set(runs.entries.value.map(entryRunId).filter((id): id is string => !!id))])
/** The newest run's summary, as the Runs section lists it first. */
const newestRun = computed(() => runs.entries.value.find((e) => e.run)?.run ?? null)
/** The ticket's newest run while it works, which Start shows in place of its press; none for a ticket done or cancelled (`closed`). */
const atWork = computed(() => {
  const r = newestRun.value
  return r && (r.state === 'running' || r.state === 'needs_input') && !r.stoppedAt && !r.outcome ? { id: r.id, label: r.label } : null
})
/** What that run waits for; null while it is at work. */
const crewWaits = computed(() => atWork.value && crewWait(attention.runOf(atWork.value.id), attention.sessions.value, runItems(needs.items.value, atWork.value.id)))
/** The newest run once it ended, in the words its row says it with. */
const endedRun = computed(() => {
  const s = newestRun.value
  if (!s) return null
  const l = summaryStatusLine(s, [])
  return l.outcome ? { id: s.id, words: [l.outcome, l.done].filter(Boolean).join(' · ') } : null
})
/** The ticket as a press of its pull request left it, unless a later read is shown already. */
function takeTicket(t: DispatchTicket) {
  if (t.key === props.ticketKey && t.rev >= (ticket.value?.rev ?? 0)) ticket.value = t
}
const closed = computed(() => ticket.value?.status === 'done' || ticket.value?.status === 'cancelled')
const strip = computed(() => {
  const t = ticket.value
  if (!t) return []
  const snap = t.externalId ? snapshotOf(t.externalSnapshot) : null
  return ticketSections({
    github: snap,
    plan: plan.featured.value,
    waits: ticketWaits(needs.items.value, { key: t.key, runs: runIds.value }),
    runs: runIds.value.length,
    // The newest run's done part, in the status language's words (summaryStatusLine): what a summary carries; its need-you is the strip's.
    runDone: newestRun.value ? summaryStatusLine(newestRun.value, []).done : '',
    decisions: decisionRecords.decisions.value ?? [],
    close: closeCard(t),
    comments: t.comments ?? [],
    // The publications a person can act on, in words, in the GitHub section (IN1a PR-9): never amber, not in the one list.
    publications: publicationsStripWords(t.publications ?? [], t.publicationsNeedYou ?? 0),
  })
})
/** Brings a section up under the strip and gives it the focus, as the strip's own press does (People's "in the plan"). */
function goSection(id: string) {
  const el = document.getElementById(`ticket-${id}`)
  if (!el) return
  el.scrollIntoView({ block: 'start' })
  el.focus({ preventScroll: true })
}
const people = computed(() =>
  ticket.value ? ticketPeople({ ticket: ticket.value, plans: plan.plans.value, launches: knownLaunches.value, agentName: (id) => agents.value.find((a) => a.id === id)?.name }) : [],
)

/** The ticket's attachments as the browser shows them: images and downloads through object URLs of their content, fetched with the token. */
const files = useDispatchAttachments(() => ticket.value?.attachments ?? [])

/** What an edit's `make` answers when the edit is sent: the change; null when nothing is left to change; false when it must not be sent. */
type Made = TicketEdit | null | false

/**
 * Waits, before the next edit is made, until the page shows the ticket as the store holds it since an edit of it answered (catchUp): at
 * `rev`, the revision that edit committed, or a later one; with no `rev`, once a read of the ticket sent after the answer is shown. The
 * edit's reply shows it when the gate takes it; else the ticket is read now, after the commit, so the read finds it: the reply is dropped
 * when a read numbered after it (a re-read for another ticket's event) was served before its commit and answered first, and a reply
 * whose read after the commit failed carries its receipt alone. `rev` is the reply's ticket's, else its receipt's; there is none after a
 * refusal, nor for a resend answered from a receipt since pruned. A read that fails is asked again after the window, doubled up to
 * DISPATCH_RETRY_MAX_MS, as a re-read is, until one answers or the page shows the ticket some other way (the re-read of the commit's
 * event): the next edit, made on the older ticket shown, would expect its revision and be refused stale_revision, or be taken for no
 * change and never sent (an owner picked back to the name the older ticket holds), and the edit before it would stand. It stops once the
 * page shows another ticket, whose edits are not sent; a page left while the reads fail reads on until one answers, and the edits
 * waiting behind it are made then, on what the store holds, as edits made just before a page is left are.
 */
async function caughtUp(key: string, rev: number | undefined): Promise<void> {
  await catchUp({
    shown: () => rev !== undefined && (ticket.value?.rev ?? 0) >= rev,
    read: readTicket,
    left: () => key !== props.ticketKey,
    wait: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
    firstMs: RUN_EVENT_WINDOW_MS,
    maxMs: DISPATCH_RETRY_MAX_MS,
  })
}

/** An operation's reply: its receipt, and the ticket as read after it when the route answers one. */
interface ActReply {
  receipt: DispatchReceipt
  ticket?: DispatchTicket | null
}

/** One operation on the ticket, made when its turn comes (operate). */
interface Act {
  /**
   * The ticket the route names: the page's, unless a relation is made from the other's side ("is blocked by" is the other's blocks),
   * when no revision is expected and the page's ticket, whose revision the operation bumps too, is read after it.
   */
  on?: string
  send: (body: OpBody) => Promise<ActReply>
  /** Made on a deleted ticket: an undelete alone; every other operation is made on a live one. */
  deleted?: boolean
  /** Sent with no expected revision: a refresh of the linked item, which follows GitHub whatever the page shows. */
  noRev?: boolean
  /** The operation in the toasts' words: the key, a file's name. */
  what?: string
  refused?: (receipt: DispatchReceipt) => void
}

/** What `operate` answers when the change came to nothing to send. */
const UNCHANGED = Symbol('unchanged')

/**
 * One operation on the ticket the person acted on (`key`), as one operation on the revision shown when it is sent; its reply once the
 * store has it, UNCHANGED when nothing was left to change, null when it was not done. The page's operations go one after another
 * (serially): each is sent once the one before has answered and the page shows the revision it committed (caughtUp), so it expects
 * the revision that one left, where two sent at once would both expect the revision shown at the first and the second be refused
 * stale_revision; an attachment's upload and a relation's add are among them, since each bumps the ticket's revision as an edit does.
 * The operation is made then too (`make`), against the ticket as the one before left it: null when nothing is left to change, which is
 * no operation (the store refuses one that changes nothing); false when it must not be sent (an editor's text changed by another
 * person since it opened). None is sent once the page shows another ticket, on a ticket deleted (but an undelete) or in an archived
 * project.
 */
const operate = serially(async (key: string, make: () => Act | null | false): Promise<ActReply | typeof UNCHANGED | null> => {
  const t = ticket.value
  if (!t || key !== props.ticketKey || archived.value) return null
  const act = make()
  if (act === false) return null
  if (!act) return UNCHANGED
  if (!!act.deleted !== !!t.deletedAt) return null
  const on = act.on ?? key
  const own = on === key
  let refused = false
  const reply = await ops.run<ActReply>(act.send, {
    thing: `ticket:${on}`,
    what: act.what ?? on,
    expectedRev: own && !act.noRev ? t.rev : undefined,
    apply: (r) => {
      if (own && r.ticket && key === props.ticketKey) ticket.value = r.ticket
    },
    rev: (r) => (own ? r.ticket?.rev : undefined),
    refused: (rc) => {
      refused = true
      act.refused?.(rc)
    },
  })
  // A refusal (a stale revision: another person's edit came first) shows the page as the store holds it now, read before the next edit
  // is made, so that one expects the revision the store has and is made on what it holds; a read of the ticket that fails, or that the
  // gate drops, is asked again until one is shown, as after a commit (caughtUp). An operation through the other ticket's route moved
  // this one's revision to one its reply does not carry: the page reads it after the answer.
  if (refused) {
    if (!(await reload().catch(() => false))) await caughtUp(key, undefined)
  } else if (reply) {
    await caughtUp(key, own ? (reply.ticket?.rev ?? reply.receipt.rev) : undefined)
    void readHistory().catch(() => {})
  } else {
    // A failure that is no refusal (both replies lost to the network) may follow a commit: the ticket is read before the next edit is
    // made, so that one is made on what the store holds, as after a refusal.
    await caughtUp(key, undefined)
  }
  return reply
})

/** One edit of the ticket (operate): true once the store has it, or when nothing was left to change. */
function edit(key: string, make: () => Made): Promise<boolean> {
  return operate(key, () => {
    if (locked.value) return false
    const change = make()
    if (!change) return change
    return { send: (body: OpBody) => api.editTicket(key, { ...body, ...change }) }
  }).then((r) => r !== null)
}

// The title: shown, or edited in place (Enter saves, Escape leaves it). A save is made against the title the editor opened on: when another
// person's came meanwhile (the page reads the ticket live), it is not sent, the draft is kept and theirs is said; a second save replaces it.
// A title typed on while its save goes stays in the editor once the save is done, and Enter or Save makes nothing of it until then:
// judged before that save is done, a title typed back to the one shown would be taken for no change and the editor closed, and the save
// on its way would stand.
const editingTitle = ref(false)
const titleDraft = ref('')
/** The title the editor opened on, or the other person's once said, or the one saved while it stayed open: what a save is made against. */
const titleBase = ref('')
/** Another person's title, saved while this one was edited: said once a save found it, until the editor closes. */
const titleTheirs = ref<string | null>(null)
/** A save of the title on its way, until it has answered: no other is made meanwhile, and the draft stays (saveTitle). */
const titleSaving = ref(false)
/** Each opening of the editor, counted: a save's answer acts on the editor only while it is the opening the save was made in. */
let titleOpened = 0
const titleInput = useTemplateRef<{ inputRef?: HTMLInputElement }>('titleInput')
function editTitle() {
  if (!ticket.value || locked.value || ownedByGitHub('title')) return
  titleDraft.value = ticket.value.title
  titleBase.value = ticket.value.title
  titleTheirs.value = null
  titleOpened++
  editingTitle.value = true
  void nextTick(() => titleInput.value?.inputRef?.select())
}
function leaveTitle() {
  editingTitle.value = false
  titleTheirs.value = null
}
/** The ticket holds another title than the one the editor opened on: it is said, and is what the next save is made against. */
function titleChangedUnder(): boolean {
  const shown = ticket.value?.title
  if (shown === undefined || shown === titleBase.value) return false
  titleTheirs.value = shown
  titleBase.value = shown
  return true
}
async function saveTitle(e?: KeyboardEvent) {
  // Enter that ends an input method's composition is the composition's.
  if (e?.isComposing) return
  // A save on its way: the draft stays, to be saved by its own Enter once that one has answered, against the title it left.
  if (titleSaving.value) return
  const title = titleDraft.value.trim()
  if (!ticket.value || !title || title === ticket.value.title) {
    leaveTitle()
    return
  }
  if (titleChangedUnder()) return
  const base = titleBase.value
  const draft = titleDraft.value
  const opened = titleOpened
  const made = () => {
    const shown = ticket.value?.title
    if (shown !== base) return false
    return title !== shown ? { set: { title } } : null
  }
  titleSaving.value = true
  const done = await edit(props.ticketKey, made).finally(() => (titleSaving.value = false))
  // The editor left, or opened again, while the save went: what it holds now is not this save's to close.
  if (!editingTitle.value || opened !== titleOpened) return
  if (!done) titleChangedUnder()
  else if (titleDraft.value === draft) leaveTitle()
  else {
    // Typed on while the save went: the newer title stays, and its save is made against the one saved.
    titleBase.value = title
    titleTheirs.value = null
  }
}

/**
 * A text field saved, made against `base`, the text its editor opened on: none when the ticket holds the text already, and not sent when
 * the field no longer holds `base` (another person's text came while this waited its turn), which the editor then shows.
 */
function saveText(field: 'description' | 'acceptance', text: string, base: string): Promise<boolean> {
  return edit(props.ticketKey, () => {
    const shown = ticket.value?.[field] ?? ''
    if (shown !== base) return false
    return text !== shown ? { set: { [field]: text } } : null
  })
}

/**
 * The done lines of Start's plan saved on the ticket at `rev`, the revision its press was made on: the revision the save made, null when it
 * was not made (the ticket changed since, or the save failed).
 */
async function saveAcceptance(text: string, base: string, rev: number): Promise<number | null> {
  const key = props.ticketKey
  const r = await operate(key, () => {
    const t = ticket.value
    if (locked.value || t?.rev !== rev || t.acceptance !== base) return false
    return { send: (body: OpBody) => api.editTicket(key, { ...body, set: { acceptance: text } }) }
  })
  return r && r !== UNCHANGED ? (r.receipt.rev ?? null) : null
}

const statusItems = TICKET_STATUSES.map((s) => ({ label: statusWord(s).label, value: s, icon: statusWord(s).icon }))
const priorityItems = PRIORITIES.map((p) => ({ label: p.label, value: p.value, icon: p.icon }))
// A select's value is never empty: not planned goes as its name.
const horizonItems = HORIZONS.map((h) => ({ label: h.label, value: h.name, icon: h.icon }))

function setStatus(v: unknown) {
  if (typeof v !== 'string') return
  void edit(props.ticketKey, () => (v !== ticket.value?.status ? { set: { status: v as TicketStatus } } : null))
}
function setPriority(v: unknown) {
  if (typeof v !== 'number') return
  void edit(props.ticketKey, () => (v !== ticket.value?.priority ? { set: { priority: v } } : null))
}
function setHorizon(v: unknown) {
  const h = HORIZONS.find((x) => x.name === v)?.value
  if (h === undefined) return
  void edit(props.ticketKey, () => (h !== ticket.value?.horizon ? { set: { horizon: h as Horizon } } : null))
}
/**
 * Every pick of the owner, the name shown among them (PersonPicker): picked while the edit of another name is on its way, it is made after
 * that one and takes it back; when its turn comes and the ticket holds the name already, nothing is sent.
 */
function setOwner(name: string) {
  void edit(props.ticketKey, () => (name !== ticket.value?.owner ? { set: { owner: name } } : null))
}

/** What the assignee picker shows: the ticket's assignees with the person's pending picks applied. */
const shownAssignees = computed(() => picks.shown(ticket.value?.assignees ?? []))
/**
 * The picker's new list, against the list it showed: each member ticked or unticked is a pick, made on the ticket when its edit is sent
 * from the picks pending then, so a second tick while the first one's edit is on its way keeps both, and a member ticked and unticked
 * before its edit went sends nothing. The picks stay shown until the edit that carried them has answered.
 */
function setAssignees(next: string[]) {
  const made = picks.pick(shownAssignees.value, next)
  if (!made.size) return
  let carried: ReadonlyMap<string, number> = new Map()
  void edit(props.ticketKey, () => {
    const t = picks.take(ticket.value?.assignees ?? [])
    carried = t.carried
    return t.edit
  }).finally(() => {
    picks.settle(carried)
    picks.settle(made)
  })
}

/** What the label picker shows: the ticket's labels with the person's pending picks applied. */
const shownLabels = computed(() => labelPicks.shown(ticket.value?.labels ?? []))
/** The picker's new labels, against those it showed: picked as the assignees are (setAssignees), one operation for what is pending. */
function setLabels(next: string[]) {
  const made = labelPicks.pick(shownLabels.value, next)
  if (!made.size) return
  let carried: ReadonlyMap<string, number> = new Map()
  void edit(props.ticketKey, () => {
    const t = labelPicks.take(ticket.value?.labels ?? [])
    carried = t.carried
    return t.edit
  }).finally(() => {
    labelPicks.settle(carried)
    labelPicks.settle(made)
  })
}

/** The milestone, by its id ('' for none). */
function setMilestone(id: string) {
  void edit(props.ticketKey, () => (id !== ticket.value?.milestoneId ? { set: { milestone: id } } : null))
}

/** The parent, by its key ('' for none): a cycle, or a chain of more than 8, is refused in the store's words. */
function setParent(key: string) {
  void edit(props.ticketKey, () => (key !== (ticket.value?.parent?.key ?? '') ? { set: { parent: key } } : null))
}
/** The tickets not to offer as the parent: this one and its children (a child as its parent would be a cycle). */
const parentExclude = computed(() => [ticket.value?.id ?? '', ...(ticket.value?.children?.tickets ?? []).map((c) => c.id)])

/** A relation added, from this ticket's side, or from the other's for "is blocked by". */
async function addRelation(choice: RelationChoice, other: TicketSummary): Promise<boolean> {
  const key = props.ticketKey
  const r = relationAdd(choice, key, other.key)
  const reply = await operate(key, () => (locked.value ? false : { on: r.on, what: key, send: (body: OpBody) => api.addRelation(r.on, { ...body, kind: r.kind, to: r.to }) }))
  return reply !== null
}
/** A relation removed, from this ticket's side whichever end it is. */
async function removeRelation(rel: TicketRelation): Promise<boolean> {
  const key = props.ticketKey
  const reply = await operate(key, () => (locked.value ? false : { what: key, send: (body: OpBody) => api.removeRelation(key, rel.id, body) }))
  return reply !== null
}

/** A file attached, its progress said as it goes: done, swept before its row was written (offered again), or failed. */
async function upload(file: File, progress: (sent: number, total: number) => void): Promise<UploadOutcome> {
  const key = props.ticketKey
  let refusal = ''
  const reply = await operate(key, () =>
    locked.value ? false : { what: file.name, send: (body: OpBody) => api.addAttachment(key, body, file, progress), refused: (rc) => (refusal = rc.refusal ?? '') },
  )
  if (reply !== null) return 'done'
  return refusal === 'expired' ? 'expired' : 'failed'
}
async function removeAttachment(a: TicketAttachment): Promise<boolean> {
  const key = props.ticketKey
  const reply = await operate(key, () => (locked.value ? false : { what: a.name, send: (body: OpBody) => api.removeAttachment(key, a.id, body) }))
  return reply !== null
}

/**
 * One operation on the ticket that the section which asked says the outcome of in place: '' once the store has it, else why not, in the
 * refusal's words (the close policy's, a run another ticket holds), else that it was not made. A failure the store did not answer is said
 * in a toast too (useDispatchOps).
 */
async function attempt(make: (key: string) => Act | null | false): Promise<string> {
  const key = props.ticketKey
  let words = ''
  const reply = await operate(key, () => {
    const act = make(key)
    if (!act) return act
    return { ...act, refused: (rc: DispatchReceipt) => (words = refusalWords(rc, rc.error || 'The store refused it.')) }
  })
  if (reply !== null) return ''
  return words || 'It was not made: see the message.'
}

/**
 * The owner's acceptance recorded, with the note, for the owner and the criteria the card showed when Accept was clicked (`seen`): the
 * store records it for the owner and the criteria it holds when it is sent, so one that waited its turn behind another operation while
 * another person changed either is not sent, and why is said (acceptChangedWords). '' once the store has it, else why not, in words.
 */
async function accept(note: string, seen: AcceptSeen): Promise<string> {
  const n = note.trim()
  let changed = ''
  const words = await attempt((key) => {
    if (locked.value) return false
    changed = acceptChangedWords(seen, { owner: ticket.value?.owner ?? '', acceptance: ticket.value?.acceptance ?? '' })
    if (changed) return false
    return { send: (body: OpBody) => api.accept(key, { ...body, ...(n ? { note: n } : {}) }) }
  })
  return words && (changed || words)
}
/** The acceptance on record taken back; no status moves with it. */
async function unaccept(): Promise<boolean> {
  return !(await attempt((key) => (locked.value || !ticket.value?.acceptedAt ? false : { send: (body: OpBody) => api.unaccept(key, body)})))
}
/** The ticket moved to Done: the store applies the close policy, its refusal said in the policy's words. */
function closeTicket(): Promise<string> {
  return attempt((key) => {
    if (locked.value) return false
    if (ticket.value?.status === 'done') return null
    return { send: (body: OpBody) => api.editTicket(key, { ...body, set: { status: 'done' } })}
  })
}
/** A link made outward: a delivery or an external URL, or a run. */
function addLink(link: NewLink): Promise<string> {
  return attempt((key) => (locked.value ? false : { send: (body: OpBody) => api.addLink(key, { ...body, ...link }) }))
}
function linkRun(run: string): Promise<string> {
  return addLink({ kind: 'run', ref: run })
}
async function removeLink(l: TicketLink): Promise<boolean> {
  return !(await attempt((key) => (locked.value ? false : { send: (body: OpBody) => api.removeLink(key, l.id, body) })))
}

// The linked GitHub item (IN1a): each act one operation of the page's queue, made on the ticket as the one before left it. A failure the
// store did not answer (GitHub's, the token's) is said in place in the tracker's words, and in a toast as any operation's.

/** Why a tracker act failed, in the tracker's words: '' for a refusal the store answered (`attempt` says those). */
function trackerFailure(e: unknown): string {
  return e instanceof ApiError && !(e.body as { receipt?: unknown } | undefined)?.receipt ? trackerRefusalWords(e.code, e.message) : ''
}

/** One act on the linked item: '' once done, else why not. */
async function githubAct(make: (key: string) => Act | null | false): Promise<string> {
  let failed = ''
  const words = await attempt((key) => {
    const act = make(key)
    if (!act) return act
    return {
      ...act,
      send: (body: OpBody) =>
        act.send(body).catch((e: unknown) => {
          failed = trackerFailure(e)
          throw e
        }),
    }
  })
  return words && (failed || words)
}

/** The linked item read again: the fields GitHub owns follow it; the status never moves. */
async function refreshGitHub(): Promise<{ words: string; changed: boolean }> {
  let changed = false
  // A Refresh pressed reads again: what the page's own read on opening said is the past.
  githubReadFailure.value = ''
  const words = await githubAct((key) =>
    locked.value || !ticket.value?.externalId
      ? false
      : {
          noRev: true,
          send: async (body: OpBody) => {
            const r: RefreshReply = await api.refreshExternal(key, body)
            changed = r.changed
            return { receipt: r.receipt ?? { opId: body.opId, intent: 'ticket.refresh', status: 'done' }, ticket: r.ticket }
          },
        },
  )
  return { words, changed }
}
function authorityGitHub(field: 'title' | 'description', owner: 'dispatch' | 'github'): Promise<string> {
  return githubAct((key) => (locked.value || !ticket.value?.externalId ? false : { send: (body: OpBody) => api.externalAuthority(key, { ...body, field, owner }) }))
}
function linkGitHub(url: string): Promise<string> {
  return githubAct((key) => (locked.value || ticket.value?.externalId ? false : { send: (body: OpBody) => api.linkExternal(key, { ...body, url }) }))
}
function unlinkGitHub(): Promise<string> {
  return githubAct((key) => (locked.value || !ticket.value?.externalId ? false : { send: (body: OpBody) => api.unlinkExternal(key, body) }))
}
/** Whether a link's URL names a GitHub item on a host a token is kept for: it can be read. */
const readableLink = (url: string) => !!parseGitHubRef(url, '', tracker.refOptions.value)
/**
 * A link's item read again from GitHub (no operation: a read is recorded apart, and its `dispatch_read` event reads the page again); the
 * page is read now too. '' once read, else why not in the tracker's words.
 */
async function readLinkAgain(l: TicketLink): Promise<string> {
  const key = props.ticketKey
  try {
    await api.readLink(key, l.id)
    void reload().catch(() => {})
    return ''
  } catch (e) {
    void reload().catch(() => {})
    return e instanceof ApiError ? trackerRefusalWords(e.code, e.message) : (e as Error).message
  }
}
function readLinkWhole(l: TicketLink) {
  return api.linkRead(props.ticketKey, l.id)
}
/** Who owns a field when GitHub does: the words its editor says in place of Edit. */
const ownedByGitHub = (field: 'title' | 'description') => !!ticket.value?.externalId && ticket.value.owners?.[field] === 'github'

// A page that opens on a linked ticket asks the server to read its item again, quietly (issue 1323, Owner decision 5): the server
// reads GitHub only when the ticket's last read is more than ten minutes old or one of its pending images has had no download started
// in a day, and not when a quiet read of it was admitted in the last ten minutes (another tab, browser or device of this server), and
// otherwise answers that it read nothing. The page keeps no note and judges nothing by its own clock. Nothing else reads GitHub by
// itself.
// That read is the page's, not the person's: it goes outside the queue of the ticket's edits, so no edit waits for it; the panel says
// "reading GitHub…" once it has gone unanswered for READING_SHOWN_MS (an answer that read nothing comes at once and shows nothing),
// keeps its failure in its own words, with Refresh to read again, never in a toast; and it is asked once per navigation, once the
// project's archive state and the tokens are known, for an item on a host a token is kept for (with none, there is nothing to ask).
let staleAsked = ''
/** The navigation a read on opening belongs to: one that answers after the page moved on (and back) is let go. */
let openRead = 0
const READING_SHOWN_MS = 500
/** The page's own read of the linked item on opening is under way past READING_SHOWN_MS, and why it failed ('' for none). */
const githubReading = ref(false)
const githubReadFailure = ref('')
async function readOnOpen(key: string, seq: number): Promise<void> {
  const mine = () => seq === openRead && key === props.ticketKey
  githubReadFailure.value = ''
  const shown = setTimeout(() => {
    if (mine()) githubReading.value = true
  }, READING_SHOWN_MS)
  try {
    await ops.run<ActReply>(
      async (body: OpBody) => {
        const r: RefreshReply = await api.refreshExternal(key, { ...body, quiet: true })
        return { receipt: r.receipt ?? { opId: body.opId, intent: 'ticket.refresh', status: 'done' }, ticket: r.ticket }
      },
      {
        thing: `ticket:${key}`,
        what: key,
        raise: true,
        apply: (r) => {
          if (r.ticket && mine()) ticket.value = r.ticket
        },
        rev: (r) => r.ticket?.rev,
      },
    )
    if (mine()) void readHistory().catch(() => {})
  } catch (e) {
    if (mine()) githubReadFailure.value = trackerFailure(e) || dispatchFailureWords(e)
  } finally {
    clearTimeout(shown)
    if (mine()) githubReading.value = false
  }
}
watch(
  () => [ticket.value?.key, !!ticket.value?.externalId, !!projectRow.value, locked.value, tracker.available.value, tracker.entries.value] as const,
  ([key, linked, projectKnown, isLocked, listed, kept]) => {
    if (!key || !linked || !projectKnown || isLocked || listed === null || staleAsked === key || key !== props.ticketKey) return
    staleAsked = key
    const host = snapshotOf(ticket.value?.externalSnapshot)?.host
    if (!host || !kept.some((e) => e.host === host)) return
    void readOnOpen(key, openRead)
  },
)

/** The ticket deleted: a tombstone, its key kept, every reference to it kept, inactive, until its undelete. */
function deleteTicket() {
  deleteOpen.value = false
  const key = props.ticketKey
  void operate(key, () => (locked.value ? false : { send: (body: OpBody) => api.deleteTicket(key, body)}))
}
/** The ticket restored whole, every reference to it with it. */
function undeleteTicket() {
  const key = props.ticketKey
  void operate(key, () => ({ deleted: true, send: (body: OpBody) => api.undeleteTicket(key, body)}))
}

const comments = useTemplateRef<{ insert: (text: string) => void }>('comments')

// The Plan section's rows in the palette's page group (DS2): Propose a plan revision, Approve revision n, Launch from revision n (asked
// first, in its dialog) and Open run, each opening its dialog once the palette has closed. Launch from the approved plan, the Tickets
// group's row, opens this page with ?launch=approved, which opens the dialog once the revisions are read, or says why not.
/** The ticket's Start, which approves and starts a plan of one builder and one checker: a revision chosen in the Plan section goes to it. */
const startSection = useTemplateRef<{ choose: (p: PlanSummary) => void }>('startSection')
const planSection = useTemplateRef<{ propose: (p?: PlanSummary | null) => void; approve: (p: PlanSummary) => void; launch: () => boolean }>('planSection')

/** Revise, from a launch's banner: a new revision from the one that launched it, prefilled. */
function reviseFrom(planId: string) {
  planSection.value?.propose(plan.plans.value.find((p) => p.id === planId) ?? null)
}
const palette = usePalette()
const route = useRoute()
const router = useRouter()

// The Review view (RV1): ?view=review, at the candidate ?candidate= names (the first standing one when none).
const reviewView = computed(() => route.query.view === 'review')
// The compare view (Program item CP1, PR-4): ?view=compare&run=<any run of the chain>, drawn in place of the sections as the Review view is.
const compareView = computed(() => route.query.view === 'compare')
/** Whether the page shows the ticket's Start. */
const startShown = computed(() => !reviewView.value && !compareView.value && !locked.value && !closed.value)
const compareRun = computed(() => (typeof route.query.run === 'string' ? route.query.run : ''))
const reviewCandidate = computed(() => (typeof route.query.candidate === 'string' ? route.query.candidate : ''))
function pickReviewCandidate(c: string) {
  // Another candidate: a receipt the link named was the last one's.
  const { repair: _repair, ...rest } = route.query
  void router.replace({ query: { ...(c === reviewCandidate.value ? route.query : rest), view: 'review', candidate: c } })
}
/** A failed receipt the link names to prepare a repair from (`&repair=<id>/<k>`), and a section to show (`&focus=findings`). */
const reviewRepair = computed(() => (typeof route.query.repair === 'string' ? route.query.repair : ''))
const reviewFocus = computed(() => (typeof route.query.focus === 'string' ? route.query.focus : ''))
/** By run: the run it continues, from the ticket's Runs entries (each continuation's). */
const continues = computed(() => {
  const out = new Map<string, string>()
  for (const e of runs.entries.value) {
    const id = e.run?.id ?? e.launch?.runId ?? e.link?.ref
    if (id && e.continues) out.set(id, e.continues)
  }
  return out
})
// The Review view's plan section names the task's expected checks: the bodies of the revisions that launched the ticket's runs.
watch(
  () => [reviewView.value, knownLaunches.value.map((l) => l.planId).join(',')] as const,
  ([inView]) => {
    if (!inView) return
    for (const id of new Set(knownLaunches.value.map((l) => l.planId))) void plan.readBody(id).catch(() => {})
  },
  { immediate: true },
)
const reviewPanel = useTemplateRef<{ notes: number; openFindings: number; task: string; send: () => void; showFindings: () => void }>('reviewPanel')
// The open findings beside each candidate's Review, counted from the ticket's reviews (each counts its findings by state, every page
// read), read with the ticket: a hint, so a read that fails leaves the count it had, and the next read of the ticket asks again. The
// Review view reads the same reviews itself, so this read waits while it is shown and runs again when the sections are.
const reviews = useReview(gate)
const ticketReviews = ref<ReviewSummary[]>([])
watch(
  () => [props.ticketKey, reads.value, reviewView.value] as const,
  ([key, , inView]) => {
    if (inView || !parseTicketKey(key)) return
    reviews
      .readReviews(key, (r) => {
        if (key === props.ticketKey) ticketReviews.value = r
      })
      .catch(() => {})
  },
  { immediate: true },
)
provide(REVIEW_ENTRY, {
  openFindings: (run, task) => openFindingsOf(ticketReviews.value, run, task),
  href: (candidate, repair) => ({ query: { view: 'review', candidate, ...(repair ? { repair } : {}) } }),
  reviews: () => ticketReviews.value,
})
const planRows = inject(TICKET_PLAN_ROWS, null)
// A link to one comment (`?comment=<n>`, a history row's: Program item HS1, PR-6) shows it marked at the head of the comments. Read, never written back.
const commentAt = computed(() => (typeof route.query.comment === 'string' && /^[1-9]\d{0,8}$/.test(route.query.comment) ? Number(route.query.comment) : undefined))
async function afterPalette(f: () => void) {
  palette.close()
  await nextTick()
  f()
}
watchEffect(() => {
  if (!planRows) return
  const t = ticket.value
  if (!t || locked.value) {
    planRows.value = []
    return
  }
  const rows: PaletteItem[] = [{ key: 'page:plan-propose', label: 'Propose a plan revision', detail: `Of ${t.key}, from a saved crew with tasks`, icon: 'i-lucide-file-pen-line', run: () => void afterPalette(() => planSection.value?.propose()) }]
  for (const p of plan.plans.value) {
    if (approvable(p)) rows.push({ key: `page:plan-approve:${p.n}`, label: `Approve revision ${p.n}`, detail: `${p.crewName} · ${p.state}${p.stale ? `: ${p.stale.words}` : ''}`, icon: 'i-lucide-badge-check', run: () => void afterPalette(() => planSection.value?.approve(p)) })
  }
  const a = plan.approved.value
  if (a) {
    const why = launchBlockers(a, { ticket: t, project: props.project, archived: archived.value, server: plan.server })
    rows.push({ key: `page:plan-launch:${a.n}`, label: `Launch from revision ${a.n}`, detail: why[0] ?? `${a.crewName}: asks first`, icon: 'i-lucide-play', disabled: !!why.length, run: () => void afterPalette(() => planSection.value?.launch()) })
  }
  // The Review view's rows (RV1): Review the latest candidate (a failed one too: its commit is reviewed, and its checks repaired),
  // Send review (n notes) while a draft holds notes, Open findings, counted as the view lists them: the findings of the task of the
  // candidate it shows, or would open (every run's reviews of that task).
  const latest = latestReviewable(candidates.runs.value)
  rows.push({ key: 'page:review-latest', label: 'Review the latest candidate', detail: latest ? latest.label : 'No candidate to review yet', icon: 'i-lucide-scan-eye', disabled: !latest, run: () => void afterPalette(() => pickReviewCandidate(latest!.value)) })
  const notes = reviewView.value ? (reviewPanel.value?.notes ?? 0) : 0
  if (notes) rows.push({ key: 'page:review-send', label: `Send review (${notes} ${notes === 1 ? 'note' : 'notes'})`, detail: 'Of the candidate shown: asks first for Request changes', icon: 'i-lucide-send', run: () => void afterPalette(() => reviewPanel.value?.send()) })
  // In the view, its own list (the ticket's reviews are not read while it is shown); else the reviews' counts of the task it would show.
  const inView = reviewView.value ? reviewPanel.value : null
  const findingsTask = inView?.task || (parseCandidate(firstReviewCandidate(candidates.runs.value))?.task ?? '')
  const openCount = inView ? inView.openFindings : openFindingsOfTask(ticketReviews.value, findingsTask)
  rows.push({
    key: 'page:review-findings',
    label: 'Open findings',
    detail: findingsTask ? `${openCount} open in ${findingsTask}'s reviews` : 'No candidate to review yet',
    icon: 'i-lucide-list-checks',
    run: () =>
      void afterPalette(() => {
        if (reviewView.value) reviewPanel.value?.showFindings()
        else void router.push({ query: { view: 'review', focus: 'findings' } })
      }),
  })
  for (const l of plan.shown.value) {
    if (plan.launches.get(l.id)?.state !== 'started') continue
    const n = plan.plans.value.find((p) => p.id === l.planId)?.n
    rows.push({ key: `page:open-run:${l.runId}`, label: `Open run ${l.label || l.runId}`, detail: n ? `Launched from ${revisionTag(n)}` : l.runId, icon: 'i-lucide-workflow', run: () => void afterPalette(() => void router.push(`/runs/${encodeURIComponent(l.runId)}`)), href: `/runs/${encodeURIComponent(l.runId)}` })
  }
  planRows.value = rows
})
onBeforeUnmount(() => {
  if (planRows) planRows.value = []
})
// ?launch=approved: the dialog opened once the ticket and its revisions are read, then the query dropped, so a reload asks nothing again.
watch(
  () => [route.query.launch, ticket.value?.key, plan.listed.value] as const,
  ([ask, key, listed]) => {
    if (ask !== 'approved' || !key || !listed) return
    const query = { ...route.query }
    delete query.launch
    void router.replace({ query })
    void nextTick(() => planSection.value?.launch())
  },
  { immediate: true },
)

function moreHistory() {
  historyPages.value++
  void readHistory().catch((e: Error) => (error.value = e.message))
}

/** The Markdown fields' bounds, the store's, in bytes. */
const MAX_DESCRIPTION = 64 << 10
const MAX_ACCEPTANCE = 16 << 10

// Brakeman on this ticket (issue 993, F8): its latest brief about the ticket, what it reads about it now, and the ask bar with the
// ticket's chips (Explain, Prepare a decision, Draft tickets, Propose a crew), each sent at once: the answer comes back here. It
// stands under the properties, in the sections view alone, as the strip does.
const brakemanChips = computed(() => askChips({ ticket: props.ticketKey }))
</script>

<template>
  <UDashboardPanel id="dispatch-ticket" :ui="{ body: 'p-0 sm:p-0 gap-0' }">
    <template #header>
      <UDashboardNavbar :toggle="false" :ui="{ left: 'min-w-0 flex-1' }" data-ticket-header>
        <template #leading>
          <IconButton icon="i-lucide-arrow-left" color="neutral" variant="ghost" :label="`Back to ${project}`" :to="projectPath(project)" data-back-to-project />
        </template>
        <template #title>
          <span class="flex min-w-0 items-baseline gap-2">
            <NuxtLink to="/dispatch" class="hidden text-muted hover:underline sm:inline">Dispatch</NuxtLink>
            <span class="hidden text-dimmed sm:inline">/</span>
            <NuxtLink :to="projectPath(project)" class="flex-none text-muted hover:underline" data-ticket-project>{{ project }}</NuxtLink>
            <span class="text-dimmed">/</span>
            <span class="flex-none font-mono" data-ticket-key>{{ ticketKey }}</span>
          </span>
        </template>
      </UDashboardNavbar>
    </template>

    <template #body>
      <div v-if="error" class="flex-none px-4 pt-3 sm:px-6">
        <UAlert color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="error" />
      </div>

      <PageEmpty v-if="missing" state="missing" :words="`No ticket has the key ${ticketKey}.`" :actions="[{ label: `Back to ${project}`, icon: 'i-lucide-arrow-left', to: projectPath(project) }]" data-ticket-missing />

      <div v-else-if="ticket" class="flex flex-col gap-5 px-4 py-5 sm:px-6" :data-ticket="ticket.key" :data-ticket-rev="ticket.rev">
        <UAlert
          v-if="deleted"
          color="neutral"
          variant="subtle"
          icon="i-lucide-trash-2"
          title="This ticket is deleted."
          description="Its key is kept, and so is every reference to it, inactive: its children's parent, its relations, its runs. Undelete brings it back whole."
          :actions="archived ? [] : [{ label: 'Undelete', icon: 'i-lucide-undo-2', color: 'neutral', variant: 'outline', onClick: undeleteTicket }]"
          data-ticket-deleted
        />
        <UAlert v-else-if="archived" color="neutral" variant="subtle" icon="i-lucide-archive" :title="`${project} is archived.`" description="Nothing of its tickets can be changed until it is unarchived." data-ticket-archived />
        <UAlert v-if="alsoLinked" color="warning" variant="subtle" icon="i-lucide-copy" :title="alsoLinked" data-ticket-also-linked />

        <!-- The title, edited in place, and the ticket's state in words. -->
        <div class="flex flex-col gap-1.5">
          <div v-if="editingTitle" class="flex items-center gap-2">
            <UInput
              ref="titleInput"
              v-model="titleDraft"
              aria-label="Title"
              maxlength="200"
              size="lg"
              class="min-w-0 flex-1"
              data-title-input
              @keydown.enter.prevent="(e: KeyboardEvent) => saveTitle(e)"
              @keydown.escape.prevent.stop="leaveTitle"
            />
            <UButton label="Cancel" color="neutral" variant="ghost" data-title-cancel @click="leaveTitle" />
            <UButton label="Save" icon="i-lucide-check" :loading="titleSaving" :disabled="!titleDraft.trim()" data-title-save @click="saveTitle()" />
          </div>
          <h1 v-else class="group flex items-start gap-2 text-xl font-semibold text-highlighted">
            <span class="min-w-0 break-words" data-ticket-title>{{ ticket.title }}</span>
            <IconButton v-if="!locked && !ownedByGitHub('title')" icon="i-lucide-pencil" size="xs" color="neutral" variant="ghost" label="Edit the title" class="mt-0.5 flex-none opacity-60 group-hover:opacity-100" data-title-edit @click="editTitle" />
          </h1>
          <p v-if="!editingTitle && ownedByGitHub('title')" class="text-xs text-muted" data-owned-by="github" data-title-owned>The title: {{ GITHUB_OWNED_WORDS }}</p>
          <p v-if="editingTitle && titleTheirs !== null" class="flex items-start gap-1.5 text-xs text-warning" data-title-theirs>
            <UIcon name="i-lucide-triangle-alert" class="mt-px size-3.5 flex-none" />
            <span class="min-w-0 break-words">The title was changed to “{{ titleTheirs }}” while you edited it. Save again to replace it with yours, or Cancel to keep it.</span>
          </p>
          <p class="text-xs text-muted">
            <span :class="{ 'text-warning': words?.tone === 'warning', 'text-success': words?.tone === 'success' }" data-ticket-words>{{ words?.text }}</span>
            <span v-if="atWork" :class="!crewWaits ? 'text-success' : crewWaits.needs && 'text-warning'" data-ticket-at-work> · A crew {{ !crewWaits ? 'is at work' : crewWaits.needs ? 'needs you' : 'waits' }}</span>
            <span class="mx-1">·</span>
            made by {{ ticket.createdBy || 'admin' }} {{ relativeTime(ticket.createdAt, now, { suffix: true }) }}
            <span class="mx-1">·</span>
            updated {{ relativeTime(ticket.updatedAt, now, { suffix: true }) }}
          </p>
        </div>

        <DispatchStart v-if="startShown" ref="startSection" :ticket="ticket" :plans="plan" :project="project" :archived="archived" :agents="agents" :running="atWork" :ended="endedRun" :save-acceptance="saveAcceptance" @trial="planSection?.launch()" @result="goSection('runs')" />
        <DispatchPullRequest v-if="!reviewView && !compareView && !locked && !closed && !atWork" :ticket="ticket" :run="endedRun?.id ?? ''" @ticket="takeTicket" />

        <!-- The Review view (RV1) in place of the sections. -->
        <DispatchReview
          v-if="reviewView"
          ref="reviewPanel"
          :ticket-key="ticket.key"
          :candidate="reviewCandidate"
          :candidates="candidates"
          :gate="gate"
          :reads="reads"
          :resets="resets"
          :now="now"
          :acceptance="ticket.acceptance"
          :launches="knownLaunches"
          :plans="plan.plans.value"
          :bodies="plan.bodies"
          :continues="continues"
          :links="ticket.links ?? []"
          :repair="reviewRepair"
          :focus="reviewFocus"
          @candidate="pickReviewCandidate"
        >
          <template #decisions>
            <DispatchDecisions :rows="decisions" :records="decisionRecords.decisions.value" :required="approvedPlan?.body.decisions" :revision="approvedPlan ? revisionTag(approvedPlan.n) : ''" :plan-id="approvedPlan?.id" :now="now" />
            <DispatchLinks :links="ticket.links ?? []" :locked="locked" :now="now" :add="addLink" :remove="removeLink" :candidates="deliveryChoices" :candidates-loading="candidates.loading.value" :candidates-error="candidates.error.value" :withdrawn="withdrawn" :reads="ticket.linkReads" :readable="readableLink" :read-again="readLinkAgain" :read-whole="readLinkWhole" />
          </template>
        </DispatchReview>

        <!-- The compare view (CP1) in place of the sections. -->
        <DispatchComparison v-if="compareView" :ticket-key="ticket.key" :ticket-id="ticket.id" :run="compareRun" :agents="agents" />

        <!-- The strip of sections, staying at the top as the page scrolls (not in the Review view, nor the compare view). -->
        <DispatchTicketStrip v-if="!reviewView && !compareView" :sections="strip" />

        <!-- Its text and history, its properties beside them on a wide screen; on a phone one column, the properties first. -->
        <div v-if="!reviewView && !compareView" class="flex flex-col gap-6 lg:flex-row lg:items-start">
          <div class="flex min-w-0 flex-1 flex-col gap-6">
            <DispatchExternal
              id="ticket-github"
              tabindex="-1"
              class="scroll-mt-14 outline-none"
              :ticket="ticket"
              :locked="locked"
              :now="now"
              :can-link="tracker.entries.value.length > 0"
              :image="files.image"
              :refresh="refreshGitHub"
              :reading="githubReading"
              :read-failure="githubReadFailure"
              :authority="authorityGitHub"
              :link="linkGitHub"
              :unlink="unlinkGitHub"
              :publish="() => openPublish(null, 'linked')"
            />
            <TicketMarkdown
              id="ticket-description"
              tabindex="-1"
              class="scroll-mt-14 outline-none"
              :text="ticket.description"
              label="Description"
              empty="Add a description…"
              :max-bytes="MAX_DESCRIPTION"
              :save="(text, base) => saveText('description', text, base)"
              :disabled="locked || ownedByGitHub('description')"
              :owned="ownedByGitHub('description') ? GITHUB_OWNED_WORDS : undefined"
              :data-owned-by="ownedByGitHub('description') ? 'github' : undefined"
              name="description"
              :attachment-url="files.resolver.value"
            />
            <TicketMarkdown id="ticket-acceptance" tabindex="-1" class="scroll-mt-14 outline-none" :text="ticket.acceptance" label="Acceptance criteria" empty="Add what must hold for it to be done…" :max-bytes="MAX_ACCEPTANCE" :save="(text, base) => saveText('acceptance', text, base)" :disabled="locked" name="acceptance" :attachment-url="files.resolver.value" />
            <DispatchPlan id="ticket-plan" ref="planSection" tabindex="-1" class="scroll-mt-14 outline-none" :ticket="ticket" :plans="plan" :project="project" :archived="archived" :locked="locked" :agents="agents" :now="now" :start-here="startShown" @start="startSection?.choose($event)" />
            <DispatchRuns id="ticket-runs" tabindex="-1" class="scroll-mt-14 outline-none" :links="ticket.links ?? []" :runs="runs" :changes="changes" :names="historyNames" :history-more="!!historyNext" :locked="locked" :status="ticket.status" :now="now" :add="linkRun" :remove="removeLink" @revise="reviseFrom" @follow-up="planSection?.launch()" />
            <RemoteRunRows :ticket-key="ticket.key" />
            <DispatchCaptures id="ticket-captures" tabindex="-1" class="scroll-mt-14 outline-none" :ticket-key="ticket.key" :attachments="ticket.attachments ?? []" :image="files.image" :now="now" />

            <DispatchDecisions id="ticket-decisions" tabindex="-1" class="scroll-mt-14 outline-none" :rows="decisions" :records="decisionRecords.decisions.value" :required="approvedPlan?.body.decisions" :revision="approvedPlan ? revisionTag(approvedPlan.n) : ''" :plan-id="approvedPlan?.id" :now="now" />
            <RemoteDecisionRows :ticket-key="ticket.key" />

            <DispatchClosePolicy id="ticket-close" tabindex="-1" class="scroll-mt-14 outline-none" :ticket="ticket" :locked="locked" :now="now" :accept="accept" :unaccept="unaccept" :close="closeTicket" />
            <DispatchLinks :links="ticket.links ?? []" :locked="locked" :now="now" :add="addLink" :remove="removeLink" :candidates="deliveryChoices" :candidates-loading="candidates.loading.value" :candidates-error="candidates.error.value" :withdrawn="withdrawn" :reads="ticket.linkReads" :readable="readableLink" :read-again="readLinkAgain" :read-whole="readLinkWhole" :publish="(l) => openPublish(null, `link:${l.id}`)" />
            <DispatchPublications v-if="canPublish || publications.length || publicationsNeedYou" :ticket-key="ticket.key" :publications="publications" :need-you="publicationsNeedYou" :locked="locked" :now="now" :can-publish="canPublish" @publish="(from) => openPublish(from)" @changed="readTicket" />
            <DispatchPublish v-model:open="publishOpen" :ticket="ticket" :target="publishTarget" :from="publishFrom" @changed="readTicket" />
            <DispatchPeople id="ticket-people" tabindex="-1" class="scroll-mt-14 outline-none" :people="people" :plan="approvedPlan" :launches="knownLaunches" :agents="agents" @plan="goSection('plan')" />

            <DispatchRelations :ticket="ticket" :project="project" :locked="locked" :add="addRelation" :remove="removeRelation" />
            <DispatchAttachments :attachments="ticket.attachments ?? []" :locked="locked" :now="now" :upload="upload" :remove="removeAttachment" :image="files.image" :download="files.download" @insert="(md: string) => comments?.insert(md)" />
            <DispatchComments id="ticket-comments" ref="comments" tabindex="-1" class="scroll-mt-14 outline-none" :ticket="ticket" :gate="gate" :locked="locked" :reads="reads" :resets="resets" :attachment-url="files.resolver.value" :now="now" :at="commentAt" />

            <DispatchHistory id="ticket-history" tabindex="-1" class="scroll-mt-14 outline-none" :entries="entries" :now="now" :more="!!historyNext" :loading="historyLoading" @more="moreHistory" />
          </div>

          <!-- The properties, then Brakeman on this ticket, one column: first on a phone, beside the text on a wide screen. -->
          <div class="order-first flex flex-col gap-4 lg:sticky lg:top-14 lg:order-none lg:w-80 lg:flex-none" data-ticket-side>
          <aside class="grid grid-cols-2 gap-x-3 gap-y-4 rounded-lg p-4 ring ring-default lg:flex lg:flex-col" data-ticket-properties>
            <UFormField label="Status" size="sm">
              <USelect :model-value="ticket.status" :items="statusItems" :disabled="locked" size="sm" class="w-full" :icon="statusWord(ticket.status).icon" data-ticket-status @update:model-value="setStatus" />
            </UFormField>
            <UFormField label="Priority" size="sm">
              <USelect :model-value="ticket.priority" :items="priorityItems" :disabled="locked" size="sm" class="w-full" :icon="priorityWord(ticket.priority).icon" data-ticket-priority @update:model-value="setPriority" />
            </UFormField>
            <UFormField label="Horizon" size="sm">
              <USelect :model-value="horizonWord(ticket.horizon).name" :items="horizonItems" :disabled="locked" size="sm" class="w-full" :icon="horizonWord(ticket.horizon).icon" data-ticket-horizon @update:model-value="setHorizon" />
            </UFormField>
            <UFormField label="Owner" size="sm" hint="accountable">
              <PersonPicker :model-value="ticket.owner" :disabled="locked" data-ticket-owner @update:model-value="setOwner" />
            </UFormField>
            <UFormField label="Assignees" size="sm" class="col-span-2">
              <AssigneePicker :model-value="shownAssignees" :agents="agents" :disabled="locked" data-ticket-assignees @update:model-value="setAssignees" />
            </UFormField>
            <USeparator class="col-span-2" />
            <UFormField label="Labels" size="sm" class="col-span-2">
              <LabelPicker :model-value="shownLabels" :labels="projectRead?.labels ?? []" :disabled="locked" data-ticket-labels @update:model-value="setLabels" />
            </UFormField>
            <UFormField label="Milestone" size="sm" class="col-span-2">
              <MilestonePicker :model-value="ticket.milestoneId" :milestones="projectRead?.milestones ?? []" :disabled="locked" data-ticket-milestone @update:model-value="setMilestone" />
            </UFormField>
            <div class="col-span-2 flex flex-col gap-1.5 text-sm" data-ticket-parent :data-parent="ticket.parent?.key ?? ''" :data-parent-deleted="ticket.parent?.deletedAt ? '' : undefined">
              <span class="text-xs font-medium text-muted">Parent</span>
              <div v-if="ticket.parent" class="flex min-w-0 items-center gap-1.5">
                <NuxtLink :to="ticketPath(ticket.parent.key)" class="min-w-0 truncate hover:underline" :class="ticket.parent.deletedAt ? 'text-muted' : ''" data-parent-link>
                  <span class="font-mono text-xs text-muted">{{ ticket.parent.key }}</span> <span :class="ticket.parent.deletedAt ? 'line-through' : ''">{{ ticket.parent.title }}</span><template v-if="ticket.parent.deletedAt"> (deleted)</template>
                </NuxtLink>
                <span v-if="!ticket.parent.deletedAt" class="flex flex-none items-center gap-1 text-xs text-dimmed" :data-parent-status="ticket.parent.status">
                  <UIcon :name="statusWord(ticket.parent.status).icon" class="size-3.5" />{{ statusWord(ticket.parent.status).label }}
                </span>
                <IconButton v-if="!locked" icon="i-lucide-x" size="xs" color="neutral" variant="ghost" class="ml-auto flex-none" label="No parent" data-parent-clear @click="setParent('')" />
              </div>
              <TicketPicker v-if="!locked" :project="project" :exclude="parentExclude" :placeholder="ticket.parent ? 'Another parent…' : 'A parent ticket…'" data-parent-picker @pick="(t: TicketSummary) => setParent(t.key)" />
              <span v-else-if="!ticket.parent" class="text-dimmed">None</span>
            </div>
            <template v-if="!locked">
              <USeparator class="col-span-2" />
              <UButton label="Delete the ticket" icon="i-lucide-trash-2" color="neutral" variant="ghost" size="sm" class="col-span-2 w-fit" data-ticket-delete @click="deleteOpen = true" />
            </template>
          </aside>
          <BrakemanSubjectPanel :subject="`ticket:${ticket.key}`" :label="ticket.key" :chips="brakemanChips" />
          </div>
        </div>
      </div>

      <div v-else class="flex flex-1 items-center justify-center p-8 text-sm text-muted">Reading {{ ticketKey }}…</div>
    </template>
  </UDashboardPanel>

  <UModal v-model:open="deleteOpen" :title="`Delete ${ticketKey}?`" description="Its key is kept, and every reference to it stays, inactive: its children keep it as their parent, its relations and its runs stay. Undelete, on its page, brings it back whole." :ui="{ content: 'max-w-md' }">
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <UButton label="Keep it" color="neutral" variant="ghost" @click="deleteOpen = false" />
        <UButton label="Delete" icon="i-lucide-trash-2" color="error" data-ticket-delete-confirm @click="deleteTicket" />
      </div>
    </template>
  </UModal>
</template>
