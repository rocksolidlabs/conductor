import { FOUND_ADD, FOUND_BY_TWO, proposedLabel } from '../app/utils/foundLogins'
import { FOUND_ENTRIES, FOUND_FOLDER, STUB_REV, serveAccounts } from './accounts-stub'
import { firstDraw } from './decisions-helpers'
import { dayPage, expect, test } from './fixtures'

// Settings, Accounts (issue 1212): a login folder an agent's entries set, not an account yet, shown under the agent with the entries
// that set it, and added in one press through the accounts' own add, under the first entry's name. The accounts are the stub's
// (accounts-stub.ts), routed on top of the context's standing route from before the settings page loads.

for (const size of [
  { width: 2000, height: 810 },
  { width: 1440, height: 900 },
  { width: 390, height: 844, touch: true },
]) {
  test(`Accounts shows a login folder its entries set and adds it in one press, at ${size.width} x ${size.height}`, async ({ day, browser }) => {
    void day
    const page = await dayPage(browser, { path: '/', ...size })
    const served = await serveAccounts(page)
    await page.goto('/settings')
    const row = page.locator(`[data-accounts-adapter="claude"] [data-account-found="${FOUND_FOLDER}"]`)
    await firstDraw(row)
    await row.scrollIntoViewIfNeeded()
    const folder = row.locator('[data-account-found-folder]')
    await expect(folder).toHaveText(FOUND_FOLDER)
    await expect(row.locator('[data-account-found-by]')).toHaveText(FOUND_BY_TWO(FOUND_ENTRIES[0]!, FOUND_ENTRIES[1]!))
    const add = row.locator('[data-account-found-add]')
    await expect(add).toHaveText(FOUND_ADD)
    // The folder whole in the window, and its button beside it, neither cut nor out of reach.
    for (const [what, l] of [['the folder', folder], ['the button', add]] as const) {
      const box = await l.boundingBox()
      expect(box, what).not.toBeNull()
      expect(box!.x, what).toBeGreaterThanOrEqual(0)
      expect(box!.x + box!.width, what).toBeLessThanOrEqual(size.width)
    }
    expect(await folder.evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true)
    const label = proposedLabel({ folder: FOUND_FOLDER, entries: FOUND_ENTRIES })
    await add.click()
    await expect.poll(() => served.adds).toEqual([{ adapter: 'claude', label, folder: FOUND_FOLDER, expectedRev: STUB_REV }])
    // The accounts read again: the row is gone, the login stands among the logins, and the add says so as any add does.
    await expect(row).toHaveCount(0)
    await expect(page.locator(`[data-accounts-adapter="claude"] [data-account-label="${label}"]`)).toBeVisible()
    await expect(page.locator('[data-accounts-notice]')).toHaveText(`${label} added`)
  })
}
