import type { Locator, Page } from '@playwright/test'
import { expect, test, type Api, type Session } from './fixtures'

// One held key never both asks and answers in the palette (#1312): the repeats of the press that asked "Stop …?" press nothing,
// however long it is held; a press of its own answers. Playwright sends a further down of a key that is down with repeat: true.
// The session's state is read from the server's record, after the page has shown that the question still stands: an answer
// closes the palette at once.

/** A running session's page with the palette open, "Stop…" its first row. */
async function openOnStop(page: Page, api: Api, name: string) {
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name })
  await page.goto(`/sessions/${s.id}`)
  await expect(page.locator('.terminal-host .xterm-helper-textarea').first()).toBeFocused({ timeout: 30_000 })
  await page.keyboard.press('Alt+/')
  const palette = page.locator('[data-palette]')
  const input = palette.locator('input[data-palette-input]')
  await expect(input).toBeFocused()
  await input.fill('Stop…')
  await expect(palette.locator('[data-palette-row]').first()).toHaveAttribute('data-palette-row', 'page:stop')
  return { s, palette, input, row: palette.locator('[data-palette-row="page:stop"]') }
}

const status = async (api: Api, s: Session) => (await api.session(s.id)).status

/** The held key's repeats, once the question has the focus: it still stands and the session runs. */
async function repeatsAnswerNothing(page: Page, api: Api, s: Session, row: Locator, key = 'Enter') {
  await expect(row.locator('[data-palette-confirm]')).toBeFocused()
  for (let i = 0; i < 20; i++) await page.keyboard.down(key)
  await stillAsks(api, s, row)
}
async function stillAsks(api: Api, s: Session, row: Locator) {
  await expect(row.locator('[data-palette-ask]')).toBeVisible()
  await expect(row.locator('[data-palette-confirm]')).toBeFocused()
  expect(await status(api, s)).toBe('running')
}
async function stops(api: Api, s: Session) {
  await expect.poll(() => status(api, s), { timeout: 15_000, message: 'the session stops' }).toMatch(/^(stopped|exited)$/)
}

test('Enter held on the Stop… row asks and answers nothing, a key pressed meanwhile or not; a press of its own stops', async ({ page, api }) => {
  const { s, palette, row } = await openOnStop(page, api, 'e2e held row')
  try {
    await page.keyboard.press('ArrowDown')
    await expect(row).toBeFocused()
    await page.keyboard.down('Enter')
    await repeatsAnswerNothing(page, api, s, row)
    await page.keyboard.down('Shift')
    await page.keyboard.down('Enter')
    await page.keyboard.up('Shift')
    await repeatsAnswerNothing(page, api, s, row)
    await page.keyboard.up('Enter')
    await stillAsks(api, s, row)
    await page.keyboard.press('Enter')
    await expect(palette).toBeHidden()
    await stops(api, s)
  } finally {
    await api.stopSession(s.id)
  }
})

test('Enter held in the field, with Stop… the first row, asks and answers nothing; a click on Stop stops', async ({ page, api }) => {
  const { s, row } = await openOnStop(page, api, 'e2e held field')
  try {
    await page.keyboard.down('Enter')
    await repeatsAnswerNothing(page, api, s, row)
    await page.keyboard.up('Enter')
    await stillAsks(api, s, row)
    await row.locator('[data-palette-confirm]').click()
    await stops(api, s)
  } finally {
    await api.stopSession(s.id)
  }
})

test("Enter or Space held on a row's Stop… action asks and answers nothing; Escape calls it off, a Space of its own stops", async ({ page, api }) => {
  const { s, palette, input } = await openOnStop(page, api, 'e2e held action')
  try {
    await input.fill('e2e held action')
    const row = palette.locator(`[data-palette-row="session:${s.id}"]`)
    await expect(row).toBeVisible()
    await row.focus()
    await page.keyboard.press('ArrowRight')
    const action = row.locator('[data-palette-action="stop"]')
    await action.focus()
    await page.keyboard.down('Enter')
    await repeatsAnswerNothing(page, api, s, row)
    await page.keyboard.up('Enter')
    await stillAsks(api, s, row)
    await page.keyboard.press('Escape')
    await expect(row.locator('[data-palette-ask]')).toHaveCount(0)
    await expect(row).toBeFocused()

    // Space presses a button as it is let go: held on the action it asks once, at its release.
    await action.focus()
    for (let i = 0; i < 20; i++) await page.keyboard.down('Space')
    await page.keyboard.up('Space')
    await stillAsks(api, s, row)
    // A Space still down as the question takes the focus: neither its repeats nor its release answer.
    await page.keyboard.press('Escape')
    await expect(row).toBeFocused()
    await page.keyboard.down('Space')
    await page.keyboard.press('x')
    await repeatsAnswerNothing(page, api, s, row, 'Space')
    await page.keyboard.up('Space')
    await stillAsks(api, s, row)

    await page.keyboard.press('Space')
    await expect(palette).toBeHidden()
    await stops(api, s)
  } finally {
    await api.stopSession(s.id)
  }
})

test('Enter held on Cancel calls the question off and asks nothing again; the arrows and the typing keep their repeats', async ({ page, api }) => {
  const { s, palette, input, row } = await openOnStop(page, api, 'e2e held cancel')
  try {
    await page.keyboard.press('Enter')
    await expect(row.locator('[data-palette-confirm]')).toBeFocused()
    await page.keyboard.press('Shift+Tab')
    await expect(row.locator('[data-palette-keep]')).toBeFocused()
    await page.keyboard.down('Enter')
    await expect(row).toBeFocused()
    for (let i = 0; i < 5; i++) await page.keyboard.down('Enter')
    await page.keyboard.up('Enter')
    await expect(row.locator('[data-palette-ask]')).toHaveCount(0)
    await expect(row).toBeFocused()
    expect(await status(api, s)).toBe('running')

    await input.fill('')
    await input.focus()
    for (let i = 0; i < 3; i++) await page.keyboard.down('ArrowDown')
    await page.keyboard.up('ArrowDown')
    const rows = palette.locator('[data-palette-row]')
    await expect(rows.nth(2)).toBeFocused()
    await input.focus()
    for (let i = 0; i < 3; i++) await page.keyboard.down('a')
    await page.keyboard.up('a')
    for (let i = 0; i < 2; i++) await page.keyboard.down('Space')
    await page.keyboard.up('Space')
    await expect(input).toHaveValue('aaa  ')
    for (let i = 0; i < 4; i++) await page.keyboard.down('Backspace')
    await page.keyboard.up('Backspace')
    await expect(input).toHaveValue('a')
  } finally {
    await api.stopSession(s.id)
  }
})
