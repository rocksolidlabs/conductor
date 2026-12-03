import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { cardText, copied, copiedLines, SERVER_HEAD } from './permissionCard'
import { canonical, MAX_SHOWN_DEPTH, MAX_SHOWN_MEMBERS, plainOfTool, shownInput, type JsonValue } from './permissionInput'

// What a copy of a permission's card yields of the session's text (utils/permissionCard.ts), and the fixture the proof reads: generated
// inputs (a fixed seed) with the lines copiedLines yields for each, written to internal/api/testdata/card-lines.json with
// CONDUCTOR_WRITE_FIXTURES=1 and checked current on every run, which internal/api's TestEveryLineACardCopiesIsKept reads to show each
// line, at least as long as the copied-output index's shortest whole line (16 bytes), is among what the session keeps for its entry.
// It shows nothing of runs of shorter lines. Made-up words only.

const enc = (s: string) => new TextEncoder().encode(s)
const card = readFileSync(new URL('../components/PermissionQuestion.vue', import.meta.url), 'utf8')
const value = readFileSync(new URL('../components/PermissionValue.vue', import.meta.url), 'utf8')

describe('what a copy of a card yields', () => {
  it('copiesAsDrawn: marks as their text, a line end mark as nothing, trailing spaces a "·" each, a break a line or "⏎ " in one line; the page\'s own words left out', () => {
    const input = JSON.stringify({ server: 'notes', message: 'Shelf\tlabel  \nnext', tool: 'search', arguments: { tags: ['amber', 'birch'], n: 3, none: {} } })
    const entry = { tool: 'search', plain: 'server', summary: '', permissionKind: 'server' as const, server: 'notes' }
    const text = cardText(entry, shownInput({ ...entry, inputSha256: '' }, enc(input)))
    expect(copiedLines(text, { server: true, tool: false, line: false, whole: true })).toEqual([
      'Tool server notes asks',
      'tool',
      'search',
      'message',
      'Shelf\\tlabel··',
      'next',
      'arguments',
      'n',
      '3',
      'none',
      '{}',
      'tags',
      'amber',
      'birch',
    ])
    expect(copied(text.rows[1]!.value.pieces, false)).toBe('Shelf\\tlabel··⏎ next')
  })

  it('drawsWhatItCopies: the card draws its tool, line, server\'s name, folder and rows from cardText\'s pieces, an item\'s place and the folder\'s name as its own words', () => {
    expect(card).toContain('const card = computed(() => cardText(props.entry, input.value))')
    expect(card).toContain('{{ SERVER_HEAD.before }}<code class="break-all [overflow-wrap:anywhere] font-mono font-medium"><MarkedText :pieces="serverName.pieces" /></code>{{ SERVER_HEAD.after }}</h3>')
    expect(card).toContain('<code v-if="!serverKind" class="min-w-0 break-all [overflow-wrap:anywhere] font-mono text-xs text-muted" data-permission-tool><MarkedText :pieces="tool.pieces" /></code>')
    expect(card).toContain('<MarkedText :pieces="line.pieces" :breaks="false" />')
    expect(card).toContain('<dd class="break-all whitespace-break-spaces [overflow-wrap:anywhere]"><MarkedText :pieces="cwd.pieces" /></dd>')
    expect(card).toContain('<MarkedText :pieces="r.key.pieces" />')
    expect(card).toContain('<PermissionValue :value="r.tree" />')
    expect(card).toContain('<MarkedText :pieces="r.value.pieces" />')
    // Every MarkedText of the card draws one of those pieces, and nothing else draws the session's text.
    expect(card.match(/<MarkedText [^>]*\/>/g)).toEqual([
      '<MarkedText :pieces="serverName.pieces" />',
      '<MarkedText :pieces="tool.pieces" />',
      '<MarkedText :pieces="line.pieces" :breaks="false" />',
      '<MarkedText :pieces="cwd.pieces" />',
      '<MarkedText :pieces="r.key.pieces" />',
      '<MarkedText :pieces="r.value.pieces" />',
    ])
    expect(value.match(/<MarkedText [^>]*\/>/g)).toEqual(['<MarkedText :pieces="m.key" />', '<MarkedText :pieces="value.pieces" />', '<MarkedText :pieces="value.pieces" />'])
    expect(value).toContain('data-permission-place>{{ i + 1 }} of {{ value.items.length }}</span>')
    expect(SERVER_HEAD).toEqual({ before: 'Tool server ', after: ' asks' })
  })
})

// ---------------------------------------------------------------------------------------------------------------------------------
// The generated inputs.

/** A fixed sequence of numbers in [0, 1) (mulberry32). */
function random(seed: number) {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

const WORDS = ['Shelf', 'label', 'amber', 'birch', 'Crate', 'olive', 'maple', 'Ledger', 'tag', 'cobalt', 'dahlia', 'Ada', 'studio', 'shop-api', 'notes', 'refund', 'within', 'days', '4417', '9921', '3306']
/** Every class of character the card draws: as typed, marked, a line's break, a trailing space; and spaces the summary folds. */
const CLASSES = [
  '\t', '\r', '\n', '  ', '\u0001', '\u0007', '\u001b', '\u001b[31m', '\u001b]0;t', '\u001bP', '\u007f', '\u0085', '\u00a0', '\u00ad', '\u200b', '\u202e', '\u2028',
  '\ufe0f', 'e\u0301', '\u4e00\u4e8c', String.fromCodePoint(0x1d400), String.fromCodePoint(0x1f600), '\ue000', '\u0378', '\u1c89', String.fromCodePoint(0xe0001),
  '\u3000', '\ufeff', '\ufffd', '"', '\\', '/', '<&>', '\u2029',
]

interface Case {
  name: string
  kind: 'call' | 'server'
  taken: boolean
  tool: string
  cwd: string
  server: string
  message: string
  input: string
  plain: string
  summary: string
  lines: string[]
}

/** The session's summary of an input (session.requestSummary): controls dropped, Go's spaces folded, cut at 1 KiB with its mark. */
function goSummary(input: string): string {
  // eslint-disable-next-line no-control-regex
  const words = input.replace(/[\u0000-\u001f\u007f]/g, '').split(/[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+/u).filter(Boolean).join(' ')
  const b = enc(words)
  if (b.length <= 1024) return words
  let n = 1024 - enc('…').length
  while (n > 0 && (b[n]! & 0xc0) === 0x80) n--
  return new TextDecoder().decode(b.slice(0, n)) + '…'
}

function generate(): Case[] {
  const rnd = random(1175)
  const pick = <T>(xs: readonly T[]) => xs[Math.floor(rnd() * xs.length)]!
  const text = (words = 1 + Math.floor(rnd() * 6), marks = rnd() < 0.6): string => {
    let s = ''
    for (let i = 0; i < words; i++) {
      if (i) s += rnd() < 0.15 && marks ? pick(CLASSES) : ' '
      s += pick(WORDS)
      if (marks && rnd() < 0.25) s += pick(CLASSES)
    }
    if (marks && rnd() < 0.2) s = pick(['\n', '  ', '\t', ' ']) + s
    if (marks && rnd() < 0.2) s += pick(['\n', '  ', '\t', ' ', '\n\n'])
    return s
  }
  const NUMBERS = ['0', '-1', '7', '1234567890123456', '2234567890123456', '-2.50e+3', '1E-7', '12345678901234567890', '3.14159265358979323846']
  const leaf = (): JsonValue => {
    const r = rnd()
    if (r < 0.55) return text()
    if (r < 0.75) return { num: pick(NUMBERS) }
    if (r < 0.85) return pick([true, false, null])
    return rnd() < 0.5 ? { obj: [] } : []
  }
  const tree = (depth: number): JsonValue => {
    if (depth > 6 || rnd() < 0.45) return leaf()
    const n = 1 + Math.floor(rnd() * 4)
    if (rnd() < 0.5) return Array.from({ length: n }, () => tree(depth + 1))
    const obj: Array<[string, JsonValue]> = []
    for (let i = 0; i < n; i++) {
      const k = rnd() < 0.8 ? pick(WORDS).toLowerCase() + i : text(1, true) + i
      obj.push([k, tree(depth + 1)])
    }
    return { obj }
  }
  /** n members (or items) at the given depth below a row: to each bound, and past it. */
  const wide = (n: number, asArray: boolean): JsonValue =>
    asArray ? Array.from({ length: n }, (_, i) => `${pick(WORDS)} item ${i}\t${pick(WORDS)}`) : { obj: Array.from({ length: n }, (_, i): [string, JsonValue] => [`member${i}`, `${pick(WORDS)} value ${i} `]) }
  const deep = (levels: number, inner: JsonValue): JsonValue => (levels === 0 ? inner : { obj: [[`level${levels}`, deep(levels - 1, inner)]] })

  const cases: Case[] = []
  const add = (name: string, kind: 'call' | 'server', taken: boolean, tool: string, v: JsonValue, cwd = '', server = '', message = '') => {
    const input = canonical(v)
    const plain = kind === 'server' ? 'server' : plainOfTool(tool)
    cases.push({ name, kind, taken, tool, cwd, server, message, input, plain, summary: goSummary(input), lines: [] })
  }
  const CWDS = ['', '/home/ada/code/shop-api', '/home/ada/code/shop-api  ', '/home/ada/code/shop\u200bapi', '~/code/shop-api/\u00a0notes']
  // Calls of every kind of line, taken and refused.
  for (let i = 0; i < 260; i++) {
    const taken = rnd() < 0.75
    const cwd = pick(CWDS)
    switch (i % 7) {
      case 0:
        add(`command ${i}`, 'call', taken, 'Bash', { obj: [['command', text(2 + Math.floor(rnd() * 10))], ['description', text(3, false)]] }, cwd)
        break
      case 1:
        add(`command words ${i}`, 'call', taken, 'commandExecution', { obj: [['command', Array.from({ length: 1 + Math.floor(rnd() * 5) }, () => text(1))], ['cwd', cwd || '/home/ada/code/shop-api']] }, cwd)
        break
      case 2:
        add(`edit ${i}`, 'call', taken, 'Edit', { obj: [['file_path', `/home/ada/code/shop-api/${text(1, rnd() < 0.3)}.md`], ['old_string', text(8)], ['new_string', text(8)]] }, cwd)
        break
      case 3:
        add(`file change ${i}`, 'call', taken, 'fileChange', { obj: [['changes', Array.from({ length: 1 + Math.floor(rnd() * 3) }, () => ({ obj: [['path', `/home/ada/code/shop-api/${pick(WORDS)}.md`], ['kind', { obj: [['type', pick(['add', 'update', 'delete'])]] }], ['diff', `@@ -1,2 +1,3 @@\n ${text(4)}\n+${text(5)}\n-${text(5)}\n`]] }))]] }, cwd)
        break
      case 4:
        add(`read ${i}`, 'call', taken, 'Read', { obj: [['file_path', `/home/ada/code/shop-api/${text(2)}`]] }, cwd)
        break
      case 5:
        add(`skill ${i}`, 'call', taken, 'Skill', { obj: [['skill', text(1)], ['args', text(4)]] }, cwd)
        break
      default:
        add(`tool ${i}`, 'call', taken, 'mcp__notes__add', tree(0), cwd)
    }
  }
  // A tool server's requests, taken and refused: its name and tool without controls, its message any.
  for (let i = 0; i < 80; i++) {
    const server = pick(['notes', 'shelf-index', 'ledger tags', 'notes\u200b', 'caf\u00e9'])
    const tool = pick(['search', 'add_note', 'tag.amber', 'look up'])
    const message = text(1 + Math.floor(rnd() * 12))
    const obj: Array<[string, JsonValue]> = [['message', message], ['server', server], ['tool', tool]]
    if (rnd() < 0.8) obj.unshift(['arguments', rnd() < 0.5 ? { obj: [['query', text(3)], ['limit', { num: pick(NUMBERS) }]] } : (tree(1) as JsonValue)])
    const args = obj[0]![0] === 'arguments' && (typeof obj[0]![1] !== 'object' || obj[0]![1] === null || Array.isArray(obj[0]![1]) || !('obj' in obj[0]![1])) ? obj.slice(1) : obj
    add(`server ${i}`, 'server', rnd() < 0.7, tool, { obj: args }, '', server, message)
  }
  // The bounds, each at and past it, at a row and below one.
  for (const n of [MAX_SHOWN_MEMBERS, MAX_SHOWN_MEMBERS + 1]) {
    for (const asArray of [false, true]) {
      add(`${n} ${asArray ? 'items' : 'members'} at a row`, 'call', true, 'mcp__notes__add', { obj: [['wide', wide(n, asArray)]] })
      add(`${n} ${asArray ? 'items' : 'members'} below a row`, 'call', true, 'mcp__notes__add', { obj: [['box', { obj: [['wide', wide(n, asArray)]] }]] })
    }
  }
  for (let d = MAX_SHOWN_DEPTH - 1; d <= MAX_SHOWN_DEPTH + 3; d++) {
    add(`depth ${d}`, 'call', true, 'mcp__notes__add', { obj: [['deep', deep(d, { obj: [['note', 'Crate\tbirch 9921  '], ['n', { num: '1234567890123456' }], ['none', []]] })]] })
  }
  // Values that grow when drawn: the review's (60,000 of "x" and a tab) before two short lines, and one longer than a part as drawn.
  add('grows when drawn', 'server', true, 'search', { obj: [['arguments', { obj: [['a', 'x\t'.repeat(60000)], ['z', 'Shelf label amber 4417\nShelf label birch 9921']] }], ['message', 'Add these?'], ['server', 'notes'], ['tool', 'search']] }, '', 'notes', 'Add these?')
  add('longer than a part as drawn', 'call', true, 'mcp__notes__add', { obj: [['a', '\u007f'.repeat(48000)], ['z', 'Crate olive 7730\nCrate maple 2210']] })
  // The literals, the empty values and a whole input that is not an object.
  add('literals', 'call', true, 'mcp__notes__add', { obj: [['values', [{ num: '1234567890123456' }, { num: '2234567890123456' }, true, false, null, { obj: [] }, []]]] })
  add('a string as the input', 'call', true, 'mcp__notes__add', 'Crate amber 4417\tshelf')
  add('an array as the input', 'call', true, 'mcp__notes__add', ['Crate amber 4417', { num: '1234567890123456' }])
  add('names with marks', 'call', true, 'mcp__notes__add', { obj: [['na\u200bme\tone', 'Crate amber 4417'], ['  spaced name ', { obj: [['in\u202ener', 'Crate birch 9921']] }]] })
  // A summary cut inside its line: a long field before the command.
  for (const pad of [990, 1000, 1005, 1010]) {
    add(`summary cut ${pad}`, 'call', true, 'Bash', { obj: [['a', 'x'.repeat(pad)], ['command', 'Shelf label amber 4417 \u0001 birch \\u0041 9921 tail of it']] })
  }
  for (const c of cases) c.lines = linesOf(c)
  return cases
}

/** The lines a copy of the case's card yields: before its input is read (an answered card, a link's view) and, taken, once drawn. */
function linesOf(c: Case): string[] {
  const serverKind = c.kind === 'server'
  const entry = {
    tool: c.tool,
    plain: c.plain,
    summary: c.summary,
    cwd: c.cwd || undefined,
    server: c.server || undefined,
    permissionKind: serverKind ? ('server' as const) : undefined,
  }
  const closed = cardText(entry, null)
  const lines = copiedLines(closed, { server: serverKind, tool: !serverKind, line: closed.line.pieces.length > 0, whole: false })
  if (c.taken) {
    const input = shownInput({ ...entry, inputSha256: '' }, enc(c.input))
    const open = cardText(entry, input)
    const short = input.whole || serverKind
    lines.push(...copiedLines(open, { server: serverKind, tool: !serverKind, line: !short && open.line.pieces.length > 0, whole: true }))
  }
  return [...new Set(lines)]
}

/** A long text in the fixture: its runs of one short unit repeated 64 times or more as [unit, count], the rest as it is. */
type Packed = string | Array<string | [string, number]>

function pack(s: string): Packed {
  if (s.length < 4096) return s
  const out: Array<string | [string, number]> = []
  let plain = ''
  let i = 0
  while (i < s.length) {
    let best: [string, number] | null = null
    for (let n = 1; n <= 8 && !best; n++) {
      const unit = s.slice(i, i + n)
      let k = 1
      while (s.startsWith(unit, i + k * n)) k++
      if (k >= 64) best = [unit, k]
    }
    if (best) {
      if (plain) out.push(plain)
      plain = ''
      out.push(best)
      i += best[0].length * best[1]
    } else plain += s[i++]
  }
  if (plain) out.push(plain)
  return out.length === 1 && typeof out[0] === 'string' ? out[0] : out
}

function unpack(p: Packed): string {
  return typeof p === 'string' ? p : p.map((x) => (typeof x === 'string' ? x : x[0].repeat(x[1]))).join('')
}

// Every code unit past the printable ASCII ones, as a JSON text holds it
// inside its strings. Made from numbers, so that this file holds none.
const pastAscii = new RegExp('[' + String.fromCharCode(0x7f) + '-' + String.fromCharCode(0xffff) + ']', 'g')

/** A JSON text in ASCII alone: every other code unit as its escape, so that the fixture holds no character a reader cannot see as itself. */
function ascii(json: string): string {
  return json.replace(pastAscii, (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'))
}

describe('the proof that every line a card copies is kept', () => {
  it('packsLongTextWhole: a packed text is the text', () => {
    for (const s of ['short', 'x\t'.repeat(60000) + 'tail', 'head' + '\u007f'.repeat(48000), 'ab'.repeat(100) + 'c'.repeat(5000) + 'abc'.repeat(70)]) expect(unpack(pack(s))).toBe(s)
  })

  it('writesTheCardLinesFixture: the generated inputs and the lines a copy of each card yields are the committed fixture, a long text\'s runs packed', () => {
    const cases = generate()
    expect(cases.length).toBeGreaterThan(350)
    const packed = cases.map((c) => ({ ...c, input: pack(c.input), lines: c.lines.map(pack) }))
    // One case a line, in ASCII.
    const text = `{"seed":1175,"cases":[\n${packed.map((c) => ascii(JSON.stringify(c))).join(',\n')}\n]}\n`
    expect(pastAscii.test(text), 'the fixture holds a character past ASCII as itself').toBe(false)
    const path = fileURLToPath(new URL('../../../internal/api/testdata/card-lines.json', import.meta.url))
    if (process.env.CONDUCTOR_WRITE_FIXTURES === '1') writeFileSync(path, text)
    const committed = existsSync(path) ? readFileSync(path, 'utf8') : ''
    expect(committed === text, 'internal/api/testdata/card-lines.json is not what the card copies: write it again with CONDUCTOR_WRITE_FIXTURES=1').toBe(true)
  })
})
