import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, reactive, ref, shallowRef } from 'vue'
import { usePendingLine } from './usePendingLine'
import type { SessionConnection } from './useSessionConnection'
import { encodeControl, FrameType, parseJSON, type TranscriptEntry, type Welcome } from '~/utils/protocol'
import { MAX_ENTRY_TEXT } from '~/utils/transcript'
import { PendingLines } from '~/utils/pendingLine'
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
  scope.run(() => usePendingLine(conn as unknown as SessionConnection, { lines, key: () => 's', mayWrite: () => o.mayWrite ?? true, drafts, own, ended: () => ended.value, me: () => o.me ?? 'Ada' }))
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
  return { wire, conn, lines, drafts, own, scope, chatReady, entry, ended }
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

  it('its row retires when the transcript\'s entry comes, before the acknowledgement', async () => {
    const r = rig()
    r.entry(3, 'Add a /health route') // an older one, before the dispatch: not its entry
    await r.chatReady()
    r.entry(4, 'something else')
    await nextTick()
    expect(r.lines.get('s')?.state).toBe('dispatched')
    r.entry(5, 'Add a /health route')
    await nextTick()
    expect(r.lines.get('s')).toBeUndefined()
    r.scope.stop()
  })

  it('no word in time: stays drawn as unconfirmed and is never sent again', async () => {
    const r = rig()
    await r.chatReady()
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    expect(r.lines.get('s')?.state).toBe('uncertain')
    r.conn.welcome.value = { t: 'welcome' } as Welcome
    r.conn.transcriptVersion.value++
    await nextTick()
    expect(r.wire.controls()).toHaveLength(1)
    expect(r.drafts.text('s')).toBe('')
    // Its entry comes later: the row gives way to it.
    r.entry(9, 'Add a /health route')
    await nextTick()
    expect(r.lines.get('s')).toBeUndefined()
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

  // Lines whose entry the server keeps otherwise than they were sent: normalised (a trailing newline, a trailing tab). The entry
  // carries what the server kept (protocol.go's ProtocolLine), written here as the server makes it.
  const kept = [
    ['a trailing newline', 'Add a /health route\n', 'Add a /health route'],
    ['a trailing tab', 'Add a /health route\t', 'Add a /health route'],
  ] as const
  for (const [what, text, stored] of kept) {
    it(`a line with ${what}: its entry retires its row after a late acknowledgement, and nothing is sent twice`, async () => {
      const r = rig({ text })
      await r.chatReady()
      const sent = r.wire.controls()
      expect(sent).toHaveLength(1)
      expect(sent[0]!.text).toBe(text)
      // No word in time: uncertain; the acknowledgement that comes after is no longer waited for.
      await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
      expect(r.lines.get('s')?.state).toBe('uncertain')
      r.wire.receive(encodeControl({ t: 'submit_ok', requestId: sent[0]!.reqId as string }))
      await vi.advanceTimersByTimeAsync(0)
      expect(r.lines.get('s')?.state).toBe('uncertain')
      // Its entry, as the server stored the line: the row gives way, once.
      r.entry(7, stored)
      await nextTick()
      expect(r.lines.get('s')).toBeUndefined()
      expect(r.wire.controls()).toHaveLength(1)
      expect(r.drafts.text('s')).toBe('')
      r.scope.stop()
    })
    it(`a line with ${what}: across a reconnect, its entry read back retires its row, and nothing is sent twice`, async () => {
      const r = rig({ text })
      await r.chatReady()
      // The connection ends under it: uncertain; a new welcome, the chat's way, no move.
      r.wire.close()
      await vi.advanceTimersByTimeAsync(0)
      expect(r.lines.get('s')?.state).toBe('uncertain')
      r.conn.welcome.value = undefined
      await nextTick()
      r.conn.welcome.value = { t: 'welcome' } as Welcome
      await nextTick()
      expect(r.wire.controls()).toHaveLength(1)
      r.entry(9, stored)
      await nextTick()
      expect(r.lines.get('s')).toBeUndefined()
      expect(r.wire.controls()).toHaveLength(1)
      r.scope.stop()
    })
  }

  /** The line sent, its acknowledgement lost (no word in time, then a late one no longer waited for): unconfirmed. */
  async function lostAck(r: ReturnType<typeof rig>) {
    await r.chatReady()
    const sent = r.wire.controls()
    expect(sent).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(ANSWER_TIMEOUT_MS + 1)
    r.wire.receive(encodeControl({ t: 'submit_ok', requestId: sent[0]!.reqId as string }))
    await vi.advanceTimersByTimeAsync(0)
    expect(r.lines.get('s')?.state).toBe('uncertain')
  }

  it('two people\'s lines alike for their first 4,096 bytes: the other\'s entry leaves this window\'s unconfirmed row as it is', async () => {
    const shared = 'z'.repeat(MAX_ENTRY_TEXT)
    for (const me of ['Ada', '']) {
      const r = rig({ text: `${shared} then run the tests`, me })
      await lostAck(r)
      // Another window's line, `${shared} and deploy`, stored cut at the bound; signed by the same name, as two windows of one person.
      r.entry(7, shared)
      await nextTick()
      expect(r.lines.get('s')?.state, me).toBe('uncertain')
      expect(r.lines.get('s')?.text, me).toBe(`${shared} then run the tests`)
      expect(r.wire.controls(), me).toHaveLength(1)
      r.scope.stop()
    }
  })

  it('a whole line equal to this person\'s own entry retires its unconfirmed row, once', async () => {
    const r = rig()
    await lostAck(r)
    r.entry(7, 'Add a /health route')
    await nextTick()
    expect(r.lines.get('s')).toBeUndefined()
    // A second equal entry later finds no row, and nothing is sent again.
    r.entry(8, 'Add a /health route')
    await nextTick()
    expect(r.lines.get('s')).toBeUndefined()
    expect(r.wire.controls()).toHaveLength(1)
    expect(r.drafts.text('s')).toBe('')
    r.scope.stop()
  })

  it('an equal text signed by another person, or written by Conductor, does not retire the row', async () => {
    const r = rig()
    await lostAck(r)
    r.entry(7, 'Add a /health route', 'Bob')
    r.entry(8, 'Add a /health route', 'Ada', 'conductor')
    await nextTick()
    expect(r.lines.get('s')?.state).toBe('uncertain')
    expect(r.wire.controls()).toHaveLength(1)
    // Where the page has no name of its own, the text rule alone retires it.
    const anon = rig({ me: '' })
    await lostAck(anon)
    anon.entry(7, 'Add a /health route', 'Bob')
    await nextTick()
    expect(anon.lines.get('s')).toBeUndefined()
    for (const x of [r, anon]) x.scope.stop()
  })

  // A line the server cuts at the entry's bound: its entry's text, as the server makes it (cutAt), is never what retires its row.
  const cut = [
    ['a byte past the entry\'s bound', 'y'.repeat(MAX_ENTRY_TEXT + 1), 'y'.repeat(MAX_ENTRY_TEXT)],
    ['a leading byte-order mark and past the bound', `${String.fromCharCode(0xfeff)}${'y'.repeat(MAX_ENTRY_TEXT)}`, `${String.fromCharCode(0xfeff)}${'y'.repeat(MAX_ENTRY_TEXT - 3)}`],
  ] as const
  for (const [what, text, stored] of cut) {
    it(`a line with ${what}, its acknowledgement lost: stays unconfirmed, its entry retires nothing, and it is never sent again`, async () => {
      const r = rig({ text })
      await lostAck(r)
      expect(r.wire.controls()[0]!.text).toBe(text)
      r.entry(7, stored)
      await nextTick()
      expect(r.lines.get('s')?.state).toBe('uncertain')
      // A reconnect: still unconfirmed, still sent once.
      r.conn.welcome.value = undefined
      await nextTick()
      r.conn.welcome.value = { t: 'welcome' } as Welcome
      r.conn.transcriptVersion.value++
      await nextTick()
      expect(r.lines.get('s')?.state).toBe('uncertain')
      expect(r.wire.controls()).toHaveLength(1)
      expect(r.drafts.text('s')).toBe('')
      r.scope.stop()
    })
    it(`a line with ${what}: its acknowledgement retires its row`, async () => {
      const r = rig({ text })
      await r.chatReady()
      r.wire.receive(encodeControl({ t: 'submit_ok', requestId: r.wire.controls()[0]!.reqId as string }))
      await vi.advanceTimersByTimeAsync(0)
      expect(r.lines.get('s')).toBeUndefined()
      r.scope.stop()
    })
  }
})
