import { rmSync } from 'node:fs'
import { join } from 'node:path'
import type { Locator, Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { ownServer, type OwnServer } from './own-server'

// The note on the vendor's terms for a Chat crew (#1171): the one a session's first press of Chat shows, drawn once under `Members run
// as` when a person first chooses Chat in a crew's Setup, and marked shown once drawn, in the page and in the server's record of the
// last launch (POST /api/launch/chat-noted), so that a page of a new origin (the desktop app's after a start) does not draw it again.
// On a server of its own, with a copy of the Claude Code stub whose chat is declared; the crew is the spec's own, found by its id.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
let crewId = ''
const STEP_MS = 15_000

function budget(ms: number) {
  const info = test.info()
  info.setTimeout(info.timeout + ms)
}

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await ownServer('crew-terms', {
    agents: [{ id: 'claude-proto', from: 'claude', env: { STUB_CLAUDE_VERSION: '2.1.331', STUB_NODE: process.execPath }, protocol: { name: 'claude-stream-json' } }],
  })
  const made = await own.api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
    name: 'e2e crew terms',
    goal: '',
    cwd: '',
    where: 'server',
    isolation: 'none',
    openAfterLaunch: false,
    members: [{ name: 'lead', agentId: 'claude-proto', prompt: '', start: { when: 'manual' } }],
  })
  crewId = made.crew.id
})

test.afterAll(async () => {
  if (crewId) await own.api.call('DELETE', `/api/crews/${encodeURIComponent(crewId)}`)
  await own.stop()
})

/** What the server keeps of the note. */
const noted = async () => (await own.api.ok<{ chatNoted?: boolean }>('GET', '/api/launch/last')).chatNoted === true
/** What this page keeps of it. */
const notedHere = (page: Page) => page.evaluate(() => localStorage.getItem('conductor.chatTermsNoted'))

/** The crew's Setup, its read of the server's record waiting as long as the test may run (the product's 3 s is not the test's). */
async function setup(browser: Parameters<typeof dayPage>[0]): Promise<Page> {
  budget(4 * STEP_MS)
  const page = await dayPage(browser, { server: own.started, path: `/crews/${encodeURIComponent(crewId)}`, ready: '[data-crew-fields]' })
  await page.addInitScript((ms) => ((window as Window & { conductorLastLaunchMs?: number }).conductorLastLaunchMs = ms), test.info().timeout)
  await page.reload()
  await expect(page.locator('[data-crew-fields]')).toBeVisible()
  return page
}

/** Counts the marks the page sends, from now on: a request counts as it is sent, before its answer. */
function countMarks(page: Page): () => number {
  let n = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/launch/chat-noted') n++
  })
  return () => n
}

/** Picks a choice of `Members run as`, and waits for its menu to be gone. */
async function runAs(page: Page, choice: 'Terminal' | 'Chat'): Promise<Locator> {
  budget(4 * STEP_MS)
  const select = page.locator('[data-crew-way]')
  await select.click()
  await page.getByRole('option', { name: choice, exact: true }).click()
  await expect(page.getByRole('listbox')).toHaveCount(0)
  await expect(select).toContainText(choice)
  return select
}

test("a crew's first choice of Chat shows the note once, marked once drawn, and a page with nothing kept takes the server's mark", async ({ browser }) => {
  // Each run starts with the note never drawn on this server (a repeat of the test meets the last run's mark).
  rmSync(join(own.root, 'data', 'launch', 'last.json'), { force: true })
  expect(await noted()).toBe(false)

  let page = await setup(browser)
  const marks = countMarks(page)
  try {
    budget(6 * STEP_MS)
    // Terminal: no note, nothing marked.
    await expect(page.locator('[data-chat-terms]')).toHaveCount(0)
    await runAs(page, 'Chat')
    const note = page.locator('[data-chat-terms]')
    await expect(note).toBeVisible()
    await expect(note.locator('[data-chat-terms-first]')).toContainText("the agent's terms decide how that may be used and counted")
    await expect.poll(() => notedHere(page)).toBe('1')
    await expect.poll(noted, { timeout: STEP_MS }).toBe(true)
    expect(marks(), 'one mark, once drawn').toBe(1)
    // Closed, it goes; Chat chosen again, it is not drawn again.
    budget(3 * STEP_MS)
    await note.locator('[data-chat-terms-close]').click()
    await expect(note).toHaveCount(0)
    await runAs(page, 'Terminal')
    await runAs(page, 'Chat')
    await expect(page.locator('[data-chat-terms]')).toHaveCount(0)
    expect(marks()).toBe(1)
  } finally {
    await page.context().close()
  }

  // A new browser context, as the desktop app's page is after a start: its storage is empty, and the server's mark holds.
  page = await setup(browser)
  try {
    budget(3 * STEP_MS)
    expect(await notedHere(page)).toBeNull()
    await runAs(page, 'Chat')
    await expect.poll(() => notedHere(page)).toBe('1')
    await expect(page.locator('[data-chat-terms]')).toHaveCount(0)
  } finally {
    await page.context().close()
  }
})
