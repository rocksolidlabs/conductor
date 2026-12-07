import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CONTROL_TOO_LARGE, encodeControl, encodeFrame, encodeJSONFrame, FrameType, MAX_CONTROL, MAX_SUBMIT, MAX_TRANSCRIPT, MAX_TRANSCRIPT_PAGE, parseJSON, STATE_FORMAT, stateAsk, TOO_LONG, type FileHeader, type FileResponse, type TranscriptMessage, type Welcome } from '../protocol'
import { ReplyError } from '../reply'
import { ANSWER_TIMEOUT_MS, BaseTransport, DECIDE_TIMEOUT_MS, LANE_READ_TIMEOUT_MS } from './base'
import { LaneError } from './decide'
import type { HelloAsk } from './types'

/** A transport whose wire is a list: what it sends is kept, and a test hands it frames from the other end. */
class TestTransport extends BaseTransport {
  sent: Uint8Array[] = []
  constructor() {
    super('ws')
    this.state.value = 'open'
  }
  connect(): Promise<Welcome> {
    return Promise.reject(new Error('not used'))
  }
  protected send(frame: Uint8Array<ArrayBuffer>): void {
    this.sent.push(frame)
  }
  close(): void {
    this.emitClose(1000, 'closed')
  }
  receive(frame: Uint8Array): void {
    this.handleFrame(frame)
  }
  /** The reqId of the n-th frame sent, a FILE_WRITE part or a file_get. */
  reqIdOf(n: number): string {
    const f = this.sent[n]!
    if (f[0] === FrameType.FileWrite) {
      const len = new DataView(f.buffer, f.byteOffset, f.byteLength).getUint32(9)
      return parseJSON<{ reqId: string }>(f.subarray(13, 13 + len))!.reqId
    }
    return parseJSON<{ reqId: string }>(f.subarray(1))!.reqId
  }
}

/** A FILE frame answering reqId: [type][8-byte reqId][uint32 headerLen][header]. */
function fileFrame(header: Partial<FileHeader> & { reqId: string }): Uint8Array {
  const hb = new TextEncoder().encode(JSON.stringify(header))
  const out = new Uint8Array(1 + 8 + 4 + hb.length)
  out[0] = FrameType.File
  out.set(new TextEncoder().encode(header.reqId).subarray(0, 8), 1)
  new DataView(out.buffer).setUint32(9, hb.length)
  out.set(hb, 13)
  return out
}

/** Where a promise stands, without waiting for it. */
function track<T>(p: Promise<T>): { value?: T; error?: Error } {
  const out: { value?: T; error?: Error } = {}
  p.then(
    (v) => (out.value = v),
    (e: Error) => (out.error = e),
  )
  return out
}

describe('BaseTransport.writeFile', () => {
  beforeEach(() => {
    // The transport's timers are the page's (window.setTimeout); in node the global stands for it.
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('does not give a save up after 20 s: it says it is slow, once, and takes the answer when it comes', async () => {
    const t = new TestTransport()
    const onSlow = vi.fn()
    const save = track(t.writeFile('a.txt', new TextEncoder().encode('hi'), { baseSha256: 'old', onSlow }))
    expect(t.sent).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(19_999)
    expect(onSlow).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(onSlow).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(5 * 60_000)
    expect(save).toEqual({})
    t.receive(fileFrame({ reqId: t.reqIdOf(0), path: '/w/a.txt', kind: 'written', sha256: 'new' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(save.value?.header).toMatchObject({ kind: 'written', sha256: 'new' })
    expect(onSlow).toHaveBeenCalledTimes(1)
  })

  it('a save answered in time is never called slow', async () => {
    const t = new TestTransport()
    const onSlow = vi.fn()
    const save = track(t.writeFile('a.txt', new TextEncoder().encode('hi'), { onSlow }))
    t.receive(fileFrame({ reqId: t.reqIdOf(0), path: '/w/a.txt', kind: 'error', error: { code: 'changed_on_disk', message: 'changed' } }))
    await vi.advanceTimersByTimeAsync(60_000)
    expect(save.value?.header.error?.code).toBe('changed_on_disk')
    expect(onSlow).not.toHaveBeenCalled()
  })

  it('a connection that closes ends a save still waiting', async () => {
    const t = new TestTransport()
    const save = track(t.writeFile('a.txt', new TextEncoder().encode('hi')))
    await vi.advanceTimersByTimeAsync(30_000)
    t.close()
    await vi.advanceTimersByTimeAsync(0)
    expect(save.error?.message).toBe('connection closed')
  })

  it('a save whose part the owner could not read is refused at once, sends nothing, and the next save goes', async () => {
    const t = new TestTransport()
    // A path of 4026 bytes: with the hash and the rest, the part's header passes 4 KiB.
    const long = '/w/' + 'd'.repeat(4023)
    const refused = track(t.writeFile(long, new TextEncoder().encode('hi'), { baseSha256: 'a'.repeat(64) }))
    await vi.advanceTimersByTimeAsync(0)
    expect(refused.error?.message).toBe('the path is too long to save from the editor')
    expect(t.sent).toHaveLength(0)
    const next = track(t.writeFile('a.txt', new TextEncoder().encode('hi'), { baseSha256: 'a'.repeat(64) }))
    expect(t.sent).toHaveLength(1)
    t.receive(fileFrame({ reqId: t.reqIdOf(0), path: '/w/a.txt', kind: 'written', sha256: 'new' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(next.value?.header.kind).toBe('written')
  })

  it('a save whose header fits 4 KiB is sent whole', async () => {
    const t = new TestTransport()
    track(t.writeFile('/w/' + 'd'.repeat(3800), new TextEncoder().encode('hi'), { baseSha256: 'a'.repeat(64) }))
    expect(t.sent).toHaveLength(1)
  })

  it('a file request still gives up after 20 s', async () => {
    const t = new TestTransport()
    const read = track<FileResponse>(t.requestFile('a.txt'))
    await vi.advanceTimersByTimeAsync(20_000)
    expect(read.error?.message).toBe('file request timed out')
  })
})

describe('BaseTransport.answer', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  /** A transport welcomed by an owner that takes answers (`answer`), or an older one. */
  function welcomed(answer: boolean): TestTransport {
    const t = new TestTransport()
    t.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, ...(answer ? { answer: true } : {}) }))
    return t
  }
  function sentControl(t: TestTransport, n: number): Record<string, unknown> {
    const f = t.sent[n]!
    expect(f[0]).toBe(FrameType.Control)
    return parseJSON<Record<string, unknown>>(f.subarray(1))!
  }

  it('names the question to an owner that takes answers, and settles true on its answer_ok', async () => {
    const t = welcomed(true)
    const seen = vi.fn()
    t.onControl(seen)
    const sent = track(t.answer({ question: '0123456789abcdef', input: 'y' }))
    const msg = sentControl(t, 0)
    expect(msg).toMatchObject({ t: 'answer', question: '0123456789abcdef', input: 'y' })
    expect(msg.text).toBeUndefined()
    t.receive(encodeControl({ t: 'answer_ok', requestId: msg.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(sent.value).toBe(true)
    // The word was the answer's own: the page's handlers never see it.
    expect(seen).not.toHaveBeenCalled()
  })

  it('a question answered already is refused with question_answered, the page told nothing else', async () => {
    const t = welcomed(true)
    const seen = vi.fn()
    t.onControl(seen)
    const line = track(t.answer({ question: 'q1', text: 'Postgres' }))
    const msg = sentControl(t, 0)
    expect(msg).toMatchObject({ t: 'answer', question: 'q1', text: 'Postgres' })
    t.receive(encodeControl({ t: 'error', code: 'question_answered', message: 'this question was already answered: nothing was sent', requestId: msg.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(line.error).toBeInstanceOf(ReplyError)
    expect((line.error as ReplyError).code).toBe('question_answered')
    expect(seen).not.toHaveBeenCalled()
    // An error naming no answer of this transport goes to the page as before.
    t.receive(encodeControl({ t: 'error', code: 'not_sent', message: 'x', requestId: 'chat-nonce' }))
    expect(seen).toHaveBeenCalledTimes(1)
  })

  it('to an older owner goes as keys or a submit and settles false at once', async () => {
    const old = welcomed(false)
    const keys = track(old.answer({ question: 'q1', input: 'y' }))
    const line = track(old.answer({ text: 'Postgres' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(keys.value).toBe(false)
    expect(line.value).toBe(false)
    expect(old.sent[0]![0]).toBe(FrameType.Input)
    expect(new TextDecoder().decode(old.sent[0]!.subarray(1))).toBe('y')
    expect(sentControl(old, 1)).toEqual({ t: 'submit', text: 'Postgres' })
  })

  it('to an owner that takes answers, a reply that names no question is not sent: unguarded keys could land on another', async () => {
    const t = welcomed(true)
    const plain = track(t.answer({ input: '1' }))
    const unnamed = track(t.answer({ question: 'not an id', text: 'Postgres' }))
    await vi.advanceTimersByTimeAsync(0)
    expect((plain.error as ReplyError).code).toBe('no_question')
    expect((unnamed.error as ReplyError).code).toBe('no_question')
    expect(t.sent).toHaveLength(0)
  })

  it('a connection that closes, or no word in time, ends the wait with a ReplyError; one not open refuses at once', async () => {
    const t = welcomed(true)
    const closed = track(t.answer({ question: 'q1', input: 'y' }))
    t.close()
    await vi.advanceTimersByTimeAsync(0)
    expect((closed.error as ReplyError).code).toBe('closed')
    const notOpen = track(t.answer({ question: 'q1', input: 'y' }))
    await vi.advanceTimersByTimeAsync(0)
    expect((notOpen.error as ReplyError).code).toBe('not_connected')
    const slow = welcomed(true)
    const late = track(slow.answer({ question: 'q1', input: 'y' }))
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS)
    expect((late.error as ReplyError).code).toBe('no_word')
  })
})

describe('BaseTransport.submitAcked (#322)', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })
  function welcomedBy(submitAck: boolean): TestTransport {
    const t = new TestTransport()
    t.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, answer: true, ...(submitAck ? { submitAck: true } : {}) }))
    return t
  }
  function control(t: TestTransport, n: number): Record<string, unknown> {
    const f = t.sent[n]!
    expect(f[0]).toBe(FrameType.Control)
    return parseJSON<Record<string, unknown>>(f.subarray(1))!
  }

  it('names its request and the guard to an owner that acknowledges, and settles true on submit_ok, which the page never sees', async () => {
    const t = welcomedBy(true)
    const seen = vi.fn()
    t.onControl(seen)
    const sent = track(t.submitAcked('looks good', { unlessWaiting: true }))
    const msg = control(t, 0)
    expect(msg).toMatchObject({ t: 'submit', text: 'looks good', unlessWaiting: true })
    expect(typeof msg.reqId).toBe('string')
    t.receive(encodeControl({ t: 'submit_ok', requestId: msg.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(sent.value).toBe(true)
    expect(seen).not.toHaveBeenCalled()
  })

  it('a refusal naming the request is a ReplyError with the owner’s code; no word in time is no_word', async () => {
    const t = welcomedBy(true)
    const held = track(t.submitAcked('x', { unlessWaiting: true }))
    const msg = control(t, 0)
    t.receive(encodeControl({ t: 'error', code: 'not_sent', message: 'the agent asks a question on its screen', requestId: msg.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(held.error).toBeInstanceOf(ReplyError)
    expect((held.error as ReplyError).code).toBe('not_sent')
    const late = track(t.submitAcked('y'))
    expect(control(t, 1).unlessWaiting).toBeUndefined()
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect((late.error as ReplyError).code).toBe('no_word')
  })

  it('untilClosed waits past ANSWER_TIMEOUT_MS: a late submit_ok settles it true, a late refusal with the owner\'s code', async () => {
    const t = welcomedBy(true)
    const ok = track(t.submitAcked('first', { expand: true, untilClosed: true }))
    const refused = track(t.submitAcked('second', { expand: true, untilClosed: true }))
    expect(control(t, 0)).toMatchObject({ t: 'submit', text: 'first', expand: true })
    expect(control(t, 0).untilClosed).toBeUndefined()
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS * 3)
    expect(ok).toEqual({})
    expect(refused).toEqual({})
    t.receive(encodeControl({ t: 'submit_ok', requestId: control(t, 0).reqId as string }))
    t.receive(encodeControl({ t: 'error', code: 'too_many_requests', message: 'Too many messages are waiting.', requestId: control(t, 1).reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(ok.value).toBe(true)
    expect((refused.error as ReplyError).code).toBe('too_many_requests')
  })

  it('untilClosed ends at the connection\'s end, closed; without it the wait still ends at ANSWER_TIMEOUT_MS', async () => {
    const t = welcomedBy(true)
    const held = track(t.submitAcked('first', { untilClosed: true }))
    const timed = track(t.submitAcked('second'))
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect((timed.error as ReplyError).code).toBe('no_word')
    expect(held).toEqual({})
    t.close()
    await vi.advanceTimersByTimeAsync(0)
    expect((held.error as ReplyError).code).toBe('closed')
  })

  it('entry asks wantEntry only of an owner whose welcome said submitEntry, and is handed submit_entry without settling the request', async () => {
    const t = new TestTransport()
    t.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, submitAck: true, submitEntry: true }))
    const seen = vi.fn()
    t.onControl(seen)
    const entries: number[] = []
    const sent = track(t.submitAcked('first', { expand: true, untilClosed: true, entry: (seq) => entries.push(seq) }))
    expect(control(t, 0)).toMatchObject({ t: 'submit', text: 'first', expand: true, wantEntry: true })
    const reqId = control(t, 0).reqId as string
    // Not as ruled, or for another request: dropped.
    t.receive(encodeControl({ t: 'submit_entry', reqId, seq: 0 }))
    t.receive(encodeControl({ t: 'submit_entry', reqId: 'other', seq: 3 }))
    t.receive(encodeControl({ t: 'submit_entry', reqId, seq: 9 }))
    await vi.advanceTimersByTimeAsync(0)
    expect(entries).toEqual([9])
    expect(sent).toEqual({})
    // The request's own word still settles it; a word after it, for a request that no longer waits, is dropped.
    t.receive(encodeControl({ t: 'submit_ok', requestId: reqId }))
    t.receive(encodeControl({ t: 'submit_entry', reqId, seq: 10 }))
    await vi.advanceTimersByTimeAsync(0)
    expect(sent.value).toBe(true)
    expect(entries).toEqual([9])
    // The page's other listeners never see it.
    expect(seen.mock.calls.some(([m]) => (m as { t: string }).t === 'submit_entry')).toBe(false)
    // Without entry, or to an owner whose welcome did not say submitEntry, nothing is asked.
    track(t.submitAcked('box'))
    expect(control(t, 1).wantEntry).toBeUndefined()
    const older = welcomedBy(true)
    track(older.submitAcked('first', { entry: () => {} }))
    expect(control(older, 0).wantEntry).toBeUndefined()
  })

  it('to an older owner goes as a plain submit and settles false at once', async () => {
    const old = welcomedBy(false)
    const sent = track(old.submitAcked('plain', { unlessWaiting: true }))
    await vi.advanceTimersByTimeAsync(0)
    expect(sent.value).toBe(false)
    expect(control(old, 0)).toEqual({ t: 'submit', text: 'plain' })
  })
})

// A line within MAX_SUBMIT can pass MAX_CONTROL once JSON encodes it (docs/protocol.md, Error codes): the transport measures the frame
// it builds and sends none past the owner's bound, refusing the line with the owner's words; a line that fits goes whole, as before.
describe('BaseTransport, a line past the control bound', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })
  /** A transport welcomed by an owner that takes answers and acknowledges submits, or an older one that does neither. */
  function welcomed(current: boolean): TestTransport {
    const t = new TestTransport()
    t.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, ...(current ? { answer: true, submitAck: true } : {}) }))
    return t
  }
  /** The worst lines MAX_SUBMIT permits: each character one JSON writes as six bytes, or as two. */
  const worst = ['\x01'.repeat(MAX_SUBMIT), '"'.repeat(MAX_SUBMIT), '\\'.repeat(MAX_SUBMIT), '\n'.repeat(MAX_SUBMIT)]

  it('refuses the worst line MAX_SUBMIT permits with the owner\'s words, nothing sent, through every way a line goes', async () => {
    for (const current of [true, false]) {
      for (const text of worst) {
        const t = welcomed(current)
        const acked = track(t.submitAcked(text, { unlessWaiting: true }))
        const answered = track(t.answer({ question: 'q1', text, reqId: 'a1' }))
        await vi.advanceTimersByTimeAsync(0)
        for (const r of [acked, answered]) {
          expect(r.error).toBeInstanceOf(ReplyError)
          expect(r.error).toMatchObject({ code: TOO_LONG, message: CONTROL_TOO_LARGE })
        }
        expect(t.submit(text)).toBe(false)
        expect(t.sent).toHaveLength(0)
      }
    }
  })

  it('says a reply has left the page as its frame is written, never for one refused before it left', async () => {
    for (const current of [true, false]) {
      const t = welcomed(current)
      const left = vi.fn()
      track(t.answer({ question: 'q1', text: '"'.repeat(MAX_SUBMIT) }, { sent: left }))
      expect(left).not.toHaveBeenCalled()
      track(t.answer({ question: 'q1', text: 'owner line' }, { sent: left }))
      expect(t.sent).toHaveLength(1)
      expect(left).toHaveBeenCalledTimes(1)
    }
  })

  it('sends a line that fits whole, as before, up to the last byte the bound holds', async () => {
    const t = welcomed(true)
    const line = 'x'.repeat(MAX_SUBMIT)
    track(t.submitAcked(line))
    track(t.answer({ question: 'q1', text: line }))
    expect(t.sent).toHaveLength(2)
    for (const f of t.sent) expect(parseJSON<{ text: string }>(f.subarray(1))!.text).toBe(line)
    // A plain submit is {"t":"submit","text":"…"}: 24 bytes and two a quotation mark, so 4084 of them fit and 4085 do not.
    const old = welcomed(false)
    const fits = '"'.repeat((MAX_CONTROL - 24) / 2)
    expect(old.submit(fits)).toBe(true)
    expect(old.sent[0]!.length - 1).toBe(MAX_CONTROL)
    expect(parseJSON<{ text: string }>(old.sent[0]!.subarray(1))!.text).toBe(fits)
    expect(old.submit(fits + '"')).toBe(false)
    expect(old.sent).toHaveLength(1)
  })
})

// A decision link's lane over the transport (docs/plans/decision-inbox.md, PR-7; docs/protocol.md, Decision links): reads as controls
// naming a reqId, settled by the DECISION frame naming it (fragmented by CHUNK on a data channel); a decide as a DECIDE frame,
// settled by decide_ok; a decide_refused naming either refuses it with the owner's code; and only to an owner whose welcome said
// decisions.
describe('BaseTransport, a decision link\'s lane', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })
  function welcomedBy(decisions: boolean): TestTransport {
    const t = new TestTransport()
    t.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: '', role: 'control', cols: 0, rows: 0, status: '', scrollbackBytes: 0, transport: 'ws', fileView: false, ...(decisions ? { decisions: true } : {}) }))
    return t
  }
  function sentJSON(t: TestTransport, n: number): { type: number; body: Record<string, unknown> } {
    const f = t.sent[n]!
    return { type: f[0]!, body: parseJSON<Record<string, unknown>>(f.subarray(1))! }
  }

  it('a read goes as a control naming its reqId and is settled by the DECISION frame naming it, whole or in chunks', async () => {
    const t = welcomedBy(true)
    expect(t.decisions).toBe(true)
    const list = track(t.laneRequest({ t: 'decisions_list' }))
    const read = track(t.laneRequest({ t: 'decision_read', ref: 'task:run-1/build' }))
    const a = sentJSON(t, 0)
    const b = sentJSON(t, 1)
    expect(a).toMatchObject({ type: FrameType.Control, body: { t: 'decisions_list' } })
    expect(b.body).toMatchObject({ t: 'decision_read', ref: 'task:run-1/build' })
    expect(a.body.reqId).not.toBe(b.body.reqId)
    // The second's reply first: each settles its own.
    t.receive(encodeJSONFrame(FrameType.Decision, { reqId: b.body.reqId, item: { ref: 'task:run-1/build' } }))
    await vi.advanceTimersByTimeAsync(0)
    expect(read.value).toMatchObject({ item: { ref: 'task:run-1/build' } })
    expect(list).toEqual({})
    // The first's reply in two chunks, as a data channel carries a frame past its message size.
    const whole = encodeJSONFrame(FrameType.Decision, { reqId: a.body.reqId, list: { items: [], total: 0, at: 'now' } })
    const half = Math.floor(whole.length / 2)
    for (const [off, part] of [
      [0, whole.subarray(0, half)],
      [half, whole.subarray(half)],
    ] as const) {
      const c = new Uint8Array(1 + 10 + part.length)
      c[0] = FrameType.Chunk
      const v = new DataView(c.buffer)
      v.setUint16(1, 7)
      v.setUint32(3, whole.length)
      v.setUint32(7, off)
      c.set(part, 11)
      t.receive(c)
    }
    await vi.advanceTimersByTimeAsync(0)
    expect(list.value).toMatchObject({ list: { total: 0 } })
  })

  it('a decide goes as a DECIDE frame, a line of any permitted text whole, and is settled by its decide_ok, which goes no further', async () => {
    const t = welcomedBy(true)
    const seen = vi.fn()
    t.onControl(seen)
    const text = '"'.repeat(MAX_SUBMIT)
    const ok = track(t.decide({ ref: 'question:s/q', action: 'answer', revision: 'q', text, opId: 'op-1' }))
    const d = sentJSON(t, 0)
    expect(d.type).toBe(FrameType.Decide)
    expect(d.body).toMatchObject({ ref: 'question:s/q', action: 'answer', revision: 'q', opId: 'op-1' })
    expect(d.body.text).toBe(text)
    t.receive(encodeControl({ t: 'decide_ok', reqId: d.body.reqId as string, ref: 'question:s/q', receipt: 'q', repeat: true }))
    await vi.advanceTimersByTimeAsync(0)
    expect(ok.value).toMatchObject({ receipt: 'q', repeat: true })
    expect(seen).not.toHaveBeenCalled()
    // decisions_changed is the page's: it goes on to the listeners.
    t.receive(encodeControl({ t: 'decisions_changed', seq: 3 }))
    expect(seen).toHaveBeenCalledWith({ t: 'decisions_changed', seq: 3 })
  })

  it('a decide_refused naming a request refuses it with the owner\'s code, its words and its kept receipt', async () => {
    const t = welcomedBy(true)
    const done = track(t.decide({ ref: 'task:r/build', action: 'retry', revision: '12', opId: 'op-2' }))
    const read = track(t.laneRequest({ t: 'decision_evidence', ref: 'task:r/build', evidence: 'ticket:CND-1' }))
    t.receive(encodeControl({ t: 'decide_refused', reqId: sentJSON(t, 0).body.reqId as string, code: 'stale_revision', message: 'the run moved on', ref: 'task:r/build', receipt: 'op-2' }))
    t.receive(encodeControl({ t: 'decide_refused', reqId: sentJSON(t, 1).body.reqId as string, code: 'unsupported', message: 'open it on the desktop or the LAN' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(done.error).toBeInstanceOf(LaneError)
    expect(done.error).toMatchObject({ code: 'stale_revision', message: 'the run moved on', extra: { ref: 'task:r/build', receipt: 'op-2' } })
    expect(read.error).toMatchObject({ code: 'unsupported' })
  })

  it('nothing is sent to an owner whose welcome did not say decisions, nor past the bounds; a close or no reply in time ends the wait', async () => {
    const old = welcomedBy(false)
    expect(old.decisions).toBe(false)
    const refused = track(old.laneRequest({ t: 'decisions_list' }))
    const notSent = track(old.decide({ ref: 'r', action: 'retry', revision: '1', opId: 'x' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(refused.error).toMatchObject({ code: 'not_sent' })
    expect(notSent.error).toMatchObject({ code: 'not_sent' })
    expect(old.sent).toHaveLength(0)

    const t = welcomedBy(true)
    const big = track(t.laneRequest({ t: 'decision_read', ref: 'r'.repeat(513) }))
    const badOp = track(t.decide({ ref: 'r', action: 'retry', revision: '1', opId: 'not an op id' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(big.error).toMatchObject({ code: 'invalid' })
    expect(badOp.error).toMatchObject({ code: 'invalid' })
    expect(t.sent).toHaveLength(0)

    const slow = track(t.laneRequest({ t: 'decisions_list' }))
    const act = track(t.decide({ ref: 'r', action: 'retry', revision: '1', opId: 'op-3' }))
    await vi.advanceTimersByTimeAsync(LANE_READ_TIMEOUT_MS + 1)
    expect(slow.error).toMatchObject({ code: 'no_word' })
    expect(act).toEqual({})
    t.close()
    await vi.advanceTimersByTimeAsync(0)
    expect(act.error).toMatchObject({ code: 'closed' })
    expect(DECIDE_TIMEOUT_MS).toBeGreaterThan(LANE_READ_TIMEOUT_MS)
  })
})

describe('BaseTransport chat (TRANSCRIPT)', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  /** A transport that says whether it took a frame, and what its listeners heard. */
  class ChatTransport extends TestTransport {
    heard: TranscriptMessage[] = []
    constructor() {
      super()
      this.onTranscript((m) => this.heard.push(m))
    }
    take(frame: Uint8Array): boolean {
      return this.handleFrame(frame)
    }
    hello(): Record<string, unknown> {
      return parseJSON<Record<string, unknown>>(this.helloFrame({ cols: 0, rows: 0 }).subarray(1))!
    }
  }
  const entry = (seq: number, mark: number, text = 'words') => ({ seq, mark, rev: 0, at: '2026-11-24T12:00:00.000Z', kind: 'text', turn: 1, text })
  const chatWelcome = (t: ChatTransport) =>
    t.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 0, rows: 0, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, way: 'protocol', interrupt: true, transcript: { first: 1, last: 9, mark: 12 } }))
  /** CHUNK frames of frame, as a host fragments one over a data channel: [uint16 msgId][uint32 total][uint32 offset][data]. */
  function chunks(frame: Uint8Array, id: number, size = 32 * 1024): Uint8Array[] {
    const out: Uint8Array[] = []
    for (let off = 0; off < frame.length; off += size) {
      const data = frame.subarray(off, Math.min(off + size, frame.length))
      const c = new Uint8Array(11 + data.length)
      c[0] = FrameType.Chunk
      const v = new DataView(c.buffer)
      v.setUint16(1, id)
      v.setUint32(3, frame.length)
      v.setUint32(7, off)
      c.set(data, 11)
      out.push(c)
    }
    return out
  }

  it('transcriptFrameDispatched: a TRANSCRIPT frame reaches onTranscript, its mark kept for the next hello; an unknown type is still dropped', () => {
    const t = new ChatTransport()
    expect(t.hello().transcriptAfter).toBeUndefined()
    expect(t.take(encodeJSONFrame(FrameType.Transcript, { t: 'entry', entry: entry(4, 7) }))).toBe(true)
    expect(t.take(encodeJSONFrame(FrameType.Transcript, { t: 'page', entries: [entry(5, 9), entry(6, 8)], first: 1, last: 6 }))).toBe(true)
    expect(t.heard.map((m) => m.t)).toEqual(['entry', 'page'])
    expect(t.hello().transcriptAfter).toBe(9)
    // A replay that left changes out moves no mark: the page pages back first.
    t.take(encodeJSONFrame(FrameType.Transcript, { t: 'page', entries: [entry(40, 50)], first: 1, last: 40, more: true }))
    expect(t.hello().transcriptAfter).toBe(9)
    // Past its bound, or not a message of the three: taken, heard by nobody.
    t.take(encodeJSONFrame(FrameType.Transcript, { t: 'later', x: 1 }))
    t.take(encodeFrame(FrameType.Transcript, new Uint8Array(MAX_TRANSCRIPT + 1).fill(0x20)))
    expect(t.heard).toHaveLength(3)
    expect(t.take(encodeFrame(0x0c, new Uint8Array([1, 2])))).toBe(false)
    expect(t.heard).toHaveLength(3)
  })

  it('transcriptChunked: a TRANSCRIPT frame past a data channel message, in chunks, is heard once whole', () => {
    const t = new ChatTransport()
    const entries = Array.from({ length: 20 }, (_, i) => entry(i + 1, i + 1, 'x'.repeat(4000)))
    const frame = encodeJSONFrame(FrameType.Transcript, { t: 'page', entries, first: 1, last: 20 })
    expect(frame.length).toBeGreaterThan(2 * 32 * 1024)
    const parts = chunks(frame, 7)
    for (const c of parts.slice(0, -1)) t.take(c)
    expect(t.heard).toHaveLength(0)
    t.take(parts[parts.length - 1]!)
    expect(t.heard).toHaveLength(1)
    expect(t.heard[0]).toMatchObject({ t: 'page', last: 20 })
    expect((t.heard[0] as { entries: unknown[] }).entries).toHaveLength(20)
  })

  it('a read names its reqId and is settled by the reply naming it, a part with its bytes, or by an error naming it; the replies are not heard', async () => {
    const t = new ChatTransport()
    chatWelcome(t)
    const page = track(t.transcriptGet({ before: 5, limit: 2 }))
    const part = track(t.transcriptGet({ part: { seq: 3, name: 'output' } }))
    const gone = track(t.transcriptGet({ after: 1 }))
    const ids = [1, 2, 3].map((n) => parseJSON<{ t: string; reqId: string; before?: number }>(t.sent[n - 1]!.subarray(1))!)
    expect(ids[0]).toMatchObject({ t: 'transcript_get', before: 5, limit: 2 })
    t.receive(encodeJSONFrame(FrameType.Transcript, { t: 'page', reqId: ids[0]!.reqId, entries: [entry(3, 3), entry(4, 4)], first: 1, last: 9, more: true }))
    t.receive(encodeJSONFrame(FrameType.Transcript, { t: 'part', reqId: ids[1]!.reqId, seq: 3, name: 'output', offset: 0, total: 2, kept: 2, data: btoa('ok') }))
    t.receive(encodeControl({ t: 'error', code: 'transcript_gone', message: 'That part of the chat is no longer kept.', requestId: ids[2]!.reqId }))
    await vi.advanceTimersByTimeAsync(0)
    expect(page.value).toMatchObject({ t: 'page', more: true })
    expect(new TextDecoder().decode((part.value as { bytes: Uint8Array }).bytes)).toBe('ok')
    expect(gone.error).toMatchObject({ code: 'transcript_gone' })
    expect(t.heard).toHaveLength(0)
    const bad = track(t.transcriptGet({ limit: MAX_TRANSCRIPT_PAGE + 1 }))
    await vi.advanceTimersByTimeAsync(0)
    expect(bad.error).toMatchObject({ code: 'invalid' })
    expect(t.sent).toHaveLength(3)
  })

  it('a part whose data is not base64 settles its read with bad_frame, never leaving it waiting', async () => {
    const t = new ChatTransport()
    chatWelcome(t)
    const part = track(t.transcriptGet({ part: { seq: 3, name: 'output' } }))
    const reqId = parseJSON<{ reqId: string }>(t.sent[0]!.subarray(1))!.reqId
    t.receive(encodeJSONFrame(FrameType.Transcript, { t: 'part', reqId, seq: 3, name: 'output', offset: 0, total: 2, kept: 2, data: 'not base64!' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(part.error).toBeInstanceOf(ReplyError)
    expect(part.error).toMatchObject({ code: 'bad_frame' })
    // Its place is free for the next read.
    const next = track(t.transcriptGet({ after: 1 }))
    const id2 = parseJSON<{ reqId: string }>(t.sent[1]!.subarray(1))!.reqId
    t.receive(encodeJSONFrame(FrameType.Transcript, { t: 'page', reqId: id2, entries: [], first: 0, last: 0 }))
    await vi.advanceTimersByTimeAsync(0)
    expect(next.value).toMatchObject({ t: 'page' })
  })

  it('Stop goes to an owner whose welcome said interrupt, settled by interrupt_ok or the error naming it; never to another', async () => {
    const term = new ChatTransport()
    term.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true }))
    const refused = track(term.interrupt())
    await vi.advanceTimersByTimeAsync(0)
    expect(refused.error).toMatchObject({ code: 'not_protocol' })
    expect(term.sent).toHaveLength(0)
    const t = new ChatTransport()
    chatWelcome(t)
    const ok = track(t.interrupt())
    const noTurn = track(t.interrupt())
    const [a, b] = [0, 1].map((n) => parseJSON<{ t: string; reqId: string }>(t.sent[n]!.subarray(1))!)
    expect(a!.t).toBe('interrupt')
    t.receive(encodeControl({ t: 'interrupt_ok', requestId: a!.reqId }))
    t.receive(encodeControl({ t: 'error', code: 'no_turn', message: 'The agent is not working on anything.', requestId: b!.reqId }))
    await vi.advanceTimersByTimeAsync(0)
    expect(ok.value).toBe(true)
    expect(noTurn.error).toMatchObject({ code: 'no_turn' })
  })
})

describe('BaseTransport.submitAcked, a line for the agent to expand (UX3 R10)', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('submitCarriesExpandOnlyWhenAsked: the frame says expand only for a caller that asks, and never to an older owner', async () => {
    const t = new TestTransport()
    t.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, answer: true, submitAck: true }))
    track(t.submitAcked('/compact', { expand: true }))
    track(t.submitAcked('as written'))
    track(t.submitAcked('as written too', { expand: false }))
    const frames = t.sent.map((f) => parseJSON<Record<string, unknown>>(f.subarray(1))!)
    expect(frames[0]).toMatchObject({ t: 'submit', text: '/compact', expand: true })
    expect('expand' in frames[1]!).toBe(false)
    expect('expand' in frames[2]!).toBe(false)
    const old = new TestTransport()
    old.receive(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true }))
    track(old.submitAcked('/compact', { expand: true }))
    expect(parseJSON<Record<string, unknown>>(old.sent[0]!.subarray(1))).toEqual({ t: 'submit', text: '/compact' })
  })
})

// The hello's ask for the terminal's state (issue 1228): carried as asked, its two fields alone; absent when not asked, so that the
// hello is the one it always was.
describe('the hello asks for a state', () => {
  class HelloTransport extends TestTransport {
    hello(h: HelloAsk): Record<string, unknown> {
      return parseJSON<Record<string, unknown>>(this.helloFrame(h).subarray(1))!
    }
  }

  it('carries the state asked, and nothing when none is', () => {
    const t = new HelloTransport()
    expect(t.hello({ cols: 80, rows: 24 })).toEqual({ t: 'hello', proto: 1, cols: 80, rows: 24, client: 'web/1' })
    expect(t.hello({ cols: 0, rows: 0, state: stateAsk(5000) })).toEqual({ t: 'hello', proto: 1, cols: 0, rows: 0, client: 'web/1', state: { format: STATE_FORMAT, lines: 5000 } })
    const extra = { ...stateAsk(1000), more: 'words' } as unknown as ReturnType<typeof stateAsk>
    expect(t.hello({ cols: 90, rows: 30, state: extra }).state).toEqual({ format: STATE_FORMAT, lines: 1000 })
  })
})
