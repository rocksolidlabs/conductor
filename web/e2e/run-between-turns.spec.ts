import { execFileSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { dayPage, expect, member, test } from './fixtures'
import { ownServer, type OwnServer } from './own-server'

// A run's block whose busiest row is finished sits in Working in the sidebar while something of the run is still coming by itself
// (#1192). Between two members' turns, the first's ended and the second starting, its session not listed yet, the run is in Working,
// not Finished; once both members' turns have ended and nothing is to come, it is in Finished. The moment is held in the second
// member's start itself: the server runs a git first on its PATH that holds the `git worktree add` of the second member's worktree
// until the spec lets it go (the engine makes the member's worktree before its session, the member `starting` meanwhile). For
// members in their terminals (the Claude Code stub) and as chats (the stub with its chat declared), on a server of the spec's own.
// The same for a run whose busiest row is exited (#1206): the first member's session ended while the second's start is held, the
// run is in Working, not Exited; once the second's turn has ended it is in Finished, and once both sessions have ended, in Exited.
test.describe.configure({ mode: 'serial' })

/** The stub's prompt at rest, as the server recognises it (crew-chat.spec.ts's). */
const STUB_PROMPT = String.raw`(?m)^> ?[^\n]*\s*\z`
const CHAT = { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath, STUB_PROTOCOL_WORKER: '1' }

let own: OwnServer
/** The held git's folder (put first on the server's PATH) and its marks: `armed` holds the next worktree add of a member named second. */
let seam = ''
let marks = ''

test.beforeAll(async () => {
  test.setTimeout(120_000)
  seam = mkdtempSync(join(tmpdir(), 'conductor-e2e-between-turns-git-'))
  marks = join(seam, 'marks')
  mkdirSync(join(seam, 'bin'))
  mkdirSync(marks)
  const real = execFileSync('sh', ['-c', 'command -v git'], { encoding: 'utf8' }).trim()
  // Every git goes through to the real one; the worktree add of a path ending in /second, while armed, says it arrived and waits
  // for the gate (or for the marks to be gone: a spec that ended with it held leaves no git waiting).
  const script = [
    '#!/bin/sh',
    'w=; a=; s=',
    'for x in "$@"; do case "$x" in worktree) w=1;; add) a=1;; */second) s=1;; esac; done',
    `if [ "$w$a$s" = 111 ] && [ -e '${marks}/armed' ]; then`,
    `  rm -f '${marks}/armed'; : > '${marks}/arrived'`,
    `  while [ ! -e '${marks}/gate' ] && [ -d '${marks}' ]; do sleep 0.05; done`,
    'fi',
    `exec '${real}' "$@"`,
    '',
  ].join('\n')
  writeFileSync(join(seam, 'bin', 'git'), script)
  chmodSync(join(seam, 'bin', 'git'), 0o755)
  own = await ownServer('between-turns', {
    first: join(seam, 'bin'),
    agents: [{ id: 'claude-chat', from: 'claude', env: CHAT, protocol: { name: 'claude-stream-json' }, promptShape: STUB_PROMPT }],
  })
})

test.afterAll(async () => {
  // The server first: it runs git to its end, through the held git's folder.
  await own?.stop()
  if (seam) rmSync(seam, { recursive: true, force: true })
})

/** Raises the test's timeout by a step's own caps as the step is taken (AGENTS.md, "A test's timeout bounds a hang"). */
function budget(ms: number) {
  test.info().setTimeout(test.info().timeout + ms)
}

for (const way of ['terminal', 'chat'] as const) {
  test(`members ${way === 'chat' ? 'as chats' : 'in their terminals'}: between two members' turns the run is in Working, in Finished once both have ended theirs`, async ({ browser }) => {
    const api = own.api
    const agentId = way === 'chat' ? 'claude-chat' : 'claude'
    for (const f of ['arrived', 'gate']) rmSync(join(marks, f), { force: true })
    writeFileSync(join(marks, 'armed'), '')
    const made = await api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
      name: `e2e between turns ${way}`,
      goal: '',
      cwd: own.repo,
      where: 'server',
      isolation: 'worktree',
      openAfterLaunch: false,
      ...(way === 'chat' ? { way: 'chat' } : {}),
      members: [
        { name: 'first', agentId, prompt: 'say hi', start: { when: 'immediately' } },
        { name: 'second', agentId, prompt: 'say hi', start: { when: 'after', member: 'first' } },
      ],
    })
    const run = await api.launchCrew(made.crew.id)
    let page: Awaited<ReturnType<typeof dayPage>> | undefined
    try {
      // The first member's turn on its prompt ends; the second's start begins and is held at its worktree, before its session.
      budget(2 * 60_000)
      let first = ''
      await expect
        .poll(async () => {
          first = member(await api.run(run.id), 'first').sessionId ?? ''
          return first ? (await api.session(first)).attention?.state : undefined
        }, { timeout: 60_000, message: "first's turn ended" })
        .toBe('done')
      await expect.poll(() => existsSync(join(marks, 'arrived')), { timeout: 60_000, message: "second's start is held at its worktree" }).toBe(true)
      const held = member(await api.run(run.id), 'second')
      expect(held.status, 'second is starting').toBe('starting')
      expect(held.sessionId ?? '', 'second has no session yet').toBe('')

      budget(60_000)
      page = await dayPage(browser, { server: own.started, width: 1440, height: 900, path: '/crews' })
      const list = page.locator('[data-session-list="sidebar"]')
      const block = list.locator(`[data-sidebar-run-block="${run.id}"]`)
      const working = list.locator(`[data-sidebar-section="working"] [data-sidebar-run-block="${run.id}"]`)
      const finished = list.locator(`[data-sidebar-section="finished"] [data-sidebar-run-block="${run.id}"]`)
      // The block is drawn, with the first member's row in it, before its absence from Finished is judged.
      await expect(working.locator(`[data-sidebar-row="s:${first}"]`)).toHaveAttribute('data-row-state', 'finished', { timeout: 15_000 })
      await expect(working).toHaveAttribute('data-row-state', 'working')
      await expect(finished).toHaveCount(0)
      await expect(block).toHaveCount(1)
      expect(member(await api.run(run.id), 'second').sessionId ?? '', 'second was still held as the sidebar was read').toBe('')

      // Let go: the second member's session starts and takes its turn, which ends; nothing is to come, and the run is in Finished.
      writeFileSync(join(marks, 'gate'), '')
      let second = ''
      budget(60_000)
      await expect
        .poll(async () => {
          second = member(await api.run(run.id), 'second').sessionId ?? ''
          return second ? (await api.session(second)).attention?.state : undefined
        }, { timeout: 60_000, message: "second's turn ended" })
        .toBe('done')
      budget(15_000)
      await expect(finished.locator(`[data-sidebar-row="s:${second}"]`)).toHaveAttribute('data-row-state', 'finished', { timeout: 15_000 })
      await expect(finished.locator(`[data-sidebar-row="s:${first}"]`)).toHaveAttribute('data-row-state', 'finished')
      await expect(finished).toHaveAttribute('data-row-state', 'finished')
      await expect(working).toHaveCount(0)
      await expect(block).toHaveCount(1)
    } finally {
      writeFileSync(join(marks, 'gate'), '')
      await page?.context().close()
      await api.stopRun(run.id)
      await api.call('DELETE', `/api/crews/${encodeURIComponent(made.crew.id)}`)
    }
  })

  test(`members ${way === 'chat' ? 'as chats' : 'in their terminals'}: the first member's session ended and the second starting, the run is in Working, in Exited once both sessions have ended`, async ({ browser }) => {
    const api = own.api
    const agentId = way === 'chat' ? 'claude-chat' : 'claude'
    for (const f of ['arrived', 'gate']) rmSync(join(marks, f), { force: true })
    writeFileSync(join(marks, 'armed'), '')
    const made = await api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
      name: `e2e between sessions ${way}`,
      goal: '',
      cwd: own.repo,
      where: 'server',
      isolation: 'worktree',
      openAfterLaunch: false,
      ...(way === 'chat' ? { way: 'chat' } : {}),
      members: [
        { name: 'first', agentId, prompt: 'say hi', start: { when: 'immediately' } },
        { name: 'second', agentId, prompt: 'say hi', start: { when: 'after', member: 'first' } },
      ],
    })
    const run = await api.launchCrew(made.crew.id)
    let page: Awaited<ReturnType<typeof dayPage>> | undefined
    try {
      // The first member's turn ends; the second's start begins and is held at its worktree; then the first's session is ended.
      budget(2 * 60_000 + 15_000)
      let first = ''
      await expect
        .poll(async () => {
          first = member(await api.run(run.id), 'first').sessionId ?? ''
          return first ? (await api.session(first)).attention?.state : undefined
        }, { timeout: 60_000, message: "first's turn ended" })
        .toBe('done')
      await expect.poll(() => existsSync(join(marks, 'arrived')), { timeout: 60_000, message: "second's start is held at its worktree" }).toBe(true)
      await api.stopSession(first)
      await expect.poll(async () => (await api.session(first)).status, { timeout: 15_000, message: "first's session ended" }).toMatch(/^(exited|stopped)$/)
      const held = await api.run(run.id)
      expect(member(held, 'second').status, 'second is starting').toBe('starting')
      expect(member(held, 'second').sessionId ?? '', 'second has no session yet').toBe('')
      expect(held.stoppedAt ?? '', 'the run has not ended').toBe('')

      budget(60_000)
      page = await dayPage(browser, { server: own.started, width: 1440, height: 900, path: '/crews' })
      const list = page.locator('[data-session-list="sidebar"]')
      const block = list.locator(`[data-sidebar-run-block="${run.id}"]`)
      const working = list.locator(`[data-sidebar-section="working"] [data-sidebar-run-block="${run.id}"]`)
      const finished = list.locator(`[data-sidebar-section="finished"] [data-sidebar-run-block="${run.id}"]`)
      const exitedSection = list.locator('[data-sidebar-section="exited"]')
      const exited = exitedSection.locator(`[data-sidebar-run-block="${run.id}"]`)
      // The block is drawn, the first member's row in it and exited, before its absence from Exited is judged.
      await expect(working.locator(`[data-sidebar-row="s:${first}"]`)).toHaveAttribute('data-row-state', 'exited', { timeout: 15_000 })
      await expect(working).toHaveAttribute('data-row-state', 'working')
      await expect(exited).toHaveCount(0)
      await expect(block).toHaveCount(1)
      // Working counts the run itself, never `Working · 0` over it (the spec's server runs nothing else meanwhile).
      const workingSection = list.locator('[data-sidebar-section="working"]')
      await expect(workingSection.locator('[data-section-count]')).toHaveText('· 1')
      // Folded, and the fold saved across a load, its summary leads with a working mark before the member's exited one.
      await workingSection.getByRole('button', { name: /^Working/ }).click()
      await expect(workingSection).toHaveAttribute('data-folded', 'true')
      budget(15_000)
      await page.reload()
      await expect(workingSection).toHaveAttribute('data-folded', 'true', { timeout: 15_000 })
      await expect(workingSection.locator('[data-section-preview] [data-status-mark]')).toHaveCount(2)
      expect(await workingSection.locator('[data-section-preview] [data-status-mark]').evaluateAll((els) => els.map((e) => e.getAttribute('data-status-mark')))).toEqual(['working', 'exited'])
      await expect(workingSection.locator('[data-section-count]')).toHaveText('· 1')
      await workingSection.getByRole('button', { name: /^Working/ }).click()
      await expect(working.locator(`[data-sidebar-row="s:${first}"]`)).toHaveAttribute('data-row-state', 'exited')
      expect(member(await api.run(run.id), 'second').sessionId ?? '', 'second was still held as the sidebar was read').toBe('')

      // Let go: the second member's session starts and takes its turn, which ends; nothing is to come, and the run is in Finished.
      writeFileSync(join(marks, 'gate'), '')
      let second = ''
      budget(60_000)
      await expect
        .poll(async () => {
          second = member(await api.run(run.id), 'second').sessionId ?? ''
          return second ? (await api.session(second)).attention?.state : undefined
        }, { timeout: 60_000, message: "second's turn ended" })
        .toBe('done')
      budget(15_000)
      await expect(finished.locator(`[data-sidebar-row="s:${second}"]`)).toHaveAttribute('data-row-state', 'finished', { timeout: 15_000 })
      await expect(finished.locator(`[data-sidebar-row="s:${first}"]`)).toHaveAttribute('data-row-state', 'exited')
      await expect(working).toHaveCount(0)

      // The second's session ended too: the crew's members have all ended, the run has, and it is in Exited.
      budget(2 * 15_000)
      await api.stopSession(second)
      await expect.poll(async () => (await api.session(second)).status, { timeout: 15_000, message: "second's session ended" }).toMatch(/^(exited|stopped)$/)
      await expect(exitedSection).toHaveCount(1, { timeout: 15_000 })
      if ((await exitedSection.getAttribute('data-folded')) === 'true') await exitedSection.getByRole('button', { name: /^Exited/ }).click()
      await expect(exited.locator(`[data-sidebar-row="s:${second}"]`)).toHaveAttribute('data-row-state', 'exited', { timeout: 15_000 })
      await expect(exited).toHaveAttribute('data-row-state', 'exited')
      await expect(working).toHaveCount(0)
      await expect(finished).toHaveCount(0)
      await expect(block).toHaveCount(1)
    } finally {
      writeFileSync(join(marks, 'gate'), '')
      await page?.context().close()
      await api.stopRun(run.id)
      await api.call('DELETE', `/api/crews/${encodeURIComponent(made.crew.id)}`)
    }
  })
}
