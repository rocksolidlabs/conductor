import type { Page } from '@playwright/test'

// Where a cell of the page's terminal is, for a spec that points at one (a double-click on a word, a drag over a row).
// With WebGL the screen is a canvas and holds no text, so a cell is found by geometry: the screen's box over the grid.
// Both move after a page opens: the join page's roster and chat mount a moment after the terminal's transport opens and
// push the terminal down (#243), and a view that shows another window's grid searches for the font that fits its pane,
// drawing each font it tries (TerminalView's scale mode), so its screen's box changes several times in its first
// moments. A cell is measured at rest, and the page itself says whether it drew anything meanwhile.

export type Box = { x: number; y: number; width: number; height: number }

const SCREEN = '.terminal-host .xterm-screen'

function sameBox(a: Box, b: Box) {
  return a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height
}

/**
 * settledBox is the first match's bounding box once the layout has stopped moving: two reads 150 ms apart that agree,
 * within 10 s.
 */
export async function settledBox(page: Page, selector: string): Promise<Box> {
  const el = page.locator(selector).first()
  let last = await el.boundingBox()
  for (let i = 0; i < 66; i++) {
    await page.waitForTimeout(150)
    const next = await el.boundingBox()
    if (next && last && sameBox(next, last)) return next
    last = next
  }
  throw new Error(`${selector} never settled`)
}

/**
 * What the page says of its terminal's drawing now: the grid it draws (TerminalView's data-cols and data-rows, xterm's
 * own: the session's size from the API can lag a fit the page just made), and its counts of the changes it has made to
 * that drawing: a scaled view's font changes and the font it settled on (data-scale-changes, data-scaled-font) and its
 * fits of its pane (data-fit-passes).
 */
async function drawing(page: Page) {
  return page
    .locator('.terminal-host')
    .first()
    .evaluate((h) => {
      const d = (h as HTMLElement).dataset
      return { cols: Number(d.cols ?? 0), rows: Number(d.rows ?? 0), made: `${d.scaleChanges ?? ''}/${d.scaledFont ?? ''}/${d.fitPasses ?? ''}` }
    })
}

/**
 * The middle of a cell of the page's terminal if the terminal is at rest, else nothing: the screen's settled box over
 * the grid the page draws, with the box read once more and the page's own account of its drawing read before and
 * after. A box of one font with the grid of another, or a box read between two fonts a view tried, misplaces the cell.
 */
export async function cellAtRest(page: Page, col: number, row: number): Promise<{ x: number; y: number } | undefined> {
  const before = await drawing(page)
  const box = await settledBox(page, SCREEN)
  const again = await page.locator(SCREEN).first().boundingBox()
  const after = await drawing(page)
  if (!again || !sameBox(box, again) || before.cols <= 0 || before.rows <= 0) return undefined
  if (before.cols !== after.cols || before.rows !== after.rows || before.made !== after.made) return undefined
  return { x: box.x + ((col + 0.5) * box.width) / before.cols, y: box.y + ((row + 0.5) * box.height) / before.rows }
}

/** The middle of a cell of the page's terminal, measured at rest (cellAtRest), within ten measures. */
export async function cell(page: Page, col: number, row: number) {
  for (let i = 0; i < 10; i++) {
    const at = await cellAtRest(page, col, row)
    if (at) return at
  }
  throw new Error('the terminal kept moving while its cell was measured')
}
