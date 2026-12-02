import { execFileSync } from 'node:child_process'
import { closeSync, constants, existsSync, mkdirSync, openSync, readFileSync, writeFileSync, writeSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Browser, BrowserContext, Locator, Page } from '@playwright/test'
import { STATE_FORMAT } from '../app/utils/protocol'
import { TILE_SCROLLBACK } from '../app/utils/tile'
import { DAILY, expect, stopStrays, test, type Session } from './fixtures'
import { ownServer, type OwnServer } from './own-server'

// Issue 1228: an agent's CLI draws what it printed, and under it a box it draws again in place while its agent works (the cursor
// up to the box, the rows from there erased, the box again). A person who comes back to such a session from another one meets it
// as its terminal left it: the box at the foot of the pane, under what the program printed. The program here (redraw.py) draws
// as such a CLI does; the server keeps a small replay (16 KiB), so that a few hundred of the box's draws fill it, as a CLI at work
// fills the 256 KiB a person's server keeps in a few seconds. What is read is what the page painted: xterm's rows as its DOM
// renderer draws them (the WebGL renderer is kept from the page so that its rows are text to read; the replay is the same).
// A tile on the Yard is such a window too: it asks for the state at its own retention (TILE_SCROLLBACK).

const PROGRAM = fileURLToPath(new URL('./fixtures/redraw/redraw.py', import.meta.url))
const REPLAY_BYTES = 16 << 10
/** Draws of the box while the other session is shown: about 170 KiB from a terminal 200 columns wide, past the replay many times. */
const DRAWS = 400
/** The cap of a step's wait (the config's expect bound; a click, a read), and of a page's first draw after a load. */
const STEP_MS = 15_000
const DRAW_MS = 30_000

/** Raises the running test's timeout by the caps of the waits a step is about to make (AGENTS.md: a test's timeout bounds a hang). */
function budget(ms: number): void {
  const info = test.info()
  info.setTimeout(info.timeout + ms)
}

let srv: OwnServer | undefined
test.beforeAll(async () => {
  srv = await ownServer('terminal-switch', { env: { CONDUCTOR_SCROLLBACK_BYTES: String(REPLAY_BYTES) } })
  // The session's login shell starts the program in a folder that holds its command: once, so that the Shell tab's shell in the
  // same folder starts a shell.
  writeFileSync(join(srv.home, '.bash_profile'), '[ -f "$PWD/redraw.cmd" ] && mv "$PWD/redraw.cmd" "$PWD/redraw.ran" && . "$PWD/redraw.ran"\n')
})
test.afterAll(async () => {
  await srv?.stop()
})

interface Program {
  id: string
  tag: string
  ctl: string
  state: string
}

interface Told {
  draws: number
  cols: number
  rows: number
  printed: number
}

/** What the program last did, from its state file (written whole), or null before its first draw. */
function told(p: Program): Told | null {
  if (!existsSync(p.state)) return null
  const [draws, cols, rows, printed] = readFileSync(p.state, 'utf8').trim().split(' ').map(Number)
  return { draws: draws!, cols: cols!, rows: rows!, printed: printed! }
}

let made = 0

/** A session whose shell starts the program, which has drawn its box once. */
async function program(s: OwnServer, tag: string): Promise<Program> {
  const cwd = join(s.root, `${tag}-${++made}`)
  mkdirSync(cwd, { recursive: true })
  const ctl = join(cwd, 'ctl')
  execFileSync('mkfifo', [ctl])
  const state = join(cwd, 'state')
  writeFileSync(join(cwd, 'redraw.cmd'), `exec python3 '${PROGRAM}' ${tag} '${ctl}' '${state}'\n`)
  const session = await s.api.ok<Session>('POST', '/api/sessions', { agentId: 'shell', name: tag, cwd })
  const p = { id: session.id, tag, ctl, state }
  budget(STEP_MS)
  await expect.poll(() => told(p) !== null, { timeout: STEP_MS, message: `${tag}: the program draws its box` }).toBe(true)
  return p
}

/**
 * Tells the program a step through its control FIFO. Opened without waiting: the program holds the FIFO open for reading for its
 * life, and a program that has gone fails the open at once (ENXIO) where a plain open would wait for a reader for good.
 */
function tell(p: Program, line: string): void {
  const fd = openSync(p.ctl, constants.O_WRONLY | constants.O_NONBLOCK)
  try {
    writeSync(fd, `${line}\n`)
  } finally {
    closeSync(fd)
  }
}

/** Draws the program's box again `n` times and waits until it has. */
async function drawAgain(p: Program, n: number): Promise<void> {
  const before = told(p)!.draws
  tell(p, `draw ${n}`)
  budget(STEP_MS)
  await expect.poll(() => told(p)!.draws, { timeout: STEP_MS, message: `${p.tag} draws its box again` }).toBe(before + n)
}

/** The session page's agent terminal. */
const agentTerminal = (page: Page): Locator => page.locator('[data-session-agent] .terminal-host').first()

/** A terminal as painted: its rows' text, top to bottom, and the grid it draws. */
async function painted(host: Locator): Promise<{ rows: string[]; grid: { cols: number; rows: number } }> {
  return host.evaluate((h) => ({
    rows: Array.from(h.querySelectorAll('.xterm-rows > div')).map((d) => (d.textContent ?? '').replace(/\u00a0/g, ' ').trimEnd()),
    grid: { cols: Number((h as HTMLElement).dataset.cols ?? 0), rows: Number((h as HTMLElement).dataset.rows ?? 0) },
  }))
}

/**
 * Where a terminal painted the program's box, once it shows the box as the program last drew it at the size the terminal draws:
 * the row of its prompt counted from the foot (1: the row above the last, where the program has it); the row above its first
 * rule, which is the last line the program printed; and the first row above the box neither blank nor a rule's, which is that line too
 * where the session was made narrower under the box (a rule drawn at the wider size wraps, and the box drawn again after it
 * leaves its first rows above the new box, in a window that watched as in one that opened late). '' when there is none.
 */
async function boxAsDrawn(host: Locator, p: Program): Promise<{ fromFoot: number; above: string; printed: string }> {
  let seen = { fromFoot: -1, above: '', printed: '' }
  budget(STEP_MS)
  await expect
    .poll(
      async () => {
        const t = told(p)!
        const { rows, grid } = await painted(host)
        const at = rows.indexOf(`> ${p.tag} box #${t.draws}`)
        if (at < 0 || grid.cols !== t.cols || grid.rows !== t.rows || rows.length !== t.rows) return false
        let printed = ''
        for (let r = at - 2; r >= 0 && !printed; r--) if (!/^=+$/.test(rows[r]!)) printed = rows[r]!
        seen = { fromFoot: rows.length - 1 - at, above: rows[at - 2] ?? '', printed }
        return true
      },
      { timeout: STEP_MS, message: `${p.tag}: the page paints the box as the program last drew it, at the size it draws` },
    )
    .toBe(true)
  return seen
}

/** The page shows the session, through its row in the sidebar as a person picks it. */
async function pick(page: Page, p: Program): Promise<void> {
  budget(2 * STEP_MS)
  await page.locator(`[data-session-list] [data-sidebar-row="s:${p.id}"]`).first().click({ timeout: STEP_MS })
  await expect(page).toHaveURL(new RegExp(`/sessions/${p.id}$`), { timeout: STEP_MS })
}

/** What a terminal's socket sent as its hello and was sent as its welcome, by the socket's path (`/ws/sessions/<id>`). */
interface Wire {
  hello?: { state?: unknown }
  welcome?: { replay?: string }
}

/**
 * The page's terminal sockets, watched before the app loads: each one's last hello and welcome kept on the window by its path.
 * With `noAsk`, a hello's ask for the terminal's state is taken out before it is sent, so that the server answers it with the raw
 * replay, as it answered every window before the state was asked for (the control below).
 */
function wireScript(noAsk: boolean): void {
  const wire: Record<string, Wire> = {}
  ;(window as unknown as Record<string, unknown>).__wire = wire
  const control = (data: unknown): Record<string, unknown> | null => {
    const b = data instanceof ArrayBuffer ? new Uint8Array(data) : data instanceof Uint8Array ? data : null
    if (!b || b[0] !== 0x03) return null
    try {
      return JSON.parse(new TextDecoder().decode(b.subarray(1))) as Record<string, unknown>
    } catch {
      return null
    }
  }
  const Native = window.WebSocket
  window.WebSocket = class extends Native {
    private readonly seen: Wire
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols)
      const path = new URL(String(url), location.href).pathname
      this.seen = wire[path] = {}
      this.addEventListener('message', (ev) => {
        const m = control(ev.data)
        if (m?.t === 'welcome') this.seen.welcome = m
      })
    }
    override send(data: string | ArrayBufferLike | Blob | ArrayBufferView): void {
      const m = control(data)
      if (m?.t === 'hello') {
        if (noAsk) {
          delete m.state
          data = new Uint8Array([0x03, ...new TextEncoder().encode(JSON.stringify(m))])
        }
        this.seen.hello = m
      }
      super.send(data)
    }
  } as typeof Native
}

/** What the page's socket to the session sent and was sent. */
async function wireOf(page: Page, p: Program): Promise<Wire> {
  return page.evaluate((path) => ((window as unknown as { __wire: Record<string, Wire> }).__wire[path] ?? {}) as Wire, `/ws/sessions/${encodeURIComponent(p.id)}`)
}

/** A window of the size on the spec's server, signed in, drawing with xterm's DOM renderer; `noAsk` as in wireScript. */
async function windowOn(browser: Browser, s: OwnServer, size: { width: number; height: number }, noAsk = false): Promise<BrowserContext> {
  const ctx = await browser.newContext({
    baseURL: s.started.baseURL,
    viewport: size,
    storageState: { cookies: [], origins: [{ origin: new URL(s.started.baseURL).origin, localStorage: [{ name: 'conductor.workbenchToken', value: s.started.token }] }] },
  })
  // No WebGL: xterm draws with its DOM renderer, whose rows are text.
  await ctx.addInitScript(() => {
    const get = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = function (this: HTMLCanvasElement, kind: string, ...rest: unknown[]) {
      return kind === 'webgl2' ? null : (get as (...a: unknown[]) => unknown).call(this, kind, ...rest)
    } as typeof get
  })
  await ctx.addInitScript(wireScript, noAsk)
  return ctx
}

/** Ends every session of the spec's server but `keep`, so that the Yard shows its tile alone, the size of the whole grid. */
async function aloneOnTheYard(s: OwnServer, keep: Program): Promise<void> {
  const r = await s.api.ok<{ sessions?: Session[] } | Session[]>('GET', '/api/sessions')
  const listed = Array.isArray(r) ? r : (r.sessions ?? [])
  budget(listed.length * STEP_MS)
  await stopStrays(s.api, [keep.id])
}

/** The Yard, loaded, with the session's tile drawn. */
async function yardTile(page: Page, p: Program): Promise<Locator> {
  budget(2 * DRAW_MS)
  await page.goto('/yard', { timeout: DRAW_MS })
  const tile = page.locator(`[data-session-tile][data-session-id="${p.id}"]`)
  await expect(tile.locator('.terminal-host')).toBeVisible({ timeout: DRAW_MS })
  return tile.locator('.terminal-host')
}

for (const size of [DAILY, { width: 1440, height: 900 }]) {
  test(`${size.width} x ${size.height}: back on a CLI that drew its box again while another session was shown, the page paints the box at the foot under what the program printed`, async ({ browser }) => {
    const s = srv!
    const ctx = await windowOn(browser, s, size)
    try {
      const alpha = await program(s, 'alpha')
      const beta = await program(s, 'beta')
      const page = await ctx.newPage()
      // A load, then the layout's sidebar, which the switches go through: each with the cap of a first draw.
      budget(2 * DRAW_MS)
      await page.goto(`/sessions/${alpha.id}`, { timeout: DRAW_MS })
      await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: DRAW_MS })
      // The first look, and a switch back with nothing drawn meanwhile: the box at the foot, under the last line printed.
      let at = await boxAsDrawn(agentTerminal(page), alpha)
      expect(at, 'alpha, first shown').toMatchObject({ fromFoot: 1, above: `alpha line ${told(alpha)!.printed}` })
      await pick(page, beta)
      at = await boxAsDrawn(agentTerminal(page), beta)
      expect(at, 'beta, first shown').toMatchObject({ fromFoot: 1, above: `beta line ${told(beta)!.printed}` })
      await pick(page, alpha)
      at = await boxAsDrawn(agentTerminal(page), alpha)
      expect(at, 'alpha again, nothing drawn meanwhile').toMatchObject({ fromFoot: 1, above: `alpha line ${told(alpha)!.printed}` })

      // Alpha's agent works while beta is shown: its CLI draws its box again and again, past what the server keeps of it.
      await pick(page, beta)
      await boxAsDrawn(agentTerminal(page), beta)
      await drawAgain(alpha, DRAWS)
      await pick(page, alpha)
      at = await boxAsDrawn(agentTerminal(page), alpha)
      expect(at, 'alpha, back after its box was drawn again while beta was shown').toMatchObject({ fromFoot: 1, above: `alpha line ${told(alpha)!.printed}` })
    } finally {
      await ctx.close()
    }
  })
}

test('a tile on the Yard, opened after its CLI drew its box again with no window on it, is given the terminal at its own retention and paints the box at the foot under what the program printed', async ({ browser }) => {
  const s = srv!
  const gamma = await program(s, 'gamma')
  await aloneOnTheYard(s, gamma)
  // The agent works with no window on the session: its CLI draws its box again and again, past what the server keeps of it.
  await drawAgain(gamma, DRAWS)
  const ctx = await windowOn(browser, s, DAILY)
  try {
    const page = await ctx.newPage()
    const at = await boxAsDrawn(await yardTile(page, gamma), gamma)
    // The tile's hello asks for one size and its fit then takes another (a few columns and rows fewer), so the program draws its
    // box at both: the rules it drew at the first may stand above the box, as in a window that watched.
    expect(at, 'gamma on its tile').toMatchObject({ fromFoot: 1, printed: `gamma line ${told(gamma)!.printed}` })
    const wire = await wireOf(page, gamma)
    expect(wire.hello?.state, "the tile's hello asks for the terminal at the tile's retention").toEqual({ format: STATE_FORMAT, lines: TILE_SCROLLBACK })
    expect(wire.welcome?.replay, 'the server gives it the state').toBe('state')
  } finally {
    await ctx.close()
  }
})

// The control: the same tile, its hello's ask taken out, is given the raw replay the server kept (the box's draws alone, the lines
// printed long gone from it), and paints the box at the top of an empty pane: what the issue reports, and what the test above
// fails with where the state is not asked for or not given.
test('the control: a tile whose hello asks for no state is given the raw replay and paints the box at the top of the pane', async ({ browser }) => {
  const s = srv!
  const delta = await program(s, 'delta')
  await aloneOnTheYard(s, delta)
  await drawAgain(delta, DRAWS)
  const ctx = await windowOn(browser, s, DAILY, true)
  try {
    const page = await ctx.newPage()
    const at = await boxAsDrawn(await yardTile(page, delta), delta)
    expect(at.fromFoot, 'delta on its tile: the box at the top of the pane').toBeGreaterThan(told(delta)!.rows - 6)
    expect(at.printed, 'delta on its tile: nothing the program printed above the box').toBe('')
    const wire = await wireOf(page, delta)
    expect(wire.hello?.state, 'the hello as sent asks for no state').toBeUndefined()
    expect(wire.welcome?.replay, 'the welcome says nothing of a state').toBeUndefined()
  } finally {
    await ctx.close()
  }
})
