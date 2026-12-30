import type { Browser, Locator, Page } from '@playwright/test'
import { dayPage, expect, test, type Session } from './fixtures'
import { stubFiles } from './held-helpers'
import { ownServer, type OwnServer } from './own-server'

// Needs you, a press never answers a board nobody has read (#1436): a board rests for a second as it appears, a held key answers one
// question, and after this window's own answer the page goes to the next. On a server of the spec's own, with real sessions of the stub:
// what was answered is read from the session's record and from what the stub was typed, never from the page. The page's clock is held
// (page.clock) before a press and run forward by the test, so nothing here waits a second out or races one.

/** A board's rest (useAnswerRest's ANSWER_REST_MS). */
const REST_MS = 1000

let own: OwnServer
const made: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('answer-keys')
})
test.afterAll(async () => {
  await own?.stop()
})
test.afterEach(async () => {
  for (const id of made.splice(0)) await own.api.stopSession(id)
})

interface Choice {
  label: string
  input: string
  mode?: boolean
}
const YES_NO: Choice[] = [
  { label: 'Yes', input: 'yes\r' },
  { label: 'No', input: 'no\r' },
]

/** A question on `s`, replacing the one it asks: its id. */
async function asks(s: Session, message: string, options: Choice[] = []): Promise<string> {
  return (await own.api.ok<{ attention: { id: string } }>('POST', `/api/sessions/${s.id}/attention`, { state: 'needs_input', message, ...(options.length ? { options } : {}) })).attention.id
}

/** A session of its own that asks: its item, what its record says of the question, and the lines the stub was entered. */
async function question(name: string, message: string, options: Choice[] = []) {
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name })
  made.push(s.id)
  const q = await asks(s, message, options)
  await expect.poll(async () => (await own.api.session(s.id)).agentSession?.id ?? '', { message: "the agent's session is known" }).not.toBe('')
  const stub = stubFiles(own.home, await own.api.session(s.id))
  return {
    s,
    ref: `question:${s.id}/${q}`,
    /** The question the session asks now: this one's id while it still asks. */
    asked: async () => {
      const a = (await own.api.session(s.id)).attention
      return a?.state === 'needs_input' ? a.id : ''
    },
    q,
    lines: () => stub.typedLines().split('\n').filter(Boolean),
    entered: stub.entered,
  }
}
type Question = Awaited<ReturnType<typeof question>>

/** Answered with `line`, entered once and nothing beside it. */
async function answeredWith(o: Question, line: string) {
  await expect.poll(o.lines, { message: `${o.s.name} was entered its answer` }).toEqual([line])
  expect(await o.asked()).not.toBe(o.q)
}
/** Still asks its question, and was typed nothing. */
async function stillAsks(o: Question) {
  expect(await o.asked(), `${o.s.name} still asks`).toBe(o.q)
  expect(o.lines()).toEqual([])
}

const card = (page: Page, o: { ref: string }) => page.locator(`[data-inbox-item="${o.ref}"]`)
const choice = (page: Page, o: { ref: string }, label: string) => card(page, o).locator(`[data-inbox-action="answer"][data-action-label="${label}"]`)

/** Holds the page's clock, a moment on from what it reads: read again when a busy machine took longer than that to say so. */
async function pause(page: Page) {
  await expect(async () => page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000))).toPass()
}

/** Needs you with `at` open (the oldest by itself when none is named), its clock held. */
async function held(browser: Browser, at?: { ref: string }, size: { width?: number; height?: number; touch?: boolean } = {}): Promise<Page> {
  const page = await dayPage(browser, { server: own.started, path: '/settings', ...size })
  await page.clock.install()
  await page.goto(at ? `/decisions?item=${encodeURIComponent(at.ref)}` : '/decisions')
  await expect(page.locator('[data-decisions]')).toBeVisible()
  await pause(page)
  return page
}

/**
 * `what` drawn after the page changed its address: the clock run a frame at a time until it is, since the framework paints once before
 * it goes to another address (Nuxt's navigation repaint), and a held clock paints nothing. It stops as soon as `what` is there, so a
 * board that has just appeared still rests.
 */
async function drawn(page: Page, what: Locator) {
  await expect
    .poll(async () => {
      if (await what.isVisible()) return true
      await page.clock.runFor(20)
      return false
    })
    .toBe(true)
}

/** The board of `o` is drawn and rests: each answer of it disabled. */
async function rests(page: Page, o: Question, label = 'Yes') {
  await drawn(page, card(page, o))
  await expect(card(page, o).locator('[data-inbox-actions]')).toHaveAttribute('data-resting', 'true')
  await expect(choice(page, o, label)).toBeDisabled()
}

/** The page's clock moved past a rest: the board of `o` takes a press. */
async function lights(page: Page, o: Question, label = 'Yes') {
  await expect(card(page, o)).toBeVisible()
  await page.clock.runFor(REST_MS)
  await expect(choice(page, o, label)).toBeEnabled()
}

async function centre(l: Locator): Promise<[number, number]> {
  const b = (await l.boundingBox())!
  return [b.x + b.width / 2, b.y + b.height / 2]
}

test('two clicks on one spot answer the first question; the board that takes its place rests, then takes a press', async ({ browser }) => {
  const a = await question('click a', 'First?', YES_NO)
  const b = await question('click b', 'Second?', YES_NO)
  const page = await held(browser)
  await lights(page, a)
  const [x, y] = await centre(choice(page, a, 'Yes'))
  await page.mouse.click(x, y)
  await page.mouse.click(x, y)
  await rests(page, b)
  await page.mouse.click(...(await centre(choice(page, b, 'Yes'))))
  await answeredWith(a, 'yes')
  await stillAsks(b)
  await lights(page, b)
  await choice(page, b, 'No').click()
  await answeredWith(b, 'no')
})

test('Enter held on a focused answer answers one question', async ({ browser }) => {
  const a = await question('enter a', 'First?', YES_NO)
  const b = await question('enter b', 'Second?', YES_NO)
  const page = await held(browser)
  await lights(page, a)
  await choice(page, a, 'Yes').focus()
  for (let i = 0; i < 4; i++) await page.keyboard.down('Enter')
  await rests(page, b)
  await page.keyboard.down('Enter')
  // Lit, with the key still down and the focus on it: the repeats answer nothing, and the next press does.
  await lights(page, b)
  await choice(page, b, 'Yes').focus()
  for (let i = 0; i < 4; i++) await page.keyboard.down('Enter')
  await answeredWith(a, 'yes')
  await stillAsks(b)
  await page.keyboard.up('Enter')
  await page.keyboard.press('Enter')
  await answeredWith(b, 'yes')
})

test('a board whose question changes in place rests again, and one a read leaves as it was does not', async ({ browser }) => {
  const a = await question('in place', 'Which way?', YES_NO)
  let shown = await own.api.ok<{ item: { question: string; revision: string } }>('GET', `/api/inbox/item?ref=${encodeURIComponent(a.ref)}`)
  const page = await dayPage(browser, { server: own.started, path: '/settings' })
  let reads = 0
  await page.route((u) => u.pathname === '/api/inbox/item', async (route) => {
    await route.fulfill({ json: shown })
    reads++
  })
  await page.clock.install()
  await page.goto(`/decisions?item=${encodeURIComponent(a.ref)}`)
  await expect(card(page, a)).toBeVisible()
  await pause(page)
  await lights(page, a)
  // Another question comes: the list is read again, and the open item with it.
  const readAgain = async (name: string) => {
    const before = reads
    const o = await question(name, 'Another?', YES_NO)
    await expect(page.locator(`[data-inbox-row="${o.ref}"]`)).toBeVisible()
    await expect.poll(() => reads).toBeGreaterThan(before)
  }
  shown = { item: { ...shown.item, revision: 'moved' } }
  await readAgain('same words')
  await expect(choice(page, a, 'Yes')).toBeEnabled()
  shown = { item: { ...shown.item, question: 'Which way now?' } }
  await readAgain('other words')
  await expect(card(page, a).locator('[data-inbox-question]')).toHaveText('Which way now?')
  await rests(page, a)
  await lights(page, a)
})

test('on a phone the list shows after an answer, and a second tap on that spot answers nothing', async ({ browser }) => {
  const a = await question('phone a', 'First?', YES_NO)
  const b = await question('phone b', 'Second?', YES_NO)
  const page = await held(browser, a, { width: 390, height: 844, touch: true })
  await lights(page, a)
  const [x, y] = await centre(choice(page, a, 'Yes'))
  await page.touchscreen.tap(x, y)
  await drawn(page, page.locator(`[data-inbox-row="${b.ref}"]`))
  await expect(card(page, a)).toHaveCount(0)
  // The spot of b's row, then the spot of the first answer again: b opens at most, and rests.
  await page.touchscreen.tap(...(await centre(page.locator(`[data-inbox-row="${b.ref}"]`))))
  await rests(page, b)
  await page.touchscreen.tap(x, y)
  await answeredWith(a, 'yes')
  await stillAsks(b)
})

test('a question answered in another window leaves this one on it', async ({ browser }) => {
  const a = await question('window a', 'First?', YES_NO)
  const b = await question('window b', 'Second?', YES_NO)
  const page = await held(browser)
  await lights(page, a)
  const other = await held(browser, a)
  await lights(other, a)
  await choice(other, a, 'Yes').click()
  await answeredWith(a, 'yes')
  await drawn(other, card(other, b))
  await expect(card(page, a)).toBeVisible()
  await expect(card(page, a).locator('[data-inbox-action]')).toHaveCount(0)
  await page.clock.runFor(REST_MS)
  await page.keyboard.press('1')
  await expect(card(page, a)).toBeVisible()
  await stillAsks(b)
  expect(a.lines()).toEqual(['yes'])
})

test('a sentence typed in the field is entered into its session once, held Enter and all, and the page goes on', async ({ browser }) => {
  const a = await question('sentence a', 'Which name?')
  const b = await question('sentence b', 'Which other name?')
  const page = await held(browser, a)
  const send = (o: Question) => card(page, o).locator('[data-inbox-line-send]')
  await page.clock.runFor(REST_MS)
  await card(page, a).locator('[data-inbox-line-input]').fill('call it 1 thing')
  await expect(send(a)).toBeEnabled()
  for (let i = 0; i < 4; i++) await page.keyboard.down('Enter')
  await page.keyboard.up('Enter')
  await drawn(page, card(page, b))
  // The field takes words while its board rests; Enter sends them only once it is lit.
  const field = card(page, b).locator('[data-inbox-line-input]')
  await field.fill('and the other')
  await page.keyboard.press('Enter')
  await expect(field).toHaveValue('and the other')
  await expect(send(b)).toBeDisabled()
  await answeredWith(a, 'call it 1 thing')
  await stillAsks(b)
  await page.clock.runFor(REST_MS)
  await expect(send(b)).toBeEnabled()
  await field.press('Enter')
  await answeredWith(b, 'and the other')
})
