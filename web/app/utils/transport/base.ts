import { ref, type Ref } from 'vue'
import {
  ChunkAssembler,
  CONTROL_TOO_LARGE,
  controlFits,
  FrameType,
  ProtoVersion,
  decodeDecision,
  decodeFile,
  decodeTranscript,
  MAX_TRANSCRIPT_IN_FLIGHT,
  partBytes,
  transcriptRequestValid,
  permissionAnswerValid,
  validWay,
  ERR_NOT_ANSWERER,
  decodeFrame,
  decisionRequestValid,
  encodeControl,
  encodeDecide,
  encodeFileWrite,
  encodeInput,
  encodeKey,
  type KEY_ESCAPE,
  encodeText,
  decodeSubmitEntry,
  MAX_WRITE_BYTES,
  MAX_WRITE_HEADER,
  parseJSON,
  TOO_LONG,
  writeParts,
  type ChatPost,
  type ChatSend,
  type ControlMessage,
  type DecideOkMsg,
  type DecisionReply,
  type DecisionRequest,
  type FileResponse,
  type FileWriteOptions,
  type NvimSwapChoice,
  type TranscriptMessage,
  type PermissionAnswer,
  type TranscriptReply,
  type TranscriptRequest,
  type TransportKind,
  type Welcome,
} from '../protocol'
import { ANSWER_WAIT_SECONDS, answerMessage, NO_QUESTION, ReplyError, type QuestionReply } from '../reply'
import { rttFromPong } from './rtt'
import { LaneError, LaneLocal, type LaneAsk, type LaneDecide } from './decide'
import type { CloseInfo, HelloAsk, TerminalTransport, TransportState } from './types'
import { frameSeam } from './frameSeam'

const FILE_TIMEOUT_MS = 20000
/** How long an nvim_open may take: Neovim loading the person's config. */
const NVIM_OPEN_TIMEOUT_MS = 20_000
/**
 * How long an answer waits for the owner's word: past the owner's own waits (a keystroke's 10 s, a line's 10 s, on a host from its
 * arrival), so that an answer queued behind another write is not given up while the owner still has it; past it, the page says
 * it was not confirmed.
 */
export const ANSWER_TIMEOUT_MS = ANSWER_WAIT_SECONDS * 1000
/**
 * How long a lane read waits for its reply, and a decide for its receipt: the owner answers every one (docs/protocol.md, Decision
 * links), so these bound a hang alone. A decide given up on may have been taken: the page says so, and asks again under its opId.
 */
export const LANE_READ_TIMEOUT_MS = 30_000
export const DECIDE_TIMEOUT_MS = 60_000
/** How long a chat's read waits for its reply: the owner answers every one from memory, so this bounds a hang alone. */
export const TRANSCRIPT_READ_TIMEOUT_MS = 30_000

/**
 * Shared frame handling for both transports: listener registration, the
 * welcome handshake, file request correlation and chunk reassembly.
 * Subclasses provide the wire (WebSocket or data channel).
 */
export abstract class BaseTransport implements TerminalTransport {
  readonly kind: Ref<TransportKind>
  readonly state: Ref<TransportState> = ref('idle')
  readonly rtt: Ref<number | null> = ref(null)

  protected outputCbs: Array<(data: Uint8Array, replay: boolean) => void> = []
  protected controlCbs: Array<(msg: ControlMessage) => void> = []
  protected closeCbs: Array<(info: CloseInfo) => void> = []
  protected pendingFiles = new Map<string, { resolve: (r: FileResponse) => void; reject: (e: Error) => void; timer: number }>()
  /** nvim_open requests waiting for their `opened` or `error` event, by reqId (design round 12, F8). */
  protected nvimOpens = new Map<string, { resolve: (ev: NvimEvent) => void; reject: (e: Error) => void; timer: number }>()
  /** Answers waiting for the owner's word (`answer_ok`, or an `error` naming them), by reqId. */
  protected answers = new Map<string, { resolve: (taken: boolean) => void; reject: (e: Error) => void; timer: number; entry?: (seq: number) => void }>()
  /** The owner's welcome said `answer`: it takes replies that name their question. */
  protected takesAnswers = false
  /** The owner's welcome said `submitAck`: it answers a submit that names its request (#322). */
  protected acksSubmits = false
  /** The owner's welcome said `submitEntry`: a submit may ask which entry it made. */
  protected givesEntries = false
  /** The owner's welcome said `decisions`: this connection is a decision link's, and takes the lane (decide.ts). */
  protected takesDecisions = false
  /** Lane reads waiting for their DECISION frame and decides for their `decide_ok`, by reqId; a `decide_refused` settles either. */
  protected laneWaits = new Map<string, { resolve: (v: unknown) => void; reject: (e: Error) => void; timer: number; decide: boolean }>()
  protected chunks = new ChunkAssembler()
  /** Who hears a chat's TRANSCRIPT frames: each entry as it changes, and the replay's pages after ready (see Chat sessions). */
  protected transcriptCbs: Array<(msg: TranscriptMessage) => void> = []
  /** A chat's reads waiting for their reply (a page or a part), or an `error` naming them, by reqId. */
  protected transcriptWaits = new Map<string, { resolve: (r: TranscriptReply) => void; reject: (e: Error) => void; timer: number }>()
  /** The owner's welcome said `interrupt`: it takes a chat's Stop. */
  protected takesInterrupt = false
  /** The owner's welcome said `permissionAnswer`: this connection is the operator's own, which answers a chat's permission requests. */
  protected takesPermissionAnswer = false
  /** The session moved to its chat on this connection, after a welcome that was its terminal's: the owner judges each answer. */
  protected movedToChat = false
  /** The highest mark of the transcript this connection holds, which its hello carries: a connection made again is sent what changed after it. */
  protected transcriptMark = 0
  protected lastError?: { code: string; message: string }
  protected welcomeResolve?: (w: Welcome) => void
  protected welcomeReject?: (e: Error) => void
  protected closed = false
  private reqCounter = 0

  /** Display name sent in the hello; a label other viewers see, not authentication. */
  protected name = ''
  /** A quiet connection, for a run's chat alone (`hello.chatOnly`): no scrollback or output, not a viewer of the session. */
  protected chatOnly = false

  constructor(kind: TransportKind, opts: { name?: string; chatOnly?: boolean } = {}) {
    this.kind = ref(kind)
    this.name = (opts.name ?? '').trim().slice(0, 40)
    this.chatOnly = !!opts.chatOnly
  }

  abstract connect(hello: HelloAsk): Promise<Welcome>
  protected abstract send(frame: Uint8Array<ArrayBuffer>): void
  abstract close(): void

  sendInput(data: Uint8Array): void {
    if (this.state.value !== 'open') return
    this.send(encodeInput(data))
  }

  sendKey(key: typeof KEY_ESCAPE): void {
    if (this.state.value !== 'open') return
    this.send(encodeKey(key))
  }

  submit(text: string): boolean {
    if (this.state.value !== 'open') return false
    return this.sendFitting(encodeControl({ t: 'submit', text }))
  }

  /** Sends a CONTROL frame within MAX_CONTROL as encoded; one past it is not sent (the owner would read none of it): false. */
  private sendFitting(frame: Uint8Array<ArrayBuffer>): boolean {
    if (!controlFits(frame)) return false
    this.send(frame)
    return true
  }

  /**
   * A line typed with the owner's word on it (#322): to an owner whose welcome said `submitAck`, a `submit` naming a request,
   * settled true on its `submit_ok`, or with a ReplyError carrying the owner's code (`not_sent`: `unlessWaiting` held it back from
   * a session that asks, nothing typed; `input_failed`: typed and not entered), the connection's end, or no word in
   * ANSWER_TIMEOUT_MS. To an older owner it goes as a plain `submit` and settles false at once. A line whose frame would pass
   * MAX_CONTROL as encoded is not sent: a ReplyError coded TOO_LONG, in CONTROL_TOO_LARGE's words.
   *
   * `untilClosed` waits for the owner's word as long as the connection lives, with no timer of the page's: the owner's
   * `submit_ok` comes at the agent's acknowledgement, up to its AcceptWait (30 s) after the write, later than ANSWER_TIMEOUT_MS. Its
   * waiter leaves at that word or at the connection's end (`closed`), as every waiter does at a close. Only a caller that says
   * the wait itself (a session's first line, usePendingLine) passes it.
   *
   * `entry`, where the owner's welcome said `submitEntry`, asks `wantEntry`: the owner's `submit_entry` for this request is handed to
   * it with the entry's seq, without settling the request, whose own word still comes, before or after it.
   */
  submitAcked(text: string, opts: { unlessWaiting?: boolean; expand?: boolean; untilClosed?: boolean; entry?: (seq: number) => void } = {}): Promise<boolean> {
    if (this.state.value !== 'open') return Promise.reject(new ReplyError('not_connected', 'not connected'))
    if (!this.acksSubmits) {
      if (!this.submit(text)) return Promise.reject(new ReplyError(TOO_LONG, CONTROL_TOO_LARGE))
      return Promise.resolve(false)
    }
    const reqId = `s${(++this.reqCounter).toString(36)}`
    // `expand` (I19) only where the caller asks for it; an older owner, which acknowledges nothing, is sent the plain submit above.
    const asksEntry = !!opts.entry && this.givesEntries
    const frame = encodeControl({ t: 'submit', text, reqId, ...(opts.unlessWaiting ? { unlessWaiting: true } : {}), ...(opts.expand ? { expand: true } : {}), ...(asksEntry ? { wantEntry: true } : {}) })
    if (!controlFits(frame)) return Promise.reject(new ReplyError(TOO_LONG, CONTROL_TOO_LARGE))
    return new Promise((resolve, reject) => {
      const timer = opts.untilClosed
        ? 0
        : window.setTimeout(() => {
            this.answers.delete(reqId)
            reject(new ReplyError('no_word', 'the session did not say whether it typed the line'))
          }, ANSWER_TIMEOUT_MS)
      this.answers.set(reqId, { resolve, reject, timer, ...(asksEntry ? { entry: opts.entry } : {}) })
      this.send(frame)
    })
  }

  /**
   * Replies to an agent's question. To an owner whose welcome said `answer`, a reply naming its question goes as `answer` and settles
   * with the owner's word: true once taken, a ReplyError with the owner's code when refused (`question_answered`: the question no
   * longer waits, nothing was sent), the connection's end, or no word in ANSWER_TIMEOUT_MS; one that names no question it could
   * take is not sent (`no_question`): unguarded keys could land on another question. To an older owner it goes as keys or a submit,
   * as before, and settles false at once: nothing will say whether it was taken. A line whose frame would pass MAX_CONTROL as
   * encoded is not sent: a ReplyError coded TOO_LONG, in CONTROL_TOO_LARGE's words. `sent` is called as the reply leaves the page
   * (its frame written), before any word on it: a reply refused or never sent never calls it.
   */
  answer(reply: QuestionReply, opts: { sent?: () => void } = {}): Promise<boolean> {
    if (this.state.value !== 'open') return Promise.reject(new ReplyError('not_connected', 'not connected'))
    if (!this.takesAnswers) {
      if ('input' in reply) this.sendInput(encodeText(reply.input))
      else if (!this.submit(reply.text)) return Promise.reject(new ReplyError(TOO_LONG, CONTROL_TOO_LARGE))
      opts.sent?.()
      return Promise.resolve(false)
    }
    const reqId = reply.reqId && !this.answers.has(reply.reqId) ? reply.reqId : `a${(++this.reqCounter).toString(36)}`
    const msg = answerMessage(reply, reqId)
    if (!msg) return Promise.reject(new ReplyError(NO_QUESTION, 'the page does not know which question this reply is for'))
    const frame = encodeControl({ ...msg })
    if (!controlFits(frame)) return Promise.reject(new ReplyError(TOO_LONG, CONTROL_TOO_LARGE))
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.answers.delete(reqId)
        reject(new ReplyError('no_word', 'the session did not say whether it took the reply'))
      }, ANSWER_TIMEOUT_MS)
      this.answers.set(reqId, { resolve, reject, timer })
      this.send(frame)
      opts.sent?.()
    })
  }

  /** The owner's last welcome said `decisions`: the lane may be asked. */
  get decisions(): boolean {
    return this.takesDecisions && this.state.value === 'open'
  }

  /**
   * A lane read (docs/protocol.md, Decision links): a control naming a fresh reqId, settled by the DECISION frame naming it, or a
   * LaneError: the owner's `decide_refused` with its code, the connection's end (`closed`), no reply in LANE_READ_TIMEOUT_MS
   * (`no_word`), or nothing sent (`not_sent`: not open, the welcome said no `decisions`, or the request is past its bounds,
   * `invalid`).
   */
  laneRequest(m: LaneAsk): Promise<DecisionReply> {
    if (!this.decisions) return Promise.reject(new LaneError(LaneLocal.NotSent, 'not connected to a decision link'))
    const reqId = `l${(++this.reqCounter).toString(36)}`
    const msg = { ...m, reqId } as DecisionRequest
    if (!decisionRequestValid(msg)) return Promise.reject(new LaneError('invalid', 'the request is past its bounds'))
    return this.laneWait<DecisionReply>(reqId, false, LANE_READ_TIMEOUT_MS, () => this.send(encodeControl(msg as unknown as Record<string, unknown>)))
  }

  /**
   * One action on an item, a DECIDE frame naming a fresh reqId: settled by `decide_ok` (its receipt), or a LaneError as a read is.
   * A decide that is `closed` or `no_word` may have been taken: asked again under the same opId, the owner answers the first one's
   * receipt (`repeat`) and does nothing twice.
   */
  decide(m: LaneDecide): Promise<DecideOkMsg> {
    if (!this.decisions) return Promise.reject(new LaneError(LaneLocal.NotSent, 'not connected to a decision link'))
    const reqId = `d${(++this.reqCounter).toString(36)}`
    const frame = encodeDecide({ ...m, reqId })
    if (!frame) return Promise.reject(new LaneError('invalid', 'the action is past its bounds'))
    return this.laneWait<DecideOkMsg>(reqId, true, DECIDE_TIMEOUT_MS, () => this.send(frame))
  }

  private laneWait<T>(reqId: string, decide: boolean, ms: number, send: () => void): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.laneWaits.delete(reqId)
        reject(new LaneError(LaneLocal.NoWord, decide ? 'the owner did not say whether it took the action' : 'the owner did not answer'))
      }, ms)
      this.laneWaits.set(reqId, { resolve: resolve as (v: unknown) => void, reject, timer, decide })
      send()
    })
  }

  /** Settles the lane request reqId with ok (a reply) or err; false when none waits under it. */
  private settleLane(reqId: string, ok: unknown, err?: Error, decide?: boolean): boolean {
    const w = this.laneWaits.get(reqId)
    if (!w || (decide !== undefined && w.decide !== decide && !err)) return false
    this.laneWaits.delete(reqId)
    window.clearTimeout(w.timer)
    if (err) w.reject(err)
    else w.resolve(ok)
    return true
  }

  chat(post: ChatPost): void {
    if (this.state.value !== 'open') return
    this.send(encodeControl({ ...post, t: 'chat' }))
  }

  chatSend(send: ChatSend): void {
    if (this.state.value !== 'open') return
    this.send(encodeControl({ ...send, t: 'chat_send' }))
  }

  resize(cols: number, rows: number, take?: boolean): void {
    if (this.state.value !== 'open') return
    this.send(encodeControl(take ? { t: 'resize', cols, rows, take: true } : { t: 'resize', cols, rows }))
  }

  ping(): void {
    if (this.state.value !== 'open') return
    this.send(encodeControl({ t: 'ping', ts: Date.now() }))
  }

  nvimOpen(path: string): Promise<NvimEvent> {
    if (this.state.value !== 'open') return Promise.reject(new Error('not connected'))
    const reqId = `n${(++this.reqCounter).toString(36)}`
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.nvimOpens.delete(reqId)
        reject(new Error('neovim did not answer'))
      }, NVIM_OPEN_TIMEOUT_MS)
      this.nvimOpens.set(reqId, { resolve, reject, timer })
      this.send(encodeControl({ t: 'nvim_open', reqId, path }))
    })
  }
  nvimInput(id: string, keys: string, seq?: number): void {
    if (this.state.value !== 'open') return
    this.send(encodeControl(seq ? { t: 'nvim_input', id, keys, seq } : { t: 'nvim_input', id, keys }))
  }
  nvimSwap(id: string, choice: NvimSwapChoice): void {
    if (this.state.value !== 'open') return
    this.send(encodeControl({ t: 'nvim_swap', id, choice }))
  }
  nvimClose(id: string, discard?: boolean): void {
    if (this.state.value !== 'open') return
    this.send(encodeControl(discard ? { t: 'nvim_close', id, discard: true } : { t: 'nvim_close', id }))
  }

  writeFile(path: string, data: Uint8Array, opts: FileWriteOptions = {}): Promise<FileResponse> {
    if (this.state.value !== 'open') return Promise.reject(new Error('not connected'))
    if (data.length > MAX_WRITE_BYTES) return Promise.reject(new Error('a file saved from the editor is at most 1 MiB'))
    const reqId = `w${(++this.reqCounter).toString(36)}`
    // A part the owner cannot read is not answered, and a save is waited for while the connection lives: one whose header would pass
    // MAX_WRITE_HEADER (a very long path) is refused here, before anything is sent. The last part's offset is the longest.
    const longest = new TextEncoder().encode(JSON.stringify({ reqId, path, offset: data.length, total: data.length, baseSha256: opts.baseSha256, force: opts.force })).length
    if (longest > MAX_WRITE_HEADER) return Promise.reject(new Error('the path is too long to save from the editor'))
    return new Promise((resolve, reject) => {
      // A save is not given up on while the connection lives: the owner answers every one, written or refused, and one given up on
      // could still be written, its answer lost and the tab left on the old hash. After FILE_TIMEOUT_MS the page hears it is slow;
      // a connection that closes rejects it (emitClose).
      const timer = window.setTimeout(() => opts.onSlow?.(), FILE_TIMEOUT_MS)
      this.pendingFiles.set(reqId, { resolve, reject, timer })
      for (const [start, end] of writeParts(data.length)) {
        this.send(encodeFileWrite({ reqId, path, offset: start, total: data.length, baseSha256: opts.baseSha256, force: opts.force }, data.subarray(start, end)))
      }
    })
  }

  requestFile(path: string, stat = false, extra: FileGetExtra = {}): Promise<FileResponse> {
    if (this.state.value !== 'open') return Promise.reject(new Error('not connected'))
    const reqId = `f${(++this.reqCounter).toString(36)}`
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.pendingFiles.delete(reqId)
        reject(new Error('file request timed out'))
      }, FILE_TIMEOUT_MS)
      this.pendingFiles.set(reqId, { resolve, reject, timer })
      this.send(encodeControl({ t: 'file_get', reqId, path, stat, ...extra }))
    })
  }

  onOutput(cb: (data: Uint8Array, replay: boolean) => void): void {
    this.outputCbs.push(cb)
  }

  onControl(cb: (msg: ControlMessage) => void): void {
    this.controlCbs.push(cb)
  }

  onClose(cb: (info: CloseInfo) => void): void {
    this.closeCbs.push(cb)
  }

  protected helloFrame(hello: HelloAsk): Uint8Array<ArrayBuffer> {
    return encodeControl({
      t: 'hello',
      proto: ProtoVersion,
      cols: hello.cols,
      rows: hello.rows,
      client: 'web/1',
      ...(this.name ? { name: this.name } : {}),
      ...(this.chatOnly ? { chatOnly: true } : {}),
      ...(this.transcriptMark > 0 ? { transcriptAfter: this.transcriptMark } : {}),
      ...(hello.state ? { state: { format: hello.state.format, lines: hello.state.lines } } : {}),
    })
  }

  onTranscript(cb: (msg: TranscriptMessage) => void): void {
    this.transcriptCbs.push(cb)
  }

  /** The mark of the transcript the page holds, for a connection made anew (a new transport): its hello carries it. */
  transcriptFrom(mark: number): void {
    if (Number.isSafeInteger(mark) && mark > this.transcriptMark) this.transcriptMark = mark
  }

  /**
   * A chat's read: settled by the page or the part naming its reqId (a part's bytes decoded), or an Error carrying the owner's code
   * (`transcript_gone`, `too_many_requests`, `not_protocol`), the connection's end, or no reply in TRANSCRIPT_READ_TIMEOUT_MS. Not
   * sent past its bounds, or while MAX_TRANSCRIPT_IN_FLIGHT of this connection's wait.
   */
  transcriptGet(req: TranscriptRequest): Promise<TranscriptReply> {
    if (this.state.value !== 'open') return Promise.reject(new ReplyError('not_connected', 'not connected'))
    if (!transcriptRequestValid(req)) return Promise.reject(new ReplyError('invalid', 'the read is past its bounds'))
    if (this.transcriptWaits.size >= MAX_TRANSCRIPT_IN_FLIGHT) return Promise.reject(new ReplyError('too_many_requests', 'too many reads wait'))
    const reqId = `t${(++this.reqCounter).toString(36)}`
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.transcriptWaits.delete(reqId)
        reject(new ReplyError('no_word', 'the owner did not answer the read'))
      }, TRANSCRIPT_READ_TIMEOUT_MS)
      this.transcriptWaits.set(reqId, { resolve, reject, timer })
      this.send(encodeControl({ t: 'transcript_get', reqId, ...req }))
    })
  }

  /**
   * A chat's Stop, to an owner whose welcome said `interrupt`: settled true on `interrupt_ok` (the turn's end follows in the
   * transcript), or a ReplyError with the owner's code (`no_turn`, `read_only`, `not_protocol`), the connection's end, or no word.
   */
  interrupt(): Promise<boolean> {
    if (this.state.value !== 'open') return Promise.reject(new ReplyError('not_connected', 'not connected'))
    if (!this.takesInterrupt) return Promise.reject(new ReplyError('not_protocol', 'this session has no chat'))
    const reqId = `i${(++this.reqCounter).toString(36)}`
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.answers.delete(reqId)
        reject(new ReplyError('no_word', 'the session did not say whether it stopped the turn'))
      }, ANSWER_TIMEOUT_MS)
      this.answers.set(reqId, { resolve, reject, timer })
      this.send(encodeControl({ t: 'interrupt', reqId }))
    })
  }

  /**
   * The operator's answer to a chat's permission request (`permission_answer`), to an owner whose welcome said `permissionAnswer`:
   * settled true on `answer_ok` naming it (the verdict delivered), or a ReplyError with the owner's code (`stale_request`,
   * `question_answered`, `not_answerer`, `read_only`, `moving`), the connection's end, or no word. One past its bounds is not sent.
   */
  permissionAnswer(a: Omit<PermissionAnswer, 't' | 'reqId'>): Promise<boolean> {
    if (this.state.value !== 'open') return Promise.reject(new ReplyError('not_connected', 'not connected'))
    if (!this.takesPermissionAnswer && !this.movedToChat) return Promise.reject(new ReplyError(ERR_NOT_ANSWERER, 'Only the person who runs this server can answer.'))
    if (!permissionAnswerValid(a)) return Promise.reject(new ReplyError('invalid', 'the answer is past its bounds'))
    const reqId = `p${(++this.reqCounter).toString(36)}`
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.answers.delete(reqId)
        reject(new ReplyError('no_word', 'the session did not say whether it took the answer'))
      }, ANSWER_TIMEOUT_MS)
      this.answers.set(reqId, { resolve, reject, timer })
      this.send(encodeControl({ t: 'permission_answer', reqId, ...a }))
    })
  }

  /** A TRANSCRIPT frame: a reply settles its read; an entry or a replay page goes to every listener, its marks kept. */
  private handleTranscript(msg: TranscriptMessage): void {
    if ((msg.t === 'page' || msg.t === 'part') && msg.reqId) {
      const w = this.transcriptWaits.get(msg.reqId)
      if (w) {
        this.transcriptWaits.delete(msg.reqId)
        window.clearTimeout(w.timer)
        if (msg.t === 'part') {
          // A piece whose data is not base64 settles its read as a frame the page cannot read, never leaving it waiting.
          const { data, ...rest } = msg
          let bytes: Uint8Array
          try {
            bytes = partBytes(data)
          } catch {
            w.reject(new ReplyError('bad_frame', 'the owner sent a piece of the part the page cannot read'))
            return
          }
          w.resolve({ ...rest, bytes })
        } else w.resolve(msg)
      }
      return
    }
    if (msg.t === 'entry') this.transcriptFrom(msg.entry.mark)
    else if (msg.t === 'page' && !msg.more) for (const e of msg.entries) this.transcriptFrom(e.mark)
    for (const cb of this.transcriptCbs) cb(msg)
  }

  /** A frame as it arrives from the connection: through the frame seam when a test put one in place (frameSeam.ts), else handled. */
  protected incoming(data: ArrayBuffer): void {
    const take = frameSeam?.take
    if (take && take(new Uint8Array(data), this.handOver)) return
    this.handleFrame(data)
  }

  /** What the frame seam hands frames to: this transport's own handling, in order, one function for the transport's life. */
  private readonly handOver = (frames: Uint8Array[]): void => {
    for (const f of frames) this.handleFrame(f)
  }

  /** Dispatches a terminal-stream frame. Returns false for unknown types. */
  protected handleFrame(data: ArrayBuffer | Uint8Array): boolean {
    const frame = decodeFrame(data)
    if (!frame) return false
    switch (frame.type) {
      case FrameType.Output:
        for (const cb of this.outputCbs) cb(frame.payload, false)
        return true
      case FrameType.Scrollback:
        for (const cb of this.outputCbs) cb(frame.payload, true)
        return true
      case FrameType.Control: {
        const msg = parseJSON<ControlMessage>(frame.payload)
        if (!msg) return true
        this.handleControl(msg)
        return true
      }
      case FrameType.File: {
        const res = decodeFile(frame.payload)
        if (!res) return true
        const pending = this.pendingFiles.get(res.header.reqId)
        if (pending) {
          window.clearTimeout(pending.timer)
          this.pendingFiles.delete(res.header.reqId)
          pending.resolve({ header: res.header, body: res.body.slice() })
        }
        return true
      }
      case FrameType.Chunk: {
        const whole = this.chunks.push(frame.payload)
        if (whole) this.handleFrame(whole)
        return true
      }
      case FrameType.Decision: {
        // A lane read's reply: settles the read it names; one naming none (a read given up on) is dropped.
        const d = decodeDecision(frame.payload)
        if (d) this.settleLane(d.reqId, d, undefined, false)
        return true
      }
      case FrameType.Transcript: {
        const m = decodeTranscript(frame.payload)
        if (m) this.handleTranscript(m)
        return true
      }
    }
    return false
  }

  protected handleControl(msg: ControlMessage): void {
    // Which entry a submit made: handed to its waiter, which it does not settle; one for a request that no longer waits, or not as
    // ruled, is dropped. It goes no further.
    if (msg.t === 'submit_entry') {
      const w = decodeSubmitEntry(msg)
      if (w) this.answers.get(w.reqId)?.entry?.(w.seq)
      return
    }
    // The owner's word on an answer or a submit is that request's own, not the page's: it settles the reply and goes no further.
    if ((msg.t === 'answer_ok' || msg.t === 'submit_ok' || msg.t === 'interrupt_ok' || msg.t === 'error') && msg.requestId) {
      const waiting = this.answers.get(msg.requestId)
      if (waiting) {
        this.answers.delete(msg.requestId)
        window.clearTimeout(waiting.timer)
        if (msg.t === 'error') waiting.reject(new ReplyError(msg.code, msg.message))
        else waiting.resolve(true)
        return
      }
      const read = msg.t === 'error' ? this.transcriptWaits.get(msg.requestId) : undefined
      if (read && msg.t === 'error') {
        this.transcriptWaits.delete(msg.requestId)
        window.clearTimeout(read.timer)
        read.reject(new ReplyError(msg.code, msg.message))
        return
      }
    }
    // The owner's word on a lane request settles it, as an answer's does, and goes no further.
    if (msg.t === 'decide_ok' && msg.reqId && this.settleLane(msg.reqId, msg, undefined, true)) return
    if (msg.t === 'decide_refused' && msg.reqId && this.settleLane(msg.reqId, null, new LaneError(msg.code, msg.message, { rev: msg.rev, ref: msg.ref, receipt: msg.receipt }))) return
    if (msg.t === 'welcome') {
      this.state.value = 'open'
      this.takesAnswers = !!msg.answer
      this.acksSubmits = !!msg.submitAck
      this.givesEntries = !!msg.submitEntry
      this.takesDecisions = !!msg.decisions
      this.takesInterrupt = msg.way === 'protocol' && !!msg.interrupt
      this.takesPermissionAnswer = msg.way === 'protocol' && !!msg.permissionAnswer
      this.movedToChat = false
      this.welcomeResolve?.(msg)
      this.welcomeResolve = undefined
      this.welcomeReject = undefined
    } else if (msg.t === 'way' && validWay(msg)) {
      // A session moved on this connection (Moving between ways): an owner that says `way` takes a chat's Stop, and whether this
      // connection answers a permission request is the owner's to judge (the message carries no `permissionAnswer`); in its
      // terminal again, neither is sent.
      this.takesInterrupt = msg.way === 'protocol'
      this.movedToChat = msg.way === 'protocol'
    } else if (msg.t === 'error') {
      this.lastError = { code: msg.code, message: msg.message }
    } else if (msg.t === 'pong') {
      const r = rttFromPong(msg.ts, Date.now())
      if (r !== null) this.rtt.value = r
    } else if (msg.t === 'nvim_event' && msg.reqId && (msg.kind === 'opened' || msg.kind === 'error')) {
      const waiting = this.nvimOpens.get(msg.reqId)
      if (waiting) {
        this.nvimOpens.delete(msg.reqId)
        window.clearTimeout(waiting.timer)
        if (msg.kind === 'opened') waiting.resolve(msg)
        else waiting.reject(Object.assign(new Error(msg.message || msg.code || 'refused'), { code: msg.code }))
      }
    }
    for (const cb of this.controlCbs) cb(msg)
  }

  protected emitClose(code: number, reason: string): void {
    if (this.closed) return
    this.closed = true
    this.state.value = 'closed'
    const info: CloseInfo = { code, reason, error: this.lastError }
    this.welcomeReject?.(new Error(this.lastError?.message || reason || `closed (${code})`))
    this.welcomeReject = undefined
    this.welcomeResolve = undefined
    for (const p of this.pendingFiles.values()) {
      window.clearTimeout(p.timer)
      p.reject(new Error('connection closed'))
    }
    this.pendingFiles.clear()
    for (const a of this.answers.values()) {
      window.clearTimeout(a.timer)
      a.reject(new ReplyError('closed', 'the connection closed before the session said whether it took the reply'))
    }
    this.answers.clear()
    for (const w of this.laneWaits.values()) {
      window.clearTimeout(w.timer)
      w.reject(new LaneError(LaneLocal.Closed, w.decide ? 'the connection closed before the owner said whether it took the action' : 'the connection closed'))
    }
    this.laneWaits.clear()
    for (const w of this.transcriptWaits.values()) {
      window.clearTimeout(w.timer)
      w.reject(new ReplyError('closed', 'the connection closed before the read was answered'))
    }
    this.transcriptWaits.clear()
    for (const cb of this.closeCbs) cb(info)
  }
}
