import { sessionPlace } from '~/utils/memberStrip'
import { effectScope, type Ref } from 'vue'
import type { RunInfo, SessionInfo } from './useSessions'
import { ApiError, serverSaid } from './useApi'
import { attentionWords, liveSession, attentionFavicon, alerting, needingInput, newlyNeedingInput, playChime } from '~/utils/attention'
import { eventAlert, type RoutedEvent } from '~/utils/events'
import { formedCrew } from '~/utils/activity'
import { desktopBridge } from '~/utils/desktop'
import type { ActivityEntry, ChatMessage, Room, SessionActivity } from '~/utils/protocol'
import { EventsLink, type EventsTry } from '~/utils/eventsLink'
import { asRoom } from '~/utils/room'
import { RunStore } from '~/utils/runs'
import { restsIn } from '~/utils/status'
import { decisionsLive } from './useDecisions'
import { asDispatchEvent, asDispatchRead, dispatchLive } from './useDispatchLive'
import { asBrakemanEvent, brakemanLive, brakemanStream } from './useBrakeman'
import { capacityLive } from './useCapacity'
import { inboxLive } from './useInbox'
import { connection } from './useReadError'
import { notificationTarget } from '~/utils/inbox'
import { asBrakemanNeedsYou, briefAlert, type BrakemanNeedsYou } from '~/utils/brakemanAlert'
import { needsCount } from '~/utils/needsYou'

const SETTINGS_KEY = 'conductor.attention.settings'
/** Shortest gap between two chimes, so a burst of routed events plays one. */
const CHIME_GAP_MS = 1500
let lastChime = 0
let stopEvents: (() => void) | undefined
/**
 * The one owner of the events stream and of what runs beside it (the read every 3 s while it is down, the token's watcher): made by the
 * first `start`, whichever page calls it, and the same for every caller of useAttention after it.
 */
let owner: { link: EventsLink; stop: () => void } | undefined
/** The runs of the live store: one per app, made by the first useAttention. */
let runStore: RunStore | undefined
/** What is told of each session the server removed (the events stream's `removed`): `onSessionRemoved`. */
const removedListeners = new Set<(id: string) => void>()

/**
 * Calls `f` with the id of each session the server removes, as the events stream says it (a confirmed removal; a list that merely no
 * longer names a session is not one). Returns the function that stops it.
 */
export function onSessionRemoved(f: (id: string) => void): () => void {
  removedListeners.add(f)
  return () => removedListeners.delete(f)
}

export interface AttentionSettings {
  notifications: boolean
  chime: boolean
  /** Brakeman's background briefs with a decision alert, under the two switches above; absent (a browser's settings before it) reads on. */
  briefs: boolean
}

const DEFAULT_SETTINGS: AttentionSettings = { notifications: false, chime: false, briefs: true }

/** The settings this browser keeps, over the defaults: a key missing reads as its default, an unknown one harms nothing. */
export function readSettings(): AttentionSettings {
  try {
    const raw = localStorage.getItem(SETTINGS_KEY)
    if (raw) return { ...DEFAULT_SETTINGS, ...JSON.parse(raw) }
  } catch {
    /* ignore */
  }
  return { ...DEFAULT_SETTINGS }
}

/** Persisted user preferences for attention alerts. */
export function useAttentionSettings() {
  const settings = useState<AttentionSettings>('attentionSettings', () => (import.meta.client ? readSettings() : { ...DEFAULT_SETTINGS }))
  const permission = useState<NotificationPermission | 'unsupported'>('notificationPermission', () =>
    import.meta.client && 'Notification' in window ? Notification.permission : 'unsupported',
  )

  function save() {
    try {
      localStorage.setItem(SETTINGS_KEY, JSON.stringify(settings.value))
    } catch {
      /* ignore */
    }
  }

  async function setNotifications(on: boolean) {
    if (on && permission.value !== 'granted' && permission.value !== 'unsupported') {
      permission.value = await Notification.requestPermission()
      on = permission.value === 'granted'
    }
    settings.value = { ...settings.value, notifications: on }
    save()
  }

  function setChime(on: boolean) {
    settings.value = { ...settings.value, chime: on }
    save()
    if (on) playChime()
  }

  function setBriefs(on: boolean) {
    settings.value = { ...settings.value, briefs: on }
    save()
  }

  return { settings, permission, setNotifications, setChime, setBriefs }
}

interface AttentionStore {
  sessions: Map<string, SessionInfo>
  connected: boolean
  started: boolean
  /** The first snapshot of the sessions has been applied: an empty map means no sessions, not none read yet (#359). */
  loaded: boolean
  /** Sessions have been read with the token held now: what the pages show is as of then while the connection is away. */
  read: boolean
  /** Why the sessions could not be read, while none were: a connection that goes away later is `lost`, which the bar says (#1413). */
  error: string
  /** The connection is lost (EventsLink): since when nothing was heard (ms since the epoch); null while it is not. */
  lost: number | null
  /** A press of Try now is being tried. */
  trying: boolean
  /** What the machine has left and what the crews take, as last told; null before the first. */
  room: Room | null
}

/** The reply is the events stream itself: not a page put in front of the server (a sign-in page, a portal), often after a redirect. */
function isStream(res: Response): boolean {
  return res.status === 200 && !res.redirected && res.headers.get('content-type')?.split(';')[0]?.trim().toLowerCase() === 'text/event-stream'
}

/**
 * The events stream's request, sent with the workbench token held as it is made; null when it is refused (401). The server answers it
 * with the stream for an operator's credential alone (the workbench token, and, where an identity provider is registered, a credential
 * the provider admits with the admin grant), so the stream itself answering (200, not reached through a redirect, `text/event-stream`)
 * is the acceptance that keeps a link's token. A `401` is the refusal, however it was reached. Acceptance and refusal are that token's,
 * judged by `admin.answered` when they land, so a reply for a token since replaced does not ask for the token again (#281); every other
 * reply that is not a plain success of the stream (another status or type, one reached through a redirect, or none) decides nothing. A page in a desktop app that opens agents' links says so (#436): while it streams, an agent's link waits for
 * its claim.
 */
export async function openEvents(url: string, admin: { token: Ref<string>; answered: (sent: string, accepted: boolean) => void }, desktop: boolean, signal: AbortSignal): Promise<Response | null> {
  const sent = admin.token.value
  const headers: Record<string, string> = { Authorization: `Bearer ${sent}` }
  if (desktop) headers['X-Conductor-Desktop'] = '1'
  const res = await fetch(url, { headers, signal })
  const accepted = isStream(res)
  if (accepted || res.status === 401) admin.answered(sent, accepted)
  return res.status === 401 ? null : res
}

/** The live session store behind useAttention, for readers that must not start it (useEvents). */
export function useAttentionStore() {
  return useState<AttentionStore>('attentionStore', () => ({ sessions: new Map(), connected: false, started: false, loaded: false, read: false, error: '', lost: null, trying: false, room: null }))
}

/**
 * Live session state for the whole app: one streaming fetch of
 * /api/events (workbench token in the Authorization header, never in the URL)
 * with polling as a fallback. Drives badges, counters, the tab title, the
 * favicon, browser notifications and the chime, as the Alerts rules route
 * them, and hands every activity entry to useEvents.
 */
export function useAttention() {
  const store = useAttentionStore()
  const version = useState<number>('attentionVersion', () => 0)
  const admin = useWorkbenchToken()
  const { httpBase } = useApiBase()
  const api = useSessions()
  const events = useEvents()
  const unread = useChatUnread()
  const { settings } = useAttentionSettings()
  const msg = useLine()
  const opens = useLinkOpens()

  // The sessions whose agent rests by their run's word, as one string: the list is made anew when they change, not at each update of a run.
  const resting = computed(() => {
    void version.value
    return Array.from(store.value.sessions.values()).filter((s) => s.crew && restsIn(runOf(s.crew.runId), s.id)).map((s) => s.id).join()
  })
  const sessions = computed(() => {
    void version.value
    const rest = new Set(resting.value.split(','))
    return Array.from(store.value.sessions.values(), (s) => (rest.has(s.id) ? { ...s, rests: true } : s)).sort((a, b) => b.createdAt.localeCompare(a.createdAt))
  })

  // The runs, beside the sessions: read on every snapshot (a stream that
  // starts, or starts again), when a run event names one, and when a member
  // session of one changes status; never on a timer. A reply older than one
  // already applied is dropped (RunStore's tickets).
  const runsVersion = useState<number>('attentionRunsVersion', () => 0)
  const runs: RunStore = (runStore ??= new RunStore(
    {
      // A scheduled read aborted at the store's bound (RUN_READ_MS).
      get: (id, signal) =>
        api.getRun(id, signal).catch((e) => {
          if (e instanceof ApiError && e.status === 404) return null
          throw e
        }),
      list: () => api.listRuns(),
    },
    () => runsVersion.value++,
  ))
  /** Every run the server keeps, newest first. */
  const runList = computed<RunInfo[]>(() => {
    void runsVersion.value
    return runs.list()
  })
  /** The runs' names by id, for the sidebar's run headers. */
  const runNames = computed<Record<string, string>>(() => Object.fromEntries(runList.value.map((r) => [r.id, r.label || r.name])))
  /** The run with this id as last read, if the store has it. */
  function runOf(id: string): RunInfo | undefined {
    void runsVersion.value
    return runs.runs.get(id)
  }
  /** Whether the last read of the run failed and none has answered since (RunStore.readFailed): the sidebar then judges it by its rows. */
  function runReadFailed(id: string): boolean {
    void runsVersion.value
    return runs.readFailed(id)
  }
  const needsInput = computed(() => needingInput(sessions.value))
  const count = computed(() => needsInput.value.length)
  const connected = computed(() => store.value.connected)
  /** Whether a snapshot of the sessions has been read: a page that leaves when there is nothing waits for it (#359). */
  const loaded = computed(() => store.value.loaded)
  const error = computed(() => store.value.error)
  /** The connection is lost, as of when; null while it is not (a short drop says nothing), and before anything was read: the page says that. */
  const lost = computed(() => (store.value.read ? store.value.lost : null))
  const trying = computed(() => store.value.trying)
  const room = computed(() => store.value.room)

  function bump() {
    version.value++
  }

  // Each change also settles the activity entries useEvents holds for the
  // session change that carries their state; a snapshot also drops the holds
  // and badges of sessions it no longer lists.
  function replaceAll(list: SessionInfo[]) {
    const next = new Map(list.map((s) => [s.id, liveSession(s)]))
    react(store.value.sessions, next)
    store.value.sessions = next
    store.value.loaded = true
    store.value.read = true
    bump()
    events.retain(new Set(next.keys()))
    events.settle()
  }

  function upsert(raw: SessionInfo) {
    const s = liveSession(raw)
    const prev = new Map(store.value.sessions)
    // A member that starts, ends or goes changes its run as the run reports it.
    if (s.crew && prev.get(s.id)?.status !== s.status) runs.schedule(s.crew.runId)
    store.value.sessions.set(s.id, s)
    react(prev, store.value.sessions)
    bump()
    events.settle(s.id)
  }

  function remove(id: string) {
    const gone = store.value.sessions.get(id)
    if (gone?.crew) runs.schedule(gone.crew.runId)
    store.value.sessions.delete(id)
    bump()
    events.forget(id)
    unread.forget(`session:${id}`)
    for (const f of removedListeners) f(id)
  }

  /**
   * Alerts for sessions that newly need input, when the Alerts rules route
   * needs_input to Browser. They come from the session state, so each prompt
   * alerts once. A quiet session's question (a background Brakeman turn's)
   * stays in Needs you and alerts no one (alerting).
   */
  function react(prev: Map<string, SessionInfo>, next: Map<string, SessionInfo>) {
    if (!import.meta.client) return
    const fresh = alerting(newlyNeedingInput(prev, next))
    if (!fresh.length || !events.routes.value.needs_input.browser) return
    for (const s of fresh) notify(`${s.name} needs input`, attentionWords(s.attention) || 'The agent is waiting for you.', `conductor-${s.id}`, () => notificationTarget(window.innerWidth, s.id, s.attention?.id, sessionPlace(s, s.id)))
    chime()
  }

  /** A session that formed a crew: its ticket waits for a person to approve the plan, offered with Open. Nothing navigates on its own. */
  function offerFormedCrew(sessionId: string, entry: ActivityEntry) {
    if (!import.meta.client) return
    const s = store.value.sessions.get(sessionId)
    const formed = formedCrew(s?.name || sessionId, entry)
    if (!formed) return
    msg.add({
      title: formed.title,
      description: 'Nothing starts before you approve its plan.',
      icon: 'i-lucide-users',
      color: 'neutral',
      actions: [{ label: 'Open', icon: 'i-lucide-arrow-right', onClick: () => navigateTo(formed.path) }],
    })
  }

  /** Alerts for any other event the Alerts rules route to Browser: artifact, tool_denied, error, exit_nonzero by default (eventAlert). */
  function reactToEvent(e: RoutedEvent) {
    const alert = eventAlert(e, events.routes.value)
    if (!alert) return
    notify(alert.title, alert.body, alert.tag, () => notificationTarget(window.innerWidth, e.sessionId, undefined, sessionPlace(store.value.sessions.get(e.sessionId), e.sessionId)))
    chime()
  }

  /**
   * A background brief of Brakeman's that holds a decision no earlier one held (the server decides, and sends the event once): a
   * browser notification and the chime, under the two switches and the briefs' own. On the event alone, never on a snapshot, a
   * reconnect, a read or a page load; its click opens the brief, the path built from the validated id. No routing rule covers it.
   */
  function alertBrief(e: BrakemanNeedsYou) {
    if (!import.meta.client || settings.value.briefs === false) return
    const a = briefAlert(e)
    notify(a.title, a.body, a.tag, () => a.path)
    chime()
  }

  /** A browser notification; tapped, it opens what `target` answers then (a session, a question's item below lg, a brief). */
  function notify(title: string, body: string, tag: string, target: () => string) {
    if (!settings.value.notifications || !('Notification' in window) || Notification.permission !== 'granted') return
    try {
      const n = new Notification(title, { body, tag })
      n.onclick = () => {
        window.focus()
        navigateTo(target())
        n.close()
      }
    } catch {
      /* notification blocked */
    }
  }

  function chime() {
    if (!settings.value.chime || Date.now() - lastChime < CHIME_GAP_MS) return
    lastChime = Date.now()
    playChime()
  }

  /** A read that did not reach the server, over what was read before, is no page's to say: the bar says it. The server's own words are. */
  function failed(e: unknown) {
    store.value.error = store.value.read && !serverSaid(e) ? '' : (e as Error).message
  }

  /** One try of the stream, for its owner (EventsLink): false when the server refused the token. */
  async function stream({ signal, opened, heard }: EventsTry): Promise<boolean> {
    try {
      const res = await openEvents(`${httpBase.value}/api/events`, admin, !!desktopBridge()?.openUrl, signal)
      if (!res) {
        store.value.error = 'Workbench token required'
        return false
      }
      if (!isStream(res) || !res.body) throw new Error(`events ${res.status}`)
      store.value.connected = true
      store.value.error = ''
      opened()
      const reader = res.body.getReader()
      const decoder = new TextDecoder()
      let buf = ''
      for (;;) {
        const { value, done } = await reader.read()
        if (done) return true
        heard()
        buf += decoder.decode(value, { stream: true })
        let idx: number
        while ((idx = buf.indexOf('\n\n')) >= 0) {
          const block = buf.slice(0, idx)
          buf = buf.slice(idx + 2)
          handleBlock(block)
        }
      }
    } catch (e) {
      // Over what was read, the read in the stream's place says it: what the server said to the one before stands until then.
      if (!signal.aborted && !store.value.read) failed(e)
      throw e
    } finally {
      // One ended for another says nothing of the one after it.
      if (!signal.aborted) store.value.connected = false
    }
  }

  /** The stream is down: what is read in its place, once, before its next try. */
  async function down() {
    // What failed as the connection went is the bar's to say.
    decisionsLive().dropped()
    inboxLive().dropped()
    for (const f of [...connection.dropped]) f()
    await instead()
  }

  /**
   * What is read in the stream's place: the sessions, then the decisions. The pages that read again with them do so only when the server
   * answered: with none there, each would only fail beside the bar's words.
   */
  async function instead(wake = false) {
    if (await poll(wake)) decisionsLive().down()
    else void decisionsLive().read()
  }

  function handleBlock(block: string) {
    let event = 'message'
    const data: string[] = []
    for (const line of block.split('\n')) {
      if (line.startsWith('event: ')) event = line.slice(7)
      else if (line.startsWith('data: ')) data.push(line.slice(6))
    }
    if (!data.length) return
    try {
      const payload = JSON.parse(data.join('\n'))
      // A durable decision changed, or the stream came back: the decisions' store reads again (useDecisions; Program item DR1).
      decisionsLive().stream(event, payload)
      // A turn's progress, a brief opened elsewhere, and what may change the Brakeman page's line of what changed since the last
      // briefing (a run's, Dispatch's or a session's event, a session removed): Brakeman's live store follows (useBrakeman).
      brakemanStream(brakemanLive(), event, payload)
      // The decision page lists DR1's records too (docs/plans/decision-inbox.md, PR-3): it reads again on their event.
      if (event === 'decision') void inboxLive().event()
      if (event === 'snapshot') {
        replaceAll(payload as SessionInfo[])
        // What changed while the stream was away: every run, once, and every Dispatch page open.
        runs.readAll().catch(() => {})
        dispatchLive().snapshot()
        brakemanLive().snapshot()
        capacityLive().snapshot()
        void inboxLive().snapshot()
      } else if (event === 'session') {
        upsert(payload as SessionInfo)
        void inboxLive().event()
      } else if (event === 'removed') {
        remove((payload as { id: string }).id)
        void inboxLive().event()
      } else if (event === 'run') {
        void inboxLive().event()
        const r = payload as { id: string; removed?: boolean }
        if (r.removed) runs.remove(r.id)
        else runs.schedule(r.id)
      } else if (event === 'dispatch') {
        // Something of Dispatch's changed: the pages it names or touches read again (useDispatchLive).
        const e = asDispatchEvent(payload)
        if (e) dispatchLive().event(e)
        void inboxLive().event()
      } else if (event === 'dispatch_read') {
        // A read of a GitHub item recorded (IN1a): the ticket pages it touches read again, apart from the events' sequence.
        const n = asDispatchRead(payload)
        if (n) dispatchLive().notice(n)
      } else if (event === 'brakeman') {
        // A Brakeman request changed state: the pages' list and the sidebar's count follow (useBrakeman). Nothing takes the focus.
        const e = asBrakemanEvent(payload)
        if (e) brakemanLive().event(e)
        void inboxLive().event()
      } else if (event === 'brakeman_needs_you') {
        // A background brief holds a decision no earlier one held: it alerts once, here (alertBrief). Nothing takes the focus.
        const e = asBrakemanNeedsYou(data.join('\n'))
        if (e) alertBrief(e)
      } else if (event === 'capacity') {
        // A reading of an agent's usage was kept: the capacity views shown of its key read again (useCapacity). Nothing else moves.
        capacityLive().event(payload)
      } else if (event === 'room') {
        store.value.room = asRoom(payload)
      } else if (event === 'activity') {
        const { sessionId, ...entry } = payload as SessionActivity
        offerFormedCrew(sessionId, entry)
        events.push(sessionId, entry)
      } else if (event === 'open') {
        // A link an agent opened (#436): the desktop app opens it, a plain tab offers it once no app took it (useLinkOpens).
        opens.event(payload, (id) => store.value.sessions.get(id)?.name || id)
      } else if (event === 'chat') {
        // A chat message of a session or a run: the unread counts, for the threads no page has open.
        const { sessionId, runId, ...m } = payload as { sessionId?: string; runId?: string } & ChatMessage
        if (sessionId || runId) unread.accept(sessionId ? `session:${sessionId}` : `run:${runId}`, m)
      }
    } catch {
      /* ignore malformed event */
    }
  }

  /**
   * Reads the sessions; with `wake`, a list answered tries a stream that waits at once, not at the end of its wait. Whether the server
   * answered, with the list or in words of its own.
   */
  async function poll(wake = false): Promise<boolean> {
    if (!admin.token.value || admin.gated.value) return false
    let reached = false
    try {
      const got = await api.list()
      reached = true
      // The first list read, with the connection lost before it: the drop's time starts over, so the bar says nothing beside it.
      if (!store.value.read && store.value.lost !== null) owner?.link.start()
      else if (wake) owner?.link.answered()
      replaceAll(got)
      // The fallback while the stream is down reads the runs with the sessions, and the decision inbox.
      void inboxLive().changed()
      await runs.readAll()
      store.value.error = ''
    } catch (e) {
      failed(e)
      reached ||= serverSaid(e)
    }
    return reached
  }

  /** Starts the live connection once per app; safe to call from every page. */
  function start() {
    if (typeof window === 'undefined' || store.value.started) return
    store.value.started = true
    stopEvents?.()
    stopEvents = events.onEvent(reactToEvent)
    owner?.stop()
    const link = new EventsLink({ open: stream, down })
    link.changed = () => {
      store.value.lost = link.lost
      store.value.trying = link.trying
    }
    /**
     * Opens the stream with the token held now. The one before goes first, even with no token: after "Forget token" it must not refill
     * the store. While the page to connect shows, it is not asked for with the missing or refused token: it opens once one is taken.
     */
    const open = () => {
      store.value.connected = false
      if (admin.token.value && !admin.gated.value) link.start()
      else link.stop()
    }
    const away = () => store.value.read && !store.value.connected
    decisionsLive().away = away
    inboxLive().away = away
    connection.away = away
    open()
    const pollTimer = window.setInterval(() => {
      // While the stream is down, or open but without its first snapshot yet (a stall before it), the list is read
      // directly, so that a page waiting for the sessions to be read (#359) is not left waiting.
      if ((!store.value.connected || !store.value.loaded) && document.visibilityState === 'visible' && !admin.gated.value) {
        void instead(true)
      }
    }, 3000)
    const scope = effectScope(true)
    owner = {
      link,
      stop: () => {
        window.clearInterval(pollTimer)
        scope.stop()
        link.stop()
      },
    }
    // Another token: what the store holds goes and the stream opens with it. The page to connect shown: the stream stays shut; gone
    // (a token taken, the same one again among them), the stream opens once, and its snapshot reads the rest as at a first load.
    scope.run(() =>
      watch(
        () => [admin.token.value, admin.gated.value] as const,
        ([token, gated], [before, wasGated]) => {
          if (token !== before) {
            store.value.sessions = new Map()
            store.value.read = false
            bump()
            runs.clear()
            events.reset()
          }
          if (gated || token !== before || wasGated) open()
        },
      ),
    )
  }

  /** Try now: the stream is tried at once, by its one owner, whoever asks. */
  function tryNow() {
    owner?.link.tryNow()
  }

  function stop() {
    owner?.stop()
    owner = undefined
    stopEvents?.()
    stopEvents = undefined
    store.value.started = false
    store.value.connected = false
  }

  /** Reads one run now (a page that shows it, as it opens); resolves to it, or null when the server does not have it. */
  function refreshRun(id: string): Promise<RunInfo | null> {
    return runs.read(id)
  }

  /** Takes a run an action answered with (a start, a stop, a member added): it is the newest there is. */
  function applyRun(run: RunInfo) {
    runs.apply(run)
  }

  return { sessions, needsInput, count, connected, loaded, error, lost, trying, room, tryNow, start, stop, refresh: () => poll(true), runs: runList, runNames, runOf, runReadFailed, refreshRun, applyRun }
}

/**
 * The tab title's "(N)" and the favicon's dot: the one number of what needs you (useNeedsYou), the nav's, "(9+)" past a store cut short,
 * none while it is not known. Call once, in app.vue.
 */
export function useAttentionHead() {
  const needs = useNeedsYou()
  const shown = computed(() => (needs.number.value ? needsCount(needs.list.value) : ''))
  const faviconHref = ref('/brand/conductor-favicon.svg')
  if (import.meta.client) {
    watch(
      () => !!shown.value,
      async (on) => {
        faviconHref.value = await attentionFavicon(on)
      },
      { immediate: true },
    )
  }
  // A getter, so that the number read here is the head's dependency: the title follows it as it changes, not at the next page's title.
  useHead(() => {
    const n = shown.value
    return {
      titleTemplate: (t?: string) => {
        const base = t ? `${t} · Conductor` : 'Conductor'
        return n ? `(${n}) ${base}` : base
      },
      link: [{ key: 'icon', rel: 'icon', type: faviconHref.value.startsWith('data:') ? 'image/png' : 'image/svg+xml', href: faviconHref.value }],
    }
  })
}
