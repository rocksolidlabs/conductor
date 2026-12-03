import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import type { Page } from '@playwright/test'
import { dayPage, expect, test, type Session } from './fixtures'
import { budget, firstTurn, LONG_MS, openSession, STEP_MS, typeLine } from './chat-fixtures'
import { ownServer, type OwnServer } from './own-server'

// A Codex terminal's row follows the program's own word back to rest (docs/features.md), on a server of the spec's own: the Codex
// stub at 0.172.0 with its chat declared (web/e2e/stub-agent.sh). A line `stub esc` is a turn begun and interrupted, and `stub start`
// a conversation's start: each working until the spec writes its gate file, then idle, with no report of a turn's end. The row reads
// working, then at rest. A move to Chat pressed during the start is noted; once the start is over its line says the move waits for
// the agent's next reply, and the next turn's end makes it. The line is drawn at a wide short window, at 1440 and at a phone's width.

test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('codex-rest', {
    agents: [{ id: 'codex-proto', from: 'codex', env: { STUB_CODEX_VERSION: '0.172.0', STUB_NODE: process.execPath }, protocol: { name: 'codex-app-server' }, oneWord: true }],
  })
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const MOVES_TO_CHAT = 'Moves to Chat when this turn ends.'
const AFTER_NEXT_REPLY = "Moves to Chat after the agent's next reply."
const SIZES = [
  { name: '2000', width: 2000, height: 810 },
  { name: '1440', width: 1440, height: 900 },
  { name: '390', width: 390, height: 844 },
]

/** The session's row in the sidebar. */
function row(page: Page, id: string) {
  return page.locator(`[data-session-list="sidebar"] [data-sidebar-row="s:${id}"]`).first()
}

/** The session's attention as the server lists it: its state and its source. */
async function attention(id: string): Promise<string> {
  const a = (await own.api.session(id)).attention
  return `${a?.state ?? ''}/${a?.source ?? ''}`
}

/** Opens the gate the stub's `stub start` or `stub esc` waits at, for the conversation `conv`. */
function openGate(conv: string, which: 'start' | 'esc'): void {
  writeFileSync(join(own.home, '.stub-sessions', `${conv}.${which}`), 'go\n')
}

test("a Codex terminal's row is at rest once the program says so, and a move noted meanwhile waits for the next reply", async ({ browser }) => {
  const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: 'codex-proto', name: 'e2e codex rest' })
  sessions.push(s.id)
  const page = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
  try {
    await page.context().addInitScript(() => localStorage.setItem('conductor.displayName', 'Ada'))
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    const conv = (await own.api.session(s.id)).agentSession?.id ?? ''
    expect(conv).toMatch(/^[0-9a-f-]{36}$/)

    // A turn begun and interrupted: working, then at rest at the program's idle, no report of its end.
    budget(4 * STEP_MS)
    await typeLine(page, 'stub esc')
    await expect.poll(() => attention(s.id), { timeout: STEP_MS }).toBe('working/status')
    await expect(row(page, s.id)).toHaveAttribute('data-row-state', 'working', { timeout: STEP_MS })
    openGate(conv, 'esc')
    await expect.poll(() => attention(s.id), { timeout: STEP_MS }).toBe('/status')
    await expect(row(page, s.id)).toHaveAttribute('data-row-state', 'running', { timeout: STEP_MS })

    // A conversation's start: Chat pressed while it runs is noted with the turn's sentence.
    budget(5 * STEP_MS)
    await typeLine(page, 'stub start')
    await expect.poll(() => attention(s.id), { timeout: STEP_MS }).toBe('working/status')
    await expect(row(page, s.id)).toHaveAttribute('data-row-state', 'working', { timeout: STEP_MS })
    await page.locator('[data-way-side="protocol"]').click()
    await expect(page.locator('[data-way-line]').first()).toHaveText(MOVES_TO_CHAT, { timeout: STEP_MS })

    // The start over: the row at rest, the move still noted, its line the next reply's; nothing moved.
    openGate(conv, 'start')
    await expect.poll(() => attention(s.id), { timeout: STEP_MS }).toBe('/status')
    await expect(row(page, s.id)).toHaveAttribute('data-row-state', 'running', { timeout: STEP_MS })
    await expect(page.locator('[data-way-line]').first()).toHaveText(AFTER_NEXT_REPLY, { timeout: STEP_MS })
    await expect(page.locator('[data-way-switch]').first()).toHaveAttribute('data-noted', 'protocol')
    expect((await own.api.session(s.id)).way ?? 'terminal').toBe('terminal')
    budget(SIZES.length * 2 * STEP_MS)
    for (const size of SIZES) {
      await page.setViewportSize({ width: size.width, height: size.height })
      await expect(page.locator('[data-way-line]').first()).toHaveText(AFTER_NEXT_REPLY, { timeout: STEP_MS })
      await page.screenshot({ path: test.info().outputPath(`r9-next-reply-${size.name}.png`) })
    }

    // The agent's next reply ends: the move is made.
    budget(2 * STEP_MS + LONG_MS)
    await page.setViewportSize({ width: 2000, height: 810 })
    await typeLine(page, 'the next turn')
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    expect((await own.api.session(s.id)).agentSession?.id).toBe(conv)
  } finally {
    await page.context().close()
  }
})
