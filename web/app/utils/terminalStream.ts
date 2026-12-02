import { replayOf, stateAsk, type Replay, type StateAsk } from './protocol'

/**
 * What the terminal view writes into xterm.js beside the session's bytes (issue 1228), kept in xterm.js's own write queue so
 * that each lands where the stream has it: xterm.js parses its writes in order and runs each write's callback once that write is
 * parsed, before the next (WriteBuffer.ts, on both of its paths), and an empty write costs it no bytes and still reaches its
 * callback. So the view keeps no queue of its own:
 *
 * - a welcome, and a move back to the terminal, is a `begin`: CAN written as a byte, which drops a partial UTF-8 character
 *   (TextDecoder.ts) and takes the parser to ground (EscapeSequenceParser.ts), and in its callback the terminal begun again at the
 *   welcome's size (beginTerminal);
 * - a `resize`, a `ready` and a change of who sizes the session are barriers: empty writes whose callbacks act after every byte
 *   before them is drawn;
 * - every callback is fenced: it does nothing once its terminal, its connection or its welcome has been replaced.
 *
 * The view's own fits wait while a welcome's replay is read (until its `ready` barrier), noted as owed: the page's own fit, or a
 * person's Fit to my window, which wins over it and still takes the size.
 */

/** What the stream writes to: xterm.js's Terminal, or a fake of it. */
export interface StreamTerminal {
  readonly cols: number
  readonly rows: number
  write(data: Uint8Array, callback?: () => void): void
  reset(): void
  resize(cols: number, rows: number): void
}

/** CAN (0x18), written as a byte: not as a string, which xterm.js would not pass through its UTF-8 decoder. */
export const BEGIN_BYTE = 0x18

/**
 * Begins a terminal again at cols × rows, as a fresh terminal of that size: run in the callback of the CAN byte. The order is the
 * one the differential harness proves leaves a used terminal equal to a fresh one at every judged cut and end
 * (web/e2e/terminal-state.spec.ts runs this very function): resize first, so that reset() makes both screens at the new size (a
 * reset first keeps a taller terminal's alternate screen room for its old rows, since xterm.js sizes an empty alternate list
 * only as it grows). A size of none keeps the terminal's own.
 */
export function beginTerminal(term: StreamTerminal, cols: number, rows: number): void {
  if (cols > 0 && rows > 0) term.resize(cols, rows)
  term.reset()
}

/** The most begins and barriers written and not yet reached (they cost xterm.js no bytes): past it the view gives up its connection. */
export const MAX_BARRIERS = 256

/** The lines a view asks for at each step down: its own retention, then at most 1,000, then no state at all (today's replay). */
export const STEP_DOWN_LINES = [Number.POSITIVE_INFINITY, 1000] as const

/** A fit the view put off while a replay is read: its own, or a person's Fit to my window (`take`), which wins. */
export type OwedFit = 'fit' | 'take'

interface WelcomeMark {
  /** Its replay is being read: set at the welcome, cleared at its `ready` barrier. */
  replaying: boolean
  /** The session had ended as it welcomed: marked so at its `ready` barrier. */
  ended: boolean
  owed: OwedFit | null
}

export interface StreamHooks {
  /** Give the connection up, as the view's own Disconnect does: past MAX_BARRIERS. */
  giveUp(): void
  /** A fit the view owed, now its replay is read. */
  fit(kind: OwedFit): void
  /** The session had ended at the welcome: mark the terminal ended, now its replay is drawn. */
  ended(): void
  /** The terminal was begun again (a welcome's, or a move's): after it, in its callback. */
  begun?(cols: number, rows: number): void
}

/** The view's stream into one terminal, across its connections (TerminalView). */
export class TerminalStream {
  /** The terminal written to: the view's, from mount to unmount. */
  term: StreamTerminal | null = null
  private conn = 0
  private welcomeGen = 0
  private mark: WelcomeMark | null = null
  private written = 0
  /** How far the view has stepped down (0: its retention; 1: 1,000 lines; 2: no state), for the view's life. */
  private step = 0
  /** The last connection's: its welcome said a state, and its `ready` barrier was reached. */
  private last = { state: false, ready: false }

  private readonly hooks: StreamHooks

  // No parameter property: the differential spec loads this module as Node strips its types, which takes none.
  constructor(hooks: StreamHooks) {
    this.hooks = hooks
  }

  /** Begins and barriers written and not yet reached. */
  get pending(): number {
    return this.written
  }

  /** The connection's generation (raised by every connect and disconnect). */
  get connection(): number {
    return this.conn
  }

  /** Whether a welcome's replay is being read (the view's fits wait). */
  replaying(): boolean {
    return !!this.mark?.replaying
  }

  /**
   * A new connection: a connection whose welcome said a state and that ended before its `ready` barrier was reached steps the
   * view down (a smaller state next, then none). Raises the generation, and returns the hello's state ask for a terminal that
   * keeps `retention` rows, or undefined once stepped down to none.
   */
  connect(retention: number): StateAsk | undefined {
    if (this.last.state && !this.last.ready) this.step = Math.min(STEP_DOWN_LINES.length, this.step + 1)
    this.last = { state: false, ready: false }
    this.disconnect()
    if (this.step >= STEP_DOWN_LINES.length) return undefined
    return stateAsk(Math.min(retention, STEP_DOWN_LINES[this.step]!))
  }

  /** The connection ended or was given up: every callback written for it does nothing. */
  disconnect(): void {
    this.conn++
    this.mark = null
  }

  /**
   * A welcome: its own generation, its replay being read, and a begin at its size. Every callback written before it does nothing
   * (an older welcome's included).
   */
  welcome(w: { cols: number; rows: number; replay?: Replay }, endedAtWelcome: boolean): void {
    const replay = replayOf(w)
    this.welcomeGen++
    this.mark = { replaying: true, ended: endedAtWelcome, owed: null }
    this.last = { state: replay === 'state', ready: false }
    this.begin(() => w)
  }

  /** `ready`: a barrier that ends the welcome's replay, marks the session ended if the welcome said so, and makes the fit it owes. */
  ready(): void {
    const mark = this.mark
    this.barrier(() => {
      if (!mark || mark !== this.mark) return
      mark.replaying = false
      this.last.ready = true
      if (mark.ended) this.hooks.ended()
      const owed = mark.owed
      mark.owed = null
      if (owed) this.hooks.fit(owed)
    })
  }

  /**
   * A move between the terminal and the chat (the `way` message): a begin at the session's size as `size` reads it when the begin
   * runs (after the resizes written before it), `then` after it.
   */
  way(size: () => { cols: number; rows: number }, then?: () => void): void {
    this.begin(size, then)
  }

  /**
   * Notes a fit while a replay is read, and says so (the caller makes it at once otherwise): `take` wins over `fit`, and a fit
   * that waited keeps what it was.
   */
  owe(kind: OwedFit): boolean {
    const mark = this.mark
    if (!mark?.replaying) return false
    mark.owed = kind === 'take' || mark.owed === 'take' ? 'take' : 'fit'
    return true
  }

  /** What the replay being read owes, if any (for the tests and the host's marks). */
  owed(): OwedFit | null {
    return this.mark?.owed ?? null
  }

  /** CAN as a byte, then the terminal begun again at the size `size` reads as it runs: fenced. */
  begin(size: () => { cols: number; rows: number }, then?: () => void): void {
    this.write(new Uint8Array([BEGIN_BYTE]), (term) => {
      const { cols, rows } = size()
      beginTerminal(term, cols, rows)
      this.hooks.begun?.(term.cols, term.rows)
      then?.()
    })
  }

  /** An empty write whose callback runs `fn` once every byte before it is drawn: fenced. */
  barrier(fn: () => void): void {
    this.write(new Uint8Array(0), () => fn())
  }

  /**
   * Writes data with a callback fenced by the terminal, the connection's generation and the welcome's generation. Past
   * MAX_BARRIERS not yet reached, nothing is written and the view gives up its connection.
   */
  private write(data: Uint8Array, fn: (term: StreamTerminal) => void): void {
    const term = this.term
    if (!term) return
    if (this.written >= MAX_BARRIERS) {
      this.disconnect()
      this.hooks.giveUp()
      return
    }
    this.written++
    const conn = this.conn
    const gen = this.welcomeGen
    term.write(data, () => {
      this.written--
      if (this.term !== term || this.conn !== conn || this.welcomeGen !== gen) return
      fn(term)
    })
  }
}
