import type { Locator, Page } from '@playwright/test'
import { again, endedInTurn, LONG_MS, STEP_MS, withTurn, written } from './ended-helpers'
import { budget, DAILY, dayPage, expect, test, type Session } from './fixtures'
import { inside, tapTarget, uncut } from './layout'
import { ownServer, type OwnServer } from './own-server'
import { START_WAIT_MS } from './server'
import { exactlyOnLine, onLine } from './line'

// #1213: the start screen's ended sessions stay one press away. The sidebar's Exited keeps the start screen's own list (the same
// sessions, the same order, three at most), each row with the start screen's Resume, which asks first; the row leaves once its
// conversation runs again and the next ended session takes its place; the section's last line is the start screen's link. The start
// screen resumes the sessions it lists in one action, Resume all, after one question, saying one line. Each test has a server of its
// own (ended-helpers.ts): stub sessions given a turn, stopped, the server started again on its data, so that none is listed.

let srv: OwnServer | undefined
test.afterEach(async () => {
  await srv?.stop()
  srv = undefined
})

/** The list's Exited section: the sidebar's, or the phone's list page's. */
function exitedOf(page: Page, where: 'sidebar' | 'page' = 'sidebar'): Locator {
  return page.locator(`[data-session-list="${where}"] [data-sidebar-section="exited"]`)
}

/** Opens a folded section from its header and waits for its body. */
async function unfold(section: Locator) {
  await expect(section).toHaveAttribute('data-folded', 'true')
  await section.locator('button[aria-expanded]').first().click()
  await expect(section).toHaveAttribute('data-folded', 'false')
}

/** The kept rows' record ids, in the list's order. */
async function keptIds(section: Locator): Promise<string[]> {
  return (await section.locator('[data-row-kind="kept"]').evaluateAll((els) => els.map((e) => e.getAttribute('data-sidebar-row')))).map((id) => id!.replace(/^h:/, ''))
}

/** The session the page shows now, once it is one other than `not`: its id. */
async function onSession(page: Page, not: string[]): Promise<string> {
  await page.waitForURL((u) => /^\/sessions\/[^/]+$/.test(u.pathname) && !not.some((id) => u.pathname.endsWith(id)), { timeout: LONG_MS })
  return decodeURIComponent(new URL(page.url()).pathname.split('/').pop()!)
}

test('a session resumed from the start screen leaves the others under Exited on its page, each with Resume, which asks; the row leaves and the next takes its place; the link opens History', async ({ browser }) => {
  budget(START_WAIT_MS)
  srv = await ownServer('ended-sessions')
  const ids = await endedInTurn(browser, srv, 'ended', 5)
  await again(srv, ids)

  budget(24 * STEP_MS)
  const page = await dayPage(browser, { ...DAILY, path: '/', server: srv.started })
  const card = page.locator('[data-welcome-card]')
  const rows = card.locator('[data-resume-row]')
  await expect(rows).toHaveCount(3, { timeout: LONG_MS })
  expect(await rows.evaluateAll((els) => els.map((e) => e.getAttribute('data-resume-row')))).toEqual([ids[4], ids[3], ids[2]])
  // Exited holds the same rows, folded as the person keeps it: one line with its count and a mark for each.
  const exited = exitedOf(page)
  await expect(exited).toHaveAttribute('data-folded', 'true')
  await expect(exited.locator('[data-section-count]')).toHaveText('· 3')
  await expect(exited.locator('[data-section-preview] [data-status-mark="exited"]')).toHaveCount(3)

  // One resumed from the start screen: the start screen is gone, the session's page is open.
  await rows.first().locator('[data-resume-button]').click()
  const first = page.getByRole('dialog', { name: 'Resume ended 5?' })
  await first.locator('[data-resume-yes]').click()
  const made = await onSession(page, ids)
  // Its page says it: a single resume says nothing on the line (#1270).
  await expect(onLine(page, 'ended 5 resumed')).toHaveCount(0)

  // On its page Exited is still folded, and holds the others: the next ended one has taken the resumed one's place.
  await expect(exited.locator('[data-section-count]')).toHaveText('· 3')
  await unfold(exited)
  await expect.poll(() => keptIds(exited)).toEqual([ids[3], ids[2], ids[1]])
  const row = exited.locator(`[data-sidebar-row="h:${ids[3]}"]`)
  await expect(row.locator('[data-row-name]')).toHaveText('ended 4')
  await expect(row.locator('[data-status-mark="exited"]')).toHaveCount(1)
  await expect(row.locator('[data-row-initials]')).toHaveText('CC')
  await expect(row.locator('[data-row-exit-line]')).toHaveText(/^ended (just now|\d+m ago)$/)
  // The folder is the row's tooltip.
  await expect(row.locator('a')).toHaveAttribute('title', srv.repo.replace(/^\/(?:home|Users)\/[^/]+/, '~'))
  for (const id of [ids[3], ids[2], ids[1]]) await expect(exited.locator(`[data-sidebar-row="h:${id}"] [data-kept-resume]`)).toHaveAccessibleName('Resume')
  await uncut(exited.locator('[data-row-kind="kept"] [data-row-name]'))
  const link = exited.locator('[data-sidebar-ended-all]')
  await expect(link).toHaveText('All 4 ended sessions')

  // J and K move between the kept rows; a kept row has no hover actions and no menu.
  await row.locator('a').focus()
  await page.keyboard.press('j')
  await expect(exited.locator(`[data-sidebar-row="h:${ids[2]}"]`)).toHaveAttribute('data-row-focused', '')
  await page.keyboard.press('k')
  await expect(row).toHaveAttribute('data-row-focused', '')
  await expect(row.locator('[data-row-actions], [data-row-more]')).toHaveCount(0)

  // The link opens History's sessions.
  await link.click()
  await page.waitForURL((u) => u.pathname === '/history' && u.searchParams.get('q') === 'kind:session', { timeout: STEP_MS })
  await page.goBack()
  await page.waitForURL((u) => u.pathname === `/sessions/${made}`, { timeout: STEP_MS })

  // Resume on a kept row asks first: Keep it starts nothing.
  const resume = exited.locator(`[data-sidebar-row="h:${ids[3]}"] [data-kept-resume]`)
  await resume.click()
  const ask = page.getByRole('dialog', { name: 'Resume ended 4?' })
  await ask.locator('[data-resume-keep]').click()
  await expect(ask).toHaveCount(0)
  expect((await srv.api.ok<{ sessions: Session[] }>('GET', '/api/sessions')).sessions.map((s) => s.id), 'nothing more started').toEqual([made])
  // Resume: the new session's page; the row leaves, and the next ended session takes its place, the link with it.
  await resume.click()
  await ask.locator('[data-resume-yes]').click()
  const second = await onSession(page, [...ids, made])
  await expect(onLine(page, 'ended 4 resumed')).toHaveCount(0)
  await expect.poll(() => keptIds(exited)).toEqual([ids[2], ids[1], ids[0]])
  await expect(link).toHaveCount(0)
  expect((await srv.api.session(second)).resumedFrom).toBe(ids[3])

  // A press on a row opens its record, and the row is the page's.
  await exited.locator(`[data-sidebar-row="h:${ids[2]}"] a`).click()
  await page.waitForURL((u) => u.pathname === `/history/sessions/${ids[2]}`, { timeout: STEP_MS })
  await expect(exited.locator(`[data-sidebar-row="h:${ids[2]}"] a`)).toHaveAttribute('aria-current', 'page')
  await page.context().close()
})

test('Resume all asks once, naming the sessions, leaves out one whose end was not seen, and says one line; the home opens one', async ({ browser }) => {
  budget(START_WAIT_MS)
  srv = await ownServer('ended-sessions-all')
  const ids = await endedInTurn(browser, srv, 'all', 2)
  // A third ended while the server was down: its record has no end, and the next start finds it lost.
  const { id: lost, page: running } = await withTurn(browser, srv, 'all lost')
  await running.context().close()
  await written(srv, lost, false)
  await again(srv, [...ids, lost])

  budget(14 * STEP_MS)
  const page = await dayPage(browser, { width: 1440, height: 900, path: '/', server: srv.started })
  const card = page.locator('[data-welcome-card]')
  await expect(card.locator('[data-resume-row]')).toHaveCount(3, { timeout: LONG_MS })
  await expect(card.locator(`[data-resume-row="${lost}"] [data-resume-button]`)).toHaveText('Resume…')
  const all = card.locator('[data-resume-every]')
  await expect(all).toHaveText('Resume all')
  // In the heading's line, at its right.
  const [head, button] = [(await card.getByText('Pick up where you left off').boundingBox())!, (await all.boundingBox())!]
  expect(Math.abs(head.y + head.height / 2 - (button.y + button.height / 2)), 'Resume all on the heading\'s line').toBeLessThanOrEqual(button.height / 2)
  await inside(all, card)

  await all.click()
  const ask = page.getByRole('dialog', { name: 'Resume 2 sessions?' })
  await expect(ask.locator('[data-resume-names] li')).toHaveText(['all 2', 'all 1'])
  await ask.locator('[data-resume-keep]').click()
  await expect(ask).toHaveCount(0)
  expect((await srv.api.ok<{ sessions: Session[] }>('GET', '/api/sessions')).sessions, 'nothing started').toEqual([])
  await all.click()
  await ask.locator('[data-resume-yes]').click()
  await expect(exactlyOnLine(page, '2 sessions resumed')).toBeVisible({ timeout: LONG_MS })
  // The home opens one of them by its own rule; both run, each naming the record it resumed.
  const opened = await onSession(page, [...ids, lost])
  const listed = (await srv.api.ok<{ sessions: Session[] }>('GET', '/api/sessions')).sessions
  expect(listed.map((s) => s.resumedFrom).sort()).toEqual([...ids].sort())
  expect(listed.map((s) => s.id)).toContain(opened)
  // The one whose end was not seen is still under Exited, with its own Resume….
  const exited = exitedOf(page)
  await unfold(exited)
  await expect.poll(() => keptIds(exited)).toEqual([lost])
  await expect(exited.locator(`[data-sidebar-row="h:${lost}"] [data-kept-resume]`)).toHaveAccessibleName('Resume…')
  await page.context().close()
})

test("on a phone the list's Exited keeps the rows, each Resume and the link a target to tap; a resumed row leaves and the next takes its place", async ({ browser }) => {
  budget(START_WAIT_MS)
  srv = await ownServer('ended-sessions-phone')
  const ids = await endedInTurn(browser, srv, 'phone', 4)
  await again(srv, ids)

  budget(12 * STEP_MS)
  const page = await dayPage(browser, { width: 390, height: 844, touch: true, path: '/sessions', server: srv.started })
  await expect(page.locator('[data-welcome-card] [data-resume-row]')).toHaveCount(3, { timeout: LONG_MS })
  const exited = exitedOf(page, 'page')
  await expect(exited.locator('[data-section-count]')).toHaveText('· 3')
  await exited.scrollIntoViewIfNeeded()
  await unfold(exited)
  await expect.poll(() => keptIds(exited)).toEqual([ids[3], ids[2], ids[1]])
  const link = exited.locator('[data-sidebar-ended-all]')
  await expect(link).toHaveText('All 4 ended sessions')
  await link.scrollIntoViewIfNeeded()
  await tapTarget(exited.locator('[data-kept-resume]'))
  await expect.poll(async () => (await link.boundingBox())?.height ?? 0, { message: 'the link is a line to tap' }).toBeGreaterThanOrEqual(44 - 0.5)
  await inside(exited.locator('[data-row-kind="kept"]'), exited)

  const resume = exited.locator(`[data-sidebar-row="h:${ids[3]}"] [data-kept-resume]`)
  await resume.scrollIntoViewIfNeeded()
  await resume.tap()
  await page.getByRole('dialog', { name: 'Resume phone 4?' }).locator('[data-resume-yes]').tap()
  const made = await onSession(page, ids)
  await page.goBack()
  await page.waitForURL((u) => u.pathname === '/sessions', { timeout: STEP_MS })
  // Back on the list: it runs, it has left Exited, and the next ended session took its place.
  await expect(exited).toHaveAttribute('data-folded', 'false')
  await expect.poll(() => keptIds(exited)).toEqual([ids[2], ids[1], ids[0]])
  await expect(link).toHaveCount(0)

  // Stopped, it is Exited's own row again, above the kept ones: its Resume is a target of the kept rows' size, one size in one section.
  await srv.api.stopSession(made)
  const own = exited.locator(`[data-sidebar-row="s:${made}"]`)
  await expect(own).toBeVisible({ timeout: STEP_MS })
  const ownResume = own.locator('[data-resume]')
  await ownResume.scrollIntoViewIfNeeded()
  await tapTarget(ownResume)
  const [a, b] = [(await ownResume.boundingBox())!, (await exited.locator('[data-kept-resume]').first().boundingBox())!]
  expect([a.width, a.height], "the own row's Resume as big as a kept row's").toEqual([b.width, b.height])

  // Its actions stand clear of that Resume: with the bar shown and at rest, More and Resume do not meet, More is whole in the row,
  // and a press on More's centre opens its menu, never a resume.
  const more = own.locator('[data-row-more]')
  await more.focus()
  const bar = own.locator('[data-row-actions]')
  await expect(bar).toHaveCSS('opacity', '1')
  await expect.poll(() => bar.evaluate((el) => el.getAnimations({ subtree: true }).filter((x) => x.playState === 'running').length)).toBe(0)
  const [m, r] = [(await more.boundingBox())!, (await ownResume.boundingBox())!]
  expect(m.x + m.width, 'More ends before Resume begins').toBeLessThanOrEqual(r.x)
  await inside(more, own)
  await page.touchscreen.tap(m.x + m.width / 2, m.y + m.height / 2)
  await expect(page.getByRole('menu')).toBeVisible()
  expect((await srv.api.ok<{ sessions: Session[] }>('GET', '/api/sessions')).sessions.map((s) => s.id), 'nothing resumed').toEqual([made])
  expect(new URL(page.url()).pathname).toBe('/sessions')
  await page.context().close()
})
