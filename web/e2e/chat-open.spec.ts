import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import type { Browser, BrowserContext, Locator, Page } from '@playwright/test'
import { atRest, budget, dayPage, expect, holdWelcome, openLaunchDialog, test, tokenAsk, type Session } from './fixtures'
import { LONG_MS, STEP_MS } from './chat-fixtures'
import { ownServer, type OwnServer } from './own-server'

// A session launched as Chat opens in Chat (the opening in Chat, docs/plans/chat-or-terminal.md), with the real page, on a server of
// the spec's own: copies of the Claude Code stub with its chat declared and its prompt known (web/e2e/stub-agent.sh in its terminal,
// web/e2e/stub-protocol.mjs as its chat's child). The server starts the agent in its terminal and, at its prompt, moves the session
// to a fresh chat by itself; the first line is the page's own, sent once the chat is ready. Every step waits on a mechanism the stubs
// give: the stub's first prompt held behind a file the spec writes (STUB_START_GATE, $HOME/.stub-sessions/<id>.start), and the chat's
// start held at its initialize ($HOME/.stub-sessions/initialize.hold), while which the move to the chat stays under way and the chat
// is drawn starting. What the chat was told is read from the stub's transcript of the chat's conversation, by its id.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const made: string[] = []

/** The stub's own prompt, "> " and what is typed after it as the last row. */
const STUB_PROMPT = String.raw`(?m)^> ?[^\n]*\s*\z`
const ENV = { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath }
const TRUST = String.raw`Is\s*this\s*a\s*project\s*you\s*created\s*or\s*one\s*you\s*trust\?`
const TRUST_ANSWERS = [
  { label: 'Yes, I trust this folder', input: '\u001b[B\r' },
  { label: 'No, exit', input: '\r' },
]

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('chat-open', {
    agents: [
      // Its prompt at once.
      { id: 'claude-open', from: 'claude', name: 'Claude Code (open)', env: ENV, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' } },
      // Its prompt held behind the spec's gate.
      { id: 'claude-gated', from: 'claude', name: 'Claude Code (gated)', env: { ...ENV, STUB_START_GATE: '1' }, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' } },
      // Behind the gate, the queries an agent's TUI asks its terminal as it starts.
      { id: 'claude-asks', from: 'claude', name: 'Claude Code (asks)', env: { ...ENV, STUB_START_GATE: '1', STUB_QUERIES: '1' }, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' } },
      // Claude Code's question about a folder's tool servers first: its form for one server, and its form for several.
      { id: 'claude-tools', from: 'claude', name: 'Claude Code (tools)', env: { ...ENV, STUB_CLAUDE_TOOLS: '1' }, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' } },
      { id: 'claude-tools2', from: 'claude', name: 'Claude Code (tools, several)', env: { ...ENV, STUB_CLAUDE_TOOLS: '2' }, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' } },
      // Claude Code's folder trust question first.
      { id: 'claude-trust', from: 'claude', name: 'Claude Code (trust)', env: { ...ENV, STUB_CLAUDE_TRUST: '1' }, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' }, trustPrompt: TRUST, trustAnswers: TRUST_ANSWERS },
      // The same, then any-event mouse tracking on as Claude Code turns it on at its prompt, the prompt held behind the spec's gate.
      { id: 'claude-mouse', from: 'claude', name: 'Claude Code (trust, mouse)', env: { ...ENV, STUB_CLAUDE_TRUST: '1', STUB_MOUSE_GATE: '1' }, promptShape: STUB_PROMPT, protocol: { name: 'claude-stream-json' }, trustPrompt: TRUST, trustAnswers: TRUST_ANSWERS },
    ],
  })
  mkdirSync(join(own.home, '.stub-sessions'), { recursive: true })
})

/** The server's own bound on a session's stop (DELETE waits for it, 15 s), and a request's step for its answer after. */
const STOP_MS = 15_000 + STEP_MS

// Each case ends the sessions it made as it ends, so that the file's sessions stay within the server's limit however many cases it
// has. Each stop is bounded by STOP_MS, which the case's timeout is raised by; a stop that fails or runs out is said once every
// stop has been tried, and only for a case that passed, so that it never takes the place of the case's own failure.
test.afterEach(async () => {
  const ids = made.splice(0)
  if (ids.length === 0) return
  budget(ids.length * STOP_MS)
  const failed: string[] = []
  for (const id of ids) {
    let timer: ReturnType<typeof setTimeout> | undefined
    try {
      const r = await Promise.race([
        own.api.stopSession(id),
        new Promise<never>((_, reject) => (timer = setTimeout(() => reject(new Error(`no answer within ${STOP_MS} ms`)), STOP_MS))),
      ])
      if (r.status >= 300 && r.status !== 404) failed.push(`${id}: ${r.status} ${JSON.stringify(r.body)}`)
    } catch (e) {
      failed.push(`${id}: ${e instanceof Error ? e.message : String(e)}`)
    } finally {
      clearTimeout(timer)
    }
  }
  if (failed.length > 0 && test.info().status === test.info().expectedStatus) throw new Error(`the case's sessions were not all stopped: ${failed.join('; ')}`)
})

test.afterAll(async () => {
  release()
  await own.stop()
})

const stubs = () => join(own.home, '.stub-sessions')
/** The chat's start held at its initialize: the move to the chat stays under way, its chat drawn starting. */
function holdStart() {
  writeFileSync(join(stubs(), 'initialize.hold'), 'hold\n')
}
function release() {
  if (own) rmSync(join(stubs(), 'initialize.hold'), { force: true })
}
function stubText(conv: string, ext: string): string {
  const p = join(stubs(), `${conv}.${ext}`)
  return existsSync(p) ? readFileSync(p, 'utf8') : ''
}
/** What the chat of conversation conv was told, from its transcript (by its id: a listing is a moment). */
function chatLines(conv: string): string[] {
  return stubText(conv, 'txt')
    .split('\n')
    .filter((l) => l.startsWith('chat: '))
}

/** The Launch dialog, an agent picked, Run as Chat, the task typed (or none), launched: the session the server made. */
async function launchAsChat(page: Page, agent: string, task = '', before?: () => Promise<void>): Promise<{ s: Session; conv: string }> {
  budget(8 * STEP_MS)
  const dialog = await openLaunchDialog(page)
  await expect(dialog.getByRole('button', { name: 'Launch', exact: true })).toBeVisible()
  const radio = dialog.getByRole('radio', { name: new RegExp(`${agent.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`) })
  await radio.click()
  await expect(radio).toHaveAttribute('aria-checked', 'true')
  const chat = dialog.locator('[data-launch-run-as] [data-run-as-side="protocol"]')
  await chat.click()
  await expect(chat).toHaveAttribute('aria-checked', 'true')
  const field = dialog.locator('[data-launch-message] textarea')
  if (task) await field.fill(task)
  await before?.()
  const created = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/sessions')
  await dialog.getByRole('button', { name: 'Launch', exact: true }).click()
  const answer = await created
  const s = (await answer.json()) as Session
  if (s.id) made.push(s.id)
  expect(answer.status(), 'the launch made a session').toBe(201)
  // The launch carried no task: the page keeps it.
  expect(JSON.parse(answer.request().postData() ?? '{}')).not.toHaveProperty('message')
  const conv = s.agentSession?.id ?? ''
  expect(conv).not.toBe('')
  await expect(page).toHaveURL(new RegExp(`/sessions/${s.id}$`), { timeout: STEP_MS })
  return { s, conv }
}

/** The session view once its connection's welcome is read. */
async function welcomed(page: Page): Promise<Locator> {
  budget(LONG_MS)
  const view = page.locator('[data-session-way]').first()
  await expect(view).toHaveAttribute('data-welcomed', 'true', { timeout: LONG_MS })
  return view
}

/** The conversation of the session's chat once the move to it has ended: a fresh one, not the terminal's. */
async function chatConv(id: string, terminalConv: string): Promise<string> {
  budget(LONG_MS)
  let conv = ''
  await expect
    .poll(async () => {
      const s = await own.api.session(id)
      conv = s.way === 'protocol' && s.agentSession?.id !== terminalConv ? (s.agentSession?.id ?? '') : ''
      return conv
    }, { timeout: LONG_MS })
    .not.toBe('')
  return conv
}

/** The chat's turn whose words hold `text`, once it has ended. */
async function turnDone(page: Page, text: string): Promise<Locator> {
  budget(LONG_MS)
  const turn = page.locator('[data-chat-turn]').filter({ hasText: text }).last()
  await expect(turn).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
  return turn
}

test('an untouched launch as Chat reaches its chat, the attached terminal having answered the agent\'s own queries', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (asks)')
    const view = await welcomed(page)
    budget(4 * LONG_MS)
    // The page is attached: the stub goes on, asks its terminal, and draws its prompt only once each reply has come.
    writeFileSync(join(stubs(), `${conv}.start`), 'go\n')
    await expect.poll(() => stubText(conv, 'queries').split('\n').filter(Boolean), { timeout: LONG_MS }).toEqual(['da1', 'cpr', 'focus', 'fg', 'bg'])
    // The replies are the terminal's own: nothing was written, and the session moved to a fresh chat by itself, empty and ready.
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const fresh = await chatConv(s.id, conv)
    const chat = page.locator('[data-chat-view]')
    await expect(chat).toBeVisible()
    await expect(page.locator('[data-way-switch]')).toHaveAttribute('data-way', 'protocol')
    await expect(chat.locator('[data-chat-starting]')).toHaveCount(0, { timeout: LONG_MS })
    await expect(chat).toHaveAttribute('data-chat-entries', '0')
    await expect(chat.locator('[data-chat-pending]')).toHaveCount(0)
    expect(chatLines(fresh)).toEqual([])
    // The old refusal's words are said nowhere.
    await expect(page.getByText("Chat opens after the agent's first reply.")).toHaveCount(0)
  } finally {
    await page.context().close()
  }
})

test('board 1: the task is drawn at once as the person\'s row, then is the chat\'s first message, signed by the person, sent once', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Add a /health route to the API, and a test for it.'
  holdStart()
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (open)', task)
    await welcomed(page)
    budget(6 * STEP_MS + 3 * LONG_MS)
    // While the chat starts: the chat drawn, the task the person's row, the agent's row starting; nothing yet told to any chat.
    const chat = page.locator('[data-chat-view]')
    await expect(chat).toBeVisible()
    const row = chat.locator('[data-chat-pending]')
    await expect(row.locator('[data-chat-pending-text]')).toHaveText(task)
    await expect(row.locator('[data-chat-pending-name]')).toHaveText('Nate')
    await expect(row).toHaveAttribute('data-pending-state', 'pending')
    await expect(chat.locator('[data-chat-starting-words]')).toHaveText('Starting claude-open…')
    await expect(page.locator('[data-way-switch]')).toHaveAttribute('data-way', 'protocol')
    await expect(chat.locator('[data-chat-box] textarea')).toBeEnabled()
    await expect(page.locator('[data-way-line]')).toHaveCount(0)
    expect(stubText(conv, 'txt')).not.toContain(task)

    // From here on, at every change of the page and every frame it draws, the task is drawn exactly once: the person's row until the
    // owner names its entry (submit_entry), then that entry; never two, never none.
    await page.evaluate((text) => {
      const w = window as unknown as { __taskCounts: number[] }
      w.__taskCounts = []
      const count = () => {
        let n = 0
        for (const el of Array.from(document.querySelectorAll('[data-chat-view] [data-chat-pending-text], [data-chat-view] [data-chat-prompt-text]'))) if (el.textContent === text) n++
        w.__taskCounts.push(n)
      }
      count()
      new MutationObserver(count).observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true })
      const frame = () => {
        count()
        requestAnimationFrame(frame)
      }
      requestAnimationFrame(frame)
    }, task)
    // The chat ready: the task goes once, as the person's own line for the agent to expand, and the row gives way to the chat's entry.
    release()
    const fresh = await chatConv(s.id, conv)
    const turn = await turnDone(page, `stub chat: ${task}`)
    await expect(turn.locator('[data-chat-prompt-name]')).toHaveText('Nate')
    await expect(chat.locator('[data-chat-pending]')).toHaveCount(0)
    await expect(chat.locator('[data-chat-starting]')).toHaveCount(0)
    const counts = await page.evaluate(() => (window as unknown as { __taskCounts: number[] }).__taskCounts)
    expect(counts.length).toBeGreaterThan(1)
    expect([...new Set(counts)]).toEqual([1])
    expect(chatLines(fresh)).toEqual([`chat: ${task}`])
    expect(stubText(fresh, 'marks').split('\n').filter(Boolean)).toEqual(['unmarked'])
    // Never typed into the terminal.
    expect(stubText(conv, 'txt')).not.toContain(task)
  } finally {
    release()
    await page.context().close()
  }
})

test('board 2: no task; a line sent while the agent starts goes when the chat is ready; a second Send keeps its text in the box', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const first = 'Why does the checkout test fail on Mondays?'
  const second = 'And on Tuesdays?'
  holdStart()
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (open)')
    await welcomed(page)
    budget(10 * STEP_MS + 3 * LONG_MS)
    const chat = page.locator('[data-chat-view]')
    await expect(chat.locator('[data-chat-starting]')).toBeVisible()
    await expect(chat.locator('[data-chat-pending]')).toHaveCount(0)
    const box = chat.locator('[data-chat-box] textarea')
    // An empty chat: the box has the cursor.
    await expect(box).toBeFocused()
    await box.fill(first)
    await box.press('Enter')
    await expect(chat.locator('[data-chat-pending-text]')).toHaveText(first)
    await expect(box).toHaveValue('')
    // A second line is not taken while the first waits: its text stays, Send held.
    await box.fill(second)
    await box.press('Enter')
    await expect(box).toHaveValue(second)
    await expect(chat.locator('[data-chat-send]')).toBeDisabled()
    await expect(chat.locator('[data-chat-pending]')).toHaveCount(1)

    release()
    const fresh = await chatConv(s.id, conv)
    await turnDone(page, `stub chat: ${first}`)
    expect(chatLines(fresh)).toEqual([`chat: ${first}`])
    // Once it went, the box sends as any chat's.
    await expect(box).toHaveValue(second)
    await expect(chat.locator('[data-chat-send]')).toBeEnabled()
    await box.press('Enter')
    await turnDone(page, `stub chat: ${second}`)
    expect(chatLines(fresh)).toEqual([`chat: ${first}`, `chat: ${second}`])
  } finally {
    release()
    await page.context().close()
  }
})

test("the Shell hidden while the chat is drawn starting leaves the cursor in the chat's box (#1285), by its button and by Ctrl+`", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  // The session still in its terminal with its chat drawn starting over it, for as long as the test needs: its connection's welcome is
  // held. (The agent's first prompt held gives the same for eight of the server's looks alone, then the terminal is shown; the chat's
  // start held, the session is a chat already.)
  await page.addInitScript(holdWelcome)
  try {
    budget(2 * LONG_MS)
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    await launchAsChat(page, 'Claude Code (open)')
    await expect.poll(() => page.evaluate(() => !!(window as unknown as { __welcomeHeld?: boolean }).__welcomeHeld), { timeout: LONG_MS }).toBe(true)
    budget(16 * STEP_MS)
    const view = page.locator('[data-session-way]').first()
    const chat = page.locator('[data-chat-view]')
    const box = chat.locator('[data-chat-box] textarea')
    const button = page.locator('[data-shell-button]')
    // The cursor in the Shell's pane: the shell's own connection is held too, so the pane keeps it for the shell.
    const inShell = page.locator('[data-editor-shell-pane]:focus-within')
    const starting = async () => {
      await expect(chat.locator('[data-chat-starting]')).toBeVisible()
      await expect(view).toHaveAttribute('data-session-way', 'terminal')
    }
    await starting()
    await button.click()
    await expect(inShell).toHaveCount(1)
    await button.click()
    await expect(page.locator('[data-editor-area]')).toHaveAttribute('data-editor-area', 'folded')
    await expect(box).toBeFocused()
    // Typed with no click. S is the page's Share and X its Stop: neither opens.
    await page.keyboard.type('sx typed')
    await expect(box).toHaveValue('sx typed')
    await expect(page.getByRole('dialog')).toHaveCount(0)
    // The same by the key, the Shell staying in view.
    await page.keyboard.press('Control+Backquote')
    await expect(inShell).toHaveCount(1)
    await page.keyboard.press('Control+Backquote')
    await expect(box).toBeFocused()
    await page.keyboard.type(' next')
    await expect(box).toHaveValue('sx typed next')
    await starting()
  } finally {
    await page.context().close()
  }
})

/** The terminal of a session whose agent asks first, shown with the line above it; the question's own choices offered. */
async function asksFirst(page: Page, agent = 'claude-trust'): Promise<Locator> {
  budget(4 * STEP_MS + LONG_MS)
  const view = await welcomed(page)
  await expect(view).toHaveAttribute('data-session-way', 'terminal')
  await expect(page.locator('[data-way-line]')).toHaveText(`Moves to Chat once ${agent} is ready.`, { timeout: LONG_MS })
  await expect(page.locator('[data-way-switch]')).toHaveAttribute('data-way', 'terminal')
  await expect(page.locator('[data-chat-view]')).toHaveCount(0)
  await expect(page.locator('.terminal-host')).toBeVisible()
  return view
}

test('board 3, answered by its choice: the terminal with the line, then the chat opens by itself and the task is sent', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Rename the billing job.'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (trust)', task)
    const view = await asksFirst(page)
    budget(4 * STEP_MS + 3 * LONG_MS)
    await page.locator('[data-quick-reply]').getByRole('button', { name: /Yes, I trust this folder/ }).click()
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const fresh = await chatConv(s.id, conv)
    await turnDone(page, `stub chat: ${task}`)
    expect(stubText(conv, 'txt').split('\n')).toContain('trust: yes')
    expect(chatLines(fresh)).toEqual([`chat: ${task}`])
    expect(stubText(conv, 'txt')).not.toContain(task)
  } finally {
    await page.context().close()
  }
})

/** The mouse reports the program of conversation conv has read: the last record of its .mouse, 0 before any. */
function miceRead(conv: string): number {
  return Number(stubText(conv, 'mouse').trim().split('\n').pop() || '0')
}
/** The line the program of conversation conv holds typed and not yet entered: the last whole record of its .line, '' before any. */
function lineRead(conv: string): string {
  const records = stubText(conv, 'line').split('\n')
  records.pop()
  return records.at(-1) ?? ''
}
/** The reports xterm makes of the pointer in the session view's terminal (its modes.mouseTrackingMode), '' before its terminal is drawn. */
async function trackingOf(page: Page): Promise<string> {
  return page.evaluate(() => {
    type Term = { element?: HTMLElement; modes: { mouseTrackingMode: string } }
    const t = (window as unknown as { __terms: Term[] }).__terms.filter((x) => x.element?.isConnected && x.element.closest('[data-session-way]')).at(-1)
    return t?.modes.mouseTrackingMode ?? ''
  })
}
/** The pointer, no button held, across the session view's terminal from one corner of its middle to the other, through many cells. */
async function crossTerminal(page: Page): Promise<void> {
  budget(2 * STEP_MS)
  const box = await page.locator('.terminal-host .xterm-screen').first().boundingBox()
  if (!box) throw new Error('the terminal has no box')
  await page.mouse.move(box.x + 0.2 * box.width, box.y + 0.3 * box.height)
  await page.mouse.move(box.x + 0.8 * box.width, box.y + 0.7 * box.height, { steps: 12 })
}

// The agent asks for every move of the pointer once its question is answered (Claude Code at its prompt), its prompt held: a pointer
// crossing the terminal, no button held, before the agent's first reply, is not reported to the program, and the chat opens.
test('board 3, answered by its choice, the pointer then moved over its terminal: no move reaches the agent and the chat opens by itself', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  budget(LONG_MS)
  await page.reload()
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
  const task = 'Rename the billing job, the pointer moving.'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (trust, mouse)', task)
    const view = await asksFirst(page, 'claude-mouse')
    budget(6 * STEP_MS + 5 * LONG_MS)
    await page.locator('[data-quick-reply]').getByRole('button', { name: /Yes, I trust this folder/ }).click()
    // Answered: the agent asks for every move and holds its prompt; the page's terminal has the ask.
    await expect.poll(() => stubText(conv, 'mouse'), { timeout: LONG_MS }).not.toBe('')
    await expect.poll(() => trackingOf(page), { timeout: LONG_MS }).toBe('any')
    await expect(page.locator('.terminal-host .xterm-screen').first()).toBeVisible()
    await expect(page.locator('[data-way-line]')).toHaveText('Moves to Chat once claude-mouse is ready.')
    await crossTerminal(page)
    await crossTerminal(page)
    writeFileSync(join(stubs(), `${conv}.prompt`), 'go\n')
    // A report sent would have been a write and ended the opening: the chat opening says none was, and the agent read none.
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const fresh = await chatConv(s.id, conv)
    await turnDone(page, `stub chat: ${task}`)
    expect(miceRead(conv)).toBe(0)
    expect(stubText(conv, 'txt').split('\n')).toContain('trust: yes')
    expect(chatLines(fresh)).toEqual([`chat: ${task}`])
  } finally {
    await page.context().close()
  }
})

/** A terminal launch of the stand-in that asks for every move, its trust question answered with keys and its trust attention gone. */
async function trustAnswered(page: Page, name: string): Promise<{ s: Session; conv: string; view: Locator }> {
  budget(6 * STEP_MS + 4 * LONG_MS)
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude-mouse', name })
  made.push(s.id)
  const conv = s.agentSession?.id ?? ''
  await page.goto(`/sessions/${s.id}`)
  const view = await welcomed(page)
  await expect(view).toHaveAttribute('data-session-way', 'terminal')
  await expect.poll(() => draws(page, 'Enter to confirm'), { timeout: LONG_MS }).toBe(true)
  await page.locator('.terminal-host .xterm-screen').first().click()
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('Enter')
  // The agent asks for every move once answered, and the session's trust question is no longer what it waits on.
  await expect.poll(() => stubText(conv, 'mouse'), { timeout: LONG_MS }).not.toBe('')
  await expect.poll(() => trackingOf(page), { timeout: LONG_MS }).toBe('any')
  await expect.poll(async () => (await own.api.session(s.id)).attention?.source ?? '', { timeout: LONG_MS }).not.toBe('trust')
  return { s, conv, view }
}

/** Presses Chat on the session's switch, the pointer crossing on its way there, and waits for the move it makes at once. */
async function pressChatAtOnce(page: Page, s: Session, conv: string, view: Locator): Promise<void> {
  budget(4 * STEP_MS + 3 * LONG_MS)
  const chatSide = page.locator('[data-way-switch] [data-way-side="protocol"]')
  await expect(chatSide).toBeEnabled({ timeout: LONG_MS })
  const box = await chatSide.boundingBox()
  if (!box) throw new Error('the Chat side has no box')
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 12 })
  const moved = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/sessions/${s.id}/way`)
  await chatSide.click()
  expect((await moved).status()).toBe(200)
  await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
  await expect(view).not.toHaveAttribute('data-way-noted', /./)
  await expect(page.locator('[data-way-line]').filter({ hasText: "after the agent's first reply" })).toHaveCount(0)
  await chatConv(s.id, conv)
}

// A terminal launch, its question answered with keys (answers the server does not count as written), the pointer crossing the
// terminal at its prompt and again on the way to the switch: Chat, pressed before any message, moves at once.
test('a fresh terminal whose question was answered, the pointer moved over it and on its way to Chat: Chat moves it at once', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  try {
    const { s, conv, view } = await trustAnswered(page, 'a terminal, the pointer moving')
    budget(4 * STEP_MS + LONG_MS)
    await crossTerminal(page)
    writeFileSync(join(stubs(), `${conv}.prompt`), 'go\n')
    await expect.poll(() => draws(page, '> '), { timeout: LONG_MS }).toBe(true)
    await crossTerminal(page)
    await pressChatAtOnce(page, s, conv, view)
    expect(miceRead(conv)).toBe(0)
  } finally {
    await page.context().close()
  }
})

// A second page, joined through a control link, crosses the terminal with its pointer before the owner presses Chat: it holds the
// owner's fact as its welcome says it, keeps its moves from the program too, and the owner's press still moves at once.
test("a control link's page crossing a fresh terminal leaves the owner's press of Chat to move it at once", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  let guest: BrowserContext | undefined
  try {
    const { s, conv, view } = await trustAnswered(page, 'a terminal, a guest moving')
    budget(6 * STEP_MS + 3 * LONG_MS)
    writeFileSync(join(stubs(), `${conv}.prompt`), 'go\n')
    await expect.poll(() => draws(page, '> '), { timeout: LONG_MS }).toBe(true)
    budget(LONG_MS)
    const { token } = await own.api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'control' })
    guest = await browser.newContext({ baseURL: own.started.baseURL, viewport: { width: 1280, height: 800 } })
    await guest.addInitScript(() => localStorage.setItem('conductor.displayName', 'Priya'))
    const g = await guest.newPage()
    await seeTerminals(g)
    await g.goto(`/join/${token}`)
    await g.getByRole('button', { name: 'Join session' }).click({ timeout: LONG_MS })
    // The guest's terminal drawn, welcomed, the prompt on it, and xterm asked for every move.
    await expect(g.locator('[data-session-way]').first()).toHaveAttribute('data-welcomed', 'true', { timeout: LONG_MS })
    await expect.poll(() => draws(g, '> '), { timeout: LONG_MS }).toBe(true)
    await expect.poll(() => trackingOf(g), { timeout: LONG_MS }).toBe('any')
    await crossTerminal(g)
    await crossTerminal(g)
    await pressChatAtOnce(page, s, conv, view)
    expect(miceRead(conv)).toBe(0)
  } finally {
    await guest?.close()
    await page.context().close()
  }
})

// Before the person's first key in a session that stays in its terminal, a pointer's move is kept from the program; after it, the
// move is the program's again.
test("a terminal after the person's first key: a pointer moved over it is reported to the agent", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  try {
    const { conv, view } = await trustAnswered(page, 'a terminal, typed into')
    budget(4 * STEP_MS + 4 * LONG_MS)
    writeFileSync(join(stubs(), `${conv}.prompt`), 'go\n')
    await expect.poll(() => draws(page, '> '), { timeout: LONG_MS }).toBe(true)
    // Crossed before the key: the program reads the key after whatever the crossing sent, so once it holds the key it has read no move.
    await crossTerminal(page)
    await page.keyboard.type('a')
    await expect.poll(() => lineRead(conv), { timeout: LONG_MS }).toBe('a')
    expect(miceRead(conv)).toBe(0)
    // The server has told the page the key was written: no longer fresh, and a crossing now is reported.
    await expect(view).not.toHaveAttribute('data-fresh', /./, { timeout: LONG_MS })
    await crossTerminal(page)
    await expect.poll(() => miceRead(conv), { timeout: LONG_MS }).toBeGreaterThan(0)
  } finally {
    await page.context().close()
  }
})

// The person's first key a standalone Escape, in a session that stays in its terminal: the page names it, the server takes it for a
// write, which ends the fresh fact, and a pointer's move is the program's from then on.
test("a terminal after the person's first key, an Escape: a pointer moved over it is reported to the agent", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  try {
    const { conv, view } = await trustAnswered(page, 'a terminal, an Escape typed')
    budget(4 * STEP_MS + 3 * LONG_MS)
    writeFileSync(join(stubs(), `${conv}.prompt`), 'go\n')
    await expect.poll(() => draws(page, '> '), { timeout: LONG_MS }).toBe(true)
    await expect(view).toHaveAttribute('data-fresh', 'true')
    await page.keyboard.press('Escape')
    // The server has told the page the Escape was written: no longer fresh, the page reports the pointer's moves.
    await expect(view).not.toHaveAttribute('data-fresh', /./, { timeout: LONG_MS })
    await crossTerminal(page)
    await expect.poll(() => miceRead(conv), { timeout: LONG_MS }).toBeGreaterThan(0)
  } finally {
    await page.context().close()
  }
})

test('board 3, answered by single keys in its terminal: the chat opens by itself and the task is sent', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Rename the billing job again.'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (trust)', task)
    const view = await asksFirst(page)
    budget(5 * STEP_MS + 3 * LONG_MS)
    await page.locator('.terminal-host .xterm-screen').first().click()
    // One key a write: Down, then Enter.
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('Enter')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const fresh = await chatConv(s.id, conv)
    await turnDone(page, `stub chat: ${task}`)
    expect(stubText(conv, 'txt').split('\n')).toContain('trust: yes')
    expect(chatLines(fresh)).toEqual([`chat: ${task}`])
  } finally {
    await page.context().close()
  }
})

for (const [form, agent, how, keys, verdict] of [
  ['one server', 'claude-tools', 'Enter', [['Enter', '']], 'confirm without'],
  ['one server', 'claude-tools', 'Up, Up and Enter', [['ArrowUp', '❯ Use this and all future'], ['ArrowUp', '❯ Use this MCP server'], ['Enter', '']], 'confirm use'],
  ['one server', 'claude-tools', 'Escape', [['Escape', '']], 'reject'],
  ['several servers', 'claude-tools2', 'Space, Down, Space, Down and Enter', [['Space', '❯ [ ] tools'], ['ArrowDown', '❯ [✔] search'], ['Space', '❯ [ ] search'], ['ArrowDown', '❯    Enable selected'], ['Enter', '']], 'confirm 0 0'],
  ['several servers', 'claude-tools2', 'Escape', [['Escape', '']], 'reject'],
] as const) {
  test(`the tool servers' question, its form for ${form}, answered with ${how} in its terminal: the chat opens by itself and the task is sent`, async ({ browser }) => {
    const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
    // The page's terminals are seen from the load after this one: loaded again, its first draw waited for.
    await seeTerminals(page)
    budget(LONG_MS)
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    const task = `Use the servers (${form}, ${how}).`
    try {
      const { s, conv } = await launchAsChat(page, agent === 'claude-tools' ? 'Claude Code (tools)' : 'Claude Code (tools, several)', task)
      const view = await asksFirst(page, agent)
      budget(5 * STEP_MS + 3 * LONG_MS)
      // Asked: its keys are judged against the question the session shows.
      await expect(page.locator('[data-way-line]')).toHaveText(`Moves to Chat once ${agent} is ready.`)
      await expect.poll(async () => (await own.api.session(s.id)).attention?.source, { timeout: LONG_MS }).toBe('trust')
      await page.locator('.terminal-host .xterm-screen').first().click()
      // One key a write, each a key of the form's own; the next only once the form has drawn what the one before did (the server
      // has read that frame before the page has it): a key judged on a frame the program is redrawing is a write.
      for (const [key, drawn] of keys) {
        await page.keyboard.press(key)
        if (drawn) await expect.poll(() => draws(page, drawn), { timeout: LONG_MS }).toBe(true)
      }
      await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
      const fresh = await chatConv(s.id, conv)
      await turnDone(page, `stub chat: ${task}`)
      expect(stubText(conv, 'txt').split('\n')).toContain(`tools: ${verdict}`)
      expect(chatLines(fresh)).toEqual([`chat: ${task}`])
    } finally {
      await page.context().close()
    }
  })
}

// The window made shorter at the moment of the answer, as the panel the page opens under the terminal when the question is asked
// does: the program redraws its form at the new height as it ends and then its prompt, and the chat still opens by itself (a
// question answered is judged gone on the program's frame laid out after the answer at the question's width).
test("the tool servers' question answered with Enter as the window is made shorter: the chat opens by itself and the task is sent", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  budget(LONG_MS)
  await page.reload()
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
  const task = 'Use the servers (a shorter window).'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (tools)', task)
    const view = await asksFirst(page, 'claude-tools')
    budget(5 * STEP_MS + 4 * LONG_MS)
    await expect.poll(async () => (await own.api.session(s.id)).attention?.source, { timeout: LONG_MS }).toBe('trust')
    await page.locator('.terminal-host .xterm-screen').first().click()
    // Some rows fewer, and the Enter at once: the program reads the resize as it leaves its form.
    await page.setViewportSize({ width: 1440, height: 760 })
    await page.keyboard.press('Enter')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const fresh = await chatConv(s.id, conv)
    await turnDone(page, `stub chat: ${task}`)
    expect(stubText(conv, 'txt').split('\n')).toContain('tools: confirm without')
    expect(chatLines(fresh)).toEqual([`chat: ${task}`])
  } finally {
    await page.context().close()
  }
})

test("the tool servers' question, its form for several, an Enter on a server's row: taken as the answer, the session moves only after the agent's first reply", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  budget(LONG_MS)
  await page.reload()
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
  const task = 'Never typed after an Enter on a row.'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (tools, several)', task)
    const view = await asksFirst(page, 'claude-tools2')
    budget(12 * STEP_MS + 5 * LONG_MS)
    await expect.poll(async () => (await own.api.session(s.id)).attention?.source, { timeout: LONG_MS }).toBe('trust')
    await page.locator('.terminal-host .xterm-screen').first().click()
    // The program ticks the row off and its form stays; the session took the Enter as the answer: the keys after it are writes.
    await page.keyboard.press('Enter')
    await expect.poll(() => draws(page, '❯ [ ] tools'), { timeout: LONG_MS }).toBe(true)
    await page.keyboard.press('ArrowDown')
    await expect(view).toHaveAttribute('data-way-noted', 'protocol', { timeout: LONG_MS })
    await expect(view).toHaveAttribute('data-session-way', 'terminal')
    await expect.poll(() => draws(page, '❯ [✔] search'), { timeout: LONG_MS }).toBe(true)
    await page.keyboard.press('ArrowDown')
    await expect.poll(() => draws(page, '❯    Enable selected'), { timeout: LONG_MS }).toBe(true)
    await page.keyboard.press('Enter')
    await expect.poll(() => stubText(conv, 'txt').split('\n'), { timeout: LONG_MS }).toContain('tools: confirm 0 1')
    // A first turn in the terminal: the noted move takes the session to its chat, whose box holds the line.
    await page.keyboard.type('hello')
    await page.keyboard.press('Enter')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(page.locator('[data-chat-view] [data-chat-box] textarea')).toHaveValue(task, { timeout: LONG_MS })
    expect(stubText(conv, 'txt')).not.toContain(task)
  } finally {
    await page.context().close()
  }
})

test("the tool servers' question, a named Escape and Up at once: the form reads them as one key and stays, and the session moves only after the agent's first reply", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Never typed after an Escape.'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (tools)', task)
    const view = await asksFirst(page, 'claude-tools')
    budget(10 * STEP_MS + 4 * LONG_MS)
    await expect.poll(async () => (await own.api.session(s.id)).attention?.source, { timeout: LONG_MS }).toBe('trust')
    await page.locator('.terminal-host .xterm-screen').first().click()
    // Escape and Up in one task of the page's, their keydowns the terminal's own: the page names the Escape and sends the Up as INPUT
    // right after it, well within the stub's Escape wait. The Up is a write: the opening ends, its move noted for after the first reply.
    await page.evaluate(() => {
      const at = document.activeElement ?? document.body
      for (const [key, keyCode] of [
        ['Escape', 27],
        ['ArrowUp', 38],
      ] as const) {
        const ev = new KeyboardEvent('keydown', { key, code: key, bubbles: true, cancelable: true })
        Object.defineProperty(ev, 'keyCode', { get: () => keyCode })
        at.dispatchEvent(ev)
      }
    })
    await expect(view).toHaveAttribute('data-way-noted', 'protocol', { timeout: LONG_MS })
    await expect(view).toHaveAttribute('data-session-way', 'terminal')
    expect(stubText(conv, 'txt')).not.toContain('tools:')
    // The form is still up: answered now, then a first turn in the terminal takes the session to its chat, the line in its box.
    await page.keyboard.press('Enter')
    await expect.poll(() => stubText(conv, 'txt').split('\n'), { timeout: LONG_MS }).toContain('tools: confirm without')
    await page.keyboard.type('hello')
    await page.keyboard.press('Enter')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(page.locator('[data-chat-view] [data-chat-box] textarea')).toHaveValue(task, { timeout: LONG_MS })
    expect(stubText(conv, 'txt')).not.toContain(task)
  } finally {
    await page.context().close()
  }
})

test("the trust question answered with Escape: Escape is no key of that question, the session stays in its terminal, and the task is in the chat's box once it moves", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Never typed at the trust question.'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (trust)', task)
    const view = await asksFirst(page)
    budget(10 * STEP_MS + 4 * LONG_MS)
    await page.locator('.terminal-host .xterm-screen').first().click()
    await page.keyboard.press('Escape')
    await expect(view).toHaveAttribute('data-way-noted', 'protocol', { timeout: LONG_MS })
    await expect(page.locator('[data-way-line]')).toHaveText("Moves to Chat after the agent's first reply.")
    await expect(view).toHaveAttribute('data-session-way', 'terminal')
    // The stub ignores the Escape: Down and Enter trust the folder (once the stub has read the Escape alone, so that Down is read
    // apart from it); a first turn in the terminal moves the session.
    await expect.poll(() => stubText(conv, 'txt').split('\n'), { timeout: LONG_MS }).toContain('trust: escape')
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('Enter')
    await expect.poll(() => stubText(conv, 'txt').split('\n'), { timeout: LONG_MS }).toContain('trust: yes')
    await page.keyboard.type('hello')
    await page.keyboard.press('Enter')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(page.locator('[data-chat-view] [data-chat-box] textarea')).toHaveValue(task, { timeout: LONG_MS })
    expect(stubText(conv, 'txt')).not.toContain(task)
    const now = (await own.api.session(s.id)).agentSession?.id ?? ''
    expect(chatLines(now).filter((l) => l.includes(task))).toEqual([])
  } finally {
    await page.context().close()
  }
})

test('board 3, Terminal pressed while the terminal is shown: the opening ends, the session stays in its terminal, the line goes to the draft', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  const task = 'Stay in the terminal.'
  try {
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    const { s, conv } = await launchAsChat(page, 'Claude Code (trust)', task)
    const view = await asksFirst(page)
    budget(12 * STEP_MS + 5 * LONG_MS)
    // Terminal, drawn selected, is pressed: the press is sent, and the opening is over (nothing noted).
    const pressed = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/sessions/${s.id}/way`)
    await page.locator('[data-way-switch] [data-way-side="terminal"]').click()
    const answer = await pressed
    expect(answer.status()).toBe(200)
    expect(JSON.parse(answer.request().postData() ?? '{}')).toEqual({ to: 'terminal' })
    await expect(view).not.toHaveAttribute('data-opening', /./, { timeout: LONG_MS })
    await expect(page.locator('[data-way-line]')).toHaveCount(0)
    await expect(view).not.toHaveAttribute('data-way-noted', /./)
    // The question answered, the prompt drawn: still its terminal, nothing sent to any chat.
    await page.locator('.terminal-host .xterm-screen').first().click()
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('Enter')
    await expect.poll(() => stubText(conv, 'txt').split('\n'), { timeout: LONG_MS }).toContain('trust: yes')
    await expect.poll(() => draws(page, '> '), { timeout: LONG_MS }).toBe(true)
    await expect(view).toHaveAttribute('data-session-way', 'terminal')
    expect((await own.api.session(s.id)).way ?? 'terminal').toBe('terminal')
    expect(stubText(conv, 'txt')).not.toContain(task)
    // A first turn in the terminal, then Chat pressed: the chat's box holds the line, which was never sent.
    await page.keyboard.type('hello')
    await page.keyboard.press('Enter')
    await expect.poll(async () => {
      const info = await own.api.session(s.id)
      return info.attention?.state === 'done' && !!info.firstTurn
    }, { timeout: LONG_MS }).toBe(true)
    await page.locator('[data-way-switch] [data-way-side="protocol"]').click()
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(page.locator('[data-chat-view] [data-chat-box] textarea')).toHaveValue(task, { timeout: LONG_MS })
    await expect(page.locator('[data-chat-pending]')).toHaveCount(0)
    const now = (await own.api.session(s.id)).agentSession?.id ?? ''
    expect(chatLines(now).filter((l) => l.includes(task))).toEqual([])
  } finally {
    await page.context().close()
  }
})

test('text typed into the terminal while it opens: it stays in its terminal, the move noted, and the line is back in the chat\'s draft, never typed', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'the first line'
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (trust)', task)
    const view = await asksFirst(page)
    budget(10 * STEP_MS + 4 * LONG_MS)
    await page.locator('.terminal-host .xterm-screen').first().click()
    await page.keyboard.type('abc')
    // The opening is over: the session is a launch as Chat of the older shape, its move noted for after the first reply.
    await expect(view).toHaveAttribute('data-way-noted', 'protocol', { timeout: LONG_MS })
    await expect(page.locator('[data-way-line]')).toHaveText("Moves to Chat after the agent's first reply.")
    await expect(view).toHaveAttribute('data-session-way', 'terminal')
    // Answered, and a first turn in the terminal: the noted move takes the session to its chat, whose box holds the line.
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('Enter')
    await expect.poll(() => stubText(conv, 'txt').split('\n'), { timeout: LONG_MS }).toContain('trust: yes')
    await page.keyboard.type('hello')
    await page.keyboard.press('Enter')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const box = page.locator('[data-chat-view] [data-chat-box] textarea')
    await expect(box).toHaveValue(task, { timeout: LONG_MS })
    await expect(page.locator('[data-chat-pending]')).toHaveCount(0)
    expect(stubText(conv, 'txt')).not.toContain(task)
    const now = (await own.api.session(s.id)).agentSession?.id ?? ''
    expect(chatLines(now).filter((l) => l.includes(task))).toEqual([])
  } finally {
    await page.context().close()
  }
})

test('a reconnect while the chat begins: the line stays this window\'s and goes once', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Survive a reconnect.'
  // The seam: every WebSocket the page opens is kept, so that the spec can drop the session's.
  await page.addInitScript(keepSockets)
  holdStart()
  try {
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    const { s, conv } = await launchAsChat(page, 'Claude Code (open)', task)
    await welcomed(page)
    budget(8 * STEP_MS + 4 * LONG_MS)
    const chat = page.locator('[data-chat-view]')
    await expect(chat.locator('[data-chat-pending-text]')).toHaveText(task)
    await expect(chat.locator('[data-chat-starting]')).toBeVisible()
    // Dropped and made again while the chat starts.
    await reconnect(page, s.id)
    await expect(chat.locator('[data-chat-pending-text]')).toHaveText(task)
    await expect(chat.locator('[data-chat-starting]')).toBeVisible()
    release()
    const fresh = await chatConv(s.id, conv)
    await turnDone(page, `stub chat: ${task}`)
    expect(chatLines(fresh)).toEqual([`chat: ${task}`])
  } finally {
    release()
    await page.context().close()
  }
})

test('a first line the server refuses, with no transcript entry: back in the box, in the server\'s words', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const other = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Refused, not lost.'
  holdStart()
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (open)', task)
    await welcomed(page)
    budget(30 * STEP_MS + 4 * LONG_MS)
    await expect(page.locator('[data-chat-pending-text]')).toHaveText(task)
    // This window leaves the session's page, its line kept; the chat becomes ready meanwhile, and another window fills its queue: a
    // turn held, then as many messages as a chat keeps waiting.
    await page.getByRole('link', { name: 'Dispatch', exact: true }).first().click()
    await expect(page).toHaveURL(/\/dispatch/, { timeout: STEP_MS })
    await expect(page.locator('[data-session-way]')).toHaveCount(0)
    release()
    const fresh = await chatConv(s.id, conv)
    await other.goto(`/sessions/${s.id}`)
    const otherChat = other.locator('[data-chat-view]')
    await expect(otherChat).toBeVisible({ timeout: LONG_MS })
    const otherBox = otherChat.locator('[data-chat-box] textarea')
    await otherBox.fill('hold the turn')
    await otherBox.press('Enter')
    await expect.poll(() => stubText(fresh, 'held'), { timeout: LONG_MS }).not.toBe('')
    for (let i = 1; i <= 16; i++) {
      await otherBox.fill(`waiting ${i}`)
      await otherBox.press('Enter')
      await expect(otherChat.locator('[data-chat-prompt][data-prompt-state="queued"]')).toHaveCount(i, { timeout: STEP_MS })
    }
    // Back: the line goes, the server refuses it (its queue full), and it comes back into the box with the server's words.
    await page.goBack()
    const chat = page.locator('[data-chat-view]')
    const box = chat.locator('[data-chat-box] textarea')
    await expect(box).toHaveValue(task, { timeout: LONG_MS })
    await expect(chat.locator('[data-chat-said]')).toHaveText('Too many messages are waiting.')
    await expect(chat.locator('[data-chat-pending]')).toHaveCount(0)
    expect(chatLines(fresh).filter((l) => l.includes(task))).toEqual([])
    writeFileSync(join(stubs(), `${fresh}.go`), 'go\n')
  } finally {
    release()
    await other.context().close()
    await page.context().close()
  }
})

/** The seam that keeps every WebSocket a page opens, so that a spec can drop the session's. */
function keepSockets() {
  const Native = window.WebSocket
  const kept: Array<InstanceType<typeof Native>> = []
  ;(window as unknown as { __sockets: typeof kept }).__sockets = kept
  window.WebSocket = class extends Native {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols)
      kept.push(this)
    }
  } as typeof Native
}

/** Drops the page's connection to session id and makes it again with Reconnect, its welcome read. */
async function reconnect(page: Page, id: string): Promise<void> {
  budget(3 * LONG_MS)
  await page.evaluate((id) => (window as unknown as { __sockets: Array<{ url: string; close: () => void }> }).__sockets.filter((w) => w.url.includes(`/ws/sessions/${id}`)).at(-1)?.close(), id)
  const again = page.getByRole('button', { name: 'Reconnect', exact: true })
  await expect(again).toBeVisible({ timeout: LONG_MS })
  await again.click()
  await expect(page.locator('[data-session-way]').first()).toHaveAttribute('data-welcomed', 'true', { timeout: LONG_MS })
}

/** The join page of a link of `role` to session id, joined as Priya, its sockets kept. */
async function joinKept(browser: Browser, id: string, role: 'view' | 'control'): Promise<{ ctx: BrowserContext; g: Page }> {
  budget(3 * STEP_MS)
  const { token } = await own.api.ok<{ token: string }>('POST', `/api/sessions/${id}/links`, { role })
  const ctx = await browser.newContext({ baseURL: own.started.baseURL, viewport: { width: 1280, height: 800 } })
  try {
    await ctx.addInitScript(() => localStorage.setItem('conductor.displayName', 'Priya'))
    await ctx.addInitScript(keepSockets)
    const g = await ctx.newPage()
    await g.goto(`/join/${token}`)
    await g.getByRole('button', { name: 'Join session' }).click()
    return { ctx, g }
  } catch (e) {
    await ctx.close()
    throw e
  }
}

test("a control link's viewer: its line is not sent by itself, it comes back to its box; a view link has no box", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const links: Array<{ ctx: BrowserContext; g: Page }> = []
  try {
    const { s, conv } = await launchAsChat(page, 'Claude Code (gated)')
    await welcomed(page)
    budget(14 * STEP_MS + 6 * LONG_MS)
    // Both links joined while the session opens (its prompt held): each window knows it opens in Chat.
    const control = await joinKept(browser, s.id, 'control')
    links.push(control)
    const view = await joinKept(browser, s.id, 'view')
    links.push(view)
    for (const g of [control.g, view.g]) await expect(g.locator('[data-session-way]').first()).toHaveAttribute('data-opening', /starting|shown/, { timeout: LONG_MS })
    // Its prompt drawn, the move begins, and its chat's start is held (within the chat's own bound on its initialize's answer):
    // each link's window, its connection made again meanwhile, is welcomed into the chat's way while the move runs, and draws the chat
    // starting; the view link's has no box.
    holdStart()
    writeFileSync(join(stubs(), `${conv}.start`), 'go\n')
    await expect.poll(async () => (await own.api.session(s.id)).way, { timeout: LONG_MS }).toBe('protocol')
    for (const g of [control.g, view.g]) {
      await reconnect(g, s.id)
      await expect(g.locator('[data-chat-starting]')).toBeVisible({ timeout: LONG_MS })
    }
    await expect(view.g.locator('[data-chat-box]')).toHaveCount(0)
    const box = control.g.locator('[data-chat-box] textarea')
    await box.fill('A line from a link.')
    await box.press('Enter')
    await expect(control.g.locator('[data-chat-pending-text]')).toHaveText('A line from a link.')
    release()
    const fresh = await chatConv(s.id, conv)
    await expect(box).toHaveValue('A line from a link.', { timeout: LONG_MS })
    await expect(control.g.locator('[data-chat-pending]')).toHaveCount(0)
    await expect(control.g.locator('[data-chat-view]')).toHaveAttribute('data-chat-entries', '0')
    expect(chatLines(fresh)).toEqual([])
  } finally {
    release()
    for (const l of links) await l.ctx.close()
    await page.context().close()
  }
})

type FirstPaint = { pane: boolean; card: boolean; chat: boolean; side: string; path: string }

/** Records what a session's page draws at every frame and on every change: its terminal pane, a connecting card, the chat's starting view, the switch's side, and which session's page it is. */
async function sampleFirstPaint(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as { __firstPaint: Array<{ pane: boolean; card: boolean; chat: boolean; side: string; path: string }> }
    w.__firstPaint = []
    const look = () => {
      // The session page's own view (a tile of another session elsewhere on a page is not it).
      const view = document.querySelector('[data-session-agent] [data-session-way]')
      if (!view) return
      const host = view.querySelector('.terminal-host')
      const sw = document.querySelector('[data-way-switch]')
      w.__firstPaint.push({
        pane: !!host && !host.classList.contains('invisible'),
        card: Array.from(view.querySelectorAll('p')).some((p) => p.textContent === 'Connecting…'),
        chat: !!view.querySelector('[data-chat-view] [data-chat-starting]'),
        side: sw && !sw.closest('.invisible') ? (sw.getAttribute('data-way') ?? '') : '',
        path: location.pathname,
      })
    }
    new MutationObserver(look).observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true })
    const frame = () => {
      look()
      requestAnimationFrame(frame)
    }
    requestAnimationFrame(frame)
  })
}

for (const task of ['Add a /health route to the API, and a test for it.', '']) {
  test(`the window that launched a session as Chat draws the chat from its first paint, its welcome held (${task ? 'a task' : 'no task'})`, async ({ browser }) => {
    const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
    await page.addInitScript(holdWelcome)
    try {
      await page.reload()
      await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
      await sampleFirstPaint(page)
      const { s, conv } = await launchAsChat(page, 'Claude Code (open)', task)
      budget(6 * STEP_MS + 3 * LONG_MS)
      // The launched session's page alone: the page may show another session first.
      const samples = async () => (await page.evaluate(() => (window as unknown as { __firstPaint: FirstPaint[] }).__firstPaint)).filter((x) => x.path === `/sessions/${s.id}`)
      // The connection is held before its welcome: the page draws from what this window knows alone.
      await expect.poll(() => page.evaluate(() => !!(window as unknown as { __welcomeHeld?: boolean }).__welcomeHeld), { timeout: LONG_MS }).toBe(true)
      await expect.poll(async () => (await samples()).length, { timeout: STEP_MS }).toBeGreaterThan(20)
      const chat = page.locator('[data-chat-view]')
      await expect(chat.locator('[data-chat-starting-words]')).toHaveText('Starting claude-open…')
      await expect(chat.locator('[data-chat-box] textarea')).toBeVisible()
      if (task) await expect(chat.locator('[data-chat-pending-text]')).toHaveText(task)
      else await expect(chat.locator('[data-chat-pending]')).toHaveCount(0)
      const held = await samples()
      expect(held.filter((x) => x.pane || x.card || x.side === 'terminal' || !x.chat), JSON.stringify(held.slice(0, 5))).toEqual([])
      expect(held.some((x) => x.side === 'protocol')).toBe(true)
      // Let go: the chat starts and opens, never the terminal pane or the card on the way.
      await page.evaluate(() => (window as unknown as { __releaseWelcome: () => void }).__releaseWelcome())
      const fresh = await chatConv(s.id, conv)
      await expect(chat.locator('[data-chat-starting]')).toHaveCount(0, { timeout: LONG_MS })
      if (task) {
        await turnDone(page, `stub chat: ${task}`)
        expect(chatLines(fresh)).toEqual([`chat: ${task}`])
      }
      const all = await samples()
      expect(all.filter((x) => x.pane || x.card || x.side === 'terminal')).toEqual([])
    } finally {
      await page.context().close()
    }
  })
}

test('Terminal then Chat on an untouched session that opened in Chat: the chat is empty, with its box, and no notice', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  try {
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    const { s, conv } = await launchAsChat(page, 'Claude Code (open)')
    const view = await welcomed(page)
    budget(10 * STEP_MS + 4 * LONG_MS)
    await chatConv(s.id, conv)
    const chat = page.locator('[data-chat-view]')
    await expect(chat.locator('[data-chat-starting]')).toHaveCount(0, { timeout: LONG_MS })
    // Terminal: the chat that never took a message goes back to a terminal started afresh.
    await page.locator('[data-way-switch] [data-way-side="terminal"]').click()
    await expect(view).toHaveAttribute('data-session-way', 'terminal', { timeout: LONG_MS })
    await expect.poll(() => draws(page, '> '), { timeout: LONG_MS }).toBe(true)
    // Chat: a fresh move again, to an empty chat with its box and no notice.
    const moved = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/sessions/${s.id}/way`)
    await page.locator('[data-way-switch] [data-way-side="protocol"]').click()
    expect((await moved).status()).toBe(200)
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(chat.locator('[data-chat-box] textarea')).toBeVisible({ timeout: LONG_MS })
    await expect(chat).toHaveAttribute('data-chat-entries', '0')
    await expect(chat.locator('[data-chat-notice]')).toHaveCount(0)
  } finally {
    await page.context().close()
  }
})

/**
 * The seam that keeps a page from hearing the owner's word on its submits (`submit_entry` and `submit_ok` taken out before the page
 * reads them), as with an owner that names no entry and a word that never comes: the first line's row stays the conversation's last.
 */
function hideSubmitWords() {
  const Native = window.WebSocket
  window.WebSocket = class extends Native {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols)
      this.addEventListener('message', (e: MessageEvent) => {
        if (!(e.data instanceof ArrayBuffer)) return
        const b = new Uint8Array(e.data)
        if (b[0] !== 0x03) return
        const text = new TextDecoder().decode(b.subarray(1))
        if (text.includes('"t":"submit_entry"') || text.includes('"t":"submit_ok"')) e.stopImmediatePropagation()
      })
    }
  } as typeof Native
}

/**
 * How far above the box the conversation ends under its last row `mark`, at rest: what stands between what that row draws (`drawn`,
 * a part of it: an unshaded row's words, as chat-box.spec.ts measures a last reply's body; else the row's own box, a shaded row) and
 * the box once the conversation fills its pane (the row's own space under it, the rows' and the scroller's foot). A conversation this
 * short does not reach the box, so the empty pane above it is not counted.
 */
async function endAbove(page: Page, mark: string, drawn = ''): Promise<number> {
  const chat = page.locator('[data-chat-view]')
  await atRest(chat)
  return chat.evaluate(
    (el, [sel, part]) => {
      const s = el.querySelector<HTMLElement>('[data-chat-scroll]')!
      const rows = el.querySelector<HTMLElement>('[data-chat-rows]')!
      const last = rows.lastElementChild as HTMLElement
      if (!last.matches(sel!)) throw new Error(`the last row is not ${sel}: ${last.outerHTML.slice(0, 120)}`)
      const end = part ? last.querySelector<HTMLElement>(part)! : last
      return rows.getBoundingClientRect().bottom - end.getBoundingClientRect().bottom + Number.parseFloat(getComputedStyle(s).paddingBottom)
    },
    [mark, drawn],
  )
}

test('the conversation ends 12 px above the box under the agent\'s starting row and under the page\'s own first line, at 1440 and 390', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await page.addInitScript(hideSubmitWords)
  const task = 'Add a /health route to the API, and a test for it.'
  holdStart()
  try {
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    await launchAsChat(page, 'Claude Code (open)', task)
    await welcomed(page)
    budget(8 * STEP_MS + 3 * LONG_MS)
    await expect(page.locator('[data-chat-starting]')).toBeVisible({ timeout: LONG_MS })
    // While it starts: the agent's starting row is the last.
    for (const size of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
      await page.setViewportSize(size)
      const under = await endAbove(page, '[data-chat-starting]', ':scope > div')
      expect(under, `under the starting row at ${size.width}: ${under}`).toBeGreaterThan(10)
      expect(under, `under the starting row at ${size.width}: ${under}`).toBeLessThan(14)
    }
    // Ready, its words not heard: the page's own first line stays, the last row, unconfirmed once the page's wait has passed.
    release()
    await expect(page.locator('[data-chat-starting]')).toHaveCount(0, { timeout: LONG_MS })
    await turnDone(page, `stub chat: ${task}`)
    await expect(page.locator('[data-chat-pending]')).toHaveAttribute('data-pending-state', 'uncertain', { timeout: LONG_MS })
    for (const size of [{ width: 390, height: 844 }, { width: 1440, height: 900 }]) {
      await page.setViewportSize(size)
      const under = await endAbove(page, '[data-chat-pending]')
      expect(under, `under the first line's row at ${size.width}: ${under}`).toBeGreaterThan(10)
      expect(under, `under the first line's row at ${size.width}: ${under}`).toBeLessThan(14)
    }
  } finally {
    release()
    await page.context().close()
  }
})

/**
 * The seam that keeps a page from hearing that the terminal of a session opening in Chat is shown (`opensShown` taken out of every
 * control message, welcome and way alike, before the page reads it): the page stays on the chat drawn starting, whatever the server's
 * looks decide, so that what ends the opening meanwhile is judged from there.
 */
function hideShown() {
  const Native = window.WebSocket
  window.WebSocket = class extends Native {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols)
      const remade = new WeakSet<Event>()
      this.addEventListener('message', (e: MessageEvent) => {
        if (remade.has(e) || !(e.data instanceof ArrayBuffer)) return
        const b = new Uint8Array(e.data)
        if (b[0] !== 0x03) return
        const text = new TextDecoder().decode(b.subarray(1))
        if (!text.includes('"opensShown"')) return
        const m = JSON.parse(text) as Record<string, unknown>
        delete m.opensShown
        const body = new TextEncoder().encode(JSON.stringify(m))
        const frame = new Uint8Array(body.length + 1)
        frame[0] = 0x03
        frame.set(body, 1)
        e.stopImmediatePropagation()
        const again = new MessageEvent('message', { data: frame.buffer })
        remade.add(again)
        this.dispatchEvent(again)
      })
    }
  } as typeof Native
}

test('a session that ends while it opens is no longer starting: its terminal is drawn, with what its program printed', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await page.addInitScript(hideShown)
  await seeTerminals(page)
  const task = 'Never typed.'
  try {
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    const { s, conv } = await launchAsChat(page, 'Claude Code (gated)', task)
    const view = await welcomed(page)
    budget(6 * STEP_MS + 3 * LONG_MS)
    await expect(view).toHaveAttribute('data-opening', 'starting', { timeout: LONG_MS })
    await expect(page.locator('[data-chat-pending-text]')).toHaveText(task)
    // The agent exits before its prompt: the server says the end by the session's status alone.
    writeFileSync(join(stubs(), `${conv}.start`), 'exit')
    await expect.poll(async () => (await own.api.session(s.id)).status, { timeout: LONG_MS }).toMatch(/exited|stopped/)
    await expect(view).not.toHaveAttribute('data-opening', /./, { timeout: LONG_MS })
    await expect(page.locator('[data-chat-view]')).toHaveCount(0)
    await expect(page.locator('.terminal-host')).toBeVisible()
    await expect.poll(() => draws(page, 'stub: exited before its prompt'), { timeout: LONG_MS }).toBe(true)
    expect(stubText(conv, 'txt')).not.toContain(task)
  } finally {
    await page.context().close()
  }
})

/**
 * The page's terminal, kept as the view makes it (the frame seam), for reading what it draws. With `sized`, each terminal also keeps:
 * a log in the order xterm.js parses what it is written (`SizeLog`), every frame still going to its transport at once, as it
 * arrives; a count of the writes the page has handed it (`__handed`); and, from an observer of its pane of the test's own, the
 * pane's size at the observer's last call, the first included, with the fit passes its view had made by then (`__pane`).
 */
async function seeTerminals(page: Page, sized = false) {
  await page.addInitScript((sized) => {
    const terms: unknown[] = []
    const w = window as unknown as Record<string, unknown>
    w.__terms = terms
    if (!sized) {
      w.__conductorFrameSeam = { terminal: (t: unknown) => terms.push(t) }
      return
    }
    type Entry = { size?: [number, number]; changed?: boolean; sync?: 'begin' | 'end'; grid?: [number, number] }
    type Term = {
      cols: number
      rows: number
      write(d: string | Uint8Array, cb?: () => void): void
      parser: { registerCsiHandler(id: { prefix?: string; final: string }, cb: (params: (number | number[])[]) => boolean): unknown }
      __log?: Entry[]
      __handed?: number
      __write?: (d: string, cb: () => void) => void
      __pane?: { width: number; height: number; passes: number }
      element?: HTMLElement
    }
    // Each transport's log (its `hand`, one for its life), and the terminal it last wrote to.
    const logs = new Map<unknown, { log: Entry[]; term?: Term; size?: [number, number] }>()
    let feeding: { log: Entry[]; term?: Term } | null = null
    w.__conductorFrameSeam = {
      terminal: (t: Term) => {
        terms.push(t)
        const host = t.element?.closest('.terminal-host') as HTMLElement | null | undefined
        // The pane's border box: the view observes its content box, and the two change together while the pane's padding and border
        // stay as they are.
        if (host)
          new ResizeObserver((es) => {
            const b = es.at(-1)!.borderBoxSize[0]!
            t.__pane = { width: b.inlineSize, height: b.blockSize, passes: Number(host.dataset.fitPasses ?? 0) }
          }).observe(host, { box: 'border-box' })
        for (const [final, sync] of [['h', 'begin'], ['l', 'end']] as const)
          t.parser.registerCsiHandler({ prefix: '?', final }, (params) => {
            if (params.includes(2026)) t.__log?.push({ sync, grid: [t.cols, t.rows] })
            return false
          })
        const write = t.write.bind(t)
        t.__write = write
        t.__handed = 0
        t.write = (d, cb) => {
          t.__handed!++
          if (feeding) {
            feeding.term = t
            t.__log = feeding.log
          }
          write(d, cb)
        }
      },
      take: (frame: Uint8Array, hand: (frames: Uint8Array[]) => void) => {
        let own = logs.get(hand)
        if (!own) logs.set(hand, (own = { log: [] }))
        feeding = own
        try {
          hand([frame])
        } finally {
          feeding = null
        }
        if (frame[0] !== 3) return true
        let c: { t?: string; cols?: number; rows?: number }
        try {
          c = JSON.parse(new TextDecoder().decode(frame.subarray(1)))
        } catch {
          return true
        }
        if ((c.t !== 'welcome' && c.t !== 'resize') || !c.cols || !c.rows) return true
        // The session's size at the welcome, then at each of the server's resizes, and whether the resize changed it from the size
        // this transport heard last (a resize to the same size sends the program nothing). Put in the terminal's parse order by an
        // empty write: after everything written to it before this frame came.
        const size: [number, number] = [c.cols, c.rows]
        const entry: Entry = { size, changed: c.t === 'resize' && !!own.size && (own.size[0] !== size[0] || own.size[1] !== size[1]) }
        own.size = size
        const log = own.log
        if (own.term) own.term.__write!('', () => log.push(entry))
        else log.push(entry)
        return true
      },
    }
  }, sized)
}
/** Whether the session view's terminal draws `text`. */
async function draws(page: Page, text: string): Promise<boolean> {
  return page.evaluate((text) => {
    type Term = { element?: HTMLElement; buffer: { active: { length: number; getLine(i: number): { translateToString(trim?: boolean): string } | undefined } } }
    const t = (window as unknown as { __terms: Term[] }).__terms.filter((x) => x.element?.isConnected && x.element.closest('[data-session-way]')).at(-1)
    if (!t) return false
    const lines: string[] = []
    for (let i = 0; i < t.buffer.active.length; i++) lines.push(t.buffer.active.getLine(i)?.translateToString(true) ?? '')
    return lines.some((l) => l.includes(text))
  }, text)
}

test('a press of Chat on a fresh terminal session moves it at once; a press at a startup question is refused in the server\'s words', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  try {
    budget(10 * STEP_MS + 4 * LONG_MS)
    // Launched as a terminal, untouched, at its prompt: Chat is not dimmed, and a press moves it now, to a fresh chat.
    const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude-open', name: 'a fresh terminal' })
    made.push(s.id)
    await page.goto(`/sessions/${s.id}`)
    const view = await welcomed(page)
    await expect.poll(() => draws(page, '> '), { timeout: LONG_MS }).toBe(true)
    const chatSide = page.locator('[data-way-switch] [data-way-side="protocol"]')
    await expect(chatSide).toBeEnabled()
    await expect(chatSide).not.toHaveAttribute('data-way-held', /./)
    const moved = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/sessions/${s.id}/way`)
    await chatSide.click()
    expect((await moved).status()).toBe(200)
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(view).not.toHaveAttribute('data-way-noted', /./)
    await chatConv(s.id, s.agentSession?.id ?? '')

    // At its startup question: refused, in the server's words, said above the pane.
    const t = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude-trust', name: 'a trust question' })
    made.push(t.id)
    await page.goto(`/sessions/${t.id}`)
    await welcomed(page)
    await expect(page.locator('[data-quick-reply]').getByRole('button', { name: /Yes, I trust this folder/ })).toBeVisible({ timeout: LONG_MS })
    const refused = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/sessions/${t.id}/way`)
    await page.locator('[data-way-switch] [data-way-side="protocol"]').click()
    expect((await refused).status()).toBe(409)
    await expect(page.locator('[data-way-line]')).toHaveText("Its terminal does not show the agent's prompt.")
    await expect(page.locator('[data-session-way]').first()).toHaveAttribute('data-session-way', 'terminal')
  } finally {
    await page.context().close()
  }
})

// A press of Chat refused at the startup question stays said while it holds: a key typed then (one the question does not take) is the
// session's first write, which the server tells every window by its fresh fact alone, and the refusal above the pane stays.
test('a refusal of Chat at the startup question stays when a key is typed into the terminal', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await seeTerminals(page)
  try {
    budget(8 * STEP_MS + 4 * LONG_MS)
    const t = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude-trust', name: 'a trust question, typed into' })
    made.push(t.id)
    await page.goto(`/sessions/${t.id}`)
    const view = await welcomed(page)
    await expect.poll(() => draws(page, 'Enter to confirm'), { timeout: LONG_MS }).toBe(true)
    await expect(view).toHaveAttribute('data-fresh', 'true')
    const refused = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/sessions/${t.id}/way`)
    await page.locator('[data-way-switch] [data-way-side="protocol"]').click()
    expect((await refused).status()).toBe(409)
    const line = page.locator('[data-way-line]')
    await expect(line).toHaveText("Its terminal does not show the agent's prompt.")
    await page.locator('.terminal-host .xterm-screen').first().click()
    await page.keyboard.type('x')
    // The server has told this window the key was written: the session no longer takes a fresh move, and the refusal still stands.
    await expect(view).not.toHaveAttribute('data-fresh', /./, { timeout: LONG_MS })
    await expect(line).toHaveText("Its terminal does not show the agent's prompt.")
    await expect(view).toHaveAttribute('data-session-way', 'terminal')
  } finally {
    await page.context().close()
  }
})

/** What the session view's terminal logged (seeTerminals with `sized`), in the order it parsed what it was written. */
type SizeLog = Array<{ size?: [number, number]; changed?: boolean; sync?: 'begin' | 'end'; grid?: [number, number] }>

/**
 * The session view's terminal, read in the callback of an empty write (which runs once everything written before it is parsed) and
 * kept only when the page handed the terminal nothing between that write and its callback, so that it has then parsed all the page
 * had handed it (else read again, 20 times at most, then returned as not at rest). Its grid as drawn (data-cols, data-rows), its
 * fit passes, its log, and whether its pane is at rest: the pane's border box now the size its observer last saw, and
 * data-fit-passes higher than at that call.
 */
async function termState(page: Page): Promise<{ cols: number; rows: number; passes: number; rest: boolean; log: SizeLog }> {
  return page.evaluate(() => {
    type Term = {
      element?: HTMLElement
      __log?: SizeLog
      __handed?: number
      __write?: (d: string, cb: () => void) => void
      __pane?: { width: number; height: number; passes: number }
    }
    type State = { cols: number; rows: number; passes: number; rest: boolean; log: SizeLog }
    const t = (window as unknown as { __terms: Term[] }).__terms.filter((x) => x.element?.isConnected && x.element.closest('[data-session-way]')).at(-1)
    const none: State = { cols: 0, rows: 0, passes: 0, rest: false, log: [] }
    if (!t?.__write) return none
    return new Promise<State>((done) => {
      const read = (tries: number) => {
        const handed = t.__handed
        t.__write!('', () => {
          if (t.__handed !== handed) return tries > 1 ? read(tries - 1) : done(none)
          const host = t.element?.closest('.terminal-host') as HTMLElement | null | undefined
          const box = host?.getBoundingClientRect()
          const passes = Number(host?.dataset.fitPasses ?? 0)
          const pane = t.__pane
          const rest = !!box && !!pane && box.width === pane.width && box.height === pane.height && passes > pane.passes
          done({ cols: Number(host?.dataset.cols ?? 0), rows: Number(host?.dataset.rows ?? 0), passes, rest, log: [...(t.__log ?? [])] })
        })
      }
      read(20)
    })
  })
}

/**
 * Whether the terminal's log ends in what this case waits for after the session's last change of size, to `cols` x `rows`: the last
 * size the server told this transport is that one; after the last resize that changed it (at or after index `from`, when given),
 * the terminal parsed a synchronized update begun and then ended, the last one ended at that grid; and nothing parsed since begins
 * an update it does not end. With no such resize logged, the last size told and no unfinished update are asked, and only when no `from` is given. The
 * stub draws its question in one synchronized update, erased first (dialog_draw), so here that update is the question drawn again.
 * Not covered: with a raw replay, the attach's own change of size, which comes before the welcome and is not logged (a state
 * replay's welcome carries the snapshot's size, and the resize frame after it is logged).
 */
function answeredResize(log: SizeLog, cols: number, rows: number, from = -1): boolean {
  const sizes = log.filter((e) => e.size)
  const now = sizes.at(-1)?.size
  if (!now || now[0] !== cols || now[1] !== rows) return false
  let last = log.length - 1
  while (last >= 0 && !log[last]!.changed) last--
  const syncs = log.slice(last + 1).filter((e) => e.sync)
  if (syncs.at(-1)?.sync === 'begin') return false
  if (last < 0) return from < 0
  if (last < from) return false
  const end = syncs.findIndex((e, i) => e.sync === 'end' && syncs.slice(0, i).some((b) => b.sync === 'begin'))
  if (end < 0) return false
  const grid = syncs.at(-1)!.grid!
  return grid[0] === cols && grid[1] === rows
}

/**
 * Takes a step that changes the session page's terminal pane (the window's size), and waits, each read made by termState:
 * - before the step: the pane at rest, the session holding the page's grid (columns and rows), and the terminal's log answering the
 *   last change of size (answeredResize);
 * - after it: the pane at rest, a fit pass counted since the read before the step, the grid wider or narrower than before (`wider`),
 *   and the session holding it;
 * - then: the pane at rest, the session holding the page's grid, and the log answering a change of size logged after the read before
 *   the step.
 * With this stub at its question nothing comes after a good last read: the program writes only in answer to a resize or a key (the
 * case sends no key before), the last resize is answered, and the pane at rest shows no fit pending for a change of the pane's size.
 * Not covered: output the program wrote before the step's resize that the server sent after it (it is read as the answer); the
 * view's own fit again a frame later (when the screen overflows its pane), if it lands after the last read; a lost connection (a
 * new transport starts a new log).
 */
async function refitAndRedrawn(page: Page, id: string, wider: boolean, step: () => Promise<void>): Promise<void> {
  const held = async () => {
    const s = await own.api.session(id)
    return { cols: s.cols ?? 0, rows: s.rows ?? 0 }
  }
  let before = await termState(page)
  await expect
    .poll(
      async () => {
        before = await termState(page)
        const s = await held()
        return before.rest && before.cols > 0 && s.cols === before.cols && s.rows === before.rows && answeredResize(before.log, s.cols, s.rows)
      },
      { timeout: STEP_MS, message: "the page sized the session to its grid, and its terminal holds the program's answer to the last resize" },
    )
    .toBe(true)
  await step()
  await expect
    .poll(
      async () => {
        const now = await termState(page)
        const s = await held()
        return now.rest && now.passes > before.passes && now.cols > 0 && (wider ? now.cols > before.cols : now.cols < before.cols) && s.cols === now.cols && s.rows === now.rows
      },
      { timeout: STEP_MS, message: `the page drew its grid again for the ${wider ? 'wider' : 'narrower'} pane (it drew ${before.cols} columns before) and sized the session to it` },
    )
    .toBe(true)
  await expect
    .poll(
      async () => {
        const now = await termState(page)
        const s = await held()
        return now.rest && s.cols === now.cols && s.rows === now.rows && answeredResize(now.log, s.cols, s.rows, before.log.length)
      },
      { timeout: LONG_MS, message: "the page's terminal parsed the question drawn again whole after the server's resize to the session's size" },
    )
    .toBe(true)
}

/**
 * Whether the session view's terminal shows its startup question whole: its first and last lines in the terminal's rows on screen,
 * and those rows inside the window.
 */
async function questionWhole(page: Page): Promise<boolean> {
  return page.evaluate(() => {
    type Term = { element?: HTMLElement; rows: number; buffer: { active: { viewportY: number; length: number; getLine(i: number): { translateToString(trim?: boolean): string } | undefined } } }
    const t = (window as unknown as { __terms: Term[] }).__terms.filter((x) => x.element?.isConnected && x.element.closest('[data-session-way]')).at(-1)
    if (!t?.element) return false
    const lines: string[] = []
    for (let i = 0; i < t.buffer.active.length; i++) lines.push(t.buffer.active.getLine(i)?.translateToString(true) ?? '')
    const first = lines.findIndex((l) => l.includes('Accessing workspace'))
    const last = lines.findIndex((l) => l.includes('Enter to confirm'))
    if (first < 0 || last < first) return false
    const top = t.buffer.active.viewportY
    if (first < top || last >= top + t.rows) return false
    const screen = t.element.querySelector('.xterm-screen')?.getBoundingClientRect()
    if (!screen || screen.height === 0) return false
    const row = screen.height / t.rows
    const firstTop = screen.top + (first - top) * row
    const lastBottom = screen.top + (last - top + 1) * row
    return firstTop >= 0 && lastBottom <= window.innerHeight + 0.5
  })
}

/** The task's row under the line: drawn there, before the terminal, its text cut to two lines with the whole text its title. */
async function rowUnderTheLine(page: Page, task: string) {
  const line = page.locator('[data-way-line]')
  const row = page.locator('[data-waiting-task]')
  await expect(row).toBeVisible()
  await expect(row.locator('[data-waiting-task-text]')).toHaveText(task)
  await expect(row.locator('[data-waiting-task-text]')).toHaveAttribute('title', task)
  const [l, r, t] = await Promise.all([line.boundingBox(), row.boundingBox(), page.locator('.terminal-host').first().boundingBox()])
  expect(r!.y).toBeGreaterThanOrEqual(l!.y + l!.height)
  expect(r!.y + r!.height).toBeLessThanOrEqual(t!.y)
  const cut = await row.locator('[data-waiting-task-text]').evaluate((el) => {
    const lh = parseFloat(getComputedStyle(el).lineHeight)
    return { lines: Math.round(el.clientHeight / lh), cut: el.scrollHeight > el.clientHeight + 1 }
  })
  expect(cut).toEqual({ lines: 2, cut: true })
  // Text alone: nothing in it takes the focus or a key.
  await expect(row.locator('a, button, input, textarea, select, [tabindex]')).toHaveCount(0)
  await expect(row).not.toHaveAttribute('tabindex', /./)
}

test("the task that waits is the person's own row under the line, the terminal's question whole at 1440 and 390; the chat's row once it opens", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  // The terminal's log of the session's sizes and the program's updates, in the order it parses them (refitAndRedrawn).
  await seeTerminals(page, true)
  // Some three lines of text at 1440 and six at 390: cut to two with a margin at either width, never a few words from the threshold.
  const task =
    'Rename the billing job to invoices, keep its schedule and its alerts, move its tests beside it, update every caller in the API and the worker, and say in the changelog what changed and why it was renamed. ' +
    'Then run the whole suite, fix what the rename broke, and open a pull request that names every place the old name is still spoken of.'
  try {
    await page.reload()
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    // From the session page's first paint until the chat's turn is done, at every frame and every change: the task drawn once, as
    // the chat's row while it starts, the row under the line, the chat's row again, then its entry.
    await page.evaluate((task) => {
      const w = window as unknown as { __taskDrawn: Array<{ n: number; path: string }> }
      w.__taskDrawn = []
      const look = () => {
        if (!document.querySelector('[data-session-agent]')) return
        const all = document.querySelectorAll('[data-waiting-task-text], [data-chat-pending-text], [data-chat-prompt-text]')
        w.__taskDrawn.push({ n: Array.from(all).filter((el) => el.textContent?.trim() === task).length, path: location.pathname })
      }
      new MutationObserver(look).observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true })
      const frame = () => {
        look()
        requestAnimationFrame(frame)
      }
      requestAnimationFrame(frame)
    }, task)
    // The session page's read of the catalog, which the switch's line waits for, held until the question shows: the task is drawn
    // under the terminal all the same, and its line comes with the catalog.
    let letCatalog = () => {}
    const catalogHeld = new Promise<void>((r) => (letCatalog = r))
    const { s, conv } = await launchAsChat(page, 'Claude Code (trust)', task, async () => {
      await page.route((u) => u.pathname === '/api/catalog', async (r) => {
        await catalogHeld
        await r.continue()
      })
    })
    budget(17 * STEP_MS + 9 * LONG_MS)
    const held = page.locator('[data-session-agent] [data-session-way]').first()
    await expect(held).toHaveAttribute('data-opening', 'shown', { timeout: LONG_MS })
    await expect(page.locator('[data-waiting-task-text]')).toHaveText(task)
    letCatalog()
    const view = await asksFirst(page)
    await expect.poll(() => questionWhole(page), { timeout: LONG_MS }).toBe(true)
    await rowUnderTheLine(page, task)
    // The row named as the chat's: the person's picture and name.
    await expect(page.locator('[data-waiting-task-name]')).toHaveText('Nate')
    // A phone: the row stays, and the question is still whole in view. The question asked first, by the session's record: a
    // narrowing made before the question is asked can end the opening, when an opening's look lands on the narrowed screen before
    // the program has drawn the question again (it takes a question drawn and not yet asked for gone), which is the server's.
    await expect.poll(async () => {
      const a = (await own.api.session(s.id)).attention
      return `${a?.state}/${a?.source}`
    }, { timeout: LONG_MS }).toBe('needs_input/trust')
    // The phone's measures come after what refitAndRedrawn waits for: the page's fit for the narrower pane, the session at its size,
    // and the terminal's parse of the question drawn again after the server's resize. First the panel the page shows for the asked
    // question, which can shorten the terminal: the read before the step then waits for the pane at rest.
    await expect(page.locator('[data-quick-reply]')).toBeVisible({ timeout: STEP_MS })
    await refitAndRedrawn(page, s.id, false, () => page.setViewportSize({ width: 390, height: 844 }))
    await expect.poll(() => questionWhole(page), { timeout: LONG_MS }).toBe(true)
    await rowUnderTheLine(page, task)
    // Back at 1440 the same way, and the keys after it: a key on a screen narrowed and not yet redrawn, or one that lands while a
    // redraw is under way, can be taken for a write. None of the case's own steps resizes the session after this.
    await refitAndRedrawn(page, s.id, true, () => page.setViewportSize({ width: 1440, height: 900 }))
    await expect.poll(() => questionWhole(page), { timeout: LONG_MS }).toBe(true)

    // Answered with the terminal's own keys: the row took none of them.
    await page.locator('.terminal-host .xterm-screen').first().click()
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('Enter')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const fresh = await chatConv(s.id, conv)
    await turnDone(page, 'stub chat: ')
    // Sent once (the stub keeps a line's first 200 characters).
    expect(chatLines(fresh)).toEqual([`chat: ${task.slice(0, 200)}`])
    await expect(page.locator('[data-waiting-task]')).toHaveCount(0)
    // The launched session's page alone: the page may show another session first.
    const drawn = (await page.evaluate(() => (window as unknown as { __taskDrawn: Array<{ n: number; path: string }> }).__taskDrawn)).filter((x) => x.path === `/sessions/${s.id}`)
    expect(drawn.length).toBeGreaterThan(20)
    expect(drawn.filter((x) => x.n !== 1)).toEqual([])
  } finally {
    await page.context().close()
  }
})

test("a change of who the window is keeps nothing: the token changed while a task waits, its row is gone, the line no longer this window's", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Rename the billing job, the first person\'s task.'
  try {
    const { s } = await launchAsChat(page, 'Claude Code (trust)', task)
    await asksFirst(page)
    budget(12 * STEP_MS + 3 * LONG_MS)
    await expect(page.locator('[data-waiting-task-text]')).toHaveText(task)
    // Another token, from your menu: the server refuses it, and the page to connect stands in for the app.
    await page.locator('#dashboard-sidebar-main [data-slot="header"] [data-header-account]').click()
    await page.getByRole('menuitem', { name: /Workbench token/ }).click()
    const dialog = page.getByRole('dialog', { name: 'Workbench token' })
    await dialog.getByPlaceholder('paste the workbench token').fill('not-the-workbench-token')
    await dialog.getByRole('button', { name: 'Save' }).click()
    const ask = tokenAsk(page)
    await expect(ask).toBeVisible({ timeout: LONG_MS })
    // Another person connects in this window, with the server's token.
    await ask.getByPlaceholder('paste the workbench token').fill(own.started.token)
    await ask.getByRole('button', { name: 'Connect' }).click()
    await expect(ask).toHaveCount(0, { timeout: LONG_MS })
    await expect(page.locator('#dashboard-sidebar-main')).toBeVisible({ timeout: LONG_MS })
    // The session still runs, its terminal still at its question; the task the person before wrote is no longer this window's.
    expect((await own.api.session(s.id)).status).toBe('running')
    await expect(page).toHaveURL(new RegExp(`/sessions/${s.id}$`))
    await expect(page.locator('[data-way-line]')).toBeVisible({ timeout: LONG_MS })
    await expect(page.locator('[data-waiting-task]')).toHaveCount(0)
  } finally {
    await page.context().close()
  }
})

test("a change of who the window is while the folder's check is under way sends nothing: no launch, no task", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const task = 'Rename the billing job, sent by nobody.'
  try {
    // A folder this server launches in: a session's own.
    const { s } = await launchAsChat(page, 'Claude Code (open)')
    budget(12 * STEP_MS + 3 * LONG_MS)
    let creates = 0
    page.on('request', (r) => {
      if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/sessions') creates++
    })
    // The folder's check at the press held until the window's credentials have changed.
    let hold = false
    let asked = () => {}
    const checkAsked = new Promise<void>((r) => (asked = r))
    let letCheck = () => {}
    const checkHeld = new Promise<void>((r) => (letCheck = r))
    await page.route((u) => u.pathname === '/api/roots/check', async (r) => {
      if (hold) {
        asked()
        await checkHeld
      }
      await r.continue()
    })
    const dialog = await openLaunchDialog(page)
    const launch = dialog.getByRole('button', { name: 'Launch', exact: true })
    await expect(launch).toBeVisible()
    await dialog.getByRole('radio', { name: /Claude Code \(open\)$/ }).click()
    await dialog.locator('[data-launch-run-as] [data-run-as-side="protocol"]').click()
    await dialog.locator('[data-launch-message] textarea').fill(task)
    const folder = dialog.locator('[data-dir-input] input[role="combobox"]')
    await folder.fill(s.cwd ?? '')
    await folder.press('Tab')
    await expect(page.getByRole('listbox')).toHaveCount(0)
    hold = true
    await launch.click()
    await checkAsked
    // The seam: the workbench token's store counts a change, as a token set, changed or forgotten does.
    await page.evaluate(() => {
      const nuxt = (document.querySelector('#__nuxt') as unknown as { __vue_app__: { config: { globalProperties: { $nuxt: Record<string, { changes: { value: number } }> } } } }).__vue_app__.config.globalProperties.$nuxt
      nuxt._conductorWorkbenchToken!.changes.value++
    })
    letCheck()
    // The dialog takes input again, still open, and nothing was sent.
    await expect(dialog.locator('[data-launch-message] textarea')).toBeEditable({ timeout: LONG_MS })
    await expect(launch).toBeEnabled()
    await expect(page).toHaveURL(new RegExp(`/sessions/${s.id}$`))
    expect(creates).toBe(0)
  } finally {
    await page.context().close()
  }
})
