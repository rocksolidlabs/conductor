import { describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { useSessionConnection } from './useSessionConnection'
import type { ControlMessage, TranscriptMessage, TranscriptRequest, Welcome } from '~/utils/protocol'
import type { CloseInfo, TerminalTransport } from '~/utils/transport/types'

/** A transport in memory: the test hands it the owner's frames; it records what the page sent. */
function fakeTransport() {
  let output: (data: Uint8Array, replay: boolean) => void = () => {}
  let control: (msg: ControlMessage) => void = () => {}
  let transcript: (msg: TranscriptMessage) => void = () => {}
  let close: (info: CloseInfo) => void = () => {}
  const sent: string[] = []
  const t = {
    kind: ref('ws'),
    state: ref('open'),
    rtt: ref(null),
    decisions: false,
    connect: async () => ({ t: 'welcome' }) as Welcome,
    sendInput: (d: Uint8Array) => void sent.push(`input ${new TextDecoder().decode(d)}`),
    sendKey: (k: string) => void sent.push(`key ${k}`),
    submit: (text: string) => (sent.push(`submit ${text}`), true),
    ping: () => {},
    resize: (cols: number, rows: number, take?: boolean) => void sent.push(`resize ${cols}x${rows}${take ? ' take' : ''}`),
    close: () => close({ code: 1000, reason: '' }),
    onOutput: (cb: typeof output) => void (output = cb),
    onControl: (cb: typeof control) => void (control = cb),
    onTranscript: (cb: typeof transcript) => void (transcript = cb),
    onClose: (cb: typeof close) => void (close = cb),
    transcriptGet: async () => ({ t: 'page', entries: [], first: 0, last: 0 }),
    interrupt: async () => (sent.push('interrupt'), true),
    transcriptFrom: () => {},
  }
  return {
    transport: t as unknown as TerminalTransport,
    sent,
    owner: {
      output: (s: string) => output(new TextEncoder().encode(s), false),
      control: (m: ControlMessage) => control(m),
      transcript: (m: TranscriptMessage) => transcript(m),
    },
  }
}

describe('useSessionConnection', () => {
  it('sends a key naming Escape only to an owner whose welcome says escapeKey, and only while the session takes keys, in order with INPUT', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    const f = made[0]!
    const input = (s: string) => conn.sendInput(new TextEncoder().encode(s))
    // An owner that does not say it: nothing sent.
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, opens: true } as unknown as Welcome)
    expect(conn.sendKey('escape')).toBe(false)
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, opens: true, escapeKey: true } as unknown as Welcome)
    expect([input('a'), conn.sendKey('escape'), input('b')]).toEqual([true, true, true])
    // A move under way takes no keys: neither INPUT nor a key.
    f.owner.control({ t: 'way', way: 'terminal', moving: true, opens: true })
    expect([input('c'), conn.sendKey('escape')]).toEqual([false, false])
    expect(f.sent).toEqual(['input a', 'key escape', 'input b'])
  })

  it('sends a key naming Escape in the fresh terminal a window was welcomed to in its chat: the chat\'s welcome says escapeKey, and the way back says fresh', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    const f = made[0]!
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', escapeKey: true } as unknown as Welcome)
    // In the chat, and while the move back runs: nothing sent.
    expect(conn.sendKey('escape')).toBe(false)
    f.owner.control({ t: 'way', way: 'terminal', moving: true })
    expect(conn.sendKey('escape')).toBe(false)
    // Back in a terminal started anew, fresh: the key goes, on the chat's welcome's word.
    f.owner.control({ t: 'way', way: 'terminal', fresh: true })
    expect([conn.way.value, conn.fresh.value]).toEqual(['terminal', true])
    expect(conn.sendKey('escape')).toBe(true)
    expect(f.sent).toEqual(['key escape'])
  })


  it('passes a submit\'s expand, untilClosed and entry to its transport, and nothing it was not asked', async () => {
    const asked: Array<Record<string, unknown>> = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      ;(f.transport as unknown as { submitAcked: (text: string, opts: Record<string, unknown>) => Promise<boolean> }).submitAcked = async (_text, opts) => (asked.push(opts), true)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    const entry = () => {}
    await conn.submitAcked('first', { expand: true, untilClosed: true, entry })
    await conn.submitAcked('box')
    expect(asked).toEqual([{ expand: true, untilClosed: true, entry }, {}])
  })

  it('oneConnectionForBothViews: a move between ways keeps the one connection, the terminal and the chat its consumers', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    const terminal: string[] = []
    const chat: TranscriptMessage[] = []
    conn.onOutput((d) => terminal.push(new TextDecoder().decode(d)))
    conn.onTranscript((m) => chat.push(m))
    await conn.connect({ cols: 80, rows: 24 })
    const f = made[0]!
    f.owner.control({ t: 'welcome', role: 'control', fileView: true } as unknown as Welcome)
    expect(conn.way.value).toBe('terminal')
    f.owner.output('$ hello')
    expect(conn.sendInput(new TextEncoder().encode('x'))).toBe(true)
    // Pressed during the turn: noted on every viewer.
    f.owner.control({ t: 'way', way: 'terminal', noted: 'protocol', why: 'Moves to Chat when this turn ends.' })
    expect([conn.way.value, conn.noted.value, conn.why.value]).toEqual(['terminal', 'protocol', 'Moves to Chat when this turn ends.'])
    // Made at the turn's end: the chat's frames on the same connection.
    f.owner.control({ t: 'way', way: 'protocol', protocol: 'claude-stream-json' })
    f.owner.transcript({ t: 'entry', entry: { seq: 1 } } as unknown as TranscriptMessage)
    expect([conn.way.value, conn.noted.value]).toEqual(['protocol', ''])
    await conn.interrupt()
    // And back.
    f.owner.control({ t: 'way', way: 'terminal' })
    f.owner.output('$ resumed')
    expect(made).toHaveLength(1)
    expect(terminal).toEqual(['$ hello', '$ resumed'])
    expect(chat).toHaveLength(1)
    expect(f.sent).toEqual(['input x', 'interrupt'])
    expect(conn.transport.value).toBe(f.transport)
  })

  it('takes no way message past its bounds, and a reconnect reads the welcome noted', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 0, rows: 0 })
    made[0]!.owner.control({ t: 'way', way: 'protocol', why: 'w'.repeat(201) })
    expect(conn.way.value).toBe('terminal')
    made[0]!.owner.control({ t: 'way', way: 'chat' } as unknown as ControlMessage)
    expect(conn.way.value).toBe('terminal')
    await conn.connect({ cols: 0, rows: 0 })
    expect(made).toHaveLength(2)
    // The first connection's frames no longer reach the views.
    made[0]!.owner.control({ t: 'way', way: 'protocol' })
    expect(conn.way.value).toBe('terminal')
    made[1]!.owner.control({ t: 'welcome', role: 'view', fileView: false, way: 'protocol', noted: 'terminal' } as unknown as Welcome)
    expect([conn.way.value, conn.noted.value, conn.role.value]).toEqual(['protocol', 'terminal', 'view'])
  })
})

describe('useSessionConnection, the server\'s word on expand (UX3 R10)', () => {
  it('expandIsTheServersWordAlone: the welcome says it, a way message without it withdraws it, a new connection starts without it', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    expect(conn.expand.value).toBe(false)
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', expand: true } as unknown as Welcome)
    expect(conn.expand.value).toBe(true)
    // A move away and back: each way message says it again or withdraws it.
    made[0]!.owner.control({ t: 'way', way: 'terminal' } as unknown as ControlMessage)
    expect(conn.expand.value).toBe(false)
    made[0]!.owner.control({ t: 'way', way: 'protocol', expand: true } as unknown as ControlMessage)
    expect(conn.expand.value).toBe(true)
    made[0]!.owner.control({ t: 'way', way: 'protocol' } as unknown as ControlMessage)
    expect(conn.expand.value).toBe(false)
    made[0]!.owner.control({ t: 'way', way: 'protocol', expand: true } as unknown as ControlMessage)
    // A connection made again remembers no yes: false until its own welcome says so.
    await conn.connect({ cols: 80, rows: 24 })
    expect(conn.expand.value).toBe(false)
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol' } as unknown as Welcome)
    expect(conn.expand.value).toBe(false)
    // A frame of the connection before is not this one's word.
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', expand: true } as unknown as Welcome)
    expect(conn.expand.value).toBe(false)
  })
})

describe('useSessionConnection, a move under way', () => {
  it('movingIsTheServersWord: the welcome says it, each way message says it or ends it, a new connection starts without it', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    expect(conn.moving.value).toBe(false)
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true, moving: true } as unknown as Welcome)
    expect(conn.moving.value).toBe(true)
    // The way message at the move's end does not say it.
    made[0]!.owner.control({ t: 'way', way: 'protocol', protocol: 'codex-app-server' } as unknown as ControlMessage)
    expect(conn.moving.value).toBe(false)
    // A move another window pressed, or one the session made itself: told as it begins.
    made[0]!.owner.control({ t: 'way', way: 'protocol', moving: true } as unknown as ControlMessage)
    expect(conn.moving.value).toBe(true)
    // A way message past its rule is not acted on.
    made[0]!.owner.control({ t: 'way', way: 'terminal', noted: 'protocol', moving: true } as unknown as ControlMessage)
    expect([conn.way.value, conn.moving.value]).toEqual(['protocol', true])
    await conn.connect({ cols: 80, rows: 24 })
    expect(conn.moving.value).toBe(false)
  })
  it('movingToIsTheWayTheMoveBeganFor: the other way than the session ran as the move began, kept while the way changes under it and across a connection made again, gone at its end', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true } as unknown as Welcome)
    expect(conn.movingTo.value).toBe('')
    // A move to Chat begins in the terminal; a start that failed goes back on a terminal told moving: still the move to Chat.
    made[0]!.owner.control({ t: 'way', way: 'terminal', moving: true } as unknown as ControlMessage)
    expect(conn.movingTo.value).toBe('protocol')
    made[0]!.owner.control({ t: 'way', way: 'terminal', why: 'Claude Code did not start a chat.', moving: true } as unknown as ControlMessage)
    expect(conn.movingTo.value).toBe('protocol')
    // A connection made again while the chat's child starts: its welcome says the chat's way, moving; the move is still to Chat.
    await conn.connect({ cols: 80, rows: 24 })
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', moving: true } as unknown as Welcome)
    expect([conn.way.value, conn.movingTo.value]).toEqual(['protocol', 'protocol'])
    made[1]!.owner.control({ t: 'way', way: 'protocol', protocol: 'codex-app-server' } as unknown as ControlMessage)
    expect(conn.movingTo.value).toBe('')
    // The move back: begun in the chat, its terminal told moving before its first output: still the move to the terminal.
    made[1]!.owner.control({ t: 'way', way: 'protocol', protocol: 'codex-app-server', moving: true } as unknown as ControlMessage)
    expect(conn.movingTo.value).toBe('terminal')
    made[1]!.owner.control({ t: 'way', way: 'terminal', moving: true } as unknown as ControlMessage)
    expect(conn.movingTo.value).toBe('terminal')
    made[1]!.owner.control({ t: 'way', way: 'terminal' } as unknown as ControlMessage)
    expect(conn.movingTo.value).toBe('')
    // A window welcomed during a move with nothing told before: no direction, through the way messages of that move, whatever way
    // they say; the next move's begin tells it.
    const fresh = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await fresh.connect({ cols: 80, rows: 24 })
    made[2]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', moving: true } as unknown as Welcome)
    expect(fresh.movingTo.value).toBe('')
    made[2]!.owner.control({ t: 'way', way: 'terminal', moving: true } as unknown as ControlMessage)
    expect(fresh.movingTo.value).toBe('')
    made[2]!.owner.control({ t: 'way', way: 'terminal' } as unknown as ControlMessage)
    expect(fresh.movingTo.value).toBe('')
    made[2]!.owner.control({ t: 'way', way: 'terminal', moving: true } as unknown as ControlMessage)
    expect(fresh.movingTo.value).toBe('protocol')
    made[2]!.owner.control({ t: 'welcome', role: 'control', fileView: true } as unknown as Welcome)
    expect(fresh.movingTo.value).toBe('')
  })
})

describe('useSessionConnection, the one guard on a size and keys', () => {
  it('takesTerminal: no size and no keys go while a move is under way, whoever learnt of it how, nor to a chat; both go again at its end', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    const key = (s: string) => conn.sendInput(new TextEncoder().encode(s))
    // Every door: keys, a size, a size taken.
    const doors = () => [key('k'), conn.resize(100, 30), conn.resize(120, 40, true)]
    await conn.connect({ cols: 80, rows: 24 })
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true } as unknown as Welcome)
    expect([conn.takesTerminal(), ...doors()]).toEqual([true, true, true, true])
    expect(made[0]!.sent).toEqual(['input k', 'resize 100x30', 'resize 120x40 take'])
    made[0]!.sent.length = 0
    // Told as the move begins, on the session's way message.
    made[0]!.owner.control({ t: 'way', way: 'terminal', moving: true } as unknown as ControlMessage)
    expect([conn.takesTerminal(), ...doors()]).toEqual([false, false, false, false])
    // A connection made again during the move: told by its welcome.
    await conn.connect({ cols: 80, rows: 24 })
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, moving: true } as unknown as Welcome)
    expect([conn.takesTerminal(), ...doors()]).toEqual([false, false, false, false])
    // A move that ended where it began: both go again.
    made[1]!.owner.control({ t: 'way', way: 'terminal', why: 'Claude Code did not start a chat.' } as unknown as ControlMessage)
    expect([conn.takesTerminal(), ...doors()]).toEqual([true, true, true, true])
    // A chat takes neither.
    made[1]!.owner.control({ t: 'way', way: 'protocol', protocol: 'claude-stream-json' } as unknown as ControlMessage)
    expect([conn.takesTerminal(), ...doors()]).toEqual([false, false, false, false])
    expect(made[0]!.sent).toEqual([])
    expect(made[1]!.sent).toEqual(['input k', 'resize 100x30', 'resize 120x40 take'])
  })
})

describe("useSessionConnection, the server's word that this connection cannot message the chat", () => {
  it("noMessageIsTheServersWordAlone: a chat's welcome says it, each way message says it again or withdraws it, a new connection starts without it", async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    expect(conn.noMessage.value).toBe(false)
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', noMessage: true } as unknown as Welcome)
    expect(conn.noMessage.value).toBe(true)
    // A move to the terminal withdraws it; one back to the chat says it again.
    made[0]!.owner.control({ t: 'way', way: 'terminal' } as unknown as ControlMessage)
    expect(conn.noMessage.value).toBe(false)
    made[0]!.owner.control({ t: 'way', way: 'protocol', noMessage: true } as unknown as ControlMessage)
    expect(conn.noMessage.value).toBe(true)
    // A way message where it does not belong is not acted on.
    made[0]!.owner.control({ t: 'way', way: 'terminal', noMessage: true } as unknown as ControlMessage)
    expect([conn.way.value, conn.noMessage.value]).toEqual(['protocol', true])
    made[0]!.owner.control({ t: 'way', way: 'protocol' } as unknown as ControlMessage)
    expect(conn.noMessage.value).toBe(false)
    // A connection made again remembers nothing; a welcome of a session in its terminal, or with expand, does not say it.
    made[0]!.owner.control({ t: 'way', way: 'protocol', noMessage: true } as unknown as ControlMessage)
    await conn.connect({ cols: 80, rows: 24 })
    expect(conn.noMessage.value).toBe(false)
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, noMessage: true } as unknown as Welcome)
    expect(conn.noMessage.value).toBe(false)
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', expand: true, noMessage: true } as unknown as Welcome)
    expect(conn.noMessage.value).toBe(false)
    // A frame of the connection before is not this one's word.
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', noMessage: true } as unknown as Welcome)
    expect(conn.noMessage.value).toBe(false)
  })
})

describe("useSessionConnection, the agent's commands (UX3 R11)", () => {
  it('keepsTheServersListAlone: a higher rev replaces it, an empty one means none, a welcome and a move to the terminal clear it', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    const f = made[0]!
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', expand: true } as unknown as Welcome)
    expect(conn.commands.value).toBeNull()
    f.owner.transcript({ t: 'commands', rev: 2, commands: [{ name: 'compact' }] })
    expect(conn.commands.value?.list.map((c) => c.name)).toEqual(['compact'])
    // An older rev is not taken; a higher one replaces, an empty list among them.
    f.owner.transcript({ t: 'commands', rev: 1, commands: [{ name: 'old' }] })
    expect(conn.commands.value?.rev).toBe(2)
    f.owner.transcript({ t: 'commands', rev: 3, commands: [], more: false })
    expect(conn.commands.value).toEqual({ rev: 3, list: [], more: false })
    f.owner.transcript({ t: 'commands', rev: 4, commands: [{ name: 'model' }], more: true })
    f.owner.control({ t: 'way', way: 'terminal' } as unknown as ControlMessage)
    expect(conn.commands.value).toBeNull()
    f.owner.transcript({ t: 'commands', rev: 5, commands: [{ name: 'model' }] })
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol' } as unknown as Welcome)
    expect(conn.commands.value).toBeNull()
  })

})

describe('useSessionConnection, a session that opens in Chat', () => {
  it('opens in Chat: the welcome\'s opens and opensShown on a terminal, each way message\'s, kept across a reconnect until its welcome', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    made[0]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'terminal', opens: true } as unknown as Welcome)
    expect([conn.opens.value, conn.opensShown.value]).toEqual([true, false])
    made[0]!.owner.control({ t: 'way', way: 'terminal', opens: true, opensShown: true })
    expect([conn.opens.value, conn.opensShown.value]).toEqual([true, true])
    // A reconnect keeps what it was told until the new welcome: the terminal does not flash while the chat starts.
    await conn.connect({ cols: 80, rows: 24 })
    expect([conn.opens.value, conn.opensShown.value]).toEqual([true, true])
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'terminal', opens: true } as unknown as Welcome)
    expect([conn.opens.value, conn.opensShown.value]).toEqual([true, false])
    // A way message without it: the opening is over.
    made[1]!.owner.control({ t: 'way', way: 'protocol', moving: true })
    expect(conn.opens.value).toBe(false)
    // A chat's welcome never says it opens, nor opensShown without opens.
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', opens: true, opensShown: true } as unknown as Welcome)
    expect([conn.opens.value, conn.opensShown.value]).toEqual([false, false])
    made[1]!.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'terminal', opensShown: true } as unknown as Welcome)
    expect([conn.opens.value, conn.opensShown.value]).toEqual([false, false])
    // A way message past its bounds is not acted on.
    made[1]!.owner.control({ t: 'way', way: 'protocol', opens: true })
    expect(conn.opens.value).toBe(false)
  })
})

describe('useSessionConnection, the fresh fact', () => {
  it('a fresh message changes fresh and nothing else the connection holds; one past its shape is not acted on', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    const f = made[0]!
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'terminal', fresh: true } as unknown as Welcome)
    // A failed move's end, with its sentence, a fresh terminal: the line every window shows.
    f.owner.control({ t: 'way', way: 'terminal', why: 'Claude Code did not start a chat.', opens: true, opensShown: true, fresh: true } as unknown as ControlMessage)
    expect(conn.fresh.value).toBe(true)
    const held = () => ({ way: conn.way.value, noted: conn.noted.value, why: conn.why.value, moving: conn.moving.value, movingTo: conn.movingTo.value, opens: conn.opens.value, opensShown: conn.opensShown.value, expand: conn.expand.value, noMessage: conn.noMessage.value, commands: conn.commands.value, welcome: conn.welcome.value })
    const before = held()
    let heard = 0
    conn.onControl((m) => void (m.t === 'fresh' && heard++))
    f.owner.control({ t: 'fresh', fresh: false })
    expect(conn.fresh.value).toBe(false)
    expect(held()).toEqual(before)
    expect(heard).toBe(1)
    // Not its shape: its fact is not taken, and no listener hears it.
    f.owner.control({ t: 'fresh', fresh: 'yes' } as unknown as ControlMessage)
    f.owner.control({ t: 'fresh' } as unknown as ControlMessage)
    expect(conn.fresh.value).toBe(false)
    expect(heard).toBe(1)
    f.owner.control({ t: 'fresh', fresh: true })
    expect(conn.fresh.value).toBe(true)
    expect(held()).toEqual(before)
    expect(heard).toBe(2)
  })

  it('takes fresh true only where a way message may say it: never on a chat, nor beside a move under way, and hands such a frame to no one', async () => {
    const made: ReturnType<typeof fakeTransport>[] = []
    const conn = useSessionConnection(() => {
      const f = fakeTransport()
      made.push(f)
      return f.transport
    })
    await conn.connect({ cols: 80, rows: 24 })
    const f = made[0]!
    let heard = 0
    conn.onControl((m) => void (m.t === 'fresh' && heard++))
    // A welcome beside a move under way, or on a chat: not fresh.
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'terminal', moving: true, fresh: true } as unknown as Welcome)
    expect([conn.moving.value, conn.fresh.value]).toEqual([true, false])
    f.owner.control({ t: 'fresh', fresh: true })
    expect(conn.fresh.value).toBe(false)
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'protocol', fresh: true } as unknown as Welcome)
    expect(conn.fresh.value).toBe(false)
    f.owner.control({ t: 'fresh', fresh: true })
    expect(conn.fresh.value).toBe(false)
    expect(heard).toBe(0)
    // On a chat, false is the fact as it stands: taken, and heard.
    f.owner.control({ t: 'fresh', fresh: false })
    expect(heard).toBe(1)
    // In its terminal at rest: true is taken.
    f.owner.control({ t: 'welcome', role: 'control', fileView: true, way: 'terminal' } as unknown as Welcome)
    f.owner.control({ t: 'fresh', fresh: true })
    expect(conn.fresh.value).toBe(true)
    expect(heard).toBe(2)
  })
})

describe("a chat's reads", () => {
  it('waitTheirTurnInOnePlace: the history read back after a replay and the parts asked for meanwhile share the four, none refused', async () => {
    const f = fakeTransport()
    // Refuses a fifth read while four wait, as the transport does.
    let waiting = 0
    const got: string[] = []
    let refused = 0
    ;(f.transport as { transcriptGet: unknown }).transcriptGet = (req: TranscriptRequest) => {
      if (waiting >= 4) return (refused++, Promise.reject(new Error('too_many_requests')))
      waiting++
      return new Promise((resolve) =>
        setTimeout(() => {
          waiting--
          got.push(req.part ? `part ${req.part.seq}` : 'history')
          resolve(req.part ? { t: 'part' } : { t: 'page', entries: [], first: 1, last: 9 })
        }),
      )
    }
    const conn = useSessionConnection(() => f.transport)
    await conn.connect({ cols: 80, rows: 24 })
    const parts = [1, 2, 3, 4, 5].map((seq) => conn.transcriptGet({ part: { seq, name: 'plan' } }))
    f.owner.transcript({ t: 'page', entries: [{ seq: 9, mark: 9, rev: 0, at: '2026-12-29T00:00:00Z', kind: 'text', turn: 1, text: 'x' }], first: 1, last: 9, more: true })
    parts.push(conn.transcriptGet({ part: { seq: 6, name: 'plan' } }))
    await Promise.all(parts)
    await vi.waitFor(() => expect(got).toContain('history'))
    expect(refused).toBe(0)
  })
})

describe("a chat's reading-in (#1461)", () => {
  it('endsWithItsOwnReadBack: a read-back refused ends it, and the page is told by one more version', async () => {
    const f = fakeTransport()
    let refuse: (() => void) | undefined
    ;(f.transport as { transcriptGet: unknown }).transcriptGet = () => new Promise((_, reject) => (refuse = () => reject(new Error('transcript_gone'))))
    const conn = useSessionConnection(() => f.transport)
    await conn.connect({ cols: 80, rows: 24 })
    conn.transcript.welcome({ way: 'protocol', transcript: { first: 1, last: 9, mark: 9 } })
    f.owner.transcript({ t: 'page', entries: [{ seq: 9, mark: 9, rev: 0, at: '2026-12-29T00:00:00Z', kind: 'text', turn: 1, text: 'x' }], first: 1, last: 9, more: true })
    expect(conn.transcript.due).not.toBeNull()
    const was = conn.transcriptVersion.value
    await vi.waitFor(() => expect(refuse).toBeDefined())
    refuse!()
    await vi.waitFor(() => expect(conn.transcript.due).toBeNull())
    await vi.waitFor(() => expect(conn.transcriptVersion.value).toBeGreaterThan(was))
  })
})

describe("a replay's page refused (#1461)", () => {
  it('tellsThePage: what it holds is not taken, and the page is told that the chat is no longer read in', async () => {
    const f = fakeTransport()
    const conn = useSessionConnection(() => f.transport)
    await conn.connect({ cols: 80, rows: 24 })
    conn.transcript.welcome({ way: 'protocol', transcript: { first: 1, last: 9, mark: 9 } })
    const was = conn.transcriptVersion.value
    f.owner.transcript({ t: 'page', entries: [{ seq: 9 }] as never, first: 1, last: 9 })
    expect(conn.transcript.due).toBeNull()
    expect(conn.transcript.entries.size).toBe(0)
    expect(conn.transcriptVersion.value).toBeGreaterThan(was)
  })
})

describe('one read of the history at a time (#1415)', () => {
  const entry = (seq: number, over = {}) => ({ seq, mark: seq, rev: 0, at: '2026-12-29T00:00:00Z', kind: 'text' as const, turn: 1, text: `words ${seq}`, ...over })
  const run = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => entry(from + i))
  /** An owner that holds entries 1 to `last` and answers each read by hand, five entries a page. */
  function owner(last: number) {
    const f = fakeTransport()
    const asked: TranscriptRequest[] = []
    const waiting: Array<() => void> = []
    ;(f.transport as { transcriptGet: unknown }).transcriptGet = (req: TranscriptRequest) => {
      asked.push(req)
      return new Promise((resolve) =>
        waiting.push(() => {
          const entries = req.after !== undefined ? run(req.after + 1, last) : run(Math.max(1, req.before! - 5), req.before! - 1)
          resolve({ t: 'page', entries, first: 1, last, more: req.after === undefined && (entries[0]?.seq ?? 1) > 1 })
        }),
      )
    }
    const settle = () => new Promise((r) => setTimeout(r))
    return { ...f, asked, waiting, answer: async () => (waiting.shift()?.(), await settle()), replay: async (from: number, to: number, top = last) => (f.owner.transcript({ t: 'page', entries: run(from, to), first: 1, last: top, more: true }), await settle()) }
  }

  it('asksForEachPageOnce: two replay pages that say more start one read back, in order, the mark held until its last page', async () => {
    const o = owner(30)
    const conn = useSessionConnection(() => o.transport)
    await conn.connect({ cols: 80, rows: 24 })
    await o.replay(20, 24)
    await o.replay(25, 30)
    // The first page does not hold the last entry, so the first read starts at the top; the second page overtakes it.
    for (let i = 0; i < 5; i++) {
      expect(conn.transcript.mark).toBe(0)
      expect(conn.transcript.gap).not.toBeNull()
      await o.answer()
    }
    expect(o.asked.map((r) => r.before)).toEqual([31, 20, 15, 10, 5])
    expect(conn.transcript.list().map((e) => e.seq)).toEqual(run(1, 30).map((e) => e.seq))
    expect([conn.transcript.gap, conn.transcript.mark]).toEqual([null, 30])
    // A page that opens a gap once a read back has ended starts a new one.
    await o.replay(28, 30)
    expect(o.asked).toHaveLength(6)
  })

  it('coversWhatAPageAdds: a page that lowers the gap while a read is on its way is read below as well', async () => {
    const o = owner(30)
    const conn = useSessionConnection(() => o.transport)
    await conn.connect({ cols: 80, rows: 24 })
    await o.replay(25, 30)
    await o.replay(12, 24)
    for (let i = 0; i < 4; i++) await o.answer()
    expect(o.asked.map((r) => r.before)).toEqual([25, 12, 7, 2])
    expect(conn.transcript.list()).toHaveLength(30)
    expect([conn.transcript.gap, conn.transcript.mark]).toEqual([null, 30])
  })

  it('startsItsOwnOnAConnectionMadeAnew: while the old one is still ending, whose late answer changes nothing', async () => {
    const [old, anew] = [owner(30), owner(30)]
    const made = [old, anew]
    const conn = useSessionConnection(() => made.shift()!.transport)
    await conn.connect({ cols: 80, rows: 24 })
    await old.replay(6, 30)
    await conn.connect({ cols: 80, rows: 24 })
    await anew.replay(20, 30)
    expect(anew.asked.map((r) => r.before)).toEqual([6])
    // The last page of the history, from the connection that is gone: the gap is the new connection's to close.
    await old.answer()
    expect([conn.transcript.gap, conn.transcript.mark]).toEqual([6, 0])
    // Nor does the old one's end let a second read start beside the new connection's.
    await anew.replay(20, 30)
    expect(anew.asked).toHaveLength(1)
    await anew.answer()
    expect([conn.transcript.gap, conn.transcript.mark]).toEqual([null, 30])
    expect(conn.transcript.list()).toHaveLength(30)
  })

  it('readsWhatTheTerminalAddedMeanwhile: a return from the terminal while the history is read reads its own window, not the history again', async () => {
    const o = owner(32)
    const conn = useSessionConnection(() => o.transport)
    await conn.connect({ cols: 80, rows: 24 })
    o.owner.control({ t: 'welcome', role: 'control', way: 'protocol' } as unknown as Welcome)
    await o.replay(12, 30, 30)
    o.owner.control({ t: 'way', way: 'terminal' } as unknown as ControlMessage)
    o.owner.control({ t: 'way', way: 'protocol' } as unknown as ControlMessage)
    for (let i = 0; i < 4; i++) await o.answer()
    expect(o.asked.map((r) => r.after ?? -r.before!)).toEqual([-12, 30, -7, -2])
    expect(conn.transcript.list()).toHaveLength(32)
    expect([conn.transcript.gap, conn.transcript.mark]).toEqual([null, 32])
  })
})
