import { dayPage, expect, member, test } from './fixtures'
import { ownServer, type OwnServer } from './own-server'

// A run that has not ended is never listed under Finished in the sidebar (#1192): between two members' turns, the first's ended and
// the second not started, the run sits in Working. The moment is held by the second member's own start, `manual`: it waits, its
// member pending with no session, until the spec starts it by hand; then it works and the run is in Working again. For members in
// their terminals (the Claude Code stub) and as chats (the stub with its chat declared), on a server of the spec's own.
test.describe.configure({ mode: 'serial' })

/** The stub's prompt at rest, as the server recognises it (crew-chat.spec.ts's). */
const STUB_PROMPT = String.raw`(?m)^> ?[^\n]*\s*\z`
const CHAT = { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath, STUB_PROTOCOL_WORKER: '1' }

let own: OwnServer

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('between-turns', { agents: [{ id: 'claude-chat', from: 'claude', env: CHAT, protocol: { name: 'claude-stream-json' }, promptShape: STUB_PROMPT }] })
})

test.afterAll(async () => {
  await own?.stop()
})

/** Raises the test's timeout by a step's own caps as the step is taken (AGENTS.md, "A test's timeout bounds a hang"). */
function budget(ms: number) {
  test.info().setTimeout(test.info().timeout + ms)
}

for (const way of ['terminal', 'chat'] as const) {
  test(`members ${way === 'chat' ? 'as chats' : 'in their terminals'}: between two members' turns the run is in Working, never in Finished`, async ({ browser }) => {
    const api = own.api
    const agentId = way === 'chat' ? 'claude-chat' : 'claude'
    const made = await api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
      name: `e2e between turns ${way}`,
      goal: '',
      cwd: own.repo,
      where: 'server',
      isolation: 'none',
      openAfterLaunch: false,
      ...(way === 'chat' ? { way: 'chat' } : {}),
      members: [
        { name: 'first', agentId, prompt: 'say hi', start: { when: 'immediately' } },
        { name: 'second', agentId, prompt: 'say hi', start: { when: 'manual' } },
      ],
    })
    const run = await api.launchCrew(made.crew.id)
    let page: Awaited<ReturnType<typeof dayPage>> | undefined
    try {
      // The first member's turn on its prompt ends; the second waits for its start, its member pending with no session.
      budget(2 * 60_000)
      let first = ''
      await expect
        .poll(async () => {
          first = member(await api.run(run.id), 'first').sessionId ?? ''
          return first ? (await api.session(first)).attention?.state : undefined
        }, { timeout: 60_000, message: "first's turn ended" })
        .toBe('done')
      const held = member(await api.run(run.id), 'second')
      expect(held.status, 'second has not started').toBe('pending')
      expect(held.sessionId ?? '').toBe('')
      expect((await api.run(run.id)).state, 'the run has not ended').toBe('running')

      budget(60_000)
      page = await dayPage(browser, { server: own.started, width: 1440, height: 900, path: '/crews' })
      const list = page.locator('[data-session-list="sidebar"]')
      const working = list.locator(`[data-sidebar-section="working"] [data-sidebar-run-block="${run.id}"]`)
      const finished = list.locator(`[data-sidebar-section="finished"] [data-sidebar-run-block="${run.id}"]`)
      // The block is drawn, with the first member's row in it, before its absence from Finished is judged.
      await expect(working.locator(`[data-sidebar-row="s:${first}"]`)).toHaveAttribute('data-row-state', 'finished', { timeout: 15_000 })
      await expect(working).toHaveAttribute('data-row-state', 'working')
      await expect(finished).toHaveCount(0)
      await expect(list.locator(`[data-sidebar-run-block="${run.id}"]`)).toHaveCount(1)

      // Let go: the second member starts and takes its turn; the run is in Working again, both members' rows in its block.
      await api.ok('POST', `/api/runs/${encodeURIComponent(run.id)}/members/second/start`)
      let second = ''
      budget(60_000)
      await expect
        .poll(async () => {
          second = member(await api.run(run.id), 'second').sessionId ?? ''
          return second ? (await api.session(second)).attention?.state : undefined
        }, { timeout: 60_000, message: "second's turn ended" })
        .toBe('done')
      budget(15_000)
      await expect(working.locator(`[data-sidebar-row="s:${second}"]`)).toBeVisible({ timeout: 15_000 })
      await expect(working.locator(`[data-sidebar-row="s:${first}"]`)).toBeVisible()
      await expect(finished).toHaveCount(0)
    } finally {
      await page?.context().close()
      await api.stopRun(run.id)
      await api.call('DELETE', `/api/crews/${encodeURIComponent(made.crew.id)}`)
    }
  })
}
