import type { Locator, Page } from '@playwright/test'
import { firstDraw } from './decisions-helpers'
import { atRest, budget, expect, test, type Api, type Session } from './fixtures'

// A tap on the end of a row (#1425). The row's buttons (Share, Stop, More; a crew's header: Share run, Stop run, Open run) lie over
// the right end of its first line and show on hover and on focus. A touch screen never shows them: a tap there opens the row, as
// anywhere on it, and does nothing else.
const sessions: string[] = []
let crewId = ''
let runId = ''

// Each test ends its own sessions: a session that asks, left behind, would push the next test's row down the page.
test.afterEach(async ({ api }) => {
  for (const id of sessions.splice(0)) await api.stopSession(id)
})

test.afterAll(async ({ api }) => {
  if (runId) await api.stopRun(runId)
  if (crewId) await api.call('DELETE', `/api/crews/${encodeURIComponent(crewId)}`)
})

async function running(api: Api, name: string): Promise<Session> {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name })
  sessions.push(s.id)
  budget(30_000)
  await expect.poll(async () => (await api.session(s.id)).status, { timeout: 30_000 }).toBe('running')
  return s
}

/** The middle of `part`, in view, once two measures of it a frame apart agree: a tap goes to a place, and the list may still move. */
async function middle(part: Locator): Promise<{ x: number; y: number }> {
  await part.scrollIntoViewIfNeeded()
  await atRest(part)
  let last = ''
  await expect
    .poll(async () => {
      const before = last
      last = JSON.stringify(await part.boundingBox())
      return last === before
    }, { intervals: [100] })
    .toBe(true)
  const b = JSON.parse(last) as { x: number; y: number; width: number; height: number }
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 }
}

/** A session that asks, so that something waits on a person: the bar's number on Needs you, which openList waits for, is then drawn. */
async function asking(api: Api): Promise<void> {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'asker', name: 'e2e tap asker' })
  sessions.push(s.id)
  budget(30_000)
  await expect.poll(async () => (await api.session(s.id)).attention?.state, { timeout: 30_000 }).toBe('needs_input')
}

/**
 * Opens the list with all of Needs you in it: a plan or a task the inbox brings would move the rows below it. The bar draws its
 * number once the sessions, the decisions and the inbox are all read (needsCount), and keeps it. Never a wait for the inbox's
 * answer: the page before may still be reading its own, which the load aborts.
 */
async function openList(page: Page) {
  await page.goto('/sessions')
  await firstDraw(page.locator('[data-bottom-tab="decide"] [data-bottom-count]'))
}

/** The share links the server holds for `path` (a session or a run). */
async function links(api: Api, path: string): Promise<number> {
  return ((await api.ok<{ links?: unknown[] | null }>('GET', `${path}/links`)).links ?? []).length
}

/** Nothing but the row's page opened: no question, no menu, no dialog, no sheet. */
async function nothingElse(page: Page) {
  await expect(page.locator('[data-row-stop-confirm], [data-run-stop-confirm], [data-row-sheet], [role="menu"], [role="dialog"]')).toHaveCount(0)
}

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })

  test("a tap where a session's hidden buttons lie opens the session, and nothing else", async ({ page, api }) => {
    await asking(api)
    const s = await running(api, 'e2e tap end')
    const row = page.locator(`[data-session-list="page"] [data-sidebar-row="s:${s.id}"]`)
    for (const button of ['share', 'stop', 'more']) {
      await openList(page)
      await firstDraw(row)
      const at = await middle(row.locator(`[data-row-${button}]`))
      await page.touchscreen.tap(at.x, at.y)
      await expect(page, `a tap where ${button} lies`).toHaveURL(new RegExp(`/sessions/${s.id}$`))
      await nothingElse(page)
    }
    expect(await links(api, `/api/sessions/${s.id}`), 'no share link was made').toBe(0)
    expect((await api.session(s.id)).status).toBe('running')
  })

  test("a tap where a crew's header has its hidden buttons opens the run, and nothing else", async ({ page, api }) => {
    await asking(api)
    crewId = (
      await api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
        name: 'tap crew',
        goal: 'be tapped',
        cwd: '',
        where: 'server',
        isolation: 'none',
        openAfterLaunch: false,
        members: [{ name: 'lead', agentId: 'claude', prompt: 'say hello', start: { when: 'immediately' } }],
      })
    ).crew.id
    runId = (await api.launchCrew(crewId)).id
    budget(30_000)
    await expect.poll(async () => (await api.run(runId)).members.find((m) => m.name === 'lead')?.status, { timeout: 30_000 }).toBe('running')
    const block = page.locator(`[data-session-list="page"] [data-sidebar-run-block="${runId}"]`)
    for (const button of ['share', 'stop', 'open']) {
      await openList(page)
      await firstDraw(block)
      // The lead's turn ends by itself and moves the block to another section: tap once it has come to rest there.
      budget(30_000)
      await expect(block).toHaveAttribute('data-row-state', 'finished', { timeout: 30_000 })
      const at = await middle(block.locator(`[data-run-${button}]`))
      await page.touchscreen.tap(at.x, at.y)
      await expect(page, `a tap where ${button} lies`).toHaveURL(new RegExp(`/runs/${encodeURIComponent(runId)}$`))
      await nothingElse(page)
    }
    expect(await links(api, `/api/runs/${encodeURIComponent(runId)}`), 'no share link was made').toBe(0)
  })

  test("a hold with the finger on a row's time opens the sheet, and not the row", async ({ page, api }) => {
    const s = await running(api, 'e2e hold time')
    await page.goto('/sessions')
    const row = page.locator(`[data-session-list="page"] [data-sidebar-row="s:${s.id}"]`)
    await firstDraw(row)
    const at = await middle(row.locator('[data-row-time]'))
    // A finger of the browser's own: down, held until the sheet is there, up.
    const cdp = await page.context().newCDPSession(page)
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [at] })
    const sheet = page.locator('[data-row-sheet]')
    await expect(sheet).toBeVisible()
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
    await atRest(sheet)
    await expect(sheet.locator('[data-row-sheet-item="Stop…"]')).toBeVisible()
    await expect(page).toHaveURL(/\/sessions$/)
    expect(await links(api, `/api/sessions/${s.id}`)).toBe(0)
  })
})
