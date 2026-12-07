import type { Page } from '@playwright/test'
import { atRest, dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, LONG_MS, openSession, say, STEP_MS, toChat, turnWith } from './chat-fixtures'
import type { OwnServer } from './own-server'

// How wide a chat's conversation runs (#1251): a person's choice in Settings, The app, named Chat width, with Left (the default),
// Centred and Full width, kept in this browser. On a server of the spec's own with the chat's stub, one session in its chat with a
// reply of prose and code: at 2000 x 810 each choice measured on the real page (the rows and the box, against the conversation's
// column), a choice made in Settings applied on the way back to the chat without a reload and again after one; at 1440 x 900, where
// the column is narrower than the width, the three draw the same picture. Each step raises the test's timeout by its own waits' caps.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []
let id = ''

/** The width Left and Centred stop the conversation at: 72rem. */
const WIDTH = 1152

test.beforeAll(async ({ browser }) => {
  test.setTimeout(240_000)
  own = await chatServer('chat-width')
  const made = await launch(own.api, sessions, 'width')
  id = made.s.id
  const page = await dayPage(browser, { server: own.started })
  try {
    const view = await openSession(page, id)
    await firstTurn(page, own.api, id)
    await toChat(own.api, id, view)
    await say(page, 'can you show me a recursive function that calculates the fibonacci sequence')
    await expect(turnWith(page, 'lru_cache')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test.afterAll(async () => {
  for (const sid of sessions) await own.api.stopSession(sid)
  await own.stop()
})

type Box = { left: number; right: number }
/**
 * The chat at rest, measured: the conversation's column (the scroller's content box, its sides and any scroll bar left out), the rows,
 * the person's row, and the foot's content box (inside its parts' 20 px sides) with the box's frame in it.
 */
async function measure(page: Page): Promise<{ col: Box; rows: Box; row: Box; foot: Box; frame: Box }> {
  budget(3 * STEP_MS + LONG_MS)
  const chat = page.locator('[data-chat-view]')
  await expect(chat.locator('[data-chat-reply-actions]')).toBeVisible({ timeout: LONG_MS })
  await expect(chat.locator('[data-chat-box-frame]')).toBeVisible()
  await atRest(chat)
  return chat.evaluate((el) => {
    const box = (q: string) => {
      const r = el.querySelector<HTMLElement>(q)!.getBoundingClientRect()
      return { left: r.left, right: r.right }
    }
    const s = el.querySelector<HTMLElement>('[data-chat-scroll]')!
    const sr = s.getBoundingClientRect()
    const cs = getComputedStyle(s)
    const f = el.querySelector<HTMLElement>('[data-chat-foot]')!.getBoundingClientRect()
    return {
      col: { left: sr.left + s.clientLeft + parseFloat(cs.paddingLeft), right: sr.left + s.clientLeft + s.clientWidth - parseFloat(cs.paddingRight) },
      rows: box('[data-chat-rows]'),
      row: box('[data-chat-prompt]'),
      foot: { left: f.left + 20, right: f.right - 20 },
      frame: box('[data-chat-box-frame]'),
    }
  })
}

/** A move inside the app (the router's own push, as a link's press makes it): no document is loaded. Started, not awaited. */
async function moveTo(page: Page, path: string): Promise<void> {
  await page.evaluate((u) => {
    void (document.querySelector('#__nuxt') as unknown as { __vue_app__: { config: { globalProperties: { $router: { push: (u: string) => Promise<unknown> } } } } }).__vue_app__.config.globalProperties.$router.push(u)
  }, path)
}

/** Settings, reached inside the app; Chat width chosen from its select; the chat again, inside the app. */
async function choose(page: Page, label: 'Left' | 'Centred' | 'Full width'): Promise<void> {
  budget(8 * STEP_MS + LONG_MS)
  await moveTo(page, '/settings')
  const field = page.locator('[data-chat-width-setting]')
  await expect(field).toBeVisible({ timeout: LONG_MS })
  await expect(field).toContainText('Chat width')
  const select = field.locator('[data-chat-width-select]')
  await select.scrollIntoViewIfNeeded()
  await select.click()
  const list = page.getByRole('listbox')
  await expect(list.getByRole('option')).toHaveText(['Left', 'Centred', 'Full width'])
  await list.getByRole('option', { name: label, exact: true }).click()
  await expect(page.getByRole('listbox')).toHaveCount(0)
  await expect(select).toHaveText(label)
  await moveTo(page, `/sessions/${encodeURIComponent(id)}`)
  await expect(page).toHaveURL(new RegExp(`/sessions/${id}$`))
  await expect(page.locator('[data-session-way]').first()).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
}

function expectLeft(m: Awaited<ReturnType<typeof measure>>, at: string) {
  // The rows and the box stop at the width, at the column's left, well short of its right.
  expect(Math.abs(m.rows.left - m.col.left), `${at}: rows at the column's left`).toBeLessThanOrEqual(1)
  expect(m.rows.right, `${at}: rows within the width`).toBeLessThanOrEqual(m.col.left + WIDTH + 1)
  expect(m.col.right - m.rows.right, `${at}: rows well short of the column's right`).toBeGreaterThan(200)
  expect(Math.abs(m.row.right - m.rows.right), `${at}: the person's row ends where the rows do`).toBeLessThanOrEqual(1)
  expect(Math.abs(m.frame.left - m.foot.left), `${at}: the box at the foot's left`).toBeLessThanOrEqual(1)
  expect(m.frame.right, `${at}: the box within the width`).toBeLessThanOrEqual(m.foot.left + WIDTH + 1)
  expect(m.foot.right - m.frame.right, `${at}: the box well short of the foot's right`).toBeGreaterThan(200)
}

function expectCentred(m: Awaited<ReturnType<typeof measure>>, at: string) {
  const left = m.rows.left - m.col.left
  const right = m.col.right - m.rows.right
  expect(Math.abs(left - right), `${at}: the rows' margins equal (${left}, ${right})`).toBeLessThanOrEqual(2)
  expect(left, `${at}: a margin each side`).toBeGreaterThan(100)
  expect(m.rows.right - m.rows.left, `${at}: rows the width`).toBeLessThanOrEqual(WIDTH + 1)
  const fl = m.frame.left - m.foot.left
  const fr = m.foot.right - m.frame.right
  expect(Math.abs(fl - fr), `${at}: the box's margins equal (${fl}, ${fr})`).toBeLessThanOrEqual(2)
  expect(fl, `${at}: a margin each side of the box`).toBeGreaterThan(100)
}

function expectFull(m: Awaited<ReturnType<typeof measure>>, at: string) {
  expect(Math.abs(m.rows.left - m.col.left), `${at}: rows from the column's left`).toBeLessThanOrEqual(1)
  expect(Math.abs(m.rows.right - m.col.right), `${at}: rows to the column's right`).toBeLessThanOrEqual(1)
  expect(Math.abs(m.frame.left - m.foot.left), `${at}: the box from the foot's left`).toBeLessThanOrEqual(1)
  expect(Math.abs(m.frame.right - m.foot.right), `${at}: the box to the foot's right`).toBeLessThanOrEqual(1)
}

test("at 2000 x 810 Left stops the conversation at the column's left, Centred puts it in the middle, Full width fills the column; a choice applies without a reload and survives one", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
  try {
    await openSession(page, id, 'protocol')
    // Nothing chosen: Left.
    expectLeft(await measure(page), 'default')
    // The column is wider than the width by far, so each choice is told apart with room to spare.
    const first = await measure(page)
    expect(first.col.right - first.col.left).toBeGreaterThan(WIDTH + 400)
    // No document loads between a choice and the chat drawn by it: a mark set on this window is still there.
    await page.evaluate(() => ((window as unknown as { cv1Mark: number }).cv1Mark = 1))
    const sameWindow = () => page.evaluate(() => (window as unknown as { cv1Mark?: number }).cv1Mark === 1)
    for (const [label, judge] of [['Centred', expectCentred], ['Full width', expectFull], ['Left', expectLeft]] as const) {
      await choose(page, label)
      expect(await sameWindow(), `${label}: no reload`).toBe(true)
      judge(await measure(page), `${label}, without a reload`)
      budget(LONG_MS)
      await page.reload()
      await expect(page.locator('[data-session-way]').first()).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
      judge(await measure(page), `${label}, after a reload`)
      await page.evaluate(() => ((window as unknown as { cv1Mark: number }).cv1Mark = 1))
    }
  } finally {
    await page.context().close()
  }
})

test('at 1440 x 900 the column is narrower than the width, and the three choices draw the same picture', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  try {
    const seen: Awaited<ReturnType<typeof measure>>[] = []
    for (const value of ['left', 'centred', 'full']) {
      budget(LONG_MS)
      await page.evaluate((v) => localStorage.setItem('conductor.chatWidth', v), value)
      await openSession(page, id, 'protocol')
      const m = await measure(page)
      expect(m.col.right - m.col.left, `${value}: the column narrower than the width`).toBeLessThan(WIDTH - 50)
      expectFull(m, value)
      seen.push(m)
    }
    for (const m of seen.slice(1)) {
      for (const k of ['rows', 'row', 'frame'] as const) {
        expect(Math.abs(m[k].left - seen[0]![k].left), k).toBeLessThanOrEqual(0.5)
        expect(Math.abs(m[k].right - seen[0]![k].right), k).toBeLessThanOrEqual(0.5)
      }
    }
  } finally {
    await page.context().close()
  }
})
