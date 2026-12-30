import type { Browser, Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, LONG_MS, openSession, readStub, release, say, STEP_MS, toChat, turnWith } from './chat-fixtures'
import type { OwnServer } from './own-server'

// The end of a chat kept in view (#1378), against the chat's stub on a server of the spec's own: a person at the end stays there
// whatever takes room from the talk or grows in it with no entry coming; one who reads further up is moved by nothing but a message of
// their own; and a chat drawn again after the terminal shows its newest.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-end')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const SIX = Array.from({ length: 6 }, (_, i) => `line ${i + 1}`).join('\n')
const view = (page: Page) => page.locator('[data-chat-view]')
const scroller = (page: Page) => view(page).locator('[data-chat-scroll]')
const box = (page: Page) => page.locator('[data-chat-box] textarea').first()
/** How far below the pane the talk's end lies. */
const below = (page: Page) => scroller(page).evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight))
const atEnd = (page: Page) => expect.poll(() => below(page)).toBeLessThanOrEqual(1)
const paneHeight = (page: Page) => scroller(page).evaluate((el) => el.clientHeight)
const place = (page: Page) => scroller(page).evaluate((el) => el.scrollTop)
const entries = async (page: Page) => Number(await view(page).getAttribute('data-chat-entries'))
const ended = (page: Page, text: string) => expect(turnWith(page, text)).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })

/** A chat whose talk is taller than its pane, on a page of its own. */
async function tall(browser: Browser, name: string, size: { width?: number; height?: number; touch?: boolean } = {}) {
  const { s, conv } = await launch(own.api, sessions, name, 'asker-proto')
  const page = await dayPage(browser, { server: own.started, ...size })
  const root = await openSession(page, s.id)
  await firstTurn(page, own.api, s.id)
  await toChat(own.api, s.id, root)
  for (const i of [1, 2]) {
    await say(page, `fibonacci ${i}`)
    budget(LONG_MS)
    await expect(view(page).locator('[data-chat-turn][data-turn-outcome="done"]').filter({ hasText: 'lru_cache' })).toHaveCount(i, { timeout: LONG_MS })
  }
  expect(await scroller(page).evaluate((el) => el.scrollHeight - el.clientHeight), 'the talk is taller than its pane').toBeGreaterThan(400)
  return { page, s, conv, root }
}

/** The person reads further up: where they stand, once the page holds it. */
async function readUp(page: Page): Promise<number> {
  await scroller(page).evaluate((el) => (el.scrollTop = Math.round((el.scrollHeight - el.clientHeight) / 2)))
  await expect.poll(() => below(page)).toBeGreaterThan(100)
  return place(page)
}

for (const size of [
  { width: 1440, height: 810 },
  { width: 390, height: 844, touch: true },
])
  test(`a person at the end stays there as the box grows, the page gets lower, a question comes and a file opens, at ${size.width}`, async ({ browser }) => {
    const { page, conv } = await tall(browser, `e2e chat end ${size.width}`, size)
    try {
      budget(16 * STEP_MS + 4 * LONG_MS)
      await say(page, 'edit please')
      await ended(page, 'stub chat: edit please')
      await say(page, 'hold the words')
      await expect.poll(() => readStub(own, conv, 'held'), { timeout: LONG_MS }).toContain('held')
      await atEnd(page)
      // Six lines typed while the turn is held, then its words.
      let was = await paneHeight(page)
      await box(page).fill(SIX)
      await expect.poll(() => paneHeight(page)).toBeLessThan(was - 60)
      await atEnd(page)
      release(own, conv)
      await ended(page, 'stub chat: hold the words')
      await atEnd(page)
      await box(page).fill('')
      await expect.poll(() => paneHeight(page)).toBeGreaterThan(was - 60)
      await atEnd(page)

      // The window made lower, and as it was.
      was = await paneHeight(page)
      await page.setViewportSize({ width: size.width, height: 500 })
      await expect.poll(() => paneHeight(page)).toBeLessThan(was - 100)
      await atEnd(page)
      await page.setViewportSize({ width: size.width, height: size.height })
      await expect.poll(() => paneHeight(page)).toBe(was)
      await atEnd(page)

      // A question, whole in view once it is read, its answers with it.
      await say(page, 'ask seven')
      const card = view(page).locator('[data-permission-question][data-permission-state="open"]')
      await expect(card.locator('[data-permission-whole]')).toContainText('echo line 6', { timeout: LONG_MS })
      await atEnd(page)
      for (const part of [card, card.locator('[data-permission-allow]'), card.locator('[data-permission-deny]')]) {
        await expect
          .poll(() => part.evaluate((el) => {
            const c = el.getBoundingClientRect(), s = el.closest('[data-chat-scroll]')!.getBoundingClientRect()
            return c.top >= s.top - 0.5 && c.bottom <= s.bottom + 0.5
          }))
          .toBe(true)
      }
      await card.locator('[data-permission-deny]').click()
      await ended(page, 'stub chat: ask seven')
      await atEnd(page)

      if (size.touch) return
      // The window made narrower: the words wrap anew.
      const wide = await scroller(page).evaluate((el) => el.clientWidth)
      await page.setViewportSize({ width: 1040, height: size.height })
      await expect.poll(() => scroller(page).evaluate((el) => el.clientWidth)).toBeLessThan(wide - 100)
      await atEnd(page)
      await page.setViewportSize({ width: size.width, height: size.height })
      await expect.poll(() => scroller(page).evaluate((el) => el.clientWidth)).toBe(wide)
      await atEnd(page)

      // A file opened from its row, near the end.
      await say(page, 'edit again')
      await ended(page, 'stub chat: edit again')
      await atEnd(page)
      const shape = () => scroller(page).evaluate((el) => `${el.clientWidth}x${el.clientHeight}`)
      const before = await shape()
      await view(page).locator('[data-file-change-open-diff]').last().click()
      await expect(page.locator('[data-editor-tab]').filter({ hasText: 'notes.txt' })).toBeVisible({ timeout: STEP_MS })
      await expect.poll(shape).not.toBe(before)
      await atEnd(page)
    } finally {
      await page.context().close()
    }
  })

test('a person who reads further up is moved by nothing but a message of their own', async ({ browser }) => {
  const { page, s } = await tall(browser, 'e2e chat end reading', { width: 1440, height: 810 })
  const second = await dayPage(browser, { server: own.started })
  try {
    await openSession(second, s.id, 'protocol')
    budget(16 * STEP_MS + 5 * LONG_MS)
    let at = await readUp(page)
    let high = await paneHeight(page)
    await box(page).fill(SIX)
    await expect.poll(() => paneHeight(page)).toBeLessThan(high - 60)
    expect(await place(page)).toBe(at)
    high = await paneHeight(page)
    await page.setViewportSize({ width: 1440, height: 600 })
    await expect.poll(() => paneHeight(page)).toBeLessThan(high - 100)
    expect(await place(page)).toBe(at)
    // Another window's message, its answer and a question.
    let n = await entries(page)
    await say(second, 'from the other window')
    await ended(page, 'stub chat: from the other window')
    expect(await entries(page)).toBeGreaterThan(n)
    expect(await place(page)).toBe(at)
    await say(second, 'ask seven')
    const card = view(page).locator('[data-permission-question][data-permission-state="open"]')
    await expect(card.locator('[data-permission-whole]')).toContainText('echo line 6', { timeout: LONG_MS })
    await expect(view(page).locator('[data-chat-permission-away]')).toBeVisible()
    expect(await place(page)).toBe(at)
    await second.locator('[data-permission-question][data-permission-state="open"] [data-permission-deny]').click()
    await ended(page, 'stub chat: ask seven')
    await expect(view(page).locator('[data-chat-permission-away]')).toHaveCount(0)
    expect(await place(page)).toBe(at)

    // Their own: in view, and its answer after it.
    await box(page).fill('')
    at = await readUp(page)
    n = await entries(page)
    await say(page, 'mine from further up')
    await ended(page, 'stub chat: mine from further up')
    await atEnd(page)
    const mine = turnWith(page, 'stub chat: mine from further up')
    await expect(mine.locator('[data-chat-prompt]')).toBeInViewport({ ratio: 1 })
    await expect(mine.locator('[data-chat-words]')).toBeInViewport({ ratio: 1 })

    // Ask again is a message sent too, pressed with the keyboard from further up.
    await mine.locator('[data-chat-ask-again]').evaluate((el: HTMLElement) => el.focus({ preventScroll: true }))
    await readUp(page)
    await page.keyboard.press('Enter')
    await expect(view(page).locator('[data-chat-turn][data-turn-outcome="done"]').filter({ hasText: 'stub chat: mine from further up' })).toHaveCount(2, { timeout: LONG_MS })
    await atEnd(page)
  } finally {
    await second.context().close()
    await page.context().close()
  }
})

test('a chat hidden in place and shown again stands where it was left', async ({ browser }) => {
  const { page, s } = await tall(browser, 'e2e chat end hidden', { width: 1440, height: 810 })
  // A link that may decide has two tabs over the chat: the one not chosen is hidden, never taken away.
  const { token } = await own.api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'control', decide: true, label: 'e2e chat end' })
  const ctx = await browser.newContext({ baseURL: own.started.baseURL, viewport: { width: 1280, height: 800 } })
  const guest = await ctx.newPage()
  const tab = (name: string) => guest.locator('[data-join-tabs]').getByRole('tab', { name })
  /** The chat hidden, another window's message meanwhile, and the chat shown again, its size looked at by the page (two frames). */
  const awayAndBack = async (text: string) => {
    budget(3 * STEP_MS + LONG_MS)
    await tab('Needs you').click()
    await expect(scroller(guest)).toBeHidden()
    await say(page, text)
    await ended(guest, `stub chat: ${text}`)
    await tab('Terminal').click()
    await expect(scroller(guest)).toBeVisible()
    await guest.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))
  }
  try {
    budget(LONG_MS + 2 * STEP_MS)
    await guest.goto(`/join/${token}`)
    await guest.getByRole('textbox', { name: 'Your name' }).fill('Kim')
    await expect(guest.getByRole('textbox', { name: 'Your name' })).toHaveValue('Kim')
    await guest.getByRole('button', { name: 'Join session' }).click()
    await tab('Terminal').click()
    await expect(view(guest)).toContainText('lru_cache', { timeout: LONG_MS })
    await atEnd(guest)
    const at = await readUp(guest)
    await awayAndBack('while they read')
    expect(await place(guest)).toBe(at)

    // One who stood at the end finds the newest there.
    await scroller(guest).evaluate((el) => (el.scrollTop = el.scrollHeight))
    await atEnd(guest)
    await awayAndBack('while at the end')
    await atEnd(guest)
  } finally {
    await ctx.close()
    await page.context().close()
  }
})

test('back from the terminal the chat shows its newest, an answered plan near its end too', async ({ browser }) => {
  const { page, s, root } = await tall(browser, 'e2e chat end returns', { width: 1440, height: 810 })
  const back = async () => {
    budget(2 * STEP_MS + 2 * LONG_MS)
    await page.locator('[data-way-switch] [data-way-side="terminal"]').click()
    await expect(root).toHaveAttribute('data-session-way', 'terminal', { timeout: LONG_MS })
    await expect(view(page)).toHaveCount(0)
    await toChat(own.api, s.id, root)
    await expect(view(page)).toContainText('lru_cache', { timeout: LONG_MS })
  }
  try {
    await back()
    expect(await scroller(page).evaluate((el) => el.scrollHeight - el.clientHeight)).toBeGreaterThan(400)
    await atEnd(page)

    budget(5 * STEP_MS + 3 * LONG_MS)
    await say(page, 'ask plan small')
    await view(page).locator('[data-agent-plan-approve]:not([disabled])').click({ timeout: LONG_MS })
    await expect(view(page)).toContainText('stub builds the plan', { timeout: LONG_MS })
    await back()
    await expect(view(page).locator('[data-agent-plan-text]')).toContainText('Plan 1', { timeout: LONG_MS })
    await atEnd(page)
  } finally {
    await page.context().close()
  }
})
