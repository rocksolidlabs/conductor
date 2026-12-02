import type { Page } from '@playwright/test'
import { dayPage, expect, test, type Session } from './fixtures'
import { budget, firstTurn, LONG_MS, openSession, STEP_MS, typeLine } from './chat-fixtures'
import { ownServer, type OwnServer } from './own-server'

// A Codex terminal moves to its chat only while its window title names the conversation the session keeps (docs/plans/chat-or-terminal.md,
// row 10), on a server of the spec's own: the Codex stub at 0.172.0 with its chat declared, launched asking for the shown thread's id in its
// title (web/e2e/stub-agent.sh). A line `stub clear` begins another conversation in the terminal, `stub title` writes another program's
// title and `stub back` shows the session's own again. A press of Chat is refused in the gate's words while the title names another
// conversation or none, nothing stopped, and the words go once the title names its own again, nothing pressed; back on its own, with no
// turn shown, the press is noted to wait for the agent's next reply, and made at that reply's end. Each refusal is drawn at a wide short window, at 1440
// and at a phone's width.

test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('chat-codex-gate', {
    agents: [{ id: 'codex-proto', from: 'codex', env: { STUB_CODEX_VERSION: '0.172.0', STUB_NODE: process.execPath }, protocol: { name: 'codex-app-server' }, oneWord: true }],
  })
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const OTHER = 'Chat is off while this terminal is on another conversation.'
const NONE = 'Conductor cannot tell which conversation this terminal is on, so it stays in its terminal.'
const AFTER_NEXT_REPLY = "Moves to Chat after the agent's next reply."
const SIZES = [
  { name: '2000', width: 2000, height: 810 },
  { name: '1440', width: 1440, height: 900 },
  { name: '390', width: 390, height: 844 },
]

/**
 * Every window title the page has been sent in the terminal's output, from its first socket on. The session reads a chunk's titles before
 * any window has it: a title the page was sent is one the session has read. Answers the place of the last frame that wrote `title`, -1
 * for none.
 */
function titlesSent(page: Page): (title: string) => number {
  const sent: string[] = []
  page.on('websocket', (ws) =>
    ws.on('framereceived', (f) => {
      sent.push(typeof f.payload === 'string' ? f.payload : Buffer.from(f.payload).toString('utf8'))
    }),
  )
  return (title) => {
    for (let i = sent.length - 1; i >= 0; i--) if (sent[i]!.includes(`\x1b]0;${title}\x07`)) return i
    return -1
  }
}

/** Presses Chat at the wide window, expects the refusal's words as the switch's line, and draws them at each size. */
async function refusedAtEverySize(page: Page, id: string, words: string, state: string): Promise<void> {
  budget(2 * STEP_MS + SIZES.length * 2 * STEP_MS)
  await page.setViewportSize({ width: 2000, height: 810 })
  await page.locator('[data-way-side="protocol"]').click()
  await expect(page.locator('[data-way-line]').first()).toHaveText(words, { timeout: STEP_MS })
  expect((await own.api.session(id)).way ?? 'terminal').toBe('terminal')
  for (const size of SIZES) {
    await page.setViewportSize({ width: size.width, height: size.height })
    await expect(page.locator('[data-way-line]').first()).toHaveText(words, { timeout: STEP_MS })
    await page.screenshot({ path: test.info().outputPath(`r7-${state}-${size.name}.png`) })
  }
}

test('a Codex terminal on another conversation, or on none its title names, stays in its terminal and says why; back on its own it moves', async ({ browser }) => {
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'codex-proto', name: 'e2e codex gate' })
  sessions.push(s.id)
  expect((await own.api.session(s.id)).command).toEqual(expect.arrayContaining(['-c', 'tui.terminal_title=["activity","run-state","thread-id"]']))
  const page = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
  const sent = titlesSent(page)
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    const thread = (await own.api.session(s.id)).agentSession?.id ?? ''
    expect(thread).toMatch(/^[0-9a-f-]{36}$/)
    const other = `ffffffff-${thread.slice(9)}`

    // Another conversation begun in the terminal (the stub's /clear): a press is refused in the gate's words, nothing stopped.
    budget(2 * STEP_MS)
    await typeLine(page, 'stub clear')
    await expect.poll(() => sent(`Ready | ${other.slice(0, 29)}...`), { timeout: STEP_MS }).toBeGreaterThanOrEqual(0)
    await refusedAtEverySize(page, s.id, OTHER, 'other')

    // Another program's title: the session cannot tell which conversation is on screen.
    budget(2 * STEP_MS)
    await typeLine(page, 'stub title notes.txt - vim')
    await expect.poll(() => sent('notes.txt - vim'), { timeout: STEP_MS }).toBeGreaterThanOrEqual(0)
    await refusedAtEverySize(page, s.id, NONE, 'none')

    // The session's own conversation shown again: the gate's words go with nothing pressed. No turn shows (the line's Enter took the
    // last turn's done away, and nothing reported a turn since), so the press is noted to wait for the agent's next reply, and the
    // move is made at that reply's end, on that conversation.
    budget(5 * STEP_MS + 2 * LONG_MS)
    await page.setViewportSize({ width: 2000, height: 810 })
    await typeLine(page, 'stub back')
    await expect.poll(() => sent(`Ready | ${thread.slice(0, 29)}...`) > sent('notes.txt - vim'), { timeout: STEP_MS }).toBe(true)
    await expect(page.locator('[data-way-line]')).toHaveCount(0, { timeout: STEP_MS })
    await page.locator('[data-way-side="protocol"]').click()
    await expect(page.locator('[data-way-line]').first()).toHaveText(AFTER_NEXT_REPLY, { timeout: STEP_MS })
    await page.screenshot({ path: test.info().outputPath('r7-noted-2000.png') })
    await typeLine(page, 'back on its own')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    expect((await own.api.session(s.id)).agentSession?.id).toBe(thread)
    await page.screenshot({ path: test.info().outputPath('r7-moved-2000.png') })
  } finally {
    await page.context().close()
  }
})
