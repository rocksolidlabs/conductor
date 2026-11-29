import { describe, expect, it } from 'vitest'
import { overlayShown } from './useOverlaid'

/** A page holding these elements, as the rule asks it for them. */
const page = (...els: object[]) => ({ querySelectorAll: () => els }) as unknown as ParentNode
const shown = { checkVisibility: () => true }
const hidden = { checkVisibility: () => false }

describe('overlayShown', () => {
  it('is false in a page with no dialog, menu or list', () => {
    expect(overlayShown(page())).toBe(false)
  })

  it('is true for one that is shown', () => {
    expect(overlayShown(page(shown))).toBe(true)
  })

  it('is false for one kept in the page hidden, as an editor keeps its closed list of suggestions', () => {
    expect(overlayShown(page(hidden))).toBe(false)
    expect(overlayShown(page(hidden, hidden))).toBe(false)
  })

  it('is true when one of several is shown', () => {
    expect(overlayShown(page(hidden, shown))).toBe(true)
  })

  it('counts one in the page where the browser cannot say whether it is shown', () => {
    expect(overlayShown(page({}))).toBe(true)
  })

  it('asks the element itself, each time', () => {
    const el = {
      visible: false,
      checkVisibility() {
        return this.visible
      },
    }
    expect(overlayShown(page(el))).toBe(false)
    el.visible = true
    expect(overlayShown(page(el))).toBe(true)
  })
})
