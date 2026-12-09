import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import type { Locator, Page } from '@playwright/test'
import { atRest, DAILY, dayPage, expect, test, type Api, type Session } from './fixtures'
import { BOX_SLACK, noSideways, TAP_MIN, tapTarget } from './layout'
import { earlierEntry, lineRow, onLine, openEarlier } from './line'

// The line at the foot of the page (#1270, docs/design/system.md, Saying what happened): one row under the page, its height kept all
// day, which says what no screen shows in place. The everyday loop at the owner's three sizes in both themes (a Copy's word passing
// at the row's end; a reply that was not sent holding the line in amber across a move to another page, through a Copy, until
// Dismiss; an agent's link standing with Open, behind Earlier at the next word, and Earlier's Open opening it; Earlier by press and
// by \, the newest last, closed by Escape with the focus back); nothing on the page moving and nothing covering Send while a word, a
// failure and a message with a button are said; the terminal giving up one row, never two; the row at rest; a phone; a dialog and
// a slideover drawing the row at their own foot; the live parts; and the line emptied when the window's credentials change. Each
// waits on the thing itself: a word's five seconds end in an expect whose bound is above them. Sessions are made on the shared
// server (the seeded day is read-only), each ended after its test.

const made: string[] = []
test.afterEach(async ({ api }) => {
  for (const id of made.splice(0)) await api.stopSession(id)
})

/** Past a word's five seconds, with room for a loaded machine: a word's leaving is waited on with this bound. */
const WORD_GONE_MS = 15_000

async function launch(api: Api, root: string, name: string): Promise<Session> {
  const cwd = join(root, 'line-spec', name)
  mkdirSync(cwd, { recursive: true })
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name, cwd })
  made.push(s.id)
  return s
}

/** A session waiting on a question, its page open and its terminal connected. */
async function asking(page: Page, api: Api, s: Session): Promise<Locator> {
  await api.ok('POST', `/api/sessions/${s.id}/attention`, { state: 'needs_input', message: 'Which branch?' })
  const bar = page.locator('[data-quick-reply]')
  await expect(bar).toContainText('Which branch?', { timeout: 30_000 })
  return bar
}

async function connected(page: Page) {
  await expect(page.locator('[data-transport-state="open"]').first()).toBeAttached({ timeout: 30_000 })
}

/** The session's More menu: Copy session id, a Copy with no description (a word Earlier does not list). */
async function copySessionId(page: Page) {
  await page.locator('[data-more-button]').first().click()
  await page.getByRole('menuitem', { name: 'Copy session id' }).click()
  await expect(page.getByRole('menu')).toHaveCount(0)
}

/** A reply past the control bound: refused by the page, a failure that holds the line. */
async function replyNotSent(page: Page, bar: Locator) {
  const field = bar.locator('input')
  await field.fill('"'.repeat(4096))
  await field.press('Enter')
  await expect(onLine(page, 'Not sent')).toBeVisible({ timeout: 15_000 })
}

/** Types a line into the session's terminal. */
async function typeLine(page: Page, line: string) {
  await page.locator('.terminal-host .xterm-helper-textarea').first().focus()
  await page.keyboard.type(line)
  await page.keyboard.press('Enter')
}

const SIZES = [
  { name: '2000 x 810', ...DAILY, touch: false },
  { name: '1440 x 900', width: 1440, height: 900, touch: false },
  { name: '390 x 844', width: 390, height: 844, touch: true },
]

for (const size of SIZES) {
  for (const theme of ['dark', 'light'] as const) {
    test(`the everyday loop at ${size.name}, ${theme}`, async ({ browser, api, state }) => {
      test.setTimeout(240_000)
      const s = await launch(api, state.root, `line-loop-${size.width}-${theme}`)
      const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}`, width: size.width, height: size.height, touch: size.touch, theme })
      await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
      // The link Open opens is answered here: nothing leaves the machine.
      await page.context().route('https://example.test/**', (r) => r.fulfill({ status: 200, contentType: 'text/html', body: '<p>e2e</p>' }))
      await connected(page)
      const bar = await asking(page, api, s)
      const row = lineRow(page)
      // At rest: nothing said yet, no Earlier.
      await expect(row.locator('[data-line-earlier]')).toHaveCount(0)

      // A Copy: its word at the row's end, gone after its time.
      await copySessionId(page)
      const copied = row.locator('[data-line-word]').filter({ hasText: 'Session id copied' })
      await expect(copied).toBeVisible()
      const rowBox = (await row.boundingBox())!
      const wordBox = (await copied.boundingBox())!
      expect(wordBox.x + wordBox.width, "the word is at the row's end").toBeGreaterThan(rowBox.x + rowBox.width / 2)
      await expect(copied).toHaveCount(0, { timeout: WORD_GONE_MS })

      // A reply that was not sent holds the line in amber, across a move to another page and back, and through a Copy.
      await replyNotSent(page, bar)
      const failure = row.locator('[data-line-left="failure"]')
      await expect(failure).toContainText('Not sent')
      await expect(row).toHaveClass(/\bborder-warning\b/)
      // Moved to the Yard in the app (a reload is a new window, which empties the line) and back.
      await page.locator(size.touch ? '[data-bottom-tab="yard"]' : '#dashboard-sidebar-main [data-sidebar-tile="yard"]').click()
      await expect(page).toHaveURL(/\/yard$/)
      await expect(row.locator('[data-line-left="failure"]')).toContainText('Not sent')
      await page.goBack()
      await expect(page).toHaveURL(new RegExp(`/sessions/${s.id}$`))
      await connected(page)
      await expect(failure).toContainText('Not sent')
      await copySessionId(page)
      await expect(row.locator('[data-line-word]')).toContainText('Session id copied')
      await expect(failure).toContainText('Not sent')
      // Beside the failure the word keeps room for its mark and a short word, on a phone's narrow row too, and the failure's title
      // stays whole: the description is what gives way.
      const beside = (await row.locator('[data-line-word]').boundingBox())!
      expect(beside.width, 'the word beside a failure keeps 80 px at the least').toBeGreaterThanOrEqual(80 - BOX_SLACK)
      const title = failure.locator('[data-line-text] span').first()
      expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1), "the failure's title is not cut").toBe(true)
      await failure.getByRole('button', { name: 'Dismiss' }).click()
      await expect(failure).toHaveCount(0)
      await expect(row).not.toHaveClass(/\bborder-warning\b/)

      // An agent's link stands with Open; at the next word it goes behind Earlier, whose Open opens it.
      const link = `https://example.test/line-${size.width}-${theme}`
      await typeLine(page, `stub open ${link}`)
      const offer = row.locator('[data-line-left="button"]').filter({ hasText: 'opened a link' })
      await expect(offer).toBeVisible({ timeout: 30_000 })
      await expect(offer).toContainText(link)
      await expect(offer.getByRole('button', { name: 'Open' })).toBeVisible()
      await copySessionId(page)
      await expect(offer).toHaveCount(0)
      const list = await openEarlier(page)
      const entry = earlierEntry(page, 'opened a link')
      await expect(entry).toHaveCount(1)
      await expect(list.locator('li').last(), 'the newest is listed last').toContainText('opened a link')
      const popup = page.waitForEvent('popup')
      await entry.getByRole('button', { name: 'Open' }).click()
      const opened = await popup
      expect(opened.url()).toContain('example.test')
      await opened.close()
      await expect(page.locator('[data-line-panel]'), 'a press on its button closes the panel').toHaveCount(0)

      // Earlier by \ from a button, the focus on its newest entry's button, and back on that button at Escape.
      const share = page.locator('[data-line-earlier]').first()
      await share.focus()
      await page.keyboard.press('\\')
      await expect(page.locator('[data-line-panel]')).toBeVisible()
      await expect.poll(() => page.evaluate(() => !!document.activeElement?.closest('[data-line-panel] li:last-child'))).toBe(true)
      await page.keyboard.press('Escape')
      await expect(page.locator('[data-line-panel]')).toHaveCount(0)
      await expect(share).toBeFocused()
      await noSideways(page)
    })
  }
}

/**
 * The boxes that must not move, read at rest: Send, the terminal's pane and the page's header. A box not drawn at the moment of the
 * read (the reply bar drawn again for a question that came back) reads null, for a poll to read again.
 */
async function boxes(page: Page) {
  const send = page.locator('[data-quick-reply] button[type="submit"]')
  const pane = page.locator('[data-session-agent]')
  const header = page.locator('[data-session-bar]').first()
  await atRest(send)
  const read = async (l: Locator) => {
    const b = await l.boundingBox()
    return b && { x: b.x, y: b.y, width: b.width, height: b.height }
  }
  return { send: await read(send), pane: await read(pane), header: await read(header) }
}

test('nothing on the page moves and nothing covers Send while a word, a failure and a message with a button are said', async ({ browser, api, state }) => {
  test.setTimeout(180_000)
  const s = await launch(api, state.root, 'line-still')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}` })
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
  await connected(page)
  const bar = await asking(page, api, s)
  const row = lineRow(page)
  const before = await boxes(page)
  expect(Object.values(before).every(Boolean), 'Send, the pane and the header are drawn').toBe(true)
  const covers = async () => {
    const r = (await row.boundingBox())!
    const send = before.send!
    expect(r.y, 'the row starts under Send').toBeGreaterThanOrEqual(send.y + send.height - BOX_SLACK)
    expect(r.y, "the row starts under the terminal's pane").toBeGreaterThanOrEqual(before.pane!.y + before.pane!.height - BOX_SLACK)
    const atSend = await page.evaluate(({ x, y }) => !!document.elementFromPoint(x, y)?.closest('[data-quick-reply] button[type="submit"]'), { x: send.x + send.width / 2, y: send.y + send.height / 2 })
    expect(atSend, "Send is the element at Send's centre").toBe(true)
  }
  // A word.
  await copySessionId(page)
  await expect(row.locator('[data-line-word]')).toBeVisible()
  expect(await boxes(page)).toEqual(before)
  await covers()
  // A message with a button: another session's agent opens a link, typed into its terminal from another window, and this window
  // offers it (the question here stays, untouched).
  const other = await launch(api, state.root, 'line-still-other')
  const elsewhere = await dayPage(browser, { server: state, path: `/sessions/${other.id}` })
  await connected(elsewhere)
  await typeLine(elsewhere, 'stub open https://example.test/line-still')
  await expect(row.locator('[data-line-left="button"]')).toBeVisible({ timeout: 30_000 })
  await elsewhere.close()
  expect(await boxes(page)).toEqual(before)
  await covers()
  // A failure, over the message with a button.
  await replyNotSent(page, bar)
  await expect(row.locator('[data-line-left="failure"]')).toBeVisible()
  expect(await boxes(page)).toEqual(before)
  await covers()
  await expect(row.locator('[data-line-word]')).toHaveCount(0, { timeout: WORD_GONE_MS })
  expect(await boxes(page)).toEqual(before)
})

/** The terminal's rows as its host says after the fit pass: the same on two reads an interval apart, once the page has fitted. */
async function settledRows(page: Page): Promise<{ rows: number; passes: number }> {
  const host = page.locator('.terminal-host').first()
  let seen = ''
  let now = { rows: 0, passes: 0 }
  await expect
    .poll(
      async () => {
        now = await host.evaluate((h) => ({ rows: Number(h.dataset.rows ?? 0), passes: Number(h.dataset.fitPasses ?? 0) }))
        const key = `${now.rows} ${now.passes}`
        const held = now.rows > 0 && now.passes > 0 && key === seen
        seen = key
        return held
      },
      { timeout: 15_000, intervals: [250], message: "the terminal's rows settle" },
    )
    .toBe(true)
  return now
}

for (const [size, rows] of [
  [DAILY, 40],
  [{ width: 1440, height: 900 }, 46],
] as const) {
  test(`the terminal gives up one row to the line, never two, at ${size.width} x ${size.height}`, async ({ browser, api, state }) => {
    test.setTimeout(120_000)
    const s = await launch(api, state.root, `line-rows-${size.width}`)
    const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}`, width: size.width, height: size.height })
    await connected(page)
    const before = await settledRows(page)
    expect(before.rows, 'a session with no file open, at 100 %').toBe(rows)
    // The page as it was before the line: no row, and the 12 px the column kept under the pane given back. The terminal had one row
    // more, never two (the line costs it 29 - 12 = 17 px, never under a row's height).
    await page.addStyleTag({ content: '[data-line="page"] { display: none !important } [data-editor-column] { padding-bottom: 12px !important }' })
    await expect.poll(async () => (await settledRows(page)).passes > before.passes, { timeout: 15_000, message: 'a fit pass after the row went' }).toBe(true)
    expect((await settledRows(page)).rows).toBe(rows + 1)
  })
}

test('at rest the row is 29 px tall and holds nothing; it is as tall with a failure on it', async ({ browser, api, state }) => {
  const s = await launch(api, state.root, 'line-rest')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}` })
  await connected(page)
  const bar = await asking(page, api, s)
  const row = lineRow(page)
  expect((await row.boundingBox())!.height).toBe(29)
  expect((await row.innerText()).trim()).toBe('')
  // Under the pane the row draws no hairline; elsewhere its hairline is the border's tone.
  await expect(row).toHaveClass(/\bborder-transparent\b/)
  await replyNotSent(page, bar)
  expect((await row.boundingBox())!.height).toBe(29)
  // Off the session's page, where the row draws its hairline, a failure's edge is amber all the same.
  await page.locator('#dashboard-sidebar-main [data-sidebar-tile="yard"]').click()
  await expect(page).toHaveURL(/\/yard$/)
  await expect(row).not.toHaveClass(/\bborder-transparent\b/)
  await expect(row).toHaveClass(/\bborder-warning\b/)
  expect((await row.boundingBox())!.height).toBe(29)
})

test('on a phone the row is 44 px, above the bottom bar; Dismiss is at least 44 x 44; nothing runs sideways', async ({ browser, api, state }) => {
  const s = await launch(api, state.root, 'line-phone')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}`, width: 390, height: 844, touch: true })
  await connected(page)
  const bar = await asking(page, api, s)
  const row = lineRow(page)
  expect((await row.boundingBox())!.height).toBe(44)
  const barTop = (await page.locator('[data-bottom-bar]').boundingBox())!.y
  const r = (await row.boundingBox())!
  expect(Math.abs(r.y + r.height - barTop), 'the row stands right above the bottom bar').toBeLessThanOrEqual(BOX_SLACK)
  await replyNotSent(page, bar)
  expect((await row.boundingBox())!.height).toBe(44)
  await tapTarget(row.locator('[data-line-dismiss]'))
  const d = (await row.locator('[data-line-dismiss]').boundingBox())!
  expect(Math.min(d.width, d.height)).toBeGreaterThanOrEqual(TAP_MIN - BOX_SLACK)
  await noSideways(page)
})

test("a failed Copy in the Share dialog is said at the dialog's foot; closed, the page's row holds it and Earlier lists it once", async ({ browser, api, state }) => {
  test.setTimeout(120_000)
  const s = await launch(api, state.root, 'line-dialog')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}` })
  await connected(page)
  await page.getByRole('button', { name: 'Share', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.locator('[data-share-copy]').click()
  const inDialog = dialog.locator('[data-line="dialog"]')
  await expect(inDialog.locator('[data-line-left="failure"]')).toContainText('Copy failed')
  // The dialog's row is its last row, and Tab reaches its Dismiss.
  expect(await inDialog.evaluate((el) => el === el.parentElement?.lastElementChild)).toBe(true)
  const dismiss = inDialog.locator('[data-line-dismiss]')
  let reached = false
  for (let i = 0; i < 40 && !reached; i++) {
    await page.keyboard.press('Tab')
    reached = await dismiss.evaluate((el) => el === document.activeElement)
  }
  expect(reached, "Tab reaches the dialog's Dismiss").toBe(true)
  // Closed by its own close button: an Escape after the walk can meet a tooltip a button the walk passed still holds open.
  await dialog.locator('[data-slot="close"]').click()
  await expect(dialog).toHaveCount(0)
  await expect(lineRow(page).locator('[data-line-left="failure"]')).toContainText('Copy failed')
  await openEarlier(page)
  await expect(earlierEntry(page, 'Copy failed')).toHaveCount(1)
})

test("what is said from behind a slideover is said at the slideover's foot, its body giving up the row", async ({ browser, api, state }) => {
  test.setTimeout(120_000)
  const s = await launch(api, state.root, 'line-slideover')
  // Below xl the session's panel is a slideover.
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}?tab=session`, width: 1200, height: 900 })
  const sheet = page.getByRole('dialog')
  await expect(sheet.locator('[data-session-sheet]')).toBeVisible({ timeout: 30_000 })
  await expect(sheet.locator('[data-line]')).toHaveCount(0)
  const body = sheet.locator('[data-slot="body"]')
  // What the body holds: its box less its border (the dialog's divider above the row is the body's own border).
  const inner = () => body.evaluate((el) => el.clientHeight)
  const bodyBefore = await inner()
  // Another window of the workbench types into the terminal: the agent opens a link, and this window offers it.
  const other = await dayPage(browser, { server: state, path: `/sessions/${s.id}` })
  await connected(other)
  await typeLine(other, 'stub open https://example.test/line-slideover')
  const row = sheet.locator('[data-line="dialog"]')
  await expect(row.locator('[data-line-left="button"]')).toContainText('opened a link', { timeout: 30_000 })
  await atRest(row)
  expect(bodyBefore - (await inner())).toBe(29)
  await other.close()
})

test('a failure is read in the alert part and a word in the status part; the focus stays where it was', async ({ browser, api, state }) => {
  const s = await launch(api, state.root, 'line-read')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}` })
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
  await connected(page)
  const bar = await asking(page, api, s)
  const row = lineRow(page)
  await expect(row.locator('[role="alert"]')).toHaveText('')
  await expect(row.locator('[role="status"]')).toHaveText('')
  const field = bar.locator('input')
  await field.fill('"'.repeat(4096))
  await field.press('Enter')
  await expect(row.locator('[role="alert"]')).toContainText('Not sent')
  await expect(field).toBeFocused()
  await copySessionId(page)
  await expect(row.locator('[role="status"]')).toHaveText('Session id copied')
})

test("the line and Earlier are emptied when the window's credentials change", async ({ browser, api, state }) => {
  const s = await launch(api, state.root, 'line-hands')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}` })
  await connected(page)
  const bar = await asking(page, api, s)
  await replyNotSent(page, bar)
  const row = lineRow(page)
  await expect(row.locator('[data-line-earlier]')).toHaveCount(1)
  // Another token, set from the menu over the working app (no reload): the page to connect, the line hidden under it; then another
  // person connects in this window with the server's token.
  await page.locator('#dashboard-sidebar-main [data-header-account]').click()
  await page.getByRole('menuitem', { name: /Workbench token/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Workbench token' })
  await dialog.getByPlaceholder('paste the workbench token').fill('not-the-workbench-token')
  await dialog.getByRole('button', { name: 'Save' }).click()
  const ask = page.locator('[data-connect-page]')
  await expect(ask).toBeVisible({ timeout: 30_000 })
  await ask.getByPlaceholder('paste the workbench token').fill(state.token)
  await ask.getByRole('button', { name: 'Connect' }).click()
  await expect(ask).toHaveCount(0, { timeout: 30_000 })
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: 30_000 })
  await expect(row.locator('[data-line-left]')).toHaveCount(0)
  await expect(row.locator('[data-line-earlier]')).toHaveCount(0)
})
