import { describe, expect, it } from 'vitest'
import { messageRefusal, PendingLines, pendingStep, returnLine, sendOutcome, shownLine, waitingTask, type PendingView } from './pendingLine'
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

describe('sawEntry, entryShown and shownLine: the row gives way to the entry the owner names, once it is drawn, and to nothing else', () => {
  it('a dispatched line\'s row is drawn until the named entry is among the page\'s entries, then never again; the record stays until its word', () => {
    const p = new PendingLines()
    p.put('s', 'Add a route', true)
    expect(shownLine(p, 's', [])?.state).toBe('pending')
    // A line never dispatched has no entry to be named.
    p.sawEntry('s', 9)
    expect(shownLine(p, 's', [{ seq: 9 }])?.state).toBe('pending')
    p.dispatch('s', 4)
    p.sawEntry('s', 9)
    expect(p.get('s')).toMatchObject({ state: 'dispatched', entry: 9 })
    // Named, not yet on the page: drawn; another entry hides nothing.
    expect(shownLine(p, 's', [{ seq: 8 }])?.state).toBe('dispatched')
    expect(shownLine(p, 's', [{ seq: 8 }, { seq: 9 }])).toBeUndefined()
    // Once drawn and remembered, gone for good, whatever the page holds.
    p.entryShown('s')
    expect(shownLine(p, 's', [])).toBeUndefined()
    // A second word changes nothing; uncertain later, still gone; a refusal still returns the text.
    p.sawEntry('s', 11)
    p.settle('s', 'uncertain')
    expect(p.get('s')).toMatchObject({ state: 'uncertain', entry: 9, entryDrawn: true })
    expect(p.settle('s', 'refused', 'Too many messages are waiting.')).toMatchObject({ text: 'Add a route' })
    expect(p.get('s')).toBeUndefined()
  })
  it('entryShown does nothing before a word names an entry; an unnamed line is drawn until its word', () => {
    const p = new PendingLines()
    p.put('s', 'Add a route', true)
    p.dispatch('s', 0)
    p.entryShown('s')
    p.settle('s', 'uncertain')
    expect(shownLine(p, 's', [{ seq: 1 }, { seq: 2 }])?.state).toBe('uncertain')
    p.settle('s', 'sent')
    expect(shownLine(p, 's', [])).toBeUndefined()
  })
})

describe('waitingTask: the task drawn under the line while the agent\'s own program asks first', () => {
  it('is the line never sent, while the line shows; nothing once it is sent, back in the box, or the line gone', () => {
    const p = new PendingLines()
    expect(waitingTask(p, 's', true)).toBeUndefined()
    p.put('s', 'Rename the billing job.', true)
    expect(waitingTask(p, 's', true)).toBe('Rename the billing job.')
    expect(waitingTask(p, 's', false)).toBeUndefined()
    expect(waitingTask(p, 'other', true)).toBeUndefined()
    p.dispatch('s', 0)
    expect(waitingTask(p, 's', true)).toBeUndefined()
    p.settle('s', 'uncertain')
    expect(waitingTask(p, 's', true)).toBeUndefined()
    p.put('t', 'Add a route', false)
    p.takeBack('t')
    expect(waitingTask(p, 't', true)).toBeUndefined()
  })
})

describe('the task left by a session that ended while it opened', () => {
  it('a line never sent is left once, for the Launch dialog: the second take is nothing', () => {
    const p = new PendingLines()
    expect(p.takeLeft()).toBeUndefined()
    p.put('s', 'Rename the billing job.', true)
    expect(p.leave('s')).toMatchObject({ text: 'Rename the billing job.' })
    expect(p.get('s')).toBeUndefined()
    expect(p.takeLeft()).toEqual({ text: 'Rename the billing job.', own: true })
    expect(p.takeLeft()).toBeUndefined()
    // The last one left alone; a line not the person's own stays so.
    p.put('a', 'first', true)
    p.put('b', 'second', false)
    p.leave('a')
    p.leave('b')
    expect(p.takeLeft()).toEqual({ text: 'second', own: false })
    expect(p.takeLeft()).toBeUndefined()
  })
  it('a line that may have been delivered is never left: dispatched, unconfirmed, sent', () => {
    const p = new PendingLines()
    p.put('s', 'Add a route', true)
    p.dispatch('s', 0)
    expect(p.leave('s')).toBeNull()
    p.settle('s', 'uncertain')
    expect(p.leave('s')).toBeNull()
    p.keep([])
    expect(p.takeLeft()).toBeUndefined()
    p.put('t', 'Add a route', true)
    p.dispatch('t', 0)
    p.settle('t', 'sent')
    expect(p.leave('t')).toBeNull()
    expect(p.takeLeft()).toBeUndefined()
  })
  it('a session gone from the list while it opened leaves its line never sent; one still listed leaves nothing', () => {
    const p = new PendingLines()
    p.put('s', 'Rename the billing job.', true)
    p.put('t', 'Add a route', true)
    p.keep(['s', 't'])
    expect(p.takeLeft()).toBeUndefined()
    p.keep(['t'])
    expect(p.takeLeft()).toEqual({ text: 'Rename the billing job.', own: true })
    expect(p.get('t')?.state).toBe('pending')
  })
})

describe("forget: the window's credentials changed", () => {
  it('every line, word, mark, wish and kept task goes, and the era moves on; a list emptied after it makes nothing recoverable', () => {
    const p = new PendingLines()
    p.keep(['s', 'e', 'w'])
    p.open('s')
    p.wantCursor('w')
    p.put('s', 'Rename the billing job.', true)
    p.put('e', 'Add a route', true)
    p.leave('e')
    p.put('w', 'refused line', true)
    p.dispatch('w', 0)
    p.settle('w', 'refused', 'Too many messages are waiting.')
    const era = p.era
    p.forget()
    expect(p.era).toBe(era + 1)
    p.keep([])
    expect(p.takeLeft()).toBeUndefined()
    expect(p.get('s')).toBeUndefined()
    expect(p.opening('s')).toBe(false)
    expect(p.takeCursor('w')).toBe(false)
    expect(p.said('w')).toBe('')
  })
})

describe('ended: the list says the sessions have ended', () => {
  it('leaves a line never sent; a dispatched or unconfirmed one stays and is never left', () => {
    const p = new PendingLines()
    p.put('s', 'Rename the billing job.', true)
    p.put('t', 'Add a route', true)
    p.dispatch('t', 0)
    p.ended(['t'])
    expect(p.takeLeft()).toBeUndefined()
    p.settle('t', 'uncertain')
    p.ended(['t', 'none'])
    expect(p.takeLeft()).toBeUndefined()
    p.ended(['s'])
    expect(p.takeLeft()).toEqual({ text: 'Rename the billing job.', own: true })
    expect(p.get('t')?.state).toBe('uncertain')
  })
})
