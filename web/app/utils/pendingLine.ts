import { TOO_LONG } from './protocol'
import { ReplyError } from './reply'
import type { OwnLines, RowDrafts } from './rowDrafts'

/**
 * The first line of a session that opens in Chat (docs/plans/chat-or-terminal.md, the opening in Chat): the Launch dialog's task, or a
 * line written in the box while the agent starts. The server delivers no message to the chat it opens; the line is the page's, kept by
 * the window that has it, one a session, and sent by itself as an ordinary chat line once this window's connection has seen the move
 * completed. Its four states:
 *   - never dispatched (`pending`): drawn as the person's row; a second line is not taken;
 *   - dispatched: on its way, drawn until the owner names its entry (`submit_entry`) or its own word comes;
 *   - definitely refused: it leaves this store and comes back to the box, in the server's words (`settle`);
 *   - uncertain (no word in time, or the connection closed under it): drawn with the words for an unconfirmed message, and never sent
 *     again.
 * A dispatched or uncertain line leaves this store only by its own connection's word (`settle`: acknowledged, or refused with nothing
 * delivered) or when its session leaves the list (`keep`), never by a transcript entry: the server makes the line's entry in the step
 * that accepts it, after every refusal that guarantees nothing was delivered (internal/session/protocol.go, submitProtocol), so an
 * entry can only stand in for the line's row, never end the wait for the server's refusal. Which entry is the line's own is told to
 * this window's connection alone (`submit_entry`, `sawEntry`); no text and no name is compared.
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
  /**
   * The seq of the line's own entry, as the owner named it to this window's connection (`submit_entry`): the row gives way once the
   * page's transcript holds that entry.
   */
  entry?: number
  /** The named entry has been on the page: the row is drawn no more, whatever later becomes of the entry there or of the view. */
  entryDrawn?: boolean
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

  /**
   * The task of a session that ended or was stopped while it opened, never sent: the Launch dialog's next opening in this window takes
   * it into its task field, once (`takeLeft`). The last such task alone; in this window's memory only, so a reload loses it.
   */
  private left: { text: string; own: boolean } | undefined

  /**
   * How many times the window's credentials have changed (`forget`): a launch answered after a change keeps nothing for the session it
   * made (its answer is the old credentials'), and the Launch dialog empties a field it filled from a kept task.
   */
  era = 0

  /**
   * The window's credentials changed (the workbench token set, changed or forgotten): another person may hold the window now. Every
   * line, every refusal's words, every opening's mark, the cursor's wishes and the kept task go at once, before any list read with
   * the new credentials, so that nothing of the person before is sent, shown or brought back.
   */
  forget(): void {
    this.lines.clear()
    this.words.clear()
    this.listed.clear()
    this.opened.clear()
    this.cursor.clear()
    this.left = undefined
    this.era++
  }

  /** The task left by a session that ended while it opened, taken once: the next call returns nothing. */
  takeLeft(): { text: string; own: boolean } | undefined {
    const l = this.left
    this.left = undefined
    return l
  }

  /**
   * The session ended while it opened: its line never dispatched leaves, as `takeBack`, and is kept as the task left for the Launch
   * dialog. A line dispatched (sent, or not known to be) stays as it is and is never left: it may have been delivered.
   */
  leave(id: string): PendingLine | null {
    const l = this.takeBack(id)
    if (l) this.left = { text: l.text, own: l.own }
    return l
  }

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

  /**
   * The owner named the entry the dispatched line made (`submit_entry`, on this window's connection, before the entry's own frame):
   * remembered on its record; nothing is hidden yet (shownLine hides the row once the page holds that entry). The record stays until
   * its own word.
   */
  sawEntry(id: string, seq: number): void {
    const l = this.lines.get(id)
    if (l && l.state !== 'pending' && l.entry === undefined) this.lines.set(id, { ...l, entry: seq })
  }

  /** The named entry is on the page: remembered, so that its row stays gone after the entry leaves the page or the view comes back. */
  entryShown(id: string): void {
    const l = this.lines.get(id)
    if (l && l.entry !== undefined && !l.entryDrawn) this.lines.set(id, { ...l, entryDrawn: true })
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
  /**
   * The list says these sessions have ended (stopped or exited): a line never sent of one of them is left for the Launch dialog, as
   * at an end its own view sees, whether or not its page is open. A line dispatched (it may have been delivered) stays as it is.
   */
  ended(ids: Iterable<string>): void {
    for (const id of ids) this.leave(id)
  }

  keep(ids: Iterable<string>): void {
    const now = new Set(ids)
    for (const id of now) this.listed.add(id)
    for (const id of [...this.listed]) {
      if (now.has(id)) continue
      this.listed.delete(id)
      // A session gone from the list while it opened: its task never sent is left for the Launch dialog, as at its end.
      this.leave(id)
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

/**
 * The task this window holds for a session that opens in Chat, drawn as the person's row under the line that says the move to come
 * while its terminal is shown (`terminalShown`): its text while it was never sent; nothing once it is sent (dispatched, whatever its
 * word) or gone back to the box (the opening ended), and nothing while the chat shows it as its own row.
 */
export function waitingTask(lines: PendingLines, id: string, terminalShown: boolean): string | undefined {
  if (!terminalShown) return undefined
  const l = lines.get(id)
  return l?.state === 'pending' ? l.text : undefined
}

/**
 * The session's first line as its row is drawn: its record, until the entry the owner named for it (`entry`, sawEntry) is among the
 * page's entries, `seqs`, so that the redraw that draws the entry stops drawing the row; and from then on never (`entryDrawn`).
 * Nothing else hides the row: no text and no name is compared, and where the owner names no entry (an owner whose welcome lacks
 * `submitEntry`) the row is drawn until the record's own word.
 */
export function shownLine(lines: PendingLines, id: string, entries: readonly { seq: number }[]): PendingLine | undefined {
  const l = lines.get(id)
  if (!l || l.entryDrawn) return undefined
  if (l.entry !== undefined && entries.some((e) => e.seq === l.entry)) return undefined
  return l
}
