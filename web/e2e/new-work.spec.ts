import { mkdirSync, writeFileSync } from 'node:fs'
import { randomBytes } from 'node:crypto'
import { basename, join } from 'node:path'
import type { Locator, Page, Route } from '@playwright/test'
import { atRest, budget, dayPage, expect, test, type Session } from './fixtures'
import { walk, worst } from './contrast'
import { noSideways } from './layout'
import { ownServer, type OwnServer } from './own-server'

// The box that New work opens (docs/design/system.md, The box that starts work): the words, who and where, and Start. Enter starts one
// agent and answers nothing, All choices is the Launch agent dialog over the same opening. On a server of its own, with an agent that
// takes words, one that takes none, the built-in shell, and two that ask whether they may trust the folder as they start.

let own: OwnServer
const made: string[] = []

const STEP_MS = 15_000
const STUB_PROMPT = String.raw`(?m)^> ?[^\n]*\s*\z`
const CHAT_ENV = { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath }
const TRUST = String.raw`Is\s*this\s*a\s*project\s*you\s*created\s*or\s*one\s*you\s*trust\?`
const PLAIN = 'Plain (e2e stub)'

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('new-work', {
    agents: [
      { id: 'prompted', from: 'claude', env: { STUB_TUI: '1' }, promptShape: STUB_PROMPT, name: 'Claude Code' },
      { id: 'asks', from: 'codex-untrusted', env: { STUB_TUI: '1' }, promptShape: STUB_PROMPT, name: 'Asks first' },
      { id: 'chat-open', from: 'claude', name: 'Chat, open', env: CHAT_ENV, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' } },
      { id: 'chat-asks', from: 'claude', name: 'Chat, asks first', env: { ...CHAT_ENV, STUB_CLAUDE_TRUST: '1' }, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' }, trustPrompt: TRUST, trustAnswers: [{ label: 'Yes, I trust this folder', input: '\u001b[B\r' }, { label: 'No, exit', input: '\r' }] },
    ],
    keep: ['plain'],
  })
  mkdirSync(join(own.home, '.stub-sessions'), { recursive: true })
})

test.afterEach(async () => {
  for (const id of made.splice(0)) await own.api.stopSession(id).catch(() => {})
})
test.afterAll(async () => {
  await own.stop()
})

const boxOf = (page: Page) => page.getByRole('dialog', { name: "What's next?" })
const wordsIn = (box: Locator) => box.locator('textarea[data-new-work-words]')
const startOf = (box: Locator) => box.locator('[data-new-work-start]')
const chip = (within: Locator, id: string) => within.locator(`[data-launch-agent="${id}"]`)
/** The typed folder's field, behind the last button of Where. */
async function folderField(box: Locator): Promise<Locator> {
  const field = box.locator('[data-dir-input] input[role="combobox"]')
  if (await field.isVisible()) await field.focus()
  else await box.locator('[data-new-work-another]').click()
  await expect(field).toBeFocused()
  return field
}
const mark = () => randomBytes(3).toString('hex')
const place = (box: Locator, id: 'start' | 'keep') => box.locator(`[data-new-work-place="${id}"]`)

/** The box as New work opens it: on the choice used last. */
async function openAsLeft(page: Page): Promise<Locator> {
  // The keys are listened to once the page stands: a press before that is nobody's.
  await expect(page.getByRole('button', { name: 'New work' }).first()).toBeVisible()
  // The key's twin that a terminal lets through: a session's page may have given its terminal the cursor.
  await page.keyboard.press('Alt+n')
  const box = boxOf(page)
  await expect(wordsIn(box)).toBeFocused()
  await atRest(box)
  return box
}
/** The box on Start, with the agent chosen. */
async function openBox(page: Page, agent = 'prompted'): Promise<Locator> {
  const box = await openAsLeft(page)
  await place(box, 'start').click()
  await chip(box, agent).click()
  await expect(chip(box, agent)).toHaveAttribute('aria-checked', 'true')
  await expect(wordsIn(box)).toBeFocused()
  await atRest(box)
  return box
}

const isStart = (u: URL) => u.pathname === '/api/sessions'
/** Counts the starts the page sends, and keeps the sessions they made for the end. */
function starts(page: Page) {
  const seen = { posts: 0, bodies: [] as Array<Record<string, unknown>>, sessions: [] as Session[] }
  page.on('request', (r) => {
    if (r.method() === 'POST' && isStart(new URL(r.url()))) {
      seen.posts++
      seen.bodies.push(r.postDataJSON() as Record<string, unknown>)
    }
  })
  page.on('response', async (r) => {
    if (r.request().method() !== 'POST' || !isStart(new URL(r.url())) || r.status() !== 201) return
    const s = (await r.json()) as Session
    made.push(s.id)
    seen.sessions.push(s)
  })
  return seen
}
/** The one session a start made, once it is there. */
async function started(seen: ReturnType<typeof starts>): Promise<Session> {
  await expect.poll(() => seen.sessions.length, { timeout: STEP_MS, message: 'the start made a session' }).toBeGreaterThan(0)
  return seen.sessions[0]!
}
/** Holds every start until it is let go. */
async function holdStarts(page: Page) {
  const held: Route[] = []
  await page.route(isStart, (r) => (r.request().method() === 'POST' ? void held.push(r) : r.fallback()))
  return held
}
/** Everything the page asked before this has been answered and handled: what a press would have sent is on its way by now. */
const settled = (page: Page) => page.evaluate(() => fetch('/api/health').then((r) => r.status))
/** What the page typed into a session's terminal. */
function typed(page: Page) {
  const seen = { text: '' }
  page.on('websocket', (ws) => {
    if (!/^\/ws\/sessions\/[^/]+$/.test(new URL(ws.url()).pathname)) return
    ws.on('framesent', (f) => {
      if (typeof f.payload !== 'string' && f.payload[0] === 0x02) seen.text += f.payload.subarray(1).toString('utf8')
    })
  })
  return seen
}
const terminalKeys = (page: Page) => page.locator('[data-session-agent] .xterm-helper-textarea')
/** Three repeats of the Enter that is still down. */
async function repeats(page: Page) {
  for (let i = 0; i < 3; i++) await page.keyboard.down('Enter')
}

test("New work opens the box from the list's button, N, Commands and an empty page; what brings an agent along opens the dialog", async ({ browser }) => {
  budget(6 * STEP_MS)
  const page = await dayPage(browser, { server: own.started, path: '/yard' })
  const box = boxOf(page)
  const ways: Array<[string, () => Promise<void>]> = [
    ["the list's button", () => page.locator('#dashboard-sidebar-main').getByRole('button', { name: /New work/ }).click()],
    ['N', () => page.keyboard.press('n')],
    [
      'Commands',
      async () => {
        await page.keyboard.press('Alt+/')
        await page.locator('input[data-palette-input]').fill('New work')
        await page.locator('[data-palette-row="action:launch"]').click()
      },
    ],
    ['the empty Yard', () => page.locator('#dashboard-panel-wall').getByRole('button', { name: /New work/ }).click()],
  ]
  for (const [name, open] of ways) {
    await open()
    await expect(box, name).toBeVisible()
    await expect(wordsIn(box), name).toBeFocused()
    await expect(page.getByRole('dialog'), name).toHaveCount(1)
    await page.keyboard.press('Escape')
    await expect(page.getByRole('dialog'), name).toHaveCount(0)
  }
  await page.goto('/')
  await page.locator('[data-welcome-agent]').first().click()
  await expect(page.getByRole('dialog', { name: 'Launch agent' })).toBeVisible()
  await expect(box).toHaveCount(0)
})

test('words and Enter start one agent with those words; without words Enter does nothing and Start sends nothing to it', async ({ browser }) => {
  budget(4 * STEP_MS)
  const page = await dayPage(browser, { server: own.started })
  let box = await openBox(page)
  const seen = starts(page)
  const words = `say hello ${mark()}`
  await page.keyboard.type(words)
  await page.keyboard.press('Shift+Enter')
  await page.keyboard.type('twice')
  await expect(wordsIn(box)).toHaveValue(`${words}\ntwice`)
  await page.keyboard.press('Enter')
  const s = await started(seen)
  await expect(page).toHaveURL(new RegExp(`/sessions/${s.id}$`))
  await expect(box).toHaveCount(0)
  // Read from the session: its first message is the words, which name it.
  await expect.poll(async () => (await own.api.session(s.id)).attention?.message ?? '', { timeout: 2 * STEP_MS }).toContain(`got: ${words}`)
  expect(seen.posts).toBe(1)

  // The words were sent, so they are gone; Enter then does nothing, held or not, and leaves no line.
  await page.goto('/')
  box = await openBox(page)
  await expect(wordsIn(box)).toHaveValue('')
  await page.keyboard.down('Enter')
  await repeats(page)
  await page.keyboard.up('Enter')
  await settled(page)
  await expect(wordsIn(box)).toHaveValue('')
  expect(seen.posts).toBe(1)
  await expect(box.locator('[data-new-work-enter]')).toHaveCount(0)
  await startOf(box).click()
  await expect.poll(() => seen.sessions.length, { timeout: STEP_MS }).toBe(2)
  expect(seen.bodies[1]).not.toHaveProperty('message')
})

test('for an agent that takes no words Enter does nothing; Start opens it, and the words stay in the box', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  let box = await openBox(page, 'plain')
  const seen = starts(page)
  await page.keyboard.type('keep these words')
  await page.keyboard.press('Enter')
  await settled(page)
  expect(seen.posts).toBe(0)
  await startOf(box).click()
  await started(seen)
  expect(seen.bodies[0]).not.toHaveProperty('message')
  await expect(box).toHaveCount(0)
  await page.goBack()
  box = await openBox(page, 'plain')
  await expect(wordsIn(box)).toHaveValue('keep these words')
})

test('Enter in Name starts, Enter in the folder does not, and Ctrl+Enter starts from any field', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page)
  const seen = starts(page)
  const held = await holdStarts(page)
  await page.keyboard.type('say hello')
  await page.keyboard.press('Tab')
  const name = box.locator('input[data-new-work-name]')
  await expect(name).toBeFocused()
  await expect(name).toHaveAttribute('placeholder', 'say hello')
  await page.keyboard.type('named here')
  await folderField(box)
  await page.keyboard.press('Enter')
  await settled(page)
  expect(seen.posts).toBe(0)
  await page.keyboard.press('ControlOrMeta+Enter')
  await expect.poll(() => held.length).toBe(1)
  await held[0]!.abort()
  await expect(box.locator('[data-launch-error]')).toBeVisible()
  await name.focus()
  await page.keyboard.press('Enter')
  await expect.poll(() => held.length).toBe(2)
  expect(held[1]!.request().postDataJSON()).toMatchObject({ agentId: 'prompted', name: 'named here', message: 'say hello' })
  await held[1]!.abort()
})

test("Enter held through a start never answers the new agent's first question in its terminal", async ({ browser }) => {
  budget(4 * STEP_MS)
  const page = await dayPage(browser, { server: own.started })
  const keys = typed(page)
  const box = await openBox(page, 'asks')
  const seen = starts(page)
  await page.keyboard.type('say hello')
  await page.keyboard.down('Enter')
  const s = await started(seen)
  await expect(page.locator('[data-quick-reply]').getByRole('button', { name: 'Yes, trust this folder' })).toBeVisible({ timeout: 2 * STEP_MS })
  await expect(terminalKeys(page)).toBeFocused()
  const before = keys.text
  await repeats(page)
  await page.keyboard.up('Enter')
  await settled(page)
  expect((await own.api.session(s.id)).attention).toMatchObject({ state: 'needs_input', source: 'trust' })
  expect(seen.posts, 'one agent').toBe(1)
  // Let go, the keys are the agent's again, and nothing went before this one.
  await page.keyboard.press('ArrowDown')
  await expect.poll(() => keys.text.slice(before.length)).toMatch(/^\u001b[[O]B$/)
})

test('the new terminal takes the keys also when it is there before the box has gone from the page', async ({ browser }) => {
  budget(4 * STEP_MS)
  const page = await dayPage(browser, { server: own.started })
  const keys = typed(page)
  const box = await openBox(page, 'asks')
  const seen = starts(page)
  await page.keyboard.type('say hello')
  // The box stays in its closing animation, the focus in it, until it is let go: a slow machine's order, held.
  const closing = page.locator('[role="dialog"][data-state="closed"]')
  const paused = await page.addStyleTag({ content: '[role="dialog"][data-state="closed"] { animation-play-state: paused !important }' })
  await page.keyboard.down('Enter')
  const s = await started(seen)
  await expect(terminalKeys(page)).toBeFocused()
  await expect(closing).toHaveCount(1)
  await paused.evaluate((el) => (el as Element).remove())
  await expect(box).toHaveCount(0)
  await expect(closing).toHaveCount(0)
  await expect(page.locator('[data-quick-reply]').getByRole('button', { name: 'Yes, trust this folder' })).toBeVisible({ timeout: 2 * STEP_MS })
  await settled(page)
  await expect(terminalKeys(page)).toBeFocused()
  await repeats(page)
  await page.keyboard.up('Enter')
  await settled(page)
  expect(keys.text).not.toContain('\r')
  expect((await own.api.session(s.id)).attention).toMatchObject({ state: 'needs_input', source: 'trust' })
})

for (const [id, what] of [['chat-asks', 'shows its question in the terminal first'], ['chat-open', 'opens its chat at once']] as const) {
  test(`Enter held through a start as a chat that ${what} answers nothing and sends nothing`, async ({ browser }) => {
    budget(5 * STEP_MS)
    const page = await dayPage(browser, { server: own.started })
    const keys = typed(page)
    const box = await openBox(page, id)
    if ((await lineOf(box).locator('[data-line-way]').count()) === 0) await wordsIn(box).fill('say hello')
    const way = lineOf(box).locator('[data-line-way]')
    if ((await way.textContent()) !== 'in Chat') await way.click()
    await expect(way).toHaveText('in Chat')
    const seen = starts(page)
    const task = wordsIn(box)
    await task.focus()
    await task.press('End')
    await page.keyboard.down('Enter')
    const s = await started(seen)
    if (id === 'chat-asks') await expect(page.locator('[data-quick-reply]').getByRole('button', { name: /Yes, I trust/ })).toBeVisible({ timeout: 2 * STEP_MS })
    else await expect.poll(async () => (await own.api.session(s.id)).way, { timeout: 2 * STEP_MS }).toBe('protocol')
    const before = keys.text
    await repeats(page)
    await page.keyboard.up('Enter')
    await settled(page)
    expect(keys.text.slice(before.length)).not.toContain('\r')
    if (id === 'chat-asks') expect((await own.api.session(s.id)).attention).toMatchObject({ state: 'needs_input' })
    expect(seen.posts, 'one agent').toBe(1)
  })
}

test('the key that opens the box writes nothing in it, and the box does not open again after a start', async ({ browser }) => {
  budget(4 * STEP_MS)
  const page = await dayPage(browser, { server: own.started })
  const box = boxOf(page)
  await page.keyboard.down('n')
  await expect(wordsIn(box)).toBeFocused()
  for (let i = 0; i < 3; i++) await page.keyboard.down('n')
  await page.keyboard.up('n')
  await expect(wordsIn(box)).toHaveValue('')
  await page.keyboard.press('Escape')
  await expect(box).toHaveCount(0)

  // From Commands.
  await page.keyboard.press('Alt+/')
  await page.locator('input[data-palette-input]').fill('New work')
  await expect(page.locator('[data-palette-row="action:launch"]')).toBeVisible()
  await page.keyboard.down('Enter')
  await expect(wordsIn(box)).toBeFocused()
  await repeats(page)
  await page.keyboard.up('Enter')
  await expect(wordsIn(box)).toHaveValue('')
  await page.keyboard.press('Escape')
  await expect(box).toHaveCount(0)

  const button = page.locator('#dashboard-sidebar-main').getByRole('button', { name: /New work/ })
  await button.focus()
  await page.keyboard.down('Enter')
  await expect(wordsIn(box)).toBeFocused()
  await repeats(page)
  await page.keyboard.up('Enter')
  await expect(wordsIn(box)).toHaveValue('')
  await chip(box, 'plain').click()
  const seen = starts(page)
  await startOf(box).focus()
  await page.keyboard.down('Enter')
  await started(seen)
  await expect(box).toHaveCount(0)
  await repeats(page)
  await page.keyboard.up('Enter')
  await settled(page)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(seen.posts).toBe(1)
})

test('a start on its way holds every further one, also after the box was closed and opened again; its words go with it', async ({ browser }) => {
  budget(3 * STEP_MS)
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page)
  const seen = starts(page)
  const held = await holdStarts(page)
  await page.keyboard.type('once only')
  await page.keyboard.press('Enter')
  await expect.poll(() => held.length).toBe(1)
  await page.keyboard.press('Escape')
  await expect(box).toHaveCount(0)
  await page.keyboard.press('n')
  await expect(wordsIn(box)).toBeFocused()
  await expect(wordsIn(box)).toHaveValue('once only')
  await expect(startOf(box)).toBeDisabled()
  await page.keyboard.press('Enter')
  await settled(page)
  expect(seen.posts).toBe(1)
  await held[0]!.continue()
  await started(seen)
  await expect(wordsIn(box)).toHaveValue('')
  await expect(startOf(box)).toBeEnabled()
  expect(seen.posts).toBe(1)

  // Refused: the words stay, the refusal stands in the box, and the next Enter sends.
  await wordsIn(box).fill('try again')
  await page.keyboard.press('Enter')
  await expect.poll(() => held.length).toBe(2)
  await held[1]!.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'spawn_failed', message: 'could not start the agent process' } }) })
  await expect(box.locator('[data-launch-error]')).toHaveText('Not started: could not start the agent process.')
  await expect(wordsIn(box)).toHaveValue('try again')
  await expect(wordsIn(box)).toBeFocused()
  await page.keyboard.press('Enter')
  await expect.poll(() => held.length).toBe(3)
  await held[2]!.abort()
})

test('the words stand while the page lives, and go with a reload', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  let box = await openBox(page)
  await page.keyboard.type('a line kept')
  await page.keyboard.press('Escape')
  await expect(box).toHaveCount(0)
  box = await openBox(page)
  await expect(wordsIn(box)).toHaveValue('a line kept')
  await page.reload()
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible()
  box = await openBox(page)
  await expect(wordsIn(box)).toHaveValue('')
})

test('All choices is the dialog over the same opening, and Escape there closes both and gives the cursor back', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const button = page.locator('#dashboard-sidebar-main').getByRole('button', { name: /New work/ })
  await button.click()
  const box = boxOf(page)
  await chip(box, 'prompted').click()
  await wordsIn(box).fill('the same words')
  await box.locator('input[data-new-work-name]').fill('the same name')
  await (await folderField(box)).fill(own.repo)
  await box.locator('[data-yolo-switch]').click()
  const yolo = await box.locator('[data-yolo-switch]').getAttribute('aria-checked')
  let reads = 0
  page.on('request', (r) => {
    if (['/api/catalog', '/api/launch/last'].includes(new URL(r.url()).pathname)) reads++
  })
  const all = async () => {
    await box.locator('[data-new-work-all]').click()
    await expect(box).toHaveCount(0)
    return page.getByRole('dialog', { name: 'Launch agent' })
  }
  let dialog = await all()
  await expect(dialog.locator('[data-launch-message-input]')).toHaveValue('the same words')
  await expect(dialog.locator('[data-launch-message-input]')).toBeFocused()
  await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('the same name')
  await expect(chip(dialog, 'prompted')).toHaveAttribute('aria-checked', 'true')
  await expect(dialog.getByLabel('Folder', { exact: true })).toHaveValue(own.repo)
  await expect(dialog.locator('[data-yolo-switch]')).toHaveAttribute('aria-checked', yolo!)
  await settled(page)
  expect(reads, 'nothing is read again').toBe(0)
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(button).toBeFocused()
  // Launch there starts with them.
  await button.click()
  dialog = await all()
  const held = await holdStarts(page)
  await dialog.locator('[data-launch-submit]').click()
  await expect.poll(() => held.length).toBe(1)
  expect(held[0]!.request().postDataJSON()).toMatchObject({ agentId: 'prompted', name: 'the same name', cwd: own.repo, message: 'the same words' })
  await held[0]!.abort()
})

test("a plain key pressed in the box outside a field is not the page's behind it", async ({ browser }) => {
  budget(3 * STEP_MS)
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'asks', name: `asks ${mark()}` })
  made.push(s.id)
  const page = await dayPage(browser, { server: own.started, path: `/sessions/${s.id}` })
  await expect(page.locator('[data-quick-reply]').getByRole('button', { name: 'Yes, trust this folder' })).toBeVisible({ timeout: 2 * STEP_MS })
  await page.keyboard.press('Alt+n')
  const box = boxOf(page)
  await chip(box, 'prompted').focus()
  for (const key of ['1', 's', 'n', 'x']) await page.keyboard.press(key)
  await settled(page)
  expect((await own.api.session(s.id)).attention).toMatchObject({ state: 'needs_input', source: 'trust' })
  await expect(page.getByRole('dialog')).toHaveCount(1)
  await expect(box).toBeVisible()
})

const lineOf = (box: Locator) => box.locator('[data-new-work-line]')
/** A folder of the spec's own; a repository on `branch` when one is named, no git needed for it. */
function folder(name: string, branch?: string): string {
  const dir = join(own.root, name)
  mkdirSync(branch ? join(dir, '.git') : dir, { recursive: true })
  if (branch) onBranch(dir, branch)
  return dir
}
const onBranch = (dir: string, branch: string) => writeFileSync(join(dir, '.git', 'HEAD'), `ref: refs/heads/${branch}\n`)

test('the line beside Enter names the folder a start would use and its branch, and follows both', async ({ browser }) => {
  const [shop, api, plain] = [folder('shop-web', 'main'), folder('shop-api', 'feat/pay'), folder('notes')]
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page)
  const line = lineOf(box)
  await expect(line).toHaveText('No words yet: Enter does nothing, Start opens it and waits.')
  await wordsIn(box).fill('say hello')
  // Nothing typed: the server's default folder, the scratch repository.
  await expect(line).toHaveText(/^Enter starts Claude Code in repo, on \S+\. It asks first\.$/)
  const type = async (dir: string) => {
    await (await folderField(box)).fill(dir)
    await wordsIn(box).click()
  }
  await type(shop)
  await expect(line).toHaveText('Enter starts Claude Code in shop-web, on main. It asks first.')
  await expect(line.locator('[data-line-folder]')).toHaveAttribute('title', shop)
  await type(api)
  await expect(line).toHaveText('Enter starts Claude Code in shop-api, on feat/pay. It asks first.')
  await type(plain)
  await expect(line).toHaveText('Enter starts Claude Code in notes. It asks first.')
  await type(join(own.root, 'not-there'))
  await expect(line).toHaveText('Nothing starts in this folder.')
  // Changed on disk meanwhile: read again as the window gets the focus.
  await type(api)
  await expect(line).toContainText('on feat/pay')
  onBranch(api, 'main')
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(line).toHaveText('Enter starts Claude Code in shop-api, on main. It asks first.')
  await expect(box.locator('[data-new-work-said]')).toHaveText('Enter starts Claude Code in shop-api, on main. It asks first.')
  // The start goes where the line says.
  const held = await holdStarts(page)
  await page.keyboard.press('Enter')
  await expect.poll(() => held.length).toBe(1)
  expect(held[0]!.request().postDataJSON()).toMatchObject({ cwd: api })
  await expect(line).toHaveText('A start is on its way.')
  await held[0]!.abort()
})

test('a branch changed by the press starts nothing: the box stays with its words, the line shows the new one, and the next press starts', async ({ browser }) => {
  const dir = folder(`moved-${mark()}`, 'main')
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page)
  await (await folderField(box)).fill(dir)
  await wordsIn(box).fill('say hello')
  await expect(lineOf(box)).toContainText(', on main.')
  onBranch(dir, 'feat/pay')
  const seen = starts(page)
  // Held: the repeats of the press that found it changed start nothing either.
  await page.keyboard.down('Enter')
  await expect(lineOf(box)).toContainText(', on feat/pay.')
  await repeats(page)
  await page.keyboard.up('Enter')
  await settled(page)
  expect(seen.posts).toBe(0)
  await expect(wordsIn(box)).toHaveValue('say hello')
  await expect(wordsIn(box)).toBeFocused()
  await page.keyboard.press('Enter')
  expect((await started(seen)).cwd).toBe(dir)
})

test('a shell with no words opens on Enter; with words Enter does nothing', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page, 'shell')
  await expect(lineOf(box)).toHaveText(/^Enter opens a shell in /)
  await expect(box.locator('[data-new-work-enter]')).toBeVisible()
  const seen = starts(page)
  await wordsIn(box).fill('say hello')
  await expect(lineOf(box)).toHaveText(/^Enter does nothing: /)
  await page.keyboard.press('Enter')
  await settled(page)
  expect(seen.posts).toBe(0)
  await wordsIn(box).fill('')
  await page.keyboard.press('Enter')
  const s = await started(seen)
  expect(seen.bodies[0]).toMatchObject({ agentId: 'shell' })
  await expect(page).toHaveURL(new RegExp(`/sessions/${s.id}$`))
})

test('after a shell the box opens on the agent used last, where Enter starts it', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const seen = starts(page)
  let box = await openBox(page, 'asks')
  await wordsIn(box).fill('say hello')
  await page.keyboard.press('Enter')
  await started(seen)
  await expect(box).toHaveCount(0)
  box = await openBox(page, 'shell')
  await page.keyboard.press('Enter')
  await expect.poll(() => seen.sessions.length, { timeout: STEP_MS }).toBe(2)
  await expect(box).toHaveCount(0)
  box = await openAsLeft(page)
  await expect(chip(box, 'asks')).toHaveAttribute('aria-checked', 'true')
  await wordsIn(box).fill('and again')
  await page.keyboard.press('Enter')
  await expect.poll(() => seen.sessions.length, { timeout: STEP_MS }).toBe(3)
  expect(seen.bodies.map((b) => b.agentId)).toEqual(['asks', 'shell', 'asks'])
})

test('arguments typed for a start go with the words that were kept: the next start has none', async ({ browser }) => {
  const dir = folder(`args-${mark()}`)
  const page = await dayPage(browser, { server: own.started })
  const seen = starts(page)
  let box = await openBox(page)
  await (await folderField(box)).fill(dir)
  await box.locator('[data-new-work-with]').click()
  const args = box.locator('[data-new-work-who-fields] input[data-launch-args]')
  await args.fill('--model=earlier')
  await wordsIn(box).fill('for later')
  await expect(box.locator('[data-new-work-with]')).toContainText('with your arguments')
  await page.keyboard.press('Alt+2')
  await expect(box.locator('input[data-new-work-letters]')).toBeVisible()
  await page.keyboard.press('Enter')
  await expect(box).toHaveCount(0)
  box = await openAsLeft(page)
  await page.keyboard.press('Alt+1')
  await expect(box.locator('[data-new-work-with]')).not.toContainText('with your arguments')
  await wordsIn(box).fill('say hello')
  await page.keyboard.press('Enter')
  const s = await started(seen)
  expect(seen.bodies[0]).not.toHaveProperty('args')
  expect((await own.api.session(s.id)).command).not.toContain('--model=earlier')
})

test('the line under Who opens the four in place; an effort chosen is said, sent as the agent takes it, and kept for that agent alone', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  let box = await openBox(page)
  const who = () => box.locator('[data-new-work-with]')
  const fields = () => box.locator('[data-new-work-who-fields]')
  await expect(fields()).toBeHidden()
  await who().click()
  await expect(who()).toHaveAttribute('aria-expanded', 'true')
  await expect(fields()).toContainText('Claude Code, this time')
  for (const label of ['Model', 'Effort', 'Account', 'More arguments']) await expect(fields().getByText(label, { exact: true })).toBeVisible()
  await fields().locator('[data-launch-effort-select]').click()
  await page.getByRole('option', { name: 'high', exact: true }).click()
  await expect(who()).toContainText('high effort')
  await wordsIn(box).fill('say hello')
  const seen = starts(page)
  await wordsIn(box).press('Enter')
  const s = await started(seen)
  expect(seen.bodies[0]).toMatchObject({ effort: 'high' })
  expect((await own.api.session(s.id)).command).toContain('--effort=high')
  await expect(box).toHaveCount(0)
  box = await openBox(page)
  await expect(who()).toContainText('high effort')
  await chip(box, 'asks').click()
  await expect(who()).not.toContainText('effort')
})

test('the shell stands last under Who, is no agent, and says so', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page, 'shell')
  await expect(box.locator('[data-launch-agent]').last()).toHaveText(/A shell$/)
  await expect(box.locator('[data-new-work-shell]')).toHaveText('A program of its own, not an agent')
})

test("with Yolo on for new work the box opens with it on; without words Enter still does nothing, and with them the line says it runs without asking", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  await page.route('**/api/catalog', async (route) => {
    const r = await route.fetch()
    await route.fulfill({ response: r, json: { ...((await r.json()) as object), yoloDefault: true } })
  })
  const box = await openBox(page)
  await expect(box.locator('[data-yolo-switch]')).toHaveAttribute('aria-checked', 'true')
  await expect(box.locator('[data-yolo-words]')).toHaveText('runs without asking')
  const seen = starts(page)
  await page.keyboard.press('Enter')
  await settled(page)
  expect(seen.posts).toBe(0)
  await wordsIn(box).fill('say hello')
  await expect(lineOf(box)).toHaveText(/, with Yolo: it runs without asking\.$/)
})

test('the switch: Alt 2 keeps and Alt 1 starts, Enter does what it says, and it opens where it was used last, after a restart too', async ({ browser }) => {
  let page = await dayPage(browser, { server: own.started })
  let box = await openBox(page)
  const dir = folder(`later-${mark()}`)
  await (await folderField(box)).fill(dir)
  const words = 'keep this in dispatch, or ask brakeman'
  await wordsIn(box).fill(words)
  // Nothing written moves it, nor does Alt 3.
  await page.keyboard.press('Alt+3')
  await expect(place(box, 'start')).toHaveAttribute('aria-checked', 'true')
  await expect(box.getByRole('radiogroup', { name: 'What Enter does' }).getByRole('radio')).toHaveCount(2)
  await page.keyboard.press('Alt+2')
  await expect(place(box, 'keep')).toHaveAttribute('aria-checked', 'true')
  await expect(wordsIn(box)).toBeFocused()
  await expect(wordsIn(box)).toHaveValue(words)
  await expect(lineOf(box)).toHaveText(`Enter only keeps it, as a ticket in ${basename(dir)}. Nothing starts. It waits in Dispatch.`)
  for (const gone of ['[data-new-work-who]', '[data-launch-yolo]', '[data-new-work-name]', '[data-new-work-start]']) await expect(box.locator(gone)).toHaveCount(0)
  // Its letters stand before the press: a press before them would only show them.
  await expect(box.locator('input[data-new-work-letters]')).toBeVisible()
  const seen = starts(page)
  await page.keyboard.press('Enter')
  await expect(box).toHaveCount(0)
  await expect(page.locator('[data-line-left]').filter({ hasText: 'Kept as ' }).first()).toBeVisible()
  expect(seen.posts).toBe(0)
  // Another page, on the server started again: still on Keep, where no words keep nothing.
  await page.context().close()
  await own.restart()
  page = await dayPage(browser, { server: own.started })
  box = await openAsLeft(page)
  await expect(place(box, 'keep')).toHaveAttribute('aria-checked', 'true')
  await expect(lineOf(box)).toHaveText('No words yet: Enter does nothing.')
  await page.keyboard.press('Enter')
  await expect(box).toBeVisible()
  // The dialog is one press away from there too.
  await box.locator('[data-new-work-all]').click()
  await expect(page.getByRole('dialog', { name: 'Launch agent' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  box = await openAsLeft(page)
  await page.keyboard.press('Alt+1')
  await chip(box, 'prompted').click()
  await wordsIn(box).fill('say hello')
  const again = starts(page)
  await page.keyboard.press('Enter')
  await started(again)
  await page.context().close()
  page = await dayPage(browser, { server: own.started })
  box = await openAsLeft(page)
  await expect(place(box, 'start')).toHaveAttribute('aria-checked', 'true')
  // The cursor in a field the other choice does not have goes to the words, so that the keys still reach the box; the arrows move too.
  await box.locator('input[data-new-work-name]').focus()
  await page.keyboard.press('Alt+2')
  await expect(wordsIn(box)).toBeFocused()
  await place(box, 'keep').focus()
  await page.keyboard.press('ArrowLeft')
  await expect(place(box, 'start')).toBeFocused()
  await expect(place(box, 'start')).toHaveAttribute('aria-checked', 'true')
})

test('Keep in Dispatch: two lines are a ticket of the folder\'s project, its first with the letters shown, and nothing starts', async ({ browser }) => {
  const dir = folder(`shop-${mark()}`)
  const page = await dayPage(browser, { server: own.started })
  const seen = starts(page)
  let box = await openAsLeft(page)
  const keep = () => box.locator('[data-new-work-keep]')
  const letters = () => box.locator('input[data-new-work-letters]')
  await place(box, 'keep').click()
  await expect(keep()).toBeDisabled()
  await (await folderField(box)).fill(dir)
  await wordsIn(box).fill('Cart total\nIt is wrong with a coupon.')
  await expect(letters()).toHaveValue(/^[A-Z][A-Z0-9]+$/)
  await letters().fill('s')
  await expect(keep()).toBeDisabled()
  const key = `K${mark().toUpperCase().replace(/[^A-Z0-9]/g, '').slice(-5)}`
  await letters().fill(key.toLowerCase())
  await expect(letters()).toHaveValue(key)
  // Held, and pressed twice: one ticket.
  let posts = 0
  let go = () => {}
  const held = new Promise<void>((r) => (go = r))
  await page.route('**/api/dispatch/keep', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback()
    posts++
    await held
    await route.fallback()
  })
  await keep().dblclick()
  await expect.poll(() => posts).toBe(1)
  await expect(lineOf(box)).toHaveText('It is being kept.')
  go()
  await expect(box).toHaveCount(0)
  const said = page.locator('[data-line-left]').filter({ hasText: `Kept as ${key}-1` }).first()
  await expect(said).toBeVisible()
  await said.getByRole('link', { name: 'Open' }).or(said.getByRole('button', { name: 'Open' })).click()
  await expect(page).toHaveURL(new RegExp(`/dispatch/${key}/1$`))
  const t = await own.api.ok<{ ticket: { title: string; description: string } }>('GET', `/api/dispatch/tickets/${key}-1`)
  expect(t.ticket).toMatchObject({ title: 'Cart total', description: 'It is wrong with a coupon.' })
  // Once more there: no letters are asked, and the ticket is the next. Its words went with the first.
  box = await openAsLeft(page)
  await expect(wordsIn(box)).toHaveValue('')
  await expect(place(box, 'keep')).toHaveAttribute('aria-checked', 'true')
  await (await folderField(box)).fill(dir)
  await wordsIn(box).fill('second')
  await expect(box.locator('[data-new-work-read]')).toBeVisible()
  await expect(box.locator('[data-new-work-project]')).toHaveCount(0)
  await page.unroute('**/api/dispatch/keep')
  await page.route('**/api/dispatch/keep', (route) => (route.request().method() === 'POST' ? route.fulfill({ status: 503, contentType: 'application/json', body: JSON.stringify({ error: { code: 'dispatch_unavailable', message: 'Dispatch is read-only' } }) }) : route.fallback()))
  await keep().click()
  await expect(box.locator('[data-launch-error]')).toContainText('Dispatch is read-only')
  await expect(wordsIn(box)).toHaveValue('second')
  await page.unroute('**/api/dispatch/keep')
  await keep().click()
  await expect(page.locator('[data-line-left]').filter({ hasText: `Kept as ${key}-2` }).first()).toBeVisible()
  expect(seen.posts).toBe(0)
})

const folderChip = (box: Locator, path: string) => box.locator(`[data-folder-chip="${path}"]`)

test('Where shows the folders used last by name, the last used lit; another one pressed is where the start goes, and no chip moves', async ({ browser }) => {
  const tag = mark()
  const [b, c, a] = [folder(`b-${tag}`, 'main'), folder(`c-${tag}`), folder(`a-${tag}`, 'feat/pay')]
  for (const cwd of [b, c, a]) made.push((await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'prompted', name: 'used here', cwd })).id)
  const page = await dayPage(browser, { server: own.started })
  let box = await openBox(page)
  const ours = () => box.locator('[data-folder-chip]').evaluateAll((els, t) => els.map((e) => e.getAttribute('data-folder-chip')!).filter((p) => p.endsWith(t)), tag)
  await expect.poll(ours).toEqual([a, b, c])
  await expect(folderChip(box, a)).toHaveAttribute('aria-checked', 'true')
  await expect(folderChip(box, a)).toHaveText(`a-${tag}feat/pay`)
  const all = await box.locator('[data-folder-chip]').allTextContents()
  await wordsIn(box).fill('say hello')
  await folderChip(box, b).click()
  await expect(folderChip(box, b)).toHaveAttribute('aria-checked', 'true')
  await expect(wordsIn(box)).toBeFocused()
  await expect(lineOf(box)).toHaveText(`Enter starts Claude Code in b-${tag}, on main. It asks first.`)
  expect(await box.locator('[data-folder-chip]').allTextContents()).toEqual(all)
  const seen = starts(page)
  await page.keyboard.press('Enter')
  expect((await started(seen)).cwd).toBe(b)
  await expect(box).toHaveCount(0)
  box = await openBox(page)
  await expect.poll(ours).toEqual([a, b, c])
  await expect(folderChip(box, b)).toHaveAttribute('aria-checked', 'true')
  // One Tab stop, the arrows within it.
  await folderChip(box, b).focus()
  await page.keyboard.press('ArrowRight')
  await expect(folderChip(box, c)).toBeFocused()
  await expect(folderChip(box, c)).toHaveAttribute('aria-checked', 'true')
  await expect(folderChip(box, b)).toHaveAttribute('tabindex', '-1')
})

test('Another folder opens the field in place, says what was read of it, and the folder typed stands lit at the end', async ({ browser }) => {
  const tag = mark()
  const [plain, repo] = [folder(`plain-${tag}`), folder(`repo-${tag}`, 'main')]
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page)
  await wordsIn(box).fill('say hello')
  const read = box.locator('[data-new-work-read]')
  await expect(box.locator('[data-new-work-another]')).toHaveAttribute('aria-expanded', 'false')
  await (await folderField(box)).fill(plain)
  await expect(read).toHaveText('not in git')
  await expect(lineOf(box)).toHaveText(`Enter starts Claude Code in plain-${tag}. It asks first.`)
  await (await folderField(box)).fill(repo)
  await expect(read).toHaveText('git, main')
  await wordsIn(box).click()
  await box.locator('[data-new-work-another]').click()
  await expect(box.locator('[data-dir-input]')).toHaveCount(0)
  await expect(box.locator('[data-folder-chip]').last()).toHaveAttribute('data-folder-chip', repo)
  await expect(folderChip(box, repo)).toHaveAttribute('aria-checked', 'true')
  // Another one pressed: it stands where it stood, a press away.
  await box.locator('[data-folder-chip]').first().click()
  await expect(folderChip(box, repo)).toHaveAttribute('aria-checked', 'false')
  await folderChip(box, repo).click()
  await expect(lineOf(box)).toContainText(`in repo-${tag}, on main`)
})

test('the line says what Yolo does, and nothing of asking for a shell; the way in it is a press that changes it', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const box = await openBox(page)
  const line = lineOf(box)
  await wordsIn(box).fill('say hello')
  await expect(line).toContainText('It asks first.')
  const yolo = box.locator('[data-yolo-switch]')
  await expect(box.locator('[data-yolo-words]')).toHaveText('runs without asking')
  await yolo.click()
  await expect(yolo).toHaveAttribute('aria-checked', 'true')
  await expect(line).toContainText(', with Yolo: it runs without asking.')
  await expect(line).not.toContainText('asks first')
  await chip(box, 'shell').click()
  await expect(yolo).toBeDisabled()
  await expect(yolo).toHaveAttribute('aria-checked', 'false')
  await expect(box.locator('[data-yolo-words]')).toHaveText('does not apply to a shell')
  await expect(line).not.toContainText('ask')

  await chip(box, 'chat-open').click()
  const way = line.locator('[data-line-way]')
  // It opens on the way the agent was last started.
  await expect(way).toHaveText(/^in (Chat|its terminal)$/)
  if ((await way.textContent()) === 'in Chat') await way.click()
  await expect(way).toHaveText('in its terminal')
  await way.click()
  await expect(way).toHaveText('in Chat')
  const held = await holdStarts(page)
  await wordsIn(box).focus()
  await page.keyboard.press('Enter')
  await expect.poll(() => held.length).toBe(1)
  expect(held[0]!.request().postDataJSON()).toMatchObject({ agentId: 'chat-open', way: 'protocol' })
  await held[0]!.abort()
})

for (const size of [{ width: 1440, height: 900 }, { width: 2000, height: 810 }, { width: 390, height: 844, touch: true }]) {
  for (const theme of ['light', 'dark'] as const) {
    test(`at ${size.width} x ${size.height}, ${theme}, a long folder and six lines of words cut nothing, and Start is in view`, async ({ browser }) => {
      const page = await dayPage(browser, { server: own.started, ...size, theme, ...(size.touch ? { path: '/sessions' } : {}) })
      await page.getByRole('button', { name: /New work/ }).first().click()
      const box = boxOf(page)
      await place(box, 'start').click()
      await chip(box, 'prompted').click()
      await wordsIn(box).fill(['one', 'two', 'three', 'four', 'five', 'six'].join('\n'))
      const long = join(own.root, 'a-folder-with-a-long-name', 'x'.repeat(200 - own.root.length))
      mkdirSync(long, { recursive: true })
      await (await folderField(box)).fill(long)
      await wordsIn(box).click()
      await atRest(box)
      await expect(startOf(box)).toBeInViewport({ ratio: 1 })
      await expect(box.locator('[data-launch-yolo]')).toBeInViewport({ ratio: 1 })
      await noSideways(page, { root: box })
      await page.screenshot({ path: test.info().outputPath('box.png') })
      const seen = await walk(page, box)
      expect(seen.failures, worst(seen.failures)).toEqual([])
      // On Keep in Dispatch: the switch whole, its button in view, and every text over its floor too.
      await place(box, 'keep').click()
      await expect(box.locator('[data-new-work-letters]')).toBeVisible()
      await atRest(box)
      for (const whole of [place(box, 'start'), place(box, 'keep'), box.locator('[data-new-work-keep]')]) await expect(whole).toBeInViewport({ ratio: 1 })
      await noSideways(page, { root: box })
      const kept = await walk(page, box)
      expect(kept.failures, worst(kept.failures)).toEqual([])
      await page.screenshot({ path: test.info().outputPath('box-keep.png') })
    })
  }
}
