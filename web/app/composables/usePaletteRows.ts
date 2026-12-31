import { useSessionsListShown } from '~/composables/useSessionsListShown'
import type { CrewSummary, RunInfo, SessionInfo } from '~/composables/useSessions'
import type { TicketSummary } from '~/composables/useDispatch'
import { parseTicketKey, pickEdit, priorityWord, statusWord, ticketPath, ticketSummaryOf, type PickField } from '~/utils/dispatch'
import { taskCounts } from '~/utils/tasks'
import { usePalette, type PaletteItem } from '~/composables/usePalette'
import { kindLook, rowLine } from '~/utils/inbox'
import type { LaunchPrefill } from '~/composables/useLaunchModal'
import { sameQuestions } from '~/utils/needsCursor'
import { restartQuestion, rowActions, sessionTarget, stopFinishedQuestion, stopQuestion, type Action } from '~/utils/actions'
import { hostedReason } from '~/utils/clone'
import { answerRows, cutNotice, oneRowPerDecision, rowDecision, staleNotice, type Decision } from '~/utils/decisions'
import { isEnded, noReply, offeredChoices } from '~/utils/attention'
import type { FeedEntry } from '~/utils/events'
import { joinedPath } from '~/utils/joined'
import { joinedStatus, sessionStatus, statusOfKey, statusTally, type StatusView } from '~/utils/status'
import { resolveTyped } from '~/utils/fileTree'
import { PAGES, palettePages } from '~/utils/pages'
import { askDisabled, briefingChipLabel, type AskBody } from '~/utils/brakemanAsk'
import { needsCount, type NeedsItem } from '~/utils/needsYou'
import { capGroup, foldActions, parsePrefix, parseVerb, placeAfter, rank, readRecent, sessionGroups, type Named, type PaletteGroup, type ParsedVerb, type Recent } from '~/utils/palette'
import { agentInitials, sessionMeta, shortCwd } from '~/utils/sessions'
import { blockSubtitle, rowState, sessionRow, sidebarModel, type RunBlock } from '~/utils/sidebar'
import { rowPrompt, sessionLive } from '~/utils/sidebarActions'
import { feedTime, fileOpWords } from '~/utils/events'
import { EXAMPLES_LINE, skipWords } from '~/utils/crews'
import { memberOffer, runOffer, sessionResumeOffered } from '~/utils/runs'
import { mergeTouched, type FeedFile } from '~/utils/touchedIndex'
import { sayWords, type SayOutcome } from '~/utils/sayWords'
import { SayDrafts } from '~/utils/sayDrafts'
import { LINE_KEPT, replyOutcomeOf, type ReplyOutcome } from '~/utils/reply'
import { QUESTION_ANSWERED } from '~/utils/protocol'
import { capPeople, personRows } from '~/utils/people'

/**
 * The palette's groups for a query (#302): every row read from the live
 * stores (principle 1), built with the handlers the sidebar's rows and
 * the pages already have (principle 2), ranked by `rank`. The component
 * renders what this returns and runs a row on Enter.
 */
export interface PaletteContext {
  /** What the row's Share… opens (the Share dialog on a session or a run), with the role asked for when a verb named one. */
  share: (target: { sessionId: string; sessionName?: string } | { runId: string; sessionName?: string }, role?: 'view' | 'control') => void
  /** The Launch agent dialog, prefilled when asked (#303). */
  launch: (prefill?: LaunchPrefill) => void
  /** Your name… */
  name: () => void
  /** The workbench token dialog. */
  token: () => void
  /** The Keyboard shortcuts modal. */
  shortcuts: () => void
  /** Closes the palette, for a row that navigates. */
  close: () => void
  /** The time the rows are read at: ages and "how long" are from it. */
  now: () => number
  /** A ticket's picker (Set status…, Set priority…), opened once the palette has closed. */
  pickTicket: (field: PickField, t: TicketSummary) => void
}

/**
 * A run's row in the palette, its second line and its mark: "started 08:31 · 3 agents · 2/5 tasks · review asks · 1 working ·
 * 1 finished", the members' tally said once (after the names of those who ask), and the mark of the run's own state, the one that
 * places it in the sidebar's list (a run that waits on a decision or a failed task is amber whatever its members do).
 */
export function runRowLook(block: RunBlock, r: RunInfo | undefined): { detail: string; status: StatusView } {
  const asking = block.members.filter((m) => m.state === 'needs').map((m) => m.session.name)
  const keys = block.members.map((m) => sessionStatus(m.session).key)
  // A managed run says its tasks: `2/5 tasks · 1 failed · paused`.
  const tc = r?.managed ? taskCounts(r.tasks) : null
  const head = blockSubtitle({ startedAt: block.startedAt, stoppedAt: block.stoppedAt, agents: block.agents })
  const detail = [head, tc ? `${tc.done}/${tc.total} tasks${tc.failed ? ` · ${tc.failed} failed` : ''}${r?.paused ? ' · paused' : ''}` : '', asking.length ? `${asking.join(', ')} ${asking.length === 1 ? 'asks' : 'ask'}` : '', statusTally(keys, ['working', 'finished', 'running', 'exited'])]
    .filter(Boolean)
    .join(' · ')
  return { detail, status: statusOfKey(block.state) }
}

/**
 * A plan's or a task's row in the palette's Needs you (the UX review's P3): "Plan: <title>", "Task: <title>" (its kind's word, kindLook),
 * its question or brief below, opening the item on the Needs you page. `go` navigates (and closes the palette).
 */
/**
 * The Tickets group's rows with the tickets a pasted GitHub item's address names (IN1a, `hits`, read for that address) first, each matched
 * by the address as typed and named by it exactly, so Enter opens it; one row per ticket, an open one already listed moved to the front.
 * Rows read for another address, or none, leave the group as it is.
 */
export function withExternalHits<R extends PaletteItem>(rows: readonly R[], hits: { url: string; tickets: readonly TicketSummary[] }, query: string, make: (t: TicketSummary) => R): R[] {
  const pasted = query.trim()
  if (!pasted || hits.url !== pasted || !hits.tickets.length) return [...rows]
  const found = hits.tickets.map((t) => {
    const row = make(t)
    return { ...row, detail: `Linked to ${pasted}${row.detail ? ` · ${row.detail}` : ''}`, words: [...(row.words ?? []), pasted], exact: [...(row.exact ?? []), pasted] }
  })
  const keys = new Set(found.map((r) => r.key))
  return [...found, ...rows.filter((r) => !keys.has(r.key))]
}

export function needsItemRow(it: Pick<NeedsItem, 'kind' | 'ref' | 'summary'>, go: (to: string) => void): PaletteItem {
  const to = `/decisions?item=${encodeURIComponent(it.ref)}`
  const look = kindLook(it.kind)
  return { key: `needs:${it.ref}`, label: `${look.word}: ${it.summary?.title || it.ref}`, detail: (it.summary && rowLine(it.summary)) || undefined, icon: look.icon, state: 'needs', run: () => go(to), href: to }
}

/**
 * The `#` palette's waiting members: every member for which its tile offers Start now (memberOffer), and no other, whatever its start
 * condition. `start` starts it.
 */
export function waitingRows(runs: readonly RunInfo[], start: (r: RunInfo, name: string) => void): PaletteItem[] {
  return runs.flatMap((r) =>
    r.members
      .filter((m) => memberOffer(m.status, r) === 'start')
      .map((m) => ({ key: `member:${r.id}:${m.name}`, label: `${m.name} · Start now`, detail: `${r.label || r.name} · ${m.agentId} · ${m.start.when === 'manual' ? 'waiting for a hand' : 'waiting to start'}`, agentId: m.agentId, icon: 'i-lucide-play', run: () => start(r, m.name) })),
  )
}

/** The Tickets group's rows shown with nothing typed, and with something typed (capGroup). */
const TICKETS_IDLE = 10
const TICKETS_MATCHED = 50
/** The groups the plain search's History group follows: it goes after Tickets, before Shared with you. */
const HISTORY_AFTER = ['needs', 'page', 'finished', 'working', 'exited', 'runs', 'tickets']

/** The row's second line, in the sidebar's grammar: `agent · where · how long`. */
function sessionDetail(s: SessionInfo, now: number): string {
  return sessionMeta(s, now)
}

export function usePaletteRows(ctx: PaletteContext) {
  const attention = useAttention()
  const events = useEvents()
  const joined = useJoined()
  const desktop = useDesktop()
  const update = useDesktopUpdate()
  const settings = useAttentionSettings()
  const alertsPanel = useAlertsPanel()
  const sidebar = useSidebar()
  const folds = useSidebarFolds()
  const colorMode = useColorMode()
  const admin = useWorkbenchToken()
  const fullscreen = useFullscreenToggle()
  const palette = usePalette()
  const router = useRouter()
  const api = useSessions()
  // Every row that opens a session opens its place: a crew's member inside its crew (UX3 R72).
  const placeOf = useSessionPlace()
  const msg = useLine()
  const copy = useCopy()
  const quick = useQuickReply()
  const shortcutsModal = useShortcutsModal()
  const identity = useIdentity()
  // Through the app's Tickets gate (usePalette), which a snapshot resets: the next edit expects the revision the store has.
  const ticketOps = useDispatchOps(palette.ticketsGate)
  const renameModal = useRenameModal()
  const cloneModal = useCloneModal()
  const brakeman = useBrakeman()
  const asker = useAskBrakeman()
  const decisions = useDecisions()
  const oneList = useNeedsYou()
  const decisionModal = useDecisionModal()
  const route = useRoute()
  const people = usePeople()
  const integrations = ref<Awaited<ReturnType<typeof api.integrations>>['integrations']>([])
  const showExited = ref(false)

  // The recents are the app's screens' state (useUiState): this browser's merged with the server's, which keeps them for every browser.
  const ui = useUiState()
  const recent = ref<Recent>({})
  function readRecentNow() {
    recent.value = ui.server.value === 'read' ? { ...ui.recents.value } : readRecent(typeof localStorage === 'undefined' ? null : localStorage)
    verbDrafts.clear()
  }

  /** The hooks not installed yet: read once with the lists (a request, so not on open). */
  async function loadIntegrations() {
    if (!admin.hasToken.value) return
    try {
      integrations.value = (await api.integrations()).integrations
    } catch {
      integrations.value = []
    }
  }

  // ---------------------------------------------------------------------------
  // The handlers a row runs, the sidebar's (SessionSidebar.vue) in one place.

  function go(to: string) {
    ctx.close()
    // An address of a session (the History rows' are the server's) goes to the session's place; the place already open moves nothing.
    void router.push(placeOf.address(to))
  }
  // History (Program item HS1): the `~` mode's groups and the plain search's History group, from the server per query.
  const historyRows = usePaletteHistory({ go, token: ctx.token })
  function fail(name: string) {
    return (e: unknown) => msg.add({ title: `${name} failed`, description: (e as Error).message, color: 'error' })
  }
  /**
   * What the palette did to a session or a run (a stop, a start, a mark), said on the line only while the list that shows it is not
   * in view (a phone away from its Sessions page, the sidebar folded to its rail): the palette acts from any page.
   */
  const list = useSessionsListShown()
  function did(m: Parameters<typeof msg.add>[0]) {
    if (!list.shown.value) msg.add(m)
  }
  async function stopSession(s: SessionInfo) {
    try {
      await api.stop(s.id)
      did({ title: `Stopping ${s.name}`, icon: 'i-lucide-square', color: 'neutral' })
    } catch (e) {
      fail(`Stop ${s.name}`)(e)
    }
  }
  async function stopRun(r: RunInfo) {
    try {
      attention.applyRun(await api.stopRun(r.id))
      did({ title: `Stopping ${r.label || r.name}`, description: "Every member's session is stopped.", icon: 'i-lucide-square', color: 'neutral' })
    } catch (e) {
      fail(`Stop ${r.label || r.name}`)(e)
    }
  }
  async function resumeSession(s: SessionInfo) {
    try {
      const r = s.crew ? await api.resumeRunMember(s.crew.runId, s.crew.member) : await api.resumeSession(s.id)
      if (r.notice) msg.add({ title: `${r.session.name} started anew`, description: r.notice, icon: 'i-lucide-rotate-ccw', color: 'neutral' })
      go(placeOf(r.session.id, {}, r.session))
    } catch (e) {
      msg.add({ title: 'It did not start', description: (e as Error).message, icon: 'i-lucide-triangle-alert', color: 'error' })
    }
  }
  async function resumeRun(r: RunInfo) {
    try {
      const n = await api.resumeRun(r.id)
      attention.applyRun(n)
      go(`/runs/${encodeURIComponent(n.id)}`)
    } catch (e) {
      fail(`Resume ${r.label || r.name}`)(e)
    }
  }
  /** Copy a view link now: made and copied at once; the toast says where it reaches, with the rendezvous note the Share dialog gives. */
  async function copyViewLink(s: SessionInfo) {
    try {
      const made = await api.createLink(s.id, { role: 'view', ttlSeconds: 7200 })
      const note = made.rendezvous ? `Made here, not on ${made.rendezvous.server}: ${made.rendezvous.error}` : made.remote ? 'Minted by the switchyard: it works from anywhere.' : 'It works where this server is reachable.'
      await copy(made.url, `View link to ${s.name} copied`, note)
    } catch (e) {
      fail(`Link to ${s.name}`)(e)
    }
  }
  function answer(s: SessionInfo, i: number, question: string | undefined) {
    const o = s.attention?.options?.[i]
    if (o) quick.choose(s, o, { question }).catch((e) => msg.add({ title: `${s.name}: not answered`, description: (e as Error).message, color: 'error' }))
  }
  /**
   * Sends a reply line: what became of it (ReplyOutcome, without `left`; a failure by its code, replyOutcomeOf), `left` called as
   * it leaves the page; a failure is said in a toast (#654: the row's field keeps a line refused).
   */
  function reply(s: SessionInfo, text: string, question: string | undefined, left?: () => void): Promise<ReplyOutcome> {
    return quick.reply(s, text, { question, sent: left }).then(
      (sent): ReplyOutcome => (sent ? 'sent' : 'held'),
      (e): ReplyOutcome => {
        const answered = (e as { code?: unknown } | null)?.code === QUESTION_ANSWERED
        msg.add({ title: `${s.name}: not sent`, description: answered ? `${(e as Error).message}. ${LINE_KEPT}` : (e as Error).message, color: 'error' })
        return replyOutcomeOf(e)
      },
    )
  }
  /** A line a session refused (#322), by session: the row's field opens with it again, to send as it is or change. */
  const sayDrafts = reactive(new SayDrafts())
  /**
   * Types a line into a session that is not asking (#303); one waiting on a prompt, or not running, is refused with the
   * broadcast's words. The owner's word says it was typed (#322: submit_ok, or its refusal, the line kept for the field); an
   * older owner says nothing, and the line is said sent.
   */
  async function say(s: SessionInfo, text: string) {
    const line = text.trim()
    if (!line) return
    // A line already on its way to this session: this one is not sent, said so, and the one on its way keeps its generation,
    // so its own word still settles its draft (second whole-batch round).
    if (quick.sending.value.has(s.id)) {
      msg.add({ title: `${s.name}: a line is already on its way`, description: 'Its word comes first; type this one again after it.', icon: 'i-lucide-hourglass', color: 'warning' })
      return
    }
    // This send's generation: its outcome settles the draft unless a newer send began since (whole-batch round).
    const gen = sayDrafts.begin(s.id)
    const said = (outcome: SayOutcome) => {
      const r = sayWords(s.name, line, outcome)
      sayDrafts.settle(s.id, gen, r.keepDraft, line)
      msg.add({ ...r.toast, icon: r.keepDraft ? 'i-lucide-triangle-alert' : 'i-lucide-keyboard' })
    }
    const live = attention.sessions.value.find((x) => x.id === s.id) ?? s
    const reason = live.attention?.state === 'needs_input' ? 'needs_input' : sessionLive(live.status) ? null : 'not_running'
    if (reason) {
      said({ refused: skipWords(reason) })
      return
    }
    // Looked at again once the connection is up, the latest this page knows: a prompt that came meanwhile refuses the line; the
    // owner's own guard (unlessWaiting) holds what comes after that look. The outcome comes back typed, sent, refused (nothing
    // typed: the line kept for the field) or not confirmed (not offered again); null while a line is already on its way.
    const outcome = await quick.say(s, line, { waiting: () => attention.sessions.value.find((x) => x.id === s.id)?.attention?.state === 'needs_input' })
    if (outcome) said(outcome)
  }
  async function signal(s: SessionInfo, state: 'needs_input' | 'working' | 'clear') {
    try {
      await api.setAttention(s.id, state, undefined)
      did({ title: state === 'clear' ? `${s.name}: mark cleared` : `${s.name} marked as ${state === 'needs_input' ? 'needs you' : 'working'}`, icon: 'i-lucide-check', color: 'neutral' })
    } catch (e) {
      fail('Signal')(e)
    }
  }
  async function broadcast(r: RunInfo, text: string) {
    try {
      const res = await api.broadcastRun(r.id, { text })
      const sent = res.sent?.length ?? 0
      const skipped = res.skipped?.length ?? 0
      msg.add({ title: `Sent to ${sent}${skipped ? `, ${skipped} skipped` : ''}`, description: skipped ? res.skipped.map((m) => `${m.member}: ${skipWords(m.reason)}`).join(' · ') : undefined, icon: 'i-lucide-megaphone', color: skipped ? 'warning' : 'success' })
    } catch (e) {
      // The run bar's own word for a line that reached nobody.
      msg.add({ title: 'Not sent', description: (e as Error).message, color: 'error' })
    }
  }
  // A crew's launch opens its sheet on the crew's page (useCrewLaunch): only the sheet's Launch starts the run.
  const crewLaunch = useCrewLaunch()
  function launchCrew(c: CrewSummary, label?: string) {
    ctx.close()
    void crewLaunch.ask(c.id, label ?? '')
  }
  async function startMember(r: RunInfo, name: string) {
    try {
      attention.applyRun(await api.startRunMember(r.id, name))
      did({ title: `${name} started`, icon: 'i-lucide-play', color: 'success' })
    } catch (e) {
      fail(`Start ${name}`)(e)
    }
  }
  async function installHooks(id: string, name: string) {
    try {
      await api.installIntegration(id)
      msg.add({ title: `${name}: hooks installed`, icon: 'i-lucide-check', color: 'success' })
      void loadIntegrations()
    } catch (e) {
      fail(`Install ${name}`)(e)
    }
  }
  /** A path opens in the page's own editor (a page has its own tabs); a page without one says so. */
  function openFile(path: string, line?: number) {
    const page = palette.page.value
    if (!page?.openFile) {
      msg.add({ title: 'Open a session first', description: 'A path opens in the editor of the session page you are on.', color: 'neutral' })
      return
    }
    // As the Files box does: a relative path is the session's working directory's.
    page.openFile({ path: resolveTyped(page.cwd || '/', path), line })
    ctx.close()
  }

  // ---------------------------------------------------------------------------
  // Rows.

  /** Open Files / Chat / Activity / People: the page's own inspector when the row is this page's session, else its page by ?tab= (whole-batch round). */
  function openView(s: SessionInfo, view: 'explorer' | 'chat' | 'activity' | 'people', tab: string) {
    const page = palette.page.value
    if (page?.sessionId === s.id && page.showView) {
      ctx.close()
      page.showView(view)
      return
    }
    go(placeOf(s.id, { tab }, s))
  }

  /**
   * A reply or answer verb is bound to the question its row first showed in this open (as a row's draft is), by the session
   * alone, whatever the line becomes as it is typed: another question meanwhile leaves the row disabled, saying so, rather than
   * sending the line to the new question (whole-batch rounds).
   */
  const verbDrafts = new Map<string, string | undefined>()
  function boundQuestion(key: string, current: string | undefined): string | undefined {
    if (!verbDrafts.has(key)) verbDrafts.set(key, current)
    return verbDrafts.get(key)
  }

  /** A session's row: the sidebar's grammar, its actions under →, Enter opens it. */
  function sessionItem(s: SessionInfo, now: number, extra: Partial<PaletteItem> = {}): PaletteItem {
    const row = sessionRow(s)
    const live = sessionLive(s.status)
    const own = rowActions(
      sessionTarget(s, live),
      {
        open: () => go(placeOf(s.id, {}, s)),
        openRun: () => s.crew && go(`/runs/${encodeURIComponent(s.crew.runId)}`),
        share: () => ctx.share({ sessionId: s.id, sessionName: s.name }),
        yard: () => go(`/yard?focus=${encodeURIComponent(s.id)}`),
        rename: () => renameModal.show(s),
        clone: () => {
          ctx.close()
          cloneModal.show(s)
        },
        cloneWithOptions: () => {
          ctx.close()
          void cloneModal.withOptions(s)
        },
        stop: () => void stopSession(s),
      },
    ).flat()
    const more: Action[] = [
      { id: 'copy-link', kind: 'session', target: s.id, label: 'Copy a view link now', icon: 'i-lucide-link', kbds: ['shift', 'S'], disabled: !live, run: () => void copyViewLink(s) },
      { id: 'copy-path', kind: 'session', target: s.id, label: 'Copy path', icon: 'i-lucide-folder', run: () => void copy(s.cwd, 'Path copied') },
      ...(s.branch ? [{ id: 'copy-branch', kind: 'session' as const, target: s.id, label: 'Copy branch', icon: 'i-lucide-git-branch', run: () => void copy(s.branch!, 'Branch copied') }] : []),
      ...(s.agentSession?.id ? [{ id: 'copy-agent-session', kind: 'session' as const, target: s.id, label: "Copy the agent's session id", icon: 'i-lucide-hash', run: () => void copy(s.agentSession!.id, 'Session id copied') }] : []),
      { id: 'open-files', kind: 'session', target: s.id, label: 'Open Files', icon: 'i-lucide-folder-open', run: () => openView(s, 'explorer', 'files') },
      { id: 'open-activity', kind: 'session', target: s.id, label: 'Open Activity', icon: 'i-lucide-activity', run: () => openView(s, 'activity', 'activity') },
      { id: 'open-people', kind: 'session', target: s.id, label: 'Open People', icon: 'i-lucide-users', run: () => openView(s, 'people', 'people') },
      { id: 'field', kind: 'session', target: s.id, label: 'Type a line into it', icon: 'i-lucide-keyboard', kbds: ['I'], disabled: !live || s.attention?.state === 'needs_input', run: () => {} },
    ]
    if (isEnded(s.status) && sessionResumeOffered(s, attention.runOf)) more.unshift({ id: 'resume', kind: 'session', target: s.id, label: s.agentSession?.resumable ? 'Resume' : 'Relaunch', icon: s.agentSession?.resumable ? 'i-lucide-history' : 'i-lucide-rotate-ccw', run: () => void resumeSession(s) })
    // The row's place: Needs you, Exited, else among the live ones (Finished and Working are the groups that place it).
    const key = rowState(s)
    const state = key === 'needs' || key === 'exited' ? key : 'running'
    return {
      key: `session:${s.id}`,
      label: s.name,
      detail: row.prompt?.message ?? sessionDetail(s, now),
      words: [s.cwd, shortCwd(s.cwd), s.hostName ?? '', s.hostUser ?? '', s.branch ?? '', s.agentId, agentInitials(s.agentId), s.crew ? (attention.runNames.value[s.crew.runId] ?? '') : ''],
      agentId: s.agentId,
      state,
      status: sessionStatus(s, now),
      session: s,
      prompt: rowPrompt(row),
      run: () => go(placeOf(s.id, {}, s)),
      actions: [...own.filter((a) => a.id !== 'open'), ...more],
      field: live ? { placeholder: `A line for ${s.name}…`, button: 'Type', submit: (text: string) => say(s, text), draft: sayDrafts.get(s.id) } : undefined,
      href: placeOf(s.id, {}, s),
      yardId: s.id,
      runId: s.crew?.runId,
      ...extra,
    }
  }

  /** Answer all (#303): the same question asked by several live sessions, one row whose choices answer every one. */
  function answerAllItems(): PaletteItem[] {
    return sameQuestions(attention.sessions.value.filter((s) => sessionLive(s.status))).map((g) => {
      const names = g.sessions.map((s) => s.name).join(', ')
      return {
        key: `answer-all:${g.sessions.map((s) => s.id).join(',')}`,
        label: `Answer all ${g.sessions.length}: ${names}`,
        detail: g.message,
        words: [g.message, ...g.sessions.map((s) => s.name)],
        icon: 'i-lucide-reply-all',
        state: 'needs',
        prompt: { message: g.message, choices: g.choices, away: false, held: false, placeholder: '', question: undefined },
        answerAll: (i: number) => {
          const o = g.choices[i]
          if (!o) return
          // Each answer that fails says so. What was taken shows in the Needs you count, which every width keeps in view (the
          // sidebar, its rail, a phone's bottom bar): nothing is said of answers still on their way.
          for (const s of g.sessions) quick.choose(s, o, { question: s.attention?.id }).catch((e) => msg.add({ title: `${s.name}: not answered`, description: (e as Error).message, color: 'error' }))
        },
        run: () => go(placeOf(g.sessions[0]!.id, {}, g.sessions[0])),
      }
    })
  }

  /** Launch <agent> here (each agent, in the page's directory) and Launch another like this (#303), when the page has a directory or a session. */
  function launchItems(): PaletteItem[] {
    const page = palette.page.value
    const out: PaletteItem[] = []
    if (page?.cwd) {
      for (const a of palette.catalog.value) out.push({ key: `action:launch-here:${a.id}`, label: `Launch ${a.name} here`, detail: shortCwd(page.cwd), agentId: a.id, run: () => ctx.launch({ agentId: a.id, cwd: page.cwd }) })
    }
    const s = page?.sessionId ? attention.sessions.value.find((x) => x.id === page.sessionId) : undefined
    if (s) {
      // Clone with options… (#434): the Launch dialog filled in with what the session was launched with, its arguments as given and
      // its yolo choice; a hosted session cannot be cloned.
      const hosted = s.kind !== 'server'
      out.push({
        key: `action:launch-like:${s.id}`,
        label: `Launch another like ${s.name}`,
        detail: hosted ? hostedReason(s.hostName) : `${s.agentId} · ${shortCwd(s.cwd)} · its agent, directory, arguments and yolo, to change`,
        agentId: s.agentId,
        disabled: hosted,
        run: () => {
          if (hosted) return
          ctx.close()
          void cloneModal.withOptions(s)
        },
      })
    }
    return out
  }

  function runItem(block: RunBlock, r: RunInfo | undefined): PaletteItem {
    const live = !block.stoppedAt && block.state !== 'exited'
    const own = rowActions(
      { kind: 'run', name: block.title, live, id: block.runId },
      { open: () => go(`/runs/${encodeURIComponent(block.runId)}`), share: () => ctx.share({ runId: block.runId, sessionName: block.title }), stop: () => r && void stopRun(r) },
    ).flat()
    const more: Action[] = []
    if (r && live) {
      more.push({ id: 'broadcast', kind: 'run', target: r.id, label: 'Message the crew…', icon: 'i-lucide-megaphone', run: () => go(`/runs/${encodeURIComponent(r.id)}`) })
      if (runOffer(r).add) more.push({ id: 'add-agent', kind: 'run', target: r.id, label: 'Add agent…', icon: 'i-lucide-user-plus', run: () => go(`/runs/${encodeURIComponent(r.id)}`) })
    }
    if (r && !live) more.push({ id: 'resume-run', kind: 'run', target: r.id, label: 'Resume as new run', icon: 'i-lucide-history', run: () => void resumeRun(r) })
    if (r && live && r.managed) more.push({ id: 'tasks', kind: 'run', target: r.id, label: 'Open the tasks', icon: 'i-lucide-list-checks', run: () => go(`/runs/${encodeURIComponent(r.id)}?view=tasks`) })
    const { detail, status } = runRowLook(block, r)
    return {
      key: `run:${block.runId}`,
      label: block.title,
      detail,
      words: [r?.goal ?? '', r?.cwd ?? '', ...block.members.map((m) => m.session.name)],
      icon: 'i-lucide-play',
      state: block.state === 'needs' || block.state === 'exited' ? block.state : 'running',
      status,
      run: () => go(`/runs/${encodeURIComponent(block.runId)}`),
      actions: [...own.filter((a) => a.id !== 'open'), ...more],
      href: `/runs/${encodeURIComponent(block.runId)}`,
    }
  }

  /** Go to: the rows of the one table (utils/pages.ts), each with its sentence as its second line (so searched). */
  function pageItems(): PaletteItem[] {
    // Needs you's row carries the one number (useNeedsYou), the nav's; no other row counts what needs you.
    const d = oneList.number.value ? needsCount(oneList.list.value) : ''
    const pages: PaletteItem[] = palettePages({ desktop: desktop.isDesktop.value }).map((p) => ({
      key: `go:${p.id}`,
      label: p.id === 'decisions' && d ? `${p.title} · ${d} waiting` : p.title,
      detail: p.about,
      ...(p.words ? { words: [...p.words] } : {}),
      icon: p.icon,
      kbds: [...(p.chord ?? [])],
      run: () => go(p.to),
      href: p.to,
    }))
    return pages
  }

  // ---------------------------------------------------------------------------
  // Dispatch's tickets (docs/plans/dispatch.md, "web/app"; Owner decisions, 11: no new prefix, no new verb): the open tickets of every
  // project in the search, a key or a word of the title finding one, a key typed whole ranking its ticket first; → offers Open, Copy key,
  // Set status…, Set priority…, Assign to me and Launch from the approved plan (DS2).

  /** Assign to me: the display name, as a person, added to the ticket's assignees; one operation, said in a toast. */
  function assignToMe(t: TicketSummary) {
    const name = identity.name.value.trim()
    if (!name) return
    // Queued behind the palette's other edits, and made on the ticket as they left it (usePalette's editTicket).
    void palette.editTicket(t, (x) => ticketOps.editTickets([x], (y) => pickEdit('assignees', y, `person:${name}`, true), { apply: (y) => palette.patchTicket(ticketSummaryOf(y)), done: () => `${t.key} assigned to ${name}` }))
  }

  function ticketItem(t: TicketSummary): PaletteItem {
    const status = statusWord(t.status)
    const name = identity.name.value.trim()
    const mine = !!name && t.assignees.includes(`person:${name}`)
    const assignees = t.assignees.map((a) => (a.startsWith('person:') ? a.slice(7) : a.startsWith('agent:') ? (palette.catalog.value.find((x) => `agent:${x.id}` === a)?.name ?? a.slice(6)) : a))
    const path = ticketPath(t.key)
    return {
      key: `ticket:${t.key}`,
      label: `${t.key} ${t.title}`,
      detail: [status.label, priorityWord(t.priority).label, t.owner ? `owner ${t.owner}` : '', assignees.length ? assignees.join(', ') : ''].filter(Boolean).join(' · '),
      words: [t.key, t.title, t.owner, ...assignees],
      exact: [t.key],
      icon: status.icon,
      run: () => go(path),
      href: path,
      actions: [
        { id: 'open', kind: 'page', target: t.key, label: 'Open', icon: 'i-lucide-arrow-right', run: () => go(path) },
        { id: 'copy-key', kind: 'page', target: t.key, label: 'Copy key', icon: 'i-lucide-copy', kbds: ['C'], run: () => void copy(t.key, `${t.key} copied`) },
        { id: 'set-status', kind: 'page', target: t.key, label: 'Set status…', icon: 'i-lucide-circle-dot', kbds: ['S'], run: () => ctx.pickTicket('status', t) },
        { id: 'set-priority', kind: 'page', target: t.key, label: 'Set priority…', icon: 'i-lucide-signal-high', kbds: ['P'], run: () => ctx.pickTicket('priority', t) },
        { id: 'assign-me', kind: 'page', target: t.key, label: name ? (mine ? `Assigned to you (${name})` : `Assign to me (${name})`) : 'Assign to me: say your name first', icon: 'i-lucide-user-plus', kbds: ['A'], disabled: !name || mine, run: () => assignToMe(t) },
        // DS2: the ticket's page, its launch dialog opened for the approved plan revision (asked first there), or why not said.
        { id: 'launch-approved', kind: 'page', target: t.key, label: 'Launch from the approved plan', icon: 'i-lucide-play', run: () => go(`${path}?launch=approved`) },
      ],
    }
  }

  /** The rows of the tickets read, made once per read (not per keystroke): a query filters them. */
  const ticketRows = computed(() => (admin.hasToken.value ? palette.tickets.value.map(ticketItem) : []))
  /**
   * The Tickets group: the open tickets read (usePalette.tickets), the latest updated first; a key typed whole that none of them has is a
   * row of its own that opens its page (a closed ticket's, one past the most read), which says what it is.
   */
  function ticketItems(query: string): PaletteItem[] {
    if (!admin.hasToken.value) return []
    const rows = [...ticketRows.value]
    // A GitHub item's address pasted (IN1a): the tickets it names, each matched by that address, first.
    rows.splice(0, rows.length, ...withExternalHits(rows, palette.externalHits.value, query, ticketItem))
    const typed = parseTicketKey(query.trim().toUpperCase())
    if (typed && !palette.tickets.value.some((t) => t.key === typed.key)) {
      rows.unshift({ key: `ticket:${typed.key}`, label: `Open ${typed.key}`, detail: 'Not among the open tickets read: its page says what it is', words: [typed.key], exact: [typed.key], icon: 'i-lucide-ticket', run: () => go(ticketPath(typed.key)), href: ticketPath(typed.key) })
    }
    return rows
  }

  /** `>` alone: every action (the page's group goes first, outside this). */
  function actionItems(): PaletteItem[] {
    const out: PaletteItem[] = []
    out.push({ key: 'action:launch', label: 'New work', words: ['Launch an agent'], icon: 'i-lucide-play', kbds: ['N'], run: () => ctx.launch() })
    out.push(...launchItems())
    // New ticket in each project not archived (docs/plans/dispatch.md: `>` gains them), the dialog opened by the palette.
    for (const p of palette.projects.value) {
      out.push({ key: `action:new-ticket:${p.key}`, label: `New ticket in ${p.key}`, detail: p.name, icon: 'i-lucide-ticket-plus', run: () => palette.askNewTicket(p.key) })
      out.push({ key: `action:import:${p.key}`, label: `Import from GitHub into ${p.key}`, detail: `${p.name}: an issue or a pull request, by its address`, icon: 'i-lucide-github', run: () => palette.askImport(p.key) })
    }
    const done = attention.sessions.value.filter((s) => sessionLive(s.status) && sessionStatus(s).key === 'finished')
    out.push({
      key: 'action:stop-done',
      label: `Stop every finished session${done.length ? ` · ${done.length}` : ''}`,
      detail: done.length ? done.map((s) => s.name).join(', ') : 'None has finished',
      icon: 'i-lucide-square',
      disabled: !done.length,
      ask: stopFinishedQuestion(done.map((s) => s.name)),
      run: () => {
        for (const s of done) void stopSession(s)
      },
    })
    const marked = Object.keys(events.marks.value)
    out.push({ key: 'action:clear-marks', label: `Clear the new-event badges${marked.length ? ` · ${marked.length}` : ''}`, icon: 'i-lucide-bell-off', disabled: !marked.length, keepOpen: true, run: () => marked.forEach((id) => events.clearMark(id)) })
    out.push({ key: 'action:alerts', label: 'Alerts…', detail: 'The switches and where each kind of event goes', icon: 'i-lucide-bell', run: () => alertsPanel.show() })
    out.push({ key: 'action:notifications', label: 'Notifications on this device', icon: 'i-lucide-bell', on: settings.settings.value.notifications, run: () => settings.setNotifications(!settings.settings.value.notifications) })
    out.push({ key: 'action:chime', label: 'Chime when a session needs you', icon: 'i-lucide-bell-ring', on: settings.settings.value.chime, run: () => settings.setChime(!settings.settings.value.chime) })
    const needs = events.routes.value.needs_input
    for (const k of ['badge', 'browser', 'wall', 'feed'] as const) {
      const words: Record<typeof k, string> = { badge: 'the sidebar badge', browser: 'an alert on this device', wall: 'the Roundhouse jump', feed: 'the feed in History' }
      out.push({ key: `action:route:${k}`, label: `Needs input → ${words[k]}`, icon: 'i-lucide-route', on: needs[k], run: () => events.setRoute('needs_input', k, !needs[k]) })
    }
    for (const i of integrations.value.filter((i) => i.installable && !i.installed)) out.push({ key: `action:install:${i.id}`, label: `Install hooks for ${i.name}`, icon: 'i-lucide-plug', run: () => void installHooks(i.id, i.name) })
    for (const s of attention.sessions.value.filter((s) => sessionLive(s.status))) out.push({ key: `action:copy-link:${s.id}`, label: `Copy a view link to ${s.name}`, icon: 'i-lucide-link', agentId: s.agentId, run: () => void copyViewLink(s) })
    out.push({ key: 'action:paste-make', label: 'Make a paste invite', icon: 'i-lucide-clipboard-paste', run: () => go('/paste') })
    out.push({ key: 'action:paste-answer', label: 'Answer a paste invite', icon: 'i-lucide-reply', run: () => go('/paste') })
    if (desktop.isDesktop.value) {
      if (update.ready.value) out.push({ key: 'action:update', label: `Install update ${update.ready.value}`, icon: 'i-lucide-circle-arrow-up', run: () => (update.restartFor.value = update.ready.value) })
      out.push({ key: 'action:open-browser', label: 'Open in browser', icon: 'i-lucide-external-link', run: () => void desktop.bridge.value?.openInBrowser() })
      out.push({ key: 'action:server-log', label: 'Server log', icon: 'i-lucide-scroll-text', run: () => void desktop.bridge.value?.showLog() })
      const n = attention.sessions.value.filter((s) => s.kind === 'server' && sessionLive(s.status)).length
      out.push({ key: 'action:restart', label: 'Restart server', icon: 'i-lucide-rotate-ccw', ask: restartQuestion(n), run: () => void desktop.bridge.value?.restartServer() })
      out.push({ key: 'action:settings', label: 'Settings', icon: 'i-lucide-settings', kbds: ['G', 'S'], run: () => go('/settings') })
    }
    out.push({ key: 'action:name', label: 'Your name…', icon: 'i-lucide-user-round', run: () => ctx.name() })
    out.push({ key: 'action:theme', label: 'Toggle theme', icon: 'i-lucide-sun-moon', run: () => (colorMode.preference = colorMode.value === 'dark' ? 'light' : 'dark') })
    out.push({ key: 'action:token', label: admin.hasToken.value ? 'Workbench token…' : 'Set workbench token…', icon: admin.hasToken.value ? 'i-lucide-key-round' : 'i-lucide-lock', run: () => ctx.token() })
    if (admin.hasToken.value) out.push({ key: 'action:forget-token', label: 'Forget token', icon: 'i-lucide-log-out', run: () => admin.clear() })
    out.push({ key: 'action:shortcuts', label: 'Keyboard shortcuts', icon: 'i-lucide-keyboard', kbds: ['?'], run: () => ctx.shortcuts() })
    out.push({ key: 'action:sidebar', label: sidebar.rail.value ? 'Expand the sidebar' : 'Collapse the sidebar to the rail', icon: 'i-lucide-panel-left', kbds: ['meta', 'B'], run: () => sidebar.toggle() })
    out.push({ key: 'action:fullscreen', label: 'Fullscreen', icon: 'i-lucide-maximize', kbds: ['F'], run: () => void fullscreen.toggle() })
    for (const f of foldActions(folds.folds.value)) out.push({ key: `action:fold:${f.key}`, label: f.label, icon: f.folded ? 'i-lucide-chevron-down' : 'i-lucide-chevron-right', run: () => folds.toggle(f.key) })
    return out
  }

  function artifactItems(): PaletteItem[] {
    return [...events.entries.value]
      .reverse()
      .filter((e) => e.event === 'artifact' && e.link)
      .map((e) => ({
        key: `artifact:${e.sessionId}:${e.at}`,
        label: e.message || e.link!,
        detail: `${e.sessionName} · ${e.time}`,
        words: [e.link!],
        icon: 'i-lucide-package',
        run: () => window.open(e.link!, '_blank', 'noopener,noreferrer'),
        href: e.link!,
      }))
  }

  /**
   * The Brakeman group (docs/plans/brakeman.md, PR-7; the Brakeman design review), where the server has Brakeman: each row asks at
   * once from where the person is, a briefing everywhere, the run, the task or the ticket the page shows, under the person's name, and
   * says "Asked as br-n" with Open (useAskBrakeman): the answer comes where it was asked. While Brakeman is off, or another server owns
   * its records, the rows are there and say why they cannot ask. Open Brakeman goes to its page.
   */
  function brakemanItems(): PaletteItem[] {
    if (brakeman.available.value !== true) return []
    const why = askDisabled(brakeman.state.value)
    const ask = (key: string, label: string, body: AskBody, detail?: string): PaletteItem => ({
      key: `brakeman:${key}`,
      label,
      detail,
      icon: 'i-lucide-notebook-pen',
      disabled: !!why,
      note: why || undefined,
      run: () => void asker.tell(body),
    })
    const since = brakeman.sinceNow.value?.since
    const briefing = since ? briefingChipLabel(since.from === 'briefing' ? since.at : undefined) : 'Brief me since the last briefing'
    const out = [ask('briefing', `Ask Brakeman: ${briefing.charAt(0).toLowerCase()}${briefing.slice(1)}`, { kind: 'briefing' })]
    const run = route.path.startsWith('/runs/') ? String(route.params.run ?? '') : ''
    if (run) {
      out.push(ask('explain-run', 'Ask Brakeman: explain this run', { kind: 'explain', subjects: [`run:${run}`] }, attention.runNames.value[run] || run))
      const task = typeof route.query.task === 'string' ? route.query.task : ''
      if (task) out.push(ask('explain-task', 'Ask Brakeman: explain this task', { kind: 'explain', subjects: [`task:${run}/${task}`] }, task))
    }
    const ticket = route.path.startsWith('/dispatch/') && route.params.number ? `${String(route.params.project)}-${String(route.params.number)}` : ''
    if (ticket) {
      out.push(ask('draft-tickets', 'Ask Brakeman: draft tickets from this ticket', { kind: 'draft_tickets', subjects: [`ticket:${ticket}`] }, ticket))
      out.push(ask('propose-crew', 'Ask Brakeman: propose a crew for this ticket', { kind: 'propose_crew', subjects: [`ticket:${ticket}`] }, ticket))
    }
    out.push({ key: 'brakeman:open', label: 'Open Brakeman', icon: 'i-lucide-notebook-pen', kbds: ['G', 'B'], run: () => go('/brakeman') })
    return out
  }

  function sharedItems(): PaletteItem[] {
    return joined.list.value.map((e) => ({
      key: `shared:${e.id}`,
      label: e.name,
      detail: `${e.kind === 'run' ? 'crew' : (e.agentId ?? 'session')} · via ${e.host} · ${e.role}`,
      words: [e.host, e.agentId ?? ''],
      icon: e.kind === 'run' ? 'i-lucide-users' : 'i-lucide-globe',
      state: joinedStatus(e)?.key === 'exited' ? 'exited' : joinedStatus(e) ? 'running' : 'idle',
      status: joinedStatus(e),
      run: () => go(joinedPath(e)),
      actions: rowActions({ kind: 'shared', name: e.name, live: true, id: e.id }, { open: () => go(joinedPath(e)), forget: () => joined.forget(e.id) }).flat(),
      href: joinedPath(e),
    }))
  }

  /** `#`: live runs with their actions, ended runs, members waiting for Start now, then the saved crews. */
  function runModeGroups(now: number): PaletteGroup<PaletteItem>[] {
    const model = sidebarModel(attention.sessions.value, attention.runOf, [], attention.runReadFailed)
    const blocks = [...model.needs, ...model.finished, ...model.working, ...model.exited].filter((it): it is RunBlock => it.kind === 'run')
    const seen = new Set(blocks.map((b) => b.runId))
    const live = blocks.filter((b) => !b.stoppedAt && b.state !== 'exited')
    const ended = blocks.filter((b) => b.stoppedAt || b.state === 'exited')
    const runs: PaletteItem[] = live.map((b) => runItem(b, attention.runOf(b.runId)))
    for (const r of attention.runs.value.filter((r) => !seen.has(r.id) && !r.stoppedAt)) runs.push(runItem({ kind: 'run', id: `run:${r.id}`, runId: r.id, title: r.label || r.name, startedAt: r.startedAt, agents: r.members.length, state: 'running', needs: 0, members: [], items: [] }, r))
    const endedItems: PaletteItem[] = ended.map((b) => runItem(b, attention.runOf(b.runId)))
    const waiting = waitingRows(attention.runs.value, (r, name) => void startMember(r, name))
    const crews: PaletteItem[] = palette.crews.value.map((c) => {
      const elsewhere = c.where === 'host'
      return {
        key: `crew:${c.id}`,
        label: c.name,
        detail: `${c.goal || 'no goal'} · ${c.members.length} ${c.members.length === 1 ? 'member' : 'members'} · ${shortCwd(c.cwd) || 'no folder'}`,
        words: [c.goal, c.cwd, ...c.members.map((m) => m.name), ...c.members.map((m) => m.agentId)],
        icon: 'i-lucide-users',
        note: elsewhere ? 'Runs on another machine: launch it from its Crews page' : undefined,
        disabled: elsewhere,
        run: () => (elsewhere ? go(`/crews/${encodeURIComponent(c.id)}`) : launchCrew(c)),
        field: elsewhere ? undefined : { placeholder: 'Name the run…', maxLength: 60, button: 'Launch named', submit: (label: string) => launchCrew(c, label.trim() || undefined) },
        actions: [
          ...(elsewhere ? [] : [{ id: 'field', kind: 'page' as const, target: c.id, label: 'Launch named…', icon: 'i-lucide-tag', kbds: ['L'], run: () => {} }]),
          { id: 'edit', kind: 'page', target: c.id, label: 'Edit', icon: 'i-lucide-pencil', run: () => go(`/crews/${encodeURIComponent(c.id)}`) },
          { id: 'runs', kind: 'page', target: c.id, label: "The crew's runs", icon: 'i-lucide-list', run: () => go(`/crews/${encodeURIComponent(c.id)}?tab=runs`) },
          {
            id: 'duplicate',
            kind: 'page',
            target: c.id,
            label: 'Duplicate',
            icon: 'i-lucide-copy',
            run: () =>
              void api
                .duplicateCrew(c.id)
                .then((d) => {
                  // Said on the line: the palette is used from any page, and the Crews page may not be in view.
                  msg.add({ title: `${d.name} made`, icon: 'i-lucide-copy', color: 'success' })
                  void palette.loadLists(true)
                })
                .catch(fail(`Duplicate ${c.name}`)),
          },
        ],
        href: `/crews/${encodeURIComponent(c.id)}`,
      }
    })
    const more: PaletteItem[] = [
      { key: 'crews:new', label: 'New crew', icon: 'i-lucide-plus', run: () => go('/crews/new') },
      { key: 'crews:examples', label: 'Load the example crews', detail: EXAMPLES_LINE, icon: 'i-lucide-package-open', run: () => void api.loadExampleCrews().then((r) => { msg.add({ title: `${r.added.length} added${r.skipped.length ? `, ${r.skipped.length} already there` : ''}`, icon: 'i-lucide-package-open', color: 'success' }); void palette.loadLists(true) }).catch(fail('Load the examples')) },
    ]
    void now
    return [
      { id: 'runs', label: 'Runs', rows: runs },
      { id: 'ended', label: 'Ended runs', rows: endedItems },
      { id: 'waiting', label: 'Waiting for a hand', rows: waiting },
      { id: 'crews', label: 'Crews', rows: crews },
      { id: 'crews-more', label: 'Crews · more', rows: more },
    ]
  }

  /**
   * Touched across sessions (#304): the server's index (usePalette.touched, read after the first paint) with the feed's live
   * `file` entries over it; a row of this page's session opens the file in its editor, another session's opens that page
   * with the file (`?open=`).
   */
  function touchedItems(): PaletteItem[] {
    // Nothing without the token: the index is the admin's (whole-batch round).
    if (!admin.hasToken.value) return []
    const page = palette.page.value
    const cwdOf = (id: string) => attention.sessions.value.find((s) => s.id === id)?.cwd
    const feed: FeedFile[] = events.entries.value
      .filter((e): e is FeedEntry => e.event === 'file' && !!e.path)
      .map((e) => ({ sessionId: e.sessionId, sessionName: e.sessionName, cwd: cwdOf(e.sessionId), path: e.path!, op: e.op ?? '', tool: e.tool, by: e.byName, at: e.at }))
    return mergeTouched(palette.touched.value, feed).map((h) => ({
      key: `touched:${h.sessionId}:${h.path}`,
      label: h.rel,
      detail: `${h.sessionName} · ${fileOpWords(h.op)}${h.tool ? ` with ${h.tool}` : ''} · ${feedTime(h.at)}${h.count > 1 ? ` · ${h.count} times` : ''}`,
      words: [h.sessionName, h.tool, h.path],
      icon: 'i-lucide-file-clock',
      run: () => (page?.sessionId === h.sessionId ? openFile(h.path) : go(placeOf(h.sessionId, { open: h.path }))),
      href: page?.sessionId === h.sessionId ? undefined : placeOf(h.sessionId, { open: h.path }),
    }))
  }

  /** `:`: a path opens; then the page's tabs, changes and commits; then Touched across sessions (#304); then Artifacts. */
  function fileModeGroups(rest: string): PaletteGroup<PaletteItem>[] {
    const groups: PaletteGroup<PaletteItem>[] = []
    const m = /^(\S.*?)(?::(\d+))?$/.exec(rest.trim())
    const page = palette.page.value
    if (m && m[1] && /[\\/.]|^[\w-]+$/.test(m[1])) {
      const path = m[1]
      const line = m[2] ? Number(m[2]) : undefined
      groups.push({
        id: 'open',
        label: 'Open',
        pinned: true,
        rows: [{ key: `open:${path}`, label: `Open ${path}${line ? ` at line ${line}` : ''}`, detail: page?.openFile ? 'In this page’s editor' : 'Open a session page first', icon: 'i-lucide-file', disabled: !page?.openFile, run: () => openFile(path, line) }],
      })
    }
    if (page?.files?.length) groups.push({ id: 'page-files', label: page.label, rows: page.files })
    groups.push({ id: 'touched', label: 'Touched', rows: touchedItems() })
    groups.push({ id: 'artifacts', label: 'Artifacts', rows: artifactItems() })
    return groups
  }

  function eventModeGroups(): PaletteGroup<PaletteItem>[] {
    const rows: PaletteItem[] = [...events.entries.value].reverse().slice(0, 200).map((e) => {
      const run = e.event === 'handoff' ? attention.sessions.value.find((s) => s.id === e.sessionId)?.crew?.runId : undefined
      const to = e.event === 'needs_input' ? placeOf(e.sessionId) : run ? `/runs/${encodeURIComponent(run)}` : e.link ? e.link : placeOf(e.sessionId)
      return {
        key: `event:${e.sessionId}:${e.seq}`,
        label: `${e.sessionName}: ${e.detail || e.event}`,
        detail: `${e.event.replace('_', ' ')} · ${e.time}`,
        words: [e.event, e.message ?? '', e.tool ?? '', e.path ?? ''],
        icon: e.event === 'needs_input' ? 'i-lucide-hand' : e.event === 'artifact' ? 'i-lucide-package' : e.event === 'handoff' ? 'i-lucide-arrow-right-left' : 'i-lucide-radio-tower',
        run: () => (e.link && !run && e.event !== 'needs_input' ? window.open(e.link, '_blank', 'noopener,noreferrer') : go(to)),
        href: to,
      }
    })
    return [{ id: 'events', label: 'Events, newest first', rows }]
  }

  function shortcutGroups(): PaletteGroup<PaletteItem>[] {
    return shortcutsModal.groups.value.map((g) => ({
      id: `shortcuts:${g.title}`,
      label: g.title,
      rows: g.rows.map((r) => ({ key: `shortcut:${g.title}:${r.label}`, label: r.label, kbds: r.keys.length ? r.keys : r.terminal, detail: r.terminal && r.keys.length ? `In a terminal: ${r.terminal.join(' + ')}` : undefined, run: () => {}, disabled: true })),
    }))
  }

  // The people Conductor knows (HM1): the first page of GET /api/people, read again with what follows the `@` as `q` while the palette is
  // open in that mode, one read at a time (usePeople's `search`: the latest `q` asked is read after the one under way, a reply older
  // than the last asked is dropped), and a failed one keeps the rows read before.
  watch(
    () => {
      if (!palette.open.value || !admin.hasToken.value) return null
      const { mode, rest } = parsePrefix(palette.query.value)
      return mode === 'people' ? rest : null
    },
    (q) => {
      if (q !== null) void people.search(q)
    },
    { immediate: true },
  )

  function peopleGroups(query: string): PaletteGroup<PaletteItem>[] {
    const page = palette.page.value
    const groups: PaletteGroup<PaletteItem>[] = []
    if (page?.people?.length) groups.push({ id: 'people', label: page.label, rows: page.people })
    // By name only, as the server's `q`: rows read for an earlier query whose detail alone matches are never offered.
    const known = personRows(people.known.value, go, query)
    if (known.length) groups.push({ id: 'known-people', label: 'People', rows: known })
    groups.push({ id: 'you', label: 'You', rows: [{ key: 'action:name', label: 'Your name…', icon: 'i-lucide-user-round', run: () => ctx.name() }] })
    return groups
  }

  // ---------------------------------------------------------------------------
  // Verbs.

  function names(): Named[] {
    const out: Named[] = []
    for (const s of attention.sessions.value) out.push({ kind: 'session', id: s.id, name: s.name, words: [s.cwd, s.hostName ?? '', s.branch ?? '', s.agentId] })
    for (const r of attention.runs.value) out.push({ kind: 'run', id: r.id, name: r.label || r.name, words: [r.goal] })
    for (const c of palette.crews.value) out.push({ kind: 'crew', id: c.id, name: c.name, words: [c.goal] })
    for (const a of palette.catalog.value) out.push({ kind: 'agent', id: a.id, name: a.name, words: [a.id] })
    return out
  }

  function verbRow(v: ParsedVerb, now: number): PaletteItem | null {
    const session = (id: string) => attention.sessions.value.find((s) => s.id === id)
    const run = (id: string) => attention.runOf(id) ?? attention.runs.value.find((r) => r.id === id)
    switch (v.verb) {
      case 'stop': {
        if (v.target.kind === 'run') {
          const r = run(v.target.id)
          return r ? { key: `verb:stop:${r.id}`, label: `Stop ${v.target.name}`, detail: 'Every member’s terminal closes. The run can be resumed as a new run.', icon: 'i-lucide-square', ask: stopQuestion({ kind: 'run', name: v.target.name }), run: () => stopRun(r) } : null
        }
        const s = session(v.target.id)
        return s ? { ...sessionItem(s, now), key: `verb:stop:${s.id}`, label: `Stop ${s.name}`, detail: 'Its terminal closes. Resume brings the conversation back from Exited.', ask: stopQuestion({ kind: 'session', name: s.name }), disabled: !sessionLive(s.status), run: () => stopSession(s), actions: undefined, prompt: null } : null
      }
      case 'share': {
        if (v.target.kind === 'run') return { key: `verb:share:${v.target.id}`, label: `Share ${v.target.name} (${v.role})`, detail: `Opens the Share dialog on the run, a ${v.role} link`, icon: 'i-lucide-share-2', run: () => ctx.share({ runId: v.target.id, sessionName: v.target.name }, v.role) }
        const s = session(v.target.id)
        return s ? { key: `verb:share:${s.id}`, label: `${v.role === 'view' ? 'Copy a view link to' : 'Share'} ${s.name}`, detail: v.role === 'view' ? 'The link is made and copied at once' : 'Opens the Share dialog on control', icon: 'i-lucide-share-2', agentId: s.agentId, run: () => (v.role === 'view' ? copyViewLink(s) : ctx.share({ sessionId: s.id, sessionName: s.name }, v.role)) } : null
      }
      case 'answer': {
        const s = session(v.target.id)
        const o = offeredChoices(s?.attention)[v.choice - 1]
        if (!s) return null
        const bound = boundQuestion(`answer:${s.id}`, s.attention?.id)
        const moved = bound !== s.attention?.id
        return { key: `verb:answer:${s.id}`, label: `Answer ${s.name}: ${v.choice}${o ? ` · ${o.label}` : ''}`, detail: moved ? 'The question moved on: read the row again' : o ? (s.attention?.message ?? '') : 'It has no such choice now', icon: 'i-lucide-reply', agentId: s.agentId, disabled: !o || moved, run: () => answer(s, v.choice - 1, bound) }
      }
      case 'reply': {
        const s = session(v.target.id)
        if (!s) return null
        const none = noReply(s.attention)
        const asking = s.attention?.state === 'needs_input' && none === undefined
        const bound = boundQuestion(`reply:${s.id}`, s.attention?.id)
        const moved = bound !== s.attention?.id
        return { key: `verb:reply:${s.id}`, label: `Reply to ${s.name}: “${v.text}”`, detail: moved ? 'The question moved on: read the row again' : asking ? (s.attention?.message ?? 'Typed, then Enter a quarter of a second later') : (none ?? 'It is not asking a question a reply can answer'), icon: 'i-lucide-reply', agentId: s.agentId, disabled: !asking || moved, run: () => reply(s, v.text, bound) }
      }
      case 'say': {
        const s = session(v.target.id)
        if (!s) return null
        const waiting = s.attention?.state === 'needs_input'
        return { key: `verb:say:${s.id}`, label: `Say to ${s.name}: “${v.text}”`, detail: waiting ? skipWords('needs_input') : sessionLive(s.status) ? 'Typed as a line, Enter a quarter of a second later' : skipWords('not_running'), icon: 'i-lucide-keyboard', agentId: s.agentId, disabled: waiting || !sessionLive(s.status), run: () => say(s, v.text) }
      }
      case 'broadcast': {
        const r = run(v.target.id)
        if (!r) return null
        const typed = r.members.filter((m) => m.status === 'running' && !m.needsInput)
        const skipped = r.members.filter((m) => m.status !== 'running' || m.needsInput)
        return { key: `verb:broadcast:${r.id}`, label: `Message to ${v.target.name}: “${v.text}”`, detail: `Send to ${typed.length}${skipped.length ? ` · skipped: ${skipped.map((m) => m.name).join(', ')}` : ''}`, icon: 'i-lucide-megaphone', disabled: !typed.length, run: () => broadcast(r, v.text) }
      }
      case 'launch':
        return { key: `verb:launch:${v.target.id}`, label: `Launch ${v.target.name}${v.dir ? ` in ${v.dir}` : ''}`, detail: 'Opens the Launch dialog, filled in', icon: 'i-lucide-play', agentId: v.target.id, run: () => ctx.launch({ agentId: v.target.id, cwd: v.dir }) }
      case 'run': {
        const c = palette.crews.value.find((c) => c.id === v.target.id)
        if (!c) return null
        const elsewhere = c.where === 'host'
        return { key: `verb:run:${c.id}`, label: `Run ${c.name}${v.label ? ` as “${v.label}”` : ''}`, detail: elsewhere ? 'Runs on another machine: launch it from its Crews page' : c.goal, icon: 'i-lucide-play', disabled: elsewhere, run: () => launchCrew(c, v.label) }
      }
      case 'resume': {
        if (v.target.kind === 'run') {
          const r = run(v.target.id)
          return r ? { key: `verb:resume:${r.id}`, label: `Resume ${v.target.name} as a new run`, icon: 'i-lucide-history', disabled: !r.stoppedAt, detail: r.stoppedAt ? 'A new run of the same crew' : 'It is still running', run: () => resumeRun(r) } : null
        }
        const s = session(v.target.id)
        return s && sessionResumeOffered(s, attention.runOf) ? { key: `verb:resume:${s.id}`, label: `${s.agentSession?.resumable ? 'Resume' : 'Relaunch'} ${s.name}`, detail: isEnded(s.status) ? (s.agentSession?.resumable ? 'The conversation comes back from Exited' : 'Nothing to resume: it starts anew') : 'It is still running', icon: 'i-lucide-history', agentId: s.agentId, disabled: !isEnded(s.status), run: () => resumeSession(s) } : null
      }
      case 'open':
        return { key: `verb:open:${v.path}`, label: `Open ${v.path}${v.line ? ` at line ${v.line}` : ''}`, detail: palette.page.value?.openFile ? 'In this page’s editor' : 'Open a session page first', icon: 'i-lucide-file', disabled: !palette.page.value?.openFile, run: () => openFile(v.path, v.line) }
      case 'mark': {
        const s = session(v.target.id)
        const state = v.state === 'waiting' ? 'needs_input' : v.state
        return s ? { key: `verb:mark:${s.id}`, label: `Mark ${s.name} as ${v.state === 'clear' ? 'clear' : v.state}`, icon: 'i-lucide-hand', agentId: s.agentId, run: () => signal(s, state) } : null
      }
      case 'go': {
        const p = PAGES.find((p) => p.id === v.page)
        return p ? { key: `verb:go:${v.page}`, label: `Go to ${p.title}`, icon: p.icon, run: () => go(p.to) } : null
      }
    }
  }

  // The open durable decisions (Program item DR1), of every run as the one list holds them: "Answer dr-7: …", Enter opening its card in
  // the app's modal, one row per decision. A decision a session's shown question mirrors is that row too (its detail names the session),
  // so the session is listed among the running ones, not again in Needs you (sessionGroups).
  function decisionItems(open: readonly Decision[], inSession: (id: string) => string | undefined): PaletteItem[] {
    const rows: PaletteItem[] = answerRows(open, (id) => decisionModal.open(id), inSession)
    // The store's list is cut (Codex's round 2 on #719): said by a row of its own, whether or not a row of the list read is here.
    const cut = cutNotice(decisions.cut.value, rows.length)
    if (cut) rows.push({ key: 'decisions-cut', label: cut, detail: 'Enter opens Dispatch', icon: 'i-lucide-info', run: () => go('/dispatch') })
    // Its last read failed (Codex's round 3 on #719): said by a row of its own until a read succeeds; Enter reads it again now.
    const stale = staleNotice(decisions.stale.value.since, decisions.stale.value.error)
    if (stale) rows.push({ key: 'decisions-stale', label: stale, detail: 'Enter reads the decisions again', icon: 'i-lucide-triangle-alert', run: () => void decisions.read() })
    return rows
  }

  // ---------------------------------------------------------------------------
  // The groups for a query.

  function searchGroups(query: string, now: number): PaletteGroup<PaletteItem>[] {
    const page = palette.page.value
    const needsList = oneList.items.value
    const model = sidebarModel(attention.sessions.value, attention.runOf, needsList, attention.runReadFailed)
    // One Needs you group (the UX review's P3): every item of the one list once, then the sessions by the sidebar's sections.
    const rows = sessionGroups(model, needsList, { answerAll: answerAllItems, session: (s) => sessionItem(s, now), decisions: decisionItems, item: (it) => needsItemRow(it, go) })
    const blocks = [...model.needs, ...model.finished, ...model.working].filter((it): it is RunBlock => it.kind === 'run' && !it.stoppedAt && it.state !== 'exited')
    const groups: PaletteGroup<PaletteItem>[] = [
      { id: 'needs', label: 'Needs you', pinned: true, rows: rows.needs },
      ...(page ? [{ id: 'page', label: page.label, pinned: true, rows: page.rows }] : []),
      // Finished, then Working, in the sidebar's order (the UX review's P4).
      { id: 'finished', label: 'Finished', rows: rows.finished },
      { id: 'working', label: 'Working', rows: rows.working },
    ]
    if (rows.exited.length) {
      if (query || showExited.value) groups.push({ id: 'exited', label: 'Exited', rows: rows.exited })
      else groups.push({ id: 'exited', label: 'Exited', rows: [{ key: 'exited:unfold', label: `${rows.exited.length} exited ${rows.exited.length === 1 ? 'session' : 'sessions'}`, detail: 'Enter unfolds them', icon: 'i-lucide-chevron-right', keepOpen: true, run: () => (showExited.value = true) }] })
    }
    groups.push({ id: 'runs', label: 'Runs', rows: blocks.map((b) => runItem(b, attention.runOf(b.runId))) })
    // A ticket's key typed whole puts the Tickets group first after Needs you and the page's, so Enter opens that ticket.
    const tickets: PaletteGroup<PaletteItem> = { id: 'tickets', label: 'Tickets', rows: ticketItems(query) }
    if (parseTicketKey(query.trim().toUpperCase()) || (query.trim() && palette.externalHits.value.url === query.trim() && palette.externalHits.value.tickets.length)) groups.splice(page ? 2 : 1, 0, tickets)
    else groups.push(tickets)
    groups.push({ id: 'shared', label: 'Shared with you', rows: sharedItems() })
    groups.push({ id: 'artifacts', label: 'Artifacts', rows: artifactItems() })
    groups.push({ id: 'goto', label: 'Go to', rows: pageItems() })
    groups.push({ id: 'brakeman', label: 'Brakeman', rows: brakemanItems() })
    groups.push({ id: 'actions', label: 'Actions', rows: actionItems() })
    // One row per durable decision, whatever group gives it: Needs you's "Answer dr-7" first, which opens its card.
    return oneRowPerDecision(groups, (key) => rowDecision(key, attention.sessions.value))
  }

  /** The groups for the query as typed: the mode by its prefix, a verb when the line reads as one, ranked. */
  function groupsFor(query: string): { mode: ReturnType<typeof parsePrefix>['mode']; groups: PaletteGroup<PaletteItem>[]; verb: ParsedVerb | null } {
    const now = ctx.now()
    const { mode, rest } = parsePrefix(query)
    const r = recent.value
    if (mode === 'search') {
      const verb = rest ? parseVerb(rest, names()) : null
      if (verb) {
        const row = verbRow(verb, now)
        if (row) return { mode, verb, groups: [{ id: 'verb', label: 'Do', pinned: true, rows: [row] }, ...rank(searchGroups(rest, now).filter((g) => g.id === 'needs'), '', r, now)] }
      }
      // The Tickets group shows its first rows as ranked: a few with nothing typed (those used lately, then the latest updated), more
      // once something is; the rest are found by typing.
      // History's five best rows from three characters, after Tickets and before Shared with you, as the server ranked them.
      const ranked = capGroup(rank(searchGroups(rest, now), rest, r, now), 'tickets', rest ? TICKETS_MATCHED : TICKETS_IDLE)
      return { mode, verb: null, groups: placeAfter(ranked, historyRows.searchGroup(rest, now), HISTORY_AFTER) }
    }
    if (mode === 'actions') {
      const page = palette.page.value
      const groups: PaletteGroup<PaletteItem>[] = [...(page ? [{ id: 'page', label: page.label, pinned: true, rows: page.rows }] : []), { id: 'actions', label: 'Actions', rows: actionItems() }, { id: 'goto', label: 'Go to', rows: pageItems() }]
      // A verb typed under `>` reads as under no prefix: "> stop docs" is the verb, first.
      const verb = rest ? parseVerb(rest, names()) : null
      const row = verb ? verbRow(verb, now) : null
      return { mode, verb: row ? verb : null, groups: [...(row ? [{ id: 'verb', label: 'Do', pinned: true, rows: [row] }] : []), ...rank(groups, rest, r, now)] }
    }
    if (mode === 'runs') return { mode, verb: null, groups: rank(runModeGroups(now), rest, r, now) }
    if (mode === 'files') {
      const groups = fileModeGroups(rest)
      // The typed path is the query: the rows beneath are filtered by it, the Open row stays.
      return { mode, verb: null, groups: rank(groups, rest.replace(/:\d+$/, ''), r, now) }
    }
    // The People group shows its first rows as ranked, as Tickets does; the rest are found by typing.
    if (mode === 'people') return { mode, verb: null, groups: capPeople(rank(peopleGroups(rest), rest, r, now), rest) }
    if (mode === 'events') return { mode, verb: null, groups: rank(eventModeGroups(), rest, r, now) }
    if (mode === 'history') return { mode, verb: null, groups: historyRows.modeGroups(rest, now) }
    return { mode, verb: null, groups: rank(shortcutGroups(), rest, r, now) }
  }

  return { groupsFor, readRecentNow, recent, loadIntegrations, showExited, answer, reply }
}
