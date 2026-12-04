import { sha256Sync } from './permissionInput'
import { MAX_CARD_BYTES, MAX_CARD_HEAD, type TranscriptEntry, type TranscriptReply } from './protocol'

// A chat's permission card as the session makes it (internal/session card.go, docs/protocol.md, Permission requests): the entry's
// head, and the card part read whole. Each is a header and a text: the header a tree in drawn order, a container `[type, child...]`
// or a leaf `[kind, [style, bytes]...]`, the text the leaves' pieces in order with one line feed between two leaves. The page reads
// both strictly (a key, a type, a kind or a style it does not know refuses the whole; the pieces' lengths partition the text exactly)
// and draws exactly that text (PermissionQuestion.vue, cardNodes.ts): every text node of the card is a piece or a line of one.

export const LEAF_KINDS = ['ask', 'tool', 'server', 'line', 'label', 'name', 'place', 'text', 'json', 'canon'] as const
export const BOX_TYPES = ['whole', 'member', 'object', 'array', 'item', 'inset'] as const
export const PIECE_STYLES = ['plain', 'mark', 'spaces', 'break', 'code'] as const
export type LeafKind = (typeof LEAF_KINDS)[number]
export type BoxType = (typeof BOX_TYPES)[number]
export type PieceStyle = (typeof PIECE_STYLES)[number]

/**
 * What a leaf draws, in order: a run of text (one text node), a line break (a line feed inside a piece), the mark before a value's
 * line break (drawn as generated content: no text of its own), a piece of its own style (a hidden character's mark, the spaces at a
 * line's end, the break of a line drawn in one line), and a tool server's name in the code font (a run of its code and mark pieces).
 */
export type CardAtom = { t: 'text'; s: string } | { t: 'br' } | { t: 'eol' } | { t: 'mark' | 'spaces' | 'break'; s: string } | { t: 'code'; atoms: CardAtom[] }

/** A leaf: its kind, what it draws, and its text (its pieces joined, line feeds as they are). */
export interface CardLeaf {
  leaf: LeafKind
  atoms: CardAtom[]
  text: string
}
/** A container and its children, in drawn order. */
export interface CardBox {
  box: BoxType
  kids: CardNode[]
}
export type CardNode = CardLeaf | CardBox

/** A head as the page draws it: its leaves (at most three: ask and tool, or server; the line), its text and its hidden flag. */
export interface Head {
  leaves: CardLeaf[]
  text: string
  hidden: boolean
}

/** A card read whole and judged: its digest, the input's digest and the head its header names, whether it is short, its tree. */
export interface Card {
  sha256: string
  inputSha256: string
  short: boolean
  hidden: boolean
  head: Head
  /** The head's encoding as its header holds it, compared with the entry's. */
  headJSON: string
  nodes: CardNode[]
}

const utf8 = new TextDecoder('utf-8', { fatal: true })
const enc = new TextEncoder()
const kinds = new Set<string>(LEAF_KINDS)
const boxes = new Set<string>(BOX_TYPES)
const styles = new Set<string>(PIECE_STYLES)
/** The leaves whose text is a value: a line break in them has its line's end marked before it. */
const VALUE_LEAVES = new Set<string>(['text', 'json', 'canon'])

class Refused extends Error {}
const refuse = (): never => {
  throw new Refused('not a card the page reads')
}

/** The pieces of a leaf as atoms: a line feed in a plain or code piece a line break, a value's with its line's end before it. */
function atomsOf(kind: LeafKind, pieces: Array<[PieceStyle, string]>): CardAtom[] {
  const out: CardAtom[] = []
  const lines = (into: CardAtom[], s: string) => {
    s.split('\n').forEach((l, i) => {
      if (i > 0) {
        if (VALUE_LEAVES.has(kind)) into.push({ t: 'eol' })
        into.push({ t: 'br' })
      }
      if (l) into.push({ t: 'text', s: l })
    })
  }
  let code: CardAtom[] | null = null
  for (const [style, s] of pieces) {
    // A tool server's name: every run of its code pieces and the marks among them in one code element.
    if (kind === 'server' && (style === 'code' || (style === 'mark' && code))) {
      if (!code) out.push({ t: 'code', atoms: (code = []) })
      if (style === 'code') lines(code, s)
      else code.push({ t: 'mark', s })
      continue
    }
    if (kind === 'server' && style === 'mark') {
      out.push({ t: 'code', atoms: (code = [{ t: 'mark', s }]) })
      continue
    }
    code = null
    if (style === 'plain' || style === 'code') lines(out, s)
    else out.push({ t: style, s })
  }
  return out
}

/**
 * The nodes of a tree over its text's bytes, strictly: every node an array whose first member is a known type or kind, every piece a
 * known style and a positive whole length; the pieces, in order, with one line feed between two leaves, cover the text exactly, each
 * a whole run of UTF-8. `containers` false: leaves alone (a head).
 */
export function parseTree(tree: unknown, text: Uint8Array, containers: boolean): CardNode[] {
  let at = 0
  let leaves = 0
  const node = (n: unknown): CardNode => {
    if (!Array.isArray(n) || typeof n[0] !== 'string') return refuse()
    const t = n[0] as string
    if (containers && boxes.has(t)) return { box: t as BoxType, kids: n.slice(1).map(node) }
    if (!kinds.has(t)) return refuse()
    if (leaves++ > 0) {
      if (text[at] !== 0x0a) refuse()
      at++
    }
    const pieces: Array<[PieceStyle, string]> = []
    for (const p of n.slice(1)) {
      if (!Array.isArray(p) || p.length !== 2 || typeof p[0] !== 'string' || !styles.has(p[0])) refuse()
      const len = p[1] as unknown
      if (typeof len !== 'number' || !Number.isInteger(len) || len < 1 || at + len > text.length) refuse()
      let s = ''
      try {
        s = utf8.decode(text.subarray(at, at + (len as number)))
      } catch {
        refuse()
      }
      at += len as number
      pieces.push([p[0] as PieceStyle, s])
    }
    return { leaf: t as LeafKind, atoms: atomsOf(t as LeafKind, pieces), text: pieces.map((p) => p[1]).join('') }
  }
  if (!Array.isArray(tree)) refuse()
  const nodes = (tree as unknown[]).map(node)
  if (at !== text.length) refuse()
  return nodes
}

/** Whether o is a plain object with exactly these keys. */
function exactKeys(o: unknown, keys: string[]): o is Record<string, unknown> {
  if (!o || typeof o !== 'object' || Array.isArray(o)) return false
  const own = Object.keys(o)
  return own.length === keys.length && keys.every((k) => Object.prototype.hasOwnProperty.call(o, k))
}

/** A head ({tree, text, hidden}, at most MAX_CARD_HEAD as encoded): its leaves, at most three; null when it is not one the page reads. */
export function parseHead(h: unknown): Head | null {
  try {
    if (!exactKeys(h, ['tree', 'text', 'hidden']) || typeof h.text !== 'string' || typeof h.hidden !== 'boolean') return null
    if (enc.encode(JSON.stringify(h)).length > MAX_CARD_HEAD || !Array.isArray(h.tree) || h.tree.length > 3) return null
    const leaves = parseTree(h.tree, enc.encode(h.text), false) as CardLeaf[]
    return { leaves, text: h.text, hidden: h.hidden }
  } catch (e) {
    if (e instanceof Refused) return null
    throw e
  }
}

/** A head's encoding, as the page compares two: its tree, its text and its hidden flag in that order. */
export function headJSON(h: unknown): string {
  const x = h as { tree?: unknown; text?: unknown; hidden?: unknown }
  return JSON.stringify([x?.tree, x?.text, x?.hidden])
}

/**
 * A card part's bytes judged against its entry: at most MAX_CARD_BYTES; the SHA-256 computed here over them the entry's `cardSha256`;
 * valid UTF-8; one header line with exactly its keys (`v` 1, `inputSha256` the entry's, `short`, `hidden`, `head`, `tree`), its head
 * one the page reads and equal to the entry's where the entry carries one, its tree partitioning the text after it. Null otherwise:
 * nothing of it is drawn, and nothing of it can be allowed.
 */
export function parseCard(bytes: Uint8Array, entry: Pick<TranscriptEntry, 'cardSha256' | 'inputSha256' | 'head'>): Card | null {
  try {
    if (bytes.length > MAX_CARD_BYTES || !entry.cardSha256) return null
    const sha256 = sha256Sync(bytes)
    if (sha256 !== entry.cardSha256) return null
    utf8.decode(bytes)
    const nl = bytes.indexOf(0x0a)
    if (nl < 0) return null
    const h = JSON.parse(utf8.decode(bytes.subarray(0, nl))) as unknown
    if (!exactKeys(h, ['v', 'inputSha256', 'short', 'hidden', 'head', 'tree'])) return null
    if (h.v !== 1 || typeof h.inputSha256 !== 'string' || h.inputSha256 !== entry.inputSha256 || typeof h.short !== 'boolean' || typeof h.hidden !== 'boolean') return null
    const head = parseHead(h.head)
    if (!head) return null
    const named = headJSON(h.head)
    if (entry.head !== undefined && (!parseHead(entry.head) || headJSON(entry.head) !== named)) return null
    const nodes = parseTree(h.tree, bytes.subarray(nl + 1), true)
    return { sha256, inputSha256: h.inputSha256, short: h.short, hidden: h.hidden, head, headJSON: named, nodes }
  } catch (e) {
    if (e instanceof Refused || e instanceof SyntaxError || e instanceof TypeError) return null
    throw e
  }
}

/** The leaves of nodes in drawn order. */
export function leavesOf(nodes: readonly CardNode[]): CardLeaf[] {
  return nodes.flatMap((n) => ('leaf' in n ? [n] : leavesOf(n.kids)))
}

/**
 * A card part's pieces as they come, put together strictly: each reply the part's, at the offset reached; every piece saying the
 * first one's total, kept whole (never cut, all of it kept), within MAX_CARD_BYTES; no piece empty before the total; the bytes
 * exactly the total. `take` says whether the part is whole; anything else throws.
 */
export class CardAssembly {
  private chunks: Uint8Array[] = []
  private offset = 0
  private total = -1
  constructor(readonly seq: number) {}

  /** The offset of the next piece to ask for. */
  get next(): number {
    return this.offset
  }

  take(r: TranscriptReply): boolean {
    if (r.t !== 'part' || r.seq !== this.seq || r.name !== 'card' || r.offset !== this.offset) throw new Error('the owner answered another part')
    if (this.total < 0) this.total = r.total
    if (r.total !== this.total || r.cut || r.kept !== r.total || this.total > MAX_CARD_BYTES) throw new Error('a card not kept whole')
    if (this.offset + r.bytes.length > this.total) throw new Error('a card longer than its total')
    if (!r.bytes.length && this.offset < this.total) throw new Error('a card shorter than its total')
    this.chunks.push(r.bytes)
    this.offset += r.bytes.length
    return this.offset === this.total
  }

  bytes(): Uint8Array {
    if (this.offset !== this.total) throw new Error('a card not read whole')
    const out = new Uint8Array(this.total)
    let at = 0
    for (const c of this.chunks) {
      out.set(c, at)
      at += c.length
    }
    return out
  }
}

/** Reads the card part of the entry seq whole, a piece at a time (CardAssembly). */
export async function readCard(get: (req: { part: { seq: number; name: 'card'; offset: number } }) => Promise<TranscriptReply>, seq: number): Promise<Uint8Array> {
  const a = new CardAssembly(seq)
  while (!a.take(await get({ part: { seq, name: 'card', offset: a.next } })));
  return a.bytes()
}

/** What a read of a card ran under: the connection's welcome, the entry and the card's digest. */
export interface ReadAt {
  epoch: number
  seq: number
  sha256: string
}

/**
 * A card's reads, one at a time to count: a read begun is the latest, and its completion is taken only while it is still the latest
 * and the welcome, the entry and the digest are those it began under. A reconnect or another entry discards it.
 */
export class CardReads {
  private latest = 0
  begin(): number {
    return ++this.latest
  }
  /** Drops every read begun so far. */
  drop(): void {
    this.latest++
  }
  takes(ticket: number, began: ReadAt, now: ReadAt): boolean {
    return ticket === this.latest && began.epoch === now.epoch && began.seq === now.seq && began.sha256 === now.sha256
  }
}
