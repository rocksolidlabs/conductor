import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, LONG_MS, openSession, STEP_MS } from './chat-fixtures'
import type { OwnServer } from './own-server'

// A window sends a session whose move between ways is under way no size and no keys, by any door (docs/protocol.md, the `way`
// message's `moving`), and sizes its terminal again once the move is over. The move to Chat is held at the stub's gate
// ($HOME/.stub-sessions/initialize.hold), the session already in its chat's way; the chat's start then fails (claude-bad answers its
// initialize without the list it must hold), and the move goes back to the terminal. During the hold the window is typed a key,
// Shift+Enter and Ctrl+Enter (the newline chords, which go around xterm's own keys), and pasted into, and its connection is made
// again (closed through a seam the spec adds to the page, then Reconnect): none of it sends the session a key or a size, and the
// session refuses nothing of the window's. After the move the window's terminal sizes the session: every size it sends is its one
// size, which the session takes (the window made again without the size sends it as the move ends, and again at the same size as it
// then leaves its scaled view, which the session takes as no change).
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('move-guard')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const MOVING = 'Moving to Chat…'
const REFUSED = 'The session is moving; try again in a moment.'

test('a window sends a moving session no size and no keys, by any door, and sizes its terminal once the move is over', async ({ browser }) => {
  const { s } = await launch(own.api, sessions, 'e2e move guard', 'claude-bad')
  const page = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
  // The seam: every WebSocket the page opens is kept, so that the spec can drop the session's.
  await page.addInitScript(() => {
    const Native = window.WebSocket
    const kept: Array<InstanceType<typeof Native>> = []
    ;(window as unknown as { __sockets: typeof kept }).__sockets = kept
    window.WebSocket = class extends Native {
      constructor(url: string | URL, protocols?: string | string[]) {
        super(url, protocols)
        kept.push(this)
      }
    } as typeof Native
  })
  // What the window sends the session, named by the step it was sent in: every INPUT frame (0x02) and every resize (a CONTROL frame,
  // 0x03, `t: resize`); and every refusal the session sends it of a size or keys.
  let step = 'before'
  const sent: Array<{ step: string; what: string }> = []
  const refused: string[] = []
  // The session's resizes this window was told, by step.
  const resized: Array<{ step: string; size: string }> = []
  let sockets = 0
  page.on('websocket', (ws) => {
    if (!ws.url().includes(`/ws/sessions/${s.id}`)) return
    sockets++
    ws.on('framesent', (f) => {
      if (typeof f.payload === 'string') return
      if (f.payload[0] === 0x02) sent.push({ step, what: `input ${JSON.stringify(f.payload.subarray(1).toString('latin1'))}` })
      if (f.payload[0] !== 0x03) return
      const m = JSON.parse(f.payload.subarray(1).toString('utf8')) as { t: string; cols?: number; rows?: number }
      if (m.t === 'resize') sent.push({ step, what: `resize ${m.cols}x${m.rows}` })
    })
    ws.on('framereceived', (f) => {
      if (typeof f.payload !== 'string' && f.payload[0] === 0x03) {
        const m = JSON.parse(f.payload.subarray(1).toString('utf8')) as { t: string; cols?: number; rows?: number }
        if (m.t === 'resize') resized.push({ step, size: `${m.cols}x${m.rows}` })
      }
      const text = typeof f.payload === 'string' ? f.payload : Buffer.from(f.payload).toString('latin1')
      if (text.includes('"t":"error"') && (text.includes('"code":"not_terminal"') || text.includes('"code":"moving"'))) refused.push(text)
    })
  })
  const hold = join(own.home, '.stub-sessions', 'initialize.hold')
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    budget(6 * STEP_MS + 4 * LONG_MS)
    mkdirSync(join(own.home, '.stub-sessions'), { recursive: true })
    writeFileSync(hold, '')
    const r = await own.api.call('POST', `/api/sessions/${s.id}/way`, { to: 'protocol' })
    expect(r.status).toBe(200)
    // The window knows the move is under way: from here it sends nothing.
    await expect(page.locator('[data-way-line]')).toHaveText(MOVING, { timeout: STEP_MS })
    // A second press while the move runs is refused in the words of a refusal; the line still says where the session goes.
    const second = await own.api.call<{ error?: { code: string; message: string } }>('POST', `/api/sessions/${s.id}/way`, { to: 'protocol' })
    expect([second.status, second.body.error]).toEqual([409, { code: 'moving', message: REFUSED }])
    await expect(page.locator('[data-way-line]')).toHaveText(MOVING)
    step = 'hold'
    await expect.poll(async () => (await own.api.session(s.id)).way ?? 'terminal', { timeout: LONG_MS }).toBe('protocol')

    // Typed keys, the newline chords and a paste, into the terminal.
    const screen = page.locator('.terminal-host .xterm-screen').first()
    await screen.click()
    await page.keyboard.type('x')
    await page.keyboard.press('Shift+Enter')
    await page.keyboard.press('Control+Enter')
    await page.locator('.terminal-host textarea').first().evaluate((el) => {
      const data = new DataTransfer()
      data.setData('text/plain', 'pasted')
      el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }))
    })

    // The connection made again: its welcome says the move under way, and the line the way it goes, though the welcome says the chat's
    // way already.
    const before = sockets
    await page.evaluate((id) => {
      const kept = (window as unknown as { __sockets: Array<{ url: string; close: () => void }> }).__sockets
      kept.filter((w) => w.url.includes(`/ws/sessions/${id}`)).at(-1)?.close()
    }, s.id)
    const again = page.getByRole('button', { name: 'Reconnect', exact: true })
    await expect(again).toBeVisible({ timeout: LONG_MS })
    await again.click()
    await expect.poll(() => sockets, { timeout: LONG_MS }).toBeGreaterThan(before)
    await expect(view).toHaveAttribute('data-welcomed', 'true', { timeout: LONG_MS })
    await expect(page.locator('[data-way-line]')).toHaveText(MOVING, { timeout: STEP_MS })
    // The page's own work after the welcome (its connect's size) has run: two frames drawn after it.
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
    expect(sent.filter((x) => x.step === 'hold')).toEqual([])
    expect(refused).toEqual([])

    // The chat's start fails at the gate's opening, and the move goes back to the terminal: the window sizes it once.
    step = 'after'
    rmSync(hold, { force: true })
    await expect.poll(async () => (await own.api.session(s.id)).way ?? 'terminal', { timeout: LONG_MS }).toBe('terminal')
    await expect(view).toHaveAttribute('data-session-way', 'terminal', { timeout: LONG_MS })
    await expect.poll(() => resized.filter((x) => x.step === 'after').length, { timeout: STEP_MS }).toBeGreaterThan(0)
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
    const after = sent.filter((x) => x.step === 'after')
    const told = resized.filter((x) => x.step === 'after')
    expect(after.length).toBeGreaterThan(0)
    expect(new Set(after.map((x) => x.what))).toEqual(new Set([`resize ${told[0]!.size}`]))
    await expect.poll(async () => { const now = await own.api.session(s.id); return `${now.cols}x${now.rows}` }, { timeout: STEP_MS }).toBe(told[0]!.size)
    expect(sent.filter((x) => x.step === 'hold')).toEqual([])
    expect(refused).toEqual([])
    await expect(page.locator('[data-terminal-notice]')).toHaveCount(0)
  } finally {
    rmSync(hold, { force: true })
    await page.context().close()
  }
})
