import type { Locator, Page } from '@playwright/test'
import { BAR_WORDS_PX, ROOM_CREWS_PX, ROOM_PX } from '../app/utils/line'
import type { Room } from '../app/utils/protocol'
import { budget, dayPage, expect, test } from './fixtures'
import { noSideways, tapTarget } from './layout'
import { lineRow } from './line'
import { runInfo, runSummary, serveRun, serveTicketRuns, type StubRun } from './run-fixtures'

// What this machine has left and what the crews take of it, in the bar at the foot (docs/design/system.md, The bar at the foot): first
// the server's own numbers, as it reads them, then numbers of the spec's own, put in the place of the server's on the page's stream. A
// run that waits for room says so wherever it is drawn, and one that ended says what it took; both are runs served in the browser. That
// a crew waits, and what is counted for it, are the engine's tests' (internal/crew/room_test.go, took_test.go).

const LOAD_MS = 15_000
const GB = 2 ** 30
const ROOM: Room = {
  diskFreeBytes: 11.4 * GB,
  diskTotalBytes: 492 * GB,
  memoryAvailableBytes: 42 * GB,
  memoryTotalBytes: 62 * GB,
  crews: [],
  memoryBytes: 1.5 * GB,
  diskBytes: 24 * GB,
  leftBytes: 20 * GB,
  packagesBytes: 0.7 * GB,
  line: [],
  waiting: 0,
}
const LOW = '9.9 GB of disk free, less than 10 GB'
const room = (page: Page) => lineRow(page).locator('[data-line-room]')
const panel = (page: Page) => page.locator('[data-line-room-panel]')

/** Every `room` event of the page's stream says `value` from its next load on. */
async function saying(page: Page, value: Room): Promise<void> {
  await page.addInitScript((data) => {
    const real = window.fetch.bind(window)
    window.fetch = async (input, init) => {
      const res = await real(input, init)
      if (!String(input instanceof Request ? input.url : input).endsWith('/api/events') || !res.body) return res
      let held = ''
      const body = res.body.pipeThrough(new TextDecoderStream()).pipeThrough(
        new TransformStream<string, string>({
          transform(text, out) {
            held += text
            const end = held.lastIndexOf('\n\n') + 2
            if (end < 2) return
            out.enqueue(held.slice(0, end).replace(/^event: room\ndata: .*$/gm, `event: room\ndata: ${data}`))
            held = held.slice(end)
          },
        }),
      )
      const stream = new Response(body.pipeThrough(new TextEncoderStream()), { status: res.status, headers: res.headers })
      return stream
    }
  }, JSON.stringify(value))
}

/** The bar's parts that are drawn, from left to right, none over the next. */
async function inARow(page: Page, names: string[]): Promise<void> {
  const parts = await lineRow(page).evaluate(
    (el, all) => all.flatMap((name) => Array.from(el.querySelectorAll(`[data-${name}]`), (e) => ({ name, from: e.getBoundingClientRect().left, to: e.getBoundingClientRect().right }))),
    names,
  )
  expect(parts.map((p) => p.name)).toEqual(names)
  for (const [i, p] of parts.slice(1).entries()) expect(p.from, `${p.name} clear of ${parts[i]!.name}`).toBeGreaterThanOrEqual(parts[i]!.to - 1)
}

test("the bar has the server's own numbers, and a press says more", async ({ day, browser }) => {
  void day
  const page = await dayPage(browser, { path: '/agents' })
  await expect(room(page)).toContainText(/^Free: \d+(\.\d)? [GM]B disk, \d+(\.\d)? [GM]B RAM/)
  await room(page).click()
  await expect(panel(page).getByRole('row').nth(1)).toHaveText(/^Free\s*\d+(\.\d)? [GM]B\s*\d+(\.\d)? [GM]B$/)
  await page.keyboard.press('Escape')
  await expect(panel(page)).toHaveCount(0)
  await expect(room(page)).toBeFocused()
})

test('the crews at work, those that ended and the packages they share, each with what it takes; a crew opens its run', async ({ day, browser }) => {
  await day.part('states')
  const run = runInfo({ tasks: 6 })
  const page = await dayPage(browser, { path: '/agents' })
  await serveRun(page, run)
  await saying(page, { ...ROOM, crews: [{ run: run.id, memoryBytes: 1.5 * GB, diskBytes: 3.3 * GB }] })
  budget(LOAD_MS)
  await page.reload()
  await expect(room(page)).toHaveText('Free: 11 GB disk, 42 GB RAMCrews: 24 GB disk, 1.5 GB RAM')
  await inARow(page, ['line-earlier', 'line-room', 'line-commands', 'line-shortcuts'])
  await room(page).click()
  await expect(panel(page).getByRole('row')).toHaveText([/^\s*On this machine\s*Disk\s*RAM\s*$/, /^Free\s*11 GB\s*42 GB$/, /^Crews\s*24 GB\s*1.5 GB$/, /^Stub run of 6\s*3.3 GB\s*1.5 GB$/, /^Ended crews, not merged\s*20 GB$/, /^Packages they share\s*716 MB$/])
  await panel(page).getByRole('link', { name: run.name }).click()
  await expect(page).toHaveURL(new RegExp(`/runs/${run.id}`))
  await expect(panel(page)).toHaveCount(0)
})

test("the heavy work in line: what is at work, what waits and for how long, and a press opens its task; a task in it says so", async ({ day, browser }) => {
  await day.part('states')
  const ago = (min: number) => new Date(Date.now() - min * 60_000 - 5_000).toISOString()
  const run = runInfo({ tasks: 6 })
  const [first, second] = run.tasks!.filter((t) => t.state === 'running' || t.state === 'verifying')
  const turn = (task: string, what: string, min: number, waits?: boolean) => ({ run: run.id, task, attempt: 1, what, since: ago(min), waits })
  first!.attempt!.turn = turn(first!.id, 'npm test', 12)
  second!.attempt!.turn = turn(second!.id, 'go test ./...', 3, true)
  const page = await dayPage(browser, { path: '/agents' })
  await serveRun(page, run)
  await saying(page, { ...ROOM, line: [first!.attempt!.turn, second!.attempt!.turn], waiting: 3 })
  budget(LOAD_MS)
  await page.reload()
  await expect(room(page)).toHaveText('Free: 11 GB disk, 42 GB RAMCrews: 24 GB disk, 1.5 GB RAMIn line: 3')
  await inARow(page, ['line-earlier', 'line-room', 'line-commands', 'line-shortcuts'])
  await room(page).click()
  const turns = panel(page).locator('[data-line-room-turn]')
  await expect(turns).toHaveText([/^npm test\s*Stub run of 6\s*runs 12 min$/, /^go test \.\/\.\.\.\s*Stub run of 6\s*waits 3 min$/])
  await expect(panel(page)).toContainText('2 more wait.')
  await noSideways(page, { root: panel(page) })
  await turns.nth(1).getByRole('link').click()
  await expect(page).toHaveURL(new RegExp(`/runs/${run.id}\\?view=tasks&task=${second!.id}$`))
  await expect(panel(page)).toHaveCount(0)
  await expect(page.locator(`[data-task-row="${first!.id}"]`)).toContainText('runs npm test')
  await expect(page.locator(`[data-task-row="${second!.id}"]`)).toContainText('waits in line: go test ./...')
})

test('the line stays in the bar while nobody knows what the machine has left', async ({ day, browser }) => {
  void day
  const page = await dayPage(browser, { path: '/agents', width: BAR_WORDS_PX })
  const turn = (waits: boolean) => ({ run: 'run-1', task: 'build', attempt: 1, what: 'npm test', since: new Date().toISOString(), waits })
  await saying(page, { ...ROOM, diskFreeBytes: null, memoryAvailableBytes: null, diskBytes: 0, memoryBytes: 0, line: [turn(false), turn(true)], waiting: 1 })
  budget(LOAD_MS)
  await page.reload()
  for (const width of [1440, 900]) {
    await page.setViewportSize({ width, height: 800 })
    await expect(room(page), `at ${width} px`).toHaveText('In line: 1')
  }
  await room(page).click()
  await expect(panel(page).locator('[data-line-room-turn]')).toHaveCount(2)
})

test("the numbers give way with the row's width, the crews' first; low, they are amber and stay", async ({ day, browser }) => {
  void day
  const page = await dayPage(browser, { path: '/agents', width: BAR_WORDS_PX })
  await saying(page, ROOM)
  budget(LOAD_MS)
  await page.reload()
  // Below 1024 px there is no sidebar: the row is the window's width; above it the row is measured.
  const at = async (width: number) => {
    await page.setViewportSize({ width, height: 800 })
    return lineRow(page).evaluate((el) => el.getBoundingClientRect().width)
  }
  for (const width of [1700, 1440, 1280, 900, ROOM_PX, ROOM_PX - 1]) {
    const row = await at(width)
    await expect(room(page), `in a row of ${row} px`).toHaveCount(row >= ROOM_PX ? 1 : 0)
    if (row < ROOM_PX) continue
    await expect(room(page)).toHaveText(row >= ROOM_CREWS_PX ? 'Free: 11 GB disk, 42 GB RAMCrews: 24 GB disk, 1.5 GB RAM' : 'Free: 11 GB disk, 42 GB RAM')
    await inARow(page, ['line-earlier', 'line-room', 'line-commands', 'line-shortcuts'])
    await noSideways(page, { root: lineRow(page) })
  }
  await saying(page, { ...ROOM, diskFreeBytes: 9.95 * GB, low: LOW })
  budget(LOAD_MS)
  await page.reload()
  for (const width of [1440, 700, 390]) {
    await at(width)
    await expect(lineRow(page).locator('[data-line-room-low]'), `low, at ${width} px`).toContainText('Free: 9.9 GB disk, 42 GB RAM')
    await noSideways(page, { root: lineRow(page) })
  }
  await room(page).click()
  await expect(panel(page).locator('[data-line-room-why]')).toHaveText(`The next crew waits: ${LOW}. It starts by itself.`)
})

test('on a touch screen with the wide layout the numbers are a whole tap target', async ({ day, browser }) => {
  void day
  const page = await dayPage(browser, { path: '/agents', width: 1180, height: 820, touch: true })
  await saying(page, ROOM)
  budget(LOAD_MS)
  await page.reload()
  await expect(room(page)).toBeVisible()
  await tapTarget(room(page))
})

/** The stub run on a ticket of the day's with no run of its own. */
async function onTicket(page: Page, run: StubRun): Promise<Locator> {
  await serveRun(page, run)
  await serveTicketRuns(page, 'CND-4', run)
  budget(LOAD_MS)
  await page.goto('/dispatch/CND/4')
  const card = page.locator(`[data-run-card="${run.id}"]`)
  await expect(card).toBeVisible()
  return card
}

test('a run that has not begun says what it waits for on its page, its tasks and its ticket', async ({ day, browser }) => {
  await day.part('dispatch')
  const run = runInfo({ tasks: 6, states: ['ready', 'blocked', 'blocked', 'blocked', 'blocked', 'blocked'] }) as StubRun & { waits?: string }
  run.waits = LOW
  const words = `waits for room on this machine: ${LOW}`
  const page = await dayPage(browser, { path: '/agents' })
  await expect((await onTicket(page, run)).locator('[data-ticket-run-state]')).toHaveText(words)
  budget(LOAD_MS)
  await page.goto(`/runs/${run.id}?view=tasks`)
  await expect(page.locator('[data-crew-run-header]')).toContainText('Waiting')
  await expect(page.locator('[data-crew-run-header]')).toContainText(`no room on this machine: ${LOW}`)
  await expect(page.locator('[data-task-row="t01"] [data-task-words]')).toHaveText(words)
})

test('a run that ended says on its ticket what it took', async ({ day, browser }) => {
  await day.part('dispatch')
  const run = runInfo({ tasks: 6, states: ['succeeded', 'succeeded', 'succeeded', 'succeeded', 'succeeded', 'succeeded'] })
  const ended = { ...run, state: 'finished', outcome: 'succeeded', finishedAt: new Date(Date.parse(run.startedAt) + 12 * 60_000).toISOString(), took: { cpuSeconds: 1930, memoryBytes: 1.2 * GB, diskBytes: 3.1 * GB, tokensIn: 45_310_000, tokensOut: 120_400 } } as unknown as StubRun
  const page = await dayPage(browser, { path: '/agents' })
  const card = await onTicket(page, ended)
  await expect(card.locator('[data-run-used]')).toHaveText('took 12 min, 32 min of processor, 1.2 GB RAM, 3.1 GB disk, 45.3M tokens in, 120.4K out')
  await page.setViewportSize({ width: 390, height: 844 })
  await card.locator('[data-run-used]').scrollIntoViewIfNeeded()
  await noSideways(page, { root: card })
})

test('a ticket says what its runs took together, and that they are the latest while older ones are not shown', async ({ day, browser }) => {
  await day.part('dispatch')
  const page = await dayPage(browser, { path: '/agents' })
  const runs = [1, 2, 3].map((n) => {
    const run = runInfo({ tasks: 6, states: ['succeeded'] })
    return { ...run, state: 'finished', outcome: 'succeeded', finishedAt: new Date(Date.parse(run.startedAt) + n * 60_000).toISOString(), took: { cpuSeconds: 60 } } as unknown as StubRun
  })
  await serveRun(page, runs)
  await page.route(
    (u) => u.pathname === '/api/dispatch/tickets/CND-4/runs',
    (route) => {
      const older = new URL(route.request().url()).searchParams.get('before')
      const entries = (older ? runs.slice(2) : runs.slice(0, 2)).map((run) => ({ kind: 'run', run: runSummary(run) }))
      return route.fulfill({ json: older ? { entries } : { entries, next: 'older' } })
    },
  )
  budget(LOAD_MS)
  await page.goto('/dispatch/CND/4')
  const together = page.locator('[data-ticket-runs-used]')
  await expect(together).toHaveText('The latest 2 runs together took 3 min, 2 min of processor')
  await page.locator('[data-runs-older]').click()
  await expect(together).toHaveText('3 runs together took 6 min, 3 min of processor')
})
