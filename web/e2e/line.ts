import { expect, type Locator, type Page } from '@playwright/test'

// The line at the foot of the page (#1270, docs/design/system.md, Saying what happened), as the specs read it: the page's row and a
// dialog's own (`data-line`), what stands at a row's left (`data-line-left`, its class as its value), the passing word at its end
// (`data-line-word`), Earlier's button (`data-line-earlier`) and its list (`data-line-panel`, one `li` an entry).

/** The page's row of the line, or a dialog's own while it has one. */
export function lineRow(page: Page, where: 'page' | 'dialog' = 'page'): Locator {
  return page.locator(`[data-line="${where}"]`)
}

/**
 * What the line says now that holds `text`: the message standing at a row's left or the word passing at its end, in the newest row
 * (a dialog's own while it has one: the page's row, under the dimmed ground, says the same).
 */
export function onLine(page: Page, text: string | RegExp): Locator {
  return page.locator('[data-line] [data-line-left], [data-line] [data-line-word]').filter({ hasText: text }).last()
}

/** What the line says now whose words are exactly `words` (a word with no description, as Saved): `onLine` held to the whole text. */
export function exactlyOnLine(page: Page, words: string): Locator {
  return onLine(page, new RegExp(`^${words.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`))
}

/** Earlier's entry that holds `text`, in the list open now. */
export function earlierEntry(page: Page, text: string | RegExp): Locator {
  return page.locator('[data-line-panel] li').filter({ hasText: text })
}

/** Opens Earlier from the row by its button and returns its list, drawn. */
export async function openEarlier(page: Page, where: 'page' | 'dialog' = 'page'): Promise<Locator> {
  await lineRow(page, where).locator('[data-line-earlier]').click()
  const list = page.locator('[data-line-panel]').last()
  await expect(list).toBeVisible()
  return list
}
