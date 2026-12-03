import { readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Locator } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, lineButton, LONG_MS, openSession, say, STEP_MS, toChat } from './chat-fixtures'
import type { OwnServer } from './own-server'
import { cardLeaves, cardWire, drawnCard } from './card-text'

// The structure of a chat's permission card for the card's structural fixtures (the stub's STRUCTURE_INPUTS, "ask json <name>"):
// what contains what, read off the drawn card and compared with the baseline kept in card-structure.json. A node is an element
// that carries a data-permission-* mark (its state and its waiting left out), or names a member or holds its value (a dt, a dd),
// with whether it draws a
// border or a ring and whether it is an inset (a background of its own); a node with none below it keeps its text, its line-end
// marks left out and its whitespace folded. It shows that a card's structure is the same as the baseline's, not that either is
// right. CONDUCTOR_E2E_CARD_STRUCTURE=write writes the baseline from the cards as drawn.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

/** The fixtures, by name, in the order asked. */
const FIXTURES = ['nest', 'beside', 'deep', 'wide', 'names', 'list', 'word', 'mixed'] as const

const BASELINE = join(dirname(fileURLToPath(import.meta.url)), 'card-structure.json')

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-card-structure')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

/** A node of a card's structure. */
interface Shape {
  m: string
  border?: true
  inset?: true
  text?: string
  kids?: Shape[]
}

/** The structure of a card's stretch: its head, its line, its "It says:" and its whole input, as drawn now. */
async function shapeOf(q: Locator): Promise<Shape[]> {
  return q.evaluate((section) => {
    const skip = new Set(['data-permission-state', 'data-permission-waiting'])
    // What lies outside the card's stretch: its buttons, its fields and the lines under them.
    const outside = [
      '[data-permission-buttons]', '[data-permission-session-row]', '[data-permission-waiting-line]', '[data-permission-end]',
      '[data-permission-said]', '[data-permission-message]', '[data-permission-message-long]', '[data-permission-operator-only]',
      '[data-permission-skill-grant]', '[data-permission-hidden]', '[data-permission-unread]', '[data-permission-inexact]',
    ].join(', ')
    const walk = (el: Element): Shape[] => {
      if (el.matches(outside) || el.querySelector(':scope > input[data-permission-message], :scope > [data-permission-message]')) return []
      const kids: Shape[] = []
      for (const c of Array.from(el.children)) kids.push(...walk(c))
      const marks = Array.from(el.attributes)
        .filter((a) => a.name.startsWith('data-permission-') && !skip.has(a.name))
        .map((a) => a.name.slice('data-permission-'.length) + (a.value && a.value !== 'true' ? `=${a.value}` : ''))
        .sort()
      if (!marks.length && el.tagName !== 'DT' && el.tagName !== 'DD') return kids
      const cs = getComputedStyle(el)
      const node: Shape = { m: marks.join(' ') || el.tagName.toLowerCase() }
      if (parseFloat(cs.borderTopWidth) > 0 || cs.boxShadow !== 'none') node.border = true
      if (marks.length && cs.backgroundColor !== 'rgba(0, 0, 0, 0)' && cs.backgroundColor !== 'transparent') node.inset = true
      if (kids.length) node.kids = kids
      else node.text = (el.textContent ?? '').replace(/↵/g, '').replace(/\s+/g, ' ').trim()
      return [node]
    }
    const out: Shape[] = []
    for (const c of Array.from(section.children)) out.push(...walk(c))
    return out
  })
}

test("a card's structure for each structural fixture is the baseline's: its boxes, borders and insets, what contains what", async ({ browser }) => {
  const api = own.api
  const { s } = await launch(api, sessions, 'e2e chat card structure', 'asker-proto')
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const shapes: Record<string, { state: string; shape: Shape[] }> = {}
  const wire = cardWire(page, s.id)
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, api, s.id)
    await toChat(api, s.id, view)
    const chat = page.locator('[data-chat-view]')
    for (const [i, name] of FIXTURES.entries()) {
      await say(page, `ask json ${name}`)
      budget(8 * STEP_MS + 3 * LONG_MS)
      // The fixture's card: the i-th question of the chat, open once its input is read, or refused.
      const q = chat.locator('[data-permission-question]').nth(i)
      await expect(q).toBeVisible({ timeout: LONG_MS })
      const state = (await q.getAttribute('data-permission-state')) ?? ''
      if (state === 'open') {
        // Its whole input drawn: short at once, a long one once its line is opened.
        await expect(q.locator('[data-permission-whole], button[data-permission-line]').first()).toBeVisible({ timeout: LONG_MS })
        if ((await lineButton(q).count()) > 0) await lineButton(q).click()
        await expect(q.locator('[data-permission-whole]')).toBeVisible({ timeout: LONG_MS })
      }
      shapes[name] = { state, shape: await shapeOf(q) }
      // Every text node of its stretch lies in a piece, and its text is the card's whole (a refused one's, its head's).
      await expect.poll(() => [...wire.entries.values()].filter((e) => e.state !== undefined).length, { timeout: LONG_MS }).toBeGreaterThan(i)
      const entry = [...wire.entries.values()].sort((a, b) => a.seq - b.seq)[i]!
      const drawn = await drawnCard(q)
      expect(drawn.strays, name).toEqual([])
      if (state === 'open') {
        await expect.poll(() => wire.cards.has(entry.seq), { timeout: LONG_MS }).toBe(true)
        expect(drawn.leaves, name).toEqual(cardLeaves(wire.cards.get(entry.seq)!).texts)
      } else expect(drawn.leaves.join('\n'), name).toBe(entry.head?.text ?? '')
      if (state === 'open') {
        await q.locator('[data-permission-deny]').click()
        await expect(q).toHaveAttribute('data-permission-state', 'denied', { timeout: LONG_MS })
      }
      await expect(chat.locator('[data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', /./, { timeout: LONG_MS })
    }
  } finally {
    await page.context().close()
  }
  if (process.env.CONDUCTOR_E2E_CARD_STRUCTURE === 'write') {
    writeFileSync(BASELINE, `${JSON.stringify(shapes, null, 1)}\n`)
    return
  }
  expect(shapes).toEqual(JSON.parse(readFileSync(BASELINE, 'utf8')))
})
