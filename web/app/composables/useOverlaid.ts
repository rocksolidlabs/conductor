/** A dialog, a menu or a list of choices open: its keys are its own. A tooltip shown is none of them. */
export const OVERLAY_SELECTOR = '[role="dialog"], [role="menu"], [role="listbox"]'

/**
 * Whether a dialog, a menu or a list of choices is open under root: one that is shown. One kept in the page hidden is none: an
 * editor keeps its closed list of suggestions there for the next time, and the page's keys are not that list's. Where the browser
 * cannot say whether an element is shown, one in the page counts.
 */
export function overlayShown(root: ParentNode = document): boolean {
  for (const el of root.querySelectorAll(OVERLAY_SELECTOR)) {
    const shown = (el as Element & { checkVisibility?: () => boolean }).checkVisibility
    if (typeof shown !== 'function' || shown.call(el)) return true
  }
  return false
}

/**
 * Whether an overlay is open as a key goes down, read before any page key sees the key (a capture listener on the window). A page's
 * keys (defineShortcuts) take it to leave the key alone, not merely to do nothing: a shortcut that matches prevents the key's default
 * before its handler runs, and a menu's Escape (reka's dismissable layer) then does not close it. A menu's item picked by a click holds
 * the focus outside any text field, where the page's keys are live: before this, Escape on a ticket's page left a picker open once an
 * item had been picked.
 */
export function useOverlaid() {
  const overlaid = ref(false)
  const read = () => {
    overlaid.value = overlayShown()
  }
  onMounted(() => window.addEventListener('keydown', read, { capture: true }))
  onBeforeUnmount(() => window.removeEventListener('keydown', read, { capture: true }))
  return overlaid
}
