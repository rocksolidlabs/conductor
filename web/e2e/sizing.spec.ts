import { expect, test, type Session } from './fixtures'

// One viewer sizes a session (round 14). The owner's own window holds the
// size; a coworker's laptop on a control link follows it, the session's grid
// scaled to the laptop's window, with "Sized by Nate · cols × rows" and Fit
// to my window. Neither window changing size moves the session; only the
// button does, which hands the size over (the other window then scales and
// offers it back). A view-only link scales with no button.
test("a control link follows the owner's size, scaled, until Fit to my window; the owner takes it back", async ({ page, api, browser }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.addInitScript(() => localStorage.setItem('conductor.displayName', 'Nate'))
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'sizing' })
  const size = async () => {
    const { cols, rows } = (await api.ok<{ session: { cols: number; rows: number } }>('GET', `/api/sessions/${s.id}`)).session
    return { cols, rows }
  }
  const contexts: Array<{ close: () => Promise<void> }> = []
  try {
    await page.goto(`/sessions/${s.id}`)
    await expect(page.locator('.xterm-screen')).toBeVisible({ timeout: 30_000 })
    // The owner's window sizes the session: attached (the session counts it as a viewer, which the attach that applies its hello's
    // size makes under one lock), the session at what the window fits (its terminal's drawn grid, data-cols and data-rows), and still
    // so a second later, past the refit the bundled font may bring (FIT_DEBOUNCE_MS and a frame). The session starts at 80 × 24, which
    // a read made before the window attaches sees: a threshold it meets, or two reads a moment apart, are no proof the window sized it.
    const owner = page.locator('.terminal-host')
    await page.evaluate(() => document.fonts.ready.then(() => undefined))
    let big = { cols: 0, rows: 0 }
    let seen = ''
    await expect
      .poll(
        async () => {
          const { session } = await api.ok<{ session: { cols: number; rows: number; viewers: number } }>('GET', `/api/sessions/${s.id}`)
          const grid = await owner.evaluate((h) => `${h.dataset.cols} × ${h.dataset.rows}`)
          const now = `${session.viewers} ${session.cols} × ${session.rows} ${grid}`
          const held = session.viewers > 0 && grid === `${session.cols} × ${session.rows}` && now === seen
          seen = now
          big = { cols: session.cols, rows: session.rows }
          return held
        },
        { timeout: 15_000, intervals: [1000], message: "the owner's window sizes the session" },
      )
      .toBe(true)
    await expect(page.locator('[data-terminal-sizer]')).toHaveCount(0)

    // A coworker's laptop joins with a control link: the size stays, scaled to the laptop.
    const { token } = await api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'control' })
    const laptopCtx = await browser.newContext({ viewport: { width: 900, height: 600 } })
    contexts.push(laptopCtx)
    await laptopCtx.addInitScript(() => localStorage.setItem('conductor.displayName', 'Jane'))
    const laptop = await laptopCtx.newPage()
    await laptop.goto(`/join/${token}`)
    await laptop.getByRole('button', { name: 'Join session' }).click()
    const chip = laptop.locator('[data-terminal-sizer]')
    await expect(chip).toBeVisible({ timeout: 30_000 })
    await expect(chip.locator('[data-sizer-name]')).toHaveText('Nate')
    await expect(chip).toContainText(`${big.cols} × ${big.rows}`)
    await expect(laptop.locator('.terminal-host.terminal-scale')).toHaveCount(1)
    // A controller has the chip, never the view-only line beside it.
    await expect(laptop.locator('[data-terminal-sized-elsewhere]')).toHaveCount(0)
    expect(await size()).toEqual(big)
    // The laptop's window changing size moves nothing.
    await laptop.setViewportSize({ width: 820, height: 560 })
    await laptop.waitForTimeout(1500)
    expect(await size()).toEqual(big)

    // Fit to my window: the laptop's size, and the owner's window now scales and says who sizes it.
    await chip.locator('[data-fit-mine]').click()
    await expect.poll(async () => (await size()).cols, { timeout: 15_000 }).toBeLessThan(big.cols)
    const small = await size()
    await expect(chip).toHaveCount(0)
    await expect(laptop.locator('.terminal-host.terminal-scale')).toHaveCount(0)
    const nateChip = page.locator('[data-terminal-sizer]')
    await expect(nateChip.locator('[data-sizer-name]')).toHaveText('Jane', { timeout: 15_000 })
    await expect(nateChip).toContainText(`${small.cols} × ${small.rows}`)
    await expect(page.locator('.terminal-host.terminal-scale')).toHaveCount(1)
    // The owner's window changing size moves nothing either.
    await page.setViewportSize({ width: 1360, height: 860 })
    await page.waitForTimeout(1500)
    expect(await size()).toEqual(small)

    // Taken back: the owner's window fills again, and the laptop scales with the button.
    await nateChip.locator('[data-fit-mine]').click()
    await expect.poll(async () => (await size()).cols, { timeout: 15_000 }).toBeGreaterThan(small.cols)
    await expect(nateChip).toHaveCount(0)
    await expect(page.locator('.terminal-host.terminal-scale')).toHaveCount(0)
    await expect(chip.locator('[data-sizer-name]')).toHaveText('Nate', { timeout: 15_000 })

    // A view-only link scales the session to its window with no button: it cannot take the size.
    const view = await api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'view' })
    const phoneCtx = await browser.newContext({ viewport: { width: 600, height: 700 } })
    contexts.push(phoneCtx)
    await phoneCtx.addInitScript(() => localStorage.setItem('conductor.displayName', 'Priya'))
    const phone = await phoneCtx.newPage()
    await phone.goto(`/join/${view.token}`)
    await phone.getByRole('button', { name: 'Join session' }).click()
    await expect(phone.locator('.terminal-host.terminal-scale')).toHaveCount(1, { timeout: 30_000 })
    await expect(phone.locator('[data-terminal-sizer]')).toHaveCount(0)
    // In its place one line under the grid says why the grid is not its window's own.
    await expect(phone.locator('[data-terminal-sized-elsewhere]')).toHaveText("Another window sets this session's size.")
  } finally {
    for (const c of contexts) await c.close()
    await api.stopSession(s.id)
  }
})

// A guest's view of a session another window sized small (a Yard tile's few rows, #906): the grid is drawn at the guest's own
// text size, not scaled up to fill a 1440 px window with a few lines of very large text; a grid larger than the pane is still
// drawn smaller (the test above). The guest cannot take the size, so one line under the grid says that another window sets it.
test("a view-only link at 1440 wide shows a small grid at its own text size, not blown up to fill the pane, and says why", async ({ page, api, browser }) => {
  // The owner's window, a small one as a Yard tile is, sizes the session to a few rows and columns.
  await page.setViewportSize({ width: 520, height: 360 })
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'e2e small grid' })
  const contexts: Array<{ close: () => Promise<void> }> = []
  try {
    await page.goto(`/sessions/${s.id}`)
    await expect(page.locator('.xterm-screen')).toBeVisible({ timeout: 30_000 })
    await page.evaluate(() => document.fonts.ready.then(() => undefined))
    const owner = page.locator('.terminal-host')
    // Sized by the window: attached, the session at the window's drawn grid, and still so a second later (the test above says why).
    let seen = ''
    await expect
      .poll(
        async () => {
          const { session } = await api.ok<{ session: { cols: number; rows: number; viewers: number } }>('GET', `/api/sessions/${s.id}`)
          const grid = await owner.evaluate((h) => `${h.dataset.cols} × ${h.dataset.rows}`)
          const now = `${session.viewers} ${session.cols} × ${session.rows} ${grid}`
          const held = session.viewers > 0 && grid === `${session.cols} × ${session.rows}` && now === seen
          seen = now
          return held
        },
        { timeout: 15_000, intervals: [1000], message: "the owner's window sizes the session" },
      )
      .toBe(true)
    // The owner's own window holds the size: no line, no chip.
    await expect(page.locator('[data-terminal-sized-elsewhere]')).toHaveCount(0)
    const view = await api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'view' })
    const guestCtx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
    contexts.push(guestCtx)
    await guestCtx.addInitScript(() => localStorage.setItem('conductor.displayName', 'Priya'))
    const guest = await guestCtx.newPage()
    await guest.goto(`/join/${view.token}`)
    await guest.getByRole('button', { name: 'Join session' }).click()
    const host = guest.locator('.terminal-host.terminal-scale')
    await expect(host).toHaveCount(1, { timeout: 30_000 })
    const line = guest.locator('[data-terminal-sized-elsewhere]')
    /** The grid whole inside the pane and above the line, which shows whole under it; the font the view settled on. */
    async function placed(at: string) {
      await expect(line, at).toHaveText("Another window sets this session's size.")
      await expect(guest.locator('[data-terminal-sizer]'), at).toHaveCount(0)
      expect(await line.evaluate((e) => e.scrollWidth <= e.clientWidth), `the line whole ${at}`).toBe(true)
      const pane = (await host.boundingBox())!
      const screen = (await host.locator('.xterm-screen').boundingBox())!
      const under = (await line.boundingBox())!
      expect(screen.x + screen.width, `the grid inside the pane ${at}`).toBeLessThanOrEqual(pane.x + pane.width + 1)
      expect(screen.y + screen.height, `the grid above the line ${at}`).toBeLessThanOrEqual(under.y + 1)
      expect(under.y + under.height, `the line inside the pane ${at}`).toBeLessThanOrEqual(pane.y + pane.height + 1)
      return Number(await host.getAttribute('data-scaled-font'))
    }
    // The font the scaled view settled on (data-scaled-font, set as it places the grid): the view's own 13 px, where before #906 a
    // pane this much larger than the grid drew it at 22 px and more.
    await expect(host).toHaveAttribute('data-scaled-font', '13', { timeout: 15_000 })
    expect(await placed('at 1440')).toBe(13)
    // Drawn again in a window too small for the grid at 13 px: smaller, still whole and above the line.
    await guest.setViewportSize({ width: 420, height: 300 })
    await expect.poll(async () => Number(await host.getAttribute('data-scaled-font')), { timeout: 15_000, message: 'drawn smaller' }).toBeLessThan(13)
    expect(await placed('at 420 × 300')).toBeLessThan(13)
    // And back at 1440: 13 px again, never larger.
    await guest.setViewportSize({ width: 1440, height: 900 })
    await expect(host).toHaveAttribute('data-scaled-font', '13', { timeout: 15_000 })
    expect(await placed('back at 1440')).toBe(13)
  } finally {
    for (const c of contexts) await c.close()
    await api.stopSession(s.id)
  }
})

// A view-only guest follows the owner's size, its own window unchanged, while the owner's window is made smaller and larger again, five
// times. Each grid begins a search of its own for the largest font whose grid fits the guest's pane: the guest's grid is drawn at a font
// that fits, with no transform, after every resize, never left shrunk to fit with a CSS transform (xterm.js places a pointer in a shrunk
// grid as if it were not). The view's count of font changes bounds one search, and a resize of the owner's begins a new one: a count kept
// for the view's life ran out after a few resizes and left the larger grid drawn at the smaller grid's font, shrunk.
test("a view-only guest's grid is drawn unshrunk at a font that fits after each of the owner's resizes", async ({ page, api, browser }) => {
  const OWNER_BIG = { width: 2000, height: 810 }
  const OWNER_SMALL = { width: 1100, height: 650 }
  await page.setViewportSize(OWNER_BIG)
  await page.addInitScript(() => localStorage.setItem('conductor.displayName', 'Ada'))
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'e2e owner resizes' })
  const contexts: Array<{ close: () => Promise<void> }> = []
  try {
    await page.goto(`/sessions/${s.id}`)
    await expect(page.locator('.xterm-screen')).toBeVisible({ timeout: 30_000 })
    await page.evaluate(() => document.fonts.ready.then(() => undefined))
    const owner = page.locator('.terminal-host')
    /** The session at the grid the owner's window draws, and a grid other than `not`: the owner's resize has reached the session. */
    async function sizedTo(not: string): Promise<string> {
      let grid = ''
      await expect
        .poll(
          async () => {
            const { session } = await api.ok<{ session: { cols: number; rows: number; viewers: number } }>('GET', `/api/sessions/${s.id}`)
            grid = `${session.cols}x${session.rows}`
            const drawn = await owner.evaluate((h) => `${h.dataset.cols}x${h.dataset.rows}`)
            return session.viewers > 0 && drawn === grid && grid !== not
          },
          { timeout: 15_000, message: "the owner's window sizes the session" },
        )
        .toBe(true)
      return grid
    }
    let grid = await sizedTo('')

    const view = await api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'view' })
    const guestCtx = await browser.newContext({ viewport: { width: 2000, height: 810 } })
    contexts.push(guestCtx)
    await guestCtx.addInitScript(() => {
      localStorage.setItem('conductor.displayName', 'Priya')
      // The frame seam hands the test the view's terminal (utils/transport/frameSeam.ts), to read the font it draws at; frames pass.
      const terms: unknown[] = []
      const w = window as unknown as Record<string, unknown>
      w.__terms = terms
      w.__conductorFrameSeam = { terminal: (t: unknown) => terms.push(t) }
    })
    const guest = await guestCtx.newPage()
    await guest.goto(`/join/${view.token}`)
    await guest.getByRole('button', { name: 'Join session' }).click()
    await expect(guest.locator('.terminal-host.terminal-scale')).toHaveCount(1, { timeout: 30_000 })

    /**
     * The guest's view as it is drawn now: its grid, the font it settled on (data-scaled-font), the font xterm.js draws at, the scale of
     * the transform on `.xterm`, and whether the grid fits the pane above the line under it (TerminalView's applyScale measures so).
     * Read twice, four frames apart: a search that has not ended changes the font within two.
     */
    async function drawn(): Promise<string> {
      return guest.evaluate(async () => {
        const read = () => {
          const host = document.querySelector<HTMLElement>('.terminal-host.terminal-scale')
          const terms = (window as unknown as { __terms: Array<{ element?: HTMLElement; options: { fontSize?: number } }> }).__terms
          const term = terms[terms.length - 1]
          const el = term?.element
          if (!host || !el) return 'no view'
          const line = host.closest('[data-session-way]')?.querySelector<HTMLElement>('[data-terminal-sized-elsewhere]')
          const room = host.clientHeight - (line ? line.offsetHeight + 12 : 0)
          const fits = el.offsetWidth <= host.clientWidth && el.offsetHeight <= room
          const scale = /scale\(([^)]+)\)/.exec(el.style.transform)?.[1] ?? 'none'
          return `${host.dataset.cols}x${host.dataset.rows} settled ${host.dataset.scaledFont} drawn ${term.options.fontSize} scale ${scale} fits ${fits}`
        }
        const first = read()
        for (let i = 0; i < 4; i++) await new Promise((r) => requestAnimationFrame(() => r(undefined)))
        const again = read()
        return first === again ? first : `moving: ${first} then ${again}`
      })
    }
    /** The guest at the session's grid, settled at the font it draws, unshrunk and whole in the pane. */
    async function unshrunk(at: string) {
      await expect
        .poll(drawn, { timeout: 15_000, message: `the guest's grid drawn unshrunk at a font that fits ${at}` })
        .toMatch(new RegExp(`^${grid} settled (\\d+) drawn \\1 scale 1 fits true$`))
    }
    await unshrunk('on joining')
    const fonts = new Set<string>()
    for (let i = 1; i <= 5; i++) {
      for (const [name, size] of [['smaller', OWNER_SMALL], ['larger', OWNER_BIG]] as const) {
        await page.setViewportSize(size)
        grid = await sizedTo(grid)
        await unshrunk(`after the owner's window was made ${name}, round ${i}`)
        fonts.add(await guest.locator('.terminal-host').getAttribute('data-scaled-font') ?? '')
      }
    }
    // The two grids are drawn at two fonts: each resize asked the guest for a font change.
    expect(fonts.size, `the guest's fonts ${[...fonts].join(', ')}`).toBe(2)
  } finally {
    for (const c of contexts) await c.close()
    await api.stopSession(s.id)
  }
})

// A person drags a view-only guest's window narrower and back, the owner's window unchanged. The guest's view remembers each font's
// box for the session's grid, so each step is answered from what it measured: the font changes only when the largest size that fits
// changes, and a size is drawn to be measured only the first time it is needed, never one size up and back at every step.
test("a view-only guest's window dragged narrower and back changes its font only when the largest size that fits changes", async ({ page, api, browser }) => {
  await page.setViewportSize({ width: 2000, height: 810 })
  await page.addInitScript(() => localStorage.setItem('conductor.displayName', 'Ada'))
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'e2e guest drag' })
  const contexts: Array<{ close: () => Promise<void> }> = []
  try {
    await page.goto(`/sessions/${s.id}`)
    await expect(page.locator('.xterm-screen')).toBeVisible({ timeout: 30_000 })
    await page.evaluate(() => document.fonts.ready.then(() => undefined))
    const owner = page.locator('.terminal-host')
    let grid = ''
    await expect
      .poll(
        async () => {
          const { session } = await api.ok<{ session: { cols: number; rows: number; viewers: number } }>('GET', `/api/sessions/${s.id}`)
          grid = `${session.cols}x${session.rows}`
          return session.viewers > 0 && (await owner.evaluate((h) => `${h.dataset.cols}x${h.dataset.rows}`)) === grid
        },
        { timeout: 15_000, message: "the owner's window sizes the session" },
      )
      .toBe(true)

    const view = await api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'view' })
    const WIDE = 2000
    const guestCtx = await browser.newContext({ viewport: { width: WIDE, height: 810 } })
    contexts.push(guestCtx)
    await guestCtx.addInitScript(() => {
      localStorage.setItem('conductor.displayName', 'Priya')
      // The frame seam hands the test the view's terminal (utils/transport/frameSeam.ts); frames pass. Every font the page sets on it
      // is counted here, apart from the page: how many sets changed the font, and which fonts it set for each grid.
      type Term = { options: Record<string, unknown>; cols: number; rows: number; element?: HTMLElement }
      const seen = { terms: [] as Term[], changes: 0, fonts: [] as string[] }
      const w = window as unknown as Record<string, unknown>
      w.__seen = seen
      w.__conductorFrameSeam = {
        terminal: (t: Term) => {
          seen.terms.push(t)
          const options = t.options
          Object.defineProperty(t, 'options', {
            configurable: true,
            get: () =>
              new Proxy(options, {
                set(o, k, v) {
                  if (k === 'fontSize' && v !== o.fontSize) {
                    seen.changes++
                    const at = `${t.cols}x${t.rows}:${v}`
                    if (!seen.fonts.includes(at)) seen.fonts.push(at)
                  }
                  o[k as string] = v
                  return true
                },
              }),
          })
        },
      }
    })
    const guest = await guestCtx.newPage()
    await guest.goto(`/join/${view.token}`)
    await guest.getByRole('button', { name: 'Join session' }).click()
    const host = guest.locator('.terminal-host.terminal-scale')
    await expect(host).toHaveCount(1, { timeout: 30_000 })

    /** The guest's view as drawn now, read twice four frames apart (a search under way changes the font within two). */
    async function drawn(): Promise<string> {
      return guest.evaluate(async () => {
        const read = () => {
          const h = document.querySelector<HTMLElement>('.terminal-host.terminal-scale')
          const terms = (window as unknown as { __seen: { terms: Array<{ element?: HTMLElement; options: { fontSize?: number } }> } }).__seen.terms
          const term = terms[terms.length - 1]
          const el = term?.element
          if (!h || !el) return 'no view'
          const line = h.closest('[data-session-way]')?.querySelector<HTMLElement>('[data-terminal-sized-elsewhere]')
          const room = h.clientHeight - (line ? line.offsetHeight + 12 : 0)
          const fits = el.offsetWidth <= h.clientWidth && el.offsetHeight <= room
          const scale = /scale\(([^)]+)\)/.exec(el.style.transform)?.[1] ?? 'none'
          return `${h.dataset.cols}x${h.dataset.rows} pane ${h.clientWidth} settled ${h.dataset.scaledFont} drawn ${term.options.fontSize} scale ${scale} fits ${fits}`
        }
        const first = read()
        for (let i = 0; i < 4; i++) await new Promise((r) => requestAnimationFrame(() => r(undefined)))
        const again = read()
        return first === again ? first : `moving: ${first} then ${again}`
      })
    }
    /** The guest at the session's grid, settled at the font it draws, unshrunk and whole in its pane of `pane` pixels or other. */
    async function unshrunk(at: string, notPane?: number): Promise<{ font: number; pane: number }> {
      let got = ''
      await expect
        .poll(
          async () => {
            got = await drawn()
            const m = new RegExp(`^${grid} pane (\\d+) settled (\\d+) drawn \\2 scale 1 fits true$`).exec(got)
            return m && Number(m[1]) !== notPane ? 'unshrunk' : got
          },
          { timeout: 15_000, message: `the guest's grid drawn unshrunk at a font that fits ${at}` },
        )
        .toBe('unshrunk')
      const m = / pane (\d+) settled (\d+) /.exec(got)!
      return { pane: Number(m[1]), font: Number(m[2]) }
    }
    let now = await unshrunk('on joining')
    const counts = () =>
      guest.evaluate(() => {
        const seen = (window as unknown as { __seen: { changes: number; fonts: string[] } }).__seen
        return { changes: seen.changes, fonts: seen.fonts.length }
      })
    const before = await counts()
    const pageBefore = Number(await host.getAttribute('data-scale-changes'))
    let moves = 0
    const fonts = new Set([now.font])
    // Ten steps narrower, 60 pixels each, and ten back: down to a 1400-pixel window, whose pane still fits the grid at 5 px.
    const steps = [...Array.from({ length: 10 }, (_, i) => WIDE - 60 * (i + 1)), ...Array.from({ length: 10 }, (_, i) => WIDE - 540 + 60 * i)]
    for (const width of steps) {
      await guest.setViewportSize({ width, height: 810 })
      const next = await unshrunk(`in a window ${width} wide`, now.pane)
      if (next.font !== now.font) moves++
      fonts.add(next.font)
      now = next
    }
    const after = await counts()
    const changes = after.changes - before.changes
    // Sizes set for the first time for this grid: the only tries the view had to make.
    const tries = after.fonts - before.fonts
    const said = `${changes} font changes, ${moves} moves of the settled font over ${[...fonts].join(', ')} px, ${tries} sizes never drawn before`
    test.info().annotations.push({ type: 'counts', description: said })
    expect(fonts.size, said).toBeGreaterThan(2)
    expect(changes, said).toBeLessThanOrEqual(moves + tries)
    expect(changes, said).toBeLessThanOrEqual(fonts.size + tries)
    // The page's own count says the same.
    expect(Number(await host.getAttribute('data-scale-changes')) - pageBefore, said).toBe(changes)
  } finally {
    for (const c of contexts) await c.close()
    await api.stopSession(s.id)
  }
})
