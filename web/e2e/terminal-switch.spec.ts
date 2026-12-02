import { execFileSync } from 'node:child_process'
import { closeSync, constants, existsSync, mkdirSync, openSync, readFileSync, writeFileSync, writeSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Page } from '@playwright/test'
import { DAILY, expect, test, type Session } from './fixtures'
import { ownServer, type OwnServer } from './own-server'

// Issue 1228: an agent's CLI draws what it printed, and under it a box it draws again in place while its agent works (the cursor
// up to the box, the rows from there erased, the box again). A person who comes back to such a session from another one meets it
// as its terminal left it: the box at the foot of the pane, under what the program printed. The program here (redraw.py) draws
// as such a CLI does; the server keeps a small replay (16 KiB), so that a few hundred of the box's draws fill it, as a CLI at work
// fills the 256 KiB a person's server keeps in a few seconds. What is read is what the page painted: xterm's rows as its DOM
// renderer draws them (the WebGL renderer is kept from the page so that its rows are text to read; the replay is the same).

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

/** The session page's agent terminal as painted: its rows' text, top to bottom, and the grid it draws. */
async function painted(page: Page): Promise<{ rows: string[]; grid: { cols: number; rows: number } }> {
  return page
    .locator('[data-session-agent] .terminal-host')
    .first()
    .evaluate((h) => ({
      rows: Array.from(h.querySelectorAll('.xterm-rows > div')).map((d) => (d.textContent ?? '').replace(/\u00a0/g, ' ').trimEnd()),
      grid: { cols: Number((h as HTMLElement).dataset.cols ?? 0), rows: Number((h as HTMLElement).dataset.rows ?? 0) },
    }))
}

/**
 * Where the page painted the program's box, once it shows the box as the program last drew it at the size the page draws: the
 * row of its prompt counted from the foot (1: the row above the last, where the program has it), and the row above its first
 * rule, which is the last line the program printed.
 */
async function boxAsDrawn(page: Page, p: Program): Promise<{ fromFoot: number; above: string }> {
  let seen = { fromFoot: -1, above: '' }
  budget(STEP_MS)
  await expect
    .poll(
      async () => {
        const t = told(p)!
        const { rows, grid } = await painted(page)
        const at = rows.indexOf(`> ${p.tag} box #${t.draws}`)
        if (at < 0 || grid.cols !== t.cols || grid.rows !== t.rows || rows.length !== t.rows) return false
        seen = { fromFoot: rows.length - 1 - at, above: rows[at - 2] ?? '' }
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

for (const size of [DAILY, { width: 1440, height: 900 }]) {
  test(`${size.width} x ${size.height}: back on a CLI that drew its box again while another session was shown, the page paints the box at the foot under what the program printed`, async ({ browser }) => {
    const s = srv!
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
    try {
      const alpha = await program(s, 'alpha')
      const beta = await program(s, 'beta')
      const page = await ctx.newPage()
      // A load, then the layout's sidebar, which the switches go through: each with the cap of a first draw.
      budget(2 * DRAW_MS)
      await page.goto(`/sessions/${alpha.id}`, { timeout: DRAW_MS })
      await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: DRAW_MS })
      // The first look, and a switch back with nothing drawn meanwhile: the box at the foot, under the last line printed.
      let at = await boxAsDrawn(page, alpha)
      expect(at, 'alpha, first shown').toEqual({ fromFoot: 1, above: `alpha line ${told(alpha)!.printed}` })
      await pick(page, beta)
      at = await boxAsDrawn(page, beta)
      expect(at, 'beta, first shown').toEqual({ fromFoot: 1, above: `beta line ${told(beta)!.printed}` })
      await pick(page, alpha)
      at = await boxAsDrawn(page, alpha)
      expect(at, 'alpha again, nothing drawn meanwhile').toEqual({ fromFoot: 1, above: `alpha line ${told(alpha)!.printed}` })

      // Alpha's agent works while beta is shown: its CLI draws its box again and again, past what the server keeps of it.
      await pick(page, beta)
      await boxAsDrawn(page, beta)
      await drawAgain(alpha, DRAWS)
      await pick(page, alpha)
      at = await boxAsDrawn(page, alpha)
      expect(at, 'alpha, back after its box was drawn again while beta was shown').toEqual({ fromFoot: 1, above: `alpha line ${told(alpha)!.printed}` })
    } finally {
      await ctx.close()
    }
  })
}
