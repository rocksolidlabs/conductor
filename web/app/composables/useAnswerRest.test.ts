import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, shallowRef, type EffectScope } from 'vue'
import type { InboxAction, InboxItem } from '../utils/inbox'
import { ANSWER_REST_MS, useAnswerRest } from './useAnswerRest'

const action = (label: string, over: Partial<InboxAction> = {}): InboxAction => ({ name: 'answer', label, input: label, expect: 'q1', scope: `Types ${label}`, route: '/ws/sessions/a', ...over })
const board = (over: Partial<InboxItem> = {}) => ({ ref: 'question:a/1', question: 'Which?', actions: [action('Yes'), action('No')], ...over }) as InboxItem

describe('useAnswerRest', () => {
  let scope: EffectScope
  const item = shallowRef<InboxItem | null>(null)
  const pill = shallowRef(false)
  let resting: ReturnType<typeof useAnswerRest>
  beforeEach(() => {
    vi.useFakeTimers()
    item.value = null
    pill.value = false
    scope = effectScope()
    scope.run(() => (resting = useAnswerRest(() => item.value, () => pill.value)))
  })
  afterEach(() => {
    scope.stop()
    vi.useRealTimers()
  })
  const lit = () => {
    vi.advanceTimersByTime(ANSWER_REST_MS)
    expect(resting.value).toBe(false)
  }

  it('rests a board from the moment it appears, for its time and no longer', () => {
    expect(resting.value, 'nothing shown').toBe(false)
    item.value = board()
    expect(resting.value).toBe(true)
    vi.advanceTimersByTime(ANSWER_REST_MS - 1)
    expect(resting.value).toBe(true)
    vi.advanceTimersByTime(1)
    expect(resting.value).toBe(false)
    vi.advanceTimersByTime(10 * ANSWER_REST_MS)
    expect(resting.value).toBe(false)
  })

  it('rests again when another item, a question or an answer takes its place', () => {
    item.value = board()
    lit()
    for (const next of [
      board({ ref: 'question:a/2' }),
      board({ ref: 'question:a/2', question: 'Which now?' }),
      board({ ref: 'question:a/2', question: 'Which now?', actions: [action('Yes'), action('Never')] }),
      board({ ref: 'question:a/2', question: 'Which now?', actions: [action('Yes'), action('Never', { input: '9' })] }),
      board({ ref: 'question:a/2', question: 'Which now?', actions: [action('Yes')] }),
      board({ ref: 'question:a/2', question: 'Which now?', actions: [action('Yes', { key: 1 })] }),
    ]) {
      item.value = next
      expect(resting.value, JSON.stringify(next)).toBe(true)
      lit()
    }
  })

  it("rests again when a plan's words change, and when a task has a new attempt, under the same answers", () => {
    const plan = (done: string) => ({ ticket: 'STB-1', title: 'T', done, builder: 'a', checker: 'b', yolo: false })
    const attempt = (n: number) => [{ ref: 'run:r1', label: 'the run' }, { ref: `attempt:r1/build/${n}`, label: `attempt ${n}` }]
    for (const [was, now] of [
      [board({ ref: 'plan:STB-1/1', question: '', plan: plan('It builds') }), board({ ref: 'plan:STB-1/1', question: '', plan: plan('It builds, and deletes') })],
      // A plan of any other crew has no card: its title, its brief and, when stale, what holds now are its words.
      [board({ ref: 'plan:STB-1/1', question: '', title: 'STB-1 revision 1: Build' }), board({ ref: 'plan:STB-1/1', question: '', title: 'STB-1 revision 1: Delete' })],
      [board({ ref: 'plan:STB-1/1', question: '', brief: 'crew One' }), board({ ref: 'plan:STB-1/1', question: '', brief: 'crew Two' })],
      [board({ ref: 'plan:STB-1/1', question: '', now: 'the base moved' }), board({ ref: 'plan:STB-1/1', question: '', now: 'the ticket changed' })],
      [board({ ref: 'task:r1/build', question: '', evidence: attempt(2) }), board({ ref: 'task:r1/build', question: '', evidence: attempt(3) })],
    ] as const) {
      item.value = was
      lit()
      item.value = now
      expect(resting.value, now.ref).toBe(true)
      lit()
    }
  })

  it('rests again as the pill comes over it, and as it goes', () => {
    item.value = board()
    lit()
    for (const over of [true, false]) {
      pill.value = over
      expect(resting.value, `the pill ${over ? 'comes' : 'goes'}`).toBe(true)
      lit()
    }
  })

  it('does not rest for a read that changes nothing a person reads', () => {
    item.value = board()
    lit()
    item.value = board()
    expect(resting.value, 'the same board').toBe(false)
    item.value = board({ revision: '9', actions: [action('Yes', { expect: 'q9', scope: 'at 9' }), action('No', { expect: 'q9' })] })
    expect(resting.value, 'its revision alone').toBe(false)
  })

  it('starts its time again on a change, with one timer, and leaves none behind', () => {
    item.value = board()
    vi.advanceTimersByTime(ANSWER_REST_MS - 1)
    item.value = board({ question: 'Which now?' })
    vi.advanceTimersByTime(ANSWER_REST_MS - 1)
    expect(resting.value).toBe(true)
    expect(vi.getTimerCount()).toBe(1)
    scope.stop()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('has nothing to rest once no item is shown', () => {
    item.value = board()
    item.value = null
    expect(resting.value).toBe(false)
    expect(vi.getTimerCount()).toBe(0)
  })
})
