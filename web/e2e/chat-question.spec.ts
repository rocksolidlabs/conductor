import { rmSync } from 'node:fs'
import type { Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, DENIED_SAYING, firstTurn, joined, launch, LONG_MS, openSession, readStub, say, STEP_MS, stubFile, toChat } from './chat-fixtures'
import type { OwnServer } from './own-server'

// A question a chat's agent asks with its own question tool (issue 1355), against the chat's stub on a server of the spec's own: the
// stub puts the tool's call to the session's route as the prompt tool does, reads the answer as Claude Code does (the answers by the
// question's words, over the call's own questions) and says in its turn's words what it was told.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-question')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const WORDS = 'Which colour should the heading be?'
const card = (page: Page) => page.locator('[data-chat-view] [data-permission-question]').last()

test('a question is answered with one press of a choice, or in words, and the agent goes on with it; a second window shows the same end', async ({ browser }) => {
  const api = own.api
  const { s, conv } = await launch(api, sessions, 'e2e chat question', 'asker-proto')
  const page = await dayPage(browser, { server: own.started })
  const second = await dayPage(browser, { server: own.started, width: 390, height: 844 })
  let guest: Awaited<ReturnType<typeof joined>> | undefined
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, api, s.id)
    await toChat(api, s.id, view)
    await second.goto(page.url())
    guest = await joined(browser, own, s.id, 'view')

    await say(page, 'ask colour')
    budget(16 * STEP_MS + 5 * LONG_MS)
    for (const p of [page, second]) {
      const q = card(p)
      await expect(q).toHaveAttribute('data-permission-state', 'open', { timeout: LONG_MS })
      await expect(q.locator('[data-agent-question-words]')).toHaveText(WORDS)
      await expect(q.locator('button[data-agent-question-choice]')).toHaveText([/^Red\s*Warm, and hard to miss\.$/, /^Blue\s*Calm, as the rest of the page is\.$/])
      // No JSON, no field's name, no tool's name, nothing to allow.
      expect(await q.innerText()).not.toMatch(/[{}"]|multiSelect|options|header|AskUserQuestion|Use a tool|Allow/)
      // Nothing of it wider than its card.
      expect(await q.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    }
    // A link's viewer: the same words and choices, no button.
    await expect(card(guest.g).locator('div[data-agent-question-choice]')).toHaveCount(2, { timeout: LONG_MS })
    await expect(card(guest.g).locator('button')).toHaveCount(0)
    await expect(card(guest.g).locator('[data-permission-operator-only]')).toBeVisible()
    // The session's row and its question say the agent asks, in its words.
    const row = page.locator(`#dashboard-sidebar-main [data-sidebar-row="s:${s.id}"]`).first()
    await expect(row).toContainText('The agent asks a question.')
    await expect(row).not.toContainText(WORDS)
    await expect(page.locator('body')).not.toContainText('Use a tool?')

    await card(page).locator('[data-agent-question-choice]').nth(1).click()
    await expect.poll(() => readStub(own, conv, 'allowed'), { timeout: LONG_MS }).toBe('Blue\n')
    await expect(page.locator('[data-chat-view]')).toContainText('stub was told: Blue', { timeout: LONG_MS })
    for (const p of [page, second, guest.g]) await expect(card(p).locator('[data-permission-end]')).toHaveText(/^Picked( by .+)?: Blue$/, { timeout: LONG_MS })
    await expect(row).not.toContainText('asks a question')

    // Words of one's own, sent with Enter.
    await say(page, 'ask colour')
    budget(8 * STEP_MS + 4 * LONG_MS)
    await expect(card(page)).toHaveAttribute('data-permission-state', 'open', { timeout: LONG_MS })
    await expect(card(page).locator('[data-agent-question-send]')).toBeDisabled()
    await card(page).locator('[data-agent-question-text]').fill('Green, "like" <moss>')
    await card(page).locator('[data-agent-question-text]').press('Enter')
    await expect.poll(() => readStub(own, conv, 'allowed'), { timeout: LONG_MS }).toBe('Green, "like" <moss>\n')
    await expect(page.locator('[data-chat-view]')).toContainText('stub was told: Green, "like" <moss>', { timeout: LONG_MS })
    // The card shows the words to their sender alone, by the tab that sent them. The agent's own reply is shared, and may repeat them, as
    // the stub's does above: the other windows are held to their card, never to the whole chat.
    await expect(card(page).locator('[data-agent-question-typed]')).toHaveText('Green, "like" <moss>')
    await expect(card(page).locator('[data-permission-end]')).toHaveText('Only you see your answer.')
    for (const p of [second, guest.g]) {
      await expect(card(p).locator('[data-permission-end]')).toHaveText(/^Answered( by .+)? in the(ir|( person's)) own words\.$/, { timeout: LONG_MS })
      await expect(card(p)).not.toContainText('moss')
    }
  } finally {
    await guest?.ctx.close()
    await second.context().close()
    await page.context().close()
  }
})

test('a deny carries its reason; several questions, and one that takes several choices, keep the card of a call', async ({ browser }) => {
  const api = own.api
  const { s, conv } = await launch(api, sessions, 'e2e chat question deny', 'asker-proto')
  const page = await dayPage(browser, { server: own.started })
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, api, s.id)
    await toChat(api, s.id, view)
    await say(page, 'ask colour')
    budget(8 * STEP_MS + 3 * LONG_MS)
    await expect(card(page)).toHaveAttribute('data-permission-state', 'open', { timeout: LONG_MS })
    await card(page).locator('[data-permission-message]').fill('Decide yourself.')
    await card(page).locator('[data-permission-deny]').click()
    await expect.poll(() => readStub(own, conv, 'denied'), { timeout: LONG_MS }).toBe(`${DENIED_SAYING}\nDecide yourself.\n`)
    await expect(card(page).locator('[data-permission-end]')).toHaveText(/^Denied/)
    for (const kind of ['two', 'several']) {
      rmSync(stubFile(own, conv, 'denied'), { force: true })
      await say(page, `ask ${kind}`)
      budget(8 * STEP_MS + 2 * LONG_MS)
      const q = card(page)
      await expect(q.locator('[data-permission-words]')).toHaveText('Use a tool?', { timeout: LONG_MS })
      await expect(q.locator('[data-permission-tool]')).toHaveText('AskUserQuestion')
      await expect(q.locator('[data-agent-question-choice]')).toHaveCount(0)
      await expect(q.locator('[data-permission-buttons] button')).toHaveText(['Allow once', 'Deny'])
      await q.locator('[data-permission-deny]').click()
      await expect.poll(() => readStub(own, conv, 'denied'), { timeout: LONG_MS }).toBe('The operator denied this call.\n')
    }
  } finally {
    await page.context().close()
  }
})

test("a copy of a question's text is the session's, marks and all; a long question scrolled away leaves Show it and the field in view", async ({ browser }) => {
  const api = own.api
  const { s } = await launch(api, sessions, 'e2e chat question long', 'asker-proto')
  const page = await dayPage(browser, { server: own.started, width: 390, height: 844 })
  try {
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(own.started.baseURL).origin })
    const view = await openSession(page, s.id)
    await firstTurn(page, api, s.id)
    await toChat(api, s.id, view)
    await say(page, 'ask marked')
    budget(12 * STEP_MS + 3 * LONG_MS)
    const q = card(page)
    await expect(q.locator('[data-hidden-mark]')).toHaveCount(4, { timeout: LONG_MS })
    await q.locator('[data-card-text]').first().evaluate((el) => {
      const r = document.createRange()
      r.selectNodeContents(el)
      const sel = document.getSelection()!
      sel.removeAllRanges()
      sel.addRange(r)
    })
    await page.keyboard.press('ControlOrMeta+C')
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe([WORDS, 'A', 'Project "A"\\u00A0only. '.repeat(4).trim(), 'B'].join('\n'))
    await q.locator('[data-permission-deny]').click()
    await expect(q.locator('[data-permission-end]')).toHaveText(/^Denied/, { timeout: LONG_MS })

    // A conversation taller than its pane before the question.
    for (const words of ['steps one', 'steps two']) {
      await say(page, words)
      budget(LONG_MS + STEP_MS)
      const turn = view.locator('[data-chat-turn]').filter({ hasText: `stub chat: ${words}` })
      await expect(turn).toHaveCount(1, { timeout: LONG_MS })
      await expect(turn).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
      await turn.locator('[data-chat-steps-line]').click()
    }
    const scroll = page.locator('[data-chat-scroll]')
    await scroll.evaluate((el) => (el.scrollTop = el.scrollHeight))
    await say(page, 'ask largest')
    await expect(card(page)).toHaveAttribute('data-permission-state', 'open', { timeout: LONG_MS })
    const away = page.locator('[data-chat-permission-away]')
    await scroll.evaluate((el) => (el.scrollTop = 0))
    await expect(away).toBeVisible()
    // Two lines of it, and what a person needs next is on the screen.
    const p = away.locator('p')
    expect(await p.evaluate((el) => el.clientHeight / parseFloat(getComputedStyle(el).lineHeight))).toBeLessThan(2.2)
    await expect(away.locator('[data-chat-permission-show]')).toBeInViewport({ ratio: 1 })
    await expect(page.locator('[data-chat-box] textarea')).toBeInViewport({ ratio: 1 })
    await away.locator('[data-chat-permission-show]').click()
    await expect(away).toHaveCount(0)
  } finally {
    await page.context().close()
  }
})
