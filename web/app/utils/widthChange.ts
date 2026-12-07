/**
 * Calls `then` for `el`'s first size and each time its width changes from the width last seen, never for a change of its
 * height alone: a field that takes its height again on a change of width (the box's, when its buttons move under it or beside it,
 * the window is resized or the side panel opens) changes its height and must not wake itself. Returns what stops the watch. Where the
 * browser has no ResizeObserver it watches nothing.
 */
export function onWidthChange(el: Element, then: () => void, Observer: typeof ResizeObserver | undefined = globalThis.ResizeObserver): () => void {
  if (!Observer) return () => {}
  let width: number | undefined
  const watch = new Observer((entries) => {
    const w = entries[entries.length - 1]?.contentRect.width
    if (w === undefined || w === width) return
    width = w
    then()
  })
  watch.observe(el)
  return () => watch.disconnect()
}
