import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, reactive, ref, shallowRef } from 'vue'
import { usePendingLine } from './usePendingLine'
import type { SessionConnection } from './useSessionConnection'
import { encodeControl, FrameType, parseJSON, type TranscriptEntry, type Welcome } from '~/utils/protocol'
import { MAX_ENTRY_TEXT } from '~/utils/transcript'
import { PendingLines, shownLine } from '~/utils/pendingLine'
import { OwnLines, RowDrafts } from '~/utils/rowDrafts'
import { ANSWER_TIMEOUT_MS, BaseTransport } from '~/utils/transport/base'

// What sends a session's first line (the opening in Chat), with the transport's own acknowledgement and its timeout: sent by itself
// once, only at the chat's ready way and only for the agent to expand, back to the box otherwise, never into a terminal.

/** A transport whose wire is a list, welcomed by an owner that acknowledges submits. */
class Wire extends BaseTransport {
  sent: Uint8Array[] = []
  constructor() {
    super('ws')
    this.state.value = 'open'
    this.handleFrame(encodeControl({ t: 'welcome', proto: 1, sessionId: 's', role: 'control', cols: 80, rows: 24, status: 'running', scrollbackBytes: 0, transport: 'ws', fileView: true, submitAck: true }))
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
function rig(o: { own?: boolean; mayWrite?: boolean; text?: string; me?: string } = {}) {
  const ended = ref(false)
  const wire = new Wire()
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
    submitAcked: (text: string, opts?: { expand?: boolean }) => wire.submitAcked(text, opts ?? {}),
    sendInput: (data: Uint8Array) => (wire.sendInput(data), true),
  }
  const lines = reactive(new PendingLines()) as PendingLines
  const drafts = reactive(new RowDrafts()) as RowDrafts
  const own = reactive(new OwnLines()) as OwnLines
  lines.put('s', o.text ?? 'Add a /health route', o.own ?? true)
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
  /** The line's row as the chat draws it (shownLine), for this window's person. */
  const shown = () => shownLine(lines, 's', entries.value, o.me ?? 'Ada')
  return { wire, conn, lines, drafts, own, scope, chatReady, entry, ended, shown }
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

  it('an entry that looks like its own stands in for its row; the record stays until the acknowledgement', async () => {
    const r = rig()
    r.entry(3, 'Add a /health route') // an older one, before the dispatch: not its entry
    await r.chatReady()
    r.entry(4, 'something else')
    await nextTick()
    expect(r.shown()?.state).toBe('dispatched')
    r.entry(5, 'Add a /health route')
    await nextTick()
    expect(r.shown()).toBeUndefined()
    expect(r.lines.get('s')?.state).toBe('dispatched')
    r.wire.receive(encodeControl({ t: 'submit_ok', requestId: r.wire.controls()[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    r.scope.stop()
  })

  it('no word in time: stays drawn as unconfirmed and is never sent again; its entry later stands in for its row', async () => {
    const r = rig()
    await r.chatReady()
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.lines.get('s')?.state).toBe('uncertain')
    expect(r.shown()?.state).toBe('uncertain')
    r.conn.welcome.value = { t: 'welcome' } as Welcome
    r.conn.transcriptVersion.value++
    await nextTick()
    expect(r.wire.controls()).toHaveLength(1)
    expect(r.drafts.text('s')).toBe('')
    r.entry(9, 'Add a /health route')
    await nextTick()
    expect(r.shown()).toBeUndefined()
    expect(r.lines.get('s')?.state).toBe('uncertain')
    expect(r.wire.controls()).toHaveLength(1)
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

  // Lines whose entry the server keeps otherwise than they were sent: normalised (a trailing newline, a trailing tab) or cut (past the
  // entry's bound). The entry carries what the server kept (protocol.go's ProtocolLine, transcript.go's cutAt), written here as the
  // server makes it.
  const kept = [
    ['a trailing newline', 'Add a /health route\n', 'Add a /health route'],
    ['a trailing tab', 'Add a /health route\t', 'Add a /health route'],
    ['a byte past the entry\'s bound', 'y'.repeat(MAX_ENTRY_TEXT + 1), 'y'.repeat(MAX_ENTRY_TEXT)],
    ['a leading byte-order mark and past the bound', `\uFEFF${'y'.repeat(MAX_ENTRY_TEXT)}`, `\uFEFF${'y'.repeat(MAX_ENTRY_TEXT - 3)}`],
  ] as const
  for (const [what, text, stored] of kept) {
    it(`a line with ${what}: its entry stands in for its row, before and after the page's wait, and nothing is sent twice`, async () => {
      const r = rig({ text })
      await r.chatReady()
      const sent = r.wire.controls()
      expect(sent).toHaveLength(1)
      expect(sent[0]!.text).toBe(text)
      r.entry(7, stored)
      await nextTick()
      expect(r.shown()).toBeUndefined()
      await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
      expect(r.lines.get('s')?.state).toBe('uncertain')
      expect(r.shown()).toBeUndefined()
      expect(r.wire.controls()).toHaveLength(1)
      expect(r.drafts.text('s')).toBe('')
      r.scope.stop()
    })
    it(`a line with ${what}: the connection ends with no word, a new one, its entry read back: the row is not drawn, nothing sent again`, async () => {
      const r = rig({ text })
      await r.chatReady()
      r.wire.close()
      await vi.advanceTimersByTimeAsync(0)
      expect(r.lines.get('s')?.state).toBe('uncertain')
      expect(r.shown()?.state).toBe('uncertain')
      r.conn.welcome.value = undefined
      await nextTick()
      r.conn.welcome.value = { t: 'welcome' } as Welcome
      await nextTick()
      expect(r.wire.controls()).toHaveLength(1)
      r.entry(9, stored)
      await nextTick()
      expect(r.shown()).toBeUndefined()
      expect(r.wire.controls()).toHaveLength(1)
      r.scope.stop()
    })
  }

  it('two windows of one person send the same line: the other\'s entry hides this row; this send refused, its text is back in the box', async () => {
    const r = rig()
    await r.chatReady()
    // The other window's entry, after this window's dispatch: it looks like this line's own.
    r.entry(7, 'Add a /health route')
    await nextTick()
    expect(r.shown()).toBeUndefined()
    expect(r.lines.get('s')?.state).toBe('dispatched')
    r.wire.receive(encodeControl({ t: 'error', code: 'not_sent', message: 'Too many messages are waiting.', requestId: r.wire.controls()[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.drafts.text('s')).toBe('Add a /health route')
    expect(r.lines.said('s')).toBe('Too many messages are waiting.')
    r.scope.stop()
  })

  it('two people\'s lines alike up to the bound: the other person\'s entry neither removes this record nor hides its row', async () => {
    const shared = 'z'.repeat(MAX_ENTRY_TEXT)
    const r = rig({ text: `${shared} then run the tests` })
    await r.chatReady()
    // Bob's line, `${shared} and deploy`, stored cut at the bound.
    r.entry(7, shared, 'Bob')
    await nextTick()
    expect(r.shown()?.text).toBe(`${shared} then run the tests`)
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.lines.get('s')?.state).toBe('uncertain')
    expect(r.shown()?.state).toBe('uncertain')
    expect(r.wire.controls()).toHaveLength(1)
    r.scope.stop()
  })

  it('an equal text signed by another person, or written by Conductor, does not stand in for the row; with no name of its own, any person\'s does', async () => {
    const r = rig()
    await r.chatReady()
    r.entry(7, 'Add a /health route', 'Bob')
    r.entry(8, 'Add a /health route', 'Ada', 'conductor')
    await nextTick()
    expect(r.shown()?.state).toBe('dispatched')
    const anon = rig({ me: '' })
    await anon.chatReady()
    anon.entry(7, 'Add a /health route', 'Bob')
    await nextTick()
    expect(anon.shown()).toBeUndefined()
    expect(anon.lines.get('s')?.state).toBe('dispatched')
    for (const x of [r, anon]) x.scope.stop()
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
