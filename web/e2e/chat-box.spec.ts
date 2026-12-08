import { atRest, dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, LONG_MS, openSession, readStub, release, say, STEP_MS, toChat, turnWith } from './chat-fixtures'
import { BOX_SLACK, uncut } from './layout'
import type { Page } from '@playwright/test'
import type { OwnServer } from './own-server'

// The chat's box (UX3 R4), on a server of the spec's own with the chat's stub: the cursor is in it as Chat opens; a line typed for
// one agent is there again after opening another and coming back, and gone after a reload; the field is one row until its text needs a
// second, the conversation ends 12 px under its last reply, and a phone's Send sits beside the field while nothing runs; `Stop turn`,
// with its word, sits left of Send while a turn is held at the stub's gate (both under the field on a phone), and goes at the turn's
// end, a phone's draft then taking the rows it needs with the caret kept. Each session is found by its id.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-box')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

/** A session of the stub moved to its chat, its page open on it. */
async function aChat(page: Page, name: string): Promise<{ id: string; conv: string }> {
  const { s, conv } = await launch(own.api, sessions, name)
  const view = await openSession(page, s.id)
  await firstTurn(page, own.api, s.id)
  await toChat(own.api, s.id, view)
  return { id: s.id, conv }
}

/** Opens a session from its row in the sidebar: a move inside the app, not a load. */
async function openFromRow(page: Page, id: string): Promise<void> {
  budget(2 * STEP_MS + LONG_MS)
  const link = page.locator(`[data-session-list] [data-sidebar-row="s:${id}"] a[href="/sessions/${id}"]`).first()
  await link.scrollIntoViewIfNeeded()
  await link.click()
  await expect(page).toHaveURL(new RegExp(`/sessions/${id}$`))
  await expect(page.locator('[data-session-way]').first()).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
}

test('the cursor is in the box as Chat opens, and a line typed for one agent waits for it while another is opened', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  try {
    const a = await aChat(page, 'e2e box a')
    const b = await aChat(page, 'e2e box b')
    // A chat opened from its address: the box has the cursor.
    budget(4 * STEP_MS + LONG_MS)
    await openSession(page, a.id, 'protocol')
    const field = page.locator('[data-chat-view] [data-chat-box] textarea')
    await expect(field).toBeFocused({ timeout: STEP_MS })
    await expect(field).toHaveAttribute('placeholder', /^Message /)
    await page.keyboard.type('half a thought for a')
    // Another agent opened and this one again: the line is there, and the other's box is its own.
    await openFromRow(page, b.id)
    await expect(field).toHaveValue('')
    await field.fill('and one for b')
    await openFromRow(page, a.id)
    await expect(field).toHaveValue('half a thought for a')
    await openFromRow(page, b.id)
    await expect(field).toHaveValue('and one for b')
    // Sent, it is gone; a reload drops what is not sent.
    budget(LONG_MS + 2 * STEP_MS)
    await field.press('Enter')
    await expect(turnWith(page, 'stub chat: and one for b')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(field).toHaveValue('')
    await openFromRow(page, a.id)
    await expect(field).toHaveValue('half a thought for a')
    await page.reload()
    await expect(page.locator('[data-session-way]').first()).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(field).toHaveValue('')
    // Escape leaves the box.
    await expect(field).toBeFocused({ timeout: STEP_MS })
    await page.keyboard.press('Escape')
    await expect(field).not.toBeFocused()
  } finally {
    await page.context().close()
  }
})

/**
 * The room the conversation had at 2000 x 810 for the fibonacci reply before the box was one row and the conversation ended 12 px
 * under its last reply (measured at 717778734): the pane 615 px, the space under the last reply 36 px, so 579 px of it held the
 * conversation.
 */
const ROOM_BEFORE = 579
/**
 * What the line at the foot of the page takes from a chat (#1270, docs/design/system.md, Saying what happened): its 29 px row less the
 * 12 px that were under the chat's frame, which stands on the row now.
 */
const LINE_COST = 17

test("the box is one row until its text needs a second, up to six; the conversation ends 12 px under its last reply; a phone's Send sits beside the field while nothing runs", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
  try {
    await aChat(page, 'e2e box rows')
    await say(page, 'can you show me a recursive function that calculates the fibonacci sequence')
    budget(8 * STEP_MS + LONG_MS)
    await expect(turnWith(page, 'lru_cache')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    const chat = page.locator('[data-chat-view]')
    const field = chat.locator('[data-chat-box] textarea')
    await expect(chat.locator('[data-chat-reply-actions]')).toBeVisible()
    await atRest(chat)
    const m = await chat.evaluate((el) => {
      const s = el.querySelector<HTMLElement>('[data-chat-scroll]')!
      s.scrollTop = s.scrollHeight
      const bodies = el.querySelectorAll<HTMLElement>('[data-chat-reply-body]')
      const under = s.getBoundingClientRect().bottom - bodies[bodies.length - 1]!.getBoundingClientRect().bottom
      return { pane: s.clientHeight, under, room: s.clientHeight - under }
    })
    // 12 px under the last reply (it was 36); the conversation holds 36 px more of itself than before, where 30 leaves room, less the
    // 17 px the line at the foot of the page takes.
    expect(m.under, `under the last reply: ${m.under}`).toBeGreaterThan(10)
    expect(m.under, `under the last reply: ${m.under}`).toBeLessThan(14)
    expect(m.room - ROOM_BEFORE, `room gained: ${m.room - ROOM_BEFORE}`).toBeGreaterThanOrEqual(30 - LINE_COST)
    // One row (24 px with its padding) until the text needs a second (44 px); six at most (124 px), however many lines it holds:
    // each judged halfway to the next row's height.
    const height = async () => (await field.boundingBox())!.height
    expect(await height()).toBeLessThan(34)
    await field.fill('one\ntwo')
    await expect.poll(height, { timeout: STEP_MS }).toBeGreaterThan(34)
    await field.fill(Array.from({ length: 9 }, (_, i) => `line ${i + 1}`).join('\n'))
    await expect.poll(height, { timeout: STEP_MS }).toBeGreaterThan(114)
    expect(await height()).toBeLessThan(134)
    await field.fill('')
    await expect.poll(height, { timeout: STEP_MS }).toBeLessThan(34)
    // On a phone, while nothing runs, Send stands beside the field, on its line.
    await page.setViewportSize({ width: 390, height: 844 })
    const send = chat.locator('[data-chat-send]')
    await atRest(chat.locator('[data-chat-box]'))
    const [fi, se] = await Promise.all([field.boundingBox(), send.boundingBox()])
    expect(se!.x, 'Send right of the field').toBeGreaterThanOrEqual(fi!.x + fi!.width)
    expect(Math.abs(se!.y + se!.height - (fi!.y + fi!.height)), 'Send on the field\'s line').toBeLessThanOrEqual(1)
    expect(fi!.width, 'the field the most of the line').toBeGreaterThan(150)
  } finally {
    await page.context().close()
  }
})

test('Stop turn, with its word, sits left of Send while a turn is held, at each size (under the field on a phone), and goes at the turn\'s end', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
  try {
    const { conv } = await aChat(page, 'e2e box stop')
    const chat = page.locator('[data-chat-view]')
    await expect(chat.locator('[data-chat-stop]')).toHaveCount(0)
    await say(page, 'hold the box')
    budget(2 * LONG_MS)
    await expect.poll(() => readStub(own, conv, 'held'), { timeout: LONG_MS }).toContain('held')
    await expect(chat).toHaveAttribute('data-turn-running', 'true', { timeout: LONG_MS })
    const stop = chat.locator('[data-chat-stop]')
    const send = chat.locator('[data-chat-send]')
    for (const size of [{ width: 2000, height: 810 }, { width: 1440, height: 900 }, { width: 390, height: 844 }]) {
      budget(5 * STEP_MS)
      await page.setViewportSize(size)
      await expect(stop).toHaveText('Stop turn')
      await atRest(chat.locator('[data-chat-box]'))
      await uncut(stop)
      await uncut(send)
      const [st, se, field] = await Promise.all([stop.boundingBox(), send.boundingBox(), chat.locator('[data-chat-box] textarea').boundingBox()])
      expect(st!.x + st!.width, `${size.width}: Stop turn left of Send`).toBeLessThanOrEqual(se!.x + BOX_SLACK)
      if (size.width >= 640) expect(field!.x + field!.width, `${size.width}: the field first`).toBeLessThanOrEqual(st!.x + BOX_SLACK)
      // A phone's field keeps the frame's width, the two buttons on a line under it.
      else expect(field!.y + field!.height, `${size.width}: the field above`).toBeLessThanOrEqual(st!.y + BOX_SLACK)
      // The buttons share a line.
      expect(Math.abs(st!.y + st!.height - (se!.y + se!.height)), `${size.width}: one row`).toBeLessThanOrEqual(1)
    }
    budget(LONG_MS + STEP_MS)
    release(own, conv)
    await expect(turnWith(page, 'stub chat: hold the box')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(stop).toHaveCount(0)
  } finally {
    await page.context().close()
  }
})

/** A draft for the phone's box: one row while Stop turn puts the buttons under the field, two once Send stands beside it. */
const DRAFT = 'check the build log, then run all the tests'

test("on a phone a draft typed while a turn runs takes the rows it needs when the turn ends and Send moves beside the field, the caret where it was", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 390, height: 844, touch: true })
  try {
    const { conv } = await aChat(page, 'e2e box width')
    const chat = page.locator('[data-chat-view]')
    const field = chat.locator('[data-chat-box] textarea')
    await say(page, 'hold the box')
    budget(2 * LONG_MS + 6 * STEP_MS)
    await expect.poll(() => readStub(own, conv, 'held'), { timeout: LONG_MS }).toContain('held')
    await expect(chat.locator('[data-chat-stop]')).toBeVisible({ timeout: LONG_MS })
    await atRest(chat.locator('[data-chat-box]'))
    // The draft's own width, in the field's font, lies well inside the gap between the field's two widths.
    const running = (await field.boundingBox())!.width
    await field.fill(DRAFT)
    await expect(field).toHaveValue(DRAFT)
    const textWidth = await field.evaluate((el, t) => {
      const ctx = document.createElement('canvas').getContext('2d')!
      ctx.font = getComputedStyle(el).font
      return ctx.measureText(t).width
    }, DRAFT)
    expect(textWidth, `the draft (${textWidth}) fits the running field (${running})`).toBeLessThan(running - 30)
    // One row while the turn runs; the caret set inside the draft.
    await expect.poll(async () => (await field.boundingBox())!.height, { timeout: STEP_MS }).toBeLessThan(34)
    await field.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(12, 12))
    await expect(field).toBeFocused()
    // The turn ends: Stop turn goes and Send moves beside the field, which is now narrower than the draft.
    release(own, conv)
    await expect(turnWith(page, 'stub chat: hold the box')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(chat.locator('[data-chat-stop]')).toHaveCount(0)
    await atRest(chat.locator('[data-chat-box]'))
    const rest = (await field.boundingBox())!.width
    expect(textWidth, `the draft (${textWidth}) wider than the field at rest (${rest})`).toBeGreaterThan(rest + 20)
    // Nothing typed since: the field is two rows high, its whole text shown, and the caret and the focus where they were.
    await expect.poll(async () => (await field.boundingBox())!.height, { timeout: STEP_MS }).toBeGreaterThan(34)
    const after = await field.evaluate((el: HTMLTextAreaElement) => ({ hidden: el.scrollHeight - el.clientHeight, start: el.selectionStart, end: el.selectionEnd, value: el.value }))
    expect(after.hidden, 'no line hidden inside the field').toBeLessThanOrEqual(1)
    expect(after.value).toBe(DRAFT)
    expect([after.start, after.end]).toEqual([12, 12])
    await expect(field).toBeFocused()
  } finally {
    await page.context().close()
  }
})
