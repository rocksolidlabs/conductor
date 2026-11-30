import type { BrowserContext, Page, Route } from '@playwright/test'
import { expect, member, standingRoute, test, type Api, type Session } from './fixtures'
import { inboxItem, stubInbox } from './inbox-stub'
import { uncut } from './layout'

// A crew member whose prompt waits on text in its prompt box asks through its session (#1205): its attention is `needs_input` from
// the source `box`, with the server's own sentence. The app shows that sentence unchanged where people look, and offers nothing that
// would answer it: on the member's tile (the question whole, said once: no line under it), in the list's Needs you (the row's field
// says "Type in the terminal first" and takes nothing, no choice), in the run's header (one waits on you), and on the Needs you page
// (the item with no action: "Open the terminal"). The session's info is routed to show the attention on a member of a real run of
// stubs, and the inbox answered as the server answers a held turn's question (no action); no agent is driven to it. In a wide, low
// window (2000 x 810), at 1440 and on a phone (390).
test.describe.configure({ mode: 'serial' })

/** The server's sentences, as the session's attention carries them (the app never matches on them). */
const BOX_WORDS = ['The prompt box holds text: send it or clear it in the terminal', 'The prompt box may hold text: send it, or clear it and press Enter in the terminal']

let crewId = ''
let runId = ''
let core: Session | undefined

test.beforeAll(async ({ api }) => {
  // Its waits: two members started and their first turns done (60 s each at most); the timeout is above their sum.
  test.setTimeout(4 * 60_000 + 30_000)
  const crew = await api.ok<{ crew: { id: string } }>('POST', '/api/crews', {
    name: `e2e member box ${Date.now().toString(36)}`,
    goal: 'a member waits on its box',
    cwd: '',
    where: 'server',
    isolation: 'none',
    openAfterLaunch: false,
    yolo: null,
    members: [
      { name: 'lead', agentId: 'claude', prompt: 'say hello', start: { when: 'immediately' } },
      { name: 'core', agentId: 'claude', prompt: 'say hi', start: { when: 'immediately' } },
    ],
  })
  crewId = crew.crew.id
  runId = (await api.launchCrew(crewId)).id
  for (const name of ['lead', 'core']) {
    let id = ''
    await expect
      .poll(async () => {
        id = member(await api.run(runId), name).sessionId ?? ''
        return id ? (await api.session(id)).attention?.state : undefined
      }, { timeout: 60_000, message: `${name}'s first turn is done` })
      .toBe('done')
    if (name === 'core') core = await api.session(id)
  }
})

test.afterAll(async ({ api }) => {
  if (runId) await api.stopRun(runId)
  if (crewId) await api.call('DELETE', `/api/crews/${encodeURIComponent(crewId)}`)
})

/** core's session as the server shows it once its prompt waits on its box. */
function asking(s: Session, message: string): Session {
  return { ...s, attention: { state: 'needs_input', source: 'box', message, id: 'b0c5e2e0a1f2d3c4', since: new Date(Date.now() - 60_000).toISOString() } } as Session
}

/**
 * Routes the page's reads of the sessions to show core asking: the live stream answered with one snapshot (the page then polls the
 * list and opens the stream again, each answered the same), the list and core's own read; and the inbox, its one item core's question
 * as the server makes a question with no answer (no choice, no line). Set before the page loads, over the context's standing route.
 */
async function routeAsking(ctx: BrowserContext, page: Page, api: Api, message: string) {
  await standingRoute(ctx)
  const id = core!.id
  const list = async () => {
    const r = await api.ok<{ sessions?: Session[] } | Session[]>('GET', '/api/sessions')
    return (Array.isArray(r) ? r : (r.sessions ?? [])).map((s) => (s.id === id ? asking(s, message) : s))
  }
  await page.route('**/api/events', async (route: Route) => {
    if (route.request().method() !== 'GET') return route.fallback()
    await route.fulfill({ status: 200, headers: { 'content-type': 'text/event-stream' }, body: `event: snapshot\ndata: ${JSON.stringify(await list())}\n\n` })
  })
  await page.route('**/api/sessions', async (route: Route) => {
    if (route.request().method() !== 'GET') return route.fallback()
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: await list() }) })
  })
  await page.route(`**/api/sessions/${id}`, async (route: Route) => {
    if (route.request().method() !== 'GET') return route.fallback()
    const res = await route.fetch()
    const body = (await res.json()) as { session?: Session } & Session
    const out = body.session ? { ...body, session: asking(body.session, message) } : asking(body, message)
    await route.fulfill({ response: res, body: JSON.stringify(out) })
  })
  const item = inboxItem('question', { ref: `question:${id}/b0c5e2e0a1f2d3c4`, title: `Claude Code (e2e stub) in ${core!.name} asks`, brief: `Claude Code (e2e stub) in ${core!.name} asks`, question: message, choices: [], line: false })
  await stubInbox(page, [item])
  return item
}

for (const [i, vp] of [
  { width: 2000, height: 810 },
  { width: 1440, height: 900 },
  { width: 390, height: 844 },
].entries()) {
  const message = BOX_WORDS[i % BOX_WORDS.length]!
  test(`at ${vp.width} x ${vp.height}: a member whose prompt waits on its box asks on its tile, in Needs you, in the run's header and on the Needs you page, and nothing offers to answer it`, async ({ browser, api, state }) => {
    test.setTimeout(120_000)
    const phone = vp.width < 640
    const ctx = await browser.newContext({
      viewport: vp,
      ...(phone ? { hasTouch: true, isMobile: true } : {}),
      storageState: { cookies: [], origins: [{ origin: new URL(state.baseURL).origin, localStorage: [{ name: 'conductor.workbenchToken', value: state.token }, { name: 'conductor.displayName', value: 'Nate' }] }] },
      baseURL: state.baseURL,
    })
    try {
      const page = await ctx.newPage()
      const item = await routeAsking(ctx, page, api, message)

      // The run's page: core's tile asks, the question whole, answered in its terminal; the header counts one waiting on you.
      await page.goto(`/runs/${encodeURIComponent(runId)}?view=grid`)
      const ask = page.locator('[data-run-grid] [data-member="core"] [data-run-tile-ask]')
      await expect(ask).toHaveAttribute('data-ask-kind', 'terminal', { timeout: 30_000 })
      await expect(ask.locator('[data-run-tile-question]')).toHaveText(`core asks: ${message}`)
      // Said once: the sentence says where, and no line under it says it again; nothing to press.
      await expect(ask.locator('[data-run-tile-answer]')).toHaveCount(0)
      await expect(ask.locator('button')).toHaveCount(0)
      await ask.locator('[data-run-tile-question]').scrollIntoViewIfNeeded()
      await uncut(ask.locator('[data-run-tile-question]'))
      await expect(page.locator('[data-run-progress]')).toHaveAttribute('data-needs', '1')
      // The message bar: core asks, so its chip says to answer it first, and the line goes to lead alone.
      if (!phone) await expect(page.locator(`[data-message-bar] [data-message-chip="core"]`)).toHaveText(/core · answer it first$/)

      // The list's Needs you: the run's block, core's row with the sentence, its field saying to type in the terminal first, taking nothing.
      if (phone) await page.goto('/sessions')
      const list = page.locator(phone ? '[data-session-list="page"]' : '[data-session-list="sidebar"]')
      const row = list.locator(`[data-sidebar-section="needs"] [data-sidebar-run-block="${runId}"] [data-sidebar-row="s:${core!.id}"]`)
      await expect(row).toHaveAttribute('data-row-state', 'needs', { timeout: 30_000 })
      await expect(row.locator('[data-row-prompt]')).toHaveText(message)
      await expect(row.locator('[data-row-choice]')).toHaveCount(0)
      const field = row.locator('input[data-row-reply]')
      await expect(field).toHaveAttribute('placeholder', 'Type in the terminal first')
      await expect(field).toBeDisabled()
      await expect(row.locator('[data-row-reply-send]')).toBeDisabled()
      await row.locator('[data-row-prompt]').scrollIntoViewIfNeeded()
      await uncut(row.locator('[data-row-prompt]'))

      // The Needs you page: the item, with no action that would answer it; opened, its question whole and nothing to press.
      await page.goto('/decisions')
      const listed = page.locator(`[data-inbox-row="${item.ref}"]`).first()
      await expect(listed).toBeVisible({ timeout: 30_000 })
      await expect(listed.locator('[data-inbox-row-line]')).toHaveText(message)
      await expect(listed.getByText('Open the terminal', { exact: true })).toBeVisible()
      if (phone || !(await page.locator(`[data-inbox-item="${item.ref}"]`).isVisible())) await listed.click()
      const opened = page.locator(`[data-inbox-item="${item.ref}"]`)
      await expect(opened.locator('[data-inbox-question]')).toHaveText(message, { timeout: 30_000 })
      await expect(opened.locator('[data-inbox-action]')).toHaveCount(0)
      await opened.locator('[data-inbox-question]').scrollIntoViewIfNeeded()
      await uncut(opened.locator('[data-inbox-question]'))
    } finally {
      await ctx.close()
    }
  })
}
