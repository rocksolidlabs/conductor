import type { Page } from '@playwright/test'
import { expect, test, type Session } from './fixtures'

// Issue 1228: what the terminal view writes beside a session's bytes lands where the stream has it, in xterm.js's own write queue
// (utils/terminalStream.ts). Through the frame seam (utils/transport/frameSeam.ts) the page's terminal transport holds every frame
// the server sends, and the test hands over frames of its own in one task, so that xterm.js has parsed none of them when the next
// one lands, as a busy page meets them. The page's terminal is then compared, its buffers whole, with a reference xterm.js of the
// app's own build fed the same frames in order, each write parsed before the next step.

/** The seam, put in place before the app loads: every frame held, each transport's hand and each terminal kept for the test. */
function seamScript(): void {
  const w = window as unknown as Record<string, unknown>
  const order = { hands: [] as Array<(frames: Uint8Array[]) => void>, terms: [] as unknown[], sockets: [] as WebSocket[] }
  w.__order = order
  w.__conductorFrameSeam = {
    take(_frame: Uint8Array, hand: (frames: Uint8Array[]) => void) {
      if (!order.hands.includes(hand)) order.hands.push(hand)
      return true
    },
    terminal(term: unknown) {
      order.terms.push(term)
    },
  }
  // Every WebSocket the page opens is kept, so that the test can end the terminal's.
  const Native = window.WebSocket
  window.WebSocket = class extends Native {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols)
      order.sockets.push(this)
    }
  } as typeof Native
}

/** A frame as the test hands it: control JSON, or bytes of a type. */
type Wire = { control: Record<string, unknown> } | { scrollback: string } | { output: string }

/** A step of the reference: a begin at a size (a fresh terminal of it), bytes, a resize. */
type Ref = { begin: [number, number] } | { write: string } | { resize: [number, number] }

const welcomeOf = (o: Record<string, unknown>) => ({ t: 'welcome', proto: 1, sessionId: 'order', role: 'view', status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: false, ...o })

/** Hands the frames to the n-th transport's hand, all in one task. Strings are bytes as latin1 (each char one byte). */
async function hand(page: Page, n: number, frames: Wire[]): Promise<void> {
  await page.evaluate(
    ({ n, frames }) => {
      const order = (window as unknown as { __order: { hands: Array<(f: Uint8Array[]) => void> } }).__order
      const bytes = (type: number, s: string) => Uint8Array.from([type, ...Array.from(s, (c) => c.charCodeAt(0))])
      const enc = (f: Wire) =>
        'control' in f
          ? Uint8Array.from([0x03, ...new TextEncoder().encode(JSON.stringify(f.control))])
          : 'scrollback' in f
            ? bytes(0x04, f.scrollback)
            : bytes(0x01, f.output)
      order.hands[n]!(frames.map(enc))
    },
    { n, frames },
  )
}

/**
 * Waits until the page's terminal has parsed everything written to it so far (an empty write's callback: xterm.js parses in
 * order) and two frames have passed for a fit's own check, then dumps it, and a reference fed `ref` and resized to the page's
 * size at the end (`atItsOwnSize`: left at the size `ref` gave it, where the page's own size is what is judged).
 */
async function judge(page: Page, ref: Ref[], atItsOwnSize = false): Promise<{ page: unknown; reference: unknown }> {
  return page.evaluate(async ({ ref, atItsOwnSize }) => {
    type Line = { isWrapped: boolean; translateToString(trim: boolean): string }
    type Buf = { type: string; length: number; baseY: number; cursorX: number; cursorY: number; getLine(i: number): Line | undefined }
    type Term = {
      cols: number
      rows: number
      options: { scrollback?: number }
      modes: Record<string, unknown>
      buffer: { active: Buf; normal: Buf; alternate: Buf }
      write(d: Uint8Array, cb?: () => void): void
      resize(c: number, r: number): void
      dispose(): void
    }
    const order = (window as unknown as { __order: { terms: Term[] } }).__order
    const t = order.terms[order.terms.length - 1]!
    const parsed = (term: Term) => new Promise<void>((r) => term.write(new Uint8Array(0), r))
    await parsed(t)
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))
    await parsed(t)
    const buf = (b: Buf) => {
      const lines: string[] = []
      for (let i = 0; i < b.length; i++) {
        const l = b.getLine(i)!
        lines.push(`${l.isWrapped ? 'W' : ' '}|${l.translateToString(true)}`)
      }
      // Trailing empty lines are the terminal's room, not what was drawn.
      while (lines.length && lines[lines.length - 1] === ' |') lines.pop()
      return { baseY: b.baseY, x: b.cursorX, y: b.cursorY, lines }
    }
    const dump = (term: Term) => ({ cols: term.cols, rows: term.rows, active: term.buffer.active.type, normal: buf(term.buffer.normal), alternate: buf(term.buffer.alternate), modes: term.modes })
    if (!ref.length) return { page: dump(t), reference: null }
    const T = t.constructor as new (o: object) => Term
    let r: Term | null = null
    for (const step of ref) {
      if ('begin' in step) {
        r?.dispose()
        r = new T({ cols: step.begin[0], rows: step.begin[1], scrollback: t.options.scrollback, allowProposedApi: true })
      } else if ('write' in step) await new Promise<void>((done) => r!.write(Uint8Array.from(step.write, (c) => c.charCodeAt(0)), done))
      else r!.resize(step.resize[0], step.resize[1])
    }
    if (!atItsOwnSize && (r!.cols !== t.cols || r!.rows !== t.rows)) r!.resize(t.cols, t.rows)
    const out = { page: dump(t), reference: dump(r!) }
    r!.dispose()
    return out
  }, { ref, atItsOwnSize })
}

/** Opens a session's page with the seam in place, once its terminal is made and the server's first frame is held. */
async function open(page: Page, s: Session): Promise<void> {
  await page.addInitScript(seamScript)
  await page.goto(`/sessions/${s.id}`)
  await expect(page.locator('.terminal-host')).toBeVisible({ timeout: 30_000 })
  await expect
    .poll(() => page.evaluate(() => (window as unknown as { __order: { hands: unknown[]; terms: unknown[] } }).__order).then((o) => `${o.terms.length} ${o.hands.length}`), {
      timeout: 30_000,
      message: "the page's terminal is made and the server's first frame held",
    })
    .toBe('1 1')
}

let session: Session | undefined
test.beforeEach(async ({ api }) => {
  session = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'terminal order' })
})
test.afterEach(async ({ api }) => {
  if (session) await api.stopSession(session.id)
  session = undefined
})

test('a resize in the middle of a replay applies once the replay before it is drawn', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await open(page, session!)
  // A state written for 160 columns: text placed past the 90th column, then the session made 90 wide.
  const state = 'top line\r\n\x1b[3;140Hmark\x1b[5;1Hafter'
  await hand(page, 0, [
    { control: welcomeOf({ cols: 160, rows: 12, replay: 'state' }) },
    { scrollback: state },
    { control: { t: 'resize', cols: 90, rows: 12 } },
    { control: { t: 'ready' } },
    { output: ' live' },
  ])
  const got = await judge(page, [{ begin: [160, 12] }, { write: state }, { resize: [90, 12] }, { write: ' live' }])
  expect(got.page).toEqual(got.reference)
})

test('a fit during a replay waits for its ready, and is made then', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await open(page, session!)
  // This window sizes the session; the state is written for 60 × 15, smaller than its pane: thirty lines, the first fifteen
  // scrolled into the history, then the top row of the screen written over.
  let state = ''
  for (let i = 1; i <= 30; i++) state += `line ${i}\r\n`
  state += '\x1b[HTOP'
  await hand(page, 0, [{ control: welcomeOf({ role: 'control', subscriberId: 'sub-order', sizer: true, sizedBy: 'sub-order', cols: 60, rows: 15, replay: 'state' }) }, { scrollback: state }, { control: { t: 'ready' } }])
  const got = await judge(page, [{ begin: [60, 15] }, { write: state }])
  // The window's fit was made, at the ready: the terminal fills its pane.
  expect((got.page as { cols: number }).cols).toBeGreaterThan(60)
  expect(got.page).toEqual(got.reference)
})

test('a move to the chat and back begins the terminal at the size the session has then, after the resizes before it', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await open(page, session!)
  // A window that only watches: its own fit never sizes the session.
  await hand(page, 0, [{ control: welcomeOf({ cols: 80, rows: 24, replay: 'state' }) }, { scrollback: 'first screen\r\n' }, { control: { t: 'ready' } }])
  await judge(page, [])
  // In one task, none of it parsed yet: the session made 120 x 30, a move to the chat and back, then output at column 110.
  const out = '\x1b[1;110HX'
  await hand(page, 0, [{ control: { t: 'resize', cols: 120, rows: 30 } }, { control: { t: 'way', way: 'protocol' } }, { control: { t: 'way', way: 'terminal' } }, { output: out }])
  const got = await judge(page, [{ begin: [120, 30] }, { write: out }], true)
  // The size the session says, outright: the moves began the terminal at it.
  expect(got.page).toMatchObject({ cols: 120, rows: 30 })
  expect(got.page).toEqual(got.reference)
})

for (const pending of [
  { name: 'inside an OSC', bytes: 'tail\x1b]0;half a ti' },
  { name: 'inside a UTF-8 character', bytes: 'tail\xe6\x97' },
]) {
  test(`a reconnect with writes pending, ending ${pending.name}, begins the terminal after them`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await open(page, session!)
    await hand(page, 0, [{ control: welcomeOf({ cols: 40, rows: 10, replay: 'state' }) }, { scrollback: 'first screen\r\n' }, { control: { t: 'ready' } }])
    await judge(page, [])
    // The connection ends; the person presses Reconnect while the old connection's last bytes are still unparsed: handed over by
    // the press itself, before the view's own handler runs.
    await page.evaluate((id) => {
      const order = (window as unknown as { __order: { sockets: WebSocket[] } }).__order
      for (const ws of order.sockets) if (ws.url.includes(`/ws/sessions/${id}`) && ws.readyState === WebSocket.OPEN) ws.close()
    }, session!.id)
    const again = page.getByRole('button', { name: 'Reconnect', exact: true })
    await expect(again).toBeVisible({ timeout: 15_000 })
    await again.evaluate((button, bytes) => {
      const order = (window as unknown as { __order: { hands: Array<(f: Uint8Array[]) => void> } }).__order
      button.addEventListener('click', () => order.hands[0]!([Uint8Array.from([0x01, ...Array.from(bytes, (c) => c.charCodeAt(0))])]), { capture: true, once: true })
    }, pending.bytes)
    await again.click()
    await expect
      .poll(() => page.evaluate(() => (window as unknown as { __order: { hands: unknown[] } }).__order.hands.length), { timeout: 30_000, message: "the new connection's first frame held" })
      .toBe(2)
    const state = 'new first line\r\nsecond line'
    await hand(page, 1, [{ control: welcomeOf({ cols: 40, rows: 10, replay: 'state' }) }, { scrollback: state }, { control: { t: 'ready' } }])
    const got = await judge(page, [{ begin: [40, 10] }, { write: state }])
    expect(got.page).toEqual(got.reference)
  })
}
