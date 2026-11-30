import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import type { Browser, Page } from '@playwright/test'
import { budget, dayPage, expect, type Session } from './fixtures'
import type { OwnServer } from './own-server'
import { START_WAIT_MS } from './server'

// Ended sessions the server no longer lists, made on a server of a spec's own (welcome-resume.spec.ts, ended-sessions.spec.ts): a stub
// session given a turn (its conversation resumable), stopped, its end in its record, the server started again on its data, so that
// the session is no longer listed and the start screen offers it.

/** An expect's bound and an action's (the config's expect timeout). */
export const STEP_MS = 15_000
/** A wait on the server's own work: a screen drawn, a turn reported, a record written. */
export const LONG_MS = 30_000

/** A Claude-shaped stub session named `name`, given a turn on its page so that its conversation can be resumed. */
export async function withTurn(browser: Browser, srv: OwnServer, name: string): Promise<{ id: string; page: Page }> {
  budget(2 * LONG_MS + 3 * STEP_MS)
  const s = await srv.api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name })
  const page = await dayPage(browser, { width: 1440, height: 900, path: `/sessions/${encodeURIComponent(s.id)}`, server: srv.started })
  const screen = page.locator('.terminal-host .xterm-screen').first()
  await expect(screen).toBeVisible({ timeout: LONG_MS })
  await screen.click()
  await page.keyboard.type('remember PAPAYA')
  await page.keyboard.press('Enter')
  await expect.poll(async () => (await srv.api.session(s.id)).agentSession?.resumable, { timeout: LONG_MS, message: `${name} resumable` }).toBe(true)
  return { id: s.id, page }
}

/**
 * What the server has written of a session's record to its file (the record the next start reads): the route answers from what the
 * server holds, and the file is written after. Read by its id; a file not yet there reads as nothing.
 */
function onDisk(srv: OwnServer, id: string): { endedAt?: string; agent?: { session?: { resumable?: boolean } } } {
  try {
    return JSON.parse(readFileSync(join(srv.root, 'data', 'history', 'sessions', `${id}.json`), 'utf8'))
  } catch {
    return {}
  }
}

/** Waits until the record's file holds the conversation to resume (and its end, with `end`): what a server started again will read. */
export async function written(srv: OwnServer, id: string, end: boolean) {
  budget(LONG_MS)
  await expect
    .poll(() => {
      const r = onDisk(srv, id)
      return !!r.agent?.session?.resumable && (!end || !!r.endedAt)
    }, { timeout: LONG_MS, message: `${id}'s record written` })
    .toBe(true)
}

/** Stops the session and waits for its end in its record. */
export async function ended(srv: OwnServer, id: string) {
  budget(2 * STEP_MS)
  await srv.api.stopSession(id)
  await expect.poll(async () => (await srv.api.session(id)).status, { timeout: STEP_MS }).toMatch(/exited|stopped/)
  await expect.poll(async () => (await srv.api.ok<{ record: { endedAt?: string } }>('GET', `/api/history/sessions/${id}`)).record.endedAt ?? '', { timeout: STEP_MS }).not.toBe('')
  await written(srv, id, true)
}

/** The server started again on its data: the sessions it had are no longer listed. */
export async function again(srv: OwnServer, ids: string[]) {
  budget(START_WAIT_MS + STEP_MS)
  await srv.restart()
  for (const id of ids) expect((await srv.api.call('GET', `/api/sessions/${id}`)).status, `${id} no longer listed`).toBe(404)
}

/** `n` sessions named `<prefix> 1` to `<prefix> n`, each given a turn and stopped in that order (the last ends newest): their ids. */
export async function endedInTurn(browser: Browser, srv: OwnServer, prefix: string, n: number): Promise<string[]> {
  const ids: string[] = []
  for (let i = 1; i <= n; i++) {
    const { id, page } = await withTurn(browser, srv, `${prefix} ${i}`)
    await page.context().close()
    await ended(srv, id)
    ids.push(id)
  }
  return ids
}
