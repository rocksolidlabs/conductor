<script setup lang="ts">
import type { AgentInfo, SessionInfo } from '~/composables/useSessions'
import type { LaunchPrefill } from '~/composables/useLaunchModal'
import { ApiError } from '~/composables/useApi'
import { launchListNote, serverAgents } from '~/utils/agents'
import { joinArgv, splitArgs } from '~/utils/argv'
import { ATTEMPT_WARNING, SHARED_TREE_WARNING, cloneArgsShown, cloneCwd, cloneLaunchArgs, cloneLaunchCwd, cloneName, cloneNameError, cloneRefusal, inRunWorktree, missingSourceAgent, yoloStored } from '~/utils/clone'
import { hostAdapter, hostCommand } from '~/utils/hostCommand'
import { accountChoices, accountOfLaunch, capacityKey, faceWords, modelProblem, type CapacityQuery } from '~/utils/capacity'
import { argsNameModel, chipStep, launchKey, launchNote, launchRefusal, messageProblem, moreHolds, namePlaceholderFor, namePreview, noTaskLine, optionsSummary, plainOffMachine, showsRunsOn, takesFirstMessage, type LaunchRefusal } from '~/utils/launch'
import { effectiveYolo, hasYoloRecipe, yoloSummary, yoloUnavailable } from '~/utils/yolo'
import { launchTask, offersRunAs, readRunAs, RecoveredField, writeRunAs } from '~/utils/launchWay'
import { markInput } from '~/utils/boxLine'
import { OwnLines } from '~/utils/rowDrafts'
import { afterLaunch, launchStorage, readLast, recordWays, recordWithin, withRecord, writeLast, type LastLaunch } from '~/utils/lastLaunch'
import type { AllowWay } from '~/utils/folderAllow'
import type { SessionWay } from '~/utils/protocol'

const open = defineModel<boolean>('open', { default: false })
const launchModal = useLaunchModal()
/** Counts the openings: a catalog answer of an earlier one applies to nothing. */
let openings = 0
const emit = defineEmits<{ launched: [session: SessionInfo] }>()

const api = useSessions()
const admin = useWorkbenchToken()
const toast = useToast()
const live = useAttention()
const { httpBase } = useApiBase()
const agents = ref<AgentInfo[]>([])
const loading = ref(false)
// The last catalog this page fetched (round 14): the dialog opened again lists it at once and refreshes it behind.
const cachedCatalog = useState<{ agents: AgentInfo[]; yoloDefault: boolean } | null>('launchCatalog', () => null)
const submitting = ref(false)
const error = ref('')
/** The refusal's code, marked on the top alert (data-launch-error-code), never said in its words. */
const errorCode = ref('')
const form = ref<HTMLFormElement>()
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
/** The task field as a kept task filled it (RecoveredField): a change of the window's credentials empties it at once, edited or not. */
const recovered = new RecoveredField()
watch(
  () => firstLines.era,
  (era) => {
    if (!recovered.changed(era)) return
    message.value = ''
    ownTask.set('')
  },
  { flush: 'sync' },
)
watch(message, (m) => {
  if (!m) recovered.emptied()
})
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
// The pick stays one the tab offers.
watch(offered, (list) => {
  if (!list.some((a) => a.id === state.agentId)) state.agentId = cloning.value ? '' : (list[0]?.id ?? '')
})

// Every opening, and a prefill given while the dialog is open already (the palette's Clone with options… of another session).
watch([open, launchModal.asked], async ([v]) => {
  if (!v) return
  error.value = ''
  errorCode.value = ''
  cwdRefused.value = null
  usageOpen.value = false
  submitting.value = false
  focusPending = true
  readDefaultFolder()
  launchAccount.forAgent = ''
  launchAccount.picked = ''
  model.value = ''
  void accounts.store.load()
  knownHosted.value = new Set(live.sessions.value.filter((s) => s.kind === 'hosted').map((s) => s.id))
  state.yolo = undefined
  // A prefill (#303: Launch <agent> here, Launch another like this, the launch verb), taken once per opening: its agent is set
  // the first time the catalog offers it and never again (a pick made meanwhile stands), and a catalog read of an earlier
  // opening sets nothing of a later one (Codex's round on #303).
  const opening = ++openings
  const p = launchModal.prefill.value
  launchModal.prefill.value = null
  // The task of a session that ended or was stopped here while it opened, never sent: this opening's task field holds it, once (it
  // is taken from the store now; a launch or a cleared field ends it), into an empty field and never for a clone.
  if (!p?.clone && !message.value) {
    const left = firstLines.takeLeft()
    if (left) {
      message.value = left.text
      recovered.filled(firstLines.era)
      if (left.own) ownTask.typed('', left.text)
      else ownTask.set('')
    }
  }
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
    for (const [id, w] of recordWays(recorded)) keptWays.set(id, w)
    // Run as as the record says, unless a side was pressed meanwhile.
    if (state.agentId && runAs.value === before) runAs.value = wayOf(state.agentId)
  }
  lastMemory.value = memory ?? { models: {} }
  if (memory) {
    if (!memoryTaken) {
      memoryTaken = true
      if (!p?.agentId && memory.agent) wantedAgent = memory.agent
      if (p?.cwd === undefined && memory.folder !== undefined && !state.cwd) state.cwd = memory.folder
    }
    moreOpen.value = memory.moreOpen ?? false
    for (const [id, m] of Object.entries(memory.models)) perAgent.set(id, { model: m.model, args: '' })
    model.value = memory.models[fieldsOf]?.model ?? ''
  }
  const wanted = () => {
    if (opening !== openings) return
    if (wantedAgent && offered.value.some((a) => a.id === wantedAgent)) {
      state.agentId = wantedAgent
      wantedAgent = undefined
    } else if (!cloning.value && !state.agentId && offered.value[0]) state.agentId = offered.value[0].id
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
const YOLO_TIP = 'The agent runs commands and changes files without asking you.'

// Account and model (docs/plans/capacity.md, PR-5): for an agent whose tool's login folder Conductor can move (the adapters
// GET /api/accounts lists), on this server, and not for a clone, which keeps its source's unless its body names others. What the
// Account choice offers and shows is the server's view of the launch with no account named (accountOfLaunch), watched here while
// the dialog shows it; only the person's pick is sent, and a model only as typed: a launch nobody chose for is the route's to resolve.
// The capacity panel below shows the view of what is chosen; it never disables Launch.
const accounts = useAccounts()
const capacity = useCapacity()
const launchAccount = reactive<{ forAgent: string; picked: string }>({ forAgent: '', picked: '' })
const model = ref('')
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
const usageId = useId()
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
watch(arrived, (s) => {
  if (!s) return
  toast.add({ title: 'Your machine connected', description: s.name, color: 'success', icon: 'i-lucide-laptop' })
  open.value = false
  emit('launched', s)
})

/** Whether the arguments' line shows: the agent takes arguments, or it is the source's and its recorded ones are kept in sight. */
const argsShown = computed(() => (cloning.value ? cloneArgsShown({ allowArgs: !!selected.value?.allowArgs, sameAgent: !!state.agentId && state.agentId === sourceAgent.value, recorded: cloneArgv.value?.argv }) : !!selected.value?.allowArgs))

// Model and arguments belong to the agent picked: picking another keeps them for the first and shows the other's, as last typed in
// this opening (never stored: arguments can hold a key). A clone keeps its own fields across a pick, by its rules.
const perAgent = new Map<string, { model: string; args: string }>()
/** The memory of the last launch, as this opening read it; whether the page's first opening has taken its agent and folder. */
const lastMemory = ref<LastLaunch>({ models: {} })
let memoryTaken = false
/** The model names typed at this agent's last launches, offered as Model's suggestions. */
const modelNames = computed(() => lastMemory.value.models[state.agentId]?.names ?? [])
const modelListId = useId()
/** The agent whose model and arguments the fields hold now. */
let fieldsOf = ''
watch(
  () => state.agentId,
  (id) => {
    if (cloning.value || id === fieldsOf) return
    if (fieldsOf) perAgent.set(fieldsOf, { model: model.value, args: state.args })
    const kept = perAgent.get(id)
    model.value = kept?.model ?? ''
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

const modelTwice = computed(() => (takesAccount.value && !!model.value.trim() && argsNameModel(extraArgs.value) ? 'The model is set here and in Model. Keep one of them.' : ''))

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
const cwdRefused = ref<(LaunchRefusal & { cwd: string }) | null>(null)
/** The folder's refusal while the field still holds the folder refused. */
const folderRefusal = computed(() => (cwdRefused.value && cwdRefused.value.cwd === state.cwd ? cwdRefused.value : null))
// The line under Folder (FolderAllowLine, R30): what the server's check says of the folder, and in the desktop app Allow this folder.
// It is checked again before every launch, and a folder it says cannot be used is not sent.
const folderLine = useTemplateRef<{ check: () => Promise<boolean>; blocks: boolean; way: AllowWay }>('folderLine')
const folderFocused = ref(false)
/**
 * The folder as the launch sends it, the one place that decides it: the field's text, or for a clone none when the field holds
 * only spaces (the clone then runs in its source's folder). The line checks exactly this text.
 */
const folderSent = computed(() => (cloning.value ? (cloneCwd(state.cwd) ?? '') : state.cwd))
/** A blank folder is the agent's own, the server's default or a clone's source's: nothing is checked until one is typed. */
const folderUnchecked = computed(() => !open.value || !folderSent.value)
const lineBlocks = computed(() => !!folderLine.value?.blocks)
function onFolderBlur(e: FocusEvent) {
  const to = e.relatedTarget as Node | null
  if (!to || !(e.currentTarget as HTMLElement | null)?.contains(to)) folderFocused.value = false
}
/** One press allowed the folder: the launch goes on as if it always had been, from Launch. */
function onFolderAllowed() {
  cwdRefused.value = null
  void nextTick(() => form.value?.closest('[role="dialog"]')?.querySelector<HTMLElement>('[data-launch-submit], [data-launch-clone-submit]')?.focus())
}
/**
 * Whether the folder may be launched in, checked now; a folder that cannot be is not sent, and the press puts the focus in Folder, never
 * on the line's button: allowing a folder is a press of its own.
 */
async function folderReady(): Promise<boolean> {
  const line = folderLine.value
  if (!line || folderUnchecked.value) return true
  return line.check()
}
function focusFolder() {
  void nextTick(() => form.value?.querySelector<HTMLInputElement>('[data-dir-input] input')?.focus())
}

// The agents as chips: one Tab stop, the arrows within it (chipStep); a press of the pointer hands the cursor back to the task.
const chipIds = computed(() => offered.value.map((a) => a.id))
const chipTab = (id: string) => ((chipIds.value.includes(state.agentId) ? state.agentId : chipIds.value[0]) === id ? 0 : -1)
function onChipKey(e: KeyboardEvent) {
  const next = chipStep(chipIds.value, state.agentId, e.key)
  if (!next) return
  e.preventDefault()
  state.agentId = next
  void nextTick(() => form.value?.querySelector<HTMLElement>(`[data-launch-agent="${CSS.escape(next)}"]`)?.focus())
}
function pickChip(id: string, e: MouseEvent) {
  state.agentId = id
  // A click of the pointer (detail > 0), not Space or Enter on the chip: the cursor goes back where the next keys belong.
  if (e.detail > 0) void nextTick(() => focusTarget()?.focus())
}

// More options: the fields a launch rarely changes (Where it runs, Model, Extra arguments), folded; closed, its line names what is set
// in it. The Name is used at most launches, so it is on the face (#1227).
const moreOpen = ref(false)
/** Whether the fold holds anything (moreHolds): Where it runs when asked; on this server Model where the account is chosen, the arguments. */
const hasMore = computed(() => moreHolds({ runsOnChoice: runsOnChoice.value, onServer: state.runsOn === 'server', takesAccount: takesAccount.value, argsShown: argsShown.value }))
const moreLine = computed(() =>
  optionsSummary({
    model: takesAccount.value ? model.value : '',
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
  if (submitting.value || !state.agentId) return false
  if (argsShown.value && argsProblem.value) return false
  if (cloning.value) return !cloneNamed.value.problem
  return state.runsOn === 'server' && !messageError.value
})

// The cursor starts in `What should it do?` (a clone's in its Name), placed by the dialog's own open-focus hook and, when the field
// is drawn only once the catalog answers, as it appears; never after the person has moved the focus themselves.
let focusPending = false
function focusTarget(): HTMLElement | null {
  const root = form.value
  if (!root) return null
  if (cloning.value) return root.querySelector<HTMLElement>('input[data-clone-name]')
  if (takesMessage.value) return root.querySelector<HTMLElement>('textarea[data-launch-message-input]')
  // An agent that takes no task: Launch, in the dialog's footer.
  return selected.value && state.runsOn === 'server' ? (root.closest('[role="dialog"]')?.querySelector<HTMLElement>('[data-launch-submit]') ?? null) : null
}
function placeFocus(): boolean {
  if (!focusPending || !open.value) return false
  const target = focusTarget()
  if (!target) return false
  focusPending = false
  target.focus()
  return true
}
/** The dialog launched a session whose box takes the cursor: closing, it does not hand the cursor back to what opened it. */
let keepCursorAway = false
function onCloseFocus(e: Event) {
  if (keepCursorAway) e.preventDefault()
  keepCursorAway = false
}
function onOpenFocus(e: Event) {
  e.preventDefault()
  // Until the field is drawn the focus waits on the dialog itself, never on its close button, where Enter would close it.
  if (!placeFocus()) (e.target as HTMLElement | null)?.focus()
}
watch([takesMessage, cloning, selected], () => {
  void nextTick(placeFocus)
})
function onFocusIn(e: FocusEvent) {
  if (focusPending && e.target !== focusTarget()) focusPending = false
}

/** Enter in the task box launches (Shift+Enter is a new line), and Ctrl or Cmd+Enter from any field; see launchKey. */
function onKeydown(e: KeyboardEvent) {
  const inTask = (e.target as HTMLElement | null)?.matches?.('textarea[data-launch-message-input]') ?? false
  if (!launchKey(e, inTask)) return
  e.preventDefault()
  e.stopPropagation()
  void submit()
}

/** The arguments a clone launches with: the source's as recorded while their line is as it was, else the line split. */
function cloneArgs(): string[] {
  return cloneLaunchArgs({ shown: argsShown.value, line: state.args, recorded: cloneArgv.value, split: splitArgs })
}

/**
 * From the press until the launch is answered or refused the dialog's fields take no input and no focus (inert): the focus goes to the
 * dialog itself, where Escape still closes it and Cancel is a Tab away (Clone… and the rename dialog's rule, #281: never behind the
 * dialog on a button disabled as it sends). The function returned puts it back where it was, for a refusal.
 */
function holdFocus(): () => void {
  const was = import.meta.client ? (document.activeElement as HTMLElement | null) : null
  form.value?.closest<HTMLElement>('[role="dialog"]')?.focus()
  return () => void nextTick(() => was?.isConnected && was.focus())
}

/** The clone of source sent from the opening sentFrom, with body as it was at the press; back puts the focus back on a refusal. */
async function submitClone(source: NonNullable<LaunchPrefill['clone']>, body: Parameters<typeof api.clone>[1], sentFrom: number, back: () => void) {
  // Its answer closes the dialog or says its refusal only while that opening lasts.
  const current = () => open.value && openings === sentFrom
  submitting.value = true
  error.value = ''
  try {
    const session = await api.clone(source.id, body)
    toast.add({ title: `Cloned ${source.name}`, description: `${session.name} is a new session like ${source.name}`, color: 'success', icon: 'i-lucide-copy' })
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

async function submit() {
  if (!launchable.value) return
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
    message: task.message,
    // Only a launch as a chat says its way: one as a terminal sends none, as before, so an older server takes it.
    way: way === 'protocol' ? 'protocol' : undefined,
  }
  // Remembered only once the server took the launch: never the arguments, the task, the name, the account or Yolo.
  const remembered = { agent: state.agentId, folder: state.cwd, model: takesAccount.value ? model.value : '', moreOpen: moreOpen.value }
  const ownFirst = !!task.firstLine && ownTask.is('', message.value)
  const back = holdFocus()
  if (onServer) {
    // The folder checked first (R30): one agents cannot use is not sent. Held as sending meanwhile, so a second press waits.
    submitting.value = true
    const ready = await folderReady()
    if (!current()) return
    if (firstLines.era !== era) {
      submitting.value = false
      return
    }
    // The fields take input again before the cursor goes to one (focusFolder waits for them to be drawn so).
    submitting.value = false
    if (!ready) return focusFolder()
  }
  if (source && cloneBody) return submitClone(source, cloneBody, sentFrom, back)
  if (!body.agentId || !onServer) return
  // The folder the server refused, still the one pressed for: nothing is sent, and the cursor goes where it is to be changed.
  if (cwdRefused.value && cwdRefused.value.cwd === remembered.folder) return focusFolder()
  submitting.value = true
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
      keepCursorAway = true
    }
    if (asRunAs) writeRunAs(browserStorage(), body.agentId, way)
    keptWays.set(body.agentId, way)
    const kept = launchStorage()
    writeLast(kept, afterLaunch(readLast(kept), remembered))
    // The launch takes the person to the session's page (the layout's `launched`): the page says it started, so no toast says it
    // again over the page (it covered the box's Send).
    emit('launched', session)
    if (openings !== sentFrom) return
    open.value = false
    state.name = ''
    state.args = ''
    model.value = ''
    message.value = ''
    ownTask.set('')
    perAgent.delete(body.agentId)
  } catch (e) {
    if (!current()) return
    // The fields take input again before the cursor goes back to one.
    submitting.value = false
    const r = launchRefusal(e instanceof ApiError ? e.code : '', (e as Error).message, folderLine.value?.way)
    if (r.at === 'folder') {
      cwdRefused.value = { ...r, cwd: remembered.folder }
      // The line checks the folder again: where it says why, it says so in place of this refusal.
      void folderLine.value?.check()
      focusFolder()
    } else {
      error.value = r.words
      errorCode.value = e instanceof ApiError ? e.code : ''
      back()
    }
  } finally {
    if (openings === sentFrom) submitting.value = false
  }
}
</script>

<template>
  <UModal
    v-model:open="open"
    :title="cloning ? `Clone ${cloning.name}` : 'Launch agent'"
    :description="cloning ? undefined : 'Start an agent in a folder.'"
    :ui="{ content: 'max-w-xl', body: 'p-0 sm:p-0' }"
    :content="{ onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus }"
  >
    <template #body>
      <form ref="form" class="flex flex-col gap-4 p-5" :aria-busy="submitting || undefined" :data-launch-clone="cloning ? cloning.id : undefined" @submit.prevent="submit" @keydown.capture="onKeydown" @focusin="onFocusIn">
        <!-- From the press until the launch is answered or refused, nothing here takes input or focus; Cancel stays live. -->
        <div class="contents" :inert="submitting || undefined" data-launch-fields>
          <UAlert v-if="error" color="error" variant="subtle" icon="i-lucide-triangle-alert" :title="error" :data-launch-error-code="errorCode || undefined" data-launch-error />
          <UAlert v-if="missingAgent" color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="`${missingAgent}, the agent it was launched with, is not offered on this server: it is gone from the catalog or not installed here. Pick an agent to clone with.`" data-clone-missing-agent />
          <UAlert v-if="cloning?.attempt" color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="ATTEMPT_WARNING" data-clone-attempt />
          <UAlert v-if="sharedTree" color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="SHARED_TREE_WARNING" data-clone-shared-tree />

          <!-- The agents as chips: one Tab stop, the arrows within it; each says what it is in its tooltip. -->
          <div class="grid grid-cols-2 gap-1.5 sm:grid-cols-3" role="radiogroup" aria-label="Agent" data-launch-agents @keydown="onChipKey">
            <UTooltip v-for="a in offered" :key="a.id" :text="a.description" :disabled="!a.description">
              <button
                type="button"
                role="radio"
                :aria-checked="state.agentId === a.id"
                :tabindex="chipTab(a.id)"
                class="flex min-w-0 items-center gap-2 rounded-md border px-2 py-1.5 text-left text-sm transition-colors max-sm:min-h-11"
                :class="state.agentId === a.id ? 'border-primary bg-primary/5 font-semibold ring-1 ring-primary' : 'border-default font-medium hover:border-accented'"
                :data-launch-agent="a.id"
                @click="pickChip(a.id, $event)"
              >
                <SessionAvatar :agent-id="a.id" size="sm" :solid="state.agentId === a.id" />
                <span class="min-w-0 [overflow-wrap:anywhere]">{{ a.name }}</span>
              </button>
            </UTooltip>
            <p v-if="listNote === 'checking'" class="col-span-full flex items-center gap-2 text-sm text-muted" data-agents-checking>
              <UIcon name="i-lucide-loader-circle" class="size-4 animate-spin" /> Checking which agents are installed here…
            </p>
            <p v-else-if="listNote" class="col-span-full text-sm text-muted" data-none-available>
              <template v-if="listNote === 'none-installed'">No agent in the catalog is installed on this server. <NuxtLink to="/agents" class="underline" @click="open = false">See the Agents page</NuxtLink> for what is missing, or run one on your machine.</template>
              <template v-else>No agents in the catalog.</template>
            </p>
          </div>

          <!-- Name, on the face for every launch, under the agents (#1227): required for a clone and on this computer, optional here. -->
          <UFormField label="Name" name="name" :hint="nameField.hint" :error="nameField.error" :help="nameField.help">
            <UInput v-model="state.name" :placeholder="nameField.placeholder" class="w-full" :data-clone-name="cloning ? '' : undefined" />
          </UFormField>

          <template v-if="state.runsOn === 'server'">
            <UFormField label="Folder" name="cwd" :error="(folderRefusal && !lineBlocks ? folderRefusal.words : lineBlocks) || undefined" data-launch-folder @focusin="folderFocused = true" @focusout="onFolderBlur">
              <DirInput v-model="state.cwd" :placeholder="folderPlaceholder" name="cwd" picker-title="Where the session runs" lined />
              <FolderAllowLine ref="folderLine" :path="folderSent" :focused="folderFocused" :off="folderUnchecked" @use="(p: string) => (state.cwd = p)" @allowed="onFolderAllowed" @leave="open = false" />
              <template v-if="folderRefusal && !lineBlocks" #error>
                <span data-launch-folder-refused>{{ folderRefusal.words }}<template v-if="folderRefusal.settings"> <NuxtLink to="/settings?section=folders" class="underline" data-launch-folder-settings @click="open = false">Settings</NuxtLink>{{ folderRefusal.after }}</template></span>
              </template>
            </UFormField>
            <p v-if="accountsUnread" class="text-xs text-muted" data-launch-accounts-unread>No Account or Model to choose: the accounts could not be read ({{ accountsUnread }}). The server picks the account as for a launch that names none.</p>
            <!-- The account and its usage beside it: on the face, never folded. -->
            <div v-if="capacityQuery" class="flex flex-col gap-2">
              <div v-if="(takesAccount && decided.offered) || usageFace.length" class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
                <UFormField v-if="takesAccount && decided.offered" label="Account" name="account" orientation="horizontal" :ui="{ root: 'items-center justify-start gap-3', container: 'w-64 max-w-full' }" data-launch-account>
                  <AccountSelect v-model="account" :doc="accounts.doc.value" :adapter="adapter" />
                </UFormField>
                <span v-else class="text-sm font-medium">Account</span>
                <UButton
                  v-if="usageFace.length"
                  color="neutral"
                  variant="ghost"
                  size="xs"
                  :trailing-icon="usageOpen ? 'i-lucide-chevron-up' : 'i-lucide-chevron-down'"
                  class="min-w-0 max-sm:min-h-11"
                  :aria-expanded="usageOpen"
                  :aria-controls="usageId"
                  data-launch-usage
                  @click="usageOpen = !usageOpen"
                >
                  <span class="min-w-0 text-left [overflow-wrap:anywhere]">
                    <template v-for="(part, i) in usageFace" :key="i"><template v-if="i"> · </template><span :class="part.tone === 'error' ? 'text-error' : part.tone === 'warning' ? 'text-warning' : 'text-muted'">{{ part.text }}</span></template>
                  </span>
                </UButton>
              </div>
              <p v-if="note" role="status" class="flex items-start gap-1.5 text-sm [overflow-wrap:anywhere]" :class="note.tone === 'error' ? 'text-error' : 'text-warning'" data-launch-note :data-launch-note-tone="note.tone">
                <UIcon name="i-lucide-triangle-alert" class="mt-0.5 size-4 flex-none" />{{ note.words }}
              </p>
              <div v-show="usageOpen" :id="usageId" data-launch-usage-panel>
                <CapacityPanel :query="capacityQuery" :model="takesAccount ? model : undefined" read-on-open />
              </div>
            </div>
            <UFormField v-if="takesMessage" label="What should it do?" name="message" hint="optional" :error="messageError || undefined" data-launch-message>
              <UTextarea v-model="message" autoresize :rows="2" :maxrows="6" placeholder="Typed to the agent once it starts." class="w-full" enterkeyhint="go" data-launch-message-input @input="onTaskInput" />
            </UFormField>
            <p v-else-if="offersMessage && selected" class="text-sm text-muted" data-launch-no-message>{{ noTaskLine(selected) }}</p>
          </template>

          <template v-else>
            <UFormField v-if="selected?.allowArgs" label="Extra arguments" name="args">
              <UInput v-model="state.args" placeholder="--model opus" autocapitalize="off" autocorrect="off" spellcheck="false" class="w-full font-mono" />
            </UFormField>
            <UFormField label="Run this in a terminal on this computer" name="command">
              <CodeBlock :commands="[command]" wrap :disabled="!localReady" copy-title="Command copied" copy-description="It carries your workbench token; keep it private." />
              <template #hint><span>carries your workbench token; keep it private</span></template>
            </UFormField>
            <p v-if="plainServer" class="flex items-start gap-1.5 text-xs leading-relaxed text-warning" data-insecure-notice>
              <UIcon name="i-lucide-triangle-alert" class="mt-0.5 size-3.5 flex-none" />
              <span>
                This workbench is plain <code class="font-mono">http://</code> on another machine, so the command carries <code class="font-mono">--insecure</code>: the host refuses such a server without it, and what passes between them, the session's output and its viewers'
                keys among it, travels in the clear and unverified. Serve the workbench over https to do without the flag.
              </span>
            </p>
            <p class="text-xs leading-relaxed text-muted">The session appears here as <b class="text-default">hosted</b> as soon as it connects, and this dialog closes; your terminal stays attached to it.</p>
          </template>

          <MoreOptions v-if="hasMore" v-model:open="moreOpen" data-launch-more>
            <template v-if="showsRunAs" #end><RunAsChoice v-model="runAs" orientation="horizontal" :ui="{ root: 'items-center gap-3', wrapper: 'flex-none' }" /></template>
            <template v-if="moreLine" #line><code class="font-mono whitespace-pre-wrap [overflow-wrap:anywhere]" data-launch-more-line>{{ moreLine }}</code></template>
            <UFormField v-if="runsOnChoice" label="Where it runs" name="runsOn" data-runs-on>
              <div class="grid grid-cols-2 rounded-md bg-elevated p-0.5 text-sm">
                <button type="button" class="rounded py-1.5 transition-colors" :class="state.runsOn === 'server' ? 'bg-default font-semibold shadow-xs ring-1 ring-default' : 'text-muted'" @click="state.runsOn = 'server'">On this server</button>
                <button type="button" class="rounded py-1.5 transition-colors" :class="state.runsOn === 'local' ? 'bg-default font-semibold shadow-xs ring-1 ring-default' : 'text-muted'" @click="state.runsOn = 'local'">On this computer</button>
              </div>
            </UFormField>
            <template v-if="state.runsOn === 'server'">
              <!-- Model alone (Name is on the face, #1227): half the row from sm up, as wide as it was, for a model's short name. -->
              <div v-if="takesAccount" class="grid gap-4 sm:grid-cols-2">
                <UFormField label="Model" name="model" :error="modelError || undefined" data-launch-model>
                  <ModelField v-model="model" :agent="selected ? { id: selected.id, name: selected.name, version: selected.identity?.version } : null" :recent="modelNames" placeholder="The agent's choice" autocapitalize="off" autocorrect="off" spellcheck="false" :list="modelNames.length ? modelListId : undefined" data-launch-model-input />
                  <datalist v-if="modelNames.length" :id="modelListId" data-launch-model-names>
                    <option v-for="n in modelNames" :key="n" :value="n" />
                  </datalist>
                </UFormField>
              </div>
              <div v-if="argsShown" class="flex flex-col gap-1.5">
                <UFormField
                  label="Extra arguments"
                  name="args"
                  :hint="selected?.allowArgs ? undefined : 'this agent takes no extra arguments now'"
                  :help="selected?.allowArgs ? undefined : 'Recorded at its launch: the server refuses a clone with them; clear them to clone without'"
                  :error="modelTwice || undefined"
                  data-launch-args-field
                >
                  <AgentArgsField v-model="state.args" :agent="selected?.allowArgs ? { id: selected.id, name: selected.name, version: selected.identity?.version } : null" :model-field="takesAccount" :yolo-args="recipeArgs" :cwd="state.cwd" above @problem="argsProblem = $event" autocapitalize="off" autocorrect="off" spellcheck="false" data-launch-args />
                </UFormField>
                <p v-if="selected?.allowArgs && runsView.argv.length" class="text-xs text-muted [overflow-wrap:anywhere]" data-launch-runs>
                  Runs: <code class="font-mono" data-mono="command">{{ joinArgv(runsView.argv) }}</code><template v-if="takesAccount && model.trim()"> · model {{ model.trim() }}</template>
                </p>
              </div>
            </template>
          </MoreOptions>
          <div v-else-if="showsRunAs" class="flex min-w-0 justify-end">
            <!-- A fold that holds nothing is not drawn; Run as stays where it was, at the right end of that row. -->
            <RunAsChoice v-model="runAs" orientation="horizontal" :ui="{ root: 'items-center gap-3', wrapper: 'flex-none' }" />
          </div>
        </div>
      </form>
    </template>
    <template #footer>
      <!-- Yolo beside Launch: one press, on the face, the same words on and off; on a phone it takes its own line above the buttons. -->
      <div class="flex w-full flex-wrap items-center gap-x-4 gap-y-3">
        <span v-if="localReady" class="flex items-center gap-2 text-xs text-muted"><span class="size-1.5 rounded-full bg-warning animate-pulse" aria-hidden="true" />Waiting for your machine…</span>
        <UTooltip v-else-if="state.runsOn === 'server'" :text="YOLO_TIP">
          <div class="flex min-w-0 items-center max-sm:min-h-11" :inert="submitting || undefined" data-launch-yolo>
            <USwitch v-model="yoloShown" :disabled="!!yoloOff" :ui="{ label: 'font-medium' }" data-yolo-switch>
              <template #label>Yolo <span class="font-normal text-muted" data-yolo-words>{{ yoloOff || 'skips permission prompts' }}</span></template>
            </USwitch>
          </div>
        </UTooltip>
        <div class="ms-auto flex items-center gap-2">
          <UButton label="Cancel" color="neutral" variant="ghost" class="max-sm:min-h-11" @click="open = false" />
          <UButton v-if="cloning" label="Clone" icon="i-lucide-copy" :loading="submitting" :disabled="!state.agentId || !!cloneNamed.problem" class="max-sm:min-h-11" data-launch-clone-submit @click="submit" />
          <UButton v-else-if="state.runsOn === 'server'" label="Launch" icon="i-lucide-play" :loading="submitting" :disabled="!state.agentId || !!messageError || (argsShown && !!argsProblem)" class="max-sm:min-h-11" data-launch-submit @click="submit" />
        </div>
      </div>
    </template>
  </UModal>
</template>
