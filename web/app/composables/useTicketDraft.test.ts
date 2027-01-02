import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'
import { ApiError } from './useApi'
import { useTicketDraft } from './useTicketDraft'

// The plan being drafted for a ticket (#1333, useTicketDraft): what a person changed in it stays with the ticket and the request it was
// made on. Its auto-imports (Vue's, useBrakeman) are stubbed; Brakeman answers at once, by the ticket asked about.

const brief = (ticket: string) => ({ brief: { items: [{ kind: 'draft_plan/1', ticket: `ticket:${ticket}`, acceptance: `- ${ticket} holds.` }, ...pieces] } })
let pieces: unknown[] = []
let requests: vue.Ref<Array<{ id: string; made: Array<{ item: number; state: string; key?: string }> }>>
let make: (item: number, of: string) => Promise<unknown>
let events: vue.Ref<{ seq: number; id: string; state: string }>
let newest: string
let reread: string[]
let generation: vue.Ref<number>
let scope: vue.EffectScope
const settle = () => new Promise((resolve) => setTimeout(resolve, 0))

beforeEach(() => {
  generation = vue.ref(1)
  pieces = []
  requests = vue.ref([])
  events = vue.ref({ seq: 0, id: '', state: '' })
  newest = 'br-1'
  reread = []
  scope = vue.effectScope()
  for (const k of ['ref', 'shallowRef', 'computed', 'reactive', 'watch'] as const) vi.stubGlobal(k, vue[k])
  let about = ''
  vi.stubGlobal('useBrakeman', () => ({
    generation,
    events,
    requests,
    keptMake: () => undefined,
    forgetMake: () => {},
    make: (r: { id: string }, item: number) => make(item, r.id),
    readRequest: (id: string) => Promise.resolve(void reread.push(id)),
    // Each ticket's newest request is a br-1: another server's, or one read back after a restore, is named as this one's.
    list: (q: { about: string }) => {
      about = q.about
      return Promise.resolve({ filtered: true, requests: [{ id: newest, kind: 'plan', state: 'briefed', subjects: [q.about] }] })
    },
    brief: () => Promise.resolve(brief(about.replace('ticket:', ''))),
  }))
})
afterEach(() => {
  scope.stop()
  vi.unstubAllGlobals()
})

describe("a draft's changes", () => {
  it('show on that draft alone: never on another ticket’s or another server’s, and again where they were made', async () => {
    const key = vue.ref('PL-1')
    const d = scope.run(() => useTicketDraft(() => key.value, () => ''))!
    await settle()
    d.draft.value!.edits.acceptance = '- Mine.'

    key.value = 'PL-2'
    await vue.nextTick()
    await settle()
    expect(d.draft.value!.edits.acceptance).toBe('- PL-2 holds.')

    key.value = 'PL-1'
    await vue.nextTick()
    await settle()
    expect(d.draft.value!.edits.acceptance).toBe('- Mine.')

    // Another token, so another server: its PL-1 and br-1 are not these.
    generation.value++
    await vue.nextTick()
    await settle()
    expect(d.draft.value!.edits.acceptance).toBe('- PL-1 holds.')
  })
})

describe("the project's commands", () => {
  const theirs = { checks: [{ id: 'test', argv: ['mvn', 'verify'] }], files: ['.env'] }
  const ran = { ticket: 'PL-0', ...theirs }
  it('are those of its newest approved plan, read before the draft or after it, and never in place of what a person changed', async () => {
    const before = vue.ref<typeof ran | null>()
    const d = scope.run(() => useTicketDraft(() => 'PL-1', () => '', () => before.value))!
    await settle()
    expect(d.draft.value!.edits).toMatchObject({ checks: '', files: '' })
    before.value = ran
    await vue.nextTick()
    expect(d.draft.value).toMatchObject({ from: theirs, edits: { checks: 'mvn verify', files: '.env' } })
    // That plan was withdrawn, and there is none before it: the draft's own again. While that is read, what is there stays.
    before.value = null
    await vue.nextTick()
    expect(d.draft.value!.edits).toMatchObject({ checks: '', files: '' })
    before.value = ran
    await vue.nextTick()
    before.value = undefined
    await vue.nextTick()

    // A person's own tests stay theirs, and the files, which they never touched, go with the plan that had them.
    d.draft.value!.edits.checks = 'mvn -q verify'
    before.value = null
    await vue.nextTick()
    expect(d.draft.value).toMatchObject({ from: { checks: theirs.checks, files: undefined }, edits: { checks: 'mvn -q verify', files: '' } })
    before.value = { ...ran, checks: [{ id: 'test', argv: ['make', 'test'] }] }
    await vue.nextTick()
    expect(d.draft.value).toMatchObject({ from: theirs, edits: { checks: 'mvn -q verify', files: '.env' } })

    // Planned again: the new draft takes them too, and its own commands are passed over.
    newest = 'br-2'
    events.value = { seq: 1, id: 'br-2', state: 'queued' }
    await vue.nextTick()
    await settle()
    expect(d.draft.value).toMatchObject({ id: 'br-2', edits: { checks: 'make test', files: '.env' } })
  })
})

describe("a very big ticket's split", () => {
  const piece = (title: string) => ({ kind: 'draft_ticket/1', project: 'PL', title, acceptance: '- It works.' })
  const drafted = async () => {
    requests.value = [{ id: 'br-1', made: [] }]
    const d = scope.run(() => useTicketDraft(() => 'PL-1', () => ''))!
    await settle()
    return d
  }

  it('is made in its order, one ticket a piece; one that fails stops it, and the next press makes the rest', async () => {
    pieces = [piece('The redirect'), { kind: 'fact/1', text: 'It loops.' }, piece('The session'), piece('The page')]
    const d = await drafted()
    expect(d.parts.value.map((p) => [p.index, p.item.title, p.key])).toEqual([[1, 'The redirect', undefined], [3, 'The session', undefined], [4, 'The page', undefined]])

    const asked: number[] = []
    let fails = true
    make = (item) => {
      asked.push(item)
      if (item === 3 && fails) return Promise.reject(new Error('the store is full'))
      requests.value = [{ id: 'br-1', made: [...requests.value[0]!.made, { item, state: 'made', key: `PL-${item + 1}` }] }]
      return Promise.resolve()
    }
    await expect(d.split('Ann')).rejects.toThrow('the store is full')
    expect(d.parts.value.map((p) => p.key)).toEqual(['PL-2', undefined, undefined])
    fails = false
    await d.split('Ann')
    expect(asked).toEqual([1, 3, 3, 4])
    expect(d.parts.value.map((p) => p.key)).toEqual(['PL-2', 'PL-4', 'PL-5'])
  })

  it('is made of the plan it was pressed on, whole, when another browser plans the ticket again meanwhile', async () => {
    pieces = [piece('The redirect'), piece('The session')]
    const d = await drafted()
    const asked: string[] = []
    make = async (item, of) => {
      asked.push(`${of} ${item}`)
      if (item !== 1) return
      pieces = [piece('Something else'), piece('Another thing')]
      newest = 'br-2'
      requests.value = [{ id: 'br-2', made: [] }, { id: 'br-1', made: [{ item, state: 'made', key: 'PL-2' }] }]
      events.value = { seq: 1, id: 'br-2', state: 'queued' }
      await vue.nextTick()
      await settle()
    }
    await d.split('Ann')
    expect(d.draft.value!.id).toBe('br-2')
    expect(asked).toEqual(['br-1 1', 'br-1 2'])
  })

  it('ends with the token it was pressed under, and says so: the next server has a br-1 of its own', async () => {
    pieces = [piece('The redirect'), piece('The session')]
    const d = await drafted()
    const asked: string[] = []
    make = (item, of) => {
      asked.push(`${of} ${item}`)
      generation.value++
      requests.value = [{ id: 'br-1', made: [] }]
      return Promise.reject(new ApiError(409, 'already_made', 'made already'))
    }
    await expect(d.split('Ann')).rejects.toThrow('the token changed meanwhile')
    expect(asked).toEqual(['br-1 1'])
    expect(reread).toEqual([])
  })

  it('is none for a ticket that is one piece of work', async () => {
    expect((await drafted()).parts.value).toEqual([])
  })
})
