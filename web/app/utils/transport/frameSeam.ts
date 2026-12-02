/**
 * The frame seam (issue 1228's order specs, web/e2e/terminal-order.spec.ts): a test holds the frames a terminal's transport
 * receives and hands them over, its own among them, all in one task, so that xterm.js has parsed none of them when the next
 * lands; and it is handed each terminal view's terminal, to compare with a reference fed the same frames in order.
 *
 * In a browser, read once as this module loads from `window.__conductorFrameSeam` (put there by a Playwright init script alone)
 * and taken off the window: a later write, by the page or anything else, is never read. Absent, nothing changes.
 */
export interface FrameSeam {
  /** A frame as it arrives: true when the seam keeps it (to hand it over later, or never); `hand` hands frames to this transport, one function for its life. */
  take?(frame: Uint8Array, hand: (frames: Uint8Array[]) => void): boolean
  /** A terminal view's terminal, as it is made. */
  terminal?(term: unknown): void
}

function seamFromWindow(): FrameSeam | null {
  const w = globalThis as unknown as { window?: Record<string, unknown> }
  if (!w.window) return null
  const raw = w.window.__conductorFrameSeam as FrameSeam | undefined
  try {
    delete w.window.__conductorFrameSeam
  } catch {
    /* a property that will not go: it is still never read again */
  }
  if (!raw || typeof raw !== 'object') return null
  return {
    take: typeof raw.take === 'function' ? raw.take.bind(raw) : undefined,
    terminal: typeof raw.terminal === 'function' ? raw.terminal.bind(raw) : undefined,
  }
}

export const frameSeam: FrameSeam | null = seamFromWindow()
