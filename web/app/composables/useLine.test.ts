import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'
// Imported with the file, not inside a test. Its auto-imports are globals read when it is called, stubbed below.
import { lineForTest, lineSeam, useLine, useLineRow } from './useLine'

// The line as the app keeps it (#1270): one store for the whole app, a word's five seconds on the timers (a fake clock here), the
// window's visibility read through its seam, and everything gone when the window's credentials change.

let changes: vue.Ref<number>
let hidden = false
const realSeam = { ...lineSeam }
let shown: Array<() => void> = []
const visibilityChanges = () => shown.forEach((f) => f())

beforeEach(() => {
  vi.useFakeTimers()
  changes = vue.ref(0)
  hidden = false
  shown = []
  lineSeam.hidden = () => hidden
  lineSeam.onVisibility = (f) => {
    shown.push(f)
    return () => (shown = shown.filter((g) => g !== f))
  }
  vi.stubGlobal('useWorkbenchToken', () => ({ changes }))
  lineForTest()
})
afterEach(() => {
  lineForTest()
  Object.assign(lineSeam, realSeam)
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('one store for the whole app', () => {
  it('what one caller says, every row draws', () => {
    useLine().add({ title: 'Not sent', description: 'why', color: 'warning' })
    expect(useLineRow().store.left?.title).toBe('Not sent')
  })
  it("a word leaves after its five seconds on the app's timer", () => {
    const line = useLine()
    const row = useLineRow()
    line.add({ title: 'Copied', color: 'success' })
    vi.advanceTimersByTime(4999)
    expect(row.store.word?.title).toBe('Copied')
    vi.advanceTimersByTime(1)
    expect(row.store.word).toBeNull()
  })
  it("a word's time does not run while the window is hidden (the seam), and runs on once it shows", () => {
    const line = useLine()
    const row = useLineRow()
    line.add({ title: 'Saved', color: 'success' })
    vi.advanceTimersByTime(2000)
    hidden = true
    visibilityChanges()
    vi.advanceTimersByTime(60_000)
    expect(row.store.word?.title).toBe('Saved')
    hidden = false
    visibilityChanges()
    vi.advanceTimersByTime(2999)
    expect(row.store.word?.title).toBe('Saved')
    vi.advanceTimersByTime(1)
    expect(row.store.word).toBeNull()
  })
})

describe('what was said to one person is never shown to the next', () => {
  it('the row, what waits, and Earlier, a held failure too, go at once when the credentials change', () => {
    const line = useLine()
    const row = useLineRow()
    line.add({ title: 'Already answered', description: 'by Sam', color: 'warning' })
    line.add({ title: 'Older', description: 'x', color: 'error' })
    line.add({ title: 'opened a link', description: 'https://example.com', actions: [{ label: 'Open', onClick: () => {} }] })
    line.add({ title: 'Copied', color: 'success' })
    row.open.value = 'page'
    changes.value++
    expect(row.store.left).toBeUndefined()
    expect(row.store.failures).toEqual([])
    expect(row.store.word).toBeNull()
    expect(row.store.earlier).toEqual([])
    expect(row.open.value).toBeNull()
  })
})

describe("a page's own button", () => {
  it('goes when the page that said it is left; the message goes behind Earlier without it', () => {
    const scope = vue.effectScope()
    const preview = vi.fn()
    scope.run(() => useLine().add({ title: 'Opened example.com', actions: [{ label: 'Preview in pane', onClick: preview, page: true }] }))
    const row = useLineRow()
    expect(row.store.left?.actions.map((a) => a.label)).toEqual(['Preview in pane'])
    scope.stop()
    expect(row.store.left).toBeUndefined()
    expect(row.store.earlier[0]!.actions).toEqual([])
  })
  it("a press runs the button's own call, and the message leaves the row", () => {
    const open = vi.fn()
    useLine().add({ title: 'billing-jobs opened a link', actions: [{ label: 'Open', onClick: open }] })
    const row = useLineRow()
    const left = row.store.left!
    row.press(left.key, left.actions[0]!)
    expect(open).toHaveBeenCalledOnce()
    expect(row.store.left).toBeUndefined()
  })
})
