import { execFileSync, spawn } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test } from '@playwright/test'
import { BEGIN_BYTE, beginTerminal } from '../app/utils/terminalStream'

// Issue 1228, the differential test: the server's model of a session's terminal (internal/xterm, a Go port of xterm.js 6.0.0's
// core) against the xterm.js the app runs. For each case and each cut, in one page: A, an xterm.js fed the program's bytes and
// resizes from the start; B, a fresh xterm.js of the session's size then, fed the model's written state in the frames the server
// sends it in, then the same bytes and resizes after the cut. Compared through xterm's own buffers (every line's cells, wrapped
// flags, the cursor, the screens, the modes, the pen, the parser mid-sequence): the model's state against A at the cut (the port),
// B against A at the cut (the writer), and B against A at the end (the promise: a window that opens late holds what one that
// watched from the start holds). The cases and the model's side come from `go test ./internal/xterm -run
// TestExportDifferentialCases`.

const root = fileURLToPath(new URL('../..', import.meta.url))
const xtermJS = createRequire(import.meta.url).resolve('@xterm/xterm/lib/xterm.js')

interface Step {
  w?: string
  r?: [number, number]
}
interface Cut {
  at: number
  why: string
  state: string[]
  bytes: number
  nanos: number
  inexact: string[] | null
  model: unknown
  over?: string[]
  judgeCut: boolean
  judgeEnd: boolean
  /** What shows is exact at the cut (the lists keeping rows out of view), and after the rest, which resizes nothing. */
  judgeShown: boolean
  judgeShownEnd: boolean
  /** The steps after the cut through the program's next full redraw (0 or absent: none follows). */
  redraw?: number
  selection: string
  /** The cut is inside a string the model keeps none or only part of: a late window says nothing back after it, and ends as the
   * watching one but for endBut (what the string does in a watching window and not in a late one). */
  stringCut?: boolean
  endBut?: string[]
  /** The state for a window that asked for fewer lines than the history holds (the server's cut): the rows written, the first a
   * line's first row but where no row kept begins a line (inside). */
  fewer?: { lines: number; held: number; inside: boolean; state: string[]; judgeCut: boolean }
}
interface Case {
  name: string
  cols: number
  rows: number
  scrollback: number
  steps: Step[]
  cuts: Cut[]
  final: unknown
  finalOver?: string[]
  unopened?: boolean
}

let cases: Case[] = []
let dir = ''

test.beforeAll(() => {
  dir = mkdtempSync(join(tmpdir(), 'terminal-state-'))
  const out = join(dir, 'cases.json')
  execFileSync('go', ['test', './internal/xterm/', '-run', '^TestExportDifferentialCases$', '-count=1'], {
    cwd: root,
    env: { ...process.env, XTERM_DIFF_OUT: out, GOFLAGS: '-buildvcs=false' }, // XTERM_GEN, XTERM_ONLY pass through
    timeout: 300_000,
    stdio: 'pipe',
  })
  cases = (JSON.parse(readFileSync(out, 'utf8')) as { cases: Case[] }).cases
})

test.afterAll(() => {
  if (dir) rmSync(dir, { recursive: true, force: true })
})

/** The page side: make a terminal, feed it, dump it as the Go side's dump_test.go does. */
function pageHelpers(): void {
  const w = window as unknown as Record<string, unknown>
  const HAS_EXT = 0x10000000
  const colorKey = (v: number): string => {
    const m = (v & 0x3000000) >>> 24
    const val = m === 1 || m === 2 ? v & 0xff : m === 3 ? v & 0xffffff : 0
    return `${m}:${val}`
  }
  type Ext = { _ext: number; _urlId: number } | undefined
  type Core = any // eslint-disable-line @typescript-eslint/no-explicit-any
  const attrKey = (core: Core, fg: number, bg: number, ext: Ext): string => {
    let k = `${colorKey(fg)}/${colorKey(bg)}/${(fg >>> 26).toString(16)}/${((bg & ~HAS_EXT) >>> 26).toString(16)}`
    if (bg & HAS_EXT) {
      const e = ext ? ext._ext : 0
      const u = ext ? ext._urlId : 0
      k += `/u${(e & 0x1c000000) >>> 26}:${colorKey(e & 0x3ffffff)}`
      if (u) {
        const d = core._oscLinkService.getLinkData(u)
        k += `/L${d?.id ?? ''};${d?.uri ?? ''}`
      }
    }
    return k
  }
  const rgbOf = (c: { rgba: number }) => `${(c.rgba >>> 24) & 255},${(c.rgba >>> 16) & 255},${(c.rgba >>> 8) & 255}`
  // The colours a program set: those that are not the theme's own (a restore puts back the theme's very object).
  const paletteDump = (core: Core): string[] => {
    const ts = core._themeService
    if (!ts) return []
    const cur = ts.colors
    const rc = ts._restoreColors
    const out: string[] = []
    for (let i = 0; i < 256; i++) if (cur.ansi[i] !== rc.ansi[i]) out.push(`${i}=${rgbOf(cur.ansi[i])}`)
    ;(['foreground', 'background', 'cursor'] as const).forEach((k, j) => {
      if (cur[k] !== rc[k]) out.push(`${256 + j}=${rgbOf(cur[k])}`)
    })
    return out
  }
  const charsKey = (s: string): string => [...s].map((c) => c.codePointAt(0)!.toString(16)).join('.')
  const charsetName = (cs: Record<string, string> | undefined): string => {
    if (!cs) return '-'
    return Object.keys(cs)
      .map((k) => [k.charCodeAt(0), cs[k]!.charCodeAt(0)] as const)
      .sort((a, b) => a[0] - b[0])
      .map(([k, v]) => `${k.toString(16)}=${v.toString(16)}`)
      .join(',')
  }
  const lineKey = (core: Core, line: Core, cols: number): string => {
    const data: Uint32Array = line._data
    let s = line.isWrapped ? 'W' : ''
    const width = Math.min(line.length, cols)
    s += String(width)
    for (let c = width; c < line.length; c++) {
      if (data[c * 3] !== 1 << 22 || data[c * 3 + 1] !== 0 || data[c * 3 + 2] !== 0) {
        s += '+hidden'
        break
      }
    }
    let prev = ''
    let n = 0
    for (let c = 0; c < width; c++) {
      const content = data[c * 3]!
      const fg = data[c * 3 + 1]!
      const bg = data[c * 3 + 2]!
      const cp = content & 0x1fffff
      const ch = content & 0x200000 ? line._combined[c] : cp ? String.fromCodePoint(cp) : ''
      const k = `${charsKey(ch)}#${content >>> 22}#${attrKey(core, fg, bg, bg & HAS_EXT ? line._extendedAttrs[c] : undefined)}`
      if (k === prev) {
        n++
        continue
      }
      if (n > 0) s += ` ${n}*${prev}`
      prev = k
      n = 1
    }
    if (n > 0) s += ` ${n}*${prev}`
    return s
  }
  const bufDump = (core: Core, b: Core, cols: number) => {
    const tabs: number[] = []
    for (let c = 0; c < cols; c++) if (b.tabs[c]) tabs.push(c)
    const lines: string[] = []
    for (let i = 0; i < b.lines.length; i++) lines.push(lineKey(core, b.lines.get(i), cols))
    const sa = b.savedCurAttrData
    return {
      length: b.lines.length,
      ybase: b.ybase,
      x: b.x,
      y: b.y,
      top: b.scrollTop,
      bottom: b.scrollBottom,
      saved: `${Math.min(b.savedX, cols - 1)},${b.savedY},${attrKey(core, sa.fg, sa.bg & ~HAS_EXT, undefined)},${charsetName(b.savedCharset)}`,
      tabs: tabs.join(','),
      lines,
    }
  }
  w.dumpXterm = (term: Core) => {
    const core = term._core
    const bs = core._bufferService.buffers
    const cols = core._bufferService.cols
    const ih = core._inputHandler
    const dm = core.coreService.decPrivateModes
    const cur = ih._curAttrData
    const cs = core._charsetService
    const p = ih._parser
    const e = cur.extended._ext
    return {
      cols,
      rows: core._bufferService.rows,
      active: bs.active === bs.normal ? 'normal' : 'alternate',
      normal: bufDump(core, bs.normal, cols),
      alt: bufDump(core, bs.alt, cols),
      modes: {
        insert: core.coreService.modes.insertMode,
        appCursor: dm.applicationCursorKeys,
        appKeypad: dm.applicationKeypad,
        paste: dm.bracketedPasteMode,
        origin: dm.origin,
        reverseWrap: dm.reverseWraparound,
        focus: dm.sendFocus,
        sync: dm.synchronizedOutput,
        wrap: dm.wraparound,
        cursorStyle: dm.cursorStyle ?? '',
        cursorBlink: dm.cursorBlink === undefined ? '' : String(dm.cursorBlink),
        hidden: core.coreService.isCursorHidden,
        mouse: core.coreMouseService.activeProtocol,
        encoding: core.coreMouseService.activeEncoding,
        convertEol: core.optionsService.rawOptions.convertEol,
        blinkOption: !!core.optionsService.rawOptions.cursorBlink,
      },
      pen: `${attrKey(core, cur.fg, cur.bg, cur.extended)}/hidden-u${(e & 0x1c000000) >>> 26}:${colorKey(e & 0x3ffffff)}`,
      charset: `${cs.glevel}|${[0, 1, 2, 3].map((i) => charsetName(cs._charsets[i])).join(',')}|${charsetName(cs.charset)}`,
      title: ih._windowTitle,
      icon: ih._iconName,
      palette: paletteDump(core),
      wedged: !!term.__wedged,
      join: p.precedingJoinState,
      parser:
        p.currentState === 0
          ? '0'
          : `${p.currentState}|${p._params
              .toArray()
              .map((v: number | number[]) => (Array.isArray(v) ? `[${v.join(',')}]` : String(v)))
              .join(',')}|${p._collect >>> 0}`,
    }
  }
  // What shows (dump_test.go's shownDump): each screen's rows as the renderer reads them, the slot at the list's base and the row
  // (past the list's end too; '-' for a slot with no line), the list's length and base left out, the saved cursor by the row a
  // restore puts it on (the alternate screen's left out while it is not up).
  w.shownXterm = (term: Core) => {
    const d = (w.dumpXterm as (t: Core) => Record<string, Record<string, unknown>>)(term)
    const core = term._core
    const bs = core._bufferService.buffers
    const cols = core._bufferService.cols
    const rows = core._bufferService.rows
    for (const [name, b] of [
      ['normal', bs.normal],
      ['alt', bs.alt],
    ] as const) {
      const o = d[name]!
      o.length = 0
      o.ybase = 0
      const lines: string[] = []
      if (b.lines.length > 0)
        for (let r = 0; r < rows; r++) {
          const l = b.lines.get(b.ybase + r)
          // Cells past the width do not show.
          lines.push(l ? lineKey(core, l, cols).replace('+hidden', '') : '-')
        }
      o.lines = lines
      const sa = b.savedCurAttrData
      o.saved = b === bs.alt && bs.active !== bs.alt ? '' : `${Math.min(b.savedX, cols - 1)},${Math.max(b.savedY - b.ybase, 0)},${attrKey(core, sa.fg, sa.bg & ~HAS_EXT, undefined)},${charsetName(b.savedCharset)}`
    }
    return d
  }
  const T = (w as unknown as { Terminal: new (o: object) => Core }).Terminal
  // Opened, as the app's are: the colours a program sets live only on an opened terminal (its theme service).
  w.makeTerm = (cols: number, rows: number, scrollback: number, unopened?: boolean) => {
    const t = new T({ cols, rows, scrollback, allowProposedApi: true })
    if (unopened) return t
    const el = document.createElement('div')
    document.body.appendChild(el)
    t.open(el)
    t.__el = el
    return t
  }
  // The page's begin (utils/terminalStream.ts, put on the page as its own source by the test): CAN as a byte, then in its
  // callback the page's beginTerminal.
  w.begin = (term: Core, cols: number, rows: number) =>
    new Promise<void>((r) =>
      term.write(new Uint8Array([w.beginByte as number]), () => {
        ;(w.beginTerminal as (t: Core, c: number, r: number) => void)(term, cols, rows)
        r()
      }),
    )
  // What a terminal sends back (its answers to queries, as the page sends them to the program as typed input), from now on.
  w.said = (t: Core) => {
    const out = { s: '' }
    t.onData((d: string) => (out.s += d))
    t.onBinary((d: string) => (out.s += d))
    return out
  }
  w.disposeTerm = (t: Core) => {
    t.dispose()
    t.__el?.remove()
  }
  const bytes = (b64: string) => Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))
  // A write whose handler throws wedges xterm's write buffer: the throw reaches the page as an error event and no later
  // write of that terminal is parsed (its callback never runs). The terminal being fed is marked, and fed nothing more.
  let feeding: { term: Core; done: () => void } | null = null
  window.addEventListener('error', (e) => {
    if (!feeding) return
    e.preventDefault()
    feeding.term.__wedged = true
    feeding.done()
  })
  w.feed = async (term: Core, steps: Step[]) => {
    for (const s of steps) {
      if (s.r) term.resize(s.r[0], s.r[1])
      else if (!term.__wedged) {
        // A write whose callback never comes and that threw nothing is a hang of the harness: it fails at once, named.
        await new Promise<void>((r, reject) => {
          const hang = setTimeout(() => reject(new Error(`a write was not parsed in 20 s: ${s.w!.slice(0, 80)}`)), 20_000)
          const done = () => {
            clearTimeout(hang)
            r()
          }
          feeding = { term, done }
          term.write(bytes(s.w!), done)
        })
        feeding = null
      }
    }
  }
}

/** A dump's buffer as the spec reads it. */
interface Dump {
  normal: { length: number; ybase: number; saved: string; lines: string[] }
}

/** A dump with the normal screen's oldest `drop` lines left out, as a fresh terminal written the newest rows holds it: the saved
 * cursor's line counted from the first kept. */
function trimDump(d: Dump, drop: number): Dump {
  const n = d.normal
  const [x, y, ...rest] = n.saved.split(',')
  return { ...d, normal: { ...n, lines: n.lines.slice(drop), length: n.length - drop, ybase: n.ybase - drop, saved: [x, String(Math.max(Number(y) - drop, 0)), ...rest].join(',') } }
}

/** The first place two dumps differ, as a path and the two values; '' when they are the same. */
function firstDiff(a: unknown, b: unknown, path = ''): string {
  if (typeof a !== 'object' || a === null || typeof b !== 'object' || b === null) {
    return a === b ? '' : `${path}: ${JSON.stringify(a)} != ${JSON.stringify(b)}`
  }
  if (Array.isArray(a) !== Array.isArray(b)) return `${path}: one is a list`
  const keys = new Set([...Object.keys(a), ...Object.keys(b)])
  for (const k of keys) {
    const d = firstDiff((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k], `${path}.${k}`)
    if (d) return d
  }
  return ''
}

/**
 * Today's replay, the control: the last bytes of the raw output (the e2e server's 16 KiB ring), started where Ring.Snapshot starts
 * a wrapped ring (the first ESC, or the byte after the first line feed, within its first 4 KiB). A late window fed it must differ
 * from a watching one, or the test cannot see the bug it is for.
 */
function rawReplay(steps: Step[], at: number, ring = 16 << 10): string {
  const raw = Buffer.concat(steps.slice(0, at).filter((s) => s.w).map((s) => Buffer.from(s.w!, 'base64')))
  // A stream the ring still holds whole is replayed whole: no control there.
  if (raw.length <= ring) return ''
  let tail = raw.subarray(raw.length - ring)
  const head = tail.subarray(0, 4096)
  const lf = head.indexOf(0x0a)
  const esc = head.indexOf(0x1b)
  const start = lf >= 0 && (esc < 0 || lf + 1 < esc) ? lf + 1 : esc >= 0 ? esc : 0
  tail = tail.subarray(start)
  return tail.toString('base64')
}

/** The most one case (its cuts and its end) may take: a bound on a hang, raised into the test's timeout case by case. */
const CASE_MS = 30_000

interface Result {
  case: string
  cut: string
  port: string
  writer: string
  promise: string
  shown?: string
  shownRedraw?: string | null
  shownEnd?: string
  judgeShown?: boolean
  judgeShownEnd?: boolean
  inexact: string[]
  stateBytes: number
  writeMs: number
  feedMs: number
  judgeCut: boolean
  judgeEnd: boolean
  over?: string[]
  /** What the late window sent back while it read the written state, and what each window sent back after the cut. */
  said?: { state: string; a: string; b: string; focus: boolean }
  stringCut?: boolean
  endBut?: string[]
  /** Where the two windows' ends differ (a cut inside a string). */
  endDiffs?: string[]
}

/** The goldens (XTERM_GOLDEN names the file): xterm.js's own dumps at every cut and end, read by the Go test of the same name. */
const goldenOut = process.env.XTERM_GOLDEN ?? ''

test('the model of a session terminal holds what xterm.js holds, and a window fed its written state then the rest holds what a window that watched holds', async ({ page }, testInfo) => {
  test.setTimeout(600_000)
  await page.setContent('<!doctype html><meta charset="utf-8"><body></body>')
  await page.addScriptTag({ path: xtermJS })
  await page.evaluate(pageHelpers)
  const results: Result[] = []
  const controls: { case: string; cut: string; diff: string }[] = []
  const goldens: { name: string; cuts: { why: string; dump: unknown }[]; end: unknown }[] = []
  const judged = { port: 0, writer: 0, promise: 0, selection: 0, shown: 0, shownRedraw: 0, shownEnd: 0, quiet: 0, focusReports: 0, answers: 0, stringCuts: 0, fewer: 0, fewerShort: 0, notJudged: [] as string[] }
  for (const c of cases) {
    // Each case raises the test's timeout by its own bound (AGENTS.md: a long walk's steps each bring their cap).
    testInfo.setTimeout(testInfo.timeout + CASE_MS)
    if (results.length % 500 < 5) writeFileSync(testInfo.outputPath('results.json'), JSON.stringify({ results, controls }, null, 2))
    await page.evaluate((steps) => ((window as unknown as Record<string, unknown>).steps = steps), c.steps)
    const golden = { name: c.name, cuts: [] as { why: string; dump: unknown }[], end: null as unknown }
    for (const k of c.cuts) {
      const r = await page.evaluate(
        async ({ c, k }) => {
          const w = window as unknown as Record<string, any> // eslint-disable-line @typescript-eslint/no-explicit-any
          const steps = w.steps as Step[]
          const a = w.makeTerm(c.cols, c.rows, c.scrollback, c.unopened)
          await w.feed(a, steps.slice(0, k.at))
          const aSaid = w.said(a)
          const atCut = w.dumpXterm(a)
          // What xterm.js's own selection of every line gives (an opened terminal has a selection service).
          let selection: string | null = null
          if (!c.unopened) {
            a.selectLines(0, a.buffer.active.length - 1)
            selection = a.getSelection()
            a.clearSelection()
          }
          const b = w.makeTerm(a.cols, a.rows, c.scrollback, c.unopened)
          const bSaid = w.said(b)
          const t0 = performance.now()
          await w.feed(b, (k.state ?? []).map((s: string) => ({ w: s })))
          const feedMs = performance.now() - t0
          const stateSaid = bSaid.s
          bSaid.s = ''
          const bAtCut = w.dumpXterm(b)
          // A window that asked for fewer lines, of the size at the cut, fed the state written for it.
          let fewer: unknown = null
          if (k.fewer) {
            const f = w.makeTerm(a.cols, a.rows, k.fewer.lines, c.unopened)
            await w.feed(f, k.fewer.state.map((s: string) => ({ w: s })))
            fewer = w.dumpXterm(f)
            w.disposeTerm(f)
          }
          const shownCut = { a: w.shownXterm(a), b: w.shownXterm(b) }
          // Through the program's next full redraw, then the rest.
          const redraw = k.redraw ?? 0
          await w.feed(a, steps.slice(k.at, k.at + redraw))
          await w.feed(b, steps.slice(k.at, k.at + redraw))
          const shownRedraw = redraw ? { a: w.shownXterm(a), b: w.shownXterm(b) } : null
          await w.feed(a, steps.slice(k.at + redraw))
          await w.feed(b, steps.slice(k.at + redraw))
          const end = { a: w.dumpXterm(a), b: w.dumpXterm(b) }
          const shownEnd = { a: w.shownXterm(a), b: w.shownXterm(b) }
          const said = { state: stateSaid, a: aSaid.s, b: bSaid.s, focus: !!bAtCut.modes.focus }
          let control: unknown = null
          if (k.raw) {
            const r = w.makeTerm(c.cols, c.rows, c.scrollback, c.unopened)
            const sizes = steps.slice(0, k.at).filter((s) => s.r)
            const last = sizes[sizes.length - 1]
            if (last?.r) r.resize(last.r[0], last.r[1])
            await w.feed(r, [{ w: k.raw }])
            await w.feed(r, steps.slice(k.at))
            control = w.dumpXterm(r)
            w.disposeTerm(r)
          }
          w.disposeTerm(a)
          w.disposeTerm(b)
          return { atCut, bAtCut, end, feedMs, control, selection, shownCut, shownRedraw, shownEnd, said, fewer }
        },
        {
          c: { cols: c.cols, rows: c.rows, scrollback: c.scrollback, unopened: c.unopened },
          k: {
            at: k.at,
            state: k.state ?? [],
            redraw: k.redraw ?? 0,
            raw: k === c.cuts[c.cuts.length - 2] ? rawReplay(c.steps, k.at) : '',
            fewer: k.fewer?.judgeCut && !k.over?.length ? { lines: k.fewer.lines, state: k.fewer.state } : null,
          },
        },
      )
      if (r.control) controls.push({ case: c.name, cut: k.why, diff: firstDiff(r.end.a, r.control) })
      // Fewer lines asked: the late window holds the watching one's newest rows, the first a line's first row (but where no row
      // kept begins a line), and as many as asked but at most one wrapped line's rows less one.
      if (r.fewer && k.fewer) {
        const f = r.fewer as Dump
        judged.fewer++
        if (k.fewer.held < k.fewer.lines) judged.fewerShort++
        const atCut = r.atCut as Dump
        expect.soft(firstDiff(trimDump(atCut, atCut.normal.ybase - k.fewer.held), f), `${c.name}, ${k.why}: ${k.fewer.lines} lines asked, ${k.fewer.held} written, against xterm.js's newest rows`).toBe('')
        if (k.fewer.held > 0) expect.soft(f.normal.lines[0]!.startsWith('W'), `${c.name}, ${k.why}: the first row of ${k.fewer.lines} lines asked continues a row left out`).toBe(k.fewer.inside)
      }
      if (r.selection !== null && !k.over?.length) {
        judged.selection++
        expect.soft(k.selection, `${c.name}, ${k.why}: the model's rows against xterm.js's selection of them`).toBe(r.selection)
      }
      golden.cuts.push({ why: k.why, dump: r.atCut })
      golden.end = r.end.a
      results.push({
        case: c.name,
        cut: k.why,
        port: firstDiff(k.model, r.atCut),
        writer: firstDiff(r.atCut, r.bAtCut),
        promise: firstDiff(r.end.a, r.end.b),
        shown: firstDiff(r.shownCut.a, r.shownCut.b),
        shownRedraw: r.shownRedraw ? firstDiff(r.shownRedraw.a, r.shownRedraw.b) : null,
        shownEnd: firstDiff(r.shownEnd.a, r.shownEnd.b),
        judgeShown: k.judgeShown,
        judgeShownEnd: k.judgeShownEnd,
        inexact: k.inexact ?? [],
        stateBytes: k.bytes,
        writeMs: k.nanos / 1e6,
        feedMs: r.feedMs,
        judgeCut: k.judgeCut,
        judgeEnd: k.judgeEnd,
        over: k.over ?? [],
        said: r.said,
        stringCut: k.stringCut,
        endBut: k.endBut ?? [],
        endDiffs: k.stringCut ? allDiffs(r.end.a, r.end.b) : undefined,
      })
      if (k === c.cuts[c.cuts.length - 1]) {
        results.push({ case: c.name, cut: 'the whole stream, the model at the end', port: firstDiff(c.final, r.end.a), writer: '', promise: '', inexact: [], stateBytes: 0, writeMs: 0, feedMs: 0, judgeCut: false, judgeEnd: false, over: c.finalOver ?? [] })
      }
    }
    // The goldens keep the fixture small: the handler corpora but the characters at a frame's edge (16 KiB states, for the
    // frames), the widths at the edge, the first 300 generated cases.
    if (c.name.startsWith('generated ') ? Number(c.name.slice(10)) < 300 : !/^(prompt box|resize in the middle|a character at a frame's edge)/.test(c.name)) goldens.push(golden)
  }
  for (const r of results) {
    // A written state asks nothing: while a late window reads it, it sends nothing back to the program. But for one thing, counted
    // apart: a state with focus reports on (CSI ? 1004 h) makes xterm.js report its focus as it sets the mode, and no sequence sets
    // the mode without it (InputHandler's DECSET 1004).
    if (r.said) {
      judged.quiet++
      const focusReport = r.said.focus && r.said.state === '\x1b[O'
      if (focusReport) judged.focusReports++
      expect.soft(focusReport ? '' : r.said.state, `${r.case}, ${r.cut}: what a late window sent back while it read the written state`).toBe('')
    }
    // A cut inside a string the model let go of: a late window takes the rest of the string and does nothing with it. It says
    // nothing back (it is never made to answer what the watching window was not asked), and ends as the watching one but for what
    // the string did there (the stated limit).
    if (r.stringCut && r.said) {
      judged.stringCuts++
      expect.soft(r.said.b, `${r.case}, ${r.cut}: what a late window sent back after a cut inside a string`).toBe('')
      expect.soft(r.endDiffs!.filter((p) => !r.endBut!.includes(p)), `${r.case}, ${r.cut}: where a late window ends otherwise than a watching one, past what the string does`).toEqual([])
    }
    // Past a bound of its own (the budget, 32 code points a cell, ...) the model is not xterm.js by design: such cuts are
    // listed in the results with what bound they met, and not judged.
    if (r.over?.length) {
      judged.notJudged.push(`${r.case}, ${r.cut}: over ${r.over.join('; ')}`)
      continue
    }
    judged.port++
    expect.soft(r.port, `${r.case}, ${r.cut}: the model against xterm.js`).toBe('')
    if (r.cut === 'the whole stream, the model at the end') continue
    // The writer is judged where it says its state is exact at the cut, the promise where it says it stays so; what it
    // says it is not is listed in the results.
    if (r.judgeCut) {
      judged.writer++
      expect.soft(r.writer, `${r.case}, ${r.cut}: the written state against xterm.js at the cut`).toBe('')
    } else if (r.judgeShown) {
      // A list keeps rows out of view (only a later growth can show them): what shows is judged.
      judged.shown++
      expect.soft(r.shown, `${r.case}, ${r.cut}: what shows of the written state against xterm.js at the cut`).toBe('')
    } else judged.notJudged.push(`${r.case}, ${r.cut}: ${r.inexact.join('; ')}`)
    if (r.judgeShown && r.shownRedraw !== null && r.shownRedraw !== undefined) {
      judged.shownRedraw++
      expect.soft(r.shownRedraw, `${r.case}, ${r.cut}: what shows of a late window against a watching one after the program's next full redraw`).toBe('')
    }
    if (r.judgeEnd) {
      judged.promise++
      expect.soft(r.promise, `${r.case}, ${r.cut}: a late window against a watching one at the end`).toBe('')
      // And it answers what the watching one answers, no more (a cut inside a string is judged above: a late window answers
      // nothing of it, where a watching one may answer the whole).
      if (!r.stringCut) {
        judged.answers++
        expect.soft(r.said!.b, `${r.case}, ${r.cut}: what a late window sent back after the cut, against a watching one`).toBe(r.said!.a)
      }
    } else if (r.judgeShownEnd) {
      judged.shownEnd++
      expect.soft(r.shownEnd, `${r.case}, ${r.cut}: what shows of a late window against a watching one at the end`).toBe('')
    }
  }
  writeFileSync(testInfo.outputPath('results.json'), JSON.stringify({ judged, results, controls }, null, 2))
  // The everyday full-screen sequences reach the cuts judged on what shows, and their program's redraws.
  expect(judged.shown, 'cuts judged on what shows').toBeGreaterThan(0)
  expect(judged.shownRedraw, 'redraws judged on what shows').toBeGreaterThan(0)
  expect(judged.stringCuts, 'cuts inside a string judged').toBeGreaterThan(0)
  expect(judged.fewerShort, 'states with fewer lines cut to a line\'s first row').toBeGreaterThan(0)
  if (goldenOut) writeFileSync(goldenOut, JSON.stringify({ cases: goldens }))
  for (const c of controls) expect.soft(c.diff, `${c.case}, ${c.cut}: today's raw replay differs from a watching window (the control)`).not.toBe('')
})

/** Every place two dumps differ, as paths (a list compared whole). */
function allDiffs(a: unknown, b: unknown, path = '', out: string[] = []): string[] {
  if (typeof a !== 'object' || a === null || typeof b !== 'object' || b === null || Array.isArray(a) || Array.isArray(b)) {
    if (JSON.stringify(a) !== JSON.stringify(b)) out.push(path.slice(1))
    return out
  }
  for (const k of new Set([...Object.keys(a), ...Object.keys(b)])) allDiffs((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k], `${path}.${k}`, out)
  return out
}

/**
 * What a terminal the page used and then began again (its begin: CAN, then resize() and reset()) keeps that a fresh one does not:
 * what xterm.js's reset() keeps. The writer's preamble writes each of them, so that a written state brings such a terminal
 * to exactly a fresh one's; the raw replay and nothing at all leave them (pinned here).
 */
const keptByReset = ['icon', 'modes.blinkOption', 'modes.convertEol', 'modes.hidden', 'palette', 'title']

/** The raw replay leaves those and what they change: newline mode kept, every line feed of the replay returns the cursor. */
const rawLeaves = ['icon', 'modes.blinkOption', 'modes.convertEol', 'modes.hidden', 'normal.lines', 'normal.x', 'palette', 'title']

/** Uses that leave a terminal in every state the page's begin must undo: inside a sequence or a character, and with what reset() keeps. */
const uses: { name: string; cols: number; rows: number; w: string }[] = [
  { name: 'inside a CSI', cols: 30, rows: 6, w: 'used\x1b[31;4' },
  { name: 'inside an OSC', cols: 30, rows: 6, w: 'used\x1b]2;half a ti' },
  { name: 'inside a DCS', cols: 30, rows: 6, w: 'used\x1bP1$qm' },
  { name: 'inside a 2-byte character', cols: 30, rows: 6, w: 'used\xc3' },
  { name: 'inside a 3-byte character', cols: 30, rows: 6, w: 'used\xe6\x97' },
  { name: 'inside a 4-byte character', cols: 30, rows: 6, w: 'used\xf0\x9f\x9a' },
  {
    name: 'with a title, colours, a hidden cursor, the alternate screen, a region, character sets, a saved cursor, modes and a link',
    cols: 44,
    rows: 9,
    w:
      '\x1b]0;used title\x07\x1b]1;used icon\x07\x1b]4;1;rgb:12/34/56;200;#abcdef\x07\x1b]10;#010203\x07\x1b]11;#040506\x07\x1b]12;#070809\x07' +
      '\x1b[?25l\x1b[20h\x1b[?12h\x1b[?1049h\x1b[3;7r\x1b(0\x1b)A\x0e\x1b[5;5H\x1b7\x1b[4h\x1b[?6h\x1b[?1h\x1b[?2004h\x1b[?1003h\x1b[?1006h\x1b[5 q' +
      '\x1b]8;id=u;http://u.example.com\x07link\x1b]8;;\x07\x1b[1;31;4:3mpen',
  },
]

test("the page's begin brings a used terminal to a fresh one's state for a written state, and leaves only what reset keeps", async ({ page }, testInfo) => {
  test.setTimeout(600_000)
  await page.setContent('<!doctype html><meta charset="utf-8"><body></body>')
  await page.addScriptTag({ path: xtermJS })
  await page.evaluate(pageHelpers)
  // The page's own begin, its very source: the harness proves the order the page runs.
  await page.evaluate(
    ({ src, byte }) => {
      const w = window as unknown as Record<string, unknown>
      w.beginTerminal = new Function(`return (${src})`)()
      w.beginByte = byte
    },
    { src: beginTerminal.toString(), byte: BEGIN_BYTE },
  )
  const latin1 = (s: string) => btoa(s)
  const failures: string[] = []
  const left: Record<string, { raw: string[]; nothing: string[] }> = {}
  let judged = 0
  let ends = 0
  // The handler corpora, the widths at the edge and 100 generated cases (the two largest corpora are the first test's).
  const sample = cases.filter((c) => (c.name.startsWith('generated ') ? Number(c.name.slice(10)) < 100 : !/^(prompt box|resize in the middle)/.test(c.name)))
  for (const use of uses) {
    for (const c of sample) {
      testInfo.setTimeout(testInfo.timeout + CASE_MS)
      for (const k of c.cuts) {
        const r = await page.evaluate(
          async ({ c, k, use }) => {
            const w = window as unknown as Record<string, any> // eslint-disable-line @typescript-eslint/no-explicit-any
            const steps = c.steps as Step[]
            // The size the state is written at: the session's at the cut.
            const sizes = steps.slice(0, k.at).filter((s) => s.r)
            const last = sizes[sizes.length - 1]?.r
            const probe = w.makeTerm(c.cols, c.rows, c.scrollback, true)
            if (last) probe.resize(last[0], last[1])
            const cols = probe.cols as number
            const rows = probe.rows as number
            w.disposeTerm(probe)
            const state = k.state.map((s: string) => ({ w: s }))
            // (a) a state: a fresh terminal, and a used one begun again.
            const fresh = w.makeTerm(cols, rows, c.scrollback, c.unopened)
            await w.feed(fresh, state)
            const used = w.makeTerm(use.cols, use.rows, c.scrollback, c.unopened)
            await w.feed(used, [{ w: use.w }])
            await w.begin(used, cols, rows)
            await w.feed(used, state)
            const atCut = { fresh: w.dumpXterm(fresh), used: w.dumpXterm(used) }
            await w.feed(fresh, steps.slice(k.at))
            await w.feed(used, steps.slice(k.at))
            const atEnd = { fresh: w.dumpXterm(fresh), used: w.dumpXterm(used) }
            w.disposeTerm(fresh)
            w.disposeTerm(used)
            // (b) the raw bytes and (c) nothing, after the same begin.
            const raw = steps.slice(0, k.at).filter((s) => s.w)
            const paths: Record<string, unknown> = {}
            for (const [name, feed] of [['raw', raw], ['nothing', []]] as const) {
              const f = w.makeTerm(cols, rows, c.scrollback, c.unopened)
              await w.feed(f, feed)
              const u = w.makeTerm(use.cols, use.rows, c.scrollback, c.unopened)
              await w.feed(u, [{ w: use.w }])
              await w.begin(u, cols, rows)
              await w.feed(u, feed)
              paths[name] = { fresh: w.dumpXterm(f), used: w.dumpXterm(u) }
              w.disposeTerm(f)
              w.disposeTerm(u)
            }
            return { atCut, atEnd, paths }
          },
          { c: { cols: c.cols, rows: c.rows, scrollback: c.scrollback, unopened: c.unopened, steps: c.steps }, k: { at: k.at, state: k.state ?? [] }, use: { ...use, w: latin1(use.w) } },
        )
        const where = `${use.name}; ${c.name}, ${k.why}`
        // The cursor's blink option is the page's own (it sets it at every connect); a written state sets it only where the
        // program did.
        // Synchronized output ends by itself after a second (the renderer's own bound): when is not the state.
        const strict = (d: string[]) => d.filter((p) => p !== 'modes.blinkOption' && p !== 'modes.sync')
        // Both are late windows fed the same state: they are judged whole wherever the state is judged at all.
        if (k.judgeCut || k.judgeShown) {
          judged++
          const d = strict(allDiffs(r.atCut.fresh, r.atCut.used))
          if (d.length) failures.push(`${where}: at the cut: ${d.join(', ')}`)
          if (k.judgeEnd || k.judgeShownEnd) {
            ends++
            const e = strict(allDiffs(r.atEnd.fresh, r.atEnd.used))
            if (e.length) failures.push(`${where}: at the end: ${e.join(', ')}`)
          }
        }
        if (!c.unopened) {
          const p = r.paths as Record<string, { fresh: { parser: string }; used: { parser: string } }>
          // A raw replay that ends inside a string a C1 control opened keeps the parameters of the used terminal's last sequence:
          // reset() keeps them, and a C1 string start clears nothing (a written state begins with ESC, which clears them). The
          // string's end clears them; nothing else differs.
          const [fs, , fc] = p.raw!.fresh.parser.split('|')
          const [us, , uc] = p.raw!.used.parser.split('|')
          const staleParams = (d: string) => d === 'parser' && fs === us && fc === uc && ['7', '8'].includes(fs!)
          left[use.name] = {
            raw: [...new Set([...(left[use.name]?.raw ?? []), ...allDiffs(p.raw!.fresh, p.raw!.used).filter((d) => d !== 'modes.sync' && !staleParams(d))])].sort(),
            nothing: [...new Set([...(left[use.name]?.nothing ?? []), ...allDiffs(p.nothing!.fresh, p.nothing!.used)])].sort(),
          }
        }
      }
    }
  }
  writeFileSync(testInfo.outputPath('begin.json'), JSON.stringify({ judged, ends, failures, left }, null, 2))
  expect(failures, 'a used terminal begun again and fed a written state differs from a fresh one').toEqual([])
  expect(judged).toBeGreaterThan(0)
  expect(ends).toBeGreaterThan(0)
  // What the raw replay and nothing-follows paths leave, after the full use: exactly what reset() keeps.
  const full = uses[uses.length - 1]!.name
  expect(left[full]!.nothing, 'what begin leaves when nothing follows').toEqual(keptByReset)
  expect(left[full]!.raw, 'what begin leaves when the raw replay follows').toEqual(rawLeaves)
  for (const u of uses.slice(0, -1)) expect([...left[u.name]!.raw, ...left[u.name]!.nothing], `${u.name}: what begin leaves`).toEqual([])
})

/** The most the Go test that serves the window may take to build and reach its first step: a bound on a hang. */
const WINDOW_BUILD_MS = 20 * 60_000

/** Waits until cond holds or the child has exited, polling: false when it exited first. */
async function untilOrExit(cond: () => boolean, exited: () => boolean, ms: number): Promise<boolean> {
  const end = Date.now() + ms
  while (!cond()) {
    if (exited()) return cond()
    if (Date.now() > end) throw new Error(`not reached in ${ms} ms`)
    await new Promise((r) => setTimeout(r, 50))
  }
  return true
}

test("a late window's first two lines, as xterm.js selects them from the session's own replay, are output to the server's copied-output check", async ({ page }, testInfo) => {
  // The Go test (internal/api TestTheFirstLinesAWindowShowsAreOutput) makes the session, asks its replay of 1,000 lines and,
  // later, 500 more lines; it hands each step's bytes here and judges this terminal's selection of its first two lines by both
  // checks. Its build and its steps each bring their cap.
  testInfo.setTimeout(testInfo.timeout + WINDOW_BUILD_MS + 2 * CASE_MS)
  await page.setContent('<!doctype html><meta charset="utf-8"><body></body>')
  await page.addScriptTag({ path: xtermJS })
  await page.evaluate(pageHelpers)
  const wdir = mkdtempSync(join(tmpdir(), 'terminal-window-'))
  let out = ''
  let code: number | null = null
  const child = spawn('go', ['test', './internal/api/', '-run', '^TestTheFirstLinesAWindowShowsAreOutput$', '-count=1', '-v'], {
    cwd: root,
    env: { ...process.env, XTERM_WINDOW_DIR: wdir, GOFLAGS: '-buildvcs=false' },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  child.stdout.on('data', (d: Buffer) => (out += d.toString()))
  child.stderr.on('data', (d: Buffer) => (out += d.toString()))
  const ended = new Promise<void>((r) => child.on('exit', (c) => ((code = c ?? -1), r())))
  const exited = () => code !== null
  try {
    let made = false
    for (const [i, step] of ['replay', 'watched'].entries()) {
      const file = join(wdir, `${step}.json`)
      const there = await untilOrExit(() => existsSync(file), exited, i === 0 ? WINDOW_BUILD_MS : CASE_MS)
      expect(there, `the Go test ended before its ${step}:\n${out}`).toBe(true)
      const { parts, cols, rows, retention } = JSON.parse(readFileSync(file, 'utf8')) as { parts: string[]; cols: number; rows: number; retention: number }
      const selection = await page.evaluate(
        async ({ parts, cols, rows, retention, made }) => {
          const w = window as unknown as Record<string, any> // eslint-disable-line @typescript-eslint/no-explicit-any
          if (!made) w.win = w.makeTerm(cols, rows, retention)
          await w.feed(w.win, parts.map((p: string) => ({ w: p })))
          w.win.selectLines(0, 1)
          const s = w.win.getSelection() as string
          w.win.clearSelection()
          return s
        },
        { parts, cols, rows, retention, made },
      )
      made = true
      const answer = join(wdir, `${step}.selection`)
      writeFileSync(`${answer}.new`, selection)
      renameSync(`${answer}.new`, answer)
    }
    await untilOrExit(exited, () => false, CASE_MS)
    await ended
    expect(code, out).toBe(0)
    expect(out, 'the Go test ran').toContain('--- PASS: TestTheFirstLinesAWindowShowsAreOutput')
  } finally {
    if (!exited()) child.kill()
    rmSync(wdir, { recursive: true, force: true })
  }
})
