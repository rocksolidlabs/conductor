import { rmSync } from 'node:fs'
import { join } from 'node:path'
import type { Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, LONG_MS, openSession, STEP_MS } from './chat-fixtures'
import type { OwnServer } from './own-server'

// The vendor's terms for Chat (design 11; #1251): a session's conversation draws no note of them, even at the first press of Chat in
// a browser, and the session page marks nothing (the server's record of the last launch is a crew's Setup's to mark, crew-terms.spec.ts);
// the sentences are the Session view's, under About Chat, for every chat. On a server of its own with the chat's stub.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-terms')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

/** What the server keeps of the note. */
const noted = async () => (await own.api.ok<{ chatNoted?: boolean }>('GET', '/api/launch/last')).chatNoted === true
/** What this page keeps of it. */
const notedHere = (page: Page) => page.evaluate(() => localStorage.getItem('conductor.chatTermsNoted'))

/** Counts the marks the page sends (POST /api/launch/chat-noted), from now on: a request counts as it is sent, before its answer. */
function countMarks(page: Page): () => number {
  let n = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/launch/chat-noted') n++
  })
  return () => n
}

test("a first press of Chat draws no note in the conversation and marks nothing; About Chat says the vendor's terms", async ({ browser }) => {
  budget(STEP_MS + 2 * LONG_MS + 10 * STEP_MS + 2 * LONG_MS)
  // The note never drawn on this server, nor in this browser.
  rmSync(join(own.root, 'data', 'launch', 'last.json'), { force: true })
  expect(await noted()).toBe(false)
  const { s } = await launch(own.api, sessions, 'e2e terms moves')
  const page = await dayPage(browser, { server: own.started })
  const marks = countMarks(page)
  try {
    expect(await notedHere(page)).toBeNull()
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    await page.locator('[data-way-side="protocol"]').click()
    await expect(view).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    const chat = page.locator('[data-chat-view]')
    await expect(chat.locator('[data-chat-notice]').first()).toContainText('Moved to Chat.')
    await expect(page.locator('[data-chat-terms]')).toHaveCount(0)
    // The Session view says it, at its foot, the first sentence, the second (this chat has Conductor's tools only).
    await page.locator('[data-inspector] [data-rail-item="session"]').click()
    const about = page.locator('[data-inspector] [data-session-about]')
    await expect(about.locator('h3')).toHaveText('About Chat')
    await expect(about.locator('[data-chat-terms-first]')).toHaveText("Chat runs the agent's own non-interactive mode with its existing sign-in; the agent's terms decide how that may be used and counted.")
    await expect(about.locator('[data-chat-terms-second]')).toHaveText("In Chat the agent has Conductor's tools only; your own tool servers stay in its terminal.")
    await expect(about.locator('button')).toHaveCount(0)
    // Judged once the chat and the panel are drawn, long after the press: a mark sent at the press would have been counted as it was.
    expect(marks(), 'no mark sent').toBe(0)
    expect(await notedHere(page), 'nothing kept here').toBeNull()
    expect(await noted(), 'nothing kept on the server').toBe(false)
  } finally {
    await page.context().close()
  }
})
