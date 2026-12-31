import type { Page } from '@playwright/test'
import { type Api, expect, openAnswered, test, type Session } from './fixtures'
import { stubFiles } from './held-helpers'

// Needs you, a line typed as a question's answer (#1405), sent to a real session of the suite's server: by Send and by Enter it is
// entered into the session once and leaves the field; refused (the question was set aside while the page still showed it), it stays in
// the field as it was typed, the card says why, and the session gets nothing.

const made: string[] = []
test.afterEach(async ({ api }) => {
  for (const id of made.splice(0)) await api.stopSession(id)
})

/** A question that takes a line and has no choices, on a session of its own. */
async function lineQuestion(api: Api, home: string, name: string) {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name })
  made.push(s.id)
  const q = (await api.ok<{ attention: { id: string } }>('POST', `/api/sessions/${s.id}/attention`, { state: 'needs_input', message: 'Which name?' })).attention.id
  // The session's record as it is now: the agent's own id, which names the stub's transcript, comes with its start.
  await expect.poll(async () => (await api.session(s.id)).agentSession?.id ?? '', { message: "the agent's session is known" }).not.toBe('')
  return { s, ref: `question:${s.id}/${q}`, stub: stubFiles(home, await api.session(s.id)) }
}

function parts(page: Page, ref: string) {
  const card = page.locator(`[data-inbox-item="${ref}"]`)
  return { card, field: card.locator('input[data-inbox-line-input]'), send: card.locator('[data-inbox-line-send]') }
}

const WAYS = ['Send', 'Enter'] as const
const press = (page: Page, way: (typeof WAYS)[number], p: ReturnType<typeof parts>) => (way === 'Send' ? p.send.click() : page.keyboard.press('Enter'))

for (const way of WAYS) {
  test(`a line typed on the open item is sent by ${way}: entered into its session once`, async ({ page, api, state }) => {
    const o = await lineQuestion(api, state.home, `line by ${way}`)
    const line = `the name by ${way}`
    await page.goto(`/decisions?item=${encodeURIComponent(o.ref)}`)
    const p = parts(page, o.ref)
    await expect(p.send).toBeDisabled()
    await p.field.fill(line)
    await expect(p.send).toBeEnabled()
    await press(page, way, p)
    await expect.poll(() => o.stub.entered(line), { message: 'the line is entered into the session' }).toBe(true)
    // Taken: the page leaves it; opened again, its steps say so, and the field is gone with the question.
    await openAnswered(page, o.ref)
    await expect(p.card.locator('[data-step="validated"]')).toHaveAttribute('data-step-state', 'done')
    await expect(p.field).toHaveCount(0)
    expect(o.stub.typedLines().split('\n').filter((l) => l === line)).toHaveLength(1)
  })

  test(`a line sent by ${way} and refused stays in the field, and nothing reaches its session`, async ({ page, api, state }) => {
    const o = await lineQuestion(api, state.home, `refused by ${way}`)
    const line = `kept after ${way}`
    // The page holds the item as it read it (a seam: every later read of it answers that copy), so the question it shows is one the
    // session has set aside since.
    const shown = await api.ok<unknown>('GET', `/api/inbox/item?ref=${encodeURIComponent(o.ref)}`)
    await page.route((u) => u.pathname === '/api/inbox/item' && u.searchParams.get('ref') === o.ref, (route) => route.fulfill({ json: shown }))
    await page.goto(`/decisions?item=${encodeURIComponent(o.ref)}`)
    const p = parts(page, o.ref)
    await p.field.fill(line)
    // The board has rested: the press below is refused by the session, not swallowed here.
    await expect(p.send).toBeEnabled()
    await api.ok('POST', `/api/sessions/${o.s.id}/attention`, { state: 'working' })
    await expect(page.locator(`[data-inbox-row="${o.ref}"]`)).toHaveCount(0)
    await expect(p.field).toHaveValue(line)
    await press(page, way, p)
    await expect(p.card.locator('[data-inbox-refusal]')).toBeVisible()
    await expect(p.field).toHaveValue(line)
    await expect(p.field).toBeEnabled()
    await expect(p.send).toBeEnabled()
    expect(o.stub.entered(line), 'nothing was entered into the session').toBe(false)
  })
}
