import { onScopeDispose, watch } from 'vue'

/**
 * Whether the press that now reaches an answer began while its board rested, or was still down as the rest began (#1436): a button
 * takes a click as the press is let go, by when the rest may be over. The presses are read on the document as they begin, before
 * anything there takes them, since an answer's question asked first is drawn outside the board. A click with no press of its own
 * (assistive technology's) began in no rest. The mark is the last press's, until the next one.
 */
export function usePressInRest(resting: () => boolean): () => boolean {
  let down = false
  let inRest = false
  const begins = () => {
    down = true
    inRest = resting()
  }
  const ends = () => (down = false)
  const presses = (e: KeyboardEvent) => e.key === 'Enter' || e.key === ' '
  const keyBegins = (e: KeyboardEvent) => presses(e) && !e.repeat && begins()
  const keyEnds = (e: KeyboardEvent) => presses(e) && ends()
  watch(resting, (now) => (inRest ||= now && down), { flush: 'sync' })
  const stop = new AbortController()
  const on = { capture: true, signal: stop.signal }
  document.addEventListener('pointerdown', begins, on)
  document.addEventListener('pointerup', ends, on)
  document.addEventListener('pointercancel', ends, on)
  document.addEventListener('keydown', keyBegins, on)
  document.addEventListener('keyup', keyEnds, on)
  onScopeDispose(() => stop.abort())
  return () => inRest
}
