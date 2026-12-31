import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, shallowRef, type EffectScope } from 'vue'
import { RELEASE_MS, usePressInRest } from './usePressInRest'

describe('usePressInRest', () => {
  let scope: EffectScope
  let page: EventTarget
  const resting = shallowRef(false)
  let inRest: () => boolean
  beforeEach(() => {
    page = new EventTarget()
    vi.stubGlobal('document', page)
    resting.value = true
    scope = effectScope()
    scope.run(() => (inRest = usePressInRest(() => resting.value)))
  })
  afterEach(() => {
    scope.stop()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })
  const pointer = (type: string) => page.dispatchEvent(new Event(type))
  const key = (type: string, k: string, repeat = false) => page.dispatchEvent(Object.assign(new Event(type), { key: k, repeat }))

  it('says so of a press begun in the rest and let go after it, by pointer or key, and not of the next', () => {
    pointer('pointerdown')
    resting.value = false
    pointer('pointerup')
    expect(inRest(), 'its click comes after it is let go').toBe(true)
    pointer('pointerdown')
    pointer('pointerup')
    expect(inRest()).toBe(false)
    for (const k of ['Enter', ' ']) {
      resting.value = true
      key('keydown', k)
      resting.value = false
      key('keydown', k, true)
      key('keyup', k)
      expect(inRest(), `a held "${k}"`).toBe(true)
      key('keydown', k)
      expect(inRest(), `the next "${k}"`).toBe(false)
      key('keyup', k)
    }
  })

  it('says so of a press down as a rest begins, whose board changed under it', () => {
    resting.value = false
    pointer('pointerdown')
    expect(inRest()).toBe(false)
    resting.value = true
    resting.value = false
    pointer('pointerup')
    expect(inRest()).toBe(true)
  })

  it('leaves a press that ended before the rest, and a click with no press of its own', () => {
    resting.value = false
    expect(inRest()).toBe(false)
    for (const end of ['pointerup', 'pointercancel']) {
      pointer('pointerdown')
      pointer(end)
      resting.value = true
      resting.value = false
      expect(inRest(), end).toBe(false)
    }
  })

  it('drops nothing later: a click with no press of its own, once the press is let go or its click has come', () => {
    vi.useFakeTimers()
    for (const comes of [true, false]) {
      resting.value = true
      pointer('pointerdown')
      pointer('pointerup')
      if (comes) pointer('click')
      expect(inRest(), 'the click itself, and the submit it makes').toBe(true)
      resting.value = false
      vi.advanceTimersByTime(comes ? 0 : RELEASE_MS)
      expect(inRest(), comes ? 'its click came' : 'no click came').toBe(false)
    }
  })

  it('keeps the mark of a press that began before the click of the one before it', () => {
    vi.useFakeTimers()
    pointer('pointerdown')
    pointer('pointerup')
    pointer('pointerdown')
    pointer('click')
    vi.advanceTimersByTime(2 * RELEASE_MS)
    resting.value = false
    expect(inRest()).toBe(true)
  })

  it('is not cleared by a key that presses nothing', () => {
    pointer('pointerdown')
    resting.value = false
    key('keydown', 'Shift')
    expect(inRest()).toBe(true)
  })

  it('reads no press once its board is gone', () => {
    scope.stop()
    pointer('pointerdown')
    expect(inRest()).toBe(false)
  })
})
