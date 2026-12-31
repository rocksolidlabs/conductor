import type { Browser, Locator, Page } from '@playwright/test'
import { dayPage, expect, test, type Session } from './fixtures'
import { stubFiles } from './held-helpers'
import { inboxItem, stubInbox } from './inbox-stub'
import { inside, noSideways, uncut } from './layout'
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

/** A press begun on `at` while the board rests and let go once it is lit: the test's `down` and `up`, a real mouse's or finger's. */
async function across(page: Page, o: Question, down: () => Promise<void>, up: () => Promise<void>) {
  await rests(page, o)
  await page.clock.runFor(REST_MS - 125)
  await expect(choice(page, o, 'Yes')).toBeDisabled()
  await down()
  await page.clock.runFor(125)
  await expect(choice(page, o, 'Yes')).toBeEnabled()
  await up()
}

test('a mouse pressed while the board rests and let go once it is lit answers nothing; the next click does', async ({ browser }) => {
  const a = await question('across a', 'First?', YES_NO)
  const b = await question('across b', 'Second?', YES_NO)
  const page = await held(browser)
  await lights(page, a)
  await page.keyboard.press('1')
  await rests(page, b)
  await page.mouse.move(...(await centre(choice(page, b, 'Yes'))))
  await across(page, b, () => page.mouse.down(), () => page.mouse.up())
  await choice(page, b, 'No').click()
  // Had the first press been sent, the session's first line would be its yes.
  await answeredWith(b, 'no')
  await answeredWith(a, 'yes')
})

test('a finger put down while the board rests and lifted once it is lit answers nothing; the next tap does', async ({ browser }) => {
  const b = await question('finger', 'First?', YES_NO)
  const page = await held(browser, undefined, { width: 390, height: 844, touch: true })
  await page.locator(`[data-inbox-row="${b.ref}"]`).tap()
  await rests(page, b)
  const [x, y] = await centre(choice(page, b, 'Yes'))
  const cdp = await page.context().newCDPSession(page)
  await across(
    page,
    b,
    async () => void (await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] })),
    async () => void (await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })),
  )
  await choice(page, b, 'No').tap()
  await answeredWith(b, 'no')
})

test('a click in the rest drops nothing later: an activation with no press of its own answers once the board is lit', async ({ browser }) => {
  const a = await question('no press', 'First?', [{ label: 'Allow once', input: 'once\r' }, { label: 'No', input: 'no\r' }])
  const page = await held(browser, undefined, { width: 390, height: 844, touch: true })
  await page.locator(`[data-inbox-row="${a.ref}"]`).tap()
  await rests(page, a, 'Allow once')
  await card(page, a).getByRole('heading', { level: 2 }).click()
  await lights(page, a, 'Allow once')
  // As assistive technology presses it: a click alone, no pointer or key down before it.
  await choice(page, a, 'Allow once').evaluate((e: HTMLElement) => e.click())
  await answeredWith(a, 'once')
})

test('a No that allows from now on stands apart, in amber, with no number', async ({ browser }) => {
  const a = await question('a no that grants', 'Should I ask before each edit?', [
    { label: 'Yes, ask each time', input: 'ask\r' },
    { label: 'No, always allow edits', input: 'always\r' },
    { label: "No, don't ask again", input: 'never\r' },
  ])
  const page = await held(browser)
  await lights(page, a, 'Yes, ask each time')
  await expect(card(page, a).locator('[data-inbox-lasting] [data-inbox-action]')).toHaveText(['No, always allow edits', "No, don't ask again"])
  expect(await caps(page)).toEqual({ 'Yes, ask each time': '1', 'No, always allow edits': '', "No, don't ask again": '' })
  await page.keyboard.press('2')
  await page.keyboard.press('3')
  await page.keyboard.press('1')
  await answeredWith(a, 'ask')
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

const PATH = '/home/dev/go/src/github.com/example/project/web/app/components/AnswerableQuestion.vue'
const LONG = `Allow the edit of ${PATH} as https://example.com/reviews/2026/12/a-very-long-address-that-never-breaks-anywhere-at-all?with=a&query=too says?\n| file | lines | owner |\n| --- | --- | --- |\n| BoardAnswers.vue | 181 | web |\n| useWaitingItem.ts | 198 | web |\n| inbox.go | 1502 | server |`
for (const [width, height] of [[390, 844], [1440, 900], [2000, 810]] as const) {
  test(`at ${width} x ${height} a long question and its long answers are whole, none past its edge or wider than 700 px`, async ({ browser }) => {
    const it = inboxItem('question', { question: LONG, line: false, choices: [`Yes, edit ${PATH.slice(0, 68)}`, "Yes, and don't ask again for https://example.com/reviews/2026/12/a-very-long", 'No'] })
    const page = await dayPage(browser, { server: own.started, path: '/settings', width, height, touch: width < 1024 })
    await stubInbox(page, [it])
    await page.goto(`/decisions?item=${encodeURIComponent(it.ref)}`)
    const board = card(page, it)
    const buttons = board.locator('[data-inbox-action]')
    await expect(buttons).toHaveCount(3)
    for (const b of await buttons.all()) {
      await b.scrollIntoViewIfNeeded()
      await expect(b).toBeEnabled()
      await uncut(b)
      await inside(b, board)
      expect((await b.boundingBox())!.width).toBeLessThanOrEqual(700)
    }
    const words = board.locator('[data-inbox-question]')
    await words.scrollIntoViewIfNeeded()
    await inside(words, board)
    await noSideways(page, { root: board })
  })
}

// The number keys (3.3): a digit presses the open item's answer of the agent's own number.

const CLAUDE: Choice[] = [
  { label: 'Yes', input: '1\r' },
  { label: 'Yes, and always allow access to tmp/ from this project', input: '2\r' },
  { label: 'Yes, and use auto mode', input: '3\r', mode: true },
  { label: 'No', input: '4\r' },
]
/** The keys drawn on the open board, by their answers' labels. */
const caps = (page: Page) => page.locator('[data-inbox-actions] [data-inbox-action]').evaluateAll((els) => Object.fromEntries(els.map((e) => [e.getAttribute('data-action-label'), e.querySelector('[data-key]')?.getAttribute('data-key') ?? ''])))

test('1 pressed again and again answers the first question once; the next lights up after its rest and takes one more press', async ({ browser }) => {
  const a = await question('key a', 'First?', YES_NO)
  const b = await question('key b', 'Second?', YES_NO)
  const page = await held(browser)
  await lights(page, a)
  await page.keyboard.press('1')
  await page.keyboard.press('1')
  await rests(page, b)
  await page.keyboard.press('1')
  await answeredWith(a, 'yes')
  await stillAsks(b)
  await lights(page, b)
  await page.keyboard.press('1')
  await answeredWith(b, 'yes')
})

test('1 held down answers one question', async ({ browser }) => {
  const a = await question('held a', 'First?', YES_NO)
  const b = await question('held b', 'Second?', YES_NO)
  const page = await held(browser)
  await lights(page, a)
  for (let i = 0; i < 4; i++) await page.keyboard.down('1')
  await rests(page, b)
  await page.keyboard.down('1')
  await lights(page, b)
  for (let i = 0; i < 4; i++) await page.keyboard.down('1')
  await answeredWith(a, 'yes')
  await stillAsks(b)
  await page.keyboard.up('1')
  await page.keyboard.press('1')
  await answeredWith(b, 'yes')
})

test("Claude Code's four answers: what lasts stands apart, amber, and no number presses it; 1 allows once and the page goes on", async ({ browser }) => {
  const a = await question('four a', 'Allow the read of tmp/?', CLAUDE)
  const b = await question('four b', 'Second?', YES_NO)
  const page = await held(browser)
  await lights(page, a)
  expect(await caps(page)).toEqual({ Yes: '1', No: '4', [CLAUDE[1]!.label]: '', [CLAUDE[2]!.label]: '' })
  // The button's words are its answer's alone; its key is said to assistive technology on its own.
  await expect(choice(page, a, 'No')).toHaveText('No')
  await expect(choice(page, a, 'No')).toHaveAttribute('aria-keyshortcuts', '4')
  const apart = card(page, a).locator('[data-inbox-lasting]')
  await expect(apart.locator('[data-inbox-action]')).toHaveText([CLAUDE[1]!.label, CLAUDE[2]!.label])
  await expect(apart.getByText('Allows from now on, not this request alone')).toHaveCount(1)
  const colour = (l: Locator) => l.evaluate((e) => getComputedStyle(e).color)
  expect(await colour(apart.locator('[data-inbox-action]').first())).not.toBe(await colour(choice(page, a, 'Yes')))
  expect((await apart.boundingBox())!.y).toBeGreaterThan((await choice(page, a, 'No').boundingBox())!.y)
  await page.keyboard.press('2')
  await page.keyboard.press('3')
  await stillAsks(a)
  await page.keyboard.press('1')
  await rests(page, b)
  // Had 2 or 3 been sent, this window's 1 would have been the session's second line, or refused.
  await answeredWith(a, '1')
})

test('a digit that belongs to a field, a row of the sidebar, the pill, or a question asked first answers nothing on the board', async ({ browser }) => {
  // The pill's own question takes a line, so that no digit answers it either.
  const line = await question('pill line', 'Which name?')
  const a = await question('owned a', 'First?', [...YES_NO])
  const plain = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'asks nothing' })
  made.push(plain.id)
  const page = await held(browser, a)
  await lights(page, a)
  expect(await caps(page)).toEqual({ Yes: '1', No: '2' })

  // A row of the sidebar's list: its own session's key.
  const row = page.locator(`[data-session-list="sidebar"] [data-sidebar-row="s:${plain.id}"] a[href]`).first()
  await row.focus()
  await page.keyboard.press('1')
  await stillAsks(a)

  // The pill: no numbers on the board while it shows, and its digits are its own.
  await page.getByRole('heading', { name: 'Needs you', level: 1 }).click()
  const pill = page.locator('[data-needs-pill]')
  for (let i = 0; i < 2; i++) {
    await page.keyboard.press(']')
    await expect(pill).toBeVisible()
    if ((await pill.getAttribute('data-pill-session')) === line.s.id) break
  }
  await expect(pill).toHaveAttribute('data-pill-session', line.s.id)
  await expect.poll(() => caps(page)).toEqual({ Yes: '', No: '' })
  await page.keyboard.press('1')
  await stillAsks(a)
  await stillAsks(line)
  await page.keyboard.press('Escape')
  await expect.poll(() => caps(page)).toEqual({ Yes: '1', No: '2' })

  // A field: the digit is text.
  await page.clock.resume()
  await page.goto(`/decisions?item=${encodeURIComponent(line.ref)}`)
  await expect(card(page, line)).toBeVisible()
  await card(page, line).locator('[data-inbox-line-input]').click()
  await page.keyboard.press('1')
  await expect(card(page, line).locator('[data-inbox-line-input]')).toHaveValue('1')
  await stillAsks(line)
})

test('a digit under the question before Withdraw answers nothing: the plan is still to approve', async ({ browser }) => {
  const plan = inboxItem('plan')
  const page = await dayPage(browser, { server: own.started, path: '/settings' })
  await stubInbox(page, [plan])
  const sent: string[] = []
  await page.route('**/api/dispatch/plans/**', (route) => {
    if (route.request().method() === 'POST') sent.push(new URL(route.request().url()).pathname)
    return route.fulfill({ status: 200, json: { receipt: { status: 'done', opId: (route.request().postDataJSON() as { opId?: string } | null)?.opId } } })
  })
  await page.goto(`/decisions?item=${encodeURIComponent(plan.ref)}`)
  const approve = card(page, plan).locator('[data-inbox-action="approve"]')
  await expect(approve).toBeEnabled()
  await card(page, plan).locator('[data-inbox-action="withdraw"]').click()
  const dialog = page.getByRole('dialog', { name: 'Withdraw?' })
  await expect(dialog).toBeVisible()
  await page.keyboard.press('1')
  await page.keyboard.press('2')
  await dialog.getByRole('button', { name: 'Keep it', exact: true }).click()
  // Gone from the page, not from the names alone: one still fading out keeps the digits.
  await expect(page.locator('[role="dialog"]')).toHaveCount(0)
  expect(sent).toEqual([])
  // Its own number, with nothing over the board, approves it; a second press finds it under way or taken.
  await page.keyboard.press('1')
  await expect.poll(() => sent.length).toBe(1)
  expect(sent[0]).toMatch(/\/approve$/)
})

test("a digit typed in a session's Terminal is the terminal's: what waits still asks", async ({ browser }) => {
  const a = await question('waits', 'First?', YES_NO)
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'typed in' })
  made.push(s.id)
  await expect.poll(async () => (await own.api.session(s.id)).agentSession?.id ?? '').not.toBe('')
  const stub = stubFiles(own.home, await own.api.session(s.id))
  const page = await dayPage(browser, { server: own.started, path: `/sessions/${s.id}` })
  const screen = page.locator('.terminal-host .xterm-screen').first()
  await expect(screen).toBeVisible()
  await screen.click()
  await page.keyboard.press('1')
  await page.keyboard.press('Enter')
  await expect.poll(() => stub.entered('1'), { message: 'the digit is the terminal\'s' }).toBe(true)
  await stillAsks(a)
})

test('a dialog drawn in a terminal takes keys: no field, one quiet line with the way there, and its digits', async ({ browser }) => {
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'a dialog' })
  made.push(s.id)
  await expect.poll(async () => (await own.api.session(s.id)).agentSession?.id ?? '').not.toBe('')
  const page = await dayPage(browser, { server: own.started, path: `/sessions/${s.id}` })
  const screen = page.locator('.terminal-host .xterm-screen').first()
  await expect(screen).toBeVisible()
  await screen.click()
  await page.keyboard.type('stub plan')
  await page.keyboard.press('Enter')
  await expect.poll(async () => (await own.api.session(s.id)).attention?.source, { message: 'the dialog is asked' }).toBe('question')
  const ref = `question:${s.id}/${(await own.api.session(s.id)).attention!.id}`
  await page.goto(`/decisions?item=${encodeURIComponent(ref)}`)
  const board = card(page, { ref })
  await expect(board.locator('[data-inbox-way]')).toContainText('To answer in your own words, open the terminal.')
  await expect(board.locator('[data-inbox-way] a')).toHaveAttribute('href', new RegExp(`/sessions/${s.id}`))
  await expect(board.locator('[data-inbox-line]')).toHaveCount(0)
  expect(await caps(page)).toEqual({ 'Yes, manually approve edits': '2', 'Tell Claude what to change': '3', 'Yes, and use auto mode': '' })
  await expect(choice(page, { ref }, 'Yes, manually approve edits')).toBeEnabled()
  await page.keyboard.press('2')
  const stub = stubFiles(own.home, await own.api.session(s.id))
  await expect.poll(() => stub.typedLines()).toContain('plan: 2')
})

test('1 pressed for a question the session has replaced is refused, and the new one still asks', async ({ browser }) => {
  const a = await question('replaced', 'First?', YES_NO)
  // The page holds the item as it read it (a seam: every later read of it answers that copy) while its session asks something new.
  const shown = await own.api.ok<unknown>('GET', `/api/inbox/item?ref=${encodeURIComponent(a.ref)}`)
  const page = await dayPage(browser, { server: own.started, path: '/settings' })
  await page.route((u) => u.pathname === '/api/inbox/item' && u.searchParams.get('ref') === a.ref, (route) => route.fulfill({ json: shown }))
  await page.goto(`/decisions?item=${encodeURIComponent(a.ref)}`)
  await expect(choice(page, a, 'Yes')).toBeEnabled()
  const next = await asks(a.s, 'Something new?', YES_NO)
  await expect(page.locator(`[data-inbox-row="question:${a.s.id}/${next}"]`)).toBeVisible()
  await expect(choice(page, a, 'Yes')).toBeEnabled()
  await page.keyboard.press('1')
  await expect(card(page, a).locator('[data-inbox-refusal]')).toBeVisible()
  expect(await a.asked()).toBe(next)
  expect(a.lines()).toEqual([])
})

test('a phone draws no numbers', async ({ browser }) => {
  const a = await question('no caps', 'First?', YES_NO)
  const page = await held(browser, a, { width: 390, height: 844, touch: true })
  await lights(page, a)
  expect(await caps(page)).toEqual({ Yes: '', No: '' })
  await page.keyboard.press('1')
  await stillAsks(a)
})

test("1 pressed twice for the pill's question answers that one: the board under it rests as the pill goes", async ({ browser }) => {
  const under = await question('under the pill', 'First?', YES_NO)
  const asks = await question('in the pill', 'Second?', YES_NO)
  const page = await held(browser, under)
  await lights(page, under)
  await page.getByRole('heading', { name: 'Needs you', level: 1 }).click()
  const pill = page.locator('[data-needs-pill]')
  for (let i = 0; i < 2; i++) {
    await page.keyboard.press(']')
    await expect(pill).toBeVisible()
    if ((await pill.getAttribute('data-pill-session')) === asks.s.id) break
  }
  await expect(pill).toHaveAttribute('data-pill-session', asks.s.id)
  await page.clock.runFor(REST_MS)
  await page.keyboard.press('1')
  await page.keyboard.press('1')
  await rests(page, under)
  await answeredWith(asks, 'yes')
  await stillAsks(under)
  await lights(page, under)
  await page.keyboard.press('1')
  await answeredWith(under, 'yes')
})

test('an answer that comes back after the person went to another page leaves that page and its address alone', async ({ browser }) => {
  const a = await question('left behind', 'First?', YES_NO)
  await question('would open', 'Second?', YES_NO)
  const page = await dayPage(browser, { server: own.started, path: '/settings' })
  // What became of the answer is held back (its steps' read, which it waits for) until the person is elsewhere.
  let release = () => {}
  const away = new Promise<void>((r) => (release = r))
  let waiting = false
  await page.route((u) => u.pathname === '/api/inbox/track', async (route) => {
    waiting = true
    await away
    await route.continue()
  })
  await page.goto(`/decisions?item=${encodeURIComponent(a.ref)}`)
  await expect(choice(page, a, 'Yes')).toBeEnabled()
  await choice(page, a, 'Yes').click()
  await answeredWith(a, 'yes')
  await expect.poll(() => waiting).toBe(true)
  await page.getByRole('link', { name: 'Every decision, in History' }).click()
  await expect(page).toHaveURL(/\/history\?q=/)
  await expect(page.locator('[data-decisions]')).toHaveCount(0)
  const address = page.url()
  const item = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/inbox/item')
  release()
  await item
  // Long enough for a change of address that the read's end began: the framework paints once before it goes.
  await page.evaluate(() => new Promise((r) => setTimeout(r, 300)))
  expect(page.url()).toBe(address)
})

test('a question answered before the first list came is not opened again by that list', async ({ browser }) => {
  const a = await question('before the list', 'First?', YES_NO)
  const b = await question('after the list', 'Second?', YES_NO)
  const page = await dayPage(browser, { server: own.started, path: '/settings' })
  // The first list is read while both ask, and reaches the page once the first is answered and left.
  let release = () => {}
  const late = new Promise<void>((r) => (release = r))
  let first = true
  let listed = ''
  await page.route((u) => u.pathname === '/api/inbox', async (route) => {
    if (!first) return route.continue()
    first = false
    const response = await route.fetch()
    listed = await response.text()
    await late
    await route.fulfill({ response, body: listed })
  })
  await page.goto(`/decisions?item=${encodeURIComponent(a.ref)}`)
  await expect.poll(() => listed).toContain(a.ref)
  await expect(choice(page, a, 'Yes')).toBeEnabled()
  await choice(page, a, 'Yes').click()
  await answeredWith(a, 'yes')
  await expect(page).toHaveURL((u) => !u.searchParams.has('item'))
  release()
  await expect(card(page, b)).toBeVisible()
  await expect(card(page, a)).toHaveCount(0)
  await stillAsks(b)
})

test('a task that fails again before a list came without it opens again', async ({ browser }) => {
  const task = inboxItem('task')
  const page = await dayPage(browser, { server: own.started, path: '/settings' })
  const inbox = await stubInbox(page, [task])
  // From the press on, a list reaches the page only once the task has failed anew: none ever comes without it.
  let release = () => {}
  const again = new Promise<void>((r) => (release = r))
  let pressed = false
  await page.route((u) => u.pathname === '/api/inbox', async (route) => {
    if (pressed) await again
    await route.fallback()
  })
  await page.route('**/api/runs/*/tasks/*/recheck', (route) => {
    pressed = true
    inbox.set([])
    return route.fulfill({ status: 200, json: { receipt: { status: 'done', opId: (route.request().postDataJSON() as { opId?: string } | null)?.opId } } })
  })
  await page.goto('/decisions')
  const recheck = card(page, task).locator('[data-inbox-action="recheck"]')
  await expect(recheck).toBeEnabled()
  await recheck.click()
  await expect(page).toHaveURL((u) => !u.searchParams.has('item'))
  await expect(card(page, task)).toHaveCount(0)
  inbox.set([{ ...task, since: new Date().toISOString() }])
  release()
  await expect(recheck).toBeEnabled()
  await expect(page).toHaveURL((u) => u.searchParams.get('item') === task.ref)
})
