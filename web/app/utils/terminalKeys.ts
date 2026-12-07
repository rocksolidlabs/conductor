/**
 * The keys a terminal handles before xterm does.
 *
 * Enter with Shift or Ctrl is a newline in the agent's prompt, not a submit:
 * xterm would send a plain carriage return for it, which every agent reads as
 * Enter. ESC CR is what Claude Code's own `/terminal-setup` teaches VS Code
 * and iTerm2 to send for Shift+Enter, and what a terminal sends for
 * Option+Enter: Claude Code reads it as a newline, and Codex reads it as
 * Alt+Enter, a newline too.
 */
export const NEWLINE_IN_PROMPT = '\x1b\r'

/** Shift+Enter or Ctrl+Enter, with neither Alt nor Meta. */
export function newlineChord(e: Pick<KeyboardEvent, 'key' | 'shiftKey' | 'ctrlKey' | 'altKey' | 'metaKey'>): boolean {
  return e.key === 'Enter' && (e.shiftKey || e.ctrlKey) && !e.altKey && !e.metaKey
}

/** What decides whether a terminal names an Escape (namedEscape), as the page knows it now. */
export interface EscapeNaming {
  /** The owner's welcome says `escapeKey`: it takes a `key` naming a standalone Escape. */
  escapeKey: boolean
  /** The session opens in Chat (the welcome's and each `way` message's `opens`). */
  opens: boolean
  /** This connection controls the session (its role is `control`). */
  controls: boolean
  /** The terminal is shown read-only on this page. */
  readOnly: boolean
}

/**
 * A standalone Escape keydown the terminal will write as its one byte (0x1b): Escape with no modifier, not part of a composition (an
 * IME's keydown is code 229), on a controlling, writable terminal of a session that opens in Chat whose owner takes a `key` for it.
 * The terminal is never kept from handling it: the key is only marked here, and the byte it then emits goes as a `key` naming it
 * (TerminalView's onData), so a composition's text flushed before it, and every other key, travel as INPUT exactly as before.
 */
export function namedEscape(e: Pick<KeyboardEvent, 'type' | 'key' | 'altKey' | 'ctrlKey' | 'metaKey' | 'shiftKey' | 'isComposing' | 'keyCode'>, s: EscapeNaming): boolean {
  return e.type === 'keydown' && e.key === 'Escape' && !e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && !e.isComposing && e.keyCode !== 229 && s.escapeKey && s.opens && s.controls && !s.readOnly
}

/**
 * The emission the terminal writes for data, as the mark of a standalone Escape (namedEscape) leaves it: `key` when the mark stands and
 * the data is exactly its byte, else `input`. Any emission ends the mark, whatever it was, and so does the end of the task the keydown
 * ran in: a byte emitted later (a report, a key of another task) is never taken for it.
 */
export function escapeEmission(marked: boolean, data: string): 'key' | 'input' {
  return marked && data === '\x1b' ? 'key' : 'input'
}
