import type { Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, lineButton, LONG_MS, openSession, readStub, say, STEP_MS, toChat } from './chat-fixtures'
import { cardLeaves, cardReads, cardSeam, cardWire, drawnCard, release, tamper, type CardWire } from './card-text'
import type { OwnServer } from './own-server'

// A chat's permission card drawn from the text the session made (web/app/utils/cardTree.ts, cardNodes.ts), against the chat's stub on
// a server of the spec's own: every text node of the card's stretch lies in a piece, and the stretch's text is the text of the state it
// is drawn in (the head; the head and the line; the whole card). Allow once is offered only for the card the page read whole under
// this connection's welcome, its digest computed here the entry's, its header naming the entry's input digest and head: a seam on the
// page's sockets (card-text.ts) hands the page a card or an entry changed in one of these alone, and the same card unchanged after a
// reload is allowable with nothing more done. Each step raises the test's timeout by its own waits' caps (budget).
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-card-text')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const openQuestion = (page: Page) => page.locator('[data-chat-view] [data-permission-question][data-permission-state="open"]')
const CANNOT = 'Conductor cannot show this call exactly.'

/** The newest permission entry the session sent the page, once it has come. */
async function newest(wire: CardWire): Promise<number> {
  await expect.poll(() => wire.entries.size, { timeout: LONG_MS }).toBeGreaterThan(0)
  return Math.max(...wire.entries.keys())
}

/** A session in its chat on a page with the seam, as the operator. */
async function chatPage(browser: Parameters<typeof dayPage>[0], name: string) {
  const { s, conv } = await launch(own.api, sessions, name, 'asker-proto')
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await cardSeam(page)
  const wire = cardWire(page, s.id)
  const view = await openSession(page, s.id)
  await firstTurn(page, own.api, s.id)
  await toChat(own.api, s.id, view)
  return { s, conv, page, wire }
}

test("a card's stretch holds the session's text alone, and in each state it is drawn in its text is that state's", async ({ browser }) => {
  const { conv, page, wire } = await chatPage(browser, 'e2e card text')
  try {
    const chat = page.locator('[data-chat-view]')
    // A long call: read at once, drawn as its head and its line; opened, the whole card.
    await say(page, 'ask long')
    budget(12 * STEP_MS + 6 * LONG_MS)
    const q = openQuestion(page)
    await expect(lineButton(q)).toBeVisible({ timeout: LONG_MS })
    const long = await newest(wire)
    await expect.poll(() => wire.cards.has(long), { timeout: LONG_MS }).toBe(true)
    const { texts, top } = cardLeaves(wire.cards.get(long)!)
    expect(top).toBe(3)
    await expect.poll(async () => (await drawnCard(q)).leaves, { timeout: LONG_MS }).toEqual(texts.slice(0, top))
    expect((await drawnCard(q)).strays).toEqual([])
    await lineButton(q).click()
    await expect(q.locator('[data-permission-whole]')).toBeVisible()
    let drawn = await drawnCard(q)
    expect(drawn.leaves).toEqual(texts)
    expect(drawn.strays).toEqual([])
    expect(drawn.nodes).toBeGreaterThan(texts.length)
    await q.locator('[data-permission-deny]').click()
    await expect.poll(() => readStub(own, conv, 'denied'), { timeout: LONG_MS }).not.toBe('')
    await expect(chat.locator('[data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })

    // Marks: a tab, spaces at a line's end, line breaks with their line's ends; and a short call drawn whole at once.
    for (const kind of ['marks', 'short']) {
      await say(page, `ask ${kind}`)
      budget(8 * STEP_MS + 4 * LONG_MS)
      if (kind === 'marks') await lineButton(q).click({ timeout: LONG_MS })
      await expect(q.locator('[data-permission-whole]')).toBeVisible({ timeout: LONG_MS })
      const seq = await newest(wire)
      await expect.poll(() => wire.cards.has(seq), { timeout: LONG_MS }).toBe(true)
      drawn = await drawnCard(q)
      expect(drawn.leaves).toEqual(cardLeaves(wire.cards.get(seq)!).texts)
      expect(drawn.strays).toEqual([])
      if (kind === 'marks') {
        await expect(q.locator('[data-hidden-mark]').first()).toHaveText(String.fromCharCode(92) + 't')
        await expect(q.locator('[data-permission-whole] [data-trailing-spaces]').first()).toHaveText('···')
        expect(await q.locator('[data-permission-whole] [data-line-end]').count()).toBe(9)
        // The line's end is drawn, and is no text: nothing of it is in the document's text.
        expect(await q.locator('[data-line-end]').first().evaluate((el) => [getComputedStyle(el, '::before').content, el.textContent])).toEqual(['"↵"', ''])
      }
      await q.locator('[data-permission-deny]').click()
      await expect(chat.locator('[data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    }

    // Loaded again: each answered card is drawn from its entry's head, its card not read until its line is opened.
    budget(4 * STEP_MS + 2 * LONG_MS)
    const asked = wire.asked.length
    await page.reload()
    const answered = chat.locator('[data-permission-question]').first()
    await expect(answered).toHaveAttribute('data-permission-state', 'denied', { timeout: LONG_MS })
    await expect.poll(async () => (await drawnCard(answered)).leaves.join('\n'), { timeout: LONG_MS }).toBe(wire.entries.get(long)!.head!.text)
    expect((await drawnCard(answered)).strays).toEqual([])
    expect(wire.asked.slice(asked)).not.toContain('card')
    await lineButton(answered).click()
    await expect(answered.locator('[data-permission-whole]')).toBeVisible({ timeout: LONG_MS })
    expect((await drawnCard(answered)).leaves).toEqual(texts)
    // The page reads a permission request's card, never its input.
    expect(wire.asked).toContain('card')
    expect(wire.asked).not.toContain('input')
  } finally {
    await page.context().close()
  }
})

test("Allow once is never offered for a card whose byte, input digest or head is not the entry's; the same card unchanged is", async ({ browser }) => {
  const { conv, page } = await chatPage(browser, 'e2e card gates')
  try {
    const chat = page.locator('[data-chat-view]')
    // A byte of the card's text changed, its lengths and header kept; the entry's input digest changed, the card's own digest valid;
    // the entry's head changed, the card valid.
    for (const t of ['byte', 'input', 'head'] as const) {
      budget(10 * STEP_MS + 5 * LONG_MS)
      await tamper(page, t)
      await say(page, 'ask short')
      const q = openQuestion(page)
      await expect(q.locator('[data-permission-inexact]')).toHaveText(CANNOT, { timeout: LONG_MS })
      await expect(q.locator('[data-permission-allow]')).toBeDisabled()
      await expect(q.locator('[data-permission-whole]')).toHaveCount(0)
      await expect(q.locator('[data-permission-waiting-line]')).toHaveCount(0)
      // Loaded again, the seam changes nothing: the same card is read, drawn whole and offered with nothing more done.
      await page.reload()
      await expect(q.locator('[data-permission-allow]')).toBeEnabled({ timeout: LONG_MS })
      await expect(q.locator('[data-permission-inexact]')).toHaveCount(0)
      await q.locator('[data-permission-deny]').click()
      await expect.poll(() => readStub(own, conv, 'denied'), { timeout: LONG_MS }).not.toBe('')
      await expect(chat.locator('[data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    }
  } finally {
    await page.context().close()
  }
})

test('a new welcome after the card was read reads it again before Allow once is offered', async ({ browser }) => {
  const { page } = await chatPage(browser, 'e2e card welcome')
  try {
    await say(page, 'ask short')
    budget(10 * STEP_MS + 5 * LONG_MS)
    const q = openQuestion(page)
    const allow = q.locator('[data-permission-allow]')
    await expect(allow).toBeEnabled({ timeout: LONG_MS })
    // The connection made again, its read of the card held: Allow once waits for it.
    await tamper(page, 'hold')
    const before = await cardReads(page)
    await page.evaluate(() => (window as unknown as { __sockets: WebSocket[] }).__sockets.at(-1)?.close())
    await page.getByRole('button', { name: 'Reconnect', exact: true }).click({ timeout: LONG_MS })
    await expect.poll(() => cardReads(page), { timeout: LONG_MS }).toBeGreaterThan(before)
    await expect(allow).toBeDisabled()
    await expect(q.locator('[data-permission-whole]')).toBeVisible()
    // Its pieces handed over: offered again, with nothing more done.
    await release(page)
    await expect(allow).toBeEnabled({ timeout: LONG_MS })
    await q.locator('[data-permission-deny]').click()
    await expect(page.locator('[data-chat-view] [data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test("an entry with no head draws the page's own words until its card is read; one with no head and no card says only that it cannot be shown, and its Deny is taken", async ({ browser }) => {
  const { conv, page } = await chatPage(browser, 'e2e card skew')
  try {
    const chat = page.locator('[data-chat-view]')
    const q = openQuestion(page)
    // No head, the card's read held: the question's place in the page's words, outside the card's stretch.
    budget(10 * STEP_MS + 5 * LONG_MS)
    await tamper(page, 'nohead', 'hold')
    await say(page, 'ask short')
    await expect(q.locator('[data-permission-words]')).toHaveText('Run a command?', { timeout: LONG_MS })
    await expect(q.locator('[data-card-text] [data-permission-words]')).toHaveCount(0)
    await expect(q.locator('[data-card-leaf]')).toHaveCount(0)
    await expect(q.locator('[data-permission-allow]')).toBeDisabled()
    // Read: the head from the card's header, the whole card, and Allow once.
    await release(page)
    await expect(q.locator('[data-permission-allow]')).toBeEnabled({ timeout: LONG_MS })
    await expect(q.locator('[data-card-text] [data-permission-words]')).toHaveText('Run a command?')
    await expect(q.locator('[data-permission-tool]')).toHaveText('Bash')
    await q.locator('[data-permission-deny]').click()
    await expect(chat.locator('[data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })

    // No head and no card (a host older than the page): one sentence, nothing of the call, no Allow; its Deny, naming no card, taken.
    budget(8 * STEP_MS + 4 * LONG_MS)
    await tamper(page, 'nocard')
    const reads = await cardReads(page)
    await say(page, 'ask short')
    await expect(q.locator('[data-permission-inexact]')).toHaveText(CANNOT, { timeout: LONG_MS })
    await expect(q.locator('[data-permission-words], [data-permission-tool], [data-permission-line], [data-permission-whole], [data-card-leaf]')).toHaveCount(0)
    await expect(q.locator('[data-permission-allow]')).toBeDisabled()
    expect(await cardReads(page)).toBe(reads)
    await q.locator('[data-permission-deny]').click()
    await expect.poll(() => readStub(own, conv, 'denied'), { timeout: LONG_MS }).toBe('The operator denied this call.\n')
    await expect(chat.locator('[data-permission-question]').last()).toHaveAttribute('data-permission-state', 'denied', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})
