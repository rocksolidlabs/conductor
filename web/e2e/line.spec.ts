import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { BAR_WORDS_PX, ROOM_PX } from '../app/utils/line'
import type { Locator, Page } from '@playwright/test'
import { atRest, DAILY, dayPage, expect, test, type Api, type Session } from './fixtures'
import { BOX_SLACK, noSideways, TAP_MIN, tapTarget } from './layout'
import { copySessionId, earlierEntry, lineRow, onLine, openEarlier } from './line'

// The line at the foot of the page (#1270, docs/design/system.md, Saying what happened) and the bar it is on a page of the wide
// layout (#1385, The bar at the foot): one row under the page, its height kept all day, which says what no screen shows in place.
// The bar's order, height, keys and presses, and Earlier before anything was said; the bar on a touch screen and on a narrow row;
// a touch screen's line below the wide layout as it was, and a narrow window with a mouse, which keeps the bar. The everyday loop at the owner's three sizes in both themes (a Copy's word passing; a reply that was not sent holding the line in amber across a move to another page, through a Copy, until
// Dismiss; an agent's link standing with Open, behind Earlier at the next word, and Earlier's Open opening it; Earlier by press and
// by \, the newest last, closed by Escape with the focus back); nothing on the page moving and nothing covering Send while a word, a
// failure and a message with a button are said; the terminal giving up one row or two, never more; the row at rest; a phone; a dialog and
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

/**
 * What stands at rest in a bar `row` px wide: its presses, with their words from BAR_WORDS_PX and their mark and keys alone under it, and
 * what the machine has left (#1490), here of any size, from ROOM_PX.
 */
const standing = (row: number) => [
  row >= BAR_WORDS_PX ? /^\s*Earlier\s*\\\s*$/ : '',
  ...(row >= ROOM_PX ? [/^Free: \S+ [GM]B disk, \S+ [GM]B RAM/] : []),
  row >= BAR_WORDS_PX ? /^\s*Commands\s*Ctrl\s*K\s*$/i : /^\s*Ctrl\s*K\s*$/i,
  row >= BAR_WORDS_PX ? /^\s*Shortcuts\s*\?\s*$/ : '?',
]
/** The sidebar beside the row, in a window of the wide layout: its 280 px and a part of one more. */
const SIDEBAR = 281

/** Earlier's one line before anything was said in the window (#1385). */
const NOTHING_YET = 'What just happened is kept here from now on, with its time.'

for (const size of SIZES.filter((z) => !z.touch)) {
  for (const theme of ['dark', 'light'] as const) {
    test(`a page's bar at ${size.name}, ${theme}: Earlier, then Commands and Shortcuts at the right end, each with its key and its press`, async ({ browser, state }) => {
      const page = await dayPage(browser, { server: state, path: '/agents', width: size.width, height: size.height, theme })
      const row = lineRow(page)
      const [earlier, commands, shortcuts] = ['earlier', 'commands', 'shortcuts'].map((w) => row.locator(`[data-line-${w}]`))
      await atRest(shortcuts!)
      await expect(row.locator('button')).toHaveText(standing(size.width - SIDEBAR))
      await expect(earlier!, 'never dimmed').toBeEnabled()
      const [r, e, c, s] = (await Promise.all([row, earlier!, commands!, shortcuts!].map((l) => l.boundingBox()))).map((b) => b!)
      expect(r!.height).toBe(40)
      expect(r!.y + r!.height, "the bar is the window's foot").toBeCloseTo(size.height, 0)
      expect(e!.x - r!.x, 'Earlier at the left').toBeLessThan(32)
      expect(c!.x, 'Commands in the right half').toBeGreaterThan(r!.x + r!.width / 2)
      expect(s!.x, 'Shortcuts right of Commands').toBeGreaterThanOrEqual(c!.x + c!.width)
      expect(r!.x + r!.width - (s!.x + s!.width), 'Shortcuts at the right end').toBeLessThan(32)

      // Earlier before anything was said, by its press and by its key: one line, the focus in it, and back at Escape.
      const list = await openEarlier(page)
      await expect(list).toHaveText(NOTHING_YET)
      await expect(list).toBeFocused()
      await page.keyboard.press('Escape')
      await expect(list).toHaveCount(0)
      await expect(earlier!).toBeFocused()
      await page.keyboard.press('\\')
      await expect(page.locator('[data-line-panel]')).toHaveText(NOTHING_YET)
      await page.keyboard.press('\\')
      await expect(page.locator('[data-line-panel]')).toHaveCount(0)

      // Commands opens the menu one types into, Shortcuts the list of keys.
      await commands!.click()
      await expect(page.locator('[data-palette]')).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(page.locator('[data-palette]')).toHaveCount(0)
      await shortcuts!.click()
      await expect(page.locator('[data-shortcuts]')).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(page.locator('[data-shortcuts]')).toHaveCount(0)
      await noSideways(page)
    })
  }
}

test("Commands shows a Mac's key on a Mac", async ({ browser, state }) => {
  const page = await dayPage(browser, { server: state, path: '/agents', width: BAR_WORDS_PX + SIDEBAR })
  await page.context().addInitScript(() => Object.defineProperty(navigator, 'platform', { get: () => 'MacIntel' }))
  await page.context().addInitScript(() => Object.defineProperty(navigator, 'userAgent', { get: () => 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)' }))
  await page.reload()
  await expect(lineRow(page).locator('[data-line-commands]')).toHaveText(/^\s*Commands\s*⌘\s*K\s*$/)
})

test('on a touch screen as wide as the wide layout the bar is 44 px, Commands its word without a key, and there is no Shortcuts', async ({ browser, state }) => {
  const page = await dayPage(browser, { server: state, path: '/agents', width: 1180, height: 820, touch: true })
  const row = lineRow(page)
  const commands = row.locator('[data-line-commands]')
  await expect(commands).toHaveText('Commands')
  // The row beside the sidebar has no room for Earlier's word (BAR_WORDS_PX): its mark, and its name.
  await expect(row.getByRole('button', { name: 'Earlier', exact: true })).toHaveText('')
  await expect(row.locator('[data-line-shortcuts]')).toHaveCount(0)
  await expect(row.locator('kbd')).toHaveCount(0)
  expect((await row.boundingBox())!.height).toBe(44)
  await tapTarget(row.locator('button'))
  // A row under 640 px keeps the word.
  await page.addStyleTag({ content: '[data-page-column] { flex: none !important; width: 600px !important }' })
  await expect(row).toHaveAttribute('data-line-narrow', '')
  await expect(commands).toHaveText('Commands')
  await commands.tap()
  await expect(page.locator('[data-palette]')).toBeVisible()
})

test("a bar under 640 px shows the two presses' keys alone, their words as names and tooltips, and Earlier its mark alone", async ({ browser, state }) => {
  const page = await dayPage(browser, { server: state, path: '/agents', width: BAR_WORDS_PX + SIDEBAR })
  const row = lineRow(page)
  await expect(row.locator('[data-line-commands]')).toContainText('Commands')
  await page.addStyleTag({ content: '[data-page-column] { flex: none !important; width: 600px !important }' })
  await expect(row).toHaveAttribute('data-line-narrow', '')
  await expect(row.locator('button')).toHaveText(standing(600))
  for (const name of ['Earlier', 'Commands', 'Shortcuts']) {
    await row.getByRole('button', { name, exact: true }).hover()
    await expect(page.getByRole('tooltip', { name, includeHidden: true })).toHaveCount(1)
    // Off it, and its tooltip gone, before the next is asked for.
    await page.mouse.move(700, 300)
    await expect(page.getByRole('tooltip', { includeHidden: true })).toHaveCount(0)
  }
  expect((await row.boundingBox())!.height).toBe(40)
  await row.getByRole('button', { name: 'Shortcuts', exact: true }).click()
  await expect(page.locator('[data-shortcuts]')).toBeVisible()
})

// The Roundhouse's plain keys are Enter (into the terminal) and Space (the rotation): the bar's buttons keep their own.
for (const key of ['Enter', 'Space']) {
  test(`on the Roundhouse ${key} on each of the bar's buttons is that button's press`, async ({ browser, api, state }) => {
    // A session whose terminal the page's Enter would take the focus to.
    const s = await launch(api, state.root, `line-keys-${key.toLowerCase()}`)
    const page = await dayPage(browser, { server: state, path: '/roundhouse' })
    await expect(page.locator('.terminal-host .xterm-helper-textarea').first()).toBeAttached({ timeout: 30_000 })
    expect((await api.session(s.id)).status).toBe('running')
    const row = lineRow(page)
    for (const [press, opens] of [
      ['earlier', '[data-line-panel]'],
      ['commands', '[data-palette]'],
      ['shortcuts', '[data-shortcuts]'],
    ] as const) {
      await row.locator(`[data-line-${press}]`).focus()
      await page.keyboard.press(key)
      await expect(page.locator(opens), `${press}: opened`).toBeVisible()
      expect(await page.evaluate(() => !!document.activeElement?.closest('.terminal-host')), `${press}: the focus is not in a terminal`).toBe(false)
      await page.keyboard.press('Escape')
      await expect(page.locator(opens)).toHaveCount(0)
    }
  })
}

// The presses' words follow the row's width alone (BAR_WORDS_PX), beside the sidebar and below the wide layout.
test("the bar's presses show their words from the bound up, their mark and keys alone under it", async ({ browser, state }) => {
  const page = await dayPage(browser, { server: state, path: '/agents', width: BAR_WORDS_PX + SIDEBAR, height: 800 })
  const row = lineRow(page)
  for (const [window, words] of [
    [BAR_WORDS_PX + SIDEBAR, true],
    [BAR_WORDS_PX + SIDEBAR - 1, false],
    [1440, false],
    [1024, false],
    [1000, false],
  ] as const) {
    await page.setViewportSize({ width: window, height: 800 })
    const { width } = (await row.boundingBox())!
    expect(width >= BAR_WORDS_PX, `the row is ${width} px`).toBe(words)
    await expect(row.locator('button'), `a window ${window} px wide`).toHaveText(standing(width))
    for (const name of ['Earlier', 'Commands', 'Shortcuts']) await expect(row.getByRole('button', { name, exact: true })).toBeVisible()
  }
})

test('a page with no sidebar has the bar with Earlier, and neither Commands nor Shortcuts', async ({ browser, state }) => {
  const page = await dayPage(browser, { server: state, path: '/paste', ready: '[data-line="page"]' })
  const row = lineRow(page)
  await expect(row.locator('[data-line-earlier]')).toBeVisible()
  expect((await row.boundingBox())!.height).toBe(40)
  await expect(row.locator('[data-line-commands], [data-line-shortcuts]')).toHaveCount(0)
})

test('on a touch screen below the wide layout the line is as it was: 44 px, nothing at rest, its key opening nothing', async ({ browser, state }) => {
  const page = await dayPage(browser, { server: state, path: '/agents', width: 1000, height: 800, touch: true })
  const row = lineRow(page)
  await expect(page.locator('[data-bottom-bar]')).toBeVisible()
  expect((await row.boundingBox())!.height).toBe(44)
  await expect(row.locator('button')).toHaveCount(0)
  await page.keyboard.press('\\')
  // The press was taken: the next key's dialog opens, and Earlier did not.
  await page.keyboard.press('?')
  await expect(page.locator('[data-shortcuts]')).toBeVisible()
  await expect(page.locator('[data-line-panel]')).toHaveCount(0)
})

for (const width of [1000, 600]) {
  test(`with a mouse a window ${width} px wide keeps the bar, above the bottom tabs`, async ({ browser, state }) => {
    const page = await dayPage(browser, { server: state, path: '/agents', width, height: 800 })
    const row = lineRow(page)
    const presses = ['earlier', 'commands', 'shortcuts'].map((w) => row.locator(`[data-line-${w}]`))
    await atRest(presses[2]!)
    await expect(row.locator('button')).toHaveText(standing(width))
    for (const name of ['Earlier', 'Commands', 'Shortcuts']) await expect(row.getByRole('button', { name, exact: true })).toBeVisible()
    const [r, tabs, e, c, s] = (await Promise.all([row, page.locator('[data-bottom-bar]'), ...presses].map((l) => l.boundingBox()))).map((b) => b!)
    expect(r!.height).toBe(40)
    expect(Math.abs(r!.y + r!.height - tabs!.y), 'the bar stands right above the bottom tabs').toBeLessThanOrEqual(BOX_SLACK)
    expect(e!.x - r!.x, 'Earlier at the left').toBeLessThan(32)
    expect(c!.x, 'Commands in the right half').toBeGreaterThan(r!.x + r!.width / 2)
    expect(s!.x, 'Shortcuts right of Commands').toBeGreaterThanOrEqual(c!.x + c!.width)
    expect(r!.x + r!.width - (s!.x + s!.width), 'Shortcuts at the right end').toBeLessThan(32)
    for (const [i, opens] of ['[data-line-panel]', '[data-palette]', '[data-shortcuts]'].entries()) {
      for (const by of ['click', 'Enter', 'Space']) {
        if (by === 'click') await presses[i]!.click()
        else {
          await presses[i]!.focus()
          await page.keyboard.press(by)
        }
        await expect(page.locator(opens), `${opens} by ${by}`).toBeVisible()
        await page.keyboard.press('Escape')
        await expect(page.locator(opens)).toHaveCount(0)
      }
    }
    await page.keyboard.press('\\')
    await expect(page.locator('[data-line-panel]')).toHaveText(NOTHING_YET)
    await noSideways(page)
    expect(await page.evaluate(() => document.scrollingElement!.scrollHeight - window.innerHeight), 'the page has no scroll of its own').toBeLessThanOrEqual(0)
  })

  test(`with a mouse at ${width} px a session's pane and Send stay clear of the bar, and nothing moves when something is said`, async ({ browser, api, state }) => {
    const s = await launch(api, state.root, `line-narrow-${width}`)
    const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}`, width, height: 800 })
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
    await connected(page)
    const bar = await asking(page, api, s)
    const row = lineRow(page)
    const before = await boxes(page)
    const top = (await row.boundingBox())!.y
    expect(before.send!.y + before.send!.height, 'Send above the bar').toBeLessThanOrEqual(top + BOX_SLACK)
    expect(before.pane!.y + before.pane!.height, 'the pane above the bar').toBeLessThanOrEqual(top + BOX_SLACK)
    await replyNotSent(page, bar)
    await expect(row.locator('[data-line-left="failure"]').getByRole('button', { name: 'Dismiss' })).toBeVisible()
    await copySessionId(page)
    await expect(row.locator('[data-line-word]')).toBeVisible()
    expect((await row.boundingBox())!.height).toBe(40)
    expect(await boxes(page)).toEqual(before)
    // The failure's words give way (cut with an ellipsis), never the bar's presses.
    const [r, last] = [(await row.boundingBox())!, (await row.locator('[data-line-shortcuts]').boundingBox())!]
    expect(last.x + last.width, 'Shortcuts inside the bar').toBeLessThanOrEqual(r.x + r.width + BOX_SLACK)
    await row.locator('[data-line-dismiss]').click()
    await noSideways(page)
    expect(await page.evaluate(() => document.scrollingElement!.scrollHeight - window.innerHeight), 'the page has no scroll of its own').toBeLessThanOrEqual(0)
  })
}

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
      // At rest, nothing said yet: Earlier stands in a page's bar, and is not on a phone's line.
      await expect(row.locator('[data-line-earlier]')).toHaveCount(size.touch ? 0 : 1)

      // A Copy: its word beside Earlier in the bar, at the row's end on a phone; gone after its time.
      await copySessionId(page)
      const copied = row.locator('[data-line-word]').filter({ hasText: 'Session id copied' })
      await expect(copied).toBeVisible()
      const rowBox = (await row.boundingBox())!
      const wordBox = (await copied.boundingBox())!
      if (size.touch) expect(wordBox.x + wordBox.width, "the word is at the row's end").toBeGreaterThan(rowBox.x + rowBox.width / 2)
      else {
        const e = (await row.locator('[data-line-earlier]').boundingBox())!
        expect(wordBox.x, 'the word is right of Earlier').toBeGreaterThanOrEqual(e.x + e.width)
        expect(wordBox.x - (e.x + e.width), 'beside it').toBeLessThan(24)
      }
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

for (const [size, rows, cost] of [
  [DAILY, 40, 1],
  [{ width: 1440, height: 900 }, 45, 2],
] as const) {
  test(`the terminal gives up ${cost === 1 ? 'one row' : 'two rows'} to the bar, never more, at ${size.width} x ${size.height}`, async ({ browser, api, state }) => {
    test.setTimeout(120_000)
    const s = await launch(api, state.root, `line-rows-${size.width}`)
    const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}`, width: size.width, height: size.height })
    await connected(page)
    const before = await settledRows(page)
    expect(before.rows, 'a session with no file open, at 100 %').toBe(rows)
    // The page as it was before the line: no row, and the 12 px the column kept under the pane given back. The bar costs the
    // terminal 40 - 12 = 28 px, under two rows' height: one row or two, by what the window's height left over.
    await page.addStyleTag({ content: '[data-line="page"] { display: none !important } [data-editor-column] { padding-bottom: 12px !important }' })
    await expect.poll(async () => (await settledRows(page)).passes > before.passes, { timeout: 15_000, message: 'a fit pass after the row went' }).toBe(true)
    expect((await settledRows(page)).rows).toBe(rows + cost)
  })
}

test('at rest the bar is 40 px tall and says nothing; it is as tall with a failure on it', async ({ browser, api, state }) => {
  const s = await launch(api, state.root, 'line-rest')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}` })
  await connected(page)
  const bar = await asking(page, api, s)
  const row = lineRow(page)
  expect((await row.boundingBox())!.height).toBe(40)
  await expect(row.locator('[data-line-left], [data-line-word]')).toHaveCount(0)
  // Under the pane the row draws no hairline; elsewhere its hairline is the border's tone.
  await expect(row).toHaveClass(/\bborder-transparent\b/)
  await replyNotSent(page, bar)
  expect((await row.boundingBox())!.height).toBe(40)
  // Off the session's page, where the row draws its hairline, a failure's edge is amber all the same.
  await page.locator('#dashboard-sidebar-main [data-sidebar-tile="yard"]').click()
  await expect(page).toHaveURL(/\/yard$/)
  await expect(row).not.toHaveClass(/\bborder-transparent\b/)
  await expect(row).toHaveClass(/\bborder-warning\b/)
  expect((await row.boundingBox())!.height).toBe(40)
})

test('on a phone the row is 44 px, above the bottom bar; Dismiss is at least 44 x 44; nothing runs sideways', async ({ browser, api, state }) => {
  const s = await launch(api, state.root, 'line-phone')
  const page = await dayPage(browser, { server: state, path: `/sessions/${s.id}`, width: 390, height: 844, touch: true })
  await connected(page)
  const bar = await asking(page, api, s)
  const row = lineRow(page)
  expect((await row.boundingBox())!.height).toBe(44)
  // As it was (#1385): nothing on it at rest, no Earlier, no Commands, no Shortcuts.
  expect((await row.innerText()).trim()).toBe('')
  await expect(row.locator('button')).toHaveCount(0)
  const barTop = (await page.locator('[data-bottom-bar]').boundingBox())!.y
  const r = (await row.boundingBox())!
  expect(Math.abs(r.y + r.height - barTop), 'the row stands right above the bottom bar').toBeLessThanOrEqual(BOX_SLACK)
  await replyNotSent(page, bar)
  expect((await row.boundingBox())!.height).toBe(44)
  await expect(row.locator('[data-line-commands], [data-line-shortcuts]')).toHaveCount(0)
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
  // The line's own form whole (#1385): 29 px, Earlier at its end, no Commands and no Shortcuts.
  await atRest(inDialog)
  expect((await inDialog.boundingBox())!.height).toBe(29)
  await expect(inDialog.locator('[data-line-commands], [data-line-shortcuts]')).toHaveCount(0)
  const [left, earlier] = await Promise.all([inDialog.locator('[data-line-left]').boundingBox(), inDialog.locator('[data-line-earlier]').boundingBox()])
  expect(earlier!.x, 'Earlier after what stands').toBeGreaterThanOrEqual(left!.x + left!.width)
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
  // Earlier stands in the bar and holds nothing of what was said.
  await openEarlier(page)
  await expect(page.locator('[data-line-panel] [data-line-entry]')).toHaveCount(0)
  await expect(page.locator('[data-line-panel]')).toHaveText(NOTHING_YET)
})
