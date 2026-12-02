import table from './shownAsTyped.json'

// The characters a person cannot see (docs/plans/chat-or-terminal.md, design 11): what the task file's quoting judges draws nothing
// (internal/quoted). Every character the table of the characters shown as typed (shownAsTyped.json) does not hold: a control, a format
// character such as a bidirectional one or a zero-width space, a line or paragraph separator, a private-use, a surrogate or an
// unassigned one, a default-ignorable one, a variation selector, or a no-break space (an engine's copy turns it into a space). The table is written from the Go toolchain's Unicode tables and
// read by the session too (internal/session shownAsTyped), never from this engine's own classes, so that a character one side knows
// and the other does not is a mark on both. The run page's origin line (runOrigin.ts) and a chat's permission question draw each as a
// mark of its own, never applied.

// The table is read at its first use, never as the module loads: this module is in the chunk every page starts with (the shell's
// Open a server among them, which uses none of it).
let shown: Uint32Array | undefined

/** The table's ranges, first and last of each in order: its string holds, for each, the gap after the last one's end and its length less one, in base 36. */
function ranges(): Uint32Array {
  if (shown) return shown
  const nums = table.ranges.split(',').map((n) => parseInt(n, 36))
  const out = new Uint32Array(nums.length)
  let next = 0
  for (let i = 0; i < nums.length; i += 2) {
    out[i] = next + nums[i]!
    out[i + 1] = out[i]! + nums[i + 1]!
    next = out[i + 1]! + 1
  }
  return (shown = out)
}

/** Whether the code point is one the table holds as shown as typed. */
function shownAsTyped(code: number): boolean {
  if (code >= 0x20 && code <= 0x7e) return true
  const r = ranges()
  let lo = 0
  let hi = r.length / 2 - 1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (code < r[2 * mid]!) hi = mid - 1
    else if (code > r[2 * mid + 1]!) lo = mid + 1
    else return true
  }
  return false
}

/** s with every character a person cannot see replaced by `by` (a line feed too). */
export function replaceHidden(s: string, by: string): string {
  let out = ''
  for (const c of s) out += shownAsTyped(c.codePointAt(0)!) ? c : by
  return out
}

/** A piece of text as a question draws it: words as typed, a hidden character's mark, or a line break (a line feed). */
export type MarkedPiece = { text: string } | { mark: string; code: number } | { br: true } | { eol: true } | { spaces: number }

/** Whether the character c (one code point) is one a person cannot see. A line feed is one: a question draws it as a line break. */
export function isHidden(c: string): boolean {
  return [...c].length !== 1 || !shownAsTyped(c.codePointAt(0)!)
}

/** The mark a hidden character is drawn as: a carriage return as `\r`, a tab as `\t`, any other as its `\u` escape. */
export function hiddenMark(code: number): string {
  if (code === 0x0d) return '\\r'
  if (code === 0x09) return '\\t'
  const hex = code.toString(16).toUpperCase()
  return code > 0xffff ? `\\u{${hex}}` : `\\u${hex.padStart(4, '0')}`
}

/**
 * s as a question draws it: every character a person cannot see a mark of its own (hiddenMark), so none reorders, hides or joins the
 * words around it; a line feed a line break, and nothing else. `hidden` says whether any was marked (a line feed is not counted).
 */
export function markHidden(s: string): { pieces: MarkedPiece[]; hidden: boolean } {
  const pieces: MarkedPiece[] = []
  let text = ''
  let hidden = false
  const flush = () => {
    if (text) pieces.push({ text })
    text = ''
  }
  for (const c of s) {
    if (c === '\n') {
      flush()
      pieces.push({ br: true })
    } else if (isHidden(c)) {
      flush()
      const code = c.codePointAt(0)!
      pieces.push({ mark: hiddenMark(code), code })
      hidden = true
    } else text += c
  }
  flush()
  return { pieces, hidden }
}

/** Whether s holds a character a person cannot see, its line feeds aside. */
export function holdsHidden(s: string): boolean {
  for (const c of s) if (c !== '\n' && isHidden(c)) return true
  return false
}

/**
 * s as the opened input of a question draws it (markHidden's pieces), where nothing of a line may go unseen: each line's end is a
 * mark of its own before its break (`eol`), and a run of spaces at a line's end is drawn as one mark a space (`spaces`), so neither
 * empty lines nor trailing spaces push the input's end out of sight unmarked. A line feed stays a line break, never a hidden mark.
 */
export function markWhole(s: string): { pieces: MarkedPiece[]; hidden: boolean } {
  const { pieces, hidden } = markHidden(s)
  const out: MarkedPiece[] = []
  /** Takes the trailing spaces off the text before a line's end. */
  const trail = () => {
    const last = out[out.length - 1]
    if (!last || !('text' in last)) return
    const m = / +$/.exec(last.text)
    if (!m) return
    last.text = last.text.slice(0, -m[0].length)
    if (!last.text) out.pop()
    out.push({ spaces: m[0].length })
  }
  for (const p of pieces) {
    if ('br' in p) {
      trail()
      out.push({ eol: true }, p)
    } else out.push({ ...p })
  }
  trail()
  return { pieces: out, hidden }
}
