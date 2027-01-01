import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'
import { useTicketDraft } from './useTicketDraft'

// The plan being drafted for a ticket (#1333, useTicketDraft): what a person changed in it stays with the ticket and the request it was
// made on. Its auto-imports (Vue's, useBrakeman) are stubbed; Brakeman answers at once, by the ticket asked about.

const brief = (ticket: string) => ({ brief: { items: [{ kind: 'draft_plan/1', ticket: `ticket:${ticket}`, acceptance: `- ${ticket} holds.` }, ...pieces] } })
let pieces: unknown[] = []
let requests: vue.Ref<Array<{ id: string; made: Array<{ item: number; state: string; key?: string }> }>>
let make: (item: number) => Promise<unknown>
let generation: vue.Ref<number>
let scope: vue.EffectScope
const settle = () => new Promise((resolve) => setTimeout(resolve, 0))

beforeEach(() => {
  generation = vue.ref(1)
  pieces = []
  requests = vue.ref([])
  scope = vue.effectScope()
  for (const k of ['ref', 'shallowRef', 'computed', 'reactive', 'watch'] as const) vi.stubGlobal(k, vue[k])
  let about = ''
  vi.stubGlobal('useBrakeman', () => ({
    generation,
    events: vue.ref({ seq: 0, id: '', state: '' }),
    requests,
    keptMake: () => undefined,
    forgetMake: () => {},
    make: (_r: unknown, item: number) => make(item),
    // Each ticket's newest request is a br-1: another server's, or one read back after a restore, is named as this one's.
    list: (q: { about: string }) => {
      about = q.about
      return Promise.resolve({ filtered: true, requests: [{ id: 'br-1', kind: 'plan', state: 'briefed', subjects: [q.about] }] })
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

  it('is none for a ticket that is one piece of work', async () => {
    expect((await drafted()).parts.value).toEqual([])
  })
})
