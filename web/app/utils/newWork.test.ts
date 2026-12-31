import { describe, expect, it } from 'vitest'
import { restsPageKeys } from './newWork'

const key = (key: string, over = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, ...over })

describe('the keys the box keeps from the page behind it', () => {
  it('a letter, a digit or a sign outside its text fields', () => {
    for (const k of ['n', 'S', '1', '/', '[', '?', 'ü']) expect(restsPageKeys(key(k), false), k).toBe(true)
  })
  it('nothing typed in a field, no chord, and no key that has a name', () => {
    expect(restsPageKeys(key('n'), true)).toBe(false)
    for (const chord of ['ctrlKey', 'metaKey', 'altKey']) expect(restsPageKeys(key('n', { [chord]: true }), false), chord).toBe(false)
    for (const k of ['Escape', 'Tab', 'Enter', 'ArrowDown', 'F2']) expect(restsPageKeys(key(k), false), k).toBe(false)
  })
})
