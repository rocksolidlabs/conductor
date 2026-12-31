import { onScopeDispose, watch } from 'vue'

/** How long after a press is let go its click may still come (a finger's comes on its own); long enough for a slow machine. */
export const RELEASE_MS = 500

/**
 * Whether the press that now reaches an answer began while its board rested, or was still down as the rest began (#1436): a button
 * takes a click as the press is let go, by when the rest may be over. The presses are read on the document as they begin, before
 * anything there takes them, since an answer's question asked first is drawn outside the board. A click with no press of its own
 * (assistive technology's) began in no rest: the mark is the last press's, and ends with its click, or RELEASE_MS after it is let go.
 */
export function usePressInRest(resting: () => boolean): () => boolean {
  let down = false
  let inRest = false
  let timer: ReturnType<typeof setTimeout> | undefined
  const over = (ms: number) => {
    clearTimeout(timer)
    timer = setTimeout(() => (inRest = false), ms)
  }
  const begins = () => {
    clearTimeout(timer)
    down = true
    inRest = resting()
  }
  const ends = () => {
    down = false
    over(RELEASE_MS)
  }
  // Once the click is done with, the submit it makes too; not when another press is down already.
  const clicked = () => !down && over(0)
  const presses = (e: KeyboardEvent) => e.key === 'Enter' || e.key === ' '
  const keyBegins = (e: KeyboardEvent) => presses(e) && !e.repeat && begins()
  const keyEnds = (e: KeyboardEvent) => presses(e) && ends()
  watch(resting, (now) => (inRest ||= now && down), { flush: 'sync' })
  const stop = new AbortController()
  const on = { capture: true, signal: stop.signal }
  document.addEventListener('pointerdown', begins, on)
  document.addEventListener('pointerup', ends, on)
  document.addEventListener('pointercancel', ends, on)
  document.addEventListener('click', clicked, on)
  document.addEventListener('keydown', keyBegins, on)
  document.addEventListener('keyup', keyEnds, on)
  onScopeDispose(() => stop.abort())
  return () => inRest
}
