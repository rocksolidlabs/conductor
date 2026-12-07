import { TOO_LONG } from './protocol'
import { MAX_ENTRY_TEXT } from './transcript'
import type { TranscriptEntry } from './protocol'
import { ReplyError } from './reply'
import type { OwnLines, RowDrafts } from './rowDrafts'

/**
 * The first line of a session that opens in Chat (docs/plans/chat-or-terminal.md, the opening in Chat): the Launch dialog's task, or a
 * line written in the box while the agent starts. The server delivers no message to the chat it opens; the line is the page's, kept by
 * the window that has it, one a session, and sent by itself as an ordinary chat line once this window's connection has seen the move
 * completed. Its four states:
 *   - never dispatched (`pending`): drawn as the person's row; a second line is not taken;
 *   - dispatched: on its way, drawn until the transcript's entry or the acknowledgement comes;
 *   - definitely refused: it leaves this store and comes back to the box, in the server's words (`settle`);
 *   - uncertain (no word in time, or the connection closed under it): drawn with the words for an unconfirmed message, and never sent
 *     again.
 * A dispatched or uncertain line leaves this store only by its own connection's word (`settle`: acknowledged, or refused with nothing
 * delivered) or when its session leaves the list (`keep`), never by a transcript entry: the server makes the line's entry in the step
 * that accepts it, after every refusal that guarantees nothing was delivered, and nothing on the wire names the entry a submit made
 * (internal/session/protocol.go, submitProtocol), so an entry can only stand in for the line's row (shownLine), never end the wait for
 * the server's refusal.
 * Pure: what sends it is `pendingStep`'s caller.
 */
export type PendingState = 'pending' | 'dispatched' | 'uncertain'

export interface PendingLine {
  text: string
  /** The person typed or pasted it themselves (OwnLines): only such a line goes by itself, for the agent to expand. */
  own: boolean
  state: PendingState
  /** The transcript's highest entry as the line was dispatched: its own entry comes after. */
  after: number
}

export class PendingLines {
  private readonly lines = new Map<string, PendingLine>()
  /** The server's words on a line it refused, by session, until the next line is sent from that box. */
  private readonly words = new Map<string, string>()
  /** Sessions the list has named at least once: only those are dropped when the list no longer names them (`keep`). */
  private readonly listed = new Set<string>()
  /**
   * Sessions this window knows open in Chat, until the opening is over: launched so from here, or told so by the connection. The chat
   * is drawn starting while the move to it that began from there runs, whenever this window was welcomed.
   */
  private readonly opened = new Set<string>()

  /** Sessions launched from here to open in Chat with no task: their box takes the cursor once, as their chat is drawn. */
  private readonly cursor = new Set<string>()

  /** The session's box is to take the cursor when its chat is drawn (a launch with no task, from this window). */
  wantCursor(id: string): void {
    this.cursor.add(id)
  }

  /** Whether the session's box was to take the cursor: true once, then the wish is spent. */
  takeCursor(id: string): boolean {
    return this.cursor.delete(id)
  }

  /** This window knows the session opens in Chat, and the opening is not yet over here. */
  opening(id: string): boolean {
    return this.opened.has(id)
  }

  open(id: string): void {
    this.opened.add(id)
  }

  /** The opening is over, as this window's connection shows it: in a chat, or in its terminal. */
  close(id: string): void {
    this.opened.delete(id)
  }

  get(id: string): PendingLine | undefined {
    return this.lines.get(id)
  }

  /** A line never dispatched is held for the session: the box does not take a second one. */
  holds(id: string): boolean {
    return this.lines.get(id)?.state === 'pending'
  }

  /** Keeps `text` as the session's line, never dispatched; false when the session holds one already (the second is not taken). */
  put(id: string, text: string, own: boolean): boolean {
    if (!text.trim() || this.lines.has(id)) return false
    this.lines.set(id, { text, own, state: 'pending', after: 0 })
    this.words.delete(id)
    return true
  }

  /**
   * The line goes: a line never dispatched becomes dispatched, `after` the transcript's highest entry now, and is returned to be sent
   * once; anything else returns null, so that no line is sent twice.
   */
  dispatch(id: string, after: number): PendingLine | null {
    const l = this.lines.get(id)
    if (!l || l.state !== 'pending') return null
    const sent = { ...l, state: 'dispatched' as const, after }
    this.lines.set(id, sent)
    return sent
  }

  /**
   * What became of a dispatched line: `sent` (acknowledged) retires it; `uncertain` keeps it drawn as unconfirmed; `refused` takes it
   * out with the server's words and returns it, to go back to the box. A line in any other state is left as it is (null).
   */
  settle(id: string, outcome: 'sent' | 'uncertain' | 'refused', words = ''): PendingLine | null {
    const l = this.lines.get(id)
    if (!l || l.state === 'pending') return null
    if (outcome === 'sent') {
      this.lines.delete(id)
      return null
    }
    if (outcome === 'uncertain') {
      if (l.state === 'dispatched') this.lines.set(id, { ...l, state: 'uncertain' })
      return null
    }
    this.lines.delete(id)
    if (words) this.words.set(id, words)
    return l
  }

  /** A line never dispatched leaves, to go back to the box: the opening ended without a chat, or this connection may not send it. */
  takeBack(id: string): PendingLine | null {
    const l = this.lines.get(id)
    if (!l || l.state !== 'pending') return null
    this.lines.delete(id)
    return l
  }

  /** The server's words on the session's last line it refused, '' for none. */
  said(id: string): string {
    return this.words.get(id) ?? ''
  }

  unsay(id: string): void {
    this.words.delete(id)
  }

  /** Drops what is kept for sessions the list once named and no longer does: a session just launched is kept until it is listed. */
  keep(ids: Iterable<string>): void {
    const now = new Set(ids)
    for (const id of now) this.listed.add(id)
    for (const id of [...this.listed]) {
      if (now.has(id)) continue
      this.listed.delete(id)
      this.lines.delete(id)
      this.words.delete(id)
      this.opened.delete(id)
      this.cursor.delete(id)
    }
  }
}

/** The chat's refusals of a message in the plan's words (design 13), the connection's own in plain ones: never the transport's. */
export const MESSAGE_FAILED: Record<string, string> = {
  too_many_requests: 'Too many messages are waiting.',
  moving: 'The session is moving; try again in a moment.',
  no_turn: 'The agent is not working on anything.',
  not_protocol: "Stop is for a chat; use the agent's own key in its terminal.",
  read_only: 'This link is view-only.',
  not_connected: 'Not sent: the connection is down.',
  closed: 'Not sent: the connection is down.',
}

/** The words a refused message comes back with: the owner's own for `not_sent`, else the chat's for its code. */
export function messageRefusal(e: unknown): string {
  if (e instanceof ReplyError && e.code === 'not_sent') return e.message || 'Not sent.'
  return (e instanceof ReplyError && MESSAGE_FAILED[e.code]) || 'The message was not sent.'
}

/**
 * The codes a send of a chat line ends in that guarantee nothing of it reached the agent, from the server's own code
 * (`internal/session`: `Submit`, `submitProtocol`, `AnswerResult`, `chatCode`) and the transport's: each is answered before the line
 * is queued for the agent, or before its frame leaves the page.
 *   - `not_sent`: a terminal's guard held it (a question, not at the prompt), nothing typed; a line for the agent to expand where
 *     none may go (`ErrNoExpand`), or a connection whose lines cannot reach the chat (`ErrOperatorOnly`), refused before the queue;
 *   - `read_only`: a view link's, before anything; `moving`: a move under way, refused before the queue;
 *   - `too_many_requests`: the chat's queue full (`ErrTooManyQueued`), before the queue;
 *   - `bad_frame`: a line past its bound or a frame not whole, before the queue;
 *   - `permission`, `question_answered`, `decision`: a line naming a question no longer its to answer, before any claim;
 *   - the page's own `not_connected` and `too_long` (TOO_LONG): its frame was never sent.
 * Every other end may have delivered some or all of it, and is uncertain: `input_failed` (the write to the agent failed, perhaps
 * half made: `sendNext`; also every error the server's words do not name), `unconfirmed` (written, no acknowledgement in time),
 * `session_ended` (also told to the message on its way as the session ends), the page's `no_word` (no word in time) and `closed`
 * (the connection ended after the frame left), and any code this page does not know.
 */
export const NOTHING_DELIVERED: ReadonlySet<string> = new Set(['not_sent', 'read_only', 'moving', 'too_many_requests', 'bad_frame', 'permission', 'question_answered', 'decision', 'not_connected', TOO_LONG])

/** What an end of a line's send says of it: `refused` only where nothing of it can have reached the agent, else `uncertain`. */
export function sendOutcome(e: unknown): 'uncertain' | 'refused' {
  return e instanceof ReplyError && NOTHING_DELIVERED.has(e.code) ? 'refused' : 'uncertain'
}

/** A returned line goes back into its session's box, never over another line there (RowDrafts.putBack), still the person's own when it was. */
export function returnLine(drafts: RowDrafts, own: OwnLines, id: string, line: Pick<PendingLine, 'text' | 'own'>): void {
  if (drafts.putBack(id, line.text, line.own) && line.own) own.typed(id, line.text)
}

/** What the connection shows of the session, as a pending line's next step reads it. */
export interface PendingView {
  /** A welcome was read on the connection made last. */
  welcomed: boolean
  way: 'terminal' | 'protocol'
  moving: boolean
  opens: boolean
  /** This connection may send its own line for the agent to expand (the server's `expand`), and is a controller's that may write. */
  mayExpand: boolean
  /** The session has ended (its status, which the server tells with no `way` message): its opening is over. */
  ended?: boolean
}

/**
 * What to do with the session's line, never dispatched, now: `send` once the move to its chat has completed (the way the chat's, no
 * move under way) where the connection may send it for the agent to expand and it is the person's own; `back` to the box when it may
 * not, when the opening ended in its terminal (no longer opening, no move under way), and when the session ended; `wait` otherwise, the
 * opening's terminal shown or not.
 */
export function pendingStep(line: Pick<PendingLine, 'state' | 'own'> | undefined, v: PendingView): 'send' | 'back' | 'wait' {
  if (!line || line.state !== 'pending' || !v.welcomed) return 'wait'
  // An end is the end of the opening, whatever the last way message said.
  if (v.ended) return 'back'
  if (v.moving) return 'wait'
  if (v.way === 'protocol') return v.mayExpand && line.own ? 'send' : 'back'
  return v.opens ? 'wait' : 'back'
}

/** A rune Go's strings.TrimSpace trims (unicode.IsSpace) that ProtocolLine's map leaves in place (it drops the other controls). */
function trimmed(c: number): boolean {
  return c === 0x20 || c === 0x0a || c === 0xa0 || c === 0x1680 || (c >= 0x2000 && c <= 0x200a) || c === 0x2028 || c === 0x2029 || c === 0x202f || c === 0x205f || c === 0x3000
}

/**
 * The text of the transcript's entry for a chat line, as the server stores it before its bound: its `ProtocolLine`
 * (`internal/session/protocol.go`: a lone surrogate as U+FFFD, as its JSON decoder reads one; CR LF as LF, a CR as LF, a tab as a
 * space, every other control character dropped, Unicode spaces trimmed at both ends). A byte-order mark is no space to Go: it stays.
 */
export function storedLine(text: string): string {
  const s = text.split('\r\n').join('\n')
  const out: string[] = []
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    if (c >= 0xd800 && c <= 0xdbff) {
      const d = s.charCodeAt(i + 1)
      if (d >= 0xdc00 && d <= 0xdfff) {
        out.push(s.slice(i, i + 2))
        i++
      } else out.push(String.fromCharCode(0xfffd))
      continue
    }
    if (c >= 0xdc00 && c <= 0xdfff) out.push(String.fromCharCode(0xfffd))
    else if (c === 0x0a || c === 0x0d) out.push('\n')
    else if (c === 0x09) out.push(' ')
    else if (c < 0x20 || (c >= 0x7f && c <= 0x9f)) continue
    else out.push(s[i]!)
  }
  let a = 0
  let b = out.length
  while (a < b && trimmed(out[a]!.charCodeAt(0))) a++
  while (b > a && trimmed(out[b - 1]!.charCodeAt(0))) b--
  return out.slice(a, b).join('')
}

/**
 * The text the server keeps in the line's entry: the line as stored (storedLine), cut as `cutAt` cuts it at MAX_ENTRY_TEXT
 * (internal/session/transcript.go): the longest prefix of at most that many UTF-8 bytes that ends at a character's start. Computed on
 * bytes and decoded keeping a leading byte-order mark, as the server keeps it.
 */
export function entryText(text: string): string {
  const line = storedLine(text)
  const bytes = new TextEncoder().encode(line)
  if (bytes.length <= MAX_ENTRY_TEXT) return line
  let n = MAX_ENTRY_TEXT
  while (n > 0 && (bytes[n]! & 0xc0) === 0x80) n--
  return new TextDecoder('utf-8', { ignoreBOM: true }).decode(bytes.subarray(0, n))
}

/**
 * The entry looks like the line's own, for drawing only (nothing names the entry a submit made): a prompt newer than the line's
 * dispatch, a person's own (`by` `person`, as a connection's own submit is signed), signed by this window's person `me` where the page
 * has a name (the name its hello gives), whose text is what the server keeps of the line (entryText, `text`). Another window of the
 * same person that sent the same words looks the same: one message is then not drawn twice, and nothing is lost, since only the
 * line's own connection's word removes its record.
 */
export function looksLikeOwn(e: Pick<TranscriptEntry, 'kind' | 'seq' | 'text' | 'by' | 'byName'>, line: Pick<PendingLine, 'state' | 'after'>, me: string, text: string): boolean {
  if (line.state === 'pending' || e.kind !== 'prompt' || e.seq <= line.after || e.by !== 'person') return false
  const name = me.trim()
  if (name && e.byName !== name) return false
  return e.text === text
}

/** The session's first line as its row is drawn: its record, while no entry of the transcript looks like its own (looksLikeOwn). */
export function shownLine(lines: PendingLines, id: string, entries: readonly Pick<TranscriptEntry, 'kind' | 'seq' | 'text' | 'by' | 'byName'>[], me: string): PendingLine | undefined {
  const l = lines.get(id)
  if (!l) return undefined
  if (l.state === 'pending') return l
  const text = entryText(l.text)
  return entries.some((e) => looksLikeOwn(e, l, me, text)) ? undefined : l
}
