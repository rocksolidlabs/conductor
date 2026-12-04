import { describe, expect, it } from 'vitest'
import { CardAssembly, CardReads, leavesOf, parseCard, parseHead, type CardLeaf } from './cardTree'
import { sha256Sync } from './permissionInput'
import { MAX_CARD_BYTES, permissionAnswerValid, transcriptRequestValid, type TranscriptEntry, type TranscriptReply } from './protocol'
import { entryValid } from './transcript'

// A permission card as the session makes it, read strictly (utils/cardTree.ts): its head, its card part, the read that puts the part
// together, and which read's completion is taken. What a browser draws of it is chat-permission.spec.ts's and chat-card-text.spec.ts's.

const enc = new TextEncoder()
const len = (s: string) => enc.encode(s).length
const TAB = String.fromCharCode(92) + 't'

/** A head of a call: its words, its tool and its line. */
const head = { tree: [['ask', ['plain', 14]], ['tool', ['plain', 4]], ['line', ['plain', 12]]], text: 'Run a command?\nBash\necho allowed', hidden: false }

/** A card part's bytes: its header line, a line feed, its text. */
function part(header: Record<string, unknown>, text: string): Uint8Array {
  return enc.encode(`${JSON.stringify(header)}\n${text}`)
}
/** A short call's card: the head's ask and tool, then the whole input, one row "command" over "echo allowed", a line feed in it. */
const TEXT = 'Run a command?\nBash\ncommand\necho\nallowed'
const TREE = [['ask', ['plain', 14]], ['tool', ['plain', 4]], ['whole', ['member', ['name', ['plain', 7]], ['text', ['plain', 12]]]]]
const INPUT = 'a'.repeat(64)
function header(o: Record<string, unknown> = {}) {
  return { v: 1, inputSha256: INPUT, short: true, hidden: false, head, tree: TREE, ...o }
}
/** The entry of a card's bytes: its digest computed here, the input's digest and the head the header names. */
function entryOf(bytes: Uint8Array, o: Partial<TranscriptEntry> = {}): Pick<TranscriptEntry, 'cardSha256' | 'inputSha256' | 'head'> {
  return { cardSha256: sha256Sync(bytes), inputSha256: INPUT, head: structuredClone(head), ...o }
}

describe("a permission request's head and card", () => {
  it("readsAHeadStrictly: a head's leaves partition its text with one line feed between two; a key, a kind or a style it does not know, or lengths that do not partition, refuse it whole", () => {
    const h = parseHead(head)!
    expect(h.leaves.map((l) => [l.leaf, l.text])).toEqual([
      ['ask', 'Run a command?'],
      ['tool', 'Bash'],
      ['line', 'echo allowed'],
    ])
    expect(h.text).toBe(head.text)
    const bad: unknown[] = [
      { ...head, more: 1 },
      { tree: head.tree, text: head.text },
      { ...head, tree: [['asks', ['plain', 14]], ...head.tree.slice(1)] },
      { ...head, tree: [['ask', ['bold', 14]], ...head.tree.slice(1)] },
      { ...head, tree: [['ask', ['plain', 13]], ...head.tree.slice(1)] },
      { ...head, tree: [['ask', ['plain', 15]], ...head.tree.slice(1)] },
      { ...head, tree: head.tree.slice(0, 2) },
      { ...head, tree: [['ask', ['plain', 14]], ['tool', ['plain', 4]], ['line', ['plain', 12], ['plain', 0]]] },
      { ...head, tree: [['ask', ['plain', 14]], ['tool', ['plain', 4]], ['line', ['plain', 12.5]]] },
      { ...head, text: 'Run a command? Bash echo allowed' },
      { ...head, tree: [...head.tree, ['line', ['plain', 1]]], text: `${head.text}\nx` },
      { ...head, tree: [['whole', ...head.tree]] },
      { ...head, hidden: 'no' },
      // A piece that ends inside a character.
      { tree: [['ask', ['plain', 1], ['plain', 1]]], text: String.fromCodePoint(0xe9), hidden: false },
    ]
    for (const b of bad) expect(parseHead(b), JSON.stringify(b)).toBeNull()
    // At most MAX_CARD_HEAD as encoded.
    const long = 'x'.repeat(1100)
    expect(parseHead({ tree: [['ask', ['plain', long.length]]], text: long, hidden: false })).toBeNull()
  })

  it("drawsALeafAsTheSessionMadeIt: a line feed in a value a line break with its line's end before it, in a name or the tool a break alone; a mark, the spaces at a line's end and the one line's break each a piece; a tool server's name one run in the code font", () => {
    const tree = [
      ['text', ['plain', 2], ['spaces', len('··')], ['plain', 3], ['mark', 2], ['plain', 1]],
      ['name', ['plain', 1]],
      ['line', ['plain', 1], ['break', len('⏎ ')], ['plain', 1]],
      ['server', ['plain', 12], ['code', 2], ['mark', 2], ['code', 3], ['plain', 5]],
    ]
    const pieces = `ab··\ncd${TAB}x\nn\ny⏎ z\nTool server no${TAB}tes asks`
    const nodes = parseCard(...cardOf([['whole', ['member', ...tree.slice(0, 2)]], ...tree.slice(2)], pieces))!.nodes
    const [value, name, line, server] = leavesOf(nodes)
    expect(value!.atoms).toEqual([{ t: 'text', s: 'ab' }, { t: 'spaces', s: '··' }, { t: 'eol' }, { t: 'br' }, { t: 'text', s: 'cd' }, { t: 'mark', s: TAB }, { t: 'text', s: 'x' }])
    expect(name!.atoms).toEqual([{ t: 'text', s: 'n' }])
    expect(line!.atoms).toEqual([{ t: 'text', s: 'y' }, { t: 'break', s: '⏎ ' }, { t: 'text', s: 'z' }])
    expect(server!.atoms).toEqual([{ t: 'text', s: 'Tool server ' }, { t: 'code', atoms: [{ t: 'text', s: 'no' }, { t: 'mark', s: TAB }, { t: 'text', s: 'tes' }] }, { t: 'text', s: ' asks' }])
    // A name's line feed is a break with no line's end.
    const named = parseCard(...cardOf([['whole', ['member', ['name', ['plain', 3]], ['text', ['plain', 3]]]]], 'a\nb\nc\nd'))!
    expect(leavesOf(named.nodes).map((l: CardLeaf) => l.atoms)).toEqual([
      [{ t: 'text', s: 'a' }, { t: 'br' }, { t: 'text', s: 'b' }],
      [{ t: 'text', s: 'c' }, { t: 'eol' }, { t: 'br' }, { t: 'text', s: 'd' }],
    ])
  })

  it('readsACardStrictly: its digest computed over its bytes the entry\'s, its header\'s keys, version, input digest and head the entry\'s, its tree partitioning its text: else nothing of it', () => {
    const bytes = part(header(), TEXT)
    const c = parseCard(bytes, entryOf(bytes))!
    expect(c).not.toBeNull()
    expect([c.sha256, c.inputSha256, c.short]).toEqual([sha256Sync(bytes), INPUT, true])
    expect(leavesOf(c.nodes).map((l) => l.text)).toEqual(['Run a command?', 'Bash', 'command', 'echo\nallowed'])
    // An entry whose head did not come: the card is read, its head from its header.
    expect(parseCard(bytes, { ...entryOf(bytes), head: undefined })).not.toBeNull()
    // A byte of its text changed, its lengths and its header kept: its digest is not the entry's.
    const changed = bytes.slice()
    changed[changed.length - 1] = 'x'.charCodeAt(0)
    expect(parseCard(changed, entryOf(bytes))).toBeNull()
    // Each judged with its digest the entry's, so that only the gate named fails.
    const own = (b: Uint8Array, o: Partial<TranscriptEntry> = {}) => parseCard(b, entryOf(b, o))
    expect(own(bytes, { inputSha256: 'b'.repeat(64) })).toBeNull()
    expect(own(bytes, { head: { ...head, text: 'Run a command?\nBash\necho allowee' } })).toBeNull()
    expect(own(bytes, { head: { ...head, more: 1 } as typeof head })).toBeNull()
    expect(own(bytes, { cardSha256: undefined })).toBeNull()
    expect(own(part(header({ v: 2 }), TEXT))).toBeNull()
    expect(own(part(header({ extra: true }), TEXT))).toBeNull()
    expect(own(part({ v: 1, inputSha256: INPUT, short: true, hidden: false, tree: TREE }, TEXT))).toBeNull()
    expect(own(part(header({ tree: [['ask', ['plain', 14]], ['tool', ['plain', 4]], ['whole', ['row', ['name', ['plain', 7]], ['text', ['plain', 12]]]]] }), TEXT))).toBeNull()
    expect(own(part(header({ tree: [['ask', ['plain', 14]], ['tool', ['plain', 4]], ['whole', ['member', ['name', ['plain', 7]], ['text', ['plain', 11]]]]] }), TEXT))).toBeNull()
    expect(own(part(header(), `${TEXT}\n`))).toBeNull()
    expect(own(part(header({ short: 'yes' }), TEXT))).toBeNull()
    // Not UTF-8.
    const raw = part(header({ tree: [['ask', ['plain', 1]]] }), 'x')
    raw[raw.length - 1] = 0xff
    expect(own(raw)).toBeNull()
    // No header line; past the bound.
    expect(own(enc.encode(JSON.stringify(header())))).toBeNull()
    expect(own(new Uint8Array(MAX_CARD_BYTES + 1))).toBeNull()
  })

  it("assemblesTheReadStrictly: a card part's pieces put together to exactly its total, every piece the first one's total, none cut or kept short; anything else refused", () => {
    const piece = (offset: number, bytes: string, o: Partial<{ total: number; kept: number; cut: boolean; seq: number; name: string }> = {}): TranscriptReply =>
      ({ t: 'part', reqId: 'r', seq: o.seq ?? 7, name: (o.name ?? 'card') as 'card', offset, total: o.total ?? 6, kept: o.kept ?? o.total ?? 6, cut: o.cut, bytes: enc.encode(bytes) })
    const whole = new CardAssembly(7)
    expect(whole.take(piece(0, 'abc'))).toBe(false)
    expect(whole.next).toBe(3)
    expect(whole.take(piece(3, 'def'))).toBe(true)
    expect(new TextDecoder().decode(whole.bytes())).toBe('abcdef')
    // The last piece given is the one refused; those before it are taken.
    const fails = (...ps: TranscriptReply[]) => {
      const a = new CardAssembly(7)
      for (const p of ps.slice(0, -1)) a.take(p)
      expect(() => a.take(ps.at(-1)!)).toThrow()
    }
    fails(piece(0, 'abc'), piece(3, 'def', { total: 7, kept: 7 }))
    fails(piece(0, 'abcdef', { cut: true }))
    fails(piece(0, 'abcdef', { kept: 3 }))
    fails(piece(0, 'abc'), piece(3, ''))
    fails(piece(0, 'abc'), piece(3, 'defg'))
    fails(piece(0, 'abc'), piece(4, 'def'))
    fails(piece(0, 'abc', { seq: 8 }))
    fails(piece(0, 'abc', { name: 'input' }))
    fails(piece(0, 'abc', { total: MAX_CARD_BYTES + 1 }))
    // A read that stops short of its total is not a card.
    const short = new CardAssembly(7)
    short.take(piece(0, 'abc'))
    expect(() => short.bytes()).toThrow()
  })

  it("takesTheLatestReadAlone: a read's completion is taken only while it is the latest begun and the welcome, the entry and the card's digest are those it began under", () => {
    const at = { epoch: 1, seq: 7, sha256: 'c'.repeat(64) }
    const reads = new CardReads()
    const first = reads.begin()
    const second = reads.begin()
    expect(reads.takes(first, at, at)).toBe(false)
    expect(reads.takes(second, at, at)).toBe(true)
    expect(reads.takes(second, at, { ...at, epoch: 2 })).toBe(false)
    expect(reads.takes(second, at, { ...at, seq: 8 })).toBe(false)
    expect(reads.takes(second, at, { ...at, sha256: 'd'.repeat(64) })).toBe(false)
    reads.drop()
    expect(reads.takes(second, at, at)).toBe(false)
  })

  it("boundsWhatTheWireCarries: a card is a part a page reads; an answer's card digest is 64 lowercase hex; an entry's too; a tool server's tool is taken to 256 bytes, a call's to 100", () => {
    expect(transcriptRequestValid({ part: { seq: 3, name: 'card', offset: 0 } })).toBe(true)
    const answer = { question: 'q1', call: 'c', sha256: '0'.repeat(64), choice: 'allow_once' as const }
    expect(permissionAnswerValid({ ...answer, cardSha256: 'f'.repeat(64) })).toBe(true)
    expect(permissionAnswerValid(answer)).toBe(true)
    for (const bad of ['F'.repeat(64), 'f'.repeat(63), '']) expect(permissionAnswerValid({ ...answer, cardSha256: bad })).toBe(false)
    const e = { seq: 4, mark: 4, rev: 1, turn: 1, kind: 'permission' as const, at: '2026-12-03T10:00:00Z' }
    expect(entryValid({ ...e, cardSha256: 'f'.repeat(64) })).toBe(true)
    expect(entryValid({ ...e, cardSha256: 'F'.repeat(64) })).toBe(false)
    expect(entryValid({ ...e, permissionKind: 'server', tool: 'x'.repeat(101) })).toBe(true)
    expect(entryValid({ ...e, permissionKind: 'server', tool: 'x'.repeat(256) })).toBe(true)
    expect(entryValid({ ...e, permissionKind: 'server', tool: 'x'.repeat(257) })).toBe(false)
    expect(entryValid({ ...e, tool: 'x'.repeat(101) })).toBe(false)
    expect(entryValid({ ...e, kind: 'tool', permissionKind: 'server', tool: 'x'.repeat(101) })).toBe(false)
  })
})

/** A card of a tree over text, and an entry it is judged by (its digest computed here, no head of its own). */
function cardOf(tree: unknown[], text: string): [Uint8Array, Pick<TranscriptEntry, 'cardSha256' | 'inputSha256' | 'head'>] {
  const b = part({ v: 1, inputSha256: INPUT, short: false, hidden: false, head: { tree: [], text: '', hidden: false }, tree }, text)
  return [b, { cardSha256: sha256Sync(b), inputSha256: INPUT }]
}
