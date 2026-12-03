import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { dayPage, expect, test, type Session } from './fixtures'
import { budget, firstTurn, LONG_MS, openSession, STEP_MS } from './chat-fixtures'
import { ownServer, type OwnServer } from './own-server'

// A move the session makes itself is shown as a pressed one is (docs/plans/chat-or-terminal.md, design 9): a launch as a chat
// starts in its terminal and moves at its first turn's end, and every window is told the move is under way as it begins. The
// chat's start is held at the stub's gate ($HOME/.stub-sessions/initialize.hold), after the terminal's process has ended: the
// switch's line says the session is moving to Chat, no badge stands over the pane, and the window sends the session no size, at a wide
// short window, at 1440 and at a phone's width. A server of the spec's own offers both stubs with their chats declared.

test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('own-move', {
    agents: [
      { id: 'claude-proto', from: 'claude', env: { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath }, protocol: { name: 'claude-stream-json' } },
      { id: 'codex-proto', from: 'codex', env: { STUB_CODEX_VERSION: '0.172.0', STUB_NODE: process.execPath }, protocol: { name: 'codex-app-server' }, oneWord: true },
    ],
  })
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const MOVING = 'Moving to Chat…'
const SIZES = [
  { name: '2000', width: 2000, height: 810 },
  { name: '1440', width: 1440, height: 900 },
  { name: '390', width: 390, height: 844 },
]

for (const agent of ['codex-proto', 'claude-proto']) {
  test(`${agent}: a launch as a chat moves at its first turn's end, told to the window as a pressed move is`, async ({ browser }) => {
    const s = await own.api.ok<Session>('POST', '/api/sessions', { agentId: agent, name: `e2e own move ${agent}`, way: 'protocol' })
    sessions.push(s.id)
    const page = await dayPage(browser, { server: own.started, width: 2000, height: 810 })
    const hold = join(own.home, '.stub-sessions', 'initialize.hold')
    // Every refusal the session sends this window: a size or keys sent to a session that is no longer a terminal.
    const refused: string[] = []
    page.on('websocket', (ws) =>
      ws.on('framereceived', (f) => {
        const text = typeof f.payload === 'string' ? f.payload : Buffer.from(f.payload).toString('latin1')
        if (text.includes('"t":"error"') && (text.includes('"code":"not_terminal"') || text.includes('"code":"moving"'))) refused.push(text)
      }),
    )
    // The pictures name the person Ada, whoever runs the suite.
    await page.context().addInitScript(() => localStorage.setItem('conductor.displayName', 'Ada'))
    try {
      const view = await openSession(page, s.id)
      mkdirSync(join(own.home, '.stub-sessions'), { recursive: true })
      writeFileSync(hold, '')
      // The first turn's end makes the noted move; its chat's start waits at the gate, the session already in its chat's way.
      await firstTurn(page, own.api, s.id)
      budget(2 * LONG_MS + SIZES.length * 3 * STEP_MS)
      await expect.poll(async () => (await own.api.session(s.id)).way ?? 'terminal', { timeout: LONG_MS }).toBe('protocol')
      const host = page.locator('.terminal-host').first()
      for (const size of SIZES) {
        const resizes = await host.getAttribute('data-fit-resizes')
        if (page.viewportSize()?.width !== size.width) {
          // The pane is fitted again at the new size; the session is sent none of it.
          const passes = Number(await host.getAttribute('data-fit-passes'))
          await page.setViewportSize({ width: size.width, height: size.height })
          await expect.poll(async () => Number(await host.getAttribute('data-fit-passes')), { timeout: STEP_MS }).toBeGreaterThan(passes)
        }
        // The switch's line says where the session is moving, at every width: nothing was refused.
        await expect(page.locator('[data-way-line]')).toHaveText(MOVING, { timeout: STEP_MS })
        await expect(page.locator('[data-terminal-notice]')).toHaveCount(0)
        expect(await host.getAttribute('data-fit-resizes')).toBe(resizes)
        await page.screenshot({ path: test.info().outputPath(`r8-${agent}-${size.name}.png`) })
      }
      expect(refused).toEqual([])
      rmSync(hold, { force: true })
      await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
      await expect(page.locator('[data-way-line]')).toHaveCount(0)
      await expect(page.locator('[data-terminal-notice]')).toHaveCount(0)
      expect(refused).toEqual([])
    } finally {
      rmSync(hold, { force: true })
      await page.context().close()
    }
  })
}
