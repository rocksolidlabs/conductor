import MarkdownIt from 'markdown-it'
import type { InjectionKey } from 'vue'
import { chatBlocks, promptParts, promptSigner, CONDUCTOR_SIGNATURE, MAX_ENTRY_TEXT, type ChatBlock, type ChatTurn } from './transcript'
import type { TranscriptEntry } from './protocol'

// What a chat draws of the code in the agent's words and of a turn's reply (docs/plans/chat-or-terminal.md, design 11): each fenced
// block's head (`python · 6 lines`) and the code its Copy writes, the reply's Copy, the message Ask again sends, and the Session
// panel's code rows and message count. Pure: the agent's words are parsed by markdown-it as renderMarkdown parses them, and nothing
// here makes markup.

/** A language name the head shows and the highlighter is asked for; any other info string gives none. */
export const CODE_LANG = /^[A-Za-z0-9+#.-]{1,24}$/
/** A block past either is drawn plain: the highlighter is never asked for it. */
export const HIGHLIGHT_MAX_LINES = 400
export const HIGHLIGHT_MAX_BYTES = 64 * 1024
/** The colours a block is drawn in, by the page's theme: each one's comments at least 4.5:1 on the block's ground (the page's own). */
export const CODE_THEMES = { dark: 'github-dark-default', light: 'github-light' } as const

/** One fenced block of an agent's words, in the order the words give them. */
export interface ChatFence {
  /** The info string's first word when it is a language name (CODE_LANG), else ''. */
  lang: string
  /** The block's code as the agent wrote it: the fence's content, without the line break that ends its last line. */
  code: string
  lines: number
  /**
   * What the block's Copy writes: its code, as drawn, where its lines stand in the words as written but for white space at their start
   * (a fence at the top level, in a list item, indented); null where they differ in anything else (a fence in a quote, its marks), and
   * the block offers no Copy.
   */
  copy: string | null
}

const enc = new TextEncoder()

/** How many lines a block's code holds: one for a line with no break, none for no code at all. */
export function codeLines(code: string): number {
  return code === '' ? 0 : code.split('\n').length
}

/** A block's head: `python · 6 lines`, `1 line`, or the count alone where the fence names no language. */
export function codeHead(f: Pick<ChatFence, 'lang' | 'lines'>): string {
  const count = f.lines === 1 ? '1 line' : `${f.lines} lines`
  return f.lang ? `${f.lang} · ${count}` : count
}

/** Whether a block is coloured: it names a language and is within the bounds. */
export function highlightable(f: Pick<ChatFence, 'lang' | 'code' | 'lines'>): boolean {
  return !!f.lang && f.lines <= HIGHLIGHT_MAX_LINES && enc.encode(f.code).length <= HIGHLIGHT_MAX_BYTES
}

/**
 * The fenced blocks of an agent's words, at any depth (a list's, a quote's), in document order: the order renderMarkdown draws
 * them in (each a `pre.md-code`, a `mermaid` one a `pre.md-mermaid`). An indented block is no fence and is not one of them.
 */
export function chatFences(src: string): ChatFence[] {
  const tokens = new MarkdownIt({ html: false, linkify: false, typographer: false }).parse(src, {})
  const out: ChatFence[] = []
  let words: string[] | null = null
  for (const t of tokens) {
    if (t.type !== 'fence') continue
    const word = (t.info || '').trim().split(/\s+/)[0] ?? ''
    const code = t.content.endsWith('\n') ? t.content.slice(0, -1) : t.content
    const lines = codeLines(code)
    words ??= src.split('\n')
    out.push({ lang: CODE_LANG.test(word) ? word : '', code, lines, copy: asWritten(words, t.map, code, lines) })
  }
  return out
}

/** A line without the spaces and tabs at its start. */
const START = /^[ \t]+/

/**
 * A fence's code where its lines stand in the words as written but for white space at their start: each line of the code, its own
 * white space at its start removed, is the words' line after the fence's opening line, in order, with its white space at its start
 * removed, a run of whole lines; null where any line differs in anything else.
 */
function asWritten(words: readonly string[], map: [number, number] | null, code: string, lines: number): string | null {
  if (!map) return null
  const from = map[0] + 1
  if (from + lines > words.length) return null
  const drawn = lines ? code.split('\n') : []
  for (let i = 0; i < lines; i++) if (drawn[i]!.replace(START, '') !== words[from + i]!.replace(START, '')) return null
  return code
}

/** A block's first line with any characters other than spaces, trimmed: what the Session panel's row names it by. */
export function codeFirstLine(code: string): string {
  for (const line of code.split('\n')) if (line.trim()) return line.trim()
  return ''
}

/** What Copy reply writes: the turn's words, each text block's own source in order, a blank line between. */
export function replyText(t: Pick<ChatTurn, 'items'>): string {
  return t.items.flatMap((it) => (it.kind === 'text' && it.text ? [it.text] : [])).join('\n\n')
}

/** The turn whose reply carries Copy reply and Ask again: the latest turn, once it has ended; none while it runs. */
export function replyTurn(blocks: readonly ChatBlock[]): ChatTurn | null {
  for (let i = blocks.length - 1; i >= 0; i--) {
    const b = blocks[i]!
    if (b.kind !== 'turn') continue
    return !b.running && b.outcome ? b : null
  }
  return null
}

/**
 * Whether a message's text may have been cut at the entry's bound: the session keeps at most MAX_ENTRY_TEXT bytes of it, cut on a
 * character's boundary, so a cut text is as many as three bytes short of the bound.
 */
export function cutAtEntryBound(text: string): boolean {
  return enc.encode(text).length > MAX_ENTRY_TEXT - 4
}

/**
 * The message Ask again sends, as written (the page did not see the person type it): the turn's last message that is not an answer
 * to a question, when it has text, the page holds that text whole (cutAtEntryBound: none at the entry's bound), and nothing of it
 * was expanded: sent as written, or sent for the agent to expand with every part plain text (promptParts: no command, no file) and no
 * leading `/`. None otherwise.
 */
export function askAgainText(t: Pick<ChatTurn, 'prompts'>): string {
  const p = [...t.prompts].reverse().find((e) => !e.answers)
  if (!p || !p.text || cutAtEntryBound(p.text)) return ''
  if (p.expanded && (p.text.trimStart().startsWith('/') || promptParts(p).some((part) => part.kind !== 'text'))) return ''
  return p.text
}

/** A code block the Session panel lists: the id it is drawn under in the conversation (`<text block's seq>:<place>`) and its fence. */
export interface ChatCode extends ChatFence {
  id: string
}

/** The texts a ParsedTexts keeps, their sizes summed, in bytes; a text past PARSED_TEXT_MAX is read and not kept. */
export const PARSED_BUDGET = 8 * 1024 * 1024
export const PARSED_TEXT_MAX = PARSED_BUDGET / 8

/** A text's size as the page holds it: two bytes a UTF-16 unit. */
function sizeOf(text: string): number {
  return 2 * text.length
}

/**
 * The fences of a chat's text blocks already read, by block (its seq), so that a chat that changes reads again only the block that
 * changed: each block's latest text alone, its parse replaced as it grows; the texts kept within PARSED_BUDGET, the least recently read
 * let go first; a text past PARSED_TEXT_MAX read each time and never kept. A session's page holds one and lets it go as it leaves.
 */
export class ParsedTexts {
  private kept = new Map<number, { text: string; fences: ChatFence[] }>()
  private held = 0

  /** How many blocks' parses are kept, and their texts' sizes summed. */
  get size(): number {
    return this.kept.size
  }

  get bytes(): number {
    return this.held
  }

  fences(seq: number, text: string): ChatFence[] {
    const had = this.kept.get(seq)
    if (had) {
      this.kept.delete(seq)
      if (had.text === text) {
        this.kept.set(seq, had)
        return had.fences
      }
      this.held -= sizeOf(had.text)
    }
    const fences = chatFences(text)
    const size = sizeOf(text)
    if (size > PARSED_TEXT_MAX) return fences
    for (const [k, v] of this.kept) {
      if (this.held + size <= PARSED_BUDGET) break
      this.kept.delete(k)
      this.held -= sizeOf(v.text)
    }
    this.kept.set(seq, { text, fences })
    this.held += size
    return fences
  }
}

/** A block's colours: its code's lines, each a run of tokens, each its text, its hex colour and its style (1 italic, 2 bold). */
export type Painted = Array<Array<{ text: string; color: string; style: number }>>

/** The colours a CodeColours keeps, their sizes summed, in bytes, and how many blocks' at most; a block's past COLOURS_ENTRY_MAX are
 * drawn and not kept. */
export const COLOURS_BUDGET = 8 * 1024 * 1024
export const COLOURS_ENTRY_MAX = COLOURS_BUDGET / 4
export const COLOURS_MAX_ENTRIES = 2000
/** What a kept block costs beside its texts, in bytes: the entry itself (its key, its record, its map slot), each line's array and
 * each token's object, colour and style. */
export const ENTRY_BYTES = 256
export const LINE_BYTES = 32
export const TOKEN_BYTES = 48

/** A block's colours' size as the page holds them: its code and the tokens' texts at two bytes a UTF-16 unit, the entry, each line's
 * and each token's own. */
export function paintedSize(code: string, lines: Painted): number {
  let tokens = 0
  for (const line of lines) tokens += line.length
  return 4 * code.length + ENTRY_BYTES + LINE_BYTES * lines.length + TOKEN_BYTES * tokens
}

/**
 * A string of its own with s's text: never a slice that keeps the string it was cut from (a whole reply, an earlier revision of it)
 * alive. What a cache keeps of a reply's code goes through it before it is kept or tokenized.
 */
export function ownCopy(s: string): string {
  return JSON.parse(JSON.stringify(s)) as string
}

/**
 * The colours of a chat's code blocks already made, by block (`<text block's seq>:<place>`), so that a block drawn again is coloured
 * at once: each block's newest theme, language and code alone, its colours replaced as it grows. The code is a copy of its own
 * (ownCopy), made before it is tokenized, so nothing kept holds a reply's text. The whole is within COLOURS_BUDGET and
 * COLOURS_MAX_ENTRIES, the least recently drawn let go first; a block's past COLOURS_ENTRY_MAX, and an empty colouring, are made
 * each time and never kept. A chat holds one and lets it go as it leaves.
 */
export class CodeColours {
  private kept = new Map<string, { theme: string; lang: string; code: string; lines: Painted; size: number }>()
  private held = 0

  constructor(private readonly copy: (s: string) => string = ownCopy) {}

  /** How many blocks' colours are kept, and their sizes summed. */
  get size(): number {
    return this.kept.size
  }

  get bytes(): number {
    return this.held
  }

  /** The block's colours for this theme, language and code, when they are the ones kept. */
  get(block: string, theme: string, lang: string, code: string): Painted | undefined {
    const had = this.kept.get(block)
    if (!had || had.theme !== theme || had.lang !== lang || had.code !== code) return undefined
    this.kept.delete(block)
    this.kept.set(block, had)
    return had.lines
  }

  /**
   * The block's colours: the ones kept, else `make`'s of a copy of the code (ownCopy), kept in place of any the block had, when
   * they are within their bounds and not empty.
   */
  async colour(block: string, theme: string, lang: string, code: string, make: (code: string) => Promise<Painted>): Promise<Painted> {
    const hit = this.get(block, theme, lang, code)
    if (hit) return hit
    const own = this.copy(code)
    const lines = await make(own)
    this.keep(block, theme, lang, own, lines)
    return lines
  }

  private keep(block: string, theme: string, lang: string, code: string, lines: Painted): void {
    const had = this.kept.get(block)
    if (had) {
      this.kept.delete(block)
      this.held -= had.size
    }
    if (!lines.some((line) => line.length)) return
    const size = paintedSize(code, lines)
    if (size > COLOURS_ENTRY_MAX) return
    for (const [k, v] of this.kept) {
      if (this.held + size <= COLOURS_BUDGET && this.kept.size < COLOURS_MAX_ENTRIES) break
      this.kept.delete(k)
      this.held -= v.size
    }
    this.kept.set(block, { theme, lang, code, lines, size })
    this.held += size
  }
}

/** The chat's CodeColours, which its words' blocks are coloured through. */
export const CODE_COLOURS: InjectionKey<CodeColours> = Symbol('code colours')

/**
 * Every fenced block of the agent's words the page holds, oldest first, with the id each is drawn under (`data-chat-code`); read
 * through `parsed` where the page keeps one, else read whole.
 */
export function chatCodes(entries: readonly TranscriptEntry[], parsed?: ParsedTexts): ChatCode[] {
  const out: ChatCode[] = []
  for (const b of chatBlocks(entries)) {
    if (b.kind !== 'turn') continue
    for (const it of b.items) {
      // A text with no run of three backticks or tildes holds no fence.
      if (it.kind !== 'text' || !/```|~~~/.test(it.text)) continue
      const fences = parsed ? parsed.fences(it.seq, it.text) : chatFences(it.text)
      fences.forEach((f, i) => out.push({ ...f, id: `${it.seq}:${i}` }))
    }
  }
  return out
}

/**
 * How many messages people sent in the chat, where the page holds its whole conversation (its first entry and every one after it,
 * with no gap a replay left open); null where it does not. A line Conductor wrote for itself is no person's message.
 */
export function chatMessages(entries: readonly TranscriptEntry[], gap: number | null): number | null {
  if (gap !== null || !entries.length || entries[0]!.seq !== 1 || entries[entries.length - 1]!.seq !== entries.length) return null
  return entries.filter((e) => e.kind === 'prompt' && promptSigner(e)?.label !== CONDUCTOR_SIGNATURE).length
}

/** The Session panel's View row: `Chat, 3 messages` where the count is known, else the way alone. */
export function viewWords(way: 'protocol' | 'terminal', messages: number | null): string {
  if (way !== 'protocol') return 'Terminal'
  if (messages === null) return 'Chat'
  return `Chat, ${messages === 1 ? '1 message' : `${messages} messages`}`
}

/** The Session panel's Approvals row. */
export function approvalsWords(yolo: boolean): string {
  return yolo ? 'Yolo on. The agent acts without asking.' : 'Yolo off. The agent asks first.'
}
