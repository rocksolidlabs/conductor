import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { readStub } from './chat-fixtures'
import { dayPage, expect, logged, member, task, test, type Run } from './fixtures'
import { ownServer, type OwnServer } from './own-server'
import { joined } from './chat-fixtures'

// A crew's members as chats (docs/plans/chat-or-terminal.md, row 9), on a server of the spec's own: copies of the Claude Code stub
// with its chat declared (web/e2e/stub-agent.sh in its terminal, web/e2e/stub-protocol.mjs as its chat's child, which, as a
// managed run's worker, commits its file and submits the task's result), the stub's prompt as their prompt's shape. Every member
// starts in its terminal and moves to its chat at its prompt; each attempt's way is in the run's log, and a task is finished by its
// result alone. A member whose stub draws the trust question first is held there, answered on its session page, then moved, its
// prompt arriving in the chat. Nothing runs a real agent.
test.describe.configure({ mode: 'serial' })

/** The stub's prompt at rest, as the server recognises it (launch-first-message.spec.ts's). */
const STUB_PROMPT = String.raw`(?m)^> ?[^\n]*\s*\z`
const CHAT = { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath, STUB_PROTOCOL_WORKER: '1' }

let own: OwnServer
const runs: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('crew-chat', {
    agents: [
      { id: 'claude-chat', from: 'claude', env: CHAT, protocol: { name: 'claude-stream-json' }, promptShape: STUB_PROMPT },
      // A version no chat runs on: a Chat crew's member of it is kept in its terminal at its launch.
      { id: 'claude-old', from: 'claude', env: { ...CHAT, STUB_CLAUDE_VERSION: '2.0.0' }, protocol: { name: 'claude-stream-json' }, promptShape: STUB_PROMPT },
      // One that submits no result, so that its run goes on and the other members' sessions with it.
      { id: 'claude-idle', from: 'claude', env: { ...CHAT, STUB_PROTOCOL_WORKER: '' }, protocol: { name: 'claude-stream-json' }, promptShape: STUB_PROMPT },
      {
        id: 'claude-trust',
        from: 'claude',
        env: { ...CHAT, STUB_TRUST_DIALOG: '1' },
        protocol: { name: 'claude-stream-json' },
        promptShape: STUB_PROMPT,
        // The stub draws its folder's trust question as Codex does; this copy knows it by its words, as the catalog knows Claude Code's.
        trustPrompt: String.raw`Trust\s*this\s*folder\?`,
        trustAnswers: [
          { label: 'Yes, trust this folder', input: '\r' },
          { label: 'No, quit', input: '\u001b[B\r' },
        ],
      },
    ],
  })
})

test.afterAll(async () => {
  for (const id of runs) await own.api.stopRun(id)
  await own.stop()
})

/** A managed crew run as a chat: one work task per member. */
async function chatCrew(name: string, members: Array<{ name: string; agentId: string; task: string }>, runAs: 'chat' | 'terminal' = 'chat'): Promise<string> {
  const way = runAs === 'chat' ? 'chat' : undefined
  const body = {
    name,
    goal: 'ship it',
    cwd: own.repo,
    where: 'server',
    isolation: 'worktree',
    openAfterLaunch: false,
    way,
    members: members.map((m) => ({ name: m.name, agentId: m.agentId, prompt: '', start: { when: 'task' } })),
    tasks: members.map((m) => ({ id: m.task, member: m.name, kind: 'work', instructions: `Do ${m.task}.` })),
  }
  const made = await own.api.ok<{ crew: { id: string; way?: string } }>('POST', '/api/crews', body)
  expect(made.crew.way).toBe(way)
  return made.crew.id
}

/** The chat's arguments, as the stub's chat keeps them for its conversation. */
function chatArgv(conv: string): string[] {
  const path = join(own.home, '.stub-sessions', `${conv}.argv`)
  return existsSync(path) ? (JSON.parse(readFileSync(path, 'utf8')) as string[]) : []
}

/**
 * Raises the test's timeout by a step's own caps as the step is taken: the test's timeout bounds a hang, not its steps, and the config's
 * timeout stays above what is left (AGENTS.md, "A test's timeout bounds a hang"; palette-rows.spec.ts's budget).
 */
function budget(ms: number) {
  const info = test.info()
  info.setTimeout(info.timeout + ms)
}

/** What the stub's conversation holds: the chat's turns, "chat: <message>". */
function transcript(conv: string): string {
  const path = join(own.home, '.stub-sessions', `${conv}.txt`)
  return existsSync(path) ? readFileSync(path, 'utf8') : ''
}

test('a managed run of two chat members: each attempt runs as a chat, its task finished by its result alone', async () => {
  const api = own.api
  const crewId = await chatCrew('e2e chat crew', [
    { name: 'builder', agentId: 'claude-chat', task: 'build' },
    { name: 'writer', agentId: 'claude-chat', task: 'docs' },
  ])
  const run = await api.launchCrew(crewId)
  runs.push(run.id)
  let r: Run = run
  budget(90_000)
  await expect
    .poll(async () => {
      r = await api.run(run.id)
      return ['build', 'docs'].map((id) => task(r, id).state)
    }, { timeout: 90_000, message: 'both tasks finished by their results' })
    .toEqual(['succeeded', 'succeeded'])
  for (const [m, t] of [['builder', 'build'], ['writer', 'docs']] as const) {
    expect(logged(r, `${m} (task ${t}, attempt 1): runs as a chat.`), `${m}'s way in the run's log`).toBe(true)
    expect(task(r, t).result?.summary).toBe(`stub ${m} did ${t} as a chat, attempt 1`)
  }
  expect(logged(r, 'in its terminal')).toBe(false)
  // Each chat started a new conversation by the recipe's start, with no permission mode of Conductor's: the member is not yolo.
  const conv = (await api.session(member(r, 'builder').sessionId ?? '')).agentSession?.id ?? ''
  const argv = chatArgv(conv)
  expect(argv).toContain('--session-id')
  expect(argv[argv.indexOf('--session-id') + 1]).toBe(conv)
  expect(argv).not.toContain('--resume')
  expect(argv).not.toContain('--permission-mode')
  expect(argv).toContain('--strict-mcp-config')
})

test('a member whose stub asks the trust question first is held, answered on its session page, then moved, its prompt in the chat', async ({ browser }) => {
  const api = own.api
  const crewId = await chatCrew('e2e chat trust', [
    { name: 'solo', agentId: 'claude-trust', task: 'build' },
    { name: 'beside', agentId: 'claude-idle', task: 'docs' },
  ])
  const run = await api.launchCrew(crewId)
  runs.push(run.id)
  let r: Run = run
  budget(30_000)
  await expect
    .poll(async () => {
      r = await api.run(run.id)
      return member(r, 'solo').needsInput === true && logged(r, '; once answered, it moves to a chat at its prompt')
    }, { timeout: 30_000, message: 'held at the trust question, the run saying it moves once answered' })
    .toBe(true)
  const id = member(r, 'solo').sessionId ?? ''
  expect((await api.session(id)).way).toBeUndefined()
  // dayPage: its goto and its two waits at the config's expect bound (15 s each).
  budget(60_000)
  const page = await dayPage(browser, { server: own.started })
  try {
    budget(30_000)
    await page.goto(`/sessions/${encodeURIComponent(id)}`)
    const bar = page.locator('[data-quick-reply]')
    budget(30_000)
    await bar.getByRole('button', { name: 'Yes, trust this folder' }).click({ timeout: 30_000 })
    // Moved once its prompt shows, in place: the same session, now a chat, its prompt the chat's first message.
    budget(30_000)
    await expect.poll(async () => (await api.session(id)).way, { timeout: 30_000, message: 'the member moved to its chat' }).toBe('protocol')
    // On its page the switch draws both sides as on any agent's session: Chat selected, Terminal not to be taken, no line under it.
    budget(30_000)
    const header = page.locator('[data-way-switch]')
    await expect(header).toHaveAttribute('data-way', 'protocol')
    await expect(header.locator('[data-way-side="protocol"]')).toHaveAttribute('aria-pressed', 'true')
    await expect(header.locator('[data-way-side="terminal"]')).toBeDisabled()
    await expect(page.locator('[data-way-line]')).toHaveCount(0)
    const conv = (await api.session(id)).agentSession?.id ?? ''
    budget(30_000)
    await expect.poll(() => transcript(conv), { timeout: 30_000, message: 'its prompt in the chat' }).toContain('chat: Conductor task "build", attempt 1')
    budget(60_000)
    await expect
      .poll(async () => {
        r = await api.run(run.id)
        return task(r, 'build').state
      }, { timeout: 60_000, message: 'its task finished by its result' })
      .toBe('succeeded')
    expect(logged(r, 'solo (task build, attempt 1): runs as a chat.')).toBe(true)
    expect(logged(r, "typed solo's prompt")).toBe(false)
  } finally {
    await page.context().close()
  }
})

test("a member in its terminal: its page's switch draws both sides, Chat not to be taken, and no line under it", async ({ browser }) => {
  const api = own.api
  const crewId = await chatCrew('e2e terminal crew', [{ name: 'solo', agentId: 'claude-chat', task: 'build' }], 'terminal')
  const run = await api.launchCrew(crewId)
  runs.push(run.id)
  let id = ''
  budget(30_000)
  await expect
    .poll(async () => (id = member(await api.run(run.id), 'solo').sessionId ?? ''), { timeout: 30_000, message: "the member's session" })
    .not.toBe('')
  expect((await api.session(id)).way).toBeUndefined()
  budget(60_000)
  const page = await dayPage(browser, { server: own.started })
  try {
    budget(30_000)
    await page.goto(`/sessions/${encodeURIComponent(id)}`)
    budget(45_000)
    const header = page.locator('[data-way-switch]')
    await expect(header).toHaveAttribute('data-way', 'terminal')
    await expect(header.locator('[data-way-side="terminal"]')).toHaveAttribute('aria-pressed', 'true')
    await expect(header.locator('[data-way-side="protocol"]')).toBeDisabled()
    await expect(page.locator('[data-way-line]')).toHaveCount(0)
  } finally {
    await page.context().close()
  }
})

/**
 * A Chat crew's members on the run's page (#1171): `lead`'s prompt holds its turn at the stub's gate, `review`'s puts a Bash call to
 * Conductor's permission route, `core`'s turn ends. The message bar leaves `lead` out in its own words; `core` picked alone stays alone
 * when `lead`'s turn ends, and its line is said sent once its agent took it; `review`'s tile, on the operator's own page, draws its
 * request with no line saying they cannot answer (a link's page of it says so) and opens it to answer, in place; its
 * chat signs the crew's prompt `Conductor`; its switch's Terminal side is dimmed and says the crew's way, and a press sends nothing.
 */
test("a Chat crew's member kept in its terminal: its session carries its run's way, and its switch's Chat side says the member runs in its terminal", async ({ browser }) => {
  const api = own.api
  const crewId = await chatCrew('e2e chat crew, old agent', [{ name: 'solo', agentId: 'claude-old', task: 'build' }])
  const run = await api.launchCrew(crewId)
  runs.push(run.id)
  let r: Run = run
  budget(30_000)
  await expect
    .poll(async () => {
      r = await api.run(run.id)
      // The line is noted as the attempt is launched, before its session is the member's: wait for both.
      return logged(r, 'solo (task build, attempt 1): in its terminal: this version of Claude Code can only run in its terminal.') && !!member(r, 'solo').sessionId
    }, { timeout: 30_000, message: 'the member kept in its terminal, the run saying why, its session started' })
    .toBe(true)
  const id = member(r, 'solo').sessionId ?? ''
  const s = await api.session(id)
  expect(s.way).toBeUndefined()
  expect(s.crew?.way).toBe('chat')
  budget(60_000)
  const page = await dayPage(browser, { server: own.started })
  try {
    budget(30_000)
    await page.goto(`/sessions/${encodeURIComponent(id)}`)
    budget(4 * 15_000)
    const sw = page.locator('[data-way-switch]')
    await expect(sw).toHaveAttribute('data-way', 'terminal')
    const chat = sw.locator('[data-way-side="protocol"]')
    await expect(chat).toHaveAttribute('aria-disabled', 'true')
    await expect(page.locator('[data-way-line]')).toHaveCount(0)
    await chat.hover()
    await expect(page.getByRole('tooltip', { includeHidden: true })).toContainText('This member runs in its terminal.')
  } finally {
    await page.context().close()
  }
})

test("a Chat crew on its run's page: a member in a turn is left out of the bar, a member's permission request opens it, its prompt signed Conductor", async ({ browser }) => {
  const api = own.api
  const made = await api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
    name: 'e2e chat members',
    goal: '',
    cwd: own.repo,
    where: 'server',
    isolation: 'none',
    openAfterLaunch: false,
    way: 'chat',
    members: [
      { name: 'lead', agentId: 'claude-chat', prompt: 'hold the line', start: { when: 'immediately' } },
      { name: 'review', agentId: 'claude-chat', prompt: 'ask short', start: { when: 'immediately' } },
      { name: 'core', agentId: 'claude-chat', prompt: 'say hi', start: { when: 'immediately' } },
    ],
  })
  const run = await api.launchCrew(made.crew.id)
  runs.push(run.id)
  const ids: Record<string, string> = {}
  const convs: Record<string, string> = {}
  try {
    for (const name of ['lead', 'review', 'core']) {
      budget(60_000)
      await expect
        .poll(async () => {
          ids[name] = member(await api.run(run.id), name).sessionId ?? ''
          return ids[name] ? (await api.session(ids[name])).way : undefined
        }, { timeout: 60_000, message: `${name} runs as a chat` })
        .toBe('protocol')
      convs[name] = (await api.session(ids[name]!)).agentSession?.id ?? ''
    }
    // lead's turn waits at the gate; review asks to run a command.
    budget(60_000)
    await expect.poll(() => existsSync(join(own.home, '.stub-sessions', `${convs.lead}.held`)), { timeout: 30_000, message: "lead's turn is held" }).toBe(true)
    await expect.poll(async () => (await api.session(ids.lead!)).attention?.state, { timeout: 30_000, message: 'lead works' }).toBe('working')
    budget(30_000)
    await expect.poll(async () => (await api.session(ids.review!)).attention?.state, { timeout: 30_000, message: 'review asks' }).toBe('needs_input')
    await expect.poll(async () => (await api.session(ids.core!)).attention?.state, { timeout: 30_000, message: "core's turn ended" }).toBe('done')

    budget(60_000)
    const page = await dayPage(browser, { server: own.started, width: 2000, height: 810, path: `/runs/${encodeURIComponent(run.id)}`, ready: '[data-message-bar]' })
    try {
      const moves: string[] = []
      page.on('request', (r) => {
        if (r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/way')) moves.push(r.url())
      })
      // The bar: lead in a turn, left out in its own words; review answers first; nobody gets the line.
      budget(4 * 15_000)
      const bar = page.locator('[data-message-bar]')
      const lead = bar.locator('[data-message-chip="lead"]')
      await expect(lead).toHaveText('lead · in a turn')
      await expect(lead).toHaveAttribute('data-chip-state', 'in_turn')
      await expect(lead).toHaveAttribute('aria-disabled', 'true')
      await expect(bar.locator('[data-message-chip="review"]')).toHaveAttribute('data-chip-state', 'waiting')
      const send = bar.locator('[data-broadcast-send]')
      await expect(send).toHaveText('Send to 1')

      // core picked alone: lead's turn ending does not bring lead in, and the line goes to core alone, said sent once core's agent took it.
      budget(8 * 15_000)
      const core = bar.locator('[data-message-chip="core"]')
      await core.dblclick()
      await expect(core).toHaveAttribute('aria-pressed', 'true')
      await expect(bar.locator('[data-message-chip="all"]')).toHaveAttribute('aria-pressed', 'false')
      writeFileSync(join(own.home, '.stub-sessions', `${convs.lead}.go`), 'go\n')
      await expect(lead).toHaveAttribute('data-chip-state', 'off')
      await expect(lead).toHaveText('lead')
      await expect(send).toHaveText('Send to 1')
      const input = bar.locator('input[data-message-field]')
      await input.fill('core alone, please')
      const answered = page.waitForResponse((r) => r.url().endsWith('/broadcast') && r.request().method() === 'POST')
      await input.press('Enter')
      const res = await answered
      expect(res.request().postDataJSON()).toMatchObject({ members: ['core'] })
      expect(await res.json()).toEqual({ sent: ['core'], skipped: [] })
      await expect(input).toHaveAttribute('placeholder', 'Sent to core.')
      await expect.poll(() => transcript(convs.core!), { timeout: 15_000, message: 'core got the line' }).toContain('chat: core alone, please')
      expect(transcript(convs.lead!)).not.toContain('core alone, please')

      // review's tile: its request is answered in its chat; the press opens it in place, its card open.
      budget(5 * 15_000)
      const open = page.locator('[data-member="review"] [data-run-tile-answer="open"]')
      await expect(open).toHaveText('Open it to answer')
      // The operator's own tile draws the request's card with no line saying they cannot answer.
      const tileCard = page.locator('[data-member="review"] [data-chat-tile] [data-permission-question][data-permission-state="open"]')
      await expect(tileCard).toBeVisible()
      await expect(page.locator('[data-member="review"] [data-permission-operator-only]')).toHaveCount(0)
      await open.click()
      await expect.poll(() => new URL(page.url()).searchParams.get('session')).toBe(ids.review)
      const chat = page.locator('[data-chat-view]')
      await expect(chat.locator('[data-permission-question][data-permission-state="open"]')).toBeVisible()
      // The crew's prompt, which Conductor wrote, is signed Conductor.
      const first = chat.locator('[data-chat-prompt]').first()
      await expect(first.locator('[data-chat-prompt-text]')).toHaveText('ask short')
      await expect(first.locator('[data-chat-prompt-by] [data-chat-prompt-label]')).toHaveText('Conductor')
      await expect(first.locator('[data-chat-prompt-by] [data-chat-prompt-name]')).toHaveCount(0)

      // Its switch: Chat selected, Terminal dimmed with the crew's way, no line; a press says it for a moment and moves nothing.
      budget(5 * 15_000)
      const sw = page.locator('[data-way-switch]')
      await expect(sw).toHaveAttribute('data-way', 'protocol')
      const terminal = sw.locator('[data-way-side="terminal"]')
      await expect(sw.locator('[data-way-side="protocol"]')).toHaveAttribute('aria-pressed', 'true')
      await expect(terminal).toHaveAttribute('aria-disabled', 'true')
      await expect(page.locator('[data-way-line]')).toHaveCount(0)
      await terminal.hover()
      await expect(page.getByRole('tooltip', { includeHidden: true })).toContainText("This crew's members run as Chat.")
      await terminal.focus()
      await page.keyboard.press('Enter')
      await expect(page.locator('[data-way-line]')).toHaveText("This crew's members run as Chat.")
      await expect(sw).toHaveAttribute('data-way', 'protocol')
      expect(moves).toEqual([])

      // A link's page of the same session cannot answer anywhere, and says so.
      budget(4 * 15_000)
      const { ctx, g } = await joined(browser, own, ids.review!, 'view')
      try {
        const card = g.locator('[data-permission-question][data-permission-state="open"]')
        await expect(card).toBeVisible({ timeout: 30_000 })
        await expect(card.locator('[data-permission-operator-only]')).toHaveText('Only the person who runs this server can answer.')
        await expect(card.locator('[data-permission-allow]')).toHaveCount(0)
      } finally {
        await ctx.close()
      }
    } finally {
      await page.context().close()
    }
  } finally {
    // The held turn let go before the run is stopped.
    if (convs.lead) writeFileSync(join(own.home, '.stub-sessions', `${convs.lead}.go`), 'go\n')
  }
})

test("a skill the member's agent calls in a turn its crew's line started is asked of the operator by its name; the run's page opens the member to answer it", async ({ browser }) => {
  const api = own.api
  // A crew of one member started at once, its prompt the line whose turn calls the skill tool (the stub's "ask skill").
  const made = await api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
    name: 'e2e chat skill',
    goal: 'write the notes',
    cwd: own.repo,
    where: 'server',
    isolation: 'none',
    openAfterLaunch: false,
    way: 'chat',
    members: [{ name: 'solo', agentId: 'claude-chat', prompt: 'Plan the notes, then ask skill', start: { when: 'immediately' } }],
  })
  const run = await api.launchCrew(made.crew.id)
  runs.push(run.id)
  let id = ''
  budget(30_000)
  await expect
    .poll(async () => (id = member(await api.run(run.id), 'solo').sessionId ?? ''), { timeout: 30_000, message: "the member's session" })
    .not.toBe('')
  budget(30_000)
  await expect.poll(async () => (await api.session(id)).way, { timeout: 30_000, message: 'the member moved to its chat' }).toBe('protocol')
  const conv = (await api.session(id)).agentSession?.id ?? ''
  budget(60_000)
  const page = await dayPage(browser, { server: own.started, path: `/runs/${encodeURIComponent(run.id)}`, ready: '[data-message-bar]' })
  try {
    // The run's page: the member's tile asks, and its button opens the member's chat in place to answer.
    budget(30_000)
    const open = page.locator('[data-member="solo"] [data-run-tile-answer="open"]')
    await expect(open).toHaveText('Open it to answer', { timeout: 30_000 })
    await open.click()
    budget(15_000)
    await expect.poll(() => new URL(page.url()).searchParams.get('session')).toBe(id)
    // In the member's chat: the question by the skill's name, with what an Allow grants, Allow once and Deny alone.
    const q = page.locator('[data-chat-view] [data-permission-question][data-permission-state="open"]')
    budget(30_000)
    await expect(q).toBeVisible({ timeout: 30_000 })
    await expect(q.locator('[data-permission-words]')).toHaveText('Run a skill?')
    await expect(q.locator('[data-permission-tool]')).toHaveText('Skill')
    await expect(q.locator('[data-permission-whole]')).toContainText('hello')
    await expect(q.locator('[data-permission-skill-grant]')).toHaveText('A skill can run the tools its own file allows without asking again.')
    await expect(q.locator('[data-permission-buttons] button')).toHaveText(['Allow once', 'Deny'])
    await q.locator('[data-permission-allow]').click()
    budget(30_000)
    await expect.poll(() => readStub(own, conv, 'allowed'), { timeout: 30_000, message: 'the allow delivered to the agent' }).not.toBe('')
    expect(readStub(own, conv, 'denied')).toBe('')
  } finally {
    await page.context().close()
  }
})
