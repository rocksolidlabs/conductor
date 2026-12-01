import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test } from '@playwright/test'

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
  portOnly?: boolean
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
  inexact: string[]
  stateBytes: number
  writeMs: number
  feedMs: number
  portOnly?: boolean
  over?: string[]
}

test('the model of a session terminal holds what xterm.js holds, and a window fed its written state then the rest holds what a window that watched holds', async ({ page }, testInfo) => {
  test.setTimeout(600_000)
  await page.setContent('<!doctype html><meta charset="utf-8"><body></body>')
  await page.addScriptTag({ path: xtermJS })
  await page.evaluate(pageHelpers)
  const results: Result[] = []
  const controls: { case: string; cut: string; diff: string }[] = []
  for (const c of cases) {
    // Each case raises the test's timeout by its own bound (AGENTS.md: a long walk's steps each bring their cap).
    testInfo.setTimeout(testInfo.timeout + CASE_MS)
    console.log(`case ${c.name}`)
    if (results.length % 500 < 5) writeFileSync(testInfo.outputPath('results.json'), JSON.stringify({ results, controls }, null, 2))
    if (c.portOnly && !c.cuts.some((k) => k.state?.length)) {
      // A generated case: one terminal fed step by step, dumped at each cut and at the end, against the model's dumps.
      const r = await page.evaluate(
        async ({ c, at }) => {
          const w = window as unknown as Record<string, any> // eslint-disable-line @typescript-eslint/no-explicit-any
          const a = w.makeTerm(c.cols, c.rows, c.scrollback, true)
          const dumps: unknown[] = []
          let done = 0
          for (const k of at) {
            await w.feed(a, c.steps.slice(done, k))
            done = k
            dumps.push(w.dumpXterm(a))
          }
          await w.feed(a, c.steps.slice(done))
          const end = w.dumpXterm(a)
          w.disposeTerm(a)
          return { dumps, end }
        },
        { c: { cols: c.cols, rows: c.rows, scrollback: c.scrollback, steps: c.steps }, at: c.cuts.map((k) => k.at) },
      )
      c.cuts.forEach((k, i) =>
        results.push({ case: c.name, cut: k.why, port: firstDiff(k.model, r.dumps[i]), writer: '', promise: '', inexact: [], stateBytes: 0, writeMs: 0, feedMs: 0, portOnly: true, over: k.over ?? [] }),
      )
      results.push({ case: c.name, cut: 'the whole stream, the model at the end', port: firstDiff(c.final, r.end), writer: '', promise: '', inexact: [], stateBytes: 0, writeMs: 0, feedMs: 0, portOnly: true, over: c.finalOver ?? [] })
      continue
    }
    await page.evaluate((steps) => ((window as unknown as Record<string, unknown>).steps = steps), c.steps)
    for (const k of c.cuts) {
      const r = await page.evaluate(
        async ({ c, k }) => {
          const w = window as unknown as Record<string, any> // eslint-disable-line @typescript-eslint/no-explicit-any
          const steps = w.steps as Step[]
          const a = w.makeTerm(c.cols, c.rows, c.scrollback)
          await w.feed(a, steps.slice(0, k.at))
          const atCut = w.dumpXterm(a)
          const b = w.makeTerm(a.cols, a.rows, c.scrollback)
          const t0 = performance.now()
          await w.feed(b, (k.state ?? []).map((s: string) => ({ w: s })))
          const feedMs = performance.now() - t0
          const bAtCut = w.dumpXterm(b)
          await w.feed(a, steps.slice(k.at))
          await w.feed(b, steps.slice(k.at))
          const end = { a: w.dumpXterm(a), b: w.dumpXterm(b) }
          let control: unknown = null
          if (k.raw) {
            const r = w.makeTerm(c.cols, c.rows, c.scrollback)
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
          return { atCut, bAtCut, end, feedMs, control }
        },
        { c: { cols: c.cols, rows: c.rows, scrollback: c.scrollback }, k: { at: k.at, state: k.state ?? [], raw: k === c.cuts[c.cuts.length - 2] ? rawReplay(c.steps, k.at) : '' } },
      )
      if (r.control) controls.push({ case: c.name, cut: k.why, diff: firstDiff(r.end.a, r.control) })
      results.push({
        case: c.name,
        cut: k.why,
        port: firstDiff(k.model, r.atCut),
        writer: firstDiff(r.atCut, r.bAtCut),
        promise: firstDiff(r.end.a, r.end.b),
        inexact: k.inexact ?? [],
        stateBytes: k.bytes,
        writeMs: k.nanos / 1e6,
        feedMs: r.feedMs,
        portOnly: c.portOnly,
        over: k.over ?? [],
      })
      if (k === c.cuts[c.cuts.length - 1]) {
        results.push({ case: c.name, cut: 'the whole stream, the model at the end', port: firstDiff(c.final, r.end.a), writer: '', promise: '', inexact: [], stateBytes: 0, writeMs: 0, feedMs: 0, over: c.finalOver ?? [] })
      }
    }
  }
  writeFileSync(testInfo.outputPath('results.json'), JSON.stringify({ results, controls }, null, 2))
  for (const c of controls) expect.soft(c.diff, `${c.case}, ${c.cut}: today's raw replay differs from a watching window (the control)`).not.toBe('')
  for (const r of results) {
    // Past a bound of its own (the budget, 32 code points a cell, ...) the model is not xterm.js by design: such cuts are
    // listed in the results with what bound they met, and not judged.
    if (r.over?.length) continue
    expect.soft(r.port, `${r.case}, ${r.cut}: the model against xterm.js`).toBe('')
    // The writer is judged where it says its state is exact; what it says it is not is listed in the results.
    if (!r.portOnly && r.inexact.length === 0) {
      expect.soft(r.writer, `${r.case}, ${r.cut}: the written state against xterm.js at the cut`).toBe('')
      expect.soft(r.promise, `${r.case}, ${r.cut}: a late window against a watching one at the end`).toBe('')
    }
  }
})
