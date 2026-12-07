import { describe, expect, it } from 'vitest'
import { entryText, looksLikeOwn, messageRefusal, PendingLines, pendingStep, returnLine, sendOutcome, shownLine, storedLine, type PendingView } from './pendingLine'
import { MAX_ENTRY_TEXT } from './transcript'
import { ReplyError } from './reply'
import { OwnLines, RowDrafts } from './rowDrafts'

// A session's first line (the opening in Chat): its four states, and what moves it from one to the next.

describe('PendingLines: one line a session, four states', () => {
  it('keeps one line never dispatched; a second is not taken', () => {
    const p = new PendingLines()
    expect(p.put('s', 'add a health route', true)).toBe(true)
    expect(p.holds('s')).toBe(true)
    expect(p.put('s', 'and another', true)).toBe(false)
    expect(p.get('s')).toMatchObject({ text: 'add a health route', own: true, state: 'pending' })
    // Blank text is no line; another session has a line of its own.
    expect(p.put('t', '   ', true)).toBe(false)
    expect(p.put('t', 'other', false)).toBe(true)
  })
  it('is dispatched once: a second dispatch returns nothing, so no line is sent twice', () => {
    const p = new PendingLines()
    p.put('s', 'x', true)
    expect(p.dispatch('s', 4)).toMatchObject({ text: 'x', state: 'dispatched', after: 4 })
    expect(p.dispatch('s', 4)).toBeNull()
    expect(p.holds('s')).toBe(false)
    // A dispatched line is not taken back to the box.
    expect(p.takeBack('s')).toBeNull()
  })
  it('acknowledged: retired', () => {
    const p = new PendingLines()
    p.put('s', 'x', true)
    p.dispatch('s', 0)
    expect(p.settle('s', 'sent')).toBeNull()
    expect(p.get('s')).toBeUndefined()
  })
  it('no word in time: uncertain, kept, never dispatched again; a later word still settles it', () => {
    const p = new PendingLines()
    p.put('s', 'x', true)
    p.dispatch('s', 0)
    expect(p.settle('s', 'uncertain')).toBeNull()
    expect(p.get('s')?.state).toBe('uncertain')
    expect(p.dispatch('s', 0)).toBeNull()
    expect(p.holds('s')).toBe(false)
    expect(p.settle('s', 'sent')).toBeNull()
    expect(p.get('s')).toBeUndefined()
    // A refusal that comes after it was uncertain returns its text.
    p.put('t', 'y', true)
    p.dispatch('t', 0)
    p.settle('t', 'uncertain')
    expect(p.settle('t', 'refused', 'Too many messages are waiting.')).toMatchObject({ text: 'y' })
    expect(p.get('t')).toBeUndefined()
  })
  it('has no way for a transcript entry to remove a line: only its connection\'s word, or its session leaving the list', () => {
    expect('retire' in PendingLines.prototype).toBe(false)
  })
  it('definitely refused: leaves with the server\'s words, returned to go back to the box', () => {
    const p = new PendingLines()
    p.put('s', 'x', true)
    p.dispatch('s', 0)
    expect(p.settle('s', 'refused', 'the agent asks a question')).toMatchObject({ text: 'x', own: true })
    expect(p.get('s')).toBeUndefined()
    expect(p.said('s')).toBe('the agent asks a question')
    p.unsay('s')
    expect(p.said('s')).toBe('')
  })
  it('a line never dispatched is not settled: only taken back', () => {
    const p = new PendingLines()
    p.put('s', 'x', false)
    expect(p.settle('s', 'refused', 'no')).toBeNull()
    expect(p.holds('s')).toBe(true)
    expect(p.takeBack('s')).toMatchObject({ text: 'x', own: false })
    expect(p.get('s')).toBeUndefined()
  })
  it('drops what sessions the list once named and no longer names; a session not yet listed keeps its line', () => {
    const p = new PendingLines()
    p.put('new', 'x', true)
    p.put('old', 'y', true)
    p.open('old')
    p.keep(['old'])
    expect(p.get('new')).toBeDefined()
    p.keep(['new'])
    expect(p.get('old')).toBeUndefined()
    expect(p.opening('old')).toBe(false)
    expect(p.get('new')).toBeDefined()
  })
  it('a launch with no task asks for its box to take the cursor once', () => {
    const p = new PendingLines()
    expect(p.takeCursor('s')).toBe(false)
    p.wantCursor('s')
    expect(p.takeCursor('s')).toBe(true)
    expect(p.takeCursor('s')).toBe(false)
  })
  it('knows which sessions open in Chat here until the opening is over, a line or none', () => {
    const p = new PendingLines()
    expect(p.opening('s')).toBe(false)
    p.open('s')
    expect(p.opening('s')).toBe(true)
    expect(p.get('s')).toBeUndefined()
    p.close('s')
    expect(p.opening('s')).toBe(false)
  })
})

describe('sendOutcome: what a refusal of the send says of the line', () => {
  it('refused only where nothing can have been delivered; a failed write, no word, an end on its way, anything unknown: uncertain', () => {
    for (const c of ['not_sent', 'read_only', 'moving', 'too_many_requests', 'bad_frame', 'permission', 'question_answered', 'decision', 'not_connected', 'too_long']) expect(sendOutcome(new ReplyError(c, 'x'))).toBe('refused')
    for (const c of ['input_failed', 'unconfirmed', 'session_ended', 'no_word', 'closed', 'something_new']) expect(sendOutcome(new ReplyError(c, 'x'))).toBe('uncertain')
    expect(sendOutcome(new Error('x'))).toBe('uncertain')
  })
  it('a refusal comes back in the owner\'s words, else the chat\'s for its code', () => {
    expect(messageRefusal(new ReplyError('not_sent', 'the agent asks a question on its screen'))).toBe('the agent asks a question on its screen')
    expect(messageRefusal(new ReplyError('moving', 'x'))).toBe('The session is moving; try again in a moment.')
    expect(messageRefusal(new Error('x'))).toBe('The message was not sent.')
  })
})

describe('returnLine: a returned line goes back to its box', () => {
  it('into an empty box at once, the person\'s own still', () => {
    const drafts = new RowDrafts()
    const own = new OwnLines()
    returnLine(drafts, own, 's', { text: 'mine', own: true })
    expect(drafts.text('s')).toBe('mine')
    expect(own.is('s', 'mine')).toBe(true)
    // The page's line stays the page's.
    returnLine(drafts, own, 't', { text: 'pasted by code', own: false })
    expect(drafts.text('t')).toBe('pasted by code')
    expect(own.is('t', 'pasted by code')).toBe(false)
  })
  it('never over another draft: it waits until the box is emptied, and comes back still the person\'s own', () => {
    const drafts = new RowDrafts()
    const own = new OwnLines()
    drafts.edit('s', 'a newer line', undefined)
    returnLine(drafts, own, 's', { text: 'the first line', own: true })
    expect(drafts.text('s')).toBe('a newer line')
    expect(drafts.waiting('s')).toBe(1)
    expect(drafts.edit('s', '', undefined)).toEqual({ text: 'the first line', own: true })
    expect(drafts.text('s')).toBe('the first line')
  })
})

describe('pendingStep: what to do with a line never dispatched, now', () => {
  const v = (f: Partial<PendingView>): PendingView => ({ welcomed: true, way: 'terminal', moving: false, opens: true, mayExpand: false, ...f })
  const line = { state: 'pending' as const, own: true }
  it('waits while the session opens, its terminal shown or not, and while any move runs', () => {
    expect(pendingStep(line, v({}))).toBe('wait')
    expect(pendingStep(line, v({ moving: true }))).toBe('wait')
    expect(pendingStep(line, v({ way: 'protocol', moving: true, opens: false, mayExpand: true }))).toBe('wait')
    // Nothing is judged before a welcome.
    expect(pendingStep(line, v({ welcomed: false, opens: false }))).toBe('wait')
  })
  it('sends once the move completed, where the connection may send its own line for the agent to expand and the line is the person\'s own', () => {
    expect(pendingStep(line, v({ way: 'protocol', opens: false, mayExpand: true }))).toBe('send')
  })
  it('goes back to the box where it may not (a control link\'s viewer), or the line is not the person\'s own', () => {
    expect(pendingStep(line, v({ way: 'protocol', opens: false, mayExpand: false }))).toBe('back')
    expect(pendingStep({ state: 'pending', own: false }, v({ way: 'protocol', opens: false, mayExpand: true }))).toBe('back')
  })
  it('goes back to the draft when the opening ended in its terminal: never typed there', () => {
    expect(pendingStep(line, v({ opens: false }))).toBe('back')
    expect(pendingStep(line, v({ opens: false, mayExpand: true }))).toBe('back')
  })
  it('goes back to the draft when the session ended, whatever the last way message said (the server tells an end by status alone)', () => {
    expect(pendingStep(line, v({ ended: true }))).toBe('back')
    expect(pendingStep(line, v({ ended: true, moving: true }))).toBe('back')
    expect(pendingStep(line, v({ ended: true, way: 'protocol', opens: false, mayExpand: true }))).toBe('back')
  })
  it('does nothing with a line on its way, uncertain, or none', () => {
    for (const state of ['dispatched', 'uncertain'] as const) expect(pendingStep({ state, own: true }, v({ way: 'protocol', opens: false, mayExpand: true }))).toBe('wait')
    expect(pendingStep(undefined, v({ way: 'protocol', opens: false, mayExpand: true }))).toBe('wait')
  })
})

describe('storedLine: a line as the server keeps it in its entry, before the entry\'s bound (ProtocolLine)', () => {
  it('trims white space at its ends, a trailing newline and a trailing tab among it', () => {
    expect(storedLine('Add a route\n')).toBe('Add a route')
    expect(storedLine('Add a route\t')).toBe('Add a route')
    expect(storedLine('  Add a route \r\n\n')).toBe('Add a route')
    expect(storedLine(`Add a route${String.fromCharCode(0xa0, 0x3000)}`)).toBe('Add a route')
  })
  it('keeps line breaks inside as LF, a tab inside as a space, and drops every other control character', () => {
    expect(storedLine('one\r\ntwo\rthree\tfour')).toBe('one\ntwo\nthree four')
    expect(storedLine(`a${String.fromCharCode(0x07)}b${String.fromCharCode(0x1b)}c${String.fromCharCode(0x85)}d`)).toBe('abcd')
    // A byte-order mark is no space to Go: it stays.
    expect(storedLine(`${String.fromCharCode(0xfeff)}x`)).toBe(`${String.fromCharCode(0xfeff)}x`)
    // A lone surrogate is read as U+FFFD.
    expect(storedLine(`a${String.fromCharCode(0xd800)}b`)).toBe(`a${String.fromCharCode(0xfffd)}b`)
  })
  it('cuts nothing and keeps a leading byte-order mark, past the entry\'s bound too', () => {
    const bom = String.fromCharCode(0xfeff)
    expect(storedLine('x'.repeat(MAX_ENTRY_TEXT + 1))).toBe('x'.repeat(MAX_ENTRY_TEXT + 1))
    expect(storedLine(`${bom}${'y'.repeat(MAX_ENTRY_TEXT)}`)).toBe(`${bom}${'y'.repeat(MAX_ENTRY_TEXT)}`)
  })
})

// What the server keeps in an entry, written out by hand from its rule (internal/session: ProtocolLine, then cutAt at MaxEntryText
// 4,096: the longest prefix of at most that many bytes that ends at a character's start), never from the function under test.
describe('entryText: the line as the server stores it and cuts it', () => {
  const x = (n: number) => 'x'.repeat(n)
  const cases: Array<[string, string, string]> = [
    ['4,095 bytes', x(4095), x(4095)],
    ['4,096 bytes', x(4096), x(4096)],
    ['4,097 bytes', x(4097), x(4096)],
    ['a 2-byte character across the bound', `${x(4095)}é`, x(4095)],
    ['a 3-byte character across the bound', `${x(4094)}€`, x(4094)],
    ['a 4-byte character across the bound', `${x(4093)}😀`, x(4093)],
    ['a 4-byte character ending at the bound', `${x(4092)}😀y`, `${x(4092)}😀`],
    ['a leading byte-order mark', `\uFEFF${'y'.repeat(4094)}`, `\uFEFF${'y'.repeat(4093)}`],
    ['a lone surrogate before the bound', `${x(4093)}\uD800zz`, `${x(4093)}\uFFFD`],
    ['a lone surrogate across the bound', `${x(4095)}\uD800`, x(4095)],
    ['white space at its ends, then the bound', `  ${x(4097)}\n`, x(4096)],
  ]
  for (const [what, line, kept] of cases)
    it(what, () => {
      expect(entryText(line)).toBe(kept)
    })
})

describe('looksLikeOwn and shownLine: an entry stands in for the row, for drawing only', () => {
  const entry = (o: Partial<{ seq: number; text: string; by: 'person' | 'conductor'; byName: string; kind: 'prompt' | 'text' }> = {}) => ({ kind: 'prompt' as const, seq: 5, text: 'Add a /health route', by: 'person' as const, byName: 'Ada', ...o })
  const dispatched = (text: string) => {
    const p = new PendingLines()
    p.put('s', text, true)
    p.dispatch('s', 4)
    return p
  }
  it('a person\'s prompt after the dispatch, signed by this window\'s person, holding what the server keeps of the line', () => {
    const l = { state: 'dispatched' as const, after: 4 }
    const text = entryText('Add a /health route\n')
    expect(looksLikeOwn(entry(), l, 'Ada', text)).toBe(true)
    expect(looksLikeOwn(entry({ seq: 4 }), l, 'Ada', text)).toBe(false)
    expect(looksLikeOwn(entry({ kind: 'text' }), l, 'Ada', text)).toBe(false)
    expect(looksLikeOwn(entry({ text: 'Add a /health route too' }), l, 'Ada', text)).toBe(false)
    expect(looksLikeOwn(entry({ byName: 'Bob' }), l, 'Ada', text)).toBe(false)
    expect(looksLikeOwn(entry({ by: 'conductor' }), l, 'Ada', text)).toBe(false)
    // Where the page has no name of its own, any person's.
    expect(looksLikeOwn(entry({ byName: 'Bob' }), l, '', text)).toBe(true)
    // A line never dispatched has no entry.
    expect(looksLikeOwn(entry(), { state: 'pending', after: 0 }, 'Ada', text)).toBe(false)
  })
  it('the row is drawn while no entry looks like its own; a long line\'s row gives way to its cut entry like any other', () => {
    const p = dispatched('Add a /health route')
    expect(shownLine(p, 's', [], 'Ada')?.text).toBe('Add a /health route')
    expect(shownLine(p, 's', [entry({ byName: 'Bob' })], 'Ada')).toBeDefined()
    expect(shownLine(p, 's', [entry()], 'Ada')).toBeUndefined()
    // Drawing only: the record stays.
    expect(p.get('s')?.state).toBe('dispatched')
    const long = dispatched('y'.repeat(MAX_ENTRY_TEXT + 1))
    expect(shownLine(long, 's', [entry({ text: 'y'.repeat(MAX_ENTRY_TEXT) })], 'Ada')).toBeUndefined()
    // A line never dispatched is always drawn.
    const held = new PendingLines()
    held.put('s', 'Add a /health route', true)
    expect(shownLine(held, 's', [entry({ seq: 1 })], 'Ada')).toBeDefined()
    expect(shownLine(new PendingLines(), 's', [], 'Ada')).toBeUndefined()
  })
})
