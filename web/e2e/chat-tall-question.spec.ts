import { writeFileSync } from 'node:fs'
import type { Browser, Locator, Page } from '@playwright/test'
import { dayPage, expect, test, type Session } from './fixtures'
import { budget, firstTurn, LONG_MS, openSession, say, STEP_MS, stubFile, toChat } from './chat-fixtures'
import { ownServer, type OwnServer } from './own-server'

// A question taller than the chat's pane (#1461): at the end of a chat it is read from its first line, and once it is over the end is
// followed again. Against the stub's Codex mode, whose turn talks on while its question waits, and its Claude Code mode, which can have
// two questions open together.

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('chat-tall-question', {
    agents: [
      { id: 'codex-proto', from: 'codex', env: { STUB_CODEX_VERSION: '0.172.0', STUB_NODE: process.execPath }, protocol: { name: 'codex-app-server' }, oneWord: true },
      { id: 'asker-proto', from: 'claude', env: { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath }, protocol: { name: 'claude-stream-json' } },
    ],
  })
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const LOW = [
  { width: 1440, height: 360 },
  { width: 390, height: 500, touch: true },
]
const chat = (page: Page) => page.locator('[data-chat-view]')
const scroller = (page: Page) => chat(page).locator('[data-chat-scroll]')
const box = (page: Page) => page.locator('[data-chat-box] textarea').first()
const cards = (page: Page) => chat(page).locator('[data-agent-question]')
const open = (page: Page) => chat(page).locator('[data-agent-question][data-permission-state="open"]')
const below = (page: Page) => scroller(page).evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight))
const atEnd = (page: Page) => expect.poll(() => below(page)).toBeLessThanOrEqual(1)
const paneHeight = (page: Page) => scroller(page).evaluate((el) => el.clientHeight)
const place = (page: Page) => scroller(page).evaluate((el) => el.scrollTop)
/** How far a card's top lies under the pane's: 12 px where its first line is read. */
const top = (card: Locator) => card.evaluate((el) => Math.round(el.getBoundingClientRect().top - el.closest('[data-chat-scroll]')!.getBoundingClientRect().top))
const atFirstLine = (card: Locator) => expect.poll(() => top(card)).toBe(12)
const isTall = async (page: Page, card: Locator) =>
  expect(await card.evaluate((el) => (el as HTMLElement).offsetHeight), 'the card is taller than its pane').toBeGreaterThan(await paneHeight(page))
/** The first choice pressed as it stands: nothing scrolls. */
const pick = (card: Locator) => card.locator('button[data-agent-question-choice]').first().evaluate((el: HTMLElement) => el.click())

/** The page's size observers, whose word a test can keep back (`sizes`): what the page has laid out and not yet been told of. */
async function gateSizes(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as { sizes: { held: boolean; kept: (() => void)[] } }
    w.sizes = { held: false, kept: [] }
    const Real = window.ResizeObserver
    window.ResizeObserver = class extends Real {
      constructor(tell: ResizeObserverCallback) {
        super((e, o) => (w.sizes.held ? void w.sizes.kept.push(() => tell(e, o)) : tell(e, o)))
      }
    }
  })
}
type Sizes = { sizes: { held: boolean; kept: (() => void)[] } }
const holdSizes = (page: Page) => page.evaluate(() => void ((window as unknown as Sizes).sizes.held = true))
/** Delivers what was kept back; it must hold the change the test made. */
async function tellSizes(page: Page) {
  const n = await page.evaluate(() => {
    const { sizes } = window as unknown as Sizes
    sizes.held = false
    const kept = sizes.kept.splice(0)
    kept.forEach((f) => f())
    return kept.length
  })
  expect(n, 'the observers had something to say').toBeGreaterThan(0)
}

/** A chat whose talk is taller than its pane. */
async function tall(browser: Browser, name: string, size: { width?: number; height?: number; touch?: boolean }, agentId = 'codex-proto') {
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId, name })
  sessions.push(s.id)
  const page = await dayPage(browser, { server: own.started, ...size })
  await gateSizes(page)
  const root = await openSession(page, s.id)
  await firstTurn(page, own.api, s.id)
  const thread = (await own.api.session(s.id)).agentSession?.id ?? ''
  expect(thread).not.toBe('')
  await toChat(own.api, s.id, root)
  await say(page, Array.from({ length: 30 }, (_, i) => `row ${i + 1}`).join('\n'))
  budget(LONG_MS)
  await expect(chat(page).locator('[data-chat-turn][data-turn-outcome="done"]').last()).toContainText('stub chat: row 1', { timeout: LONG_MS })
  await atEnd(page)
  let told = 0
  /** The turn under way says `n` lines more of its own. */
  const tell = async (n: number) => {
    budget(STEP_MS)
    writeFileSync(stubFile(own, thread, 'lines'), String((told += n)))
    await expect(chat(page).getByText(`stub line ${told}`, { exact: true })).toBeAttached()
  }
  /** The turn under way asks its question once more. */
  const again = () => writeFileSync(stubFile(own, thread, 'again'), 'again\n')
  return { page, s, tell, again }
}

/** The question asked at the end of the chat, and read from its first line. */
async function asked(page: Page, ask = 'question four talk on'): Promise<Locator> {
  await say(page, ask)
  budget(2 * STEP_MS + LONG_MS)
  await expect(open(page)).toHaveCount(1, { timeout: LONG_MS })
  await isTall(page, open(page))
  await atFirstLine(open(page))
  return cards(page).first()
}

async function finish(page: Page) {
  await say(page, 'finish')
  budget(LONG_MS)
  await expect(chat(page)).not.toHaveAttribute('data-turn-running', 'true', { timeout: LONG_MS })
  await atEnd(page)
}

for (const size of LOW) {
  for (const how of ['answered', 'answered in a second window', 'stopped'] as const)
    test(`a question taller than the pane is read from its first line, and ${how} the end is followed, at ${size.width}`, async ({ browser }) => {
      const { page, s, tell } = await tall(browser, `e2e tall ${how} ${size.width}`, size)
      const second = how === 'answered in a second window' ? await dayPage(browser, { server: own.started }) : undefined
      try {
        if (second) await openSession(second, s.id, 'protocol')
        const card = await asked(page)
        // Words that come under it leave it there.
        await tell(2)
        await atFirstLine(card)
        budget(3 * STEP_MS + 2 * LONG_MS)
        if (how === 'stopped') await page.locator('[data-chat-box]').getByRole('button', { name: 'Stop turn' }).click()
        else {
          if (second) await expect(open(second)).toHaveCount(1, { timeout: LONG_MS })
          await pick(second ? open(second) : card)
        }
        await expect(open(page)).toHaveCount(0, { timeout: LONG_MS })
        await atEnd(page)
        if (how !== 'stopped') {
          for (let i = 0; i < 12; i++) await tell(1)
          await atEnd(page)
        }
        // The next turn too, begun by nobody here: a message of one's own goes to the end anyway.
        if (how === 'answered in a second window') {
          await say(second!, 'finish')
          await expect(chat(page)).not.toHaveAttribute('data-turn-running', 'true', { timeout: LONG_MS })
          await say(second!, 'the next turn')
          await expect(chat(page)).toContainText('stub chat: the next turn', { timeout: LONG_MS })
          await atEnd(page)
        } else if (how === 'answered') await finish(page)
      } finally {
        await second?.context().close()
        await page.context().close()
      }
    })

  test(`of two tall questions the first keeps its first line until it is answered, then the second, then the end, at ${size.width}`, async ({ browser }) => {
    const { page, again } = await tall(browser, `e2e tall two ${size.width}`, size, 'asker-proto')
    try {
      const first = await asked(page, 'ask both')
      again()
      budget(8 * STEP_MS + 5 * LONG_MS)
      await expect(open(page)).toHaveCount(2, { timeout: LONG_MS })
      await atFirstLine(first)
      // The box taller, and as it was.
      const high = await paneHeight(page)
      await box(page).fill('one\ntwo\nthree')
      await expect.poll(() => paneHeight(page)).toBeLessThan(high)
      await atFirstLine(first)
      await box(page).fill('')
      await expect.poll(() => paneHeight(page)).toBe(high)
      await atFirstLine(first)
      // The chat opened anew: the first open one again.
      await page.reload()
      await expect(open(page)).toHaveCount(2, { timeout: LONG_MS })
      await expect(chat(page)).toContainText('stub chat: row 1', { timeout: LONG_MS })
      await atFirstLine(first)

      await pick(first)
      await expect(open(page)).toHaveCount(1, { timeout: LONG_MS })
      await atFirstLine(cards(page).nth(1))
      await pick(cards(page).nth(1))
      await expect(chat(page)).toContainText('stub was told: Red', { timeout: LONG_MS })
      await atEnd(page)
    } finally {
      await page.context().close()
    }
  })

  test(`a tall question that takes another's place is read from its first line, at ${size.width}`, async ({ browser }) => {
    const { page, tell, again } = await tall(browser, `e2e tall replaced ${size.width}`, size)
    try {
      await asked(page)
      await tell(2)
      again()
      budget(3 * STEP_MS + 2 * LONG_MS)
      await expect(cards(page)).toHaveCount(2, { timeout: LONG_MS })
      await expect(open(page)).toHaveCount(1)
      await atFirstLine(cards(page).nth(1))
      await tell(2)
      await atFirstLine(cards(page).nth(1))
      await pick(cards(page).nth(1))
      await expect(open(page)).toHaveCount(0, { timeout: LONG_MS })
      await tell(12)
      await atEnd(page)
    } finally {
      await page.context().close()
    }
  })
}

test('a tall question keeps its first line as the line that names one above it comes', async ({ browser }) => {
  const { page, again } = await tall(browser, 'e2e tall away', { width: 1440, height: 600 }, 'asker-proto')
  try {
    // The first fits as it comes; then the window is made low, and the second comes.
    await say(page, 'ask both')
    budget(4 * STEP_MS + 3 * LONG_MS)
    await expect(open(page)).toHaveCount(1, { timeout: LONG_MS })
    await atEnd(page)
    await page.setViewportSize({ width: 1440, height: 400 })
    await isTall(page, open(page))
    await atEnd(page)
    again()
    await expect(open(page)).toHaveCount(2, { timeout: LONG_MS })
    await expect(chat(page).locator('[data-chat-permission-away]')).toBeVisible()
    await atFirstLine(cards(page).nth(1))
    await pick(cards(page).nth(1))
    await expect(open(page)).toHaveCount(1, { timeout: LONG_MS })
    await atEnd(page)
  } finally {
    await page.context().close()
  }
})

test('one who scrolls up from the question is moved by nothing that comes', async ({ browser }) => {
  const { page, tell } = await tall(browser, 'e2e tall left', LOW[0]!)
  try {
    await asked(page)
    // Past the slack of the end, so that the end is not where they stand.
    await scroller(page).evaluate((el) => (el.scrollTop -= 40))
    await expect.poll(() => below(page)).toBeGreaterThan(48)
    const at = await place(page)
    await tell(12)
    expect(await place(page)).toBe(at)
    // Its end too: the first choice pressed from there.
    await pick(open(page))
    budget(LONG_MS)
    await expect(open(page)).toHaveCount(0, { timeout: LONG_MS })
    await tell(3)
    expect(await place(page)).toBe(at)
  } finally {
    await page.context().close()
  }
})

test('a question that just fits its pane changes nothing: the end is followed', async ({ browser }) => {
  const { page, again } = await tall(browser, 'e2e tall fits', { width: 1440, height: 700 }, 'asker-proto')
  try {
    await say(page, 'ask both')
    budget(6 * STEP_MS + 3 * LONG_MS)
    await expect(open(page)).toHaveCount(1, { timeout: LONG_MS })
    await atEnd(page)
    // The pane made 23 px higher than the card.
    const height = await open(page).evaluate((el) => (el as HTMLElement).offsetHeight)
    await page.setViewportSize({ width: 1440, height: 700 + height + 23 - (await paneHeight(page)) })
    await expect.poll(() => paneHeight(page)).toBe(height + 23)
    await atEnd(page)
    await box(page).fill('one\ntwo')
    await expect.poll(() => paneHeight(page)).toBeLessThan(height + 23)
    await atEnd(page)
    await box(page).fill('')
    await expect.poll(() => paneHeight(page)).toBe(height + 23)
    await atEnd(page)
    again()
    await expect(open(page)).toHaveCount(2, { timeout: LONG_MS })
    await atEnd(page)
  } finally {
    await page.context().close()
  }
})

test('the talk goes on before the page is told of a lower pane: one at the end stays there, one further up stays where they read', async ({ browser }) => {
  const { page, tell } = await tall(browser, 'e2e tall gap', { width: 1440, height: 700 })
  try {
    // A question of five choices stays text: the turn talks on with no card.
    await say(page, 'question five talk on')
    await tell(1)
    await atEnd(page)
    const lower = async () => {
      await holdSizes(page)
      const high = await paneHeight(page)
      await page.setViewportSize({ width: 1440, height: (page.viewportSize()?.height ?? 0) - 80 })
      await expect.poll(() => paneHeight(page)).toBe(high - 80)
    }
    await lower()
    await tell(1)
    await atEnd(page)
    await tellSizes(page)
    await atEnd(page)
    await tell(1)
    await atEnd(page)

    await scroller(page).evaluate((el) => (el.scrollTop -= 200))
    await expect.poll(() => below(page)).toBeGreaterThan(100)
    // Two frames: the page has looked at the scroll.
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))
    const at = await place(page)
    await lower()
    await tell(1)
    expect(await place(page)).toBe(at)
    await tellSizes(page)
    await tell(1)
    expect(await place(page)).toBe(at)
  } finally {
    await page.context().close()
  }
})

test('a tall question that comes before the page is told of a lower pane is read from its first line', async ({ browser }) => {
  const { page, tell } = await tall(browser, 'e2e tall gap question', { width: 1440, height: 440 })
  // From another window: a message of the reader's own would take them to the end.
  const second = await dayPage(browser, { server: own.started })
  try {
    await openSession(second, sessions.at(-1)!, 'protocol')
    await holdSizes(page)
    const high = await paneHeight(page)
    await page.setViewportSize({ width: 1440, height: 360 })
    await expect.poll(() => paneHeight(page)).toBe(high - 80)
    await say(second, 'question four talk on')
    budget(LONG_MS)
    await expect(open(page)).toHaveCount(1, { timeout: LONG_MS })
    await isTall(page, open(page))
    await atFirstLine(open(page))
    await tellSizes(page)
    await atFirstLine(open(page))
    await tell(2)
    await atFirstLine(open(page))
  } finally {
    await second.context().close()
    await page.context().close()
  }
})
