import { describe, expect, it } from 'vitest'
import { askOwedFit, holdsSize, owedFitAsk, SCALE_CHANGES, SCALE_FONT, scaledFont, scaleStep, showsScaled, sizedElsewhere, sizerChip, sizesSession, type Box, type FontMeasures, type FontSearch, type SizerView } from './terminalSizer'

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

describe("a scaled pane's search for its font", () => {
  /** A font's cell in CSS pixels, as a renderer measures the bundled font. */
  type Cells = (font: number) => { w: number; h: number }
  const SHAPES: Record<string, Cells> = {
    // One step up is a pixel wider every other size or so: 5 x 12 at 9 px, 6 x 13 at 10 px, 8 x 17 at 13 px.
    plain: (f) => ({ w: Math.round(f * 0.6), h: Math.round(f * 1.3) }),
    // Two sizes share each width and height: 10 and 11 px are both 5 px wide.
    plateau: (f) => ({ w: Math.floor(f / 2), h: Math.floor(f * 1.2) }),
    // WebGL at a device pixel ratio of 1: a whole device pixel, 10 and 11 px both 6 px wide.
    webgl: (f) => ({ w: Math.floor(f * 0.6015), h: Math.ceil(f * 1.17) }),
    // WebGL at a ratio of 2: whole device pixels, half pixels of CSS.
    webgl2: (f) => ({ w: Math.floor(f * 0.6015 * 2) / 2, h: Math.ceil(f * 1.17 * 2) / 2 }),
    // The DOM renderer: the measured width as it is.
    dom: (f) => ({ w: f * 0.6015, h: Math.ceil(f * 1.17) }),
  }
  /** What one view sees: the grid, the pane, the cells, and the largest font it may draw at. */
  interface Scene {
    cols: number
    rows: number
    width: number
    height: number
    cap: number
    dpr: number
    renderer: string
    fonts: number
    cells: Cells
  }
  /** The terminal's padding: the grid drawn at a font is its cells and this. */
  const PAD = 16
  /** The terminal element's box at `font`, as TerminalView's applyScale measures it: whole pixels. */
  function boxOf(sc: Scene, font: number): Box {
    const c = sc.cells(font)
    return { width: Math.round(sc.cols * c.w + PAD), height: Math.round(sc.rows * c.h + PAD) }
  }
  /** How many times smaller than the pane the grid drawn at `font` is. */
  function kOf(sc: Scene, font: number): number {
    const b = boxOf(sc, font)
    return Math.min(sc.width / b.width, sc.height / b.height)
  }
  /** The answer: the largest font within the bounds whose grid fits, else the least. */
  function largest(sc: Scene): number {
    for (let f = Math.min(sc.cap, SCALE_FONT.max); f > SCALE_FONT.min; f--) if (kOf(sc, f) >= 1) return f
    return SCALE_FONT.min
  }
  /** A view's search and measures as applyScale keeps them, and the font its terminal draws at. */
  interface View {
    search?: FontSearch
    measures?: FontMeasures
    font: number
  }
  /** The view's own steps: applyScale, called again on the frame after each change, until a step keeps the font. */
  function settle(v: View, sc: Scene) {
    const drawn = [v.font]
    let tries = 0
    for (let i = 0; i <= SCALE_CHANGES + 2; i++) {
      const step = scaleStep(v.search, v.measures, sc, v.font, boxOf(sc, v.font))
      v.search = step.search
      v.measures = step.measures
      if (step.font === v.font) return { font: v.font, k: kOf(sc, v.font), drawn, changes: drawn.length - 1, tries }
      if (step.tried) tries++
      v.font = step.font
      drawn.push(v.font)
    }
    throw new Error(`no end: ${drawn.join(', ')}`)
  }
  /** Settles `v` in `sc` and judges it: on the largest font that fits, unshrunk; shrunk at the least size only where it does not fit. */
  function judge(v: View, sc: Scene, at: string) {
    const got = settle(v, sc)
    const want = largest(sc)
    const shrunk = got.k < 1
    if (got.font !== want || shrunk !== kOf(sc, want) < 1) {
      throw new Error(`${at}: ended on ${got.font}${shrunk ? ' shrunk' : ''}, the largest that fits is ${want} (${got.drawn.join(', ')})`)
    }
    return got
  }
  const scene = (o: Partial<Scene>): Scene => ({ cols: 132, rows: 47, width: 712, height: 700, cap: 13, dpr: 1, renderer: 'webgl', fonts: 1, cells: SHAPES.plain!, ...o })

  it('E1: the device pixel ratio changing under the same grid and pane begins a new search, and the view ends unshrunk on a size that fits', () => {
    // 132 columns in an 850-pixel pane: at a ratio of 1, 11 px is 808 pixels with the padding and 12 px is 940; at a ratio of 2 the
    // same 11 px is 874, and 10 px (808) is the largest that fits. A search remembered from the first ratio kept 11, shrunk.
    const v: View = { font: 13 }
    const at1 = scene({ width: 850, rows: 10, cap: 28, cells: SHAPES.webgl! })
    expect(judge(v, at1, 'at a ratio of 1').font).toBe(11)
    const at2 = { ...at1, dpr: 2, cells: SHAPES.webgl2! }
    expect(judge(v, at2, 'at a ratio of 2')).toMatchObject({ font: 10 })
    expect(kOf(at2, 10)).toBeGreaterThanOrEqual(1)
    // And back: 11 px fits again.
    expect(judge(v, at1, 'back at a ratio of 1').font).toBe(11)
  })

  it("E2: the owner's grid changing back and forth begins a new search each time, with a count of its own", () => {
    // A 712 x 700 pane: 132 x 47 fits at 9 px, not at 10; 80 x 24 fits at the view's own 13. Six changes for the view's life ran out
    // on the fourth grid, and 132 x 47 stayed at 13 px, shrunk to 0.76.
    const v: View = { font: 13 }
    const big = scene({})
    const small = scene({ cols: 80, rows: 24 })
    for (const [i, sc] of [big, small, big, small, big, small, big, small, big, small, big].entries()) {
      const got = judge(v, sc, `grid ${i + 1}, ${sc.cols} x ${sc.rows}`)
      expect(got.k, `grid ${i + 1} unshrunk`).toBeGreaterThanOrEqual(1)
    }
    expect(v.font).toBe(9)
  })

  it('E3: a size whose guess rounds to itself is not the end where the next size up has cells as wide and fits', () => {
    // 132 columns in an 820-pixel pane: 10 and 11 px are both 6 pixels wide (808 with the padding), 12 px is 940.
    const sc = scene({ width: 820, rows: 10, cap: 28, cells: SHAPES.webgl! })
    expect(Math.round(10 * kOf(sc, 10))).toBe(10)
    expect(settle({ font: 10 }, sc)).toMatchObject({ font: 11, drawn: [10, 11, 12, 11] })
  })

  it('a pane dragged narrower and back changes the font only when the largest size that fits changes, and once measured in one change with no try', () => {
    // A 202 x 41 grid, WebGL at a ratio of 1, its own font up to 13; the pane 1600 pixels wide down to 450 in fifty steps and back.
    // The largest size that fits goes 13, 11, 9, 8, 6, 5 (the size between each pair has the larger one's width) and back up.
    const widths = Array.from({ length: 50 }, (_, i) => 1600 - Math.round((i * (1600 - 450)) / 49))
    const v: View = { font: 13 }
    const base = scene({ cols: 202, rows: 41, width: widths[0]!, height: 900, cap: 13, cells: SHAPES.webgl! })
    judge(v, base, 'before the drag')
    const count = { narrower: { changes: 0, moved: 0, tries: 0 }, wider: { changes: 0, moved: 0, tries: 0 } }
    let last = v.font
    for (const [pass, list] of [['narrower', widths], ['wider', [...widths].reverse()]] as const) {
      for (const width of list) {
        const got = judge(v, { ...base, width }, `${pass}, ${width} pixels`)
        const moved = got.font !== last
        // A step whose largest size stays makes no change; one whose largest size moves makes one, and a try more for each size it
        // had never measured that was not the answer.
        expect(got.changes, `${pass}, ${width} pixels: ${got.drawn.join(', ')}`).toBe((moved ? 1 : 0) + got.tries - (moved && got.tries > 0 ? 1 : 0))
        count[pass].changes += got.changes
        count[pass].tries += got.tries
        if (moved) count[pass].moved++
        last = got.font
      }
    }
    // On the way down each change is a try of a size never measured: five land on the next largest size, three are the size above it.
    expect(count.narrower).toEqual({ changes: 8, moved: 5, tries: 8 })
    // Every size measured on the way down: the way back changes the font exactly when the largest size moves, and tries nothing.
    expect(count.wider).toEqual({ changes: 5, moved: 5, tries: 0 })
  })

  const GRIDS = [
    [20, 6],
    [40, 12],
    [80, 24],
    [100, 30],
    [132, 47],
    [160, 50],
    [202, 41],
    [250, 60],
    [300, 80],
  ] as const
  const PANES = [
    [150, 120],
    [300, 200],
    [372, 287],
    [390, 600],
    [600, 400],
    [712, 700],
    [726, 533],
    [820, 600],
    [850, 900],
    [1000, 700],
    [1286, 533],
    [1440, 900],
    [2000, 900],
  ] as const
  const CAPS = [13, 16, SCALE_FONT.max]
  /** The most changes a search here makes. */
  const WORST_CHANGES = 5
  const STARTS = Array.from({ length: SCALE_FONT.max - SCALE_FONT.min + 5 }, (_, i) => SCALE_FONT.min - 2 + i)

  it('ends on the largest size that fits from every starting size, for every grid, pane, shape of cells and bound', () => {
    let searches = 0
    let worst = 0
    for (const [name, cells] of Object.entries(SHAPES)) {
      for (const [cols, rows] of GRIDS) {
        for (const [width, height] of PANES) {
          for (const cap of CAPS) {
            const sc = scene({ cols, rows, width, height, cap, cells, renderer: name })
            for (const start of STARTS) {
              const got = judge({ font: start }, sc, `${name} ${cols} x ${rows} in ${width} x ${height}, up to ${cap}, from ${start}`)
              worst = Math.max(worst, got.changes)
              searches++
            }
          }
        }
      }
    }
    expect(searches).toBe(5 * GRIDS.length * PANES.length * CAPS.length * STARTS.length)
    // The worst search makes few changes; SCALE_CHANGES only bounds a hang.
    expect(worst).toBeLessThanOrEqual(WORST_CHANGES)
  })

  it('ends on the largest size that fits after each event of a sequence: grids back and forth, the pane, the cells under them', () => {
    let events = 0
    let worst = 0
    for (const [width, height] of PANES) {
      for (const cap of CAPS) {
        for (const [a, b] of GRIDS.flatMap((g, i) => GRIDS.filter((_, j) => j !== i).map((h) => [g, h] as const))) {
          const v: View = { font: 13 }
          const base = scene({ cols: a[0], rows: a[1], width, height, cap, cells: SHAPES.webgl! })
          const seq: Array<[string, Scene]> = [
            ['first grid', base],
            ['second grid', { ...base, cols: b[0], rows: b[1] }],
            ['first again', base],
            ['second again', { ...base, cols: b[0], rows: b[1] }],
            ['first a third time', base],
            ['a ratio of 2', { ...base, dpr: 2, cells: SHAPES.webgl2! }],
            ['the second grid at 2', { ...base, cols: b[0], rows: b[1], dpr: 2, cells: SHAPES.webgl2! }],
            ['the DOM renderer', { ...base, cols: b[0], rows: b[1], dpr: 2, renderer: 'dom', cells: SHAPES.dom! }],
            ['the font loaded again', { ...base, cols: b[0], rows: b[1], dpr: 2, renderer: 'dom', fonts: 2, cells: SHAPES.plateau! }],
            ['a narrower pane', { ...base, cols: b[0], rows: b[1], width: Math.round(width * 0.7), fonts: 3, cells: SHAPES.plain! }],
            ['a wider pane', { ...base, cols: b[0], rows: b[1], width: Math.round(width * 1.4), fonts: 3, cells: SHAPES.plain! }],
            ['the first grid in it', { ...base, width: Math.round(width * 1.4), fonts: 3, cells: SHAPES.plain! }],
            ['the first grid in a narrower pane', { ...base, width: Math.round(width * 0.8), fonts: 3, cells: SHAPES.plain! }],
            ['back to a ratio of 1', base],
          ]
          for (const [name, sc] of seq) {
            const got = judge(v, sc, `${a.join(' x ')} and ${b.join(' x ')} in ${width} x ${height} up to ${cap}: ${name}`)
            worst = Math.max(worst, got.changes)
            events++
          }
        }
      }
    }
    expect(events).toBe(PANES.length * CAPS.length * GRIDS.length * (GRIDS.length - 1) * 14)
    expect(worst).toBeLessThanOrEqual(WORST_CHANGES)
  })

  it("a step that keeps the font is the end: the view's next measure of the same grid changes nothing", () => {
    const sc = scene({})
    const v: View = { font: 20 }
    judge(v, sc, 'first')
    const again = settle(v, sc)
    expect(again.changes).toBe(0)
  })

  it('where what it sees contradicts what it saw, it searches again, and past its count ends on a size it saw fit, or the least', () => {
    // A pane whose measure of a font is a coin toss (a seeded one): nothing a real pane does, and the search still ends, within its
    // count and one change more, on the largest size seen to fit in its last tries, never on one only seen not to fit.
    let seed = 7
    const coin = () => ((seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648)
    for (let run = 0; run < 2000; run++) {
      const seenFit = new Set<number>()
      let font = 5 + (run % 24)
      let search: FontSearch | undefined
      let measures: FontMeasures | undefined
      let changes = 0
      const pane = scene({ width: 1000, height: 1000, cap: SCALE_FONT.max })
      for (;;) {
        const fit = coin() < 0.5
        if (fit) seenFit.add(font)
        const step = scaleStep(search, measures, pane, font, { width: fit ? 900 : 1100, height: 500 + font })
        search = step.search
        measures = step.measures
        if (step.font === font) break
        font = step.font
        changes++
        expect(changes, `run ${run}`).toBeLessThanOrEqual(SCALE_CHANGES + 1)
      }
      if (search?.last) expect(font === SCALE_FONT.min || seenFit.has(font), `run ${run} ended on ${font}`).toBe(true)
    }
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

describe('the fit a move back to the terminal owes', () => {
  /** The ways asking takes, each call noted: `fit` is the one that changes the view's terminal. */
  function ways() {
    const calls: string[] = []
    return {
      calls,
      fit: () => (calls.push('fit'), { cols: 200, rows: 50 }),
      measure: () => (calls.push('measure'), { cols: 120, rows: 40 }),
      send: (cols: number, rows: number) => void calls.push(`send ${cols}x${rows}`),
    }
  }

  it('is asked with a fit by the view that holds the size, and by every view of an older owner', () => {
    expect(owedFitAsk(base)).toBe('fit')
    const w = ways()
    askOwedFit(base, w)
    expect(w.calls).toEqual(['fit', 'send 200x50'])
    expect(owedFitAsk({ ...base, sizer: false, sizedBy: 'j' })).toBe('fit')
  })

  it('asks nothing of a view that follows another window, and changes nothing in it', () => {
    const follower = { ...base, sizedBy: 'j' }
    expect(owedFitAsk(follower)).toBe(null)
    const w = ways()
    askOwedFit(follower, w)
    expect(w.calls).toEqual([])
    // Nor of a view that may not size the session (a scale view, a read-only one, a view link), whoever holds it.
    for (const v of [{ ...base, mayFit: false }, { ...base, mayFit: false, sizedBy: '' }]) {
      const n = ways()
      askOwedFit(v, n)
      expect(n.calls).toEqual([])
    }
  })

  it('is measured, never fitted, while nobody holds the size: an owner that does not give it answers nothing', () => {
    const none = { ...base, sizedBy: '' }
    expect(owedFitAsk(none)).toBe('measure')
    const w = ways()
    askOwedFit(none, w)
    expect(w.calls).toEqual(['measure', 'send 120x40'])
  })

  it('sends nothing for a size not measured (a pane not laid out, no cell known)', () => {
    const w = { ...ways(), measure: () => ({ cols: 0, rows: 0 }) }
    const calls: string[] = []
    askOwedFit({ ...base, sizedBy: '' }, { ...w, send: (c, r) => void calls.push(`send ${c}x${r}`) })
    expect(calls).toEqual([])
  })
})
