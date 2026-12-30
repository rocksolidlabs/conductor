import { spawn } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Browser, Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, joined, launch, LONG_MS, openSession, readStub, release, say, STEP_MS, toChat, turnWith } from './chat-fixtures'
import type { OwnServer } from './own-server'

// A chat drawn as rows (#1251), against the chat's stub on a server of the spec's own: a person's message and the agent's reply as
// rows with their pictures and names; a fenced block framed with its language and line count, coloured, and its Copy read back off
// the clipboard as the EXACT code, a numbered step's block's Copy its lines as drawn, a fence inside a quote framed with no Copy, the
// head kept at the pane's top while its block is in view, the box's frame ringed while it has the keyboard; Copy reply the same for the reply's words; Ask again on a typed line with nothing to expand,
// sending it once as written, and absent while a turn runs, for a line with a command or a file, and on a link's page; the move's notice with Open the terminal, which moves the session;
// the first-time note out of the conversation and under About Chat; the Session view first in the rail, its sections, and a code row
// bringing its block into view; on a phone no line for Enter, the body at the row's left, 44 px targets, the box's Send beside its
// field at rest, and the Session view reached as a sheet; a link's page naming the agent; and a block's copy, a long one, a short one and
// one in a numbered step, judged output by the server's copied-output check. Each step raises the test's timeout by its own waits' caps (budget).
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []
let id = ''
let conv = ''

/** The stub's words for a message naming fibonacci (web/e2e/stub-protocol.mjs, FIBONACCI): what Copy reply writes, exactly. */
const FIBONACCI = [
  'Here is the classic recursive version in Python:',
  '',
  '```python',
  'def fib(n):',
  '    if n < 2:',
  '        return n',
  '    return fib(n - 1) + fib(n - 2)',
  '',
  'print([fib(i) for i in range(10)])  # [0, 1, 1, 2, 3, 5, 8, 13, 21, 34]',
  '```',
  '',
  'The base case returns `n` itself for 0 and 1; every other value is the sum of the two before it.',
  '',
  'This version recomputes the same values many times, so it takes exponential time and `fib(35)` is already noticeably slow. Caching the results fixes that while keeping the recursion:',
  '',
  '```python',
  'from functools import lru_cache',
  '',
  '@lru_cache(maxsize=None)',
  'def fib(n):',
  '    if n < 2:',
  '        return n',
  '    return fib(n - 1) + fib(n - 2)',
  '```',
  '',
  "Each value is now computed once, so it runs in linear time. Python's default recursion limit still caps a cold call at `n` of roughly 1000.",
  '',
  'To time it from a shell:',
  '',
  '```sh',
  'python3 fib.py 30',
  'time python3 fib.py',
  '```',
  '',
  'To keep a timing:',
  '',
  '1. Save the timings to a file:',
  '',
  '   ```sh',
  '   python3 fib.py 25',
  '   time python3 fib.py 25',
  '   ```',
  '',
  'A run prints:',
  '',
  '> ```text',
  '> [0, 1, 1, 2, 3, 5, 8, 13, 21, 34]',
  '> ```',
  '',
  "If you'd like it in a different language, tell me which one.",
].join('\n')
const FIRST_BLOCK = 'def fib(n):\n    if n < 2:\n        return n\n    return fib(n - 1) + fib(n - 2)\n\nprint([fib(i) for i in range(10)])  # [0, 1, 1, 2, 3, 5, 8, 13, 21, 34]'
const SECOND_BLOCK = 'from functools import lru_cache\n\n@lru_cache(maxsize=None)\ndef fib(n):\n    if n < 2:\n        return n\n    return fib(n - 1) + fib(n - 2)'
/** The short shell block: two lines of at least 16 bytes each, under 64 bytes in all. */
const SHORT_BLOCK = 'python3 fib.py 30\ntime python3 fib.py'
/** The short block in a numbered step, as drawn: its lines without the step's indentation. */
const STEP_BLOCK = 'python3 fib.py 25\ntime python3 fib.py 25'
const MESSAGE = 'can you show me a recursive function that calculates the fibonacci sequence'
/** What the clipboard holds before each copy: a copy that writes nothing leaves it, and fails every exact expectation. */
const BEFORE = 'the clipboard before the copy'
/** What the judged copies were copied off, for the last test. */
let copiedBlock = ''
let copiedShort = ''
let copiedStep = ''

/** The day's page as Ada, its clipboard open to the page: the next load reads her name. */
async function adaPage(browser: Browser, o: { width?: number; height?: number; touch?: boolean } = {}): Promise<Page> {
  const page = await dayPage(browser, { server: own.started, width: o.width ?? 1440, height: o.height ?? 900, touch: o.touch })
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(own.started.baseURL).origin })
  await page.evaluate(() => localStorage.setItem('conductor.displayName', 'Ada'))
  return page
}

/** Presses `copy` and reads the clipboard back once the copy has written it (it no longer holds what was put there before). */
async function copied(page: Page, copy: () => Promise<void>): Promise<string> {
  budget(2 * STEP_MS)
  await page.evaluate((t) => navigator.clipboard.writeText(t), BEFORE)
  await copy()
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText()), { timeout: STEP_MS }).not.toBe(BEFORE)
  return page.evaluate(() => navigator.clipboard.readText())
}

test.beforeAll(async ({ browser }) => {
  test.setTimeout(240_000)
  own = await chatServer('chat-rows')
  const made = await launch(own.api, sessions, 'rows')
  id = made.s.id
  conv = made.conv
  const page = await adaPage(browser)
  try {
    const view = await openSession(page, id)
    await firstTurn(page, own.api, id)
    await toChat(own.api, id, view)
    // Typed by the person on a chat whose box may expand a line: it goes for the agent to expand, and holds nothing to expand.
    await say(page, MESSAGE)
    await expect(turnWith(page, 'lru_cache')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
  } finally {
    await page.context().close()
  }
})

test.afterAll(async () => {
  for (const sid of sessions) await own.api.stopSession(sid)
  await own.stop()
})

test("a chat's messages are rows with their pictures and names, its code framed, coloured and copied exactly, its reply copied whole", async ({ browser }) => {
  const page = await adaPage(browser)
  try {
    await openSession(page, id, 'protocol')
    budget(14 * STEP_MS + LONG_MS)
    const chat = page.locator('[data-chat-view]')
    const turn = turnWith(page, 'lru_cache')
    await expect(turn).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    // The person's row: their initials as the picture, their name above the text.
    const mine = turn.locator('[data-chat-prompt]')
    await expect(mine.locator('[data-chat-prompt-name]')).toHaveText('Ada')
    await expect(mine.locator('[data-chat-prompt-picture]')).toHaveText('AD')
    await expect(mine.locator('[data-chat-prompt-text]')).toHaveText(MESSAGE)
    // The agent's row: its monogram, as the sidebar's rail draws it, and its name, as the page names it.
    const reply = turn.locator('[data-chat-reply]')
    await expect(reply.locator('[data-chat-reply-picture]')).toHaveText('CL')
    await expect(reply.locator('[data-chat-reply-name]')).toHaveText('claude-proto')
    // No bubble at the right: both rows start at the column's left, and the person's spans it.
    const [p, r, col] = await Promise.all([mine.boundingBox(), reply.boundingBox(), chat.locator('[data-chat-scroll] > div').boundingBox()])
    expect(Math.abs(p!.x - r!.x)).toBeLessThan(1)
    expect(Math.abs(p!.x - col!.x)).toBeLessThan(1)
    expect(p!.width).toBeGreaterThan(col!.width - 1)

    // Five framed blocks, each its head; the two in Python coloured once shiki has drawn them.
    const blocks = reply.locator('[data-chat-code]')
    await expect(blocks).toHaveCount(5)
    await expect(blocks.nth(0).locator('[data-chat-code-head]')).toHaveText('python · 6 lines')
    await expect(blocks.nth(1).locator('[data-chat-code-head]')).toHaveText('python · 7 lines')
    await expect(blocks.nth(2).locator('[data-chat-code-head]')).toHaveText('sh · 2 lines')
    await expect(blocks.nth(3).locator('[data-chat-code-head]')).toHaveText('sh · 2 lines')
    await expect(blocks.nth(4).locator('[data-chat-code-head]')).toHaveText('text · 1 line')
    await expect(blocks.nth(0).locator('pre[data-chat-code-coloured]')).toHaveCount(1, { timeout: LONG_MS })
    await expect(blocks.nth(1).locator('pre[data-chat-code-coloured]')).toHaveCount(1, { timeout: LONG_MS })
    // The colours are spans of the code's own text: the block reads as the agent wrote it.
    expect(await blocks.nth(1).locator('pre').innerText()).toBe(SECOND_BLOCK)
    // Copy writes the block's code exactly, and so does the other block's.
    expect(await copied(page, () => blocks.nth(0).locator('[data-chat-code-copy]').click())).toBe(FIRST_BLOCK)
    copiedBlock = await copied(page, () => blocks.nth(1).locator('[data-chat-code-copy]').click())
    expect(copiedBlock).toBe(SECOND_BLOCK)
    copiedShort = await copied(page, () => blocks.nth(2).locator('[data-chat-code-copy]').click())
    expect(copiedShort).toBe(SHORT_BLOCK)
    // The numbered step's block: its lines stand in the reply but for the step's indentation; Copy writes them as drawn.
    await expect(blocks.nth(3).locator('xpath=ancestor::li')).toHaveCount(1)
    copiedStep = await copied(page, () => blocks.nth(3).locator('[data-chat-code-copy]').click())
    expect(copiedStep).toBe(STEP_BLOCK)
    // The quote's block: its lines stand in the reply behind the quote's marks, so it is framed, its head drawn, and it has no Copy.
    await expect(blocks.nth(4).locator('pre')).toHaveText('[0, 1, 1, 2, 3, 5, 8, 13, 21, 34]')
    await expect(blocks.nth(4).locator('[data-chat-code-copy]')).toHaveCount(0)
    // A block whose top has scrolled above the pane keeps its head, with Copy, at the pane's top (inside its padding) while its code is in view.
    const held = await chat.locator('[data-chat-scroll]').evaluate((el, i) => {
      const fig = el.querySelectorAll<HTMLElement>('[data-chat-reply] [data-chat-code]')[i]!
      el.scrollTop += fig.getBoundingClientRect().top - el.getBoundingClientRect().top + 40
      const [pane, f, head] = [el, fig, fig.querySelector('figcaption')!].map((x) => x.getBoundingClientRect())
      // The pane's top inside its padding: where a held head sits.
      return { paneTop: pane!.top + parseFloat(getComputedStyle(el).paddingTop), figTop: f!.top, figBottom: f!.bottom, headTop: head!.top, headBottom: head!.bottom }
    }, 1)
    expect(held.figTop).toBeLessThan(held.paneTop - 30)
    expect(Math.abs(held.headTop - held.paneTop)).toBeLessThan(1)
    expect(held.headBottom).toBeLessThan(held.figBottom)
    // The box's frame draws the app's focus ring while its field has the keyboard, and only then.
    const frame = chat.locator('[data-chat-box-frame]')
    const field = chat.locator('[data-chat-box] textarea')
    await field.evaluate((el) => (el as HTMLElement).blur())
    await expect.poll(() => frame.evaluate((el) => getComputedStyle(el).boxShadow), { timeout: STEP_MS }).toContain('0px 0px 0px 1px')
    await field.focus()
    await expect.poll(() => frame.evaluate((el) => getComputedStyle(el).boxShadow), { timeout: STEP_MS }).toContain('0px 0px 0px 2px')
    // Copy reply writes the turn's words, as the agent wrote them.
    expect(await copied(page, () => reply.locator('[data-chat-copy-reply]').click())).toBe(FIBONACCI)
  } finally {
    await page.context().close()
  }
})

test("Ask again sends a typed line with nothing to expand once, as written; absent while a turn runs, for a command, a file, a link's page", async ({ browser }) => {
  const page = await adaPage(browser)
  try {
    await openSession(page, id, 'protocol')
    budget(12 * STEP_MS + 6 * LONG_MS)
    const chat = page.locator('[data-chat-view]')
    const again = chat.locator('[data-chat-ask-again]')
    await expect(again).toHaveCount(1, { timeout: LONG_MS })
    const sent = () => readStub(own, conv, 'txt').split('\n').filter((l) => l === `chat: ${MESSAGE}`).length
    expect(sent()).toBe(1)
    // The person typed it, so it went for the agent to expand, and nothing of it was: Ask again is offered under its reply.
    await expect(chat.locator('[data-chat-prompt-text][data-chat-prompt-expanded]').filter({ hasText: MESSAGE })).toHaveCount(1)
    await again.click()
    // The message again, sent once: a second turn of it, its words the same, and the stub told it twice in all.
    const prompts = chat.locator('[data-chat-prompt-text]').filter({ hasText: MESSAGE })
    await expect(prompts).toHaveCount(2, { timeout: LONG_MS })
    await expect(chat.locator('[data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect.poll(sent, { timeout: LONG_MS }).toBe(2)
    // Sent as written, not for expansion: the second entry is no expanded one, its text exactly the first's.
    await expect(prompts.last()).not.toHaveAttribute('data-chat-prompt-expanded', /.*/)
    await expect(prompts.last()).toHaveText(MESSAGE)

    // While a turn runs, neither action is drawn; they come back under its reply once it ends.
    await say(page, 'hold this one')
    await expect(chat).toHaveAttribute('data-turn-running', 'true', { timeout: LONG_MS })
    await expect(chat.locator('[data-chat-reply-actions]')).toHaveCount(0)
    release(own, conv)
    await expect(turnWith(page, 'stub chat: hold this one')).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(turnWith(page, 'stub chat: hold this one').locator('[data-chat-copy-reply]')).toHaveCount(1)
    await expect(turnWith(page, 'stub chat: hold this one').locator('[data-chat-ask-again]')).toHaveCount(1)

    // A typed line with a leading command was expanded: its turn's reply offers Copy reply and no Ask again.
    const box = chat.locator('[data-chat-box] textarea')
    await box.click()
    await page.keyboard.type('/fix-issue 12')
    await expect(box).toHaveValue('/fix-issue 12')
    await page.keyboard.press('Escape')
    await box.press('Enter')
    const expanded = turnWith(page, 'stub ran: /fix-issue 12')
    await expect(expanded).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(expanded.locator('[data-chat-prompt-text][data-chat-prompt-expanded]')).toBeVisible()
    await expect(expanded.locator('[data-chat-copy-reply]')).toHaveCount(1)
    await expect(expanded.locator('[data-chat-ask-again]')).toHaveCount(0)

    // A typed line naming a file: the file is a chip, and its reply offers no Ask again.
    await box.click()
    await page.keyboard.type('look at @notes.txt please')
    await expect(box).toHaveValue('look at @notes.txt please')
    await page.keyboard.press('Escape')
    await box.press('Enter')
    const named = chat.locator('[data-chat-turn]').filter({ has: page.locator('[data-chat-prompt-text]', { hasText: 'look at' }) }).last()
    await expect(named).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(named.locator('[data-chat-prompt-text] [data-chat-chip="mention"]')).toHaveCount(1)
    await expect(named.locator('[data-chat-copy-reply]')).toHaveCount(1)
    await expect(named.locator('[data-chat-ask-again]')).toHaveCount(0)
  } finally {
    await page.context().close()
  }
  // A link's page sees the reply's Copy reply and no Ask again, and no Open the terminal; its replies are named by the agent's name.
  const { ctx, g } = await joined(browser, own, id, 'view')
  try {
    budget(3 * STEP_MS)
    const chat = g.locator('[data-chat-view]')
    await expect(chat.locator('[data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
    await expect(chat.locator('[data-chat-reply-name]').last()).toHaveText('claude-proto')
    await expect(chat.locator('[data-chat-copy-reply]')).toHaveCount(1)
    await expect(chat.locator('[data-chat-ask-again]')).toHaveCount(0)
    await expect(chat.locator('[data-chat-notice]').first()).toBeVisible()
    await expect(chat.locator('[data-chat-open-terminal]')).toHaveCount(0)
  } finally {
    await ctx.close()
  }
})

test('the Session view is first in the rail, says what the session is, lists the code and brings a block into view; the note is its own', async ({ browser }) => {
  const page = await adaPage(browser)
  try {
    await openSession(page, id, 'protocol')
    budget(16 * STEP_MS)
    const chat = page.locator('[data-chat-view]')
    // The first-time note is drawn in the conversation no more.
    await expect(chat.locator('[data-chat-notice]').first()).toBeVisible()
    await expect(chat.locator('[data-chat-terms], [data-chat-terms-first]')).toHaveCount(0)
    const rail = page.locator('[data-inspector] [data-inspector-rail]')
    await expect(rail.locator('[data-rail-item]').first()).toHaveAttribute('data-rail-item', 'session')
    await expect(rail.locator('[data-rail-item]').nth(1)).toHaveAttribute('data-rail-item', 'people')
    await rail.locator('[data-rail-item="session"]').click()
    const panel = page.locator('[data-inspector] [data-session-panel]')
    await expect(panel).toBeVisible()
    await expect(panel.locator('[data-session-fact="agent"]')).toHaveText('claude-proto')
    await expect(panel.locator('[data-session-fact="view"]')).toHaveText(/^Chat, \d+ messages?$/)
    await expect(panel.locator('[data-session-fact="approvals"]')).toHaveText('Yolo off. The agent asks first.')
    // A server session's Host says so, though its row in the list names no machine; the page knows no launcher for it: no row.
    await expect(panel.locator('[data-session-fact="host"]')).toHaveText('server')
    await expect(page.locator('[data-row-meta]').first()).toHaveText('claude-proto')
    await expect(panel.locator('[data-session-fact="launched-by"]')).toHaveCount(0)
    // Every block the chat holds, oldest first: the first turn's five, then Ask again's five.
    const rows = panel.locator('[data-session-code]')
    await expect(panel.locator('[data-session-codes] h3')).toHaveText('Code in this chat · 10')
    await expect(rows).toHaveCount(10)
    await expect(rows.nth(0).locator('code')).toHaveText('def fib(n):')
    await expect(rows.nth(0)).toContainText('python · 6 lines')
    await expect(rows.nth(1).locator('code')).toHaveText('from functools import lru_cache')
    await expect(rows.nth(1)).toContainText('python · 7 lines')
    await expect(rows.nth(2).locator('code')).toHaveText('python3 fib.py 30')
    // The quote's block has its row, and no Copy, as in the chat; the numbered step's has its Copy.
    await expect(rows.nth(4)).toContainText('text · 1 line')
    await expect(rows.nth(4).locator('[data-session-code-copy]')).toHaveCount(0)
    await expect(rows.nth(2).locator('[data-session-code-copy]')).toHaveCount(1)
    await expect(rows.nth(3).locator('code')).toHaveText('python3 fib.py 25')
    await expect(rows.nth(3).locator('[data-session-code-copy]')).toHaveCount(1)
    // Its Copy is the block's own.
    expect(await copied(page, () => rows.nth(1).locator('[data-session-code-copy]').click())).toBe(SECOND_BLOCK)
    // A press on a row brings its block into view: the chat scrolled to its top first, the block below it.
    await chat.locator('[data-chat-scroll]').evaluate((el) => (el.scrollTop = 0))
    const target = chat.locator(`[data-chat-code="${await rows.nth(9).getAttribute('data-session-code')}"]`)
    await expect(target).not.toBeInViewport()
    await rows.nth(9).locator('[data-session-code-show]').click()
    await expect(target).toBeInViewport()
    // Tool calls: its head, and its rows or its line for none.
    await expect(panel.locator('[data-session-tools] h3')).toHaveText('Tool calls')
    // About Chat, at the foot: the note's sentences and the agent's site.
    const about = panel.locator('[data-session-about]')
    await expect(about.locator('[data-chat-terms-first]')).toHaveText("Chat runs the agent's own non-interactive mode with its existing sign-in; the agent's terms decide how that may be used and counted.")
    await expect(about.locator('[data-chat-terms-second]')).toHaveText("In Chat the agent has Conductor's tools only; your own tool servers stay in its terminal.")
  } finally {
    await page.context().close()
  }
})

test("on a phone the box draws no line for Enter, and ?tab=session opens the Session view as a sheet", async ({ browser }) => {
  const page = await adaPage(browser, { width: 390, height: 844, touch: true })
  try {
    await openSession(page, id, 'protocol')
    budget(6 * STEP_MS)
    const chat = page.locator('[data-chat-view]')
    await expect(chat.locator('[data-chat-box] textarea')).toBeVisible()
    await expect(chat.locator('[data-chat-key="enter"]')).toHaveCount(0)
    // Each row's picture sits on its name's line, and the body starts at the row's left: the picture's own left edge.
    budget(4 * STEP_MS)
    for (const [row, body, picture, name] of [
      ['[data-chat-reply]', '[data-chat-reply-body]', '[data-chat-reply-picture]', '[data-chat-reply-name]'],
      ['[data-chat-prompt]', '[data-chat-prompt-body]', '[data-chat-prompt-picture]', '[data-chat-prompt-by]'],
    ] as const) {
      const r = chat.locator(row).last()
      await r.scrollIntoViewIfNeeded()
      const [b, p, n] = await Promise.all([r.locator(body).first().boundingBox(), r.locator(picture).first().boundingBox(), r.locator(name).first().boundingBox()])
      expect(Math.abs(b!.x - p!.x), row).toBeLessThan(1)
      expect(Math.abs(n!.y + n!.height / 2 - (p!.y + p!.height / 2)), row).toBeLessThan(2)
      // The name's words start past the picture (the name's line leaves it room).
      const pad = await r.locator(name).first().evaluate((el) => parseFloat(getComputedStyle(el).paddingLeft))
      expect(n!.x + pad, row).toBeGreaterThan(p!.x + p!.width)
    }
    // Under a finger: Copy reply and a block's Copy are 44 px high.
    const copyReply = chat.locator('[data-chat-copy-reply]').last()
    await copyReply.scrollIntoViewIfNeeded()
    expect((await copyReply.boundingBox())!.height).toBeGreaterThanOrEqual(44)
    const blockCopy = chat.locator('[data-chat-code-copy]').last()
    await blockCopy.scrollIntoViewIfNeeded()
    expect((await blockCopy.boundingBox())!.height).toBeGreaterThanOrEqual(44)
    // While nothing runs the box's Send stands beside its field, on its line (under it only while Stop turn shows: chat-box.spec.ts).
    const [fi, sd] = await Promise.all([chat.locator('[data-chat-box] textarea').boundingBox(), chat.locator('[data-chat-send]').boundingBox()])
    expect(sd!.x).toBeGreaterThanOrEqual(fi!.x + fi!.width)
    expect(sd!.y).toBeLessThan(fi!.y + fi!.height)
    await page.goto(`/sessions/${encodeURIComponent(id)}?tab=session`)
    const sheet = page.locator('[data-session-sheet]')
    await expect(sheet).toBeVisible({ timeout: LONG_MS })
    await expect(page.getByRole('dialog').filter({ has: sheet })).toContainText('Session')
    await expect(sheet.locator('[data-session-fact="approvals"]')).toHaveText('Yolo off. The agent asks first.')
  } finally {
    await page.context().close()
  }
  // Wider, the key line says Enter and Shift Enter.
  const wide = await adaPage(browser)
  try {
    await openSession(wide, id, 'protocol')
    budget(STEP_MS)
    await expect(wide.locator('[data-chat-view] [data-chat-key="enter"]')).toHaveText('Enter sends · Shift Enter new line')
  } finally {
    await wide.context().close()
  }
})

test("the newest notice of the move says Open the terminal, and a press moves the session to its terminal as the switch's side does", async ({ browser }) => {
  const page = await adaPage(browser)
  try {
    const view = await openSession(page, id, 'protocol')
    budget(4 * STEP_MS + LONG_MS)
    const chat = page.locator('[data-chat-view]')
    const notice = chat.locator('[data-chat-notice][data-notice-code="moved"]').last()
    await expect(notice.locator('[data-chat-notice-words]')).toHaveText(/^Moved to Chat\./)
    await expect(chat.locator('[data-chat-open-terminal]')).toHaveCount(1)
    await notice.locator('[data-chat-open-terminal]').click()
    await expect(view).toHaveAttribute('data-session-way', 'terminal', { timeout: LONG_MS })
    await expect(page.locator('[data-way-switch]')).toHaveAttribute('data-way', 'terminal')
  } finally {
    await page.context().close()
  }
})

const root = fileURLToPath(new URL('../..', import.meta.url))
/** The most the Go test that judges the copy may take to build and run: a bound on a hang. */
const JUDGE_MS = 20 * 60_000

test("a code block's copy, long, short or in a numbered step, is judged output by the server's copied-output check, as a card's copy is", async ({ browserName }, testInfo) => {
  void browserName
  testInfo.setTimeout(testInfo.timeout + JUDGE_MS)
  expect(copiedBlock, 'the copy of the first test').toBe(SECOND_BLOCK)
  expect(new TextEncoder().encode(copiedBlock).length).toBeGreaterThanOrEqual(64)
  // The short ones, at the top level and in a numbered step: two lines of at least 16 bytes each, under 64 bytes in all.
  expect(copiedShort, 'the short copy of the first test').toBe(SHORT_BLOCK)
  expect(copiedStep, "the numbered step's copy of the first test").toBe(STEP_BLOCK)
  for (const short of [copiedShort, copiedStep]) {
    expect(new TextEncoder().encode(short).length).toBeLessThan(64)
    for (const line of short.split('\n')) expect(new TextEncoder().encode(line).length).toBeGreaterThanOrEqual(16)
  }
  // The test chat-card-copy.spec.ts hands a card's copies to: it feeds the source as the session feeds a transcript piece, then asks
  // the check about each copy. The source here is the agent's words as the transcript keeps them (the text the block came from).
  const dir = mkdtempSync(join(tmpdir(), 'code-copy-'))
  const file = join(dir, 'copies.json')
  writeFileSync(file, JSON.stringify({ card: Buffer.from(`words\n${FIBONACCI}`).toString('base64'), copies: [copiedBlock, copiedShort, copiedStep] }))
  let out = ''
  try {
    const code = await new Promise<number>((resolve) => {
      const child = spawn('go', ['test', './internal/api/', '-run', '^TestACardCopiedOffThePageIsOutputFromTheCard$', '-count=1', '-v'], {
        cwd: root,
        env: { ...process.env, CARD_COPY_FILE: file, GOFLAGS: '-buildvcs=false' },
        stdio: ['ignore', 'pipe', 'pipe'],
      })
      const bound = setTimeout(() => child.kill(), JUDGE_MS)
      child.stdout.on('data', (d: Buffer) => (out += d.toString()))
      child.stderr.on('data', (d: Buffer) => (out += d.toString()))
      child.on('exit', (c) => {
        clearTimeout(bound)
        resolve(c ?? -1)
      })
    })
    expect(code, out).toBe(0)
    expect(out, 'the Go test ran').toContain('--- PASS: TestACardCopiedOffThePageIsOutputFromTheCard')
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('a table has lines and room between its columns, and a task list its boxes and no bullets (#1381)', async ({ browser }) => {
  const { s } = await launch(own.api, sessions, 'e2e chat rows table')
  const page = await dayPage(browser, { server: own.started })
  try {
    const view = await openSession(page, s.id)
    await firstTurn(page, own.api, s.id)
    await toChat(own.api, s.id, view)
    await say(page, 'a table please')
    budget(4 * STEP_MS + LONG_MS)
    const words = page.locator('[data-chat-view] [data-chat-words]').last()
    await expect(words.locator('td')).toHaveCount(6, { timeout: LONG_MS })
    for (const cell of [words.locator('th').first(), words.locator('td').first()]) {
      const css = await cell.evaluate((el) => {
        const c = getComputedStyle(el)
        return { line: parseFloat(c.borderRightWidth), style: c.borderRightStyle, room: parseFloat(c.paddingRight) }
      })
      expect(css).toMatchObject({ line: 1, style: 'solid' })
      expect(css.room).toBeGreaterThan(5)
    }
    const tasks = words.locator('li.task')
    await expect(tasks).toHaveCount(2)
    for (const i of [0, 1]) {
      expect(await tasks.nth(i).evaluate((el) => getComputedStyle(el).listStyleType)).toBe('none')
      await expect(tasks.nth(i).locator('input[type=checkbox]')).toBeVisible()
      await expect(tasks.nth(i).locator('input[type=checkbox]')).toBeChecked({ checked: i === 0 })
    }
  } finally {
    await page.context().close()
  }
})
