import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { onWidthChange } from './widthChange'

// The box's field takes its height again when its width changes (#1251): the trigger, with a ResizeObserver the test drives, and
// the composer's use of it. What a page shows is chat-box.spec.ts's.

/** A ResizeObserver the test drives: `size` hands every observer of the element its new box. */
function fakeObserver() {
  const live: { cb: ResizeObserverCallback; els: Element[]; on: boolean }[] = []
  class Fake {
    private me: { cb: ResizeObserverCallback; els: Element[]; on: boolean }
    constructor(cb: ResizeObserverCallback) {
      this.me = { cb, els: [], on: true }
      live.push(this.me)
    }
    observe(el: Element) {
      this.me.els.push(el)
    }
    unobserve() {}
    disconnect() {
      this.me.on = false
    }
  }
  const size = (el: Element, width: number, height: number) => {
    for (const o of live) if (o.on && o.els.includes(el)) o.cb([{ target: el, contentRect: { width, height } } as unknown as ResizeObserverEntry], o as unknown as ResizeObserver)
  }
  return { Observer: Fake as unknown as typeof ResizeObserver, size }
}

describe("the box's field and its width", () => {
  it('takesItsHeightAgainWhenItsWidthChanges: once for its first size, again for each new width, never for its height alone, and not after it stops', () => {
    const { Observer, size } = fakeObserver()
    const el = {} as Element
    let calls = 0
    const stop = onWidthChange(el, () => calls++, Observer)
    size(el, 320, 24)
    expect(calls).toBe(1)
    // The rows it sets change its height alone: nothing more.
    size(el, 320, 44)
    expect(calls).toBe(1)
    // Its buttons moved beside it at a turn's end: narrower, so it is measured again.
    size(el, 222, 44)
    expect(calls).toBe(2)
    size(el, 320, 44)
    expect(calls).toBe(3)
    stop()
    size(el, 200, 44)
    expect(calls).toBe(3)
  })

  it('watchesNothingWithoutAnObserver', () => {
    let calls = 0
    const stop = onWidthChange({} as Element, () => calls++, undefined)
    stop()
    expect(calls).toBe(0)
  })

  it("isWatchedOnTheAgentsField: the composer resizes the field it draws through Nuxt UI's own autoResize, on each change of its width", () => {
    const src = readFileSync(new URL('../components/ChatComposer.vue', import.meta.url), 'utf8')
    expect(src).toContain("import { onWidthChange } from '~/utils/widthChange'")
    expect(src).toMatch(/watch\(\s*\(\) => \(props\.agent \? input\.value\?\.textareaRef : undefined\),\s*\(el, _was, onCleanup\) => \{\s*if \(el\) onCleanup\(onWidthChange\(el, \(\) => input\.value\?\.autoResize\?\.\(\)\)\)/)
  })
})
