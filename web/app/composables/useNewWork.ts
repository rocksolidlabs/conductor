import { computed, hasInjectionContext, inject, onScopeDispose, provide, reactive, ref, watch, type InjectionKey } from 'vue'
import type { AgentInfo, LaunchFolder, SessionInfo } from '~/composables/useSessions'
import type { LaunchPrefill } from '~/composables/useLaunchModal'
import type { KeepAt } from '~/composables/useDispatch'
import { ApiError } from '~/composables/useApi'
import { launchListNote, serverAgents, SHELL_ID } from '~/utils/agents'
import { splitArgs } from '~/utils/argv'
import { cloneArgsShown, cloneCwd, cloneLaunchArgs, cloneLaunchCwd, cloneName, cloneNameError, cloneRefusal, inRunWorktree, missingSourceAgent, yoloStored } from '~/utils/clone'
import { hostAdapter, hostCommand } from '~/utils/hostCommand'
import { accountChoices, accountOfLaunch, capacityKey, faceWords, modelProblem, type CapacityQuery } from '~/utils/capacity'
import { argsHoldYolo, argsNameEffort, argsNameModel, launchNote, launchRefusal, messageProblem, moreHolds, namePlaceholderFor, namePreview, optionsSummary, plainOffMachine, showsRunsOn, takesFirstMessage, type LaunchRefusal } from '~/utils/launch'
import { effectiveYolo, hasYoloRecipe, yoloSummary, yoloUnavailable } from '~/utils/yolo'
import { heldPress } from '~/utils/heldPress'
import { launchTask, offersRunAs, readRunAs, writeRunAs } from '~/utils/launchWay'
import { enterLine, keepLine, lettersProblem, whoLine, type FolderRead, type Place } from '~/utils/newWork'
import { ticketPath } from '~/utils/dispatch'
import { mintCommandId } from '~/utils/tasks'
import { markInput } from '~/utils/boxLine'
import { OwnLines } from '~/utils/rowDrafts'
import { afterLaunch, launchStorage, readLast, recordWays, recordWithin, withRecord, writeLast, type LastLaunch } from '~/utils/lastLaunch'
import { folderCheckWaitMs, type AllowWay } from '~/utils/folderAllow'
import type { SessionWay } from '~/utils/protocol'

/** What a press reaches in the page it was made in: handed in at each press and never kept, so that two places that show the launch cannot mix. */
export interface NewWorkPage {
  /** Tells the page of the session a launch or a clone made. */
  emit: (event: 'launched', session: SessionInfo) => void
  /** Holds the focus while the launch is on its way; the function returned puts it back. */
  holdFocus: () => () => void
  /** Whether the folder may be launched in, checked now. */
  folderReady: () => Promise<boolean>
  focusFolder: () => void
  /** The line under Folder, while it is drawn. */
  folderLine: () => { check: () => Promise<boolean>; way: AllowWay } | null
  /** The session launched takes the cursor: closing, the page does not hand it back to what opened it. */
  keepCursorAway: () => void
}

/** How long typing in the folder must stop before the box reads it, as the folder's own line waits. */
const FOLDER_PAUSE_MS = 500

const NEW_WORK: InjectionKey<NewWork> = Symbol('newWork')

/**
 * Makes the one place that knows a launch (issue 1435), its words, its choices and its start, for everything inside the frame that calls
 * it (layouts/default.vue): the Launch agent dialog and whatever else starts work. It ends with its frame, what was typed with it; two
 * frames up at once (the join page puts up its own before the one before is taken off) have one each. Making it reads nothing: each
 * opening does. What looks for an element on the page stays in the page (NewWorkPage).
 */
export function provideNewWork(): void {
  provide(NEW_WORK, makeNewWork())
}

/** The frame's place, one for every caller inside it. A caller with no frame above it (a test that mounts the dialog alone) gets one of its own. */
export function useNewWork(): NewWork {
  return (hasInjectionContext() ? inject(NEW_WORK, null) : null) ?? makeNewWork()
}

type NewWork = ReturnType<typeof makeNewWork>

function makeNewWork() {
  const launchModal = useLaunchModal()
  // Whether the launch is shown, in the New work box or in the Launch agent dialog, is the app's: All choices goes from the one to the
  // other within one opening. Once this place's frame is gone, an answer still on its way finds it as it was left, and closes nothing
  // of the next frame's.
  const shown = () => launchModal.open.value || launchModal.box.value
  let left: boolean | undefined
  onScopeDispose(() => (left = shown()))
  const open = computed({
    get: () => left ?? shown(),
    set: (v) => {
      if (left !== undefined) return
      launchModal.open.value = v
      launchModal.box.value = false
    },
  })

  // The key that opened this place, or started an agent from it, types nothing where the cursor goes next, however long it is held: not
  // in the words, not in the new session's terminal or chat, not on a button (utils/heldPress.ts).
  const held = heldPress()
  function onHeldKey(e: KeyboardEvent) {
    if (!held.drops(e)) return
    e.preventDefault()
    e.stopImmediatePropagation()
  }
  if (typeof window !== 'undefined') {
    for (const type of ['keydown', 'keyup'] as const) {
      window.addEventListener(type, onHeldKey, true)
      onScopeDispose(() => window.removeEventListener(type, onHeldKey, true))
    }
  }

  /** All choices: the same opening in the Launch agent dialog, nothing set back and nothing read again. `from` is what had opened the box. */
  function allChoices(from: HTMLElement | null) {
    held.use()
    launchModal.allChoices(from)
  }

  /** Counts the openings: a catalog answer of an earlier one applies to nothing. */
  let openings = 0
  const api = useSessions()
  const admin = useWorkbenchToken()
  const live = useAttention()
  const { httpBase } = useApiBase()
  const agents = ref<AgentInfo[]>([])
  const loading = ref(false)
  // The last catalog this page fetched (round 14): the dialog opened again lists it at once and refreshes it behind.
  const cachedCatalog = useState<{ agents: AgentInfo[]; yoloDefault: boolean } | null>('launchCatalog', () => null)
  const submitting = ref(false)
  /** A start is on its way: sent, and not answered yet. No opening sets it back, so that one closed and opened again starts no second agent. */
  const starting = ref(false)
  const error = ref('')
  /** The refusal's code, marked on the top alert (data-launch-error-code), never said in its words. */
  const errorCode = ref('')
  const knownHosted = ref<Set<string>>(new Set())
  /** The server's yolo default (GET /api/catalog). */
  const yoloDefault = ref(false)

  /** `yolo` is this launch's own choice; undefined follows the server's default. */
  const state = reactive<{ agentId: string; runsOn: 'server' | 'local'; name: string; cwd: string; args: string; yolo?: boolean }>({ agentId: '', runsOn: 'server', name: '', cwd: '', args: '' })
  // The first message (P19): typed into the agent once it is ready; a launch on this server only, never a clone. Past its bound the
  // field says so and Launch waits; with no name given, the name it makes is the Name field's placeholder.
  const message = ref('')
  /** Whether the task is the person's own typing or pasting (utils/boxLine.ts): a session's first line goes for the agent to expand only then. */
  const ownTask = new OwnLines()
  function onTaskInput(e: Event) {
    markInput(ownTask, '', e as InputEvent, (e.target as HTMLTextAreaElement | null)?.value ?? '')
  }
  /** The app's store of sessions' first lines: a launch that opens in Chat leaves its task there (usePendingLines). */
  const firstLines = usePendingLines()
  /**
   * The words that were sent or kept go, with the Name and the arguments typed for them, so that the next start has none of them. What
   * was changed since the press stays: words written in a later opening are for another start, and keep all they have.
   */
  function wordsWent(sent: { words: string; name: string; args: string }) {
    if (message.value !== sent.words) return
    message.value = ''
    ownTask.set('')
    if (state.name === sent.name) state.name = ''
    if (state.args === sent.args) state.args = ''
  }
  /** The words are sent with a start: the agent takes them, and there are some. */
  const hasWords = computed(() => takesMessage.value && !!message.value.trim())
  // What was typed is the person's who held the window's sign-in: another one starts empty, as the sessions' first lines do (usePendingLines).
  watch(
    () => admin.changes.value,
    () => {
      message.value = ''
      ownTask.set('')
      Object.assign(state, { name: '', args: '' })
      perAgent.clear()
    },
    { flush: 'sync' },
  )
  const messageError = computed(() => (takesMessage.value ? messageProblem(message.value) : ''))
  const namePlaceholder = computed(() => namePlaceholderFor(selected.value, takesMessage.value, message.value))

  // Run as: Terminal | Chat (issue 1174), for an agent that can run as a chat, on this server, never a clone: a launch as a chat
  // starts in its terminal and moves to Chat by itself. It comes back as that agent was last launched: as the server's record of the
  // last launch says (it outlasts a restart, which this page's storage does not in the desktop app), else as this browser kept it; read
  // at every opening and pick, written at Launch alone (a side pressed and then cancelled is not kept); the first time it is Terminal.
  const runAs = ref<SessionWay>('terminal')
  /** Each agent's way of its last launch, from the server's record as the page's first opening read it, and each launch since. */
  const keptWays = new Map<string, SessionWay>()
  const wayOf = (agentId: string): SessionWay => keptWays.get(agentId) ?? readRunAs(browserStorage(), agentId)
  const showsRunAs = computed(() => !cloning.value && state.runsOn === 'server' && offersRunAs(selected.value))
  function browserStorage(): Storage | null {
    try {
      return typeof localStorage === 'undefined' ? null : localStorage
    } catch {
      return null
    }
  }
  watch([open, () => state.agentId], ([v, agentId]) => {
    if (v) runAs.value = agentId ? wayOf(agentId) : 'terminal'
  })

  // Clone with options… (#434): the dialog titled for the clone of a session, filled in with its launch, on this server, the name
  // empty and required; the arguments as recorded while their line is left as it was; the agent never another than the source's
  // unless picked: one this server does not offer is said so, with nothing picked.
  const cloning = ref<NonNullable<LaunchPrefill['clone']> | null>(null)
  const cloneArgv = ref<{ text: string; argv: string[] } | null>(null)
  /** The source's agent, kept for the whole opening (#434 review round 1): the pick may be cleared, the source stays known. */
  const sourceAgent = ref('')
  /** Whether this opening's own catalog read has answered: before it, a cached catalog may still list an agent since gone. */
  const catalogRead = ref(false)
  const cloneNamed = computed(() => cloneName(state.name, live.sessions.value))
  const cloneNameMessage = computed(() => cloneNameError(cloneNamed.value))
  /**
   * The Name field's words, on the form's face under the agents for every launch (#1227): a clone's, required, with its own checks; one
   * on this computer, required to spot it when it connects; one on this server, optional, its placeholder the name the launch would make.
   */
  const nameField = computed<{ hint?: string; error?: string | boolean; help?: string; placeholder: string }>(() => {
    if (cloning.value) return { hint: 'required', error: cloneNameMessage.value, help: cloneNamed.value.problem === 'empty' ? 'Give the clone a name no session has' : undefined, placeholder: "no session's already" }
    if (state.runsOn === 'local') return { hint: 'required to spot it when it connects', error: !state.name.trim() ? 'Give the session a name first' : undefined, placeholder: 'optional' }
    return { placeholder: namePlaceholder.value }
  })
  // Judged by where the clone runs: a blank field is the source's directory, which the server takes (#434 review round 2).
  const sharedTree = computed(() => !!cloning.value && inRunWorktree(cloneLaunchCwd(state.cwd, cloning.value.cwd)))

  // Where the agent runs is asked only when there are two answers: on a
  // workbench served from another machine. In the desktop app, or at this
  // computer's own address, it runs on this server, which is this computer.
  const { isDesktop } = useDesktop()
  const runsOnChoice = computed(() => !cloning.value && showsRunsOn(isDesktop.value, import.meta.client ? location.hostname : ''))
  watch(
    runsOnChoice,
    (choice) => {
      if (!choice) state.runsOn = 'server'
    },
    { immediate: true },
  )

  const selected = computed(() => agents.value.find((a) => a.id === state.agentId))
  /** The server tab offers the agents installed on the server; My machine offers every agent: what is installed there is the host's. */
  const offered = computed(() => (state.runsOn === 'server' ? serverAgents(agents.value) : agents.value))
  // A first message goes only to an agent whose prompt the server knows (the catalog says which, `firstMessage`), on this server, never
  // with a clone; for another agent the dialog says why in one line.
  const offersMessage = computed(() => !cloning.value && state.runsOn === 'server' && !!selected.value)
  const takesMessage = computed(() => offersMessage.value && takesFirstMessage(selected.value))
  const listNote = computed(() => launchListNote({ loading: loading.value, known: agents.value.length, offered: offered.value.length, onServer: state.runsOn === 'server' }))
  // A clone never falls back to another agent: the source's, not offered by this opening's read (gone, or not installed here), is said so.
  const missingAgent = computed(() => (cloning.value ? missingSourceAgent(sourceAgent.value, offered.value, catalogRead.value) : ''))
  /** The agent picked where none is known: the first offered, in the box never the shell while there is another. */
  const firstOffered = () => ((launchModal.box.value && offered.value.find((a) => a.id !== SHELL_ID)) || offered.value[0])?.id ?? ''
  // The pick stays one the tab offers.
  watch(offered, (list) => {
    if (!list.some((a) => a.id === state.agentId)) state.agentId = cloning.value ? '' : firstOffered()
  })

  // Every opening, and a prefill given while the dialog is open already (the palette's Clone with options… of another session).
  watch([open, launchModal.asked], async ([v]) => {
    if (!v) return
    held.use()
    // The box starts work on this server alone.
    if (launchModal.box.value) state.runsOn = 'server'
    error.value = ''
    errorCode.value = ''
    cwdRefused.value = null
    usageOpen.value = false
    submitting.value = false
    readDefaultFolder()
    launchAccount.forAgent = ''
    launchAccount.picked = ''
    model.value = ''
    effortHeld.value = ''
    void accounts.store.load()
    knownHosted.value = new Set(live.sessions.value.filter((s) => s.kind === 'hosted').map((s) => s.id))
    state.yolo = undefined
    // A prefill (#303: Launch <agent> here, Launch another like this, the launch verb), taken once per opening: its agent is set
    // the first time the catalog offers it and never again (a pick made meanwhile stands), and a catalog read of an earlier
    // opening sets nothing of a later one (Codex's round on #303).
    const opening = ++openings
    const p = launchModal.prefill.value
    launchModal.prefill.value = null
    // A clone's opening, or the first one after it: nothing of another opening's typing is kept.
    if (p?.clone || cloning.value) Object.assign(state, { agentId: '', name: '', cwd: '', args: '', runsOn: 'server' })
    cloning.value = p?.clone ?? null
    // More options opens for a clone (its arguments are what a clone changes), and is folded for any other launch.
    moreOpen.value = !!cloning.value
    cloneArgv.value = p?.clone && p.argv ? { text: p.args ?? '', argv: [...p.argv] } : null
    sourceAgent.value = p?.clone ? (p.agentId ?? '') : ''
    catalogRead.value = false
    if (p?.cwd !== undefined) state.cwd = p.cwd
    if (p?.args !== undefined) state.args = p.args
    // An opening for another agent that gives no arguments: the arguments typed for the last one are not this one's.
    else if (p?.agentId && p.agentId !== state.agentId) state.args = ''
    // Each agent's model and arguments, kept while this opening lasts: what is in the fields now is the prefill's agent's, or the
    // picked one's.
    perAgent.clear()
    fieldsOf = p?.agentId ?? state.agentId
    if (p?.yolo !== undefined) state.yolo = p.yolo
    let wantedAgent = p?.agentId
    // The box opens on the agent used last and never on the shell: one left picked, started or not, gives way once.
    let offShell = launchModal.box.value && state.agentId === SHELL_ID
    // What the last launch left (utils/lastLaunch.ts), never for a clone: the fold as it was left, each agent's model and the names
    // typed; and, at the page's first opening, its agent and folder (after that the dialog keeps what was last picked, as it always has).
    // A prefill wins.
    let memory = p?.clone ? null : readLast(launchStorage())
    // The catalog is asked at once; at the page's first opening the server's record of the last launch is read beside it, which
    // outlasts a restart of the server (R89), and wins over what this page kept. A record that does not come in LAST_LAUNCH_WAIT_MS
    // is gone without.
    const catalogAsk = api.catalogInfo().then(
      (info) => ({ info }),
      (e: unknown) => ({ e }),
    )
    loading.value = true
    if (memory && !memoryTaken) {
      const before = runAs.value
      const recorded = await recordWithin(() => api.lastLaunch())
      if (opening !== openings) return
      memory = withRecord(memory, recorded)
      // Kept here as well: the next opening reads this page's own memory alone.
      if (recorded && left === undefined) writeLast(launchStorage(), memory)
      if (!placed) place.value = recorded?.place === 'keep' ? 'keep' : 'start'
      for (const [id, w] of recordWays(recorded)) keptWays.set(id, w)
      // Run as as the record says, unless a side was pressed meanwhile.
      if (state.agentId && runAs.value === before) runAs.value = wayOf(state.agentId)
    }
    lastMemory.value = memory ?? { models: {} }
    if (offShell) wantedAgent ??= memory?.agent
    if (memory) {
      if (!memoryTaken) {
        memoryTaken = true
        if (!p?.agentId && memory.agent) wantedAgent = memory.agent
        if (p?.cwd === undefined && memory.folder !== undefined && !state.cwd) state.cwd = memory.folder
      }
      moreOpen.value = memory.moreOpen ?? false
      for (const [id, m] of Object.entries(memory.models)) perAgent.set(id, { model: m.model, effort: m.effort ?? '', args: '' })
      model.value = memory.models[fieldsOf]?.model ?? ''
      effortHeld.value = memory.models[fieldsOf]?.effort ?? ''
    }
    const wanted = () => {
      if (opening !== openings) return
      if (wantedAgent && offered.value.some((a) => a.id === wantedAgent)) {
        state.agentId = wantedAgent
        wantedAgent = undefined
      } else if (!cloning.value && (!state.agentId || offShell) && offered.value[0]) state.agentId = firstOffered()
      offShell = false
    }
    if (cachedCatalog.value) {
      agents.value = cachedCatalog.value.agents
      yoloDefault.value = cachedCatalog.value.yoloDefault
      wanted()
    }
    loading.value = true
    try {
      const asked = await catalogAsk
      if ('e' in asked) throw asked.e
      const info = asked.info
      if (opening !== openings) return
      cachedCatalog.value = info
      agents.value = info.agents
      yoloDefault.value = info.yoloDefault
      catalogRead.value = true
      wanted()
    } catch (e) {
      error.value = (e as Error).message
    } finally {
      loading.value = false
    }
  })

  // Yolo: the switch beside Launch, on the dialog's face, starts as the server's default (Settings) until it is moved. It reads the same
  // on and off; an agent with no recipe shows it off and disabled, saying why (yoloUnavailable).
  const yolo = computed({
    get: () => effectiveYolo(state.yolo, yoloDefault.value),
    set: (on: boolean) => (state.yolo = yoloStored(on, yoloDefault.value, !!cloning.value)),
  })
  const yoloOff = computed(() => yoloUnavailable(selected.value))
  const yoloShown = computed({
    get: () => (selected.value && !hasYoloRecipe(selected.value) ? false : yolo.value),
    set: (on: boolean) => (yolo.value = on),
  })

  // Account and model (docs/plans/capacity.md, PR-5): for an agent whose tool's login folder Conductor can move (the adapters
  // GET /api/accounts lists), on this server, and not for a clone, which keeps its source's unless its body names others. What the
  // Account choice offers and shows is the server's view of the launch with no account named (accountOfLaunch), watched here while
  // the dialog shows it; only the person's pick is sent, and a model only as typed: a launch nobody chose for is the route's to resolve.
  // The capacity panel below shows the view of what is chosen; it never disables Launch.
  const accounts = useAccounts()
  const capacity = useCapacity()
  const launchAccount = reactive<{ forAgent: string; picked: string }>({ forAgent: '', picked: '' })
  const model = ref('')
  // The effort goes as the model does: the picked agent's, kept for its next start, one of its own levels or '' for its own choice.
  const effortHeld = ref('')
  const efforts = computed(() => (!cloning.value && state.runsOn === 'server' && selected.value?.efforts) || [])
  const effort = computed({ get: () => (efforts.value.includes(effortHeld.value) ? effortHeld.value : ''), set: (v: string) => (effortHeld.value = v) })
  const adapter = computed(() => selected.value?.adapter || undefined)
  const choices = computed(() => accountChoices(accounts.doc.value, adapter.value))
  const takesAccount = computed(() => !cloning.value && state.runsOn === 'server' && choices.value.length > 0)
  const picked = computed(() => (selected.value && launchAccount.forAgent === selected.value.id ? launchAccount.picked : ''))
  /** The launch as the server resolves it with no account named. */
  const unnamed = computed<CapacityQuery | null>(() => (open.value && takesAccount.value && selected.value ? { agent: selected.value.id, yolo: yolo.value } : null))
  watch(
    () => (unnamed.value ? capacityKey(unnamed.value) : ''),
    (key, old, onCleanup) => {
      const q = unnamed.value
      if (!key || !q) return
      void capacity.store.watch(q)
      onCleanup(() => capacity.store.unwatch(q))
    },
    { immediate: true },
  )
  const decided = computed(() => accountOfLaunch(takesAccount.value ? choices.value : [], unnamed.value ? capacity.entry(unnamed.value).view : null, picked.value))
  /** The panel's question: the agent and, once the person picked one for it, the account; on this computer, the remote state. */
  const capacityQuery = computed<CapacityQuery | null>(() => {
    if (!selected.value || cloning.value) return null
    if (state.runsOn === 'local') return { agent: selected.value.id, launch: 'remote' }
    return { agent: selected.value.id, account: decided.value.sent, yolo: yolo.value }
  })
  // Beside the Account menu, the usage in one line (faceWords): a quiet button that shows the full panel in place under the row, the
  // panel mounted all along (its read as the dialog opens, its marks); under the row, one line when the usage should slow a launch.
  const usageOpen = ref(false)
  const usageView = computed(() => (capacityQuery.value ? capacity.entry(capacityQuery.value).view : null))
  const usageFace = computed(() => (capacityQuery.value && state.runsOn === 'server' ? faceWords(usageView.value) : []))
  const note = computed(() => (state.runsOn === 'server' ? launchNote(usageView.value, selected.value) : null))
  const account = computed({
    get: () => decided.value.shown,
    set: (v: string) => {
      launchAccount.forAgent = selected.value?.id ?? ''
      launchAccount.picked = v
    },
  })
  const modelError = computed(() => modelProblem(model.value))
  /** The agent's tool may take an account, but the accounts could not be read: the dialog says why it shows neither field. */
  const accountsUnread = computed(() => (!cloning.value && state.runsOn === 'server' && !!adapter.value && !accounts.doc.value && accounts.problem.value ? accounts.problem.value : ''))

  const server = computed(() => httpBase.value || (import.meta.client ? location.origin : ''))
  // A workbench opened over plain http from another machine: the host refuses
  // that server without --insecure (#213), so the command carries the flag and
  // the dialog says what it means.
  const plainServer = computed(() => plainOffMachine(server.value))
  const command = computed(() => {
    if (!selected.value) return ''
    const argv = [...selected.value.command, ...(selected.value.allowArgs && state.args.trim() ? splitArgs(state.args) : [])]
    const signal = selected.value.signal
    return hostCommand({
      server: server.value,
      token: admin.token.value,
      name: state.name.trim(),
      argv,
      cwd: state.cwd.trim() || undefined,
      // An agent that shows its prompt on screen is noticed by the host the way the server notices it.
      pattern: signal?.kind === 'pattern' ? signal.pattern : undefined,
      // Its hooks too, for the signal a launch from the server wires them for.
      adapter: hostAdapter(selected.value),
      insecure: plainServer.value,
    })
  })

  // "My machine": the dialog waits for a hosted session with this name that did
  // not exist when it opened. Ids, not timestamps, so clock skew between the
  // browser and the server cannot make it wait forever.
  const localReady = computed(() => state.runsOn === 'local' && !!selected.value && !!state.name.trim())
  const arrived = computed(() => {
    if (!open.value || !localReady.value) return null
    return live.sessions.value.find((s) => s.kind === 'hosted' && s.name === state.name.trim() && !knownHosted.value.has(s.id)) ?? null
  })

  /** Whether the arguments' line shows: the agent takes arguments, or it is the source's and its recorded ones are kept in sight. */
  const argsShown = computed(() => (cloning.value ? cloneArgsShown({ allowArgs: !!selected.value?.allowArgs, sameAgent: !!state.agentId && state.agentId === sourceAgent.value, recorded: cloneArgv.value?.argv }) : !!selected.value?.allowArgs))

  // Model and arguments belong to the agent picked: picking another keeps them for the first and shows the other's, as last typed in
  // this opening (never stored: arguments can hold a key). A clone keeps its own fields across a pick, by its rules.
  const perAgent = new Map<string, { model: string; effort: string; args: string }>()
  /** The memory of the last launch, as this opening read it; whether the page's first opening has taken its agent and folder. */
  const lastMemory = ref<LastLaunch>({ models: {} })
  let memoryTaken = false
  /** The model names typed at this agent's last launches, offered as Model's suggestions. */
  const modelNames = computed(() => lastMemory.value.models[state.agentId]?.names ?? [])
  /** The agent whose model and arguments the fields hold now. */
  let fieldsOf = ''
  watch(
    () => state.agentId,
    (id) => {
      if (cloning.value || id === fieldsOf) return
      if (fieldsOf) perAgent.set(fieldsOf, { model: model.value, effort: effortHeld.value, args: state.args })
      const kept = perAgent.get(id)
      model.value = kept?.model ?? ''
      effortHeld.value = kept?.effort ?? ''
      state.args = kept?.args ?? ''
      fieldsOf = id
    },
  )

  // Under Extra arguments: what the launch runs (the command, the arguments, Yolo's when on) and the model in words; and, before the
  // press, a model set twice or Yolo's own arguments typed. Neither holds Launch: the server stays the judge.
  const extraArgs = computed(() => (selected.value?.allowArgs && state.args.trim() ? splitArgs(state.args) : []))
  const runsView = computed(() => yoloSummary(selected.value, yolo.value, extraArgs.value))
  /** The agent's own recipe arguments, which the arguments field says to leave to the Yolo switch when typed by hand. */
  const recipeArgs = computed(() => selected.value?.yolo?.args)
  // A last flag in Extra arguments that wants a value and has none (AgentArgsField's `problem`): Launch waits for it.
  const argsProblem = ref('')

  const modelTwice = computed(() => (takesAccount.value && !!model.value.trim() && argsNameModel(extraArgs.value) ? 'The model is set here and in Model. Keep one of them.' : effort.value && argsNameEffort(extraArgs.value) ? 'The effort is set here and in Effort. Keep one of them.' : ''))

  // Folder: its placeholder is the folder a launch that names none runs in (the agent's own, else the server's default, which GET
  // /api/paths names for an empty prefix); a refusal of the folder is said under it, and Launch sends nothing until it changes.
  const defaultFolder = ref('')
  function readDefaultFolder() {
    if (!admin.hasToken.value) return
    api.listPaths('', 1).then(
      (r) => (defaultFolder.value = r.dir),
      () => {},
    )
  }
  const folderPlaceholder = computed(() => (cloning.value ? `${cloning.value.name}'s folder` : selected.value?.cwd || defaultFolder.value))
  // The folder a start would really use: the one typed, else the agent's own, else the server's default (''). The box reads what the server
  // says of it (its real place, whether agents may use it, its branch): as it opens, as the folder or the agent changes (at once for a
  // jump, once typing stops else), and as the window gets the focus back, for a branch changed elsewhere. An answer overtaken is dropped.
  const folderUsed = computed(() => state.cwd || selected.value?.cwd || '')
  const folderRead = ref<FolderRead | null>(null)
  let folderAsks = 0
  let folderTimer: ReturnType<typeof setTimeout> | undefined
  async function readFolder(): Promise<FolderRead> {
    clearTimeout(folderTimer)
    const n = ++folderAsks
    const asked = folderUsed.value
    const r = admin.hasToken.value ? await api.checkRoot(asked, AbortSignal.timeout(folderCheckWaitMs())).catch(() => null) : null
    const read = { asked, path: r?.path ?? asked, real: r?.real, state: r?.state ?? '', branch: r?.branch, git: r?.git }
    if (n === folderAsks) folderRead.value = read
    return read
  }
  watch([() => launchModal.box.value, folderUsed, () => state.agentId], ([shown, now], [was, before]) => {
    clearTimeout(folderTimer)
    if (!shown || left !== undefined) return
    const typing = was && Math.abs(now.length - before.length) === 1 && (now.startsWith(before) || before.startsWith(now))
    if (typing) folderTimer = setTimeout(() => void readFolder(), FOLDER_PAUSE_MS)
    else void readFolder()
  })
  // The folders used last on this server, read as the box opens and held while it stands.
  const usedFolders = ref<LaunchFolder[]>([])
  watch(() => launchModal.box.value, (shown) => {
    if (shown && admin.hasToken.value) api.launchFolders().then((r) => (usedFolders.value = r.folders), () => {})
  })
  /** The folder a start would use, by its path as the server names it, as far as it is known. */
  const folderChosen = computed(() => folderNow.value?.real || folderNow.value?.path || folderUsed.value || defaultFolder.value)
  const readShown = () => void (launchModal.box.value && readFolder())
  if (typeof window !== 'undefined') window.addEventListener('focus', readShown)
  onScopeDispose(() => {
    clearTimeout(folderTimer)
    if (typeof window !== 'undefined') window.removeEventListener('focus', readShown)
  })
  /** What was read of the folder as it stands now; null while it is not known. */
  const folderNow = computed(() => (folderRead.value?.asked === folderUsed.value ? folderRead.value : null))
  const cwdRefused = ref<(LaunchRefusal & { cwd: string }) | null>(null)
  /** The folder's refusal while the field still holds the folder refused. */
  const folderRefusal = computed(() => (cwdRefused.value && cwdRefused.value.cwd === state.cwd ? cwdRefused.value : null))
  /**
   * The folder as the launch sends it, the one place that decides it: the field's text, or for a clone none when the field holds
   * only spaces (the clone then runs in its source's folder). The line checks exactly this text.
   */
  const folderSent = computed(() => (cloning.value ? (cloneCwd(state.cwd) ?? '') : state.cwd))
  /** A blank folder is the agent's own, the server's default or a clone's source's: nothing is checked until one is typed. */
  const folderUnchecked = computed(() => !open.value || !folderSent.value)
  // More options: the fields a launch rarely changes (Where it runs, Model, Extra arguments), folded; closed, its line names what is set
  // in it. The Name is used at most launches, so it is on the face (#1227).
  const moreOpen = ref(false)
  /** Whether the fold holds anything (moreHolds): Where it runs when asked; on this server Model where the account is chosen, the arguments. */
  const hasMore = computed(() => moreHolds({ runsOnChoice: runsOnChoice.value, onServer: state.runsOn === 'server', takesAccount: takesAccount.value, argsShown: argsShown.value }))
  const moreLine = computed(() =>
    optionsSummary({
      model: takesAccount.value ? model.value : '',
      effort: effort.value,
      args: argsShown.value ? state.args : '',
    }),
  )
  // A problem with a field inside opens the fold, so that it is never said out of sight.
  watch(
    () => !!modelError.value || !!modelTwice.value || !!argsProblem.value,
    (bad) => {
      if (bad) moreOpen.value = true
    },
  )

  /** Whether a press of Launch (or Clone), or its keys, sends now. */
  const launchable = computed(() => {
    if (submitting.value || starting.value || !state.agentId) return false
    if (argsShown.value && argsProblem.value) return false
    if (cloning.value) return !cloneNamed.value.problem
    return state.runsOn === 'server' && !messageError.value
  })

  // Keep in Dispatch (#1465): the words become a ticket of the folder's project, and nothing starts. Where a folder has no project the
  // letters its keys will carry are offered, to be changed before its first ticket, beside the projects that name no folder.
  const dispatch = useDispatchApi()
  // The switch at the top of the box: where it was used last on this server, read at the page's first opening, then as it was put.
  const place = ref<Place>('start')
  let placed = false
  function moveTo(to: Place) {
    if (submitting.value) return
    placed = true
    if (place.value === to) return
    place.value = to
    error.value = ''
    errorCode.value = ''
  }
  const keepAt = ref<KeepAt | null>(null)
  const keepLetters = ref('')
  /** The project with no folder picked to take this one; '' for a new one. */
  const keepFree = ref('')
  const keeping = ref(false)
  let keepAsks = 0
  let offeredFor = ''
  /** The folder with no project whose offer the letters and the project now in the fields stand for; '' for none. */
  let chosenIn = ''
  function offerKeep(r: KeepAt) {
    keepAt.value = r
    if (!r.free?.some((p) => p.key === keepFree.value)) keepFree.value = ''
    const offer = `${r.letters ?? ''} ${r.folder}`
    if (offer === offeredFor) return
    offeredFor = offer
    chosenIn = r.project ? '' : r.folder
    keepLetters.value = r.letters ?? ''
    keepFree.value = ''
  }
  function readKeep() {
    const n = ++keepAsks
    const now = folderNow.value
    if (!launchModal.box.value || place.value !== 'keep' || now?.state !== 'allowed') return void (keepAt.value = null)
    dispatch.keepAt(now.asked).then(
      (r) => n === keepAsks && offerKeep(r),
      () => n === keepAsks && (keepAt.value = null),
    )
  }
  watch([() => launchModal.box.value, place, folderNow], readKeep)
  const lettersWrong = computed(() => (keepAt.value && !keepAt.value.project && !keepFree.value ? lettersProblem(keepLetters.value) : ''))
  /** Whether a press of Keep in Dispatch keeps now. */
  const keepable = computed(() => !submitting.value && !starting.value && !!message.value.trim() && !lettersWrong.value)
  /** A keep that was sent and never answered: the same words for the same folder go under its id again, so that they make one ticket. */
  let unanswered: { opId: string; words: string; folder: string } | null = null

  async function keep(page: NewWorkPage) {
    if (!keepable.value) return
    held.use()
    const era = firstLines.era
    const sentFrom = openings
    const current = () => open.value && openings === sentFrom
    // Made at the press: what is said belongs to who holds the window then (useLine).
    const said = useLine()
    const words = message.value
    const typed = { words, name: state.name, args: state.args }
    const folder = folderUsed.value
    /** The folder whose letters or project stood in the box at the press, sound. */
    const shownIn = keepFree.value || !lettersProblem(keepLetters.value) ? chosenIn : ''
    const chosen = keepFree.value ? { project: keepFree.value } : { letters: keepLetters.value }
    const back = page.holdFocus()
    submitting.value = true
    keeping.value = true
    let sent = false
    let posted = false
    try {
      const ready = await page.folderReady()
      if (!current() || firstLines.era !== era) return
      if (!ready) {
        submitting.value = false
        return page.focusFolder()
      }
      starting.value = sent = true
      error.value = ''
      errorCode.value = ''
      // Where it goes is read at the press: what was chosen for this folder goes with it, however far the box's own read has come.
      const at = await dispatch.keepAt(folder)
      if (firstLines.era !== era) return
      if (!at.project && at.folder !== shownIn) {
        // Letters not shown yet, or wrong ones, are shown first; the next press keeps.
        if (!current()) return
        offerKeep(at)
        submitting.value = false
        return back()
      }
      if (unanswered?.words !== words || unanswered.folder !== folder) unanswered = { opId: mintCommandId(), words, folder }
      posted = true
      const { ticket } = await dispatch.keep({ opId: unanswered.opId, folder, words, ...(at.project ? {} : chosen) })
      unanswered = null
      said.add({ title: `Kept as ${ticket.key}`, icon: 'i-lucide-ticket', color: 'neutral', actions: [{ label: 'Open', to: ticketPath(ticket.key) }] })
      wordsWent(typed)
      if (openings !== sentFrom) return
      open.value = false
      state.name = ''
      state.args = ''
    } catch (e) {
      const status = e instanceof ApiError ? e.status : 0
      if (posted && status >= 400 && status < 500) unanswered = null
      if (!current()) return
      submitting.value = false
      error.value = (e as Error).message
      errorCode.value = e instanceof ApiError ? e.code : ''
      readKeep()
      back()
    } finally {
      // One that was never sent holds nothing: a start made since keeps its own hold.
      if (sent) starting.value = false
      keeping.value = false
      if (openings === sentFrom) submitting.value = false
    }
  }

  /** The line under Who, '' for an agent with nothing of the four to choose. */
  const whoSays = computed(() => {
    const of = accounts.doc.value?.accounts.find((a) => a.id === account.value)
    if (!takesAccount.value && !efforts.value.length && !usageFace.value.length && !argsShown.value) return ''
    return whoLine({
      model: takesAccount.value ? model.value : undefined,
      effort: effort.value,
      account: !takesAccount.value || !decided.value.offered || !account.value ? '' : (of?.label ?? 'its default login'),
      usage: usageFace.value.map((p) => p.text),
      args: extraArgs.value.length > 0,
    })
  })

  const folderBlocked = computed(() => !!folderRefusal.value || (!!folderNow.value?.state && folderNow.value.state !== 'allowed'))
  /** What the line says of asking. An agent whose own command holds flags is never said to ask first: one of them may choose it. */
  const asksHow = computed(() => {
    const a = selected.value
    if (!a || !hasYoloRecipe(a) || argsHoldYolo(a.command, a.yolo?.args)) return 'none'
    return yolo.value ? 'on' : a.command.some((w) => w.startsWith('-')) ? 'none' : 'off'
  })
  /** The line beside Enter, on a phone or not (utils/newWork.ts, enterLine). */
  const enterSays = (phone: boolean) =>
    place.value === 'keep' ? keepLine({
      keeping: keeping.value,
      blocked: folderBlocked.value,
      words: !!message.value.trim(),
      lettersWrong: !!lettersWrong.value,
      folder: folderNow.value?.path || folderUsed.value || defaultFolder.value,
      phone,
    }) : enterLine({
      starting: submitting.value || starting.value,
      blocked: folderBlocked.value,
      tooLong: !!messageError.value,
      argWants: argsShown.value && !!argsProblem.value,
      words: !!message.value.trim(),
      takesWords: takesMessage.value,
      shell: state.agentId === SHELL_ID,
      agent: selected.value?.name ?? '',
      folder: folderNow.value?.path || folderUsed.value || defaultFolder.value,
      branch: folderNow.value?.branch,
      way: showsRunAs.value ? runAs.value : undefined,
      yolo: asksHow.value,
      args: extraArgs.value.length > 0,
      phone,
    })

  /** The arguments a clone launches with: the source's as recorded while their line is as it was, else the line split. */
  function cloneArgs(): string[] {
    return cloneLaunchArgs({ shown: argsShown.value, line: state.args, recorded: cloneArgv.value, split: splitArgs })
  }

  /** The clone of source sent from the opening sentFrom, with body as it was at the press; back puts the focus back on a refusal. */
  async function submitClone(source: NonNullable<LaunchPrefill['clone']>, body: Parameters<typeof api.clone>[1], sentFrom: number, back: () => void, emit: NewWorkPage['emit']) {
    // Its answer closes the dialog or says its refusal only while that opening lasts.
    const current = () => open.value && openings === sentFrom
    submitting.value = true
    error.value = ''
    try {
      const session = await api.clone(source.id, body)
      if (current()) open.value = false
      emit('launched', session)
    } catch (e) {
      if (current()) {
        submitting.value = false
        error.value = e instanceof ApiError ? cloneRefusal(e.code, e.message) : (e as Error).message
        back()
      }
    } finally {
      if (openings === sentFrom) submitting.value = false
    }
  }

  async function submit(page: NewWorkPage) {
    const { emit, holdFocus, folderReady, focusFolder, folderLine, keepCursorAway } = page
    if (!launchable.value) return
    held.use()
    // The window's credentials at the press, before anything is read or awaited: they changing on the way (the folder's check, the
    // launch's answer) sends nothing, and an answer after a change keeps nothing for the session it made.
    const era = firstLines.era
    // The opening the press is made in, and everything the launch sends, taken at the press: the folder check answered after the dialog
    // closed or opened again sends nothing and touches nothing, and in the same opening what is sent is what was there at the press.
    const sentFrom = openings
    const current = () => open.value && openings === sentFrom
    const source = cloning.value
    const cloneBody = source ? { name: cloneNamed.value.name, agentId: state.agentId, cwd: folderSent.value || undefined, args: cloneArgs(), yolo: yolo.value } : null
    const onServer = state.runsOn === 'server'
    const asRunAs = showsRunAs.value
    const way: SessionWay = asRunAs ? runAs.value : 'terminal'
    // A launch as Chat of an agent the listing says opens in Chat carries no task: the task is the session's first line, kept in this
    // window and sent by itself once its chat is ready (launchTask). Its name is still made from the task, as the server would make it.
    const task = launchTask({ takesMessage: takesMessage.value, message: message.value, way, opensChat: selected.value?.opensChat })
    const body: Parameters<typeof api.create>[0] = {
      agentId: state.agentId,
      name: state.name || (task.firstLine ? namePreview(task.firstLine) || undefined : undefined),
      cwd: folderSent.value || undefined,
      args: selected.value?.allowArgs && state.args.trim() ? splitArgs(state.args) : undefined,
      yolo: state.yolo,
      // The account the person picked, else none: the route resolves it (its refusal of a pick is shown in its words).
      account: decided.value.sent,
      model: takesAccount.value && model.value.trim() ? model.value.trim() : undefined,
      effort: effort.value || undefined,
      message: task.message,
      // Only a launch as a chat says its way: one as a terminal sends none, as before, so an older server takes it.
      way: way === 'protocol' ? 'protocol' : undefined,
    }
    // Remembered only once the server took the launch: never the arguments, the task, the name, the account or Yolo.
    const remembered = { agent: state.agentId, folder: state.cwd, model: takesAccount.value ? model.value : '', effort: effort.value, moreOpen: moreOpen.value }
    const typed = { words: message.value, name: state.name, args: state.args }
    const ownFirst = !!task.firstLine && ownTask.is('', message.value)
    const back = holdFocus()
    if (onServer) {
      // The folder checked first (R30): one agents cannot use is not sent. Held as sending meanwhile, so a second press waits.
      submitting.value = true
      // The box named a branch, or none: another one by now, or one that cannot be read, starts
      // nothing, and the line shows what is known; the next press starts (decided 2026-12-30).
      const told = launchModal.box.value && folderNow.value?.state === 'allowed' ? folderNow.value : null
      const [ready, now] = await Promise.all([folderReady(), told && readFolder()])
      if (!current()) return
      if (firstLines.era !== era) {
        submitting.value = false
        return
      }
      // The fields take input again before the cursor goes to one (focusFolder waits for them to be drawn so).
      submitting.value = false
      if (!ready) return focusFolder()
      if (told && (now?.state !== 'allowed' || now.branch !== told.branch)) return back()
    }
    if (source && cloneBody) return submitClone(source, cloneBody, sentFrom, back, emit)
    if (!body.agentId || !onServer) return
    // The folder the server refused, still the one pressed for: nothing is sent, and the cursor goes where it is to be changed.
    if (cwdRefused.value && cwdRefused.value.cwd === remembered.folder) return focusFolder()
    submitting.value = true
    starting.value = true
    error.value = ''
    errorCode.value = ''
    try {
      const session = await api.create(body)
      // Kept before the page goes to the session, so that its chat draws it at once.
      const same = firstLines.era === era
      if (task.opens && same) firstLines.open(session.id)
      if (task.firstLine) {
        if (same) firstLines.put(session.id, task.firstLine, ownFirst)
      }
      // An empty chat: its box takes the cursor as it is drawn, and the dialog does not hand the cursor back to what opened it.
      else if (task.opens) {
        if (same) firstLines.wantCursor(session.id)
        keepCursorAway()
      }
      if (asRunAs) writeRunAs(browserStorage(), body.agentId, way)
      keptWays.set(body.agentId, way)
      const kept = launchStorage()
      writeLast(kept, afterLaunch(readLast(kept), remembered))
      // The launch takes the person to the session's page (the layout's `launched`): the page says it started, so no toast says it
      // again over the page (it covered the box's Send).
      emit('launched', session)
      // The words go once they were sent, and only the words that were: an agent that takes none leaves them, and so does a later
      // opening in which others were written meanwhile.
      if (task.message || task.firstLine) wordsWent(typed)
      if (openings !== sentFrom) return
      open.value = false
      state.name = ''
      state.args = ''
      model.value = ''
      effortHeld.value = ''
      perAgent.delete(body.agentId)
    } catch (e) {
      if (!current()) return
      // The fields take input again before the cursor goes back to one.
      submitting.value = false
      const r = launchRefusal(e instanceof ApiError ? e.code : '', (e as Error).message, folderLine()?.way)
      if (r.at === 'folder') {
        cwdRefused.value = { ...r, cwd: remembered.folder }
        // The line checks the folder again: where it says why, it says so in place of this refusal.
        void folderLine()?.check()
        focusFolder()
      } else {
        error.value = r.words
        errorCode.value = e instanceof ApiError ? e.code : ''
        back()
      }
    } finally {
      starting.value = false
      if (openings === sentFrom) submitting.value = false
    }
  }

  return {
    state, message, onTaskInput, messageError, hasWords, submitting, starting, launchable, allChoices, error, errorCode, submit,
    cloning, cloneNamed, nameField, sharedTree, missingAgent,
    selected, offered, offersMessage, takesMessage, listNote, runsOnChoice, runAs, showsRunAs,
    yoloShown, yoloOff, accounts, adapter, account, decided, takesAccount, accountsUnread,
    model, efforts, effort, whoSays, modelError, modelNames, modelTwice, argsShown, argsProblem, recipeArgs, runsView,
    capacityQuery, usageOpen, usageFace, note, plainServer, command, localReady, arrived,
    folderPlaceholder, folderSent, folderUnchecked, folderRefusal, cwdRefused, enterSays, usedFolders, folderNow, folderChosen, readFolder,
    moreOpen, hasMore, moreLine, place, moveTo, keep, keeping, keepable, keepAt, keepLetters, keepFree, lettersWrong,
  }
}
