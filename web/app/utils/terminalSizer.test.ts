import { describe, expect, it } from 'vitest'
import { holdsSize, nextScaledFont, SCALE_FONT, scaledFont, showsScaled, sizedElsewhere, sizerChip, sizesSession, type FontTries, type SizerView } from './terminalSizer'

const base: SizerView = { fit: 'fill', mayFit: true, welcomed: true, sizer: true, sizedBy: 'me', me: 'me', compact: false, ended: false, roster: [{ id: 'me', name: 'Nate' }, { id: 'j', name: 'Jane' }], cols: 212, rows: 54 }

describe('who sizes the terminal', () => {
  it('fills the pane and sizes the session while this view holds the size', () => {
    expect(holdsSize(base)).toBe(true)
    expect(sizesSession(base)).toBe(true)
    expect(showsScaled(base)).toBe(false)
    expect(sizerChip(base)).toBe(null)
  })

  it("scales the session's grid and offers Fit to my window when another viewer holds it", () => {
    const v = { ...base, sizedBy: 'j' }
    expect(holdsSize(v)).toBe(false)
    expect(sizesSession(v)).toBe(false)
    expect(showsScaled(v)).toBe(true)
    expect(sizerChip(v)).toEqual({ who: 'Jane', cols: 212, rows: 54 })
  })

  it('names a viewer it does not know, and nobody holding the size', () => {
    expect(sizerChip({ ...base, sizedBy: 'gone' })?.who).toBe('another window')
    expect(sizerChip({ ...base, sizedBy: '' })?.who).toBe('a window that left')
  })

  it('holds the size for every controller of an older owner, as before', () => {
    const v = { ...base, sizer: false, sizedBy: '' }
    expect(holdsSize(v)).toBe(true)
    expect(showsScaled(v)).toBe(false)
    expect(sizerChip(v)).toBe(null)
  })

  it('scales a view-only or read-only full view, with no chip: it cannot take the size', () => {
    const v = { ...base, mayFit: false }
    expect(sizesSession(v)).toBe(false)
    expect(showsScaled(v)).toBe(true)
    expect(sizerChip(v)).toBe(null)
  })

  it('leaves tiles and scale views as they are, and shows nothing before the welcome or after the end', () => {
    expect(showsScaled({ ...base, fit: 'scale' })).toBe(true)
    expect(showsScaled({ ...base, fit: 'tile', sizedBy: 'j' })).toBe(false)
    expect(sizerChip({ ...base, fit: 'tile', sizedBy: 'j' })).toBe(null)
    expect(showsScaled({ ...base, welcomed: false, sizedBy: 'j' })).toBe(false)
    expect(sizerChip({ ...base, welcomed: false, sizedBy: 'j' })).toBe(null)
    expect(sizerChip({ ...base, ended: true, sizedBy: 'j' })).toBe(null)
    expect(sizerChip({ ...base, compact: true, sizedBy: 'j' })).toBe(null)
  })
})

describe('the font a scaled pane draws the grid at (#906)', () => {
  it("never draws a following full view's grid larger than its own font: a tile's six lines in a wide pane stay at 13 px", () => {
    // A guest's pane four times the grid drawn at 13 px: before #906 the grid was drawn at 28 px.
    expect(scaledFont(13, 4, 'fill', 13)).toBe(13)
    expect(scaledFont(13, 1.2, 'fill', 13)).toBe(13)
    // A view whose own font is larger keeps that as its bound, never past SCALE_FONT's.
    expect(scaledFont(13, 4, 'fill', 16)).toBe(16)
    expect(scaledFont(13, 4, 'fill', 40)).toBe(SCALE_FONT.max)
  })

  it('still draws a grid larger than the pane smaller, down to the least size', () => {
    expect(scaledFont(13, 0.5, 'fill', 13)).toBe(7)
    expect(scaledFont(13, 0.1, 'fill', 13)).toBe(SCALE_FONT.min)
  })

  it('lets a scale view (a view-only tile) fill its pane', () => {
    expect(scaledFont(13, 4, 'scale', 13)).toBe(SCALE_FONT.max)
    expect(scaledFont(13, 1.5, 'scale', 13)).toBe(20)
  })
})

describe('the font a scaled pane settles on, try by try', () => {
  /** A font's cell in whole pixels, as xterm.js measures the bundled font: 5 x 12 at 9 px, 6 x 13 at 10 px, 8 x 17 at 13 px. */
  const cell = (font: number) => ({ w: Math.round(font * 0.6), h: Math.round(font * 1.3) })
  /** The view's own steps (TerminalView's applyScale): at most six changes, each drawn, its grid measured again. */
  function settle(start: number, grid: { cols: number; rows: number }, pane: { w: number; h: number }, fit: SizerView['fit'] = 'fill', own = 13) {
    const tries: FontTries = {}
    const drawn = [start]
    /** The sizes drawn after a size the grid did not fit at, and as large: none, for a search that stops. */
    const backAgain: number[] = []
    let over = Number.POSITIVE_INFINITY
    let font = start
    for (let i = 0; i < 6; i++) {
      const c = cell(font)
      const k = Math.min(pane.w / (grid.cols * c.w), pane.h / (grid.rows * c.h))
      if (k < 1) over = Math.min(over, font)
      const want = nextScaledFont(font, k, fit, own, tries)
      if (want === font) return { font, drawn, backAgain, settled: true }
      if (want >= over) backAgain.push(want)
      font = want
      drawn.push(font)
    }
    return { font, drawn, backAgain, settled: false }
  }
  const grid = { cols: 132, rows: 47 }

  it('stops on the largest size whose grid fits, from any size, never going back to a size too large', () => {
    // A guest's pane 712 pixels wide: the grid fits at 9 px (660), not at 10 (792). The guess alone went 13, 9, 10, 9, 10, 9, 10 and
    // stopped there as its six changes ran out, shrunk.
    for (let start = SCALE_FONT.min; start <= SCALE_FONT.max; start++) {
      const got = settle(start, grid, { w: 712, h: 700 })
      expect(got, `from ${start} px: ${got.drawn.join(', ')}`).toMatchObject({ font: 9, settled: true, backAgain: [] })
    }
  })

  it("keeps a view's own size where the grid fits at it, and a scale view's largest size that fits", () => {
    expect(settle(9, grid, { w: 1440, h: 900 })).toMatchObject({ font: 13, settled: true })
    expect(settle(9, grid, { w: 1440, h: 900 }, 'scale')).toMatchObject({ font: 14, settled: true })
  })

  it('stops on the least size where no size fits: only that grid is shrunk', () => {
    expect(settle(13, grid, { w: 300, h: 200 })).toMatchObject({ font: SCALE_FONT.min, settled: true })
  })
})

describe('a view that cannot take the size says another window sets it', () => {
  const viewOnly: SizerView = { ...base, mayFit: false, sizedBy: 'j' }
  it('on a full view that may not size the session, whoever holds the size, an older owner too', () => {
    expect(sizedElsewhere(viewOnly)).toBe(true)
    expect(sizedElsewhere({ ...viewOnly, sizedBy: '' })).toBe(true)
    expect(sizedElsewhere({ ...viewOnly, sizer: false })).toBe(true)
    // The view-only line and the controller's chip never show together.
    expect(sizerChip(viewOnly)).toBe(null)
  })

  it('never on a view that may take the size (it has the chip), a tile, a scale view, before the welcome, or once ended', () => {
    expect(sizedElsewhere({ ...base, sizedBy: 'j' })).toBe(false)
    expect(sizerChip({ ...base, sizedBy: 'j' })).not.toBe(null)
    expect(sizedElsewhere(base)).toBe(false)
    expect(sizedElsewhere({ ...viewOnly, fit: 'scale' })).toBe(false)
    expect(sizedElsewhere({ ...viewOnly, fit: 'tile' })).toBe(false)
    expect(sizedElsewhere({ ...viewOnly, compact: true })).toBe(false)
    expect(sizedElsewhere({ ...viewOnly, welcomed: false })).toBe(false)
    expect(sizedElsewhere({ ...viewOnly, ended: true })).toBe(false)
  })
})
