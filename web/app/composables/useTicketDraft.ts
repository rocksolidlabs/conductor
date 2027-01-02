import type { BrakemanRequest, BriefItem } from '../utils/brakeman'
import { closed, parseRef } from '../utils/brakeman'
import { makeAgain } from '../utils/brakemanCards'
import { commandEdits, personCancelled, planEdits, planPhase, splitParts, type CommandEdits, type PlanDraft, type PlanEdits } from '../utils/ticketPlan'
import type { PlanCommands, StartPair } from '../utils/ticketStart'
import { ApiError } from './useApi'

// The plan being drafted for a ticket (#1333): its plan requests as the server keeps them, so a reload, another browser or a link finds
// the plan where it stands, and the newest draft with what the person changed in it. The requests are read as the ticket is shown, and
// again on a `brakeman` event that may be about them; one read at a time, the rest one read after it.

/**
 * What a person changed in a draft, by the server, the ticket and the request it was made on (a request's id is its server's alone): kept while the app is open, since the ticket's page draws other views in its place.
 */
const kept = new Map<string, Pick<TicketDraft, 'edits' | 'first' | 'own' | 'from'>>()

/**
 * A draft with the edits on it: `own` is the ticket's acceptance the edits were made against, `first` what they began as, `from` whose
 * commands they are; `items` its whole brief.
 */
export interface TicketDraft {
  id: string
  item: PlanDraft
  items: BriefItem[]
  edits: PlanEdits
  first: string
  own: string
  from: PlanCommands
}

/** `before`: what the project's newest approved plan has Conductor run, which holds in place of the draft's own; null for none, undefined until it is read. */
export function useTicketDraft(key: () => string, acceptance: () => string, before: () => PlanCommands | null | undefined = () => undefined) {
  const bk = useBrakeman()
  const asked = shallowRef<BrakemanRequest[]>([])
  const loaded = ref(false)
  const draft = ref<TicketDraft | null>(null)
  const problem = ref('')
  let gen = 0
  let busy = false
  let again = false

  /** The ticket's own plan requests: `about` also finds one that only cites it. */
  const mine = (r: BrakemanRequest, k: string) => r.kind === 'plan' && parseRef(r.subjects?.[0] ?? '')?.ticket === k

  async function show(id: string, at: number) {
    if (draft.value?.id === id) return
    const { brief } = await bk.brief(id)
    if (at !== gen) return
    const items = brief?.items ?? []
    const item = items.find((i): i is PlanDraft => i.kind === 'draft_plan/1')
    if (!item) throw new Error('the plan was not kept')
    const on = `${bk.generation.value} ${key()} ${id}`
    let k = kept.get(on)
    if (!k) {
      const own = acceptance()
      const first = planEdits(item, own).acceptance
      // Planned again: the done lines a person had changed in the plan before stay, as the ticket's own do.
      const last = draft.value
      const theirs = last && last.edits.acceptance !== last.first ? last.edits.acceptance : own
      k = reactive({ edits: planEdits(item, theirs), first, own, from: item })
      kept.set(on, k)
    }
    draft.value = Object.assign(k, { id, item, items }) as TicketDraft
    follow()
  }

  /** The ticket's done lines changed meanwhile, or the project's commands were read: what nobody touched in the draft takes them; what a person changed stays the person's. */
  function follow() {
    const d = draft.value
    const from = before()
    if (d && from !== undefined) {
      const now: PlanCommands = from ?? d.item
      for (const [k, was] of Object.entries(commandEdits(d.from)) as Array<[keyof CommandEdits, string]>) {
        if (d.edits[k] !== was) continue
        d.from = { ...d.from, [k]: now[k] }
        d.edits[k] = commandEdits(now)[k]
      }
    }
    const now = acceptance()
    if (!d || d.own === now || d.edits.acceptance !== d.first) return
    d.own = now
    d.edits.acceptance = d.first = planEdits(d.item, now).acceptance
  }

  async function read() {
    if (busy) {
      again = true
      return
    }
    busy = true
    const at = gen
    try {
      do {
        again = false
        const k = key()
        try {
          const out = await bk.list({ about: `ticket:${k}`, kind: ['plan'], limit: 10 })
          if (at !== gen) return
          asked.value = out.filtered ? out.requests.filter((r) => mine(r, k)) : []
          const newest = asked.value.find((r) => r.state === 'briefed')
          if (newest) await show(newest.id, at)
          else draft.value = null
          problem.value = ''
        } catch (e) {
          if (at !== gen) return
          problem.value = `The ticket's plan could not be read: ${(e as Error).message}`
        }
        loaded.value = true
      } while (again && at === gen)
    } finally {
      if (at === gen) busy = false
    }
  }

  function restart() {
    gen++
    busy = again = false
    asked.value = []
    loaded.value = false
    draft.value = null
    problem.value = ''
    if (key()) void read()
  }
  watch([key, () => bk.generation.value], restart, { immediate: true })
  watch([acceptance, before], follow)
  watch(
    () => bk.events.value,
    (e) => {
      // An id of "" is the stream begun again; a queued request may be this ticket's, asked in another browser.
      if (e.seq > 0 && (e.id === '' || e.state === 'queued' || asked.value.some((r) => r.id === e.id))) void read()
    },
  )

  /** The newest request that says anything: one the person cancelled says nothing, and what came before it stands. */
  const request = computed<BrakemanRequest | null>(() => {
    const live = new Map(bk.requests.value.map((r) => [r.id, r]))
    return asked.value.map((r) => live.get(r.id) ?? r).find((r) => !personCancelled(r)) ?? null
  })
  const phase = computed(() => {
    const p = planPhase(request.value)
    // Briefed, and its brief on its way.
    return p === 'drafted' && draft.value?.id !== request.value?.id ? 'planning' : p
  })

  /** Asks for the ticket's plan, kept with who builds and who checks; the builder drafts it where Brakeman may not. */
  async function ask(pair: StartPair | null, by: string) {
    const at = gen
    const r = await bk.ask({ kind: 'plan', subjects: [`ticket:${key()}`], ...(pair && { planner: pair.builder, builder: pair.builder, checker: pair.checker }), ...(by ? { by } : {}) })
    if (at === gen && !asked.value.some((x) => x.id === r.id)) asked.value = [r, ...asked.value]
  }
  /** The request named `id` as the page has it now: its `made` says which pieces are tickets. */
  const now = (id = '') => bk.requests.value.find((r) => r.id === id)
  const parts = computed(() => splitParts(draft.value?.items ?? [], now(draft.value?.id)?.made))
  /** Makes each piece that is none yet a ticket under this one, in their order. One that fails stops it; asked again, it goes on from there.
   *  All are of the plan shown at the press: one drafted meanwhile (in another browser) is another split, and so is another token's. */
  async function split(by: string) {
    const of = draft.value?.id
    const on = bk.generation.value
    for (const { index, key } of parts.value) {
      if (key) continue
      if (on !== bk.generation.value) throw new Error('the token changed meanwhile')
      const r = now(of)
      if (!r) continue
      const again = makeAgain(r.made?.find((m) => m.item === index), bk.keptMake(r, index))
      if (again.kind === 'drop') bk.forgetMake(r, index)
      try {
        await (again.kind === 'finish' ? bk.finishMake(r, index) : bk.make(r, index, by ? { by } : {}))
      } catch (e) {
        // Made meanwhile from another browser: the request read again shows what it became.
        if (!(e instanceof ApiError) || e.code !== 'already_made') throw e
        if (on === bk.generation.value) await bk.readRequest(r.id)
      }
    }
  }
  async function cancel() {
    const r = request.value
    if (!r || closed(r.state)) return
    await bk.cancel(r.id)
    void read()
  }
  return { loaded, request, phase, draft, parts, problem, ask, split, cancel, read }
}
