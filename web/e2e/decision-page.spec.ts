import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium, type Browser, type BrowserContext, type Page } from '@playwright/test'
import { Api, expect, openAnswered, standingRoute, task, test, type Session } from './fixtures'
import { holdOne } from './held-helpers'
import { renderConfig, scratchRepo, startServer, stopServer, type Started } from './server'

// Needs you (docs/plans/decision-inbox.md, Program item MB0, PR-2), on a server of its own (as brakeman-cards.spec.ts:
// its failed task and its plan revision stay open items, which no other spec's phone should land on). On a phone (390 x 844, touch):
// the first load of / with a question waiting lands on the page and the Sessions tab then stays on the sessions; the question
// answered from the Needs you tab with its four steps; a managed task that failed its check, retried from its card with its steps, and
// a retry at a revision the run has left (moved by a retry through the API first) refused with words, nothing done; a failed task's
// Check again of its standing candidate, refused at a desktop's width once that candidate moved on (in words naming the one that
// stands now) and taken from the phone's Needs you tab with its steps (#713); a plan revision
// approved, its yolo words shown first; a turn held for the terminal shown with no choice and no line and its terminal one tap away;
// the evidence unfolded (a check's log, the session's terminal); a Recent row opening its own action, and one whose item is gone
// showing its steps; the events stream cut while one question goes and another comes, then let back. At a desktop's width: the
// sidebar's Needs you tile, G then N, the palette's item row, Open on your phone (the page's address alone, or from a loopback origin
// a decision link), and a line typed on one item that never reaches the next. Every item is found by its ref, never by the list's
// length. Each step raises the test's timeout by its own waits' caps as it takes them (budget).
test.describe.configure({ mode: 'serial' })

/** The cap of one step's wait (an expect's, a poll's); budget raises a test's timeout by it per wait it takes. */
const STEP_MS = 15_000
function budget(waits: number, ms = STEP_MS) {
  const info = test.info()
  info.setTimeout(info.timeout + waits * ms)
}

const PROJECT = 'DEC'
let server: Started | null = null
let api: Api
let root = ''
let home = ''
let serverLog = ''
let crewId = ''
const runs: string[] = []
const sessions: string[] = []
const contexts: BrowserContext[] = []

const failCrew = {
  name: 'e2e decision page',
  goal: 'fail a check',
  cwd: '',
  where: 'server',
  isolation: 'worktree',
  openAfterLaunch: false,
  yolo: null,
  members: [
    { name: 'builder', agentId: 'worker-cli', prompt: '', start: { when: 'task' } },
    { name: 'writer', agentId: 'worker', prompt: '', start: { when: 'task' } },
  ],
  tasks: [
    { id: 'build', member: 'builder', kind: 'work', instructions: 'Build it.', checks: [{ id: 'never', argv: ['sh', '-c', 'echo the check looked; exit 1'] }] },
    { id: 'docs', member: 'writer', kind: 'work', instructions: 'Document it.', needs: ['build'] },
  ],
}

test.beforeAll(async () => {
  const here = dirname(fileURLToPath(import.meta.url))
  root = mkdtempSync(join(tmpdir(), 'conductor-e2e-decisions-'))
  home = join(root, 'home')
  const data = join(root, 'data')
  const repo = join(root, 'repo')
  for (const d of [home, data, repo]) mkdirSync(d, { recursive: true })
  scratchRepo(repo)
  const config = join(root, 'conductor.json')
  renderConfig(join(here, 'conductor.e2e.json'), config)
  serverLog = join(root, 'server.log')
  server = await startServer({ config, home, data, allowedRoot: root, defaultCwd: repo, log: serverLog })
  api = new Api(server)
  crewId = (await api.ok<{ crew: { id: string } }>('POST', '/api/crews', failCrew)).crew.id
})

test.afterAll(async () => {
  for (const c of contexts) await c.close().catch(() => {})
  if (server) {
    for (const id of runs) await api.stopRun(id)
    for (const id of sessions) await api.stopSession(id)
    await stopServer(server.pid)
  }
  if (serverLog) {
    mkdirSync('test-results', { recursive: true })
    copyFileSync(serverLog, 'test-results/decision-page-server.log')
  }
  if (root) rmSync(root, { recursive: true, force: true })
})

/**
 * A browser context on this spec's server, with its token where the workbench keeps it and a display name, and the standing route
 * (standingRoute) from before any page loads: its tests route their pages while they work.
 */
async function context(browser: Browser, phone: boolean): Promise<BrowserContext> {
  const ctx = await browser.newContext(
    phone ? { baseURL: server!.baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true } : { baseURL: server!.baseURL, viewport: { width: 1440, height: 900 } },
  )
  await standingRoute(ctx)
  await ctx.addInitScript((t) => {
    localStorage.setItem('conductor.workbenchToken', t)
    localStorage.setItem('conductor.displayName', 'Nate')
  }, server!.token)
  contexts.push(ctx)
  return ctx
}

/** A phone's page at `path`, once the bottom bar (the layout's own, drawn once the layout is mounted) is there. */
async function phoneAt(page: Page, path: string) {
  budget(1)
  await page.goto(path)
  await expect(page.locator('[data-bottom-bar]')).toBeVisible()
}

/** The steps a card shows, by their names, as `state` words. */
async function stepStates(page: Page): Promise<Record<string, string>> {
  return page.locator('[data-inbox-item] [data-inbox-delivery] [data-step]').evaluateAll((els) => Object.fromEntries(els.map((e) => [e.getAttribute('data-step'), e.getAttribute('data-step-state')])))
}

/** A session's question as the server keeps it: its id, once it asks. */
async function asking(id: string): Promise<string> {
  budget(2)
  let q = ''
  await expect
    .poll(async () => {
      const a = (await api.session(id)).attention
      q = a?.state === 'needs_input' ? (a.id ?? '') : ''
      return q
    }, { timeout: 2 * STEP_MS, message: 'the session asks' })
    .not.toBe('')
  return q
}

function transcript(s: Session): string {
  const file = join(home, '.stub-sessions', `${s.agentSession?.id ?? ''}.txt`)
  return existsSync(file) ? readFileSync(file, 'utf8') : ''
}

test("a phone opened with a question waiting lands on the page, the Sessions tab stays on the sessions, and the question answered from Decide shows its four steps", async ({ browser }) => {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'asker', name: 'decide asker' })
  sessions.push(s.id)
  const q = await asking(s.id)
  const ref = `question:${s.id}/${q}`
  const phone = await (await context(browser, true)).newPage()

  // The first load of / in the tab lands on the decision page: an item waits.
  await phoneAt(phone, '/')
  budget(3)
  await expect(phone).toHaveURL(/\/decisions$/)
  await expect(phone.locator(`[data-inbox-row="${ref}"]`)).toBeVisible()
  await expect(phone.locator('[data-bottom-tab="decide"] [data-bottom-count]')).toHaveText(/^[1-9]\d*$/)
  // Decide is the first tab; the Sessions tab goes to the sessions, and a later / in the tab stays there.
  await expect(phone.locator('[data-bottom-tab]').first()).toHaveAttribute('data-bottom-tab', 'decide')
  budget(3)
  await phone.locator('[data-bottom-tab="sessions"]').tap()
  await expect(phone).toHaveURL(/\/sessions$/)
  await phoneAt(phone, '/')
  await expect(phone).toHaveURL(/\/sessions$/)
  await expect(phone.locator('[data-session-list="page"]')).toBeVisible()

  // From Decide: the item read whole, its choices each with what it authorizes.
  budget(6)
  await phone.locator('[data-bottom-tab="decide"]').tap()
  await expect(phone).toHaveURL(/\/decisions$/)
  await phone.locator(`[data-inbox-row="${ref}"]`).tap()
  const item = phone.locator(`[data-inbox-item="${ref}"]`)
  await expect(item).toBeVisible()
  await expect(item.locator('[data-inbox-question]')).toHaveText('Which database?')
  await expect(item.locator('[data-inbox-recommendation]')).toHaveText('No recommendation')
  await expect(item.locator('[data-inbox-answerer]')).toContainText('you, the operator')
  await expect(item.locator('[data-inbox-action="answer"]')).toHaveText(['Postgres', 'SQLite', 'Keep both'])
  // A question's fine print folds under Details.
  await expect(item.locator('[data-action-scope]')).toHaveCount(0)
  await item.locator('[data-inbox-scopes-toggle]').tap()
  await expect(item.locator('[data-action-scope]').first()).toContainText('Types')
  for (const b of await item.locator('[data-inbox-action]').all()) expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44)

  // Answered: typed into the session, and the four steps, recorded and validated by the session, resumed once it works again.
  budget(4)
  await item.locator('[data-inbox-action="answer"][data-action-label="SQLite"]').tap()
  await expect.poll(() => transcript(s), { timeout: STEP_MS, message: 'the choice was typed' }).toContain('SQLite\n')
  budget(3)
  await openAnswered(phone, ref)
  await expect.poll(() => stepStates(phone), { timeout: STEP_MS }).toEqual({ available: 'done', recorded: 'done', validated: 'done', resumed: 'done' })
  await expect(item.locator('[data-step="recorded"] [data-step-words]')).toContainText('kept by the session')
  await expect(item.locator('[data-step="validated"] [data-step-words]')).toContainText('the session is the owner')

  // The evidence, folded until asked for: the session's terminal one tap away.
  budget(3)
  await item.locator('[data-inbox-evidence-toggle]').tap()
  await item.locator(`[data-evidence-ref="session:${s.id}"] [data-evidence-link]`).tap()
  await expect(phone).toHaveURL(new RegExp(`/sessions/${s.id}$`))
  await expect(phone.locator('[data-transport-state]').first()).toHaveAttribute('data-transport-state', 'open')

  // Recent: this browser's action, resumed.
  budget(2)
  await phoneAt(phone, '/decisions')
  await expect(phone.locator(`[data-recent-row="${ref}"] [data-recent-word]`)).toHaveText('Work resumed')
  await expect(phone.locator(`[data-inbox-row="${ref}"]`)).toHaveCount(0)

  // An item the server no longer holds (a seam: its read answers not found): the Recent row still shows what became of the action.
  await phone.route('**/api/inbox/item?**', (route) => route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'not found' } } }))
  budget(3)
  await phone.locator(`[data-recent-row="${ref}"]`).tap()
  await expect(phone.locator('[data-inbox-missing]')).toBeVisible()
  const gone = phone.locator('[data-inbox-missing-delivery] [data-step]')
  await expect(gone).toHaveCount(4)
  await expect(phone.locator('[data-inbox-missing-delivery] [data-step="resumed"]')).toHaveAttribute('data-step-state', 'done')
  await phone.unroute('**/api/inbox/item?**')
})

test("a managed task that failed its check is retried from its card with its steps; a retry at a revision the run has left is refused with words, nothing done", async ({ browser }) => {
  const run = await api.launchCrew(crewId)
  runs.push(run.id)
  const ref = `task:${run.id}/build`
  // Three attempts, each failing its check.
  budget(1, 180_000)
  await expect.poll(async () => task(await api.run(run.id), 'build').state, { timeout: 180_000, intervals: [500], message: 'build fails its check three times' }).toBe('failed')
  const phone = await (await context(browser, true)).newPage()

  await phoneAt(phone, `/decisions?item=${encodeURIComponent(ref)}`)
  budget(4)
  const item = phone.locator(`[data-inbox-item="${ref}"]`)
  await expect(item).toBeVisible()
  await expect(item.locator('[data-inbox-action]')).toHaveText(['Retry', 'Accept anyway…', 'Check again'])
  await expect(item.locator('[data-inbox-blocking]')).toContainText(`task:${run.id}/docs`)
  await expect(item.locator('[data-inbox-action="retry"] ~ [data-action-scope]')).toContainText('attempt 4')

  // The evidence: the failed check's log, read only once unfolded.
  budget(3)
  await item.locator('[data-inbox-evidence-toggle]').tap()
  const check = item.locator('[data-evidence-ref^="check:"]').first()
  await check.locator('[data-evidence-log-toggle]').tap()
  await expect(check.locator('[data-evidence-log]')).toContainText('the check looked')

  // The page holds the item as it read it (a seam: its re-reads of the item answer that copy), while a retry through the API moves
  // the run first: the page's Retry carries a revision the run has left.
  const shown = await api.ok<{ item: { actions: Array<{ name: string; expect: string }> } }>('GET', `/api/inbox/item?ref=${encodeURIComponent(ref)}`)
  const rev = shown.item.actions.find((a) => a.name === 'retry')!.expect
  let hold = true
  await phone.route('**/api/inbox/item?**', async (route) => (hold ? route.fulfill({ json: shown }) : route.continue()))
  await api.ok('POST', `/api/runs/${encodeURIComponent(run.id)}/tasks/build/retry`, { commandId: 'e2e-api-retry-1', expectedRevision: Number(rev) })
  budget(4)
  const refused = phone.waitForResponse((r) => r.url().includes(`/tasks/build/retry`) && r.request().method() === 'POST')
  await item.locator('[data-inbox-action="retry"]').tap()
  expect((await refused).status()).toBe(409)
  hold = false
  await expect(item.locator('[data-inbox-refusal]')).toContainText('The run moved on')
  await expect(item.locator('[data-inbox-refusal]')).toContainText('Nothing was done')
  await expect.poll(async () => (await stepStates(phone)).validated, { timeout: STEP_MS }).toBe('refused')
  // Nothing done: the API's retry made attempt 4, and the page's made none.
  await expect.poll(async () => task(await api.run(run.id), 'build').state, { timeout: 2 * STEP_MS, intervals: [500] }).toBe('failed')
  expect(task(await api.run(run.id), 'build').attempts).toBe(4)

  // Read again, the card offers Retry at the run's revision now: taken, its steps through to the next attempt running.
  budget(4)
  await phoneAt(phone, `/decisions?item=${encodeURIComponent(ref)}`)
  await expect(item.locator('[data-inbox-action="retry"]')).toBeVisible()
  await item.locator('[data-inbox-action="retry"]').tap()
  budget(3)
  await openAnswered(phone, ref)
  await expect.poll(async () => (await stepStates(phone)).validated, { timeout: STEP_MS }).toBe('done')
  await expect.poll(async () => (await stepStates(phone)).resumed, { timeout: 2 * STEP_MS, message: 'the next attempt runs' }).toBe('done')
  await expect(item.locator('[data-step="recorded"] [data-step-words]')).toContainText("ledger keeps the command's receipt")
  expect(task(await api.run(run.id), 'build').attempts).toBeGreaterThanOrEqual(5)

  // Recent holds both actions on the task: the refused one's row opens its own steps, not the later one's.
  budget(3)
  await phoneAt(phone, '/decisions')
  const refusedRow = phone.locator(`[data-recent-row="${ref}"]`).filter({ has: phone.locator('[data-recent-word]', { hasText: 'Refused' }) })
  await expect(refusedRow).toHaveCount(1)
  await refusedRow.tap()
  await expect(item).toBeVisible()
  await expect.poll(async () => (await stepStates(phone)).validated, { timeout: STEP_MS }).toBe('refused')
})

test("a failed task's Check again names its candidate; refused once the candidate moved on, in words naming the one that stands; taken from the phone's tab", async ({ browser }) => {
  const run = await api.launchCrew(crewId)
  runs.push(run.id)
  const ref = `task:${run.id}/build`
  const at = `/decisions?item=${encodeURIComponent(ref)}`
  budget(1, 180_000)
  await expect.poll(async () => task(await api.run(run.id), 'build').state, { timeout: 180_000, intervals: [500], message: 'build fails its check three times' }).toBe('failed')
  type Action = { name: string; expect: string; attempt?: number; commit?: string }
  const shown = await api.ok<{ item: { actions: Action[] } }>('GET', `/api/inbox/item?ref=${encodeURIComponent(ref)}`)
  const recheck = shown.item.actions.find((a) => a.name === 'recheck')!
  expect(recheck.attempt).toBe(3)

  // At a desktop's width the page holds the item as it read it (its re-reads answer that copy) while a Check again through the API
  // checks attempt 3 again and fails, so attempt 4 is the candidate that stands; the hold ends as the page's own Check again is
  // answered, before the page reads the item again for its words.
  const desk = await (await context(browser, false)).newPage()
  let hold = true
  await desk.route('**/api/inbox/item?**', async (route) => (hold ? route.fulfill({ json: shown }) : route.continue()))
  await desk.route('**/tasks/build/recheck', async (route) => {
    const r = await route.fetch()
    hold = false
    await route.fulfill({ response: r })
  })
  budget(3)
  await desk.goto(at)
  const item = desk.locator(`[data-inbox-item="${ref}"]`)
  await expect(item.locator('[data-inbox-action]')).toHaveText(['Retry', 'Accept anyway…', 'Check again'])
  await expect(item.locator('[data-inbox-action="recheck"] ~ [data-action-scope]')).toContainText(`attempt 3's commit ${recheck.commit!.slice(0, 12)}`)
  await api.ok('POST', `/api/runs/${encodeURIComponent(run.id)}/tasks/build/recheck`, { commandId: 'e2e-api-recheck-1', attempt: 3, commit: recheck.commit, expectedRevision: Number(recheck.expect) })
  budget(1)
  await expect.poll(async () => { const t = task(await api.run(run.id), 'build'); return `${t.state} ${t.attempts}` }, { timeout: 2 * STEP_MS, intervals: [500], message: 'attempt 4 fails its check' }).toBe('failed 4')
  budget(4)
  const refused = desk.waitForResponse((r) => r.url().includes('/tasks/build/recheck') && r.request().method() === 'POST')
  await item.locator('[data-inbox-action="recheck"]').click()
  expect((await refused).status()).toBe(409)
  await expect(item.locator('[data-inbox-refusal]')).toContainText(`the candidate that stands is attempt 4 at ${recheck.commit!.slice(0, 12)}`)
  await expect(item.locator('[data-inbox-refusal]')).toContainText('Nothing was done')
  await expect.poll(async () => (await stepStates(desk)).validated, { timeout: STEP_MS }).toBe('refused')
  expect(task(await api.run(run.id), 'build').attempts).toBe(4)

  // From the phone's Needs you tab: the card names attempt 4 now; its Check again taken, its steps through to attempt 5 checking it.
  const phone = await (await context(browser, true)).newPage()
  await phoneAt(phone, '/decisions')
  budget(5)
  await phone.locator(`[data-inbox-row="${ref}"]`).tap()
  const card = phone.locator(`[data-inbox-item="${ref}"]`)
  await expect(card.locator('[data-inbox-action="recheck"] ~ [data-action-scope]')).toContainText(`attempt 4's commit ${recheck.commit!.slice(0, 12)}`)
  await card.locator('[data-inbox-action="recheck"]').tap()
  budget(3)
  // The page leaves the card once it has nothing to answer; the check may fail again before the page has read that, and then the card
  // asks anew (attempt 5's) and stays, its steps on it.
  const anew = card.locator('[data-inbox-action="recheck"] ~ [data-action-scope]').filter({ hasText: `attempt 5's commit` })
  const left = () => new URL(phone.url()).searchParams.get('item') !== ref
  await expect.poll(async () => left() || (await anew.count()) > 0, { timeout: STEP_MS, message: 'the card is left, or asks anew' }).toBe(true)
  if (left()) await openAnswered(phone, ref)
  await expect.poll(async () => (await stepStates(phone)).validated, { timeout: STEP_MS }).toBe('done')
  await expect.poll(async () => (await stepStates(phone)).resumed, { timeout: STEP_MS }).toBe('done')
  await expect(card.locator('[data-step="resumed"] [data-step-words]')).toContainText('attempt 5 checks the candidate again')
  await expect.poll(async () => task(await api.run(run.id), 'build').attempts, { timeout: STEP_MS, intervals: [500] }).toBe(5)
})

test('a plan revision is approved from its card, its yolo words shown before the Approve', async ({ browser }) => {
  await api.ok('POST', '/api/dispatch/projects', { opId: 'dec-p', key: PROJECT, name: 'Decisions' })
  const { ticket } = await api.ok<{ ticket: { key: string } }>('POST', '/api/dispatch/tickets', { opId: 'dec-t1', project: PROJECT, title: 'Decide its plan' })
  const { plan } = await api.ok<{ plan: { id: string; n: number } }>('POST', `/api/dispatch/tickets/${ticket.key}/plans`, { opId: 'dec-r1', crew: crewId })
  const ref = `plan:${ticket.key}/${plan.n}`
  const phone = await (await context(browser, true)).newPage()
  await phoneAt(phone, `/decisions?item=${encodeURIComponent(ref)}`)
  budget(5)
  const item = phone.locator(`[data-inbox-item="${ref}"]`)
  await expect(item).toBeVisible()
  const approve = item.locator('[data-inbox-action="approve"]')
  await expect(approve).toBeVisible()
  // What the Approve authorizes, the yolo choice among it, read from the revision's body before it is offered.
  await expect(item.locator('[data-inbox-action="approve"] ~ [data-action-scope]')).toContainText('yolo')
  await expect(item.locator('[data-inbox-action="approve"] ~ [data-action-scope]')).toContainText('launching is a separate step')
  await approve.tap()
  budget(3)
  await openAnswered(phone, ref)
  await expect.poll(() => stepStates(phone), { timeout: STEP_MS }).toEqual({ available: 'done', recorded: 'done', validated: 'done', resumed: 'not_applicable' })
  await expect(item.locator('[data-step="resumed"] [data-step-words]')).toContainText('a launch from the ticket page starts it')
  const { plans } = await api.ok<{ plans: Array<{ n: number; state: string }> }>('GET', `/api/dispatch/tickets/${ticket.key}/plans`)
  expect(plans.find((p) => p.n === plan.n)?.state).toBe('approved')
})

test("a turn held for the terminal shows no choice and no line, its words, and its terminal one tap away", async ({ browser }) => {
  const desk = await (await context(browser, false)).newPage()
  const { s, guestCtx } = await holdOne(desk, api, browser, home, { baseURL: server!.baseURL })
  sessions.push(s.id)
  try {
    const q = await asking(s.id)
    const ref = `question:${s.id}/${q}`
    const phone = await (await context(browser, true)).newPage()
    await phoneAt(phone, `/decisions?item=${encodeURIComponent(ref)}`)
    budget(5)
    const item = phone.locator(`[data-inbox-item="${ref}"]`)
    await expect(item.locator('[data-inbox-held]')).toContainText('held for keys typed in its terminal')
    await expect(item.locator('[data-inbox-action]')).toHaveCount(0)
    await expect(item.locator('[data-inbox-line]')).toHaveCount(0)
    await item.locator('[data-inbox-terminal]').tap()
    await expect(phone).toHaveURL(new RegExp(`/sessions/${s.id}$`))

    // The same turn through a session decision link opened on a phone at this server (MB0 PR-7): the join page opens on its Decide
    // tab, the held item shows no choice and no line, and the terminal is one tab away. Through a switchyard the page is the same
    // (switchyard.spec.ts); the held turn's setup needs a link this server holds, which one publishing to a switchyard does not mint.
    budget(6)
    const { token } = await api.ok<{ token: string }>('POST', `/api/sessions/${s.id}/links`, { role: 'control', decide: true, label: 'e2e decide phone' })
    const linkCtx = await browser.newContext({ baseURL: server!.baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
    contexts.push(linkCtx)
    const holder = await linkCtx.newPage()
    await holder.goto(`/join/${token}`)
    await holder.getByRole('textbox', { name: 'Your name' }).fill('e2e holder')
    await holder.getByRole('button', { name: 'Join session' }).tap()
    await expect(holder.locator('[data-join-tab="decide"]')).toHaveAttribute('aria-selected', 'true', { timeout: STEP_MS })
    await holder.locator(`[data-join-session-decide] [data-inbox-row="${ref}"]`).tap()
    const onLink = holder.locator(`[data-join-session-decide] [data-inbox-item="${ref}"]`)
    await expect(onLink.locator('[data-inbox-held]')).toContainText('held for keys typed in its terminal')
    await expect(onLink.locator('[data-inbox-action]')).toHaveCount(0)
    await expect(onLink.locator('[data-inbox-line]')).toHaveCount(0)
    await onLink.locator('[data-inbox-terminal]').tap()
    await expect(holder.locator('[data-join-tab="terminal"]')).toHaveAttribute('aria-selected', 'true')
    await expect(holder.locator('.terminal-host .xterm-screen').first()).toBeVisible()
  } finally {
    await guestCtx.close()
    await api.stopSession(s.id)
  }
})

test('with the events stream cut, a question answered and another asked meanwhile show as they are once it is back', async ({ browser }) => {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'decide cut' })
  sessions.push(s.id)
  const ask = (message: string) =>
    api.ok<{ attention: { id: string } }>('POST', `/api/sessions/${s.id}/attention`, { state: 'needs_input', message, options: [{ label: 'Left', input: 'l' }, { label: 'Right', input: 'r' }] }).then((r) => r.attention.id)
  const first = await ask('First way?')
  const ctx = await context(browser, true)
  const phone = await ctx.newPage()
  // The stream is cut: every request for it is refused until it is let back. So is the sessions' list, which the fallback poll
  // reads before it reads the inbox (useAttention's poll): with it refused the poll reads no inbox, and only the stream's return can.
  // Once let back, the stream's request is marked as it goes through (returned), before anything it brings can ask for the inbox.
  let back = false
  let returned = false
  await phone.route('**/api/events', (route) => {
    if (!back) return route.abort()
    returned = true
    return route.continue()
  })
  await phone.route('**/api/sessions', (route) => (route.request().method() === 'GET' ? route.abort() : route.continue()))
  // The page's reads of the inbox, through a gate: closed while the server changes, a read asked meanwhile waits behind it, and a read
  // already under way (the page's first reads, one queued behind another) is waited out first (inFlight). Without it a read asked
  // before the change and answered after it shows the change with the stream still cut (#281).
  let gate: Promise<void> | null = null
  let open = () => {}
  let inFlight = 0
  await phone.route(
    (u) => u.pathname === '/api/inbox',
    async (route) => {
      if (gate) await gate
      inFlight++
      try {
        await route.fulfill({ response: await route.fetch() })
      } finally {
        inFlight--
      }
    },
  )
  await phoneAt(phone, '/decisions')
  budget(2)
  await expect(phone.locator(`[data-inbox-row="question:${s.id}/${first}"]`)).toBeVisible()
  gate = new Promise((resolve) => (open = resolve))
  await expect.poll(() => inFlight, { timeout: STEP_MS }).toBe(0)
  // Meanwhile on the server: the first answered (the agent works on), another asked; the page, reading nothing, still shows the first.
  await api.ok('POST', `/api/sessions/${s.id}/attention`, { state: 'working' })
  const second = await ask('Second way?')
  await expect(phone.locator(`[data-inbox-row="question:${s.id}/${first}"]`)).toBeVisible()
  await expect(phone.locator(`[data-inbox-row="question:${s.id}/${second}"]`)).toHaveCount(0)
  // Let back, the stream alone: it comes back on its own retry (at most 15 s apart) and its snapshot reads the inbox again. The read
  // waited for is one asked after the stream's request went through: a read asked before and answered after the second question
  // shows the same rows, and a count of reads sampled before the return could not tell the two apart (#281).
  budget(3, 2 * STEP_MS)
  const reread = phone.waitForRequest((r) => returned && new URL(r.url()).pathname === '/api/inbox', { timeout: 2 * STEP_MS })
  back = true
  open()
  await reread
  await expect(phone.locator(`[data-inbox-row="question:${s.id}/${second}"]`)).toBeVisible({ timeout: 2 * STEP_MS })
  await expect(phone.locator(`[data-inbox-row="question:${s.id}/${first}"]`)).toHaveCount(0, { timeout: 2 * STEP_MS })
  await phone.unrouteAll({ behavior: 'ignoreErrors' })
})

/** The decision page's address with `ref` the open item, as the router spells it (it may leave `:` and `/` unencoded). */
const itemURL = (ref: string) => new RegExp(`/decisions\\?item=${ref.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/:/g, '(:|%3A)').replace(/\//g, '(/|%2F)')}$`)

/** Open on your phone from your menu (the sidebar's header), the menu gone before the caller reads the dialog. */
async function openFromMenu(page: Page) {
  await page.locator('[data-header-account]').click()
  await page.getByRole('menuitem', { name: 'Open on your phone' }).click()
  await expect(page.getByRole('menuitem')).toHaveCount(0)
}

/** Presses lowercase letters in turn as a person does, each handed to the page once it has taken the one before (shortcuts.spec.ts). */
async function pressInTurn(page: Page, ...keys: string[]) {
  const cdp = await page.context().newCDPSession(page)
  try {
    const sends: Array<Promise<unknown>> = []
    for (const key of keys) {
      const code = `Key${key.toUpperCase()}`
      const windowsVirtualKeyCode = key.toUpperCase().charCodeAt(0)
      sends.push(cdp.send('Input.dispatchKeyEvent', { type: 'keyDown', key, code, text: key, unmodifiedText: key, windowsVirtualKeyCode }))
      sends.push(cdp.send('Input.dispatchKeyEvent', { type: 'keyUp', key, code, windowsVirtualKeyCode }))
    }
    await Promise.all(sends)
  } finally {
    await cdp.detach()
  }
}

test("at a desktop's width: the sidebar's Needs you tile, G then N, the palette's item row, and Open on your phone's address alone or a decision link", async ({ browser }) => {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'asker', name: 'decide desk' })
  sessions.push(s.id)
  const q = await asking(s.id)
  const ref = `question:${s.id}/${q}`
  const page = await (await context(browser, false)).newPage()
  const sidebar = page.locator('#dashboard-sidebar-main')

  // The sidebar's Needs you tile, with the count.
  budget(3)
  await page.goto('/yard')
  await expect(sidebar).toBeAttached()
  await page.locator('[data-sidebar-decide]').first().click()
  // At a desktop's width the oldest open item opens by itself: the list's first open row, read from the page (the spec's earlier
  // tests leave items open).
  await expect(page.locator(`[data-inbox-row="${ref}"]`)).toBeVisible()
  const first = (await page.locator('[data-decisions-list] > ul [data-inbox-row]').first().getAttribute('data-inbox-row'))!
  const opened = itemURL(first)
  await expect(page).toHaveURL(opened)

  // G then N, pressed once.
  budget(2)
  await page.goto('/yard')
  await expect(sidebar).toBeAttached()
  await pressInTurn(page, 'g', 'n')
  await expect(page).toHaveURL(opened)

  // The palette lists the question once (UX1 PR-13), as its session's row in Needs you: no second row for the page's item.
  budget(4)
  await page.goto('/yard')
  await expect(sidebar).toBeAttached()
  await page.keyboard.press('Alt+/')
  const palette = page.locator('[data-palette]')
  await expect(palette).toBeVisible()
  await palette.locator('input[data-palette-input]').fill('decide desk')
  await expect(palette.locator('input[data-palette-input]')).toHaveValue('decide desk')
  await expect(palette.locator(`[data-palette-group="needs"] [data-palette-row="session:${s.id}"]`)).toBeVisible()
  // Its one row: the session's, in Needs you alone; no row of the question's own (the old "Decide: …").
  await expect(palette.locator(`[data-palette-row="session:${s.id}"]`)).toHaveCount(1)
  await expect(palette.locator(`[data-palette-row*="question:${s.id}/"]`)).toHaveCount(0)
  await page.keyboard.press('Escape')
  await page.goto(`/decisions?item=${encodeURIComponent(ref)}`)
  await expect(page.locator(`[data-inbox-item="${ref}"]`)).toBeVisible()

  // Open on your phone, on this machine's own address: a phone cannot reach it, and the page says so.
  budget(2)
  await page.locator('[data-open-on-phone]').click()
  await expect(page.locator('[data-phone-offer="loopback"]')).toContainText('A phone cannot reach')

  // A decision link instead, from this loopback origin (MB0 PR-7): for what is picked (the first offered), a control link that
  // answers decisions, its QR code the link's own address, which is this computer's own too (this server publishes nowhere).
  budget(2)
  await page.locator('[data-phone-make-link]').click()
  const made = page.locator('[data-phone-link]')
  await expect(made).toBeVisible({ timeout: STEP_MS })
  const linkURL = (await made.getAttribute('data-phone-url')) ?? ''
  expect(linkURL).toMatch(/\/join\/[^/]+$/)
  await expect(made.locator('[data-phone-link-qr]')).toHaveAttribute('aria-label', linkURL)
  await expect(made).toContainText("This link's address is this computer's own too")
  const joins = await api.ok<{ session?: { id: string }; run?: { id: string } }>('GET', `/api/join/${linkURL.slice(linkURL.indexOf('/join/') + 6)}`)
  const listed = joins.run ? `/api/runs/${joins.run.id}/links` : `/api/sessions/${joins.session?.id}/links`
  const { links } = await api.ok<{ links: Array<{ label?: string; role: string; decide?: boolean }> }>('GET', listed)
  expect(links.filter((l) => l.label === 'Decisions on a phone').map((l) => [l.role, l.decide]), 'the link the code holds answers decisions').toContainEqual(['control', true])
  await page.keyboard.press('Escape')
  await expect(page.locator('[data-phone-offer]')).toHaveCount(0)

  // The same dialog from your menu on another page (UX1 PR-6): the menu gone before the dialog is read (a menu that has closed is
  // not gone).
  budget(4)
  await page.goto('/yard')
  await expect(sidebar).toBeAttached()
  await openFromMenu(page)
  await expect(page.locator('[data-phone-offer="loopback"]')).toContainText('A phone cannot reach')
  // Closed by Escape, as anywhere else: the Yard's own Escape stands aside while a dialog is open.
  await page.keyboard.press('Escape')
  await expect(page.locator('[data-phone-offer]')).toHaveCount(0)

  // On an address of the network (a name this browser resolves to the server): the page's address alone, as a QR code.
  budget(3)
  const lan = await chromium.launch({ args: ['--no-sandbox', `--host-resolver-rules=MAP decide.test 127.0.0.1`] })
  try {
    const origin = `http://decide.test:${server!.port}`
    const ctx = await lan.newContext({ baseURL: origin, viewport: { width: 1440, height: 900 } })
    await ctx.addInitScript((t) => localStorage.setItem('conductor.workbenchToken', t), server!.token)
    const there = await ctx.newPage()
    await there.goto('/decisions')
    await expect(there.locator('#dashboard-sidebar-main')).toBeAttached()
    await there.locator('[data-open-on-phone]').click()
    const offer = there.locator('[data-phone-offer="qr"]')
    await expect(offer).toHaveAttribute('data-phone-url', `${origin}/decisions`)
    await expect(offer.locator('[data-phone-qr]')).toBeVisible()
    expect(await offer.getAttribute('data-phone-url')).not.toContain(server!.token)
    // From your menu on the Yard: still the decision page's address, never the page it was opened on.
    await there.keyboard.press('Escape')
    await expect(there.locator('[data-phone-offer]')).toHaveCount(0)
    await there.goto('/yard')
    await expect(there.locator('#dashboard-sidebar-main')).toBeAttached()
    await openFromMenu(there)
    await expect(there.locator('[data-phone-offer="qr"]')).toHaveAttribute('data-phone-url', `${origin}/decisions`)
  } finally {
    await lan.close()
  }
})

test('at a desktop\'s width, a line typed on one item is not in the next one picked, and nothing is sent to either', async ({ browser }) => {
  // Two questions that take a line (no choices), side by side with the list at lg.
  const ask = async (name: string, message: string) => {
    const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name })
    sessions.push(s.id)
    const q = (await api.ok<{ attention: { id: string } }>('POST', `/api/sessions/${s.id}/attention`, { state: 'needs_input', message })).attention.id
    return { s, q, ref: `question:${s.id}/${q}` }
  }
  const a = await ask('decide line a', 'Which name for A?')
  const b = await ask('decide line b', 'Which name for B?')
  const page = await (await context(browser, false)).newPage()
  budget(4)
  await page.goto(`/decisions?item=${encodeURIComponent(a.ref)}`)
  const itemA = page.locator(`[data-inbox-item="${a.ref}"]`)
  await expect(itemA.locator('input[data-inbox-line-input]')).toBeVisible()
  await itemA.locator('input[data-inbox-line-input]').fill('only for A')
  await expect(itemA.locator('input[data-inbox-line-input]')).toHaveValue('only for A')

  // B picked from the list: its card is its own, its line empty, its Send not to be pressed.
  budget(4)
  await page.locator(`[data-inbox-row="${b.ref}"]`).click()
  const itemB = page.locator(`[data-inbox-item="${b.ref}"]`)
  await expect(itemB).toBeVisible()
  await expect(itemA).toHaveCount(0)
  await expect(itemB.locator('input[data-inbox-line-input]')).toHaveValue('')
  await expect(itemB.locator('[data-inbox-line-send]')).toBeDisabled()
  // Neither question was answered.
  for (const x of [a, b]) {
    const att = (await api.session(x.s.id)).attention
    expect(att?.state).toBe('needs_input')
    expect(att?.id).toBe(x.q)
  }
})


/** A plan revision waiting for its approval, on a ticket of its own: its item's ref and the revision's id. */
async function planItem(title: string): Promise<{ ref: string; id: string }> {
  await api.ok('POST', '/api/dispatch/projects', { opId: 'dec-p', key: PROJECT, name: 'Decisions' })
  const { ticket } = await api.ok<{ ticket: { key: string } }>('POST', '/api/dispatch/tickets', { opId: `dec-${title}`, project: PROJECT, title })
  const { plan } = await api.ok<{ plan: { id: string; n: number } }>('POST', `/api/dispatch/tickets/${ticket.key}/plans`, { opId: `dec-${title}-r`, crew: crewId })
  return { ref: `plan:${ticket.key}/${plan.n}`, id: plan.id }
}

test("an Approve whose replies are lost is not confirmed, never refused: the card offers Read again and sends nothing more by itself", async ({ browser }) => {
  const p = await planItem('lost-reply')
  const page = await (await context(browser, false)).newPage()
  // Every reply to the Approve is lost (a seam: the request fails in the browser, as a dropped connection's does).
  let posts = 0
  await page.route(`**/api/dispatch/plans/${p.id}/approve`, (route) => {
    posts++
    return route.abort('connectionreset')
  })
  budget(6)
  await page.goto(`/decisions?item=${encodeURIComponent(p.ref)}`)
  const item = page.locator(`[data-inbox-item="${p.ref}"]`)
  await item.locator('[data-inbox-action="approve"]').click()
  await expect(item.locator('[data-inbox-unknown]')).toBeVisible()
  await expect(item.locator('[data-inbox-refusal]')).toHaveCount(0)
  await expect.poll(async () => (await stepStates(page)).validated, { timeout: STEP_MS }).toBe('unknown')
  await expect(page.locator(`[data-recent-row="${p.ref}"] [data-recent-word]`)).toHaveText('Not confirmed')
  // The one send and its one retry with the same id (sendCommand's), nothing after.
  expect(posts).toBe(2)

  // Read again: nothing reached the server, so it still knows nothing of it, and nothing was sent again.
  budget(3)
  await page.unroute(`**/api/dispatch/plans/${p.id}/approve`)
  await item.locator('[data-inbox-unknown]').getByRole('button', { name: 'Read again' }).click()
  await expect.poll(async () => (await stepStates(page)).recorded, { timeout: STEP_MS }).toBe('unknown')
  await expect(item.locator('[data-inbox-refusal]')).toHaveCount(0)
  expect(posts).toBe(2)
  // The person approves again, by hand: taken.
  await item.locator('[data-inbox-action="approve"]').click()
  budget(3)
  await openAnswered(page, p.ref)
  await expect.poll(async () => (await stepStates(page)).validated, { timeout: STEP_MS }).toBe('done')
})

test("an action under way on one item shows nothing on the next one opened: neither its busy state nor, later, its refusal", async ({ browser }) => {
  const a = await planItem('pending-a')
  const b = await planItem('pending-b')
  const page = await (await context(browser, false)).newPage()
  // A's Approve is held at the network until the test refuses it (a seam), so it is under way while B is opened.
  const held: { release?: () => Promise<void> } = {}
  await page.route(`**/api/dispatch/plans/${a.id}/approve`, (route) => {
    const body = route.request().postDataJSON() as { opId: string }
    held.release = async () => {
      const error = 'the revision moved on'
      await route.fulfill({ status: 409, json: { error: { code: 'stale_revision', message: error }, receipt: { opId: body.opId, intent: 'plan.approve', status: 'failed', refusal: 'stale_revision', error } } })
    }
  })
  budget(8)
  await page.goto(`/decisions?item=${encodeURIComponent(a.ref)}`)
  const itemA = page.locator(`[data-inbox-item="${a.ref}"]`)
  await itemA.locator('[data-inbox-action="approve"]').click()
  await expect.poll(() => !!held.release, { timeout: STEP_MS, message: "A's Approve is out" }).toBe(true)
  await expect(itemA.locator('[data-inbox-action="approve"]')).toBeDisabled()

  // B opened while A's is out: its controls are its own.
  await page.locator(`[data-inbox-row="${b.ref}"]`).click()
  const itemB = page.locator(`[data-inbox-item="${b.ref}"]`)
  await expect(itemB).toBeVisible()
  await expect(itemB.locator('[data-inbox-action="approve"]')).toBeEnabled()

  // A refused: its Recent row says so, and B shows nothing of it.
  await held.release!()
  await expect(page.locator(`[data-recent-row="${a.ref}"] [data-recent-word]`)).toHaveText('Refused')
  await expect(itemB.locator('[data-inbox-refusal]')).toHaveCount(0)
  await expect(itemB.locator('[data-inbox-action="approve"]')).toBeEnabled()
  // Back on A, the refusal is A's to show.
  await page.locator(`[data-inbox-row="${a.ref}"]`).click()
  await expect(itemA.locator('[data-inbox-refusal]')).toContainText('moved on')
})

/** A question that takes a line, on a session of its own: the session, the question's id and its item's ref. */
async function lineQuestion(name: string, message: string) {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name })
  sessions.push(s.id)
  const q = (await api.ok<{ attention: { id: string } }>('POST', `/api/sessions/${s.id}/attention`, { state: 'needs_input', message })).attention.id
  return { s, q, ref: `question:${s.id}/${q}` }
}

test("the list read again faster than the open item is read: each read that answers is drawn, one at a time, and another item's read waits on none", async ({ browser }) => {
  const a = await lineQuestion('decide storm a', 'Which name for the storm?')
  const page = await (await context(browser, false)).newPage()
  // Every read of A's item is held at the network until the test lets it go (a seam), so the list is read again while one is out.
  const held: Array<{ release: () => Promise<void> }> = []
  await page.route(
    (url) => url.pathname === '/api/inbox/item' && url.searchParams.get('ref') === a.ref,
    (route) => void held.push({ release: () => route.continue() }),
  )
  budget(2)
  await page.goto(`/decisions?item=${encodeURIComponent(a.ref)}`)
  await expect.poll(() => held.length, { timeout: STEP_MS, message: "A's first read is out" }).toBe(1)
  const itemA = page.locator(`[data-inbox-item="${a.ref}"]`)

  const others: Array<{ ref: string }> = []
  for (let i = 0; i < 3; i++) {
    // Another question comes: the list is read again and draws its row (the page's watcher on the list has run by then).
    budget(3)
    const o = await lineQuestion(`decide storm ${i}`, `Which name for ${i}?`)
    others.push(o)
    await expect(page.locator(`[data-inbox-row="${o.ref}"]`)).toBeVisible()
    // One read of A out at a time, however often the list changed; the one out, let go, is drawn.
    await expect.poll(() => held.length, { timeout: STEP_MS, message: "A's next read is out" }).toBe(1)
    await held.shift()!.release()
    await expect(itemA).toBeVisible()
  }

  // Another item picked while A's queued read is held: its own read starts at once and is drawn, waiting on none of A's.
  budget(2)
  await expect.poll(() => held.length, { timeout: STEP_MS, message: "A's queued read is out" }).toBe(1)
  await page.locator(`[data-inbox-row="${others[0]!.ref}"]`).click()
  await expect(page.locator(`[data-inbox-item="${others[0]!.ref}"]`)).toBeVisible()
  await expect(itemA).toHaveCount(0)
  for (const h of held.splice(0)) await h.release()
})

test('a comment written while another is out keeps its draft, cannot be sent until the first is back, and then goes', async ({ browser }) => {
  const q = await lineQuestion('decide comment', 'Which name for the comment?')
  const TICKET = 'DEC-77'
  const page = await (await context(browser, false)).newPage()
  // The item read with a ticket in its evidence (a seam: as a question of a run launched from a ticket reads), so it can be
  // commented on; the first comment's request is held at the network until the test lets it go, the later ones answered at once.
  await page.route(
    (url) => url.pathname === '/api/inbox/item' && url.searchParams.get('ref') === q.ref,
    async (route) => {
      const res = await route.fetch()
      const body = (await res.json()) as { item: { evidence?: Array<{ ref: string; label: string }> } }
      body.item.evidence = [...(body.item.evidence ?? []), { ref: `ticket:${TICKET}`, label: TICKET }]
      await route.fulfill({ response: res, json: body })
    },
  )
  const posted: string[] = []
  const held: { release?: () => Promise<void> } = {}
  await page.route(`**/api/dispatch/tickets/${TICKET}/comments`, async (route) => {
    const sent = route.request().postDataJSON() as { opId: string; body: string }
    posted.push(sent.body)
    const reply = () => route.fulfill({ status: 200, json: { receipt: { opId: sent.opId, intent: 'ticket.comment', status: 'done' } } })
    if (posted.length === 1) held.release = reply
    else await reply()
  })
  budget(4)
  await page.goto(`/decisions?item=${encodeURIComponent(q.ref)}`)
  const item = page.locator(`[data-inbox-item="${q.ref}"]`)
  await item.locator('[data-inbox-comment-open]').click()
  await item.locator('[data-inbox-comment-input]').fill('the first')
  await item.locator('[data-inbox-comment-send]').click()
  await expect.poll(() => !!held.release, { timeout: STEP_MS, message: 'the first comment is out' }).toBe(true)
  await expect(item.locator('[data-inbox-comment]')).toHaveCount(0)

  // The second, written while the first is out: its Send waits, and its draft stays.
  budget(4)
  await item.locator('[data-inbox-comment-open]').click()
  const input = item.locator('[data-inbox-comment-input]')
  await input.fill('the second')
  await expect(item.locator('[data-inbox-comment-send]')).toBeDisabled()
  await expect(input).toHaveValue('the second')
  // The first back: the second goes, once, with its own words.
  await held.release!()
  await expect(item.locator('[data-inbox-comment-send]')).toBeEnabled()
  await expect(input).toHaveValue('the second')
  await item.locator('[data-inbox-comment-send]').click()
  await expect(item.locator('[data-inbox-comment]')).toHaveCount(0)
  await expect.poll(() => posted, { timeout: STEP_MS }).toEqual(['the first', 'the second'])
})
