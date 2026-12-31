import { writeFileSync } from 'node:fs'
import type { Browser, Locator, Page, WebSocketRoute } from '@playwright/test'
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
      // One that opens straight in Chat, by its prompt.
      { id: 'claude-open', from: 'claude', env: { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath }, promptShape: String.raw`(?m)^> ?[^\n]*\s*\z`, protocol: { name: 'claude-stream-json' } },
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
  { width: 390, height: 440, touch: true },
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
/** Well past the pane: at its first line its reader is no longer near the end. */
const isTall = async (page: Page, card: Locator) =>
  expect(await card.evaluate((el) => (el as HTMLElement).offsetHeight), 'the card is taller than its pane').toBeGreaterThan((await paneHeight(page)) + 24)
/** The first choice pressed by the page's own mouse where it stands in view: nothing scrolls first. */
async function press(page: Page, card: Locator, choice = 0) {
  const at = await card.locator('button[data-agent-question-choice]').nth(choice).evaluate((el) => {
    const b = el.getBoundingClientRect(), s = el.closest('[data-chat-scroll]')!.getBoundingClientRect()
    const top = Math.max(b.top, s.top), bottom = Math.min(b.bottom, s.bottom)
    return { x: b.left + 40, y: (top + bottom) / 2, seen: bottom - top }
  })
  expect(at.seen, 'the choice is in view').toBeGreaterThan(8)
  await page.mouse.click(at.x, at.y)
}
const settled = (page: Page) => page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))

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

/** The page's session socket, whose messages a test can keep back, or answer in the server's place. */
interface Wire { hold?: (text: string) => boolean; refuse?: (text: string) => boolean; passed: string[]; kept: (() => void)[]; release: () => void; drop: () => void }
const wires = new WeakMap<Page, Wire>()
async function tapWire(page: Page) {
  const wire: Wire = { passed: [], kept: [], drop: () => {}, release: () => {
    wire.hold = undefined
    wire.kept.splice(0).forEach((f) => f())
  } }
  wires.set(page, wire)
  const said = (m: string | Buffer) => (typeof m === 'string' ? m : m.toString('utf8'))
  await page.routeWebSocket((url) => url.pathname.startsWith('/ws/sessions/'), (ws: WebSocketRoute) => {
    const server = ws.connectToServer()
    wire.drop = () => {
      void server.close()
      void ws.close({ code: 1012 })
    }
    ws.onMessage((m) => {
      const text = said(m)
      const requestId = /"reqId":"([^"]+)"/.exec(text)?.[1]
      const code = text.includes('"permission_answer"') ? 'question_answered' : 'transcript_gone'
      if (requestId && (code === 'question_answered' || text.includes('"transcript_get"')) && wire.refuse?.(text)) {
        wire.passed.push(`refused ${code}`)
        ws.send(Buffer.concat([Buffer.from([0x03]), Buffer.from(JSON.stringify({ t: 'error', requestId, code, message: 'Refused.' }))]))
      }
      else server.send(m)
    })
    server.onMessage((m) => {
      const pass = () => {
        wire.passed.push(said(m).slice(0, 200))
        ws.send(m)
      }
      if (wire.hold?.(said(m)) || (wire.hold && wire.kept.length && said(m).includes('"t":"entry"') && wire.hold('"t":"entry"'))) wire.kept.push(pass)
      else pass()
    })
  })
}
/** The two words on an answer, in the order asked for: its card's entry (`closed`), and that it was taken. */
async function inOrder(page: Page, first: 'closed' | 'taken', give: () => Promise<void>, closed: Locator) {
  const wire = wires.get(page)!
  wire.passed.length = 0
  wire.hold = (text) => (first === 'closed' ? text.includes('"answer_ok"') : text.includes('"t":"entry"'))
  await give()
  if (first === 'closed') await expect(closed).not.toHaveAttribute('data-permission-state', 'open', { timeout: LONG_MS })
  else await expect.poll(() => wire.passed.some((t) => t.includes('"answer_ok"')), { timeout: LONG_MS }).toBe(true)
  await expect.poll(() => wire.kept.length, { timeout: LONG_MS }).toBeGreaterThan(0)
  await settled(page)
  wire.release()
  await expect(closed).not.toHaveAttribute('data-permission-state', 'open', { timeout: LONG_MS })
}

/** A chat whose talk is taller than its pane. */
async function tall(browser: Browser, name: string, size: { width?: number; height?: number; touch?: boolean }, agentId = 'codex-proto') {
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId, name })
  sessions.push(s.id)
  const page = await dayPage(browser, { server: own.started, ...size })
  await gateSizes(page)
  await tapWire(page)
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
  const again = () => writeFileSync(stubFile(own, thread, 'again'), '1')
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

const ended = (page: Page) => expect(chat(page)).not.toHaveAttribute('data-turn-running', 'true', { timeout: LONG_MS })
/** Another window of the operator's on the session. */
async function another(browser: Browser, id: string) {
  const p = await dayPage(browser, { server: own.started })
  await openSession(p, id, 'protocol')
  return p
}
const none = (page: Page, count = 0) => expect(open(page)).toHaveCount(count, { timeout: LONG_MS })

for (const size of LOW) {
  for (const how of ['the mouse', 'Tab and Enter'] as const)
    test(`a tall question is read from its first line; answered by ${how} the chat goes on to its end, at ${size.width}`, async ({ browser }) => {
      const { page, tell } = await tall(browser, `e2e tall ${how} ${size.width}`, size)
      try {
        const card = await asked(page)
        budget(3 * STEP_MS + 2 * LONG_MS)
        if (how === 'the mouse') await press(page, card)
        else {
          // From the talk above the card, as a person who tabs through the page; the last choice lies under the pane.
          await card.locator('button[data-agent-question-choice]').first().evaluate((el: HTMLElement) => el.focus({ preventScroll: true }))
          for (let i = 0; i < 3; i++) await page.keyboard.press('Tab')
          await page.keyboard.press('Enter')
        }
        await none(page)
        await atEnd(page)
        for (let i = 0; i < 12; i++) await tell(1)
        await atEnd(page)
      } finally {
        await page.context().close()
      }
    })

  test(`of two tall questions the first keeps its first line until it is answered, then the second, then the end, at ${size.width}`, async ({ browser }) => {
    const { page, again } = await tall(browser, `e2e tall two ${size.width}`, size, 'asker-proto')
    try {
      const first = await asked(page, 'ask both')
      again()
      budget(6 * STEP_MS + 4 * LONG_MS)
      await none(page, 2)
      await atFirstLine(first)
      await press(page, first)
      await none(page, 1)
      await atFirstLine(cards(page).nth(1))
      await press(page, cards(page).nth(1))
      await expect(chat(page)).toContainText('stub was told: Red', { timeout: LONG_MS })
      await atEnd(page)
    } finally {
      await page.context().close()
    }
  })
}

test('a choice pressed from the middle of the card takes the chat on too', async ({ browser }) => {
  const { page, tell } = await tall(browser, 'e2e tall middle', LOW[0]!)
  try {
    const card = await asked(page)
    await tell(8)
    await scroller(page).evaluate((el) => (el.scrollTop += 60))
    await settled(page)
    budget(LONG_MS)
    await press(page, card, 2)
    await none(page)
    await atEnd(page)
    await tell(6)
    await atEnd(page)
  } finally {
    await page.context().close()
  }
})

for (const first of ['closed', 'taken'] as const) {
  for (const plan of ['tall', 'fitting'] as const)
    test(`a ${plan} plan sent back through the box shows the tall question under it, ${first} first`, async ({ browser }) => {
      const { page, again } = await tall(browser, `e2e tall plan ${plan} ${first}`, plan === 'tall' ? LOW[0]! : { width: 1440, height: 400 }, 'asker-proto')
      try {
        await say(page, `ask plan ${plan === 'tall' ? 'alone' : 'single'} and colour`)
        budget(6 * STEP_MS + 5 * LONG_MS)
        const card = chat(page).locator('[data-agent-plan]')
        await expect(card.locator('[data-agent-plan-text]')).toContainText('Plan 1', { timeout: LONG_MS })
        again()
        await expect(open(page)).toHaveCount(1, { timeout: LONG_MS })
        await box(page).fill('Use tabs.')
        await isTall(page, open(page))
        await inOrder(page, first, () => page.locator('[data-chat-box]').getByRole('button', { name: 'Send back' }).click(), card)
        await expect(card.locator('[data-agent-plan-typed]')).toHaveText('Use tabs.')
        await atFirstLine(open(page))
        await press(page, open(page))
        await expect(chat(page)).toContainText('stub was told: Red', { timeout: LONG_MS })
        await atEnd(page)
      } finally {
        await page.context().close()
      }
    })

  test(`a long typed answer to a tall question leaves the reply in view, ${first} first`, async ({ browser }) => {
    const { page, tell } = await tall(browser, `e2e tall typed ${first}`, LOW[1]!)
    try {
      const card = await asked(page)
      budget(4 * STEP_MS + 3 * LONG_MS)
      const words = card.locator('[data-agent-question-text]')
      await words.fill('a longer answer in my own words, '.repeat(6).trim())
      await inOrder(page, first, () => words.press('Enter'), card)
      expect(await card.locator('[data-agent-question-typed]').evaluate((el) => (el as HTMLElement).offsetHeight)).toBeGreaterThan(70)
      await atEnd(page)
      await tell(12)
      await atEnd(page)
    } finally {
      await page.context().close()
    }
  })
}

test('an answer refused moves nothing, and takes nothing from the answer given beside it', async ({ browser }) => {
  const { page, again } = await tall(browser, 'e2e tall refused', LOW[0]!, 'asker-proto')
  try {
    const first = await asked(page, 'ask both')
    again()
    budget(5 * STEP_MS + 4 * LONG_MS)
    await none(page, 2)
    const second = cards(page).nth(1)
    const id = await second.getAttribute('data-question')
    wires.get(page)!.refuse = (text) => text.includes(id!)
    const choice = (c: Locator) => c.locator('button[data-agent-question-choice]').first()
    const at = await place(page)
    await choice(second).evaluate((el: HTMLElement) => el.click())
    await expect(second.locator('[data-permission-said]')).toHaveText(/\S/, { timeout: STEP_MS })
    await expect(second.locator('[data-permission-said]')).not.toHaveText('The answer was not sent.')
    await settled(page)
    expect(await place(page)).toBe(at)
    // Both pressed at once.
    await page.evaluate(() => document.querySelectorAll('[data-agent-question]').forEach((c) => c.querySelector<HTMLElement>('button[data-agent-question-choice]')!.click()))
    await none(page, 1)
    await atFirstLine(second)
    await expect(first).toHaveAttribute('data-permission-state', 'allowed')
  } finally {
    await page.context().close()
  }
})

for (const how of ['answered in another window', 'stopped'] as const) {
  test(`one at a tall question's first line is moved by nothing as it is ${how}`, async ({ browser }) => {
    const { page, s, tell } = await tall(browser, `e2e tall stays ${how}`, LOW[0]!)
    const second = await another(browser, s.id)
    try {
      // Its words alone are taller than the pane: closed, its card still is.
      const card = await asked(page, 'question long talk on')
      budget(3 * STEP_MS + 3 * LONG_MS)
      if (how === 'stopped') await second.locator('[data-chat-box]').getByRole('button', { name: 'Stop turn' }).click()
      else await open(second).locator('button[data-agent-question-choice]').first().click()
      await none(page)
      await settled(page)
      expect(Math.abs((await top(card)) - 12), 'the card stands where it stood').toBeLessThanOrEqual(1)
      expect(await card.evaluate((el) => (el as HTMLElement).offsetHeight)).toBeGreaterThan(await paneHeight(page))
      if (how !== 'stopped') await tell(6)
      else await say(second, 'the next turn')
      if (how === 'stopped') await expect(chat(page)).toContainText('stub chat: the next turn', { timeout: LONG_MS })
      expect(Math.abs((await top(card)) - 12), 'the card stands where it stood').toBeLessThanOrEqual(1)
    } finally {
      await second.context().close()
      await page.context().close()
    }
  })
}

test('a question whose card gets short as another window answers it leaves its reader at the end, and the reply is followed', async ({ browser }) => {
  const { page, s, tell } = await tall(browser, 'e2e tall short', LOW[0]!)
  const second = await another(browser, s.id)
  try {
    await asked(page)
    budget(2 * LONG_MS)
    await open(second).locator('button[data-agent-question-choice]').first().click()
    await none(page)
    await tell(12)
    await atEnd(page)
  } finally {
    await second.context().close()
    await page.context().close()
  }
})

test('one who reads further up is moved by nothing: a reply, a question, its answer elsewhere, its turn stopped', async ({ browser }) => {
  const { page, s, tell, again } = await tall(browser, 'e2e tall left', LOW[0]!)
  const second = await another(browser, s.id)
  try {
    await asked(page)
    await scroller(page).evaluate((el) => (el.scrollTop -= 200))
    await settled(page)
    const at = await place(page)
    budget(6 * STEP_MS + 5 * LONG_MS)
    await tell(12)
    expect(await place(page)).toBe(at)
    again()
    await expect(cards(page)).toHaveCount(2, { timeout: LONG_MS })
    await settled(page)
    expect(await place(page)).toBe(at)
    await open(second).locator('button[data-agent-question-choice]').first().click()
    await none(page)
    await tell(3)
    expect(await place(page)).toBe(at)
    await second.locator('[data-chat-box]').getByRole('button', { name: 'Stop turn' }).click()
    await ended(page)
    await settled(page)
    expect(await place(page)).toBe(at)
  } finally {
    await second.context().close()
    await page.context().close()
  }
})

test('a question at its first line keeps its place as the box grows and a file opens', async ({ browser }) => {
  const { page } = await tall(browser, 'e2e tall room', LOW[0]!)
  try {
    await say(page, 'edit please')
    budget(4 * STEP_MS + 2 * LONG_MS)
    await expect(chat(page).locator('[data-file-change-open-diff]')).toHaveCount(1, { timeout: LONG_MS })
    await ended(page)
    const card = await asked(page)
    const shape = () => scroller(page).evaluate((el) => `${el.clientWidth}x${el.clientHeight}`)
    let was = await shape()
    await box(page).fill('one\ntwo\nthree')
    await expect.poll(shape).not.toBe(was)
    await settled(page)
    await atFirstLine(card)
    was = await shape()
    await chat(page).locator('[data-file-change-open-diff]').evaluate((el: HTMLElement) => el.click())
    await expect(page.locator('[data-editor-tab]').filter({ hasText: 'notes.txt' })).toBeVisible({ timeout: STEP_MS })
    await expect.poll(shape).not.toBe(was)
    await settled(page)
    await atFirstLine(card)
  } finally {
    await page.context().close()
  }
})

test('a question that just fits changes nothing, and one past the pane by a hair is followed as one that fits', async ({ browser }) => {
  const { page, tell } = await tall(browser, 'e2e tall fits', { width: 1440, height: 700 })
  try {
    await say(page, 'question four talk on')
    budget(5 * STEP_MS + 3 * LONG_MS)
    await none(page, 1)
    await atEnd(page)
    const height = await open(page).evaluate((el) => (el as HTMLElement).offsetHeight)
    const pane = async (high: number) => {
      await page.setViewportSize({ width: 1440, height: page.viewportSize()!.height + high - (await paneHeight(page)) })
      await expect.poll(() => paneHeight(page)).toBe(high)
    }
    for (const more of [25, -10]) {
      await pane(height + more)
      await atEnd(page)
      await tell(1)
      await atEnd(page)
    }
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

test('lines pasted into the box while the agent talks leave its reader at the end', async ({ browser }) => {
  const { page, tell } = await tall(browser, 'e2e tall paste', { width: 1440, height: 700 })
  try {
    await say(page, 'question five talk on')
    await tell(1)
    await holdSizes(page)
    const high = await paneHeight(page)
    await box(page).fill(Array.from({ length: 6 }, (_, i) => `line ${i + 1}`).join('\n'))
    await expect.poll(() => paneHeight(page)).toBeLessThan(high - 48)
    await tell(1)
    await atEnd(page)
    await tellSizes(page)
    await atEnd(page)
    await tell(3)
    await atEnd(page)
  } finally {
    await page.context().close()
  }
})

for (const [ask, count, talk] of [
  ['ask both', 2, 'short'],
  ['ask three', 3, 'short'],
  ['ask both', 2, 'long'],
] as const)
  test(`a chat of a ${talk} talk opened anew with ${count} tall questions, never in a terminal, is read from the first of them, then the next, then the end`, async ({ browser }) => {
    const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude-open', name: `e2e tall straight ${talk} ${count}`, way: 'protocol' })
    sessions.push(s.id)
    const page = await dayPage(browser, { server: own.started, ...LOW[0]! })
    await tapWire(page)
    try {
      budget(10 * STEP_MS + 10 * LONG_MS)
      await openSession(page, s.id, 'protocol')
      let conv = ''
      await expect
        .poll(async () => {
          const now = await own.api.session(s.id)
          conv = now.way === 'protocol' && now.agentSession?.id !== s.agentSession?.id ? (now.agentSession?.id ?? '') : ''
          return conv
        }, { timeout: LONG_MS })
        .not.toBe('')
      await expect(chat(page).locator('[data-chat-starting]')).toHaveCount(0, { timeout: LONG_MS })
      await say(page, Array.from({ length: 30 }, (_, i) => `row ${i + 1}`).join('\n'))
      await expect(chat(page).locator('[data-chat-turn][data-turn-outcome="done"]').last()).toContainText('stub chat: row 1', { timeout: LONG_MS })
      if (talk === 'long') {
        await say(page, 'many')
        await expect(chat(page).locator('[data-chat-turn][data-turn-outcome="done"]').last()).toContainText('stub chat: many', { timeout: LONG_MS })
      }
      await say(page, ask)
      for (let n = 1; n <= count; n++) {
        if (n > 1) writeFileSync(stubFile(own, conv, 'again'), String(n - 1))
        await expect(open(page)).toHaveCount(n, { timeout: LONG_MS })
      }
      const wire = wires.get(page)!
      wire.passed.length = 0
      await page.reload()
      await expect(open(page)).toHaveCount(count, { timeout: LONG_MS })
      await expect(chat(page)).toContainText('stub chat: row 1', { timeout: LONG_MS })
      await expect(chat(page).locator('[data-notice-code="moved"]')).toHaveCount(0)
      // The open questions first, then the oldest entries, then, of a long talk, the ones between.
      const pages = () => wire.passed.filter((t) => t.includes('{"t":"page","entries"')).length
      await expect.poll(pages, { timeout: LONG_MS }).toBe(talk === 'long' ? 3 : 2)
      if (talk === 'long') await expect(chat(page)).toContainText('piece 150 ')
      await settled(page)
      for (let n = 0; n < count; n++) {
        await isTall(page, cards(page).nth(n))
        await atFirstLine(cards(page).nth(n))
        await press(page, cards(page).nth(n))
        await expect(open(page)).toHaveCount(count - n - 1, { timeout: LONG_MS })
      }
      await expect(chat(page)).toContainText('stub was told: Red', { timeout: LONG_MS })
      await atEnd(page)
    } finally {
      await page.context().close()
    }
  })

test('a chat whose read-back was refused moves nobody who reads further up as its connection is made again', async ({ browser }) => {
  const { page } = await tall(browser, 'e2e tall again', LOW[0]!, 'asker-proto')
  try {
    budget(8 * STEP_MS + 6 * LONG_MS)
    // More than a replay brings: the page reads the rest back.
    for (const n of [1, 2]) {
      await say(page, `many ${n}`)
      await expect(chat(page).locator('[data-chat-turn][data-turn-outcome="done"]').last()).toContainText(`stub chat: many ${n}`, { timeout: LONG_MS })
    }
    const wire = wires.get(page)!
    const pages = () => wire.passed.filter((t) => t.includes('{"t":"page","entries"')).length
    wire.refuse = (text) => text.includes('"before"')
    const refused = async (go: () => Promise<unknown>) => {
      wire.passed.length = 0
      await go()
      await expect.poll(() => wire.passed.includes('refused transcript_gone'), { timeout: LONG_MS }).toBe(true)
      expect(pages()).toBeGreaterThan(1)
      await settled(page)
    }
    await refused(() => page.reload())
    await atEnd(page)
    await scroller(page).evaluate((el) => (el.scrollTop -= 600))
    await settled(page)
    const at = await place(page)
    await refused(async () => {
      wire.drop()
      await page.getByRole('button', { name: 'Reconnect', exact: true }).click({ timeout: LONG_MS })
    })
    expect(await place(page)).toBe(at)
  } finally {
    await page.context().close()
  }
})

test('several lines sent from further up are followed, though their reply comes before the page is told of its size', async ({ browser }) => {
  const { page } = await tall(browser, 'e2e tall lines', { width: 1440, height: 700 })
  try {
    budget(3 * STEP_MS + 2 * LONG_MS)
    await scroller(page).evaluate((el) => (el.scrollTop -= 300))
    const high = await paneHeight(page)
    await box(page).fill(Array.from({ length: 6 }, (_, i) => `line ${i + 1}`).join('\n'))
    await expect.poll(() => paneHeight(page)).toBeLessThan(high - 48)
    await settled(page)
    // The next frame's words, the sizes and the scrolls, come after the reply.
    await holdSizes(page)
    await page.evaluate(() => window.addEventListener('scroll', (e) => (window as unknown as Sizes).sizes.held && e.stopImmediatePropagation(), { capture: true }))
    await box(page).press('Enter')
    await expect(chat(page)).toContainText('stub chat: line 1', { timeout: LONG_MS })
    await ended(page)
    await atEnd(page)
    await tellSizes(page)
    await atEnd(page)
  } finally {
    await page.context().close()
  }
})

for (const how of ['a turn', 'a turn, Terminal and back'] as const)
  test(`an empty chat whose connection is made again after ${how} in another window opens the tall question at its first line`, async ({ browser }) => {
    const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude-open', name: `e2e tall empty ${how.length}`, way: 'protocol' })
    sessions.push(s.id)
    const page = await dayPage(browser, { server: own.started, ...LOW[0]! })
    await tapWire(page)
    const second = await dayPage(browser, { server: own.started })
    try {
      budget(12 * STEP_MS + 8 * LONG_MS)
      await openSession(page, s.id, 'protocol')
      await expect(chat(page).locator('[data-chat-starting]')).toHaveCount(0, { timeout: LONG_MS })
      await expect(chat(page)).toHaveAttribute('data-chat-entries', '0')
      wires.get(page)!.drop()
      const again = page.getByRole('button', { name: 'Reconnect', exact: true })
      await expect(again).toBeVisible({ timeout: LONG_MS })
      const root = await openSession(second, s.id, 'protocol')
      await say(second, Array.from({ length: 30 }, (_, i) => `row ${i + 1}`).join('\n'))
      await expect(chat(second).locator('[data-chat-turn][data-turn-outcome="done"]').last()).toContainText('stub chat: row 1', { timeout: LONG_MS })
      if (how !== 'a turn')
        for (const way of ['terminal', 'protocol'] as const) {
          await second.locator(`[data-way-side="${way}"]`).click()
          await expect(root).toHaveAttribute('data-session-way', way, { timeout: LONG_MS })
        }
      await say(second, 'ask both')
      await none(second, 1)
      await again.click()
      await none(page, 1)
      await expect(chat(page)).toContainText('stub chat: row 1', { timeout: LONG_MS })
      await settled(page)
      await isTall(page, open(page))
      await atFirstLine(open(page))
    } finally {
      await second.context().close()
      await page.context().close()
    }
  })
