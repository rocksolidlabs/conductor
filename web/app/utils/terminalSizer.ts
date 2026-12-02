/**
 * Who sizes a session's terminal, as one view sees it (round 14). An owner whose welcome says `sizer` sizes the session by one viewer:
 * the view that holds the size fills its pane and sizes the session; every other full view shows the session's grid scaled to its pane,
 * and a control viewer among them gets "Sized by Jane · 212 × 54" with Fit to my window to take the size. An older owner (no `sizer`)
 * takes every controller's size, as before: every view holds it.
 */
export interface SizerView {
  fit: 'fill' | 'scale' | 'tile'
  /** The view may size the session: not scaled, not read-only, not a view-only connection. */
  mayFit: boolean
  welcomed: boolean
  /** The owner's welcome said `sizer`. */
  sizer: boolean
  /** The viewer that sizes the session now, "" nobody. */
  sizedBy: string
  /** This view's own subscriber id. */
  me: string
  compact: boolean
  ended: boolean
  roster: ReadonlyArray<{ id: string; name?: string }>
  cols: number
  rows: number
}

/** This view holds the session's size. */
export function holdsSize(v: Pick<SizerView, 'sizer' | 'sizedBy' | 'me'>): boolean {
  return !v.sizer || (!!v.me && v.sizedBy === v.me)
}

/** This view sizes the session now: it may, and it holds the size. */
export function sizesSession(v: Pick<SizerView, 'mayFit' | 'sizer' | 'sizedBy' | 'me'>): boolean {
  return v.mayFit && holdsSize(v)
}

/** The pane shows the session's grid scaled: a scale view, or, once welcomed, a full view that does not size the session. */
export function showsScaled(v: Pick<SizerView, 'fit' | 'welcomed' | 'mayFit' | 'sizer' | 'sizedBy' | 'me'>): boolean {
  return v.fit === 'scale' || (v.fit === 'fill' && v.welcomed && !sizesSession(v))
}

/** "Sized by <who> · cols × rows" and Fit to my window: on a full view of a controller that does not hold the size; else null. */
export function sizerChip(v: SizerView): { who: string; cols: number; rows: number } | null {
  if (!v.sizer || !v.welcomed || holdsSize(v) || v.fit !== 'fill' || v.compact || v.ended || !v.mayFit) return null
  const who = v.sizedBy ? v.roster.find((r) => r.id === v.sizedBy)?.name || 'another window' : 'a window that left'
  return { who, cols: v.cols, rows: v.rows }
}

/**
 * Another window sets the session's size and this view cannot take it (a view-only link, a read-only view): one line under the grid
 * says so, where a controller has the chip instead. A full view, welcomed, not compact, not ended.
 */
export function sizedElsewhere(v: SizerView): boolean {
  return v.fit === 'fill' && v.welcomed && !v.mayFit && !v.compact && !v.ended
}

/**
 * How a view asks for its size when a move back to the terminal owes it a fit (TerminalView's askOwedFit), by who holds the size:
 * - `fit`: the view holds it, and fits its terminal to its pane, as its every fit does;
 * - `measure`: nobody holds it (the owner gives it to one of the owner's own windows that asks); the view measures what it would
 *   ask for and changes nothing in its terminal, for an owner that does not give it the size answers nothing;
 * - null: another window holds it, or the view may not size the session; the view asks nothing, and its terminal keeps the
 *   session's grid and its scaled view.
 * An older owner (no `sizer`) takes every controller's size: every view holds it.
 */
export function owedFitAsk(v: Pick<SizerView, 'mayFit' | 'sizer' | 'sizedBy' | 'me'>): 'fit' | 'measure' | null {
  if (!v.mayFit) return null
  if (holdsSize(v)) return 'fit'
  return v.sizedBy === '' ? 'measure' : null
}

/** What asking an owed fit does, as the view does it: `fit` fits its terminal to the pane, `measure` reads the pane alone. */
export interface OwedFitWays {
  fit(): { cols: number; rows: number }
  measure(): { cols: number; rows: number }
  send(cols: number, rows: number): void
}

/** Asks an owed fit by owedFitAsk's rule: a view that follows another's size calls none of `ways`. */
export function askOwedFit(v: Pick<SizerView, 'mayFit' | 'sizer' | 'sizedBy' | 'me'>, ways: OwedFitWays): void {
  const ask = owedFitAsk(v)
  if (!ask) return
  const { cols, rows } = ask === 'fit' ? ways.fit() : ways.measure()
  if (cols) ways.send(cols, rows)
}

/** The font sizes a scaled pane may draw the session's grid at. */
export const SCALE_FONT = { min: 5, max: 28 } as const

/**
 * The font size a scaled pane draws the session's grid at: `font` (the size drawn now) times `k` (how much larger the pane is than
 * the grid drawn at it), rounded, within SCALE_FONT. A full view that follows another window's size never draws it larger than its
 * own `own` font size (#906): a grid smaller than the pane (a Yard tile's) is shown at the size text has everywhere else, not blown
 * up to fill the pane; a larger one is still drawn smaller to show it whole. A scale view (a view-only tile) fills its pane.
 */
export function scaledFont(font: number, k: number, fit: SizerView['fit'], own: number): number {
  const max = fit === 'fill' ? Math.min(own, SCALE_FONT.max) : SCALE_FONT.max
  return Math.max(SCALE_FONT.min, Math.min(max, Math.round(font * k)))
}

/** The largest font a scaled pane may draw at: a full view's own size, a scale view's SCALE_FONT.max (scaledFont's bound). */
export function scaleFontCap(fit: SizerView['fit'], own: number): number {
  return fit === 'fill' ? Math.max(SCALE_FONT.min, Math.min(own, SCALE_FONT.max)) : SCALE_FONT.max
}

/**
 * The font changes one search may make: above what a search needs (a step into SCALE_FONT, one try of each size in it and the step
 * back to the largest that fit, twice over for a search that forgets once), so that it only bounds a hang.
 */
export const SCALE_CHANGES = 2 * (SCALE_FONT.max - SCALE_FONT.min + 3)

/**
 * What names a search: everything that decides whether a font's grid fits the pane. The grid, the pane's box (less the line under
 * it), the largest font allowed, and what makes a font's cells what they are: the device pixel ratio, the renderer, and how many
 * times the font has loaded.
 */
export interface SearchAt {
  cols: number
  rows: number
  width: number
  height: number
  cap: number
  dpr: number
  renderer: string
  fonts: number
}

export function searchKey(at: SearchAt): string {
  return `${measureKey(at)}:${at.width}x${at.height}:${at.cap}`
}

/**
 * What names a font's measures: the grid and the cells' metrics, not the pane. xterm.js 6.0.0 sizes the screen from whole device
 * pixels, divided by the ratio and rounded (`css.canvas.width = Math.round(device.canvas.width / dpr)`), so a font's box for one grid
 * is not its box for another plus a constant: each grid is measured anew.
 */
export function measureKey(at: Pick<SearchAt, 'cols' | 'rows' | 'dpr' | 'renderer' | 'fonts'>): string {
  return `${at.cols}x${at.rows}:${at.dpr}:${at.renderer}:${at.fonts}`
}

/** The box the terminal's element takes at a font, padding included. */
export interface Box {
  width: number
  height: number
}

/**
 * Each font's measured box, for the grid and metrics `key` names: a font's box does not hang on the pane, so a search in another
 * pane answers from these by arithmetic and draws only a size never measured.
 */
export interface FontMeasures {
  key: string
  boxes: Map<number, Box>
}

/**
 * One search of a scaled pane for its font: the largest font known to fit (`fits`), the least known not to (`over`), the changes it
 * has made (`changes`), and `last` once its count ran out and its last change was made.
 */
export interface FontSearch {
  key: string
  fits?: number
  over?: number
  changes: number
  last?: boolean
}

const fitsIn = (box: Box, at: SearchAt) => box.width <= at.width && box.height <= at.height

/** The largest font whose remembered box fits and the least whose box does not, in `at`'s pane. */
function boundsOf(m: FontMeasures, at: SearchAt): { fits?: number; over?: number } {
  let fits: number | undefined
  let over: number | undefined
  for (const [f, box] of m.boxes) {
    if (fitsIn(box, at)) fits = Math.max(fits ?? f, f)
    else over = Math.min(over ?? f, f)
  }
  return { fits, over }
}

/**
 * One step of a scaled pane's search for the largest font within SCALE_FONT and `at.cap` whose grid fits the pane: `font` is drawn
 * now, its element `box`. Returns the search (a new one, its count at zero, when `at` names another), the measures (begun again for
 * another grid or other metrics), the font to draw next, and whether that is a try: a size never measured for this grid and these
 * metrics. The same font ends the search, drawn shrunk only where its box does not fit.
 *
 * A font's cells are whole pixels, so one size up can be a fifth wider or exactly as wide, and a guess (the font times how much larger
 * the pane is, rounded) cannot say which: what is known comes from the boxes measured, each judged against this pane by arithmetic,
 * and the guess only chooses the next try among the sizes never measured. The search ends on a font that fits once the next size up
 * is known not to fit or the font is `at.cap`, and on the least size when that does not fit; where the answer is known it goes there
 * in one change. A box measured again otherwise than remembered, or boxes that say a larger font fits where a smaller does not, are
 * forgotten with all the rest, and the search goes on from what it measures. Past SCALE_CHANGES it settles on the largest size known
 * to fit, or the least size, and draws that.
 */
export function scaleStep(
  search: FontSearch | undefined,
  measures: FontMeasures | undefined,
  at: SearchAt,
  font: number,
  box: Box,
): { search: FontSearch; measures: FontMeasures; font: number; tried: boolean } {
  const mk = measureKey(at)
  let m: FontMeasures = measures?.key === mk ? measures : { key: mk, boxes: new Map() }
  const key = searchKey(at)
  const s: FontSearch = search?.key === key ? search : { key, changes: 0 }
  const seen = m.boxes.get(font)
  if (seen && (seen.width !== box.width || seen.height !== box.height)) m = { key: mk, boxes: new Map() }
  m.boxes.set(font, { width: box.width, height: box.height })
  let b = boundsOf(m, at)
  if (b.fits !== undefined && b.over !== undefined && b.over <= b.fits) {
    m = { key: mk, boxes: new Map([[font, { width: box.width, height: box.height }]]) }
    b = boundsOf(m, at)
  }
  s.fits = b.fits
  s.over = b.over
  if (s.last) return { search: s, measures: m, font, tried: false }
  const lo = SCALE_FONT.min
  const hi = Math.max(lo, at.cap)
  const fits = fitsIn(box, at)
  const inBounds = font >= lo && font <= hi
  if (inBounds && fits && (font === hi || s.over === font + 1)) return { search: s, measures: m, font, tried: false }
  if (inBounds && !fits && font === lo) return { search: s, measures: m, font, tried: false }
  // The largest size known to fit (or the least size, where none is): where the search ends without another try.
  const best = Math.min(hi, Math.max(lo, s.fits ?? lo))
  let next: number
  if (s.changes >= SCALE_CHANGES) {
    s.last = true
    next = best
  } else {
    // The sizes never measured, between the largest known to fit and the least known not to.
    const from = Math.max(lo, (s.fits ?? lo - 1) + 1)
    const to = Math.min(hi, (s.over ?? hi + 1) - 1)
    const k = Math.min(at.width / box.width, at.height / box.height)
    next = from > to ? best : Math.min(to, Math.max(from, Math.round(font * k)))
  }
  if (next !== font) s.changes++
  return { search: s, measures: m, font: next, tried: next !== font && !m.boxes.has(next) }
}
