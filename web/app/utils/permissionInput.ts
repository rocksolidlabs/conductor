import { markHidden, markWhole, type MarkedPiece } from './hiddenMarks'
import type { TranscriptEntry } from './protocol'

// A chat's permission question (docs/plans/chat-or-terminal.md, designs 7 and 11): what the call is in plain words, the exact
// command or path in one line, the whole input once opened, and the digest the answer is bound by, computed here over the very
// bytes the page drew, so that an answer carries the digest of what was shown and of nothing else.

/** The question's plain words, by the entry's `plain` (the session's closed set from its tool). */
export function plainWords(plain: string | undefined): string {
  switch (plain) {
    case 'command':
      return 'Run a command?'
    case 'file':
      return 'Change a file?'
    case 'read':
      return 'Read a file?'
    case 'skill':
      return 'Run a skill?'
    case 'server':
      // A request a tool server passed on: never words read off the tool it claims.
      return "Allow a tool server's request?"
  }
  return 'Use a tool?'
}

/** The line beside Allow for this chat: how far a file change's answer for the rest of the chat reaches. */
export const SESSION_GRANT = 'Allows any later change to these files, in this chat only.'

/** The rows of a request a tool server passed on, in the order the card draws them: the claimed tool, the message, the arguments. */
export const SERVER_ROWS = ['tool', 'message', 'arguments'] as const

/** What an Allow of a skill grants, said once on its question. */
export const SKILL_GRANT = 'A skill can run the tools its own file allows without asking again.'


/** The plain words of a tool by its name, as the session computes `plain` (session.plainOf). */
export function plainOfTool(tool: string): 'command' | 'file' | 'read' | 'skill' | 'tool' {
  switch (tool.toLowerCase()) {
    case 'skill':
      return 'skill'
    case 'bash':
    case 'shell':
    case 'exec':
    case 'command':
    case 'commandexecution':
      return 'command'
    case 'edit':
    case 'write':
    case 'multiedit':
    case 'notebookedit':
    case 'filechange':
      return 'file'
    case 'read':
    case 'grep':
    case 'glob':
    case 'ls':
      return 'read'
  }
  return 'tool'
}

/** An input's nesting at most (the session's maxInputDepth): deeper is not an input the session took. */
const MAX_DEPTH = 256

/** A JSON value as the canonical form keeps it: a number by its literal, as written. */
export type JsonValue = null | boolean | { num: string } | string | JsonValue[] | { obj: Array<[string, JsonValue]> }

/**
 * text decoded as one JSON value, strictly as the session decodes a request's input (session.strictCanonical): a key twice in an
 * object, a lone surrogate escape, nesting past 256 or anything after the value is refused (null), and a number keeps its literal.
 */
export function parseStrict(text: string): JsonValue | undefined {
  let i = 0
  const ws = () => {
    while (i < text.length && (text[i] === ' ' || text[i] === '\t' || text[i] === '\n' || text[i] === '\r')) i++
  }
  const fail = (): never => {
    throw new Error('not clean')
  }
  const str = (): string => {
    if (text[i] !== '"') fail()
    i++
    let out = ''
    for (;;) {
      if (i >= text.length) fail()
      const c = text.charCodeAt(i)
      if (c === 0x22) {
        i++
        return out
      }
      if (c < 0x20) fail()
      if (c !== 0x5c) {
        out += text[i]
        i++
        continue
      }
      const e = text[i + 1]
      i += 2
      switch (e) {
        case '"':
          out += '"'
          break
        case '\\':
          out += '\\'
          break
        case '/':
          out += '/'
          break
        case 'b':
          out += '\b'
          break
        case 'f':
          out += '\f'
          break
        case 'n':
          out += '\n'
          break
        case 'r':
          out += '\r'
          break
        case 't':
          out += '\t'
          break
        case 'u': {
          const hex = (at: number) => {
            const h = text.slice(at, at + 4)
            if (!/^[0-9a-fA-F]{4}$/.test(h)) fail()
            return parseInt(h, 16)
          }
          const u = hex(i)
          i += 4
          if (u >= 0xdc00 && u <= 0xdfff) fail()
          if (u >= 0xd800 && u <= 0xdbff) {
            if (text[i] !== '\\' || text[i + 1] !== 'u') fail()
            const lo = hex(i + 2)
            if (lo < 0xdc00 || lo > 0xdfff) fail()
            i += 6
            out += String.fromCharCode(u, lo)
          } else out += String.fromCharCode(u)
          break
        }
        default:
          fail()
      }
    }
  }
  const value = (depth: number): JsonValue => {
    if (depth > MAX_DEPTH) fail()
    ws()
    const c = text[i]
    if (c === '{') {
      i++
      const obj: Array<[string, JsonValue]> = []
      const seen = new Set<string>()
      ws()
      if (text[i] === '}') {
        i++
        return { obj }
      }
      for (;;) {
        ws()
        const k = str()
        if (seen.has(k)) fail()
        seen.add(k)
        ws()
        if (text[i] !== ':') fail()
        i++
        obj.push([k, value(depth + 1)])
        ws()
        if (text[i] === ',') {
          i++
          continue
        }
        if (text[i] === '}') {
          i++
          return { obj }
        }
        fail()
      }
    }
    if (c === '[') {
      i++
      const arr: JsonValue[] = []
      ws()
      if (text[i] === ']') {
        i++
        return arr
      }
      for (;;) {
        arr.push(value(depth + 1))
        ws()
        if (text[i] === ',') {
          i++
          continue
        }
        if (text[i] === ']') {
          i++
          return arr
        }
        fail()
      }
    }
    if (c === '"') return str()
    for (const [lit, v] of [['true', true], ['false', false], ['null', null]] as const) {
      if (text.startsWith(lit, i)) {
        i += lit.length
        return v
      }
    }
    const m = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/.exec(text.slice(i, i + 400))
    if (!m || !m[0]) fail()
    i += m![0].length
    return { num: m![0] }
  }
  try {
    const v = value(0)
    ws()
    if (i !== text.length) return undefined
    return v
  } catch {
    return undefined
  }
}

const HEX = '0123456789abcdef'

/** s as Go's encoder writes a string with HTML escaping off: quotes, backslashes and controls escaped, U+2028 and U+2029 too. */
function quote(s: string): string {
  let out = '"'
  for (const ch of s) {
    const c = ch.codePointAt(0)!
    if (ch === '"') out += '\\"'
    else if (ch === '\\') out += '\\\\'
    else if (c === 0x08) out += '\\b'
    else if (c === 0x0c) out += '\\f'
    else if (c === 0x0a) out += '\\n'
    else if (c === 0x0d) out += '\\r'
    else if (c === 0x09) out += '\\t'
    else if (c < 0x20) out += `\\u00${HEX[c >> 4]}${HEX[c & 0xf]}`
    else if (c === 0x2028 || c === 0x2029) out += `\\u${c.toString(16)}`
    else out += ch
  }
  return out + '"'
}

/** a before b by code points, as Go sorts a map's keys (byte by byte of UTF-8). */
function byCodePoint(a: string, b: string): number {
  const x = Array.from(a)
  const y = Array.from(b)
  for (let k = 0; k < Math.min(x.length, y.length); k++) {
    const d = x[k]!.codePointAt(0)! - y[k]!.codePointAt(0)!
    if (d) return d
  }
  return x.length - y.length
}

/** v as canonical JSON: objects' keys sorted, no insignificant space, numbers as written (session.strictCanonical's form). */
export function canonical(v: JsonValue): string {
  if (v === null) return 'null'
  if (v === true) return 'true'
  if (v === false) return 'false'
  if (typeof v === 'string') return quote(v)
  if (Array.isArray(v)) return `[${v.map(canonical).join(',')}]`
  if ('num' in v) return v.num
  const kv = [...v.obj].sort((a, b) => byCodePoint(a[0], b[0]))
  return `{${kv.map(([k, x]) => `${quote(k)}:${canonical(x)}`).join(',')}}`
}

/** SHA-256 of bytes, lowercase hex. Computed here (a page on plain http has no crypto.subtle), synchronously. */
export function sha256Sync(bytes: Uint8Array): string {
  const K = new Uint32Array([
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5, 0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe,
    0x9bdc06a7, 0xc19bf174, 0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da, 0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7,
    0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967, 0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85, 0xa2bfe8a1, 0xa81a664b,
    0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070, 0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
  ])
  const h = new Uint32Array([0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19])
  const len = bytes.length
  const padded = new Uint8Array(((len + 9 + 63) >> 6) << 6)
  padded.set(bytes)
  padded[len] = 0x80
  const view = new DataView(padded.buffer)
  view.setUint32(padded.length - 8, Math.floor(len / 0x20000000))
  view.setUint32(padded.length - 4, (len << 3) >>> 0)
  const w = new Uint32Array(64)
  const rotr = (x: number, n: number) => (x >>> n) | (x << (32 - n))
  for (let off = 0; off < padded.length; off += 64) {
    for (let t = 0; t < 16; t++) w[t] = view.getUint32(off + t * 4)
    for (let t = 16; t < 64; t++) {
      const a = w[t - 15]!
      const b = w[t - 2]!
      const s0 = rotr(a, 7) ^ rotr(a, 18) ^ (a >>> 3)
      const s1 = rotr(b, 17) ^ rotr(b, 19) ^ (b >>> 10)
      w[t] = (w[t - 16]! + s0 + w[t - 7]! + s1) >>> 0
    }
    let [a, b, c, d, e, f, g, hh] = [h[0]!, h[1]!, h[2]!, h[3]!, h[4]!, h[5]!, h[6]!, h[7]!]
    for (let t = 0; t < 64; t++) {
      const S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25)
      const ch = (e & f) ^ (~e & g)
      const t1 = (hh + S1 + ch + K[t]! + w[t]!) >>> 0
      const S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22)
      const maj = (a & b) ^ (a & c) ^ (b & c)
      const t2 = (S0 + maj) >>> 0
      hh = g
      g = f
      f = e
      e = (d + t1) >>> 0
      d = c
      c = b
      b = a
      a = (t1 + t2) >>> 0
    }
    h[0] = (h[0]! + a) >>> 0
    h[1] = (h[1]! + b) >>> 0
    h[2] = (h[2]! + c) >>> 0
    h[3] = (h[3]! + d) >>> 0
    h[4] = (h[4]! + e) >>> 0
    h[5] = (h[5]! + f) >>> 0
    h[6] = (h[6]! + g) >>> 0
    h[7] = (h[7]! + hh) >>> 0
  }
  return Array.from(h, (x) => x.toString(16).padStart(8, '0')).join('')
}

/** The digest a request is bound by (design 7): SHA-256 over the tool's name, a newline and the input's canonical JSON. */
export function inputDigest(tool: string, canon: string): string {
  return sha256Sync(new TextEncoder().encode(`${tool}\n${canon}`))
}

/**
 * One row of the whole input as the question draws it: a field's name, its value as text (a string as it is, else its canonical JSON:
 * what the row is compared by), and its value as drawn (`value`): a string as it is, an object or an array member by member.
 */
export interface InputRow {
  key: string
  text: string
  value: ShownValue
}

/**
 * A value inside an input as the question draws it (docs/plans/chat-or-terminal.md, design 11): a string as text with its line breaks
 * (`text`), a number, true, false, null or an empty object or array as its JSON (`json`), an object as its members' rows (those drawn
 * on one line first, then its boxes, then its text of several lines, each in the order the input holds them), an array as its items
 * in order. A value past a bound is its canonical line (`line`): what the whole value was
 * drawn as before. Every member is drawn, with its whole value: none is left out, merged or summarized, and none moved but by its kind.
 */
export type ShownValue =
  | { kind: 'text' | 'json' | 'line'; text: string }
  | { kind: 'object'; members: Array<{ key: string; value: ShownValue }> }
  | { kind: 'array'; items: ShownValue[] }

/** The deepest an object or an array inside an input is drawn member by member: a row's value is at 1, its members at 2. */
export const MAX_SHOWN_DEPTH = 3
/** The most members (or items) one object (or array) is drawn with member by member. */
export const MAX_SHOWN_MEMBERS = 100
/**
 * The longest string inside an object or an array drawn as text, in UTF-8 bytes: the most of an input the page reads (MAX_PART_READ,
 * the bound a row's string has already), so that a nested string is drawn as a row's is.
 */
export const MAX_SHOWN_STRING = 256 * 1024

/** v, the value of a row (at 1) or a member of one (deeper), as the question draws it. */
export function shownValue(v: JsonValue, depth = 1): ShownValue {
  if (typeof v === 'string') {
    // A row's own string is drawn whole as it always was; a nested one past the bound as its line.
    if (depth > 1 && new TextEncoder().encode(v).length > MAX_SHOWN_STRING) return { kind: 'line', text: canonical(v) }
    return { kind: 'text', text: v }
  }
  if (v === null || typeof v === 'boolean' || (!Array.isArray(v) && 'num' in v)) return { kind: 'json', text: canonical(v) }
  const n = Array.isArray(v) ? v.length : v.obj.length
  if (n === 0) return { kind: 'json', text: canonical(v) }
  if (depth > MAX_SHOWN_DEPTH || n > MAX_SHOWN_MEMBERS) return { kind: 'line', text: canonical(v) }
  if (Array.isArray(v)) return { kind: 'array', items: v.map((x) => shownValue(x, depth + 1)) }
  const members = v.obj.map(([key, x]) => ({ key, value: shownValue(x, depth + 1) }))
  // In a box, what is short comes first: the members drawn on one line, then the boxes, then the text of several lines, each kind in
  // the input's order (a file's path and kind above its diff). Every name stays with its whole value; an array keeps its order.
  return { kind: 'object', members: [0, 1, 2].flatMap((k) => members.filter((m) => drawnKind(m.value) === k)) }
}

/** How a value is drawn in a box: on one line (0), as a box of its own (1), or as text of several lines (2). */
function drawnKind(v: ShownValue): 0 | 1 | 2 {
  if (v.kind === 'object' || v.kind === 'array') return 1
  return v.kind === 'text' && v.text.includes('\n') ? 2 : 0
}

/** A value as the question draws it, every string marked (markWhole): a name's hidden characters, a text's line ends and all. */
export type MarkedValue =
  | { kind: 'text' | 'json' | 'line'; pieces: MarkedPiece[] }
  | { kind: 'object'; members: Array<{ key: MarkedPiece[]; value: MarkedValue }> }
  | { kind: 'array'; items: MarkedValue[] }

/** v marked as drawn, and whether any string in it (a name too) holds a character a person cannot see. */
export function markValue(v: ShownValue): { value: MarkedValue; hidden: boolean } {
  if (v.kind === 'object') {
    let hidden = false
    const members = v.members.map((m) => {
      const k = markHidden(m.key)
      const x = markValue(m.value)
      hidden ||= k.hidden || x.hidden
      return { key: k.pieces, value: x.value }
    })
    return { value: { kind: 'object', members }, hidden }
  }
  if (v.kind === 'array') {
    let hidden = false
    const items = v.items.map((i) => {
      const x = markValue(i)
      hidden ||= x.hidden
      return x.value
    })
    return { value: { kind: 'array', items }, hidden }
  }
  const { pieces, hidden } = markWhole(v.text)
  return { value: { kind: v.kind, pieces }, hidden }
}

/**
 * An input as the question shows it: the one line (the command, the path, else the input's canonical JSON), the rows of the whole
 * input, whether it is short (drawn whole, open, as the question arrives: SHORT_INPUT_ROWS), and the digest of exactly that input.
 * `exact` is false when the bytes are not an input the session could have taken, or their digest is not the request's: then nothing
 * of it may be allowed.
 */
export interface ShownInput {
  line: string
  rows: InputRow[]
  /** The input is short: every field of it, and the folder a request names, fits in SHORT_INPUT_ROWS rows; drawn whole, with no line to open. */
  whole: boolean
  digest: string
  exact: boolean
}

/**
 * A short input, drawn whole and open as its question arrives: every field's name and value, and a named folder, in at most
 * SHORT_INPUT_ROWS rows, a row counted as SHORT_ROW_CHARS characters of a value (a line longer takes more than one), a field's name a
 * row of its own. A longer input is one line the person opens.
 */
export const SHORT_INPUT_ROWS = 8
export const SHORT_ROW_CHARS = 80

/** The rows a text takes as the question draws it, by SHORT_ROW_CHARS a row. */
function rowsOf(text: string): number {
  return text.split('\n').reduce((n, l) => n + Math.max(1, Math.ceil(Array.from(l).length / SHORT_ROW_CHARS)), 0)
}

const LINE_KEYS: Record<string, string[]> = {
  command: ['command', 'cmd'],
  file: ['file_path', 'notebook_path', 'path'],
  read: ['file_path', 'notebook_path', 'path', 'pattern'],
  skill: ['skill'],
}

/** The request's input as the question shows it, from its bytes (the entry's `input` part, whole) and its entry. */
export function shownInput(entry: Pick<TranscriptEntry, 'tool' | 'plain' | 'inputSha256'> & Partial<Pick<TranscriptEntry, 'cwd'>>, bytes: Uint8Array): ShownInput {
  let text = ''
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    return { line: '', rows: [], whole: false, digest: '', exact: false }
  }
  const v = parseStrict(text)
  if (v === undefined) return { line: text, rows: [{ key: '', text, value: { kind: 'line', text } }], whole: false, digest: '', exact: false }
  const canon = canonical(v)
  const digest = inputDigest(entry.tool ?? '', canon)
  const exact = digest === entry.inputSha256
  const fields = v !== null && typeof v === 'object' && !Array.isArray(v) && 'obj' in v ? v.obj : null
  const asText = (x: JsonValue) => (typeof x === 'string' ? x : canonical(x))
  const rows: InputRow[] = fields ? fields.map(([k, x]) => ({ key: k, text: asText(x), value: shownValue(x) })) : [{ key: '', text: canon, value: { kind: 'line', text: canon } }]
  let line = ''
  let lineKey: string | undefined
  for (const k of LINE_KEYS[entry.plain ?? ''] ?? []) {
    const f = fields?.find(([fk]) => fk === k)
    if (!f) continue
    if (typeof f[1] === 'string') line = f[1]
    else if (Array.isArray(f[1]) && f[1].every((a) => typeof a === 'string')) line = (f[1] as string[]).join(' ')
    else continue
    lineKey = k
    break
  }
  if (lineKey === undefined) line = canon
  // Short: every row of it, a folder the request names among them (unless its own `cwd` holds exactly it), within the bound.
  const cwdSaid = !!entry.cwd && !!fields?.some(([k, x]) => k === 'cwd' && x === entry.cwd)
  // Counted by each row's text (a nested value's canonical line), as before it was drawn member by member: no press more for it.
  const count = rows.reduce((n, r) => n + (r.key ? 1 : 0) + rowsOf(r.text), 0) + (entry.cwd && !cwdSaid ? 1 + rowsOf(entry.cwd) : 0)
  const whole = count <= SHORT_INPUT_ROWS
  return { line, rows, whole, digest, exact }
}

/** A deny's message as the wire bounds it (MAX_PERMISSION_MESSAGE): its UTF-8 bytes, whatever its script. */
export function messageBytes(s: string): number {
  return new TextEncoder().encode(s).length
}

/**
 * The one line a question draws from its entry alone, before (or without) its input is read: an answered question, a link's view.
 * The summary is the input's compact JSON as the session kept it, cut with its mark past its bound: the command or the path is read
 * out of it, in the same form as the line drawn from the input, and the cut kept; where none can be read, nothing (the plain words
 * alone), never the JSON itself.
 */
export function summaryLine(entry: Pick<TranscriptEntry, 'plain' | 'summary'>): string {
  let s = entry.summary ?? ''
  // The session's mark at a cut summary's end.
  const cut = s.endsWith('…')
  if (cut) s = s.slice(0, -1)
  for (const k of LINE_KEYS[entry.plain ?? ''] ?? []) {
    const m = new RegExp(`"${k}":"((?:[^"\\\\]|\\\\.)*)("|\\\\?$)`).exec(s)
    if (!m) continue
    // A value cut inside an escape (a \\u not whole) loses that escape's half: tried shorter, a character at a time, at most six.
    for (let drop = 0; drop <= 6 && drop <= m[1]!.length; drop++) {
      try {
        const text = JSON.parse(`"${m[1]!.slice(0, m[1]!.length - drop)}"`) as string
        return m[2] === '"' && drop === 0 ? text : `${text}…`
      } catch {
        /* shorter */
      }
    }
  }
  return ''
}
