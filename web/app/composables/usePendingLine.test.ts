import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, reactive, ref, shallowRef } from 'vue'
import { usePendingLine } from './usePendingLine'
import type { SessionConnection } from './useSessionConnection'
import { encodeControl, FrameType, parseJSON, type TranscriptEntry, type Welcome } from '~/utils/protocol'
import { MAX_ENTRY_TEXT } from '~/utils/transcript'
import { PendingLines, sendChatLine, shownLine } from '~/utils/pendingLine'
import { OwnLines, RowDrafts } from '~/utils/rowDrafts'
import { ANSWER_TIMEOUT_MS, BaseTransport } from '~/utils/transport/base'

// What sends a session's first line (the opening in Chat), with the transport's own acknowledgement and its timeout: sent by itself
// once, only at the chat's ready way and only for the agent to expand, back to the box otherwise, never into a terminal.

/** A transport whose wire is a list, welcomed by an owner that acknowledges submits and, unless told otherwise, names their entries. */
class Wire extends BaseTransport {
  sent: Uint8Array[] = []
  constructor(submitEntry = true) {
    super('ws')
    this.state.value = 'open'
    this.handleFrame(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, submitAck: true, ...(submitEntry ? { submitEntry: true } : {}) }))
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
  /** The control messages the page sent. */
  controls(): Array<Record<string, unknown>> {
    return this.sent.filter((f) => f[0] === FrameType.Control).map((f) => parseJSON<Record<string, unknown>>(f.subarray(1))!)
  }
  /** Bytes written to the terminal (INPUT frames). */
  inputs(): number {
    return this.sent.filter((f) => f[0] === FrameType.Input).length
  }
}

/** The connection as the driver reads it: the session's way and opening, the server's expand, the transcript, the sender. */
function rig(o: { own?: boolean; mayWrite?: boolean; text?: string; submitEntry?: boolean; lines?: PendingLines } = {}) {
  const ended = ref(false)
  const wire = new Wire(o.submitEntry ?? true)
  const entries = shallowRef<TranscriptEntry[]>([])
  const conn = {
    welcome: shallowRef<Welcome | undefined>({ t: 'welcome' } as Welcome),
    way: ref<'terminal' | 'protocol'>('terminal'),
    moving: ref(false),
    opens: ref(true),
    opensShown: ref(false),
    expand: ref(false),
    transcript: { list: () => entries.value },
    transcriptVersion: ref(0),
    submitAcked: (text: string, opts?: { expand?: boolean; untilClosed?: boolean; entry?: (seq: number) => void }) => wire.submitAcked(text, opts ?? {}),
    sendInput: (data: Uint8Array) => (wire.sendInput(data), true),
  }
  const lines = o.lines ?? (reactive(new PendingLines()) as PendingLines)
  const drafts = reactive(new RowDrafts()) as RowDrafts
  const own = reactive(new OwnLines()) as OwnLines
  if (!o.lines) lines.put('s', o.text ?? 'Add a /health route', o.own ?? true)
  const scope = effectScope()
  scope.run(() => usePendingLine(conn as unknown as SessionConnection, { lines, key: () => 's', mayWrite: () => o.mayWrite ?? true, drafts, own, ended: () => ended.value }))
  /** The move to the chat completed, as the operator's own chat connection is told it (`expand` with it). */
  async function chatReady(expand = true) {
    conn.way.value = 'protocol'
    conn.opens.value = false
    conn.moving.value = false
    conn.expand.value = expand
    await nextTick()
  }
  function entry(seq: number, text: string, byName = 'Ada', by: 'person' | 'conductor' = 'person') {
    entries.value = [...entries.value, { seq, mark: seq, rev: 1, at: '', kind: 'prompt', turn: 1, by, byName, text, state: 'sent' }]
    conn.transcriptVersion.value++
  }
  /** The line's row as the chat draws it (shownLine), beside the page's entries. */
  const shown = () => shownLine(lines, 's', entries.value)
  /** How many times the chat draws text: its own row, and every prompt entry holding it. */
  const drawn = (text: string) => (shown()?.text === text ? 1 : 0) + entries.value.filter((e) => e.kind === 'prompt' && e.text === text).length
  /** The owner's submit_entry for the first submit sent, naming the entry seq. */
  function namesEntry(seq: number) {
    wire.receive(encodeControl({ t: 'submit_entry', reqId: wire.controls()[0]!.reqId as string, seq }))
  }
  /** The owner's own word on the first submit sent. */
  function acked() {
    wire.receive(encodeControl({ t: 'submit_ok', requestId: wire.controls()[0]!.reqId as string }))
  }
  return { wire, conn, lines, drafts, own, scope, chatReady, entry, ended, shown, drawn, namesEntry, acked, entries }
}

describe('usePendingLine', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('waits while the session opens, its terminal shown, and while the move to the chat runs: nothing sent, nothing typed', async () => {
    const r = rig()
    await nextTick()
    r.conn.opensShown.value = true
    await nextTick()
    r.conn.moving.value = true
    await nextTick()
    r.conn.way.value = 'protocol'
    r.conn.opens.value = false
    r.conn.expand.value = true
    await nextTick()
    expect(r.wire.sent).toHaveLength(0)
    expect(r.lines.holds('s')).toBe(true)
    r.scope.stop()
  })

  it('sends itself once the move completed, once, for the agent to expand; acknowledged, its row retires', async () => {
    const r = rig()
    await r.chatReady()
    const sent = r.wire.controls()
    expect(sent).toHaveLength(1)
    expect(sent[0]).toMatchObject({ t: 'submit', text: 'Add a /health route', expand: true })
    expect(r.wire.inputs()).toBe(0)
    expect(r.lines.get('s')?.state).toBe('dispatched')
    // Whatever the connection says next (a way message again, a reconnect's welcome), it is never sent a second time.
    r.conn.moving.value = true
    await nextTick()
    r.conn.moving.value = false
    r.conn.welcome.value = { t: 'welcome' } as Welcome
    await nextTick()
    expect(r.wire.controls()).toHaveLength(1)
    r.wire.receive(encodeControl({ t: 'submit_ok', requestId: sent[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    r.scope.stop()
  })

  it('word, then entry: the row gives way in the step that draws the entry, one row at every step; the record stays until its word', async () => {
    const r = rig()
    const task = 'Add a /health route'
    await r.chatReady()
    expect(r.wire.controls()[0]).toMatchObject({ t: 'submit', expand: true, wantEntry: true })
    expect(r.drawn(task)).toBe(1)
    // An entry with the same text and the same signer, and no word: the row stays.
    r.entry(4, task)
    await nextTick()
    expect(r.shown()?.state).toBe('dispatched')
    r.entries.value = []
    // The owner's word comes first: nothing is hidden yet.
    r.namesEntry(5)
    await nextTick()
    expect(r.lines.get('s')?.entry).toBe(5)
    expect(r.drawn(task)).toBe(1)
    expect(r.shown()?.state).toBe('dispatched')
    // The entry: drawn, and the row gone, in the same step.
    r.entry(5, task)
    expect(r.drawn(task)).toBe(1)
    expect(r.shown()).toBeUndefined()
    await nextTick()
    expect(r.lines.get('s')).toMatchObject({ state: 'dispatched', entry: 5, entryDrawn: true })
    r.acked()
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drawn(task)).toBe(1)
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('entry, then word: the row goes at the word', async () => {
    const r = rig()
    await r.chatReady()
    r.entry(5, 'Add a /health route')
    await nextTick()
    expect(r.shown()?.state).toBe('dispatched')
    r.namesEntry(5)
    await nextTick()
    expect(r.shown()).toBeUndefined()
    expect(r.drawn('Add a /health route')).toBe(1)
    r.scope.stop()
  })

  it('the word, then the connection ends before the entry: the entry in the new connection\'s reading takes the row\'s place', async () => {
    const r = rig()
    await r.chatReady()
    r.namesEntry(5)
    await nextTick()
    r.wire.close()
    await vi.advanceTimersByTimeAsync(0)
    expect(r.shown()).toMatchObject({ state: 'uncertain', entry: 5 })
    r.conn.welcome.value = undefined
    await nextTick()
    r.conn.welcome.value = { t: 'welcome' } as Welcome
    await nextTick()
    // The new connection's reading holds the entry (a page read back, not the live entry frame).
    r.entry(5, 'Add a /health route')
    expect(r.shown()).toBeUndefined()
    expect(r.drawn('Add a /health route')).toBe(1)
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('no word in time: drawn unconfirmed, never sent again; an entry alone changes nothing; a late submit_entry for it stops the row', async () => {
    const r = rig()
    await r.chatReady()
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.shown()?.state).toBe('uncertain')
    r.entry(9, 'Add a /health route')
    await nextTick()
    expect(r.shown()?.state).toBe('uncertain')
    r.namesEntry(9)
    await nextTick()
    expect(r.shown()).toBeUndefined()
    expect(r.lines.get('s')?.state).toBe('uncertain')
    expect(r.wire.controls()).toHaveLength(1)
    expect(r.drafts.text('s')).toBe('')
    r.scope.stop()
  })

  it('submit_ok before submit_entry: the record goes, and the word that follows finds no request', async () => {
    const r = rig()
    await r.chatReady()
    r.acked()
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    r.namesEntry(5)
    await nextTick()
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.shown()).toBeUndefined()
    r.scope.stop()
  })

  it('a refusal after submit_entry still returns the text to the box, in the server\'s words', async () => {
    const r = rig()
    await r.chatReady()
    r.namesEntry(5)
    r.entry(5, 'Add a /health route')
    await nextTick()
    expect(r.shown()).toBeUndefined()
    r.wire.receive(encodeControl({ t: 'error', code: 'moving', message: 'The session is moving; try again in a moment.', requestId: r.wire.controls()[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.lines.said('s')).toBe('The session is moving; try again in a moment.')
    r.scope.stop()
  })

  it('once named, the row stays gone after the entry has left the page and after a remount; nothing is sent again', async () => {
    const r = rig()
    await r.chatReady()
    r.namesEntry(5)
    r.entry(5, 'Add a /health route')
    await nextTick()
    expect(r.shown()).toBeUndefined()
    // The entry leaves the page's window.
    r.entries.value = []
    await nextTick()
    expect(r.shown()).toBeUndefined()
    // The view goes and comes back: the store of lines is the app's.
    r.scope.stop()
    const again = rig({ lines: r.lines })
    await again.chatReady()
    expect(again.shown()).toBeUndefined()
    expect(again.wire.sent).toHaveLength(0)
    again.scope.stop()
  })

  it('an owner whose welcome does not say submitEntry is asked nothing, and the row is drawn until the line\'s own word', async () => {
    const r = rig({ submitEntry: false })
    await r.chatReady()
    expect(r.wire.controls()[0]!.wantEntry).toBeUndefined()
    r.entry(5, 'Add a /health route')
    await nextTick()
    expect(r.shown()?.state).toBe('dispatched')
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.shown()?.state).toBe('uncertain')
    r.acked()
    await vi.advanceTimersByTimeAsync(0)
    expect(r.shown()).toBeUndefined()
    r.scope.stop()
  })

  it('the connection closed under it: uncertain too, never sent again', async () => {
    const r = rig()
    await r.chatReady()
    r.wire.close()
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')?.state).toBe('uncertain')
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('refused by the server, with no transcript entry: back to the box in the server\'s words, the person\'s own', async () => {
    const r = rig()
    await r.chatReady()
    const sent = r.wire.controls()[0]!
    r.wire.receive(encodeControl({ t: 'error', code: 'not_sent', message: 'Too many messages are waiting.', requestId: sent.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.lines.said('s')).toBe('Too many messages are waiting.')
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.own.is('s', 'Add a /health route')).toBe(true)
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('a write to the agent that failed (input_failed) may have delivered it: unconfirmed, the box empty, never sent again', async () => {
    const r = rig()
    await r.chatReady()
    const sent = r.wire.controls()[0]!
    r.wire.receive(encodeControl({ t: 'error', code: 'input_failed', message: 'input could not be delivered', requestId: sent.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')?.state).toBe('uncertain')
    expect(r.drafts.text('s')).toBe('')
    expect(r.lines.said('s')).toBe('')
    r.conn.welcome.value = { t: 'welcome' } as Welcome
    await nextTick()
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('each answer that guarantees nothing was delivered returns the text to the box', async () => {
    for (const code of ['not_sent', 'read_only', 'moving', 'too_many_requests', 'bad_frame']) {
      const r = rig()
      await r.chatReady()
      r.wire.receive(encodeControl({ t: 'error', code, message: `refused: ${code}`, requestId: r.wire.controls()[0]!.reqId as string }))
      await vi.advanceTimersByTimeAsync(0)
      expect(r.lines.get('s'), code).toBeUndefined()
      expect(r.drafts.text('s'), code).toBe('Add a /health route')
      r.scope.stop()
    }
  })

  it('where the connection may not send its own line for the agent to expand (a control link\'s viewer): not sent, back to the box', async () => {
    const r = rig()
    await r.chatReady(false)
    expect(r.wire.sent).toHaveLength(0)
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.lines.get('s')).toBeUndefined()
    // A read-only window, or a line that is not the person's own, the same.
    const ro = rig({ mayWrite: false })
    await ro.chatReady()
    expect(ro.wire.sent).toHaveLength(0)
    expect(ro.drafts.text('s')).toBe('Add a /health route')
    const page = rig({ own: false })
    await page.chatReady()
    expect(page.wire.sent).toHaveLength(0)
    expect(page.drafts.text('s')).toBe('Add a /health route')
    expect(page.own.is('s', 'Add a /health route')).toBe(false)
    for (const x of [r, ro, page]) x.scope.stop()
  })

  it('the opening ends in its terminal: back to the chat\'s draft, never over another, and never typed into the terminal', async () => {
    const r = rig()
    r.drafts.edit('s', 'a line begun meanwhile', undefined)
    await nextTick()
    r.conn.opensShown.value = true
    await nextTick()
    r.conn.opens.value = false
    r.conn.opensShown.value = false
    await nextTick()
    expect(r.wire.sent).toHaveLength(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drafts.text('s')).toBe('a line begun meanwhile')
    expect(r.drafts.waiting('s')).toBe(1)
    // The session goes on to its chat later (the move noted): nothing is sent by itself.
    await r.chatReady()
    expect(r.wire.sent).toHaveLength(0)
    r.scope.stop()
  })

  it('judges nothing before a welcome: a connection made again shows the terminal way until its welcome', async () => {
    const r = rig()
    r.conn.welcome.value = undefined
    r.conn.opens.value = false
    await nextTick()
    expect(r.lines.holds('s')).toBe(true)
    r.conn.welcome.value = { t: 'welcome' } as Welcome
    r.conn.opens.value = true
    await nextTick()
    expect(r.lines.holds('s')).toBe(true)
    r.scope.stop()
  })

  it('marks the session opening while its connection says so and through the move that follows; over once no move runs', async () => {
    const r = rig()
    await nextTick()
    expect(r.lines.opening('s')).toBe(true)
    r.conn.moving.value = true
    r.conn.way.value = 'protocol'
    r.conn.opens.value = false
    await nextTick()
    expect(r.lines.opening('s')).toBe(true)
    r.conn.moving.value = false
    await nextTick()
    expect(r.lines.opening('s')).toBe(false)
    // A mark the launch set, before any welcome, stays until a welcomed connection shows the opening over.
    const l = rig()
    l.conn.welcome.value = undefined
    l.conn.opens.value = false
    l.lines.open('s')
    await nextTick()
    expect(l.lines.opening('s')).toBe(true)
    l.conn.welcome.value = { t: 'welcome' } as Welcome
    l.conn.way.value = 'protocol'
    l.conn.moving.value = true
    await nextTick()
    expect(l.lines.opening('s')).toBe(true)
    for (const x of [r, l]) x.scope.stop()
  })

  it('the session ends while it opens (its status, no way message): the line goes back to the draft and the mark is cleared', async () => {
    const r = rig()
    await nextTick()
    expect(r.lines.opening('s')).toBe(true)
    // The last way message still says it opens, its terminal not shown.
    r.ended.value = true
    await nextTick()
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.own.is('s', 'Add a /health route')).toBe(true)
    expect(r.lines.opening('s')).toBe(false)
    expect(r.wire.sent).toHaveLength(0)
    r.scope.stop()
  })

  it('an ended chat reopened with a line kept: its welcome alone says the end, nothing is sent, and the draft holds the line', async () => {
    const r = rig()
    // The page was away: the session reached its chat and ended. The connection made again is welcomed at the chat's way, with expand
    // and no move, and its status says the end; the view's own mark of it comes only after the terminal's replay (not here).
    r.conn.welcome.value = undefined
    await nextTick()
    r.conn.welcome.value = { t: 'welcome', status: 'exited' } as Welcome
    r.conn.way.value = 'protocol'
    r.conn.opens.value = false
    r.conn.moving.value = false
    r.conn.expand.value = true
    await nextTick()
    await vi.advanceTimersByTimeAsync(0)
    expect(r.wire.sent).toHaveLength(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.own.is('s', 'Add a /health route')).toBe(true)
    expect(r.lines.opening('s')).toBe(false)
    // A session stopped reads the same.
    const st = rig()
    st.conn.welcome.value = { t: 'welcome', status: 'stopped' } as Welcome
    await st.chatReady()
    expect(st.wire.sent).toHaveLength(0)
    expect(st.drafts.text('s')).toBe('Add a /health route')
    for (const x of [r, st]) x.scope.stop()
  })

  it('the connection ends with no word, a new one, the entry read back: the row stays drawn unconfirmed, nothing is sent again', async () => {
    const r = rig()
    await r.chatReady()
    r.wire.close()
    await vi.advanceTimersByTimeAsync(0)
    expect(r.shown()?.state).toBe('uncertain')
    r.conn.welcome.value = undefined
    await nextTick()
    r.conn.welcome.value = { t: 'welcome' } as Welcome
    await nextTick()
    r.entry(9, 'Add a /health route')
    await nextTick()
    expect(r.shown()?.state).toBe('uncertain')
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('two windows of one person send the same line: the other\'s entry hides nothing; this send refused, its text is back in the box', async () => {
    const r = rig()
    await r.chatReady()
    r.entry(7, 'Add a /health route')
    r.entry(8, 'Add a /health route', 'Bob')
    r.entry(9, 'Add a /health route', 'Ada', 'conductor')
    await nextTick()
    expect(r.shown()?.state).toBe('dispatched')
    r.wire.receive(encodeControl({ t: 'error', code: 'not_sent', message: 'Too many messages are waiting.', requestId: r.wire.controls()[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.lines.said('s')).toBe('Too many messages are waiting.')
    r.scope.stop()
  })

  it('a line past the bound, no word within the page\'s wait and no entry: drawn unconfirmed; a later submit_ok removes the record, nothing sent twice', async () => {
    const text = 'y'.repeat(MAX_ENTRY_TEXT + 1)
    const r = rig({ text })
    await r.chatReady()
    const sent = r.wire.controls()
    expect(sent).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.shown()?.state).toBe('uncertain')
    // The server's word at the agent's acknowledgement, up to its 30 s after the write.
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS)
    r.wire.receive(encodeControl({ t: 'submit_ok', requestId: sent[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.shown()).toBeUndefined()
    expect(r.wire.controls()).toHaveLength(1)
    expect(r.drafts.text('s')).toBe('')
    r.scope.stop()
  })

  it('a refusal that comes after the page\'s wait still returns the text to the box, in the server\'s words', async () => {
    const r = rig()
    await r.chatReady()
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.lines.get('s')?.state).toBe('uncertain')
    r.wire.receive(encodeControl({ t: 'error', code: 'too_many_requests', message: 'too many', requestId: r.wire.controls()[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.lines.said('s')).toBe('Too many messages are waiting.')
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('the page\'s own timer goes with the composable: a line whose view has gone is not drawn unconfirmed by it', async () => {
    const gone = rig()
    await gone.chatReady()
    gone.scope.stop()
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(gone.lines.get('s')?.state).toBe('dispatched')
  })
})

/** A line of the chat's box on its way (sendChatLine), its entry named: the wire, the box, and what the page said. */
async function chatLine(text = 'also the docs') {
  const wire = new Wire()
  const drafts = new RowDrafts()
  const said: string[] = []
  const entered: number[] = []
  let done = false
  const line = sendChatLine((entry) => wire.submitAcked(text, { untilClosed: true, entry }), { entered: (seq) => entered.push(seq), back: () => drafts.putBack('s', text), say: (w) => said.push(w) }).then(() => (done = true))
  const reqId = wire.controls()[0]!.reqId as string
  const word = async (code: string, message = '') => {
    wire.receive(encodeControl({ t: 'error', code, message, requestId: reqId }))
    await vi.advanceTimersByTimeAsync(0)
  }
  const name = async () => {
    wire.receive(encodeControl({ t: 'submit_entry', reqId, seq: 7 }))
    await vi.advanceTimersByTimeAsync(0)
  }
  return { wire, drafts, said, entered, word, name, line, finished: () => done }
}

describe('sendChatLine: a line held after a Stop comes back only by the word on its own submit (issue 1382)', () => {
  beforeEach(() => {
    vi.stubGlobal('window', globalThis)
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('is let go of as its entry is named, waited on however long it is held, and put back when the session moves with it unsent', async () => {
    const r = await chatLine()
    expect(r.wire.controls()[0]).toMatchObject({ t: 'submit', wantEntry: true })
    expect(r.finished()).toBe(false)
    await r.name()
    expect(r.entered).toEqual([7])
    expect(r.finished()).toBe(true)
    await vi.advanceTimersByTimeAsync(20 * ANSWER_TIMEOUT_MS)
    expect(r.drafts.text('s')).toBe('')
    await r.word('moving', 'The session is moving; try again in a moment.')
    expect(r.drafts.text('s')).toBe('also the docs')
    expect(r.said).toEqual([])
  })

  it('sent, or taken back, elsewhere while this window was away: nothing is put back as it returns to the terminal', async () => {
    const r = await chatLine()
    await r.name()
    r.wire.close()
    await vi.advanceTimersByTimeAsync(0)
    const again = new Wire()
    again.receive(encodeControl({ t: 'way', way: 'terminal' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.drafts.text('s')).toBe('')
    expect(r.said).toEqual([])
  })

  it('ended by a move while this window was away: nothing is put back, and nothing is remembered of it once the chat returned', async () => {
    const r = await chatLine()
    await r.name()
    r.wire.close()
    await vi.advanceTimersByTimeAsync(0)
    // The old connection's word come late, and the chat's own entry on the new one, change nothing.
    await r.word('moving')
    const again = new Wire()
    again.receive(encodeControl({ t: 'way', way: 'protocol' }))
    again.receive(encodeControl({ t: 'error', code: 'moving', message: '', requestId: 's1' }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.drafts.text('s')).toBe('')
    expect(r.drafts.waiting('s')).toBe(0)
  })

  it('a refusal is said and puts the line back where the owner says nothing was sent; one taken back, or not yet confirmed, says nothing', async () => {
    const refused = await chatLine()
    await refused.word('not_sent', 'Not sent: the agent asks.')
    expect(refused.drafts.text('s')).toBe('also the docs')
    expect(refused.said).toEqual(['Not sent: the agent asks.'])
    expect(refused.finished()).toBe(true)
    // Refused as it was pressed, no entry made: the move is said too.
    const moving = await chatLine()
    await moving.word('moving')
    expect(moving.drafts.text('s')).toBe('also the docs')
    expect(moving.said).toEqual(['The session is moving; try again in a moment.'])
    for (const code of ['taken_back', 'unconfirmed']) {
      const r = await chatLine()
      await r.name()
      await r.word(code)
      expect(r.drafts.text('s')).toBe('')
      expect(r.said).toEqual([])
    }
    // The connection down under a line with no entry yet: not known to be sent, and said as before.
    const down = await chatLine()
    down.wire.close()
    await vi.advanceTimersByTimeAsync(0)
    expect(down.said).toEqual(['Not sent: the connection is down.'])
    expect(down.drafts.text('s')).toBe('')
  })
})
