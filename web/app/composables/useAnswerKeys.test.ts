import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { InboxAction, InboxItem } from '../utils/inbox'
import { answerKey, type AnswerKeys } from './useAnswerKeys'

const action = (label: string, over: Partial<InboxAction> = {}): InboxAction => ({ name: 'answer', label, expect: 'q1', scope: '', route: '', ...over })
const yes = action('Yes', { key: 1 })
const no = action('No', { key: 4 })
const item = { ref: 'question:a/1', actions: [yes, action('Always', { lasts: true }), action('Withdraw', { confirm: true }), no] } as InboxItem

describe('answerKey', () => {
  let overlays: object[] = []
  beforeEach(() => vi.stubGlobal('document', { querySelectorAll: () => overlays }))
  afterEach(() => {
    overlays = []
    vi.unstubAllGlobals()
  })
  /** Presses `key`: the answers it gave, and whether it was taken. */
  function press(key: string, over: Partial<AnswerKeys> = {}, event: Partial<KeyboardEvent> = {}, inside = '') {
    const got: Array<[string, string]> = []
    let taken = false
    const target = { closest: (s: string) => (inside && s.split(', ').includes(inside) ? {} : null) }
    answerKey({ key, target, preventDefault: () => (taken = true), ...event } as unknown as KeyboardEvent, {
      numbers: () => true,
      item: () => item,
      resting: () => false,
      answer: (r, a) => got.push([r, a.label]),
      ...over,
    })
    return { got, taken }
  }
  const nothing = { got: [], taken: false }

  it("presses the open item's answer of that number, once, and takes the key", () => {
    expect(press('1')).toEqual({ got: [[item.ref, 'Yes']], taken: true })
    expect(press('4'), "the agent's own number").toEqual({ got: [[item.ref, 'No']], taken: true })
  })

  it('leaves a number no answer has, any other key, and a held or modified one', () => {
    for (const k of ['2', '3', '5', '9', '0', 'a', 'Enter']) expect(press(k), k).toEqual(nothing)
    for (const e of [{ repeat: true }, { isComposing: true }, { altKey: true }, { ctrlKey: true }, { metaKey: true }]) expect(press('1', {}, e), JSON.stringify(e)).toEqual(nothing)
  })

  it('never presses an answer that lasts or one that asks first, whatever number it came with', () => {
    for (const over of [{ lasts: true }, { confirm: true }]) {
      const it = { ref: 'x', actions: [action('A', { key: 1, ...over })] } as InboxItem
      expect(press('1', { item: () => it }), JSON.stringify(over)).toEqual(nothing)
    }
  })

  it('leaves the key where the numbers are not drawn, the board rests, or no item is shown', () => {
    expect(press('1', { numbers: () => false })).toEqual(nothing)
    expect(press('1', { resting: () => true })).toEqual(nothing)
    expect(press('1', { item: () => null })).toEqual(nothing)
  })

  it('leaves a key another place took or owns, or one under a dialog or a menu', () => {
    expect(press('1', {}, { defaultPrevented: true })).toEqual(nothing)
    for (const at of ['input', 'textarea', 'select', '[contenteditable]', '.terminal-host', '[data-session-list]', '[data-row-panel]', '[data-palette]', '[data-session-tile]']) expect(press('1', {}, {}, at), at).toEqual(nothing)
    overlays = [{ checkVisibility: () => true }]
    expect(press('1')).toEqual(nothing)
    overlays = [{ checkVisibility: () => false }]
    expect(press('1').got).toHaveLength(1)
  })
})
