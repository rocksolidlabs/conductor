import { shallowRef, ref, type Ref, type ShallowRef } from 'vue'
import { MAX_TRANSCRIPT_IN_FLIGHT, validFresh, validWay, type AgentCommand, type KEY_ESCAPE, type ChatPost, type ChatSend, type ControlMessage, type FileGetExtra, type FileResponse, type FileWriteOptions, type HeldAct, type NvimEvent, type NvimSwapChoice, type PermissionAnswer, type Role, type SessionWay, type TranscriptMessage, type TranscriptReply, type TranscriptRequest, type Welcome } from '~/utils/protocol'
import type { CloseInfo, HelloAsk, TerminalTransport } from '~/utils/transport/types'
import type { LaneWire } from '~/utils/transport/decide'
import { ReplyError, type QuestionReply } from '~/utils/reply'
import { limitReads, Transcript } from '~/utils/transcript'

/**
 * One connection to a session, whichever way the session runs (docs/plans/chat-or-terminal.md, design 11): the transport, the
 * control messages it brings and the requests a page makes over it (files, saves, Neovim, the people's chat, answers, a chat's reads
 * and Stop). The views are its consumers: the terminal draws its output (TerminalView), a chat its TRANSCRIPT frames (row 7's
 * ChatView), and a move between ways (the `way` message) changes which one shows on the same connection, never a second one.
 */
export interface SessionConnection {
  /** The transport of the connection made last; undefined before the first connect and after disconnect. */
  readonly transport: ShallowRef<TerminalTransport | undefined>
  /** The role the owner gave this connection, and whether it may read files (the welcome's). */
  readonly role: Ref<Role | ''>
  readonly fileView: Ref<boolean>
  readonly welcome: ShallowRef<Welcome | undefined>
  /** How the session runs now (the welcome's `way`, then each `way` message), the move noted and the sentence that goes with it. */
  readonly way: Ref<SessionWay>
  readonly noted: Ref<SessionWay | ''>
  readonly why: Ref<string>
  /**
   * A move between ways is under way, whatever began it (a press in any window, a move noted until it could be made, a chat going
   * back by itself): the welcome's `moving`, then each `way` message's. The window sends the session no size and no keys meanwhile.
   */
  readonly moving: Ref<boolean>
  /**
   * The way the move under way goes to, '' while none is: the other way than the session ran when this window was told the move had
   * begun (its way message), kept until a message says the move is over, across a connection made again meanwhile. The server's
   * messages say the way the session runs, which a move changes before its end; the direction is the one it began with. A window
   * welcomed while a move runs, told no direction before, is told none: '' until the move's end.
   */
  readonly movingTo: Ref<SessionWay | ''>
  /**
   * The session opens in Chat (a launch as Chat that carried no first message): its terminal runs until the agent's own program draws
   * its prompt, and it then moves to a fresh chat by itself. The welcome's `opens` on a terminal, then each `way` message's (one without
   * it says the opening is over). `opensShown`: its terminal is shown meanwhile, the agent's own program asking first (only beside
   * `opens`). Kept across a connection made again until its welcome says otherwise: a reconnect never flashes the terminal.
   */
  readonly opens: Ref<boolean>
  readonly opensShown: Ref<boolean>
  /**
   * The session can still take a fresh move to Chat, as the server says it (the welcome's `fresh` on a terminal, then each `way` or `fresh`
   * message's): nothing written to its terminal yet and no turn begun. While it holds, the terminal keeps a pointer's moves with no
   * button held from the program (movesKeptFresh). False from an older server, which says none.
   */
  readonly fresh: Ref<boolean>
  /**
   * Whether this connection may send a line for the agent to expand (I19, UX3 R10): the welcome's `expand`, then each `way`
   * message's (one without it withdraws it). The server's word alone: false at every new connection until its welcome says so.
   */
  readonly expand: Ref<boolean>
  /**
   * This connection's lines cannot reach the chat (a Codex chat's, from any connection but the operator's own chat connection): the
   * welcome's `noMessage` on a chat, then each `way` message's. The server's word alone: false at every new connection until its
   * welcome says so.
   */
  readonly noMessage: Ref<boolean>
  /**
   * The agent's own commands as the owner sent them to this connection (UX3 R11: the TRANSCRIPT message `commands`, the operator's
   * own chat connection alone): the whole list, a higher `rev` replacing it, an empty one meaning none. Null until one comes, and
   * again at every welcome and at a move to the terminal: the page keeps no list of its own.
   */
  readonly commands: ShallowRef<{ rev: number; list: AgentCommand[]; more: boolean } | null>
  /**
   * A chat's transcript as this page holds it (utils/transcript.ts), across the connections made again: the highest mark it holds is
   * the next hello's `transcriptAfter`, so a connection made again is sent only what changed after it. `transcriptVersion` rises with
   * every change, for a view to redraw by.
   */
  readonly transcript: Transcript
  readonly transcriptVersion: Ref<number>
  /** Makes a fresh transport and connects it with hello (the transport's own connect), the one before closed. */
  connect(hello: HelloAsk): Promise<Welcome>
  disconnect(): void
  /** Whether the connection is open. */
  open(): boolean
  /** The terminal's output (OUTPUT and SCROLLBACK, replay true for the latter), every control message, a chat's TRANSCRIPT frames, the close. */
  onOutput(cb: (data: Uint8Array, replay: boolean) => void): () => void
  onControl(cb: (msg: ControlMessage) => void): () => void
  onTranscript(cb: (msg: TranscriptMessage) => void): () => void
  onClose(cb: (info: CloseInfo, transport: TerminalTransport) => void): () => void
  requestFile(path: string, stat?: boolean, extra?: FileGetExtra): Promise<FileResponse>
  writeFile(path: string, data: Uint8Array, opts?: FileWriteOptions): Promise<FileResponse>
  nvimOpen(path: string): Promise<NvimEvent>
  nvimInput(id: string, keys: string, seq?: number): void
  nvimSwap(id: string, choice: NvimSwapChoice): void
  nvimClose(id: string, discard?: boolean): void
  /**
   * Whether the session takes a size or keys from this window now (`takesTerminal`): the connection open, the session in its terminal
   * and no move under way (the welcome's and each `way` message's `moving`: "a window sends the session no size and no keys
   * meanwhile"). Every size and every key a view sends goes through it, in sendInput and resize.
   */
  takesTerminal(): boolean
  /** Keys to the terminal; false when not sent (not open, a chat, a move under way: takesTerminal). */
  sendInput(data: Uint8Array): boolean
  /**
   * A standalone Escape named as that key (`key`), in its turn among the keys sendInput sends; false when not sent: as sendInput (not
   * open, a chat, a move under way: takesTerminal), or an owner whose welcome does not say `escapeKey`.
   */
  sendKey(key: typeof KEY_ESCAPE): boolean
  submit(text: string): boolean
  /** A message with the owner's word on it (a chat's: `submit_ok` once the agent took it, or the owner's refusal in its words). */
  submitAcked(text: string, opts?: { expand?: boolean; untilClosed?: boolean; entry?: (seq: number) => void }): Promise<boolean>
  answer(reply: QuestionReply, opts?: { sent?: () => void }): Promise<boolean>
  chat(post: ChatPost): boolean
  chatSend(send: ChatSend): boolean
  /** The lane of a decision link's connection, null otherwise. */
  lane(): LaneWire | null
  /** The size this window gives the session, `take` to take it (Fit to my window); false when not sent (takesTerminal). */
  resize(cols: number, rows: number, take?: boolean): boolean
  ping(): void
  transcriptGet(req: TranscriptRequest): Promise<TranscriptReply>
  interrupt(): Promise<boolean>
  heldLine(seq: number, rev: number, act: HeldAct): Promise<boolean>
  /** The operator's answer to a chat's permission request (the welcome's `permissionAnswer` says this connection may). */
  permissionAnswer(a: Omit<PermissionAnswer, 't' | 'reqId'>): Promise<boolean>
}

const otherWay = (w: SessionWay): SessionWay => (w === 'terminal' ? 'protocol' : 'terminal')

/** The connection of one session's view: what TerminalView holds, split from its terminal. */
export function useSessionConnection(createTransport: () => TerminalTransport): SessionConnection {
  const transport = shallowRef<TerminalTransport>()
  const role = ref<Role | ''>('')
  const fileView = ref(false)
  const welcome = shallowRef<Welcome>()
  const way = ref<SessionWay>('terminal')
  const noted = ref<SessionWay | ''>('')
  const why = ref('')
  const moving = ref(false)
  const movingTo = ref<SessionWay | ''>('')
  // A move this connection was welcomed into, told no direction: its way messages until the move's end say none either.
  let movingUntold = false
  const opens = ref(false)
  const opensShown = ref(false)
  const fresh = ref(false)
  const expand = ref(false)
  const noMessage = ref(false)
  const commands = shallowRef<{ rev: number; list: AgentCommand[]; more: boolean } | null>(null)
  const transcript = new Transcript()
  const transcriptVersion = ref(0)
  const outputs = new Set<(data: Uint8Array, replay: boolean) => void>()
  const controls = new Set<(msg: ControlMessage) => void>()
  const transcripts = new Set<(msg: TranscriptMessage) => void>()
  const closes = new Set<(info: CloseInfo, transport: TerminalTransport) => void>()
  const listen = <T>(set: Set<T>, cb: T) => {
    set.add(cb)
    return () => void set.delete(cb)
  }

  function control(t: TerminalTransport, msg: ControlMessage) {
    if (transport.value !== t) return
    if (msg.t === 'welcome') {
      welcome.value = msg
      role.value = msg.role
      fileView.value = msg.fileView
      way.value = msg.way === 'protocol' ? 'protocol' : 'terminal'
      noted.value = msg.noted === 'terminal' || msg.noted === 'protocol' ? msg.noted : ''
      why.value = ''
      moving.value = msg.moving === true && noted.value === ''
      // A connection made again keeps the direction it was told; one welcomed into a move is told none.
      movingUntold = moving.value && !movingTo.value
      if (!moving.value) movingTo.value = ''
      // Only a terminal's welcome says it opens, and opensShown only beside opens.
      opens.value = msg.way !== 'protocol' && msg.opens === true
      opensShown.value = opens.value && msg.opensShown === true
      // Only a terminal's welcome says it, and never beside a move under way.
      fresh.value = msg.way !== 'protocol' && msg.moving !== true && msg.fresh === true
      expand.value = msg.expand === true
      // Only a chat's welcome says it, and never beside expand.
      noMessage.value = msg.way === 'protocol' && msg.noMessage === true && msg.expand !== true
      commands.value = null
      transcript.welcome(msg)
      transcriptVersion.value = transcript.version
    } else if (msg.t === 'way') {
      // A way message past its bounds is not acted on.
      if (!validWay(msg)) return
      way.value = msg.way
      noted.value = msg.noted ?? ''
      why.value = msg.why ?? ''
      moving.value = msg.moving === true
      if (!moving.value) movingUntold = false
      movingTo.value = moving.value ? movingTo.value || (movingUntold ? '' : otherWay(msg.way)) : ''
      opens.value = msg.opens === true
      opensShown.value = msg.opensShown === true
      fresh.value = msg.fresh === true
      expand.value = msg.expand === true
      noMessage.value = msg.noMessage === true
      // The owner sends no entry while the session runs in its terminal: what it added meanwhile (the move's notice) is read back as
      // it comes back to the chat on this connection.
      if (msg.way === 'terminal') {
        transcript.leave()
        commands.value = null
      }
      else if (transcript.rejoin()) readBack(true)
    } else if (msg.t === 'fresh') {
      // A fresh message past its bounds is not acted on, nor one saying true where a way message may not: on a chat, or while a move is
      // under way. The fact alone: nothing else the connection holds changes.
      if (!validFresh(msg) || (msg.fresh && (way.value !== 'terminal' || moving.value))) return
      fresh.value = msg.fresh
    }
    for (const cb of controls) cb(msg)
  }

  /**
   * The reads of the connection made last, the history's and the parts' alike: each waits its turn among the connection's
   * MAX_TRANSCRIPT_IN_FLIGHT in this one place, none refused for it.
   */
  let read: TerminalTransport['transcriptGet'] = () => Promise.reject(new ReplyError('not_connected', 'not connected'))

  /** The connection whose history is being read back: one read back at a time, which covers what a page adds to the gap meanwhile. */
  let reading: TerminalTransport | undefined

  /**
   * Reads back the gap the transcript holds, on the connection made last. While one runs there, only `window`, what the session added
   * in its terminal, is read beside it. An answer of a connection made before changes nothing: the gap is the new one's to close.
   */
  function readBack(window = false) {
    const t = transport.value
    if (!t || (reading === t && !window)) return
    const get = read
    const own = (req: TranscriptRequest) => get(req).then((r) => (transport.value === t ? r : Promise.reject(new ReplyError('closed', 'a connection made before'))))
    const beside = reading === t
    reading = t
    void (beside ? transcript.readAway(own) : transcript.readBack(own))
      .catch(() => undefined)
      .finally(() => {
        if (!beside && reading === t) reading = undefined
        if (!beside && transport.value === t) transcript.readIn()
        transcriptVersion.value = transcript.version
      })
  }

  function disconnect() {
    const t = transport.value
    transport.value = undefined
    t?.close()
  }

  async function connect(hello: HelloAsk): Promise<Welcome> {
    disconnect()
    const t = createTransport()
    transport.value = t
    read = limitReads((req: TranscriptRequest) => t.transcriptGet(req), MAX_TRANSCRIPT_IN_FLIGHT)
    role.value = ''
    welcome.value = undefined
    expand.value = false
    noMessage.value = false
    moving.value = false
    commands.value = null
    t.onOutput((data, replay) => {
      if (transport.value !== t) return
      for (const cb of outputs) cb(data, replay)
    })
    t.onControl((msg) => control(t, msg))
    t.onTranscript((msg) => {
      if (transport.value !== t) return
      if (transcript.take(msg)) {
        transcriptVersion.value = transcript.version
        // A replay that left changes out is read back before its mark is held (see Chat sessions: `more`).
        if (msg.t === 'page' && msg.more && transcript.gap !== null) readBack()
      } else transcriptVersion.value = transcript.version
      // The agent's commands: the whole list each time, a higher rev replacing the one held.
      if (msg.t === 'commands' && (!commands.value || msg.rev > commands.value.rev)) commands.value = { rev: msg.rev, list: msg.commands, more: !!msg.more }
      for (const cb of transcripts) cb(msg)
    })
    // The resume point the page holds goes with the hello of the connection made now.
    t.transcriptFrom(transcript.mark)
    t.onClose((info) => {
      for (const cb of closes) cb(info, t)
    })
    return t.connect(hello)
  }

  const open = () => transport.value?.state.value === 'open'
  const takesTerminal = () => open() && way.value === 'terminal' && !moving.value
  const notConnected = () => Promise.reject(new Error('not connected'))
  return {
    transport,
    role,
    fileView,
    welcome,
    way,
    noted,
    why,
    moving,
    movingTo,
    opens,
    opensShown,
    fresh,
    expand,
    noMessage,
    commands,
    transcript,
    transcriptVersion,
    connect,
    disconnect,
    open,
    takesTerminal,
    onOutput: (cb) => listen(outputs, cb),
    onControl: (cb) => listen(controls, cb),
    onTranscript: (cb) => listen(transcripts, cb),
    onClose: (cb) => listen(closes, cb),
    requestFile: (path, stat = false, extra = {}) => transport.value?.requestFile(path, stat, extra) ?? notConnected(),
    writeFile: (path, data, opts) => transport.value?.writeFile(path, data, opts) ?? notConnected(),
    nvimOpen: (path) => transport.value?.nvimOpen(path) ?? notConnected(),
    nvimInput: (id, keys, seq) => transport.value?.nvimInput(id, keys, seq),
    nvimSwap: (id, choice) => transport.value?.nvimSwap(id, choice),
    nvimClose: (id, discard) => transport.value?.nvimClose(id, discard),
    sendInput(data) {
      if (!takesTerminal()) return false
      transport.value!.sendInput(data)
      return true
    },
    sendKey(key) {
      if (!takesTerminal() || welcome.value?.escapeKey !== true) return false
      transport.value!.sendKey(key)
      return true
    },
    submit: (text) => open() && transport.value!.submit(text),
    submitAcked: (text, opts = {}) => (open() ? transport.value!.submitAcked(text, { ...(opts.expand ? { expand: true } : {}), ...(opts.untilClosed ? { untilClosed: true } : {}), ...(opts.entry ? { entry: opts.entry } : {}) }) : Promise.reject(new ReplyError('not_connected', 'not connected'))),
    answer(reply, opts = {}) {
      if (!open()) return Promise.reject(new ReplyError('not_connected', 'not connected'))
      return transport.value!.answer(reply, opts)
    },
    chat(post) {
      if (!open()) return false
      transport.value!.chat(post)
      return true
    },
    chatSend(send) {
      if (!open()) return false
      transport.value!.chatSend(send)
      return true
    },
    lane: () => (transport.value?.decisions ? transport.value : null),
    resize(cols, rows, take) {
      if (!takesTerminal()) return false
      transport.value!.resize(cols, rows, take)
      return true
    },
    ping: () => transport.value?.ping(),
    transcriptGet: (req) => (transport.value ? read(req) : Promise.reject(new ReplyError('not_connected', 'not connected'))),
    interrupt: () => transport.value?.interrupt() ?? Promise.reject(new ReplyError('not_connected', 'not connected')),
    heldLine: (seq, rev, act) => transport.value?.heldLine(seq, rev, act) ?? Promise.reject(new ReplyError('not_connected', 'not connected')),
    permissionAnswer: (a) => transport.value?.permissionAnswer(a) ?? Promise.reject(new ReplyError('not_connected', 'not connected')),
  }
}
