<script setup lang="ts">
import type { DispatchTicket, PlanSummary } from '~/composables/useDispatch'
import type { AgentInfo } from '~/composables/useSessions'
import type { TicketPlans } from '~/composables/useTicketPlans'
import { capacityKey } from '~/utils/capacity'
import { launchLines, sheetNotes, sheetRows } from '~/utils/crewLaunch'
import { displayBy, stateWords } from '~/utils/brakeman'
import { ticketPath } from '~/utils/dispatch'
import { launchBlockers, planRemedy, revisionTag, yoloWords } from '~/utils/dispatchPlans'
import { crewWait } from '~/utils/crewWords'
import { runItems } from '~/utils/status'
import { CommandRefused, mintCommandId } from '~/utils/tasks'
import { commandEdits, commandsFrom, commandsProblem, nextPart, planOf, planProblem, planningWords, rulesTicket, sameCommands, type CommandEdits } from '~/utils/ticketPlan'
import { planWith, startChoices, startMembers, startPair, vendorWords, type StartPair, type TicketStart } from '~/utils/ticketStart'

/**
 * Start (#1333): the ticket page's main action. It says who builds and who checks, each changed here before the press, and one press
 * launches the approved plan. With another agent chosen, the press first proposes the same plan with that agent: the
 * person's press is the approval, of the plan they approved and the agent they just chose. So it is with the commands and files, which may
 * have turned out wrong in the crew's first run (#1503). A plan of one builder and one checker is approved
 * and started by the one press, as one act of the server's (#1358), and the run's page opens; one of another shape is approved in the Plan section first.
 * The press approves whatever an approval cures: a plan proposed, one whose ticket was edited since its approval, and a revision the
 * person chose in the Plan section in place of the approved one (`choose`), which is named above the press with the way back.
 * Every step is made on the ticket as it was at the press: changed since, by anyone else, it stops the start.
 * A step that fails is said in place, and the next press goes on from it, never making a second run. A run at work is shown in place of the press; one that ended is said above it, with the way to its result. A trial's plan asks first, in its
 * launch dialog, which says how many candidates it starts.
 *
 * With no plan the press has one drafted from the project's code (useTicketDraft): it is shown as being written, then whole, every part of
 * it to change (DispatchStartPlan). "Approve and start" writes the done lines into the ticket's acceptance criteria and the rest into a
 * plan revision, and approves and launches that in the one act. Nothing is built, and no command of the plan is run, before that press.
 * A draft that says how to split a very big ticket asks that first (DispatchStartSplit): split, or kept whole. In a project with
 * no rules file the first such press offers to have one written: yes makes a ticket of it and starts that as any other.
 */
const props = defineProps<{
  ticket: DispatchTicket
  plans: TicketPlans
  project: string
  archived: boolean
  agents: readonly AgentInfo[]
  /** The ticket's run at work, when one is. */
  running: { id: string; label: string } | null
  /** The ticket's newest run once it ended, and how, in the status language's words. */
  ended: { id: string; words: string } | null
  /** Saves the ticket's acceptance criteria, made against `base` on the ticket at `rev`: the revision that made, null when it was not. */
  saveAcceptance: (text: string, base: string, rev: number) => Promise<number | null>
}>()
const emit = defineEmits<{ trial: []; result: [] }>()
const section = useTemplateRef<HTMLElement>('section')

const api = useDispatchApi()
const approved = computed(() => props.plans.approved.value)
const proposed = computed(() => props.plans.plans.value.find((p) => p.state === 'proposed') ?? null)
/** The revision a draft became, proposed and not approved yet, with what it was made of: the next press approves it. */
const revision = ref<{ of: string; plan: PlanSummary } | null>(null)
/** The revision chosen in the Plan section for the press, while it still waits for its approval. */
const chosenPlan = ref('')
const selected = computed(() => props.plans.plans.value.find((p) => p.id === chosenPlan.value && (p.state === 'proposed' || p.state === 'superseded')) ?? null)
/** The plan a press starts: the one chosen, else the approved one, else the one proposed, but for a draft's own (the draft is shown until it is approved). */
const current = computed(() => selected.value ?? approved.value ?? (revision.value ? null : proposed.value))
const body = computed(() => (current.value ? (props.plans.bodies.get(current.value.id) ?? null) : null))
const trial = computed(() => !!body.value?.crew.compare)

/** The server's own pick, for a ticket with no plan, and whether one vendor is all there is. */
const picked = ref<TicketStart | null>(null)
/** Why the pick could not be read: with no plan, Start waits for it, since it says who builds, who checks and whether to offer the rules. */
const unread = ref('')
let reads = 0
async function readPick() {
  const n = ++reads
  picked.value = null
  unread.value = ''
  try {
    const s = await api.start(props.ticket.key)
    if (n === reads) picked.value = s
  } catch (e) {
    if (n === reads) unread.value = (e as Error).message
  }
}
watch(() => props.ticket.key, readPick, { immediate: true })

// The plan step's draft, with the request that asked for it.
const draft = useTicketDraft(
  () => props.ticket.key,
  () => props.ticket.acceptance,
  () => (picked.value ? (picked.value.before ?? null) : undefined),
)
/** Who builds and who checks as the plan has them, else as last picked when a draft was asked for, else as the server would; null for a plan of another shape. */
const given = computed<StartPair | null>(() => {
  if (body.value) return startPair(body.value.crew)
  if (current.value || !picked.value?.builder) return null
  const { builder, checker } = draft.request.value ?? {}
  return builder && checker ? { builder, checker } : picked.value
})
const chosen = reactive<{ builder?: string; checker?: string }>({})
watch(
  () => props.ticket.key,
  () => {
    delete chosen.builder
    delete chosen.checker
  },
)
const pair = computed<StartPair | null>(() => (given.value ? { builder: chosen.builder ?? given.value.builder, checker: chosen.checker ?? given.value.checker } : null))
const changed = computed(() => !!pair.value && !!given.value && (pair.value.builder !== given.value.builder || pair.value.checker !== given.value.checker))
/** The plan's commands and files as the person is changing them; null until they ask to. */
const commands = ref<CommandEdits | null>(null)
watch(() => current.value?.id, () => (commands.value = null))
const rewritten = computed(() => (commands.value && body.value?.ready && !sameCommands(commands.value, body.value.ready) ? commandsFrom(commands.value, body.value.ready) : null))
const commandsWrong = computed(() => (rewritten.value ? commandsProblem(commands.value!, body.value!.ready!) : ''))
const choices = computed(() => startChoices(props.agents, pair.value ? [pair.value.builder, pair.value.checker] : []))
const others = computed(() => {
  if (!body.value || given.value) return ''
  const { builders, checkers } = startMembers(body.value.crew)
  return `${builders.join(', ')} ${builders.length === 1 ? 'builds' : 'build'}; ${checkers.length ? `${checkers.join(', ')} ${checkers.length === 1 ? 'checks' : 'check'}` : 'nobody checks'}. Revise the plan to change who does what.`
})
const sameVendor = computed(() => (pair.value ? vendorWords(pair.value, props.agents, !!picked.value?.oneVendor) : ''))
const yolo = computed(() => (body.value ? yoloWords(body.value.crew.yolo) : null))

// What needs the person before the press, as the crew's launch sheet says it: an agent signed out, a limit reached.
const cap = useCapacity()
const accounts = useAccounts()
onMounted(() => void accounts.store.load())
const members = computed(() => {
  const p = pair.value
  if (!p || !body.value) return []
  const names = startMembers(body.value.crew)
  // An agent just chosen takes nothing of the one before: its model and its account go with it.
  const as = (name: string, agentId: string) => {
    const m = body.value!.crew.members!.find((x) => x.name === name)!
    return m.agentId === agentId ? m : { name, agentId }
  }
  return [as(names.builders[0]!, p.builder), as(names.checkers[0]!, p.checker)]
})
const viewOf = (q: Parameters<typeof cap.entry>[0]) => cap.entry(q).view
const lines = computed(() => launchLines(members.value, { agents: props.agents, doc: accounts.doc.value, managed: true, yolo: !!body.value?.crew.yolo, view: viewOf }))
const notes = computed(() => sheetNotes(sheetRows(lines.value, members.value, accounts.doc.value, viewOf), viewOf))
watch(
  () => lines.value.map((l) => capacityKey(l.query)).join(' '),
  (_key, _old, onCleanup) => {
    const shown = lines.value.map((l) => ({ ...l.query }))
    for (const q of shown) void cap.store.watch(q)
    onCleanup(() => shown.forEach((q) => cap.store.unwatch(q)))
  },
  { immediate: true },
)

/** Whether the plan waits for an approval, which cures it: proposed or superseded, or approved for the ticket as it was before an edit. */
const waits = computed(() => {
  const c = current.value
  return !!c && (c.state === 'proposed' || c.state === 'superseded' || (c.stale?.remedy === 'approve' && planRemedy(c) === 'approve'))
})
/** Whether the press approves the plan too: one builder and one checker, and no trial. */
const approves = computed(() => waits.value && !!given.value && !trial.value)
/** What stops the plan's launch; one the press approves as it will be once approved. */
const next = computed(() => (current.value && (approves.value || current.value.state === 'proposed') ? { ...current.value, state: 'approved' as const, stale: undefined } : current.value))
const blockers = computed(() => launchBlockers(next.value, { ticket: props.ticket, project: props.project, archived: props.archived, server: props.plans.server }))
/** Why Start cannot be pressed: a plan not approved yet, or what stops a launch. */
const why = computed(() => {
  if (!props.plans.listed.value) return 'Reading the plan…'
  if (!current.value) {
    if (props.plans.server.managedOff || props.plans.server.noLedger) return `${props.plans.server.managedOff || props.plans.server.noLedger}.`
    if (unread.value) return `Who builds and who checks could not be read: ${unread.value}`
    if (!picked.value) return 'Reading who builds and who checks…'
    if (!picked.value.builder) return 'No agent is installed and signed in on this server: add one first.'
    return draft.loaded.value ? '' : 'Reading the plan…'
  }
  if (blockers.value.length) return `${blockers.value[0]}.`
  if (!body.value) {
    const e = props.plans.bodyErrors.get(current.value.id)
    return e ? `The plan could not be read: ${e}` : 'Reading the plan…'
  }
  if (current.value.state !== 'approved' && !approves.value) return `Approve revision ${current.value.n} of the plan first.`
  return ''
})
const refusedByServer = computed(() => !!(props.plans.server.managedOff || props.plans.server.noLedger))

const step = ref<'' | 'ask' | 'split' | 'plan' | 'launch'>('')
const error = ref('')
const started = ref<{ id: string; label: string } | null>(null)
/** The launch last sent, until it is settled (`settled`): its plan started again is the same launch, never another run. `approve`: the server approves the revision with it. */
const sent = ref<{ id: string; plan: PlanSummary; rev: number; approve: boolean } | null>(null)
/** It, while the page shows its plan: the next press settles it, whatever keeps a new one from being pressed. */
const op = computed(() => (sent.value?.plan.id === current.value?.id ? sent.value : null))
/** A revision with what the person changed here that is proposed and not started yet, by what it was made of: the next press starts it, and proposes no other. */
let made: { of: string; plan: PlanSummary } | null = null
/** The launch last sent was carried out, by its answer or by its crew seen at work. The revision it made is approved: it is the ticket's plan now, and the next press starts that. */
function settled() {
  sent.value = made = revision.value = null
  chosenPlan.value = ''
  error.value = ''
}
watch(
  () => props.ticket.key,
  () => {
    sent.value = null
    made = null
    revision.value = null
    chosenPlan.value = ''
    offering.value = whole.value = false
    rulesOp = ''
    error.value = ''
    started.value = null
  },
)
// With the approved plan withdrawn, the project's commands, which may have been its own, are read again.
watch(() => approved.value?.id, (id, was) => was && !id && void readPick())

// The plan step.
const bkIdentity = useIdentity()
const sessions = useAttention()
const needsYou = useNeedsYou()
/** Whether the person keeps a very big ticket whole, so its own plan is shown and not the split. */
const whole = ref(false)
/** What the section shows in place of the plain press: the offer of rules, the plan being written, a big ticket's split, or the plan to approve. */
const view = computed<'' | 'rules' | 'planning' | 'split' | 'draft'>(() => {
  if (current.value || !props.plans.listed.value) return ''
  if (offering.value) return 'rules'
  if (draft.phase.value === 'planning') return 'planning'
  if (draft.parts.value.length && !whole.value) return 'split'
  // With what the server says of the project's folder, its commands among it: what is shown is what the approval sends.
  return draft.draft.value && (picked.value || unread.value) ? 'draft' : ''
})
const planner = computed(() => sessions.sessions.value.find((s) => s.id === draft.request.value?.sessionId))
const asks = computed(() => planner.value?.attention?.state === 'needs_input')
const failed = computed(() => (!current.value && draft.phase.value === 'failed' && draft.request.value ? `The plan was not written: ${stateWords(draft.request.value)}.` : ''))

async function askPlan() {
  if (step.value) return
  step.value = 'ask'
  error.value = ''
  offering.value = false
  try {
    await draft.ask(pair.value, displayBy(bkIdentity.name.value))
  } catch (e) {
    error.value = `The plan was not asked for: ${(e as Error).message}`
  } finally {
    step.value = ''
  }
}
async function cancelPlan() {
  error.value = ''
  try {
    await draft.cancel()
  } catch (e) {
    error.value = (e as Error).message
  }
}

/** Makes the pieces tickets under this one; what fails is said, and the next press makes the rest. */
async function splitTicket() {
  if (step.value) return
  const key = props.ticket.key
  step.value = 'split'
  error.value = ''
  try {
    await draft.split(displayBy(bkIdentity.name.value))
  } catch (e) {
    if (key === props.ticket.key) error.value = `Not every ticket was made: ${(e as Error).message}`
  } finally {
    step.value = ''
  }
}
/** Opens the piece to build next, its Start pressed for the person. */
function startPart(key: string) {
  startNext.value = key
  return navigateTo(ticketPath(key))
}

const planWrong = computed(() => (draft.draft.value ? planProblem(draft.draft.value.edits, draft.draft.value.from) : ''))
/** The done lines saved, the revision made and approved, and launched; each step done stays done, and the next press goes on after it. */
async function approveDraft() {
  const d = draft.draft.value
  const p = pair.value
  if (step.value || !d || !p || why.value || planWrong.value) return
  const key = props.ticket.key
  let rev = props.ticket.rev
  const first = picked.value?.firstCommit
  const asShown = () => JSON.stringify(planOf(d.edits, d.from, p))
  const of = asShown()
  error.value = ''
  step.value = 'plan'
  try {
    // The project's commands may have been corrected or withdrawn on another ticket's page. What nobody touched in the draft is then as they
    // are now, and is shown before it is sent.
    const now = await api.start(key)
    if (key !== props.ticket.key) return
    picked.value = now
    await nextTick()
    if (asShown() !== of) {
      error.value = "The project's commands and files were changed since the page showed them, so nothing was started. Read them again, then press again."
      return
    }
    if (props.ticket.acceptance !== d.edits.acceptance) {
      if (props.ticket.acceptance !== d.own) {
        d.own = props.ticket.acceptance
        error.value = "The ticket's done lines were changed while you read the plan. Press again to replace them with the ones here."
        return
      }
      const saved = await props.saveAcceptance(d.edits.acceptance, d.own, rev)
      if (!saved) {
        await nextTick() // the ticket as it is now, which a refused save reads
        if (key === props.ticket.key) error.value = props.ticket.rev !== rev ? CHANGED : 'The done lines were not saved to the ticket, so nothing was started. Press again.'
        return
      }
      rev = saved
      sent.value = null
    }
    d.own = d.edits.acceptance
    // Another ticket's page meanwhile: the plan would be made on that one.
    if (key !== props.ticket.key) return
    if (revision.value?.of !== of) {
      const made = await props.plans.propose(planOf(d.edits, d.from, p, first), rev)
      if (!made) throw new Error('the plan was not made')
      if (key !== props.ticket.key) return
      revision.value = { of, plan: made }
    }
    await launchNow(key, '', revision.value.plan, rev, true)
  } catch (e) {
    said(key, e)
  } finally {
    step.value = ''
  }
}

// The project's rules: offered once, by the first press of Start that needs a plan.
const offering = ref(false)
/** The rules ticket's operation, kept so that a press after a lost answer makes the same one ticket. */
let rulesOp = ''
/** The ticket whose Start is pressed for the person as its page opens: the rules' ticket they just asked for, or a split's next piece. */
const startNext = useState<string>('dispatch-start-next', () => '')
async function writeRules() {
  if (step.value) return
  step.value = 'ask'
  error.value = ''
  try {
    rulesOp ||= mintCommandId()
    const by = bkIdentity.name.value.trim()
    const { ticket } = await api.createTicket({ opId: rulesOp, ...(by ? { byName: by } : {}), ...rulesTicket(props.project) })
    if (!ticket) throw new Error('the server did not answer with it')
    await api.rulesAnswered(props.project)
    offering.value = false
    startNext.value = ticket.key
    await navigateTo(`/dispatch/${props.project}/${ticket.number}`)
  } catch (e) {
    error.value = `The rules' ticket could not be started: ${(e as Error).message}`
  } finally {
    step.value = ''
  }
}
async function skipRules() {
  if (step.value) return
  step.value = 'ask'
  error.value = ''
  try {
    await api.rulesAnswered(props.project)
    if (picked.value) picked.value = { ...picked.value, offerRules: false }
  } catch (e) {
    error.value = (e as Error).message
    return
  } finally {
    step.value = ''
  }
  await askPlan()
}

/**
 * A revision of one builder and one checker chosen in the Plan section: the press approves and starts it, in place of the approved one.
 * The section takes the focus, never its button: a key held on the choice presses nothing.
 */
function choose(p: PlanSummary) {
  if (step.value || op.value) return
  chosenPlan.value = p.id
  error.value = ''
  void nextTick(() => section.value?.focus())
}
defineExpose({ choose })

/** The one press: the plan's launch, approved first when it waits for that, or, with no plan, the drafting of one. */
function press() {
  if (current.value) return start()
  if (step.value || why.value) return
  if (picked.value?.offerRules) offering.value = true
  else return askPlan()
}

async function withChosen(from: PlanSummary, p: StartPair, rev: number): Promise<PlanSummary> {
  const next = planWith(from, body.value!, p, rewritten.value)
  const of = JSON.stringify(next)
  if (made?.of !== of) {
    const plan = await props.plans.propose(next, rev)
    if (!plan) throw new Error('the plan with what you changed was not made')
    made = { of, plan }
  }
  return made.plan
}

async function start() {
  if (step.value || (!op.value && (why.value || commandsWrong.value || !current.value))) return
  if (!op.value && trial.value) {
    emit('trial')
    return
  }
  const { key, rev } = props.ticket
  let plan = current.value!
  const of = plan.id
  // Read before the plan is made again: the list is read anew then, and the new revision's crew is not known at once. A revision
  // made here is one builder and one checker by its making.
  const approve = !!given.value || changed.value
  error.value = ''
  try {
    if (changed.value || rewritten.value) {
      step.value = 'plan'
      plan = await withChosen(plan, { ...pair.value! }, rev)
      if (key !== props.ticket.key) return
    }
    // One builder and one checker: the server approves, when the plan waits for that, and starts, in one act.
    await launchNow(key, of, plan, rev, approve)
  } catch (e) {
    said(key, e)
  } finally {
    step.value = ''
  }
}

/** Launches `plan` on the ticket `key`, while the page shows it or the plan `of` it was made of ('' for a draft), and says how it went. */
async function launchNow(key: string, of: string, plan: PlanSummary, rev: number, approve: boolean) {
  if (![of, plan.id].includes(current.value?.id ?? '')) {
    error.value = CHANGED
    return
  }
  if (sent.value?.plan.id !== plan.id) sent.value = { id: props.plans.mintOpId(), plan, rev, approve }
  const s = sent.value
  step.value = 'launch'
  const out = await props.plans.launch(s.plan, '', s.id, undefined, s.rev, s.approve)
  if (key !== props.ticket.key) return
  // Settled meanwhile, by its crew seen at work: only a run to open is news then.
  if (!sent.value && out.state !== 'started' && out.state !== 'working') return
  if (out.state === 'refused') sent.value = null
  else if (out.state !== 'pending') settled()
  if (out.state === 'started') {
    // The press opens the run: what happens next is said there.
    started.value = { id: out.launch.runId, label: out.launch.label }
    await navigateTo(`/runs/${encodeURIComponent(out.launch.runId)}`)
  } else if (out.state === 'working') {
    // Another tab or device started the ticket's crew: that one is opened, and no other is started.
    started.value = out.run
    await navigateTo(`/runs/${encodeURIComponent(out.run.id)}`)
  } else if (out.state === 'refused' && out.code === 'stale_revision') error.value = CHANGED
  else error.value = out.state === 'failed' ? `The run could not start: ${out.words}` : out.words
}
/** What is said when the ticket, or its plan, is not as it was at the press. */
const CHANGED = 'The ticket was changed since the page showed it to you, so nothing was started. Read it again, then press again.'
function said(key: string, e: unknown) {
  if (key !== props.ticket.key) return
  if (step.value === 'launch' && !sent.value) return // settled while its answer was lost
  if (e instanceof CommandRefused && e.receipt.refusal === 'stale_revision') error.value = CHANGED
  else error.value = step.value === 'launch' ? `${(e as Error).message}: press Start again; it is the same launch` : props.plans.failureWords(e)
}
/** The run at work: the ticket's, or the one just started until the ticket's runs are read again. */
const run = computed(() => props.running ?? (started.value?.id === props.ended?.id ? null : started.value))
/** What the run waits for, in words after its name; '' while it is at work. */
const runWaits = computed(() => (run.value && crewWait(sessions.runOf(run.value.id), sessions.sessions.value, runItems(needsYou.items.value, run.value.id))?.words) || '')
watch(
  () => props.running?.id,
  (id) => {
    if (!id) return
    started.value = null
    if (sent.value) settled()
  },
)
// The ticket opened by the person's press (startNext): its Start is pressed once it can be.
watch(
  () => startNext.value === props.ticket.key && draft.loaded.value && !!picked.value && !why.value,
  (go) => {
    if (!go) return
    startNext.value = ''
    if (!current.value && !run.value && draft.phase.value === 'none') void askPlan()
  },
  { immediate: true },
)
</script>

<template>
  <section ref="section" tabindex="-1" class="flex scroll-mt-14 flex-col gap-2 rounded-lg p-4 outline-none ring ring-default" aria-label="Start" data-start :data-start-state="run ? 'running' : why ? 'blocked' : view || 'ready'" :data-start-plan="current?.n ?? ''">
    <!-- The Yolo warning stays above the button. -->
    <p v-if="!run && !view && current && body?.crew.yolo && yolo && !(why && !op)" class="text-xs text-warning text-pretty" data-start-yolo="on">{{ yolo.label }}: {{ yolo.words }}</p>
    <div class="flex flex-wrap items-end gap-3">
      <template v-if="run">
        <p class="min-w-0 flex-1 self-center text-sm"><template v-if="!runWaits">A crew is at work: </template><span class="text-highlighted">{{ run.label || run.id }}</span>{{ runWaits && ` ${runWaits}` }}</p>
        <UButton label="Open the run" icon="i-lucide-arrow-right" color="neutral" variant="outline" :to="`/runs/${encodeURIComponent(run.id)}`" :data-start-run="run.id" />
      </template>
      <template v-else>
        <div v-if="ended && !view" class="flex w-full flex-wrap items-center gap-3" data-start-ended>
          <p class="min-w-0 flex-1 text-sm">The last crew: <span class="text-highlighted">{{ ended.words }}</span></p>
          <UButton label="See the result" icon="i-lucide-arrow-down" data-start-result @click="emit('result')" />
        </div>
        <template v-if="pair">
          <UFormField label="Builds" size="sm" class="w-full sm:w-60">
            <USelect :model-value="pair.builder" :items="choices" :disabled="!!step || !!op" aria-label="Who builds" class="w-full" :data-start-builder="pair.builder" @update:model-value="(v) => (chosen.builder = String(v))" />
          </UFormField>
          <UFormField label="Checks" size="sm" class="w-full sm:w-60">
            <USelect :model-value="pair.checker" :items="choices" :disabled="!!step || !!op" aria-label="Who checks" class="w-full" :data-start-checker="pair.checker" @update:model-value="(v) => (chosen.checker = String(v))" />
          </UFormField>
        </template>
        <p v-else-if="others" class="min-w-0 flex-1 self-center text-sm text-muted" data-start-members>{{ others }}</p>
        <UButton v-if="!view && !commands" :label="approves ? 'Approve and start' : ended ? 'Start again' : 'Start'" icon="i-lucide-play" :color="ended ? 'neutral' : 'primary'" :variant="ended ? 'outline' : 'solid'" :loading="!!step" :disabled="!op && !!why" data-start-press @click="press" />
      </template>
    </div>
    <template v-if="!run">
      <p v-if="why && !op" class="flex flex-wrap items-center gap-2 text-sm text-muted" data-start-why>
        {{ why }}
        <UButton v-if="refusedByServer" label="Try again" icon="i-lucide-rotate-cw" size="xs" color="neutral" variant="outline" @click="plans.forgetRefusals()" />
        <UButton v-else-if="unread && !current" label="Try again" icon="i-lucide-rotate-cw" size="xs" color="neutral" variant="outline" data-start-reread @click="readPick" />
      </p>
      <p v-else-if="current && yolo" class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted" data-start-plan-line>
        <span>
          {{ approves ? 'Approves and starts' : 'Starts' }} {{ revisionTag(current.n) }} of the plan{{ approves ? ', shown in full below' : '' }}{{ changed || rewritten ? `, ${approves ? '' : 'approved again '}with what you changed here` : '' }}.
          <span v-if="!body?.crew.yolo" data-start-yolo="off">{{ yolo.label }}: {{ yolo.words }}</span>
        </span>
        <UButton v-if="body?.ready && !commands && !step && !op" label="Change commands and files" size="xs" color="neutral" variant="outline" data-start-change @click="commands = commandEdits(body.ready)" />
        <UButton v-if="selected && approved && !step && !op" :label="`Use ${revisionTag(approved.n)}, the approved plan, instead`" size="xs" color="neutral" variant="outline" data-start-unchoose @click="chosenPlan = ''" />
      </p>
      <p v-else-if="!view && !failed" class="text-xs text-muted" data-start-plans>No plan yet: Start has one written from the project's code. Nothing is built before you approve it.</p>
      <p v-if="sameVendor" class="text-xs text-muted" data-start-vendor>{{ sameVendor }}</p>
      <p v-for="n in notes" :key="n.words" class="text-xs" :class="n.color === 'error' ? 'text-error' : 'text-warning'" data-start-note>{{ n.words }}</p>
      <p v-if="failed && view !== 'rules'" class="text-sm text-warning [overflow-wrap:anywhere]" data-start-failed>{{ failed }} {{ view ? '' : 'Start tries again.' }}</p>
      <p v-if="draft.problem.value && !current" class="text-sm text-warning [overflow-wrap:anywhere]" data-start-unread>{{ draft.problem.value }}</p>

      <div v-if="view === 'rules'" class="flex flex-wrap items-center gap-2 border-t border-default pt-3" data-start-rules>
        <p class="min-w-0 basis-80 grow text-sm">This project has no rules for agents yet. Have a short <span class="font-mono" data-mono="path">AGENTS.md</span> written first? It becomes a ticket of its own.</p>
        <UButton label="Write the rules first" icon="i-lucide-scroll-text" :loading="step === 'ask'" data-start-rules-yes @click="writeRules" />
        <UButton label="Skip" color="neutral" variant="outline" :disabled="!!step" data-start-rules-skip @click="skipRules" />
      </div>

      <div v-else-if="view === 'planning'" class="flex flex-wrap items-center gap-2 border-t border-default pt-3" data-start-planning>
        <UIcon :name="asks ? 'i-lucide-message-circle-question' : 'i-lucide-loader-circle'" class="size-4 flex-none" :class="asks ? 'text-warning' : 'animate-spin text-muted motion-reduce:animate-none'" />
        <p class="min-w-0 basis-60 grow text-sm" role="status">{{ asks ? 'The planner asks you something before it can go on.' : planningWords(draft.request.value!, agents) }}</p>
        <UButton
          v-if="draft.request.value?.sessionId"
          :label="asks ? 'Answer it' : 'Watch'"
          icon="i-lucide-arrow-right"
          size="sm"
          :color="asks ? 'primary' : 'neutral'"
          :variant="asks ? 'solid' : 'outline'"
          :to="`/sessions/${encodeURIComponent(draft.request.value.sessionId)}`"
          data-start-watch
        />
        <UButton label="Cancel" size="sm" color="neutral" variant="ghost" data-start-cancel @click="cancelPlan" />
      </div>

      <DispatchStartSplit
        v-else-if="view === 'split'"
        :parts="draft.parts.value"
        :next="nextPart(draft.parts.value, ticket.children?.tickets ?? [])"
        :busy="step === 'split'"
        @split="splitTicket"
        @whole="whole = true"
        @start="startPart"
      />

      <DispatchStartPlan
        v-else-if="view === 'draft' && draft.draft.value"
        :key="draft.draft.value.id"
        :draft="draft.draft.value"
        :start="picked"
        :busy="step === 'plan' || step === 'launch'"
        :asking="step === 'ask'"
        :problem="planWrong"
        :blocked="!!why || !pair"
        :split="draft.parts.value.length > 0"
        @approve="approveDraft"
        @again="askPlan"
        @split="whole = false"
      />
      <div v-if="commands && !view" class="flex flex-col gap-3 border-t border-default pt-3" data-start-commands>
        <DispatchStartCommands :edits="commands" :offered="picked?.offered" :busy="!!step || !!op" />
        <p v-if="commandsWrong" class="text-sm text-error [overflow-wrap:anywhere]" data-start-problem>{{ commandsWrong }}</p>
        <div class="flex flex-wrap items-center gap-2">
          <UButton label="Approve and start" icon="i-lucide-play" :loading="!!step" :disabled="!op && (!!why || !!commandsWrong)" data-start-press @click="press" />
          <UButton label="Leave them as they are" color="neutral" variant="ghost" :disabled="!!step || !!op" data-start-unchange @click="commands = null" />
        </div>
      </div>
      <p v-if="error" role="alert" class="text-sm text-error [overflow-wrap:anywhere]" data-start-error>{{ error }}</p>
    </template>
  </section>
</template>
