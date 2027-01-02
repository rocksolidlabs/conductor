import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { brakemanServer } from './brakeman-server'
import type { Page } from '@playwright/test'
import { expect, showView, standingRoute, test, type Api, type Run, type RunTask } from './fixtures'
import { freeProjectKey, makeProject, makeTicket, opOf } from './dispatch-helpers'
import { runUntil } from './decisions-helpers'
import { onLine } from './line'
import { git } from './server'

// Start on a ticket (#1333): a ticket whose plan is approved, one press, and the builder and the checker both begin, with no saved crew;
// either is changed before the press; and a ticket with no plan has one written, to change and approve. What decides is the run as the server holds
// it: its members' agents and its tasks' attempts. Every wait is on a state that holds once it is reached.

const runs: string[] = []
const sessions: string[] = []

test.beforeEach(async ({ page }) => {
  await standingRoute(page.context())
})
test.afterEach(async ({ api }) => {
  for (const id of runs.splice(0)) await api.stopRun(id)
  for (const id of sessions.splice(0)) await api.stopSession(id)
})

/** Raises the test's timeout by a long wait's own cap, as the wait is about to be made (docs/flaky-tests.md). */
function budget(ms: number): number {
  const info = test.info()
  info.setTimeout(info.timeout + ms)
  return ms
}

/** The run a press of Start made, which the press opens (#1358): its page's address names it once the server holds it. */
async function opened(page: Page): Promise<string> {
  await expect(page).toHaveURL(/\/runs\/[^/]+$/, { timeout: budget(130_000) })
  return decodeURIComponent(new URL(page.url()).pathname.split('/').pop()!)
}

type Ready = { builder: string; checker: string; checks?: Array<{ id: string; argv: string[] }> }

/** A plan of the ready-made crew, approved: no saved crew is made. */
async function approvedPlan(api: Api, key: string, ticket: string, ready: Ready, n = 1): Promise<string> {
  const { plan } = await api.ok<{ plan: { id: string; rev: number } }>('POST', `/api/dispatch/tickets/${ticket}/plans`, { opId: opOf(key, `r${n}`), ready, constraints: 'No new dependency.' })
  await api.ok('POST', `/api/dispatch/plans/${plan.id}/approve`, { opId: opOf(key, `a${n}`), expectedRev: plan.rev })
  return plan.id
}

/** The run's task, as the server holds it. */
const taskOf = (r: Run, id: string): RunTask => r.tasks!.find((t) => t.id === id)!
const allDone = (r: Run) => !!r.tasks?.length && r.tasks.every((t) => t.state === 'succeeded')

type Plans = { plans: Array<{ id: string; n: number; basedOn?: string; state: string }> }

test('a ticket with an approved plan: one press, the builder and the checker begin, and the ticket shows how it ended', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STA')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'Start me', acceptance: '- It starts.\n- It ends.' })
  await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker-cli', checks: [{ id: 'there', argv: ['test', '-f', 'stub-builder.txt'] }] })

  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  await expect(start).toHaveAttribute('data-start-state', 'ready', { timeout: 30_000 })
  await expect(start.getByRole('combobox', { name: 'Who builds' })).toContainText('Worker')
  await expect(start.getByRole('combobox', { name: 'Who checks' })).toContainText('OpenAI')
  await start.locator('[data-start-press]').click()

  // No dialog stands between the press and the run, whose page the press opens.
  const run = await opened(page)
  runs.push(run)
  expect((await api.run(run)).members.map((m) => [m.name, m.agentId])).toEqual([['builder', 'worker'], ['checker', 'worker-cli']])

  // Both begin: an attempt of each task, the check's only once the work is submitted.
  await expect
    .poll(async () => (await api.run(run)).tasks?.filter((t) => t.attempts > 0).map((t) => t.id), { timeout: budget(120_000) })
    .toEqual(['build', 'check'])
  const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
  expect(plans, 'the plan launched as it was approved').toHaveLength(1)

  // The end: the checker found the second line not met, the builder mended it, and the ticket shows the change, its check and each line.
  const done = await runUntil(api, run, allDone, 'the build and its check succeed')
  expect([taskOf(done, 'build').attempts, taskOf(done, 'check').attempts]).toEqual([2, 2])
  await page.goto(`/dispatch/${key}/1`)
  await expect(start.locator('[data-start-ended]')).toContainText('Succeeded · 2 of 2 done', { timeout: 30_000 })
  await expect(start.getByRole('button', { name: 'Start again' })).toBeEnabled()
  await start.locator('[data-start-result]').click()
  await expect(page.locator('#ticket-runs')).toBeFocused()
  const end = page.locator(`[data-candidates-run="${run}"]`)
  const change = end.locator('[data-candidate="build/2"]')
  await expect(change).toHaveAttribute('data-candidate-commit', taskOf(done, 'build').result!.commit!, { timeout: 30_000 })
  await expect(change.locator('[data-candidate-review]')).toBeVisible()
  await expect(change.locator('[data-receipt="check:there:1"]')).toHaveAttribute('data-receipt-state', 'passed')
  await expect(end.locator('[data-candidate="check/1"] [data-candidate-lines-count]')).toHaveText('1 of 2 done lines met')
  const verdict = end.locator('[data-candidate="check/2"]')
  await expect(verdict.locator('[data-candidate-verdict]')).toHaveText('approved')
  await expect(verdict.locator('[data-done-line][data-done-line-met="true"]')).toHaveText([/1\. It starts\.\s*tried in attempt 2/, /2\. It ends\.\s*tried in attempt 2/])
  // What it took, as the engine counted it: the stubs keep no count of tokens of their own.
  await expect(page.locator(`[data-run-card="${run}"] [data-run-used]`)).toHaveText(/^took .+ of processor, \d+(\.\d)? [GM]B RAM,.* the tokens of \d+ sessions not known$/)

  // The run's page says how each test went that ran beside the check, and names the ticket that holds the run.
  await page.goto(`/runs/${run}?view=tasks&task=build`)
  await expect(page.locator('[data-result-test="there"]')).toHaveText(/^\s*there passed\s*$/, { timeout: 30_000 })
  await expect(page.locator('[data-task-review]')).toHaveText(`Review on ${ticket}`)
  await expect(page.locator('[data-task-review-unlinked]')).toHaveCount(0)
})

test('a remark that breaks no line does not send the work back', async ({ page }) => {
  budget(240_000)
  const srv = await brakemanServer({ name: 'start-remark', enabled: false, agents: [{ id: 'remarks', from: 'worker-cli', env: { STUB_REVIEW_REMARK: '1' } }] })
  try {
    await makeProject(srv.api, 'RMK')
    const ticket = await makeTicket(srv.api, 'RMK', '1', { title: 'Remark on me', acceptance: '- It holds.' })
    await approvedPlan(srv.api, 'RMK', ticket, { builder: 'worker', checker: 'remarks' })
    await srv.open(page, '/dispatch/RMK/1')
    await page.locator('[data-start-press]').click()
    const run = await opened(page)
    try {
      // The stub asks for changes over the remark first, which is refused, then approves with it.
      const done = await runUntil(srv.api, run, allDone, 'the build and its check succeed')
      expect([taskOf(done, 'build').attempts, taskOf(done, 'check').attempts]).toEqual([1, 1])
      await srv.open(page, '/dispatch/RMK/1')
      const verdict = page.locator(`[data-candidates-run="${run}"] [data-candidate="check/1"]`)
      await expect(verdict.locator('[data-candidate-verdict]')).toHaveText('approved', { timeout: 30_000 })
      await expect(verdict.locator('[data-done-line="1"]')).toHaveAttribute('data-done-line-met', 'true')
      await verdict.locator('[data-candidate-findings-open]').click()
      await expect(verdict.locator('[data-candidate-finding-message]')).toHaveText('a shorter name reads better')
    } finally {
      await srv.api.stopRun(run)
    }
  } finally {
    await srv.stop()
  }
})

test('the checker changed before the press: the same plan with that agent, approved and started by the one press', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STB')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'Start me with another' })
  const first = await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker' })

  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  await expect(start).toHaveAttribute('data-start-state', 'ready', { timeout: 30_000 })
  await expect(start.locator('[data-start-vendor]')).toContainText('A fresh session of')
  await start.getByRole('combobox', { name: 'Who checks' }).click()
  await page.getByRole('option', { name: /^Worker, CLI/ }).click()
  await expect(start.locator('[data-start-checker]')).toHaveAttribute('data-start-checker', 'worker-cli')
  await start.locator('[data-start-press]').click()

  const run = await opened(page)
  runs.push(run)
  expect((await api.run(run)).members.map((m) => [m.name, m.agentId])).toEqual([['builder', 'worker'], ['checker', 'worker-cli']])
  const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
  expect(plans.map((p) => [p.n, p.state, p.basedOn ?? ''])).toEqual([[2, 'approved', first], [1, 'superseded', '']])
  const { plan } = await api.ok<{ plan: { body: { constraints: string } } }>('GET', `/api/dispatch/plans/${plans[0]!.id}`)
  expect(plan.body.constraints).toBe('No new dependency.')
})

test("the plan's own dialog still makes a plan of the ready-made crew; proposed, one press approves and starts it with the checker chosen", async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STC')
  await makeProject(api, key)
  await makeTicket(api, key, '1', { title: 'No plan yet' })
  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  await expect(start.locator('[data-start-plans]')).toContainText('No plan yet', { timeout: 30_000 })
  await expect(start.locator('[data-start-press]')).toBeEnabled()

  await page.locator('[data-plan-section] [data-plan-propose]').first().click()
  const propose = page.locator('[data-plan-propose-dialog]')
  await propose.locator('[data-plan-propose-crew]').click()
  await page.getByRole('option', { name: /A builder and a checker/ }).click()
  await propose.locator('[data-plan-propose-submit]').click()
  await expect(propose).toBeHidden({ timeout: 30_000 })
  const press = start.getByRole('button', { name: 'Approve and start' })
  await expect(press).toBeEnabled({ timeout: 30_000 })
  await start.getByRole('combobox', { name: 'Who builds' }).click()
  await page.getByRole('option', { name: 'Worker (e2e stub)' }).click()
  await start.getByRole('combobox', { name: 'Who checks' }).click()
  await page.getByRole('option', { name: /^Worker, CLI/ }).click()
  await press.click()
  const run = await opened(page)
  runs.push(run)
  expect((await api.run(run)).members.map((m) => [m.name, m.agentId])).toEqual([['builder', 'worker'], ['checker', 'worker-cli']])
  const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${key}-1/plans`)
  expect(plans.filter((p) => p.state === 'approved').map((p) => p.n)).toEqual([2])
})

test('Start waits for what it needs to know, and a read that fails says so and is tried again', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STW')
  await makeProject(api, key)
  await makeTicket(api, key, '1', { title: 'Wait for it' })
  let fails = true
  let answer!: () => void
  const held = new Promise<void>((resolve) => (answer = resolve))
  await page.route(`**/api/dispatch/tickets/${key}-1/start`, async (route) => {
    if (fails) return route.fulfill({ status: 500, json: { error: { code: 'store_failed', message: 'the disk is away' } } })
    await held
    await route.fallback()
  })
  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  const why = start.locator('[data-start-why]')
  await expect(why).toContainText('could not be read: the disk is away', { timeout: 30_000 })
  await expect(start.locator('[data-start-press]')).toBeDisabled()
  fails = false
  await why.getByRole('button', { name: 'Try again' }).click()
  await expect(why).toContainText('Reading who builds and who checks')
  await expect(start.locator('[data-start-press]')).toBeDisabled()
  answer()
  await expect(start.locator('[data-start-press]')).toBeEnabled({ timeout: 30_000 })
  await expect(why).toHaveCount(0)
})

test('a ticket changed after the page showed it stops the start, which says so', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STX')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'Seen like this', acceptance: '- It starts.' })
  await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker-cli' })
  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  await expect(start).toHaveAttribute('data-start-state', 'ready', { timeout: 30_000 })
  // Another checker is chosen, so the press proposes, approves and launches: the ticket is changed as the proposal is on its way.
  await start.getByRole('combobox', { name: 'Who checks' }).click()
  await page.getByRole('option', { name: 'Worker (e2e stub)' }).click()
  await page.route(`**/api/dispatch/tickets/${ticket}/plans`, async (route) => {
    if (route.request().method() !== 'POST') return route.fallback()
    const answered = await route.fetch()
    await api.ok('POST', `/api/dispatch/tickets/${ticket}/edit`, { opId: opOf(key, 'e1'), set: { title: 'Changed meanwhile' } })
    // The page shows the change before the approval is sent: the approval is still of what was pressed on.
    await expect(page.getByRole('heading', { name: 'Changed meanwhile' })).toBeVisible({ timeout: 30_000 })
    await route.fulfill({ response: answered })
  })
  await start.locator('[data-start-press]').click()
  await expect(start.locator('[data-start-error]')).toContainText('The ticket was changed', { timeout: budget(40_000) })
  const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
  expect(plans.map((p) => [p.n, p.state])).toEqual([[2, 'proposed'], [1, 'approved']])
  await expect(start.locator('[data-start-run]')).toHaveCount(0)
})

test("a press while the ticket's crew is at work, on a page that has not heard of it, opens that crew and starts no other", async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STY')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'One crew' })
  const plan = await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker-cli' })
  await page.route('**/api/events*', (route) => route.abort())
  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  await expect(start).toHaveAttribute('data-start-state', 'ready', { timeout: 30_000 })
  // Another tab's press.
  const { run } = await api.ok<{ run: { id: string } }>('POST', `/api/dispatch/tickets/${ticket}/launch`, { opId: opOf(key, 'l1'), plan })
  runs.push(run.id)
  await start.locator('[data-start-press]').click()
  await expect(page).toHaveURL(new RegExp(`/runs/${run.id}$`), { timeout: budget(60_000) })
  const all = await api.ok<{ runs: Array<{ ticket?: { key: string } }> }>('GET', '/api/runs')
  expect(all.runs.filter((r) => r.ticket?.key === ticket)).toHaveLength(1)
})

// The other doors to a launch (a follow-up's button, the palette's row, ?launch=approved) lead a builder-and-checker plan to Start, which
// knows the crew at work: none opens the launch dialog, which would start a second run beside it (#1358, the review's finding).
// The crew stays at work while the page is read: its builder's attempt waits while the spec holds it (STUB_ATTEMPT_HOLD). A crew of the
// plain worker ends by itself within the minute, and Start then says how it ended in place of its run.
test("with the ticket's crew at work, the launch asked for by the page's address goes to Start and opens no dialog", async ({ page }) => {
  budget(240_000)
  const dir = mkdtempSync(join(tmpdir(), 'conductor-e2e-start-door-'))
  const hold = join(dir, 'hold')
  const srv = await brakemanServer({ name: 'start-one-door', enabled: false, agents: [{ id: 'held', from: 'worker-cli', env: { STUB_ATTEMPT_HOLD: hold } }] })
  try {
    await makeProject(srv.api, 'STD')
    const ticket = await makeTicket(srv.api, 'STD', '1', { title: 'One door' })
    const plan = await approvedPlan(srv.api, 'STD', ticket, { builder: 'held', checker: 'worker-cli' })
    writeFileSync(hold, '')
    const { run } = await srv.api.ok<{ run: { id: string } }>('POST', `/api/dispatch/tickets/${ticket}/launch`, { opId: opOf('STD', 'l1'), plan })
    try {
      await srv.open(page, '/dispatch/STD/1?launch=approved')
      const start = page.locator('[data-start]')
      await expect(start).toHaveAttribute('data-start-state', 'running', { timeout: 30_000 })
      // The query is dropped once the page has acted on it: from then on, Start has the focus and no dialog is open.
      await expect(page).not.toHaveURL(/launch=approved/, { timeout: 30_000 })
      await expect(start).toBeFocused({ timeout: 30_000 })
      await expect(page.locator('[data-launch-dialog]')).toHaveCount(0)
      await expect(start.locator(`[data-start-run="${run.id}"]`)).toBeVisible()
      const all = await srv.api.ok<{ runs: Array<{ ticket?: { key: string } }> }>('GET', '/api/runs')
      expect(all.runs.filter((r) => r.ticket?.key === ticket)).toHaveLength(1)
    } finally {
      rmSync(hold, { force: true })
      await srv.api.stopRun(run.id)
    }
  } finally {
    await srv.stop()
    rmSync(dir, { recursive: true, force: true })
  }
})

// Its plan's body not read, the launch dialog says so and launches nothing, as for any plan; read again, a pair leaves the dialog for
// Start: the dialog never launches one (#1358, the look at the fix).
test("with the ticket's crew at work and its plan unreadable at first, the launch dialog launches nothing and hands a pair to Start once it is read", async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STU')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'One door, shut' })
  const plan = await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker-cli' })
  const { run } = await api.ok<{ run: { id: string } }>('POST', `/api/dispatch/tickets/${ticket}/launch`, { opId: opOf(key, 'l1'), plan })
  runs.push(run.id)
  const body = new RegExp(`/api/dispatch/plans/${plan}$`)
  await page.route(body, (route) => route.fulfill({ status: 500, json: { error: { code: 'store_failed', message: "Dispatch's store failed; see the server's log" } } }))
  await page.goto(`/dispatch/${key}/1?launch=approved`)
  const dialog = page.locator('[data-launch-dialog]')
  await expect(dialog.locator('[data-launch-body-error]')).toBeVisible({ timeout: 30_000 })
  await expect(dialog.locator('[data-launch-confirm]')).toBeDisabled()
  // Read again once it can be: each press reads once, so it is pressed until the read that succeeds closes the dialog.
  await page.unroute(body)
  await expect(async () => {
    // The button goes with the dialog: a press that finds it gone is no failure.
    await dialog.locator('[data-launch-body-retry]').click({ timeout: 1_000 }).catch(() => {})
    await expect(dialog).toBeHidden({ timeout: 2_000 })
  }).toPass({ timeout: 30_000 })
  await expect(page.locator('[data-start]')).toBeFocused({ timeout: 30_000 })
  const all = await api.ok<{ runs: Array<{ ticket?: { key: string } }> }>('GET', '/api/runs')
  expect(all.runs.filter((r) => r.ticket?.key === ticket)).toHaveLength(1)
})

// A crew formed from a session (done line 6): the page offers its ticket, a person approves and starts it as any other, and the session is
// told by one line each time, which its Activity shows as typed.
test('an agent hands work to a crew: the offer opens its ticket, a person approves and starts it, and the session is told', async ({ page, api }) => {
  const s = await api.ok<{ id: string; name: string }>('POST', '/api/sessions', { agentId: 'claude', name: 'e2e forms a crew' })
  sessions.push(s.id)
  // The offer is an event, which a page hears once its stream is open.
  const streamed = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/events')
  await page.goto(`/sessions/${s.id}`)
  await streamed

  const formed = await api.ok<{ ticket: string; project: string; builder: string }>('POST', `/api/sessions/${s.id}/crew`, {
    title: 'Ship /v1/users', wanted: 'The route and its tests.', doneLines: ['GET /v1/users answers'], builder: 'worker', checker: 'worker-cli',
  })
  const offer = onLine(page, `planned ${formed.ticket} for a crew`)
  await expect(offer).toContainText('Nothing starts before you approve its plan.')
  await page.locator('[data-line="page"]').getByRole('button', { name: 'Open', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/dispatch/${formed.ticket.replace('-', '/')}$`))

  const start = page.locator('[data-start]')
  // Start names the plan's own agents, and one press approves and starts it.
  await expect(start.locator('[data-start-builder]')).toHaveAttribute('data-start-builder', 'worker', { timeout: 30_000 })
  await expect(start.locator('[data-start-checker]')).toHaveAttribute('data-start-checker', 'worker-cli')
  await expect(start.locator('[data-start-run]')).toHaveCount(0)
  await start.getByRole('button', { name: 'Approve and start' }).click()
  const run = await opened(page)
  runs.push(run)
  expect((await api.run(run)).members.map((m) => [m.name, m.agentId])).toEqual([['builder', 'worker'], ['checker', 'worker-cli']])

  await page.goto(`/sessions/${s.id}`)
  await showView(page, 'activity')
  const activity = page.locator('[data-inspector]')
  // One line once the run has started and one when it ends, and neither names a file to read (#1358).
  await expect(activity).toContainText(`Conductor: ${formed.ticket} started: a builder and a checker are at work`, { timeout: budget(30_000) })
  await runUntil(api, run, allDone, 'the crew ends its work')
  await expect(activity).toContainText(new RegExp(`Conductor: ${formed.ticket} ended: run \\w+`), { timeout: budget(60_000) })
  await expect(activity).not.toContainText('.conductor/')
})

// The plan step and the project's rules (done lines 2 and 3), each test on a server of its own (brakeman-server.ts): the stub writes the
// plan the test gives it, once its gate is open.

/** The brief of a plan request: the draft of `ticket`'s plan, its one check leaving `mark` behind when it is run. */
const planBrief = (ticket: string, mark: string) => ({
  schema: 'brakeman.brief/1',
  title: `A plan for ${ticket}`,
  summary: 'Read from the project.',
  items: [
    {
      kind: 'draft_plan/1',
      ticket: `ticket:${ticket}`,
      acceptance: '- The drafted line holds.',
      leftOut: 'Everything else.',
      approach: 'One small file.',
      questions: ['Not needed?', 'Which colour?'],
      setup: [{ id: 'ready', argv: ['true'] }],
      builds: [{ id: 'compile', argv: ['true', 'drafted'] }],
      checks: [{ id: 'mark', argv: ['touch', mark] }],
    },
  ],
})
type Ticket = { ticket: { acceptance: string; title: string } }
type PlanBody = { plan: { body: { constraints: string; crew: { tasks: Array<{ besideTests?: boolean; checks?: Array<{ id: string; argv: string[]; builds?: boolean }>; setup?: Array<{ id: string; argv: string[] }> }> } } } }

/** A ticket's plan requests, newest first, as the server holds them. */
const plansAsked = (api: Api, ticket: string) =>
  api.ok<{ requests: Array<{ id: string; state: string; planner?: string }> }>('GET', `/api/brakeman/requests?kind=plan&about=ticket:${ticket}`).then((r) => r.requests)

test('with no plan, Start has Brakeman write one: changed and approved, it is the ticket and its run, and nothing ran before', async ({ page }) => {
  budget(240_000)
  const srv = await brakemanServer({ name: 'start-plan' })
  try {
    writeFileSync(join(srv.repo, 'AGENTS.md'), 'Be brief.\n')
    await makeProject(srv.api, 'PLN')
    const own = '* A person wrote **this**.\n\n  And this.'
    const ticket = await makeTicket(srv.api, 'PLN', '1', { title: 'Plan me', acceptance: own })
    const mark = join(srv.root, 'check-ran')
    srv.setBrief(planBrief(ticket, mark))
    await srv.open(page, '/dispatch/PLN/1')
    const start = page.locator('[data-start]')
    await start.locator('[data-start-press]').click()

    // It is being planned, and still is after a reload; the project has its rules, so nothing was offered.
    await expect(start.locator('[data-start-planning]')).toContainText('Brakeman', { timeout: 30_000 })
    await page.reload()
    await expect(start.locator('[data-start-planning]')).toContainText('Brakeman', { timeout: 30_000 })
    expect(await plansAsked(srv.api, ticket)).toHaveLength(1)
    srv.openGate()

    // The plan, every part of it to change; the person's lines are first, as they wrote them.
    const draft = start.locator('[data-start-draft]')
    await expect(draft).toBeVisible({ timeout: 90_000 })
    const done = draft.locator('[data-start-draft-acceptance] textarea, textarea[data-start-draft-acceptance]')
    await expect(done).toHaveValue(`${own}\n- The drafted line holds.`)
    await done.fill(`${own}\n- The changed line holds.`)
    await draft.getByRole('textbox', { name: 'Approach' }).fill('Two small files.')
    await draft.getByRole('textbox', { name: 'Left out' }).fill('The rest.')
    await draft.getByRole('button', { name: 'Remove the question' }).first().click()
    await draft.getByRole('textbox', { name: 'Which colour?' }).fill('Green.')
    await draft.getByRole('textbox', { name: 'Setup' }).fill('true "one word"')
    await expect(draft.getByRole('textbox', { name: 'Build' })).toHaveValue('true drafted')
    await draft.getByRole('textbox', { name: 'Build' }).fill('true built')
    await draft.getByRole('textbox', { name: 'Tests' }).fill(`touch ${mark}\ntrue "&& false"`)

    // Nothing is written, built or run before the approval.
    expect((await srv.api.ok<Ticket>('GET', `/api/dispatch/tickets/${ticket}`)).ticket.acceptance).toBe(own)
    expect((await srv.api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)).plans).toEqual([])
    expect(existsSync(mark)).toBe(false)

    await start.getByRole('combobox', { name: 'Who builds' }).click()
    await page.getByRole('option', { name: 'Worker (e2e stub)' }).click()
    await start.getByRole('combobox', { name: 'Who checks' }).click()
    await page.getByRole('option', { name: /^Worker, CLI/ }).click()
    await draft.locator('[data-start-approve]').click()
    const run = await opened(page)
    try {
      expect((await srv.api.run(run)).members.map((m) => [m.name, m.agentId])).toEqual([['builder', 'worker'], ['checker', 'worker-cli']])
      expect((await srv.api.ok<Ticket>('GET', `/api/dispatch/tickets/${ticket}`)).ticket.acceptance).toBe(`${own}\n- The changed line holds.`)
      const { plans } = await srv.api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
      expect(plans.map((p) => [p.n, p.state])).toEqual([[1, 'approved']])
      const { body } = (await srv.api.ok<PlanBody>('GET', `/api/dispatch/plans/${plans[0]!.id}`)).plan
      expect(body.constraints).toBe('### Left out\n\nThe rest.\n\n### Approach\n\nTwo small files.\n\n### Questions\n\n- Which colour?\n  Answer: Green.')
      expect(JSON.stringify(body.crew)).toContain('["true","one word"]')
      expect(body.crew.tasks.map((t) => [t.besideTests, t.checks?.map((c) => c.builds)])).toEqual([[undefined, [true, undefined, undefined]], [true, undefined]])
      expect(JSON.stringify(body.crew), 'a command is its words, never a shell line').toContain('["true","&& false"]')
    } finally {
      await srv.api.stopRun(run)
    }

    // Its plan withdrawn on the open page, the draft there has its own commands again.
    await srv.open(page, '/dispatch/PLN/1')
    await expect(start).toHaveAttribute('data-start-plan', '1', { timeout: 30_000 })
    await page.locator('[data-plan-featured] [data-plan-withdraw]').click()
    await expect(draft.getByRole('textbox', { name: 'Build' })).toHaveValue('true drafted')
  } finally {
    await srv.stop()
  }
})

// A folder with git and nothing else (#1503): no commit, no server, no CI of its own. What was found is shown once, to correct; a file that
// git does not keep comes along once it is named; and the next ticket says whose commands these are.
test('a folder with git and nothing else: its commands and files are shown once, its first commit is made, the next ticket has them, and a wrong one is corrected where Start stands', async ({ page }) => {
  budget(300_000)
  const srv = await brakemanServer({ name: 'start-folder' })
  try {
    const shop = join(srv.root, 'shop')
    mkdirSync(join(shop, 'web'), { recursive: true })
    const files = { 'AGENTS.md': 'Be brief.\n', '.gitignore': '*.local\n', 'web/page.txt': 'a page\n', '.env': 'KEY=1\n', 'app.local': 'x\n' }
    for (const [name, text] of Object.entries(files)) writeFileSync(join(shop, name), text)
    git(shop, 'init', '-q')
    git(shop, 'config', 'user.name', 'conductor-e2e')
    git(shop, 'config', 'user.email', 'e2e@conductor.invalid')
    await srv.api.ok('POST', '/api/dispatch/projects', { opId: opOf('SHOP', 'p'), key: 'SHOP', name: 'Shop', cwd: shop })
    for (const n of ['1', '2']) await makeTicket(srv.api, 'SHOP', n, { title: `Change ${n}` })
    const planned = (ticket: string) => {
      const b = planBrief(ticket, join(srv.root, 'check-ran'))
      srv.setBrief({ ...b, items: [{ ...b.items[0], questions: [], ci: ['the load test'] }] })
    }
    planned('SHOP-1')
    srv.openGate()
    await srv.open(page, '/dispatch/SHOP/1')
    const start = page.locator('[data-start]')
    const draft = start.locator('[data-start-draft]')
    const box = (name: string) => draft.getByRole('textbox', { name })
    await start.locator('[data-start-press]').click()
    await expect(draft).toBeVisible({ timeout: 90_000 })
    await expect(draft.locator('[data-start-draft-first-commit]')).toBeVisible()
    await expect(box('Left to your CI')).toHaveValue('the load test')

    // A line that only a shell reads is refused in words, before the press.
    await box('Tests').fill('cd web && npm ci && npm test')
    await expect(draft.locator('[data-start-draft-problem]')).toContainText('needs a shell')
    await expect(draft.locator('[data-start-approve]')).toBeDisabled()
    const tests = 'cd web && test -f page.txt\ntest -f .env\ntest -f app.local'
    await box('Tests').fill(tests)
    for (const name of ['.env', 'app.local']) await draft.locator(`[data-start-draft-offered="${name}"]`).click()
    await expect(box("Files git doesn't keep")).toHaveValue('.env\napp.local')
    await expect(draft.locator('[data-start-draft-offered]')).toHaveCount(0)
    const choose = async () => {
      await start.getByRole('combobox', { name: 'Who builds' }).click()
      await page.getByRole('option', { name: 'Worker (e2e stub)' }).click()
      await start.getByRole('combobox', { name: 'Who checks' }).click()
      await page.getByRole('option', { name: /^Worker, CLI/ }).click()
    }
    await choose()
    // Two presses whose launch is lost, and a third: one revision, and the one launch.
    const launches: string[] = []
    const starts = '**/api/dispatch/plans/*/start'
    await page.route(starts, (r) => (launches.push(`${r.request().url()} ${r.request().postDataJSON().opId}`), launches.length > 4 ? r.continue() : r.abort()))
    for (const n of [2, 4]) {
      await draft.locator('[data-start-approve]').click()
      await expect(start.locator('[data-start-error]')).toContainText('press Start again')
      expect(launches).toHaveLength(n)
    }
    await draft.locator('[data-start-approve]').click()
    const run = await opened(page)
    await page.unroute(starts)
    expect(new Set(launches).size).toBe(1)
    try {
      // The tests pass in a fresh folder, so the files are there; the first commit holds neither.
      await runUntil(srv.api, run, allDone, 'the build and its check succeed')
      expect(git(shop, 'ls-tree', '-r', '--name-only', 'HEAD').trim().split('\n')).toEqual(['.gitignore', 'AGENTS.md', 'web/page.txt'])
      await srv.open(page, `/runs/${run}?view=tasks&task=build`)
      await expect(page.locator('[data-result-test]')).toHaveText([/passed/, /passed/, /passed/], { timeout: 30_000 })
      await expect(page.locator('[data-result-ci]')).toHaveText("Left to the project's CI, not run here: the load test.")
    } finally {
      await srv.api.stopRun(run)
    }

    planned('SHOP-2')
    await srv.open(page, '/dispatch/SHOP/2')
    await start.locator('[data-start-press]').click()
    await expect(draft.locator('[data-start-draft-before]')).toContainText('Setup, build, tests and files, as in SHOP-1. Left to your CI: the load test.', { timeout: 90_000 })
    await expect(box('Tests')).toHaveCount(0)
    await expect(draft.locator('[data-start-draft-first-commit]')).toHaveCount(0)
    await expect(draft.locator('[data-start-approve]')).toBeEnabled()

    // They are corrected on the other ticket while this page is open: the press starts nothing, says so, and shows what they are now.
    const [first] = (await srv.api.ok<Plans>('GET', '/api/dispatch/tickets/SHOP-1/plans')).plans
    const { ready } = (await srv.api.ok<{ plan: { body: { ready: Ready } } }>('GET', `/api/dispatch/plans/${first!.id}`)).plan.body
    await approvedPlan(srv.api, 'SHOP', 'SHOP-1', { ...ready, checks: [{ id: 'check-1', argv: ['test', '-f', '.env'] }] }, 2)
    await draft.locator('[data-start-approve]').click()
    await expect(start.locator('[data-start-error]')).toContainText('commands and files were changed')
    expect((await srv.api.ok<Plans>('GET', '/api/dispatch/tickets/SHOP-2/plans')).plans).toEqual([])
    await draft.locator('[data-start-draft-change]').click()
    await expect(box('Tests')).toHaveValue('test -f .env')
    await box('Tests').fill(tests)
    // Once more: what the person wrote here is theirs, and stops nothing.
    await approvedPlan(srv.api, 'SHOP', 'SHOP-1', ready, 3)

    // A setup that cannot run here stops the crew. It is corrected beside Start, and the rest of the plan stays as it was approved.
    await box('Setup').fill('no-such-tool')
    await choose()
    await draft.locator('[data-start-approve]').click()
    const wrong = await opened(page)
    await runUntil(srv.api, wrong, (r) => !!r.paused, 'the setup fails')
    await srv.api.stopRun(wrong)
    await srv.open(page, '/dispatch/SHOP/2')
    await start.locator('[data-start-change]').click()
    const own = start.locator('[data-start-commands]')
    await expect(own.getByRole('textbox', { name: 'Tests' })).toHaveValue(tests)
    await expect(own.getByRole('textbox', { name: "Files git doesn't keep" })).toHaveValue('.env\napp.local')
    await own.getByRole('textbox', { name: 'Setup' }).fill('true && true')
    await expect(own.locator('[data-start-problem]')).toContainText('needs a shell')
    await expect(own.locator('[data-start-press]')).toBeDisabled()
    await own.getByRole('textbox', { name: 'Setup' }).fill('true')
    await own.locator('[data-start-press]').click()
    await expect(page).not.toHaveURL(new RegExp(wrong))
    const right = await opened(page)
    try {
      await runUntil(srv.api, right, allDone, 'the build and its check succeed with the setup corrected')
      const { plans } = await srv.api.ok<{ plans: Array<{ id: string; n: number; state: string }> }>('GET', '/api/dispatch/tickets/SHOP-2/plans')
      expect(plans.map((p) => [p.n, p.state])).toEqual([[2, 'approved'], [1, 'superseded']])
      const [now, was] = await Promise.all(plans.map((p) => srv.api.ok<{ plan: { body: { constraints: string; ready: object } } }>('GET', `/api/dispatch/plans/${p.id}`)))
      expect(now!.plan.body.constraints).toBe(was!.plan.body.constraints)
      expect(now!.plan.body.ready).toEqual({ ...was!.plan.body.ready, setup: [{ id: 'setup-1', argv: ['true'] }] })
    } finally {
      await srv.api.stopRun(right)
    }
  } finally {
    await srv.stop()
  }
})

test('a very big ticket: Start proposes how to split it; split, each piece is a ticket under it and the first is started; kept whole, its own plan shows', async ({ page }) => {
  budget(240_000)
  const srv = await brakemanServer({ name: 'start-split' })
  try {
    writeFileSync(join(srv.repo, 'AGENTS.md'), 'Be brief.\n')
    await makeProject(srv.api, 'BIG')
    const ticket = await makeTicket(srv.api, 'BIG', '1', { title: 'A new billing page' })
    const brief = planBrief(ticket, join(srv.root, 'check-ran'))
    const piece = (title: string, blocks: number[] = []) => ({ kind: 'draft_ticket/1', project: 'BIG', title, description: `${title}, by itself.`, acceptance: `- ${title} works.`, blocks })
    srv.setBrief({ ...brief, items: [...brief.items, piece('The invoices', [2]), piece('The payments')] })
    srv.openGate()
    await srv.open(page, '/dispatch/BIG/1')
    const start = page.locator('[data-start]')
    await start.locator('[data-start-press]').click()

    const split = start.locator('[data-start-split]')
    await expect(split).toContainText('It could be 2 smaller ones', { timeout: 90_000 })
    await expect(split.locator('[data-start-part]')).toHaveText([/The invoices\s*The invoices, by itself\./, /The payments\s*The payments, by itself\./])
    const piece1 = await split.locator('[data-start-part]').first().boundingBox()
    expect(piece1!.height, 'a piece takes no more than its two lines, so that a phone shows the press below them').toBeLessThan(60)
    const children = page.locator('[data-ticket-children]')
    await expect(children).toHaveAttribute('data-count', '0')

    // Kept whole, the plan is the ticket's own, with the way back.
    await split.locator('[data-start-whole]').click()
    await expect(start.getByRole('textbox', { name: 'Done lines' })).toHaveValue('- The drafted line holds.')
    await expect(start.locator('[data-start-approve]')).toBeEnabled()
    await start.locator('[data-start-split-instead]').click()

    await split.getByRole('button', { name: 'Split it into 2 tickets' }).click()
    await expect(split.locator('[data-start-part]')).toHaveText([/BIG-2\s*The invoices/, /BIG-3\s*The payments/], { timeout: 30_000 })
    await expect(children.locator('[data-child]')).toHaveText([/BIG-2\s*The invoices/, /BIG-3\s*The payments/], { timeout: 30_000 })
    const { ticket: second } = await srv.api.ok<Ticket>('GET', '/api/dispatch/tickets/BIG-3')
    expect(second.acceptance).toBe('- The payments works.')

    // The next piece is started from here: its own plan is asked for as its page opens.
    srv.setBrief(planBrief('BIG-2', join(srv.root, 'check-ran')))
    await split.getByRole('button', { name: 'Start BIG-2' }).click()
    await expect(page).toHaveURL(/\/dispatch\/BIG\/2$/)
    await expect(start.getByRole('textbox', { name: 'Done lines' })).toHaveValue('- The invoices works.\n- The drafted line holds.', { timeout: 90_000 })
    expect(await plansAsked(srv.api, 'BIG-2')).toHaveLength(1)
  } finally {
    await srv.stop()
  }
})

test("where Brakeman is off the builder's agent writes the plan; cancelled, Start is as it was", async ({ page }) => {
  budget(180_000)
  const srv = await brakemanServer({ name: 'start-stand-in', enabled: false })
  try {
    writeFileSync(join(srv.repo, 'AGENTS.md'), 'Be brief.\n')
    await makeProject(srv.api, 'STN')
    const ticket = await makeTicket(srv.api, 'STN', '1', { title: 'Plan me' })
    srv.setBrief(planBrief(ticket, join(srv.root, 'check-ran')))
    await srv.open(page, '/dispatch/STN/1')
    const start = page.locator('[data-start]')
    const press = async () => {
      for (const who of ['Who builds', 'Who checks']) {
        await start.getByRole('combobox', { name: who }).click()
        await page.getByRole('option', { name: /Brakeman/ }).click()
      }
      await expect(start.locator('[data-start-builder]')).toHaveAttribute('data-start-builder', 'brakeman-stub')
      await start.locator('[data-start-press]').click()
    }
    await press()
    await expect(start.locator('[data-start-planning]')).toBeVisible({ timeout: 30_000 })
    expect((await plansAsked(srv.api, ticket)).map((r) => r.planner)).toEqual(['brakeman-stub'])
    // Who builds and who checks stay as picked for whoever comes back to the plan, here or on another device.
    await page.reload()
    await expect(start.locator('[data-start-planning]')).toBeVisible({ timeout: 30_000 })
    await expect(start.locator('[data-start-builder]')).toHaveAttribute('data-start-builder', 'brakeman-stub')
    await expect(start.locator('[data-start-checker]')).toHaveAttribute('data-start-checker', 'brakeman-stub')
    await start.locator('[data-start-cancel]').click()
    await expect(start.locator('[data-start-press]')).toBeEnabled({ timeout: 30_000 })
    await expect(start.locator('[data-start-planning]')).toHaveCount(0)

    srv.openGate()
    await press()
    await expect(start.locator('[data-start-draft]')).toBeVisible({ timeout: 90_000 })
    await expect(start.getByRole('textbox', { name: 'Done lines' })).toHaveValue('- The drafted line holds.')
    // Planned again, the done lines the person changed stay.
    await start.getByRole('textbox', { name: 'Done lines' }).fill('- Mine.')
    await start.locator('[data-start-again]').click()
    await expect(start.getByRole('textbox', { name: 'Done lines' })).toHaveValue('- Mine.\n- The drafted line holds.', { timeout: 90_000 })
    await start.getByRole('textbox', { name: 'Done lines' }).fill('')
    await expect(start.locator('[data-start-draft-problem]')).toContainText('done lines')
    await expect(start.locator('[data-start-approve]')).toBeDisabled()
  } finally {
    await srv.stop()
  }
})

test("a project with no rules: the first Start offers a ticket that writes them, started as any other; skipped, it is not offered again", async ({ page }) => {
  budget(180_000)
  const srv = await brakemanServer({ name: 'start-rules' })
  try {
    for (const key of ['RLA', 'RLB']) {
      await makeProject(srv.api, key)
      await makeTicket(srv.api, key, '1', { title: 'First' })
      await makeTicket(srv.api, key, '2', { title: 'Second' })
    }
    const start = page.locator('[data-start]')

    // Skip: the ticket's own plan is asked for, and the next ticket's Start says nothing of rules.
    await srv.open(page, '/dispatch/RLA/1')
    await start.locator('[data-start-press]').click()
    await expect(start.locator('[data-start-rules]')).toContainText('AGENTS.md')
    expect(await plansAsked(srv.api, 'RLA-1'), 'nothing is asked before the answer').toEqual([])
    await start.locator('[data-start-rules-skip]').click()
    await expect(start.locator('[data-start-planning]')).toBeVisible({ timeout: 30_000 })
    await page.goto(`${srv.started.baseURL}/dispatch/RLA/2`)
    await start.locator('[data-start-press]').click()
    await expect(start.locator('[data-start-planning]')).toBeVisible({ timeout: 30_000 })
    await expect(start.locator('[data-start-rules]')).toHaveCount(0)

    // Yes: a ticket with its done lines ready, its Start pressed.
    await page.goto(`${srv.started.baseURL}/dispatch/RLB/1`)
    await start.locator('[data-start-press]').click()
    await start.locator('[data-start-rules-yes]').click()
    await expect(page).toHaveURL(/\/dispatch\/RLB\/3$/)
    await expect(start.locator('[data-start-planning]')).toBeVisible({ timeout: 30_000 })
    const { ticket } = await srv.api.ok<Ticket>('GET', '/api/dispatch/tickets/RLB-3')
    expect(ticket.title).toBe("Write the project's rules")
    expect(ticket.acceptance).toContain('AGENTS.md')
    expect(await plansAsked(srv.api, 'RLB-3')).toHaveLength(1)
    expect(await plansAsked(srv.api, 'RLB-1')).toEqual([])
    const { start: b } = await srv.api.ok<{ start: { offerRules: boolean } }>('GET', '/api/dispatch/tickets/RLB-2/start')
    expect(b.offerRules).toBe(false)
  } finally {
    await srv.stop()
  }
})

// The check after the fix (#1495): a second one that fails asks the person once, in Your turn and on the run, and goes on by the answer. The
// stub's reviewer approves at its fourth check, so the question comes back after one more.
test('a check that fails again after the fix asks one question: once more, take it as it is, or stop', async ({ page }) => {
  budget(300_000)
  const srv = await brakemanServer({ name: 'start-asks', enabled: false, agents: [{ id: 'strict', from: 'worker-cli', env: { STUB_REVIEW_APPROVES_AT: '4' } }] })
  try {
    await makeProject(srv.api, 'ASK')
    const ticket = await makeTicket(srv.api, 'ASK', '1', { title: 'Ask about me', acceptance: '- It starts.\n- It ends.' })
    await approvedPlan(srv.api, 'ASK', ticket, { builder: 'worker', checker: 'strict' })
    await srv.open(page, '/dispatch/ASK/1')
    await page.locator('[data-start-press]').click()
    const run = await opened(page)
    try {
      const asksAt = (n: number) => runUntil(srv.api, run, (r) => taskOf(r, 'check').state === 'failed' && taskOf(r, 'check').attempts === n, `check ${n} asks`)
      const asked = await asksAt(2)
      expect([taskOf(asked, 'build').attempts, asked.outcome ?? '']).toEqual([2, ''])

      // Your turn: what is asked, and the three answers.
      const ref = `task:${run}/check`
      await srv.open(page, `/decisions?item=${encodeURIComponent(ref)}`)
      const item = page.locator(`[data-inbox-item="${ref}"]`)
      await expect(item.locator('[data-inbox-question]')).toHaveText('Once more, take it as it is, or stop?', { timeout: 30_000 })
      await expect(item.locator('[data-inbox-action]')).toHaveText(['Once more', 'Take it as it is', 'Stop'])
      await item.locator('[data-inbox-action="retry"]').click()
      const again = await asksAt(3)
      expect(taskOf(again, 'build').attempts, 'once more: one more fix, and one more check of it').toBe(3)

      // The ticket and its row say that the crew needs a person, never that it is at work.
      await srv.open(page, '/dispatch/ASK')
      await expect(page.locator(`[data-ticket-row="${ticket}"] [data-row-at-work]`)).toHaveText('Crew needs you', { timeout: 30_000 })
      await srv.open(page, '/dispatch/ASK/1')
      await expect(page.locator('[data-ticket-at-work]')).toContainText('A crew needs you', { timeout: 30_000 })
      await expect(page.locator('[data-start][data-start-state="running"]')).toContainText('needs you')

      // The run's page asks the same, and the change is taken as it is.
      await srv.open(page, `/runs/${encodeURIComponent(run)}`)
      await page.getByRole('tab', { name: 'Tasks' }).click({ timeout: 30_000 })
      const row = page.locator('[data-task-row="check"]')
      await expect(row.locator('[data-task-words]')).toContainText('1 of 2 done lines not met')
      await expect(row.getByRole('button', { name: 'Once more', exact: true })).toBeVisible()
      await row.getByRole('button', { name: 'Take it as it is', exact: true }).click()
      const taken = await runUntil(srv.api, run, (r) => r.outcome === 'succeeded', 'the change is taken as it is')
      expect([taskOf(taken, 'check').state, taskOf(taken, 'check').result?.verdict]).toEqual(['succeeded', 'needs_changes'])
      await srv.open(page, '/dispatch/ASK/1')
      await expect(page.locator('[data-start-ended]')).toContainText('Succeeded · 2 of 2 done', { timeout: 30_000 })
    } finally {
      await srv.api.stopRun(run)
    }
  } finally {
    await srv.stop()
  }
})

// After the press (#1358, done line 5): the run's page says what is happening, and the ticket and its row say a crew is at work. The
// builder's attempt waits while the spec holds it (STUB_ATTEMPT_HOLD), so each is a state that holds until the hold is taken away.
test('after Start the run says who waits for whom, and the ticket and its row say a crew is at work', async ({ page }) => {
  budget(240_000)
  const dir = mkdtempSync(join(tmpdir(), 'conductor-e2e-start-hold-'))
  const hold = join(dir, 'hold')
  const srv = await brakemanServer({ name: 'start-at-work', enabled: false, agents: [{ id: 'held', from: 'worker-cli', env: { STUB_ATTEMPT_HOLD: hold } }] })
  try {
    await makeProject(srv.api, 'ATW')
    const ticket = await makeTicket(srv.api, 'ATW', '1', { title: 'Hold me', acceptance: '- It holds.' })
    await approvedPlan(srv.api, 'ATW', ticket, { builder: 'held', checker: 'worker-cli' })
    writeFileSync(hold, '')
    await srv.open(page, '/dispatch/ATW/1')
    await expect(page.locator('[data-ticket-at-work]')).toHaveCount(0)
    await page.locator('[data-start-press]').click()
    const run = await opened(page)
    try {
      await expect(page.locator('[data-member-words]').filter({ hasText: 'Checker waits for the builder' })).toBeVisible({ timeout: 60_000 })
      await srv.open(page, '/dispatch/ATW')
      await expect(page.locator(`[data-ticket-row="${ticket}"] [data-row-at-work]`)).toHaveAttribute('data-row-at-work', run, { timeout: 30_000 })
      await srv.open(page, '/dispatch/ATW/1')
      await expect(page.locator('[data-ticket-at-work]')).toContainText('A crew is at work', { timeout: 30_000 })
      rmSync(hold)
      await runUntil(srv.api, run, allDone, 'the build and its check succeed')
      await expect(page.locator('[data-ticket-at-work]')).toHaveCount(0, { timeout: 30_000 })
    } finally {
      rmSync(hold, { force: true })
      await srv.api.stopRun(run)
    }
  } finally {
    await srv.stop()
    rmSync(dir, { recursive: true, force: true })
  }
})

test('the ticket edited after its plan was approved: the one press approves it again and starts it, and the Plan section has no Approve again', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STJ')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'Start me after an edit', acceptance: '- It starts.' })
  const plan = await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker-cli' })
  await api.ok('POST', `/api/dispatch/tickets/${ticket}/edit`, { opId: opOf(key, 'e1'), set: { title: 'Start me after the edit' } })
  const { plan: read } = await api.ok<{ plan: { body: { crew: { yolo?: boolean } } } }>('GET', `/api/dispatch/plans/${plan}`)

  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  await expect(page.locator('[data-plan-featured]')).toHaveAttribute('data-plan-stale', 'approve', { timeout: 30_000 })
  await expect(start).toHaveAttribute('data-start-state', 'ready', { timeout: 30_000 })
  const press = start.locator('[data-start-press]')
  await expect(press).toHaveText('Approve and start')
  await expect(page.locator('[data-plan-approve-again]')).toHaveCount(0)
  // The Yolo warning is above the button, where the plan has Yolo on.
  await expect(start.locator('[data-start-yolo="on"]')).toHaveCount(read.body.crew.yolo ? 1 : 0)
  if (read.body.crew.yolo) expect((await start.locator('[data-start-yolo="on"]').boundingBox())!.y).toBeLessThan((await press.boundingBox())!.y)
  await press.click()
  const run = await opened(page)
  runs.push(run)
  const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
  expect(plans.map((p) => [p.n, p.state])).toEqual([[1, 'approved']])
})

test('another plan proposed beside the approved one: chosen for Start, the one press approves and starts it, never the older one', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STK')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'Start the newer plan', acceptance: '- It starts.' })
  const first = await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker' })
  const { plan: second } = await api.ok<{ plan: { id: string } }>('POST', `/api/dispatch/tickets/${ticket}/plans`, { opId: opOf(key, 'r2'), ready: { builder: 'worker', checker: 'worker-cli' } })

  await page.goto(`/dispatch/${key}/1`)
  const start = page.locator('[data-start]')
  await expect(start).toHaveAttribute('data-start-plan', '1', { timeout: 30_000 })
  const other = page.locator('[data-plan-others] [data-plan-revision="2"]')
  await expect(other.locator('[data-plan-approve]')).toHaveCount(0)
  await other.locator('[data-plan-choose]').click()
  // Chosen, nothing is approved or started yet: Start names the revision, with the way back.
  await expect(start).toHaveAttribute('data-start-plan', '2')
  await expect(start).toBeFocused()
  const press = start.locator('[data-start-press]')
  await expect(press).toHaveText('Approve and start')
  await expect(start.getByRole('combobox', { name: 'Who checks' })).toContainText('OpenAI')
  await start.locator('[data-start-unchoose]').click()
  await expect(start).toHaveAttribute('data-start-plan', '1')
  await expect(press).toHaveText('Start')
  const states = async () => Object.fromEntries((await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)).plans.map((p) => [p.id, p.state]))
  expect(await states()).toEqual({ [first]: 'approved', [second.id]: 'proposed' })

  await other.locator('[data-plan-choose]').click()
  await expect(press).toHaveText('Approve and start')
  await press.click()
  const run = await opened(page)
  runs.push(run)
  expect((await api.run(run)).members.map((m) => m.agentId)).toEqual(['worker', 'worker-cli'])
  expect(await states()).toEqual({ [first]: 'superseded', [second.id]: 'approved' })
})

test('a press starts the plan that the page shows: never one kept of a press that was lost, nor one corrected as another was approved', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STL')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'Start what is shown', acceptance: '- It starts.' })
  const pair = { builder: 'worker', checker: 'worker' }
  const propose = (n: number) => api.ok('POST', `/api/dispatch/tickets/${ticket}/plans`, { opId: opOf(key, `r${n}`), ready: pair })
  const start = page.locator('[data-start]')
  const shows = (n: number) => expect(start).toHaveAttribute('data-start-plan', String(n), { timeout: 30_000 })
  const error = start.locator('[data-start-error]')
  const correct = async (tests: string) => {
    await start.locator('[data-start-change]').click()
    await start.getByRole('textbox', { name: 'Tests' }).fill(tests)
    await start.locator('[data-start-press]').click()
  }
  const starts = '**/api/dispatch/plans/*/start'
  await propose(1)
  await page.goto(`/dispatch/${key}/1`)
  await shows(1)

  // A press and its loss: the revision sent, and the launch it names. The page tries a lost request again by itself, as the same launch.
  const asked: string[] = []
  await page.route(starts, (r) => (asked.push(`${new URL(r.request().url()).pathname.split('/').at(-2)} ${r.request().postDataJSON().opId}`), r.abort()))
  const lost = async (press = () => start.locator('[data-start-press]').click()) => {
    await press()
    await expect(error).toContainText('press Start again')
    const sent = [...new Set(asked.splice(0))]
    expect(sent).toHaveLength(1)
    const [id, launch] = sent[0]!.split(' ')
    const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
    return { n: plans.find((p) => p.id === id)!.n, launch }
  }
  // Repeated, it is the same launch.
  const first = await lost()
  expect(first.n).toBe(1)
  expect(await lost()).toEqual(first)

  // Under a plan proposed since it is that one's, here corrected: the correction is shown then, and its launch is the same again. The plan
  // it was made of approved since, that one is sent.
  await propose(2)
  await shows(2)
  const corrected = await lost(() => correct('true first'))
  expect(corrected.n).toBe(3)
  await shows(3)
  expect(await lost()).toEqual(corrected)
  const second = (await api.ok<{ plans: Array<{ id: string; n: number; rev: number }> }>('GET', `/api/dispatch/tickets/${ticket}/plans`)).plans.find((p) => p.n === 2)!
  await api.ok('POST', `/api/dispatch/plans/${second.id}/approve`, { opId: opOf(key, 'a2'), expectedRev: second.rev })
  await shows(2)
  expect((await lost()).n).toBe(2)

  // So with an approved plan, which stays the one shown: the correction is sent again as it was, and never under another.
  await approvedPlan(api, key, ticket, pair, 4)
  await shows(4)
  const again = await lost(() => correct('true corrected'))
  expect(again.n).toBe(5)
  await shows(4)
  expect(await lost()).toEqual(again)
  await approvedPlan(api, key, ticket, pair, 6)
  await shows(6)

  // Another is approved while a correction is being made: nothing is started.
  asked.length = 0
  let made = () => {}
  const held = new Promise<void>((done) => (made = done))
  const proposals = `**/api/dispatch/tickets/${ticket}/plans`
  await page.route(proposals, async (r) => {
    if (r.request().method() !== 'POST') return r.continue()
    const answer = await r.fetch()
    await held
    return r.fulfill({ response: answer })
  })
  await correct('true corrected too')
  await approvedPlan(api, key, ticket, { builder: 'worker', checker: 'worker-cli' }, 8)
  await shows(8)
  made()
  await expect(error).toContainText('nothing was started')
  expect(asked).toEqual([])

  await page.unroute(proposals)
  await page.unroute(starts)
  await start.locator('[data-start-press]').click()
  const run = await opened(page)
  runs.push(run)
  expect((await api.run(run)).members.map((m) => m.agentId)).toEqual(['worker', 'worker-cli'])
  const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
  expect(plans.filter((p) => p.state === 'approved').map((p) => p.n)).toEqual([8])
})

test('a press whose crew began though its answer was lost is settled by that crew: once it ended, nothing says that the next press is the same one', async ({ page, api }) => {
  const key = await freeProjectKey(api, 'STM')
  await makeProject(api, key)
  const ticket = await makeTicket(api, key, '1', { title: 'Start me once', acceptance: '- It starts.' })
  const pair = { builder: 'worker', checker: 'worker' }
  await approvedPlan(api, key, ticket, pair)
  await api.ok('POST', `/api/dispatch/tickets/${ticket}/plans`, { opId: opOf(key, 'r2'), ready: pair })
  const start = page.locator('[data-start]')
  const press = start.locator('[data-start-press]')
  const atWork = () => expect(start).toHaveAttribute('data-start-state', 'running', { timeout: 30_000 })
  await page.goto(`/dispatch/${key}/1`)
  await expect(start).toHaveAttribute('data-start-plan', '1', { timeout: 30_000 })

  // The server does what it is asked, and the page never hears that it did. The second try ends at once, or once its crew is seen at work:
  // lost too, or answered as by a server that is still starting it.
  const starts = '**/api/dispatch/plans/*/start'
  const unheard = async (second: '' | 'lost' | 'pending', act: () => Promise<void>) => {
    const began: Array<{ planId: string; runId: string }> = []
    let ended = 0
    await page.route(starts, async (r) => {
      const { launch } = await (await r.fetch()).json()
      const last = began.push(launch) === 2
      if (last && second) await atWork()
      if (last && second === 'pending') await r.fulfill({ status: 503, json: { error: { code: 'ledger_unavailable', message: 'the launch is still being started: send it again' }, launch: { ...launch, state: 'pending' } } })
      else await r.abort()
      ended++
    })
    await act()
    await expect.poll(() => ended, { timeout: 40_000 }).toBe(2)
    await atWork()
    await page.unroute(starts)
    const run = began[0]!.runId
    runs.push(run)
    expect(began[1]!.runId, 'both tries are one launch').toBe(run)
    await api.stopRun(run)
    await expect(start).not.toHaveAttribute('data-start-state', 'running', { timeout: 30_000 })
    await expect(start.locator('[data-start-ended]')).toBeVisible()
    await expect(start.locator('[data-start-error]')).toHaveCount(0)
    return began[0]!
  }

  // Another revision is chosen and corrected: the correction is the ticket's plan once its crew began.
  const first = await unheard('', async () => {
    await page.locator('[data-plan-others] [data-plan-revision="2"] [data-plan-choose]').click()
    await start.locator('[data-start-change]').click()
    await start.getByRole('textbox', { name: 'Tests' }).fill('true corrected')
    await press.click()
  })
  await expect(start).toHaveAttribute('data-start-plan', '3')
  await expect(press).toHaveText('Start again')
  const second = await unheard('lost', () => press.click())
  const third = await unheard('pending', () => press.click())
  await press.click()
  const last = await opened(page)
  runs.push(last)
  const { plans } = await api.ok<Plans>('GET', `/api/dispatch/tickets/${ticket}/plans`)
  const corrected = plans.find((p) => p.n === 3)!.id
  expect([first.planId, second.planId, third.planId]).toEqual([corrected, corrected, corrected])
  expect(new Set([first.runId, second.runId, third.runId, last]).size, 'another press is another crew').toBe(4)
})
