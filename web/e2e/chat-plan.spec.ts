import type { Locator, Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, joined, launch, LONG_MS, openSession, readStub, say, STEP_MS, toChat, turnWith } from './chat-fixtures'
import type { OwnServer } from './own-server'

// A plan a chat's agent asks approval for with its own plan tool (issue 1371), against the chat's stub on a server of the spec's own:
// the stub puts the tool's call to the session's route as the prompt tool does, goes on once approved, and plans again with the words
// it was sent back with.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-plan')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const card = (page: Page) => page.locator('[data-chat-view] [data-permission-question]').last()
const approve = (page: Page) => card(page).locator('[data-agent-plan-approve]')
const box = (page: Page) => page.locator('[data-chat-box] textarea').first()
const send = (page: Page) => page.locator('[data-chat-box] button[type=submit]')

/** A chat of a new session, its first turn run. */
async function chat(page: Page, name: string, yolo = false): Promise<{ id: string; conv: string }> {
  let s: { id: string; agentSession?: { id?: string } }
  if (yolo) {
    s = await own.api.ok('POST', '/api/sessions', { agentId: 'asker-proto', name, yolo: true })
    sessions.push(s.id)
  } else s = (await launch(own.api, sessions, name, 'asker-proto')).s
  const view = await openSession(page, s.id)
  await firstTurn(page, own.api, s.id)
  await toChat(own.api, s.id, view)
  return { id: s.id, conv: s.agentSession?.id ?? '' }
}

/** The plan of `round` waits, its text drawn. */
async function waits(page: Page, round: number): Promise<Locator> {
  const q = card(page)
  await expect(q.locator('[data-agent-plan-text]')).toContainText(`Plan ${round}`, { timeout: LONG_MS })
  await expect(q).toHaveAttribute('data-permission-state', 'open')
  return q
}

test('a plan reads as a plan, is sent back in the box and approved, and a viewer sees it with no answer', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const second = await dayPage(browser, { server: own.started, width: 390, height: 844 })
  let guest: Awaited<ReturnType<typeof joined>> | undefined
  try {
    const { id, conv } = await chat(page, 'e2e chat plan')
    await second.goto(page.url())
    guest = await joined(browser, own, id, 'view')
    // A line begun before the plan came, in another window: a message still.
    await box(second).fill('begun before')
    await say(page, 'ask plan wild')
    budget(20 * STEP_MS + 8 * LONG_MS)
    for (const p of [page, second, guest.g]) {
      const q = await waits(p, 1)
      const text = q.locator('[data-agent-plan-text]')
      await expect(text.getByRole('heading', { name: 'Plan 1' })).toBeVisible()
      await expect(text.locator('ul > li')).toHaveText([/Create hello\.txt/, 'Say hello'])
      // As in a reply: a link is https alone, no picture, no raw HTML.
      await expect(text.locator('a')).toHaveCount(1)
      await expect(text.locator('a')).toHaveAttribute('href', 'https://example.invalid/')
      await expect(text.locator('img, b')).toHaveCount(0)
      expect(await q.innerText()).not.toMatch(/Use a tool|ExitPlanMode|planFilePath|\{"/)
      expect(await q.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    }
    await expect(send(second)).toHaveText('Send')
    await expect(guest.g.locator('[data-agent-plan-approve]')).toHaveCount(0)
    await expect(card(guest.g).locator('[data-permission-operator-only]')).toBeVisible()
    // Not a chat that goes on unasked: nothing says it is.
    await expect(card(page).locator('[data-agent-plan-unasked]')).toHaveCount(0)
    await expect(approve(page)).toBeEnabled()
    const row = page.locator(`#dashboard-sidebar-main [data-sidebar-row="s:${id}"]`).first()
    await expect(row).toContainText('The agent has a plan for you to approve.')
    await card(page).locator('[data-agent-plan-written]').click()
    await expect(card(page).locator('[data-agent-plan-source]')).toContainText('# Plan 1\n\n- Create `hello.txt`', { useInnerText: true })

    // What should be different: the chat's own box, a line break in it, longer than a deny's message may be.
    const words = `Use tabs.\nNot spaces. ${'And say why. '.repeat(50)}End`
    expect(words.length).toBeGreaterThan(500)
    await expect(box(page)).toHaveAttribute('placeholder', 'Write what should be different')
    await box(page).fill(words)
    await expect(send(page)).toHaveText('Send back')
    await send(page).click()
    await expect.poll(() => readStub(own, conv, 'denied'), { timeout: LONG_MS }).toBe(words)
    const first = page.locator('[data-agent-plan]').first()
    await expect(first.locator('[data-permission-end]')).toHaveText(/^Sent back by .+\. Only you see your answer\.$/, { timeout: LONG_MS })
    await expect(first.locator('[data-agent-plan-typed]')).toHaveText(words)
    for (const p of [second, guest.g]) {
      const q = p.locator('[data-agent-plan]').first()
      await expect(q.locator('[data-permission-end]')).toHaveText(/^Sent back by .+\.$/, { timeout: LONG_MS })
      await expect(q).not.toContainText('Not spaces')
    }

    // It plans again with them; one press approves it, and the agent goes on.
    const again = await waits(page, 2)
    await expect(again.locator('[data-agent-plan-text]')).toContainText('Not spaces')
    await approve(page).click()
    await expect(page.locator('[data-chat-view]')).toContainText('stub builds the plan', { timeout: LONG_MS })
    for (const p of [page, second, guest.g]) await expect(card(p).locator('[data-permission-end]')).toHaveText(/^Plan approved by .+\.$/, { timeout: LONG_MS })
    await expect(row).not.toContainText('plan for you to approve')
    await expect(box(second)).toHaveValue('begun before')
    await expect(send(second)).toHaveText('Send')
    await box(second).press('Enter')
    await expect(page.locator('[data-chat-view]')).toContainText('stub chat: begun before', { timeout: LONG_MS })
  } finally {
    await guest?.ctx.close()
    await second.context().close()
    await page.context().close()
  }
})

test('on a phone every long word of a plan wraps inside its card, and a table still scrolls', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 390, height: 844, touch: true })
  try {
    await chat(page, 'e2e chat plan phone')
    await say(page, 'ask plan names')
    budget(6 * STEP_MS + 2 * LONG_MS)
    const text = (await waits(page, 1)).locator('[data-agent-plan-text]')
    await expect(text.locator('p > code, li > code, h2 > code').filter({ hasText: 'useSessionConnection.test.ts' })).toHaveCount(5)
    await expect(text.locator('strong')).toHaveText(/longlong$/)
    await expect(text).toContainText('https://example.invalid/longlong')
    await expect(text.locator('td')).toHaveCount(9)
    // Every line of text outside the table ends inside the plan's own box.
    const past = await text.evaluate((el) => {
      const right = el.getBoundingClientRect().right
      const out: string[] = []
      const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
      while (walk.nextNode()) {
        const n = walk.currentNode
        if (n.parentElement!.closest('table')) continue
        const r = document.createRange()
        r.selectNodeContents(n)
        if (Array.from(r.getClientRects()).some((b) => b.right > right)) out.push(n.textContent ?? '')
      }
      return out
    })
    expect(past).toEqual([])
    expect(await text.locator('table').evaluate((el) => el.scrollWidth > el.clientWidth && el.getBoundingClientRect().right <= el.closest('[data-agent-plan-text]')!.getBoundingClientRect().right)).toBe(true)
  } finally {
    await page.context().close()
  }
})

test('a long plan opens at its first line, approved by the keyboard; where the agent then asks nobody the card says so, whatever the switch', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  // The Yolo switch as the page reads it: on, and turned off while the plan waits (the server reads its own only as it starts).
  let yolo = true
  await page.route('**/api/catalog', async (route) => {
    const r = await route.fetch()
    await route.fulfill({ response: r, json: { ...(await r.json()), yoloDefault: yolo } })
  })
  try {
    await chat(page, 'e2e chat plan long', true)
    await say(page, 'ask plan long')
    budget(10 * STEP_MS + 4 * LONG_MS)
    const q = await waits(page, 1)
    // The card's top at the pane's, its end below.
    const place = () => q.evaluate((el) => {
      const c = el.getBoundingClientRect(), s = el.closest('[data-chat-scroll]')!.getBoundingClientRect()
      return { top: Math.round(c.top - s.top), past: c.bottom > s.bottom }
    })
    await expect.poll(async () => { const p = await place(); return p.past && p.top >= 0 && p.top < 40 }, { timeout: STEP_MS }).toBe(true)
    const said = q.locator('[data-agent-plan-unasked]')
    await expect(said).toHaveText(/^.+ builds it without asking again$/)
    yolo = false
    await page.reload()
    await expect((await waits(page, 1)).locator('[data-agent-plan-unasked]')).toBeVisible()
    await approve(page).focus()
    await page.keyboard.press('Enter')
    await expect(page.locator('[data-chat-view]')).toContainText('stub builds the plan', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test('on a phone a plan sent back with a few lines: the new one opens at its first line with no press, and the hint reads whole', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 390, height: 844, touch: true })
  try {
    await chat(page, 'e2e chat plan phone back')
    await say(page, 'ask plan long')
    budget(10 * STEP_MS + 4 * LONG_MS)
    const q = await waits(page, 1)
    await expect(box(page)).toHaveAttribute('placeholder', 'Write what should be different')
    // The hint's width in the field's own font, and the room the field has for it.
    const hint = await box(page).evaluate((el: HTMLTextAreaElement) => {
      const css = getComputedStyle(el)
      const pen = document.createElement('canvas').getContext('2d')!
      pen.font = css.font
      return { words: pen.measureText(el.placeholder).width, room: el.clientWidth - parseFloat(css.paddingLeft) - parseFloat(css.paddingRight) }
    })
    expect(hint.words, JSON.stringify(hint)).toBeLessThan(hint.room)
    // Read to its end, then sent back.
    const scroll = page.locator('[data-chat-scroll]')
    await scroll.evaluate((el) => (el.scrollTop = el.scrollHeight))
    await expect(q.locator('[data-agent-plan-approve]')).toBeInViewport({ ratio: 1 })
    await box(page).fill('Use tabs.\nNot spaces.\nSay why.')
    await expect(send(page)).toHaveText('Send back')
    await send(page).click()
    const opens = async (round: number) => {
      const next = await waits(page, round)
      await expect(page.locator('[data-agent-plan-typed]')).toHaveCount(round - 1)
      await expect
        .poll(() => next.evaluate((el) => {
          const c = el.getBoundingClientRect(), s = el.closest('[data-chat-scroll]')!.getBoundingClientRect()
          const top = Math.round(c.top - s.top)
          return c.bottom > s.bottom && top >= 0 && top < 40 ? 'opens at its first line' : `top ${top}, bottom ${Math.round(c.bottom - s.bottom)} past`
        }))
        .toBe('opens at its first line')
      await expect(page.locator('[data-chat-permission-show]')).toHaveCount(0)
    }
    await opens(2)
    await expect(page.locator('[data-agent-plan-typed]')).toHaveText('Use tabs.\nNot spaces.\nSay why.')
    // Sent back from its first line, far from the end: the next one opens so too.
    budget(4 * STEP_MS + 2 * LONG_MS)
    await box(page).fill('Shorter.')
    await expect(send(page)).toHaveText('Send back')
    await send(page).click()
    await opens(3)
  } finally {
    await page.context().close()
  }
})

test("a plan past its bound keeps a call's card; one changed after its call is asked again by the agent", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  try {
    const { conv } = await chat(page, 'e2e chat plan large')
    await say(page, 'ask plan large')
    budget(8 * STEP_MS + 5 * LONG_MS)
    const q = card(page)
    await expect(q.locator('[data-permission-words]')).toHaveText('Use a tool?', { timeout: LONG_MS })
    await expect(page.locator('[data-agent-plan]')).toHaveCount(0)
    await expect(box(page)).not.toHaveAttribute('placeholder', /different/)
    await expect(q.locator('[data-permission-buttons] button')).toHaveText(['Allow once', 'Deny'])
    await q.locator('[data-permission-deny]').click()
    await expect(q.locator('[data-permission-end]')).toHaveText(/^Denied/, { timeout: LONG_MS })
    await expect(page.locator('[data-chat-view]')).toContainText('stub chat: ask plan large', { timeout: LONG_MS })

    await say(page, 'ask plan changed')
    await waits(page, 2)
    expect(readStub(own, conv, 'denied')).toContain('The plan changed after you asked')
    await approve(page).click()
    await expect(page.locator('[data-agent-plan]').last().locator('[data-permission-end]')).toHaveText(/^Plan approved/, { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test('a chat longer than a replay with five plans, loaded again, shows them all and its first message, and the open one is approved', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  try {
    await chat(page, 'e2e chat plan history')
    // Past the 256 KiB a replay sends: each message and the reply that repeats it are an entry of about 3.6 KB.
    const messages = 84
    for (let i = 1; i <= messages; i++) {
      budget(LONG_MS)
      await say(page, `message ${i} of the history ${'x'.repeat(3600)}`)
      await expect(turnWith(page, `stub chat: message ${i} of`)).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    }
    await say(page, 'ask plan small')
    budget(12 * STEP_MS + 12 * LONG_MS)
    for (let round = 1; round <= 4; round++) {
      await waits(page, round)
      await box(page).fill(`not plan ${round}`)
      await send(page).click()
    }
    await waits(page, 5)
    await page.reload()
    const plans = page.locator('[data-agent-plan]')
    await expect(plans).toHaveCount(5, { timeout: LONG_MS })
    for (let round = 1; round <= 5; round++) await expect(plans.nth(round - 1).locator('[data-agent-plan-text]')).toContainText(`Plan ${round}`, { timeout: LONG_MS })
    await expect(page.locator('[data-agent-plan-unread]')).toHaveCount(0)
    await expect(page.locator('[data-chat-view]')).toContainText('stub chat: message 1 of', { timeout: LONG_MS })
    await approve(page).click()
    await expect(page.locator('[data-chat-view]')).toContainText('stub builds the plan', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test('words sent as the connection goes come back into the box, still the plan\'s, and sent again they reach the agent', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  try {
    // The page's first answer never reaches the server: its connection goes with it.
    let lost = 0
    await page.routeWebSocket(
      (url) => url.pathname.startsWith('/ws/sessions/'),
      (ws) => {
        const server = ws.connectToServer()
        ws.onMessage((m) => {
          if (!lost && typeof m !== 'string' && m[0] === 0x03 && m.includes('"permission_answer"')) {
            lost++
            void server.close()
            void ws.close()
          } else server.send(m)
        })
      },
    )
    const { conv } = await chat(page, 'e2e chat plan lost words')
    await say(page, 'ask plan small')
    budget(8 * STEP_MS + 5 * LONG_MS)
    await waits(page, 1)
    await box(page).fill('Use tabs.\nNot spaces.')
    await send(page).click()
    await expect.poll(() => lost).toBe(1)
    await page.getByRole('button', { name: 'Reconnect', exact: true }).click({ timeout: LONG_MS })
    await expect(approve(page)).toBeEnabled({ timeout: LONG_MS })
    await expect(box(page)).toHaveValue('Use tabs.\nNot spaces.')
    await expect(send(page)).toHaveText('Send back')
    await send(page).click()
    await expect.poll(() => readStub(own, conv, 'denied'), { timeout: LONG_MS }).toBe('Use tabs.\nNot spaces.')
    await waits(page, 2)
  } finally {
    await page.context().close()
  }
})
