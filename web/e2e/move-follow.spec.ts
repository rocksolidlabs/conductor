import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import type { BrowserContext, Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, LONG_MS, openSession, STEP_MS } from './chat-fixtures'
import type { OwnServer } from './own-server'

// Two windows on one session through a move to Chat and back (docs/protocol.md, Moving between ways; round 14's sizer). The owner's
// window (A, 2000 x 810) holds the session's size; a control link's window (B, 1280 x 800) follows it, the session's grid scaled.
// The move to Chat is held at the stub's gate ($HOME/.stub-sessions/initialize.hold), the session in its chat's way, then let go;
// a move back to the terminal begins every window's terminal again, A's pane as it was, so A's fit asks nothing new. A window that
// follows asks no size of its own as the move ends: its terminal keeps the session's grid and its scaled view, so a line the program
// prints at A's full width is drawn in B on one row. B made again (its connection closed and Reconnect) still holds the session's grid. Then B takes the size
// with its own control (Fit to my window), and A follows it in turn.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('move-follow')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const MOVING = 'Moving to Chat…'
const MOVING_BACK = 'Moving to the terminal…'

/** Before any page loads: the frame seam hands the test each terminal view's terminal (utils/transport/frameSeam.ts), frames pass. */
function seam(): void {
  const terms: unknown[] = []
  const w = window as unknown as Record<string, unknown>
  w.__terms = terms
  w.__conductorFrameSeam = { terminal: (t: unknown) => terms.push(t) }
}

/** The session view's terminal as the page holds it: its grid, and whether `text` is drawn, and drawn on one row. */
async function drawn(p: Page, text: string): Promise<{ grid: string; seen: boolean; oneRow: boolean }> {
  return p.evaluate((text) => {
    type Term = { element?: HTMLElement; cols: number; rows: number; buffer: { active: { length: number; getLine(i: number): { translateToString(trim?: boolean): string } | undefined } } }
    const terms = (window as unknown as { __terms: Term[] }).__terms
    const t = terms.filter((x) => x.element?.isConnected && x.element.closest('[data-session-way]')).at(-1)
    if (!t) return { grid: 'none', seen: false, oneRow: false }
    const lines: string[] = []
    for (let i = 0; i < t.buffer.active.length; i++) lines.push(t.buffer.active.getLine(i)?.translateToString(true) ?? '')
    return { grid: `${t.cols}x${t.rows}`, seen: lines.join('').includes(text), oneRow: lines.some((l) => l.includes(text)) }
  }, text)
}

async function sessionGrid(id: string): Promise<string> {
  const s = await own.api.session(id)
  return `${s.cols}x${s.rows}`
}

/** A host's drawn grid, as its data-cols and data-rows say. */
async function hostGrid(p: Page): Promise<string> {
  return p.locator('.terminal-host').first().evaluate((h) => `${h.dataset.cols}x${h.dataset.rows}`)
}

/** A line of `cols` less 12 characters typed into the page's terminal, and entered: one row wherever the grid is `cols` wide. */
async function wideLine(p: Page, cols: number, mark: string): Promise<string> {
  const text = `${mark}${'w'.repeat(cols - 12 - mark.length)}`
  await p.locator('.terminal-host .xterm-screen').first().click()
  await p.keyboard.type(text)
  await p.keyboard.press('Enter')
  return text
}

test('a window that follows the session size keeps its grid and its scaled view through a move to Chat and back, and can take the size after', async ({ browser }) => {
  budget(10 * STEP_MS + 6 * LONG_MS)
  const { s } = await launch(own.api, sessions, 'e2e move follow', 'claude-proto')
  const a = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
  await a.addInitScript(seam)
  let bCtx: BrowserContext | undefined
  const hold = join(own.home, '.stub-sessions', 'initialize.hold')
  try {
    await openSession(a, s.id)
    // A sizes the session: its drawn grid is the session's, read twice a second apart (a refit the bundled font brings comes first).
    await a.evaluate(() => document.fonts.ready.then(() => undefined))
    let seen = ''
    await expect
      .poll(async () => {
        const now = `${await sessionGrid(s.id)} ${await hostGrid(a)}`
        const held = now === seen && now.split(' ')[0] === now.split(' ')[1]
        seen = now
        return held
      }, { timeout: STEP_MS, intervals: [1000], message: "A's window sizes the session" })
      .toBe(true)
    await firstTurn(a, own.api, s.id)
    const big = await sessionGrid(s.id)
    const bigCols = Number(big.split('x')[0])

    // B: a control link's window, smaller, following A's size scaled, with Fit to my window.
    const { token } = await own.api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'control' })
    bCtx = await browser.newContext({ baseURL: own.started.baseURL, viewport: { width: 1280, height: 800 } })
    await bCtx.addInitScript(() => localStorage.setItem('conductor.displayName', 'Priya'))
    await bCtx.addInitScript(seam)
    await bCtx.addInitScript(() => {
      // Every WebSocket the page opens is kept, so that the spec can drop the session's.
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
    const b = await bCtx.newPage()
    await b.goto(`/join/${token}`)
    await b.getByRole('button', { name: 'Join session' }).click()
    const chip = b.locator('[data-terminal-sizer]')
    await expect(chip).toBeVisible({ timeout: LONG_MS })
    await expect(b.locator('.terminal-host.terminal-scale')).toHaveCount(1)
    await expect.poll(() => hostGrid(b), { timeout: STEP_MS }).toBe(big)

    // The move to Chat, held at the gate and then let go; then the move back to the terminal.
    const view = a.locator('[data-session-way]').first()
    mkdirSync(join(own.home, '.stub-sessions'), { recursive: true })
    writeFileSync(hold, '')
    const r = await own.api.call('POST', `/api/sessions/${s.id}/way`, { to: 'protocol' })
    expect(r.status).toBe(200)
    await expect(a.locator('[data-way-line]')).toHaveText(MOVING, { timeout: STEP_MS })
    await expect.poll(async () => (await own.api.session(s.id)).way ?? 'terminal', { timeout: LONG_MS }).toBe('protocol')
    rmSync(hold, { force: true })
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(a.locator('[data-way-line]', { hasText: MOVING })).toHaveCount(0, { timeout: LONG_MS })
    const back = await own.api.call('POST', `/api/sessions/${s.id}/way`, { to: 'terminal' })
    expect(back.status).toBe(200)
    await expect.poll(async () => (await own.api.session(s.id)).way ?? 'terminal', { timeout: LONG_MS }).toBe('terminal')
    await expect(view).toHaveAttribute('data-session-way', 'terminal', { timeout: LONG_MS })
    await expect(a.locator('[data-way-line]', { hasText: MOVING_BACK })).toHaveCount(0, { timeout: STEP_MS })
    // A's fit unchanged: its pane is as it was, and the session keeps A's size, read twice a second apart.
    seen = ''
    await expect
      .poll(async () => {
        const now = `${await sessionGrid(s.id)} ${await hostGrid(a)}`
        const held = now === seen
        seen = now
        return held
      }, { timeout: STEP_MS, intervals: [1000], message: "A's window keeps the session's size" })
      .toBe(true)
    expect(seen).toBe(`${big} ${big}`)

    // A prints a line at its full width after the move: B, which has read every frame before it (the move's way messages among them),
    // draws it on one row, its grid the session's, scaled as before.
    const first = await wideLine(a, bigCols, 'after-move-')
    await expect.poll(async () => (await drawn(b, first)).seen, { timeout: STEP_MS, message: 'B drew the line A printed' }).toBe(true)
    expect(await drawn(b, first)).toEqual({ grid: big, seen: true, oneRow: true })
    expect(await hostGrid(b)).toBe(big)
    await expect(b.locator('.terminal-host.terminal-scale')).toHaveCount(1)
    await expect(chip).toBeVisible()
    expect(await sessionGrid(s.id)).toBe(big)

    // B made again: its connection closed, then Reconnect. Its welcome begins its terminal at the session's grid, scaled.
    await b.evaluate((id) => {
      const kept = (window as unknown as { __sockets: Array<{ url: string; close: () => void }> }).__sockets
      kept.filter((w) => w.url.includes(`/ws/sessions/${id}`)).at(-1)?.close()
    }, s.id)
    const again = b.getByRole('button', { name: 'Reconnect', exact: true })
    await expect(again).toBeVisible({ timeout: LONG_MS })
    await again.click()
    await expect(chip).toBeVisible({ timeout: LONG_MS })
    const second = await wideLine(a, bigCols, 'after-reconnect-')
    await expect.poll(async () => (await drawn(b, second)).seen, { timeout: STEP_MS, message: 'B drew the line A printed' }).toBe(true)
    expect(await drawn(b, second)).toEqual({ grid: big, seen: true, oneRow: true })
    await expect(b.locator('.terminal-host.terminal-scale')).toHaveCount(1)
    expect(await sessionGrid(s.id)).toBe(big)

    // B takes the size with its own control: the session is B's size, and A follows it, scaled, with Fit to my window.
    await chip.locator('[data-fit-mine]').click()
    await expect.poll(() => sessionGrid(s.id), { timeout: STEP_MS }).not.toBe(big)
    await expect(chip).toHaveCount(0, { timeout: STEP_MS })
    await expect(b.locator('.terminal-host.terminal-scale')).toHaveCount(0)
    const small = await sessionGrid(s.id)
    await expect.poll(() => hostGrid(b), { timeout: STEP_MS }).toBe(small)
    await expect(a.locator('[data-terminal-sizer]')).toBeVisible({ timeout: STEP_MS })
    await expect(a.locator('.terminal-host.terminal-scale')).toHaveCount(1)
    await expect.poll(() => hostGrid(a), { timeout: STEP_MS }).toBe(small)
    const third = await wideLine(b, Number(small.split('x')[0]), 'b-sized-')
    await expect.poll(async () => (await drawn(a, third)).seen, { timeout: STEP_MS, message: 'A drew the line B printed' }).toBe(true)
    expect(await drawn(a, third)).toEqual({ grid: small, seen: true, oneRow: true })
  } finally {
    rmSync(hold, { force: true })
    await bCtx?.close()
    await a.context().close()
  }
})
