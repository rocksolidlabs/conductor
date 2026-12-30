import type { Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, joined, launch, LONG_MS, openSession, readStub, release, say, STEP_MS, toChat, turnWith } from './chat-fixtures'
import type { OwnServer } from './own-server'

// After Stop in a chat, a message that waited is held, not sent (issue 1382), against the chat's stub: the held line stands above the
// field in every window, its buttons where the line is the window's own or the operator's page shows it; a new line goes alone; Send it now sends it and Take it back removes it;
// a move to the terminal gives it back to the field of the window that wrote it, and nothing types it. What was sent is what the
// stub was written (<conversation>.txt), never what the page shows.
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-held')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

const heldRows = (page: Page) => page.locator('[data-chat-view] [data-chat-prompt]').filter({ hasText: 'Held, not sent.' })
/** The lines whose turns the agent went through, in order: the stopped one is in none, any other the agent is written is. */
const written = (conv: string) => readStub(own, conv, 'txt').split('\n').filter((l) => l.startsWith('chat: ')).map((l) => l.slice(6))

/** A chat on a turn held at the stub's gate, the lines waiting behind it, then stopped: the lines are held. */
async function stopped(page: Page, name: string, lines: string[]) {
  const { s, conv } = await launch(own.api, sessions, name)
  const view = await openSession(page, s.id)
  await firstTurn(page, own.api, s.id)
  await toChat(own.api, s.id, view)
  budget(6 * STEP_MS + 2 * LONG_MS)
  await say(page, 'hold here')
  await expect.poll(() => readStub(own, conv, 'held'), { timeout: LONG_MS }).toContain('held')
  for (const l of lines) {
    await say(page, l)
    await expect(page.locator('[data-chat-prompt]').filter({ hasText: l })).toContainText('Sends when the turn ends.', { timeout: STEP_MS })
  }
  await page.locator('[data-chat-stop]').click()
  await expect(heldRows(page)).toHaveCount(lines.length, { timeout: LONG_MS })
  await expect(page.locator('[data-chat-stop]')).toHaveCount(0, { timeout: LONG_MS })
  return { s, conv, view }
}

test('a line that waited is held after Stop, in every window; a new one goes alone; Send it now sends it, Take it back removes it', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  let guest: Awaited<ReturnType<typeof joined>> | undefined
  try {
    const { s, conv } = await stopped(page, 'e2e held line', ['also the docs', 'and the tests'])
    budget(14 * STEP_MS + 5 * LONG_MS)
    guest = await joined(browser, own, s.id, 'view')
    const { g } = guest
    // A view-only window sees them and has neither button; the writer's, the operator's page, has both on each.
    await expect(heldRows(g)).toHaveCount(2, { timeout: LONG_MS })
    await expect(g.locator('[data-chat-held-send], [data-chat-held-back]')).toHaveCount(0)
    await expect(heldRows(page).locator('[data-chat-held-send]')).toHaveCount(2)
    await expect(heldRows(page).locator('[data-chat-held-back]')).toHaveCount(2)

    // A control link's window has neither on the operator's lines.
    const priya = await joined(browser, own, s.id, 'control')
    try {
      await expect(heldRows(priya.g)).toHaveCount(2, { timeout: LONG_MS })
      await expect(priya.g.locator('[data-chat-held-send], [data-chat-held-back]')).toHaveCount(0)
    } finally {
      await priya.ctx.close()
    }

    // A new line goes at once, alone; the held ones stay held, under its turn and above the field.
    await say(page, 'something else')
    await expect(page.locator('[data-chat-turn]').filter({ hasText: 'stub chat: something else' })).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    expect(written(conv)).toEqual(['something else'])
    await expect(heldRows(page)).toHaveCount(2)
    await expect(page.locator('[data-chat-turn]').last().locator('[data-chat-prompt-text]')).toHaveText(['also the docs', 'and the tests'])
    // At each size the rows and their buttons are inside the window, above the field.
    for (const size of [{ width: 2000, height: 810 }, { width: 390, height: 844 }, { width: 1440, height: 900 }]) {
      await page.setViewportSize(size)
      const back = heldRows(page).last().locator('[data-chat-held-back]')
      // A window made smaller keeps where the conversation was scrolled: down to the end, as a person would.
      await back.scrollIntoViewIfNeeded()
      await expect(back).toBeInViewport({ ratio: 1 })
      await expect
        .poll(async () => {
          const [b, f] = [await back.boundingBox(), await page.locator('[data-chat-box]').boundingBox()]
          return !!b && !!f && b.y + b.height <= f.y && b.x + b.width <= size.width
        })
        .toBe(true)
      await page.screenshot({ path: test.info().outputPath(`held-${size.width}.png`) })
    }

    // Take it back: gone from every window, never sent, and not put in the field.
    await heldRows(page).filter({ hasText: 'and the tests' }).locator('[data-chat-held-back]').click()
    await expect(heldRows(page)).toHaveCount(1)
    await expect(heldRows(g)).toHaveCount(1)
    await expect(page.locator('[data-chat-view]')).not.toContainText('and the tests')
    await expect(page.locator('[data-chat-box] textarea')).toHaveValue('')

    // Send it now: sent, drawn where it went, after the line that went before it.
    await heldRows(page).locator('[data-chat-held-send]').click()
    const turn = page.locator('[data-chat-turn]').filter({ hasText: 'stub chat: also the docs' })
    await expect(turn).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(turn.locator('[data-chat-prompt-text]')).toHaveText('also the docs')
    await expect(heldRows(page)).toHaveCount(0)
    await expect(heldRows(g)).toHaveCount(0)
    expect(written(conv)).toEqual(['something else', 'also the docs'])
  } finally {
    await guest?.ctx.close()
    await page.context().close()
  }
})

test('a press the owner answers "no longer held" ends that row\'s buttons, though the page never heard what became of it', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const other = await dayPage(browser, { server: own.started, width: 1280, height: 800 })
  try {
    // The page's TRANSCRIPT frames (0x0b) are lost while `lost`: it still shows the line held when another window has taken it back.
    let lost = false
    await page.routeWebSocket(
      (url) => url.pathname.startsWith('/ws/sessions/'),
      (ws) => {
        ws.connectToServer().onMessage((m) => {
          if (!(lost && typeof m !== 'string' && m[0] === 0x0b)) ws.send(m)
        })
      },
    )
    const { s } = await stopped(page, 'e2e held line gone', ['also the docs'])
    await openSession(other, s.id, 'protocol')
    budget(4 * STEP_MS + LONG_MS)
    await expect(heldRows(other)).toHaveCount(1, { timeout: LONG_MS })
    lost = true
    await heldRows(other).locator('[data-chat-held-back]').click()
    await expect(heldRows(other)).toHaveCount(0)
    await heldRows(page).locator('[data-chat-held-back]').click()
    await expect(page.locator('[data-chat-view]')).toContainText('That message is no longer held.')
    await expect(page.locator('[data-chat-held-send], [data-chat-held-back]')).toHaveCount(0)
  } finally {
    await other.context().close()
    await page.context().close()
  }
})

test('Terminal pressed while a line is held: it switches, the line is back in the field of the window that wrote it, and nothing types it', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  const other = await dayPage(browser, { server: own.started, width: 1280, height: 800 })
  try {
    const { s, conv, view } = await stopped(page, 'e2e held line moved', ['also the docs'])
    const second = await openSession(other, s.id, 'protocol')
    budget(8 * STEP_MS + 5 * LONG_MS)
    await expect(heldRows(other)).toHaveCount(1, { timeout: LONG_MS })
    await page.locator('[data-way-switch] [data-way-side="terminal"]').click()
    await expect(view).toHaveAttribute('data-session-way', 'terminal', { timeout: LONG_MS })
    await expect(second).toHaveAttribute('data-session-way', 'terminal', { timeout: LONG_MS })
    // The terminal takes a line typed after the move, and that one alone: the held one was not typed before it.
    await firstTurn(page, own.api, s.id, 'typed by hand')
    await expect.poll(() => readStub(own, conv, 'txt')).toContain('typed by hand')
    expect(readStub(own, conv, 'txt')).not.toContain('also the docs')
    await toChat(own.api, s.id, view)
    await expect(page.locator('[data-chat-box] textarea')).toHaveValue('also the docs', { timeout: LONG_MS })
    await expect(second).toHaveAttribute('data-session-way', 'protocol', { timeout: LONG_MS })
    await expect(other.locator('[data-chat-box] textarea')).toHaveValue('')
    await expect(heldRows(page)).toHaveCount(0)
    expect(readStub(own, conv, 'txt')).not.toContain('also the docs')
    release(own, conv)
  } finally {
    await other.context().close()
    await page.context().close()
  }
})

test('a held line taken back after a long chat: loaded again, every message stands and the other line is still held (#1415)', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  try {
    await stopped(page, 'e2e held long chat', ['also the docs', 'and the tests'])
    // Past the 256 KiB a replay sends: each message and the reply that repeats it are an entry of about 3.6 KB.
    const messages = 84
    for (let i = 1; i <= messages; i++) {
      budget(LONG_MS)
      await say(page, `message ${i} of the history ${'x'.repeat(3600)}`)
      await expect(turnWith(page, `stub chat: message ${i} of`)).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    }
    // An old entry whose change is the newest: the replay brings it with the last messages.
    budget(4 * STEP_MS + 3 * LONG_MS)
    await heldRows(page).filter({ hasText: 'also the docs' }).locator('[data-chat-held-back]').click()
    await expect(heldRows(page)).toHaveCount(1, { timeout: LONG_MS })
    await page.reload()
    const replies = async () => {
      const text = (await page.locator('[data-chat-view]').textContent()) ?? ''
      return Array.from({ length: messages }, (_, i) => i + 1).filter((i) => !text.includes(`stub chat: message ${i} of`))
    }
    await expect.poll(replies, { timeout: LONG_MS }).toEqual([])
    await expect(heldRows(page)).toHaveCount(1)
    await expect(heldRows(page)).toContainText('and the tests')
  } finally {
    await page.context().close()
  }
})

test('a chat of many short messages is whole after a reload, and in a window whose connection was cut while more came (#1448)', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const other = await dayPage(browser, { server: own.started })
  // The seam: every WebSocket the second window opens is kept, so that the test can drop the session's.
  await other.addInitScript(() => {
    const Native = window.WebSocket
    const kept: Array<InstanceType<typeof Native>> = []
    ;(window as unknown as { __sockets: typeof kept }).__sockets = kept
    window.WebSocket = class extends Native {
      constructor(url: string | URL, protocols?: string | string[]) {
        super(url, protocols)
        kept.push(this)
      }
    } as typeof Native
  })
  try {
    const { s } = await launch(own.api, sessions, 'e2e many short messages')
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    await toChat(own.api, s.id, view)
    const reply = (i: number) => `stub chat: short message ${i}.`
    const send = async (i: number) => {
      budget(LONG_MS)
      await say(page, `short message ${i}.`)
      await expect(turnWith(page, reply(i))).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    }
    /** Every reply up to the n-th stands in the window, each in a turn of its own that is done. */
    const whole = async (p: Page, n: number) => {
      budget(2 * LONG_MS)
      const turns = p.locator('[data-chat-turn][data-turn-outcome="done"]').filter({ hasText: 'stub chat: short message' })
      await expect(turns).toHaveCount(n, { timeout: LONG_MS })
      for (const [i, text] of (await turns.allTextContents()).entries()) expect(text).toContain(reply(i + 1))
    }
    // About four entries a message: past the 100 entries a page takes, far below the replay's 256 KiB.
    const messages = 32
    for (let i = 1; i <= messages; i++) await send(i)
    expect(Number(await page.locator('[data-chat-view]').getAttribute('data-chat-entries'))).toBeGreaterThan(100)
    await page.reload()
    await whole(page, messages)

    // The second window's connection is cut, and brought back between two of five more.
    await openSession(other, s.id, 'protocol')
    await whole(other, messages)
    budget(2 * LONG_MS + STEP_MS)
    await other.evaluate((id) => {
      const kept = (window as unknown as { __sockets: Array<{ url: string; close: () => void }> }).__sockets
      kept.filter((w) => w.url.includes(`/ws/sessions/${id}`)).at(-1)?.close()
    }, s.id)
    const again = other.getByRole('button', { name: 'Reconnect', exact: true })
    await expect(again).toBeVisible({ timeout: LONG_MS })
    for (let i = 1; i <= 3; i++) await send(messages + i)
    await again.click()
    for (let i = 4; i <= 5; i++) await send(messages + i)
    await whole(other, messages + 5)
    await whole(page, messages + 5)
  } finally {
    await other.context().close()
    await page.context().close()
  }
})
