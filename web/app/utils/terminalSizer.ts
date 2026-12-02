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
  return `${at.cols}x${at.rows}:${at.width}x${at.height}:${at.cap}:${at.dpr}:${at.renderer}:${at.fonts}`
}

/**
 * One search of a scaled pane for its font: the largest font seen to fit (`fits`), the least seen not to (`over`), the changes it
 * has made (`changes`), and `last` once its count ran out and its last change was made.
 */
export interface FontSearch {
  key: string
  fits?: number
  over?: number
  changes: number
  last?: boolean
}

/**
 * One step of a scaled pane's search for the largest font within SCALE_FONT and `cap` whose grid fits the pane: `font` is drawn now,
 * its grid `k` times smaller than the pane (below 1, it does not fit). Returns the search (a new one, its bounds empty and its count at
 * zero, when `key` names another) and the font to draw next; the same font ends the search, drawn shrunk by `k` only where it is below
 * 1.
 *
 * A font's cells are whole pixels, so one size up can be a fifth wider or exactly as wide, and a guess (the font times `k`, rounded)
 * cannot say which: it only chooses the next try, within the sizes not yet seen. The search ends on a font that fits once the next
 * size up has been seen not to fit or the font is `cap`, and on the least size when that does not fit. What it remembers that the
 * pane now contradicts (a size seen to fit does not, or the reverse) it forgets, and searches again from what it sees. Past
 * SCALE_CHANGES it settles on the largest size it has seen fit, or the least size, and draws that.
 */
export function scaleStep(search: FontSearch | undefined, key: string, font: number, k: number, cap: number): { search: FontSearch; font: number } {
  const s: FontSearch = search?.key === key ? search : { key, changes: 0 }
  if (s.last) return { search: s, font }
  const lo = SCALE_FONT.min
  const hi = Math.max(lo, cap)
  const fits = k >= 1
  if (fits) {
    if (s.over !== undefined && s.over <= font) s.fits = s.over = undefined
    s.fits = Math.max(s.fits ?? Number.NEGATIVE_INFINITY, font)
  } else {
    if (s.fits !== undefined && s.fits >= font) s.fits = s.over = undefined
    s.over = Math.min(s.over ?? Number.POSITIVE_INFINITY, font)
  }
  const inBounds = font >= lo && font <= hi
  if (inBounds && fits && (font === hi || s.over === font + 1)) return { search: s, font }
  if (inBounds && !fits && font === lo) return { search: s, font }
  // The largest size seen to fit (or the least size, where none has): where the search ends without another try.
  const best = Math.min(hi, Math.max(lo, s.fits ?? lo))
  let next: number
  if (s.changes >= SCALE_CHANGES) {
    s.last = true
    next = best
  } else {
    // The sizes not yet seen, between the largest seen to fit and the least seen not to.
    const from = Math.max(lo, (s.fits ?? lo - 1) + 1)
    const to = Math.min(hi, (s.over ?? hi + 1) - 1)
    next = from > to ? best : Math.min(to, Math.max(from, Math.round(font * k)))
  }
  if (next !== font) s.changes++
  return { search: s, font: next }
}
