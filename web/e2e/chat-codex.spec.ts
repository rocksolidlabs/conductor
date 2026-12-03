import { dayPage, expect, test, type Session } from './fixtures'
import { budget, firstTurn, joined, LONG_MS, openSession, readStub, say, STEP_MS, turnWith } from './chat-fixtures'
import { ownServer, type OwnServer } from './own-server'

// A Codex session as a chat (docs/plans/chat-or-terminal.md, row 10), on a server of the spec's own: a copy of the Codex stub with its
// chat declared (codex-proto: web/e2e/stub-agent.sh in its terminal, the protocol stub's Codex mode, web/e2e/stub-protocol-codex.mjs,
// as its chat's child, run by this suite's node, one transcript under the server's $HOME/.stub-sessions by thread), which no other
// spec's server offers. Codex moves between ways since its declaration, made on the by-hand observation of a thread handed from its
// terminal to its app server and back: codexMoves (internal/agentproto/codex.go) and CODEX_MOVES with it are true, the chat's walks
// run, and the walk of a Codex session kept in its terminal is skipped. Each step raises the test's timeout by its own waits' caps
// (budget).
const CODEX_MOVES = true

test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('chat-codex', {
    // One program as its command, as a person's install has it: a chat takes no word of its own in a command.
    agents: [{ id: 'codex-proto', from: 'codex', env: { STUB_CODEX_VERSION: '0.172.0', STUB_NODE: process.execPath }, protocol: { name: 'codex-app-server' }, oneWord: true }],
  })
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

/** A Codex session of the stub's: Codex names its thread by its hooks, after its first turn. */
async function launch(name: string): Promise<Session> {
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'codex-proto', name })
  sessions.push(s.id)
  return s
}

/** The thread the session's terminal reported (its first turn's). */
async function threadOf(id: string): Promise<string> {
  const thread = (await own.api.session(id)).agentSession?.id ?? ''
  expect(thread).not.toBe('')
  return thread
}

test('a Codex session stays in its terminal until its move between ways is observed', async ({ browser }) => {
  test.skip(CODEX_MOVES, 'Codex moves: its chat is walked below')
  const s = await launch('e2e codex stays')
  const page = await dayPage(browser, { server: own.started })
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    budget(2 * STEP_MS)
    const r = await own.api.call<{ error?: { code: string; message: string } }>('POST', `/api/sessions/${s.id}/way`, { to: 'protocol' })
    expect(r.status).toBe(409)
    expect(r.body.error).toEqual({ code: 'move_refused', message: 'This agent cannot move its conversation yet.' })
    await expect(view).toHaveAttribute('data-session-way', 'terminal')
    expect((await own.api.session(s.id)).way ?? 'terminal').toBe('terminal')
  } finally {
    await page.context().close()
  }
})

test('a Codex session runs as a chat: its box says what a / may do, a message is answered once, an approval is the operator\'s, Stop ends a held turn', async ({ browser }) => {
  test.fixme(!CODEX_MOVES, "Codex's move between ways waits for its by-hand observation (row 10)")
  const s = await launch('e2e codex chat')
  const page = await dayPage(browser, { server: own.started })
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    const thread = await threadOf(s.id)
    budget(STEP_MS + LONG_MS)
    await page.locator('[data-way-side="protocol"]').click()
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const chat = page.locator('[data-chat-view]')

    // Codex claims no as-written mark: while a message that starts with / is typed, the box says it may run as the agent's commands.
    const box = chat.locator('[data-chat-box] textarea').first()
    await expect(box).toBeVisible({ timeout: LONG_MS })
    await box.fill('/')
    await expect(chat.locator('[data-chat-help="commands"]')).toBeVisible()
    await expect(chat.locator('[data-chat-help="verbatim"]')).toHaveCount(0)
    await box.fill('')

    // A message: answered in the app server's words, delivered once.
    await say(page, 'hello codex')
    budget(2 * LONG_MS)
    await expect(turnWith(page, 'stub chat: hello codex')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    expect(readStub(own, thread, 'txt').split('\n').filter((l) => l === 'chat: hello codex')).toHaveLength(1)

    // A control link's viewer is told before it types that only the operator can message this chat: no box and no Send, the
    // sentence in their place, the transcript as it is. The operator's own window keeps its box.
    budget(2 * LONG_MS)
    const { ctx, g } = await joined(browser, own, s.id, 'control')
    try {
      const guest = g.locator('[data-chat-view]')
      await expect(guest.locator('[data-chat-no-message]')).toHaveText('Only the person who runs this server, signed in to it directly, can message a Codex chat.', { timeout: LONG_MS })
      await expect(guest.locator('[data-chat-box] textarea')).toHaveCount(0)
      await expect(guest.locator('[data-chat-send]')).toHaveCount(0)
      await expect(turnWith(g, 'stub chat: hello codex')).toBeVisible()
      // The people's chat beside it offers nothing for the agent either: its line could not reach the chat.
      await expect(g.locator('[data-chat][data-chat-scope="session"] textarea').first()).toBeVisible()
      await expect(g.locator('[data-chat-to-agent]')).toHaveCount(0)
    } finally {
      await ctx.close()
    }
    await expect(box).toBeVisible()

    // An approval: the session's question, in plain words with Codex's tool; Allow once reaches the app server as accept.
    await say(page, 'ask command')
    budget(6 * STEP_MS + 3 * LONG_MS)
    const q = chat.locator('[data-permission-question][data-permission-state="open"]')
    await expect(q).toBeVisible({ timeout: LONG_MS })
    await expect(q.locator('[data-permission-words]')).toHaveText('Run a command?')
    await expect(q.locator('[data-permission-tool]')).toHaveText('commandExecution')
    // Every command the program asks about carries its reason: a row of the card, as the command and its folder are.
    await expect(q.locator('[data-permission-whole]')).toContainText('Ada asked for this, and the sandbox keeps the project read-only.')
    // Its refusal is the program's cancel, which stops the turn, and carries no message: the button says so, and no field is drawn.
    await expect(q.locator('[data-permission-deny]')).toHaveText('Deny and stop turn')
    await expect(q.locator('[data-permission-message]')).toHaveCount(0)
    await q.locator('[data-permission-allow]').click()
    await expect.poll(() => readStub(own, thread, 'allowed'), { timeout: LONG_MS }).not.toBe('')
    await expect(chat.locator('[data-permission-question]').first()).toHaveAttribute('data-permission-state', 'allowed', { timeout: LONG_MS })
    await expect(turnWith(page, 'stub chat: ask command')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })

    // A turn held at the stub's gate: Stop ends it, interrupted (turn/interrupt).
    await say(page, 'hold here')
    budget(3 * STEP_MS + 2 * LONG_MS)
    await expect.poll(() => readStub(own, thread, 'held'), { timeout: LONG_MS }).toContain('held')
    await expect(chat).toHaveAttribute('data-turn-running', 'true', { timeout: LONG_MS })
    await chat.locator('[data-chat-stop]').click()
    await expect(turnWith(page, 'hold here')).toHaveAttribute('data-turn-outcome', 'interrupted', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test("a Codex chat's request a tool server passes on is the operator's to allow or refuse, and a file change can be allowed for the chat", async ({ browser }) => {
  test.fixme(!CODEX_MOVES, "Codex's move between ways waits for its by-hand observation (row 10)")
  const s = await launch('e2e codex server request')
  const page = await dayPage(browser, { server: own.started })
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    const thread = await threadOf(s.id)
    budget(STEP_MS + LONG_MS)
    await page.locator('[data-way-side="protocol"]').click()
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const chat = page.locator('[data-chat-view]')
    const open = chat.locator('[data-permission-question][data-permission-state="open"]')

    // A tool server's request: who the program registered, its claims under "It says:", Allow and Deny, no message to the agent.
    for (const [choice, file, line] of [['allow', 'allowed', ' accept'], ['deny', 'denied', ' cancel user']] as const) {
      await say(page, 'ask server')
      budget(4 * STEP_MS + 3 * LONG_MS)
      await expect(open).toBeVisible({ timeout: LONG_MS })
      await expect(open.locator('[data-permission-server]')).toHaveText('Tool server stub-tools asks')
      await expect(open.locator('[data-permission-claims]')).toHaveText('It says:')
      await expect(open.locator('[data-permission-whole]')).toContainText('lookup')
      // The arguments, an object, drawn member by member in a box of their own.
      await expect(open.locator('[data-permission-whole] [data-permission-object] [data-permission-text]')).toHaveText('kelp')
      await expect(open.locator('[data-permission-message]')).toHaveCount(0)
      await expect(open.locator('[data-permission-allow-session]')).toHaveCount(0)
      await open.locator(choice === 'allow' ? '[data-permission-allow]' : '[data-permission-deny]').click()
      await expect.poll(() => readStub(own, thread, file).trim().endsWith(line), { timeout: LONG_MS }).toBe(true)
      const closed = chat.locator('[data-permission-question]').last()
      await expect(closed.locator('[data-permission-end]')).toHaveText(choice === 'allow' ? /^Allowed by / : /^Denied by /, { timeout: LONG_MS })
    }

    // Answered, then the page loaded again: the request's own "It says:" opens what was shown, read from the kept input.
    budget(3 * STEP_MS + 2 * LONG_MS)
    await page.reload()
    const answered = chat.locator('[data-permission-question][data-permission-state="allowed"]').first()
    await expect(answered).toBeVisible({ timeout: LONG_MS })
    await expect(answered.locator('[data-permission-whole]')).toHaveCount(0)
    await expect(answered.locator('[data-permission-claims]')).toHaveCount(0)
    await answered.locator('[data-permission-claims-opens]').click()
    await expect(answered.locator('[data-permission-claims]')).toHaveText('It says:')
    await expect(answered.locator('[data-permission-whole]')).toContainText('lookup', { timeout: LONG_MS })
    await expect(answered.locator('[data-permission-whole]')).toContainText('kelp')

    // A file change: Allow for this chat, held to Allow once's checks, reaches the program as acceptForSession.
    await say(page, 'ask edit')
    budget(3 * STEP_MS + 2 * LONG_MS)
    await expect(open).toBeVisible({ timeout: LONG_MS })
    await expect(open.locator('[data-permission-session-grant]')).toBeVisible()
    // The change drawn file by file: its place, its path, its kind and its diff each in a block of its own.
    if (await open.locator('[data-permission-line-opens]').count()) await open.locator('[data-permission-line-opens]').click()
    await expect(open.locator('[data-permission-item]')).toHaveCount(1)
    await expect(open.locator('[data-permission-place]')).toHaveText('1 of 1')
    await expect(open.locator('[data-permission-item] [data-permission-text="text"]').filter({ hasText: /notes\.txt$/ })).toHaveCount(1)
    // Allow once and Deny where they stand on every card; the third answer on a row of its own after them; no message field.
    await expect(open.locator('[data-permission-buttons] button')).toHaveText(['Allow once', 'Deny'])
    await expect(open.locator('[data-permission-session-row] [data-permission-allow-session]')).toHaveText('Allow for this chat')
    await expect(open.locator('[data-permission-message]')).toHaveCount(0)
    // Read from its first row to its end, as a person does where the chat was not at its end as the card came (the answered card
    // above was opened): then Allow for this chat is offered.
    await open.locator('[data-permission-input-start]').scrollIntoViewIfNeeded()
    await open.locator('[data-permission-input-end]').scrollIntoViewIfNeeded()
    await expect(open.locator('[data-permission-allow-session]')).toBeEnabled({ timeout: STEP_MS })
    await open.locator('[data-permission-allow-session]').click()
    await expect.poll(() => readStub(own, thread, 'allowed').trim().endsWith(' acceptForSession'), { timeout: LONG_MS }).toBe(true)
    await expect(chat.locator('[data-permission-question]').last()).toHaveAttribute('data-permission-state', 'allowedSession', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test("a tool server's request whose printable tool is 101 bytes long is taken, drawn and allowed, and a replay that holds it is taken", async ({ browser }) => {
  test.fixme(!CODEX_MOVES, "Codex's move between ways waits for its by-hand observation (row 10)")
  const s = await launch('e2e codex wide tool')
  const page = await dayPage(browser, { server: own.started })
  const tool = `lookup_${'w'.repeat(94)}`
  expect(new TextEncoder().encode(tool).length).toBe(101)
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    const thread = await threadOf(s.id)
    budget(6 * STEP_MS + 5 * LONG_MS)
    await page.locator('[data-way-side="protocol"]').click()
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const chat = page.locator('[data-chat-view]')
    await say(page, 'ask server wide')
    const open = chat.locator('[data-permission-question][data-permission-state="open"]')
    await expect(open.locator('[data-permission-whole]')).toContainText(tool, { timeout: LONG_MS })
    await open.locator('[data-permission-allow]').click()
    await expect.poll(() => readStub(own, thread, 'allowed').trim().endsWith(' accept'), { timeout: LONG_MS }).toBe(true)
    const done = chat.locator('[data-permission-question]').last()
    await expect(done.locator('[data-permission-end]')).toHaveText(/^Allowed by /, { timeout: LONG_MS })
    // Loaded again: the replay holds it, and its head opens what was shown.
    await page.reload()
    const replayed = chat.locator('[data-permission-question][data-permission-state="allowed"]').last()
    await expect(replayed).toBeVisible({ timeout: LONG_MS })
    await replayed.locator('[data-permission-claims-opens]').click()
    await expect(replayed.locator('[data-permission-whole]')).toContainText(tool, { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})
