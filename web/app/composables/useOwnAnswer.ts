import type { TranscriptEntry } from '~/utils/protocol'

/** Whether a chat's card is open and higher than the pane it stands in, less the 12 px of room above and under the pane's rows. */
export function isTall(card: HTMLElement): boolean {
  const pane = card.closest<HTMLElement>('[data-chat-scroll]')
  return !!pane && card.dataset.permissionState === 'open' && card.offsetHeight > pane.clientHeight - 24
}

/**
 * An answer a person gives in a chat's card, as the card itself follows it: `done` runs once the answer was taken and the card is drawn
 * closed, in whichever order the two come, for a card that was tall as the answer was given (`always`: whatever its height).
 */
export function useOwnAnswer(card: () => HTMLElement | null, entry: () => TranscriptEntry, done: () => void) {
  const taken = ref(false)
  let tall = false
  watch(() => taken.value && entry().state !== 'open', (over) => over && tall && done(), { flush: 'post' })
  return {
    given: () => {
      const el = card()
      tall = !!el && isTall(el)
    },
    took: (always = false) => {
      tall ||= always
      taken.value = true
    },
  }
}
