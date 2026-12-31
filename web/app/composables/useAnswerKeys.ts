import { onBeforeUnmount, onMounted } from 'vue'
import { answerDigit } from '~/utils/attention'
import type { InboxAction, InboxItem } from '~/utils/inbox'
import { overlayShown } from './useOverlaid'

/** What owns its digits while it has the focus: a field, a terminal, the sidebar's list and its panels, the palette, a run's tile. */
const OWNS_DIGITS = 'input, textarea, select, [contenteditable], .terminal-host, [data-session-list], [data-row-panel], [data-palette], [data-session-tile]'

export interface AnswerKeys {
  /** The numbers are drawn on the open board: a wide window, with no pill over it that takes the digits itself. */
  numbers: () => boolean
  item: () => InboxItem | null
  /** The board takes no press now: it rests, or an answer to it is under way. */
  resting: () => boolean
  answer: (ref: string, a: InboxAction) => void
}

/**
 * One key press on Needs you (#1436): a digit presses the open item's answer of that number (its `key`), as a click does, and is taken.
 * Any other press, one another place took or owns, one under a dialog or a menu, on a board that rests, or of a number no answer of one
 * press has, is left alone: it does what it did.
 */
export function answerKey(e: KeyboardEvent, o: AnswerKeys) {
  const n = answerDigit(e)
  if (!n || e.defaultPrevented || !o.numbers() || o.resting() || (e.target as Element | null)?.closest?.(OWNS_DIGITS) || overlayShown()) return
  const it = o.item()
  const a = it?.actions.find((x) => x.key === n)
  if (!it || !a || a.lasts || a.confirm) return
  e.preventDefault()
  o.answer(it.ref, a)
}

/** The page's one listener for answerKey, on the document, after every other place that reads keys there. */
export function useAnswerKeys(o: AnswerKeys) {
  const onKey = (e: KeyboardEvent) => answerKey(e, o)
  onMounted(() => document.addEventListener('keydown', onKey))
  onBeforeUnmount(() => document.removeEventListener('keydown', onKey))
}
