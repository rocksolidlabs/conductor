import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, ref, type Ref } from 'vue'
import { useRunRecipients } from './useRunRecipients'

// The pick and the line begun, kept for each run for the tab's life (useRunRecipients), and the message bar's answer to a send
// (BroadcastBar's send): the line it sent goes from that run's keeping only while it is still the line kept there.

beforeEach(() => {
  const state = new Map<string, Ref<unknown>>()
  vi.stubGlobal('useState', (key: string, init: () => unknown) => {
    if (!state.has(key)) state.set(key, ref(init()))
    return state.get(key)
  })
  vi.stubGlobal('computed', computed)
})
afterEach(() => vi.unstubAllGlobals())

describe('the line a send took', () => {
  it('goes from its run once sent, as the plain send of a line left in the field', () => {
    const bar = useRunRecipients(ref('r-1'))
    bar.text.value = 'ship it'
    bar.sentLine('r-1', 'ship it')
    expect(bar.text.value).toBe('')
  })

  it('leaves a line begun since alone: the bar was left while its send was out, and a new line typed when it came back', () => {
    const away = useRunRecipients(ref('r-1'))
    away.text.value = 'ship it'
    // The bar came back (a new one, as the page draws it again), and the person typed again before the answer came.
    const back = useRunRecipients(ref('r-1'))
    back.text.value = 'and then the tests'
    away.sentLine('r-1', 'ship it')
    expect(back.text.value).toBe('and then the tests')
  })

  it("clears only the run it was sent from, whichever run the bar shows by the answer", () => {
    const run = ref('r-1')
    const bar = useRunRecipients(run)
    bar.text.value = 'ship it'
    run.value = 'r-2'
    bar.text.value = 'ship it'
    bar.sentLine('r-1', 'ship it')
    expect(bar.text.value, "the other run's line").toBe('ship it')
    run.value = 'r-1'
    expect(bar.text.value).toBe('')
  })
})
