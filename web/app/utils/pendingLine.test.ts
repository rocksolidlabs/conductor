import { describe, expect, it } from 'vitest'
import { messageRefusal, ownEntry, PendingLines, pendingStep, returnLine, sendOutcome, storedLine, wholeLine, type PendingView } from './pendingLine'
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
  it('no word in time: uncertain, kept drawn, never dispatched again, retired by its entry', () => {
    const p = new PendingLines()
    p.put('s', 'x', true)
    p.dispatch('s', 0)
    expect(p.settle('s', 'uncertain')).toBeNull()
    expect(p.get('s')?.state).toBe('uncertain')
    expect(p.dispatch('s', 0)).toBeNull()
    expect(p.holds('s')).toBe(false)
    p.retire('s')
    expect(p.get('s')).toBeUndefined()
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
  it('a line never dispatched is neither settled nor retired: only taken back', () => {
    const p = new PendingLines()
    p.put('s', 'x', false)
    expect(p.settle('s', 'refused', 'no')).toBeNull()
    p.retire('s')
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

describe('wholeLine: the text only the line\'s own entry can hold', () => {
  it('is the stored line while it is shorter than any line the server cut, and none from there', () => {
    // The server cuts a longer line at MAX_ENTRY_TEXT bytes, back to a character's start: 4,093 bytes and more may be a cut line.
    expect(wholeLine('x'.repeat(MAX_ENTRY_TEXT - 4))).toBe('x'.repeat(MAX_ENTRY_TEXT - 4))
    expect(wholeLine('x'.repeat(MAX_ENTRY_TEXT - 3))).toBeNull()
    expect(wholeLine('x'.repeat(MAX_ENTRY_TEXT))).toBeNull()
    expect(wholeLine('x'.repeat(MAX_ENTRY_TEXT + 1))).toBeNull()
    expect(wholeLine(`${String.fromCharCode(0xfeff)}${'y'.repeat(MAX_ENTRY_TEXT)}`)).toBeNull()
    // Measured as stored: white space trimmed first, bytes counted in UTF-8.
    expect(wholeLine(`Add a route\n${' '.repeat(MAX_ENTRY_TEXT)}`)).toBe('Add a route')
    expect(wholeLine(String.fromCharCode(0xe9).repeat((MAX_ENTRY_TEXT - 4) / 2))).not.toBeNull()
    expect(wholeLine(String.fromCharCode(0xe9).repeat((MAX_ENTRY_TEXT - 2) / 2))).toBeNull()
  })
})

describe('ownEntry: an entry is the line\'s own only where its text and signer say so', () => {
  const line = { text: 'Add a /health route\n', after: 4 }
  const entry = (o: Partial<{ seq: number; text: string; by: 'person' | 'conductor'; byName: string; kind: 'prompt' | 'text' }> = {}) => ({ kind: 'prompt' as const, seq: 5, text: 'Add a /health route', by: 'person' as const, byName: 'Ada', ...o })
  it('a person\'s prompt after the dispatch, the line whole as stored, signed by this window\'s person', () => {
    expect(ownEntry(entry(), line, 'Ada')).toBe(true)
    expect(ownEntry(entry({ seq: 4 }), line, 'Ada')).toBe(false)
    expect(ownEntry(entry({ kind: 'text' }), line, 'Ada')).toBe(false)
    expect(ownEntry(entry({ text: 'Add a /health route too' }), line, 'Ada')).toBe(false)
  })
  it('an equal text signed by another person, or written by Conductor, is not this window\'s', () => {
    expect(ownEntry(entry({ byName: 'Bob' }), line, 'Ada')).toBe(false)
    expect(ownEntry(entry({ by: 'conductor' }), line, 'Ada')).toBe(false)
    // Where the page has no name of its own, the text rule alone.
    expect(ownEntry(entry({ byName: 'Bob' }), line, '')).toBe(true)
  })
  it('a line too long to be told by its text is never its entry\'s, whoever signed it', () => {
    const long = { text: 'y'.repeat(MAX_ENTRY_TEXT + 1), after: 4 }
    expect(ownEntry(entry({ text: 'y'.repeat(MAX_ENTRY_TEXT) }), long, 'Ada')).toBe(false)
    expect(ownEntry(entry({ text: 'y'.repeat(MAX_ENTRY_TEXT + 1) }), long, 'Ada')).toBe(false)
  })
})
