import type { Route } from '@playwright/test'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { firstDraw } from './decisions-helpers'
import { atRest, budget, expect, standingRoute, test } from './fixtures'

const STEP_MS = 15_000

// A folder with more subfolders than a listing shows (50): the Launch
// dialog's working directory field and its folder picker say how many were
// left out and that typing narrows it (round 14: the owner read a cut list
// as the whole folder, its faint note missed); typing the start of a name
// narrows on the server, so the cut list becomes whole.
test('a big folder says how many more it holds, and typing narrows it to the whole list', async ({ page, state }) => {
  const big = join(state.root, 'bigdir')
  for (let i = 0; i < 80; i++) mkdirSync(join(big, `project-${String(i).padStart(3, '0')}`), { recursive: true })
  await page.goto('/')
  await page.getByRole('button', { name: 'Launch agent' }).first().click()
  const dialog = page.getByRole('dialog')
  const field = dialog.getByRole('combobox').first()
  await field.click()
  await field.fill(big + '/')
  const more = page.locator('[data-dir-more]').first()
  await expect(more).toHaveText('30 more folders here: type the start of a name to narrow the list.', { timeout: 15_000 })
  await expect(page.getByRole('option')).toHaveCount(50)
  // Typing the start of a name: the seven project-07x, project-070 to 079, ten in all, whole.
  await field.fill(big + '/project-07')
  await expect(page.getByRole('option')).toHaveCount(10, { timeout: 15_000 })
  await expect(page.locator('[data-dir-more]')).toHaveCount(0)
  // The folder picker says the same of the big folder.
  await page.keyboard.press('Escape')
  await dialog.locator('[data-dir-input-pick]').first().click()
  const picker = page.getByRole('dialog', { name: 'Where the session runs' })
  const pickerField = picker.getByRole('textbox').first()
  await pickerField.fill(big + '/')
  await expect(picker.locator('[data-dir-more]')).toHaveText('30 more folders here: type the start of a name to narrow the list.', { timeout: 15_000 })
})

// A folder whose name holds a ';' is listed as itself: the app's encoder sends the ';' as it is, and the server reads it as part of
// the prefix, where it once dropped the prefix and listed the default folder instead (#428).
test('a folder whose name holds a semicolon is listed as itself', async ({ page, state }) => {
  const semi = join(state.root, 'semi;colon')
  mkdirSync(join(semi, 'inside-the-semicolon'), { recursive: true })
  await page.goto('/')
  await page.getByRole('button', { name: 'Launch agent' }).first().click()
  const field = page.getByRole('dialog').getByRole('combobox').first()
  await field.click()
  await field.fill(semi + '/')
  await expect(page.getByRole('option', { name: 'inside-the-semicolon' })).toBeVisible({ timeout: 15_000 })
})

// A folder chosen in the launch dialog's working-directory field, from its list (a click, or Enter on the highlighted entry) or
// through the folder picker's "Use this folder", leaves the field focused with the caret at the end of the path and the field
// scrolled to its end, so that the folder just chosen, at the end of a long path, shows and typing goes on from there (#167).
test('a chosen folder leaves the working-directory field focused, its caret and view at the end of the path', async ({ page, state }) => {
  const long = join(state.root, 'a-very-long-folder-name-that-overflows-the-field', 'and-another-long-folder-name-below-it', 'projects')
  for (const name of ['alpha-service', 'beta-service']) mkdirSync(join(long, name), { recursive: true })
  mkdirSync(join(long, 'alpha-service', 'inner'), { recursive: true }) // what the picker lists once it is on alpha-service
  await page.goto('/')
  await page.getByRole('button', { name: 'Launch agent' }).first().click()
  const dialog = page.getByRole('dialog')
  const field = dialog.getByRole('combobox').first()
  // The end state, within a moment: the pick lands in the field a tick after the choice, and its listing comes back after that.
  const atEnd = async (path: string) => {
    await expect(field).toHaveValue(path)
    await expect(field).toBeFocused()
    await expect(async () => {
      const m = await field.evaluate((el: HTMLInputElement) => ({ start: el.selectionStart, len: el.value.length, left: el.scrollLeft, client: el.clientWidth, scroll: el.scrollWidth }))
      expect(m.start, `the caret at the end: ${JSON.stringify(m)}`).toBe(m.len)
      expect(m.left + m.client, `scrolled to the end: ${JSON.stringify(m)}`).toBeGreaterThanOrEqual(m.scroll - 1)
    }).toPass({ timeout: 3_000 })
  }
  // From the list, by a click.
  await field.click()
  await field.fill(long + '/')
  await page.getByRole('option', { name: 'alpha-service' }).click()
  await atEnd(join(long, 'alpha-service'))
  // From the list, by Enter on the highlighted entry.
  await field.fill(long + '/')
  await expect(page.getByRole('option', { name: 'beta-service' })).toBeVisible({ timeout: 15_000 })
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('Enter')
  await atEnd(join(long, 'beta-service'))
  // Through the folder picker. The pick's listing reopens the list on the folder's children: closed first, so that Escape takes the
  // list and not the dialog.
  await expect(field).toHaveAttribute('aria-expanded', 'true', { timeout: 15_000 })
  await page.keyboard.press('Escape')
  await expect(field).toHaveAttribute('aria-expanded', 'false')
  await expect(dialog).toBeVisible()
  await dialog.locator('[data-dir-input-pick]').first().click()
  const picker = page.getByRole('dialog', { name: 'Where the session runs' })
  await picker.getByRole('textbox').first().fill(join(long, 'alpha-service'))
  await picker.getByRole('textbox').first().press('Enter') // lists the typed folder at once
  await expect(picker.locator('[data-dir-picker-entry="inner"]')).toBeVisible({ timeout: 15_000 })
  await picker.locator('[data-dir-picker-use]').click()
  await expect(picker).toHaveCount(0)
  await atEnd(join(long, 'alpha-service'))
})

// A trailing loading spinner replaces the chevron at the right end and never mounts a leading slot, so the typed text in the folder
// field stays put before a listing, while one is held, and after it, and the field's left edge stays clickable (#1293).
test('the folder field keeps the left edge of its text still before, during and after a listing', async ({ page, state }) => {
  const folder = join(state.root, 'spinner-hold')
  mkdirSync(join(folder, 'inside'), { recursive: true })
  await standingRoute(page.context())
  await standingRoute(page)
  const isLast = (u: URL) => u.pathname === '/api/launch/last'
  await page.route(isLast, (r) => r.fulfill({ status: 200, contentType: 'application/json', body: '{}' }))
  await page.goto('/')
  await firstDraw(page.locator('#dashboard-sidebar-main'))
  await page.evaluate(() => document.fonts.ready.then(() => undefined))

  budget(8 * STEP_MS)
  await page.getByRole('button', { name: 'Launch agent' }).first().click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.locator('[data-launch-submit]')).toBeEnabled()
  const wrap = dialog.locator('[data-dir-input]')
  const field = wrap.locator('input[role="combobox"]')
  const leading = wrap.locator('[data-slot="leading"]')
  const trailing = wrap.locator('[data-slot="trailingIcon"]')
  const measure = async () => {
    await atRest(dialog)
    return field.evaluate((el: HTMLInputElement) => {
      const paddingLeft = Number.parseFloat(getComputedStyle(el).paddingLeft)
      return { paddingLeft, left: el.getBoundingClientRect().left + paddingLeft }
    })
  }
  await expect(leading).toHaveCount(0)
  await expect(trailing).toBeVisible()
  await expect(trailing).not.toHaveClass(/\banimate-spin\b/)
  const atOpen = await measure()

  // A click a few pixels inside the field's left edge hits the input itself, focusing it and opening its list.
  await field.click({ position: { x: 10, y: 12 } })
  await expect(field).toBeFocused()
  await expect(field).toHaveAttribute('aria-expanded', 'true')

  budget(5 * STEP_MS)
  await field.fill(join(state.root, 'spinner-h'))
  await expect(page.getByRole('option', { name: 'spinner-hold' })).toBeVisible({ timeout: STEP_MS })
  await expect(wrap.locator('.animate-spin')).toHaveCount(0)
  await expect(leading).toHaveCount(0)
  await expect(trailing).not.toHaveClass(/\banimate-spin\b/)
  const before = await measure()

  const held: Route[] = []
  const prefix = `${folder}/`
  const match = (u: URL) => u.pathname === '/api/paths' && u.searchParams.get('prefix') === prefix
  await page.route(match, (r) => void held.push(r))
  budget(3 * STEP_MS)
  await field.fill(prefix)
  await expect.poll(() => held.length, { timeout: STEP_MS }).toBe(1)
  await expect(wrap.locator('.animate-spin')).toBeVisible()
  const duringLeading = await leading.count()
  const duringTrailingSpin = await trailing.evaluate((el) => el.classList.contains('animate-spin'))
  const during = await measure()

  budget(9 * STEP_MS)
  await page.unroute(match)
  const req = held[0]!.request()
  const done = page.waitForEvent('requestfinished', { predicate: (q) => q === req, timeout: STEP_MS })
  for (const r of held.splice(0)) await r.continue()
  await done
  await expect(page.getByRole('option', { name: 'inside' })).toBeVisible({ timeout: STEP_MS })
  await expect(wrap.locator('.animate-spin')).toHaveCount(0)
  const after = await measure()
  await page.unroute(isLast)

  expect(before.paddingLeft, 'left padding before a listing').toBe(atOpen.paddingLeft)
  expect(during.paddingLeft, 'left padding while a listing runs').toBe(before.paddingLeft)
  expect(after.paddingLeft, 'left padding after a listing').toBe(before.paddingLeft)
  expect(before.left, 'left edge of the text before a listing').toBeCloseTo(atOpen.left, 2)
  expect(during.left, 'left edge of the text while a listing runs').toBeCloseTo(before.left, 2)
  expect(after.left, 'left edge of the text after a listing').toBeCloseTo(before.left, 2)
  expect(duringLeading, 'no leading slot while a listing runs').toBe(0)
  expect(duringTrailingSpin, 'trailing icon spins while a listing runs').toBe(true)
  await expect(leading).toHaveCount(0)
  await expect(trailing).toBeVisible()
  await expect(trailing).not.toHaveClass(/\banimate-spin\b/)

  // With the list open, a click near the field's left edge keeps the cursor in the field and its list open.
  await field.click({ position: { x: 10, y: 12 } })
  await expect(field).toBeFocused()
  await expect(field).toHaveAttribute('aria-expanded', 'true')
})
