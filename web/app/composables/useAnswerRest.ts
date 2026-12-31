import { onScopeDispose, readonly, ref, watch, type Ref } from 'vue'
import type { InboxItem } from '~/utils/inbox'

/** How long a board rests before its answers take a press. */
export const ANSWER_REST_MS = 1000

/**
 * Whether the board of the item shown rests (#1436): from the moment it appears, and again when its question or its answers change in
 * place (a plan's words, a task's new attempt), or as what stood over it comes or goes (`under`: the pill, whose question the last press
 * was for), until ANSWER_REST_MS later, so that the press or the held key that answered the board before never answers this one. A
 * revision that moves alone (`expect`, `scope`) is no change of what the person reads. No press lengthens it.
 */
export function useAnswerRest(item: () => InboxItem | null, under: () => boolean = () => false): Readonly<Ref<boolean>> {
  const resting = ref(false)
  let timer: ReturnType<typeof setTimeout> | undefined
  // Synchronous: the board is never drawn, nor a key read, between the item's coming and its rest.
  watch(
    () => {
      const it = item()
      if (!it) return ''
      const attempts = it.evidence?.map((e) => e.ref).filter((r) => r.startsWith('attempt:'))
      return JSON.stringify([it.ref, it.question, it.title, it.brief, it.now, it.plan, attempts, it.actions.map((a) => [a.name, a.label, a.input, a.key]), under()])
    },
    (board) => {
      clearTimeout(timer)
      resting.value = !!board
      if (board) timer = setTimeout(() => (resting.value = false), ANSWER_REST_MS)
    },
    { immediate: true, flush: 'sync' },
  )
  onScopeDispose(() => clearTimeout(timer))
  return readonly(resting)
}
