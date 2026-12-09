import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'
// Imported with the file, not inside a test. Its auto-imports are globals read when it is called, stubbed below.
import { lineForTest, lineSeam, useLine, useLineRow } from './useLine'

// The line as the app keeps it (#1270): one store for the whole app, a word's five seconds on the timers (a fake clock here), the
// window's visibility read through its seam, and everything gone when the window's credentials change.

let changes: vue.Ref<number>
let token: vue.Ref<string>
let route: vue.ShallowRef<{ path: string; params: Record<string, string>; query: Record<string, string> }>
/** The window's token changes as the app changes it: the count first, then the value (useWorkbenchToken's send). */
function holds(value: string) {
  if (value !== token.value) changes.value++
  token.value = value
}
let hidden = false
const realSeam = { ...lineSeam }
let shown: Array<() => void> = []
const visibilityChanges = () => shown.forEach((f) => f())

beforeEach(() => {
  vi.useFakeTimers()
  changes = vue.ref(0)
  token = vue.ref('token-a')
  route = vue.shallowRef({ path: '/yard', params: {}, query: {} })
  hidden = false
  shown = []
  lineSeam.hidden = () => hidden
  lineSeam.onVisibility = (f) => {
    shown.push(f)
    return () => (shown = shown.filter((g) => g !== f))
  }
  vi.stubGlobal('useWorkbenchToken', () => ({ changes, token }))
  vi.stubGlobal('useRouter', () => ({ currentRoute: route }))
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
    holds('token-b')
    expect(row.store.left).toBeUndefined()
    expect(row.store.failures).toEqual([])
    expect(row.store.word).toBeNull()
    expect(row.store.earlier).toEqual([])
    expect(row.open.value).toBeNull()
  })
  it('a caller made before the window passed to another holder is said as a toast was: shown, never kept behind Earlier', () => {
    const before = useLine()
    const row = useLineRow()
    holds('token-b')
    // A reply to a request the holder before sent lands now: its failure shows and holds, and Earlier does not list it.
    before.add({ title: 'Install failed', description: 'the holder before asked for it', color: 'error' })
    expect(row.store.left?.title).toBe('Install failed')
    expect(row.store.earlier).toEqual([])
    row.dismiss(row.store.left!.key)
    expect(row.store.entries).toEqual([])
    // A message with a button and a word alike: on the row, and gone with it.
    before.add({ title: 'opened a link', actions: [{ label: 'Open', onClick: () => {} }] })
    expect(row.store.left?.title).toBe('opened a link')
    expect(row.store.earlier).toEqual([])
    before.add({ title: 'Saved', description: 'somewhere', color: 'success' })
    expect(row.store.left).toBeUndefined()
    expect(row.store.earlier).toEqual([])
    vi.advanceTimersByTime(5000)
    expect(row.store.entries).toEqual([])
    // A caller made after the handoff is the new holder's: kept as always.
    useLine().add({ title: 'Not sent', description: 'why', color: 'warning' })
    expect(row.store.earlier.map((e) => e.title)).toEqual(['Not sent'])
  })
  it("the first token a window ever holds, over none, is no handoff and empties nothing: what was said before it is the window's own", () => {
    token.value = ''
    const line = useLine()
    const row = useLineRow()
    // The desktop app's notice of its first run, up before the app hands the page its token.
    line.add({ title: 'Sessions are published to a switchyard', description: 'Settings names it.', color: 'info' })
    holds('token-a')
    expect(row.store.earlier.map((e) => e.title)).toEqual(['Sessions are published to a switchyard'])
    line.add({ title: 'Kept', description: 'x', color: 'warning' })
    expect(row.store.earlier.map((e) => e.title)).toEqual(['Sessions are published to a switchyard', 'Kept'])
    // Forgetting the token is a handoff, and the token set after it empties the line again: someone held the window.
    holds('')
    expect(row.store.earlier).toEqual([])
    line.add({ title: 'Late', description: 'y', color: 'warning' })
    expect(row.store.left?.title).toBe('Late')
    expect(row.store.earlier).toEqual([])
    holds('token-b')
    expect(row.store.left).toBeUndefined()
    expect(row.store.entries).toEqual([])
  })
  it("a share link's page is a holder of its own: entering it, changing it or leaving it empties the line and is a handoff", () => {
    const line = useLine()
    const row = useLineRow()
    line.add({ title: 'Already answered', description: 'by Sam', color: 'warning' })
    route.value = { path: '/join/link-one', params: { token: 'link-one' }, query: {} }
    expect(row.store.left).toBeUndefined()
    expect(row.store.earlier).toEqual([])
    const guest = useLine()
    guest.add({ title: 'Copy failed', description: 'Select the text and copy it by hand.', color: 'error' })
    expect(row.store.earlier.map((e) => e.title)).toEqual(['Copy failed'])
    route.value = { path: '/join/link-two', params: { token: 'link-two' }, query: {} }
    expect(row.store.earlier).toEqual([])
    guest.add({ title: 'Late', description: 'from the link before', color: 'error' })
    expect(row.store.left?.title).toBe('Late')
    expect(row.store.earlier).toEqual([])
    row.dismiss(row.store.left!.key)
    // The same link on another server is another page with its own session (the page keys itself so): a handoff too.
    const onTwo = useLine()
    onTwo.add({ title: 'Copy failed', description: 'by hand', color: 'error' })
    route.value = { path: '/join/link-two', params: { token: 'link-two' }, query: { server: 'https://example.com' } }
    expect(row.store.earlier).toEqual([])
    onTwo.add({ title: 'Late', description: 'from the server before', color: 'error' })
    expect(row.store.earlier).toEqual([])
    row.dismiss(row.store.left!.key)
    // Another query of the same page is not one.
    const stays = useLine()
    stays.add({ title: 'Kept', description: 'x', color: 'warning' })
    route.value = { path: '/join/link-two', params: { token: 'link-two' }, query: { server: 'https://example.com', view: 'files' } }
    expect(row.store.earlier.map((e) => e.title)).toEqual(['Kept'])
    route.value = { path: '/yard', params: {}, query: {} }
    expect(row.store.earlier).toEqual([])
    // Another page of the workbench is no handoff.
    const back = useLine()
    route.value = { path: '/crews', params: {}, query: {} }
    back.add({ title: 'Not sent', description: 'why', color: 'warning' })
    expect(row.store.earlier.map((e) => e.title)).toEqual(['Not sent'])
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
  it('a page that is gone says what it still has to say without the buttons that act on it', () => {
    const scope = vue.effectScope()
    const line = scope.run(() => useLine())!
    scope.stop()
    const preview = vi.fn()
    const open = vi.fn()
    line.add({ title: 'Opened example.com', actions: [{ label: 'Open in new tab', onClick: open }, { label: 'Preview in pane', onClick: preview, page: true }] })
    const row = useLineRow()
    expect(row.store.left?.actions.map((a) => a.label)).toEqual(['Open in new tab'])
    // With its one button its page's own, it is a word.
    line.add({ title: 'Opened example.org', actions: [{ label: 'Preview in pane', onClick: preview, page: true }] })
    expect(row.store.word?.title).toBe('Opened example.org')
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
